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

func TestWorkingStatusWithSteeringQueue(t *testing.T) {
	queue := []string{
		" \x1b[90mSteering · 3\x1b[m",
		"   1. 第一条消息",
		"   2. 调整 \x1b[94m配置\x1b[m",
		"   3. keep these lines",
		"   └ Alt+↑ to edit",
	}
	rows := []string{"reply", " ✳ Thinking", "", "", "", "", "", "", ""}
	start := len(rows)
	rows = append(rows, queue...)
	rows = append(rows, "", "  ⎋ Choosing a research \x1b[93mdirection\x1b[m", "", "composer", "input")
	before := slices.Clone(rows)
	s := packStatus(rows, 96)
	if s.removed != 9 || !strings.Contains(ansi.Strip(rows[6]), "Thinking · Choosing a research direction") || !strings.Contains(rows[6], "\x1b[93m") {
		t.Fatalf("progress %q, layout %+v", rows, s)
	}
	if !slices.Equal(rows[1:6], queue) || rows[7] != "" || rows[8] != "composer" || rows[9] != "input" {
		t.Fatal("changed queue or input", rows)
	}
	// The queue stays above the joined status row, exactly as it sits above
	// the dock's working row when no thinking pulse is present.
	for y, want := range []int{0, start, start + 1, start + 2, start + 3, start + 4, 15, 16, 17, 18} {
		if s.sourceY(y) != want || s.visibleY(want) != y || (y != 6 && rows[y] != before[want]) {
			t.Fatalf("row %d should map to %d: %+v", y, want, s)
		}
	}
}

func TestMultipleQueueGroupsAndWorkingHint(t *testing.T) {
	for _, queue := range [][]string{
		{" Steering · 1", "   1. ⎋ not a status", "   └ Alt+↑ to edit"},
		{" After yield · 1", "   1. next", "   └ ⌥↑ to edit"},
		{" Steering · 1", "   1. first", " After yield · 2", "   1. second", "   2. third", "   └ Alt+↑ to edit"},
		{" Steering · 1", "   1. shortened…", "   └ Alt+↑ to…"},
		{" Restored last queued message to editor"},
		{" Restored last queued message to editor", "", " Steering · 1", "   1. remaining", "   └ Alt+↑ to edit"},
	} {
		rows := append([]string{"✻ Thinking", ""}, queue...)
		rows = append(rows, "  Esc Working…", "draft")
		s := packStatus(rows, 56)
		if s.removed != 2 || !slices.Equal(rows[:len(queue)], queue) || ansi.Strip(rows[len(queue)]) != "✻ Thinking" || rows[len(queue)+1] != "draft" {
			t.Fatal(rows, s)
		}
	}
}

func TestIncompleteQueueDoesNotSwallowTranscript(t *testing.T) {
	for _, content := range [][]string{
		{"Steering · 2", "1. missing item", "└ Alt+↑ to edit"},
		{"Steering · 1", "2. bad index", "└ Alt+↑ to edit"},
		{"Steering · 1", "1. no hint"},
		{"Steering · 1", "1. complete", "└ Alt+↑ to edit", "intervening reply"},
		{"Steering · 999999999999999999999999"},
		{"After yield · 1", "actual command output"},
	} {
		rows := append([]string{"✻ Thinking", ""}, content...)
		rows = append(rows, "  ⎋ some text", "draft")
		before := slices.Clone(rows)
		if s := packStatus(rows, 72); s.removed != 0 || !slices.Equal(rows, before) {
			t.Fatal("swallowed transcript", rows, s)
		}
	}
}

