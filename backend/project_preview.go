package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type previewTarget struct {
	TranslationID          string   `json:"translationId,omitempty"`
	TranslationDescription string   `json:"translationDescription,omitempty"`
	Target                 string   `json:"target"`
	Name                   string   `json:"name"`
	Directory              string   `json:"directory"`
	Command                []string `json:"command,omitempty"`
	Description            string   `json:"description,omitempty"`
	Preset                 string   `json:"preset,omitempty"`
	PreviewMode            string   `json:"previewMode,omitempty"`
	PreviewNotes           string   `json:"previewNotes,omitempty"`
	CanOpenFolder          bool     `json:"canOpenFolder"`
	CanOpenTerminal        bool     `json:"canOpenTerminal"`
	Revision               string   `json:"revision,omitempty"`
	Kind                   string   `json:"kind"`
	Available              bool     `json:"available"`
	NeedsInstall           bool     `json:"needsInstall"`
	Reason                 string   `json:"reason,omitempty"`
	Status                 string   `json:"status"`
	ID                     string   `json:"id,omitempty"`
	URL                    string   `json:"url,omitempty"`
	Error                  string   `json:"error,omitempty"`
	Logs                   []string `json:"logs,omitempty"`
	directory              string
	cli                    string
}

type previewRequest struct {
	ProjectRoot bool               `json:"projectRoot"`
	Editor      string             `json:"editor"`
	Path        string             `json:"path"`
	Target      string             `json:"target"`
	Action      string             `json:"action"`
	Install     bool               `json:"install"`
	ID          string             `json:"id"`
	Config      *previewDefinition `json:"config"`
}

type previewDefinition struct {
	TranslationID          string   `json:"translationId,omitempty"`
	TranslationDescription string   `json:"translationDescription,omitempty"`
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Directory              string   `json:"directory"`
	Command                []string `json:"command,omitempty"`
	Description            string   `json:"description,omitempty"`
	Preset                 string   `json:"preset,omitempty"`
	PreviewMode            string   `json:"previewMode,omitempty"`
	PreviewNotes           string   `json:"previewNotes,omitempty"`
}

func readPreviewDefinitions(project string) ([]previewDefinition, error) {
	state, err := readProjectStackRegistry(project)
	return state.targets, err
}

func readSavedPreviewDefinitions(project string) ([]previewDefinition, error) {
	defs := []previewDefinition{{ID: "prototype", Name: "Prototype", Directory: "prototype"}, {ID: "web", Name: "Web", Directory: "web"}}
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(".glowbom/previews.json")
	if errors.Is(err, os.ErrNotExist) {
		return defs, nil
	}
	if err != nil {
		return nil, errors.New("Could not read the project's preview settings.")
	}
	defer f.Close()
	var custom []previewDefinition
	if err := json.NewDecoder(io.LimitReader(f, 64*1024)).Decode(&custom); err != nil || len(custom) > 20 {
		return nil, errors.New("Fix .glowbom/previews.json before using previews.")
	}
	seen := map[string]bool{"prototype": true, "web": true}
	for _, d := range custom {
		if err := validatePreviewDefinition(d); err != nil || seen[d.ID] {
			return nil, errors.New("Invalid custom preview settings.")
		}
		seen[d.ID] = true
		defs = append(defs, d)
	}
	return defs, nil
}

func isDefaultTranslation(id string) bool {
	return id == "prototype" || id == "swiftui" || id == "kotlin" || id == "nextjs"
}

func validatePreviewDefinition(d previewDefinition) error {
	if (d.TranslationID != "" && (!chatStackIDPattern.MatchString(d.TranslationID) || isDefaultTranslation(d.TranslationID))) || len(d.TranslationDescription) > 8000 || strings.ContainsRune(d.TranslationDescription, 0) {
		return errors.New("Enter valid prototype translation settings.")
	}
	if d.PreviewMode != "" && d.PreviewMode != "auto" && d.PreviewMode != "command" && d.PreviewMode != "none" {
		return errors.New("Choose automatic, command, or no browser preview.")
	}
	if len(d.PreviewNotes) > 2000 || strings.ContainsRune(d.PreviewNotes, 0) {
		return errors.New("Keep preview notes under 2,000 bytes.")
	}
	if d.PreviewMode == "command" && len(d.Command) == 0 {
		return errors.New("Enter a preview command using {host} and {port}.")
	}
	if (d.PreviewMode == "auto" || d.PreviewMode == "none") && len(d.Command) != 0 {
		return errors.New("Use command preview mode to save a launch command.")
	}
	if len(d.Description) > 8000 || strings.ContainsRune(d.Description, 0) || len(d.Preset) > 80 {
		return errors.New("Keep the stack description under 8,000 bytes.")
	}
	if !strings.HasPrefix(d.ID, "custom-") || strings.ContainsAny(d.ID, "/\\") || len(d.ID) > 80 || strings.TrimSpace(d.Name) == "" || len(d.Name) > 80 {
		return errors.New("Give the custom preview a name.")
	}
	if d.Directory == "" || filepath.IsAbs(d.Directory) || !filepath.IsLocal(d.Directory) {
		return errors.New("Choose a folder inside the project.")
	}
	if len(d.Command) > 0 {
		joined := strings.Join(d.Command, " ")
		if len(d.Command) > 64 || len(joined) > 4096 || strings.ContainsRune(joined, 0) || strings.TrimSpace(d.Command[0]) == "" {
			return errors.New("Invalid preview command.")
		}
		arguments := strings.Join(d.Command[1:], " ")
		if !strings.Contains(arguments, "{host}") || !strings.Contains(arguments, "{port}") {
			return errors.New("The command must include {host} and {port} so Glowbom can select a local address.")
		}
	}
	return nil
}

