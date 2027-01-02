package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DingTom23/omp-tabs/internal/yamledit"
	"go.yaml.in/yaml/v3"
)

type ompStatusLineConfig struct {
	Preset         string
	Separator      string
	LeftSegments   []string
	RightSegments  []string
	ShowProvider   *bool
	PathAbbreviate *bool
}

type ompAppearanceConfig struct {
	ThemeDark     string
	ThemeLight    string
	ComposerShape string
	SymbolPreset  string
	StatusLine    ompStatusLineConfig
}

type ompLayoutPreset struct {
	ID            string
	LabelZh       string
	LabelEn       string
	ComposerShape string
	Preset        string
	Separator     string
	Left          []string
	Right         []string
	ShowProvider  *bool
}

type ompStatusLinePreset struct {
	Left  []string
	Right []string
}

type statusSegmentDef struct {
	ID      string
	LabelZh string
	LabelEn string
	Sample  string
}

func boolPtr(v bool) *bool { return &v }

var (
	statusSeparatorOptions = []string{"none", "powerline", "powerline-thin", "slash", "pipe", "block", "ascii"}
	ompLayoutPresets       = []ompLayoutPreset{
		{
			ID:            "claude-code",
			LabelZh:       "Claude Code 极简",
			LabelEn:       "Claude Code",
			ComposerShape: "claude",
			Preset:        "custom",
			Separator:     "none",
			Left:          []string{"path", "git"},
			Right:         []string{"model", "context_pct", "cost"},
			ShowProvider:  boolPtr(false),
		},
		{
			ID:            "claude-model-left",
			LabelZh:       "Claude · 模型在左",
			LabelEn:       "Claude · Model left",
			ComposerShape: "claude",
			Preset:        "custom",
			Separator:     "none",
			Left:          []string{"model", "path", "git"},
			Right:         []string{"context_pct", "cost"},
			ShowProvider:  boolPtr(false),
		},
		{
			ID:            "omp-powerline",
			LabelZh:       "OMP 经典 Powerline",
			LabelEn:       "OMP Powerline",
			ComposerShape: "box",
			Preset:        "default",
			Separator:     "powerline",
		},
		{
			ID:            "minimal-focus",
			LabelZh:       "极简专注",
			LabelEn:       "Minimal focus",
			ComposerShape: "borderless",
			Preset:        "custom",
			Separator:     "none",
			Left:          []string{"model"},
			Right:         []string{"context_pct"},
			ShowProvider:  boolPtr(false),
		},
		{
			ID:            "full-telemetry",
			LabelZh:       "全量监控",
			LabelEn:       "Full telemetry",
			ComposerShape: "box",
			Preset:        "custom",
			Separator:     "powerline-thin",
			Left:          []string{"pi", "model", "mode", "path", "git"},
			Right:         []string{"token_total", "context_pct", "cost", "subagents"},
			ShowProvider:  boolPtr(true),
		},
	}
	// Mirrors OMP's bundled status-line presets (v19.8.14). Explicit left/right
	// segments only override a preset when the preset is custom.
	ompStatusLinePresets = map[string]ompStatusLinePreset{
		"default": {
			Left:  []string{"pi", "vim", "model", "mode", "collab", "stream", "path", "git", "pr", "context_pct", "cost"},
			Right: []string{"session_name"},
		},
		"minimal": {
			Left:  []string{"vim", "path", "git"},
			Right: []string{"session_name", "mode", "context_pct"},
		},
		"compact": {
			Left:  []string{"vim", "model", "mode", "git", "pr"},
			Right: []string{"session_name", "cost", "context_pct"},
		},
		"full": {
			Left:  []string{"pi", "vim", "hostname", "model", "mode", "path", "git", "pr", "subagents"},
			Right: []string{"session_name", "cache_hit", "token_in", "token_out", "token_rate", "cache_read", "cache", "usage", "cost", "context_pct", "time_spent", "time"},
		},
		"nerd": {
			Left:  []string{"pi", "vim", "hostname", "model", "mode", "path", "git", "pr", "session", "subagents"},
			Right: []string{"session_name", "token_in", "token_out", "cache_read", "cache_write", "token_rate", "cache", "usage", "cost", "context_pct", "context_total", "time_spent", "time"},
		},
		"ascii": {
			Left:  []string{"vim", "model", "mode", "path", "git", "pr"},
			Right: []string{"session_name", "token_total", "cost", "context_pct"},
		},
		"custom": {
			Left:  []string{"vim", "model", "mode", "path", "git", "pr"},
			Right: []string{"session_name", "token_total", "cost", "context_pct"},
		},
	}
	statusSegmentDefs = []statusSegmentDef{
		{ID: "model", LabelZh: "模型名称", LabelEn: "Model name", Sample: "DeepSeek V4.1"},
		{ID: "path", LabelZh: "当前路径", LabelEn: "Working path", Sample: "~/omp-tabs"},
		{ID: "git", LabelZh: "Git 分支", LabelEn: "Git status", Sample: "⎇ main"},
		{ID: "context_pct", LabelZh: "上下文占比", LabelEn: "Context %", Sample: "11%"},
		{ID: "cost", LabelZh: "会话花费", LabelEn: "Session cost", Sample: "$0.02"},
		{ID: "mode", LabelZh: "角色", LabelEn: "Role", Sample: "Plan"},
		{ID: "effort", LabelZh: "思考强度", LabelEn: "Effort", Sample: "high"},
		{ID: "token_total", LabelZh: "Token 用量", LabelEn: "Total tokens", Sample: "700K"},
		{ID: "subagents", LabelZh: "子代理", LabelEn: "Subagents", Sample: "2 sub"},
		{ID: "session_name", LabelZh: "会话名", LabelEn: "Session name", Sample: "theme-work"},
	}
)

