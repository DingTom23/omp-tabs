package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func findSetup(t *testing.T, a *app) {
	t.Helper()
	var issues []error
	a.settings, issues = parseSettings(nil)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	a.keys = a.settings.keys
	a.total = a.w
}

func findSpans(t *testing.T, query, text string, caseSensitive, regex bool) []findSpan {
	t.Helper()
	m, err := newFindMatcher(query, caseSensitive, regex)
	if err != nil {
		t.Fatal(err)
	}
	return m.spans(text)
}

func TestFindMatcherColumnsCaseAndRegex(t *testing.T) {
	// Wide CJK characters occupy two columns and part of the match.
	got := findSpans(t, "中文", "ab中文cd中文", true, false)
	if len(got) != 2 || got[0].col != 2 || got[0].width != 4 || got[1].col != 8 || got[1].width != 4 {
		t.Fatalf("wide spans %+v", got)
	}
	// Emoji and combining marks keep their grapheme width.
	got = findSpans(t, "e\u0301", "ae\u0301b", true, false)
	if len(got) != 1 || got[0].col != 1 || got[0].width != 1 {
		t.Fatalf("combining spans %+v", got)
	}
	// Literal matching folds case unless asked to be sensitive.
	text := "Error ERROR error ÄÖ äö"
	got = findSpans(t, "error", text, false, false)
	if len(got) != 3 || got[0].col != 0 || got[1].col != 6 || got[2].col != 12 {
		t.Fatalf("folded spans %+v", got)
	}
	got = findSpans(t, "error", text, true, false)
	if len(got) != 1 || got[0].col != 12 {
		t.Fatalf("sensitive spans %+v", got)
	}
	got = findSpans(t, "äö", text, false, false)
	if len(got) != 2 || got[0].col != 18 || got[1].col != 21 {
		t.Fatalf("unicode fold spans %+v", got)
	}
	got = findSpans(t, "äö", text, true, false)
	if len(got) != 1 || got[0].col != 21 {
		t.Fatalf("unicode sensitive spans %+v", got)
	}
	// Literal hits do not overlap.
	got = findSpans(t, "aa", "aaaa", true, false)
	if len(got) != 2 || got[0].col != 0 || got[1].col != 2 {
		t.Fatalf("overlap spans %+v", got)
	}
	// Regex hits report display columns and honour case folding.
	got = findSpans(t, "[0-9]+", "x=12 y=345", true, true)
	if len(got) != 2 || got[0].col != 2 || got[0].width != 2 || got[1].col != 7 || got[1].width != 3 {
		t.Fatalf("regex spans %+v", got)
	}
	got = findSpans(t, "err", "ERR error", false, true)
	if len(got) != 2 || got[0].col != 0 || got[1].col != 4 {
		t.Fatalf("folded regex spans %+v", got)
	}
	// Empty matches and empty queries find nothing.
	if got := findSpans(t, "x*", "abc", true, true); len(got) != 0 {
		t.Fatalf("zero-width regex %+v", got)
	}
	if got := findSpans(t, "", "abc", false, false); len(got) != 0 {
		t.Fatalf("empty query %+v", got)
	}
	if _, err := newFindMatcher("(", false, true); err == nil {
		t.Fatal("invalid regex compiled")
	}
	// An unbalanced query can't close the case-folding group early.
	if _, err := newFindMatcher("a)|(b", false, true); err == nil {
		t.Fatal("unbalanced regex compiled")
	}
	got = findSpans(t, "a|b", "A B", false, true)
	if len(got) != 2 || got[0].col != 0 || got[1].col != 2 {
		t.Fatalf("folded alternation spans %+v", got)
	}
}

func countedFindScreen() string {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "row %02d", i)
		switch {
		case i == 1 || i%5 == 0 && i != 25:
			b.WriteString(" needle")
		case i == 25:
			b.WriteString(" Needle")
		}
		b.WriteString("\r\n")
	}
	b.WriteString("row 31 needle")
	return b.String()
}

