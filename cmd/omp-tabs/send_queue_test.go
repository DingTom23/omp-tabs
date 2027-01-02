package main

import (
	"bytes"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSendDoesNotBlockWhenOutIsFull(t *testing.T) {
	tab := &tab{out: make(chan []byte, 1), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	tab.send([]byte("first"))
	done := make(chan struct{})
	go func() {
		tab.send([]byte("second"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("send blocked on a full output channel")
	}
	var got []string
	if err := tab.drainOut(func(b []byte) error { got = append(got, string(b)); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatalf("drained %q, want first, second", got)
	}
}

func TestWriteLoopDrainsBacklogInOrder(t *testing.T) {
	tab := &tab{out: make(chan []byte, 1), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	var mu sync.Mutex
	var got []string
	all := make(chan struct{})
	go tab.writeLoop(func(b []byte) error {
		mu.Lock()
		got = append(got, string(b))
		n := len(got)
		mu.Unlock()
		if n == 12 {
			close(all)
		}
		return nil
	})
	for i := range 12 {
		tab.send([]byte(strconv.Itoa(i)))
	}
	select {
	case <-all:
	case <-time.After(time.Second):
		t.Fatal("writeLoop did not drain the backlog")
	}
	close(tab.done)
	mu.Lock()
	defer mu.Unlock()
	for i, s := range got {
		if s != strconv.Itoa(i) {
			t.Fatalf("chunk %d = %q, want %d", i, s, i)
		}
	}
}

// Overflow drops are counted and reported instead of silently losing input;
// accepted order is preserved and a lone oversized paste is still queued once.
func TestSendOverflowIsObservableAndPreservesAcceptedOrder(t *testing.T) {
	tb := &tab{out: make(chan []byte, 1), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	if !tb.send([]byte("first")) {
		t.Fatal("first chunk should be accepted")
	}
	// Fill the single channel slot so following chunks enter the pending queue.
	if !tb.send([]byte(strings.Repeat("a", 1024))) {
		t.Fatal("second chunk should be queued")
	}
	if !tb.send([]byte("third")) {
		t.Fatal("third chunk should be queued")
	}
	// Pending is non-empty now; push it near the 8MiB bound then overflow.
	tb.pendingBytes = maxSendBacklog - 2
	acceptedBefore := len(tb.pending)
	if tb.send([]byte(strings.Repeat("b", 11))) {
		t.Fatal("chunk exceeding maxSendBacklog was accepted")
	}
	if tb.send([]byte("another")) {
		t.Fatal("second overflowing chunk was accepted")
	}
	if len(tb.pending) != acceptedBefore {
		t.Fatalf("dropped chunks entered pending: %d -> %d", acceptedBefore, len(tb.pending))
	}
	chunks, droppedBytes := tb.takeSendDropped()
	if chunks != 2 || droppedBytes != 11+len("another") {
		t.Fatalf("dropped counters = %d chunks / %d bytes", chunks, droppedBytes)
	}
	if c2, b2 := tb.takeSendDropped(); c2 != 0 || b2 != 0 {
		t.Fatalf("takeSendDropped did not reset: %d %d", c2, b2)
	}
	var got []string
	if err := tb.drainOut(func(b []byte) error { got = append(got, string(b)); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "first" || got[1] != strings.Repeat("a", 1024) || got[2] != "third" {
		t.Fatalf("drained %q", got)
	}
	// An emptied backlog accepts one oversized paste whole.
	tab2 := &tab{out: make(chan []byte, 1), done: make(chan struct{})}
	tab2.send([]byte("fill"))
	big := bytes.Repeat([]byte("x"), maxSendBacklog+1)
	if !tab2.send(big) {
		t.Fatal("lone oversized paste should be queued once when backlog is empty")
	}
	if tab2.pendingBytes != len(big) {
		t.Fatalf("pendingBytes = %d, want %d", tab2.pendingBytes, len(big))
	}
	if chunks, _ := tab2.takeSendDropped(); chunks != 0 {
		t.Fatalf("oversized single paste should not count as dropped, got %d", chunks)
	}
}

func TestReportSendOverflowAlertsAndResets(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })
	tb := &tab{out: make(chan []byte, 1), done: make(chan struct{})}
	tb.send([]byte("fill"))
	tb.pendingBytes = maxSendBacklog
	if tb.send([]byte("overflow")) {
		t.Fatal("overflow chunk should be rejected")
	}
	a := &app{tabs: []*tab{tb}, active: tb}
	a.reportSendOverflow()
	if a.notice == "" || !strings.Contains(a.notice, "1") || !strings.Contains(a.notice, "8") {
		t.Fatalf("overflow notice = %q", a.notice)
	}
	a.notice = ""
	a.reportSendOverflow()
	if a.notice != "" {
		t.Fatalf("counters were not cleared: %q", a.notice)
	}
}
