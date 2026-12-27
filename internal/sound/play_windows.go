package sound

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var playSoundW = windows.NewLazySystemDLL("winmm.dll").NewProc("PlaySoundW")

// Synchronous WinMM playback runs only on the sound goroutine. NODEFAULT
// avoids a surprise Windows error beep if the user removes an individual WAV.
func PlayWAV(path string) bool {
	const sndFilename = 0x20000
	const sndNoDefault = 0x2
	name, err := windows.UTF16PtrFromString(path)
	if err != nil || playSoundW.Find() != nil {
		return false
	}
	r, _, _ := playSoundW.Call(uintptr(unsafe.Pointer(name)), 0, sndFilename|sndNoDefault)
	return r != 0
}
