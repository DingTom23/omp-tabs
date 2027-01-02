package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

const reset = "\x1b[0m"

var (
	bg        = "\x1b[48;2;10;10;10m"
	muted     = "\x1b[38;2;137;137;137m"
	pale      = "\x1b[38;2;248;248;248m"
	accent    = "\x1b[38;2;140;193;254m"
	highlight = "\x1b[48;2;34;34;34m"
)

// Shared semantic status colours (also used by the sidebar and overflow
// markers) and the active tab's stronger visual treatment.
var (
	stateBlue   = accent
	stateAmber  = "\x1b[38;2;255;193;108m"
	stateRed    = "\x1b[38;2;255;112;112m"
	statePurple = "\x1b[38;2;198;150;255m"
	stateGreen  = "\x1b[38;2;131;205;162m"
	stateDim    = "\x1b[38;2;105;113;124m"
	activeBar   = "\x1b[48;2;40;45;58m"
	activePlain = activeBar + pale + "\x1b[1m"
	activeStyle = activePlain + "\x1b[4m"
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

const (
	barGlideDuration = 140 * time.Millisecond
	barFlashDuration = 600 * time.Millisecond
	barFadeDuration  = 250 * time.Millisecond
)

type rgbColor struct{ r, g, b int }

var (
	rgbBG     = rgbColor{10, 10, 10}
	rgbWhite  = rgbColor{255, 255, 255}
	rgbBlue   = rgbColor{140, 193, 254}
	rgbAmber  = rgbColor{255, 193, 108}
	rgbRed    = rgbColor{255, 112, 112}
	rgbPurple = rgbColor{198, 150, 255}
	rgbGreen  = rgbColor{131, 205, 162}
	rgbDim    = rgbColor{105, 113, 124}
)

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

func easeOutCubic(t float64) float64 {
	u := 1 - clamp01(t)
	return 1 - u*u*u
}

func mixRGB(from, to rgbColor, share float64) rgbColor {
	s := clamp01(share)
	return rgbColor{
		r: from.r + int(math.Round(float64(to.r-from.r)*s)),
		g: from.g + int(math.Round(float64(to.g-from.g)*s)),
		b: from.b + int(math.Round(float64(to.b-from.b)*s)),
	}
}

func rgbANSI(c rgbColor) string {
	var buf [24]byte
	out := append(buf[:0], "\x1b[38;2;"...)
	out = strconv.AppendInt(out, int64(c.r), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(c.g), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(c.b), 10)
	out = append(out, 'm')
	return string(out)
}

func mixColorANSI(from, to rgbColor, share float64) string {
	return rgbANSI(mixRGB(from, to, share))
}

func statusRGB(style string) (rgbColor, bool) {
	switch style {
	case stateBlue:
		return rgbBlue, true
	case stateAmber:
		return rgbAmber, true
	case stateRed:
		return rgbRed, true
	case statePurple:
		return rgbPurple, true
	case stateGreen:
		return rgbGreen, true
	default:
		return rgbColor{}, false
	}
}

// barBreathPhase returns 1 + k (k in [0, 1]) so zero means static/off while
// every point of the breathing wave (including k=0) stays distinguishable.
func barBreathPhase(now time.Time) float64 {
	sec := float64(now.UnixNano()) / 1e9
	return 1 + 0.5 + 0.5*math.Sin(sec*4.2)
}

func animatedStatusColor(base string, pulse, flash float64) string {
	if pulse <= 0 && flash <= 0 {
		return base
	}
	c, ok := statusRGB(base)
	if !ok {
		return base
	}
	if flash > 0 {
		return mixColorANSI(c, rgbWhite, 0.72*clamp01(flash))
	}
	k := clamp01(pulse - 1)
	lo := mixRGB(rgbBG, c, 0.45)
	hi := mixRGB(c, rgbWhite, 0.22)
	return mixColorANSI(lo, hi, k)
}

type hit struct{ from, to, action int }
type label struct {
	number                int
	name, closeHint       string
	customName            string // user-assigned alias shown instead of the auto title
	busy, waiting, unread bool
	asking                bool    // an administrator request waits for the user
	pinned                bool    // pinned tabs stay compact, on the left, without ×
	dormant               bool    // restored session not started yet
	warming               bool    // started by the background prewarm queue, not ready yet
	working               bool    // extension beacon reports a live turn/tool/subsession
	stateWaiting          bool    // extension beacon reports a pending approval/input
	stateError            bool    // background turn failed, not viewed yet
	stateMessage          bool    // background message arrived, not viewed yet
	buddy                 bool    // project Buddy: leftmost, unnumbered, never closable
	buddyPaused           bool    // Buddy outreach paused (dim diamond)
	pulse                 float64 // 0=static, 1..2=live breathing wave phase
	flash                 float64 // 0=none, (0..1]=arrival flash intensity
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
	return cutWidthKnown(s, n, "…", -1)
}

// cutWidth keeps at most width cells of s using grapheme-aware widths. ANSI
// escape sequences pass through; when text is truncated the tail (if any) is
// appended after any trailing escape codes.
func cutWidth(s string, width int, tail string) string {
	return cutWidthKnown(s, width, tail, -1)
}

// cutWidthKnown is cutWidth for callers that already measured s (for example
// straight from the terminal cell widths). A negative known falls back to
// measuring.
func cutWidthKnown(s string, width int, tail string, known int) string {
	out, _ := cutWidthMeasured(s, width, tail, known)
	return out
}

// cutWidthMeasured is cutWidthKnown that also returns the resulting display
// width so callers can pad the row without measuring it a second time.
func cutWidthMeasured(s string, width int, tail string, known int) (string, int) {
	if width <= 0 {
		return "", 0
	}
	if known < 0 {
		known = ansi.StringWidth(s)
	}
	if known <= width {
		return s, known
	}
	tailW := ansi.StringWidth(tail)
	if tailW > width {
		tail, tailW = "", 0
	}
	budget := width - tailW
	var b strings.Builder
	cur := 0
	truncated := false
	state := byte(0)
	for rest := s; len(rest) > 0; {
		var seq string
		var w int
		if rest[0] == 0x1b {
			var n int
			seq, w, n, state = ansi.GraphemeWidth.DecodeSequenceInString(rest, state, nil)
			if n <= 0 {
				break
			}
			rest = rest[n:]
		} else {
			cluster, cw := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
			if len(cluster) == 0 {
				break
			}
			seq, w = cluster, cw
			rest = rest[len(cluster):]
		}
		if w == 0 {
			if !truncated || seq[0] == 0x1b {
				b.WriteString(seq)
			}
			continue
		}
		if truncated || cur+w > budget {
			truncated = true
			continue
		}
		b.WriteString(seq)
		cur += w
	}
	if !truncated {
		return s, known
	}
	b.WriteString(tail)
	return b.String(), cur + tailW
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
	if t.buddy {
		return buddyStatusOf(t)
	}
	switch {
	case t.closeHint != "":
		return "!", stateAmber, 2
	case t.waiting || t.asking || t.stateWaiting:
		return "!", animatedStatusColor(stateAmber, t.pulse, t.flash), 2
	case t.stateError:
		return "◆", animatedStatusColor(stateRed, 0, t.flash), 3
	case t.stateMessage:
		return "✉", animatedStatusColor(statePurple, 0, t.flash), 4
	case t.busy || t.working:
		return "◉", animatedStatusColor(stateBlue, t.pulse, 0), 5
	case t.unread:
		return "●", animatedStatusColor(stateGreen, 0, t.flash), 6
	case t.warming:
		return "◌", stateDim, 7
	case t.dormant:
		return "○", stateDim, 7
	default:
		return "·", stateDim, 8
	}
}

// buddyStatusOf maps Buddy onto the four diamond states:
//
//	◇ dim    idle (or paused)
//	◈ blue   thinking / working
//	◆ purple or green  unseen messages / unseen progress
//	! amber  waiting for the user's decision or approval
func buddyStatusOf(t label) (mark, color string, rank int) {
	if t.buddyPaused {
		return "◇", stateDim, 8
	}
	switch {
	case t.waiting || t.asking || t.stateWaiting || t.stateError:
		return "!", animatedStatusColor(stateAmber, t.pulse, t.flash), 2
	case t.stateMessage:
		return "◆", animatedStatusColor(statePurple, 0, t.flash), 4
	case t.unread:
		return "◆", animatedStatusColor(stateGreen, 0, t.flash), 6
	case t.busy || t.working:
		return "◈", animatedStatusColor(stateBlue, t.pulse, 0), 5
	default:
		return "◇", stateDim, 8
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
// same-width close segment when showClose is set. tabBody keeps the one-row
// underlined active style; multi-row bars use tabBodyRow directly.
func tabBody(t label, i int, active bool, width int, showClose bool) (string, int) {
	return tabBodyRow(t, i, active, width, showClose, false)
}

func tabBodyRow(t label, i int, active bool, width int, showClose bool, multi bool) (string, int) {
	return tabBodyRowStyled(t, i, active, width, showClose, multi, false, false, false, false)
}

func tabBodyRowStyled(t label, i int, active bool, width int, showClose bool, multi bool, hovered bool, dimmed bool, dropLeft bool, dropRight bool) (string, int) {
	if width <= 0 {
		return "", 0
	}
	if t.buddy {
		return buddyBodyStyled(t, active, width, multi, hovered)
	}
	suffix := 0
	if showClose {
		suffix = 3
	}
	bodyW := max(0, width-suffix)
	if bodyW == 0 {
		return "", 0
	}
	mark, color, rank := statusOf(t)
	num := tabNumber(t, i)
	numText := " " + strconv.Itoa(num) + " "
	numW := plainWidth(numText)
	markW := plainWidth(mark)
	coreW := numW + markW + 1
	hint := t.closeHint != ""
	activeText := activeStyle
	if multi {
		activeText = activePlain
	}
	prefixStyle, titleStyle := barText, barText
	if hovered && !active {
		prefixStyle, titleStyle = pale, pale
	}
	if active {
		prefixStyle, titleStyle = activeText, activeText
	}
	if dimmed {
		if active {
			prefixStyle, titleStyle = activeBar+stateDim, activeBar+stateDim
			if !multi {
				prefixStyle += "\x1b[4m"
				titleStyle += "\x1b[4m"
			}
		} else {
			prefixStyle, titleStyle = stateDim, stateDim
		}
		color = stateDim
	}
	if hint {
		prefixStyle, titleStyle = hintStyle, hintStyle
	}
	if active && !dimmed && rank == 8 && mark == "·" {
		// The idle dot needs a little more contrast on the active fill.
		color = muted
	}
	iconStyle := color
	if active {
		iconStyle = activeBar + color + "\x1b[1m"
		if !multi {
			iconStyle += "\x1b[4m"
		}
	}
	if hint {
		iconStyle = highlight + color + "\x1b[1m"
	}
	var b strings.Builder
	dropStyle := accent + "\x1b[1m"
	if active {
		dropStyle = activeBar + accent + "\x1b[1m"
	}
	writeNum := func(text string) {
		if dropLeft && strings.HasPrefix(text, " ") {
			b.WriteString(seg(dropStyle, "┃"))
			if len(text) > 1 {
				b.WriteString(seg(prefixStyle, text[1:]))
			}
			return
		}
		b.WriteString(seg(prefixStyle, text))
	}
	if coreW > bodyW {
		// Defensive fallback: never let a status or number leak past the tab.
		plain := cut(" "+strconv.Itoa(num)+mark, bodyW)
		if dropLeft && len(plain) > 0 {
			b.WriteString(seg(dropStyle, "┃"))
			if rest := cutWidth(plain, bodyW, ""); len(rest) > 0 {
				if tail := ansi.Cut(rest, 1, bodyW); tail != "" {
					b.WriteString(seg(prefixStyle, tail))
				}
			}
		} else {
			b.WriteString(seg(prefixStyle, plain))
		}
		if pad := bodyW - plainWidth(plain); pad > 0 {
			if dropRight && pad >= 1 {
				b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad-1)))
				b.WriteString(seg(dropStyle, "┃"))
			} else {
				b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
			}
		}
		return b.String(), bodyW
	}
	writeNum(numText)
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
	tw := plainWidth(title)
	if title != "" {
		b.WriteString(seg(titleStyle, title))
	}
	if pad := titleArea - tw; pad > 0 {
		if dropRight && !showClose && pad >= 1 {
			b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad-1)))
			b.WriteString(seg(dropStyle, "┃"))
		} else {
			b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
		}
	}
	return b.String(), bodyW
}

