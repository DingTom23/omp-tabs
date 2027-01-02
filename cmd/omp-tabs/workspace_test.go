package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// selectTab debounces its layout write (Windows rename retries can stall up to
// ~75ms) while still guaranteeing the checkpoint reaches disk on the next tick
// or during teardown.
func TestSelectTabCheckpointDebouncedAndFlushed(t *testing.T) {
	dir := t.TempDir()
	s := &workspace{file: filepath.Join(dir, "window-1.json")}
	first, second := opsTestTab("A", 1), opsTestTab("B", 2)
	a := &app{storage: s, tabs: []*tab{first, second}, active: first, current: 0, w: 80, h: 24, total: 80}
	a.checkpoint()
	if saved := loadCheckpoint(s.file); saved.Active != first.id {
		t.Fatalf("initial checkpoint = %+v", saved)
	}
	a.selectTab(1)
	// Not written synchronously by selectTab.
	if a.checkpointDue.IsZero() {
		t.Fatal("selectTab did not schedule a debounced checkpoint")
	}
	if saved := loadCheckpoint(s.file); saved.Active == second.id {
		t.Fatal("selectTab wrote the checkpoint synchronously")
	}
	// A burst of switches collapses into one write at the deadline.
	a.selectTab(0)
	a.selectTab(1)
	deadline := a.checkpointDue
	a.flushCheckpoint(deadline.Add(-time.Millisecond), false)
	if saved := loadCheckpoint(s.file); saved.Active == second.id || a.checkpointDue.IsZero() {
		t.Fatalf("flushed before the deadline: %+v due=%v", saved, a.checkpointDue.IsZero())
	}
	a.flushCheckpoint(deadline, false)
	if saved := loadCheckpoint(s.file); saved.Active != second.id || !a.checkpointDue.IsZero() {
		t.Fatalf("flush at deadline: %+v due=%v", saved, a.checkpointDue.IsZero())
	}
	// Teardown forces a pending write even before its deadline.
	a.selectTab(0)
	a.cleanup()
	if saved := loadCheckpoint(s.file); saved.Active != first.id {
		t.Fatalf("cleanup did not flush the pending checkpoint: %+v", saved)
	}
}

// On Unix-like terminals the startup gate must let outer-terminal replies
// reach the keyboard parser immediately while buffering restored-tab output,
// releasing it in order once the reply arrives or the window elapses.
func TestConsoleGateBuffersTabOutputWithoutBlockingReplies(t *testing.T) {
	a, front, _ := newTestApp(t)
	a.events = make(chan event, 16)
	a.outer = outerTerminal{out: io.Discard}
	a.consoleGate = &eventGate{deadline: time.Now().Add(300 * time.Millisecond)}
	keys := parser{keys: a.keys}
	// Tab output is buffered, not rendered yet.
	stop, err := a.dispatchStartupEvent(event{t: front, data: []byte("early output\r\n")}, &keys)
	if stop || err != nil {
		t.Fatalf("dispatch tab output: stop=%v err=%v", stop, err)
	}
	if front.painted || len(a.consoleGate.pending) != 1 || strings.Contains(front.vt.Render(), "early") {
		t.Fatalf("tab output rendered before the keyboard reply: painted=%v pending=%d", front.painted, len(a.consoleGate.pending))
	}
	// The outer terminal's DA1 reply is answered at once, which opens the gate.
	stop, err = a.dispatchStartupEvent(event{data: []byte("\x1b[?62c")}, &keys)
	if stop || err != nil {
		t.Fatalf("dispatch reply: stop=%v err=%v", stop, err)
	}
	if a.consoleGate != nil {
		t.Fatal("reply did not release the gate")
	}
	if !keyRecords && a.outer.dropKeys == "" {
		t.Fatalf("terminal reply was not recorded on the outer terminal: dropKeys=%q", a.outer.dropKeys)
	}
	// Buffered output is replayed in order, followed by later events.
	if stop, err := a.handleEventBatch(event{t: front, data: []byte("later\r\n")}, &keys); stop || err != nil {
		t.Fatalf("later batch: stop=%v err=%v", stop, err)
	}
	got := front.vt.Render()
	if !strings.Contains(got, "early output") || strings.Index(got, "early output") > strings.Index(got, "later") {
		t.Fatalf("ordered output missing: %q", got)
	}

	// Without any reply, the tick after the deadline releases the buffer.
	b, front2, _ := newTestApp(t)
	b.outer = outerTerminal{out: io.Discard}
	b.consoleGate = &eventGate{deadline: time.Now().Add(-time.Millisecond)}
	keys2 := parser{keys: b.keys}
	if stop, err := b.dispatchStartupEvent(event{t: front2, data: []byte("silent terminal\r\n")}, &keys2); stop || err != nil {
		t.Fatalf("dispatch: stop=%v err=%v", stop, err)
	}
	if _, err := b.startupTick(time.Now(), &keys2); err != nil {
		t.Fatalf("startup tick: %v", err)
	}
	if b.consoleGate != nil || !strings.Contains(front2.vt.Render(), "silent terminal") {
		t.Fatalf("deadline did not release buffered output: gate=%v render=%q", b.consoleGate != nil, front2.vt.Render())
	}
}

