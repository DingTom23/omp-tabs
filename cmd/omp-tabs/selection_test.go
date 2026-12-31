package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestUnicodeSelection(t *testing.T) {
	rows := []string{"\x1b[1;33mA中文B\x1b[0m", "  Hello e\u0301!  ", "🦊 end"}
	// Both edges land in the second display cell of a wide character.
	s := &selection{lines: rows, start: location{2, 0}, end: location{1, 2}}
	want := "中文B\r\n  Hello e\u0301!\r\n🦊"
	if got := s.text(32); got != want {
		t.Fatalf("forward %q", got)
	}
	s.start, s.end = s.end, s.start
	if got := s.text(32); got != want {
		t.Fatalf("reverse %q", got)
	}
	if got := ansi.Strip(s.line(2, 32, true)); got != rows[2] {
		t.Fatal("broken highlight", got)
	}
	s.start = location{2, 0}
	s.end = location{3, 0}
	if got := s.text(32); got != "中文" {
		t.Fatal(got)
	}
	if got := ansi.Strip(s.line(0, 32, true)); got != "A中文B" {
		t.Fatal(got)
	}
}

func TestSelectionGestures(t *testing.T) {
	vt := cvt.NewEmulator(40, 3)
	defer vt.Close()
	front := &tab{vt: vt, modes: map[int]bool{}, out: make(chan []byte, 4), channel: filepath.Join(t.TempDir(), "1.close")}
	var copies []string
	a := &app{active: front, w: 40, h: 3, frames: []string{"▸ 2 条命令  #5  终端", "hello world", "second line"}, clipboard: func(s string) error { copies = append(copies, s); return nil }}
	drag := func(y int) {
		a.pointer(pointer{0, 1, y, false})
		a.pointer(pointer{32, 5, y, false})
		a.pointer(pointer{0, 5, y, true})
	}
	copyClick := func() {
		a.pointer(pointer{2, 3, 3, false})
		a.pointer(pointer{2, 3, 3, true})
	}
	copyClick()
	if len(copies) != 0 || len(front.out) != 0 {
		t.Fatal("right click without selection")
	}
	drag(3)
	a.frames[1] = "churn"
	copyClick()
	if len(copies) != 1 || copies[0] != "hello" || a.sel != nil {
		t.Fatal(copies)
	}
	drag(3)
	a.typeIn([]byte{3})
	if len(copies) != 2 || copies[1] != "churn" || len(front.out) != 0 {
		t.Fatal(copies)
	}
	a.typeIn([]byte{3})
	if string(<-front.out) != "\x03" {
		t.Fatal("intercepted plain Ctrl+C")
	}
	drag(2)
	if _, e := os.Stat(front.channel + ".fold"); !os.IsNotExist(e) {
		t.Fatal("drag toggled a fold")
	}
	a.typeIn([]byte{27})
	if a.sel != nil || len(front.out) != 0 {
		t.Fatal("Esc should dismiss selection")
	}
	a.pointer(pointer{0, 3, 2, false})
	a.pointer(pointer{0, 3, 2, true})
	if b, _ := os.ReadFile(front.channel + ".fold"); string(b) != "5" {
		t.Fatal("click on fold blocked")
	}
	drag(3)
	a.clipboard = func(string) error { return errors.New("busy") }
	copyClick()
	if !a.sel.showing() {
		t.Fatal("busy clipboard lost selection")
	}
	a.deselect()
	front.modes[1000] = true
	drag(3)
	if a.sel != nil || len(front.out) != 3 {
		t.Fatal("overlay input stolen")
	}
}

