//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Bind the process to a non-inheritable job at creation. Starting it first and
// assigning it later leaves a window where short-lived launchers can escape
// accounting. There is deliberately no fallback to running outside the job.
const procThreadAttributeJobList = 0x0002000d

var updateConsoleAttribute = kernel32.NewProc("UpdateProcThreadAttribute")

type managedProcess struct {
	job  windows.Handle
	done chan struct{}
	code uint32
	err  error
}

func newJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// Exactly one of the output pipe and the ConPTY handle must be provided.
func startManaged(ctx context.Context, exe, line, dir string, output *os.File, console uintptr) (*managedProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if (output == nil) == (console == 0) {
		return nil, errors.New("invalid terminal handles")
	}
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	cmdline, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return nil, err
	}
	var cwd *uint16
	if dir != "" {
		cwd, err = windows.UTF16PtrFromString(dir)
		if err != nil {
			return nil, err
		}
	}
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	job, err := newJob()
	if err != nil {
		return nil, fmt.Errorf("create process job: %w", err)
	}
	defer func() {
		if job != 0 {
			windows.CloseHandle(job)
		}
	}()
	if err = attrs.Update(procThreadAttributeJobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return nil, fmt.Errorf("bind process job: %w", err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Do not inherit the parent console streams when the parent itself has a console.
	si.Flags = windows.STARTF_USESTDHANDLES
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT)
	if console != 0 {
		// Unlike JOB_LIST the pseudo console attribute takes the handle itself.
		if ok, _, e := updateConsoleAttribute.Call(uintptr(unsafe.Pointer(attrs.List())), 0, windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, console, unsafe.Sizeof(console), 0, 0); ok == 0 {
			return nil, fmt.Errorf("attach console: %w", e)
		}
	} else {
		flags |= windows.CREATE_NO_WINDOW
		nul, e := os.Open(os.DevNull)
		if e != nil {
			return nil, e
		}
		defer nul.Close()
		self := windows.CurrentProcess()
		var handles [2]windows.Handle
		for i, f := range []*os.File{nul, output} {
			if err = windows.DuplicateHandle(self, windows.Handle(f.Fd()), self, &handles[i], 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
				return nil, err
			}
			defer windows.CloseHandle(handles[i])
		}
		if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
			return nil, err
		}
		si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[1]
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	var pi windows.ProcessInformation
	err = windows.CreateProcess(app, cmdline, nil, nil, output != nil, flags, nil, cwd, &si.StartupInfo, &pi)
	runtime.KeepAlive(attrs)
	if err != nil {
		return nil, fmt.Errorf("start in process job: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	p := &managedProcess{job: job, done: make(chan struct{})}
	job = 0 // p owns the job, its waiter owns the process handle
	go func() {
		defer close(p.done)
		defer windows.CloseHandle(pi.Process)
		_, p.err = windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		if p.err == nil {
			p.err = windows.GetExitCodeProcess(pi.Process, &p.code)
		}
	}()
	return p, nil
}

func activeInJob(job windows.Handle) (uint32, error) {
	// JOBOBJECT_BASIC_ACCOUNTING_INFORMATION
	var info struct {
		Times                                                            [4]int64
		PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
	}
	err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return info.ActiveProcesses, err
}

// Always close the final handle, even when explicit termination fails. Report
// errors rather than promising that unverified cleanup succeeded.
func stopJob(job windows.Handle) (err error) {
	if job == 0 {
		return errors.New("missing process job")
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(job)) }()
	if err = windows.TerminateJobObject(job, 1); err != nil {
		return fmt.Errorf("terminate job: %w", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		n, e := activeInJob(job)
		if e != nil {
			return fmt.Errorf("check job termination: %w", e)
		}
		if n == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d processes still active", n)
		}
		time.Sleep(15 * time.Millisecond)
	}
}
