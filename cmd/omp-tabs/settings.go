package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Only UI preferences are live. Forwarding and administrator access are
// decided at startup, even when a second window edits the same file.
func (a *app) pollSettings(now time.Time) {
	if a.settingsFile == "" || now.Before(a.settingsCheck) {
		return
	}
	a.settingsCheck = now.Add(time.Second)
	stamp := fileStamp(a.settingsFile)
	if stamp == a.settingsStamp {
		return
	}
	a.reloadSettings(stamp)
}

func (a *app) reloadSettings(stamp string) {
	s, issues := loadSettings(a.settingsFile)
	a.settingsStamp = stamp
	if len(issues) > 0 {
		a.alert("omp-tabs.yml: " + issues[0].Error())
		return
	}
	prev := a.settings
	oldRows := a.barRows()
	a.settings, a.keys = s, s.keys
	a.dirty, a.barDirty = true, true
	heightChanged := prev.appearance.TabBarHeight > 0 && s.appearance.TabBarHeight != prev.appearance.TabBarHeight
	widthChanged := prev.appearance.TabWidth != "" && s.appearance.TabWidth != prev.appearance.TabWidth
	if heightChanged {
		if a.fullH <= 0 {
			a.fullH = a.h + oldRows
		}
		a.fit(a.total, a.fullH-a.barRows())
	} else if a.side.open && prev.sidebar != s.sidebar {
		a.fit(a.total, a.h)
	}
	if widthChanged && !heightChanged {
		a.barDirty = true
		a.hits = nil
	}
	if prev.sameLook(s) {
		return
	}
	data := s.look()
	for _, t := range a.tabs {
		if t.dormant || t.channel == "" {
			continue
		}
		path := t.channel + ".look"
		tmp := path + ".tmp"
		err := os.WriteFile(tmp, data, 0600)
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			a.alert(err.Error())
		}
	}
}

// sameLook reports whether only settings sent to the extension's .look file
// differ. The launcher-only tab bar preferences skip that broadcast.
func (s settings) sameLook(other settings) bool {
	a, b := s.appearance, other.appearance
	return a.Motion == b.Motion &&
		a.LiveGroup == b.LiveGroup &&
		a.OutputPreview == b.OutputPreview &&
		a.HighlightFailures == b.HighlightFailures &&
		a.DetailRows == b.DetailRows &&
		s.nativeHint() == other.nativeHint() &&
		s.sound.after == other.sound.after
}

type settingsPage struct {
	group, index, top int
	capture           bool
	message           string
	testID            string
	dict              *voiceDictEditor
	cacheEditor       *voiceCacheEditor
	mcpItems          []mcpServerItem
	mcpErr            string
}

func (a *app) closeSettings() {
	if a.page != nil {
		a.voiceCloseOverlays()
		a.page = nil
		a.dirty = true
	}
}

func (a *app) toggleSettings() {
	a.closeFind()
	if a.page != nil {
		a.closeSettings()
		return
	}
	if a.activePrompt() != nil || a.pasting {
		return
	}
	// Settings covers the active tab. A capture owned by another tab keeps
	// running and stays bound there.
	if a.voice.origin == a.active {
		if a.voiceActive() {
			a.voiceCancel()
		} else if a.voiceErrorShown() {
			a.voiceDismissError()
		}
	}
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	a.deselect()
	a.foldDown = nil
	a.side.focus = false
	if a.active != nil {
		a.active.subs.closeView()
	}
	a.page = &settingsPage{}
	a.dirty, a.barDirty = true, true
	a.settingsCheck = time.Time{}
	a.pollSettings(time.Now())
}

type preference struct {
	section, name, label, help, value string
	options                           []string
	low, high                         int
	unit, special                     string
	action                            int
	kind                              string // "", "keys", "keycap", "action", "check" or "info"
	checked                           bool
}

