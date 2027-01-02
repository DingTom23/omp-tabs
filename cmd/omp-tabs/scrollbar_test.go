package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func scrollbarApp(t *testing.T, w, h, history int) (*app, *tab) {
	t.Helper()
	a := livePane(t, w, h, countedRows("row", 1, history))
	a.settings, _ = parseSettings(nil)
	a.side.width = 0
	a.total = w
	a.fit(w, h)
	return a, a.active
}

func TestScrollBarSettingAndPreference(t *testing.T) {
	s, issues := parseSettings(nil)
	if len(issues) != 0 || s.scrolling.barMode() != "auto" {
		t.Fatalf("defaults = %q, %v", s.scrolling.barMode(), issues)
	}
	for _, tc := range []struct{ yml, want string }{
		{"scroll:\n  bar: off\n", "off"},
		{"scroll:\n  bar: on\n", "on"},
		{"scroll:\n  bar: auto\n", "auto"},
		{"scroll:\n  bar: true\n", "on"},
		{"scroll:\n  bar: false\n", "off"},
		{"scroll:\n  bar:\n", "auto"},
	} {
		s, issues := parseSettings([]byte(tc.yml))
		if len(issues) != 0 || s.scrolling.barMode() != tc.want {
			t.Fatalf("%q => %q, %v", tc.yml, s.scrolling.barMode(), issues)
		}
	}
	for _, bad := range []string{"scroll:\n  bar: sometimes\n", "scroll:\n  bar: [on]\n"} {
		s, issues := parseSettings([]byte(bad))
		if len(issues) == 0 || s.scrolling.barMode() != "auto" {
			t.Fatalf("%q was accepted: %q, %v", bad, s.scrolling.barMode(), issues)
		}
	}

	a, _, _ := newTestApp(t)
	a.total = a.w
	a.page = &settingsPage{}
	var row preference
	found := false
	for _, r := range a.preferences() {
		if r.section == "scroll" && r.name == "bar" {
			row, found = r, true
			break
		}
	}
	if !found || row.value != "auto" || fmt.Sprint(row.options) != "[off auto on]" {
		t.Fatalf("scrollbar preference = %+v, found %v", row, found)
	}
	a.changePreference(row, "on")
	data, err := os.ReadFile(a.settingsFile)
	if err != nil || !strings.Contains(string(data), "bar: on") {
		t.Fatalf("saved settings = %q, %v", string(data), err)
	}
	if a.settings.scrolling.barMode() != "on" || a.scrollCols != 2 || a.w != a.total-2 {
		t.Fatalf("on did not reserve columns: mode %q cols %d w %d total %d",
			a.settings.scrolling.barMode(), a.scrollCols, a.w, a.total)
	}
	a.changePreference(row, "off")
	if a.settings.scrolling.barMode() != "off" || a.scrollCols != 0 || a.w != a.total {
		t.Fatalf("off did not return columns: mode %q cols %d w %d total %d",
			a.settings.scrolling.barMode(), a.scrollCols, a.w, a.total)
	}
}

