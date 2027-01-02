package main

import (
	"slices"
	"strings"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// A replay that never brings back the old end stops holding the view.
const rebuildWait = 2 * time.Second

// After Ctrl+O toggles tool expansion, OMP replays an unmatched transcript.
// Release the hold quickly once output goes quiet instead of freezing for 2s.
const ctrlORebuildQuiet = 120 * time.Millisecond

// The live edge only needs to coalesce adjacent PTY batches. There is no
// scrollback position to match against the rebuilt transcript.
const liveReplayQuiet = 50 * time.Millisecond

// markRows is how many of the newest history rows identify its end. A mark
// reaches further back if needed, so that blank padding alone never matches.
// Repaired replays still use it; ordinary output counts rows exactly.
const markRows = 4

type markRow struct{ text, styled string }

// A native-details redraw can move the history end in either direction
// without changing the lines the reader is looking at. Keep a small context
// from the viewport, not the entire pre-redraw transcript.
type readingAnchor struct {
	rows []string // empty at the live edge, where no position needs restoring
}

// histTrack follows one scrollback ring. cvt has no eviction callback and its
// ring keeps no counters, so tap the ring's sink: every pushed row passes
// through it, and when the ring is full the oldest row is dropped. Repeated
// row text cannot fool the count. cvt's sink replaces storage, so the tap
// pushes the line into the ring again with the sink disabled.
type histTrack struct {
	vt       *cvt.Emulator
	sb       *cvt.Scrollback
	sink     func(uv.Line)
	pushes   uint64
	expected int
	maxLines int
	gen      uint64 // bumped when the ring changed behind the tap (clear/resize)
	epoch    uint64 // bumped when history is cleared (ED 3)
	seq      int    // progress matching ESC[3J across writes
}

func (t *tab) installHistory(sb *cvt.Scrollback) {
	h := &t.hist
	oldVT, epoch := h.vt, h.epoch
	if h.sb != nil {
		epoch++
	}
	*h = histTrack{vt: t.vt, sb: sb, expected: sb.Len(), maxLines: sb.MaxLines(), epoch: epoch}
	h.sink = func(line uv.Line) {
		hh := &t.hist
		s := hh.sb
		if s == nil {
			return
		}
		maxLines := s.MaxLines()
		if maxLines > 0 && s.Len() >= maxLines {
			t.evicted++
		}
		hh.pushes++
		s.SetSink(nil)
		s.Push(line)
		s.SetSink(hh.sink)
		hh.expected = s.Len()
		hh.maxLines = maxLines
	}
	sb.SetSink(h.sink)
	if oldVT == t.vt {
		return
	}
	vt := t.vt
	vt.RegisterCsiHandler('J', func(params ansi.Params) bool {
		n, _, _ := params.Param(0, 0)
		if n == 3 && !vt.IsAltScreen() {
			t.hist.epoch++
		}
		return false
	})
}

// trackHistory ensures the scrollback sink tap is installed on t.vt.
func (t *tab) trackHistory() {
	if t == nil || t.vt == nil {
		return
	}
	sb := t.vt.Scrollback()
	if sb == nil {
		return
	}
	if t.hist.sb == sb && t.hist.sink != nil {
		t.syncHistory()
		return
	}
	t.installHistory(sb)
}

// syncHistory catches ring changes that did not pass through the tap, such
// as ClearScrollback or SetScrollbackSize from direct emulator calls.
func (t *tab) syncHistory() {
	if t == nil || t.vt == nil {
		return
	}
	sb := t.vt.Scrollback()
	if sb == nil {
		return
	}
	h := &t.hist
	if h.sb != sb || h.sink == nil {
		t.installHistory(sb)
		return
	}
	ln, maxLines := sb.Len(), sb.MaxLines()
	if ln != h.expected || maxLines != h.maxLines {
		h.gen++
		if ln < h.expected || maxLines != h.maxLines {
			h.epoch++
		}
		h.expected, h.maxLines = ln, maxLines
	}
}

// noteHistoryClear advances the ESC[3J matcher even when a clear is split
// across writes, and reports whether this data completes one. It runs before
// vt.Write so a scrolled replay can capture historyMark before ED 2 pushes
// the old screen rows into the ring.
func (t *tab) noteHistoryClear(data []byte) bool {
	const seq = "\x1b[3J"
	h := &t.hist
	found := false
	for _, b := range data {
		if b == seq[h.seq] {
			h.seq++
			if h.seq == len(seq) {
				h.seq = 0
				found = true
			}
		} else if b == seq[0] {
			h.seq = 1
		} else {
			h.seq = 0
		}
	}
	return found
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

// historyMark captures the newest scrollback rows. Only replays and Ctrl+O
// reading use it; ordinary writes count pushed and evicted rows instead.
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
	t.trackHistory()
	h := &t.hist
	if t.reading != nil && t.rebuilding(now) {
		// Do not restart the quiet period for every spinner tick: only
		// a write that actually changes history counts.
		n := t.vt.ScrollbackLen()
		p0, e0, ep0 := h.pushes, t.evicted, h.epoch
		t.noteHistoryClear(data)
		_, err := t.vt.Write(data)
		t.syncHistory()
		if h.pushes != p0 || t.evicted != e0 || h.epoch != ep0 || t.vt.ScrollbackLen() != n {
			t.rebuildAt = now
		}
		return err
	}
	n := t.vt.ScrollbackLen()
	p0, ep0 := h.pushes, h.epoch
	hintClear := t.noteHistoryClear(data)
	var mark []markRow
	if t.reading != nil || t.rebuild != nil || hintClear {
		mark = t.historyMark()
	}
	_, err := t.vt.Write(data)
	t.syncHistory()
	if err != nil {
		return err
	}
	size := t.vt.ScrollbackLen()
	pushed := max(0, size-n)
	if h.epoch != ep0 {
		// The clear may be the start of a replay. Find where the old history
		// end returned so only rows after it move the reading position.
		end := -1
		if mark != nil {
			end = t.findMark(mark, min(n, size)-1, 0)
		}
		found := end >= 0 || n == 0
		if t.reading != nil {
			t.rebuild, t.rebuildAt = mark, now
			if t.rebuild == nil {
				t.rebuild = []markRow{}
			}
			return nil
		}
		if end >= 0 {
			pushed = size - 1 - end
		}
		rebuilding := t.rebuild != nil && t.rebuilding(now)
		if !found && size < n {
			// OMP cleared the history to replay it. Everything up to the old
			// end restores what was there, even past the length of a full ring.
			if !rebuilding {
				t.rebuild, t.rebuildUntil = mark, now.Add(rebuildWait)
			}
			t.rebuildAt = now
			rebuilding = true
		}
		if rebuilding {
			t.rebuildAt = now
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
		}
	} else {
		if t.reading != nil {
			found := n == 0
			if !found && mark != nil {
				found = t.findMark(mark, min(n, size)-1, 0) >= 0
			}
			if !found {
				t.rebuild, t.rebuildAt = mark, now
				if t.rebuild == nil {
					t.rebuild = []markRow{}
				}
				return nil
			}
		}
		if t.rebuild != nil && t.rebuilding(now) {
			t.rebuildAt = now
			// Only rows after the old end are new. It can only be among the
			// rows this write added.
			end := t.findMark(t.rebuild, size-1, max(0, size-pushed))
			if end < 0 {
				// With no clear this write may have arrived in pieces; fall
				// back to the whole ring rather than holding the view.
				end = t.findMark(t.rebuild, size-1, 0)
			}
			if end < 0 {
				return nil
			}
			if end < 0 {
				return nil
			}
			t.rebuild = nil
			t.rebuildAt = time.Time{}
			t.ctrlOReplay = time.Time{}
			pushed = size - 1 - end
		} else {
			pushed = max(0, int(h.pushes-p0))
		}
	}
	t.scroll += min(pushed, t.vt.ScrollbackLen())
	return nil
}

// writeTracked feeds a write that does not move the reading position and
// keeps the exact eviction count in tab.evicted for search and selection.
func (t *tab) writeTracked(data []byte, now time.Time) error {
	t.trackHistory()
	h := &t.hist
	n := t.vt.ScrollbackLen()
	maxLines := 0
	if h.sb != nil {
		maxLines = h.sb.MaxLines()
	}
	full := maxLines > 0 && n >= maxLines
	p0, e0, ep0 := h.pushes, t.evicted, h.epoch
	t.noteHistoryClear(data)
	_, err := t.vt.Write(data)
	t.syncHistory()
	size := t.vt.ScrollbackLen()
	dp := h.pushes - p0
	de := t.evicted - e0
	cleared := h.epoch != ep0
	if t.foldView != nil && cleared {
		t.foldReplay, t.foldProgress = now, now
	}
	if t.reading != nil && (cleared || size != n || dp > 0 || de > 0) {
		t.rebuildAt = now
	}
	// ConPTY can append a whole transcript without an erase. Wait for an
	// actual history change, including a new tail on a full scrollback ring.
	if full && (cleared || size != n || dp > 0 || de > 0) {
		t.foldProgress = now
	}
	return err
}
