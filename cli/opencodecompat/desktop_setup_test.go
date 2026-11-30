package opencodecompat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopSetupVersionBoundary(t *testing.T) {
	for _, value := range []string{"1.18.32", "2.2.3", "2.1.99", "2.2.4-beta.1", "3.0.0", "2.2.-1", "2.2"} {
		if SupportsDesktopSetup(value) {
			t.Fatalf("unsupported version accepted: %s", value)
		}
	}
	for _, value := range []string{"2.2.4", "2.2.5", "2.3.0", "2.20.0"} {
		if !SupportsDesktopSetup(value) {
			t.Fatalf("supported version rejected: %s", value)
		}
	}
}

func TestDesktopSetupDiscoveryKeepsInstalledVersionWhenUpdateIsRequired(t *testing.T) {
	root := t.TempDir()
	bundled := fixtureBinary(t, filepath.Join(root, "Glowbom.app", "Contents", "MacOS"), "1.18.32", "")
	old := fixtureBinary(t, filepath.Join(root, "old"), "1.18.31", "")
	current := fixtureBinary(t, filepath.Join(root, "current"), "2.2.4", "--log-level <all|trace|debug|info|warn>")
	for _, test := range []struct {
		name, executable, version string
		paths                     []string
		ready                     bool
	}{
		{"old user behind bundled fallback", old, "1.18.31", []string{bundled, old}, false},
		{"supported after older user", current, "2.2.4", []string{bundled, old, current}, true},
		{"bundled only", "", "", []string{bundled}, false},
		{"missing", "", "", []string{filepath.Join(root, "missing", "opencode")}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			value, err := findDesktopSetupRuntimePaths(t.Context(), test.paths)
			if value.Executable != test.executable || value.Version != test.version || (err == nil) != test.ready {
				t.Fatalf("discovered %+v, %v; expected %s %s ready=%t", value, err, test.executable, test.version, test.ready)
			}
		})
	}
}

func TestDesktopSetupSearchAndSelectionDoNotChangeOSS(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("APPDATA", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("GLOWBOM_OPENCODE_BIN", "")
	t.Setenv("GLOWBOM_OPENCODE_VERSION", "")
	t.Setenv("GLOWBOM_DESKTOP", "1")
	bundled := fixtureBinary(t, filepath.Join(root, "Glowbom.app", "Contents", "MacOS"), "1.18.32", "")
	old := fixtureBinary(t, filepath.Join(root, "old"), "2.2.3", "--log-level <all|trace|debug|info|warn>")
	current := fixtureBinary(t, filepath.Join(root, "user"), "2.2.4", "--log-level <all|trace|debug|info|warn>")
	t.Setenv("PATH", filepath.Dir(bundled)+string(os.PathListSeparator)+filepath.Dir(old)+string(os.PathListSeparator)+filepath.Dir(current))
	value, err := FindDesktopSetupRuntime(context.Background())
	if err != nil || value.Executable != current {
		t.Fatalf("setup chose %+v, %v", value, err)
	}
	if err := SaveDesktopRuntime(value); err != nil {
		t.Fatal(err)
	}
	resolved, err := Resolve(context.Background())
	if err != nil || resolved.Executable != current {
		t.Fatalf("Desktop failed to use selected runtime: %+v, %v", resolved, err)
	}
	t.Setenv("GLOWBOM_DESKTOP", "")
	resolved, err = Resolve(context.Background())
	if err != nil || resolved.Executable != bundled {
		t.Fatalf("Desktop setup changed OSS selection: %+v, %v", resolved, err)
	}
}

func TestDesktopSetupRejectsLaunchOverride(t *testing.T) {
	t.Setenv("GLOWBOM_DESKTOP", "1")
	t.Setenv("GLOWBOM_OPENCODE_BIN", "/configured/opencode")
	if err := SaveDesktopRuntime(Runtime{Executable: "/other/opencode", Version: "2.2.4"}); err == nil {
		t.Fatal("overrode explicit launch setting")
	}
}

func TestDesktopSetupVersionSelectionReplacesExactRuntime(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("APPDATA", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("GLOWBOM_OPENCODE_BIN", "")
	t.Setenv("GLOWBOM_OPENCODE_VERSION", "")
	t.Setenv("GLOWBOM_DESKTOP", "1")
	bundled := fixtureBinary(t, filepath.Join(root, "Glowbom.app", "Contents", "MacOS"), "1.18.32", "")
	current := fixtureBinary(t, filepath.Join(root, "user"), "2.2.4", "--log-level <all|trace|debug|info|warn>")
	t.Setenv("PATH", filepath.Dir(bundled)+string(os.PathListSeparator)+filepath.Dir(current))
	if err := SaveSelection("v1"); err != nil {
		t.Fatal(err)
	}
	if err := SaveDesktopRuntime(Runtime{Executable: current, Version: "2.2.4"}); err != nil {
		t.Fatal(err)
	}
	assertRuntime := func(expected string) {
		t.Helper()
		value, err := Resolve(context.Background())
		if err != nil || value.Executable != expected {
			t.Fatalf("runtime = %+v, %v; want %s", value, err, expected)
		}
	}
	assertRuntime(current)
	t.Setenv("GLOWBOM_OPENCODE_VERSION", "v1")
	if err := SaveSelection("auto"); err == nil {
		t.Fatal("changed environment-locked selection")
	}
	assertRuntime(bundled)
	t.Setenv("GLOWBOM_OPENCODE_VERSION", "")
	assertRuntime(current)
	for _, selection := range []string{"v1", "auto"} {
		if err := SaveSelection(selection); err != nil {
			t.Fatal(err)
		}
		if pinned, err := DesktopRuntime(); err != nil || pinned != "" {
			t.Fatalf("explicit choice left Desktop pin: %q, %v", pinned, err)
		}
		assertRuntime(bundled)
	}
	if err := SaveDesktopRuntime(Runtime{Executable: current, Version: "2.2.4"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLOWBOM_DESKTOP", "")
	if err := SaveSelection("v1"); err != nil {
		t.Fatal(err)
	}
	if pinned, err := DesktopRuntime(); err != nil || pinned != current {
		t.Fatalf("OSS selection changed Desktop pin: %q, %v", pinned, err)
	}
	assertRuntime(bundled)
	t.Setenv("GLOWBOM_DESKTOP", "1")
	assertRuntime(current)
}
