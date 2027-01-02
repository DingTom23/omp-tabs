package main

// Project Buddy: a project-scoped, always-present companion session.
// Phase 1 owns the launcher lifecycle, its dedicated tab slot in the top bar
// and sidebar, and the small extension bridge that creates/controls it.
//
// Metadata lives in <sessionDir>/.omp-tabs-buddy/, next to
// <sessionDir>/.omp-tabs-subsessions/ and never in the project Git root.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	buddyStateDir  = ".omp-tabs-buddy"
	buddyConfigSrc = "buddy.json"

	buddyProactivityQuiet    = "quiet"
	buddyProactivityBalanced = "balanced"
	buddyProactivityActive   = "active"
)

type buddyConfig struct {
	Version     int      `json:"version"` // 1
	Enabled     bool     `json:"enabled"`
	SessionID   string   `json:"sessionId"` // fixed UUID, resumes the same OMP conversation
	Name        string   `json:"name"`      // default "Buddy"
	Model       string   `json:"model,omitempty"`
	Effort      string   `json:"effort,omitempty"`
	Proactivity string   `json:"proactivity"` // quiet | balanced | active
	Paused      bool     `json:"paused"`
	Role        string   `json:"role,omitempty"`
	Onboarded   bool     `json:"onboarded"`
	MCPAll      bool     `json:"mcpAll,omitempty"`
	MCPServers  []string `json:"mcpServers,omitempty"`
	CreatedAt   int64    `json:"createdAt"`
}

func buddyStateDirFor(sessionDir string) string {
	return filepath.Join(sessionDir, buddyStateDir)
}

func buddyConfigPath(sessionDir string) string {
	return filepath.Join(buddyStateDirFor(sessionDir), buddyConfigSrc)
}

func buddyMemoryDir(sessionDir string) string {
	return filepath.Join(buddyStateDirFor(sessionDir), "memory")
}

func normalizeBuddyName(s string) string {
	name := normalizeTabName(s)
	if name == "" {
		return "Buddy"
	}
	return name
}

func normalizeBuddyProactivity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case buddyProactivityQuiet:
		return buddyProactivityQuiet
	case buddyProactivityActive:
		return buddyProactivityActive
	default:
		return buddyProactivityBalanced
	}
}

func nextBuddyProactivity(s string) string {
	switch normalizeBuddyProactivity(s) {
	case buddyProactivityQuiet:
		return buddyProactivityBalanced
	case buddyProactivityActive:
		return buddyProactivityQuiet
	default:
		return buddyProactivityActive
	}
}

func buddyProactivityLabel(s string) string {
	switch normalizeBuddyProactivity(s) {
	case buddyProactivityQuiet:
		return local("安静", "quiet")
	case buddyProactivityActive:
		return local("积极", "active")
	default:
		return local("适中", "balanced")
	}
}

func normalizeBuddyMCPServers(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(list))
	out := make([]string, 0, len(list))
	for _, raw := range list {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return out
}

func normalizeBuddyConfig(c buddyConfig) buddyConfig {
	if c.Version != 1 {
		c.Version = 1
	}
	c.Name = normalizeBuddyName(c.Name)
	c.Proactivity = normalizeBuddyProactivity(c.Proactivity)
	if c.MCPAll {
		c.MCPServers = nil
	} else {
		c.MCPServers = normalizeBuddyMCPServers(c.MCPServers)
	}
	if c.CreatedAt <= 0 {
		c.CreatedAt = time.Now().Unix()
	}
	if !sessionUUID.MatchString(c.SessionID) {
		c.SessionID = newID()
	}
	return c
}

func defaultBuddyConfig() buddyConfig {
	return normalizeBuddyConfig(buddyConfig{
		Version:     1,
		Name:        "Buddy",
		Proactivity: buddyProactivityBalanced,
		CreatedAt:   time.Now().Unix(),
	})
}

