package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSidebarCounts(t *testing.T) {
	one, two, old := newID(), newID(), newID()
	a := &app{total: 120, h: 20, tabs: []*tab{{id: one}, {id: two, dormant: true}}}
	a.active = a.tabs[0]
	a.side = sidebar{open: true, focus: true, width: 30, history: []historyEntry{
		{ID: one, Title: "saved open"}, {ID: old, Title: "old chat"}, {ID: old, Title: "duplicate"},
	}}
	draw := func() {
		t.Helper()
		var b strings.Builder
		a.paintPanel(&b)
		for i, line := range a.side.frames {
			if ansi.StringWidth(line) != a.side.width {
				t.Fatalf("width at %d: %q", i, line)
			}
		}
		got := ansi.Strip(a.side.frames[1])
		if !strings.Contains(got, local("全部 3", "All 3")) || !strings.Contains(got, local("已打开 2", "Open 2")) {
			t.Fatal(got)
		}
	}
	draw()
	if len(a.side.rows) != 4 || a.side.rows[3].id != old {
		t.Fatal(a.side.rows)
	}
	if !a.panelKey("\x1b[C") {
		t.Fatal("right arrow")
	}
	draw()
	if len(a.side.rows) != 2 {
		t.Fatal(a.side.rows)
	}
	if !a.panelKey("\x1b[D") {
		t.Fatal("left arrow")
	}
	draw()
	for i := 0; i < 2; i++ {
		if !strings.Contains(ansi.Strip(a.side.frames[i+2]), fmt.Sprintf("#%d", i+1)) {
			t.Fatal("missing tab position")
		}
	}
	for _, n := range []int{10, 20, 25, 30, 37, 40} {
		a.side.width = n
		want := n - 1 // split mode reserves the last column for the border
		if got := ansi.StringWidth(a.panelCounts()); got != want {
			t.Fatalf("width %d got %d, want %d", n, got, want)
		}
	}
}
