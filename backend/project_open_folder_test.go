package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestOpenFolderAdoptsInPlaceAndKeepsFirstOpenFootprint(t *testing.T) {
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	path := filepath.Join(t.TempDir(), "An existing app")
	if err := os.Mkdir(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "source.go"), []byte("existing source"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "folder link")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	// Repeated and simultaneous opens through aliases must select one project.
	var group sync.WaitGroup
	for _, input := range []string{alias, path, alias} {
		group.Add(1)
		go func() {
			defer group.Done()
			body, _ := json.Marshal(map[string]string{"path": input})
			w := httptest.NewRecorder()
			openCodeProjectOpenFolderHandler(w, httptest.NewRequest(http.MethodPost, "/opencode/project/open-folder", bytes.NewReader(body)))
			var result struct {
				Success bool
				Path    string
				Paths   ProjectPaths
				Project GlowbomProject
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || !result.Success ||
				result.Path != canonical || result.Paths.Root != canonical || result.Project.Name != "An existing app" ||
				result.Project.Kind != existingFolderProjectKind || result.Project.Targets == nil || len(result.Project.Targets) != 0 {
				t.Errorf("folder open: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	group.Wait()
	fields, before, err := readStudioJSON(filepath.Join(path, "glowbom.json"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	id := studioManifestProjectID(fields)
	if id == "" {
		t.Fatal("new descriptor has no portable Studio identity")
	}
	registered, err := listRegisteredStudioProjects()
	if err != nil || len(registered) != 1 || registered[0].ID != id || !registered[0].Available || registered[0].Path != canonical {
		t.Fatalf("unexpected Studio lookup: %+v %v", registered, err)
	}
	if _, err := registerStudioProject(alias); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	(&chatService{}).historyHandler(w, httptest.NewRequest(http.MethodGet, "/chat/history?path="+url.QueryEscape(path), nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"messages":[]`) {
		t.Fatalf("empty history: %d %s", w.Code, w.Body.String())
	}
	if saved := chatHistoryTestPost(t, path, []chatMessage{}); saved.Code != http.StatusOK {
		t.Fatalf("empty autosave: %d %s", saved.Code, saved.Body.String())
	}
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 2 || entries[0].Name() != "glowbom.json" || entries[1].Name() != "source.go" {
		t.Fatalf("first open wrote other project files: %v, %v", entries, err)
	}
	if source, _ := os.ReadFile(filepath.Join(path, "source.go")); string(source) != "existing source" {
		t.Fatal("first open changed existing source")
	}
	after, _ := os.ReadFile(filepath.Join(path, "glowbom.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("reopening rewrote the descriptor")
	}
	if saved := chatHistoryTestPost(t, path, []chatMessage{{Role: "user", Text: "Please inspect this app."}}); saved.Code != http.StatusOK {
		t.Fatal(saved.Body.String())
	}
	if saved := chatHistoryTestPost(t, path, []chatMessage{}); saved.Code != http.StatusOK {
		t.Fatal(saved.Body.String())
	}
	history, err := readSharedChatHistory(canonical)
	if err != nil || len(history) != 0 {
		t.Fatalf("existing nonempty history could not be cleared: %+v %v", history, err)
	}
}

func TestOpenFolderPreservesExistingDescriptorAndStudioIdentity(t *testing.T) {
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	path := t.TempDir()
	manifest := filepath.Join(path, "glowbom.json")
	original := []byte(`{ "name": "Existing project", "private": {"number":9007199254740993}, "targets":{} }`)
	if err := os.WriteFile(manifest, original, 0644); err != nil {
		t.Fatal(err)
	}
	_, project, err := openProjectFolderInGlowbom(path)
	if err != nil || project.Name != "Existing project" || project.Kind != "" {
		t.Fatalf("existing project: %+v, %v", project, err)
	}
	if entries, _ := os.ReadDir(path); len(entries) != 1 {
		t.Fatalf("opening an existing descriptor added files: %v", entries)
	}
	registered, err := registerStudioProject(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := openProjectFolderInGlowbom(path); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(manifest); !bytes.Equal(data, original) {
		t.Fatal("opening changed the existing descriptor")
	}
	// Re-adopting a folder whose descriptor was lost must reuse its Studio identity.
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openProjectFolderInGlowbom(path); err != nil {
		t.Fatal(err)
	}
	fields, _, err := readStudioJSON(manifest, 1<<20)
	if err != nil || studioManifestProjectID(fields) != registered.ID {
		t.Fatalf("existing Studio identity lost: %s %v", studioManifestProjectID(fields), err)
	}
}

func TestOpenFolderRejectsConflictsWithoutChangingFiles(t *testing.T) {
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	path := t.TempDir()
	manifest := filepath.Join(path, "glowbom.json")
	for _, invalid := range []string{"{", "{}", "null", "[]", `{"name":42}`, `{"name":"test","targets":[]}`, strings.Repeat(" ", 1<<20+1)} {
		if err := os.WriteFile(manifest, []byte(invalid), 0644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := openProjectFolderInGlowbom(path); err == nil {
			t.Fatal("accepted conflicting descriptor")
		}
		if data, _ := os.ReadFile(manifest); string(data) != invalid {
			t.Fatal("replaced conflicting descriptor")
		}
	}
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "missing")
	if err := os.Symlink(target, manifest); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openProjectFolderInGlowbom(path); err == nil {
		t.Fatal("accepted linked descriptor")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("wrote through a linked descriptor")
	}
	for _, invalid := range []string{"", "relative", target, manifest} {
		if _, _, err := openProjectFolderInGlowbom(invalid); err == nil {
			t.Fatalf("accepted invalid folder: %q", invalid)
		}
	}
}

func TestOpenFolderCopyKeepsOriginalStudioRegistrationAndMoveUpdatesIt(t *testing.T) {
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	original, _, err := openProjectFolderInGlowbom(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := os.ReadFile(filepath.Join(original, "glowbom.json"))
	if err != nil {
		t.Fatal(err)
	}
	copyPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(copyPath, "glowbom.json"), descriptor, 0644); err != nil {
		t.Fatal(err)
	}
	copyCanonical, _, err := openProjectFolderInGlowbom(copyPath)
	if err != nil || copyCanonical == original {
		t.Fatalf("could not open separate checkout for building: %q %v", copyCanonical, err)
	}
	projects, err := listRegisteredStudioProjects()
	if err != nil || len(projects) != 1 || projects[0].Path != original || !projects[0].Available {
		t.Fatalf("copy took over the original registration: %+v %v", projects, err)
	}
	originalID := projects[0].ID
	if _, err := registerStudioProject(copyPath); err == nil || !strings.Contains(err.Error(), "project ID") {
		t.Fatalf("explicit Studio registration accepted a duplicate identity: %v", err)
	}
	moved := filepath.Join(t.TempDir(), "moved original")
	if err := os.Rename(original, moved); err != nil {
		t.Fatal(err)
	}
	movedCanonical, _, err := openProjectFolderInGlowbom(moved)
	if err != nil {
		t.Fatal(err)
	}
	projects, err = listRegisteredStudioProjects()
	if err != nil || len(projects) != 1 || projects[0].ID != originalID || projects[0].Path != movedCanonical || !projects[0].Available {
		t.Fatalf("move lost original Studio identity: %+v %v", projects, err)
	}
	if after, _ := os.ReadFile(filepath.Join(copyPath, "glowbom.json")); !bytes.Equal(after, descriptor) {
		t.Fatal("opening the copy rewrote its descriptor")
	}
}
