package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func loadTestApp(t *testing.T, tabs []*tab, active *tab) (*app, string) {
	t.Helper()
	dir := t.TempDir()
	a := &app{
		exe: os.Args[0], controlDir: dir, config: filepath.Join(dir, "omp-tabs.yml"),
		events: make(chan event, 64), w: 80, h: 24, total: 80,
		tabs: tabs, active: active,
	}
	if active != nil {
		a.current = slices.Index(tabs, active)
	}
	return a, dir
}

func TestTabLimitReplacesSelectedTab(t *testing.T) {
	tabs := make([]*tab, 0, maxOpenTabs)
	for i := range maxOpenTabs {
		tabs = append(tabs, &tab{id: newID(), dormant: true, label: label{number: i + 1}})
	}
	dir := t.TempDir()
	active := tabs[5]
	active.dormant = false
	active.channel = filepath.Join(dir, "5.close")
	active.visited = 100
	for _, tb := range tabs {
		if tb != active {
			tb.channel = filepath.Join(dir, "dormant.close")
		}
	}
	a, _ := loadTestApp(t, tabs, active)

	id := newID()
	if err := a.openTab(id); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if len(a.tabs) != maxOpenTabs {
		t.Fatalf("tabs after replace = %d, want %d", len(a.tabs), maxOpenTabs)
	}
	if slices.Contains(a.tabs, active) {
		t.Fatal("selected tab was not replaced")
	}
	if a.active == nil || a.active.id != id {
		t.Fatalf("new tab not selected: %+v", a.active)
	}
	if idx := slices.IndexFunc(a.tabs, func(tb *tab) bool { return tb.id == id }); idx != 5 {
		t.Fatalf("new tab index = %d, want replaced slot 5", idx)
	}
	if len(a.closed) == 0 || a.closed[0].ID != active.id {
		t.Fatalf("replaced tab missing from reopen stack: %+v", a.closed)
	}
}

func TestTabLimitKeepsPinnedActive(t *testing.T) {
	tabs := make([]*tab, 0, maxOpenTabs)
	for i := range maxOpenTabs {
		tabs = append(tabs, &tab{id: newID(), dormant: true, label: label{number: i + 1}})
	}
	dir := t.TempDir()
	active := tabs[3]
	active.dormant = false
	active.pinned = true
	active.channel = filepath.Join(dir, "3.close")
	active.visited = 1000
	victim := tabs[0]
	a, _ := loadTestApp(t, tabs, active)

	id := newID()
	if err := a.openTab(id); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if !slices.Contains(a.tabs, active) {
		t.Fatal("pinned active tab was evicted")
	}
	if slices.Contains(a.tabs, victim) {
		t.Fatal("oldest unpinned tab was not evicted")
	}
	if len(a.tabs) != maxOpenTabs {
		t.Fatalf("tabs after replace = %d", len(a.tabs))
	}
	if a.tabs[0].id != id {
		t.Fatalf("new tab did not take the evicted slot: %s", a.tabs[0].id)
	}
}

func TestTabLimitRefusesWhenAllPinned(t *testing.T) {
	tabs := make([]*tab, 0, maxOpenTabs)
	for i := range maxOpenTabs {
		tabs = append(tabs, &tab{id: newID(), dormant: true, label: label{number: i + 1, pinned: true}})
	}
	dir := t.TempDir()
	active := tabs[0]
	active.dormant = false
	active.channel = filepath.Join(dir, "1.close")
	a, _ := loadTestApp(t, tabs, active)

	if err := a.openTab(newID()); err == nil {
		t.Fatal("openTab succeeded with every tab pinned")
	}
	if err := a.openTabInBackground(newID(), "", ""); err == nil {
		t.Fatal("background open succeeded with every tab pinned")
	}
	if len(a.tabs) != maxOpenTabs || a.serial != 0 || a.active != active {
		t.Fatalf("refused open changed layout: tabs=%d serial=%d active=%v", len(a.tabs), a.serial, a.active == active)
	}
}

