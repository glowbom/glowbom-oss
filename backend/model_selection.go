package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"unicode"
)

// Model IDs include the connection so equal display names never change routes.
type modelSelectionPreferences struct {
	Revision    uint64 `json:"revision"`
	SharedModel string `json:"sharedModel"`
	BuildModel  string `json:"buildModel"`
}

const maxModelSelectionRevision = 1<<53 - 1

var modelSelectionMu sync.Mutex

func modelSelectionPreferencesPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("could not find the home folder")
	}
	return filepath.Join(home, ".glowbom", "model-selection.json"), nil
}

func validModelSelectionID(id string) bool {
	if !validBookModelID(id) {
		return false
	}
	for _, r := range id {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func validModelSelectionPreferences(value modelSelectionPreferences) bool {
	return value.Revision > 0 && value.Revision <= maxModelSelectionRevision && validModelSelectionID(value.SharedModel) && validModelSelectionID(value.BuildModel) &&
		(value.SharedModel == "" || bookModelEligible(value.SharedModel))
}

func readModelSelectionPreferences() (modelSelectionPreferences, error) {
	modelSelectionMu.Lock()
	defer modelSelectionMu.Unlock()
	return readModelSelectionPreferencesUnlocked()
}

func readModelSelectionPreferencesUnlocked() (modelSelectionPreferences, error) {
	var value modelSelectionPreferences
	path, err := modelSelectionPreferencesPath()
	if err != nil {
		return value, err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	defer file.Close()
	if stat, err := file.Stat(); err != nil || stat.Size() > 4096 {
		return value, errors.New("saved model choices could not be read")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 4097))
	if err := decoder.Decode(&value); err != nil || decoder.Decode(new(any)) != io.EOF || !validModelSelectionPreferences(value) {
		return modelSelectionPreferences{}, errors.New("saved model choices could not be read")
	}
	return value, nil
}

func saveModelSelectionPreferencesUnlocked(value modelSelectionPreferences) error {
	path, err := modelSelectionPreferencesPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".model-selection-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(value); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func modelSelectionSettingsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		value, err := readModelSelectionPreferences()
		if err != nil {
			http.Error(w, "Could not read your saved model choices. Try again.", http.StatusInternalServerError)
			return
		}
		writeJSON(w, value)
		return
	}
	if r.Method != http.MethodPatch {
		w.Header().Set("Allow", "GET, PATCH")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Revision    *uint64 `json:"revision"`
		SharedModel *string `json:"sharedModel"`
		BuildModel  *string `json:"buildModel"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF || request.Revision == nil || *request.Revision >= maxModelSelectionRevision ||
		(request.SharedModel == nil && request.BuildModel == nil) ||
		(request.SharedModel != nil && (!validModelSelectionID(*request.SharedModel) || *request.SharedModel != "" && !bookModelEligible(*request.SharedModel))) ||
		(request.BuildModel != nil && !validModelSelectionID(*request.BuildModel)) {
		http.Error(w, "Choose valid models and reload the current choices before saving.", http.StatusBadRequest)
		return
	}
	modelSelectionMu.Lock()
	defer modelSelectionMu.Unlock()
	value, err := readModelSelectionPreferencesUnlocked()
	if err != nil {
		http.Error(w, "Could not read your saved model choices. Your choices were not replaced.", http.StatusInternalServerError)
		return
	}
	if value.Revision != *request.Revision {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		writeJSON(w, value)
		return
	}
	if request.SharedModel != nil {
		value.SharedModel = *request.SharedModel
	}
	if request.BuildModel != nil {
		value.BuildModel = *request.BuildModel
	}
	value.Revision++
	if err := saveModelSelectionPreferencesUnlocked(value); err != nil {
		http.Error(w, "Could not save your model choices. Try again.", http.StatusInternalServerError)
		return
	}
	writeJSON(w, value)
}

type modelSelectionSnapshotKey struct{}

type modelSelectionSnapshot struct {
	preferences modelSelectionPreferences
	err         error
}

// Capture once when work starts. Later settings changes affect later work.
func captureModelSelection(ctx context.Context) context.Context {
	if _, ok := ctx.Value(modelSelectionSnapshotKey{}).(modelSelectionSnapshot); ok {
		return ctx
	}
	preferences, err := readModelSelectionPreferences()
	return context.WithValue(ctx, modelSelectionSnapshotKey{}, modelSelectionSnapshot{preferences, err})
}

func modelSelectionForContext(ctx context.Context) (modelSelectionPreferences, error) {
	if snapshot, ok := ctx.Value(modelSelectionSnapshotKey{}).(modelSelectionSnapshot); ok {
		return snapshot.preferences, snapshot.err
	}
	return readModelSelectionPreferences()
}
