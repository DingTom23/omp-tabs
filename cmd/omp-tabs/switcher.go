package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const maxSwitchQuery = 80

const (
	switchPending = iota
	switchOpenTab
	switchSub
	switchClosed
	switchHistory
)

// switcherState is the global fuzzy quick-switch palette. It owns keyboard
// input while open so nothing typed can reach the active program.
type switcherState struct {
	selected string // session UUID, stable across section and priority changes
	query    string
	cursor   int
	top      int
}

type switcherItem struct {
	section int
	tab     *tab
	host    *tab
	subID   string
	id      string
	preview string
	title   string
	detail  string
	icon    string
	color   string
	search  []string
}

type switcherRow struct {
	header  bool
	section int
	item    int
}

func (a *app) toggleSwitcher() {
	if a.switcher != nil {
		a.closeSwitcher()
		return
	}
	a.openSwitcher()
}

func (a *app) openSwitcher() {
	if a.activePrompt() != nil || a.pasting {
		return
	}
	a.closeFind()
	a.closeOverlays()
	a.barClick, a.barClickAt = nil, time.Time{}
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	a.deselect()
	a.foldDown = nil
	a.side.focus = false
	a.switcher = &switcherState{}
	a.dirty, a.barDirty = true, true
	a.requestHistory()
}

func (a *app) closeSwitcher() {
	if a.switcher == nil {
		return
	}
	a.switcher = nil
	a.dirty, a.barDirty = true, true
}

func switcherSectionName(section int) string {
	switch section {
	case switchPending:
		return local("待处理事件", "Needs attention")
	case switchOpenTab:
		return local("已打开标签", "Open tabs")
	case switchSub:
		return local("活跃子会话", "Active subsessions")
	case switchClosed:
		return local("刚关闭标签", "Recently closed")
	case switchHistory:
		return local("历史会话", "History")
	default:
		return ""
	}
}

// switcherSearch collects whole display fields (titles, custom names and
// numbers) plus individual keyword tokens. Keeping keywords separate avoids
// fuzzy matches that jump across unrelated words in a long keyword list.
func switcherSearch(fields []string, keywords ...string) []string {
	out := make([]string, 0, len(fields)+8)
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.ToLower(clean(s))
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, field := range fields {
		add(field)
	}
	for _, list := range keywords {
		for _, word := range strings.Fields(clean(list)) {
			add(word)
		}
	}
	return out
}

func pendingMark(kind int) (mark, color string) {
	switch kind {
	case pendingWaiting:
		return "!", stateAmber
	case pendingError:
		return "◆", stateRed
	case pendingMessage:
		return "✉", statePurple
	case pendingDone:
		return "●", stateGreen
	default:
		return "·", stateDim
	}
}

func pendingStatusText(kind int) string {
	switch kind {
	case pendingWaiting:
		return local("等待审批", "waiting approval")
	case pendingError:
		return local("执行失败", "failed")
	case pendingMessage:
		return local("收到新消息", "new message")
	case pendingDone:
		return local("已完成", "done")
	default:
		return ""
	}
}

func switchLabelWords(l label) string {
	var parts []string
	if l.pinned {
		parts = append(parts, "pinned pin 固定 已固定")
	}
	if l.closeHint != "" {
		parts = append(parts, "close 关闭")
	}
	if l.waiting || l.asking || l.stateWaiting {
		parts = append(parts, "waiting approval wait 等待 审批 等待审批 等待批准 需要处理")
	}
	if l.stateError {
		parts = append(parts, "error failed fail 失败 错误 执行失败")
	}
	if l.stateMessage {
		parts = append(parts, "message unread 消息 新消息 未读")
	}
	if l.busy || l.working {
		parts = append(parts, "working running busy 工作 运行 运行中 工作中")
	}
	if l.unread {
		parts = append(parts, "done finished complete unread 完成 已完成 未读")
	}
	if l.dormant {
		parts = append(parts, "dormant sleeping 休眠 未启动")
	}
	if l.warming {
		parts = append(parts, "warming starting loading 预热 启动中 加载中")
	}
	if mark, _, _ := statusOf(l); mark == "·" {
		parts = append(parts, "idle 空闲")
	}
	return strings.Join(parts, " ")
}

