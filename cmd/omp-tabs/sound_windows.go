package main

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var playSoundW = windows.NewLazySystemDLL("winmm.dll").NewProc("PlaySoundW")
var playSoundFile = playWAV

// Synchronous WinMM playback runs only on the sound goroutine. NODEFAULT
// avoids a surprise Windows error beep if the user removes an individual WAV.
func playWAV(path string) bool {
	const sndFilename = 0x20000
	const sndNoDefault = 0x2
	name, err := windows.UTF16PtrFromString(path)
	if err != nil || playSoundW.Find() != nil {
		return false
	}
	r, _, _ := playSoundW.Call(uintptr(unsafe.Pointer(name)), 0, sndFilename|sndNoDefault)
	return r != 0
}

func chimesEnabled() bool {
	for _, k := range []string{"OMP_TABS_SOUND", "PI_NOTIFICATIONS"} {
		switch strings.ToLower(strings.TrimSpace(os.Getenv(k))) {
		case "off", "0", "false":
			return false
		}
	}
	return true
}

func (a *app) startSound(dir string) {
	if !chimesEnabled() {
		return
	}
	a.chimes = make(chan string, 6)
	go playQueue(a.chimes, func(cue string) {
		playSoundFile(filepath.Join(dir, "sounds", cue+".wav"))
	})
}

// Several sessions can settle together. Merge concurrent copies of the same
// cue, but keep distinct notifications in order, without blocking the UI.
func playQueue(in <-chan string, play func(string)) {
	for cue := range in {
		seen := map[string]bool{cue: true}
		batch := []string{cue}
		for i := 0; i < len(batch); i++ {
			play(batch[i])
			for len(in) > 0 {
				next := <-in
				if !seen[next] {
					seen[next] = true
					batch = append(batch, next)
				}
			}
		}
	}
}

func (a *app) checkSounds() {
	if a.chimes == nil {
		return
	}
	for _, t := range a.tabs {
		if t.dormant {
			continue
		}
		path := t.channel + ".cue"
		if _, err := os.Stat(path); err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || os.Remove(path) != nil {
			continue
		}
		cue := string(data)
		switch cue {
		case "complete", "ask", "error":
		default:
			continue
		}
		select {
		case a.chimes <- cue:
		default:
		}
	}
}

func (t *tab) removeChannel() {
	_ = os.Remove(t.channel)
	_ = os.Remove(t.channel + ".cue")
	_ = os.Remove(t.channel + ".cue.tmp")
	_ = os.Remove(t.channel + ".fold")
	_ = os.Remove(t.channel + ".fold.read")
	for _, suffix := range []string{".id", ".id.tmp", ".history", ".history.tmp", ".toggle", ".toggle.tmp", ".list", ".watch", ".activity"} {
		_ = os.Remove(t.channel + suffix)
	}
}
