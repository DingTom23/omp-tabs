package main

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Context menu for a tab in the top bar (right click).
type tabMenuState struct {
	tab          *tab
	anchorX      int
	index        int
	buddyConfirm bool
}

func tabMenuItems(t *tab) []string {
	if t != nil && t.buddy {
		return buddyMenuItems(t)
	}
	pin := local("固定", "Pin")
	if t != nil && t.pinned {
		pin = local("取消固定", "Unpin")
	}
	return []string{
		local("重命名", "Rename"),
		pin,
		local("关闭其他标签", "Close others"),
		local("关闭右侧标签", "Close right"),
		local("关闭当前标签", "Close current"),
	}
}

func buddyMenuItems(t *tab) []string {
	pausedLabel := local("暂停主动联系", "Pause outreach")
	if t != nil && t.buddyPaused {
		pausedLabel = local("恢复主动联系", "Resume outreach")
	}
	return []string{
		local("修改名字", "Rename"),
		local("切换主动程度", "Cycle proactivity"),
		pausedLabel,
		local("重置对话", "Reset conversation"),
		local("删除搭档", "Delete buddy"),
	}
}

func buddyConfirmItems() []string {
	return []string{
		local("取消", "Cancel"),
		local("保留记忆删除", "Delete (keep memory)"),
		local("彻底清除", "Purge everything"),
	}
}

func (a *app) menuItemsFor(m *tabMenuState) []string {
	if m == nil {
		return nil
	}
	if m.tab != nil && m.tab.buddy {
		if m.buddyConfirm {
			return buddyConfirmItems()
		}
		return buddyMenuItems(m.tab)
	}
	return tabMenuItems(m.tab)
}

func (a *app) openTabMenu(i, x int) {
	if i < 0 || i >= len(a.tabs) || a.activePrompt() != nil || a.pasting || a.rename != nil || a.modelPick != nil || a.switcher != nil {
		return
	}
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	a.menu = &tabMenuState{tab: a.tabs[i], anchorX: x}
	a.barClick, a.barClickAt = nil, a.barClickAt.Add(-doubleClickWindow*2)
	a.dirty, a.barDirty = true, true
}

func (a *app) closeTabMenu() {
	if a.menu == nil {
		return
	}
	a.menu = nil
	a.dirty, a.barDirty = true, true
}

func (a *app) tabMenuLayout() (left, width int, items []string) {
	if a.menu == nil || a.menu.tab == nil {
		return 0, 0, nil
	}
	items = a.menuItemsFor(a.menu)
	maxW := 0
	for _, item := range items {
		maxW = max(maxW, ansi.StringWidth(item))
	}
	width = maxW + 6
	if width > a.w {
		width = a.w
	}
	left = a.menu.anchorX - 1 - a.panelOffset()
	if left+width > a.w {
		left = a.w - width
	}
	if left < 0 {
		left = 0
	}
	return left, width, items
}

func (a *app) tabMenuBox() *overlayBox {
	if a.menu == nil || a.h <= 0 || a.w <= 0 {
		return nil
	}
	left, width, items := a.tabMenuLayout()
	if width < 8 {
		return nil
	}
	inner := width - 2
	border := panelBG + muted
	box := make([]string, 0, len(items)+2)
	box = append(box, border+"╭"+strings.Repeat("─", inner)+"╮"+reset)
	labelW := max(0, inner-4)
	for i, label := range items {
		style, fg, mark := panelBG, pale, "  "
		if i == a.menu.index {
			style, fg, mark = selectedBG, accent+"\x1b[1m", "› "
		}
		text := cut(label, labelW)
		pad := max(0, labelW-ansi.StringWidth(text))
		line := style + muted + "│" + reset + style + " " + fg + mark + text + reset + style +
			strings.Repeat(" ", pad) + " " + muted + "│" + reset
		box = append(box, line)
	}
	box = append(box, border+"╰"+strings.Repeat("─", inner)+"╯"+reset)
	if len(box) > a.h {
		box = box[:a.h]
	}
	return &overlayBox{top: 0, left: left, width: width, rows: box}
}

func (a *app) tabMenuOverlay() []string {
	box := a.tabMenuBox()
	if box == nil {
		return nil
	}
	rows := make([]string, a.h)
	pad := strings.Repeat(" ", box.left)
	for i, line := range box.rows {
		if y := box.top + i; y >= 0 && y < len(rows) {
			rows[y] = pad + line
		}
	}
	return rows
}

