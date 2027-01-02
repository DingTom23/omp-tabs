package main

import (
	"github.com/charmbracelet/x/ansi"
	"slices"
	"strings"
	"time"
)

// Coordinates address the frozen transcript, excluding the tab bar. The
// terminal keeps receiving output while the selection moves independently.
type location struct{ x, y int }
type selection struct {
	lines      []string
	start, end location
	dragging   bool
	top        int
	pinned     bool
	kept       bool // rows taken over from the selection this press replaced
	edge       int
	next       time.Time
	// Geometry captured at press time so output arriving before the first
	// drag motion cannot shift the frozen frame.
	pressed                          bool
	pressTop, pressBelow, pressEvict int
	panned                           bool
	pinScrollback, pinEvict          int
}

func (s *selection) showing() bool { return s != nil && s.start != s.end }
func (s *selection) visible() bool { return s != nil && (s.pinned || s.showing()) }

// A click needs only the visible frame. Once a drag begins, capture the
// adjoining rows as well. CVT reuses the scrollback's cells when it fills.
func (a *app) pinSelection() {
	s, t := a.sel, a.active
	if s == nil || s.pinned || t == nil || t.vt == nil {
		return
	}
	s.pinned = true
	t.foldView = nil
	n := t.vt.ScrollbackLen()
	s.pinScrollback = n
	s.pinEvict = t.evicted
	below := min(t.scroll, n)
	top := max(0, n-below-t.fill)
	frame := s.lines
	drop := 0
	if s.pressed {
		// Anchor the press-time frame against the current scrollback. A full
		// ring keeps its length while its oldest rows disappear, so the
		// eviction count moves the origin too.
		evicted := max(0, t.evicted-s.pressEvict)
		top = s.pressTop - evicted
		if top < 0 {
			drop = min(-top, len(frame))
			top = 0
		}
		frame = frame[drop:]
		below = s.pressBelow
	}
	if top == 0 && below == 0 && drop == 0 {
		return
	}
	// Keep the on-screen part exactly as painted, including the live dock.
	firstBelow := top + len(frame)
	rows := make([]string, firstBelow+below)
	copy(rows[top:], frame)
	for i := 0; i < n && i < len(rows); i++ {
		if i >= top && i < firstBelow {
			continue
		}
		rows[i] = cut(t.vt.Scrollback().Line(i).Render(), a.w)
	}
	if below > 0 {
		screen := strings.Split(t.vt.Render(), "\n")
		t.layoutDock(screen, a.w)
		for i := max(n, firstBelow); i < len(rows) && i-n < len(screen); i++ {
			rows[i] = strings.TrimSuffix(screen[i-n], "\r")
		}
	}
	s.lines = rows
	s.top = top
	s.start.y = max(0, s.start.y-drop) + top
	s.end.y = max(0, s.end.y-drop) + top
}

func (a *app) panSelection(delta int) {
	a.pinSelection()
	s := a.sel
	old := s.top
	s.top = max(0, min(len(s.lines)-a.h, s.top+delta))
	if s.top != old {
		s.panned = true
	}
	s.end.y += s.top - old
	a.foldDown = nil
	a.dirty = true
}

func (a *app) selectionTick(now time.Time) {
	s := a.sel
	if s == nil || !s.dragging || s.edge == 0 || now.Before(s.next) {
		return
	}
	s.next = now.Add(65 * time.Millisecond)
	a.panSelection(s.edge)
}
func (s *selection) bounds() (location, location) {
	lo, hi := s.start, s.end
	if lo.y > hi.y || lo.y == hi.y && lo.x > hi.x {
		lo, hi = hi, lo
	}
	return lo, hi
}

