package main

import (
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

func modelConnectionFixture(t *testing.T, protocol string, response func(*http.Request) string) *chatService {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("OPENCODE_URL", "")
	t.Setenv("OPENCODE_SERVER_PASSWORD", "")
	t.Setenv("GLOWBOM_CURSOR_BIN", "/missing/connection-test-cursor")
	t.Setenv("GLOWBOM_CLAUDE_CODE_BIN", "/missing/connection-test-claude")
	state := getOpenCodeOpenAIAuthState()
	t.Cleanup(func() {
		openCodeOpenAIAuthStateCache.mu.Lock()
		openCodeOpenAIAuthStateCache.state = state
		openCodeOpenAIAuthStateCache.mu.Unlock()
	})
	setOpenCodeOpenAIAuthState("opencode-config", "")
	service := &chatService{serverURL: "http://127.0.0.1:32981", directory: "/metadata-fixture", prepare: func() error { return nil }}
	old := openCodeProtocol(service.serverURL)
	setOpenCodeProtocol(service.serverURL, protocol)
	t.Cleanup(func() { setOpenCodeProtocol(service.serverURL, old) })
	service.client = &http.Client{Transport: providerStatusTransport(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet {
			t.Error("metadata lookup tried to mutate the runtime")
		}
		body := response(request)
		status := http.StatusOK
		if body == "" {
			body, status = `{}`, http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	return service
}

func assertModelConnection(t *testing.T, model chatModel, route, kind string) {
	t.Helper()
	if model.Connection == nil || model.Connection.Route != route || model.Connection.Type != kind {
		t.Fatalf("%s connection = %+v, want %s/%s", model.ID, model.Connection, route, kind)
	}
	encoded, err := json.Marshal(model)
	if err != nil || strings.Contains(string(encoded), "private-") || strings.Contains(string(encoded), "subscription") || strings.Contains(string(encoded), "auth.json") {
		t.Fatalf("connection leaked private or unverified information: %s", encoded)
	}
	if kind == "" && strings.Contains(string(encoded), `"type"`) {
		t.Fatal("unknown connection type should be omitted")
	}
}

func TestModelConnectionRoutesMatchActualDispatch(t *testing.T) {
	for _, test := range []struct{ id, route, kind string }{
		{"openai/test", "opencode", ""}, {"anthropic/test", "opencode", ""},
		{"claude-agent/test", "opencode", ""}, {"custom-provider/test", "opencode", ""},
		{"ollama/test", "opencode", ""}, {localAIProvider + "/test", "opencode", ""},
		{"ollama/" + localMiMoModel, "opencode", ""}, {localAIProvider + "/" + localMiMoModel, "direct", "local"},
		{"codex/test", "direct", ""}, {"cursor/test", "direct", ""},
		{"claude-code/default", "direct", ""}, {"acp/acp-1", "direct", ""},
		{appleIntelligenceProvider + "/test", "direct", "local"},
	} {
		assertModelConnection(t, chatModel{ID: test.id, Connection: modelConnection(test.id, "")}, test.route, test.kind)
	}
}

func TestModelConnectionV2UsesActiveMethodAndIntegrationID(t *testing.T) {
	for _, test := range []struct{ name, connections, kind string }{
		{"OAuth", `[{"type":"credential","method":"oauth","access":"private-access"}]`, "account"},
		{"API key", `[{"type":"credential","method":"key","key":"private-key"}]`, "api-key"},
		{"active key before OAuth", `[{"type":"credential","method":"key"},{"type":"credential","method":"oauth"}]`, "api-key"},
		{"environment before OAuth", `[{"type":"env","name":"private-variable"},{"type":"credential","method":"oauth"}]`, ""},
		{"external credential", `[{"type":"credential","method":"external"}]`, ""},
		{"needs auth", `[{"type":"credential","method":"oauth","status":{"status":"needs_auth","message":"private-status"}}]`, ""},
		{"no connection", `[]`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := modelConnectionFixture(t, "v2", func(request *http.Request) string {
				if request.URL.Query().Get("location[directory]") != "/metadata-fixture" {
					t.Error("metadata lost its runtime location")
				}
				switch request.URL.Path {
				case "/api/integration":
					return `{"data":[{"id":"actual-account","connections":` + test.connections + `}]}`
				case "/api/provider":
					return `{"data":[{"id":"custom-provider","integrationID":"actual-account"},{"id":"disabled","integrationID":"actual-account","activation":"disabled"},{"id":"actual-account"}]}`
				default:
					t.Error("unexpected metadata endpoint", request.URL.Path)
					return ""
				}
			})
			t.Setenv("OPENCODE_URL", service.serverURL)
			models := []chatModel{{ID: "custom-provider/test"}, {ID: "disabled/test"}, {ID: "actual-account/test"}}
			service.annotateModelConnections(t.Context(), models)
			assertModelConnection(t, models[0], "opencode", test.kind)
			assertModelConnection(t, models[1], "opencode", "")
			assertModelConnection(t, models[2], "opencode", "")
		})
	}
}

func TestModelConnectionV1RequiresActiveAPIAndLocalAuth(t *testing.T) {
	for _, test := range []struct{ source, auth, kind string }{
		{"api", "api", "api-key"}, {"api", "oauth", ""},
		{"custom", "oauth", ""}, {"custom", "api", ""},
		{"env", "oauth", ""}, {"config", "api", ""}, {"", "api", ""},
	} {
		t.Run(test.source+"/"+test.auth, func(t *testing.T) {
			service := modelConnectionFixture(t, "v1", func(request *http.Request) string {
				if request.URL.Path != "/config/providers" {
					t.Error("unexpected endpoint", request.URL.Path)
				}
				return `{"providers":[{"id":"openai","source":"` + test.source + `","key":"private-stored-key","models":{"test":{}}}]}`
			})
			paths, _ := userOpenCodeRuntimePaths()
			if err := os.MkdirAll(filepath.Dir(paths.AuthFile), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(paths.AuthFile, []byte(`{"openai":{"type":"`+test.auth+`","key":"private-stored-key","access":"private-token"}}`), 0600); err != nil {
				t.Fatal(err)
			}
			models := []chatModel{{ID: "openai/test"}}
			service.annotateModelConnections(t.Context(), models)
			assertModelConnection(t, models[0], "opencode", test.kind)
			t.Setenv("OPENCODE_URL", service.serverURL)
			service.annotateModelConnections(t.Context(), models)
			assertModelConnection(t, models[0], "opencode", "")
		})
	}
}

func TestModelConnectionLocalRequiresManagedSetup(t *testing.T) {
	service := modelConnectionFixture(t, "v1", func(*http.Request) string {
		return `{"providers":[{"id":"ollama","source":"config","options":{"baseURL":"http://127.0.0.1:11434/v1"},"models":{"cloud":{}}}]}`
	})
	if err := saveLocalAIState(localAIState{"downloaded": {"name": "Downloaded"}}); err != nil {
		t.Fatal(err)
	}
	models := []chatModel{{ID: localAIProvider + "/downloaded"}, {ID: localAIProvider + "/unknown"}, {ID: "ollama/cloud"}}
	service.annotateModelConnections(t.Context(), models)
	assertModelConnection(t, models[0], "opencode", "local")
	assertModelConnection(t, models[1], "opencode", "")
	assertModelConnection(t, models[2], "opencode", "")
	t.Setenv("OPENCODE_URL", "https://remote.example")
	service.serverURL = "https://remote.example"
	service.annotateModelConnections(t.Context(), models)
	assertModelConnection(t, models[0], "opencode", "")
}

func TestModelConnectionMetadataWaitIsBoundedAndRefreshes(t *testing.T) {
	method := "oauth"
	service := modelConnectionFixture(t, "v2", func(request *http.Request) string {
		if request.URL.Path == "/api/integration" {
			time.Sleep(30 * time.Millisecond)
			return `{"data":[{"id":"account","connections":[{"type":"credential","method":"` + method + `"}]}]}`
		}
		return `{"data":[{"id":"openai","integrationID":"account"}]}`
	})
	models := []chatModel{{ID: "openai/test"}}
	service.annotateModelConnections(t.Context(), models)
	assertModelConnection(t, models[0], "opencode", "account")
	method = "key"
	service.annotateModelConnections(t.Context(), models)
	assertModelConnection(t, models[0], "opencode", "api-key")
	canceled := make(chan struct{})
	service.client.Transport = providerStatusTransport(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		close(canceled)
		return nil, request.Context().Err()
	})
	start := time.Now()
	service.annotateModelConnections(t.Context(), models)
	assertModelConnection(t, models[0], "opencode", "")
	if time.Since(start) > time.Second {
		t.Fatal("optional metadata delayed the catalog")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("metadata request was not canceled")
	}
}

func TestModelConnectionMissingMetadataPreservesCatalog(t *testing.T) {
	for _, body := range []string{"", "not JSON", `{}`, `{"data":null}`} {
		t.Run(body, func(t *testing.T) {
			service := modelConnectionFixture(t, "v2", func(*http.Request) string { return body })
			models := []chatModel{{ID: "openai/test", Name: "Test", Provider: "OpenAI", Images: true, Build: true, IsDefault: true}, {ID: "codex/test", Connection: modelConnection("codex/test", "account")}}
			service.annotateModelConnections(t.Context(), models)
			assertModelConnection(t, models[0], "opencode", "")
			assertModelConnection(t, models[1], "direct", "account")
			if len(models) != 2 || models[0].ID != "openai/test" || models[0].Name != "Test" || !models[0].Images || !models[0].Build || !models[0].IsDefault {
				t.Fatal("optional metadata changed catalog behavior")
			}
		})
	}
}

func TestModelConnectionInvalidLocalAuthStaysUnknown(t *testing.T) {
	for _, auth := range []string{"", `not JSON`, `{"openai":{"type":"api"}} trailing`, strings.Repeat("x", (1<<20)+1)} {
		t.Run("invalid auth", func(t *testing.T) {
			service := modelConnectionFixture(t, "v1", func(*http.Request) string {
				return `{"providers":[{"id":"openai","source":"api","models":{"test":{}}}]}`
			})
			paths, _ := userOpenCodeRuntimePaths()
			if err := os.MkdirAll(filepath.Dir(paths.AuthFile), 0700); err != nil {
				t.Fatal(err)
			}
			if auth != "" {
				if err := os.WriteFile(paths.AuthFile, []byte(auth), 0600); err != nil {
					t.Fatal(err)
				}
			}
			models := []chatModel{{ID: "openai/test"}}
			service.annotateModelConnections(t.Context(), models)
			assertModelConnection(t, models[0], "opencode", "")
		})
	}
}

func TestModelConnectionDirectRuntimeTypesUseExistingStatus(t *testing.T) {
	for _, test := range []struct{ scenario, kind string }{{"ready", "account"}, {"account-api-key", "api-key"}, {"account-external", ""}} {
		t.Run("Codex/"+test.scenario, func(t *testing.T) {
			audit := mockCodexRuntime(t, test.scenario)
			models, err := codexChatModels(codexRuntimeTestContext(t))
			if err != nil || len(models) == 0 {
				t.Fatal("mock catalog", err)
			}
			for _, model := range models {
				assertModelConnection(t, model, "direct", test.kind)
			}
			reads := 0
			for _, record := range codexRuntimeRecords(t, audit) {
				if record.Method == "account/read" {
					reads++
				}
			}
			if reads != 1 {
				t.Fatalf("metadata added account calls: %d", reads)
			}
		})
	}
	for _, test := range []struct{ method, kind string }{{"claude.ai", "account"}, {"oauth_token", "account"}, {"api_key", "api-key"}, {"api_key_helper", "api-key"}, {"third_party", ""}, {"", ""}} {
		t.Run("Claude/"+test.method, func(t *testing.T) {
			t.Setenv("GLOWBOM_CLAUDE_CODE_BIN", fakeClaudeCode(t, "printf '%s\\n' '{\"loggedIn\":true,\"authMethod\":\""+test.method+"\",\"email\":\"private-email\"}'\n"))
			models := listClaudeCodeModels(t.Context())
			if len(models) != 4 {
				t.Fatal("mock models missing")
			}
			for _, model := range models {
				assertModelConnection(t, model, "direct", test.kind)
			}
		})
	}
}

func TestModelConnectionPublicChatAndBookCatalogsAgree(t *testing.T) {
	service := modelConnectionFixture(t, "v2", func(*http.Request) string { return "" })
	withCodexModels(t, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/api/info":
			io.WriteString(w, `{"version":"2.2.4"}`)
		case "/api/provider":
			io.WriteString(w, `{"data":[{"id":"custom-provider","name":"Fixture","integrationID":"account","activation":"enabled"}]}`)
		case "/api/model":
			io.WriteString(w, `{"data":[{"id":"test","name":"Test","providerID":"custom-provider","enabled":true,"capabilities":{"input":["text"],"output":["text"],"tools":true}}]}`)
		case "/api/integration":
			io.WriteString(w, `{"data":[{"id":"account","connections":[{"type":"credential","method":"oauth","access":"private-token"}]}]}`)
		default:
			http.NotFound(w, request)
		}
	}))
	defer server.Close()
	t.Setenv("OPENCODE_URL", server.URL)
	setOpenCodeProtocol(server.URL, "v2")
	t.Cleanup(func() { openCodeProtocols.Delete(server.URL) })
	service.serverURL, service.client = server.URL, openCodeHTTPClient(server.Client())
	for _, handler := range []http.HandlerFunc{service.modelsHandler, projectBookModelsHandler} {
		response := httptest.NewRecorder()
		handler(response, httptest.NewRequest(http.MethodGet, "/models", nil))
		var catalog struct {
			Models []chatModel `json:"models"`
		}
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &catalog) != nil || len(catalog.Models) != 1 {
			t.Fatalf("catalog: %d %s", response.Code, response.Body.String())
		}
		assertModelConnection(t, catalog.Models[0], "opencode", "account")
	}
}