func selectionViewport(t *testing.T, scroll int) (*app, *string) {
	t.Helper()
	vt := cvt.NewEmulator(40, 5)
	t.Cleanup(func() { vt.Close() })
	vt.SetScrollbackSize(10)
	for i := 1; i <= 15; i++ {
		line := fmt.Sprintf("row %02d", i)
		if i < 15 {
			line += "\r\n"
		}
		if _, err := vt.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	frames := make([]string, 5)
	for i := range frames {
		frames[i] = fmt.Sprintf("row %02d", 11-scroll+i)
	}
	var copied string
	a := &app{w: 40, h: 5, active: &tab{vt: vt, scroll: scroll, modes: map[int]bool{}, out: make(chan []byte, 8)}, frames: frames, clipboard: func(text string) error { copied = text; return nil }}
	return a, &copied
}

func TestSelectionSpansScreensAndSurvivesOutput(t *testing.T) {
	a, copied := selectionViewport(t, 0)
	var p parser
	p.feed(a, []byte("\x1b[<0;6;6M\x1b[<32;1;2M\x1b[<64;1;2M\x1b[5~"))
	if a.sel.top != 4 || a.sel.end.y != 4 || a.sel.start.y != 14 {
		t.Fatal(a.sel)
	}
	// Wrap the entire ring while this range is pinned.
	if _, err := a.active.vt.Write([]byte(strings.Repeat("\r\nnew content", 30))); err != nil {
		t.Fatal(err)
	}
	p.feed(a, []byte("\x1b[<0;1;2m\x1b[<2;1;2M\x1b[<2;1;2m"))
	want := "row 05\r\nrow 06\r\nrow 07\r\nrow 08\r\nrow 09\r\nrow 10\r\nrow 11\r\nrow 12\r\nrow 13\r\nrow 14\r\nrow 15"
	if *copied != want || a.sel != nil || len(a.active.out) != 0 {
		t.Fatal(*copied)
	}
}

func TestSelectionCtrlCSplitFromCoalescedInput(t *testing.T) {
	vt := cvt.NewEmulator(40, 3)
	defer vt.Close()
	front := &tab{vt: vt, modes: map[int]bool{}, out: make(chan []byte, 8), channel: filepath.Join(t.TempDir(), "1.close")}
	var copies []string
	a := &app{active: front, w: 40, h: 3, frames: []string{"▸ 2 条命令  #5  终端", "hello world", "second line"}, clipboard: func(s string) error { copies = append(copies, s); return nil }}
	a.pointer(pointer{0, 1, 3, false})
	a.pointer(pointer{32, 5, 3, false})
	a.pointer(pointer{0, 5, 3, true})
	var p parser
	p.feed(a, []byte("\x03x"))
	if len(copies) != 1 || copies[0] != "hello" || a.sel != nil {
		t.Fatalf("copies=%q", copies)
	}
	if got := string(<-front.out); got != "x" {
		t.Fatalf("out=%q", got)
	}
}

func TestSelectionPinKeepsPressOriginAcrossOutput(t *testing.T) {
	a, _ := selectionViewport(t, 0)
	plain := func(i int) string { return strings.TrimRight(ansi.Strip(a.sel.lines[i]), " ") }
	// Press at the live bottom, before any drag motion froze the frame.
	a.pointer(pointer{0, 1, 2, false})
	// Output scrolls the top pane row into a full scrollback ring.
	if err := a.active.output([]byte("\r\nnewline"), time.Now()); err != nil {
		t.Fatal(err)
	}
	// First motion pins the frame; the press-time row 11 must appear once.
	a.pointer(pointer{32, 4, 4, false})
	s := a.sel
	if s == nil || !s.pinned {
		t.Fatal("selection did not pin", s)
	}
	if s.top != 9 || plain(s.top) != "row 11" || plain(s.top-1) != "row 10" {
		t.Fatalf("frame origin moved: top=%d rows=%q", s.top, s.lines)
	}
	if plain(s.start.y) != "row 11" {
		t.Fatalf("start row %d = %q", s.start.y, plain(s.start.y))
	}
	seen := map[string]int{}
	for i := 0; i < s.top+5; i++ {
		seen[plain(i)]++
	}
	for _, name := range []string{"row 11", "row 12", "row 13", "row 14", "row 15"} {
		if seen[name] != 1 {
			t.Fatalf("%s appears %d times in %q", name, seen[name], s.lines)
		}
	}
}

func TestSelectionFromHistoryToBottomAndBack(t *testing.T) {
	a, copied := selectionViewport(t, 10)
	a.pointer(pointer{0, 1, 2, false})
	a.pointer(pointer{32, 6, 6, false})
	a.pointer(pointer{65, 6, 6, false})
	a.typeIn([]byte("\x1b[6~"))
	a.typeIn([]byte("\x1b[6~"))
	a.typeIn([]byte("\x1b[6~"))
	if a.sel.top != 10 || a.sel.end.y != 14 || strings.TrimRight(a.sel.lines[14], " ") != "row 15" {
		t.Fatal(a.sel)
	}
	a.pointer(pointer{0, 6, 6, true})
	a.typeIn([]byte("\x1b[5~"))
	a.typeIn([]byte{3})
	if !strings.HasPrefix(*copied, "row 01\r\nrow 02") || !strings.HasSuffix(*copied, "row 11\r\nrow 12") || strings.Count(*copied, "\n") != 11 || a.active.scroll != 3 {
		t.Fatalf("range %q scroll=%d", *copied, a.active.scroll)
	}
}

// pannedSelection leaves a released selection moved up into history, so
// the pane shows rows 05-09 while the live view is at rows 11-15.
func pannedSelection(t *testing.T) (*app, *string, *parser, []string) {
	t.Helper()
	a, copied := selectionViewport(t, 0)
	a.total = a.w
	a.active.painted = true
	p := &parser{}
	p.feed(a, []byte("\x1b[<0;6;6M\x1b[<32;1;2M\x1b[<64;1;2M\x1b[5~\x1b[<0;1;2m"))
	rows := a.repaint(t)
	if !a.sel.showing() || rows[0] != "row 05" || rows[4] != "row 09" {
		t.Fatal("unexpected panned view", rows)
	}
	return a, copied, p, rows
}

func TestNewDragStartsOnPannedRows(t *testing.T) {
	a, copied, p, panned := pannedSelection(t)
	// Press on row 06. The pane stays on the rows that were pressed.
	p.feed(a, []byte("\x1b[<0;1;3M"))
	if rows := a.repaint(t); strings.Join(rows, "\n") != strings.Join(panned, "\n") {
		t.Fatal("pane left the pressed rows", rows)
	}
	// Drag to the top row and let it scroll one row further.
	p.feed(a, []byte("\x1b[<32;3;2M"))
	a.selectionTick(a.sel.next)
	p.feed(a, []byte("\x1b[<0;3;2m\x1b[<2;1;2M\x1b[<2;1;2m"))
	if *copied != "w 04\r\nrow 05\r\nr" {
		t.Fatalf("copied %q", *copied)
	}
}

func TestClickOnPannedRowsReachesFold(t *testing.T) {
	a, _, p, _ := pannedSelection(t)
	a.active.channel = filepath.Join(t.TempDir(), "1")
	a.sel.lines[5] = "• ▸ 3 commands  #6  Shell 3"
	a.repaint(t)
	p.feed(a, []byte("\x1b[<0;4;3M\x1b[<0;4;3m"))
	if b, err := os.ReadFile(a.active.channel + ".fold"); err != nil || string(b) != "6" || a.sel != nil {
		t.Fatal("click on a panned fold", string(b), err, a.sel)
	}
}

func TestSelectionAutoscrollDelayAndStop(t *testing.T) {
	a, _ := selectionViewport(t, 3)
	a.pointer(pointer{0, 1, 3, false})
	a.pointer(pointer{32, 6, 6, false})
	deadline := a.sel.next
	a.selectionTick(deadline.Add(-time.Millisecond))
	if a.sel.top != 7 {
		t.Fatal("moved too soon", a.sel)
	}
	a.selectionTick(deadline)
	if a.sel.top != 8 || a.sel.end.y != 12 {
		t.Fatal(a.sel)
	}
	a.pointer(pointer{32, 1, 1, false})
	a.selectionTick(a.sel.next)
	if a.sel.top != 7 || a.sel.end.y != 7 {
		t.Fatal(a.sel)
	}
	a.pointer(pointer{0, 1, 1, true})
	a.selectionTick(deadline.Add(time.Second))
	if a.sel.top != 7 {
		t.Fatal("moved after release")
	}
	a.typeIn([]byte{27})
	if a.sel != nil {
		t.Fatal("selection not cancelled")
	}
}

func TestSelectionPinnedWithMergedStatus(t *testing.T) {
	a, _ := selectionViewport(t, 0)
	a.frames = []string{"row 11", "✳ Thinking · Testing", "prompt", "", ""}
	a.pointer(pointer{0, 6, 4, false})
	a.pointer(pointer{32, 1, 2, false})
	a.typeIn([]byte("\x1b[5~"))
	if a.sel.top != 7 || a.sel.start.y != 12 || !strings.Contains(a.sel.text(40), "row 10\r\nrow 11\r\n✳ Thinking · Testing\r\nprompt") || strings.Contains(a.sel.text(40), "row 12") {
		t.Fatal(a.sel)
	}
}

func TestResolveOMP(t *testing.T) {
	d := t.TempDir()
	local := filepath.Join(d, ompName)
	if err := os.WriteFile(local, []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_TABS_OMP", "")
	if p, e := resolveOMP(d); e != nil || p != local {
		t.Fatal(p, e)
	}
	t.Setenv("OMP_TABS_OMP", "relative.exe")
	if _, e := resolveOMP(d); e == nil {
		t.Fatal("unexpected relative executable")
	}
	t.Setenv("OMP_TABS_OMP", local)
	if p, e := resolveOMP(t.TempDir()); e != nil || p != local {
		t.Fatal(p, e)
	}
}

func TestRightClickCopyKeepsPannedViewport(t *testing.T) {
	a, copied := selectionViewport(t, 10)
	// Drag-select starting at scroll=10 (rows 01..05), pan down to top=6 (rows 07..11),
	// release, then right-click copy.
	a.pointer(pointer{0, 1, 2, false})
	a.pointer(pointer{32, 6, 4, false})
	a.panSelection(6)
	a.pointer(pointer{0, 6, 4, true})
	a.pointer(pointer{2, 3, 3, false})
	a.pointer(pointer{2, 3, 3, true})
	if *copied == "" || a.sel != nil {
		t.Fatalf("copy failed: copied=%q sel=%+v", *copied, a.sel)
	}
	if a.active.scroll != 4 {
		t.Fatalf("right-click copy jumped viewport: scroll=%d, want 4", a.active.scroll)
	}
}

func TestSelectionPinClearsFoldViewAndStopsJump(t *testing.T) {
	a, copied := selectionViewport(t, 0)
	a.active.foldView = &foldAnchor{ref: "1", row: 0, index: 2}
	a.pointer(pointer{0, 1, 2, false})
	a.pointer(pointer{32, 6, 2, false})
	if a.active.foldView != nil {
		t.Fatalf("pinSelection did not clear foldView: %+v", a.active.foldView)
	}
	a.pointer(pointer{0, 6, 2, true})
	a.pointer(pointer{2, 3, 2, false})
	if *copied == "" || a.active.scroll != 0 {
		t.Fatalf("copy jumped with stale foldView: copied=%q scroll=%d", *copied, a.active.scroll)
	}
}

func TestRightClickCopyReanchorsAfterScrollbackDrift(t *testing.T) {
	a, copied := selectionViewport(t, 5)
	a.pointer(pointer{0, 1, 2, false})
	a.pointer(pointer{32, 6, 2, false})
	a.pointer(pointer{0, 6, 2, true})
	// Simulate unmatched replay drift pushing t.scroll upward behind the frozen selection.
	a.active.scroll = 10
	a.pointer(pointer{2, 3, 2, false})
	if *copied == "" || a.active.scroll != 5 {
		t.Fatalf("right-click copy did not re-anchor scroll: copied=%q scroll=%d want 5", *copied, a.active.scroll)
	}
}

func TestRightClickCopyAtLiveBottomStaysLive(t *testing.T) {
	a, copied := selectionViewport(t, 0)
	a.pointer(pointer{0, 1, 2, false})
	a.pointer(pointer{32, 6, 2, false})
	a.pointer(pointer{0, 6, 2, true})
	a.pointer(pointer{2, 3, 2, false})
	if *copied == "" || a.active.scroll != 0 {
		t.Fatalf("live bottom copy drifted scroll: copied=%q scroll=%d", *copied, a.active.scroll)
	}
}