// Whenever either edge lands inside a wide grapheme, keep the whole grapheme.
// Indexing runes or UTF-8 bytes breaks CJK, emoji and combined accents.
func selectCells(line string, left, right int) (string, int, int) {
	plain := ansi.Strip(line)
	x := 0
	for rest := plain; len(rest) > 0; {
		cluster, width := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
		if len(cluster) == 0 {
			break
		}
		if x < left && left < x+width {
			left = x
		}
		if x < right && right < x+width {
			right = x + width
		}
		x += width
		if x >= right {
			break
		}
		rest = rest[len(cluster):]
	}
	return ansi.Cut(plain, left, right), left, right
}

func (s *selection) line(y, width int, highlight bool) string {
	raw := s.lines[y]
	lo, hi := s.bounds()
	if y < lo.y || y > hi.y {
		return raw
	}
	left, right := 0, width
	if y == lo.y {
		left = lo.x
	}
	if y == hi.y {
		right = hi.x + 1
	}
	text, left, right := selectCells(raw, left, right)
	if !highlight {
		return strings.TrimRight(text, " ")
	}
	fill := strings.Repeat(" ", max(0, right-left-ansi.StringWidth(text)))
	return ansi.Cut(raw, 0, left) + reset + selectionStyle + text + fill + reset + ansi.Cut(raw, right, width) + reset
}

var selectionStyle = "\x1b[48;2;59;97;147m\x1b[38;2;255;255;255m"

func (s *selection) text(width int) string {
	lo, hi := s.bounds()
	rows := make([]string, 0, hi.y-lo.y+1)
	for y := lo.y; y <= hi.y; y++ {
		rows = append(rows, s.line(y, width, false))
	}
	return strings.Join(rows, "\r\n")
}
func (a *app) deselect() {
	if a.sel.visible() {
		a.dirty = true
	}
	a.sel = nil
}

func (a *app) syncScrollToSelection() {
	s, t := a.sel, a.active
	if s == nil || t == nil || t.vt == nil || t.vt.IsAltScreen() || a.h <= 0 {
		return
	}
	t.foldView = nil
	t.rebuild = nil
	t.cancelReadingReplay()
	if !s.panned && t.scroll == 0 {
		return
	}
	n := t.vt.ScrollbackLen()
	end := max(0, n-t.fill)
	distFromBottom := max(0, len(s.lines)-a.h-s.top)
	wantScroll := 0
	if s.pinned {
		if distFromBottom == 0 && n == s.pinScrollback && t.evicted == s.pinEvict {
			wantScroll = 0
		} else {
			pushed := max(0, (n-s.pinScrollback)+max(0, t.evicted-s.pinEvict))
			wantScroll = max(0, min(end, distFromBottom+pushed))
		}
	} else {
		wantScroll = max(0, min(end, t.scroll))
	}
	hi := min(len(s.lines), s.top+min(8, a.h))
	var sample []string
	hasNonBlank := false
	for i := s.top; i < hi; i++ {
		plain := strings.TrimRight(ansi.Strip(s.lines[i]), " ")
		sample = append(sample, plain)
		if strings.TrimSpace(plain) != "" {
			hasNonBlank = true
		}
	}
	if hasNonBlank {
		rows := findScanLines(t)
		wantTop := max(0, end-wantScroll)
		scoreAt := func(top int) int {
			score := 0
			for i, line := range sample {
				if strings.TrimSpace(line) == "" {
					continue
				}
				if top+i < len(rows) && rows[top+i] == line {
					score += len(sample) - i
				}
			}
			return score
		}
		if scoreAt(wantTop) == 0 {
			best, bestScore := wantTop, 0
			for top := 0; top <= end; top++ {
				sc := scoreAt(top)
				if sc > bestScore || (sc == bestScore && sc > 0 && max(top-wantTop, wantTop-top) < max(best-wantTop, wantTop-best)) {
					best, bestScore = top, sc
				}
			}
			if bestScore > 0 {
				wantScroll = end - best
			}
		}
	}
	if wantScroll <= 0 {
		t.bottom()
	} else {
		t.scroll = min(end, wantScroll)
		t.watchHistory()
	}
}

