//go:build linux || darwin

package main

import (
	"testing"

	"github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
)

// What a terminal with the kitty keyboard protocol sends.
const (
	shiftEnter = "\x1b[13;2u"
	ctrlJ      = "\x1b[106;5u"
)

func startTestWindow(t *testing.T, cmd *pty.Cmd) func() {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return func() { _ = cmd.Process.Signal(unix.SIGHUP) }
}
