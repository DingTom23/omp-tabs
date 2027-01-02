package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Tab operations: reopen stack, pinning, reordering, in-place rename.
const (
	reopenTabAction    = -12
	switcherAction     = -13
	pinTabAction       = -14
	renameTabAction    = -15
	moveTabLeftAction  = -16
	moveTabRightAction = -17
)

const (
	maxClosedTabs = 20
	maxOpenTabs   = 15
	maxTabName    = 80
)

func tabLimitError() error {
	return fmt.Errorf(local("标签已达上限（%d 个），请先关闭一个标签", "Tab limit reached (%d). Close a tab first."), maxOpenTabs)
}

func pinnedTabLimitError() error {
	return fmt.Errorf(local("标签已达上限（%d 个），且所有标签都已固定", "Tab limit reached (%d) and every tab is pinned. Unpin one first."), maxOpenTabs)
}

// tabLimitTarget picks what a new tab replaces when the layout is full: the
// selected tab when it is an ordinary unpinned tab, otherwise the least
// recently visited unpinned tab. A nil target with nil error means there is
// still room for another tab.
func (a *app) tabLimitTarget() (*tab, error) {
	if a.ordinaryTabCount() < maxOpenTabs {
		return nil, nil
	}
	if t := a.active; t != nil && !t.buddy && !t.pinned && slices.Contains(a.tabs, t) {
		return t, nil
	}
	var oldest *tab
	for _, t := range a.tabs {
		if t == nil || t.buddy || t.pinned {
			continue
		}
		if oldest == nil || t.visited < oldest.visited {
			oldest = t
		}
	}
	if oldest == nil {
		return nil, pinnedTabLimitError()
	}
	return oldest, nil
}

// evictTab removes a tab to free its slot for a new one and returns its index.
// confirmed reports that the user explicitly approved replacing a tab that is
// working, waiting for approval or holding a draft; without it such a tab is
// refused (-1) so a bypassing caller cannot interrupt work or discard a draft.
// The old session goes to the reopen stack; its process is stopped without
// stealing focus or disturbing the remaining tabs.
func (a *app) evictTab(victim *tab, confirmed bool) int {
	if victim == nil || victim.buddy || victim.pinned {
		return -1
	}
	idx := slices.Index(a.tabs, victim)
	if idx < 0 {
		return -1
	}
	if !confirmed && a.tabReplaceRiskOf(victim, false).any() {
		return -1
	}
	a.rememberClosed(victim, idx)
	if a.attentionAnchor == victim {
		a.clearAttentionTour()
	}
	delete(a.attentionVisited, victim)
	if a.rename != nil && a.rename.tab == victim {
		a.cancelRename()
	}
	if a.modelPick != nil && a.modelPick.tab == victim {
		a.closeModelPicker()
	}
	if a.menu != nil && a.menu.tab == victim {
		a.menu = nil
		a.dirty, a.barDirty = true, true
	}
	if a.find != nil && a.find.tab == victim {
		a.closeFind()
	}
	if a.buddyReturn == victim {
		a.buddyReturn = nil
	}
	if a.pendingSub != nil && a.pendingSub.tab == victim {
		a.pendingSub = nil
	}
	if a.prewarmTab == victim {
		a.prewarmTab = nil
	}
	if !victim.dormant {
		if victim.vt != nil {
			_ = victim.vt.Close()
		}
		if victim.process != nil {
			a.retireTab(victim, confirmed)
		} else {
			victim.removeChannel()
		}
	}
	if a.active == victim {
		a.active = nil
		a.deselect()
	}
	victim.attached = false
	a.tabs = slices.Delete(a.tabs, idx, idx+1)
	a.cycle = nil
	a.clearBarHits()
	a.renumberTabs()
	a.barDirty = true
	if a.switcher != nil {
		a.dirty = true
	}
	return idx
}

// placeNewTab inserts an already started tab, replacing victim when the limit
// forced one, and selects it. When a victim was required but evictTab refused
// it, the layout is left untouched and -1 is returned so the caller can
// discard the started tab instead of exceeding the limit.
func (a *app) placeNewTab(t, victim *tab, confirmed bool) int {
	pos := -1
	if victim != nil {
		pos = a.evictTab(victim, confirmed)
		if pos < 0 {
			return -1
		}
	}
	t.attached = true
	if pos < 0 {
		a.tabs = append(a.tabs, t)
		pos = len(a.tabs) - 1
	} else {
		a.tabs = slices.Insert(a.tabs, pos, t)
	}
	a.renumberTabs()
	a.clearBarHits()
	a.selectTab(pos)
	return pos
}