func switcherTabTitle(t *tab) string {
	if t == nil {
		return local("未命名", "Untitled")
	}
	if s := clean(tabTitle(t)); s != "" {
		return s
	}
	return local("新会话", "New session")
}

func historyEntryTitle(e historyEntry) string {
	if s := clean(e.Title); s != "" {
		return s
	}
	if e.Modified > 0 {
		return local("会话 ", "Session ") + time.UnixMilli(e.Modified).Format("01-02 15:04")
	}
	return local("未命名会话", "Untitled session")
}

func (a *app) allSwitcherItems() []switcherItem {
	var out []switcherItem
	pendingTabs := map[*tab]bool{}

	// 1. Pending background attention states, most urgent and newest first.
	type pendingEntry struct {
		item  switcherItem
		kind  int
		seq   uint64
		order int
	}
	var pending []pendingEntry
	for i, t := range a.tabs {
		if t == nil {
			continue
		}
		l := a.tabLabel(t)
		kind := pendingKind(l)
		if kind == pendingNone {
			continue
		}
		pendingTabs[t] = true
		mark, color := pendingMark(kind)
		if t.buddy {
			// Buddy's switcher glyph follows its four diamond states.
			mark, color, _ = statusOf(l)
		}
		num := t.number
		if num <= 0 {
			num = i + 1
		}
		title := switcherTabTitle(t)
		status := pendingStatusText(kind)
		detail := fmt.Sprintf("#%d · %s", num, status)
		words := switchLabelWords(l)
		if t.buddy {
			detail = status
			words += " buddy 搭档"
		}
		search := switcherSearch(
			[]string{title, t.customName, t.name, t.caption, fmt.Sprintf("#%d", num), fmt.Sprintf("%d", num)},
			words, status, "pending attention 待处理事件 待处理 事件")
		pending = append(pending, pendingEntry{
			item: switcherItem{
				section: switchPending, tab: t, id: t.id, preview: t.id,
				title: title, detail: detail, icon: mark, color: color, search: search,
			},
			kind: kind, seq: t.attentionSeq, order: i,
		})
	}
	slices.SortStableFunc(pending, func(p, q pendingEntry) int {
		if p.kind != q.kind {
			return cmp.Compare(p.kind, q.kind)
		}
		if p.seq != q.seq {
			return cmp.Compare(q.seq, p.seq)
		}
		return cmp.Compare(p.order, q.order)
	})
	for _, p := range pending {
		out = append(out, p.item)
	}

	// 2. Open tabs in bar order.
	openIDs := map[string]bool{}
	if a.buddyEnabled() && a.buddy.SessionID != "" {
		openIDs[a.buddy.SessionID] = true
	}
	for i, t := range a.tabs {
		if t == nil {
			continue
		}
		if t.id != "" {
			openIDs[t.id] = true
		}
		if t.buddy {
			// Buddy keeps its own persistent bar slot and never mixes into the
			// ordinary open-tab list; it only shows up above when pending.
			continue
		}
		if pendingTabs[t] {
			continue
		}
		l := a.tabLabel(t)
		mark, color, _ := statusOf(l)
		num := t.number
		if num <= 0 {
			num = i + 1
		}
		title := switcherTabTitle(t)
		detail := fmt.Sprintf("#%d", num)
		if t.pinned {
			detail += " · " + local("已固定", "pinned")
		}
		search := switcherSearch(
			[]string{title, t.customName, t.name, t.caption, fmt.Sprintf("#%d", num), fmt.Sprintf("%d", num), t.role},
			switchLabelWords(l), "tab open 标签 已打开")
		out = append(out, switcherItem{
			section: switchOpenTab, tab: t, id: t.id, preview: t.id,
			title: title, detail: detail, icon: mark, color: color, search: search,
		})
	}

	// 3. Active subsessions (running, waiting or asking for input).
	activeSubSessions := map[string]bool{}
	for i, host := range a.tabs {
		if host == nil || host.buddy || host.dormant || host.subs.data.Session != host.id {
			continue
		}
		hostNum := host.number
		if hostNum <= 0 {
			hostNum = i + 1
		}
		hostTitle := switcherTabTitle(host)
		for si := range host.subs.data.Subs {
			sub := &host.subs.data.Subs[si]
			if sub.ID == "" {
				continue
			}
			if sub.State != "running" && sub.State != "waiting" && sub.Prompt == nil {
				continue
			}
			if sessionUUID.MatchString(sub.SessionID) {
				activeSubSessions[sub.SessionID] = true
			}
			title := clean(sub.Name)
			if title == "" {
				title = clean(sub.ID)
			}
			mark, color := subDotGlyph(sub.State), subDotColor(sub.State)
			stateText, stateWords := subSwitchText(sub)
			if sub.Prompt != nil && sub.State != "waiting" {
				mark, color = "!", stateAmber
			}
			detail := fmt.Sprintf("#%d · %s", hostNum, stateText)
			search := switcherSearch(
				[]string{title, sub.Name, sub.ID, hostTitle, fmt.Sprintf("#%d", hostNum), fmt.Sprintf("%d", hostNum)},
				stateWords, "subsession sub active 子会话 活跃子会话 活跃")
			out = append(out, switcherItem{
				section: switchSub, host: host, subID: sub.ID,
				preview: sub.SessionID, title: title, detail: detail,
				icon: mark, color: color, search: search,
			})
		}
	}

	// 4. Recently closed tabs, newest first.
	closedIDs := map[string]bool{}
	for _, c := range a.closed {
		if c.ID == "" || openIDs[c.ID] {
			continue
		}
		closedIDs[c.ID] = true
		title := clean(c.Title)
		if title == "" {
			title = a.historyTitleByID(c.ID)
		}
		if title == "" {
			title = local("已关闭会话", "Closed session")
		}
		detail := fmt.Sprintf("#%d · %s", c.Index+1, local("已关闭", "closed"))
		if c.Pinned {
			detail += " · " + local("已固定", "pinned")
		}
		search := switcherSearch(
			[]string{title, c.CustomName, fmt.Sprintf("#%d", c.Index+1), fmt.Sprintf("%d", c.Index+1)},
			"closed close reopen recently 刚关闭 已关闭 关闭 恢复 重开",
			map[bool]string{true: "pinned 固定 已固定", false: ""}[c.Pinned])
		out = append(out, switcherItem{
			section: switchClosed, id: c.ID, preview: c.ID,
			title: title, detail: detail, icon: "↺", color: stateDim, search: search,
		})
	}

	// 5. Saved history sessions not already open, closed or live as a child.
	for _, e := range a.side.history {
		if e.ID == "" || openIDs[e.ID] || closedIDs[e.ID] || activeSubSessions[e.ID] || a.isBuddySessionID(e.ID) || a.isBuddySessionID(e.OwnerID) {
			continue
		}
		title := historyEntryTitle(e)
		kindText, kindWords := "", "session history 历史 历史会话 会话"
		switch e.Kind {
		case "subsession":
			kindText, kindWords = local("子会话", "Subsession"), "subsession sub 子会话 history 历史"
		case "fork":
			kindText, kindWords = local("分支", "Fork"), "fork 分支 history 历史"
		default:
			kindText = local("历史会话", "History")
		}
		detail := kindText
		if e.Modified > 0 {
			detail += " · " + time.UnixMilli(e.Modified).Format("01-02 15:04")
		}
		search := switcherSearch([]string{title}, kindWords, detail)
		out = append(out, switcherItem{
			section: switchHistory, id: e.ID, preview: e.ID,
			title: title, detail: detail, icon: "○", color: stateDim, search: search,
		})
	}
	return out
}

