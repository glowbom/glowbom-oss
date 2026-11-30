package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/glowbom/glowbom-oss/cli/opencodecompat"
)

const onboardingOpenCodeInstall = "curl -fsSL https://opencode.ai/v2/install | bash"

var onboardingFindDesktopRuntime = opencodecompat.FindDesktopSetupRuntime
var onboardingResolveRuntime = opencodecompat.Resolve
var onboardingCheckTerminal = checkOnboardingTerminal

type onboardingRuntimeStatus struct {
	Status         string                   `json:"status"`
	Version        string                   `json:"version,omitempty"`
	Executable     string                   `json:"executable,omitempty"`
	Message        string                   `json:"message"`
	InstallCommand string                   `json:"installCommand"`
	Terminal       onboardingTerminalStatus `json:"terminal"`
}

type onboardingProviderStatus struct {
	Status          string   `json:"status"`
	Message         string   `json:"message"`
	Commands        []string `json:"commands"`
	ModelsAvailable bool     `json:"modelsAvailable"`
}

type onboardingSetupStatus struct {
	MinimumVersion string                              `json:"minimumVersion"`
	Runtime        onboardingRuntimeStatus             `json:"runtime"`
	Providers      map[string]onboardingProviderStatus `json:"providers"`
	CheckedAt      string                              `json:"checkedAt"`
}

type onboardingIntegration struct {
	ID          string `json:"id"`
	Connections []struct {
		Type   string `json:"type"`
		Method string `json:"method"`
		Status *struct {
			Status string `json:"status"`
		} `json:"status"`
	} `json:"connections"`
}

type onboardingModel struct {
	ProviderID string `json:"providerID"`
	Enabled    bool   `json:"enabled"`
	Status     string `json:"status"`
}

func newOnboardingSetupStatus() onboardingSetupStatus {
	status := onboardingSetupStatus{
		MinimumVersion: opencodecompat.DesktopMinimumVersion,
		Runtime:        onboardingRuntimeStatus{Status: "missing", Message: "Install OpenCode, then check again.", InstallCommand: onboardingOpenCodeInstall, Terminal: newOnboardingTerminalStatus()},
		Providers:      map[string]onboardingProviderStatus{}, CheckedAt: time.Now().UTC().Format(time.RFC3339),
	}
	for _, id := range []string{"openai", "claude-agent", "xai", "opencode"} {
		status.Providers[id] = onboardingProviderStatus{Status: "unknown", Message: "Set up OpenCode first.", Commands: []string{}}
	}
	return status
}

func ownedOnboardingRuntime() (opencodecompat.Runtime, bool) {
	desktopOpenCodeProcess.Lock()
	defer desktopOpenCodeProcess.Unlock()
	return desktopOpenCodeProcess.runtime, desktopOpenCodeProcess.process != nil
}