func savePreviewDefinitions(project string, defs []previewDefinition) error {
	data, err := json.MarshalIndent(defs[2:], "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > 64*1024 {
		return errors.New("Preview settings are too large.")
	}
	return writePreviewSettings(project, "previews.json", data)
}

func writePreviewSettings(project, name string, data []byte) error {
	root, err := os.OpenRoot(project)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(".glowbom", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	folder, err := root.OpenRoot(".glowbom")
	if err != nil {
		return err
	}
	defer folder.Close()
	if info, err := folder.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return errors.New("The project's stack settings must be a regular file.")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temporary := ".stack-settings-" + randomUUIDString()
	file, err := folder.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer folder.Remove(temporary)
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return folder.Rename(temporary, name)
}

type projectPreviewManager struct {
	mu          sync.Mutex
	sessions    map[string]*previewSession
	closed      bool
	openBrowser func(context.Context, string) error
}

type previewSession struct {
	workerBin  string
	mu         sync.Mutex
	view       previewTarget
	cancel     context.CancelFunc
	server     *http.Server
	project    string
	pendingLog string
	done       chan struct{}
}

func newProjectPreviewManager() *projectPreviewManager {
	return &projectPreviewManager{sessions: make(map[string]*previewSession), openBrowser: openPreviewBrowser}
}

func previewProjectPath(raw string) (string, error) {
	p, err := normalizeExistingDirectoryPath(raw)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

func inspectPreviewTarget(project, target string) previewTarget {
	return inspectPreviewDefinition(project, previewDefinition{ID: target, Name: target, Directory: target})
}

func inspectPreviewDefinition(project string, d previewDefinition) previewTarget {
	v := previewTarget{TranslationID: d.TranslationID, TranslationDescription: d.TranslationDescription, Target: d.ID, Name: d.Name, Directory: d.Directory, Command: d.Command, Description: d.Description, Preset: d.Preset, PreviewMode: d.PreviewMode, PreviewNotes: d.PreviewNotes, Status: "stopped"}
	dir, err := filepath.EvalSymlinks(filepath.Join(project, d.Directory))
	if err != nil || !isPathWithin(project, dir) || !directoryExists(dir) {
		v.Reason = "No " + d.Directory + " folder is available inside this project."
		return v
	}
	v.directory = dir
	_, v.CanOpenTerminal = stackTerminalCommand(dir)
	_, v.CanOpenFolder = folderOpenLaunchCommand()
	// Imported HTML opens automatically. Bundled package metadata must never
	// turn that action into executing a program from the uploaded archive.
	if d.ID == "prototype" && d.Directory == "prototype" && projectImportHasStaticPrototype(project) {
		if index, err := filepath.EvalSymlinks(filepath.Join(dir, "index.html")); err == nil && isPathWithin(dir, index) {
			if info, err := os.Stat(index); err == nil && info.Mode().IsRegular() {
				v.Kind, v.Available, v.Command = "static", true, nil
				return v
			}
		}
		v.Reason = "The imported browser prototype is missing. Restore prototype/index.html to preview it."
		return v
	}
	if d.PreviewMode == "none" {
		v.Reason = "This stack runs in native tools or a terminal. It has no browser preview."
		return v
	}
	if len(d.Command) > 0 {
		v.Kind, v.Available = "custom", true
		return v
	}
	packagePath := filepath.Join(dir, "package.json")
	if info, err := os.Stat(packagePath); err == nil {
		if info.Size() > 1024*1024 {
			v.Reason = "package.json is too large to inspect."
			return v
		}
		var pkg struct {
			Dependencies    map[string]string `json:"dependencies"`
			DevDependencies map[string]string `json:"devDependencies"`
			Scripts         map[string]string `json:"scripts"`
		}
		data, err := os.ReadFile(packagePath)
		if err != nil || json.Unmarshal(data, &pkg) != nil {
			v.Reason = "Fix package.json before starting a preview."
			return v
		}
		for _, kind := range []string{"next", "vite"} {
			if pkg.Dependencies[kind] != "" || pkg.DevDependencies[kind] != "" {
				v.Kind, v.Available = kind, true
				v.cli = previewFrameworkCLI(project, dir, kind)
				v.NeedsInstall = v.cli == ""
				return v
			}
		}
		if pkg.Scripts["dev"] != "" || pkg.Scripts["start"] != "" {
			v.Reason = "This app uses a different server. Add a custom stack preview with its launch command."
			return v
		}
	}
	if index, err := filepath.EvalSymlinks(filepath.Join(dir, "index.html")); err == nil && isPathWithin(dir, index) {
		if info, err := os.Stat(index); err == nil && info.Mode().IsRegular() {
			v.Kind, v.Available = "static", true
			return v
		}
	}
	v.Reason = "Add index.html or a Next.js or Vite app to this folder to preview it."
	return v
}

func previewFrameworkCLI(project, dir, kind string) string {
	entry := filepath.Join("node_modules", "vite", "bin", "vite.js")
	if kind == "next" {
		entry = filepath.Join("node_modules", "next", "dist", "bin", "next")
	}
	for parent := dir; isPathWithin(project, parent); parent = filepath.Dir(parent) {
		candidate := filepath.Join(parent, entry)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
		if parent == project {
			break
		}
	}
	return ""
}

// A detected app such as SwiftUI or Kotlin can be opened even when it is not a saved preview.
func discoveredPreviewDefinition(project string, defs []previewDefinition, target string, removed ...removedProjectStack) *previewDefinition {
	if target == "" {
		return nil
	}
	apps, _, err := discoverProjectStacks(project, defs, removed...)
	if err != nil {
		return nil
	}
	for _, app := range apps {
		id := app.BuildTarget
		if id == "" {
			id = app.Target
		}
		if id != target && app.Directory != target {
			continue
		}
		dir := app.Directory
		if dir == "" {
			dir = id
		}
		mode := app.PreviewMode
		if mode == "" {
			mode = "none"
		}
		name := app.Name
		if name == "" {
			name = id
		}
		found := previewDefinition{ID: id, Name: name, Directory: dir, PreviewMode: mode, Preset: app.Preset, Command: app.Command}
		return &found
	}
	return nil
}

func (m *projectPreviewManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req previewRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		http.Error(w, "Invalid preview request", http.StatusBadRequest)
		return
	}
	project, err := previewProjectPath(req.Path)
	if err != nil {
		http.Error(w, "Project folder is unavailable", http.StatusBadRequest)
		return
	}
	if req.ProjectRoot {
		switch req.Action {
		case "tools":
			_, terminal := stackTerminalCommand(project)
			_, folder := folderOpenLaunchCommand()
			writeJSON(w, map[string]interface{}{"editors": installedStackEditors(), "path": project, "fileManagerLabel": stackFileManagerLabel(), "canOpenTerminal": terminal, "canOpenFolder": folder})
		case "open", "terminal":
			var err error
			if req.Action == "terminal" {
				err = openStackTerminal(project)
			} else {
				err = launchStackTool(project, req.Editor)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeJSON(w, map[string]bool{"success": true})
		default:
			http.Error(w, "Unsupported project folder action", http.StatusBadRequest)
		}
		return
	}
	if req.Action != "inspect" && req.Action != "start" && req.Action != "stop" && req.Action != "save" && req.Action != "translation-settings" && req.Action != "remove" && req.Action != "terminal" && req.Action != "discover" && req.Action != "folder" && req.Action != "tools" && req.Action != "open" && req.Action != "browser" {
		http.Error(w, "Unknown preview action", http.StatusBadRequest)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		http.Error(w, "Preview service is shutting down", http.StatusServiceUnavailable)
		return
	}
	key := project + "/" + req.Target
	// A settings edit must not prevent an existing server from being stopped.
	if req.Action == "stop" {
		if s := m.sessions[key]; s != nil && (req.ID == "" || s.snapshot().ID == req.ID) {
			m.stopSession(s)
		}
	}
	state, err := readProjectStackRegistry(project)
	defs := state.targets
	if err != nil {
		if req.Action == "stop" {
			writeJSON(w, map[string]interface{}{"targets": []previewTarget{}})
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Action == "discover" {
		apps, limited, err := discoverProjectStacks(project, defs, state.removed...)
		if err != nil {
			http.Error(w, "Could not inspect project folders.", http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]interface{}{"apps": apps, "limited": limited})
		return
	}
	if req.Action == "save" || req.Action == "translation-settings" {
		if req.Config == nil {
			http.Error(w, "Missing stack settings", http.StatusBadRequest)
			return
		}
		d := *req.Config
		if req.Action == "translation-settings" {
			d.ID = req.Target
		}
		if d.ID == "" {
			d.ID = "custom-" + randomUUIDString()
		}
		index := slices.IndexFunc(defs, func(existing previewDefinition) bool { return existing.ID == d.ID })
		if index >= 0 {
			old := defs[index]
			if req.Action == "translation-settings" {
				old.Name, old.TranslationDescription = d.Name, d.TranslationDescription
				d = old
			} else {
				d.TranslationID = old.TranslationID
				if d.TranslationDescription == "" {
					d.TranslationDescription = old.TranslationDescription
				}
			}
		} else if req.Action == "translation-settings" || slices.Contains(state.removedIDs(), d.ID) {
			http.Error(w, "This stack was removed. Reopen the project's stacks.", http.StatusConflict)
			return
		}
		if err := validatePreviewDefinition(d); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if d.Preset == "html" {
			http.Error(w, "The prototype is already the HTML and CSS stack.", http.StatusBadRequest)
			return
		}
		translationID := d.translationID()
		if slices.Contains(state.removedIDs(), translationID) || slices.ContainsFunc(defs, func(other previewDefinition) bool {
			return strings.HasPrefix(other.ID, "custom-") && other.ID != d.ID && other.translationID() == translationID
		}) {
			http.Error(w, "This translation belongs to another project stack.", http.StatusBadRequest)
			return
		}
		if index < 0 && d.Preset != "" && slices.ContainsFunc(defs, func(other previewDefinition) bool {
			return d.Preset == other.Preset && filepath.Clean(d.Directory) == filepath.Clean(other.Directory)
		}) {
			http.Error(w, "This stack was already added to that folder. Reopen Add stack to see the latest choices.", http.StatusConflict)
			return
		}

		stored := slices.IndexFunc(state.saved, func(existing previewDefinition) bool { return existing.ID == d.ID })
		changed := stored < 0 || !reflect.DeepEqual(state.saved[stored], d)
		if stored >= 0 {
			state.saved[stored] = d
		} else {
			if len(state.saved) >= 22 || (index < 0 && len(defs) >= 22) {
				http.Error(w, "Use at most 20 custom stacks", http.StatusBadRequest)
				return
			}
			state.saved = append(state.saved, d)
		}
		if changed {
			if err := savePreviewDefinitions(project, state.saved); err != nil {
				http.Error(w, "Could not save stack settings", http.StatusBadRequest)
				return
			}
		}
		if index >= 0 {
			defs[index] = d
		} else {
			defs = append(defs, d)
		}
		if req.Action == "save" && changed {
			if session := m.sessions[project+"/"+d.ID]; session != nil {
				m.stopSession(session)
			}
		}
	}
	var selected *previewDefinition
	for i := range defs {
		if defs[i].ID == req.Target {
			selected = &defs[i]
		}
	}
	if selected == nil && (req.Action == "tools" || req.Action == "open" || req.Action == "folder" || req.Action == "terminal") {
		selected = discoveredPreviewDefinition(project, defs, req.Target, state.removed...)
	}
	if req.Action != "inspect" && req.Action != "save" && req.Action != "translation-settings" && req.Action != "stop" && !(req.Action == "remove" && slices.Contains(state.removedIDs(), req.Target)) && selected == nil {
		http.Error(w, "Preview target not found", http.StatusBadRequest)
		return
	}
	if req.Action == "remove" && !strings.HasPrefix(req.Target, "custom-") {
		http.Error(w, "Built-in previews cannot be removed", http.StatusBadRequest)
		return
	}
	if req.Action == "browser" {
		session := m.sessions[key]
		if session == nil {
			http.Error(w, "Start this preview before opening it in your browser.", http.StatusConflict)
			return
		}
		view := session.snapshot()
		if view.Status != "running" || !validPreviewBrowserURL(view.URL) {
			http.Error(w, "This preview is not ready to open. Start it again and retry.", http.StatusConflict)
			return
		}
		if err := m.openBrowser(r.Context(), view.URL); err != nil {
			http.Error(w, "Could not open your browser. Check that a default browser is installed and try again.", http.StatusInternalServerError)
			return
		}
	}
	if req.Action == "tools" || req.Action == "open" {
		v := inspectPreviewDefinition(project, *selected)
		if v.directory == "" {
			http.Error(w, "The stack folder is unavailable inside this project.", http.StatusBadRequest)
			return
		}
		if req.Action == "tools" {
			writeJSON(w, map[string]interface{}{"editors": installedStackEditors(), "path": v.directory, "fileManagerLabel": stackFileManagerLabel(), "canOpenTerminal": v.CanOpenTerminal, "canOpenFolder": v.CanOpenFolder})
			return
		}
		if err := launchStackTool(v.directory, req.Editor); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if req.Action == "folder" {
		v := inspectPreviewDefinition(project, *selected)
		if !v.CanOpenFolder {
			http.Error(w, "The stack folder or a supported file manager is not available.", http.StatusBadRequest)
			return
		}
		if _, err := openProjectFolder(v.directory); err != nil {
			http.Error(w, "Could not open the stack folder.", http.StatusInternalServerError)
			return
		}
	}
	if req.Action == "terminal" {
		v := inspectPreviewDefinition(project, *selected)
		if !v.CanOpenTerminal {
			http.Error(w, "The stack folder or a supported terminal is not available.", http.StatusBadRequest)
			return
		}
		if err := openStackTerminal(v.directory); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if req.Action == "remove" && selected != nil {
		state.removed = append(state.removed, removedProjectStack{ID: selected.ID, TranslationID: selected.translationID(), Directory: selected.Directory})
		// Record removal first. A retry after an interrupted definitions write
		// still sees the target as removed and leaves existing source untouched.
		if err := state.saveRemoved(project); err != nil {
			http.Error(w, "Could not remove this stack", http.StatusBadRequest)
			return
		}
		if session := m.sessions[key]; session != nil {
			m.stopSession(session)
		}
		defs = slices.DeleteFunc(defs, func(d previewDefinition) bool { return d.ID == req.Target })
	}
	if req.Action == "remove" && slices.ContainsFunc(state.saved, func(d previewDefinition) bool { return d.ID == req.Target }) {
		state.saved = slices.DeleteFunc(state.saved, func(d previewDefinition) bool { return d.ID == req.Target })
		if err := savePreviewDefinitions(project, state.saved); err != nil {
			http.Error(w, "Could not finish removing the stack. Retry removal.", http.StatusBadRequest)
			return
		}
	}
	if req.Action == "start" {
		v := inspectPreviewDefinition(project, *selected)
		if !v.Available {
			http.Error(w, v.Reason, http.StatusBadRequest)
			return
		}
		if s := m.sessions[key]; s == nil || s.snapshot().Status == "failed" {
			if s != nil {
				m.stopSession(s)
			}
			shared, err := m.previewForDirectory(project, v)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			if shared != nil {
				// Different stack names can point to one app and its single dev lock.
				m.sessions[key] = shared
			} else {
				if v.NeedsInstall && !req.Install {
					http.Error(w, "Install this app's dependencies before starting it.", http.StatusBadRequest)
					return
				}
				// Keep the active project's targets and release previous projects.
				for _, old := range m.sessions {
					if old.project != project {
						m.stopSession(old)
					}
				}
				s, err := startProjectPreview(project, v)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				m.sessions[key] = s
			}
		}
	}
	views := make([]previewTarget, 0, len(defs))
	for _, d := range defs {
		v := inspectPreviewDefinition(project, d)
		if s := m.sessions[project+"/"+d.ID]; s != nil {
			running := s.snapshot()
			v.Status, v.ID, v.URL, v.Error, v.Logs = running.Status, running.ID, running.URL, running.Error, running.Logs
			if running.Status == "running" && (v.Kind == "static" || v.Kind == "custom") {
				v.Revision = previewRevision(v.directory)
			}
		}
		// Match the browser's loopback hostname so preview cookies work in frames.
		if strings.HasPrefix(r.Header.Get("Origin"), "http://localhost:") {
			v.URL = strings.Replace(v.URL, "http://127.0.0.1:", "http://localhost:", 1)
		}
		views = append(views, v)
	}
	writeJSON(w, map[string]interface{}{"targets": views, "removedStackIds": state.removedIDs(), "stackInstructionsSupported": true, "stackCatalogSupported": true})
}

func (m *projectPreviewManager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, s := range m.sessions {
		m.stopSession(s)
	}
}

// The manager lock protects both alias registration and stopping shared sessions.
func (m *projectPreviewManager) stopSession(session *previewSession) {
	session.stop()
	for key, candidate := range m.sessions {
		if candidate == session {
			delete(m.sessions, key)
		}
	}
}

func (m *projectPreviewManager) previewForDirectory(project string, target previewTarget) (*previewSession, error) {
	for _, session := range m.sessions {
		view := session.snapshot()
		if session.project != project || view.directory != target.directory {
			continue
		}
		if view.Status == "failed" {
			m.stopSession(session)
			continue
		}
		if view.Kind != target.Kind || !slices.Equal(view.Command, target.Command) {
			return nil, fmt.Errorf("%s already previews this folder with a different command. Stop that preview before starting this one.", view.Name)
		}
		return session, nil
	}
	return nil, nil
}

func (s *previewSession) snapshot() previewTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.view
	v.Logs = append([]string(nil), v.Logs...)
	if s.pendingLog != "" {
		v.Logs = append(v.Logs, cleanPreviewLog(s.pendingLog))
	}
	return v
}

func (s *previewSession) stop() {
	s.cancel()
	if s.server != nil {
		_ = s.server.Close()
	}
	// Wait for process-group cleanup before the backend can exit.
	if s.done != nil {
		select {
		case <-s.done:
		case <-time.After(4 * time.Second):
		}
	}
}

func (s *previewSession) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view.Status, s.view.URL = "failed", ""
	s.view.Error = sanitizeProviderError(err)
}

func (s *previewSession) failServerExit(err error) {
	view := s.snapshot()
	if view.Kind == "next" {
		for _, line := range view.Logs {
			line = strings.ToLower(line)
			if strings.Contains(line, "another next dev server is already running") ||
				(strings.Contains(line, "unable to acquire lock") && strings.Contains(line, "next dev")) {
				s.fail(errors.New("Another Next.js server is using this app's folder. Stop it in the terminal or app that started it, then retry this preview. See the logs for its address."))
				return
			}
		}
	}
	s.fail(fmt.Errorf("preview server exited: %w. See the preview logs", err))
}

var previewANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
var previewSecret = regexp.MustCompile(`(?i)(token|password|secret|api[_-]?key|authorization|bearer)(["']?\s*[:=]\s*|\s+)(bearer\s+)?[^\s,;]+`)

func (s *previewSession) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingLog += string(p)
	for {
		end := strings.IndexAny(s.pendingLog, "\n\r")
		if end < 0 {
			break
		}
		line := s.pendingLog[:end]
		s.pendingLog = s.pendingLog[end+1:]
		if line != "" {
			s.view.Logs = append(s.view.Logs, cleanPreviewLog(line))
		}
	}
	// Bound output even when a program never writes a newline.
	if len(s.pendingLog) > 64*1024 {
		s.pendingLog = "[long output omitted]"
	}
	if len(s.view.Logs) > 80 {
		s.view.Logs = s.view.Logs[len(s.view.Logs)-80:]
	}
	return len(p), nil
}

func cleanPreviewLog(line string) string {
	line = previewANSI.ReplaceAllString(line, "")
	line = previewSecret.ReplaceAllString(line, "$1=[redacted]")
	if len(line) > 1500 {
		line = line[:1500] + "..."
	}
	return line
}

func startProjectPreview(project string, v previewTarget) (*previewSession, error) {
	var secret [24]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.ID, v.Status = hex.EncodeToString(secret[:]), "starting"
	s := &previewSession{view: v, cancel: cancel, project: project, done: make(chan struct{})}
	if v.Kind == "static" {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			cancel()
			return nil, fmt.Errorf("could not open a preview port: %w", err)
		}
		root, err := os.OpenRoot(v.directory)
		if err != nil {
			cancel()
			_ = listener.Close()
			return nil, errors.New("could not open the preview folder")
		}
		port := listener.Addr().(*net.TCPAddr).Port
		s.view.URL = fmt.Sprintf("http://127.0.0.1:%d/?glowbom_preview=%s", port, v.ID)
		s.view.Status = "running"
		s.server = &http.Server{Handler: staticPreviewHandler(root, v.ID, port), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			defer close(s.done)
			defer root.Close()
			if err := s.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.fail(err)
			}
		}()
		return s, nil
	}
	executable := "bun"
	switch v.Kind {
	case "next":
		executable = "node"
	case "custom":
		executable = v.Command[0]
	}
	if strings.HasPrefix(executable, ".") {
		executable = filepath.Join(v.directory, executable)
	}
	runtimePath, err := exec.LookPath(executable)
	useBunWorkers := v.Kind == "next" && err != nil
	if useBunWorkers {
		runtimePath, err = exec.LookPath("bun")
	}
	if err != nil {
		cancel()
		if v.Kind == "next" {
			return nil, errors.New("Install Node.js or Bun, restart Glowbom, and try the Next.js preview again.")
		}
		return nil, fmt.Errorf("%s was not found. Install it and restart Glowbom OSS", filepath.Base(executable))
	}
	var installer string
	if v.NeedsInstall {
		installer, err = exec.LookPath("bun")
		if err != nil {
			cancel()
			return nil, errors.New("Bun is required to install this project's dependencies. Install Bun, restart Glowbom, and try the preview again.")
		}
	}
	go func() {
		defer close(s.done)
		if useBunWorkers {
			directory, err := previewNodeAlias(runtimePath)
			if err != nil {
				s.fail(errors.New("Could not prepare the bundled runtime for Next.js. Install Node.js, restart Glowbom, and retry the preview."))
				return
			}
			defer os.RemoveAll(directory)
			s.workerBin = directory
		}
		s.runFramework(ctx, project, runtimePath, installer)
	}()
	return s, nil
}

// Turbopack starts its CSS workers by the executable name "node". Provide that
// name on Bun-only installations without forwarding Bun flags to the workers.
func previewNodeAlias(bun string) (string, error) {
	source, err := filepath.EvalSymlinks(bun)
	if err != nil {
		return "", err
	}
	directory, err := os.MkdirTemp("", "glowbom-next-runtime-")
	if err != nil {
		return "", err
	}
	name := "node"
	if runtime.GOOS == "windows" {
		name = "node.exe"
	}
	target := filepath.Join(directory, name)
	if err := os.Symlink(source, target); err == nil {
		return directory, nil
	}
	if err := os.Link(source, target); err == nil {
		return directory, nil
	}
	// A Windows installation on another volume may support neither kind of link.
	if err := copyPreviewRuntime(source, target); err != nil {
		_ = os.RemoveAll(directory)
		return "", err
	}
	return directory, nil
}

func copyPreviewRuntime(source, target string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Close())
}

