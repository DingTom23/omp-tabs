package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func tabHit(hits []hit, action int) (hit, bool) {
	for _, h := range hits {
		if h.action == action {
			return h, true
		}
	}
	return hit{}, false
}

func tabSpan(hits []hit, i int) (int, int, bool) {
	from, to := -1, -1
	for _, h := range hits {
		if h.action != i {
			continue
		}
		if from < 0 || h.from < from {
			from = h.from
		}
		if h.to > to {
			to = h.to
		}
	}
	return from, to, from >= 0
}

func TestTabLayout(t *testing.T) {
	for _, n := range []int{1, 2, 3, 7, 24, 104} {
		tabs := make([]label, n)
		for i := range tabs {
			tabs[i] = label{name: fmt.Sprintf("中文会话 🗃️ Text %d", i), number: i + 1}
		}
		for _, cur := range []int{0, n / 2, n - 1} {
			for cols := 10; cols <= 240; cols += 3 {
				line, hits, _ := bar(tabs, cur, cols, 0)
				if ansi.StringWidth(line) != cols {
					t.Fatalf("width n=%d cur=%d %d -> %d / %q", n, cur, cols, ansi.StringWidth(line), ansi.Strip(line))
				}
				if !strings.HasSuffix(line, reset) {
					t.Fatalf("unterminated styles n=%d cur=%d cols=%d: %q", n, cur, cols, line)
				}
				hit := map[int]bool{}
				visible := map[int]bool{}
				for _, h := range hits {
					if h.to > cols || h.from >= h.to || tabAt(hits, h.from) != h.action || tabAt(hits, h.to-1) != h.action {
						t.Fatalf("bad target %+v", h)
					}
					hit[h.action] = true
					if h.action >= 0 && h.action < n {
						visible[h.action] = true
					}
					if h.action <= closeBase {
						if i := closeBase - h.action; i < 0 || i >= n || !visible[i] {
							t.Fatalf("close target for hidden tab %d at width %d: %v", i, cols, hits)
						}
					}
				}
				if !visible[cur] || !hit[addTab] {
					t.Fatalf("missing active or new tab: %dx%d %d %v", n, cols, cur, hits)
				}
				// The active tab always keeps an explicit close target.
				if _, ok := tabHit(hits, closeBase-cur); !ok {
					t.Fatalf("missing active close at width %d: %v", cols, hits)
				}
			}
		}
	}
}
func TestCloseAndCancel(t *testing.T) {
	var p parser
	var r recorder
	p.feed(&r, []byte("\x1bw\x1b[200~\x1bw\x1b[201~"))
	if fmt.Sprint(r.events) != fmt.Sprint([]int{closeActive}) || r.input.String() != "\x1bw" {
		t.Fatal("Alt+W must only close outside bracketed paste")
	}
	one, two := &tab{}, &tab{}
	a := &app{tabs: []*tab{one, two}, active: one, hits: []hit{{29, 32, closeBase}, {61, 64, closeBase - 1}}}
	a.pointer(pointer{0, 31, 1, false})
	a.pointer(pointer{0, 63, 1, true})
	if a.closeDown != nil || !one.closeSent.IsZero() || !two.closeSent.IsZero() || a.notice != "" {
		t.Fatal("mismatched mouse press/release closed a tab")
	}
}

func TestInlineScroll(t *testing.T) {
	vt := cvt.NewEmulator(20, 4)
	defer vt.Close()
	vt.SetScrollbackSize(4096)
	if _, e := vt.Write([]byte("first\r\nsecond\r\nthird\r\nfourth\r\nfifth\r\nsixth")); e != nil {
		t.Fatal(e)
	}
	a := &app{active: &tab{vt: vt, out: make(chan []byte, 1)}, h: 4}
	a.typeIn([]byte("\x1b[5~"))
	if a.active.scroll != 2 || !strings.Contains(vt.Scrollback().Line(0).Render(), "first") {
		t.Fatal("lost history", a.active.scroll)
	}
	a.typeIn([]byte("\x1b[6~"))
	if a.active.scroll != 0 {
		t.Fatal("didn't return to live view")
	}
	a.pointer(pointer{64, 5, 2, false})
	if a.active.scroll != 2 {
		t.Fatal("wheel scroll", a.active.scroll)
	}
	a.typeIn([]byte("X"))
	if a.active.scroll != 0 || string(<-a.active.out) != "X" {
		t.Fatal("input not delivered")
	}
}
func TestTitles(t *testing.T) {
	for _, s := range []string{"π > 项目甲", "π ⠇ 项目甲", "π ! 项目甲"} {
		x, b, w := title(s, "Home")
		if x != "项目甲" || b != strings.Contains(s, "⠇") || w != strings.Contains(s, "!") {
			t.Fatal(s, x, b, w)
		}
	}
	if x, _, _ := title("π > 窗口\x1b[2J\ra", "Home"); strings.ContainsAny(x, "\x1b\r") {
		t.Fatal(x)
	}
}

