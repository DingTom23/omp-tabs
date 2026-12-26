package main

import (
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Match the actual painted row, including a scrolled viewport. A click only
// sends a local group or notice reference. It never writes into the child console.
var commandFold = regexp.MustCompile(`[▸▾]\s+[1-9][0-9]* (?:条命令|commands|项操作|actions)\s+#([1-9][0-9]{0,8})(?:\s|$)`)

const detailRef = `(N[1-9][0-9]{0,8}|[1-9][0-9]{0,8}\.[1-9][0-9]{0,8})`

var commandItem = regexp.MustCompile(`^\s*(?:[•●·]\s*)?[▸▾]\s+#` + detailRef + `(?:\s|$)`)

// The extension's own rows end with the reference and a marker: "#12 ▸".
// Rows that OMP draws itself start with the marker instead.
var foldTail = regexp.MustCompile(`(?:^|\s)#(N?[1-9][0-9]{0,8}(?:\.[1-9][0-9]{0,8})?) ([▸▾])\s*$`)
var detailFooter = regexp.MustCompile(`^\s*╰─ #` + detailRef + `\s+`)

// Only page the last detail the user interacted with. An open detail in a
// different tab, off screen, or with a single page must not eat PgUp/PgDn.
var detailPages = regexp.MustCompile("[0-9]+–[0-9]+/[0-9]+")

// Updating a retired block can clear and replay the entire transcript. Byte
// chunks are not frames: the history length can pass through zero, or a full
// ring can discard old rows without its length changing at all.
type foldAnchor struct {
	ref          string
	row, index   int // painted pane row and absolute row in history + live screen
	footer       bool
	missingSince time.Time
	lastChange   time.Time
	lastHeight   int
	opening      time.Time // set until the clicked row shows as open
	reveal       bool      // scroll just enough to show what opened
	live         bool      // pinned at the live edge, below the history
}

func foldHeading(line string) string {
	if m := foldTail.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if m := commandItem.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if m := commandFold.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

// isDetail tells a command or a notice, which open a detail card, from a group.
func isDetail(ref string) bool { return strings.Contains(ref, ".") || strings.HasPrefix(ref, "N") }

// A group is open when its own marker points down: the one that ends the
// row, or else the first one on it.
func foldClosed(line string) bool {
	if m := foldTail.FindStringSubmatch(line); m != nil {
		return m[2] == "▸"
	}
	closed, open := strings.Index(line, "▸"), strings.Index(line, "▾")
	return closed >= 0 && (open < 0 || closed < open)
}

// While reading history, a toggled row keeps its place and opens downward,
// scrolling only as far as needed to show what opened. At the live edge the
// composer keeps the bottom row: opening any group or command lifts the rows
// above it like new output, until the clicked row reaches the top. Closing
// a group or paging a detail there keeps following the bottom.
func (a *app) pinFold(t *tab, ref string) {
	if t != a.active || t.vt.IsAltScreen() {
		return
	}
	top := max(0, t.vt.ScrollbackLen()-t.scroll-t.fill)
	if p := t.foldView; p != nil && t.scroll > 0 {
		// A second click may land while the old frame is still on screen.
		top = max(0, p.index-p.row)
	}
	for row, frame := range a.frames {
		line := ansi.Strip(frame)
		heading := foldHeading(line) == ref
		// PgUp/PgDn can target a detail whose header is above the viewport.
		m := detailFooter.FindStringSubmatch(line)
		footer := !heading && m != nil && m[1] == ref
		if !heading && !footer {
			continue
		}
		p := &foldAnchor{ref: ref, row: row, index: top + row, footer: footer, live: t.scroll == 0}
		if heading && foldClosed(line) {
			p.opening, p.reveal = time.Now().Add(3*time.Second), t.scroll > 0
			if t.scroll == 0 {
				p.row = 0
			}
		} else if t.scroll == 0 {
			return
		}
		t.foldView = p
		return
	}
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

func (t *tab) alignFold(live []string, now time.Time) bool {
	p := t.foldView
	n := t.vt.ScrollbackLen()
	text := func(i int) string {
		switch {
		case i < 0 || i >= n+len(live):
			return ""
		case i < n:
			return t.vt.Scrollback().Line(i).String()
		default:
			return ansi.Strip(live[i-n])
		}
	}
	matches := func(i int) bool {
		line := text(i)
		if p.footer {
			m := detailFooter.FindStringSubmatch(line)
			if m != nil {
				return m[1] == p.ref
			}
			// Closing from a visible footer removes it along with the
			// off-screen heading. Follow the collapsed replacement.
			return foldClosed(line) && foldHeading(line) == p.ref
		}
		return foldHeading(line) == p.ref
	}
	// Most folds only change rows below the header. Check that one row
	// first, and avoid searching a half-replayed buffer on every read.
	// A view pinned at the live edge starts outside the history.
	if (!p.live && p.index-p.row >= n) || !matches(p.index) {
		if p.missingSince.IsZero() {
			p.missingSince = now
			p.lastChange = now
		}
		if n != p.lastHeight {
			p.lastHeight, p.lastChange = n, now
		}
		// A replay can take several frames. Wait for progress to stop, but
		// don't stall on a vanished item or a continuously streaming tab.
		filling := n < t.vt.Scrollback().MaxLines() && now.Sub(p.lastChange) < 120*time.Millisecond
		if filling && now.Sub(p.missingSince) < 2*time.Second {
			return false
		}
		// A full ring usually shifts by just one or two rows. Search outward
		// from the previous index instead of walking the entire history.
		found := -1
		for d := 0; p.index-d >= 0 || p.index+d < n+len(live); d++ {
			if matches(p.index - d) {
				found = p.index - d
				break
			}
			if d > 0 && matches(p.index+d) {
				found = p.index + d
				break
			}
		}
		if found >= 0 {
			p.index = found
		} else {
			// The folded row was removed or aged out of scrollback.
			t.foldView = nil
		}
	}
	p.missingSince = time.Time{}
	if !p.opening.IsZero() && (!foldClosed(text(p.index)) || now.After(p.opening)) {
		if p.reveal && !foldClosed(text(p.index)) {
			last, head := p.index, indent(text(p.index))
			for next := text(last + 1); strings.TrimSpace(next) != "" && indent(next) > head; next = text(last + 1) {
				last++
			}
			p.row = max(0, min(p.row, p.index+len(live)-1-last))
		}
		p.opening = time.Time{}
	}
	end := max(0, n-t.fill)
	t.scroll = min(end, max(0, end-p.index+p.row))
	if t.scroll > 0 {
		t.watchHistory()
	} else if p.opening.IsZero() {
		t.bottom()
	}
	return true
}

func (a *app) pageDetail(action string) bool {
	t := a.active
	if t == nil || t.detailFocus == "" || t.vt.IsAltScreen() {
		return false
	}
	for _, frame := range a.frames {
		line := ansi.Strip(frame)
		if m := detailFooter.FindStringSubmatch(line); m != nil && m[1] == t.detailFocus && detailPages.MatchString(line) {
			a.sendFold(t, t.detailFocus+action)
			return true
		}
	}
	t.detailFocus = ""
	return false
}

// Find the owning detail even when its command row is above the viewport.
func (a *app) detailAt(row int) string {
	if row < 0 || row >= len(a.frames) {
		return ""
	}
	for j := row; j < len(a.frames) && j <= row+12; j++ {
		line := strings.TrimSpace(ansi.Strip(a.frames[j]))
		if end := detailFooter.FindStringSubmatch(line); end != nil {
			return end[1]
		}
		if !strings.HasPrefix(line, "│") && !strings.HasPrefix(line, "╭─") {
			break
		}
	}
	return ""
}

func (a *app) sendFold(t *tab, id string) {
	ref, _, _ := strings.Cut(id, ":")
	if isDetail(ref) {
		t.detailFocus = ref
	} else {
		t.detailFocus = ""
	}
	path := t.channel + ".fold"
	// The reader renames the batch before consuming it. Several scroll ticks
	// arriving in the same frame must not overwrite each other.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err == nil {
		if info, e := f.Stat(); e == nil && info.Size() > 0 {
			id = "\n" + id
		}
		_, err = f.WriteString(id)
		f.Close()
	}
	if err != nil {
		a.alert(local("无法切换命令详情，可按 Ctrl+O 查看", "Can't toggle this command. Try Ctrl+O."))
	} else {
		a.pinFold(t, ref)
	}
}

func (a *app) scrollDetail(p pointer) bool {
	if p.release || (p.code != 64 && p.code != 65) || p.y < 2 || p.y-2 >= len(a.frames) || a.active == nil || a.active.vt == nil || a.active.vt.IsAltScreen() {
		return false
	}
	row := p.y - 2
	value := strings.TrimSpace(ansi.Strip(a.frames[row]))
	if !strings.HasPrefix(value, "│") && !strings.HasPrefix(value, "╭─") && !strings.HasPrefix(value, "╰─") {
		return false
	}
	for i := row; i >= 0 && i >= row-13; i-- {
		text := strings.TrimSpace(ansi.Strip(a.frames[i]))
		if m := detailFooter.FindStringSubmatch(text); m != nil {
			if i == row && (strings.Contains(text, "上页") || strings.Contains(text, "Prev")) {
				a.sendFold(a.active, m[1]+scrollDirection(p.code))
				return true
			}
			break
		}
		if ref := foldHeading(text); isDetail(ref) && !foldClosed(text) {
			for j := row; j < len(a.frames) && j <= row+12; j++ {
				line := ansi.Strip(a.frames[j])
				if end := detailFooter.FindStringSubmatch(line); end != nil && end[1] == ref {
					if !strings.Contains(line, "上页") && !strings.Contains(line, "Prev") {
						return false
					}
					break
				}
			}
			a.sendFold(a.active, ref+scrollDirection(p.code))
			return true
		}
		if !strings.HasPrefix(text, "│") && !strings.HasPrefix(text, "╭─") {
			break
		}
	}
	return false
}
func scrollDirection(code int) string {
	if code == 64 {
		return ":up"
	}
	return ":down"
}

func (a *app) foldedAt(p pointer) string {
	y := p.y - 2
	if y < 0 || y >= len(a.frames) || a.active == nil || a.active.vt == nil || a.active.vt.IsAltScreen() {
		return ""
	}
	line := ansi.Strip(a.frames[y])
	if p.x < 1 || p.x > ansi.StringWidth(line)+1 {
		return ""
	}
	if m := detailFooter.FindStringSubmatch(line); m != nil {
		for _, b := range []struct{ label, op string }{
			{"‹ 上页", ":prev"}, {"下页 ›", ":next"}, {"‹ Prev", ":prev"}, {"Next ›", ":next"},
			{"复制全部", ":copy"}, {"Copy all", ":copy"}, {"复制预览", ":copy"}, {"Copy preview", ":copy"},
			{"已复制", ":copy"}, {"Copied", ":copy"}, {"复制失败", ":copy"}, {"Retry copy", ":copy"},
		} {
			pos := strings.Index(line, b.label)
			if pos < 0 {
				continue
			}
			start := ansi.StringWidth(line[:pos]) + 1
			if p.x >= start-1 && p.x <= start+ansi.StringWidth(b.label) {
				return m[1] + b.op
			}
		}
		return m[1]
	}
	return foldHeading(line)
}
func (a *app) handleFold(p pointer) bool {
	if a.active != nil && p.y >= 2 && !p.release && p.code == 0 {
		a.active.detailFocus = a.detailAt(p.y - 2)
	}
	if a.scrollDetail(p) {
		return true
	}
	if a.foldDown != nil {
		if p.release {
			t, id := a.foldDown, a.foldID
			a.foldDown = nil
			if p.code == 0 && t == a.active && id == a.foldedAt(p) {
				a.sendFold(t, id)
			}
			return true
		}
		if p.code >= 32 && p.code < 64 {
			return true
		}
		a.foldDown = nil
	}
	if p.code != 0 || p.release || a.closeDown != nil || a.clickBar {
		return false
	}
	if id := a.foldedAt(p); id != "" {
		a.foldDown = a.active
		a.foldID = id
		return true
	}
	return false
}
