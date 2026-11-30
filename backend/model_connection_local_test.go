package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type localInventoryTestTransport func(*http.Request) (*http.Response, error)

func (transport localInventoryTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func localInventoryTestResponse(request *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: request}
}

func localInventoryCandidate(id, provider, model, endpoint string) localModelConnectionCandidate {
	return localModelConnectionCandidate{ID: id, ProviderID: provider, ModelID: model, Endpoint: endpoint, Package: "@ai-sdk/openai-compatible"}
}

func TestVerifiedLocalModelsReadOllamaInventoryOnceAndExcludeCloud(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	var requests atomic.Int32
	client := &http.Client{Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/api/tags" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected inventory request: %s %s", r.Method, r.URL.Path)
		}
		return localInventoryTestResponse(r, 200, `{"models":[
			{"name":"qwen:latest","model":"qwen:latest","size":1200,"digest":"local-digest"},
			{"name":"cloud:latest","size":1200,"digest":"remote-digest","remote_host":"https://ollama.com"},
			{"name":"remote:latest","size":1200,"digest":"remote-digest","remote_model":"other"},
			{"name":"empty:latest","size":0,"digest":"empty"}
		]}`), nil
	})}
	endpoint := "http://127.0.0.1:11434"
	candidates := []localModelConnectionCandidate{
		localInventoryCandidate("ollama/alias", "ollama", "qwen", endpoint+"/v1"),
		localInventoryCandidate("ollama/exact", "ollama", "qwen:latest", endpoint+"/v1/"),
		localInventoryCandidate("ollama/cloud", "ollama", "cloud:latest", endpoint+"/v1"),
		localInventoryCandidate("ollama/remote", "ollama", "remote:latest", endpoint+"/v1"),
		localInventoryCandidate("ollama/empty", "ollama", "empty:latest", endpoint+"/v1"),
		localInventoryCandidate("ollama/missing", "ollama", "qwen:7b", endpoint+"/v1"),
	}
	got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", candidates)
	want := map[string]string{"ollama/alias": "local", "ollama/exact": "local"}
	if !reflect.DeepEqual(got, want) || requests.Load() != 1 {
		t.Fatalf("local models = %v, requests = %d; want %v and one request", got, requests.Load(), want)
	}
}

func TestVerifiedLocalModelsReadLMStudioNativeModelAndInstanceIDs(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	client := &http.Client{Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.String() != "http://localhost:1234/api/v1/models" {
			t.Fatalf("unexpected inventory request: %s %s", r.Method, r.URL)
		}
		return localInventoryTestResponse(r, 200, `{"models":[{"key":"publisher/model","type":"llm","format":"mlx","size_bytes":1000,"loaded_instances":[{"id":"chosen-name"}]},{"key":"embedding","type":"embedding","format":"gguf","size_bytes":1000},{"key":"unknown","type":"llm","size_bytes":1000}]}`), nil
	})}
	candidates := []localModelConnectionCandidate{}
	for _, id := range []string{"publisher/model", "chosen-name", "embedding", "unknown", "model"} {
		candidates = append(candidates, localInventoryCandidate("lmstudio/"+id, "lmstudio", id, "http://localhost:1234/v1"))
	}
	got := verifiedLocalModelConnections(t.Context(), client, "http://[::1]:4096", candidates)
	want := map[string]string{"lmstudio/publisher/model": "local", "lmstudio/chosen-name": "local"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("local models = %v, want %v", got, want)
	}
}

func TestVerifiedLocalModelsSupportOlderLMStudioInventory(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	var calls []string
	client := &http.Client{Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Path)
		if r.URL.Path == "/api/v1/models" {
			return localInventoryTestResponse(r, 404, ""), nil
		}
		return localInventoryTestResponse(r, 200, `{"data":[{"id":"vision","type":"vlm","compatibility_type":"gguf","state":"not-loaded"},{"id":"unknown","type":"llm","compatibility_type":"gguf"}]}`), nil
	})}
	got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{
		localInventoryCandidate("lm-studio/vision", "lm-studio", "vision", "http://127.0.0.1:1234/v1"),
		localInventoryCandidate("lm-studio/unknown", "lm-studio", "unknown", "http://127.0.0.1:1234/v1"),
	})
	if !reflect.DeepEqual(got, map[string]string{"lm-studio/vision": "local"}) || !reflect.DeepEqual(calls, []string{"/api/v1/models", "/api/v0/models"}) {
		t.Fatalf("local models = %v, requests = %v", got, calls)
	}
}

