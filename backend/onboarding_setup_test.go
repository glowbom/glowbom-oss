package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glowbom/glowbom-oss/cli/opencodecompat"
)

func TestOnboardingReportsOlderUserRuntimeBehindBundledFallback(t *testing.T) {
	t.Setenv("GLOWBOM_DESKTOP", "1")
	t.Setenv("GLOWBOM_OPENCODE_BIN", "")
	t.Setenv("GLOWBOM_OPENCODE_VERSION", "")
	t.Setenv("OPENCODE_URL", "")
	find, resolve, terminal := onboardingFindDesktopRuntime, onboardingResolveRuntime, onboardingCheckTerminal
	t.Cleanup(func() {
		onboardingFindDesktopRuntime, onboardingResolveRuntime, onboardingCheckTerminal = find, resolve, terminal
	})
	bundled := opencodecompat.Runtime{Executable: "/Applications/Glowbom.app/Contents/MacOS/opencode", Version: "1.18.32", Protocol: "v1"}
	onboardingResolveRuntime = func(context.Context) (opencodecompat.Runtime, error) { return bundled, nil }
	onboardingCheckTerminal = func(context.Context, opencodecompat.Runtime) onboardingTerminalStatus {
		return onboardingTerminalStatus{Status: "missing", CheckCommand: "opencode --version"}
	}
	for _, test := range []struct{ version, protocol, status string }{
		{"1.18.31", "v1", "outdated"},
		{"2.2.3", "v2", "outdated"},
		{"2.2.4", "v2", "activation_required"},
		{"2.3.0", "v2", "activation_required"},
		{"2.2.4-preview.1", "v2", "error"},
		{"3.0.0", "", "error"},
		{"", "", "missing"},
	} {
		t.Run(test.version, func(t *testing.T) {
			candidate := opencodecompat.Runtime{Version: test.version, Protocol: test.protocol}
			if test.version != "" {
				candidate.Executable = "/fixture/user/opencode"
			}
			onboardingFindDesktopRuntime = func(context.Context) (opencodecompat.Runtime, error) {
				if opencodecompat.SupportsDesktopSetup(test.version) {
					return candidate, nil
				}
				return candidate, errors.New("supported installation not found")
			}
			status := readOnboardingSetupStatus(t.Context(), nil)
			if status.Runtime.Status != test.status || status.Runtime.Version != test.version || status.Runtime.Executable != candidate.Executable {
				t.Fatalf("runtime = %+v, expected %s %s", status.Runtime, test.status, test.version)
			}
			if status.MinimumVersion != "2.2.4" || status.Runtime.InstallCommand != onboardingOpenCodeInstall {
				t.Fatal("version policy or update command changed")
			}
			if test.status == "outdated" && (!strings.Contains(status.Runtime.Message, test.version) || !strings.Contains(status.Runtime.Message, status.MinimumVersion)) {
				t.Fatalf("update message omitted detected or required version: %s", status.Runtime.Message)
			}
		})
	}
}

