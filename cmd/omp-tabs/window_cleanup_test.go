package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"charm.land/cvt"
)

func writeFixtureFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func fixtureExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// unusedPID returns a PID that cannot belong to a running process on either
// Unix (above pid_max) or Windows (no such process).
func unusedPID() int { return 0x7ffffff0 }

func startPlainSleepChild(t *testing.T) *tab {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRetireProcessFixture$")
	cmd.Env = append(os.Environ(), "OMP_TABS_RETIRE_ROLE=sleep")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	tb := &tab{process: cmd.Process, done: make(chan struct{})}
	recordProcessIdentity(tb)
	go func() {
		_ = cmd.Wait()
		close(tb.done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		select {
		case <-tb.done:
		case <-time.After(3 * time.Second):
		}
	})
	return tb
}

// TestCleanupControlDirRemovesKnownNames checks the directory cleaner itself:
// it removes every generated name, is idempotent, and leaves unrecognised
// files, nested directories and symlinks in place instead of deleting user
// data.
func TestCleanupControlDirRemovesKnownNames(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, controlDirPrefix+"owned")
	session := newID()
	names := []string{
		"7.close", "7.close.theme", "7.close.theme.tmp", "7.close.theme.tmp-12-ab",
		"7.close.model", "7.close.model.tmp-99-xyz", "7.close.buddy", "7.close.buddy.tmp",
		"7.close.buddy." + session, "7.close.buddy." + session + ".tmp",
		"7.close.buddy-mcp", "7.close.buddy-mcp.read", "7.close.buddy-mcp.tmp",
		"7.close.mcp", "7.close.mcp.read", "7.close.mcp-state", "7.close.mcp-sync",
		"7.close.open", "7.close.state", "7.close.state.tmp", "7.close.subs",
		"7.close.look", "7.close.look.read", "7.close.fold", "7.close.fold.read",
		"7.close.cue", "7.close.cue.tmp", "7.close.cards", "7.close.cards.tmp",
		"7.close.list", "7.close.catalog", "7.close.insert", "7.close.insert.read",
		"7.close.role", "7.close.id", "7.close.history", "7.close.toggle",
		"7.close.watch", "7.close.activity", "7.close.peek", "7.close.query",
		"7.close.answer", "7.close.tree", "7.close.library",
		"7.close.subcmd.1", "7.close.subcmd.2",
		"omp-overlay-one-at-a-time.yml", "omp-overlay-one-at-a-time.yml.tmp",
		"omp-overlay-all.yml",
		"roster.json", "roster.json.tmp", "owner.json", "owner.json.tmp", ".lock",
		"admin.sock", "admin.sock.tmp",
	}
	for _, name := range names {
		writeFixtureFile(t, filepath.Join(dir, name), "x")
	}
	if !cleanupControlDir(dir) {
		t.Fatal("cleanupControlDir reported failure for a clean control directory")
	}
	if fixtureExists(dir) {
		t.Fatal("cleanupControlDir left an empty control directory behind")
	}
	if !cleanupControlDir(dir) {
		t.Fatal("second cleanupControlDir call must be idempotent")
	}

	// Unrecognised entries must keep both themselves and the directory.
	foreign := filepath.Join(dir, "notes.txt")
	nested := filepath.Join(dir, "nested")
	writeFixtureFile(t, foreign, "keep")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, filepath.Join(dir, "1.close.theme"), "x")
	if cleanupControlDir(dir) {
		t.Fatal("cleanupControlDir claimed success with foreign entries present")
	}
	if !fixtureExists(foreign) || !fixtureExists(nested) {
		t.Fatal("cleanupControlDir removed an unrecognised entry")
	}
	if fixtureExists(filepath.Join(dir, "1.close.theme")) {
		t.Fatal("cleanupControlDir did not remove a known file beside foreign entries")
	}
	// A directory name without the prefix is never touched by the stale sweep
	// variant.
	plain := t.TempDir()
	writeFixtureFile(t, filepath.Join(plain, "1.close.theme"), "x")
	if cleanupControlDir(plain) {
		t.Fatal("cleanupControlDir accepted a directory without the launcher prefix")
	}
	if !fixtureExists(filepath.Join(plain, "1.close.theme")) {
		t.Fatal("cleanupControlDir touched a directory without the launcher prefix")
	}
}

