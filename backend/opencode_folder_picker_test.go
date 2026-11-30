package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeProjectFolderPicker(t *testing.T, wait bool) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("Desktop's request-owned AppleScript folder chooser is macOS-specific")
	}
	folder := t.TempDir()
	marker := filepath.Join(folder, "arguments")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$GLOWBOM_TEST_PICKER_ARGS\"\n"
	if wait {
		body += "exec /bin/sleep 30\n"
	} else {
		body += "printf '%s\\n' \"$GLOWBOM_TEST_PICKER_FOLDER\"\n"
	}
	if err := os.WriteFile(filepath.Join(folder, "osascript"), []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GLOWBOM_TEST_PICKER_ARGS", marker)
	t.Setenv("GLOWBOM_TEST_PICKER_FOLDER", folder)
	return marker
}

func waitForProjectFolderPicker(t *testing.T, marker string) {
	t.Helper()
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("folder picker did not start")
}

func TestProjectFolderPickerForeground(t *testing.T) {
	marker := fakeProjectFolderPicker(t, false)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/opencode/project/pick", strings.NewReader(`{"purpose":"save"}`))
	openCodePickProjectFolderHandler(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("picker status %d: %s", w.Code, w.Body.String())
	}
	var result openCodeProjectPickResponse
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || !result.Success || result.Canceled || result.Path == "" {
		t.Fatalf("unexpected picker response: %s (%v)", w.Body.String(), err)
	}
	args, err := os.ReadFile(marker)
	if err != nil || !strings.Contains(string(args), folderPickerSavePrompt+"\nforeground\n") {
		t.Fatalf("native picker did not request foreground: %q (%v)", args, err)
	}
}

func TestProjectFolderPickerRequestCancellationStopsOwnedProcess(t *testing.T) {
	marker := fakeProjectFolderPicker(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/opencode/project/pick", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() { openCodePickProjectFolderHandler(w, r); close(done) }()
	waitForProjectFolderPicker(t, marker)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceling the request left its native picker running")
	}
	var result openCodeProjectPickResponse
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || !result.Success || !result.Canceled || result.Path != "" {
		t.Fatalf("unexpected cancellation response: %s (%v)", w.Body.String(), err)
	}
	if !nativeProjectPickerMu.TryLock() {
		t.Fatal("canceled chooser still owns the native picker lock")
	}
	nativeProjectPickerMu.Unlock()
}

func TestProjectFolderPickerDeadlineReturnsRecoverableError(t *testing.T) {
	fakeProjectFolderPicker(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/opencode/project/pick", nil).WithContext(ctx)
	openCodePickProjectFolderHandler(w, r)
	if w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), "chooser timed out") {
		t.Fatalf("unexpected timeout response: %d %s", w.Code, w.Body.String())
	}
	if !nativeProjectPickerMu.TryLock() {
		t.Fatal("timed out chooser still owns the native picker lock")
	}
	nativeProjectPickerMu.Unlock()
}
