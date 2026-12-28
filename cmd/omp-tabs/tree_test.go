package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func newTreeApp(t *testing.T, history []historyEntry, tree treeState) (*app, string) {
	t.Helper()
	dir := t.TempDir()
	sessionDir := filepath.Join(dir, "session")
	file := treeFileFor(sessionDir)
	if err := saveTree(file, tree); err != nil {
		t.Fatal(err)
	}
	a := &app{
		total: 120, w: 80, h: 26, folder: "demo",
		side: sidebar{
			open: true, focus: true, width: 40, history: history,
			treeFile: file, tree: loadTree(file), alpha: false,
		},
	}
	a.side.collapsed = a.drawCollapsed()
	return a, file
}

func paintRows(t *testing.T, a *app) {
	t.Helper()
	var b strings.Builder
	a.paintPanel(&b)
}

func rowIndexByID(a *app, id string) int {
	for i, row := range a.side.rows {
		if row.id == id {
			return i
		}
	}
	return -1
}

func treeFixture() []historyEntry {
	P := "11111111-1111-4111-8111-111111111111"
	C := "22222222-2222-4222-8222-222222222222"
	G := "33333333-3333-4333-8333-333333333333"
	O := "44444444-4444-4444-8444-444444444444"
	A := "55555555-5555-4555-8555-555555555555"
	B := "66666666-6666-4666-8666-666666666666"
	return []historyEntry{
		{ID: P, Title: "Parent", Modified: 500, Kind: "session"},
		{ID: C, Title: "Child", Modified: 400, ParentID: P, Kind: "subsession", SubID: "s1", SubState: "running"},
		{ID: G, Title: "Grand", Modified: 300, ParentID: C, Kind: "subsession", SubID: "s1", SubState: "completed"},
		{ID: O, Title: "Orphan", Modified: 200, ParentID: "99999999-9999-4999-8999-999999999999", Kind: "fork"},
		{ID: A, Title: "Cycle A", Modified: 100, ParentID: B, Kind: "fork"},
		{ID: B, Title: "Cycle B", Modified: 90, ParentID: A, Kind: "fork"},
	}
}

func TestTreeModelMultiLevelCycleAndOrphan(t *testing.T) {
	history := treeFixture()
	a, _ := newTreeApp(t, history, newTreeState())
	// Open the parent tab so it heads the tree.
	P := history[0].ID
	front := &tab{id: P, vt: cvt.NewEmulator(80, 26), label: label{name: "Parent", number: 1}}
	a.tabs = []*tab{front}
	a.active = front
	paintRows(t, a)

	C, G, O := history[1].ID, history[2].ID, history[3].ID
	A, B := history[4].ID, history[5].ID
	if a.side.totalSessions != 6 {
		t.Fatalf("total sessions = %d", a.side.totalSessions)
	}
	depth := map[string]int{}
	for _, row := range a.side.rows {
		if !row.section {
			depth[row.id] = row.depth
		}
	}
	if depth[P] != 0 || depth[C] != 1 || depth[G] != 2 {
		t.Fatalf("depths = %v", depth)
	}
	if depth[O] != 0 {
		t.Fatalf("orphan not rooted: %v", depth)
	}
	// The cycle is broken to one root plus one child, never looping forever.
	if depth[A]+depth[B] != 1 || (depth[A] != 0 && depth[B] != 0) {
		t.Fatalf("cycle parents = %v", depth)
	}
	// Indentation and fold arrows show in the rendered sidebar.
	plain := ansi.Strip(strings.Join(a.side.frames, "\n"))
	if !strings.Contains(plain, "∨") {
		t.Fatalf("missing tree arrows:\n%s", plain)
	}
	row := a.side.rows[rowIndexByID(a, C)]
	if row.kind != "subsession" || row.subState != "running" || !row.hasChildren || row.collapsed {
		t.Fatalf("subsession row fields = %+v", row)
	}
	for i, line := range a.side.frames {
		if ansi.StringWidth(line) != a.side.width {
			t.Fatalf("row %d width = %d (%q)", i, ansi.StringWidth(line), ansi.Strip(line))
		}
	}
}

