package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestUnicodeSelection(t *testing.T) {
	rows := []string{"\x1b[1;33mA中文B\x1b[0m", "  Hello e\u0301!  ", "🦊 end"}
	// Both edges land in the second display cell of a wide character.
	s := &selection{lines: rows, start: location{2, 0}, end: location{1, 2}}
	want := "中文B\r\n  Hello e\u0301!\r\n🦊"
	if got := s.text(32); got != want {
		t.Fatalf("forward %q", got)
	}
	s.start, s.end = s.end, s.start
	if got := s.text(32); got != want {
		t.Fatalf("reverse %q", got)
	}
	if got := ansi.Strip(s.line(2, 32, true)); got != rows[2] {
		t.Fatal("broken highlight", got)
	}
	s.start = location{2, 0}
	s.end = location{3, 0}
	if got := s.text(32); got != "中文" {
		t.Fatal(got)
	}
	if got := ansi.Strip(s.line(0, 32, true)); got != "A中文B" {
		t.Fatal(got)
	}
}

func TestSelectionGestures(t *testing.T) {
	vt := cvt.NewEmulator(40, 3)
	defer vt.Close()
	front := &tab{vt: vt, modes: map[int]bool{}, out: make(chan []byte, 4), channel: filepath.Join(t.TempDir(), "1.close")}
	var copies []string
	a := &app{active: front, w: 40, h: 3, frames: []string{"▸ 2 条命令  #5  终端", "hello world", "second line"}, clipboard: func(s string) error { copies = append(copies, s); return nil }}
	drag := func(y int) {
		a.pointer(pointer{0, 1, y, false})
		a.pointer(pointer{32, 5, y, false})
		a.pointer(pointer{0, 5, y, true})
	}
	copyClick := func() {
		a.pointer(pointer{2, 3, 3, false})
		a.pointer(pointer{2, 3, 3, true})
	}
	copyClick()
	if len(copies) != 0 || len(front.out) != 0 {
		t.Fatal("right click without selection")
	}
	drag(3)
	a.frames[1] = "churn"
	copyClick()
	if len(copies) != 1 || copies[0] != "hello" || a.sel != nil {
		t.Fatal(copies)
	}
	drag(3)
	a.typeIn([]byte{3})
	if len(copies) != 2 || copies[1] != "churn" || len(front.out) != 0 {
		t.Fatal(copies)
	}
	a.typeIn([]byte{3})
	if string(<-front.out) != "\x03" {
		t.Fatal("intercepted plain Ctrl+C")
	}
	drag(2)
	if _, e := os.Stat(front.channel + ".fold"); !os.IsNotExist(e) {
		t.Fatal("drag toggled a fold")
	}
	a.typeIn([]byte{27})
	if a.sel != nil || len(front.out) != 0 {
		t.Fatal("Esc should dismiss selection")
	}
	a.pointer(pointer{0, 3, 2, false})
	a.pointer(pointer{0, 3, 2, true})
	if b, _ := os.ReadFile(front.channel + ".fold"); string(b) != "5" {
		t.Fatal("click on fold blocked")
	}
	drag(3)
	a.clipboard = func(string) error { return errors.New("busy") }
	copyClick()
	if !a.sel.showing() {
		t.Fatal("busy clipboard lost selection")
	}
	a.deselect()
	front.modes[1000] = true
	drag(3)
	if a.sel != nil || len(front.out) != 3 {
		t.Fatal("overlay input stolen")
	}
}

func TestResolveOMP(t *testing.T) {
	d := t.TempDir()
	local := filepath.Join(d, "omp.exe")
	if err := os.WriteFile(local, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_TABS_OMP", "")
	if p, e := resolveOMP(d); e != nil || p != local {
		t.Fatal(p, e)
	}
	t.Setenv("OMP_TABS_OMP", "relative.exe")
	if _, e := resolveOMP(d); e == nil {
		t.Fatal("unexpected relative executable")
	}
	t.Setenv("OMP_TABS_OMP", local)
	if p, e := resolveOMP(t.TempDir()); e != nil || p != local {
		t.Fatal(p, e)
	}
}
