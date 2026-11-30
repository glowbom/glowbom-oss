package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompanionCurrentProjectWithoutDisplayName(t *testing.T) {
	root := t.TempDir()
	if err := SaveProject(filepath.Join(root, "glowbom.json"), &GlowbomProject{Version: "1.0"}); err != nil {
		t.Fatal(err)
	}
	selected, err := selectedCompanionProject([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != filepath.Base(root) {
		t.Fatalf("phone project name = %q, want the folder name", selected.Name)
	}
}

func TestCompanionCurrentProjectEnable(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "desktop-token")
	t.Setenv("GLOWBOM_BIND_HOST", "127.0.0.1")
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	builds := make(chan OpenCodeAgentRequest, 1)
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/models":
			writeJSON(w, map[string]any{"models": []chatModel{{ID: "codex/first", Build: true}, {ID: "cursor/second", Build: true}, {ID: "provider/tool-model", Build: true}}})
		case "/opencode/refine":
			var request OpenCodeAgentRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			builds <- request
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"done\":true,\"success\":true}\n\n")
		default:
			t.Errorf("unexpected backend route %s", r.URL.Path)
		}
	})
	m := newCompanionManager(api)
	m.registerDiscovery = (&companionDiscoveryFixture{}).register
	t.Cleanup(m.Shutdown)
	statusReply := httptest.NewRecorder()
	m.ServeHTTP(statusReply, registryLocalRequest(http.MethodGet, "/companion", ""))
	var initial struct{ Active, SupportsCurrentProject bool }
	if statusReply.Code != http.StatusOK || json.Unmarshal(statusReply.Body.Bytes(), &initial) != nil || initial.Active || !initial.SupportsCurrentProject {
		t.Fatal("inactive local status did not advertise current project sharing")
	}
	folders := testCompanion(t, api)
	shared, other := sharedCompanionProject(t, folders), sharedCompanionProject(t, folders)
	if _, err := registerStudioProject(other.path); err != nil {
		t.Fatal(err)
	}
	interfaces := companionInterfaces()
	if len(interfaces) == 0 {
		t.Skip("No private IPv4 interface for the test listener.")
	}
	post := func(paths []string, model string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{"address": interfaces[0].Address, "scope": "current-project", "projectPaths": paths, "model": model})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, registryLocalRequest(http.MethodPost, "/companion", string(body)))
		return w
	}
	for _, paths := range [][]string{nil, {t.TempDir()}, {shared.path, other.path}} {
		if w := post(paths, ""); w.Code != http.StatusBadRequest || m.session != nil {
			t.Fatalf("invalid project selection returned %d", w.Code)
		}
	}
	if w := post([]string{shared.path}, "codex/unavailable"); w.Code != http.StatusBadRequest || m.session != nil {
		t.Fatal("unavailable model accepted", w.Code)
	}
	w := post([]string{shared.path}, "codex/first")
	var status struct {
		Active, SupportsCurrentProject bool
		Scope                          string
		SharedProject                  struct{ Name, Path string }
		BuildModels                    []companionBuildModel
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &status) != nil || !status.Active || !status.SupportsCurrentProject ||
		status.Scope != companionCurrentProjectScope || status.SharedProject.Path != shared.path ||
		status.SharedProject.Name != shared.Name || len(status.BuildModels) != 1 || status.BuildModels[0].Model != "codex/first" {
		t.Fatalf("wrong local sharing status (HTTP %d)", w.Code)
	}
	session := m.session
	if w := post([]string{other.path}, ""); w.Code != http.StatusConflict || m.session != session {
		t.Fatal("a second connection replaced the active one", w.Code)
	}
	w = httptest.NewRecorder()
	session.ServeHTTP(w, companionRequest(session, http.MethodGet, "/projects", ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), shared.ID) || strings.Contains(w.Body.String(), other.ID) || strings.Contains(w.Body.String(), shared.path) {
		t.Fatal("phone project catalog included a private path or another registered project")
	}
	updated, _ := json.Marshal(map[string]string{"projectPath": shared.path, "model": "cursor/second"})
	w = httptest.NewRecorder()
	m.ServeHTTP(w, registryLocalRequest(http.MethodPut, "/companion/build-model", string(updated)))
	if w.Code != http.StatusOK || session.modelChoice(shared, false).Model != "cursor/second" {
		t.Fatal("local model change did not reach the paired project")
	}
	w = httptest.NewRecorder()
	session.ServeHTTP(w, companionRequest(session, http.MethodPost, "/projects/"+shared.ID+"/build", `{"instructions":"Change the title","permissionMode":"ask"}`))
	var run struct{ ID string }
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &run) != nil || run.ID == "" {
		t.Fatal("phone build was not accepted", w.Code)
	}
	select {
	case request := <-builds:
		if request.ProjectPath != shared.path || request.AgentDriver != "cursor" || request.Model != "second" {
			t.Fatal("phone build used the wrong project or agent")
		}
	case <-time.After(time.Second):
		t.Fatal("phone build never reached the worker")
	}
	awaitRegistryStatus(t, m, run.ID, "completed")

	// Android omits the model field when its user keeps Desktop default.
	updated, _ = json.Marshal(map[string]string{"scope": "current-project", "projectPath": shared.path, "model": companionOpenCodeDefaultModel})
	w = httptest.NewRecorder()
	m.ServeHTTP(w, registryLocalRequest(http.MethodPut, "/companion/build-model", string(updated)))
	if w.Code != http.StatusOK || session.modelChoice(shared, false).Model != companionOpenCodeDefaultModel {
		t.Fatal("could not share the configured OpenCode default", w.Code)
	}
	w = httptest.NewRecorder()
	session.ServeHTTP(w, companionRequest(session, http.MethodPost, "/projects/"+shared.ID+"/build", `{"instructions":"Update the heading","permissionMode":"ask"}`))
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &run) != nil {
		t.Fatal("could not start a phone build with Desktop default", w.Code)
	}
	select {
	case request := <-builds:
		if request.AgentDriver != "opencode" || request.Model != "" || request.ProjectPath != shared.path {
			t.Fatal("phone build did not inherit this project's OpenCode default")
		}
	case <-time.After(time.Second):
		t.Fatal("OpenCode worker did not receive the build")
	}
	awaitRegistryStatus(t, m, run.ID, "completed")
}

