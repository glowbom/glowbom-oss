package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

var errXAIOpenCodeConnection = errors.New("Could not read the current Grok connection. Check OpenCode in Settings, then try again.")
var errXAIOpenCodeReconnect = errors.New("Reconnect Grok in OpenCode to refresh its subscription sign-in, then try again.")

// Main binds this to the same local runtime used by Chat. Tests and older
// standalone callers retain the file-based credential reader.
var xAIOpenCodeSubscriptionReader func(context.Context) (xAICredential, bool, error)

func currentXAIOpenCodeSubscription(ctx context.Context) (xAICredential, bool, error) {
	if err := ctx.Err(); err != nil {
		return xAICredential{}, true, err
	}
	if !grokSubscriptionMediaEnabled() || xAIOpenCodeSubscriptionReader == nil {
		return xAICredential{}, false, nil
	}
	return xAIOpenCodeSubscriptionReader(ctx)
}

func (s *chatService) readXAIOpenCodeSubscription(ctx context.Context) (xAICredential, bool, error) {
	if err := ctx.Err(); err != nil {
		return xAICredential{}, true, err
	}
	if !loopbackModelEndpoint(s.serverURL) {
		return xAICredential{}, true, errXAIOpenCodeConnection
	}
	// Studio may be the first flow opened after launch. Reuse Chat's local
	// runtime setup before asking an uninitialized server for credentials.
	if openCodeProtocol(s.serverURL) == "" && s.prepare != nil {
		if s.prepare() != nil {
			return xAICredential{}, true, xAIOpenCodeReadError(ctx)
		}
		if err := ctx.Err(); err != nil {
			return xAICredential{}, true, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	protocol := openCodeProtocol(s.serverURL)
	if protocol == "" {
		var info struct {
			Version string `json:"version"`
		}
		status, err := s.xAICredentialJSON(ctx, "/api/info", &info)
		if err == nil && status == http.StatusOK && strings.HasPrefix(strings.TrimPrefix(info.Version, "v"), "2.") {
			protocol = "v2"
		} else if status == http.StatusNotFound || (status == http.StatusOK && err != nil) {
			var health struct {
				Healthy bool   `json:"healthy"`
				Version string `json:"version"`
			}
			status, err = s.xAICredentialJSON(ctx, "/global/health", &health)
			if err == nil && status == http.StatusOK && health.Healthy && strings.HasPrefix(strings.TrimPrefix(health.Version, "v"), "1.") {
				protocol = "v1"
			}
		}
		if protocol == "" {
			return xAICredential{}, true, xAIOpenCodeReadError(ctx)
		}
	}
	if protocol == "v1" {
		return xAICredential{}, false, nil
	}
	if protocol != "v2" {
		return xAICredential{}, true, errXAIOpenCodeConnection
	}
	var result struct {
		Data []struct {
			ID            string          `json:"id"`
			IntegrationID string          `json:"integrationID"`
			Active        bool            `json:"active"`
			Value         json.RawMessage `json:"value"`
		} `json:"data"`
	}
	status, err := s.xAICredentialJSON(ctx, "/api/credential", &result)
	if err != nil || status != http.StatusOK || result.Data == nil {
		return xAICredential{}, true, xAIOpenCodeReadError(ctx)
	}
	var credential xAICredential
	selected := false
	for _, item := range result.Data {
		if item.IntegrationID != "xai" || !item.Active {
			continue
		}
		if selected {
			return xAICredential{}, true, errXAIOpenCodeConnection
		}
		selected = true
		var value xAIStoredCredential
		if json.Unmarshal(item.Value, &value) != nil {
			return xAICredential{}, true, errXAIOpenCodeConnection
		}
		if value.Type != "oauth" {
			continue
		}
		access := strings.TrimSpace(value.Access)
		if item.ID == "" || access == "" || len(access) > 16384 || strings.ContainsAny(access, "\r\n\x00") {
			return xAICredential{}, true, errXAIOpenCodeReconnect
		}
		credential = xAICredential{Bearer: access, Kind: "subscription", Expires: int64(parseRawJSONNumber(value.Expires)), OpenCodeID: item.ID}
	}
	// An authoritative V2 store with no active OAuth must never revive a legacy
	// login or silently switch a subscription request to API billing.
	return credential, true, nil
}

// Credential responses contain secrets. Bound reads, reject redirects, and
// never include response bodies, URLs, or decoder errors in diagnostics.
func (s *chatService) xAICredentialJSON(ctx context.Context, path string, result any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.serverURL, "/")+path, nil)
	if err != nil {
		return 0, errXAIOpenCodeConnection
	}
	applyOpenCodeServerAuthorization(req)
	client := *s.client
	if transport, ok := client.Transport.(*openCodeTransport); ok {
		client.Transport = transport.base
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return 0, errXAIOpenCodeConnection
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, result) != nil {
		return resp.StatusCode, xAIOpenCodeReadError(ctx)
	}
	return resp.StatusCode, nil
}

func xAIOpenCodeReadError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errXAIOpenCodeConnection
}

func validateXAIOpenCodeCredential(credential xAICredential, forceRefresh bool) error {
	if credential.OpenCodeID == "" {
		return nil
	}
	// OpenCode owns refresh and persistence for V2. Refreshing the copied value
	// here could race its credential lock and invalidate its current sign-in.
	if forceRefresh || credential.Expires <= time.Now().Add(2*time.Minute).UnixMilli() {
		return errXAIOpenCodeReconnect
	}
	return nil
}
