package main

import (
	"slices"
	"strings"
	"time"
)

// While the user reads history, every row OMP pushes into it moves the text
// being read up by one. The history length can't count those rows: a full
// ring drops its oldest row for each new one, and a replay first clears the
// history and then grows it again. So remember the newest rows before each
// write and find where they ended up afterwards.

// markRows is how many of the newest history rows identify its end. A mark
// reaches further back if needed, so that blank padding alone never matches.
const markRows = 4

// A replay that never brings back the old end stops holding the view.
const rebuildWait = 2 * time.Second

// After Ctrl+O toggles tool expansion, OMP replays an unmatched transcript.
// Release the hold quickly once output goes quiet instead of freezing for 2s.
const ctrlORebuildQuiet = 120 * time.Millisecond

// The live edge only needs to coalesce adjacent PTY batches. There is no
// scrollback position to match against the rebuilt transcript.
const liveReplayQuiet = 50 * time.Millisecond

type markRow struct{ text, styled string }

// A native-details redraw can move the history end in either direction
// without changing the lines the reader is looking at. Keep a small context
// from the viewport, not the entire pre-redraw transcript.
type readingAnchor struct {
	rows []string // empty at the live edge, where no position needs restoring
}

func (t *tab) beginReadingReplay() {
	t.ctrlOReplay = time.Now().Add(rebuildWait)
	if t.reading != nil {
		return
	}
	if t.scroll == 0 {
		t.reading = &readingAnchor{}
		return
	}
	rows := findScanLines(t)
	top := max(0, t.vt.ScrollbackLen()-t.fill-t.scroll)
	t.reading = &readingAnchor{rows: slices.Clone(rows[top:min(len(rows), top+min(12, t.vt.Height()))])}
}

func (t *tab) cancelReadingReplay() {
	if t.reading != nil {
		t.rebuild = nil
		t.reading = nil
		t.rebuildAt = time.Time{}
	}
	t.ctrlOReplay = time.Time{}
}

func (t *tab) restoreReadingPosition() {
	old := t.reading.rows
	rows := findScanLines(t)
	end := t.vt.ScrollbackLen() - t.fill
	want := end - t.scroll
	best, score := want, 0
	// Score each possible top row by matching nearby nonblank lines.
	// Repeated prompts or separators should not outweigh adjacent prose.
	for top := 0; top <= end; top++ {
		n := 0
		for i, s := range old {
			if top+i < len(rows) && rows[top+i] == s && strings.TrimSpace(s) != "" {
				n += len(old) - i
			}
		}
		if n > score || n == score && max(top-want, want-top) < max(best-want, want-best) {
			best, score = top, n
		}
	}
	if score > 0 {
		t.scroll = end - best
	}
}

func (t *tab) historyMark() []markRow {
	sb := t.vt.Scrollback()
	var rows []markRow
	words := 0
	for i := sb.Len() - 1; i >= 0 && len(rows) < 32 && (len(rows) < markRows || words < 2); i-- {
		line := sb.Line(i)
		text := line.String()
		if strings.TrimSpace(text) != "" {
			words++
		}
		rows = append(rows, markRow{text, line.Render()})
	}
	slices.Reverse(rows)
	return rows
}

// findMark returns the history index of the last row of mark, searching
// back from last to first, or -1.
func (t *tab) findMark(mark []markRow, last, first int) int {
	sb := t.vt.Scrollback()
	k := len(mark)
	if k == 0 {
		return -1
	}
	for end := last; end >= max(first, k-1); end-- {
		found := true
		for j := k - 1; j >= 0 && found; j-- {
			line := sb.Line(end - k + 1 + j)
			found = line.String() == mark[j].text && line.Render() == mark[j].styled
		}
		if found {
			return end
		}
	}
	return -1
}

// historyTail fingerprints the newest scrollback rows so a write that only
// repaints the live screen (a spinner tick) is not mistaken for new history.
func (t *tab) historyTail() string {
	sb := t.vt.Scrollback()
	if sb == nil {
		return ""
	}
	n := sb.Len()
	var b strings.Builder
	for i := max(0, n-2); i < n; i++ {
		line := sb.Line(i)
		if line == nil {
			continue
		}
		b.WriteString(line.String())
		b.WriteByte(0)
		b.WriteString(line.Render())
		b.WriteByte('\n')
	}
	return b.String()
}

func (t *tab) rebuilding(now time.Time) bool {
	if t.reading != nil {
		expired := now.After(t.ctrlOReplay)
		if !t.rebuildAt.IsZero() {
			quiet := ctrlORebuildQuiet
			if len(t.reading.rows) == 0 {
				quiet = liveReplayQuiet
			}
			if !expired && now.Sub(t.rebuildAt) < quiet {
				return true
			}
			if len(t.reading.rows) != 0 {
				t.restoreReadingPosition()
			}
			t.cancelReadingReplay()
			return false
		}
		if expired {
			t.cancelReadingReplay()
		}
	}
	if !t.ctrlOReplay.IsZero() && now.After(t.ctrlOReplay) {
		t.ctrlOReplay = time.Time{}
	}
	if t.rebuild != nil {
		if now.After(t.rebuildUntil) || (!t.ctrlOReplay.IsZero() && !t.rebuildAt.IsZero() && now.Sub(t.rebuildAt) >= ctrlORebuildQuiet) {
			t.rebuild = nil
			t.rebuildAt = time.Time{}
			t.ctrlOReplay = time.Time{}
		}
	}
	return t.rebuild != nil
}