type closedTab struct {
	ID         string
	Index      int
	Pinned     bool
	CustomName string
	Title      string
}

type renameState struct {
	tab   *tab
	draft string
}

// tabTitle is the user-facing title of a tab: custom alias first, then the
// automatic title or history caption.
func tabTitle(t *tab) string {
	if t == nil {
		return ""
	}
	if t.customName != "" {
		return t.customName
	}
	if t.name != "" {
		return t.name
	}
	return t.caption
}

func normalizeTabName(s string) string {
	s = clean(s)
	if utf8.RuneCountInString(s) > maxTabName {
		s = strings.TrimSpace(string([]rune(s)[:maxTabName]))
	}
	return s
}

func (a *app) rememberClosed(t *tab, idx int) {
	if t == nil || t.buddy || !sessionUUID.MatchString(t.id) {
		return
	}
	entry := closedTab{ID: t.id, Index: idx, Pinned: t.pinned, CustomName: t.customName, Title: tabTitle(t)}
	a.closed = slices.DeleteFunc(a.closed, func(c closedTab) bool { return c.ID == entry.ID })
	a.closed = append([]closedTab{entry}, a.closed...)
	if len(a.closed) > maxClosedTabs {
		a.closed = a.closed[:maxClosedTabs]
	}
	if a.switcher != nil {
		a.dirty = true
	}
}

func (a *app) reopenClosedTab() {
	if len(a.closed) == 0 {
		a.alert(local("没有可恢复的标签", "No recently closed tab"))
		return
	}
	a.reopenClosedAt(0)
}

func (a *app) reopenClosedID(id string) {
	for i, c := range a.closed {
		if c.ID == id {
			a.reopenClosedAt(i)
			return
		}
	}
}

// A completed worker can appear in history or the reopen stack while
// its original parent still owns it. Follow the sidebar's ownership checks.
func (a *app) openManagedID(id string) bool {
	n := a.treeModel().nodes[id]
	if n == nil || n.Kind != "subsession" || n.Promoted {
		return false
	}
	a.openManagedSub(a.panelNodeItem(n, 0, false, false))
	return true
}

func (a *app) reopenClosedAt(ci int) {
	if ci < 0 || ci >= len(a.closed) {
		return
	}
	entry := a.closed[ci]
	if idx := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.id == entry.ID }); idx >= 0 {
		a.closed = slices.Delete(a.closed, ci, ci+1)
		a.selectTab(idx)
		return
	}
	if a.openManagedID(entry.ID) {
		if a.active != nil && (a.active.id == entry.ID || managedChild(a.active, entry.ID) != nil) {
			a.closed = slices.Delete(a.closed, ci, ci+1)
		}
		return
	}
	if a.storage != nil && a.storage.ownedElsewhere(entry.ID) {
		a.alert(local("会话已在另一个窗口打开", "Session open in another window"))
		return
	}
	victim, confirmed, pending, err := a.guardTabLimit(func() error {
		a.reopenClosedID(entry.ID)
		return nil
	})
	if err != nil {
		a.alert(err.Error())
		return
	}
	if pending {
		return
	}
	t := &tab{id: entry.ID, label: label{number: a.ordinaryTabCount() + 1, pinned: entry.Pinned, customName: entry.CustomName}}
	if err := a.startTab(t); err != nil {
		a.alert(err.Error())
		return
	}
	if victim != nil {
		if a.placeNewTab(t, victim, confirmed) < 0 {
			a.discardStartedTab(t)
			a.alert(local("无法替换标签，请重试", "Could not replace the tab. Try again."))
			return
		}
		// Evicting the victim prepended it to the reopen stack, shifting the
		// entry we are reopening; drop it by ID now.
		a.closed = slices.DeleteFunc(a.closed, func(c closedTab) bool { return c.ID == entry.ID })
		return
	}
	a.closed = slices.Delete(a.closed, ci, ci+1)
	lead := 0
	for _, x := range a.tabs {
		if x.buddy {
			lead++
		} else {
			break
		}
	}
	pinnedCount := 0
	for _, x := range a.tabs {
		if x.buddy || x.pinned {
			pinnedCount++
		}
	}
	pos := entry.Index
	if entry.Pinned {
		pos = max(lead, min(pos, pinnedCount))
	} else {
		pos = max(pinnedCount, min(pos, len(a.tabs)))
	}
	t.attached = true
	a.tabs = slices.Insert(a.tabs, pos, t)
	a.tabsChanged()
	a.selectTab(pos)
}

