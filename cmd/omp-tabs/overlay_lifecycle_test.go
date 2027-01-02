package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
)

func TestSelectTabClosesOverlaysAndClearsPrewarm(t *testing.T) {
	a, front, _ := newTestApp(t)
	front.label = label{number: 1, name: "One"}
	other := &tab{id: newID(), label: label{number: 2, name: "Two"}}
	a.tabs = append(a.tabs, other)

	// Switcher: selecting another tab drops it instead of leaving it owning keys.
	a.openSwitcher()
	a.selectTab(1)
	if a.active != other || a.switcher != nil {
		t.Fatalf("selectTab kept switcher: active=%v switcher=%v", a.active == other, a.switcher != nil)
	}
	a.selectTab(0)

	// Context menu.
	a.openTabMenu(0, 2)
	if a.menu == nil {
		t.Fatal("context menu did not open")
	}
	a.selectTab(1)
	if a.menu != nil {
		t.Fatal("selectTab kept the tab menu open")
	}

	// Rename.
	a.selectTab(0)
	if !a.startRename(front) {
		t.Fatal("rename did not start")
	}
	a.selectTab(1)
	if a.rename != nil {
		t.Fatal("selectTab kept rename open")
	}

	// Model picker.
	a.modelPick = &modelPickerState{tab: front, tabNumber: 1}
	a.selectTab(0)
	if a.modelPick != nil || a.active != front {
		t.Fatalf("selectTab kept model picker: pick=%v active=%v", a.modelPick != nil, a.active == front)
	}

	// Selecting a background-prewarmed tab makes it active and frees the queue.
	warming := &tab{id: newID(), warming: true, label: label{number: 3, name: "Warming"}}
	a.tabs = append(a.tabs, warming)
	a.prewarmTabs = []*tab{warming}
	a.barDirty = false
	before := time.Now()
	a.selectTab(2)
	if a.active != warming || warming.warming || len(a.prewarmTabs) != 0 {
		t.Fatalf("selected prewarm tab stayed warming: active=%v warming=%v queue=%d", a.active == warming, warming.warming, len(a.prewarmTabs))
	}
	if !a.barDirty {
		t.Fatal("selecting a warming tab did not refresh the bar")
	}
	if a.prewarmAt.Before(before.Add(prewarmGap / 2)) {
		t.Fatalf("prewarm queue did not wait a gap: %v", a.prewarmAt.Sub(before))
	}
}

func TestActiveExitOrRemoveClosesSwitcherButBackgroundExitKeepsIt(t *testing.T) {
	a, front, dir := newTestApp(t)
	vt := cvt.NewEmulator(80, 10)
	t.Cleanup(func() { _ = vt.Close() })
	bg := &tab{id: newID(), vt: vt, modes: map[int]bool{}, channel: filepath.Join(dir, "2.close"), painted: true, label: label{number: 2, name: "BG"}}
	a.tabs = append(a.tabs, bg)

	// A background crash leaves the switcher open so its list can update live.
	a.openSwitcher()
	a.exited(bg, errors.New("boom"))
	if a.switcher == nil {
		t.Fatal("background exit closed the live switcher")
	}

	// An active exit closes overlays even when no replacement tab can start.
	a.exited(front, errors.New("boom"))
	if a.switcher != nil {
		t.Fatal("active exit left the switcher open")
	}

	// Removing the active tab also closes overlays.
	b, bfront, _ := newTestApp(t)
	bonus := &tab{id: newID(), label: label{number: 2, name: "Bonus"}}
	b.tabs = append(b.tabs, bonus)
	b.openSwitcher()
	b.remove(bfront, nil)
	if b.switcher != nil {
		t.Fatal("active remove left the switcher open")
	}
	if b.active != bonus {
		t.Fatalf("active remove selected %v, want bonus", b.active)
	}
}

