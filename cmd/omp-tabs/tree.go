package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Session hierarchy metadata lives in <sessionDir>/.omp-tabs-subsessions/tree.json,
// never in workspaceDir/*.json (those files are window slots).
type treeOverride struct {
	Parent    *string
	HasParent bool
	Promoted  bool
}

func (o *treeOverride) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*o = treeOverride{}
	if v, ok := raw["parent"]; ok {
		trimmed := bytes.TrimSpace(v)
		if string(trimmed) == "null" {
			o.HasParent = true
			o.Parent = nil
		} else {
			var s string
			if json.Unmarshal(v, &s) == nil && strings.TrimSpace(s) != "" {
				o.HasParent = true
				o.Parent = &s
			}
		}
	}
	if v, ok := raw["promoted"]; ok {
		_ = json.Unmarshal(v, &o.Promoted)
	}
	return nil
}

func (o treeOverride) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	if o.HasParent {
		if o.Parent == nil {
			m["parent"] = nil
		} else {
			m["parent"] = *o.Parent
		}
	}
	if o.Promoted {
		m["promoted"] = true
	}
	return json.Marshal(m)
}

type treeState struct {
	Version   int                     `json:"version"`
	Overrides map[string]treeOverride `json:"overrides"`
	Collapsed []string                `json:"collapsed"`
}

const treeStateDir = ".omp-tabs-subsessions"

func newTreeState() treeState {
	return treeState{Version: 1, Overrides: map[string]treeOverride{}}
}

func treeFileFor(sessionDir string) string {
	return filepath.Join(sessionDir, treeStateDir, "tree.json")
}

func normalizeTree(t treeState) treeState {
	if t.Version != 1 {
		return newTreeState()
	}
	if t.Overrides == nil {
		t.Overrides = map[string]treeOverride{}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(t.Collapsed))
	for _, id := range t.Collapsed {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	t.Collapsed = out
	return t
}

func loadTree(file string) treeState {
	if file == "" {
		return newTreeState()
	}
	data, err := os.ReadFile(file)
	if err != nil || len(data) > 1024*1024 {
		return newTreeState()
	}
	var t treeState
	if json.Unmarshal(data, &t) != nil {
		return newTreeState()
	}
	return normalizeTree(t)
}

// Serialize read-modify-write with the extension and other windows. An
// atomic rename alone can still erase another writer's promotion tombstone.
func beginTreeEdit(file string) (treeState, func(), error) {
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return treeState{}, nil, err
	}
	lock := file + ".lock"
	if st, err := os.Stat(lock); err == nil && time.Since(st.ModTime()) > 30*time.Second {
		_ = os.Remove(lock)
	}
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return treeState{}, nil, err
	}
	_ = f.Close()
	unlock := func() { _ = os.Remove(lock) }
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return newTreeState(), unlock, nil
	}
	var t treeState
	if err != nil || len(data) > 1024*1024 || json.Unmarshal(data, &t) != nil || t.Version != 1 {
		unlock()
		return treeState{}, nil, errors.New(local("无法安全更新会话树", "Cannot safely update the session tree"))
	}
	return normalizeTree(t), unlock, nil
}

