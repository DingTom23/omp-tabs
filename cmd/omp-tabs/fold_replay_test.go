package main

import (
	"os"
	"strings"
	"testing"
	"time"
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
	sendKeys(t, a, "\x1b[1;3A")
	tab.detailFocus = "2.2"
	a.foldDown, a.foldID = tab, "2.2"
	feed(t, tab, replay+"● Running 3 commands  #2 ▾\r\n  ├ ● c  #2.1 ▸\r\n  ├ ● Write  #2.2 ▸\r\n  └ ● d  #2.3 ▸\r\nprompt")
	write(epoch, "{\"2.1\":17,\"2.2\":19,\"2.3\":18}")
	if tab.cardFocus != "2.3" || tab.detailFocus != "2.3" || a.foldDown != nil || !strings.Contains(a.frames[3], cardFocusBG) {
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
	sendKeys(t, a, "\x1b[1;3B", "\x0f\x0fx")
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
	sendKeys(t, a, "\x1b[1;3A")
	feed(t, a.active, replay+"  Ran 2 commands  #1 ▸\r\n● reply\r\nprompt")
	a.repaint(t)
	if a.active.cardFocus != "1" || !strings.Contains(a.frames[0], cardFocusBG) {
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
	if a.active.cardFocus != "1.1" || !strings.Contains(a.frames[1], cardFocusBG) {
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
		sendKeys(t, a, "\x1b[1;3B")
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
	if tab.cardFocus != "1.1" || !strings.Contains(a.frames[1], cardFocusBG) {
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