type recorder struct {
	events           []int
	input            strings.Builder
	chunks           []string
	records, replies []string
	streams          []bool
	ups              []int
	owned            chord
	mice             []pointer
	pastes           []bool
}

func (r *recorder) typeKey(k press) {
	r.input.Write(k.seq)
	r.chunks = append(r.chunks, string(k.seq))
	r.records = append(r.records, string(k.record))
	r.streams = append(r.streams, k.textStream)
}
func (r *recorder) keyUp(vk int, _ []byte) { r.ups = append(r.ups, vk) }
func (r *recorder) owns(c chord) bool      { return c == r.owned }
func (r *recorder) reply(s string)         { r.replies = append(r.replies, s) }
func (r *recorder) pointer(p pointer)      { r.mice = append(r.mice, p) }
func (r *recorder) action(i int)           { r.events = append(r.events, i) }
func (r *recorder) pasteMode(x bool)       { r.pastes = append(r.pastes, x) }
func (r *recorder) focus(x bool)           {}
func TestDoubleEscParser(t *testing.T) {
	s := "\x1b\x1b\x1b[A\x1b\x1bt\x1b"
	for step := 1; step <= len(s); step++ {
		var k parser
		var r recorder
		for i := 0; i < len(s); i += step {
			k.feed(&r, []byte(s[i:min(i+step, len(s))]))
		}
		if len(k.pending) > 0 {
			k.since = time.Now().Add(-time.Second)
			k.flush(&r)
		}
		want := []string{"\x1b", "\x1b", "\x1b[A", "\x1b", "\x1b"}
		if fmt.Sprint(r.chunks) != fmt.Sprint(want) || fmt.Sprint(r.events) != fmt.Sprint([]int{addTab}) {
			t.Fatalf("step=%d chunks=%q events=%v", step, r.chunks, r.events)
		}
	}
}
func TestInputAndPaste(t *testing.T) {
	s := "中文\x1bt\x1b2\x1b[<0;6;4M\x1b[<0;6;4m\x1b[200~\x1bt\x1b[<0;5;1M字\x1b[201~\x1b[A"
	for step := 1; step <= len(s); step++ {
		var k parser
		var r recorder
		for i := 0; i < len(s); i += step {
			k.feed(&r, []byte(s[i:min(i+step, len(s))]))
		}
		if fmt.Sprint(r.events) != fmt.Sprint([]int{addTab, jumpTabBase - 1}) || r.input.String() != "中文\x1bt\x1b[<0;5;1M字\x1b[A" || fmt.Sprint(r.pastes) != "[true false]" {
			t.Fatalf("step=%d %#v", step, r)
		}
		if len(r.mice) != 2 || string(r.mice[1].sequence()) != "\x1b[<0;6;3m" {
			t.Fatal(r.mice)
		}
	}
}
func TestDragOrder(t *testing.T) {
	one, two := &tab{modes: map[int]bool{}}, &tab{modes: map[int]bool{}}
	a := &app{tabs: []*tab{one, two}, active: one, hits: []hit{{0, 32, 0}, {32, 64, 1}}}
	a.pointer(pointer{0, 5, 1, false})
	a.pointer(pointer{32, 42, 1, false})
	a.pointer(pointer{0, 42, 1, true})
	if a.current != 1 || a.tabs[1] != one || a.active != one || a.tabs[0] != two {
		t.Fatal("drag did not reorder the tabs")
	}
}