func TestFindAcrossScrollbackAndScreen(t *testing.T) {
	a := livePane(t, 40, 8, countedFindScreen())
	findSetup(t, a)
	tab := a.active
	n := tab.vt.ScrollbackLen()
	if n <= 0 || n >= 30 {
		t.Fatalf("unexpected scrollback length %d", n)
	}
	a.openFind()
	if a.find == nil || a.find.current != -1 {
		t.Fatal("find bar didn't open empty")
	}
	rows := a.repaint(t)
	if len(rows) != 8 || !strings.Contains(rows[0], "0/0") || strings.Contains(rows[0], "needle") {
		t.Fatalf("empty bar %q", rows[0])
	}
	a.typeIn([]byte("needle"))
	f := a.find
	if len(f.matches) != 8 {
		t.Fatalf("matches %d: %+v", len(f.matches), f.matches)
	}
	for i, want := range []int{0, 4, 9, 14, 19, 24, 29, 30} {
		if f.matches[i].row != want || f.matches[i].col != 7 || f.matches[i].width != 6 {
			t.Fatalf("match %d = %+v, want row %d", i, f.matches[i], want)
		}
		if f.matches[i].row < n && !strings.Contains(findScanLines(tab)[want], "needle") {
			t.Fatalf("history row %d missing", want)
		}
	}
	// Typing starts from the top of the pane, so the first match on the
	// screen (row 24, case-insensitive "Needle") is focused.
	if f.current != 5 || tab.scroll == 0 {
		t.Fatalf("initial current %d scroll %d", f.current, tab.scroll)
	}
	a.repaint(t)
	if !strings.Contains(ansi.Strip(a.frames[0]), "6/8") {
		t.Fatalf("counter %q", ansi.Strip(a.frames[0]))
	}
	currentRow, current := findFocusOnScreen(a)
	if currentRow < 1 || !strings.Contains(current, "row 25 Needle") {
		t.Fatalf("current row %d %q", currentRow, current)
	}
	if !strings.Contains(a.frames[currentRow], findCurrentStyle+"Needle"+reset) {
		t.Fatalf("current not highlighted: %q", a.frames[currentRow])
	}

	// Enter moves to the next match; Shift+Enter and F3/Shift+F3 step back
	// and forward with wrapping.
	a.typeIn([]byte("\r"))
	if f.current != 6 || tab.scroll != 0 {
		t.Fatalf("enter current %d scroll %d", f.current, tab.scroll)
	}
	a.repaint(t)
	if !strings.Contains(a.frames[7], findCurrentStyle) || !strings.Contains(a.frames[2], findOtherStyle) {
		t.Fatalf("highlight styles missing:\n%q\n%q", a.frames[2], a.frames[7])
	}
	a.typeIn([]byte("\x1b[13;2u")) // Shift+Enter
	if f.current != 5 {
		t.Fatalf("shift+enter current %d", f.current)
	}
	a.typeIn([]byte("\x1bOR")) // F3 forward
	if f.current != 6 {
		t.Fatalf("F3 current %d", f.current)
	}
	a.typeIn([]byte("\x1b[1;2R")) // Shift+F3 back
	if f.current != 5 {
		t.Fatalf("Shift+F3 current %d", f.current)
	}

	// Walking back reaches the oldest scrollback row and keeps it below
	// the bar instead of hiding it under row 0.
	for range 5 {
		a.typeIn([]byte("\x1b[13;2u"))
	}
	if f.current != 0 || tab.scroll != n {
		t.Fatalf("oldest match current %d scroll %d (n=%d)", f.current, tab.scroll, n)
	}
	a.repaint(t)
	if !strings.Contains(a.frames[1], findCurrentStyle+"needle"+reset) || !strings.Contains(ansi.Strip(a.frames[1]), "row 01 needle") {
		t.Fatalf("oldest row hidden: %q", a.frames[1])
	}
	if strings.Contains(a.frames[0], findCurrentStyle) || !strings.Contains(ansi.Strip(a.frames[0]), "1/8") {
		t.Fatalf("bar %q", ansi.Strip(a.frames[0]))
	}
	// Shift+Enter wraps from the first to the last match on the live screen.
	a.typeIn([]byte("\x1b[13;2u"))
	if f.current != 7 || tab.scroll != 0 {
		t.Fatalf("wrap current %d scroll %d", f.current, tab.scroll)
	}
	a.repaint(t)
	if !strings.Contains(a.frames[7], findCurrentStyle+"needle"+reset) || !strings.Contains(ansi.Strip(a.frames[7]), "row 31 needle") {
		t.Fatalf("last row: %q", a.frames[7])
	}

	// Esc closes the bar and leaves the scrolled position alone.
	for range 2 {
		a.typeIn([]byte("\x1b[13;2u"))
	}
	a.repaint(t)
	scrolled := tab.scroll
	if scrolled == 0 {
		t.Fatal("previous match didn't move the view")
	}
	a.typeIn([]byte("\x1b"))
	if a.find != nil {
		t.Fatal("Esc didn't close the bar")
	}
	if tab.scroll != scrolled {
		t.Fatalf("close moved scroll from %d to %d", scrolled, tab.scroll)
	}
	rows = a.repaint(t)
	if strings.Contains(a.frames[0], findBarBG) || strings.Contains(a.frames[0], findCurrentStyle) || strings.Contains(a.frames[0], findOtherStyle) {
		t.Fatalf("bar or highlight survived close: %q", a.frames[0])
	}
	if len(rows) != 8 {
		t.Fatal(len(rows))
	}
}

// findFocusOnScreen returns the frame row and stripped text carrying the
// focused highlight.
func findFocusOnScreen(a *app) (int, string) {
	for y, frame := range a.frames {
		if strings.Contains(frame, findCurrentStyle) {
			return y, ansi.Strip(frame)
		}
	}
	return -1, ""
}

func TestFindOptionsRegexAndInvalidPattern(t *testing.T) {
	a := livePane(t, 40, 6, "Alpha alpha ALPHA 123-456\r\nbeta 789")
	findSetup(t, a)
	a.openFind()
	a.typeIn([]byte("alpha"))
	f := a.find
	if len(f.matches) != 3 || f.matches[0].col != 0 || f.matches[1].col != 6 || f.matches[2].col != 12 {
		t.Fatalf("folded matches %+v", f.matches)
	}
	a.repaint(t)
	frame := a.frames[1]
	if strings.Count(frame, findCurrentStyle) != 1 || strings.Count(frame, findOtherStyle) != 2 {
		t.Fatalf("highlights %q", frame)
	}
	if !strings.Contains(frame, findCurrentStyle+"Alpha"+reset) || !strings.Contains(frame, findOtherStyle+"ALPHA"+reset) {
		t.Fatalf("highlight text %q", frame)
	}
	// Alt+C turns on case sensitivity.
	a.typeIn([]byte("\x1bc"))
	if !f.caseSensitive || len(f.matches) != 1 || f.matches[0].col != 6 {
		t.Fatalf("case toggle %v %+v", f.caseSensitive, f.matches)
	}
	a.repaint(t)
	if !strings.Contains(a.frames[1], findCurrentStyle+"alpha"+reset) || strings.Contains(a.frames[1], findOtherStyle) {
		t.Fatalf("case frame %q", a.frames[1])
	}
	// Alt+C again returns to folding.
	a.typeIn([]byte("\x1bc"))
	if f.caseSensitive || len(f.matches) != 3 {
		t.Fatalf("case toggle back %v %d", f.caseSensitive, len(f.matches))
	}
	// Ctrl+U clears, and a bad regex gives a gentle error with no hits.
	a.typeIn([]byte("\x15"))
	if f.query != "" || len(f.matches) != 0 || f.current != -1 {
		t.Fatalf("clear %q %+v", f.query, f.matches)
	}
	a.typeIn([]byte("\x1br"))
	if !f.regex {
		t.Fatal("regex mode didn't toggle on")
	}
	a.typeIn([]byte("["))
	if f.err == "" || len(f.matches) != 0 || f.current != -1 {
		t.Fatalf("invalid regex err=%q matches=%+v", f.err, f.matches)
	}
	a.repaint(t)
	if !strings.Contains(ansi.Strip(a.frames[0]), "0/0") || !strings.Contains(ansi.Strip(a.frames[0]), f.err) || strings.Contains(a.frames[1], findOtherStyle) || strings.Contains(a.frames[1], findCurrentStyle) {
		t.Fatalf("invalid regex frame %q / %q", a.frames[0], a.frames[1])
	}
	// Turning regex off makes the same text a harmless literal.
	a.typeIn([]byte("\x1br"))
	if f.err != "" || f.regex || len(f.matches) != 0 {
		t.Fatalf("regex off err=%q matches=%+v", f.err, f.matches)
	}
	// A valid regex reports row and column hits across screen rows.
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte("\x1br"))
	a.typeIn([]byte(`\d+`))
	if f.err != "" || len(f.matches) != 3 {
		t.Fatalf("regex matches %q: %+v", f.query, f.matches)
	}
	if f.matches[0].row != 0 || f.matches[0].col != 18 || f.matches[0].width != 3 ||
		f.matches[1].col != 22 || f.matches[2].row != 1 || f.matches[2].col != 5 {
		t.Fatalf("regex columns %+v", f.matches)
	}
	a.repaint(t)
	if strings.Count(a.frames[1], findCurrentStyle)+strings.Count(a.frames[1], findOtherStyle) != 2 {
		t.Fatalf("regex highlights %q", a.frames[1])
	}
	if !strings.Contains(a.frames[2], findOtherStyle+"789"+reset) {
		t.Fatalf("second screen row highlight %q", a.frames[2])
	}
	// Backspace removes whole multi-byte runes.
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte("\x1br"))
	a.typeIn([]byte("中文"))
	if f.query != "中文" {
		t.Fatalf("query %q", f.query)
	}
	a.typeIn([]byte("\x7f"))
	if f.query != "中" {
		t.Fatalf("backspace query %q", f.query)
	}
}