// TestOwnWindowCleanupRemovesCompleteControlSurface checks normal exit cleanup:
// every generated file is removed, a sibling live window's directory and
// unrecognised files survive, and repeated cleanup is idempotent.
func TestOwnWindowCleanupRemovesCompleteControlSurface(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, controlDirPrefix+"own")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, controlDirPrefix+"sibling")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}

	session := newID()
	channel := filepath.Join(dir, "7.close")
	files := []string{
		channel, channel + ".theme", channel + ".theme.tmp-1-a",
		channel + ".model", channel + ".buddy-mcp", channel + ".buddy-mcp.read",
		channel + ".mcp", channel + ".state", channel + ".subs", channel + ".look",
		channel + ".fold", channel + ".cue", channel + ".id", channel + ".role",
		channel + ".buddy", channel + ".buddy." + session, channel + ".subcmd.1",
		filepath.Join(dir, "omp-overlay-all.yml"),
		filepath.Join(dir, "omp-overlay-all.yml.tmp"),
		filepath.Join(dir, "roster.json"), filepath.Join(dir, "owner.json"),
		filepath.Join(dir, "admin.sock"),
	}
	for _, file := range files {
		writeFixtureFile(t, file, "x")
	}
	siblingFile := filepath.Join(other, "1.close.theme")
	writeFixtureFile(t, siblingFile, "live")
	siblingOwner := filepath.Join(other, ownerFile)
	writeFixtureFile(t, siblingOwner, `{"v":1,"pid":999990,"started":1}`)
	foreign := filepath.Join(dir, "not-a-control-file.txt")
	writeFixtureFile(t, foreign, "user data")

	tb := &tab{id: session, channel: channel, ownerDir: dir}
	a := &app{controlDir: dir, tabs: []*tab{tb}, active: tb}

	a.cleanup()
	for _, file := range files {
		if fixtureExists(file) {
			t.Fatalf("control file survived cleanup: %s", file)
		}
	}
	if !fixtureExists(siblingFile) || !fixtureExists(siblingOwner) {
		t.Fatal("cleanup removed a sibling window's control files")
	}
	if !fixtureExists(foreign) || !fixtureExists(dir) {
		t.Fatal("cleanup removed an unrecognised file or its directory")
	}
	a.cleanup()
	if !fixtureExists(siblingFile) || !fixtureExists(foreign) {
		t.Fatal("second cleanup removed protected files")
	}

	// Once the foreign file is gone, cleanup removes the directory too.
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	a.cleanup()
	if fixtureExists(dir) {
		t.Fatal("cleanup left an empty control directory behind")
	}
	a.cleanup()
	if fixtureExists(dir) {
		t.Fatal("second cleanup failed on an already removed directory")
	}
}

