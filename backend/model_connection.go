package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Connection describes routing and verified authentication, not plan benefits.
// Unknown authentication stays absent instead of guessing from a provider name.
type chatModelConnection struct {
	Route string `json:"route"`
	Type  string `json:"type,omitempty"`
}

// OpenCode versions use different display names for these two provider IDs.
func openCodeProviderDisplayName(providerID, fallback string) string {
	switch providerID {
	case "opencode":
		return "OpenCode Console"
	case "opencode-go":
		return "OpenCode Go"
	default:
		return fallback
	}
}

func modelConnection(model, verifiedType string) *chatModelConnection {
	route := "opencode"
	if isManagedMiMoModel(model) || isAppleIntelligenceModel(model) || strings.HasPrefix(model, "codex/") || isBuildOnlyCLIModel(model) {
		route = "direct"
	}
	if isAppleIntelligenceModel(model) || (isManagedMiMoModel(model) && loopbackModelEndpoint(localChatBaseURL)) {
		verifiedType = "local"
	}
	return &chatModelConnection{Route: route, Type: verifiedType}
}

func loopbackModelEndpoint(endpoint string) bool {
	value, err := url.Parse(endpoint)
	if err != nil || (value.Scheme != "http" && value.Scheme != "https") || value.User != nil || value.Hostname() == "" {
		return false
	}
	host := value.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	return net.ParseIP(host).IsLoopback()
}

type modelConnectionTypes map[string]string

// Compare credentials without retaining their values in decoded metadata.
// Explicit empty/null options must still override the provider's saved key.
type modelConnectionKey struct {
	defined     bool
	usable      bool
	fingerprint [32]byte
}

func (key *modelConnectionKey) UnmarshalJSON(data []byte) error {
	*key = modelConnectionKey{defined: true}
	var value string
	if json.Unmarshal(data, &value) == nil && strings.TrimSpace(value) != "" && !strings.ContainsAny(value, "\r\n\x00") {
		key.usable = true
		key.fingerprint = sha256.Sum256([]byte(value))
	}
	return nil
}

type modelConnectionAuth struct {
	Type string             `json:"type"`
	Key  modelConnectionKey `json:"key"`
}

type modelConnectionOptions struct {
	APIKey  modelConnectionKey         `json:"apiKey"`
	BaseURL string                     `json:"baseURL"`
	Headers map[string]json.RawMessage `json:"headers"`
	Fetch   json.RawMessage            `json:"fetch"`
}

type modelConnectionRuntimeModel struct {
	API struct {
		ID  string `json:"id"`
		URL string `json:"url"`
		NPM string `json:"npm"`
	} `json:"api"`
	Headers map[string]json.RawMessage `json:"headers"`
	Options modelConnectionOptions     `json:"options"`
}

type modelConnectionRuntimeProvider struct {
	ID      string                                 `json:"id"`
	Source  string                                 `json:"source"`
	NPM     string                                 `json:"npm"`
	Key     modelConnectionKey                     `json:"key"`
	Options modelConnectionOptions                 `json:"options"`
	Models  map[string]modelConnectionRuntimeModel `json:"models"`
}

func verifiedRuntimeAPIKey(provider modelConnectionRuntimeProvider, model modelConnectionRuntimeModel, auth modelConnectionAuth) bool {
	if auth.Type != "api" || !auth.Key.usable || (provider.Source != "api" && provider.Source != "config") {
		return false
	}
	// Custom config sets source=config even when the saved key is retained.
	// Restrict that case to the standard SDK whose effective key rules we know.
	if provider.Source == "config" && model.API.NPM != "@ai-sdk/openai-compatible" {
		return false
	}
	if len(provider.Options.Headers) > 0 || len(model.Headers) > 0 || len(model.Options.Headers) > 0 ||
		len(provider.Options.Fetch) > 0 || len(model.Options.Fetch) > 0 || model.Options.APIKey.defined {
		return false
	}
	effective := provider.Key
	if provider.Options.APIKey.defined {
		effective = provider.Options.APIKey
	}
	return effective.usable && effective.fingerprint == auth.Key.fingerprint
}

