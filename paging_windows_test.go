package main

import (
	"os"
	"path/filepath"
	"testing"

	"charm.land/cvt"
)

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
