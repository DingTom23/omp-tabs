package main

import (
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Card-level focus: one foldable card in the conversation can be selected,
// highlighted in place and toggled on its own with Ctrl+O instead of asking
// OMP to expand every fold in the transcript. The ref is the same one the
// extension and the mouse use: a group like "12" or a detail like "12.1" or
// "N5".
const (
	prevCard = -18
	nextCard = -19
)

// cardFocusBG is a whisper-subtle dark slate band behind keyboard-focused
// card rows (Alt+F7/F8). Mouse hover uses a borderless foreground + left-bar
// highlight (paintCardHover) with no full-width background block.
var (
	cardFocusBG   = "\x1b[48;2;26;32;44m"
	cardFocusBar  = accent + "▎\x1b[39m"
	cardHoverText = "\x1b[38;2;232;238;246m"
	cardHoverTail = accent + "\x1b[1m"
)

// SGR sequence matcher used by reapplyCardFocusBG.
var cardFocusSGR = regexp.MustCompile(`\x1b\[([0-9;]*)m`)

// sgrResetsCardFocusBG reports whether an SGR parameter list clears the
// background without setting a new explicit background later in the sequence.
// Color payload bytes in 38;5;n, 38;2;r;g;b, 48;5;n and 48;2;r;g;b are skipped
// so RGB channels equal to 0 or 49 are never mistaken for resets.
func sgrResetsCardFocusBG(params string) bool {
	if params == "" {
		return true
	}
	parts := strings.Split(params, ";")
	resets := false
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		switch p {
		case "", "0", "49":
			resets = true
		case "38", "48":
			if p == "48" {
				resets = false
			}
			if i+1 < len(parts) {
				switch parts[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				}
			}
		case "40", "41", "42", "43", "44", "45", "46", "47",
			"100", "101", "102", "103", "104", "105", "106", "107":
			resets = false
		}
	}
	return resets
}

func reapplyCardFocusBG(s string) string {
	return cardFocusSGR.ReplaceAllStringFunc(s, func(seq string) string {
		params := seq[2 : len(seq)-1]
		if sgrResetsCardFocusBG(params) {
			return seq + cardFocusBG
		}
		return seq
	})
}

// cardFocusable reports whether card focus navigation and the local Ctrl+O
// act on t right now: the tab is in front on the normal screen and no modal,
// settings page, subsession view or rename is over it.
func (a *app) cardFocusable(t *tab) bool {
	if t == nil || t.vt == nil || t != a.active || t.dormant || t.vt.IsAltScreen() {
		return false
	}
	if a.page != nil || a.rename != nil || a.modelPick != nil || a.switcher != nil || a.menu != nil || a.find != nil {
		return false
	}
	if a.subviewActive(t) || a.activePrompt() != nil || a.shown != nil {
		return false
	}
	if a.side.focus || a.side.open && a.side.width == a.total {
		return false
	}
	return true
}

// setCardFocus records the selected card ref and repaints when it changes.
func (a *app) setCardFocus(t *tab, ref string) {
	if t == nil || t.cardFocus == ref {
		return
	}
	t.cardFocus = ref
	a.dirty = true
}

// setCardHover records the mouse-hovered foldable card ref and repaints only
// when the hovered card actually changes.
func (a *app) setCardHover(t *tab, ref string) {
	if t == nil || t.cardHover == ref {
		return
	}
	t.cardHover = ref
	a.dirty = true
}

func isHoverPointer(p pointer) bool {
	return !p.release && (p.code&32) != 0 && (p.code&3) == 3
}

// updateCardHover resolves which foldable card sits under the mouse cursor
// without forwarding hover noise or disturbing text selection/overlays.
func (a *app) updateCardHover(p pointer) {
	t := a.active
	if t == nil {
		return
	}
	if !a.cardFocusable(t) || a.sel.visible() || a.clickBar || a.onBar(p.y) || p.x <= a.panelOffset() {
		a.setCardHover(t, "")
		return
	}
	row := a.paneY(p.y)
	if row < 0 || row >= len(a.frames) {
		a.setCardHover(t, "")
		return
	}
	plain := ansi.Strip(a.frames[row])
	if ref := foldHeading(plain); ref != "" {
		a.setCardHover(t, ref)
		return
	}
	if m := detailFooter.FindStringSubmatch(plain); m != nil {
		a.setCardHover(t, m[1])
		return
	}
	if onRail(plain) {
		if ref := a.frameCardRef(row); ref != "" {
			a.setCardHover(t, ref)
			return
		}
	}
	a.setCardHover(t, "")
}

type foldHit struct {
	row int
	ref string
}

