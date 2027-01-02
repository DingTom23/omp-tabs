package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DingTom23/omp-tabs/internal/stream"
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
	r, err = toolRequest("shell_send", json.RawMessage(`{"id":"1","input":"g"}`))
	if err != nil || !r.Enter || r.Input != "g" || r.Timeout != shellTimeout {
		t.Fatalf("send: %+v %v", r, err)
	}
	r, err = toolRequest("shell_send", json.RawMessage(`{"id":"1","ctrl_c":true}`))
	if err != nil || r.Enter || !r.CtrlC {
		t.Fatalf("ctrl_c: %+v %v", r, err)
	}
	r, err = toolRequest("shell_send", json.RawMessage(`{"id":"1","keys":["Down","Enter"]}`))
	if err != nil || len(r.Keys) != 2 || r.Enter || r.Input != "" {
		t.Fatalf("keys: %+v %v", r, err)
	}
	r, err = toolRequest("shell_send", json.RawMessage(`{"id":"1","keys":["Down"],"enter":true}`))
	if err != nil || !r.Enter {
		t.Fatalf("keys with enter: %+v %v", r, err)
	}
	r, err = toolRequest("shell_send", json.RawMessage(`{"id":"1","paste":"one\ntwo"}`))
	if err != nil || r.Paste != "one\ntwo" || !r.Enter {
		t.Fatalf("paste: %+v %v", r, err)
	}
	r, err = toolRequest("shell_send", json.RawMessage(`{"id":"1","paste":"one","enter":false}`))
	if err != nil || r.Enter {
		t.Fatalf("paste without enter: %+v %v", r, err)
	}
	r, err = toolRequest("shell_query", json.RawMessage(`{"id":"1","mode":"screen"}`))
	if err != nil || r.QueryMode != "screen" {
		t.Fatalf("query screen: %+v %v", r, err)
	}
	r, err = toolRequest("shell_resize", json.RawMessage(`{"id":"1","cols":120,"rows":40}`))
	if err != nil || r.Op != "resize" || r.Cols != 120 || r.Rows != 40 {
		t.Fatalf("resize: %+v %v", r, err)
	}
	for name, args := range map[string]string{
		"admin_run":     `{"command":"  "}`,
		"shell_send":    `{"id":"1","ctrl_c":true,"input":"x"}`,
		"shell_read":    `{}`,
		"shell_close":   `{"id":""}`,
		"shell_open":    `{"shell":"tcsh"}`,
		"admin_nothing": `{}`,
	} {
		if _, err := toolRequest(name, json.RawMessage(args)); err == nil {
			t.Fatalf("%s %s: want an error", name, args)
		}
	}
	for _, args := range []string{
		`{"id":"1","enter":false}`,
		`{"id":"1","keys":["Bogus"]}`,
		`{"id":"1","keys":["Down"],"input":"x"}`,
		`{"id":"1","keys":["Down"],"paste":"x"}`,
		`{"id":"1","keys":["Down"],"ctrl_c":true}`,
		`{"id":"1","paste":"x","input":"y"}`,
		`{"id":"1","paste":"x\u0000y"}`,
	} {
		if _, err := toolRequest("shell_send", json.RawMessage(args)); err == nil {
			t.Fatalf("shell_send %s: want an error", args)
		}
	}
	for _, args := range []string{
		`{"id":"1","cols":9,"rows":40}`,
		`{"id":"1","cols":501,"rows":40}`,
		`{"id":"1","cols":120,"rows":3}`,
		`{"id":"1","cols":120,"rows":201}`,
		`{"cols":120,"rows":40}`,
	} {
		if _, err := toolRequest("shell_resize", json.RawMessage(args)); err == nil {
			t.Fatalf("shell_resize %s: want an error", args)
		}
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
	srv := &mcpServer{admin: call, cwd: `D:\project`, out: outW}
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
	if tools := next()["result"].(map[string]any)["tools"].([]any); len(tools) != len(toolCatalog(true)) {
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

func TestToolCatalog(t *testing.T) {
	names := func(tools []map[string]any) (out []string) {
		for _, tool := range tools {
			out = append(out, tool["name"].(string))
		}
		return out
	}
	openProps := func(tools []map[string]any) map[string]any {
		for _, tool := range tools {
			if tool["name"] == "shell_open" {
				return tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
			}
		}
		t.Fatal("no shell_open")
		return nil
	}
	plain, admin := toolCatalog(false), toolCatalog(true)
	if got := strings.Join(names(plain), " "); got != "shell_open shell_send shell_read shell_query shell_watch shell_resize shell_close" {
		t.Fatalf("terminals only: %s", got)
	}
	if got := strings.Join(names(admin), " "); got != "admin_run shell_open shell_send shell_read shell_query shell_watch shell_resize shell_close" {
		t.Fatalf("with admin: %s", got)
	}
	toolProps := func(tools []map[string]any, name string) map[string]any {
		for _, tool := range tools {
			if tool["name"] == name {
				return tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
			}
		}
		t.Fatalf("no %s", name)
		return nil
	}
	sendProps := toolProps(plain, "shell_send")
	if _, ok := sendProps["keys"]; !ok {
		t.Fatal("shell_send lacks keys")
	}
	if _, ok := sendProps["paste"]; !ok {
		t.Fatal("shell_send lacks paste")
	}
	queryModes := fmt.Sprint(toolProps(plain, "shell_query")["mode"].(map[string]any)["enum"])
	if !strings.Contains(queryModes, "screen") {
		t.Fatalf("shell_query lacks screen mode: %s", queryModes)
	}
	if _, ok := toolProps(plain, "shell_resize")["cols"]; !ok {
		t.Fatal("shell_resize lacks cols")
	}
	if _, ok := openProps(plain)["admin"]; ok {
		t.Fatal("shell_open offers admin without Administrator tools")
	}
	if _, ok := openProps(admin)["admin"]; !ok {
		t.Fatal("shell_open lacks admin with Administrator tools")
	}
	if _, ok := openProps(plain)["spool_file"]; !ok {
		t.Fatal("shell_open lacks spool_file")
	}
	for _, tool := range append(plain, admin...) {
		if strings.Contains(tool["description"].(string), "admin_shell") {
			t.Fatalf("%s still names the old tools", tool["name"])
		}
	}
	r, err := toolRequest("shell_open", json.RawMessage(`{"admin":true,"command":"python"}`))
	if err != nil || r.Op != "open" || !r.Admin || r.Command != "python" {
		t.Fatalf("shell_open: %+v %v", r, err)
	}
	if _, err := toolRequest("shell_open", json.RawMessage(`{"admin":true,"spool_file":"a.log"}`)); err == nil {
		t.Fatal("expected spool_file on admin terminal to be rejected")
	}
	if r, err := toolRequest("shell_open", json.RawMessage(`{"spool_file":"logs/a.log"}`)); err != nil || r.SpoolFile != "logs/a.log" {
		t.Fatalf("shell_open spool_file: %+v %v", r, err)
	}
	if _, err := toolRequest("shell_query", json.RawMessage(`{"id":"abcd","mode":"search"}`)); err == nil {
		t.Fatal("expected search without pattern to be rejected")
	}
	if r, err := toolRequest("shell_query", json.RawMessage(`{"id":"abcd","mode":"slice","from_line":5,"to_line":20,"limit":10}`)); err != nil || r.Op != "query" || r.QueryMode != "slice" || r.FromLine != 5 {
		t.Fatalf("shell_query: %+v %v", r, err)
	}
	if _, err := toolRequest("shell_watch", json.RawMessage(`{"id":"abcd","action":"add"}`)); err == nil {
		t.Fatal("expected add without pattern or on_exit to be rejected")
	}
	if _, err := toolRequest("shell_watch", json.RawMessage(`{"id":"abcd","action":"remove"}`)); err == nil {
		t.Fatal("expected remove without watch_id to be rejected")
	}
	if r, err := toolRequest("shell_watch", json.RawMessage(`{"id":"abcd","pattern":"ERR","mode":"continuous","wake":"passive","cooldown_ms":500}`)); err != nil || r.Op != "watch" || r.WatchAction != "add" || r.WatchMode != "continuous" || r.Wake != "passive" {
		t.Fatalf("shell_watch: %+v %v", r, err)
	}
	if r, err := toolRequest("shell_resize", json.RawMessage(`{"id":"abcd","cols":100,"rows":30}`)); err != nil || r.Op != "resize" || r.Cols != 100 || r.Rows != 30 {
		t.Fatalf("shell_resize: %+v %v", r, err)
	}
	if _, err := toolRequest("shell_query", json.RawMessage(`{"id":"abcd","mode":"screen","pattern":"x"}`)); err != nil {
		t.Fatalf("shell_query screen: %v", err)
	}
}

func TestAdminWatchAddedDuringLastPoll(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	srv := &mcpServer{admin: func(ctx context.Context, r adminRequest) adminReply {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return adminReply{}
	}}
	srv.ensureAdminWatchPoll()
	<-started
	srv.ensureAdminWatchPoll()
	close(release)
	srv.wg.Wait()
	if calls.Load() != 2 {
		t.Fatalf("new watch was stranded after %d poll(s)", calls.Load())
	}
	srv.stopAdminWatchPoll(true)
	srv.ensureAdminWatchPoll()
	srv.wg.Wait()
	if calls.Load() != 2 {
		t.Fatal("late watch restarted polling after shutdown")
	}
}

func TestMCPWatchNotifications(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var polled atomic.Int32
	srv := &mcpServer{
		private: true,
		out:     outW,
		admin: func(ctx context.Context, r adminRequest) adminReply {
			switch r.Op {
			case "open":
				return adminReply{Session: "adm10001", Text: "Administrator terminal adm10001 started: cmd"}
			case "watch":
				// The once watch fired before add returned.
				return adminReply{Text: "Watch w1 added on adm10001: HIT", ActiveWatches: 0}
			case "watch_poll":
				if polled.Add(1) == 1 {
					return adminReply{
						Events:        []stream.Event{{WatchID: "w1", Session: "adm10001", Kind: "match", Seq: 3, Line: "HIT", Wake: "turn"}},
						ActiveWatches: 0,
					}
				}
				return adminReply{ActiveWatches: 0}
			}
			return adminReply{}
		},
	}
	done := make(chan error, 1)
	go func() {
		done <- srv.serve(inR)
		_ = outW.Close()
	}()
	send := func(s string) { _, _ = io.WriteString(inW, s+"\n") }
	dec := json.NewDecoder(outR)
	var seenNotify map[string]any
	readUntil := func(match func(map[string]any) bool) map[string]any {
		for {
			var m map[string]any
			if err := dec.Decode(&m); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if m["method"] == "omp-tabs/watch_event" {
				seenNotify = m
			}
			if match(m) {
				return m
			}
		}
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"shell_open","arguments":{"admin":true,"command":"cmd"}}}`)
	readUntil(func(m map[string]any) bool { return m["id"] == float64(1) })
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"shell_watch","arguments":{"id":"adm10001","pattern":"HIT"}}}`)
	readUntil(func(m map[string]any) bool { return m["id"] == float64(2) })
	if seenNotify == nil {
		readUntil(func(m map[string]any) bool { return m["method"] == "omp-tabs/watch_event" })
	}
	params := seenNotify["params"].(map[string]any)
	if params["line"] != "HIT" || params["session"] != "adm10001" {
		t.Fatalf("unexpected notification: %+v", seenNotify)
	}
	// Direct local notification path (run async because io.Pipe is unbuffered).
	go srv.notify("omp-tabs/watch_event", stream.Event{WatchID: "w2", Session: "loc10001", Kind: "match", Line: "LOCAL_HIT"})
	readUntil(func(m map[string]any) bool {
		return m["method"] == "omp-tabs/watch_event" && m["params"].(map[string]any)["line"] == "LOCAL_HIT"
	})
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Terminals are served by the side that opened them; admin_run and
// Administrator terminals only by the elevated helper.
func TestTerminalRouting(t *testing.T) {
	var mu sync.Mutex
	var log []string
	side := func(name string) adminCaller {
		n := 0
		return func(_ context.Context, r adminRequest) adminReply {
			mu.Lock()
			defer mu.Unlock()
			log = append(log, name+":"+r.Op)
			if r.Op == "open" {
				n++
				id := fmt.Sprintf("%s%d", name, n)
				return adminReply{Session: id, Text: "started " + id}
			}
			out := adminReply{Text: name + " " + r.Op + " " + r.Session}
			if r.Op == "close" {
				out.Session = terminalKey(r.Session)
			}
			return out
		}
	}
	call := func(s *mcpServer, id int, tool string, args string) (string, bool) {
		var out bytes.Buffer
		s.out = &out
		s.handle(json.RawMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, args)))
		s.wg.Wait()
		var m struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
				IsError bool                    `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal(out.Bytes(), &m); err != nil {
			t.Fatalf("%s: %v %q", tool, err, out.String())
		}
		return m.Result.Content[0].Text, m.Result.IsError
	}
	s := &mcpServer{admin: side("admin"), local: side("local"), private: true}
	s.client.Store("")
	if text, _ := call(s, 1, "shell_open", `{}`); text != "started local1" {
		t.Fatalf("plain open: %s", text)
	}
	if text, _ := call(s, 2, "shell_open", `{"admin":true}`); text != "started admin1" {
		t.Fatalf("admin open: %s", text)
	}
	if text, _ := call(s, 3, "shell_send", `{"id":"admin1","input":"x"}`); text != "admin send admin1" {
		t.Fatalf("send to the admin terminal: %s", text)
	}
	if text, _ := call(s, 4, "shell_read", `{"id":" #local1"}`); text != "local read  #local1" {
		t.Fatalf("read from the plain terminal: %s", text)
	}
	if text, isErr := call(s, 5, "shell_read", `{"id":"nobody"}`); !isErr || !strings.Contains(text, "no terminal") {
		t.Fatalf("unknown terminal: %s", text)
	}
	// Revoking forgets the Administrator terminals only.
	var out bytes.Buffer
	s.out = &out
	s.handle(json.RawMessage(`{"jsonrpc":"2.0","id":6,"method":"omp-tabs/revoke"}`))
	s.wg.Wait()
	if !strings.Contains(out.String(), `"revoked":true`) {
		t.Fatalf("revoke: %s", out.String())
	}
	if _, isErr := call(s, 7, "shell_send", `{"id":"admin1","input":"x"}`); !isErr {
		t.Fatal("an Administrator terminal survived revoke")
	}
	if text, _ := call(s, 8, "shell_close", `{"id":"local1"}`); text != "local close local1" {
		t.Fatalf("plain terminal after revoke: %s", text)
	}
	if _, isErr := call(s, 9, "shell_read", `{"id":"local1"}`); !isErr {
		t.Fatal("a closed terminal is still routed")
	}
	mu.Lock()
	got := strings.Join(log, " ")
	mu.Unlock()
	if got != "local:open admin:open admin:send local:read admin:revoke local:close" {
		t.Fatalf("calls: %s", got)
	}
	// Without Administrator tools neither admin_run nor admin terminals exist.
	plain := &mcpServer{local: side("local")}
	plain.client.Store("")
	if text, isErr := call(plain, 1, "admin_run", `{"command":"whoami"}`); !isErr || !strings.Contains(text, "unknown tool") {
		t.Fatalf("admin_run without admin: %s", text)
	}
	if text, isErr := call(plain, 2, "shell_open", `{"admin":true}`); !isErr || !strings.Contains(text, "not enabled") {
		t.Fatalf("admin terminal without admin: %s", text)
	}
}

// A terminal is forgotten only once its side no longer has it. One whose
// close was denied, cancelled or refused keeps running, so it must stay
// reachable; one closed without confirmed cleanup is gone all the same.
func TestTerminalCloseKeepsLiveTerminals(t *testing.T) {
	var closes []adminReply
	side := func(_ context.Context, r adminRequest) adminReply {
		switch r.Op {
		case "open":
			return adminReply{Session: "a1", Text: "started a1"}
		case "close":
			out := closes[0]
			closes = closes[1:]
			return out
		}
		return adminReply{Text: r.Op + " " + r.Session}
	}
	s := &mcpServer{admin: side, local: side, private: true}
	s.client.Store("")
	call := func(id int, tool, args string) (string, bool) {
		var out bytes.Buffer
		s.out = &out
		s.handle(json.RawMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, args)))
		s.wg.Wait()
		var m struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
				IsError bool                    `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal(out.Bytes(), &m); err != nil {
			t.Fatalf("%s: %v %q", tool, err, out.String())
		}
		return m.Result.Content[0].Text, m.Result.IsError
	}
	call(1, "shell_open", `{"admin":true}`)
	closes = []adminReply{
		failed("The user denied this request in the Administrator dialog."),
		failed("cancelled"),
		{Session: "a1", Text: "terminal cleanup not confirmed: 1 processes still active", Error: true},
	}
	for i, want := range []string{"denied", "cancelled"} {
		if text, isErr := call(2+2*i, "shell_close", `{"id":"#a1"}`); !isErr || !strings.Contains(text, want) {
			t.Fatalf("close: %s", text)
		}
		if text, isErr := call(3+2*i, "shell_read", `{"id":"a1"}`); isErr || text != "read a1" {
			t.Fatalf("terminal lost after a %s close: %s", want, text)
		}
	}
	if _, isErr := call(6, "shell_close", `{"id":"a1"}`); !isErr {
		t.Fatal("unconfirmed cleanup reported as success")
	}
	if text, isErr := call(7, "shell_read", `{"id":"a1"}`); !isErr || !strings.Contains(text, "no terminal") {
		t.Fatalf("a closed terminal is still routed: %s", text)
	}
}

