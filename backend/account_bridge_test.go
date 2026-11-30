// Created by Codex under Jacob's direction, Glowbom Labs.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func accountTestRequest(b http.Handler, method, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Authorization", "Bearer fixture-token")
	w := httptest.NewRecorder()
	b.ServeHTTP(w, r)
	return w
}

func TestAccountBridgeRequiresAuthenticationEvenWithoutGlobalToken(t *testing.T) {
	for _, token := range []string{"", "fixture-token"} {
		t.Setenv("GLOWBOM_SERVER_TOKEN", token)
		t.Setenv("GLOWBY_SERVER_TOKEN", "")
		b := newAccountBridge(func(context.Context, ...string) ([]byte, error) { t.Fatal("unauthorized command ran"); return nil, nil })
		for _, path := range []string{"/account/status", "/account/login", "/account/login/review", "/account/logout", "/account/login/cancel", "/account/project", "/account/project/setup"} {
			w := httptest.NewRecorder()
			b.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
			if w.Code != 401 {
				t.Fatalf("%s accepted unauthenticated request", path)
			}
		}
	}
}

func TestReviewAccountBridgeIsolatesLoginAndClearsOnlySuccessfulPreview(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "fixture-token")
	isolateDemoAccess(t)
	code := "GBR-" + strings.Repeat("F", 43)
	for _, outcome := range []struct {
		state string
		err   error
	}{
		{"failed", errors.New("rejected")}, {"canceled", errReviewLoginDenied}, {"complete", nil},
	} {
		success := outcome.err == nil
		b := newAccountBridge(func(context.Context, ...string) ([]byte, error) {
			t.Error("started an ordinary login")
			return nil, nil
		})
		submitDemoCode(t, "GLOWBOM-YC")
		submitDemoCode(t, "GLOWBOM-EXPERIMENTAL-ON")
		release := make(chan struct{})
		b.runReview = func(_ context.Context, s string) error {
			if s != code {
				t.Error("review code changed")
			}
			<-release
			return outcome.err
		}
		post := func(body string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("POST", "/account/login/review", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer fixture-token")
			w := httptest.NewRecorder()
			b.ServeHTTP(w, r)
			return w
		}
		for _, invalid := range []string{"", "{}", `{"reviewCode":"GLOWBOM-YC"}`, `{"reviewCode":"` + code + `","uid":"custom"}`} {
			if w := post(invalid); w.Code != http.StatusBadRequest {
				t.Fatal("accepted malformed review login")
			}
		}
		body := `{"reviewCode":"` + code + `"}`
		w := post(body)
		if w.Code != 202 || !strings.Contains(w.Body.String(), `"review":true`) || strings.Contains(w.Body.String(), code) {
			t.Fatal("review sign-in did not start safely")
		}
		if post(body).Code != 409 || accountTestRequest(b, "POST", "/account/login").Code != 409 {
			t.Fatal("a concurrent sign-in replaced or joined the review attempt")
		}
		if !strings.Contains(accountTestRequest(b, "GET", "/account/login").Body.String(), `"review":true`) || currentDemoAccess.Load().Session == nil {
			t.Fatal("pending review changed the current workspace")
		}
		close(release)
		<-b.loginDone
		state := accountTestRequest(b, "GET", "/account/login").Body.String()
		if !strings.Contains(state, `"review":true`) || !strings.Contains(state, outcome.state) || strings.Contains(state, code) {
			t.Fatal("incorrect review result")
		}
		preview := currentDemoAccess.Load()
		if (preview.Session == nil) != success || !preview.ExperimentalEnabled {
			t.Fatal("incorrect team preview or experimental settings after review")
		}
	}
}

func TestReviewAccountBridgePassesInviteThroughStdin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture executable uses a POSIX shell")
	}
	code := "GBR-" + strings.Repeat("Z", 43)
	path := filepath.Join(t.TempDir(), "fixture-glowbom")
	script := "#!/bin/sh\n" +
		"[ \"$#\" = 2 ] && [ \"$1\" = login ] && [ \"$2\" = --review-code-stdin ] || exit 1\n" +
		"[ \"$(cat)\" = '" + code + "' ]\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLOWBOM_CLI_BIN", path)
	if err := runReviewLogin(context.Background(), code); err != nil {
		t.Fatal("CLI invocation did not use the expected arguments and standard input")
	}
}

func TestAccountBridgeValidatesAndSanitizesCLIResponses(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "fixture-token")
	for _, tc := range []struct {
		body, status, code string
		err                error
	}{
		{`{"version":1,"status":"signed_in","uid":"owner","subscriptionStatus":"premium","idToken":"secret"}`, "signed_in", "", nil},
		{`{"version":1,"status":"signed_out","uid":"discard","email":"discard"}`, "signed_out", "", nil},
		{`{"version":1,"status":"unavailable","code":"account_unavailable"}`, "unavailable", "account_unavailable", errors.New("exit 1")},
		{`{"version":1,"status":"signed_in","uid":"owner","subscriptionStatus":"premium"}`, "unavailable", "account_unavailable", errors.New("exit 1")},
		{`{"version":2,"status":"signed_in"}`, "unavailable", "cli_update_required", nil},
		{`{"version":1,"status":"signed_in","uid":"owner","subscriptionStatus":"mystery"}`, "unavailable", "cli_update_required", nil},
		{`{"version":1,"status":"unavailable","code":"secret"}`, "unavailable", "cli_update_required", nil},
		{"Account: old CLI", "unavailable", "cli_update_required", nil},
		{"", "unavailable", "cli_unavailable", errAccountCLIMissing},
	} {
		b := newAccountBridge(func(_ context.Context, args ...string) ([]byte, error) {
			if strings.Join(args, " ") != "account --json" {
				t.Errorf("wrong command: %v", args)
			}
			return []byte(tc.body), tc.err
		})
		w := accountTestRequest(b, "GET", "/account/status")
		var got localAccountStatus
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Status != tc.status || got.Code != tc.code {
			t.Fatalf("unexpected response: %s", w.Body)
		}
		if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "discard") {
			t.Fatal("untrusted fields leaked")
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("account response may be cached")
		}
	}
}