func (a *app) copySelection() {
	if !a.sel.showing() {
		return
	}
	text := a.sel.text(a.w)
	if strings.TrimSpace(text) == "" {
		a.deselect()
		return
	}
	if err := a.clipboard(text); err != nil {
		a.alert(local("剪贴板暂时不可用，选区已保留，请重试", "Clipboard busy. Selection kept. Please retry."))
		return
	}
	a.syncScrollToSelection()
	a.deselect()
	a.copiedUntil = time.Now().Add(time.Millisecond * 950)
	a.barDirty = true
}

func (a *app) selectionMouse(p pointer) bool {
	if a.active == nil || a.active.vt == nil {
		return false
	}
	at := location{max(0, min(a.w-1, p.x-1)), max(0, min(a.h-1, a.paneY(p.y)))}
	var panned *selection
	if s := a.sel; s != nil {
		if p.code == 2 && !p.release && s.showing() {
			s.dragging = false
			a.copySelection()
			return true
		}
		if s.dragging && !p.release && (p.code == 64 || p.code == 65) {
			s.edge = 0
			s.end = location{at.x, s.top + at.y}
			step := min(a.settings.scrolling.lines(), max(1, a.h-1))
			if p.code == 64 {
				step = -step
			}
			a.panSelection(step)
			return true
		}
		if s.dragging && (p.code == 32 || (p.code == 0 && p.release)) {
			// Kept rows alone don't make this a drag. A click still reaches folds.
			was := s.visible() && !s.kept
			at.y += s.top
			s.end = at
			if s.showing() {
				s.kept = false
			}
			s.dragging = !p.release
			if p.release {
				s.edge = 0
			}
			if !p.release && (s.showing() || was) {
				a.pinSelection()
				edge := 0
				if p.y <= a.barRows()+1 {
					edge = -1
				} else if p.y >= a.h+a.barRows() {
					edge = 1
				}
				if edge != s.edge {
					s.edge = edge
					s.next = time.Now().Add(300 * time.Millisecond)
				}
			}
			a.dirty = true
			if was || s.showing() {
				a.foldDown = nil
				if p.release && !s.showing() {
					a.deselect()
				}
				return true
			}
			if p.release {
				a.deselect()
				if !s.kept && !s.pinned && p.code == 0 && (a.subWidgetClick(p, s.lines) || a.clickAgentRow(s.lines, p)) {
					return true
				}
			}
			return false
		}
		if !p.release && (p.code == 0 || p.code == 64 || p.code == 65) {
			if p.code == 0 && s.pinned {
				panned = s
			}
			a.deselect()
		}
	}
	if p.code != 0 || p.release || p.y <= a.barRows() || p.y > a.barRows()+a.h || a.w < 1 || len(a.frames) != a.h {
		return false
	}
	t := a.active
	// Give interactive menus (/chats, model picker, etc.) their own mouse.
	if t.modes[1000] || t.modes[1002] || t.modes[1003] || t.vt.IsAltScreen() {
		return false
	}
	if panned != nil {
		// The pane shows the rows the previous selection was moved to, not
		// the live view. Start on those rows and keep the pane where it is.
		at.y += panned.top
		a.sel = &selection{
			lines: panned.lines, top: panned.top, pinned: true, kept: true,
			start: at, end: at, dragging: true,
			panned: panned.panned, pinScrollback: panned.pinScrollback, pinEvict: panned.pinEvict,
		}
		return false
	}
	n := t.vt.ScrollbackLen()
	below := min(t.scroll, n)
	top := max(0, n-below-t.fill)
	a.sel = &selection{lines: slices.Clone(a.frames), start: at, end: at, dragging: true,
		pressed: true, pressTop: top, pressBelow: below, pressEvict: t.evicted}
	if a.activity.tab == t {
		a.sel.lines[a.h-1] = a.activity.underneath
	}
	a.restoreGirlUnderneath(t, a.sel.lines)
	return false // a plain click can still toggle a command group
}
