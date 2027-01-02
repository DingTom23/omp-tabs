//go:build windows || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTom23/omp-tabs/internal/stream"
)

func sampleScreen(t *testing.T) *session {
	t.Helper()
	s := &session{id: "test", log: newScreenLog(64, 8), last: time.Now().Add(-5 * time.Second), wake: make(chan struct{}, 1), exited: make(chan struct{})}
	t.Cleanup(func() { s.log.vt.Close() })
	if _, err := s.log.vt.Write([]byte("sample user-visible result\r\n")); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBrokerScreenQueryDoesNotConsumeDelta(t *testing.T) {
	s := sampleScreen(t)
	s.id = "abcd1234"
	b := &broker{local: true, private: true, sessions: map[string]*session{s.id: s}}
	out := b.dispatch(adminRequest{ID: "q1", Op: "query", Session: s.id, QueryMode: "screen"})
	if out.Error || !strings.Contains(out.Text, "[screen 64x8 · normal-screen") || !strings.Contains(out.Text, "sample user-visible result") {
		t.Fatalf("screen query: %+v", out)
	}
	if d := s.log.delta(true); !strings.Contains(d, "sample user-visible result") {
		t.Fatalf("screen query consumed the delta: %q", d)
	}
}

func TestWithoutSessionEnvStripsOMPTabs(t *testing.T) {
	env := withoutSessionEnv([]string{"OMP_TABS_ACTIVE=1", "omp_tabs_lang=zh", "PATH=/bin", "HOME=/home/x"})
	if got := strings.Join(env, "|"); got != "PATH=/bin|HOME=/home/x" {
		t.Fatalf("env: %q", got)
	}
}

func TestAdminCancelledRead(t *testing.T) {
	s := sampleScreen(t)
	ctx, stop := context.WithCancel(context.Background())
	stop()
	previous := s.log.delta(false)
	note := s.collect(ctx, waitPlan{timeout: time.Second, idle: time.Second}, time.Now())
	after := s.log.delta(false)
	t.Logf("cancelled read note=%t, pending chars before=%d after=%d", strings.Contains(note, "[cancelled]"), len(previous), len(after))
	if previous != after {
		t.Errorf("a discarded read committed unseen output")
	}
}

func TestAdminQuietRead(t *testing.T) {
	s := sampleScreen(t)
	start := time.Now()
	reply := s.collect(context.Background(), waitPlan{timeout: 350 * time.Millisecond, idle: 100 * time.Millisecond}, start)
	t.Logf("buffer already quiet for 5s, elapsed=%s", time.Since(start))
	if strings.Contains(reply, "still running after") {
		t.Errorf("unread output already present, idle wait did not finish before deadline")
	}
}

func TestAdminInvalidRequest(t *testing.T) {
	var calls atomic.Int32
	srv := mcpServer{out: io.Discard, admin: func(context.Context, adminRequest) adminReply { calls.Add(1); return adminReply{} }}
	srv.client.Store("fixture")
	input := map[string]any{"jsonrpc": "2.0", "method": "tools/call", "params": map[string]any{"name": "shell_read", "arguments": map[string]any{"id": "fixture"}}}
	raw, _ := json.Marshal(input)
	srv.handle(raw)
	srv.wg.Wait()
	if calls.Load() != 0 {
		t.Errorf("mock calls without request id: %d", calls.Load())
	}
}

func TestAdminUTF8Output(t *testing.T) {
	c := &capture{}
	inline := strings.Repeat("界", 24000)
	c.Write([]byte(inline))
	text := c.text()
	text = strings.SplitN(text, "\n", 2)[0]
	if strings.Trim(text, "界") != "" {
		t.Error("long UTF-8 output head contains a broken character or wrong code page")
	}
}

func TestAdminCancelledConsent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := &broker{private: true}
	b.granted.Store(true)
	decision, err := b.approve(ctx, adminRequest{}, "", "")
	if err == nil {
		t.Errorf("already cancelled request received decision %q", decision)
	}
}

