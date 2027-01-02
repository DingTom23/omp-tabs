package main

import (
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
	if a.serial != 0 || a.prewarmTab != nil {
		t.Fatalf("armed early: serial=%d prewarm=%v", a.serial, a.prewarmTab != nil)
	}
	a.prewarm(base.Add(prewarmFirstDelay - time.Millisecond))
	if a.serial != 0 {
		t.Fatal("prewarmed before the first delay")
	}
	a.prewarm(base.Add(prewarmFirstDelay))
	defer cleanupSpawnedTabs(a)
	if a.serial != 1 || one.dormant || !two.dormant || a.prewarmTab != one || !one.warming {
		t.Fatalf("first prewarm: serial=%d one.dormant=%v two.dormant=%v cur=%v warming=%v", a.serial, one.dormant, two.dormant, a.prewarmTab == one, one.warming)
	}

	// The next restored tab waits until the current one settles.
	a.prewarm(base.Add(prewarmFirstDelay + time.Second))
	if a.serial != 1 {
		t.Fatal("second tab started before the first settled")
	}
	one.stateSeq = 1
	settledAt := base.Add(prewarmFirstDelay + 2*time.Second)
	a.prewarm(settledAt)
	if a.prewarmTab != nil || one.warming || a.serial != 1 {
		t.Fatalf("settle step: cur=%v warming=%v serial=%d", a.prewarmTab != nil, one.warming, a.serial)
	}
	a.prewarm(settledAt.Add(prewarmGap - time.Millisecond))
	if a.serial != 1 {
		t.Fatal("second tab started before the gap")
	}
	a.prewarm(settledAt.Add(prewarmGap))
	if a.serial != 2 || two.dormant || a.prewarmTab != two {
		t.Fatalf("second prewarm: serial=%d two.dormant=%v cur=%v", a.serial, two.dormant, a.prewarmTab == two)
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