type runtimeThemeItem struct {
	Name   string            `json:"name"`
	Dark   *bool             `json:"dark,omitempty"`
	Tokens map[string]string `json:"tokens,omitempty"`
}

type runtimeThemeReport struct {
	Name    string             `json:"name"`
	Dark    bool               `json:"dark"`
	Tokens  map[string]string  `json:"tokens"`
	Themes  []runtimeThemeItem `json:"themes"`
	Updated int64              `json:"updated,omitempty"`
}

type themeEntry struct {
	ID      string
	Label   string
	Source  string // "builtin", "bundled", "user", "project"
	Light   bool
	Palette themePalette
	Path    string // non-empty for user/project JSON files on disk
}

var (
	composerShapeOptions = []string{"box", "claude", "pi", "rule", "borderless"}
	symbolPresetOptions  = []string{"unicode", "nerd", "ascii"}
)

func ompGlobalConfigPath(agentDir string) string {
	if agentDir == "" {
		return ""
	}
	return filepath.Join(agentDir, "config.yml")
}

func readOmpConfig(agentDir string) ompAppearanceConfig {
	cfg := ompAppearanceConfig{
		ThemeDark:     "titanium",
		ThemeLight:    "light",
		ComposerShape: "box",
		SymbolPreset:  "unicode",
	}
	if agentDir == "" {
		return cfg
	}
	data, err := os.ReadFile(ompGlobalConfigPath(agentDir))
	if err != nil {
		return cfg
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return cfg
	}
	if themeMap, ok := lookupYAMLMap(root, "theme"); ok {
		if v := lookupYAMLString(themeMap, "dark"); v != "" {
			cfg.ThemeDark = v
		}
		if v := lookupYAMLString(themeMap, "light"); v != "" {
			cfg.ThemeLight = v
		}
	}
	if compMap, ok := lookupYAMLMap(root, "composer"); ok {
		if v := lookupYAMLString(compMap, "shape"); v != "" {
			cfg.ComposerShape = v
		}
	}
	if v := lookupYAMLString(root, "symbolPreset"); v != "" {
		cfg.SymbolPreset = v
	}
	if slMap, ok := lookupYAMLMap(root, "statusLine"); ok {
		cfg.StatusLine.Preset = lookupYAMLString(slMap, "preset")
		cfg.StatusLine.Separator = lookupYAMLString(slMap, "separator")
		cfg.StatusLine.LeftSegments = lookupYAMLStringSlice(slMap, "leftSegments")
		cfg.StatusLine.RightSegments = lookupYAMLStringSlice(slMap, "rightSegments")
		if opts, ok := lookupYAMLMap(slMap, "segmentOptions"); ok {
			if modelOpts, ok := lookupYAMLMap(opts, "model"); ok {
				cfg.StatusLine.ShowProvider = lookupYAMLBoolPtr(modelOpts, "showProvider")
			}
			if pathOpts, ok := lookupYAMLMap(opts, "path"); ok {
				cfg.StatusLine.PathAbbreviate = lookupYAMLBoolPtr(pathOpts, "abbreviate")
			}
		}
	}
	return cfg
}