func (a *app) moveTabTo(from, to int) bool {
	if from < 0 || from >= len(a.tabs) || to < 0 || to >= len(a.tabs) || from == to {
		return false
	}
	if a.tabs[from].buddy || a.tabs[to].buddy {
		return false
	}
	moving := a.tabs[from]
	if from < to {
		copy(a.tabs[from:to], a.tabs[from+1:to+1])
	} else {
		copy(a.tabs[to+1:from+1], a.tabs[to:from])
	}
	a.tabs[to] = moving
	return true
}

// tabsChanged updates numbering, active index and persistence after any
// reorder, pin or insert operation.
func (a *app) tabsChanged() {
	a.renumberTabs()
	if a.active != nil {
		if idx := slices.Index(a.tabs, a.active); idx >= 0 {
			a.current = idx
		}
	}
	a.syncPanelCursor()
	a.cycle = nil
	a.clearBarHits()
	a.syncBarHeight()
	a.checkpoint()
	a.dirty, a.barDirty = true, true
}

func (a *app) togglePinTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	t := a.tabs[i]
	if t.buddy {
		a.flashNotice(local("Buddy 是常驻标签", "Buddy is always pinned here"), accent)
		return
	}
	t.pinned = !t.pinned
	// Both pin and unpin place the tab at the boundary of its new zone:
	// right after every other pinned tab (and the Buddy slot).
	target := 0
	for _, o := range a.tabs {
		if o != t && (o.pinned || o.buddy) {
			target++
		}
	}
	a.moveTabTo(i, target)
	a.tabsChanged()
	if t.pinned {
		a.flashNotice(local("📌 已固定", "📌 Pinned"), accent)
	} else {
		a.flashNotice(local("已取消固定", "Unpinned"), accent)
	}
}

func (a *app) moveActiveTab(delta int) {
	i := a.current
	if a.active != nil {
		if idx := slices.Index(a.tabs, a.active); idx >= 0 {
			i = idx
		}
	}
	if i < 0 || i >= len(a.tabs) || a.tabs[i].buddy {
		return
	}
	j := i + delta
	if j < 0 || j >= len(a.tabs) || a.tabs[j].buddy || a.tabs[i].pinned != a.tabs[j].pinned {
		return
	}
	if a.moveTabTo(i, j) {
		a.tabsChanged()
	}
}

// tabIndexAtHit maps a tab bar hit (tab body or close button) to its index.
func (a *app) tabIndexAtHit(col int) int {
	action := tabAt(a.hits, col)
	if action >= 0 && action < len(a.tabs) {
		return action
	}
	if i := closeBase - action; i >= 0 && i < len(a.tabs) {
		return i
	}
	return -1
}

// ensureBarHits rebuilds tab hit spans when a click arrives before the next
// repaint (for example the second click of a fast double click after the first
// selection cleared a.hits).
func (a *app) ensureBarHits() {
	if len(a.hits) > 0 || len(a.tabs) == 0 || a.notice != "" {
		return
	}
	labels := make([]label, len(a.tabs))
	for i, t := range a.tabs {
		labels[i] = a.tabLabel(t)
	}
	total := a.total
	if total <= 0 {
		total = a.w
	}
	if total <= 0 {
		return
	}
	_, a.hits, a.barRowHits, _ = renderBarViewRows(labels, a.current, total, a.first, barView{
		mode:   a.settings.appearance.TabWidth,
		rows:   a.barRows(),
		wrap:   a.settings.appearance.tabWrapEnabled(),
		flash:  a.flash,
		button: a.panelButton(),
	})
}