func TestBackgroundOpenHonorsTabLimit(t *testing.T) {
	tabs := make([]*tab, 0, maxOpenTabs)
	for i := range maxOpenTabs {
		tabs = append(tabs, &tab{id: newID(), label: label{number: i + 1}})
	}
	dir := t.TempDir()
	active := tabs[0]
	active.channel = filepath.Join(dir, "1.close")
	a, _ := loadTestApp(t, tabs, active)

	if err := a.openTabInBackground(newID(), "", ""); err == nil {
		t.Fatal("background open bypassed the tab limit")
	}
	if len(a.tabs) != maxOpenTabs || a.active != active || a.serial != 0 {
		t.Fatalf("background refused open changed layout: tabs=%d serial=%d", len(a.tabs), a.serial)
	}
}

func TestFailedOpenDoesNotEvictSelectedTab(t *testing.T) {
	tabs := make([]*tab, 0, maxOpenTabs)
	for i := range maxOpenTabs {
		tabs = append(tabs, &tab{id: newID(), dormant: true, label: label{number: i + 1}})
	}
	dir := t.TempDir()
	active := tabs[2]
	active.dormant = false
	active.channel = filepath.Join(dir, "3.close")
	a, _ := loadTestApp(t, tabs, active)
	a.exe = filepath.Join(dir, "missing-omp")

	if err := a.openTab(newID()); err == nil {
		t.Fatal("openTab with missing executable succeeded")
	}
	if !slices.Contains(a.tabs, active) || len(a.tabs) != maxOpenTabs {
		t.Fatal("failed start evicted the selected tab")
	}
}

func TestRestoreKeepsAtMostMaxOpenTabs(t *testing.T) {
	var ids []string
	for range maxOpenTabs + 3 {
		ids = append(ids, newID())
	}
	saved := checkpoint{
		Version: 1, Tabs: ids, Active: ids[16], Pinned: []string{ids[12]},
	}
	a := &app{
		storage: &workspace{file: filepath.Join(t.TempDir(), "window-1.json")},
		exe:     os.Args[0], controlDir: t.TempDir(), config: filepath.Join(t.TempDir(), "omp-tabs.yml"),
		events: make(chan event, 64), w: 80, h: 24, total: 80,
	}
	if err := a.restore(saved); err != nil {
		t.Fatal(err)
	}
	defer cleanupSpawnedTabs(a)
	if len(a.tabs) != maxOpenTabs {
		t.Fatalf("restored tabs = %d, want %d", len(a.tabs), maxOpenTabs)
	}
	if a.active == nil || a.active.id != ids[16] || a.active.dormant {
		t.Fatalf("selected tab not restored/started: %+v", a.active)
	}
	has := func(id string) bool {
		return slices.ContainsFunc(a.tabs, func(tb *tab) bool { return tb.id == id })
	}
	if !has(ids[12]) {
		t.Fatal("pinned tab was trimmed")
	}
	if has(ids[14]) || has(ids[15]) || has(ids[17]) {
		t.Fatal("over-limit tabs were kept")
	}
	var order []string
	for _, tb := range a.tabs {
		order = append(order, tb.id)
	}
	// Kept tabs stay in their saved relative order within the pinned zone and
	// the ordinary zone.
	var keptIDs, wantOrder []string
	for _, id := range ids {
		if has(id) {
			keptIDs = append(keptIDs, id)
		}
	}
	for _, id := range keptIDs {
		if id == saved.Pinned[0] {
			wantOrder = append(wantOrder, id)
		}
	}
	for _, id := range keptIDs {
		if id != saved.Pinned[0] {
			wantOrder = append(wantOrder, id)
		}
	}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("restored order = %v, want %v", order, wantOrder)
	}
}