func TestOnboardingDiscoversRuntimeVisibleOnlyToFreshTerminal(t *testing.T) {
	t.Setenv("GLOWBOM_DESKTOP", "1")
	t.Setenv("GLOWBOM_OPENCODE_BIN", "")
	t.Setenv("GLOWBOM_OPENCODE_VERSION", "")
	t.Setenv("OPENCODE_URL", "")
	find, resolve, terminal := onboardingFindDesktopRuntime, onboardingResolveRuntime, onboardingCheckTerminal
	t.Cleanup(func() {
		onboardingFindDesktopRuntime, onboardingResolveRuntime, onboardingCheckTerminal = find, resolve, terminal
	})
	onboardingFindDesktopRuntime = func(context.Context) (opencodecompat.Runtime, error) {
		return opencodecompat.Runtime{}, errors.New("not on Desktop PATH")
	}
	onboardingResolveRuntime = func(context.Context) (opencodecompat.Runtime, error) {
		return opencodecompat.Runtime{Executable: "/Applications/Glowbom.app/Contents/MacOS/opencode", Version: "1.18.32", Protocol: "v1"}, nil
	}
	for _, version := range []string{"1.18.31", "2.2.4"} {
		t.Run(version, func(t *testing.T) {
			installed, _ := onboardingTerminalFixture(t, version)
			onboardingCheckTerminal = func(context.Context, opencodecompat.Runtime) onboardingTerminalStatus {
				status := "outdated"
				if opencodecompat.SupportsDesktopSetup(version) {
					status = "different_runtime"
				}
				return onboardingTerminalStatus{Status: status, Version: version, Executable: installed.Executable}
			}
			candidate, _, err := findOnboardingSetupRuntime(t.Context())
			if candidate.Version != version || candidate.Executable != installed.Executable || (err == nil) != opencodecompat.SupportsDesktopSetup(version) {
				t.Fatalf("fresh-shell candidate = %+v, %v", candidate, err)
			}
			status := readOnboardingSetupStatus(t.Context(), nil)
			want := "outdated"
			if version == "2.2.4" {
				want = "activation_required"
			}
			if status.Runtime.Status != want || status.Runtime.Version != version {
				t.Fatalf("fresh-shell runtime = %+v", status.Runtime)
			}
		})
	}
	onboardingCheckTerminal = func(context.Context, opencodecompat.Runtime) onboardingTerminalStatus {
		return onboardingTerminalStatus{Status: "outdated", Version: "1.18.32", Executable: "/Applications/Glowbom.app/Contents/MacOS/opencode"}
	}
	if status := readOnboardingSetupStatus(t.Context(), nil); status.Runtime.Status != "missing" || status.Runtime.Version != "" {
		t.Fatalf("bundled-only Terminal was treated as a user installation: %+v", status.Runtime)
	}
}

func TestOnboardingCannotActivateDetectedOlderRuntime(t *testing.T) {
	installed, _ := onboardingTerminalFixture(t, "1.18.31")
	installed.Protocol = "v1"
	t.Setenv("GLOWBOM_DESKTOP", "1")
	t.Setenv("GLOWBOM_OPENCODE_BIN", installed.Executable)
	t.Setenv("GLOWBOM_OPENCODE_VERSION", "")
	t.Setenv("OPENCODE_URL", "")
	previous := onboardingFindDesktopRuntime
	onboardingFindDesktopRuntime = func(context.Context) (opencodecompat.Runtime, error) {
		return installed, errors.New("update required")
	}
	t.Cleanup(func() { onboardingFindDesktopRuntime = previous })
	// A nil service proves this returns before any service or provider request.
	if err := activateOnboardingRuntime(t.Context(), nil, true); err == nil || !strings.Contains(err.Error(), "2.2.4") {
		t.Fatalf("older installation was not rejected before activation: %v", err)
	}
}

func TestOnboardingActiveRuntimeMustMatchTerminalCandidate(t *testing.T) {
	user := opencodecompat.Runtime{Executable: "/fixture/.opencode/bin/opencode", Version: "2.2.4"}
	bundled := opencodecompat.Runtime{Executable: "/Applications/Glowbom.app/Contents/MacOS/opencode", Version: "2.2.4"}
	for _, test := range []struct {
		name                        string
		active, selected, candidate opencodecompat.Runtime
		ready                       bool
	}{
		{"same supported runtime", user, user, user, true},
		{"active bundled fallback differs from Terminal", bundled, bundled, user, false},
		{"selected runtime changed", user, bundled, user, false},
		{"candidate version changed", user, user, opencodecompat.Runtime{Executable: user.Executable, Version: "2.2.5"}, false},
		{"unsupported runtime", opencodecompat.Runtime{Executable: user.Executable, Version: "2.2.3"}, opencodecompat.Runtime{Executable: user.Executable, Version: "2.2.3"}, opencodecompat.Runtime{Executable: user.Executable, Version: "2.2.3"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := onboardingActiveRuntimeMatches(test.active, test.selected, test.candidate); got != test.ready {
				t.Fatalf("active runtime ready = %t, want %t", got, test.ready)
			}
		})
	}
}

