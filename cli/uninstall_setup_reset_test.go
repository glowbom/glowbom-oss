//go:build !windows

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func uninstallResetPath(env uninstallEnvironment) string {
	return filepath.Join(env.home, "Library", "Application Support", "com.glowbom.desktop", desktopSetupResetFile)
}

func TestDesktopUninstallResetsSetupAfterSuccessfulRemoval(t *testing.T) {
	env := uninstallFixture(t)
	app := filepath.Join(env.home, "Applications", "Glowbom.app")
	env.executable = uninstallMakeApp(t, app, "com.glowbom.desktop")
	env.invokedPath = env.executable
	saved := filepath.Join(filepath.Dir(uninstallResetPath(env)), "saved-project-state")
	uninstallWriteFile(t, saved, "keep project and credentials")
	code, out, errOut := uninstallRun(t, env, []string{"--yes"}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, "next Desktop installation will start setup again") {
		t.Fatalf("code %d, output %q, error %q", code, out, errOut)
	}
	uninstallAssertAbsent(t, app)
	uninstallAssertFile(t, saved, "keep project and credentials")
	data, err := os.ReadFile(uninstallResetPath(env))
	if err != nil {
		t.Fatal(err)
	}
	var reset struct {
		Version int    `json:"version"`
		Token   string `json:"token"`
	}
	if json.Unmarshal(data, &reset) != nil || reset.Version != 1 || len(reset.Token) != 64 || strings.Trim(reset.Token, "0123456789abcdef") != "" {
		t.Fatalf("invalid reset record: %q", data)
	}
	info, _ := os.Stat(uninstallResetPath(env))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("reset permissions = %v", info.Mode())
	}
	uninstallAssertNoPendingReset(t, env)
}

func uninstallAssertNoPendingReset(t *testing.T, env uninstallEnvironment) {
	t.Helper()
	pending, err := filepath.Glob(filepath.Join(filepath.Dir(uninstallResetPath(env)), ".onboarding-reset-*"))
	if err != nil || len(pending) != 0 {
		t.Fatalf("unexpected pending reset files %v, error %v", pending, err)
	}
}

func TestDesktopUninstallPreviewCancelAndOpenAppPreserveSetup(t *testing.T) {
	for _, scenario := range []string{"preview", "cancel", "open app"} {
		t.Run(scenario, func(t *testing.T) {
			env := uninstallFixture(t)
			app := filepath.Join(env.home, "Applications", "Glowbom.app")
			env.executable = uninstallMakeApp(t, app, "com.glowbom.desktop")
			env.invokedPath = env.executable
			uninstallWriteFile(t, uninstallResetPath(env), "previous setup token")
			args := []string{"--yes"}
			if scenario == "preview" {
				args = []string{"--dry-run", "--yes"}
			}
			if scenario == "cancel" {
				args = nil
			}
			if scenario == "open app" {
				unlock, err := lockDesktopForUninstall(env.home)
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
			}
			code, _, _ := uninstallRun(t, env, args, "\n")
			if scenario == "open app" && code != 1 {
				t.Fatalf("open app removal returned %d", code)
			}
			if scenario != "open app" && code != 0 {
				t.Fatalf("preview/cancel returned %d", code)
			}
			uninstallAssertFile(t, uninstallResetPath(env), "previous setup token")
			uninstallAssertFile(t, env.executable, "bundled CLI")
			uninstallAssertNoPendingReset(t, env)
		})
	}
}

func TestDesktopUninstallFailedTrashMoveDoesNotResetSetup(t *testing.T) {
	env := uninstallFixture(t)
	app := filepath.Join(env.home, "Applications", "Glowbom.app")
	env.executable = uninstallMakeApp(t, app, "com.glowbom.desktop")
	env.invokedPath = env.executable
	uninstallWriteFile(t, uninstallResetPath(env), "previous setup token")
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(env.home, ".Trash")); err != nil {
		t.Fatal(err)
	}
	code, _, _ := uninstallRun(t, env, []string{"--yes"}, "")
	if code != 1 {
		t.Fatalf("failed Trash move returned %d", code)
	}
	uninstallAssertFile(t, uninstallResetPath(env), "previous setup token")
	uninstallAssertFile(t, env.executable, "bundled CLI")
	uninstallAssertNoPendingReset(t, env)
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatal("followed the Trash symlink")
	}
}

type uninstallResetMutationWriter struct {
	mutate  func()
	changed bool
}

