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
const panelBG = "\x1b[48;2;28;28;31m"
const selectedBG = "\x1b[48;2;49;53;62m"

type historyEntry struct {
	ID       string
	Title    string
	Modified int64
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
}
type panelItem struct {
	name, icon, color, id string
	tab                   *tab
	item                  *libraryItem
	section, note         bool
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
	if !s.open && a.total < 82 && a.active != nil {
		a.active.subs.closeView()
	}
	s.open = !s.open
	s.focus = s.open
	s.cursor = a.current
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
func (a *app) pollPanel() {
	a.pollSubsessions()
	a.pollVoices()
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
		return
	}
	for _, entry := range entries {
		suffix := filepath.Ext(entry.Name())
		if suffix != ".id" && suffix != ".toggle" && suffix != ".history" && suffix != ".activity" && suffix != ".library" && suffix != ".role" && suffix != ".query" {
			continue
		}
		path := filepath.Join(a.controlDir, entry.Name())
		var t *tab
		for _, candidate := range a.tabs {
			if path == candidate.channel+suffix {
				t = candidate
				break
			}
		}
		if t == nil {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil || os.Remove(path) != nil {
			continue
		}
		switch suffix {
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
			}
		case ".library":
			if t == a.active {
				a.readLibrary(b)
			}
		case ".role":
			if role := clean(string(b)); (role == "" || validRoleName(role)) && role != t.role {
				t.role = role
				a.barDirty = true
			}
		case ".toggle":
			if t != a.active {
				break
			}
			switch string(b) {
			case "toggle":
				a.togglePanel()
			case "settings":
				a.toggleSettings()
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
		}
	}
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

func (a *app) panelRows() []panelItem {
	if a.side.view == viewLibrary {
		return a.libraryRows()
	}
	var rows []panelItem
	seen := make(map[string]bool, len(a.tabs))
	for i, t := range a.tabs {
		seen[t.id] = true
		name := t.name
		if name == "" {
			name = t.caption
		}
		if name == "" {
			name = local("新会话", "New session") + fmt.Sprintf(" %d", i+1)
		}
		if t.role != "" {
			name = t.role + " · " + name
		}
		icon, color := "·", muted
		switch {
		case t.waiting, t.asking:
			icon, color = "!", "\x1b[38;2;252;193;98m"
		case t.busy:
			icon, color = "◉", accent
		case t.unread:
			icon, color = "●", accent
		case t == a.active:
			icon, color = "›", accent
		case t.dormant:
			icon = "○"
		}
		rows = append(rows, panelItem{name: name, icon: icon, color: color, id: t.id, tab: t})
	}
	history := len(rows)
	// The picker also lists most of the open tabs. Count each session once,
	// including new tabs that have not yet been written to OMP's journal.
	a.side.totalSessions = len(seen)
	for _, e := range a.side.history {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		a.side.totalSessions++
		if a.side.view == viewOpen {
			continue
		}
		if len(rows) == history {
			rows = append(rows, panelItem{name: local("历史会话", "History"), section: true})
		}
		name := e.Title
		if name == "" {
			name = local("未命名", "Untitled") + "  " + time.UnixMilli(e.Modified).Format("01-02 15:04")
		}
		icon := " "
		if owner, ok := a.side.owners[e.ID]; ok {
			icon = "◌"
			name = fmt.Sprintf(local("只读 %s·%d  %s", "View %s·%d  %s"), owner.Window, owner.Tab, name)
		}
		rows = append(rows, panelItem{name: name, icon: icon, color: muted, id: e.ID})
	}
	return rows
}

func (a *app) panelHeight() int { return max(1, a.h-3) }

// showView switches between all sessions, open tabs and the library.
func (a *app) showView(view int) {
	s := &a.side
	s.view = max(viewAll, min(viewLibrary, view))
	s.focus = true
	s.cursor = a.current
	if s.view == viewLibrary {
		s.cursor = 0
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
	n := s.width / 3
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
		chip(local("已打开", "Open"), fmt.Sprint(len(a.tabs)), n, s.view == viewOpen) +
		chip(local("提示词", "Prompts"), lib, s.width-2*n, s.view == viewLibrary)
}
func fillLine(text string, w int) string {
	text = cut(text, max(0, w))
	return text + strings.Repeat(" ", max(0, w-ansi.StringWidth(text)))
}
func (a *app) paintPanel(out *strings.Builder) {
	s := &a.side
	w := s.width
	if w <= 0 || a.h < 2 {
		return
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
	for y := range a.h {
		s.hits[y] = ignore
		var line string
		switch {
		case y == 0:
			order := "↕"
			if s.alpha {
				order = "A"
			}
			line = highlight + pale + "\x1b[1m " + fillLine(cut(clean(a.folder), w-11)+" ▾", w-9) + reset + highlight + muted + " " + order + "  " + pale + " +  "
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
				if s.focus && !s.loading && !s.failed {
					hint = local("↑↓ 选择  Enter 打开  V 只读", "↑↓ Move  Enter Open  V View")
				}
			}
			button := local("设置 ", "Settings ")
			line = panelBG + muted + fillLine(" "+hint, w-ansi.StringWidth(button)-1) + " " + pale + button
			s.hits[y] = panelRefresh
		default:
			i := s.top + y - 2
			line = panelBG + strings.Repeat(" ", w)
			if i >= len(s.rows) {
				break
			}
			row := s.rows[i]
			if row.note {
				line = panelBG + muted + fillLine("  "+row.name, w)
				break
			}
			if row.section {
				line = panelBG + muted + fillLine(" ─ "+row.name+" ", w)
				break
			}
			s.hits[y] = i
			style, fg := panelBG, "\x1b[38;2;210;211;216m"
			if row.tab == a.active {
				style = selectedBG
				fg = pale + "\x1b[1m"
			}
			if s.focus && i == s.cursor {
				style = "\x1b[48;2;45;65;85m"
				fg = pale
			}
			badge := ""
			if row.tab != nil && w >= 20 {
				badge = fmt.Sprintf("  #%d", i+1)
			}
			line = style + row.color + " " + row.icon + " " + fg + fillLine(row.name, w-4-len(badge)) + reset + style + muted + badge + " "
		}
		if line != s.frames[y] {
			fmt.Fprintf(out, "\x1b[%d;1H%s%s%s", y+2, reset, line, reset)
			s.frames[y] = line
		}
	}
}
func (a *app) pickPanel(i int) {
	s := &a.side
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
		if i < 0 || i >= len(s.rows) || s.rows[i].section {
			return
		}
		row := s.rows[i]
		if row.item != nil {
			if e := a.useLibrary(row.item); e != nil {
				a.alert(e.Error())
				return
			}
		} else if row.tab != nil {
			a.selectTab(slices.Index(a.tabs, row.tab))
		} else if a.storage.ownedElsewhere(row.id) {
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
	s.top = min(s.top, a.current)
	if a.current >= s.top+a.panelHeight() {
		s.top = max(0, a.current-a.panelHeight()+1)
	}
	if s.width == a.total {
		a.togglePanel()
	}
}
func (a *app) panelKey(key string) bool {
	s := &a.side
	if !s.focus && s.width != a.total {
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
	switch key {
	case "v", "V":
		if s.view == viewLibrary || s.cursor < 0 || s.cursor >= len(s.rows) || s.rows[s.cursor].section {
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
		a.showView(s.view - 1)
	case "\x1b[C":
		a.showView(s.view + 1)
	case "\x1b[5~", "\x1b[6~", "\x1b[5;1~", "\x1b[6;1~":
		if len(s.rows) == 0 {
			return true
		}
		step := 1
		if strings.HasPrefix(key, "\x1b[5") {
			step = -1
		}
		target := max(0, min(len(s.rows)-1, s.cursor+step*a.panelHeight()))
		if s.rows[target].section {
			target += step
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
			if !s.rows[j].section {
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
	if p.y <= 1 {
		if !p.release && p.code == 0 {
			s.focus = false
		}
		return false
	}
	if p.x <= s.width && !a.clickBar && a.closeDown == nil && (a.sel == nil || !a.sel.dragging) {
		if p.release {
			return true
		}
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
			if p.y == 2 {
				switch {
				case p.x > s.width-4:
					a.pickPanel(addTab)
				case p.x > s.width-8:
					a.pickPanel(panelSort)
				default:
					a.pickPanel(toggleSidebar)
				}
			} else if p.y == 3 {
				a.showView(min(viewLibrary, (p.x-1)/max(1, s.width/3)))
			} else if p.y == a.h+1 && a.h >= 4 && p.x >= s.width-ansi.StringWidth(local("设置 ", "Settings ")) {
				a.toggleSettings()
			} else if p.y-2 < len(s.hits) {
				a.pickPanel(s.hits[p.y-2])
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