func previewProcessEnv() []string {
	// Project frameworks load their own .env files. Never inherit Glowbom credentials.
	allowed := map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "TMPDIR": true, "TMP": true, "TEMP": true, "SYSTEMROOT": true, "WINDIR": true, "APPDATA": true, "LOCALAPPDATA": true, "LANG": true}
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if allowed[strings.ToUpper(key)] {
			env = append(env, entry)
		}
	}
	return append(env, "HOST=127.0.0.1", "BROWSER=none", "NO_COLOR=1", "NEXT_TELEMETRY_DISABLED=1")
}

func (s *previewSession) command(ctx context.Context, executable string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = s.view.directory
	cmd.Env = previewProcessEnv()
	if s.workerBin != "" {
		cmd.Env = append(cmd.Env, "PATH="+s.workerBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	cmd.Stdout, cmd.Stderr = s, s
	cmd.WaitDelay = 2 * time.Second
	configurePreviewProcess(cmd)
	return cmd
}

func (s *previewSession) runFramework(ctx context.Context, project, runtimePath, installer string) {
	v := s.snapshot()
	if v.NeedsInstall {
		s.mu.Lock()
		s.view.Status = "installing"
		s.mu.Unlock()
		installCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		cmd := s.command(installCtx, installer, "install")
		err := cmd.Run()
		stopPreviewProcess(cmd)
		cancel()
		if err != nil {
			s.fail(errors.New("Dependency installation failed. See the preview logs and try again."))
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	v.cli = previewFrameworkCLI(project, v.directory, v.Kind)
	if v.Kind != "custom" && v.cli == "" {
		s.fail(errors.New("The framework is still missing after installation. Check package.json and the preview logs."))
		return
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		s.fail(err)
		return
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	var args []string
	switch v.Kind {
	case "next":
		// Next passes its runtime flags to Node workers that compile assets.
		args = []string{v.cli, "dev", "--hostname", "127.0.0.1", "--port", strconv.Itoa(port)}
	case "vite":
		args = []string{"--bun", v.cli, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--strictPort"}
	default:
		args = make([]string, 0, len(v.Command)-1)
		for _, arg := range v.Command[1:] {
			args = append(args, strings.NewReplacer("{host}", "127.0.0.1", "{port}", strconv.Itoa(port)).Replace(arg))
		}
	}
	cmd := s.command(ctx, runtimePath, args...)
	cmd.Env = append(cmd.Env, "PORT="+strconv.Itoa(port))
	if err := cmd.Start(); err != nil {
		s.fail(err)
		return
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer stopPreviewProcess(cmd)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	s.mu.Lock()
	s.view.Status, s.view.NeedsInstall = "starting", false
	s.mu.Unlock()
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	startupTimeout := 90 * time.Second
	if v.Kind == "custom" {
		// SDK startup and game exports can take longer than a frontend dev server.
		startupTimeout = 5 * time.Minute
	}
	deadline := time.NewTimer(startupTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	ready := false
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-done:
			if err == nil {
				err = errors.New("The preview server stopped.")
			}
			s.failServerExit(err)
			return
		case <-deadline.C:
			if !ready {
				s.fail(fmt.Errorf("The app did not respond within %s. See the preview logs and retry.", startupTimeout))
				return
			}
		case <-ticker.C:
			if ready {
				continue
			}
			url := respondingPreviewURL(ctx, client, port)
			if url == "" {
				continue
			}
			baseURL = url
			// Error responses can be the framework's useful compile-error screen.
			ready = true
			deadline.Stop()
			s.mu.Lock()
			s.view.Status, s.view.URL = "running", baseURL
			s.mu.Unlock()
		}
	}
}

// Some SDKs bind localhost only on IPv6. Probe explicit loopback addresses
// without following redirects, and publish the address that actually responds.
func respondingPreviewURL(ctx context.Context, client *http.Client, port int) string {
	for _, host := range []string{"127.0.0.1", "::1"} {
		address := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return ""
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ""
			}
			continue
		}
		_ = resp.Body.Close()
		return address
	}
	return ""
}

func staticPreviewHandler(root *os.Root, token string, port int) http.Handler {
	cookieName := "glowbom_preview_" + token[:12]
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		host, rawPort, err := net.SplitHostPort(r.Host)
		if err != nil || !isLoopbackHost(host) || rawPort != strconv.Itoa(port) {
			http.Error(w, "Host not allowed", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if supplied := r.URL.Query().Get("glowbom_preview"); supplied != "" {
			if subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) != 1 {
				http.Error(w, "Preview access expired", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			u := *r.URL
			q := u.Query()
			q.Del("glowbom_preview")
			u.RawQuery = q.Encode()
			http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
			return
		}
		cookie, err := r.Cookie(cookieName)
		if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 {
			http.Error(w, "Open this preview from Glowbom OSS", http.StatusUnauthorized)
			return
		}
		// Static previews also reload when opened in a separate browser tab.
		if servePreviewCaptureAsset(w, r) {
			return
		}
		if r.URL.Path == "/__glowbom_preview__/revision" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, previewRevision(root.Name()))
			return
		}
		if r.URL.Path == "/__glowbom_preview__/reload.js" {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			fmt.Fprintf(w, `(() => {
  const revision = %q;
  let checking = false;
  setInterval(async () => {
    if (checking) return;
    checking = true;
    try {
      const response = await fetch('/__glowbom_preview__/revision', { cache: 'no-store' });
      if (response.ok && (await response.text()) !== revision) location.reload();
    } catch {} finally { checking = false; }
  }, 1500);
})();`, previewRevision(root.Name()))
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || strings.HasSuffix(name, "/") {
			name += "index.html"
		}
		resolved, err := filepath.EvalSymlinks(filepath.Join(root.Name(), filepath.FromSlash(name)))
		rel, relErr := filepath.Rel(root.Name(), resolved)
		if err != nil || relErr != nil || !isPathWithin(root.Name(), resolved) || previewHiddenPath(name) || previewHiddenPath(filepath.ToSlash(rel)) {
			http.NotFound(w, r)
			return
		}
		file, err := root.Open(rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if strings.EqualFold(filepath.Ext(info.Name()), ".html") && info.Size() <= 16*1024*1024 {
			data, err := io.ReadAll(io.LimitReader(file, 16*1024*1024+1))
			if err != nil || len(data) > 16*1024*1024 {
				http.Error(w, "Could not read this page", http.StatusInternalServerError)
				return
			}
			data = append(data, []byte(`<script src="/__glowbom_preview__/reload.js"></script>`+previewCaptureTag(r))...)
			http.ServeContent(w, r, info.Name(), info.ModTime(), bytes.NewReader(data))
			return
		}
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
	})
}

func previewHiddenPath(name string) bool {
	for _, part := range strings.Split(strings.ReplaceAll(name, "\\", "/"), "/") {
		if strings.HasPrefix(part, ".") || part == "node_modules" {
			return true
		}
	}
	return false
}

var _ io.Writer = (*previewSession)(nil)

func previewRevision(dir string) string {
	h := sha256.New()
	count := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if path != dir && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		count++
		if count > 5000 {
			return filepath.SkipAll
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			fmt.Fprintf(h, "%s:%d:%d\n", path, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}
