package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"go.yaml.in/yaml/v3"
)

var modelRestorePattern = regexp.MustCompile(`Could not restore model\s+([^\s"'\\]+)`)

type modelChoice struct {
	Selector      string
	Name          string
	Provider      string
	Badge         string
	ContextWindow int
	Reasoning     bool
	IsDefault     bool
	Custom        bool
	search        []string
}

type modelPickerState struct {
	tab          *tab
	tabNumber    int
	isBuddy      bool
	missingModel string
	models       []modelChoice
	loading      bool
	query        string
	selected     string
	cursor       int
	top          int
}

func parseMissingModelText(text string) string {
	plain := ansi.Strip(text)
	m := modelRestorePattern.FindStringSubmatch(plain)
	if len(m) < 2 {
		return ""
	}
	return clean(m[1])
}

func parseMissingModelLog(data []byte) string {
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		var entry struct {
			Message string `json:"message"`
			Err     struct {
				Name    string `json:"name"`
				Message string `json:"message"`
			} `json:"err"`
		}
		if json.Unmarshal([]byte(line), &entry) == nil {
			if entry.Err.Name == "SessionModelRestoreError" || strings.Contains(entry.Err.Message, "Could not restore model") {
				if sel := parseMissingModelText(entry.Err.Message); sel != "" {
					return sel
				}
			}
			if sel := parseMissingModelText(entry.Message); sel != "" {
				return sel
			}
			continue
		}
		if sel := parseMissingModelText(line); sel != "" {
			return sel
		}
	}
	return ""
}

func ompLogsDir() string {
	if agent := ompAgentDir(); agent != "" {
		return filepath.Join(filepath.Dir(agent), "logs")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".omp", "logs")
}

// detectMissingModel checks whether a crashed tab died because OMP could not
// restore its saved session model. Call before closing t.vt.
func detectMissingModel(t *tab, now time.Time) string {
	if t == nil {
		return ""
	}
	if t.vt != nil {
		if sel := parseMissingModelText(t.vt.Render()); sel != "" {
			return sel
		}
		if !t.vt.IsAltScreen() {
			n := t.vt.ScrollbackLen()
			start := max(0, n-80)
			sb := t.vt.Scrollback()
			if sb != nil {
				for i := n - 1; i >= start; i-- {
					if line := sb.Line(i); line != nil {
						if sel := parseMissingModelText(line.String()); sel != "" {
							return sel
						}
					}
				}
			}
		}
	}
	if t.process != nil && t.process.Pid > 0 {
		if dir := ompLogsDir(); dir != "" {
			dates := make([]string, 0, 4)
			addDate := func(tm time.Time) {
				if tm.IsZero() {
					return
				}
				d := tm.Format("2006-01-02")
				if !slices.Contains(dates, d) {
					dates = append(dates, d)
				}
			}
			addDate(now)
			addDate(now.UTC())
			addDate(t.started)
			addDate(t.started.UTC())
			for _, d := range dates {
				logPath := filepath.Join(dir, fmt.Sprintf("omp.%s.%d.log", d, t.process.Pid))
				if data, err := os.ReadFile(logPath); err == nil {
					if sel := parseMissingModelLog(data); sel != "" {
						return sel
					}
				}
			}
		}
	}
	return ""
}

func buildModelChoice(selector, name, provider string, contextWindow int, reasoning, isDefault bool) modelChoice {
	selector = strings.TrimSpace(selector)
	if provider == "" {
		if p, _, ok := strings.Cut(selector, "/"); ok {
			provider = p
		}
	}
	id := selector
	if _, rest, ok := strings.Cut(selector, "/"); ok {
		id = rest
	}
	display := clean(name)
	if display == "" {
		display = id
	}
	badge := ""
	if isDefault {
		badge = local("默认", "default")
	}
	return modelChoice{
		Selector:      selector,
		Name:          display,
		Provider:      provider,
		Badge:         badge,
		ContextWindow: contextWindow,
		Reasoning:     reasoning,
		IsDefault:     isDefault,
		search: switcherSearch(
			[]string{selector, display, provider, id, badge},
			map[bool]string{true: "default 默认", false: ""}[isDefault],
		),
	}
}