func TestCompanionCurrentFolderBuildAlongsideLocalAgent(t *testing.T) {
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	t.Setenv("GLOWBOM_SERVER_TOKEN", "desktop-token")
	t.Setenv("GLOWBOM_BIND_HOST", "127.0.0.1")
	folder := t.TempDir()
	if _, err := selectedCompanionProject([]string{folder}); err == nil {
		t.Fatal("paired phone could share an unopened folder")
	}
	root, _, err := openProjectFolderInGlowbom(folder)
	if err != nil {
		t.Fatal(err)
	}
	current, err := selectedCompanionProject([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m := newCompanionManager(mux)
	t.Cleanup(m.Shutdown)
	s := testCompanion(t, mux)
	s.manager, m.session, s.currentProject = m, s, current
	s.setModel(current.companionProject, "cursor/auto", "desktop")
	mux.HandleFunc("/chat/models", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"models": []chatModel{{ID: "cursor/auto", Build: true}}})
	})
	path := "/projects/" + current.ID
	w := httptest.NewRecorder()
	s.ServeHTTP(w, companionRequest(s, http.MethodGet, path+"/build-targets", ""))
	var catalog struct {
		Targets         []companionBuildTarget
		SelectedTargets []string
	}
	wantTarget := companionBuildTarget{ID: "folder", Name: "Project folder", Directory: ".", Available: true}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &catalog) != nil ||
		len(catalog.Targets) != 1 || catalog.Targets[0] != wantTarget ||
		len(catalog.SelectedTargets) != 1 || catalog.SelectedTargets[0] != wantTarget.ID {
		t.Fatalf("phone target picker returned HTTP %d: %s", w.Code, w.Body.String())
	}

	localStarted, releaseLocal := make(chan struct{}), make(chan struct{})
	phoneStarted := make(chan OpenCodeAgentRequest, 1)
	mux.HandleFunc("/opencode/refine", m.guardBuild(func(w http.ResponseWriter, r *http.Request) {
		var build OpenCodeAgentRequest
		if err := json.NewDecoder(r.Body).Decode(&build); err != nil {
			t.Error(err)
			return
		}
		if build.AgentDriver == "codex" {
			close(localStarted)
			<-releaseLocal
		} else {
			phoneStarted <- build
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"done\":true,\"success\":true}\n\n")
	}))
	localDone := make(chan struct{})
	local := httptest.NewRecorder()
	localBody, _ := json.Marshal(OpenCodeAgentRequest{ProjectPath: root, AgentDriver: "codex", Instructions: "Write documentation", BuildTargets: []string{"folder"}})
	go func() {
		defer close(localDone)
		mux.ServeHTTP(local, registryLocalRequest(http.MethodPost, "/opencode/refine", string(localBody)))
	}()
	defer func() {
		close(releaseLocal)
		<-localDone
	}()
	select {
	case <-localStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("local agent did not start")
	}
	// Android sends the selected targets and omits the model to use the shared choice.
	phoneBody, _ := json.Marshal(map[string]any{"instructions": "Add a test", "buildTargets": catalog.SelectedTargets, "permissionMode": "ask"})
	w = httptest.NewRecorder()
	s.ServeHTTP(w, companionRequest(s, http.MethodPost, path+"/build", string(phoneBody)))
	var run struct{ ID, ProjectID string }
	if w.Code != http.StatusAccepted || json.Unmarshal(w.Body.Bytes(), &run) != nil || run.ID == "" || run.ProjectID != current.ID {
		t.Fatalf("phone build returned HTTP %d: %s", w.Code, w.Body.String())
	}
	awaitRegistryStatus(t, m, run.ID, "completed")
	select {
	case build := <-phoneStarted:
		if build.AgentDriver != "cursor" || build.ProjectPath != root || len(build.BuildTargets) != 1 || build.BuildTargets[0] != "folder" {
			t.Fatalf("unexpected phone build: driver=%q root=%q targets=%v", build.AgentDriver, build.ProjectPath, build.BuildTargets)
		}
	default:
		t.Fatal("phone build did not reach the agent")
	}
}

