package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type localModelConnectionCandidate struct {
	ID         string
	ProviderID string
	ModelID    string
	Endpoint   string
	Package    string
}

// These checks only read native model inventories. A loopback API can forward
// inference elsewhere, so an OpenAI-compatible model list alone is not proof.
func verifiedLocalModelConnections(ctx context.Context, client *http.Client, serverURL string, candidates []localModelConnectionCandidate) map[string]string {
	verified := map[string]string{}
	if strings.TrimSpace(os.Getenv("OPENCODE_URL")) != "" || !loopbackModelEndpoint(serverURL) {
		return verified
	}
	type inventory struct {
		origin     string
		kind       string
		candidates []localModelConnectionCandidate
	}
	groups := map[string]*inventory{}
	for _, candidate := range candidates {
		kind, origin := localModelInventoryTarget(candidate)
		if kind == "" || candidate.ID == "" || candidate.ModelID == "" {
			continue
		}
		key := kind + ":" + origin
		if groups[key] == nil {
			// Keep catalog checks small even with many custom provider endpoints.
			if len(groups) >= 8 {
				continue
			}
			groups[key] = &inventory{origin: origin, kind: kind}
		}
		groups[key].candidates = append(groups[key].candidates, candidate)
	}
	if len(groups) == 0 {
		return verified
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 250 * time.Millisecond, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 250 * time.Millisecond,
		IdleConnTimeout:     30 * time.Second,
	}
	defer transport.CloseIdleConnections()
	safeClient := &http.Client{Transport: transport, Timeout: 250 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// Production uses the clean transport above. Tests can supply an isolated
	// transport; never copy a cookie jar, redirect policy, or request headers.
	if client != nil && client.Transport != nil {
		safeClient.Transport = client.Transport
	}
	results := make(chan map[string]string, len(groups))
	for _, group := range groups {
		go func() {
			models := localInventoryModels(ctx, safeClient, group.origin, group.kind)
			matched := map[string]string{}
			for _, candidate := range group.candidates {
				id := candidate.ModelID
				if group.kind == "ollama" {
					id = ollamaInventoryModelID(id)
				}
				if models[id] {
					matched[candidate.ID] = "local"
				}
			}
			results <- matched
		}()
	}
	for range groups {
		select {
		case matched := <-results:
			for id, kind := range matched {
				verified[id] = kind
			}
		case <-ctx.Done():
			return verified
		}
	}
	return verified
}

func localModelInventoryTarget(candidate localModelConnectionCandidate) (string, string) {
	if !loopbackModelEndpoint(candidate.Endpoint) {
		return "", ""
	}
	endpoint, err := url.Parse(candidate.Endpoint)
	if err != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || endpoint.RawPath != "" {
		return "", ""
	}
	kind := ""
	switch candidate.Package {
	case "ollama-ai-provider", "ollama-ai-provider-v2":
		kind = "ollama"
	case "@ai-sdk/openai-compatible":
		switch strings.ToLower(candidate.ProviderID) {
		case "ollama", localAIProvider:
			kind = "ollama"
		case "lmstudio", "lm-studio":
			kind = "lmstudio"
		}
	}
	path := strings.TrimSuffix(endpoint.Path, "/")
	if kind == "" || (path != "" && path != "/v1" && !(kind == "ollama" && path == "/api")) {
		return "", ""
	}
	endpoint.Path = ""
	return kind, endpoint.String()
}

func localInventoryModels(ctx context.Context, client *http.Client, origin, kind string) map[string]bool {
	models := map[string]bool{}
	if kind == "ollama" {
		var inventory struct {
			Models []struct {
				Name, Model, Digest string
				Size                int64
				RemoteHost          string `json:"remote_host"`
				RemoteModel         string `json:"remote_model"`
			} `json:"models"`
		}
		if localModelInventoryJSON(ctx, client, origin+"/api/tags", &inventory) != http.StatusOK {
			return models
		}
		for _, model := range inventory.Models {
			if model.RemoteHost != "" || model.RemoteModel != "" || model.Size <= 0 || model.Digest == "" {
				continue
			}
			for _, id := range []string{model.Name, model.Model} {
				if id != "" {
					models[ollamaInventoryModelID(id)] = true
				}
			}
		}
		return models
	}
	var inventory struct {
		Models []struct {
			Type, Key, Format string
			SizeBytes         int64 `json:"size_bytes"`
			LoadedInstances   []struct {
				ID string `json:"id"`
			} `json:"loaded_instances"`
		} `json:"models"`
	}
	status := localModelInventoryJSON(ctx, client, origin+"/api/v1/models", &inventory)
	if status == http.StatusOK {
		for _, model := range inventory.Models {
			if model.Type != "llm" || (model.Format != "gguf" && model.Format != "mlx") || model.SizeBytes <= 0 {
				continue
			}
			if model.Key != "" {
				models[model.Key] = true
			}
			for _, instance := range model.LoadedInstances {
				if instance.ID != "" {
					models[instance.ID] = true
				}
			}
		}
	} else if status == http.StatusNotFound {
		var legacy struct {
			Data []struct {
				ID, Type, State string
				Compatibility   string `json:"compatibility_type"`
			} `json:"data"`
		}
		if localModelInventoryJSON(ctx, client, origin+"/api/v0/models", &legacy) == http.StatusOK {
			for _, model := range legacy.Data {
				if model.ID != "" && (model.Type == "llm" || model.Type == "vlm") && (model.Compatibility == "gguf" || model.Compatibility == "mlx") && (model.State == "loaded" || model.State == "not-loaded") {
					models[model.ID] = true
				}
			}
		}
	}
	return models
}

func ollamaInventoryModelID(id string) string {
	// Ollama uses :latest only when the model has no explicit tag.
	if !strings.Contains(id[strings.LastIndex(id, "/")+1:], ":") {
		return id + ":latest"
	}
	return id
}

func localModelInventoryJSON(ctx context.Context, client *http.Client, endpoint string, value any) int {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return 0
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode
	}
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, value) != nil {
		return 0
	}
	return http.StatusOK
}
