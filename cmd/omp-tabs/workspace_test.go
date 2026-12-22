package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestWindowSlots(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("XDG_STATE_HOME", root)
	t.Setenv("HOME", root)
	cwd := filepath.Join(root, "中文 folder")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	open := func(path string) (*workspace, checkpoint) {
		t.Helper()
		w, c, e := openWorkspace(path)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(w.close)
		return w, c
	}
	a, blank := open(cwd)
	if len(blank.Tabs) != 0 {
		t.Fatal("new directory restored unrelated tabs")
	}
	first, second := newID(), newID()
	state := checkpoint{Version: 1, Tabs: []string{first, second}, Active: second, Sidebar: true}
	if err := a.save(state); err != nil {
		t.Fatal(err)
	}
	same := cwd
	if runtime.GOOS == "windows" {
		same = strings.ToUpper(cwd)
	}
	b, blank := open(same)
	if len(blank.Tabs) != 0 || b.file == a.file || !b.ownedElsewhere(first) {
		t.Fatal("duplicate window", blank)
	}
	if err := b.save(checkpoint{Version: 1, Tabs: []string{newID()}}); err != nil {
		t.Fatal(err)
	}
	a.close()
	if b.ownedElsewhere(first) {
		t.Fatal("lock survived close")
	}
	c, got := open(cwd)
	if !reflect.DeepEqual(got, state) || c.file != a.file {
		t.Fatal("restore", got)
	}
	other, empty := open(root)
	if len(empty.Tabs) != 0 || filepath.Dir(other.file) == filepath.Dir(a.file) {
		t.Fatal("project isolation")
	}
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(root, "profile"))
	prof, _ := open(cwd)
	if filepath.Dir(prof.file) == filepath.Dir(a.file) {
		t.Fatal("profile isolation")
	}
}
func TestStateAndDormantRemoval(t *testing.T) {
	file := filepath.Join(t.TempDir(), "slot.json")
	s := &workspace{file: file}
	one, two := newID(), newID()
	if err := s.save(checkpoint{Version: 1, Active: "broken", Tabs: []string{"--restore", one, one, two, "../invalid"}}); err != nil {
		t.Fatal(err)
	}
	saved := loadCheckpoint(file)
	if len(saved.Tabs) != 2 || saved.Active != one {
		t.Fatal(saved)
	}
	first := &tab{id: one, label: label{name: "private heading"}}
	second := &tab{id: two, dormant: true}
	a := &app{tabs: []*tab{first, second}, storage: s, active: first}
	a.requestClose(1)
	b, err := os.ReadFile(file)
	if err != nil || !json.Valid(b) || strings.Contains(string(b), "private heading") || strings.Contains(string(b), two) {
		t.Fatal("layout", string(b))
	}
	if e := os.WriteFile(file, []byte("bad checkpoint"), 0600); e != nil {
		t.Fatal(e)
	}
	if len(loadCheckpoint(file).Tabs) != 0 {
		t.Fatal("corruption not ignored")
	}
}

func TestShortcutStreams(t *testing.T) {
	s := "hi\x11x\x1bb\x1b[200~\x11\x1bb\x1b[201~\x1b[113;5u"
	for size := 1; size <= len(s); size++ {
		var k parser
		var r recorder
		for start := 0; start < len(s); start += size {
			k.feed(&r, []byte(s[start:min(len(s), start+size)]))
		}
		if r.input.String() != "hix\x11\x1bb" || !reflect.DeepEqual(r.events, []int{recentTab, toggleSidebar, recentTab}) {
			t.Fatalf("input %v events %v", r.input.String(), r.events)
		}
	}
}
func TestCycleAndSidebarHitTargets(t *testing.T) {
	a := &app{folder: "中文项目", total: 120, h: 24, w: 120}
	for i := 0; i < 3; i++ {
		vt := cvt.NewEmulator(120, 24)
		defer vt.Close()
		a.tabs = append(a.tabs, &tab{id: newID(), vt: vt, label: label{name: fmt.Sprint("session", i)}})
		a.selectTab(i)
	}
	a.switchRecent()
	if a.current != 1 {
		t.Fatal(a.current)
	}
	a.switchRecent()
	if a.current != 0 {
		t.Fatal(a.current)
	}
	a.cycleUntil = time.Time{}
	a.switchRecent()
	if a.current != 1 {
		t.Fatal(a.current)
	}
	a.side = sidebar{open: true, width: panelWidth(true, 120)}
	var b strings.Builder
	a.paintPanel(&b)
	for _, line := range a.side.frames {
		if ansi.StringWidth(line) != a.side.width {
			t.Fatalf("sidebar width %d (%q)", ansi.StringWidth(line), ansi.Strip(line))
		}
	}
	a.pointer(pointer{0, 5, 4, false})
	a.pointer(pointer{0, 5, 4, true})
	if a.current != 0 {
		t.Fatal("wrong tab", a.current)
	}
	p := pointer{0, 37, 4, false}
	if a.panelMouse(&p) || p.x != 7 {
		t.Fatal("content coordinate", p)
	}
	if panelWidth(true, 70) != 70 || panelWidth(false, 100) != 0 {
		t.Fatal("responsive layout")
	}
}
