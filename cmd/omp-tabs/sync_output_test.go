package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func capturePaint(t *testing.T, a *app) string {
	t.Helper()
	old := os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "sync-frame")
	if err != nil {
		t.Fatal(err)
	}
	name := f.Name()
	os.Stdout = f
	a.paint()
	os.Stdout = old
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertBalancedSyncFrame(t *testing.T, label, frame string) {
	t.Helper()
	if !strings.HasPrefix(frame, syncBegin+"\x1b[?25l") {
		t.Fatalf("%s did not start with DEC 2026 begin + cursor hide: %q", label, frame)
	}
	if !strings.HasSuffix(frame, syncEnd) {
		t.Fatalf("%s did not end with DEC 2026 end: %q", label, frame)
	}
	if n := strings.Count(frame, syncBegin); n != 1 {
		t.Fatalf("%s syncBegin count = %d, want 1", label, n)
	}
	if n := strings.Count(frame, syncEnd); n != 1 {
		t.Fatalf("%s syncEnd count = %d, want 1", label, n)
	}
}

func TestPaintUsesDECMode2026SynchronizedOutput(t *testing.T) {
	// Normal pane frame.
	a := livePane(t, 40, 10, "hello world\r\n")
	a.dirty, a.barDirty = true, true
	frame := capturePaint(t, a)
	assertBalancedSyncFrame(t, "normal frame", frame)
	if !strings.Contains(frame, "hello world") {
		t.Fatalf("normal frame missing pane content: %q", frame)
	}

	// Subsession view frame.
	a.active.subs.data = subSnapshot{
		V: 1,
		Subs: []subInfo{{
			ID: "sub-1", Name: "Worker", State: "running",
			Stream: "working...",
		}},
	}
	a.active.subs.view = "sub-1"
	a.dirty, a.barDirty = true, true
	subFrame := capturePaint(t, a)
	assertBalancedSyncFrame(t, "subsession frame", subFrame)
	if !strings.Contains(subFrame, "Worker") {
		t.Fatalf("subsession frame missing title: %q", subFrame)
	}

	// Full-screen sidebar frame.
	a.active.subs.view = ""
	a.side.open = true
	a.side.width = a.total
	a.dirty, a.barDirty = true, true
	sideFrame := capturePaint(t, a)
	assertBalancedSyncFrame(t, "fullscreen sidebar frame", sideFrame)

	// Terminal exit sequence resets DEC Mode 2026 before leaving alt screen.
	if !strings.HasPrefix(terminalExitSeq, syncEnd) {
		t.Fatalf("terminalExitSeq should clear DEC 2026 first: %q", terminalExitSeq)
	}
}

func TestPaintDiffsBarRowsAndSkipsNoOpFrame(t *testing.T) {
	a := livePane(t, 40, 10, "stable\r\n")
	a.settings.appearance.TabBarHeight = 2
	a.fullH = 12
	a.dirty, a.barDirty = true, true
	first := capturePaint(t, a)
	assertBalancedSyncFrame(t, "initial frame", first)

	// Re-marking barDirty/dirty with identical state writes zero bytes.
	a.dirty, a.barDirty = true, true
	second := capturePaint(t, a)
	if second != "" {
		t.Fatalf("expected no-op paint to emit 0 bytes, got %d bytes: %q", len(second), second)
	}

	// Changing only the tab title updates the text row without rewriting the rule row.
	a.active.name = "updated"
	a.barDirty = true
	third := capturePaint(t, a)
	assertBalancedSyncFrame(t, "title change frame", third)
	if !strings.Contains(third, "\x1b[1;1H\x1b[2K") {
		t.Fatalf("expected row 1 to repaint: %q", third)
	}
	if strings.Contains(third, "\x1b[2;1H\x1b[2K") {
		t.Fatalf("unchanged rule row 2 should not repaint: %q", third)
	}
}

