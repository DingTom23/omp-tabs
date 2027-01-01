package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestTabBarAppearanceConfigParsing(t *testing.T) {
	s, issues := parseSettings(nil)
	if len(issues) != 0 || s.appearance.TabBarHeight != 1 || s.appearance.TabWidth != "normal" {
		t.Fatalf("defaults = %+v, %v", s.appearance, issues)
	}
	s, issues = parseSettings([]byte("appearance:\n  tabBarHeight: 2\n  tabWidth: wide\n"))
	if len(issues) != 0 || s.appearance.TabBarHeight != 2 || s.appearance.TabWidth != "wide" {
		t.Fatalf("parsed = %+v, %v", s.appearance, issues)
	}
	for _, tc := range []struct {
		yaml string
		want int
	}{
		{"appearance:\n  tabBarHeight: 1\n", 1},
		{"appearance:\n  tabBarHeight: 3\n", 3},
	} {
		s, issues := parseSettings([]byte(tc.yaml))
		if len(issues) != 0 || s.appearance.TabBarHeight != tc.want {
			t.Fatalf("%q => %+v, %v", tc.yaml, s.appearance, issues)
		}
	}
	for _, tc := range []string{
		"appearance:\n  tabBarHeight: 0\n",
		"appearance:\n  tabBarHeight: 4\n",
		"appearance:\n  tabBarHeight: -1\n",
		"appearance:\n  tabBarHeight: two\n",
		"appearance:\n  tabBarHeight: 2.5\n",
		"appearance:\n  tabBarHeight: [1, 2]\n",
		"appearance:\n  tabWidth: huge\n",
		"appearance:\n  tabWidth: [normal]\n",
		"appearance:\n  tabWidth: 24\n",
	} {
		s, issues := parseSettings([]byte(tc))
		if len(issues) == 0 {
			t.Fatalf("%q was accepted: %+v", tc, s.appearance)
		}
		if s.appearance.TabBarHeight != 1 || s.appearance.TabWidth != "normal" {
			t.Fatalf("%q changed defaults: %+v", tc, s.appearance)
		}
	}
	for _, w := range []string{"compact", "normal", "wide"} {
		s, issues := parseSettings([]byte("appearance:\n  tabWidth: " + w + "\n"))
		if len(issues) != 0 || s.appearance.TabWidth != w {
			t.Fatalf("tabWidth %s => %+v, %v", w, s.appearance, issues)
		}
	}
	// Launcher-only preferences must not leak into the extension .look file.
	data := string(s.look())
	if strings.Contains(data, "tabBarHeight") || strings.Contains(data, "tabWidth") {
		t.Fatalf("look leaked launcher-only settings: %s", data)
	}
}

func TestWidthModesComfortableMinimumAndSoftCap(t *testing.T) {
	short := []label{{number: 1, name: "Hi"}}
	for _, tc := range []struct {
		mode string
		want int
	}{
		{tabWidthCompact, 10},
		{tabWidthNormal, 24},
		{tabWidthWide, 30},
	} {
		w := layout(short, 0, 80, 0, tc.mode)
		if w.compact || len(w.widths) != 1 || w.widths[0] != tc.want {
			t.Fatalf("%s short width = %+v, want %d", tc.mode, w, tc.want)
		}
		if !w.close[0] {
			t.Fatalf("%s short tab lost its close button", tc.mode)
		}
		if w.gap {
			t.Fatalf("%s single tab should not need a gap", tc.mode)
		}
		line, _, _ := bar(short, 0, 80, 0, tc.mode)
		plain := ansi.Strip(line)
		if at := strings.Index(plain, "×"); at < 0 || ansi.StringWidth(plain[:at]) != tc.want-2 {
			t.Fatalf("%s × column = %d, want %d: %q", tc.mode, ansi.StringWidth(plain[:max(0, at)]), tc.want-2, plain[:tc.want])
		}
		if ansi.StringWidth(line) != 80 {
			t.Fatalf("%s line width = %d", tc.mode, ansi.StringWidth(line))
		}
	}

	long := []label{{number: 1, name: strings.Repeat("很长的标题", 20)}}
	for _, tc := range []struct {
		mode string
		want int
	}{
		{tabWidthCompact, 5 + ansi.StringWidth(long[0].name) + 3},
		{tabWidthNormal, 38},
		{tabWidthWide, 44},
	} {
		w := layout(long, 0, 240, 0, tc.mode)
		if w.compact || len(w.widths) != 1 || w.widths[0] != tc.want {
			t.Fatalf("%s long width = %+v, want %d", tc.mode, w, tc.want)
		}
		line, _, _ := bar(long, 0, 240, 0, tc.mode)
		plain := ansi.Strip(line)
		if tc.mode != tabWidthCompact && !strings.Contains(ansi.Cut(plain, 0, tc.want), "…") {
			t.Fatalf("%s soft cap did not truncate long title: %q", tc.mode, ansi.Cut(plain, 0, tc.want))
		}
	}

	// A long close confirmation keeps its readable hint instead of the cap.
	hint := strings.Repeat("还", 20)
	tab := []label{{number: 1, name: "x", closeHint: hint}}
	w := layout(tab, 0, 120, 0, tabWidthNormal)
	want := 5 + ansi.StringWidth(hint) + 3
	if len(w.widths) != 1 || w.widths[0] != want {
		t.Fatalf("hint width = %+v, want %d", w, want)
	}
	line, _, _ := bar(tab, 0, 120, 0, tabWidthNormal)
	if !strings.Contains(ansi.Strip(line), hint) {
		t.Fatalf("hint was truncated: %q", ansi.Strip(line))
	}
}