func TestFindKeepsStylesOutsideMatches(t *testing.T) {
	raw := "\x1b[38;2;1;2;3mabcdef\x1b[0m"
	out := paintFindSpans(raw, "abcdef", []findSpan{{col: 2, width: 2}}, 6, false, 0, 0)
	if strings.TrimRight(ansi.Strip(out), " ") != "abcdef" {
		t.Fatalf("text lost: %q", out)
	}
	if !strings.HasPrefix(out, "\x1b[38;2;1;2;3mab") || !strings.Contains(out, findOtherStyle+"cd"+reset) || !strings.Contains(out, "ef") {
		t.Fatalf("styled highlight %q", out)
	}
	// A span past the pane width is ignored.
	if out := paintFindSpans("abcdef", "abcdef", []findSpan{{col: 6, width: 2}}, 6, false, 0, 0); out != "abcdef" {
		t.Fatalf("clipped span %q", out)
	}
}

func TestFindAlternateScreenSafe(t *testing.T) {
	a := livePane(t, 32, 6, "")
	findSetup(t, a)
	tab := a.active
	tab.vt.Write([]byte("scrollback needle\r\n"))
	tab.vt.Write([]byte("\x1b[?1049h\x1b[Halt screen needle"))
	if !tab.vt.IsAltScreen() {
		t.Fatal("not on the alternate screen")
	}
	a.openFind()
	a.typeIn([]byte("needle"))
	f := a.find
	if len(f.matches) != 1 || f.matches[0].row != 0 {
		t.Fatalf("alt matches %+v", f.matches)
	}
	a.repaint(t)
	if !strings.Contains(a.frames[1], findCurrentStyle+"needle"+reset) {
		t.Fatalf("alt highlight %q", a.frames[1])
	}
	a.typeIn([]byte("\r"))
	if f.current != 0 {
		t.Fatalf("alt wrap %d", f.current)
	}
	a.typeIn([]byte("\x1b"))
	if a.find != nil {
		t.Fatal("alt Esc didn't close")
	}
}

func TestFindWideCharactersHighlight(t *testing.T) {
	a := livePane(t, 24, 6, "aa错误bb错误")
	findSetup(t, a)
	a.openFind()
	a.typeIn([]byte("错误"))
	f := a.find
	if len(f.matches) != 2 || f.matches[0].col != 2 || f.matches[0].width != 4 || f.matches[1].col != 8 {
		t.Fatalf("wide matches %+v", f.matches)
	}
	a.repaint(t)
	if !strings.Contains(a.frames[1], findCurrentStyle+"错误"+reset) || !strings.Contains(a.frames[1], findOtherStyle+"错误"+reset) {
		t.Fatalf("wide highlight %q", a.frames[1])
	}
	if got := strings.TrimRight(ansi.Strip(a.frames[1]), " "); got != "aa错误bb错误" {
		t.Fatalf("wide frame text %q", got)
	}
	a.typeIn([]byte("\r"))
	a.repaint(t)
	if !strings.Contains(a.frames[1], findOtherStyle+"错误"+reset) || !strings.Contains(a.frames[1], findCurrentStyle+"错误"+reset) {
		t.Fatalf("wide current moved %q", a.frames[1])
	}
	// The first occurrence is now secondary and the second is current.
	first := strings.Index(a.frames[1], findOtherStyle)
	second := strings.Index(a.frames[1], findCurrentStyle)
	if first < 0 || second < 0 || first > second {
		t.Fatalf("wide order %q", a.frames[1])
	}
}

func TestFindOwnsKeysAndNeverLeaksToChild(t *testing.T) {
	a := livePane(t, 40, 8, countedFindScreen())
	findSetup(t, a)
	keys := parser{keys: a.settings.keys}
	// Open with the default shortcut through the parser.
	keys.feed(a, []byte("\x1b[102;6u"))
	if a.find == nil {
		t.Fatal("Ctrl+Shift+F didn't open the bar")
	}
	if !a.owns(chord{'x', 0}) || !a.owns(chord{'t', altMod}) || !a.owns(chord{'f', ctrlMod | shiftMod}) {
		t.Fatal("bar doesn't own keys")
	}
	keys.feed(a, []byte("needle"))
	if a.find.query != "needle" {
		t.Fatalf("typed query %q", a.find.query)
	}
	// Bound launcher keys must not run their actions or reach the child.
	keys.feed(a, []byte("\x1bt")) // Alt+T (new tab)
	keys.feed(a, []byte("\x1bw")) // Alt+W (close tab)
	keys.feed(a, []byte("\r"))    // next match
	keys.feed(a, []byte("\x15"))  // Ctrl+U clears the query
	if len(a.tabs) != 1 || a.find == nil || a.find.query != "" {
		t.Fatalf("keys leaked: tabs=%d query=%q", len(a.tabs), a.find.query)
	}
	if len(a.active.out) != 0 {
		t.Fatalf("child received %d writes", len(a.active.out))
	}
	// The same shortcut toggles the bar closed.
	keys.feed(a, []byte("\x1b[102;6u"))
	if a.find != nil {
		t.Fatal("Ctrl+Shift+F didn't toggle the bar closed")
	}
	if a.owns(chord{'f', ctrlMod | shiftMod}) {
		t.Fatal("bar still owns keys after closing")
	}
	// After closing, ordinary keys reach the child again.
	keys.feed(a, []byte("x"))
	select {
	case got := <-a.active.out:
		if string(got) != "x" {
			t.Fatalf("child got %q", got)
		}
	default:
		t.Fatal("key didn't reach the child after closing")
	}
}

