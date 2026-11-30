package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Keep the provider turn open until the HTTP client has received partial output.
// A recorder or a completed provider response cannot prove that SSE is flushed.
func TestChatModesFlushPartialOutputBeforeProviderCompletes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GLOWBOM_CURSOR_BIN", "/missing/cursor-stream-test")
	rememberCursorModels(nil)
	for _, route := range []string{"opencode", "codex"} {
		for _, mode := range []string{"chat", "prototype", "translation"} {
			t.Run(route+"/"+mode, func(t *testing.T) {
				project := translationProject(t)
				first := "Hello"
				if mode == "prototype" {
					first = "<!doctype html><html><body>"
				} else if mode == "translation" {
					first = "package example\n\n"
				}
				second := first + "partial output"
				model := "test/model"
				service := &chatService{directory: project, prepare: func() error { return nil }}
				if route == "codex" {
					model = "codex/test"
					withCodexModels(t, []chatModel{{ID: model, Name: "Test", Provider: "Codex", Build: true}})
					withCodexTurn(t, func(ctx context.Context, _ codexRunOptions, emit func(codexRPCMessage) error, _ func(codexRPCMessage) (any, error)) (string, error) {
						for _, event := range []codexRPCMessage{
							codexTestMessage("item/reasoning/summaryTextDelta", `{"itemId":"thinking","summaryIndex":0,"delta":"Planning the response"}`),
							codexTestMessage("item/started", `{"item":{"id":"answer","type":"agentMessage","phase":"final_answer"}}`),
							streamModeCodexDelta(first),
							streamModeCodexDelta("partial output"),
						} {
							if err := emit(event); err != nil {
								return "", err
							}
						}
						<-ctx.Done()
						return "", ctx.Err()
					})
				} else {
					provider := streamModeOpenCodeServer(t, first)
					service.serverURL = provider.URL
					service.client = provider.Client()
				}
				server := httptest.NewServer(http.HandlerFunc(service.streamHandler))
				defer server.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				body, _ := json.Marshal(chatRequest{ProjectPath: project, Model: model, Mode: mode,
					Stack:    &chatStack{ID: "kotlin", Name: "Kotlin", Description: "Kotlin application"},
					Messages: []chatMessage{{Role: "user", Text: "Create the requested output"}},
				})
				request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, strings.NewReader(string(body)))
				if err != nil {
					t.Fatal(err)
				}
				response, err := server.Client().Do(request)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
					t.Fatalf("stream response: %s, %s", response.Status, response.Header.Get("Content-Type"))
				}
				var texts []string
				sawReasoning := false
				scan := bufio.NewScanner(response.Body)
				for scan.Scan() {
					line := scan.Text()
					if !strings.HasPrefix(line, "data: ") {
						continue
					}
					var frame struct {
						Text      string `json:"text"`
						Reasoning string `json:"reasoning"`
						Done      bool   `json:"done"`
					}
					if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame); err != nil {
						t.Fatal(err)
					}
					if frame.Done {
						t.Fatal("turn completed before the client received partial output")
					}
					sawReasoning = sawReasoning || frame.Reasoning == "Planning the response"
					if frame.Text != "" {
						texts = append(texts, frame.Text)
					}
					if frame.Text == second {
						if !sawReasoning || len(texts) != 2 || texts[0] != first {
							t.Fatalf("missing separate reasoning or incremental output: reasoning=%t texts=%q", sawReasoning, texts)
						}
						cancel()
						return
					}
				}
				t.Fatalf("no partial output before completion: texts=%q read error=%v", texts, scan.Err())
			})
		}
	}
}

func streamModeCodexDelta(text string) codexRPCMessage {
	params, _ := json.Marshal(map[string]string{"itemId": "answer", "delta": text})
	return codexRPCMessage{Method: "item/agentMessage/delta", Params: params}
}

