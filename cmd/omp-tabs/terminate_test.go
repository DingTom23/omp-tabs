package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
)

var fixtureHeldLock *os.File

// TestRetireProcessFixture is a real child process (started in a PTY/ConPTY)
// that plays an OMP tab ignoring or answering its close channel.
func TestRetireProcessFixture(t *testing.T) {
	role := os.Getenv("OMP_TABS_RETIRE_ROLE")
	if role == "" {
		return
	}
	switch role {
	case "sleep":
		ignoreTerminationSignals()
		time.Sleep(30 * time.Second)
	case "close-responder":
		channel := os.Getenv("OMP_TABS_RETIRE_CHANNEL")
		marker := os.Getenv("OMP_TABS_RETIRE_CONFIRMED")
		acked := false
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if b, err := os.ReadFile(channel); err == nil {
				s := string(b)
				if !acked && strings.HasPrefix(s, "close ") {
					if err := os.WriteFile(channel, []byte("working"), 0600); err != nil {
						t.Fatal(err)
					}
					acked = true
				} else if strings.HasPrefix(s, "confirm ") {
					if err := os.WriteFile(marker, []byte("confirmed"), 0600); err != nil {
						t.Fatal(err)
					}
					os.Exit(0)
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("close responder timed out")
	case "tree-parent":
		ignoreTerminationSignals()
		trigger := os.Getenv("OMP_TABS_RETIRE_TRIGGER")
		ready := os.Getenv("OMP_TABS_RETIRE_READY")
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(trigger); err == nil {
				break
			}
			if !time.Now().Before(deadline) {
				t.Fatal("tree trigger timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.Command(self, "-test.run=^TestRetireProcessFixture$")
		child.Env = append(os.Environ(), "OMP_TABS_RETIRE_ROLE=tree-child")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ready, []byte("ready"), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Second)
	case "tree-child":
		ignoreTerminationSignals()
		lock, err := lockSlot(os.Getenv("OMP_TABS_RETIRE_CHILD_LOCK"))
		if err != nil {
			t.Fatal(err)
		}
		fixtureHeldLock = lock
		time.Sleep(30 * time.Second)
	}
}

func startFixtureOnTab(t *testing.T, tb *tab, role, channel string, extraEnv ...string) {
	t.Helper()
	pt, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	cmd := pt.Command(os.Args[0], "-test.run=^TestRetireProcessFixture$")
	cmd.Env = append(os.Environ(), "OMP_TABS_RETIRE_ROLE="+role, "OMP_TABS_RETIRE_CHANNEL="+channel)
	cmd.Env = append(cmd.Env, extraEnv...)
	if err := cmd.Start(); err != nil {
		pt.Close()
		t.Fatal(err)
	}
	tb.process = cmd.Process
	tb.done = make(chan struct{})
	if err := attachProcessTree(tb); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		pt.Close()
		t.Fatal(err)
	}
	afterStart(pt)
	go func() {
		_ = cmd.Wait()
		close(tb.done)
	}()
	t.Cleanup(func() {
		_ = shutdownTabs([]*tab{tb})
		select {
		case <-tb.done:
		case <-time.After(2 * time.Second):
		}
		_ = pt.Close()
	})
}

func newTerminateTestApp(t *testing.T) (*app, *workspace) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "window-1.json")
	lock, err := lockSlot(file)
	if err != nil {
		t.Fatal(err)
	}
	w := &workspace{file: file, lock: lock}
	t.Cleanup(w.close)
	a := &app{
		storage: w, exe: os.Args[0], config: filepath.Join(dir, "omp-tabs.yml"),
		controlDir: t.TempDir(), events: make(chan event, 128),
		w: 80, h: 24, total: 80,
	}
	return a, w
}

func attachTestStorage(t *testing.T, a *app) *workspace {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "window-1.json")
	lock, err := lockSlot(file)
	if err != nil {
		t.Fatal(err)
	}
	w := &workspace{file: file, lock: lock}
	t.Cleanup(w.close)
	a.storage = w
	if a.events == nil {
		a.events = make(chan event, 128)
	}
	if a.controlDir == "" {
		a.controlDir = t.TempDir()
	}
	if a.config == "" {
		a.config = filepath.Join(t.TempDir(), "omp-tabs.yml")
	}
	return w
}

func holdTestClaim(t *testing.T, w *workspace, tab *tab) {
	t.Helper()
	f, err := w.claim(tab.id)
	if err != nil {
		t.Fatal(err)
	}
	tab.claim = f
}

