package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
)

// benchApp builds a minimal app around one live tab so paint/input paths can
// be benchmarked without a PTY. History (ANSI rows) is preloaded into the
// emulator's scrollback when non-empty.
func benchApp(b *testing.B, w, h int, history string) (*app, *tab) {
	b.Helper()
	vt := cvt.NewEmulator(w, h)
	b.Cleanup(func() { _ = vt.Close() })
	vt.SetScrollbackSize(4000)
	if history != "" {
		if _, err := vt.Write([]byte(history)); err != nil {
			b.Fatal(err)
		}
	}
	dir := b.TempDir()
	front := &tab{
		id: testSession, vt: vt, channel: filepath.Join(dir, "1.close"),
		modes: map[int]bool{}, out: make(chan []byte, 64), done: make(chan struct{}),
		painted: true, attached: true,
	}
	s, issues := parseSettings(nil)
	if len(issues) > 0 {
		b.Fatalf("settings: %v", issues)
	}
	file := filepath.Join(dir, "omp-tabs.yml")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		b.Fatal(err)
	}
	a := &app{
		active: front, tabs: []*tab{front}, w: w, h: h, total: w, fullH: h,
		events: make(chan event, 8), controlDir: dir, settings: s, keys: s.keys,
		settingsFile: file,
	}
	return a, front
}

// muteStdout silences writeSyncFrame output during a benchmark.
func muteStdout(b *testing.B) func() {
	b.Helper()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		b.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = null
	return func() {
		os.Stdout = old
		_ = null.Close()
	}
}

// historyOf produces n styled log rows separated by CRLF.
func historyOf(n int) string {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "\x1b[38;2;120;140;160m●\x1b[0m row %04d \x1b[38;2;80;200;120m✓ done\x1b[0m some output text here\r\n", i)
	}
	return sb.String()
}

// BenchmarkIdleTickLoop mirrors one 25ms tick when nothing is dirty: the
// selection tick, an early-returning paint, and the title relay.
func BenchmarkIdleTickLoop(b *testing.B) {
	for _, n := range []int{1, 8, 24} {
		b.Run(fmt.Sprintf("tabs=%d", n), func(b *testing.B) {
			a, _ := benchApp(b, 160, 40, historyOf(1000))
			a.tabs = nil
			for i := range n {
				vt := cvt.NewEmulator(160, 40)
				b.Cleanup(func() { _ = vt.Close() })
				a.tabs = append(a.tabs, &tab{id: fmt.Sprintf("id-%d", i), vt: vt, painted: true, dormant: true, attached: true})
			}
			a.active = a.tabs[0]
			a.active.dormant = false
			restore := muteStdout(b)
			defer restore()
			a.dirty, a.barDirty = true, true
			a.paint()
			now := time.Now()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				a.selectionTick(now)
				a.paint()
				a.relay()
			}
		})
	}
}

// BenchmarkCostPerGoodFrame is one 25ms tick's worth of new output painted
// into a long transcript: vt.Write + dirty + paint.
func BenchmarkCostPerGoodFrame(b *testing.B) {
	a, t := benchApp(b, 120, 36, historyOf(500))
	restore := muteStdout(b)
	defer restore()
	a.dirty = true
	a.paint()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = t.vt.Write([]byte("▌ new line of output from a tool call\r\n"))
		a.dirty = true
		a.paint()
	}
}

// BenchmarkPaintFullRebuild forces every row to change between frames: the
// worst case for row diffs (tab switch, scrollback replay).
func BenchmarkPaintFullRebuild(b *testing.B) {
	a, _ := benchApp(b, 200, 60, historyOf(4000))
	restore := muteStdout(b)
	defer restore()
	a.dirty = true
	a.paint()
	frame := "\x1b[2J\x1b[H" + strings.Repeat("replayed line of transcript text here\r\n", 60)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = a.active.vt.Write([]byte(frame))
		a.dirty = true
		a.paint()
	}
}

// BenchmarkPaintScrollbar measures a scrolled, non-alt-screen paint with the
// launcher scrollbar strip active. This is the withScrollBar hot path.
func BenchmarkPaintScrollbar(b *testing.B) {
	a, t := benchApp(b, 120, 36, historyOf(1500))
	a.settings.scrolling.bar = "on"
	a.total = a.w + scrollBarStripCols
	a.scrollCols = scrollBarStripCols
	a.w = 120
	a.paint()
	restore := muteStdout(b)
	defer restore()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		t.scroll = 300
		a.dirty = true
		a.paint()
	}
}