func TestLoadHintLifecycle(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	base := time.Now()
	tb := &tab{started: base}
	if got := tb.loadHint(base.Add(100 * time.Millisecond)); got != "正在启动 OMP…" {
		t.Fatalf("initial hint = %q", got)
	}
	if got := tb.loadHint(base.Add(loadHintStartLimit)); got != "" {
		t.Fatalf("start hint did not expire: %q", got)
	}
	// Once the first PTY bytes arrive the hint switches to session restore and
	// keeps showing past the old 2s window.
	tb.painted = true
	if got := tb.loadHint(base.Add(3 * time.Second)); got != "正在恢复会话…" {
		t.Fatalf("restore hint = %q", got)
	}
	tb.ready = true
	if got := tb.loadHint(base.Add(3 * time.Second)); got != "" {
		t.Fatalf("ready tab kept hint: %q", got)
	}
	tb.ready, tb.started = false, base.Add(3*time.Second)
	if got := tb.loadHint(base.Add(3*time.Second + loadHintRestoreLimit)); got != "" {
		t.Fatalf("restore hint did not expire: %q", got)
	}
	if got := (&tab{dormant: true, started: base}).loadHint(base); got != "" {
		t.Fatalf("dormant tab showed hint: %q", got)
	}
}

func TestStateBeaconAndSessionIDMarkReady(t *testing.T) {
	dir := t.TempDir()
	channel := filepath.Join(dir, "1.close")
	tb := &tab{id: newID(), channel: channel, started: time.Now(), label: label{number: 1}}
	a, _ := loadTestApp(t, []*tab{tb}, tb)
	beacon := `{"v":1,"seq":1,"state":"idle","mode":"idle","recent":[{"seq":1,"state":"idle"}]}`
	a.applyStateBeacon(tb, []byte(beacon))
	if !tb.ready {
		t.Fatal("state beacon did not mark tab ready")
	}

	// A plain error state or an invalid document is not a readiness signal.
	other := &tab{id: newID(), channel: filepath.Join(dir, "2.close"), started: time.Now()}
	if err := os.WriteFile(other.channel+".state", []byte("working"), 0600); err != nil {
		t.Fatal(err)
	}
	a.applyStateBeacon(other, []byte("working"))
	if other.ready {
		t.Fatal("plain state text marked tab ready")
	}
	a.applyStateBeacon(other, []byte(`{"v":1,"seq":0}`))
	if other.ready {
		t.Fatal("zero-seq beacon marked tab ready")
	}

	// .id written at session_start also marks the tab ready, and keeps its old
	// id-mismatch handling for /resume switches.
	idTab := &tab{id: newID(), channel: filepath.Join(a.controlDir, "3.close"), started: time.Now()}
	a.tabs = []*tab{idTab}
	a.active = idTab
	if err := os.WriteFile(idTab.channel+".id", []byte(idTab.id), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if !idTab.ready {
		t.Fatal(".id did not mark tab ready")
	}
}

func TestPrewarmSlowQueue(t *testing.T) {
	dir := t.TempDir()
	active := &tab{id: newID(), painted: true, channel: filepath.Join(dir, "active.close"), label: label{number: 1}}
	one := &tab{id: newID(), dormant: true, label: label{number: 2}}
	two := &tab{id: newID(), dormant: true, label: label{number: 3}}
	a, _ := loadTestApp(t, []*tab{active, one, two}, active)
	a.buddyLoaded = true
	base := time.Now()

	a.prewarm(base) // arms the queue without starting anything
	if a.serial != 0 || len(a.prewarmTabs) != 0 {
		t.Fatalf("armed early: serial=%d prewarm=%v", a.serial, len(a.prewarmTabs) != 0)
	}
	a.prewarm(base.Add(prewarmFirstDelay - time.Millisecond))
	if a.serial != 0 {
		t.Fatal("prewarmed before the first delay")
	}
	a.prewarm(base.Add(prewarmFirstDelay))
	defer cleanupSpawnedTabs(a)
	if a.serial != 1 || one.dormant || !two.dormant || len(a.prewarmTabs) != 1 || a.prewarmTabs[0] != one || !one.warming {
		t.Fatalf("first prewarm: serial=%d one.dormant=%v two.dormant=%v cur=%v warming=%v", a.serial, one.dormant, two.dormant, len(a.prewarmTabs) != 0 && a.prewarmTabs[0] == one, one.warming)
	}

	// The next restored tab waits until the current one settles.
	a.prewarm(base.Add(prewarmFirstDelay + time.Second))
	if a.serial != 1 {
		t.Fatal("second tab started before the first settled")
	}
	one.stateSeq = 1
	settledAt := base.Add(prewarmFirstDelay + 2*time.Second)
	a.prewarm(settledAt)
	if len(a.prewarmTabs) != 0 || one.warming || a.serial != 1 || !a.prewarmWide {
		t.Fatalf("settle step: queue=%d warming=%v serial=%d wide=%v", len(a.prewarmTabs), one.warming, a.serial, a.prewarmWide)
	}
	a.prewarm(settledAt.Add(prewarmGap - time.Millisecond))
	if a.serial != 1 {
		t.Fatal("second tab started before the gap")
	}
	a.prewarm(settledAt.Add(prewarmGap))
	if a.serial != 2 || two.dormant || len(a.prewarmTabs) != 1 || a.prewarmTabs[0] != two {
		t.Fatalf("second prewarm: serial=%d two.dormant=%v cur=%v", a.serial, two.dormant, len(a.prewarmTabs) != 0 && a.prewarmTabs[0] == two)
	}
	// Once a warming tab proved it becomes ready, concurrency widens to two:
	// the next restored tab starts while the second one is still warming.
	three := &tab{id: newID(), dormant: true, label: label{number: 4}}
	a.tabs = append(a.tabs, three)
	nextAt := settledAt.Add(2 * prewarmGap)
	a.prewarm(nextAt)
	if a.serial != 3 || three.dormant || !three.warming || len(a.prewarmTabs) != 2 {
		t.Fatalf("wide prewarm: serial=%d three.dormant=%v warming=%v queue=%d", a.serial, three.dormant, three.warming, len(a.prewarmTabs))
	}
}

// An active tab that prints nothing used to stall the prewarm queue forever.
// It must still progress once the startup-hint threshold elapses, and a ready
// signal must open the gate without waiting for output.
func TestPrewarmGateAdvancesWithoutOutput(t *testing.T) {
	dir := t.TempDir()
	base := time.Now()
	active := &tab{id: newID(), started: base, channel: filepath.Join(dir, "active.close"), label: label{number: 1}}
	one := &tab{id: newID(), dormant: true, label: label{number: 2}}
	a, _ := loadTestApp(t, []*tab{active, one}, active)
	a.buddyLoaded = true
	defer cleanupSpawnedTabs(a)

	if a.prewarmReady(base) {
		t.Fatal("silent active tab released the gate immediately")
	}
	a.prewarm(base)
	if a.serial != 0 || !a.prewarmSince.IsZero() {
		t.Fatalf("silent active armed the queue early: serial=%d since=%v", a.serial, a.prewarmSince)
	}
	// At the threshold the gate opens, arms, and starts the first restored tab
	// one first delay later.
	gateAt := base.Add(loadHintStartLimit)
	a.prewarm(gateAt)
	if a.prewarmSince.IsZero() || a.serial != 0 {
		t.Fatalf("gate did not arm at threshold: since=%v serial=%d", a.prewarmSince, a.serial)
	}
	a.prewarm(gateAt.Add(prewarmFirstDelay))
	if a.serial != 1 || one.dormant || !one.warming {
		t.Fatalf("silent active did not advance prewarm: serial=%d dormant=%v warming=%v", a.serial, one.dormant, one.warming)
	}

	// A ready beacon opens the gate even with no output at all.
	dir2 := t.TempDir()
	base2 := time.Now()
	active2 := &tab{id: newID(), started: base2, channel: filepath.Join(dir2, "active.close"), label: label{number: 1}}
	two := &tab{id: newID(), dormant: true, label: label{number: 2}}
	b, _ := loadTestApp(t, []*tab{active2, two}, active2)
	b.buddyLoaded = true
	defer cleanupSpawnedTabs(b)
	active2.ready = true
	b.prewarm(base2)
	b.prewarm(base2.Add(prewarmFirstDelay))
	if b.serial != 1 || two.dormant {
		t.Fatalf("ready active did not advance prewarm: serial=%d dormant=%v", b.serial, two.dormant)
	}
}

// Ownership scans for tabs busy in another window must back off exponentially
// instead of walking the workspace directory on every tick.
func TestPrewarmOwnershipScanBacksOff(t *testing.T) {
	dir := t.TempDir()
	wsDir := filepath.Join(dir, "ws")
	if err := os.MkdirAll(wsDir, 0700); err != nil {
		t.Fatal(err)
	}
	base := time.Now()
	active := &tab{id: newID(), painted: true, channel: filepath.Join(dir, "active.close"), label: label{number: 1}}
	owned := &tab{id: newID(), dormant: true, label: label{number: 2}}
	a, _ := loadTestApp(t, []*tab{active, owned}, active)
	a.buddyLoaded = true
	a.storage = &workspace{file: filepath.Join(wsDir, "window-1.json")}
	defer cleanupSpawnedTabs(a)
	otherFile := filepath.Join(wsDir, "window-2.json")
	otherLock, err := lockSlot(otherFile)
	if err != nil {
		t.Fatal(err)
	}
	otherSlot, err := json.Marshal(checkpoint{Version: 1, Tabs: []string{owned.id}, Active: owned.id})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherFile, otherSlot, 0600); err != nil {
		t.Fatal(err)
	}

	a.prewarm(base)
	a.prewarm(base.Add(prewarmFirstDelay))
	if a.serial != 0 || owned.failed {
		t.Fatalf("owned tab was started: serial=%d failed=%v", a.serial, owned.failed)
	}
	r := a.prewarmRetries[owned.id]
	if r.attempts != 1 || !r.until.Equal(base.Add(prewarmFirstDelay+prewarmRetryBase)) {
		t.Fatalf("first backoff = %+v", r)
	}
	// Releasing the other window inside the backoff window must not trigger an
	// early rescan/start.
	if err := otherLock.Close(); err != nil {
		t.Fatal(err)
	}
	stillBackedOff := base.Add(prewarmFirstDelay + prewarmRetryBase/2)
	a.prewarmAt = time.Time{}
	a.prewarm(stillBackedOff)
	if a.serial != 0 || a.prewarmRetries[owned.id].attempts != 1 {
		t.Fatalf("backoff ignored: serial=%d retry=%+v", a.serial, a.prewarmRetries[owned.id])
	}
	// Backoff grows 1s → 2s → 4s → 8s (capped) while the other window lives.
	a.prewarmRetries[owned.id] = prewarmRetry{attempts: 1, until: stillBackedOff}
	otherLock2, err := lockSlot(otherFile)
	if err != nil {
		t.Fatal(err)
	}
	a.deferPrewarm(owned.id, base)
	if got := a.prewarmRetries[owned.id].until.Sub(base); got != 2*time.Second {
		t.Fatalf("second backoff = %v, want 2s", got)
	}
	a.deferPrewarm(owned.id, base)
	if got := a.prewarmRetries[owned.id].until.Sub(base); got != 4*time.Second {
		t.Fatalf("third backoff = %v, want 4s", got)
	}
	a.deferPrewarm(owned.id, base)
	a.deferPrewarm(owned.id, base)
	if got := a.prewarmRetries[owned.id].until.Sub(base); got != prewarmRetryLimit {
		t.Fatalf("capped backoff = %v, want %v", got, prewarmRetryLimit)
	}
	if err := otherLock2.Close(); err != nil {
		t.Fatal(err)
	}
	// Once the backoff expires and the tab is free again, the queue starts it.
	delete(a.prewarmRetries, owned.id)
	after := base.Add(prewarmFirstDelay + time.Minute)
	a.prewarmAt = time.Time{}
	a.prewarm(after)
	if a.serial != 1 || owned.dormant || !slices.Contains(a.prewarmTabs, owned) {
		t.Fatalf("owned tab did not start after release: serial=%d dormant=%v queue=%v", a.serial, owned.dormant, a.prewarmTabs)
	}
}