func claimAvailableForTest(w *workspace, id string) bool {
	f, err := w.claim(id)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func waitForCondition(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForRetiredTab(t *testing.T, a *app, tab *tab, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		a.checkClose(time.Now())
		if !slices.Contains(a.tabs, tab) {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatal("timed out waiting for retired tab to be removed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRetireTabJoinsBeforeSameSessionReopen(t *testing.T) {
	a, w := newTerminateTestApp(t)
	oldGrace := tabRetireGrace
	tabRetireGrace = 2 * time.Second
	t.Cleanup(func() { tabRetireGrace = oldGrace })

	old := &tab{id: newID(), channel: filepath.Join(t.TempDir(), "old.close")}
	holdTestClaim(t, w, old)
	startFixtureOnTab(t, old, "sleep", old.channel)
	job := a.retireTab(old, true)
	if job == nil {
		t.Fatal("missing retirement job")
	}
	if claimAvailableForTest(w, old.id) {
		t.Fatal("claim released while the old process is still running")
	}
	newTab := &tab{id: old.id, label: label{number: 1}}
	started := time.Now()
	if err := a.startTab(newTab); err != nil {
		t.Fatalf("immediate reopen failed: %v", err)
	}
	elapsed := time.Since(started)
	t.Cleanup(func() {
		if newTab.process != nil {
			_ = newTab.process.Kill()
		}
		if newTab.done != nil {
			select {
			case <-newTab.done:
			case <-time.After(2 * time.Second):
			}
		}
		newTab.removeChannel()
	})
	if !tabProcessDone(old) {
		t.Fatal("old process still alive after reopen")
	}
	if newTab.claim == nil {
		t.Fatal("new tab did not acquire the session claim")
	}
	if claimAvailableForTest(w, old.id) {
		t.Fatal("reopened tab does not hold the session claim")
	}
	if elapsed >= tabRetireGrace {
		t.Fatalf("reopen waited %v instead of forcing the pending retirement", elapsed)
	}
}

func TestBuddyCloseFailureStopsProcessBeforeReleasingClaim(t *testing.T) {
	t.Run("empty channel reset", func(t *testing.T) {
		a, buddy, one, two, _, _ := newBuddyTestApp(t)
		w := attachTestStorage(t, a)
		buddy.vt = cvt.NewEmulator(80, 24)
		buddy.channel = ""
		oldID := buddy.id
		holdTestClaim(t, w, buddy)
		startFixtureOnTab(t, buddy, "sleep", "")

		a.resetBuddy()
		if claimAvailableForTest(w, oldID) && !tabProcessDone(buddy) {
			t.Fatal("claim released while the old Buddy process is alive")
		}
		waitForRetiredTab(t, a, buddy, 4*time.Second)
		if !tabProcessDone(buddy) {
			t.Fatal("old Buddy process still alive after removal")
		}
		if !claimAvailableForTest(w, oldID) {
			t.Fatal("old Buddy claim leaked after removal")
		}
		if len(a.tabs) != 2 || a.tabs[0] != one || a.tabs[1] != two {
			t.Fatalf("reset removal disturbed other tabs: %v", a.tabs)
		}
	})

	t.Run("missing channel purge", func(t *testing.T) {
		a, buddy, one, two, sessionDir, _ := newBuddyTestApp(t)
		w := attachTestStorage(t, a)
		buddy.vt = cvt.NewEmulator(80, 24)
		buddy.channel = filepath.Join(t.TempDir(), "missing", "buddy.close")
		oldID := buddy.id
		holdTestClaim(t, w, buddy)
		startFixtureOnTab(t, buddy, "sleep", buddy.channel)

		a.deleteBuddy(true)
		if !a.buddyPurgePending {
			t.Fatal("purge did not wait for the live Buddy process")
		}
		if _, err := os.Stat(buddyStateDirFor(sessionDir)); err != nil {
			t.Fatalf("state dir purged before the process was confirmed gone: %v", err)
		}
		deadline := time.Now().Add(4 * time.Second)
		for slices.Contains(a.tabs, buddy) {
			if claimAvailableForTest(w, oldID) && !tabProcessDone(buddy) {
				t.Fatal("claim released while the old Buddy process is alive")
			}
			a.checkClose(time.Now())
			if !time.Now().Before(deadline) {
				t.Fatal("timed out waiting for purged Buddy removal")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !tabProcessDone(buddy) {
			t.Fatal("old Buddy process still alive after purge")
		}
		if !claimAvailableForTest(w, oldID) {
			t.Fatal("old Buddy claim leaked after purge")
		}
		if _, err := os.Stat(buddyStateDirFor(sessionDir)); !os.IsNotExist(err) {
			t.Fatalf("state dir left after purge: %v", err)
		}
		if len(a.tabs) != 2 || a.tabs[0] != one || a.tabs[1] != two {
			t.Fatalf("purge removal disturbed other tabs: %v", a.tabs)
		}
	})

	t.Run("ignored channel force after wait", func(t *testing.T) {
		oldGrace := tabRetireGrace
		tabRetireGrace = 200 * time.Millisecond
		t.Cleanup(func() { tabRetireGrace = oldGrace })

		a, buddy, one, two, _, _ := newBuddyTestApp(t)
		w := attachTestStorage(t, a)
		buddy.vt = cvt.NewEmulator(80, 24)
		buddy.channel = filepath.Join(t.TempDir(), "buddy.close")
		oldID := buddy.id
		holdTestClaim(t, w, buddy)
		startFixtureOnTab(t, buddy, "sleep", buddy.channel)

		a.buddyRequestClose(buddy)
		if tabProcessDone(buddy) {
			t.Fatal("Buddy process stopped before the close wait elapsed")
		}
		if claimAvailableForTest(w, oldID) {
			t.Fatal("claim released while waiting for the Buddy process")
		}
		waitForRetiredTab(t, a, buddy, 4*time.Second)
		if !tabProcessDone(buddy) {
			t.Fatal("ignored close left the Buddy process alive")
		}
		if !claimAvailableForTest(w, oldID) {
			t.Fatal("ignored close leaked the Buddy claim")
		}
		if len(a.tabs) != 2 || a.tabs[0] != one || a.tabs[1] != two {
			t.Fatalf("forced removal disturbed other tabs: %v", a.tabs)
		}
	})
}

func TestStopTabProcessGracefulCloseConfirm(t *testing.T) {
	dir := t.TempDir()
	channel := filepath.Join(dir, "1.close")
	marker := filepath.Join(dir, "confirmed")
	tb := &tab{id: newID(), channel: channel}
	startFixtureOnTab(t, tb, "close-responder", channel, "OMP_TABS_RETIRE_CONFIRMED="+marker)

	if err := stopTabProcess(tb, stopOptions{ask: true, allowConfirm: true, grace: 3 * time.Second}); err != nil {
		t.Fatalf("graceful stop failed: %v", err)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "confirmed" {
		t.Fatalf("close responder was not confirmed: %q %v", b, err)
	}
	if !tabProcessDone(tb) || !processTreeStopped(tb) {
		t.Fatal("graceful stop did not wait for the process exit")
	}
}

func TestCleanupStopsTreeAndReleasesClaim(t *testing.T) {
	a, w := newTerminateTestApp(t)
	dir := t.TempDir()
	trigger := filepath.Join(dir, "trigger")
	ready := filepath.Join(dir, "ready")
	childLock := filepath.Join(dir, "child.lock")
	tb := &tab{id: newID(), channel: "", vt: cvt.NewEmulator(80, 24)}
	holdTestClaim(t, w, tb)
	startFixtureOnTab(t, tb, "tree-parent", "",
		"OMP_TABS_RETIRE_TRIGGER="+trigger,
		"OMP_TABS_RETIRE_READY="+ready,
		"OMP_TABS_RETIRE_CHILD_LOCK="+childLock)
	if err := os.WriteFile(trigger, []byte("go"), 0600); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 5*time.Second, "tree child ready", func() bool {
		_, err := os.Stat(ready)
		return err == nil
	})
	waitForCondition(t, 5*time.Second, "tree child lock held", func() bool {
		f, err := lockSlot(childLock)
		if err != nil {
			return true
		}
		_ = f.Close()
		return false
	})
	a.tabs = []*tab{tb}

	a.cleanup()
	if !tabProcessDone(tb) || !processTreeStopped(tb) {
		t.Fatal("cleanup left the tab process tree alive")
	}
	if !claimAvailableForTest(w, tb.id) {
		t.Fatal("cleanup leaked the session claim")
	}
	f, err := lockSlot(childLock)
	if err != nil {
		t.Fatalf("cleanup left the grandchild alive: %v", err)
	}
	_ = f.Close()
}

func TestShutdownSkipsAlreadyExitedProcess(t *testing.T) {
	unrelated := &tab{id: newID(), channel: ""}
	startFixtureOnTab(t, unrelated, "sleep", "")
	// Simulate a tab whose old PID was reused: the completion channel is
	// already closed, while its process field points at an unrelated live PID.
	dead := &tab{id: newID(), process: unrelated.process, done: make(chan struct{}), channel: ""}
	close(dead.done)
	if err := shutdownTabs([]*tab{dead}); err != nil {
		t.Fatalf("shutdown on exited tab: %v", err)
	}
	if err := stopTabProcess(dead, stopOptions{ask: true, grace: 50 * time.Millisecond}); err != nil {
		t.Fatalf("stop on exited tab: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if tabProcessDone(unrelated) {
		t.Fatal("exited tab termination killed an unrelated live process")
	}
}
func TestBuddyNormalCloseConfirmsAndWaitsForExit(t *testing.T) {
	a, buddy, one, two, _, _ := newBuddyTestApp(t)
	w := attachTestStorage(t, a)
	dir := t.TempDir()
	marker := filepath.Join(dir, "confirmed")
	buddy.vt = cvt.NewEmulator(80, 24)
	buddy.channel = filepath.Join(dir, "buddy.close")
	oldID := buddy.id
	holdTestClaim(t, w, buddy)
	startFixtureOnTab(t, buddy, "close-responder", buddy.channel, "OMP_TABS_RETIRE_CONFIRMED="+marker)

	a.buddyRequestClose(buddy)
	if tabProcessDone(buddy) {
		t.Fatal("regular Buddy close exited before answering")
	}
	if claimAvailableForTest(w, oldID) {
		t.Fatal("claim released before the Buddy process exited")
	}
	waitForRetiredTab(t, a, buddy, 4*time.Second)
	if b, err := os.ReadFile(marker); err != nil || string(b) != "confirmed" {
		t.Fatalf("Buddy close was not confirmed: %q %v", b, err)
	}
	if !tabProcessDone(buddy) {
		t.Fatal("Buddy process alive after close")
	}
	if !claimAvailableForTest(w, oldID) {
		t.Fatal("Buddy claim leaked after close")
	}
	if len(a.tabs) != 2 || a.tabs[0] != one || a.tabs[1] != two {
		t.Fatalf("Buddy close disturbed other tabs: %v", a.tabs)
	}
}

func TestEvictTabRetiresLiveProcessWithoutFocusChange(t *testing.T) {
	a, w := newTerminateTestApp(t)
	dir := t.TempDir()
	victim := &tab{id: newID(), channel: filepath.Join(dir, "victim.close"), vt: cvt.NewEmulator(80, 24)}
	other := &tab{id: newID(), label: label{number: 1}}
	marker := filepath.Join(dir, "victim.confirmed")
	holdTestClaim(t, w, victim)
	startFixtureOnTab(t, victim, "close-responder", victim.channel, "OMP_TABS_RETIRE_CONFIRMED="+marker)
	a.tabs = []*tab{victim, other}
	a.active = other
	a.current = 1

	if idx := a.evictTab(victim, true); idx != 0 {
		t.Fatalf("evict index = %d", idx)
	}
	if slices.Contains(a.tabs, victim) || len(a.tabs) != 1 || a.tabs[0] != other || a.active != other {
		t.Fatalf("eviction disturbed remaining tab/focus: tabs=%v active=%v", a.tabs, a.active == other)
	}
	if len(a.closed) != 1 || a.closed[0].ID != victim.id {
		t.Fatalf("evicted session missing from reopen stack: %+v", a.closed)
	}
	if claimAvailableForTest(w, victim.id) && !tabProcessDone(victim) {
		t.Fatal("evicted tab released its claim while alive")
	}
	waitForCondition(t, 4*time.Second, "evicted process stop", func() bool {
		return tabProcessDone(victim) && claimAvailableForTest(w, victim.id)
	})
	if b, err := os.ReadFile(marker); err != nil || string(b) != "confirmed" {
		t.Fatalf("evicted process was not asked to close cleanly: %q %v", b, err)
	}
	if len(a.tabs) != 1 || a.tabs[0] != other || a.active != other {
		t.Fatalf("retirement disturbed remaining tab/focus: %v", a.tabs)
	}
}
