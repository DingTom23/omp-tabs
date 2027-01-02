package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Launcher diagnostics, disabled by default. OMP_TABS_TRACE=1 (or a file
// path) writes JSON lines to a temp log only when a segment exceeds
// OMP_TABS_TRACE_MS (default 100ms), when an event waits that long for its
// frame, when the 25ms ticker is late, or when no PTY frame has been produced
// for two seconds. Nothing is allocated or clocked while disabled beyond one
// atomic pointer check per traced entry point.
const (
	traceDefaultThreshold = 100 * time.Millisecond
	traceStallAfter       = 2 * time.Second
	traceStallEvery       = 2 * time.Second
	traceWatchInterval    = 250 * time.Millisecond
	traceMaxFileBytes     = 1 << 20
	traceTickInterval     = 25 * time.Millisecond
)

var activeTracer atomic.Pointer[tracer]

type tracer struct {
	mu            sync.Mutex
	path          string
	threshold     time.Duration
	stallAfter    time.Duration
	file          *os.File
	size          int64
	started       time.Time
	lastTick      time.Time
	lastEvent     time.Time
	lastData      time.Time
	lastFrame     time.Time
	lastFrameDone time.Time
	pendingEvent  time.Time
	lastWrite     time.Duration
	lastStall     time.Time
	events        uint64
	frames        uint64
	paintStart    time.Time
	paintBytes    int
	paintFrames   int
	heartbeat     atomic.Int64
	watchStallAt  time.Time
	stop          chan struct{}
	done          chan struct{}
	closeOnce     sync.Once
}

func msValue(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func traceAge(now, at, fallback time.Time) time.Duration {
	if at.IsZero() {
		at = fallback
	}
	if at.IsZero() {
		return 0
	}
	return now.Sub(at)
}

// traceStamp returns Unix nanoseconds only while tracing is active. Event
// producers call it so post-event queue delay can be measured without paying
// for time.Now on the default path.
func traceStamp() int64 {
	if activeTracer.Load() == nil {
		return 0
	}
	return time.Now().UnixNano()
}

func tracerFromEnv() *tracer {
	spec := strings.TrimSpace(os.Getenv("OMP_TABS_TRACE"))
	if spec == "" {
		return nil
	}
	switch strings.ToLower(spec) {
	case "0", "off", "false", "no":
		return nil
	}
	path := spec
	switch strings.ToLower(spec) {
	case "1", "on", "true", "yes":
		path = filepath.Join(os.TempDir(), fmt.Sprintf("omp-tabs-trace-%d.log", os.Getpid()))
	}
	threshold := traceDefaultThreshold
	if raw := strings.TrimSpace(os.Getenv("OMP_TABS_TRACE_MS")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			threshold = time.Duration(ms) * time.Millisecond
		}
	}
	return openTracer(path, threshold)
}

func openTracer(path string, threshold time.Duration) *tracer {
	if threshold <= 0 {
		threshold = traceDefaultThreshold
	}
	stallAfter := max(traceStallAfter, threshold)
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o700)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil
	}
	now := time.Now()
	tr := &tracer{
		path:       path,
		threshold:  threshold,
		stallAfter: stallAfter,
		file:       f,
		started:    now,
		lastTick:   now,
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}
	tr.heartbeat.Store(now.UnixNano())
	tr.log("start", map[string]any{
		"pid":          os.Getpid(),
		"thresholdMs":  msValue(threshold),
		"stallAfterMs": msValue(stallAfter),
	})
	go tr.watchLoop()
	return tr
}

func (tr *tracer) log(kind string, fields map[string]any) {
	if tr == nil {
		return
	}
	entry := fields
	if entry == nil {
		entry = map[string]any{}
	}
	entry["kind"] = kind
	entry["ts"] = time.Now().UnixMilli()
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	data = append(data, '\n')
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.file == nil {
		return
	}
	if tr.size > 0 && tr.size+int64(len(data)) > traceMaxFileBytes {
		_ = tr.file.Close()
		old := tr.path + ".old"
		_ = os.Remove(old)
		_ = os.Rename(tr.path, old)
		rotated, err := os.OpenFile(tr.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			tr.file = nil
			return
		}
		tr.file = rotated
		tr.size = 0
	}
	n, _ := tr.file.Write(data)
	tr.size += int64(n)
}