func TestScrollBarRenderingAndModes(t *testing.T) {
	a, tab := scrollbarApp(t, 40, 10, 30)
	if a.scrollCols != 2 || a.w != 38 {
		t.Fatalf("reserve = %d cols, content width %d", a.scrollCols, a.w)
	}
	rows := a.repaint(t)
	if tab.scroll != 0 {
		t.Fatalf("started scrolled: %d", tab.scroll)
	}
	for _, r := range rows {
		if strings.HasSuffix(r, "┃") || strings.HasSuffix(r, "│") {
			t.Fatalf("auto mode showed the bar at the bottom:\n%s", strings.Join(rows, "\n"))
		}
	}

	a.scrollBy(4)
	rows = a.repaint(t)
	sb := tab.vt.ScrollbackLen()
	total := sb + a.h - tab.fill
	top := sb - tab.fill - tab.scroll
	start, end, ok := scrollThumb(top, a.h, total)
	if !ok || tab.scroll == 0 {
		t.Fatalf("scroll=%d sb=%d fill=%d total=%d ok=%v", tab.scroll, sb, tab.fill, total, ok)
	}
	thumbs := 0
	for y, r := range rows {
		if ansi.StringWidth(r) != 40 {
			t.Fatalf("row %d width = %d, want 40: %q", y, ansi.StringWidth(r), r)
		}
		want := "│"
		if y >= start && y < end {
			want = "┃"
			thumbs++
		}
		if !strings.HasSuffix(r, want) {
			t.Fatalf("row %d bar = %q, want %q:\n%s", y, r, want, strings.Join(rows, "\n"))
		}
	}
	if thumbs != end-start {
		t.Fatalf("thumbs = %d, want %d", thumbs, end-start)
	}

	a.scrollBy(10000)
	rows = a.repaint(t)
	if tab.scroll == 0 || !strings.HasSuffix(rows[0], "┃") || !strings.HasSuffix(rows[a.h-1], "│") {
		t.Fatalf("top of history did not put the thumb at the top:\n%s", strings.Join(rows, "\n"))
	}

	a.scrollBy(-10000)
	rows = a.repaint(t)
	for _, r := range rows {
		if strings.HasSuffix(r, "┃") || strings.HasSuffix(r, "│") {
			t.Fatalf("auto mode kept the bar after returning to the bottom:\n%s", strings.Join(rows, "\n"))
		}
	}

	a.settings.scrolling.bar = "on"
	rows = a.repaint(t)
	if !strings.HasSuffix(rows[a.h-1], "┃") || !strings.HasSuffix(rows[0], "│") {
		t.Fatalf("on mode did not show the bar at the bottom:\n%s", strings.Join(rows, "\n"))
	}

	a.settings.scrolling.bar = "off"
	a.fit(40, 10)
	if a.scrollCols != 0 || a.w != 40 {
		t.Fatalf("off reserve = %d cols, content width %d", a.scrollCols, a.w)
	}
	if rows := a.repaint(t); strings.Contains(strings.Join(rows, "\n"), "│") || strings.Contains(strings.Join(rows, "\n"), "┃") {
		t.Fatalf("turning the bar off left glyphs behind:\n%s", strings.Join(rows, "\n"))
	}
}

func TestScrollBarMouseClickDragAndCapture(t *testing.T) {
	a, tab := scrollbarApp(t, 40, 10, 40)
	a.settings.scrolling.bar = "on"
	a.repaint(t)
	trackX := a.total
	yTop := a.screenY(0)
	yMid := a.screenY(a.h / 2)
	yBottom := a.screenY(a.h - 1)

	// Clicking the visible track jumps the reading position toward the click.
	a.pointer(pointer{code: 0, x: trackX, y: yTop})
	if a.scrollDrag == nil || tab.scroll == 0 {
		t.Fatalf("track click scroll=%d drag=%v", tab.scroll, a.scrollDrag)
	}
	a.pointer(pointer{code: 0, x: trackX, y: yTop, release: true})
	if a.scrollDrag != nil {
		t.Fatal("release did not end the scrollbar drag")
	}

	maxScroll := max(0, tab.vt.ScrollbackLen()-tab.fill)
	a.scrollBy(-10000)
	a.repaint(t)
	a.pointer(pointer{code: 0, x: trackX, y: yMid})
	if tab.scroll <= 0 || tab.scroll >= maxScroll {
		t.Fatalf("middle track click landed at %d/%d", tab.scroll, maxScroll)
	}
	a.pointer(pointer{code: 0, x: trackX, y: yMid, release: true})

	// While captured, dragging off the track still scrolls the conversation
	// and never starts a text selection.
	a.scrollBy(-10000)
	a.repaint(t)
	a.pointer(pointer{code: 0, x: trackX, y: yTop})
	a.pointer(pointer{code: 32, x: 5, y: yMid})
	if a.scrollDrag == nil || tab.scroll == 0 {
		t.Fatalf("off-track drag lost capture: scroll=%d", tab.scroll)
	}
	if a.sel != nil {
		t.Fatal("scrollbar drag started a text selection")
	}
	a.pointer(pointer{code: 32, x: 5, y: yBottom})
	if tab.scroll != 0 {
		t.Fatalf("dragging to the bottom row landed at %d", tab.scroll)
	}
	a.pointer(pointer{code: 0, x: 5, y: yBottom, release: true})
	if a.scrollDrag != nil {
		t.Fatal("release off the track did not end the drag")
	}

	// Auto-hidden bar: the reserved strip stays inert, gap clicks never start
	// a selection, and the wheel still scrolls from the strip.
	a.settings.scrolling.bar = "auto"
	a.scrollBy(-10000)
	a.repaint(t)
	a.pointer(pointer{code: 0, x: trackX, y: yTop})
	if tab.scroll != 0 || a.scrollDrag != nil {
		t.Fatal("invisible scrollbar accepted a click")
	}
	a.pointer(pointer{code: 0, x: trackX, y: yTop, release: true})
	a.pointer(pointer{code: 0, x: a.total - 1, y: yTop})
	a.pointer(pointer{code: 0, x: a.total - 1, y: yTop, release: true})
	if a.sel != nil || a.scrollDrag != nil {
		t.Fatal("gap column click leaked into the pane")
	}
	a.pointer(pointer{code: 64, x: trackX, y: yTop})
	if tab.scroll == 0 {
		t.Fatal("wheel over the strip did not scroll")
	}

	// Hover only lights the track while the bar is interactive.
	a.settings.scrolling.bar = "on"
	a.repaint(t)
	a.pointer(pointer{code: 35, x: trackX, y: yTop})
	if !a.scrollHover {
		t.Fatal("hover over the visible track was not recognised")
	}
	a.pointer(pointer{code: 35, x: 5, y: yTop})
	if a.scrollHover {
		t.Fatal("scrollbar hover stuck after leaving the track")
	}

	// Losing focus cancels an in-flight drag so a lost release cannot capture
	// the pointer forever.
	a.pointer(pointer{code: 0, x: trackX, y: yTop})
	if a.scrollDrag == nil {
		t.Fatal("press did not start a drag before focus loss")
	}
	a.focus(false)
	if a.scrollDrag != nil || a.scrollHover {
		t.Fatal("focus loss kept the scrollbar drag captured")
	}
	a.pointer(pointer{code: 32, x: trackX, y: yBottom})
	if a.sel != nil {
		t.Fatal("pointer stayed captured after focus loss")
	}
}