func TestTreeCollapsePersistsViaKeysAndArrowClick(t *testing.T) {
	history := treeFixture()
	a, file := newTreeApp(t, history, newTreeState())
	P, C := history[0].ID, history[1].ID
	front := &tab{id: P, vt: cvt.NewEmulator(80, 26), label: label{name: "Parent", number: 1}}
	a.tabs = []*tab{front}
	a.active = front
	paintRows(t, a)
	a.side.cursor = rowIndexByID(a, P)
	if !a.panelKey("\x1b[D") {
		t.Fatal("left arrow")
	}
	if !a.side.rows[rowIndexByID(a, P)].collapsed {
		t.Fatal("parent not collapsed")
	}
	if rowIndexByID(a, C) >= 0 {
		t.Fatal("child stayed visible after collapse")
	}
	tree := loadTree(file)
	if !slices.Contains(tree.Collapsed, P) {
		t.Fatalf("collapsed not persisted: %+v", tree)
	}
	// A fresh app loading the same tree.json keeps the subtree collapsed.
	fresh := &app{side: sidebar{treeFile: file}}
	fresh.refreshTree(true)
	if !fresh.drawCollapsed()[P] {
		t.Fatal("collapsed state lost on reload")
	}
	// Right arrow expands again.
	if !a.panelKey("\x1b[C") {
		t.Fatal("right arrow")
	}
	if rowIndexByID(a, C) < 0 {
		t.Fatal("child not shown after expand")
	}
	if slices.Contains(loadTree(file).Collapsed, P) {
		t.Fatal("expand did not persist")
	}
	// Clicking the fold arrow collapses without opening the row.
	a.side.cursor = 0
	paintRows(t, a)
	idx := rowIndexByID(a, P)
	row := a.side.rows[idx]
	if row.arrowCol == 0 {
		t.Fatal("arrow column not recorded")
	}
	p := pointer{0, row.arrowCol, idx + 4, false}
	if !a.panelMouse(&p) {
		t.Fatal("arrow click not consumed")
	}
	if !a.side.rows[idx].collapsed || rowIndexByID(a, C) >= 0 {
		t.Fatal("arrow click did not collapse")
	}
	if a.active != front {
		t.Fatal("arrow click changed tab")
	}
}