func loadLocalModelCatalog(agentDir string) []modelChoice {
	if agentDir == "" {
		return nil
	}
	var cfg struct {
		ModelRoles map[string]string `yaml:"modelRoles"`
	}
	if data, err := os.ReadFile(filepath.Join(agentDir, "config.yml")); err == nil {
		_ = yaml.Unmarshal(data, &cfg)
	}
	resolveRole := func(val string) string {
		val = strings.TrimSpace(val)
		if val == "" {
			return ""
		}
		if strings.HasPrefix(val, "@") {
			ref := strings.TrimPrefix(val, "@")
			target := strings.TrimSpace(cfg.ModelRoles[ref])
			if strings.HasPrefix(target, "@") {
				return ""
			}
			return target
		}
		return val
	}
	defaultModel := resolveRole(cfg.ModelRoles["default"])
	if !libraryModel.MatchString(defaultModel) {
		defaultModel = ""
	}

	var catalog struct {
		Providers map[string]struct {
			Models []struct {
				ID            string `yaml:"id"`
				Name          string `yaml:"name"`
				Kind          string `yaml:"kind"`
				ContextWindow int    `yaml:"contextWindow"`
				Reasoning     bool   `yaml:"reasoning"`
			} `yaml:"models"`
		} `yaml:"providers"`
	}
	if data, err := os.ReadFile(filepath.Join(agentDir, "models.yml")); err == nil {
		_ = yaml.Unmarshal(data, &catalog)
	}

	providers := make([]string, 0, len(catalog.Providers))
	for p := range catalog.Providers {
		providers = append(providers, p)
	}
	slices.Sort(providers)

	seen := map[string]bool{}
	var out []modelChoice
	add := func(c modelChoice) {
		key := strings.ToLower(c.Selector)
		if c.Selector == "" || seen[key] || !libraryModel.MatchString(c.Selector) {
			return
		}
		seen[key] = true
		out = append(out, c)
	}

	// Collect provider models first so we can enrich the pinned default entry.
	var yamlModels []modelChoice
	var defaultChoice *modelChoice
	for _, p := range providers {
		for _, m := range catalog.Providers[p].Models {
			if m.ID == "" {
				continue
			}
			if m.Kind != "" && !strings.EqualFold(m.Kind, "chat") {
				continue
			}
			sel := p + "/" + m.ID
			isDef := defaultModel != "" && strings.EqualFold(sel, defaultModel)
			c := buildModelChoice(sel, m.Name, p, m.ContextWindow, m.Reasoning, isDef)
			if isDef && defaultChoice == nil {
				cc := c
				defaultChoice = &cc
			} else {
				yamlModels = append(yamlModels, c)
			}
		}
	}

	if defaultChoice != nil {
		add(*defaultChoice)
	} else if defaultModel != "" {
		add(buildModelChoice(defaultModel, "", "", 0, false, true))
	}
	for _, c := range yamlModels {
		add(c)
	}
	roleKeys := make([]string, 0, len(cfg.ModelRoles))
	for k := range cfg.ModelRoles {
		roleKeys = append(roleKeys, k)
	}
	slices.Sort(roleKeys)
	for _, k := range roleKeys {
		sel := resolveRole(cfg.ModelRoles[k])
		if sel != "" && libraryModel.MatchString(sel) {
			add(buildModelChoice(sel, "", "", 0, false, strings.EqualFold(sel, defaultModel)))
		}
	}
	return out
}