// A cached Buddy that fails to start must stay retryable: the old code set
// buddyBootstrapped=true before starting, so a failed start was never retried
// and a same-directory .tree report returned immediately. It must back off,
// retry on the next tick, and also retry when the extension confirms the
// directory.
func TestCachedBuddyFailedStartRetries(t *testing.T) {
	buddyTestLocale(t)
	build := func(t *testing.T) (*app, string, buddyConfig) {
		t.Helper()
		sessionDir := t.TempDir()
		cfg, _, err := enableBuddy(sessionDir, 1700000000)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		active := &tab{id: newID(), channel: filepath.Join(dir, "active.close"), label: label{number: 1}}
		missing := filepath.Join(dir, "missing-omp")
		a, _ := loadTestApp(t, []*tab{active}, active)
		a.exe = missing
		a.buddySessionDir = sessionDir
		a.buddyDir = buddyStateDirFor(sessionDir)
		a.buddy = cfg
		a.buddyLoaded = true
		a.buddyPending = true
		return a, sessionDir, cfg
	}

	// First failure schedules an increasing backoff instead of giving up.
	a, sessionDir, cfg := build(t)
	base := time.Now()
	if a.retryCachedBuddy(base) {
		t.Fatal("missing executable unexpectedly started Buddy")
	}
	if a.buddyBootstrapped || a.buddyPending || a.buddyStartFailures != 1 || !a.buddyRetryAt.Equal(base.Add(prewarmRetryBase)) {
		t.Fatalf("first failure: bootstrapped=%v pending=%v failures=%d retryAt=%v", a.buddyBootstrapped, a.buddyPending, a.buddyStartFailures, a.buddyRetryAt.Sub(base))
	}
	if a.buddyTab() != nil {
		t.Fatalf("failed Buddy left a tab behind: %+v", a.buddyTab())
	}
	// Before the backoff deadline nothing is attempted.
	if a.retryCachedBuddy(base.Add(prewarmRetryBase/2)) || a.buddyStartFailures != 1 {
		t.Fatalf("retried inside backoff: failures=%d", a.buddyStartFailures)
	}
	// The executable becomes available: the next tick after backoff starts it
	// and only then marks Buddy bootstrapped.
	a.exe = os.Args[0]
	defer cleanupSpawnedTabs(a)
	if !a.retryCachedBuddy(base.Add(prewarmRetryBase)) {
		t.Fatalf("retry after backoff did not start Buddy: failures=%d", a.buddyStartFailures)
	}
	bt := a.buddyTab()
	if bt == nil || !bt.buddy || bt.dormant || !bt.cachedBuddy || bt.id != cfg.SessionID || !a.buddyBootstrapped || a.buddyStartFailures != 0 || a.buddyPending {
		t.Fatalf("retried Buddy = %+v bootstrapped=%v failures=%d", bt, a.buddyBootstrapped, a.buddyStartFailures)
	}
	if a.active != a.tabs[1] {
		t.Fatalf("deferred Buddy stole focus: active=%v", a.active)
	}

	// A same-directory .tree report while a cached launch is pending retries it
	// immediately (instead of returning at the directory-equality check).
	b, sessionDir2, _ := build(t)
	b.exe = os.Args[0]
	defer cleanupSpawnedTabs(b)
	b.learnBuddySessionDir(sessionDir2)
	if b.buddyTab() == nil || !b.buddyBootstrapped || b.buddyPending {
		t.Fatalf("same-directory learn did not retry pending Buddy: tab=%v bootstrapped=%v pending=%v", b.buddyTab(), b.buddyBootstrapped, b.buddyPending)
	}
	_ = sessionDir
}