func readOnboardingSetupStatus(ctx context.Context, chat *chatService) onboardingSetupStatus {
	status := newOnboardingSetupStatus()
	if os.Getenv("GLOWBOM_DESKTOP") != "1" || strings.TrimSpace(os.Getenv("OPENCODE_URL")) != "" {
		status.Runtime.Status = "external"
		status.Runtime.Message = "Manage this OpenCode connection in its existing setup. Guided setup is available in Glowbom Desktop."
		return status
	}
	selected, selectedErr := onboardingResolveRuntime(ctx)
	candidate, terminal, candidateErr := findOnboardingSetupRuntime(ctx)
	if candidateErr != nil {
		status.Runtime.Terminal = terminal
		if candidate.Version == "" && selectedErr == nil && !onboardingBundledRuntime(selected.Executable) {
			candidate = selected
		}
		if candidate.Version != "" && !onboardingBundledRuntime(candidate.Executable) {
			status.Runtime.Status, status.Runtime.Version, status.Runtime.Executable = "outdated", candidate.Version, candidate.Executable
			status.Runtime.Message = "OpenCode " + candidate.Version + " is installed. Update to OpenCode " + status.MinimumVersion + " or a newer OpenCode 2 release, then check again."
			if candidate.Protocol != "v1" && (candidate.Protocol != "v2" || strings.Contains(candidate.Version, "-")) {
				status.Runtime.Status = "error"
				status.Runtime.Message = "OpenCode " + candidate.Version + " is installed but is not supported by this setup. Use OpenCode " + status.MinimumVersion + " or a newer stable OpenCode 2 release."
			}
		} else if terminal.Status == "error" {
			status.Runtime.Status, status.Runtime.Message = "error", terminal.Message
		}
		return status
	}
	status.Runtime.Version, status.Runtime.Executable = candidate.Version, candidate.Executable
	status.Runtime.Status = "activation_required"
	status.Runtime.Message = "OpenCode is installed. Choose Continue to connect it to Glowbom."
	if strings.TrimSpace(os.Getenv("GLOWBOM_OPENCODE_BIN")) != "" || strings.TrimSpace(os.Getenv("GLOWBOM_OPENCODE_VERSION")) != "" {
		status.Runtime.Status = "error"
		status.Runtime.Message = "OpenCode is configured by the launch environment. Change that setting before using guided setup."
		return status
	}
	status.Runtime.Terminal = onboardingCheckTerminal(ctx, candidate)
	active, owned := ownedOnboardingRuntime()
	if selectedErr != nil || !owned || !onboardingActiveRuntimeMatches(active, selected, candidate) {
		return status
	}
	var info struct {
		Version string `json:"version"`
	}
	if onboardingNativeJSON(ctx, chat, "/api/info", &info) != nil || info.Version != active.Version {
		status.Runtime.Message = "OpenCode is installed but is not ready in Glowbom. Choose Continue to try again."
		return status
	}
	status.Runtime.Status, status.Runtime.Version, status.Runtime.Executable = "ready", active.Version, active.Executable
	status.Runtime.Message = "OpenCode " + active.Version + " is ready in Glowbom."
	commands, err := onboardingLoginCommands(active.Executable)
	if err != nil {
		status.Runtime.Status, status.Runtime.Message = "error", err.Error()
		return status
	}
	for id, provider := range status.Providers {
		provider.Commands = commands[id]
		provider.Message = "We could not check this account. Choose Check again."
		status.Providers[id] = provider
	}
	var integrations struct {
		Data []onboardingIntegration `json:"data"`
	}
	var models struct {
		Data []onboardingModel `json:"data"`
	}
	if onboardingNativeJSON(ctx, chat, "/api/integration", &integrations) != nil || integrations.Data == nil || onboardingNativeJSON(ctx, chat, "/api/model", &models) != nil || models.Data == nil {
		return status
	}
	claudeSignedIn, claudeProblem, claudeUpdate := onboardingClaudeReadiness(ctx)
	applyOnboardingConnections(&status, integrations.Data, models.Data, claudeSignedIn)
	if claudeProblem != "" {
		provider := status.Providers["claude-agent"]
		provider.Status, provider.Message = "needs_attention", claudeProblem
		if claudeUpdate {
			if binary, err := onboardingClaudeExecutable(); err == nil {
				provider.Commands = append([]string{onboardingShellQuote(binary) + " update"}, provider.Commands...)
			}
		}
		status.Providers["claude-agent"] = provider
	}
	return status
}

func findOnboardingSetupRuntime(ctx context.Context) (opencodecompat.Runtime, onboardingTerminalStatus, error) {
	candidate, err := onboardingFindDesktopRuntime(ctx)
	terminal := newOnboardingTerminalStatus()
	if err == nil || strings.TrimSpace(os.Getenv("GLOWBOM_OPENCODE_BIN")) != "" || strings.TrimSpace(os.Getenv("GLOWBOM_OPENCODE_VERSION")) != "" {
		return candidate, terminal, err
	}
	// A login shell can find a user installation that Finder's PATH does not.
	terminal = onboardingCheckTerminal(ctx, candidate)
	if terminal.Version == "" || onboardingBundledRuntime(terminal.Executable) || (terminal.Status != "ready" && terminal.Status != "outdated" && terminal.Status != "different_runtime") {
		return candidate, terminal, err
	}
	found, detectErr := opencodecompat.Detect(ctx, terminal.Executable)
	if detectErr == nil && opencodecompat.SupportsDesktopSetup(found.Version) {
		return found, terminal, nil
	}
	if candidate.Version == "" && found.Version != "" {
		candidate = found
	}
	return candidate, terminal, err
}

