package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestAgentClickAfterDockMoves(t *testing.T) {
	a := livePane(t, 90, 17, countedRows("old", 1, 26)+strings.Repeat("\r\n", 4)+
		" Subagents · 4 running     Alt+A\r\n  ├─ ⟳ Apple\r\n  │  └ read: apple.txt\r\n  └─ ⟳ Berry\r\n  … 2 more — expand\r\n\r\n  ⎋ 420 tokens · 7s\r\nstatus\r\ndraft")
	tab := a.active
	tab.busy = true
	lines := a.repaint(t)
	if tab.fill == 0 || tab.dock.shift == 0 {
		t.Fatal("test requires both shifts", lines)
	}
	for _, s := range []string{"Apple", "read:", "more — expand"} {
		find := func(row string) bool { return strings.Contains(row, s) }
		shown := slices.IndexFunc(lines, find)
		native := slices.IndexFunc(strings.Split(tab.vt.Render(), "\n"), find)
		for _, up := range []bool{false, true} {
			a.pointer(pointer{0, 5, shown + 2, up})
			if !up && len(tab.out) != 0 {
				t.Fatal("clicked before release")
			}
		}
		want := fmt.Sprintf("\x1b[<0;5;%dM\x1b[<0;5;%dm", native+1, native+1)
		if len(tab.out) != 1 || string(<-tab.out) != want {
			t.Fatal("wrong position", s, shown, native)
		}
	}
}

func TestAgentClickIgnoresStaleRowsAndDrags(t *testing.T) {
	a := livePane(t, 70, 6, " Subagents · 1 running\r\n  └─ ⟳ Apple\r\n\r\n  … 3 more — expand\r\nstatus\r\ndraft")
	a.repaint(t)
	down, up := pointer{0, 8, 3, false}, pointer{0, 8, 3, true}
	a.pointer(down)
	a.pointer(pointer{32, 11, 3, false})
	a.pointer(pointer{32, 8, 3, false})
	a.pointer(up)
	a.pointer(pointer{0, 6, 5, false})
	a.pointer(pointer{0, 6, 5, true})
	a.pointer(down)
	_, _ = a.active.vt.Write([]byte("\x1b[2;1H  └─ ⟳ Berry"))
	a.pointer(up) // changed in the emulator, but not yet painted
	a.repaint(t)
	a.pointer(down)
	_, _ = a.active.vt.Write([]byte("\x1b[2;1H  └─ ⟳ Apple"))
	a.repaint(t)
	a.pointer(up)
	if len(a.active.out) != 0 {
		t.Fatal("stale click or drag forwarded")
	}
}

func TestNativeDetailsWhileReadingHistory(t *testing.T) {
	for _, key := range []string{"\x0f", "\x1b[111;5u"} {
		a, _ := selectionViewport(t, 6)
		tab := a.active
		tab.foldView = &foldAnchor{ref: "1.1"}
		tab.detailFocus = "1.1"
		a.foldDown = tab
		a.typeIn([]byte(key))
		if tab.scroll != 6 || tab.foldView != nil || tab.detailFocus != "" || a.foldDown != nil {
			t.Fatal("Ctrl+O moved the viewport or left a stale fold target", key)
		}
		if len(tab.out) != 1 || string(<-tab.out) != "\x0f" {
			t.Fatal("Ctrl+O did not reach OMP", key)
		}
		a.typeIn([]byte("a"))
		if tab.scroll != 0 {
			t.Fatal("typing should still return to the composer")
		}
	}
}

func TestCtrlOReplayReleasesHoldQuickly(t *testing.T) {
	a := livePane(t, 40, 6, countedRows("line", 1, 150)+"prompt")
	tab := a.active
	tab.scroll = 20
	// Simulate Ctrl+O arming ctrlOReplay before OMP replays a shorter unmatched history.
	now := time.Now()
	tab.ctrlOReplay = now.Add(rebuildWait)
	if err := tab.output([]byte(replay+countedRows("wide", 1, 40)+"prompt"), now); err != nil {
		t.Fatal(err)
	}
	if !tab.rebuilding(now.Add(50 * time.Millisecond)) {
		t.Fatal("should still hold briefly while replay output may arrive")
	}
	if tab.rebuilding(now.Add(ctrlORebuildQuiet + time.Millisecond)) {
		t.Fatal("Ctrl+O replay held the view for 2s instead of releasing after quiet period")
	}
	if !tab.ctrlOReplay.IsZero() || !tab.rebuildAt.IsZero() {
		t.Fatal("rebuild timers were not cleared after releasing Ctrl+O hold")
	}
}

