//go:build windows

package main

import (
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"

	"golang.org/x/sys/windows"
)

// terminalGuardArg starts the small helper that owns the outer console only
// long enough to undo our terminal modes if this process dies without running
// its exit path (a panic in a background goroutine, a fatal runtime error, or
// an external TerminateProcess). A clean exit writes terminalGuardClean first.
const (
	terminalGuardArg   = "__omp_tabs_terminal_guard"
	terminalGuardClean = byte('k')
	terminalGuardWait  = 500 * time.Millisecond
)

// terminalGuardRestore mirrors outerTerminal.restore()+terminalExitSeq on
// Windows: win32 input mode, mouse tracking, bracketed paste, cursor and
// alternate screen are all undone.
const terminalGuardRestore = dropKeys + terminalExitSeq

type terminalGuard struct {
	cmd *exec.Cmd
	w   *os.File
}

func startTerminalGuard(inMode, outMode uint32) *terminalGuard {
	if os.Getenv("OMP_TABS_NO_TERMINAL_GUARD") == "1" {
		return nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil
	}
	cmd := exec.Command(self,
		terminalGuardArg,
		strconv.FormatUint(uint64(inMode), 10),
		strconv.FormatUint(uint64(outMode), 10),
	)
	cmd.Stdin = r
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil
	}
	_ = r.Close()
	return &terminalGuard{cmd: cmd, w: w}
}

// stop tells the guardian this was a clean exit and waits briefly for it.
func (g *terminalGuard) stop() {
	if g == nil {
		return
	}
	if g.w != nil {
		_, _ = g.w.Write([]byte{terminalGuardClean})
		_ = g.w.Close()
		g.w = nil
	}
	done := make(chan struct{})
	go func() {
		_ = g.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(terminalGuardWait):
		_ = g.cmd.Process.Kill()
	}
}

func terminalGuardMain(args []string) (bool, error) {
	if len(args) == 0 || args[0] != terminalGuardArg {
		return false, nil
	}
	var inMode, outMode uint32
	if len(args) >= 3 {
		if v, err := strconv.ParseUint(args[1], 10, 32); err == nil {
			inMode = uint32(v)
		}
		if v, err := strconv.ParseUint(args[2], 10, 32); err == nil {
			outMode = uint32(v)
		}
	}
	if !guardReadClean(os.Stdin) {
		restoreFromGuard(inMode, outMode)
	}
	return true, nil
}

// guardReadClean reports whether the launcher handed over a normal exit
// marker. EOF or any other byte means it died before cleanup.
func guardReadClean(r io.Reader) bool {
	var b [1]byte
	n, err := r.Read(b[:])
	return err == nil && n == 1 && b[0] == terminalGuardClean
}

func restoreFromGuard(inMode, outMode uint32) {
	out := windows.Handle(os.Stdout.Fd())
	_ = windows.SetConsoleMode(out, outMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT)
	_, _ = io.WriteString(os.Stdout, terminalGuardRestore)
	_ = windows.SetConsoleMode(out, outMode)
	if h, err := openConsoleInput(); err == nil {
		_ = windows.SetConsoleMode(h, inMode)
		_ = windows.CloseHandle(h)
	}
}

func openConsoleInput() (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString("CONIN$")
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(
		name,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		0,
		0,
	)
}
