package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

type switcherFixture struct {
	app      *app
	main     *tab
	pending  []*tab
	pin      *tab
	host     *tab
	closedID string
	histID   string
	forkID   string
	subID    string
	subWait  string
	subDone  string
	childID  string
}

func newSwitcherFixture(t *testing.T) *switcherFixture {
	t.Helper()
	dir := t.TempDir()
	f := &switcherFixture{
		closedID: newID(),
		histID:   newID(),
		forkID:   newID(),
		childID:  newID(),
		subID:    newID(),
		subWait:  newID(),
		subDone:  newID(),
	}
	pin := &tab{id: newID(), label: label{
		number: 1, name: "Auto title", customName: "Pinned note", pinned: true, working: true,
	}}
	main := &tab{id: newID(), channel: filepath.Join(dir, "main"), label: label{number: 2, name: "Main"}}
	betaN := &tab{id: newID(), label: label{number: 3, name: "Alpha"}}
	beta := &tab{id: newID(), label: label{number: 4, name: "Beta"}}
	gamma := &tab{id: newID(), label: label{number: 5, name: "Gamma"}}
	delta := &tab{id: newID(), label: label{number: 6, name: "Delta"}}
	eps := &tab{id: newID(), label: label{number: 7, name: "Epsilon"}}
	host := &tab{id: newID(), label: label{number: 8, name: "Sub Host"}}
	betaN.stateWaiting, betaN.attentionSeq = true, 10
	beta.stateWaiting, beta.attentionSeq = true, 20
	gamma.stateError, gamma.attentionSeq = true, 30
	delta.stateMessage, delta.attentionSeq = true, 40
	eps.unread, eps.attentionSeq = true, 50
	host.subs.data = subSnapshot{
		V: 1, Session: host.id, Owner: "owner-1",
		Subs: []subInfo{
			{Ref: 1, ID: "s1", Name: "Worker Ant", State: "running", SessionID: f.subID},
			{Ref: 2, ID: "s2", Name: "Waiting Bee", State: "running", SessionID: f.subWait, Prompt: &subPrompt{ID: "p1", Kind: "confirm", Title: "Allow?"}},
			{Ref: 3, ID: "s3", Name: "Finished Cat", State: "completed", SessionID: f.subDone},
		},
	}
	main.subs.data = subSnapshot{V: 1, Session: main.id, Owner: "owner-1"}
	a := &app{
		w: 80, h: 24, total: 80,
		tabs:   []*tab{pin, main, betaN, beta, gamma, delta, eps, host},
		active: main, current: 1,
		closed: []closedTab{
			{ID: f.closedID, Index: 4, Pinned: true, CustomName: "ClosedAlias", Title: "Closed One"},
			{ID: betaN.id, Index: 0, Title: "Open duplicate"},
		},
		side: sidebar{history: []historyEntry{
			{ID: f.histID, Title: "Old History", Modified: 1700000000000, Kind: "session"},
			{ID: beta.id, Title: "Open History", Modified: 1700000001000, Kind: "session"},
			{ID: f.closedID, Title: "Closed History", Modified: 1700000002000, Kind: "session"},
			{ID: f.subID, Title: "Worker Ant History", Modified: 1700000003000, Kind: "subsession", SubID: "s1", SubState: "running"},
			{ID: f.childID, Title: "Finished Child", Modified: 1700000004000, Kind: "subsession", SubState: "completed"},
			{ID: f.forkID, Title: "Fork Branch", Modified: 1700000005000, Kind: "fork"},
		}},
	}
	f.app = a
	f.main = main
	f.pending = []*tab{beta, betaN, gamma, delta, eps}
	f.pin = pin
	f.host = host
	return f
}

func switcherTitles(items []switcherItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.title
	}
	return out
}

func switcherIndex(items []switcherItem, match func(switcherItem) bool) int {
	for i, it := range items {
		if match(it) {
			return i
		}
	}
	return -1
}

