package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func attentionTestApp(n int) (*app, []*tab) {
	tabs := make([]*tab, n)
	for i := range tabs {
		tabs[i] = &tab{id: newID(), label: label{number: i + 1, name: fmt.Sprintf("tab%d", i)}}
	}
	a := &app{tabs: tabs, active: tabs[0], current: 0, total: 120, w: 120, h: 24}
	tabs[0].visited = 1
	a.visits = 1
	return a, tabs
}

func TestCtrlQAttentionPriorityRecencyAnchorAndReturn(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	a, tabs := attentionTestApp(6)
	// Two waiting tabs test recency ordering, then error, message and done
	// follow in priority order regardless of their higher trigger sequence.
	tabs[1].stateWaiting, tabs[1].attentionSeq = true, 10
	tabs[2].stateWaiting, tabs[2].attentionSeq = true, 20
	tabs[3].stateError, tabs[3].attentionSeq = true, 30
	tabs[4].stateMessage, tabs[4].attentionSeq = true, 40
	tabs[5].unread, tabs[5].attentionSeq = true, 50

	steps := []struct {
		tab   *tab
		flash string
		style string
	}{
		{tabs[2], "→ ! 等待审批", stateAmber},
		{tabs[1], "→ ! 等待审批", stateAmber},
		{tabs[3], "→ ◆ 执行失败", stateRed},
		{tabs[4], "→ ✉ 收到新消息", statePurple},
		{tabs[5], "→ ● 已完成", stateGreen},
	}
	for i, want := range steps {
		a.switchRecent()
		if a.active != want.tab {
			t.Fatalf("jump %d landed on tab %d, want %d", i+1, a.active.number, want.tab.number)
		}
		if a.attentionAnchor != tabs[0] {
			t.Fatalf("jump %d lost anchor", i+1)
		}
		if a.flash != want.flash || a.flashStyle != want.style || !a.flashUntil.After(time.Now()) {
			t.Fatalf("jump %d flash = %q %q until %v, want %q %q", i+1, a.flash, a.flashStyle, a.flashUntil, want.flash, want.style)
		}
	}
	// Realtime waiting state survives selection, but revisiting is suppressed
	// while the tour is in progress so rapid presses cannot ping-pong.
	if !tabs[1].stateWaiting || !tabs[2].stateWaiting {
		t.Fatal("selection cleared realtime waiting state")
	}
	if tabs[3].stateError || tabs[4].stateMessage || tabs[5].unread {
		t.Fatal("selection did not clear latched pending markers")
	}

	a.switchRecent()
	if a.active != tabs[0] || a.flash != "↩ 回到原标签" || a.flashStyle != accent {
		t.Fatalf("return to anchor = tab %d flash %q %q", a.active.number, a.flash, a.flashStyle)
	}
	if a.attentionAnchor != nil || len(a.attentionVisited) != 0 {
		t.Fatal("returning to anchor did not clear the attention tour")
	}

	// Once the still-live waiting states finish, Ctrl+Q is plain MRU cycling.
	tabs[1].stateWaiting, tabs[2].stateWaiting = false, false
	a.switchRecent()
	if a.active != tabs[5] {
		t.Fatalf("fallback MRU = tab %d, want tab 6", a.active.number)
	}
	if a.attentionAnchor != nil || len(a.attentionVisited) != 0 {
		t.Fatal("MRU fallback created an attention tour")
	}
}

