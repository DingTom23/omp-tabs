package main

import (
	"testing"
	"unsafe"

	"github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/windows"
)

// Windows Terminal sends key records whenever a console host asks.
const (
	shiftEnter = "\x1b[13;28;13;1;16;1_\x1b[13;28;13;0;16;1_"
	ctrlJ      = "\x1b[74;36;10;1;8;1_\x1b[74;36;10;0;8;1_"
)

func startTestWindow(t *testing.T, cmd *pty.Cmd) func() {
	t.Helper()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lim windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	lim.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&lim)), uint32(unsafe.Sizeof(lim))); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		cmd.Process.Kill()
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err = windows.AssignProcessToJobObject(job, h); err != nil {
		cmd.Process.Kill()
		t.Fatal(err)
	}
	return func() { windows.CloseHandle(job) }
}
