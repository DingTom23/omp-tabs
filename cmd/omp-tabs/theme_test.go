package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func restoreClassicTheme(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		applyUITheme(classicThemePalette(), "")
	})
}

func TestBundledThemesParseCleanly(t *testing.T) {
	if len(bundledThemes) != 6 {
		t.Fatalf("expected 6 bundled themes, got %d", len(bundledThemes))
	}
	for _, b := range bundledThemes {
		name, pal, ok := parseThemeJSON([]byte(b.JSON))
		if !ok {
			t.Fatalf("bundled theme %s failed to parse", b.ID)
		}
		if name != b.Name {
			t.Errorf("theme %s name = %q, want %q", b.ID, name, b.Name)
		}
		if pal.Dark == b.Light {
			t.Errorf("theme %s dark=%v conflicts with Light=%v", b.ID, pal.Dark, b.Light)
		}
		for label, hex := range map[string]string{
			"ground":  pal.Ground,
			"surface": pal.Surface,
			"text":    pal.Text,
			"accent":  pal.Accent,
			"border":  pal.Border,
			"muted":   pal.Muted,
			"dim":     pal.Dim,
			"success": pal.Success,
			"warning": pal.Warning,
			"error":   pal.Error,
			"notice":  pal.Notice,
		} {
			if !validHexColor(hex) {
				t.Errorf("theme %s token %s = %q is not valid #RRGGBB", b.ID, label, hex)
			}
		}
		// Ensure raw JSON is valid and contains vars + colors maps.
		var doc map[string]any
		if err := json.Unmarshal([]byte(b.JSON), &doc); err != nil {
			t.Fatalf("theme %s invalid JSON: %v", b.ID, err)
		}
		if _, ok := doc["colors"].(map[string]any); !ok {
			t.Errorf("theme %s missing colors map", b.ID)
		}
	}
}

func TestParseThemeJSONResolvesRecursiveVars(t *testing.T) {
	raw := `{
		"name": "nested-test",
		"vars": {
			"basePink": "#ff4f8b",
			"brand": "basePink"
		},
		"colors": {
			"background": "#0f1014",
			"text": "#eef1f6",
			"accent": "brand",
			"error": "#ff5555"
		}
	}`
	name, pal, ok := parseThemeJSON([]byte(raw))
	if !ok || name != "nested-test" || !pal.Dark || pal.Accent != "#ff4f8b" || pal.Ground != "#0f1014" {
		t.Fatalf("parseThemeJSON = (%q, %+v, %v)", name, pal, ok)
	}
}

func TestApplyUIThemeDarkLightAndAccentOverride(t *testing.T) {
	restoreClassicTheme(t)

	_, neon, ok := parseThemeJSON([]byte(bundledThemes[0].JSON))
	if !ok {
		t.Fatal("neon-titanium parse failed")
	}
	applyUITheme(neon, "")
	if !strings.Contains(accent, "255;79;139") {
		t.Fatalf("neon-titanium accent not applied: %q", accent)
	}
	if !strings.HasPrefix(cardFocusBar, accent) {
		t.Fatalf("cardFocusBar did not sync with accent: %q", cardFocusBar)
	}

	applyUITheme(neon, "#5ce1e6")
	if !strings.Contains(accent, "92;225;230") {
		t.Fatalf("accentOverride not applied: %q", accent)
	}

	_, day, ok := parseThemeJSON([]byte(bundledThemes[5].JSON))
	if !ok {
		t.Fatal("paper-daylight parse failed")
	}
	applyUITheme(day, "")
	if activeThemePalette.Dark {
		t.Fatal("paper-daylight should be light")
	}
	if !strings.Contains(accent, "37;99;235") {
		t.Fatalf("paper-daylight accent not applied: %q", accent)
	}
}