func TestAttentionOrderFollowsTriggerSequence(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	// Equal-priority errors visit the most recently triggered tab first.
	a, tabs := attentionTestApp(3)
	a.applyStateEvent(tabs[1], "error")
	a.applyStateEvent(tabs[2], "error")
	if tabs[1].attentionSeq == 0 || tabs[2].attentionSeq <= tabs[1].attentionSeq {
		t.Fatalf("error trigger order = %d, %d", tabs[1].attentionSeq, tabs[2].attentionSeq)
	}
	a.switchRecent()
	if a.active != tabs[2] {
		t.Fatalf("newest error not first: tab %d", a.active.number)
	}
	a.switchRecent()
	if a.active != tabs[1] {
		t.Fatalf("older error not second: tab %d", a.active.number)
	}
	a.switchRecent()
	if a.active != tabs[0] || a.flash != "↩ 回到原标签" {
		t.Fatalf("error tour did not return to anchor: tab %d flash %q", a.active.number, a.flash)
	}

	// Entering live waiting mode also records trigger order.
	b, btabs := attentionTestApp(3)
	b.applyStateMode(btabs[1], "waiting")
	b.applyStateMode(btabs[2], "waiting")
	if btabs[2].attentionSeq <= btabs[1].attentionSeq {
		t.Fatalf("waiting trigger order = %d, %d", btabs[1].attentionSeq, btabs[2].attentionSeq)
	}
	b.switchRecent()
	if b.active != btabs[2] {
		t.Fatalf("newest waiting not first: tab %d", b.active.number)
	}
	b.switchRecent()
	if b.active != btabs[1] {
		t.Fatalf("older waiting not second: tab %d", b.active.number)
	}
	b.switchRecent()
	if b.active != btabs[0] {
		t.Fatalf("waiting tour did not return to anchor: tab %d", b.active.number)
	}

	// Title fallback waiting transitions feed the same ordering.
	c, ctabs := attentionTestApp(3)
	c.retitle(ctabs[1], "π ! One")
	c.retitle(ctabs[2], "π ! Two")
	c.switchRecent()
	if c.active != ctabs[2] {
		t.Fatalf("newest title waiting not first: tab %d", c.active.number)
	}
	c.switchRecent()
	if c.active != ctabs[1] {
		t.Fatalf("older title waiting not second: tab %d", c.active.number)
	}
	c.switchRecent()
	if c.active != ctabs[0] || c.flash != "↩ 回到原标签" {
		t.Fatalf("title waiting tour did not return: tab %d flash %q", c.active.number, c.flash)
	}
}

func TestAttentionAnchorDeadOrManualCancel(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	// A dead anchor is not replaced mid-tour; after the tour it falls back MRU.
	a, tabs := attentionTestApp(4)
	tabs[1].stateError, tabs[1].attentionSeq = true, 10
	tabs[2].stateMessage, tabs[2].attentionSeq = true, 20
	a.switchRecent()
	if a.active != tabs[1] || a.attentionAnchor != tabs[0] {
		t.Fatalf("first jump = tab %d anchor %v", a.active.number, a.attentionAnchor)
	}
	a.tabs = []*tab{tabs[1], tabs[2], tabs[3]}
	a.current = 0
	a.switchRecent()
	if a.active != tabs[2] || a.attentionAnchor != nil {
		t.Fatalf("jump after anchor died = tab %d anchor %v", a.active.number, a.attentionAnchor)
	}
	a.switchRecent()
	if a.active != tabs[1] {
		t.Fatalf("fallback after dead anchor = tab %d, want tab 2", a.active.number)
	}
	if a.attentionAnchor != nil || len(a.attentionVisited) != 0 {
		t.Fatal("dead-anchor fallback left tour state behind")
	}

	// A manual tab selection cancels the tour and its return anchor.
	b, btabs := attentionTestApp(3)
	btabs[1].stateWaiting, btabs[1].attentionSeq = true, 10
	b.switchRecent()
	if b.active != btabs[1] || b.attentionAnchor != btabs[0] {
		t.Fatalf("manual-cancel setup failed: tab %d anchor %v", b.active.number, b.attentionAnchor)
	}
	b.selectTab(2)
	if b.attentionAnchor != nil || len(b.attentionVisited) != 0 {
		t.Fatal("manual selection kept the attention tour")
	}
	b.switchRecent()
	if b.active != btabs[1] {
		t.Fatalf("Ctrl+Q after manual selection = tab %d, want MRU tab 2", b.active.number)
	}

	// If the anchor picks up a pending event while the tour runs, it stays
	// the return target rather than becoming a pending jump of its own.
	c, ctabs := attentionTestApp(3)
	ctabs[1].stateError, ctabs[1].attentionSeq = true, 10
	c.switchRecent()
	if c.active != ctabs[1] || c.attentionAnchor != ctabs[0] {
		t.Fatalf("anchor-pending setup failed: tab %d anchor %v", c.active.number, c.attentionAnchor)
	}
	c.applyStateEvent(ctabs[0], "message")
	c.switchRecent()
	if c.active != ctabs[0] || c.flash != "↩ 回到原标签" {
		t.Fatalf("anchor with pending event = tab %d flash %q", c.active.number, c.flash)
	}
	if ctabs[0].stateMessage {
		t.Fatal("returning to the anchor did not clear its pending marker")
	}
}

