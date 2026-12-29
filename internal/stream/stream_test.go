package stream

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestStreamLineFramingAndSanitization(t *testing.T) {
	st, err := NewLog("abc12345", "", false, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// ANSI color codes, CRLF, standalone CR progress overwrite, control char.
	_, _ = st.Write([]byte("\x1b[32mhello\x1b[0m\x07\r\n10%\r50%\r100%\r\n"))
	// Partial prompt line without trailing newline.
	_, _ = st.Write([]byte("(gdb) "))

	out, err := st.Query(QueryReq{Mode: "tail", Limit: 10})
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
	out, err = st.Query(QueryReq{Mode: "tail", Limit: 10})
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
	stats, err := st.Query(QueryReq{Mode: "stats"})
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
	st, err := NewLog("deadbeef", spool, true, true, nil)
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
	sl, err := st.Query(QueryReq{Mode: "slice", FromLine: 14, ToLine: 17, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sl, "L15: NEEDLE_EARLY secret=1") || !strings.Contains(sl, "L16: NEEDLE_NOISE ignore") {
		t.Fatalf("unexpected slice:\n%s", sl)
	}

	// Search with exclude and context.
	sr, err := st.Query(QueryReq{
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

	for _, q := range []QueryReq{
		{Mode: "tail", FromLine: 10, ToLine: 15, Limit: 1},
		{Mode: "tail", Pattern: "NEEDLE_EARLY"},
	} {
		out, err := st.Query(q)
		if err != nil || !strings.Contains(out, "L15: NEEDLE_EARLY") {
			t.Fatalf("tail lost older match: %s %v", out, err)
		}
	}

	// Stats exposes spool path when exposeSpool=true.
	stats, err := st.Query(QueryReq{Mode: "stats"})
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
	tmpSt, err := NewLog("temp1234", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	tmpPath := tmpSt.spoolPath
	stats2, err := tmpSt.Query(QueryReq{Mode: "stats"})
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
	var events []Event
	st, err := NewLog("feedcafe", "", false, true, func(ev Event) {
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

	wOnce, err := st.AddWatch(WatchReq{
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
	_, err = st.AddWatch(WatchReq{
		Label:      "frida",
		Pattern:    "FRIDA:",
		Mode:       "continuous",
		Wake:       "passive",
		CooldownMs: 250,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.AddWatch(WatchReq{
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
	snapshot := append([]Event(nil), events...)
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
	if st, err := NewLog("test", path, true, true, nil); err == nil {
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
			events := make(chan Event, 2)
			st, err := NewLog("test", "", false, false, func(ev Event) { events <- ev })
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			w, err := st.AddWatch(WatchReq{Pattern: "hit", ContextAfter: 2})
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
	st, err := NewLog("test", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	st.Write([]byte("needle old\n"))
	st.spoolOffset = streamMaxSpoolBytes
	st.Write([]byte(strings.Repeat("other\n", streamRingCap) + "needle new\n"))
	out, err := st.Query(QueryReq{Mode: "search", Pattern: "needle"})
	if err != nil || !strings.Contains(out, "2 match(es)") || !strings.Contains(out, "needle new") {
		t.Fatalf("search lost recent matches: %v %s", err, out)
	}
}

func TestStreamConcurrentWriteAndQuery(t *testing.T) {
	st, err := NewLog("race0001", "", false, false, nil)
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
			_, _ = st.Query(QueryReq{Mode: "tail", Limit: 10})
			_, _ = st.Query(QueryReq{Mode: "stats"})
		}
	}()
	wg.Wait()
}

func parseHintFromLine(t *testing.T, out string) int64 {
	t.Helper()
	const marker = "call shell_query(mode=\"slice\", from_line="
	idx := strings.Index(out, marker)
	if idx < 0 {
		t.Fatalf("missing slice hint in output:\n%s", out)
	}
	rest := out[idx+len(marker):]
	end := strings.IndexByte(rest, ')')
	if end < 0 {
		t.Fatalf("malformed slice hint in output:\n%s", out)
	}
	n, err := strconv.ParseInt(rest[:end], 10, 64)
	if err != nil {
		t.Fatalf("bad slice hint %q: %v", rest[:end], err)
	}
	return n
}

func TestStreamLongLineClipsAndSliceHintAdvances(t *testing.T) {
	st, err := NewLog("clip0001", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	long := strings.Repeat("x", 40000)
	_, _ = st.Write([]byte("L1: start\n" + long + "\nL3: after\n"))

	out, err := st.Query(QueryReq{Mode: "tail", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("tail output is not valid UTF-8")
	}
	if !strings.Contains(out, "L1: start") || !strings.Contains(out, "L3: after") {
		t.Fatalf("long line hid neighbouring lines:\n%s", out)
	}
	if !strings.Contains(out, "L2: x") || !strings.Contains(out, "… (line truncated, 40000 bytes)") {
		t.Fatalf("long line was not clipped with a marker:\n%s", out)
	}
	if got := strings.Count(out, "x"); got <= 0 || got > streamMaxClippedLine {
		t.Fatalf("clipped line kept %d x bytes, want 1..%d", got, streamMaxClippedLine)
	}

	// Many oversized lines must still make forward progress via the hint.
	st2, err := NewLog("clip0002", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	var many strings.Builder
	for range 20 {
		many.WriteString(long)
		many.WriteByte('\n')
	}
	_, _ = st2.Write([]byte(many.String()))
	first, err := st2.Query(QueryReq{Mode: "slice", FromLine: 1, ToLine: 20, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first, "… (line truncated, 40000 bytes)") {
		t.Fatalf("expected clipped rows:\n%s", first)
	}
	from := parseHintFromLine(t, first)
	if from <= 1 || from > 20 {
		t.Fatalf("hint did not advance past written rows: from_line=%d\n%s", from, first)
	}
	second, err := st2.Query(QueryReq{Mode: "slice", FromLine: from, ToLine: 20, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second, fmt.Sprintf("\nL%d: x", from)) {
		t.Fatalf("slice from hint L%d did not resume there:\n%s", from, second)
	}
}

func TestFormatLinesBoundedClipBoundaries(t *testing.T) {
	lines := []Line{
		{Seq: 1, Text: strings.Repeat("a", 32700)},
		{Seq: 2, Text: strings.Repeat("b", 32768)},
		{Seq: 3, Text: strings.Repeat("c", 65536)},
	}
	out := formatLinesBounded(lines, 3, false, "slice")
	if !utf8.ValidString(out) {
		t.Fatal("clipped output is not valid UTF-8")
	}
	if !strings.Contains(out, "L1: "+strings.Repeat("a", 32700)) {
		t.Fatal("32700-byte line should fit intact")
	}
	if !strings.Contains(out, "… (line truncated, 32768 bytes)") {
		t.Fatalf("32768-byte line should be clipped:\n%s", out)
	}
	if len(out) > streamMaxQueryOutput+200 {
		t.Fatalf("bounded output too large: %d bytes", len(out))
	}

	// Multibyte rune at the 4 KiB clip boundary must not be split.
	uni := formatLinesBounded([]Line{{Seq: 1, Text: strings.Repeat("中", 20000)}}, 1, false, "tail")
	if !utf8.ValidString(uni) || strings.ContainsRune(uni, utf8.RuneError) {
		t.Fatalf("unibyte clip corrupted UTF-8: %q", uni[:80])
	}
	if !strings.Contains(uni, "… (line truncated, 60000 bytes)") || strings.Count(uni, "中") != streamMaxClippedLine/3 {
		t.Fatalf("unexpected multibyte clip: %q", uni)
	}
	// Single huge line still advances the slice hint.
	huge := formatLinesBounded([]Line{{Seq: 7, Text: strings.Repeat("z", 60000)}}, 7, false, "slice")
	if !strings.Contains(huge, "L7: zzz") || !strings.Contains(huge, "line truncated, 60000 bytes") {
		t.Fatalf("single huge line was dropped instead of clipped:\n%s", huge)
	}

	if got := truncateUTF8("a中b", 2); got != "a" {
		t.Fatalf("truncateUTF8 split rune: %q", got)
	}
	if got := truncateUTF8("a中b", 4); got != "a中" {
		t.Fatalf("truncateUTF8 = %q, want a中", got)
	}
}

func ringSnapshot(t *testing.T, st *Log) []Line {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]Line, st.ringLen)
	for i := 0; i < st.ringLen; i++ {
		out[i] = st.ring[(st.ringStart+i)%streamRingCap]
	}
	return out
}

func TestStreamPartialSplitKeepsUTF8AndANSI(t *testing.T) {
	t.Run("utf8", func(t *testing.T) {
		st, err := NewLog("utf8sp01", "", false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		text := strings.Repeat("中", 30000)
		_, _ = st.Write([]byte(text + "\n"))
		lines := ringSnapshot(t, st)
		if len(lines) != 2 {
			t.Fatalf("expected forced split into 2 lines, got %d", len(lines))
		}
		if lines[0].Text+lines[1].Text != text {
			t.Fatalf("split corrupted multibyte text: lens %d + %d", len(lines[0].Text), len(lines[1].Text))
		}
		if !utf8.ValidString(lines[0].Text) || !utf8.ValidString(lines[1].Text) {
			t.Fatal("split produced invalid UTF-8")
		}
	})

	t.Run("csi", func(t *testing.T) {
		st, err := NewLog("ansisp01", "", false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		prefix := strings.Repeat("A", streamPartialCap-2)
		_, _ = st.Write([]byte(prefix + "\x1b[31m" + strings.Repeat("C", 100) + "\n"))
		lines := ringSnapshot(t, st)
		if len(lines) != 2 {
			t.Fatalf("expected split before CSI sequence, got %d lines", len(lines))
		}
		if lines[0].Text != prefix {
			t.Fatalf("first line leaked escape bytes: tail %q", lines[0].Text[max(0, len(lines[0].Text)-10):])
		}
		if lines[1].Text != strings.Repeat("C", 100) {
			t.Fatalf("second line corrupted by split escape: %q", lines[1].Text)
		}
	})

	t.Run("osc", func(t *testing.T) {
		st, err := NewLog("ansisp02", "", false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		prefix := strings.Repeat("A", streamPartialCap-3)
		_, _ = st.Write([]byte(prefix + "\x1b]0;title\x07" + strings.Repeat("D", 10) + "\n"))
		lines := ringSnapshot(t, st)
		if len(lines) != 2 {
			t.Fatalf("expected split before OSC sequence, got %d lines", len(lines))
		}
		if lines[0].Text != prefix {
			t.Fatalf("first line leaked OSC bytes: tail %q", lines[0].Text[max(0, len(lines[0].Text)-10):])
		}
		if lines[1].Text != strings.Repeat("D", 10) {
			t.Fatalf("second line corrupted by split OSC: %q", lines[1].Text)
		}
	})
}

func TestStreamCleanLineStripsC1Controls(t *testing.T) {
	st, err := NewLog("c1ctrl01", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, _ = st.Write([]byte("ok\u0085bad\u009b31m\u007fx\tz\n"))
	lines := ringSnapshot(t, st)
	if len(lines) != 1 {
		t.Fatalf("unexpected line count %d", len(lines))
	}
	if got, want := lines[0].Text, "okbad31mx\tz"; got != want {
		t.Fatalf("C1 not stripped: got %q want %q", got, want)
	}
}

func TestStreamOnceWatchMapStaysBounded(t *testing.T) {
	st, err := NewLog("watch000", "", false, false, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for range streamMaxDoneWatches + 24 {
		if _, err := st.AddWatch(WatchReq{Pattern: "HIT"}); err != nil {
			t.Fatalf("AddWatch failed: %v", err)
		}
		_, _ = st.Write([]byte("HIT\n"))
	}
	st.mu.Lock()
	n := len(st.watches)
	st.mu.Unlock()
	if n > streamMaxDoneWatches {
		t.Fatalf("done once-watches not pruned: %d entries (cap %d)", n, streamMaxDoneWatches)
	}
	if n == 0 {
		t.Fatal("all fired watches were dropped; expected recent ones retained")
	}
	if _, err := st.AddWatch(WatchReq{Pattern: "HIT"}); err != nil {
		t.Fatalf("watch capacity leaked after pruning: %v", err)
	}
}

func TestStreamTailPatternScansChunksBackwards(t *testing.T) {
	dir := t.TempDir()
	st, err := NewLog("tailchk1", filepath.Join(dir, "s.log"), true, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	const total = 17000
	hitLines := map[int]bool{9: true, 8200: true, 8201: true, 17000: true}
	var b strings.Builder
	for i := 1; i <= total; i++ {
		if hitLines[i] {
			fmt.Fprintf(&b, "HIT line %d\n", i)
		} else {
			fmt.Fprintf(&b, "plain %d\n", i)
		}
	}
	_, _ = st.Write([]byte(b.String()))

	out, err := st.Query(QueryReq{Mode: "tail", Pattern: "HIT", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"L8200: HIT", "L8201: HIT", "L17000: HIT"} {
		if !strings.Contains(out, want) {
			t.Fatalf("tail missed %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "L9: HIT") {
		t.Fatalf("limit=3 should exclude oldest match:\n%s", out)
	}
	out, err = st.Query(QueryReq{Mode: "tail", Pattern: "HIT", Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "L9: HIT") || !strings.Contains(out, "[tail L9..L17000 of 17000]") {
		t.Fatalf("limit=4 should reach oldest match:\n%s", out)
	}
	out, err = st.Query(QueryReq{Mode: "tail", Pattern: "HIT", ToLine: 8205, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "L8201: HIT") || !strings.Contains(out, "L8200: HIT") || strings.Contains(out, "L17000") {
		t.Fatalf("tail range filter broke chunk scan:\n%s", out)
	}
}

func TestStreamSearchAdjacentMatchesKeepContextAfter(t *testing.T) {
	st, err := NewLog("srchctx1", "", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, _ = st.Write([]byte("hit A\nhit B\nx3\nx4\ntail\n"))

	out, err := st.Query(QueryReq{Mode: "search", Pattern: "hit", Context: 2, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(out, "---\n")
	if len(blocks) != 2 {
		t.Fatalf("expected header+hit A and hit B blocks, got %d:\n%s", len(blocks), out)
	}
	a, b := blocks[0], blocks[1]
	if !strings.HasPrefix(a, "2 match(es)") {
		t.Fatalf("missing header:\n%s", a)
	}
	if !strings.Contains(a, "> L1: hit A") || !strings.Contains(a, "  L2: hit B") || !strings.Contains(a, "  L3: x3") || strings.Contains(a, "L4:") {
		t.Fatalf("hit A context wrong:\n%s", a)
	}
	if !strings.Contains(b, "  L1: hit A") || !strings.Contains(b, "> L2: hit B") || !strings.Contains(b, "  L3: x3") || !strings.Contains(b, "  L4: x4") {
		t.Fatalf("hit B context wrong (adjacent match swallowed):\n%s", b)
	}

	// Limits still count total matches while context keeps flowing.
	out, err = st.Query(QueryReq{Mode: "search", Pattern: "hit", Context: 2, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "2 match(es)") || !strings.Contains(out, "  L3: x3") {
		t.Fatalf("limit=1 context wrong:\n%s", out)
	}
}

func TestStreamBufferedSpoolVisibleWithoutClose(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "s.log")
	st, err := NewLog("spoolvis", spool, true, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.Write([]byte("alpha\nbeta\ngamma\n"))
	out, err := st.Query(QueryReq{Mode: "slice", FromLine: 1, ToLine: 3})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "L1: alpha") || !strings.Contains(out, "L3: gamma") {
		t.Fatalf("slice missed buffered test lines:\n%s", out)
	}
	fi, err := os.Stat(spool)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != st.spoolOffset {
		t.Fatalf("spool file size %d != spoolOffset %d after query flush", fi.Size(), st.spoolOffset)
	}
	_, _ = st.Write([]byte("delta\n"))
	st.Flush()
	fi, err = os.Stat(spool)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != st.spoolOffset {
		t.Fatalf("spool file size %d != spoolOffset %d after Flush", fi.Size(), st.spoolOffset)
	}
	st.Close()
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "alpha\nbeta\ngamma\ndelta\n" {
		t.Fatalf("spool file content mismatch: %q", data)
	}
}