func TestWidthModesReclaimPaddingBeforeOverflow(t *testing.T) {
	tabs := []label{{number: 1, name: "A"}, {number: 2, name: "B"}, {number: 3, name: "C"}, {number: 4, name: "D"}}
	var prev int
	for i, cols := range []int{120, 100, 80, 60, 50, 45} {
		w := layout(tabs, 0, cols, 0, tabWidthNormal)
		content := cols - 3 // add button
		total := 0
		for _, width := range w.widths {
			total += width
		}
		if len(w.widths) != 4 || w.start != 0 || w.after != 0 {
			t.Fatalf("cols %d unexpectedly overflowed: %+v", cols, w)
		}
		if !w.gap {
			t.Fatalf("cols %d lost the inter-tab gap", cols)
		}
		if total+len(w.widths)-1 > content {
			t.Fatalf("cols %d total %d + gaps exceeded content %d: widths %v", cols, total, content, w.widths)
		}
		if cols <= 100 && total+len(w.widths)-1 != content {
			t.Fatalf("cols %d total %d + gaps != content %d: widths %v", cols, total, content, w.widths)
		}
		for j, width := range w.widths {
			if !w.close[j] || width < 9 || width > 24 {
				t.Fatalf("cols %d tab %d width %d close %v: %v", cols, j, width, w.close, w.widths)
			}
		}
		if i > 0 && w.widths[0] > prev {
			t.Fatalf("padding did not shrink monotonically: %d -> %d", prev, w.widths[0])
		}
		prev = w.widths[0]
	}
	// Once even natural widths do not fit, the tight flow hides inactive
	// close buttons and drops the gap instead of dropping tabs.
	tight := layout(tabs, 0, 40, 0, tabWidthNormal)
	if tight.gap || len(tight.widths) != 4 || tight.start != 0 || tight.after != 0 {
		t.Fatalf("tight layout = %+v", tight)
	}
	if !tight.close[0] || tight.close[1] || tight.close[2] || tight.close[3] {
		t.Fatalf("tight close visibility = %v", tight.close)
	}
	// The same tabs remain visible in the bar without an unexpected overflow.
	line, hits, first := bar(tabs, 0, 40, 0, tabWidthNormal)
	if ansi.StringWidth(line) != 40 || first != 0 {
		t.Fatalf("tight bar width=%d first=%d", ansi.StringWidth(line), first)
	}
	for i := range tabs {
		if _, ok := tabHit(hits, i); !ok {
			t.Fatalf("tab %d missing from tight bar: %v", i, hits)
		}
	}
}

func TestWidthModeGapCountsInBudgetAndIgnoresClicks(t *testing.T) {
	tabs := []label{{number: 1, name: "Alpha"}, {number: 2, name: "Beta"}}
	w := layout(tabs, 0, 120, 0, tabWidthNormal)
	if len(w.widths) != 2 || w.widths[0] != 24 || w.widths[1] != 24 || !w.gap {
		t.Fatalf("comfortable layout = %+v", w)
	}
	line, hits, _ := bar(tabs, 0, 120, 0, tabWidthNormal)
	if ansi.StringWidth(line) != 120 {
		t.Fatalf("bar width = %d", ansi.StringWidth(line))
	}
	// The gap cell after tab 1 (column 24) belongs to no target, and tab 2
	// starts one cell later.
	if got := tabAt(hits, 24); got != ignore {
		t.Fatalf("gap column hit action = %d, want ignore (%d): %v", got, ignore, hits)
	}
	h, ok := tabHit(hits, 1)
	if !ok || h.from != 25 {
		t.Fatalf("second tab hit = %+v ok=%v, want from 25", h, ok)
	}
	h0, h0to, ok0 := tabSpan(hits, 0)
	if !ok0 || h0 != 0 || h0to != 21 {
		t.Fatalf("first tab body span = %d..%d ok=%v", h0, h0to, ok0)
	}
	if ch, ok := tabHit(hits, closeBase); !ok || ch.from != 21 || ch.to != 24 {
		t.Fatalf("first tab close hit = %+v ok=%v", ch, ok)
	}
	// Wide mode keeps the same gap budget rule.
	ww := layout(tabs, 0, 140, 0, tabWidthWide)
	if ww.widths[0] != 30 || ww.widths[1] != 30 || !ww.gap {
		t.Fatalf("wide layout = %+v", ww)
	}
	// Compact mode keeps the historical gapless layout.
	cw := layout(tabs, 0, 120, 0, tabWidthCompact)
	if cw.gap || cw.widths[0] != 13 || cw.widths[1] != 12 {
		t.Fatalf("compact layout = %+v", cw)
	}
}

