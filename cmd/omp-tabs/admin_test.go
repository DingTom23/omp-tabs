package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestAdminMode(t *testing.T) {
	for yml, mode := range map[string]string{
		"": "", "admin:\n": "", "admin:\n  mode: off\n": "off",
		"admin:\n  mode: Ask\n": "ask", "admin:\n  mode: bypass\n": "bypass",
	} {
		s, problems := parseSettings([]byte(yml))
		if problems != nil || s.admin != mode {
			t.Fatalf("%q: mode %q, problems %v", yml, s.admin, problems)
		}
	}
	for _, yml := range []string{"admin:\n  mode: default\n", "admin:\n  level: bypass\n"} {
		if _, problems := parseSettings([]byte(yml)); len(problems) != 1 {
			t.Fatalf("%q: want one problem, got %v", yml, problems)
		}
	}
}

func TestAdminAmbiguousMode(t *testing.T) {
	for _, input := range []string{
		"admin:\n  mode: bypass\n  mode: asKk\n",
		"admin:\n  mode: ask\n  mode: bypass\n",
		"admin: {mode: ask}\nADMIN: {mode: bypass}\n",
		"admin: {mode: bypass}\n---\nadmin: {mode: off}\n",
		"admin: {mode: bypass}\nforward: {invalid: true}\n",
	} {
		s, problems := parseSettings([]byte(input))
		if len(problems) == 0 || s.admin != "" {
			t.Errorf("ambiguous admin config retained %q, problems: %v", s.admin, problems)
		}
	}
}

func TestAdminRequestIDs(t *testing.T) {
	for _, id := range []string{"", "null", "true", "[]", "{}", "1.25", "1e5"} {
		if _, ok := requestKey(json.RawMessage(id)); ok {
			t.Fatalf("invalid id accepted: %q", id)
		}
	}
	for raw, want := range map[string]string{"1": "1", "-5": "-5", "\"1\"": "s:1", "\"\\u0031\"": "s:1"} {
		if got, ok := requestKey(json.RawMessage(raw)); !ok || got != want {
			t.Fatalf("id %s: %s", raw, got)
		}
	}
}

func TestTerminalID(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		id := terminalID()
		if len(id) != 8 || strings.Trim(id, "0123456789abcdef") != "" || seen[id] {
			t.Fatalf("terminal id %q", id)
		}
		seen[id] = true
	}
}

func TestToolRequest(t *testing.T) {
	r, err := toolRequest("admin_run", json.RawMessage(`{"command":"whoami","timeout_sec":99999}`))
	if err != nil || r.Op != "run" || r.Timeout != maxRunTimeout {
		t.Fatalf("run: %+v %v", r, err)
	}
	r, err = toolRequest("admin_shell_send", json.RawMessage(`{"id":"1","input":"g"}`))
	if err != nil || !r.Enter || r.Input != "g" || r.Timeout != shellTimeout {
		t.Fatalf("send: %+v %v", r, err)
	}
	r, err = toolRequest("admin_shell_send", json.RawMessage(`{"id":"1","ctrl_c":true}`))
	if err != nil || r.Enter || !r.CtrlC {
		t.Fatalf("ctrl_c: %+v %v", r, err)
	}
	for name, args := range map[string]string{
		"admin_run":         `{"command":"  "}`,
		"admin_shell_send":  `{"id":"1","ctrl_c":true,"input":"x"}`,
		"admin_shell_read":  `{}`,
		"admin_shell_close": `{"id":""}`,
		"admin_shell_open":  `{"shell":"bash"}`,
		"admin_nothing":     `{}`,
	} {
		if _, err := toolRequest(name, json.RawMessage(args)); err == nil {
			t.Fatalf("%s %s: want an error", name, args)
		}
	}
	if _, err := toolRequest("admin_shell_send", json.RawMessage(`{"id":"1","enter":false}`)); err == nil {
		t.Fatal("sending nothing must fail")
	}
}