func TestSwitcherSectionsFilteringAndKeyboard(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	f := newSwitcherFixture(t)
	a := f.app

	a.openSwitcher()
	if a.switcher == nil {
		t.Fatal("switcher did not open")
	}
	if !a.owns(chord{'x', 0}) || !a.owns(chord{'t', altMod}) {
		t.Fatal("switcher did not own keyboard")
	}
	items := a.switcherItems()
	if len(items) != 14 {
		t.Fatalf("switcher items = %d: %v", len(items), switcherTitles(items))
	}
	// Sections are ordered: pending, open tabs, active subs, closed, history.
	for i := 1; i < len(items); i++ {
		if items[i].section < items[i-1].section {
			t.Fatalf("sections out of order at %d: %d -> %d", i, items[i-1].section, items[i].section)
		}
	}
	if got := switcherTitles(items[:6]); !slices.Equal(got, []string{"Beta", "Alpha", "Sub Host", "Gamma", "Delta", "Epsilon"}) {
		t.Fatalf("pending order = %v", got)
	}
	wantMarks := []struct {
		mark, color string
	}{
		{"!", stateAmber}, {"!", stateAmber}, {"!", stateAmber}, {"◆", stateRed}, {"✉", statePurple}, {"●", stateGreen},
	}
	for i, want := range wantMarks {
		if items[i].icon != want.mark || items[i].color != want.color {
			t.Fatalf("pending %d mark = %q %q, want %q %q", i, items[i].icon, items[i].color, want.mark, want.color)
		}
	}
	if items[6].section != switchOpenTab || items[6].title != "Pinned note" || items[6].tab != f.pin || !strings.Contains(items[6].detail, "#1") || !strings.Contains(items[6].detail, "已固定") {
		t.Fatalf("pinned open item = %+v", items[6])
	}
	if items[7].title != "Main" || items[7].tab != f.main {
		t.Fatalf("main open item = %+v", items[7])
	}
	var subs []switcherItem
	var closed []switcherItem
	var history []switcherItem
	for _, it := range items {
		switch it.section {
		case switchSub:
			subs = append(subs, it)
		case switchClosed:
			closed = append(closed, it)
		case switchHistory:
			history = append(history, it)
		}
	}
	if len(subs) != 2 || subs[0].title != "Worker Ant" || subs[1].title != "Waiting Bee" || subs[0].host != f.host || subs[0].subID != "s1" || subs[0].preview != f.subID {
		t.Fatalf("Active subsessions = %+v", subs)
	}
	if subs[1].icon != "!" || subs[1].color != stateAmber {
		t.Fatalf("waiting prompt sub mark = %q %q", subs[1].icon, subs[1].color)
	}
	if len(closed) != 1 || closed[0].id != f.closedID || closed[0].title != "Closed One" || !strings.Contains(closed[0].detail, "#5") || !strings.Contains(closed[0].detail, "已关闭") {
		t.Fatalf("Recent closed = %+v", closed)
	}
	if got := switcherTitles(history); !slices.Equal(got, []string{"Old History", "Finished Child", "Fork Branch"}) {
		t.Fatalf("History = %v", got)
	}
	for _, it := range history {
		if it.id == f.subID || it.id == f.closedID || it.id == f.main.id {
			t.Fatalf("history leaked duplicate item: %+v", it)
		}
	}

	// Fuzzy filtering matches titles, custom names, numbers and status keywords.
	filter := func(query string) []string {
		a.switcher.query = query
		defer func() { a.switcher.query = "" }()
		return switcherTitles(a.switcherItems())
	}
	if got := filter("Alp"); !slices.Equal(got, []string{"Alpha"}) {
		t.Fatalf("Alp = %v", got)
	}
	if got := filter("wkr"); !slices.Contains(got, "Worker Ant") {
		t.Fatalf("wkr = %v", got)
	}
	if got := filter("GAMMA"); !slices.Equal(got, []string{"Gamma"}) {
		t.Fatalf("GAMMA = %v", got)
	}
	if got := filter("#3"); !slices.Contains(got, "Alpha") {
		t.Fatalf("#3 = %v", got)
	}
	if got := filter("等待审批"); !slices.Contains(got, "Beta") || !slices.Contains(got, "Alpha") || slices.Contains(got, "Gamma") {
		t.Fatalf("等待审批 = %v", got)
	}
	if got := filter("pinned"); !slices.Contains(got, "Pinned note") || !slices.Contains(got, "Closed One") {
		t.Fatalf("pinned = %v", got)
	}
	if got := filter("zzzzzz"); len(got) != 0 {
		t.Fatalf("zzzzzz = %v", got)
	}

	// Typing filters, backspace/Ctrl+U edit, arrows wrap, Esc closes.
	a.typeIn([]byte("Alp"))
	if a.switcher.query != "Alp" || len(a.switcherItems()) != 1 || a.switcher.cursor != 0 {
		t.Fatalf("typed query: %q cursor=%d items=%d", a.switcher.query, a.switcher.cursor, len(a.switcherItems()))
	}
	a.typeIn([]byte("\x7f"))
	if a.switcher.query != "Al" {
		t.Fatalf("backspace = %q", a.switcher.query)
	}
	a.typeIn([]byte("\x15"))
	if a.switcher.query != "" {
		t.Fatalf("ctrl+u = %q", a.switcher.query)
	}
	items = a.switcherItems()
	a.typeIn([]byte("\x1b[A"))
	if a.switcher.cursor != len(items)-1 {
		t.Fatalf("up wrap = %d", a.switcher.cursor)
	}
	a.typeIn([]byte("\x1b[B"))
	if a.switcher.cursor != 0 {
		t.Fatalf("down wrap = %d", a.switcher.cursor)
	}
	a.typeIn([]byte("\x1b[B"))
	if a.switcher.cursor != 1 {
		t.Fatalf("down = %d", a.switcher.cursor)
	}
	a.typeIn([]byte("\x1b[F"))
	if a.switcher.cursor != len(items)-1 {
		t.Fatalf("End = %d", a.switcher.cursor)
	}
	a.typeIn([]byte("\x1b[H"))
	if a.switcher.cursor != 0 {
		t.Fatalf("Home = %d", a.switcher.cursor)
	}
	a.typeIn([]byte(strings.Repeat("x", maxSwitchQuery+20)))
	if got := len([]rune(a.switcher.query)); got != maxSwitchQuery {
		t.Fatalf("query length = %d, want %d", got, maxSwitchQuery)
	}
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte("\x1b"))
	if a.switcher != nil {
		t.Fatal("Esc did not close switcher")
	}
}

