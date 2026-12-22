package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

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
			d := packDock(lines, 112, rawCursor, 0)
			if !slices.Equal(lines[6:11], tail) || lines[3] != "• ▸ 4 条命令  #17  读取" || !blankRow(lines[4]) || blankRow(lines[5]) {
				t.Fatalf("progress or jobs jumped with %d rows of padding: %q", padding, lines)
			}
			if d.visibleY(rawCursor) != 10 || d.sourceY(10) != rawCursor || d.sourceY(3) != 3 {
				t.Fatalf("bad cursor mapping: %+v", d)
			}
		}
	}
}

func TestDockPreservesListsAndManualSpace(t *testing.T) {
	for _, group := range [][]string{
		{" Steering · 1", "   1. queued", "   └ Alt+↑ to edit"},
		{" TODO", "  ├─ build", "  └─────"},
		{" Subagents · 2 running", "  ⟳ test", "  ⟳ lint"},
	} {
		dock := append(slices.Clone(group), "", "  ⎋ 1,321 tokens · 7s", "status", "draft")
		for _, want := range []int{0, 3, 6, 99} {
			lines := append([]string{"result", "", "", "", ""}, dock...)
			lines = append(lines, "", "", "", "")
			layout := packDock(lines, 80, 11, want)
			start := 2 + min(want, 7)
			if !slices.Equal(lines[start:start+len(dock)], dock) || layout.room != 7 || layout.sourceY(start+6) != 11 || layout.visibleY(11) != start+6 {
				t.Fatalf("gap %d moved the wrong rows: %q %+v", want, lines, layout)
			}
			if start > 5 && layout.sourceY(5) != -1 {
				t.Fatal("forwarded virtual blank row")
			}
		}
	}
}

func TestDockPullThroughPulseAndQueue(t *testing.T) {
	lines := []string{"result", "", " ✳ Thinking · 101 tokens", "", "", "", " Steering · 1", " 1. note", " └ Alt+↑ to edit", "", "  ⎋ Checking files", "status", "", ""}
	layout := packDock(lines, 80, 12, 3)
	if !strings.Contains(ansi.Strip(lines[5]), "Thinking · 101 tokens · Checking files") || lines[7] != " 1. note" || lines[9] != "status" || layout.sourceY(7) != 7 || layout.sourceY(10) != 12 || layout.visibleY(12) != 10 {
		t.Fatal(lines, layout)
	}
}

func TestDockIgnoresContentAndProtectsEmptyEditor(t *testing.T) {
	for _, last := range []string{"Esc to exit", "│  ⎋ 42 tokens", "  output ⎋ 5 tokens", "• ▸ #2.1  ✓ read file"} {
		lines := []string{"text", "", "", "", last, "draft"}
		before := slices.Clone(lines)
		if d := packDock(lines, 90, 5, 3); d != (dockLayout{}) || !slices.Equal(before, lines) {
			t.Fatal(d, lines)
		}
	}
	lines := []string{"heading", "", "  ⎋ Waiting 2s", "status", "", "", ""}
	d := packDock(lines, 90, 5, 20)
	if d.room != 1 || d.visibleY(5) != 6 || lines[4] != "status" {
		t.Fatal(d, lines)
	}
}

func TestDockThinkingWithTodoAndBackgroundJob(t *testing.T) {
	lines := []string{"message", "", " ✳ Thinking · 101 tokens", "", "", "", " TODO", "  ├─ tests", "  └─────", "", "  ⎋ Checking files", "  └─ Preview", "status", "draft"}
	d := packDock(lines, 80, 13, 0)
	if !strings.Contains(ansi.Strip(lines[2]), "Thinking · 101 tokens · Checking files") || lines[3] != " TODO" || lines[6] != "  └─ Preview" || d.sourceY(4) != 7 || d.visibleY(13) != 8 {
		t.Fatal(lines, d)
	}
	for _, broken := range [][]string{{"TODO", "incomplete tree"}, {"Subagents · "}} {
		rows := append([]string{"✳ Thinking", ""}, broken...)
		rows = append(rows, "", "⎋ Checking files", "status")
		before := slices.Clone(rows)
		if got := packDock(rows, 80, len(rows)-1, 0); got != (dockLayout{}) || !slices.Equal(before, rows) {
			t.Fatal("swallowed unrecognized block", got, rows)
		}
	}
}

func TestDockWheelAndHistory(t *testing.T) {
	a, _ := selectionViewport(t, 0)
	tab := a.active
	tab.busy = true
	tab.dock.room = 5
	tick := func(code int) { a.pointer(pointer{code: code, x: 1, y: 3}) }
	tick(65)
	tick(65)
	if tab.dockGap != 5 || tab.scroll != 0 {
		t.Fatal(tab.dockGap, tab.scroll)
	}
	tick(64)
	if tab.dockGap != 2 || tab.scroll != 0 {
		t.Fatal(tab.dockGap, tab.scroll)
	}
	tick(64)
	tick(64)
	if tab.dockGap != 0 || tab.scroll != 3 {
		t.Fatal(tab.dockGap, tab.scroll)
	}
	tick(65)
	if tab.dockGap != 0 || tab.scroll != 0 {
		t.Fatal("overshot bottom")
	}
	tab.waiting = true
	tick(65)
	if tab.dockGap != 0 {
		t.Fatal("moved interactive prompt")
	}
}