func TestDockFollowsTranscriptAcrossToolAndThinking(t *testing.T) {
	const work = "  ⎋ 55,722 tokens · 24m32s · Checking files"
	tail := []string{"  ├─ Starting preview", "  └─ Running tests", "", "status band", "draft"}
	for _, meter := range []string{work, "  ⎋ 等待响应 2s", "  Esc Waiting 12s", "  ⎋ Working…", "  ⎋ ≈222 tokens · 1m03s · 10s 无新数据 · Checking files", " ✳ Thinking · ≈55,722 tokens · 24m32s"} {
		for _, padding := range []int{0, 3, 28} {
			lines := []string{"正文", "", "", "• ▸ 4 条命令  #17  读取", ""}
			label := meter
			if strings.Contains(meter, "Thinking") {
				lines = append(lines, meter, "")
				label = "  ⎋ Checking files"
			}
			for range padding {
				lines = append(lines, "\x1b[0m     ")
			}
			lines = append(append(lines, label), tail...)
			rawCursor := len(lines) - 1
			d := packDock(lines, 112)
			if !slices.Equal(lines[6:11], tail) || lines[3] != "• ▸ 4 条命令  #17  读取" || !blankRow(lines[4]) || blankRow(lines[5]) {
				t.Fatalf("progress or jobs jumped with %d rows of padding: %q", padding, lines)
			}
			if d.visibleY(rawCursor) != 10 || d.sourceY(10) != rawCursor || d.sourceY(3) != 3 {
				t.Fatalf("bad cursor mapping: %+v", d)
			}
		}
	}
}

func TestDockMergesWhileBeaconReportsWorking(t *testing.T) {
	a := livePane(t, 80, 8, " ✻ Thinking\r\n\r\n  ⎋ Reviewing fixture files\r\nprompt\r\ndraft")
	tab := a.active
	lines := strings.Split(tab.vt.Render(), "\n")
	tab.busy, tab.working = false, false
	if d := tab.layoutDock(lines, 80); d.removed != 0 {
		t.Fatalf("idle tab merged status: %+v", d)
	}
	tab.working = true
	d := tab.layoutDock(lines, 80)
	if d.removed == 0 || ansi.Strip(lines[0]) != " ✻ Thinking · Reviewing fixture files" {
		t.Fatalf("working beacon did not merge status: %q %+v", lines, d)
	}
}

func TestDockPreservesLists(t *testing.T) {
	for _, group := range [][]string{
		{" Steering · 1", "   1. queued", "   └ Alt+↑ to edit"},
		{" TODO", "  ├─ build", "  └─────"},
		{" Subagents · 2 running", "  ⟳ test", "  ⟳ lint"},
	} {
		dock := append(slices.Clone(group), "", "  ⎋ 1,321 tokens · 7s", "status", "draft")
		lines := append([]string{"result", "", "", "", ""}, dock...)
		lines = append(lines, "", "", "", "")
		layout := packDock(lines, 80)
		if !slices.Equal(lines[2:2+len(dock)], dock) || layout.sourceY(8) != 11 || layout.visibleY(11) != 8 || !blankRow(lines[len(lines)-1]) {
			t.Fatalf("moved the wrong rows: %q %+v", lines, layout)
		}
		if fill := liveFill(lines, layout.visibleY(11), 99); fill != 7 {
			t.Fatal("blank rows left under the dock", fill)
		}
	}
}

func TestDockPullThroughPulseAndQueue(t *testing.T) {
	lines := []string{"result", "", " ✳ Thinking · 101 tokens", "", "", "", " Steering · 1", " 1. note", " └ Alt+↑ to edit", "", "  ⎋ Checking files", "status", "", ""}
	layout := packDock(lines, 80)
	if lines[2] != " Steering · 1" || lines[3] != " 1. note" || lines[4] != " └ Alt+↑ to edit" ||
		!strings.Contains(ansi.Strip(lines[5]), "Thinking · 101 tokens · Checking files") || lines[6] != "status" ||
		layout.sourceY(2) != 6 || layout.sourceY(4) != 8 || layout.sourceY(5) != 10 || layout.sourceY(6) != 11 || layout.visibleY(12) != 7 {
		t.Fatal(lines, layout)
	}
}

