//go:build linux || darwin

package main

import (
	"bytes"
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

func shutdownTabs(tabs []*tab) {
	// go-pty starts each command in a new session with its own process group.
	// Signal all groups first and share one grace period across the window.
	var live []*tab
	for _, t := range tabs {
		if t.process == nil {
			continue
		}
		select {
		case <-t.done:
		default:
			_ = unix.Kill(-t.process.Pid, unix.SIGHUP)
			live = append(live, t)
		}
	}
	deadline := time.Now().Add(750 * time.Millisecond)
	for _, t := range live {
		select {
		case <-t.done:
		case <-time.After(time.Until(deadline)):
			_ = t.process.Kill()
		}
	}
}
