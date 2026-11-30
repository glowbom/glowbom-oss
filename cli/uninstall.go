package main

import (
	"bufio"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const uninstallUsage = `Remove this Glowbom installation.

Usage:
  glowbom uninstall [--dry-run] [--desktop] [--yes]

Options:
  --dry-run   Preview removal without changing files
  --desktop   Also remove Glowbom.app from /Applications and ~/Applications (Mac)
  --yes       Confirm the displayed removal without an interactive prompt

A standalone CLI removes its own executable and the invoking symbolic link.
The CLI inside Glowbom.app moves the whole app to Trash instead.
Quit Glowbom Desktop before removing it. No running processes are stopped.
Projects, saved settings, sign-ins, OpenCode, and Codex stay.
After removing Desktop, the next installation starts setup again.
A standalone CLI removal keeps Desktop setup progress unchanged.
Use glowbom logout before uninstalling to remove the CLI's saved account login.
This does not remove your accounts or other tools for a clean-computer test.
`

type uninstallEnvironment struct {
	executable  string
	invokedPath string
	home        string
	platform    string
	desktopApps []string
}

type uninstallTarget struct {
	path     string
	app      bool
	info     os.FileInfo
	resolved string
}

func runUninstallCommand(args []string) int {
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Could not locate this Glowbom installation.")
		return 1
	}
	home, _ := os.UserHomeDir()
	invoked, _ := exec.LookPath(os.Args[0])
	return runUninstallWithIO(args, uninstallEnvironment{
		executable: executable, invokedPath: invoked, home: home, platform: runtime.GOOS,
		desktopApps: []string{"/Applications/Glowbom.app", filepath.Join(home, "Applications", "Glowbom.app")},
	}, os.Stdin, os.Stdout, os.Stderr)
}

func runUninstallWithIO(args []string, env uninstallEnvironment, in io.Reader, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	flags.SetOutput(errOut)
	dryRun := flags.Bool("dry-run", false, "Preview removal without changing files")
	desktop := flags.Bool("desktop", false, "Also remove installed Glowbom Desktop apps")
	yes := flags.Bool("yes", false, "Confirm removal without a prompt")
	flags.Usage = func() { fmt.Fprint(out, uninstallUsage) }
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(errOut, "Unexpected argument. Use glowbom uninstall --help.")
		return 2
	}
	targets, err := planUninstall(env, *desktop)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintln(out, "Glowbom removal plan:")
	for _, target := range targets {
		action := "Remove CLI file"
		if target.app {
			action = "Move app to Trash"
		}
		fmt.Fprintf(out, "  %s: %q\n", action, target.path)
	}
	fmt.Fprintln(out, "Keep projects, saved settings, and sign-ins.")
	if uninstallHasDesktop(targets) {
		fmt.Fprintln(out, "The next Desktop installation starts setup again.")
	} else {
		fmt.Fprintln(out, "Keep Desktop onboarding progress.")
	}
	fmt.Fprintln(out, "Keep separately installed OpenCode, Codex, and other tools.")
	if *dryRun {
		fmt.Fprintln(out, "Preview only. No files changed.")
		return 0
	}
	if !*yes {
		fmt.Fprint(out, "Remove this installation? Type uninstall to confirm, or press Enter to cancel: ")
		line, err := bufio.NewReader(io.LimitReader(in, 1024)).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "uninstall" {
			fmt.Fprintln(out, "Canceled. No files changed.")
			return 0
		}
	}
	if err := executeUninstall(env, targets, out); err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintln(out, "Glowbom removal finished. Saved data remains on this computer.")
	return 0
}