func TestAdaptiveTabWidths(t *testing.T) {
	tabs := []label{{number: 1, name: "Hi"}, {number: 2, name: "检查数据库迁移与缓存重建"}}
	window := layout(tabs, 1, 40, 0)
	if window.compact || len(window.widths) != 2 {
		t.Fatalf("window %+v", window)
	}
	// "Hi" keeps exactly its natural width (leading space, "1", status, title
	// and one trailing separator cell) and does not leave blank padding; the
	// long title takes the rest.
	if window.widths[0] != 8 || window.widths[1] <= 20 {
		t.Fatalf("adaptive widths %v", window.widths)
	}
	if window.close[0] || !window.close[1] {
		t.Fatalf("inactive close should hide first, active close stay: %v", window.close)
	}
	line, hits, _ := bar(tabs, 1, 40, 0)
	if ansi.StringWidth(line) != 40 || !strings.HasSuffix(line, reset) {
		t.Fatalf("width %d line %q", ansi.StringWidth(line), line)
	}
	plain := ansi.Strip(line)
	if !strings.Contains(plain, "1 · Hi  2 · 检查") || !strings.Contains(plain, "…") {
		t.Fatalf("rendered strip %q", plain)
	}
	short, shortTo, _ := tabSpan(hits, 0)
	long, _, _ := tabSpan(hits, 1)
	activeClose, ok := tabHit(hits, closeBase-1)
	add, addOK := tabHit(hits, addTab)
	if short != 0 || shortTo != window.widths[0] || long != shortTo || activeClose.from != long+window.widths[1]-3 || activeClose.to != 37 || !ok || !addOK || add.from != 37 || add.to != 40 {
		t.Fatalf("tab spans %v line %q", hits, plain)
	}
	if _, ok := tabHit(hits, closeBase); ok {
		t.Fatal("inactive × should be hidden when tight")
	}
	if _, ok := tabHit(hits, closeBase-1); !ok {
		t.Fatal("active × missing")
	}

	// With room to spare compact mode keeps each tab at its natural width,
	// including the quiet close button; no short tab grows blank padding.
	wide := layout(tabs, 1, 60, 0, tabWidthCompact)
	if wide.widths[0] != 10 || wide.widths[1] != 32 {
		t.Fatalf("wide widths %v", wide.widths)
	}
	wideLine, wideHits, _ := bar(tabs, 1, 60, 0, tabWidthCompact)
	if ansi.StringWidth(wideLine) != 60 || strings.Count(ansi.Strip(wideLine), "×") != 2 {
		t.Fatalf("wide strip %q", ansi.Strip(wideLine))
	}
	if _, ok := tabHit(wideHits, closeBase); !ok {
		t.Fatal("inactive × should show when space is ample")
	}

	// Short titles fill out first; the remaining cells go to long titles.
	more := []label{{number: 1, name: "A"}, {number: 2, name: "很长的标题很长的标题很长的标题"}, {number: 3, name: "中文标题中等"}}
	w := layout(more, 0, 50, 0)
	if len(w.widths) != 3 || w.widths[0] != 9 || w.widths[1] <= w.widths[2] || w.widths[1] <= 15 {
		t.Fatalf("leftover allocation %v", w.widths)
	}
}

func TestRightEdgeWindowAndFitBudget(t *testing.T) {
	tabs := make([]label, 6)
	for i := range tabs {
		tabs[i] = label{number: i + 1, name: fmt.Sprintf("Session long title %d", i)}
	}
	got := layout(tabs, 5, 60, 0)
	if got.compact || got.start != 1 || len(got.widths) != 5 || got.after != 0 {
		t.Fatalf("right edge collapsed: %+v", got)
	}
	for cols := 50; cols <= 100; cols++ {
		for cur := range tabs {
			w := layout(tabs, cur, cols, 0)
			if w.compact {
				continue
			}
			end := len(tabs) - w.after
			if cur < w.start || cur >= end {
				t.Fatalf("active %d outside window at width %d: %+v", cur, cols, w)
			}
			if end == len(tabs) && w.start > 0 && len(w.widths) == 1 {
				t.Fatalf("right edge collapsed to one tab at width %d cur %d: %+v", cols, cur, w)
			}
		}
	}

	// Reserving one active close (plus hints), not one per non-pinned tab,
	// lets all four tabs fit at 46 columns.
	four := make([]label, 4)
	for i := range four {
		four[i] = label{number: i + 1, name: "Session long title"}
	}
	w := layout(four, 0, 46, 0)
	if w.compact || w.start != 0 || len(w.widths) != 4 || w.after != 0 {
		t.Fatalf("fit budget over-reserved closes: %+v", w)
	}
	if fmt.Sprint(w.close) != fmt.Sprint([]bool{true, false, false, false}) {
		t.Fatalf("tight close visibility: %v", w.close)
	}
	total := 0
	for _, width := range w.widths {
		total += width
	}
	if total != 43 {
		t.Fatalf("width total %d != 43: %v", total, w.widths)
	}
}

