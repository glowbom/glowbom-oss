package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func uninstallFixture(t *testing.T) uninstallEnvironment {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(root, "bin", "glowbom")
	uninstallWriteFile(t, executable, "fixture CLI")
	return uninstallEnvironment{executable: executable, invokedPath: executable, home: home, platform: "darwin"}
}

func uninstallWriteFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o700); err != nil {
		t.Fatal(err)
	}
}

func uninstallMakeApp(t *testing.T, path, identifier string) string {
	t.Helper()
	uninstallWriteFile(t, filepath.Join(path, "Contents", "Info.plist"),
		`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>`+identifier+`</string></dict></plist>`)
	uninstallWriteFile(t, filepath.Join(path, "Contents", "MacOS", "glowbom-desktop"), "main app")
	uninstallWriteFile(t, filepath.Join(path, "Contents", "MacOS", "opencode"), "bundled helper")
	cli := filepath.Join(path, "Contents", "MacOS", "glowbom")
	uninstallWriteFile(t, cli, "bundled CLI")
	return cli
}

func uninstallAssertFile(t *testing.T, path, contents string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != contents {
		t.Fatalf("file %q = %q, error %v; want %q", path, got, err, contents)
	}
}

func uninstallAssertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("path %q still exists or cannot be inspected: %v", path, err)
	}
}

