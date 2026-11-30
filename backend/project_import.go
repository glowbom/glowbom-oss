package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var projectImportMu sync.Mutex

type projectImportExisting struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Prompt      string `json:"prompt,omitempty"`
	Drawing     string `json:"drawing,omitempty"`
	DrawingType string `json:"drawingType,omitempty"`
}

type projectImportResponse struct {
	Success       bool                   `json:"success"`
	Recognized    bool                   `json:"recognized"`
	Name          string                 `json:"name,omitempty"`
	Path          string                 `json:"path,omitempty"`
	DefaultParent string                 `json:"defaultParent,omitempty"`
	Translations  []string               `json:"translations"`
	HasIcon       bool                   `json:"hasIcon"`
	IconIsStarter bool                   `json:"iconIsStarter,omitempty"`
	Existing      *projectImportExisting `json:"existing,omitempty"`
	Warnings      []string               `json:"warnings,omitempty"`
	Prompt        string                 `json:"prompt,omitempty"`
	Drawing       string                 `json:"drawing,omitempty"`
	DrawingType   string                 `json:"drawingType,omitempty"`
}

type projectImportReceipt struct {
	RequestID   string `json:"requestId"`
	PayloadHash string `json:"payloadHash"`
	ContentHash string `json:"contentHash"`
	ProjectID   string `json:"projectId"`
	Path        string `json:"path"`
	Name        string `json:"name"`
	Complete    bool   `json:"complete"`
}

func projectImportFailure(w http.ResponseWriter, status int, code, message string) {
	w.WriteHeader(status)
	writeJSON(w, map[string]any{"success": false, "code": code, "error": message})
}

func projectImportHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if token := glowbomServerToken(); token == "" || !hasValidGlowbomServerToken(r, token) {
		projectImportFailure(w, 401, "authentication_required", "Reopen Glowbom to import this project.")
		return
	}
	if !isAllowedOrigin(r, glowbomAllowedOrigins()) {
		projectImportFailure(w, 403, "origin_denied", "This request is not allowed.")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		projectImportFailure(w, 405, "method_not_allowed", "Use POST to import a project.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, projectImportZIPLimit+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
		projectImportFailure(w, 413, "upload_invalid", "Choose one ZIP smaller than 32 MB.")
		return
	}
	defer r.MultipartForm.RemoveAll()
	files := r.MultipartForm.File["file"]
	if len(files) != 1 || len(r.MultipartForm.File) != 1 || files[0].Size > projectImportZIPLimit {
		projectImportFailure(w, 400, "upload_invalid", "Choose one Glowbom project ZIP.")
		return
	}
	for _, values := range r.MultipartForm.Value {
		if len(values) != 1 || len(values[0]) > 4096 {
			projectImportFailure(w, 400, "upload_invalid", "The import options are invalid.")
			return
		}
	}
	source, err := files[0].Open()
	if err != nil {
		projectImportFailure(w, 400, "upload_invalid", "The ZIP could not be read. Choose it again.")
		return
	}
	data, err := io.ReadAll(io.LimitReader(source, projectImportZIPLimit+1))
	_ = source.Close()
	if err != nil || len(data) > projectImportZIPLimit {
		projectImportFailure(w, 413, "upload_invalid", "Choose a ZIP smaller than 32 MB.")
		return
	}
	archive, err := inspectProjectImport(r.Context(), data)
	if err != nil {
		projectImportFailure(w, 422, "invalid_project", err.Error())
		return
	}
	if archive == nil {
		if r.URL.Path == "/project-import/create" {
			projectImportFailure(w, 422, "not_glowbom_project", "This ZIP does not contain a Glowbom project.")
		} else {
			writeJSON(w, projectImportResponse{Success: true, Translations: []string{}})
		}
		return
	}
	if r.URL.Path == "/project-import/inspect" {
		parent, _, err := managedCompanionDestination()
		if err != nil {
			projectImportFailure(w, 503, "destination_unavailable", "Glowbom could not prepare its project folder. Check available storage and try again.")
			return
		}
		response := archive.response()
		response.DefaultParent = parent
		projectImportMu.Lock()
		response.Existing, err = findExistingProjectImport(archive.ContentHash)
		projectImportMu.Unlock()
		if err != nil {
			projectImportFailure(w, 503, "import_history_unavailable", "Glowbom could not check earlier imports. Try again before creating another copy.")
			return
		}
		writeJSON(w, response)
		return
	}
	if r.URL.Path != "/project-import/create" {
		projectImportFailure(w, 404, "not_found", "Unknown import action.")
		return
	}
	requestID := normalizedStudioUUID(r.FormValue("requestId"))
	if requestID == "" {
		projectImportFailure(w, 400, "invalid_request_id", "Start a new import before saving the project.")
		return
	}
	name := r.FormValue("name")
	if name == "" {
		name = archive.Name
	}
	if name != projectImportSafeName(name) || name == "" {
		projectImportFailure(w, 400, "invalid_name", "Use a project name up to 100 bytes without slashes or special filename characters.")
		return
	}
	parent := r.FormValue("parent")
	if parent == "" {
		parent, _, err = managedCompanionDestination()
	} else {
		parent, err = accountProjectParent(parent)
	}
	if err != nil {
		projectImportFailure(w, 400, "invalid_parent", "Choose an existing folder for the imported project.")
		return
	}
	projectImportMu.Lock()
	defer projectImportMu.Unlock()
	response, code, err := createProjectImport(r.Context(), archive, parent, name, requestID)
	if err != nil {
		status := 503
		if code == "request_changed" || code == "import_conflict" {
			status = 409
		}
		projectImportFailure(w, status, code, err.Error())
		return
	}
	writeJSON(w, response)
}

