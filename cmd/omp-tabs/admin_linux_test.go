package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"golang.org/x/sys/unix"
)

type recordingSudoPty struct {
	pty.Pty
	writes chan string
}

func (p *recordingSudoPty) Read([]byte) (int, error) { return 0, io.EOF }
func (p *recordingSudoPty) Write(b []byte) (int, error) {
	p.writes <- string(b)
	return len(b), nil
}

func TestSudoInputOrder(t *testing.T) {
	fake := &recordingSudoPty{writes: make(chan string, 128)}
	h := &rootHelper{term: fake}
	p, _ := h.showSudo(adminRequest{}, func() { t.Error("unexpected cancellation") })
	defer p.term.Close()
	want := strings.Repeat("abcdef123", 12) + "\r"
	for _, ch := range want {
		p.keys([]byte(string(ch)))
	}
	timeout := time.After(3 * time.Second)
	var got strings.Builder
	for got.Len() < len(want) {
		select {
		case s := <-fake.writes:
			got.WriteString(s)
		case <-timeout:
			t.Fatal("timed out waiting for the input")
		}
	}
	if got.String() != want {
		t.Fatalf("input out of order: %q", got.String())
	}
}

func alive(pid int) bool {
	st, err := readStat(pid)
	return err == nil && !st.gone
}

func gone(t *testing.T, what string, pid int) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); alive(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(until) {
			_ = unix.Kill(pid, unix.SIGKILL)
			t.Fatalf("%s: process %d is still running", what, pid)
		}
	}
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		data, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && bytes.HasSuffix(data, []byte("\n")) {
			return pid
		}
	}
	t.Fatalf("no process id in %s", path)
	return 0
}

