package main

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// cardFocusScreen builds a tall conversation with a command detail, an IRC
// notice, a subsession notice and a command group spread over history and the
// live screen (card rows 3, 10, 17 and 24 in a 8-row pane).
func cardFocusScreen() string {
	lines := []string{
		"top filler",           // 0
		"filler 01",            // 1
		"filler 02",            // 2
		"● echo alpha  #1.1 ▸", // 3
		"filler 03",            // 4
		"filler 04",            // 5
		"filler 05",            // 6
		"filler 06",            // 7
		"filler 07",            // 8
		"filler 08",            // 9
		"● IRC  Reviewer → main · ping  #N1 ▸", // 10
		"filler 09",               // 11
		"filler 10",               // 12
		"filler 11",               // 13
		"filler 12",               // 14
		"filler 13",               // 15
		"filler 14",               // 16
		"● 子会话  启动 Worker  #N2 ▸", // 17
		"filler 15",               // 18
		"filler 16",               // 19
		"filler 17",               // 20
		"filler 18",               // 21
		"filler 19",               // 22
		"filler 20",               // 23
		"● ran 2 commands  #2 ▸",  // 24
		"filler 21",               // 25
		"filler 22",               // 26
		"filler 23",               // 27
		"filler 24",               // 28
		"bottom filler",           // 29
	}
	return strings.Join(lines, "\r\n")
}

func sendKeys(t *testing.T, a *app, seq ...string) {
	t.Helper()
	k := parser{keys: a.settings.keys}
	for _, s := range seq {
		k.feed(a, []byte(s))
	}
}