func (writer *uninstallResetMutationWriter) Write(data []byte) (int, error) {
	if !writer.changed && strings.Contains(string(data), "Moved to Trash") {
		writer.changed = true
		writer.mutate()
	}
	return len(data), nil
}

func TestDesktopUninstallPartialFailureDoesNotPublishReset(t *testing.T) {
	env := uninstallFixture(t)
	first := filepath.Join(env.home, "Applications", "Glowbom.app")
	second := filepath.Join(filepath.Dir(env.home), "Applications", "Glowbom.app")
	uninstallMakeApp(t, first, "com.glowbom.desktop")
	uninstallMakeApp(t, second, "com.glowbom.desktop")
	env.desktopApps = []string{first, second}
	uninstallWriteFile(t, uninstallResetPath(env), "previous setup token")
	targets, err := planUninstall(env, true)
	if err != nil {
		t.Fatal(err)
	}
	writer := &uninstallResetMutationWriter{mutate: func() {
		if err := os.Chmod(second, 0o500); err != nil {
			t.Fatal(err)
		}
	}}
	defer os.Chmod(second, 0o700)
	if err := executeUninstall(env, targets, writer); err == nil {
		t.Fatal("changed second app was accepted")
	}
	uninstallAssertAbsent(t, first)
	uninstallAssertFile(t, filepath.Join(second, "Contents", "MacOS", "glowbom"), "bundled CLI")
	uninstallAssertFile(t, uninstallResetPath(env), "previous setup token")
	uninstallAssertNoPendingReset(t, env)
}

func TestDesktopUninstallRejectsUnsafeResetPathsBeforeRemoval(t *testing.T) {
	for _, scenario := range []string{"marker symlink", "marker directory", "oversized marker", "data symlink"} {
		t.Run(scenario, func(t *testing.T) {
			env := uninstallFixture(t)
			app := filepath.Join(env.home, "Applications", "Glowbom.app")
			env.executable = uninstallMakeApp(t, app, "com.glowbom.desktop")
			env.invokedPath = env.executable
			path := uninstallResetPath(env)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "safe")
			uninstallWriteFile(t, outside, "do not change")
			switch scenario {
			case "marker symlink":
				if err := os.Symlink(outside, path); err != nil {
					t.Fatal(err)
				}
			case "marker directory":
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			case "oversized marker":
				uninstallWriteFile(t, path, strings.Repeat("x", 513))
			case "data symlink":
				if err := os.Remove(filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Dir(outside), filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
			}
			code, _, _ := uninstallRun(t, env, []string{"--yes"}, "")
			if code != 1 {
				t.Fatalf("unsafe reset returned %d", code)
			}
			uninstallAssertFile(t, env.executable, "bundled CLI")
			uninstallAssertFile(t, outside, "do not change")
			uninstallAssertAbsent(t, filepath.Join(env.home, ".Trash"))
		})
	}
}

func TestDesktopSetupResetPinsDirectoryAndRejectsRetargetedMarker(t *testing.T) {
	for _, swap := range []string{"directory", "marker"} {
		t.Run(swap, func(t *testing.T) {
			env := uninstallFixture(t)
			unlock, err := lockDesktopForUninstall(env.home)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			reset, err := prepareDesktopSetupReset(env.home)
			if err != nil {
				t.Fatal(err)
			}
			defer reset.close()
			path := uninstallResetPath(env)
			outside := filepath.Join(t.TempDir(), desktopSetupResetFile)
			uninstallWriteFile(t, outside, "do not change")
			if swap == "directory" {
				if err := os.Rename(filepath.Dir(path), filepath.Dir(path)+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Dir(outside), filepath.Dir(path)); err != nil {
					t.Fatal(err)
				}
				if err := reset.commit(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(path)+".original", desktopSetupResetFile)); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Symlink(outside, path); err != nil {
					t.Fatal(err)
				}
				if err := reset.commit(); err == nil {
					t.Fatal("retargeted marker was accepted")
				}
			}
			uninstallAssertFile(t, outside, "do not change")
		})
	}
}

func TestStandaloneCLIUninstallDoesNotResetDesktopSetup(t *testing.T) {
	env := uninstallFixture(t)
	uninstallWriteFile(t, uninstallResetPath(env), "previous setup token")
	targets, err := planUninstall(env, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := executeUninstall(env, targets, io.Discard); err != nil {
		t.Fatal(err)
	}
	uninstallAssertFile(t, uninstallResetPath(env), "previous setup token")
	uninstallAssertNoPendingReset(t, env)
}