func (tr *tracer) close() {
	if tr == nil {
		return
	}
	tr.closeOnce.Do(func() {
		if tr.stop != nil {
			close(tr.stop)
			<-tr.done
		}
		tr.log("stop", map[string]any{"events": tr.events, "frames": tr.frames})
		tr.mu.Lock()
		if tr.file != nil {
			_ = tr.file.Close()
			tr.file = nil
		}
		tr.mu.Unlock()
	})
}

// watchLoop catches a launcher main loop that is blocked for longer than the
// stall threshold while it cannot emit its own tick snapshot.
func (tr *tracer) watchLoop() {
	if tr.stop == nil {
		return
	}
	defer close(tr.done)
	ticker := time.NewTicker(traceWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-tr.stop:
			return
		case now := <-ticker.C:
			hb := tr.heartbeat.Load()
			if hb == 0 {
				continue
			}
			age := now.Sub(time.Unix(0, hb))
			if age < tr.stallAfter {
				tr.watchStallAt = time.Time{}
				continue
			}
			if !tr.watchStallAt.IsZero() && now.Sub(tr.watchStallAt) < traceStallEvery {
				continue
			}
			tr.watchStallAt = now
			tr.log("stall", map[string]any{
				"scope":       "main-loop",
				"ageMs":       msValue(age),
				"thresholdMs": msValue(tr.threshold),
			})
		}
	}
}

func (tr *tracer) tick(now time.Time, a *app) {
	if tr == nil {
		return
	}
	if tr.lastTick.IsZero() {
		tr.lastTick = now
	} else {
		elapsed := now.Sub(tr.lastTick)
		if late := elapsed - traceTickInterval; late >= tr.threshold {
			tr.log("tick", map[string]any{
				"gapMs":  msValue(elapsed),
				"lateMs": msValue(late),
			})
		}
		if elapsed > 0 {
			tr.lastTick = now
		}
	}
	tr.heartbeat.Store(now.UnixNano())
	// Only record an input silence while something is pending or live, so an
	// idle window does not fill the log with expected quiet periods.
	if a == nil || (!a.dirty && !a.barDirty && a.liveTabCount() == 0) {
		return
	}
	ref := tr.lastData
	if ref.IsZero() {
		ref = tr.lastEvent
	}
	if ref.IsZero() {
		ref = tr.started
	}
	if ref.IsZero() {
		ref = now
	}
	age := now.Sub(ref)
	if age < tr.stallAfter || (!tr.lastStall.IsZero() && now.Sub(tr.lastStall) < traceStallEvery) {
		return
	}
	tr.lastStall = now
	fields := map[string]any{
		"scope":      "input",
		"dataAgeMs":  msValue(age),
		"eventAgeMs": msValue(traceAge(now, tr.lastEvent, tr.started)),
		"frameAgeMs": msValue(traceAge(now, tr.lastFrameDone, tr.started)),
		"events":     tr.events,
		"frames":     tr.frames,
		"dirty":      a.dirty,
		"barDirty":   a.barDirty,
		"tabs":       len(a.tabs),
		"live":       a.liveTabCount(),
	}
	if tr.lastWrite > 0 {
		fields["lastWriteMs"] = msValue(tr.lastWrite)
	}
	if a.active != nil {
		fields["ready"] = a.active.ready
		fields["working"] = a.active.working
		fields["hint"] = a.active.hintShown
	}
	tr.log("stall", fields)
}

func (a *app) liveTabCount() int {
	if a == nil {
		return 0
	}
	n := 0
	for _, t := range a.tabs {
		if t == nil || t.dormant {
			continue
		}
		subWorking, subWaiting := tabSubsState(t)
		if t.working || t.busy || t.waiting || t.asking || t.stateWaiting || subWorking || subWaiting {
			n++
		}
	}
	return n
}

