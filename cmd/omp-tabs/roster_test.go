package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRosterWriteDedupUpdateAndRemove(t *testing.T) {
	dir := t.TempDir()
	a := &app{
		controlDir: dir,
		folder:     "omp-tabs",
		tabs: []*tab{
			{id: "buddy-uuid", channel: filepath.Join(dir, "4.close"), label: label{number: 0, customName: "Buddy", buddy: true}, process: &os.Process{Pid: 100}},
			{id: "tab-1", channel: filepath.Join(dir, "5.close"), label: label{number: 1, customName: "登录鉴权", name: "Auth Flow"}, process: &os.Process{Pid: 201}},
			{id: "tab-2", label: label{number: 2, name: "Reverse Engineering Research"}, dormant: true, process: &os.Process{Pid: 202}},
		},
	}

	a.writeRoster()
	path := filepath.Join(dir, rosterFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read roster.json: %v", err)
	}
	var doc rosterDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal roster.json: %v", err)
	}
	if doc.Version != 1 || doc.Folder != "omp-tabs" || len(doc.Tabs) != 3 {
		t.Fatalf("unexpected roster doc: %+v", doc)
	}
	if !doc.Tabs[0].Buddy || doc.Tabs[0].Number != 0 || doc.Tabs[0].PID != 100 || doc.Tabs[0].Serial != 4 {
		t.Fatalf("unexpected buddy entry: %+v", doc.Tabs[0])
	}
	if doc.Tabs[1].Number != 1 || doc.Tabs[1].Name != "登录鉴权" || doc.Tabs[1].PID != 201 || doc.Tabs[1].Serial != 5 {
		t.Fatalf("unexpected tab 1 entry: %+v", doc.Tabs[1])
	}
	if !doc.Tabs[2].Dormant || doc.Tabs[2].PID != 0 || doc.Tabs[2].Number != 2 || doc.Tabs[2].Serial != 0 {
		t.Fatalf("dormant tab must publish pid 0: %+v", doc.Tabs[2])
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected temp file removed after write, got %v", err)
	}

	// Identical state is deduplicated (does not rewrite roster).
	firstInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	a.writeRoster()
	secondInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !firstInfo.ModTime().Equal(secondInfo.ModTime()) {
		t.Fatalf("expected dedup to skip rewriting unchanged roster")
	}

	// Rename & renumber update the file.
	a.tabs[1].customName = "Auth"
	a.tabs = []*tab{a.tabs[0], a.tabs[2], a.tabs[1]}
	a.renumberTabs()
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc = rosterDoc{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Tabs[1].ID != "tab-2" || doc.Tabs[1].Number != 1 {
		t.Fatalf("expected tab-2 renumbered to 1, got %+v", doc.Tabs[1])
	}
	if doc.Tabs[2].ID != "tab-1" || doc.Tabs[2].Number != 2 || doc.Tabs[2].Name != "Auth" {
		t.Fatalf("expected tab-1 renumbered to 2 with custom name Auth, got %+v", doc.Tabs[2])
	}

	a.removeRoster()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected roster.json removed, got %v", err)
	}
}

func TestRosterNoOpWithoutControlDirOrWhileBooting(t *testing.T) {
	a := &app{tabs: []*tab{{id: "tab-1", label: label{number: 1}}}}
	a.writeRoster()
	a.removeRoster()

	dir := t.TempDir()
	b := &app{controlDir: dir, booting: true, tabs: []*tab{{id: "tab-1", label: label{number: 1}}}}
	b.writeRoster()
	if _, err := os.Stat(filepath.Join(dir, rosterFile)); !os.IsNotExist(err) {
		t.Fatalf("expected no roster while booting, got %v", err)
	}
}
