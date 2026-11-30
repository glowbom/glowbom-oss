package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCompleteTranslationSource(t *testing.T) {
	for _, test := range []struct {
		name, source string
		complete     bool
	}{
		{"generated document", translationSource, true},
		{"imported document", "<html><head><title>Game</title></head><body>Play</body></html>", true},
		{"case and attributes", "\n<HTML lang='en'><BODY>Play</BODY></HTML>\n", true},
		{"byte order mark", "\ufeff<html><body>Play</body></html>", true},
		{"comments around root", "<!-- Export --><html><body>Play</body></html><!-- End -->", true},
		{"legacy doctype", `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01//EN"><html><body>Play</body></html>`, true},
		{"literal closing tag", `<html><body><script>const text = "</html>";</script></body></html>`, true},
		{"empty", "", false},
		{"fragment", "<main>Play</main>", false},
		{"missing root", "<!doctype html><body>Play</body></html>", false},
		{"self closing root", "<html/>", false},
		{"missing closing root", "<html><body>Play</body>", false},
		{"truncated generated document", "<!doctype html><html><body>Play", false},
		{"closing tag in unfinished script", `<html><body><script>const text = "</html>`, false},
		{"closing tag in unfinished style", `<html><style>/* </html>`, false},
		{"closing tag in unfinished textarea", `<html><textarea></html>`, false},
		{"closing tag in unfinished comment", "<html><!-- </html>", false},
		{"truncated closing tag", "<html><body>Play</body></html", false},
		{"truncated trailing comment", "<html></html><!-- unfinished", false},
		{"truncated trailing element", "<html></html><script", false},
		{"duplicate root", "<html><html></html></html>", false},
		{"multiple documents", "<html></html><html></html>", false},
		{"leading prose", "Here is your app: <html></html>", false},
		{"trailing prose", "<html></html>unfinished response", false},
		{"wrong doctype", "<!doctype svg><html></html>", false},
		{"doctype inside root", "<html><!doctype html></html>", false},
		{"invalid text", "<html>\xff</html>", false},
		{"nul", "<html>\x00</html>", false},
		{"oversized", "<html>" + strings.Repeat("x", maxChatResultBytes) + "</html>", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := isCompleteTranslationSource(test.source); got != test.complete {
				t.Fatalf("complete = %t, want %t", got, test.complete)
			}
		})
	}
}

func TestChatTranslationRejectsIncompleteSourceBeforeProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, source := range []string{
		"<main>Play</main>",
		"<html><body>Play</body>",
		"<!doctype html><html><body>unfinished",
		`<!doctype html><html><script>const text = "</html>`,
	} {
		t.Run(source, func(t *testing.T) {
			project := translationProject(t)
			stack := chatStack{ID: "kotlin", Name: "Kotlin", Description: "Kotlin application"}
			if _, err := saveChatTranslation(project, stack, "saved code", translationSource, "", "test/model"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(project, "prototype/index.html"), []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			before := importedHTMLFileSnapshot(t, project)
			body, _ := json.Marshal(chatRequest{ProjectPath: project, Model: "test/model", Mode: "translation", Stack: &stack,
				Messages: []chatMessage{{Role: "user", Text: "Translate"}}})
			response := httptest.NewRecorder()
			(&chatService{prepare: func() error {
				t.Fatal("incomplete HTML reached the provider")
				return nil
			}}).streamHandler(response, httptest.NewRequest(http.MethodPost, "/chat/stream", bytes.NewReader(body)))
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "complete HTML prototype") {
				t.Fatalf("incomplete source response: %d %s", response.Code, response.Body.String())
			}
			if !reflect.DeepEqual(before, importedHTMLFileSnapshot(t, project)) {
				t.Fatal("rejected translation changed the prototype or previous results")
			}
		})
	}
}

func TestGeneratedPrototypeStillRequiresDoctype(t *testing.T) {
	project := translationProject(t)
	before := importedHTMLFileSnapshot(t, project)
	if err := saveChatPrototype(project, "<html><body>New output</body></html>", translationSource, nil, "test/model", nil); err == nil {
		t.Fatal("saved-source compatibility weakened the generated-output contract")
	}
	if !reflect.DeepEqual(before, importedHTMLFileSnapshot(t, project)) {
		t.Fatal("rejected generated output changed existing files")
	}
}

