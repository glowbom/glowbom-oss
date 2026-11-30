package opencodecompat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const DesktopMinimumVersion = "2.2.4"

// Desktop keeps its explicit setup choice separate from the open CLI's preference.
func desktopSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "glowbom", "desktop-opencode-runtime.json"), nil
}

func DesktopRuntime() (string, error) {
	path, err := desktopSettingsPath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("Could not read the Desktop OpenCode choice.")
	}
	var value struct {
		Executable string `json:"executable"`
	}
	if json.Unmarshal(data, &value) != nil || !filepath.IsAbs(value.Executable) {
		return "", errors.New("The Desktop OpenCode choice is invalid. Choose OpenCode again.")
	}
	return value.Executable, nil
}

func clearDesktopRuntime() error {
	path, err := desktopSettingsPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("Could not clear the Desktop OpenCode choice. Choose the version again.")
	}
	return nil
}

func SaveDesktopRuntime(value Runtime) error {
	if os.Getenv("GLOWBOM_DESKTOP") != "1" {
		return errors.New("Choose this runtime from Glowbom Desktop.")
	}
	if strings.TrimSpace(os.Getenv("GLOWBOM_OPENCODE_BIN")) != "" || strings.TrimSpace(os.Getenv("GLOWBOM_OPENCODE_VERSION")) != "" {
		return errors.New("OpenCode is configured by the launch environment. Change that setting before using guided setup.")
	}
	if !filepath.IsAbs(value.Executable) || !SupportsDesktopSetup(value.Version) {
		return errors.New("Install OpenCode 2.2.4 or a newer OpenCode 2 release first.")
	}
	path, err := desktopSettingsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".desktop-opencode-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(struct {
		Executable string `json:"executable"`
	}{value.Executable})
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func SupportsDesktopSetup(version string) bool {
	// Preview releases and unknown future major protocols need separate validation.
	parts := strings.Split(version, ".")
	if len(parts) != 3 || parts[0] != "2" {
		return false
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil || minor < 0 {
		return false
	}
	patch, err := strconv.Atoi(parts[2])
	return err == nil && patch >= 0 && (minor > 2 || minor == 2 && patch >= 4)
}

// FindDesktopSetupRuntime searches past the packaged fallback and older installs.
// If no supported version exists, return a detected user installation with an
// error so setup can distinguish an update from a missing installation.
func FindDesktopSetupRuntime(ctx context.Context) (Runtime, error) {
	var paths []string
	if configured := strings.TrimSpace(os.Getenv("GLOWBOM_OPENCODE_BIN")); configured != "" {
		return Resolve(ctx)
	}
	if selected, err := DesktopRuntime(); err == nil && selected != "" {
		paths = append(paths, selected)
	}
	dirs := filepath.SplitList(os.Getenv("PATH"))
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".opencode", "bin"), filepath.Join(home, ".local", "bin"), filepath.Join(home, ".local", "share", "mise", "installs", "opencode", "latest"))
	}
	names := []string{"opencode", "opencode2"}
	if runtime.GOOS == "windows" {
		names = []string{"opencode.exe", "opencode2.exe"}
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for _, name := range names {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	return findDesktopSetupRuntimePaths(ctx, paths)
}

func findDesktopSetupRuntimePaths(ctx context.Context, paths []string) (Runtime, error) {
	seen := map[string]bool{}
	var installed Runtime
	for _, path := range paths {
		if ctx.Err() != nil {
			return Runtime{}, ctx.Err()
		}
		if !filepath.IsAbs(path) {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		}
		if seen[path] || strings.Contains(filepath.ToSlash(path), ".app/Contents/MacOS/") || updatingMiseWrapper(path) {
			continue
		}
		seen[path] = true
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || (runtime.GOOS != "windows" && info.Mode()&0111 == 0) {
			continue
		}
		value, err := Detect(ctx, path)
		if err == nil && value.Protocol == "v2" && SupportsDesktopSetup(value.Version) {
			return value, nil
		}
		if installed.Executable == "" && value.Version != "" {
			installed = value
		}
	}
	return installed, errors.New("Install OpenCode 2.2.4 or a newer OpenCode 2 release, then check again.")
}