func TestAccountLoginIsAsyncDeduplicatedCancelableAndSerializesLogout(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "fixture-token")
	var calls atomic.Int32
	started := make(chan struct{})
	b := newAccountBridge(func(ctx context.Context, args ...string) ([]byte, error) {
		if args[0] == "login" {
			calls.Add(1)
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		if args[0] != "logout" {
			t.Errorf("unexpected command: %v", args)
		}
		return nil, nil
	})
	if w := accountTestRequest(b, "POST", "/account/login"); w.Code != 202 {
		t.Fatal(w.Body)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("login did not start")
	}
	if w := accountTestRequest(b, "POST", "/account/login"); w.Code != 202 {
		t.Fatal(w.Body)
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate login")
	}
	for _, request := range [][2]string{{"POST", "/account/logout"}, {"GET", "/account/status"}, {"POST", "/account/project"}} {
		if w := accountTestRequest(b, request[0], request[1]); w.Code != 409 {
			t.Fatal("credential race allowed")
		}
	}
	accountTestRequest(b, "POST", "/account/login/cancel")
	select {
	case <-b.loginDone:
	case <-time.After(time.Second):
		t.Fatal("login did not cancel")
	}
	if w := accountTestRequest(b, "GET", "/account/login"); !strings.Contains(w.Body.String(), `"canceled"`) {
		t.Fatal(w.Body)
	}
	if w := accountTestRequest(b, "POST", "/account/logout"); w.Code != 200 || !strings.Contains(w.Body.String(), `"signed_out"`) {
		t.Fatal(w.Body)
	}
}

func TestAccountBridgeMethodsOriginsAndFailedLogin(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "fixture-token")
	var calls atomic.Int32
	b := newAccountBridge(func(context.Context, ...string) ([]byte, error) {
		calls.Add(1)
		return nil, errors.New("private stderr")
	})
	for _, request := range [][2]string{{"POST", "/account/status"}, {"GET", "/account/logout"}, {"GET", "/account/login/cancel"}, {"DELETE", "/account/login"}, {"GET", "/account/project"}} {
		if w := accountTestRequest(b, request[0], request[1]); w.Code != 405 {
			t.Fatal("unsafe method accepted")
		}
	}
	r := httptest.NewRequest("POST", "/account/login", nil)
	r.Header.Set("Authorization", "Bearer fixture-token")
	r.Header.Set("Origin", "https://untrusted.example")
	w := httptest.NewRecorder()
	withGlowbomSecurity(b).ServeHTTP(w, r)
	if w.Code != 403 || calls.Load() != 0 {
		t.Fatal("untrusted origin ran a command")
	}
	accountTestRequest(b, "POST", "/account/login")
	select {
	case <-b.loginDone:
	case <-time.After(time.Second):
		t.Fatal("login did not finish")
	}
	if w := accountTestRequest(b, "GET", "/account/login"); !strings.Contains(w.Body.String(), `"failed"`) || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Body)
	}
	if w := accountTestRequest(b, "POST", "/account/logout"); w.Code != 503 {
		t.Fatal("failed logout reported success")
	}
}

func TestAccountBridgeCreditBalances(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "fixture-token")
	for _, status := range []string{"signed_in", "signed_out"} {
		b := newAccountBridge(func(_ context.Context, _ ...string) ([]byte, error) {
			return []byte(`{"version":1,"status":"` + status + `","uid":"owner","subscriptionStatus":"premium","remainingCredits":2500,"allowanceCredits":4000,"remainingUsd":12.5}`), nil
		})
		w := accountTestRequest(b, "GET", "/account/status")
		var got localAccountStatus
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(w.Body.String(), "Usd") {
			t.Fatal("dollar balance exposed")
		}
		if status == "signed_in" && (got.RemainingCredits == nil || *got.RemainingCredits != 2500 || got.AllowanceCredits == nil || *got.AllowanceCredits != 4000) {
			t.Fatal("credit balance missing")
		}
		if status == "signed_out" && (got.RemainingCredits != nil || got.AllowanceCredits != nil) {
			t.Fatal("signed-out balance not cleared")
		}
	}
	negative := -1.0
	if validAccountStatus(localAccountStatus{Version: 1, Status: "signed_in", UID: "owner", SubscriptionStatus: "premium", RemainingCredits: &negative}) {
		t.Fatal("negative balance accepted")
	}
}
