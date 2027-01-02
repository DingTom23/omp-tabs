package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func buddyTestLocale(t *testing.T) {
	t.Helper()
	old := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = old })
}

func newBuddyTestApp(t *testing.T) (a *app, buddy, one, two *tab, sessionDir string, cfg buddyConfig) {
	t.Helper()
	sessionDir = t.TempDir()
	cfg, _, err := enableBuddy(sessionDir, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	buddy = &tab{id: cfg.SessionID, label: label{buddy: true, customName: normalizeBuddyName(cfg.Name), buddyPaused: cfg.Paused}}
	one = &tab{id: newID(), label: label{name: "主控"}}
	two = &tab{id: newID(), label: label{name: "后端开发", busy: true}}
	a = &app{
		total: 120, w: 120, h: 24,
		buddySessionDir: sessionDir, buddyDir: buddyStateDirFor(sessionDir),
		buddy: cfg, buddyLoaded: true, buddyBootstrapped: true,
		tabs: []*tab{buddy, one, two}, active: one, current: 1,
	}
	a.renumberTabs()
	return
}

func TestBuddyLauncherPreservesExtensionOnboardedBit(t *testing.T) {
	a, _, _, _, sessionDir, cfg := newBuddyTestApp(t)
	if cfg.Onboarded {
		t.Fatal("fresh buddy should not be onboarded")
	}
	// Simulate the extension writing onboarded=true after the launcher loaded
	// its in-memory config, then the user changing a Buddy menu setting.
	disk, ok := loadBuddyConfig(sessionDir)
	if !ok {
		t.Fatal("missing buddy config")
	}
	disk.Onboarded = true
	if err := saveBuddyConfig(sessionDir, disk); err != nil {
		t.Fatal(err)
	}
	if !a.saveBuddy() {
		t.Fatal("saveBuddy failed")
	}
	loaded, ok := loadBuddyConfig(sessionDir)
	if !ok || !loaded.Onboarded {
		t.Fatalf("saveBuddy dropped extension onboarded bit: %+v ok=%v", loaded, ok)
	}

	// resetBuddy keeps the onboarded bit and memory while rotating SessionID.
	oldID := a.buddy.SessionID
	if rt := a.buddyTab(); rt != nil {
		rt.channel = filepath.Join(t.TempDir(), "tab.close")
	}
	a.resetBuddy()
	loaded, ok = loadBuddyConfig(sessionDir)
	if !ok || !loaded.Onboarded || loaded.SessionID == oldID {
		t.Fatalf("resetBuddy lost onboarded bit or kept old session: %+v old=%s", loaded, oldID)
	}
}

func TestBuddyConfigPersistenceAndLifecycle(t *testing.T) {
	buddyTestLocale(t)

	sessionDir := t.TempDir()
	dir := filepath.Join(sessionDir, ".omp-tabs-buddy")
	if got := buddyStateDirFor(sessionDir); got != dir {
		t.Fatalf("state dir = %q, want %q", got, dir)
	}
	if got := buddyConfigPath(sessionDir); got != filepath.Join(dir, "buddy.json") {
		t.Fatalf("config path = %q", got)
	}
	if got := buddyMemoryDir(sessionDir); got != filepath.Join(dir, "memory") {
		t.Fatalf("memory dir = %q", got)
	}
	if _, ok := loadBuddyConfig(sessionDir); ok {
		t.Fatal("missing config must not load")
	}

	cfg, created, err := enableBuddy(sessionDir, 1700000001)
	if err != nil {
		t.Fatal(err)
	}
	if !created || cfg.Version != 1 || !cfg.Enabled || cfg.Name != "Buddy" || cfg.Proactivity != "balanced" || cfg.Paused {
		t.Fatalf("first enable = %+v created=%v", cfg, created)
	}
	if !sessionUUID.MatchString(cfg.SessionID) || cfg.CreatedAt != 1700000001 {
		t.Fatalf("first enable identity = %+v", cfg)
	}
	data, err := os.ReadFile(buddyConfigPath(sessionDir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(buddyConfigPath(sessionDir) + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("atomic temp file left behind: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(buddyConfigPath(sessionDir))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Fatalf("config mode = %o, want 600", perm)
		}
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "enabled", "sessionId", "name", "proactivity", "paused", "createdAt"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("buddy.json missing key %q: %s", key, data)
		}
	}
	if raw["version"] != float64(1) || raw["enabled"] != true || raw["name"] != "Buddy" || raw["proactivity"] != "balanced" || raw["paused"] != false {
		t.Fatalf("unexpected buddy.json = %s", data)
	}
	if info, err := os.Stat(buddyMemoryDir(sessionDir)); err != nil || !info.IsDir() {
		t.Fatalf("memory directory not created: %v", err)
	}

	// Normalization and full round-trip of optional fields.
	cfg.Name = "  小伴  "
	cfg.Proactivity = "unknown"
	cfg.Model = "provider/model"
	cfg.Effort = "high"
	cfg.Role = "reviewer"
	cfg.Onboarded = true
	if err := saveBuddyConfig(sessionDir, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, ok := loadBuddyConfig(sessionDir)
	if !ok {
		t.Fatal("saved config did not load")
	}
	if loaded.Name != "小伴" || loaded.Proactivity != "balanced" || loaded.Model != "provider/model" || loaded.Effort != "high" || loaded.Role != "reviewer" || !loaded.Onboarded || loaded.SessionID != cfg.SessionID {
		t.Fatalf("round-trip = %+v", loaded)
	}

	// Corrupt, truncated and foreign-version files are rejected untouched.
	for _, bad := range []string{"not json", `{"version":2,"enabled":true}`, `{"version":1,"sessionId":`} {
		badDir := t.TempDir()
		if err := os.MkdirAll(buddyStateDirFor(badDir), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(buddyConfigPath(badDir), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, ok := loadBuddyConfig(badDir); ok {
			t.Fatalf("accepted malformed buddy.json %q", bad)
		}
	}

	if normalizeBuddyName(" ") != "Buddy" || normalizeBuddyName(" 阿伴 ") != "阿伴" {
		t.Fatal("name normalization")
	}
	if normalizeBuddyProactivity("QUIET") != "quiet" || normalizeBuddyProactivity("active") != "active" || normalizeBuddyProactivity("") != "balanced" || normalizeBuddyProactivity("loud") != "balanced" {
		t.Fatal("proactivity normalization")
	}
	if nextBuddyProactivity("balanced") != "active" || nextBuddyProactivity("active") != "quiet" || nextBuddyProactivity("quiet") != "balanced" {
		t.Fatal("proactivity cycle")
	}
	if buddyProactivityLabel("quiet") != "安静" || buddyProactivityLabel("balanced") != "适中" || buddyProactivityLabel("active") != "积极" {
		t.Fatal("proactivity labels")
	}

	// Soft delete preserves SessionID and memory; re-enabling reuses both.
	memFile := filepath.Join(buddyMemoryDir(sessionDir), "notes.md")
	if err := os.WriteFile(memFile, []byte("remember"), 0600); err != nil {
		t.Fatal(err)
	}
	disabled, err := softDeleteBuddy(sessionDir)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Enabled || disabled.SessionID != loaded.SessionID || disabled.Name != "小伴" {
		t.Fatalf("soft delete = %+v", disabled)
	}
	if got, ok := loadBuddyConfig(sessionDir); !ok || got.Enabled || got.SessionID != loaded.SessionID {
		t.Fatalf("soft-deleted config on disk = %+v ok=%v", got, ok)
	}
	if b, err := os.ReadFile(memFile); err != nil || string(b) != "remember" {
		t.Fatalf("soft delete removed memory: %q %v", b, err)
	}
	reenabled, created, err := enableBuddy(sessionDir, 1800000000)
	if err != nil {
		t.Fatal(err)
	}
	if created || !reenabled.Enabled || reenabled.SessionID != loaded.SessionID || reenabled.Name != "小伴" || reenabled.Proactivity != "balanced" || reenabled.CreatedAt != 1700000001 {
		t.Fatalf("re-enable = %+v created=%v", reenabled, created)
	}
	if b, err := os.ReadFile(memFile); err != nil || string(b) != "remember" {
		t.Fatalf("re-enable removed memory: %q %v", b, err)
	}

	// Reset rotates SessionID and keeps memory.
	reset, err := resetBuddySession(sessionDir, reenabled)
	if err != nil {
		t.Fatal(err)
	}
	if reset.SessionID == reenabled.SessionID || !sessionUUID.MatchString(reset.SessionID) {
		t.Fatalf("reset session id = %q (old %q)", reset.SessionID, reenabled.SessionID)
	}
	if got, ok := loadBuddyConfig(sessionDir); !ok || got.SessionID != reset.SessionID {
		t.Fatalf("reset config on disk = %+v ok=%v", got, ok)
	}
	if b, err := os.ReadFile(memFile); err != nil || string(b) != "remember" {
		t.Fatalf("reset removed memory: %q %v", b, err)
	}

	// Purge removes the whole state directory.
	if err := purgeBuddy(sessionDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("purge left state dir: %v", err)
	}
	if _, err := os.Stat(memFile); !os.IsNotExist(err) {
		t.Fatalf("purge left memory: %v", err)
	}
}

func TestBuddyLaunchEnvCheckpointOwnershipAndLearning(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, one, two, sessionDir, cfg := newBuddyTestApp(t)

	// Only the Buddy tab gets the Buddy launch environment.
	if env := a.tabExtraEnv(one); len(env) != 0 {
		t.Fatalf("ordinary tab inherited buddy env: %v", env)
	}
	if env := a.tabExtraEnv(two); len(env) != 0 {
		t.Fatalf("ordinary tab inherited buddy env: %v", env)
	}
	env := a.tabExtraEnv(buddy)
	wantDir := "OMP_TABS_BUDDY_DIR=" + buddyStateDirFor(sessionDir)
	if !slices.Contains(env, "OMP_TABS_BUDDY=1") || !slices.Contains(env, wantDir) {
		t.Fatalf("buddy env = %v, want %q and %q", env, "OMP_TABS_BUDDY=1", wantDir)
	}
	if got := a.tabExtraEnv(nil); len(got) != 0 {
		t.Fatal("nil tab env")
	}

	// Checkpoints record Buddy ownership separately and never list it as a tab.
	wsDir := t.TempDir()
	ws := &workspace{file: filepath.Join(wsDir, "window-1.json")}
	a.storage = ws
	a.saveLayout(one)
	saved := loadCheckpoint(ws.file)
	if saved.Buddy != buddy.id || saved.Active != one.id || !slices.Equal(saved.Tabs, []string{one.id, two.id}) {
		t.Fatalf("checkpoint = %+v", saved)
	}
	if slices.Contains(saved.Tabs, buddy.id) {
		t.Fatal("Buddy leaked into ordinary checkpoint tabs")
	}
	if _, ok := saved.Names[buddy.id]; ok {
		t.Fatal("Buddy leaked into checkpoint names")
	}
	entries, err := os.ReadDir(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "window-1.json" {
		t.Fatalf("workspace directory got extra files: %v", entries)
	}

	// Another live window owning Buddy is detected via the Buddy field.
	otherFile := filepath.Join(wsDir, "window-2.json")
	otherLock, err := lockSlot(otherFile)
	if err != nil {
		t.Fatal(err)
	}
	defer otherLock.Close()
	otherData, _ := json.Marshal(checkpoint{Version: 1, Tabs: []string{}, Buddy: buddy.id})
	if err := os.WriteFile(otherFile, otherData, 0600); err != nil {
		t.Fatal(err)
	}
	if !ws.ownedElsewhere(buddy.id) {
		t.Fatal("Buddy ownership in another window not detected")
	}
	if ws.ownedElsewhere(one.id) {
		t.Fatal("ordinary tab incorrectly treated as owned elsewhere")
	}

	// Restoration in the second window becomes a read-only dormant placeholder,
	// still leftmost, while the active ordinary tab index is preserved.
	one2 := &tab{id: newID(), label: label{name: "普通标签"}}
	a2 := &app{
		total: 100, w: 100, h: 20, storage: ws,
		buddySessionDir: sessionDir, buddyDir: buddyStateDirFor(sessionDir),
		buddy: cfg, buddyLoaded: true,
		tabs: []*tab{one2}, active: one2, current: 0,
	}
	a2.renumberTabs()
	a2.maybeRestoreBuddy()
	if len(a2.tabs) != 2 || !a2.tabs[0].buddy || !a2.tabs[0].dormant || a2.tabs[0].id != cfg.SessionID || a2.tabs[0].number != 0 {
		t.Fatalf("cross-window restore tabs = %+v", a2.tabs)
	}
	if a2.tabs[1] != one2 || a2.tabs[1].number != 1 || a2.current != 1 || a2.active != one2 {
		t.Fatalf("cross-window restore shifted active: %+v current=%d", a2.tabs, a2.current)
	}
	if !strings.Contains(a2.notice, "另一个窗口") {
		t.Fatalf("cross-window notice = %q", a2.notice)
	}
	if a2.buddyTab() != a2.tabs[0] {
		t.Fatal("buddyTab did not find the placeholder")
	}

	// Learning the OMP session directory loads buddy.json and refreshes the
	// existing Buddy tab label without spawning another process.
	if err := saveBuddyConfig(sessionDir, func() buddyConfig {
		c := cfg
		c.Name = "阿伴"
		c.Paused = true
		return c
	}()); err != nil {
		t.Fatal(err)
	}
	buddyTab := &tab{id: cfg.SessionID, label: label{buddy: true, customName: "Buddy"}}
	plain := &tab{id: newID(), label: label{name: "主控"}}
	a3 := &app{tabs: []*tab{buddyTab, plain}, active: plain, current: 1}
	a3.renumberTabs()
	a3.learnBuddySessionDir(sessionDir)
	if !a3.buddyLoaded || a3.buddyDir != buddyStateDirFor(sessionDir) || a3.buddy.Name != "阿伴" || !a3.buddy.Paused || !a3.buddyEnabled() {
		t.Fatalf("learned buddy = %+v loaded=%v", a3.buddy, a3.buddyLoaded)
	}
	if buddyTab.customName != "阿伴" || !buddyTab.buddyPaused || buddyTab.number != 0 {
		t.Fatalf("learned label = %+v", buddyTab.label)
	}
	if len(a3.tabs) != 2 {
		t.Fatalf("learning spawned extra tabs: %d", len(a3.tabs))
	}
}

func TestBuddyCachedDirectoryRebuildsWhenSessionDirMoves(t *testing.T) {
	a, buddy, plain, _, _, cfg := newBuddyTestApp(t)
	dir := t.TempDir()
	a.exe = os.Args[0]
	a.controlDir = dir
	a.config = filepath.Join(dir, "omp-tabs.yml")
	a.events = make(chan event, 32)
	buddy.dormant = true // a cached placeholder is replaced without a live process
	buddy.cachedBuddy = true
	a.tabs = []*tab{buddy, plain}
	a.active = plain
	a.current = 1

	newDir := t.TempDir()
	newCfg := cfg
	newCfg.Name = "新伴"
	newCfg.SessionID = newID()
	if err := saveBuddyConfig(newDir, newCfg); err != nil {
		t.Fatal(err)
	}
	a.learnBuddySessionDir(newDir)
	defer cleanupSpawnedTabs(a)
	if a.buddySessionDir != filepath.Clean(newDir) || a.buddyDir != buddyStateDirFor(newDir) {
		t.Fatalf("directory not updated: dir=%q state=%q", a.buddySessionDir, a.buddyDir)
	}
	if a.buddy.SessionID != newCfg.SessionID || a.buddy.Name != "新伴" {
		t.Fatalf("config not reloaded: %+v", a.buddy)
	}
	bt := a.buddyTab()
	if len(a.tabs) != 2 || bt == nil || a.tabs[0] != bt || bt.id != newCfg.SessionID || bt.dormant || bt.cachedBuddy {
		t.Fatalf("stale Buddy was not replaced: tabs=%+v", a.tabs)
	}
	if slices.Contains(a.tabs, buddy) {
		t.Fatal("old Buddy tab survived the directory change")
	}
	if a.active != plain || a.tabs[1] != plain {
		t.Fatal("rebuild stole focus from the ordinary tab")
	}
}

func TestBuddyTopBarLayoutDiamondStatesAndNumbering(t *testing.T) {
	buddyTestLocale(t)

	// Four diamond states plus the paused override.
	cases := []struct {
		name  string
		label label
		mark  string
		color string
		rank  int
	}{
		{"idle", label{buddy: true}, "◇", stateDim, 8},
		{"paused", label{buddy: true, buddyPaused: true, working: true, stateMessage: true}, "◇", stateDim, 8},
		{"busy", label{buddy: true, busy: true}, "◈", stateBlue, 5},
		{"working", label{buddy: true, working: true}, "◈", stateBlue, 5},
		{"message", label{buddy: true, stateMessage: true}, "◆", statePurple, 4},
		{"unread", label{buddy: true, unread: true}, "◆", stateGreen, 6},
		{"waiting", label{buddy: true, stateWaiting: true}, "!", stateAmber, 2},
		{"asking", label{buddy: true, asking: true}, "!", stateAmber, 2},
		{"error", label{buddy: true, stateError: true}, "!", stateAmber, 2},
	}
	for _, tc := range cases {
		mark, color, rank := statusOf(tc.label)
		if mark != tc.mark || color != tc.color || rank != tc.rank {
			t.Errorf("%s: statusOf = %q %q %d, want %q %q %d", tc.name, mark, color, rank, tc.mark, tc.color, tc.rank)
		}
		tc.label.customName = "Buddy"
		body, width := buddyBody(tc.label, false, 24, false)
		if width != 22 || ansi.StringWidth(ansi.Strip(body)) != 22 {
			t.Errorf("%s: buddyBody width = %d, plain width = %d", tc.name, width, ansi.StringWidth(ansi.Strip(body)))
		}
		plain := ansi.Strip(body)
		if !strings.Contains(plain, tc.mark+" Buddy") || strings.Contains(plain, "│") || !strings.Contains(body, tc.color) {
			t.Errorf("%s: rendered %q (styled %q)", tc.name, plain, body)
		}
		if strings.Contains(plain, "×") || strings.Contains(plain, "0") {
			t.Errorf("%s: buddy body leaked number/close: %q", tc.name, plain)
		}
	}

	// Direct labels without numbers normalize ordinary tabs from 1.
	labels := []label{
		{buddy: true, customName: "Buddy"},
		{name: "主控"},
		{busy: true, name: "后端开发"},
	}
	norm := normalizeTabNumbers(labels)
	if norm[0].number != 0 || norm[1].number != 1 || norm[2].number != 2 {
		t.Fatalf("normalized numbers = %+v", norm)
	}
	if tabNumber(label{buddy: true}, 0) != 0 {
		t.Fatal("buddy must not have a tab number")
	}
	line, hits, first := bar(labels, 0, 120, 0)
	if first != 0 || ansi.StringWidth(line) != 120 {
		t.Fatalf("bar first=%d width=%d", first, ansi.StringWidth(line))
	}
	plain := ansi.Strip(line)
	if !strings.Contains(plain, "◇ Buddy") || !strings.Contains(plain, "│") {
		t.Fatalf("bar missing Buddy slot: %q", plain)
	}
	if strings.Index(plain, "Buddy") > strings.Index(plain, "主控") {
		t.Fatalf("Buddy not leftmost: %q", plain)
	}
	if !strings.Contains(plain, "1 · 主控") || !strings.Contains(plain, "2 ◉ 后端开发") {
		t.Fatalf("ordinary numbering wrong: %q", plain)
	}
	if strings.Contains(plain, "0 ") || strings.Contains(plain, "│ 0") {
		t.Fatalf("Buddy leaked number zero: %q", plain)
	}
	buddyHit, ok := tabHit(hits, 0)
	if !ok {
		t.Fatalf("missing Buddy hit: %v", hits)
	}
	if text := ansi.Strip(ansi.Cut(line, buddyHit.from, buddyHit.to)); text != " ◇ Buddy" {
		t.Fatalf("Buddy hit text = %q, want %q", text, " ◇ Buddy")
	}
	// The dim separator is rendered outside the Buddy hit span.
	if text := ansi.Strip(ansi.Cut(line, buddyHit.from, buddyHit.to+2)); text != " ◇ Buddy │" {
		t.Fatalf("Buddy slot text = %q, want %q", text, " ◇ Buddy │")
	}
	if tabAt(hits, buddyHit.to) != ignore || tabAt(hits, buddyHit.to+1) != ignore {
		t.Fatalf("Buddy separator is clickable: hits=%v buddy=%+v", hits, buddyHit)
	}
	if strings.Contains(ansi.Strip(ansi.Cut(line, buddyHit.from, buddyHit.to)), "×") {
		t.Fatalf("Buddy has a close button: %q", plain)
	}
	for _, h := range hits {
		if h.action == closeBase {
			t.Fatalf("Buddy got a close hit: %v", hits)
		}
	}
	if _, ok := tabHit(hits, closeBase-1); !ok {
		t.Fatalf("ordinary tab 1 missing close hit: %v", hits)
	}
	if _, ok := tabHit(hits, closeBase-2); !ok {
		t.Fatalf("ordinary tab 2 missing close hit: %v", hits)
	}

	// Even with showClose requested, Buddy never renders a close button, and
	// its body leaves the two separator cells outside the returned width.
	body, width := tabBodyRow(label{buddy: true, customName: "Buddy"}, 0, true, 20, true, false)
	if width != 18 || ansi.StringWidth(ansi.Strip(body)) != 18 || strings.Contains(ansi.Strip(body), "×") || strings.Contains(ansi.Strip(body), "│") {
		t.Fatalf("tabBodyRow buddy = %q width=%d", ansi.Strip(body), width)
	}

	// Layout stays exact and never reserves a close target for Buddy across
	// width modes, bar heights, widths and active tabs.
	for _, mode := range []string{tabWidthNormal, tabWidthCompact, tabWidthWide} {
		for _, rows := range []int{1, 2, 3} {
			for cols := 12; cols <= 160; cols += 7 {
				for cur := range labels {
					lines, hits, _ := barLines(labels, cur, cols, 0, mode, rows)
					if len(lines) != rows {
						t.Fatalf("mode=%s rows=%d: got %d lines", mode, rows, len(lines))
					}
					for i, l := range lines {
						if w := ansi.StringWidth(l); w != cols {
							t.Fatalf("mode=%s rows=%d cols=%d line %d width=%d: %q", mode, rows, cols, i, w, ansi.Strip(l))
						}
					}
					for _, h := range hits {
						if h.from < 0 || h.to > cols || h.from >= h.to {
							t.Fatalf("mode=%s cols=%d bad hit %+v", mode, cols, h)
						}
						if h.action == closeBase {
							t.Fatalf("mode=%s rows=%d cols=%d cur=%d: Buddy close hit %+v", mode, rows, cols, cur, h)
						}
						if h.action <= closeBase {
							i := closeBase - h.action
							if i <= 0 || i >= len(labels) {
								t.Fatalf("bad close target %+v", h)
							}
						}
						if h.action >= 0 && h.action < len(labels) {
							if tabAt(hits, h.from) != h.action || tabAt(hits, h.to-1) != h.action {
								t.Fatalf("hit boundary mismatch mode=%s cols=%d: %+v %v", mode, cols, h, hits)
							}
						}
					}
				}
			}
		}
	}

	// Alt+1..9 address ordinary tabs by ordinal, while plain clicks/actions use
	// real tab indices (Buddy is index 0).
	a, buddy, one, two, _, _ := newBuddyTestApp(t)
	if a.ordinaryTabCount() != 2 || a.ordinaryTabIndex(0) != 1 || a.ordinaryTabIndex(1) != 2 || a.ordinaryTabIndex(2) != -1 {
		t.Fatalf("ordinary mapping count=%d idx0=%d idx1=%d idx2=%d", a.ordinaryTabCount(), a.ordinaryTabIndex(0), a.ordinaryTabIndex(1), a.ordinaryTabIndex(2))
	}
	a.selectTab(0)
	if a.active != buddy {
		t.Fatal("could not activate Buddy")
	}
	a.action(jumpTabBase) // Alt+1 -> ordinary #1, never Buddy
	if a.active != one || a.tabs[a.current] != one {
		t.Fatalf("Alt+1 selected %+v, want ordinary #1", a.active)
	}
	a.action(jumpTabBase - 1) // Alt+2 -> ordinary #2
	if a.active != two {
		t.Fatalf("Alt+2 selected %+v, want ordinary #2", a.active)
	}
	a.action(jumpTabBase - 2) // Alt+3 does not exist
	if a.active != two {
		t.Fatalf("Alt+3 should be a no-op, active=%+v", a.active)
	}
	a.action(0) // clicking the leftmost slot selects Buddy directly
	if a.active != buddy {
		t.Fatalf("action(0) selected %+v, want Buddy", a.active)
	}
	a.action(1) // clicking the first ordinary slot selects ordinary #1
	if a.active != one {
		t.Fatal("action(1) did not select ordinary #1")
	}
}

func TestBuddyPointerClickReturnAndCloseReorderProtection(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, one, two, _, _ := newBuddyTestApp(t)
	dir := t.TempDir()
	a.controlDir = dir
	buddy.channel = filepath.Join(dir, "buddy.close")
	one.channel = filepath.Join(dir, "one.close")
	two.channel = filepath.Join(dir, "two.close")
	a.active = one
	a.current = 1
	a.ensureBarHits()
	buddyHit, ok := tabHit(a.hits, 0)
	if !ok {
		t.Fatalf("no Buddy hit: %v", a.hits)
	}
	x := buddyHit.from + 1
	y := 1

	// Clicking the Buddy slot enters Buddy; clicking it again returns to the
	// previous working tab instead of starting a rename.
	a.pointer(pointer{code: 0, x: x, y: y})
	if a.active != buddy || a.buddyReturn != one {
		t.Fatalf("first Buddy click active=%v return=%v", a.active == buddy, a.buddyReturn == one)
	}
	if a.dragSource != nil {
		t.Fatal("Buddy became a drag source")
	}
	a.pointer(pointer{code: 0, x: x, y: y, release: true})
	a.ensureBarHits()
	a.pointer(pointer{code: 0, x: x, y: y})
	a.pointer(pointer{code: 0, x: x, y: y, release: true})
	if a.active != one {
		t.Fatalf("second Buddy click did not return to previous tab (active=%v)", a.active == buddy)
	}
	if a.rename != nil {
		t.Fatal("clicking Buddy started a rename")
	}

	// Right-click opens the exclusive Buddy menu.
	a.openTabMenu(0, x)
	if a.menu == nil || a.menu.tab != buddy {
		t.Fatal("right click did not open Buddy menu")
	}
	items := a.menuItemsFor(a.menu)
	if !slices.Equal(items, []string{"修改名字", "切换主动程度", "暂停主动联系", "重置对话", "删除搭档"}) {
		t.Fatalf("Buddy menu items = %v", items)
	}
	a.closeTabMenu()

	// No ×, no middle-click close, no Alt+W close.
	a.active = buddy
	a.current = 0
	a.ensureBarHits()
	if _, ok := tabHit(a.hits, closeBase); ok {
		t.Fatal("Buddy has a close target")
	}
	a.requestTabClose(0, true)
	if !buddy.closeSent.IsZero() || a.notice == "" || !strings.Contains(a.notice, "常驻") {
		t.Fatalf("requestTabClose buddy closeSent=%v notice=%q", buddy.closeSent, a.notice)
	}
	if _, err := os.Stat(buddy.channel); !os.IsNotExist(err) {
		t.Fatalf("Buddy close request wrote channel file: %v", err)
	}
	a.notice = ""
	a.action(closeActive) // Alt+W
	if !buddy.closeSent.IsZero() || !strings.Contains(a.notice, "常驻") {
		t.Fatalf("Alt+W closed Buddy: closeSent=%v notice=%q", buddy.closeSent, a.notice)
	}
	a.notice = ""
	a.ensureBarHits()
	a.pointer(pointer{code: 1, x: x, y: y}) // middle click
	if !buddy.closeSent.IsZero() || !strings.Contains(a.notice, "常驻") {
		t.Fatalf("middle click closed Buddy: closeSent=%v notice=%q", buddy.closeSent, a.notice)
	}

	// Pin action is refused with a hint; order and pin state stay put.
	a.notice, a.flash = "", ""
	a.togglePinTab(0)
	if buddy.pinned || a.tabs[0] != buddy || !strings.Contains(a.flash, "常驻") {
		t.Fatalf("togglePinTab buddy changed state: pinned=%v flash=%q", buddy.pinned, a.flash)
	}

	// Drag/reorder and keyboard move never move or cross Buddy.
	if a.moveTabTo(0, 1) || a.moveTabTo(1, 0) {
		t.Fatal("moveTabTo accepted Buddy")
	}
	a.active = buddy
	a.current = 0
	a.moveActiveTab(1)
	if a.tabs[0] != buddy || a.tabs[1] != one || a.tabs[2] != two {
		t.Fatalf("moveActiveTab moved Buddy or crossed it: %v", a.tabs)
	}
	a.active = one
	a.current = 1
	a.moveActiveTab(-1)
	if a.tabs[0] != buddy || a.tabs[1] != one || a.tabs[2] != two {
		t.Fatal("ordinary tab crossed into Buddy's slot")
	}
	a.moveActiveTab(1)
	if a.tabs[0] != buddy || a.tabs[1] != two || a.tabs[2] != one || buddy.number != 0 || one.number != 2 || two.number != 1 {
		t.Fatalf("ordinary reorder broke Buddy slot/numbering: %v", a.tabs)
	}

	// Removing Buddy (after a lifecycle close) is never remembered for reopen.
	a.closed = nil
	a.rememberClosed(buddy, 0)
	if len(a.closed) != 0 {
		t.Fatal("Buddy entered the reopen stack")
	}

	// Bulk close skips Buddy.
	a2, buddy2, one2, two2, _, _ := newBuddyTestApp(t)
	d2 := t.TempDir()
	a2.controlDir = d2
	buddy2.channel = filepath.Join(d2, "buddy.close")
	one2.channel = filepath.Join(d2, "one.close")
	two2.channel = filepath.Join(d2, "two.close")
	a2.closeOtherTabs(one2)
	if !buddy2.closeSent.IsZero() || len(a2.tabs) != 3 {
		t.Fatal("closeOtherTabs touched Buddy")
	}
	if two2.closeSent.IsZero() {
		t.Fatal("closeOtherTabs did not close ordinary tab")
	}
	// closeTabsRight skips Buddy even if Buddy appears to the right in an
	// artificial ordering.
	b3 := &tab{id: newID(), label: label{buddy: true}}
	pLeft := &tab{id: newID(), channel: filepath.Join(d2, "left.close")}
	pRight := &tab{id: newID(), channel: filepath.Join(d2, "right.close")}
	a3 := &app{tabs: []*tab{pLeft, b3, pRight}}
	a3.closeTabsRight(pLeft)
	if !b3.closeSent.IsZero() || pRight.closeSent.IsZero() {
		t.Fatalf("closeTabsRight skip buddy: buddySent=%v rightSent=%v", b3.closeSent, pRight.closeSent)
	}

	// handleBuddyRequest pause/resume and status use the same config store.
	a4, _, _, _, sessionDir4, _ := newBuddyTestApp(t)
	req := func(action string) []byte {
		data, _ := json.Marshal(buddyRequest{V: 1, Action: action, SessionDir: sessionDir4})
		return data
	}
	a4.handleBuddyRequest(req("status"))
	if a4.buddy.Paused {
		t.Fatal("status changed paused state")
	}
	a4.handleBuddyRequest(req("pause"))
	if !a4.buddy.Paused {
		t.Fatal("pause request did not pause Buddy")
	}
	if cfg, ok := loadBuddyConfig(sessionDir4); !ok || !cfg.Paused {
		t.Fatalf("pause not persisted: %+v ok=%v", cfg, ok)
	}
	a4.handleBuddyRequest([]byte("resume"))
	if a4.buddy.Paused {
		t.Fatal("plain resume request did not resume Buddy")
	}
	if cfg, ok := loadBuddyConfig(sessionDir4); !ok || cfg.Paused {
		t.Fatalf("resume not persisted: %+v ok=%v", cfg, ok)
	}
}

func TestBuddySidebarBlockRenderClickHighlightAndNoDuplicates(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, one, two, _, cfg := newBuddyTestApp(t)
	a.buddy.Name = "小伴"
	if !a.saveBuddy() {
		t.Fatal("saveBuddy failed")
	}
	// saveBuddy updated cfg on disk and tab labels; keep fixture cfg in sync.
	cfg = a.buddy
	oldID := newID()
	a.side = sidebar{
		open: true, focus: true, width: 36, view: viewAll,
		history: []historyEntry{
			{ID: cfg.SessionID, Title: "Buddy history", Modified: 400},
			{ID: one.id, Title: "主控会话", Modified: 300},
			{ID: two.id, Title: "后端会话", Modified: 200},
			{ID: oldID, Title: "旧会话", Modified: 100},
		},
	}
	a.total = 120
	a.w = 84
	a.h = 16

	paintRows(t, a)
	rows := a.side.rows
	if len(rows) < 4 {
		t.Fatalf("sidebar rows too short: %+v", rows)
	}
	if !rows[0].buddy || rows[0].id != cfg.SessionID || rows[0].tab != buddy || rows[0].name != "小伴" || rows[0].icon != "◇" || rows[0].status != "空闲" {
		t.Fatalf("Buddy row = %+v", rows[0])
	}
	if !rows[1].divider {
		t.Fatalf("missing divider after Buddy row: %+v", rows[1])
	}
	buddyRows := 0
	for _, r := range rows {
		if r.buddy || r.id == cfg.SessionID {
			buddyRows++
		}
	}
	if buddyRows != 1 {
		t.Fatalf("Buddy duplicated in sidebar rows: %+v", rows)
	}
	if a.side.totalSessions != 3 {
		t.Fatalf("sidebar total sessions = %d, want 3 (Buddy excluded)", a.side.totalSessions)
	}
	if model := a.treeModel(); model.nodes[cfg.SessionID] != nil {
		t.Fatal("Buddy leaked into tree model")
	}
	counts := ansi.Strip(a.panelCounts())
	if !strings.Contains(counts, "全部 3") || !strings.Contains(counts, "已打开 2") {
		t.Fatalf("sidebar counts = %q", counts)
	}
	for i, line := range a.side.frames {
		if ansi.StringWidth(line) != a.side.width {
			t.Fatalf("sidebar frame %d width = %d: %q", i, ansi.StringWidth(line), ansi.Strip(line))
		}
	}
	buddyLine := ansi.Strip(a.side.frames[2])
	dividerLine := ansi.Strip(a.side.frames[3])
	if !strings.Contains(buddyLine, "◇") || !strings.Contains(buddyLine, "小伴") || !strings.Contains(buddyLine, "空闲") {
		t.Fatalf("Buddy sidebar line = %q", buddyLine)
	}
	if !strings.Contains(dividerLine, "─") || strings.Contains(dividerLine, "Buddy") {
		t.Fatalf("divider line = %q", dividerLine)
	}
	if a.activeSidebarRow(rows[0]) {
		t.Fatal("Buddy highlighted while ordinary tab active")
	}
	if strings.Contains(a.side.frames[2], selectedBG) {
		t.Fatalf("Buddy row highlighted unexpectedly: %q", a.side.frames[2])
	}

	// Open view lists ordinary tabs once plus the dedicated Buddy block.
	a.showView(viewOpen)
	paintRows(t, a)
	rows = a.side.rows
	if len(rows) != 4 || !rows[0].buddy || !rows[1].divider {
		t.Fatalf("open view rows = %+v", rows)
	}
	var openIDs []string
	for _, r := range rows[2:] {
		if r.buddy || r.divider {
			t.Fatalf("unexpected row in open view: %+v", r)
		}
		openIDs = append(openIDs, r.id)
	}
	slices.Sort(openIDs)
	wantIDs := []string{one.id, two.id}
	slices.Sort(wantIDs)
	if !slices.Equal(openIDs, wantIDs) {
		t.Fatalf("open view ids = %v, want %v", openIDs, wantIDs)
	}

	// Clicking the Buddy row enters Buddy and highlights it.
	a.showView(viewAll)
	a.active = one
	a.current = 1
	paintRows(t, a)
	p := pointer{code: 0, x: 10, y: a.screenY(2)}
	if !a.panelMouse(&p) {
		t.Fatal("Buddy row click not consumed")
	}
	a.side.held = false
	if a.active != buddy || a.current != 0 || a.buddyReturn != one {
		t.Fatalf("Buddy row click active=%v current=%d", a.active == buddy, a.current)
	}
	paintRows(t, a)
	rows = a.side.rows
	if !a.activeSidebarRow(rows[0]) || !strings.Contains(a.side.frames[2], selectedBG) {
		t.Fatalf("Buddy row not highlighted: %q", a.side.frames[2])
	}
	if a.activeSidebarRow(rows[2]) || strings.Contains(a.side.frames[4], selectedBG) {
		t.Fatalf("ordinary row still highlighted: %q", a.side.frames[4])
	}

	// Clicking the divider is a no-op.
	a.active = one
	a.current = 1
	paintRows(t, a)
	p = pointer{code: 0, x: 10, y: a.screenY(3)}
	a.panelMouse(&p)
	a.side.held = false
	if a.active != one {
		t.Fatal("divider click changed active tab")
	}

	// Status text follows live Buddy state.
	setStatus := func(working, stateMessage, unread, paused bool) panelItem {
		t.Helper()
		buddy.working, buddy.stateMessage, buddy.unread, buddy.buddyPaused = working, stateMessage, unread, paused
		a.buddy.Paused = paused
		paintRows(t, a)
		return a.side.rows[0]
	}
	if row := setStatus(true, false, false, false); row.status != "思考中" || row.icon != "◈" {
		t.Fatalf("working row = %+v", row)
	}
	if row := setStatus(false, true, false, false); row.status != "有新消息" || row.icon != "◆" || row.color != statePurple {
		t.Fatalf("message row = %+v", row)
	}
	if row := setStatus(false, false, true, false); row.status != "有新进展" || row.icon != "◆" || row.color != stateGreen {
		t.Fatalf("unread row = %+v", row)
	}
	if row := setStatus(false, false, false, true); row.status != "已暂停" || row.icon != "◇" || row.color != stateDim {
		t.Fatalf("paused row = %+v", row)
	}
	setStatus(false, false, false, false)

	// Keyboard navigation skips the divider; M/P/V refuse Buddy.
	a.side.focus = true
	a.side.cursor = 0
	paintRows(t, a)
	if !a.panelKey("\x1b[B") {
		t.Fatal("down arrow not handled")
	}
	if a.side.cursor != 2 || !selectablePanelRow(a.side.rows[a.side.cursor]) {
		t.Fatalf("down arrow cursor = %d row=%+v", a.side.cursor, a.side.rows[a.side.cursor])
	}
	if !a.panelKey("\x1b[A") || a.side.cursor != 0 {
		t.Fatalf("up arrow cursor = %d", a.side.cursor)
	}
	if !a.panelKey("M") || a.side.moving != nil {
		t.Fatal("M must not move Buddy")
	}
	if !a.panelKey("P") || a.notice != "" {
		t.Fatalf("P must not promote Buddy: notice=%q", a.notice)
	}
	a.active = one
	a.current = 1
	paintRows(t, a)
	a.side.focus = true
	a.side.cursor = 0
	if !a.panelKey("\r") || a.active != buddy {
		t.Fatal("Enter on Buddy row did not open Buddy")
	}

	// Switcher and Ctrl+Q ignore idle Buddy but honor its attention states.
	a2, buddy2, one2, two2, _, cfg2 := newBuddyTestApp(t)
	a2.side.history = []historyEntry{
		{ID: cfg2.SessionID, Title: "Buddy history", Modified: 300},
		{ID: one2.id, Title: "主控", Modified: 200},
		{ID: two2.id, Title: "后端", Modified: 100},
	}
	items := a2.allSwitcherItems()
	for _, it := range items {
		if it.tab == buddy2 || it.id == cfg2.SessionID {
			t.Fatalf("idle Buddy appeared in switcher: %+v", it)
		}
	}
	if target, _ := a2.nextPending(); target == buddy2 {
		t.Fatal("idle Buddy entered pending attention queue")
	}
	buddy2.working = true
	if target, _ := a2.nextPending(); target == buddy2 {
		t.Fatal("working Buddy entered pending attention queue")
	}
	buddy2.working = false
	buddy2.stateMessage = true
	items = a2.allSwitcherItems()
	seenBuddy := 0
	for _, it := range items {
		if it.tab == buddy2 || it.id == cfg2.SessionID {
			seenBuddy++
			if it.section != switchPending || it.tab != buddy2 {
				t.Fatalf("Buddy switcher item not in pending section: %+v", it)
			}
			if it.detail != pendingStatusText(pendingMessage) {
				t.Fatalf("Buddy pending detail = %q", it.detail)
			}
		}
	}
	if seenBuddy != 1 {
		t.Fatalf("Buddy switcher appearances = %d, want 1", seenBuddy)
	}
	if target, kind := a2.nextPending(); target != buddy2 || kind != pendingMessage {
		t.Fatalf("pending Buddy target=%v kind=%d", target == buddy2, kind)
	}
	buddy2.stateMessage = false
	buddy2.unread = true
	if target, kind := a2.nextPending(); target != buddy2 || kind != pendingDone {
		t.Fatalf("unread Buddy target=%v kind=%d", target == buddy2, kind)
	}
	buddy2.unread = false
	buddy2.stateWaiting = true
	if target, kind := a2.nextPending(); target != buddy2 || kind != pendingWaiting {
		t.Fatalf("waiting Buddy target=%v kind=%d", target == buddy2, kind)
	}
	// Paused Buddy suppresses pending jumps.
	a2.buddy.Paused = true
	buddy2.buddyPaused = true
	if target, _ := a2.nextPending(); target == buddy2 {
		t.Fatal("paused Buddy entered pending attention queue")
	}
	a2.buddy.Paused = false
	buddy2.buddyPaused = false
	a2.active = one2
	a2.current = 1
	a2.switchRecent()
	if a2.active != buddy2 {
		t.Fatal("Ctrl+Q did not visit a waiting Buddy")
	}
	a2.switchRecent()
	if a2.active != one2 {
		t.Fatalf("Ctrl+Q did not return to anchor after Buddy: active=%v", a2.active == buddy2)
	}
}

func TestBuddyContextMenuRenameProactivityPauseResetDelete(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, _, _, sessionDir, _ := newBuddyTestApp(t)
	dir := t.TempDir()
	buddy.channel = filepath.Join(dir, "buddy.close")
	memFile := filepath.Join(buddyMemoryDir(sessionDir), "memory.md")
	if err := os.WriteFile(memFile, []byte("kept"), 0600); err != nil {
		t.Fatal(err)
	}
	openMenu := func() []string {
		t.Helper()
		a.openTabMenu(0, 5)
		if a.menu == nil || a.menu.tab != buddy {
			t.Fatal("Buddy menu did not open")
		}
		return a.menuItemsFor(a.menu)
	}

	if items := openMenu(); !slices.Equal(items, []string{"修改名字", "切换主动程度", "暂停主动联系", "重置对话", "删除搭档"}) {
		t.Fatalf("menu = %v", items)
	} else {
		a.closeTabMenu()
	}

	// Rename writes back to buddy.json and every tab label.
	openMenu()
	a.runTabMenuItem(0)
	if a.menu != nil || a.rename == nil || a.rename.tab != buddy {
		t.Fatalf("rename did not start: menu=%v rename=%v", a.menu, a.rename)
	}
	a.rename.draft = "  小伴  "
	a.commitRename()
	if got, _ := loadBuddyConfig(sessionDir); got.Name != "小伴" {
		t.Fatalf("renamed config = %+v", got)
	}
	if a.buddy.Name != "小伴" || buddy.customName != "小伴" || displayName(a.tabLabel(buddy)) != "小伴" {
		t.Fatalf("renamed label = %+v", buddy.label)
	}

	// Proactivity cycles balanced -> active -> quiet -> balanced and persists.
	for _, want := range []string{"active", "quiet", "balanced"} {
		openMenu()
		a.runTabMenuItem(1)
		if got, _ := loadBuddyConfig(sessionDir); got.Proactivity != want {
			t.Fatalf("proactivity = %q, want %q", got.Proactivity, want)
		}
		if a.buddy.Proactivity != want {
			t.Fatalf("live proactivity = %q, want %q", a.buddy.Proactivity, want)
		}
	}

	// Pause/resume toggles Paused, persists, and swaps the menu label.
	items := openMenu()
	if items[2] != "暂停主动联系" {
		t.Fatalf("initial pause label = %q", items[2])
	}
	a.runTabMenuItem(2)
	if got, _ := loadBuddyConfig(sessionDir); !got.Paused {
		t.Fatal("pause not persisted")
	}
	if !a.buddy.Paused || !buddy.buddyPaused || !strings.Contains(a.flash, "已暂停") {
		t.Fatalf("pause state = %+v tabPaused=%v flash=%q", a.buddy, buddy.buddyPaused, a.flash)
	}
	items = openMenu()
	if items[2] != "恢复主动联系" {
		t.Fatalf("paused menu label = %q", items[2])
	}
	a.runTabMenuItem(2)
	if got, _ := loadBuddyConfig(sessionDir); got.Paused {
		t.Fatal("resume not persisted")
	}
	if a.buddy.Paused || buddy.buddyPaused {
		t.Fatal("resume did not clear paused state")
	}

	// Reset assigns a new SessionID, keeps memory, and asks the old tab to exit.
	oldID := a.buddy.SessionID
	openMenu()
	a.runTabMenuItem(3)
	resetCfg, ok := loadBuddyConfig(sessionDir)
	if !ok || resetCfg.SessionID == oldID || !sessionUUID.MatchString(resetCfg.SessionID) {
		t.Fatalf("reset config = %+v (old %q)", resetCfg, oldID)
	}
	if b, err := os.ReadFile(memFile); err != nil || string(b) != "kept" {
		t.Fatalf("reset lost memory: %q %v", b, err)
	}
	if a.buddyResetPending == false || buddy.closeSent.IsZero() {
		t.Fatalf("reset did not request old tab close: pending=%v closeSent=%v", a.buddyResetPending, buddy.closeSent)
	}
	if b, err := os.ReadFile(buddy.channel); err != nil || !strings.HasPrefix(string(b), "close ") {
		t.Fatalf("reset channel payload = %q %v", b, err)
	}

	// Delete shows a second confirmation with keep-memory as the default.
	a2, buddy2, one2, _, sessionDir2, cfg2 := newBuddyTestApp(t)
	dir2 := t.TempDir()
	buddy2.channel = filepath.Join(dir2, "buddy.close")
	mem2 := filepath.Join(buddyMemoryDir(sessionDir2), "memory.md")
	if err := os.WriteFile(mem2, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	a2.openTabMenu(0, 5)
	a2.runTabMenuItem(4)
	if a2.menu == nil || !a2.menu.buddyConfirm || a2.menu.index != 1 {
		t.Fatalf("delete confirmation state = %+v", a2.menu)
	}
	if items := a2.menuItemsFor(a2.menu); !slices.Equal(items, []string{"取消", "保留记忆删除", "彻底清除"}) {
		t.Fatalf("delete confirmation items = %v", items)
	}
	// Cancel leaves everything intact.
	a2.runTabMenuItem(0)
	if a2.menu != nil || !buddy2.closeSent.IsZero() {
		t.Fatal("cancel did not leave Buddy untouched")
	}
	if got, ok := loadBuddyConfig(sessionDir2); !ok || !got.Enabled {
		t.Fatal("cancel changed config")
	}

	// Default confirmation keeps memory and SessionID, only disabling Buddy.
	a2.openTabMenu(0, 5)
	a2.runTabMenuItem(4)
	a2.runTabMenuItem(1)
	disabled, ok := loadBuddyConfig(sessionDir2)
	if !ok || disabled.Enabled || disabled.SessionID != cfg2.SessionID {
		t.Fatalf("soft delete config = %+v ok=%v", disabled, ok)
	}
	if b, err := os.ReadFile(mem2); err != nil || string(b) != "keep" {
		t.Fatalf("soft delete removed memory: %q %v", b, err)
	}
	if a2.buddyEnabled() || a2.buddyTab() != buddy2 || buddy2.closeSent.IsZero() {
		t.Fatalf("soft delete live state enabled=%v closeSent=%v", a2.buddyEnabled(), buddy2.closeSent)
	}
	if !strings.Contains(a2.flash, "保留记忆") {
		t.Fatalf("soft delete notice = %q", a2.flash)
	}
	if b, err := os.ReadFile(buddy2.channel); err != nil || !strings.HasPrefix(string(b), "close ") {
		t.Fatalf("soft delete close payload = %q %v", b, err)
	}
	// Simulate the old Buddy process exiting.
	buddy2.vt = cvt.NewEmulator(80, 24)
	buddy2.modes = map[int]bool{}
	a2.remove(buddy2, nil)
	if len(a2.tabs) != 2 || a2.tabs[0] != one2 || a2.tabs[0].number != 1 || a2.active != one2 {
		t.Fatalf("after Buddy exit tabs=%v active=%v", a2.tabs, a2.active == one2)
	}
	if _, err := os.Stat(buddyConfigPath(sessionDir2)); err != nil {
		t.Fatalf("soft delete removed config file: %v", err)
	}
	if b, err := os.ReadFile(mem2); err != nil || string(b) != "keep" {
		t.Fatalf("soft delete removed memory after exit: %q %v", b, err)
	}
	for _, row := range a2.panelRows() {
		if row.buddy || row.divider {
			t.Fatalf("disabled Buddy still appears in sidebar: %+v", row)
		}
	}

	// Purge removes the whole state directory after the second confirmation.
	a3, buddy3, one3, _, sessionDir3, _ := newBuddyTestApp(t)
	dir3 := t.TempDir()
	buddy3.channel = filepath.Join(dir3, "buddy.close")
	mem3 := filepath.Join(buddyMemoryDir(sessionDir3), "memory.md")
	if err := os.WriteFile(mem3, []byte("gone"), 0600); err != nil {
		t.Fatal(err)
	}
	a3.openTabMenu(0, 5)
	a3.runTabMenuItem(4)
	a3.runTabMenuItem(2)
	if !a3.buddyPurgePending {
		t.Fatal("purge did not wait for the live Buddy process to exit")
	}
	if _, err := os.Stat(buddyStateDirFor(sessionDir3)); err != nil {
		t.Fatalf("purge deleted state dir before process exit: %v", err)
	}
	if b, err := os.ReadFile(mem3); err != nil || string(b) != "gone" {
		t.Fatalf("purge removed memory before process exit: %q %v", b, err)
	}
	if a3.buddyEnabled() || a3.buddy.Enabled || a3.buddyTab() != buddy3 {
		t.Fatal("purge live state wrong before exit")
	}
	if !strings.Contains(a3.flash, "彻底清除") {
		t.Fatalf("purge notice = %q", a3.flash)
	}
	if b, err := os.ReadFile(buddy3.channel); err != nil || !strings.HasPrefix(string(b), "close ") {
		t.Fatalf("purge close payload = %q %v", b, err)
	}
	buddy3.vt = cvt.NewEmulator(80, 24)
	buddy3.modes = map[int]bool{}
	a3.remove(buddy3, nil)
	if a3.buddyPurgePending {
		t.Fatal("pending purge not cleared after exit")
	}
	if _, err := os.Stat(buddyStateDirFor(sessionDir3)); !os.IsNotExist(err) {
		t.Fatalf("purge left state dir after exit: %v", err)
	}
	if _, err := os.Stat(mem3); !os.IsNotExist(err) {
		t.Fatalf("purge left memory after exit: %v", err)
	}
	if len(a3.tabs) != 2 || a3.tabs[0] != one3 || a3.buddyTab() != nil {
		t.Fatalf("purge left Buddy tab: %v", a3.tabs)
	}
	for _, row := range a3.panelRows() {
		if row.buddy || row.divider {
			t.Fatalf("purged Buddy still appears in sidebar: %+v", row)
		}
	}
}

func TestBuddyPurgeWithoutLiveProcessIsImmediate(t *testing.T) {
	buddyTestLocale(t)

	// A dormant cross-window placeholder has no process to wait for.
	a, _, one, _, sessionDir, _ := newBuddyTestApp(t)
	a.tabs[0].dormant = true
	a.deleteBuddy(true)
	if a.buddyPurgePending {
		t.Fatal("dormant purge should not defer")
	}
	if a.buddyTab() != nil || a.tabs[0] != one {
		t.Fatalf("dormant purge left Buddy tab: %v", a.tabs)
	}
	if _, err := os.Stat(buddyStateDirFor(sessionDir)); !os.IsNotExist(err) {
		t.Fatalf("dormant purge left state dir: %v", err)
	}
	if a.buddyEnabled() {
		t.Fatal("dormant purge left Buddy enabled")
	}

	// No Buddy tab at all (only stored config) also purges synchronously.
	a2, _, one2, two2, sessionDir2, _ := newBuddyTestApp(t)
	a2.tabs = []*tab{one2, two2}
	a2.active = one2
	a2.current = 0
	a2.renumberTabs()
	if a2.buddyTab() != nil {
		t.Fatal("unexpected Buddy tab in fixture")
	}
	a2.deleteBuddy(true)
	if a2.buddyPurgePending {
		t.Fatal("no-process purge should not defer")
	}
	if _, err := os.Stat(buddyStateDirFor(sessionDir2)); !os.IsNotExist(err) {
		t.Fatalf("no-process purge left state dir: %v", err)
	}
	if a2.buddyEnabled() {
		t.Fatal("no-process purge left Buddy enabled")
	}
}

func TestBuddyInsertionKeepsOverflowWindowStart(t *testing.T) {
	buddyTestLocale(t)

	wsDir := t.TempDir()
	ws := &workspace{file: filepath.Join(wsDir, "window-1.json")}
	sessionDir := t.TempDir()
	cfg, _, err := enableBuddy(sessionDir, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(wsDir, "window-2.json")
	otherLock, err := lockSlot(other)
	if err != nil {
		t.Fatal(err)
	}
	defer otherLock.Close()
	otherData, _ := json.Marshal(checkpoint{Version: 1, Tabs: []string{}, Buddy: cfg.SessionID})
	if err := os.WriteFile(other, otherData, 0600); err != nil {
		t.Fatal(err)
	}

	build := func(first int) (*app, []*tab) {
		tabs := make([]*tab, 5)
		for i := range tabs {
			tabs[i] = &tab{id: newID(), label: label{name: fmt.Sprintf("t%d", i), number: i + 1}}
		}
		a := &app{
			total: 120, w: 120, h: 24, storage: ws, first: first,
			buddySessionDir: sessionDir, buddyDir: buddyStateDirFor(sessionDir),
			buddy: cfg, buddyLoaded: true, tabs: tabs, active: tabs[3], current: 3,
		}
		return a, tabs
	}

	// Background restore via maybeRestoreBuddy with an overflowed window.
	a, tabs := build(2)
	a.maybeRestoreBuddy()
	if len(a.tabs) != 6 || !a.tabs[0].buddy || !a.tabs[0].dormant || a.tabs[0].id != cfg.SessionID {
		t.Fatalf("restore placeholder tabs = %+v", a.tabs)
	}
	if a.first != 3 {
		t.Fatalf("first after background restore = %d, want 3", a.first)
	}
	if a.current != 4 || a.active != tabs[3] || a.tabs[a.current] != tabs[3] {
		t.Fatalf("active/current after restore = %d %v", a.current, a.active == tabs[3])
	}

	// openBuddyTab(false) uses the same insertion adjustment.
	b, btabs := build(3)
	got := b.openBuddyTab(false)
	if got == nil || !got.buddy || !got.dormant || b.tabs[0] != got {
		t.Fatalf("openBuddyTab placeholder = %+v", got)
	}
	if b.first != 4 || b.current != 4 || b.active != btabs[3] {
		t.Fatalf("openBuddyTab offset first=%d current=%d", b.first, b.current)
	}

	// No overflow window: first stays zero.
	c, _ := build(0)
	c.maybeRestoreBuddy()
	if c.first != 0 {
		t.Fatalf("first at left edge = %d, want 0", c.first)
	}
}

func TestBuddyMultiRowActiveIndicatorExcludesSeparator(t *testing.T) {
	buddyTestLocale(t)
	labels := []label{
		{buddy: true, customName: "Buddy"},
		{name: "主控"},
		{busy: true, name: "后端开发"},
	}
	for _, rows := range []int{2, 3} {
		lines, hits, _ := barLines(labels, 0, 120, 0, tabWidthNormal, rows)
		buddyHit, ok := tabHit(hits, 0)
		if !ok {
			t.Fatalf("rows=%d: missing Buddy hit: %v", rows, hits)
		}
		if buddyHit.from != 0 || buddyHit.to != 8 {
			t.Fatalf("rows=%d: Buddy hit span = %d..%d, want 0..8 (body without separator)", rows, buddyHit.from, buddyHit.to)
		}
		textRow := 0
		if rows == 3 {
			textRow = 1
		}
		text := lines[textRow]
		if got := ansi.Strip(ansi.Cut(text, buddyHit.from, buddyHit.to)); got != " ◇ Buddy" {
			t.Fatalf("rows=%d: Buddy body text = %q", rows, got)
		}
		if got := ansi.Strip(ansi.Cut(text, buddyHit.to, buddyHit.to+2)); got != " │" {
			t.Fatalf("rows=%d: separator text = %q", rows, got)
		}
		if tabAt(hits, buddyHit.to) != ignore || tabAt(hits, buddyHit.to+1) != ignore {
			t.Fatalf("rows=%d: separator columns are clickable: %v", rows, hits)
		}
		if tabAt(hits, buddyHit.to+2) != 1 {
			t.Fatalf("rows=%d: ordinary tab does not start after separator: %v", rows, hits)
		}
		from, to, ok := activeColumns(hits, 0)
		if !ok || from != buddyHit.from || to != buddyHit.to {
			t.Fatalf("rows=%d: activeColumns = %d..%d ok=%v, want %d..%d", rows, from, to, ok, buddyHit.from, buddyHit.to)
		}
		// The bottom rule's accent fill stops at the body and never paints " │".
		bottom := lines[rows-1]
		if got := ansi.Strip(ansi.Cut(bottom, from, to)); !strings.Contains(got, strings.Repeat("━", 8)) {
			t.Fatalf("rows=%d: bottom accent = %q", rows, got)
		}
		if got := ansi.Strip(ansi.Cut(bottom, to, to+2)); got != "──" {
			t.Fatalf("rows=%d: bottom rule under separator = %q, want dim rule", rows, got)
		}
		if strings.Contains(bottom, stateBlue+strings.Repeat("━", 10)) {
			t.Fatalf("rows=%d: bottom accent overflows onto separator: %q", rows, bottom)
		}
		if rows == 3 {
			top := lines[0]
			if !strings.Contains(top, activeBar+strings.Repeat(" ", 8)+reset) {
				t.Fatalf("rows=3: top activeBar padding missing 8-cell fill: %q", top)
			}
			if strings.Contains(top, activeBar+strings.Repeat(" ", 10)+reset) {
				t.Fatalf("rows=3: top activeBar padding overflows onto separator: %q", top)
			}
		}
	}

	// Compact single-slot rendering also keeps separator out of the hit span.
	lines, hits, _ := barLines([]label{{buddy: true, customName: "Buddy"}}, 0, 9, 0, tabWidthCompact, 1)
	buddyHit, ok := tabHit(hits, 0)
	if !ok || buddyHit.from != 0 || buddyHit.to != 4 {
		t.Fatalf("compact Buddy hit = %+v ok=%v hits=%v", buddyHit, ok, hits)
	}
	if tabAt(hits, 4) != ignore || tabAt(hits, 5) != ignore {
		t.Fatalf("compact separator is clickable: %v", hits)
	}
	if tabAt(hits, 6) != addTab {
		t.Fatalf("compact add button does not follow separator: %v", hits)
	}
	if plain := ansi.Strip(lines[0]); !strings.Contains(plain, "│") || ansi.StringWidth(lines[0]) != 9 {
		t.Fatalf("compact Buddy bar = %q width=%d", plain, ansi.StringWidth(lines[0]))
	}
}

func TestBuddyDisabledProjectBehaviorUnchanged(t *testing.T) {
	buddyTestLocale(t)
	dir := t.TempDir()
	one := &tab{id: newID(), label: label{name: "主控"}, channel: filepath.Join(dir, "one.close")}
	two := &tab{id: newID(), label: label{name: "后端开发"}, channel: filepath.Join(dir, "two.close")}
	a := &app{total: 120, w: 120, h: 24, tabs: []*tab{one, two}, active: one, current: 0, controlDir: dir}
	a.renumberTabs()
	if a.buddyEnabled() || a.buddyTab() != nil || len(a.buddyPanelRows()) != 0 {
		t.Fatal("Buddy reported enabled without configuration")
	}
	if env := a.tabExtraEnv(one); len(env) != 0 {
		t.Fatalf("disabled project tab got Buddy env: %v", env)
	}
	labels := []label{a.tabLabel(one), a.tabLabel(two)}
	line, hits, _ := bar(labels, 0, 120, 0)
	plain := ansi.Strip(line)
	if strings.Contains(plain, "◇") || strings.Contains(plain, "│") {
		t.Fatalf("ordinary bar has Buddy decorations: %q", plain)
	}
	if !strings.Contains(plain, "1 · 主控") || !strings.Contains(plain, "2 · 后端开发") {
		t.Fatalf("ordinary numbering changed: %q", plain)
	}
	if _, ok := tabHit(hits, closeBase); !ok {
		t.Fatalf("ordinary tab 1 lost its close target: %v", hits)
	}
	if items := tabMenuItems(one); !slices.Equal(items, []string{"重命名", "固定", "关闭其他标签", "关闭右侧标签", "关闭当前标签"}) {
		t.Fatalf("ordinary menu changed: %v", items)
	}
	if items := tabMenuItems(nil); !slices.Equal(items, []string{"重命名", "固定", "关闭其他标签", "关闭右侧标签", "关闭当前标签"}) {
		t.Fatalf("ordinary menu changed: %v", items)
	}
	a.side = sidebar{open: true, focus: true, width: 36, view: viewAll, history: []historyEntry{
		{ID: one.id, Title: "主控", Modified: 2},
		{ID: two.id, Title: "后端开发", Modified: 1},
	}}
	rows := a.panelRows()
	if len(rows) != 2 {
		t.Fatalf("sidebar rows = %+v", rows)
	}
	for _, r := range rows {
		if r.buddy || r.divider {
			t.Fatalf("ordinary sidebar has Buddy row: %+v", r)
		}
	}
	if counts := ansi.Strip(a.panelCounts()); !strings.Contains(counts, "已打开 2") {
		t.Fatalf("ordinary counts = %q", counts)
	}

	// Ordinary close, pin, and reorder behavior remains available.
	a.requestTabClose(0, true)
	if one.closeSent.IsZero() {
		t.Fatal("ordinary close was blocked")
	}
	if data, err := os.ReadFile(one.channel); err != nil || !strings.HasPrefix(string(data), "close ") {
		t.Fatalf("ordinary close payload = %q %v", data, err)
	}
	a.notice = ""
	a.togglePinTab(0)
	if !one.pinned {
		t.Fatal("ordinary pin was blocked")
	}
	a.togglePinTab(0)
	if one.pinned {
		t.Fatal("ordinary unpin was blocked")
	}
	if !a.moveTabTo(0, 1) || a.tabs[0] != two || a.tabs[1] != one {
		t.Fatalf("ordinary reorder broken: %v", a.tabs)
	}

	// Nothing created a Buddy storage directory in the working/control dir.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != rosterFile && (strings.Contains(e.Name(), "buddy") || strings.Contains(e.Name(), ".json")) {
			t.Fatalf("disabled project created unexpected file %q", e.Name())
		}
	}
}

func TestBuddyHandleRenameAndProactivity(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, _, _, sessionDir, _ := newBuddyTestApp(t)
	a.handleBuddyRequest([]byte(`{"v":1,"action":"rename","name":"小智"}`))
	if a.buddy.Name != "小智" || buddy.customName != "小智" {
		t.Fatalf("rename failed: cfg=%q tab=%q", a.buddy.Name, buddy.customName)
	}
	a.handleBuddyRequest([]byte(`{"v":1,"action":"proactivity","proactivity":"active"}`))
	if a.buddy.Proactivity != buddyProactivityActive {
		t.Fatalf("proactivity = %q, want active", a.buddy.Proactivity)
	}
	disk, ok := loadBuddyConfig(sessionDir)
	if !ok || disk.Name != "小智" || disk.Proactivity != buddyProactivityActive {
		t.Fatalf("persisted config = %+v ok=%v", disk, ok)
	}
}

func TestBuddyCreateSessionOpensNamedBackgroundTab(t *testing.T) {
	buddyTestLocale(t)
	a, _, one, _, _, _ := newBuddyTestApp(t)
	dir := t.TempDir()
	a.storage = &workspace{file: filepath.Join(dir, "window-1.json")}
	a.exe = os.Args[0]
	a.controlDir = dir
	a.config = filepath.Join(dir, "omp-tabs.yml")
	a.folder = "demo"
	a.events = make(chan event, 64)
	a.active, a.current = one, 1
	defer cleanupSpawnedTabs(a)

	id := newID()
	raw := "  Review   PR\u200b  "
	wantName := normalizeTabName(raw)
	if wantName != "Review PR" {
		t.Fatalf("normalizeTabName fixture = %q", wantName)
	}
	req, err := json.Marshal(buddyRequest{Action: "create-session", ID: id, Name: raw, Model: "local-fixture/worker", ReasoningEffort: "max"})
	if err != nil {
		t.Fatal(err)
	}
	a.handleBuddyRequest(req)

	idx := slices.IndexFunc(a.tabs, func(tb *tab) bool { return tb.id == id })
	if idx < 0 {
		t.Fatalf("tab %s not created: tabs=%d notice=%q", id, len(a.tabs), a.notice)
	}
	tb := a.tabs[idx]
	if tb.buddy || tb.dormant {
		t.Fatalf("create-session opened wrong tab kind: buddy=%v dormant=%v", tb.buddy, tb.dormant)
	}
	if tb.customName != wantName {
		t.Fatalf("customName = %q, want %q", tb.customName, wantName)
	}
	if a.active != one || a.current != 1 {
		t.Fatalf("create-session stole focus: active=%v current=%d", a.active == one, a.current)
	}

	saved := loadCheckpoint(a.storage.file)
	if saved.Names[id] != wantName || !slices.Contains(saved.Tabs, id) || saved.Active != one.id {
		t.Fatalf("workspace checkpoint = %+v", saved)
	}
	data, err := os.ReadFile(filepath.Join(dir, rosterFile))
	if err != nil {
		t.Fatalf("read roster: %v", err)
	}
	var doc rosterDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal roster: %v", err)
	}
	entryIdx := slices.IndexFunc(doc.Tabs, func(e rosterEntry) bool { return e.ID == id })
	if entryIdx < 0 {
		t.Fatalf("roster missing %s: %+v", id, doc.Tabs)
	}
	entry := doc.Tabs[entryIdx]
	if entry.Buddy || entry.Name != wantName || entry.Number <= 0 || entry.PID <= 0 {
		t.Fatalf("roster entry = %+v", entry)
	}

	// A duplicate create-session for a live id must not open a second tab.
	before := len(a.tabs)
	dup, _ := json.Marshal(buddyRequest{Action: "create-session", ID: id, Name: "Other", Model: "local-fixture/worker"})
	a.handleBuddyRequest(dup)
	if len(a.tabs) != before || a.active != one || a.current != 1 {
		t.Fatalf("duplicate create-session changed tabs: %d -> %d active=%v current=%d", before, len(a.tabs), a.active == one, a.current)
	}

	// Invalid and empty IDs, missing models and malformed models are rejected
	// with an alert and no new tab or retry.
	for _, bad := range []string{
		`{"action":"create-session","id":"not-a-uuid","name":"Bad","model":"local-fixture/worker"}`,
		`{"action":"create-session","name":"Bad","model":"local-fixture/worker"}`,
		`{"action":"create-session","id":"66666666-6666-4666-8666-666666666666","name":"No model"}`,
		`{"action":"create-session","id":"77777777-7777-4777-8777-777777777777","name":"Bad model","model":"worker"}`,
		`{"action":"create-session","id":"88888888-8888-4888-8888-888888888888","name":"Star","model":"local-fixture/*"}`,
		`{"action":"create-session","id":"99999999-9999-4999-8999-999999999999","name":"Bad effort","model":"local-fixture/worker","reasoning_effort":"turbo"}`,
		`{"action":"create-session","id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","name":"Inherit effort","model":"local-fixture/worker","reasoning_effort":"inherit"}`,
	} {
		a.notice = ""
		a.handleBuddyRequest([]byte(bad))
		if len(a.tabs) != before {
			t.Fatalf("invalid request %s created a tab", bad)
		}
		if a.notice == "" {
			t.Fatalf("invalid request %s did not alert", bad)
		}
	}
}

func TestBuddyPollPanelConsumesConcurrentCreateSessionsAndSharedCommands(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, one, _, _, _ := newBuddyTestApp(t)
	dir := t.TempDir()
	a.storage = &workspace{file: filepath.Join(dir, "window-1.json")}
	a.exe = os.Args[0]
	a.controlDir = dir
	a.config = filepath.Join(dir, "omp-tabs.yml")
	a.folder = "demo"
	a.events = make(chan event, 64)
	a.active, a.current = one, 1
	defer cleanupSpawnedTabs(a)

	buddy.channel = filepath.Join(dir, "1.close")
	ids := []string{newID(), newID()}
	wants := []struct{ name, model, effort string }{
		{"并行甲", "local-fixture/alpha", "low"},
		{"并行乙", "local-fixture/beta", "max"},
	}
	for i, id := range ids {
		raw, err := json.Marshal(buddyRequest{
			Action: "create-session", ID: id, Name: wants[i].name, Model: wants[i].model, ReasoningEffort: wants[i].effort,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(buddy.channel+".buddy."+id, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// The shared slot still carries non-create commands.
	if err := os.WriteFile(buddy.channel+".buddy", []byte(`{"v":1,"action":"rename","name":"小伴"}`), 0600); err != nil {
		t.Fatal(err)
	}

	a.pollPanel()

	if a.buddy.Name != "小伴" || buddy.customName != "小伴" {
		t.Fatalf("rename alongside creates failed: cfg=%q tab=%q", a.buddy.Name, buddy.customName)
	}
	if len(a.tabs) != 5 {
		t.Fatalf("tabs = %d, want 5 (3 existing + 2 new): %+v", len(a.tabs), a.tabs)
	}
	for i, id := range ids {
		idx := slices.IndexFunc(a.tabs, func(tb *tab) bool { return tb != nil && tb.id == id })
		if idx < 0 {
			t.Fatalf("tab %s not created: tabs=%d notice=%q", id, len(a.tabs), a.notice)
		}
		tb := a.tabs[idx]
		if tb.buddy || tb.dormant {
			t.Fatalf("create-session opened wrong tab kind: buddy=%v dormant=%v", tb.buddy, tb.dormant)
		}
		if tb.customName != wants[i].name {
			t.Fatalf("create-session %s customName = %q, want %q", id, tb.customName, wants[i].name)
		}
	}
	if a.active != one || a.current != 1 {
		t.Fatalf("create-session stole focus: active=%v current=%d", a.active == one, a.current)
	}
	for _, path := range []string{buddy.channel + ".buddy", buddy.channel + ".buddy." + ids[0], buddy.channel + ".buddy." + ids[1]} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("request %s was not consumed: %v", path, err)
		}
	}
	saved := loadCheckpoint(a.storage.file)
	for i, id := range ids {
		if !slices.Contains(saved.Tabs, id) || saved.Names[id] != wants[i].name {
			t.Fatalf("checkpoint missing %s %q: %+v", id, wants[i].name, saved)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, rosterFile))
	if err != nil {
		t.Fatalf("read roster: %v", err)
	}
	var doc rosterDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal roster: %v", err)
	}
	for i, id := range ids {
		idx := slices.IndexFunc(doc.Tabs, func(e rosterEntry) bool { return e.ID == id })
		if idx < 0 || doc.Tabs[idx].Name != wants[i].name || doc.Tabs[idx].PID <= 0 {
			t.Fatalf("roster missing concurrent tab %s: %+v", id, doc.Tabs)
		}
	}
}

func TestNormalizeReasoningEffort(t *testing.T) {
	for _, good := range []string{"auto", "off", "minimal", "low", "medium", "high", "xhigh", "max", "persistent"} {
		if got, ok := normalizeReasoningEffort(" " + strings.ToUpper(good) + " "); !ok || got != good {
			t.Fatalf("normalizeReasoningEffort(%q) = %q, %v", good, got, ok)
		}
	}
	if got, ok := normalizeReasoningEffort("  "); !ok || got != "" {
		t.Fatalf("omitted effort = %q, %v", got, ok)
	}
	for _, bad := range []string{"turbo", "inherit", "1", "max high"} {
		if _, ok := normalizeReasoningEffort(bad); ok {
			t.Fatalf("normalizeReasoningEffort(%q) accepted", bad)
		}
	}
}

func TestValidCreateSessionModel(t *testing.T) {
	for _, good := range []string{"local-fixture/worker", "openrouter/z-ai/glm@cerebras", "a/b:c"} {
		if !validCreateSessionModel(good) {
			t.Fatalf("validCreateSessionModel(%q) = false", good)
		}
	}
	for _, bad := range []string{"", " ", "worker", "provider/", "/model", "local-fixture/*", "-local-fixture/worker", "local fixture/worker", "local-fixture/worker extra", "local-fixture/worker@", "local-fixture/worker@a@b", "local-fixture/@pin", "a@b/model"} {
		if validCreateSessionModel(bad) {
			t.Fatalf("validCreateSessionModel(%q) = true", bad)
		}
	}
}

func TestOpenTabInBackground(t *testing.T) {
	buddyTestLocale(t)
	a, _, one, two, _, _ := newBuddyTestApp(t)
	a.storage = &workspace{file: filepath.Join(t.TempDir(), "window-1.json")}
	a.active = one
	a.current = 1

	// Live tab is a no-op and never steals focus.
	if err := a.openTabInBackground(two.id, "", ""); err != nil {
		t.Fatalf("live openTabInBackground: %v", err)
	}
	if a.active != one || a.current != 1 {
		t.Fatalf("live openTabInBackground stole focus: active=%v current=%d", a.active, a.current)
	}

	// Dormant/new tab owned by another window fails cleanly without changing focus.
	otherDir := t.TempDir()
	a.storage.file = filepath.Join(otherDir, "window-1.json")
	otherID := "55555555-5555-4555-8555-555555555555"
	otherFile := filepath.Join(otherDir, "window-2.json")
	lock, err := lockSlot(otherFile)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := os.WriteFile(otherFile, []byte(`{"tabs":["`+otherID+`"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.openTabInBackground(otherID, "", ""); err == nil {
		t.Fatal("expected ownedElsewhere error")
	}
	if a.active != one || a.current != 1 {
		t.Fatalf("error openTabInBackground changed focus: active=%v current=%d", a.active, a.current)
	}

	// Invalid UUID fails cleanly.
	if err := a.openTabInBackground("not-a-uuid", "", ""); err == nil {
		t.Fatal("expected invalid UUID error")
	}
}

func TestBuddyMCPAllowlistPersistenceAndSync(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, _, _, sessionDir, _ := newBuddyTestApp(t)
	buddy.channel = filepath.Join(t.TempDir(), "buddy.close")

	// Default config has no MCP servers allowed.
	loaded, ok := loadBuddyConfig(sessionDir)
	if !ok || loaded.MCPAll || len(loaded.MCPServers) != 0 {
		t.Fatalf("default buddy mcp = %+v ok=%v", loaded, ok)
	}

	// Extension packet enables explicit allowlist, normalizes/sorts it, persists
	// buddy.json, and writes .buddy-mcp for the live Buddy tab.
	a.handleBuddyRequest([]byte(fmt.Sprintf(
		`{"v":1,"action":"mcp","sessionDir":%q,"mcpAll":false,"mcpServers":[" rea ","cairn","cairn",""]}`,
		sessionDir,
	)))
	loaded, ok = loadBuddyConfig(sessionDir)
	if !ok || loaded.MCPAll || !slices.Equal(loaded.MCPServers, []string{"cairn", "rea"}) {
		t.Fatalf("saved allowlist = %+v ok=%v", loaded, ok)
	}
	syncBytes, err := os.ReadFile(buddy.channel + ".buddy-mcp")
	if err != nil {
		t.Fatalf("missing .buddy-mcp sync file: %v", err)
	}
	var syncMsg struct {
		MCPAll     bool     `json:"mcpAll"`
		MCPServers []string `json:"mcpServers"`
	}
	if err := json.Unmarshal(syncBytes, &syncMsg); err != nil {
		t.Fatal(err)
	}
	if syncMsg.MCPAll || !slices.Equal(syncMsg.MCPServers, []string{"cairn", "rea"}) {
		t.Fatalf(".buddy-mcp payload = %+v", syncMsg)
	}

	// Reset and soft-delete/re-enable preserve the Buddy MCP allowlist.
	a.resetBuddy()
	loaded, ok = loadBuddyConfig(sessionDir)
	if !ok || !slices.Equal(loaded.MCPServers, []string{"cairn", "rea"}) {
		t.Fatalf("resetBuddy lost mcpServers: %+v", loaded)
	}
	if _, err := softDeleteBuddy(sessionDir); err != nil {
		t.Fatal(err)
	}
	reenabled, _, err := enableBuddy(sessionDir, 1800000000)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(reenabled.MCPServers, []string{"cairn", "rea"}) {
		t.Fatalf("re-enable lost mcpServers: %+v", reenabled)
	}

	// Switching to mcpAll clears redundant server list and updates .buddy-mcp.
	a.buddy = reenabled
	a.handleBuddyRequest([]byte(fmt.Sprintf(
		`{"v":1,"action":"mcp","sessionDir":%q,"mcpAll":true,"mcpServers":["cairn"]}`,
		sessionDir,
	)))
	loaded, ok = loadBuddyConfig(sessionDir)
	if !ok || !loaded.MCPAll || len(loaded.MCPServers) != 0 {
		t.Fatalf("mcpAll config = %+v ok=%v", loaded, ok)
	}
	syncBytes, err = os.ReadFile(buddy.channel + ".buddy-mcp")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(syncBytes, &syncMsg); err != nil {
		t.Fatal(err)
	}
	if !syncMsg.MCPAll || len(syncMsg.MCPServers) != 0 {
		t.Fatalf(".buddy-mcp all payload = %+v", syncMsg)
	}
}

func TestBuddyActiveCheckpointAndDirectRestore(t *testing.T) {
	buddyTestLocale(t)
	a, buddy, one, two, sessionDir, cfg := newBuddyTestApp(t)
	wsDir := t.TempDir()
	ws := &workspace{file: filepath.Join(wsDir, "window-1.json")}
	a.storage = ws

	// saveLayout(buddy) persists Buddy as Active and caches SessionDir without
	// leaking Buddy into Tabs or Names.
	a.saveLayout(buddy)
	saved := loadCheckpoint(ws.file)
	if saved.Buddy != buddy.id || saved.Active != buddy.id || saved.SessionDir != filepath.Clean(sessionDir) {
		t.Fatalf("buddy checkpoint = %+v, want Buddy=%s Active=%s SessionDir=%s", saved, buddy.id, buddy.id, filepath.Clean(sessionDir))
	}
	if !slices.Equal(saved.Tabs, []string{one.id, two.id}) {
		t.Fatalf("ordinary tabs = %v", saved.Tabs)
	}
	if _, ok := saved.Names[buddy.id]; ok {
		t.Fatal("Buddy leaked into checkpoint names")
	}

	// loadCheckpoint preserves Active == Buddy even when Tabs is empty, and
	// ignores non-absolute SessionDir.
	emptyTabsFile := filepath.Join(wsDir, "window-empty.json")
	raw, _ := json.Marshal(checkpoint{
		Version:    1,
		Tabs:       []string{},
		Active:     buddy.id,
		Buddy:      buddy.id,
		SessionDir: "relative/sessions",
	})
	if err := os.WriteFile(emptyTabsFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	loadedEmpty := loadCheckpoint(emptyTabsFile)
	if loadedEmpty.Active != buddy.id || loadedEmpty.Buddy != buddy.id || loadedEmpty.SessionDir != "" {
		t.Fatalf("empty-tabs checkpoint = %+v", loadedEmpty)
	}

	// Direct restore into Buddy starts ONLY Buddy while keeping ordinary tabs dormant.
	newRestoreApp := func(file string) *app {
		return &app{
			storage:    &workspace{file: file},
			exe:        os.Args[0],
			controlDir: t.TempDir(),
			config:     filepath.Join(t.TempDir(), "omp-tabs.yml"),
			events:     make(chan event, 32),
			w:          80, h: 24, total: 80,
		}
	}
	r1 := newRestoreApp(filepath.Join(wsDir, "restore-1.json"))
	if err := r1.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(r1)
	if r1.serial != 1 || len(r1.tabs) != 3 {
		t.Fatalf("restore started %d processes, tabs=%d", r1.serial, len(r1.tabs))
	}
	if r1.active != r1.tabs[0] || !r1.tabs[0].buddy || r1.tabs[0].dormant || r1.tabs[0].id != cfg.SessionID || !r1.buddyBootstrapped {
		t.Fatalf("restore active Buddy = %+v bootstrapped=%v", r1.tabs[0], r1.buddyBootstrapped)
	}
	if !r1.tabs[1].dormant || r1.tabs[1].process != nil || !r1.tabs[2].dormant || r1.tabs[2].process != nil {
		t.Fatalf("ordinary tabs were not kept dormant: %+v %+v", r1.tabs[1], r1.tabs[2])
	}
	// Subsequent learnBuddySessionDir is a no-op (no duplicate Buddy or extra process).
	r1.learnBuddySessionDir(sessionDir)
	if r1.serial != 1 || len(r1.tabs) != 3 {
		t.Fatalf("learnBuddySessionDir spawned extra tab/process: serial=%d tabs=%d", r1.serial, len(r1.tabs))
	}
	persisted := loadCheckpoint(r1.storage.file)
	if persisted.Active != cfg.SessionID || persisted.Buddy != cfg.SessionID || persisted.SessionDir != filepath.Clean(sessionDir) || !slices.Equal(persisted.Tabs, []string{one.id, two.id}) {
		t.Fatalf("persisted after direct Buddy restore = %+v", persisted)
	}

	// Direct restore with empty ordinary Tabs starts only Buddy (no blank ordinary tab).
	rEmpty := newRestoreApp(filepath.Join(wsDir, "restore-empty.json"))
	if err := rEmpty.restore(checkpoint{
		Version: 1, Tabs: []string{}, Active: cfg.SessionID, Buddy: cfg.SessionID, SessionDir: sessionDir,
	}); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(rEmpty)
	if rEmpty.serial != 1 || len(rEmpty.tabs) != 1 || !rEmpty.tabs[0].buddy || rEmpty.active != rEmpty.tabs[0] {
		t.Fatalf("empty-tabs direct restore: serial=%d tabs=%+v", rEmpty.serial, rEmpty.tabs)
	}

	// Fallback: Buddy owned by another locked window inserts dormant placeholder,
	// starts & selects first ordinary tab, and does not claim Buddy ownership.
	otherFile := filepath.Join(wsDir, "window-2.json")
	otherLock, err := lockSlot(otherFile)
	if err != nil {
		t.Fatal(err)
	}
	defer otherLock.Close()
	otherData, _ := json.Marshal(checkpoint{Version: 1, Tabs: []string{}, Buddy: cfg.SessionID})
	if err := os.WriteFile(otherFile, otherData, 0600); err != nil {
		t.Fatal(err)
	}
	rOwned := newRestoreApp(filepath.Join(wsDir, "window-3.json"))
	if err := rOwned.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(rOwned)
	if len(rOwned.tabs) != 3 || !rOwned.tabs[0].buddy || !rOwned.tabs[0].dormant {
		t.Fatalf("ownedElsewhere tabs = %+v", rOwned.tabs)
	}
	if rOwned.active != rOwned.tabs[1] || rOwned.tabs[1].id != one.id || rOwned.serial != 1 || !rOwned.tabs[2].dormant {
		t.Fatalf("ownedElsewhere active/serial = active:%v serial:%d", rOwned.active.id, rOwned.serial)
	}
	if !strings.Contains(rOwned.notice, "另一个窗口") {
		t.Fatalf("ownedElsewhere notice = %q", rOwned.notice)
	}
	if ownedSaved := loadCheckpoint(rOwned.storage.file); ownedSaved.Buddy != "" || ownedSaved.Active != one.id {
		t.Fatalf("ownedElsewhere checkpoint = %+v", ownedSaved)
	}
	// Owned elsewhere with empty Tabs spawns a fresh ordinary tab.
	rOwnedEmpty := newRestoreApp(filepath.Join(wsDir, "window-4.json"))
	if err := rOwnedEmpty.restore(checkpoint{
		Version: 1, Tabs: []string{}, Active: cfg.SessionID, Buddy: cfg.SessionID, SessionDir: sessionDir,
	}); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(rOwnedEmpty)
	if len(rOwnedEmpty.tabs) != 2 || !rOwnedEmpty.tabs[0].buddy || !rOwnedEmpty.tabs[0].dormant || rOwnedEmpty.active == rOwnedEmpty.tabs[0] || rOwnedEmpty.active.buddy {
		t.Fatalf("ownedElsewhere empty-tabs restore: tabs=%+v active=%+v", rOwnedEmpty.tabs, rOwnedEmpty.active)
	}
	otherLock.Close()

	// Fallback: disabled Buddy in buddy.json falls back to first ordinary tab.
	disabledDir := t.TempDir()
	disabledCfg := cfg
	disabledCfg.Enabled = false
	if err := saveBuddyConfig(disabledDir, disabledCfg); err != nil {
		t.Fatal(err)
	}
	rDisabled := newRestoreApp(filepath.Join(wsDir, "restore-disabled.json"))
	if err := rDisabled.restore(checkpoint{
		Version: 1, Tabs: []string{one.id, two.id}, Active: cfg.SessionID, Buddy: cfg.SessionID, SessionDir: disabledDir,
	}); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(rDisabled)
	if len(rDisabled.tabs) != 2 || rDisabled.buddyTab() != nil || rDisabled.active.id != one.id {
		t.Fatalf("disabled Buddy restore: tabs=%d active=%v", len(rDisabled.tabs), rDisabled.active.id)
	}

	// Fallback: missing SessionDir falls back to first ordinary tab.
	rNoDir := newRestoreApp(filepath.Join(wsDir, "restore-nodir.json"))
	if err := rNoDir.restore(checkpoint{
		Version: 1, Tabs: []string{one.id, two.id}, Active: cfg.SessionID, Buddy: cfg.SessionID,
	}); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(rNoDir)
	if len(rNoDir.tabs) != 2 || rNoDir.buddyTab() != nil || rNoDir.active.id != one.id {
		t.Fatalf("missing SessionDir restore: tabs=%d active=%v", len(rNoDir.tabs), rNoDir.active.id)
	}

	// Ordinary tab active: the cached SessionDir records a deferred Buddy launch
	// during restore and starts it on the first UI tick (background, no focus),
	// so the .tree report is not needed. Only the active ordinary tab spawns
	// synchronously during restore.
	rOrd := newRestoreApp(filepath.Join(wsDir, "restore-ord.json"))
	if err := rOrd.restore(checkpoint{
		Version: 1, Tabs: []string{one.id, two.id}, Active: two.id, Buddy: cfg.SessionID, SessionDir: sessionDir,
	}); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(rOrd)
	if rOrd.active.id != two.id || !rOrd.buddyPending || rOrd.buddyBootstrapped || rOrd.buddySessionDir != filepath.Clean(sessionDir) || rOrd.serial != 1 {
		t.Fatalf("ordinary restore: active=%v pending=%v bootstrapped=%v sessionDir=%q serial=%d", rOrd.active.id, rOrd.buddyPending, rOrd.buddyBootstrapped, rOrd.buddySessionDir, rOrd.serial)
	}
	if len(rOrd.tabs) != 2 || rOrd.buddyTab() != nil {
		t.Fatalf("ordinary restore started Buddy before the first tick: tabs=%+v", rOrd.tabs)
	}
	// The pending deferred launch must not claim Buddy ownership in the
	// checkpoint yet (another window may legitimately take it first).
	if pendingSaved := loadCheckpoint(rOrd.storage.file); pendingSaved.Buddy != "" {
		t.Fatalf("pending cached Buddy claimed ownership: %+v", pendingSaved)
	}
	now := time.Now()
	if rOrd.retryCachedBuddy(now) != true {
		t.Fatalf("deferred cached Buddy did not start: pending=%v failures=%d", rOrd.buddyPending, rOrd.buddyStartFailures)
	}
	if rOrd.active.id != two.id || !rOrd.buddyBootstrapped || rOrd.buddyPending || len(rOrd.tabs) != 3 || !rOrd.tabs[0].buddy || rOrd.tabs[0].dormant || rOrd.serial != 2 {
		t.Fatalf("ordinary restore after tick: active=%v bootstrapped=%v tabs=%+v serial=%d", rOrd.active.id, rOrd.buddyBootstrapped, rOrd.tabs, rOrd.serial)
	}
	if rOrd.tabs[0].id != cfg.SessionID || !rOrd.tabs[0].cachedBuddy {
		t.Fatalf("deferred Buddy tab = %+v", rOrd.tabs[0])
	}
	// The background-started Buddy must be attached when inserted into the
	// tab list: flushTabOutput drops PTY bytes for unattached tabs, so a
	// missing flag leaves Buddy's pane permanently blank.
	buddyTab := rOrd.tabs[0]
	if !buddyTab.attached {
		t.Fatalf("deferred Buddy tab was inserted unattached: %+v", buddyTab)
	}
	rOrd.active = buddyTab
	rOrd.dirty = false
	if err := rOrd.flushTabOutput(buddyTab, []byte("buddy-visible-render"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if !buddyTab.painted || !rOrd.dirty || !strings.Contains(buddyTab.vt.Render(), "buddy-visible-render") {
		t.Fatalf("deferred Buddy output was dropped: painted=%v dirty=%v render=%q", buddyTab.painted, rOrd.dirty, buddyTab.vt.Render())
	}
	rOrd.active = rOrd.tabs[1]
	rOrd.dirty = false
	// learnBuddySessionDir with the same directory stays a no-op for a healthy
	// Buddy.
	rOrd.learnBuddySessionDir(sessionDir)
	if len(rOrd.tabs) != 3 || rOrd.serial != 2 {
		t.Fatalf("same-directory learn spawned tabs=%d serial=%d", len(rOrd.tabs), rOrd.serial)
	}

	// A cached SessionDir whose buddy.json now points at a different session
	// id is stale and must not launch Buddy.
	mismatchDir := t.TempDir()
	mismatchCfg := cfg
	mismatchCfg.SessionID = newID()
	if err := saveBuddyConfig(mismatchDir, mismatchCfg); err != nil {
		t.Fatal(err)
	}
	rMismatch := newRestoreApp(filepath.Join(wsDir, "restore-mismatch.json"))
	if err := rMismatch.restore(checkpoint{
		Version: 1, Tabs: []string{one.id}, Active: one.id, Buddy: cfg.SessionID, SessionDir: mismatchDir,
	}); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(rMismatch)
	if len(rMismatch.tabs) != 1 || rMismatch.buddyTab() != nil || rMismatch.active.id != one.id {
		t.Fatalf("stale cached dir restored buddy: tabs=%+v", rMismatch.tabs)
	}

	// learnBuddySessionDir persists SessionDir via checkpoint() when storage is attached.
	rLearn := &app{
		storage: &workspace{file: filepath.Join(wsDir, "learn.json")},
		tabs:    []*tab{{id: one.id}},
		active:  nil,
	}
	rLearn.active = rLearn.tabs[0]
	rLearn.learnBuddySessionDir(disabledDir)
	if learned := loadCheckpoint(rLearn.storage.file); learned.SessionDir != filepath.Clean(disabledDir) {
		t.Fatalf("learnBuddySessionDir did not persist SessionDir: %+v", learned)
	}

	// Buddy crash while active switches to an ordinary tab and saves it as Active.
	cDir := t.TempDir()
	crashBuddy := &tab{id: cfg.SessionID, vt: cvt.NewEmulator(20, 5), channel: filepath.Join(cDir, "b.close"), label: label{buddy: true}}
	crashOrd := &tab{id: one.id, vt: cvt.NewEmulator(20, 5), channel: filepath.Join(cDir, "1.close")}
	cApp := &app{
		storage:    &workspace{file: filepath.Join(wsDir, "crash.json")},
		exe:        filepath.Join(cDir, "missing-omp"),
		controlDir: cDir, w: 20, h: 5,
		buddySessionDir: sessionDir, buddyDir: buddyStateDirFor(sessionDir),
		buddy: cfg, buddyLoaded: true, buddyBootstrapped: true,
		tabs: []*tab{crashBuddy, crashOrd}, active: crashBuddy, current: 0,
	}
	cApp.exited(crashBuddy, errors.New("exit status 1"))
	if cApp.active != crashOrd {
		t.Fatalf("Buddy crash did not switch to ordinary tab: active=%v", cApp.active)
	}
	if crashSaved := loadCheckpoint(cApp.storage.file); crashSaved.Active != one.id || crashSaved.Buddy != "" {
		t.Fatalf("Buddy crash checkpoint = %+v, want Active=%s Buddy=\"\"", crashSaved, one.id)
	}

	// Buddy crash with no other live tab clears Buddy/Active cleanly.
	soloBuddy := &tab{id: cfg.SessionID, vt: cvt.NewEmulator(20, 5), channel: filepath.Join(cDir, "solo.close"), label: label{buddy: true}}
	soloApp := &app{
		storage:    &workspace{file: filepath.Join(wsDir, "crash-solo.json")},
		exe:        filepath.Join(cDir, "missing-omp"),
		controlDir: cDir, w: 20, h: 5,
		buddySessionDir: sessionDir, buddyDir: buddyStateDirFor(sessionDir),
		buddy: cfg, buddyLoaded: true, buddyBootstrapped: true,
		tabs: []*tab{soloBuddy}, active: soloBuddy, current: 0,
	}
	soloApp.exited(soloBuddy, errors.New("exit status 1"))
	if soloSaved := loadCheckpoint(soloApp.storage.file); soloSaved.Active != "" || soloSaved.Buddy != "" {
		t.Fatalf("solo Buddy crash checkpoint = %+v, want empty Active and Buddy", soloSaved)
	}
}
