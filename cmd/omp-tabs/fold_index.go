package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"
)

// Display numbers are local to a group. Keep the last index alongside the
// painted frame so input can carry the identity that the user actually saw.
// Groups and notices themselves are never renumbered within one epoch.
type cardIndex struct {
	Version int            `json:"v"`
	Epoch   string         `json:"epoch"`
	Native  bool           `json:"native"`
	Refs    map[string]int `json:"refs"`
	mtime   time.Time
	size    int64
}

func (a *app) syncCardIndex(t *tab) {
	if t == nil || t.channel == "" {
		return
	}
	path := t.channel + ".cards"
	info, err := os.Stat(path)
	old := t.cards
	if err != nil || (old != nil && old.mtime.Equal(info.ModTime()) && old.size == info.Size()) {
		return
	}
	data, err := os.ReadFile(path)
	var next cardIndex
	if err != nil || json.Unmarshal(data, &next) != nil || next.Version != 1 || !sessionUUID.MatchString(next.Epoch) || next.Refs == nil {
		return
	}
	next.mtime, next.size = info.ModTime(), info.Size()
	t.cards = &next
	if old == nil {
		return
	}
	reset := next.Native || old.Epoch != next.Epoch
	remap := func(ref string) string {
		if reset {
			return ""
		}
		if !strings.Contains(ref, ".") {
			return ref
		}
		id := old.Refs[ref]
		if id == 0 {
			return ""
		}
		if next.Refs[ref] == id {
			return ref
		}
		for label, slot := range next.Refs {
			if slot == id {
				return label
			}
		}
		return ""
	}
	if a.foldDown == t {
		ref, _, _ := strings.Cut(a.foldID, ":")
		if remap(ref) != ref {
			a.foldDown = nil
		}
	}
	a.setCardFocus(t, remap(t.cardFocus))
	t.detailFocus = remap(t.detailFocus)
	if p := t.foldView; p != nil {
		p.ref = remap(p.ref)
		if p.ref == "" {
			t.foldView = nil
		}
	}
	if old.Epoch != next.Epoch {
		t.cancelReadingReplay()
	}
}

func (t *tab) foldPacket(ref, op string) string {
	current := t.cards
	if current == nil { // Legacy extension without an index.
		return op
	}
	if current.Native {
		return ""
	}
	if !strings.Contains(ref, ".") {
		id := current.Refs[ref]
		return "@" + current.Epoch + "/" + strconv.Itoa(id) + "/" + op
	}
	// Resolve the clicked label through the index that produced the rows the
	// user actually sees, then translate that item's stable slot to its label
	// in the current index. While an old frame is kept during replay/waiting,
	// a click on "#2.2" must never toggle a different item now labelled #2.2.
	shown := t.frameCards
	if shown == nil {
		shown = current
	}
	id := shown.Refs[ref]
	if id <= 0 {
		if shown != current {
			return ""
		}
		return ""
	}
	if shown.Epoch != current.Epoch {
		return ""
	}
	label := ref
	if current.Refs[label] != id {
		label = ""
		for l, slot := range current.Refs {
			if slot == id && strings.Contains(l, ".") {
				label = l
				break
			}
		}
		if label == "" {
			return ""
		}
	}
	suffix := ""
	if strings.HasPrefix(op, ref) {
		suffix = op[len(ref):]
	}
	return "@" + current.Epoch + "/" + strconv.Itoa(id) + "/" + label + suffix
}