func (a *projectImportArchive) response() projectImportResponse {
	return projectImportResponse{Success: true, Recognized: true, Name: a.Name, Translations: a.Translations,
		HasIcon: a.HasIcon, IconIsStarter: a.StarterIcon, Warnings: a.Warnings}
}

func projectImportReceiptRoot() (*os.Root, error) {
	studio, err := companionDestinationStudioRoot()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(studio)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir("ProjectImports", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat("ProjectImports")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("Import history is unavailable.")
	}
	return root.OpenRoot("ProjectImports")
}

func readProjectImportReceipt(root *os.Root, name string) (projectImportReceipt, error) {
	var receipt projectImportReceipt
	info, err := root.Lstat(name)
	if err != nil {
		return receipt, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return receipt, errors.New("Invalid import record.")
	}
	file, err := root.Open(name)
	if err != nil {
		return receipt, err
	}
	defer file.Close()
	err = json.NewDecoder(io.LimitReader(file, 16<<10)).Decode(&receipt)
	if err == nil && (normalizedStudioUUID(receipt.RequestID) == "" || normalizedStudioUUID(receipt.ProjectID) == "" || !filepath.IsAbs(receipt.Path) || len(receipt.PayloadHash) != 64 || len(receipt.ContentHash) != 64) {
		err = errors.New("Invalid import record.")
	}
	return receipt, err
}

func writeProjectImportReceipt(root *os.Root, receipt projectImportReceipt) error {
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
		return errors.New("Could not save the import record.")
	}
	return root.Rename(name, receipt.RequestID+".json")
}

func projectImportIsInstalled(receipt projectImportReceipt) bool {
	if info, err := os.Lstat(receipt.Path); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	root, err := os.OpenRoot(receipt.Path)
	if err != nil {
		return false
	}
	defer root.Close()
	saved, err := readProjectImportReceipt(root, ".glowbom/project-import.json")
	if err != nil || saved.RequestID != receipt.RequestID || saved.ProjectID != receipt.ProjectID || saved.PayloadHash != receipt.PayloadHash || !saved.Complete {
		return false
	}
	state, _, err := readStudioProjectState(receipt.Path)
	return err == nil && studioJSONString(state, "projectID") == receipt.ProjectID
}

func projectImportHasStaticPrototype(project string) bool {
	root, err := os.OpenRoot(project)
	if err != nil {
		return false
	}
	defer root.Close()
	receipt, err := readProjectImportReceipt(root, ".glowbom/project-import.json")
	return err == nil && receipt.Complete
}

