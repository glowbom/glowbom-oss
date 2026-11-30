package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestStudioVideoOptionsValidateBeforeProvider(t *testing.T) {
	t.Setenv(grokSubscriptionMediaFlag, "1")
	bad := []studioVideoOptions{
		{SourceID: "xai-api", ModelID: "grok-imagine-video-1.5", DurationSeconds: 16},
		{SourceID: "xai-api", ModelID: "grok-imagine-video", Resolution: "1080p"},
		{SourceID: "veo-api", DurationSeconds: 5},
		{SourceID: "veo-api", DurationSeconds: 4, Resolution: "1080p"},
		{SourceID: "veo-api", AspectRatio: "1:1"},
		{SourceID: "xai-subscription", ModelID: "unsupported-grok-video-model"},
		{SourceID: "xai-api", ModelID: "unpriced-custom-model"},
	}
	mockProjectIconProvider(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid video settings contacted provider")
		return nil, nil
	})
	for _, options := range bad {
		if _, err := generateStudioSelectedVideo(context.Background(), options, "fixture-key", "A tiny clip", nil); err == nil {
			t.Fatalf("accepted invalid options: %#v", options)
		}
	}
	for _, source := range []string{"xai-api", "veo-api", "xai-subscription"} {
		options, err := normalizeStudioVideoOptions(studioVideoOptions{SourceID: source})
		if err != nil || options.DurationSeconds == 0 || options.ModelID == "" || options.Resolution == "" {
			t.Fatalf("missing explicit defaults: %#v %v", options, err)
		}
	}
}

func TestStudioVideoGrokLatestAndOlderPayloadNoFallback(t *testing.T) {
	for _, model := range []string{"grok-imagine-video-1.5", "grok-imagine-video"} {
		t.Run(model, func(t *testing.T) {
			calls := 0
			mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
				calls++
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Fatal("invalid body")
				}
				if body["model"] != model || body["duration"] != float64(5) || body["resolution"] != "480p" || body["aspect_ratio"] != "16:9" || body["image"] != nil {
					t.Fatalf("incorrect explicit text-only video: %#v", body)
				}
				return studioRecoveryResponse(422, "application/json", `{"error":"fixture-key private provider body"}`), nil
			})
			_, err := generateStudioSelectedVideo(context.Background(), studioVideoOptions{SourceID: "xai-api", ModelID: model}, "fixture-key", "A tiny clip", nil)
			if err == nil || calls != 1 || strings.Contains(err.Error(), "fixture-key") {
				t.Fatalf("start retried or leaked provider secret: %d %v", calls, err)
			}
		})
	}
}