// TestPublishLivePendingRosterKeepsSurvivingChild verifies that a tab process
// which outlived its launcher keeps its real roster identity, so the next
// launch preserves the control directory, and cleanup removes everything once
// the process is gone.
func TestPublishLivePendingRosterKeepsSurvivingChild(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, controlDirPrefix+"livechild")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	channel := filepath.Join(dir, "3.close")
	writeFixtureFile(t, channel+".theme", "x")
	child := startPlainSleepChild(t)
	child.id = newID()
	child.channel = channel
	child.label = label{number: 1}
	child.ownerDir = dir

	a := &app{controlDir: dir, controlStarted: selfProcessStart(), tabs: []*tab{child}, active: child}
	_ = a
	a.publishLivePendingRoster([]*tab{child})
	doc, ok := readRosterFile(dir)
	if !ok || len(doc.Tabs) != 1 {
		t.Fatalf("roster after surviving child = %+v (ok=%v)", doc, ok)
	}
	entry := doc.Tabs[0]
	if entry.Dormant || entry.PID != child.process.Pid || entry.Serial != 3 || entry.Started == 0 {
		t.Fatalf("surviving roster entry lost its identity: %+v", entry)
	}

	// A second launcher scanning stale directories must keep this directory
	// while the child is alive.
	writeFixtureFile(t, filepath.Join(dir, ownerFile), `{"v":1,"pid":`+itoa64(int64(unusedPID()))+`,"started":1}`)
	reclaimStaleControlDirs(root, os.Getpid(), "")
	if !fixtureExists(channel + ".theme") {
		t.Fatal("stale sweep removed files of a live child tab")
	}

	// Once the child exits, cleanup removes the directory and its files.
	_ = child.process.Kill()
	select {
	case <-child.done:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture child did not exit")
	}
	a.cleanup()
	if fixtureExists(dir) {
		t.Fatal("cleanup left the control directory of an exited child")
	}
}

// TestContainsTabControlFiles checks the safety predicate accepts generated
// names and rejects unrelated or traversal-shaped names.
func TestContainsTabControlFiles(t *testing.T) {
	good := []string{
		"1.close", "12.close.theme", "12.close.theme.tmp-42-abcd",
		"12.close.buddy", "12.close.buddy-mcp", "12.close.buddy-mcp.read",
		"12.close.subcmd.3", "12.close.mcp.read", "12.close.look.read",
		"omp-overlay-all.yml", "omp-overlay-all.yml.tmp",
		"roster.json", "roster.json.tmp", "owner.json", ".lock", "admin.sock",
	}
	for _, name := range good {
		if !safeControlEntry(name) {
			t.Errorf("safeControlEntry(%q) = false, want true", name)
		}
	}
	bad := []string{
		"", "notes.txt", "12.close.evil", "12.close.buddy.not-a-uuid",
		"12.close.subcmd.x", "12.close..theme", "../1.close.theme",
		"1.close.theme/../../x", "omp-overlay-all.yaml", "roster.json.tmp-1",
	}
	for _, name := range bad {
		if safeControlEntry(name) {
			t.Errorf("safeControlEntry(%q) = true, want false", name)
		}
	}
}

// TestExitedCrashMarksRosterDormant verifies the abnormal-exit path persists a
// dormant placeholder with PID/serial cleared while a live sibling keeps its
// real identity.
func TestExitedCrashMarksRosterDormant(t *testing.T) {
	dir := t.TempDir()
	child := startPlainSleepChild(t)
	live := &tab{
		id: newID(), channel: filepath.Join(dir, "1.close"), label: label{number: 1},
		process: child.process, done: child.done, processStarted: child.processStarted,
		vt: cvt.NewEmulator(20, 5),
	}
	crashed := &tab{
		id: newID(), channel: filepath.Join(dir, "2.close"), label: label{number: 2},
		process: &os.Process{Pid: unusedPID()}, done: make(chan struct{}), processStarted: time.Now(),
		vt: cvt.NewEmulator(20, 5),
	}
	close(crashed.done)
	a := &app{controlDir: dir, tabs: []*tab{live, crashed}, active: live, w: 80, h: 24, total: 80}
	a.exited(crashed, errors.New("exit status 1"))

	if len(a.tabs) != 2 || !a.tabs[1].dormant {
		t.Fatalf("crashed tab did not stay as a dormant placeholder: %+v", a.tabs)
	}
	doc, ok := readRosterFile(dir)
	if !ok || len(doc.Tabs) != 2 {
		t.Fatalf("roster after crash = %+v (ok=%v)", doc, ok)
	}
	var dormant, alive *rosterEntry
	for i := range doc.Tabs {
		if doc.Tabs[i].ID == crashed.id {
			dormant = &doc.Tabs[i]
		}
		if doc.Tabs[i].ID == live.id {
			alive = &doc.Tabs[i]
		}
	}
	if dormant == nil || !dormant.Dormant || dormant.PID != 0 || dormant.Serial != 0 || dormant.Started != 0 {
		t.Fatalf("crashed roster entry kept stale runtime fields: %+v", dormant)
	}
	if alive == nil || alive.Dormant || alive.PID != child.process.Pid || alive.Serial != 1 || alive.Started == 0 {
		t.Fatalf("live roster entry was damaged: %+v", alive)
	}
}