func TestLayoutPinnedTabsStayCompactAcrossModes(t *testing.T) {
	tabs := []label{
		{number: 1, name: "Pin very long title", pinned: true},
		{number: 2, name: "Short"},
	}
	for _, mode := range []string{tabWidthCompact, tabWidthNormal, tabWidthWide} {
		w := layout(tabs, 0, 100, 0, mode)
		if len(w.widths) != 2 || w.widths[0] != 10 || w.close[0] {
			t.Fatalf("%s pinned layout = %+v", mode, w)
		}
		if mode == tabWidthCompact && w.gap {
			t.Fatalf("compact mode gained a gap")
		}
		if mode != tabWidthCompact && !w.gap {
			t.Fatalf("%s mode missing gap", mode)
		}
		line, hits, _ := bar(tabs, 0, 100, 0, mode)
		if ansi.StringWidth(line) != 100 {
			t.Fatalf("%s bar width %d", mode, ansi.StringWidth(line))
		}
		plain := ansi.Strip(line)
		if !strings.Contains(plain, " 1 · Pin") {
			t.Fatalf("%s pinned title missing: %q", mode, plain)
		}
		if _, ok := tabHit(hits, closeBase); ok {
			t.Fatalf("%s pinned tab exposed a close target: %v", mode, hits)
		}
		if _, ok := tabHit(hits, closeBase-1); !ok {
			t.Fatalf("%s normal tab lost close target: %v", mode, hits)
		}
	}
}

func activeRuleSpan(row string) (int, int, bool) {
	plain := ansi.Strip(row)
	from, to := -1, -1
	x := 0
	for _, r := range plain {
		w := ansi.StringWidth(string(r))
		if r == '━' {
			if from < 0 {
				from = x
			}
			to = x + w
		}
		x += w
	}
	return from, to, from >= 0
}

func TestBarHeightRenderingAndActiveIndicator(t *testing.T) {
	tabs := []label{{number: 1, name: "Alpha"}, {number: 2, name: "Beta"}}
	for _, mode := range []string{tabWidthCompact, tabWidthNormal, tabWidthWide} {
		for _, rows := range []int{1, 2, 3} {
			lines, hits, first := barLines(tabs, 1, 90, 0, mode, rows)
			if first != 0 || len(lines) != rows {
				t.Fatalf("%s rows=%d: first=%d lines=%d", mode, rows, first, len(lines))
			}
			for i, line := range lines {
				if ansi.StringWidth(line) != 90 {
					t.Fatalf("%s rows=%d row %d width %d != 90: %q", mode, rows, i, ansi.StringWidth(line), ansi.Strip(line))
				}
				if !strings.HasSuffix(line, reset) {
					t.Fatalf("%s rows=%d row %d not terminated: %q", mode, rows, i, line)
				}
			}
			textIdx := 0
			if rows == 3 {
				textIdx = 1
			}
			if rows == 1 {
				if !strings.Contains(lines[0], activeStyle) {
					t.Fatalf("%s 1-row active underline missing: %q", mode, lines[0])
				}
				continue
			}
			if strings.Contains(lines[textIdx], "\x1b[4m") {
				t.Fatalf("%s rows=%d text row still underlined: %q", mode, rows, lines[textIdx])
			}
			if !strings.Contains(lines[textIdx], activePlain) {
				t.Fatalf("%s rows=%d active bold fill missing: %q", mode, rows, lines[textIdx])
			}
			from, to, ok := activeColumns(hits, 1)
			if !ok {
				t.Fatalf("%s rows=%d active span missing: %v", mode, rows, hits)
			}
			rule := lines[rows-1]
			rfrom, rto, rok := activeRuleSpan(rule)
			if !rok || rfrom != from || rto != to {
				t.Fatalf("%s rows=%d rule span [%d,%d) want active [%d,%d): %q", mode, rows, rfrom, rto, from, to, ansi.Strip(rule))
			}
			if !strings.Contains(rule, stateBlue) {
				t.Fatalf("%s rows=%d rule missing accent colour: %q", mode, rows, rule)
			}
			if rows == 3 {
				top := ansi.Strip(lines[0])
				if strings.TrimSpace(top) != "" {
					t.Fatalf("%s 3-row top padding has visible text: %q", mode, top)
				}
				if !strings.Contains(lines[0], activeBar+strings.Repeat(" ", to-from)) {
					t.Fatalf("%s 3-row active top fill misaligned [%d,%d): %q", mode, from, to, lines[0])
				}
			}
		}
	}

	// A close confirmation turns the indicator amber.
	hint := []label{{number: 1, name: "Alpha"}, {number: 2, name: "Busy", closeHint: "Working · right-click to stop"}}
	lines, hits, _ := barLines(hint, 1, 100, 0, tabWidthNormal, 2)
	from, to, ok := activeColumns(hits, 1)
	rfrom, rto, rok := activeRuleSpan(lines[1])
	if !ok || !rok || rfrom != from || rto != to {
		t.Fatalf("hint rule span [%d,%d) want [%d,%d)", rfrom, rto, from, to)
	}
	if !strings.Contains(lines[1], stateAmber) || strings.Contains(lines[1], stateBlue) {
		t.Fatalf("hint rule colour wrong: %q", lines[1])
	}
}

