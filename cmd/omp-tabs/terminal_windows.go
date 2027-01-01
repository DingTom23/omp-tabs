package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
func afterStart(pty.Pty)  {}
func shutdownTabs([]*tab) {}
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
	return func() {
		_ = windows.SetConsoleMode(windows.Stdin, inMode)
		_ = windows.SetConsoleMode(windows.Stdout, outMode)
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
			in <- event{err: err, ended: true}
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
			in <- event{data: []byte(string(utf16.Decode(data)))}
		}
	}
}