// TestRosterIntegrationCrashAndRestart simulates a launcher crash (dead owner
// and stale roster entries), verifies reconciliation clears PID/serial and
// marks entries dormant, and that the next startup sweep removes the dead
// directory. It also checks reconciliation is idempotent.
func TestRosterIntegrationCrashAndRestart(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, controlDirPrefix+"crash")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, filepath.Join(dir, ownerFile), `{"v":1,"pid":`+itoa64(int64(unusedPID()))+`,"started":1}`)
	doc := rosterDoc{Version: 1, Folder: "p", Tabs: []rosterEntry{
		{Number: 1, ID: newID(), PID: unusedPID(), Serial: 4, Started: 123},
		{Number: 2, ID: newID(), Dormant: true, PID: unusedPID(), Serial: 5},
	}}
	data, _ := json.Marshal(doc)
	writeFixtureFile(t, filepath.Join(dir, rosterFile), string(data))
	writeFixtureFile(t, filepath.Join(dir, "4.close.theme"), "stale")
	writeFixtureFile(t, filepath.Join(dir, "5.close.model"), "stale")

	a := &app{controlDir: dir}
	a.reconcileStaleRoster()
	reconciled, ok := readRosterFile(dir)
	if !ok || len(reconciled.Tabs) != 2 {
		t.Fatalf("reconciled roster = %+v (ok=%v)", reconciled, ok)
	}
	for _, entry := range reconciled.Tabs {
		if !entry.Dormant || entry.PID != 0 || entry.Serial != 0 || entry.Started != 0 {
			t.Fatalf("stale roster entry not cleared: %+v", entry)
		}
	}
	before, _ := os.ReadFile(filepath.Join(dir, rosterFile))
	a.reconcileStaleRoster()
	after, _ := os.ReadFile(filepath.Join(dir, rosterFile))
	if string(before) != string(after) {
		t.Fatal("reconcileStaleRoster rewrote an already-clean roster")
	}

	reclaimStaleControlDirs(root, os.Getpid(), "")
	if fixtureExists(dir) {
		t.Fatal("stale crash control directory was not removed")
	}
}

// TestPIDReuseIsNotMistakenForLiveTab verifies a live unrelated process
// occupying an old PID neither keeps a stale tab alive nor gets touched, and
// a matching start time still keeps a genuinely live managed tab.
func TestPIDReuseIsNotMistakenForLiveTab(t *testing.T) {
	dir := t.TempDir()
	oldStart := time.Now().Add(-24 * time.Hour)
	doc := rosterDoc{Version: 1, Tabs: []rosterEntry{{
		Number: 1, ID: newID(), PID: os.Getpid(), Serial: 9, Started: oldStart.UnixNano(),
	}}}
	data, _ := json.Marshal(doc)
	writeFixtureFile(t, filepath.Join(dir, rosterFile), string(data))

	a := &app{controlDir: dir}
	a.reconcileStaleRoster()
	got, ok := readRosterFile(dir)
	if !ok || len(got.Tabs) != 1 {
		t.Fatalf("roster = %+v (ok=%v)", got, ok)
	}
	entry := got.Tabs[0]
	if !entry.Dormant || entry.PID != 0 || entry.Serial != 0 {
		t.Fatalf("PID-reused entry was kept live: %+v", entry)
	}
	if alive, _ := pidAliveExact(os.Getpid()); !alive {
		t.Fatal("live unrelated process disappeared during roster reconciliation")
	}

	matchingStart, okStart := processStartTime(os.Getpid())
	if !okStart {
		t.Skip("process start time unavailable on this platform")
	}
	doc = rosterDoc{Version: 1, Tabs: []rosterEntry{{
		Number: 1, ID: newID(), PID: os.Getpid(), Serial: 10, Started: matchingStart.UnixNano(),
	}}}
	data, _ = json.Marshal(doc)
	writeFixtureFile(t, filepath.Join(dir, rosterFile), string(data))
	a.reconcileStaleRoster()
	got, ok = readRosterFile(dir)
	if !ok || got.Tabs[0].Dormant || got.Tabs[0].PID != os.Getpid() || got.Tabs[0].Serial != 10 {
		t.Fatalf("live matching tab was wrongly reconciled: %+v (ok=%v)", got, ok)
	}
}

