package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
)

func benchPane(b *testing.B, w, h, capacity int, fill func(i int) string) (*tab, *app) {
	b.Helper()
	vt := cvt.NewEmulator(w, h)
	b.Cleanup(func() { _ = vt.Close() })
	vt.SetScrollbackSize(capacity)
	var body strings.Builder
	rows := capacity + h
	for i := range rows {
		if i > 0 {
			body.WriteString("\r\n")
		}
		body.WriteString(fill(i))
	}
	if _, err := vt.Write([]byte(body.String())); err != nil {
		b.Fatal(err)
	}
	if got := vt.ScrollbackLen(); got != capacity {
		b.Fatalf("scrollback = %d, want full ring %d", got, capacity)
	}
	front := &tab{vt: vt, channel: filepath.Join(b.TempDir(), "bench"), modes: map[int]bool{}, out: make(chan []byte, 8), painted: true}
	a := &app{w: w, h: h, total: w, active: front, tabs: []*tab{front}}
	s, issues := parseSettings(nil)
	if len(issues) > 0 {
		b.Fatal(issues)
	}
	a.settings = s
	a.keys = s.keys
	return front, a
}

func benchFill(needleEvery int) func(i int) string {
	payload := strings.Repeat("x", 48)
	return func(i int) string {
		if i%needleEvery == 0 {
			return fmt.Sprintf("row %05d %s needle", i, payload)
		}
		return fmt.Sprintf("row %05d %s", i, payload)
	}
}

func BenchmarkFindUpdateStale(b *testing.B) {
	for _, capacity := range []int{500, 4000} {
		b.Run(fmt.Sprintf("rows=%d", capacity), func(b *testing.B) {
			const w, h = 160, 36
			tab, a := benchPane(b, w, h, capacity, benchFill(7))
			f := &findState{tab: tab, query: "needle", current: -1}
			a.findUpdate(f, false)
			if len(f.matches) == 0 {
				b.Fatal("no matches")
			}
			now := time.Now()
			line := []byte("\r\nnext output row with needle")
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := tab.output(line, now); err != nil {
					b.Fatal(err)
				}
				f.stale = true
				a.findUpdate(f, false)
				if len(f.matches) == 0 {
					b.Fatal("matches lost")
				}
			}
		})
	}
}

func BenchmarkFindScanScreen(b *testing.B) {
	const w, h = 200, 60
	vt := cvt.NewEmulator(w, h)
	b.Cleanup(func() { _ = vt.Close() })
	var body strings.Builder
	for y := range h {
		if y > 0 {
			body.WriteString("\r\n")
		}
		fmt.Fprintf(&body, "\x1b[36mrow %02d\x1b[0m %s needle %s", y, strings.Repeat("body ", 20), strings.Repeat("tail ", 12))
	}
	if _, err := vt.Write([]byte(body.String())); err != nil {
		b.Fatal(err)
	}
	tab := &tab{vt: vt, modes: map[int]bool{}}
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for b.Loop() {
		sink = findScanScreen(tab)
	}
	if len(sink) != h {
		b.Fatalf("screen rows = %d", len(sink))
	}
}

func BenchmarkWriteTrackedFullRing(b *testing.B) {
	for _, tc := range []struct {
		name string
		fill func(i int) string
		line string
	}{
		{"unique", benchFill(7), "\r\nnext output row"},
		{"repeat", func(int) string { return "same" }, "\r\nsame"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			const w, h, capacity = 160, 36, 4096
			tab, _ := benchPane(b, w, h, capacity, tc.fill)
			now := time.Now()
			data := []byte(tc.line)
			if err := tab.output(data, now); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if err := tab.output(data, now); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkOutputScrolledSpinnerFullRing(b *testing.B) {
	const w, h, capacity = 160, 36, 4096
	tab, _ := benchPane(b, w, h, capacity, benchFill(7))
	tab.scroll = 8
	now := time.Now()
	tick := []byte("\r\x1b[2K\x1b[32mworking 1s\x1b[0m")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := tab.output(tick, now); err != nil {
			b.Fatal(err)
		}
	}
}