func mergeOMPModelsJSON(existing []modelChoice, data []byte) []modelChoice {
	var payload struct {
		Models []struct {
			Provider      string `json:"provider"`
			Kind          string `json:"kind"`
			ID            string `json:"id"`
			Selector      string `json:"selector"`
			Name          string `json:"name"`
			ContextWindow int    `json:"contextWindow"`
			Reasoning     bool   `json:"reasoning"`
		} `json:"models"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return existing
	}
	out := slices.Clone(existing)
	seen := make(map[string]bool, len(out))
	for _, m := range out {
		seen[strings.ToLower(m.Selector)] = true
	}
	for _, m := range payload.Models {
		if m.Kind != "" && !strings.EqualFold(m.Kind, "chat") {
			continue
		}
		sel := strings.TrimSpace(m.Selector)
		if sel == "" && m.Provider != "" && m.ID != "" {
			sel = m.Provider + "/" + m.ID
		}
		if sel == "" || !libraryModel.MatchString(sel) {
			continue
		}
		key := strings.ToLower(sel)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, buildModelChoice(sel, m.Name, m.Provider, m.ContextWindow, m.Reasoning, false))
	}
	return out
}

func (a *app) fetchModelCatalogAsync(mp *modelPickerState) {
	if a.events == nil || a.exe == "" {
		return
	}
	lowerExe := strings.ToLower(a.exe)
	if strings.HasSuffix(lowerExe, ".test.exe") || strings.HasSuffix(lowerExe, ".test") {
		return
	}
	mp.loading = true
	exe := a.exe
	events := a.events
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "models", "--json", "--no-extensions")
		data, err := cmd.Output()
		events <- event{call: func() {
			if a.modelPick != mp {
				return
			}
			mp.loading = false
			if err == nil && len(data) > 0 {
				mp.models = mergeOMPModelsJSON(mp.models, data)
				mp.reconcile(filteredModelChoices(mp.models, mp.query))
			}
			a.dirty = true
		}}
	}()
}

func filteredModelChoices(models []modelChoice, query string) []modelChoice {
	trimmed := strings.TrimSpace(query)
	tokens := strings.Fields(strings.ToLower(trimmed))
	type rankedChoice struct {
		choice modelChoice
		rank   int // 0=exact selector, 1=substring all tokens, 2=fuzzy subsequence
	}
	var ranked []rankedChoice
	exact := false
	for _, m := range models {
		isExact := trimmed != "" && strings.EqualFold(m.Selector, trimmed)
		if isExact {
			exact = true
		}
		if len(tokens) == 0 {
			ranked = append(ranked, rankedChoice{choice: m, rank: 0})
			continue
		}
		ok := true
		allSubstr := true
		for _, tok := range tokens {
			matched := false
			tokSubstr := false
			for _, field := range m.search {
				if strings.Contains(field, tok) {
					matched = true
					tokSubstr = true
					break
				}
				if fuzzySubsequence(tok, field) {
					matched = true
				}
			}
			if !matched {
				ok = false
				break
			}
			if !tokSubstr {
				allSubstr = false
			}
		}
		if ok {
			rank := 2
			if isExact {
				rank = 0
			} else if allSubstr {
				rank = 1
			}
			ranked = append(ranked, rankedChoice{choice: m, rank: rank})
		}
	}
	if len(tokens) > 0 {
		slices.SortStableFunc(ranked, func(a, b rankedChoice) int {
			return cmp.Compare(a.rank, b.rank)
		})
	}
	out := make([]modelChoice, 0, len(ranked)+1)
	for _, r := range ranked {
		out = append(out, r.choice)
	}
	if trimmed != "" && !exact && libraryModel.MatchString(trimmed) {
		out = append(out, modelChoice{
			Selector: trimmed,
			Name:     fmt.Sprintf(local("使用 \"%s\" 启动", "Launch with \"%s\""), trimmed),
			Badge:    local("自定义", "custom"),
			Custom:   true,
			search:   switcherSearch([]string{trimmed}),
		})
	}
	return out
}

func (mp *modelPickerState) selectIndex(items []modelChoice, i int) {
	if len(items) == 0 {
		mp.cursor, mp.selected = 0, ""
		return
	}
	mp.cursor = max(0, min(i, len(items)-1))
	mp.selected = items[mp.cursor].Selector
}

func (mp *modelPickerState) reconcile(items []modelChoice) bool {
	if mp.selected != "" {
		for i := range items {
			if items[i].Selector == mp.selected {
				mp.cursor = i
				return true
			}
		}
	}
	mp.selectIndex(items, mp.cursor)
	return len(items) > 0
}

func (a *app) openModelPicker(target *tab, missingModel string) {
	if target == nil {
		return
	}
	a.closeFind()
	a.closeSettings()
	a.closeSwitcher()
	a.closeTabMenu()
	a.rename = nil
	a.barClick, a.barClickAt = nil, time.Time{}
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	a.deselect()
	a.clearAllHovers()
	a.foldDown = nil
	a.side.focus = false
	models := loadLocalModelCatalog(ompAgentDir())
	mp := &modelPickerState{
		tab:          target,
		tabNumber:    target.number,
		isBuddy:      target.buddy,
		missingModel: missingModel,
		models:       models,
	}
	if len(models) > 0 {
		mp.selected = models[0].Selector
	}
	a.modelPick = mp
	a.fetchModelCatalogAsync(mp)
	a.dirty, a.barDirty = true, true
}

func (a *app) closeModelPicker() {
	if a.modelPick == nil {
		return
	}
	a.modelPick = nil
	a.dirty, a.barDirty = true, true
}

func (a *app) modelPickerMove(delta int) {
	mp := a.modelPick
	if mp == nil {
		return
	}
	items := filteredModelChoices(mp.models, mp.query)
	mp.reconcile(items)
	if n := len(items); n > 0 {
		mp.selectIndex(items, ((mp.cursor+delta)%n+n)%n)
	}
	a.dirty = true
}

func (a *app) modelPickerSetQuery(query string) {
	mp := a.modelPick
	if mp == nil {
		return
	}
	mp.query = query
	mp.selected = ""
	mp.cursor = 0
	mp.top = 0
	a.dirty = true
}

func (a *app) modelPickerActivate(choice modelChoice) {
	mp := a.modelPick
	if mp == nil {
		return
	}
	target := mp.tab
	a.closeModelPicker()
	idx := slices.Index(a.tabs, target)
	if idx < 0 {
		a.alert(local("目标标签已关闭", "Target tab closed"))
		return
	}
	target.missingModel = ""
	target.failed = false
	target.stateError = false
	target.launchModel = choice.Selector
	a.selectTab(idx)
	a.dirty, a.barDirty = true, true
}

func (a *app) modelPickerKey(k press) bool {
	mp := a.modelPick
	if mp == nil {
		return false
	}
	seq := k.seq
	if len(seq) == 0 {
		return true
	}
	if !a.pasting {
		if c, ok := readChord(seq); ok {
			switch {
			case c == (chord{keyEsc, 0}):
				a.closeModelPicker()
				return true
			case c == (chord{keyUp, 0}):
				a.modelPickerMove(-1)
				return true
			case c == (chord{keyDown, 0}):
				a.modelPickerMove(1)
				return true
			case c.key == keyPageUp && c.mods == 0:
				a.modelPickerMove(-max(1, a.h-8))
				return true
			case c.key == keyPageDown && c.mods == 0:
				a.modelPickerMove(max(1, a.h-8))
				return true
			case c.key == keyHome && c.mods == 0:
				mp.selectIndex(filteredModelChoices(mp.models, mp.query), 0)
				a.dirty = true
				return true
			case c.key == keyEnd && c.mods == 0:
				items := filteredModelChoices(mp.models, mp.query)
				mp.selectIndex(items, len(items)-1)
				a.dirty = true
				return true
			case c.key == keyEnter && c.mods == 0:
				items := filteredModelChoices(mp.models, mp.query)
				if mp.reconcile(items) {
					a.modelPickerActivate(items[mp.cursor])
				}
				return true
			case c.key == keyBackspace && c.mods&^ctrlMod == 0:
				if c.mods&ctrlMod != 0 {
					if mp.query != "" {
						a.modelPickerSetQuery("")
					}
					return true
				}
				if runes := []rune(mp.query); len(runes) > 0 {
					a.modelPickerSetQuery(string(runes[:len(runes)-1]))
				}
				return true
			case c == (chord{'u', ctrlMod}):
				if mp.query != "" {
					a.modelPickerSetQuery("")
				}
				return true
			}
		}
	}
	if text, ok := findTyped(seq); ok {
		runes := []rune(mp.query)
		for _, ch := range []rune(text) {
			if len(runes) >= maxSwitchQuery {
				break
			}
			runes = append(runes, ch)
		}
		a.modelPickerSetQuery(string(runes))
	}
	return true
}

func (a *app) modelPickerGeometry(itemCount int) switcherGeom {
	boxW := min(76, a.w-4)
	if a.w < 28 || a.h < 10 || boxW < 24 {
		return switcherGeom{
			compact:  true,
			boxLeft:  0,
			boxTop:   0,
			boxW:     a.w,
			boxH:     a.h,
			listTopY: 2,
			listCap:  max(0, a.h-2),
		}
	}
	maxBox := a.h
	if a.h >= 12 {
		maxBox = a.h - 2
	}
	desiredList := max(1, itemCount)
	// Chrome: top border, title, subtitle, search, separator, separator, footer, bottom border = 8 rows.
	boxH := min(maxBox, 8+desiredList)
	listCap := boxH - 8
	if listCap < 1 {
		listCap = 1
		boxH = 9
	}
	leftMargin := (a.w - boxW) / 2
	topMargin := (a.h - boxH) / 2
	return switcherGeom{
		compact:  false,
		boxLeft:  leftMargin,
		boxTop:   topMargin,
		boxW:     boxW,
		boxH:     boxH,
		listTopY: topMargin + 5,
		listCap:  listCap,
	}
}

func modelPickerVisibleTop(top, listCap, cursor, total int) int {
	if total <= listCap || listCap <= 0 {
		return 0
	}
	if top < 0 {
		top = 0
	}
	if cursor < top {
		top = cursor
	}
	if cursor >= top+listCap {
		top = cursor - listCap + 1
	}
	return max(0, min(top, total-listCap))
}

func (a *app) modelPickerMouse(p pointer) {
	mp := a.modelPick
	if mp == nil || p.release {
		return
	}
	switch p.code {
	case 64:
		a.modelPickerMove(-1)
	case 65:
		a.modelPickerMove(1)
	case 0:
		if a.onBar(p.y) {
			return
		}
		items := filteredModelChoices(mp.models, mp.query)
		g := a.modelPickerGeometry(len(items))
		px := p.x - 1 - a.panelOffset()
		py := a.paneY(p.y)
		if !g.compact && (px < g.boxLeft || px >= g.boxLeft+g.boxW || py < g.boxTop || py >= g.boxTop+g.boxH) {
			a.closeModelPicker()
			return
		}
		rowIdx := py - g.listTopY
		if rowIdx < 0 || rowIdx >= g.listCap {
			return
		}
		if !g.compact && (px <= g.boxLeft || px >= g.boxLeft+g.boxW-1) {
			return
		}
		idx := mp.top + rowIdx
		if idx >= 0 && idx < len(items) {
			mp.selectIndex(items, idx)
			a.modelPickerActivate(items[idx])
		}
	}
}

func (a *app) modelPickerHover(p pointer) {
	mp := a.modelPick
	if mp == nil || a.onBar(p.y) {
		return
	}
	items := filteredModelChoices(mp.models, mp.query)
	g := a.modelPickerGeometry(len(items))
	px := p.x - 1 - a.panelOffset()
	py := a.paneY(p.y)
	rowIdx := py - g.listTopY
	if rowIdx < 0 || rowIdx >= g.listCap {
		return
	}
	if !g.compact && (px <= g.boxLeft || px >= g.boxLeft+g.boxW-1) {
		return
	}
	idx := mp.top + rowIdx
	if idx >= 0 && idx < len(items) && idx != mp.cursor {
		mp.selectIndex(items, idx)
		a.dirty = true
	}
}

func modelPickerTitleLine(shown, total int, loading bool, width int) string {
	if width <= 0 {
		return ""
	}
	title := " " + local("模型不可用 · 选择替代模型", "Model unavailable · Choose replacement")
	if shown != total {
		title += fmt.Sprintf("  %d/%d", shown, total)
	} else {
		title += fmt.Sprintf("  %d", total)
	}
	if loading {
		title += " · " + local("加载中…", "Loading…")
	}
	return panelBG + stateAmber + "\x1b[1m" + fillLine(cut(title, width), width) + reset
}

func modelPickerSubtitleLine(mp *modelPickerState, width int) string {
	if width <= 0 {
		return ""
	}
	var text string
	if mp.isBuddy {
		text = fmt.Sprintf(local(" ! Buddy 原模型 %s 无法恢复", " ! Buddy could not restore model %s"), mp.missingModel)
	} else {
		text = fmt.Sprintf(local(" ! 标签 %d 原模型 %s 无法恢复", " ! Tab %d could not restore model %s"), mp.tabNumber, mp.missingModel)
	}
	return panelBG + muted + fillLine(cut(text, width), width) + reset
}

func modelPickerSearchLine(query string, width int) string {
	if width <= 0 {
		return ""
	}
	prefix := " ❯ "
	prefixW := ansi.StringWidth(prefix)
	if width <= prefixW+1 {
		plain := cut(prefix+query+"▌", width)
		return panelBG + accent + "\x1b[1m" + fillLine(plain, width) + reset
	}
	avail := width - prefixW - 1
	var b strings.Builder
	b.WriteString(panelBG + accent + "\x1b[1m" + prefix + reset + panelBG)
	if strings.TrimSpace(query) == "" {
		ph := cut(local("输入关键词或模型 ID 过滤…", "Filter by name or model ID…"), avail)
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

func modelPickerItemLine(m modelChoice, query string, width int, selected bool) string {
	if width <= 0 {
		return ""
	}
	bgStyle, fg, mark := panelBG, pale, "  "
	if selected {
		bgStyle, fg, mark = selectedBG, pale+"\x1b[1m", "› "
	}
	icon, iconColor := "·", stateDim
	if m.IsDefault {
		icon, iconColor = "★", stateAmber
	} else if m.Custom {
		icon, iconColor = "+", accent
	}
	leftW := 1 + 2 + ansi.StringWidth(icon) + 1
	avail := width - leftW - 1
	if avail < 0 {
		return bgStyle + fg + fillLine(cut(mark+icon+" "+m.Name, width), width) + reset
	}
	detail := m.Selector
	if m.Badge != "" {
		detail = cmp.Or(m.Badge, "")
		if !m.Custom && m.Selector != "" {
			detail += " · " + m.Selector
		}
	}
	detailText, gap := "", 0
	if avail >= 10 && detail != "" {
		maxDetail := avail / 2
		if maxDetail >= 4 {
			detailText = cut(detail, maxDetail)
			gap = 1
		}
	}
	titleAvail := max(0, avail-ansi.StringWidth(detailText)-gap)
	titleText := cut(clean(m.Name), titleAvail)
	used := leftW + ansi.StringWidth(titleText) + gap + ansi.StringWidth(detailText)
	pad := max(0, width-used)
	matchStyle := bgStyle + accent + "\x1b[1m"
	line := bgStyle + " " + mark + iconColor + icon + reset + bgStyle + " " + paintMatchedRunes(titleText, query, bgStyle+fg, matchStyle)
	if gap > 0 || detailText != "" {
		line += bgStyle + strings.Repeat(" ", gap) + muted + detailText + reset
	}
	line += bgStyle + strings.Repeat(" ", pad) + reset
	return line
}

func modelPickerFooterLine(width int) string {
	if width <= 0 {
		return ""
	}
	hint := local(" ↑↓ 选择 · Enter 用所选模型打开 · Esc 取消", " ↑↓ Select · Enter launch with model · Esc cancel")
	return panelBG + muted + fillLine(cut(hint, width), width) + reset
}

func (a *app) modelPickerBox() *overlayBox {
	mp := a.modelPick
	if mp == nil || a.w <= 0 || a.h <= 0 {
		return nil
	}
	items := filteredModelChoices(mp.models, mp.query)
	mp.reconcile(items)
	g := a.modelPickerGeometry(len(items))

	if g.compact {
		rows := make([]string, a.h)
		rows[0] = modelPickerSubtitleLine(mp, a.w)
		if a.h >= 2 {
			rows[1] = modelPickerSearchLine(mp.query, a.w)
		}
		if g.listCap > 0 {
			mp.top = modelPickerVisibleTop(mp.top, g.listCap, mp.cursor, len(items))
		}
		for i := 0; i < g.listCap; i++ {
			y := i + 2
			if len(items) == 0 {
				if i == 0 {
					rows[y] = panelBG + muted + fillLine("  "+local("没有匹配模型，可直接输入 ID", "No match; type a model ID"), a.w) + reset
				} else {
					rows[y] = panelBG + strings.Repeat(" ", a.w) + reset
				}
				continue
			}
			idx := mp.top + i
			if idx >= len(items) {
				rows[y] = panelBG + strings.Repeat(" ", a.w) + reset
				continue
			}
			rows[y] = modelPickerItemLine(items[idx], mp.query, a.w, idx == mp.cursor)
		}
		return &overlayBox{top: 0, left: 0, width: a.w, rows: rows, dimBackdrop: false}
	}

	inner := g.boxW - 2
	mp.top = modelPickerVisibleTop(mp.top, g.listCap, mp.cursor, len(items))
	thumbStart, thumbEnd, hasThumb := scrollThumb(mp.top, g.listCap, len(items))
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
	box = append(box, wrap(modelPickerTitleLine(len(items), len(mp.models), mp.loading, inner), false))
	box = append(box, wrap(modelPickerSubtitleLine(mp, inner), false))
	box = append(box, wrap(modelPickerSearchLine(mp.query, inner), false))
	box = append(box, separator)
	for i := 0; i < g.listCap; i++ {
		thumb := hasThumb && i >= thumbStart && i < thumbEnd
		if len(items) == 0 {
			if i == 0 {
				box = append(box, wrap(panelBG+muted+fillLine(" "+local("没有匹配模型，可直接输入 provider/model", "No match; type provider/model"), inner)+reset, thumb))
			} else {
				box = append(box, wrap(blankInner, thumb))
			}
			continue
		}
		idx := mp.top + i
		if idx >= len(items) {
			box = append(box, wrap(blankInner, thumb))
			continue
		}
		box = append(box, wrap(modelPickerItemLine(items[idx], mp.query, inner, idx == mp.cursor), thumb))
	}
	box = append(box, separator)
	box = append(box, wrap(modelPickerFooterLine(inner), false))
	box = append(box, borderBottom)
	return &overlayBox{top: g.boxTop, left: g.boxLeft, width: g.boxW, rows: box, dimBackdrop: true}
}

func (a *app) modelPickerOverlay() []string {
	box := a.modelPickerBox()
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