func (a *app) preferences() []preference {
	s := a.settings
	var rows []preference
	number := func(section, name, label, help string, v, low, high int, unit, special string) {
		value := strconv.Itoa(v)
		if v < low {
			value = special
		}
		rows = append(rows, preference{section: section, name: name, label: label, help: help, value: value, low: low, high: high, unit: unit, special: special})
	}
	choice := func(section, name, label, help, value string, options ...string) {
		rows = append(rows, preference{section: section, name: name, label: label, help: help, value: value, options: options})
	}
	onOff := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	lines := local(" 行", " lines")
	switch a.page.group {
	case 0:
		number("scroll", "wheel", local("对话滚轮", "Conversation wheel"), local("滚轮每格移动的行数，侧边栏和拖选也用这个值。", "Rows per wheel tick in chat, the sidebar and selections."), s.scrolling.lines(), 1, 20, lines, "")
		number("scroll", "detail", local("详情滚轮", "Detail wheel"), local("调到关闭，滚轮就只滚动对话。仍可点击箭头翻页。", "Off sends the wheel to chat. Page buttons still work."), s.scrolling.detailLines(), 1, 20, lines, "off")
		page := "full"
		if s.scrolling.half {
			page = "half"
		}
		choice("scroll", "page", local("对话翻页", "Chat page size"), local("用翻页键浏览对话历史时每次移动的距离。", "How far page keys move through conversation history."), page, "full", "half")
		number("appearance", "detailRows", local("详情每页行数", "Detail page size"), local("自动跟随窗口高度。命令摘要不占输出行数。", "Auto follows window height. The command summary stays above the output."), s.appearance.DetailRows, 3, 40, lines, "auto")
		number("appearance", "sidebarWidth", local("侧边栏宽度", "Sidebar width"), local("自动约为窗口的四分之一。窄窗口中侧边栏占满屏幕。", "Auto uses about a quarter of the window. Narrow windows use full screen."), s.sidebar, 20, 80, local(" 列", " cols"), "auto")
		number("appearance", "tabBarHeight", local("顶栏行数", "Tab bar rows"), local("1 行最紧凑；2、3 行加高以显示活动标签底条。矮窗口会自动回退到 1 行。", "One row is most compact; 2 or 3 rows add an active underline rule. Short windows fall back to one row."), s.appearance.TabBarHeight, 1, 3, lines, "")
		choice("appearance", "tabWidth", local("标签宽度", "Tab width"), local("宽裕时标签的舒适宽度：紧凑贴合标题，标准至少 24 列，宽松至少 30 列。", "Comfortable width when space allows: compact hugs titles, normal starts at 24 cells, wide at 30."), s.appearance.TabWidth, "compact", "normal", "wide")
	case 1:
		choice("appearance", "motion", local("动效", "Motion"), local("控制状态点、工作指示和流光。OMP 的减少动效设置优先。", "Animate status dots and highlights. OMP reduced motion takes priority."), s.appearance.Motion, "off", "subtle", "full")
		choice("appearance", "liveGroup", local("最新命令组", "Latest group"), local("新命令组是否自动展开。手动展开的详情保留。", "Open new groups automatically or keep them collapsed."), s.appearance.LiveGroup, "auto", "collapsed")
		number("appearance", "outputPreview", local("输出预览", "Output preview"), local("设为 0 隐藏预览，仍可展开查看输出。", "Set to 0 to hide previews. Details are still available."), s.appearance.OutputPreview, 0, 8, lines, "")
		choice("appearance", "highlightFailures", local("高亮报错行", "Highlight errors"), local("关闭后仍保留失败标记和红色竖线。", "Failure markers and red rails stay visible."), onOff(s.appearance.HighlightFailures), "off", "on")
		hint := local("任务完成、失败或需要回答时播放提示音。", "Play a sound on completion, failure or a question.")
		if !chimesEnabled() {
			hint = local("环境变量已禁用提示音，重新启动前保持静音。", "Sound disabled by environment. Changes take effect after restart.")
		}
		choice("sound", "chimes", local("提示音", "Chimes"), hint, onOff(!s.sound.off), "off", "on")
		number("sound", "after", local("提示音等待时间", "Chime delay"), local("短于此时间的对话回合静音。0 秒表示不限时长。", "Mute turns shorter than this. Zero allows turns of any length."), s.sound.after, 0, 600, local(" 秒", " s"), "")
	case settingsVoiceGroup:
		rows = a.voicePreferences(onOff)
	case settingsMcpGroup:
		rows = a.mcpPreferences()
	case settingsShortcutGroup:
		labels := map[int]string{
			addTab: local("新建标签", "New tab"), closeActive: local("关闭标签", "Close tab"), recentTab: local("最近标签", "Recent tab"),
			reopenTabAction: local("恢复关闭的标签", "Reopen closed tab"), switcherAction: local("快速切换面板", "Quick switcher"),
			pinTabAction: local("固定/取消固定标签", "Pin/unpin tab"), renameTabAction: local("重命名标签", "Rename tab"),
			moveTabLeftAction: local("标签左移", "Move tab left"), moveTabRightAction: local("标签右移", "Move tab right"),
			prevTab: local("上一个标签", "Previous tab"), nextTab: local("下一个标签", "Next tab"),
			prevCard: local("上一张卡片", "Previous card"), nextCard: local("下一张卡片", "Next card"), toggleSidebar: local("侧边栏", "Sidebar"),
			globalDetails: local("全局工具详情", "Global tool details"),
			pageUp:        local("向上翻页", "Page up"), pageDown: local("向下翻页", "Page down"), toBottom: local("回到底部", "Jump to bottom"), openSettings: local("设置页", "Settings"),
			findAction: local("搜索历史", "Find in history"),
		}
		for _, k := range keyActions {
			names := a.shortcuts().names(k.action)
			rows = append(rows, preference{section: "keys", kind: "keys", name: k.name, label: labels[k.action], value: strings.Join(names, " · "), action: k.action, help: local("Enter 改第一个键，保留其他绑定。Del 清空这项。", "Enter replaces the first shortcut. Del clears all bindings for this action.")})
			if k.action == addTab {
				rows = append(rows, preference{
					section: "keys", name: "imeEnter",
					label: local("输入法回车保护", "IME Enter guard"),
					help: local(
						"智能档只把输入法/文本流带来的回车当换行，普通物理回车零延迟直达；严格档还会拦紧随文本或中文输入后 80 毫秒内的回车，说完立刻按的第一下可能只是换行，需再按一下。",
						"Smart treats Enter from IMEs and text streams as a line break while physical Enter passes straight through. Strict also guards Enter right after text or within 80 ms after non-ASCII input; the first press may only add a line, so press again.",
					),
					value:   cmp.Or(s.imeEnter, "smart"),
					options: []string{"off", "smart", "strict"},
				})
			}
		}
	}
	return rows
}

