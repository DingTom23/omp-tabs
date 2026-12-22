package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestLiveMeterWithQueue(t *testing.T) {
	for _, meter := range []string{"≈1,283 tokens · 9s", "42 tokens · 1m04s · 8s 无新数据", "≈11 tokens · 27s · idle 11s", "等待响应 5s", "Waiting 18s", "12s", "≈11 tokens"} {
		rows := []string{" ✻ Thinking · \x1b[96m" + meter + "\x1b[m", "", " Steering · 1", "   1. draft", "   └ Alt+↑ to edit", "", "  ⎋ Reading the \x1b[93mfile\x1b[m", "prompt"}
		layout := packStatus(rows, 90)
		if ansi.Strip(rows[0]) != " ✻ Thinking · "+meter+" · Reading the file" || rows[1] != " Steering · 1" || rows[4] != "prompt" || layout.sourceY(4) != 7 {
			t.Fatalf("bad layout %#v %q", layout, rows)
		}
	}
	rows := []string{" ✻ Thinking · ≈1,283 tokens · 9s", "", "  ⎋ " + strings.Repeat("长进度", 20), "prompt"}
	packStatus(rows, 44)
	if ansi.StringWidth(rows[0]) > 44 || !strings.Contains(rows[0], "1,283 tokens") {
		t.Fatal(rows)
	}
}

func historyApp(t *testing.T) *app {
	a, _ := selectionViewport(t, 0)
	a.total = a.w
	a.controlDir = t.TempDir()
	a.active.channel = filepath.Join(a.controlDir, "tab.close")
	a.tabs = []*tab{a.active}
	a.scrollBy(3)
	return a
}
func markNew(t *testing.T, a *app) {
	t.Helper()
	ch := a.active.channel
	if err := os.Rename(ch+".watch", ch+".activity"); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if !a.active.fresh {
		t.Fatal("activity not picked up")
	}
}
func TestActivityClickAndEscNeverCancelWork(t *testing.T) {
	a := historyApp(t)
	front := a.active
	if a.activityRow("history") != "history" {
		t.Fatal("activity without new data")
	}
	markNew(t, a)
	row := a.activityRow("last visible line")
	x := a.activity.left
	if !strings.Contains(row, "↓") || ansi.StringWidth(row) > a.w {
		t.Fatal(row)
	}
	a.pointer(pointer{0, x, a.h + 1, false})
	a.pointer(pointer{0, x, 3, true})
	if front.scroll == 0 {
		t.Fatal("jumped on drag-away")
	}
	a.pointer(pointer{0, x, a.h + 1, false})
	a.pointer(pointer{0, x, a.h + 1, true})
	if front.scroll != 0 || front.fresh || front.watch != "" || len(front.out) != 0 {
		t.Fatal("return click leaked to OMP")
	}
	a.scrollBy(4)
	markNew(t, a)
	a.activityRow("under button")
	a.pointer(pointer{0, 1, 3, false})
	a.pointer(pointer{32, 6, 4, false})
	a.pointer(pointer{0, 6, 4, true})
	if a.activityRow("copy") != "copy" {
		t.Fatal("button in selection")
	}
	a.typeIn([]byte{27})
	if !front.fresh || front.scroll == 0 || a.sel != nil {
		t.Fatal("first Esc did not cancel selection")
	}
	a.typeIn([]byte{27})
	if front.scroll != 0 || front.fresh || len(front.out) != 0 {
		t.Fatal("Esc cancelled task")
	}
	a.typeIn([]byte{27})
	if len(front.out) != 1 || string(<-front.out) != "\x1b" {
		t.Fatal("normal Esc lost at bottom")
	}
}
func TestActivityIsTabLocal(t *testing.T) {
	a := historyApp(t)
	first := a.active
	next, _ := selectionViewport(t, 2)
	a.tabs = append(a.tabs, next.active)
	a.active = next.active
	if err := os.Rename(first.channel+".watch", first.channel+".activity"); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if !first.fresh || a.active.fresh || a.activityRow("raw") != "raw" {
		t.Fatal("cross-tab notice")
	}
	a.active = first
	a.scrollBy(-100)
	if first.fresh || first.watch != "" {
		t.Fatal("stale indicator after scrolling to bottom")
	}
	a.scrollBy(1)
	if err := os.WriteFile(first.channel+".activity", []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollPanel()
	if first.fresh {
		t.Fatal("stale trigger")
	}
	first.removeChannel()
	if _, err := os.Stat(first.channel + ".watch"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
