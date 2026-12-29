//go:build linux || darwin

package main

import (
	"bytes"
	"errors"
	"os"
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
			in <- event{data: bytes.Clone(buf[:n])}
		}
		if err != nil {
			in <- event{ended: true, err: err}
			return
		}
	}
}

func afterStart(p pty.Pty) {
	// Only the child owns the slave after exec. Leaving this end open
	// prevents the master reader from seeing EOF when a tab closes.
	_ = p.(pty.UnixPty).Slave().Close()
}

func processGroupAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := unix.Kill(-pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

func shutdownTabs(tabs []*tab) {
	// go-pty starts each command in a new session with its own process group.
	// Signal every group first, including tabs whose leader already exited:
	// background children that ignore SIGHUP (or outlive the leader) remain in
	// that group. Then share one grace period and SIGKILL surviving groups.
	var pids []int
	for _, t := range tabs {
		if t.process == nil || t.process.Pid <= 0 {
			continue
		}
		pid := t.process.Pid
		_ = unix.Kill(-pid, unix.SIGHUP)
		select {
		case <-t.done:
		default:
			// Fallback for a leader that somehow left its original group.
			_ = t.process.Signal(unix.SIGHUP)
		}
		if processGroupAlive(pid) {
			pids = append(pids, pid)
		}
	}
	deadline := time.Now().Add(750 * time.Millisecond)
	for len(pids) > 0 && time.Now().Before(deadline) {
		remaining := pids[:0]
		for _, pid := range pids {
			if processGroupAlive(pid) {
				remaining = append(remaining, pid)
			}
		}
		pids = remaining
		if len(pids) == 0 {
			return
		}
		time.Sleep(min(15*time.Millisecond, max(time.Until(deadline), time.Millisecond)))
	}
	for _, pid := range pids {
		if processGroupAlive(pid) {
			_ = unix.Kill(-pid, unix.SIGKILL)
		}
	}
	// Fallback for any leader whose group kill failed.
	for _, t := range tabs {
		if t.process == nil || t.process.Pid <= 0 {
			continue
		}
		select {
		case <-t.done:
		default:
			_ = t.process.Kill()
		}
	}
}