func (r preference) display() string {
	if r.section == "keys" && r.kind == "keys" {
		return cmp.Or(r.value, local("未绑定", "Unbound"))
	}
	if r.kind == "info" || r.kind == "action" || r.kind == "keycap" {
		return r.value
	}
	if len(r.options) == 0 && r.value != r.special {
		return r.value + r.unit
	}
	if r.name == "page" && r.value == "full" {
		return local("整页", "Full page")
	}
	if r.section == "voice" {
		switch r.name {
		case "trigger":
			return map[string]string{
				"both": local("短按切换 + 长按说话", "Short press toggles + hold to talk"),
				"tap":  local("仅短按切换", "Short press toggles"),
				"hold": local("仅按住说话", "Hold to talk"),
			}[r.value]
		case "model":
			return voiceModelLabel(r.value)
		case "language":
			return map[string]string{
				"zh":   local("中文", "Chinese"),
				"auto": local("自动检测", "Auto detect"),
				"en":   local("英文", "English"),
			}[r.value]
		}
	}
	return map[string]string{
		"on": local("开启", "On"), "off": local("关闭", "Off"), "auto": local("自动", "Auto"), "half": local("半页", "Half page"), "collapsed": local("折叠", "Collapsed"), "subtle": local("轻微", "Subtle"), "full": local("完整", "Full"),
		"compact": local("紧凑", "Compact"), "normal": local("标准", "Normal"), "wide": local("宽松", "Wide"),
		"smart": local("智能", "Smart"), "strict": local("严格", "Strict"),
	}[r.value]
}

func (r preference) step(delta int) string {
	if n := len(r.options); n > 0 {
		return r.options[(slices.Index(r.options, r.value)+delta+n)%n]
	}
	v, _ := strconv.Atoi(r.value)
	if r.value == r.special {
		v = r.low - 1
	}
	if r.special != "" && v+delta < r.low {
		return r.special
	}
	return strconv.Itoa(min(r.high, max(r.low, v+delta)))
}

