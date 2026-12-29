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

// cardFocusBG is a soft band behind the selected card's rows. It keeps every
// foreground colour inside the row and only fills the pane width.
const cardFocusBG = "\x1b[48;2;38;56;84m"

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
	if a.page != nil || a.rename != nil || a.switcher != nil || a.menu != nil || a.find != nil {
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

type foldHit struct {
	row int
	ref string
}

// cardHits lists every foldable card heading in the tab's scrollback and live
// screen, top to bottom, using the same heading rules as clicks.
func cardHits(t *tab) []foldHit {
	rows := findScanLines(t)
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
// footer of an open detail. live is the rendered live screen and
// visibleHistory is how many rows above the live screen the pane shows.
func (a *app) cardFocusMask(t *tab, live []string, visibleHistory int) map[int]bool {
	if t == nil || t.vt == nil || t.cardFocus == "" || t.vt.IsAltScreen() || a.h <= 0 {
		return nil
	}
	ref := t.cardFocus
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
	mark := map[int]bool{}
	for p, line := range rows {
		if foldHeading(line) == ref {
			mark[p] = true
			continue
		}
		if m := detailFooter.FindStringSubmatch(line); m != nil && m[1] == ref {
			mark[p] = true
			continue
		}
		if !onRail(line) {
			continue
		}
		// A rail row belongs to the detail whose footer closes it below.
		for j := p; j < len(rows) && j <= p+detailRows+1; j++ {
			if m := detailFooter.FindStringSubmatch(rows[j]); m != nil {
				if m[1] == ref {
					mark[p] = true
				}
				break
			}
			if j > p && !onRail(rows[j]) {
				break
			}
		}
	}
	return mark
}

// paintCardFocus overlays the soft focus band on one content row, clamping
// first and measuring actual display width so already-padded lines never
// overflow width or wrap onto the row below.
func paintCardFocus(line string, width int) string {
	if width <= 0 {
		return line
	}
	clipped := ansi.Cut(line, 0, width)
	w := ansi.StringWidth(ansi.Strip(clipped))
	pad := max(0, width-w)
	body := reapplyCardFocusBG(clipped)
	return cardFocusBG + body + strings.Repeat(" ", pad) + reset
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
	} else if owner, _ := a.detailAt(y); owner != "" {
		ref = owner
	}
	a.setCardFocus(t, ref)
}
