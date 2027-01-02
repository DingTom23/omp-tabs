package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testTracer(t *testing.T, threshold time.Duration) (*tracer, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trace.log")
	tr := openTracer(path, threshold)
	if tr == nil {
		t.Fatal("openTracer returned nil")
	}
	t.Cleanup(tr.close)
	return tr, path
}

func traceEntries(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue // a concurrent writer may have left a partial tail
		}
		out = append(out, entry)
	}
	return out
}

func traceByKind(entries []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, entry := range entries {
		if entry["kind"] == kind {
			out = append(out, entry)
		}
	}
	return out
}

func traceNum(t *testing.T, entry map[string]any, key string) float64 {
	t.Helper()
	v, ok := entry[key].(float64)
	if !ok {
		t.Fatalf("trace field %q missing or not numeric in %v", key, entry)
	}
	return v
}

func TestTraceDisabledByDefault(t *testing.T) {
	activeTracer.Store(nil)
	if got := traceStamp(); got != 0 {
		t.Fatalf("traceStamp() = %d while disabled, want 0", got)
	}
	for _, spec := range []string{"", "  ", "0", "off", "OFF", "false", "no"} {
		t.Setenv("OMP_TABS_TRACE", spec)
		if tr := tracerFromEnv(); tr != nil {
			tr.close()
			t.Fatalf("OMP_TABS_TRACE=%q enabled tracing, want nil", spec)
		}
	}
	// A path that cannot be opened degrades to nil rather than breaking launch.
	t.Setenv("OMP_TABS_TRACE", t.TempDir())
	if tr := tracerFromEnv(); tr != nil {
		tr.close()
		t.Fatal("tracer opened a directory as its log file")
	}
}

func TestTraceEnvPathAndThreshold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "trace.log")
	t.Setenv("OMP_TABS_TRACE", path)
	t.Setenv("OMP_TABS_TRACE_MS", "250")
	tr := tracerFromEnv()
	if tr == nil {
		t.Fatal("tracerFromEnv returned nil for a custom path")
	}
	if tr.path != path || tr.threshold != 250*time.Millisecond {
		t.Fatalf("path=%q threshold=%v, want %q and 250ms", tr.path, tr.threshold, path)
	}
	activeTracer.Store(tr)
	if traceStamp() == 0 {
		t.Fatal("traceStamp() must be non-zero while tracing is active")
	}
	activeTracer.Store(nil)
	tr.close()
	entries := traceEntries(t, path)
	if len(entries) < 2 || entries[0]["kind"] != "start" || entries[len(entries)-1]["kind"] != "stop" {
		t.Fatalf("expected start/stop records, got %v", entries)
	}
	if traceNum(t, entries[0], "thresholdMs") != 250 || traceNum(t, entries[0], "stallAfterMs") != 2000 {
		t.Fatalf("unexpected start record: %v", entries[0])
	}

	// Invalid or missing OMP_TABS_TRACE_MS falls back to the 100ms default.
	t.Setenv("OMP_TABS_TRACE_MS", "not-a-number")
	fallback, _ := testTracer(t, 0)
	if fallback.threshold != traceDefaultThreshold {
		t.Fatalf("threshold=%v, want %v", fallback.threshold, traceDefaultThreshold)
	}

	// "1" selects the temp log for this process.
	defaultPath := filepath.Join(os.TempDir(), "omp-tabs-trace-"+strconv.Itoa(os.Getpid())+".log")
	t.Cleanup(func() {
		_ = os.Remove(defaultPath)
		_ = os.Remove(defaultPath + ".old")
	})
	t.Setenv("OMP_TABS_TRACE", "1")
	t.Setenv("OMP_TABS_TRACE_MS", "")
	plain := tracerFromEnv()
	if plain == nil {
		t.Fatal("OMP_TABS_TRACE=1 did not enable tracing")
	}
	defer plain.close()
	if plain.path != defaultPath || plain.threshold != traceDefaultThreshold {
		t.Fatalf("path=%q threshold=%v, want temp log %q at 100ms", plain.path, plain.threshold, defaultPath)
	}
}

