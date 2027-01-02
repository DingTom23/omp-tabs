package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func opsTestTab(name string, number int) *tab {
	return &tab{id: newID(), label: label{name: name, number: number}}
}

func cleanupSpawnedTabs(a *app) {
	for _, t := range a.tabs {
		if t == nil {
			continue
		}
		if t.process != nil {
			_ = t.process.Kill()
		}
		if t.claim != nil {
			_ = t.claim.Close()
			t.claim = nil
		}
		t.releaseReservation()
		if t.channel != "" {
			t.removeChannel()
		}
	}
}

func TestClosedStackReopenAndOwnership(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	// Window-level stack keeps the newest 20 valid UUID sessions, deduplicated.
	a := &app{w: 80, h: 24, total: 80}
	var tabs []*tab
	for i := 0; i < 25; i++ {
		tb := opsTestTab(fmt.Sprintf("tab%d", i), i+1)
		tabs = append(tabs, tb)
		a.rememberClosed(tb, i)
	}
	if len(a.closed) != maxClosedTabs || a.closed[0].ID != tabs[24].id || a.closed[0].Index != 24 || a.closed[19].ID != tabs[5].id {
		t.Fatalf("closed stack = %d %+v", len(a.closed), a.closed)
	}
	dup := &tab{id: tabs[10].id, label: label{name: "Again", customName: "Alias", pinned: true}}
	a.rememberClosed(dup, 1)
	if len(a.closed) != maxClosedTabs || a.closed[0].ID != dup.id || a.closed[0].Index != 1 || !a.closed[0].Pinned || a.closed[0].CustomName != "Alias" {
		t.Fatalf("dedupe failed: %+v", a.closed[0])
	}
	a.rememberClosed(&tab{}, 0)
	a.rememberClosed(&tab{id: "not-a-uuid"}, 0)
	if len(a.closed) != maxClosedTabs {
		t.Fatalf("invalid sessions entered closed stack: %d", len(a.closed))
	}

	// Reopening a session already open simply selects it and removes the entry.
	openA, openB := opsTestTab("A", 1), opsTestTab("B", 2)
	already := &app{tabs: []*tab{openA, openB}, active: openA, current: 0, w: 80, h: 24, total: 80}
	already.closed = []closedTab{{ID: openB.id, Index: 1, Pinned: true, CustomName: "B alias"}}
	already.reopenClosedTab()
	if already.active != openB || len(already.closed) != 0 || len(already.tabs) != 2 {
		t.Fatalf("already-open reopen: active=%v closed=%d tabs=%d", already.active == openB, len(already.closed), len(already.tabs))
	}

	// Failed starts keep the closed entry so the user can retry.
	dir := t.TempDir()
	failID := newID()
	fail := &app{
		exe: filepath.Join(dir, "missing-omp"), controlDir: dir, w: 80, h: 24, total: 80,
		tabs: []*tab{opsTestTab("kept", 1)}, active: opsTestTab("anchor", 2),
		closed: []closedTab{{ID: failID, Index: 0, Pinned: true, CustomName: "Keep me", Title: "closed"}},
	}
	fail.active = fail.tabs[0]
	fail.reopenClosedTab()
	if len(fail.closed) != 1 || len(fail.tabs) != 1 || fail.active != fail.tabs[0] || fail.notice == "" {
		t.Fatalf("failed reopen changed state: closed=%d tabs=%d notice=%q", len(fail.closed), len(fail.tabs), fail.notice)
	}

	// A session owned by another live window is not stolen.
	otherDir := t.TempDir()
	ownedID := newID()
	otherSlot := filepath.Join(otherDir, "window-2.json")
	otherLock, err := lockSlot(otherSlot)
	if err != nil {
		t.Fatal(err)
	}
	defer otherLock.Close()
	data, _ := json.Marshal(checkpoint{Version: 1, Tabs: []string{ownedID}})
	if err := os.WriteFile(otherSlot, data, 0600); err != nil {
		t.Fatal(err)
	}
	owned := &app{
		storage: &workspace{file: filepath.Join(otherDir, "window-1.json")},
		exe:     filepath.Join(otherDir, "missing-omp"), controlDir: otherDir, w: 80, h: 24, total: 80,
		tabs: []*tab{opsTestTab("mine", 1)}, closed: []closedTab{{ID: ownedID, Index: 1}},
	}
	owned.active = owned.tabs[0]
	owned.reopenClosedTab()
	if len(owned.closed) != 1 || len(owned.tabs) != 1 || !strings.Contains(owned.notice, "另一个窗口") {
		t.Fatalf("owned reopen: closed=%d tabs=%d notice=%q", len(owned.closed), len(owned.tabs), owned.notice)
	}

	// Successful reopen restores pin/name/position and persists the layout.
	spawnDir := t.TempDir()
	storage := &workspace{file: filepath.Join(spawnDir, "window-1.json")}
	pinnedA := opsTestTab("Pinned A", 1)
	pinnedA.pinned = true
	normalB := opsTestTab("Normal B", 2)
	normalC := opsTestTab("Normal C", 3)
	restoredID := newID()
	live := &app{
		storage: storage, exe: os.Args[0], controlDir: spawnDir, config: filepath.Join(spawnDir, "omp-tabs.yml"),
		events: make(chan event, 32), w: 80, h: 24, total: 80,
		tabs: []*tab{pinnedA, normalB, normalC}, active: pinnedA, current: 0,
		closed: []closedTab{{ID: restoredID, Index: 1, Pinned: true, CustomName: "固定别名", Title: "old title"}},
	}
	live.reopenClosedTab()
	defer cleanupSpawnedTabs(live)
	if len(live.closed) != 0 || len(live.tabs) != 4 {
		t.Fatalf("reopen result: closed=%d tabs=%d notice=%q", len(live.closed), len(live.tabs), live.notice)
	}
	var restored *tab
	for i, tb := range live.tabs {
		if tb.id == restoredID {
			restored = tb
			if i != 1 {
				t.Fatalf("restored pinned tab index = %d, want 1", i)
			}
		}
	}
	if restored == nil || !restored.pinned || restored.customName != "固定别名" || live.active != restored || restored.number != 2 {
		t.Fatalf("restored tab = %+v active=%v", restored, live.active == restored)
	}
	// selectTab now debounces its checkpoint; the next UI tick flushes it.
	if live.checkpointDue.IsZero() {
		t.Fatal("selectTab did not schedule a debounced checkpoint")
	}
	if saved := loadCheckpoint(storage.file); saved.Active == restoredID {
		t.Fatal("selectTab checkpoint was not debounced")
	}
	live.flushCheckpoint(time.Now().Add(time.Second), false)
	saved := loadCheckpoint(storage.file)
	if len(saved.Tabs) != 4 || saved.Tabs[1] != restoredID || saved.Active != restoredID {
		t.Fatalf("saved layout = %+v", saved)
	}
	if len(saved.Pinned) != 2 || saved.Pinned[0] != pinnedA.id || saved.Pinned[1] != restoredID {
		t.Fatalf("saved pinned = %v", saved.Pinned)
	}
	if saved.Names[restoredID] != "固定别名" {
		t.Fatalf("saved names = %v", saved.Names)
	}
}