// A fake broker shows what reaches it and how cancellation flows back.
func TestMCPRoundTrip(t *testing.T) {
	seen := make(chan adminRequest, 4)
	block := make(chan struct{})
	call := func(ctx context.Context, r adminRequest) adminReply {
		seen <- r
		if r.Command == "wait" {
			select {
			case <-ctx.Done():
				return failed("cancelled")
			case <-block:
			}
		}
		return adminReply{Text: "ran " + r.Command}
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := &mcpServer{call: call, cwd: `D:\project`, out: outW}
	done := make(chan error, 1)
	go func() { done <- srv.serve(inR); outW.Close() }()
	lines := bufio.NewScanner(outR)
	send := func(s string) {
		if _, err := io.WriteString(inW, s+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	next := func() map[string]any {
		if !lines.Scan() {
			t.Fatal("no reply")
		}
		var m map[string]any
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"omp","version":"19.8.9"}}}`)
	if m := next(); m["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize: %v", m)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":"t","method":"tools/list"}`)
	if tools := next()["result"].(map[string]any)["tools"].([]any); len(tools) != len(adminTools) {
		t.Fatalf("tools/list: %d tools", len(tools))
	}
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"admin_run","arguments":{"command":"whoami"}}}`)
	m := next()
	if r := <-seen; r.Cwd != `D:\project` || r.Client != "omp 19.8.9" || r.Op != "run" || r.ID == "" {
		t.Fatalf("request: %+v", r)
	}
	res := m["result"].(map[string]any)
	if res["isError"] != false || res["content"].([]any)[0].(map[string]any)["text"] != "ran whoami" {
		t.Fatalf("call: %v", m)
	}
	// Bad arguments come back as a tool error, never as a protocol error.
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"admin_run","arguments":{}}}`)
	if res := next()["result"].(map[string]any); res["isError"] != true {
		t.Fatalf("missing command: %v", res)
	}
	// A cancelled call gets no reply, and the next call still works.
	send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"admin_run","arguments":{"command":"wait"}}}`)
	<-seen
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":4}}`)
	send(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"admin_run","arguments":{"command":"after"}}}`)
	<-seen
	if m := next(); m["id"].(float64) != 5 {
		t.Fatalf("cancelled call answered: %v", m)
	}
	send(`{"jsonrpc":"2.0","id":6,"method":"resources/list"}`)
	if m := next(); m["error"] == nil {
		t.Fatalf("unknown method: %v", m)
	}
	close(block)
	inW.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return")
	}
}

func TestScreenLogDelta(t *testing.T) {
	s := newScreenLog(40, 4)
	write := func(text string) { _, _ = s.vt.Write([]byte(text)) }
	write("PS C:\\> ")
	if got := s.delta(true); got != "PS C:\\>" {
		t.Fatalf("first read %q", got)
	}
	if !s.waiting() {
		t.Fatal("a prompt with the cursor after it is waiting")
	}
	// The typed command, six lines of output scrolling off a four-line screen, a new prompt.
	write("dir\r\n")
	if s.waiting() {
		t.Fatal("not waiting while the command runs")
	}
	for i := 1; i <= 6; i++ {
		write("line " + string(rune('0'+i)) + "\r\n")
	}
	write("PS C:\\> ")
	want := "PS C:\\> dir\nline 1\nline 2\nline 3\nline 4\nline 5\nline 6\nPS C:\\>"
	if got := s.delta(false); got != want {
		t.Fatalf("peek %q", got)
	}
	if got := s.delta(true); got != want {
		t.Fatalf("read %q", got)
	}
	if got := s.delta(true); got != "" {
		t.Fatalf("nothing new, got %q", got)
	}
	// A progress line rewritten in place comes back once, in its final form.
	write("\r\n50%")
	write("\r100%\r\n")
	if got := s.delta(true); !strings.HasSuffix(got, "100%") || strings.Contains(got, "50%") {
		t.Fatalf("progress %q", got)
	}
	// Clearing the screen returns what is visible now.
	write("\x1b[2J\x1b[Hfresh\r\n0:000> ")
	if got := s.delta(true); got != "fresh\n0:000>" || !s.waiting() {
		t.Fatalf("after clear %q", got)
	}
	write("Continue? (y/n) ")
	if !s.waiting() {
		t.Fatal("a question waits for an answer")
	}
}

func TestClip(t *testing.T) {
	small := []byte("short")
	if clip(small) != "short" {
		t.Fatal("short output is kept")
	}
	big := []byte(strings.Repeat("头", keepHead) + strings.Repeat("尾", keepTail))
	got := clip(big)
	if !strings.Contains(got, "bytes omitted") || !strings.HasPrefix(got, "头") || !strings.HasSuffix(got, "尾") || strings.ContainsRune(got, '\uFFFD') {
		t.Fatalf("clipped output splits a character or loses an end")
	}
}

func TestElevateArgs(t *testing.T) {
	for _, c := range []struct {
		args       []string
		configured string
		mode       string
		command    string
		fails      string
	}{
		{[]string{"--", "cua-driver.exe", "mcp"}, "bypass", "bypass", "cua-driver.exe mcp", ""},
		{[]string{"--", "x.exe", "--mode=ask"}, "ask", "ask", "x.exe --mode=ask", ""}, // after -- it belongs to the program
		{[]string{"--mode=ask", "--", "x.exe"}, "bypass", "ask", "x.exe", ""},
		{[]string{"--mode=bypass", "--", "x.exe"}, "", "bypass", "x.exe", ""},
		{[]string{"--", "x.exe"}, "", "", "", "admin.mode"},
		{[]string{"--", "x.exe"}, "off", "", "", "admin.mode"},
		{[]string{"--"}, "bypass", "", "", "nothing to run"},
		{[]string{"x.exe"}, "bypass", "", "", "unknown option"},
		{nil, "bypass", "", "", "nothing to run"},
	} {
		mode, command, err := elevateArgs(c.args, c.configured)
		if c.fails != "" {
			if err == nil || !strings.Contains(err.Error(), c.fails) {
				t.Fatalf("%q: want error %q, got %v", c.args, c.fails, err)
			}
			continue
		}
		if err != nil || mode != c.mode || strings.Join(command, " ") != c.command {
			t.Fatalf("%q: got %q %q %v", c.args, mode, command, err)
		}
	}
}
