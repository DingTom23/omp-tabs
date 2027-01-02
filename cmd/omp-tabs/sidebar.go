package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

const (
	toggleSidebar = -6
	recentTab     = -7
	panelSort     = -8
	panelRefresh  = -9
	openSettings  = -10
)

var (
	panelBG      = "\x1b[48;2;28;28;31m"
	sideHoverBG  = "\x1b[48;2;36;39;46m"
	selectedBG   = "\x1b[48;2;49;53;62m"
	sideFocusBG  = "\x1b[48;2;45;65;85m"
	sideItemText = "\x1b[38;2;210;211;216m"
	panelEdge    = "\x1b[38;2;72;79;92m" // faint vertical split border
)

// panelInner is the sidebar content width. In split mode the last column is
// reserved for the faint vertical border.
func (a *app) panelInner() int {
	w := a.side.width
	if w >= 4 && w < a.total {
		return w - 1
	}
	return w
}

type historyEntry struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Modified int64  `json:"modified"`
	ParentID string `json:"parentId,omitempty"`
	OwnerID  string `json:"ownerId,omitempty"`
	Kind     string `json:"kind,omitempty"`
	SubID    string `json:"subId,omitempty"`
	SubState string `json:"subState,omitempty"`
	Promoted bool   `json:"promoted,omitempty"`
}
type movePick struct {
	id, name   string
	prevCursor int
}
type sidebar struct {
	open, focus, alpha, loading, failed bool
	view                                int // viewAll, viewOpen or viewLibrary
	totalSessions                       int
	width, top, cursor                  int
	history                             []historyEntry
	owners                              map[string]sessionOwner
	library                             []libraryItem
	libLoading, libFailed               bool
	libDeadline                         time.Time
	frames                              []string
	rows                                []panelItem
	hits                                []int
	deadline                            time.Time
	held                                bool
	treeFile                            string
	tree                                treeState
	treeStamp                           string
	collapsed                           map[string]bool
	moving                              *movePick
	hoverOn                             bool
	hoverPaneRow                        int
	hoverX                              int
}
type panelItem struct {
	name, icon, color, id string
	tab                   *tab
	item                  *libraryItem
	section, note         bool
	divider               bool
	buddy                 bool
	status                string
	depth                 int
	hasChildren           bool
	collapsed             bool
	arrowCol              int
	kind                  string
	ownerID, subState     string
	promoted              bool
	parentID              string
	moveKey               string
}

func selectablePanelRow(row panelItem) bool {
	return !row.section && !row.note && !row.divider
}

func panelWidth(open bool, total, want int) int {
	if !open {
		return 0
	}
	if total < 82 {
		return total
	}
	if want > 0 {
		return min(want, total-40)
	}
	return min(40, max(25, total/4))
}
func (a *app) panelOffset() int {
	if a.side.width == a.total {
		return 0
	}
	return a.side.width
}
func (a *app) togglePanel() {
	s := &a.side
	a.closeFind()
	a.closeSettings()
	a.closeModelPicker()
	if !s.open && a.total < 82 && a.active != nil {
		a.active.subs.closeView()
	}
	s.open = !s.open
	s.focus = s.open
	s.moving = nil
	s.cursor = a.current
	if a.active != nil {
		s.rows = a.panelRows()
		if idx := a.panelRowIndex(a.active.id); idx >= 0 {
			s.cursor = idx
		}
	}
	a.fit(a.total, a.h)
	if s.open {
		a.requestHistory()
		if s.view == viewLibrary {
			s.cursor = 0
			a.requestLibrary()
		}
	}
	a.checkpoint()
}
func (a *app) requestHistory() {
	if a.active == nil || a.active.channel == "" {
		return
	}
	s := &a.side
	s.loading = true
	s.failed = false
	s.deadline = time.Now().Add(12 * time.Second)
	if e := os.WriteFile(a.active.channel+".list", []byte("list"), 0600); e != nil {
		s.loading = false
		s.failed = true
	}
	a.barDirty = true
}
func polledControlSuffix(suffix string) bool {
	switch suffix {
	case ".id", ".toggle", ".history", ".activity", ".library", ".role", ".query", ".tree", ".open", ".state", ".buddy", ".mcp-state", ".mcp-sync":
		return true
	}
	return false
}

