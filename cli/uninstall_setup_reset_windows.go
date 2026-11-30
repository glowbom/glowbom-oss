//go:build windows

package main

import "errors"

type desktopSetupReset struct{}

func prepareDesktopSetupReset(string) (*desktopSetupReset, error) {
	return nil, errors.New("Desktop app removal is only available on macOS")
}

func (*desktopSetupReset) commit() error { return nil }
func (*desktopSetupReset) close()        {}