func TestCompanionCurrentProjectBuildControls(t *testing.T) {
	s := testCompanion(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected internal request %s", r.URL.Path) }))
	shared, other := sharedCompanionProject(t, s), sharedCompanionProject(t, s)
	var err error
	s.currentProject, err = selectedCompanionProject([]string{shared.path})
	if err != nil {
		t.Fatal(err)
	}
	m := newCompanionManager(s.api)
	t.Cleanup(m.Shutdown)
	m.session, s.manager = s, m
	for _, job := range []*companionJob{
		{id: "mine", projectID: shared.ID, projectPath: shared.path, kind: "build", status: "completed"},
		{id: "other", projectID: other.ID, projectPath: other.path, kind: "build", status: "completed"},
		{id: "unscoped", kind: "build", status: "completed"},
	} {
		m.registerRun(job)
	}
	for _, test := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/tasks", "", 404}, {"GET", "/images", "", 404}, {"GET", "/audio", "", 404},
		{"GET", "/projects/" + other.ID + "/build-targets", "", 404},
		{"POST", "/projects/" + shared.ID + "/open", "{}", 404},
		{"POST", "/projects/" + shared.ID + "/previews", `{"target":"web","action":"browser"}`, 400},
		{"POST", "/projects/" + shared.ID + "/build", `{"instructions":"change title"}`, 400},
		{"GET", "/builds/other", "", 404}, {"DELETE", "/builds/other", "", 404},
		{"POST", "/builds/other/respond", "{}", 404}, {"GET", "/builds/unscoped", "", 404},
		{"GET", "/builds/mine", "", 200}, {"GET", "/builds", "", 200},
	} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, companionRequest(s, test.method, test.path, test.body))
		if w.Code != test.want {
			t.Errorf("%s %s: HTTP %d, want %d", test.method, test.path, w.Code, test.want)
		}
		if test.path == "/builds" && (strings.Contains(w.Body.String(), "other") || !strings.Contains(w.Body.String(), "mine") || strings.Contains(w.Body.String(), shared.path)) {
			t.Error("build list did not respect the shared project")
		}
	}
	if err := os.Rename(shared.path, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(shared.path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := SaveProject(filepath.Join(shared.path, "glowbom.json"), &GlowbomProject{Name: "Replacement"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.project(shared.ID); ok || len(s.projectCatalog()) != 0 {
		t.Fatal("phone retained access to a replacement folder")
	}
}

func TestScopedOpenCodeDefaultNeedsAConnectedBuildModel(t *testing.T) {
	catalog := []chatModel{{ID: "cursor/auto", Build: true}, {ID: "openai/chat-only", Build: false}}
	s := testCompanion(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/models" {
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
		writeJSON(w, map[string]any{"models": catalog})
	}))
	project := sharedCompanionProject(t, s)
	current, err := selectedCompanionProject([]string{project.path})
	if err != nil {
		t.Fatal(err)
	}
	s.currentProject = current
	if s.validateModel(context.Background(), companionOpenCodeDefaultModel) == nil {
		t.Fatal("accepted OpenCode without a connected builder")
	}
	catalog = append(catalog, chatModel{ID: "openai/builder", Provider: "OpenAI", Build: true})
	if err := s.validateModel(context.Background(), companionOpenCodeDefaultModel); err != nil {
		t.Fatal(err)
	}
	models, err := s.models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[1].ID != "openai/builder" || models[1].Provider != "OpenCode · OpenAI" {
		t.Fatal("phone catalog did not identify the runtime", models)
	}
	driver, model := companionBuildDriver(companionOpenCodeDefaultModel)
	if driver != "opencode" || model != "" {
		t.Fatal("default did not delegate model selection to OpenCode")
	}
	s.currentProject = nil
	if s.validateModel(context.Background(), companionOpenCodeDefaultModel) == nil {
		t.Fatal("OSS default exposed in another session scope")
	}
}
