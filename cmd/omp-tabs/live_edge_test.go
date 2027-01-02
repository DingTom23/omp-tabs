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

// A pane whose paint output is discarded, so tests can inspect its frames.
func livePane(t *testing.T, w, h int, screen string) *app {
	t.Helper()
	vt := cvt.NewEmulator(w, h)
	t.Cleanup(func() { vt.Close() })
	vt.SetScrollbackSize(200)
	if _, err := vt.Write([]byte(screen)); err != nil {
		t.Fatal(err)
	}
	front := &tab{vt: vt, channel: filepath.Join(t.TempDir(), "1"), modes: map[int]bool{}, out: make(chan []byte, 8), painted: true, attached: true}
	return &app{w: w, h: h, total: w, active: front, tabs: []*tab{front}}
}

func (a *app) repaint(t *testing.T) []string {
	t.Helper()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = null
	defer func() { os.Stdout = stdout; null.Close() }()
	a.dirty = true
	a.paint()
	rows := make([]string, len(a.frames))
	for i, f := range a.frames {
		rows[i] = strings.TrimRight(ansi.Strip(f), " ")
	}
	return rows
}

func countedRows(prefix string, from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		fmt.Fprintf(&b, "%s %02d\r\n", prefix, i)
	}
	return b.String()
}

func TestLiveEdgeKeepsDockOnBottomRow(t *testing.T) {
	// OMP pads above its working dock after a collapse. History exists above.
	a := livePane(t, 40, 14, countedRows("hist", 1, 25)+strings.Repeat("\r\n", 5)+
		"  ⎋ 1,321 tokens · 7s\r\nstatus\r\n╭ draft\r\n╰ box\x1b[13;3H")
	tab := a.active
	tab.busy = true
	want := []string{"hist 17", "hist 18", "hist 19", "hist 20", "hist 21", "hist 22", "hist 23", "hist 24", "hist 25", "", "  ⎋ 1,321 tokens · 7s", "status", "╭ draft", "╰ box"}
	check := func(when string, rows []string) {
		t.Helper()
		if strings.Join(rows, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%s:\n%s", when, strings.Join(rows, "\n"))
		}
	}
	check("working", a.repaint(t))
	if pos := tab.dock.visibleY(tab.vt.CursorPosition().Y) + tab.fill; pos != 12 {
		t.Fatal("cursor left the composer", pos)
	}
	// Wheel ticks below the live edge have nothing to reveal.
	a.pointer(pointer{code: 65, x: 1, y: 5})
	a.pointer(pointer{code: 65, x: 1, y: 5})
	check("after scrolling down at the bottom", a.repaint(t))
	a.pointer(pointer{code: 64, x: 1, y: 5})
	if rows := a.repaint(t); tab.scroll != 3 || rows[0] != "hist 14" || rows[13] != "  ⎋ 1,321 tokens · 7s" {
		t.Fatal("first upward tick did not scroll the transcript", tab.scroll, rows)
	}
	a.pointer(pointer{code: 65, x: 1, y: 5})
	check("back at the bottom", a.repaint(t))
}

func TestLiveEdgeFillsBelowIdleComposer(t *testing.T) {
	// When idle, OMP puts its composer right under a shrunken transcript.
	// History holds rows 01-11. The rest of the screen was rewritten.
	a := livePane(t, 40, 10, countedRows("hist", 1, 20)+"\x1b[H\x1b[J"+"hist 21\r\nreply\r\n\r\n╭ status\r\n╰ draft\x1b[5;3H")
	rows := a.repaint(t)
	if a.active.fill != 5 || rows[4] != "hist 11" || rows[5] != "hist 21" || rows[9] != "╰ draft" {
		t.Fatalf("fill %d:\n%s", a.active.fill, strings.Join(rows, "\n"))
	}
	// Without history the composer stays under the content, as in a terminal.
	short := livePane(t, 40, 10, "banner\r\n\r\n╭ status\r\n╰ draft\x1b[4;3H")
	if rows := short.repaint(t); short.active.fill != 0 || rows[0] != "banner" || rows[3] != "╰ draft" {
		t.Fatal("moved a short transcript", rows)
	}
}

