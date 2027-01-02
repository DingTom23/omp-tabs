package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// A partial replay holds the pane, but bar feedback (copied/flash/notice)
// must still reach the terminal on the same paint; the pane stays dirty so
// it retries once the replay settles.
func TestPaintRebuildEarlyReturnStillPaintsBar(t *testing.T) {
	a := livePane(t, 40, 10, "hello\r\n")
	a.settings, _ = parseSettings(nil)
	a.total = a.w
	a.side.width = 0
	a.fit(a.w, a.h)
	a.dirty, a.barDirty = true, true
	_ = capturePaint(t, a)
	before := append([]string(nil), a.frames...)

	tab := a.active
	now := time.Now()
	tab.reading = &readingAnchor{}
	tab.rebuildAt = now.Add(time.Minute)
	tab.ctrlOReplay = now.Add(2 * time.Minute)
	tab.flashAt = now
	a.flash, a.flashStyle = "✓ 已复制", stateGreen
	a.flashUntil = now.Add(4 * time.Second)
	a.barDirty = true
	a.dirty = true
	a.animNow = now
	// Pick a plain ASCII notice so the assertion does not depend on locale.
	a.flash = "TESTBARNOTICE"
	frame := capturePaint(t, a)
	if !strings.Contains(frame, "TESTBARNOTICE") {
		t.Fatalf("bar feedback suppressed during rebuild replay: %q", frame)
	}
	if !a.dirty {
		t.Fatal("skipped pane must remain dirty for the next tick")
	}
	for i := range before {
		if a.frames[i] != before[i] {
			t.Fatalf("pane frame %d changed while replaying: %q -> %q", i, before[i], a.frames[i])
		}
	}
}

// A fold waiting for its anchor also only holds the pane: the bar still
// refreshes and the reading position/dock stay untouched.
func TestPaintFoldWaitStillPaintsBar(t *testing.T) {
	a := livePane(t, 40, 10, countedRows("row", 1, 8))
	a.settings, _ = parseSettings(nil)
	a.total = a.w
	a.side.width = 0
	a.fit(a.w, a.h)
	tab := a.active
	a.dirty, a.barDirty = true, true
	_ = capturePaint(t, a)
	before := append([]string(nil), a.frames...)
	oldFill := tab.fill
	oldDock := tab.dock

	// A fold anchor that cannot be found with progress still standing makes
	// alignFold return false and keep the previous frame.
	now := time.Now()
	tab.foldView = &foldAnchor{ref: "99.9", index: 0, row: 0, lastChange: now}
	tab.foldReplay = now
	tab.foldProgress = now
	tab.foldTail = "x"
	a.notice = "TESTFOLDNOTICE"
	a.until = now.Add(4 * time.Second)
	a.barDirty = true
	a.dirty = true
	frame := capturePaint(t, a)
	if !strings.Contains(frame, "TESTFOLDNOTICE") {
		t.Fatalf("bar notice suppressed while waiting for fold anchor: %q", frame)
	}
	if !a.dirty {
		t.Fatal("fold-skipped pane must stay dirty")
	}
	if tab.fill != oldFill || tab.dock != oldDock {
		t.Fatalf("fold-skipped paint mutated fill/dock: fill %d->%d dock %+v->%+v", oldFill, tab.fill, oldDock, tab.dock)
	}
	for i := range before {
		if a.frames[i] != before[i] {
			t.Fatalf("pane frame %d changed while fold pending: %q -> %q", i, before[i], a.frames[i])
		}
	}
}

// withScrollBar must keep the scrollbar strip aligned for wide characters and
// styled rows when the caller supplies the known display width.
func TestWithScrollBarKnownWidthMatchesMeasured(t *testing.T) {
	a := &app{w: 10, h: 4, scrollCols: 2, total: 12}
	geom := scrollBarGeom{thumbStart: 1, thumbEnd: 2, maxScroll: 3}
	lines := []string{
		"short",
		"0123456789",
		"0123456789abc",
		"中文混合abc",
		"\x1b[31mred\x1b[0m中文",
		"a\u0301e\u0301", // combining marks stay zero-width
		"",
	}
	for _, line := range lines {
		known := ansi.StringWidth(line)
		for _, y := range []int{0, 1} {
			want := a.withScrollBar(line, y, geom, true, -1)
			got := a.withScrollBar(line, y, geom, true, known)
			if got != want {
				t.Fatalf("known width diverged for %q y=%d:\n got %q\nwant %q", line, y, got, want)
			}
			if w := ansi.StringWidth(got); w != a.total {
				t.Fatalf("row %q width %d, want %d", line, w, a.total)
			}
		}
	}
}

// Wide-character scrollback rows through a real paint keep every row exactly
// at the terminal width with the bar strip intact.
func TestScrollBarWideRowWidthsAfterPaint(t *testing.T) {
	a := livePane(t, 30, 8, "中文标题内容一行很长超过窗口宽度需要折行或者截断\r\nshort\r\n\x1b[32m绿色日志\x1b[0m\r\n")
	a.settings, _ = parseSettings(nil)
	a.settings.scrolling.bar = "on"
	a.side.width = 0
	a.total = 30
	a.fit(a.w, a.h)
	a.active.scroll = 0
	a.dirty, a.barDirty = true, true
	_ = capturePaint(t, a)
	a.scrollBy(1)
	a.dirty = true
	_ = capturePaint(t, a)
	for y, row := range a.frames {
		if row == "" {
			continue
		}
		if w := ansi.StringWidth(row); w != a.total {
			t.Fatalf("row %d width = %d, want %d: %q", y, w, a.total, row)
		}
	}
}