func TestOnboardingConnectionsRequireActiveLoginAndModels(t *testing.T) {
	for _, test := range []struct {
		name, integration, provider, expected string
		models, claude                        bool
	}{
		{"catalog without credentials", `{"id":"openai","connections":[]}`, "openai", "not_connected", true, false},
		{"OAuth with models", `{"id":"openai","connections":[{"type":"credential","method":"oauth"}]}`, "openai", "connected", true, false},
		{"saved OAuth without models", `{"id":"openai","connections":[{"type":"credential","method":"oauth"}]}`, "openai", "needs_attention", false, false},
		{"active key before saved OAuth", `{"id":"openai","connections":[{"type":"credential","method":"key"},{"type":"credential","method":"oauth"}]}`, "openai", "needs_attention", true, false},
		{"reported auth problem", `{"id":"xai","connections":[{"type":"credential","method":"oauth","status":{"status":"needs_auth","message":"secret-token"}}]}`, "xai", "needs_attention", true, false},
		{"Claude missing login", `{"id":"claude-agent","connections":[{"type":"credential","method":"external"}]}`, "claude-agent", "needs_attention", true, false},
		{"Claude signed in", `{"id":"claude-agent","connections":[{"type":"credential","method":"external"}]}`, "claude-agent", "connected", true, true},
		{"environment credential", `{"id":"xai","connections":[{"type":"env","name":"XAI_API_KEY"}]}`, "xai", "needs_attention", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var integration onboardingIntegration
			if err := json.Unmarshal([]byte(test.integration), &integration); err != nil {
				t.Fatal(err)
			}
			status := newOnboardingSetupStatus()
			applyOnboardingConnections(&status, []onboardingIntegration{integration}, []onboardingModel{{ProviderID: test.provider, Enabled: test.models}}, test.claude)
			if got := status.Providers[test.provider].Status; got != test.expected {
				t.Fatalf("status %s, want %s", got, test.expected)
			}
			encoded, _ := json.Marshal(status)
			if strings.Contains(string(encoded), "secret-token") || strings.Contains(string(encoded), "XAI_API_KEY") {
				t.Fatal("upstream credential detail exposed")
			}
		})
	}
}

func TestOnboardingCommandsUseExactRuntimeAndIsolatedConfiguration(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "OpenCode's $name `literal`")
	script := "#!/bin/sh\nprintf '%s\\n' \"$OPENCODE_DB\" \"$XDG_DATA_HOME\" \"$OPENCODE_CONFIG_CONTENT\" \"$@\"\n"
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_DB", filepath.Join(root, "data's $value.db"))
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "user data"))
	t.Setenv("OPENCODE_CONFIG_CONTENT", "private-key")
	t.Setenv("OPENCODE_PASSWORD", "private-password")
	commands, err := onboardingLoginCommands(executable)
	if err != nil {
		t.Fatal(err)
	}
	for id, expected := range map[string]string{"openai": "chatgpt-token-sharing", "xai": "device", "claude-agent": "claude-login"} {
		command := commands[id][len(commands[id])-1]
		if strings.Contains(command, "private-") {
			t.Fatal("copied command contains a credential")
		}
		output, err := exec.Command("/bin/sh", "-c", command).CombinedOutput()
		if err != nil {
			t.Fatalf("command failed: %v: %s", err, output)
		}
		want := os.Getenv("OPENCODE_DB") + "\n" + os.Getenv("XDG_DATA_HOME") + "\n\n--standalone\nauth\nlogin\n" + id + "\n--method\n" + expected + "\n"
		if string(output) != want {
			t.Fatalf("command did not preserve configuration and arguments: %q", output)
		}
	}
}

func TestOnboardingNativeStatusOnlyReadsPublicMetadata(t *testing.T) {
	chat := &chatService{serverURL: "http://127.0.0.1:1", directory: "/fixture", client: &http.Client{Transport: providerStatusTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.Path != "/api/integration" || r.URL.Query().Get("location[directory]") != "/fixture" {
			t.Fatalf("unexpected status operation: %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"openai","connections":[]}]}`))}, nil
	})}}
	var result struct {
		Data []onboardingIntegration `json:"data"`
	}
	if err := onboardingNativeJSON(t.Context(), chat, "/api/integration", &result); err != nil || len(result.Data) != 1 {
		t.Fatalf("status = %+v, %v", result, err)
	}
}

