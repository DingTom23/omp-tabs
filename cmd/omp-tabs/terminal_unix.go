//go:build linux || darwin

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

const ompName = "omp"

// Ask whether the terminal speaks the kitty keyboard protocol. Every terminal
// answers the second query, so its reply means the first got none.
const (
	keyRecords = false
	askKeys    = "\x1b[?u\x1b[c"
	dropKeys   = ""
)

var exitSignals = []os.Signal{unix.SIGHUP, unix.SIGINT, unix.SIGTERM, unix.SIGQUIT, unix.SIGPIPE}

func executable(path string) bool {
	f, err := os.Stat(path)
	return err == nil && f.Mode().IsRegular() && unix.Access(path, unix.X_OK) == nil
}

func size() (int, int, error) {
	return term.GetSize(os.Stdout.Fd())
}

func enterTerminal() (func(), error) {
	// Raw input also disables XON/XOFF so Ctrl+Q reaches the tab switcher.
	fd := os.Stdin.Fd()
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, err
	}
	return func() { _ = term.Restore(fd, state) }, nil
}

func readConsole(in chan<- event) {
	buf := make([]byte, 32768)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			in <- event{data: bytes.Clone(buf[:n]), stamp: traceStamp()}
		}
		if err != nil {
			in <- event{ended: true, err: err, stamp: traceStamp()}
			return
		}
	}
}

func afterStart(p pty.Pty) {
	// Only the child owns the slave after exec. Leaving this end open
	// prevents the master reader from seeing EOF when a tab closes.
	_ = p.(pty.UnixPty).Slave().Close()
}

type processTree struct {
	mu    sync.Mutex
	owned bool
	pgid  int
}

func attachProcessTree(t *tab) error {
	if t == nil || t.process == nil {
		return nil
	}
	t.tree.mu.Lock()
	t.tree.owned = true
	t.tree.pgid = t.process.Pid
	t.tree.mu.Unlock()
	return nil
}

func releaseProcessTree(t *tab) {
	if t == nil {
		return
	}
	t.tree.mu.Lock()
	t.tree.owned = false
	t.tree.pgid = 0
	t.tree.mu.Unlock()
}

func processGroupAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := unix.Kill(-pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

func processTreeStopped(t *tab) bool {
	if t == nil || t.process == nil {
		return true
	}
	if !tabProcessDone(t) {
		return false
	}
	t.tree.mu.Lock()
	owned, pgid := t.tree.owned, t.tree.pgid
	t.tree.mu.Unlock()
	if owned && pgid > 0 && processGroupAlive(pgid) {
		return false
	}
	return true
}

func shutdownTabs(tabs []*tab) error {
	// go-pty starts each command in a new session with its own process group.
	// Tabs whose leader already exited are left untouched so a reused PID can
	// never be signalled. Live tabs get a short SIGHUP grace, then SIGKILL, and
	// shutdownTabs waits until the processes are really gone before returning,
	// so callers may release claims only after that point.
	type target struct {
		t     *tab
		pid   int
		group bool
	}
	var errs []error
	var targets []target
	for _, t := range tabs {
		if t == nil || t.process == nil || t.process.Pid <= 0 {
			continue
		}
		if tabProcessDone(t) {
			continue
		}
		pid := t.process.Pid
		t.tree.mu.Lock()
		owned := t.tree.owned && t.tree.pgid == pid
		t.tree.mu.Unlock()
		group := owned
		if !group {
			if pgid, err := unix.Getpgid(pid); err == nil && pgid == pid {
				group = true
			}
		}
		if group {
			if err := unix.Kill(-pid, unix.SIGHUP); err != nil && !errors.Is(err, unix.ESRCH) {
				errs = append(errs, fmt.Errorf("signal process group %d: %w", pid, err))
			}
		} else if err := t.process.Signal(unix.SIGHUP); err != nil && !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, unix.ESRCH) {
			errs = append(errs, fmt.Errorf("signal process %d: %w", pid, err))
		}
		targets = append(targets, target{t: t, pid: pid, group: group})
	}
	if len(targets) == 0 {
		return errors.Join(errs...)
	}
	alive := func(tg target) bool {
		if tg.group {
			return processGroupAlive(tg.pid)
		}
		if tabProcessDone(tg.t) {
			return false
		}
		if tg.t.done == nil {
			return processAlive(tg.pid)
		}
		return true
	}
	deadline := time.Now().Add(750 * time.Millisecond)
	for {
		remaining := targets[:0]
		for _, tg := range targets {
			if alive(tg) {
				remaining = append(remaining, tg)
			}
		}
		targets = remaining
		if len(targets) == 0 {
			return errors.Join(errs...)
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(min(15*time.Millisecond, max(time.Until(deadline), time.Millisecond)))
	}
	for _, tg := range targets {
		if !alive(tg) {
			continue
		}
		if tg.group {
			if err := unix.Kill(-tg.pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
				errs = append(errs, fmt.Errorf("kill process group %d: %w", tg.pid, err))
			}
		} else if !tabProcessDone(tg.t) {
			if err := tg.t.process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				errs = append(errs, fmt.Errorf("kill process %d: %w", tg.pid, err))
			}
		}
	}
	killDeadline := time.Now().Add(2 * time.Second)
	for {
		remaining := targets[:0]
		for _, tg := range targets {
			if alive(tg) {
				remaining = append(remaining, tg)
			}
		}
		targets = remaining
		if len(targets) == 0 {
			return errors.Join(errs...)
		}
		if !time.Now().Before(killDeadline) {
			for _, tg := range targets {
				errs = append(errs, fmt.Errorf("process %d still running after SIGKILL", tg.pid))
			}
			return errors.Join(errs...)
		}
		time.Sleep(min(15*time.Millisecond, max(time.Until(killDeadline), time.Millisecond)))
	}
}