func TestHandleEventBatchCoalescesPTYOutput(t *testing.T) {
	a := livePane(t, 40, 10, "")
	a.events = make(chan event, 16)
	a.events <- event{t: a.active, data: []byte("second ")}
	a.events <- event{t: a.active, data: []byte("third\r\n")}
	keys := parser{keys: a.keys}
	stop, err := a.handleEventBatch(event{t: a.active, data: []byte("first ")}, &keys)
	if stop || err != nil {
		t.Fatalf("handleEventBatch stop=%v err=%v", stop, err)
	}
	if len(a.events) != 0 {
		t.Fatalf("expected queued PTY chunks to be drained, %d left", len(a.events))
	}
	if !a.dirty {
		t.Fatal("expected active tab output to mark dirty")
	}
	if got := a.active.vt.Render(); !strings.Contains(got, "first second third") {
		t.Fatalf("coalesced output missing: %q", got)
	}
}

func TestTopBarGlideBreathingFlashAndFadeEffects(t *testing.T) {
	// Active indicator glide interpolates smoothly between tab spans and lands cleanly.
	a := livePane(t, 60, 10, "hi\r\n")
	second := opsTestTab("second", 2)
	second.vt = a.active.vt
	a.tabs = append(a.tabs, second)
	a.active.name = "first"
	a.settings.appearance.TabBarHeight = 2
	a.settings.appearance.Motion = "subtle"
	a.fullH = 12
	t0 := time.Now()
	a.animNow = t0
	labels := []label{a.tabLabel(a.tabs[0]), a.tabLabel(a.tabs[1])}
	_, hits, _, _ := a.barFrame(labels)
	from0, to0, ok0 := activeColumns(hits, 0)
	from1, to1, ok1 := activeColumns(hits, 1)
	if !ok0 || !ok1 || from1 <= from0 {
		t.Fatalf("expected two distinct tab spans: (%d,%d) (%d,%d)", from0, to0, from1, to1)
	}
	a.selectTab(1)
	if !a.barGlideActive || a.barGlideFrom != from0 || a.barGlideTo != to0 {
		t.Fatalf("selectTab did not start glide: active=%v from=%d to=%d", a.barGlideActive, a.barGlideFrom, a.barGlideTo)
	}
	// Mid-flight (~halfway) indicator sits between start and target with glow active.
	a.barGlideStart = t0
	a.animNow = t0.Add(barGlideDuration / 3)
	midRows, _, _, _ := a.barFrame([]label{a.tabLabel(a.tabs[0]), a.tabLabel(a.tabs[1])})
	if !a.barGlideActive {
		t.Fatal("glide ended too early")
	}
	if a.lastRuleFrom <= from0 || a.lastRuleFrom >= from1 {
		t.Fatalf("mid-flight ruleFrom=%d not strictly between %d and %d", a.lastRuleFrom, from0, from1)
	}
	if !strings.Contains(midRows[1], "━") {
		t.Fatalf("mid-flight rule missing accent bar: %q", midRows[1])
	}
	// After duration elapses, glide finishes and lands exactly on target span.
	a.animNow = t0.Add(barGlideDuration + 10*time.Millisecond)
	a.barFrame([]label{a.tabLabel(a.tabs[0]), a.tabLabel(a.tabs[1])})
	if a.barGlideActive || a.lastRuleFrom != from1 || a.lastRuleTo != to1 {
		t.Fatalf("glide did not settle: active=%v (%d,%d) want (%d,%d)", a.barGlideActive, a.lastRuleFrom, a.lastRuleTo, from1, to1)
	}

	// Breathing status color shifts smoothly over time and returns to static when motion=off.
	a.tabs[0].working = true
	a.animNow = t0
	_, c1, _ := statusOf(a.tabLabel(a.tabs[0]))
	a.animNow = t0.Add(400 * time.Millisecond)
	_, c2, _ := statusOf(a.tabLabel(a.tabs[0]))
	if c1 == c2 {
		t.Fatalf("expected working status icon to breathe across time, both %q", c1)
	}
	a.settings.appearance.Motion = "off"
	_, cOff, _ := statusOf(a.tabLabel(a.tabs[0]))
	if cOff != stateBlue {
		t.Fatalf("motion=off should keep exact stateBlue, got %q", cOff)
	}
	if d := a.barAnimationCadence(a.animNow); d != 0 {
		t.Fatalf("motion=off should schedule 0 cadence, got %v", d)
	}

	// Arrival flash peaks brightly then decays cleanly back to base color.
	a.settings.appearance.Motion = "subtle"
	a.tabs[0].working = false
	a.tabs[0].unread = true
	a.tabs[0].flashAt = t0
	a.animNow = t0.Add(50 * time.Millisecond)
	_, fPeak, _ := statusOf(a.tabLabel(a.tabs[0]))
	a.animNow = t0.Add(barFlashDuration + 50*time.Millisecond)
	_, fDone, _ := statusOf(a.tabLabel(a.tabs[0]))
	if fPeak == stateGreen || fDone != stateGreen {
		t.Fatalf("arrival flash peak=%q done=%q want !=green then ==green", fPeak, fDone)
	}

	// Copied fade smoothly dims during the last 250ms before disappearing.
	a.copiedUntil = t0.Add(100 * time.Millisecond)
	a.animNow = t0
	if d := a.barAnimationCadence(t0); d == 0 {
		t.Fatal("expected active cadence during copied fade-out")
	}
	fadeRows, _, _, _ := a.barFrame([]label{a.tabLabel(a.tabs[0]), a.tabLabel(a.tabs[1])})
	if strings.Contains(fadeRows[0], stateGreen) {
		t.Fatalf("expected copied text to fade from full stateGreen: %q", fadeRows[0])
	}
}