// Every status mark occupies exactly one terminal cell, so a tab's status
// changes never alter its measured bar width.
func TestStatusMarkWidthsUniform(t *testing.T) {
	for _, l := range []label{
		{},
		{closeHint: "x"},
		{waiting: true},
		{asking: true},
		{stateWaiting: true},
		{stateError: true},
		{stateMessage: true},
		{busy: true},
		{working: true},
		{unread: true},
		{dormant: true},
		{warming: true},
	} {
		mark, _, _ := statusOf(l)
		if w := ansi.StringWidth(mark); w != 1 {
			t.Fatalf("status mark for %+v = %q width %d, want 1", l, mark, w)
		}
	}
	for _, paused := range []bool{false, true} {
		for _, l := range []label{
			{buddy: true, buddyPaused: paused},
			{buddy: true, buddyPaused: paused, waiting: true},
			{buddy: true, buddyPaused: paused, stateError: true},
			{buddy: true, buddyPaused: paused, stateMessage: true},
			{buddy: true, buddyPaused: paused, unread: true},
			{buddy: true, buddyPaused: paused, busy: true},
			{buddy: true, buddyPaused: paused, working: true},
		} {
			mark, _, _ := statusOf(l)
			if w := ansi.StringWidth(mark); w != 1 {
				t.Fatalf("buddy status mark for %+v = %q width %d, want 1", l, mark, w)
			}
		}
	}
}

// barRows memoizes wrap layout but must notice labels, tab count, width and
// settings changing.
func TestBarRowsCacheInvalidation(t *testing.T) {
	a := livePane(t, 80, 20, "hi\r\n")
	a.settings, _ = parseSettings(nil)
	a.side.width = 0
	a.total = 80
	a.fullH = 20
	long := strings.Repeat("long-name-", 6)
	var tabs []*tab
	for i := range 5 {
		tabs = append(tabs, &tab{id: newID(), label: label{number: i + 1, name: long + string(rune('a'+i))}})
	}
	a.tabs = tabs
	a.active = tabs[0]
	a.fit(80, 18)
	if got := a.barRows(); got != 2 {
		t.Fatalf("many long tabs should wrap to 2 rows, got %d", got)
	}
	// Shrinking labels unwraps.
	for _, t := range a.tabs {
		t.name = "x"
	}
	a.invalidateBarLayout()
	if got := a.barRows(); got != 1 {
		t.Fatalf("short labels should fit one row, got %d", got)
	}
	// Adding tabs and widening labels wraps again.
	for _, t := range a.tabs {
		t.name = long
	}
	a.tabs = append(a.tabs, &tab{id: newID(), label: label{number: 6, name: long}})
	a.invalidateBarLayout()
	if got := a.barRows(); got != 2 {
		t.Fatalf("wrapping tabs after count change: got %d", got)
	}
	// Turning wrap off forces a single row.
	a.settings.appearance.TabWrap = "off"
	a.invalidateBarLayout()
	if got := a.barRows(); got != 1 {
		t.Fatalf("wrap off should be 1 row, got %d", got)
	}
	a.settings.appearance.TabWrap = "auto"
	a.invalidateBarLayout()
	if got := a.barRows(); got != 2 {
		t.Fatalf("wrap auto should wrap again, got %d", got)
	}
	// A very short window falls back to a single row.
	a.fullH = 5
	a.h = 3
	if got := a.barRows(); got != 1 {
		t.Fatalf("short window should fall back to 1 row, got %d", got)
	}
}

// flushTabOutput ignores output from tabs that are not in app.tabs; the
// attached flag tracks insertion and removal.
func TestFlushTabOutputRequiresAttached(t *testing.T) {
	a := livePane(t, 40, 10, "")
	detached := &tab{out: make(chan []byte, 1), modes: map[int]bool{}}
	if err := a.flushTabOutput(detached, []byte("x"), time.Now()); err != nil || len(a.active.vt.Scrollback().Line(0).String()) < 0 {
		t.Fatal("unexpected error")
	}
	if detached.painted {
		t.Fatal("detached tab must not be painted")
	}
	// A tab removed from the app no longer receives output.
	removed := a.active
	a.tabs = nil
	removed.attached = false
	if err := a.flushTabOutput(removed, []byte("late"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(removed.vt.Render(), "late") {
		t.Fatal("removed tab received output")
	}
	// Re-attaching clears the rejection (reinsert/reopen paths set it).
	removed.attached = true
	if err := a.flushTabOutput(removed, []byte("late"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(removed.vt.Render(), "late") {
		t.Fatal("re-attached tab missed output")
	}
}

// Removing a tab through the app clears its attached flag while siblings stay
// attached, and reinserting a tab through placeNewTab marks it attached.
func TestTabAttachedLifecycle(t *testing.T) {
	a, front, _ := newTestApp(t)
	second := opsTestTab("second", 2)
	second.attached = true
	a.tabs = append(a.tabs, second)
	a.w, a.h, a.total = 90, 26, 90
	a.remove(front, nil)
	if front.attached {
		t.Fatal("removed tab is still marked attached")
	}
	if len(a.tabs) != 1 || a.tabs[0] != second || !second.attached {
		t.Fatalf("siblings corrupted after remove: %+v", a.tabs)
	}
	spare := opsTestTab("spare", 3)
	if pos := a.placeNewTab(spare, nil, false); pos != 1 || !spare.attached || len(a.tabs) != 2 {
		t.Fatalf("placeNewTab did not attach tab: pos=%d attached=%v tabs=%d", pos, spare.attached, len(a.tabs))
	}
	if pos := a.evictTab(spare, true); pos != 1 || spare.attached {
		t.Fatalf("evicted tab kept attached flag: pos=%d attached=%v", pos, spare.attached)
	}
}
