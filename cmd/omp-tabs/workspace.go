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
	Version int      `json:"version"`
	Tabs    []string `json:"tabs"`
	Active  string   `json:"active"`
	Sidebar bool     `json:"sidebar"`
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
	if !seen[saved.Active] && len(valid) > 0 {
		saved.Active = valid[0]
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
		if !slices.Contains(loadCheckpoint(file).Tabs, id) {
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
	for _, t := range a.tabs {
		if !sessionUUID.MatchString(t.id) {
			continue
		}
		s.Tabs = append(s.Tabs, t.id)
		if t == active {
			s.Active = t.id
		}
	}
	if err := a.storage.save(s); err != nil {
		a.alert(local("会话布局暂时无法保存", "Could not save tab layout"))
	}
}

func (a *app) restore(saved checkpoint) error {
	a.booting = true
	defer func() { a.booting = false; a.checkpoint() }()
	for _, id := range saved.Tabs {
		if a.storage.ownedElsewhere(id) {
			continue
		}
		a.tabs = append(a.tabs, &tab{id: id, dormant: true, label: label{number: len(a.tabs) + 1}})
	}
	if len(a.tabs) == 0 {
		return a.spawn()
	}
	i := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.id == saved.Active })
	i = max(i, 0)
	if err := a.startTab(a.tabs[i]); err != nil {
		return err
	}
	a.selectTab(i)
	return nil
}

func (a *app) switchRecent() {
	if len(a.tabs) < 2 {
		a.togglePanel()
		return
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