// buddyBody renders the Buddy slot body without its trailing separator:
// " ◇ <Name>", reserving two cells for the dim " │" that barStrip paints
// separately with an ignore hit. It never carries a number or a close button.
func buddyBody(t label, active bool, width int, multi bool) (string, int) {
	return buddyBodyStyled(t, active, width, multi, false)
}

func buddyBodyStyled(t label, active bool, width int, multi bool, hovered bool) (string, int) {
	if width <= 0 {
		return "", 0
	}
	mark, color, _ := statusOf(t)
	markW := plainWidth(mark)
	activeText := activeStyle
	if multi {
		activeText = activePlain
	}
	prefixStyle, titleStyle := barText, barText
	if hovered && !active {
		prefixStyle, titleStyle = pale, pale
	}
	if active {
		prefixStyle, titleStyle = activeText, activeText
	}
	iconStyle := color
	if active {
		iconStyle = activeBar + color + "\x1b[1m"
		if !multi {
			iconStyle += "\x1b[4m"
		}
	}
	var b strings.Builder
	// Reserve the two separator cells only when they fit; below that the icon
	// and title survive without a separator.
	sep := 2
	if width < markW+2+sep {
		sep = 0
	}
	bodyW := width - sep
	if bodyW <= 0 {
		return "", 0
	}
	prefix := " " + mark + " "
	prefixW := plainWidth(prefix)
	if prefixW > bodyW {
		plain := cut(prefix, bodyW)
		b.WriteString(seg(prefixStyle, plain))
		if pad := bodyW - plainWidth(plain); pad > 0 {
			b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
		}
		return b.String(), bodyW
	}
	b.WriteString(seg(prefixStyle, " "))
	b.WriteString(seg(iconStyle, mark))
	b.WriteString(seg(prefixStyle, " "))
	textW := bodyW - prefixW
	title := cut(displayName(t), textW)
	tw := plainWidth(title)
	b.WriteString(seg(titleStyle, title))
	if pad := textW - tw; pad > 0 {
		b.WriteString(seg(prefixStyle, strings.Repeat(" ", pad)))
	}
	// The trailing " │" separator is emitted by barStrip as an ignore hit so the
	// Buddy click region and active underline stay pixel-aligned with its body.
	return b.String(), bodyW
}