func (tr *tracer) noteEvent(kind string, received int64, start time.Time, dur time.Duration, count, bytes int, dirty bool) {
	if tr == nil {
		return
	}
	if count < 1 {
		count = 1
	}
	tr.events += uint64(count)
	if tr.lastEvent.IsZero() || start.After(tr.lastEvent) {
		tr.lastEvent = start
	}
	var wait time.Duration
	pendingAt := start
	if received != 0 {
		at := time.Unix(0, received)
		if kind == "pty" && (tr.lastData.IsZero() || at.After(tr.lastData)) {
			tr.lastData = at
		}
		if at.Before(pendingAt) {
			pendingAt = at
		}
		wait = start.Sub(at)
		if wait < 0 {
			wait = 0
		}
	}
	if dirty && tr.pendingEvent.IsZero() {
		tr.pendingEvent = pendingAt
	}
	if wait >= tr.threshold || dur >= tr.threshold {
		tr.log("event", map[string]any{
			"event":  kind,
			"waitMs": msValue(wait),
			"ms":     msValue(dur),
			"count":  count,
			"bytes":  bytes,
		})
	}
}

func (tr *tracer) beginPaint(now time.Time) {
	if tr == nil {
		return
	}
	tr.paintStart = now
	tr.paintBytes = 0
	tr.paintFrames = 0
}

func (tr *tracer) endPaint(now time.Time) {
	if tr == nil || tr.paintStart.IsZero() {
		return
	}
	dur := now.Sub(tr.paintStart)
	frames, bytes := tr.paintFrames, tr.paintBytes
	tr.paintStart = time.Time{}
	if dur >= tr.threshold {
		tr.log("paint", map[string]any{
			"ms":     msValue(dur),
			"frames": frames,
			"bytes":  bytes,
		})
	}
}

func (tr *tracer) noteFrame(start time.Time, dur time.Duration, bodyBytes, written int) {
	if tr == nil {
		return
	}
	var gap, react time.Duration
	if !tr.lastFrame.IsZero() {
		gap = start.Sub(tr.lastFrame)
		if gap < 0 {
			gap = 0
		}
	}
	if !tr.pendingEvent.IsZero() {
		react = start.Sub(tr.pendingEvent)
		if react < 0 {
			react = 0
		}
		tr.pendingEvent = time.Time{}
	}
	tr.lastFrame = start
	done := start.Add(dur)
	if tr.lastFrameDone.IsZero() || done.After(tr.lastFrameDone) {
		tr.lastFrameDone = done
	}
	tr.lastWrite = dur
	tr.frames++
	tr.paintFrames++
	tr.paintBytes += bodyBytes
	// Report frames that took too long, that followed an event requiring a
	// repaint but took longer than the threshold to reach the terminal, or
	// that arrived after a stall-sized silence (no frame emitted for two
	// seconds, which separates "launcher never painted" from "terminal did
	// not refresh a successfully written frame").
	if react >= tr.threshold || dur >= tr.threshold || gap >= tr.stallAfter {
		tr.log("frame", map[string]any{
			"ms":      msValue(dur),
			"gapMs":   msValue(gap),
			"reactMs": msValue(react),
			"bytes":   bodyBytes,
			"written": written,
		})
	}
}

func (tr *tracer) segment(kind string, dur time.Duration, fields map[string]any) {
	if tr == nil || dur < tr.threshold {
		return
	}
	if fields == nil {
		fields = map[string]any{}
	}
	fields["ms"] = msValue(dur)
	tr.log(kind, fields)
}

func (tr *tracer) poll(total, panel time.Duration) {
	if tr == nil || total < tr.threshold {
		return
	}
	tr.log("poll", map[string]any{
		"ms":      msValue(total),
		"panelMs": msValue(panel),
	})
}

func (a *app) tracedRelay() {
	tr := a.trace
	if tr == nil {
		a.relay()
		return
	}
	start := time.Now()
	a.relay()
	tr.segment("relay", time.Since(start), nil)
}
