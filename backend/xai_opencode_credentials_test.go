package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type xaiOpenCodeTestStore struct {
	payload atomic.Value
	reads   atomic.Int32
	service *chatService
}

func xaiOpenCodeTestPayload(access string, expires int64) string {
	payload, _ := json.Marshal(map[string]any{"data": []map[string]any{
		{"id": "cred_inactive", "integrationID": "xai", "active": false, "value": map[string]any{"type": "oauth", "access": "fixture-old-access", "refresh": "fixture-old-refresh", "expires": 1}},
		{"id": "cred_active", "integrationID": "xai", "active": true, "value": map[string]any{"type": "oauth", "access": access, "refresh": "fixture-current-refresh", "expires": expires}},
	}})
	return string(payload)
}

func newXAIOpenCodeTestStore(t *testing.T, payload string) *xaiOpenCodeTestStore {
	t.Helper()
	t.Setenv(grokSubscriptionMediaFlag, "1")
	t.Setenv("OPENCODE_SERVER_USERNAME", "opencode")
	t.Setenv("OPENCODE_SERVER_PASSWORD", "fixture-local-password")
	previousDemo := currentDemoAccess.Load()
	currentDemoAccess.Store(nil)
	t.Cleanup(func() { currentDemoAccess.Store(previousDemo) })
	store := &xaiOpenCodeTestStore{}
	store.payload.Store(payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		store.reads.Add(1)
		username, password, ok := r.BasicAuth()
		if r.Method != http.MethodGet || r.URL.Path != "/api/credential" || !ok || username != "opencode" || password != "fixture-local-password" {
			t.Error("credential read used an incorrect route, method, or local authentication")
			http.Error(w, "invalid fixture request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, store.payload.Load().(string))
	}))
	t.Cleanup(server.Close)
	setOpenCodeProtocol(server.URL, "v2")
	t.Cleanup(func() { openCodeProtocols.Delete(server.URL) })
	store.service = &chatService{serverURL: server.URL, client: openCodeHTTPClient(server.Client())}
	previous := xAIOpenCodeSubscriptionReader
	xAIOpenCodeSubscriptionReader = store.service.readXAIOpenCodeSubscription
	t.Cleanup(func() { xAIOpenCodeSubscriptionReader = previous })
	return store
}

func TestXAIOpenCodeCurrentCredentialReplacesLegacyForImagesAndMetadata(t *testing.T) {
	isolateGrokMediaCredentials(t, grokMediaTestSubscription)
	newXAIOpenCodeTestStore(t, xaiOpenCodeTestPayload("fixture-current-access", 4102444800000))
	for name, read := range map[string]func(context.Context) (xAICredential, bool, error){
		"legacy Studio":             findXAICredentialContext,
		"icons and selected images": projectIconSubscriptionContext,
		"video":                     findStudioVideoSubscriptionContext,
	} {
		credential, found, err := read(context.Background())
		if err != nil || !found || credential.Bearer != "fixture-current-access" || credential.OpenCodeID != "cred_active" || credential.Kind != "subscription" {
			t.Fatalf("%s did not select the current OpenCode subscription: found=%t err=%v", name, found, err)
		}
		if credential.AuthFile != "" || credential.Refresh != "" {
			t.Fatal("V2 credential retained legacy persistence or refresh material")
		}
	}
	calls := 0
	generated := projectIconTestImage(t, "png")
	mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodPost || r.URL.String() != xAIImageGenerationURL || r.Header.Get("Authorization") != "Bearer fixture-current-access" {
			t.Fatal("image generation did not use the current selected subscription")
		}
		return iconProviderResponse(generated), nil
	})
	image, _, err := generateStudioSelectedImageWithOptions(context.Background(), studioImageOptions{SourceID: "xai-subscription", AspectRatio: "1:1"}, "must-not-use-api-key", "An orb", "")
	if err != nil || image == "" || calls != 1 {
		t.Fatalf("image request failed: calls=%d err=%v", calls, err)
	}
	status := httptest.NewRecorder()
	studioImagesStatusHandler(status, httptest.NewRequest(http.MethodGet, "/studio/images/status", nil))
	if !strings.Contains(status.Body.String(), `"connected":true`) || !strings.Contains(status.Body.String(), `"credential":"subscription"`) || strings.Contains(status.Body.String(), "fixture-") || strings.Contains(status.Body.String(), "cred_active") {
		t.Fatal("status did not report the subscription safely")
	}
}