func TestBarActiveIdleDotAndCompactAddButton(t *testing.T) {
	tabs := []label{{number: 1, name: "Alpha"}, {number: 2, name: "Beta"}}
	for _, rows := range []int{1, 2, 3} {
		lines, _, _ := barLines(tabs, 0, 80, 0, tabWidthNormal, rows)
		textIdx := 0
		if rows == 3 {
			textIdx = 1
		}
		text := lines[textIdx]
		if !strings.Contains(text, activeBar+muted+"\x1b[1m") || strings.Contains(text, activeBar+stateDim+"\x1b[1m") {
			t.Fatalf("rows=%d active idle dot not brightened: %q", rows, text)
		}
		// The inactive idle tab keeps the shared sidebar/overflow colour.
		if !strings.Contains(text, stateDim+"·") {
			t.Fatalf("rows=%d inactive idle dot colour changed: %q", rows, text)
		}
	}
	line, hits, _ := bar([]label{{number: 1, name: "Alpha"}}, 0, 80, 0, tabWidthNormal)
	plain := ansi.Strip(line)
	if !strings.Contains(plain, " + ") || strings.Contains(plain, "New session") {
		t.Fatalf("add button is not the compact +: %q", plain)
	}
	add, ok := tabHit(hits, addTab)
	if !ok || add.to-add.from != 3 {
		t.Fatalf("compact add hit = %+v ok=%v", add, ok)
	}
	// The same concise button is used in compact width mode.
	cline, _, _ := bar([]label{{number: 1, name: "Alpha"}}, 0, 80, 0, tabWidthCompact)
	if cplain := ansi.Strip(cline); !strings.Contains(cplain, " + ") || strings.Contains(cplain, "New session") {
		t.Fatalf("compact-mode add button: %q", cplain)
	}
}

func TestRenderBarViewOverlaysAndMultiRowNotice(t *testing.T) {
	tabs := []label{{number: 1, name: "Alpha"}, {number: 2, name: "Beta"}}
	lines, hits, _ := renderBarView(tabs, 0, 90, 0, barView{
		mode:        tabWidthNormal,
		rows:        3,
		flash:       "→ ! Waiting",
		flashStyle:  stateAmber,
		button:      "  [Alt+B] ",
		buttonStyle: muted,
	})
	if len(lines) != 3 {
		t.Fatalf("rows = %d", len(lines))
	}
	for i, line := range lines {
		if ansi.StringWidth(line) != 90 {
			t.Fatalf("row %d width %d != 90", i, ansi.StringWidth(line))
		}
	}
	if !strings.Contains(ansi.Strip(lines[1]), "→ ! Waiting") || !strings.Contains(ansi.Strip(lines[1]), "[Alt+B]") {
		t.Fatalf("flash/button missing from text row: %q", ansi.Strip(lines[1]))
	}
	if _, ok := tabHit(hits, toggleSidebar); !ok {
		t.Fatalf("sidebar toggle hit missing: %v", hits)
	}

	// A notice replaces the text row, clears hits, and leaves decorative rows
	// clean and full width so no stale bar content remains.
	lines, hits, _ = renderBarView(tabs, 0, 90, 0, barView{mode: tabWidthNormal, rows: 3, notice: "omp-tabs.yml: bad value"})
	if hits != nil {
		t.Fatalf("notice kept hits: %v", hits)
	}
	if !strings.Contains(ansi.Strip(lines[1]), "bad value") {
		t.Fatalf("notice missing: %q", ansi.Strip(lines[1]))
	}
	for _, i := range []int{0, 2} {
		if ansi.StringWidth(lines[i]) != 90 {
			t.Fatalf("notice decorative row %d width=%d, want 90", i, ansi.StringWidth(lines[i]))
		}
	}
	if strings.TrimSpace(ansi.Strip(lines[0])) != "" || strings.Contains(lines[0], activeBar) {
		t.Fatalf("notice top padding kept active fill: %q", lines[0])
	}
	if strings.TrimSpace(ansi.Strip(lines[2])) != strings.Repeat("─", 90) || strings.Contains(lines[2], stateBlue) {
		t.Fatalf("notice rule kept active colour: %q", lines[2])
	}
}

func TestBarRowsAndCoordinateHelpers(t *testing.T) {
	mk := func(rows, full, pane int) *app {
		a := &app{fullH: full, h: pane, total: 80, w: 80}
		a.settings, _ = parseSettings([]byte(fmt.Sprintf("appearance:\n  tabBarHeight: %d\n", rows)))
		return a
	}
	for rows := 1; rows <= 3; rows++ {
		a := mk(rows, 24, 24-rows)
		if got := a.barRows(); got != rows {
			t.Fatalf("configured %d => barRows %d", rows, got)
		}
		for y := 1; y <= rows; y++ {
			if !a.onBar(y) {
				t.Fatalf("rows=%d y=%d not onBar", rows, y)
			}
			if y != 1 && a.onBar(y-rows-1) {
				t.Fatalf("rows=%d off-bar y=%d onBar", rows, y-rows-1)
			}
		}
		if a.onBar(0) || a.onBar(-1) || a.onBar(rows+1) {
			t.Fatalf("rows=%d onBar accepted off-bar rows", rows)
		}
		if a.paneY(rows+1) != 0 || a.paneY(rows+a.h) != a.h-1 {
			t.Fatalf("rows=%d paneY endpoints wrong: %d %d", rows, a.paneY(rows+1), a.paneY(rows+a.h))
		}
		for pane := 0; pane < a.h; pane++ {
			y := a.screenY(pane)
			if y != pane+rows+1 || a.paneY(y) != pane {
				t.Fatalf("rows=%d pane %d roundtrip screenY=%d paneY=%d", rows, pane, y, a.paneY(y))
			}
		}
	}
	// Very short windows fall back to one row instead of squeezing content.
	for _, tc := range []struct {
		rows, full, want int
	}{
		{3, 4, 1},
		{3, 5, 1},
		{3, 6, 3},
		{2, 4, 1},
		{2, 5, 2},
		{1, 4, 1},
	} {
		a := mk(tc.rows, tc.full, tc.full-1)
		if got := a.barRows(); got != tc.want {
			t.Fatalf("rows=%d full=%d => %d, want %d", tc.rows, tc.full, got, tc.want)
		}
	}
	// Callers/tests that only track pane height still get the requested rows,
	// bounded by at least three content rows.
	a := &app{h: 20}
	a.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 3\n"))
	if a.barRows() != 3 {
		t.Fatalf("pane-only fallback barRows = %d", a.barRows())
	}
	short := &app{h: 2}
	short.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 3\n"))
	if short.barRows() != 1 {
		t.Fatalf("short pane-only fallback barRows = %d", short.barRows())
	}
}

