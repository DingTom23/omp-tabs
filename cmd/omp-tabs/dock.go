package main

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// OMP holds its inline dock at the screen bottom during work. After a
// collapse or replay, the padding above it can be most of the terminal.
// Close that gap by moving the dock up as a unit. liveFill then brings the
// dock back to the bottom row with earlier output above it. On short
// transcripts with no scrollback to fill, pinEditorToBottom anchors the inline
// Prompt editor (and any working dock above it) to the bottom of the viewport,
// matching Claude Code's bottom-docked input layout.
type dockLayout struct {
	statusLayout
	start, shift       int // after joining the pulse, before moving the dock up (shift <= 0)
	pinStart, pinShift int // after liveFill, pinning the editor/dock down to viewport bottom (pinShift > 0)
}

func (d dockLayout) active() bool {
	return d.removed > 0 || d.shift != 0 || d.pinShift != 0
}

func (d dockLayout) visibleY(y int) int {
	y = d.statusLayout.visibleY(y)
	if d.shift != 0 && y >= d.start {
		y += d.shift
	}
	if d.pinShift > 0 && y >= d.pinStart {
		y += d.pinShift
	}
	return y
}

func (d dockLayout) sourceY(y int) int {
	if d.pinShift > 0 {
		if y >= d.pinStart && y < d.pinStart+d.pinShift {
			return -1
		}
		if y >= d.pinStart+d.pinShift {
			y -= d.pinShift
		}
	}
	if d.shift != 0 && y >= d.start+d.shift {
		y -= d.shift
	}
	return d.statusLayout.sourceY(y)
}

// At the live edge the pane ends on OMP's last row, as a terminal would.
// When OMP leaves blank rows under it (an idle collapse, or a working dock
// that packDock moved up), show that many rows of scrollback above instead.
// Short transcripts have no history to show and keep the space below.
func liveFill(lines []string, cursor, history int) int {
	last := min(max(0, cursor), len(lines)-1)
	for y := len(lines) - 1; y > last; y-- {
		if !blankRow(lines[y]) {
			last = y
			break
		}
	}
	return max(0, min(history, len(lines)-1-last))
}

var liveMeter = regexp.MustCompile("^(?:" + pulseCount + "|" + pulseWait + "|Working(?:…|\\.\\.\\.)?)(?:$| · |  )")

func blankRow(line string) bool {
	return strings.TrimSpace(ansi.Strip(line)) == ""
}

func isRuleRow(line string, totalW int) bool {
	plain := ansi.Strip(line)
	minRule := max(10, totalW/4)
	count := 0
	for _, r := range plain {
		switch r {
		case '─', '━', '═', '―', '⎯', '╌', '┄', '┈':
			count++
		}
	}
	return count >= minRule
}

// detectEditorBounds locates the top horizontal border rule (editorTopY) and
// the last occupied content row (footerY) of OMP's inline Prompt editor across
// the entire pane — even on short fresh inline sessions where rows below the
// editor are blank. Both top and bottom border rules must be present so stray
// horizontal dividers in regular output are never misclassified as an editor.
func detectEditorBounds(lines []string, totalW int) (editorTopY, footerY int) {
	if len(lines) < 4 || totalW < 16 {
		return -1, -1
	}
	lastContent := -1
	for y := len(lines) - 1; y >= 0; y-- {
		if !blankRow(lines[y]) {
			lastContent = y
			break
		}
	}
	if lastContent < 2 {
		return -1, lastContent
	}
	// Scan upward from the last non-blank content row to find the editor's
	// bottom rule and matching top rule (supports multi-line prompts and
	// autocomplete/footer rows beneath the bottom rule).
	bottomRule := -1
	stop := max(0, lastContent-40)
	for y := lastContent; y >= stop; y-- {
		if isRuleRow(lines[y], totalW) {
			if bottomRule < 0 {
				if lastContent-y > 16 {
					return -1, lastContent
				}
				bottomRule = y
			} else if bottomRule-y >= 2 {
				return y, lastContent
			}
		}
	}
	return -1, lastContent
}

func detectEditorTopRow(lines []string, totalW int) int {
	top, _ := detectEditorBounds(lines, totalW)
	return top
}

