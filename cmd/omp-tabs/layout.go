package main

// Adaptive tab strip layout: each visible tab asks for its number, status,
// real title width and (when needed) a close button. Short titles keep only
// their natural width; spare room goes to long titles and the active tab.
// Pinned tabs stay compact, never reserve a close button, and never lose
// their number or status to truncation.
import (
	"strconv"

	"github.com/charmbracelet/x/ansi"
)

const (
	minTabTitle = 4 // cells kept for a visible title while fitting/allocating
	pinTitleCap = 4 // pinned tabs show a very short title
)

type strip struct {
	start, after int
	widths       []int
	close        []bool
	compact      bool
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
	return "New session"
}

func tabNumber(t label, i int) int {
	if t.number > 0 {
		return t.number
	}
	return i + 1
}

type tabSize struct {
	num, digits int
	core, title int
	pinned      bool
}

func sizeTab(t label, i int) tabSize {
	num := tabNumber(t, i)
	digits := len(strconv.Itoa(num))
	mark, _, _ := statusOf(t)
	// Leading space, number, space, status icon, space.
	return tabSize{num: num, digits: digits, core: digits + ansi.StringWidth(mark) + 3, title: ansi.StringWidth(displayName(t)), pinned: t.pinned}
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
func layout(tabs []label, cur, available, previous int) strip {
	n := len(tabs)
	if n == 0 || available <= 0 {
		return strip{}
	}
	cur = min(max(0, cur), n-1)
	const addWidth = 3
	const closeWidth = 3
	const gapWidth = 1
	sizes := make([]tabSize, n)
	for i := range tabs {
		sizes[i] = sizeTab(tabs[i], i)
	}
	desiredTitle := func(s tabSize) int {
		if s.pinned {
			return min(s.title, pinTitleCap)
		}
		return s.title
	}
	fitWidth := func(s tabSize) int {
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
			if !s.pinned {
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
	if cur < start || cur >= end {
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
	if end == n && start > 0 {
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
		w := available
		if available >= addWidth+1 {
			w = available - addWidth
		}
		return strip{start: cur, widths: []int{max(0, w)}, close: []bool{false}, compact: true}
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
	sumCore, allClose, pinnedTabs, hints := 0, 0, 0, 0
	for j := range m {
		i := start + j
		s := sizes[i]
		sumCore += s.core
		desired[j] = desiredTitle(s)
		if !s.pinned {
			allClose += closeWidth
			if tabs[i].closeHint != "" {
				hints++
			}
		} else {
			pinnedTabs++
		}
	}
	sumDesired := 0
	for _, d := range desired {
		sumDesired += d
	}
	if content >= sumCore+sumDesired+allClose+pinnedTabs*gapWidth {
		// Plenty of room: every non-pinned tab shows a quiet close button;
		// pinned tabs never show one and keep a separating trailing cell.
		for j := range m {
			i := start + j
			w := sizes[i].core + desired[j]
			if !sizes[i].pinned {
				w += closeWidth
				shown[j] = true
			} else {
				w += gapWidth
			}
			widths[j] = w
		}
		return strip{start, n - end, widths, shown, false}
	}

	// Space is tight. Keep title widths independent of which tab is active so
	// switching tabs never makes titles reflow; only the active close button
	// (plus any confirmation hint's close) claims its reserved cells. Every
	// tab reserves one trailing cell; showing " × " costs two more cells.
	nonPinned := 0
	for _, s := range sizes[start:end] {
		if !s.pinned {
			nonPinned++
		}
	}
	reserveCloses := closeReserve(nonPinned, hints)
	titleBudget := content - sumCore - m*gapWidth - 2*reserveCloses
	alloc := make([]int, m)
	minSum := 0
	for j := range alloc {
		alloc[j] = min(desired[j], minTabTitle)
		minSum += alloc[j]
	}
	remaining := max(0, titleBudget-minSum)
	for remaining > 0 {
		moved := false
		for j := range m {
			if remaining == 0 {
				break
			}
			if alloc[j] < desired[j] {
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
		w := sizes[i].core + alloc[j]
		if !sizes[i].pinned && (i == cur || tabs[i].closeHint != "") {
			w += closeWidth
			shown[j] = true
		} else {
			w += gapWidth
		}
		widths[j] = w
	}
	return strip{start, n - end, widths, shown, false}
}
