package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/glowbom/glowbom-oss/cli/opencodecompat"
)

type onboardingTerminalStatus struct {
	Status        string `json:"status"`
	Message       string `json:"message"`
	CheckCommand  string `json:"checkCommand"`
	Shell         string `json:"shell,omitempty"`
	Version       string `json:"version,omitempty"`
	Executable    string `json:"executable,omitempty"`
	RepairCommand string `json:"repairCommand,omitempty"`
}

func newOnboardingTerminalStatus() onboardingTerminalStatus {
	return onboardingTerminalStatus{Status: "unknown", Message: "Install OpenCode to check Terminal access.", CheckCommand: "opencode --version"}
}

const onboardingTerminalPathMarker = "GLOWBOM_OPENCODE_PATH:"
const onboardingTerminalVersionStart = "GLOWBOM_OPENCODE_VERSION_BEGIN"
const onboardingTerminalVersionEnd = "GLOWBOM_OPENCODE_VERSION_END:"

var onboardingTerminalVersion = regexp.MustCompile(`(?mi)^\s*(?:OpenCode\s+)?v?(\d+\.\d+\.\d+(?:-[a-zA-Z0-9.-]+)?)\s*$`)

// Probe a new shell with its own startup files. Desktop adds private directories
// to PATH, so inheriting its PATH would hide the failure seen in a new Terminal.
func checkOnboardingTerminal(ctx context.Context, selected opencodecompat.Runtime) onboardingTerminalStatus {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" && runtime.GOOS == "darwin" {
		shell = "/bin/zsh"
	}
	return probeOnboardingTerminal(ctx, selected, shell, os.Environ(), onboardingTerminalBasePath(runtime.GOOS))
}

func onboardingTerminalBasePath(platform string) string {
	if platform == "darwin" {
		return "/usr/bin:/bin:/usr/sbin:/sbin"
	}
	return "/usr/local/bin:/usr/bin:/bin:/usr/local/sbin:/usr/sbin:/sbin"
}

func onboardingTerminalShellSupported(shell string) bool {
	if !filepath.IsAbs(shell) {
		return false
	}
	switch filepath.Base(shell) {
	case "zsh", "bash", "sh", "dash", "ksh":
		return true
	default:
		return false
	}
}

func probeOnboardingTerminal(ctx context.Context, selected opencodecompat.Runtime, shell string, env []string, basePath string) onboardingTerminalStatus {
	status := newOnboardingTerminalStatus()
	status.Shell = filepath.Base(shell)
	if !onboardingTerminalShellSupported(shell) {
		status.Status = "unsupported"
		status.Message = "Open Terminal and run opencode --version. This shell cannot be checked automatically yet."
		return status
	}
	status.RepairCommand = onboardingTerminalRepairCommand(shell, onboardingTerminalRepairExecutable(selected.Executable))
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	env = setEnvValue(env, "PATH", basePath)
	env = setEnvValue(env, "OPENCODE_DISABLE_AUTOUPDATE", "true")
	lookup := "glowbom_opencode_path=$(command -v opencode 2>/dev/null) || exit 127\nprintf '\\n" + onboardingTerminalPathMarker + "%s\\n' \"$glowbom_opencode_path\""
	output, err := runOnboardingTerminalCommand(ctx, shell, env, lookup)
	if err != nil {
		status.Status, status.Message = "missing", "OpenCode is installed, but a new Terminal cannot find the opencode command. Add it to Terminal, then check again."
		if ctx.Err() != nil {
			status.Status, status.Message = "error", "The Terminal check took too long. Open a new Terminal, then try again."
		} else if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 127 {
			status.Status, status.Message = "error", "Could not check your Terminal. Run opencode --version in a new Terminal, then try again."
		}
		return status
	}
	path := onboardingTerminalMarkerValue(output, onboardingTerminalPathMarker)
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n\x00") {
		status.Status, status.Message = "error", "Terminal uses an OpenCode alias or function. Remove that override, then check again."
		status.RepairCommand = ""
		return status
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	status.Executable = path
	// A version check must not trigger a wrapper that installs or changes software.
	if onboardingTerminalUpdatingWrapper(path) {
		status.Status, status.Message = "different_runtime", "Terminal found an OpenCode launcher that can change your installation. Add the installed OpenCode to Terminal, then check again."
		return status
	}
	script := "printf '\\n" + onboardingTerminalVersionStart + "\\n'\nopencode --version\nglowbom_opencode_exit=$?\nprintf '\\n" + onboardingTerminalVersionEnd + "%s\\n' \"$glowbom_opencode_exit\"\nexit \"$glowbom_opencode_exit\""
	output, err = runOnboardingTerminalCommand(ctx, shell, env, script)
	if err != nil {
		status.Status, status.Message = "error", "Terminal found OpenCode, but opencode --version did not finish successfully. Run that command in a new Terminal, then check again."
		return status
	}
	start := strings.LastIndex(output, onboardingTerminalVersionStart+"\n")
	end := strings.LastIndex(output, "\n"+onboardingTerminalVersionEnd)
	if start < 0 || end <= start || onboardingTerminalMarkerValue(output, onboardingTerminalVersionEnd) != "0" {
		status.Status, status.Message = "error", "Could not read the OpenCode version from Terminal. Run opencode --version, then check again."
		return status
	}
	version := onboardingTerminalVersion.FindStringSubmatch(output[start+len(onboardingTerminalVersionStart)+1 : end])
	if len(version) != 2 {
		status.Status, status.Message = "error", "Terminal did not report an OpenCode version. Run opencode --version, then check again."
		return status
	}
	status.Version = version[1]
	if !opencodecompat.SupportsDesktopSetup(status.Version) {
		status.Status, status.Message = "outdated", "Terminal is using an older or unsupported OpenCode. Add the selected installation to Terminal, then check again."
		return status
	}
	selectedPath := selected.Executable
	if resolved, err := filepath.EvalSymlinks(selectedPath); err == nil {
		selectedPath = resolved
	}
	if filepath.Clean(path) != filepath.Clean(selectedPath) || status.Version != selected.Version {
		status.Status, status.Message = "different_runtime", "Terminal is using a different OpenCode installation. Add the selected installation to Terminal, then check again."
		return status
	}
	status.Status, status.Message, status.RepairCommand = "ready", "The opencode command works in a new Terminal.", ""
	return status
}

