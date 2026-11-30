package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glowbom/glowbom-oss/cli/opencodecompat"
)

func onboardingTerminalFixture(t *testing.T, version string) (opencodecompat.Runtime, string) {
	t.Helper()
	directory := t.TempDir()
	binary := filepath.Join(directory, "opencode")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n[ \"$1\" = --version ] || exit 1\nprintf '%s\\n' '"+version+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	// Use a deterministic shell that runs the supplied command without reading
	// the developer's startup files. A separate test exercises a real zsh startup.
	shell := filepath.Join(t.TempDir(), "zsh")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf '%s\\n' 'private-startup-output'\nexec /bin/sh -c \"$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return opencodecompat.Runtime{Executable: binary, Version: version, Protocol: "v2"}, shell
}

func TestOnboardingTerminalRequiresCommandInFreshShellPath(t *testing.T) {
	selected, shell := onboardingTerminalFixture(t, "2.2.4")
	env := setEnvValue(os.Environ(), "PATH", filepath.Dir(selected.Executable))
	missing := probeOnboardingTerminal(t.Context(), selected, shell, env, t.TempDir())
	if missing.Status != "missing" || missing.RepairCommand == "" {
		t.Fatalf("Desktop-only PATH was accepted: %+v", missing)
	}
	ready := probeOnboardingTerminal(t.Context(), selected, shell, env, filepath.Dir(selected.Executable))
	if ready.Status != "ready" || ready.Version != "2.2.4" || ready.RepairCommand != "" {
		t.Fatalf("Terminal command was not verified: %+v", ready)
	}
	encoded, _ := json.Marshal(ready)
	if strings.Contains(string(encoded), "private-startup-output") {
		t.Fatal("shell startup output escaped into the API")
	}
}

func TestOnboardingTerminalRejectsWrongVersionAndInstallation(t *testing.T) {
	selected, shell := onboardingTerminalFixture(t, "2.2.4")
	for _, test := range []struct{ version, status string }{
		{"1.2.0", "outdated"},
		{"2.2.3", "outdated"},
		{"2.2.4-preview.1", "outdated"},
		{"3.0.0", "outdated"},
		{"2.2.4", "different_runtime"},
	} {
		t.Run(test.version, func(t *testing.T) {
			other, _ := onboardingTerminalFixture(t, test.version)
			status := probeOnboardingTerminal(t.Context(), selected, shell, os.Environ(), filepath.Dir(other.Executable))
			if status.Status != test.status {
				t.Fatalf("Terminal = %+v, want %s", status, test.status)
			}
		})
	}
}

func TestOnboardingTerminalAcceptsOfficialV2VersionOutput(t *testing.T) {
	selected, shell := onboardingTerminalFixture(t, "2.2.4")
	script := "#!/bin/sh\n[ \"$1\" = --version ] || exit 1\nprintf 'opencode v2.2.4\\n'\n"
	if err := os.WriteFile(selected.Executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	status := probeOnboardingTerminal(t.Context(), selected, shell, os.Environ(), filepath.Dir(selected.Executable))
	if status.Status != "ready" || status.Version != "2.2.4" {
		t.Fatalf("official OpenCode 2 version output was rejected: %+v", status)
	}
}

func TestOnboardingTerminalAcceptsSymlinkToSelectedRuntime(t *testing.T) {
	selected, shell := onboardingTerminalFixture(t, "2.2.4")
	directory := t.TempDir()
	if err := os.Symlink(selected.Executable, filepath.Join(directory, "opencode")); err != nil {
		t.Fatal(err)
	}
	status := probeOnboardingTerminal(t.Context(), selected, shell, os.Environ(), directory)
	if status.Status != "ready" {
		t.Fatalf("stable launcher did not match its target: %+v", status)
	}
}

func TestOnboardingTerminalRunsVersionAndDoesNotExposeFailure(t *testing.T) {
	selected, shell := onboardingTerminalFixture(t, "2.2.4")
	script := "#!/bin/sh\nprintf '%s\\n' 'private-failure' '2.2.4'\nexit 1\n"
	if err := os.WriteFile(selected.Executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	status := probeOnboardingTerminal(t.Context(), selected, shell, os.Environ(), filepath.Dir(selected.Executable))
	encoded, _ := json.Marshal(status)
	if status.Status != "error" || strings.Contains(string(encoded), "private-failure") {
		t.Fatalf("failed command was accepted or exposed: %+v", status)
	}
}

func TestOnboardingTerminalDoesNotRunUpdatingWrapper(t *testing.T) {
	selected, shell := onboardingTerminalFixture(t, "2.2.4")
	marker := filepath.Join(t.TempDir(), "executed")
	script := "#!/bin/sh\n# mise use -g opencode\nprintf x > " + onboardingShellQuote(marker) + "\nprintf '2.2.4\\n'\n"
	if err := os.WriteFile(selected.Executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	status := probeOnboardingTerminal(t.Context(), selected, shell, os.Environ(), filepath.Dir(selected.Executable))
	if status.Status != "different_runtime" {
		t.Fatalf("updating launcher was not detected: %+v", status)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("status check executed the updating launcher")
	}
}

func TestOnboardingTerminalTimeoutDoesNotBecomeReady(t *testing.T) {
	selected, shell := onboardingTerminalFixture(t, "2.2.4")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nexec /bin/sleep 5\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	status := probeOnboardingTerminal(ctx, selected, shell, os.Environ(), filepath.Dir(selected.Executable))
	if status.Status != "error" || time.Since(start) > 2*time.Second {
		t.Fatalf("shell did not time out safely: %+v", status)
	}
}

func TestOnboardingTerminalRejectsUnsupportedShellWithoutExecution(t *testing.T) {
	selected, _ := onboardingTerminalFixture(t, "2.2.4")
	status := probeOnboardingTerminal(t.Context(), selected, "/not-installed/fish", os.Environ(), "")
	if status.Status != "unsupported" || status.RepairCommand != "" || status.CheckCommand != "opencode --version" {
		t.Fatalf("unsupported shell claimed readiness: %+v", status)
	}
}

func TestOnboardingTerminalRepairQuotesPathsAndPersistsOnce(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not available")
	}
	directory := filepath.Join(t.TempDir(), "a's $name `literal`")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(directory, "opencode")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '2.2.4\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	startup := t.TempDir()
	profile := filepath.Join(startup, ".zshrc")
	original := "# Keep existing shell settings.\n"
	if err := os.WriteFile(profile, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	command := onboardingTerminalRepairCommand(zsh, binary)
	env := setEnvValue(os.Environ(), "ZDOTDIR", startup)
	for range 2 {
		run := exec.Command(zsh, "-fc", command)
		run.Env = env
		if output, err := run.CombinedOutput(); err != nil || !strings.Contains(string(output), "2.2.4") {
			t.Fatalf("copied repair failed: %v %s", err, output)
		}
	}
	contents, err := os.ReadFile(profile)
	if err != nil || !strings.HasPrefix(string(contents), original) || strings.Count(string(contents), "export PATH=") != 1 {
		t.Fatalf("repair overwrote or duplicated profile content: %q, %v", contents, err)
	}
	selected := opencodecompat.Runtime{Executable: binary, Version: "2.2.4", Protocol: "v2"}
	status := probeOnboardingTerminal(t.Context(), selected, zsh, env, onboardingTerminalBasePath("darwin"))
	if status.Status != "ready" {
		t.Fatalf("a fresh Terminal did not load the repaired profile: %+v", status)
	}
}

func TestOnboardingTerminalOutputStaysBounded(t *testing.T) {
	output := &onboardingTerminalOutput{}
	output.Write([]byte(strings.Repeat("x", 50000)))
	output.Write([]byte("\nGLOWBOM_OPENCODE_PATH:/fixture/opencode\n"))
	if len(output.tail) > 16<<10 || onboardingTerminalMarkerValue(string(output.tail), onboardingTerminalPathMarker) != "/fixture/opencode" {
		t.Fatal("shell output was unbounded or lost the result")
	}
}

func TestOnboardingTerminalProbeStartsInHomeDirectory(t *testing.T) {
	_, shell := onboardingTerminalFixture(t, "2.2.4")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	output, err := runOnboardingTerminalCommand(t.Context(), shell, os.Environ(), "printf '\\nworking-directory:%s\\n' \"$PWD\"")
	if err != nil || onboardingTerminalMarkerValue(output, "working-directory:") != home {
		t.Fatalf("Terminal check inherited a project directory: %q, %v", output, err)
	}
}

func TestOnboardingTerminalCancellationStopsChildProcesses(t *testing.T) {
	_, shell := onboardingTerminalFixture(t, "2.2.4")
	marker := filepath.Join(t.TempDir(), "child-finished")
	script := "(/bin/sleep 0.3; printf leaked > " + onboardingShellQuote(marker) + ") & wait"
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, err := runOnboardingTerminalCommand(ctx, shell, os.Environ(), script)
	if err == nil {
		t.Fatal("timed-out shell reported success")
	}
	time.Sleep(350 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("a child command continued after the Terminal check timed out")
	}
}