func TestSwitcherEnterActivationAllSections(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	f := newSwitcherFixture(t)
	a := f.app

	activate := func(match func(switcherItem) bool) {
		t.Helper()
		items := a.switcherItems()
		idx := switcherIndex(items, match)
		if idx < 0 {
			t.Fatalf("item not found among %v", switcherTitles(items))
		}
		a.switcher.cursor = idx
		a.typeIn([]byte("\r"))
	}

	// Pending event jumps directly to the tab.
	a.openSwitcher()
	activate(func(it switcherItem) bool { return it.title == "Gamma" })
	if a.switcher != nil || a.active != f.pending[2] {
		t.Fatalf("pending activation: active=%q", a.active.name)
	}

	// Open tab item switches directly.
	a.selectTab(1)
	a.openSwitcher()
	activate(func(it switcherItem) bool { return it.title == "Pinned note" })
	if a.switcher != nil || a.active != f.pin {
		t.Fatalf("open activation: active=%q", a.active.name)
	}

	// Active subsession switches to its parent tab and opens the child view.
	a.selectTab(1)
	a.openSwitcher()
	activate(func(it switcherItem) bool { return it.title == "Worker Ant" })
	if a.switcher != nil || a.active != f.host || f.host.subs.view != "s1" {
		t.Fatalf("sub activation: active=%q view=%q", a.active.name, f.host.subs.view)
	}
	f.host.subs.closeView()

	// Alt+Enter previews without switching and writes only a peek request.
	peek := f.main.channel + ".peek"
	a.selectTab(1)
	a.openSwitcher()
	items := a.switcherItems()
	idx := switcherIndex(items, func(it switcherItem) bool { return it.title == "Old History" })
	a.switcher.cursor = idx
	a.typeIn([]byte("\x1b\r"))
	if a.switcher != nil || a.active != f.main {
		t.Fatalf("preview closed/switched wrong: switcher=%v active=%q", a.switcher != nil, a.active.name)
	}
	if data, err := os.ReadFile(peek); err != nil || string(data) != f.histID {
		t.Fatalf("preview peek = %q %v", string(data), err)
	}
	_ = os.Remove(peek)

	a.openSwitcher()
	items = a.switcherItems()
	idx = switcherIndex(items, func(it switcherItem) bool { return it.title == "Worker Ant" })
	a.switcher.cursor = idx
	a.typeIn([]byte("\x1b[13;3u")) // Alt+Enter
	if data, err := os.ReadFile(peek); err != nil || string(data) != f.subID {
		t.Fatalf("sub preview peek = %q %v", string(data), err)
	}
	if f.main.subs.view != "" {
		t.Fatal("preview switched into sub view")
	}
}