func TestReloadSettingsTabBarHotSwitch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "omp-tabs.yml")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("appearance:\n  tabBarHeight: 3\n  tabWidth: wide\n")
	a := &app{total: 80, w: 80, h: 23, fullH: 24, settingsFile: path, frames: make([]string, 23), hits: []hit{{0, 10, 0}}}
	a.settings, _ = parseSettings(nil)
	a.settingsStamp = "old"
	a.reloadSettings(fileStamp(path))
	if a.barRows() != 3 || a.settings.appearance.TabBarHeight != 3 || a.settings.appearance.TabWidth != "wide" {
		t.Fatalf("after height 3: rows=%d settings=%+v", a.barRows(), a.settings.appearance)
	}
	if a.h != 21 || a.frames != nil || !a.barDirty || !a.dirty || a.hits != nil {
		t.Fatalf("fit state after height 3: h=%d frames=%v barDirty=%v dirty=%v hits=%v", a.h, a.frames, a.barDirty, a.dirty, a.hits)
	}

	// Width-only change marks the bar dirty and refreshes hits without
	// resizing the pane.
	a.dirty, a.barDirty, a.hits, a.frames = false, false, []hit{{0, 10, 0}}, make([]string, a.h)
	a.settingsStamp = "old2"
	write("appearance:\n  tabBarHeight: 3\n  tabWidth: compact\n")
	a.reloadSettings(fileStamp(path))
	if a.settings.appearance.TabWidth != "compact" || !a.barDirty || a.hits != nil || a.h != 21 || len(a.frames) != 21 {
		t.Fatalf("width-only reload: %+v h=%d frames=%d hits=%v", a.settings.appearance, a.h, len(a.frames), a.hits)
	}

	// A short window makes a 3-row request fall back to one row, both when
	// already configured and when switching to three rows.
	a.fullH = 5
	a.settingsStamp = "old3"
	write("appearance:\n  tabBarHeight: 1\n  tabWidth: normal\n")
	a.reloadSettings(fileStamp(path))
	if a.barRows() != 1 || a.h != 4 {
		t.Fatalf("short window one-row reload: rows=%d h=%d", a.barRows(), a.h)
	}
	a.settingsStamp = "old4"
	write("appearance:\n  tabBarHeight: 3\n  tabWidth: normal\n")
	a.reloadSettings(fileStamp(path))
	if a.settings.appearance.TabBarHeight != 3 || a.barRows() != 1 || a.h != 4 {
		t.Fatalf("short window fallback reload: configured=%d rows=%d h=%d", a.settings.appearance.TabBarHeight, a.barRows(), a.h)
	}
}

func TestSettingsPageTabBarPreferencesApplyLive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "omp-tabs.yml")
	a := &app{total: 80, w: 80, h: 23, fullH: 24, settingsFile: path, page: &settingsPage{group: 0}}
	a.settings, _ = parseSettings(nil)
	rows := a.preferences()
	findPref := func(name string) preference {
		for _, r := range rows {
			if r.section == "appearance" && r.name == name {
				return r
			}
		}
		t.Fatalf("preference %s missing: %+v", name, rows)
		return preference{}
	}
	h := findPref("tabBarHeight")
	w := findPref("tabWidth")
	if h.value != "1" || h.step(1) != "2" || h.step(2) != "3" || w.value != "normal" || fmt.Sprint(w.options) != "[compact normal wide]" {
		t.Fatalf("tab bar preferences = %+v / %+v", h, w)
	}
	a.changePreference(h, "3")
	if a.settings.appearance.TabBarHeight != 3 || a.barRows() != 3 || a.h != 21 {
		t.Fatalf("height preference hot reload: %+v rows=%d h=%d msg=%q", a.settings.appearance, a.barRows(), a.h, a.page.message)
	}
	if s, issues := loadSettings(path); len(issues) != 0 || s.appearance.TabBarHeight != 3 {
		t.Fatalf("height not saved: %+v %v", s.appearance, issues)
	}
	a.changePreference(w, "wide")
	if a.settings.appearance.TabWidth != "wide" || !a.barDirty {
		t.Fatalf("width preference hot reload: %+v barDirty=%v msg=%q", a.settings.appearance, a.barDirty, a.page.message)
	}
	s, issues := loadSettings(path)
	if len(issues) != 0 || s.appearance.TabBarHeight != 3 || s.appearance.TabWidth != "wide" {
		t.Fatalf("saved settings = %+v, %v", s.appearance, issues)
	}
}

