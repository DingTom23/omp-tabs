package main

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

const lockBusy = windows.ERROR_LOCK_VIOLATION

func stateHome() (string, error)   { return os.UserCacheDir() }
func workspaceKey(s string) string { return strings.ToLower(s) }
func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
