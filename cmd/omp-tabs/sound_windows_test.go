package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestChimeDelivery(t *testing.T) {
	t.Setenv("PI_NOTIFICATIONS", "")
	t.Setenv("OMP_TABS_SOUND", "off")
	if chimesEnabled() {
		t.Fatal("mute did not work")
	}
	t.Setenv("OMP_TABS_SOUND", "")
	t.Setenv("PI_NOTIFICATIONS", "false")
	if chimesEnabled() {
		t.Fatal("master notifications disabled")
	}
	t.Setenv("PI_NOTIFICATIONS", "")
	if !chimesEnabled() {
		t.Fatal("default silent")
	}
	dir := t.TempDir()
	first := &tab{channel: filepath.Join(dir, "one")}
	second := &tab{channel: filepath.Join(dir, "two")}
	a := &app{tabs: []*tab{first, second}, active: second, chimes: make(chan string, 6)}
	for _, name := range []string{"../bad", "complete", "complete", "ask", "error", "ask"} {
		if err := os.WriteFile(first.channel+".cue", []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		a.checkSounds()
		a.checkSounds()
	}
	close(a.chimes)
	var played []string
	playQueue(a.chimes, func(c string) { played = append(played, c) })
	if fmt.Sprint(played) != "[complete ask error]" || a.active != second {
		t.Fatal(played)
	}
}

func TestAudioFiles(t *testing.T) {
	for _, cue := range []string{"complete", "ask", "error"} {
		wav, err := os.ReadFile(filepath.Join("..", "..", "sounds", cue+".wav"))
		if err != nil {
			t.Fatal(err)
		}
		if len(wav) < 120000 || len(wav) > 240000 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" ||
			binary.LittleEndian.Uint16(wav[20:]) != 1 || binary.LittleEndian.Uint16(wav[22:]) != 2 ||
			binary.LittleEndian.Uint32(wav[24:]) != 48000 || binary.LittleEndian.Uint16(wav[34:]) != 16 {
			t.Fatal(cue, "invalid PCM audio")
		}
	}
}

func TestSilentWinMM(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_WINMM") == "" {
		t.Skip("set OMP_TABS_TEST_WINMM to check local playback with zeroed PCM")
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "sounds", "complete.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b[36:40]) != "data" {
		t.Fatal("unexpected wav layout")
	}
	clear(b[44:])
	path := filepath.Join(t.TempDir(), "静音.wav")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if !playWAV(path) {
		t.Fatal("WinMM declined a silent stereo WAV")
	}
}
