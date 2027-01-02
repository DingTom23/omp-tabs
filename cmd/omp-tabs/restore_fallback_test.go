package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func newRestoreFallbackApp(t *testing.T, file string) *app {
	t.Helper()
	return &app{
		storage:    &workspace{file: file},
		exe:        os.Args[0],
		controlDir: t.TempDir(),
		config:     filepath.Join(t.TempDir(), "omp-tabs.yml"),
		events:     make(chan event, 64),
		w:          80, h: 24, total: 80,
	}
}

func holdOtherWindow(t *testing.T, dir string, tabs ...string) (*os.File, string) {
	t.Helper()
	file := filepath.Join(dir, "window-2.json")
	lock, err := lockSlot(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	data, err := json.Marshal(checkpoint{Version: 1, Tabs: tabs, Active: tabs[0]})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return lock, file
}

func TestRestoreFallbackWhenSelectedTabIsOwnedElsewhere(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	dir := t.TempDir()
	ownedID, freeID := newID(), newID()
	holdOtherWindow(t, dir, ownedID)
	saved := checkpoint{Version: 1, Tabs: []string{ownedID, freeID}, Active: ownedID}

	a := newRestoreFallbackApp(t, filepath.Join(dir, "window-1.json"))
	if err := a.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if len(a.tabs) != 2 || a.tabs[0].id != ownedID || a.tabs[1].id != freeID {
		t.Fatalf("layout changed: %+v", a.tabs)
	}
	if !a.tabs[0].dormant || a.tabs[0].id != ownedID {
		t.Fatalf("owned tab was started/stolen: %+v", a.tabs[0])
	}
	if a.active != a.tabs[1] || a.tabs[1].dormant || a.serial != 1 {
		t.Fatalf("did not fall back to the available tab: active=%v serial=%d", a.active, a.serial)
	}
	if !strings.Contains(a.notice, "另一个窗口") {
		t.Fatalf("owned fallback notice = %q", a.notice)
	}
	// The checkpoint keeps the locked tab and the user's original favourite
	// active selection is still recoverable from the saved layout.
	var persisted checkpoint
	data, err := os.ReadFile(a.storage.file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(persisted.Tabs, saved.Tabs) {
		t.Fatalf("saved tabs = %v, want %v", persisted.Tabs, saved.Tabs)
	}
	if persisted.Active != freeID {
		t.Fatalf("active = %q, want running fallback %q", persisted.Active, freeID)
	}
	// A second launch with the saved layout can retry once the owned tab is free.
	// Restore the original preferred active to verify the tab was never lost.
	retry := saved
	retry.Active = ownedID
	b := newRestoreFallbackApp(t, filepath.Join(dir, "window-3.json"))
	if err := b.restore(retry); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(b)
	if b.active == nil || b.active.id != freeID || !b.tabs[0].dormant {
		t.Fatalf("retry while still owned: active=%v tabs=%+v", b.active, b.tabs)
	}
}

func TestRestoreFallbackWhenSelectedTabStartFails(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	dir := t.TempDir()
	busyID, freeID := newID(), newID()
	// Hold the session claim, but not a window slot: restore tries to start
	// the selected tab and fails with a busy lock, then must try the next tab.
	sessionLock, err := lockSlot(filepath.Join(dir, "session-"+busyID))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sessionLock.Close() })

	saved := checkpoint{Version: 1, Tabs: []string{busyID, freeID}, Active: busyID}
	a := newRestoreFallbackApp(t, filepath.Join(dir, "window-1.json"))
	ownerLock, err := lockSlot(a.storage.file)
	if err != nil {
		t.Fatal(err)
	}
	a.storage.lock = ownerLock
	t.Cleanup(func() { _ = ownerLock.Close() })
	if err := a.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if len(a.tabs) != 2 || !a.tabs[0].dormant || !a.tabs[0].failed {
		t.Fatalf("failed selected tab not kept dormant: %+v", a.tabs)
	}
	if a.active != a.tabs[1] || a.tabs[1].dormant || a.serial != 1 {
		t.Fatalf("did not fall back after busy start: active=%v serial=%d", a.active, a.serial)
	}
	if !strings.Contains(a.notice, "锁忙") && !strings.Contains(a.notice, "占用") {
		t.Fatalf("busy start notice = %q", a.notice)
	}
	persisted := loadCheckpoint(a.storage.file)
	if !slices.Equal(persisted.Tabs, saved.Tabs) || persisted.Active != freeID {
		t.Fatalf("persisted layout = %+v", persisted)
	}
}

