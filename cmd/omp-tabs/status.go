package main

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// OMP 19.8 renders the live hidden-thinking pulse in the transcript and
// the working label in the dock. Recognize only that pair, not headings,
// completed thoughts, or text in a command card.
const (
	pulseTime  = `(?:[0-9]+m)?[0-9]+s`
	pulseRate  = `[0-9.,kKmMbB]+(?: · [0-9.]+)? toks/s`
	pulseWait  = `(?:等待响应 |Waiting )?` + pulseTime
	pulseQuiet = `(?:idle ` + pulseTime + `|` + pulseTime + ` 无新数据)`
	pulseCount = `≈?[0-9,]+ tokens(?: · ` + pulseTime + `)?(?: · ` + pulseQuiet + `)?`
)

var pulseLine = regexp.MustCompile(`^([ \t]*[✻✼❉❊✺✹✸✶✳] Thinking)(?: · (?:` + pulseRate + "|" + pulseWait + "|" + pulseCount + `))?$`)

// OMP's row starts with the key that stops the run. The extension's starts
// with a turning star and ends with the key.
var workLine = regexp.MustCompile(`^[ \t]*(?:⎋|esc|Esc|ESC|[✢✶✻✽])[ \t]+`)
var workStop = regexp.MustCompile(`[ \t]{2,}(?:⎋|esc|Esc|ESC)$`)
var workMeter = regexp.MustCompile(`^(?:` + pulseCount + `|` + pulseWait + `|` + pulseRate + `)(?: · |$)`)
var queueHeading = regexp.MustCompile(`^(?:Steering|After yield)\s*[·•⋅.]\s*([1-9][0-9]*)$`)

// OMP shows these short confirmations in the dock between the transcript and
// the working row. Ctrl+O for example leaves one there until the next output.
var dockNotice = regexp.MustCompile(`^(?:Tool output expansion: (?:enabled|disabled)|Tool activity: (?:detailed|concise|hidden)|Thinking blocks: (?:hidden|visible))$`)

// Pending messages and other dock panels stay below the joined status.
// Only the surrounding blank rows and the original work line disappear.
type statusLayout struct {
	at, removed            int
	pendingAt, pendingRows int
}

// The joined status sits below the pending panels, matching the no-pulse
// dock order: queued prompts, TODO and subagents stay above the meter.
func (s statusLayout) visibleY(y int) int {
	if s.removed == 0 || y < s.at {
		return y
	}
	if s.pendingRows > 0 && y >= s.pendingAt && y < s.pendingAt+s.pendingRows {
		return s.at + y - s.pendingAt
	}
	if y <= s.at+s.pendingRows+s.removed {
		return s.at + s.pendingRows
	}
	return y - s.removed
}
func (s statusLayout) sourceY(y int) int {
	if s.removed == 0 || y < s.at {
		return y
	}
	if s.pendingRows > 0 && y < s.at+s.pendingRows {
		return s.pendingAt + y - s.at
	}
	if y == s.at+s.pendingRows {
		return s.at + s.pendingRows + s.removed
	}
	return y + s.removed
}

// OMP's dock renders one or two queue headings, the declared number
// of single-line previews under each, then one edit hint. Never scan
// through arbitrary transcript text in search of a status line.
func pendingEnd(lines []string, start int) int {
	y := start
	for y < len(lines) {
		line := strings.TrimSpace(ansi.Strip(lines[y]))
		if y == start && line == "Restored last queued message to editor" {
			return y + 1
		}
		m := queueHeading.FindStringSubmatch(line)
		if m == nil {
			if y > start && (strings.HasSuffix(line, " to edit") || (strings.HasPrefix(line, "└ ") && strings.HasSuffix(line, "…"))) {
				return y + 1
			}
			return start
		}
		count, err := strconv.Atoi(m[1])
		y++
		if err != nil || count > len(lines)-y {
			return start
		}
		for n := 1; n <= count; n++ {
			number, _, ok := strings.Cut(strings.TrimSpace(ansi.Strip(lines[y])), ".")
			if !ok || number != strconv.Itoa(n) {
				return start
			}
			y++
		}
	}
	return start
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
		layout := statusLayout{at: i}
		for j := i + 1; j < len(lines); j++ {
			work := strings.TrimRight(ansi.Strip(lines[j]), " \r\t")
			if strings.TrimSpace(work) == "" {
				continue
			}
			if dockNotice.MatchString(strings.TrimSpace(work)) {
				if layout.pendingRows == 0 {
					layout.pendingAt = j
				}
				layout.pendingRows = j - layout.pendingAt + 1
				continue
			}
			prefix := workLine.FindString(work)
			if prefix == "" || len(work) == len(prefix) {
				end := panelEnd(lines, j)
				if end == j {
					break
				}
				if layout.pendingRows == 0 {
					layout.pendingAt = j
				}
				layout.pendingRows = end - layout.pendingAt
				j = end - 1
				continue
			}
			message := work[len(prefix):]
			skip := 0
			if strings.ContainsAny(prefix, "✢✶✻✽") {
				// The extension paints its own meter and stop key on the work
				// row. When it joins a Thinking pulse that is still bare (the
				// first frame of a new request), the pulse takes over that
				// meter; once the pulse is decorated, its copy wins and only
				// the progress text remains. The dock's stop key never joins.
				if loc := workStop.FindStringIndex(message); loc != nil {
					message = message[:loc[0]]
				}
				if len(head) > len(m[1]) {
					if loc := workMeter.FindStringIndex(message); loc != nil {
						skip = ansi.StringWidth(message[:loc[1]])
						message = message[loc[1]:]
					}
				}
			}
			full := ansi.Cut(lines[i], 0, ansi.StringWidth(head)) + reset
			if message != "Working…" && message != "Working..." && message != "Working" {
				// Keep the count visible on narrow terminals. The older native
				// rate-only badge can yield its room to the progress text.
				if strings.HasSuffix(head, "toks/s") && ansi.StringWidth(head)+3+ansi.StringWidth(message) > width {
					full = ansi.Cut(lines[i], 0, ansi.StringWidth(m[1])) + reset
				}
				if message != "" {
					separator := " · "
					room := width - ansi.StringWidth(full)
					if room < 9 {
						separator = " "
					}
					available := room - ansi.StringWidth(separator)
					if available > 1 {
						start := ansi.StringWidth(prefix) + skip
						body := ansi.Cut(lines[j], start, start+ansi.StringWidth(message))
						full += muted + separator + reset + cut(body, available) + reset
					}
				}
			}
			// Keep the dock order stable: pending panels first, then the
			// joined status row at the bottom (where the working row was).
			copy(lines[i:i+layout.pendingRows], lines[layout.pendingAt:layout.pendingAt+layout.pendingRows])
			lines[i+layout.pendingRows] = cut(full, width) + reset
			copy(lines[i+layout.pendingRows+1:], lines[j+1:])
			layout.removed = j - i - layout.pendingRows
			clear(lines[len(lines)-layout.removed:])
			return layout
		}
	}
	return statusLayout{}
}