func (a *app) historyTitleByID(id string) string {
	for i := range a.side.history {
		if a.side.history[i].ID == id {
			return clean(historyEntryTitle(a.side.history[i]))
		}
	}
	return ""
}

func subSwitchText(sub *subInfo) (text, words string) {
	if sub.Prompt != nil || sub.State == "waiting" {
		if sub.Prompt != nil && sub.State != "waiting" {
			text = local("需要处理", "needs input")
		} else {
			text = local("等待批准", "waiting")
		}
		return text, "waiting prompt approval input 等待 批准 审批 等待批准 需要处理 待处理"
	}
	switch sub.State {
	case "running":
		return local("运行中", "running"), "running working active 运行中 正在运行 活跃"
	case "completed":
		return local("已完成", "completed"), "completed done 已完成 完成"
	case "failed":
		return local("已失败", "failed"), "failed error 失败 已失败"
	case "cancelled":
		return local("已取消", "cancelled"), "cancelled canceled 已取消 取消"
	default:
		return clean(sub.State), clean(sub.State)
	}
}

func fuzzySubsequence(needle, haystack string) bool {
	needle = strings.ToLower(needle)
	if needle == "" {
		return true
	}
	nr := []rune(needle)
	i := 0
	for _, r := range strings.ToLower(haystack) {
		if r == nr[i] {
			i++
			if i == len(nr) {
				return true
			}
		}
	}
	return false
}