// Terminals at the user's own privilege: bash without startup files, input,
// Ctrl+C, programs, and replies that don't claim root.
func TestLocalTerminals(t *testing.T) {
	call, stop := localTerminals(nil)
	defer stop()
	ctx := context.Background()
	dir := t.TempDir()
	open := call(ctx, adminRequest{ID: "1", Op: "open", Cwd: dir, Timeout: 10})
	if open.Error || open.Session == "" || !strings.HasPrefix(open.Text, "Terminal "+open.Session+" started: bash") {
		t.Fatalf("open: %+v", open)
	}
	start := time.Now()
	out := call(ctx, adminRequest{ID: "2", Op: "send", Session: open.Session, Input: "echo plain-$((40+2)); pwd; tty", Enter: true, Timeout: 10})
	if out.Error || !strings.Contains(out.Text, "plain-42") || !strings.Contains(out.Text, dir) || !strings.Contains(out.Text, "/dev/pts/") {
		t.Fatalf("send: %+v", out)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the prompt was not recognized: %s", took)
	}
	start = time.Now()
	out = call(ctx, adminRequest{ID: "3", Op: "send", Session: open.Session, Input: "sleep 1; echo FINISHED", Enter: true, WaitFor: "FINISHED", Timeout: 20})
	if took := time.Since(start); out.Error || took < 900*time.Millisecond || !strings.Contains(out.Text, "\nFINISHED") {
		t.Fatalf("wait_for after %s: %+v", took, out)
	}
	call(ctx, adminRequest{ID: "4", Op: "send", Session: open.Session, Input: "sleep 60", Enter: true, IdleMs: 300, Timeout: 1})
	if out = call(ctx, adminRequest{ID: "5", Op: "send", Session: open.Session, CtrlC: true, Timeout: 5}); out.Error || !strings.Contains(out.Text, "^C") {
		t.Fatalf("ctrl+c: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "6", Op: "close", Session: open.Session}); out.Error || out.Text != "Terminal "+open.Session+" closed" {
		t.Fatalf("close: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "7", Op: "read", Session: open.Session}); !out.Error || strings.Contains(out.Text, "root") {
		t.Fatalf("closed terminal: %+v", out)
	}
	out = call(ctx, adminRequest{ID: "8", Op: "open", Command: "printf 'name? '; read n; echo hi $n; exit 3", Cwd: dir, Timeout: 10})
	if out.Error || !strings.Contains(out.Text, "name?") {
		t.Fatalf("program: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "9", Op: "send", Session: out.Session, Input: "omp", Enter: true, Timeout: 10}); !strings.Contains(out.Text, "hi omp") || !strings.Contains(out.Text, "exited with code 3") {
		t.Fatalf("program: %+v", out)
	}
	if out = call(ctx, adminRequest{ID: "10", Op: "open", Shell: "zsh"}); out.Error {
		if _, ok := findShell("zsh", false); ok || !strings.Contains(out.Text, "zsh is not installed") {
			t.Fatalf("zsh: %+v", out)
		}
	}
}

// Closing a terminal ends what it started: background jobs, and processes
// that left the terminal and their parent behind.
func TestJobEndsDetachedProcesses(t *testing.T) {
	const script = `sleep 300 & echo $! >plain
setsid sh -c 'sleep 300 & echo $! >detached; echo $$ >session; exec sleep 300' &
(setsid sleep 300 >/dev/null 2>&1 & echo $! >orphan)
sleep 300`
	for _, cgroup := range []bool{true, false} {
		t.Run(fmt.Sprintf("cgroup=%t", cgroup), func(t *testing.T) {
			dir := t.TempDir()
			rd, wr, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer rd.Close()
			l, err := commandLaunch("sh", script, false)
			if err != nil {
				t.Fatal(err)
			}
			p, err := startPiped(context.Background(), l, dir, os.Environ(), wr)
			_ = wr.Close()
			if err != nil {
				t.Fatal(err)
			}
			if p.job.cgroup == "" && cgroup {
				_ = stopJob(p.job)
				t.Skip("no cgroup of its own here")
			}
			var pids []int
			for _, name := range []string{"plain", "detached", "session", "orphan"} {
				pids = append(pids, readPid(t, filepath.Join(dir, name)))
			}
			dirOfJob := p.job.cgroup
			if !cgroup {
				p.job.cgroup = "" // find the processes the other way
			}
			if err := stopJob(p.job); err != nil {
				t.Fatal(err)
			}
			<-p.done
			if p.code != 128+uint32(unix.SIGKILL) {
				t.Errorf("exit code %d", p.code)
			}
			for i, pid := range pids {
				gone(t, []string{"plain", "detached", "session", "orphan"}[i], pid)
			}
			if dirOfJob != "" {
				removeCgroup(dirOfJob)
				if _, err := os.Stat(dirOfJob); err == nil {
					t.Errorf("%s was left behind", dirOfJob)
				}
			}
		})
	}
}

// A process that got a dead job's number belongs to someone else.
func TestJobIgnoresReusedNumber(t *testing.T) {
	cmd := exec.Command("sleep", "300")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if err := stopJob(&job{pid: cmd.Process.Pid, born: "1", mark: markName + "none"}); err != nil || !alive(cmd.Process.Pid) {
		t.Fatalf("ended a stranger's process: %v", err)
	}
}

// What root runs comes from system folders, never from the caller's PATH,
// and it sees nothing of the caller's environment.
func TestRootIgnoresCallerEnvironment(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bash"), []byte("#!/bin/sh\necho planted\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("LD_PRELOAD_TEST", "leak")
	t.Setenv("BASH_ENV", filepath.Join(dir, "bash"))
	if p, _ := findShell("bash", false); p != filepath.Join(dir, "bash") {
		t.Fatalf("local bash: %s", p)
	}
	if p, ok := findShell("bash", true); !ok || strings.HasPrefix(p, dir) {
		t.Fatalf("root bash: %s", p)
	}
	for _, kv := range (&broker{}).childEnv() {
		if strings.Contains(kv, dir) || strings.Contains(kv, "leak") {
			t.Fatalf("root got %s", kv)
		}
	}
	if strings.Contains(rootPath(), dir) || !strings.Contains(rootPath(), "/usr/bin") {
		t.Fatalf("root path %s", rootPath())
	}
}

func TestOutsideTheWindow(t *testing.T) {
	t.Setenv("OMP_TABS_ADMIN_SOCKET", "")
	call, stop := adminClient(true, true)
	defer stop()
	if out := call(context.Background(), adminRequest{ID: "1", Op: "run", Command: "id"}); !out.Error || !strings.Contains(out.Text, "inside OMP Tabs only") {
		t.Fatalf("%+v", out)
	}
	if out := call(context.Background(), adminRequest{Op: "status"}); out.Error || out.Status == nil || out.Status.Active {
		t.Fatalf("%+v", out)
	}
}

// agentInTab plays OMP: it starts the Administrator server like the
// extension does and turns each line typed into a request.
func agentInTab() {
	log, _ := os.OpenFile(os.Getenv("OMP_TABS_TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	server := exec.Command(os.Getenv("OMP_TABS_EXE"), "admin-mcp", "--private", "--mode="+os.Getenv("OMP_TABS_ADMIN"))
	server.Stderr = os.Stderr
	in, _ := server.StdinPipe()
	out, _ := server.StdoutPipe()
	if err := server.Start(); err != nil {
		panic(err)
	}
	send := func(id int, method string, params any) {
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		_, _ = in.Write(append(data, '\n'))
	}
	send(0, "initialize", map[string]any{"clientInfo": map[string]any{"name": "test agent"}})
	go func() {
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			var m struct {
				ID     int
				Result struct {
					Content   []struct{ Text string }
					IsError   bool
					Active    *bool
					Granted   bool
					Terminals int
					Revoked   bool
				}
			}
			_ = json.Unmarshal(lines.Bytes(), &m)
			switch r := m.Result; {
			case m.ID == 0:
				fmt.Println("agent ready")
			case len(r.Content) > 0:
				fmt.Printf("reply %d %t: %s\n", m.ID, r.IsError, strings.ReplaceAll(r.Content[0].Text, "\n", " | "))
			case r.Active != nil:
				fmt.Printf("status %d: active=%t granted=%t terminals=%d\n", m.ID, *r.Active, r.Granted, r.Terminals)
			default:
				fmt.Printf("done %d: %t\n", m.ID, r.Revoked)
			}
		}
	}()
	lines := bufio.NewScanner(os.Stdin)
	for id := 1; lines.Scan(); id++ {
		fmt.Fprintln(log, lines.Text())
		op, rest, _ := strings.Cut(lines.Text(), " ")
		tool := func(name string, args any) { send(id, "tools/call", map[string]any{"name": name, "arguments": args}) }
		switch op {
		case "run":
			tool("admin_run", map[string]any{"command": rest})
		case "open":
			tool("shell_open", map[string]any{"admin": true, "command": rest})
		case "status", "revoke":
			send(id, "omp-tabs/"+op, nil)
		case "cancel":
			_, _ = fmt.Fprintf(in, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%s}}`+"\n", rest)
		case "quit":
			return
		}
	}
}

// adminWindow starts the launcher with agentInTab as its OMP.
func adminWindow(t *testing.T, mode string) (w *testWindow, log, exe string, pid int) {
	t.Helper()
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dir, home := t.TempDir(), t.TempDir()
	bin := filepath.Join(dir, "omp-tabs")
	if err := os.WriteFile(bin, self, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"omp-tabs.yml", "omp-tabs-host.ts", "omp-tabs-folds.ts", "omp-tabs-writes.ts", "omp-tabs-progress.ts", "omp-tabs-admin.ts", "omp-tabs-library.ts", "omp-tabs-look.ts", "omp-tabs-views.ts", "omp-tabs-terminals.ts"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(home, "settings.yml")
	log = filepath.Join(home, "typed")
	if err := os.WriteFile(config, []byte("admin:\n  mode: "+mode+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pt, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := pt.Resize(110, 30); err != nil {
		t.Fatal(err)
	}
	cmd := pt.Command(bin)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "XDG_STATE_HOME=" + home, "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "LANG=C.UTF-8", "OMP_TABS_LANG=en", "OMP_TABS_SOUND=off", "GORACE=halt_on_error=1",
		"OMP_TABS_CONFIG=" + config, "OMP_TABS_OMP=" + bin, "OMP_TABS_TEST_INSIDE=agent", "OMP_TABS_TEST_LOG=" + log}
	screen := cvt.NewSafeEmulator(110, 30)
	w = &testWindow{t: t, p: pt, vt: screen, done: make(chan error, 1)}
	t.Cleanup(w.stop)
	w.stopChild = startTestWindow(t, cmd)
	afterStart(pt)
	go func() { w.done <- cmd.Wait() }()
	go io.Copy(screen, pt)
	go io.Copy(pt, screen)
	w.has("agent ready")
	return w, log, bin, cmd.Process.Pid
}

// The whole way from an agent's request to root and back. It needs a root
// login or a sudo account: OMP_TABS_TEST_SUDO is that account's password, or
// "none" where sudo asks for none, as on GitHub's runners.
func TestAdminThroughSudo(t *testing.T) {
	password, asRoot := os.Getenv("OMP_TABS_TEST_SUDO"), os.Geteuid() == 0
	if password == "" && !asRoot {
		t.Skip("set OMP_TABS_TEST_SUDO to the sudo password, or to none")
	}
	asks := !asRoot && password != "none"
	pause := func() { time.Sleep(promptDelay + 200*time.Millisecond) }
	unlock := func(w *testWindow) {
		if asks {
			w.has("Your sudo password is needed")
			pause()
			w.send(password + "\r")
		}
	}
	const question, down, up = "Allow the agent to run this command as root?", "\x1b[B", "\x1b[A"

	t.Run("ask", func(t *testing.T) {
		w, log, exe, pid := adminWindow(t, "ask")
		// Another program of the same user can neither look into the launcher
		// nor have its own file elevated in the launcher's place.
		if _, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid)); err == nil && !asRoot {
			t.Fatal("the launcher's open files are exposed")
		}
		if err := os.Rename(exe, exe+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, []byte("#!/bin/sh\necho planted >&2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		w.send("status\r")
		w.has("status 1: active=false")
		if asks {
			// Dismissing sudo's prompt runs nothing and leaves nothing behind.
			w.send("run id -u\r")
			w.has("Your sudo password is needed")
			pause()
			w.send("\x1b")
			w.has("reply 2 true: the user dismissed the sudo password prompt")
			// A wrong password is sudo's to refuse.
			w.send("run id -u\r")
			w.has("Your sudo password is needed")
			pause()
			w.send("wrong\r")
			w.wait("a second try", func(v string) bool {
				return strings.Contains(strings.ToLower(v), "try again") || strings.Contains(v, "incorrect")
			})
			w.send(password + "\r")
		} else {
			w.send("status\r")
			w.has("status 2: active=false")
			w.send("run id -u\r")
		}
		w.has(question)
		w.has("bash  ›  id -u")
		w.has("From: test agent")
		pause()
		w.send("\r") // Deny is selected
		w.has("reply 3 true: The user denied this request")

		// The files root makes are readable, its environment is its own, and
		// standard input is closed.
		target := filepath.Join(t.TempDir(), "made")
		w.send("run id -u; echo $HOME; cat; umask; touch " + target + "; exit 7\r")
		w.has(question)
		pause()
		w.send(down)
		w.send("\r")
		w.has("exit code 7")
		w.has("bash as root | 0 | /root | 0022")
		if st, err := os.Stat(target); err != nil || st.Sys().(*syscall.Stat_t).Uid != 0 {
			t.Fatalf("made by root: %v %v", st, err)
		}

		// Allow the conversation: no more questions, until a revoke.
		pids := t.TempDir()
		w.send("open echo $$ >" + pids + "/shell; setsid sleep 300 & echo $! >" + pids + "/daemon; echo up; sleep 300\r")
		w.has("Allow the agent to open a terminal as root?")
		pause()
		w.send(up)
		w.send("\r")
		w.has("Root terminal")
		shell, daemon := readPid(t, pids+"/shell"), readPid(t, pids+"/daemon")
		w.send("status\r")
		w.has("active=true granted=true terminals=1")
		w.send("run echo unasked-$((1+1))\r")
		w.has("unasked-2")
		w.send("revoke\r")
		w.has("done 8: true")
		gone(t, "terminal after a revoke", shell)
		gone(t, "daemon after a revoke", daemon)
		w.send("status\r")
		w.has("status 9: active=false")

		// The next request elevates and asks again. Cancelling withdraws it.
		w.send("run sleep 301\r")
		unlock(w)
		w.has("sleep 301")
		w.has(question)
		w.t.Log(w.compact())
		pause()
		w.send(down)
		w.send("\r")
		w.wait("the prompt to go", func(v string) bool { return !strings.Contains(v, question) })
		data, _ := os.ReadFile(log)
		if asks && strings.Contains(string(data), password) {
			t.Fatal("the agent's side received the password")
		}

		// Closing the window ends what still runs as root.
		var sleeping int
		for until := time.Now().Add(5 * time.Second); sleeping == 0 && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			entries, _ := os.ReadDir("/proc")
			for _, e := range entries {
				if line, _ := os.ReadFile("/proc/" + e.Name() + "/cmdline"); string(line) == "sleep\x00301\x00" {
					sleeping, _ = strconv.Atoi(e.Name())
				}
			}
		}
		if sleeping == 0 {
			t.Fatalf("the command did not start\n%s", w.compact())
		}
		w.stop()
		gone(t, "command after the window closed", sleeping)
		if left, _ := filepath.Glob("/run/omp-tabs.*"); len(left) > 0 {
			t.Errorf("left behind: %v", left)
		}
		if audit, err := os.ReadFile("/var/log/omp-tabs/admin-audit.log"); err != nil ||
			!strings.Contains(string(audit), `"decision":"allowed conversation"`) || !strings.Contains(string(audit), `"decision":"revoked"`) || strings.Contains(string(audit), "unasked") {
			t.Errorf("audit log: %v\n%s", err, audit)
		}
	})

	t.Run("bypass", func(t *testing.T) {
		w, _, _, _ := adminWindow(t, "bypass")
		w.send("run id -u; tty; pwd\r")
		unlock(w)
		w.has("| 0 | not a tty |")
		w.send("revoke\r")
		w.has("done 2: true")
		w.send("run id -u\r")
		unlock(w)
		w.has(question)
		// Withdrawn by the agent, the question goes away. These keys still
		// reach the conversation: the prompt only just appeared.
		w.send("cancel 3\r")
		w.wait("the prompt to go", func(v string) bool { return !strings.Contains(v, question) })
		w.stop()
	})
}

// The tools as a model meets them: offered by the extension in a real OMP,
// one terminal at the user's own privilege and one command as root.
func TestToolsInOMP(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" {
		t.Skip("run the packaged launcher")
	}
	password, asRoot := os.Getenv("OMP_TABS_TEST_SUDO"), os.Geteuid() == 0
	if password == "" && !asRoot {
		t.Skip("set OMP_TABS_TEST_SUDO to the sudo password, or to none")
	}
	results := make(chan string, 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools []struct {
				Function struct{ Name string }
			}
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		var offered, done []string
		for _, tool := range req.Tools {
			offered = append(offered, tool.Function.Name)
		}
		for _, m := range req.Messages {
			if m["role"] == "tool" {
				done = append(done, fmt.Sprint(m["content"]))
			}
		}
		call := func(name, args string) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_%d\",\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%q}}]},\"finish_reason\":null}]}\n\n", len(done), name, args)
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
		}
		switch len(done) {
		case 0:
			results <- strings.Join(offered, " ")
			call("shell_open", `{"command":"echo terminal-of-$(id -u); sleep 30"}`)
		case 1:
			results <- done[0]
			call("admin_run", `{"command":"echo root-is-$(id -u)"}`)
		default:
			results <- done[1]
			fixtureReply(w, "tools-completed")
		}
	}))
	defer server.Close()
	project := newTestProject(t, "tools", server.URL)
	if err := os.WriteFile(filepath.Join(project.agent, "omp-tabs.yml"), []byte("admin:\n  mode: ask\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := project.start(121, 34)
	next := func(want string) {
		t.Helper()
		// OMP may ask on the side, for a title, with the same messages.
		last := ""
		for timeout := time.After(30 * time.Second); !strings.Contains(last, want); {
			select {
			case last = <-results:
			case <-timeout:
				t.Fatalf("waiting for %q, last %q\n%s", want, last, w.compact())
			}
		}
	}
	w.has("Local Probe")
	w.send("use the tools\r")
	next("admin_run")
	next(fmt.Sprintf("terminal-of-%d", os.Geteuid()))
	if !asRoot && password != "none" {
		w.has("需要你的 sudo 密码")
		time.Sleep(promptDelay + 200*time.Millisecond)
		w.send(password + "\r")
	}
	w.has("允许 agent 以 root 身份运行这条命令吗？")
	t.Log(w.compact())
	time.Sleep(promptDelay + 200*time.Millisecond)
	w.send("\x1b[B")
	w.send("\r")
	next("root-is-0")
	w.has("tools-completed")
}
