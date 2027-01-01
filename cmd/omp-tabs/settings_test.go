package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DingTom23/omp-tabs/internal/yamledit"
	"github.com/charmbracelet/x/ansi"
)

func TestSettingsBatchedTabs(t *testing.T) {
	a, _, _ := newTestApp(t)
	a.total = a.w
	keys := parser{keys: a.keys}
	keys.feed(a, []byte("\x1bS\x1b[200~\t\t\x1b[201~"))
	if a.page == nil || a.page.group != 0 {
		t.Fatal("pasted tabs changed the settings page")
	}
	keys.feed(a, []byte("\t\t"))
	if a.page.group != settingsShortcutGroup {
		t.Fatalf("two tabs in one read landed in group %d", a.page.group)
	}
}

func TestSettingsPage(t *testing.T) {
	a := foldViewport(t, 80)
	a.total, a.h = 80, 20
	a.settingsFile = filepath.Join(t.TempDir(), "agent", "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	keys := parser{}
	press := func(seq string) { keys.keys = a.keys; keys.feed(a, []byte(seq)) }
	press("\x1bS")
	if a.page == nil {
		t.Fatal("Alt+Shift+S didn't open preferences")
	}
	press("\x1b[200~\x1b[C\x1bS\x1b[201~")
	if a.page == nil || fileStamp(a.settingsFile) != "" {
		t.Fatal("paste changed settings")
	}
	press("\x1b[C")
	if a.settings.scrolling.lines() != 4 {
		t.Fatal(a.settings, a.page)
	}
	press("\x1b[B\x1b[D\x1b[D\x1b[D")
	if a.settings.scrolling.detailLines() != 0 {
		t.Fatal("detail wheel didn't turn off")
	}
	press("\x1b[B\x1b[C")
	if a.settings.scrolling.page(20) != 10 {
		t.Fatal("half page")
	}
	press("\x1b[B\x1b[C")
	data, err := os.ReadFile(a.active.channel + ".look")
	if err != nil || !strings.Contains(string(data), "\"detailRows\":3") {
		t.Fatal(string(data), err)
	}
	press("\x7f")
	if a.settings.appearance.DetailRows != 0 {
		t.Fatal("reset didn't restore auto height")
	}
	// Six groups include Personalize (with two sub-tabs) and Triggers at the end;
	// four back-tabs from group 0 land on Shortcuts.
	for range 4 {
		press("\x1b[Z")
	}
	press("\r")
	press("\x1bw")
	if !a.page.capture || a.page.message == "" || len(a.tabs) != 1 {
		t.Fatal("bound key escaped capture")
	}
	press("\x1bg")
	if a.page.capture || a.keys.labels[addTab] != "Alt+G" || len(a.keys.names(addTab)) != 3 {
		t.Fatal(a.page, a.keys)
	}
	press("\x1b[3~")
	if a.keys.labels[addTab] != "" {
		t.Fatal("Delete didn't clear shortcuts")
	}
	press("\x7f")
	if a.keys.labels[addTab] != "Alt+T" {
		t.Fatal("reset didn't restore defaults")
	}
	press("\x1b[F\r\x1by")
	press("\x1by")
	if a.page != nil {
		t.Fatal("can't close with new shortcut")
	}
	press("\x1by")
	if a.page == nil {
		t.Fatal("can't reopen with new shortcut")
	}
	s, issues := loadSettings(a.settingsFile)
	if len(issues) > 0 || s.keys.labels[openSettings] != "Alt+Y" || s.scrolling != a.settings.scrolling {
		t.Fatal(issues, s)
	}
	if _, _, ok := s.keys.lookup([]byte("\x1bs")); ok {
		t.Fatal("stole Alt+S from OMP")
	}
}

func TestSettingsLayoutAndMouse(t *testing.T) {
	a := foldViewport(t, 80)
	a.total, a.h = 80, 20
	a.settings, _ = parseSettings(nil)
	a.settingsFile = filepath.Join(t.TempDir(), "config.yml")
	a.toggleSettings()
	click := func(x, y int) { a.pointer(pointer{0, x, y, false}); a.pointer(pointer{0, x, y, true}) }
	left, w, top, _ := a.settingsLayout()
	click(left+w-2, top+2)
	if a.settings.scrolling.lines() != 4 {
		t.Fatal("missed wheel setting")
	}
	_, split, _ := a.settingsTabGeometry(w)
	click(left+w/split+2, a.screenY(1))
	if a.page.group != 1 {
		t.Fatal("missed category")
	}
	a.typeIn([]byte("\x1b[F"))
	a.typeIn([]byte("\x1b[D"))
	if a.settings.sound.after != 4 {
		t.Fatal(a.settings.sound)
	}
	for g := 0; g < len(settingsGroups); g++ {
		a.page.group = g
		a.page.index = len(a.preferences()) - 1
		for _, width := range []int{20, 32, 45, 80, 135} {
			for _, height := range []int{4, 6, 10, 20} {
				a.w, a.h = width, height
				rows := a.settingsRows()
				if len(rows) != height {
					t.Fatal(len(rows))
				}
				for _, line := range rows {
					if ansi.StringWidth(line) > width {
						t.Fatalf("%d: %q", width, line)
					}
				}
			}
		}
	}
}

func TestPreferenceFilePreservesHandEdits(t *testing.T) {
	const before = "\xef\xbb\xbf# hello\r\nScroll:\r\n    wheel: 2  # chat\r\n    detail: off\r\nadmin:\r\n  mode: ask\r\n"
	out, err := yamledit.Set([]byte(before), "scroll", "wheel", "8", local)
	if err != nil || string(out) != strings.Replace(before, "wheel: 2", "wheel: 8", 1) {
		t.Fatalf("%q %v", out, err)
	}
	for _, input := range []string{"# only\n", "keys:\n  # keep\n", "keys: {recent: Ctrl+R} # keep\n", "keys:\n  recent:\n    - Ctrl+R\n    - Alt+M\n# keep\n"} {
		out, err := yamledit.Set([]byte(input), "keys", "recent", "[\"Alt+,\", \"Ctrl+R\"]", local)
		s, issues := parseSettings(out)
		if err != nil || len(issues) > 0 || s.keys.labels[recentTab] != "Alt+," || !strings.Contains(string(out), "#") {
			t.Fatalf("%q => %q %v %v", input, out, err, issues)
		}
	}
	path := filepath.Join(t.TempDir(), "omp-tabs.yml")
	for _, input := range []string{"scroll: [", "scroll: nope\n", "keys: {}\n---\nadmin: {}\n", "admin:\n  mode: invalid\n", "scroll:\n  wheel: 1\n  wheel: 3\n"} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if saveSetting(path, "scroll", "wheel", "1") == nil {
			t.Fatal("accepted invalid config", input)
		}
		if b, _ := os.ReadFile(path); string(b) != input {
			t.Fatal("damaged settings", string(b))
		}
	}
}