func TestAttentionSkipsFailedPendingTargetAndRemovePrunesVisited(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	dir := t.TempDir()
	anchor := &tab{id: newID(), label: label{number: 1, name: "anchor"}}
	failed := &tab{id: newID(), dormant: true, failed: true, label: label{number: 2, name: "failed", stateError: true}}
	failed.attentionSeq = 10
	msg := &tab{id: newID(), label: label{number: 3, name: "msg", stateMessage: true}}
	msg.attentionSeq = 20
	extra := &tab{id: newID(), dormant: true, label: label{number: 4, name: "extra"}}
	a := &app{
		storage: &workspace{file: filepath.Join(dir, "slot.json")},
		exe:     filepath.Join(dir, "missing-omp"), controlDir: dir,
		tabs: []*tab{anchor, failed, msg, extra}, active: anchor, current: 0, w: 20, h: 5, total: 80,
	}
	anchor.visited, a.visits = 1, 1

	a.switchRecent()
	if a.active != anchor || a.notice == "" {
		t.Fatalf("failed dormant target should stay put and alert: active %v notice %q", a.active, a.notice)
	}
	if seq, seen := a.attentionVisited[failed]; !seen || seq != failed.attentionSeq {
		t.Fatalf("failed target not marked visited: %v %d", seen, seq)
	}
	if a.attentionAnchor != anchor {
		t.Fatal("failed first jump lost the origin anchor")
	}
	a.switchRecent()
	if a.active != msg {
		t.Fatalf("second Ctrl+Q did not skip failed target: tab %d", a.active.number)
	}
	a.switchRecent()
	if a.active != anchor || a.flash != "↩ 回到原标签" {
		t.Fatalf("tour after skipped failure did not return: tab %d flash %q", a.active.number, a.flash)
	}

	a.attentionVisited = map[*tab]uint64{extra: 5}
	a.remove(extra, nil)
	if _, seen := a.attentionVisited[extra]; seen {
		t.Fatal("remove kept a stale attentionVisited pointer")
	}
}

func TestAttentionFlashOverlayAndLocalization(t *testing.T) {
	oldLang := uiLanguage
	t.Cleanup(func() { uiLanguage = oldLang })
	uiLanguage = "en"

	a, tabs := attentionTestApp(2)
	tabs[1].stateMessage, tabs[1].attentionSeq = true, 1
	a.alert("older notice")
	a.switchRecent()
	if a.active != tabs[1] || a.flash != "→ ✉ New message" || a.flashStyle != statePurple {
		t.Fatalf("English message flash = %q %q", a.flash, a.flashStyle)
	}
	if a.notice != "" {
		t.Fatal("jump hint did not supersede an older top-bar alert")
	}
	a.switchRecent()
	if a.flash != "↩ Back to original tab" || a.flashStyle != accent {
		t.Fatalf("English return flash = %q %q", a.flash, a.flashStyle)
	}
	for reason, want := range map[int]string{
		pendingWaiting: "→ ! Waiting approval",
		pendingError:   "→ ◆ Failed",
		pendingMessage: "→ ✉ New message",
		pendingDone:    "→ ● Done",
	} {
		if got, _ := attentionHint(reason); got != want {
			t.Fatalf("English hint %d = %q, want %q", reason, got, want)
		}
	}

	uiLanguage = "zh"
	for reason, want := range map[int]string{
		pendingWaiting: "→ ! 等待审批",
		pendingError:   "→ ◆ 执行失败",
		pendingMessage: "→ ✉ 收到新消息",
		pendingDone:    "→ ● 已完成",
	} {
		if got, _ := attentionHint(reason); got != want {
			t.Fatalf("Chinese hint %d = %q, want %q", reason, got, want)
		}
	}

	labels := []label{{number: 1, name: "one"}, {number: 2, name: "two"}}
	line, _, _ := bar(labels, 0, 60, 0)
	out := flashBar(line, 60, "→ ! 等待审批", stateAmber)
	if ansi.StringWidth(out) != 60 || !strings.Contains(ansi.Strip(out), "→ ! 等待审批") || !strings.Contains(out, stateAmber) {
		t.Fatalf("flash overlay width/text/style wrong: %q", ansi.Strip(out))
	}
	tooLong := strings.Repeat("宽", 40)
	if got := flashBar(line, 60, tooLong, stateAmber); got != line {
		t.Fatal("overlong flash should leave the bar untouched")
	}
}
