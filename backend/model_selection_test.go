package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func modelSelectionTestRequest(method, body string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	modelSelectionSettingsHandler(response, httptest.NewRequest(method, "/settings/models", strings.NewReader(body)))
	return response
}

func modelSelectionTestPatch(t *testing.T, body string) modelSelectionPreferences {
	t.Helper()
	response := modelSelectionTestRequest(http.MethodPatch, body)
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	var value modelSelectionPreferences
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestModelSelectionPersistenceBuildOnlyAndStaleMigration(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	initial := modelSelectionTestRequest(http.MethodGet, "")
	if initial.Code != http.StatusOK || initial.Header().Get("Cache-Control") != "no-store" || !strings.Contains(initial.Body.String(), `"revision":0`) {
		t.Fatal(initial.Code, initial.Body.String())
	}
	want := modelSelectionTestPatch(t, `{"revision":0,"sharedModel":"openai/exact-connection","buildModel":"openai/exact-connection"}`)
	if want.Revision != 1 || want.SharedModel != "openai/exact-connection" || want.BuildModel != want.SharedModel {
		t.Fatal("shared choice lost its exact route", want)
	}
	want = modelSelectionTestPatch(t, `{"revision":1,"buildModel":"claude-code/sonnet"}`)
	if want.Revision != 2 || want.SharedModel != "openai/exact-connection" || want.BuildModel != "claude-code/sonnet" {
		t.Fatal("build-only selection changed the shared model", want)
	}
	for _, stale := range []string{
		`{"revision":0,"sharedModel":"codex/legacy","buildModel":"codex/legacy"}`,
		`{"revision":1,"sharedModel":"codex/stale"}`,
	} {
		response := modelSelectionTestRequest(http.MethodPatch, stale)
		var got modelSelectionPreferences
		if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &got) != nil || got != want {
			t.Fatal("stale update did not return current state", response.Code, response.Body.String())
		}
	}
	got, err := readModelSelectionPreferences()
	if err != nil || got != want {
		t.Fatal("saved state changed", got, err)
	}
	path, _ := modelSelectionPreferencesPath()
	stat, err := os.Stat(path)
	if err != nil || stat.Mode().Perm() != 0600 {
		t.Fatal("model choices must remain private", stat, err)
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".model-selection-*"))
	if len(files) != 0 {
		t.Fatal("temporary files left behind", files)
	}
}

func TestModelSelectionRejectsMalformedAndIncompatibleUpdates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	want := modelSelectionTestPatch(t, `{"revision":0,"sharedModel":"codex/current","buildModel":"codex/current"}`)
	for _, body := range []string{
		`{}`, `{"sharedModel":"codex/other"}`, `{"revision":1}`, `{"revision":1,"model":"codex/other"}`,
		`{"revision":-1,"sharedModel":"codex/other"}`, `{"revision":1.5,"sharedModel":"codex/other"}`,
		`{"revision":9007199254740991,"sharedModel":"codex/other"}`,
		`{"revision":1,"sharedModel":"no-provider"}`, `{"revision":1,"buildModel":"/empty-provider"}`,
		`{"revision":1,"buildModel":"provider/model\nsecret"}`, `{"revision":1,"buildModel":"provider/white\u00a0space"}`,
		`{"revision":1,"sharedModel":"cursor/default"}`, `{"revision":1,"sharedModel":"claude-code/sonnet"}`,
		`{"revision":1,"sharedModel":"acp/test/model"}`, `{"revision":1,"sharedModel":"opencode/demo-free"}`,
		`{"revision":1,"sharedModel":"opencode/big-pickle"}`, `{"revision":1,"sharedModel":"apple-intelligence/local"}`,
		`{"revision":1,"sharedModel":"codex/other"} {}`,
	} {
		t.Run(body, func(t *testing.T) {
			response := modelSelectionTestRequest(http.MethodPatch, body)
			if response.Code != http.StatusBadRequest {
				t.Fatal(response.Code, response.Body.String())
			}
			got, err := readModelSelectionPreferences()
			if err != nil || got != want {
				t.Fatal("invalid update changed saved choices", got, err)
			}
		})
	}
}

func TestModelSelectionConcurrentUpdatesHaveOneWinner(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var workers sync.WaitGroup
	codes := make(chan int, 8)
	for range 8 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			codes <- modelSelectionTestRequest(http.MethodPatch, `{"revision":0,"sharedModel":"codex/selected"}`).Code
		}()
	}
	workers.Wait()
	close(codes)
	success, conflicts := 0, 0
	for code := range codes {
		switch code {
		case http.StatusOK:
			success++
		case http.StatusConflict:
			conflicts++
		default:
			t.Fatal("unexpected response", code)
		}
	}
	if success != 1 || conflicts != 7 {
		t.Fatal("revision did not protect concurrent choices", success, conflicts)
	}
}