func TestActiveIconUnderlineAndTightSeparation(t *testing.T) {
	busy := []label{{number: 1, name: "Alpha", busy: true}}
	line, _, _ := bar(busy, 0, 40, 0)
	if !strings.Contains(line, activeBar+stateBlue+"\x1b[1m\x1b[4m◉") {
		t.Fatalf("active status icon lost underline: %q", line)
	}

	pair := []label{{number: 1, name: "abcdefghij"}, {number: 2, name: "klmnopqrst"}}
	line, hits, _ := bar(pair, 1, 25, 0)
	if ansi.StringWidth(line) != 25 {
		t.Fatalf("separated strip width %d", ansi.StringWidth(line))
	}
	plain := ansi.Strip(line)
	if strings.Count(plain, "×") != 1 {
		t.Fatalf("inactive close should be hidden: %q", plain)
	}
	if _, ok := tabHit(hits, closeBase); ok {
		t.Fatalf("inactive close hit present: %v", hits)
	}
	if !strings.Contains(plain, "abc…  2 · ") {
		t.Fatalf("tight tabs did not keep a separating gap: %q", plain)
	}
}

func TestPinnedTabsCompact(t *testing.T) {
	tabs := []label{
		{number: 1, name: "Pin very long title", pinned: true},
		{number: 2, name: "Second pinned", pinned: true},
		{number: 3, name: "Normal long title"},
	}
	for _, cur := range []int{0, 2} {
		line, hits, _ := bar(tabs, cur, 80, 0)
		if ansi.StringWidth(line) != 80 {
			t.Fatalf("cur %d width %d", cur, ansi.StringWidth(line))
		}
		window := layout(tabs, cur, 80, 0)
		if len(window.widths) != 3 || window.widths[0] != 10 || window.widths[1] != 10 {
			t.Fatalf("pinned widths %v", window.widths)
		}
		for i := range 2 {
			if _, ok := tabHit(hits, closeBase-i); ok {
				t.Fatalf("pinned tab %d exposed a close target: %v", i, hits)
			}
		}
		if _, ok := tabHit(hits, closeBase-2); !ok {
			t.Fatalf("normal tab lost its close target: %v", hits)
		}
		plain := ansi.Strip(line)
		if strings.Count(plain, "×") != 1 {
			t.Fatalf("pinned tabs must not show ×: %q", plain)
		}
		if !strings.Contains(plain, "1 · Pin") || !strings.Contains(plain, "2 · Sec") {
			t.Fatalf("compact pinned titles missing: %q", plain)
		}
		if cur == 0 && !strings.Contains(line, activeStyle) {
			t.Fatalf("active pinned tab lost active styling: %q", line)
		}
	}
}

