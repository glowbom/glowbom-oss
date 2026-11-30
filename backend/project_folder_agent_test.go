package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEmptyFolderFirstBuildAndReopen(t *testing.T) {
	t.Setenv("GLOWBOM_STUDIO_DIR", t.TempDir())
	project := t.TempDir()
	query := "?path=" + url.QueryEscape(project)
	lookup := func() *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		openCodeGetProjectHandler(response, httptest.NewRequest(http.MethodGet, "/opencode/project"+query, nil))
		return response
	}
	if response := lookup(); !strings.Contains(response.Body.String(), `"success":false`) {
		t.Fatalf("an unselected empty folder was restored: %s", response.Body.String())
	}
	if files, err := os.ReadDir(project); err != nil || len(files) != 0 {
		t.Fatalf("looking up an empty folder changed it: %v (%v)", files, err)
	}

	request, _ := json.Marshal(map[string]string{"path": project})
	opened := httptest.NewRecorder()
	openCodeProjectOpenFolderHandler(opened, httptest.NewRequest(http.MethodPost, "/opencode/project/open-folder", bytes.NewReader(request)))
	var selection struct {
		Success bool
		Project GlowbomProject
	}
	if err := json.Unmarshal(opened.Body.Bytes(), &selection); err != nil || !selection.Success ||
		selection.Project.Kind != existingFolderProjectKind || selection.Project.Name != filepath.Base(project) || len(selection.Project.Targets) != 0 {
		t.Fatalf("could not open the empty folder: %s", opened.Body.String())
	}
	if files, err := os.ReadDir(project); err != nil || len(files) != 1 || files[0].Name() != "glowbom.json" {
		t.Fatalf("opening an empty folder added unexpected files: %v (%v)", files, err)
	}

	t.Setenv("GLOWBOM_CURSOR_BIN", fakeCursor(t, `cat >/dev/null
printf 'hello\n' > hello.txt
printf '%s\n' '{"type":"result","subtype":"success","result":"Created hello.txt"}'
`))
	const instruction = "Create hello.txt with a greeting."
	request, _ = json.Marshal(OpenCodeAgentRequest{
		ProjectPath: project, AgentDriver: "cursor", Instructions: instruction,
		PersistCurrentInstructionsToHistory: true,
	})
	built := httptest.NewRecorder()
	openCodeRefineHandler(built, httptest.NewRequest(http.MethodPost, "/opencode/refine", bytes.NewReader(request)))
	if built.Code != http.StatusOK || !strings.Contains(built.Body.String(), `"success":true`) {
		t.Fatalf("first build failed: %s", built.Body.String())
	}
	if data, err := os.ReadFile(filepath.Join(project, "hello.txt")); err != nil || string(data) != "hello\n" {
		t.Fatalf("the agent did not build in the selected folder: %q (%v)", data, err)
	}
	restored := lookup()
	if restored.Code != http.StatusOK || !bytes.Equal(restored.Body.Bytes(), opened.Body.Bytes()) {
		t.Fatalf("restoring the first build selected a different project: %s", restored.Body.String())
	}
	history := httptest.NewRecorder()
	openCodeProjectHistoryHandler(history, httptest.NewRequest(http.MethodGet, "/opencode/project/history"+query, nil))
	var result openCodeProjectHistoryResponse
	if err := json.Unmarshal(history.Body.Bytes(), &result); err != nil || !result.Success || len(result.Entries) != 1 ||
		result.Entries[0].Instructions != instruction || !slices.Contains(result.Entries[0].ChangedFiles, "hello.txt") {
		t.Fatalf("first build missing from project history: %s", history.Body.String())
	}
}

