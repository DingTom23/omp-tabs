package main

import (
	"bytes"
	"strings"
	"testing"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestCutGraphemeSafeForKeycaps(t *testing.T) {
	keycap := func(s string) string { return s + "\ufe0f\u20e3" }
	cases := []struct {
		s string
		n int
	}{
		{keycap("1") + "X", 2},
		{keycap("1") + "X", 3},
		{"a\ufe0fbc", 2},
		{keycap("#") + "12 修复登录问题", 5},
		{"abc", 2},
		{"abc", 1},
		{"abc", 0},
		{"中文标题测试", 4},
	}
	for _, tc := range cases {
		got := cut(tc.s, tc.n)
		if w := ansi.StringWidth(got); w > tc.n {
			t.Errorf("cut(%q,%d) = %q width %d exceeds %d", tc.s, tc.n, got, w, tc.n)
		}
	}
	if got := ansi.Strip(cut("\x1b[31mabcdef\x1b[0m", 4)); got != "abc…" {
		t.Errorf("styled cut lost escapes or width: %q", got)
	}
	if got := cutWidth("\x1b[31mabcdef\x1b[0m", 3, ""); ansi.StringWidth(got) > 3 || ansi.Strip(got) != "abc" {
		t.Errorf("cutWidth without tail = %q", got)
	}
}

func TestBarFrameWidthWithKeycapTitle(t *testing.T) {
	name := "Fix branch " + "1\ufe0f\u20e3" + "12 修复登录问题"
	for _, cols := range []int{10, 15, 24, 40} {
		for _, mode := range []string{tabWidthCompact, tabWidthNormal, tabWidthWide} {
			line, hits, _ := bar([]label{{number: 1, name: name}}, 0, cols, 0, mode)
			if w := ansi.StringWidth(line); w != cols {
				t.Errorf("cols=%d mode=%s: width %d != %d (%q)", cols, mode, w, cols, ansi.Strip(line))
			}
			for _, h := range hits {
				if h.from < 0 || h.to > cols || h.from >= h.to {
					t.Errorf("cols=%d mode=%s: invalid hit %+v", cols, mode, h)
				}
			}
		}
	}
}

func TestRelayTitleClearsWhenActiveTabUntitled(t *testing.T) {
	out := &bytes.Buffer{}
	s, problems := parseSettings([]byte("forward: {title: on}"))
	if problems != nil {
		t.Fatal(problems)
	}
	a := &app{forward: s.forward, outer: outerTerminal{out: out}}
	newTab := func() *tab {
		tb := &tab{vt: cvt.NewEmulator(20, 4), modes: map[int]bool{}, out: make(chan []byte, 8), done: make(chan struct{})}
		a.tabs = append(a.tabs, tb)
		a.listen(tb)
		return tb
	}
	aTab := newTab()
	bTab := newTab()
	a.active = aTab
	aTab.vt.WriteString("\x1b]2;π > A\x07")
	a.relay()
	if !strings.Contains(out.String(), "\x1b[22;2t") || !strings.Contains(out.String(), "\x1b]2;π > A\x1b\\") {
		t.Fatalf("first title not pushed: %q", out.String())
	}
	if a.outer.title != "π > A" || !a.outer.titleSaved {
		t.Fatalf("outer title state: %q saved=%v", a.outer.title, a.outer.titleSaved)
	}

	out.Reset()
	a.active = bTab
	a.relay()
	if out.String() != "\x1b]2;\x1b\\" {
		t.Fatalf("untitled tab kept stale title: %q", out.String())
	}
	if a.outer.title != "" || !a.outer.titleSaved {
		t.Fatalf("outer title not cleared: %q saved=%v", a.outer.title, a.outer.titleSaved)
	}

	out.Reset()
	bTab.vt.WriteString("\x1b]2;π > B\x07")
	a.relay()
	if out.String() != "\x1b]2;π > B\x1b\\" {
		t.Fatalf("second title should not push again: %q", out.String())
	}

	out.Reset()
	bTab.vt.WriteString("\x1b]2;\x07")
	a.relay()
	if out.String() != "\x1b]2;\x1b\\" || a.outer.title != "" {
		t.Fatalf("cleared title did not relay: %q title=%q", out.String(), a.outer.title)
	}
	if got := a.outer.restore(); !strings.HasPrefix(got, "\x1b[23;2t") || strings.Count(got, "23;2t") != 1 {
		t.Fatalf("restore should pop exactly once: %q", got)
	}

	never := outerTerminal{}
	if strings.Contains(never.restore(), "23;2t") {
		t.Fatalf("untouched outer terminal should not pop title: %q", never.restore())
	}
}

func TestEnsureBarHitsIncludesSidebarToggle(t *testing.T) {
	a, _, _ := newVoiceApp(t, "")
	a.total = 90
	a.w = 90
	a.tabs[0].number = 1
	a.tabs[0].name = "Main conversation"
	a.hits = nil
	a.ensureBarHits()

	buttonW := ansi.StringWidth(a.panelButton())
	want := hit{90 - buttonW, 90, toggleSidebar}
	found := false
	for _, h := range a.hits {
		if h == want {
			found = true
		}
		if h.from < 0 || h.to > 90 || h.from >= h.to {
			t.Fatalf("invalid hit %+v", h)
		}
	}
	if !found {
		t.Fatalf("missing sidebar toggle hit %+v in %+v", want, a.hits)
	}
	was := a.side.open
	a.pointer(pointer{code: 0, x: 89, y: 1})
	a.pointer(pointer{code: 0, x: 89, y: 1, release: true})
	if a.side.open == was {
		t.Fatalf("click on sidebar toggle had no effect")
	}

	a.total = 40
	a.w = 40
	a.hits = nil
	a.ensureBarHits()
	for _, h := range a.hits {
		if h.action == toggleSidebar {
			t.Fatalf("narrow window should not expose toggle hit: %+v", a.hits)
		}
	}
}
