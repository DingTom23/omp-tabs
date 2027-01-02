package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Presence is advisory. A live workspace lock, not stale status on disk,
// determines ownership. The launcher never copies a transcript or a draft.
type sessionOwner struct {
	Window string `json:"window"`
	Tab    int    `json:"tab"`
	State  string `json:"state"`
}

// /resume changes a running process's session. Keep the old claim until
// OMP confirms its new ID, and release abandoned switches after a timeout.
type reservation struct {
	id    string
	lock  *os.File
	until time.Time
}

func (t *tab) releaseReservation() {
	if t.resume != nil {
		_ = t.resume.lock.Close()
		t.resume = nil
	}
}

// setTabID switches a tab to a newly reported session id: it claims the new
// session, clears the stale caption, drops the cached bar layout and publishes
// the roster immediately so extensions never route work to the old id.
func (a *app) setTabID(t *tab, id string) {
	if t == nil {
		return
	}
	if err := a.switchClaim(t, id); err != nil {
		a.alert(local("会话已被占用，请停止同时写入", "Session already claimed. Avoid concurrent writes."))
	}
	t.id = id
	t.caption = ""
	a.invalidateBarLayout()
	a.writeRoster()
}

func (a *app) switchClaim(t *tab, id string) error {
	var next *os.File
	var err error
	if t.resume != nil && t.resume.id == id {
		next, t.resume = t.resume.lock, nil
	} else {
		t.releaseReservation()
		next, err = a.storage.claim(id)
	}
	if t.claim != nil {
		_ = t.claim.Close()
	}
	t.claim = next
	return err
}

func windowName(file string) string {
	return strings.TrimPrefix(strings.TrimSuffix(filepath.Base(file), ".json"), "window-")
}

func (a *app) presence() map[string]sessionOwner {
	m := map[string]sessionOwner{}
	window := "—"
	if a.storage != nil {
		window = windowName(a.storage.file)
	}
	for i, t := range a.tabs {
		state := "idle"
		switch {
		case t.dormant:
			state = "dormant"
		case t.asking || t.waiting:
			state = "waiting"
		case t.busy:
			state = "running"
		}
		m[t.id] = sessionOwner{window, i + 1, state}
	}
	return m
}

func (w *workspace) others() map[string]sessionOwner {
	result := map[string]sessionOwner{}
	if w == nil {
		return result
	}
	dir := filepath.Dir(w.file)
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if path == w.file || entry.IsDir() || !isWindowSlot(entry.Name()) {
			continue
		}
		if f, err := lockSlot(path); err == nil {
			f.Close()
			continue
		}
		var status map[string]sessionOwner
		b, _ := os.ReadFile(path + ".presence")
		_ = json.Unmarshal(b, &status)
		for i, id := range loadCheckpoint(path).Tabs {
			result[id] = sessionOwner{windowName(path), i + 1, status[id].State}
		}
	}
	return result
}

func writeControl(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (a *app) pollPresence(now time.Time) {
	w := a.storage
	if w == nil || w.lock == nil || now.Before(w.nextStatus) {
		return
	}
	w.nextStatus = now.Add(time.Second)
	for _, t := range a.tabs {
		if t.resume != nil && now.After(t.resume.until) {
			t.releaseReservation()
		}
	}
	if m := a.presence(); !maps.Equal(m, w.status) {
		data, _ := json.Marshal(m)
		if writeControl(w.file+".presence", data) == nil {
			w.status = m
		}
	}
	if a.side.open && a.side.view == viewAll {
		if m := w.others(); !maps.Equal(m, a.side.owners) {
			a.side.owners = m
			a.barDirty = true
		}
	}
	// A reader can select a running tab in this window. Never start a
	// dormant process or move focus away from a pending approval.
	if b, err := os.ReadFile(w.file + ".jump"); err == nil && os.Remove(w.file+".jump") == nil {
		id, stamp, _ := strings.Cut(string(b), " ")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || now.Sub(at) > 4*time.Second || at.After(now.Add(time.Second)) || a.activePrompt() != nil || a.pasting {
			return
		}
		if i := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.id == id && !t.dormant }); i >= 0 {
			a.selectTab(i)
		}
	}
}

func (a *app) viewSession(id string) error {
	if !sessionUUID.MatchString(id) || a.active == nil || a.active.channel == "" {
		return errors.New(local("无法预览该会话", "Cannot preview this session"))
	}
	return writeControl(a.active.channel+".peek", []byte(id))
}

// Queries and actions carry IDs only. Recheck the owner at action time.
// A jump never opens a session, and an open always goes through openTab.
func (a *app) viewRequest(t *tab, data []byte) {
	var q struct{ Op, ID, Nonce string }
	if json.Unmarshal(data, &q) != nil || !sessionUUID.MatchString(q.ID) || !sessionUUID.MatchString(q.Nonce) {
		return
	}
	owner, owned := a.presence()[q.ID]
	here := owned
	if !owned {
		owner, owned = a.storage.others()[q.ID]
	}
	var err error
	switch q.Op {
	case "probe":
	case "resume":
		t.releaseReservation()
		if !owned {
			var lock *os.File
			lock, err = a.storage.claim(q.ID)
			if err == nil && lock != nil {
				t.resume = &reservation{q.ID, lock, time.Now().Add(30 * time.Second)}
			}
		}
	case "open":
		if t != a.active || owned && !here {
			err = errors.New(local("会话仍在其他窗口或当前标签已切换", "Session still owned or the active tab changed"))
		} else {
			err = a.openTab(q.ID)
		}
	case "jump":
		if !owned || t != a.active || a.activePrompt() != nil {
			err = errors.New(local("暂时无法切换标签", "Cannot switch tabs right now"))
		} else if here {
			a.selectTab(owner.Tab - 1)
		} else if owner.State == "dormant" || owner.State == "" {
			err = errors.New(local("原标签尚未运行", "Original tab is not running"))
		} else {
			path := filepath.Join(filepath.Dir(a.storage.file), "window-"+owner.Window+".json.jump")
			err = writeControl(path, []byte(q.ID+" "+time.Now().Format(time.RFC3339Nano)))
			if err == nil {
				a.alert(fmt.Sprintf(local("已请求窗口 %s 切到标签 %d，请切换到该窗口", "Requested window %s to select tab %d. Switch to that window."), owner.Window, owner.Tab))
			}
		}
	default:
		return
	}
	reply := map[string]any{"nonce": q.Nonce}
	if owned {
		reply["owner"] = owner
	}
	if err != nil {
		reply["error"] = err.Error()
	}
	b, _ := json.Marshal(reply)
	_ = writeControl(t.channel+".answer", b)
}
