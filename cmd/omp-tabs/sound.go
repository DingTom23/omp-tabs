package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/DingTom23/omp-tabs/internal/sound"
)

var playSoundFile = sound.PlayWAV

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
	go sound.PlayQueue(a.chimes, func(cue string) {
		playSoundFile(filepath.Join(dir, "sounds", cue+".wav"))
	})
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
		a.chime(cue)
	}
}

func (a *app) chime(cue string) {
	if a.chimes == nil || a.settings.sound.off {
		return
	}
	select {
	case a.chimes <- cue:
	default:
	}
}

func (t *tab) removeChannel() {
	releaseProcessTree(t)
	t.releaseReservation()
	if t.claim != nil {
		_ = t.claim.Close()
		t.claim = nil
	}
	if t.channel == "" {
		return
	}
	if t.ownerDir != "" && !samePath(filepath.Dir(t.channel), t.ownerDir) {
		return
	}
	removeControlChannel(t.channel)
}
