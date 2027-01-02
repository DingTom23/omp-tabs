package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Search highlights keep the row's existing colours outside matches. The
// focused match uses a bright amber background; other visible matches use a
// dimmer one.
var (
	findCurrentStyle = "\x1b[48;2;250;204;21m\x1b[38;2;20;20;20m\x1b[1m"
	findOtherStyle   = "\x1b[48;2;92;80;38m\x1b[38;2;248;248;248m"
	findBarBG        = "\x1b[48;2;28;32;40m"
	findErrFG        = "\x1b[38;2;255;170;90m"
)

// findHighlight overlays every match on one painted row. line is the styled
// row as it will be written and absRow is its absolute search row.
func (a *app) findHighlight(t *tab, line string, absRow int) string {
	f := a.find
	if f == nil || f.tab != t || f.matcher == nil || f.query == "" || f.err != "" {
		return line
	}
	lo := sort.Search(len(f.matches), func(i int) bool { return f.matches[i].row >= absRow })
	if lo >= len(f.matches) || f.matches[lo].row != absRow {
		return line
	}
	hi := lo
	for hi < len(f.matches) && f.matches[hi].row == absRow {
		hi++
	}
	// Reuse the spans from the last scan instead of stripping and rescanning
	// every visible row on every paint while the search bar is open.
	spans := make([]findSpan, 0, hi-lo)
	for _, m := range f.matches[lo:hi] {
		spans = append(spans, findSpan{start: m.start, end: m.end, col: m.col, width: m.width})
	}
	plain := strings.TrimRight(ansi.Strip(line), " ")
	curCol, curWidth, hasCurrent := 0, 0, false
	if f.current >= lo && f.current < hi {
		if m := f.matches[f.current]; m.row == absRow {
			curCol, curWidth, hasCurrent = m.col, m.width, true
		}
	}
	return paintFindSpans(line, plain, spans, a.w, hasCurrent, curCol, curWidth)
}

func paintFindSpans(raw, plain string, spans []findSpan, width int, hasCurrent bool, curCol, curWidth int) string {
	if width <= 0 {
		return raw
	}
	var b strings.Builder
	pos := 0
	for _, sp := range spans {
		if sp.width <= 0 || sp.col >= width {
			continue
		}
		start, end := sp.col, min(sp.col+sp.width, width)
		if end <= pos {
			continue
		}
		start = max(start, pos)
		if start > pos {
			b.WriteString(ansi.Cut(raw, pos, start))
		}
		style := findOtherStyle
		if hasCurrent && sp.col == curCol && sp.width == curWidth {
			style = findCurrentStyle
		}
		b.WriteString(reset + style + ansi.Cut(plain, start, end) + reset)
		pos = end
	}
	if pos == 0 {
		return raw
	}
	if pos < width {
		b.WriteString(ansi.Cut(raw, pos, width))
	}
	return b.String()
}

// findBar renders the compact bar on the first content row below the tabs.
func (a *app) findBar() string {
	w := max(0, a.w)
	if w == 0 {
		return ""
	}
	f := a.find
	var b strings.Builder
	b.WriteString(findBarBG)
	b.WriteString(accent + "\x1b[1m" + local(" 查找 ", " Find ") + reset + findBarBG)
	if f == nil {
		return b.String() + reset
	}
	if f.query == "" {
		b.WriteString(muted + local("输入关键词… ", "Type to search… ") + reset + findBarBG)
	} else {
		b.WriteString(pale + f.query + reset + findBarBG)
	}
	b.WriteString(accent + "▏" + reset + findBarBG)
	pos, total := 0, len(f.matches)
	if total > 0 && f.current >= 0 {
		pos = f.current + 1
	}
	countStyle := pale
	if f.query != "" && f.err == "" && total == 0 {
		countStyle = stateRed
	}
	b.WriteString(countStyle + fmt.Sprintf(" %d/%d ", pos, total) + reset + findBarBG)
	if f.err != "" {
		b.WriteString(findErrFG + f.err + " " + reset + findBarBG)
	}
	b.WriteString(" ")
	caseFrom := ansi.StringWidth(b.String())
	if f.caseSensitive {
		b.WriteString(accent + "\x1b[1mAa" + reset + findBarBG)
	} else if f.hoverOpt == 1 {
		b.WriteString(pale + "Aa" + reset + findBarBG)
	} else {
		b.WriteString(muted + "Aa" + reset + findBarBG)
	}
	caseTo := ansi.StringWidth(b.String())
	b.WriteString(" ")
	regexFrom := ansi.StringWidth(b.String())
	if f.regex {
		b.WriteString(accent + "\x1b[1m.*" + reset + findBarBG)
	} else if f.hoverOpt == 2 {
		b.WriteString(pale + ".*" + reset + findBarBG)
	} else {
		b.WriteString(muted + ".*" + reset + findBarBG)
	}
	regexTo := ansi.StringWidth(b.String())
	f.caseFrom, f.caseTo = 0, 0
	if caseFrom < w {
		f.caseFrom, f.caseTo = caseFrom, min(caseTo, w)
	}
	f.regexFrom, f.regexTo = 0, 0
	if regexFrom < w {
		f.regexFrom, f.regexTo = regexFrom, min(regexTo, w)
	}
	head := b.String()
	hint := local("  Enter ↓  Shift+Enter ↑  Alt+C 大小写  Alt+R 正则  Esc 关闭", "  Enter ↓  Shift+Enter ↑  Alt+C case  Alt+R regex  Esc close")
	if room := w - ansi.StringWidth(head); room > 4 {
		// Show the local Ctrl+O hint first, and only when the match selects a
		// card and the whole hint fits.
		if f.tab != nil && f.tab.cardFocus != "" {
			toggle := local("  Ctrl+O 展开", "  Ctrl+O toggle")
			if tw := ansi.StringWidth(toggle); tw+4 <= room {
				head += accent + toggle + reset + findBarBG
				room -= tw
			}
		}
		head += muted + ansi.Truncate(hint, room, "") + reset + findBarBG
	}
	line := cut(head, w)
	if pad := w - ansi.StringWidth(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	return line + reset
}
