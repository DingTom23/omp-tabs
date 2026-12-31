package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestCompositeOverlayRowAndCJKBoundaries(t *testing.T) {
	base := "\x1b[38;2;200;100;100mLEFT中文内容END\x1b[0m" + strings.Repeat("·", 20)
	ov := panelBG + pale + "MENU" + reset
	got := compositeOverlayRow(base, ov, 6, 4, 30, false)
	plain := ansi.Strip(got)
	if w := ansi.StringWidth(got); w > 30 {
		t.Fatalf("composited width %d > 30: %q", w, plain)
	}
	if !strings.Contains(plain, "LEFT") || !strings.Contains(plain, "MENU") || !strings.Contains(plain, "···") {
		t.Fatalf("composited row lost base or overlay content: %q", plain)
	}
	if !strings.Contains(got, "\x1b[38;2;200;100;100m") {
		t.Fatalf("non-dimmed composite lost left ANSI color: %q", got)
	}

	dimmed := compositeOverlayRow(base, ov, 6, 4, 30, true)
	if !strings.Contains(dimmed, backdropDim) {
		t.Fatalf("dimBackdrop composite missing dim color: %q", dimmed)
	}
	if strings.Contains(dimmed, "\x1b[38;2;200;100;100m") {
		t.Fatalf("dimBackdrop composite kept bright original color: %q", dimmed)
	}
	if w := ansi.StringWidth(dimmed); w > 30 {
		t.Fatalf("dimBackdrop composited width %d > 30: %q", w, ansi.Strip(dimmed))
	}

	box := &overlayBox{top: 1, left: 4, width: 6, rows: []string{"[BOX!]"}, dimBackdrop: true}
	if row0 := box.apply(0, "hello world", 12); !strings.Contains(row0, backdropDim) || !strings.Contains(ansi.Strip(row0), "hello world") {
		t.Fatalf("row outside box not dimmed: %q", row0)
	}
	if row1 := box.apply(1, "0123456789ab", 12); ansi.Strip(row1) != "0123[BOX!]ab" {
		t.Fatalf("row inside box = %q, want %q", ansi.Strip(row1), "0123[BOX!]ab")
	}
}

func TestScrollThumbBounds(t *testing.T) {
	if _, _, ok := scrollThumb(0, 10, 10); ok {
		t.Fatal("expected no thumb when total == visible")
	}
	if _, _, ok := scrollThumb(0, 10, 5); ok {
		t.Fatal("expected no thumb when total < visible")
	}
	s0, e0, ok := scrollThumb(0, 10, 40)
	if !ok || s0 != 0 || e0 <= s0 || e0 >= 10 {
		t.Fatalf("top thumb = (%d,%d,%v)", s0, e0, ok)
	}
	s1, e1, ok := scrollThumb(30, 10, 40)
	if !ok || e1 != 10 || s1 <= s0 {
		t.Fatalf("bottom thumb = (%d,%d,%v)", s1, e1, ok)
	}
}

func TestFloatingOverlaysCompositeInPaint(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	// Wide transcript row so left and right edges stay visible around overlays,
	// with enough lines to populate scrollback.
	content := "LEFT_EDGE_TEXT" + strings.Repeat(" ", 42) + "RIGHT_EDGE_TEXT\r\n"
	a := livePane(t, 80, 20, strings.Repeat(content, 30))
	a.tabs[0].name = "Main"
	a.dirty, a.barDirty = true, true
	_ = capturePaint(t, a)

	// Right-click menu keeps LEFT_EDGE_TEXT / RIGHT_EDGE_TEXT alive.
	a.openTabMenu(0, 30)
	a.dirty = true
	_ = capturePaint(t, a)
	plainRow1 := ansi.Strip(a.frames[1])
	if !strings.Contains(plainRow1, "LEFT_EDGE_TEXT") || !strings.Contains(plainRow1, "RIGHT_EDGE_TEXT") {
		t.Fatalf("tab menu wiped underlying pane sides: %q", plainRow1)
	}
	a.closeTabMenu()

	// Switcher dims backdrop around centered box while keeping text visible.
	a.openSwitcher()
	a.dirty = true
	_ = capturePaint(t, a)
	if !strings.Contains(a.frames[0], backdropDim) {
		t.Fatalf("switcher did not dim backdrop row 0: %q", a.frames[0])
	}
	a.closeSwitcher()

	// Activity pill preserves left/right history output and lifts on hover.
	a.controlDir = t.TempDir()
	a.active.channel = filepath.Join(a.controlDir, "act.close")
	a.scrollBy(2)
	if err := os.Rename(a.active.channel+".watch", a.active.channel+".activity"); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	line := strings.Repeat("A", 12) + strings.Repeat(" ", a.w-24) + strings.Repeat("Z", 12)
	got := a.activityRow(line)
	plain := ansi.Strip(got)
	if !strings.Contains(plain, "AAAA") || !strings.Contains(plain, "ZZZZ") || !strings.Contains(plain, "↓") {
		t.Fatalf("activity pill wiped side text: %q", plain)
	}
	a.updateActivityHover(pointer{code: 35, x: a.activity.left, y: a.h + a.barRows()})
	if !a.activity.hovered {
		t.Fatal("activity hover did not activate")
	}
	hovered := a.activityRow(line)
	if !strings.Contains(hovered, selectedBG) {
		t.Fatalf("hovered activity pill missing highlight style: %q", hovered)
	}
}