func TestVerifiedLocalModelsRejectUnsafeEndpointsBeforeRequest(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	client := &http.Client{Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request to %s", r.URL)
		return localInventoryTestResponse(r, 500, ""), nil
	})}
	for _, endpoint := range []string{"https://example.com/v1", "http://localhost.example/v1", "http://192.168.1.10/v1", "http://user:secret@127.0.0.1/v1", "http://127.0.0.1/v1?key=secret", "http://127.0.0.1/v1#fragment", "http://${HOST}/v1", "http://127.0.0.1/proxy/v1", "http://127.0.0.1/%76%31", "file:///v1"} {
		candidate := localInventoryCandidate("ollama/test", "ollama", "test", endpoint)
		if got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{candidate}); len(got) != 0 {
			t.Errorf("endpoint %q got local: %v", endpoint, got)
		}
	}
	for _, candidate := range []localModelConnectionCandidate{
		{ID: "ollama/test", ProviderID: "ollama", ModelID: "test", Endpoint: "http://127.0.0.1/v1", Package: "unknown-package"},
		localInventoryCandidate("unknown/test", "Ollama (local)", "test", "http://127.0.0.1/v1"),
	} {
		if got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{candidate}); len(got) != 0 {
			t.Errorf("unverified provider got local: %v", got)
		}
	}
	candidate := localInventoryCandidate("ollama/test", "ollama", "test", "http://127.0.0.1/v1")
	for _, server := range []string{"http://remote.example:4096", "http://192.168.1.2:4096"} {
		if got := verifiedLocalModelConnections(t.Context(), client, server, []localModelConnectionCandidate{candidate}); len(got) != 0 {
			t.Errorf("remote OpenCode got local: %v", got)
		}
	}
	t.Setenv("OPENCODE_URL", "http://127.0.0.1:4096")
	if got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{candidate}); len(got) != 0 {
		t.Errorf("external OpenCode got local: %v", got)
	}
}

func TestVerifiedLocalModelsNeverForwardCookiesOrFollowRedirects(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	var requests atomic.Int32
	jar, _ := cookiejar.New(nil)
	endpoint, _ := url.Parse("http://127.0.0.1:11434")
	jar.SetCookies(endpoint, []*http.Cookie{{Name: "account", Value: "private"}})
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		t.Error("inherited redirect policy used")
		return nil
	}, Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("inventory request included credentials")
		}
		response := localInventoryTestResponse(r, 302, "")
		response.Header.Set("Location", "https://remote.example/api/tags")
		return response, nil
	})}
	got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{localInventoryCandidate("ollama/test", "ollama", "test", endpoint.String()+"/v1")})
	if len(got) != 0 || requests.Load() != 1 {
		t.Fatalf("redirect produced local models %v or extra requests %d", got, requests.Load())
	}
}

func TestVerifiedLocalModelsDoNotDependOnGlobalTransportType(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	original := http.DefaultTransport
	http.DefaultTransport = localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
		t.Error("global transport used for local inventory")
		return localInventoryTestResponse(r, 500, ""), nil
	})
	t.Cleanup(func() { http.DefaultTransport = original })
	client := &http.Client{Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
		return localInventoryTestResponse(r, 200, `{"models":[{"name":"test:latest","size":10,"digest":"fixture"}]}`), nil
	})}
	got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{localInventoryCandidate("ollama/test", "ollama", "test", "http://127.0.0.1:11434/v1")})
	if got["ollama/test"] != "local" {
		t.Fatalf("custom default transport prevented local verification: %v", got)
	}
}

func TestVerifiedLocalModelsUnknownInventoryResponsesStayUnknown(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	for _, body := range []string{`{"data":[{"id":"test"}]}`, `{"models":[`, strings.Repeat(" ", (2<<20)+1)} {
		client := &http.Client{Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
			return localInventoryTestResponse(r, 200, body), nil
		})}
		got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{localInventoryCandidate("ollama/test", "ollama", "test", "http://127.0.0.1:11434/v1")})
		if len(got) != 0 {
			t.Errorf("unverified response produced local models: %v", got)
		}
	}
}

func TestVerifiedLocalModelsBoundWaitingAndRetainDelayedSuccess(t *testing.T) {
	t.Setenv("OPENCODE_URL", "")
	candidate := localInventoryCandidate("ollama/test", "ollama", "test", "http://127.0.0.1:11434/v1")
	for _, delayedSuccess := range []bool{true, false} {
		t.Run(fmt.Sprint(delayedSuccess), func(t *testing.T) {
			client := &http.Client{Transport: localInventoryTestTransport(func(r *http.Request) (*http.Response, error) {
				if delayedSuccess {
					time.Sleep(20 * time.Millisecond)
					return localInventoryTestResponse(r, 200, `{"models":[{"name":"test:latest","size":10,"digest":"fixture"}]}`), nil
				}
				<-r.Context().Done()
				return nil, r.Context().Err()
			})}
			start := time.Now()
			got := verifiedLocalModelConnections(t.Context(), client, "http://127.0.0.1:4096", []localModelConnectionCandidate{candidate})
			if time.Since(start) > time.Second || (got[candidate.ID] == "local") != delayedSuccess {
				t.Fatalf("delayed success %v got %v after %v", delayedSuccess, got, time.Since(start))
			}
		})
	}
}