func (a *app) adjustPreference(r preference, decrease bool) {
	step := 1
	if decrease {
		step = -1
	}
	if value := r.step(step); value != r.value {
		a.changePreference(r, value)
	}
}

func (a *app) changePreference(r preference, value string) {
	p := a.page
	p.capture = false
	if err := saveSetting(a.settingsFile, r.section, r.name, value); err != nil {
		p.message = clean(err.Error())
		return
	}
	a.reloadSettings(fileStamp(a.settingsFile))
	p.message = ""
	if r.section == "voice" && r.name == "model" {
		a.voiceRequestStatus()
	}
}

func (a *app) bindPreference(r preference, c chord) {
	p := a.page
	if _, err := parseChord(c.String()); err != nil {
		p.message = clean(err.Error())
		return
	}
	if a.settings.voice.Enabled && c == a.settings.voice.chord() {
		p.message = fmt.Sprintf(local("%s 是语音输入快捷键，先在语音页修改它", "%s is the voice input shortcut. Change it on the Voice tab first."), c)
		return
	}
	if action, ok := a.shortcuts().actions[c]; ok && action != r.action {
		p.message = fmt.Sprintf(local("%s 已被占用，换一个快捷键", "%s is already bound. Try another shortcut."), c)
		return
	}
	names := a.shortcuts().names(r.action)
	if len(names) > 0 {
		names = names[1:]
	}
	names = slices.DeleteFunc(names, func(s string) bool { return s == c.String() })
	data, _ := json.Marshal(append([]string{c.String()}, names...))
	a.changePreference(r, string(data))
}

func (a *app) settingsKey(k press) bool {
	p := a.page
	if p == nil {
		return false
	}
	if p.cacheEditor != nil {
		return a.voiceCacheKey(k)
	}
	if p.dict != nil {
		return a.voiceDictKey(k)
	}
	if p.testID != "" {
		return a.voiceTestKey(k)
	}
	c, action, bound := a.shortcuts().lookup(k.seq)
	if a.pasting || c.key == 0 {
		return true
	}
	a.dirty = true
	rows := a.preferences()
	if len(rows) == 0 {
		return true
	}
	p.index = max(0, min(p.index, len(rows)-1))
	r := rows[p.index]
	p.message = ""
	switch {
	case isEsc(k.seq):
		if p.capture {
			p.capture = false
		} else {
			a.closeSettings()
		}
	case !p.capture && bound && action == openSettings:
		a.closeSettings()
	case a.w < 32 || a.h < 6:
		// No edits while the values are hidden.
		return true
	case p.capture:
		if r.kind == "keycap" {
			a.bindVoiceKey(c)
		} else {
			a.bindPreference(r, c)
		}
	case c.key == keyTab && c.mods&^shiftMod == 0:
		step := 1
		if c.mods == shiftMod {
			step = -1
		}
		group := (p.group + step + len(settingsGroups)) % len(settingsGroups)
		*p = settingsPage{group: group}
		if group == settingsVoiceGroup {
			a.voiceRequestStatus()
		}
		if group == settingsMcpGroup {
			a.refreshProjectMcp()
		}
	case c.mods != 0:
		return true
	case c.key == keyUp:
		p.index = (p.index + len(rows) - 1) % len(rows)
	case c.key == keyDown:
		p.index = (p.index + 1) % len(rows)
	case c.key == keyHome:
		p.index = 0
	case c.key == keyEnd:
		p.index = len(rows) - 1
	case c.key == keyBackspace:
		if p.group == settingsMcpGroup {
			a.resetProjectMcp()
		} else if r.kind == "" || r.kind == "keycap" || r.kind == "keys" {
			a.changePreference(r, "")
		}
	case r.kind == "keys":
		if c.key == keyEnter {
			p.capture = true
		}
		if c.key == keyDelete {
			a.changePreference(r, "[]")
		}
	case r.kind == "keycap":
		if c.key == keyEnter || c.key == keySpace {
			p.capture = true
		}
	case r.kind == "action":
		if c.key == keyEnter || c.key == keySpace {
			a.voiceAction(r.name)
		}
	case r.kind == "check":
		if c.key == keyEnter || c.key == keySpace || c.key == keyLeft || c.key == keyRight {
			a.toggleProjectMcp(r.name)
		}
	case r.kind == "info":
	case c.key == keyLeft, c.key == keyRight, c.key == keyEnter, c.key == keySpace:
		a.adjustPreference(r, c.key == keyLeft)
	}
	return true
}