func (a *app) menuHover(p pointer) {
	m := a.menu
	if m == nil || m.tab == nil || !slices.Contains(a.tabs, m.tab) {
		return
	}
	left, width, items := a.tabMenuLayout()
	x, y := p.x-1-a.panelOffset(), a.paneY(p.y)
	if x >= left && x < left+width && y >= 1 && y <= len(items) {
		if m.index != y-1 {
			m.index = y - 1
			a.dirty = true
		}
	}
}

func (a *app) menuMouse(p pointer) {
	m := a.menu
	if m == nil {
		return
	}
	if m.tab == nil || !slices.Contains(a.tabs, m.tab) {
		a.closeTabMenu()
		return
	}
	left, width, items := a.tabMenuLayout()
	if p.release {
		return
	}
	if p.code == 2 && a.onBar(p.y) {
		a.ensureBarHits()
		if i := a.tabIndexAtHit(p.x - 1); i >= 0 {
			a.menu = nil
			a.openTabMenu(i, p.x)
		} else {
			a.closeTabMenu()
		}
		return
	}
	if p.code == 0 {
		x, y := p.x-1-a.panelOffset(), a.paneY(p.y)
		if x >= left && x < left+width && y >= 1 && y <= len(items) {
			m.index = y - 1
			a.dirty = true
			a.runTabMenuItem(y - 1)
			return
		}
		a.closeTabMenu()
	}
}

func (a *app) menuKey(k press) bool {
	m := a.menu
	if m == nil {
		return false
	}
	if m.tab == nil || !slices.Contains(a.tabs, m.tab) {
		a.closeTabMenu()
		return true
	}
	seq := k.seq
	if len(seq) == 0 {
		return true
	}
	if c, ok := readChord(seq); ok {
		n := len(a.menuItemsFor(m))
		switch {
		case c == (chord{keyEsc, 0}):
			a.closeTabMenu()
		case c == (chord{keyUp, 0}) || c == (chord{'k', ctrlMod}):
			m.index = (m.index + n - 1) % n
			a.dirty = true
		case c == (chord{keyDown, 0}) || c == (chord{'j', ctrlMod}):
			m.index = (m.index + 1) % n
			a.dirty = true
		case c.key == keyEnter && c.mods == 0:
			a.runTabMenuItem(m.index)
		}
	}
	return true
}

func (a *app) runTabMenuItem(i int) {
	m := a.menu
	if m == nil {
		return
	}
	t := m.tab
	if t == nil || !slices.Contains(a.tabs, t) {
		a.menu = nil
		a.dirty, a.barDirty = true, true
		return
	}
	if t.buddy {
		if m.buddyConfirm {
			a.menu = nil
			a.dirty, a.barDirty = true, true
			switch i {
			case 0:
				// Cancel: nothing changes.
			case 1:
				a.deleteBuddy(false)
			case 2:
				a.deleteBuddy(true)
			}
			return
		}
		if i == 4 {
			// Delete asks for a second, explicit choice inside the same menu.
			m.buddyConfirm = true
			m.index = 1 // default: keep memory, only disable Buddy
			a.dirty, a.barDirty = true, true
			return
		}
		a.menu = nil
		a.dirty, a.barDirty = true, true
		switch i {
		case 0:
			a.startRename(t)
		case 1:
			a.cycleBuddyProactivity()
		case 2:
			a.toggleBuddyPaused()
		case 3:
			a.resetBuddy()
		}
		return
	}
	a.menu = nil
	a.dirty, a.barDirty = true, true
	idx := slices.Index(a.tabs, t)
	switch i {
	case 0:
		a.startRename(t)
	case 1:
		a.togglePinTab(idx)
	case 2:
		a.closeOtherTabs(t)
	case 3:
		a.closeTabsRight(t)
	case 4:
		a.requestClose(idx)
	}
}

func (a *app) closeOtherTabs(keep *tab) {
	var targets []*tab
	for _, t := range a.tabs {
		if t != keep && !t.pinned && !t.buddy {
			targets = append(targets, t)
		}
	}
	for _, t := range targets {
		if idx := slices.Index(a.tabs, t); idx >= 0 {
			a.requestTabClose(idx, false)
		}
	}
}

func (a *app) closeTabsRight(target *tab) {
	idx := slices.Index(a.tabs, target)
	if idx < 0 {
		return
	}
	var targets []*tab
	for _, t := range a.tabs[idx+1:] {
		if !t.pinned && !t.buddy {
			targets = append(targets, t)
		}
	}
	for _, t := range targets {
		if i := slices.Index(a.tabs, t); i >= 0 {
			a.requestTabClose(i, false)
		}
	}
}