func TestFindResizeAndStreamingSafety(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "hist %02d needle\r\n", i)
	}
	b.WriteString("last needle")
	a := livePane(t, 48, 10, b.String())
	findSetup(t, a)
	tab := a.active
	a.openFind()
	a.typeIn([]byte("needle"))
	f := a.find
	if len(f.matches) == 0 || f.current < 0 {
		t.Fatal("no matches")
	}
	// Resize smaller while the bar is open: the stale scan clamps the
	// position, rows stay within the pane, and the bar fits the new width.
	tab.vt.Resize(20, 5)
	a.w, a.h, a.total = 20, 5, 20
	a.frames = nil
	f.stale = true
	rows := a.repaint(t)
	if len(rows) != 5 || len(f.matches) == 0 || f.current >= len(f.matches) || f.current < 0 {
		t.Fatalf("resize rows=%d matches=%d current=%d", len(rows), len(f.matches), f.current)
	}
	if w := ansi.StringWidth(a.frames[0]); w > 20 {
		t.Fatalf("bar overflow %d: %q", w, a.frames[0])
	}
	// Very narrow and short panes still render safely.
	a.w, a.h, a.total = 8, 2, 8
	tab.vt.Resize(8, 2)
	a.frames = nil
	f.stale = true
	rows = a.repaint(t)
	if len(rows) != 2 || ansi.StringWidth(a.frames[0]) > 8 {
		t.Fatalf("tiny bar %q", a.frames[0])
	}
	a.w, a.h, a.total = 32, 6, 32
	tab.vt.Resize(32, 6)
	a.frames = nil
	f.stale = true
	a.repaint(t)

	// Streaming output while scrolled keeps the current match valid and
	// highlights still line up after rescans.
	a.typeIn([]byte("\x1b[13;2u"))
	a.typeIn([]byte("\x1b[13;2u"))
	for i := 0; i < 40; i++ {
		if err := tab.output([]byte(fmt.Sprintf("stream %03d needle\r\n", i)), time.Now()); err != nil {
			t.Fatal(err)
		}
		f.stale = true
	}
	a.dirty = true
	a.repaint(t)
	if f.current < 0 || f.current >= len(f.matches) || len(f.matches) == 0 {
		t.Fatalf("stream current=%d matches=%d", f.current, len(f.matches))
	}
	if tab.scroll < 0 || tab.scroll > max(0, tab.vt.ScrollbackLen()-tab.fill) {
		t.Fatalf("stream scroll %d out of range", tab.scroll)
	}
	// A history replay clears the scrollback abruptly; stale matches must
	// never index past the shorter history or leave stale highlights.
	tab.vt.Write([]byte("\x1b[H\x1b[2J\x1b[3J"))
	tab.vt.Write([]byte("fresh text without the word\r\n"))
	f.stale = true
	a.dirty = true
	rows = a.repaint(t)
	if len(rows) != 6 {
		t.Fatal(len(rows))
	}
	if f.current != -1 || len(f.matches) != 0 {
		t.Fatalf("after clear current=%d matches=%d", f.current, len(f.matches))
	}
	if !strings.Contains(ansi.Strip(a.frames[0]), "0/0") {
		t.Fatalf("cleared counter %q", ansi.Strip(a.frames[0]))
	}
	for _, frame := range a.frames[1:] {
		if strings.Contains(frame, findCurrentStyle) || strings.Contains(frame, findOtherStyle) {
			t.Fatalf("stale highlight %q", frame)
		}
	}
	// New matches arriving on the screen after a clear are picked up.
	tab.vt.Write([]byte("\rXneedle"))
	f.stale = true
	a.dirty = true
	a.repaint(t)
	if len(f.matches) == 0 || f.current < 0 {
		t.Fatalf("new match not rescanned: %+v", f.matches)
	}

	// Give the tab real scrollback and move onto a history match.
	tab.vt.Write([]byte(strings.Repeat("\r\nscrollback needle", 30)))
	f.stale = true
	a.dirty = true
	a.repaint(t)
	for i := 0; i < len(f.matches)+1 && tab.scroll == 0; i++ {
		a.typeIn([]byte("\x1b[13;2u"))
	}
	a.repaint(t)
	if tab.scroll == 0 {
		t.Fatal("expected to be scrolled")
	}
	// A clearing replay through history.go while scrolled holds the frame
	// until the rows return, then rescans without stale indices.
	if err := tab.output([]byte("\x1b[H\x1b[2J\x1b[3J"), time.Now()); err != nil {
		t.Fatal(err)
	}
	f.stale = true
	a.dirty = true
	a.repaint(t)
	var replay strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&replay, "replayed %02d needle\r\n", i)
	}
	replay.WriteString("replayed last needle")
	if err := tab.output([]byte(replay.String()), time.Now()); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := tab.output([]byte("\r\nmore needle"), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	f.stale = true
	a.dirty = true
	rows = a.repaint(t)
	if len(rows) != 6 || f.current < 0 || f.current >= len(f.matches) || len(f.matches) == 0 {
		t.Fatalf("replay rows=%d current=%d matches=%d", len(rows), f.current, len(f.matches))
	}
	if tab.scroll < 0 || tab.scroll > max(0, tab.vt.ScrollbackLen()-tab.fill) {
		t.Fatalf("replay scroll %d out of range", tab.scroll)
	}
}