func TestRestoreOwnershipIOErrorIsDistinctAndPreservesLayout(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	dir := t.TempDir()
	ioID, freeID := newID(), newID()
	// A directory at window-2.json.lock makes lockSlot fail with an I/O error
	// (not a busy lock), after the window lists the tab in its checkpoint.
	otherFile := filepath.Join(dir, "window-2.json")
	if err := os.WriteFile(otherFile, []byte(`{"version":1,"tabs":["`+ioID+`"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(otherFile+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	saved := checkpoint{Version: 1, Tabs: []string{ioID, freeID}, Active: ioID}
	a := newRestoreFallbackApp(t, filepath.Join(dir, "window-1.json"))
	if err := a.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if !a.tabs[0].dormant || a.tabs[0].failed != true {
		t.Fatalf("I/O-failed tab state = %+v", a.tabs[0])
	}
	if a.active != a.tabs[1] || a.tabs[1].dormant {
		t.Fatalf("did not fall back from ownership I/O error: active=%v", a.active)
	}
	if !strings.Contains(a.notice, "I/O") || strings.Contains(a.notice, "另一个窗口") {
		t.Fatalf("I/O error notice = %q", a.notice)
	}
	persisted := loadCheckpoint(a.storage.file)
	if !slices.Equal(persisted.Tabs, saved.Tabs) {
		t.Fatalf("layout lost after I/O error: %v", persisted.Tabs)
	}
	// Removing the bad lock lets a later retry start the tab.
	if err := os.Remove(otherFile + ".lock"); err != nil {
		t.Fatal(err)
	}
	a.selectTab(0)
	// selectTab returns no error, but should now start the tab (or fail on the
	// test binary); check ownership directly and via a fresh retry window.
	if owned, err := a.storage.ownerElsewhere(ioID); err != nil || owned {
		t.Fatalf("ownership after clearing I/O error: owned=%v err=%v", owned, err)
	}
	b := newRestoreFallbackApp(t, filepath.Join(dir, "window-3.json"))
	if err := b.restore(checkpoint{Version: 1, Tabs: []string{ioID}, Active: ioID}); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(b)
	if b.active != b.tabs[0] || b.tabs[0].dormant {
		t.Fatalf("retry failed after I/O error cleared: %+v", b.tabs[0])
	}
}

func TestRestoreAllBlockedKeepsLayoutAndOpensFreshTab(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	dir := t.TempDir()
	one, two := newID(), newID()
	holdOtherWindow(t, dir, one, two)
	saved := checkpoint{Version: 1, Tabs: []string{one, two}, Active: two}
	a := newRestoreFallbackApp(t, filepath.Join(dir, "window-1.json"))
	if err := a.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if len(a.tabs) != 3 {
		t.Fatalf("tabs = %d, want 2 placeholders + fresh tab", len(a.tabs))
	}
	if a.tabs[0].id != one || a.tabs[1].id != two || !a.tabs[0].dormant || !a.tabs[1].dormant {
		t.Fatalf("locked placeholders changed: %+v", a.tabs)
	}
	if a.active != a.tabs[2] || a.tabs[2].dormant || a.tabs[2].id == one || a.tabs[2].id == two {
		t.Fatalf("fresh fallback tab not active: %+v", a.active)
	}
	if !strings.Contains(a.notice, "另一个窗口") {
		t.Fatalf("all-blocked notice = %q", a.notice)
	}
	persisted := loadCheckpoint(a.storage.file)
	if len(persisted.Tabs) != 3 || persisted.Tabs[0] != one || persisted.Tabs[1] != two {
		t.Fatalf("all-blocked layout = %+v", persisted)
	}
}

func TestRestoreAllStartFailuresReturnErrorAndPreserveLayout(t *testing.T) {
	dir := t.TempDir()
	one, two := newID(), newID()
	lock1, err := lockSlot(filepath.Join(dir, "session-"+one))
	if err != nil {
		t.Fatal(err)
	}
	defer lock1.Close()
	lock2, err := lockSlot(filepath.Join(dir, "session-"+two))
	if err != nil {
		t.Fatal(err)
	}
	defer lock2.Close()
	saved := checkpoint{Version: 1, Tabs: []string{one, two}, Active: one}
	file := filepath.Join(dir, "window-1.json")
	original, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}
	a := newRestoreFallbackApp(t, file)
	ownerLock, err := lockSlot(file)
	if err != nil {
		t.Fatal(err)
	}
	a.storage.lock = ownerLock
	t.Cleanup(func() { _ = ownerLock.Close() })
	if err := a.restore(saved); err == nil {
		t.Fatal("restore succeeded when every candidate was locked")
	}
	defer cleanupSpawnedTabs(a)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	persisted := loadCheckpoint(file)
	if string(data) != string(original) || !slices.Equal(persisted.Tabs, saved.Tabs) || persisted.Active != saved.Active {
		t.Fatalf("failed restore overwrote original checkpoint: %+v", persisted)
	}
}