func onboardingTerminalMarkerValue(output, marker string) string {
	index := strings.LastIndex(output, "\n"+marker)
	if index < 0 {
		return ""
	}
	line := strings.SplitN(output[index+len(marker)+1:], "\n", 2)[0]
	return strings.TrimSpace(line)
}

func onboardingTerminalUpdatingWrapper(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	data, _ := io.ReadAll(io.LimitReader(file, 8192))
	return strings.HasPrefix(string(data), "#!") && strings.Contains(string(data), "mise use -g")
}

// Prefer a stable launcher link over a versioned Homebrew or package directory.
func onboardingTerminalRepairExecutable(executable string) string {
	selected, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return executable
	}
	directories := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		directories = append([]string{filepath.Join(home, ".opencode", "bin"), filepath.Join(home, ".local", "bin"), filepath.Join(home, ".bun", "bin")}, directories...)
	}
	for _, directory := range directories {
		candidate := filepath.Join(directory, "opencode")
		if path, err := filepath.EvalSymlinks(candidate); err == nil && path == selected {
			return candidate
		}
	}
	return executable
}

// Shell startup text can contain private information. Keep a bounded tail for
// parsing and return only known status messages, the executable, and its version.
type onboardingTerminalOutput struct{ tail []byte }

func (output *onboardingTerminalOutput) Write(value []byte) (int, error) {
	const limit = 16 << 10
	count := len(value)
	if len(value) >= limit {
		output.tail = append(output.tail[:0], value[len(value)-limit:]...)
	} else {
		if extra := len(output.tail) + len(value) - limit; extra > 0 {
			output.tail = output.tail[extra:]
		}
		output.tail = append(output.tail, value...)
	}
	return count, nil
}

func runOnboardingTerminalCommand(ctx context.Context, shell string, env []string, script string) (string, error) {
	command := exec.CommandContext(ctx, shell, "-lic", script)
	command.Env, command.Stderr = env, io.Discard
	// A project can select a different version through its shell hooks. Match
	// Terminal's ordinary home-directory start instead of Desktop's working folder.
	if home, err := os.UserHomeDir(); err == nil {
		command.Dir = home
	}
	configureCursorCancellation(command)
	command.WaitDelay = time.Second
	output := &onboardingTerminalOutput{}
	command.Stdout = output
	err := command.Run()
	return string(output.tail), err
}

// This is displayed for the user to copy and run. Checking setup never writes a
// shell profile. Quoting treats directory names as data, including shell syntax.
func onboardingTerminalRepairCommand(shell, executable string) string {
	if !onboardingTerminalShellSupported(shell) || !filepath.IsAbs(executable) || strings.ContainsAny(executable, "\r\n\x00") || filepath.Base(executable) != "opencode" {
		return ""
	}
	directory := onboardingShellQuote(filepath.Dir(executable))
	line := onboardingShellQuote("export PATH=" + directory + ":\"$PATH\"")
	var target string
	switch filepath.Base(shell) {
	case "zsh":
		target = "glowbom_shell_file=\"${ZDOTDIR:-$HOME}/.zshrc\""
	case "bash":
		// Login shells select the first existing profile. The interactive profile
		// also covers Linux terminals that start a non-login bash session.
		target = "glowbom_shell_file=\"$HOME/.bash_profile\"\nfor glowbom_profile in \"$HOME/.bash_profile\" \"$HOME/.bash_login\" \"$HOME/.profile\"; do\n  if [ -f \"$glowbom_profile\" ]; then glowbom_shell_file=\"$glowbom_profile\"; break; fi\ndone"
	default:
		target = "glowbom_shell_file=\"$HOME/.profile\""
	}
	appendLine := "grep -Fqx -- \"$glowbom_path_line\" \"$glowbom_shell_file\" 2>/dev/null || printf '\\n%s\\n' \"$glowbom_path_line\" >> \"$glowbom_shell_file\""
	command := "glowbom_path_line=" + line + "\n" + target + "\n" + appendLine
	if filepath.Base(shell) == "bash" {
		command += "\nglowbom_shell_file=\"$HOME/.bashrc\"\n" + appendLine
	}
	return command + "\nexport PATH=" + directory + ":\"$PATH\"\nopencode --version"
}
