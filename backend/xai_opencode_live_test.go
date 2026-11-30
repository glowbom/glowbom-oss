package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

// This opt-in check reads an existing local login and xAI's model list. It
// never generates media, refreshes a token, or writes credential storage.
func TestXAIOpenCodeLiveReadOnly(t *testing.T) {
	endpoint := os.Getenv("GLOWBOM_TEST_XAI_OPENCODE_URL")
	if endpoint == "" {
		t.Skip("set GLOWBOM_TEST_XAI_OPENCODE_URL for the read-only local credential check")
	}
	if !loopbackModelEndpoint(endpoint) {
		t.Fatal("the credential check requires a local OpenCode server")
	}
	t.Setenv(grokSubscriptionMediaFlag, "1")
	previousDemo := currentDemoAccess.Load()
	currentDemoAccess.Store(nil)
	t.Cleanup(func() { currentDemoAccess.Store(previousDemo) })
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	service := &chatService{serverURL: endpoint, client: client}
	previous := xAIOpenCodeSubscriptionReader
	xAIOpenCodeSubscriptionReader = service.readXAIOpenCodeSubscription
	t.Cleanup(func() { xAIOpenCodeSubscriptionReader = previous })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	credential, err := resolveProjectIconSubscription(ctx, false)
	if err != nil || credential.OpenCodeID == "" || credential.AuthFile != "" {
		t.Fatal("could not resolve the current OpenCode subscription")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.x.ai/v1/models", nil)
	if err != nil {
		t.Fatal("could not prepare the model-list check")
	}
	req.Header.Set("Authorization", "Bearer "+credential.Bearer)
	response, err := client.Do(req)
	if err != nil {
		t.Fatal("could not reach the model-list endpoint")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("model-list authentication returned HTTP %d", response.StatusCode)
	}
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&models) != nil {
		t.Fatal("could not read the model list")
	}
	for _, model := range models.Data {
		if model.ID == "grok-imagine-image-2.0" {
			t.Log("current OpenCode subscription accepted; Grok image model listed; no media generated")
			return
		}
	}
	t.Fatal("the current subscription did not list the expected image model")
}