func filterSwitcherItems(items []switcherItem, query string) []switcherItem {
	tokens := strings.Fields(strings.ToLower(query))
	if len(tokens) == 0 {
		return items
	}
	out := make([]switcherItem, 0, len(items))
	for _, it := range items {
		ok := true
		for _, tok := range tokens {
			matched := false
			for _, field := range it.search {
				if fuzzySubsequence(tok, field) {
					matched = true
					break
				}
			}
			if !matched {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, it)
		}
	}
	return out
}

func (a *app) switcherItems() []switcherItem {
	items := a.allSwitcherItems()
	if a.switcher == nil || strings.TrimSpace(a.switcher.query) == "" {
		return items
	}
	return filterSwitcherItems(items, a.switcher.query)
}

func (s *switcherState) selectIndex(items []switcherItem, i int) {
	if len(items) == 0 {
		s.cursor, s.selected = 0, ""
		return
	}
	s.cursor = max(0, min(i, len(items)-1))
	s.selected = items[s.cursor].preview
}

// Keep the highlighted session even if the list changes between paint and
// Enter. When it disappears, redraw before accepting a different target.
func (s *switcherState) reconcile(items []switcherItem) bool {
	if s.selected != "" {
		for i := range items {
			if items[i].preview == s.selected {
				s.cursor = i
				return true
			}
		}
		s.selectIndex(items, s.cursor)
		return false
	}
	s.selectIndex(items, s.cursor)
	return len(items) > 0
}

func (a *app) switcherMove(delta int) {
	s := a.switcher
	if s == nil {
		return
	}
	items := a.switcherItems()
	s.reconcile(items)
	if n := len(items); n > 0 {
		s.selectIndex(items, ((s.cursor+delta)%n+n)%n)
	}
	a.dirty = true
}

func (a *app) switcherSetQuery(query string) {
	s := a.switcher
	if s == nil {
		return
	}
	s.query = query
	s.selected = ""
	s.cursor = 0
	s.top = 0
	a.dirty = true
}

func (a *app) switcherKey(k press) bool {
	s := a.switcher
	if s == nil {
		return false
	}
	seq := k.seq
	if len(seq) == 0 {
		return true
	}
	if c, ok := readChord(seq); ok {
		switch {
		case c == (chord{keyEsc, 0}):
			a.closeSwitcher()
			return true
		case c == (chord{keyUp, 0}):
			a.switcherMove(-1)
			return true
		case c == (chord{keyDown, 0}):
			a.switcherMove(1)
			return true
		case c.key == keyPageUp && c.mods == 0:
			a.switcherMove(-max(1, a.h-7))
			return true
		case c.key == keyPageDown && c.mods == 0:
			a.switcherMove(max(1, a.h-7))
			return true
		case c.key == keyHome && c.mods == 0:
			s.selectIndex(a.switcherItems(), 0)
			a.dirty = true
			return true
		case c.key == keyEnd && c.mods == 0:
			items := a.switcherItems()
			s.selectIndex(items, len(items)-1)
			a.dirty = true
			return true
		case c.key == keyEnter && (c.mods == 0 || c.mods == altMod):
			items := a.switcherItems()
			if s.reconcile(items) {
				a.switcherActivate(items[s.cursor], c.mods == altMod)
			} else {
				a.dirty = true
			}
			return true
		case c.key == keyBackspace && c.mods&^ctrlMod == 0:
			if c.mods&ctrlMod != 0 {
				if s.query != "" {
					a.switcherSetQuery("")
				}
				return true
			}
			if runes := []rune(s.query); len(runes) > 0 {
				a.switcherSetQuery(string(runes[:len(runes)-1]))
			}
			return true
		case c == (chord{'u', ctrlMod}):
			if s.query != "" {
				a.switcherSetQuery("")
			}
			return true
		}
		if action, bound := a.shortcuts().actions[c]; bound && action == switcherAction {
			a.closeSwitcher()
			return true
		}
	}
	if text, ok := findTyped(seq); ok {
		runes := []rune(s.query)
		for _, ch := range []rune(text) {
			if len(runes) >= maxSwitchQuery {
				break
			}
			runes = append(runes, ch)
		}
		a.switcherSetQuery(string(runes))
	}
	return true
}