// loadBuddyConfig reads buddy.json. Missing, corrupt or foreign-version files
// yield (zero, false) without touching disk.
func loadBuddyConfig(sessionDir string) (buddyConfig, bool) {
	if sessionDir == "" {
		return buddyConfig{}, false
	}
	data, err := os.ReadFile(buddyConfigPath(sessionDir))
	if err != nil || len(data) > 1024*1024 {
		return buddyConfig{}, false
	}
	var cfg buddyConfig
	if json.Unmarshal(data, &cfg) != nil || cfg.Version != 1 {
		return buddyConfig{}, false
	}
	return normalizeBuddyConfig(cfg), true
}

// saveBuddyConfig writes buddy.json atomically (tmp -> rename) with 0600.
func saveBuddyConfig(sessionDir string, cfg buddyConfig) error {
	if sessionDir == "" {
		return fmt.Errorf("buddy session directory is missing")
	}
	cfg = normalizeBuddyConfig(cfg)
	dir := buddyStateDirFor(sessionDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := buddyConfigPath(sessionDir) + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	_ = os.Chmod(tmp, 0600)
	var renameErr error
	for range 5 {
		if renameErr = os.Rename(tmp, buddyConfigPath(sessionDir)); renameErr == nil || runtime.GOOS != "windows" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if renameErr != nil {
		_ = os.Remove(tmp)
		return renameErr
	}
	return nil
}

// enableBuddy creates buddy.json on first use, or flips an existing saved
// config back on while keeping its SessionID, name and memory directory.
func enableBuddy(sessionDir string, now int64) (buddyConfig, bool, error) {
	if sessionDir == "" {
		return buddyConfig{}, false, fmt.Errorf("buddy session directory is missing")
	}
	cfg, existed := loadBuddyConfig(sessionDir)
	if !existed {
		cfg = defaultBuddyConfig()
		cfg.CreatedAt = now
	} else if cfg.CreatedAt <= 0 {
		cfg.CreatedAt = now
	}
	cfg.Version = 1
	cfg.Enabled = true
	cfg = normalizeBuddyConfig(cfg)
	if err := os.MkdirAll(buddyMemoryDir(sessionDir), 0700); err != nil {
		return buddyConfig{}, false, err
	}
	if err := saveBuddyConfig(sessionDir, cfg); err != nil {
		return buddyConfig{}, false, err
	}
	return cfg, !existed, nil
}

// softDeleteBuddy disables Buddy while preserving its SessionID and memory/.
func softDeleteBuddy(sessionDir string) (buddyConfig, error) {
	cfg, ok := loadBuddyConfig(sessionDir)
	if !ok {
		return buddyConfig{Version: 1}, nil
	}
	cfg.Enabled = false
	cfg = normalizeBuddyConfig(cfg)
	return cfg, saveBuddyConfig(sessionDir, cfg)
}

// purgeBuddy removes <sessionDir>/.omp-tabs-buddy entirely.
func purgeBuddy(sessionDir string) error {
	if sessionDir == "" {
		return nil
	}
	return os.RemoveAll(buddyStateDirFor(sessionDir))
}

// resetBuddySession assigns a fresh SessionID while preserving memory/.
func resetBuddySession(sessionDir string, cfg buddyConfig) (buddyConfig, error) {
	cfg.SessionID = newID()
	cfg = normalizeBuddyConfig(cfg)
	return cfg, saveBuddyConfig(sessionDir, cfg)
}

func (a *app) buddyEnabled() bool {
	return a.buddyLoaded && a.buddy.Enabled && sessionUUID.MatchString(a.buddy.SessionID)
}

func (a *app) buddyDisplayName() string {
	return normalizeBuddyName(a.buddy.Name)
}

func (a *app) buddyTab() *tab {
	for _, t := range a.tabs {
		if t != nil && t.buddy {
			return t
		}
	}
	return nil
}

func (a *app) buddySessionRoot() string {
	if a.buddySessionDir != "" {
		return a.buddySessionDir
	}
	if a.buddyDir != "" {
		return filepath.Dir(a.buddyDir)
	}
	return ""
}

// tabExtraEnv adds the Buddy-only launch environment. Normal tabs never see it.
func (a *app) tabExtraEnv(t *tab) []string {
	if t == nil || !t.buddy {
		return nil
	}
	dir := a.buddyDir
	if dir == "" {
		if root := a.buddySessionRoot(); root != "" {
			dir = buddyStateDirFor(root)
		}
	}
	if dir == "" {
		return []string{"OMP_TABS_BUDDY=1"}
	}
	return []string{"OMP_TABS_BUDDY=1", "OMP_TABS_BUDDY_DIR=" + dir}
}

func (a *app) renumberTabs() {
	a.invalidateBarLayout()
	n := 0
	for _, t := range a.tabs {
		if t == nil {
			continue
		}
		if t.buddy {
			t.number = 0
			continue
		}
		n++
		t.number = n
	}
	a.writeRoster()
}

// ordinaryTabIndex maps a 0-based ordinary-tab ordinal (Alt+1..9) to its
// actual index in a.tabs, skipping Buddy.
func (a *app) ordinaryTabIndex(ordinal int) int {
	if ordinal < 0 {
		return -1
	}
	n := 0
	for i, t := range a.tabs {
		if t == nil || t.buddy {
			continue
		}
		if n == ordinal {
			return i
		}
		n++
	}
	return -1
}

func (a *app) ordinaryTabCount() int {
	n := 0
	for _, t := range a.tabs {
		if t != nil && !t.buddy {
			n++
		}
	}
	return n
}

func (a *app) newBuddyTab(dormant bool) *tab {
	return &tab{
		id:      a.buddy.SessionID,
		dormant: dormant,
		label: label{
			buddy:       true,
			customName:  a.buddyDisplayName(),
			buddyPaused: a.buddy.Paused,
		},
	}
}

// learnBuddySessionDir binds the launcher to the session directory OMP itself
// reports (via the extension's .tree/.buddy control files). Reading buddy.json
// can then restore the Buddy tab without guessing profile-specific paths.
func (a *app) learnBuddySessionDir(sessionDir string) {
	sessionDir = strings.TrimSpace(sessionDir)
	if sessionDir == "" {
		return
	}
	if abs, err := filepath.Abs(sessionDir); err == nil {
		sessionDir = abs
	}
	sessionDir = filepath.Clean(sessionDir)
	if sessionDir == a.buddySessionDir {
		// A deferred or failed cached launch is retried when the extension
		// confirms the same directory, still honouring its retry backoff; a
		// healthy or user-started Buddy is left alone.
		if a.buddyPending || (a.buddyEnabled() && a.buddyTab() == nil && !a.buddyBootstrapped) {
			a.retryCachedBuddy(time.Now())
		}
		return
	}
	// A Buddy started from the checkpoint's cached SessionDir may now be on
	// a stale directory. Relaunch it from the directory OMP reported; its old
	// process must exit before the new one can take the session.
	var stale *tab
	if t := a.buddyTab(); t != nil && t.cachedBuddy {
		stale = t
		t.cachedBuddy = false
	}
	a.buddySessionDir = sessionDir
	a.buddyDir = buddyStateDirFor(sessionDir)
	a.buddyLoaded = true
	a.buddyBootstrapped = false
	a.buddyPending = false
	a.buddyRetryAt = time.Time{}
	a.buddyStartFailures = 0
	a.buddyResetPending = false
	if cfg, ok := loadBuddyConfig(sessionDir); ok {
		a.buddy = cfg
	} else {
		a.buddy = buddyConfig{Version: 1, Name: "Buddy", Proactivity: buddyProactivityBalanced}
	}
	for _, t := range a.tabs {
		if t != nil && t.buddy {
			t.customName = a.buddyDisplayName()
			t.buddyPaused = a.buddy.Paused
			t.number = 0
			a.invalidateBarLayout()
		}
	}
	if stale != nil {
		a.buddyBootstrapped = true
		a.buddyResetPending = a.buddyEnabled()
		if stale.dormant {
			a.remove(stale, nil)
		} else {
			a.buddyRequestClose(stale)
		}
		a.checkpoint()
		a.writeRoster()
		a.barDirty, a.dirty = true, true
		return
	}
	a.maybeRestoreBuddy()
	a.checkpoint()
	a.writeRoster()
	a.barDirty, a.dirty = true, true
}

// noteBuddyInsertedLeft adjusts the bar's remembered overflow window after a
// Buddy tab is inserted at index 0 without selecting it. Otherwise the visible
// ordinary tabs would shift left by one slot once the bar re-lays out.
func (a *app) noteBuddyInsertedLeft(selectIt bool) {
	if !selectIt && a.first > 0 {
		a.first++
	}
}

// maybeRestoreBuddy runs once per resolved session directory at window start
// (and once again if the directory changes). Cross-window ownership keeps the
// tab visible as a read-only placeholder instead of launching a second process.
func (a *app) maybeRestoreBuddy() {
	if a.buddyBootstrapped || !a.buddyEnabled() {
		return
	}
	if a.buddyTab() != nil {
		a.buddyBootstrapped = true
		return
	}
	if a.storage != nil && a.storage.ownedElsewhere(a.buddy.SessionID) {
		a.buddyBootstrapped = true
		t := a.newBuddyTab(true)
		a.noteBuddyInsertedLeft(false)
		t.attached = true
		a.tabs = slices.Insert(a.tabs, 0, t)
		if a.active != nil {
			if idx := slices.Index(a.tabs, a.active); idx >= 0 {
				a.current = idx
			}
		}
		a.renumberTabs()
		a.clearBarHits()
		a.syncPanelCursor()
		a.barDirty, a.dirty = true, true
		a.alert(local("Buddy 已在另一个窗口打开", "Buddy is open in another window"))
		return
	}
	// Only a successful start counts as bootstrapped; a failed restore launch
	// stays eligible for retry (tick, .tree report or /buddy) instead of being
	// silently dropped for the rest of the window's life.
	t := a.openBuddyTab(false)
	if t != nil && !t.dormant {
		a.buddyBootstrapped = true
		return
	}
	if t == nil && a.buddyTab() == nil {
		a.buddyStartFailures++
		delay := prewarmRetryBase << min(a.buddyStartFailures-1, 3)
		if delay > prewarmRetryLimit {
			delay = prewarmRetryLimit
		}
		a.buddyRetryAt = time.Now().Add(delay)
	}
}

// retryCachedBuddy launches the Buddy deferred by workspace restore and
// retries a failed background start with 1s, 2s, 4s … 8s backoff. On success
// it returns true and clears the retry state.
func (a *app) retryCachedBuddy(now time.Time) bool {
	if a.buddyBootstrapped || !a.buddyEnabled() {
		return false
	}
	if !a.buddyPending && a.buddyStartFailures == 0 {
		return false
	}
	if a.buddyTab() != nil {
		a.buddyPending = false
		a.buddyRetryAt = time.Time{}
		a.buddyBootstrapped = true
		return false
	}
	if !a.buddyRetryAt.IsZero() && now.Before(a.buddyRetryAt) {
		return false
	}
	if a.storage != nil && a.storage.ownedElsewhere(a.buddy.SessionID) {
		// Keep the read-only placeholder semantics: another live window owns
		// this Buddy, so this one shows it dormant and does not claim it.
		a.buddyPending = false
		a.buddyRetryAt = time.Time{}
		a.buddyStartFailures = 0
		a.openBuddyTab(false)
		return false
	}
	b := a.newBuddyTab(false)
	b.cachedBuddy = true
	if err := a.startTab(b); err != nil {
		a.buddyPending = false
		a.buddyStartFailures++
		delay := prewarmRetryBase << min(a.buddyStartFailures-1, 3)
		if delay > prewarmRetryLimit {
			delay = prewarmRetryLimit
		}
		a.buddyRetryAt = now.Add(delay)
		return false
	}
	b.attached = true
	a.noteBuddyInsertedLeft(false)
	a.tabs = slices.Insert(a.tabs, 0, b)
	if a.active != nil {
		if idx := slices.Index(a.tabs, a.active); idx >= 0 {
			a.current = idx
		}
	}
	a.renumberTabs()
	a.clearBarHits()
	a.syncPanelCursor()
	a.buddyPending = false
	a.buddyRetryAt = time.Time{}
	a.buddyStartFailures = 0
	a.buddyBootstrapped = true
	a.barDirty, a.dirty = true, true
	a.checkpoint()
	return true
}

// openBuddyTab ensures the enabled Buddy has a tab and starts/selects it.
// When selectIt is false (window restore), the current active tab is kept.
func (a *app) openBuddyTab(selectIt bool) *tab {
	if !a.buddyEnabled() {
		return nil
	}
	if t := a.buddyTab(); t != nil {
		if selectIt {
			if idx := slices.Index(a.tabs, t); idx >= 0 {
				a.selectTab(idx)
			}
		}
		return t
	}
	if a.storage != nil && a.storage.ownedElsewhere(a.buddy.SessionID) {
		t := a.newBuddyTab(true)
		a.noteBuddyInsertedLeft(selectIt)
		t.attached = true
		a.tabs = slices.Insert(a.tabs, 0, t)
		if a.active != nil {
			if idx := slices.Index(a.tabs, a.active); idx >= 0 {
				a.current = idx
			}
		}
		a.renumberTabs()
		a.clearBarHits()
		a.syncPanelCursor()
		a.barDirty, a.dirty = true, true
		a.alert(local("会话已在另一个窗口打开", "Session open in another window"))
		return t
	}
	t := a.newBuddyTab(false)
	if err := a.startTab(t); err != nil {
		a.alert(err.Error())
		return nil
	}
	a.buddyStartFailures = 0
	a.buddyRetryAt = time.Time{}
	a.noteBuddyInsertedLeft(selectIt)
	t.attached = true
	a.tabs = slices.Insert(a.tabs, 0, t)
	if selectIt {
		a.selectTab(0)
		return t
	}
	if a.active != nil {
		if idx := slices.Index(a.tabs, a.active); idx >= 0 {
			a.current = idx
		}
	}
	a.renumberTabs()
	a.hits = nil
	a.syncPanelCursor()
	a.barDirty, a.dirty = true, true
	a.checkpoint()
	return t
}

// activateBuddy is the /buddy and sidebar entry point: create on first use,
// otherwise switch straight into the existing Buddy tab.
func (a *app) activateBuddy() {
	if a.buddyPurgePending {
		a.alert(local("Buddy 正在退出，请稍后再试", "Buddy is still exiting. Try again shortly."))
		return
	}
	root := a.buddySessionRoot()
	if root == "" {
		a.alert(local("尚未找到 OMP 会话目录", "OMP session directory is not ready yet"))
		return
	}
	if a.buddyDir == "" {
		a.buddyDir = buddyStateDirFor(root)
	}
	if !a.buddyLoaded || !a.buddy.Enabled || !sessionUUID.MatchString(a.buddy.SessionID) {
		cfg, _, err := enableBuddy(root, time.Now().Unix())
		if err != nil {
			a.alert(err.Error())
			return
		}
		a.buddy = cfg
		a.buddyLoaded = true
		a.buddyBootstrapped = true
	}
	a.openBuddyTab(true)
}

// preserveBuddyOnboarded keeps the extension-written onboarding bit when the
// launcher saves menu settings from an older in-memory copy of buddy.json.
func (a *app) preserveBuddyOnboarded(root string) {
	if disk, ok := loadBuddyConfig(root); ok && disk.Onboarded {
		a.buddy.Onboarded = true
	}
}

// saveBuddy persists the live config and updates Buddy tab labels.
func (a *app) saveBuddy() bool {
	root := a.buddySessionRoot()
	if root == "" {
		return false
	}
	a.preserveBuddyOnboarded(root)
	if err := saveBuddyConfig(root, a.buddy); err != nil {
		a.alert(local("无法保存 Buddy 设置：", "Could not save Buddy settings: ") + err.Error())
		return false
	}
	for _, t := range a.tabs {
		if t != nil && t.buddy {
			t.customName = a.buddyDisplayName()
			t.buddyPaused = a.buddy.Paused
		}
	}
	a.writeRoster()
	a.barDirty, a.dirty = true, true
	return true
}

func (a *app) cycleBuddyProactivity() {
	if !a.buddyEnabled() {
		return
	}
	a.buddy.Proactivity = nextBuddyProactivity(a.buddy.Proactivity)
	if a.saveBuddy() {
		a.flashNotice(local("主动程度：", "Proactivity: ")+buddyProactivityLabel(a.buddy.Proactivity), accent)
	}
}

func (a *app) toggleBuddyPaused() {
	if !a.buddyEnabled() {
		return
	}
	a.buddy.Paused = !a.buddy.Paused
	if a.saveBuddy() {
		if a.buddy.Paused {
			a.flashNotice(local("已暂停主动联系", "Buddy outreach paused"), accent)
		} else {
			a.flashNotice(local("已恢复主动联系", "Buddy outreach resumed"), accent)
		}
	}
}

// buddyRequestClose asks OMP to shut a Buddy tab down without the user-facing
// pinned/close guards. checkClose auto-confirms when OMP reports work or a draft.
func (a *app) buddyRequestClose(t *tab) {
	if t == nil {
		return
	}
	if t.dormant {
		a.remove(t, nil)
		return
	}
	if a.isRetiring(t) {
		return
	}
	now := time.Now()
	asked := false
	if t.channel != "" {
		if err := os.WriteFile(t.channel, fmt.Appendf(nil, "close %d", now.UnixMilli()), 0600); err == nil {
			asked = true
		}
	}
	t.closeSent = now
	t.closeHint = ""
	a.invalidateBarLayout()
	a.barDirty = true
	if t.process == nil {
		// No live process in this window: drop the tab only when it could
		// not be asked to close.
		if !asked {
			a.remove(t, nil)
		}
		return
	}
	if !asked {
		// A dead or missing channel cannot be asked politely; the tracked
		// retirement force-stops the live process before releasing its claim.
		t.closeHint = local("正在关闭…", "Closing…")
		a.invalidateBarLayout()
	}
	a.retireTrackedTab(t, asked)
}

func (a *app) resetBuddy() {
	if !a.buddyEnabled() {
		return
	}
	root := a.buddySessionRoot()
	a.preserveBuddyOnboarded(root)
	cfg, err := resetBuddySession(root, a.buddy)
	if err != nil {
		a.alert(local("无法重置 Buddy 对话：", "Could not reset Buddy: ") + err.Error())
		return
	}
	a.buddy = cfg
	a.buddyResetPending = true
	if t := a.buddyTab(); t != nil {
		a.buddyRequestClose(t)
		a.removeStaleSerialFiles()
		return
	}
	a.buddyResetPending = false
	a.openBuddyTab(true)
}

// finishBuddyPurge removes the state directory once its owning Buddy process
// has exited, so a closing process cannot race the delete by flushing memory or
// state files (or recreating the directory on Windows).
func (a *app) finishBuddyPurge() {
	if !a.buddyPurgePending {
		return
	}
	a.buddyPurgePending = false
	if err := purgeBuddy(a.buddySessionRoot()); err != nil {
		a.alert(local("无法清除 Buddy 数据：", "Could not purge Buddy data: ") + err.Error())
	}
}

func (a *app) deleteBuddy(purge bool) {
	root := a.buddySessionRoot()
	if root == "" {
		return
	}
	if purge {
		t := a.buddyTab()
		if t != nil && t.dormant {
			// A dormant placeholder owns no process; remove it synchronously
			// and delete the directory right away.
			a.buddyRequestClose(t)
			a.removeStaleSerialFiles()
			t = nil
		}
		if t != nil {
			// Keep the directory until the live Buddy process exits in remove().
			// It may still flush state.json or memory/*.md while shutting down.
			a.buddyPurgePending = true
			a.buddy = buddyConfig{Version: 1, Name: "Buddy", Proactivity: buddyProactivityBalanced}
			a.buddyLoaded = true
			a.buddyBootstrapped = true
			a.buddyRequestClose(t)
		} else {
			if err := purgeBuddy(root); err != nil {
				a.alert(local("无法清除 Buddy 数据：", "Could not purge Buddy data: ") + err.Error())
				return
			}
			a.buddy = buddyConfig{Version: 1, Name: "Buddy", Proactivity: buddyProactivityBalanced}
			a.buddyLoaded = true
			a.buddyBootstrapped = true
		}
	} else {
		cfg, err := softDeleteBuddy(root)
		if err != nil {
			a.alert(local("无法删除 Buddy：", "Could not delete Buddy: ") + err.Error())
			return
		}
		a.buddy = cfg
		a.buddyLoaded = true
		a.buddyBootstrapped = true
		if t := a.buddyTab(); t != nil {
			a.buddyRequestClose(t)
		}
	}
	if a.buddyReturn != nil && a.buddyReturn.buddy {
		a.buddyReturn = nil
	}
	a.checkpoint()
	a.clearBarHits()
	a.barDirty, a.dirty = true, true
	if purge {
		a.flashNotice(local("已彻底清除 Buddy", "Buddy purged"), accent)
	} else {
		a.flashNotice(local("已删除 Buddy（保留记忆）", "Buddy deleted (memory kept)"), accent)
	}
}

func (a *app) notifyBuddyMCP() {
	t := a.buddyTab()
	if t == nil || t.dormant || t.channel == "" {
		return
	}
	servers := a.buddy.MCPServers
	if servers == nil {
		servers = []string{}
	}
	data, err := json.Marshal(struct {
		MCPAll     bool     `json:"mcpAll"`
		MCPServers []string `json:"mcpServers"`
	}{
		MCPAll:     a.buddy.MCPAll,
		MCPServers: servers,
	})
	if err != nil {
		return
	}
	path := t.channel + ".buddy-mcp"
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, path)
	}
}