func lookupYAMLStringSlice(m map[string]any, key string) []string {
	for k, v := range m {
		if !strings.EqualFold(k, key) {
			continue
		}
		raw, ok := v.([]any)
		if !ok {
			return nil
		}
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok {
				s = strings.TrimSpace(s)
				if s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	}
	return nil
}

func lookupYAMLBoolPtr(m map[string]any, key string) *bool {
	for k, v := range m {
		if !strings.EqualFold(k, key) {
			continue
		}
		if b, ok := v.(bool); ok {
			return boolPtr(b)
		}
	}
	return nil
}

func boolOptEqual(a, b *bool) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func detectLayoutPreset(cfg ompAppearanceConfig) string {
	sl := cfg.StatusLine
	curShape := cmp.Or(cfg.ComposerShape, "box")
	curPreset := cmp.Or(sl.Preset, "default")
	curSep := cmp.Or(sl.Separator, "powerline")
	curLeft, curRight := effectiveSegments(sl)
	for _, p := range ompLayoutPresets {
		if curShape != p.ComposerShape || curPreset != p.Preset || curSep != p.Separator {
			continue
		}
		wantLeft, wantRight := p.Left, p.Right
		if p.Preset != "custom" {
			wantLeft, wantRight = effectiveSegments(ompStatusLineConfig{Preset: p.Preset})
		}
		if !slices.Equal(curLeft, wantLeft) || !slices.Equal(curRight, wantRight) {
			continue
		}
		if p.ShowProvider != nil && !boolOptEqual(sl.ShowProvider, p.ShowProvider) {
			continue
		}
		return p.ID
	}
	return "custom"
}

func findLayoutPreset(id string) (ompLayoutPreset, bool) {
	for _, p := range ompLayoutPresets {
		if p.ID == id {
			return p, true
		}
	}
	return ompLayoutPreset{}, false
}

func effectiveSegments(sl ompStatusLineConfig) (left, right []string) {
	presetID := strings.ToLower(strings.TrimSpace(sl.Preset))
	if presetID == "" {
		presetID = "default"
	}
	preset, ok := ompStatusLinePresets[presetID]
	if !ok {
		presetID = "default"
		preset = ompStatusLinePresets[presetID]
	}
	if presetID != "custom" {
		return slices.Clone(preset.Left), slices.Clone(preset.Right)
	}
	left, right = preset.Left, preset.Right
	if sl.LeftSegments != nil {
		left = sl.LeftSegments
	}
	if sl.RightSegments != nil {
		right = sl.RightSegments
	}
	return slices.Clone(left), slices.Clone(right)
}

func segmentSlot(sl ompStatusLineConfig, segID string) (side string, pos int) {
	left, right := effectiveSegments(sl)
	if i := slices.Index(left, segID); i >= 0 {
		return "left", i + 1
	}
	if i := slices.Index(right, segID); i >= 0 {
		return "right", i + 1
	}
	return "off", 0
}

func formatYAMLInlineList(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	return "[" + strings.Join(items, ", ") + "]"
}

func saveOmpPathSetting(agentDir string, path []string, value string) error {
	cfgPath := ompGlobalConfigPath(agentDir)
	if cfgPath == "" {
		return errors.New(local("未找到 OMP 配置目录", "OMP config directory not found"))
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := yamledit.SetPath(data, path, value, local)
	if err != nil {
		return err
	}
	if bytes.Equal(out, data) {
		return nil
	}
	return writeFileAtomicMode(cfgPath, out, 0o600)
}

func applyOmpEdits(agentDir string, edits []struct {
	path  []string
	value string
}) error {
	cfgPath := ompGlobalConfigPath(agentDir)
	if cfgPath == "" {
		return errors.New(local("未找到 OMP 配置目录", "OMP config directory not found"))
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out := data
	for _, e := range edits {
		next, err := yamledit.SetPath(out, e.path, e.value, local)
		if err != nil {
			return err
		}
		out = next
	}
	if bytes.Equal(out, data) {
		return nil
	}
	return writeFileAtomicMode(cfgPath, out, 0o600)
}

func applyOmpLayoutPreset(agentDir, presetID string) (ompAppearanceConfig, error) {
	p, ok := findLayoutPreset(presetID)
	if !ok {
		return readOmpConfig(agentDir), fmt.Errorf(local("未知布局预设：%s", "unknown layout preset: %s"), presetID)
	}
	leftVal := ""
	rightVal := ""
	if p.Preset == "custom" {
		leftVal = formatYAMLInlineList(p.Left)
		rightVal = formatYAMLInlineList(p.Right)
	}
	showProv := ""
	if p.ShowProvider != nil {
		if *p.ShowProvider {
			showProv = "true"
		} else {
			showProv = "false"
		}
	}
	err := applyOmpEdits(agentDir, []struct {
		path  []string
		value string
	}{
		{[]string{"composer", "shape"}, p.ComposerShape},
		{[]string{"statusLine", "preset"}, p.Preset},
		{[]string{"statusLine", "separator"}, p.Separator},
		{[]string{"statusLine", "leftSegments"}, leftVal},
		{[]string{"statusLine", "rightSegments"}, rightVal},
		{[]string{"statusLine", "segmentOptions", "model", "showProvider"}, showProv},
	})
	if err != nil {
		return readOmpConfig(agentDir), err
	}
	return readOmpConfig(agentDir), nil
}

func saveStatusSegments(agentDir string, left, right []string) (ompAppearanceConfig, error) {
	err := applyOmpEdits(agentDir, []struct {
		path  []string
		value string
	}{
		{[]string{"statusLine", "preset"}, "custom"},
		{[]string{"statusLine", "leftSegments"}, formatYAMLInlineList(left)},
		{[]string{"statusLine", "rightSegments"}, formatYAMLInlineList(right)},
	})
	if err != nil {
		return readOmpConfig(agentDir), err
	}
	return readOmpConfig(agentDir), nil
}

func setStatusSegmentSlot(agentDir string, cfg ompAppearanceConfig, segID, side string) (ompAppearanceConfig, error) {
	left, right := effectiveSegments(cfg.StatusLine)
	left = slices.DeleteFunc(left, func(s string) bool { return s == segID })
	right = slices.DeleteFunc(right, func(s string) bool { return s == segID })
	switch side {
	case "left":
		left = append(left, segID)
	case "right":
		right = append(right, segID)
	}
	return saveStatusSegments(agentDir, left, right)
}

func moveStatusSegment(agentDir string, cfg ompAppearanceConfig, segID string, delta int) (ompAppearanceConfig, error) {
	left, right := effectiveSegments(cfg.StatusLine)
	swapIn := func(list []string) ([]string, bool) {
		idx := slices.Index(list, segID)
		if idx < 0 {
			return list, false
		}
		target := idx + delta
		if target < 0 || target >= len(list) {
			return list, false
		}
		list[idx], list[target] = list[target], list[idx]
		return list, true
	}
	changed := false
	if left, changed = swapIn(left); !changed {
		right, changed = swapIn(right)
	}
	if !changed {
		return cfg, nil
	}
	return saveStatusSegments(agentDir, left, right)
}

func lookupYAMLMap(m map[string]any, key string) (map[string]any, bool) {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			sub, ok := v.(map[string]any)
			return sub, ok
		}
	}
	return nil, false
}

func lookupYAMLString(m map[string]any, key string) string {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			if s, ok := v.(string); ok {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func writeFileAtomicMode(path string, data []byte, defaultMode os.FileMode) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	mode := defaultMode
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".omp-tabs-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if e := f.Chmod(mode); err == nil && mode != 0o600 {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func saveOmpNestedSetting(agentDir, section, name, value string) error {
	path := ompGlobalConfigPath(agentDir)
	if path == "" {
		return errors.New(local("未找到 OMP 配置目录", "OMP config directory not found"))
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := yamledit.Set(data, section, name, value, local)
	if err != nil {
		return err
	}
	if bytes.Equal(out, data) {
		return nil
	}
	return writeFileAtomicMode(path, out, 0o600)
}

func saveOmpTopLevelSetting(agentDir, key, value string) error {
	path := ompGlobalConfigPath(agentDir)
	if path == "" {
		return errors.New(local("未找到 OMP 配置目录", "OMP config directory not found"))
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := yamledit.SetTopLevelScalar(data, key, value, local)
	if err != nil {
		return err
	}
	if bytes.Equal(out, data) {
		return nil
	}
	return writeFileAtomicMode(path, out, 0o600)
}

func paletteFromThemeTokens(name string, dark bool, tokens map[string]string) (themePalette, bool) {
	if len(tokens) == 0 {
		return themePalette{}, false
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(tokens[k]); validHexColor(v) {
				return strings.ToLower(v)
			}
		}
		return ""
	}
	if ground := get("background", "ground"); ground != "" {
		dark = luminance(parseHexRGB(ground, rgbColor{10, 10, 10})) < 0.5
	}
	base := classicThemePalette()
	if fb, ok := builtinThemeFallbacks[strings.ToLower(name)]; ok && fb.Dark == dark {
		base = fb
	} else if !dark {
		base = builtinThemeFallbacks["light"]
	}
	pick := func(v, fb string) string {
		if validHexColor(v) {
			return v
		}
		return fb
	}
	pal := themePalette{
		Dark:    dark,
		Ground:  pick(get("background", "ground"), base.Ground),
		Surface: pick(get("toolPendingBg", "userMessageBg", "customMessageBg", "selectedBg"), base.Surface),
		Text:    pick(get("text"), base.Text),
		Accent:  pick(get("accent", "borderAccent"), base.Accent),
		Border:  pick(get("border", "borderMuted"), base.Border),
		Muted:   pick(get("muted"), base.Muted),
		Dim:     pick(get("dim", "borderMuted"), base.Dim),
		Success: pick(get("success"), base.Success),
		Warning: pick(get("warning"), base.Warning),
		Error:   pick(get("error"), base.Error),
		Notice:  pick(get("customMessageLabel", "selectedBg"), base.Notice),
	}
	return pal, true
}

func paletteFromRuntimeTokens(name string, report *runtimeThemeReport) (themePalette, bool) {
	if report == nil {
		return themePalette{}, false
	}
	return paletteFromThemeTokens(name, report.Dark, report.Tokens)
}

func scanThemeDir(dir, source string) []themeEntry {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []themeEntry
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		name, pal, ok := parseThemeJSON(data)
		if !ok {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		if name == "" {
			name = id
		}
		out = append(out, themeEntry{
			ID:      id,
			Label:   name,
			Source:  source,
			Light:   !pal.Dark,
			Palette: pal,
			Path:    full,
		})
	}
	return out
}

func discoverThemes(agentDir, cwd string, runtime *runtimeThemeReport) []themeEntry {
	byID := map[string]themeEntry{}
	put := func(e themeEntry) {
		key := strings.ToLower(strings.TrimSpace(e.ID))
		if key == "" {
			return
		}
		byID[key] = e
	}

	// 1. Bootstrap the themes OMP ships without needing the live report. The
	// full catalog (100+ built-ins, user and project themes) arrives with the
	// runtime theme report from the extension.
	for _, id := range []string{"titanium", "dark", "light", "dark-terminal"} {
		pal, ok := builtinThemeFallbacks[id]
		if !ok {
			pal = classicThemePalette()
		}
		put(themeEntry{
			ID:      id,
			Label:   id,
			Source:  "builtin",
			Light:   !pal.Dark,
			Palette: pal,
		})
	}

	// 2. Runtime themes reported directly by OMP, each with its real palette.
	if runtime != nil {
		for _, item := range runtime.Themes {
			id := strings.TrimSpace(item.Name)
			if id == "" {
				continue
			}
			key := strings.ToLower(id)
			existing, exists := byID[key]
			light := strings.Contains(key, "light") || strings.Contains(key, "latte") || strings.Contains(key, "day") || strings.HasPrefix(key, "alabaster") || strings.HasPrefix(key, "birch") || strings.HasPrefix(key, "pearl") || strings.HasPrefix(key, "porcelain")
			if item.Dark != nil {
				light = !*item.Dark
			}
			pal, hasPal := paletteFromThemeTokens(id, !light, item.Tokens)
			if hasPal {
				light = !pal.Dark
			}
			if !exists {
				if !hasPal {
					if fb, ok := builtinThemeFallbacks[key]; ok {
						pal = fb
						light = !pal.Dark
					} else if light {
						pal = builtinThemeFallbacks["light"]
					} else {
						pal = classicThemePalette()
					}
				}
				existing = themeEntry{
					ID:      id,
					Label:   id,
					Source:  "builtin",
					Light:   light,
					Palette: pal,
				}
			} else if hasPal {
				existing.Light = light
				existing.Palette = pal
			} else if item.Dark != nil {
				existing.Light = !*item.Dark
				existing.Palette.Dark = *item.Dark
			}
			put(existing)
		}
		if runtime.Name != "" {
			key := strings.ToLower(runtime.Name)
			if pal, ok := paletteFromRuntimeTokens(runtime.Name, runtime); ok {
				e := byID[key]
				e.ID = cmp.Or(e.ID, runtime.Name)
				e.Label = cmp.Or(e.Label, runtime.Name)
				e.Source = cmp.Or(e.Source, "builtin")
				e.Light = !pal.Dark
				e.Palette = pal
				put(e)
			}
		}
	}

	// 3. Bundled 6 original themes.
	for _, b := range bundledThemes {
		_, pal, ok := parseThemeJSON([]byte(b.JSON))
		if !ok {
			continue
		}
		put(themeEntry{
			ID:      b.ID,
			Label:   local(b.LabelZh, b.LabelEn),
			Source:  "bundled",
			Light:   b.Light,
			Palette: pal,
		})
	}

	// 4. User custom themes (~/.omp/agent/themes/*.json).
	if agentDir != "" {
		for _, e := range scanThemeDir(filepath.Join(agentDir, "themes"), "user") {
			// Keep bundled display label when user just has our installed copy.
			if b, ok := findBundledTheme(e.ID); ok && strings.EqualFold(e.Label, b.Name) {
				e.Label = local(b.LabelZh, b.LabelEn)
			}
			put(e)
		}
	}

	// 5. Project custom themes (<cwd>/.omp/themes/*.json).
	if cwd != "" {
		for _, e := range scanThemeDir(filepath.Join(cwd, ".omp", "themes"), "project") {
			put(e)
		}
	}

	out := make([]themeEntry, 0, len(byID))
	for _, e := range byID {
		out = append(out, e)
	}
	sourceRank := func(s string) int {
		switch s {
		case "bundled":
			return 0
		case "project":
			return 1
		case "user":
			return 2
		default:
			return 3
		}
	}
	slices.SortFunc(out, func(a, b themeEntry) int {
		return cmp.Or(
			cmp.Compare(sourceRank(a.Source), sourceRank(b.Source)),
			cmp.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID)),
		)
	})
	return out
}

func resolveThemePalette(id string, themes []themeEntry, runtime *runtimeThemeReport, light bool) themePalette {
	needle := strings.ToLower(strings.TrimSpace(id))
	if runtime != nil && strings.EqualFold(strings.TrimSpace(runtime.Name), id) {
		if pal, ok := paletteFromRuntimeTokens(runtime.Name, runtime); ok {
			return pal
		}
	}
	for _, e := range themes {
		if strings.ToLower(e.ID) == needle {
			return e.Palette
		}
	}
	if fb, ok := builtinThemeFallbacks[needle]; ok {
		return fb
	}
	if b, ok := findBundledTheme(id); ok {
		if _, pal, parsed := parseThemeJSON([]byte(b.JSON)); parsed {
			return pal
		}
	}
	if light {
		return builtinThemeFallbacks["light"]
	}
	return classicThemePalette()
}

func ensureBundledThemeInstalled(agentDir, id string) error {
	b, ok := findBundledTheme(id)
	if !ok || agentDir == "" {
		return nil
	}
	dest := filepath.Join(agentDir, "themes", b.ID+".json")
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(b.JSON), &doc); err != nil {
		return writeFileAtomicMode(dest, []byte(b.JSON), 0o644)
	}
	_, pal, _ := parseThemeJSON([]byte(b.JSON))
	completeThemeMap(doc, pal)
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeFileAtomicMode(dest, encoded, 0o644)
}