// Lookup follows runtime preparation so it uses the detected protocol. Missing
// metadata can delay a catalog by at most this short budget, never fail it.
func (s *chatService) annotateModelConnections(ctx context.Context, models []chatModel) {
	needsOpenCode := false
	for _, model := range models {
		needsOpenCode = needsOpenCode || modelConnection(model.ID, "").Route == "opencode"
	}
	if !needsOpenCode {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	type metadata struct {
		types modelConnectionTypes
		local map[string]bool
	}
	result := make(chan metadata, 1)
	go func() {
		var types modelConnectionTypes
		if openCodeProtocol(s.serverURL) == "v2" {
			types = s.readV2ModelConnectionTypes(ctx)
		} else {
			types = s.readV1ModelConnectionTypes(ctx)
		}
		var local map[string]bool
		if ctx.Err() == nil {
			local = s.managedLocalModelTypes()
		}
		result <- metadata{types: types, local: local}
	}()
	value := metadata{}
	select {
	case value = <-result:
	case <-ctx.Done():
	}
	for i := range models {
		if models[i].Connection == nil {
			models[i].Connection = modelConnection(models[i].ID, "")
		}
		if models[i].Connection.Route == "opencode" {
			provider, _, _ := strings.Cut(models[i].ID, "/")
			typeName := value.types[models[i].ID]
			if typeName == "" {
				typeName = value.types[provider+"/"]
			}
			if value.local[models[i].ID] {
				typeName = "local"
			}
			models[i].Connection = modelConnection(models[i].ID, typeName)
		}
	}
}

func (s *chatService) readV2ModelConnectionTypes(ctx context.Context) modelConnectionTypes {
	var integrations struct {
		Data []onboardingIntegration `json:"data"`
	}
	if onboardingNativeJSON(ctx, s, "/api/integration", &integrations) != nil {
		if ctx.Err() != nil {
			return nil
		}
		integrations.Data = nil
	}
	byIntegration := map[string]string{}
	for _, integration := range integrations.Data {
		if len(integration.Connections) == 0 {
			continue
		}
		active := integration.Connections[0]
		if active.Type != "credential" || active.Status != nil {
			continue
		}
		switch active.Method {
		case "oauth":
			byIntegration[integration.ID] = "account"
		case "key":
			byIntegration[integration.ID] = "api-key"
		}
	}
	var providers struct {
		Data []struct {
			ID            string                     `json:"id"`
			IntegrationID string                     `json:"integrationID"`
			Activation    string                     `json:"activation"`
			Package       string                     `json:"package"`
			Settings      modelConnectionOptions     `json:"settings"`
			Headers       map[string]json.RawMessage `json:"headers"`
		} `json:"data"`
	}
	if onboardingNativeJSON(ctx, s, "/api/provider", &providers) != nil {
		return nil
	}
	types := modelConnectionTypes{}
	localProviders := map[string]localModelConnectionCandidate{}
	for _, provider := range providers.Data {
		if provider.Activation != "disabled" && byIntegration[provider.IntegrationID] != "" {
			// Provider-level types are expanded against the returned model IDs.
			types[provider.ID+"/"] = byIntegration[provider.IntegrationID]
		}
		candidate := localModelConnectionCandidate{ProviderID: provider.ID, Endpoint: provider.Settings.BaseURL, Package: provider.Package}
		if kind, _ := localModelInventoryTarget(candidate); kind != "" && provider.Activation != "disabled" && len(provider.Headers) == 0 && len(provider.Settings.Headers) == 0 && len(provider.Settings.Fetch) == 0 {
			localProviders[provider.ID] = candidate
		}
	}
	if len(localProviders) > 0 {
		localCtx, cancel, ok := modelLocalMetadataContext(ctx)
		if !ok {
			return types
		}
		defer cancel()
		var models struct {
			Data []struct {
				ID         string                     `json:"id"`
				ModelID    string                     `json:"modelID"`
				ProviderID string                     `json:"providerID"`
				Package    string                     `json:"package"`
				Enabled    bool                       `json:"enabled"`
				Settings   modelConnectionOptions     `json:"settings"`
				Headers    map[string]json.RawMessage `json:"headers"`
			} `json:"data"`
		}
		if onboardingNativeJSON(localCtx, s, "/api/model", &models) == nil {
			var candidates []localModelConnectionCandidate
			for _, model := range models.Data {
				candidate, ok := localProviders[model.ProviderID]
				// Model-level endpoint overrides need their own routing proof.
				if !ok || !model.Enabled || model.ModelID == "" || model.Settings.BaseURL != "" || len(model.Headers) != 0 || len(model.Settings.Headers) != 0 || len(model.Settings.Fetch) != 0 {
					continue
				}
				candidate.ID, candidate.ModelID = model.ProviderID+"/"+model.ID, model.ModelID
				if model.Package != "" {
					candidate.Package = model.Package
				}
				candidates = append(candidates, candidate)
			}
			s.addVerifiedLocalConnections(localCtx, types, candidates)
		}
	}
	return types
}

func (s *chatService) readV1ModelConnectionTypes(ctx context.Context) modelConnectionTypes {
	var catalog struct {
		Providers []modelConnectionRuntimeProvider `json:"providers"`
	}
	if s.json(ctx, http.MethodGet, "/config/providers", nil, &catalog) != nil {
		return nil
	}
	auth := s.localModelAuthMetadata()
	types := modelConnectionTypes{}
	var candidates []localModelConnectionCandidate
	for _, provider := range catalog.Providers {
		for model, definition := range provider.Models {
			typeName := ""
			if verifiedRuntimeAPIKey(provider, definition, auth[provider.ID]) {
				typeName = "api-key"
			}
			types[provider.ID+"/"+model] = typeName
			if definition.Options.BaseURL != "" || len(provider.Options.Fetch) != 0 || len(definition.Options.Fetch) != 0 || len(provider.Options.Headers) != 0 || len(definition.Headers) != 0 || len(definition.Options.Headers) != 0 {
				continue
			}
			candidate := localModelConnectionCandidate{ID: provider.ID + "/" + model, ProviderID: provider.ID, ModelID: definition.API.ID, Endpoint: provider.Options.BaseURL, Package: definition.API.NPM}
			if candidate.ModelID == "" {
				candidate.ModelID = model
			}
			if candidate.Endpoint == "" {
				candidate.Endpoint = definition.API.URL
			}
			if candidate.Package == "" {
				candidate.Package = provider.NPM
			}
			candidates = append(candidates, candidate)
		}
	}
	s.addVerifiedLocalConnections(ctx, types, candidates)
	return types
}

func (s *chatService) addVerifiedLocalConnections(ctx context.Context, types modelConnectionTypes, candidates []localModelConnectionCandidate) {
	localCtx, cancel, ok := modelLocalMetadataContext(ctx)
	if !ok {
		return
	}
	defer cancel()
	for id, kind := range verifiedLocalModelConnections(localCtx, nil, s.serverURL, candidates) {
		types[id] = kind
	}
}

func modelLocalMetadataContext(ctx context.Context) (context.Context, context.CancelFunc, bool) {
	// Leave time to return already verified account/key metadata when a local
	// app is offline. Local inventories share a shorter part of the same budget.
	budget := 100 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining < 20*time.Millisecond {
			return ctx, func() {}, false
		}
		budget = min(budget, remaining/2)
	}
	localCtx, cancel := context.WithTimeout(ctx, budget)
	return localCtx, cancel, true
}

