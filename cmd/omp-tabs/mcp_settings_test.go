package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestDiscoverProjectMcp(t *testing.T) {
	root := t.TempDir()
	agent := filepath.Join(root, "agent")
	cwd := filepath.Join(root, "proj")
	if err := os.MkdirAll(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cwd, ".omp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(`{
		"mcpServers": {
			"browse": {"command": "browse"},
			"rea": {"command": "rea"},
			"off-json": {"command": "x", "enabled": false},
			"off-list": {"command": "y"},
			"off-global-yml": {"command": "z"}
		},
		"disabledServers": ["off-list"]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agent, "config.yml"), []byte("disabledExtensions:\n  - mcp:off-global-yml\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".omp", "mcp.json"), []byte(`{
		"mcpServers": {
			"proj-only": {"command": "p"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".omp", "config.yml"), []byte("disabledExtensions:\n  - ext:keep\n  - mcp:rea\n  - mcp:orphan\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	items, disabled, err := discoverProjectMcp(cwd, agent, []string{"browse", "runtime-srv"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(disabled, []string{"orphan", "rea"}) {
		t.Fatalf("disabled=%v", disabled)
	}
	byName := map[string]mcpServerItem{}
	for _, it := range items {
		byName[it.Name] = it
	}
	if !byName["browse"].Loaded || byName["browse"].GlobalDisabled || byName["browse"].ProjectDisabled || byName["browse"].Source != "user" {
		t.Fatalf("browse=%+v", byName["browse"])
	}
	if !byName["rea"].ProjectDisabled || byName["rea"].GlobalDisabled {
		t.Fatalf("rea=%+v", byName["rea"])
	}
	if !byName["off-json"].GlobalDisabled || !byName["off-list"].GlobalDisabled || !byName["off-global-yml"].GlobalDisabled {
		t.Fatalf("global disabled flags wrong: %+v %+v %+v", byName["off-json"], byName["off-list"], byName["off-global-yml"])
	}
	if byName["proj-only"].Source != "project" || byName["runtime-srv"].Source != "runtime" || !byName["runtime-srv"].Loaded {
		t.Fatalf("proj/runtime wrong: %+v %+v", byName["proj-only"], byName["runtime-srv"])
	}
	if !byName["orphan"].ProjectDisabled {
		t.Fatalf("orphan=%+v", byName["orphan"])
	}
}

func TestSaveProjectMcpDisabledPreservesCommentsAndOtherEntries(t *testing.T) {
	cwd := t.TempDir()
	cfgDir := filepath.Join(cwd, ".omp")
	cfgPath := filepath.Join(cfgDir, "config.yml")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const initial = "# project note\nmodel: fast\ndisabledExtensions:\n  - ext:keep\n  - mcp:old\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := saveProjectMcpDisabled(cwd, []string{"rea", "cairn"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "# project note\nmodel: fast\ndisabledExtensions:\n  - ext:keep\n  - mcp:cairn\n  - mcp:rea\n"
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	// Clearing MCP disables keeps non-MCP entries and comments.
	if err := saveProjectMcpDisabled(cwd, nil); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "ext:keep") || strings.Contains(string(got), "mcp:") || !strings.Contains(string(got), "# project note") {
		t.Fatalf("unexpected after clear:\n%s", got)
	}

	// File containing only mcp:* entries is removed cleanly when emptied.
	cwd2 := t.TempDir()
	if err := saveProjectMcpDisabled(cwd2, []string{"rea"}); err != nil {
		t.Fatal(err)
	}
	p2 := projectConfigPath(cwd2)
	if _, err := os.Stat(p2); err != nil {
		t.Fatalf("expected config file created: %v", err)
	}
	if err := saveProjectMcpDisabled(cwd2, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p2); !os.IsNotExist(err) {
		t.Fatalf("expected empty config file removed, got err=%v", err)
	}
}

func TestDiscoverProjectMcpProjectJSONEnabledFalse(t *testing.T) {
	root := t.TempDir()
	agent := filepath.Join(root, "agent")
	cwd := filepath.Join(root, "proj")
	if err := os.MkdirAll(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cwd, ".omp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(`{"mcpServers":{"offu":{"command":"u","enabled":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".omp", "mcp.json"), []byte(`{"mcpServers":{"offp":{"command":"p","enabled":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	items, _, err := discoverProjectMcp(cwd, agent, nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]mcpServerItem{}
	for _, it := range items {
		byName[it.Name] = it
	}
	offp := byName["offp"]
	if !offp.ProjectJSONDisabled || offp.GlobalDisabled || offp.ProjectDisabled || offp.Source != "project" {
		t.Fatalf("project enabled:false misclassified: %+v", offp)
	}
	offu := byName["offu"]
	if !offu.GlobalDisabled || offu.ProjectJSONDisabled {
		t.Fatalf("user enabled:false misclassified: %+v", offu)
	}
}

func TestSaveProjectMcpDisabledRefusesSymlink(t *testing.T) {
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "outside.yml")
	if err := os.WriteFile(outsideFile, []byte("keep: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".omp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(cwd, ".omp", "config.yml")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := saveProjectMcpDisabled(cwd, []string{"rea"}); err == nil {
		t.Fatal("expected symlinked config.yml write to be refused")
	}
	if err := saveProjectMcpDisabled(cwd, nil); err == nil {
		t.Fatal("expected symlinked config.yml clear to be refused")
	}
	if got, _ := os.ReadFile(outsideFile); string(got) != "keep: 1\n" {
		t.Fatalf("outside file modified: %q", got)
	}

	cwd2 := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(cwd2, ".omp")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := saveProjectMcpDisabled(cwd2, []string{"rea"}); err == nil {
		t.Fatal("expected symlinked .omp write to be refused")
	}
	if _, err := os.Stat(filepath.Join(outside, "config.yml")); !os.IsNotExist(err) {
		t.Fatalf("wrote into symlink target: %v", err)
	}
}

func TestToggleProjectMcpKeepsConcurrentChanges(t *testing.T) {
	root := t.TempDir()
	agent := filepath.Join(root, "agent")
	cwd := filepath.Join(root, "proj")
	if err := os.MkdirAll(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(`{
		"mcpServers": {
			"alpha": {"command": "a"},
			"beta": {"command": "b"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := foldViewport(t, 80)
	a.total, a.h = 80, 20
	a.cwd = cwd
	a.settingsFile = filepath.Join(agent, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.controlDir = filepath.Join(root, "ctrl")
	if err := os.MkdirAll(a.controlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a.active.channel = filepath.Join(a.controlDir, "1.close")
	a.page = &settingsPage{group: settingsMcpGroup}
	a.refreshProjectMcp()
	if len(a.page.mcpItems) != 2 {
		t.Fatalf("expected 2 MCP items, got %+v", a.page.mcpItems)
	}
	// Another window or /pmcp disables beta after this window's snapshot.
	if err := saveProjectMcpDisabled(cwd, []string{"beta"}); err != nil {
		t.Fatal(err)
	}
	a.toggleProjectMcp("alpha")
	disabled, err := readProjectMcpDisabled(cwd)
	if err != nil || !slices.Equal(disabled, []string{"alpha", "beta"}) {
		t.Fatalf("concurrent change lost: disabled=%v err=%v msg=%q", disabled, err, a.page.message)
	}
}

func TestProjectMcpNamesSanitizedInSettings(t *testing.T) {
	root := t.TempDir()
	agent := filepath.Join(root, "agent")
	cwd := filepath.Join(root, "proj")
	if err := os.MkdirAll(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(`{
		"mcpServers": {
			"evil\u001b]0;pwn\u0007\nline": {"command": "x"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := foldViewport(t, 80)
	a.total, a.h = 80, 20
	a.cwd = cwd
	a.settingsFile = filepath.Join(agent, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.controlDir = filepath.Join(root, "ctrl")
	if err := os.MkdirAll(a.controlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a.active.channel = filepath.Join(a.controlDir, "1.close")
	a.page = &settingsPage{group: settingsMcpGroup}
	a.refreshProjectMcp()
	rows := a.settingsRows()
	joined := strings.Join(rows, "\n")
	if strings.Contains(joined, "\x1b]0;") || strings.Contains(joined, "\x07") {
		t.Fatalf("unsanitized escape sequence in settings rows: %q", joined)
	}
	if !strings.Contains(ansi.Strip(joined), "evil]0;pwnline") {
		t.Fatalf("cleaned name missing: %q", joined)
	}
}

func TestBindPreferenceAllowsVoiceKeyWhenVoiceDisabled(t *testing.T) {
	root := t.TempDir()
	a := foldViewport(t, 80)
	a.total, a.h = 80, 20
	a.settingsFile = filepath.Join(root, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	if a.settings.voice.Enabled {
		t.Fatal("voice should be disabled by default")
	}
	a.page = &settingsPage{group: settingsShortcutGroup}
	var row preference
	found := false
	for _, r := range a.preferences() {
		if r.kind == "keys" && r.action == addTab {
			row, found = r, true
			break
		}
	}
	if !found {
		t.Fatal("addTab shortcut row not found")
	}
	c, err := parseChord("Alt+X")
	if err != nil {
		t.Fatal(err)
	}
	if c != a.settings.voice.chord() {
		t.Fatalf("test expects Alt+X to be the default voice chord, got %v", a.settings.voice.chord())
	}
	a.bindPreference(row, c)
	if strings.Contains(a.page.message, "语音") || strings.Contains(a.page.message, "voice") {
		t.Fatalf("binding rejected while voice is disabled: %q", a.page.message)
	}
	data, err := os.ReadFile(a.settingsFile)
	if err != nil {
		t.Fatalf("shortcut not saved: %v", err)
	}
	if !strings.Contains(string(data), "Alt+X") {
		t.Fatalf("Alt+X not saved: %s", data)
	}
}

func TestSettingsProjectMcpUIAndIPC(t *testing.T) {
	root := t.TempDir()
	agent := filepath.Join(root, "agent")
	cwd := filepath.Join(root, "proj")
	if err := os.MkdirAll(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(`{
		"mcpServers": {
			"alpha": {"command": "a"},
			"beta": {"command": "b"},
			"glob-off": {"command": "g", "enabled": false}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	a := foldViewport(t, 80)
	a.total, a.h = 80, 20
	a.cwd = cwd
	a.settingsFile = filepath.Join(agent, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.controlDir = filepath.Join(root, "ctrl")
	if err := os.MkdirAll(a.controlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a.active.channel = filepath.Join(a.controlDir, "1.close")
	other := &tab{id: "2", channel: filepath.Join(a.controlDir, "2.close")}
	a.tabs = append(a.tabs, other)

	// .mcp-state updates loaded set; .toggle "mcp" opens Project MCP tab directly.
	if err := os.WriteFile(a.active.channel+".mcp-state", []byte(`{"loaded":["alpha","beta"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.active.channel+".toggle", []byte("mcp"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if a.page == nil || a.page.group != settingsMcpGroup {
		t.Fatalf("expected Project MCP settings tab, got %+v", a.page)
	}
	rows := a.settingsRows()
	joined := ansi.Strip(strings.Join(rows, "\n"))
	if !strings.Contains(joined, "☑ alpha") || !strings.Contains(joined, "☑ beta") || !strings.Contains(joined, "☐ glob-off") {
		t.Fatalf("checkboxes missing:\n%s", joined)
	}
	for _, line := range rows {
		if ansi.StringWidth(line) > a.w {
			t.Fatalf("line overflow: %d > %d: %q", ansi.StringWidth(line), a.w, line)
		}
	}

	// Space disables "alpha" (index 0), writes .omp/config.yml, broadcasts .mcp.
	a.typeIn([]byte(" "))
	disabled, err := readProjectMcpDisabled(cwd)
	if err != nil || !slices.Equal(disabled, []string{"alpha"}) {
		t.Fatalf("after toggle off: disabled=%v err=%v", disabled, err)
	}
	for _, tab := range a.tabs {
		raw, err := os.ReadFile(tab.channel + ".mcp")
		if err != nil {
			t.Fatalf("missing .mcp broadcast for tab %s: %v", tab.id, err)
		}
		var msg struct {
			Disabled []string `json:"disabled"`
		}
		if json.Unmarshal(raw, &msg) != nil || !slices.Equal(msg.Disabled, []string{"alpha"}) {
			t.Fatalf("bad broadcast: %s", raw)
		}
		_ = os.Remove(tab.channel + ".mcp")
	}

	// Checkboxes update immediately.
	joined = ansi.Strip(strings.Join(a.settingsRows(), "\n"))
	if !strings.Contains(joined, "☐ alpha") || !strings.Contains(joined, "☑ beta") {
		t.Fatalf("expected alpha unchecked:\n%s", joined)
	}

	// Global-disabled item cannot be toggled into project blacklist.
	a.page.index = 2 // glob-off
	a.typeIn([]byte("\r"))
	disabled, _ = readProjectMcpDisabled(cwd)
	if !slices.Equal(disabled, []string{"alpha"}) || a.page.message == "" {
		t.Fatalf("global disabled toggled unexpectedly: disabled=%v msg=%q", disabled, a.page.message)
	}

	// Clicking row 1 ("beta") toggles it off.
	left, _, top, _ := a.settingsLayout()
	a.pointer(pointer{0, left + 4, top + 3, false})
	a.pointer(pointer{0, left + 4, top + 3, true})
	disabled, _ = readProjectMcpDisabled(cwd)
	if !slices.Equal(disabled, []string{"alpha", "beta"}) {
		t.Fatalf("mouse click toggle failed: %v", disabled)
	}

	// .mcp-sync broadcasts to all OTHER tabs only.
	for _, tab := range a.tabs {
		_ = os.Remove(tab.channel + ".mcp")
	}
	if err := os.WriteFile(a.active.channel+".mcp-sync", []byte("sync"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if _, err := os.Stat(a.active.channel + ".mcp"); !os.IsNotExist(err) {
		t.Fatal("sender tab should not receive its own .mcp-sync broadcast")
	}
	if _, err := os.Stat(other.channel + ".mcp"); err != nil {
		t.Fatalf("other tab missed .mcp-sync broadcast: %v", err)
	}

	// Backspace resets project MCP blacklist and removes empty config.yml.
	a.typeIn([]byte("\x7f"))
	if _, err := os.Stat(projectConfigPath(cwd)); !os.IsNotExist(err) {
		t.Fatalf("expected project config removed after reset, err=%v", err)
	}

	// Layout stays within width at narrow and wide sizes.
	for _, width := range []int{20, 32, 45, 80, 135} {
		for _, height := range []int{4, 6, 10, 20} {
			a.w, a.h = width, height
			for _, line := range a.settingsRows() {
				if ansi.StringWidth(line) > width {
					t.Fatalf("width %d height %d overflow: %d %q", width, height, ansi.StringWidth(line), line)
				}
			}
		}
	}
}
