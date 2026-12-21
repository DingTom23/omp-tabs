package main

import (
	"github.com/charmbracelet/x/ansi"
	"slices"
	"strings"
	"time"
)

// Coordinates are zero-based terminal cells, excluding the fixed tab bar.
// While a selection is visible, pin only its viewport. ConPTY keeps reading
// and the active session can finish, notify, and update the bar as usual.
type location struct{ x, y int }
type selection struct {
	lines      []string
	start, end location
	dragging   bool
}

func (s *selection) showing() bool { return s != nil && s.start != s.end }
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
	return ansi.Cut(raw, 0, left) + reset + "\x1b[48;2;59;97;147m\x1b[38;2;255;255;255m" + text + fill + reset + ansi.Cut(raw, right, width) + reset
}
func (s *selection) text(width int) string {
	lo, hi := s.bounds()
	rows := make([]string, 0, hi.y-lo.y+1)
	for y := lo.y; y <= hi.y; y++ {
		rows = append(rows, s.line(y, width, false))
	}
	return strings.Join(rows, "\r\n")
}
func (a *app) deselect() {
	if a.sel.showing() {
		a.dirty = true
	}
	a.sel = nil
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
	a.deselect()
	a.copiedUntil = time.Now().Add(time.Millisecond * 950)
	a.barDirty = true
}

func (a *app) selectionMouse(p pointer) bool {
	if a.active == nil || a.active.vt == nil {
		return false
	}
	at := location{max(0, min(a.w-1, p.x-1)), max(0, min(a.h-1, p.y-2))}
	if s := a.sel; s != nil {
		if p.code == 2 && !p.release && s.showing() {
			a.copySelection()
			return true
		}
		if s.dragging && (p.code == 32 || (p.code == 0 && p.release)) {
			was := s.showing()
			s.end = at
			s.dragging = !p.release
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
			}
			return false
		}
		if !p.release && (p.code == 0 || p.code == 64 || p.code == 65) {
			a.deselect()
		}
	}
	if p.code != 0 || p.release || p.y < 2 || p.y > a.h+1 || a.w < 1 || len(a.frames) != a.h {
		return false
	}
	t := a.active
	// Give interactive menus (/chats, model picker, etc.) their own mouse.
	if t.modes[1000] || t.modes[1002] || t.modes[1003] || t.vt.IsAltScreen() {
		return false
	}
	a.sel = &selection{lines: slices.Clone(a.frames), start: at, end: at, dragging: true}
	return false // a plain click can still toggle a command group
}
