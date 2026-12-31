package main

import (
	"os"
	"strconv"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// One watch per visit to scrollback. The extension renames the timestamp
// on new agent activity. Repaints, spinner frames and elapsed time are quiet.
func (t *tab) watchHistory() {
	if t.channel == "" || t.watch != "" {
		return
	}
	t.watch = strconv.FormatInt(time.Now().UnixMilli(), 10)
	if err := os.WriteFile(t.channel+".watch", []byte(t.watch), 0600); err != nil {
		t.watch = ""
	}
}

func (t *tab) bottom() {
	t.cancelReadingReplay()
	t.foldView = nil
	t.scrollEsc = time.Time{}
	if t.watch != "" && t.channel != "" {
		_ = os.Remove(t.channel + ".watch")
		_ = os.Remove(t.channel + ".activity")
	}
	t.watch = ""
	t.fresh = false
	t.scroll = 0
	t.rebuild = nil
}

func (a *app) backToBottom() {
	a.active.bottom()
	a.active.detailFocus = ""
	a.foldDown = nil
	a.dirty = true
}

type activityBar struct {
	tab, pressed *tab
	left, right  int
	hovered      bool
	underneath   string
}

func (a *app) updateActivityHover(p pointer) {
	b := &a.activity
	hit := b.tab != nil && b.tab == a.active && b.tab.fresh && b.tab.scroll > 0 && p.y == a.h+a.barRows() && p.x >= b.left && p.x < b.right
	if b.hovered != hit {
		b.hovered = hit
		a.dirty = true
	}
}

func (a *app) clearActivityHover() {
	if a.activity.hovered {
		a.activity.hovered = false
		a.dirty = true
	}
}

// Use one temporary row in the main pane. The row underneath remains
// part of the scrollback snapshot, and the button is never copied.
func (a *app) activityRow(raw string) string {
	bar, t := &a.activity, a.active
	bar.tab = nil
	if t == nil || !t.fresh || t.scroll <= 0 || a.sel.visible() || t.vt.IsAltScreen() {
		bar.hovered = false
		return raw
	}
	label := local(" 有新动态 · ↓ 回到底部 · Esc ", " New activity · ↓ Back to bottom · Esc ")
	if ansi.StringWidth(label) > a.w {
		label = local(" ↓ 回到底部 · Esc ", " ↓ Bottom · Esc ")
	}
	if ansi.StringWidth(label) > a.w {
		label = " ↓ Esc "
	}
	label = cut(label, a.w)
	size := ansi.StringWidth(label)
	bar.tab = t
	bar.underneath = raw
	bar.left = 1 + (a.w-size)/2
	bar.right = bar.left + size
	style := panelBG + accent
	if bar.hovered {
		style = selectedBG + pale + "\x1b[1m"
	}
	pill := style + label + reset
	return compositeOverlayRow(raw, pill, bar.left-1, size, a.w, false)
}

func (a *app) activityMouse(p pointer) bool {
	b := &a.activity
	hit := b.tab != nil && b.tab == a.active && b.tab.fresh && b.tab.scroll > 0 && p.y == a.h+a.barRows() && p.x >= b.left && p.x < b.right
	if b.pressed != nil {
		if p.release {
			original := b.pressed
			b.pressed = nil
			if p.code == 0 && hit && original == a.active {
				a.backToBottom()
			}
			return true
		}
		if p.code != 0 {
			return true
		}
		b.pressed = nil
	}
	if hit && p.code == 0 && !p.release && a.closeDown == nil && !a.clickBar {
		b.pressed = a.active
		return true
	}
	return false
}
