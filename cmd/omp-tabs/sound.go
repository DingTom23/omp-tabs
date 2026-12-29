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
	t.releaseReservation()
	if t.claim != nil {
		_ = t.claim.Close()
		t.claim = nil
	}
	for _, suffix := range []string{".peek", ".peek.tmp", ".query", ".query.tmp", ".answer", ".answer.tmp", ".look", ".look.tmp", ".look.read", ".buddy", ".buddy.tmp", ".tree", ".state", ".state.tmp"} {
		_ = os.Remove(t.channel + suffix)
	}
	if dir := filepath.Dir(t.channel); dir != "" && dir != "." {
		if entries, err := os.ReadDir(dir); err == nil {
			base := filepath.Base(t.channel)
			for _, prefix := range []string{base + ".subcmd.", base + ".vcmd."} {
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), prefix) {
						_ = os.Remove(filepath.Join(dir, entry.Name()))
					}
				}
			}
		}
	}
	_ = os.Remove(t.channel)
	_ = os.Remove(t.channel + ".cue")
	_ = os.Remove(t.channel + ".cue.tmp")
	_ = os.Remove(t.channel + ".fold")
	_ = os.Remove(t.channel + ".fold.read")
	_ = os.Remove(t.channel + ".cards")
	_ = os.Remove(t.channel + ".cards.tmp")
	for _, suffix := range []string{".id", ".id.tmp", ".history", ".history.tmp", ".toggle", ".toggle.tmp", ".list", ".watch", ".activity", ".state", ".state.tmp", ".catalog", ".library", ".library.tmp", ".insert", ".insert.read", ".role", ".role.tmp", ".subs", ".subs.tmp", ".voice", ".voice.tmp"} {
		_ = os.Remove(t.channel + suffix)
	}
}
