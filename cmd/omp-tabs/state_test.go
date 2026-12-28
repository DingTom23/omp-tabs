package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestStateBeaconEventsAndPendingClearing(t *testing.T) {
	tabs := []*tab{
		{id: newID(), label: label{number: 1, name: "Active"}},
		{id: newID(), label: label{number: 2, name: "Background"}},
	}
	a := &app{tabs: tabs, active: tabs[0], current: 0}
	apply := func(target *tab, seq int, state, mode string, recent ...tabStateEntry) {
		t.Helper()
		doc := tabStateDoc{V: 1, Seq: uint64(seq), State: state, Mode: mode, Recent: recent}
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		a.applyStateBeacon(target, b)
	}
	active, bg := tabs[0], tabs[1]

	// message followed immediately by working in the same poll keeps both.
	before := a.barDirty
	apply(bg, 2, "working", "working",
		tabStateEntry{Seq: 1, State: "message"},
		tabStateEntry{Seq: 2, State: "working"},
	)
	if !bg.stateMessage || !bg.working || bg.unread || bg.stateError {
		t.Fatalf("background message/working lost: %+v", bg.label)
	}
	if before && !a.barDirty {
		t.Fatal("state change did not invalidate the bar")
	}

	// Re-reading the same file is a no-op.
	a.barDirty = false
	apply(bg, 2, "working", "working",
		tabStateEntry{Seq: 1, State: "message"},
		tabStateEntry{Seq: 2, State: "working"},
	)
	if a.barDirty {
		t.Fatal("unchanged state beacon invalidated the bar")
	}

	// Error and done latch independently until viewed; live mode goes idle.
	apply(bg, 3, "error", "idle", tabStateEntry{Seq: 3, State: "error"})
	if !bg.stateError || bg.working || bg.stateWaiting || !bg.stateMessage {
		t.Fatalf("error state wrong: %+v", bg.label)
	}
	apply(bg, 4, "done", "idle", tabStateEntry{Seq: 4, State: "done"})
	if !bg.unread || !bg.stateError || !bg.stateMessage {
		t.Fatalf("done state cleared pending markers: %+v", bg.label)
	}

	// Live waiting is realtime, not a pending-view event.
	apply(bg, 5, "waiting", "waiting", tabStateEntry{Seq: 5, State: "waiting"})
	if !bg.stateWaiting || bg.working {
		t.Fatalf("waiting mode wrong: %+v", bg.label)
	}
	mark, color, rank := statusOf(a.tabLabel(bg))
	if mark != "!" || color != stateAmber || rank != 2 {
		t.Fatalf("waiting should outrank pending error: %s %s %d", mark, color, rank)
	}
	apply(bg, 6, "idle", "idle", tabStateEntry{Seq: 6, State: "idle"})
	mark, color, rank = statusOf(a.tabLabel(bg))
	if mark != "◆" || color != stateRed || rank != 3 {
		t.Fatalf("pending error priority wrong after waiting clears: %s %s %d", mark, color, rank)
	}

	// Events for the active tab never become pending-view markers, but they
	// still update its live mode.
	apply(active, 7, "message", "working", tabStateEntry{Seq: 7, State: "message"})
	if active.stateMessage || active.stateError || active.unread || !active.working {
		t.Fatalf("active message latched or mode missing: %+v", active.label)
	}
	apply(active, 8, "error", "idle", tabStateEntry{Seq: 8, State: "error"})
	if active.stateError || active.working {
		t.Fatalf("active error latched or mode stale: %+v", active.label)
	}

	// Selecting the background tab clears only pending-view markers and keeps
	// realtime waiting/working state intact.
	apply(bg, 9, "waiting", "waiting", tabStateEntry{Seq: 9, State: "waiting"})
	a.selectTab(1)
	if a.active != bg || bg.stateError || bg.stateMessage || bg.unread {
		t.Fatalf("selection did not clear pending markers: %+v", bg.label)
	}
	if !bg.stateWaiting || bg.working {
		t.Fatalf("selection cleared realtime state: %+v", bg.label)
	}
}

func TestRetitleDoesNotPolluteBeaconSemantics(t *testing.T) {
	bg := &tab{label: label{number: 2, name: "Bg"}}
	a := &app{tabs: []*tab{{label: label{number: 1, name: "Active"}}, bg}, active: &tab{}, current: 1}

	// Without a .state beacon, the old title heuristic remains as fallback.
	a.retitle(bg, "π ⠇ Bg")
	a.retitle(bg, "π > Bg")
	if !bg.unread {
		t.Fatal("title fallback should still mark a background completion")
	}

	// Once the beacon has reported (stateSeq > 0), busy->idle and waiting
	// titles must not synthesize a green completion marker.
	bg.unread, bg.stateSeq = false, 1
	a.retitle(bg, "π ⠇ Bg")
	a.retitle(bg, "π > Bg")
	if bg.unread {
		t.Fatal("busy->idle title polluted beacon-backed completion state")
	}
	bg.unread = false
	a.retitle(bg, "π ⠇ Bg")
	a.retitle(bg, "π ! Bg")
	if bg.unread {
		t.Fatal("waiting title polluted beacon-backed completion state")
	}
}

