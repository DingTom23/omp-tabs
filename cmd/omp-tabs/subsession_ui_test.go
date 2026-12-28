package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestSubsessionComposerCopyAndSeparator(t *testing.T) {
	cases := []struct {
		state, zhPlaceholder, zhHint, enPlaceholder, enHint string
	}{
		{"running", "发消息给 Alpha（运行中，空闲时送达）", "Enter 发送", "Message Alpha (delivers at next step)", "Enter send"},
		{"waiting", "发消息给 Alpha（需先处理上方请求）", "Enter 发送", "Message Alpha (handle request above first)", "Enter send"},
		{"completed", "继续发消息给 Alpha…", "Enter 发送 · 保留上下文", "Continue with Alpha…", "Enter send · keeps context"},
		{"cancelled", "继续发消息给 Alpha…", "Enter 发送 · 保留上下文", "Continue with Alpha…", "Enter send · keeps context"},
		{"failed", "继续发消息给 Alpha…", "Enter 发送 · 保留上下文", "Continue with Alpha…", "Enter send · keeps context"},
	}
	const width = 60
	for _, lang := range []string{"zh", "en"} {
		subTestLanguage(t, lang)
		for _, tc := range cases {
			a := &app{}
			tab := &tab{}
			sub := &subInfo{ID: "s1", Name: "Alpha", State: tc.state}
			lines := a.subComposerLines(tab, sub, width)
			if len(lines) != 3 {
				t.Fatalf("%s/%s: composer lines = %d, want separator + input + hint", lang, tc.state, len(lines))
			}
			sep := ansi.Strip(lines[0].raw)
			if sep != strings.Repeat("─", width) || ansi.StringWidth(sep) != width {
				t.Fatalf("%s/%s: separator = %q width %d", lang, tc.state, sep, ansi.StringWidth(sep))
			}
			input := ansi.Strip(lines[1].raw)
			hint := ansi.Strip(lines[2].raw)
			placeholder, wantHint, right := tc.zhPlaceholder, tc.zhHint, "Esc 返回主会话"
			if lang == "en" {
				placeholder, wantHint, right = tc.enPlaceholder, tc.enHint, "Esc back"
			}
			if !strings.Contains(input, placeholder) {
				t.Fatalf("%s/%s: input %q missing %q", lang, tc.state, input, placeholder)
			}
			if !strings.Contains(hint, wantHint) {
				t.Fatalf("%s/%s: hint %q missing %q", lang, tc.state, hint, wantHint)
			}
			if !strings.Contains(hint, right) {
				t.Fatalf("%s/%s: hint %q missing %q", lang, tc.state, hint, right)
			}
			for _, line := range []string{input, hint} {
				for _, stale := range []string{"在下一步边界进入子模型上下文", "下一步边界送达", "恢复同一上下文并自动回报", "等待批准；批准后送达"} {
					if strings.Contains(line, stale) {
						t.Fatalf("%s/%s: stale repetitious copy %q in %q", lang, tc.state, stale, line)
					}
				}
			}
			if ansi.StringWidth(input) != width {
				t.Fatalf("%s/%s: input row width %d != %d", lang, tc.state, ansi.StringWidth(input), width)
			}
		}
	}
}

func TestSubsessionComposerDegradesInShortWindows(t *testing.T) {
	subTestLanguage(t, "zh")
	snap := subFixture()
	a, front, _ := newSubTab(t, snap)
	a.openSub(front, "s1")
	a.w = 60
	placeholder := "发消息给 Alpha（运行中，空闲时送达）"
	for _, h := range []int{3, 4, 5} {
		a.h = h
		rows := a.subsessionRows(front)
		if len(rows) != h {
			t.Fatalf("h=%d rows=%d", h, len(rows))
		}
		view := ansi.Strip(strings.Join(rows, "\n"))
		if !strings.Contains(view, placeholder) {
			t.Fatalf("h=%d lost the input line:\n%s", h, view)
		}
		if strings.Contains(view, "Enter 发送") {
			t.Fatalf("h=%d kept the hint in fallback:\n%s", h, view)
		}
		if strings.Contains(view, strings.Repeat("─", a.w)) {
			t.Fatalf("h=%d kept the separator in fallback:\n%s", h, view)
		}
		for i, row := range rows {
			if ansi.StringWidth(ansi.Strip(row)) > a.w {
				t.Fatalf("h=%d row %d wider than %d: %q", h, i, a.w, ansi.Strip(row))
			}
		}
	}
	// At h=6 the one-row body still fits above the full separator/composer.
	a.h = 6
	rows := a.subsessionRows(front)
	view := ansi.Strip(strings.Join(rows, "\n"))
	if len(rows) != 6 || !strings.Contains(view, strings.Repeat("─", a.w)) || !strings.Contains(view, "Enter 发送") || !strings.Contains(view, placeholder) {
		t.Fatalf("h=6 should keep the full composer:\n%s", view)
	}
}