// TestReclaimStaleDirsProtectsActiveAndUnidentified checks the startup sweep:
// only directories with a proven-dead owner and no surviving managed tab are
// removed. A live owner, an ownerless legacy directory and a mixed directory
// with a live child all survive; dead serial files in the mixed directory are
// reclaimed.
func TestReclaimStaleDirsProtectsActiveAndUnidentified(t *testing.T) {
	root := t.TempDir()
	mk := func(name string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dead := mk(controlDirPrefix + "dead")
	writeFixtureFile(t, filepath.Join(dead, ownerFile), `{"v":1,"pid":`+itoa64(int64(unusedPID()))+`,"started":1}`)
	writeFixtureFile(t, filepath.Join(dead, "1.close.theme"), "x")

	liveOwner := mk(controlDirPrefix + "liveowner")
	start, okStart := processStartTime(os.Getpid())
	if !okStart {
		start = time.Now()
	}
	ownerDoc, _ := json.Marshal(controlOwner{Version: 1, PID: os.Getpid(), Started: start.UnixNano()})
	writeFixtureFile(t, filepath.Join(liveOwner, ownerFile), string(ownerDoc))
	writeFixtureFile(t, filepath.Join(liveOwner, "1.close.theme"), "x")

	legacy := mk(controlDirPrefix + "legacy")
	writeFixtureFile(t, filepath.Join(legacy, "1.close.theme"), "x")

	liveChild := mk(controlDirPrefix + "livechild")
	writeFixtureFile(t, filepath.Join(liveChild, ownerFile), `{"v":1,"pid":`+itoa64(int64(unusedPID()))+`,"started":1}`)
	writeFixtureFile(t, filepath.Join(liveChild, "1.close.theme"), "dead serial")
	writeFixtureFile(t, filepath.Join(liveChild, "2.close.theme"), "live serial")
	deadID := newID()
	childDoc, _ := json.Marshal(rosterDoc{Version: 1, Tabs: []rosterEntry{
		{Number: 2, ID: deadID, PID: unusedPID(), Serial: 1, Started: 123},
		{Number: 1, ID: newID(), PID: os.Getpid(), Serial: 2},
	}})
	writeFixtureFile(t, filepath.Join(liveChild, rosterFile), string(childDoc))

	reclaimStaleControlDirs(root, os.Getpid(), "")
	if fixtureExists(dead) {
		t.Fatal("dead control directory was not reclaimed")
	}
	for _, keep := range []string{liveOwner, legacy} {
		if !fixtureExists(filepath.Join(keep, "1.close.theme")) {
			t.Fatalf("protected control directory was removed: %s", keep)
		}
	}
	if !fixtureExists(filepath.Join(liveChild, "2.close.theme")) {
		t.Fatal("live child's control file was removed")
	}
	if fixtureExists(filepath.Join(liveChild, "1.close.theme")) {
		t.Fatal("dead sibling serial file was not reclaimed in a mixed directory")
	}
	if !fixtureExists(liveChild) {
		t.Fatal("directory with a live child was removed")
	}
	// The dead sibling entry in the preserved directory must be marked
	// dormant while the live entry keeps its identity.
	repaired, ok := readRosterFile(liveChild)
	if !ok || len(repaired.Tabs) != 2 {
		t.Fatalf("mixed roster after sweep = %+v (ok=%v)", repaired, ok)
	}
	for _, entry := range repaired.Tabs {
		if entry.ID == deadID {
			if !entry.Dormant || entry.PID != 0 || entry.Serial != 0 || entry.Started != 0 {
				t.Fatalf("dead sibling roster entry not reconciled: %+v", entry)
			}
		} else if entry.Dormant || entry.PID != os.Getpid() || entry.Serial != 2 {
			t.Fatalf("live roster entry damaged by sweep: %+v", entry)
		}
	}
}

// TestStaleLockCleanupKeepsHeldLocks verifies stale window/session lock files
// are removed when unlocked while live lock holders stay untouched.
func TestStaleLockCleanupKeepsHeldLocks(t *testing.T) {
	dir := t.TempDir()
	windowStale := filepath.Join(dir, "window-2.json")
	writeFixtureFile(t, windowStale+".lock", "")
	writeFixtureFile(t, windowStale+".presence", "{}")
	sessionStale := "session-" + newID()
	writeFixtureFile(t, filepath.Join(dir, sessionStale+".lock"), "")

	liveWindow := filepath.Join(dir, "window-1.json")
	liveLock, err := lockSlot(liveWindow)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = liveLock.Close() })
	liveSession := "session-" + newID()
	liveSessionLock, err := lockSlot(filepath.Join(dir, liveSession))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = liveSessionLock.Close() })

	cleanupStaleWindowLocks(dir, "")
	cleanupStaleSessionLocks(dir)

	for _, stale := range []string{windowStale + ".lock", windowStale + ".presence", filepath.Join(dir, sessionStale+".lock")} {
		if fixtureExists(stale) {
			t.Fatalf("stale lock leftover survived: %s", stale)
		}
	}
	if !fixtureExists(liveWindow + ".lock") {
		t.Fatal("live window lock file was removed")
	}
	if !fixtureExists(filepath.Join(dir, liveSession+".lock")) {
		t.Fatal("live session lock file was removed")
	}
	if f, err := lockSlot(liveWindow); err == nil {
		_ = f.Close()
		t.Fatal("live window lock was released by cleanup")
	}
	if f, err := lockSlot(filepath.Join(dir, liveSession)); err == nil {
		_ = f.Close()
		t.Fatal("live session lock was released by cleanup")
	}
}

