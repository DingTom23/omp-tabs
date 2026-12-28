package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSwitcherKeepsCompletedChildManaged(t *testing.T) {
	f := newSwitcherFixture(t)
	a := f.app
	dir := t.TempDir()
	a.storage = &workspace{file: filepath.Join(dir, "window-1.json")}
	a.exe = os.Args[0]
	a.controlDir = dir
	a.config = filepath.Join(dir, "omp-tabs.yml")
	a.events = make(chan event, 32)
	for i, tb := range a.tabs {
		tb.channel = filepath.Join(dir, fmt.Sprintf("tab%d", i))
	}
	defer cleanupSpawnedTabs(a)
	a.side.history = []historyEntry{{ID: f.subDone, Title: "Finished Cat", Kind: "subsession", OwnerID: f.host.id, ParentID: f.host.id, SubID: "s3", SubState: "completed"}}
	a.openSwitcher()
	a.switcherSetQuery("Finished Cat")
	if len(a.switcherItems()) != 1 {
		t.Fatal("fixture")
	}
	a.typeIn([]byte("\r"))
	if a.active != f.host || f.host.subs.view != "s3" {
		t.Errorf("new independent tab=%v tabs=%d child still owned=%v process spawned=%v", a.active.id == f.subDone, len(a.tabs), managedChild(f.host, f.subDone) != nil, a.active.p != nil)
	}
}

func TestReopenKeepsManagedChildInParent(t *testing.T) {
	f := newSwitcherFixture(t)
	a := f.app
	a.closed = []closedTab{{ID: f.subDone}}
	a.reopenClosedTab()
	if a.active != f.host || f.host.subs.view != "s3" || len(a.closed) != 0 {
		t.Fatal("reopen bypassed the parent")
	}
}

func TestSwitcherEnterTracksSessionAfterReorder(t *testing.T) {
	f := newSwitcherFixture(t)
	a := f.app
	a.openSwitcher()
	items := a.switcherItems()
	idx := switcherIndex(items, func(it switcherItem) bool { return it.tab == f.pending[2] })
	a.switcher.cursor = idx
	a.switcherOverlay()
	a.applyStateBeacon(f.pin, []byte(`{"v":1,"seq":1,"state":"waiting","mode":"waiting"}`))
	a.typeIn([]byte("\r"))
	if a.active != items[idx].tab {
		t.Errorf("selected %s but Enter switched to %s", items[idx].title, tabTitle(a.active))
	}
}

func TestTabModalBlocksDictationSubmit(t *testing.T) {
	for _, modal := range []string{"rename", "menu"} {
		t.Run(modal, func(t *testing.T) {
			a, front, _ := newVoiceApp(t, "  autoSend: on\n")
			a.typeIn([]byte("\x1bx"))
			done := voiceCaptureFor(a.voice.id, "parent", "done")
			done.FinalText, done.Inserted = "test", true
			if modal == "rename" {
				a.action(renameTabAction)
			} else {
				a.openTabMenu(0, 2)
			}
			if a.rename == nil && a.menu == nil {
				t.Fatal("no modal")
			}
			writeVoiceSnap(t, front, voiceSnapshot{Capture: &done})
			a.pollVoices()
			select {
			case b := <-front.out:
				t.Errorf("sent %q during modal", b)
			default:
			}
		})
	}
}

func paintToFile(t *testing.T, a *app) {
	t.Helper()
	old := os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "frame")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	defer func() { os.Stdout = old }()
	os.Stdout = f
	a.paint()
}

func TestTabNoticeBlocksHiddenClose(t *testing.T) {
	a, front, _ := newVoiceApp(t, "")
	a.total = a.w
	front.name = "a"
	pin := opsTestTab("p", 1)
	pin.pinned = true
	front.number = 2
	a.tabs = []*tab{pin, front}
	a.current = 1
	a.ensureBarHits()
	x := 0
	for _, h := range a.hits {
		if h.action == closeBase-1 {
			x = h.from + 2
		}
	}
	if x == 0 {
		t.Fatal("no close")
	}
	a.requestClose(0)
	a.dirty = true
	paintToFile(t, a)
	if len(a.hits) != 0 {
		t.Fatal("notice not painted")
	}
	a.pointer(pointer{code: 0, x: x, y: 1})
	a.pointer(pointer{code: 0, x: x, y: 1, release: true})
	if !front.closeSent.IsZero() {
		t.Errorf("clicking column %d on notice %q requested close", x, a.notice)
	}
}

