package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const accountSetupTestID = "91A2FE80-CA99-4D37-A4BD-017239DA146E"

func accountSetupTestEnvironment(t *testing.T) string {
	t.Helper()
	t.Setenv("GLOWBOM_SERVER_TOKEN", "setup-fixture-token")
	studio := canonicalDirectory(t.TempDir())
	t.Setenv("GLOWBOM_STUDIO_DIR", studio)
	return studio
}

func accountSetupTestCall(b *accountBridge, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/account/project/setup", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer setup-fixture-token")
	w := httptest.NewRecorder()
	b.ServeHTTP(w, r)
	return w
}

func accountSetupTestStatus(uid, plan string) []byte {
	data, _ := json.Marshal(localAccountStatus{Version: 1, Status: "signed_in", UID: uid, SubscriptionStatus: plan})
	return data
}

func accountSetupTestExport(t *testing.T, path, prompt string) []byte {
	t.Helper()
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"glowbom.json": `{"name":"Garden journal","promptPath":"prompt.txt","initialDrawingPath":"drawing.png"}`,
		"prompt.txt":   prompt,
		"drawing.png":  string([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}),
	} {
		if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return []byte("Exported project: " + path + "\nSaved 3 files.\nprivate diagnostic\n")
}

func accountSetupTestResult(t *testing.T, w *httptest.ResponseRecorder) accountProjectResponse {
	t.Helper()
	var result accountProjectResponse
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Version != 1 || result.Path == "" {
		t.Fatalf("setup result: %d %s", w.Code, w.Body.String())
	}
	return result
}

func TestAccountSetupProjectReusesSavedResultAcrossRestart(t *testing.T) {
	studio := accountSetupTestEnvironment(t)
	exports := 0
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "account --json" {
			return accountSetupTestStatus("private-user", "free"), nil
		}
		if len(args) != 3 || args[0] != "export" || args[1] != "--output" {
			t.Fatal("unexpected CLI command", args)
		}
		exports++
		return accountSetupTestExport(t, args[2], "Build a garden journal."), nil
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	first := accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	if first.Name != "Garden journal" || first.AccountUID != "private-user" || first.Prompt != "Build a garden journal." || first.DrawingType != "image/png" || first.Drawing == "" || first.Files != 3 || filepath.Dir(first.Path) != filepath.Join(studio, "PhoneProjects") {
		t.Fatal("missing saved project metadata", first)
	}
	if err := os.WriteFile(filepath.Join(first.Path, "prompt.txt"), []byte("Keep my local edit."), 0600); err != nil {
		t.Fatal(err)
	}
	again := accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	if again.Path != first.Path || again.Prompt != "Keep my local edit." || exports != 1 {
		t.Fatal("retry replaced work or downloaded twice", again, exports)
	}
	entries, err := os.ReadDir(filepath.Join(studio, "AccountSetup"))
	if err != nil || len(entries) != 1 {
		t.Fatal("unexpected receipt inventory", entries, err)
	}
	data, err := os.ReadFile(filepath.Join(studio, "AccountSetup", entries[0].Name()))
	if err != nil || strings.Contains(string(data), "private-user") || strings.Contains(string(data), "private diagnostic") || strings.Contains(string(data), "prompt") {
		t.Fatal("receipt stored account details or project inputs", err)
	}
}

func TestAccountSetupProjectBindsReceiptsToAccount(t *testing.T) {
	accountSetupTestEnvironment(t)
	uid, exports := "first-account", 0
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "account" {
			return accountSetupTestStatus(uid, "unknown"), nil
		}
		exports++
		return accountSetupTestExport(t, args[2], uid+" project"), nil
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	first := accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	uid = "second-account"
	second := accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	if first.Path == second.Path || second.AccountUID != uid || second.Prompt != uid+" project" || exports != 2 {
		t.Fatal("different account reused private project", first, second, exports)
	}
}

