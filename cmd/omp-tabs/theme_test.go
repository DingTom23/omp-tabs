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
	a.page.group = settingsThemeGroup
	a.ompCfg = readOmpConfig(agentDir)
	a.themes = discoverThemes(agentDir, a.cwd, a.runtimeTheme)

	rows := a.preferences()
	if len(rows) < 9 {
		t.Fatalf("expected 9 theme group rows, got %d", len(rows))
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

	// Composer shape & symbolPreset persist without dropping comments.
	a.changePreference(rows[6], "claude")
	a.changePreference(rows[7], "nerd")
	cfgRaw, err := os.ReadFile(configFile)
	if err != nil {
		t.Fatal(err)
	}
	cfgText := string(cfgRaw)
	for _, want := range []string{"# keep comment", "dark: neon-titanium", "shape: claude", "symbolPreset: nerd"} {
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
	a.changePreference(rows[8], "save")
	if !strings.HasPrefix(a.ompCfg.ThemeDark, "neon-titanium-") {
		t.Fatalf("custom theme not activated: %q", a.ompCfg.ThemeDark)
	}
	if _, err := os.Stat(filepath.Join(agentDir, "themes", a.ompCfg.ThemeDark+".json")); err != nil {
		t.Fatalf("custom theme file missing: %v", err)
	}
}
