package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func isolateDemoAccess(t *testing.T) {
	t.Helper()
	previous := currentDemoAccess.Swap(nil)
	t.Cleanup(func() { currentDemoAccess.Store(previous) })
	t.Setenv(chatGPTSubscriptionMediaFlag, "")
	t.Setenv(grokSubscriptionMediaFlag, "")
}

func submitDemoCode(t *testing.T, code string) demoAccessResult {
	t.Helper()
	body, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	demoAccessHandler(w, httptest.NewRequest(http.MethodPost, "/demo/access", strings.NewReader(string(body))))
	if w.Code != http.StatusOK {
		t.Fatalf("code submission failed: %d %s", w.Code, w.Body.String())
	}
	var result demoAccessResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestDemoAccessDefaultsOffAndOnCodeEnablesBothProviders(t *testing.T) {
	isolateDemoAccess(t)
	if chatGPTSubscriptionMediaEnabled() || grokSubscriptionMediaEnabled() {
		t.Fatal("fresh backend enabled subscription media")
	}
	w := httptest.NewRecorder()
	demoAccessHandler(w, httptest.NewRequest(http.MethodGet, "/demo/access", nil))
	var initial demoAccessState
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &initial) != nil ||
		initial.Session != nil || initial.ExperimentalEnabled || strings.Contains(w.Body.String(), `"result"`) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected fresh status: %d %s", w.Code, w.Body.String())
	}
	for _, tc := range []struct{ code, audience, name string }{
		{"GLOWBOM-EXPERIMENTAL-ON", "demo", "Glowbom demo"},
		{"  glowbom-experimental-on  ", "demo", "Glowbom demo"},
	} {
		result := submitDemoCode(t, tc.code)
		if result.Result != "enabled" || !result.ExperimentalEnabled || result.Session == nil || result.Session.Version != 1 || result.Session.Mode != "preview" || result.Session.Audience != tc.audience || result.Session.DisplayName != tc.name || result.Session.StartedAt <= 0 {
			t.Fatalf("unexpected session for %s: %+v", tc.audience, result.Session)
		}
		if !chatGPTSubscriptionMediaEnabled() || !grokSubscriptionMediaEnabled() {
			t.Fatal("valid code did not enable both providers")
		}
	}
	// A backend restart begins with no in-memory code and no media access.
	currentDemoAccess.Store(nil)
	if chatGPTSubscriptionMediaEnabled() || grokSubscriptionMediaEnabled() {
		t.Fatal("media access survived removal of process state")
	}
}

func TestDemoAccessOffBlankAndUnknownCodesDisableEnvironmentOptIns(t *testing.T) {
	isolateDemoAccess(t)
	t.Setenv(chatGPTSubscriptionMediaFlag, "1")
	t.Setenv(grokSubscriptionMediaFlag, "1")
	if !chatGPTSubscriptionMediaEnabled() || !grokSubscriptionMediaEnabled() {
		t.Fatal("existing developer settings stopped working before code submission")
	}
	for _, code := range []string{"GLOWBOM-EXPERIMENTAL-OFF", "  glowbom-experimental-off  ", "", "   ", "wrong-code", "GLOWBOM-DEMO-ON", "GLOWBOM-DEMO-OFF", "GLOWBOM-EXPERIMENTAL-ON-extra", strings.Repeat("x", 200)} {
		submitDemoCode(t, "GLOWBOM-EXPERIMENTAL-ON")
		result := submitDemoCode(t, code)
		if result.Session != nil || result.ExperimentalEnabled {
			t.Fatal("invalid code kept a demo session")
		}
		if strings.HasPrefix(code, "GLOWBOM-DEMO-") && result.Result != "unrecognized" {
			t.Fatal("retired media command was recognized")
		}
		if chatGPTSubscriptionMediaEnabled() || grokSubscriptionMediaEnabled() {
			t.Fatal("invalid code did not turn off developer opt-ins")
		}
	}
}

func TestDemoAccessTeamPreviewRemainsSelectedAcrossMediaChanges(t *testing.T) {
	isolateDemoAccess(t)
	t.Setenv(chatGPTSubscriptionMediaFlag, "1")
	t.Setenv(grokSubscriptionMediaFlag, "1")
	for _, team := range []struct{ code, audience, name string }{
		{"  glowbom-apple  ", "apple", "Apple review demo"},
		{"GLOWBOM-YC", "yc", "YC demo"},
		{"GLOWBOM-SFP", "sfp", "Solo Founders Program demo"},
		{"GLOWBOM-SPEEDRUN", "speedrun", "a16z Speedrun demo"},
		{"GLOWBOM-EXPERIENTIAL", "experiential", "Experiential Labs demo"},
	} {
		submitDemoCode(t, "GLOWBOM-EXPERIMENTAL-ON")
		selected := submitDemoCode(t, team.code)
		if selected.Result != team.audience || selected.Session == nil || selected.Session.Audience != team.audience || selected.Session.DisplayName != team.name ||
			selected.Session.Version != 1 || selected.Session.Mode != "preview" || selected.Session.StartedAt <= 0 {
			t.Fatalf("incorrect team preview: %+v", selected.Session)
		}
		if selected.ExperimentalEnabled || chatGPTSubscriptionMediaEnabled() || grokSubscriptionMediaEnabled() {
			t.Fatal("selecting a team left subscription media enabled")
		}
		for _, disable := range []string{"GLOWBOM-EXPERIMENTAL-OFF", "", "unrecognized"} {
			on := submitDemoCode(t, "GLOWBOM-EXPERIMENTAL-ON")
			if on.Result != "enabled" || !on.ExperimentalEnabled || !chatGPTSubscriptionMediaEnabled() || !grokSubscriptionMediaEnabled() || on.Session == nil || *on.Session != *selected.Session {
				t.Fatal("enabling media did not retain the original team session")
			}
			off := submitDemoCode(t, disable)
			wantResult := "disabled"
			if disable == "unrecognized" {
				wantResult = "unrecognized"
			}
			if off.Result != wantResult || off.ExperimentalEnabled || chatGPTSubscriptionMediaEnabled() || grokSubscriptionMediaEnabled() || off.Session == nil || *off.Session != *selected.Session {
				t.Fatal("disabling media did not retain the original team session")
			}
		}
		w := httptest.NewRecorder()
		demoAccessHandler(w, httptest.NewRequest(http.MethodGet, "/demo/access", nil))
		var status demoAccessState
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &status) != nil || status.Session == nil || *status.Session != *selected.Session ||
			status.ExperimentalEnabled || strings.Contains(w.Body.String(), `"result"`) {
			t.Fatal("status did not return the current team and media choice independently of the last command")
		}
		clearTeamPreview()
		if currentDemoAccess.Load().Session != nil {
			t.Errorf("team preview %s remained active after review login", team.audience)
		}
	}
}