var settingsGroups = []string{local("滚动与布局", "Scrolling"), local("显示与声音", "Display & sound"), local("语音输入", "Voice"), local("快捷键", "Shortcuts"), local("项目 MCP", "Project MCP")}

func (a *app) settingsLayout() (left, width, top, height int) {
	width = min(78, a.w)
	left = (a.w - width) / 2
	top = 3
	if a.h < 12 {
		top = 2
	}
	height = max(1, a.h-top-3)
	return
}

func (a *app) settingsRows() []string {
	p := a.page
	if p == nil {
		return nil
	}
	if p.cacheEditor != nil {
		return a.voiceCacheRows()
	}
	if p.dict != nil {
		return a.voiceDictRows()
	}
	if p.testID != "" {
		return a.voiceTestRows()
	}
	lines := make([]string, a.h)
	left, w, top, h := a.settingsLayout()
	put := func(y int, s string) {
		if y >= 0 && y < a.h {
			lines[y] = strings.Repeat(" ", left) + cut(s, w) + reset
		}
	}
	if w < 32 || a.h < 6 {
		put(0, accent+local("设置 · Esc 返回", "Settings · Esc"))
		put(1, muted+local("请放大窗口", "Enlarge window"))
		return lines
	}
	put(0, pale+"\x1b[1m"+fillLine(" OMP Tabs  /  "+local("设置", "Settings"), w-8)+reset+muted+"Esc  ×")
	var tabs string
	for i, name := range settingsGroups {
		style := muted
		if i == p.group {
			style = selectedBG + accent
		}
		tabs += style + fillLine(" "+name, (i+1)*w/len(settingsGroups)-i*w/len(settingsGroups)) + reset
	}
	put(1, tabs)
	rows := a.preferences()
	if len(rows) == 0 {
		return lines
	}
	p.index = max(0, min(p.index, len(rows)-1))
	p.top = min(p.top, p.index, max(0, len(rows)-h))
	p.top = max(p.top, p.index-h+1)
	p.top = max(0, p.top)
	for i := p.top; i < min(len(rows), p.top+h); i++ {
		r := rows[i]
		style, fg, mark := panelBG, muted, "  "
		if i == p.index {
			style, fg, mark = selectedBG, accent, "› "
		}
		value := r.display()
		valueStyle := fg
		switch r.kind {
		case "keys", "keycap":
			if i == p.index && p.capture {
				if r.kind == "keycap" {
					value = local("按下语音快捷键…", "Press voice shortcut…")
				} else {
					value = local("按下新快捷键…", "Press shortcut…")
				}
			}
		case "action":
			valueStyle = accent
		case "check":
			box := muted + "☐ "
			labelStyle := muted
			if r.checked {
				box = subGreen + "☑ "
				labelStyle = pale
				valueStyle = subGreen
			} else {
				valueStyle = muted
			}
			value = cut(value, w/2+2)
			labelW := max(0, w-ansi.StringWidth(value)-6)
			put(top+i-p.top, style+fg+mark+box+labelStyle+fillLine(clean(r.label), labelW)+valueStyle+value+"  ")
			continue
		case "info":
		default:
			value = "‹  " + value + "  ›"
		}
		value = cut(value, w/2+2)
		put(top+i-p.top, style+fg+mark+pale+fillLine(clean(r.label), w-ansi.StringWidth(value)-4)+valueStyle+value+"  ")
	}
	bottom := min(top+len(rows)+1, a.h-3)
	help := rows[p.index].help
	if p.capture {
		if rows[p.index].kind == "keycap" {
			help = local("按下语音快捷键（需 Alt、Ctrl 或 Super），Esc 取消。", "Press a voice shortcut with Alt, Ctrl or Super. Esc cancels.")
		} else {
			help = local("按下新快捷键，Esc 取消。", "Press a shortcut or Esc to cancel.")
		}
	}
	if p.message != "" {
		put(bottom, "\x1b[33m "+clean(p.message))
	} else {
		put(bottom, muted+" "+help)
	}
	keys := local(" Tab 分组   ↑↓ 选择   ←→ 调整   Backspace 恢复默认", " Tab Group   ↑↓ Select   ←→ Change   Backspace Reset")
	if p.group == settingsShortcutGroup {
		keys = local(" Tab 分组   ↑↓ 选择   Enter 改键   Backspace 恢复默认", " Tab Group   ↑↓ Select   Enter Bind   Backspace Reset")
	}
	if p.group == settingsVoiceGroup {
		keys = local(" Tab 分组   ↑↓ 选择   ←→ 调整   Enter 操作", " Tab Group   ↑↓ Select   ←→ Change   Enter Open")
	}
	if p.group == settingsMcpGroup {
		keys = local(" Tab 分组   ↑↓ 选择   Space/Enter 开关   Backspace 全部启用", " Tab Group   ↑↓ Select   Space/Enter Toggle   Backspace Enable all")
	}
	if ansi.StringWidth(keys) > w {
		keys = local(" Tab 分组  ↑↓ 选择  ←→ 调整", " Tab Group  ↑↓ Move  ←→ Edit")
		if p.group == settingsShortcutGroup {
			keys = local(" Tab 分组  Enter 改键  Del 清空", " Tab Group  Enter Bind  Del Clear")
		}
		if p.group == settingsVoiceGroup {
			keys = local(" Tab 分组  ↑↓ 选择  Enter 操作", " Tab Group  ↑↓ Select  Enter Open")
		}
		if p.group == settingsMcpGroup {
			keys = local(" Tab 分组  Space 开关  Backspace 全开", " Tab Group  Space Toggle  Backspace All")
		}
	}
	savePath := a.settingsFile
	if p.group == settingsMcpGroup {
		savePath = projectConfigPath(a.cwd)
	}
	put(bottom+1, accent+keys)
	put(bottom+2, muted+local(" 自动保存 · ", " Auto-save · ")+clean(savePath))
	return lines
}

