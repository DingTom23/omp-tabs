package main

import (
	"slices"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	pendingNone = iota
	pendingWaiting
	pendingError
	pendingMessage
	pendingDone
)

const flashDuration = 2 * time.Second

// touchAttention records the order in which a background attention state was
// triggered, so Ctrl+Q visits equally urgent tabs newest-first.
func (a *app) touchAttention(t *tab) {
	if t == nil {
		return
	}
	if a.attentionSeq < t.attentionSeq {
		a.attentionSeq = t.attentionSeq
	}
	a.attentionSeq++
	t.attentionSeq = a.attentionSeq
}

// pendingKind classifies the pending attention state carried by a label.
// Close hints and voice capture are transient controls, not pending results.
func pendingKind(l label) int {
	switch {
	case l.waiting || l.asking || l.stateWaiting:
		return pendingWaiting
	case l.stateError:
		return pendingError
	case l.stateMessage:
		return pendingMessage
	case l.unread:
		return pendingDone
	default:
		return pendingNone
	}
}

// pendingReason returns the most urgent background attention state carried by
// t. The active tab is never a jump target for Ctrl+Q.
func (a *app) pendingReason(t *tab) int {
	if t == nil || t == a.active {
		return pendingNone
	}
	return pendingKind(a.tabLabel(t))
}

// clearAttentionTour ends a pending-jump tour, dropping both its origin
// anchor and visited-bookkeeping.
func (a *app) clearAttentionTour() {
	a.attentionAnchor = nil
	a.attentionVisited = nil
}

func (a *app) nextPending() (*tab, int) {
	var best *tab
	bestReason := pendingNone
	for _, t := range a.tabs {
		if t == a.attentionAnchor {
			// The tour's starting tab is a return target, never a pending jump.
			continue
		}
		if seq, seen := a.attentionVisited[t]; seen && t.attentionSeq <= seq {
			continue
		}
		reason := a.pendingReason(t)
		if reason == pendingNone {
			continue
		}
		if best == nil || reason < bestReason ||
			(reason == bestReason && t.attentionSeq > best.attentionSeq) {
			best, bestReason = t, reason
		}
	}
	return best, bestReason
}

func attentionHint(reason int) (string, string) {
	switch reason {
	case pendingWaiting:
		return local("→ ! 等待审批", "→ ! Waiting approval"), stateAmber
	case pendingError:
		return local("→ ◆ 执行失败", "→ ◆ Failed"), stateRed
	case pendingMessage:
		return local("→ ✉ 收到新消息", "→ ✉ New message"), statePurple
	case pendingDone:
		return local("→ ● 已完成", "→ ● Done"), stateGreen
	default:
		return "", ""
	}
}

func (a *app) flashNotice(text, style string) {
	text = clean(text)
	if text == "" {
		return
	}
	// A jump hint supersedes a lingering alert so the reason is always visible.
	a.notice, a.until = "", time.Time{}
	a.flash = text
	a.flashStyle = style
	a.flashUntil = time.Now().Add(flashDuration)
	a.barDirty = true
}

// flashBar overlays a short hint on the right edge of the tab bar without
// reflowing tabs or changing its width.
func flashBar(line string, width int, text, style string) string {
	if text == "" || width <= 0 {
		return line
	}
	label := " " + text + " "
	w := ansi.StringWidth(label)
	if w > width {
		return line
	}
	return ansi.Cut(line, 0, width-w) + reset + highlight + style + "\x1b[1m" + label + reset
}

// selectAttention switches to t without cancelling the pending jump anchor.
func (a *app) selectAttention(t *tab) bool {
	i := slices.Index(a.tabs, t)
	if i < 0 {
		return false
	}
	a.attentionKeepAnchor = true
	a.selectTab(i)
	a.attentionKeepAnchor = false
	return a.active == t
}
