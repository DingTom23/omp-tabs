//go:build windows

package main

import (
	"time"

	"golang.org/x/sys/windows"
)

// processAliveResult reports whether pid exists and whether the probe could
// determine that reliably. Exit-code and access errors count as alive so
// cleanup never deletes state from a running process.
func processAliveResult(pid int) (alive, known bool) {
	if pid <= 0 {
		return false, true
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		if err == windows.ERROR_INVALID_PARAMETER {
			return false, true
		}
		if err == windows.ERROR_ACCESS_DENIED {
			return true, true
		}
		return true, false
	}
	defer windows.CloseHandle(h)
	status, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return true, false
	}
	if status == windows.WAIT_OBJECT_0 {
		return false, true
	}
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err == nil && code != 259 { // STILL_ACTIVE
		return false, true
	}
	return true, true
}

// processStart returns the exact creation time for a Windows process. It is
// the identity check that prevents a reused PID from being mistaken for the
// process this roster entry once recorded.
func processStart(pid int) (time.Time, bool) {
	if pid <= 0 {
		return time.Time{}, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(h)
	return processStartHandle(h)
}

func processStartHandle(h windows.Handle) (time.Time, bool) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, false
	}
	nsec := creation.Nanoseconds()
	if nsec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, nsec), true
}
