package main

// Ported from adaptiveSessionTabLayout in OpenCode v2.6.6, by opencode.
// https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/context/session-tabs-model.ts
// Copyright (c) 2025 opencode, MIT; see licenses/LICENSE-OpenCode.txt.
import "strconv"

const (
	tabWidth    = 22
	maxTabWidth = 32
	minTabWidth = 8
)

type strip struct {
	start, after int
	widths       []int
}

func marker(n int) int {
	if n <= 0 {
		return 0
	}
	return len(strconv.Itoa(n)) + 2
}

// Reserve the target width for the focused tab. Shrink neighbours, then
// window the list. Keep its left edge stable when the active tab moves.
func layout(n, cur, available, previous int) strip {
	if n == 0 || available <= 0 {
		return strip{}
	}
	fit := func(width int) int {
		return min(n, 1+max(0, width-tabWidth)/minTabWidth)
	}
	start, count := previous, fit(available)
	for attempt := 0; attempt < 4; attempt++ {
		start = min(max(0, start), n-count)
		if cur < start {
			start = cur
		} else if cur >= start+count {
			start = cur - count + 1
		}
		next := fit(available - marker(start) - marker(n-start-count))
		if next == count || attempt == 3 {
			break
		}
		count = next
	}
	after := n - start - count
	content := max(1, available-marker(start)-marker(after))
	total := min(content, maxTabWidth*count)
	widths := make([]int, count)
	if content >= tabWidth*count || count == 1 {
		for i := range widths {
			widths[i] = total / count
			if i < total%count {
				widths[i]++
			}
		}
	} else {
		inactive := min(tabWidth, max(minTabWidth, (total-min(tabWidth, total))/(count-1)))
		for i := range widths {
			widths[i] = inactive
		}
		widths[cur-start] = total - inactive*(count-1)
	}
	return strip{start, after, widths}
}