// Clearing a warming tab must redraw the bar so its ◌ marker never sticks.
func TestClearingWarmingRefreshesBar(t *testing.T) {
	// finishWarming (selection/close).
	a := &app{tabs: []*tab{{id: newID(), warming: true}}}
	a.prewarmTabs = []*tab{a.tabs[0]}
	a.barDirty = false
	a.finishWarming(a.tabs[0])
	if a.tabs[0].warming || len(a.prewarmTabs) != 0 || !a.barDirty {
		t.Fatalf("finishWarming: warming=%v queue=%d barDirty=%v", a.tabs[0].warming, len(a.prewarmTabs), a.barDirty)
	}

	// prewarmSettle timeout.
	base := time.Now()
	slow := &tab{id: newID(), started: base.Add(-prewarmSettleTimeout - time.Second), warming: true}
	b := &app{tabs: []*tab{slow}, prewarmTabs: []*tab{slow}}
	b.prewarmSettle(base)
	if slow.warming || len(b.prewarmTabs) != 0 || !b.barDirty || b.prewarmWide {
		t.Fatalf("settle timeout: warming=%v queue=%d barDirty=%v", slow.warming, len(b.prewarmTabs), b.barDirty)
	}

	// .id ready path.
	idTab := &tab{id: newID(), started: base, label: label{number: 1}}
	c, _ := loadTestApp(t, []*tab{idTab}, idTab)
	idTab.channel = filepath.Join(c.controlDir, "3.close")
	channel := idTab.channel
	c.barDirty = false
	if err := os.WriteFile(channel+".id", []byte(idTab.id), 0600); err != nil {
		t.Fatal(err)
	}
	c.pollPanel()
	if !idTab.ready || !c.barDirty {
		t.Fatalf(".id ready: ready=%v barDirty=%v", idTab.ready, c.barDirty)
	}

	// Warming and dormant markers stay visually distinct.
	if mark, _, rank := statusOf(label{warming: true}); mark != "◌" || rank != 7 {
		t.Fatalf("warming mark = %q rank %d, want ◌ rank 7", mark, rank)
	}
	if mark, _, rank := statusOf(label{dormant: true}); mark != "○" || rank != 7 {
		t.Fatalf("dormant mark = %q rank %d, want ○ rank 7", mark, rank)
	}
}