func (a *app) pollPanel() {
	a.pollSubsessions()
	if a.side.loading && time.Now().After(a.side.deadline) {
		a.side.loading = false
		a.side.failed = true
		a.barDirty = true
	}
	if a.side.libLoading && time.Now().After(a.side.libDeadline) {
		a.side.libLoading = false
		a.side.libFailed = true
		a.barDirty = true
	}
	entries, err := os.ReadDir(a.controlDir)
	if err != nil || len(entries) == 0 {
		a.refreshTree(false)
		return
	}
	for _, entry := range entries {
		path := filepath.Join(a.controlDir, entry.Name())
		suffix := filepath.Ext(entry.Name())
		var t *tab
		for _, candidate := range a.tabs {
			if candidate.channel == "" {
				continue
			}
			if path == candidate.channel+suffix && polledControlSuffix(suffix) {
				t = candidate
				break
			}
			// create_session writes one atomic file per request so concurrent
			// calls cannot overwrite each other on the shared .buddy channel.
			if rest, ok := strings.CutPrefix(entry.Name(), filepath.Base(candidate.channel)+".buddy."); ok && sessionUUID.MatchString(rest) {
				t = candidate
				suffix = ".buddy-create"
				break
			}
		}
		if t == nil {
			continue
		}
		if suffix == ".tree" {
			b, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			file := strings.TrimSpace(string(b))
			if file != "" && file != a.side.treeFile {
				a.side.treeFile = file
				a.side.treeStamp = ""
				a.refreshTree(true)
				// tree.json lives at <sessionDir>/.omp-tabs-subsessions/tree.json;
				// the extension has just told us the exact OMP session directory.
				a.learnBuddySessionDir(filepath.Dir(filepath.Dir(file)))
			}
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if suffix == ".state" {
			a.applyStateBeacon(t, b)
			continue
		}
		if suffix == ".buddy" || suffix == ".buddy-create" {
			_ = os.Remove(path)
			a.handleBuddyRequest(b)
			continue
		}
		if os.Remove(path) != nil {
			continue
		}
		switch suffix {
		case ".open":
			var req struct {
				ID         string `json:"id"`
				Background bool   `json:"background,omitempty"`
			}
			if json.Unmarshal(b, &req) != nil || !sessionUUID.MatchString(req.ID) {
				continue
			}
			var err error
			if req.Background {
				err = a.openTabInBackground(req.ID, "", "")
			} else {
				err = a.openTab(req.ID)
			}
			if err != nil {
				a.alert(err.Error())
			}
		case ".query":
			a.viewRequest(t, b)
		case ".activity":
			if t.scroll > 0 && t.watch != "" && string(b) == t.watch {
				t.fresh = true
				if t == a.active {
					a.dirty = true
				}
			}
		case ".id":
			id := string(b)
			if sessionUUID.MatchString(id) && !t.ready {
				t.ready = true
				a.barDirty = true
				if t == a.active {
					a.dirty = true
				}
			}
			if sessionUUID.MatchString(id) && id != t.id {
				if err := a.switchClaim(t, id); err != nil {
					a.alert(local("会话已被占用，请停止同时写入", "Session already claimed. Avoid concurrent writes."))
				}
				t.id = id
				t.caption = ""
				// Also warn on switches that did not go through the resume hook.
				if i := slices.IndexFunc(a.tabs, func(o *tab) bool { return o != t && o.id == id }); i >= 0 {
					a.alert(fmt.Sprintf(local("标签 %d 也是这个会话，两边会同时写入", "Tab %d has this session too. Both would write to it."), i+1))
				} else if a.storage.ownedElsewhere(id) {
					a.alert(local("会话已在另一个窗口打开，两边会同时写入", "Session open in another window. Both would write to it."))
				}
				a.checkpoint()
				if a.side.open {
					a.requestHistory()
				}
				a.barDirty = true
				if a.switcher != nil {
					a.dirty = true
				}
			}
		case ".library":
			if t == a.active {
				a.readLibrary(b)
			}
		case ".role":
			if role := clean(string(b)); (role == "" || validRoleName(role)) && role != t.role {
				t.role = role
				a.barDirty = true
				if a.switcher != nil {
					a.dirty = true
				}
			}
		case ".mcp-state":
			a.applyMcpState(t, b)
		case ".mcp-sync":
			a.handleMcpSync(t)
		case ".toggle":
			if t != a.active {
				break
			}
			switch string(b) {
			case "toggle":
				a.togglePanel()
			case "settings":
				a.toggleSettings()
			case "mcp":
				a.openSettingsGroup(settingsMcpGroup)
			}
		case ".history":
			var all []historyEntry
			valid := json.Unmarshal(b, &all) == nil && all != nil
			a.side.failed = !valid
			a.side.loading = false
			if valid {
				a.side.history = nil
				seen := map[string]bool{}
				for _, e := range all {
					if !sessionUUID.MatchString(e.ID) || seen[e.ID] {
						continue
					}
					e.Title = cut(clean(e.Title), 100)
					if e.Title == "" {
						e.Title = local("会话 ", "Session ") + time.UnixMilli(e.Modified).Format("01-02 15:04")
					}
					seen[e.ID] = true
					a.side.history = append(a.side.history, e)
					for _, pending := range a.tabs {
						if pending.id == e.ID {
							pending.caption = e.Title
						}
					}
				}
				a.sortHistory()
			}
			a.barDirty = true
			if a.switcher != nil {
				a.dirty = true
			}
		}
	}
	a.refreshTree(false)
}
func (a *app) sortHistory() {
	slices.SortStableFunc(a.side.history, func(p, q historyEntry) int {
		if a.side.alpha {
			return strings.Compare(strings.ToLower(p.Title), strings.ToLower(q.Title))
		}
		if p.Modified > q.Modified {
			return -1
		}
		if p.Modified < q.Modified {
			return 1
		}
		return strings.Compare(p.ID, q.ID)
	})
}

// Hints name the keys actually in effect.
func (a *app) panelButton() string {
	key := a.shortcuts().labels[toggleSidebar]
	if key == "" {
		key = local("侧边栏", "Sidebar")
	}
	return "  [" + key + "] "
}
func (a *app) panelHint() string {
	var parts []string
	if key := a.shortcuts().labels[recentTab]; key != "" {
		parts = append(parts, key+local(" 切换", " swap"))
	}
	if key := a.shortcuts().labels[toggleSidebar]; key != "" {
		parts = append(parts, key)
	}
	if len(parts) == 0 {
		return local("点此刷新", "Refresh")
	}
	return strings.Join(parts, "  ·  ")
}

func (a *app) panelNodeItem(n *treeNode, depth int, hasChildren, collapsed bool) panelItem {
	item := panelItem{
		id: n.ID, depth: depth, hasChildren: hasChildren, collapsed: collapsed,
		kind: n.Kind, ownerID: n.OwnerID, subState: n.SubState, promoted: n.Promoted,
		parentID: n.ParentID, tab: n.Tab,
	}
	if n.Kind == "subsession" && !n.Promoted {
		name := n.Title
		if name == "" {
			name = local("子会话", "Subsession")
		}
		icon, color := "○", subDim
		switch n.SubState {
		case "running":
			icon, color = "●", accent
		case "completed":
			icon, color = "●", subGreen
		case "failed":
			icon, color = "●", subRed
		}
		if n.Tab == nil {
			if owner, ok := a.side.owners[n.ID]; ok {
				icon = "◌"
				name = fmt.Sprintf(local("只读 %s·%d  %s", "View %s·%d  %s"), owner.Window, owner.Tab, name)
				color = muted
			}
		}
		item.name, item.icon, item.color = name, icon, color
		return item
	}
	if t := n.Tab; t != nil {
		name := tabTitle(t)
		if name == "" {
			name = local("新会话", "New session") + fmt.Sprintf(" %d", t.number)
		}
		if t.role != "" {
			name = t.role + " · " + name
		}
		icon, color, _ := statusOf(a.tabLabel(t))
		item.name, item.icon, item.color = name, icon, color
		return item
	}
	name := n.Title
	if name == "" {
		name = local("未命名", "Untitled") + "  " + time.UnixMilli(n.Modified).Format("01-02 15:04")
	}
	icon := " "
	if owner, ok := a.side.owners[n.ID]; ok {
		icon = "◌"
		name = fmt.Sprintf(local("只读 %s·%d  %s", "View %s·%d  %s"), owner.Window, owner.Tab, name)
	}
	item.name, item.icon, item.color = name, icon, muted
	return item
}

func (a *app) panelRows() []panelItem {
	s := &a.side
	if s.view == viewLibrary {
		return a.libraryRows()
	}
	if s.moving != nil {
		return a.movePanelRows()
	}
	model := a.treeModel()
	s.totalSessions = len(model.nodes)
	collapsed := a.drawCollapsed()
	var rows []panelItem
	var emit func(n *treeNode, depth int, openView bool)
	emit = func(n *treeNode, depth int, openView bool) {
		kids := model.children(n.ID)
		if openView {
			var filtered []*treeNode
			for _, k := range kids {
				if k.Tab == nil && k.Kind == "subsession" && !k.Promoted {
					filtered = append(filtered, k)
				}
			}
			kids = filtered
		}
		a.sortTreeNodes(kids)
		has := len(kids) > 0
		isCollapsed := has && collapsed[n.ID]
		rows = append(rows, a.panelNodeItem(n, depth, has, isCollapsed))
		if has && !isCollapsed {
			for _, k := range kids {
				emit(k, depth+1, openView)
			}
		}
	}
	if s.view == viewOpen {
		var roots []*treeNode
		for _, t := range a.tabs {
			if t != nil && !t.buddy && t.id != "" {
				if n := model.nodes[t.id]; n != nil {
					roots = append(roots, n)
				}
			}
		}
		slices.SortStableFunc(roots, func(p, q *treeNode) int {
			if p.Tab == nil || q.Tab == nil {
				return 0
			}
			return a.tabPosition(p.Tab) - a.tabPosition(q.Tab)
		})
		for _, r := range roots {
			emit(r, 0, true)
		}
		return a.withBuddyRows(rows)
	}
	roots := model.children("")
	a.sortTreeNodes(roots)
	section := false
	for _, r := range roots {
		if r.Tab == nil && !section {
			rows = append(rows, panelItem{name: local("历史会话", "History"), section: true})
			section = true
		}
		emit(r, 0, false)
	}
	return a.withBuddyRows(rows)
}

// withBuddyRows puts the dedicated Buddy entry and its hairline divider at the
// top of the ordinary tree when this project has Buddy enabled.
func (a *app) withBuddyRows(rows []panelItem) []panelItem {
	block := a.buddyPanelRows()
	if len(block) == 0 {
		return rows
	}
	return append(block, rows...)
}

func (a *app) buddyStatusText(l label) string {
	if l.buddyPaused {
		return local("已暂停", "paused")
	}
	if t := a.buddyTab(); t != nil && t.dormant {
		if a.storage != nil && a.storage.ownedElsewhere(a.buddy.SessionID) {
			return local("其他窗口", "other window")
		}
		return local("休眠", "dormant")
	}
	switch {
	case l.waiting || l.asking || l.stateWaiting:
		return local("等待决定", "needs a decision")
	case l.stateError:
		return local("需要处理", "needs attention")
	case l.stateMessage:
		return local("有新消息", "new message")
	case l.unread:
		return local("有新进展", "new progress")
	case l.busy || l.working:
		return local("思考中", "thinking")
	default:
		return local("空闲", "idle")
	}
}

func (a *app) buddyPanelRows() []panelItem {
	if !a.buddyEnabled() {
		return nil
	}
	l := label{buddy: true, buddyPaused: a.buddy.Paused, customName: a.buddyDisplayName()}
	var bt *tab
	if t := a.buddyTab(); t != nil {
		bt = t
		l = a.tabLabel(t)
		l.customName = a.buddyDisplayName()
	}
	mark, color, _ := statusOf(l)
	return []panelItem{
		{
			id: a.buddy.SessionID, buddy: true, tab: bt,
			name: displayName(l), icon: mark, color: color,
			status: a.buddyStatusText(l),
		},
		{divider: true},
	}
}

func (a *app) movePanelRows() []panelItem {
	s := &a.side
	if s.moving == nil {
		return nil
	}
	var rows []panelItem
	for _, target := range a.moveTargets(s.moving.id) {
		icon, color := "→", muted
		if target.key == "root" {
			icon, color = "↑", accent
		} else if target.key == "up" {
			icon, color = "↖", accent
		}
		rows = append(rows, panelItem{name: target.name, icon: icon, color: color, moveKey: target.key})
	}
	return rows
}

// syncPanelCursor points the sidebar cursor at the active tab's real row,
// keeping it inside the visible window. Raw tab indexes stop matching rows
// once Buddy rows, History sections or expanded subsessions are present.
func (a *app) syncPanelCursor() {
	s := &a.side
	rows := a.panelRows()
	s.rows = rows
	if len(rows) == 0 {
		s.cursor, s.top = 0, 0
		return
	}
	idx := -1
	if s.view != viewLibrary && s.moving == nil && a.active != nil {
		for i, row := range rows {
			if row.tab == a.active || (row.buddy && a.active.buddy) {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		idx = max(0, min(a.current, len(rows)-1))
	}
	s.cursor = idx
	if !selectablePanelRow(rows[s.cursor]) {
		if j := a.nextSelectableRow(rows, s.cursor, 1); j >= 0 {
			s.cursor = j
		} else if j := a.nextSelectableRow(rows, s.cursor, -1); j >= 0 {
			s.cursor = j
		}
	}
	if s.open {
		h := a.panelHeight()
		if s.cursor < s.top {
			s.top = s.cursor
		}
		if s.cursor >= s.top+h {
			s.top = s.cursor - h + 1
		}
		s.top = max(0, min(s.top, max(0, len(rows)-h)))
	}
}

func (a *app) panelHeight() int { return max(1, a.h-3) }

// showView switches between all sessions, open tabs and the library.
func (a *app) showView(view int) {
	s := &a.side
	s.moving = nil
	s.view = max(viewAll, min(viewLibrary, view))
	s.focus = true
	s.cursor = a.current
	if s.view == viewLibrary {
		s.cursor = 0
	} else if s.open {
		rows := a.panelRows()
		if len(rows) > 0 {
			s.cursor = max(0, min(s.cursor, len(rows)-1))
			if a.active != nil {
				for i, r := range rows {
					if r.tab == a.active || (r.buddy && a.active.buddy) {
						s.cursor = i
						break
					}
				}
			}
			if !selectablePanelRow(rows[s.cursor]) {
				if j := a.nextSelectableRow(rows, s.cursor, 1); j >= 0 {
					s.cursor = j
				} else if j := a.nextSelectableRow(rows, s.cursor, -1); j >= 0 {
					s.cursor = j
				}
			}
		} else {
			s.cursor = 0
		}
	}
	s.top = max(0, s.cursor-a.panelHeight()+1)
	a.barDirty = true
	if a.controlDir == "" {
		return
	}
	if s.view == viewAll && !s.loading {
		a.requestHistory()
	}
	if s.view == viewLibrary && !s.libLoading {
		a.requestLibrary()
	}
}

// nextSelectableRow returns the nearest selectable row from start (exclusive)
// in the given direction, or -1 when none exists.
func (a *app) nextSelectableRow(rows []panelItem, start, step int) int {
	for j := start + step; j >= 0 && j < len(rows); j += step {
		if selectablePanelRow(rows[j]) {
			return j
		}
	}
	return -1
}

func (a *app) panelCounts() string {
	s := &a.side
	all := fmt.Sprint(s.totalSessions)
	if s.failed {
		all = "?"
	} else if s.loading && s.history == nil {
		all = "…"
	}
	lib := fmt.Sprint(len(s.library))
	if s.libFailed {
		lib = "?"
	} else if s.libLoading && s.library == nil {
		lib = "…"
	}
	w := a.panelInner()
	n := w / 3
	chip := func(label, value string, width int, on bool) string {
		txt := label + " " + value
		if ansi.StringWidth(txt) > width {
			txt = value
		}
		indent := max(0, (width-ansi.StringWidth(txt))/2)
		style := panelBG + muted
		if on {
			style = selectedBG + accent + "\x1b[1m"
		}
		return reset + style + fillLine(strings.Repeat(" ", indent)+txt, width)
	}
	return chip(local("全部", "All"), all, n, s.view == viewAll) +
		chip(local("已打开", "Open"), fmt.Sprint(a.ordinaryTabCount()), n, s.view == viewOpen) +
		chip(local("提示词", "Prompts"), lib, w-2*n, s.view == viewLibrary)
}
func fillLine(text string, w int) string {
	text = cut(text, max(0, w))
	return text + strings.Repeat(" ", max(0, w-ansi.StringWidth(text)))
}
func padVisible(raw string, width int) string {
	if width <= 0 {
		return ""
	}
	if ansi.StringWidth(raw) > width {
		raw = cut(raw, width)
	}
	if got := ansi.StringWidth(raw); got < width {
		raw += strings.Repeat(" ", width-got)
	}
	return raw
}
func (a *app) activeSidebarRow(row panelItem) bool {
	if row.buddy {
		return a.active != nil && a.active.buddy
	}
	if a.active != nil && a.subviewActive(a.active) {
		sub := subByID(a.active.subs.data, a.active.subs.view)
		if sub != nil && sub.SessionID != "" {
			return row.kind == "subsession" && !row.promoted && row.id == sub.SessionID
		}
	}
	return row.tab != nil && row.tab == a.active
}

func (a *app) panelHover(p pointer) {
	s := &a.side
	row := a.paneY(p.y)
	if !s.open || row < 0 || row >= a.h || p.x < 1 || p.x > s.width {
		a.clearPanelHover()
		return
	}
	if !s.hoverOn || s.hoverPaneRow != row || s.hoverX != p.x {
		s.hoverOn, s.hoverPaneRow, s.hoverX = true, row, p.x
		a.barDirty = true
	}
}

func (a *app) clearPanelHover() {
	if a.side.hoverOn {
		a.side.hoverOn = false
		a.barDirty = true
	}
}

func (a *app) paintPanel(out *strings.Builder) {
	s := &a.side
	w := s.width
	if w <= 0 || a.h < 2 {
		return
	}
	border := w >= 4 && w < a.total
	inner := w
	if border {
		inner = w - 1
	}
	s.rows = a.panelRows()
	height := a.panelHeight()
	s.top = min(s.top, max(0, len(s.rows)-height))
	s.cursor = max(0, min(s.cursor, len(s.rows)-1))
	if s.focus {
		if s.cursor < s.top {
			s.top = s.cursor
		}
		if s.cursor >= s.top+height {
			s.top = s.cursor - height + 1
		}
	}
	if len(s.frames) != a.h {
		s.frames = make([]string, a.h)
	}
	s.hits = make([]int, a.h)
	thumbStart, thumbEnd, hasThumb := scrollThumb(s.top, height, len(s.rows))
	for y := range a.h {
		s.hits[y] = ignore
		var line string
		switch {
		case y == 0:
			order := "↕"
			if s.alpha {
				order = "A"
			}
			sortStyle := muted
			addStyle := pale
			if s.hoverOn && s.hoverPaneRow == 0 && s.hoverX <= inner {
				switch {
				case s.hoverX > inner-4:
					addStyle = accent + "\x1b[1m"
				case s.hoverX > inner-8:
					sortStyle = accent + "\x1b[1m"
				}
			}
			line = highlight + pale + "\x1b[1m " + fillLine(cut(clean(a.folder), inner-11)+" ▾", inner-9) + reset + highlight + sortStyle + " " + order + "  " + reset + highlight + addStyle + " +  "
		case y == 1:
			line = a.panelCounts()
		case y == a.h-1 && a.h >= 4:
			hint := a.panelHint()
			if s.view == viewLibrary {
				hint = local("点此刷新", "Refresh")
				if s.focus && len(s.library) > 0 {
					hint = local("Enter 插入提示词 / 开角色", "Enter Insert / Open role")
				}
			} else {
				if s.loading {
					hint = local("读取历史中…", "Reading history…")
				}
				if s.failed {
					hint = local("点此重新读取历史", "Retry history")
				}
				if s.moving != nil {
					hint = local("↑↓ 选择  Enter 移动  Esc 取消", "↑↓ Choose  Enter Move  Esc Cancel")
				} else if s.focus && !s.loading && !s.failed {
					hint = local("↑↓ 选择  Enter 打开  M 移动  P 提升  V 只读", "↑↓ Move  Enter Open  M Move  P Promote  V View")
				}
			}
			button := local("设置 ", "Settings ")
			btnStyle := pale
			if s.hoverOn && s.hoverPaneRow == y && s.hoverX > inner-ansi.StringWidth(button) && s.hoverX <= inner {
				btnStyle = accent + "\x1b[1m"
			}
			line = panelBG + muted + fillLine(" "+hint, inner-ansi.StringWidth(button)-1) + " " + btnStyle + button
			s.hits[y] = panelRefresh
		default:
			i := s.top + y - 2
			line = panelBG + strings.Repeat(" ", inner)
			if i >= len(s.rows) {
				break
			}
			row := s.rows[i]
			if row.note {
				line = panelBG + muted + fillLine("  "+row.name, inner)
				break
			}
			if row.section {
				head := " ─ " + row.name + " "
				headW := ansi.StringWidth(head)
				if headW >= inner {
					line = panelBG + muted + fillLine(head, inner)
				} else {
					tail := ""
					if rest := inner - headW - 1; rest > 0 {
						tail = strings.Repeat("─", rest) + " "
					} else {
						tail = " "
					}
					line = panelBG + muted + head + tail
				}
				break
			}
			if row.divider {
				line = panelBG + muted + fillLine(" "+strings.Repeat("─", max(0, inner-2))+" ", inner)
				break
			}
			s.hits[y] = i
			style, fg := panelBG, sideItemText
			activeRow := a.activeSidebarRow(row)
			focusedRow := s.focus && i == s.cursor
			if activeRow {
				style = selectedBG
				fg = pale + "\x1b[1m"
			}
			if focusedRow {
				style = sideFocusBG
				fg = pale
			} else if !activeRow && s.hoverOn && s.hoverPaneRow == y && s.hoverX <= inner {
				style = sideHoverBG
				fg = pale
			}
			if row.buddy {
				prefix := " " + row.icon + " "
				status := row.status
				avail := inner - 4
				if status != "" {
					if need := ansi.StringWidth(status) + 1; avail-need >= 6 {
						avail -= need
					} else {
						status = ""
					}
				}
				if avail < 1 {
					avail = 1
				}
				line = style + row.color + prefix + fg + fillLine(row.name, avail)
				if status != "" {
					line += reset + style + muted + " " + status + " "
				} else {
					line += reset + style + " "
				}
				break
			}
			d := row.depth
			if inner < 16 {
				d = 0
			} else {
				d = min(d, max(0, (inner-14)/2))
			}
			arrow := " "
			if row.hasChildren {
				if row.collapsed {
					arrow = "▸"
				} else {
					arrow = "▾"
				}
			}
			prefix := " " + strings.Repeat(" ", 2*d) + arrow + " " + row.icon + " "
			s.rows[i].arrowCol = 2 + 2*d
			badge := ""
			if row.tab != nil && !row.buddy && inner >= 20 {
				badge = fmt.Sprintf("  #%d", a.tabPosition(row.tab))
			}
			avail := inner - ansi.StringWidth(prefix) - ansi.StringWidth(badge) - 1
			if avail < 1 {
				avail = 1
			}
			line = style + row.color + prefix + fg + fillLine(row.name, avail) + reset + style + muted + badge + " "
		}
		if border {
			edge := panelBG + panelEdge + "│" + reset
			if hasThumb && y >= 2 && y < 2+height && y-2 >= thumbStart && y-2 < thumbEnd {
				edge = panelBG + scrollThumbColor + "┃" + reset
			}
			line = padVisible(line, inner) + edge
		}
		if line != s.frames[y] {
			fmt.Fprintf(out, "\x1b[%d;1H%s%s%s", a.screenY(y), reset, line, reset)
			s.frames[y] = line
		}
	}
}
func (a *app) pickPanel(i int) { a.pickPanelAt(i, 0) }

func (a *app) panelRowIndex(id string) int {
	for i, row := range a.side.rows {
		if row.id == id && selectablePanelRow(row) && row.moveKey == "" {
			return i
		}
	}
	return -1
}

func (a *app) findHostTab(id string) *tab {
	for _, t := range a.tabs {
		if t == nil || t.id == "" || t.subs.data.Session != t.id {
			continue
		}
		for _, sub := range t.subs.data.Subs {
			if sub.SessionID == id {
				return t
			}
		}
	}
	return nil
}

// Moving a row changes its visual parent only. Local handles such as s1
// can belong to unrelated sessions, so resolve them from the child UUID.
func managedChild(host *tab, id string) *subInfo {
	if host == nil || host.subs.data.Session != host.id || host.subs.data.Owner == "" {
		return nil
	}
	for i := range host.subs.data.Subs {
		if host.subs.data.Subs[i].SessionID == id {
			return &host.subs.data.Subs[i]
		}
	}
	return nil
}

func (a *app) managedHost(row panelItem) *tab {
	if host := a.findHostTab(row.id); host != nil {
		return host
	}
	for _, t := range a.tabs {
		if t != nil && t.id != "" && t.id == row.ownerID {
			return t
		}
	}
	return nil
}

func (a *app) openManagedSub(row panelItem) {
	host := a.managedHost(row)
	if host != nil {
		if idx := slices.Index(a.tabs, host); idx >= 0 {
			if a.active != host {
				a.selectTab(idx)
			}
			if sub := managedChild(host, row.id); sub != nil {
				a.openSub(host, sub.ID)
				return
			}
			// The parent tab is starting or its snapshot has not arrived yet.
			if host.dormant || host.subs.data.Session != host.id || host.subs.data.Owner == "" || host.subs.raw == "" {
				a.pendingSub = &pendingSubOpen{tab: host, ownerID: host.id, sessionID: row.id, until: time.Now().Add(6 * time.Second)}
				a.dirty = true
				return
			}
		}
	}
	if row.subState == "running" || a.storage.ownedElsewhere(row.ownerID) {
		if err := a.viewSession(row.id); err != nil {
			a.alert(err.Error())
		}
		return
	}
	if err := a.openTab(row.id); err != nil {
		a.alert(err.Error())
	}
}

func (a *app) promotePanelRow(row panelItem) {
	if row.kind != "subsession" || row.promoted || row.id == "" {
		a.alert(local("只有受管子会话可以提升", "Only managed subsessions can be promoted"))
		return
	}
	host := a.managedHost(row)
	if sub := managedChild(host, row.id); sub != nil {
		if sub.State == "running" || sub.State == "waiting" {
			a.alert(local("子会话正在执行本轮，请等本轮结束或先停止再提升", "Subsession is running a turn. Wait or stop it before promoting."))
			return
		}
		a.subCommand(host, map[string]any{"op": "promote", "sub": sub.ID, "session": row.id, "placement": "root"})
		return
	}
	if a.storage.ownedElsewhere(row.ownerID) || a.storage.ownedElsewhere(row.id) {
		a.alert(local("请在所属窗口提升子会话", "Promote the subsession in its owning window"))
		return
	}
	if row.subState == "running" {
		a.alert(local("子会话正在执行本轮，请等本轮结束或先停止再提升", "Subsession is running a turn. Wait or stop it before promoting."))
		return
	}
	if host != nil && host.dormant {
		// A dormant parent has no live RPC wrapper; promote the saved session
		// directly and open it as an independent tab.
	} else if host != nil && (host.subs.data.Session != host.id || host.subs.data.Owner == "") {
		// Parent is starting but has no live snapshot yet: do not race it.
		a.alert(local("子会话正在启动，请稍后再提升", "Subsession is starting. Try promoting again shortly."))
		return
	}
	if err := a.markPromotedLocal(row.id); err != nil {
		a.alert(err.Error())
		return
	}
	if err := a.openTab(row.id); err != nil {
		a.alert(err.Error())
	}
}

func (a *app) pickPanelAt(i, x int) {
	s := &a.side
	if s.moving != nil {
		if i < 0 || i >= len(s.rows) || s.rows[i].moveKey == "" {
			return
		}
		moving := s.moving
		if err := a.applyMove(moving.id, s.rows[i].moveKey); err != nil {
			a.alert(err.Error())
			return
		}
		s.moving = nil
		s.focus = true
		if s.rows = a.panelRows(); len(s.rows) > 0 {
			if idx := a.panelRowIndex(moving.id); idx >= 0 {
				s.cursor = idx
			} else {
				s.cursor = max(0, min(moving.prevCursor, len(s.rows)-1))
			}
			s.top = max(0, min(s.top, max(0, len(s.rows)-a.panelHeight())))
		}
		a.barDirty = true
		a.dirty = true
		return
	}
	switch i {
	case addTab:
		a.action(addTab)
	case panelSort:
		s.alpha = !s.alpha
		s.top = 0
		s.focus = false
		a.sortHistory()
		a.barDirty = true
		return
	case panelRefresh:
		if s.view == viewLibrary {
			a.requestLibrary()
		} else {
			a.requestHistory()
		}
		return
	case toggleSidebar:
		a.togglePanel()
		return
	default:
		if i < 0 || i >= len(s.rows) || !selectablePanelRow(s.rows[i]) {
			return
		}
		row := s.rows[i]
		if x != 0 && row.hasChildren && x == row.arrowCol {
			a.toggleTreeCollapse(row.id, !row.collapsed)
			s.rows = a.panelRows()
			if s.cursor >= len(s.rows) {
				s.cursor = max(0, len(s.rows)-1)
			}
			return
		}
		if row.buddy {
			if idx := slices.Index(a.tabs, row.tab); row.tab != nil && idx >= 0 {
				a.selectTab(idx)
			} else {
				a.activateBuddy()
			}
			a.barDirty = true
			a.dirty = true
		} else if row.item != nil {
			if e := a.useLibrary(row.item); e != nil {
				a.alert(e.Error())
				return
			}
		} else if row.kind == "subsession" && !row.promoted {
			a.openManagedSub(row)
		} else if row.tab != nil {
			a.selectTab(slices.Index(a.tabs, row.tab))
			a.barDirty = true
			a.dirty = true
		} else if a.storage != nil && a.storage.ownedElsewhere(row.id) {
			if e := a.viewSession(row.id); e != nil {
				a.alert(e.Error())
				return
			}
		} else if e := a.openTab(row.id); e != nil {
			a.alert(e.Error())
			return
		}
	}
	s.focus = false
	a.syncPanelCursor()
	if s.width == a.total {
		a.togglePanel()
	}
}
func (a *app) panelKey(key string) bool {
	s := &a.side
	if !s.focus {
		return false
	}
	switch scroll := a.scrollKey([]byte(key)); {
	case isEsc([]byte(key)):
		key = "\x1b"
	case scroll == pageUp:
		key = "\x1b[5~"
	case scroll == pageDown:
		key = "\x1b[6~"
	}
	if s.moving != nil {
		switch key {
		case "\x1b":
			s.moving = nil
			s.rows = a.panelRows()
			if len(s.rows) > 0 {
				s.cursor = max(0, min(s.cursor, len(s.rows)-1))
			}
			a.barDirty = true
			a.dirty = true
		case "\x1b[5~", "\x1b[6~", "\x1b[5;1~", "\x1b[6;1~":
			if len(s.rows) == 0 {
				return true
			}
			step := 1
			if strings.HasPrefix(key, "\x1b[5") {
				step = -1
			}
			s.cursor = max(0, min(len(s.rows)-1, s.cursor+step*a.panelHeight()))
			s.top = max(0, min(max(0, len(s.rows)-a.panelHeight()), s.top+step*a.panelHeight()))
			a.barDirty = true
		case "\x1b[A", "\x1b[B":
			if len(s.rows) == 0 {
				return true
			}
			step := 1
			if key == "\x1b[A" {
				step = -1
			}
			s.cursor = max(0, min(len(s.rows)-1, s.cursor+step))
			a.barDirty = true
		case "\r", "\n":
			a.pickPanelAt(s.cursor, 0)
		}
		return true
	}
	switch key {
	case "v", "V":
		if s.view == viewLibrary || s.cursor < 0 || s.cursor >= len(s.rows) || !selectablePanelRow(s.rows[s.cursor]) || s.rows[s.cursor].buddy {
			return true
		}
		if err := a.viewSession(s.rows[s.cursor].id); err != nil {
			a.alert(err.Error())
			return true
		}
		s.focus = false
		if s.width == a.total {
			a.togglePanel()
		}
		a.barDirty = true
	case "\x1b":
		a.togglePanel()
	case "\x1b[D":
		if i := s.cursor; i >= 0 && i < len(s.rows) && s.view != viewLibrary && s.rows[i].hasChildren {
			row := s.rows[i]
			if !row.collapsed {
				a.toggleTreeCollapse(row.id, true)
				s.rows = a.panelRows()
				if s.cursor >= len(s.rows) {
					s.cursor = max(0, len(s.rows)-1)
				}
			} else if parent := a.panelRowIndex(row.parentID); parent >= 0 {
				s.cursor = parent
			}
			a.barDirty = true
			return true
		}
		a.showView(s.view - 1)
	case "\x1b[C":
		if i := s.cursor; i >= 0 && i < len(s.rows) && s.view != viewLibrary && s.rows[i].hasChildren {
			row := s.rows[i]
			if row.collapsed {
				a.toggleTreeCollapse(row.id, false)
				s.rows = a.panelRows()
			}
			a.barDirty = true
			return true
		}
		a.showView(s.view + 1)
	case "m", "M":
		if s.view == viewLibrary || s.cursor < 0 || s.cursor >= len(s.rows) || !selectablePanelRow(s.rows[s.cursor]) || s.rows[s.cursor].buddy || s.rows[s.cursor].id == "" {
			return true
		}
		row := s.rows[s.cursor]
		s.moving = &movePick{id: row.id, name: row.name, prevCursor: s.cursor}
		s.cursor = 0
		s.top = 0
		s.rows = a.movePanelRows()
		a.barDirty = true
		a.dirty = true
	case "p", "P":
		if s.view == viewLibrary || s.cursor < 0 || s.cursor >= len(s.rows) || !selectablePanelRow(s.rows[s.cursor]) || s.rows[s.cursor].buddy {
			return true
		}
		a.promotePanelRow(s.rows[s.cursor])
	case "\x1b[5~", "\x1b[6~", "\x1b[5;1~", "\x1b[6;1~":
		if len(s.rows) == 0 {
			return true
		}
		step := 1
		if strings.HasPrefix(key, "\x1b[5") {
			step = -1
		}
		target := max(0, min(len(s.rows)-1, s.cursor+step*a.panelHeight()))
		if !selectablePanelRow(s.rows[target]) {
			if j := a.nextSelectableRow(s.rows, target, step); j >= 0 {
				target = j
			} else if j := a.nextSelectableRow(s.rows, target, -step); j >= 0 {
				target = j
			}
		}
		s.cursor = max(0, min(len(s.rows)-1, target))
		s.top = max(0, min(max(0, len(s.rows)-a.panelHeight()), s.top+step*a.panelHeight()))
		a.barDirty = true
	case "\x1b[A", "\x1b[B":
		step := 1
		if key == "\x1b[A" {
			step = -1
		}
		for j := s.cursor + step; j >= 0 && j < len(s.rows); j += step {
			if selectablePanelRow(s.rows[j]) {
				s.cursor = j
				break
			}
		}
		a.barDirty = true
	case "\r", "\n":
		a.pickPanel(s.cursor)
	default:
		s.focus = false
		if s.width == a.total {
			a.togglePanel()
		}
		a.barDirty = true
		a.dirty = true
		return false
	}
	return true
}
func (a *app) panelMouse(p *pointer) bool {
	s := &a.side
	if s.held {
		if p.release {
			s.held = false
			return true
		}
		if p.code >= 32 && p.code < 64 {
			return true
		}
		s.held = false
	}
	if !s.open {
		return false
	}
	if a.onBar(p.y) {
		if !p.release && p.code == 0 {
			s.focus = false
		}
		return false
	}
	if p.x <= s.width && !a.clickBar && a.closeDown == nil && (a.sel == nil || !a.sel.dragging) {
		if p.release {
			return true
		}
		inner := a.panelInner()
		switch p.code {
		case 64, 65:
			s.focus = false
			if p.code == 64 {
				s.top = max(0, s.top-a.settings.scrolling.lines())
			} else {
				s.top = min(s.top+a.settings.scrolling.lines(), max(0, len(s.rows)-a.panelHeight()))
			}
			a.barDirty = true
		case 0:
			a.deselect()
			s.held = true
			if p.x > inner {
				return true
			}
			row := a.paneY(p.y)
			if row == 0 {
				switch {
				case p.x > inner-4:
					a.pickPanel(addTab)
				case p.x > inner-8:
					a.pickPanel(panelSort)
				default:
					a.pickPanel(toggleSidebar)
				}
			} else if row == 1 {
				a.showView(min(viewLibrary, (p.x-1)/max(1, inner/3)))
			} else if row == a.h-1 && a.h >= 4 && p.x > inner-ansi.StringWidth(local("设置 ", "Settings ")) {
				a.toggleSettings()
			} else if row >= 0 && row < len(s.hits) {
				a.pickPanelAt(s.hits[row], p.x)
			}
		}
		return true
	}
	if s.width == a.total {
		return true
	}
	if p.code == 0 && !p.release {
		s.focus = false
		a.barDirty = true
	}
	p.x = max(1, p.x-s.width)
	return false
}