// completeThemeMap adds color tokens required (or commonly expected) by newer
// OMP versions when a bundled or synthesized theme predates them.
func completeThemeMap(doc map[string]any, pal themePalette) {
	colors, ok := doc["colors"].(map[string]any)
	if !ok {
		colors = map[string]any{}
		doc["colors"] = colors
	}
	defaults := map[string]string{
		"thinkingText":         pal.Muted,
		"statusLineDirty":      pal.Warning,
		"statusLineBg":         pal.Surface,
		"assistantMessageText": pal.Text,
		"btwMode":              pal.Accent,
		"mdExtensionLink":      pal.Accent,
		"thinkingMax":          pal.Notice,
		"thinkingPersistent":   pal.Notice,
	}
	for i := 1; i <= 6; i++ {
		defaults[fmt.Sprintf("subagent%d", i)] = pal.Notice
	}
	for key, hex := range defaults {
		if _, exists := colors[key]; exists {
			continue
		}
		if validHexColor(hex) {
			colors[key] = strings.ToLower(hex)
		}
	}
}

// ompNativeThemes lists built-in OMP theme names. They must not be shadowed
// with generated JSON files; other fallback palettes (dracula, nord, ...) are
// offered by omp-tabs but are not shipped by OMP, so they need a theme file
// before OMP can load them.
var ompNativeThemes = map[string]bool{
	"dark":          true,
	"light":         true,
	"titanium":      true,
	"dark-terminal": true,
}