func findExistingProjectImport(contentHash string) (*projectImportExisting, error) {
	root, err := projectImportReceiptRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(projectImportEntryLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > projectImportEntryLimit {
		return nil, errors.New("Import history is full.")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if normalizedStudioUUID(strings.TrimSuffix(entry.Name(), ".json")) == "" {
			continue
		}
		receipt, err := readProjectImportReceipt(root, entry.Name())
		if err != nil {
			return nil, err
		}
		if receipt.ContentHash == contentHash && projectImportIsInstalled(receipt) {
			name := receipt.Name
			if project, err := LoadProject(filepath.Join(receipt.Path, "glowbom.json")); err == nil && project.Name != "" {
				name = project.Name
			}
			prompt, drawing, drawingType := savedProjectInputs(receipt.Path)
			return &projectImportExisting{Path: receipt.Path, Name: name, Prompt: prompt, Drawing: drawing, DrawingType: drawingType}, nil
		}
	}
	return nil, nil
}

func createProjectImport(ctx context.Context, archive *projectImportArchive, parent, name, requestID string) (projectImportResponse, string, error) {
	failure := func(code, message string) (projectImportResponse, string, error) {
		return projectImportResponse{}, code, errors.New(message)
	}
	root, err := projectImportReceiptRoot()
	if err != nil {
		return failure("import_history_unavailable", "Glowbom could not save the import record. Check available storage and try again.")
	}
	defer root.Close()
	payload, _ := json.Marshal([]string{archive.ArchiveHash, parent, name})
	payloadHash := projectImportHash(payload)
	receipt, err := readProjectImportReceipt(root, requestID+".json")
	if err == nil && receipt.PayloadHash != payloadHash {
		return failure("request_changed", "This import request has changed. Start a new import to keep both projects safe.")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return failure("import_history_unavailable", "Glowbom could not read this import record. Keep the ZIP and try again.")
	}
	if errors.Is(err, os.ErrNotExist) {
		destination, err := unusedProjectImportDestination(parent, name)
		if err != nil {
			return failure("import_conflict", err.Error())
		}
		receipt = projectImportReceipt{RequestID: requestID, PayloadHash: payloadHash, ContentHash: archive.ContentHash,
			ProjectID: normalizedStudioUUID(randomUUIDString()), Path: destination, Name: filepath.Base(destination)}
		if err := writeProjectImportReceipt(root, receipt); err != nil {
			return failure("import_history_unavailable", "Glowbom could not save this import request. Check storage and try again.")
		}
	}
	if !projectImportIsInstalled(receipt) {
		if receipt.Complete {
			return failure("import_conflict", "This imported project was moved, removed, or changed. Choose Import a copy to save the ZIP in a new folder.")
		}
		if _, err := os.Lstat(receipt.Path); !errors.Is(err, os.ErrNotExist) {
			return failure("import_conflict", "The import folder already exists or an earlier import stopped before finishing. Your files are unchanged. Choose Import a copy to use another folder.")
		}
		files, err := archive.installFiles(receipt)
		if err != nil {
			return failure("invalid_project", err.Error())
		}
		parentRoot, err := os.OpenRoot(parent)
		if err != nil {
			return failure("destination_unavailable", "The chosen folder could not be opened. Check its permissions and try again.")
		}
		err = installStarterProject(ctx, parentRoot, filepath.Base(receipt.Path), files)
		_ = parentRoot.Close()
		if err != nil {
			return failure("import_interrupted", "The project could not finish importing. Keep the ZIP and retry this import.")
		}
	}
	if _, err := registerStudioProject(receipt.Path); err != nil {
		return failure("registration_unavailable", "The project files are saved, but Glowbom could not add them to your projects. Retry this import to finish.")
	}
	receipt.Complete = true
	if err := writeProjectImportReceipt(root, receipt); err != nil {
		return failure("import_history_unavailable", "The project files are saved. Retry this import to confirm the result.")
	}
	response := archive.response()
	response.Path, response.Name = receipt.Path, receipt.Name
	response.Prompt, response.Drawing, response.DrawingType = savedProjectInputs(receipt.Path)
	return response, "", nil
}

func unusedProjectImportDestination(parent, name string) (string, error) {
	for i := 1; i <= 1000; i++ {
		candidate := name
		if i > 1 {
			suffix := fmt.Sprintf(" %d", i)
			for len(candidate)+len(suffix) > 100 {
				runes := []rune(candidate)
				candidate = string(runes[:len(runes)-1])
			}
			candidate = strings.TrimSpace(candidate) + suffix
		}
		destination, err := sketchProjectDestination(parent, candidate)
		if err != nil {
			return "", err
		}
		if _, err := os.Lstat(destination); errors.Is(err, os.ErrNotExist) {
			return destination, nil
		} else if err != nil {
			return "", errors.New("The chosen folder could not be checked. Choose another folder.")
		}
	}
	return "", errors.New("Choose a different name for the imported project.")
}

func (a *projectImportArchive) installFiles(receipt projectImportReceipt) ([]starterProjectFile, error) {
	files := make(map[string][]byte, len(a.Files)+5)
	for name, data := range a.Files {
		files[name] = data
	}
	provenance := ".glowbom/import-source/" + strings.ToLower(receipt.ProjectID) + "/"
	for name := range files {
		if strings.HasPrefix(name, provenance) {
			return nil, errProjectImportInvalid
		}
	}
	files[provenance+"glowbom.json"] = files["glowbom.json"]
	manifest := make(map[string]json.RawMessage, len(a.Manifest)+4)
	for key, value := range a.Manifest {
		manifest[key] = value
	}
	for key, value := range map[string]string{"name": receipt.Name, "displayName": receipt.Name, "projectUUID": receipt.ProjectID, "prototypePath": "prototype/index.html"} {
		manifest[key], _ = json.Marshal(value)
	}
	if len(manifest["createdAt"]) == 0 {
		manifest["createdAt"], _ = json.Marshal(time.Now().UTC().Format(time.RFC3339))
	}
	if promptPath, _ := a.referencedFile("promptPath"); promptPath == "" {
		if prompt := studioJSONString(a.Manifest, "prompt"); prompt != "" {
			files[provenance+"prompt.txt"] = []byte(prompt)
			manifest["promptPath"], _ = json.Marshal(provenance + "prompt.txt")
		}
	}
	if previous := files["prototype/index.html"]; a.Prototype != "prototype/index.html" && len(previous) > 0 && !bytes.Equal(previous, a.Files[a.Prototype]) {
		files[provenance+"previous-prototype.html"] = previous
	}
	files["prototype/index.html"] = a.Files[a.Prototype]
	icon, _ := a.referencedFile("iconPath")
	if icon == "" && len(files["icon.png"]) > 0 {
		icon = "icon.png"
	}
	if a.StarterIcon {
		files[provenance+"template-icon.png"] = files[icon]
		delete(files, icon)
		delete(manifest, "iconPath")
		if projectImportHash(files["icon.png"]) == projectImportStarterIcon {
			delete(files, "icon.png")
		}
	} else if a.HasIcon && icon != "icon.png" {
		if previous := files["icon.png"]; len(previous) > 0 && !bytes.Equal(previous, files[icon]) {
			files[provenance+"previous-icon.png"] = previous
		}
		files["icon.png"] = files[icon]
	}
	for _, name := range []string{".glowbom/studio.json", ".glowbom/project-import.json"} {
		if data, exists := files[name]; exists {
			files[provenance+filepath.Base(name)] = data
		}
	}
	state := map[string]json.RawMessage{}
	if data := files[".glowbom/studio.json"]; len(data) > 0 && (json.Unmarshal(data, &state) != nil || state == nil) {
		return nil, errors.New("The ZIP contains invalid Studio project metadata.")
	}
	state["projectID"], _ = json.Marshal(receipt.ProjectID)
	files[".glowbom/studio.json"], _ = json.Marshal(state)
	files["glowbom.json"], _ = json.Marshal(manifest)
	receipt.Complete = true
	marker, _ := json.Marshal(receipt)
	delete(files, ".glowbom/project-import.json")
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]starterProjectFile, 0, len(files)+1)
	for _, name := range names {
		mode := os.FileMode(0644)
		if name == "android/gradlew" {
			mode = 0755
		}
		result = append(result, starterProjectFile{name: filepath.FromSlash(name), data: files[name], mode: mode})
	}
	// This final marker distinguishes a fully written import from a partial folder.
	result = append(result, starterProjectFile{name: ".glowbom/project-import.json", data: marker, mode: 0600})
	return result, nil
}