func TestExistingFolderBuildUsesProjectFilesAndPrivateHistory(t *testing.T) {
	project := t.TempDir()
	for path, content := range map[string]string{
		"glowbom.json":                          `{"name":"Tool","kind":"existing"}`,
		"current_instructions/instructions.txt": "owner's instructions",
		"history/module.go":                     "package history",
		"history/vendor/entry.json":             `{"id":"unrelated","taskType":"refine"}`,
		"project-book/README.md":                "owner's documentation",
	} {
		bookTestWrite(t, project, path, []byte(content))
	}
	if _, err := prepareStackBuildInstructions(project, "Build", []string{"prototype"}); err == nil {
		t.Fatal("stale template target was accepted")
	}
	if text, err := prepareStackBuildInstructions(project, "Use the tool", []string{"folder"}); err != nil || text != "Use the tool" {
		t.Fatal("explicit folder selection changed the request", text, err)
	}
	t.Setenv("GLOWBOM_CURSOR_BIN", fakeCursor(t, `cat > received-prompt.txt
printf 'package history\n// Updated by fixture.\n' > history/module.go
printf '%s\n' '{"type":"result","subtype":"success","result":"Updated the tool"}'
`))
	const instruction = "Update the tool"
	payload, _ := json.Marshal(map[string]any{
		"agentDriver": "cursor", "projectPath": project, "instructions": instruction,
		"buildTargets": []string{}, "persistCurrentInstructionsToHistory": true,
	})
	response := httptest.NewRecorder()
	openCodeRefineHandler(response, httptest.NewRequest(http.MethodPost, "/opencode/refine", bytes.NewReader(payload)))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"success":true`) {
		t.Fatalf("folder build failed: %d %s", response.Code, response.Body.String())
	}
	prompt, err := os.ReadFile(filepath.Join(project, "received-prompt.txt"))
	if err != nil || !strings.Contains(string(prompt), instruction) || !strings.Contains(string(prompt), ".glowbom/runs/") || strings.Contains(string(prompt), "Read the prototype HTML") || strings.Contains(string(prompt), "Selected build targets") {
		t.Fatalf("wrong prompt for the folder: %s (%v)", prompt, err)
	}
	for path, expected := range map[string]string{"current_instructions/instructions.txt": "owner's instructions", "project-book/README.md": "owner's documentation"} {
		content, err := os.ReadFile(filepath.Join(project, path))
		if err != nil || string(content) != expected {
			t.Fatalf("%s changed: %s (%v)", path, content, err)
		}
	}
	entries, err := loadProjectHistoryEntries(project)
	if err != nil || len(entries) != 1 || entries[0].Contributor != "Cursor" || entries[0].Instructions != instruction || !slices.Contains(entries[0].ChangedFiles, "history/module.go") {
		t.Fatalf("wrong history after build: %+v (%v)", entries, err)
	}
	attachments := entries[0].Attachments
	if len(attachments) != 1 || !strings.HasPrefix(attachments[0].RelativePath, ".glowbom/history/") {
		t.Fatal("missing archived instructions", attachments)
	}
	resolved, err := os.ReadFile(attachments[0].Path)
	if err != nil || strings.TrimSpace(string(resolved)) != instruction {
		t.Fatal("archived instructions are unreadable", err)
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	imports, warnings := collectBookImports(root)
	if len(imports) != 1 || len(warnings) != 0 || imports[0].entry.RunID != entries[0].RunID {
		t.Fatal("Book did not find this run", imports, warnings)
	}
}

func TestExistingFolderChatSkipsUnrelatedPrototype(t *testing.T) {
	project := t.TempDir()
	bookTestWrite(t, project, "glowbom.json", []byte(`{"kind":"existing","name":"Tool"}`))
	if err := os.MkdirAll(filepath.Join(project, "prototype", "index.html"), 0700); err != nil {
		t.Fatal(err)
	}
	withCodexModels(t, []chatModel{{ID: "codex/folder", Name: "Folder fixture"}})
	withCodexTurn(t, func(_ context.Context, options codexRunOptions, emit func(codexRPCMessage) error, _ func(codexRPCMessage) (any, error)) (string, error) {
		if !options.ChatOnly || len(options.Input) != 1 {
			t.Fatal("unexpected chat request", options)
		}
		input, _ := options.Input[0]["text"].(string)
		if !strings.Contains(input, "Selected project metadata") || strings.Contains(input, "Current prototype") {
			t.Fatal("wrong folder context", input)
		}
		return emitCodexBookTestAnswer(emit, "Ready to discuss Tool.")
	})
	payload, _ := json.Marshal(chatRequest{ProjectPath: project, Mode: "chat", Model: "codex/folder", Messages: []chatMessage{{Role: "user", Text: "Can we discuss this project?"}}})
	response := httptest.NewRecorder()
	service := &chatService{directory: t.TempDir()}
	service.streamHandler(response, httptest.NewRequest(http.MethodPost, "/chat/stream", bytes.NewReader(payload)))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Ready to discuss Tool.") {
		t.Fatal(response.Code, response.Body.String())
	}
}

func TestExistingFolderCompanionDefaultsToProjectDirectory(t *testing.T) {
	session := testCompanion(t, http.NotFoundHandler())
	project := sharedCompanionProject(t, session)
	bookTestWrite(t, project.path, "glowbom.json", []byte(`{"name":"Tool","kind":"existing"}`))
	session.rememberBuildTargets(project, []string{"prototype"})
	response := httptest.NewRecorder()
	session.ServeHTTP(response, companionRequest(session, http.MethodGet, "/projects/"+project.ID+"/build-targets", ""))
	var catalog struct {
		Targets         []companionBuildTarget
		SelectedTargets []string
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &catalog) != nil || !slices.Equal(catalog.SelectedTargets, []string{"folder"}) || len(catalog.Targets) != 1 || catalog.Targets[0].Directory != "." {
		t.Fatal("invalid existing folder target", response.Body.String())
	}
}
