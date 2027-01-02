package main

import (
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// uvLineWidth returns a scrollback line's display width from its cell widths.
// Rendering writes each cell verbatim and skips zero cells, so summing the
// cells yields the same width as measuring the rendered ANSI string.
func uvLineWidth(line uv.Line) int {
	w := 0
	for i := range line {
		w += line[i].Width
	}
	return w
}

// A slim transcript scrollbar sits in two reserved columns at the right edge:
// one blank gap and one track column. The launcher draws it itself so the
// conversation keeps its full width and the bar never depends on OMP output.
const (
	scrollBarStripCols = 2
	scrollBarMinPane   = 20
)

// scrollBarDrag captures the pointer while the thumb is dragged.
type scrollBarDrag struct {
	grab int // pointer row offset inside the thumb
}

type scrollBarGeom struct {
	thumbStart, thumbEnd int
	maxScroll            int
}

// scrollBarReserve computes how many columns fit must leave for the bar.
func (a *app) scrollBarReserve(paneW int) int {
	if a.settings.scrolling.barMode() == "off" || paneW < scrollBarMinPane {
		return 0
	}
	if a.total > 0 && a.side.width >= a.total {
		return 0
	}
	return scrollBarStripCols
}

// scrollBarGeometry locates the thumb for the active pane. whileDragging keeps
// the bar visible when a drag reaches the bottom in auto mode.
func (a *app) scrollBarGeometry(t *tab, whileDragging bool) (scrollBarGeom, bool) {
	if a.scrollCols <= 0 || t == nil || t.vt == nil || a.h <= 0 || a.w <= 0 {
		return scrollBarGeom{}, false
	}
	if a.page != nil || a.frontPrompt() != nil || a.rename != nil || a.modelPick != nil || a.switcher != nil || a.menu != nil || a.find != nil {
		return scrollBarGeom{}, false
	}
	if a.subviewActive(t) || t.vt.IsAltScreen() {
		return scrollBarGeom{}, false
	}
	mode := a.settings.scrolling.barMode()
	if mode == "off" {
		return scrollBarGeom{}, false
	}
	sb := t.vt.ScrollbackLen()
	maxScroll := sb - t.fill
	if maxScroll <= 0 {
		return scrollBarGeom{}, false
	}
	if mode == "auto" && t.scroll <= 0 && !whileDragging {
		return scrollBarGeom{}, false
	}
	top := maxScroll - max(0, min(maxScroll, t.scroll))
	start, end, ok := scrollThumb(top, a.h, sb+a.h-t.fill)
	if !ok {
		return scrollBarGeom{}, false
	}
	return scrollBarGeom{thumbStart: start, thumbEnd: end, maxScroll: maxScroll}, true
}

// scrollBarRow renders the reserved strip for one pane row. Hidden strips are
// still painted blank so a previous thumb cannot linger.
func (a *app) scrollBarRow(y int, g scrollBarGeom, on bool) string {
	if !on {
		return reset + "  "
	}
	if y >= g.thumbStart && y < g.thumbEnd {
		style := scrollThumbColor
		if a.scrollHover || a.scrollDrag != nil {
			style = accent
		}
		return reset + " " + style + "┃" + reset
	}
	return reset + " " + panelEdge + "│" + reset
}

// withScrollBar pads the row to the content width and appends the strip.
// known is the row's display width when the caller already knows it (for
// example straight from terminal cell widths), or a negative value to fall
// back to measuring the styled string.
func (a *app) withScrollBar(line string, y int, g scrollBarGeom, on bool, known int) string {
	if a.scrollCols <= 0 {
		return line
	}
	w := known
	if w < 0 {
		w = ansi.StringWidth(line)
	}
	if w > a.w {
		line, w = cutWidthMeasured(line, a.w, "", w)
	}
	if w < a.w {
		line += reset + strings.Repeat(" ", a.w-w)
	}
	return line + a.scrollBarRow(y, g, on)
}

// scrollBarTrackAt reports whether the pointer hovers the visible track.
func (a *app) scrollBarTrackAt(p pointer) bool {
	if a.scrollCols <= 0 || a.onBar(p.y) || p.x != a.total {
		return false
	}
	row := a.paneY(p.y)
	if row < 0 || row >= a.h {
		return false
	}
	_, ok := a.scrollBarGeometry(a.active, false)
	return ok
}

func (a *app) setScrollBarHover(hit bool) {
	if a.scrollHover == hit {
		return
	}
	a.scrollHover = hit
	a.dirty = true
}

// scrollBarMouse drives the right-hand scrollbar. A left press on the visible
// track jumps the thumb under the pointer and captures the pointer until the
// button is released; the reserved strip never clicks through to the pane.
func (a *app) scrollBarMouse(p pointer) bool {
	if a.scrollDrag != nil {
		if p.release {
			a.scrollDrag = nil
			a.dirty = true
			return true
		}
		if p.code == 32 || p.code == 0 {
			a.dragScrollBarTo(p)
			return true
		}
		if p.code == 64 || p.code == 65 {
			return true // keep capture across wheel ticks
		}
		// Another button or pointer report means the captured drag is over;
		// releasing here keeps a lost/unusual release from sticking forever.
		a.scrollDrag = nil
		a.dirty = true
		return true
	}
	if a.scrollCols <= 0 || a.onBar(p.y) || p.x <= a.panelOffset()+a.w {
		return false
	}
	if a.sel != nil && a.sel.dragging {
		return false // let an in-flight text selection reach its release
	}
	if p.code == 64 || p.code == 65 {
		return false // the wheel still scrolls the conversation
	}
	if p.release || p.code != 0 {
		return true
	}
	row := a.paneY(p.y)
	if row < 0 || row >= a.h || p.x != a.total {
		return true
	}
	g, ok := a.scrollBarGeometry(a.active, false)
	if !ok {
		return true
	}
	a.deselect()
	grab := row - g.thumbStart
	if grab < 0 || grab >= g.thumbEnd-g.thumbStart {
		grab = (g.thumbEnd - g.thumbStart) / 2
	}
	a.scrollDrag = &scrollBarDrag{grab: grab}
	a.dragScrollBarTo(p)
	return true
}

// dragScrollBarTo maps the captured pointer row back to a reading position.
func (a *app) dragScrollBarTo(p pointer) {
	t := a.active
	g, ok := a.scrollBarGeometry(t, true)
	if !ok || a.scrollDrag == nil {
		return
	}
	row := max(0, min(a.h-1, a.paneY(p.y)))
	thumbLen := max(1, g.thumbEnd-g.thumbStart)
	travel := a.h - thumbLen
	grab := min(max(0, a.scrollDrag.grab), thumbLen-1)
	top := max(0, min(travel, row-grab))
	target := g.maxScroll
	if travel > 0 {
		contentTop := (top*g.maxScroll + travel/2) / travel
		target = g.maxScroll - contentTop
	}
	a.scrollTo(t, target)
}