func TestDiscoverInstallAndSaveCustomTheme(t *testing.T) {
	restoreClassicTheme(t)
	agentDir := t.TempDir()
	cwd := t.TempDir()

	userDir := filepath.Join(agentDir, "themes")
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "my-user.json"), []byte(`{"name":"My User","colors":{"background":"#101010","text":"#eeeeee","accent":"#12ab34"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(cwd, ".omp", "themes")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "my-proj.json"), []byte(`{"name":"My Project","colors":{"background":"#f5f5f5","text":"#111111","accent":"#ab1234"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	themes := discoverThemes(agentDir, cwd, &runtimeThemeReport{
		Name:   "titanium",
		Dark:   true,
		Themes: []runtimeThemeItem{{Name: "runtime-only"}},
	})
	seen := map[string]themeEntry{}
	for _, e := range themes {
		seen[e.ID] = e
	}
	for _, want := range []string{"neon-titanium", "paper-daylight", "my-user", "my-proj", "runtime-only", "titanium"} {
		if _, ok := seen[want]; !ok {
			t.Errorf("missing discovered theme %q", want)
		}
	}
	if !seen["my-proj"].Light {
		t.Error("expected light project theme to be marked Light")
	}

	// Installing a bundled theme writes JSON without clobbering user edits.
	if err := ensureBundledThemeInstalled(agentDir, "obsidian-amber"); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(agentDir, "themes", "obsidian-amber.json")
	customContent := []byte(`{"name":"obsidian-amber","colors":{"accent":"#112233"}}`)
	if err := os.WriteFile(dest, customContent, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureBundledThemeInstalled(agentDir, "obsidian-amber"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if string(got) != string(customContent) {
		t.Fatalf("ensureBundledThemeInstalled overwrote user file: %s", got)
	}

	// saveCustomTheme produces a valid OMP JSON theme with accent override.
	id, savedPath, err := saveCustomTheme(agentDir, seen["frost-linear"], "#ff4f8b")
	if err != nil {
		t.Fatal(err)
	}
	rawSaved, err := os.ReadFile(savedPath)
	if err != nil {
		t.Fatal(err)
	}
	parsedName, parsedPal, ok := parseThemeJSON(rawSaved)
	if !ok || parsedName != id || parsedPal.Accent != "#ff4f8b" {
		t.Fatalf("saved custom theme mismatch: name=%q id=%q pal=%+v ok=%v", parsedName, id, parsedPal, ok)
	}
}

func TestEnsureThemeInstalledForFallbackThemes(t *testing.T) {
	agentDir := t.TempDir()
	// Dracula is offered via a fallback palette but is not shipped by OMP,
	// so selecting it must materialize a loadable JSON theme.
	runtime := &runtimeThemeReport{Name: "titanium", Themes: []runtimeThemeItem{{Name: "titanium"}, {Name: "dark"}}}
	if err := ensureThemeInstalled(agentDir, "dracula", runtime); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(agentDir, "themes", "dracula.json"))
	if err != nil {
		t.Fatalf("dracula theme not installed: %v", err)
	}
	name, pal, ok := parseThemeJSON(raw)
	if !ok || name != "dracula" || pal.Accent != "#bd93f9" || !pal.Dark {
		t.Fatalf("installed dracula invalid: name=%q pal=%+v ok=%v", name, pal, ok)
	}
	assertOmpThemeComplete(t, raw)

	// Bundled original themes must also satisfy current OMP color requirements.
	if err := ensureBundledThemeInstalled(agentDir, "neon-titanium"); err != nil {
		t.Fatal(err)
	}
	bundledRaw, err := os.ReadFile(filepath.Join(agentDir, "themes", "neon-titanium.json"))
	if err != nil {
		t.Fatal(err)
	}
	assertOmpThemeComplete(t, bundledRaw)

	// Native OMP themes are never shadowed with generated files.
	for _, native := range []string{"dark", "light", "titanium", "dark-terminal"} {
		if err := ensureThemeInstalled(agentDir, native, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(agentDir, "themes", native+".json")); !os.IsNotExist(err) {
			t.Fatalf("native theme %s was shadowed", native)
		}
	}

	// Themes OMP already reports at runtime are loadable without a local file.
	if err := ensureThemeInstalled(agentDir, "runtime-only", &runtimeThemeReport{Themes: []runtimeThemeItem{{Name: "runtime-only"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(agentDir, "themes", "runtime-only.json")); !os.IsNotExist(err) {
		t.Fatal("runtime-reported theme was shadowed")
	}

	// Existing user files win over generated fallbacks.
	existing := []byte(`{"name":"nord","colors":{"accent":"#010203"}}`)
	if err := os.MkdirAll(filepath.Join(agentDir, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "themes", "nord.json"), existing, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureThemeInstalled(agentDir, "nord", nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(agentDir, "themes", "nord.json"))
	if err != nil || string(got) != string(existing) {
		t.Fatalf("existing theme overwritten: %q err=%v", string(got), err)
	}

	// Startup reconciliation repairs a broken configured theme reference.
	cfgDir := t.TempDir()
	ensureConfiguredThemesInstalled(cfgDir, ompAppearanceConfig{ThemeDark: "dracula", ThemeLight: "light"}, nil)
	if _, err := os.Stat(filepath.Join(cfgDir, "themes", "dracula.json")); err != nil {
		t.Fatalf("configured fallback theme not installed: %v", err)
	}
}

func assertOmpThemeComplete(t *testing.T, raw []byte) {
	t.Helper()
	var doc struct {
		Colors map[string]any `json:"colors"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("theme JSON invalid: %v", err)
	}
	required := []string{
		"accent", "border", "borderAccent", "borderMuted", "success", "error", "warning", "muted", "dim", "text",
		"thinkingText", "userMessageText", "customMessageText", "customMessageLabel", "toolTitle", "toolOutput",
		"mdHeading", "mdLink", "mdLinkUrl", "mdCode", "mdCodeBlock", "mdCodeBlockBorder", "mdQuote", "mdQuoteBorder",
		"mdHr", "mdListBullet", "toolDiffAdded", "toolDiffRemoved", "toolDiffContext", "syntaxComment", "syntaxKeyword",
		"syntaxFunction", "syntaxVariable", "syntaxString", "syntaxNumber", "syntaxType", "syntaxOperator",
		"syntaxPunctuation", "thinkingOff", "thinkingMinimal", "thinkingLow", "thinkingMedium", "thinkingHigh",
		"thinkingXhigh", "bashMode", "pythonMode", "statusLineSep", "statusLineModel", "statusLinePath",
		"statusLineGitClean", "statusLineGitDirty", "statusLineContext", "statusLineSpend", "statusLineStaged",
		"statusLineDirty", "statusLineUntracked", "statusLineOutput", "statusLineCost", "statusLineSubagents",
		"selectedBg", "userMessageBg", "customMessageBg", "toolPendingBg", "toolSuccessBg", "toolErrorBg",
		"statusLineBg",
	}
	var missing []string
	for _, key := range required {
		if _, ok := doc.Colors[key]; !ok {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("theme missing OMP-required colors: %v", missing)
	}
}

func TestRuntimeThemesReuseRealCatalogAndPicker(t *testing.T) {
	restoreClassicTheme(t)
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	cfgPath := filepath.Join(agentDir, "config.yml")
	if err := os.WriteFile(cfgPath, []byte("theme:\n  dark: titanium\n  light: light\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The old short names were launcher-only palettes, not OMP themes.
	boot := discoverThemes(agentDir, t.TempDir(), nil)
	seen := map[string]bool{}
	for _, e := range boot {
		seen[e.ID] = true
	}
	for _, shell := range []string{"dracula", "nord", "gruvbox", "tokyonight", "catppuccin-mocha", "catppuccin-latte", "rose-pine"} {
		if seen[shell] {
			t.Errorf("placeholder theme %q must not be listed", shell)
		}
	}

	darkTokens := map[string]string{
		"background": "#282a36", "accent": "#bd93f9", "text": "#f8f8f2", "muted": "#8f98b8",
		"dim": "#6272a4", "border": "#44475a", "success": "#50fa7b", "warning": "#f1fa8c", "error": "#ff5555",
	}
	lightTokens := map[string]string{
		"background": "#eff1f5", "accent": "#8839ef", "text": "#4c4f69", "muted": "#6c6f85",
		"dim": "#9ca0b0", "border": "#bcc0cc", "success": "#40a02b", "warning": "#df8e1d", "error": "#d20f39",
	}
	runtime := &runtimeThemeReport{
		Name:   "dark-dracula",
		Dark:   true,
		Tokens: darkTokens,
		Themes: []runtimeThemeItem{
			{Name: "dark-dracula", Dark: boolPtr(true), Tokens: darkTokens},
			{Name: "light-catppuccin", Dark: boolPtr(false), Tokens: lightTokens},
		},
	}
	themes := discoverThemes(agentDir, t.TempDir(), runtime)
	byID := map[string]themeEntry{}
	for _, e := range themes {
		byID[e.ID] = e
	}
	dracula, ok := byID["dark-dracula"]
	if !ok {
		t.Fatal("real OMP theme dark-dracula missing from discovery")
	}
	if dracula.Light || dracula.Palette.Ground != "#282a36" || dracula.Palette.Accent != "#bd93f9" {
		t.Fatalf("dark-dracula palette mismatch: %+v", dracula)
	}
	latte, ok := byID["light-catppuccin"]
	if !ok {
		t.Fatal("real OMP theme light-catppuccin missing from discovery")
	}
	if !latte.Light || latte.Palette.Ground != "#eff1f5" || latte.Palette.Accent != "#8839ef" {
		t.Fatalf("light-catppuccin palette mismatch: %+v", latte)
	}

	a := foldViewport(t, 80)
	a.total, a.h = 90, 26
	a.settingsFile = filepath.Join(agentDir, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.ompCfg = readOmpConfig(agentDir)
	a.runtimeTheme = runtime
	a.themes = discoverThemes(agentDir, a.cwd, runtime)
	a.page = &settingsPage{group: settingsPersonalizeGroup, sub: settingsPersonalizeThemeSub}

	// Enter on the dark theme row opens the searchable picker.
	if !a.settingsKey(press{seq: []byte("\r")}) || a.page.themePicker == nil {
		t.Fatal("Enter did not open theme picker")
	}
	if a.page.themePicker.target != "dark" {
		t.Fatalf("picker target = %q, want dark", a.page.themePicker.target)
	}
	a.settingsKey(press{seq: []byte("dracula")})
	items := a.themePickerItems(a.page.themePicker)
	if len(items) == 0 || items[0].ID != "dark-dracula" {
		t.Fatalf("picker filter = %+v, want dark-dracula", items)
	}
	screen := ansi.Strip(strings.Join(a.settingsRows(), "\n"))
	if !strings.Contains(screen, "dark-dracula") {
		t.Fatalf("picker screen missing theme:\n%s", screen)
	}
	a.settingsKey(press{seq: []byte("\r")})
	if a.page.themePicker != nil {
		t.Fatal("picker did not close after selection")
	}
	if a.ompCfg.ThemeDark != "dark-dracula" {
		t.Fatalf("theme.dark = %q, want dark-dracula", a.ompCfg.ThemeDark)
	}
	cfg, err := os.ReadFile(cfgPath)
	if err != nil || !strings.Contains(string(cfg), "dark: dark-dracula") {
		t.Fatalf("config not updated: %q err=%v", string(cfg), err)
	}
	if _, err := os.Stat(filepath.Join(agentDir, "themes", "dark-dracula.json")); !os.IsNotExist(err) {
		t.Fatal("real OMP built-in theme must not be shadowed by a generated file")
	}
}

func TestSettingsThemeGroupAndLivePreview(t *testing.T) {
	restoreClassicTheme(t)
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	configFile := filepath.Join(agentDir, "config.yml")
	if err := os.WriteFile(configFile, []byte("# keep comment\ntheme:\n  dark: titanium\ncomposer:\n  shape: box\nsymbolPreset: unicode\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := foldViewport(t, 80)
	a.total, a.h = 80, 26
	a.settingsFile = filepath.Join(agentDir, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.toggleSettings()
	a.page.group = settingsPersonalizeGroup
	a.page.sub = settingsPersonalizeThemeSub
	a.ompCfg = readOmpConfig(agentDir)
	a.themes = discoverThemes(agentDir, a.cwd, a.runtimeTheme)

	rows := a.preferences()
	if len(rows) < 8 {
		t.Fatalf("expected at least 8 theme group rows, got %d", len(rows))
	}

	// Live preview renders color swatches and mini detail rows.
	rendered := strings.Join(func() []string {
		out := a.settingsRows()
		for i, s := range out {
			out[i] = ansi.Strip(s)
		}
		return out
	}(), "\n")
	if !strings.Contains(rendered, "Checking OMP config") || !strings.Contains(rendered, "omp config list --json") {
		t.Fatalf("live preview missing from settingsRows:\n%s", rendered)
	}

	// Switching dark theme writes OMP config, installs bundled theme, and broadcasts .look.
	a.changePreference(rows[0], "neon-titanium")
	if _, err := os.Stat(filepath.Join(agentDir, "themes", "neon-titanium.json")); err != nil {
		t.Fatalf("bundled theme not installed: %v", err)
	}
	lookData, err := os.ReadFile(a.active.channel + ".look")
	if err != nil || !strings.Contains(string(lookData), `"ompTheme":"neon-titanium"`) {
		t.Fatalf(".look missing ompTheme broadcast: %q err=%v", string(lookData), err)
	}

	// Selecting a fallback-only theme (dracula) materializes a loadable JSON
	// instead of leaving OMP to warn and fall back to dark.
	a.changePreference(rows[0], "dracula")
	draculaRaw, err := os.ReadFile(filepath.Join(agentDir, "themes", "dracula.json"))
	if err != nil {
		t.Fatalf("dracula.json not installed on switch: %v", err)
	}
	assertOmpThemeComplete(t, draculaRaw)
	a.changePreference(rows[0], "neon-titanium")

	// symbolPreset persists without dropping comments (composer.shape lives in Layout & status sub-tab).
	a.changePreference(rows[6], "nerd")
	cfgRaw, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	cfgText := string(cfgRaw)
	for _, want := range []string{"# keep comment", "dark: neon-titanium", "shape: box", "symbolPreset: nerd"} {
		if !strings.Contains(cfgText, want) {
			t.Fatalf("config.yml missing %q:\n%s", want, cfgText)
		}
	}

	// Appearance detail settings persist to omp-tabs.yml.
	a.changePreference(rows[3], "minimal")
	a.changePreference(rows[4], "off")
	a.changePreference(rows[5], "#f5a623")
	if a.settings.appearance.DetailStyle != "minimal" || a.settings.appearance.DetailLineNumbers || a.settings.appearance.AccentOverride != "#f5a623" {
		t.Fatalf("appearance settings not updated: %+v", a.settings.appearance)
	}

	// Save custom theme action creates a JSON file and activates it.
	a.changePreference(rows[7], "save")
	if !strings.HasPrefix(a.ompCfg.ThemeDark, "neon-titanium-") {
		t.Fatalf("custom theme not activated: %q", a.ompCfg.ThemeDark)
	}
	if _, err := os.Stat(filepath.Join(agentDir, "themes", a.ompCfg.ThemeDark+".json")); err != nil {
		t.Fatalf("custom theme file missing: %v", err)
	}
}
