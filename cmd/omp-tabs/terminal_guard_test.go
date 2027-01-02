//go:build windows

package main

import (
	"os"
	"strings"
	"testing"
)

func TestGuardReadClean(t *testing.T) {
	if !guardReadClean(strings.NewReader("k")) {
		t.Fatal("clean exit marker must skip restoration")
	}
	if guardReadClean(strings.NewReader("")) {
		t.Fatal("EOF means the launcher died without cleanup")
	}
	if guardReadClean(strings.NewReader("x")) {
		t.Fatal("only the clean exit marker skips restoration")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.Write([]byte{terminalGuardClean}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if !guardReadClean(r) {
		t.Fatal("clean marker over a pipe must skip restoration")
	}
}

func TestTerminalGuardMainIgnoresNormalArgs(t *testing.T) {
	handled, _ := terminalGuardMain([]string{"--version"})
	if handled {
		t.Fatal("normal CLI arguments must not start guardian mode")
	}
}

func TestTerminalGuardRestoreLeavesNoLeakedModes(t *testing.T) {
	for _, seq := range []string{
		"\x1b[?9001l", "\x1b[?2004l", "\x1b[?1006l", "\x1b[?1003l", "\x1b[?1002l", "\x1b[?25h", "\x1b[?1049l",
	} {
		if !strings.Contains(terminalGuardRestore, seq) {
			t.Fatalf("guard restore is missing %q: %q", seq, terminalGuardRestore)
		}
	}
}
