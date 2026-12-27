package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

const reset = "\x1b[0m"
const bg = "\x1b[48;2;10;10;10m"
const muted = "\x1b[38;2;137;137;137m"
const pale = "\x1b[38;2;248;248;248m"
const accent = "\x1b[38;2;140;193;254m"
const highlight = "\x1b[48;2;34;34;34m"

const (
	addTab  = -1
	prevTab = -2
	nextTab = -3
	ignore  = -4
)

type hit struct{ from, to, action int }
type label struct {
	number                int
	name, closeHint       string
	busy, waiting, unread bool
	asking                bool // an administrator request waits for the user
	voice                 bool // this tab owns the active voice capture
}

func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func cut(s string, n int) string {
	if n <= 0 {
		return ""
	}
	return ansi.Truncate(s, n, "…")
}

func title(s, folder string) (name string, busy, wait bool) {
	s = clean(s)
	if strings.HasPrefix(s, "π ") || strings.HasPrefix(s, "omp ") {
		fields := strings.SplitN(s, " ", 3)
		if len(fields) == 3 {
			busy = fields[1] != ">" && fields[1] != "!"
			wait = fields[1] == "!"
			s = fields[2]
		}
	}
	if strings.EqualFold(s, folder) || strings.EqualFold(s, "omp") || strings.EqualFold(s, "omp.exe") || strings.Contains(strings.ToLower(s), "omp.exe") || strings.HasSuffix(s, "\\"+folder) {
		s = ""
	}
	return cut(s, 100), busy, wait
}

func tabAt(hits []hit, col int) int {
	for _, h := range hits {
		if col >= h.from && col < h.to {
			return h.action
		}
	}
	return ignore
}

// Keep an explicit, labelled close target on each tab, even without hover.
func bar(tabs []label, cur, cols, previous int) (string, []hit, int) {
	if cols < 1 || len(tabs) == 0 {
		return "", nil, 0
	}
	var b strings.Builder
	var hits []hit
	used := 0
	write := func(action int, style, s string) {
		s = cut(s, cols-used)
		w := ansi.StringWidth(s)
		if w == 0 {
			return
		}
		if action != ignore {
			hits = append(hits, hit{used, used + w, action})
		}
		b.WriteString(reset + bg + style + s)
		used += w
	}
	addWidth := 3
	window := layout(len(tabs), cur, max(1, cols-addWidth), previous)
	// Give even a very narrow console a readable active tab.
	compact := cols < 19
	if compact {
		window = strip{cur, 0, []int{cols - addWidth}}
	}
	if !compact && window.start > 0 {
		write(prevTab, muted, fmt.Sprintf("‹%d ", window.start))
	}
	for j, w := range window.widths {
		i := window.start + j
		tab := tabs[i]
		name := tab.name
		if name == "" {
			name = "New session"
		}
		mark := "•"
		style, icon := muted, "\x1b[38;2;105;113;124m"
		if i == cur {
			style = highlight + pale + "\x1b[1m"
			icon = "\x1b[38;2;188;190;195m"
		}
		if tab.unread {
			mark = "●"
			icon = accent
		}
		if tab.busy {
			mark = "◉"
			icon = accent
		}
		if tab.waiting || tab.asking {
			mark = "!"
			icon = "\x1b[38;2;255;193;108m"
		}
		if tab.voice {
			mark = "♪"
			icon = accent
		}
		closeStyle := style + muted
		if tab.closeHint != "" {
			name = tab.closeHint
			style = highlight + "\x1b[38;2;255;192;92m"
			closeStyle = style
			mark = "!"
		}
		if tab.name == "" && tab.closeHint == "" && !tab.busy && !tab.waiting && !tab.asking && !tab.voice {
			mark = fmt.Sprint(i + 1)
		}
		bodyWidth := w - 3
		prefix := " " + mark + " "
		if bodyWidth < 6 {
			prefix = ""
		}
		title := cut(name, max(1, bodyWidth-ansi.StringWidth(prefix)))
		pad := strings.Repeat(" ", max(0, bodyWidth-ansi.StringWidth(prefix)-ansi.StringWidth(title)))
		write(i, style, icon+prefix+style+title+pad)
		write(closeBase-i, closeStyle, " × ")
	}
	if window.after > 0 {
		write(nextTab, muted, fmt.Sprintf(" %d›", window.after))
	}
	button := " + "
	if cols-used >= 16 {
		button = " + New session  "
	}
	write(addTab, pale, button)
	write(ignore, "", strings.Repeat(" ", max(0, cols-used)))
	b.WriteString(reset)
	return b.String(), hits, window.start
}