func TestSwitcherClosedAndHistoryOpenSpawn(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	f := newSwitcherFixture(t)
	a := f.app
	dir := t.TempDir()
	s := &workspace{file: filepath.Join(dir, "window-1.json")}
	a.storage = s
	a.exe = os.Args[0]
	a.controlDir = dir
	a.config = filepath.Join(dir, "omp-tabs.yml")
	a.events = make(chan event, 32)
	a.closed = []closedTab{{ID: f.closedID, Index: 2, Pinned: true, CustomName: "Revived", Title: "Closed One"}}
	// Give existing tabs channels inside the test directory as well.
	for i, tb := range a.tabs {
		tb.channel = filepath.Join(dir, fmt.Sprintf("tab%d", i))
	}
	defer cleanupSpawnedTabs(a)

	// Enter on recently closed revives it with name/pin.
	a.openSwitcher()
	items := a.switcherItems()
	idx := switcherIndex(items, func(it switcherItem) bool { return it.section == switchClosed })
	if idx < 0 {
		t.Fatalf("closed item missing: %v", switcherTitles(items))
	}
	a.switcher.cursor = idx
	a.typeIn([]byte("\r"))
	if a.switcher != nil {
		t.Fatal("switcher stayed open after closed activation")
	}
	var revived *tab
	for _, tb := range a.tabs {
		if tb.id == f.closedID {
			revived = tb
		}
	}
	if revived == nil || a.active != revived || !revived.pinned || revived.customName != "Revived" || len(a.closed) != 0 {
		t.Fatalf("closed activation: revived=%+v active=%v closed=%d", revived, a.active == revived, len(a.closed))
	}
	if revived.channel == "" || revived.p == nil {
		t.Fatalf("revived tab not started: %+v", revived)
	}

	// Enter on history opens that saved session.
	before := len(a.tabs)
	a.openSwitcher()
	items = a.switcherItems()
	idx = switcherIndex(items, func(it switcherItem) bool { return it.title == "Old History" })
	if idx < 0 {
		t.Fatalf("history item missing: %v", switcherTitles(items))
	}
	a.switcher.cursor = idx
	a.typeIn([]byte("\r"))
	if a.switcher != nil || len(a.tabs) != before+1 || a.active == nil || a.active.id != f.histID {
		t.Fatalf("history activation: tabs=%d active=%+v", len(a.tabs), a.active)
	}
	// The history entry now matches the open tab and is no longer listed.
	a.openSwitcher()
	if idx := switcherIndex(a.switcherItems(), func(it switcherItem) bool { return it.section == switchHistory && it.id == f.histID }); idx >= 0 {
		t.Fatal("opened history session still listed as history")
	}
	a.closeSwitcher()
}