func TestTallBarClicksAndMouseForwarding(t *testing.T) {
	tabs := []*tab{
		{id: newID(), label: label{number: 1, name: "One"}, modes: map[int]bool{}},
		{id: newID(), label: label{number: 2, name: "Two"}, modes: map[int]bool{}},
	}
	for _, rows := range []int{2, 3} {
		a := &app{
			tabs: tabs, active: tabs[1], current: 1,
			total: 80, w: 80, h: 24 - rows, fullH: 24,
			hits: []hit{{0, 20, 0}, {20, 40, 1}},
		}
		a.settings, _ = parseSettings([]byte(fmt.Sprintf("appearance:\n  tabBarHeight: %d\n", rows)))
		// Right click on any bar row opens the tab menu for the hit column.
		for y := 1; y <= rows; y++ {
			a.menu = nil
			a.pointer(pointer{code: 2, x: 25, y: y})
			if a.menu == nil || a.menu.tab != tabs[1] {
				t.Fatalf("rows=%d y=%d right click did not open tab 2 menu: %+v", rows, y, a.menu)
			}
		}
		// Left click on the last bar row selects the tab under the pointer.
		a.menu = nil
		a.pointer(pointer{code: 0, x: 5, y: rows})
		if a.active != tabs[0] || a.current != 0 {
			t.Fatalf("rows=%d y=%d left click selected %v current=%d", rows, rows, a.active, a.current)
		}
		a.pointer(pointer{code: 0, x: 5, y: rows, release: true})
	}
	// Middle click on a lower bar row requests close.
	dir := t.TempDir()
	mid := &app{
		tabs:   []*tab{{id: newID(), label: label{number: 1}, channel: filepath.Join(dir, "1.close")}, {id: newID(), label: label{number: 2}, channel: filepath.Join(dir, "2.close")}},
		active: &tab{label: label{number: 2}},
		total:  80, w: 80, h: 21, fullH: 24,
		hits: []hit{{0, 20, 0}, {20, 40, 1}},
	}
	mid.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 3\n"))
	mid.pointer(pointer{code: 1, x: 25, y: 2})
	if mid.tabs[1].closeSent.IsZero() {
		t.Fatalf("middle click on row 2 did not request close")
	}

	// Mouse forwarding to OMP subtracts the full bar height.
	if got := string(pointer{code: 0, x: 5, y: 4, release: false}.sequence(3)); got != "\x1b[<0;5;1M" {
		t.Fatalf("sequence(3) = %q", got)
	}
	if got := string(pointer{code: 0, x: 5, y: 4, release: true}.sequence(2)); got != "\x1b[<0;5;2m" {
		t.Fatalf("sequence(2) release = %q", got)
	}
	if got := string(pointer{code: 0, x: 5, y: 4}.sequence()); got != "\x1b[<0;5;3M" {
		t.Fatalf("legacy sequence() = %q", got)
	}
	vt := cvt.NewEmulator(40, 21)
	defer vt.Close()
	front := &tab{vt: vt, modes: map[int]bool{1000: true}, out: make(chan []byte, 4), label: label{number: 1}}
	fwd := &app{tabs: []*tab{front}, active: front, current: 0, total: 80, w: 80, h: 21, fullH: 24, frames: make([]string, 21)}
	fwd.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 3\n"))
	fwd.pointer(pointer{code: 0, x: 5, y: 4})
	select {
	case got := <-front.out:
		if string(got) != "\x1b[<0;5;1M" {
			t.Fatalf("forwarded mouse = %q, want pane row 1", got)
		}
	case <-time.After(time.Second):
		t.Fatal("mouse click was not forwarded")
	}
}

