//go:build linux || darwin

package main

import (
	"errors"
	"time"

	"golang.org/x/sys/unix"
)

// processAliveResult distinguishes "gone" (ESRCH) from "alive" (including
// EPERM, which means a process exists but belongs to another user). Any other
// error is reported unknown so ownership checks fail closed.
func processAliveResult(pid int) (alive, known bool) {
	if pid <= 0 {
		return false, true
	}
	err := unix.Kill(pid, 0)
	switch {
	case err == nil:
		return true, true
	case errors.Is(err, unix.EPERM):
		return true, true
	case errors.Is(err, unix.ESRCH):
		return false, true
	default:
		return true, false
	}
}

// processStart returns the kernel start time for a Unix process. Linux reads
// /proc/<pid>/stat; macOS reads the kinfo_proc start timeval. Platforms without
// a source return false so callers fall back to a conservative liveness check.
func processStart(pid int) (time.Time, bool) {
	if pid <= 0 {
		return time.Time{}, false
	}
	return unixProcessStart(pid)
}
