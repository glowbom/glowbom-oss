package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type stackRegistryResponse struct {
	Targets []previewTarget   `json:"targets"`
	Removed []string          `json:"removedStackIds"`
	Apps    []discoveredStack `json:"apps"`
}

func stackRegistryRequest(t *testing.T, manager *projectPreviewManager, project string, request previewRequest, status int) stackRegistryResponse {
	t.Helper()
	request.Path = project
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	manager.ServeHTTP(w, httptest.NewRequest("POST", "/api/preview", strings.NewReader(string(body))))
	if w.Code != status {
		t.Fatalf("%s: got %d %s", request.Action, w.Code, w.Body.String())
	}
	var result stackRegistryResponse
	if status == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func TestSharedStacksKeepTranslationBuildAndRemovalIndependent(t *testing.T) {
	project := translationProject(t)
	manager := newProjectPreviewManager()
	defer manager.Close()
	stack := previewDefinition{ID: "custom-game", Name: "Godot", Directory: "godot-game", Preset: "godot-2d", Description: "Build in Godot 4.", TranslationDescription: "Translate to GDScript."}
	for i := 0; i < 2; i++ {
		res := stackRegistryRequest(t, manager, project, previewRequest{Action: "save", Config: &stack}, 200)
		if len(res.Targets) != 3 {
			t.Fatalf("retry added another stack: %+v", res.Targets)
		}
	}
	duplicate := stack
	duplicate.ID = "custom-second-attempt"
	duplicate.Directory += "/."
	stackRegistryRequest(t, manager, project, previewRequest{Action: "save", Config: &duplicate}, 409)
	if _, err := os.Stat(filepath.Join(project, stack.Directory)); !os.IsNotExist(err) {
		t.Fatal("adding stack created output")
	}
	updated := previewDefinition{Name: "Game", TranslationDescription: "Translate to GDScript 4."}
	res := stackRegistryRequest(t, manager, project, previewRequest{Action: "translation-settings", Target: stack.ID, Config: &updated}, 200)
	if got := res.Targets[2]; got.TranslationDescription != updated.TranslationDescription || got.Description != stack.Description || got.Directory != stack.Directory {
		t.Fatalf("translation edit changed build settings: %+v", got)
	}
	instructions, err := prepareStackBuildInstructions(project, "Build my game", []string{stack.ID})
	if err != nil || !strings.Contains(instructions, stack.Description) || !strings.Contains(instructions, stack.ID) || strings.Contains(instructions, updated.TranslationDescription) {
		t.Fatalf("build lost stack identity: %v %s", err, instructions)
	}
	legacyClientEdit := stack
	legacyClientEdit.TranslationDescription = ""
	legacyClientEdit.Description = "Use Godot 4.5."
	res = stackRegistryRequest(t, manager, project, previewRequest{Action: "save", Config: &legacyClientEdit}, 200)
	if res.Targets[2].TranslationDescription != updated.TranslationDescription {
		t.Fatal("older client's build edit cleared translation prompt")
	}
	src := chatStack{ID: stack.ID, Name: stack.Name, Description: stack.TranslationDescription}
	if _, err := saveChatTranslation(project, src, "extends Node", translationSource, "", "test/model"); err != nil {
		t.Fatal(err)
	}
	pending, err := chatTranslationSnapshot(project, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	previewFixture(t, project, stack.Directory+"/project.godot", "[application]")
	removed := previewRequest{Action: "remove", Target: stack.ID}
	res = stackRegistryRequest(t, manager, project, removed, 200)
	if !slices.Contains(res.Removed, stack.ID) || len(res.Targets) != 2 {
		t.Fatalf("unexpected remove %+v", res)
	}
	// The request submitted before removal must preserve the last saved source.
	if _, err := saveChatTranslation(project, src, "late source", translationSource, pending, "test/model"); err == nil {
		t.Fatal("late translation overwrote removed stack source")
	}
	if _, err := chatTranslationSnapshot(project, src.ID); err == nil {
		t.Fatal("started translation for a removed stack")
	}
	reopened := newProjectPreviewManager()
	defer reopened.Close()
	res = stackRegistryRequest(t, reopened, project, removed, 200)
	if !slices.Contains(res.Removed, stack.ID) || len(res.Targets) != 2 {
		t.Fatalf("removed stack returned %+v", res)
	}
	for _, app := range stackRegistryRequest(t, reopened, project, previewRequest{Action: "discover"}, 200).Apps {
		if app.Directory == stack.Directory {
			t.Fatal("rediscovered removed target")
		}
	}
	if _, err := prepareStackBuildInstructions(project, "Build my game", []string{stack.ID}); err == nil {
		t.Fatal("removed stack still buildable")
	}
	if translations := readTestChatResult(t, project).Translations; len(translations) != 1 || translations[0].Code != "extends Node" {
		t.Fatal("lost translated code")
	}
	if _, err := os.Stat(filepath.Join(project, stack.Directory, "project.godot")); err != nil {
		t.Fatal(err)
	}
	stackRegistryRequest(t, reopened, project, previewRequest{Action: "save", Config: &stack}, 409)
	stackRegistryRequest(t, reopened, project, previewRequest{Action: "translation-settings", Target: stack.ID, Config: &updated}, 409)
	stack.ID = "custom-game-again"
	res = stackRegistryRequest(t, reopened, project, previewRequest{Action: "save", Config: &stack}, 200)
	if len(res.Targets) != 3 || res.Targets[2].Target != stack.ID {
		t.Fatal("explicit addition in the same folder failed")
	}
}

func TestLegacyTranslatedStacksUseSharedIdentityWithoutGuessingGodotVariant(t *testing.T) {
	project := translationProject(t)
	manager := newProjectPreviewManager()
	defer manager.Close()
	writeImportedChatManifest(t, project, []importedChatExport{
		{Format: "godot", StackID: "godot", DisplayName: "Godot", Path: "exports/godot.gd"},
		{Format: "custom", StackID: "custom-elm", DisplayName: "Elm", Path: "exports/elm.txt"},
		{Format: "kotlin", StackID: "kotlin", DisplayName: "Kotlin", Path: "exports/android.kt"},
	})
	for _, path := range []string{"exports/godot.gd", "exports/elm.txt", "exports/android.kt"} {
		writeImportedChatCode(t, project, path, "Original code")
	}
	if _, err := saveChatTranslation(project, chatStack{ID: "custom-lua", Name: "Lua", Description: "Lua 5.4"}, "print('test')", translationSource, "", "test/model"); err != nil {
		t.Fatal(err)
	}
	// A project editor may reorder portable JSON fields, placing code first.
	files, err := filepath.Glob(filepath.Join(project, ".glowbom", "translations", "custom-lua.*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal("missing Lua translation", err)
	}
	record, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(record, &fields); err != nil {
		t.Fatal(err)
	}
	reordered, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[0], reordered, 0600); err != nil {
		t.Fatal(err)
	}
	res := stackRegistryRequest(t, manager, project, previewRequest{Action: "inspect"}, 200)
	if len(res.Targets) != 5 {
		t.Fatalf("expected three optional translation targets, got %+v", res.Targets)
	}
	byTranslation := map[string]previewTarget{}
	for _, target := range res.Targets {
		byTranslation[target.TranslationID] = target
	}
	godot := byTranslation["godot"]
	if godot.Target == "" || godot.Preset != "" || godot.Name != "Godot" || !strings.HasPrefix(godot.Target, "custom-") || byTranslation["custom-lua"].TranslationDescription != "Lua 5.4" || byTranslation["custom-elm"].TranslationDescription != "" {
		t.Fatalf("legacy definitions changed: %+v", res.Targets)
	}
	if _, err := prepareStackBuildInstructions(project, "Build", []string{godot.Target}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, ".glowbom/previews.json")); !os.IsNotExist(err) {
		t.Fatal("opening old targets rewrote project settings")
	}
	res = stackRegistryRequest(t, manager, project, previewRequest{Action: "remove", Target: godot.Target}, 200)
	if !slices.Contains(res.Removed, "godot") || !slices.Contains(res.Removed, godot.Target) {
		t.Fatalf("removal omitted legacy identity: %v", res.Removed)
	}
	if res = stackRegistryRequest(t, manager, project, previewRequest{Action: "inspect"}, 200); len(res.Targets) != 4 {
		t.Fatalf("imported Godot resurrected %+v", res.Targets)
	}
	if code, err := os.ReadFile(filepath.Join(project, "exports/godot.gd")); err != nil || string(code) != "Original code" {
		t.Fatal("removal altered imported source")
	}
}

func TestSharedStacksSurviveProjectZIPImport(t *testing.T) {
	files := projectImportFixture(t)
	files[".glowbom/previews.json"] = []byte(`[{"id":"custom-puzzle","name":"Puzzle","directory":"game","preset":"godot-3d","description":"Build a Godot project.","translationDescription":"Use GDScript."}]`)
	files[".glowbom/removed-stacks.json"] = []byte(`[{"id":"custom-old","translationId":"godot","directory":"old-game"}]`)
	files["exports/old.gd"] = []byte("extends Node")
	files["old-game/project.godot"] = []byte("[application]")
	updateProjectImportManifest(t, files, "exports", []importedChatExport{
		{Format: "html", Path: "exports/index.html"}, {Format: "godot", StackID: "godot", Path: "exports/old.gd"},
	})
	archive := readProjectImportFixture(t, files)
	imported, _, err := createProjectImport(context.Background(), archive, projectImportTestParent(t), archive.Name, normalizedStudioUUID(randomUUIDString()))
	if err != nil {
		t.Fatal(err)
	}
	manager := newProjectPreviewManager()
	defer manager.Close()
	res := stackRegistryRequest(t, manager, imported.Path, previewRequest{Action: "inspect"}, 200)
	if len(res.Targets) != 3 || res.Targets[2].Target != "custom-puzzle" || res.Targets[2].TranslationDescription != "Use GDScript." || !slices.Contains(res.Removed, "godot") {
		t.Fatalf("import changed project stacks: %+v", res)
	}
	if saved := readTestChatResult(t, imported.Path).Translations; len(saved) != 1 || saved[0].Code != "extends Node" {
		t.Fatal("import lost the removed stack's original source")
	}
}

func TestRemovedTranslationNamedWebPreservesBuiltInBuildTarget(t *testing.T) {
	project := translationProject(t)
	writeImportedChatManifest(t, project, []importedChatExport{{Format: "custom", StackID: "web", DisplayName: "Older web stack", Path: "exports/old.txt"}})
	writeImportedChatCode(t, project, "exports/old.txt", "legacy source")
	manager := newProjectPreviewManager()
	defer manager.Close()
	res := stackRegistryRequest(t, manager, project, previewRequest{Action: "inspect"}, 200)
	if len(res.Targets) != 3 || res.Targets[2].TranslationID != "web" {
		t.Fatalf("missing optional legacy Web translation: %+v", res)
	}
	legacy := res.Targets[2].Target
	stackRegistryRequest(t, manager, project, previewRequest{Action: "translation-settings", Target: legacy, Config: &previewDefinition{Name: "Legacy", TranslationDescription: "Use plain HTML."}}, 200)
	stackRegistryRequest(t, manager, project, previewRequest{Action: "remove", Target: legacy}, 200)
	res = stackRegistryRequest(t, manager, project, previewRequest{Action: "inspect"}, 200)
	if len(res.Targets) != 2 || res.Targets[1].Target != "web" {
		t.Fatalf("removed the built-in Web target: %+v", res)
	}
	if _, err := prepareStackBuildInstructions(project, "Build the standard web app", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if _, err := chatTranslationSnapshot(project, "nextjs"); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyStackProbeBoundsAndCachesWhitespaceReads(t *testing.T) {
	project := t.TempDir()
	writeImportedChatCode(t, project, "exports/large.txt", strings.Repeat(" ", maxChatResultBytes))
	root, err := os.OpenRoot(project)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	key := filepath.Join(root.Name(), "exports/large.txt")
	for i := 1; i <= 2; i++ {
		if hasImportedStackCode(root, "exports/large.txt") {
			t.Fatal("blank placeholder counted as source")
		}
		importedStackProbes.Lock()
		probe := importedStackProbes.files[key]
		importedStackProbes.Unlock()
		if probe.start != int64(512*i) || probe.end != int64(maxChatResultBytes-512*i) {
			t.Fatalf("unexpected bounded probe: %+v", probe)
		}
	}
	writeImportedChatCode(t, project, "exports/large.txt", strings.Repeat(" ", maxChatResultBytes-2)+"x")
	if !hasImportedStackCode(root, "exports/large.txt") || !hasImportedStackCode(root, "exports/large.txt") {
		t.Fatal("changed source at the end of an export was missed")
	}
}