func TestFindTabSwitchAndClose(t *testing.T) {
	a := livePane(t, 40, 8, countedFindScreen())
	findSetup(t, a)
	secondVT := cvt.NewEmulator(40, 8)
	t.Cleanup(func() { secondVT.Close() })
	secondVT.SetScrollbackSize(200)
	secondVT.Write([]byte("second tab needle"))
	second := &tab{vt: secondVT, channel: filepath.Join(t.TempDir(), "2"), modes: map[int]bool{}, painted: true}
	a.tabs = append(a.tabs, second)
	first := a.active
	a.openFind()
	a.typeIn([]byte("needle"))
	if a.find == nil || a.find.tab != first {
		t.Fatal("bar not on the first tab")
	}
	// Switching tabs closes the bar instead of leaving stale matches.
	a.selectTab(1)
	if a.find != nil || a.active != second {
		t.Fatalf("switch left find %+v active %v", a.find, a.active == second)
	}
	a.repaint(t)
	if strings.Contains(a.frames[0], findBarBG) || strings.Contains(a.frames[0], findCurrentStyle) {
		t.Fatalf("bar survived tab switch: %q", a.frames[0])
	}
	// Reopen on the second tab and remove the inactive first tab: the bar
	// stays open and safe on the active tab.
	a.openFind()
	a.typeIn([]byte("needle"))
	if a.find == nil || a.find.tab != second {
		t.Fatal("bar not on the second tab")
	}
	a.remove(first, nil)
	if a.find == nil || a.find.tab != second || len(a.tabs) != 1 {
		t.Fatalf("closing another tab closed the bar: %+v", a.find)
	}
	a.repaint(t)
	if !strings.Contains(ansi.Strip(a.frames[0]), "1/1") {
		t.Fatalf("second tab counter %q", ansi.Strip(a.frames[0]))
	}
	// Closing the searched tab drops the bar without touching the others.
	thirdVT := cvt.NewEmulator(40, 8)
	t.Cleanup(func() { thirdVT.Close() })
	thirdVT.SetScrollbackSize(200)
	third := &tab{vt: thirdVT, channel: filepath.Join(t.TempDir(), "3"), modes: map[int]bool{}, painted: true}
	a.tabs = append(a.tabs, third)
	a.active = second
	a.current = 1
	a.remove(second, nil)
	if a.find != nil {
		t.Fatal("closing the searched tab left the bar open")
	}
	if len(a.tabs) != 1 || a.tabs[0] != third || a.active != third {
		t.Fatalf("tabs after close %d active third=%v", len(a.tabs), a.active == third)
	}
}

func findRingApp(t *testing.T, capacity, height int) *app {
	t.Helper()
	vt := cvt.NewEmulator(40, height)
	t.Cleanup(func() { vt.Close() })
	vt.SetScrollbackSize(capacity)
	front := &tab{vt: vt, channel: filepath.Join(t.TempDir(), "ring"), modes: map[int]bool{}, out: make(chan []byte, 8), painted: true}
	a := &app{active: front, tabs: []*tab{front}, w: 40, h: height, total: 40}
	findSetup(t, a)
	return a
}

func TestFindKeepsFocusAcrossRingEviction(t *testing.T) {
	for _, direct := range []bool{false, true} {
		name := "output"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			a := findRingApp(t, 10, 5)
			tab := a.active
			write := func(s string) {
				t.Helper()
				var err error
				if direct {
					_, err = tab.vt.Write([]byte(s))
				} else {
					err = tab.output([]byte(s), time.Now())
				}
				if err != nil {
					t.Fatal(err)
				}
				if a.find != nil && a.find.tab == tab {
					a.find.stale = true
				}
				a.dirty = true
			}
			for i := 1; i <= 20; i++ {
				write(fmt.Sprintf("line %02d error\r\n", i))
			}
			a.openFind()
			a.typeIn([]byte("error"))
			f := a.find
			if len(f.matches) != 14 || tab.vt.ScrollbackLen() != 10 {
				t.Fatalf("initial matches=%d scrollback=%d", len(f.matches), tab.vt.ScrollbackLen())
			}
			for f.current > 2 {
				a.typeIn([]byte("\x1b[13;2u"))
			}
			if f.current != 2 || f.matches[2].row != 2 || !strings.Contains(findScanLines(tab)[2], "line 09 error") {
				t.Fatalf("setup focus current=%d match=%+v", f.current, f.matches[2])
			}
			a.repaint(t)
			if !strings.Contains(ansi.Strip(a.frames[0]), "3/14") {
				t.Fatalf("counter before %q", ansi.Strip(a.frames[0]))
			}
			before := f.matches[f.current]

			// One new non-matching line drops the oldest match. The focused
			// occurrence stays line 09: its row and ordinal both move back
			// by one, while the total drops like 3/17 to 2/16.
			write("line 21 build ok\r\n")
			a.repaint(t)
			if len(f.matches) != 13 || f.current != 1 {
				t.Fatalf("after eviction matches=%d current=%d", len(f.matches), f.current)
			}
			moved := f.matches[f.current]
			if moved.row != before.row-1 || moved.start != before.start || moved.col != before.col || moved.width != before.width {
				t.Fatalf("focus moved from %+v to %+v", before, moved)
			}
			if got := findScanLines(tab)[moved.row]; !strings.Contains(got, "line 09 error") {
				t.Fatalf("focused row is %q", got)
			}
			if !strings.Contains(ansi.Strip(a.frames[0]), "2/13") {
				t.Fatalf("counter after %q", ansi.Strip(a.frames[0]))
			}
			if row, text := findFocusOnScreen(a); row < 1 || !strings.Contains(text, "line 09 error") {
				t.Fatalf("highlight on row %d %q", row, text)
			}

			// A rescan with no output keeps the same focus and view.
			scroll := tab.scroll
			f.stale = true
			a.repaint(t)
			if f.current != 1 || tab.scroll != scroll {
				t.Fatalf("quiet rescan current=%d scroll=%d want %d", f.current, tab.scroll, scroll)
			}

			// Two more lines drop the focused row itself. Focus moves to
			// the nearest match after it (line 10), without scrolling.
			write("line 22 build ok\r\n")
			write("line 23 build ok\r\n")
			a.repaint(t)
			if f.current != 0 || f.matches[0].row != 0 {
				t.Fatalf("evicted focus current=%d matches=%+v", f.current, f.matches)
			}
			if got := findScanLines(tab)[0]; !strings.Contains(got, "line 10 error") {
				t.Fatalf("nearest match after eviction is %q", got)
			}
			if !strings.Contains(ansi.Strip(a.frames[0]), "1/11") {
				t.Fatalf("counter after focus eviction %q", ansi.Strip(a.frames[0]))
			}
		})
	}
}

