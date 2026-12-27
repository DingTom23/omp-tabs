package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStreamLineFramingAndSanitization(t *testing.T) {
	st, err := newStreamLog("abc12345", "", false, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// ANSI color codes, CRLF, standalone CR progress overwrite, control char.
	_, _ = st.Write([]byte("\x1b[32mhello\x1b[0m\x07\r\n10%\r50%\r100%\r\n"))
	// Partial prompt line without trailing newline.
	_, _ = st.Write([]byte("(gdb) "))

	out, err := st.Query(streamQueryReq{Mode: "tail", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "L1: hello") || !strings.Contains(out, "L2: 100%") {
		t.Fatalf("unexpected tail before flush: %s", out)
	}
	if strings.Contains(out, "\x1b[") || strings.Contains(out, "\x07") {
		t.Fatalf("unsanitized output: %q", out)
	}

	// Idle timer should flush partial prompt line.
	time.Sleep(streamPartialFlush + 100*time.Millisecond)
	out, err = st.Query(streamQueryReq{Mode: "tail", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "L3: (gdb) ") {
		t.Fatalf("expected flushed partial prompt line, got:\n%s", out)
	}

	// Oversized line without newline must force-split at streamPartialCap.
	big := strings.Repeat("A", streamPartialCap+100)
	_, _ = st.Write([]byte(big))
	st.Flush()
	stats, err := st.Query(streamQueryReq{Mode: "stats"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stats, "total_lines: 5") {
		t.Fatalf("expected forced split to yield 5 total lines, got:\n%s", stats)
	}
}

func TestStreamRingSpoolSliceSearchStats(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "logs", "stream.log")
	st, err := newStreamLog("deadbeef", spool, true, true, nil)
	if err != nil {
		t.Fatal(err)
	}

	total := streamRingCap + 200
	var b strings.Builder
	for i := 1; i <= total; i++ {
		if i == 15 {
			b.WriteString("NEEDLE_EARLY secret=1\n")
		} else if i == 16 {
			b.WriteString("NEEDLE_NOISE ignore\n")
		} else {
			b.WriteString("line ")
			b.WriteString(strings.Repeat("x", 10))
			b.WriteByte('\n')
		}
	}
	if _, err := st.Write([]byte(b.String())); err != nil {
		t.Fatal(err)
	}

	// Slice old line that was evicted from ring buffer (must hit sparse disk index).
	sl, err := st.Query(streamQueryReq{Mode: "slice", FromLine: 14, ToLine: 17, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sl, "L15: NEEDLE_EARLY secret=1") || !strings.Contains(sl, "L16: NEEDLE_NOISE ignore") {
		t.Fatalf("unexpected slice:\n%s", sl)
	}

	// Search with exclude and context.
	sr, err := st.Query(streamQueryReq{
		Mode:    "search",
		Pattern: "NEEDLE_",
		Exclude: "NOISE",
		Context: 1,
		Limit:   10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sr, "1 match(es)") || !strings.Contains(sr, "> L15: NEEDLE_EARLY") || !strings.Contains(sr, "  L14:") || !strings.Contains(sr, "  L16:") {
		t.Fatalf("unexpected search:\n%s", sr)
	}

	for _, q := range []streamQueryReq{
		{Mode: "tail", FromLine: 10, ToLine: 15, Limit: 1},
		{Mode: "tail", Pattern: "NEEDLE_EARLY"},
	} {
		out, err := st.Query(q)
		if err != nil || !strings.Contains(out, "L15: NEEDLE_EARLY") {
			t.Fatalf("tail lost older match: %s %v", out, err)
		}
	}

	// Stats exposes spool path when exposeSpool=true.
	stats, err := st.Query(streamQueryReq{Mode: "stats"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stats, spool) || !strings.Contains(stats, "total_lines: 4296") {
		t.Fatalf("unexpected stats:\n%s", stats)
	}

	// Explicit spool file persists after Close.
	st.Close()
	if _, err := os.Stat(spool); err != nil {
		t.Fatalf("expected kept spool file to exist: %v", err)
	}

	// Auto temp spool is removed on Close.
	tmpSt, err := newStreamLog("temp1234", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := tmpSt.spoolPath
	stats2, err := tmpSt.Query(streamQueryReq{Mode: "stats"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stats2, tmpPath) {
		t.Fatalf("hidden spool path leaked in stats: %s", stats2)
	}
	tmpSt.Close()
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("expected temp spool file to be deleted on Close, err=%v", err)
	}
}

func TestStreamWatchOnceContinuousAndExit(t *testing.T) {
	var mu sync.Mutex
	var events []watchEvent
	st, err := newStreamLog("feedcafe", "", false, true, func(ev watchEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Pre-existing line must NOT trigger watches added later.
	_, _ = st.Write([]byte("BREAK old-hit\n"))

	wOnce, err := st.AddWatch(watchAddReq{
		Label:         "bp",
		Pattern:       "BREAK",
		Exclude:       "ignore",
		Mode:          "once",
		Wake:          "turn",
		ContextBefore: 1,
		ContextAfter:  1,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.AddWatch(watchAddReq{
		Label:      "frida",
		Pattern:    "FRIDA:",
		Mode:       "continuous",
		Wake:       "passive",
		CooldownMs: 250,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.AddWatch(watchAddReq{
		Label:  "done",
		OnExit: true,
		Mode:   "once",
		Wake:   "turn",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Excluded line should not trigger wOnce.
	_, _ = st.Write([]byte("BREAK ignore\n"))
	// Real match with context_before and context_after.
	_, _ = st.Write([]byte("before-ctx\nBREAK main+0x10\nafter-ctx\nBREAK second-hit\n"))
	// Burst of continuous hits during cooldown.
	_, _ = st.Write([]byte("FRIDA: msg1\nFRIDA: msg2\nFRIDA: msg3\n"))

	time.Sleep(400 * time.Millisecond)

	mu.Lock()
	snapshot := append([]watchEvent(nil), events...)
	mu.Unlock()

	var onceCount, fridaCount int
	var sawCoalesced bool
	for _, ev := range snapshot {
		if ev.WatchID == wOnce.ID {
			onceCount++
			if ev.Line != "BREAK main+0x10" || len(ev.Before) != 1 || len(ev.After) != 1 {
				t.Fatalf("unexpected once event: %+v", ev)
			}
			if ev.Before[0].Text != "before-ctx" || ev.After[0].Text != "after-ctx" {
				t.Fatalf("unexpected context lines: before=%+v after=%+v", ev.Before, ev.After)
			}
		}
		if ev.Label == "frida" {
			fridaCount++
			if ev.Coalesced == 2 && ev.Line == "FRIDA: msg3" && ev.Wake == "passive" {
				sawCoalesced = true
			}
		}
	}
	if onceCount != 1 {
		t.Fatalf("expected once watch to fire exactly once, got %d (%+v)", onceCount, snapshot)
	}
	if fridaCount != 2 || !sawCoalesced {
		t.Fatalf("expected initial + coalesced summary for continuous watch, got %d events: %+v", fridaCount, snapshot)
	}

	// Exit should trigger the on_exit watch with exit code.
	st.NotifyExit(42)
	mu.Lock()
	defer mu.Unlock()
	var sawExit bool
	for _, ev := range events {
		if ev.Kind == "exit" && ev.Label == "done" && ev.ExitCode != nil && *ev.ExitCode == 42 {
			sawExit = true
		}
	}
	if !sawExit {
		t.Fatalf("expected exit watch event with code 42, got %+v", events)
	}
}

func TestStreamPreservesExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "output.log")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if st, err := newStreamLog("test", path, true, true, nil); err == nil {
		st.Close()
		t.Error("opened an existing file as a fresh spool")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "keep" {
		t.Fatalf("original file changed: %q, %v", b, err)
	}
}

func TestStreamWithdrawPendingMatch(t *testing.T) {
	for _, action := range []string{"remove", "clear"} {
		t.Run(action, func(t *testing.T) {
			events := make(chan watchEvent, 2)
			st, err := newStreamLog("test", "", false, false, func(ev watchEvent) { events <- ev })
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			w, err := st.AddWatch(watchAddReq{Pattern: "hit", ContextAfter: 2})
			if err != nil {
				t.Fatal(err)
			}
			st.Write([]byte("hit\n"))
			if action == "clear" {
				st.ClearWatches()
			} else if !st.RemoveWatch(w.ID) {
				t.Fatal("could not remove pending watch")
			}
			st.Write([]byte("after\nmore\n"))
			st.NotifyExit(0)
			select {
			case ev := <-events:
				t.Fatalf("removed watch still fired: %s", ev.WatchID)
			default:
			}
		})
	}
}

func TestStreamSearchAfterSpoolLimit(t *testing.T) {
	st, err := newStreamLog("test", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Write([]byte("needle old\n"))
	st.spoolOffset = streamMaxSpoolBytes
	st.Write([]byte(strings.Repeat("other\n", streamRingCap) + "needle new\n"))
	out, err := st.Query(streamQueryReq{Mode: "search", Pattern: "needle"})
	if err != nil || !strings.Contains(out, "2 match(es)") || !strings.Contains(out, "needle new") {
		t.Fatalf("search lost recent matches: %v %s", err, out)
	}
}

func TestStreamConcurrentWriteAndQuery(t *testing.T) {
	st, err := newStreamLog("race0001", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 200 {
			_, _ = st.Write([]byte("event item\n"))
			if i%50 == 0 {
				st.Flush()
			}
		}
	}()
	go func() {
		defer wg.Done()
		for range 50 {
			_, _ = st.Query(streamQueryReq{Mode: "tail", Limit: 10})
			_, _ = st.Query(streamQueryReq{Mode: "stats"})
		}
	}()
	wg.Wait()
}