func (a *app) updateBuddyMCP(mcpAll bool, servers []string) {
	root := a.buddySessionRoot()
	if root == "" {
		return
	}
	if !a.buddyLoaded {
		if disk, ok := loadBuddyConfig(root); ok {
			a.buddy = disk
		} else {
			a.buddy = defaultBuddyConfig()
		}
		a.buddyLoaded = true
	}
	a.preserveBuddyOnboarded(root)
	a.buddy.MCPAll = mcpAll
	if mcpAll {
		a.buddy.MCPServers = nil
	} else {
		a.buddy.MCPServers = normalizeBuddyMCPServers(servers)
	}
	a.buddy = normalizeBuddyConfig(a.buddy)
	disk, ok := loadBuddyConfig(root)
	if !ok || disk.MCPAll != a.buddy.MCPAll || !slices.Equal(disk.MCPServers, a.buddy.MCPServers) ||
		disk.Enabled != a.buddy.Enabled || disk.Name != a.buddy.Name ||
		disk.Proactivity != a.buddy.Proactivity || disk.Paused != a.buddy.Paused ||
		disk.Onboarded != a.buddy.Onboarded || disk.SessionID != a.buddy.SessionID {
		if err := saveBuddyConfig(root, a.buddy); err != nil {
			a.alert(local("无法保存 Buddy 设置：", "Could not save Buddy settings: ") + err.Error())
			return
		}
	}
	a.notifyBuddyMCP()
}