func TestXAIOpenCodeAuthoritativeStoreDoesNotReviveLegacySubscription(t *testing.T) {
	for name, payload := range map[string]string{
		"no credentials": `{"data":[]}`,
		"inactive OAuth": `{"data":[{"id":"cred_old","integrationID":"xai","active":false,"value":{"type":"oauth","access":"fixture-old-access","expires":4102444800000}}]}`,
		"active API key": `{"data":[{"id":"cred_key","integrationID":"xai","active":true,"value":{"type":"key","key":"fixture-api-key"}}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			isolateGrokMediaCredentials(t, grokMediaTestSubscription)
			newXAIOpenCodeTestStore(t, payload)
			t.Setenv("XAI_API_KEY", "fixture-environment-key")
			for _, read := range []func(context.Context) (xAICredential, bool, error){findXAICredentialContext, projectIconSubscriptionContext, findStudioVideoSubscriptionContext} {
				credential, found, err := read(context.Background())
				if err != nil || found || credential.Bearer != "" {
					t.Fatal("V2 selection revived legacy OAuth or switched to API billing")
				}
			}
			mockProjectIconProvider(t, func(*http.Request) (*http.Response, error) {
				t.Fatal("missing active subscription contacted a provider")
				return nil, nil
			})
			if _, _, err := generateStudioSelectedImage(context.Background(), "xai-subscription", "must-not-use-api-key", "An orb", "", "1:1"); err == nil {
				t.Fatal("generation accepted an absent subscription")
			}
		})
	}
}

func TestXAIOpenCodeRereadsRotatedCredential(t *testing.T) {
	isolateGrokMediaCredentials(t, grokMediaTestSubscription)
	store := newXAIOpenCodeTestStore(t, xaiOpenCodeTestPayload("fixture-first-access", 4102444800000))
	first, err := resolveProjectIconSubscription(context.Background(), false)
	if err != nil || first.Bearer != "fixture-first-access" {
		t.Fatalf("first credential unavailable: %v", err)
	}
	store.payload.Store(xaiOpenCodeTestPayload("fixture-rotated-access", 4102444800000))
	second, err := resolveProjectIconSubscription(context.Background(), false)
	if err != nil || second.Bearer != "fixture-rotated-access" || store.reads.Load() != 2 {
		t.Fatalf("rotated credential was not reread: reads=%d err=%v", store.reads.Load(), err)
	}
}

func TestXAIOpenCodePreparesRuntimeForFirstStudioRequest(t *testing.T) {
	isolateGrokMediaCredentials(t, grokMediaTestSubscription)
	store := newXAIOpenCodeTestStore(t, xaiOpenCodeTestPayload("fixture-current-access", 4102444800000))
	openCodeProtocols.Delete(store.service.serverURL)
	prepares := 0
	store.service.prepare = func() error {
		prepares++
		setOpenCodeProtocol(store.service.serverURL, "v2")
		return nil
	}
	for range 2 {
		credential, err := resolveProjectIconSubscription(context.Background(), false)
		if err != nil || credential.Bearer != "fixture-current-access" {
			t.Fatalf("first Studio request could not read its prepared runtime: %v", err)
		}
	}
	if prepares != 1 || store.reads.Load() != 2 {
		t.Fatalf("runtime preparation repeated or skipped reads: prepares=%d reads=%d", prepares, store.reads.Load())
	}
}

func TestXAIOpenCodeExpiryAndForcedRefreshNeverWriteOrRefresh(t *testing.T) {
	for _, tc := range []struct {
		name    string
		expires int64
		force   bool
	}{
		{"expired", 1, false},
		{"unknown expiry", 0, false},
		{"expiring soon", time.Now().Add(time.Minute).UnixMilli(), false},
		{"forced refresh", 4102444800000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateGrokMediaCredentials(t, grokMediaTestSubscription)
			newXAIOpenCodeTestStore(t, xaiOpenCodeTestPayload("fixture-current-access", tc.expires))
			path := projectIconAuthFileCandidates()[0]
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			mockProjectIconProvider(t, func(*http.Request) (*http.Response, error) {
				t.Fatal("V2 credential attempted a provider refresh")
				return nil, nil
			})
			checks := []func() error{
				func() error { _, err := resolveXAICredentialContext(context.Background(), tc.force); return err },
				func() error { _, err := resolveProjectIconSubscription(context.Background(), tc.force); return err },
				func() error { _, err := resolveStudioVideoSubscription(context.Background(), tc.force); return err },
			}
			for _, check := range checks {
				if err := check(); !errors.Is(err, errXAIOpenCodeReconnect) {
					t.Fatalf("V2 credential did not require reconnect: %v", err)
				}
			}
			credential := xAICredential{OpenCodeID: "cred_active", Kind: "subscription", Bearer: "fixture-current-access", Refresh: "must-not-refresh", AuthFile: path}
			if _, err := refreshXAICredential(credential, xAIOAuthTokenURL, http.DefaultClient); !errors.Is(err, errXAIOpenCodeReconnect) {
				t.Fatalf("direct refresh accepted a V2 credential: %v", err)
			}
			if err := persistXAICredential(credential); !errors.Is(err, errXAIOpenCodeReconnect) {
				t.Fatalf("legacy persistence accepted a V2 credential: %v", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(before) {
				t.Fatal("V2 resolution changed legacy credential storage")
			}
		})
	}
}

func TestXAIOpenCodeDisabledAndCanceledDoNotReadCredentials(t *testing.T) {
	isolateGrokMediaCredentials(t, grokMediaTestSubscription)
	store := newXAIOpenCodeTestStore(t, xaiOpenCodeTestPayload("fixture-current-access", 4102444800000))
	t.Setenv(grokSubscriptionMediaFlag, "0")
	if _, handled, err := currentXAIOpenCodeSubscription(context.Background()); err != nil || handled {
		t.Fatalf("disabled subscription read was handled: handled=%t err=%v", handled, err)
	}
	t.Setenv(grokSubscriptionMediaFlag, "1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, handled, err := currentXAIOpenCodeSubscription(ctx); !handled || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled credential read did not retain cancellation: handled=%t err=%v", handled, err)
	}
	if store.reads.Load() != 0 {
		t.Fatal("disabled or canceled subscription read reached OpenCode")
	}
}

func TestXAIOpenCodeV1RetainsLegacyCredentialReader(t *testing.T) {
	isolateGrokMediaCredentials(t, grokMediaTestSubscription)
	store := newXAIOpenCodeTestStore(t, `{"data":[]}`)
	setOpenCodeProtocol(store.service.serverURL, "v1")
	credential, err := resolveProjectIconSubscription(context.Background(), false)
	if err != nil || credential.Bearer != "fixture-grok-access" || credential.OpenCodeID != "" || store.reads.Load() != 0 {
		t.Fatalf("V1 legacy connection stopped working: reads=%d err=%v", store.reads.Load(), err)
	}
}

func TestXAIOpenCodeRecognizesV1WithHTMLFallback(t *testing.T) {
	for _, tc := range []struct {
		name       string
		infoStatus int
		infoBody   string
		healthBody string
		wantV1     bool
	}{
		{"HTML fallback", http.StatusOK, "<!DOCTYPE html><html>OpenCode</html>", `{"healthy":true,"version":"1.9.0"}`, true},
		{"missing API", http.StatusNotFound, "Not found", `{"healthy":true,"version":"v1.9.0"}`, true},
		{"unknown server", http.StatusOK, "<!DOCTYPE html><html>Other app</html>", `{"healthy":true,"version":"3.0.0"}`, false},
		{"authentication failure", http.StatusUnauthorized, "Unauthorized", `{"healthy":true,"version":"1.9.0"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			healthReads := atomic.Int32{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/info":
					w.WriteHeader(tc.infoStatus)
					fmt.Fprint(w, tc.infoBody)
				case "/global/health":
					healthReads.Add(1)
					fmt.Fprint(w, tc.healthBody)
				default:
					t.Error("version probe read credentials before identifying the runtime")
					http.Error(w, "Unexpected fixture route", http.StatusBadRequest)
				}
			}))
			defer server.Close()
			service := &chatService{serverURL: server.URL, client: server.Client()}
			_, handled, err := service.readXAIOpenCodeSubscription(context.Background())
			if tc.wantV1 {
				if handled || err != nil || healthReads.Load() != 1 {
					t.Fatalf("V1 health fallback failed: handled=%t healthReads=%d err=%v", handled, healthReads.Load(), err)
				}
			} else if !handled || !errors.Is(err, errXAIOpenCodeConnection) {
				t.Fatalf("unknown runtime was accepted as V1: handled=%t err=%v", handled, err)
			}
			if tc.infoStatus == http.StatusUnauthorized && healthReads.Load() != 0 {
				t.Fatal("authentication failure fell back to the legacy probe")
			}
		})
	}
}