func TestDockIgnoresContentAndProtectsEmptyEditor(t *testing.T) {
	for _, last := range []string{"Esc to exit", "│  ⎋ 42 tokens", "  output ⎋ 5 tokens", "• ▸ #2.1  ✓ read file"} {
		lines := []string{"text", "", "", "", last, "draft"}
		before := slices.Clone(lines)
		if d := packDock(lines, 90); d != (dockLayout{}) || !slices.Equal(before, lines) {
			t.Fatal(d, lines)
		}
	}
	// The blank rows of an empty composer hold the cursor. Fill only below it.
	lines := []string{"heading", "", "  ⎋ Waiting 2s", "status", "", "", ""}
	d := packDock(lines, 90)
	if fill := liveFill(lines, d.visibleY(5), 20); fill != 1 || d.visibleY(5) != 5 || lines[3] != "status" {
		t.Fatal(d, fill, lines)
	}
}

func TestDockThinkingWithTodoAndBackgroundJob(t *testing.T) {
	lines := []string{"message", "", " ✳ Thinking · 101 tokens", "", "", "", " TODO", "  ├─ tests", "  └─────", "", "  ⎋ Checking files", "  └─ Preview", "status", "draft"}
	d := packDock(lines, 80)
	// The TODO tree stays above the joined status row in both phases.
	if lines[2] != " TODO" || lines[3] != "  ├─ tests" || lines[4] != "  └─────" ||
		!strings.Contains(ansi.Strip(lines[5]), "Thinking · 101 tokens · Checking files") ||
		lines[6] != "  └─ Preview" || lines[7] != "status" || lines[8] != "draft" ||
		d.sourceY(2) != 6 || d.sourceY(4) != 8 || d.sourceY(5) != 10 || d.visibleY(13) != 8 {
		t.Fatal(lines, d)
	}
	for _, broken := range [][]string{{"TODO", "incomplete tree"}, {"Subagents · "}} {
		rows := append([]string{"✳ Thinking", ""}, broken...)
		rows = append(rows, "", "⎋ Checking files", "status")
		before := slices.Clone(rows)
		if got := packDock(rows, 80); got != (dockLayout{}) || !slices.Equal(before, rows) {
			t.Fatal("swallowed unrecognized block", got, rows)
		}
	}
}

func TestDockWheelAndHistory(t *testing.T) {
	a, _ := selectionViewport(t, 0)
	tab := a.active
	tab.busy = true
	tick := func(code int) { a.pointer(pointer{code: code, x: 1, y: 3}) }
	tick(65)
	tick(65)
	if tab.scroll != 0 {
		t.Fatal("scrolled past the bottom", tab.scroll)
	}
	tick(64)
	if tab.scroll != 3 {
		t.Fatal("first upward tick did not reach history", tab.scroll)
	}
	tick(65)
	tick(65)
	if tab.scroll != 0 {
		t.Fatal("overshot bottom", tab.scroll)
	}
}