type buddyRequest struct {
	V               int      `json:"v,omitempty"`
	Action          string   `json:"action"`
	Purge           bool     `json:"purge,omitempty"`
	SessionDir      string   `json:"sessionDir,omitempty"`
	Name            string   `json:"name,omitempty"`
	Proactivity     string   `json:"proactivity,omitempty"`
	ID              string   `json:"id,omitempty"`
	Model           string   `json:"model,omitempty"`
	ReasoningEffort string   `json:"reasoning_effort,omitempty"`
	MCPAll          bool     `json:"mcpAll,omitempty"`
	MCPServers      []string `json:"mcpServers,omitempty"`
}

var createSessionEfforts = map[string]bool{
	"auto": true, "off": true, "minimal": true, "low": true, "medium": true,
	"high": true, "xhigh": true, "max": true, "persistent": true,
}

// normalizeReasoningEffort accepts the same thinking levels as OMP's
// --thinking flag. Empty means "omit the flag and keep OMP's default".
func normalizeReasoningEffort(raw string) (string, bool) {
	effort := strings.ToLower(strings.TrimSpace(raw))
	if effort == "" {
		return "", true
	}
	if !createSessionEfforts[effort] {
		return "", false
	}
	return effort, true
}

// validCreateSessionModel requires an exact provider/model-id selector. It
// mirrors the extension-side validation so an invalid or missing model never
// reaches tab creation, while leaving actual model resolution to OMP.
func validCreateSessionModel(model string) bool {
	if model == "" || len(model) > 200 || model != strings.TrimSpace(model) || strings.HasPrefix(model, "-") {
		return false
	}
	for _, r := range model {
		if r == '*' || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	slash := strings.IndexByte(model, '/')
	if slash <= 0 || slash == len(model)-1 || strings.Contains(model[:slash], "@") {
		return false
	}
	rest := model[slash+1:]
	if at := strings.LastIndexByte(rest, '@'); at >= 0 && (at == 0 || at == len(rest)-1 || strings.Contains(rest[:at], "@")) {
		return false
	}
	return true
}

// handleBuddyRequest consumes channel + ".buddy" written by the extension.
func (a *app) handleBuddyRequest(data []byte) {
	raw := strings.TrimSpace(string(data))
	if raw == "" {
		return
	}
	var req buddyRequest
	if strings.HasPrefix(raw, "{") {
		if json.Unmarshal([]byte(raw), &req) != nil {
			return
		}
	} else {
		req.Action = raw
	}
	if req.SessionDir != "" {
		a.learnBuddySessionDir(req.SessionDir)
	}
	action := strings.ToLower(strings.Join(strings.Fields(req.Action), " "))
	if strings.HasPrefix(action, "delete") && strings.Contains(action, "--purge") {
		req.Purge = true
	}
	switch action {
	case "open", "create":
		a.activateBuddy()
	case "create-session":
		id := strings.TrimSpace(req.ID)
		if !sessionUUID.MatchString(id) {
			a.alert(local("无法创建会话：无效的会话 ID", "Could not create session: invalid session ID"))
			return
		}
		model := strings.TrimSpace(req.Model)
		if model == "" {
			a.alert(local("无法创建会话：缺少精确的 provider/model-id 模型选择器（model 必填），未创建标签", "Could not create session: an exact provider/model-id model selector is required (model is required); no tab was created"))
			return
		}
		if !validCreateSessionModel(model) {
			a.alert(fmt.Sprintf(local("无法创建会话：模型 %q 不是精确的 provider/model-id 格式，未创建标签", "Could not create session: model %q is not an exact provider/model-id selector; no tab was created"), model))
			return
		}
		effort, ok := normalizeReasoningEffort(req.ReasoningEffort)
		if !ok {
			a.alert(fmt.Sprintf(local("无法创建会话：思考强度 %q 无效（可选值：auto、off、minimal、low、medium、high、xhigh、max、persistent），未创建标签", "Could not create session: reasoning_effort %q is invalid (valid: auto, off, minimal, low, medium, high, xhigh, max, persistent); no tab was created"), req.ReasoningEffort))
			return
		}
		if err := a.openTabInBackground(id, model, effort); err != nil {
			a.alert(err.Error())
			return
		}
		if name := normalizeTabName(req.Name); name != "" {
			if i := slices.IndexFunc(a.tabs, func(t *tab) bool { return t != nil && t.id == id }); i >= 0 {
				a.tabs[i].customName = name
			}
		}
		a.checkpoint()
		a.writeRoster()
	case "pause":
		if a.buddyEnabled() && !a.buddy.Paused {
			a.toggleBuddyPaused()
		}
	case "resume":
		if a.buddyEnabled() && a.buddy.Paused {
			a.toggleBuddyPaused()
		}
	case "rename":
		if a.buddyEnabled() {
			a.buddy.Name = normalizeBuddyName(req.Name)
			if a.saveBuddy() {
				a.flashNotice(local("已重命名：", "Renamed: ")+a.buddy.Name, accent)
			}
		}
	case "proactivity":
		if a.buddyEnabled() {
			a.buddy.Proactivity = normalizeBuddyProactivity(req.Proactivity)
			if a.saveBuddy() {
				a.flashNotice(local("主动程度：", "Proactivity: ")+buddyProactivityLabel(a.buddy.Proactivity), accent)
			}
		}
	case "mcp":
		a.updateBuddyMCP(req.MCPAll, req.MCPServers)
	case "reset":
		a.resetBuddy()
	case "delete", "remove", "soft-delete":
		a.deleteBuddy(req.Purge)
	case "delete --purge", "purge", "delete purge":
		a.deleteBuddy(true)
	case "status":
		// The extension shows the status summary; nothing to change here.
	}
}
