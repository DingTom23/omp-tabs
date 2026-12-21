package main

import (
	"errors"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var writeSelectedText = copyUnicode

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	getConsoleWindow = kernel32.NewProc("GetConsoleWindow")
	openClipboard    = user32.NewProc("OpenClipboard")
	emptyClipboard   = user32.NewProc("EmptyClipboard")
	setClipboardData = user32.NewProc("SetClipboardData")
	closeClipboard   = user32.NewProc("CloseClipboard")
	allocGlobal      = kernel32.NewProc("GlobalAlloc")
	freeGlobal       = kernel32.NewProc("GlobalFree")
	lockGlobal       = kernel32.NewProc("GlobalLock")
	unlockGlobal     = kernel32.NewProc("GlobalUnlock")
	moveMemory       = kernel32.NewProc("RtlMoveMemory")
)

// A real clipboard write is only reached from an explicit copy gesture.
// Keep the Win32 owner and all operations on one thread. No shell or paste.
func copyUnicode(text string) error {
	if text == "" {
		return errors.New("empty selection")
	}
	units, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd, _, err := getConsoleWindow.Call()
	if hwnd == 0 {
		return err
	}
	size := uintptr(len(units) * 2)
	const gmemMoveable = 2
	mem, _, err := allocGlobal.Call(gmemMoveable, size)
	if mem == 0 {
		return err
	}
	defer func() {
		if mem != 0 {
			freeGlobal.Call(mem)
		}
	}()
	ptr, _, err := lockGlobal.Call(mem)
	if ptr == 0 {
		return err
	}
	moveMemory.Call(ptr, uintptr(unsafe.Pointer(&units[0])), size)
	unlockGlobal.Call(mem)

	for i := 0; i < 8; i++ {
		ok, _, openErr := openClipboard.Call(hwnd)
		if ok != 0 {
			defer closeClipboard.Call()
			if ok, _, err = emptyClipboard.Call(); ok == 0 {
				return err
			}
			const cfUnicodeText = 13
			if ok, _, err = setClipboardData.Call(cfUnicodeText, mem); ok == 0 {
				return err
			}
			mem = 0 // the clipboard owns this handle after a successful transfer
			return nil
		}
		err = openErr
		time.Sleep(8 * time.Millisecond)
	}
	return err
}