func TestTraceSegmentsAndThresholdFiltering(t *testing.T) {
	tr, path := testTracer(t, 30*time.Millisecond)
	now := time.Now()

	tr.segment("relay", 20*time.Millisecond, nil)
	tr.poll(20*time.Millisecond, 5*time.Millisecond)
	tr.noteEvent("pty", 0, now, 20*time.Millisecond, 1, 8, false)
	tr.noteFrame(now, 20*time.Millisecond, 100, 110)

	tr.segment("relay", 40*time.Millisecond, map[string]any{"x": 1})
	tr.poll(50*time.Millisecond, 12*time.Millisecond)
	tr.noteEvent("pty", now.Add(-100*time.Millisecond).UnixNano(), now, time.Millisecond, 2, 64, false)
	tr.noteEvent("pty", 0, now, 50*time.Millisecond, 3, 12, true)
	tr.pendingEvent = now.Add(-45 * time.Millisecond)
	tr.noteFrame(now, 20*time.Millisecond, 100, 120)
	// A silent gap larger than the stall window is recorded even without a
	// pending event, so a stalled paint loop leaves evidence.
	tr.noteFrame(now.Add(3*time.Second), time.Millisecond, 50, 60)
	tr.noteFrame(now.Add(3*time.Second+30*time.Millisecond), time.Millisecond, 50, 60)
	tr.close()

	entries := traceEntries(t, path)
	slow := traceByKind(entries, "relay")
	if len(slow) != 1 || traceNum(t, slow[0], "ms") != 40 || traceNum(t, slow[0], "x") != 1 {
		t.Fatalf("expected exactly one slow relay segment, got %v", slow)
	}
	polls := traceByKind(entries, "poll")
	if len(polls) != 1 || traceNum(t, polls[0], "ms") != 50 || traceNum(t, polls[0], "panelMs") != 12 {
		t.Fatalf("expected one slow poll record, got %v", polls)
	}
	events := traceByKind(entries, "event")
	if len(events) != 2 {
		t.Fatalf("expected two slow events, got %v", events)
	}
	if traceNum(t, events[0], "waitMs") < 99 || traceNum(t, events[0], "count") != 2 || traceNum(t, events[0], "bytes") != 64 {
		t.Fatalf("unexpected waited event record: %v", events[0])
	}
	if traceNum(t, events[1], "ms") != 50 || traceNum(t, events[1], "count") != 3 {
		t.Fatalf("unexpected slow event record: %v", events[1])
	}
	frames := traceByKind(entries, "frame")
	if len(frames) != 2 {
		t.Fatalf("expected one slow/reactive frame plus one stalled-gap frame, got %v", frames)
	}
	f := frames[0]
	if traceNum(t, f, "ms") != 20 || traceNum(t, f, "reactMs") < 44 || traceNum(t, f, "bytes") != 100 || traceNum(t, f, "written") != 120 {
		t.Fatalf("unexpected frame record: %v", f)
	}
	gapFrame := frames[1]
	if traceNum(t, gapFrame, "gapMs") < 2999 || traceNum(t, gapFrame, "reactMs") != 0 {
		t.Fatalf("stalled frame gap not recorded: %v", gapFrame)
	}
	stop := traceByKind(entries, "stop")[0]
	if traceNum(t, stop, "events") != 6 || traceNum(t, stop, "frames") != 4 {
		t.Fatalf("unexpected stop counters: %v", stop)
	}
}

