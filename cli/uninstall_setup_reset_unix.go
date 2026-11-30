//go:build !windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const desktopSetupResetFile = "onboarding-reset.json"

type desktopSetupReset struct {
	directory *os.File
	temporary string
}

// The app consumes this token once. It never needs to edit WebKit's storage files.
func prepareDesktopSetupReset(home string) (*desktopSetupReset, error) {
	root, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(root) || root == string(filepath.Separator) {
		return nil, errors.New("could not locate your home folder")
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("could not open your home folder")
	}
	for _, name := range []string{"Library", "Application Support", "com.glowbom.desktop"} {
		next, openErr := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if openErr != nil {
			return nil, errors.New("the Desktop data path is not a regular directory")
		}
		fd = next
	}
	reset := &desktopSetupReset{directory: os.NewFile(uintptr(fd), "Glowbom Desktop data")}
	if err := reset.validateDestination(); err != nil {
		reset.close()
		return nil, err
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		reset.close()
		return nil, errors.New("could not create a setup reset token")
	}
	id := hex.EncodeToString(token)
	temporary := ".onboarding-reset-" + id
	fileFD, err := unix.Openat(fd, temporary, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		reset.close()
		return nil, errors.New("could not prepare the setup reset file")
	}
	reset.temporary = temporary
	file := os.NewFile(uintptr(fileFD), reset.temporary)
	data, _ := json.Marshal(struct {
		Version int    `json:"version"`
		Token   string `json:"token"`
	}{Version: 1, Token: id})
	_, writeErr := file.Write(append(data, '\n'))
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		reset.close()
		return nil, errors.New("could not save the setup reset file")
	}
	return reset, nil
}

func (reset *desktopSetupReset) validateDestination() error {
	var info unix.Stat_t
	err := unix.Fstatat(int(reset.directory.Fd()), desktopSetupResetFile, &info, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Size > 512 {
		return errors.New("the Desktop setup reset path is not a small regular file")
	}
	return nil
}

func (reset *desktopSetupReset) commit() error {
	if err := reset.validateDestination(); err != nil {
		return err
	}
	fd := int(reset.directory.Fd())
	if err := unix.Renameat(fd, reset.temporary, fd, desktopSetupResetFile); err != nil {
		return fmt.Errorf("could not publish the setup reset file: %w", err)
	}
	reset.temporary = ""
	return nil
}

func (reset *desktopSetupReset) close() {
	if reset.directory == nil {
		return
	}
	if reset.temporary != "" {
		_ = unix.Unlinkat(int(reset.directory.Fd()), reset.temporary, 0)
	}
	_ = reset.directory.Close()
	reset.directory = nil
}
