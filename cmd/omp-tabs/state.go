package main

import (
	"encoding/json"
	"strings"
	"time"
)

// The extension publishes a small JSON document at channel + ".state":
//
//	{"v":1,"seq":12,"state":"working","mode":"working",
//	 "recent":[{"seq":11,"state":"message"},{"seq":12,"state":"working"}]}
//
// "mode" is the live idle/working/waiting state; "state" is the latest state
// or one-shot event. Recent keeps a short ordered log so events such as
// "message" followed quickly by "working" are not lost between 120ms polls.
type tabStateEntry struct {
	Seq   uint64 `json:"seq"`
	State string `json:"state"`
}

type tabStateDoc struct {
	V      int             `json:"v"`
	Seq    uint64          `json:"seq"`
	State  string          `json:"state"`
	Mode   string          `json:"mode"`
	Recent []tabStateEntry `json:"recent"`
}

// tabLabel returns the shared semantic view of a tab used by the top bar,
// sidebar and overflow markers.
func (a *app) tabLabel(t *tab) label {
	if t == nil {
		return label{}
	}
	l := t.label
	l.dormant = t.dormant
	l.warming = t.warming
	if l.name == "" {
		l.name = t.caption
	}
	if t.buddy {
		l.buddy = true
		l.buddyPaused = t.buddyPaused || a.buddy.Paused
		if a.buddyLoaded {
			l.customName = a.buddyDisplayName()
		}
	}
	subWorking, subWaiting := tabSubsState(t)
	if subWorking {
		l.working = true
	}
	if subWaiting {
		l.stateWaiting = true
	}
	if !a.animNow.IsZero() && subMotionMode(a.settings.appearance.Motion) != "off" && !l.dormant && !(l.buddy && l.buddyPaused) {
		if l.working || l.busy || l.waiting || l.asking || l.stateWaiting {
			l.pulse = barBreathPhase(a.animNow)
		}
		if !t.flashAt.IsZero() && !a.animNow.Before(t.flashAt) {
			if dt := a.animNow.Sub(t.flashAt); dt < barFlashDuration {
				l.flash = 1 - float64(dt)/float64(barFlashDuration)
			}
		}
	}
	return l
}

func tabSubsState(t *tab) (working, waiting bool) {
	if t == nil {
		return false, false
	}
	for i := range t.subs.data.Subs {
		sub := &t.subs.data.Subs[i]
		if sub.Prompt != nil || sub.State == "waiting" {
			waiting = true
		}
		if sub.State == "running" || sub.State == "waiting" || sub.Prompt != nil {
			working = true
		}
	}
	return working, waiting
}

func stateModeOf(state string) string {
	switch state {
	case "idle", "working", "waiting":
		return state
	case "done", "error":
		return "idle"
	default:
		return ""
	}
}

func (a *app) applyStateMode(t *tab, mode string) bool {
	var working, waiting bool
	switch mode {
	case "idle":
	case "working":
		working = true
	case "waiting":
		waiting = true
	default:
		return false
	}
	wasWaiting := t.stateWaiting
	changed := t.working != working || t.stateWaiting != waiting
	t.working, t.stateWaiting = working, waiting
	if waiting && !wasWaiting {
		a.touchAttention(t)
	}
	return changed
}

func (a *app) applyStateEvent(t *tab, state string) bool {
	if t == nil || t.dormant || t.warming {
		return false
	}
	switch state {
	case "done":
		if t != a.active {
			changed := false
			if !t.unread {
				t.unread = true
				t.flashAt = time.Now()
				changed = true
			}
			a.touchAttention(t)
			return changed
		}
	case "error":
		if t != a.active {
			changed := false
			if !t.stateError {
				t.stateError = true
				t.flashAt = time.Now()
				changed = true
			}
			a.touchAttention(t)
			return changed
		}
	case "message":
		if t != a.active {
			changed := false
			if !t.stateMessage {
				t.stateMessage = true
				t.flashAt = time.Now()
				changed = true
			}
			a.touchAttention(t)
			return changed
		}
	}
	return false
}

func (a *app) applyStateBeacon(t *tab, b []byte) {
	if t == nil || t.dormant {
		return
	}
	raw := string(b)
	if raw == t.stateRaw {
		return
	}
	t.stateRaw = raw
	changed := false
	var doc tabStateDoc
	if json.Unmarshal(b, &doc) == nil && doc.V == 1 && doc.Seq > 0 {
		for _, entry := range doc.Recent {
			if entry.Seq <= t.stateSeq {
				continue
			}
			if a.applyStateEvent(t, entry.State) {
				changed = true
			}
			if entry.State == "done" && !t.warming {
				a.queueBuddyTabCompleted(t, entry.Seq)
			}
			t.stateSeq = max(t.stateSeq, entry.Seq)
		}
		if doc.Seq > t.stateSeq {
			if a.applyStateEvent(t, doc.State) {
				changed = true
			}
			if doc.State == "done" && !t.warming {
				a.queueBuddyTabCompleted(t, doc.Seq)
			}
			t.stateSeq = doc.Seq
		}
		mode := doc.Mode
		if mode == "" {
			mode = stateModeOf(doc.State)
		}
		if a.applyStateMode(t, mode) {
			changed = true
		}
	} else {
		state := strings.TrimSpace(raw)
		if a.applyStateEvent(t, state) {
			changed = true
		}
		if a.applyStateMode(t, stateModeOf(state)) {
			changed = true
		}
	}
	if changed {
		a.barDirty = true
		if a.switcher != nil {
			a.dirty = true
		}
	}
}