func TestScrollBarHiddenWhenFullscreenSidebar(t *testing.T) {
	a, _ := scrollbarApp(t, 80, 10, 30)
	a.side.open = true
	a.fit(80, 10)
	if a.side.width != 80 || a.scrollCols != 0 || a.w != 80 {
		t.Fatalf("fullscreen sidebar reserve = %d cols, content width %d, sidebar %d", a.scrollCols, a.w, a.side.width)
	}
}

// The visible scrollbar strip lives in a.frames after the pane content. Row
// matchers anchor at the end of the line, so the strip must never hide fold
// headings, detail buttons or card rails while the user is scrolled up.
func TestScrollBarVisibleKeepsFoldClicksWorking(t *testing.T) {
	screen := countedRows("hist", 1, 24) +
		"● 运行 2 条命令  #7 ▸\r\n" +
		"● echo done  #7.1 ▾\r\n" +
		"  │ output line\r\n" +
		"  ╰ 复制   #7.1\r\n" +
		"plain tail\r\n"
	a := livePane(t, 50, 9, screen)
	a.settings, _ = parseSettings(nil)
	a.side.width = 0
	a.total = 50
	a.fit(50, 9)
	tab := a.active
	a.repaint(t)
	a.scrollBy(1)
	rows := a.repaint(t)
	if !strings.HasSuffix(rows[0], "│") && !strings.HasSuffix(rows[0], "┃") {
		t.Fatalf("scrollbar not visible after scrolling up:\n%s", strings.Join(rows, "\n"))
	}
	heading := frameWith(a, "#7 ▸")
	if heading < 0 {
		t.Fatalf("fold heading not painted:\n%s", strings.Join(rows, "\n"))
	}
	y := a.screenY(heading)
	a.pointer(pointer{code: 0, x: 4, y: y})
	if tab.cardFocus != "7" {
		t.Fatalf("heading press selected %q, want 7", tab.cardFocus)
	}
	a.pointer(pointer{code: 0, x: 4, y: y, release: true})
	if got := foldFile(t, tab); got != "7" {
		t.Fatalf("fold heading click with visible scrollbar wrote %q, want 7", got)
	}

	// The detail footer and its copy button share the same row matching.
	footer := frameWith(a, "╰ 复制")
	if footer < 0 {
		t.Fatalf("detail footer not painted:\n%s", strings.Join(rows, "\n"))
	}
	fy := a.screenY(footer)
	if got := a.foldedAt(pointer{code: 0, x: 6, y: fy}); got != "7.1:copy" {
		t.Fatalf("footer copy hit = %q, want 7.1:copy", got)
	}
	a.pointer(pointer{code: 0, x: 6, y: fy})
	a.pointer(pointer{code: 0, x: 6, y: fy, release: true})
	if got := foldFile(t, tab); got != "7\n7.1:copy" {
		t.Fatalf("footer click with visible scrollbar wrote %q", got)
	}

	// Hovering a heading while scrolled up must still resolve the card.
	a.pointer(pointer{code: 35, x: 4, y: y})
	if tab.cardHover != "7" {
		t.Fatalf("hover with visible scrollbar = %q, want 7", tab.cardHover)
	}
}

