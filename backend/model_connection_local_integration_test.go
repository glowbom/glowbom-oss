package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRuntimeLocalConnectionsUseExactNativeInventory(t *testing.T) {
	for _, protocol := range []string{"v1", "v2"} {
		t.Run(protocol, func(t *testing.T) {
			var calls atomic.Int32
			native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				if request.Method != http.MethodGet || request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" {
					t.Error("inventory received credentials or a non-read request")
				}
				switch request.URL.Path {
				case "/api/tags":
					io.WriteString(w, `{"models":[{"name":"gpt-oss:20b","size":1000,"digest":"fixture"},{"name":"cloud:latest","size":1000,"digest":"fixture","remote_host":"https://ollama.com"}]}`)
				case "/api/v1/models":
					io.WriteString(w, `{"models":[{"key":"qwen/qwen3-coder-30b","type":"llm","format":"gguf","size_bytes":1000,"loaded_instances":[{"id":"loaded-model"}]}]}`)
				default:
					t.Error("unexpected inventory path", request.URL.Path)
					http.NotFound(w, request)
				}
			}))
			defer native.Close()
			service := modelConnectionFixture(t, protocol, func(request *http.Request) string {
				var value any
				switch request.URL.Path {
				case "/config/providers":
					value = map[string]any{"providers": []any{
						map[string]any{"id": "ollama", "source": "config", "options": map[string]string{"baseURL": native.URL + "/v1"}, "models": map[string]any{
							"alias":           map[string]any{"api": map[string]string{"id": "gpt-oss:20b", "url": "https://remote.invalid/v1", "npm": "@ai-sdk/openai-compatible"}},
							"llama3.1":        map[string]any{"api": map[string]string{"npm": "@ai-sdk/openai-compatible"}},
							"cloud":           map[string]any{"api": map[string]string{"npm": "@ai-sdk/openai-compatible"}},
							"settings-header": map[string]any{"api": map[string]string{"id": "gpt-oss:20b", "npm": "@ai-sdk/openai-compatible"}, "options": map[string]any{"headers": map[string]string{"Authorization": "private-override"}}},
							"model-endpoint":  map[string]any{"api": map[string]string{"id": "gpt-oss:20b", "npm": "@ai-sdk/openai-compatible"}, "options": map[string]string{"baseURL": "https://remote.invalid/v1"}},
						}},
						map[string]any{"id": "lmstudio", "source": "config", "options": map[string]string{"baseURL": native.URL + "/v1"}, "models": map[string]any{
							"alias": map[string]any{"api": map[string]string{"id": "loaded-model", "npm": "@ai-sdk/openai-compatible"}},
						}},
						map[string]any{"id": "remote-override", "source": "config", "options": map[string]string{"baseURL": "https://remote.invalid/v1"}, "models": map[string]any{
							"test": map[string]any{"api": map[string]string{"id": "gpt-oss:20b", "url": native.URL + "/v1", "npm": "ollama-ai-provider"}},
						}},
					}}
				case "/api/integration":
					value = map[string]any{"data": []any{}}
				case "/api/provider":
					value = map[string]any{"data": []any{
						map[string]any{"id": "ollama", "activation": "enabled", "package": "@ai-sdk/openai-compatible", "settings": map[string]string{"baseURL": native.URL + "/v1"}},
						map[string]any{"id": "lmstudio", "activation": "enabled", "package": "@ai-sdk/openai-compatible", "settings": map[string]string{"baseURL": native.URL + "/v1"}},
					}}
				case "/api/model":
					value = map[string]any{"data": []any{
						map[string]any{"providerID": "ollama", "id": "alias", "modelID": "gpt-oss:20b", "enabled": true},
						map[string]any{"providerID": "ollama", "id": "llama3.1", "modelID": "llama3.1", "enabled": true},
						map[string]any{"providerID": "ollama", "id": "cloud", "modelID": "cloud", "enabled": true},
						map[string]any{"providerID": "lmstudio", "id": "alias", "modelID": "loaded-model", "enabled": true},
						map[string]any{"providerID": "ollama", "id": "remote-override", "modelID": "gpt-oss:20b", "enabled": true, "settings": map[string]string{"baseURL": "https://remote.invalid/v1"}},
						map[string]any{"providerID": "ollama", "id": "settings-header", "modelID": "gpt-oss:20b", "enabled": true, "settings": map[string]any{"headers": map[string]string{"Authorization": "private-override"}}},
						map[string]any{"providerID": "ollama", "id": "model-endpoint", "modelID": "gpt-oss:20b", "enabled": true, "settings": map[string]string{"baseURL": "https://remote.invalid/v1"}},
					}}
				default:
					t.Error("unexpected OpenCode path", request.URL.Path)
				}
				encoded, _ := json.Marshal(value)
				return string(encoded)
			})
			t.Setenv("OPENCODE_SERVER_PASSWORD", "private-runtime-password")
			models := []chatModel{{ID: "ollama/alias"}, {ID: "ollama/llama3.1"}, {ID: "ollama/cloud"}, {ID: "lmstudio/alias"}, {ID: "remote-override/test"}, {ID: "ollama/remote-override"}, {ID: "ollama/settings-header"}, {ID: "ollama/model-endpoint"}}
			service.annotateModelConnections(t.Context(), models)
			for index, kind := range []string{"local", "", "", "local", "", "", "", ""} {
				assertModelConnection(t, models[index], "opencode", kind)
			}
			if calls.Load() != 2 {
				t.Fatalf("inventory was not deduplicated: %d", calls.Load())
			}
		})
	}
}

func TestOfflineLocalInventoryKeepsVerifiedAPIKeyBadge(t *testing.T) {
	native := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { <-request.Context().Done() }))
	defer native.Close()
	service := modelConnectionFixture(t, "v1", func(*http.Request) string {
		return `{"providers":[{"id":"explabs","source":"config","key":"private-api-key","models":{"test":{"api":{"npm":"@ai-sdk/openai-compatible"}}}},{"id":"lmstudio","source":"config","options":{"baseURL":"` + native.URL + `/v1"},"models":{"test":{"api":{"npm":"@ai-sdk/openai-compatible"}}}}]}`
	})
	writeModelConnectionAuthFixture(t, `{"explabs":{"type":"api","key":"private-api-key"}}`)
	models := []chatModel{{ID: "explabs/test"}, {ID: "lmstudio/test"}}
	start := time.Now()
	service.annotateModelConnections(t.Context(), models)
	assertModelConnection(t, models[0], "opencode", "api-key")
	assertModelConnection(t, models[1], "opencode", "")
	if time.Since(start) > 300*time.Millisecond {
		t.Fatal("offline inventory delayed unrelated metadata")
	}
}
