package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func chatInputTestProject(t *testing.T) string {
	t.Helper()
	project, err := filepath.EvalSymlinks(bookTestProject(t))
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func readTestChatInputs(t *testing.T, project string) chatInputs {
	t.Helper()
	response := httptest.NewRecorder()
	chatInputsHandler(response, httptest.NewRequest(http.MethodGet, "/chat/inputs?path="+url.QueryEscape(project), nil))
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
	}
	var result chatInputs
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func inputProjectSnapshot(t *testing.T, project string) map[string]string {
	t.Helper()
	result := map[string]string{}
	if err := filepath.WalkDir(project, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err == nil {
			name, _ := filepath.Rel(project, path)
			result[name] = string(data)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestChatInputsRestoresImportedOriginalsWithoutChangingProject(t *testing.T) {
	project := chatInputTestProject(t)
	bookTestWrite(t, project, "glowbom.json", []byte(`{"name":"Imported","version":"1","promptPath":"inputs/prompt.txt","initialDrawingPath":"inputs/sketch.png"}`))
	bookTestWrite(t, project, "inputs/prompt.txt", []byte("My exact imported idea\nwith another line"))
	png := bookTestPNG(t)
	bookTestWrite(t, project, "inputs/sketch.png", png)
	if err := saveChatPrototypeWithSketch(project, translationSource, "", []chatMessage{{Role: "user", Text: "Later request"}}, "test/model", nil, testInputSketch(t)); err != nil {
		t.Fatal(err)
	}
	before := inputProjectSnapshot(t, project)
	got := readTestChatInputs(t, project)
	if got.Source != "project" || got.Prompt != "My exact imported idea\nwith another line" || got.Drawing != base64.StdEncoding.EncodeToString(png) || got.DrawingType != "image/png" || got.InputSketch != nil {
		t.Fatalf("wrong import recovery: %+v", got)
	}
	if !reflect.DeepEqual(before, inputProjectSnapshot(t, project)) {
		t.Fatal("reading inputs changed the project")
	}
}

func TestChatInputsRestoresOnlyCurrentCommittedPrototypeSketch(t *testing.T) {
	project := chatInputTestProject(t)
	first, second := "", ""
	firstHTML := "<!doctype html><html>First</html>"
	if err := saveChatPrototypeWithSketch(project, firstHTML, "", []chatMessage{{Role: "user", Text: "First idea"}}, "test/model", nil, testInputSketch(t), &first); err != nil {
		t.Fatal(err)
	}
	sketch := testInputSketch(t)
	sketch.Width = 900
	request := "Update the existing browser prototype in prototype/index.html.\n\nUse HTML, CSS, and JavaScript.\n\nUser request:\nMy latest idea\nUser request:\nKeep these literal words"
	if err := saveChatPrototypeWithSketch(project, translationSource, firstHTML, []chatMessage{{Role: "user", Text: request}}, "test/model", nil, sketch, &second); err != nil {
		t.Fatal(err)
	}
	bookTestWrite(t, project, ".glowbom/prototypes/version-pending/request.json", []byte(`{"saved":false,"createdAt":"2099-01-01T00:00:00Z","messages":[{"role":"user","text":"Unfinished"}]}`))
	bookTestWrite(t, project, ".glowbom/prototypes/version-pending/result.html", []byte(translationSource))
	before := inputProjectSnapshot(t, project)
	got := readTestChatInputs(t, project)
	if got.Source != "prototype" || got.Prompt != "My latest idea\nUser request:\nKeep these literal words" || !reflect.DeepEqual(got.InputSketch, sketch) || got.Drawing != "" {
		t.Fatalf("wrong committed prototype recovery: %+v", got)
	}
	if !reflect.DeepEqual(before, inputProjectSnapshot(t, project)) {
		t.Fatal("recovery wrote a Book or changed original evidence")
	}
	bookTestWrite(t, project, "prototype/index.html", []byte("<!doctype html><html>Externally changed</html>"))
	if got := readTestChatInputs(t, project); got.Source != "none" {
		t.Fatalf("borrowed unrelated history: %+v", got)
	}
}

func TestChatInputsUsesSavedImageWhenNoEditableSketchExists(t *testing.T) {
	project := chatInputTestProject(t)
	png := bookTestPNG(t)
	part := map[string]any{"type": "file", "filename": "sketch.png", "url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}
	if err := saveChatPrototype(project, translationSource, "", []chatMessage{{Role: "user", Text: "Keep my photo"}}, "test/model", []map[string]any{part}); err != nil {
		t.Fatal(err)
	}
	got := readTestChatInputs(t, project)
	if got.Source != "prototype" || got.Prompt != "Keep my photo" || got.Drawing != base64.StdEncoding.EncodeToString(png) || got.DrawingType != "image/png" {
		t.Fatalf("saved raster missing: %+v", got)
	}
}

func TestChatInputsDoesNotFlattenCarouselOrReadUnsafeInputs(t *testing.T) {
	for _, mode := range []string{"carousel", "traversal", "symlink", "invalid-sketch", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			project := chatInputTestProject(t)
			base := ".glowbom/prototypes/version-one"
			record := map[string]any{"saved": true, "createdAt": "2026-11-01T00:00:00Z", "messages": []chatMessage{}, "inputSketchPath": "input-sketch.json"}
			bookTestWrite(t, project, "prototype/index.html", []byte(translationSource))
			bookTestWrite(t, project, base+"/result.html", []byte(translationSource))
			outside := t.TempDir()
			bookTestWrite(t, outside, "secret.png", bookTestPNG(t))
			switch mode {
			case "carousel":
				record["inputCarouselPath"] = "input-carousel.json"
				record["messages"] = []chatMessage{{Role: "user", Text: "Two distinct cards"}}
			case "traversal":
				record["inputSketchPath"] = "../../secret.json"
				record["attachments"] = []map[string]string{{"path": "inputs/../../secret.png"}}
			case "symlink":
				if err := os.Symlink(outside, filepath.Join(project, filepath.FromSlash(base), "inputs")); err != nil {
					t.Fatal(err)
				}
				record["attachments"] = []map[string]string{{"path": "inputs/secret.png"}}
			case "invalid-sketch":
				bookTestWrite(t, project, base+"/input-sketch.json", []byte(`{"version":1,"width":1000,"height":750,"annotations":[],"background":"https://untrusted.example/image.png"}`))
			case "oversized":
				bookTestWrite(t, project, base+"/inputs/large.png", append(bookTestPNG(t), bytes.Repeat([]byte{0}, accountDrawingLimit)...))
				record["attachments"] = []map[string]string{{"path": "inputs/large.png"}}
			}
			data, _ := json.Marshal(record)
			bookTestWrite(t, project, base+"/request.json", data)
			if got := readTestChatInputs(t, project); got.Source != "none" || got.Drawing != "" || got.InputSketch != nil {
				t.Fatalf("unsafe or incomplete input restored: %+v", got)
			}
		})
	}
}

func TestChatInputsRejectsUnsafeManifestInputsAndInvalidProjects(t *testing.T) {
	project := chatInputTestProject(t)
	bookTestWrite(t, project, "glowbom.json", []byte(`{"name":"Unsafe","version":"1","promptPath":"../secret.txt","initialDrawingPath":"../secret.png"}`))
	if got := readTestChatInputs(t, project); got.Source != "none" || got.Prompt != "" {
		t.Fatal(got)
	}
	for _, target := range []string{"", "relative", t.TempDir()} {
		response := httptest.NewRecorder()
		chatInputsHandler(response, httptest.NewRequest(http.MethodGet, "/chat/inputs?path="+url.QueryEscape(target), nil))
		if response.Code != http.StatusBadRequest {
			t.Fatal(target, response.Code)
		}
	}
	response := httptest.NewRecorder()
	chatInputsHandler(response, httptest.NewRequest(http.MethodPost, "/chat/inputs?path="+url.QueryEscape(project), nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatal(response.Code)
	}
}

func TestChatInputsUsesDesktopOriginAndTokenProtection(t *testing.T) {
	t.Setenv("GLOWBOM_DESKTOP", "1")
	t.Setenv("GLOWBOM_BIND_HOST", "127.0.0.1")
	t.Setenv("GLOWBOM_PORT", "4587")
	t.Setenv("GLOWBOM_SERVER_TOKEN", "inputs-test-token")
	t.Setenv("GLOWBOM_ALLOWED_ORIGINS", "http://127.0.0.1:4587")
	web := t.TempDir()
	bookTestWrite(t, web, "index.html", []byte("test"))
	t.Setenv("GLOWBOM_WEB_DIR", web)
	mux := http.NewServeMux()
	mux.HandleFunc("/chat/inputs", chatInputsHandler)
	handler, err := desktopHandler(mux)
	if err != nil {
		t.Fatal(err)
	}
	project := chatInputTestProject(t)
	for _, test := range []struct {
		origin, token string
		status        int
	}{
		{"http://127.0.0.1:4587", "inputs-test-token", http.StatusOK},
		{"http://127.0.0.1:4587", "", http.StatusUnauthorized},
		{"https://untrusted.example", "inputs-test-token", http.StatusForbidden},
	} {
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4587/api/chat/inputs?path="+url.QueryEscape(project), nil)
		request.Header.Set("Origin", test.origin)
		request.Header.Set("Authorization", "Bearer "+test.token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != test.status {
			t.Fatal(test.origin, response.Code, response.Body.String())
		}
	}
}

func TestSavedPrototypePromptPreservesRawRequestsAndOmitsOnlyKnownWrapper(t *testing.T) {
	for _, text := range []string{"A normal request", "User request:\nKeep these literal words", "Hello\n\nUser request:\nKeep this too"} {
		if got := savedPrototypePrompt(text); got != text {
			t.Fatal(got)
		}
	}
	if got := savedPrototypePrompt("Create the first working browser prototype in prototype/index.html from the description below.\n\nUse the sketch as the design brief."); got != "" {
		t.Fatal(got)
	}
	if got := savedPrototypePrompt(strings.Repeat("x", accountPromptLimit+1)); got != "" {
		t.Fatal("oversized prompt accepted")
	}
}