func TestStudioVideoVeoEveryModelSendsLengthAndResolution(t *testing.T) {
	for _, model := range []string{"veo-3.1-lite-generate-preview", "veo-3.1-fast-generate-preview", "veo-3.1-generate-preview"} {
		t.Run(model, func(t *testing.T) {
			calls := 0
			mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/v1beta/models/"+model+":predictLongRunning" || r.Header.Get("x-goog-api-key") != "fixture-google-key" {
					t.Fatalf("unexpected Google endpoint: %s", r.URL.Path)
				}
				var body struct {
					Parameters struct {
						DurationSeconds int    `json:"durationSeconds"`
						Resolution      string `json:"resolution"`
						AspectRatio     string `json:"aspectRatio"`
					} `json:"parameters"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Parameters.DurationSeconds != 8 || body.Parameters.Resolution != "1080p" || body.Parameters.AspectRatio != "9:16" {
					t.Fatalf("Google length/resolution omitted: %#v", body)
				}
				return studioRecoveryResponse(200, "application/json", `{"name":"models/`+model+`/operations/fixture-operation"}`), nil
			})
			response, err := generateStudioSelectedVideo(context.Background(), studioVideoOptions{SourceID: "veo-api", ModelID: model, DurationSeconds: 8, Resolution: "1080p", AspectRatio: "9:16"}, "fixture-google-key", "A tiny clip", nil)
			if err != nil || response.OperationID == "" || calls != 1 {
				t.Fatalf("Google generation: %#v %v calls%d", response, err, calls)
			}
		})
	}
}

func TestStudioVideoSubscriptionExplicitOptIn(t *testing.T) {
	t.Setenv(grokSubscriptionMediaFlag, "1")
	isolateGrokMediaCredentials(t, grokMediaTestSubscription)
	found := false
	for _, source := range studioVideoCapabilities().Sources {
		if source.ID == "xai-subscription" {
			found = source.Connected && !source.Experimental
		}
	}
	if !found {
		t.Fatal("enabled subscription video hidden")
	}
	calls := 0
	mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Header.Get("Authorization") != "Bearer fixture-grok-access" {
			t.Fatal("subscription did not use selected credential")
		}
		return studioRecoveryResponse(200, "application/json", `{"request_id":"fixture-sub-video"}`), nil
	})
	if _, err := generateStudioSelectedVideo(context.Background(), studioVideoOptions{SourceID: "xai-subscription"}, "", "An orb moves", nil); err != nil || calls != 1 {
		t.Fatalf("enabled subscription video: %v calls%d", err, calls)
	}
}

func TestStudioVideoMetadataAndSessionKeyStayOutOfRecovery(t *testing.T) {
	isolateStudioRecovery(t)
	id := "fixture-video-exact-settings"
	posts := 0
	mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodPost:
			posts++
			return studioRecoveryResponse(200, "application/json", `{"request_id":"`+studioRecoveryOperation+`"}`), nil
		case strings.Contains(r.URL.Path, "/v1/videos/"):
			return studioRecoveryResponse(200, "application/json", `{"status":"done","video":{"url":"`+studioRecoveryURL+`","duration":5}}`), nil
		case r.URL.String() == studioRecoveryURL:
			return nil, errors.New("download temporarily unavailable")
		}
		return nil, errors.New("unexpected request")
	})
	body := studioRecoveryJSON(t, map[string]any{"generationId": id, "prompt": "A tiny clip", "sourceId": "xai-api", "modelId": "grok-imagine-video-1.5", "durationSeconds": 5, "resolution": "1080p", "apiKey": "private-session-override"})
	w := httptest.NewRecorder()
	studioVideoGenerateHandler(w, studioProgressRequest(http.MethodPost, "/studio/videos/generate", body))
	state := studioGenerations.read(id)
	if posts != 1 || state.SourceID != "xai-api" || state.ModelID != "grok-imagine-video-1.5" || state.Resolution != "1080p" || state.DurationSeconds != 5 || state.ActualDurationSeconds != 5 || !state.CanResume {
		t.Fatalf("lost frozen video selection: %#v", state)
	}
	path, _, err := studioGenerationRecordsDirectory(false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path + "/" + id + ".json")
	if err != nil || strings.Contains(string(data), "private-session-override") || strings.Contains(w.Body.String(), "private-session-override") {
		t.Fatal("session API key entered checkpoint or response")
	}
}

type fixtureStudioVideoKeys map[string]string

func (k fixtureStudioVideoKeys) Get(source string) (string, error) { return k[source], nil }
func (k fixtureStudioVideoKeys) Set(source, key string) error      { k[source] = key; return nil }
func (k fixtureStudioVideoKeys) Delete(source string) error        { delete(k, source); return nil }
func TestStudioVideoKeyRoutesRequireAuthenticationAndDoNotReturnKey(t *testing.T) {
	previous := studioVideoKeys
	studioVideoKeys = fixtureStudioVideoKeys{"veo-api": "private-fixture-video-key"}
	t.Cleanup(func() { studioVideoKeys = previous })
	isolateStudioProgress(t)
	w := httptest.NewRecorder()
	studioVideoKeyHandler(w, httptest.NewRequest(http.MethodGet, "/studio/videos/key?sourceId=veo-api", nil))
	if w.Code != 401 {
		t.Fatal("saved key route accepted unauthenticated request")
	}
	w = httptest.NewRecorder()
	studioVideoKeyHandler(w, studioProgressRequest(http.MethodGet, "/studio/videos/key?sourceId=veo-api", ""))
	if w.Code != 200 || strings.Contains(w.Body.String(), "private-fixture-video-key") {
		t.Fatalf("key status exposed key or failed: %d %s", w.Code, w.Body)
	}
	var status map[string]bool
	if json.Unmarshal(w.Body.Bytes(), &status) != nil || !status["saved"] || !status["configured"] {
		t.Fatal("securely stored video key was not identified")
	}
	delete(studioVideoKeys.(fixtureStudioVideoKeys), "veo-api")
	t.Setenv("GEMINI_API_KEY", "fixture-env-only-video-key")
	w = httptest.NewRecorder()
	studioVideoKeyHandler(w, studioProgressRequest(http.MethodGet, "/studio/videos/key?sourceId=veo-api", ""))
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || status["saved"] || !status["configured"] || strings.Contains(w.Body.String(), "fixture-env-only-video-key") {
		t.Fatal("environment key was misreported as securely saved")
	}
}

func TestStudioVideoSubscriptionLatestPreservesSelectedModelWithoutFallback(t *testing.T) {
	t.Setenv(grokSubscriptionMediaFlag, "1")
	isolateGrokMediaCredentials(t, grokMediaTestSubscription)
	found := false
	for _, source := range studioVideoCapabilities().Sources {
		if source.ID != "xai-subscription" {
			continue
		}
		if len(source.Models) != 2 || source.Models[0].ID != "grok-imagine-video" || source.Experimental || !source.Connected {
			t.Fatal("subscription defaults or availability changed")
		}
		for _, model := range source.Models {
			if len(model.PricesPerSecondUSD) != 0 || model.InputImageUSD != 0 || model.ImageInputPriceUSD != 0 {
				t.Fatal("subscription inherited API prices")
			}
			if model.ID == "grok-imagine-video-1.5" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("latest subscription model missing")
	}
	calls := 0
	mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || r.URL.Path != "/v1/videos/generations" || r.Header.Get("Authorization") != "Bearer fixture-grok-access" || body["model"] != "grok-imagine-video-1.5" || body["resolution"] != "1080p" || body["duration"] != float64(3) || body["aspect_ratio"] != "9:16" {
			t.Fatalf("selected subscription settings changed: %#v", body)
		}
		return studioRecoveryResponse(422, "application/json", `{"error":"private account detail"}`), nil
	})
	_, err := generateStudioSelectedVideo(context.Background(), studioVideoOptions{SourceID: "xai-subscription", ModelID: "grok-imagine-video-1.5", DurationSeconds: 3, Resolution: "1080p", AspectRatio: "9:16"}, "", "A tiny video", nil)
	if err == nil || calls != 1 || strings.Contains(err.Error(), "private account detail") {
		t.Fatalf("subscription failed unsafely or fell back: calls=%d err=%v", calls, err)
	}
}

func TestStudioVideoSubscriptionDisabledBeforeCredentialsOrProvider(t *testing.T) {
	t.Setenv(grokSubscriptionMediaFlag, "")
	previous := xAIMediaAuthFileCandidates
	xAIMediaAuthFileCandidates = func() []string {
		t.Fatal("disabled subscription inspected credentials")
		return nil
	}
	t.Cleanup(func() { xAIMediaAuthFileCandidates = previous })
	mockProjectIconProvider(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("disabled subscription contacted a provider")
		return nil, nil
	})
	ctx := context.Background()
	options := studioVideoOptions{SourceID: "xai-subscription"}
	for _, test := range []struct {
		name string
		call func() error
	}{
		{"normalization", func() error { _, err := normalizeStudioVideoOptions(options); return err }},
		{"key resolution", func() error {
			_, err := resolveStudioVideoKey(ctx, options.SourceID, "must-not-fallback", true)
			return err
		}},
		{"subscription resolution", func() error { _, err := resolveStudioVideoSubscription(ctx); return err }},
		{"subscription refresh", func() error { _, err := resolveStudioVideoSubscription(ctx, true); return err }},
		{"generation", func() error {
			_, err := generateStudioSelectedVideo(ctx, options, "must-not-fallback", "A tiny clip", nil)
			return err
		}},
		{"polling", func() error {
			_, err := pollStudioSelectedVideo(ctx, options, "must-not-fallback", "fixture-operation")
			return err
		}},
		{"download", func() error {
			_, err := downloadStudioSelectedVideo(ctx, options, "must-not-fallback", studioRecoveryURL)
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := test.call(); !errors.Is(err, errGrokSubscriptionMediaDisabled) {
				t.Fatalf("disabled subscription returned %v", err)
			}
		})
	}
}

func TestStudioVideoSubscriptionCatalogFollowsReleaseGate(t *testing.T) {
	for _, flag := range []string{"", "0", "1"} {
		t.Run("flag="+flag, func(t *testing.T) {
			t.Setenv(grokSubscriptionMediaFlag, flag)
			isolateGrokMediaCredentials(t, grokMediaTestSubscription)
			found := map[string]bool{}
			for _, source := range studioVideoCapabilities().Sources {
				found[source.ID] = true
				if source.ID == "xai-subscription" && !source.Connected {
					t.Fatal("enabled subscription lost its connected account")
				}
			}
			if found["xai-subscription"] != (flag == "1") || !found["xai-api"] || !found["veo-api"] || !found[higgsfieldSourceID] {
				t.Fatalf("incorrect video source availability: %#v", found)
			}
		})
	}
}

func TestStudioVideoDisabledSubscriptionDoesNotFallBackToAPI(t *testing.T) {
	for _, source := range []string{"xai-subscription", "", " xai-subscription "} {
		t.Run("source="+source, func(t *testing.T) {
			t.Setenv(grokSubscriptionMediaFlag, "")
			isolateStudioProgress(t)
			isolateGrokMediaCredentials(t, grokMediaTestSubscription)
			t.Setenv("XAI_API_KEY", "must-not-spend-api-credits")
			mockProjectIconProvider(t, func(*http.Request) (*http.Response, error) {
				t.Fatal("disabled subscription fell back to a provider")
				return nil, nil
			})
			w := httptest.NewRecorder()
			body := studioRecoveryJSON(t, map[string]any{"generationId": "fixture-disabled-video", "prompt": "A tiny clip", "sourceId": source})
			studioVideoGenerateHandler(w, studioProgressRequest(http.MethodPost, "/studio/videos/generate", body))
			if w.Code != http.StatusPreconditionFailed || !strings.Contains(w.Body.String(), "subscription images and videos are disabled") || w.Header().Get(studioGenerationNotSubmittedHeader) != "true" {
				t.Fatalf("disabled generation was not rejected before submission: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestStudioVideoDisabledSubscriptionKeepsExplicitAndLegacyAPIClients(t *testing.T) {
	for _, source := range []string{"xai-api", "xai", ""} {
		t.Run("source="+source, func(t *testing.T) {
			t.Setenv(grokSubscriptionMediaFlag, "")
			isolateStudioProgress(t)
			isolateGrokMediaCredentials(t, grokMediaTestSubscription)
			calls := 0
			mockProjectIconProvider(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodPost || r.URL.Path != "/v1/videos/generations" || r.Header.Get("Authorization") != "Bearer fixture-explicit-api-key" {
					t.Fatal("API video used an unexpected credential or endpoint")
				}
				return studioRecoveryResponse(422, "application/json", `{"error":"fixture generation stopped"}`), nil
			})
			w := httptest.NewRecorder()
			body := studioRecoveryJSON(t, map[string]any{"generationId": "fixture-api-video", "prompt": "A tiny clip", "sourceId": source, "apiKey": "fixture-explicit-api-key"})
			studioVideoGenerateHandler(w, studioProgressRequest(http.MethodPost, "/studio/videos/generate", body))
			if calls != 1 || w.Code != http.StatusBadGateway {
				t.Fatalf("API video client was blocked or retried: calls=%d status=%d body=%s", calls, w.Code, w.Body.String())
			}
		})
	}
}

func TestStudioVideoDisabledSubscriptionKeepsSavedRequestStatus(t *testing.T) {
	isolateStudioRecovery(t)
	t.Setenv(grokSubscriptionMediaFlag, "1")
	id := "fixture-saved-subscription-video"
	w := httptest.NewRecorder()
	progress, ok := beginStudioProgress(w, studioProgressRequest(http.MethodPost, "/studio/videos/generate", ""), id, "video")
	if !ok {
		t.Fatal("could not create saved video request")
	}
	if err := progress.configure("Keep this saved prompt", "16:9", "", "xai-subscription", 5); err != nil {
		t.Fatal(err)
	}
	if err := progress.operation("fixture-subscription-operation"); err != nil {
		t.Fatal(err)
	}
	progress.failed(context.Background(), "Your request is saved.")
	progress.finish()
	t.Setenv(grokSubscriptionMediaFlag, "")
	studioGenerations = newStudioProgressStore()
	state, _ := readStudioRecoveryStatus(t, id)
	if state.SourceID != "xai-subscription" || state.Prompt != "Keep this saved prompt" || state.Stage != "failed" {
		t.Fatalf("disabled subscription lost saved progress: %#v", state)
	}
}