func foldFile(t *testing.T, tab *tab) string {
	t.Helper()
	data, err := os.ReadFile(tab.channel + ".fold")
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func frameWith(a *app, text string) int {
	for y, frame := range a.frames {
		if strings.Contains(ansi.Strip(frame), text) {
			return y
		}
	}
	return -1
}

func TestCardFocusPrevNextTraversesCardsAndScrolls(t *testing.T) {
	a := livePane(t, 60, 8, cardFocusScreen())
	findSetup(t, a)
	tab := a.active
	a.repaint(t)
	if tab.vt.ScrollbackLen() != 22 || tab.cardFocus != "" {
		t.Fatalf("setup scrollback=%d focus=%q", tab.vt.ScrollbackLen(), tab.cardFocus)
	}

	// With no selection, nextCard starts at the viewport top, prevCard from
	// its bottom. The only card in view is the command group.
	sendKeys(t, a, "\x1b[1;3B")
	if tab.cardFocus != "2" || tab.scroll != 0 {
		t.Fatalf("nextCard from the live edge: focus=%q scroll=%d", tab.cardFocus, tab.scroll)
	}
	// At the end of the list, nextCard stays put.
	sendKeys(t, a, "\x1b[1;3B")
	if tab.cardFocus != "2" || tab.scroll != 0 {
		t.Fatalf("nextCard at the end moved: focus=%q scroll=%d", tab.cardFocus, tab.scroll)
	}

	// Walking up visits the subsession, IRC and command cards in order and
	// scrolls each one into view at a third of the pane.
	for _, step := range []struct {
		ref, text string
		scroll    int
	}{
		{"N2", "启动 Worker", 7},
		{"N1", "IRC", 14},
		{"1.1", "echo alpha", 21},
	} {
		sendKeys(t, a, "\x1b[1;3A")
		if tab.cardFocus != step.ref || tab.scroll != step.scroll {
			t.Fatalf("prevCard: focus=%q scroll=%d, want %q scroll=%d", tab.cardFocus, tab.scroll, step.ref, step.scroll)
		}
		a.repaint(t)
		y := frameWith(a, step.text)
		if y < 0 || !strings.Contains(a.frames[y], cardFocusBG) {
			t.Fatalf("selected card %q not highlighted at row %d: %q", step.ref, y, a.frames)
		}
		// Only the selected card carries the band.
		bands := 0
		for _, frame := range a.frames {
			if strings.Contains(frame, cardFocusBG) {
				bands++
			}
		}
		if bands != 1 {
			t.Fatalf("card %q highlighted on %d rows", step.ref, bands)
		}
	}
	// Before the first card, prevCard stays on it.
	sendKeys(t, a, "\x1b[1;3A")
	if tab.cardFocus != "1.1" || tab.scroll != 21 {
		t.Fatalf("prevCard at the start moved: focus=%q scroll=%d", tab.cardFocus, tab.scroll)
	}

	// Going down again scrolls the IRC card back into view.
	sendKeys(t, a, "\x1b[1;3B")
	if tab.cardFocus != "N1" || tab.scroll != 14 {
		t.Fatalf("nextCard back down: focus=%q scroll=%d", tab.cardFocus, tab.scroll)
	}
	a.repaint(t)
	y := frameWith(a, "Reviewer → main")
	if y < 0 || !strings.Contains(a.frames[y], cardFocusBG) || !strings.Contains(ansi.Strip(a.frames[y]), "#N1") {
		t.Fatalf("IRC card not highlighted after scrolling back: %d %q", y, a.frames[y])
	}

	// With a selection, prevCard walks to the previous card, not the top row.
	sendKeys(t, a, "\x1b[1;3A")
	if tab.cardFocus != "1.1" {
		t.Fatalf("prevCard from N1: focus=%q", tab.cardFocus)
	}
}

func TestCardFocusCtrlOTogglesOnlySelectedCard(t *testing.T) {
	a := livePane(t, 50, 5, "intro line\r\n● IRC  Reviewer → main · ping  #N1 ▸\r\ntail line")
	findSetup(t, a)
	tab := a.active
	tab.painted = true
	a.repaint(t)

	// Select the IRC card with keyboard navigation.
	sendKeys(t, a, "\x1b[1;3B")
	if tab.cardFocus != "N1" {
		t.Fatalf("no card selected: %q", tab.cardFocus)
	}
	a.repaint(t)
	y := frameWith(a, "#N1")
	if y < 0 || !strings.Contains(a.frames[y], cardFocusBG) {
		t.Fatalf("selected IRC card not highlighted: %d %q", y, a.frames[y])
	}

	// Ctrl+O toggles just this card: the ref goes to the extension and 0x0f
	// never reaches OMP.
	sendKeys(t, a, "\x0f")
	if got := foldFile(t, tab); got != "N1" {
		t.Fatalf("fold request %q, want N1", got)
	}
	if len(tab.out) != 0 {
		t.Fatalf("Ctrl+O leaked to the child: %d writes", len(tab.out))
	}
	if !tab.ctrlOReplay.IsZero() {
		t.Fatal("local Ctrl+O must not arm OMP's transcript replay")
	}
	if tab.foldView == nil || tab.foldView.ref != "N1" {
		t.Fatalf("fold anchor not kept: %+v", tab.foldView)
	}
	// Toggling again sends the same ref, one request per line.
	sendKeys(t, a, "\x0f")
	if got := foldFile(t, tab); got != "N1\nN1" {
		t.Fatalf("second fold request %q", got)
	}

	// Without a selected card, Ctrl+O is OMP's global expand again.
	sendKeys(t, a, "\x1b[27u")
	if tab.cardFocus != "" {
		t.Fatalf("Esc did not clear focus: %q", tab.cardFocus)
	}
	sendKeys(t, a, "\x0f")
	select {
	case got := <-tab.out:
		if string(got) != "\x0f" {
			t.Fatalf("child got %q, want Ctrl+O", got)
		}
	default:
		t.Fatal("Ctrl+O wasn't passed to OMP without a card focus")
	}
	if tab.ctrlOReplay.IsZero() || tab.foldView != nil {
		t.Fatalf("global Ctrl+O protection missing: replay=%v anchor=%+v", tab.ctrlOReplay, tab.foldView)
	}
	if got := foldFile(t, tab); got != "N1\nN1" {
		t.Fatalf("global Ctrl+O wrote a fold request: %q", got)
	}

	// Settings and other modals take the local Ctrl+O away.
	tab.cardFocus = "N1"
	a.page = &settingsPage{}
	if a.cardFocusable(tab) {
		t.Fatal("settings page must block card focus keys")
	}
	a.page = nil
	if !a.cardFocusable(tab) {
		t.Fatal("card focus unavailable on the normal screen")
	}
	tab.cardFocus = ""
}

func TestCardFocusEscAndTypingClearFocus(t *testing.T) {
	a := livePane(t, 60, 8, cardFocusScreen())
	findSetup(t, a)
	tab := a.active
	tab.painted = true
	a.repaint(t)

	// Typing clears the selection and reaches OMP unchanged.
	sendKeys(t, a, "\x1b[1;3A") // prevCard from the viewport bottom picks the visible group
	if tab.cardFocus != "2" {
		t.Fatalf("setup focus %q", tab.cardFocus)
	}
	sendKeys(t, a, "a")
	if tab.cardFocus != "" {
		t.Fatalf("typing kept focus %q", tab.cardFocus)
	}
	select {
	case got := <-tab.out:
		if string(got) != "a" {
			t.Fatalf("typed key reached child as %q", got)
		}
	default:
		t.Fatal("typed key did not reach the child")
	}

	// Esc clears a selection on the live edge and is consumed, not sent.
	a.setCardFocus(tab, "N1")
	sendKeys(t, a, "\x1b[27u")
	if tab.cardFocus != "" {
		t.Fatalf("Esc kept focus %q", tab.cardFocus)
	}
	if len(tab.out) != 0 {
		t.Fatalf("Esc clearing focus leaked to the child: %d writes", len(tab.out))
	}

	// While scrolled, the first Esc still only drops the selection; the next
	// one returns to the bottom as before.
	a.setCardFocus(tab, "N1")
	a.scrollBy(3)
	if tab.scroll != 3 || tab.cardFocus != "N1" {
		t.Fatalf("scroll setup: scroll=%d focus=%q", tab.scroll, tab.cardFocus)
	}
	sendKeys(t, a, "\x1b[27u")
	if tab.cardFocus != "" || tab.scroll != 3 {
		t.Fatalf("Esc while scrolled: focus=%q scroll=%d", tab.cardFocus, tab.scroll)
	}
	if len(tab.out) != 0 {
		t.Fatalf("Esc leaked while scrolled: %d writes", len(tab.out))
	}
	sendKeys(t, a, "\x1b[27u")
	if tab.scroll != 0 {
		t.Fatalf("second Esc didn't return to the bottom: scroll=%d", tab.scroll)
	}

	// Paging through history is navigation, not typing: the selection stays
	// so Ctrl+O can still toggle it after scrolling.
	a.setCardFocus(tab, "N1")
	sendKeys(t, a, "\x1b[5~")
	if tab.scroll == 0 || tab.cardFocus != "N1" {
		t.Fatalf("PgUp dropped focus: scroll=%d focus=%q", tab.scroll, tab.cardFocus)
	}
}

func TestCardClickSyncsFocus(t *testing.T) {
	screen := strings.Join([]string{
		"intro line",
		"● IRC  Reviewer → main · ping  #N1 ▸",
		"plain conversation row",
		"● echo done  #1.1 ▾",
		"  │ output line",
		"  ╰ Copy   #1.1",
		"plain tail",
	}, "\r\n")
	a := livePane(t, 50, 7, screen)
	findSetup(t, a)
	tab := a.active
	tab.painted = true
	a.repaint(t)

	click := func(frame int) {
		t.Helper()
		y := frame + a.barRows() + 1
		a.pointer(pointer{code: 0, x: 4, y: y})
		a.pointer(pointer{code: 0, x: 4, y: y, release: true})
	}

	// Clicking a card heading selects it and toggles it on release.
	heading := frameWith(a, "#N1")
	if heading < 0 {
		t.Fatal("IRC heading not on screen")
	}
	click(heading)
	if tab.cardFocus != "N1" {
		t.Fatalf("clicking a heading selected %q", tab.cardFocus)
	}
	if got := foldFile(t, tab); got != "N1" {
		t.Fatalf("click request %q", got)
	}

	// Clicking a plain conversation row clears the selection.
	plain := frameWith(a, "plain conversation row")
	click(plain)
	if tab.cardFocus != "" {
		t.Fatalf("clicking a plain row kept %q", tab.cardFocus)
	}
	if got := foldFile(t, tab); got != "N1" {
		t.Fatalf("plain row wrote a fold request: %q", got)
	}

	// A rail row and the detail's footer/buttons select the detail card.
	rail := frameWith(a, "output line")
	click(rail)
	if tab.cardFocus != "1.1" {
		t.Fatalf("clicking a rail selected %q", tab.cardFocus)
	}
	a.setCardFocus(tab, "")
	footer := frameWith(a, "Copy")
	y := footer + a.barRows() + 1
	a.pointer(pointer{code: 0, x: 5, y: y})
	if tab.cardFocus != "1.1" {
		t.Fatalf("clicking the footer button selected %q", tab.cardFocus)
	}
	a.pointer(pointer{code: 0, x: 5, y: y, release: true})
	if got := foldFile(t, tab); got != "N1\n1.1:copy" {
		t.Fatalf("footer button request %q", got)
	}
	if tab.cardFocus != "1.1" {
		t.Fatalf("release changed focus to %q", tab.cardFocus)
	}
}

func findCardFocusScreen() string {
	lines := []string{
		"filler 00", "filler 01", "filler 02", "filler 03",
		"filler 04", "filler 05", "filler 06", "filler 07",
		"filler 08", "filler 09", "filler 10", "filler 11",
		"filler 12", "filler 13", "filler 14", "filler 15",
		"● echo early  #1.1 ▸", // 16
		"filler 17",            // 17
		"● IRC  Reviewer → main · ping  #N1 ▸", // 18
		"filler 19",         // 19
		"filler 20",         // 20
		"plain irc mention", // 21
		"filler 22",         // 22
		"tail line",         // 23
	}
	return strings.Join(lines, "\r\n")
}

// findCardFocusOpened is the transcript after the extension opens card #N1:
// the heading keeps its row while two rail rows appear under it.
func findCardFocusOpened() string {
	lines := []string{
		"filler 00", "filler 01", "filler 02", "filler 03",
		"filler 04", "filler 05", "filler 06", "filler 07",
		"filler 08", "filler 09", "filler 10", "filler 11",
		"filler 12", "filler 13", "filler 14", "filler 15",
		"● echo early  #1.1 ▸", // 16
		"filler 17",            // 17
		"● IRC  Reviewer → main · ping  #N1 ▾", // 18
		"  │ payload inside the card",          // 19
		"  ╰ Copy   #N1",                       // 20
		"filler 19",                            // 21
		"filler 20",                            // 22
		"plain irc mention",                    // 23
		"filler 22",                            // 24
		"tail line",                            // 25
	}
	return strings.Join(lines, "\r\n")
}

func TestFindLinksCardFocusAndSearchCtrlO(t *testing.T) {
	a := livePane(t, 60, 8, findCardFocusScreen())
	findSetup(t, a)
	tab := a.active
	tab.painted = true
	a.repaint(t)

	sendKeys(t, a, "\x1b[102;6u") // Ctrl+Shift+F
	if a.find == nil {
		t.Fatal("find bar didn't open")
	}
	sendKeys(t, a, "irc")
	f := a.find
	if len(f.matches) != 2 || f.current != 0 {
		t.Fatalf("matches %+v current %d", f.matches, f.current)
	}
	// The focused match sits on the IRC card heading, so the card locks in.
	if tab.cardFocus != "N1" {
		t.Fatalf("search didn't lock the IRC card: %q", tab.cardFocus)
	}
	a.repaint(t)
	bar := ansi.Strip(a.frames[0])
	hint := local("  Ctrl+O 展开", "  Ctrl+O toggle")
	if !strings.Contains(bar, hint) {
		t.Fatalf("search bar misses the Ctrl+O hint: %q", bar)
	}
	y := frameWith(a, "#N1")
	if y <= 0 || !strings.Contains(a.frames[y], cardFocusBG) {
		t.Fatalf("searched card not highlighted: row %d %q", y, a.frames)
	}

	// Ctrl+O inside search toggles the card under the match and keeps the bar.
	sendKeys(t, a, "\x0f")
	if got := foldFile(t, tab); got != "N1" {
		t.Fatalf("search Ctrl+O request %q", got)
	}
	if len(tab.out) != 0 {
		t.Fatalf("search Ctrl+O leaked to the child: %d writes", len(tab.out))
	}
	if a.find == nil || a.find.current != 0 || tab.cardFocus != "N1" {
		t.Fatalf("search state disturbed: find=%v current=%d focus=%q", a.find != nil, func() int {
			if a.find != nil {
				return a.find.current
			}
			return -9
		}(), tab.cardFocus)
	}
	if tab.foldView == nil || tab.foldView.ref != "N1" || tab.foldView.index != 18 || tab.foldView.row != 0 {
		t.Fatalf("anchor lost under the search bar: %+v", tab.foldView)
	}

	// The extension repaints with the detail rows open. The rescanned index
	// keeps the same occurrence and highlights the heading and rail rows.
	tab.vt.Write([]byte("\x1b[H\x1b[2J\x1b[3J" + findCardFocusOpened()))
	a.find.stale = true
	a.dirty = true
	a.repaint(t)
	if len(f.matches) != 2 || f.current != 0 || f.matches[0].row != 18 {
		t.Fatalf("after opening: matches %+v current %d", f.matches, f.current)
	}
	if tab.cardFocus != "N1" {
		t.Fatalf("opened card lost focus: %q", tab.cardFocus)
	}
	head := frameWith(a, "#N1")
	rail := frameWith(a, "payload inside the card")
	foot := frameWith(a, "Copy   #N1")
	if head < 0 || rail < 0 || foot < 0 {
		t.Fatalf("opened card rows missing: head=%d rail=%d foot=%d", head, rail, foot)
	}
	for _, row := range []int{head, rail, foot} {
		if !strings.Contains(a.frames[row], cardFocusBG) {
			t.Fatalf("row %d of the opened card not highlighted: %q", row, a.frames[row])
		}
	}

	// Enter steps to the plain match, which belongs to no card: focus clears.
	sendKeys(t, a, "\r")
	if f.current != 1 || tab.cardFocus != "" {
		t.Fatalf("plain match: current=%d focus=%q", f.current, tab.cardFocus)
	}
	// Alt+Up (prevCard) / Alt+Down (nextCard) step matches while searching.
	sendKeys(t, a, "\x1b[1;3A")
	if f.current != 0 || tab.cardFocus != "N1" || a.find == nil {
		t.Fatalf("Alt+Up in search: current=%d focus=%q", f.current, tab.cardFocus)
	}
	sendKeys(t, a, "\x1b[1;3B")
	if f.current != 1 || tab.cardFocus != "" {
		t.Fatalf("Alt+Down in search: current=%d focus=%q", f.current, tab.cardFocus)
	}
	sendKeys(t, a, "\x1b[1;3A")
	if f.current != 0 || tab.cardFocus != "N1" {
		t.Fatalf("Alt+Up back: current=%d focus=%q", f.current, tab.cardFocus)
	}

	// Closing the bar keeps the card selected; the next Esc clears it.
	sendKeys(t, a, "\x1b[27u")
	if a.find != nil || tab.cardFocus != "N1" {
		t.Fatalf("closing search: find=%v focus=%q", a.find != nil, tab.cardFocus)
	}
	a.repaint(t)
	if y := frameWith(a, "#N1"); y < 0 || !strings.Contains(a.frames[y], cardFocusBG) {
		t.Fatalf("card highlight lost after closing search: %d %q", y, a.frames)
	}
	sendKeys(t, a, "\x1b[27u")
	if tab.cardFocus != "" || len(tab.out) != 0 {
		t.Fatalf("second Esc: focus=%q writes=%d", tab.cardFocus, len(tab.out))
	}

	// A match inside an open detail's rail maps to the owning card, and
	// closing search then typing still clears it and reaches OMP.
	sendKeys(t, a, "\x1b[102;6u")
	sendKeys(t, a, "payload")
	if a.find == nil || len(a.find.matches) != 1 || tab.cardFocus != "N1" {
		t.Fatalf("rail match: find=%v focus=%q matches=%v", a.find != nil, tab.cardFocus, a.find.matches)
	}
	sendKeys(t, a, "\x1b[27u")
	if a.find != nil || tab.cardFocus != "N1" {
		t.Fatalf("close after rail match: find=%v focus=%q", a.find != nil, tab.cardFocus)
	}
	sendKeys(t, a, "x")
	if tab.cardFocus != "" {
		t.Fatalf("typing kept focus %q", tab.cardFocus)
	}
	select {
	case got := <-tab.out:
		if string(got) != "x" {
			t.Fatalf("child got %q", got)
		}
	default:
		t.Fatal("typing after search didn't reach OMP")
	}
}

func TestFindCardRefResolution(t *testing.T) {
	rows := []string{
		"● echo a  #1.1 ▾",          // 0 heading
		"  │ detail text",           // 1 rail
		"  ╰ Copy   #1.1",           // 2 footer
		"plain prose",               // 3 ordinary row after a detail
		"● ran 2 commands  #2 ▸",    // 4 heading
		"  ⎿ preview line",          // 5 preview under the heading
		"    second preview line",   // 6 indented continuation
		"plain prose",               // 7 ordinary row
		"● IRC  a → b · hi  #N1 ▸",  // 8 heading
		"  │ rail without a footer", // 9 rail cut off at the end
		"  ▸ #4.2  ✓ read  a.txt",   // 10 heading with native marker
		"  ├ ● echo b  #2.1 ▸",      // 11 child heading
		"  │ rail below a heading",  // 12 rail with its heading above
		"  ╰ Copy   #N9",            // 13 footer naming the owning detail
	}
	for _, c := range []struct {
		row  int
		want string
	}{
		{0, "1.1"}, {1, "1.1"}, {2, "1.1"}, {3, ""}, {4, "2"},
		{5, "2"}, {6, "2"}, {7, ""}, {8, "N1"}, {9, "N1"},
		{10, "4.2"}, {11, "2.1"}, {12, "N9"}, {13, "N9"},
		{-1, ""}, {len(rows), ""},
	} {
		if got := findCardRef(rows, c.row); got != c.want {
			t.Errorf("findCardRef(row %d) = %q, want %q", c.row, got, c.want)
		}
	}
}

func TestCardFocusKeySettings(t *testing.T) {
	s, problems := parseSettings(nil)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if s.keys.labels[prevCard] != "Alt+Up" || s.keys.labels[nextCard] != "Alt+Down" {
		t.Fatalf("default labels %q %q", s.keys.labels[prevCard], s.keys.labels[nextCard])
	}
	if _, action, bound := s.keys.lookup([]byte("\x1b[1;3A")); !bound || action != prevCard {
		t.Fatalf("Alt+Up lookup: bound=%v action=%d", bound, action)
	}
	if _, action, bound := s.keys.lookup([]byte("\x1b[1;3B")); !bound || action != nextCard {
		t.Fatalf("Alt+Down lookup: bound=%v action=%d", bound, action)
	}

	custom, problems := parseSettings([]byte("keys:\n  prevCard: Alt+K\n  nextCard: [Alt+J, Alt+Shift+K]\n"))
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if custom.keys.labels[prevCard] != "Alt+K" || custom.keys.labels[nextCard] != "Alt+J" {
		t.Fatalf("custom labels %q %q", custom.keys.labels[prevCard], custom.keys.labels[nextCard])
	}
	if _, action, bound := custom.keys.lookup([]byte("\x1bk")); !bound || action != prevCard {
		t.Fatal("Alt+K doesn't trigger prevCard")
	}
	if _, action, bound := custom.keys.lookup([]byte("\x1bj")); !bound || action != nextCard {
		t.Fatal("Alt+J doesn't trigger nextCard")
	}
	if _, action, bound := custom.keys.lookup([]byte("\x1b[107;4u")); !bound || action != nextCard {
		t.Fatal("Alt+Shift+K doesn't trigger nextCard")
	}
	// The default is replaced, not layered on top.
	if _, action, bound := custom.keys.lookup([]byte("\x1b[1;3A")); bound && action == prevCard {
		t.Fatal("Alt+Up still bound after being overridden")
	}
	if _, problems := parseSettings([]byte("keys:\n  prevCard: Alt+G\n  find: Alt+G\n")); len(problems) == 0 {
		t.Fatal("conflicting card shortcuts accepted")
	}

	// The parser routes both keys to the card actions, and the settings page
	// lists the new actions with labels.
	var r recorder
	k := parser{keys: s.keys}
	k.feed(&r, []byte("\x1b[1;3A\x1b[1;3B"))
	if len(r.events) != 2 || r.events[0] != prevCard || r.events[1] != nextCard {
		t.Fatalf("parser events %v", r.events)
	}
	a := livePane(t, 80, 20, "")
	findSetup(t, a)
	a.settingsFile = t.TempDir() + "/omp-tabs.yml"
	a.toggleSettings()
	if a.page == nil {
		t.Fatal("settings page didn't open")
	}
	a.page.group = settingsShortcutGroup
	labels := map[string]string{}
	for _, row := range a.preferences() {
		if row.kind == "keys" {
			labels[row.name] = row.label
		}
	}
	if labels["prevCard"] == "" || labels["nextCard"] == "" {
		t.Fatalf("settings page misses card actions: %q %q", labels["prevCard"], labels["nextCard"])
	}
}

func TestCardFocusKeysStayWithOMPOnFullScreenPages(t *testing.T) {
	a := livePane(t, 40, 5, "")
	findSetup(t, a)
	tab := a.active
	tab.vt.Write([]byte("\x1b[?1049h"))
	if !tab.vt.IsAltScreen() {
		t.Fatal("not on the alternate screen")
	}
	tab.cardFocus = "N1"
	sendKeys(t, a, "\x1b[1;3A", "\x1b[1;3B", "\x0f")
	if tab.cardFocus != "N1" {
		t.Fatalf("alt-screen keys changed card focus: %q", tab.cardFocus)
	}
	for _, want := range []string{"\x1b[1;3A", "\x1b[1;3B", "\x0f"} {
		select {
		case got := <-tab.out:
			if string(got) != want {
				t.Fatalf("full-screen page got %q, want %q", got, want)
			}
		default:
			t.Fatalf("%q was swallowed on a full-screen page", want)
		}
	}
}

func TestPaintCardFocusWidthAndSGR(t *testing.T) {
	// A cvt.Render()-style line already padded with trailing spaces to width
	// must stay exactly width display columns (never overflow/wrap).
	padded := "  project_memory #9.1" + strings.Repeat(" ", 19)
	got := paintCardFocus(padded, 40)
	if w := ansi.StringWidth(ansi.Strip(got)); w != 40 {
		t.Fatalf("padded line display width = %d, want 40", w)
	}
	if !strings.HasPrefix(got, cardFocusBG) || !strings.HasSuffix(got, reset) {
		t.Fatalf("missing focus band wrapper: %q", got)
	}

	// A line wider than width must also be clamped strictly to width.
	wide := "中文宽字符测试" + strings.Repeat("x", 50)
	gotWide := paintCardFocus(wide, 20)
	if w := ansi.StringWidth(ansi.Strip(gotWide)); w != 20 {
		t.Fatalf("wide line display width = %d, want 20", w)
	}

	// SGR handling: reapply after empty/\x1b[0m/49 resets, skip RGB 0/49
	// payload bytes, and preserve explicit search highlight backgrounds.
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty reset", "a\x1b[mb", "a\x1b[m" + cardFocusBG + "b"},
		{"zero reset", "a\x1b[0mb", "a\x1b[0m" + cardFocusBG + "b"},
		{"fg plus 49 reset", "\x1b[38;2;150;150;150;49mhi", "\x1b[38;2;150;150;150;49m" + cardFocusBG + "hi"},
		{"0 plus rgb", "\x1b[0;38;2;0;49;80mhi", "\x1b[0;38;2;0;49;80m" + cardFocusBG + "hi"},
		{"rgb payload 0 and 49 only", "\x1b[38;2;0;49;80mhi", "\x1b[38;2;0;49;80mhi"},
		{"search highlight preserved", "\x1b[48;2;250;204;21mhit\x1b[0mrest", "\x1b[48;2;250;204;21mhit\x1b[0m" + cardFocusBG + "rest"},
		{"49 then explicit bg", "\x1b[49;48;2;250;204;21mhit", "\x1b[49;48;2;250;204;21mhit"},
	}
	for _, tc := range cases {
		if res := reapplyCardFocusBG(tc.in); res != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, res, tc.want)
		}
	}
}