func saveTree(file string, t treeState) error {
	if file == "" {
		return errors.New("tree file unavailable")
	}
	t = normalizeTree(t)
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	if len(data) > 1024*1024 {
		return errors.New("tree.json exceeds size limit")
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp := file + ".tmp-" + newID()[:8]
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func treeStamp(file string) string {
	if file == "" {
		return ""
	}
	info, err := os.Stat(file)
	if err != nil {
		return ""
	}
	return info.ModTime().Format(time.RFC3339Nano) + ":" + itoa64(info.Size())
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

type treeNode struct {
	ID       string
	Title    string
	Kind     string // session | subsession | fork
	ParentID string
	OwnerID  string
	SubState string
	Promoted bool
	Modified int64
	Ref      int
	Order    int
	Tab      *tab
}

// A click on a managed subsession row switches to its parent tab and opens the
// in-tab child view; when the parent is still starting, wait briefly for its
// snapshot instead of opening a conflicting top-level tab.
type pendingSubOpen struct {
	tab       *tab
	ownerID   string
	sessionID string
	until     time.Time
}

type treeModel struct {
	byParent map[string][]*treeNode
	nodes    map[string]*treeNode
	order    []*treeNode
}

func normalizeSubState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running", "waiting":
		return "running"
	case "completed", "failed", "cancelled":
		return strings.ToLower(strings.TrimSpace(state))
	}
	return ""
}

// treeModel merges open tabs, the extension's .history rows and live
// subsession snapshots, then applies tree.json overrides with orphan and cycle
// protection. OMP's own JSONL files are never consulted or modified.
func (a *app) treeModel() treeModel {
	model := treeModel{nodes: map[string]*treeNode{}}
	add := func(n *treeNode) *treeNode {
		if existing := model.nodes[n.ID]; existing != nil {
			return existing
		}
		model.nodes[n.ID] = n
		model.order = append(model.order, n)
		return n
	}
	for i, t := range a.tabs {
		if t == nil || t.id == "" || t.buddy {
			continue
		}
		n := add(&treeNode{ID: t.id, Kind: "session", Order: 100000 + i})
		n.Tab = t
	}
	for i, e := range a.side.history {
		if e.ID == "" || a.isBuddySessionID(e.ID) || a.isBuddySessionID(e.OwnerID) {
			continue
		}
		n := add(&treeNode{ID: e.ID, Title: e.Title, Modified: e.Modified, Kind: "session", Order: i})
		if n.Title == "" {
			n.Title = e.Title
		}
		if e.Modified != 0 {
			n.Modified = e.Modified
		}
		switch e.Kind {
		case "subsession", "fork", "session":
			n.Kind = e.Kind
		}
		if e.ParentID != "" {
			n.ParentID = e.ParentID
		}
		n.OwnerID = e.OwnerID
		if e.SubState != "" {
			n.SubState = normalizeSubState(e.SubState)
		}
		if e.Promoted {
			n.Promoted = true
		}
	}
	for _, t := range a.tabs {
		if t == nil || t.buddy || t.id == "" || t.subs.data.Session != t.id || len(t.subs.data.Subs) == 0 {
			continue
		}
		for _, sub := range t.subs.data.Subs {
			if !sessionUUID.MatchString(sub.SessionID) {
				continue
			}
			n := add(&treeNode{ID: sub.SessionID, Kind: "subsession", Order: 500000 + sub.Ref})
			if sub.Name != "" {
				n.Title = sub.Name
			}
			n.Kind = "subsession"
			n.OwnerID = t.id
			if st := normalizeSubState(sub.State); st != "" {
				n.SubState = st
			}
			if n.Ref == 0 {
				n.Ref = sub.Ref
			}
			if n.ParentID == "" {
				n.ParentID = t.id
			}
		}
	}
	for _, n := range model.order {
		if ov, ok := a.side.tree.Overrides[n.ID]; ok {
			if ov.Promoted {
				n.Promoted = true
			}
			if ov.HasParent {
				if ov.Parent == nil {
					n.ParentID = ""
				} else {
					n.ParentID = *ov.Parent
				}
			}
		}
	}
	// Orphans become roots.
	for _, n := range model.order {
		if n.ParentID == n.ID || (n.ParentID != "" && model.nodes[n.ParentID] == nil) {
			n.ParentID = ""
		}
	}
	// Cycles: cut the edge of the node whose ancestor walk loops back.
	for _, n := range model.order {
		seen := map[string]bool{}
		cur := n.ID
		for cur != "" {
			if seen[cur] {
				if c := model.nodes[cur]; c != nil {
					c.ParentID = ""
				}
				break
			}
			seen[cur] = true
			next := model.nodes[cur]
			if next == nil {
				break
			}
			cur = next.ParentID
		}
	}
	model.byParent = make(map[string][]*treeNode)
	for _, n := range model.order {
		model.byParent[n.ParentID] = append(model.byParent[n.ParentID], n)
	}
	return model
}

func (m treeModel) children(parent string) []*treeNode {
	return m.byParent[parent]
}

// isBuddySessionID reports whether id belongs to this project's Buddy session,
// which the sidebar and switcher list in their own dedicated slot.
func (a *app) isBuddySessionID(id string) bool {
	if id == "" {
		return false
	}
	if a.buddy.SessionID != "" && id == a.buddy.SessionID {
		return true
	}
	for _, t := range a.tabs {
		if t != nil && t.buddy && t.id == id {
			return true
		}
	}
	return false
}

func (a *app) tabPosition(t *tab) int {
	if t == nil || t.buddy {
		return 0
	}
	if t.number > 0 {
		return t.number
	}
	if i := slices.Index(a.tabs, t); i >= 0 {
		n := 0
		for _, o := range a.tabs[:i+1] {
			if o != nil && !o.buddy {
				n++
			}
		}
		return n
	}
	return 0
}

func (a *app) sortTreeNodes(nodes []*treeNode) {
	slices.SortStableFunc(nodes, func(p, q *treeNode) int {
		// Open tabs keep their tab order and stay ahead of saved sessions.
		if p.Tab != nil || q.Tab != nil {
			if p.Tab != nil && q.Tab == nil {
				return -1
			}
			if p.Tab == nil && q.Tab != nil {
				return 1
			}
			if pp, qq := a.tabPosition(p.Tab), a.tabPosition(q.Tab); pp != qq {
				return pp - qq
			}
		}
		if p.Kind == "subsession" && q.Kind == "subsession" && p.Ref != 0 && q.Ref != 0 && p.Ref != q.Ref {
			return p.Ref - q.Ref
		}
		if a.side.alpha {
			return strings.Compare(strings.ToLower(p.Title), strings.ToLower(q.Title))
		}
		if p.Modified != q.Modified {
			if p.Modified > q.Modified {
				return -1
			}
			return 1
		}
		return strings.Compare(p.ID, q.ID)
	})
}

func (a *app) toggleTreeCollapse(id string, collapsed bool) {
	if id == "" {
		return
	}
	t := a.side.tree
	// Merge into the newest file contents so a concurrent extension update to
	// overrides is preserved.
	if a.side.treeFile != "" {
		current, unlock, err := beginTreeEdit(a.side.treeFile)
		if err != nil {
			a.alert(local("无法保存折叠状态", "Could not save collapsed state"))
			return
		}
		defer unlock()
		t = current
	}
	set := map[string]bool{}
	for _, c := range t.Collapsed {
		set[c] = true
	}
	if collapsed {
		set[id] = true
	} else {
		delete(set, id)
	}
	ids := make([]string, 0, len(set))
	for k := range set {
		ids = append(ids, k)
	}
	slices.Sort(ids)
	t.Collapsed = ids
	a.side.tree = t
	a.side.collapsed = set
	if a.side.treeFile != "" {
		if err := saveTree(a.side.treeFile, t); err != nil {
			a.alert(local("无法保存折叠状态", "Could not save collapsed state"))
		} else {
			a.side.treeStamp = treeStamp(a.side.treeFile)
		}
	}
	a.barDirty = true
	a.dirty = true
}

func (a *app) refreshTree(force bool) {
	s := &a.side
	if s.treeFile == "" {
		return
	}
	stamp := treeStamp(s.treeFile)
	if !force && stamp == s.treeStamp {
		return
	}
	changedExternal := s.treeStamp != "" && stamp != s.treeStamp
	s.treeStamp = stamp
	s.tree = loadTree(s.treeFile)
	s.collapsed = map[string]bool{}
	for _, id := range s.tree.Collapsed {
		s.collapsed[id] = true
	}
	a.barDirty = true
	a.dirty = true
	if changedExternal && s.open {
		// Slash /session move and promote write tree.json from an extension;
		// pull fresh relationship fields for the next sidebar paint.
		a.requestHistory()
	}
}

func (a *app) drawCollapsed() map[string]bool {
	if a.side.collapsed == nil {
		a.side.collapsed = map[string]bool{}
		for _, id := range a.side.tree.Collapsed {
			a.side.collapsed[id] = true
		}
	}
	return a.side.collapsed
}

// moveTarget is one candidate in the sidebar's move picker.
type moveTarget struct {
	key  string // "root", "up", or session id
	name string
}

func (a *app) moveTargets(id string) []moveTarget {
	var out []moveTarget
	out = append(out, moveTarget{key: "root", name: local("顶层", "Top level")})
	m := a.treeModel()
	cur := m.nodes[id]
	if cur != nil && cur.ParentID != "" {
		out = append(out, moveTarget{key: "up", name: local("上提一级", "Move up one level")})
	}
	blocked := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		curID := queue[0]
		queue = queue[1:]
		for _, child := range m.children(curID) {
			if blocked[child.ID] {
				continue
			}
			blocked[child.ID] = true
			queue = append(queue, child.ID)
		}
	}
	roots := m.children("")
	a.sortTreeNodes(roots)
	var walk func(nodes []*treeNode)
	walk = func(nodes []*treeNode) {
		for _, n := range nodes {
			if blocked[n.ID] {
				continue
			}
			name := n.Title
			if n.Tab != nil {
				if n.Tab.name != "" {
					name = n.Tab.name
				} else if n.Tab.caption != "" {
					name = n.Tab.caption
				}
			}
			if name == "" {
				name = local("会话", "Session") + " " + n.ID[:min(8, len(n.ID))]
			}
			if n.Kind == "subsession" && !n.Promoted {
				name = name + "  (" + local("子会话", "subsession") + ")"
			}
			out = append(out, moveTarget{key: n.ID, name: name})
			kids := m.children(n.ID)
			a.sortTreeNodes(kids)
			walk(kids)
		}
	}
	walk(roots)
	return out
}