func TestAdminAuditMetadata(t *testing.T) {
	var data bytes.Buffer
	b := &broker{private: true, auditSink: func(line []byte) error { _, err := data.Write(line); return err }}
	const secret = "sample-user-content"
	r := adminRequest{ID: "test-id", Op: "send", Input: secret, Command: secret, Cwd: secret, Session: secret, Client: secret, CtrlC: true}
	if err := b.record(r, "denied"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(data.String(), secret) || !strings.Contains(data.String(), "interrupt") || !strings.Contains(data.String(), "test-id") {
		t.Fatal(data.String())
	}
	b.auditSink = func([]byte) error { return errors.New("storage offline") }
	if err := b.authorize(context.Background(), adminRequest{Op: "read"}, "", ""); err == nil || !strings.Contains(refusal(err).Text, "audit") {
		t.Fatalf("missing log failure: %v", err)
	}
}

func TestAdminEarlyCancel(t *testing.T) {
	b := &broker{private: true, sessions: map[string]*session{}}
	b.dispatch(adminRequest{ID: "early", Op: "cancel"})
	out := b.dispatch(adminRequest{ID: "early", Op: "read", Session: "fixture"})
	if !out.Error || !strings.Contains(out.Text, "cancelled before dispatch") {
		t.Fatalf("early cancellation lost: %+v", out)
	}
}

func TestAdminIdleAndMatchAreAlternatives(t *testing.T) {
	s := sampleScreen(t)
	result := s.collect(context.Background(), waitPlan{timeout: time.Second, idle: 100 * time.Millisecond, match: func(string) bool { return false }}, time.Now())
	if !strings.Contains(result, "sample") || strings.Contains(result, "still running") {
		t.Fatal(result)
	}
}

func TestAdminOversizeApproval(t *testing.T) {
	b := &broker{}
	if decision, err := b.approve(context.Background(), adminRequest{}, "", strings.Repeat("x", 30001)); err == nil || decision != "unreviewable" {
		t.Fatal(decision, err)
	}
}

// A send waits for its own output: a prompt still on screen from before the
// send does not end it, even when the program is slow to echo.
func TestAdminSendIgnoresStalePrompt(t *testing.T) {
	s := &session{id: "test", log: newScreenLog(64, 8), wake: make(chan struct{}, 1), exited: make(chan struct{})}
	t.Cleanup(func() { s.log.vt.Close() })
	_, _ = s.log.vt.Write([]byte(`PS C:\> `))
	s.last = time.Now().Add(-5 * time.Second)
	s.log.delta(true)
	since := time.Now()
	go func() {
		time.Sleep(400 * time.Millisecond)
		s.mu.Lock()
		_, _ = s.log.vt.Write([]byte("'answer'\r\nanswer\r\nPS C:\\> "))
		s.last = time.Now()
		s.mu.Unlock()
		s.poke()
	}()
	plan, _ := planFor(adminRequest{Op: "send", Input: "'answer'", Enter: true, Timeout: 5}, nil)
	got := s.collect(context.Background(), plan, since)
	if !strings.Contains(got, "\nanswer\n") {
		t.Fatalf("send returned before its output: %q", got)
	}
	// A read still ends at a prompt with nothing new.
	start := time.Now()
	plan, _ = planFor(adminRequest{Op: "read", Timeout: 5}, nil)
	if got := s.collect(context.Background(), plan, start); got != "(no new output)" || time.Since(start) > 2*time.Second {
		t.Fatalf("read at a prompt: %q after %s", got, time.Since(start))
	}
}

// wait_for looks for the pattern in what the program printed, not in the
// echo of the line just typed.
func TestAdminWaitForSkipsEcho(t *testing.T) {
	s := &session{id: "test", log: newScreenLog(64, 8), wake: make(chan struct{}, 1), exited: make(chan struct{})}
	t.Cleanup(func() { s.log.vt.Close() })
	_, _ = s.log.vt.Write([]byte(`PS C:\> `))
	s.last = time.Now().Add(-5 * time.Second)
	s.log.delta(true)
	since := time.Now()
	write := func(text string) {
		s.mu.Lock()
		_, _ = s.log.vt.Write([]byte(text))
		s.last = time.Now()
		s.mu.Unlock()
		s.poke()
	}
	const typed = "build; echo FINISHED"
	write(typed + "\r\n")
	go func() {
		time.Sleep(500 * time.Millisecond)
		write("FINISHED\r\n")
	}()
	plan, err := planFor(adminRequest{Op: "send", Input: typed, Enter: true, WaitFor: "FINISHED", IdleMs: 5000, Timeout: 5}, func(expr string) (func(string) bool, error) {
		re, err := regexp.Compile(expr)
		if err != nil {
			return nil, err
		}
		return re.MatchString, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := s.collect(context.Background(), plan, since)
	if elapsed := time.Since(since); elapsed < 400*time.Millisecond || !strings.Contains(got, "\nFINISHED") {
		t.Fatalf("after %s: %q", elapsed, got)
	}
}

func TestBrokerWatchPollQueueAndCancel(t *testing.T) {
	b := &broker{private: true, sessions: map[string]*session{}}
	ev := stream.Event{WatchID: "w1", Session: "abc12345", Kind: "match", Seq: 7, Line: "HIT", Wake: "turn"}

	go func() {
		time.Sleep(30 * time.Millisecond)
		b.emitEvent(ev)
	}()
	reply := b.dispatch(adminRequest{ID: "poll-1", Op: "watch_poll", Timeout: 2})
	if len(reply.Events) != 1 || reply.Events[0].Line != "HIT" {
		t.Fatalf("expected queued watch event, got %+v", reply)
	}

	// Cancel stops a blocking watch_poll cleanly.
	done := make(chan adminReply, 1)
	go func() {
		done <- b.dispatch(adminRequest{ID: "poll-2", Op: "watch_poll", Timeout: 10})
	}()
	time.Sleep(30 * time.Millisecond)
	b.dispatch(adminRequest{ID: "poll-2", Op: "cancel"})
	select {
	case out := <-done:
		if len(out.Events) != 0 {
			t.Fatalf("expected empty cancelled poll, got %+v", out)
		}
	case <-time.After(time.Second):
		t.Fatal("watch_poll did not exit on cancel")
	}
}