func TestPinEditorToBottomAnchorsShortSessionsAndMapsCoordinates(t *testing.T) {
	w, h := 120, 40
	rule := strings.Repeat("─", w)

	// 1. Idle short session: OMP logo at top, editor at rows 10..13 -> pinned to rows 36..39.
	lines := make([]string, h)
	lines[1] = "omp v19.9.2"
	lines[5] = "Tip: Say workflowz"
	lines[10] = rule
	lines[11] = "> hello"
	lines[12] = rule
	lines[13] = " D:\\Home  max"

	var d dockLayout
	d.pinEditorToBottom(lines, w, 0)
	if d.pinStart != 10 || d.pinShift != 26 || !d.active() {
		t.Fatalf("unexpected pin layout: %+v", d)
	}
	if lines[1] != "omp v19.9.2" || lines[5] != "Tip: Say workflowz" {
		t.Fatalf("top content disturbed: %q / %q", lines[1], lines[5])
	}
	for y := 10; y < 36; y++ {
		if lines[y] != "" {
			t.Fatalf("expected blank gap at row %d, got %q", y, lines[y])
		}
	}
	if lines[36] != rule || lines[37] != "> hello" || lines[38] != rule || lines[39] != " D:\\Home  max" {
		t.Fatalf("editor rows not pinned at bottom: %q", lines[36:])
	}
	// Coordinate roundtrip: transcript, gap (-1), and pinned editor.
	if d.visibleY(5) != 5 || d.sourceY(5) != 5 {
		t.Fatalf("transcript mapping broken: vis=%d src=%d", d.visibleY(5), d.sourceY(5))
	}
	if d.visibleY(11) != 37 || d.sourceY(37) != 11 {
		t.Fatalf("editor mapping broken: vis=%d src=%d", d.visibleY(11), d.sourceY(37))
	}
	if got := d.sourceY(20); got != -1 {
		t.Fatalf("blank gap row should map to -1, got %d", got)
	}

	// 2. Active working dock above the editor moves down together as one unit
	//    (both standalone workLine and packDock-merged Thinking + TODO + Editor).
	workLines := make([]string, h)
	workLines[2] = "User question"
	workLines[6] = "  ⎋ 42 tokens · Reading files"
	workLines[8] = rule
	workLines[9] = "> "
	workLines[10] = rule
	workLines[11] = " D:\\Home  max"
	var wd dockLayout
	wd.pinEditorToBottom(workLines, w, 0)
	if wd.pinStart != 6 || wd.pinShift != 28 {
		t.Fatalf("working dock did not move with editor: %+v", wd)
	}
	if workLines[34] != "  ⎋ 42 tokens · Reading files" || workLines[37] != "> " {
		t.Fatalf("working dock rows misplaced: %q", workLines[34:])
	}

	// 2b. packDock + pinEditorToBottom combined keeps Thinking + editor attached
	//     and maintains exact visibleY / sourceY roundtrip.
	combo := make([]string, h)
	combo[2] = "User question"
	combo[6] = " ✳ Thinking · 42 tokens"
	combo[8] = "  ⎋ Reading files"
	combo[10] = rule
	combo[11] = "> "
	combo[12] = rule
	combo[13] = " D:\\Home  max"
	cd := packDock(combo, w)
	cd.pinEditorToBottom(combo, w, 0)
	if cd.pinShift <= 0 || !strings.Contains(ansi.Strip(combo[34]), "Thinking · 42 tokens · Reading files") || combo[37] != "> " {
		t.Fatalf("packDock + pinEditorToBottom misplaced rows: %+v %q", cd, combo[33:])
	}
	if cd.visibleY(11) != 37 || cd.sourceY(37) != 11 {
		t.Fatalf("combined cursor/mouse mapping broken: vis=%d src=%d", cd.visibleY(11), cd.sourceY(37))
	}

	// 3. Single stray divider (without matching top/bottom editor rules) is untouched.
	stray := make([]string, h)
	stray[4] = "Heading"
	stray[5] = rule
	stray[6] = "Body text"
	var sd dockLayout
	sd.pinEditorToBottom(stray, w, 0)
	if sd.active() || stray[5] != rule {
		t.Fatalf("stray divider was mistakenly moved: %+v", sd)
	}
}

func TestPaintPinsPromptEditorInPetAndOffModes(t *testing.T) {
	w, h := 140, 40
	rule := strings.Repeat("─", w)
	for _, mode := range []string{girlModePet, girlModeOff} {
		vt := cvt.NewEmulator(w, h)
		_, _ = vt.Write([]byte("\x1b[2;1Homp v19.9.2\x1b[5;1HTip: hello\x1b[11;1H" + rule + "\x1b[12;1H> \x1b[13;1H" + rule + "\x1b[14;1H D:\\Home  max\x1b[12;3H"))
		tb := &tab{vt: vt, painted: true, ready: true, label: label{number: 1, name: "One"}}
		a := &app{w: w, h: h, total: w, fullH: h + 1, active: tb, tabs: []*tab{tb}, dirty: true, girl: newGirlStage(mode)}
		a.settings, _ = parseSettings(nil)
		_ = capturePaint(t, a)
		if tb.dock.pinShift != 26 {
			t.Fatalf("mode=%s: pinShift = %d, want 26", mode, tb.dock.pinShift)
		}
		if !strings.Contains(ansi.Strip(a.frames[37]), "> ") {
			t.Fatalf("mode=%s: prompt row not pinned to row 37: %q", mode, ansi.Strip(a.frames[37]))
		}
		if !strings.Contains(ansi.Strip(a.frames[4]), "Tip: hello") {
			t.Fatalf("mode=%s: top Tip row overwritten: %q", mode, ansi.Strip(a.frames[4]))
		}
		if wantRow := a.screenY(37); a.cursorRow != wantRow {
			t.Fatalf("mode=%s: cursorRow = %d, want %d", mode, a.cursorRow, wantRow)
		}
	}
}