// TestCleanupStaleSerialFilesPreservesLiveAndUnknown verifies serial cleanup
// removes only dead serial files and never touches live serials, roster files,
// queue overlays, or names the launcher did not generate.
func TestCleanupStaleSerialFilesPreservesLiveAndUnknown(t *testing.T) {
	dir := t.TempDir()
	names := []string{
		"2.close", "2.close.theme", "3.close", "3.close.model",
		"4.custom", "roster.json", "omp-overlay-all.yml",
	}
	for _, name := range names {
		writeFixtureFile(t, filepath.Join(dir, name), "x")
	}
	cleanupStaleSerialFiles(dir, map[int]bool{3: true})
	for _, gone := range []string{"2.close", "2.close.theme"} {
		if fixtureExists(filepath.Join(dir, gone)) {
			t.Fatalf("dead serial file survived: %s", gone)
		}
	}
	for _, keep := range []string{"3.close", "3.close.model", "4.custom", "roster.json", "omp-overlay-all.yml"} {
		if !fixtureExists(filepath.Join(dir, keep)) {
			t.Fatalf("protected file was removed: %s", keep)
		}
	}
}

// TestRestoreReconcilesRosterBeforePublishing ensures restore clears a stale
// roster left by a crash and does not republish stale PID/serial values.
func TestRestoreReconcilesRosterBeforePublishing(t *testing.T) {
	dir := t.TempDir()
	slot := filepath.Join(dir, "window-1.json")
	lock, err := lockSlot(slot)
	if err != nil {
		t.Fatal(err)
	}
	w := &workspace{file: slot, lock: lock}
	t.Cleanup(w.close)
	stale := rosterDoc{Version: 1, Tabs: []rosterEntry{{Number: 1, ID: newID(), PID: unusedPID(), Serial: 8, Started: 77}}}
	data, _ := json.Marshal(stale)
	writeFixtureFile(t, filepath.Join(dir, rosterFile), string(data))

	a := &app{
		controlDir: dir, storage: w, exe: filepath.Join(dir, "missing-omp"),
		w: 80, h: 24, total: 80,
	}
	saved := checkpoint{Version: 1, Tabs: []string{newID()}, Active: ""}
	_ = a.restore(saved)
	got, ok := readRosterFile(dir)
	if !ok {
		t.Fatal("restore left no readable roster")
	}
	if len(got.Tabs) != 1 {
		t.Fatalf("restore published %d roster entries, want 1", len(got.Tabs))
	}
	entry := got.Tabs[0]
	if !entry.Dormant || entry.PID != 0 || entry.Serial != 0 || entry.Started != 0 {
		t.Fatalf("restore left stale runtime fields: %+v", entry)
	}
}