func TestXAIOpenCodeCredentialErrorsStayPrivateAndRejectRedirects(t *testing.T) {
	targetCalls := atomic.Int32{}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetCalls.Add(1) }))
	defer target.Close()
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"provider error", http.StatusInternalServerError, `{"error":"fixture-private-secret"}`},
		{"invalid JSON", http.StatusOK, `{"data":"fixture-private-secret"}`},
		{"missing list", http.StatusOK, `{}`},
		{"oversized", http.StatusOK, strings.Repeat("x", (1<<20)+1)},
		{"redirect", http.StatusFound, ""},
		{"duplicate active", http.StatusOK, `{"data":[{"id":"cred_one","integrationID":"xai","active":true,"value":{"type":"oauth","access":"fixture-private-secret","expires":4102444800000}},{"id":"cred_two","integrationID":"xai","active":true,"value":{"type":"oauth","access":"fixture-second-secret","expires":4102444800000}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == http.StatusFound {
					w.Header().Set("Location", target.URL+"/credential?secret=fixture-private-secret")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			setOpenCodeProtocol(server.URL, "v2")
			defer openCodeProtocols.Delete(server.URL)
			service := &chatService{serverURL: server.URL, client: server.Client()}
			credential, handled, err := service.readXAIOpenCodeSubscription(context.Background())
			if !handled || !errors.Is(err, errXAIOpenCodeConnection) || credential.Bearer != "" || strings.Contains(err.Error(), "fixture-") || strings.Contains(err.Error(), server.URL) {
				t.Fatalf("credential failure was unsafe: handled=%t err=%v", handled, err)
			}
		})
	}
	if targetCalls.Load() != 0 {
		t.Fatal("credential reader followed a redirect")
	}
}
