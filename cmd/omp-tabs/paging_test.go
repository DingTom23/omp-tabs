package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestNoticeHasSeparateClickAndPagingTargets(t *testing.T) {
	vt := cvt.NewEmulator(88, 4)
	defer vt.Close()
	tab := &tab{channel: filepath.Join(t.TempDir(), "notice"), vt: vt, out: make(chan []byte, 8)}
	a := &app{active: tab, h: 4, w: 88, frames: []string{
		"• ▾ #N3  ⚠ 规则  ts-no-tiny-functions", "    ╭─ 规则", "    │ content",
		"    ╰─ #N3  收起  1–9/20  ‹ 上页   下页 ›   复制全部",
	}}
	a.pointer(pointer{0, 8, 2, false})
	a.pointer(pointer{0, 8, 2, true})
	a.typeIn([]byte("\x1b[6~"))
	a.pointer(pointer{65, 7, 4, false})
	data, err := os.ReadFile(tab.channel + ".fold")
	if err != nil || string(data) != "N3\nN3:next\nN3:down" {
		t.Fatal(string(data), err)
	}
}

func TestCopyAllOnlyFiresForTheClickedFooter(t *testing.T) {
	vt := cvt.NewEmulator(120, 4)
	defer vt.Close()
	for _, caption := range []string{"复制全部", "Copy all", "复制预览", "Copy preview"} {
		front := &tab{channel: filepath.Join(t.TempDir(), "copy"), vt: vt, modes: map[int]bool{}}
		line := "    ╰─ #17.3  ✓ 成功  1–9/31  ‹ 上页    下页 ›   " + caption + "   PgUp / PgDn"
		a := &app{active: front, w: 120, h: 4, frames: []string{"    │ 复制全部", line, "", ""}}
		x := ansi.StringWidth(line[:strings.Index(line, caption)]) + 2
		a.pointer(pointer{0, x, 3, false})
		a.pointer(pointer{0, x, 3, true})
		data, err := os.ReadFile(front.channel + ".fold")
		if err != nil || string(data) != "17.3:copy" {
			t.Fatalf("copy action %q %v", data, err)
		}
	}
}

func TestPageKeysTargetOnlyFocusedVisibleDetail(t *testing.T) {
	vt := cvt.NewEmulator(70, 4)
	defer vt.Close()
	vt.SetScrollbackSize(100)
	if _, e := vt.Write([]byte("a\r\nb\r\nc\r\nd\r\ne\r\nf\r\n")); e != nil {
		t.Fatal(e)
	}
	tab := &tab{channel: filepath.Join(t.TempDir(), "action"), vt: vt, out: make(chan []byte, 8)}
	a := &app{active: tab, h: 4, w: 70, frames: []string{
		"    │ read example",
		"    ╰─ #1.1  ✓ 成功  1–5/25  ‹ 上页   下页 ›",
		"    │ edit example",
		"    ╰─ #2.1  ✓ Done  6–10/43  ‹ Prev   Next ›",
	}}
	var p parser
	// A click on the body selects a card without toggling it.
	p.feed(a, []byte("\x1b[<0;6;4M\x1b[<0;6;4m\x1b[6~\x1b[5~"))
	p.feed(a, []byte("\x1b[<0;6;2M\x1b[<0;6;2m\x1b[6;1~"))
	b, err := os.ReadFile(tab.channel + ".fold")
	if err != nil || string(b) != "2.1:next\n2.1:prev\n1.1:next" || tab.scroll != 0 {
		t.Fatal(string(b), err, tab.scroll)
	}
	a.frames[1] = "  ▸ #1.1  ✓ read"
	p.feed(a, []byte("\x1b[5~"))
	if tab.scroll != 2 {
		t.Fatal("closed detail kept the pager", tab.scroll)
	}
	tab.detailFocus = "2.1"
	a.frames[3] = "  ╰─ #2.1  ✓ Done"
	p.feed(a, []byte("\x1b[6~"))
	if tab.scroll != 0 {
		t.Fatal("short detail ate page down")
	}
	p.feed(a, []byte("\x1b[200~\x1b[5~\x1b[201~"))
	if tab.scroll != 0 {
		t.Fatal("pasted input changed page")
	}
}
func TestSidebarPager(t *testing.T) {
	a := &app{h: 8, side: sidebar{width: 25, open: true, focus: true, rows: make([]panelItem, 13)}}
	a.side.rows[5].section = true
	a.typeIn([]byte("\x1b[6~"))
	if a.side.cursor != 6 || a.side.top != 5 {
		t.Fatal(a.side)
	}
	a.typeIn([]byte("\x1b[5~"))
	if a.side.cursor != 1 || a.side.top != 0 {
		t.Fatal(a.side)
	}
}
