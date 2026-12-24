//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Bind the process to a non-inheritable job before it runs any code: create it
// suspended, assign it, then resume. Assigning a running process leaves a window
// where short-lived launchers can escape accounting; a suspended one can't start
// anything. PROC_THREAD_ATTRIBUTE_JOB_LIST would do the same in one call, but
// Windows refuses it with "Access is denied" for packaged apps, such as pwsh
// from the Microsoft Store, whether started through its alias or its real path.
// There is deliberately no fallback to running outside the job.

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

// Exactly one of the output pipe and the ConPTY handle must be provided. A nil
// env inherits this process's environment.
func startManaged(ctx context.Context, exe, line, dir string, env []string, output *os.File, console uintptr) (*managedProcess, error) {
	if (output == nil) == (console == 0) {
		return nil, errors.New("invalid terminal handles")
	}
	if console != 0 {
		return startInJob(ctx, exe, line, dir, env, nil, console)
	}
	nul, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer nul.Close()
	return startInJob(ctx, exe, line, dir, env, &[3]*os.File{nul, output, output}, 0)
}

// withEnv returns env with name set to value, replacing any spelling of it.
func withEnv(env []string, name, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, name) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, name+"="+value)
}

// startInJob starts exe inside a new job, wired to either stdin, stdout and
// stderr or a ConPTY. A nil env inherits this process's environment.
func startInJob(ctx context.Context, exe, line, dir string, env []string, stdio *[3]*os.File, console uintptr) (*managedProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if (stdio == nil) == (console == 0) {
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
	var block *uint16
	if env != nil {
		if block, err = envBlock(env); err != nil {
			return nil, err
		}
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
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
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Do not inherit the parent console streams when the parent itself has a console.
	si.Flags = windows.STARTF_USESTDHANDLES
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	if console != 0 {
		// The pseudo console attribute takes the handle itself, not a pointer to it.
		if ok, _, e := updateConsoleAttribute.Call(uintptr(unsafe.Pointer(attrs.List())), 0, windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, console, unsafe.Sizeof(console), 0, 0); ok == 0 {
			return nil, fmt.Errorf("attach console: %w", e)
		}
	} else {
		flags |= windows.CREATE_NO_WINDOW
		self := windows.CurrentProcess()
		var handles [3]windows.Handle
		for i, f := range stdio {
			if err = windows.DuplicateHandle(self, windows.Handle(f.Fd()), self, &handles[i], 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
				return nil, err
			}
			defer windows.CloseHandle(handles[i])
		}
		if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
			return nil, err
		}
		si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[2]
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	var pi windows.ProcessInformation
	err = windows.CreateProcess(app, cmdline, nil, nil, stdio != nil, flags, block, cwd, &si.StartupInfo, &pi)
	runtime.KeepAlive(attrs)
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", filepath.Base(exe), err)
	}
	if err = windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
		return nil, fmt.Errorf("assign process job: %w", err)
	}
	// From here closing the job ends the process, should resuming fail.
	_, err = windows.ResumeThread(pi.Thread)
	windows.CloseHandle(pi.Thread)
	if err != nil {
		windows.CloseHandle(pi.Process)
		return nil, fmt.Errorf("resume process: %w", err)
	}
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

// envBlock lays out an environment for CreateProcess: NUL-separated
// "name=value" strings, ended by an empty one.
func envBlock(env []string) (*uint16, error) {
	var b []uint16
	for _, kv := range env {
		if strings.IndexByte(kv, 0) >= 0 || !strings.Contains(kv, "=") {
			return nil, fmt.Errorf("invalid environment entry %q", kv)
		}
		b = append(b, windows.StringToUTF16(kv)...)
	}
	b = append(b, 0)
	if len(b) == 1 {
		b = append(b, 0)
	}
	return &b[0], nil
}
