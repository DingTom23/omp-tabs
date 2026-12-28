package main

import (
	"fmt"
	"strconv"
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

// Shared semantic status colours (also used by the sidebar and overflow
// markers) and the active tab's stronger visual treatment.
const (
	stateBlue   = accent
	stateAmber  = "\x1b[38;2;255;193;108m"
	stateRed    = "\x1b[38;2;255;112;112m"
	statePurple = "\x1b[38;2;198;150;255m"
	stateGreen  = "\x1b[38;2;131;205;162m"
	stateDim    = "\x1b[38;2;105;113;124m"
	activeBar   = "\x1b[48;2;40;45;58m"
	activeStyle = activeBar + pale + "\x1b[1m\x1b[4m"
	barText     = "\x1b[38;2;205;209;215m"
	hintStyle   = highlight + stateAmber + "\x1b[1m"
)

const (
	addTab  = -1
	prevTab = -2
	nextTab = -3
	ignore  = -4
	// Hidden tabs on either side of the visible window.
	overflowPrev = -23
	overflowNext = -24
)

type hit struct{ from, to, action int }
type label struct {
	number                int
	name, closeHint       string
	customName            string // user-assigned alias shown instead of the auto title
	busy, waiting, unread bool
	asking                bool // an administrator request waits for the user
	voice                 bool // this tab owns the active voice capture
	pinned                bool // pinned tabs stay compact, on the left, without ×
	dormant               bool // restored session not started yet
	working               bool // extension beacon reports a live turn/tool/subsession
	stateWaiting          bool // extension beacon reports a pending approval/input
	stateError            bool // background turn failed, not viewed yet
	stateMessage          bool // background message arrived, not viewed yet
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

// statusOf picks the most urgent state a tab carries. Lower rank wins; the
// icon and colour are shared with the sidebar and overflow indicators.
func statusOf(t label) (mark, color string, rank int) {
	switch {
	case t.closeHint != "":
		return "!", stateAmber, 2
	case t.voice:
		return "♪", stateBlue, 1
	case t.waiting || t.asking || t.stateWaiting:
		return "!", stateAmber, 2
	case t.stateError:
		return "◆", stateRed, 3
	case t.stateMessage:
		return "✉", statePurple, 4
	case t.busy || t.working:
		return "◉", stateBlue, 5
	case t.unread:
		return "●", stateGreen, 6
	case t.dormant:
		return "○", stateDim, 7
	default:
		return "·", stateDim, 8
	}
}

func overflowStyle(tabs []label, from, to int) string {
	best, color := 99, muted
	from, to = max(0, from), min(len(tabs), to)
	for i := from; i < to; i++ {
		_, c, r := statusOf(tabs[i])
		if r < best {
			best, color = r, c
		}
	}
	return color
}

func seg(style, s string) string { return reset + bg + style + s }

// tabBody renders one tab except its close button. The caller appends the
// same-width close segment when showClose is set.
func tabBody(t label, i int, active bool, width int, showClose bool) (string, int) {
	if width <= 0 {
		return "", 0
	}
	suffix := 0
	if showClose {
		suffix = 3
	}
	bodyW := max(0, width-suffix)
	if bodyW == 0 {
		return "", 0
	}
	mark, color, _ := statusOf(t)
	num := tabNumber(t, i)
	numText := " " + strconv.Itoa(num) + " "
	numW := ansi.StringWidth(numText)
	markW := ansi.StringWidth(mark)
	coreW := numW + markW + 1
	hint := t.closeHint != ""
	prefixStyle, titleStyle := barText, barText
	if active {
		prefixStyle, titleStyle = activeStyle, activeStyle
	}
	if hint {
		prefixStyle, titleStyle = hintStyle, hintStyle
	}
	iconStyle := color
	if active {
		iconStyle = activeBar + color + "\x1b[1m\x1b[4m"
	}
	if hint {
		iconStyle = highlight + color + "\x1b[1m"
	}
	var b strings.Builder
	if coreW > bodyW {
		// Defensive fallback: never let a status or number leak past the tab.
		plain := cut(" "+strconv.Itoa(num)+mark, bodyW)
		b.WriteString(seg(prefixStyle, plain))
		if pad := bodyW - ansi.StringWidth(plain); pad > 0 {
			b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
		}
		return b.String(), bodyW
	}
	b.WriteString(seg(prefixStyle, numText))
	b.WriteString(seg(iconStyle, mark))
	b.WriteString(seg(prefixStyle, " "))
	avail := bodyW - coreW
	titleArea := avail
	if !showClose && avail > 0 {
		// Without a close button, keep one trailing cell so adjacent titles
		// never visually run into the next tab's number.
		avail--
	}
	title := ""
	if avail > 0 {
		title = cut(displayName(t), avail)
	}
	tw := ansi.StringWidth(title)
	if title != "" {
		b.WriteString(seg(titleStyle, title))
	}
	if pad := titleArea - tw; pad > 0 {
		b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
	}
	return b.String(), bodyW
}

// bar renders the adaptive tab strip. The active tab keeps a clear close
// target; inactive close buttons are dimmed when room is plentiful and hidden
// first when space is tight. Pinned tabs never show a close target.
func bar(tabs []label, cur, cols, previous int) (string, []hit, int) {
	if cols < 1 || len(tabs) == 0 {
		return "", nil, 0
	}
	cur = min(max(0, cur), len(tabs)-1)
	window := layout(tabs, cur, cols, previous)
	var b strings.Builder
	var hits []hit
	used := 0
	write := func(action int, style, s string) {
		if s == "" || used >= cols {
			return
		}
		if ansi.StringWidth(s) > cols-used {
			s = ansi.Truncate(s, cols-used, "")
		}
		w := ansi.StringWidth(s)
		if w == 0 {
			return
		}
		if action != ignore {
			hits = append(hits, hit{used, used + w, action})
		}
		b.WriteString(seg(style, s))
		used += w
	}
	writeBody := func(action int, body string, w int) {
		if w <= 0 || body == "" || used >= cols || used+w > cols {
			return
		}
		if action != ignore {
			hits = append(hits, hit{used, used + w, action})
		}
		b.WriteString(body)
		used += w
	}

	if !window.compact && window.start > 0 {
		write(overflowPrev, overflowStyle(tabs, 0, window.start), fmt.Sprintf("‹%d ", window.start))
	}

	if window.compact {
		i := window.start
		t := tabs[i]
		cw := window.widths[0]
		mark, color, _ := statusOf(t)
		markW := ansi.StringWidth(mark)
		num := tabNumber(t, i)
		hint := t.closeHint != ""
		prefixStyle := activeStyle
		if hint {
			prefixStyle = hintStyle
		}
		iconStyle := activeBar + color + "\x1b[1m\x1b[4m"
		if hint {
			iconStyle = highlight + color + "\x1b[1m"
		}
		minPrefix := " " + strconv.Itoa(num) + mark
		mpw := 1 + len(strconv.Itoa(num)) + markW
		showClose := !t.pinned && cw >= mpw+2
		closeW := 0
		closeText := ""
		if showClose {
			closeW, closeText = 2, " ×"
		}
		if cw <= 0 {
			// Nothing fits; the caller still pads the bar to cols.
		} else if cw < mpw+closeW {
			plain := cut(minPrefix, cw)
			w := ansi.StringWidth(plain)
			b.WriteString(seg(prefixStyle, plain))
			if pad := cw - w; pad > 0 {
				b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
			}
			hits = append(hits, hit{used, used + cw, i})
			used += cw
		} else {
			avail := cw - mpw - closeW
			title := ""
			if avail > 0 {
				title = cut(displayName(t), avail)
			}
			tw := ansi.StringWidth(title)
			var tb strings.Builder
			tb.WriteString(seg(prefixStyle, " "+strconv.Itoa(num)))
			tb.WriteString(seg(iconStyle, mark))
			if title != "" {
				tb.WriteString(seg(prefixStyle, title))
			}
			if pad := avail - tw; pad > 0 {
				tb.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
			}
			bodyW := mpw + avail
			writeBody(i, tb.String(), bodyW)
			if showClose {
				closeStyle := activeStyle
				if hint {
					closeStyle = hintStyle
				}
				if action := closeBase - i; action != ignore {
					hits = append(hits, hit{used, used + closeW, action})
				}
				b.WriteString(seg(closeStyle, closeText))
				used += closeW
			}
		}
	} else {
		for j, w := range window.widths {
			i := window.start + j
			t := tabs[i]
			showClose := j < len(window.close) && window.close[j]
			body, bodyW := tabBody(t, i, i == cur, w, showClose)
			writeBody(i, body, bodyW)
			if showClose {
				closeStyle := stateDim
				if i == cur {
					closeStyle = activeStyle
				}
				if t.closeHint != "" {
					closeStyle = hintStyle
				}
				write(closeBase-i, closeStyle, " × ")
			}
		}
	}

	if !window.compact {
		rightW := 0
		if window.after > 0 {
			rightW = marker(window.after)
		}
		avail := cols - used - rightW
		addText := " + "
		if avail >= 16 {
			addText = " + New session  "
		}
		if avail >= 3 {
			write(addTab, pale, addText)
		}
		if window.after > 0 {
			if pad := cols - used - rightW; pad > 0 {
				write(ignore, "", strings.Repeat(" ", pad))
			}
			style := overflowStyle(tabs, window.start+len(window.widths), len(tabs))
			write(overflowNext, style, fmt.Sprintf(" %d›", window.after))
		} else if pad := cols - used; pad > 0 {
			write(ignore, "", strings.Repeat(" ", pad))
		}
	} else if cols >= 4 {
		avail := cols - used
		addText := " + "
		if avail >= 16 {
			addText = " + New session  "
		}
		write(addTab, pale, addText)
		if pad := cols - used; pad > 0 {
			write(ignore, "", strings.Repeat(" ", pad))
		}
	}
	if pad := cols - used; pad > 0 {
		write(ignore, "", strings.Repeat(" ", pad))
	}
	b.WriteString(reset)
	return b.String(), hits, window.start
}