func (a *app) startRename(t *tab) bool {
	if t == nil || !slices.Contains(a.tabs, t) || a.activePrompt() != nil || a.pasting {
		return false
	}
	if a.switcher != nil || a.modelPick != nil || a.menu != nil {
		return false
	}
	a.closeFind()
	a.closeSettings()
	a.deselect()
	a.foldDown = nil
	a.side.focus = false
	draft := t.customName
	if draft == "" {
		draft = tabTitle(t)
	}
	a.rename = &renameState{tab: t, draft: draft}
	a.barClick = nil
	a.dirty, a.barDirty = true, true
	return true
}

func (a *app) commitRename() {
	r := a.rename
	a.rename = nil
	if r != nil && slices.Contains(a.tabs, r.tab) {
		name := normalizeTabName(r.draft)
		if r.tab.buddy {
			if name == "" {
				name = "Buddy"
			}
			r.tab.customName = name
			a.buddy.Name = name
			a.saveBuddy()
		} else {
			r.tab.customName = name
			a.checkpoint()
			a.writeRoster()
		}
		a.invalidateBarLayout()
	}
	a.dirty, a.barDirty = true, true
}

func (a *app) cancelRename() {
	if a.rename == nil {
		return
	}
	a.rename = nil
	a.dirty, a.barDirty = true, true
}

func (a *app) renameKey(k press) bool {
	r := a.rename
	if r == nil {
		return false
	}
	seq := k.seq
	if len(seq) == 0 {
		return true
	}
	if c, ok := readChord(seq); ok {
		switch {
		case c == (chord{keyEsc, 0}):
			a.cancelRename()
			return true
		case c == (chord{keyEnter, 0}):
			a.commitRename()
			return true
		case c.key == keyBackspace && c.mods&^ctrlMod == 0:
			if c.mods&ctrlMod != 0 {
				r.draft = ""
			} else if runes := []rune(r.draft); len(runes) > 0 {
				r.draft = string(runes[:len(runes)-1])
			}
			a.barDirty = true
			return true
		case c == (chord{'u', ctrlMod}):
			r.draft = ""
			a.barDirty = true
			return true
		}
	}
	if text, ok := findTyped(seq); ok {
		runes := []rune(r.draft)
		for _, ch := range []rune(text) {
			if len(runes) >= maxTabName {
				break
			}
			runes = append(runes, ch)
		}
		r.draft = string(runes)
		a.barDirty = true
	}
	return true
}

// renameBar renders the in-place rename editor on the top bar.
func (a *app) renameBar(width int) string {
	r := a.rename
	if r == nil || width <= 0 {
		return ""
	}
	title := ""
	if slices.Contains(a.tabs, r.tab) && !r.tab.buddy && r.tab.number > 0 {
		title = fmt.Sprintf("#%d", r.tab.number)
	}
	prefix := " ✎ " + local("重命名标签", "Rename tab")
	if title != "" {
		prefix += " " + title
	}
	prefix += ": "
	tail := "  " + local("Enter 保存 · Esc 取消", "Enter save · Esc cancel")
	if ansi.StringWidth(prefix)+1 > width {
		return highlight + accent + "\x1b[1m" + fillLine(cut(" ✎ "+r.draft+"▌", width), width) + reset
	}
	avail := width - ansi.StringWidth(prefix) - 1 - ansi.StringWidth(tail)
	if avail < 4 {
		tail = ""
		avail = width - ansi.StringWidth(prefix) - 1
	}
	if avail < 0 {
		avail = 0
	}
	runes := []rune(r.draft)
	for len(runes) > 0 && ansi.StringWidth(string(runes)) > avail {
		runes = runes[1:]
	}
	draft := string(runes)
	used := ansi.StringWidth(prefix) + ansi.StringWidth(draft) + 1 + ansi.StringWidth(tail)
	pad := max(0, width-used)
	line := highlight + accent + "\x1b[1m" + prefix + reset + highlight + pale + draft + reset + highlight + accent + "▌" + reset + highlight + strings.Repeat(" ", pad)
	if tail != "" {
		line += muted + tail + reset
	} else {
		line += reset
	}
	return line
}

// Double-click timing on the top bar.
const doubleClickWindow = 450 * time.Millisecond

func (a *app) noteBarClick(t *tab, now time.Time) bool {
	if t != nil && a.barClick == t && !a.barClickAt.IsZero() && now.Sub(a.barClickAt) <= doubleClickWindow {
		a.barClick = nil
		a.barClickAt = time.Time{}
		return true
	}
	a.barClick, a.barClickAt = t, now
	return false
}