func (a *app) switcherActivate(it switcherItem, preview bool) {
	a.closeSwitcher()
	if preview {
		if !sessionUUID.MatchString(it.preview) {
			a.alert(local("无法预览该会话", "Cannot preview this session"))
			return
		}
		if err := a.viewSession(it.preview); err != nil {
			a.alert(err.Error())
		}
		return
	}
	switch it.section {
	case switchPending, switchOpenTab:
		if idx := slices.Index(a.tabs, it.tab); idx >= 0 {
			a.selectTab(idx)
		}
	case switchSub:
		idx := slices.Index(a.tabs, it.host)
		if idx < 0 {
			a.alert(local("父标签已关闭", "Parent tab closed"))
			return
		}
		a.selectTab(idx)
		if a.active == it.host {
			a.openSub(it.host, it.subID)
		}
	case switchClosed:
		a.reopenClosedID(it.id)
	case switchHistory:
		if a.openManagedID(it.id) {
			return
		}
		var err error
		if a.storage != nil && a.storage.ownedElsewhere(it.id) {
			err = a.viewSession(it.id)
		} else {
			err = a.openTab(it.id)
		}
		if err != nil {
			a.alert(err.Error())
		}
	}
}

type switcherGeom struct {
	compact  bool
	boxLeft  int
	boxTop   int
	boxW     int
	boxH     int
	listTopY int
	listCap  int
}

func (a *app) switcherGeometry(descLen int) switcherGeom {
	boxW := min(72, a.w-4)
	if a.w < 28 || a.h < 9 || boxW < 24 {
		return switcherGeom{
			compact:  true,
			boxLeft:  0,
			boxTop:   0,
			boxW:     a.w,
			boxH:     a.h,
			listTopY: 1,
			listCap:  max(0, a.h-1),
		}
	}
	maxBox := a.h
	if a.h >= 12 {
		maxBox = a.h - 2
	}
	desiredList := max(1, descLen)
	boxH := min(maxBox, 7+desiredList)
	listCap := boxH - 7
	if listCap < 1 {
		listCap = 1
		boxH = 8
	}
	leftMargin := (a.w - boxW) / 2
	topMargin := (a.h - boxH) / 2
	return switcherGeom{
		compact:  false,
		boxLeft:  leftMargin,
		boxTop:   topMargin,
		boxW:     boxW,
		boxH:     boxH,
		listTopY: topMargin + 4,
		listCap:  listCap,
	}
}

func (a *app) switcherMouse(p pointer) {
	s := a.switcher
	if s == nil || p.release {
		return
	}
	switch p.code {
	case 64:
		a.switcherMove(-1)
	case 65:
		a.switcherMove(1)
	case 0:
		if a.onBar(p.y) {
			return
		}
		all := a.allSwitcherItems()
		items := all
		if strings.TrimSpace(s.query) != "" {
			items = filterSwitcherItems(all, s.query)
		}
		desc, _, _ := switcherDescriptors(items)
		g := a.switcherGeometry(len(desc))
		px := p.x - 1 - a.panelOffset()
		py := a.paneY(p.y)
		if !g.compact && (px < g.boxLeft || px >= g.boxLeft+g.boxW || py < g.boxTop || py >= g.boxTop+g.boxH) {
			a.closeSwitcher()
			return
		}
		rowIdx := py - g.listTopY
		if rowIdx < 0 || rowIdx >= g.listCap {
			return
		}
		if !g.compact && (px <= g.boxLeft || px >= g.boxLeft+g.boxW-1) {
			return
		}
		descIdx := s.top + rowIdx
		if descIdx < 0 || descIdx >= len(desc) || desc[descIdx].header {
			return
		}
		itemIdx := desc[descIdx].item
		if itemIdx >= 0 && itemIdx < len(items) {
			s.selectIndex(items, itemIdx)
			a.switcherActivate(items[itemIdx], false)
		}
	}
}