func planUninstall(env uninstallEnvironment, includeDesktop bool) ([]uninstallTarget, error) {
	if env.platform == "windows" {
		return nil, errors.New("Windows cannot remove the running CLI. Close Glowbom, then remove glowbom.exe with File Explorer or its package manager.")
	}
	if includeDesktop && env.platform != "darwin" {
		return nil, errors.New("The --desktop option supports macOS apps only.")
	}
	executable, err := filepath.EvalSymlinks(env.executable)
	if err != nil || !filepath.IsAbs(executable) {
		return nil, errors.New("Could not resolve this Glowbom executable.")
	}
	if filepath.Base(executable) != "glowbom" {
		return nil, errors.New("Run uninstall from an installed glowbom executable, not go run or a renamed development binary.")
	}
	for _, part := range strings.Split(filepath.ToSlash(executable), "/") {
		if part == "Cellar" || part == "Caskroom" {
			return nil, errors.New("This installation is managed by Homebrew. Use brew uninstall with the package that installed Glowbom.")
		}
		if strings.HasPrefix(part, "go-build") {
			return nil, errors.New("Run uninstall from the installed glowbom command, not a temporary Go build.")
		}
	}
	var targets []uninstallTarget
	add := func(path string, app bool) error {
		for _, target := range targets {
			if path == target.path {
				return nil
			}
		}
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("Could not inspect %q: %w", path, err)
		}
		if app {
			if err := validateUninstallApp(path); err != nil {
				return err
			}
		} else if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("Refusing to remove a non-file CLI path: %q", path)
		}
		target := uninstallTarget{path: path, app: app, info: info}
		if info.Mode()&os.ModeSymlink != 0 {
			target.resolved, err = filepath.EvalSymlinks(path)
			if err != nil {
				return fmt.Errorf("Could not resolve CLI link %q: %w", path, err)
			}
		}
		targets = append(targets, target)
		return nil
	}
	app := uninstallEnclosingApp(executable)
	if app != "" {
		if env.platform != "darwin" || executable != filepath.Join(app, "Contents", "MacOS", "glowbom") {
			return nil, errors.New("This CLI is inside an app bundle. Use the app's own uninstall method.")
		}
		if err := add(app, true); err != nil {
			return nil, err
		}
	}
	if includeDesktop {
		for _, path := range env.desktopApps {
			if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err := add(path, true); err != nil {
				return nil, err
			}
		}
		if len(targets) == 0 {
			return nil, errors.New("No Glowbom Desktop app was found in /Applications or ~/Applications. Nothing was removed.")
		}
	}
	// An invoking link is removable only when it points to this exact executable.
	if invoked, err := filepath.Abs(env.invokedPath); env.invokedPath != "" && err == nil && invoked != executable {
		if parent, err := filepath.EvalSymlinks(filepath.Dir(invoked)); err == nil {
			invoked = filepath.Join(parent, filepath.Base(invoked))
		}
		if info, err := os.Lstat(invoked); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if resolved, err := filepath.EvalSymlinks(invoked); err == nil && resolved == executable {
				insideApp := false
				for _, target := range targets {
					if target.app && strings.HasPrefix(invoked, target.path+string(filepath.Separator)) {
						insideApp = true
					}
				}
				if !insideApp {
					if err := add(invoked, false); err != nil {
						return nil, err
					}
					// Remove external links while their app destination still exists.
					link := targets[len(targets)-1]
					targets = append([]uninstallTarget{link}, targets[:len(targets)-1]...)
				}
			}
		}
	}
	if app == "" {
		if err := add(executable, false); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func uninstallEnclosingApp(path string) string {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if strings.HasSuffix(strings.ToLower(dir), ".app") {
			return dir
		}
	}
	return ""
}

func validateUninstallApp(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !filepath.IsAbs(path) || !strings.HasSuffix(path, ".app") {
		return fmt.Errorf("Refusing to remove an unrecognized app path: %q", path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path {
		return fmt.Errorf("Refusing to remove an app through a symbolic link: %q", path)
	}
	file, err := os.Open(filepath.Join(path, "Contents", "Info.plist"))
	if err != nil {
		return fmt.Errorf("Could not identify the app at %q. Nothing was removed.", path)
	}
	defer file.Close()
	decoder := xml.NewDecoder(io.LimitReader(file, 1024*1024))
	depth, key := 0, ""
	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 3 && (value.Name.Local == "key" || value.Name.Local == "string") {
				var text string
				if decoder.DecodeElement(&text, &value) != nil {
					break
				}
				depth--
				if value.Name.Local == "key" {
					key = text
				} else {
					if key == "CFBundleIdentifier" && text == "com.glowbom.desktop" {
						return nil
					}
					key = ""
				}
			} else if depth == 3 {
				key = ""
			}
		case xml.EndElement:
			depth--
		}
	}
	return fmt.Errorf("The app at %q is not a recognized Glowbom Desktop bundle. Nothing was removed.", path)
}