func TestTraceTickLateAndInputStallSnapshot(t *testing.T) {
	tr, path := testTracer(t, 30*time.Millisecond)
	now := time.Now()
	front := &tab{label: label{working: true}, ready: true, hintShown: "Reading"}
	a := &app{w: 40, h: 10, total: 40, active: front, tabs: []*tab{front}, dirty: true}
	tr.lastTick = now
	tr.lastData = now.Add(-3 * time.Second)

	tr.tick(now, a)
	// Within traceStallEvery the stall snapshot is not repeated.
	tr.tick(now.Add(500*time.Millisecond), a)
	tr.tick(now.Add(2_200*time.Millisecond), a)

	// Idle windows must not emit input stalls.
	idleTab := &tab{}
	idle := &app{w: 40, h: 10, total: 40, active: idleTab, tabs: []*tab{idleTab}}
	tr.tick(now.Add(5*time.Second), idle)
	tr.close()

	entries := traceEntries(t, path)
	ticks := traceByKind(entries, "tick")
	if len(ticks) < 3 {
		t.Fatalf("expected late tick records, got %v", ticks)
	}
	if traceNum(t, ticks[0], "lateMs") < 35 || traceNum(t, ticks[0], "gapMs") < 65 {
		t.Fatalf("unexpected late tick record: %v", ticks[0])
	}
	stalls := traceByKind(entries, "stall")
	if len(stalls) != 2 {
		t.Fatalf("expected two throttled input stall snapshots, got %v", stalls)
	}
	s := stalls[0]
	if s["scope"] != "input" || traceNum(t, s, "dataAgeMs") < 2999 || traceNum(t, s, "tabs") != 1 || traceNum(t, s, "live") != 1 {
		t.Fatalf("unexpected stall snapshot: %v", s)
	}
	if s["dirty"] != true || s["ready"] != true || s["working"] != true || s["hint"] != "Reading" {
		t.Fatalf("stall snapshot lost tab state: %v", s)
	}
	for _, stall := range stalls {
		if stall["scope"] != "input" || traceNum(t, stall, "dataAgeMs") < 2999 {
			t.Fatalf("unexpected stall record: %v", stall)
		}
	}
}

