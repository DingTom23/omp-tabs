package main

// Adaptive tab strip layout: each visible tab asks for its number, status,
// real title width and (when needed) a close button. Short titles keep only
// their natural width; spare room goes to long titles and the active tab.
// Pinned tabs stay compact, never reserve a close button, and never lose
// their number or status to truncation.
import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	minTabTitle = 4 // cells kept for a visible title while fitting/allocating
	pinTitleCap = 4 // pinned tabs show a very short title

	tabWidthCompact = "compact"
	tabWidthNormal  = "normal"
	tabWidthWide    = "wide"
)

// widthDefaults returns the comfortable minimum and soft maximum total width
// of a regular (non-pinned) tab in normal and wide modes.
func widthDefaults(mode string) (minTotal, maxTotal int) {
	switch normalizeTabWidth(mode) {
	case tabWidthCompact:
		return 0, 0
	case tabWidthWide:
		return 30, 44
	default:
		return 24, 38
	}
}

func normalizeTabWidth(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case tabWidthCompact:
		return tabWidthCompact
	case tabWidthWide:
		return tabWidthWide
	default:
		return tabWidthNormal
	}
}

func readableTabMin(mode string) int {
	switch normalizeTabWidth(mode) {
	case tabWidthCompact:
		return 14
	case tabWidthWide:
		return 22
	default:
		return 18
	}
}

// plainWidth measures display width with a fast path for printable ASCII,
// which is one cell per byte. Strings carrying escapes or wide glyphs fall
// back to the grapheme-aware ansi measurement.
func plainWidth(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return ansi.StringWidth(s)
		}
	}
	return len(s)
}

type strip struct {
	start, after int
	widths       []int
	close        []bool
	compact      bool
	gap          bool // one ignore-action cell between adjacent visible tabs
}

type multiStrip struct {
	rows    [2]strip
	offsets [2]int
	count   int
	first   int
}

func marker(n int) int {
	if n <= 0 {
		return 0
	}
	return len(strconv.Itoa(n)) + 2
}

func displayName(t label) string {
	if t.closeHint != "" {
		return t.closeHint
	}
	if t.customName != "" {
		return t.customName
	}
	if t.name != "" {
		return t.name
	}
	if t.buddy {
		return "Buddy"
	}
	return "New session"
}

func tabNumber(t label, i int) int {
	if t.buddy {
		return 0
	}
	if t.number > 0 {
		return t.number
	}
	return i + 1
}

// normalizeTabNumbers fills missing ordinary numbers while skipping Buddy, so
// direct layout/bar callers that only pass labels still number ordinary tabs
// from 1.
func normalizeTabNumbers(tabs []label) []label {
	need := false
	for _, t := range tabs {
		if !t.buddy && t.number <= 0 {
			need = true
			break
		}
	}
	if !need {
		return tabs
	}
	out := append([]label(nil), tabs...)
	n := 0
	for i := range out {
		if out[i].buddy {
			out[i].number = 0
			continue
		}
		if out[i].number > 0 {
			n = out[i].number
			continue
		}
		n++
		out[i].number = n
	}
	return out
}

type tabSize struct {
	num, digits int
	core, title int
	pinned      bool
	buddy       bool
}

func sizeTab(t label, i int) tabSize {
	mark, _, _ := statusOf(t)
	if t.buddy {
		// Leading space, icon, space: " ◇ ".
		return tabSize{core: plainWidth(mark) + 2, title: plainWidth(displayName(t)), buddy: true}
	}
	num := tabNumber(t, i)
	digits := len(strconv.Itoa(num))
	// Leading space, number, space, status icon, space.
	return tabSize{num: num, digits: digits, core: digits + plainWidth(mark) + 3, title: plainWidth(displayName(t)), pinned: t.pinned}
}

// closeReserve is the worst-case number of close buttons shown inside a
// window: at most one active close plus every confirmation hint's close.
func closeReserve(nonPinned, hints int) int {
	if nonPinned <= 0 {
		return 0
	}
	if hints >= nonPinned {
		return nonPinned
	}
	return hints + 1
}

// layout decides which contiguous window of tabs is visible and how wide each
// one is. Window membership depends only on tab content, never on which tab is
// active, so switching inside the window keeps the visible window in place.
// In tight layouts the active close button is shown while inactive ones are
// hidden, so tabs to its right can shift by the two cells between the close
// button and the single-cell gap; title widths stay independent of the active
// tab.
//
// The optional width mode selects how spare room is used: "compact" keeps the
// historical natural-width strip, "normal" gives regular tabs a comfortable
// 24-cell minimum (soft cap 38) and "wide" 30 cells (soft cap 44). When the
// comfortable widths do not fit, breathing room shrinks smoothly back to the
// natural title widths before the tight close-hiding flow takes over.
func layout(tabs []label, cur, available, previous int, widthMode ...string) strip {
	return layoutWithAdd(tabs, cur, available, previous, true, widthMode...)
}

