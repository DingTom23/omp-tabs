package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"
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
	a.invalidateBarLayout()
	a.dirty, a.barDirty = true, true
	heightChanged := prev.appearance.TabBarHeight > 0 && s.appearance.TabBarHeight != prev.appearance.TabBarHeight
	widthChanged := prev.appearance.TabWidth != "" && s.appearance.TabWidth != prev.appearance.TabWidth
	wrapChanged := prev.appearance.tabWrapMode() != s.appearance.tabWrapMode()
	scrollBarChanged := prev.scrolling.barMode() != s.scrolling.barMode()
	barHeightChanged := heightChanged || oldRows != a.barRows()
	if barHeightChanged {
		if a.fullH <= 0 {
			a.fullH = a.h + oldRows
		}
		a.fit(a.total, a.fullH-a.barRows())
	} else if (a.side.open && prev.sidebar != s.sidebar) || (scrollBarChanged && a.total > 0) {
		a.fit(a.total, a.h)
	}
	if (widthChanged || wrapChanged) && !barHeightChanged {
		a.barDirty = true
		a.clearBarHits()
	}
	a.applyActiveTheme()
	if prev.sameLook(s) {
		return
	}
	a.broadcastLook("")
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
		a.DetailStyle == b.DetailStyle &&
		a.DetailLineNumbers == b.DetailLineNumbers &&
		a.AccentOverride == b.AccentOverride &&
		a.StatusEffort == b.StatusEffort &&
		s.nativeHint() == other.nativeHint() &&
		s.sound.after == other.sound.after &&
		s.queueMode() == other.queueMode() &&
		s.triggers == other.triggers
}

type themePickerState struct {
	target string // "dark" or "light"
	query  string
	index  int
	top    int
}

type settingsPage struct {
	group, sub, index, top int
	capture                bool
	message                string
	mcpItems               []mcpServerItem
	mcpErr                 string
	themePicker            *themePickerState
}

func (a *app) closeSettings() {
	if a.page != nil {
		a.page = nil
		a.dirty = true
	}
}

func (a *app) toggleSettings() {
	a.closeFind()
	a.closeModelPicker()
	if a.page != nil {
		a.closeSettings()
		return
	}
	if a.activePrompt() != nil || a.pasting {
		return
	}
	a.closeOverlays()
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
	a.cancelThemeLoad()
	a.ompCfg = readOmpConfig(ompAgentDir())
	a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
	a.settingsCheck = time.Time{}
	a.pollSettings(time.Now())
}

