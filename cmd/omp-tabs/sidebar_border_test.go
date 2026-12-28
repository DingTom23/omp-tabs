package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func sidebarBorderFixture(total, width, h int) *app {
	tabs := []*tab{
		{id: newID(), label: label{number: 1, name: "One"}},
		{id: newID(), label: label{number: 2, name: "Two"}},
	}
	a := &app{
		total: total, w: max(1, total-width), h: h, folder: "demo",
		tabs: tabs, active: tabs[0], current: 0,
		side: sidebar{open: true, focus: true, width: width, view: viewOpen},
	}
	return a
}

func TestSidebarSplitRightBorderRendering(t *testing.T) {
	for _, width := range []int{4, 10, 30} {
		a := sidebarBorderFixture(120, width, 20)
		var out strings.Builder
		a.paintPanel(&out)
		if len(a.side.frames) != a.h {
			t.Fatalf("width %d frames = %d", width, len(a.side.frames))
		}
		for y, line := range a.side.frames {
			if got := ansi.StringWidth(line); got != width {
				t.Fatalf("width %d row %d display width = %d: %q", width, y, got, ansi.Strip(line))
			}
			plain := ansi.Strip(line)
			if !strings.HasSuffix(plain, "│") {
				t.Fatalf("width %d row %d does not end with the split border: %q", width, y, plain)
			}
			// The border occupies exactly the final column.
			if !strings.HasSuffix(plain, "│") || ansi.StringWidth(strings.TrimSuffix(plain, "│")) != width-1 {
				t.Fatalf("width %d row %d border misplaced: %q", width, y, plain)
			}
		}
		if width == 30 {
			// Top row's + button sits at the right edge of the inner content.
			top := ansi.Strip(a.side.frames[0])
			if !strings.HasSuffix(top, " +  │") {
				t.Fatalf("width %d top row = %q", width, top)
			}
		}
	}
	// Full-screen narrow mode never draws the split border.
	a := sidebarBorderFixture(30, 30, 20)
	var out strings.Builder
	a.paintPanel(&out)
	for y, line := range a.side.frames {
		if got := ansi.StringWidth(line); got != 30 {
			t.Fatalf("full row %d width = %d", y, got)
		}
		if plain := ansi.Strip(line); strings.HasSuffix(plain, "│") {
			t.Fatalf("full row %d unexpectedly drew the border: %q", y, plain)
		}
	}
}

func TestSidebarSplitMouseHitsUseInnerWidth(t *testing.T) {
	a := sidebarBorderFixture(120, 30, 20)
	a.exe = filepath.Join(t.TempDir(), "missing-omp")
	a.cwd = t.TempDir()
	a.controlDir = t.TempDir()
	a.config = filepath.Join(a.controlDir, "omp-tabs.yml")
	for _, tab := range a.tabs {
		tab.modes = map[int]bool{}
	}
	var out strings.Builder
	a.paintPanel(&out)

	// The border column itself hits nothing.
	a.pointer(pointer{code: 0, x: 30, y: a.screenY(0)})
	a.pointer(pointer{code: 0, x: 30, y: a.screenY(0), release: true})
	if a.side.alpha || a.notice != "" || a.page != nil {
		t.Fatalf("border click triggered an action: alpha=%v notice=%q page=%v", a.side.alpha, a.notice, a.page)
	}
	// Sort zone (inner-7 .. inner-4 = 22..25) toggles alpha.
	sortX := 23
	a.pointer(pointer{code: 0, x: sortX, y: a.screenY(0)})
	a.pointer(pointer{code: 0, x: sortX, y: a.screenY(0), release: true})
	if !a.side.alpha {
		t.Fatal("sort click at column 23 missed")
	}
	a.side.alpha = false
	// + zone (inner-3 .. inner = 26..29) starts a new tab; the missing exe
	// surfaces as an alert without touching the border column.
	a.notice = ""
	a.pointer(pointer{code: 0, x: 29, y: a.screenY(0)})
	a.pointer(pointer{code: 0, x: 29, y: a.screenY(0), release: true})
	if !strings.Contains(a.notice, "New tab") {
		t.Fatalf("+ click at inner right edge missed: notice=%q", a.notice)
	}
	// A border click at the bottom row never opens Settings; the button's
	// last inner column does.
	a.notice, a.page = "", nil
	a.side.held = false
	a.pointer(pointer{code: 0, x: 30, y: a.screenY(a.h - 1)})
	a.pointer(pointer{code: 0, x: 30, y: a.screenY(a.h - 1), release: true})
	if a.page != nil {
		t.Fatal("settings opened from the border column")
	}
	a.side.held = false
	a.pointer(pointer{code: 0, x: 29, y: a.screenY(a.h - 1)})
	a.pointer(pointer{code: 0, x: 29, y: a.screenY(a.h - 1), release: true})
	if a.page == nil {
		t.Fatal("settings click missed the button's inner right edge")
	}
	a.closeSettings()
	a.side.held = false

	// Clicking a list row selects that tab (content coordinates stay 1-based
	// within inner width, with no shift from the border column).
	a2 := sidebarBorderFixture(120, 30, 20)
	for _, tab := range a2.tabs {
		tab.modes = map[int]bool{}
	}
	var out2 strings.Builder
	a2.paintPanel(&out2)
	row := -1
	for i, item := range a2.side.rows {
		if item.id == a2.tabs[1].id {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatalf("second tab row missing: %+v", a2.side.rows)
	}
	y := row - a2.side.top + 2
	// Row index is relative to the top of the panel (pane row).
	a2.pointer(pointer{code: 0, x: 5, y: a2.screenY(y)})
	if a2.active != a2.tabs[1] || a2.current != 1 {
		t.Fatalf("list click selected tab %d active=%v", a2.current, a2.active == a2.tabs[1])
	}
}