func layoutWithAdd(tabs []label, cur, available, previous int, showAdd bool, widthMode ...string) strip {
	tabs = normalizeTabNumbers(tabs)
	mode := tabWidthNormal
	if len(widthMode) > 0 && widthMode[0] != "" {
		mode = normalizeTabWidth(widthMode[0])
	}
	n := len(tabs)
	if n == 0 || available <= 0 {
		return strip{}
	}
	followCur := cur >= 0
	if followCur {
		cur = min(cur, n-1)
	}
	addWidth := 0
	if showAdd {
		addWidth = 3
	}
	const closeWidth = 3
	const gapWidth = 1
	sizes := make([]tabSize, n)
	for i := range tabs {
		sizes[i] = sizeTab(tabs[i], i)
	}
	desiredTitle := func(s tabSize) int {
		if s.buddy {
			return s.title
		}
		if s.pinned {
			return min(s.title, pinTitleCap)
		}
		return s.title
	}
	// buddyExtra is the trailing space plus the dim "│" separator that always
	// closes the Buddy slot.
	const buddyExtra = 2
	fitWidth := func(s tabSize) int {
		if s.buddy {
			return s.core + min(desiredTitle(s), minTabTitle) + buddyExtra
		}
		// A hidden close button still leaves one cell of separation after the
		// title; reserved close buttons replace that gap with " × ".
		return s.core + min(desiredTitle(s), minTabTitle) + gapWidth
	}
	fitEnd := func(start int) int {
		left := 0
		if start > 0 {
			left = marker(start)
		}
		budget := available - addWidth - left
		if budget <= 0 {
			return start
		}
		end, used, nonPinned, hints := start, 0, 0, 0
		for end < n {
			right := 0
			if end+1 < n {
				right = marker(n - end - 1)
			}
			s := sizes[end]
			nextUsed := used + fitWidth(s)
			nextNonPinned, nextHints := nonPinned, hints
			if !s.pinned && !s.buddy {
				nextNonPinned++
				if tabs[end].closeHint != "" {
					nextHints++
				}
			}
			closes := closeReserve(nextNonPinned, nextHints)
			if nextUsed+2*closes+right > budget {
				break
			}
			used, nonPinned, hints = nextUsed, nextNonPinned, nextHints
			end++
		}
		return end
	}
	start := previous
	if start < 0 || start >= n {
		start = 0
	}
	end := fitEnd(start)
	if followCur && (cur < start || cur >= end) {
		if cur >= end {
			// Move the window right just far enough to include cur instead of
			// leaving cur as a lone tab at the right edge.
			for start < cur && cur >= fitEnd(start) {
				start++
			}
		} else {
			start = cur
		}
		end = fitEnd(start)
	}
	if followCur && end == n && start > 0 {
		// At the right edge, pull the window left as far as it still fits
		// every remaining tab.
		for start > 0 && fitEnd(start-1) == n {
			start--
		}
		end = fitEnd(start)
	}
	if end <= start {
		// Even one full tab does not fit: keep only the active tab, leaving
		// the minimal add button room on all but the tiniest consoles.
		focus := start
		if followCur {
			focus = cur
		}
		w := available
		if addWidth > 0 && available >= addWidth+1 {
			w = available - addWidth
		}
		return strip{start: focus, widths: []int{max(0, w)}, close: []bool{false}, compact: true}
	}
	left, right := 0, 0
	if start > 0 {
		left = marker(start)
	}
	if end < n {
		right = marker(n - end)
	}
	content := available - addWidth - left - right

	m := end - start
	widths := make([]int, m)
	shown := make([]bool, m)
	desired := make([]int, m)
	sumCore, allClose, pinnedExtra, hints := 0, 0, 0, 0
	for j := range m {
		i := start + j
		s := sizes[i]
		sumCore += s.core
		desired[j] = desiredTitle(s)
		if s.buddy {
			pinnedExtra += buddyExtra
		} else if !s.pinned {
			allClose += closeWidth
			if tabs[i].closeHint != "" {
				hints++
			}
		} else {
			pinnedExtra += gapWidth
		}
	}
	sumDesired := 0
	for _, d := range desired {
		sumDesired += d
	}
	// tightDesired caps title growth in the tight flow for normal/wide modes
	// as well, while compact mode keeps its historical uncapped allocation.
	tightDesired := append([]int(nil), desired...)

	if mode != tabWidthCompact {
		minTotal, maxTotal := widthDefaults(mode)
		gaps := 0
		for j := 0; j+1 < m; j++ {
			// Buddy's own width already ends with its "│" separator.
			if !sizes[start+j].buddy {
				gaps++
			}
		}
		natural := make([]int, m)
		comfort := make([]int, m)
		for j := range m {
			i := start + j
			s := sizes[i]
			if s.buddy {
				natural[j] = s.core + desired[j] + buddyExtra
				comfort[j] = natural[j]
				continue
			}
			if s.pinned {
				// Pinned tabs stay compact and never show a close button; the
				// trailing cell keeps one cell of breathing room.
				natural[j] = s.core + desired[j] + gapWidth
				comfort[j] = natural[j]
				continue
			}
			titleW := s.title
			if tabs[i].closeHint == "" {
				limit := max(minTabTitle, maxTotal-s.core-closeWidth)
				titleW = min(titleW, limit)
			}
			natural[j] = s.core + titleW + closeWidth
			comfort[j] = max(minTotal, natural[j])
			tightDesired[j] = titleW
		}
		sumNatural, sumComfort := 0, 0
		for j := range m {
			sumNatural += natural[j]
			sumComfort += comfort[j]
		}
		if sumComfort+gaps <= content {
			// Comfortable widths: every non-pinned tab keeps its quiet close
			// button and pads the title toward the right-aligned ×.
			for j := range m {
				widths[j] = comfort[j]
				shown[j] = !sizes[start+j].pinned && !sizes[start+j].buddy
			}
			return strip{start: start, after: n - end, widths: widths, close: shown, gap: gaps > 0}
		}
		if sumNatural+gaps <= content {
			// Space is tightening: give every tab its natural title width,
			// then hand remaining cells back as breathing room one at a time
			// until the comfortable widths would be reached.
			for j := range m {
				widths[j] = natural[j]
				shown[j] = !sizes[start+j].pinned && !sizes[start+j].buddy
			}
			remaining := content - sumNatural - gaps
			for remaining > 0 {
				moved := false
				for j := range m {
					if remaining == 0 {
						break
					}
					if widths[j] < comfort[j] {
						widths[j]++
						remaining--
						moved = true
					}
				}
				if !moved {
					break
				}
			}
			return strip{start: start, after: n - end, widths: widths, close: shown, gap: gaps > 0}
		}
	} else if content >= sumCore+sumDesired+allClose+pinnedExtra {
		// Compact mode's historical ample layout: every non-pinned tab shows
		// a quiet close button; pinned tabs never show one and keep a
		// separating trailing cell.
		for j := range m {
			i := start + j
			s := sizes[i]
			if s.buddy {
				widths[j] = s.core + desired[j] + buddyExtra
				continue
			}
			w := s.core + desired[j]
			if !s.pinned {
				w += closeWidth
				shown[j] = true
			} else {
				w += gapWidth
			}
			widths[j] = w
		}
		return strip{start: start, after: n - end, widths: widths, close: shown}
	}

	// Space is tight. Keep title widths independent of which tab is active so
	// switching tabs never makes titles reflow; only the active close button
	// (plus any confirmation hint's close) claims its reserved cells. Every
	// tab reserves one trailing cell; showing " × " costs two more cells.
	nonPinned := 0
	trailing := 0
	for j := range m {
		s := sizes[start+j]
		if s.buddy {
			trailing += buddyExtra
			continue
		}
		trailing += gapWidth
		if !s.pinned {
			nonPinned++
		}
	}
	reserveCloses := closeReserve(nonPinned, hints)
	titleBudget := content - sumCore - trailing - 2*reserveCloses
	alloc := make([]int, m)
	minSum := 0
	for j := range alloc {
		alloc[j] = min(tightDesired[j], minTabTitle)
		minSum += alloc[j]
	}
	remaining := max(0, titleBudget-minSum)
	for remaining > 0 {
		moved := false
		for j := range m {
			if remaining == 0 {
				break
			}
			if alloc[j] < tightDesired[j] {
				alloc[j]++
				remaining--
				moved = true
			}
		}
		if !moved {
			break
		}
	}
	for j := range m {
		i := start + j
		s := sizes[i]
		if s.buddy {
			widths[j] = s.core + alloc[j] + buddyExtra
			continue
		}
		w := s.core + alloc[j]
		if !s.pinned && (i == cur || tabs[i].closeHint != "") {
			w += closeWidth
			shown[j] = true
		} else {
			w += gapWidth
		}
		widths[j] = w
	}
	return strip{start: start, after: n - end, widths: widths, close: shown}
}

