package main

import (
	"fmt"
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

// An open detail hangs on a rail: rows starting with │, ▎ (indented >= 2),
// ▏ or ┆, then ╰ with its controls and its reference. A branch of the
// command list can run beside it. Col-0 ▎ belongs to compactUserBlock.
var detailFooter = regexp.MustCompile(`^(?:▎\s+|\s*)(?:│\s+)?╰ .*#` + detailRef + `\s*$`)

// The controls a detail shows. Each one is there only while it does something.
var detailButtons = []struct {
	op    string
	label *regexp.Regexp
}{
	{":prev", regexp.MustCompile(`↑ (?:前面 )?[0-9]+(?: 行| above)?`)},
	{":next", regexp.MustCompile(`(?:还有 )?[0-9]+(?: 行| more)? ↓`)},
	{":raw", regexp.MustCompile("原始回执|整理视图|原文|Raw receipt|Raw|Summary")},
	{":input", regexp.MustCompile("显示输入|隐藏输入|显示|隐藏|Show input|Hide input|Show|Hide")},
	{":copy", regexp.MustCompile(`复制输入|复制预览|复制失败|复制中…|已复制|复制|Copy input|Copy preview|Retry copy|Copying…|Copied|Copy`)},
}
var fullCommand = regexp.MustCompile(`^(?:▎\s+|\s*)(?:│\s+)?[│▎▏┆] (?:  (?:.* · )?(展开命令|Full command)|(收起命令|Short command))\s*$`)

// No detail is taller than this: 40 rows of output, and the command above it.
const detailRows = 56

func onRail(line string) bool {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "│") || strings.HasPrefix(trimmed, "▏") || strings.HasPrefix(trimmed, "┆") {
		return true
	}
	if strings.HasPrefix(trimmed, "▎") {
		if indent(line) >= 2 {
			return true
		}
		if strings.HasPrefix(line, "▎ ") {
			rest := strings.TrimSpace(line[len("▎"):])
			if strings.HasPrefix(rest, "│") || strings.HasPrefix(rest, "▏") || strings.HasPrefix(rest, "┆") || strings.HasPrefix(rest, "▎") {
				return true
			}
		}
		if strings.HasPrefix(trimmed, "▎ $ ") || strings.HasPrefix(trimmed, "▎   ") || fullCommand.MatchString(line) {
			return true
		}
	}
	return false
}

func detailCan(footer, op string) bool {
	for _, b := range detailButtons {
		if b.op == op {
			return b.label.MatchString(footer)
		}
	}
	return false
}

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
	if !strings.ContainsRune(line, '#') || !strings.ContainsAny(line, "▸▾") {
		return ""
	}
	if onRail(line) || strings.HasPrefix(strings.TrimSpace(line), "⎿") {
		return "" // output of a command, whatever it looks like
	}
	// Look headings start in the dot column or two cells in. Continuation
	// lines of output previews start at least four cells in.
	if m := foldTail.FindStringSubmatch(line); m != nil && indent(line) < 4 {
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
	// The search bar takes the pane's first row and shifts the window by
	// find.delta, so a frame row maps to a different pane row while searching.
	findOn := a.find != nil && a.find.tab == t
	for row, frame := range a.frames {
		paneRow := row
		if findOn {
			if row == 0 {
				continue // the search bar
			}
			paneRow = row - 1 + a.find.delta
		}
		line := a.paneText(frame)
		heading := foldHeading(line) == ref
		// PgUp/PgDn can target a detail whose header is above the viewport.
		m := detailFooter.FindStringSubmatch(line)
		footer := !heading && m != nil && m[1] == ref
		if !heading && !footer {
			continue
		}
		p := &foldAnchor{ref: ref, row: paneRow, index: top + paneRow, footer: footer, live: t.scroll == 0}
		if heading && foldClosed(line) {
			p.opening, p.reveal = time.Now().Add(3*time.Second), t.scroll > 0
			if t.scroll == 0 {
				p.row = 0
			}
		} else if t.scroll == 0 {
			return
		}
		t.foldView = p
		t.foldReplay, t.foldProgress, t.foldTail = time.Time{}, time.Time{}, ""
		return
	}
}