func TestSwitcherHistoryOwnedElsewherePreviews(t *testing.T) {
	f := newSwitcherFixture(t)
	a := f.app
	dir := t.TempDir()
	otherSlot := filepath.Join(dir, "window-2.json")
	otherLock, err := lockSlot(otherSlot)
	if err != nil {
		t.Fatal(err)
	}
	defer otherLock.Close()
	data, _ := json.Marshal(checkpoint{Version: 1, Tabs: []string{f.histID}, Active: f.histID})
	if err := os.WriteFile(otherSlot, data, 0600); err != nil {
		t.Fatal(err)
	}
	a.storage = &workspace{file: filepath.Join(dir, "window-1.json")}

	a.openSwitcher()
	items := a.switcherItems()
	idx := switcherIndex(items, func(it switcherItem) bool { return it.section == switchHistory && it.id == f.histID })
	if idx < 0 {
		t.Fatalf("owned history item missing: %v", switcherTitles(items))
	}
	a.switcher.cursor = idx
	a.typeIn([]byte("\r"))
	if data, err := os.ReadFile(f.main.channel + ".peek"); err != nil || string(data) != f.histID {
		t.Fatalf("owned history preview = %q %v", string(data), err)
	}
	if a.switcher != nil || len(a.tabs) != 8 || a.active != f.main || a.notice != "" {
		t.Fatalf("owned history activation changed state: switcher=%v tabs=%d active=%v notice=%q",
			a.switcher != nil, len(a.tabs), a.active == f.main, a.notice)
	}
}

func TestSwitcherOwnsKeyboardAndMouse(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	f := newSwitcherFixture(t)
	a := f.app
	a.tabs[1].out = make(chan []byte, 8)
	before := len(a.tabs)
	a.openSwitcher()
	if !a.owns(chord{'t', altMod}) || !a.owns(chord{'w', altMod}) || !a.owns(chord{'q', ctrlMod}) {
		t.Fatal("owns false while switcher open")
	}
	// Shortcut keys and text must never reach the active program or actions.
	var p parser
	p.feed(a, []byte("\x1bt\x1bw\x1bq")) // Alt+T, Alt+W, Ctrl+Q
	if len(a.tabs) != before || a.switcher == nil || len(a.tabs[1].out) != 0 {
		t.Fatalf("shortcut leaked: tabs=%d switcher=%v out=%d", len(a.tabs), a.switcher != nil, len(a.tabs[1].out))
	}
	p.feed(a, []byte("Ga"))
	if a.switcher.query != "Ga" || len(a.tabs[1].out) != 0 {
		t.Fatalf("typed key leaked: query=%q out=%d", a.switcher.query, len(a.tabs[1].out))
	}
	a.typeIn([]byte("\x15"))
	a.tabs[1].modes = map[int]bool{2004: true}
	p.feed(a, []byte("\x1b[200~Hi\x1b[201~"))
	if a.switcher == nil || a.switcher.query != "Hi" || len(a.tabs[1].out) != 0 || a.pasting {
		t.Fatalf("paste leaked or not consumed: query=%q out=%d pasting=%v", a.switcher.query, len(a.tabs[1].out), a.pasting)
	}
	a.typeIn([]byte("\x15"))
	// Pointer events are swallowed and the wheel moves selection.
	cur := a.switcher.cursor
	a.pointer(pointer{code: 0, x: 25, y: 1})
	if a.menu != nil || a.switcher == nil {
		t.Fatal("pointer click leaked out of switcher")
	}
	a.pointer(pointer{code: 65, x: 5, y: 5})
	if a.switcher.cursor == cur {
		t.Fatal("wheel did not move switcher selection")
	}
	a.pointer(pointer{code: 0, x: 5, y: 5, release: true})
	if a.menu != nil || a.switcher == nil {
		t.Fatal("pointer release closed switcher")
	}
	// Pressing the bound switcher shortcut again closes the palette.
	a.typeIn([]byte("\x1bp"))
	if a.switcher != nil {
		t.Fatal("Alt+P did not toggle switcher closed")
	}
	// Modal changes refresh an open switcher.
	a.openSwitcher()
	a.dirty = false
	a.rememberClosed(&tab{id: newID(), label: label{name: "fresh"}}, 0)
	if !a.dirty {
		t.Fatal("rememberClosed did not invalidate switcher paint")
	}
	a.dirty = false
	a.applyStateBeacon(a.tabs[2], []byte(`{"v":1,"seq":1,"state":"error"}`))
	if !a.dirty {
		t.Fatal("state beacon did not invalidate switcher paint")
	}
	a.dirty = false
	a.retitle(a.tabs[2], "π > Renamed")
	if !a.dirty {
		t.Fatal("retitle did not invalidate switcher paint")
	}
}