func TestStatusPriorityAndAlwaysVisibleNumbers(t *testing.T) {
	cases := []struct {
		label     label
		mark, col string
		rank      int
	}{
		{label{voice: true, waiting: true, busy: true, unread: true, dormant: true}, "♪", stateBlue, 1},
		{label{voice: true, closeHint: "closing"}, "!", stateAmber, 2},
		{label{waiting: true, busy: true}, "!", stateAmber, 2},
		{label{asking: true, unread: true}, "!", stateAmber, 2},
		{label{closeHint: "closing", busy: true}, "!", stateAmber, 2},
		{label{busy: true, unread: true}, "◉", stateBlue, 5},
		{label{unread: true, dormant: true}, "●", stateGreen, 6},
		{label{dormant: true}, "○", stateDim, 7},
		{label{}, "·", stateDim, 8},
	}
	for _, c := range cases {
		mark, col, rank := statusOf(c.label)
		if mark != c.mark || col != c.col || rank != c.rank {
			t.Fatalf("statusOf(%+v) = %q %q %d, want %q %q %d", c.label, mark, col, rank, c.mark, c.col, c.rank)
		}
	}
	tabs := []label{
		{number: 1, name: "登录鉴权"},
		{number: 2, name: "重构缓存", busy: true},
		{number: 3, name: "", voice: true},
		{number: 4, name: "审批请求", waiting: true},
		{number: 5, name: "文档更新", unread: true},
		{number: 6, name: "休眠会话", dormant: true},
	}
	line, _, _ := bar(tabs, 1, 120, 0)
	plain := ansi.Strip(line)
	for _, want := range []string{" 1 · 登录鉴权", " 2 ◉ 重构缓存", " 3 ♪ New session", " 4 ! 审批请求", " 5 ● 文档更新", " 6 ○ 休眠会话"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("missing %q in %q", want, plain)
		}
	}
	for _, col := range []string{stateBlue, stateAmber, stateGreen, stateDim} {
		if !strings.Contains(line, col) {
			t.Fatalf("missing status colour %q", col)
		}
	}
	// Even at the narrowest width that keeps a tab body, number and status
	// survive while only the title is truncated.
	for i, tab := range tabs {
		mark, _, _ := statusOf(tab)
		body, _ := tabBody(tab, i, i == 1, 9, true)
		if got := ansi.Strip(body); !strings.Contains(got, fmt.Sprintf(" %d %s ", i+1, mark)) {
			t.Fatalf("truncated tab %d lost number/status: %q", i, got)
		}
	}
	// Unnamed tabs still show their 1-based number alongside the status.
	unnamed, _, _ := bar([]label{{voice: true}}, 0, 40, 0)
	if up := ansi.Strip(unnamed); !strings.Contains(up, "♪") || !strings.Contains(up, " 1 ♪ ") {
		t.Fatalf("unnamed voice tab number missing: %q", up)
	}
}

func TestActiveStyleAndStableWindow(t *testing.T) {
	tabs := []label{{number: 1, name: "Alpha"}, {number: 2, name: "Beta"}, {number: 3, name: "Gamma"}}
	line, _, _ := bar(tabs, 1, 60, 0)
	if !strings.HasSuffix(line, reset) || !strings.Contains(line, activeStyle) || !strings.Contains(line, "\x1b[4m") {
		t.Fatalf("active styling missing or unterminated: %q", line)
	}
	if !strings.Contains(line, stateDim+" × ") || !strings.Contains(line, activeStyle+" × ") {
		t.Fatalf("close button styling wrong: %q", line)
	}

	// Ample width: all tabs keep identical widths and positions across a
	// switch inside the visible window.
	short := make([]label, 8)
	for i := range short {
		short[i] = label{number: i + 1, name: string(rune('A' + i))}
	}
	a := layout(short, 2, 140, 0)
	b := layout(short, 3, 140, a.start)
	if a.start != b.start || fmt.Sprint(a.widths) != fmt.Sprint(b.widths) {
		t.Fatalf("wide switch moved tabs: %+v vs %+v", a, b)
	}

	// Tight width: only the active × moves; neighbouring tabs shift at most
	// two cells (the difference between the close button and the gap) and the
	// window start stays fixed.
	long := make([]label, 8)
	for i := range long {
		long[i] = label{number: i + 1, name: "会话标题非常非常长"}
	}
	c := layout(long, 2, 80, 0)
	d := layout(long, 3, 80, c.start)
	if c.start != d.start || len(c.widths) != len(d.widths) || len(c.widths) == 0 {
		t.Fatalf("tight switch moved window: %+v vs %+v", c, d)
	}
	pos := func(s strip, j int) int {
		x := 0
		for k := 0; k < j; k++ {
			x += s.widths[k]
		}
		return x
	}
	for j := range c.widths {
		if delta := pos(d, j) - pos(c, j); delta < -2 || delta > 2 {
			t.Fatalf("tab %d jumped by %d cells: %+v vs %+v", c.start+j, delta, c.widths, d.widths)
		}
	}

	// Switching within the visible window keeps window.start.
	if got := layout(long, 3, 80, 1); got.start != 1 {
		t.Fatalf("start not preserved: %+v", got)
	}
	if got := layout(long, 0, 80, 1); got.start != 0 {
		t.Fatalf("start did not move left: %+v", got)
	}
	// Jumping to the right edge fills the window with the remaining tabs
	// instead of collapsing to the active tab alone.
	if got := layout(long, 7, 80, 0); got.start != 1 || len(got.widths) != 7 || got.after != 0 {
		t.Fatalf("right edge collapsed: %+v", got)
	}
}