func TestSubsessionToolTreePreviewLines(t *testing.T) {
	subTestLanguage(t, "zh")
	snap := subFixture()
	snap.Subs[0].Blocks = []subBlock{{
		K: "group",
		Rows: []subToolRow{
			{Label: "读取", Target: "a.go", State: "done", Lines: []string{"first-preview", "second-preview"}},
			{Label: "运行", Target: "go test", State: "done", Lines: []string{"last-preview"}},
		},
	}}
	a, front, _ := newSubTab(t, snap)
	a.openSub(front, "s1")
	a.w = 90
	rows := a.subsessionRows(front)
	plain := make([]string, len(rows))
	for i, row := range rows {
		plain[i] = ansi.Strip(row)
	}
	view := strings.Join(plain, "\n")
	if strings.Contains(view, "⎿") {
		t.Fatalf("preview rows still contain the L-shaped glyph:\n%s", view)
	}
	first := -1
	for i, line := range plain {
		if strings.Contains(line, "├") && strings.Contains(line, "读取") {
			first = i
			break
		}
	}
	if first < 0 || first+2 >= len(plain) {
		t.Fatalf("missing first tool branch:\n%s", view)
	}
	for j, want := range []string{"first-preview", "second-preview"} {
		line := plain[first+1+j]
		if !strings.HasPrefix(line, "    │ · ") || !strings.Contains(line, want) {
			t.Fatalf("preview %d = %q, want vertical rail and dot before %q", j, line, want)
		}
	}
	last := -1
	for i, line := range plain {
		if strings.Contains(line, "└") && strings.Contains(line, "运行") {
			last = i
			break
		}
	}
	if last < 0 || last+1 >= len(plain) {
		t.Fatalf("missing last tool branch:\n%s", view)
	}
	if line := plain[last+1]; !strings.HasPrefix(line, "      · ") || strings.Contains(line, "│") || !strings.Contains(line, "last-preview") {
		t.Fatalf("last preview = %q, want aligned dot without trailing rail", line)
	}
}