func TestWithoutEcho(t *testing.T) {
	for _, c := range []struct{ text, typed, want string }{
		{`PS C:\> make & echo FINISHED`, "make & echo FINISHED", `PS C:\> `},
		{"PS C:\\> make & echo FINISHED\nFINISHED\nPS C:\\>", "make & echo FINISHED", "PS C:\\> \nFINISHED\nPS C:\\>"},
		// wrapped at the screen edge, the space at the wrap trimmed
		{"> echo aaaaa\nbbbbb DONE", "echo aaaaa bbbbb DONE  ", "> "},
		// each typed line, between continuation prompts
		{"PS> if ($x) {\n>> 'DONE'\n>> }\nDONE\nPS>", "if ($x) {\n'DONE'\n}", "PS> \n>> \n>> \nDONE\nPS>"},
		// an echo still arriving
		{"PS> make & echo FIN", "make & echo FINISHED", "PS> "},
		// nothing echoed, as at a password prompt
		{"Password:\nWelcome", "hunter2", "Password:\nWelcome"},
		{"anything", "", "anything"},
		{"PS> 你好 DONE", "你好 DONE", "PS> "},
	} {
		if got := withoutEcho(c.text, c.typed); got != c.want {
			t.Errorf("withoutEcho(%q, %q) = %q, want %q", c.text, c.typed, got, c.want)
		}
	}
	plan := func(r adminRequest) waitPlan {
		p, err := planFor(r, func(expr string) (func(string) bool, error) {
			return func(s string) bool { return strings.Contains(s, expr) }, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	echoed := "PS> echo DONE"
	if plan(adminRequest{Op: "send", Input: "echo DONE", WaitFor: "DONE"}).matches(echoed) {
		t.Fatal("a send matched its own echo")
	}
	if !plan(adminRequest{Op: "send", Input: "echo DONE", WaitFor: "DONE"}).matches(echoed + "\nDONE") {
		t.Fatal("a send missed its output")
	}
	if !plan(adminRequest{Op: "read", WaitFor: "DONE"}).matches(echoed) {
		t.Fatal("a read no longer matches all new output")
	}
	if !plan(adminRequest{Op: "send", CtrlC: true, WaitFor: "DONE"}).matches(echoed) {
		t.Fatal("Ctrl+C has no echo to skip")
	}
}