func TestAccountSetupProjectRejectsAccountChangeDuringDownload(t *testing.T) {
	accountSetupTestEnvironment(t)
	uid, exports := "first-account", 0
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "account" {
			return accountSetupTestStatus(uid, "no subs"), nil
		}
		exports++
		data := accountSetupTestExport(t, args[2], "Do not expose this project.")
		uid = "second-account"
		return data, nil
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	w := accountSetupTestCall(newAccountBridge(runner), body)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "account_changed") || strings.Contains(w.Body.String(), "Do not expose") || strings.Contains(w.Body.String(), "path") {
		t.Fatal("changed account accepted", w.Code, w.Body.String())
	}
	uid = "first-account"
	w = accountSetupTestCall(newAccountBridge(runner), body)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "setup_project_conflict") || exports != 1 {
		t.Fatal("unverified download reused or duplicated", w.Code, w.Body.String(), exports)
	}
}

func TestAccountSetupProjectRejectsAccountChangeDuringReuse(t *testing.T) {
	accountSetupTestEnvironment(t)
	uid, exports, switchAfterRead := "first-account", 0, false
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "account" {
			data := accountSetupTestStatus(uid, "free")
			if switchAfterRead {
				uid = "second-account"
			}
			return data, nil
		}
		exports++
		return accountSetupTestExport(t, args[2], "Keep this project private."), nil
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	switchAfterRead = true
	w := accountSetupTestCall(newAccountBridge(runner), body)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "account_changed") || strings.Contains(w.Body.String(), "Keep this project") || strings.Contains(w.Body.String(), "path") || exports != 1 {
		t.Fatal("reused project exposed after account switch", w.Code, w.Body.String(), exports)
	}
}

func TestAccountSetupProjectMissingAccountAndProjectStayDistinct(t *testing.T) {
	for _, scenario := range []string{"signed out", "unavailable", "missing project"} {
		t.Run(scenario, func(t *testing.T) {
			studio := accountSetupTestEnvironment(t)
			exports := 0
			runner := func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "account" {
					switch scenario {
					case "signed out":
						return []byte(`{"version":1,"status":"signed_out"}`), nil
					case "unavailable":
						return []byte(`{"version":1,"status":"unavailable","code":"account_unavailable"}`), nil
					}
					return accountSetupTestStatus("owner", "premium"), nil
				}
				exports++
				return []byte("private failure"), &accountCommandFailure{code: "project_not_found"}
			}
			body := `{"requestId":"` + accountSetupTestID + `"}`
			w := accountSetupTestCall(newAccountBridge(runner), body)
			want := map[string]int{"signed out": 403, "unavailable": 503, "missing project": 404}[scenario]
			if w.Code != want || strings.Contains(w.Body.String(), "private failure") {
				t.Fatal(w.Code, w.Body.String())
			}
			if scenario == "missing project" {
				w = accountSetupTestCall(newAccountBridge(runner), body)
				entries, err := os.ReadDir(filepath.Join(studio, "PhoneProjects"))
				if w.Code != 404 || exports != 2 || err != nil || len(entries) != 0 {
					t.Fatal("missing project left local copies or could not retry", w.Code, exports, entries, err)
				}
			} else if exports != 0 {
				t.Fatal("export ran without signed-in account")
			}
		})
	}
}

func TestAccountSetupProjectRejectsUnverifiedExistingFiles(t *testing.T) {
	accountSetupTestEnvironment(t)
	exports, destination := 0, ""
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "account" {
			return accountSetupTestStatus("owner", "trialing"), nil
		}
		exports++
		destination = args[2]
		accountSetupTestExport(t, destination, "Keep partial files.")
		return nil, errors.New("interrupted")
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	if w := accountSetupTestCall(newAccountBridge(runner), body); w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := accountSetupTestCall(newAccountBridge(runner), body)
	if w.Code != 409 || exports != 1 {
		t.Fatal("retry overwrote or duplicated an uncertain download", w.Code, exports)
	}
	data, err := os.ReadFile(filepath.Join(destination, "prompt.txt"))
	if err != nil || string(data) != "Keep partial files." {
		t.Fatal("uncertain download was deleted", err)
	}
}

