package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestInlineWorkingStatus(t *testing.T) {
	for _, glyph := range "✻✼❉❊✺✹✸✶✳" {
		lines := []string{"earlier", " \x1b[38;2;125;140;144m" + string(glyph) + " Thinking\x1b[0m", "  ", "  ⎋ Reviewing existing \x1b[94mcapture scripts\x1b[0m ", "prompt", "input"}
		view := packStatus(lines, 80)
		if view.removed != 2 || ansi.Strip(lines[1]) != " "+string(glyph)+" Thinking · Reviewing existing capture scripts" || !strings.Contains(lines[1], "\x1b[94m") {
			t.Fatalf("status %q", lines)
		}
		if !slices.Equal(lines[2:], []string{"prompt", "input", "", ""}) || view.visibleY(5) != 3 || view.sourceY(3) != 5 || view.sourceY(0) != 0 {
			t.Fatal("cursor or row displacement", view, lines)
		}
	}
}
func TestWorkingStatusAcrossDockPadding(t *testing.T) {
	lines := []string{"last tool", " ✳ Thinking"}
	for i := 0; i < 15; i++ {
		lines = append(lines, "\x1b[2m      \x1b[0m")
	}
	lines = append(lines, "  ⎋ Listing working directory for theme \x1b[95mfiles\x1b[0m", "", "composer", "input")
	original := slices.Clone(lines)
	s := packStatus(lines, 96)
	if s.removed != 16 || ansi.Strip(lines[1]) != " ✳ Thinking · Listing working directory for theme files" || !strings.Contains(lines[1], "\x1b[95m") {
		t.Fatalf("dock status: %q", lines)
	}
	if lines[3] != "composer" || s.sourceY(3) != 19 || s.visibleY(20) != 4 {
		t.Fatalf("dock mapping: %+v", s)
	}
	original[9] = "intervening tool output"
	if packStatus(original, 96).removed != 0 {
		t.Fatal("merged across nonblank row")
	}
}

func TestNarrowAndIdleStatus(t *testing.T) {
	const head = " ✶ Thinking · 1.2k · 23.6 toks/s"
	for _, width := range []int{10, 18, 29, 91} {
		lines := []string{head, "", "  Esc 正在核对当前会话的文件变更记录", "command"}
		status := packStatus(lines, width)
		label := ansi.Strip(lines[0])
		if status.removed != 2 || ansi.StringWidth(label) > width || lines[1] != "command" {
			t.Fatal(width, lines)
		}
		if width >= 18 && !strings.Contains(label, "正在") {
			t.Fatal("missing label", label)
		}
		if width == 91 && !strings.Contains(label, "toks/s") {
			t.Fatal("missing speed", label)
		}
	}
	lines := []string{"✻ Thinking", "  ⎋ Working…", "prompt"}
	packStatus(lines, 50)
	if ansi.Strip(lines[0]) != "✻ Thinking" || lines[1] != "prompt" {
		t.Fatal(lines)
	}
	for _, rows := range [][]string{
		{"Some Thinking", "", "⎋ Something"},
		{"✶ Thinking", "text in between", "⎋ Working…"},
		{"✶ Thinking", "", "a normal reply"},
		{" │ ✶ Thinking", " │ ⎋ Working…"},
	} {
		prior := slices.Clone(rows)
		if packStatus(rows, 80).removed != 0 || !slices.Equal(rows, prior) {
			t.Fatal("ordinary content rewritten", rows)
		}
	}
}