func TestSwitcherOverlayRenderingAndLayout(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	f := newSwitcherFixture(t)
	a := f.app
	a.h = 32
	vt := cvt.NewEmulator(80, 32)
	t.Cleanup(func() { _ = vt.Close() })
	f.main.vt = vt
	f.main.modes = map[int]bool{}
	f.main.out = make(chan []byte, 8)
	f.main.painted = true
	f.main.channel = filepath.Join(t.TempDir(), "main")

	a.openSwitcher()
	rows := a.repaint(t)
	text := strings.Join(rows, "\n")
	for _, want := range []string{"快速切换", "待处理事件", "已打开标签", "活跃子会话", "刚关闭标签", "历史会话", "Beta", "Pinned note", "Worker Ant", "Closed One", "Old History", "› "} {
		if !strings.Contains(text, want) {
			t.Fatalf("overlay missing %q:\n%s", want, text)
		}
	}
	for _, row := range a.frames {
		if w := ansi.StringWidth(row); w > a.w {
			t.Fatalf("painted row width %d > %d: %q", w, a.w, ansi.Strip(row))
		}
	}
	raw := strings.Join(a.frames, "\n")
	if !strings.Contains(raw, selectedBG) || !strings.Contains(raw, stateRed) || !strings.Contains(raw, statePurple) {
		t.Fatal("switcher rows lost selection background or pending colors")
	}
	// Filter text and match count update the overlay.
	a.typeIn([]byte("Alp"))
	rows = a.repaint(t)
	text = strings.Join(rows, "\n")
	if !strings.Contains(text, "Alp") || !strings.Contains(text, "1/14") || !strings.Contains(text, "Alpha") || strings.Contains(text, "Beta") {
		t.Fatalf("filtered overlay wrong:\n%s", text)
	}
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte("no-such-session"))
	rows = a.repaint(t)
	if !strings.Contains(strings.Join(rows, "\n"), "没有匹配项") {
		t.Fatalf("empty overlay missing message:\n%s", strings.Join(rows, "\n"))
	}
	for _, row := range a.frames {
		if w := ansi.StringWidth(row); w > a.w {
			t.Fatalf("empty overlay row width %d > %d", w, a.w)
		}
	}
	// English localization.
	a.typeIn([]byte("\x15"))
	uiLanguage = "en"
	rows = a.repaint(t)
	text = strings.Join(rows, "\n")
	for _, want := range []string{"Quick switcher", "Needs attention", "Open tabs", "Active subsessions", "Recently closed", "History", "Alt+Enter preview"} {
		if !strings.Contains(text, want) {
			t.Fatalf("English overlay missing %q:\n%s", want, text)
		}
	}
	uiLanguage = "zh"

	// Width/height bounds across normal, compact and tiny sizes.
	all := a.allSwitcherItems()
	for _, sz := range [][2]int{{10, 1}, {20, 4}, {26, 8}, {27, 9}, {28, 9}, {30, 8}, {80, 24}, {120, 30}} {
		a.w, a.h = sz[0], sz[1]
		a.switcher = &switcherState{}
		out := a.switcherOverlay()
		if len(out) != a.h {
			t.Fatalf("%dx%d overlay rows = %d", a.w, a.h, len(out))
		}
		for _, row := range out {
			if w := ansi.StringWidth(row); w > a.w {
				t.Fatalf("%dx%d row width %d > %d: %q", a.w, a.h, w, a.w, ansi.Strip(row))
			}
		}
	}
	if len(all) != 14 {
		t.Fatalf("fixture items changed: %d", len(all))
	}
	// Compact mode still shows the search prompt and list.
	a.w, a.h = 26, 8
	a.switcher = &switcherState{}
	compact := strings.Join(a.switcherOverlay(), "\n")
	if !strings.Contains(ansi.Strip(compact), "快速切换") || !strings.Contains(ansi.Strip(compact), "Beta") {
		t.Fatalf("compact overlay missing content:\n%s", ansi.Strip(compact))
	}
}