func TestModelSelectionCorruptFileIsNotOverwritten(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	modelSelectionTestPatch(t, `{"revision":0,"sharedModel":"codex/selected"}`)
	path, _ := modelSelectionPreferencesPath()
	for _, body := range []string{`{broken`, `null`, `{}`, `{"revision":1,"sharedModel":"cursor/build-only"}`, `{"revision":0,"sharedModel":"codex/selected"}`} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{http.MethodGet, http.MethodPatch} {
			response := modelSelectionTestRequest(method, `{"revision":0,"sharedModel":"codex/replacement"}`)
			if response.Code != http.StatusInternalServerError {
				t.Fatal("corrupt file silently reset", response.Code, response.Body.String())
			}
		}
		data, _ := os.ReadFile(path)
		if string(data) != body {
			t.Fatal("corrupt saved state was overwritten")
		}
	}
}

func TestSharedBookModelPrecedenceAndCapturedRequest(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	withCodexModels(t, []chatModel{{ID: "codex/shared"}, {ID: "codex/later"}, {ID: "codex/entry"}, {ID: "codex/legacy"}})
	service := &chatService{prepare: func() error { return errors.New("OpenCode unavailable") }}
	legacy := bookWritingPreferences{Style: "journal", Model: "codex/legacy", FallbackModel: "codex/legacy"}
	if err := saveBookWritingPreferences(legacy); err != nil {
		t.Fatal(err)
	}
	modelSelectionTestPatch(t, `{"revision":0,"sharedModel":"codex/shared","buildModel":"cursor/default"}`)
	captured := captureModelSelection(context.Background())
	modelSelectionTestPatch(t, `{"revision":1,"sharedModel":"codex/later","buildModel":"codex/later"}`)
	for _, test := range []struct {
		ctx      context.Context
		override string
		want     string
	}{
		{captured, "", "codex/shared"},
		{captureModelSelection(captured), "", "codex/shared"},
		{context.Background(), "", "codex/later"},
		{captured, "codex/entry", "codex/entry"},
	} {
		model, err := resolveBookModel(test.ctx, service, "codex/legacy", test.override, legacy)
		if err != nil || model.ID != test.want {
			t.Fatal("wrong shared Book selection", model.ID, err, test.want)
		}
	}
	if readBookWritingPreferences() != legacy {
		t.Fatal("shared selection changed saved writing preferences")
	}
	modelSelectionTestPatch(t, `{"revision":2,"sharedModel":"codex/disconnected"}`)
	if model, err := resolveBookModel(context.Background(), service, "codex/legacy", "", legacy); err == nil || model.ID != "" {
		t.Fatal("disconnected shared model silently fell back", model, err)
	}
}

func TestModelSelectionUsesDesktopOriginAndTokenProtection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GLOWBOM_DESKTOP", "1")
	t.Setenv("GLOWBOM_BIND_HOST", "127.0.0.1")
	t.Setenv("GLOWBOM_PORT", "4587")
	t.Setenv("GLOWBOM_SERVER_TOKEN", "model-choice-test-token")
	t.Setenv("GLOWBOM_ALLOWED_ORIGINS", "http://127.0.0.1:4587")
	web := t.TempDir()
	bookTestWrite(t, web, "index.html", []byte("test"))
	t.Setenv("GLOWBOM_WEB_DIR", web)
	mux := http.NewServeMux()
	mux.HandleFunc("/settings/models", modelSelectionSettingsHandler)
	handler, err := desktopHandler(mux)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path, origin, token string
		status              int
	}{
		{"/api/settings/models", "http://127.0.0.1:4587", "model-choice-test-token", http.StatusOK},
		{"/settings/models", "http://127.0.0.1:4587", "model-choice-test-token", http.StatusOK},
		{"/api/settings/models", "http://127.0.0.1:4587", "", http.StatusUnauthorized},
		{"/api/settings/models", "https://untrusted.example", "model-choice-test-token", http.StatusForbidden},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPatch} {
			current, err := readModelSelectionPreferences()
			if err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(map[string]any{"revision": current.Revision, "sharedModel": "codex/selected"})
			request := httptest.NewRequest(method, "http://127.0.0.1:4587"+test.path, strings.NewReader(string(body)))
			request.Header.Set("Origin", test.origin)
			request.Header.Set("Authorization", "Bearer "+test.token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatal(method, test.path, test.origin, response.Code, response.Body.String())
			}
		}
	}
}

