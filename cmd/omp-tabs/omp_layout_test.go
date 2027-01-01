package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestOmpLayoutPresetAndSegmentDesigner(t *testing.T) {
	restoreClassicTheme(t)
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	cfgFile := filepath.Join(agentDir, "config.yml")
	initial := "# user comment\ntheme:\n  dark: titanium\nstatusLine:\n  preset: custom\n  leftSegments: [vim]\n"
	if err := os.WriteFile(cfgFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	// Apply Claude Code preset and verify config.yml preserves comments and sets all fields.
	cfg, err := applyOmpLayoutPreset(agentDir, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if detectLayoutPreset(cfg) != "claude-code" {
		t.Fatalf("detected preset = %q, want claude-code", detectLayoutPreset(cfg))
	}
	if cfg.ComposerShape != "claude" || cfg.StatusLine.Preset != "custom" || cfg.StatusLine.Separator != "none" {
		t.Fatalf("unexpected preset config: %+v", cfg)
	}
	if !slices.Equal(cfg.StatusLine.LeftSegments, []string{"path", "git"}) ||
		!slices.Equal(cfg.StatusLine.RightSegments, []string{"model", "context_pct", "cost"}) {
		t.Fatalf("unexpected segments: left=%v right=%v", cfg.StatusLine.LeftSegments, cfg.StatusLine.RightSegments)
	}
	if cfg.StatusLine.ShowProvider == nil || *cfg.StatusLine.ShowProvider {
		t.Fatalf("expected showProvider=false, got %v", cfg.StatusLine.ShowProvider)
	}
	raw, _ := os.ReadFile(cfgFile)
	text := string(raw)
	for _, want := range []string{"# user comment", "dark: titanium", "shape: claude", "showProvider: false"} {
		if !strings.Contains(text, want) {
			t.Fatalf("config.yml missing %q:\n%s", want, text)
		}
	}

	// Preserve hand-written extra segment (`vim`) while moving `model` right -> left -> off.
	cfg, err = setStatusSegmentSlot(agentDir, cfg, "vim", "left")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = setStatusSegmentSlot(agentDir, cfg, "model", "left")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cfg.StatusLine.LeftSegments, "vim") || !slices.Contains(cfg.StatusLine.LeftSegments, "model") {
		t.Fatalf("left segments lost vim or model: %v", cfg.StatusLine.LeftSegments)
	}
	if slices.Contains(cfg.StatusLine.RightSegments, "model") {
		t.Fatalf("model remained on right: %v", cfg.StatusLine.RightSegments)
	}

	// Reorder `model` left within LeftSegments using moveStatusSegment.
	modelIdx := slices.Index(cfg.StatusLine.LeftSegments, "model")
	cfg, err = moveStatusSegment(agentDir, cfg, "model", -1)
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Index(cfg.StatusLine.LeftSegments, "model"); got != modelIdx-1 {
		t.Fatalf("model index after move(-1) = %d, want %d (%v)", got, modelIdx-1, cfg.StatusLine.LeftSegments)
	}

	// Hide `model`.
	cfg, err = setStatusSegmentSlot(agentDir, cfg, "model", "off")
	if err != nil {
		t.Fatal(err)
	}
	if side, _ := segmentSlot(cfg.StatusLine, "model"); side != "off" {
		t.Fatalf("model slot after hide = %q, want off", side)
	}
	if !slices.Contains(cfg.StatusLine.LeftSegments, "vim") {
		t.Fatalf("hiding model dropped custom segment vim: %v", cfg.StatusLine.LeftSegments)
	}
}

func TestSettingsOmpGroupLivePreviewAndReorderKeys(t *testing.T) {
	restoreClassicTheme(t)
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte("theme:\n  dark: titanium\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	a := foldViewport(t, 80)
	a.total, a.h = 80, 26
	a.settingsFile = filepath.Join(agentDir, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.toggleSettings()
	a.page.group = settingsPersonalizeGroup
	a.page.sub = settingsPersonalizeLayoutSub
	a.ompCfg = readOmpConfig(agentDir)

	rows := a.preferences()
	presetIdx := slices.IndexFunc(rows, func(r preference) bool { return r.section == "omp-layout" })
	if presetIdx < 0 {
		t.Fatal("missing omp-layout preset row")
	}
	a.changePreference(rows[presetIdx], "claude-code")

	rendered := func() string {
		out := a.settingsRows()
		for i, s := range out {
			out[i] = ansi.Strip(s)
		}
		return strings.Join(out, "\n")
	}
	preview := rendered()
	if !strings.Contains(preview, "Claude Code") || !strings.Contains(preview, "DeepSeek V4.1") || !strings.Contains(preview, "❯") {
		t.Fatalf("Claude Code live preview missing expected content:\n%s", preview)
	}
	if strings.Contains(preview, "OpenCode Go") {
		t.Fatalf("showProvider=false should hide provider in preview:\n%s", preview)
	}

	// Navigate to `model` segment row and reorder with `[` key.
	modelRow := slices.IndexFunc(rows, func(r preference) bool { return r.section == "omp-status-seg" && r.name == "model" })
	if modelRow < 0 {
		t.Fatal("missing model segment row")
	}
	a.page.index = modelRow
	// RightSegments starts as [model, context_pct, cost]. Move context_pct left with `[`.
	ctxRow := slices.IndexFunc(rows, func(r preference) bool { return r.section == "omp-status-seg" && r.name == "context_pct" })
	a.page.index = ctxRow
	a.settingsKey(press{seq: []byte("[")})
	if !slices.Equal(a.ompCfg.StatusLine.RightSegments, []string{"context_pct", "model", "cost"}) {
		t.Fatalf("`[` reorder got %v, want [context_pct model cost]", a.ompCfg.StatusLine.RightSegments)
	}
	a.settingsKey(press{seq: []byte("]")})
	if !slices.Equal(a.ompCfg.StatusLine.RightSegments, []string{"model", "context_pct", "cost"}) {
		t.Fatalf("`]` reorder got %v, want [model context_pct cost]", a.ompCfg.StatusLine.RightSegments)
	}
	// Reset via Shift+Left / Shift+Right.
	a.settingsKey(press{seq: []byte("\x1b[1;2C")}) // Shift+Right on context_pct -> [model, cost, context_pct]
	if !slices.Equal(a.ompCfg.StatusLine.RightSegments, []string{"model", "cost", "context_pct"}) {
		t.Fatalf("Shift+Right reorder got %v, want [model cost context_pct]", a.ompCfg.StatusLine.RightSegments)
	}
}

func TestDefaultStatusLinePresetPreservesNativeSegmentsWhenEdited(t *testing.T) {
	agentDir := t.TempDir()
	cfgFile := filepath.Join(agentDir, "config.yml")
	initial := "statusLine:\n  preset: default\n  separator: powerline-thin\n"
	if err := os.WriteFile(cfgFile, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := readOmpConfig(agentDir)
	wantLeft := []string{"pi", "vim", "model", "mode", "collab", "stream", "path", "git", "pr", "context_pct", "cost"}
	left, right := effectiveSegments(cfg.StatusLine)
	if !slices.Equal(left, wantLeft) || !slices.Equal(right, []string{"session_name"}) {
		t.Fatalf("default preset expanded to left=%v right=%v", left, right)
	}

	cfg, err := setStatusSegmentSlot(agentDir, cfg, "model", "right")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StatusLine.Preset != "custom" {
		t.Fatalf("preset = %q, want custom", cfg.StatusLine.Preset)
	}
	wantEditedLeft := []string{"pi", "vim", "mode", "collab", "stream", "path", "git", "pr", "context_pct", "cost"}
	if !slices.Equal(cfg.StatusLine.LeftSegments, wantEditedLeft) {
		t.Fatalf("edited left = %v, want %v", cfg.StatusLine.LeftSegments, wantEditedLeft)
	}
	if !slices.Equal(cfg.StatusLine.RightSegments, []string{"session_name", "model"}) {
		t.Fatalf("edited right = %v, want [session_name model]", cfg.StatusLine.RightSegments)
	}
}

func TestEffectiveSegmentsExpandsBundledPresetsAndCustomDefaults(t *testing.T) {
	defaultLeft := []string{"pi", "vim", "model", "mode", "collab", "stream", "path", "git", "pr", "context_pct", "cost"}
	tests := []struct {
		name  string
		sl    ompStatusLineConfig
		left  []string
		right []string
	}{
		{
			name:  "minimal",
			sl:    ompStatusLineConfig{Preset: "minimal"},
			left:  []string{"vim", "path", "git"},
			right: []string{"session_name", "mode", "context_pct"},
		},
		{
			name:  "custom defaults",
			sl:    ompStatusLineConfig{Preset: "custom"},
			left:  []string{"vim", "model", "mode", "path", "git", "pr"},
			right: []string{"session_name", "token_total", "cost", "context_pct"},
		},
		{
			name:  "custom explicit empty",
			sl:    ompStatusLineConfig{Preset: "custom", LeftSegments: []string{}, RightSegments: []string{}},
			left:  []string{},
			right: []string{},
		},
		{
			name:  "unknown falls back to default",
			sl:    ompStatusLineConfig{Preset: "unknown"},
			left:  defaultLeft,
			right: []string{"session_name"},
		},
		{
			name:  "explicit segments ignored outside custom",
			sl:    ompStatusLineConfig{Preset: "default", LeftSegments: []string{"model"}, RightSegments: []string{"cost"}},
			left:  defaultLeft,
			right: []string{"session_name"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			left, right := effectiveSegments(tc.sl)
			if !slices.Equal(left, tc.left) || !slices.Equal(right, tc.right) {
				t.Fatalf("got left=%v right=%v, want left=%v right=%v", left, right, tc.left, tc.right)
			}
		})
	}
}

func TestStatusEffortPlacementPreviewAndReorder(t *testing.T) {
	restoreClassicTheme(t)
	for _, def := range statusSegmentDefs {
		switch def.ID {
		case "mode":
			if def.LabelZh != "角色" || def.Sample == "high" {
				t.Fatalf("mode segment still reads as thinking effort: %+v", def)
			}
		case "effort":
			if def.LabelZh != "思考强度" || def.Sample == "" {
				t.Fatalf("effort segment definition = %+v", def)
			}
		}
	}
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	config := "composer:\n  shape: claude\nstatusLine:\n  preset: custom\n  separator: none\n  leftSegments: [path, git, token_total]\n  rightSegments: [model]\n"
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	settingsFile := filepath.Join(agentDir, "omp-tabs.yml")
	if err := os.WriteFile(settingsFile, []byte("appearance:\n  statusEffort: left 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The effort setting is parsed, validated, sent to the extension, and
	// participates in look broadcasts.
	s, issues := parseSettings([]byte("appearance:\n  statusEffort: LEFT 2\n"))
	if len(issues) != 0 || s.appearance.StatusEffort != "left 2" {
		t.Fatalf("parsed statusEffort = %q, issues=%v", s.appearance.StatusEffort, issues)
	}
	if !strings.Contains(string(s.look()), `"statusEffort":"left 2"`) {
		t.Fatalf("look() missing statusEffort: %s", s.look())
	}
	if s.sameLook(settings{}) {
		t.Fatal("sameLook ignored statusEffort change")
	}
	if _, issues := parseSettings([]byte("appearance:\n  statusEffort: left nope\n")); len(issues) == 0 {
		t.Fatal("expected invalid statusEffort error")
	}

	a := foldViewport(t, 100)
	a.total, a.h = 100, 30
	a.settingsFile = settingsFile
	a.settings, _ = loadSettings(settingsFile)
	a.toggleSettings()
	a.page.group = settingsPersonalizeGroup
	a.page.sub = settingsPersonalizeLayoutSub
	a.ompCfg = readOmpConfig(agentDir)

	// Effort is not written into OMP's config; the designer still reports its
	// slot and preview places it in the bottom-left group ahead of git.
	if slices.Contains(a.ompCfg.StatusLine.LeftSegments, "effort") || slices.Contains(a.ompCfg.StatusLine.RightSegments, "effort") {
		t.Fatal("effort leaked into OMP statusLine config")
	}
	if side, pos := a.statusSegmentSlot("effort"); side != "left" || pos != 2 {
		t.Fatalf("effort slot = %s #%d, want left #2", side, pos)
	}
	if side, pos := a.statusSegmentSlot("git"); side != "left" || pos != 3 {
		t.Fatalf("git slot after effort = %s #%d, want left #3", side, pos)
	}
	rows := a.ompLayoutPreviewRows(100)
	for i := range rows {
		rows[i] = ansi.Strip(rows[i])
	}
	preview := strings.Join(rows, "\n")
	bottom := rows[len(rows)-1]
	pathAt, effortAt, gitAt := strings.Index(bottom, "~/omp-tabs"), strings.Index(bottom, "high"), strings.Index(bottom, "main")
	if pathAt < 0 || effortAt < 0 || gitAt < 0 || !(pathAt < effortAt && effortAt < gitAt) {
		t.Fatalf("effort should sit between path and git in bottom bar:\n%s\n%s", bottom, preview)
	}
	// The mode row is a role/mode indicator, never a fake thinking level.
	if strings.Contains(preview, "Plan") {
		t.Fatalf("unconfigured mode should not appear in preview:\n%s", preview)
	}

	// Move effort left with `[` via the same binding used by segment rows.
	rowsPref := a.preferences()
	effortRow := slices.IndexFunc(rowsPref, func(r preference) bool { return r.section == "omp-status-seg" && r.name == "effort" })
	if effortRow < 0 {
		t.Fatal("missing effort segment row")
	}
	a.page.index = effortRow
	a.settingsKey(press{seq: []byte("[")})
	if a.settings.appearance.StatusEffort != "left 0" {
		t.Fatalf("effort after [ = %q, want left 0", a.settings.appearance.StatusEffort)
	}
	if side, pos := a.statusSegmentSlot("effort"); side != "left" || pos != 1 {
		t.Fatalf("effort slot after move = %s #%d, want left #1", side, pos)
	}

	// Cycle side to right: it leaves the bottom bar and joins the top chip.
	a.changePreference(rowsPref[effortRow], "right")
	if a.settings.appearance.StatusEffort != "right" {
		t.Fatalf("effort side = %q, want right", a.settings.appearance.StatusEffort)
	}
	rows = a.ompLayoutPreviewRows(100)
	for i := range rows {
		rows[i] = ansi.Strip(rows[i])
	}
	if strings.Contains(rows[len(rows)-1], "high") {
		t.Fatalf("right-side effort should not be in the bottom bar:\n%s", strings.Join(rows, "\n"))
	}
	if !strings.Contains(rows[1], "high") {
		t.Fatalf("right-side effort should be docked on the top rule:\n%s", strings.Join(rows, "\n"))
	}

	// Turning it off removes it from both preview groups.
	a.changePreference(rowsPref[effortRow], "off")
	rows = a.ompLayoutPreviewRows(100)
	for i := range rows {
		rows[i] = ansi.Strip(rows[i])
	}
	if strings.Contains(strings.Join(rows, "\n"), "high") {
		t.Fatalf("hidden effort still rendered:\n%s", strings.Join(rows, "\n"))
	}
}
