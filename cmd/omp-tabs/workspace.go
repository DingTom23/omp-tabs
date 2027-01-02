package main

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Per-directory checkpoints hold no conversation, command, title or draft.
// The lock handle belongs to the launcher and dies with it, including on
// terminal close, when no final callback or graceful shutdown is guaranteed.
type checkpoint struct {
	Version int               `json:"version"`
	Tabs    []string          `json:"tabs"`
	Active  string            `json:"active"`
	Sidebar bool              `json:"sidebar"`
	Pinned  []string          `json:"pinned,omitempty"`
	Names   map[string]string `json:"names,omitempty"`
	// Buddy records the project Buddy session owned by this window so another
	// window can detect cross-window ownership without storing Buddy as an
	// ordinary tab.
	Buddy string `json:"buddy,omitempty"`
	// SessionDir caches the OMP session directory learned from the extension
	// so the next launch can load buddy.json (and restore directly into Buddy
	// when Buddy was last active) without first cold-starting an ordinary tab.
	SessionDir string `json:"sessionDir,omitempty"`
}
type workspace struct {
	file       string
	lock       *os.File
	last       string
	status     map[string]sessionOwner
	nextStatus time.Time
}

var sessionUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func workspaceDir(cwd string) (string, error) {
	base, err := stateHome()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(base) {
		return "", fmt.Errorf("invalid local storage path")
	}
	profile := os.Getenv("PI_CODING_AGENT_DIR")
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	key := workspaceKey(filepath.Clean(cwd) + "\x00" + profile + "\x00" + os.Getenv("OMP_PROFILE") + "\x00" + os.Getenv("PI_PROFILE"))
	return filepath.Join(base, "omp-tabs", "workspaces", fmt.Sprintf("%x", sha256.Sum256([]byte(key)))), nil
}
func loadCheckpoint(file string) checkpoint {
	data, err := os.ReadFile(file)
	var saved checkpoint
	if err != nil || len(data) > 1024*1024 || json.Unmarshal(data, &saved) != nil || saved.Version != 1 {
		return checkpoint{}
	}
	seen := make(map[string]bool)
	valid := make([]string, 0, len(saved.Tabs))
	for _, id := range saved.Tabs {
		if sessionUUID.MatchString(id) && !seen[id] {
			valid = append(valid, id)
			seen[id] = true
		}
	}
	saved.Tabs = valid
	if len(saved.Pinned) > 0 {
		pinned := make([]string, 0, len(saved.Pinned))
		pinnedSeen := make(map[string]bool)
		for _, id := range saved.Pinned {
			if seen[id] && !pinnedSeen[id] {
				pinned = append(pinned, id)
				pinnedSeen[id] = true
			}
		}
		if len(pinned) == 0 {
			pinned = nil
		}
		saved.Pinned = pinned
	}
	if len(saved.Names) > 0 {
		names := make(map[string]string)
		for id, name := range saved.Names {
			if !seen[id] {
				continue
			}
			if name = normalizeTabName(name); name != "" {
				names[id] = name
			}
		}
		if len(names) == 0 {
			names = nil
		}
		saved.Names = names
	}
	if !sessionUUID.MatchString(saved.Buddy) {
		saved.Buddy = ""
	}
	activeIsBuddy := saved.Buddy != "" && saved.Active == saved.Buddy
	if !seen[saved.Active] && !activeIsBuddy {
		if len(valid) > 0 {
			saved.Active = valid[0]
		} else {
			saved.Active = ""
		}
	}
	if dir := strings.TrimSpace(saved.SessionDir); dir != "" && filepath.IsAbs(dir) {
		saved.SessionDir = filepath.Clean(dir)
	} else {
		saved.SessionDir = ""
	}
	return saved
}
func lockSlot(file string) (*os.File, error) {
	f, err := os.OpenFile(file+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = lockFile(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func isWindowSlot(name string) bool {
	return strings.HasPrefix(name, "window-") && strings.HasSuffix(name, ".json")
}
func openWorkspace(cwd string) (*workspace, checkpoint, error) {
	dir, err := workspaceDir(cwd)
	if err != nil {
		return nil, checkpoint{}, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, checkpoint{}, err
	}
	// Reopen the most recently used available window first.
	type slot struct {
		file string
		when time.Time
	}
	var slots []slot
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, checkpoint{}, err
	}
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 || !isWindowSlot(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		slots = append(slots, slot{filepath.Join(dir, e.Name()), info.ModTime()})
	}
	slices.SortFunc(slots, func(a, b slot) int { return b.when.Compare(a.when) })
	for _, s := range slots {
		lock, e := lockSlot(s.file)
		if lockBusyErr(e) {
			continue
		}
		if e != nil {
			return nil, checkpoint{}, e
		}
		return &workspace{file: s.file, lock: lock}, loadCheckpoint(s.file), nil
	}
	// Two simultaneous first launches must also acquire distinct slots.
	for i := 1; ; i++ {
		file := filepath.Join(dir, fmt.Sprintf("window-%d.json", i))
		lock, e := lockSlot(file)
		if lockBusyErr(e) {
			continue
		}
		if e != nil {
			return nil, checkpoint{}, e
		}
		return &workspace{file: file, lock: lock}, loadCheckpoint(file), nil
	}
}
func (w *workspace) close() {
	if w != nil && w.lock != nil {
		_ = os.Remove(w.file + ".presence")
		_ = os.Remove(w.file + ".jump")
		w.lock.Close()
		w.lock = nil
	}
}
func (w *workspace) save(s checkpoint) error {
	data, err := json.Marshal(s)
	if err != nil || string(data) == w.last {
		return err
	}
	tmp := w.file + ".tmp"
	if err = os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	// Windows refuses to replace a file another window is reading for a
	// moment (ownedElsewhere), so try again briefly.
	for range 5 {
		if err = os.Rename(tmp, w.file); err == nil || runtime.GOOS != "windows" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	w.last = string(data)
	return nil
}

// lockBusyErr reports whether err is the OS refusing a non-blocking lock
// because another process holds it, rather than an I/O or permission error.
func lockBusyErr(err error) bool { return err != nil && (err == lockBusy || errors.Is(err, lockBusy)) }

// ownerElsewhere reports whether another live window lists id. A busy lock
// means that window is alive; other lock errors are returned as I/O errors so
// callers do not misreport them as cross-window ownership.
func (w *workspace) ownerElsewhere(id string) (bool, error) {
	if w == nil {
		return false, nil
	}
	dir := filepath.Dir(w.file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		file := filepath.Join(dir, entry.Name())
		if file == w.file || !isWindowSlot(entry.Name()) || entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		saved := loadCheckpoint(file)
		if saved.Buddy != id && !slices.Contains(saved.Tabs, id) {
			continue
		}
		f, err := lockSlot(file)
		if err == nil {
			f.Close()
			continue
		}
		if lockBusyErr(err) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// ownedElsewhere keeps the boolean convenience for callers that only need to
// avoid stealing a live tab. An I/O error is not treated as ownership.
func (w *workspace) ownedElsewhere(id string) bool {
	owned, err := w.ownerElsewhere(id)
	return err == nil && owned
}

// Serialize simultaneous opens of a free session. Checkpoints alone have
// a gap between the last ownership check and a new process starting.
func (w *workspace) claim(id string) (*os.File, error) {
	if w == nil || w.lock == nil {
		return nil, nil
	}
	if !sessionUUID.MatchString(id) {
		return nil, fmt.Errorf("invalid session id")
	}
	return lockSlot(filepath.Join(filepath.Dir(w.file), "session-"+id))
}
func (a *app) checkpoint() {
	a.saveLayout(a.active)
	a.writeRoster()
}

// saveLayout saves the tabs with active as the one to start next time.
func (a *app) saveLayout(active *tab) {
	if a.storage == nil || a.booting {
		return
	}
	a.checkpointDue = time.Time{}
	s := checkpoint{Version: 1, Sidebar: a.side.open, Tabs: []string{}}
	if root := strings.TrimSpace(a.buddySessionRoot()); root != "" && filepath.IsAbs(root) {
		s.SessionDir = filepath.Clean(root)
	}
	if a.buddyLoaded && a.buddy.Enabled && sessionUUID.MatchString(a.buddy.SessionID) && !a.buddyPending {
		// A dormant placeholder belongs to another live window and a pending
		// cached launch has not started yet; this window only claims Buddy
		// ownership once it actually runs the process (or before any failed
		// background start left it unowned).
		if t := a.buddyTab(); t == nil {
			if a.buddyStartFailures == 0 {
				s.Buddy = a.buddy.SessionID
			}
		} else if !t.dormant {
			s.Buddy = a.buddy.SessionID
		}
	}
	if active != nil && active.buddy && !active.dormant && s.Buddy != "" && active.id == s.Buddy {
		s.Active = s.Buddy
	}
	names := map[string]string{}
	for _, t := range a.tabs {
		if t.buddy || !sessionUUID.MatchString(t.id) {
			continue
		}
		s.Tabs = append(s.Tabs, t.id)
		if t.pinned {
			s.Pinned = append(s.Pinned, t.id)
		}
		if t.customName != "" {
			names[t.id] = t.customName
		}
		if t == active {
			s.Active = t.id
		}
	}
	if len(names) > 0 {
		s.Names = names
	}
	if err := a.storage.save(s); err != nil {
		a.alert(local("会话布局暂时无法保存", "Could not save tab layout"))
	}
}

func (a *app) restore(saved checkpoint) (err error) {
	a.booting = true
	defer func() {
		a.booting = false
		// Reconcile any roster left by an earlier crash before publishing
		// this window's restored tabs.
		a.reconcileStaleRoster()
		// On a total failure leave the original checkpoint untouched so its
		// Active and layout can be retried once the lock or error clears.
		if err == nil {
			a.checkpoint()
		}
		a.writeRoster()
	}()
	pinned := make(map[string]bool, len(saved.Pinned))
	for _, id := range saved.Pinned {
		pinned[id] = true
	}
	// Keep every saved tab, including tabs locked by another window, as a
	// placeholder. The deferred checkpoint then preserves the user's layout
	// so a later click or launch can retry the tab once it is free.
	ids := slices.Clone(saved.Tabs)
	if len(ids) > maxOpenTabs {
		// Older layouts could exceed the tab limit. Keep the selected tab,
		// pinned tabs, then the earliest remaining tabs in their saved order.
		keep := make(map[string]bool, maxOpenTabs)
		add := func(id string) {
			if len(keep) < maxOpenTabs && slices.Contains(ids, id) {
				keep[id] = true
			}
		}
		add(saved.Active)
		for _, id := range saved.Pinned {
			add(id)
		}
		for _, id := range ids {
			if len(keep) >= maxOpenTabs {
				break
			}
			keep[id] = true
		}
		kept := make([]string, 0, maxOpenTabs)
		for _, id := range ids {
			if keep[id] {
				kept = append(kept, id)
			}
		}
		ids = kept
	}
	for _, id := range ids {
		a.tabs = append(a.tabs, &tab{id: id, dormant: true, attached: true, label: label{
			number: len(a.tabs) + 1, pinned: pinned[id], customName: saved.Names[id],
		}})
	}
	// Buddy is leftmost, then the pin zone, then ordinary tabs, even for older
	// layout files.
	slices.SortStableFunc(a.tabs, func(p, q *tab) int {
		if p.buddy != q.buddy {
			if p.buddy {
				return -1
			}
			return 1
		}
		if p.pinned == q.pinned {
			return 0
		}
		if p.pinned {
			return -1
		}
		return 1
	})
	a.renumberTabs()
	wantBuddyActive := saved.Buddy != "" && saved.Active == saved.Buddy
	var buddyCfg buddyConfig
	buddyCached := false
	if saved.Buddy != "" && saved.SessionDir != "" {
		if cfg, ok := loadBuddyConfig(saved.SessionDir); ok && cfg.Enabled && sessionUUID.MatchString(cfg.SessionID) && cfg.SessionID == saved.Buddy {
			buddyCfg, buddyCached = cfg, true
		}
	}
	if wantBuddyActive && buddyCached {
		a.buddySessionDir = saved.SessionDir
		a.buddyDir = buddyStateDirFor(saved.SessionDir)
		a.buddy = buddyCfg
		a.buddyLoaded = true
		a.buddyBootstrapped = true
		owned, ownErr := a.ownedElsewhere(buddyCfg.SessionID)
		switch {
		case ownErr != nil:
			placeholder := a.newBuddyTab(true)
			placeholder.failed, placeholder.stateError = true, true
			placeholder.attached = true
			a.tabs = slices.Insert(a.tabs, 0, placeholder)
			a.renumberTabs()
			a.alert(local("无法检查 Buddy 是否被占用（I/O 错误）：", "Could not check whether Buddy is open elsewhere (I/O error): ") + ownErr.Error())
		case owned:
			placeholder := a.newBuddyTab(true)
			placeholder.attached = true
			a.tabs = slices.Insert(a.tabs, 0, placeholder)
			a.renumberTabs()
			a.alert(local("Buddy 已在另一个窗口打开", "Buddy is open in another window"))
		default:
			b := a.newBuddyTab(false)
			b.cachedBuddy = true
			if err := a.startTab(b); err == nil {
				b.attached = true
				a.tabs = slices.Insert(a.tabs, 0, b)
				a.renumberTabs()
				a.selectTab(0)
				return nil
			} else {
				placeholder := a.newBuddyTab(true)
				placeholder.failed, placeholder.stateError = true, true
				placeholder.attached = true
				a.tabs = slices.Insert(a.tabs, 0, placeholder)
				a.renumberTabs()
				if lockBusyErr(err) || errors.Is(err, lockBusy) {
					placeholder.stateError = false
					a.alert(local("Buddy 的会话被占用（锁忙）：", "Buddy session is busy (lock held): ") + err.Error())
				} else {
					a.alert(local("Buddy 启动失败，已改开普通标签：", "Buddy failed to start; opened an ordinary tab instead: ") + err.Error())
				}
			}
		}
	}
	sel := slices.IndexFunc(a.tabs, func(t *tab) bool { return !t.buddy && t.id == saved.Active })
	if sel < 0 {
		sel = slices.IndexFunc(a.tabs, func(t *tab) bool { return !t.buddy })
	}
	if sel < 0 {
		if err := a.spawn(); err != nil {
			return err
		}
		return nil
	}
	// Try the selected tab first, then every other ordinary tab. A locked or
	// failing candidate stays dormant in the layout, and a busy lock is never
	// taken from another window.
	var skipped []restoreSkip
	attempted := 0
	order := make([]int, 0, len(a.tabs))
	order = append(order, sel)
	for i := range a.tabs {
		if i != sel && !a.tabs[i].buddy {
			order = append(order, i)
		}
	}
	// The checkpoint already knows where Buddy lives. Restore records the
	// launch here and the UI starts it after the first frame (so restore and
	// the first paint never pay for the Buddy process), retrying after a
	// failure or when the extension reports the session directory.
	startCachedBuddy := func() {
		if !buddyCached || wantBuddyActive || a.buddyTab() != nil {
			return
		}
		a.buddySessionDir = saved.SessionDir
		a.buddyDir = buddyStateDirFor(saved.SessionDir)
		a.buddy = buddyCfg
		a.buddyLoaded = true
		a.buddyPending = true
		a.buddyBootstrapped = false
		a.buddyRetryAt = time.Time{}
		a.buddyStartFailures = 0
	}
	for _, i := range order {
		t := a.tabs[i]
		if t == nil || t.buddy || !t.dormant {
			continue
		}
		if t.missingModel != "" {
			skipped = append(skipped, restoreSkip{tab: t, kind: "start", detail: local("缺少模型配置", "model configuration missing")})
			continue
		}
		owned, ownErr := a.ownedElsewhere(t.id)
		if ownErr != nil {
			t.failed = true
			skipped = append(skipped, restoreSkip{tab: t, kind: "io", detail: ownErr.Error()})
			continue
		}
		if owned {
			skipped = append(skipped, restoreSkip{tab: t, kind: "busy"})
			continue
		}
		attempted++
		if err := a.startTab(t); err != nil {
			t.failed = true
			t.stateError = true
			kind := "start"
			switch {
			case lockBusyErr(err) || errors.Is(err, lockBusy):
				kind = "busy-start"
			case errors.Is(err, os.ErrNotExist):
				kind = "io-start"
			}
			skipped = append(skipped, restoreSkip{tab: t, kind: kind, detail: err.Error()})
			continue
		}
		a.selectTab(i)
		if len(skipped) > 0 {
			a.alertRestoreFallback(t, skipped[0])
		}
		startCachedBuddy()
		return nil
	}
	// Nothing in the saved layout can run right now. When no candidate could
	// even be attempted (all locked or ownership checks failed with I/O
	// errors), open a fresh tab with room, keeping every saved placeholder.
	if attempted == 0 && len(skipped) > 0 {
		if a.ordinaryTabCount() < maxOpenTabs {
			if err := a.spawn(); err == nil {
				a.alertRestoreFallback(a.active, skipped[0])
				startCachedBuddy()
				return nil
			} else if skipped[len(skipped)-1].detail != "" {
				return err
			}
		}
	}
	if len(skipped) > 0 {
		last := skipped[len(skipped)-1]
		if last.kind == "busy" {
			return errors.New(local("恢复的标签都已在另一个窗口打开", "Every restored tab is open in another window"))
		}
		if last.detail != "" {
			return errors.New(last.detail)
		}
		a.alertRestoreFallback(nil, last)
		return errors.New(local("无法恢复任何标签", "No tabs could be restored"))
	}
	return errors.New(local("没有可恢复的标签", "No tabs could be restored"))
}

type restoreSkip struct {
	tab    *tab
	kind   string // busy, busy-start, io, io-start, start
	detail string
}

func (a *app) ownedElsewhere(id string) (bool, error) {
	if a == nil || a.storage == nil {
		return false, nil
	}
	return a.storage.ownerElsewhere(id)
}

func (a *app) alertRestoreFallback(selected *tab, reason restoreSkip) {
	if reason.tab == nil {
		return
	}
	n := 0
	if i := slices.Index(a.tabs, reason.tab); i >= 0 {
		n = i + 1
	}
	which := 0
	if selected != nil {
		if i := slices.Index(a.tabs, selected); i >= 0 {
			which = i + 1
		}
	}
	var why string
	switch reason.kind {
	case "busy":
		why = local(fmt.Sprintf("标签 %d 已在另一个窗口打开", n), fmt.Sprintf("Tab %d is open in another window", n))
	case "busy-start":
		why = local(fmt.Sprintf("标签 %d 的会话被占用（锁忙）", n), fmt.Sprintf("Tab %d session is busy (lock held)", n)) + ": " + reason.detail
	case "io":
		why = local(fmt.Sprintf("标签 %d 无法检查会话占用（I/O 错误）", n), fmt.Sprintf("Tab %d ownership check failed (I/O error)", n)) + ": " + reason.detail
	case "io-start":
		why = local(fmt.Sprintf("标签 %d 启动失败（I/O 错误）", n), fmt.Sprintf("Tab %d failed to start (I/O error)", n)) + ": " + reason.detail
	default:
		why = local(fmt.Sprintf("标签 %d 启动失败", n), fmt.Sprintf("Tab %d failed to start", n))
		if reason.detail != "" {
			why += ": " + reason.detail
		}
	}
	if which > 0 && selected != reason.tab {
		why += local(fmt.Sprintf("，已改开标签 %d", which), fmt.Sprintf("; opened tab %d instead", which))
	}
	a.alert(why)
}

func (a *app) switchRecent() {
	if len(a.tabs) < 2 {
		a.togglePanel()
		return
	}
	// Background attention states take priority over MRU cycling. Anchor the
	// tab the user was on when the tour starts, keep that anchor across all
	// pending jumps, and return to it once every pending tab is handled.
	if target, reason := a.nextPending(); target != nil {
		touring := a.attentionAnchor != nil || len(a.attentionVisited) > 0
		anchor := a.attentionAnchor
		if !touring {
			if a.active != nil {
				anchor = a.active
			}
		} else if anchor != nil && !slices.Contains(a.tabs, anchor) {
			anchor = nil
		}
		seq := target.attentionSeq
		if a.attentionVisited == nil {
			a.attentionVisited = make(map[*tab]uint64)
		}
		if !a.selectAttention(target) {
			// A failed start/ownership conflict must not block every later
			// Ctrl+Q press; mark it visited so the tour can move on.
			a.attentionVisited[target] = seq
			if !touring {
				a.attentionAnchor = anchor
			}
			return
		}
		a.attentionVisited[target] = seq
		a.attentionAnchor = anchor
		if text, style := attentionHint(reason); text != "" {
			a.flashNotice(text, style)
		}
		return
	}
	if a.attentionAnchor != nil || len(a.attentionVisited) > 0 {
		anchor := a.attentionAnchor
		a.clearAttentionTour()
		if anchor != a.active && slices.Contains(a.tabs, anchor) && a.selectAttention(anchor) {
			a.flashNotice(local("↩ 回到原标签", "↩ Back to original tab"), accent)
			return
		}
	}
	now := time.Now()
	if now.After(a.cycleUntil) || len(a.cycle) != len(a.tabs) {
		a.cycle = append(a.cycle[:0], a.tabs...)
		slices.SortStableFunc(a.cycle, func(p, q *tab) int { return cmp.Compare(q.visited, p.visited) })
	}
	i := (slices.Index(a.cycle, a.active) + 1) % len(a.cycle)
	a.selectTab(slices.Index(a.tabs, a.cycle[i]))
	a.cycleUntil = now.Add(1250 * time.Millisecond)
}