func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// paneText returns a painted pane row as plain text without the right-hand
// scrollbar strip. Fold matchers anchor at the end of the line, so the strip's
// "│"/"┃" glyphs must not hide a heading, footer or button while the bar is
// visible (auto mode shows it as soon as the user scrolls into history).
func (a *app) paneText(frame string) string {
	plain := ansi.Strip(frame)
	if a.scrollCols > 0 && a.w > 0 {
		plain = ansi.Truncate(plain, a.w, "")
	}
	return plain
}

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
		// don't stall on a vanished item or a continuously streaming tab. On a
		// full ring the length cannot grow, so progress comes from writes that
		// changed the tail after an ED3 clear.
		replayRecent := !t.foldReplay.IsZero() && now.Sub(t.foldReplay) < 2*time.Second
		filling := n < t.vt.Scrollback().MaxLines() && now.Sub(p.lastChange) < 120*time.Millisecond ||
			replayRecent && !t.foldProgress.IsZero() && now.Sub(t.foldProgress) < 120*time.Millisecond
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
			t.foldReplay = time.Time{}
		} else if replayRecent && now.Sub(p.missingSince) < 2*time.Second {
			// A chunked replay has not reached the clicked row yet; keep the
			// previous frame and the anchor instead of dropping it for good.
			return false
		} else {
			// The folded row was removed or aged out of scrollback.
			t.foldView = nil
			t.foldReplay, t.foldProgress, t.foldTail = time.Time{}, time.Time{}, ""
		}
	}
	p.missingSince = time.Time{}
	if !p.opening.IsZero() && (!foldClosed(text(p.index)) || now.After(p.opening)) {
		if p.reveal && !foldClosed(text(p.index)) {
			last, head := p.index, indent(text(p.index))
			if isDetail(p.ref) {
				for last-p.index < detailRows && onRail(text(last+1)) && !detailFooter.MatchString(text(last+1)) {
					last++
				}
				last++
			} else {
				for next := text(last + 1); strings.TrimSpace(next) != "" && indent(next) > head; next = text(last + 1) {
					last++
				}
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

// PgUp and PgDn page the last detail the user interacted with. One in a
// different tab, off screen or shown in full must not eat them.
func (a *app) pageDetail(action string) bool {
	t := a.active
	if t == nil || t.detailFocus == "" || t.vt.IsAltScreen() {
		return false
	}
	for _, frame := range a.frames {
		line := a.paneText(frame)
		if m := detailFooter.FindStringSubmatch(line); m != nil && m[1] == t.detailFocus && (detailCan(line, ":prev") || detailCan(line, ":next")) {
			a.sendFold(t, t.detailFocus+action)
			return true
		}
	}
	// A collapsed heading with the same reference means the detail is closed;
	// leftover rail rows from a stale frame must not swallow paging keys.
	for _, frame := range a.frames {
		line := a.paneText(frame)
		if foldHeading(line) == t.detailFocus && foldClosed(line) {
			t.detailFocus = ""
			return false
		}
	}
	// The footer can sit above or below the viewport while the rail rows are
	// visible. Keep paging the focused detail; the extension clamps at its ends.
	above, below := false, false
	for _, frame := range a.frames {
		line := a.paneText(frame)
		if strings.TrimSpace(line) == "" {
			continue
		}
		above = onRail(line)
		break
	}
	for i := len(a.frames) - 1; i >= 0; i-- {
		line := a.paneText(a.frames[i])
		if strings.TrimSpace(line) == "" {
			continue
		}
		below = onRail(line)
		break
	}
	if action == ":next" && below || action == ":prev" && above {
		a.sendFold(t, t.detailFocus+action)
		return true
	}
	t.detailFocus = ""
	return false
}

// detailAt finds the detail whose rail is on this row, by its last row. The
// heading may be above the viewport.
func (a *app) detailAt(row int) (ref, footer string) {
	if row < 0 || row >= len(a.frames) {
		return "", ""
	}
	for j := row; j < len(a.frames) && j <= row+detailRows; j++ {
		line := a.paneText(a.frames[j])
		if end := detailFooter.FindStringSubmatch(line); end != nil {
			return end[1], line
		}
		if !onRail(line) {
			break
		}
	}
	if onRail(a.paneText(a.frames[row])) {
		return a.frameCardRef(row), ""
	}
	return "", ""
}

func (a *app) sendFold(t *tab, id string) {
	a.syncCardIndex(t)
	ref, _, _ := strings.Cut(id, ":")
	id = t.foldPacket(ref, id)
	if id == "" {
		return
	}
	t.cancelReadingReplay()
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

// The wheel moves a detail only while it has more to show that way. At its
// end, and over one that is shown in full, it scrolls the conversation.
func (a *app) scrollDetail(p pointer) bool {
	step := a.settings.scrolling.detailLines()
	if step == 0 || p.release || (p.code != 64 && p.code != 65) || p.y <= a.barRows() || a.paneY(p.y) >= len(a.frames) || a.active == nil || a.active.vt == nil || a.active.vt.IsAltScreen() {
		return false
	}
	ref, footer := a.detailAt(a.paneY(p.y))
	op, button := ":down", ":next"
	if p.code == 64 {
		op, button = ":up", ":prev"
	}
	if ref == "" {
		return false
	}
	if footer != "" && !detailCan(footer, button) {
		return false
	}
	// Without the footer in view the wheel pages the detail in that direction;
	// the extension clamps the offset at either end.
	a.sendFold(a.active, fmt.Sprint(ref, op, step))
	return true
}

func (a *app) foldedAt(p pointer) string {
	y := a.paneY(p.y)
	if y < 0 || y >= len(a.frames) || a.active == nil || a.active.vt == nil || a.active.vt.IsAltScreen() {
		return ""
	}
	line := a.paneText(a.frames[y])
	if p.x < 1 || p.x > ansi.StringWidth(line) {
		return ""
	}
	if m := detailFooter.FindStringSubmatch(line); m != nil {
		for _, b := range detailButtons {
			at := b.label.FindStringIndex(line)
			if at == nil {
				continue
			}
			start := ansi.StringWidth(line[:at[0]]) + 1
			if p.x >= start && p.x < start+ansi.StringWidth(line[at[0]:at[1]]) {
				return m[1] + b.op
			}
		}
		return m[1]
	}
	if m := fullCommand.FindStringSubmatchIndex(line); m != nil {
		at, end := max(m[2], m[4]), max(m[3], m[5])
		if ref, _ := a.detailAt(y); ref != "" && p.x > ansi.StringWidth(line[:at]) && p.x <= ansi.StringWidth(line[:end]) {
			return ref + ":cmd"
		}
	}
	return foldHeading(line)
}
func (a *app) handleFold(p pointer) bool {
	if a.active != nil && a.active.vt != nil && !p.release && p.code == 0 && p.y > a.barRows() && !a.active.vt.IsAltScreen() && a.closeDown == nil && !a.clickBar {
		// A press selects the card under the pointer (or clears the selection
		// on an ordinary row) so Ctrl+O can toggle the card just clicked.
		a.clickCardFocus(p)
	}
	if a.active != nil && p.y > a.barRows() && !p.release && p.code == 0 {
		a.active.detailFocus, _ = a.detailAt(a.paneY(p.y))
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
