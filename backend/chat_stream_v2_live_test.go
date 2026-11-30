package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLiveV2ChatStreamsBeforeCompletion(t *testing.T) {
	if os.Getenv("GLOWBOM_TEST_OPENCODE_V2_BIN") == "" {
		t.Skip("set GLOWBOM_TEST_OPENCODE_V2_BIN to check real OpenCode 2 streaming")
	}
	t.Setenv("HOME", t.TempDir())
	partialReceived := make(chan struct{})
	var receivedOnce sync.Once
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request any
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(field, text string, finish any) {
			chunk := map[string]any{"id": "stream-fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture", "choices": []any{map[string]any{"index": 0, "delta": map[string]string{field: text}, "finish_reason": finish}}}
			data, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
		send("reasoning_content", "Planning the response", nil)
		send("content", "<!doctype html>", nil)
		send("content", "<html><body>Partial", nil)
		select {
		case <-partialReceived:
		case <-r.Context().Done():
			return
		}
		send("content", "</body></html>", "stop")
		fmt.Fprint(w, "data: [DONE]\n\n")
		w.(http.Flusher).Flush()
	}))
	defer provider.Close()
	_, server, project := startOpenCodeV2LiveFixture(t, map[string]any{"providers": map[string]any{"glowbomfixture": map[string]any{
		"name": "Glowbom local stream fixture", "package": "@ai-sdk/openai-compatible",
		"settings": map[string]string{"baseURL": provider.URL + "/v1", "apiKey": "local-fixture"},
		"models": map[string]any{"fixture": map[string]any{"name": "Fixture", "capabilities": map[string]any{
			"tools": true, "input": []string{"text"}, "output": []string{"text"}}, "limit": map[string]int{"context": 32000, "output": 1024}}},
	}}})
	service := &chatService{directory: project, serverURL: server, client: openCodeHTTPClient(&http.Client{})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := service.models(ctx); err != nil {
		t.Fatal(err)
	}
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server+"/api/event", nil)
	applyOpenCodeServerAuthorization(request)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var observed []string
	var observedMu sync.Mutex
	observingDone := make(chan struct{})
	go func() {
		defer close(observingDone)
		scan := newOpenCodeEventLines(response.Body)
		for scan.Scan() {
			line := scan.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var event struct {
				Type string
				Data map[string]any
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data:")), &event) == nil && (strings.Contains(event.Type, ".text.") || strings.Contains(event.Type, ".reasoning.") || strings.Contains(event.Type, ".step.")) {
				observedMu.Lock()
				observed = append(observed, fmt.Sprintf("%s ordinal=%v", event.Type, event.Data["ordinal"]))
				observedMu.Unlock()
			}
		}
	}()
	defer func() { response.Body.Close(); <-observingDone }()
	var partials []int
	text, err := service.complete(ctx, "glowbomfixture/fixture", "Return a complete HTML document without tools.", []map[string]any{{"type": "text", "text": "Create a fixture page."}}, func(text string) {
		partials = append(partials, len(text))
		if text == "<!doctype html><html><body>Partial" {
			receivedOnce.Do(func() { close(partialReceived) })
		}
	})
	if err != nil {
		observedMu.Lock()
		defer observedMu.Unlock()
		t.Fatalf("real OpenCode 2 did not stream before completion: partial lengths=%v events=%v error=%v", partials, observed, err)
	}
	if text != "<!doctype html><html><body>Partial</body></html>" || len(partials) < 2 {
		t.Fatalf("real OpenCode 2 output: final bytes=%d partial lengths=%v", len(text), partials)
	}
}