func TestMouseHoverHighlightsCommandGroupWithoutBackgroundBlock(t *testing.T) {
	a := livePane(t, 60, 8, "  \x1b[38;2;93;104;119m运行 2 条命令 · \x1b[38;2;242;133;128m1 条失败\x1b[38;2;93;104;119m  #2 ▸\x1b[39m\r\nnormal prose line\r\n")
	a.active.modes = map[int]bool{1002: true}
	a.active.out = make(chan []byte, 4)
	a.dirty, a.barDirty = true, true
	_ = capturePaint(t, a)

	// Hover over the collapsed command group row (pane row 0 => screenY(0)).
	a.pointer(pointer{code: 35, x: 10, y: a.screenY(0)})
	if a.active.cardHover != "2" {
		t.Fatalf("expected cardHover=2, got %q", a.active.cardHover)
	}
	// Hover events must NOT be forwarded to a child that only asked for mode 1002.
	if len(a.active.out) != 0 {
		t.Fatalf("hover leaked to non-1003 child tab: %q", <-a.active.out)
	}
	_ = capturePaint(t, a)
	hovered := a.frames[0]
	if strings.Contains(hovered, "\x1b[48;2;") {
		t.Fatalf("hover highlight must not paint a full-width background block: %q", hovered)
	}
	if !strings.Contains(hovered, accent+"▎\x1b[39m") {
		t.Fatalf("hover highlight missing col-0 accent rail: %q", hovered)
	}
	if !strings.Contains(hovered, cardHoverTail+"#2 ▸") {
		t.Fatalf("hover highlight missing bold accent tail: %q", hovered)
	}
	if !strings.Contains(hovered, "\x1b[38;2;242;133;128m1 条失败") {
		t.Fatalf("hover highlight clobbered semantic error red: %q", hovered)
	}

	// Hovering over normal prose clears cardHover.
	a.pointer(pointer{code: 35, x: 10, y: a.screenY(1)})
	if a.active.cardHover != "" {
		t.Fatalf("expected cardHover cleared over prose, got %q", a.active.cardHover)
	}

	// Hovering onto the top bar clears cardHover too.
	a.pointer(pointer{code: 35, x: 10, y: a.screenY(0)})
	a.pointer(pointer{code: 35, x: 10, y: 1})
	if a.active.cardHover != "" {
		t.Fatalf("expected cardHover cleared on top bar, got %q", a.active.cardHover)
	}

	// Exit cleanup disables mode 1003 cleanly.
	if !strings.Contains(terminalExitSeq, "\x1b[?1003l") {
		t.Fatalf("terminalExitSeq missing 1003l cleanup: %q", terminalExitSeq)
	}
}