func TestPrewarmWaitsForBuddyFirst(t *testing.T) {
	a := &app{}
	base := time.Now()
	a.prewarmSince = base
	if !a.prewarmAwaitBuddy(base.Add(time.Second)) {
		t.Fatal("did not wait for Buddy session directory discovery")
	}
	if a.prewarmAwaitBuddy(base.Add(prewarmBuddyGrace)) {
		t.Fatal("kept waiting past the Buddy discovery grace")
	}
	buddy := &tab{id: newID(), label: label{buddy: true}}
	a.tabs = []*tab{buddy}
	a.buddyLoaded = true
	a.buddy.Enabled = true
	a.buddy.SessionID = buddy.id
	a.prewarmSince = base
	if !a.prewarmAwaitBuddy(base.Add(time.Second)) {
		t.Fatal("did not wait for Buddy to finish starting")
	}
	buddy.stateSeq = 1
	if a.prewarmAwaitBuddy(base.Add(2 * time.Second)) {
		t.Fatal("kept waiting after Buddy settled")
	}
}

func TestWarmingTabStaysQuiet(t *testing.T) {
	a := &app{}
	active := &tab{}
	tb := &tab{warming: true, label: label{number: 2, busy: true}}
	a.active = active
	if a.applyStateEvent(tb, "done") || tb.unread {
		t.Fatal("warming tab marked unread from a state event")
	}
	if got, _, _ := title("π > quiet", a.folder); got != "quiet" {
		t.Fatalf("test title parse = %q", got)
	}
	a.retitle(tb, "π > quiet")
	if tb.unread {
		t.Fatal("warming tab marked unread from a title fallback")
	}
	// Without the warming guard the same busy -> idle title transition is a
	// background completion.
	tb.warming, tb.busy, tb.name, tb.unread, tb.stateSeq = false, true, "", false, 0
	a.retitle(tb, "π > quiet")
	if !tb.unread {
		t.Fatal("control: non-warming busy -> idle should mark unread")
	}
}