func TestSubsessionHardwareCursorAndIME(t *testing.T) {
	subTestLanguage(t, "zh")
	snap := subFixture()
	a, front, _ := newSubTab(t, snap)
	a.openSub(front, "s1")
	a.w = 32
	a.h = 12

	// Empty draft places hardware cursor right after " ❯ " (col 3) on the input row.
	front.subs.drafts = map[string]string{"s1": ""}
	rows := a.subsessionRows(front)
	if !front.subs.cursorValid || front.subs.cursorCol != 3 || front.subs.cursorRow != a.h-2 {
		t.Fatalf("empty draft cursor = valid:%v row:%d col:%d (want true, %d, 3)", front.subs.cursorValid, front.subs.cursorRow, front.subs.cursorCol, a.h-2)
	}
	if strings.Contains(rows[front.subs.cursorRow], "▌") {
		t.Fatalf("composer should not draw fake block cursor: %q", rows[front.subs.cursorRow])
	}

	// ASCII + CJK draft places cursor at exact display width.
	draft := "hi中文"
	front.subs.drafts["s1"] = draft
	rows = a.subsessionRows(front)
	wantCol := 3 + ansi.StringWidth(draft)
	if !front.subs.cursorValid || front.subs.cursorCol != wantCol {
		t.Fatalf("CJK draft cursor = valid:%v col:%d, want %d", front.subs.cursorValid, front.subs.cursorCol, wantCol)
	}
	if strings.Contains(rows[front.subs.cursorRow], "▌") {
		t.Fatalf("CJK composer should not draw fake block cursor: %q", rows[front.subs.cursorRow])
	}

	// Long draft uses subTail so the typed tail stays visible and cursor sits at the end.
	longDraft := "0123456789abcdefghijklmnopqrstuvwxyz中文末尾"
	front.subs.drafts["s1"] = longDraft
	rows = a.subsessionRows(front)
	plainInput := ansi.Strip(rows[front.subs.cursorRow])
	if !strings.Contains(plainInput, "…") || !strings.Contains(plainInput, "中文末尾") {
		t.Fatalf("long draft should keep tail with leading ellipsis, got %q", plainInput)
	}
	room := max(4, a.w-3-1)
	tail := subTail(longDraft, room)
	if !front.subs.cursorValid || front.subs.cursorCol != 3+ansi.StringWidth(tail) {
		t.Fatalf("long draft cursorCol = %d, want %d (tail=%q)", front.subs.cursorCol, 3+ansi.StringWidth(tail), tail)
	}

	// Input prompt takes over the hardware cursor from the composer.
	front.subs.data.Subs[0].Prompt = &subPrompt{ID: "p1", Kind: "input", Title: "Token", Placeholder: "enter token"}
	front.subs.promptID = "p1"
	front.subs.promptInput = "abc"
	rows = a.subsessionRows(front)
	if !front.subs.cursorValid || front.subs.cursorRow == a.h-2 {
		t.Fatalf("input prompt cursor should move off composer: valid:%v row:%d", front.subs.cursorValid, front.subs.cursorRow)
	}
	if front.subs.cursorCol != 5+3 {
		t.Fatalf("input prompt cursorCol = %d, want 8", front.subs.cursorCol)
	}
	if !strings.Contains(ansi.Strip(rows[front.subs.cursorRow]), "abc") || strings.Contains(rows[front.subs.cursorRow], "▌") {
		t.Fatalf("input prompt row = %q", ansi.Strip(rows[front.subs.cursorRow]))
	}

	// Non-input approval prompt hides text cursor.
	front.subs.data.Subs[0].Prompt = &subPrompt{ID: "p2", Kind: "select", Title: "Allow?", Options: []subOption{{Label: "Approve"}}}
	a.subsessionRows(front)
	if front.subs.cursorValid {
		t.Fatalf("non-input prompt should hide cursor, got row:%d col:%d", front.subs.cursorRow, front.subs.cursorCol)
	}
}

func TestSubsessionMotionModes(t *testing.T) {
	t1 := time.UnixMilli(0)
	t2 := time.UnixMilli(400)

	// "off" keeps running dot color static across timestamps.
	if c1, c2 := subDotColorAt("running", "off", t1), subDotColorAt("running", "off", t2); c1 != c2 || c1 != accent {
		t.Fatalf("motion off dot changed: %q vs %q", c1, c2)
	}
	if c1, c2 := subDotColorAt("waiting", "off", t1), subDotColorAt("waiting", "off", t2); c1 != c2 || c1 != subAmber {
		t.Fatalf("motion off waiting dot changed: %q vs %q", c1, c2)
	}

	// "subtle" and "full" breathe across timestamps.
	for _, mode := range []string{"subtle", "full"} {
		if c1, c2 := subDotColorAt("running", mode, t1), subDotColorAt("running", mode, t2); c1 == c2 {
			t.Fatalf("motion %s running dot did not animate: %q", mode, c1)
		}
		if c1, c2 := subDotColorAt("waiting", mode, t1), subDotColorAt("waiting", mode, t2); c1 == c2 {
			t.Fatalf("motion %s waiting dot did not animate: %q", mode, c1)
		}
	}

	// subShimmer preserves plain text and display width while varying colors.
	const label = "正在分析符号表"
	s1 := subShimmer(label, t1, 137, 137, 137, 215, 225, 237)
	s2 := subShimmer(label, t2, 137, 137, 137, 215, 225, 237)
	if s1 == s2 {
		t.Fatalf("shimmer did not animate across timestamps")
	}
	if ansi.Strip(s1) != label || ansi.StringWidth(ansi.Strip(s1)) != ansi.StringWidth(label) {
		t.Fatalf("shimmer corrupted plain text: %q", ansi.Strip(s1))
	}

	// Full motion shimmers running group summary & tool target without altering plain text.
	snap := subFixture()
	snap.Subs[0].Blocks = []subBlock{{
		K: "group",
		Rows: []subToolRow{
			{Label: "运行", Target: "go test ./...", State: "running"},
		},
	}}
	st := &subsState{view: "s1"}
	b1 := subBlockLines(st, &snap.Subs[0], 80, false, t1, "full")
	b2 := subBlockLines(st, &snap.Subs[0], 80, false, t2, "full")
	bOff1 := subBlockLines(st, &snap.Subs[0], 80, false, t1, "off")
	bOff2 := subBlockLines(st, &snap.Subs[0], 80, false, t2, "off")
	if bOff1[0].raw != bOff2[0].raw || bOff1[1].raw != bOff2[1].raw {
		t.Fatalf("motion off block rows changed across time")
	}
	if b1[0].raw == b2[0].raw || b1[1].raw == b2[1].raw {
		t.Fatalf("motion full running block rows did not animate")
	}
	if ansi.Strip(b1[0].raw) != ansi.Strip(bOff1[0].raw) || ansi.Strip(b1[1].raw) != ansi.Strip(bOff1[1].raw) {
		t.Fatalf("motion full changed plain text: %q vs %q", ansi.Strip(b1[0].raw), ansi.Strip(bOff1[0].raw))
	}
}