// BenchmarkPaintManyTabs measures a full bar repaint (barDirty) plus pane
// diff with n tabs, active tab busy so the pulse animation is on.
func BenchmarkPaintManyTabs(b *testing.B) {
	for _, n := range []int{1, 12, 30} {
		b.Run(fmt.Sprintf("tabs=%d", n), func(b *testing.B) {
			a, _ := benchApp(b, 160, 40, historyOf(1000))
			a.tabs = nil
			for i := range n {
				vt := cvt.NewEmulator(160, 40)
				b.Cleanup(func() { _ = vt.Close() })
				a.tabs = append(a.tabs, &tab{
					id: fmt.Sprintf("id-%d", i), vt: vt, painted: true, attached: true,
					label: label{name: fmt.Sprintf("tab-%d", i), busy: i%3 == 0},
				})
			}
			a.active = a.tabs[0]
			a.current = 0
			restore := muteStdout(b)
			defer restore()
			a.dirty, a.barDirty = true, true
			a.paint()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				a.dirty, a.barDirty = true, true
				a.paint()
			}
		})
	}
}

// BenchmarkBarFrameWithTabs measures raw barFrame cost by tab count.
func BenchmarkBarFrameWithTabs(b *testing.B) {
	for _, n := range []int{2, 8, 20, 40} {
		b.Run(fmt.Sprintf("tabs=%d", n), func(b *testing.B) {
			a, _ := benchApp(b, 200, 12, "")
			a.tabs = nil
			for i := range n {
				wt := cvt.NewEmulator(200, 10)
				b.Cleanup(func() { _ = wt.Close() })
				a.tabs = append(a.tabs, &tab{
					id: fmt.Sprintf("id-%d", i), vt: wt, painted: true, attached: true,
					label: label{name: fmt.Sprintf("tab-%d", i), busy: i%3 == 0},
				})
			}
			a.active = a.tabs[0]
			a.current = 0
			now := time.Now()
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				a.animNow = now
				labels := make([]label, len(a.tabs))
				for j, s := range a.tabs {
					labels[j] = a.tabLabel(s)
				}
				a.barFrame(labels)
			}
		})
	}
}

// BenchmarkBarRowsManyTabs measures the barRows() height query used by mouse
// mapping and cursor placement on every paint.
func BenchmarkBarRowsManyTabs(b *testing.B) {
	for _, n := range []int{1, 8, 20, 40} {
		b.Run(fmt.Sprintf("tabs=%d", n), func(b *testing.B) {
			a, _ := benchApp(b, 160, 40, "")
			a.tabs = nil
			for i := range n {
				a.tabs = append(a.tabs, &tab{
					id:    fmt.Sprintf("id-%d", i),
					label: label{name: fmt.Sprintf("tab-%d", i), busy: i%3 == 0},
				})
			}
			a.active = a.tabs[0]
			a.current = 0
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				_ = a.barRows()
			}
		})
	}
}

// BenchmarkFindSpansPerFrame measures a paint with find open, matched, and
// one row scrolled per frame (find highlighting over visible rows).
func BenchmarkFindSpansPerFrame(b *testing.B) {
	a, t := benchApp(b, 120, 36, historyOf(2000))
	a.find = &findState{tab: t, query: "row 12", current: -1}
	a.findUpdate(a.find, false)
	restore := muteStdout(b)
	defer restore()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		t.scroll++
		if t.scroll > 1900 {
			t.scroll = 100
		}
		a.dirty = true
		a.paint()
	}
}

// BenchmarkFindUpdateQueryTyping measures one keystroke in the find box while
// scrolled deep in a full ring (findChanged -> findUpdate -> rescan).
func BenchmarkFindUpdateQueryTyping(b *testing.B) {
	a, t := benchApp(b, 120, 36, historyOf(4000))
	a.find = &findState{tab: t, query: "row", current: -1}
	a.findUpdate(a.find, false)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		a.find.query = fmt.Sprintf("row %d", i%1000)
		a.findUpdate(a.find, true)
	}
}

// BenchmarkSelectionPin measures panSelection at the first drag edge where
// pinSelection copies scrollback rows and renders the full screen.
func BenchmarkSelectionPin(b *testing.B) {
	a, t := benchApp(b, 120, 36, historyOf(4000))
	restore := muteStdout(b)
	defer restore()
	t.scroll = 800
	a.dirty = true
	a.paint()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		a.sel = &selection{start: location{2, 1}, end: location{30, 20}, dragging: true, edge: 1, lines: make([]string, a.h)}
		a.panSelection(1)
	}
	b.StopTimer()
	a.sel = nil
}

// BenchmarkPollPanelIdle measures the 120ms control-file poll with n tabs and
// a typical set of per-tab control files present.
func BenchmarkPollPanelIdle(b *testing.B) {
	for _, n := range []int{1, 8, 24} {
		b.Run(fmt.Sprintf("tabs=%d", n), func(b *testing.B) {
			a, _ := benchApp(b, 120, 36, "")
			dir := a.controlDir
			a.tabs = nil
			for i := range n {
				ch := filepath.Join(dir, fmt.Sprintf("tab%d", i))
				a.tabs = append(a.tabs, &tab{id: fmt.Sprintf("id-%d", i), channel: ch, dormant: true})
			}
			a.active = a.tabs[0]
			for _, suf := range []string{".state", ".subs", ".activity", ".tree", ".id"} {
				if err := os.WriteFile(a.tabs[0].channel+suf, []byte("{}"), 0600); err != nil {
					b.Fatal(err)
				}
			}
			b.ResetTimer()
			for b.Loop() {
				a.pollPanel()
			}
		})
	}
}

