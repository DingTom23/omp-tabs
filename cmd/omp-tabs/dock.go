package main

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// OMP holds its inline dock at the screen bottom during work. After a
// collapse or replay, the padding above it can be most of the terminal.
// Move the dock as a unit, without scrolling the transcript to fill the gap.
type dockLayout struct {
	statusLayout
	start, shift, room int // after joining the pulse, before moving the dock
}

func (d dockLayout) visibleY(y int) int {
	y = d.statusLayout.visibleY(y)
	if y >= d.start {
		y += d.shift
	}
	return y
}

func (d dockLayout) sourceY(y int) int {
	if y >= d.start+d.shift {
		y -= d.shift
	} else if y >= d.start {
		return -1 // Extra space requested with the wheel has no mouse target.
	}
	return d.statusLayout.sourceY(y)
}

var liveMeter = regexp.MustCompile("^(?:" + pulseCount + "|" + pulseWait + "|Working(?:…|\\.\\.\\.)?)(?:$| · |  )")

func blankRow(line string) bool {
	return strings.TrimSpace(ansi.Strip(line)) == ""
}

// Only cross a recognized dock panel. Its separator and every row in the
// panel must survive the move, including any native mouse targets.
func panelEnd(lines []string, start int) int {
	head := strings.TrimSpace(ansi.Strip(lines[start]))
	if head != "TODO" && !strings.HasPrefix(head, "Subagents · ") {
		return pendingEnd(lines, start)
	}
	end := start + 1
	for end < len(lines) && !blankRow(lines[end]) {
		end++
	}
	if end == start+1 || (head == "TODO" && !strings.HasPrefix(strings.TrimSpace(ansi.Strip(lines[end-1])), "└──")) {
		return start
	}
	return end
}

// Recognize the working meter even when there is no Thinking pulse. Keep
// queued prompts, the todo tree and subagents attached above the meter.
func workingStart(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.Contains(lines[i], "⎋") && !strings.Contains(lines[i], "Esc") && !strings.Contains(lines[i], "esc") && !strings.Contains(lines[i], "ESC") {
			continue
		}
		work := strings.TrimRight(ansi.Strip(lines[i]), " \r\t")
		prefix := workLine.FindString(work)
		if prefix == "" || !liveMeter.MatchString(work[len(prefix):]) {
			continue
		}
		for i > 0 {
			end := i
			for end > 0 && blankRow(lines[end-1]) {
				end--
			}
			if end == 0 || end == i {
				break
			}
			start := end - 1
			for start > 0 && !blankRow(lines[start-1]) {
				start--
			}
			if panelEnd(lines[:end], start) != end {
				break
			}
			i = start
		}
		return i
	}
	return -1
}

func packDock(lines []string, width, cursor, extra int) dockLayout {
	d := dockLayout{statusLayout: packStatus(lines, width)}
	d.start = d.at
	if d.removed == 0 {
		d.start = workingStart(lines)
		if d.start < 0 {
			return dockLayout{}
		}
	}
	// Leave the dock's own separator. Do not trim blank lines elsewhere.
	top := d.start
	for top > 0 && blankRow(lines[top-1]) {
		top--
	}
	top = min(top+1, d.start)
	last := len(lines) - 1
	floor := max(d.start, d.statusLayout.visibleY(cursor))
	for last > floor && blankRow(lines[last]) {
		last--
	}
	d.room = d.start - top + len(lines) - 1 - last
	d.shift = top + min(extra, d.room) - d.start
	switch {
	case d.shift < 0:
		copy(lines[d.start+d.shift:], lines[d.start:])
		clear(lines[len(lines)+d.shift:])
	case d.shift > 0:
		copy(lines[d.start+d.shift:], lines[d.start:])
		clear(lines[d.start : d.start+d.shift])
	}
	return d
}

func (t *tab) layoutDock(lines []string, width int) dockLayout {
	if !t.busy || t.waiting || t.vt.IsAltScreen() {
		return dockLayout{}
	}
	return packDock(lines, width, t.vt.CursorPosition().Y, t.dockGap)
}

// A downward wheel tick at the live edge can pull the dock down. Reverse
// those ticks before entering scrollback. Page keys still page the transcript.
func (a *app) wheel(delta int) {
	t := a.active
	adjustGap := (delta < 0 && t.dock.room > 0) || (delta > 0 && t.dockGap > 0)
	if t.scroll == 0 && t.busy && !t.waiting && adjustGap {
		t.dockGap = max(0, min(t.dock.room, t.dockGap-delta))
		a.dirty = true
		return
	}
	a.scrollBy(delta)
}