func TestExtendedEscClosesEveryOverlay(t *testing.T) {
	a, front, _ := newTestApp(t)
	esc := []byte("\x1b[27u") // Kitty keyboard protocol press for Esc.

	a.openSwitcher()
	if a.switcher == nil {
		t.Fatal("switcher did not open")
	}
	a.typeIn(esc)
	if a.switcher != nil {
		t.Fatal("extended Esc did not close switcher")
	}

	a.openTabMenu(0, 2)
	if a.menu == nil {
		t.Fatal("menu did not open")
	}
	a.typeIn(esc)
	if a.menu != nil {
		t.Fatal("extended Esc did not close menu")
	}

	a.openFind()
	if a.find == nil {
		t.Fatal("find did not open")
	}
	a.typeIn(esc)
	if a.find != nil {
		t.Fatal("extended Esc did not close find")
	}

	if !a.startRename(front) {
		t.Fatal("rename did not start")
	}
	a.typeIn(esc)
	if a.rename != nil {
		t.Fatal("extended Esc did not cancel rename")
	}

	a.modelPick = &modelPickerState{tab: front, tabNumber: 1}
	a.typeIn(esc)
	if a.modelPick != nil {
		t.Fatal("extended Esc did not close model picker")
	}

	a.page = &settingsPage{group: settingsShortcutGroup, capture: true}
	a.typeIn(esc)
	if a.page == nil || a.page.capture {
		t.Fatal("extended Esc did not cancel shortcut capture")
	}
	a.typeIn(esc)
	if a.page != nil {
		t.Fatal("extended Esc did not close settings")
	}
}

func TestSettingsCaptureTabSwitchesGroupsInsteadOfBinding(t *testing.T) {
	a, _, _ := newTestApp(t)
	a.page = &settingsPage{group: settingsShortcutGroup}
	rows := a.preferences()
	index := -1
	for i, r := range rows {
		if r.kind == "keys" && r.name == "newTab" {
			index = i
			break
		}
	}
	if index < 0 {
		t.Fatal("missing newTab shortcut row")
	}
	a.page.index = index
	a.page.capture = true
	a.typeIn([]byte("\t"))
	if a.page == nil || a.page.capture {
		t.Fatalf("Tab did not leave capture: %+v", a.page)
	}
	if want := (settingsShortcutGroup + 1) % len(settingsGroups); a.page.group != want {
		t.Fatalf("Tab moved to group %d, want %d", a.page.group, want)
	}
	if a.keys.labels[addTab] != "Alt+T" {
		t.Fatalf("Tab changed the shortcut: label=%q", a.keys.labels[addTab])
	}
	if _, _, bound := a.keys.lookup([]byte("\t")); bound {
		t.Fatal("Tab was captured as a shortcut")
	}
}

func TestThemePickerDoesNotApplyBlindInSmallWindow(t *testing.T) {
	a, _, _ := newTestApp(t)
	a.w, a.h = 20, 4
	a.themes = []themeEntry{{ID: "one", Light: false}, {ID: "two", Light: false}}
	a.ompCfg.ThemeDark = "one"
	a.page = &settingsPage{group: settingsPersonalizeGroup, sub: settingsPersonalizeThemeSub, themePicker: &themePickerState{target: "dark", index: 1}}
	a.typeIn([]byte("\r"))
	if a.page.themePicker == nil {
		t.Fatal("small window applied a hidden theme selection on Enter")
	}
	if a.ompCfg.ThemeDark != "one" {
		t.Fatalf("theme changed while picker was hidden: %q", a.ompCfg.ThemeDark)
	}
	a.typeIn([]byte("\x1b[27u"))
	if a.page == nil || a.page.themePicker != nil {
		t.Fatal("extended Esc did not leave the hidden picker")
	}
}

func TestWarmingTabShowsRestoredState(t *testing.T) {
	a := &app{}
	tb := &tab{warming: true, label: label{number: 2, name: "Restored"}}
	l := a.tabLabel(tb)
	if !l.warming {
		t.Fatal("tabLabel lost warming state")
	}
	if mark, _, rank := statusOf(l); mark != "◌" || rank != 7 {
		t.Fatalf("warming status = %q rank %d, want ◌ rank 7", mark, rank)
	}
	if mark, _, _ := statusOf(label{dormant: true}); mark != "○" {
		t.Fatalf("dormant status = %q, want ○", mark)
	}
	if words := switchLabelWords(l); !strings.Contains(words, "warming") || !strings.Contains(words, "预热") {
		t.Fatalf("switcher keywords missing warming: %q", words)
	}
	tb.warming = false
	l = a.tabLabel(tb)
	if l.warming {
		t.Fatal("tabLabel kept warming after settle")
	}
	if mark, _, _ := statusOf(l); mark != "·" {
		t.Fatalf("settled idle status = %q, want ·", mark)
	}
}