// cardHits lists every foldable card heading in the tab's scrollback and live
// screen, top to bottom, using the same heading rules as clicks.
func cardHits(t *tab) []foldHit {
	if t == nil || t.vt == nil {
		return nil
	}
	rows, _, _ := t.hits.refresh(t)
	hits := make([]foldHit, 0, 8)
	for row, line := range rows {
		if ref := foldHeading(line); ref != "" {
			hits = append(hits, foldHit{row: row, ref: ref})
		}
	}
	return hits
}

// cardHitIndex returns the index of the hit showing ref, preferring one in
// the visible rows, or -1.
func cardHitIndex(hits []foldHit, ref string, top, bottom int) int {
	first := -1
	for i, h := range hits {
		if h.ref != ref {
			continue
		}
		if h.row >= top && h.row <= bottom {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return first
}

// moveCardFocus selects the previous (-1) or next (+1) foldable card and
// scrolls the pane so it is visible. With nothing selected, nextCard picks
// the first card from the top of the viewport down and prevCard the last one
// from the bottom up.
func (a *app) moveCardFocus(dir int) {
	t := a.active
	if !a.cardFocusable(t) || a.h <= 0 {
		return
	}
	hits := cardHits(t)
	if len(hits) == 0 {
		a.setCardFocus(t, "")
		return
	}
	top := a.findTopRow(t)
	bottom := top + a.h - 1
	current := -1
	if t.cardFocus != "" {
		current = cardHitIndex(hits, t.cardFocus, top, bottom)
	}
	target := -1
	switch {
	case current >= 0 && dir > 0:
		if current+1 < len(hits) {
			target = current + 1
		}
	case current >= 0:
		if current > 0 {
			target = current - 1
		}
	case dir > 0:
		for i, h := range hits {
			if h.row >= top {
				target = i
				break
			}
		}
	default:
		for i := len(hits) - 1; i >= 0; i-- {
			if hits[i].row <= bottom {
				target = i
				break
			}
		}
	}
	if target < 0 {
		return
	}
	hit := hits[target]
	a.setCardFocus(t, hit.ref)
	a.scrollCardIntoView(t, hit.row)
}

// scrollCardIntoView leaves the view alone while the card heading sits
// comfortably inside it; otherwise it scrolls so the heading lands a third of
// the way down, like search does (without the search bar's row).
func (a *app) scrollCardIntoView(t *tab, row int) {
	if t == nil || t.vt == nil || t.vt.IsAltScreen() {
		return
	}
	n := t.vt.ScrollbackLen()
	top := a.findTopRow(t)
	height := max(1, a.h)
	margin := 0
	if height >= 7 {
		margin = 1
	}
	if row >= top+margin && row <= top+height-1-margin {
		return
	}
	fill := max(0, min(t.fill, n))
	maxScroll := max(0, n-fill)
	target := max(0, height/3)
	if height >= 3 && target < 1 {
		target = 1
	}
	base := row - n + fill
	if row >= n {
		display := t.dock.visibleY(row - n)
		if display < 0 {
			return
		}
		base = display + fill
	}
	t.scroll = max(0, min(maxScroll, target-base))
	t.cancelReadingReplay()
	t.foldView = nil
	t.detailFocus = ""
	t.scrollEsc = time.Time{}
	t.rebuild = nil
	if t.scroll > 0 {
		t.watchHistory()
	} else {
		t.bottom()
	}
	a.dirty = true
}

// cardFocusMask marks the content pane rows (0-based in the pane window)
// that belong to the focused card: its heading row, plus the rail rows and
// footer of an open detail.
func (a *app) cardFocusMask(t *tab, live []string, visibleHistory int) map[int]bool {
	if t == nil {
		return nil
	}
	return a.cardRefMask(t, t.cardFocus, live, visibleHistory)
}

func (a *app) cardHoverMask(t *tab, live []string, visibleHistory int) map[int]bool {
	if t == nil || t.cardHover == "" || t.cardHover == t.cardFocus {
		return nil
	}
	return a.cardRefMask(t, t.cardHover, live, visibleHistory)
}

func (a *app) cardRefMask(t *tab, ref string, live []string, visibleHistory int) map[int]bool {
	if t == nil || t.vt == nil || ref == "" || t.vt.IsAltScreen() || a.h <= 0 {
		return nil
	}
	n := t.vt.ScrollbackLen()
	rows := make([]string, a.h)
	for p := range rows {
		switch {
		case p < visibleHistory:
			index := n - visibleHistory + p
			if index >= 0 && index < n {
				if line := t.vt.Scrollback().Line(index); line != nil {
					rows[p] = ansi.Strip(cut(line.Render(), a.w))
				}
			}
		default:
			source := p - visibleHistory
			if source >= 0 && source < len(live) {
				rows[p] = ansi.Strip(strings.TrimSuffix(live[source], "\r"))
			}
		}
	}
	// A finished live group can close while its selected child is idle.
	// Move the highlight to the visible parent immediately.
	if parent, _, child := strings.Cut(ref, "."); child && a.find == nil {
		for _, line := range rows {
			if foldClosed(line) && foldHeading(line) == parent {
				ref = parent
				a.setCardFocus(t, ref)
				t.detailFocus = ""
				break
			}
		}
	}
	context, offset := t.withCardContext(rows, visibleHistory)
	mark := map[int]bool{}
	for p := range rows {
		if findCardRef(context, offset+p) == ref {
			mark[p] = true
		}
	}
	return mark
}

// paintCardFocus renders a borderless focus highlight on one content row:
// col 0 gets the solid accent bar (`cardFocusBar`) when leading space exists,
// heading text lifts subtly with `#ref` in bold accent, and detail rails
// light up in accent — never painting a full-width dark background slab.
func paintCardFocus(line string, width int) string {
	if width <= 0 {
		return line
	}
	clipped := ansi.Cut(line, 0, width)
	plain := ansi.Strip(clipped)
	leadSpace := strings.HasPrefix(plain, " ")
	startCol := 0
	prefix := ""
	if leadSpace {
		startCol = 1
		prefix = cardFocusBar
	}
	trimmed := strings.TrimRight(plain, " ")
	if m := foldTail.FindStringSubmatchIndex(trimmed); m != nil && foldHeading(plain) != "" {
		hashStart := strings.LastIndex(trimmed[:m[1]], "#")
		if hashStart >= startCol {
			headEndCol := ansi.StringWidth(trimmed[:hashStart])
			tailText := trimmed[hashStart:m[1]]
			head := cardHoverDimReplacer.Replace(ansi.Cut(clipped, startCol, headEndCol))
			return prefix + head + cardHoverTail + tailText + "\x1b[22;39m" + reset
		}
	}
	rest := ansi.Cut(clipped, startCol, width)
	if foldHeading(plain) != "" {
		rest = cardHoverDimReplacer.Replace(rest)
		return prefix + rest + reset
	}
	if onRail(plain) || detailFooter.MatchString(plain) {
		rest = highlightLeadRail(rest)
	}
	return prefix + rest + reset
}

func highlightLeadRail(s string) string {
	for _, glyph := range []string{"│", "▏", "▎", "┆", "╰"} {
		if idx := strings.Index(s, glyph); idx >= 0 && ansi.StringWidth(ansi.Strip(s[:idx])) <= 4 {
			return s[:idx] + "\x1b[1m" + accent + glyph + "\x1b[22;39m" + s[idx+len(glyph):]
		}
	}
	return s
}

var cardHoverDimReplacer = strings.NewReplacer(
	"\x1b[38;2;93;104;119m", cardHoverText,
	"\x1b[38;2;139;153;171m", cardHoverText,
	"\x1b[38;2;137;137;137m", cardHoverText,
	"\x1b[38;2;105;113;124m", cardHoverText,
)

// paintCardHover highlights a mouse-hovered command group or card row without
// painting a full-width background rectangle: col 0 gains a crisp accent rail
// ("▎") when leading space is available, muted heading text lifts to bright
// foreground while preserving semantic colours (red/green/amber/purple), and
// the trailing "#ref ▸/▾" click handle lights up in bold accent blue.
func paintCardHover(line string, width int) string {
	if width <= 0 {
		return line
	}
	clipped := ansi.Cut(line, 0, width)
	plain := ansi.Strip(clipped)
	leadSpace := strings.HasPrefix(plain, " ")
	startCol := 0
	prefix := ""
	if leadSpace {
		startCol = 1
		prefix = accent + "▎\x1b[39m"
	}
	trimmed := strings.TrimRight(plain, " ")
	if m := foldTail.FindStringSubmatchIndex(trimmed); m != nil && foldHeading(plain) != "" {
		// m[2]..m[1] spans the "#ref ▸" / "#ref ▾" token (m[0] may include a leading space).
		hashStart := strings.LastIndex(trimmed[:m[1]], "#")
		if hashStart >= startCol {
			headEndCol := ansi.StringWidth(trimmed[:hashStart])
			tailText := trimmed[hashStart:m[1]]
			head := cardHoverDimReplacer.Replace(ansi.Cut(clipped, startCol, headEndCol))
			return prefix + head + cardHoverTail + tailText + "\x1b[22;39m" + reset
		}
	}
	rest := ansi.Cut(clipped, startCol, width)
	if foldHeading(plain) != "" {
		rest = cardHoverDimReplacer.Replace(rest)
	}
	return prefix + rest + reset
}

// clickCardFocus syncs the selected card with a left press in the content
// pane: a heading, its detail rail or a footer/button selects that card; any
// other conversation row clears the selection.
func (a *app) clickCardFocus(p pointer) {
	t := a.active
	y := a.paneY(p.y)
	if t == nil || y < 0 || y >= a.h || y >= len(a.frames) {
		return
	}
	ref := ""
	if id := a.foldedAt(p); id != "" {
		ref, _, _ = strings.Cut(id, ":")
	} else {
		ref = a.frameCardRef(y)
	}
	a.setCardFocus(t, ref)
}

func (a *app) frameCardRef(y int) string {
	rows := make([]string, len(a.frames))
	for i, s := range a.frames {
		rows[i] = ansi.Strip(s)
	}
	t := a.active
	context, offset := t.withCardContext(rows, t.scroll+t.fill)
	return findCardRef(context, offset+y)
}

// A short window can clip both the heading and footer. Read just enough
// history above the pane to identify a rail or a continued output preview.
func (t *tab) withCardContext(rows []string, visibleHistory int) ([]string, int) {
	if len(rows) == 0 || !onRail(rows[0]) && indent(rows[0]) < 2 {
		return rows, 0
	}
	top := t.vt.ScrollbackLen() - visibleHistory
	if top <= 0 {
		return rows, 0
	}
	start := top
	for start > 0 && top-start < detailRows+1 {
		start--
		line := t.vt.Scrollback().Line(start).String()
		if !onRail(line) && (indent(line) < 2 || foldHeading(line) != "") {
			break
		}
	}
	context := make([]string, top-start, top-start+len(rows))
	for i := range context {
		context[i] = t.vt.Scrollback().Line(start + i).String()
	}
	return append(context, rows...), top - start
}

// The configured global shortcut always means OMP's Ctrl+O. Do not forward
// the physical key (or its release) under the user's custom binding.
func (a *app) nativeDetails(t *tab, k press, remap bool) {
	a.setCardFocus(t, "")
	t.foldView, t.detailFocus, a.foldDown = nil, "", nil
	t.scrollEsc = time.Time{}
	t.beginReadingReplay()
	if !remap {
		a.deliver(t, k)
		return
	}
	if t.modes[9001] {
		r := keyRecord{vk: 'O', scan: 24, char: 15, down: 1, state: 8, repeat: 1}
		down := r.String()
		r.down = 0
		t.send([]byte(down + r.String()))
		return
	}
	t.send(t.spell([]byte("\x1b[111;5u")))
}

// A collapsed group hides its children, whereas merely scrolling past a
// card must keep the selection. Resolve against the entire retained buffer
// only when the user invokes the shortcut.
func (a *app) toggleSelectedCard(t *tab) bool {
	a.syncCardIndex(t)
	if t.cards != nil && t.cards.Native {
		return false
	}
	ref := t.cardFocus
	// Most toggles hit the current frame. Don't walk thousands of rows
	// for a visible card, especially on key repeat.
	if !a.dirty {
		for _, frame := range a.frames {
			line := ansi.Strip(frame)
			m := detailFooter.FindStringSubmatch(line)
			if foldHeading(line) == ref || m != nil && m[1] == ref {
				a.sendFold(t, ref)
				return true
			}
		}
	}
	rows := findScanLines(t)
	parent, _, child := strings.Cut(ref, ".")
	target, fallback := -1, -1
	for i, line := range rows {
		h := foldHeading(line)
		if h == ref {
			target = i
			break
		}
		if child && h == parent && foldClosed(line) {
			fallback = i
		}
		if m := detailFooter.FindStringSubmatch(line); m != nil && m[1] == ref {
			target = i
		}
	}
	if target < 0 && fallback >= 0 {
		ref, target = parent, fallback
		a.setCardFocus(t, ref)
	}
	if target < 0 {
		a.setCardFocus(t, "")
		return false
	}
	top := a.findTopRow(t)
	if target < top || target >= top+a.h {
		a.scrollCardIntoView(t, target)
		// The previous frame cannot supply a pin for an offscreen card.
		if t.scroll > 0 {
			p := &foldAnchor{ref: ref, row: target - a.findTopRow(t), index: target}
			if foldClosed(rows[target]) {
				p.opening = time.Now().Add(3 * time.Second)
				p.reveal = true
			}
			t.foldView = p
		}
	}
	a.sendFold(t, ref)
	return true
}
