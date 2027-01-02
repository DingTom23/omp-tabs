package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/windows"
)

const ompName = "omp.exe"

// Ask the console for whole key records, as OMP does when it runs alone.
const (
	keyRecords = true
	askKeys    = "\x1b[?9001h"
	dropKeys   = "\x1b[?9001l"
)

// SIGTERM is CTRL_CLOSE_EVENT, the console window closing. Listening is
// what lets cleanup ask each session to exit before Windows tears the
// console down. Otherwise the runtime's handler returns at once, the
// children die with the console, and the next open records the turn as
// abandoned.
var exitSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

func executable(path string) bool {
	f, err := os.Stat(path)
	return err == nil && f.Mode().IsRegular() && strings.EqualFold(filepath.Ext(path), ".exe")
}

type processTree struct {
	mu  sync.Mutex
	job windows.Handle
}

// attachProcessTree binds the tab process to a kill-on-close job so the whole
// tree (OMP and its child terminals/agents) can be terminated by handle, never
// by a possibly reused PID.
func attachProcessTree(t *tab) error {
	if t == nil || t.process == nil {
		return nil
	}
	job, err := newJob()
	if err != nil {
		return fmt.Errorf("create process job: %w", err)
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(t.process.Pid))
	if err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf("open process for job: %w", err)
	}
	if status, waitErr := windows.WaitForSingleObject(h, 0); waitErr == nil && status == windows.WAIT_OBJECT_0 {
		// The process already exited; nothing to track.
		windows.CloseHandle(h)
		windows.CloseHandle(job)
		return nil
	}
	err = windows.AssignProcessToJobObject(job, h)
	windows.CloseHandle(h)
	if err != nil {
		windows.CloseHandle(job)
		return fmt.Errorf("assign process job: %w", err)
	}
	t.tree.mu.Lock()
	old := t.tree.job
	t.tree.job = job
	t.tree.mu.Unlock()
	if old != 0 {
		windows.CloseHandle(old)
	}
	return nil
}

func releaseProcessTree(t *tab) {
	if t == nil {
		return
	}
	t.tree.mu.Lock()
	job := t.tree.job
	t.tree.job = 0
	t.tree.mu.Unlock()
	if job != 0 {
		// KILL_ON_JOB_CLOSE also sweeps any descendants left behind.
		_ = windows.CloseHandle(job)
	}
}

func waitTabDone(t *tab, deadline time.Time) bool {
	if t == nil || t.done == nil {
		return tabProcessDone(t)
	}
	for {
		select {
		case <-t.done:
			return true
		default:
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func processTreeStopped(t *tab) bool {
	if t == nil {
		return true
	}
	t.tree.mu.Lock()
	defer t.tree.mu.Unlock()
	if t.tree.job != 0 {
		n, err := activeInJob(t.tree.job)
		if err != nil {
			return tabProcessDone(t)
		}
		return n == 0
	}
	return t.process == nil || tabProcessDone(t)
}

func shutdownTabs(tabs []*tab) error {
	var errs []error
	for _, t := range tabs {
		if t == nil || t.process == nil {
			continue
		}
		if err := shutdownTab(t); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func shutdownTab(t *tab) error {
	t.tree.mu.Lock()
	job := t.tree.job
	if job != 0 {
		err := windows.TerminateJobObject(job, 1)
		if err == nil {
			deadline := time.Now().Add(3 * time.Second)
			for {
				n, e := activeInJob(job)
				if e != nil {
					err = fmt.Errorf("query process job: %w", e)
					break
				}
				if n == 0 {
					break
				}
				if !time.Now().Before(deadline) {
					err = fmt.Errorf("%d processes still active", n)
					break
				}
				time.Sleep(15 * time.Millisecond)
			}
		}
		t.tree.mu.Unlock()
		if err != nil {
			return fmt.Errorf("stop process tree %d: %w", t.process.Pid, err)
		}
		// The job accounting already proved every process exited; let the
		// pump's Wait close done for state consistency.
		waitTabDone(t, time.Now().Add(500*time.Millisecond))
		return nil
	}
	t.tree.mu.Unlock()
	if tabProcessDone(t) {
		// Already exited and not backed by a job: never touch a reused PID.
		return nil
	}
	if err := t.process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("kill process %d: %w", t.process.Pid, err)
	}
	waitTabDone(t, time.Now().Add(2*time.Second))
	return nil
}

func afterStart(pty.Pty) {}
func enterTerminal() (func(), error) {
	var inMode, outMode uint32
	var err error
	if err = windows.GetConsoleMode(windows.Stdin, &inMode); err != nil {
		return nil, err
	}
	if err = windows.GetConsoleMode(windows.Stdout, &outMode); err != nil {
		return nil, err
	}
	if err = windows.SetConsoleMode(windows.Stdout, outMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT|windows.DISABLE_NEWLINE_AUTO_RETURN); err != nil {
		return nil, err
	}

	if err = windows.SetConsoleMode(windows.Stdin, windows.ENABLE_EXTENDED_FLAGS|windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_MOUSE_INPUT|windows.ENABLE_WINDOW_INPUT); err != nil {
		_ = windows.SetConsoleMode(windows.Stdout, outMode)
		return nil, err
	}
	guard := startTerminalGuard(inMode, outMode)
	return func() {
		_ = windows.SetConsoleMode(windows.Stdin, inMode)
		_ = windows.SetConsoleMode(windows.Stdout, outMode)
		guard.stop()
	}, nil
}
func size() (int, int, error) {
	var info windows.ConsoleScreenBufferInfo
	err := windows.GetConsoleScreenBufferInfo(windows.Stdout, &info)
	return int(info.Window.Right - info.Window.Left + 1), int(info.Window.Bottom - info.Window.Top + 1), err
}
func readConsole(in chan<- event) {
	buf := make([]uint16, 8192)
	var lead uint16
	for {
		var n uint32
		err := windows.ReadConsole(windows.Stdin, &buf[0], uint32(len(buf)), &n, nil)
		if err != nil || n == 0 {
			if err == nil {
				err = io.EOF
			}
			in <- event{err: err, ended: true, stamp: traceStamp()}
			return
		}
		data := buf[:n]
		if lead != 0 {
			data = append([]uint16{lead}, data...)
			lead = 0
		}
		if last := data[len(data)-1]; last >= 0xd800 && last <= 0xdbff {
			lead = last
			data = data[:len(data)-1]
		}
		if len(data) > 0 {
			in <- event{data: []byte(string(utf16.Decode(data))), stamp: traceStamp()}
		}
	}
}