func TestFindFocusWhenRingFillsDuringSearch(t *testing.T) {
	for _, direct := range []bool{false, true} {
		name := "output"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			a := findRingApp(t, 10, 5)
			tab := a.active
			write := func(s string) {
				t.Helper()
				if direct {
					if _, err := tab.vt.Write([]byte(s)); err != nil {
						t.Fatal(err)
					}
				} else if err := tab.output([]byte(s), time.Now()); err != nil {
					t.Fatal(err)
				}
				if a.find != nil && a.find.tab == tab {
					a.find.stale = true
				}
				a.dirty = true
			}
			for i := 1; i <= 12; i++ {
				write(fmt.Sprintf("row %02d error\r\n", i))
			}
			if tab.vt.ScrollbackLen() != 8 {
				t.Fatalf("scrollback %d", tab.vt.ScrollbackLen())
			}
			a.openFind()
			a.typeIn([]byte("error"))
			f := a.find
			for f.current > 5 {
				a.typeIn([]byte("\x1b[13;2u"))
			}
			if f.current != 5 || !strings.Contains(findScanLines(tab)[f.matches[5].row], "row 06 error") {
				t.Fatalf("focus setup current=%d", f.current)
			}
			a.repaint(t)
			if !strings.Contains(ansi.Strip(a.frames[0]), "6/12") {
				t.Fatalf("counter before %q", ansi.Strip(a.frames[0]))
			}
			// The ring was not full yet; this single burst fills it and
			// evicts three oldest rows, growing the scrollback length.
			write("build 1 ok\r\nbuild 2 ok\r\nbuild 3 ok\r\nbuild 4 ok\r\nbuild 5 ok\r\n")
			a.repaint(t)
			if tab.vt.ScrollbackLen() != 10 || len(f.matches) != 9 || f.current != 2 {
				t.Fatalf("after burst scrollback=%d matches=%d current=%d", tab.vt.ScrollbackLen(), len(f.matches), f.current)
			}
			if f.matches[f.current].row != 2 || !strings.Contains(findScanLines(tab)[2], "row 06 error") {
				t.Fatalf("focus after burst %+v", f.matches[f.current])
			}
			if !strings.Contains(ansi.Strip(a.frames[0]), "3/9") {
				t.Fatalf("counter after %q", ansi.Strip(a.frames[0]))
			}
		})
	}
}

func TestFindWheelScrollsWithoutChangingFocus(t *testing.T) {
	a := livePane(t, 40, 8, countedFindScreen())
	findSetup(t, a)
	a.openFind()
	a.typeIn([]byte("needle"))
	f := a.find
	a.repaint(t)
	current := f.current
	if current != 5 {
		t.Fatalf("initial current %d", current)
	}
	scroll := a.active.scroll
	a.pointer(pointer{code: 64, x: 10, y: 4})
	if a.find != f || f.query != "needle" || f.current != current {
		t.Fatalf("wheel disturbed focus: %+v", f)
	}
	if a.active.scroll <= scroll {
		t.Fatalf("wheel up didn't scroll: %d -> %d", scroll, a.active.scroll)
	}
	a.repaint(t)
	if !strings.Contains(a.frames[0], findBarBG) {
		t.Fatalf("bar lost after wheel: %q", a.frames[0])
	}
	highlighted := false
	for _, frame := range a.frames[1:] {
		if strings.Contains(frame, findCurrentStyle) || strings.Contains(frame, findOtherStyle) {
			highlighted = true
		}
	}
	if !highlighted {
		t.Fatal("visible matches lost their highlight after wheel")
	}
	up := a.active.scroll
	a.pointer(pointer{code: 65, x: 10, y: 4})
	if a.active.scroll >= up {
		t.Fatalf("wheel down didn't scroll: %d -> %d", up, a.active.scroll)
	}
	// Clicks and drags stay blocked while searching.
	a.pointer(pointer{code: 0, x: 5, y: 4})
	a.pointer(pointer{code: 32, x: 8, y: 5})
	a.pointer(pointer{code: 0, x: 9, y: 5, release: true})
	if a.sel != nil {
		t.Fatal("content click started a selection while searching")
	}
	if len(a.active.out) != 0 {
		t.Fatalf("mouse leaked to the child: %d events", len(a.active.out))
	}
	// Enter continues from the focused occurrence, not the scrolled view.
	a.typeIn([]byte("\r"))
	if want := (current + 1) % len(f.matches); f.current != want {
		t.Fatalf("Enter after wheel moved to %d, want %d", f.current, want)
	}
}

