package main

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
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
		if e == lockBusy {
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
		if e == lockBusy {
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
func (w *workspace) ownedElsewhere(id string) bool {
	if w == nil {
		return false
	}
	entries, _ := os.ReadDir(filepath.Dir(w.file))
	for _, entry := range entries {
		file := filepath.Join(filepath.Dir(w.file), entry.Name())
		if file == w.file || !isWindowSlot(entry.Name()) || entry.IsDir() {
			continue
		}
		saved := loadCheckpoint(file)
		if saved.Buddy != id && !slices.Contains(saved.Tabs, id) {
			continue
		}
		if f, err := lockSlot(file); err != nil {
			return true
		} else {
			f.Close()
		}
	}
	return false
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
func (a *app) checkpoint() { a.saveLayout(a.active) }

// saveLayout saves the tabs with active as the one to start next time.
func (a *app) saveLayout(active *tab) {
	if a.storage == nil || a.booting {
		return
	}
	s := checkpoint{Version: 1, Sidebar: a.side.open, Tabs: []string{}}
	if root := strings.TrimSpace(a.buddySessionRoot()); root != "" && filepath.IsAbs(root) {
		s.SessionDir = filepath.Clean(root)
	}
	if a.buddyLoaded && a.buddy.Enabled && sessionUUID.MatchString(a.buddy.SessionID) {
		// A dormant placeholder belongs to another live window; this window
		// only claims Buddy ownership once it actually runs the process.
		if t := a.buddyTab(); t == nil || !t.dormant {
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

func (a *app) restore(saved checkpoint) error {
	a.booting = true
	defer func() { a.booting = false; a.checkpoint(); a.writeRoster() }()
	pinned := make(map[string]bool, len(saved.Pinned))
	for _, id := range saved.Pinned {
		pinned[id] = true
	}
	var ids []string
	for _, id := range saved.Tabs {
		if a.storage.ownedElsewhere(id) {
			continue
		}
		ids = append(ids, id)
	}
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
		a.tabs = append(a.tabs, &tab{id: id, dormant: true, label: label{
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
		if a.storage != nil && a.storage.ownedElsewhere(buddyCfg.SessionID) {
			a.tabs = slices.Insert(a.tabs, 0, a.newBuddyTab(true))
			a.renumberTabs()
			a.alert(local("Buddy 已在另一个窗口打开", "Buddy is open in another window"))
		} else {
			b := a.newBuddyTab(false)
			b.cachedBuddy = true
			if err := a.startTab(b); err == nil {
				a.tabs = slices.Insert(a.tabs, 0, b)
				a.renumberTabs()
				a.selectTab(0)
				return nil
			} else if len(a.tabs) == 0 {
				return err
			} else {
				a.alert(err.Error())
			}
		}
	}
	i := slices.IndexFunc(a.tabs, func(t *tab) bool { return !t.buddy && t.id == saved.Active })
	if i < 0 {
		i = slices.IndexFunc(a.tabs, func(t *tab) bool { return !t.buddy })
	}
	if i < 0 {
		return a.spawn()
	}
	if err := a.startTab(a.tabs[i]); err != nil {
		return err
	}
	a.selectTab(i)
	if buddyCached && !wantBuddyActive && a.buddyTab() == nil {
		// The checkpoint already knows where Buddy lives, so start it in the
		// background right after the selected ordinary tab instead of waiting
		// for the extension's .tree report.
		a.buddySessionDir = saved.SessionDir
		a.buddyDir = buddyStateDirFor(saved.SessionDir)
		a.buddy = buddyCfg
		a.buddyLoaded = true
		a.buddyBootstrapped = true
		if b := a.openBuddyTab(false); b != nil {
			b.cachedBuddy = true
		}
	}
	return nil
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