func TestScrollBarReleasesCaptureOnHoverAndOtherButtons(t *testing.T) {
	a, _ := scrollbarApp(t, 40, 10, 40)
	a.settings.scrolling.bar = "on"
	a.repaint(t)
	trackX := a.total
	yTop := a.screenY(0)

	// A plain hover report means the button is no longer held.
	a.pointer(pointer{code: 0, x: trackX, y: yTop})
	if a.scrollDrag == nil {
		t.Fatal("press did not capture the scrollbar")
	}
	a.pointer(pointer{code: 35, x: 5, y: yTop})
	if a.scrollDrag != nil {
		t.Fatal("hover did not release the scrollbar capture")
	}

	// Another mouse button ends the drag instead of leaving it stuck.
	a.pointer(pointer{code: 0, x: trackX, y: yTop})
	if a.scrollDrag == nil {
		t.Fatal("second press did not capture the scrollbar")
	}
	a.pointer(pointer{code: 2, x: 5, y: yTop})
	if a.scrollDrag != nil {
		t.Fatal("right button did not release the scrollbar capture")
	}
	if a.sel != nil {
		t.Fatal("scrollbar capture leaked into a text selection")
	}
}

func TestScrollBarHiddenDuringFindAndStripIsInert(t *testing.T) {
	a, tab := scrollbarApp(t, 40, 10, 30)
	a.settings.scrolling.bar = "on"
	a.keys = a.settings.keys
	a.scrollBy(3)
	hasBar := func(rows []string) bool {
		for _, r := range rows {
			if strings.HasSuffix(r, "┃") || strings.HasSuffix(r, "│") {
				return true
			}
		}
		return false
	}
	if rows := a.repaint(t); !hasBar(rows) {
		t.Fatalf("scrollbar missing before find:\n%s", strings.Join(rows, "\n"))
	}
	a.openFind()
	if a.find == nil {
		t.Fatal("find did not open")
	}
	rows := a.repaint(t)
	if hasBar(rows) {
		t.Fatalf("scrollbar still painted while find is open:\n%s", strings.Join(rows, "\n"))
	}
	before := tab.scroll
	y := a.screenY(2)
	a.pointer(pointer{code: 0, x: a.total, y: y})
	if a.scrollDrag != nil {
		t.Fatal("hidden scrollbar started a drag while find is open")
	}
	if tab.scroll != before || a.find == nil {
		t.Fatalf("hidden scrollbar click changed state: scroll %d -> %d find=%v", before, tab.scroll, a.find != nil)
	}
	a.pointer(pointer{code: 0, x: a.total, y: y, release: true})
	if a.sel != nil {
		t.Fatal("click on the hidden scrollbar started a selection")
	}
	if len(a.active.out) != 0 {
		t.Fatalf("click on the hidden scrollbar leaked to the child: %d", len(a.active.out))
	}
	a.closeFind()
	if rows := a.repaint(t); !hasBar(rows) {
		t.Fatalf("scrollbar did not return after find closed:\n%s", strings.Join(rows, "\n"))
	}
}

func TestScrollBarYieldsToInFlightSelectionDrag(t *testing.T) {
	a, _ := scrollbarApp(t, 40, 10, 30)
	a.settings.scrolling.bar = "on"
	a.repaint(t)

	a.pointer(pointer{code: 0, x: 4, y: a.screenY(2)})
	a.pointer(pointer{code: 32, x: 12, y: a.screenY(3)})
	if a.sel == nil || !a.sel.dragging {
		t.Fatal("selection drag did not start")
	}

	// Crossing the scrollbar strip and releasing there belongs to the selection.
	a.pointer(pointer{code: 32, x: a.total, y: a.screenY(4)})
	if a.scrollDrag != nil {
		t.Fatal("scrollbar captured an in-flight selection drag")
	}
	if a.sel == nil || !a.sel.dragging {
		t.Fatal("scrollbar stole the selection drag")
	}
	a.pointer(pointer{code: 0, x: a.total, y: a.screenY(4), release: true})
	if a.scrollDrag != nil {
		t.Fatal("release on the strip started a scrollbar drag")
	}
	if a.sel != nil && a.sel.dragging {
		t.Fatal("selection drag did not finish on strip release")
	}
}
