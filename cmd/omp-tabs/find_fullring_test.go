package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func repeatRingApp(t *testing.T, capacity, height int) *app {
	t.Helper()
	vt := cvt.NewEmulator(40, height)
	t.Cleanup(func() { _ = vt.Close() })
	vt.SetScrollbackSize(capacity)
	front := &tab{vt: vt, channel: t.TempDir() + "/ring", modes: map[int]bool{}, out: make(chan []byte, 8), painted: true}
	a := &app{active: front, tabs: []*tab{front}, w: 40, h: height, total: 40}
	findSetup(t, a)
	return a
}

func fillRepeatRing(t *testing.T, tab *tab, count int, needleAt map[int]string) {
	t.Helper()
	// Extra tail rows keep the first count rows in scrollback once the
	// screen is painted; the cursor ends on the last tail row.
	rows := make([]string, count+tab.vt.Height())
	for i := range rows {
		rows[i] = "tail"
	}
	for i := range count {
		rows[i] = "same"
	}
	for i, text := range needleAt {
		rows[i] = text
	}
	if _, err := tab.vt.Write([]byte(strings.Join(rows, "\r\n"))); err != nil {
		t.Fatal(err)
	}
}

func TestFindFullRingDuplicateRowsExactCount(t *testing.T) {
	for _, direct := range []bool{false, true} {
		name := "output"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			a := repeatRingApp(t, 8, 3)
			tab := a.active
			// Fill all 8 history rows with identical text except the needle.
			fillRepeatRing(t, tab, 8, map[int]string{0: "same needle"})
			if tab.vt.ScrollbackLen() != 8 {
				t.Fatalf("scrollback = %d", tab.vt.ScrollbackLen())
			}
			tab.trackHistory()
			evicted := tab.evicted
			if err := tab.output([]byte("\r\nsame"), time.Now()); err != nil {
				t.Fatal(err)
			}
			if tab.vt.ScrollbackLen() != 8 || tab.evicted != evicted+1 {
				t.Fatalf("evicted = %d, want %d", tab.evicted, evicted+1)
			}
			// A duplicate full ring drops the needle row; a mark-based count
			// would see the newest four rows unchanged and count zero.
			if got := findScanLines(tab); len(got) == 0 || strings.Contains(got[6], "needle") || strings.Contains(got[0], "needle") {
				t.Fatalf("ring rows after eviction: %q", got[:min(8, len(got))])
			}
			// Scroll position moves for one appended row even when every row
			// looks alike.
			tab.scroll = 3
			if err := tab.output([]byte("\r\nsame"), time.Now()); err != nil {
				t.Fatal(err)
			}
			if tab.evicted != evicted+2 || tab.scroll != 4 {
				t.Fatalf("evicted=%d scroll=%d, want %d 4", tab.evicted, tab.scroll, evicted+2)
			}
			if direct {
				// A write straight to the emulator still passes the ring sink
				// while the tap is installed.
				if _, err := tab.vt.Write([]byte("\r\nsame")); err != nil {
					t.Fatal(err)
				}
				if tab.evicted != evicted+3 {
					t.Fatalf("direct write evicted = %d, want %d", tab.evicted, evicted+3)
				}
			}
		})
	}
}