func (s *chatService) managedLocalModelTypes() map[string]bool {
	state := getOpenCodeOpenAIAuthState()
	if strings.TrimSpace(os.Getenv("OPENCODE_URL")) != "" || !loopbackModelEndpoint(s.serverURL) || !state.known || state.mode != "opencode-config" {
		return nil
	}
	// These saved models passed setup's remote_host/remote_model checks. Glowbom
	// supplies their loopback endpoint itself. A generic Ollama endpoint can
	// proxy a cloud model, so its name or loopback URL alone proves nothing.
	path, err := localAIStatePath()
	if err != nil {
		return nil
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	var local map[string]json.RawMessage
	decoder := json.NewDecoder(io.LimitReader(file, (1<<20)+1))
	if decoder.Decode(&local) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil
	}
	verified := map[string]bool{}
	for id, value := range local {
		if len(value) > 0 && value[0] == '{' {
			verified[localAIProvider+"/"+id] = true
		}
	}
	return verified
}

func (s *chatService) localModelAuthMetadata() map[string]modelConnectionAuth {
	state := getOpenCodeOpenAIAuthState()
	if strings.TrimSpace(os.Getenv("OPENCODE_URL")) != "" || !loopbackModelEndpoint(s.serverURL) || !state.known || state.mode != "opencode-config" {
		return nil
	}
	paths, err := userOpenCodeRuntimePaths()
	if err != nil {
		return nil
	}
	if info, err := os.Lstat(paths.AuthFile); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	file, err := os.Open(paths.AuthFile)
	if err != nil {
		return nil
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	var stored map[string]modelConnectionAuth
	decoder := json.NewDecoder(io.LimitReader(file, (1<<20)+1))
	if decoder.Decode(&stored) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil
	}
	return stored
}
