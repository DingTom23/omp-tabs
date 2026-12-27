package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/DingTom23/omp-tabs/internal/sound"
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
	sound.PlayQueue(a.chimes, func(c string) { played = append(played, c) })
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