func TestOnboardingSetupRequiresLocalAuthorization(t *testing.T) {
	t.Setenv("GLOWBOM_SERVER_TOKEN", "fixture-token")
	for _, route := range []string{"status", "runtime", "check"} {
		r := httptest.NewRequest(http.MethodPost, "/settings/onboarding/"+route, nil)
		w := httptest.NewRecorder()
		onboardingSetupHandler(nil)(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s accepted an unauthorized request: %d", route, w.Code)
		}
	}
}

func TestOnboardingRuntimeDoesNotInterruptInFlightMutation(t *testing.T) {
	t.Setenv("GLOWBOM_DESKTOP", "1")
	t.Setenv("OPENCODE_URL", "")
	openCodeRuntimeRequests.RLock()
	defer openCodeRuntimeRequests.RUnlock()
	err := activateOnboardingRuntime(t.Context(), nil, true)
	if err == nil || !strings.Contains(err.Error(), "finish") {
		t.Fatalf("in-flight request did not protect the runtime: %v", err)
	}
}

func TestOnboardingClaudeRequiresCurrentSubscriptionLogin(t *testing.T) {
	for _, test := range []struct {
		name, version, auth string
		ready, update       bool
	}{
		{"subscription", "2.1.248 (Claude Code)", `{"loggedIn":true,"authMethod":"claude.ai"}`, true, false},
		{"newer subscription", "2.2.1 (Claude Code)", `{"loggedIn":true,"authMethod":"oauth_token"}`, true, false},
		{"old runtime", "2.1.247 (Claude Code)", `{"loggedIn":true,"authMethod":"claude.ai"}`, false, true},
		{"API account", "2.1.248 (Claude Code)", `{"loggedIn":true,"authMethod":"api_key","email":"private-person"}`, false, false},
		{"signed out", "2.1.248 (Claude Code)", `{"loggedIn":false,"authMethod":"none"}`, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "claude")
			script := "#!/bin/sh\nif [ \"$1\" = --version ]; then printf '%s\\n' '" + test.version + "'; else printf '%s\\n' '" + test.auth + "'; fi\n"
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("OPENCODE_CLAUDE_PATH", binary)
			ready, message, update := onboardingClaudeReadiness(t.Context())
			if ready != test.ready || update != test.update || strings.Contains(message, "private-person") {
				t.Fatalf("readiness = %t, %q, %t", ready, message, update)
			}
		})
	}
}

func TestOnboardingRuntimeMutationGuardLastsUntilResponseClosed(t *testing.T) {
	transport := &openCodeTransport{base: providerStatusTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:2/session/test/message", strings.NewReader("{}"))
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	if openCodeRuntimeRequests.TryLock() {
		openCodeRuntimeRequests.Unlock()
		t.Fatal("runtime could switch while a response was still streaming")
	}
	response.Body.Close()
	response.Body.Close()
	if !openCodeRuntimeRequests.TryLock() {
		t.Fatal("closing the response did not release the runtime")
	}
	openCodeRuntimeRequests.Unlock()
}

func TestOnboardingMissingClaudeOffersInstallAndExactNativePath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENCODE_CLAUDE_PATH", "/missing/claude")
	commands, err := onboardingLoginCommands("/fixture/opencode")
	if err != nil {
		t.Fatal(err)
	}
	claude := commands["claude-agent"]
	expected := filepath.Join(os.Getenv("HOME"), ".local", "bin", "claude")
	if len(claude) != 3 || claude[0] != "curl -fsSL https://claude.ai/install.sh | bash" || claude[1] != onboardingShellQuote(expected)+" auth login" || !strings.Contains(claude[2], "OPENCODE_CLAUDE_PATH="+onboardingShellQuote(expected)) {
		t.Fatalf("missing Claude instructions = %#v", claude)
	}
}

func TestOpenCodeStartupPasswordNeverReachesLogs(t *testing.T) {
	for _, line := range []string{"server password fixture-secret", "\x1b[2mserver password\x1b[0m fixture-secret", "INFO Server Password: fixture-secret"} {
		if !shouldSuppressOpenCodeServerLogLine(line) {
			t.Fatal("server password line would be retained")
		}
	}
	if shouldSuppressOpenCodeServerLogLine("server listening on http://127.0.0.1:1234") {
		t.Fatal("ordinary startup status was hidden")
	}
}