func TestCheckpointPinnedAndNamesCompatibility(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "window-1.json")
	one, two := newID(), newID()
	legacy := fmt.Sprintf(`{"version":1,"tabs":[%q,%q],"active":%q,"sidebar":true}`, one, two, two)
	if err := os.WriteFile(file, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	got := loadCheckpoint(file)
	if len(got.Tabs) != 2 || got.Active != two || got.Pinned != nil || got.Names != nil {
		t.Fatalf("legacy checkpoint = %+v", got)
	}

	// Old fields alone still serialize without new fields (omitempty).
	s := &workspace{file: file}
	if err := s.save(checkpoint{Version: 1, Tabs: []string{one}}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"pinned"`) || strings.Contains(string(raw), `"names"`) {
		t.Fatalf("empty new fields not omitted: %s", raw)
	}

	long := strings.Repeat("名", maxTabName+20)
	newer := checkpoint{
		Version: 1, Tabs: []string{one, two}, Active: one,
		Pinned: []string{two, "bogus", two},
		Names:  map[string]string{one: "  " + long + "  ", two: "  \n ", "bogus": "bad"},
	}
	data, _ := json.Marshal(newer)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	got = loadCheckpoint(file)
	if len(got.Pinned) != 1 || got.Pinned[0] != two {
		t.Fatalf("pinned cleanup = %v", got.Pinned)
	}
	if name := got.Names[one]; len([]rune(name)) != maxTabName || strings.TrimSpace(name) == "" {
		t.Fatalf("name normalize = %q (%d runes)", name, len([]rune(name)))
	}
	if _, ok := got.Names[two]; ok {
		t.Fatalf("blank name kept: %q", got.Names[two])
	}
	if _, ok := got.Names["bogus"]; ok {
		t.Fatal("name for unknown tab kept")
	}
}

func TestPinPartitionCloseGuardAndKeyboardMove(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	dir := t.TempDir()
	s := &workspace{file: filepath.Join(dir, "window-1.json")}
	ta, tb, tc, td := opsTestTab("A", 1), opsTestTab("B", 2), opsTestTab("C", 3), opsTestTab("D", 4)
	a := &app{storage: s, tabs: []*tab{ta, tb, tc, td}, active: tb, current: 1, w: 80, h: 24, total: 80}

	a.togglePinTab(1)
	if len(a.tabs) != 4 || a.tabs[0] != tb || !tb.pinned || a.tabs[1] != ta || a.current != 0 || tb.number != 1 || ta.number != 2 {
		t.Fatalf("pin B = order %v current %d numbers %d,%d", tabNames(a.tabs), a.current, tb.number, ta.number)
	}
	if !strings.Contains(a.flash, "已固定") {
		t.Fatalf("pin flash = %q", a.flash)
	}
	a.togglePinTab(3) // index 3 is D
	if !td.pinned || a.tabs[0] != tb || a.tabs[1] != td || a.tabs[2] != ta || a.tabs[3] != tc {
		t.Fatalf("pin D order = %v", tabNames(a.tabs))
	}
	if saved := loadCheckpoint(s.file); len(saved.Pinned) != 2 || saved.Pinned[0] != tb.id || saved.Pinned[1] != td.id {
		t.Fatalf("saved pinned = %v", saved.Pinned)
	}

	// Active normal tab cannot cross into the pin zone.
	a.tabs = []*tab{tb, td, ta, tc}
	tb.pinned, td.pinned = true, true
	ta.pinned, tc.pinned = false, false
	a.active, a.current = ta, 2
	a.moveActiveTab(-1)
	if a.tabs[2] != ta {
		t.Fatalf("normal tab crossed pin boundary: %v", tabNames(a.tabs))
	}
	a.moveActiveTab(1)
	if a.tabs[2] != tc || a.tabs[3] != ta || a.current != 3 || tc.number != 3 || ta.number != 4 {
		t.Fatalf("normal move right: %v current=%d", tabNames(a.tabs), a.current)
	}
	a.moveActiveTab(1)
	if a.tabs[3] != ta {
		t.Fatalf("normal tab moved past end: %v", tabNames(a.tabs))
	}
	// Pinned tabs move only within the pin zone.
	a.active, a.current = tb, 0
	a.moveActiveTab(1)
	if a.tabs[0] != td || a.tabs[1] != tb || a.tabs[2] != tc || a.tabs[3] != ta || a.current != 1 {
		t.Fatalf("pinned move right: %v current=%d", tabNames(a.tabs), a.current)
	}
	a.moveActiveTab(1)
	if a.tabs[1] != tb {
		t.Fatalf("pinned tab crossed boundary: %v", tabNames(a.tabs))
	}

	// Unpin B places it at the start of the normal zone (after remaining pins).
	a.togglePinTab(1)
	if tb.pinned || len(a.tabs) != 4 || a.tabs[0] != td || a.tabs[1] != tb || a.tabs[2] != tc || a.tabs[3] != ta {
		t.Fatalf("unpin order = %v", tabNames(a.tabs))
	}
	if !strings.Contains(a.flash, "取消固定") {
		t.Fatalf("unpin flash = %q", a.flash)
	}

	// Pinned tabs refuse close, including dormant ones, with a gentle notice.
	tb.pinned = true
	tb.dormant = true
	idxB := 1
	a.tabs = []*tab{td, tb, tc, ta}
	a.active, a.current = tc, 2
	a.requestClose(idxB)
	if len(a.tabs) != 4 || !strings.Contains(a.notice, "已固定") {
		t.Fatalf("pinned close guard: tabs=%d notice=%q", len(a.tabs), a.notice)
	}
	a.togglePinTab(idxB)
	if tb.pinned || len(a.tabs) != 4 || a.tabs[0] != td || a.tabs[1] != tb {
		t.Fatalf("unpin after guard = %v", tabNames(a.tabs))
	}
	a.requestClose(idxB)
	if len(a.tabs) != 3 || len(a.closed) != 1 || a.closed[0].ID != tb.id || a.closed[0].Index != 1 {
		t.Fatalf("unpinned dormant close: tabs=%v closed=%+v", tabNames(a.tabs), a.closed)
	}
}

func tabNames(tabs []*tab) []string {
	out := make([]string, len(tabs))
	for i, t := range tabs {
		name := t.name
		if t.pinned {
			name = "*" + name
		}
		out[i] = name
	}
	return out
}

func TestRestorePinnedNamesAndLegacyOrder(t *testing.T) {
	dir := t.TempDir()
	s := &workspace{file: filepath.Join(dir, "window-1.json")}
	n1, p1, n2, p2 := newID(), newID(), newID(), newID()
	saved := checkpoint{
		Version: 1, Tabs: []string{n1, p1, n2, p2}, Active: p1,
		Pinned: []string{p2, p1}, Names: map[string]string{p1: "固定一", p2: "固定二"},
	}
	a := &app{
		storage: s, exe: os.Args[0], controlDir: dir, config: filepath.Join(dir, "omp-tabs.yml"),
		events: make(chan event, 32), w: 80, h: 24, total: 80,
	}
	if err := a.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if len(a.tabs) != 4 {
		t.Fatalf("restored tabs = %d", len(a.tabs))
	}
	order := []string{a.tabs[0].id, a.tabs[1].id, a.tabs[2].id, a.tabs[3].id}
	want := []string{p1, p2, n1, n2}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("restored order = %v, want %v", order, want)
	}
	if !a.tabs[0].pinned || !a.tabs[1].pinned || a.tabs[2].pinned || a.tabs[3].pinned {
		t.Fatal("pin partition not restored leftmost")
	}
	if a.tabs[0].customName != "固定一" || a.tabs[1].customName != "固定二" || a.tabs[2].customName != "" {
		t.Fatalf("custom names = %q %q", a.tabs[0].customName, a.tabs[1].customName)
	}
	if a.active != a.tabs[0] || a.tabs[0].number != 1 || a.tabs[3].number != 4 {
		t.Fatalf("restored active/number: %v %d %d", a.active == a.tabs[0], a.tabs[0].number, a.tabs[3].number)
	}
	persisted := loadCheckpoint(s.file)
	if len(persisted.Pinned) != 2 || persisted.Pinned[0] != p1 || persisted.Tabs[0] != p1 || persisted.Tabs[2] != n1 {
		t.Fatalf("persisted layout = %+v", persisted)
	}
}

func TestRenameInPlacePersistAndDoubleClick(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	dir := t.TempDir()
	s := &workspace{file: filepath.Join(dir, "window-1.json")}
	first, second := opsTestTab("Auto A", 1), opsTestTab("Auto B", 2)
	a := &app{storage: s, tabs: []*tab{first, second}, active: second, current: 1, w: 80, h: 24, total: 80}

	if !a.startRename(second) || a.rename == nil || a.rename.draft != "Auto B" {
		t.Fatalf("startRename failed: %+v", a.rename)
	}
	if !a.owns(chord{'t', altMod}) || !a.owns(chord{'p', 0}) {
		t.Fatal("rename modal did not own keyboard")
	}
	a.typeIn([]byte("x"))
	if a.rename == nil || a.rename.draft != "Auto Bx" {
		t.Fatalf("typed rename = %+v", a.rename)
	}
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte("新名字"))
	if a.rename.draft != "新名字" {
		t.Fatalf("draft = %q", a.rename.draft)
	}
	if bar := a.renameBar(60); ansi.StringWidth(bar) != 60 || !strings.Contains(ansi.Strip(bar), "新名字") {
		t.Fatalf("rename bar = %q width=%d", ansi.Strip(bar), ansi.StringWidth(bar))
	}
	for _, w := range []int{3, 10, 20, 40, 80} {
		if got := ansi.StringWidth(a.renameBar(w)); got != w {
			t.Fatalf("rename bar width %d = %d", w, got)
		}
	}
	a.typeIn([]byte("\r"))
	if a.rename != nil || second.customName != "新名字" {
		t.Fatalf("commit rename: %+v custom=%q", a.rename, second.customName)
	}
	if tabTitle(second) != "新名字" || displayName(a.tabLabel(second)) != "新名字" {
		t.Fatalf("display after rename: title=%q display=%q", tabTitle(second), displayName(a.tabLabel(second)))
	}
	if saved := loadCheckpoint(s.file); saved.Names[second.id] != "新名字" {
		t.Fatalf("rename not persisted: %+v", saved.Names)
	}
	a.retitle(second, "π > 自动标题")
	if second.name != "自动标题" || displayName(a.tabLabel(second)) != "新名字" {
		t.Fatalf("retitle overwrote custom name: name=%q display=%q", second.name, displayName(a.tabLabel(second)))
	}

	// Esc cancels and Backspace removes one UTF-8 rune.
	if !a.startRename(second) || a.rename.draft != "新名字" {
		t.Fatalf("second rename draft = %+v", a.rename)
	}
	a.typeIn([]byte("\x7f"))
	if a.rename.draft != "新名" {
		t.Fatalf("backspace draft = %q", a.rename.draft)
	}
	a.typeIn([]byte("\x1b"))
	if a.rename != nil || second.customName != "新名字" {
		t.Fatal("Esc did not cancel rename")
	}

	// Empty or whitespace-only commit restores the automatic title.
	if !a.startRename(second) {
		t.Fatal("third startRename failed")
	}
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte("   "))
	a.typeIn([]byte("\r"))
	if second.customName != "" || displayName(a.tabLabel(second)) != "自动标题" {
		t.Fatalf("empty rename did not restore auto title: custom=%q display=%q", second.customName, displayName(a.tabLabel(second)))
	}
	if saved := loadCheckpoint(s.file); saved.Names != nil && saved.Names[second.id] != "" {
		t.Fatalf("empty rename left persisted name: %+v", saved.Names)
	}

	// Named runes are capped, and control/newline input is rejected.
	a.startRename(first)
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte(strings.Repeat("长", maxTabName+15)))
	if got := len([]rune(a.rename.draft)); got != maxTabName {
		t.Fatalf("rename draft length = %d, want %d", got, maxTabName)
	}
	a.typeIn([]byte("\x1b"))

	// Double click uses a bounded window and opens rename on the clicked tab.
	now := time.Now()
	if a.noteBarClick(second, now) {
		t.Fatal("first click treated as double click")
	}
	if a.noteBarClick(second, now.Add(doubleClickWindow+time.Millisecond)) {
		t.Fatal("click outside window treated as double click")
	}
	if !a.noteBarClick(second, now.Add(doubleClickWindow+time.Millisecond+doubleClickWindow)) {
		t.Fatal("click inside second window not recognized")
	}

	b := &app{
		tabs: []*tab{first, second}, active: first, current: 0, w: 80, h: 24, total: 80,
		hits: []hit{{0, 20, 0}, {20, 40, 1}},
	}
	b.settings, _ = parseSettings([]byte("appearance:\n  tabWidth: compact\n"))
	b.pointer(pointer{0, 25, 1, false})
	b.pointer(pointer{0, 25, 1, true})
	if b.active != second {
		t.Fatal("first click did not select tab")
	}
	b.pointer(pointer{0, 25, 1, false})
	if b.rename == nil || b.rename.tab != second {
		t.Fatal("second click did not start in-place rename")
	}
	b.typeIn([]byte("\x1b"))
}

func TestTabMenuActionsAndMiddleClick(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	makeMenuApp := func() *app {
		p1 := opsTestTab("P1", 1)
		p1.pinned = true
		p1.dormant = true
		p2 := opsTestTab("P2", 2)
		p2.pinned = true
		p2.dormant = true
		active := opsTestTab("Active", 3)
		n1 := opsTestTab("N1", 4)
		n1.dormant = true
		n2 := opsTestTab("N2", 5)
		n2.dormant = true
		return &app{
			w: 90, h: 24, total: 90,
			tabs: []*tab{p1, p2, active, n1, n2}, active: active, current: 2,
			hits: []hit{{0, 10, 0}, {10, 20, 1}, {20, 40, 2}, {40, 60, 3}, {60, 80, 4}},
		}
	}

	a := makeMenuApp()
	a.pointer(pointer{code: 2, x: 25, y: 1})
	if a.menu == nil || a.menu.tab != a.active {
		t.Fatal("right click did not open tab menu")
	}
	if !a.owns(chord{'t', altMod}) || !a.owns(chord{'x', 0}) {
		t.Fatal("tab menu did not own keyboard")
	}
	rows := a.tabMenuOverlay()
	text := ansi.Strip(strings.Join(rows, "\n"))
	for _, want := range []string{"重命名", "固定", "关闭其他标签", "关闭右侧标签", "关闭当前标签"} {
		if !strings.Contains(text, want) {
			t.Fatalf("menu missing %q:\n%s", want, text)
		}
	}
	for _, row := range rows {
		if row != "" && ansi.StringWidth(row) > a.w {
			t.Fatalf("menu row width %d > %d: %q", ansi.StringWidth(row), a.w, ansi.Strip(row))
		}
	}
	// Keys are fully consumed and navigation wraps.
	a.typeIn([]byte("x"))
	a.typeIn([]byte("\x1b[B"))
	if a.menu == nil || a.menu.index != 1 {
		t.Fatalf("menu down = %+v", a.menu)
	}
	a.typeIn([]byte("\x1b[A"))
	a.typeIn([]byte("\x1b[A"))
	if a.menu.index != 4 {
		t.Fatalf("menu wrap up = %d", a.menu.index)
	}
	a.typeIn([]byte("\x1b"))
	if a.menu != nil {
		t.Fatal("Esc did not close menu")
	}

	// Right-clicking another tab still works after the hit map was cleared
	// (for example by a resize or close since the menu opened).
	g := makeMenuApp()
	g.pointer(pointer{code: 2, x: 25, y: 1})
	if g.menu == nil || g.menu.tab != g.active {
		t.Fatal("initial right click did not open tab menu")
	}
	g.hits = nil
	g.pointer(pointer{code: 2, x: 3, y: 1})
	if g.menu == nil || g.menu.tab != g.tabs[0] {
		t.Fatalf("second right click with cleared hits: menu=%+v tabs=%v", g.menu, tabNames(g.tabs))
	}
	g.typeIn([]byte("\x1b"))

	// Pin via menu flips the tab and keeps the pin zone leftmost.
	a.pointer(pointer{code: 2, x: 25, y: 1})
	a.typeIn([]byte("\x1b[B"))
	a.typeIn([]byte("\r"))
	if a.menu != nil || !a.tabs[2].pinned || a.tabs[2] != a.active {
		t.Fatalf("menu pin: menu=%v active=%v order=%v", a.menu != nil, a.active == a.tabs[2], tabNames(a.tabs))
	}
	if a.tabs[0].name != "P1" || a.tabs[1].name != "P2" || a.tabs[2].name != "Active" {
		t.Fatalf("pin order via menu = %v", tabNames(a.tabs))
	}
	if got := tabMenuItems(a.active)[1]; got != "取消固定" {
		t.Fatalf("pinned menu label = %q", got)
	}
	// Pinning a later normal tab moves it to the right edge of the pin zone.
	g = makeMenuApp()
	g.pointer(pointer{code: 2, x: 70, y: 1})
	g.typeIn([]byte("\x1b[B"))
	g.typeIn([]byte("\r"))
	if g.menu != nil || !g.tabs[2].pinned || g.tabs[2].name != "N2" || g.tabs[3].name != "Active" || g.tabs[4].name != "N1" || g.current != 3 {
		t.Fatalf("pin N2 via menu = %v current=%d", tabNames(g.tabs), g.current)
	}

	// Rename via menu opens the in-place editor.
	r := makeMenuApp()
	r.pointer(pointer{code: 2, x: 25, y: 1})
	r.typeIn([]byte("\r"))
	if r.menu != nil || r.rename == nil || r.rename.tab != r.active {
		t.Fatal("menu rename did not open editor")
	}
	r.typeIn([]byte("\x1b"))

	// Close others keeps pinned tabs and the menu target.
	b := makeMenuApp()
	b.pointer(pointer{code: 2, x: 25, y: 1})
	b.typeIn([]byte("\x1b[B"))
	b.typeIn([]byte("\x1b[B"))
	b.typeIn([]byte("\r"))
	if b.menu != nil || len(b.tabs) != 3 || b.tabs[0].name != "P1" || b.tabs[1].name != "P2" || b.tabs[2].name != "Active" || b.active != b.tabs[2] {
		t.Fatalf("close others = %v active=%v", tabNames(b.tabs), b.active == b.tabs[2])
	}

	// Close right keeps pinned tabs and everything to the left.
	c := &app{w: 90, h: 24, total: 90}
	target := opsTestTab("Target", 1)
	pin := opsTestTab("Pin", 3)
	pin.pinned = true
	pin.dormant = true
	right1 := opsTestTab("Right1", 2)
	right1.dormant = true
	right2 := opsTestTab("Right2", 4)
	right2.dormant = true
	c.tabs = []*tab{target, right1, pin, right2}
	c.active, c.current = target, 0
	c.hits = []hit{{0, 20, 0}, {20, 40, 1}, {40, 60, 2}, {60, 80, 3}}
	c.pointer(pointer{code: 2, x: 10, y: 1})
	c.typeIn([]byte("\x1b[B"))
	c.typeIn([]byte("\x1b[B"))
	c.typeIn([]byte("\x1b[B"))
	c.typeIn([]byte("\r"))
	if len(c.tabs) != 2 || c.tabs[0] != target || c.tabs[1] != pin || c.active != target {
		t.Fatalf("close right = %v active=%v", tabNames(c.tabs), c.active == target)
	}

	// Close current on a pinned tab explains why it stayed open.
	d := makeMenuApp()
	pinTab := d.tabs[0]
	d.pointer(pointer{code: 2, x: 5, y: 1})
	for range 4 {
		d.typeIn([]byte("\x1b[B"))
	}
	d.typeIn([]byte("\r"))
	if d.menu != nil || len(d.tabs) != 5 || d.tabs[0] != pinTab || !strings.Contains(d.notice, "已固定") {
		t.Fatalf("pinned close current: tabs=%d notice=%q", len(d.tabs), d.notice)
	}

	// Mouse picks menu items, including when the sidebar offsets the pane.
	e := makeMenuApp()
	e.total, e.w = 120, 90
	e.side.open = true
	e.side.width = 30
	e.hits = []hit{{35, 45, 2}}
	e.pointer(pointer{code: 2, x: 40, y: 1})
	if e.menu == nil || e.menu.tab != e.tabs[2] {
		t.Fatal("offset right click did not open menu")
	}
	left, width, items := e.tabMenuLayout()
	if len(items) < 2 || width <= 0 {
		t.Fatalf("menu layout = %d %d", left, width)
	}
	clickX := e.side.width + left + 2 + 1 // pane offset + content column + 1-based
	clickY := 3 + 1                       // content row 1 (second item) + top bar offset
	e.pointer(pointer{code: 0, x: clickX, y: clickY})
	if e.menu != nil || !e.tabs[2].pinned || e.tabs[2] != e.active {
		t.Fatalf("menu mouse click failed: menu=%v pinned=%v", e.menu != nil, e.tabs[2].pinned)
	}

	// Middle click closes a normal dormant tab and refuses a pinned one.
	f := &app{w: 80, h: 24, total: 80, hits: []hit{{0, 20, 0}, {20, 40, 1}}}
	pinned := opsTestTab("Pinned", 1)
	pinned.pinned = true
	pinned.dormant = true
	normal := opsTestTab("Normal", 2)
	normal.dormant = true
	f.tabs = []*tab{pinned, normal}
	f.active, f.current = pinned, 0
	f.pointer(pointer{code: 1, x: 5, y: 1})
	if len(f.tabs) != 2 || !strings.Contains(f.notice, "已固定") {
		t.Fatalf("middle click pinned: tabs=%d notice=%q", len(f.tabs), f.notice)
	}
	f.pointer(pointer{code: 1, x: 25, y: 1})
	if len(f.tabs) != 1 || f.tabs[0] != pinned || f.active != pinned {
		t.Fatalf("middle click normal: tabs=%d active=%v", len(f.tabs), f.active == pinned)
	}
}

func TestDefaultTabOperationShortcuts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action int
	}{
		{"reopenTab", reopenTabAction},
		{"switcher", switcherAction},
		{"pinTab", pinTabAction},
		{"renameTab", renameTabAction},
		{"moveTabLeft", moveTabLeftAction},
		{"moveTabRight", moveTabRightAction},
	} {
		found := false
		for _, k := range keyActions {
			if k.name == tc.name && k.action == tc.action {
				found = true
			}
		}
		if !found {
			t.Fatalf("keyActions missing %s", tc.name)
		}
		if len(defaultKeys.names(tc.action)) == 0 {
			t.Fatalf("default key missing for %s", tc.name)
		}
	}
	for chordWant, actionWant := range map[string]int{
		"Alt+Shift+R":     reopenTabAction,
		"Alt+P":           switcherAction,
		"Alt+Shift+P":     pinTabAction,
		"Alt+Shift+N":     renameTabAction,
		"Alt+Shift+Left":  moveTabLeftAction,
		"Alt+Shift+Right": moveTabRightAction,
	} {
		c, err := parseChord(chordWant)
		if err != nil {
			t.Fatalf("parseChord(%q): %v", chordWant, err)
		}
		if got, ok := defaultKeys.actions[c]; !ok || got != actionWant {
			t.Fatalf("default %s => %d %v, want %d", chordWant, got, ok, actionWant)
		}
	}
	// Custom bindings participate in conflict checks and the settings page.
	_, issues := parseSettings([]byte("keys:\n  switcher: Alt+G\n  pinTab: Alt+G\n"))
	if len(issues) == 0 {
		t.Fatal("conflicting tab operation shortcuts accepted")
	}
	custom, issues := parseSettings([]byte("keys:\n  reopenTab: Alt+G\n  switcher: Alt+H\n"))
	if len(issues) > 0 || custom.keys.labels[reopenTabAction] != "Alt+G" || custom.keys.labels[switcherAction] != "Alt+H" {
		t.Fatalf("custom tab shortcuts: %v %v %v", issues, custom.keys.labels[reopenTabAction], custom.keys.labels[switcherAction])
	}
}