func TestDemoAccessControlsCataloguesAndBlocksNewGenerationWhenDisabled(t *testing.T) {
	isolateDemoAccess(t)
	isolateGrokMediaCredentials(t)
	mockProjectIconProvider(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("disabled generation contacted a provider")
		return nil, nil
	})
	for _, enabled := range []bool{true, false} {
		code := "GLOWBOM-EXPERIMENTAL-OFF"
		if enabled {
			code = "GLOWBOM-EXPERIMENTAL-ON"
		}
		submitDemoCode(t, code)
		images := map[string]bool{}
		for _, source := range studioImageModels() {
			images[source.ID] = true
		}
		if images["openai-subscription"] != enabled || images["xai-subscription"] != enabled || !images["openai-api"] || !images["xai-api"] {
			t.Fatal("image catalogue did not follow demo access")
		}
		videos := map[string]bool{}
		for _, source := range studioVideoCapabilities().Sources {
			videos[source.ID] = true
		}
		if videos["xai-subscription"] != enabled || !videos["xai-api"] {
			t.Fatal("video catalogue did not follow demo access")
		}
	}
	ctx := context.Background()
	for _, tc := range []struct {
		source string
		want   error
	}{
		{"openai-subscription", errChatGPTSubscriptionMediaDisabled},
		{"xai-subscription", errGrokSubscriptionMediaDisabled},
	} {
		if _, _, err := generateStudioSelectedImage(ctx, tc.source, "must-not-fallback", "An orb", "", "1:1"); !errors.Is(err, tc.want) {
			t.Fatalf("disabled %s image returned %v", tc.source, err)
		}
	}
	if _, err := normalizeStudioVideoOptions(studioVideoOptions{SourceID: "xai-subscription"}); !errors.Is(err, errGrokSubscriptionMediaDisabled) {
		t.Fatalf("disabled subscription video returned %v", err)
	}
}

func TestDemoAccessRejectsMalformedRequestsWithoutChangingState(t *testing.T) {
	isolateDemoAccess(t)
	submitDemoCode(t, "GLOWBOM-EXPERIMENTAL-ON")
	for _, body := range []string{`{`, `{}`, `null`, `{"code":null}`, `{"code":4}`, `{"code":"","extra":true}`, `{"code":""} {}`, `{"code":"` + strings.Repeat("x", 4096) + `"}`} {
		w := httptest.NewRecorder()
		demoAccessHandler(w, httptest.NewRequest(http.MethodPost, "/demo/access", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), `"result"`) || !chatGPTSubscriptionMediaEnabled() || !grokSubscriptionMediaEnabled() {
			t.Fatal("malformed request changed demo access")
		}
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodHead} {
		w := httptest.NewRecorder()
		demoAccessHandler(w, httptest.NewRequest(method, "/demo/access", strings.NewReader(`{"code":""}`)))
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, POST" || !chatGPTSubscriptionMediaEnabled() {
			t.Fatal("unsupported method changed demo access")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	demoAccessHandler(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/demo/access", strings.NewReader(`{"code":""}`)).WithContext(ctx))
	if !chatGPTSubscriptionMediaEnabled() {
		t.Fatal("already canceled request changed demo access")
	}
}

func TestDemoAccessRetainsBackendTokenAndOriginChecks(t *testing.T) {
	isolateDemoAccess(t)
	t.Setenv("GLOWBOM_SERVER_TOKEN", "fixture-runtime-token")
	t.Setenv("GLOWBOM_ALLOWED_ORIGINS", "http://127.0.0.1:4572")
	handler := withGlowbomSecurity(http.HandlerFunc(demoAccessHandler))
	for _, tc := range []struct {
		token, origin string
		status        int
	}{
		{"", "http://127.0.0.1:4572", http.StatusUnauthorized},
		{"wrong-token", "http://127.0.0.1:4572", http.StatusUnauthorized},
		{"fixture-runtime-token", "https://untrusted.example", http.StatusForbidden},
		{"fixture-runtime-token", "http://127.0.0.1:4572", http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodPost, "/demo/access", strings.NewReader(`{"code":"GLOWBOM-EXPERIMENTAL-ON"}`))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || chatGPTSubscriptionMediaEnabled() != (tc.status == http.StatusOK) {
			t.Fatalf("unexpected protected access status: %d", w.Code)
		}
	}
}