func (a *app) settingsMouse(m pointer) bool {
	p := a.page
	if p == nil || a.onBar(m.y) || a.clickBar {
		return false
	}
	if m.release {
		return true
	}
	left, w, top, h := a.settingsLayout()
	x, y := m.x-1-left, a.paneY(m.y)
	if m.code == 0 && y == 0 && x >= w-8 && x < w {
		a.closeSettings()
		return true
	}
	if w < 32 || a.h < 6 {
		return true
	}
	if p.dict != nil || p.testID != "" || p.cacheEditor != nil {
		return true
	}
	if p.capture {
		return true
	}
	rows := a.preferences()
	if len(rows) == 0 {
		return true
	}
	a.dirty = true
	p.message = ""
	switch {
	case m.code == 64:
		p.index = max(0, p.index-1)
	case m.code == 65:
		p.index = min(len(rows)-1, p.index+1)
	case m.code != 0 || x < 0 || x >= w:
		return true
	case y == 1:
		group := max(0, min(len(settingsGroups)-1, x*len(settingsGroups)/w))
		*p = settingsPage{group: group}
		if group == settingsVoiceGroup {
			a.voiceRequestStatus()
		}
		if group == settingsMcpGroup {
			a.refreshProjectMcp()
		}
	case y >= top && y < top+h && p.top+y-top < len(rows):
		p.index = p.top + y - top
		r := rows[p.index]
		if r.kind == "keys" || r.kind == "keycap" {
			p.capture = true
			break
		}
		if r.kind == "action" {
			a.voiceAction(r.name)
			break
		}
		if r.kind == "check" {
			a.toggleProjectMcp(r.name)
			break
		}
		if r.kind == "info" {
			break
		}
		start := w - 8 - ansi.StringWidth(r.display())
		if x >= start {
			a.adjustPreference(r, x < start+3)
		}
	}
	return true
}