func TestOpenCodeChatKeepsStreamingAfterOversizedUnrelatedEvent(t *testing.T) {
	for _, event := range []struct{ name, value string }{
		{"user attachment", `{"type":"message.part.updated","properties":{"part":{"id":"upload","type":"file","url":"data:image/png;base64,` + strings.Repeat("A", 2<<20) + `","messageID":"user","sessionID":"ses_stream"}}}`},
		{"other session", `{"type":"message.part.updated","properties":{"part":{"id":"other","type":"text","text":"` + strings.Repeat("x", 2<<20) + `","messageID":"other","sessionID":"another_session"}}}`},
	} {
		t.Run(event.name, func(t *testing.T) {
			provider := streamModeOpenCodeServer(t, "Code", event.value)
			service := &chatService{directory: t.TempDir(), serverURL: provider.URL, client: provider.Client()}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			received := false
			_, _ = service.complete(ctx, "test/model", "Return code", nil, func(text string) {
				if text == "Codepartial output" {
					received = true
					cancel()
				}
			})
			if !received {
				t.Fatal("an unrelated oversized event stopped live code output")
			}
		})
	}
}

func TestOpenCodeChatReportsClosedStreamBeforeFinalResponse(t *testing.T) {
	reported := make(chan struct{})
	var reportOnce sync.Once
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/session":
			writeJSON(w, map[string]any{"id": "ses_closed", "permission": []map[string]string{{"permission": "*", "pattern": "*", "action": "deny"}}})
		case "/experimental/tool/ids":
			writeJSON(w, []string{})
		case "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {}\n\n")
		case "/session/ses_closed/message":
			select {
			case <-reported:
			case <-r.Context().Done():
				return
			}
			writeJSON(w, map[string]any{"info": map[string]any{}, "parts": []map[string]string{{"type": "text", "text": "Recovered final response"}}})
		default:
			writeJSON(w, true)
		}
	}))
	defer provider.Close()
	service := &chatService{directory: t.TempDir(), serverURL: provider.URL, client: provider.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	text, err := service.complete(ctx, "test/model", "Return code", nil, nil, chatCompletionOptions{OnProgress: func(progress chatProgress) {
		if progress.Status == "Waiting for complete response" {
			reportOnce.Do(func() { close(reported) })
		}
	}})
	if err != nil || text != "Recovered final response" {
		t.Fatalf("closed live stream did not explain the wait and preserve the final response: %q, %v", text, err)
	}
}

func streamModeOpenCodeServer(t *testing.T, first string, preceding ...string) *httptest.Server {
	t.Helper()
	events := make(chan string, len(preceding)+6)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/provider":
			fmt.Fprint(w, `{"connected":["test"],"all":[{"id":"test","models":{"model":{"name":"Model"}}}]}`)
		case "/session":
			writeJSON(w, map[string]any{"id": "ses_stream", "permission": []map[string]string{{"permission": "*", "pattern": "*", "action": "deny"}}})
		case "/experimental/tool/ids":
			writeJSON(w, []string{})
		case "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {}\n\n")
			w.(http.Flusher).Flush()
			for {
				select {
				case event := <-events:
					fmt.Fprintf(w, "data: %s\n\n", event)
					w.(http.Flusher).Flush()
				case <-r.Context().Done():
					return
				}
			}
		case "/session/ses_stream/message":
			var request any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				return
			}
			for _, event := range preceding {
				events <- event
			}
			events <- `{"type":"message.updated","properties":{"info":{"id":"assistant","role":"assistant","sessionID":"ses_stream"}}}`
			events <- `{"type":"message.part.updated","properties":{"part":{"id":"thinking","type":"reasoning","text":"Planning the response","messageID":"assistant","sessionID":"ses_stream"}}}`
			events <- `{"type":"message.part.updated","properties":{"part":{"id":"step","type":"step-start","messageID":"assistant","sessionID":"ses_stream"}}}`
			events <- `{"type":"message.part.updated","properties":{"part":{"id":"answer","type":"text","text":"","messageID":"assistant","sessionID":"ses_stream"}}}`
			delta, _ := json.Marshal(map[string]any{"type": "message.part.delta", "properties": map[string]string{"partID": "answer", "field": "text", "delta": first, "messageID": "assistant", "sessionID": "ses_stream"}})
			events <- string(delta)
			events <- `{"type":"message.part.delta","properties":{"partID":"answer","field":"text","delta":"partial output","messageID":"assistant","sessionID":"ses_stream"}}`
			<-r.Context().Done()
		default:
			writeJSON(w, true)
		}
	}))
	t.Cleanup(server.Close)
	return server
}
