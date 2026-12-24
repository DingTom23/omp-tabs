//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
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

func TestAdminStatusNeverStartsHelper(t *testing.T) {
	c := &brokerClient{}
	out := c.call(context.Background(), adminRequest{Op: "status"})
	if out.Status == nil || out.Status.Active || c.proc != 0 {
		t.Fatalf("unexpected status: %+v", out)
	}
	b := &broker{private: true, sessions: map[string]*session{"test": {}}}
	b.granted.Store(true)
	if st := b.dispatch(adminRequest{Op: "status"}).Status; st == nil || !st.Granted || !st.Active || st.Terminals != 1 {
		t.Fatalf("unexpected status: %+v", st)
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

// Only the test binary runs here. No elevation, UAC or real audit location.
func TestJobFixture(t *testing.T) {
	role := os.Getenv("OMP_TABS_TEST_JOB_ROLE")
	if role == "" {
		return
	}
	if role == "parent" {
		t.Setenv("OMP_TABS_TEST_JOB_ROLE", "child")
		c := exec.Command(os.Args[0], "-test.run=^TestJobFixture$")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		_ = c.Wait()
		return
	}
	time.Sleep(15 * time.Second)
}

func TestAdminJobTree(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_TABS_TEST_JOB_ROLE", "parent")
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	defer wr.Close()
	line := windows.ComposeCommandLine([]string{self, "-test.run=^TestJobFixture$"})
	p, err := startManaged(context.Background(), self, line, t.TempDir(), wr, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if p.job != 0 {
			stopJob(p.job)
		}
	}()
	for deadline := time.Now().Add(7 * time.Second); ; {
		n, e := activeInJob(p.job)
		if e != nil {
			t.Fatal(e)
		}
		if n >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected root and child, active=%d", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	err = stopJob(p.job)
	p.job = 0
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("root did not exit")
	}
}

// Packaged apps such as pwsh from the Microsoft Store refuse
// PROC_THREAD_ATTRIBUTE_JOB_LIST, yet must still start inside the job, for a
// one-shot command and in a terminal alike. Runs where pwsh is such an app.
func TestAdminStartsStoreApp(t *testing.T) {
	exe, used, err := shellPath("")
	if err != nil || used != "pwsh" || !strings.Contains(strings.ToLower(exe), `\microsoft\windowsapps\`) {
		t.Skip("pwsh here is not a Microsoft Store app alias")
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer rd.Close()
	line := windows.ComposeCommandLine([]string{exe, "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep 5"})
	p, err := startManaged(context.Background(), exe, line, t.TempDir(), wr, 0)
	wr.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := activeInJob(p.job); err != nil || n < 1 {
		t.Fatalf("pwsh is not in its job: active=%d %v", n, err)
	}
	if err = stopJob(p.job); err != nil {
		t.Fatal(err)
	}
	b := &broker{private: true, sessions: map[string]*session{}, auditSink: func([]byte) error { return nil }}
	b.granted.Store(true)
	defer b.closeAll()
	d := t.TempDir()
	if out := b.dispatch(adminRequest{Op: "run", ID: "one", Cwd: d, Command: "$PSVersionTable.PSEdition"}); out.Error || !strings.Contains(out.Text, "Core") {
		t.Fatalf("one shot: %+v", out)
	}
	if out := b.dispatch(adminRequest{Op: "open", ID: "two", Cwd: d, Timeout: 10}); out.Error || len(b.sessions) != 1 {
		t.Fatalf("terminal: %+v", out)
	}
}

func TestAdminLocalProcessLifecycle(t *testing.T) {
	// Exercise job cleanup and ConPTY on harmless, local test commands without
	// asking Windows for administrator access. The broker is never launched.
	b := &broker{private: true, sessions: map[string]*session{}, auditSink: func([]byte) error { return nil }}
	b.granted.Store(true)
	defer b.closeAll()
	d := t.TempDir()
	out := b.dispatch(adminRequest{Op: "run", Shell: "cmd", ID: "one", Cwd: d, Command: "echo probe-ok"})
	if out.Error || !strings.Contains(out.Text, "probe-ok") {
		t.Fatalf("one shot: %+v", out)
	}
	out = b.dispatch(adminRequest{Op: "open", Shell: "cmd", ID: "two", Cwd: d, Timeout: 5})
	if out.Error || len(b.sessions) != 1 {
		t.Fatalf("terminal: %+v", out)
	}
	var id string
	for k := range b.sessions {
		id = k
	}
	out = b.dispatch(adminRequest{Op: "send", ID: "three", Session: id, Input: "echo terminal-ok", Enter: true, Timeout: 5})
	if out.Error || !strings.Contains(out.Text, "terminal-ok") {
		t.Fatalf("output: %+v", out)
	}
	out = b.dispatch(adminRequest{Op: "close", ID: "four", Session: id})
	if out.Error || len(b.sessions) != 0 {
		t.Fatalf("close: %+v", out)
	}
}

// TestElevateFixture is the program an elevated host would run: it echoes its
// input, then reports what it was given on stderr.
func TestElevateFixture(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_ELEVATE_CHILD") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		fmt.Println("echo:" + sc.Text())
	}
	cwd, _ := os.Getwd()
	fmt.Fprintf(os.Stderr, "cwd=%s\nmarker=%s\nleak=%s\n", cwd, os.Getenv("OMP_TABS_TEST_MARKER"), os.Getenv("OMP_TABS_TEST_LEAK"))
	os.Exit(7)
}

// The host hands its pipe ends to the program as stdin, stdout and stderr,
// with the environment and folder of the unelevated side, not its own.
func TestElevateStreams(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OMP_TABS_TEST_LEAK", "inherited")
	pipe := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		return r, w
	}
	inR, inW := pipe()
	outR, outW := pipe()
	errR, errW := pipe()
	dir := t.TempDir()
	env := []string{"OMP_TABS_TEST_ELEVATE_CHILD=1", "OMP_TABS_TEST_MARKER=passed through", "SystemRoot=" + os.Getenv("SystemRoot")}
	line := windows.ComposeCommandLine([]string{self, "-test.run=^TestElevateFixture$"})
	p, err := startInJob(context.Background(), self, line, dir, env, &[3]*os.File{inR, outW, errW}, 0)
	_, _, _ = inR.Close(), outW.Close(), errW.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer stopJob(p.job)
	go func() {
		_, _ = inW.Write([]byte("hello\n你好\n"))
		_ = inW.Close()
	}()
	var wg sync.WaitGroup
	var out, errs []byte
	wg.Add(2)
	go func() { defer wg.Done(); out, _ = io.ReadAll(outR) }()
	go func() { defer wg.Done(); errs, _ = io.ReadAll(errR) }()
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the program did not finish after its input ended")
	}
	wg.Wait()
	if got := strings.ReplaceAll(string(out), "\r", ""); got != "echo:hello\necho:你好\n" {
		t.Fatalf("stdout %q", got)
	}
	report := string(errs)
	for _, want := range []string{"marker=passed through", "leak=\n"} {
		if !strings.Contains(report, want) {
			t.Fatalf("stderr %q lacks %q", report, want)
		}
	}
	if !strings.Contains(strings.ToLower(report), "cwd="+strings.ToLower(dir)) {
		t.Fatalf("stderr %q: want folder %s", report, dir)
	}
	if p.code != 7 {
		t.Fatalf("exit code %d, want 7", p.code)
	}
}

func TestElevateHeader(t *testing.T) {
	frame := func(h any) io.Reader {
		data, _ := json.Marshal(h)
		return bytes.NewReader(append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...))
	}
	h, err := readElevateHeader(frame(elevateHeader{Exe: `C:\Tools\driver.exe`, Args: []string{"mcp"}, Cwd: `C:\work`, Env: []string{"A=1"}}))
	if err != nil || h.Exe != `C:\Tools\driver.exe` || h.Args[0] != "mcp" || h.Env[0] != "A=1" {
		t.Fatalf("valid header: %+v %v", h, err)
	}
	for name, r := range map[string]io.Reader{
		"relative program": frame(elevateHeader{Exe: "driver.exe", Cwd: `C:\work`}),
		"no folder":        frame(elevateHeader{Exe: `C:\Tools\driver.exe`}),
		"too large":        bytes.NewReader(binary.LittleEndian.AppendUint32(nil, maxElevateHeader+1)),
		"empty":            bytes.NewReader(binary.LittleEndian.AppendUint32(nil, 0)),
		"truncated":        bytes.NewReader(append(binary.LittleEndian.AppendUint32(nil, 50), '{')),
	} {
		if _, err := readElevateHeader(r); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	if _, err := envBlock([]string{"A=1", "BROKEN"}); err == nil {
		t.Fatal("an entry without = was accepted")
	}
}

// Terminals at the user's own privilege: no dialog, no audit, and replies
// that don't claim Administrator.
func TestLocalTerminals(t *testing.T) {
	call, stop := localTerminals()
	defer stop()
	ctx := context.Background()
	open := call(ctx, adminRequest{ID: "1", Op: "open", Shell: "cmd", Cwd: t.TempDir(), Timeout: 10})
	if open.Error || open.Session == "" || !strings.HasPrefix(open.Text, "Terminal "+open.Session+" started") {
		t.Fatalf("open: %+v", open)
	}
	out := call(ctx, adminRequest{ID: "2", Op: "send", Session: open.Session, Input: "echo plain-ok", Enter: true, Timeout: 10})
	if out.Error || !strings.Contains(out.Text, "plain-ok") {
		t.Fatalf("send: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "3", Op: "close", Session: open.Session}); out.Error || out.Text != "Terminal "+open.Session+" closed" {
		t.Fatalf("close: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "4", Op: "read", Session: open.Session}); !out.Error || strings.Contains(out.Text, "Administrator") {
		t.Fatalf("closed terminal: %+v", out)
	}
}