func executeUninstall(env uninstallEnvironment, targets []uninstallTarget, out io.Writer) error {
	var reset *desktopSetupReset
	for _, target := range targets {
		if target.app {
			unlock, err := lockDesktopForUninstall(env.home)
			if err != nil {
				return err
			}
			defer unlock()
			break
		}
	}
	// Recheck every planned target after confirmation and before the first removal.
	for _, target := range targets {
		if err := recheckUninstallTarget(target); err != nil {
			return err
		}
	}
	if uninstallHasDesktop(targets) {
		var err error
		reset, err = prepareDesktopSetupReset(env.home)
		if err != nil {
			return fmt.Errorf("Could not prepare the next Desktop setup: %w. Nothing was removed.", err)
		}
		defer reset.close()
	}
	for _, target := range targets {
		if err := recheckUninstallTarget(target); err != nil {
			return err
		}
		if target.app {
			destination, err := trashUninstallApp(env.home, target.path)
			if err != nil {
				return fmt.Errorf("Could not move %q to Trash: %w. Quit Glowbom and use Finder to remove this app.", target.path, err)
			}
			fmt.Fprintf(out, "Moved to Trash: %q\n", destination)
		} else {
			if err := os.Remove(target.path); err != nil {
				return fmt.Errorf("Could not remove %q: %w. Remove this exact file with an account that owns it.", target.path, err)
			}
			fmt.Fprintf(out, "Removed: %q\n", target.path)
		}
	}
	if reset != nil {
		if err := reset.commit(); err != nil {
			return fmt.Errorf("Glowbom was removed, but its next setup could not be saved: %w. Your projects and sign-ins are safe. Restore the app from Trash and try again.", err)
		}
		fmt.Fprintln(out, "The next Desktop installation will start setup again.")
	}
	return nil
}

func uninstallHasDesktop(targets []uninstallTarget) bool {
	for _, target := range targets {
		if target.app {
			return true
		}
	}
	return false
}

func recheckUninstallTarget(target uninstallTarget) error {
	info, err := os.Lstat(target.path)
	if err != nil || !os.SameFile(target.info, info) || info.Mode() != target.info.Mode() ||
		info.Size() != target.info.Size() || !info.ModTime().Equal(target.info.ModTime()) {
		return fmt.Errorf("The planned path changed: %q. Run uninstall --dry-run again before continuing.", target.path)
	}
	if target.app {
		return validateUninstallApp(target.path)
	}
	if target.resolved != "" {
		resolved, err := filepath.EvalSymlinks(target.path)
		if err != nil || resolved != target.resolved {
			return fmt.Errorf("The CLI link destination changed: %q. Run uninstall --dry-run again before continuing.", target.path)
		}
	}
	return nil
}

func lockDesktopForUninstall(home string) (func(), error) {
	if !filepath.IsAbs(home) || home == string(filepath.Separator) {
		return nil, errors.New("Could not locate your home folder. Nothing was removed.")
	}
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, errors.New("Could not locate your home folder. Nothing was removed.")
	}
	directory := root
	for _, name := range []string{"Library", "Application Support", "com.glowbom.desktop"} {
		directory = filepath.Join(directory, name)
		if err := os.Mkdir(directory, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errors.New("Could not prepare the Desktop lock. Quit Glowbom and remove the app with Finder.")
		}
		info, err := os.Lstat(directory)
		if err != nil || !info.IsDir() {
			return nil, errors.New("The Desktop data path is not a regular directory. Quit Glowbom and remove the app with Finder.")
		}
	}
	path := filepath.Join(directory, "desktop.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if errors.Is(err, os.ErrExist) {
		info, inspectErr := os.Lstat(path)
		if inspectErr != nil || !info.Mode().IsRegular() {
			return nil, errors.New("Could not inspect the Desktop lock. Quit Glowbom and remove the app with Finder.")
		}
		file, err = os.OpenFile(path, os.O_RDWR, 0)
		if err == nil {
			opened, statErr := file.Stat()
			if statErr != nil || !os.SameFile(info, opened) {
				file.Close()
				return nil, errors.New("The Desktop lock changed. Quit Glowbom and try again.")
			}
		}
	}
	if err != nil {
		return nil, errors.New("Could not open the Desktop lock. Quit Glowbom and remove the app with Finder.")
	}
	locked, err := tryStartupFileLock(file)
	if err != nil || !locked {
		file.Close()
		return nil, errors.New("Glowbom Desktop is open or its lock is unavailable. Quit Glowbom, then run uninstall again. Nothing was removed.")
	}
	return func() { unlockStartupFile(file); file.Close() }, nil
}

func trashUninstallApp(home, app string) (string, error) {
	trash := filepath.Join(home, ".Trash")
	if err := os.Mkdir(trash, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(trash)
	if err != nil || !info.IsDir() {
		return "", errors.New("your Trash folder is not a regular directory")
	}
	folder, err := os.MkdirTemp(trash, "Glowbom-uninstall-")
	if err != nil {
		return "", err
	}
	destination := filepath.Join(folder, filepath.Base(app))
	if err := os.Rename(app, destination); err != nil {
		_ = os.Remove(folder)
		return "", err
	}
	return destination, nil
}