func TestReadingPositionSurvivesLiveRows(t *testing.T) {
	a := livePane(t, 40, 10, countedRows("hist", 1, 30)+"\x1b[H\x1b[J"+"hist 31\r\n\r\n╭ status\r\n╰ draft\x1b[4;3H")
	tab := a.active
	a.repaint(t)
	a.scrollBy(4)
	before := a.repaint(t)
	// New output fills the blank rows below the composer without scrolling.
	tab.vt.Write([]byte("\x1b[2;1H\x1b[J" + "line A\r\nline B\r\n\r\n╭ status\r\n╰ draft\x1b[6;3H"))
	if after := a.repaint(t); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatalf("view moved while reading:\n%s\n--\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
}

// Output reaches a tab the way the main loop delivers it.
func feed(t *testing.T, tab *tab, chunks ...string) {
	t.Helper()
	for _, chunk := range chunks {
		if err := tab.output([]byte(chunk), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadingPositionSurvivesFullRing(t *testing.T) {
	// The 200-row ring is full, so each new row evicts an old one and the
	// history length never changes.
	a := livePane(t, 40, 6, countedRows("line", 1, 300))
	tab := a.active
	a.repaint(t)
	a.scrollBy(50)
	before := a.repaint(t)
	for _, chunk := range []string{countedRows("more", 1, 10), "\r\n\r\n\r\n", countedRows("more", 11, 40)} {
		feed(t, tab, chunk)
		if after := a.repaint(t); strings.Join(after, "\n") != strings.Join(before, "\n") {
			t.Fatalf("view moved while reading:\n%s\n--\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
		}
	}
}

// OMP replays its transcript by clearing the screen and the history, then
// printing every row again. A long replay takes several reads.
const replay = "\x1b[H\x1b[2J\x1b[3J"

func TestReadingPositionSurvivesReplay(t *testing.T) {
	for _, rows := range []int{150, 300} { // the transcript fits the ring, or overflows it
		a := livePane(t, 40, 6, countedRows("line", 1, rows)+"prompt")
		tab := a.active
		a.repaint(t)
		a.scrollBy(20)
		before := a.repaint(t)
		check := func(when string) {
			t.Helper()
			if after := a.repaint(t); strings.Join(after, "\n") != strings.Join(before, "\n") {
				t.Fatalf("%d rows, %s:\n%s\n--\n%s", rows, when, strings.Join(before, "\n"), strings.Join(after, "\n"))
			}
		}
		// The first read brings back fewer rows than the user scrolled
		// through. The pane waits for the rest.
		feed(t, tab, replay+countedRows("line", 1, 10))
		check("after the first read")
		feed(t, tab, countedRows("line", 11, rows/2))
		a.repaint(t)
		feed(t, tab, countedRows("line", rows/2+1, rows)+"prompt")
		check("after the replay")
		if tab.rebuild != nil || tab.scroll != 20 {
			t.Fatal("replay still holds the view", tab.scroll)
		}
		feed(t, tab, "\r\n"+countedRows("new", 1, 5)+"prompt")
		check("after new output")
	}
}

func TestReplayMovesViewOnlyByNewRows(t *testing.T) {
	a := livePane(t, 40, 6, countedRows("line", 1, 150)+"prompt")
	tab := a.active
	tab.scroll = 20
	// In one read, the transcript comes back with three more rows.
	feed(t, tab, replay+countedRows("line", 1, 150)+countedRows("new", 1, 3)+"prompt")
	if tab.scroll != 23 || tab.rebuild != nil {
		t.Fatal("whole replay", tab.scroll)
	}
	// Rewrapped for another width, the old rows never come back. The view
	// keeps its distance from the bottom, then follows output again.
	now := time.Now()
	if err := tab.output([]byte(replay+countedRows("wide", 1, 100)+"prompt"), now); err != nil {
		t.Fatal(err)
	}
	if tab.scroll != 23 || tab.rebuild == nil {
		t.Fatal("rewrapped replay", tab.scroll)
	}
	if err := tab.output([]byte("\r\n"+countedRows("new", 4, 8)+"prompt"), now.Add(rebuildWait+time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if tab.scroll != 29 || tab.rebuild != nil {
		t.Fatal("output after an unmatched replay", tab.scroll)
	}
}

func TestMouseReportsFollowScrolledRows(t *testing.T) {
	// OMP's click-to-focus setting reports the mouse below the transcript.
	a := livePane(t, 40, 6, countedRows("hist", 1, 20)+"menu A\r\nmenu B\r\nmenu C\r\nmenu D\r\nmenu E\r\nmenu F")
	tab := a.active
	tab.modes[1000] = true
	a.repaint(t)
	a.typeIn([]byte("\x1b[5~"))
	if rows := a.repaint(t); tab.scroll != 4 || rows[3] != "hist 20" || rows[4] != "menu A" {
		t.Fatal("unexpected view", tab.scroll, rows)
	}
	sent := func() string {
		var b strings.Builder
		for len(tab.out) > 0 {
			b.Write(<-tab.out)
		}
		return b.String()
	}
	a.pointer(pointer{0, 3, 6, false})
	a.pointer(pointer{0, 3, 6, true})
	if got := sent(); got != "\x1b[<0;3;1M\x1b[<0;3;1m" {
		t.Fatalf("click on menu A reached OMP as %q", got)
	}
	// A row painted from history has no place on OMP's screen.
	a.pointer(pointer{0, 3, 3, false})
	a.pointer(pointer{0, 3, 3, true})
	if got := sent(); got != "" {
		t.Fatalf("click on history reached OMP as %q", got)
	}
}

func TestSelectionAcrossFilledRows(t *testing.T) {
	a := livePane(t, 40, 10, countedRows("hist", 1, 20)+"\x1b[H\x1b[J"+"hist 21\r\n\r\n╭ status\r\n╰ draft\x1b[4;3H")
	frames := a.repaint(t)
	a.sel = &selection{lines: append([]string(nil), a.frames...), start: location{0, 0}, end: location{5, 1}}
	a.pinSelection()
	s := a.sel
	plain := func(i int) string { return strings.TrimRight(ansi.Strip(s.lines[i]), " ") }
	if s.top != 5 || plain(s.top-1) != "hist 05" || plain(s.top) != frames[0] || frames[0] != "hist 06" || len(s.lines) != s.top+a.h || s.start.y != 5 {
		t.Fatal("selection rows do not continue the painted frame", s.top, len(s.lines))
	}
}

// A transcript with two folded groups: one followed by a reply, and the
// last item right above the idle composer.
const groupScreen = "• ▸ 2 commands  #1  Read 2\r\n\r\nReply text.\r\n\r\n• ▸ 3 commands  #2  Shell 3\r\n\r\n╭─ status\r\n│ draft\r\n╰─"

func groupPane(t *testing.T) *app {
	t.Helper()
	a := livePane(t, 40, 12, countedRows("older", 1, 19)+groupScreen+"\x1b[11;3H")
	if rows := a.repaint(t); a.active.fill != 0 || rows[3] != "• ▸ 2 commands  #1  Read 2" || rows[7] != "• ▸ 3 commands  #2  Shell 3" {
		t.Fatal("unexpected fixture", rows)
	}
	return a
}

// OMP rewrites from the changed row down. Rows past the bottom scroll off.
// The cursor returns to the composer's draft row.
func rerender(tab *tab, row int, body string, cursor int) {
	tab.vt.Write([]byte(fmt.Sprintf("\x1b[%d;1H\x1b[J%s\x1b[%d;3H", row+1, body, cursor+1)))
}

func TestOpeningEarlierGroupLiftsAtBottom(t *testing.T) {
	a := groupPane(t)
	tab := a.active
	a.sendFold(tab, "1")
	if tab.foldView == nil || tab.foldView.row != 0 {
		t.Fatal("did not follow the bottom", tab.foldView)
	}
	rerender(tab, 3, "• ▾ 2 commands  #1  Read 2\r\n  ▸ #1.1  ✓ read  a.txt\r\n  ▸ #1.2  ✓ read  b.txt\r\n\r\nReply text.\r\n\r\n• ▸ 3 commands  #2  Shell 3\r\n\r\n╭─ status\r\n│ draft\r\n╰─", 10)
	rows := a.repaint(t)
	if tab.scroll != 0 || tab.foldView != nil || rows[1] != "• ▾ 2 commands  #1  Read 2" || rows[2] != "  ▸ #1.1  ✓ read  a.txt" || rows[11] != "╰─" {
		t.Fatalf("rows above the group did not rise (scroll %d):\n%s", tab.scroll, strings.Join(rows, "\n"))
	}
	// Closing it lowers the transcript again, filled from history.
	a.sendFold(tab, "1")
	rerender(tab, 1, "• ▸ 2 commands  #1  Read 2\r\n\r\nReply text.\r\n\r\n• ▸ 3 commands  #2  Shell 3\r\n\r\n╭─ status\r\n│ draft\r\n╰─", 8)
	if rows := a.repaint(t); tab.scroll != 0 || tab.foldView != nil || rows[3] != "• ▸ 2 commands  #1  Read 2" || rows[11] != "╰─" {
		t.Fatalf("collapse did not settle at the bottom (scroll %d):\n%s", tab.scroll, strings.Join(rows, "\n"))
	}
}

func TestOpeningInHistoryKeepsHeading(t *testing.T) {
	a := groupPane(t)
	tab := a.active
	a.scrollBy(2)
	a.repaint(t)
	a.sendFold(tab, "1")
	if tab.foldView == nil || tab.foldView.row != 5 {
		t.Fatal("did not pin the heading", tab.foldView)
	}
	rerender(tab, 3, "• ▾ 2 commands  #1  Read 2\r\n  ▸ #1.1  ✓ read  a.txt\r\n  ▸ #1.2  ✓ read  b.txt\r\n\r\nReply text.\r\n\r\n• ▸ 3 commands  #2  Shell 3\r\n\r\n╭─ status\r\n│ draft\r\n╰─", 10)
	rows := a.repaint(t)
	if rows[5] != "• ▾ 2 commands  #1  Read 2" || rows[6] != "  ▸ #1.1  ✓ read  a.txt" || tab.scroll != 4 {
		t.Fatalf("heading moved (scroll %d):\n%s", tab.scroll, strings.Join(rows, "\n"))
	}
}

func TestOpeningLastGroupFollowsBottom(t *testing.T) {
	a := groupPane(t)
	tab := a.active
	a.sendFold(tab, "2")
	if tab.foldView == nil || tab.foldView.row != 0 {
		t.Fatal("last item should follow the bottom", tab.foldView)
	}
	rerender(tab, 7, "• ▾ 3 commands  #2  Shell 3\r\n  ▸ #2.1  ✓ bash  a\r\n  ▸ #2.2  ✓ bash  b\r\n  ▸ #2.3  ✓ bash  c\r\n\r\n╭─ status\r\n│ draft\r\n╰─", 10)
	rows := a.repaint(t)
	if tab.scroll != 0 || tab.foldView != nil || rows[4] != "• ▾ 3 commands  #2  Shell 3" || rows[11] != "╰─" {
		t.Fatalf("did not rise with the dock (scroll %d):\n%s", tab.scroll, strings.Join(rows, "\n"))
	}
	// Closing it drops the transcript back down, filled from history.
	a.sendFold(tab, "2")
	if tab.foldView != nil {
		t.Fatal("pinned a collapse at the live edge")
	}
	rerender(tab, 4, "• ▸ 3 commands  #2  Shell 3\r\n\r\n╭─ status\r\n│ draft\r\n╰─", 7)
	if rows := a.repaint(t); tab.fill != 3 || rows[7] != "• ▸ 3 commands  #2  Shell 3" || rows[11] != "╰─" {
		t.Fatalf("collapse left the dock floating (fill %d):\n%s", tab.fill, strings.Join(rows, "\n"))
	}
}

func TestOpeningTallLastGroupStopsAtHeading(t *testing.T) {
	a := groupPane(t)
	tab := a.active
	a.sendFold(tab, "2")
	var body strings.Builder
	body.WriteString("• ▾ 3 commands  #2  Shell 3\r\n")
	for i := 1; i <= 15; i++ {
		fmt.Fprintf(&body, "  ▸ #2.%d  ✓ bash  step %d\r\n", i, i)
	}
	body.WriteString("\r\n╭─ status\r\n│ draft\r\n╰─")
	rerender(tab, 7, body.String(), 10)
	rows := a.repaint(t)
	if rows[0] != "• ▾ 3 commands  #2  Shell 3" || tab.scroll == 0 || tab.foldView == nil {
		t.Fatalf("heading scrolled away (scroll %d):\n%s", tab.scroll, strings.Join(rows, "\n"))
	}
}

func TestOpeningAnchorExpires(t *testing.T) {
	a := groupPane(t)
	tab := a.active
	a.sendFold(tab, "1")
	tab.foldView.opening = time.Now().Add(-time.Millisecond)
	if a.repaint(t); tab.foldView != nil || tab.scroll != 0 {
		t.Fatal("an unanswered click kept the pane pinned")
	}
}

func TestOpeningCommandInsideGroup(t *testing.T) {
	const screen = "• ▾ 2 commands  #1  Read 2\r\n    ▸ #1.1  ✓ read  a.txt\r\n    ▸ #1.2  ✓ read  b.txt\r\n\r\nReply text.\r\n\r\n" +
		"• ▾ 2 commands  #2  Shell 2\r\n    ▸ #2.1  ✓ bash  a\r\n    ▸ #2.2  ✓ bash  b\r\n\r\n╭─ status\r\n│ draft\r\n╰─"
	a := livePane(t, 40, 13, countedRows("older", 1, 9)+screen+"\x1b[12;3H")
	tab := a.active
	if rows := a.repaint(t); rows[1] != "    ▸ #1.1  ✓ read  a.txt" || rows[7] != "    ▸ #2.1  ✓ bash  a" {
		t.Fatal("unexpected fixture", rows)
	}
	// At the bottom, a command in any group lifts the rows above it.
	for _, ref := range []string{"2.1", "1.1"} {
		a.sendFold(tab, ref)
		if tab.foldView == nil || tab.foldView.row != 0 || tab.foldView.reveal {
			t.Fatal("command should follow the bottom", ref, tab.foldView)
		}
	}
	// In history it stays on its row while the detail opens below it.
	a.scrollBy(1)
	a.repaint(t)
	a.sendFold(tab, "1.1")
	if tab.foldView == nil || tab.foldView.row != 2 || !tab.foldView.reveal {
		t.Fatal("command in history should keep its row", tab.foldView)
	}
}

func TestOpeningInHistoryShowsWhatOpened(t *testing.T) {
	a := groupPane(t)
	tab := a.active
	a.scrollBy(2)
	if rows := a.repaint(t); rows[5] != "• ▸ 2 commands  #1  Read 2" {
		t.Fatal("unexpected history view", rows)
	}
	a.sendFold(tab, "1")
	var body strings.Builder
	body.WriteString("• ▾ 2 commands  #1  Read 2\r\n")
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&body, "  ▸ #1.%d  ✓ read  file %d\r\n", i, i)
	}
	body.WriteString("\r\nReply text.\r\n\r\n• ▸ 3 commands  #2  Shell 3\r\n\r\n╭─ status\r\n│ draft\r\n╰─")
	rerender(tab, 3, body.String(), 10)
	// The heading rises three rows so the last command is on the bottom row.
	rows := a.repaint(t)
	if rows[2] != "• ▾ 2 commands  #1  Read 2" || rows[11] != "  ▸ #1.9  ✓ read  file 9" {
		t.Fatalf("opened rows hidden below the pane (scroll %d):\n%s", tab.scroll, strings.Join(rows, "\n"))
	}
}