func TestTabBulkCloseDoesNotConfirm(t *testing.T) {
	a, front, dir := newVoiceApp(t, "")
	b := opsTestTab("busy", 2)
	b.channel = filepath.Join(dir, "busy")
	a.tabs = append(a.tabs, b)
	a.requestClose(1)
	for _, step := range []struct {
		status string
		action func(*tab)
	}{{"working", a.closeOtherTabs}, {"draft", a.closeTabsRight}} {
		if err := os.WriteFile(b.channel, []byte(step.status), 0600); err != nil {
			t.Fatal(err)
		}
		a.checkClose(time.Now())
		if b.confirm.IsZero() {
			t.Fatal("missing confirmation")
		}
		step.action(front)
		if data, err := os.ReadFile(b.channel); err != nil || !strings.HasPrefix(string(data), "close ") {
			t.Fatalf("bulk close must check again: %q, %v", data, err)
		}
	}
}

func TestSwitcherPasteIsLiteral(t *testing.T) {
	f := newSwitcherFixture(t)
	a := f.app
	a.openSwitcher()
	var p parser
	p.feed(a, []byte("\x1b[200~\r\x1b[201~"))
	if a.active != f.main || a.switcher == nil {
		t.Errorf("pasted return activated %q", tabTitle(a.active))
	}
}

func TestTabDoubleClickAfterCloseTargetMoves(t *testing.T) {
	a, _, _ := newVoiceApp(t, "")
	a.total = 90
	a.w = 90
	a.tabs[0].number = 1
	a.tabs[0].name = "Main conversation"
	for i := 2; i <= 6; i++ {
		b := opsTestTab("Review database schema", i)
		b.channel = filepath.Join(a.controlDir, fmt.Sprintf("tab%d", i))
		a.tabs = append(a.tabs, b)
	}
	a.ensureBarHits()
	x := 0
	for _, h := range a.hits {
		if h.action == 1 {
			x = h.to - 1
		}
	}
	if x == 0 {
		t.Fatal("no label")
	}
	// Selecting tab 2 moves its close button over this column.
	for i := 0; i < 2; i++ {
		a.pointer(pointer{code: 0, x: x, y: 1})
		a.pointer(pointer{code: 0, x: x, y: 1, release: true})
		a.ensureBarHits()
	}
	if !a.tabs[1].closeSent.IsZero() {
		t.Errorf("double-click at column %d closed second tab. after=%+v", x, a.hits)
	}
	if a.rename == nil || a.rename.tab != a.tabs[1] {
		t.Errorf("second tab should be in rename mode")
	}
}

func TestTabMenuPasteCannotClose(t *testing.T) {
	a, front, _ := newVoiceApp(t, "")
	a.openTabMenu(0, 2)
	var p parser
	p.feed(a, []byte("\x1b[A"))
	if a.menu == nil || a.menu.index != 4 {
		t.Fatal("close action not highlighted")
	}
	p.feed(a, []byte("\x1b[200~\r\x1b[201~"))
	if !front.closeSent.IsZero() {
		t.Errorf("pasted return requested close in context menu")
	}
}

func TestSwitcherSelectionDisappearsBeforeEnter(t *testing.T) {
	f := newSwitcherFixture(t)
	a := f.app
	a.openSwitcher()
	a.switcherSetQuery("Worker")
	a.side.history = []historyEntry{{ID: newID(), Title: "Worker replacement"}}
	a.switcherOverlay()
	if a.switcher.selected != f.subID {
		t.Fatal("wrong initial selection")
	}
	f.host.subs.data.Subs[0].State = "completed"
	a.typeIn([]byte("\r"))
	if a.switcher == nil || a.active != f.main {
		t.Fatal("activated a different row")
	}
}

func TestRenamePastedControlsAreNotCommands(t *testing.T) {
	a, front, _ := newVoiceApp(t, "")
	a.startRename(front)
	var p parser
	p.feed(a, []byte("\x1b[200~标题"))
	p.feed(a, []byte("\r"))
	p.feed(a, []byte("\x1b[201~"))
	if a.rename == nil || a.rename.draft != "标题" {
		t.Fatal("paste activated rename")
	}
}

func TestFlashHidesCoveredBarActions(t *testing.T) {
	hits := []hit{{0, 10, 0}, {10, 13, closeBase}, {13, 16, addTab}}
	visible := visibleBarHits(hits, 16, "done")
	if tabAt(visible, 9) != 0 || tabAt(visible, 10) != ignore || tabAt(visible, 14) != ignore {
		t.Fatalf("flash left hidden targets: %+v", visible)
	}
}