// noteHistoryClear advances tab.histEpoch whenever a write completes an
// erase-scrollback sequence (ESC[3J), even when split across chunks. Search
// uses it to drop cached rows after a replay clears the history.
func (t *tab) noteHistoryClear(data []byte) {
	const seq = "\x1b[3J"
	for _, b := range data {
		if b == seq[t.histSeq] {
			t.histSeq++
			if t.histSeq == len(seq) {
				t.histEpoch++
				t.histSeq = 0
			}
		} else if b == seq[0] {
			t.histSeq = 1
		} else {
			t.histSeq = 0
		}
	}
}

// output feeds what the tab's program printed to its terminal and keeps the
// rows being read in place. A view pinned to a fold follows its own anchor.
func (t *tab) output(data []byte, now time.Time) error {
	if t.scroll == 0 || t.foldView != nil {
		if t.reading == nil || t.foldView != nil || now.After(t.ctrlOReplay) {
			t.cancelReadingReplay()
			t.rebuildAt = time.Time{}
		}
		t.rebuild = nil
		return t.writeTracked(data, now)
	}
	if t.reading != nil {
		if t.rebuilding(now) {
			// Do not restart the quiet period for every spinner tick: only
			// a write that actually grows or rewrites history counts.
			n := t.vt.ScrollbackLen()
			before := t.historyTail()
			t.noteHistoryClear(data)
			_, err := t.vt.Write(data)
			if t.vt.ScrollbackLen() != n || t.historyTail() != before {
				t.rebuildAt = now
			}
			return err
		}
	}
	n, mark := t.vt.ScrollbackLen(), t.historyMark()
	epoch := t.histEpoch
	t.noteHistoryClear(data)
	if _, err := t.vt.Write(data); err != nil {
		return err
	}
	size := t.vt.ScrollbackLen()
	// The marked rows can only have moved towards the start.
	end := t.findMark(mark, min(n, size)-1, 0)
	found := end >= 0 || n == 0
	// histEpoch also catches ED 3 split across reads.
	if t.reading != nil && (!found || epoch != t.histEpoch) {
		t.rebuild, t.rebuildAt = mark, now
		if t.rebuild == nil {
			t.rebuild = []markRow{}
		}
		return nil
	}
	pushed := max(0, size-n)
	if end >= 0 {
		pushed = size - 1 - end
	}
	rebuilding := t.rebuilding(now)
	cleared := !found && size < n
	if cleared {
		// OMP cleared the history to replay it. Everything up to the old end
		// restores what was there, even past the length of a full ring.
		if !rebuilding {
			t.rebuild, t.rebuildUntil = mark, now.Add(rebuildWait)
		}
		t.rebuildAt = now
		rebuilding = true
	}
	if rebuilding {
		t.rebuildAt = now
		// Only rows after the old end are new. It can only be among the
		// rows this write added, unless they couldn't be told apart.
		first := size - pushed
		if !found {
			first = 0
		}
		end := t.findMark(t.rebuild, size-1, first)
		if end < 0 {
			return nil
		}
		t.rebuild = nil
		t.rebuildAt = time.Time{}
		t.ctrlOReplay = time.Time{}
		pushed = size - 1 - end
	} else if found {
		if evicted := n + pushed - size; evicted > 0 {
			t.evicted += evicted
		}
	}
	t.scroll += pushed
	return nil
}

// writeTracked feeds a write that does not move the reading position and
// records how many rows a full scrollback ring dropped. Search uses this
// count to keep the same occurrence focused across rescans.
func (t *tab) writeTracked(data []byte, now time.Time) error {
	const clearHistory = "\x1b[3J"
	if t.foldView != nil {
		chunk := t.foldTail + string(data)
		if strings.Contains(chunk, clearHistory) {
			t.foldReplay, t.foldProgress = now, now
		}
		if keep := len(clearHistory) - 1; len(chunk) > keep {
			chunk = chunk[len(chunk)-keep:]
		}
		t.foldTail = strings.Clone(chunk)
	}
	n := t.vt.ScrollbackLen()
	sb := t.vt.Scrollback()
	maxLines := 0
	if sb != nil {
		maxLines = sb.MaxLines()
	}
	full := maxLines > 0 && n >= maxLines
	var mark []markRow
	before := ""
	if full {
		mark = t.historyMark()
		before = t.historyTail()
	}
	epoch := t.histEpoch
	t.noteHistoryClear(data)
	_, err := t.vt.Write(data)
	if !full && t.reading == nil {
		return err
	}
	size := t.vt.ScrollbackLen()
	// ConPTY can append a whole transcript without an erase. Wait for an
	// actual history change, including a new tail on a full scrollback ring.
	advanced := full && t.historyTail() != before
	if t.reading != nil && (epoch != t.histEpoch || size != n || advanced) {
		t.rebuildAt = now
	}
	if !full {
		return err
	}
	if end := t.findMark(mark, size-1, 0); end >= 0 && size >= n {
		if pushed := size - 1 - end; pushed > 0 {
			if evicted := n + pushed - size; evicted > 0 {
				t.evicted += evicted
			}
		}
	}
	if advanced {
		t.foldProgress = now
	}
	return err
}