func TestTopBarHoverAndDragDropIndicator(t *testing.T) {
	tabs := []label{
		{number: 1, name: "Alpha"},
		{number: 2, name: "Beta"},
		{number: 3, name: "Gamma"},
	}
	baseLines, hits, _ := renderBarView(tabs, 0, 80, 0, barView{mode: tabWidthNormal, rows: 1})
	var close1Col, addCol, tab1Col int
	for _, h := range hits {
		switch h.action {
		case 1:
			tab1Col = h.from
		case closeBase - 1:
			close1Col = h.from
		case addTab:
			addCol = h.from
		}
	}
	if tab1Col == 0 || close1Col == 0 || addCol == 0 {
		t.Fatalf("missing hits: %+v", hits)
	}

	// Hovering inactive tab lifts text foreground without adding a background block.
	hoverTab, _, _ := renderBarView(tabs, 0, 80, 0, barView{mode: tabWidthNormal, rows: 1, hoverValid: true, hoverAction: 1})
	if !strings.Contains(hoverTab[0], pale+"Beta") {
		t.Fatalf("hovered inactive tab did not lift foreground: %q", hoverTab[0])
	}
	if strings.Count(hoverTab[0], activeBar) != strings.Count(baseLines[0], activeBar) {
		t.Fatalf("hovered inactive tab unexpectedly added active background: %q", hoverTab[0])
	}

	// Hovering × highlights it red.
	hoverClose, _, _ := renderBarView(tabs, 0, 80, 0, barView{mode: tabWidthNormal, rows: 1, hoverValid: true, hoverAction: closeBase - 1})
	if !strings.Contains(hoverClose[0], stateRed) {
		t.Fatalf("hovered close button missing red highlight: %q", hoverClose[0])
	}

	// Hovering + highlights it accent.
	hoverAdd, _, _ := renderBarView(tabs, 0, 80, 0, barView{mode: tabWidthNormal, rows: 1, hoverValid: true, hoverAction: addTab})
	if !strings.Contains(hoverAdd[0], accent+"\x1b[1m + ") {
		t.Fatalf("hovered + missing accent highlight: %q", hoverAdd[0])
	}

	// Dragging tab 0 right onto tab 1 dims tab 0 and draws ┃ without changing width.
	dragLines, dragHits, _ := renderBarView(tabs, 0, 80, 0, barView{mode: tabWidthNormal, rows: 1, dragging: true, dragFrom: 0, dragTo: 1})
	if ansi.StringWidth(dragLines[0]) != 80 {
		t.Fatalf("drag bar width = %d, want 80", ansi.StringWidth(dragLines[0]))
	}
	if !strings.Contains(ansi.Strip(dragLines[0]), "┃") {
		t.Fatalf("drag bar missing insertion indicator ┃: %q", ansi.Strip(dragLines[0]))
	}
	if !strings.Contains(dragLines[0], stateDim+"\x1b[4mAlpha") {
		t.Fatalf("dragged tab title not dimmed: %q", dragLines[0])
	}
	if len(dragHits) != len(hits) {
		t.Fatalf("drag bar hits changed: %d vs %d", len(dragHits), len(hits))
	}
}

func TestSwitcherMouseHoverFuzzyHighlightAndScrollbar(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	mask := fuzzyMatchPositions("AlphaBeta", "ab")
	if len(mask) != 9 || !mask[0] || !mask[5] || mask[1] {
		t.Fatalf("fuzzyMatchPositions wrong: %v", mask)
	}

	f := newSwitcherFixture(t)
	a := f.app
	a.w, a.h = 80, 20
	vt := cvt.NewEmulator(80, 20)
	t.Cleanup(func() { _ = vt.Close() })
	f.main.vt = vt
	f.main.modes = map[int]bool{}
	f.main.out = make(chan []byte, 8)
	f.main.painted = true

	a.openSwitcher()
	a.switcherSetQuery("Alp")
	box := a.switcherBox()
	joined := strings.Join(box.rows, "\n")
	if !strings.Contains(joined, accent+"\x1b[1mAlp") {
		t.Fatalf("switcher filtered row missing fuzzy highlight:\n%s", joined)
	}

	// Unfiltered long list overflows and renders a scrollbar thumb ┃ on the right border.
	a.switcherSetQuery("")
	box = a.switcherBox()
	if !strings.Contains(strings.Join(box.rows, "\n"), scrollThumbColor+"┃") {
		t.Fatalf("overflowing switcher missing scrollbar thumb ┃:\n%s", strings.Join(box.rows, "\n"))
	}

	all := a.allSwitcherItems()
	desc, _, _ := switcherDescriptors(all)
	g := a.switcherGeometry(len(desc))
	// Hover second item row (index 2 in desc: header, item0, item1).
	itemRowY := -1
	for i := 0; i < g.listCap && a.switcher.top+i < len(desc); i++ {
		if !desc[a.switcher.top+i].header && desc[a.switcher.top+i].item == 1 {
			itemRowY = g.listTopY + i
			break
		}
	}
	if itemRowY < 0 {
		t.Fatal("could not find item 1 visible row")
	}
	a.switcherHover(pointer{code: 35, x: g.boxLeft + 5, y: a.screenY(itemRowY)})
	if a.switcher.cursor != 1 {
		t.Fatalf("switcherHover cursor = %d, want 1", a.switcher.cursor)
	}

	// Left-click activates the hovered item.
	targetTab := all[1].tab
	a.switcherMouse(pointer{code: 0, x: g.boxLeft + 5, y: a.screenY(itemRowY)})
	if a.switcher != nil || a.active != targetTab {
		t.Fatalf("switcher click failed: switcher=%v active=%v", a.switcher != nil, a.active == targetTab)
	}

	// Left-click outside box closes switcher.
	a.openSwitcher()
	a.switcherMouse(pointer{code: 0, x: 1, y: a.screenY(0)})
	if a.switcher != nil {
		t.Fatal("click outside switcher box did not close it")
	}
}