func TestSwitcherScrollingKeepsSelectionVisible(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	vt := cvt.NewEmulator(80, 14)
	t.Cleanup(func() { _ = vt.Close() })
	front := &tab{id: newID(), vt: vt, modes: map[int]bool{}, out: make(chan []byte, 8), channel: filepath.Join(t.TempDir(), "0"), painted: true, label: label{number: 1, name: "tab 0"}}
	a := &app{w: 80, h: 14, total: 80, tabs: []*tab{front}, active: front}
	for i := 1; i < 40; i++ {
		a.tabs = append(a.tabs, &tab{id: newID(), label: label{number: i + 1, name: fmt.Sprintf("tab %02d", i)}})
	}
	a.openSwitcher()
	for range 30 {
		a.typeIn([]byte("\x1b[B"))
	}
	rows := a.repaint(t)
	if a.switcher.top == 0 {
		t.Fatal("long switcher list did not scroll")
	}
	text := strings.Join(rows, "\n")
	if !strings.Contains(text, "tab 30") || !strings.Contains(text, "› ") {
		t.Fatalf("selected row not visible after scrolling:\n%s", text)
	}
	for _, row := range a.frames {
		if w := ansi.StringWidth(row); w > a.w {
			t.Fatalf("scrolled row width %d > %d", w, a.w)
		}
	}
	a.typeIn([]byte("\x1b"))
	rows = a.repaint(t)
	if strings.Contains(strings.Join(rows, "\n"), "快速切换") {
		t.Fatal("overlay remained after closing switcher")
	}
}

func TestSwitcherPollHistoryInvalidatesWhileOpen(t *testing.T) {
	dir := t.TempDir()
	active := &tab{id: newID(), channel: filepath.Join(dir, "1"), label: label{number: 1, name: "Main"}}
	a := &app{w: 80, h: 24, total: 80, tabs: []*tab{active}, active: active, controlDir: dir}
	a.openSwitcher()
	entry := historyEntry{ID: newID(), Title: "Fresh History", Modified: 100}
	data := fmt.Sprintf(`[{"id":%q,"title":%q,"modified":%d}]`, entry.ID, entry.Title, entry.Modified)
	if err := os.WriteFile(active.channel+".history", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	a.dirty = false
	a.pollPanel()
	if !a.dirty || len(a.side.history) != 1 || a.side.history[0].ID != entry.ID {
		t.Fatalf("history poll did not refresh switcher: dirty=%v history=%+v", a.dirty, a.side.history)
	}
}