// A .id switch updates the published roster immediately instead of waiting
// for the next unrelated title or layout change.
func TestPollPanelIDPublishesRoster(t *testing.T) {
	dir := t.TempDir()
	old := newID()
	newer := newID()
	tb := &tab{id: old, channel: filepath.Join(dir, "1.close"), attached: true}
	a := &app{tabs: []*tab{tb}, active: tb, controlDir: dir, folder: "proj"}
	a.writeRoster()
	if err := os.WriteFile(tb.channel+".id", []byte(newer), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if tb.id != newer {
		t.Fatalf("tab id = %q, want %q", tb.id, newer)
	}
	doc, ok := readRosterFile(dir)
	if !ok || len(doc.Tabs) != 1 || doc.Tabs[0].ID != newer {
		t.Fatalf("roster not republished after .id switch: ok=%v %+v", ok, doc)
	}
}

// A failed atomic rename must leave the destination untouched, keep the temp
// file, and retry on the next writeRoster instead of falling back to an
// in-place write that readers could observe half-written.
func TestWriteRosterRetriesAfterRenameFailure(t *testing.T) {
	dir := t.TempDir()
	tb := &tab{id: newID(), channel: filepath.Join(dir, "1.close"), attached: true}
	a := &app{tabs: []*tab{tb}, active: tb, controlDir: dir, folder: "proj"}
	// Make the destination un-renameable by occupying it with a directory.
	dst := filepath.Join(dir, rosterFile)
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dst, "keep")
	if err := os.WriteFile(sentinel, []byte("intact"), 0600); err != nil {
		t.Fatal(err)
	}
	a.writeRoster()
	if a.rosterLast != "" {
		t.Fatalf("failed write must not be remembered as published: %q", a.rosterLast)
	}
	if _, err := os.Stat(dst + ".tmp"); err != nil {
		t.Fatalf("temp roster should be kept for the next write: %v", err)
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "intact" {
		t.Fatalf("destination was modified in place: %q %v", b, err)
	}
	// Removing the blocker lets the next write succeed and publish valid JSON.
	if err := os.RemoveAll(dst); err != nil {
		t.Fatal(err)
	}
	a.writeRoster()
	doc, ok := readRosterFile(dir)
	if !ok || len(doc.Tabs) != 1 || doc.Tabs[0].ID != tb.id {
		t.Fatalf("retry after rename failure did not publish: ok=%v %+v", ok, doc)
	}
	if _, err := os.Stat(dst + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file left behind after successful retry: %v", err)
	}
}

func TestWriteRosterFileNeverWritesInPlace(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, rosterFile)
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if _, ok := writeRosterFile(dir, rosterDoc{Version: 1, Tabs: []rosterEntry{{ID: "a"}}}); ok {
		t.Fatal("writeRosterFile reported success while destination was a directory")
	}
	info, err := os.Stat(dst)
	if err != nil || !info.IsDir() {
		t.Fatalf("destination was replaced in place: %v %v", info, err)
	}
}
