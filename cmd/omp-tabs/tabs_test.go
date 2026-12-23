package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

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
				hit := map[int]bool{}
				for _, h := range hits {
					if h.to > cols || h.from >= h.to || tabAt(hits, h.from) != h.action || tabAt(hits, h.to-1) != h.action {
						t.Fatalf("bad target %+v", h)
					}
					hit[h.action] = true
				}
				if !hit[cur] || !hit[addTab] {
					t.Fatalf("missing active or new tab: %dx%d %d %v", n, cols, cur, hits)
				}
				for action := range hit {
					if action >= 0 && !hit[closeBase-action] {
						t.Fatalf("missing close for tab %d at width %d: %v", action, cols, hits)
					}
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
	ups              []int
	owned            chord
	mice             []pointer
	pastes           []bool
}

func (r *recorder) typeKey(k press) {
	r.input.Write(k.seq)
	r.chunks = append(r.chunks, string(k.seq))
	r.records = append(r.records, string(k.record))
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
		if fmt.Sprint(r.events) != "[-1 1]" || r.input.String() != "中文\x1bt\x1b[<0;5;1M字\x1b[A" || fmt.Sprint(r.pastes) != "[true false]" {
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