func TestSidebarSubsessionHighlightAndReturnToParent(t *testing.T) {
	parentID, childID := newID(), newID()
	a, _ := newTreeApp(t, []historyEntry{
		{ID: childID, Title: "hello-test", Kind: "subsession", SubID: "s1", ParentID: parentID, OwnerID: parentID, SubState: "completed"},
	}, newTreeState())
	parent := &tab{id: parentID, label: label{name: "MainTab", number: 1}}
	parent.subs.data = subSnapshot{
		V:       1,
		Session: parentID,
		Owner:   "owner-1",
		Subs:    []subInfo{{Ref: 1, ID: "s1", Name: "hello-test", State: "completed", SessionID: childID}},
	}
	parent.subs.raw = "{}"
	other := &tab{id: newID(), label: label{name: "OtherTab", number: 2}}
	a.tabs = []*tab{parent, other}
	a.active = parent
	a.current = 0
	a.side.open = true
	a.side.view = viewAll
	a.total = 100
	a.h = 12
	a.side.width = 32
	a.w = a.total - a.side.width

	// Open the managed subsession: sidebar highlights the child row, not the parent row.
	a.openSub(parent, "s1")
	paintRows(t, a)
	rows := a.side.frames
	parentIdx := rowIndexByID(a, parentID)
	childIdx := rowIndexByID(a, childID)
	if parentIdx < 0 || childIdx < 0 {
		t.Fatalf("missing rows: parent=%d child=%d", parentIdx, childIdx)
	}
	if !a.activeSidebarRow(a.side.rows[childIdx]) || a.activeSidebarRow(a.side.rows[parentIdx]) {
		t.Fatalf("activeSidebarRow wrong in subview: child=%v parent=%v", a.activeSidebarRow(a.side.rows[childIdx]), a.activeSidebarRow(a.side.rows[parentIdx]))
	}
	if !strings.Contains(rows[childIdx+2], selectedBG) || strings.Contains(rows[parentIdx+2], selectedBG) {
		t.Fatalf("sidebar highlight wrong in subview:\nparent=%q\nchild=%q", rows[parentIdx+2], rows[childIdx+2])
	}

	// Clicking the parent main session in the sidebar returns to the parent main view.
	p := pointer{0, 10, a.screenY(parentIdx + 2), false}
	if !a.panelMouse(&p) {
		t.Fatal("parent click not consumed")
	}
	if a.active != parent || parent.subs.view != "" {
		t.Fatalf("clicking parent did not close subview: active=%v view=%q", a.active == parent, parent.subs.view)
	}
	paintRows(t, a)
	rows = a.side.frames
	if !strings.Contains(rows[parentIdx+2], selectedBG) || strings.Contains(rows[childIdx+2], selectedBG) {
		t.Fatalf("sidebar highlight did not move back to parent:\nparent=%q\nchild=%q", rows[parentIdx+2], rows[childIdx+2])
	}

	// Clicking the active tab in the top bar while in a subview also returns to the parent.
	a.openSub(parent, "s1")
	a.action(0)
	if a.active != parent || parent.subs.view != "" {
		t.Fatalf("top-bar action(0) did not close subview: active=%v view=%q", a.active == parent, parent.subs.view)
	}
}