// barStrip renders the horizontal tab strip and add button into cols cells.
// Every bar height shares this renderer; multi-row frames add separator rows
// around it and drop the active underline in favour of the rule below.
func barStrip(tabs []label, cur, cols, previous int, mode string, multi bool) (string, []hit, int) {
	return barStripStyled(tabs, cur, cols, previous, mode, multi, barView{})
}

func barStripStyled(tabs []label, cur, cols, previous int, mode string, multi bool, v barView) (string, []hit, int) {
	if cols < 1 || len(tabs) == 0 {
		return "", nil, 0
	}
	tabs = normalizeTabNumbers(tabs)
	cur = min(max(0, cur), len(tabs)-1)
	window := layout(tabs, cur, cols, previous, mode)
	line, hits := barStripRow(tabs, window, 0, window.start, cur, cols, multi, true, v)
	return line, hits, window.start
}

func barStripRow(tabs []label, window strip, baseIdx, leftOverflow, cur, cols int, multi, showAdd bool, v barView) (string, []hit) {
	if cols < 1 || len(tabs) == 0 {
		return "", nil
	}
	activeText := activeStyle
	if multi {
		activeText = activePlain
	}
	var b strings.Builder
	var hits []hit
	used := 0
	write := func(action int, style, s string) {
		if s == "" || used >= cols {
			return
		}
		w := plainWidth(s)
		if w > cols-used {
			s = cutWidth(s, cols-used, "")
			w = plainWidth(s)
		}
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

	if !window.compact && leftOverflow > 0 {
		style := overflowStyle(tabs, 0, leftOverflow)
		if v.hoverValid && v.hoverAction == overflowPrev {
			if style == muted || style == stateDim {
				style = pale
			}
			style += "\x1b[1m"
		}
		write(overflowPrev, style, fmt.Sprintf("‹%d ", leftOverflow))
	}

	if window.compact {
		i := baseIdx + window.start
		if i < 0 || i >= len(tabs) {
			i = 0
		}
		t := tabs[i]
		cw := window.widths[0]
		if t.buddy {
			hovered := v.hoverValid && v.hoverAction == i
			body, bodyW := buddyBodyStyled(t, i == cur, cw, multi, hovered)
			writeBody(i, body, bodyW)
			if bodyW < cw {
				write(ignore, stateDim, " │")
			}
		} else {
			mark, color, rank := statusOf(t)
			markW := plainWidth(mark)
			num := tabNumber(t, i)
			hint := t.closeHint != ""
			prefixStyle := barText
			if i == cur {
				prefixStyle = activeText
			}
			if hint {
				prefixStyle = hintStyle
			}
			if i == cur && rank == 8 && mark == "·" {
				color = muted
			}
			iconStyle := color
			if i == cur {
				iconStyle = activeBar + color + "\x1b[1m"
				if !multi {
					iconStyle += "\x1b[4m"
				}
			}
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
				w := plainWidth(plain)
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
				tw := plainWidth(title)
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
					closeStyle := stateDim
					if i == cur {
						closeStyle = activeText
					}
					if v.hoverValid && v.hoverAction == closeBase-i {
						if i == cur {
							closeStyle = activeBar + stateRed + "\x1b[1m"
							if !multi {
								closeStyle += "\x1b[4m"
							}
						} else {
							closeStyle = stateRed + "\x1b[1m"
						}
					}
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
		}
	} else {
		dropGap := func(j int) bool {
			if !v.dragging || v.dragTo < 0 || v.dragTo == v.dragFrom {
				return false
			}
			curIdx := baseIdx + window.start + j
			nextIdx := curIdx + 1
			return (v.dragTo == curIdx && v.dragTo > v.dragFrom) || (v.dragTo == nextIdx && v.dragTo < v.dragFrom)
		}
		for j, w := range window.widths {
			i := baseIdx + window.start + j
			t := tabs[i]
			showClose := j < len(window.close) && window.close[j]
			hovered := v.hoverValid && (v.hoverAction == i || v.hoverAction == closeBase-i)
			dimmed := v.dragging && i == v.dragFrom
			hasPrevGap := window.gap && j > 0 && !tabs[i-1].buddy
			hasNextGap := window.gap && j < len(window.widths)-1 && !t.buddy
			dropLeft := v.dragging && v.dragTo == i && v.dragTo < v.dragFrom && !hasPrevGap
			dropRight := v.dragging && v.dragTo == i && v.dragTo > v.dragFrom && !hasNextGap && !showClose
			body, bodyW := tabBodyRowStyled(t, i, i == cur, w, showClose, multi, hovered, dimmed, dropLeft, dropRight)
			writeBody(i, body, bodyW)
			if t.buddy && bodyW < w {
				write(ignore, stateDim, " │")
			}
			if showClose {
				closeStyle := stateDim
				if i == cur {
					closeStyle = activeText
				}
				if dimmed {
					if i == cur {
						closeStyle = activeBar + stateDim
						if !multi {
							closeStyle += "\x1b[4m"
						}
					} else {
						closeStyle = stateDim
					}
				} else if v.hoverValid && v.hoverAction == closeBase-i {
					if i == cur {
						closeStyle = activeBar + stateRed + "\x1b[1m"
						if !multi {
							closeStyle += "\x1b[4m"
						}
					} else {
						closeStyle = stateRed + "\x1b[1m"
					}
				}
				if t.closeHint != "" {
					closeStyle = hintStyle
				}
				closeLabel := " × "
				if v.dragging && v.dragTo == i && v.dragTo > v.dragFrom && !hasNextGap {
					write(closeBase-i, closeStyle, " ×")
					write(closeBase-i, accent+"\x1b[1m", "┃")
				} else {
					write(closeBase-i, closeStyle, closeLabel)
				}
			}
			if hasNextGap {
				// One cell of bar background between adjacent tabs; clicks
				// pass through to nothing rather than a neighbouring tab.
				if dropGap(j) {
					write(ignore, accent+"\x1b[1m", "┃")
				} else {
					write(ignore, "", " ")
				}
			}
		}
	}

	if !window.compact {
		rightW := 0
		if window.after > 0 {
			rightW = marker(window.after)
		}
		avail := cols - used - rightW
		if showAdd && avail >= 3 {
			addStyle := pale
			if v.hoverValid && v.hoverAction == addTab {
				addStyle = accent + "\x1b[1m"
			}
			write(addTab, addStyle, " + ")
		}
		if window.after > 0 {
			if pad := cols - used - rightW; pad > 0 {
				write(ignore, "", strings.Repeat(" ", pad))
			}
			style := overflowStyle(tabs, baseIdx+window.start+len(window.widths), len(tabs))
			if v.hoverValid && v.hoverAction == overflowNext {
				if style == muted || style == stateDim {
					style = pale
				}
				style += "\x1b[1m"
			}
			write(overflowNext, style, fmt.Sprintf(" %d›", window.after))
		} else if pad := cols - used; pad > 0 {
			write(ignore, "", strings.Repeat(" ", pad))
		}
	} else if showAdd && cols >= 4 {
		addStyle := pale
		if v.hoverValid && v.hoverAction == addTab {
			addStyle = accent + "\x1b[1m"
		}
		write(addTab, addStyle, " + ")
		if pad := cols - used; pad > 0 {
			write(ignore, "", strings.Repeat(" ", pad))
		}
	}
	if pad := cols - used; pad > 0 {
		write(ignore, "", strings.Repeat(" ", pad))
	}
	b.WriteString(reset)
	return b.String(), hits
}

// bar renders the single-row adaptive tab strip. Optional width mode defaults
// to "normal".
func bar(tabs []label, cur, cols, previous int, widthMode ...string) (string, []hit, int) {
	mode := tabWidthNormal
	if len(widthMode) > 0 && widthMode[0] != "" {
		mode = normalizeTabWidth(widthMode[0])
	}
	lines, hits, first := renderBarView(tabs, cur, cols, previous, barView{mode: mode, rows: 1})
	return lines[0], hits, first
}

// barView carries the launcher overlays painted on the bar's text row.
type barView struct {
	mode         string
	rows         int
	wrap         bool
	flash        string
	flashStyle   string
	flashFade    float64
	copied       string
	copiedFade   float64
	button       string
	buttonStyle  string
	notice       string
	rename       string
	ruleOverride bool
	ruleFrom     int
	ruleTo       int
	ruleGlow     float64
	hoverAction  int
	hoverValid   bool
	dragging     bool
	dragFrom     int
	dragTo       int
}

// activeColumns returns the column span of the active tab (body plus close
// button when present) from the bar's horizontal hits.
func activeColumns(hits []hit, cur int) (int, int, bool) {
	from, to := -1, -1
	for _, h := range hits {
		if h.action != cur && h.action != closeBase-cur {
			continue
		}
		if from < 0 || h.from < from {
			from = h.from
		}
		if h.to > to {
			to = h.to
		}
	}
	if from < 0 || to <= from {
		return 0, 0, false
	}
	return from, to, true
}

// barRuleLine paints the full-width light separator with a bold accent bar
// (amber for a close confirmation) under the active tab's columns.
func barRuleLine(cols, from, to int, hint bool) string {
	return barRuleLineStyled(cols, from, to, hint, 0)
}

func barRuleLineStyled(cols, from, to int, hint bool, glow float64) string {
	cols = max(0, cols)
	from = max(0, min(cols, from))
	to = max(from, min(cols, to))
	color := stateBlue
	baseRGB := rgbBlue
	if hint {
		color = stateAmber
		baseRGB = rgbAmber
	}
	var b strings.Builder
	b.WriteString(reset + bg + stateDim)
	if from > 0 {
		b.WriteString(strings.Repeat("─", from))
	}
	span := to - from
	if span > 0 {
		if glow > 0 && span >= 3 {
			edge := mixColorANSI(baseRGB, rgbDim, 0.35)
			mid := mixColorANSI(baseRGB, rgbWhite, 0.32*clamp01(glow))
			b.WriteString(reset + bg + edge + "━")
			b.WriteString(reset + bg + mid + strings.Repeat("━", span-2))
			b.WriteString(reset + bg + edge + "━")
		} else {
			if glow > 0 {
				color = mixColorANSI(baseRGB, rgbWhite, 0.32*clamp01(glow))
			}
			b.WriteString(reset + bg + color + strings.Repeat("━", span))
		}
	}
	if to < cols {
		b.WriteString(reset + bg + stateDim + strings.Repeat("─", cols-to))
	}
	b.WriteString(reset)
	return b.String()
}

// barTopLine paints the extra top padding row of a three-row bar with the
// active tab's column span filled in the active background.
func barTopLine(cols, from, to int) string {
	cols = max(0, cols)
	from = max(0, min(cols, from))
	to = max(from, min(cols, to))
	var b strings.Builder
	b.WriteString(reset + bg)
	if from > 0 {
		b.WriteString(strings.Repeat(" ", from))
	}
	if to > from {
		b.WriteString(reset + activeBar + strings.Repeat(" ", to-from))
	}
	if to < cols {
		b.WriteString(reset + bg + strings.Repeat(" ", cols-to))
	}
	b.WriteString(reset)
	return b.String()
}

// renderBarView builds a 1, 2 or 3 row bar frame. All rows are cols cells wide
// (notice and rename lines keep their historical shorter form).
func renderBarView(tabs []label, cur, cols, previous int, v barView) ([]string, []hit, int) {
	lines, hits, _, first := renderBarViewRows(tabs, cur, cols, previous, v)
	return lines, hits, first
}

func renderBarViewRows(tabs []label, cur, cols, previous int, v barView) ([]string, []hit, [][]hit, int) {
	rows := v.rows
	if rows < 1 {
		rows = 1
	}
	if rows > 3 {
		rows = 3
	}
	if cols < 1 || len(tabs) == 0 {
		return make([]string, rows), nil, nil, 0
	}
	tabs = normalizeTabNumbers(tabs)
	cur = min(max(0, cur), len(tabs)-1)
	mode := normalizeTabWidth(v.mode)
	button := ""
	bw := cols
	if v.button != "" && cols >= 52 {
		button = v.button
		bw = cols - plainWidth(button)
		if bw < 1 {
			bw = 1
		}
	}
	applyRow0Overlays := func(line string, hits []hit) (string, []hit) {
		if v.rename != "" {
			return v.rename, nil
		}
		if v.copied != "" && len(hits) > 0 {
			cw := plainWidth(v.copied)
			if bw-hits[len(hits)-1].to >= cw {
				copiedStyle := stateGreen
				if v.copiedFade > 0 {
					copiedStyle = mixColorANSI(rgbGreen, rgbBG, v.copiedFade)
				}
				line = cutWidth(line, bw-cw, "") + reset + bg + copiedStyle + v.copied + reset
			}
		}
		if v.flash != "" {
			fStyle := v.flashStyle
			if v.flashFade > 0 {
				if c, ok := statusRGB(fStyle); ok {
					fStyle = mixColorANSI(c, rgbBG, v.flashFade)
				}
			}
			line = flashBar(line, bw, v.flash, fStyle)
			hits = visibleBarHits(hits, bw, v.flash)
		}
		if button != "" {
			line += bg + v.buttonStyle + button + reset
			hits = append(hits, hit{bw, cols, toggleSidebar})
		}
		if v.notice != "" {
			text := cut(v.notice, cols)
			line = "\x1b[33m" + text + reset + strings.Repeat(" ", max(0, cols-plainWidth(text)))
			hits = nil
		}
		return line, hits
	}
	if v.wrap && rows >= 2 && len(tabs) > 1 && cols >= 20 && v.rename == "" && v.notice == "" && shouldWrapTabs(tabs, bw, mode) {
		ms := layoutTwoRows(tabs, cur, bw, cols, previous, mode)
		line0, hits0 := barStripRow(tabs, ms.rows[0], ms.offsets[0], ms.first, cur, bw, true, false, v)
		line0, hits0 = applyRow0Overlays(line0, hits0)
		line1, hits1 := barStripRow(tabs, ms.rows[1], ms.offsets[1], 0, cur, cols, true, true, v)
		rowHits := [][]hit{hits0, hits1}
		flatHits := make([]hit, 0, len(hits0)+len(hits1))
		flatHits = append(flatHits, hits0...)
		flatHits = append(flatHits, hits1...)
		out := make([]string, rows)
		out[0] = line0
		out[1] = line1
		if rows >= 3 {
			from, to, ok := activeColumns(hits1, cur)
			if ok {
				ruleFrom, ruleTo := from, to
				if v.ruleOverride {
					ruleFrom, ruleTo = v.ruleFrom, v.ruleTo
				}
				out[rows-1] = barRuleLineStyled(cols, ruleFrom, ruleTo, tabs[cur].closeHint != "", v.ruleGlow)
			} else {
				out[rows-1] = barRuleLine(cols, 0, 0, false)
			}
		}
		return out, flatHits, rowHits, ms.first
	}
	line, hits, first := barStripStyled(tabs, cur, bw, previous, mode, rows > 1, v)
	line, hits = applyRow0Overlays(line, hits)
	from, to, _ := activeColumns(hits, cur)
	ruleFrom, ruleTo := from, to
	if v.ruleOverride {
		ruleFrom, ruleTo = v.ruleFrom, v.ruleTo
	}
	hint := tabs[cur].closeHint != ""
	textIdx := 0
	if rows == 3 {
		textIdx = 1
	}
	out := make([]string, rows)
	for r := range rows {
		switch {
		case r == textIdx:
			out[r] = line
		case rows == 3 && r == 0:
			out[r] = barTopLine(cols, from, to)
		case r == rows-1:
			out[r] = barRuleLineStyled(cols, ruleFrom, ruleTo, hint, v.ruleGlow)
		default:
			out[r] = reset + bg + strings.Repeat(" ", cols) + reset
		}
	}
	return out, hits, [][]hit{hits}, first
}

// barLines renders a bar frame without launcher overlays, for tests and
// pure layout checks.
func barLines(tabs []label, cur, cols, previous int, mode string, rows int) ([]string, []hit, int) {
	return renderBarView(tabs, cur, cols, previous, barView{mode: mode, rows: rows})
}

// barFrame renders the launcher bar, including flash, copied marker, sidebar
// toggle, notice, rename overlays and smooth active-indicator glide.
func (a *app) barFrame(labels []label) ([]string, []hit, [][]hit, int) {
	now := a.animNow
	motionOn := !now.IsZero() && subMotionMode(a.settings.appearance.Motion) != "off"
	v := barView{
		mode:       a.settings.appearance.TabWidth,
		rows:       a.barRows(),
		wrap:       a.settings.appearance.tabWrapEnabled(),
		flash:      a.flash,
		flashStyle: a.flashStyle,
		notice:     a.notice,
	}
	if !a.copiedUntil.IsZero() {
		v.copied = local("✓ 已复制  ", "✓ Copied  ")
		if motionOn {
			if rem := a.copiedUntil.Sub(now); rem > 0 && rem < barFadeDuration {
				v.copiedFade = clamp01(1 - float64(rem)/float64(barFadeDuration))
			}
		}
	}
	if motionOn && a.flash != "" && !a.flashUntil.IsZero() {
		if rem := a.flashUntil.Sub(now); rem > 0 && rem < barFadeDuration {
			v.flashFade = clamp01(1 - float64(rem)/float64(barFadeDuration))
		}
	}
	if a.total >= 52 {
		v.button = a.panelButton()
		v.buttonStyle = muted
		if a.side.open {
			v.buttonStyle = highlight + accent
			if a.barHoverSet && a.barHover == toggleSidebar {
				v.buttonStyle = highlight + pale
			}
		} else if a.barHoverSet && a.barHover == toggleSidebar {
			v.buttonStyle = pale
		}
	}
	if a.barHoverSet {
		v.hoverValid = true
		v.hoverAction = a.barHover
	}
	if a.dragSource != nil && a.dragMoved && a.dragTarget >= 0 {
		if from := slices.Index(a.tabs, a.dragSource); from >= 0 && a.dragTarget != from {
			v.dragging = true
			v.dragFrom = from
			v.dragTo = a.dragTarget
		}
	}
	if a.rename != nil {
		v.rename = a.renameBar(a.total)
	}
	rows, hits, rowHits, first := renderBarViewRows(labels, a.current, a.total, a.first, v)
	ruleHits := hits
	if len(rowHits) > 1 {
		ruleHits = rowHits[len(rowHits)-1]
	}
	targetFrom, targetTo, ok := activeColumns(ruleHits, a.current)
	hasRule := (len(rowHits) <= 1 && v.rows > 1) || (len(rowHits) > 1 && v.rows >= 3)
	if !ok || !hasRule || !motionOn {
		a.barGlideActive = false
		if ok && hasRule {
			a.lastRuleFrom, a.lastRuleTo, a.lastRuleValid = targetFrom, targetTo, true
		} else {
			a.lastRuleValid = false
		}
		return rows, hits, rowHits, first
	}
	if a.barGlideActive {
		p := float64(now.Sub(a.barGlideStart)) / float64(barGlideDuration)
		if p >= 1 {
			a.barGlideActive = false
			a.lastRuleFrom, a.lastRuleTo, a.lastRuleValid = targetFrom, targetTo, true
		} else {
			e := easeOutCubic(p)
			curFrom := a.barGlideFrom + int(math.Round(float64(targetFrom-a.barGlideFrom)*e))
			curTo := a.barGlideTo + int(math.Round(float64(targetTo-a.barGlideTo)*e))
			if curTo <= curFrom {
				curTo = min(a.total, curFrom+1)
			}
			hint := len(labels) > 0 && a.current >= 0 && a.current < len(labels) && labels[a.current].closeHint != ""
			rows[len(rows)-1] = barRuleLineStyled(a.total, curFrom, curTo, hint, math.Sin(math.Pi*clamp01(p)))
			a.lastRuleFrom, a.lastRuleTo, a.lastRuleValid = curFrom, curTo, true
		}
	} else {
		a.lastRuleFrom, a.lastRuleTo, a.lastRuleValid = targetFrom, targetTo, true
	}
	return rows, hits, rowHits, first
}

// barLayoutCache memoizes the bar's wrap decision (shouldWrapTabs). Layout
// depends on tab labels, the available width, the tab-width/wrap settings and
// the panel button label; changing calls invalidate it through
// invalidateBarLayout and the label signature catches direct edits.
type barLayoutCache struct {
	valid   bool
	gen     uint64
	cols    int
	mode    string
	button  string
	sig     uint64
	wrapFit bool
}

// invalidateBarLayout drops the cached bar layout so the next barTabRows or
// barRows call recomputes it.
func (a *app) invalidateBarLayout() {
	a.barLayoutGen++
	a.barLayout.valid = false
}

// barLabelSig hashes everything that affects a tab's measured width in the
// bar (number, pinned/buddy flags, display name and close hint).
func barLabelSig(tabs []*tab, buddyName string) uint64 {
	const (
		offset uint64 = 14695981039346656037
		prime  uint64 = 1099511628211
	)
	h := offset
	mix := func(s string) {
		for i := 0; i < len(s); i++ {
			h ^= uint64(s[i])
			h *= prime
		}
		h ^= 0xff
		h *= prime
	}
	mixInt := func(n int) {
		h ^= uint64(n)
		h *= prime
	}
	for _, t := range tabs {
		if t == nil {
			mixInt(-1)
			continue
		}
		mixInt(t.number)
		var flags uint64
		if t.pinned {
			flags |= 1
		}
		if t.buddy {
			flags |= 2
		}
		h ^= flags
		h *= prime
		mix(t.closeHint)
		mix(t.customName)
		mix(t.name)
		mix(t.caption)
		if t.buddy {
			mix(buddyName)
		}
	}
	return h
}

func (a *app) barTabRows() int {
	if !a.settings.appearance.tabWrapEnabled() || len(a.tabs) <= 1 {
		return 1
	}
	cols := a.total
	if cols <= 0 {
		cols = a.w
	}
	if cols < 20 {
		return 1
	}
	mode := a.settings.appearance.TabWidth
	buddyName := ""
	if a.buddyLoaded {
		buddyName = a.buddyDisplayName()
	}
	// The sidebar toggle label takes width from the tab strip on wide windows.
	button := ""
	if cols >= 52 {
		button = a.shortcuts().labels[toggleSidebar]
		if button == "" {
			button = local("侧边栏", "Sidebar")
		}
	}
	sig := barLabelSig(a.tabs, buddyName)
	c := &a.barLayout
	if !(c.valid && c.gen == a.barLayoutGen && c.cols == cols && c.mode == mode && c.button == button && c.sig == sig) {
		bw := cols
		if b := a.panelButton(); b != "" && cols >= 52 {
			bw -= plainWidth(b)
			if bw < 1 {
				bw = 1
			}
		}
		labels := make([]label, len(a.tabs))
		for i, t := range a.tabs {
			labels[i] = a.tabLabel(t)
		}
		*c = barLayoutCache{
			valid:   true,
			gen:     a.barLayoutGen,
			cols:    cols,
			mode:    mode,
			button:  button,
			sig:     sig,
			wrapFit: shouldWrapTabs(labels, bw, mode),
		}
	}
	if !c.wrapFit {
		return 1
	}
	full := a.fullH
	if full <= 0 {
		full = a.h + 2
	}
	if full-2 < 4 {
		return 1
	}
	return 2
}

// barRows is the number of terminal rows the top bar currently occupies.
// Multi-row bars fall back on very short windows so the content pane stays usable.
func (a *app) barRows() int {
	if a.barTabRows() == 2 {
		rows := 2
		if a.settings.appearance.TabBarHeight >= 2 {
			rows = 3
		}
		full := a.fullH
		if full <= 0 {
			full = a.h + rows
		}
		if full-rows < 4 {
			rows = 2
		}
		if full-rows < 4 {
			return 1
		}
		return rows
	}
	rows := a.settings.appearance.TabBarHeight
	if rows < 1 {
		rows = 1
	}
	if rows > 3 {
		rows = 3
	}
	full := a.fullH
	if full <= 0 {
		// Tests and callers that only track the pane height: assume the
		// historical one-row bar plus the requested rows.
		full = a.h + rows
	}
	if rows > 1 && full-rows < 3 {
		return 1
	}
	return rows
}

func (a *app) clearBarHits() {
	a.hits = nil
	a.barRowHits = nil
}

func (a *app) barActionAt(p pointer) int {
	if len(a.barRowHits) > 1 {
		row := min(max(0, p.y-1), len(a.barRowHits)-1)
		return tabAt(a.barRowHits[row], p.x-1)
	}
	return tabAt(a.hits, p.x-1)
}

func (a *app) tabIndexAt(p pointer) int {
	action := a.barActionAt(p)
	if action >= 0 && action < len(a.tabs) {
		return action
	}
	if i := closeBase - action; i >= 0 && i < len(a.tabs) {
		return i
	}
	return -1
}

func (a *app) syncBarHeight() {
	if a.fullH <= 0 || a.total <= 0 {
		return
	}
	wantH := max(1, a.fullH-a.barRows())
	if wantH != a.h {
		a.fit(a.total, wantH)
	}
}

// onBar reports whether a 1-based terminal row belongs to the top bar.
func (a *app) onBar(screenY int) bool {
	return screenY >= 1 && screenY <= a.barRows()
}

// paneY maps a 1-based terminal row to the 0-based content pane row.
func (a *app) paneY(screenY int) int {
	return screenY - a.barRows() - 1
}

// screenY maps a 0-based content pane row to a 1-based terminal row.
func (a *app) screenY(paneRow int) int {
	return paneRow + a.barRows() + 1
}
