package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestFoldIndexRemapsSelectionAndInvalidatesOldSession(t *testing.T) {
	a := foldTestPane(t, 8, "● Running 2 commands  #2 ▾\r\n  ├ ● c  #2.1 ▸\r\n  └ ● d  #2.2 ▸\r\nprompt")
	tab := a.active
	write := func(epoch, refs string) {
		data := "{\"v\":1,\"epoch\":\"" + epoch + "\",\"refs\":" + refs + "}"
		if err := os.WriteFile(tab.channel+".cards", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		a.repaint(t)
	}
	epoch := newID()
	write(epoch, "{\"2.1\":17,\"2.2\":18}")
	sendKeys(t, a, "\x1b[18;3~")
	tab.detailFocus = "2.2"
	a.foldDown, a.foldID = tab, "2.2"
	feed(t, tab, replay+"● Running 3 commands  #2 ▾\r\n  ├ ● c  #2.1 ▸\r\n  ├ ● Write  #2.2 ▸\r\n  └ ● d  #2.3 ▸\r\nprompt")
	write(epoch, "{\"2.1\":17,\"2.2\":19,\"2.3\":18}")
	if tab.cardFocus != "2.3" || tab.detailFocus != "2.3" || a.foldDown != nil || !hasCardFocus(a.frames[3]) {
		t.Fatalf("remapped focus=%s detail=%s", tab.cardFocus, tab.detailFocus)
	}
	sendKeys(t, a, "\x0f")
	if got := foldFile(t, tab); got != "@"+epoch+"/18/2.3" {
		t.Fatalf("packet %q", got)
	}
	write(newID(), "{\"2.3\":18}")
	if tab.cardFocus != "" || tab.detailFocus != "" || tab.foldView != nil {
		t.Fatal("session switch retained stale anchors")
	}
}

func foldTestPane(t *testing.T, h int, body string) *app {
	t.Helper()
	a := livePane(t, 72, h, body)
	findSetup(t, a)
	a.repaint(t)
	return a
}

func TestFoldInputBoundaries(t *testing.T) {
	a := foldTestPane(t, 6, "● echo hi  #1.1 ▸\r\nprompt")
	sendKeys(t, a, "\x1b[19;3~", "\x0f\x0fx")
	if got := foldFile(t, a.active); got != "1.1\n1.1" || len(a.active.out) != 1 || string(<-a.active.out) != "x" {
		t.Fatalf("batch %q", got)
	}
	sendKeys(t, a, "\x1bf", "echo", "\x1b[200~\x0f\x1b[201~")
	if got := foldFile(t, a.active); got != "1.1\n1.1" {
		t.Fatalf("pasted control toggled %q", got)
	}
}

func TestFoldFocusAfterAutoCloseAndRemoval(t *testing.T) {
	a := foldTestPane(t, 6, "● Ran 2 commands  #1 ▾\r\n  ├ ● a  #1.1 ▸\r\n  └ ● b  #1.2 ▸\r\nprompt")
	sendKeys(t, a, "\x1b[18;3~")
	feed(t, a.active, replay+"  Ran 2 commands  #1 ▸\r\n● reply\r\nprompt")
	a.repaint(t)
	if a.active.cardFocus != "1" || !hasCardFocus(a.frames[0]) {
		t.Error("selection did not follow auto-close")
	}
	sendKeys(t, a, "\x0f")
	if got := foldFile(t, a.active); got != "1" || a.active.cardFocus != "1" {
		t.Fatalf("hidden child consumed toggle %q", got)
	}
	feed(t, a.active, replay+"new session\r\nprompt")
	a.repaint(t)
	sendKeys(t, a, "\x0f")
	if len(a.active.out) != 1 || string(<-a.active.out) != "\x0f" {
		t.Fatal("vanished group swallowed global toggle")
	}
}

func TestFoldGlobalReplayChunking(t *testing.T) {
	for _, insertAt := range []int{10, 65} {
		for _, split := range []bool{false, true} {
			prefix := countedRows("line", 1, insertAt)
			suffix := countedRows("line", insertAt+1, 80) + "prompt"
			a := foldTestPane(t, 7, prefix+"  echo a  #1.1 ▸\r\n"+suffix)
			a.scrollBy(20)
			start := a.repaint(t)[0]
			sendKeys(t, a, "\x0f")
			rest := "  bash echo a\r\n" + countedRows("output", 1, 12) + suffix
			if split {
				feed(t, a.active, replay+prefix)
				if row := a.repaint(t)[0]; row != start {
					t.Errorf("partial frame %q, want %q", row, start)
				}
				feed(t, a.active, rest)
			} else {
				feed(t, a.active, replay+prefix+rest)
			}
			a.active.rebuilding(time.Now().Add(ctrlORebuildQuiet + time.Millisecond))
			if row := a.repaint(t)[0]; row != start {
				t.Errorf("insert at %d, split=%v: %q -> %q", insertAt, split, start, row)
			}
		}
	}
}

func TestGlobalDetailsHidesPartialFramesAtBottom(t *testing.T) {
	for _, clear := range []bool{false, true} {
		a := foldTestPane(t, 7, "  command  #1.1 ▸\r\nlast reply\r\nprompt")
		before := strings.Join(a.repaint(t), "\n")
		sendKeys(t, a, "\x1b[111;6u")
		// ConPTY can send mode changes first, then either append output
		// or clear history (even with ED 3 split across two reads).
		feed(t, a.active, "\x1b[?2004h")
		if clear {
			feed(t, a.active, "\x1b[H\x1b[2J\x1b[3", "Jpartial")
		} else {
			feed(t, a.active, countedRows("output", 1, 250))
		}
		if got := strings.Join(a.repaint(t), "\n"); got != before {
			t.Fatalf("clear=%v: partial replay reached the screen:\n%s", clear, got)
		}
		feed(t, a.active, "\r\n"+countedRows("output", 251, 300)+"last reply\r\nprompt")
		if a.active.rebuilding(time.Now().Add(ctrlORebuildQuiet + time.Millisecond)) {
			t.Fatal("finished replay held the live edge")
		}
		if got := strings.Join(a.repaint(t), "\n"); a.active.scroll != 0 || !strings.HasSuffix(got, "output 300\nlast reply\nprompt") {
			t.Fatalf("clear=%v: lost live edge:\n%s", clear, got)
		}
	}
}

func TestGlobalDetailsAtBottomTracksFullRingButIgnoresSpinner(t *testing.T) {
	a := foldTestPane(t, 7, countedRows("line", 1, 300)+"prompt")
	tab := a.active
	tab.beginReadingReplay()
	start := time.Now()
	write := func(at time.Duration, s string) {
		t.Helper()
		if err := tab.output([]byte(s), start.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	write(0, "\x1b[?2004h")
	if tab.rebuilding(start) {
		t.Fatal("a mode update blocked the live edge")
	}
	write(0, "\r\nfirst chunk")
	write(liveReplayQuiet/2, "\r\nsecond chunk")
	if !tab.rebuilding(start.Add(liveReplayQuiet)) {
		t.Fatal("a full ring released the frame between chunks")
	}
	write(liveReplayQuiet, "\r\x1b[2Kworking")
	if tab.rebuilding(start.Add(3 * liveReplayQuiet / 2)) {
		t.Fatal("a spinner prolonged the hold")
	}
}

func TestFoldSearchRetainsCardOnReplay(t *testing.T) {
	for _, split := range []bool{false, true} {
		prefix := countedRows("line", 1, 3) + "  IRC A  #N1 ▸\r\n" + countedRows("line", 4, 21)
		suffix := countedRows("line", 22, 51) + "prompt"
		a := foldTestPane(t, 8, prefix+"  IRC B  #N2 ▸\r\n"+suffix)
		sendKeys(t, a, "\x1bf", "IRC", "\r")
		a.repaint(t)
		sendKeys(t, a, "\x0f")
		rest := "● IRC B  #N2 ▾\r\n│ foo\r\n╰ Copy   #N2\r\n" + suffix
		if split {
			feed(t, a.active, replay+prefix)
			a.find.stale = true
			a.repaint(t)
			feed(t, a.active, rest)
		} else {
			feed(t, a.active, replay+prefix+rest)
		}
		a.find.stale = true
		a.repaint(t)
		sendKeys(t, a, "\x0f")
		if got := foldFile(t, a.active); got != "N2\nN2" || a.find.current != 1 {
			t.Errorf("split=%v toggled %q, match %d", split, got, a.find.current)
		}
	}
}

func TestFoldPartialRailAndPreview(t *testing.T) {
	a := foldTestPane(t, 6, "● hello  #1.1 ▾\r\n  │ hello\r\n"+strings.Repeat("  │ hi\r\n", 4)+"  ╰ Copy   #1.1\r\nprompt")
	a.scrollBy(2)
	a.repaint(t)
	for _, release := range []bool{false, true} {
		a.pointer(pointer{code: 0, x: 5, y: a.screenY(1), release: release})
	}
	a.repaint(t)
	if a.active.cardFocus != "1.1" || !hasCardFocus(a.frames[1]) {
		t.Error("clipped footer lost rail focus")
	}
	lines := []string{"● echo  #1.1 ▸", "  ⎿ needle  #99 ▸", "    second line  #88 ▸", "  ordinary reply"}
	for i := 1; i < 3; i++ {
		if got := findCardRef(lines, i); got != "1.1" {
			t.Errorf("preview picked %q", got)
		}
	}
	if got := findCardRef([]string{"● echo  #1.1 ▾", "  │ hello", "  ╰ Copy   #1.1", "  ordinary reply"}, 3); got != "" {
		t.Errorf("prose selected %q", got)
	}
}

func TestFoldGlobalShortcut(t *testing.T) {
	for _, seq := range []string{"\x1b[111;6u", "\x1b[79;24;15;1;24;1_"} {
		a := foldTestPane(t, 6, "● echo hi  #1.1 ▸\r\nprompt")
		sendKeys(t, a, "\x1b[19;3~")
		p := parser{keys: a.keys, records: true}
		p.feed(a, []byte(seq))
		if len(a.active.out) != 1 || string(<-a.active.out) != "\x0f" || a.active.cardFocus != "" || a.active.ctrlOReplay.IsZero() || foldFile(t, a.active) != "" {
			t.Fatalf("global shortcut %q", seq)
		}
	}
}

func TestFoldCustomGlobalAndWin32Records(t *testing.T) {
	a := foldTestPane(t, 6, "● echo hi  #1.1 ▸\r\nprompt")
	s, issues := parseSettings([]byte("keys:\n  globalDetails: Alt+K\n"))
	if len(issues) > 0 || s.nativeHint() != "Alt+K" || s.sameLook(a.settings) {
		t.Fatalf("custom native key %s, %v", s.nativeHint(), issues)
	}
	a.settings, a.keys = s, s.keys
	a.active.modes[9001] = true
	sendKeys(t, a, "\x1bf", "echo", "\x1bk")
	if len(a.active.out) != 1 || a.find == nil {
		t.Fatal("no explicit global shortcut in search")
	}
	b := <-a.active.out
	down, n := readRecord(b)
	if n <= 0 || down.sequence() != "\x1b[111;5u" || down.down != 1 {
		t.Fatalf("bad native press %q", b)
	}
	up, m := readRecord(b[n:])
	if m <= 0 || n+m != len(b) || up.vk != down.vk || up.down != 0 {
		t.Fatalf("bad native release %q", b)
	}
	disabled, issues := parseSettings([]byte("keys:\n  globalDetails: \"\"\n"))
	if len(issues) > 0 || disabled.nativeHint() != "Esc → Ctrl+O" {
		t.Fatal("disabled binding hint", issues)
	}
}

func TestFoldClippedRailAndOffscreenToggle(t *testing.T) {
	a := foldTestPane(t, 5, "● echo hi  #1.1 ▾\r\n"+strings.Repeat("  │ hi\r\n", 10)+"  ╰ Copy   #1.1\r\n"+countedRows("next", 1, 12)+"prompt")
	tab := a.active
	a.scrollBy(tab.vt.ScrollbackLen() - 3)
	a.repaint(t)
	a.clickCardFocus(pointer{x: 4, y: a.screenY(1)})
	a.repaint(t)
	if tab.cardFocus != "1.1" || !hasCardFocus(a.frames[1]) {
		t.Fatal("both ends clipped")
	}
	a.scrollBy(-30)
	a.repaint(t)
	sendKeys(t, a, "\x0f")
	a.repaint(t)
	if frameWith(a, "#1.1") < 0 || foldFile(t, tab) != "1.1" {
		t.Fatal("selected target stayed offscreen")
	}
}

func TestFoldManualScrollCancelsNativeReplay(t *testing.T) {
	a := foldTestPane(t, 7, countedRows("row", 1, 80)+"prompt")
	a.scrollBy(20)
	sendKeys(t, a, "\x0f")
	feed(t, a.active, replay+countedRows("row", 1, 40))
	if !a.active.rebuilding(time.Now()) {
		t.Fatal("replay did not hold")
	}
	a.scrollBy(2)
	if a.active.reading != nil || a.active.rebuilding(time.Now()) {
		t.Fatal("manual scroll left an active replay")
	}
}

func TestFoldClickWhileOldFrameShownUsesPaintedCardIdentity(t *testing.T) {
	a := foldTestPane(t, 8, "● Running 2 commands  #2 ▾\r\n  ├ ● c  #2.1 ▸\r\n  └ ● d  #2.2 ▸\r\nprompt")
	tab := a.active
	epoch := newID()
	write := func(refs string) {
		data := "{\"v\":1,\"epoch\":\"" + epoch + "\",\"refs\":" + refs + "}"
		if err := os.WriteFile(tab.channel+".cards", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("{\"2.1\":17,\"2.2\":18}")
	a.repaint(t)
	if tab.frameCards == nil || tab.frameCards.Refs["2.2"] != 18 {
		t.Fatal("frame did not record its card index")
	}
	// The extension reorders items and publishes a new index while the old
	// frame is still on screen (e.g. during a replay or a waiting paint).
	write("{\"2.1\":17,\"2.2\":19,\"2.3\":18}")
	a.syncCardIndex(tab)
	os.Remove(tab.channel + ".fold")
	a.sendFold(tab, "2.2")
	if got := foldFile(t, tab); got != "@"+epoch+"/18/2.3" {
		t.Fatalf("old-frame click packet %q, want the old item under its new label", got)
	}
	// An item removed from the group in the current index is not toggled.
	write("{\"2.1\":17,\"2.2\":19}")
	a.syncCardIndex(tab)
	os.Remove(tab.channel + ".fold")
	a.sendFold(tab, "2.2")
	if got := foldFile(t, tab); got != "" {
		t.Fatalf("removed item still sent %q", got)
	}
}

func TestDetailWheelAndPagingWhenFooterOffscreen(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 20; i++ {
		b.WriteString(fmt.Sprintf("line %d\r\n", i))
	}
	b.WriteString("  └ ● long output  seq 60  #3.1 ▾\r\n")
	for i := 0; i < 16; i++ {
		b.WriteString(fmt.Sprintf("    │ row %d\r\n", i))
	}
	b.WriteString("    ╰ 16 more ↓   Copy   #3.1\r\nprompt")
	a := foldTestPane(t, 8, b.String())
	tab := a.active
	tab.detailFocus = "3.1"
	// Scroll up until the rail is visible but its footer is below the pane.
	rail := -1
	for step := 1; step <= 40 && rail < 0; step++ {
		a.scrollBy(1)
		a.repaint(t)
		hasRail, hasFooter := false, false
		for i, f := range a.frames {
			line := ansi.Strip(f)
			if detailFooter.MatchString(line) {
				hasFooter = true
			}
			if onRail(line) {
				hasRail = true
				if rail < 0 {
					rail = i
				}
			}
		}
		if hasFooter || !hasRail {
			rail = -1
		}
	}
	if rail < 0 {
		t.Fatal("could not scroll to a rail-only viewport")
	}
	y := rail + a.barRows() + 1
	os.Remove(tab.channel + ".fold")
	if !a.scrollDetail(pointer{code: 65, x: 8, y: y}) {
		t.Fatal("wheel down ignored while the footer is below the viewport")
	}
	if got := foldFile(t, tab); !strings.Contains(got, "3.1:down") {
		t.Fatalf("wheel down sent %q", got)
	}
	os.Remove(tab.channel + ".fold")
	if !a.scrollDetail(pointer{code: 64, x: 8, y: y}) {
		t.Fatal("wheel up ignored while the footer is below the viewport")
	}
	if got := foldFile(t, tab); !strings.Contains(got, "3.1:up") {
		t.Fatalf("wheel up sent %q", got)
	}
	os.Remove(tab.channel + ".fold")
	if !a.pageDetail(":next") {
		t.Fatal("PgDn ignored while the footer is below the viewport")
	}
	if got := foldFile(t, tab); !strings.Contains(got, "3.1:next") {
		t.Fatalf("PgDn sent %q", got)
	}
}

func TestFoldButtonHitboxesExcludeAdjacentCells(t *testing.T) {
	a := foldViewport(t, 30)
	tab := a.active
	line := "    ╰ 16 more ↓   Copy   #3.1"
	a.frames = make([]string, 6)
	a.frames[2] = line
	y := a.barRows() + 1 + 2
	for _, label := range []string{"16 more ↓", "Copy"} {
		at := strings.Index(line, label)
		if at < 0 {
			t.Fatalf("%q missing", label)
		}
		start := ansi.StringWidth(line[:at]) + 1
		width := ansi.StringWidth(label)
		inside := a.foldedAt(pointer{x: start, y: y})
		if inside != "3.1:next" && inside != "3.1:copy" {
			t.Fatalf("inside %q returned %q", label, inside)
		}
		for _, x := range []int{start - 1, start + width} {
			if got := a.foldedAt(pointer{x: x, y: y}); got == "3.1:copy" || got == "3.1:next" {
				t.Fatalf("%q hitbox leaked to x=%d (start=%d width=%d): %q", label, x, start, width, got)
			}
		}
	}
	// A heading row's one-past-width column is outside the row.
	head := "  ▸ #7.1  read"
	a.frames[3] = head
	y3 := a.barRows() + 1 + 3
	if got := a.foldedAt(pointer{x: ansi.StringWidth(head) + 1, y: y3}); got != "" {
		t.Fatalf("x past the row width returned %q", got)
	}
	if got := a.foldedAt(pointer{x: ansi.StringWidth(head), y: y3}); got != "7.1" {
		t.Fatalf("last column of heading returned %q", got)
	}
	_ = tab
}