// pinEditorToBottom anchors OMP's inline Prompt editor (and any active working
// dock attached directly above it) to the bottom of the live viewport when the
// transcript is shorter than one screen.
func (d *dockLayout) pinEditorToBottom(lines []string, width, fill int) {
	if len(lines) < 4 || width < 16 {
		return
	}
	targetBottom := len(lines) - 1 - fill
	if targetBottom < 3 {
		return
	}
	editorTop, footerY := detectEditorBounds(lines, width)
	if editorTop < 0 || footerY < editorTop || footerY >= targetBottom {
		return
	}
	blockStart := editorTop
	if d.removed > 0 || d.shift != 0 {
		if dockTop := d.start + d.shift; dockTop >= 0 && dockTop < blockStart {
			blockStart = dockTop
		}
	} else if w := workingStart(lines[:editorTop]); w >= 0 {
		blockStart = w
	}
	shift := targetBottom - footerY
	if shift <= 0 || footerY+shift >= len(lines) {
		return
	}
	copy(lines[blockStart+shift:footerY+1+shift], lines[blockStart:footerY+1])
	clear(lines[blockStart : blockStart+shift])
	d.pinStart = blockStart
	d.pinShift = shift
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

func packDock(lines []string, width int) dockLayout {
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
	d.shift = min(top+1, d.start) - d.start
	if d.shift < 0 {
		copy(lines[d.start+d.shift:], lines[d.start:])
		clear(lines[len(lines)+d.shift:])
	}
	return d
}

func (t *tab) layoutDock(lines []string, width int) dockLayout {
	// The window title can drop busy between a finished tool and the next
	// request while the extension still reports the turn. Keep packing then
	// so the pulse and progress never sit on separate rows for a frame.
	if (!t.busy && !t.working) || t.waiting || t.vt.IsAltScreen() {
		return dockLayout{}
	}
	return packDock(lines, width)
}

var agentHeading = regexp.MustCompile(`^Subagents\s*[·•⋅.]\s*[1-9][0-9]* running(?:\s|$)`)
var agentItem = regexp.MustCompile(`^(?:[│ ]*(?:├|└|⎿|↳)|… (?:[1-9][0-9]* more — expand|show less)$)`)

// OMP keeps the native hit boxes for the jump list even with tui.mouse off.
// Relay just an unambiguous click after selection has ruled out a drag. Let
// OMP resolve the actual agent (including nested agents and preview rows).
func (a *app) clickAgentRow(pressed []string, p pointer) bool {
	t := a.active
	y := a.paneY(p.y)
	top := t.scroll + t.fill
	if p.code != 0 || y <= top || y >= len(a.frames) || len(pressed) != len(a.frames) ||
		t.vt.IsAltScreen() || t.modes[1000] || t.modes[1002] || t.modes[1003] ||
		a.clickBar || a.closeDown != nil || a.foldDown != nil || a.page != nil || a.shown != nil {
		return false
	}
	line := strings.TrimRight(a.paneText(a.frames[y]), " \r\t")
	if !agentItem.MatchString(strings.TrimSpace(line)) || p.x < 1 || p.x > ansi.StringWidth(line) ||
		line != strings.TrimRight(a.paneText(pressed[y]), " \r\t") {
		return false
	}
	// Never turn a row from the scrollback or a different panel into input.
	for i := y - 1; i >= top; i-- {
		head := strings.TrimSpace(a.paneText(a.frames[i]))
		if !agentHeading.MatchString(head) {
			if head == "" {
				break
			}
			continue
		}
		row := t.dock.sourceY(y - top)
		// Bytes can arrive between paint ticks. Don't focus the neighbour if
		// an agent finished or the dock moved since the last painted frame.
		raw := strings.Split(t.vt.Render(), "\n")
		if row < 0 || row >= len(raw) || strings.TrimSpace(a.paneText(pressed[i])) != head ||
			strings.TrimSpace(ansi.Strip(raw[row])) != strings.TrimSpace(line) {
			return false
		}
		a.backToBottom()
		p.y = a.screenY(row)
		rows := a.barRows()
		up := p.sequence(rows)
		p.release = false
		t.send(append(p.sequence(rows), up...))
		return true
	}
	return false
}
