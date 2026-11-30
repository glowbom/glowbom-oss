package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const accountSetupMarker = ".glowbom-account-setup.json"

var accountSetupProjectMu sync.Mutex

// A receipt stores no account identifier or credential. Its key binds a request
// to the authenticated account, and its destination is always managed locally.
type accountSetupProjectReceipt struct {
	Version   int    `json:"version"`
	Key       string `json:"key"`
	RequestID string `json:"requestId"`
	Complete  bool   `json:"complete"`
	Files     int    `json:"files"`
}

func (b *accountBridge) prepareSetupProject(w http.ResponseWriter, r *http.Request) {
	if !accountMethod(w, r, http.MethodPost) {
		return
	}
	var request struct {
		RequestID string `json:"requestId"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		accountBridgeReply(w, http.StatusBadRequest, accountUnavailable("invalid_request_id"))
		return
	}
	requestID := normalizedStudioUUID(request.RequestID)
	if requestID == "" {
		accountBridgeReply(w, http.StatusBadRequest, accountUnavailable("invalid_request_id"))
		return
	}
	if !b.begin() {
		accountBridgeReply(w, http.StatusConflict, accountUnavailable("account_busy"))
		return
	}
	defer b.end()
	ctx, cancel := context.WithTimeout(r.Context(), accountProjectTimeout)
	defer cancel()
	account, code := b.setupProjectAccount(ctx)
	if code != "" {
		accountBridgeReply(w, accountProjectHTTPStatus(code), accountUnavailable(code))
		return
	}
	// Separate bridges and simultaneous client retries share the same receipts.
	accountSetupProjectMu.Lock()
	defer accountSetupProjectMu.Unlock()
	response, code := b.downloadSetupProject(ctx, requestID, account.UID)
	if code != "" {
		status := accountProjectHTTPStatus(code)
		if code == "setup_project_conflict" || code == "account_changed" {
			status = http.StatusConflict
		}
		accountBridgeReply(w, status, accountUnavailable(code))
		return
	}
	response.AccountUID = account.UID
	accountBridgeReply(w, http.StatusOK, response)
}

func (b *accountBridge) setupProjectAccount(ctx context.Context) (localAccountStatus, string) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	data, err := b.run(ctx, "account", "--json")
	if errors.Is(err, errAccountCLIMissing) {
		return localAccountStatus{}, "cli_unavailable"
	}
	var account localAccountStatus
	if err != nil || len(data) > 16384 || json.Unmarshal(data, &account) != nil || !validAccountStatus(account) {
		return localAccountStatus{}, "account_unavailable"
	}
	if account.Status == "signed_out" {
		return localAccountStatus{}, "sign_in_required"
	}
	if account.Status != "signed_in" {
		return localAccountStatus{}, "account_unavailable"
	}
	return account, ""
}

func accountSetupProjectKey(uid, requestID string) string {
	hash := sha256.Sum256([]byte(uid + "\x00" + requestID))
	return hex.EncodeToString(hash[:])
}

func accountSetupReceiptRoot() (*os.Root, error) {
	studio, err := companionDestinationStudioRoot()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(studio)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir("AccountSetup", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat("AccountSetup")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Account setup history is unavailable.")
	}
	return root.OpenRoot("AccountSetup")
}

func readAccountSetupReceipt(root *os.Root, name, key, requestID string) (accountSetupProjectReceipt, error) {
	var receipt accountSetupProjectReceipt
	info, err := root.Lstat(name)
	if err != nil {
		return receipt, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 4096 {
		return receipt, errors.New("Invalid account setup record.")
	}
	file, err := root.Open(name)
	if err != nil {
		return receipt, err
	}
	defer file.Close()
	if json.NewDecoder(io.LimitReader(file, 4096)).Decode(&receipt) != nil || receipt.Version != 1 || receipt.Key != key || receipt.RequestID != requestID || receipt.Files < 0 || receipt.Files > 20000 {
		return receipt, errors.New("Invalid account setup record.")
	}
	return receipt, nil
}

func writeAccountSetupReceipt(root *os.Root, receipt accountSetupProjectReceipt) error {
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	name := ".pending-" + randomUUIDString()
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return errors.New("Could not save the account setup record.")
	}
	return root.Rename(name, receipt.Key+".json")
}

func accountSetupReceiptCapacity(root *os.Root) bool {
	directory, err := root.Open(".")
	if err != nil {
		return false
	}
	defer directory.Close()
	entries, err := directory.ReadDir(1025)
	return (err == nil || errors.Is(err, io.EOF)) && len(entries) < 1024
}

func (b *accountBridge) downloadSetupProject(ctx context.Context, requestID, uid string) (accountProjectResponse, string) {
	if ctx.Err() != nil {
		return accountProjectResponse{}, "canceled"
	}
	key := accountSetupProjectKey(uid, requestID)
	root, err := accountSetupReceiptRoot()
	if err != nil {
		return accountProjectResponse{}, "setup_project_unavailable"
	}
	defer root.Close()
	parent, _, err := managedCompanionDestination()
	if err != nil {
		return accountProjectResponse{}, "invalid_output"
	}
	// This fixed destination is reserved before export. It is never overwritten
	// or renamed, so a lost response cannot turn a retry into another local copy.
	destination := filepath.Join(parent, "Glowbom "+key[:32])
	receipt, err := readAccountSetupReceipt(root, key+".json", key, requestID)
	if errors.Is(err, os.ErrNotExist) {
		if !accountSetupReceiptCapacity(root) {
			return accountProjectResponse{}, "setup_project_unavailable"
		}
		if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
			return accountProjectResponse{}, "setup_project_conflict"
		}
		receipt = accountSetupProjectReceipt{Version: 1, Key: key, RequestID: requestID}
		if err := writeAccountSetupReceipt(root, receipt); err != nil {
			return accountProjectResponse{}, "setup_project_unavailable"
		}
	} else if err != nil {
		return accountProjectResponse{}, "setup_project_unavailable"
	}
	project, existingErr := os.OpenRoot(destination)
	if existingErr == nil {
		defer project.Close()
		info, err := os.Lstat(destination)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return accountProjectResponse{}, "setup_project_conflict"
		}
		marker, err := readAccountSetupReceipt(project, accountSetupMarker, key, requestID)
		if err != nil || !marker.Complete || marker.Files < 1 || !validAccountSetupProject(destination) {
			return accountProjectResponse{}, "setup_project_conflict"
		}
		current, code := b.setupProjectAccount(ctx)
		if code != "" {
			return accountProjectResponse{}, code
		}
		if current.UID != uid {
			return accountProjectResponse{}, "account_changed"
		}
		// A marker written after account verification recovers the narrow crash
		// window before the separate private receipt was saved.
		receipt = marker
		if err := writeAccountSetupReceipt(root, receipt); err != nil {
			return accountProjectResponse{}, "setup_project_unavailable"
		}
		return accountSetupProjectResponse(destination, receipt.Files), ""
	}
	if !errors.Is(existingErr, os.ErrNotExist) || receipt.Complete {
		return accountProjectResponse{}, "setup_project_conflict"
	}
	output, runErr := b.run(ctx, "export", "--output", destination)
	result, code := accountProjectResult(output, runErr, ctx.Err(), destination)
	if code != "" {
		return accountProjectResponse{}, code
	}
	if filepath.Clean(result.Path) != destination || !validAccountSetupProject(destination) {
		return accountProjectResponse{}, "export_failed"
	}
	current, code := b.setupProjectAccount(ctx)
	if code != "" {
		return accountProjectResponse{}, code
	}
	if current.UID != uid {
		return accountProjectResponse{}, "account_changed"
	}
	project, err = os.OpenRoot(destination)
	if err != nil {
		return accountProjectResponse{}, "setup_project_conflict"
	}
	defer project.Close()
	receipt.Complete, receipt.Files = true, result.Files
	data, _ := json.Marshal(receipt)
	marker, err := project.OpenFile(accountSetupMarker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return accountProjectResponse{}, "setup_project_conflict"
	}
	_, writeErr := marker.Write(data)
	syncErr := marker.Sync()
	closeErr := marker.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return accountProjectResponse{}, "setup_project_unavailable"
	}
	if err := writeAccountSetupReceipt(root, receipt); err != nil {
		return accountProjectResponse{}, "setup_project_unavailable"
	}
	return accountSetupProjectResponse(destination, receipt.Files), ""
}

func validAccountSetupProject(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return false
	}
	data, ok := readAccountProjectFile(path, "glowbom.json", 64*1024)
	var manifest map[string]json.RawMessage
	return ok && json.Unmarshal(data, &manifest) == nil && manifest != nil
}

func accountSetupProjectResponse(path string, files int) accountProjectResponse {
	prompt, drawing, drawingType := savedProjectInputs(path)
	name := savedProjectFolderName(path)
	if name == "" {
		name = "Your saved project"
	}
	return accountProjectResponse{Version: 1, Path: path, Name: name, Files: files, Prompt: prompt, Drawing: drawing, DrawingType: drawingType}
}