func TestTreeSubsessionClickOpensParentSubView(t *testing.T) {
	P := "11111111-1111-4111-8111-111111111111"
	C := "22222222-2222-4222-8222-222222222222"
	dir := t.TempDir()
	vt := cvt.NewEmulator(90, 26)
	t.Cleanup(func() { _ = vt.Close() })
	parent := &tab{id: P, vt: vt, modes: map[int]bool{}, out: make(chan []byte, 8), channel: filepath.Join(dir, "1.close"), label: label{name: "Parent", number: 1}}
	other := &tab{id: "77777777-7777-4777-8777-777777777777", vt: cvt.NewEmulator(90, 26), label: label{name: "Other", number: 2}}
	snap := subSnapshot{
		V: 1, Session: P, Owner: "owner-1",
		Subs: []subInfo{{Ref: 1, ID: "s1", Name: "Alpha", SessionID: C, State: "completed", Report: "done", StartedAt: 1000, EndedAt: 2000}},
	}
	b, _ := json.Marshal(snap)
	if err := os.WriteFile(parent.channel+".subs", b, 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{
		w: 90, h: 26, total: 120,
		tabs: []*tab{parent, other}, active: other, current: 1,
		side: sidebar{
			open: true, focus: true, width: 40,
			history: []historyEntry{{ID: C, Title: "Alpha", ParentID: P, Kind: "subsession", SubID: "s1", SubState: "completed"}},
		},
	}
	a.pollSubsessions()
	if !a.barDirty {
		t.Fatal("background child update did not invalidate the sidebar")
	}
	paintRows(t, a)
	idx := rowIndexByID(a, C)
	if idx < 0 {
		t.Fatal("child row missing")
	}
	a.side.cursor = idx
	if !a.panelKey("\r") {
		t.Fatal("enter not consumed")
	}
	if a.active != parent || parent.subs.view != "s1" {
		t.Fatalf("managed subsession did not open parent view: active=%v view=%q", a.active == parent, parent.subs.view)
	}
	// A click on the row behaves the same way (not just Enter).
	parent.subs.closeView()
	a.selectTab(1)
	paintRows(t, a)
	idx = rowIndexByID(a, C)
	p := pointer{0, 10, idx + 4, false}
	if !a.panelMouse(&p) {
		t.Fatal("row click not consumed")
	}
	if a.active != parent || parent.subs.view != "s1" {
		t.Fatalf("click did not open parent subview: active=%v view=%q", a.active == parent, parent.subs.view)
	}
}

func TestTreeMoveDoesNotTransferOwnership(t *testing.T) {
	owner, target, child, unrelated := newID(), newID(), newID(), newID()
	a, _ := newTreeApp(t, []historyEntry{
		{ID: child, Kind: "subsession", SubID: "s1", ParentID: target, OwnerID: owner},
	}, newTreeState())
	source, other := &tab{id: owner}, &tab{id: target}
	other.subs.data = subSnapshot{Session: target, Owner: "other", Subs: []subInfo{
		{ID: "s1", SessionID: unrelated},
	}}
	a.tabs = []*tab{other, source}
	a.active = source
	paintRows(t, a)
	row := a.side.rows[rowIndexByID(a, child)]
	if a.managedHost(row) != source || managedChild(other, child) != nil {
		t.Fatal("display parent captured an unrelated s1")
	}
	a.openManagedSub(row)
	if a.pendingSub == nil || a.pendingSub.tab != source {
		t.Fatal("must wait for the actual owner snapshot")
	}
	source.subs.data = subSnapshot{Session: owner, Owner: "owner", Subs: []subInfo{
		{ID: "s1", SessionID: unrelated}, {ID: "s2", SessionID: child},
	}}
	a.settlePendingSub()
	if source.subs.view != "s2" {
		t.Fatalf("opened %q instead of the requested UUID", source.subs.view)
	}
}

func TestTreeMovePickerAndPromoteShortcut(t *testing.T) {
	P := "11111111-1111-4111-8111-111111111111"
	C := "22222222-2222-4222-8222-222222222222"
	X := "33333333-3333-4333-8333-333333333333"
	dir := t.TempDir()
	history := []historyEntry{
		{ID: P, Title: "Parent", Modified: 300, Kind: "session"},
		{ID: C, Title: "Alpha", Modified: 200, ParentID: P, Kind: "subsession", SubID: "s1", SubState: "completed"},
		{ID: X, Title: "Elsewhere", Modified: 100, Kind: "session"},
	}
	vt := cvt.NewEmulator(90, 26)
	t.Cleanup(func() { _ = vt.Close() })
	front := &tab{id: P, vt: vt, modes: map[int]bool{}, out: make(chan []byte, 8), channel: filepath.Join(dir, "1.close"), label: label{name: "Parent", number: 1}}
	snap := subSnapshot{
		V: 1, Session: P, Owner: "owner-1",
		Subs: []subInfo{{Ref: 1, ID: "s1", Name: "Alpha", SessionID: C, State: "completed", Report: "done", StartedAt: 1000, EndedAt: 2000}},
	}
	b, _ := json.Marshal(snap)
	os.WriteFile(front.channel+".subs", b, 0600)
	file := treeFileFor(dir)
	a := &app{
		w: 90, h: 26, total: 120, controlDir: dir,
		tabs: []*tab{front}, active: front,
		side: sidebar{
			open: true, focus: true, width: 40, history: history,
			treeFile: file, tree: loadTree(file),
		},
	}
	a.pollSubsessions()
	paintRows(t, a)

	// M opens the target picker; choosing a session writes tree.json.
	a.side.cursor = rowIndexByID(a, X)
	if !a.panelKey("M") || a.side.moving == nil {
		t.Fatal("M did not open move picker")
	}
	target := -1
	for i, row := range a.side.rows {
		if row.moveKey == P {
			target = i
		}
	}
	if target < 0 {
		t.Fatalf("move targets missing parent: %+v", a.side.rows)
	}
	a.side.cursor = target
	if !a.panelKey("\r") {
		t.Fatal("move enter")
	}
	if a.side.moving != nil {
		t.Fatal("move picker stayed open")
	}
	ov := loadTree(file).Overrides[X]
	if !ov.HasParent || ov.Parent == nil || *ov.Parent != P {
		t.Fatalf("move override = %+v", ov)
	}
	// Esc cancels a move without writing.
	a.side.cursor = rowIndexByID(a, X)
	a.panelKey("M")
	a.panelKey("\x1b")
	if a.side.moving != nil {
		t.Fatal("Esc did not cancel move picker")
	}
	// Cycle protection: moving the parent under its descendant is refused.
	before, _ := os.ReadFile(file)
	if err := a.applyMove(P, C); err == nil {
		t.Fatal("cycle move allowed")
	}
	after, _ := os.ReadFile(file)
	if string(before) != string(after) {
		t.Fatal("failed move changed tree.json")
	}
	// Promoting a moved subsession keeps promoted:true in its override.
	if err := a.applyMove(C, "root"); err != nil {
		t.Fatal(err)
	}
	if err := a.markPromotedLocal(C); err != nil {
		t.Fatal(err)
	}
	ov = loadTree(file).Overrides[C]
	if !ov.Promoted || !ov.HasParent || ov.Parent != nil {
		t.Fatalf("promoted override = %+v", ov)
	}

	// Reset the override so the child is managed again, then P sends the
	// promote command to its live parent extension.
	if err := saveTree(file, newTreeState()); err != nil {
		t.Fatal(err)
	}
	a.side.tree = loadTree(file)
	a.side.treeStamp = treeStamp(file)
	paintRows(t, a)
	a.side.cursor = rowIndexByID(a, C)
	if !a.panelKey("P") {
		t.Fatal("P not consumed")
	}
	cmd := readSubCmd(t, dir, a.subSerial)
	if cmd["op"] != "promote" || cmd["sub"] != "s1" || cmd["session"] != C {
		t.Fatalf("promote command = %+v", cmd)
	}
	// Running subsessions are refused immediately and no command is written.
	snap.Subs[0].State = "running"
	b, _ = json.Marshal(snap)
	os.WriteFile(front.channel+".subs", b, 0600)
	a.pollSubsessions()
	paintRows(t, a)
	a.side.cursor = rowIndexByID(a, C)
	serial := a.subSerial
	a.panelKey("P")
	if a.subSerial != serial || !strings.Contains(a.notice, "正在执行") && !strings.Contains(a.notice, "running") {
		t.Fatalf("running promote should be refused: serial=%d notice=%q", a.subSerial, a.notice)
	}
}

func TestTreeFileDoesNotCollideWithWorkspaceSlots(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_STATE_HOME", root)
	t.Setenv("HOME", root)
	cwd := filepath.Join(root, "project")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	wd, err := workspaceDir(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wd, 0700); err != nil {
		t.Fatal(err)
	}
	// Even if a tree.json were dropped beside window slots, openWorkspace must
	// not adopt it as a slot; the real tree lives under the OMP session dir.
	treePath := treeFileFor(filepath.Join(root, "sessions", "--project--"))
	if strings.HasPrefix(treePath, wd) {
		t.Fatalf("tree file must not live in workspaceDir: %s", treePath)
	}
	if err := os.WriteFile(filepath.Join(wd, "tree.json"), []byte(`{"version":1,"overrides":{},"collapsed":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	w, _, err := openWorkspace(cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	if filepath.Base(w.file) != "window-1.json" {
		t.Fatalf("workspace adopted stray json: %s", w.file)
	}
	if err := saveTree(treePath, newTreeState()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(treePath); err != nil {
		t.Fatal(err)
	}
}

func TestTreeEditsProtectOtherWriters(t *testing.T) {
	id := newID()
	a, file := newTreeApp(t, []historyEntry{{ID: id}}, newTreeState())
	_, unlock, err := beginTreeEdit(file)
	if err != nil {
		t.Fatal(err)
	}
	err = a.applyMove(id, "root")
	unlock()
	if err == nil {
		t.Fatal("move overwrote another writer")
	}
	if err := os.WriteFile(file, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.markPromotedLocal(id); err == nil {
		t.Fatal("promote accepted unreadable metadata")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "broken" {
		t.Fatalf("existing metadata lost: %q, %v", b, err)
	}
}