func (a *app) switcherHover(p pointer) {
	s := a.switcher
	if s == nil || a.onBar(p.y) {
		return
	}
	all := a.allSwitcherItems()
	items := all
	if strings.TrimSpace(s.query) != "" {
		items = filterSwitcherItems(all, s.query)
	}
	desc, _, _ := switcherDescriptors(items)
	g := a.switcherGeometry(len(desc))
	px := p.x - 1 - a.panelOffset()
	py := a.paneY(p.y)
	rowIdx := py - g.listTopY
	if rowIdx < 0 || rowIdx >= g.listCap {
		return
	}
	if !g.compact && (px <= g.boxLeft || px >= g.boxLeft+g.boxW-1) {
		return
	}
	descIdx := s.top + rowIdx
	if descIdx < 0 || descIdx >= len(desc) || desc[descIdx].header {
		return
	}
	itemIdx := desc[descIdx].item
	if itemIdx >= 0 && itemIdx < len(items) && itemIdx != s.cursor {
		s.selectIndex(items, itemIdx)
		a.dirty = true
	}
}

func switcherDescriptors(items []switcherItem) ([]switcherRow, []int, [5]int) {
	var counts [5]int
	for _, it := range items {
		if it.section >= 0 && it.section < len(counts) {
			counts[it.section]++
		}
	}
	rows := make([]switcherRow, 0, len(items)+5)
	itemVisual := make([]int, len(items))
	for i := range itemVisual {
		itemVisual[i] = -1
	}
	last := -1
	for i, it := range items {
		if it.section != last {
			rows = append(rows, switcherRow{header: true, section: it.section})
			last = it.section
		}
		itemVisual[i] = len(rows)
		rows = append(rows, switcherRow{section: it.section, item: i})
	}
	return rows, itemVisual, counts
}

func switcherVisibleTop(top, listCap, cursor int, itemVisual []int, totalRows int) int {
	if len(itemVisual) == 0 || totalRows <= listCap {
		return 0
	}
	maxTop := max(0, totalRows-listCap)
	if top < 0 {
		top = 0
	}
	vis := itemVisual[cursor]
	if vis >= 0 {
		if vis < top {
			top = vis
		}
		if vis >= top+listCap {
			top = vis - listCap + 1
		}
	}
	top = max(0, min(top, maxTop))
	return top
}

func switcherHeaderLine(section, count, width int) string {
	if width <= 0 {
		return ""
	}
	text := " " + switcherSectionName(section) + fmt.Sprintf(" · %d", count)
	return panelBG + accent + "\x1b[1m" + fillLine(cut(text, width), width) + reset
}

// fuzzyMatchPositions returns a rune-level mask marking characters in text
// that participate in fuzzy subsequence matches for query tokens.
func fuzzyMatchPositions(text, query string) []bool {
	tokens := strings.Fields(strings.ToLower(query))
	if len(tokens) == 0 || text == "" {
		return nil
	}
	tr := []rune(text)
	lr := []rune(strings.ToLower(text))
	if len(lr) != len(tr) {
		// Rare Unicode case-expansion fallback: match against lowered slice length safely.
		return nil
	}
	mask := make([]bool, len(tr))
	matchedAny := false
	for _, tok := range tokens {
		nr := []rune(tok)
		if len(nr) == 0 {
			continue
		}
		hits := make([]int, 0, len(nr))
		j := 0
		for i, r := range lr {
			if r == nr[j] {
				hits = append(hits, i)
				j++
				if j == len(nr) {
					break
				}
			}
		}
		if j == len(nr) {
			for _, idx := range hits {
				mask[idx] = true
			}
			matchedAny = true
		}
	}
	if !matchedAny {
		return nil
	}
	return mask
}

func paintMatchedRunes(text, query, baseStyle, matchStyle string) string {
	mask := fuzzyMatchPositions(text, query)
	if mask == nil {
		return baseStyle + text + reset
	}
	tr := []rune(text)
	var b strings.Builder
	cur := mask[0]
	start := 0
	for i := 1; i < len(tr); i++ {
		if mask[i] != cur {
			if cur {
				b.WriteString(matchStyle)
			} else {
				b.WriteString(baseStyle)
			}
			b.WriteString(string(tr[start:i]))
			cur = mask[i]
			start = i
		}
	}
	if cur {
		b.WriteString(matchStyle)
	} else {
		b.WriteString(baseStyle)
	}
	b.WriteString(string(tr[start:]))
	b.WriteString(reset)
	return b.String()
}