func TestChatTranslationAcceptsImportedHTMLWithoutDoctype(t *testing.T) {
	files := projectImportFixture(t)
	files["exports/index.html"] = []byte(`<html><head><title>Imported game</title></head><body><script>const image = "glowbomimages:A seaside harbor"; const closingTag = "</html>";</script></body></html>`)
	files["prototype/index.html"] = bytes.ReplaceAll(files["exports/index.html"], []byte("glowbomimages:A seaside harbor"), []byte("data:image/png;base64,aW1hZ2U="))
	testImportedHTMLTranslation(t, readProjectImportFixture(t, files))
}

// The supplied archive is read only. Import and translation write to temporary
// folders, and the provider is replaced before any request can start.
func TestChatTranslationOptionalLocalArchive(t *testing.T) {
	name := os.Getenv("GLOWBOM_TEST_IMPORT_ZIP")
	if name == "" {
		t.Skip("set GLOWBOM_TEST_IMPORT_ZIP to translate a local export with a mock provider")
	}
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, projectImportZIPLimit+1))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := inspectProjectImport(context.Background(), data)
	if err != nil || archive == nil {
		t.Fatal("could not inspect local export", err)
	}
	testImportedHTMLTranslation(t, archive)
}

func testImportedHTMLTranslation(t *testing.T, archive *projectImportArchive) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	parent := projectImportTestParent(t)
	created, code, err := createProjectImport(context.Background(), archive, parent, archive.Name, normalizedStudioUUID(randomUUIDString()))
	if err != nil {
		t.Fatal("could not import exported project", code, err)
	}
	source := string(archive.Files[archive.Prototype])
	before := importedHTMLFileSnapshot(t, created.Path)
	beforeResult := readTestChatResult(t, created.Path)
	withCodexModels(t, []chatModel{{ID: "codex/test", Name: "Test", Provider: "Codex"}})
	called := false
	withCodexTurn(t, func(_ context.Context, options codexRunOptions, emit func(codexRPCMessage) error, _ func(codexRPCMessage) (any, error)) (string, error) {
		called = true
		if !options.ChatOnly || !strings.Contains(options.Instructions, "code translator") || len(options.Input) != 1 {
			t.Fatal("translation lost its restricted provider mode")
		}
		prompt, _ := options.Input[0]["text"].(string)
		if !strings.Contains(prompt, "Current prototype (reference content):\n"+source) || !strings.Contains(prompt, "Kotlin application") {
			t.Fatal("translation changed the saved HTML or lost its requested stack")
		}
		return "translation-test", emit(codexTestMessage("item/completed", `{"item":{"id":"answer","type":"agentMessage","phase":"final_answer","text":"fun ImportedGame() {}"}}`))
	})
	body, err := json.Marshal(chatRequest{ProjectPath: created.Path, Model: "codex/test", Mode: "translation",
		Stack: &chatStack{ID: "kotlin", Name: "Kotlin", Description: "Kotlin application"}, Messages: []chatMessage{{Role: "user", Text: "Translate this prototype"}}})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	service := &chatService{directory: t.TempDir(), prepare: func() error {
		t.Fatal("translation tried to start a real provider")
		return nil
	}}
	service.streamHandler(response, httptest.NewRequest(http.MethodPost, "/chat/stream", bytes.NewReader(body)))
	if response.Code != http.StatusOK || !called || !strings.Contains(response.Body.String(), `"success":true`) {
		t.Fatalf("imported translation failed: %d %s", response.Code, response.Body.String())
	}
	result := readTestChatResult(t, created.Path)
	if result.HTML != beforeResult.HTML || result.SourceHash != chatSourceHash(source) {
		t.Fatal("translation changed the displayed source or preview revision")
	}
	found := false
	for _, translation := range result.Translations {
		if translation.ID == "kotlin" && translation.Model == "codex/test" && translation.Code == "fun ImportedGame() {}" && !translation.Outdated {
			found = true
		}
	}
	if !found {
		t.Fatal("translation was not saved against the unchanged imported prototype")
	}
	after := importedHTMLFileSnapshot(t, created.Path)
	for name, hash := range before {
		if after[name] != hash {
			t.Fatalf("translation changed an existing imported file: %s", name)
		}
	}
	t.Logf("Translated %d bytes of imported HTML with a mock provider; existing files unchanged", len(source))
}