func TestFindCacheFullRingDuplicateRows(t *testing.T) {
	for _, direct := range []bool{false, true} {
		name := "output"
		if direct {
			name = "direct"
		}
		t.Run(name, func(t *testing.T) {
			a := findRingApp(t, 12, 4)
			tab := a.active
			fillRepeatRing(t, tab, 12, map[int]string{0: "same needle"})
			a.openFind()
			a.typeIn([]byte("needle"))
			f := a.find
			if len(f.matches) != 1 || f.matches[0].row != 0 {
				t.Fatalf("initial matches = %+v", f.matches)
			}
			write := func(s string) {
				t.Helper()
				var err error
				if direct {
					_, err = tab.vt.Write([]byte(s))
				} else {
					err = tab.output([]byte(s), time.Now())
				}
				if err != nil {
					t.Fatal(err)
				}
				f.stale = true
				a.findUpdate(f, false)
			}
			// Evict the needle row with identical rows. Old code counted
			// zero evictions and reused the stale rows and highlight.
			write("\r\nsame")
			want := findScanLines(tab)
			if len(f.cache.rows) != len(want) {
				t.Fatalf("rows len %d want %d", len(f.cache.rows), len(want))
			}
			for i := range want {
				if f.cache.rows[i] != want[i] {
					t.Fatalf("row %d = %q want %q", i, f.cache.rows[i], want[i])
				}
			}
			if len(f.matches) != 0 || f.current != -1 {
				t.Fatalf("stale matches after eviction: %+v current=%d", f.matches, f.current)
			}
			// Append a needle row at the tail of the duplicate ring: it must
			// appear at the shifted row, not the old one.
			write("\r\nsame needle")
			want = findScanLines(tab)
			if len(f.matches) != 1 || strings.Contains(want[f.matches[0].row], "same") == false {
				t.Fatalf("matches after append = %+v rows=%q", f.matches, want[:min(len(want), 12)])
			}
			row := f.matches[0].row
			if row < 0 || row >= len(want) || !strings.Contains(want[row], "needle") {
				t.Fatalf("match row %d is %q", row, want[max(0, min(row, len(want)-1))])
			}
		})
	}
}

func TestFindCacheFullVerificationRejectsSamplingHole(t *testing.T) {
	a := findRingApp(t, 8, 3)
	tab := a.active
	// Fixed-width duplicate rows so the interior rewrite keeps the length.
	rows := make([]string, 8+tab.vt.Height())
	for i := range rows {
		rows[i] = "same same same"
	}
	rows[0] = "needle same same"
	if _, err := tab.vt.Write([]byte(strings.Join(rows, "\r\n"))); err != nil {
		t.Fatal(err)
	}
	a.openFind()
	a.typeIn([]byte("needle"))
	f := a.find
	if len(f.matches) != 1 || f.matches[0].row != 0 || f.cache.base != 8 {
		t.Fatalf("setup matches=%+v base=%d", f.matches, f.cache.base)
	}
	// Rewrite an interior row (not one of first/middle/last/last-4) so old
	// sampling verify(0) would pass, while history now has another needle.
	sb := tab.vt.Scrollback()
	line := sb.Line(3)
	for j, r := range "needle" {
		line[j] = uv.Cell{Content: string(r), Width: 1}
	}
	// Mark the ring as changed behind the tap without changing length or
	// clear epoch, mimicking an in-place rewrite of the underlying buffer.
	tab.hist.gen++
	f.stale = true
	a.findUpdate(f, false)
	want := findScanLines(tab)
	if len(f.cache.rows) != len(want) {
		t.Fatalf("rows len %d want %d", len(f.cache.rows), len(want))
	}
	for i := range want {
		if f.cache.rows[i] != want[i] {
			t.Fatalf("row %d = %q want %q", i, f.cache.rows[i], want[i])
		}
	}
	if len(f.matches) != 2 || f.matches[0].row != 0 || f.matches[1].row != 3 {
		t.Fatalf("matches = %+v, want rows 0 and 3", f.matches)
	}
}

func fullMatches(t *testing.T, rows []string, query string, caseSensitive, isRegex bool) []findMatch {
	t.Helper()
	m, err := newFindMatcher(query, caseSensitive, isRegex)
	if err != nil {
		t.Fatal(err)
	}
	var out []findMatch
	for row, text := range rows {
		for _, sp := range m.spans(text) {
			out = append(out, findMatch{row: row, start: sp.start, end: sp.end, col: sp.col, width: sp.width})
		}
	}
	return out
}

