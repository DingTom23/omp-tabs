package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func foldViewport(t *testing.T, capacity int) *app {
	t.Helper()
	vt := cvt.NewEmulator(80, 6)
	t.Cleanup(func() { vt.Close() })
	vt.SetScrollbackSize(capacity)
	front := &tab{vt: vt, channel: filepath.Join(t.TempDir(), "fold"), modes: map[int]bool{}}
	return &app{active: front, tabs: []*tab{front}, w: 80, h: 6, frames: make([]string, 6)}
}

func TestFoldAnchorAcrossChunkedReplay(t *testing.T) {
	a := foldViewport(t, 128)
	tab := a.active
	now := time.Now()
	const clear = "\x1b[H\x1b[2J\x1b[3J"
	const head = "• ▸ 3 项操作  #34  终端 1 · 读取 1 · 编辑 1"
	const open = "• ▾ 3 项操作  #34  终端 1 · 读取 1 · 编辑 1"
	before := strings.Repeat("older\r\n", 18) + "top\r\nnext\r\n"
	after := strings.Repeat("\r\nfollowing", 14)
	write := func(s string) {
		if _, err := tab.vt.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	align := func(ms int) bool {
		return tab.alignFold(strings.Split(tab.vt.Render(), "\n"), now.Add(time.Duration(ms)*time.Millisecond))
	}
	write(before + head + after)
	a.scrollBy(tab.vt.ScrollbackLen() - 18)
	a.frames[2] = "\x1b[36m" + head + "\x1b[m"
	tab.fresh = true
	initial, watch := tab.scroll, tab.watch
	a.sendFold(tab, "34")
	write(clear + "logo\r\n")
	if align(0) {
		t.Fatal("exposed intermediate startup screen")
	}
	write(strings.Repeat("older\r\n", 10))
	if align(100) || align(190) {
		t.Fatal("painted before replay reached the clicked block")
	}
	write(strings.Repeat("older\r\n", 7) + "top\r\nnext\r\n" + open + "\r\none\r\ntwo\r\nthree" + after)
	if !align(210) || tab.scroll != initial+3 || tab.watch != watch || !tab.fresh {
		t.Fatalf("expanded scroll %d, want %d; activity lost=%v", tab.scroll, initial+3, !tab.fresh)
	}
	a.frames[2] = open
	a.sendFold(tab, "34")
	write(clear + before + head + after)
	if !align(350) || tab.scroll != initial {
		t.Fatalf("collapsed scroll %d, want %d", tab.scroll, initial)
	}
	a.scrollBy(-2)
	if tab.foldView != nil || tab.scroll != initial-2 {
		t.Fatal("anchor overrode a manual scroll")
	}
}

func TestFoldAnchorFullRingAndEviction(t *testing.T) {
	a := foldViewport(t, 12)
	tab := a.active
	const head = "  ▾ #34.1  ✓ read  report.md"
	tab.vt.Write([]byte(strings.Repeat("older\r\n", 8) + head + strings.Repeat("\r\nlater", 9)))
	a.frames[2] = head
	a.scrollBy(6)
	a.pinFold(tab, "34.1")
	tab.vt.Write([]byte("\r\nnew\r\nnew"))
	if !tab.alignFold(nil, time.Now()) || tab.scroll != 8 || tab.foldView.index != 6 {
		t.Fatal("did not track the row when the ring rolled over", tab.scroll, tab.foldView)
	}
	tab.vt.Write([]byte(strings.Repeat("\r\nlater", 10)))
	if !tab.alignFold(nil, time.Now()) || tab.foldView != nil || tab.scroll > tab.vt.ScrollbackLen() {
		t.Fatal("evicted reference remained pinned")
	}
}

func TestFoldAnchorLiveBoundaryAndBottom(t *testing.T) {
	a := foldViewport(t, 100)
	tab := a.active
	const marker = "• ▾ #N2  × Todo"
	tab.vt.Write([]byte(strings.Repeat("older\r\n", 7) + marker + "\r\none\r\ntwo\r\nthree\r\nfour"))
	a.frames[3] = marker
	a.pinFold(tab, "N2")
	if tab.foldView != nil {
		t.Fatal("ordinary bottom following was pinned")
	}
	a.scrollBy(2)
	a.sendFold(tab, "N2:next")
	tab.vt.Write([]byte("\r\nfive"))
	if !tab.alignFold(strings.Split(tab.vt.Render(), "\n"), time.Now()) || tab.scroll != 3 {
		t.Fatal("missed notice in live rows", tab.scroll)
	}
	a.backToBottom()
	if tab.foldView != nil || tab.scroll != 0 || tab.watch != "" {
		t.Fatal("return to live output did not clear the pin")
	}
}

func TestHiddenFoldHeadingUsesVisibleFooter(t *testing.T) {
	a := foldViewport(t, 30)
	tab := a.active
	const footer = "    ╰ 16 more ↓   Copy   #13.1"
	tab.vt.Write([]byte(strings.Repeat("older\r\n", 9) + footer + strings.Repeat("\r\nlater", 12)))
	a.scrollBy(8)
	a.frames[1] = footer
	tab.detailFocus = "13.1"
	if !a.pageDetail(":next") || tab.foldView == nil || !tab.foldView.footer {
		t.Fatal("off-screen heading lost the visible page control")
	}
	tab.vt.Write([]byte("\r\nlater"))
	if !tab.alignFold(nil, time.Now()) || tab.scroll != 9 {
		t.Fatal("footer moved", tab.scroll)
	}
	a.sendFold(tab, "13.1")
	tab.vt.Write([]byte("\x1b[H\x1b[2J\x1b[3J" + strings.Repeat("older\r\n", 4) +
		"▸ #13.1  ✓ read  a.txt" + strings.Repeat("\r\nlater", 13)))
	now := time.Now()
	if tab.alignFold(nil, now) || !tab.alignFold(nil, now.Add(time.Second)) || tab.scroll != 9 {
		t.Fatal("collapsed replacement moved away from the footer", tab.scroll)
	}
}

func TestFoldRowsOfTheExtension(t *testing.T) {
	for _, c := range []struct {
		line, ref string
		closed    bool
	}{
		{"  运行 4 条命令 · 1 条失败  #2 ▸", "2", true},
		{"● Running 2 commands  4.2s  #12 ▾   ", "12", false},
		{"  └ ● 用 QEMU 启动  qemu -kernel a  1.7s  #2.2 ▸", "2.2", true},
		{"● 规则  ts-no-tiny-functions  #N3 ▾", "N3", false},
		// The marker that ends the row counts, not one in the command.
		{"  ├ ● echo '▾ #9.9 '  #2.1 ▸", "2.1", true},
		{"● see issue #12 ▸ and more", "", true},
		{"        ⎿ #12", "", false},
	} {
		if ref, closed := foldHeading(c.line), foldClosed(c.line); ref != c.ref || closed != c.closed {
			t.Errorf("%q: got %q closed=%v", c.line, ref, closed)
		}
	}
	// The wheel over an open detail pages the command above it.
	a := foldViewport(t, 30)
	a.active.channel = filepath.Join(t.TempDir(), "tab")
	copy(a.frames, []string{"  └ ● long output  seq 60  #3.1 ▾", "    │ $ seq 60", "    │ 1", "    ╰ 16 more ↓   Copy   #3.1"})
	if !a.scrollDetail(pointer{code: 65, x: 8, y: 4}) {
		t.Fatal("the wheel missed the detail")
	}
	if got, _ := os.ReadFile(a.active.channel + ".fold"); string(got) != "3.1:down3" {
		t.Fatalf("sent %q", got)
	}
}

func TestWorkingRowOfTheExtension(t *testing.T) {
	lines := []string{"reply", "", "", "", "✶ ≈1,693 tokens · 23s · Building scaffold   ⎋", "╭─ status"}
	if got := workingStart(lines); got != 4 {
		t.Fatal("working row at", got)
	}
	for _, line := range []string{"✶ a list item about ⎋", "✻ Thinking · 5s", "● 12 tokens · 3s ⎋"} {
		if got := workingStart([]string{line}); got != -1 {
			t.Errorf("%q taken for the working row", line)
		}
	}
}

func TestFoldAnchorFullRingChunkedReplayKeepsAnchor(t *testing.T) {
	a := foldViewport(t, 12)
	tab := a.active
	const head = "  ▸ #34.1  ✓ read  report.md"
	base := time.Now()
	if err := tab.output([]byte(strings.Repeat("older\r\n", 8)+head+strings.Repeat("\r\nlater", 9)), base); err != nil {
		t.Fatal(err)
	}
	a.frames[2] = head
	a.scrollBy(6)
	a.pinFold(tab, "34.1")
	if tab.foldView == nil {
		t.Fatal("anchor not pinned")
	}
	chunk := func(at time.Duration, s string) {
		if err := tab.output([]byte(s), base.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	// OMP clears with ED3 and replays in chunks. The ring stays full, so its
	// length cannot signal progress and the clicked row arrives only last.
	chunk(10*time.Millisecond, "\x1b[H\x1b[2J\x1b[3J"+strings.Repeat("replay\r\n", 12))
	if tab.alignFold(nil, base.Add(20*time.Millisecond)) {
		t.Fatal("painted an intermediate replay frame")
	}
	if tab.foldView == nil {
		t.Fatal("anchor dropped during first replay chunk")
	}
	chunk(60*time.Millisecond, strings.Repeat("replay2\r\n", 12))
	if tab.alignFold(nil, base.Add(70*time.Millisecond)) {
		t.Fatal("painted before replay reached the clicked row")
	}
	if tab.foldView == nil {
		t.Fatal("anchor dropped while full ring stopped growing")
	}
	chunk(110*time.Millisecond, strings.Repeat("replay3\r\n", 5)+head+"\r\nlater\r\nlater")
	live := strings.Split(tab.vt.Render(), "\n")
	if !tab.alignFold(live, base.Add(250*time.Millisecond)) {
		// Once the replay is quiet the row must be found and the view aligned.
		t.Fatal("anchored row not found after replay finished")
	}
	if tab.foldView == nil {
		t.Fatal("anchor lost after replay finished")
	}
	index, rows := tab.foldView.index, tab.vt.ScrollbackLen()
	var got string
	if index < rows {
		got = tab.vt.Scrollback().Line(index).String()
	} else if index-rows < len(live) {
		got = ansi.Strip(live[index-rows])
	}
	if strings.TrimSpace(got) != strings.TrimSpace(head) {
		t.Fatalf("anchor points at %q", got)
	}
}

func TestReadingQuietReleaseIgnoresSpinnerOnFullRing(t *testing.T) {
	vt := cvt.NewEmulator(80, 4)
	t.Cleanup(func() { vt.Close() })
	vt.SetScrollbackSize(12)
	if _, err := vt.Write([]byte(strings.Repeat("history\r\n", 20) + "prompt")); err != nil {
		t.Fatal(err)
	}
	tab := &tab{vt: vt, modes: map[int]bool{}}
	tab.scroll = 3
	tab.beginReadingReplay()
	base := time.Now()
	// Start a replay so the quiet-release branch is active.
	if err := tab.output([]byte("\x1b[H\x1b[2J\x1b[3Jpartial\r\n"), base); err != nil {
		t.Fatal(err)
	}
	if tab.rebuild == nil {
		t.Fatal("replay was not detected")
	}
	if err := tab.output([]byte("\r\x1b[2K\x1b[32m✶ working 1s\x1b[0m"), base.Add(60*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err := tab.output([]byte("\r\x1b[2K\x1b[32m✶ working 2s\x1b[0m"), base.Add(90*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if tab.rebuilding(base.Add(150 * time.Millisecond)) {
		t.Fatal("spinner tick restarted the quiet period")
	}
}