func TestSharedBookModelCapturedBeforePrototypeAndBuildWork(t *testing.T) {
	for _, mode := range []string{"codex-build", "codex-prototype", "opencode-prototype"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			isolateProjectIconCredentials(t)
			t.Setenv("GLOWBOM_CURSOR_BIN", "/missing/cursor-test")
			t.Setenv("OPENCODE_URL", "http://127.0.0.1:1")
			project := bookTestProject(t)
			modelSelectionTestPatch(t, `{"revision":0,"sharedModel":"codex/before","buildModel":"codex/builder"}`)
			withCodexModels(t, []chatModel{{ID: "codex/before"}, {ID: "codex/after"}, {ID: "codex/builder", Build: true}})
			changed, bookCalls := false, 0
			changePreference := func() {
				if changed {
					return
				}
				changed = true
				modelSelectionTestPatch(t, `{"revision":1,"sharedModel":"codex/after","buildModel":"codex/after"}`)
			}
			withCodexTurn(t, func(_ context.Context, options codexRunOptions, emit func(codexRPCMessage) error, _ func(codexRPCMessage) (any, error)) (string, error) {
				if options.Model == "builder" {
					changePreference()
					answer := "Updated the page"
					if mode == "codex-prototype" {
						answer = "<!doctype html><html><body><h1>Garden</h1><button>Plant</button></body></html>"
					} else {
						bookTestWrite(t, project, "changed.txt", []byte("changed"))
					}
					return emitCodexBookTestAnswer(emit, answer)
				}
				bookCalls++
				if options.Model != "before" || !options.ChatOnly {
					t.Fatal("pending Book work changed its captured connection", options.Model, options.ChatOnly)
				}
				return emitCodexBookTestAnswer(emit, bookParserTestResponse)
			})
			service := &chatService{directory: project, prepare: func() error { return errors.New("OpenCode unavailable") }}
			if mode == "opencode-prototype" {
				mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
					switch r.URL.Path {
					case "/provider":
						return chatImageReply(`{"connected":["test"],"all":[{"id":"test","models":{"model":{"name":"Model"}}}]}`), nil
					case "/session":
						return chatImageReply(`{"id":"model-snapshot","permission":[{"permission":"*","pattern":"*","action":"deny"}]}`), nil
					case "/experimental/tool/ids":
						return chatImageReply(`[]`), nil
					case "/event":
						return chatImageReply("data: {}\n\n"), nil
					case "/session/model-snapshot/message":
						changePreference()
						return chatImageReply(`{"info":{},"parts":[{"type":"text","text":"<!doctype html><html><body><h1>Garden</h1><button>Plant</button></body></html>"}]}`), nil
					default:
						return chatImageReply(`true`), nil
					}
				})
				service = &chatService{directory: project, serverURL: "http://fixture", client: http.DefaultClient, prepare: func() error { return nil }}
			}
			response := httptest.NewRecorder()
			builder := "codex/builder"
			if mode == "codex-build" {
				body, _ := json.Marshal(OpenCodeAgentRequest{AgentDriver: "codex", Model: builder, ProjectPath: project, Instructions: "Update the page", PersistCurrentInstructionsToHistory: true})
				openCodeRefineHandler(response, httptest.NewRequest(http.MethodPost, "/opencode/refine", strings.NewReader(string(body))))
			} else {
				if mode == "opencode-prototype" {
					builder = "test/model"
				}
				body, _ := json.Marshal(chatRequest{ProjectPath: project, Mode: "prototype", Model: builder, Messages: []chatMessage{{Role: "user", Text: "Make a garden page"}}})
				service.streamHandler(response, httptest.NewRequest(http.MethodPost, "/chat/stream", strings.NewReader(string(body))))
			}
			if response.Code != http.StatusOK || !changed || bookCalls != 1 {
				t.Fatal("work did not finish with its captured Book model", response.Code, changed, bookCalls, response.Body.String())
			}
			_, book := bookTestCall(t, project, "", nil)
			if len(book.Entries) != 1 || book.Entries[0].Model != builder || book.Entries[0].StoryModel != "codex/before" || book.Entries[0].Sketch.Visual == nil || book.Entries[0].Sketch.Visual.Model != "codex/before" {
				t.Fatal("builder or Book model attribution changed", book.Entries)
			}
		})
	}
}