func TestOnboardingDoesNotTreatBundledFallbackAsUserInstallation(t *testing.T) {
	if !onboardingBundledRuntime("/Applications/Glowbom.app/Contents/MacOS/opencode") {
		t.Fatal("packaged fallback was treated as a user installation")
	}
	for _, path := range []string{"/Users/test/.opencode/bin/opencode", "/opt/homebrew/bin/opencode"} {
		if onboardingBundledRuntime(path) {
			t.Fatalf("user runtime hidden: %s", path)
		}
	}
}

func TestOnboardingOpenCodeAccountRequiresActiveCredentialAndMatchingModels(t *testing.T) {
	for _, test := range []struct {
		name, integrations, models, expected string
	}{
		{"free catalog", `[{"id":"opencode","connections":[]}]`, `[{"providerID":"opencode","enabled":true}]`, "not_connected"},
		{"Console credential", `[{"id":"opencode","connections":[{"type":"credential","method":"key"}]}]`, `[{"providerID":"opencode","enabled":true}]`, "connected"},
		{"Go account", `[{"id":"opencode-go","connections":[{"type":"credential","method":"oauth"}]}]`, `[{"providerID":"opencode-go","enabled":true}]`, "connected"},
		{"wrong provider models", `[{"id":"opencode-go","connections":[{"type":"credential","method":"key"}]}]`, `[{"providerID":"opencode","enabled":true}]`, "needs_attention"},
		{"disabled model", `[{"id":"opencode","connections":[{"type":"credential","method":"key"}]}]`, `[{"providerID":"opencode","enabled":false}]`, "needs_attention"},
		{"deprecated model", `[{"id":"opencode","connections":[{"type":"credential","method":"key"}]}]`, `[{"providerID":"opencode","enabled":true,"status":"deprecated"}]`, "needs_attention"},
		{"stale credential", `[{"id":"opencode","connections":[{"type":"credential","method":"key","status":{"status":"needs_auth","message":"private-detail"}}]}]`, `[{"providerID":"opencode","enabled":true}]`, "needs_attention"},
		{"inactive saved account", `[{"id":"opencode","connections":[{"type":"env"},{"type":"credential","method":"key"}]}]`, `[{"providerID":"opencode","enabled":true}]`, "needs_attention"},
		{"working Go after stale Console", `[{"id":"opencode","connections":[{"type":"credential","method":"key","status":{"status":"needs_auth"}}]},{"id":"opencode-go","connections":[{"type":"credential","method":"key"}]}]`, `[{"providerID":"opencode-go","enabled":true}]`, "connected"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var integrations []onboardingIntegration
			var models []onboardingModel
			if err := json.Unmarshal([]byte(test.integrations), &integrations); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(test.models), &models); err != nil {
				t.Fatal(err)
			}
			status := newOnboardingSetupStatus()
			applyOnboardingConnections(&status, integrations, models, false)
			provider := status.Providers["opencode"]
			if provider.Status != test.expected || provider.ModelsAvailable != (test.expected == "connected") {
				t.Fatalf("OpenCode account = %+v, want %s", provider, test.expected)
			}
			encoded, _ := json.Marshal(status)
			if strings.Contains(string(encoded), "private-detail") {
				t.Fatal("account error exposed private details")
			}
		})
	}
}

func TestOnboardingOpenCodeAccountCommandUsesProviderPicker(t *testing.T) {
	commands, err := onboardingLoginCommands("/fixture/opencode")
	if err != nil {
		t.Fatal(err)
	}
	account := commands["opencode"]
	if len(account) != 1 || !strings.HasSuffix(account[0], "'/fixture/opencode' --standalone auth login") {
		t.Fatalf("OpenCode account should use the provider picker: %#v", account)
	}
	if strings.Contains(onboardingOpenCodeInstall, "--version") {
		t.Fatal("installer pinned an old release instead of validating the installed version")
	}
}