func (a *app) applyMove(id, target string) error {
	if id == "" {
		return errors.New(local("没有选中的会话", "No session selected"))
	}
	if a.side.treeFile == "" {
		return errors.New(local("会话树文件不可用", "Session tree file unavailable"))
	}
	t, unlock, err := beginTreeEdit(a.side.treeFile)
	if err != nil {
		return err
	}
	defer unlock()
	a.side.tree = t
	a.side.collapsed = nil
	m := a.treeModel()
	cur := m.nodes[id]
	if cur == nil {
		return errors.New(local("找不到会话", "Session not found"))
	}
	parent := ""
	switch target {
	case "root":
		parent = ""
	case "up":
		if cur.ParentID == "" {
			return errors.New(local("已经是顶层", "Already at the top level"))
		}
		if p := m.nodes[cur.ParentID]; p != nil {
			parent = p.ParentID
		}
	default:
		if target == id {
			return errors.New(local("不能移动到自身下面", "Cannot move under itself"))
		}
		if m.nodes[target] == nil {
			return errors.New(local("找不到目标会话", "Target session not found"))
		}
		for n := m.nodes[target]; n != nil; n = m.nodes[n.ParentID] {
			if n.ID == id {
				return errors.New(local("不能移动到自己的后代下面", "Cannot move under a descendant"))
			}
		}
		parent = target
	}
	ov := t.Overrides[id]
	ov.HasParent = true
	if parent == "" {
		ov.Parent = nil
	} else {
		p := parent
		ov.Parent = &p
	}
	t.Overrides[id] = ov
	if err := saveTree(a.side.treeFile, t); err != nil {
		return err
	}
	a.side.tree = t
	a.side.treeStamp = treeStamp(a.side.treeFile)
	a.barDirty = true
	a.dirty = true
	return nil
}

// markPromotedLocal promotes a saved (idle) subsession directly from the
// launcher when its parent tab is not running. Running children are promoted
// by their parent extension so the RPC wrapper can be disposed cleanly.
func (a *app) markPromotedLocal(id string) error {
	if a.side.treeFile == "" {
		return errors.New(local("会话树文件不可用", "Session tree file unavailable"))
	}
	t, unlock, err := beginTreeEdit(a.side.treeFile)
	if err != nil {
		return err
	}
	defer unlock()
	a.side.collapsed = nil
	ov := t.Overrides[id]
	ov.HasParent = true
	ov.Parent = nil
	ov.Promoted = true
	t.Overrides[id] = ov
	if err := saveTree(a.side.treeFile, t); err != nil {
		return err
	}
	a.side.tree = t
	a.side.treeStamp = treeStamp(a.side.treeFile)
	a.barDirty = true
	a.dirty = true
	return nil
}