func shouldWrapTabs(tabs []label, available int, mode string) bool {
	if len(tabs) <= 1 || available < 20 {
		return false
	}
	tabs = normalizeTabNumbers(tabs)
	st := layoutWithAdd(tabs, 0, available, 0, true, mode)
	if st.compact || st.start > 0 || st.after > 0 || len(st.widths) < len(tabs) {
		return true
	}
	floor := readableTabMin(mode)
	for j, w := range st.widths {
		idx := st.start + j
		s := sizeTab(tabs[idx], idx)
		if s.buddy || s.pinned {
			continue
		}
		want := min(floor, s.core+s.title+3)
		if w < want {
			return true
		}
	}
	return false
}

func layoutTwoRows(tabs []label, cur, row0W, row1W, previous int, mode string) multiStrip {
	tabs = normalizeTabNumbers(tabs)
	n := len(tabs)
	if n == 0 || row0W <= 0 {
		return multiStrip{}
	}
	if row1W <= 0 {
		row1W = row0W
	}
	cur = min(max(0, cur), n-1)
	floor := readableTabMin(mode)
	rowFits := func(sub []label, w int, showAdd bool) bool {
		if len(sub) == 0 || w <= 0 {
			return false
		}
		st := layoutWithAdd(sub, -1, w, 0, showAdd, mode)
		return !st.compact && st.start == 0 && st.after == 0 && len(st.widths) == len(sub)
	}
	rowReadable := func(sub []label, w int, showAdd bool) bool {
		if len(sub) == 0 || w <= 0 {
			return false
		}
		st := layoutWithAdd(sub, -1, w, 0, showAdd, mode)
		if st.compact || st.start > 0 || st.after > 0 || len(st.widths) < len(sub) {
			return false
		}
		for j, tw := range st.widths {
			s := sizeTab(sub[j], j)
			if s.buddy || s.pinned {
				continue
			}
			want := min(floor, s.core+s.title+3)
			if tw < want {
				return false
			}
		}
		return true
	}

	if n >= 2 {
		k := 1
		for try := 1; try < n; try++ {
			if rowReadable(tabs[:try], row0W, false) {
				k = try
			} else {
				break
			}
		}
		if !rowFits(tabs[k:], row1W, true) {
			for try := k + 1; try < n; try++ {
				if !rowFits(tabs[:try], row0W, false) {
					break
				}
				k = try
				if rowFits(tabs[k:], row1W, true) {
					break
				}
			}
		}
		if rowFits(tabs[:k], row0W, false) && rowFits(tabs[k:], row1W, true) {
			cur0, cur1 := -1, -1
			if cur < k {
				cur0 = cur
			} else {
				cur1 = cur - k
			}
			st0 := layoutWithAdd(tabs[:k], cur0, row0W, 0, false, mode)
			st1 := layoutWithAdd(tabs[k:], cur1, row1W, 0, true, mode)
			return multiStrip{
				rows:    [2]strip{st0, st1},
				offsets: [2]int{0, k},
				count:   2,
				first:   0,
			}
		}
	}

	// Overflow path: two contiguous rows sliding together across tabs.
	packAt := func(start int) (mid, end int) {
		leftPad := marker(start)
		avail0 := max(1, row0W-leftPad)
		mid = min(n, start+1)
		for try := start + 2; try < n; try++ {
			if !rowFits(tabs[start:try], avail0, false) {
				break
			}
			mid = try
		}
		st1 := layoutWithAdd(tabs[mid:], -1, row1W, 0, true, mode)
		end = mid + len(st1.widths)
		if end > n {
			end = n
		}
		return mid, end
	}
	winStart := previous
	if winStart < 0 || winStart >= n {
		winStart = 0
	}
	mid, end1 := packAt(winStart)
	if cur < winStart {
		winStart = cur
		mid, end1 = packAt(winStart)
	} else if cur >= end1 {
		for winStart < cur && cur >= end1 {
			winStart++
			mid, end1 = packAt(winStart)
		}
	}
	if end1 == n && winStart > 0 {
		for winStart > 0 {
			mPrev, ePrev := packAt(winStart - 1)
			if ePrev < n {
				break
			}
			winStart--
			mid, end1 = mPrev, ePrev
		}
	}
	cur0, cur1 := -1, -1
	if cur >= winStart && cur < mid {
		cur0 = cur - winStart
	} else if cur >= mid && cur < end1 {
		cur1 = cur - mid
	}
	leftPad := marker(winStart)
	st0 := layoutWithAdd(tabs[winStart:mid], cur0, max(1, row0W-leftPad), 0, false, mode)
	st0.after = 0
	st1 := layoutWithAdd(tabs[mid:], cur1, row1W, 0, true, mode)
	return multiStrip{
		rows:    [2]strip{st0, st1},
		offsets: [2]int{winStart, mid},
		count:   2,
		first:   winStart,
	}
}
