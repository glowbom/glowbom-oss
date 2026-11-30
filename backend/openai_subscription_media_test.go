package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestChatGPTSubscriptionMediaRequiresExplicitOptIn(t *testing.T) {
	for _, value := range []string{"", "0", "1", " 1 ", "true", "invalid"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(chatGPTSubscriptionMediaFlag, value)
			if value == "" {
				if err := os.Unsetenv(chatGPTSubscriptionMediaFlag); err != nil {
					t.Fatal(err)
				}
			}
			if got := chatGPTSubscriptionMediaEnabled(); got != (strings.TrimSpace(value) == "1") {
				t.Fatalf("flag %q enabled=%t", value, got)
			}
		})
	}
}

func TestSubscriptionImageCatalogsDefaultOffWithConnectedAccounts(t *testing.T) {
	t.Setenv(chatGPTSubscriptionMediaFlag, "")
	t.Setenv(grokSubscriptionMediaFlag, "")
	isolateProjectIconCredentials(t, codexImageRoutingAuth, grokMediaTestSubscription)
	for _, source := range projectIconSources() {
		if source.ID == "openai-subscription" || source.ID == "xai-subscription" {
			t.Fatalf("disabled icon source offered: %s", source.ID)
		}
	}
	sources := studioImageCapabilities(context.Background()).Sources
	for _, source := range sources {
		if source.ID == "openai-subscription" || source.ID == "xai-subscription" {
			t.Fatalf("disabled Studio source offered: %s", source.ID)
		}
	}
	for _, id := range []string{"openai-api", "xai-api", "gemini-api", "glowbom-api", higgsfieldSourceID} {
		found := false
		for _, source := range sources {
			if source.ID == id {
				found = true
			}
		}
		if !found {
			t.Fatalf("unrelated source removed: %s", id)
		}
	}
}

func TestChatGPTSubscriptionMediaDisabledStopsEveryImagePath(t *testing.T) {
	t.Setenv(chatGPTSubscriptionMediaFlag, "")
	isolateProjectIconCredentials(t, codexImageRoutingAuth)
	originalAuth := codexImageCodexAuthFilePath
	codexImageCodexAuthFilePath = func() string { t.Fatal("disabled source inspected Codex credentials"); return "" }
	t.Cleanup(func() { codexImageCodexAuthFilePath = originalAuth })
	originalCommand := codexAppServerImageCommand
	codexAppServerImageCommand = func(context.Context, string, ...string) *exec.Cmd {
		t.Fatal("disabled source launched Codex")
		return nil
	}
	t.Cleanup(func() { codexAppServerImageCommand = originalCommand })
	mockProjectIconProvider(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("disabled source contacted provider")
		return nil, nil
	})
	ctx := context.Background()
	for _, transport := range []string{"", "codex-app-server"} {
		t.Run("transport="+transport, func(t *testing.T) {
			t.Setenv("GLOWBOM_CHATGPT_IMAGE_TRANSPORT", transport)
			if available, code := codexImageSourceAvailability(ctx); available || code != "subscription_media_disabled" {
				t.Fatalf("disabled availability=%t code=%q", available, code)
			}
			for _, route := range []struct {
				name string
				call func() error
			}{
				{"source selection", func() error {
					_, _, err := resolveProjectIconSource(projectIconRequest{SourceID: "openai-subscription", APIKey: "must-not-fallback"})
					return err
				}},
				{"studio options", func() error {
					_, err := normalizeStudioImageOptions(studioImageOptions{SourceID: "openai-subscription"})
					return err
				}},
				{"prototype validation", func() error { return validateChatImageOptions(chatImageOptions{SourceID: "openai-subscription"}) }},
				{"icon", func() error {
					_, _, err := generateProjectIcon(ctx, "openai-subscription", "must-not-fallback", "An orb", "")
					return err
				}},
				{"studio", func() error {
					_, _, err := generateStudioSelectedImage(ctx, "openai-subscription", "must-not-fallback", "An orb", "", "1:1")
					return err
				}},
				{"prototype", func() error {
					_, _, err := generateChatImage(ctx, "openai-subscription", "must-not-fallback", "An orb", "")
					return err
				}},
				{"app server", func() error { _, err := callCodexAppServerImageGeneration(ctx, "An orb", "", "1:1"); return err }},
				{"credentials", func() error { _, err := resolveCodexImageSubscription(ctx); return err }},
				{"refresh", func() error { _, err := refreshCodexImageCredential(ctx, codexImageCredential{}); return err }},
			} {
				t.Run(route.name, func(t *testing.T) {
					if err := route.call(); !errors.Is(err, errChatGPTSubscriptionMediaDisabled) {
						t.Fatalf("disabled route: %v", err)
					}
				})
			}
			w := httptest.NewRecorder()
			studioImageGenerateHandler(w, studioProgressRequest(http.MethodPost, "/studio/images/generate", `{"prompt":"An orb","sourceId":"openai-subscription","apiKey":"must-not-fallback"}`))
			if w.Code != http.StatusPreconditionFailed || !strings.Contains(w.Body.String(), "ChatGPT subscription images are disabled") {
				t.Fatalf("disabled Studio HTTP: %d %s", w.Code, w.Body.String())
			}
		})
	}
}
