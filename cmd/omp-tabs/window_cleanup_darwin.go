//go:build darwin

package main

import (
	"time"

	"golang.org/x/sys/unix"
)

func unixProcessStart(pid int) (time.Time, bool) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil {
		return time.Time{}, false
	}
	sec, usec := info.Proc.P_starttime.Unix()
	if sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, usec*1000), true
}