func TestPollOnlyLiveSettings(t *testing.T) {
	a := foldViewport(t, 80)
	a.settingsFile = filepath.Join(t.TempDir(), "prefs")
	a.admin = "ask"
	write := func(data string) {
		if err := os.WriteFile(a.settingsFile, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		a.pollSettings(a.settingsCheck.Add(time.Second))
	}
	write("scroll: {wheel: 7, detail: 20}\nappearance: {sidebarWidth: 69}\nsound: {chimes: off, after: 0}\nforward: {clipboard: on}\nadmin: {mode: bypass}\n")
	if a.settings.scrolling.lines() != 7 || a.settings.scrolling.detailLines() != 20 || a.settings.sound.after != 0 || a.admin != "ask" || a.forward.clipboard || panelWidth(true, 100, a.settings.sidebar) != 60 {
		t.Fatal(a.settings)
	}
	a.chimes = make(chan string, 1)
	a.chime("ask")
	if len(a.chimes) != 0 {
		t.Fatal("chimes weren't muted")
	}
	write("scroll: {wheel: 0, detail: 21}\nsound: {after: 601}\n")
	if a.settings.scrolling.lines() != 7 || a.notice == "" {
		t.Fatal("bad reload replaced valid settings")
	}
}

func TestDetailRailClicksAndWheel(t *testing.T) {
	a := foldViewport(t, 30)
	copy(a.frames, []string{"  ├ ● Work  #3.1 ▾", "  │ │ $ cmd", "  │ │   4 more steps · Full command", "  │ │ output #17.1 ▸", "  │ ╰ 12 more ↓   Copy   #3.1", "  └ ● Next  #3.2 ▸"})
	if a.foldedAt(pointer{x: 26, y: 4}) != "3.1:cmd" || a.foldedAt(pointer{x: 8, y: 5}) != "" || a.foldedAt(pointer{x: 9, y: 6}) != "3.1:next" {
		t.Fatal("invalid hit target")
	}
	a.settings.scrolling.detail = 9
	if a.scrollDetail(pointer{code: 64, x: 4, y: 5}) || !a.scrollDetail(pointer{code: 65, x: 4, y: 5}) {
		t.Fatal("wheel boundary")
	}
	if b, _ := os.ReadFile(a.active.channel + ".fold"); string(b) != "3.1:down9" {
		t.Fatal(string(b))
	}
	a.settings.scrolling.detail = -1
	if a.scrollDetail(pointer{code: 65, x: 4, y: 5}) {
		t.Fatal("disabled wheel stole a tick")
	}
}

func TestQueueDeliverySettingOverlayAndUI(t *testing.T) {
	// YAML parsing: default, all, one-at-a-time, and invalid rejection.
	sDefault, errs := parseSettings([]byte(""))
	if len(errs) != 0 || sDefault.queueMode() != "default" {
		t.Fatalf("default parse = %q errs=%v", sDefault.queueMode(), errs)
	}
	sAll, errs := parseSettings([]byte("queue:\n  delivery: all\n"))
	if len(errs) != 0 || sAll.queueMode() != "all" {
		t.Fatalf("all parse = %q errs=%v", sAll.queueMode(), errs)
	}
	sOne, errs := parseSettings([]byte("queue:\n  delivery: one-at-a-time\n"))
	if len(errs) != 0 || sOne.queueMode() != "one-at-a-time" {
		t.Fatalf("one-at-a-time parse = %q errs=%v", sOne.queueMode(), errs)
	}
	if _, errs := parseSettings([]byte("queue:\n  delivery: bogus\n")); len(errs) == 0 {
		t.Fatal("expected error for invalid queue.delivery")
	}

	// look() JSON and sameLook() detect queue.delivery changes.
	if sDefault.sameLook(sAll) {
		t.Fatal("sameLook ignored queue.delivery change")
	}
	if !strings.Contains(string(sAll.look()), `"queueDelivery":"all"`) {
		t.Fatalf("look() missing queueDelivery: %s", sAll.look())
	}

	// tabConfigFile() leaves base config untouched for default and writes
	// steeringMode/followUpMode overlay for all and one-at-a-time.
	dir := t.TempDir()
	ctrl := t.TempDir()
	baseCfg := filepath.Join(dir, "omp-tabs.yml")
	if err := os.WriteFile(baseCfg, []byte("tui:\n  screen: inline"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{config: baseCfg, controlDir: ctrl, settings: sDefault}
	if got := a.tabConfigFile(); got != baseCfg {
		t.Fatalf("default tabConfigFile = %q, want %q", got, baseCfg)
	}
	a.settings = sAll
	overlay := a.tabConfigFile()
	if overlay == baseCfg {
		t.Fatal("expected generated overlay for queue.delivery=all")
	}
	b, err := os.ReadFile(overlay)
	if err != nil {
		t.Fatal(err)
	}
	wantSuffix := "tui:\n  screen: inline\nsteeringMode: all\nfollowUpMode: all\n"
	if string(b) != wantSuffix {
		t.Fatalf("overlay = %q, want %q", string(b), wantSuffix)
	}

	// Settings UI exposes queue.delivery in OMP customization group (not group 1) and saves changes.
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	a.settingsFile = filepath.Join(dir, "settings.yml")
	a.settings = sDefault
	a.page = &settingsPage{group: 1}
	if slices.ContainsFunc(a.preferences(), func(r preference) bool { return r.section == "queue" && r.name == "delivery" }) {
		t.Fatal("queue.delivery should not appear in Display & sound group")
	}
	a.page = &settingsPage{group: settingsPersonalizeGroup, sub: settingsPersonalizeLayoutSub}
	prefs := a.preferences()
	idx := slices.IndexFunc(prefs, func(r preference) bool { return r.section == "queue" && r.name == "delivery" })
	if idx < 0 {
		t.Fatal("queue.delivery missing from settings Personalize layout sub-tab")
	}
	if prefs[idx].display() != "跟随 OMP" {
		t.Fatalf("default display = %q", prefs[idx].display())
	}
	a.adjustPreference(prefs[idx], false)
	if a.settings.queueMode() != "all" {
		t.Fatalf("after adjustPreference, queueMode = %q, want all", a.settings.queueMode())
	}
	saved, err := os.ReadFile(a.settingsFile)
	if err != nil || !strings.Contains(string(saved), "delivery: all") {
		t.Fatalf("saved settings = %q err=%v", saved, err)
	}
}

// tabCommandArgs must point --config and OMP_TABS_OVERLAY at the same file so
// extensions can recognize omp-tabs' generated queue overlay as a normal tab.
func TestTabCommandOverlayEnvMatchesConfig(t *testing.T) {
	dir := t.TempDir()
	baseCfg := filepath.Join(dir, "omp-tabs.yml")
	if err := os.WriteFile(baseCfg, []byte("tui:\n  screen: inline\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sAll, errs := parseSettings([]byte("queue:\n  delivery: all\n"))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	a := &app{config: baseCfg, controlDir: t.TempDir(), settings: sAll}
	args, overlayEnv := a.tabCommandArgs(&tab{id: "11111111-1111-4111-8111-111111111111"})
	i := slices.Index(args, "--config")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("missing --config: %q", args)
	}
	if args[i+1] == baseCfg {
		t.Fatalf("queue.delivery=all did not use the generated overlay: %q", args)
	}
	if want := "OMP_TABS_OVERLAY=" + args[i+1]; overlayEnv != want {
		t.Fatalf("OMP_TABS_OVERLAY = %q, want %q", overlayEnv, want)
	}
}

func TestSettingsPersonalizeSubTabsAndNoDuplicateComposer(t *testing.T) {
	restoreClassicTheme(t)
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte("theme:\n  dark: titanium\ncomposer:\n  shape: box\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := foldViewport(t, 80)
	a.total, a.h = 80, 26
	a.settingsFile = filepath.Join(agentDir, "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.toggleSettings()
	a.page.group = settingsPersonalizeGroup
	a.ompCfg = readOmpConfig(agentDir)
	a.themes = discoverThemes(agentDir, a.cwd, a.runtimeTheme)

	// Sub-tab 0 (theme & style) must not duplicate composer.shape.
	themeRows := a.preferences()
	if slices.ContainsFunc(themeRows, func(r preference) bool { return r.section == "omp-composer" && r.name == "shape" }) {
		t.Fatal("composer.shape duplicated in Theme & style sub-tab")
	}
	themeScreen := ansi.Strip(strings.Join(a.settingsRows(), "\n"))
	if !strings.Contains(themeScreen, "omp config list --json") {
		t.Fatalf("expected theme preview on sub-tab 0:\n%s", themeScreen)
	}

	// Key '2' switches to Layout & status sub-tab (which owns composer.shape and layout preview).
	a.settingsKey(press{seq: []byte("2")})
	if a.page.sub != settingsPersonalizeLayoutSub {
		t.Fatalf("key '2' sub = %d, want %d", a.page.sub, settingsPersonalizeLayoutSub)
	}
	layoutRows := a.preferences()
	if !slices.ContainsFunc(layoutRows, func(r preference) bool { return r.section == "omp-composer" && r.name == "shape" }) {
		t.Fatal("composer.shape missing from Layout & status sub-tab")
	}
	layoutScreen := ansi.Strip(strings.Join(a.settingsRows(), "\n"))
	if !strings.Contains(layoutScreen, "❯") {
		t.Fatalf("expected layout preview on sub-tab 1:\n%s", layoutScreen)
	}

	// Ctrl+Left toggles back to sub-tab 0, '1' keeps it there, mouse click switches to sub-tab 1.
	a.settingsKey(press{seq: []byte("\x1b[1;5D")})
	if a.page.sub != settingsPersonalizeThemeSub {
		t.Fatalf("Ctrl+Left sub = %d, want %d", a.page.sub, settingsPersonalizeThemeSub)
	}
	left, w, _, _ := a.settingsLayout()
	_, _, subRow := a.settingsTabGeometry(w)
	if subRow < 0 {
		t.Fatal("expected visible sub-tab row")
	}
	a.settingsMouse(pointer{code: 0, x: left + w/2 + 2, y: a.screenY(subRow)})
	if a.page.sub != settingsPersonalizeLayoutSub {
		t.Fatalf("clicking right sub-tab gave %d, want %d", a.page.sub, settingsPersonalizeLayoutSub)
	}
	a.settingsKey(press{seq: []byte("1")})
	if a.page.sub != settingsPersonalizeThemeSub {
		t.Fatalf("key '1' sub = %d, want %d", a.page.sub, settingsPersonalizeThemeSub)
	}
}

func TestSettingsTabWrapAtNarrowWidthAndMouseHits(t *testing.T) {
	a := foldViewport(t, 45)
	a.total, a.w, a.h = 45, 45, 22
	a.settingsFile = filepath.Join(t.TempDir(), "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.toggleSettings()

	left, w, _, _ := a.settingsLayout()
	tabRows, split, _ := a.settingsTabGeometry(w)
	if tabRows != 2 || split != 3 {
		t.Fatalf("narrow auto wrap geometry = (%d, %d), want (2, 3)", tabRows, split)
	}
	// Click middle item on row 2 (index split + 1 == settingsPersonalizeGroup).
	a.settingsMouse(pointer{code: 0, x: left + w/2, y: a.screenY(2)})
	if a.page.group != settingsPersonalizeGroup {
		t.Fatalf("row 2 middle click selected group %d, want %d", a.page.group, settingsPersonalizeGroup)
	}
	// Click right item on row 1 (index split - 1 == settingsShortcutGroup).
	a.settingsMouse(pointer{code: 0, x: left + w - 2, y: a.screenY(1)})
	if a.page.group != settingsShortcutGroup {
		t.Fatalf("row 1 right click selected group %d, want %d", a.page.group, settingsShortcutGroup)
	}

	// Turning tabWrap off forces a single settings tab row.
	a.settings.appearance.TabWrap = "off"
	tabRows, _, _ = a.settingsTabGeometry(w)
	if tabRows != 1 {
		t.Fatalf("tabWrap=off tabRows = %d, want 1", tabRows)
	}
}