// BenchmarkPollSubsessions measures per-tab .subs polling with a fresh file.
func BenchmarkPollSubsessions(b *testing.B) {
	for _, n := range []int{1, 8} {
		b.Run(fmt.Sprintf("tabs=%d", n), func(b *testing.B) {
			a, _ := benchApp(b, 120, 36, "")
			dir := a.controlDir
			a.tabs = nil
			body := []byte(`{"v":1,"session":"` + testSession + `","owner":"owner-1","subs":[{"id":"s1","name":"worker","state":"running","stream":"working"}]}`)
			for i := range n {
				ch := filepath.Join(dir, fmt.Sprintf("tab%d", i))
				t := &tab{id: testSession, channel: ch, dormant: true}
				if err := os.WriteFile(ch+".subs", body, 0600); err != nil {
					b.Fatal(err)
				}
				a.tabs = append(a.tabs, t)
			}
			a.active = a.tabs[0]
			b.ResetTimer()
			for b.Loop() {
				a.pollSubsessions()
			}
		})
	}
}

// BenchmarkWritePathBatch measures a 64KB output burst fed through
// flushTabOutput + paint, matching handleEventBatch's coalescing budget.
func BenchmarkWritePathBatch(b *testing.B) {
	a, t := benchApp(b, 120, 36, "")
	restore := muteStdout(b)
	defer restore()
	a.dirty = true
	a.paint()
	chunk := []byte(strings.Repeat("tool output line with some text in it 0123456789\r\n", 1400))
	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := a.flushTabOutput(t, chunk, time.Now()); err != nil {
			b.Fatal(err)
		}
		a.paint()
	}
}

// BenchmarkBarAnimActive measures bar animation cadence handling and paint
// while a tab is working (80ms bar rebuild cadence).
func BenchmarkBarAnimActive(b *testing.B) {
	a, _ := benchApp(b, 160, 40, historyOf(1000))
	a.tabs[0].working = true
	a.tabs[0].painted = true
	restore := muteStdout(b)
	defer restore()
	a.dirty, a.barDirty = true, true
	a.paint()
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		t := now.Add(time.Duration(i) * 25 * time.Millisecond)
		a.animNow = t
		if a.barAnimationCadence(t) > 0 && t.Sub(a.lastBarAnim) >= 80*time.Millisecond {
			a.barDirty = true
			a.lastBarAnim = t
		}
		a.paint()
	}
}

// BenchmarkHandleEventBatchBurst measures dispatching a full 32-event burst
// through handleEventBatch (maxEventDrainCount), coalescing same-tab PTY
// chunks into one vt.Write. This is the baseline for evaluating a smaller
// per-call byte budget (64KB vs 16KB).
func BenchmarkHandleEventBatchBurst(b *testing.B) {
	a, _ := benchApp(b, 120, 36, "")
	a.events = make(chan event, 64)
	chunk := []byte(strings.Repeat("some tool output line with words 0123456789\r\n", 35))
	t := a.active
	keys := parser{keys: a.keys}
	const burst = 32
	fill := func() {
		for range burst {
			a.events <- event{t: t, data: chunk}
		}
	}
	b.SetBytes(int64(burst * len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		b.StopTimer()
		fill()
		b.StartTimer()
		if stop, err := a.handleEventBatch(<-a.events, &keys); stop || err != nil {
			b.Fatalf("handleEventBatch stop=%v err=%v", stop, err)
		}
	}
}

// BenchmarkRenderFrame isolates vt.Render()+split per live frame on a
// transcript-sized scrollback. Row-level caching (cvt.Touched + LRU) would
// skip most of this work; this is the ceiling it could save per paint.
func BenchmarkRenderFrame(b *testing.B) {
	_, t := benchApp(b, 120, 36, historyOf(2000))
	line := []byte("  output line appended by the running session 0123456789\r\n")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		_, _ = t.vt.Write(line)
		_ = strings.Split(t.vt.Render(), "\n")
	}
}

// BenchmarkEventImmediatePaint measures the marginal cost of painting right
// after a small PTY chunk instead of waiting for the 25ms tick.
func BenchmarkEventImmediatePaint(b *testing.B) {
	a, t := benchApp(b, 120, 36, historyOf(500))
	restore := muteStdout(b)
	defer restore()
	a.dirty, a.barDirty = true, true
	a.paint()
	chunk := []byte("single keypress echo\r\n")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = t.vt.Write(chunk)
		a.dirty = true
		a.paint()
	}
}
