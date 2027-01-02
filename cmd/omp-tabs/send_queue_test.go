package main

import (
	"strconv"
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