func TestFindShortcutConfigConflictsAndSettings(t *testing.T) {
	s, issues := parseSettings(nil)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	if s.keys.labels[findAction] != "Alt+F" {
		t.Fatalf("default label %q", s.keys.labels[findAction])
	}
	if _, action, bound := s.keys.lookup([]byte("\x1bf")); !bound || action != findAction {
		t.Fatalf("default Alt+F sequence bound=%v action=%d", bound, action)
	}
	if _, action, bound := s.keys.lookup([]byte("\x1b[102;6u")); !bound || action != findAction {
		t.Fatalf("fallback Ctrl+Shift+F sequence bound=%v action=%d", bound, action)
	}
	// Custom binding and clearing back to no binding.
	custom, issues := parseSettings([]byte("keys:\n  find: Alt+G\n"))
	if len(issues) > 0 || custom.keys.labels[findAction] != "Alt+G" {
		t.Fatalf("custom %q %v", custom.keys.labels[findAction], issues)
	}
	if _, action, bound := custom.keys.lookup([]byte("\x1bg")); !bound || action != findAction {
		t.Fatal("Alt+G doesn't trigger find")
	}
	if _, action, bound := custom.keys.lookup([]byte("\x1bf")); bound && action == findAction {
		t.Fatal("default Alt+F still bound after override")
	}
	if _, action, bound := custom.keys.lookup([]byte("\x1b[102;6u")); bound && action == findAction {
		t.Fatal("fallback Ctrl+Shift+F still bound after override")
	}
	cleared, issues := parseSettings([]byte("keys:\n  find: \"\"\n"))
	if len(issues) > 0 || cleared.keys.labels[findAction] != "" {
		t.Fatalf("cleared %q %v", cleared.keys.labels[findAction], issues)
	}
	if _, action, bound := cleared.keys.lookup([]byte("\x1bf")); bound && action == findAction {
		t.Fatal("cleared Alt+F shortcut still bound")
	}
	if _, action, bound := cleared.keys.lookup([]byte("\x1b[102;6u")); bound && action == findAction {
		t.Fatal("cleared Ctrl+Shift+F shortcut still bound")
	}
	// Conflicting bindings are reported instead of silently stealing.
	if _, issues := parseSettings([]byte("keys:\n  find: Alt+G\n  newTab: Alt+G\n")); len(issues) == 0 {
		t.Fatal("duplicate shortcuts accepted")
	}
	legacy, issues := parseSettings([]byte("voice:\n  enabled: on\n  key: Alt+F\n"))
	if len(issues) != 0 || legacy.keys.labels[findAction] != "Alt+F" {
		t.Fatalf("legacy voice section affected find defaults: %v %q", issues, legacy.keys.labels[findAction])
	}
	legacy, issues = parseSettings([]byte("keys:\n  voice: Ctrl+Shift+F\n"))
	if len(issues) != 0 || legacy.keys.labels[findAction] != "Alt+F" || len(legacy.keys.names(findAction)) != 2 {
		t.Fatalf("legacy keys.voice affected find defaults: %v %q", issues, legacy.keys.names(findAction))
	}

	// The settings page records, checks conflicts and restores the default.
	a := livePane(t, 80, 20, "needle")
	findSetup(t, a)
	a.settingsFile = filepath.Join(t.TempDir(), "omp-tabs.yml")
	a.toggleSettings()
	if a.page == nil {
		t.Fatal("settings didn't open")
	}
	keys := parser{keys: a.keys}
	press := func(seq string) {
		keys.keys = a.keys
		keys.feed(a, []byte(seq))
	}
	press("\t\t") // Shortcuts group
	if a.page.group != settingsShortcutGroup {
		t.Fatalf("settings group %d", a.page.group)
	}
	rows := a.preferences()
	index := -1
	for i, r := range rows {
		if r.kind == "keys" && r.name == "find" {
			index = i
			if r.action != findAction || r.section != "keys" {
				t.Fatalf("find row %+v", r)
			}
		}
	}
	if index < 0 {
		t.Fatal("settings has no find shortcut row")
	}
	a.page.index = index
	press("\r") // start capture
	if !a.page.capture {
		t.Fatal("capture didn't start")
	}
	press("\x1bt") // Alt+T, used by newTab
	if a.page.message == "" || a.keys.labels[findAction] != "Alt+F" {
		t.Fatalf("conflict not reported: %q %q", a.page.message, a.keys.labels[findAction])
	}
	press("\x1bg") // Alt+G
	if a.page.capture || a.page.message != "" || a.keys.labels[findAction] != "Alt+G" {
		t.Fatalf("bind failed: capture=%v msg=%q label=%q", a.page.capture, a.page.message, a.keys.labels[findAction])
	}
	data, err := os.ReadFile(a.settingsFile)
	if err != nil || !strings.Contains(string(data), "find:") || !strings.Contains(string(data), "Alt+G") {
		t.Fatalf("settings file %q %v", data, err)
	}
	press("\x7f") // Backspace restores the default
	if a.keys.labels[findAction] != "Alt+F" {
		t.Fatalf("reset didn't restore default: %q", a.keys.labels[findAction])
	}
	if _, action, bound := a.keys.lookup([]byte("\x1bf")); !bound || action != findAction {
		t.Fatal("default Alt+F shortcut missing after reset")
	}
	if _, action, bound := a.keys.lookup([]byte("\x1b[102;6u")); !bound || action != findAction {
		t.Fatal("fallback Ctrl+Shift+F shortcut missing after reset")
	}
}

func TestFindRescanKeepsPositionAndClamps(t *testing.T) {
	a := livePane(t, 30, 6, "one\r\ntwo needle\r\nthree needle\r\nfour")
	findSetup(t, a)
	a.openFind()
	a.typeIn([]byte("needle"))
	f := a.find
	if len(f.matches) != 2 || f.current != 0 {
		t.Fatalf("matches %+v current %d", f.matches, f.current)
	}
	a.typeIn([]byte("\r"))
	if f.current != 1 {
		t.Fatalf("current %d", f.current)
	}
	// Shrinking the query to a single row clamps the focused ordinal.
	a.typeIn([]byte("\x15"))
	a.typeIn([]byte("one"))
	if len(f.matches) != 1 || f.current != 0 {
		t.Fatalf("rescan %+v current %d", f.matches, f.current)
	}
	// Deleting everything removes matches without panicking.
	a.typeIn([]byte("\x15"))
	if f.query != "" || len(f.matches) != 0 || f.current != -1 {
		t.Fatalf("empty rescan %q %+v %d", f.query, f.matches, f.current)
	}
}