func TestTraceMainLoopWatchdogDetectsBlockedLauncher(t *testing.T) {
	tr, path := testTracer(t, 30*time.Millisecond)
	// Simulate a launcher main loop that stopped refreshing its heartbeat.
	tr.heartbeat.Store(time.Now().Add(-5 * time.Second).UnixNano())
	deadline := time.Now().Add(2 * time.Second)
	for {
		for _, entry := range traceEntries(t, path) {
			if entry["kind"] == "stall" && entry["scope"] == "main-loop" {
				if traceNum(t, entry, "ageMs") < 2000 {
					t.Fatalf("watchdog stall age below threshold: %v", entry)
				}
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("watchdog did not record a main-loop stall; entries: %v", traceEntries(t, path))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestTraceRotatesAtSizeLimit(t *testing.T) {
	tr, path := testTracer(t, traceDefaultThreshold)
	tr.mu.Lock()
	tr.size = traceMaxFileBytes - 1
	tr.mu.Unlock()
	tr.log("rotate-check", map[string]any{"pad": strings.Repeat("x", 128)})
	tr.close()
	if _, err := os.Stat(path + ".old"); err != nil {
		t.Fatalf("expected rotated log: %v", err)
	}
	entries := traceEntries(t, path)
	if len(traceByKind(entries, "rotate-check")) != 1 {
		t.Fatalf("new log missing record after rotation: %v", entries)
	}
}

func TestTraceLiveTabCount(t *testing.T) {
	if (*app)(nil).liveTabCount() != 0 {
		t.Fatal("nil app must report no live tabs")
	}
	subs := &tab{}
	subs.subs.data.Subs = []subInfo{{State: "running"}}
	a := &app{tabs: []*tab{
		nil,
		{label: label{working: true}},
		{label: label{busy: true}},
		{label: label{waiting: true}},
		{label: label{asking: true}},
		{label: label{stateWaiting: true}},
		subs,
		{label: label{working: true}, dormant: true},
		{},
	}}
	if got := a.liveTabCount(); got != 6 {
		t.Fatalf("liveTabCount() = %d, want 6", got)
	}
}

func TestTraceHandleEventBatchRecordsWaitAndBytes(t *testing.T) {
	a := livePane(t, 40, 10, "")
	a.events = make(chan event, 8)
	tr, path := testTracer(t, 10*time.Millisecond)
	a.trace = tr
	stamp := time.Now().Add(-300 * time.Millisecond).UnixNano()
	a.events <- event{t: a.active, data: []byte("second "), stamp: stamp}
	keys := parser{keys: a.keys}
	stop, err := a.handleEventBatch(event{t: a.active, data: []byte("first "), stamp: stamp}, &keys)
	if stop || err != nil {
		t.Fatalf("handleEventBatch stop=%v err=%v", stop, err)
	}
	a.trace = nil
	tr.close()
	entries := traceByKind(traceEntries(t, path), "event")
	if len(entries) != 1 {
		t.Fatalf("expected one event record, got %v", entries)
	}
	e := entries[0]
	if e["event"] != "pty" || traceNum(t, e, "count") != 2 || traceNum(t, e, "bytes") != 13 {
		t.Fatalf("unexpected event record: %v", e)
	}
	if traceNum(t, e, "waitMs") < 250 || traceNum(t, e, "ms") < 0 {
		t.Fatalf("event wait/ms not recorded: %v", e)
	}
	if got := a.active.vt.Render(); !strings.Contains(got, "first second") {
		t.Fatalf("traced batch lost output: %q", got)
	}
}

type slowWriter struct{ delay time.Duration }

func (w slowWriter) Write(p []byte) (int, error) {
	time.Sleep(w.delay)
	return len(p), nil
}

func TestTracePaintAndRelayWriteFrames(t *testing.T) {
	tr, path := testTracer(t, 100*time.Microsecond)
	a := livePane(t, 40, 10, "hello\r\n")
	a.dirty, a.barDirty = true, true
	a.trace = tr
	// A pending repaint makes the frame record deterministic even when the
	// write itself lands inside one clock tick on Windows.
	tr.pendingEvent = time.Now().Add(-time.Second)
	frame := capturePaint(t, a)
	if !strings.Contains(frame, "hello") {
		t.Fatalf("paint frame missing content: %q", frame)
	}
	// Relay durations are made observable with a slow outer writer.
	a.active.windowTitle = "hello"
	a.forward.title = true
	a.outer = outerTerminal{out: slowWriter{delay: 2 * time.Millisecond}}
	a.tracedRelay()
	a.outer = outerTerminal{}
	// paint()'s own segment log compares two real clock readings, so exercise
	// the threshold branch with known timestamps instead of a coarse sleep.
	tr.beginPaint(time.Now().Add(-time.Second))
	tr.endPaint(time.Now())
	// A second traced paint after a batched event records the reactive frame.
	a.events = make(chan event, 4)
	a.events <- event{t: a.active, data: []byte("world\r\n")}
	keys := parser{keys: a.keys}
	stop, err := a.handleEventBatch(event{t: a.active, data: []byte("again\r\n")}, &keys)
	if stop || err != nil {
		t.Fatalf("handleEventBatch stop=%v err=%v", stop, err)
	}
	capturePaint(t, a)
	a.trace = nil
	tr.close()
	entries := traceEntries(t, path)
	paints := traceByKind(entries, "paint")
	sawSlowPaint := false
	for _, paint := range paints {
		if traceNum(t, paint, "ms") >= 999 && traceNum(t, paint, "frames") == 0 {
			sawSlowPaint = true
		}
	}
	if !sawSlowPaint {
		t.Fatalf("paint segment not traced: %v", paints)
	}
	frames := traceByKind(entries, "frame")
	if len(frames) != 2 {
		t.Fatalf("expected two frame records, got %v", frames)
	}
	for _, f := range frames {
		if traceNum(t, f, "bytes") == 0 || traceNum(t, f, "written") == 0 {
			t.Fatalf("frame bytes/written not recorded: %v", f)
		}
	}
	if traceNum(t, frames[0], "reactMs") < 999 || traceNum(t, frames[1], "reactMs") < 0 {
		t.Fatalf("unexpected frame reaction times: %v", frames)
	}
	relays := traceByKind(entries, "relay")
	if len(relays) != 1 || traceNum(t, relays[0], "ms") < 2 {
		t.Fatalf("relay segment not traced: %v", relays)
	}
}
