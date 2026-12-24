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
	if !strings.Contains(ansi.Strip(lines[2]), "Thinking · 101 tokens · Checking files") || lines[4] != " 1. note" || lines[6] != "status" || layout.sourceY(4) != 7 || layout.sourceY(6) != 11 || layout.visibleY(12) != 7 {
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
	if !strings.Contains(ansi.Strip(lines[2]), "Thinking · 101 tokens · Checking files") || lines[3] != " TODO" || lines[6] != "  └─ Preview" || d.sourceY(4) != 7 || d.visibleY(13) != 8 {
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
