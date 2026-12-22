package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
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
	const footer = "    ╰─ #13.1  ✓ Done  1–3/19  ‹ Prev   Next ›"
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