func TestFindCacheReusesHistoryAndResetsOnSplitReplay(t *testing.T) {
	a := findRingApp(t, 12, 4)
	tab := a.active
	var sb strings.Builder
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&sb, "L%02d needle\r\n", i)
	}
	sb.WriteString("prompt")
	if _, err := tab.vt.Write([]byte(sb.String())); err != nil {
		t.Fatal(err)
	}
	a.openFind()
	a.find.query = "needle"
	a.findUpdate(a.find, true)
	f := a.find
	if len(f.matches) != 15 || f.cache.base != 12 {
		t.Fatalf("initial matches=%d base=%d", len(f.matches), f.cache.base)
	}
	same := func() {
		t.Helper()
		want := findScanLines(tab)
		if len(f.cache.rows) != len(want) {
			t.Fatalf("rows len %d want %d", len(f.cache.rows), len(want))
		}
		for i := range want {
			if f.cache.rows[i] != want[i] {
				t.Fatalf("row %d = %q want %q", i, f.cache.rows[i], want[i])
			}
		}
	}
	// Append through the tab's output path: the full ring evicts one row.
	if err := tab.output([]byte("\r\nplain tail"), time.Now()); err != nil {
		t.Fatal(err)
	}
	f.stale = true
	a.findUpdate(f, false)
	same()
	// Append straight to the emulator: the scrollback sink tap still counts
	// the push and eviction while tracking is installed.
	if _, err := tab.vt.Write([]byte("\r\nL16 needle")); err != nil {
		t.Fatal(err)
	}
	f.stale = true
	a.findUpdate(f, false)
	same()
	oldRows := append([]string(nil), f.cache.rows...)
	oldHist := oldRows[:f.cache.base]
	if len(f.matches) < 12 {
		t.Fatalf("matches before replay %d", len(f.matches))
	}
	// Build a replay that keeps every sentinel row identical (first, middle,
	// tail) but removes the word from interior history rows. Only the clear
	// epoch tells the cache not to reuse the old snapshot.
	lines := make([]string, 16)
	lines[0] = "free line"
	for j := 0; j < 12; j++ {
		lines[j+1] = oldHist[j]
	}
	lines[13], lines[14], lines[15] = "screen a", "screen b", "screen c"
	for _, j := range []int{1, 2, 3, 4, 5, 7} {
		lines[j+1] = strings.ReplaceAll(lines[j+1], "needle", "xxxxxx")
	}
	replay := strings.Join(lines, "\r\n") + "\r\nprompt"
	if err := tab.output([]byte("\x1b[3"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := tab.output([]byte("J"+replay), time.Now()); err != nil {
		t.Fatal(err)
	}
	f.stale = true
	a.findUpdate(f, false)
	same()
	wantHist := findScanLines(tab)[:12]
	for _, j := range []int{0, 6, 8, 9, 10, 11} {
		if wantHist[j] != oldHist[j] {
			t.Fatalf("sentinel %d changed: %q -> %q", j, oldHist[j], wantHist[j])
		}
	}
	if len(f.matches) != 6 {
		t.Fatalf("replay kept %d matches, want 6", len(f.matches))
	}
	for _, m := range f.matches {
		if m.row >= 12 || !strings.Contains(wantHist[m.row], "needle") {
			t.Fatalf("stale match %+v", m)
		}
	}
}

func TestFindLiteralFoldMatchesRegexSimpleFold(t *testing.T) {
	for _, tc := range []struct{ query, text string }{
		{"σ", "ς Σ σ"},
		{"k", "K k \u212A"},
		{"s", "S s \u017F"},
		{"i", "i I \u0130"},
		{"straße", "STRASSE straße"},
	} {
		lit := findSpans(t, tc.query, tc.text, false, false)
		re := findSpans(t, tc.query, tc.text, false, true)
		if len(lit) != len(re) {
			t.Fatalf("%q in %q: literal %+v regex %+v", tc.query, tc.text, lit, re)
		}
		for i := range lit {
			if lit[i].start != re[i].start || lit[i].end != re[i].end {
				t.Fatalf("%q in %q: literal %+v regex %+v", tc.query, tc.text, lit, re)
			}
		}
	}
}

func TestFindShortcutWhileSelectionClearsItAndOpensBar(t *testing.T) {
	a := livePane(t, 40, 8, countedFindScreen())
	findSetup(t, a)
	a.repaint(t)
	a.pointer(pointer{code: 0, x: 3, y: a.screenY(2)})
	a.pointer(pointer{code: 32, x: 12, y: a.screenY(3)})
	if a.sel == nil || !a.sel.visible() {
		t.Fatal("selection did not start")
	}

	keys := parser{keys: a.settings.keys}
	keys.feed(a, []byte("\x1bf"))
	if a.find == nil {
		t.Fatal("Alt+F did not open find while a selection was visible")
	}
	if a.sel != nil {
		t.Fatal("find shortcut kept the old selection")
	}
	if len(a.active.out) != 0 {
		t.Fatalf("find shortcut leaked to the child: %d writes", len(a.active.out))
	}
	keys.feed(a, []byte("needle"))
	if a.find.query != "needle" || len(a.active.out) != 0 {
		t.Fatalf("query=%q child writes=%d", a.find.query, len(a.active.out))
	}
}

func TestFindASCIIFoldOnNonASCIIRows(t *testing.T) {
	// Rows full of status glyphs and wide text still fold ASCII queries in
	// their simple-folding orbits without losing byte or column offsets.
	text := "● ſuccess ✓ KELVIN \u212A 中文"
	got := findSpans(t, "success", text, false, false)
	if len(got) != 1 || got[0].start != 4 || got[0].end != 12 || got[0].col != 2 || got[0].width != 7 {
		t.Fatalf("folded non-ASCII row spans %+v", got)
	}
	got = findSpans(t, "k", text, false, false)
	if len(got) != 2 || got[0].col != 12 || got[1].col != 19 {
		t.Fatalf("folded orbit spans %+v", got)
	}
	got = findSpans(t, "中文", text, false, false)
	if len(got) != 1 || got[0].col != 21 || got[0].width != 4 {
		t.Fatalf("non-ASCII query spans %+v", got)
	}
}

func TestFindStepFromStaleEmptyScanShowsFirstMatch(t *testing.T) {
	a := livePane(t, 44, 6, "one\r\ntwo")
	findSetup(t, a)
	tab := a.active
	a.openFind()
	a.typeIn([]byte("needle"))
	f := a.find
	if len(f.matches) != 0 || f.current != -1 {
		t.Fatalf("initial matches=%d current=%d", len(f.matches), f.current)
	}
	if err := tab.output([]byte("\r\nneedle here"), time.Now()); err != nil {
		t.Fatal(err)
	}
	f.stale = true
	a.findStep(1)
	if len(f.matches) == 0 || f.current != 0 {
		t.Fatalf("stale step matches=%d current=%d", len(f.matches), f.current)
	}
}
