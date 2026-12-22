//go:build linux || darwin

package main

import (
	"testing"

	"github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
)

func startTestWindow(t *testing.T, cmd *pty.Cmd) func() {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return func() { _ = cmd.Process.Signal(unix.SIGHUP) }
}