func uninstallRun(t *testing.T, env uninstallEnvironment, args []string, input string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := runUninstallWithIO(args, env, strings.NewReader(input), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestUninstallDryRunDoesNotChangeFiles(t *testing.T) {
	env := uninstallFixture(t)
	app := filepath.Join(env.home, "Applications", "Glowbom.app")
	cli := uninstallMakeApp(t, app, "com.glowbom.desktop")
	env.desktopApps = []string{app}
	code, out, errOut := uninstallRun(t, env, []string{"--desktop", "--dry-run", "--yes"}, "uninstall\n")
	if code != 0 || errOut != "" || !strings.Contains(out, app) || !strings.Contains(out, env.executable) || !strings.Contains(out, "Preview only") {
		t.Fatalf("dry run: code %d, out %q, error %q", code, out, errOut)
	}
	uninstallAssertFile(t, env.executable, "fixture CLI")
	uninstallAssertFile(t, cli, "bundled CLI")
	uninstallAssertAbsent(t, filepath.Join(env.home, ".Trash"))
	uninstallAssertAbsent(t, filepath.Join(env.home, "Library"))
}

func TestUninstallRequiresCompleteConfirmation(t *testing.T) {
	for _, input := range []string{"", "\n", "yes\n", "uninstall", "uninstall everything\n", "UNINSTALL\n", strings.Repeat("x", 1100) + "\nuninstall\n"} {
		t.Run(input[:min(len(input), 24)], func(t *testing.T) {
			env := uninstallFixture(t)
			code, out, errOut := uninstallRun(t, env, nil, input)
			if code != 0 || errOut != "" || !strings.Contains(out, "Canceled") {
				t.Fatalf("cancel: code %d, out %q, error %q", code, out, errOut)
			}
			uninstallAssertFile(t, env.executable, "fixture CLI")
		})
	}
	for _, args := range [][]string{nil, {"--yes"}} {
		env := uninstallFixture(t)
		code, out, errOut := uninstallRun(t, env, args, "uninstall\n")
		if code != 0 || errOut != "" || !strings.Contains(out, "removal finished") {
			t.Fatalf("confirmed removal: code %d, out %q, error %q", code, out, errOut)
		}
		uninstallAssertAbsent(t, env.executable)
	}
}

func TestUninstallStandalonePreservesDataAndOtherTools(t *testing.T) {
	env := uninstallFixture(t)
	preserved := []string{
		filepath.Join(env.home, "Projects", "site", "glowbom.json"),
		filepath.Join(env.home, ".glowbom", "settings.json"),
		filepath.Join(env.home, "Library", "Application Support", "com.glowbom.desktop", "saved-state"),
		filepath.Join(filepath.Dir(env.executable), "opencode"),
		filepath.Join(filepath.Dir(env.executable), "codex"),
	}
	for _, path := range preserved {
		uninstallWriteFile(t, path, "keep this file")
	}
	code, out, errOut := uninstallRun(t, env, []string{"--yes"}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, "onboarding progress") {
		t.Fatalf("uninstall: code %d, out %q, error %q", code, out, errOut)
	}
	uninstallAssertAbsent(t, env.executable)
	for _, path := range preserved {
		uninstallAssertFile(t, path, "keep this file")
	}
}

func TestUninstallRemovesOnlyMatchingInvokingLink(t *testing.T) {
	for _, matches := range []bool{false, true} {
		t.Run(map[bool]string{false: "unrelated", true: "matching"}[matches], func(t *testing.T) {
			env := uninstallFixture(t)
			other := filepath.Join(filepath.Dir(env.executable), "other-glowbom")
			uninstallWriteFile(t, other, "another installation")
			linkTarget := other
			if matches {
				linkTarget = env.executable
			}
			env.invokedPath = filepath.Join(env.home, "glowbom")
			if err := os.Symlink(linkTarget, env.invokedPath); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			code, _, errOut := uninstallRun(t, env, []string{"--yes"}, "")
			if code != 0 {
				t.Fatalf("code %d, error %q", code, errOut)
			}
			uninstallAssertAbsent(t, env.executable)
			uninstallAssertFile(t, other, "another installation")
			if matches {
				uninstallAssertAbsent(t, env.invokedPath)
			} else {
				uninstallAssertFile(t, env.invokedPath, "another installation")
			}
		})
	}
}

func TestUninstallBundledCLIMovesWholeAppToTrash(t *testing.T) {
	env := uninstallFixture(t)
	standalone := env.executable
	app := filepath.Join(env.home, "Applications", "Glowbom.app")
	env.executable = uninstallMakeApp(t, app, "com.glowbom.desktop")
	env.invokedPath = filepath.Join(env.home, "glowbom")
	if err := os.Symlink(env.executable, env.invokedPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	saved := filepath.Join(env.home, "Library", "Application Support", "com.glowbom.desktop", "saved-state")
	uninstallWriteFile(t, saved, "saved onboarding and work")
	code, out, errOut := uninstallRun(t, env, []string{"--yes"}, "")
	if code != 0 || errOut != "" || !strings.Contains(out, "Moved to Trash") {
		t.Fatalf("uninstall: code %d, out %q, error %q", code, out, errOut)
	}
	uninstallAssertAbsent(t, app)
	uninstallAssertAbsent(t, env.invokedPath)
	uninstallAssertFile(t, standalone, "fixture CLI")
	uninstallAssertFile(t, saved, "saved onboarding and work")
	moved, err := filepath.Glob(filepath.Join(env.home, ".Trash", "Glowbom-uninstall-*", "Glowbom.app"))
	if err != nil || len(moved) != 1 {
		t.Fatalf("trash app matches = %v, error %v", moved, err)
	}
	uninstallAssertFile(t, filepath.Join(moved[0], "Contents", "MacOS", "glowbom-desktop"), "main app")
	uninstallAssertFile(t, filepath.Join(moved[0], "Contents", "MacOS", "glowbom"), "bundled CLI")
	uninstallAssertFile(t, filepath.Join(moved[0], "Contents", "MacOS", "opencode"), "bundled helper")
}

func TestUninstallPreservesInvokingLinkInsideMovedApp(t *testing.T) {
	env := uninstallFixture(t)
	app := filepath.Join(env.home, "Applications", "Glowbom.app")
	env.executable = uninstallMakeApp(t, app, "com.glowbom.desktop")
	env.invokedPath = filepath.Join(app, "Contents", "Resources", "glowbom")
	if err := os.MkdirAll(filepath.Dir(env.invokedPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "MacOS", "glowbom"), env.invokedPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	targets, err := planUninstall(env, false)
	if err != nil || len(targets) != 1 || !targets[0].app {
		t.Fatalf("app should move as one target: targets %v, error %v", targets, err)
	}
	if err := executeUninstall(env, targets, io.Discard); err != nil {
		t.Fatal(err)
	}
	moved, err := filepath.Glob(filepath.Join(env.home, ".Trash", "Glowbom-uninstall-*", "Glowbom.app"))
	if err != nil || len(moved) != 1 {
		t.Fatalf("trash app matches = %v, error %v", moved, err)
	}
	link := filepath.Join(moved[0], "Contents", "Resources", "glowbom")
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("interior link was removed or replaced: info %v, error %v", info, err)
	}
	uninstallAssertFile(t, link, "bundled CLI")
}

func TestUninstallRefusesRetargetedIntermediateLink(t *testing.T) {
	env := uninstallFixture(t)
	other := filepath.Join(env.home, "other", "glowbom")
	uninstallWriteFile(t, other, "another installation")
	current := filepath.Join(env.home, "current")
	if err := os.Symlink(filepath.Dir(env.executable), current); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	env.invokedPath = filepath.Join(env.home, "glowbom")
	if err := os.Symlink(filepath.Join(current, "glowbom"), env.invokedPath); err != nil {
		t.Fatal(err)
	}
	targets, err := planUninstall(env, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(other), current); err != nil {
		t.Fatal(err)
	}
	if err := executeUninstall(env, targets, io.Discard); err == nil {
		t.Fatal("intermediate link target changed after preview but removal proceeded")
	}
	uninstallAssertFile(t, env.executable, "fixture CLI")
	uninstallAssertFile(t, other, "another installation")
	uninstallAssertFile(t, env.invokedPath, "another installation")
}

func TestUninstallDesktopOptionRemovesAppsAndCurrentCLI(t *testing.T) {
	env := uninstallFixture(t)
	root := filepath.Dir(env.home)
	apps := []string{filepath.Join(root, "Applications", "Glowbom.app"), filepath.Join(env.home, "Applications", "Glowbom.app")}
	for _, app := range apps {
		uninstallMakeApp(t, app, "com.glowbom.desktop")
	}
	env.desktopApps = apps
	code, _, errOut := uninstallRun(t, env, []string{"--desktop", "--yes"}, "")
	if code != 0 {
		t.Fatalf("code %d, error %q", code, errOut)
	}
	uninstallAssertAbsent(t, env.executable)
	for _, app := range apps {
		uninstallAssertAbsent(t, app)
	}
	moved, err := filepath.Glob(filepath.Join(env.home, ".Trash", "Glowbom-uninstall-*", "Glowbom.app"))
	if err != nil || len(moved) != 2 {
		t.Fatalf("trash app matches = %v, error %v", moved, err)
	}
}

func TestUninstallRefusesUnrecognizedDesktopWithoutPartialRemoval(t *testing.T) {
	for _, scenario := range []string{"wrong identifier", "symlink bundle", "missing bundle", "nested identifier", "bundle helper outside MacOS"} {
		t.Run(scenario, func(t *testing.T) {
			env := uninstallFixture(t)
			app := filepath.Join(env.home, "Applications", "Glowbom.app")
			valid := filepath.Join(env.home, "Valid.app")
			validCLI := uninstallMakeApp(t, valid, "com.glowbom.desktop")
			args := []string{"--desktop", "--yes"}
			switch scenario {
			case "wrong identifier":
				uninstallMakeApp(t, app, "com.example.unrelated")
			case "symlink bundle":
				if err := os.MkdirAll(filepath.Dir(app), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(valid, app); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			case "nested identifier":
				uninstallMakeApp(t, app, "com.example.unrelated")
				uninstallWriteFile(t, filepath.Join(app, "Contents", "Info.plist"), `<plist><dict><key>nested</key><dict><key>CFBundleIdentifier</key><string>com.glowbom.desktop</string></dict></dict></plist>`)
			case "bundle helper outside MacOS":
				env.executable = filepath.Join(valid, "Contents", "Resources", "glowbom")
				uninstallWriteFile(t, env.executable, "fixture CLI")
				args = []string{"--yes"}
			}
			env.desktopApps = []string{app}
			code, _, errOut := uninstallRun(t, env, args, "")
			if code != 1 || errOut == "" {
				t.Fatalf("unsafe request returned code %d, error %q", code, errOut)
			}
			uninstallAssertFile(t, env.executable, "fixture CLI")
			uninstallAssertFile(t, validCLI, "bundled CLI")
			uninstallAssertAbsent(t, filepath.Join(env.home, ".Trash"))
		})
	}
}

func TestUninstallChangedTargetStopsBeforeAnyRemoval(t *testing.T) {
	for _, change := range []string{"replace file", "modify file", "replace with symlink"} {
		t.Run(change, func(t *testing.T) {
			env := uninstallFixture(t)
			app := filepath.Join(env.home, "Applications", "Glowbom.app")
			cli := uninstallMakeApp(t, app, "com.glowbom.desktop")
			env.desktopApps = []string{app}
			targets, err := planUninstall(env, true)
			if err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(env.home, "other")
			uninstallWriteFile(t, other, "unrelated file")
			switch change {
			case "replace file", "replace with symlink":
				if err := os.Rename(env.executable, env.executable+".original"); err != nil {
					t.Fatal(err)
				}
				if change == "replace file" {
					uninstallWriteFile(t, env.executable, "replacement file")
				} else if err := os.Symlink(other, env.executable); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			case "modify file":
				uninstallWriteFile(t, env.executable, "changed executable contents")
			}
			if err := executeUninstall(env, targets, io.Discard); err == nil {
				t.Fatal("changed target was accepted")
			}
			uninstallAssertFile(t, cli, "bundled CLI")
			uninstallAssertFile(t, other, "unrelated file")
			if _, err := os.Lstat(env.executable); err != nil {
				t.Fatalf("replacement was removed: %v", err)
			}
			uninstallAssertAbsent(t, filepath.Join(env.home, ".Trash"))
		})
	}
}

func TestUninstallOpenDesktopBlocksAllRemoval(t *testing.T) {
	env := uninstallFixture(t)
	app := filepath.Join(env.home, "Applications", "Glowbom.app")
	cli := uninstallMakeApp(t, app, "com.glowbom.desktop")
	env.desktopApps = []string{app}
	lockPath := filepath.Join(env.home, "Library", "Application Support", "com.glowbom.desktop", "desktop.lock")
	uninstallWriteFile(t, lockPath, "")
	file, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	locked, err := tryStartupFileLock(file)
	if err != nil || !locked {
		t.Fatalf("could not hold app fixture lock: locked %v, error %v", locked, err)
	}
	defer unlockStartupFile(file)
	code, _, errOut := uninstallRun(t, env, []string{"--desktop", "--yes"}, "")
	if code != 1 || !strings.Contains(errOut, "Quit Glowbom") {
		t.Fatalf("open app: code %d, error %q", code, errOut)
	}
	uninstallAssertFile(t, env.executable, "fixture CLI")
	uninstallAssertFile(t, cli, "bundled CLI")
	uninstallAssertAbsent(t, filepath.Join(env.home, ".Trash"))
}

func TestUninstallCreatesAndHoldsMissingDesktopLock(t *testing.T) {
	env := uninstallFixture(t)
	lockPath := filepath.Join(env.home, "Library", "Application Support", "com.glowbom.desktop", "desktop.lock")
	uninstallAssertAbsent(t, lockPath)
	unlock, err := lockDesktopForUninstall(env.home)
	if err != nil {
		t.Fatal(err)
	}
	held := true
	defer func() {
		if held {
			unlock()
		}
	}()
	file, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("new lock file is unavailable: %v", err)
	}
	defer file.Close()
	locked, err := tryStartupFileLock(file)
	if err != nil {
		t.Fatal(err)
	}
	if locked {
		unlockStartupFile(file)
		t.Fatal("a second file descriptor acquired the uninstall lock")
	}
	unlock()
	held = false
	locked, err = tryStartupFileLock(file)
	if err != nil || !locked {
		t.Fatalf("lock was not released: acquired %v, error %v", locked, err)
	}
	unlockStartupFile(file)
}

func TestUninstallRejectsUnsafeInstallations(t *testing.T) {
	for _, scenario := range []string{"homebrew", "cask", "temporary go build", "renamed binary", "directory", "windows", "linux desktop"} {
		t.Run(scenario, func(t *testing.T) {
			env := uninstallFixture(t)
			args := []string{"--yes"}
			root := filepath.Dir(env.home)
			switch scenario {
			case "homebrew":
				env.executable = filepath.Join(root, "Cellar", "glowbom", "1.0", "bin", "glowbom")
			case "cask":
				env.executable = filepath.Join(root, "Caskroom", "glowbom", "1.0", "glowbom")
			case "temporary go build":
				env.executable = filepath.Join(root, "go-build1234", "exe", "glowbom")
			case "renamed binary":
				env.executable = filepath.Join(root, "glowbom-test")
			case "directory":
				env.executable = filepath.Join(root, "directory", "glowbom")
				if err := os.MkdirAll(env.executable, 0o700); err != nil {
					t.Fatal(err)
				}
			case "windows":
				env.platform = "windows"
			case "linux desktop":
				env.platform = "linux"
				args = []string{"--desktop", "--yes"}
			}
			if scenario != "directory" {
				uninstallWriteFile(t, env.executable, "fixture CLI")
			}
			code, _, errOut := uninstallRun(t, env, args, "")
			if code != 1 || errOut == "" {
				t.Fatalf("unsafe request: code %d, error %q", code, errOut)
			}
			if _, err := os.Lstat(env.executable); err != nil {
				t.Fatalf("unsafe path was removed: %v", err)
			}
		})
	}
}

func TestUninstallDoesNotFollowTrashSymlink(t *testing.T) {
	env := uninstallFixture(t)
	app := filepath.Join(env.home, "Applications", "Glowbom.app")
	env.executable = uninstallMakeApp(t, app, "com.glowbom.desktop")
	env.invokedPath = env.executable
	other := filepath.Join(env.home, "project")
	uninstallWriteFile(t, filepath.Join(other, "work"), "keep project")
	if err := os.Symlink(other, filepath.Join(env.home, ".Trash")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	code, _, errOut := uninstallRun(t, env, []string{"--yes"}, "")
	if code != 1 || errOut == "" {
		t.Fatalf("unsafe Trash: code %d, error %q", code, errOut)
	}
	uninstallAssertFile(t, env.executable, "bundled CLI")
	uninstallAssertFile(t, filepath.Join(other, "work"), "keep project")
	entries, err := os.ReadDir(other)
	if err != nil || len(entries) != 1 {
		t.Fatalf("project changed through Trash symlink: entries %v, error %v", entries, err)
	}
}

func TestUninstallHelpAndInvalidArgumentsNeverRemove(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--unknown"}, {"unexpected"}, {"--yes", "unexpected"}} {
		env := uninstallFixture(t)
		code, out, errOut := uninstallRun(t, env, args, "uninstall\n")
		want := 2
		if args[0] == "--help" {
			want = 0
			if !strings.Contains(out, "--dry-run") || !strings.Contains(out, "next installation starts setup again") || !strings.Contains(out, "standalone CLI removal keeps Desktop setup progress unchanged") {
				t.Fatalf("help lacks preview or reset scope: %q", out)
			}
		}
		if code != want {
			t.Fatalf("args %v: code %d, want %d; out %q, error %q", args, code, want, out, errOut)
		}
		uninstallAssertFile(t, env.executable, "fixture CLI")
	}
}

func TestUninstallCommandDispatchesHelp(t *testing.T) {
	if code := run([]string{"uninstall", "--help"}); code != 0 {
		t.Fatalf("uninstall help returned %d, want 0", code)
	}
}