func onboardingActiveRuntimeMatches(active, selected, candidate opencodecompat.Runtime) bool {
	return opencodecompat.SupportsDesktopSetup(active.Version) &&
		active.Executable == selected.Executable && active.Version == selected.Version &&
		active.Executable == candidate.Executable && active.Version == candidate.Version
}

func onboardingBundledRuntime(executable string) bool {
	return strings.Contains(filepath.ToSlash(executable), ".app/Contents/MacOS/")
}

// Only public connection metadata is decoded. Credential values and upstream
// errors never enter the response, logs, or copied commands.
func applyOnboardingConnections(status *onboardingSetupStatus, integrations []onboardingIntegration, models []onboardingModel, claudeSignedIn bool) {
	for id, provider := range status.Providers {
		if id == "opencode" {
			status.Providers[id] = onboardingOpenCodeAccountStatus(provider, integrations, models)
			continue
		}
		provider.Status, provider.Message = "not_connected", "No subscription connection was found. Follow the steps, then check again, or skip this account."
		for _, integration := range integrations {
			if integration.ID != id || len(integration.Connections) == 0 {
				continue
			}
			// OpenCode orders its active connection first. A saved inactive account
			// must not override the account that this runtime will actually use.
			connection := integration.Connections[0]
			if connection.Status != nil {
				provider.Status, provider.Message = "needs_attention", "OpenCode says this connection needs sign-in. Follow the steps, then check again."
				break
			}
			method := "oauth"
			if id == "claude-agent" {
				method = "external"
			}
			if connection.Type != "credential" || connection.Method != method {
				provider.Status, provider.Message = "needs_attention", "An API or environment connection is available. Subscription sign-in has not been confirmed. You can keep that connection and skip this step."
				break
			}
			if id == "claude-agent" && !claudeSignedIn {
				provider.Status, provider.Message = "needs_attention", "Claude Code is missing or not signed in. Complete its sign-in, then check again."
				break
			}
			for _, model := range models {
				if model.ProviderID == id && model.Enabled && model.Status != "deprecated" {
					provider.ModelsAvailable = true
					break
				}
			}
			if provider.ModelsAvailable {
				provider.Status, provider.Message = "connected", "Your sign-in is saved and models are available. Your first request will check account access. Your plan's limits apply."
			} else {
				provider.Status, provider.Message = "needs_attention", "Your connection is saved, but models are not available yet. Choose Check again, or skip for now."
			}
			break
		}
		status.Providers[id] = provider
	}
}

func onboardingOpenCodeAccountStatus(provider onboardingProviderStatus, integrations []onboardingIntegration, models []onboardingModel) onboardingProviderStatus {
	provider.Status, provider.Message = "not_connected", "Connect OpenCode Console or Go, then check again. You can also skip this account."
	provider.ModelsAvailable = false
	for _, integration := range integrations {
		if (integration.ID != "opencode" && integration.ID != "opencode-go") || len(integration.Connections) == 0 {
			continue
		}
		connection := integration.Connections[0]
		if connection.Status != nil || connection.Type != "credential" || (connection.Method != "key" && connection.Method != "oauth") {
			provider.Status, provider.Message = "needs_attention", "OpenCode has a connection, but its account access is not confirmed. Follow the sign-in steps, then check again."
			continue
		}
		for _, model := range models {
			if model.ProviderID == integration.ID && model.Enabled && model.Status != "deprecated" {
				provider.Status, provider.ModelsAvailable = "connected", true
				provider.Message = "Your OpenCode connection is saved and models are available. Your first request will check access. Your plan or usage charges apply."
				return provider
			}
		}
		provider.Status, provider.Message = "needs_attention", "Your OpenCode connection is saved, but models are not available yet. Check again, or skip for now."
	}
	return provider
}