func TestTallBarMenuSidebarSelectionAndActivityCoordinates(t *testing.T) {
	// Right-click menu item hit: item 0 lives at pane row 1, screen row
	// barRows + 2.
	a := &app{total: 80, w: 80, h: 10, fullH: 12, tabs: []*tab{{id: newID(), label: label{number: 1, name: "One"}}}, current: 0}
	a.active = a.tabs[0]
	a.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 2\n"))
	a.openTabMenu(0, 5)
	left, _, items := a.tabMenuLayout()
	if len(items) == 0 {
		t.Fatal("menu has no items")
	}
	a.pointer(pointer{code: 0, x: left + 2, y: a.screenY(1)})
	if a.menu != nil || a.rename == nil {
		t.Fatalf("menu row 0 click did not rename: menu=%v rename=%v", a.menu, a.rename)
	}
	a.rename = nil

	// Sidebar rows map from pane rows: row 1 is the view chips and the last
	// pane row is the settings button.
	side := &app{total: 80, w: 80, h: 10, fullH: 12, side: sidebar{open: true, width: 30, view: viewLibrary, rows: make([]panelItem, 5)}}
	side.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 2\n"))
	side.side.hits = make([]int, side.h)
	p := pointer{code: 0, x: 12, y: side.screenY(1)}
	handled := side.panelMouse(&p)
	if !handled || side.side.view != viewOpen {
		t.Fatalf("sidebar row 1 click: handled=%v view=%d", handled, side.side.view)
	}
	side.side.held = false
	side.side.focus = false
	p = pointer{code: 0, x: side.side.width - 1, y: side.screenY(side.h - 1)}
	if !side.panelMouse(&p) || side.page == nil {
		t.Fatalf("sidebar settings row click at y=%d did not open settings: %+v", p.y, side.page)
	}

	// Selection clicks and drag edge detection use pane rows below the bar.
	vt := cvt.NewEmulator(40, 5)
	defer vt.Close()
	front := &tab{vt: vt, modes: map[int]bool{}, out: make(chan []byte, 4), label: label{number: 1, name: "One"}}
	sel := &app{total: 40, w: 40, h: 5, fullH: 7, tabs: []*tab{front}, active: front, current: 0, frames: make([]string, 5)}
	sel.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 2\n"))
	sel.pointer(pointer{code: 0, x: 3, y: sel.screenY(0)})
	if sel.sel == nil || sel.sel.start.y != 0 || sel.sel.dragging == false {
		t.Fatalf("selection click on first pane row: %+v", sel.sel)
	}
	sel.pointer(pointer{code: 32, x: 4, y: sel.screenY(0)})
	if sel.sel == nil || sel.sel.edge != -1 {
		t.Fatalf("selection top edge at first pane row: %+v", sel.sel)
	}
	sel.pointer(pointer{code: 32, x: 4, y: sel.screenY(sel.h - 1)})
	if sel.sel == nil || sel.sel.edge != 1 {
		t.Fatalf("selection bottom edge at last pane row: %+v", sel.sel)
	}
	// A bar-row press never starts a selection.
	sel.sel = nil
	sel.pointer(pointer{code: 0, x: 3, y: 2})
	if sel.sel != nil {
		t.Fatalf("bar-row press created a selection: %+v", sel.sel)
	}

	// Bottom activity bar hit uses the last screen row below a tall bar.
	scrollTab := &tab{label: label{number: 1}, fresh: true, scroll: 3}
	act := &app{total: 40, w: 40, h: 10, fullH: 12, tabs: []*tab{scrollTab}, active: scrollTab, current: 0, activity: activityBar{tab: scrollTab, left: 1, right: 10}}
	act.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 3\n"))
	if act.activityMouse(pointer{code: 0, x: 2, y: act.h + 1}) {
		t.Fatalf("activity bar hit the old row above the true last row")
	}
	if !act.activityMouse(pointer{code: 0, x: 2, y: act.h + act.barRows()}) {
		t.Fatalf("activity bar missed row %d", act.h+act.barRows())
	}
	if !act.activityMouse(pointer{code: 0, x: 2, y: act.h + act.barRows(), release: true}) {
		t.Fatal("activity bar release not handled")
	}
	if scrollTab.scroll != 0 {
		t.Fatalf("activity click did not return to bottom: scroll=%d", scrollTab.scroll)
	}
}

func TestPromptMouseMapsBelowTallBar(t *testing.T) {
	vt := cvt.NewEmulator(60, 20)
	defer vt.Close()
	front := &tab{vt: vt, modes: map[int]bool{2004: true}, out: make(chan []byte, 16), done: make(chan struct{}), label: label{number: 1, name: "One"}}
	a := &app{total: 60, w: 60, h: 20, fullH: 22, tabs: []*tab{front}, active: front, current: 0}
	a.settings, _ = parseSettings([]byte("appearance:\n  tabBarHeight: 2\n"))
	got := -1
	p := &prompt{t: front, title: "Allow?", detail: "id", answer: func(v int) { got = v }}
	a.addPrompt(p)
	a.trackPrompt(time.Now())
	if p.armed.IsZero() {
		t.Fatal("prompt was not armed")
	}
	p.armed = time.Now().Add(-time.Millisecond)
	rows := a.promptOverlay()
	if len(rows) == 0 || p.read {
		// Ensure the prompt is fully visible and read before clicking Allow.
		p.read = true
	}
	row := func(i int) int {
		return a.h - len(p.rows) + p.first + i + a.barRows() + 1
	}
	// Releasing over a different row does nothing.
	a.pointer(pointer{0, 5, row(1), false})
	a.pointer(pointer{0, 5, row(0), true})
	if got != -1 {
		t.Fatalf("released elsewhere answered %d", got)
	}
	a.pointer(pointer{0, 5, row(1), false})
	a.pointer(pointer{0, 5, row(1), true})
	if got != choiceAllow {
		t.Fatalf("click at screen row %d answered %d, want Allow", row(1), got)
	}
	// A bar-row press must not be consumed as a prompt click.
	p2 := &prompt{t: front, title: "Allow?", detail: "id", answer: func(int) {}}
	a.prompts = nil
	a.addPrompt(p2)
	a.trackPrompt(time.Now())
	p2.armed = time.Now().Add(-time.Millisecond)
	if a.promptMouse(pointer{0, 5, 1, false}) {
		t.Fatal("promptMouse consumed a bar-row click")
	}
	if a.promptMouse(pointer{0, 5, a.barRows(), false}) {
		t.Fatal("promptMouse consumed the last bar-row click")
	}
}

func TestTabWrapConfigParsing(t *testing.T) {
	s, issues := parseSettings(nil)
	if len(issues) != 0 || s.appearance.TabWrap != "auto" || !s.appearance.tabWrapEnabled() {
		t.Fatalf("default tabWrap = %q, issues=%v", s.appearance.TabWrap, issues)
	}
	for _, tc := range []struct {
		yaml string
		want string
	}{
		{"appearance:\n  tabWrap: off\n", "off"},
		{"appearance:\n  tabWrap: false\n", "off"},
		{"appearance:\n  tabWrap: auto\n", "auto"},
		{"appearance:\n  tabWrap: on\n", "auto"},
		{"appearance:\n  tabWrap: true\n", "auto"},
	} {
		got, errs := parseSettings([]byte(tc.yaml))
		if len(errs) != 0 || got.appearance.TabWrap != tc.want {
			t.Fatalf("%q => %q, errs=%v", tc.yaml, got.appearance.TabWrap, errs)
		}
	}
	if bad, errs := parseSettings([]byte("appearance:\n  tabWrap: three\n")); len(errs) == 0 || bad.appearance.TabWrap != "auto" {
		t.Fatalf("invalid tabWrap accepted: %+v errs=%v", bad.appearance, errs)
	}
	if strings.Contains(string(s.look()), "tabWrap") {
		t.Fatalf("look leaked launcher-only tabWrap: %s", s.look())
	}
}