func TestOverflowButtonsAndColours(t *testing.T) {
	tabs := make([]label, 12)
	for i := range tabs {
		tabs[i] = label{number: i + 1, name: fmt.Sprintf("Session long title %d", i)}
	}
	line, hits, first := bar(tabs, 3, 40, 0)
	window := layout(tabs, 3, 40, 0)
	if window.compact || first != window.start || first != 2 || window.after != 8 || len(window.widths) != 2 {
		t.Fatalf("unexpected window %+v first=%d", window, first)
	}
	prev, ok := tabHit(hits, overflowPrev)
	if !ok || prev.from != 0 || prev.action == prevTab {
		t.Fatalf("left overflow target %+v %v", prev, ok)
	}
	next, ok := tabHit(hits, overflowNext)
	if !ok || next.to != 40 || next.action == nextTab {
		t.Fatalf("right overflow target %+v %v", next, ok)
	}
	add, ok := tabHit(hits, addTab)
	if !ok {
		t.Fatalf("missing + button: %v", hits)
	}
	_, lastTo, _ := tabSpan(hits, first+len(window.widths)-1)
	if add.from < lastTo || next.from < add.to {
		t.Fatalf("+ or overflow not placed after tabs: last=%d add=%+v next=%+v", lastTo, add, next)
	}
	plain := ansi.Strip(line)
	if !strings.Contains(plain, "+") || !strings.Contains(plain, fmt.Sprintf("%d›", window.after)) {
		t.Fatalf("missing + or right overflow: %q", plain)
	}
	if strings.Contains(plain, fmt.Sprintf("%d ›", window.after)) {
		t.Fatalf("overflow spacing: %q", plain)
	}

	// The overflow markers carry the most urgent hidden tab's colour.
	tabs[8].waiting = true
	tabs[9].unread = true
	colored, _, _ := bar(tabs, 0, 40, 0)
	w0 := layout(tabs, 0, 40, 0)
	hidden := tabs[w0.start+len(w0.widths):]
	if got := overflowStyle(hidden, 0, len(hidden)); got != stateAmber {
		t.Fatalf("hidden priority colour = %q", got)
	}
	marker := fmt.Sprintf(" %d›", w0.after)
	if !strings.Contains(colored, stateAmber+marker) {
		t.Fatalf("right overflow not amber for waiting tab: %q", colored)
	}
	tabs[9].voice = true // voice outranks waiting
	if got := overflowStyle(tabs[w0.start+len(w0.widths):], 0, len(tabs)); got != stateBlue {
		t.Fatalf("voice should outrank waiting: %q", got)
	}
	tabs[9].voice, tabs[8].waiting, tabs[9].unread = false, false, false
	if got := overflowStyle(tabs[w0.start+len(w0.widths):], 0, len(tabs)); got != stateDim {
		t.Fatalf("idle hidden colour = %q", got)
	}

	// Left overflow colour and clicking both markers select the hidden side.
	tabs[1].waiting = true
	leftLine, _, _ := bar(tabs, 5, 40, 5)
	if !strings.Contains(leftLine, stateAmber+"‹5 ") {
		t.Fatalf("left overflow not amber: %q", leftLine)
	}
	makeApp := func(first int, hits []hit, cur int) *app {
		a := &app{first: first, hits: hits}
		for i := range tabs {
			a.tabs = append(a.tabs, &tab{label: tabs[i]})
		}
		a.current, a.active = cur, a.tabs[cur]
		return a
	}
	a := makeApp(first, hits, 3)
	a.pointer(pointer{0, next.from + 1, 1, false})
	if a.current != 4 || a.first != 4 || a.active != a.tabs[4] {
		t.Fatalf("overflowNext selected %d first %d", a.current, a.first)
	}
	_, prevHits, _ := bar(tabs, 5, 40, 5)
	prevHit, ok := tabHit(prevHits, overflowPrev)
	if !ok {
		t.Fatal("missing left overflow hit")
	}
	b := makeApp(5, prevHits, 5)
	b.pointer(pointer{0, prevHit.from + 1, 1, false})
	if b.current != 3 || b.first != 3 || b.active != b.tabs[3] {
		t.Fatalf("overflowPrev selected %d first %d", b.current, b.first)
	}
}
