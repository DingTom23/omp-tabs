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

type ompAppearanceConfig struct {
	ThemeDark     string
	ThemeLight    string
	ComposerShape string
	SymbolPreset  string
}

type runtimeThemeItem struct {
	Name string `json:"name"`
	Dark *bool  `json:"dark,omitempty"`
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
	return cfg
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

func paletteFromRuntimeTokens(name string, report *runtimeThemeReport) (themePalette, bool) {
	if report == nil || len(report.Tokens) == 0 {
		return themePalette{}, false
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(report.Tokens[k]); validHexColor(v) {
				return strings.ToLower(v)
			}
		}
		return ""
	}
	dark := report.Dark
	if fb, ok := builtinThemeFallbacks[strings.ToLower(name)]; ok {
		dark = fb.Dark
	}
	base := classicThemePalette()
	if !dark {
		base = builtinThemeFallbacks["light"]
	} else if fb, ok := builtinThemeFallbacks[strings.ToLower(name)]; ok {
		base = fb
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

	// 1. Representative built-in fallbacks.
	builtinOrder := []string{
		"titanium", "dark", "light",
		"catppuccin-mocha", "catppuccin-latte",
		"tokyonight", "nord", "gruvbox", "dracula", "rose-pine",
	}
	for _, id := range builtinOrder {
		pal := builtinThemeFallbacks[id]
		put(themeEntry{
			ID:      id,
			Label:   id,
			Source:  "builtin",
			Light:   !pal.Dark,
			Palette: pal,
		})
	}

	// 2. Runtime themes reported directly by OMP.
	if runtime != nil {
		for _, item := range runtime.Themes {
			id := strings.TrimSpace(item.Name)
			if id == "" {
				continue
			}
			key := strings.ToLower(id)
			existing, exists := byID[key]
			if !exists {
				light := strings.Contains(key, "light") || strings.Contains(key, "latte") || strings.Contains(key, "day")
				if item.Dark != nil {
					light = !*item.Dark
				}
				pal := classicThemePalette()
				if light {
					pal = builtinThemeFallbacks["light"]
				}
				existing = themeEntry{
					ID:      id,
					Label:   id,
					Source:  "builtin",
					Light:   light,
					Palette: pal,
				}
			}
			if item.Dark != nil {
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
	return writeFileAtomicMode(dest, []byte(b.JSON), 0o644)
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
	return map[string]any{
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
	a.ompCfg = readOmpConfig(ompAgentDir())
	a.themes = discoverThemes(ompAgentDir(), a.cwd, a.runtimeTheme)
	a.applyActiveTheme()
}
