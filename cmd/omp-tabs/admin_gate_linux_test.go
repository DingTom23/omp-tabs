//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aymanbagabas/go-pty"
)

func waitGateOpen(t *testing.T, g *adminGate, n int) *adminConversation {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		g.mu.Lock()
		var found *adminConversation
		if len(g.open) == n {
			for c := range g.open {
				found = c
			}
		}
		g.mu.Unlock()
		if found != nil {
			return found
		}
		if time.Now().After(deadline) {
			t.Fatalf("gate open conversations did not reach %d", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAdminGateStopClosesConnectionsRequestsAndImage(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "admin.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.CreateTemp(dir, "image-*")
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan event, 16)
	a := &app{events: events, tabs: []*tab{{id: testSession, channel: "chan"}}}
	g := &adminGate{
		app: a, image: image, listen: ln,
		open: map[*adminConversation]bool{}, done: make(chan struct{}), acceptDone: make(chan struct{}),
	}
	go g.accept()

	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	hello, _ := json.Marshal(frame{Hello: &adminHello{Channel: "chan"}})
	if _, err := conn.Write(append(hello, '\n')); err != nil {
		t.Fatal(err)
	}
	c := waitGateOpen(t, g, 1)

	// Send a privilege request. With no UI consumer it parks on g.tab's UI
	// callback; stop must cancel/unblock it instead of waiting forever.
	req, _ := json.Marshal(frame{N: 1, Request: &adminRequest{ID: "1", Op: "run", Command: "id"}})
	if _, err := conn.Write(append(req, '\n')); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		c.mu.Lock()
		running := len(c.requests) > 0 || c.starting != nil
		c.mu.Unlock()
		if running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("request did not enter the conversation")
		}
		time.Sleep(10 * time.Millisecond)
	}

	done := make(chan struct{})
	go func() {
		g.stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("adminGate.stop hung with a pending request")
	}

	// The listener, accepted connection, image descriptor and all tracked
	// conversations must be gone after stop returns.
	if _, err := net.Dial("unix", socket); err == nil {
		t.Fatal("listener still accepts connections after stop")
	}
	_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	buf := make([]byte, 256)
	for {
		_, err := conn.Read(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				t.Fatal("accepted connection remained open after stop")
			}
			break
		}
	}
	if _, err := image.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("image descriptor not closed: %v", err)
	}
	g.mu.Lock()
	open := len(g.open)
	g.mu.Unlock()
	if open != 0 {
		t.Fatalf("open conversations after stop = %d", open)
	}
	if !g.closed() {
		t.Fatal("gate not marked closed")
	}
	// UI helpers must return promptly once the UI loop is gone.
	uiDone := make(chan struct{})
	go func() {
		g.ui(func() { t.Error("ui callback ran after stop") })
		if got := g.tab("chan"); got != nil {
			t.Errorf("tab after stop = %v, want nil", got)
		}
		close(uiDone)
	}()
	select {
	case <-uiDone:
	case <-time.After(time.Second):
		t.Fatal("ui/tab blocked after stop")
	}
	// Stopping again is harmless.
	g.stop()
}

func TestAdminGateStopCancelsConversationAndReleasesHelper(t *testing.T) {
	image, err := os.CreateTemp(t.TempDir(), "image-*")
	if err != nil {
		t.Fatal(err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inR.Close()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer outR.Close()
	term, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	close(exited)
	h := &rootHelper{in: inW, out: outW, term: term, ready: make(chan struct{}), exited: exited}

	var requestCancelled, startCancelled atomic.Bool
	c := &adminConversation{
		link: newLink(nil),
		requests: map[string]context.CancelFunc{
			"1": func() { requestCancelled.Store(true) },
		},
		starting: &helperStart{done: make(chan struct{}), cancel: func() { startCancelled.Store(true) }},
		helper:   h,
	}
	g := &adminGate{
		image: image, open: map[*adminConversation]bool{c: true},
		done: make(chan struct{}),
	}
	c.gate = g

	// Work tracked by the gate must finish before stop returns.
	var tracked atomic.Bool
	if !g.goTracked(func() {
		time.Sleep(50 * time.Millisecond)
		tracked.Store(true)
	}) {
		t.Fatal("goTracked refused work before stop")
	}
	start := time.Now()
	g.stop()
	if !tracked.Load() {
		t.Fatal("stop returned before tracked work finished")
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("stop did not wait for tracked work")
	}
	if !requestCancelled.Load() || !startCancelled.Load() {
		t.Fatalf("stop did not cancel work: request=%v start=%v", requestCancelled.Load(), startCancelled.Load())
	}
	if _, err := h.in.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("helper input pipe not closed: %v", err)
	}
	if _, err := h.out.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("helper output pipe not closed: %v", err)
	}
	if _, err := h.term.(pty.UnixPty).Master().Write([]byte("x")); err == nil {
		t.Fatal("helper PTY remained open after stop")
	}
	if _, err := image.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("image descriptor not closed: %v", err)
	}
	c.mu.Lock()
	ended := c.ended && c.helper == nil && c.starting == nil
	c.mu.Unlock()
	if !ended {
		t.Fatal("conversation state was not ended")
	}
	if g.goTracked(func() { t.Error("tracked work ran after stop") }) {
		t.Fatal("goTracked accepted work after stop")
	}
	// The helper output read end sees EOF because the write end was closed.
	_ = outR.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 1)
	if _, err := outR.Read(buf); err == nil {
		t.Fatal("helper output pipe write end still open")
	}
}

func TestRootHelperCloseReleasesProcessPipesAndPTY(t *testing.T) {
	h := &rootHelper{ready: make(chan struct{}), exited: make(chan struct{})}
	out, err := h.start([]string{"/bin/sh", "-c", "exit 0"})
	if err != nil {
		t.Fatal(err)
	}
	if h.in == nil || h.out != out || h.term == nil {
		t.Fatalf("helper resources not recorded: in=%v out=%v term=%v", h.in, h.out, h.term)
	}
	h.close(false)
	if _, err := h.in.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("helper input pipe not closed: %v", err)
	}
	if _, err := h.out.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("helper output pipe not closed: %v", err)
	}
	if _, err := h.term.(pty.UnixPty).Master().Write([]byte("x")); err == nil {
		t.Fatal("helper PTY remained open after close")
	}
}