func switcherItemLine(it switcherItem, query string, width int, selected bool) string {
	if width <= 0 {
		return ""
	}
	bgStyle, fg, mark := panelBG, pale, "  "
	if selected {
		bgStyle, fg, mark = selectedBG, pale+"\x1b[1m", "› "
	}
	matchStyle := bgStyle + accent + "\x1b[1m"
	title := clean(it.title)
	if title == "" {
		title = local("未命名", "Untitled")
	}
	icon := it.icon
	if icon == "" {
		icon = "·"
	}
	iconW := ansi.StringWidth(icon)
	if iconW < 1 {
		iconW = 1
	}
	// Leading space, marker, icon, space and one trailing cell.
	leftW := 1 + 2 + iconW + 1
	avail := width - leftW - 1
	if avail < 0 {
		plain := cut(mark+icon+" "+title, width)
		return bgStyle + fg + fillLine(plain, width) + reset
	}
	detail := clean(it.detail)
	detailText, gap := "", 0
	if avail >= 8 && detail != "" {
		if maxDetail := avail / 2; maxDetail >= 3 {
			detailText = cut(detail, maxDetail)
			gap = 1
		}
	}
	titleAvail := max(0, avail-ansi.StringWidth(detailText)-gap)
	titleText := cut(title, titleAvail)
	used := leftW + ansi.StringWidth(titleText) + gap + ansi.StringWidth(detailText)
	pad := max(0, width-used)
	line := bgStyle + " " + mark + it.color + icon + reset + bgStyle + " " + paintMatchedRunes(titleText, query, bgStyle+fg, matchStyle)
	if gap > 0 || detailText != "" {
		line += bgStyle + strings.Repeat(" ", gap) + muted + detailText + reset
	}
	line += bgStyle + strings.Repeat(" ", pad) + reset
	return line
}

func switcherSearchLine(query string, width int, withTitle bool) string {
	if width <= 0 {
		return ""
	}
	prefix := " ❯ "
	if withTitle {
		cand := " " + local("快速切换", "Quick switcher") + "  ❯ "
		if ansi.StringWidth(cand)+4 <= width {
			prefix = cand
		}
	}
	prefixW := ansi.StringWidth(prefix)
	if width <= prefixW+1 {
		plain := cut(prefix+query+"▌", width)
		return panelBG + accent + "\x1b[1m" + fillLine(plain, width) + reset
	}
	avail := width - prefixW - 1
	var b strings.Builder
	b.WriteString(panelBG + accent + "\x1b[1m" + prefix + reset + panelBG)
	if strings.TrimSpace(query) == "" {
		ph := cut(local("输入关键词过滤…", "Type to filter…"), avail)
		b.WriteString(muted + ph + reset + panelBG + accent + "▌" + reset + panelBG)
		pad := max(0, width-prefixW-ansi.StringWidth(ph)-1)
		b.WriteString(strings.Repeat(" ", pad))
	} else {
		runes := []rune(query)
		for len(runes) > 0 && ansi.StringWidth(string(runes)) > avail {
			runes = runes[1:]
		}
		shown := string(runes)
		b.WriteString(pale + shown + reset + panelBG + accent + "▌" + reset + panelBG)
		pad := max(0, width-prefixW-ansi.StringWidth(shown)-1)
		b.WriteString(strings.Repeat(" ", pad))
	}
	return b.String()
}

func switcherTitleLine(shown, total, width int) string {
	if width <= 0 {
		return ""
	}
	title := " " + local("快速切换", "Quick switcher")
	if shown != total {
		title += fmt.Sprintf("  %d/%d", shown, total)
	} else {
		title += fmt.Sprintf("  %d", total)
	}
	return panelBG + accent + "\x1b[1m" + fillLine(cut(title, width), width) + reset
}

func switcherFooterLine(width int) string {
	if width <= 0 {
		return ""
	}
	hint := local(" ↑↓ 选择 · Enter 打开 · Alt+Enter 预览 · Esc 关闭", " ↑↓ Select · Enter open · Alt+Enter preview · Esc close")
	return panelBG + muted + fillLine(cut(hint, width), width) + reset
}