func TestExtensionWorkRowUnderThinking(t *testing.T) {
	for _, tc := range []struct{ name, head, work, want string }{
		{"bare pulse takes the extension meter", " ✻ Thinking", " ✢ ≈96 tokens · 14s · Reviewing fixture files   ⎋", " ✻ Thinking · ≈96 tokens · 14s · Reviewing fixture files"},
		{"decorated pulse keeps one meter", " ✻ Thinking · ≈96 tokens · 14s", " ✢ ≈96 tokens · 14s · Reviewing fixture files   ⎋", " ✻ Thinking · ≈96 tokens · 14s · Reviewing fixture files"},
		{"waiting meter moves onto the pulse", " ✶ Thinking", " ✢ 等待响应 0s · Reviewing fixture files   ⎋", " ✶ Thinking · 等待响应 0s · Reviewing fixture files"},
		{"native rate yields to the progress text only", " ✻ Thinking · 1.2k · 23.6 toks/s", " ✢ ≈96 tokens · 14s · Reviewing fixture files   ⎋", " ✻ Thinking · 1.2k · 23.6 toks/s · Reviewing fixture files"},
		{"progress already dropped leaves the pulse intact", " ✻ Thinking · ≈96 tokens · 14s", " ✢ ≈96 tokens · 14s   ⎋", " ✻ Thinking · ≈96 tokens · 14s"},
		{"styled progress and stop key", " ✻ Thinking · ≈96 tokens · 14s", " ✢ ≈96 tokens · 14s · Reviewing \x1b[93mfiles\x1b[0m   \x1b[2m⎋\x1b[0m", " ✻ Thinking · ≈96 tokens · 14s · Reviewing files"},
	} {
		lines := []string{tc.head, "", tc.work, "prompt", "input"}
		s := packStatus(lines, 100)
		if s.removed != 2 || ansi.Strip(lines[0]) != tc.want || !slices.Equal(lines[1:], []string{"prompt", "input", "", ""}) {
			t.Fatalf("%s: status %q layout %+v", tc.name, lines, s)
		}
	}
	// The stop key belongs to the dock row, not to the joined status.
	lines := []string{" ✻ Thinking", "✢ ≈96 tokens · 14s · Reviewing fixture files   ⎋", "prompt"}
	packStatus(lines, 100)
	if strings.Contains(lines[0], "⎋") || strings.Contains(ansi.Strip(lines[0]), "…") {
		t.Fatalf("dock stop key or ellipsis joined the pulse: %q", lines[0])
	}
	// Narrow terminals clip the joined row without dropping the meter.
	lines = []string{" ✻ Thinking", "✢ ≈96 tokens · 14s · " + strings.Repeat("长进度", 20) + "   ⎋", "prompt"}
	packStatus(lines, 44)
	if w := ansi.StringWidth(ansi.Strip(lines[0])); w > 44 || !strings.Contains(ansi.Strip(lines[0]), "≈96 tokens") {
		t.Fatalf("narrow width %d: %q", w, ansi.Strip(lines[0]))
	}
}

func TestThinkingJoinsAcrossExpansionNotice(t *testing.T) {
	for _, notice := range []string{
		" Tool output expansion: enabled",
		" Tool output expansion: disabled",
		" Tool activity: detailed",
		" Thinking blocks: visible",
	} {
		lines := []string{
			"● Here is the answer.",
			"",
			" ✶ Thinking · ≈60 tokens · 6s",
			"",
			notice,
			"",
			"  ⎋ Reviewing fixture files",
			"╭── composer",
			"",
		}
		s := packStatus(lines, 112)
		if s.removed != 3 || ansi.Strip(lines[3]) != " ✶ Thinking · ≈60 tokens · 6s · Reviewing fixture files" {
			t.Fatalf("notice %q: status %q layout %+v", notice, lines, s)
		}
		if lines[2] != notice || lines[4] != "╭── composer" || s.sourceY(2) != 4 || s.sourceY(3) != 6 || s.visibleY(4) != 2 || s.visibleY(7) != 4 {
			t.Fatalf("notice %q: rows or mapping %q %+v", notice, lines, s)
		}
	}
	// A transcript line that merely sits between them still blocks the join.
	lines := []string{" ✶ Thinking", "", " Tool output expansion: pending", "", "  ⎋ Reviewing fixture files", "prompt"}
	before := slices.Clone(lines)
	if s := packStatus(lines, 112); s.removed != 0 || !slices.Equal(lines, before) {
		t.Fatalf("merged across unknown content: %q %+v", lines, s)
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