func TestTwoRowTabWrapLayoutRuleAndOverflow(t *testing.T) {
	tabs := func(n int) []label {
		out := make([]label, n)
		for i := range n {
			out[i] = label{number: i + 1, name: fmt.Sprintf("session-tab-%d", i+1)}
		}
		return out
	}
	// Few tabs stay on a single row.
	if shouldWrapTabs(tabs(2), 100, "normal") {
		t.Fatal("2 tabs on 100 cols should stay 1 row")
	}
	// Crowded tabs wrap to 2 rows (max 2).
	many := tabs(7)
	if !shouldWrapTabs(many, 80, "normal") {
		t.Fatal("7 tabs on 80 cols should wrap to 2 rows")
	}
	lines, flat, rowHits, _ := renderBarViewRows(many, 0, 80, 0, barView{mode: "normal", rows: 2, wrap: true})
	if len(lines) != 2 || len(rowHits) != 2 || len(flat) == 0 {
		t.Fatalf("wrapped frame shape: lines=%d rowHits=%d flat=%d", len(lines), len(rowHits), len(flat))
	}
	for i, line := range lines {
		if ansi.StringWidth(line) != 80 {
			t.Fatalf("row %d width = %d, want 80", i, ansi.StringWidth(line))
		}
	}
	// tabWrap off keeps a single row even when crowded.
	singleLines, _, singleRowHits, _ := renderBarViewRows(many, 0, 80, 0, barView{mode: "normal", rows: 1, wrap: false})
	if len(singleLines) != 1 || len(singleRowHits) != 1 {
		t.Fatalf("wrap=false produced %d lines, %d rowHits", len(singleLines), len(singleRowHits))
	}
	// Greedy Row 0 stability: adding an 8th tab does not move Row 0 tabs when Row 1 still fits.
	ms7 := layoutTwoRows(many, 0, 80, 80, 0, "normal")
	ms8 := layoutTwoRows(tabs(8), 0, 80, 80, 0, "normal")
	if ms7.offsets[1] != ms8.offsets[1] {
		t.Fatalf("Row 0 split drifted on append: %d -> %d", ms7.offsets[1], ms8.offsets[1])
	}
	// With TabBarHeight >= 2 (3 rows total): bottom rule stays dim when active tab is on Row 0,
	// and highlights active tab columns only when active tab is on Row 1.
	onRow0, _, _, _ := renderBarViewRows(many, 0, 80, 0, barView{mode: "normal", rows: 3, wrap: true})
	if strings.Contains(onRow0[2], "━") {
		t.Fatalf("bottom rule should not highlight when active tab is on Row 0: %q", onRow0[2])
	}
	onRow1, _, _, _ := renderBarViewRows(many, len(many)-1, 80, 0, barView{mode: "normal", rows: 3, wrap: true})
	if !strings.Contains(onRow1[2], "━") {
		t.Fatalf("bottom rule should highlight active tab on Row 1: %q", onRow1[2])
	}
}

func TestTwoRowTabBarMouseClicksAndSyncBarHeight(t *testing.T) {
	a := foldViewport(t, 80)
	a.total, a.w, a.fullH, a.h = 80, 80, 24, 23
	a.settings, _ = parseSettings(nil)
	a.tabs = nil
	for i := range 7 {
		a.tabs = append(a.tabs, &tab{id: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1), label: label{number: i + 1, name: fmt.Sprintf("long-session-%d", i+1)}})
	}
	a.active = a.tabs[0]
	a.current = 0
	if a.barTabRows() != 2 || a.barRows() != 2 {
		t.Fatalf("expected 2-row wrapped bar: tabRows=%d barRows=%d", a.barTabRows(), a.barRows())
	}
	a.syncBarHeight()
	if a.h != 22 {
		t.Fatalf("syncBarHeight gave h=%d, want 22", a.h)
	}
	labels := make([]label, len(a.tabs))
	for i, tb := range a.tabs {
		labels[i] = a.tabLabel(tb)
	}
	_, a.hits, a.barRowHits, a.first = a.barFrame(labels)
	if len(a.barRowHits) != 2 || len(a.barRowHits[1]) == 0 {
		t.Fatalf("expected hits on both rows: %+v", a.barRowHits)
	}
	// Click first tab on Row 1 (y=2) and verify row-aware action lookup hits Row 1, not Row 0.
	var row1Tab hit
	for _, h := range a.barRowHits[1] {
		if h.action >= 0 && h.action < len(a.tabs) {
			row1Tab = h
			break
		}
	}
	got := a.barActionAt(pointer{code: 0, x: row1Tab.from + 1, y: 2})
	if got != row1Tab.action {
		t.Fatalf("row 2 click returned %d, want %d", got, row1Tab.action)
	}
	// Short window falls back to 1 row so chat pane keeps usable height.
	a.fullH = 5
	if a.barRows() != 1 {
		t.Fatalf("short window fallback barRows = %d, want 1", a.barRows())
	}
}