func TestMenuHoverSidebarPolishAndScrollbar(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	p1 := opsTestTab("One", 1)
	p2 := opsTestTab("Two", 2)
	a := &app{
		w: 90, h: 12, total: 90, folder: "demo",
		tabs: []*tab{p1, p2}, active: p1, current: 0,
		side: sidebar{open: true, focus: false, width: 30, view: viewAll},
	}
	a.openTabMenu(0, a.panelOffset()+10)
	left, _, _ := a.tabMenuLayout()
	a.menuHover(pointer{code: 35, x: a.panelOffset() + left + 2, y: a.screenY(3)})
	if a.menu.index != 2 {
		t.Fatalf("menuHover index = %d, want 2", a.menu.index)
	}
	a.closeTabMenu()

	// Populate enough history entries to trigger section rule + scrollbar thumb.
	for i := range 25 {
		a.side.history = append(a.side.history, historyEntry{ID: newID(), Title: "Hist " + string(rune('A'+i%26)), Modified: int64(1000 + i)})
	}
	var out strings.Builder
	a.paintPanel(&out)
	joined := strings.Join(a.side.frames, "\n")
	if !strings.Contains(joined, scrollThumbColor+"┃") {
		t.Fatalf("overflowing sidebar missing scrollbar thumb ┃:\n%s", joined)
	}
	if !strings.Contains(ansi.Strip(joined), "历史会话 ─────") {
		t.Fatalf("sidebar section rule not extended:\n%s", ansi.Strip(joined))
	}
	// Hover an inactive row (row 3 in panel).
	a.panelHover(pointer{code: 35, x: 5, y: a.screenY(3)})
	a.paintPanel(&out)
	if !strings.Contains(a.side.frames[3], sideHoverBG) {
		t.Fatalf("hovered sidebar row missing subtle hover bg: %q", a.side.frames[3])
	}
}

func TestRenameBarContinuousBackgroundAndFindBarClickToggles(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	a := livePane(t, 80, 10, "Alpha line\r\nBeta line\r\n")
	a.startRename(a.active)
	bar := a.renameBar(60)
	if ansi.StringWidth(bar) != 60 {
		t.Fatalf("renameBar width = %d, want 60", ansi.StringWidth(bar))
	}
	// Ensure no reset occurs immediately before trailing pad spaces.
	if idx := strings.Index(bar, "▌"); idx >= 0 {
		after := bar[idx+len("▌"):]
		if !strings.Contains(after, highlight+"   ") {
			t.Fatalf("renameBar padding dropped highlight background: %q", after)
		}
	}
	a.cancelRename()

	// Find bar zero-match uses stateRed and clicking Aa / .* toggles modes.
	a.openFind()
	a.find.query = "no-such-match"
	a.findUpdate(a.find, true)
	fb := a.findBar()
	if !strings.Contains(fb, stateRed+" 0/0 ") {
		t.Fatalf("zero-match findBar missing stateRed count: %q", fb)
	}
	if a.find.caseTo <= a.find.caseFrom || a.find.regexTo <= a.find.regexFrom {
		t.Fatalf("findBar did not record toggle hit spans: case=%d..%d regex=%d..%d",
			a.find.caseFrom, a.find.caseTo, a.find.regexFrom, a.find.regexTo)
	}
	// Hover & click Aa.
	caseX := a.find.caseFrom + 1
	a.pointer(pointer{code: 35, x: caseX, y: a.screenY(0)})
	if a.find.hoverOpt != 1 {
		t.Fatalf("findHover opt = %d, want 1", a.find.hoverOpt)
	}
	a.pointer(pointer{code: 0, x: caseX, y: a.screenY(0)})
	if !a.find.caseSensitive {
		t.Fatal("clicking Aa did not toggle caseSensitive")
	}
	// Click .*.
	regexX := a.find.regexFrom + 1
	a.pointer(pointer{code: 0, x: regexX, y: a.screenY(0)})
	if !a.find.regex {
		t.Fatal("clicking .* did not toggle regex")
	}
}