func (a *app) switcherBox() *overlayBox {
	s := a.switcher
	if s == nil || a.w <= 0 || a.h <= 0 {
		return nil
	}
	all := a.allSwitcherItems()
	items := all
	if strings.TrimSpace(s.query) != "" {
		items = filterSwitcherItems(all, s.query)
	}
	s.reconcile(items)
	desc, itemVisual, counts := switcherDescriptors(items)
	g := a.switcherGeometry(len(desc))

	if g.compact {
		rows := make([]string, a.h)
		if g.listCap > 0 {
			if len(desc) == 0 {
				s.top = 0
			} else {
				s.top = switcherVisibleTop(s.top, g.listCap, s.cursor, itemVisual, len(desc))
			}
		}
		rows[0] = switcherSearchLine(s.query, a.w, true)
		for i := 0; i < g.listCap; i++ {
			y := i + 1
			if len(desc) == 0 {
				if i == 0 {
					rows[y] = panelBG + muted + fillLine("  "+local("没有匹配项", "No matches"), a.w) + reset
				} else {
					rows[y] = panelBG + strings.Repeat(" ", a.w) + reset
				}
				continue
			}
			idx := s.top + i
			if idx >= len(desc) {
				rows[y] = panelBG + strings.Repeat(" ", a.w) + reset
				continue
			}
			d := desc[idx]
			if d.header {
				rows[y] = switcherHeaderLine(d.section, counts[d.section], a.w)
			} else {
				rows[y] = switcherItemLine(items[d.item], s.query, a.w, d.item == s.cursor)
			}
		}
		return &overlayBox{top: 0, left: 0, width: a.w, rows: rows, dimBackdrop: false}
	}

	inner := g.boxW - 2
	if len(desc) == 0 {
		s.top = 0
	} else {
		s.top = switcherVisibleTop(s.top, g.listCap, s.cursor, itemVisual, len(desc))
	}
	thumbStart, thumbEnd, hasThumb := scrollThumb(s.top, g.listCap, len(desc))
	blankInner := panelBG + strings.Repeat(" ", inner) + reset
	borderTop := panelBG + muted + "╭" + strings.Repeat("─", inner) + "╮" + reset
	borderBottom := panelBG + muted + "╰" + strings.Repeat("─", inner) + "╯" + reset
	separator := panelBG + muted + "├" + strings.Repeat("─", inner) + "┤" + reset
	wrap := func(content string, thumb bool) string {
		rightBorder := panelBG + muted + "│" + reset
		if thumb {
			rightBorder = panelBG + scrollThumbColor + "┃" + reset
		}
		return panelBG + muted + "│" + reset + content + rightBorder
	}
	box := make([]string, 0, g.boxH)
	box = append(box, borderTop)
	box = append(box, wrap(switcherTitleLine(len(items), len(all), inner), false))
	box = append(box, wrap(switcherSearchLine(s.query, inner, false), false))
	box = append(box, separator)
	for i := 0; i < g.listCap; i++ {
		thumb := hasThumb && i >= thumbStart && i < thumbEnd
		if len(desc) == 0 {
			if i == 0 {
				box = append(box, wrap(panelBG+muted+fillLine(" "+local("没有匹配项", "No matches"), inner)+reset, thumb))
			} else {
				box = append(box, wrap(blankInner, thumb))
			}
			continue
		}
		idx := s.top + i
		if idx >= len(desc) {
			box = append(box, wrap(blankInner, thumb))
			continue
		}
		d := desc[idx]
		if d.header {
			box = append(box, wrap(switcherHeaderLine(d.section, counts[d.section], inner), thumb))
		} else {
			box = append(box, wrap(switcherItemLine(items[d.item], s.query, inner, d.item == s.cursor), thumb))
		}
	}
	box = append(box, separator)
	box = append(box, wrap(switcherFooterLine(inner), false))
	box = append(box, borderBottom)
	return &overlayBox{top: g.boxTop, left: g.boxLeft, width: g.boxW, rows: box, dimBackdrop: true}
}

func (a *app) switcherOverlay() []string {
	box := a.switcherBox()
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