func TestAccountSetupProjectRecoversVerifiedMarker(t *testing.T) {
	accountSetupTestEnvironment(t)
	exports := 0
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "account" {
			return accountSetupTestStatus("owner", "premium"), nil
		}
		exports++
		return accountSetupTestExport(t, args[2], "Saved before receipt update."), nil
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	first := accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	root, err := accountSetupReceiptRoot()
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	receipt := accountSetupProjectReceipt{Version: 1, Key: accountSetupProjectKey("owner", accountSetupTestID), RequestID: accountSetupTestID}
	if err := writeAccountSetupReceipt(root, receipt); err != nil {
		t.Fatal(err)
	}
	again := accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	if first.Path != again.Path || exports != 1 {
		t.Fatal("verified marker did not recover response", exports, first.Path, again.Path)
	}
}

func TestAccountSetupProjectRejectsUnsafeRequestAndReceiptPaths(t *testing.T) {
	for _, scenario := range []string{"no auth", "invalid ID", "extra field", "extra JSON", "receipt symlink", "destination symlink"} {
		t.Run(scenario, func(t *testing.T) {
			studio := accountSetupTestEnvironment(t)
			exports := 0
			b := newAccountBridge(func(_ context.Context, args ...string) ([]byte, error) {
				if args[0] == "account" {
					return accountSetupTestStatus("owner", "premium"), nil
				}
				exports++
				return nil, errors.New("must not export")
			})
			body := `{"requestId":"` + accountSetupTestID + `"}`
			switch scenario {
			case "invalid ID":
				body = `{"requestId":"../../escape"}`
			case "extra field":
				body = `{"requestId":"` + accountSetupTestID + `","parent":"/tmp"}`
			case "extra JSON":
				body += `{}`
			case "receipt symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(studio, "AccountSetup")); err != nil {
					t.Fatal(err)
				}
			case "destination symlink":
				parent, _, err := managedCompanionDestination()
				if err != nil {
					t.Fatal(err)
				}
				key := accountSetupProjectKey("owner", accountSetupTestID)
				if err := os.Symlink(t.TempDir(), filepath.Join(parent, "Glowbom "+key[:32])); err != nil {
					t.Fatal(err)
				}
			}
			var w *httptest.ResponseRecorder
			if scenario == "no auth" {
				w = httptest.NewRecorder()
				b.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/account/project/setup", strings.NewReader(body)))
			} else {
				w = accountSetupTestCall(b, body)
			}
			if w.Code < 400 || exports != 0 {
				t.Fatal("unsafe request reached export", w.Code, w.Body.String(), exports)
			}
		})
	}
}

func TestAccountSetupProjectConcurrentBridgesExportOnce(t *testing.T) {
	accountSetupTestEnvironment(t)
	var exports atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "account" {
			return accountSetupTestStatus("owner", "premium"), nil
		}
		if exports.Add(1) == 1 {
			close(started)
		}
		<-release
		return accountSetupTestExport(t, args[2], "One download."), nil
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	results := make(chan *httptest.ResponseRecorder, 2)
	go func() { results <- accountSetupTestCall(newAccountBridge(runner), body) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("download did not start")
	}
	go func() { results <- accountSetupTestCall(newAccountBridge(runner), body) }()
	close(release)
	first, second := accountSetupTestResult(t, <-results), accountSetupTestResult(t, <-results)
	if first.Path != second.Path || exports.Load() != 1 {
		t.Fatal("concurrent retry duplicated project", first.Path, second.Path, exports.Load())
	}
}

func TestAccountSetupProjectDoesNotRecreateMovedResult(t *testing.T) {
	accountSetupTestEnvironment(t)
	exports := 0
	runner := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "account" {
			return accountSetupTestStatus("owner", "premium"), nil
		}
		exports++
		return accountSetupTestExport(t, args[2], "Moved by the owner."), nil
	}
	body := `{"requestId":"` + accountSetupTestID + `"}`
	first := accountSetupTestResult(t, accountSetupTestCall(newAccountBridge(runner), body))
	if err := os.Rename(first.Path, first.Path+" moved"); err != nil {
		t.Fatal(err)
	}
	w := accountSetupTestCall(newAccountBridge(runner), body)
	if w.Code != 409 || exports != 1 {
		t.Fatal("moved project was downloaded again", w.Code, exports)
	}
}