func TestStateBeaconTruncatedLogPlainFallbackAndPoll(t *testing.T) {
	dir := t.TempDir()
	channel := filepath.Join(dir, "1.close")
	bg := &tab{id: newID(), channel: channel, label: label{number: 2, name: "Bg"}}
	other := &tab{id: newID(), label: label{number: 1, name: "Other"}}
	a := &app{controlDir: dir, tabs: []*tab{bg}, active: other}

	write := func() {
		t.Helper()
		doc := tabStateDoc{
			V: 1, Seq: 10, State: "error", Mode: "idle",
			Recent: []tabStateEntry{{Seq: 9, State: "working"}},
		}
		b, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(channel+".state", b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	a.pollPanel()
	if !bg.stateError || bg.working || bg.stateWaiting {
		// The fallback doc.State=error applies when recent skipped its seq.
		t.Fatalf("truncated log did not apply latest state: %+v", bg.label)
	}
	if err := os.WriteFile(channel+".state", []byte("message"), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if !bg.stateMessage {
		t.Fatalf("plain message fallback failed: %+v", bg.label)
	}
	if _, err := os.Stat(channel + ".state"); err != nil {
		t.Fatalf("pollPanel removed persistent .state: %v", err)
	}
	// Plain working updates live mode; selecting/remaining background does not
	// clear latched message.
	if err := os.WriteFile(channel+".state", []byte("working"), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if !bg.working || bg.stateWaiting || !bg.stateMessage {
		t.Fatalf("plain working fallback wrong: %+v", bg.label)
	}
	if err := os.WriteFile(channel+".state", []byte("done"), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if !bg.unread || bg.working || bg.stateWaiting {
		t.Fatalf("plain done fallback wrong: %+v", bg.label)
	}
}

func TestSevenStateSharedAcrossBarSidebarAndOverflow(t *testing.T) {
	tabs := []*tab{
		{id: newID(), label: label{number: 1, name: "rec", voice: true}},
		{id: newID(), label: label{number: 2, name: "wait", stateWaiting: true}},
		{id: newID(), label: label{number: 3, name: "fail", stateError: true}},
		{id: newID(), label: label{number: 4, name: "msg", stateMessage: true}},
		{id: newID(), label: label{number: 5, name: "work", working: true}},
		{id: newID(), label: label{number: 6, name: "done", unread: true}},
		{id: newID(), dormant: true, label: label{number: 7, name: "sleep"}},
		{id: newID(), label: label{number: 8, name: "idle"}},
	}
	a := &app{tabs: tabs, active: tabs[7], current: 7}
	labels := make([]label, len(tabs))
	for i, tab := range tabs {
		labels[i] = a.tabLabel(tab)
	}
	line, _, _ := bar(labels, 7, 240, 0)
	if ansi.StringWidth(line) != 240 {
		t.Fatalf("seven-state bar width = %d", ansi.StringWidth(line))
	}
	plain := ansi.Strip(line)
	for _, want := range []string{
		" 1 ♪ rec", " 2 ! wait", " 3 ◆ fail", " 4 ✉ msg",
		" 5 ◉ work", " 6 ● done", " 7 ○ sleep", " 8 · idle",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in bar %q", want, plain)
		}
	}
	for _, color := range []string{stateBlue, stateAmber, stateRed, statePurple, stateGreen, stateDim} {
		if !strings.Contains(line, color) {
			t.Fatalf("bar missing state colour %q", color)
		}
	}
	for i, tab := range tabs {
		item := a.panelNodeItem(&treeNode{ID: tab.id, Kind: "session", Tab: tab}, 0, false, false)
		mark, color, _ := statusOf(labels[i])
		if item.icon != mark || item.color != color {
			t.Fatalf("sidebar row %d = %q %q, want %q %q", i+1, item.icon, item.color, mark, color)
		}
	}
	if got := overflowStyle([]label{{stateMessage: true}}, 0, 1); got != statePurple {
		t.Fatalf("message overflow colour = %q", got)
	}
	if got := overflowStyle([]label{{stateError: true, stateMessage: true}}, 0, 2); got != stateRed {
		t.Fatalf("error overflow colour = %q", got)
	}

	// Managed subsession activity contributes live working/waiting state.
	host := &tab{id: newID()}
	host.subs.data.Subs = []subInfo{{ID: "s1", State: "running"}}
	if mark, _, _ := statusOf(a.tabLabel(host)); mark != "◉" {
		t.Fatalf("running subsession mark = %q", mark)
	}
	host.subs.data.Subs = []subInfo{{ID: "s2", State: "waiting"}}
	if mark, _, _ := statusOf(a.tabLabel(host)); mark != "!" {
		t.Fatalf("waiting subsession mark = %q", mark)
	}
}
