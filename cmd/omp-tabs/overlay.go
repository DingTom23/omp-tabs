package main

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	backdropDim      = "\x1b[38;2;78;84;96m"
	scrollThumbColor = "\x1b[38;2;126;140;162m"
)

type overlayBox struct {
	top, left, width int
	rows             []string
	dimBackdrop      bool
}

func dimBackdropRow(line string, width int) string {
	if width <= 0 {
		return ""
	}
	clipped := ansi.Cut(line, 0, width)
	plain := ansi.Strip(clipped)
	w := ansi.StringWidth(plain)
	if w > width {
		plain = cutWidth(plain, width, "")
	}
	return reset + backdropDim + plain + reset
}

// compositeOverlayRow paints an overlay segment onto a base row while keeping
// the underlying terminal content visible on both sides. When dimBackdrop is
// true, the visible left and right slices are muted into a subtle scrim.
func compositeOverlayRow(base, overlay string, left, width, totalW int, dimBackdrop bool) string {
	if totalW <= 0 {
		return ""
	}
	if left < 0 {
		left = 0
	}
	if left > totalW {
		left = totalW
	}
	if width < 0 {
		width = 0
	}
	if left+width > totalW {
		width = totalW - left
	}
	var b strings.Builder
	if left > 0 {
		leftPart := ansi.Cut(base, 0, left)
		if dimBackdrop {
			leftPart = dimBackdropRow(leftPart, left)
		} else if w := ansi.StringWidth(leftPart); w > left {
			leftPart = cutWidth(leftPart, left, "")
		}
		b.WriteString(leftPart)
		if pad := left - ansi.StringWidth(leftPart); pad > 0 {
			b.WriteString(reset)
			b.WriteString(strings.Repeat(" ", pad))
		}
	}
	if width > 0 {
		ov := overlay
		if w := ansi.StringWidth(ov); w > width {
			ov = cutWidth(ov, width, "")
		}
		b.WriteString(reset)
		b.WriteString(ov)
		if pad := width - ansi.StringWidth(ov); pad > 0 {
			b.WriteString(reset)
			b.WriteString(strings.Repeat(" ", pad))
		}
		b.WriteString(reset)
	}
	rightStart := left + width
	if rightStart < totalW {
		rightW := totalW - rightStart
		rightPart := ansi.Cut(base, rightStart, totalW)
		if dimBackdrop {
			rightPart = dimBackdropRow(rightPart, rightW)
		} else if w := ansi.StringWidth(rightPart); w > rightW {
			rightPart = cutWidth(rightPart, rightW, "")
		}
		if rw := ansi.StringWidth(rightPart); rw > 0 {
			b.WriteString(reset)
			b.WriteString(rightPart)
		}
	}
	return b.String()
}

func (b *overlayBox) apply(y int, base string, totalW int) string {
	if b == nil {
		return base
	}
	if y >= b.top && y < b.top+len(b.rows) {
		return compositeOverlayRow(base, b.rows[y-b.top], b.left, b.width, totalW, b.dimBackdrop)
	}
	if b.dimBackdrop {
		return dimBackdropRow(base, totalW)
	}
	return base
}

// scrollThumb computes the [start, end) range of a proportional scrollbar
// thumb inside a border column of `visible` rows. ok is false when everything
// fits without scrolling.
func scrollThumb(top, visible, total int) (start, end int, ok bool) {
	if visible <= 0 || total <= 0 || total <= visible {
		return 0, 0, false
	}
	thumbLen := max(1, (visible*visible+total/2)/total)
	if visible >= 2 && thumbLen >= visible {
		thumbLen = visible - 1
	}
	maxTop := max(1, total-visible)
	if top < 0 {
		top = 0
	}
	if top > maxTop {
		top = maxTop
	}
	start = (top * (visible - thumbLen)) / maxTop
	if start > visible-thumbLen {
		start = visible - thumbLen
	}
	return start, start + thumbLen, true
}