// Cold theme discovery runs off the UI goroutine after the first frame; its
// result applies asynchronously unless a newer theme report or settings edit
// invalidated it.
func TestStartThemeLoadAppliesAndCancelsStaleResult(t *testing.T) {
	restoreClassicTheme(t)
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte("theme:\n  dark: titanium\n  light: light\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &app{cwd: t.TempDir(), events: make(chan event, 4)}
	a.settings.appearance.ThemeSync = "follow"
	a.startThemeLoad()
	if !a.themeLoadPending || len(a.events) != 1 {
		// The loader may still be reading; wait for its callback.
		deadline := time.Now().Add(5 * time.Second)
		for len(a.events) == 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
	}
	select {
	case e := <-a.events:
		if e.call == nil {
			t.Fatalf("theme load event = %+v", e)
		}
		e.call()
	default:
		t.Fatal("background theme load did not deliver a callback")
	}
	if a.ompCfg.ThemeDark != "titanium" || len(a.themes) == 0 || a.themeLoadPending {
		t.Fatalf("theme load result not applied: cfg=%+v themes=%d pending=%v", a.ompCfg, len(a.themes), a.themeLoadPending)
	}
	// Calling it again is a no-op.
	a.startThemeLoad()
	if seq := a.themeLoadSeq; seq != 1 {
		t.Fatalf("second startThemeLoad ran again: seq=%d", seq)
	}

	// A newer live theme report cancels a pending cold load so it cannot
	// overwrite fresh runtime tokens when it arrives later.
	b := &app{cwd: t.TempDir(), events: make(chan event, 4)}
	b.settings.appearance.ThemeSync = "follow"
	b.startThemeLoad()
	deadline := time.Now().Add(5 * time.Second)
	for len(b.events) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	b.cancelThemeLoad()
	e := <-b.events
	e.call()
	if b.themeLoadPending || len(b.themes) != 0 || b.appliedThemeKey != "" {
		t.Fatalf("stale theme load overrode newer state: pending=%v themes=%d key=%q", b.themeLoadPending, len(b.themes), b.appliedThemeKey)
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
	a.side = sidebar{open: true, width: panelWidth(true, 120, 0)}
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
	if panelWidth(true, 70, 0) != 70 || panelWidth(false, 100, 0) != 0 {
		t.Fatal("responsive layout")
	}
}

// A crash, a kill or a failed start keeps the session in the layout, and a
// tab that failed is not restarted on its own. Only a requested close or a
// clean exit removes it.
func TestFailedTabsStayInLayout(t *testing.T) {
	dir := t.TempDir()
	live := func(id string) *tab {
		return &tab{id: id, vt: cvt.NewEmulator(20, 5), channel: filepath.Join(dir, id+".close")}
	}
	one, two, three := newID(), newID(), newID()
	s := &workspace{file: filepath.Join(dir, "slot.json")}
	a := &app{storage: s, exe: filepath.Join(dir, "missing-omp"), controlDir: dir, w: 20, h: 5}
	first, second := live(one), live(two)
	a.tabs = []*tab{first, second, {id: three, dormant: true}}
	a.active, a.current = first, 0
	a.exited(first, errors.New("exit status 1"))
	if saved := loadCheckpoint(s.file); a.active != second || len(saved.Tabs) != 3 || saved.Active != two {
		t.Fatalf("a crash must switch to a running tab and keep the layout: %+v", saved)
	}
	if !a.tabs[0].dormant || !a.tabs[0].failed || a.tabs[0].id != one || !a.tabs[0].stateError {
		t.Fatal("the crashed tab must stay as a dormant error tab")
	}
	// The last running tab fails, and the remaining restored one can't start.
	a.exited(second, errors.New("signal: killed"))
	if a.active != nil {
		t.Fatal("a tab started though none could run")
	}
	if saved := loadCheckpoint(s.file); len(saved.Tabs) != 3 || saved.Active != three {
		t.Fatalf("the next launch must keep every tab and start another one: %+v", saved)
	}
	// A clean exit and a requested close remove the tab.
	a.tabs, a.active = []*tab{live(one), live(two)}, nil
	a.active = a.tabs[0]
	a.tabs[1].closeSent = time.Now()
	a.exited(a.tabs[1], errors.New("exit status 1"))
	a.exited(a.tabs[0], nil)
	if saved := loadCheckpoint(s.file); len(a.tabs) != 0 || len(saved.Tabs) != 0 {
		t.Fatalf("a requested close or /exit must remove the tab: %+v", saved)
	}
}

func TestCloseSkipsFailedNeighbour(t *testing.T) {
	dir := t.TempDir()
	first := &tab{id: newID(), vt: cvt.NewEmulator(60, 20), channel: filepath.Join(dir, "1.close")}
	failed := &tab{id: newID(), dormant: true, failed: true}
	other := &tab{id: newID(), vt: cvt.NewEmulator(60, 20), channel: filepath.Join(dir, "2.close")}
	a := &app{active: first, tabs: []*tab{first, failed, other}, w: 60, h: 20, controlDir: dir, exe: filepath.Join(dir, "missing-omp")}
	a.exited(first, nil)
	if a.active != other || a.serial != 0 {
		t.Fatal("closing the neighbour tried to restart the failed tab")
	}
	a.exited(other, nil)
	if a.active != nil || a.serial != 0 || len(a.tabs) != 1 || a.tabs[0] != failed {
		t.Fatal("closing the last live tab must leave the crashed tab dormant")
	}
}

// OMP answers "closing" and may take a while to exit. That is no missing
// reply, and the exit stays a requested close.
func TestSlowCloseIsStillAClose(t *testing.T) {
	dir := t.TempDir()
	tb := &tab{id: newID(), vt: cvt.NewEmulator(20, 5), channel: filepath.Join(dir, "1.close")}
	s := &workspace{file: filepath.Join(dir, "slot.json")}
	a := &app{storage: s, tabs: []*tab{tb}, active: tb}
	sent := time.Now()
	tb.closeSent = sent
	if err := os.WriteFile(tb.channel, []byte("closing"), 0600); err != nil {
		t.Fatal(err)
	}
	a.checkClose(sent.Add(6 * time.Second))
	if a.notice != "" || tb.closeSent.IsZero() || !tb.closing {
		t.Fatalf("a slow shutdown reported as no response: %q", a.notice)
	}
	a.checkClose(sent.Add(31 * time.Second))
	if a.notice == "" || !tb.closeSent.IsZero() {
		t.Fatal("a stuck shutdown must let × try again")
	}
	a.exited(tb, errors.New("exit status 1"))
	if len(a.tabs) != 0 {
		t.Fatal("an acknowledged close must remove the tab")
	}
}

// A layout save waits out another window reading the slot, which Windows
// won't let a rename replace.
func TestSaveWhileSlotIsRead(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to replace an open file")
	}
	s := &workspace{file: filepath.Join(t.TempDir(), "slot.json")}
	if err := s.save(checkpoint{Version: 1, Tabs: []string{newID()}}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(s.file)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		f.Close()
	}()
	id := newID()
	if err := s.save(checkpoint{Version: 1, Tabs: []string{id}}); err != nil || loadCheckpoint(s.file).Active != id {
		t.Fatalf("save while another window read the slot: %v", err)
	}
}

// A tab that OMP switches to a session another tab has warns about it.
func TestSwitchToSessionOpenInAnotherTab(t *testing.T) {
	dir := t.TempDir()
	one, two := newID(), newID()
	first := &tab{id: one, channel: filepath.Join(dir, "1.close")}
	second := &tab{id: two, channel: filepath.Join(dir, "2.close")}
	a := &app{tabs: []*tab{first, second}, active: first, controlDir: dir, storage: &workspace{file: filepath.Join(dir, "slot.json")}}
	if err := os.WriteFile(second.channel+".id", []byte(one), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if second.id != one || !strings.Contains(a.notice, "1") {
		t.Fatalf("id %s, notice %q", second.id, a.notice)
	}
}

func TestViewOwnershipAndResumeClaim(t *testing.T) {
	dir := t.TempDir()
	slot := func(name string) *workspace {
		file := filepath.Join(dir, name+".json")
		lock, err := lockSlot(file)
		if err != nil {
			t.Fatal(err)
		}
		w := &workspace{file: file, lock: lock}
		t.Cleanup(w.close)
		return w
	}
	id := newID()
	w1, w2 := slot("window-1"), slot("window-2")
	first := &tab{id: id, channel: filepath.Join(dir, "one"), label: label{busy: true}}
	second := &tab{id: newID(), channel: filepath.Join(dir, "two")}
	a := &app{storage: w1, active: first, tabs: []*tab{first}}
	b := &app{storage: w2, active: second, tabs: []*tab{second}}
	a.checkpoint()
	a.pollPresence(time.Now())
	query := func(op string) {
		data, _ := json.Marshal(map[string]string{"op": op, "id": id, "nonce": newID()})
		b.viewRequest(second, data)
	}
	if owner := w2.others()[id]; owner.Tab != 1 || owner.State != "running" || owner.Window != "1" {
		t.Fatal(owner)
	}
	query("resume")
	if second.resume != nil {
		t.Fatal("reserved a live session")
	}
	query("open")
	if b.serial != 0 || b.active != second {
		t.Fatal("started a second writer")
	}
	if err := b.viewSession(id); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(second.channel + ".peek"); string(data) != id {
		t.Fatalf("view payload %q", data)
	}
	w1.close()
	if len(w2.others()) != 0 {
		t.Fatal("closed window retained ownership")
	}
	query("resume")
	defer second.removeChannel()
	if second.resume == nil {
		t.Fatal("missing reservation")
	}
	available := func() bool {
		f, err := w2.claim(id)
		if err != nil {
			return false
		}
		_ = f.Close()
		return true
	}
	if available() {
		t.Fatal("second writer could take a session being resumed")
	}
	if err := b.switchClaim(second, id); err != nil || available() {
		t.Fatal("failed to retain claim", err)
	}
	second.removeChannel()
	if !available() {
		t.Fatal("claim leaked after close")
	}
	query("resume")
	b.pollPresence(time.Now().Add(time.Minute))
	if !available() {
		t.Fatal("abandoned resume held lock")
	}
}
