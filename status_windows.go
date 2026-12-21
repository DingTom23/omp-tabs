package main

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// OMP 19.8 renders the live hidden-thinking pulse in the transcript and
// the working label in the dock. Recognize only that pair, not headings,
// completed thoughts, or text in a command card.
var pulseLine = regexp.MustCompile(`^([ \t]*[✻✼❉❊✺✹✸✶✳] Thinking)(?: · [0-9.,kKmMbB]+(?: · [0-9.]+)? toks/s)?$`)
var workLine = regexp.MustCompile(`^[ \t]*(?:⎋|esc|Esc|ESC)[ \t]+`)

type statusLayout struct{ at, removed int }

func (s statusLayout) visibleY(y int) int {
	if s.removed > 0 && y > s.at {
		return max(s.at, y-s.removed)
	}
	return y
}
func (s statusLayout) sourceY(y int) int {
	if s.removed > 0 && y > s.at {
		return y + s.removed
	}
	return y
}

func packStatus(lines []string, width int) statusLayout {
	for i := len(lines) - 2; i >= 0; i-- {
		if !strings.Contains(lines[i], "Thinking") {
			continue
		}
		head := strings.TrimRight(ansi.Strip(lines[i]), " \r\t")
		m := pulseLine.FindStringSubmatch(head)
		if m == nil {
			continue
		}
		// The dock can stay at the bottom of a tall terminal. Only cross
		// blank rows, regardless of how far it is from the transcript.
		for j := i + 1; j < len(lines); j++ {
			work := strings.TrimRight(ansi.Strip(lines[j]), " \r\t")
			if strings.TrimSpace(work) == "" {
				continue
			}
			prefix := workLine.FindString(work)
			if prefix == "" || len(work) == len(prefix) {
				break
			}
			message := work[len(prefix):]
			full := ansi.Cut(lines[i], 0, ansi.StringWidth(head)) + reset
			if message != "Working…" && message != "Working..." && message != "Working" {
				// Preserve the original per-character shimmer and token rate if
				// there is room. Give the actual progress text priority on narrow TTYs.
				if ansi.StringWidth(head)+3+ansi.StringWidth(message) > width {
					full = ansi.Cut(lines[i], 0, ansi.StringWidth(m[1])) + reset
				}
				separator := " · "
				room := width - ansi.StringWidth(full)
				if room < 9 {
					separator = " "
				}
				available := room - ansi.StringWidth(separator)
				if available > 1 {
					body := ansi.Cut(lines[j], ansi.StringWidth(prefix), ansi.StringWidth(work))
					full += muted + separator + reset + cut(body, available) + reset
				}
			}
			lines[i] = cut(full, width) + reset
			copy(lines[i+1:], lines[j+1:])
			clear(lines[len(lines)-(j-i):])
			return statusLayout{at: i, removed: j - i}
		}
	}
	return statusLayout{}
}