func onboardingClaudeExecutable() (string, error) {
	if configured := strings.TrimSpace(os.Getenv("OPENCODE_CLAUDE_PATH")); configured != "" {
		return exec.LookPath(configured)
	}
	return claudeCodeExecutable()
}

var onboardingClaudeVersion = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:\s|$)`)

func onboardingClaudeVersionSupported(output string) bool {
	match := onboardingClaudeVersion.FindStringSubmatch(strings.TrimSpace(output))
	if len(match) != 4 || match[1] != "2" {
		return false
	}
	minor, _ := strconv.Atoi(match[2])
	patch, _ := strconv.Atoi(match[3])
	return minor > 1 || minor == 1 && patch >= 248
}

func onboardingClaudeReadiness(ctx context.Context) (bool, string, bool) {
	binary, err := onboardingClaudeExecutable()
	if err != nil {
		return false, "Install Claude Code with the first command. Then sign in and connect it to OpenCode with the next commands.", false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	version := exec.CommandContext(ctx, binary, "--version")
	version.WaitDelay = time.Second
	output, err := version.Output()
	if err != nil || !onboardingClaudeVersionSupported(string(output)) {
		return false, "Update Claude Code to version 2.1.248 or newer, then sign in and check again.", true
	}
	command := exec.CommandContext(ctx, binary, "auth", "status", "--json")
	command.WaitDelay = time.Second
	var outputBuffer bytes.Buffer
	command.Stdout, command.Stderr = &outputBuffer, io.Discard
	err = command.Run()
	var auth struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if json.Unmarshal(outputBuffer.Bytes(), &auth) != nil || err != nil || !auth.LoggedIn {
		return false, "Sign in to Claude Code, then connect Claude Agent and check again.", false
	}
	if auth.AuthMethod != "claude.ai" && auth.AuthMethod != "oauth_token" {
		return false, "Claude Code is using an API or other account connection. Subscription sign-in has not been confirmed. You can keep that connection and skip this step.", false
	}
	return true, "", false
}

func onboardingShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func onboardingLoginCommands(executable string) (map[string][]string, error) {
	paths, err := userOpenCodeRuntimePaths()
	if err != nil {
		return nil, errors.New("Could not locate your OpenCode settings. Restart Glowbom and try again.")
	}
	// Standalone prevents a newer CLI from silently using an older background
	// service. Both processes use these same user-owned configuration and data paths.
	prefix := "env -u OPENCODE_PASSWORD -u OPENCODE_SERVER_PASSWORD -u OPENCODE_CONFIG_CONTENT"
	assignments := ""
	for _, key := range []string{"OPENCODE_DB", "OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			assignments += " " + key + "=" + onboardingShellQuote(value)
		} else {
			prefix += " -u " + key
		}
	}
	prefix += assignments
	prefix += " XDG_DATA_HOME=" + onboardingShellQuote(paths.DataHome) + " XDG_STATE_HOME=" + onboardingShellQuote(paths.StateHome) + " XDG_CONFIG_HOME=" + onboardingShellQuote(paths.ConfigHome)
	claude, claudeErr := onboardingClaudeExecutable()
	if claudeErr != nil {
		if home, err := os.UserHomeDir(); err == nil {
			claude = filepath.Join(home, ".local", "bin", "claude")
		} else {
			return nil, errors.New("Could not locate your Claude Code installation folder.")
		}
	}
	prefix += " OPENCODE_CLAUDE_PATH=" + onboardingShellQuote(claude)
	prefix += " OPENCODE_DISABLE_AUTOUPDATE=true " + onboardingShellQuote(executable) + " --standalone auth login "
	claudeCommands := []string{onboardingShellQuote(claude) + " auth login", prefix + "claude-agent --method claude-login"}
	if claudeErr != nil {
		claudeCommands = append([]string{"curl -fsSL https://claude.ai/install.sh | bash"}, claudeCommands...)
	}
	return map[string][]string{
		"openai":       {prefix + "openai --method chatgpt-token-sharing"},
		"claude-agent": claudeCommands,
		"xai":          {prefix + "xai --method device"},
		"opencode":     {strings.TrimSpace(prefix)},
	}, nil
}

func onboardingNativeJSON(ctx context.Context, chat *chatService, path string, result any) error {
	endpoint, err := url.Parse(strings.TrimRight(chat.serverURL, "/") + path)
	if err != nil {
		return err
	}
	if path != "/api/info" {
		query := endpoint.Query()
		query.Set("location[directory]", chat.directory)
		endpoint.RawQuery = query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return err
	}
	applyOpenCodeServerAuthorization(request)
	client := *chat.client
	if transport, ok := client.Transport.(*openCodeTransport); ok {
		client.Transport = transport.base
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("Could not read OpenCode status.")
	}
	return json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(result)
}

func onboardingSetupHandler(chat *chatService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		problem := func(code int, message string) { w.WriteHeader(code); writeJSON(w, map[string]string{"error": message}) }
		if token := glowbomServerToken(); token == "" || !hasValidGlowbomServerToken(r, token) {
			problem(http.StatusUnauthorized, "Local authentication required. Reopen Glowbom and try again.")
			return
		}
		statusOnly := r.URL.Path == "/settings/onboarding/status"
		if statusOnly && r.Method != http.MethodGet || !statusOnly && r.Method != http.MethodPost {
			problem(http.StatusMethodNotAllowed, "Use GET for status and POST for setup checks.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		defer cancel()
		if !statusOnly {
			if err := activateOnboardingRuntime(ctx, chat, r.URL.Path == "/settings/onboarding/runtime"); err != nil {
				problem(http.StatusConflict, err.Error())
				return
			}
		}
		writeJSON(w, readOnboardingSetupStatus(ctx, chat))
	}
}

func activateOnboardingRuntime(ctx context.Context, chat *chatService, choose bool) error {
	if os.Getenv("GLOWBOM_DESKTOP") != "1" || strings.TrimSpace(os.Getenv("OPENCODE_URL")) != "" {
		return errors.New("Manage this runtime in its existing OpenCode setup.")
	}
	if !openCodeRuntimeRequests.TryLock() {
		return errors.New("Wait for your current chat or build to finish, then check again.")
	}
	defer openCodeRuntimeRequests.Unlock()
	openCodeServerPrepMu.Lock()
	defer openCodeServerPrepMu.Unlock()
	value, err := opencodecompat.Resolve(ctx)
	if choose {
		value, _, err = findOnboardingSetupRuntime(ctx)
	}
	if err != nil || !opencodecompat.SupportsDesktopSetup(value.Version) {
		// Check again before installation is a read-only discovery, not an install.
		if !choose {
			return nil
		}
		return errors.New("Install OpenCode 2.2.4 or a newer OpenCode 2 release, then check again.")
	}
	running, probeErr := probeOpenCodeServer(chat.serverURL)
	if probeErr != nil {
		return errors.New("Could not check the running OpenCode service. Restart Glowbom, then try again.")
	}
	_, owned := ownedOnboardingRuntime()
	if running {
		if !owned {
			return errors.New("This OpenCode service was started outside this Glowbom session. Restart Glowbom before choosing another runtime.")
		}
		var statuses map[string]struct {
			Type string `json:"type"`
		}
		if chat.json(ctx, http.MethodGet, "/session/status", nil, &statuses) != nil || statuses == nil {
			return errors.New("Could not confirm OpenCode is idle. Finish your current work and try again.")
		}
		for _, status := range statuses {
			if status.Type != "idle" {
				return errors.New("Wait for your current chat or build to finish, then check again.")
			}
		}
	}
	if choose {
		if err := opencodecompat.SaveDesktopRuntime(value); err != nil {
			return errors.New("Could not save this OpenCode choice. Check launch settings and try again.")
		}
	}
	// The terminal login uses a separate private OpenCode process. Restarting this
	// owned, idle process loads its fresh database credentials and provider caches.
	if err := restartOpenCodeServer("", "", "", "", "", "", "", "", "opencode-config"); err != nil {
		return errors.New("OpenCode could not start. Your sign-ins remain saved. Choose Continue to try again.")
	}
	return nil
}