func runtimeHasTheme(runtime *runtimeThemeReport, id string) bool {
	if runtime == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(runtime.Name), id) {
		return true
	}
	for _, item := range runtime.Themes {
		if strings.EqualFold(strings.TrimSpace(item.Name), id) {
			return true
		}
	}
	return false
}

// ensureThemeInstalled makes an omp-tabs selectable theme loadable by OMP:
// bundled originals are written as-is, fallback palettes are synthesized into
// a valid OMP JSON theme. Existing files and OMP's own themes are left alone.
func ensureThemeInstalled(agentDir, id string, runtime *runtimeThemeReport) error {
	id = strings.TrimSpace(id)
	if agentDir == "" || id == "" || strings.ContainsAny(id, `/\`) {
		return nil
	}
	if b, ok := findBundledTheme(id); ok {
		return ensureBundledThemeInstalled(agentDir, b.ID)
	}
	if runtimeHasTheme(runtime, id) {
		return nil
	}
	dest := filepath.Join(agentDir, "themes", id+".json")
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	lower := strings.ToLower(id)
	if ompNativeThemes[lower] {
		return nil
	}
	pal, ok := builtinThemeFallbacks[lower]
	if !ok {
		return nil
	}
	encoded, err := json.MarshalIndent(synthesizeThemeMap(id, pal), "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeFileAtomicMode(dest, encoded, 0o644)
}

func ensureConfiguredThemesInstalled(agentDir string, cfg ompAppearanceConfig, runtime *runtimeThemeReport) {
	for _, id := range []string{cfg.ThemeDark, cfg.ThemeLight} {
		_ = ensureThemeInstalled(agentDir, id, runtime)
	}
}

func sanitizeThemeSlug(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func synthesizeThemeMap(name string, pal themePalette) map[string]any {
	pal = normalizePalette(pal, "")
	doc := map[string]any{
		"name": name,
		"vars": map[string]any{
			"ground":  pal.Ground,
			"surface": pal.Surface,
			"accent":  pal.Accent,
			"text":    pal.Text,
			"muted":   pal.Muted,
			"dim":     pal.Dim,
			"border":  pal.Border,
			"success": pal.Success,
			"warning": pal.Warning,
			"error":   pal.Error,
			"notice":  pal.Notice,
		},
		"colors": map[string]any{
			"accent":              "accent",
			"border":              "border",
			"borderAccent":        "accent",
			"borderMuted":         "dim",
			"success":             "success",
			"error":               "error",
			"warning":             "warning",
			"muted":               "muted",
			"dim":                 "dim",
			"text":                "text",
			"selectedBg":          "surface",
			"userMessageBg":       "surface",
			"userMessageText":     "text",
			"customMessageBg":     "surface",
			"customMessageText":   "text",
			"customMessageLabel":  "notice",
			"toolPendingBg":       "surface",
			"toolSuccessBg":       "surface",
			"toolErrorBg":         "surface",
			"toolTitle":           "accent",
			"toolOutput":          "text",
			"toolDiffAdded":       "success",
			"toolDiffRemoved":     "error",
			"toolDiffContext":     "muted",
			"mdHeading":           "accent",
			"mdLink":              "accent",
			"mdLinkUrl":           "muted",
			"mdCode":              "notice",
			"mdCodeBlock":         "text",
			"mdCodeBlockBorder":   "border",
			"mdQuote":             "muted",
			"mdQuoteBorder":       "accent",
			"mdHr":                "border",
			"mdListBullet":        "accent",
			"syntaxComment":       "dim",
			"syntaxKeyword":       "accent",
			"syntaxFunction":      "notice",
			"syntaxVariable":      "text",
			"syntaxString":        "success",
			"syntaxNumber":        "warning",
			"syntaxType":          "notice",
			"syntaxOperator":      "accent",
			"syntaxPunctuation":   "muted",
			"thinkingOff":         "dim",
			"thinkingMinimal":     "muted",
			"thinkingLow":         "success",
			"thinkingMedium":      "notice",
			"thinkingHigh":        "accent",
			"thinkingXhigh":       "accent",
			"bashMode":            "accent",
			"pythonMode":          "warning",
			"statusLineSep":       "border",
			"statusLineModel":     "accent",
			"statusLinePath":      "warning",
			"statusLineGitClean":  "success",
			"statusLineGitDirty":  "warning",
			"statusLineContext":   "muted",
			"statusLineSpend":     "warning",
			"statusLineStaged":    "success",
			"statusLineUntracked": "accent",
			"statusLineOutput":    "text",
			"statusLineCost":      "warning",
			"statusLineSubagents": "notice",
		},
	}
	completeThemeMap(doc, pal)
	return doc
}

// saveCustomTheme writes a valid OMP theme JSON to <agentDir>/themes/<id>.json
// derived from base and accentOverride (if provided).
func saveCustomTheme(agentDir string, base themeEntry, accentOverride string) (id string, path string, err error) {
	if agentDir == "" {
		return "", "", errors.New(local("未找到 OMP 配置目录", "OMP config directory not found"))
	}
	baseSlug := sanitizeThemeSlug(base.ID)
	if baseSlug == "" {
		baseSlug = "custom"
	}
	suffix := time.Now().Format("0102-1504")
	if validHexColor(accentOverride) {
		suffix = strings.TrimPrefix(strings.ToLower(accentOverride), "#")
	}
	id = fmt.Sprintf("%s-%s", baseSlug, suffix)
	themesDir := filepath.Join(agentDir, "themes")
	path = filepath.Join(themesDir, id+".json")
	if _, statErr := os.Stat(path); statErr == nil && !validHexColor(accentOverride) {
		id = fmt.Sprintf("%s-%d", baseSlug, time.Now().Unix()%10000)
		path = filepath.Join(themesDir, id+".json")
	}

	var doc map[string]any
	if base.Path != "" {
		if raw, readErr := os.ReadFile(base.Path); readErr == nil {
			_ = json.Unmarshal(raw, &doc)
		}
	} else if b, ok := findBundledTheme(base.ID); ok {
		_ = json.Unmarshal([]byte(b.JSON), &doc)
	}
	if doc == nil {
		doc = synthesizeThemeMap(id, base.Palette)
	}
	doc["name"] = id
	if validHexColor(accentOverride) {
		hex := strings.ToLower(strings.TrimSpace(accentOverride))
		colors, ok := doc["colors"].(map[string]any)
		if !ok {
			colors = map[string]any{}
			doc["colors"] = colors
		}
		colors["accent"] = hex
		colors["borderAccent"] = hex
		colors["statusLineModel"] = hex
		colors["thinkingHigh"] = hex
		colors["toolTitle"] = hex
		colors["mdHeading"] = hex
	}

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", "", err
	}
	encoded = append(encoded, '\n')
	if err := writeFileAtomicMode(path, encoded, 0o644); err != nil {
		return "", "", err
	}
	return id, path, nil
}

func (a *app) currentThemeID() (id string, light bool) {
	if a.runtimeTheme != nil && !a.runtimeTheme.Dark && a.ompCfg.ThemeLight != "" {
		return a.ompCfg.ThemeLight, true
	}
	if a.runtimeTheme != nil && a.runtimeTheme.Name != "" {
		return a.runtimeTheme.Name, !a.runtimeTheme.Dark
	}
	return cmp.Or(a.ompCfg.ThemeDark, "titanium"), false
}

func (a *app) activeThemeEntry() themeEntry {
	if len(a.themes) == 0 {
		a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
	}
	id, light := a.currentThemeID()
	for _, e := range a.themes {
		if strings.EqualFold(e.ID, id) {
			return e
		}
	}
	pal := resolveThemePalette(id, a.themes, a.runtimeTheme, light)
	return themeEntry{ID: id, Label: id, Source: "builtin", Light: !pal.Dark, Palette: pal}
}

func (a *app) applyActiveTheme() {
	syncMode := cmp.Or(a.settings.appearance.ThemeSync, "follow")
	accentOver := a.settings.appearance.AccentOverride
	var pal themePalette
	if syncMode == "classic" {
		pal = classicThemePalette()
	} else {
		id, light := a.currentThemeID()
		pal = resolveThemePalette(id, a.themes, a.runtimeTheme, light)
	}
	key := fmt.Sprintf("%s|%s|%t|%s|%s|%s|%s", syncMode, accentOver, pal.Dark, pal.Ground, pal.Surface, pal.Accent, pal.Error)
	if key == a.appliedThemeKey {
		return
	}
	a.appliedThemeKey = key
	applyUITheme(pal, accentOver)
	a.dirty, a.barDirty = true, true
}

func (a *app) broadcastLook(ompTheme string) {
	data := a.settings.lookWithTheme(ompTheme)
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

// startThemeLoad runs the cold-start OMP config read, theme installation and
// theme discovery once, in the background after the first frame. The UI keeps
// the built-in titanium fallback until the result arrives; if a poll or a
// settings edit already refreshed themes in the meantime, the stale result is
// discarded instead of overwriting newer state.
func (a *app) startThemeLoad() {
	if a.themeLoadStarted {
		return
	}
	a.themeLoadStarted = true
	a.themeLoadSeq++
	seq := a.themeLoadSeq
	a.themeLoadPending = true
	events, cwd := a.events, a.cwd
	go func() {
		agentDir := ompAgentDir()
		cfg := readOmpConfig(agentDir)
		ensureConfiguredThemesInstalled(agentDir, cfg, nil)
		themes := discoverThemes(agentDir, cwd, nil)
		if events == nil {
			return
		}
		events <- event{call: func() {
			if seq != a.themeLoadSeq || !a.themeLoadPending {
				return
			}
			a.themeLoadPending = false
			a.ompCfg = cfg
			a.themes = themes
			a.applyActiveTheme()
		}}
	}()
}

// cancelThemeLoad makes an in-flight cold theme load stale; called when the
// live theme report or a settings edit supplies newer appearance data.
func (a *app) cancelThemeLoad() {
	if a.themeLoadPending {
		a.themeLoadSeq++
		a.themeLoadPending = false
	}
}

func (a *app) pollTheme() {
	t := a.active
	if t == nil || t.dormant || t.channel == "" {
		return
	}
	path := t.channel + ".theme"
	stamp := fileStamp(path)
	if stamp == "" || stamp == a.themeStamp {
		return
	}
	a.themeStamp = stamp
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var report runtimeThemeReport
	if err := json.Unmarshal(data, &report); err != nil {
		return
	}
	a.runtimeTheme = &report
	a.cancelThemeLoad()
	a.ompCfg = readOmpConfig(ompAgentDir())
	ensureConfiguredThemesInstalled(ompAgentDir(), a.ompCfg, a.runtimeTheme)
	a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
	a.applyActiveTheme()
}