func equalMatches(a, b []findMatch) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFindIncrementalMatchesMatchFullScan(t *testing.T) {
	a := findRingApp(t, 10, 4)
	tab := a.active
	tab.scroll = 2
	a.repaint(t)
	var sb strings.Builder
	for i := range 16 {
		if i%3 == 0 {
			fmt.Fprintf(&sb, "row %02d needle\r\n", i)
		} else {
			fmt.Fprintf(&sb, "row %02d same\r\n", i)
		}
	}
	feed(t, tab, sb.String(), "prompt")
	f := a.find
	if f == nil {
		a.openFind()
		f = a.find
	}
	f.query = "needle"
	f.current = 0
	check := func(step string) {
		t.Helper()
		if f.err != "" {
			return
		}
		rows := findScanLines(tab)
		want := fullMatches(t, rows, f.query, f.caseSensitive, f.regex)
		if !equalMatches(f.matches, want) {
			t.Fatalf("%s: matches = %+v, want %+v", step, f.matches, want)
		}
		if len(f.cache.rows) != len(rows) {
			t.Fatalf("%s: cache rows %d want %d", step, len(f.cache.rows), len(rows))
		}
		for i := range rows {
			if f.cache.rows[i] != rows[i] {
				t.Fatalf("%s: cache row %d = %q want %q", step, i, f.cache.rows[i], rows[i])
			}
		}
		if f.current < -1 || f.current >= len(f.matches) && len(f.matches) > 0 {
			t.Fatalf("%s: current %d out of range for %d", step, f.current, len(f.matches))
		}
	}
	step := func(name string, fn func()) {
		t.Helper()
		fn()
		f.stale = true
		a.findUpdate(f, false)
		check(name)
	}
	a.findUpdate(f, true)
	check("initial")
	step("append needle", func() { feed(t, tab, "\r\nrow 99 needle") })
	step("duplicate evictions", func() { feed(t, tab, "\r\nsame\r\nsame\r\nsame") })
	step("screen-only tick", func() { feed(t, tab, "\r\x1b[2Kworking") })
	step("direct write", func() {
		if _, err := tab.vt.Write([]byte("\r\nrow 101 needle")); err != nil {
			t.Fatal(err)
		}
	})
	step("split replay", func() {
		feed(t, tab, "\x1b[3")
		feed(t, tab, "J"+strings.Repeat("same\r\n", 8)+"replayed needle\r\nprompt")
	})
	step("append after replay", func() { feed(t, tab, "\r\nrow 102 needle") })
	step("regex", func() { f.query, f.regex = `row \d+ needle`, true })
	step("case sensitive", func() { f.query, f.regex, f.caseSensitive = "NEEDLE", false, true })
	step("case insensitive", func() { f.caseSensitive = false })
	step("invalid regex", func() { f.query, f.regex = "(", true })
	if f.err == "" || len(f.matches) != 0 || f.current != -1 {
		t.Fatalf("invalid regex state err=%q matches=%d current=%d", f.err, len(f.matches), f.current)
	}
	step("literal restored", func() { f.query, f.regex, f.caseSensitive = "needle", false, false })
	if f.err != "" || len(f.matches) == 0 {
		t.Fatalf("restored query err=%q matches=%d", f.err, len(f.matches))
	}
}

func scanViaRender(t *tab) []string {
	var rows []string
	for _, line := range strings.Split(t.vt.Render(), "\n") {
		rows = append(rows, strings.TrimRight(ansi.Strip(strings.TrimSuffix(line, "\r")), " "))
	}
	return rows
}

func TestFindScanScreenMatchesRenderedText(t *testing.T) {
	vt := cvt.NewEmulator(16, 5)
	t.Cleanup(func() { _ = vt.Close() })
	body := "\x1b[36mhello\x1b[0m  \x1b[44m x\x1b[0m\r\n" +
		"你好e\u0301 a\r\n" +
		"\r\n" +
		"  \x1b[41m  \x1b[0m\r\n" +
		"\x1b]8;;https://example.test\x07link\x1b]8;;\x07 end"
	if _, err := vt.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	tab := &tab{vt: vt, modes: map[int]bool{}}
	got := findScanScreen(tab)
	want := scanViaRender(tab)
	if len(got) != len(want) {
		t.Fatalf("rows %d want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("row %d = %q want %q", i, got[i], want[i])
		}
	}
	full := findScanLines(tab)
	if len(full) != len(want) {
		t.Fatalf("findScanLines rows %d want %d", len(full), len(want))
	}
	for i := range want {
		if full[i] != want[i] {
			t.Fatalf("findScanLines row %d = %q want %q", i, full[i], want[i])
		}
	}
}
