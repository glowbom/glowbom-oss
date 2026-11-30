package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const existingFolderProjectKind = "existing"

var errInvalidFolderDescriptor = errors.New("The selected folder has an invalid glowbom.json. Correct the file and try again.")

// Inspect the selected descriptor without following it outside the folder.
func readProjectDescriptor(path string) (*GlowbomProject, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat("glowbom.json")
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, errInvalidFolderDescriptor
	}
	file, err := root.Open("glowbom.json")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errInvalidFolderDescriptor
	}
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	var project *GlowbomProject
	if len(data) > 1<<20 || json.Unmarshal(data, &project) != nil || project == nil {
		return nil, errInvalidFolderDescriptor
	}
	return project, nil
}

func readFolderProject(path string) (*GlowbomProject, error) {
	project, err := readProjectDescriptor(path)
	if err == nil && strings.TrimSpace(project.Name) == "" {
		return nil, errInvalidFolderDescriptor
	}
	return project, err
}

func createExistingFolderDescriptor(path string) error {
	name := filepath.Base(path)
	if strings.TrimSpace(name) == "" {
		return errors.New("Give the folder a name before opening it.")
	}
	// An older Studio identity can survive deletion of the main descriptor.
	fields, _, err := readStudioProjectState(path)
	if err != nil {
		return err
	}
	id := normalizedStudioUUID(studioJSONString(fields, "projectID"))
	if id == "" {
		if _, exists := fields["projectID"]; exists {
			return errors.New("The saved Studio project identity is invalid.")
		}
		id = strings.ToUpper(randomUUIDString())
	}
	stamp := time.Now().UTC().Format(time.RFC3339)
	descriptor := struct {
		GlowbomProject
		ProjectID string `json:"projectID"`
	}{
		GlowbomProject: GlowbomProject{
			Kind: existingFolderProjectKind, Name: name, Version: "1.0.0",
			Targets: map[string]Target{}, CreatedAt: stamp, UpdatedAt: stamp,
		},
		ProjectID: id,
	}
	data, err := json.MarshalIndent(descriptor, "", "  ")
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	// Create exclusively so a competing writer's descriptor always survives.
	const filename = "glowbom.json"
	file, err := root.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	created, statErr := file.Stat()
	_, writeErr := file.Write(append(data, '\n'))
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(statErr, writeErr, syncErr, closeErr); err != nil {
		if current, readErr := root.Lstat(filename); readErr == nil && created != nil && os.SameFile(created, current) {
			_ = root.Remove(filename)
		}
		return err
	}
	return nil
}

func openProjectFolderInGlowbom(path string) (string, *GlowbomProject, error) {
	if !filepath.IsAbs(path) {
		return "", nil, errors.New("Choose an existing folder using its full path.")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, errors.New("The selected folder could not be opened. Check its location and permissions.")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() || filepath.Dir(path) == path {
		return "", nil, errors.New("Choose a project folder.")
	}
	studioProjectMu.Lock()
	defer studioProjectMu.Unlock()
	project, err := readFolderProject(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := createExistingFolderDescriptor(path); err != nil && !errors.Is(err, os.ErrExist) {
			return "", nil, err
		}
		project, err = readFolderProject(path)
	}
	if err != nil {
		return "", nil, err
	}
	if _, err := registerStudioFolderLocked(path, true); err != nil {
		return "", nil, err
	}
	return path, project, nil
}

func openCodeProjectOpenFolderHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request struct {
		Path string `json:"path"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"success": false, "error": "Choose a project folder."})
		return
	}
	path, project, err := openProjectFolderInGlowbom(request.Path)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]any{"success": false, "error": err.Error()})
		return
	}
	writeJSON(w, projectOpenResponse(path, project))
}