type preference struct {
	section, name, label, help, value string
	options                           []string
	low, high                         int
	unit, special                     string
	action                            int
	kind                              string // "", "keys", "check" or "info"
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
		choice("appearance", "tabWrap", local("多行标签", "Multi-row tabs"), local("标签挤到低于可读宽度或溢出时自动折成最多 2 层（顶栏与设置页同步）；关闭后始终保持单行。", "Automatically wrap tabs into up to 2 rows when below readable width or overflowing (top bar and settings); Off keeps one row."), s.appearance.tabWrapMode(), "off", "auto")
		choice("scroll", "bar", local("右侧滚动条", "Right scrollbar"), local("Codex 风格对话进度条：点击轨道跳转、拖动滑块翻历史。自动：滚离底部时显示；开启：有历史时始终显示。", "Codex-style transcript scrollbar: click the track to jump and drag the thumb. Auto shows it when scrolled up; On always shows it when history overflows."), s.scrolling.barMode(), "off", "auto", "on")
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
	case settingsPersonalizeGroup:
		if a.ompCfg.ThemeDark == "" {
			a.cancelThemeLoad()
			a.ompCfg = readOmpConfig(ompAgentDir())
			if len(a.themes) == 0 {
				a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
			}
		}
		if a.page.sub == settingsPersonalizeLayoutSub {
			presetOpts := make([]string, 0, len(ompLayoutPresets))
			for _, pr := range ompLayoutPresets {
				presetOpts = append(presetOpts, pr.ID)
			}
			curPreset := detectLayoutPreset(a.ompCfg)
			if curPreset == "custom" {
				presetOpts = append(presetOpts, "custom")
			}
			choice("omp-layout", "preset", local("布局预设", "Layout preset"),
				local("一键切换 Claude Code 极简风、模型放左边、OMP 经典 Powerline 或极简专注。", "One-key switch between Claude Code, Model-left, OMP Powerline, Minimal focus, or Full telemetry."),
				curPreset, presetOpts...)
			curShape := cmp.Or(a.ompCfg.ComposerShape, "box")
			shapeOpts := append([]string(nil), composerShapeOptions...)
			if !slices.Contains(shapeOpts, curShape) {
				shapeOpts = append(shapeOpts, curShape)
			}
			choice("omp-composer", "shape", local("输入框形态", "Composer shape"),
				local("claude 为 Claude Code 横线风格；box 为圆角框；borderless 为无边框。", "claude uses Claude Code horizontal rules; box uses rounded borders; borderless has none."),
				curShape, shapeOpts...)
			curSep := cmp.Or(a.ompCfg.StatusLine.Separator, "powerline")
			sepOpts := append([]string(nil), statusSeparatorOptions...)
			if !slices.Contains(sepOpts, curSep) {
				sepOpts = append(sepOpts, curSep)
			}
			choice("omp-status", "separator", local("状态栏分隔符", "Status separator"),
				local("状态栏分段之间的分隔样式；claude 形态使用简洁点号或空格。", "Separator between status line segments; Claude shape uses minimal dots or spaces."),
				curSep, sepOpts...)
			showProv := a.ompCfg.StatusLine.ShowProvider == nil || *a.ompCfg.StatusLine.ShowProvider
			choice("omp-status-opt", "showProvider", local("模型显示供应商", "Model provider"),
				local("关闭后 model 分段只显示干净的模型名，更接近 Claude Code 简洁感。", "Hide the provider suffix so the model segment shows only the clean model name."),
				onOff(showProv), "off", "on")
			for _, seg := range statusSegmentDefs {
				side, _ := a.statusSegmentSlot(seg.ID)
				help := local("←→ 切换 隐藏 / 左侧 / 右侧；按 [ / ] 或 Shift+←→ 调整同侧顺序。", "←→ cycles Hidden / Left / Right; press [ / ] or Shift+←→ to reorder within that side.")
				switch seg.ID {
				case "mode":
					help = local("OMP 的运行角色（Plan / Prewalk / Goal / Vibe / Precise / Loop），不是思考强度。←→ 切换位置，按 [ / ] 调顺序。", "OMP run role (Plan / Prewalk / Goal / Vibe / Precise / Loop), not thinking effort. ←→ cycles side; [ / ] reorders.")
				case "effort":
					help = local("独立的思考强度显示（high / max / auto 等），由扩展绘制；放在左侧即输入框下方。←→ 切换位置，按 [ / ] 调顺序，立即生效。", "Dedicated thinking effort badge (high / max / auto …) drawn by the extension; Left is the bottom bar under the prompt. ←→ cycles side; [ / ] reorders. Applies immediately.")
				}
				choice("omp-status-seg", seg.ID, local(seg.LabelZh, seg.LabelEn), help, side, "off", "left", "right")
			}
			choice("queue", "delivery", local("排队消息发送", "Queued messages"),
				local("忙时连续回车排队的追问/纠偏消息：合并一次发送会在下个节点一次性全发给模型，逐条发送则一轮发一条。",
					"How queued steering and follow-up messages are delivered when busy: all together at the next turn, or one at a time."),
				s.queueMode(), "default", "all", "one-at-a-time")
		} else {
			if len(a.themes) == 0 {
				a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
			}
			var darkOpts, lightOpts []string
			for _, th := range a.themeOptions("dark") {
				darkOpts = append(darkOpts, th.ID)
			}
			for _, th := range a.themeOptions("light") {
				lightOpts = append(lightOpts, th.ID)
			}
			curDark := cmp.Or(a.ompCfg.ThemeDark, "titanium")
			curLight := cmp.Or(a.ompCfg.ThemeLight, "light")
			choice("omp-theme", "dark", local("深色主题", "Dark theme"),
				local("切换 OMP 深色主题并同步外壳配色。Enter 打开可搜索的全部主题列表，←→ 逐个切换。", "Switch OMP dark theme and sync shell colors. Enter opens a searchable list of every theme; ←→ cycles."),
				curDark, darkOpts...)
			choice("omp-theme", "light", local("浅色主题", "Light theme"),
				local("切换 OMP 浅色主题（浅色终端背景时自动启用）。Enter 打开可搜索列表。", "Switch OMP light theme (used on light terminal backgrounds). Enter opens a searchable list."),
				curLight, lightOpts...)
			choice("appearance", "themeSync", local("外壳配色", "Shell theme"),
				local("跟随 OMP 当前主题自动换色，或保持 OMP Tabs 经典蓝灰。", "Follow the active OMP theme or keep classic OMP Tabs slate blue."),
				cmp.Or(s.appearance.ThemeSync, "follow"), "follow", "classic")
			choice("appearance", "detailStyle", local("命令详情样式", "Detail style"),
				local("细槽微面：发丝行号槽 + 命令微色面；纯净微面：无行号清爽面；极简呼吸：零底色。", "Gutter: hairline rail + numbers + subtle command bar; Surface: clean tint without numbers; Minimal: borderless."),
				cmp.Or(s.appearance.DetailStyle, "gutter"), "gutter", "surface", "minimal")
			choice("appearance", "detailLineNumbers", local("详情行号", "Detail line numbers"),
				local("在细槽微面样式下显示行号，报错行自动高亮叹号。", "Show line numbers in gutter detail style, highlighting error lines."),
				onOff(s.appearance.DetailLineNumbers), "off", "on")
			var accOpts []string
			for _, p := range accentPresets {
				accOpts = append(accOpts, p.Hex)
			}
			curAcc := strings.ToLower(strings.TrimSpace(s.appearance.AccentOverride))
			if !slices.Contains(accOpts, curAcc) {
				accOpts = append(accOpts, curAcc)
			}
			choice("appearance", "accentOverride", local("强调色微调", "Accent tint"),
				local("临时覆盖当前主题的主强调色与边框微光，可再另存为自定义主题。", "Override accent and border tint over the current theme; save as a custom theme below."),
				curAcc, accOpts...)
			curSym := cmp.Or(a.ompCfg.SymbolPreset, "unicode")
			symOpts := append([]string(nil), symbolPresetOptions...)
			if !slices.Contains(symOpts, curSym) {
				symOpts = append(symOpts, curSym)
			}
			choice("omp-symbol", "symbolPreset", local("OMP 图标集", "Symbol preset"),
				local("保存到 ~/.omp/agent/config.yml 的 symbolPreset（新会话或 /reload 生效）。", "Saved to symbolPreset in ~/.omp/agent/config.yml (applies on new session or /reload)."),
				curSym, symOpts...)
			rows = append(rows, preference{
				section: "omp-theme-save",
				name:    "save",
				kind:    "action",
				label:   local("另存为自定义主题", "Save as custom theme"),
				value:   local("Enter 导出 JSON", "Enter to save"),
				help:    local("基于当前主题与强调色微调生成 OMP 标准 JSON，写入 ~/.omp/agent/themes/ 并立即启用。", "Save the active theme + accent tint as an OMP JSON file in ~/.omp/agent/themes/ and activate it."),
			})
		}
	case settingsTriggerGroup:
		choice("triggers", "hookBack", local("派活完成回调", "Hook-back receipts"),
			local("Buddy 通过 message_session 派出的任务完成、失败或中止时，自动把回执送回 Buddy；仅响应显式派活，不增加日常打扰。",
				"Send a compact receipt back to Buddy when a message_session assignment finishes, fails or is aborted. Only follows explicit delegations."),
			onOff(s.triggers.HookBack), "off", "on")
		choice("triggers", "newCommit", local("新 commit 扫描", "New commits"),
			local("项目仓库出现新 commit 时唤醒 Buddy 做一次轻量项目检查（默认关闭）。",
				"Wake Buddy for a light project check when the current repository gets new commits (off by default)."),
			onOff(s.triggers.NewCommit), "off", "on")
		choice("triggers", "schedule", local("定时扫描", "Scheduled scan"),
			local("按间隔定时唤醒 Buddy 检查进度、未决事项和记忆（默认关闭）。",
				"Wake Buddy on an interval to review progress, open threads and memory (off by default)."),
			onOff(s.triggers.Schedule), "off", "on")
		minuteOpts := []string{strconv.Itoa(triggerMinMinutes), "15", "30", "60", "120", "240", "480", "720", strconv.Itoa(triggerMaxMinutes)}
		curMinutes := strconv.Itoa(s.triggers.ScheduleMinutes)
		if !slices.Contains(minuteOpts, curMinutes) {
			minuteOpts = append(minuteOpts, curMinutes)
		}
		choice("triggers", "scheduleMinutes", local("扫描间隔", "Scan interval"),
			local("仅在开启定时扫描时生效，可选 5 分钟到 24 小时，默认 60 分钟。",
				"Used when scheduled scan is on. Choose 5 minutes to 24 hours; default 60 minutes."),
			curMinutes, minuteOpts...)
		choice("triggers", "tabCompleted", local("后台标签完成", "Background tab completion"),
			local("其他后台标签完成任务时让 Buddy 做一次轻量检查；当前正在看的标签不会触发，默认关闭。",
				"Let Buddy take a light look when another background tab finishes. The focused tab never triggers; off by default."),
			onOff(s.triggers.TabCompleted), "off", "on")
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
	if r.section == "queue" && r.name == "delivery" {
		return map[string]string{
			"default":       local("跟随 OMP", "Follow OMP"),
			"all":           local("合并一次发送", "Send all at once"),
			"one-at-a-time": local("逐条发送", "One at a time"),
		}[r.value]
	}
	if r.section == "triggers" && r.name == "scheduleMinutes" {
		n, _ := strconv.Atoi(r.value)
		return fmt.Sprintf(local("%d 分钟", "%d min"), n)
	}
	if r.section == "scroll" && r.name == "bar" {
		return map[string]string{
			"off":  local("关闭", "Off"),
			"auto": local("滚离底部时", "When scrolled up"),
			"on":   local("始终显示", "Always"),
		}[r.value]
	}
	if r.section == "appearance" && r.name == "tabWrap" {
		if r.value == "off" {
			return local("关闭", "Off")
		}
		return local("自动 · 2 层", "Auto (2 rows)")
	}
	if r.section == "appearance" && r.name == "themeSync" {
		return map[string]string{
			"follow":  local("跟随 OMP", "Follow OMP"),
			"classic": local("经典蓝灰", "Classic"),
		}[r.value]
	}
	if r.section == "appearance" && r.name == "detailStyle" {
		return map[string]string{
			"gutter":  local("细槽微面", "Gutter"),
			"surface": local("纯净微面", "Surface"),
			"minimal": local("极简呼吸", "Minimal"),
		}[r.value]
	}
	if r.section == "appearance" && r.name == "accentOverride" {
		for _, p := range accentPresets {
			if strings.EqualFold(p.Hex, r.value) {
				if p.Hex == "" {
					return local(p.LabelZh, p.LabelEn)
				}
				return local(p.LabelZh, p.LabelEn) + " " + p.Hex
			}
		}
		return r.value
	}
	if r.section == "omp-theme" {
		if b, ok := findBundledTheme(r.value); ok {
			return local(b.LabelZh+" · 原创", b.LabelEn+" · Original")
		}
		return r.value
	}
	if r.section == "omp-composer" || r.section == "omp-symbol" || r.section == "omp-status" {
		return r.value
	}
	if r.section == "omp-layout" {
		if r.value == "custom" {
			return local("自定义", "Custom")
		}
		if p, ok := findLayoutPreset(r.value); ok {
			return local(p.LabelZh, p.LabelEn)
		}
		return r.value
	}
	if r.section == "omp-status-seg" {
		switch r.value {
		case "left":
			return local("左侧", "Left")
		case "right":
			return local("右侧", "Right")
		default:
			return local("隐藏", "Hidden")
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
	agentDir := ompAgentDir()
	switch r.section {
	case "omp-theme":
		target := value
		if target == "" {
			if r.name == "light" {
				target = "light"
			} else {
				target = "titanium"
			}
		}
		if err := ensureThemeInstalled(agentDir, target, a.runtimeTheme); err != nil {
			p.message = clean(err.Error())
			return
		}
		if err := saveOmpNestedSetting(agentDir, "theme", r.name, target); err != nil {
			p.message = clean(err.Error())
			return
		}
		if r.name == "light" {
			a.ompCfg.ThemeLight = target
		} else {
			a.ompCfg.ThemeDark = target
		}
		a.themes = discoverThemes(agentDir, a.cwd, a.runtimeTheme)
		// Optimistically update runtime name when switching the matching polarity.
		if (r.name == "dark" && (a.runtimeTheme == nil || a.runtimeTheme.Dark)) ||
			(r.name == "light" && a.runtimeTheme != nil && !a.runtimeTheme.Dark) {
			if a.runtimeTheme != nil {
				a.runtimeTheme.Name = target
			}
		}
		a.applyActiveTheme()
		a.broadcastLook(target)
		p.message = fmt.Sprintf(local("已切换主题为 %s", "Theme switched to %s"), target)
		return
	case "omp-layout":
		target := cmp.Or(value, "claude-code")
		if target == "custom" {
			return
		}
		cfg, err := applyOmpLayoutPreset(agentDir, target)
		if err != nil {
			p.message = clean(err.Error())
			return
		}
		a.ompCfg = cfg
		p.message = local("已应用布局预设，新会话或 /reload 生效", "Layout preset saved (new session or /reload)")
		return
	case "omp-status":
		target := cmp.Or(value, "none")
		if err := saveOmpPathSetting(agentDir, []string{"statusLine", "separator"}, target); err != nil {
			p.message = clean(err.Error())
			return
		}
		a.ompCfg.StatusLine.Separator = target
		p.message = local("已保存分隔符，新会话或 /reload 生效", "Saved status separator (new session or /reload)")
		return
	case "omp-status-opt":
		if r.name == "showProvider" {
			val := "true"
			if value == "off" {
				val = "false"
			}
			if value == "" {
				val = ""
			}
			if err := saveOmpPathSetting(agentDir, []string{"statusLine", "segmentOptions", "model", "showProvider"}, val); err != nil {
				p.message = clean(err.Error())
				return
			}
			if val == "" {
				a.ompCfg.StatusLine.ShowProvider = nil
			} else {
				a.ompCfg.StatusLine.ShowProvider = boolPtr(val == "true")
			}
			p.message = local("已保存模型显示选项，新会话或 /reload 生效", "Saved model option (new session or /reload)")
			return
		}
	case "omp-status-seg":
		side := value
		if side == "" {
			side = "off"
		}
		if r.name == "effort" {
			if err := a.setEffortSide(side); err != nil {
				p.message = clean(err.Error())
				return
			}
			a.reloadSettings(fileStamp(a.settingsFile))
			p.message = local("已更新 Effort 位置，立即生效", "Updated effort placement (applies immediately)")
			return
		}
		cfg, err := setStatusSegmentSlot(agentDir, a.ompCfg, r.name, side)
		if err != nil {
			p.message = clean(err.Error())
			return
		}
		a.ompCfg = cfg
		p.message = local("已更新状态栏分段，新会话或 /reload 生效", "Updated status segment (new session or /reload)")
		return
	case "omp-composer":
		target := cmp.Or(value, "box")
		if err := saveOmpNestedSetting(agentDir, "composer", "shape", target); err != nil {
			p.message = clean(err.Error())
			return
		}
		a.ompCfg.ComposerShape = target
		p.message = local("已保存输入框样式，新会话或 /reload 生效", "Saved composer shape (new session or /reload)")
		return
	case "omp-symbol":
		target := cmp.Or(value, "unicode")
		if err := saveOmpTopLevelSetting(agentDir, "symbolPreset", target); err != nil {
			p.message = clean(err.Error())
			return
		}
		a.ompCfg.SymbolPreset = target
		p.message = local("已保存图标集，新会话或 /reload 生效", "Saved symbol preset (new session or /reload)")
		return
	case "omp-theme-save":
		base := a.activeThemeEntry()
		id, path, err := saveCustomTheme(agentDir, base, a.settings.appearance.AccentOverride)
		if err != nil {
			p.message = clean(err.Error())
			return
		}
		field := "dark"
		if base.Light {
			field = "light"
			a.ompCfg.ThemeLight = id
		} else {
			a.ompCfg.ThemeDark = id
		}
		_ = saveOmpNestedSetting(agentDir, "theme", field, id)
		a.themes = discoverThemes(agentDir, a.cwd, a.runtimeTheme)
		if a.runtimeTheme != nil {
			a.runtimeTheme.Name = id
		}
		a.applyActiveTheme()
		a.broadcastLook(id)
		p.message = fmt.Sprintf(local("已保存自定义主题：%s", "Saved custom theme: %s"), filepath.Base(path))
		return
	}
	if strings.HasPrefix(value, "#") {
		value = `"` + value + `"`
	}
	if err := saveSetting(a.settingsFile, r.section, r.name, value); err != nil {
		p.message = clean(err.Error())
		return
	}
	a.reloadSettings(fileStamp(a.settingsFile))
	p.message = ""
}

func (a *app) bindPreference(r preference, c chord) {
	p := a.page
	if _, err := parseChord(c.String()); err != nil {
		p.message = clean(err.Error())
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

// themeOptions lists selectable themes for the given slot. The current value
// is always included even if its polarity or source disagrees.
func (a *app) themeOptions(target string) []themeEntry {
	wantLight := target == "light"
	out := make([]themeEntry, 0, len(a.themes))
	for _, th := range a.themes {
		if th.Light == wantLight {
			out = append(out, th)
		}
	}
	cur := a.ompCfg.ThemeDark
	if wantLight {
		cur = a.ompCfg.ThemeLight
	}
	if cur != "" && !slices.ContainsFunc(out, func(e themeEntry) bool { return strings.EqualFold(e.ID, cur) }) {
		for _, th := range a.themes {
			if strings.EqualFold(th.ID, cur) {
				out = append([]themeEntry{th}, out...)
				break
			}
		}
	}
	return out
}

func filterThemeEntries(list []themeEntry, query string) []themeEntry {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return list
	}
	out := make([]themeEntry, 0, len(list))
	for _, th := range list {
		ok := true
		for _, tok := range tokens {
			if fuzzySubsequence(tok, strings.ToLower(th.ID)) ||
				fuzzySubsequence(tok, strings.ToLower(th.Label)) ||
				fuzzySubsequence(tok, strings.ToLower(th.Source)) {
				continue
			}
			ok = false
			break
		}
		if ok {
			out = append(out, th)
		}
	}
	return out
}

func (a *app) themePickerItems(pk *themePickerState) []themeEntry {
	return filterThemeEntries(a.themeOptions(pk.target), pk.query)
}

func (a *app) openThemePicker(target string) {
	p := a.page
	if p == nil {
		return
	}
	if len(a.themes) == 0 {
		a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
	}
	pk := &themePickerState{target: target}
	cur := a.ompCfg.ThemeDark
	if target == "light" {
		cur = a.ompCfg.ThemeLight
	}
	for i, th := range a.themeOptions(target) {
		if strings.EqualFold(th.ID, cur) {
			pk.index = i
			break
		}
	}
	p.themePicker = pk
	a.dirty = true
}

func (a *app) themePickerMove(pk *themePickerState, delta int) {
	items := a.themePickerItems(pk)
	if len(items) == 0 {
		pk.index = 0
		return
	}
	pk.index = ((pk.index+delta)%len(items) + len(items)) % len(items)
	a.dirty = true
}

func (a *app) themePickerKey(p *settingsPage, k press) bool {
	pk := p.themePicker
	if pk == nil {
		return false
	}
	a.dirty = true
	if a.w < 32 || a.h < 6 {
		// The picker only shows "enlarge window" here; do not apply an
		// invisible selection on Enter until it is readable again.
		if isEsc(k.seq) {
			p.themePicker = nil
		}
		return true
	}
	if c, ok := readChord(k.seq); ok {
		switch {
		case c == (chord{keyEsc, 0}):
			p.themePicker = nil
		case c == (chord{keyUp, 0}):
			a.themePickerMove(pk, -1)
		case c == (chord{keyDown, 0}):
			a.themePickerMove(pk, 1)
		case c.key == keyPageUp && c.mods == 0:
			a.themePickerMove(pk, -max(1, a.h-9))
		case c.key == keyPageDown && c.mods == 0:
			a.themePickerMove(pk, max(1, a.h-9))
		case c.key == keyHome && c.mods == 0:
			pk.index = 0
		case c.key == keyEnd && c.mods == 0:
			pk.index = max(0, len(a.themePickerItems(pk))-1)
		case c.key == keyEnter && c.mods == 0:
			items := a.themePickerItems(pk)
			if len(items) > 0 {
				idx := max(0, min(pk.index, len(items)-1))
				target, id := pk.target, items[idx].ID
				p.themePicker = nil
				a.changePreference(preference{section: "omp-theme", name: target}, id)
			}
		case c.key == keyBackspace && c.mods&^ctrlMod == 0:
			if c.mods&ctrlMod != 0 {
				pk.query = ""
			} else if runes := []rune(pk.query); len(runes) > 0 {
				pk.query = string(runes[:len(runes)-1])
			}
			pk.index, pk.top = 0, 0
		}
		return true
	}
	if text, ok := findTyped(k.seq); ok {
		runes := []rune(pk.query)
		for _, ch := range []rune(text) {
			if len(runes) >= 40 {
				break
			}
			runes = append(runes, ch)
		}
		pk.query = string(runes)
		pk.index, pk.top = 0, 0
	}
	return true
}

func (a *app) themePickerScreen() []string {
	p := a.page
	pk := p.themePicker
	lines := make([]string, a.h)
	left, w, top, h := a.settingsLayout()
	put := func(y int, s string) {
		if y >= 0 && y < a.h {
			lines[y] = strings.Repeat(" ", left) + cut(s, w) + reset
		}
	}
	if w < 32 || a.h < 6 {
		put(0, accent+local("主题选择 · Esc 返回", "Themes · Esc"))
		put(1, muted+local("请放大窗口", "Enlarge window"))
		return lines
	}
	kind := local("深色主题", "Dark theme")
	if pk.target == "light" {
		kind = local("浅色主题", "Light theme")
	}
	put(0, pale+"\x1b[1m"+fillLine(" 选择"+kind, w-8)+reset+muted+"Esc  ×")
	search := pk.query
	if search == "" {
		search = muted + local("输入名称筛选…", "Type to filter…")
	} else {
		search = pale + search + "▏"
	}
	put(2, accent+" / "+reset+" "+search)
	items := a.themePickerItems(pk)
	rowTop := 3
	avail := max(1, top+h-rowTop-2)
	if len(items) > 0 {
		pk.index = max(0, min(pk.index, len(items)-1))
		pk.top = min(pk.top, pk.index, max(0, len(items)-avail))
		pk.top = max(0, pk.top, pk.index-avail+1)
	}
	cur := a.ompCfg.ThemeDark
	if pk.target == "light" {
		cur = a.ompCfg.ThemeLight
	}
	for i := pk.top; i < len(items) && i < pk.top+avail; i++ {
		e := items[i]
		style, fg, mark := panelBG, muted, "  "
		if i == pk.index {
			style, fg, mark = selectedBG, accent, "› "
		}
		label := e.Label
		if label == "" {
			label = e.ID
		}
		show := e.ID
		if !strings.EqualFold(label, e.ID) {
			show = label + " · " + e.ID
		}
		switch e.Source {
		case "bundled":
			show += local(" · 原创", " · original")
		case "user":
			show += local(" · 用户", " · user")
		case "project":
			show += local(" · 项目", " · project")
		}
		if strings.EqualFold(e.ID, cur) {
			show += local("  ● 当前", "  ● current")
		}
		put(rowTop+i-pk.top, style+fg+mark+pale+fillLine(" "+show, w-2)+reset)
	}
	if len(items) == 0 {
		put(rowTop, muted+local("  没有匹配的主题", "  No matching themes"))
	}
	put(a.h-2, muted+local(" 输入筛选 · ↑↓ 选择 · Enter 应用 · Esc 返回", " Type to filter · ↑↓ Select · Enter Apply · Esc Back"))
	put(a.h-1, muted+fmt.Sprintf(local(" 共 %d 个主题 · 当前 %s", " %d themes · current %s"), len(a.themeOptions(pk.target)), cmp.Or(cur, "-")))
	return lines
}

func (a *app) settingsKey(k press) bool {
	p := a.page
	if p == nil {
		return false
	}
	if p.themePicker != nil {
		return a.themePickerKey(p, k)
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
	case c.key == keyTab && c.mods&^shiftMod == 0:
		// Tab always changes groups; it must never be captured as a shortcut.
		step := 1
		if c.mods == shiftMod {
			step = -1
		}
		group := (p.group + step + len(settingsGroups)) % len(settingsGroups)
		*p = settingsPage{group: group}
		if group == settingsMcpGroup {
			a.refreshProjectMcp()
		} else if group == settingsPersonalizeGroup {
			a.ompCfg = readOmpConfig(ompAgentDir())
			a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
		}
	case p.capture:
		a.bindPreference(r, c)
	case p.group == settingsPersonalizeGroup && ((c.mods == 0 && (c.key == '1' || c.key == '2')) || (c.mods == ctrlMod && (c.key == keyLeft || c.key == keyRight))):
		nextSub := p.sub
		if c.key == '1' {
			nextSub = settingsPersonalizeThemeSub
		} else if c.key == '2' {
			nextSub = settingsPersonalizeLayoutSub
		} else {
			nextSub = (p.sub + 1) % len(personalizeSubGroups)
		}
		if nextSub != p.sub {
			p.sub, p.index, p.top = nextSub, 0, 0
			a.ompCfg = readOmpConfig(ompAgentDir())
			if p.sub == settingsPersonalizeThemeSub {
				a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
			}
		}
	case r.section == "omp-status-seg" && ((c.mods == 0 && (c.key == '[' || c.key == ']')) || (c.mods == shiftMod && (c.key == keyLeft || c.key == keyRight))):
		delta := -1
		if c.key == ']' || c.key == keyRight {
			delta = 1
		}
		if r.name == "effort" {
			changed, err := a.moveEffort(delta)
			if err != nil {
				p.message = clean(err.Error())
			} else if changed {
				a.reloadSettings(fileStamp(a.settingsFile))
				p.message = local("已调整 Effort 位置，立即生效", "Moved effort placement (applies immediately)")
			}
			break
		}
		cfg, err := moveStatusSegment(ompAgentDir(), a.ompCfg, r.name, delta)
		if err != nil {
			p.message = clean(err.Error())
		} else {
			a.ompCfg = cfg
			p.message = local("已调整分段顺序，新会话或 /reload 生效", "Reordered segment (new session or /reload)")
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
		} else if r.kind == "" || r.kind == "keys" {
			a.changePreference(r, "")
		}
	case r.kind == "keys":
		if c.key == keyEnter {
			p.capture = true
		}
		if c.key == keyDelete {
			a.changePreference(r, "[]")
		}
	case r.kind == "check":
		if c.key == keyEnter || c.key == keySpace || c.key == keyLeft || c.key == keyRight {
			a.toggleProjectMcp(r.name)
		}
	case r.kind == "action":
		if c.key == keyEnter || c.key == keySpace {
			a.changePreference(r, "save")
		}
	case r.kind == "info":
	case r.section == "omp-theme" && c.key == keyEnter:
		a.openThemePicker(r.name)
	case c.key == keyLeft, c.key == keyRight, c.key == keyEnter, c.key == keySpace:
		a.adjustPreference(r, c.key == keyLeft)
	}
	return true
}

const settingsShortcutGroup = 2
const settingsPersonalizeGroup = 4
const settingsPersonalizeThemeSub = 0
const settingsPersonalizeLayoutSub = 1
const settingsTriggerGroup = 5

var settingsGroups = []string{local("滚动与布局", "Scrolling"), local("显示与声音", "Display & sound"), local("快捷键", "Shortcuts"), local("项目 MCP", "Project MCP"), local("个性化", "Personalize"), local("Buddy 触发", "Triggers")}
var personalizeSubGroups = []string{local("1 主题与样式", "1 Theme & style"), local("2 布局与状态栏", "2 Layout & status")}

func (a *app) settingsTabGeometry(w int) (tabRows, split, subRow int) {
	tabRows = 1
	split = len(settingsGroups)
	if a.settings.appearance.tabWrapEnabled() && a.h >= 10 && len(settingsGroups) > 1 {
		slotW := w / len(settingsGroups)
		for _, name := range settingsGroups {
			if ansi.StringWidth(" "+name) > slotW {
				tabRows = 2
				split = (len(settingsGroups) + 1) / 2
				break
			}
		}
	}
	subRow = -1
	if a.page != nil && a.page.group == settingsPersonalizeGroup && a.h >= 7 {
		subRow = 1 + tabRows
	}
	return tabRows, split, subRow
}

func (a *app) settingsLayout() (left, width, top, height int) {
	width = min(78, a.w)
	left = (a.w - width) / 2
	tabRows, _, subRow := a.settingsTabGeometry(width)
	header := 1 + tabRows
	if subRow >= 0 {
		header++
	}
	top = header
	if a.h >= 12 {
		top++
	}
	height = max(1, a.h-top-3)
	return
}

func (a *app) settingsRows() []string {
	p := a.page
	if p == nil {
		return nil
	}
	if p.themePicker != nil {
		return a.themePickerScreen()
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
	tabRows, split, subRow := a.settingsTabGeometry(w)
	paintGroupRow := func(y, from, to int) {
		count := to - from
		var tabs string
		for j := range count {
			i := from + j
			style := muted
			if i == p.group {
				style = selectedBG + accent
			}
			cellW := (j+1)*w/count - j*w/count
			tabs += style + fillLine(" "+settingsGroups[i], cellW) + reset
		}
		put(y, tabs)
	}
	if tabRows == 2 {
		paintGroupRow(1, 0, split)
		paintGroupRow(2, split, len(settingsGroups))
	} else {
		paintGroupRow(1, 0, len(settingsGroups))
	}
	if subRow >= 0 {
		var subTabs string
		for i, name := range personalizeSubGroups {
			style := panelBG + muted
			if i == p.sub {
				style = selectedBG + accent + "\x1b[1m"
			}
			cellW := (i+1)*w/len(personalizeSubGroups) - i*w/len(personalizeSubGroups)
			subTabs += style + fillLine("  "+name, cellW) + reset
		}
		put(subRow, subTabs)
	}
	rows := a.preferences()
	if len(rows) == 0 {
		return lines
	}
	p.index = max(0, min(p.index, len(rows)-1))
	availRows := h
	showThemePreview := p.group == settingsPersonalizeGroup && p.sub == settingsPersonalizeThemeSub && h >= 11
	showOmpPreview := p.group == settingsPersonalizeGroup && p.sub == settingsPersonalizeLayoutSub && h >= 11
	showPreview := showThemePreview || showOmpPreview
	if showPreview {
		availRows = max(3, h-6)
	}
	p.top = min(p.top, p.index, max(0, len(rows)-availRows))
	p.top = max(p.top, p.index-availRows+1)
	p.top = max(0, p.top)
	shownEnd := min(len(rows), p.top+availRows)
	for i := p.top; i < shownEnd; i++ {
		r := rows[i]
		style, fg, mark := panelBG, muted, "  "
		if i == p.index {
			style, fg, mark = selectedBG, accent, "› "
		}
		value := r.display()
		if r.section == "omp-status-seg" {
			side, pos := a.statusSegmentSlot(r.name)
			switch side {
			case "left":
				value = fmt.Sprintf(local("左侧 #%d", "Left #%d"), pos)
			case "right":
				value = fmt.Sprintf(local("右侧 #%d", "Right #%d"), pos)
			default:
				value = local("隐藏", "Hidden")
			}
		}
		valueStyle := fg
		switch r.kind {
		case "keys":
			if i == p.index && p.capture {
				value = local("按下新快捷键…", "Press shortcut…")
			}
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
		case "info", "action":
		default:
			value = "‹  " + value + "  ›"
		}
		value = cut(value, w/2+2)
		put(top+i-p.top, style+fg+mark+pale+fillLine(clean(r.label), w-ansi.StringWidth(value)-4)+valueStyle+value+"  ")
	}
	bottom := min(top+len(rows)+1, a.h-3)
	if showPreview {
		previewTop := top + (shownEnd - p.top) + 1
		if previewTop+5 <= a.h-3 {
			var previewLines []string
			if showThemePreview {
				previewLines = a.themePreviewRows(w)
			} else {
				previewLines = a.ompLayoutPreviewRows(w)
			}
			for idx, pl := range previewLines {
				put(previewTop+idx, pl)
			}
			bottom = previewTop + len(previewLines)
		}
	}
	help := rows[p.index].help
	if p.capture {
		help = local("按下新快捷键，Esc 取消。", "Press a shortcut or Esc to cancel.")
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
	if p.group == settingsMcpGroup {
		keys = local(" Tab 分组   ↑↓ 选择   Space/Enter 开关   Backspace 全部启用", " Tab Group   ↑↓ Select   Space/Enter Toggle   Backspace Enable all")
	}
	if p.group == settingsPersonalizeGroup && p.sub == settingsPersonalizeThemeSub && rows[p.index].kind == "action" {
		keys = local(" Tab 分组  1/2 子页  ↑↓ 选择  Enter 导出主题  Esc 返回", " Tab Group  1/2 Sub-tab  ↑↓ Select  Enter Save  Esc Close")
	} else if p.group == settingsPersonalizeGroup && p.sub == settingsPersonalizeThemeSub && rows[p.index].section == "omp-theme" {
		keys = local(" Tab 分组  1/2 子页  ↑↓ 选择  ←→ 切换  Enter 搜索主题", " Tab Group  1/2 Sub-tab  ↑↓ Select  ←→ Cycle  Enter Search")
	} else if p.group == settingsPersonalizeGroup && p.sub == settingsPersonalizeLayoutSub && rows[p.index].section == "omp-status-seg" {
		keys = local(" Tab 分组  1/2 子页  ↑↓ 选择  ←→ 位置  [ ] 调顺序", " Tab Group  1/2 Sub-tab  ↑↓ Move  ←→ Side  [ ] Order")
	} else if p.group == settingsPersonalizeGroup {
		keys = local(" Tab 分组  1/2 子页  ↑↓ 选择  ←→ 调整  Backspace 默认", " Tab Group  1/2 Sub-tab  ↑↓ Select  ←→ Edit  Backspace Reset")
	}
	if ansi.StringWidth(keys) > w {
		keys = local(" Tab 分组  ↑↓ 选择  ←→ 调整", " Tab Group  ↑↓ Move  ←→ Edit")
		if p.group == settingsShortcutGroup {
			keys = local(" Tab 分组  Enter 改键  Del 清空", " Tab Group  Enter Bind  Del Clear")
		}
		if p.group == settingsMcpGroup {
			keys = local(" Tab 分组  Space 开关  Backspace 全开", " Tab Group  Space Toggle  Backspace All")
		}
	}
	savePath := a.settingsFile
	if p.group == settingsMcpGroup {
		savePath = projectConfigPath(a.cwd)
	} else if strings.HasPrefix(rows[p.index].section, "omp-") {
		savePath = ompGlobalConfigPath(ompAgentDir())
	}
	put(bottom+1, accent+keys)
	put(bottom+2, muted+local(" 自动保存 · ", " Auto-save · ")+clean(savePath))
	return lines
}

func (a *app) themePreviewRows(w int) []string {
	pal := activeThemePalette
	accCol := parseHexRGB(pal.Accent, rgbBlue)
	okCol := parseHexRGB(pal.Success, rgbGreen)
	warnCol := parseHexRGB(pal.Warning, rgbAmber)
	errCol := parseHexRGB(pal.Error, rgbRed)
	borderCol := parseHexRGB(pal.Border, rgbDim)
	groundCol := parseHexRGB(pal.Ground, rgbBG)
	cmdBar := bgRGBANSI(mixRGB(groundCol, accCol, 0.12))
	chipBG := bgRGBANSI(mixRGB(groundCol, accCol, 0.20))

	style := cmp.Or(a.settings.appearance.DetailStyle, "gutter")
	showNums := style == "gutter" && a.settings.appearance.DetailLineNumbers
	activeName := a.activeThemeEntry().Label

	innerW := max(16, min(w-6, 66))
	swatches := local(" 预览  ", " Preview  ") +
		rgbANSI(accCol) + "● " + muted + local("主色 ", "acc ") +
		rgbANSI(okCol) + "● " + muted + local("成功 ", "ok ") +
		rgbANSI(warnCol) + "● " + muted + local("警告 ", "warn ") +
		rgbANSI(errCol) + "● " + muted + local("错误 ", "err ") +
		rgbANSI(borderCol) + "● " + muted + local("边框", "bdr")
	head := "  " + rgbANSI(okCol) + "● " + pale + "Checking OMP config  " + muted + "42ms  #1.1 ▾"

	cmdText := "$ omp config list --json"
	badge := "bash · 42ms"
	var cmdRow string
	if style == "minimal" {
		cmdRow = "    " + muted + "⎿ " + rgbANSI(accCol) + "\x1b[1m$ \x1b[22m" + pale + "omp config list --json"
	} else {
		gap := max(2, innerW-ansi.StringWidth(cmdText)-ansi.StringWidth(badge))
		cmdRow = "    " + rgbANSI(accCol) + "▎ " + cmdBar +
			rgbANSI(accCol) + "\x1b[1m$ \x1b[22m" + pale + "omp " + rgbANSI(accCol) + "config" + pale + " list " + rgbANSI(mixRGB(accCol, rgbWhite, 0.35)) + "--json" +
			strings.Repeat(" ", gap) + muted + badge + reset
	}

	numPrefix := ""
	if showNums {
		numPrefix = stateDim + " 1  " + reset
	}
	bodyRail := "▏ "
	if style == "minimal" {
		bodyRail = "┆ "
	}
	outRow := "    " + rgbANSI(borderCol) + bodyRail + reset + numPrefix + pale + "theme.dark = " + rgbANSI(accCol) + clean(activeName)

	copyBtn := chipBG + accent + " " + local("复制", "Copy") + " " + reset
	nextBtn := panelBG + accent + " " + local("↓ 6 行", "6 ↓") + " " + reset
	if style == "minimal" {
		copyBtn = accent + local("复制", "Copy") + reset
		nextBtn = accent + local("↓ 6 行", "6 ↓") + reset
	}
	footRow := "    " + rgbANSI(borderCol) + "╰ " + copyBtn + "  " + nextBtn + "   " + muted + "1–1/7  #1.1"
	return []string{swatches, head, cmdRow, outRow, footRow}
}

func segmentSampleText(id string, showProvider bool) string {
	if id == "model" {
		if showProvider {
			return "DeepSeek V4.1 · OpenCode Go"
		}
		return "DeepSeek V4.1"
	}
	if id == "pi" {
		return "π"
	}
	for _, def := range statusSegmentDefs {
		if def.ID == id {
			return def.Sample
		}
	}
	return id
}

func statusSeparatorGlyph(sep, shape string) string {
	if shape == "claude" {
		switch sep {
		case "none", "block":
			return "  "
		case "slash":
			return " / "
		case "pipe", "ascii":
			return " | "
		default:
			return " · "
		}
	}
	switch sep {
	case "powerline", "powerline-thin":
		return " › "
	case "slash":
		return " / "
	case "pipe":
		return " │ "
	case "block":
		return "  "
	case "ascii":
		return " | "
	default:
		return " · "
	}
}

func (a *app) ompLayoutPreviewRows(w int) []string {
	pal := activeThemePalette
	accCol := parseHexRGB(pal.Accent, rgbBlue)
	okCol := parseHexRGB(pal.Success, rgbGreen)
	warnCol := parseHexRGB(pal.Warning, rgbAmber)
	noticeCol := parseHexRGB(pal.Notice, rgbPurple)
	borderCol := parseHexRGB(pal.Border, rgbDim)

	shape := cmp.Or(a.ompCfg.ComposerShape, "box")
	sep := cmp.Or(a.ompCfg.StatusLine.Separator, "powerline")
	sepGlyph := statusSeparatorGlyph(sep, shape)
	showProv := a.ompCfg.StatusLine.ShowProvider == nil || *a.ompCfg.StatusLine.ShowProvider
	leftIDs, rightIDs := previewStatusSegments(a.ompCfg.StatusLine, a.settings.appearance.StatusEffort)

	paintSeg := func(id string) string {
		text := segmentSampleText(id, showProv)
		switch id {
		case "model":
			return rgbANSI(accCol) + text + reset
		case "git":
			return rgbANSI(okCol) + text + reset
		case "path":
			return rgbANSI(warnCol) + text + reset
		case "subagents", "session_name", "effort":
			return rgbANSI(noticeCol) + text + reset
		case "cost", "context_pct":
			return pale + text + reset
		default:
			return muted + text + reset
		}
	}
	joinSegs := func(ids []string) string {
		if len(ids) == 0 {
			return ""
		}
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = paintSeg(id)
		}
		return strings.Join(parts, muted+sepGlyph+reset)
	}

	presetID := detectLayoutPreset(a.ompCfg)
	presetLabel := local("自定义", "Custom")
	if pr, ok := findLayoutPreset(presetID); ok {
		presetLabel = local(pr.LabelZh, pr.LabelEn)
	}
	header := local(" 预览  ", " Preview  ") + rgbANSI(accCol) + presetLabel + muted + "  ·  " + shape + "  ·  " + sep

	innerW := max(24, min(w-4, 70))
	leftStr := joinSegs(leftIDs)
	rightStr := joinSegs(rightIDs)
	gapW := innerW - ansi.StringWidth(leftStr) - ansi.StringWidth(rightStr)
	if gapW < 2 {
		gapW = 2
	}
	statusRow := "  " + leftStr + strings.Repeat(" ", gapW) + rightStr
	rule := "  " + rgbANSI(borderCol) + strings.Repeat("─", innerW) + reset
	promptRow := "  " + rgbANSI(accCol) + "❯ " + muted + local("输入消息…", "Ask anything…") + reset

	switch shape {
	case "claude":
		// OMP 19.9's Claude shape docks right-side segments on the top rule
		// and left-side segments below the bottom rule.
		topRule := rule
		if rightStr != "" {
			rightW := ansi.StringWidth(rightStr)
			if innerW > rightW+3 {
				topRule = "  " + rgbANSI(borderCol) + strings.Repeat("─", innerW-rightW-2) + " " + reset +
					rightStr + " " + rgbANSI(borderCol) + "─" + reset
			}
		}
		bottomBar := ""
		if leftStr != "" {
			bottomBar = "  " + leftStr
		}
		return []string{header, topRule, promptRow, rule, bottomBar}
	case "box":
		topFill := max(1, innerW-ansi.StringWidth(leftStr)-ansi.StringWidth(rightStr)-4)
		top := "  " + rgbANSI(borderCol) + "╭─ " + reset + leftStr + " " + rgbANSI(borderCol) + strings.Repeat("─", topFill) + reset + " " + rightStr + rgbANSI(borderCol) + " ─╮" + reset
		midText := rgbANSI(accCol) + "❯ " + muted + local("输入消息…", "Ask anything…") + reset
		midPad := max(0, innerW-1-ansi.StringWidth(midText))
		mid := "  " + rgbANSI(borderCol) + "│ " + reset + midText + strings.Repeat(" ", midPad) + rgbANSI(borderCol) + "│" + reset
		bot := "  " + rgbANSI(borderCol) + "╰" + strings.Repeat("─", max(2, innerW)) + "╯" + reset
		return []string{header, top, mid, bot, "  " + muted + local("模型位置可在上方直接切换左/右/隐藏", "Move model/segments left, right, or hidden above")}
	default:
		if shape == "borderless" {
			return []string{header, "", promptRow, "", statusRow}
		}
		return []string{header, rule, promptRow, statusRow, rule}
	}
}

func (a *app) settingsMouse(m pointer) bool {
	p := a.page
	if p == nil || a.onBar(m.y) || a.clickBar {
		return false
	}
	if m.release {
		return true
	}
	if p.themePicker != nil {
		switch m.code {
		case 64:
			a.themePickerMove(p.themePicker, -1)
		case 65:
			a.themePickerMove(p.themePicker, 1)
		}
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
	if p.capture {
		return true
	}
	rows := a.preferences()
	if len(rows) == 0 {
		return true
	}
	a.dirty = true
	p.message = ""
	tabRows, split, subRow := a.settingsTabGeometry(w)
	switch {
	case m.code == 64:
		p.index = max(0, p.index-1)
	case m.code == 65:
		p.index = min(len(rows)-1, p.index+1)
	case m.code != 0 || x < 0 || x >= w:
		return true
	case y >= 1 && y <= tabRows:
		from, to := 0, split
		if y == 2 {
			from, to = split, len(settingsGroups)
		}
		count := to - from
		group := from + max(0, min(count-1, x*count/w))
		*p = settingsPage{group: group}
		if group == settingsMcpGroup {
			a.refreshProjectMcp()
		} else if group == settingsPersonalizeGroup {
			a.ompCfg = readOmpConfig(ompAgentDir())
			a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
		}
	case subRow >= 0 && y == subRow:
		sub := 0
		if x >= w/2 {
			sub = 1
		}
		if sub != p.sub {
			p.sub, p.index, p.top = sub, 0, 0
			a.ompCfg = readOmpConfig(ompAgentDir())
			if p.sub == settingsPersonalizeThemeSub {
				a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
			}
		}
	case y >= top && y < top+h && p.top+y-top < len(rows):
		p.index = p.top + y - top
		r := rows[p.index]
		if r.kind == "keys" {
			p.capture = true
			break
		}
		if r.kind == "check" {
			a.toggleProjectMcp(r.name)
			break
		}
		if r.kind == "action" {
			a.changePreference(r, "save")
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
