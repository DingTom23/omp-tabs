package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
)

type testWindow struct {
	t         *testing.T
	p         pty.Pty
	vt        *cvt.SafeEmulator
	stopChild func()
	done      chan error
	exited    chan struct{}
}

func (w *testWindow) view() string { return ansi.Strip(w.vt.Render()) }
func (w *testWindow) send(s string) {
	w.t.Helper()
	if _, e := w.p.Write([]byte(s)); e != nil {
		w.t.Fatal(e)
	}
}
func (w *testWindow) wait(label string, check func(string) bool) {
	w.t.Helper()
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); {
		if check(w.view()) {
			return
		}
		select {
		case e := <-w.done:
			time.Sleep(200 * time.Millisecond)
			w.t.Fatalf("unexpected exit %s %v\n%s", label, e, w.compact())
		case <-time.After(60 * time.Millisecond):
		}
	}
	w.t.Fatalf("waiting for %s\n%s", label, w.compact())
}
func (w *testWindow) has(s string) {
	w.t.Helper()
	w.wait(s, func(v string) bool { return strings.Contains(v, s) })
}
func (w *testWindow) compact() string {
	var lines []string
	for _, line := range strings.Split(w.view(), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " "))
		}
	}
	return strings.Join(lines, "\n")
}
func (w *testWindow) click(x, y int) { w.send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x, y, x, y)) }
func (w *testWindow) stop() {
	if w.stopChild == nil {
		return
	}
	// Model a window being torn down with no last chance to save the tab set.
	w.stopChild()
	w.stopChild = nil
	w.p.Close()
	w.vt.Close()
	if w.exited != nil {
		select {
		case <-w.exited:
		case <-time.After(10 * time.Second):
		}
		time.Sleep(150 * time.Millisecond)
		return
	}
	time.Sleep(650 * time.Millisecond)
}

// testProject is a private home whose OMP talks only to a local model fixture.
type testProject struct {
	t                                *testing.T
	bin, home, cwd, agent, localData string
}

func newTestProject(t *testing.T, name, server string) *testProject {
	t.Helper()
	home := t.TempDir()
	p := &testProject{t: t, bin: os.Getenv("OMP_TABS_TEST_EXE"), home: home, cwd: filepath.Join(home, name),
		agent: filepath.Join(home, ".omp", "agent"), localData: filepath.Join(home, "local")}
	for _, d := range []string{p.agent, p.cwd, p.localData, filepath.Join(home, "roaming")} {
		if e := os.MkdirAll(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	settings := "setupVersion: 3\ncomposer:\n  predictions: false\nupdate:\n  auto: false\nmodels:\n  offline: true\n  noJudge: true\n  noSpotlight: true\nmodelRoles:\n  default: local-fixture/probe\npersonality: none\nretry:\n  enabled: false\n"
	models := fmt.Sprintf("{\"providers\":{\"local-fixture\":{\"api\":\"openai-completions\",\"baseUrl\":%q,\"apiKey\":\"dummy\",\"models\":[{\"id\":\"probe\",\"name\":\"Local Probe\",\"contextWindow\":200000,\"maxTokens\":4096,\"input\":[\"text\"]}]}}}", server+"/v1")
	for file, data := range map[string]string{"config.yml": settings, "models.yml": models, "last-changelog-version": "19.8.6"} {
		if e := os.WriteFile(filepath.Join(p.agent, file), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return p
}

func (p *testProject) start(width, height int) *testWindow {
	t := p.t
	t.Helper()
	pt, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	if err = pt.Resize(width, height); err != nil {
		t.Fatal(err)
	}
	cmd := pt.Command(p.bin)
	cmd.Dir = p.cwd
	for _, k := range strings.Fields("SYSTEMROOT WINDIR SYSTEMDRIVE PROGRAMFILES PROGRAMDATA COMSPEC PATH PATHEXT USERNAME TEMP TMP NUMBER_OF_PROCESSORS PROCESSOR_ARCHITECTURE") {
		cmd.Env = append(cmd.Env, k+"="+os.Getenv(k))
	}
	cmd.Env = append(cmd.Env, "LANG=en_US.UTF-8", "XDG_STATE_HOME="+p.localData,
		"OMP_TABS_LANG=zh", "OMP_TABS_RECORD_TEST=1", "OMP_TABS_SOUND=off",
		"USERPROFILE="+p.home, "HOME="+p.home, "LOCALAPPDATA="+p.localData, "APPDATA="+filepath.Join(p.home, "roaming"),
		"PI_CODING_AGENT_DIR="+p.agent, "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1",
		"NO_PROXY=127.0.0.1,localhost", "OMP_OFFLINE=1", "TERM=xterm-256color", "COLORTERM=truecolor")
	if exe := os.Getenv("OMP_TABS_TEST_OMP"); exe != "" {
		cmd.Env = append(cmd.Env, "OMP_TABS_OMP="+exe)
	}
	screen := cvt.NewSafeEmulator(width, height)
	if os.Getenv("OMP_TABS_TEST_PLAIN") == "" {
		// Answer like a terminal with the kitty keyboard protocol.
		screen.RegisterCsiHandler(ansi.Command('?', 0, 'u'), func(ansi.Params) bool {
			screen.Emulator.SendText("\x1b[?0u")
			return true
		})
	}
	w := &testWindow{t: t, p: pt, vt: screen, done: make(chan error, 1), exited: make(chan struct{})}
	t.Cleanup(w.stop)
	w.stopChild = startTestWindow(t, cmd)
	go func() {
		w.done <- cmd.Wait()
		close(w.exited)
	}()
	go io.Copy(screen, pt)
	go io.Copy(pt, screen)
	w.has("Local Probe")
	time.Sleep(300 * time.Millisecond)
	return w
}

func fixtureReply(w http.ResponseWriter, reply string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", reply)
}

func TestReopenProject(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		var reply string
		for _, m := range req.Messages {
			if m["role"] != "user" {
				continue
			}
			for _, k := range []string{"alpha", "beta", "gamma"} {
				if strings.Contains(fmt.Sprint(m["content"]), k+"-request") {
					reply = k + "-completed"
				}
			}
		}
		if reply == "" {
			http.Error(w, "unknown", 400)
			return
		}
		requests.Add(1)
		fixtureReply(w, reply)
	}))
	defer server.Close()
	project := newTestProject(t, "演示 project", server.URL)
	t.Setenv("LOCALAPPDATA", project.localData)
	t.Setenv("XDG_STATE_HOME", project.localData)
	t.Setenv("PI_CODING_AGENT_DIR", project.agent)
	t.Setenv("PI_PROFILE", "")
	t.Setenv("OMP_PROFILE", "")
	dir, _ := workspaceDir(project.cwd)
	stateFile := filepath.Join(dir, "window-1.json")
	start := func() *testWindow { t.Helper(); return project.start(121, 29) }
	w := start()
	w.send("alpha-request\r")
	clock := regexp.MustCompile(`(?m)alpha-completed[ \t]*\r?\n(?:.*│)?[ \t]+((?:\d{4}年)?(?:\d+月\d+日 )?\d\d:\d\d)[ \t]*\r?$`)
	w.wait("completion time below live reply", clock.MatchString)
	w.has("▎ alpha-request")
	w.send("\x1bt")
	w.wait("second tab", func(v string) bool {
		return strings.Count(strings.Split(v, "\n")[0], "×") == 2 && strings.Contains(v, "Local Probe") && !strings.Contains(v, "alpha-completed")
	})
	w.send("beta-request\r")
	w.has("beta-completed")
	w.send("\x11")
	w.has("alpha-completed")
	w.send("\x1bb")
	w.wait("docked sidebar", func(v string) bool {
		return strings.Contains(v, "演示 project") && strings.Contains(v, "选择") && strings.Contains(v, "Alt+B")
	})
	time.Sleep(550 * time.Millisecond)
	before := loadCheckpoint(stateFile)
	if len(before.Tabs) != 2 || before.Active != before.Tabs[0] || !before.Sidebar {
		t.Fatal("before", before, w.compact())
	}
	t.Log("before stop", requests.Load(), w.compact())
	if !strings.Contains(w.view(), "beta-request") {
		t.Fatal("untitled tabs must be distinguishable", w.compact())
	}
	initialRequests := requests.Load()
	if initialRequests != 2 {
		t.Logf("Observed %d requests BEFORE closing, including model-side auxiliaries", initialRequests)
	}
	w.stop()
	w = start()
	w.wait("completion time after reopening", clock.MatchString)
	w.has("▎ alpha-request")
	w.has("演示 project")
	if !strings.Contains(strings.Split(w.view(), "\n")[0], "×") {
		t.Fatal(w.compact())
	}
	w.has("全部 2")
	w.has("已打开 2")
	w.click(5, 5)
	w.has("beta-completed")
	w.has("▎ beta-request")
	time.Sleep(400 * time.Millisecond)
	if requests.Load() != initialRequests {
		t.Fatal("restore sent an unexpected model prompt", requests.Load())
	}
	t.Log("reopened", w.compact())
	w.send("\x1bw")
	w.has("alpha-completed")
	w.has("历史会话")
	w.has("已打开 1")
	w.has("全部 2")
	w.click(15, 3)
	w.wait("open tabs only", func(v string) bool {
		return strings.Contains(v, "已打开 1") && !strings.Contains(v, "历史会话") && !strings.Contains(v, "beta-request")
	})
	w.click(4, 3)
	w.has("历史会话")
	w.click(5, 6)
	w.has("beta-completed")
	w.has("已打开 2")
	w.has("全部 2")
	w.send("/tabs\r")
	w.wait("command toggles sidebar", func(v string) bool { return !strings.Contains(v, "Ctrl+Q") && !loadCheckpoint(stateFile).Sidebar })
	if requests.Load() != initialRequests {
		t.Fatal("opening history replayed a turn")
	}
	w.stop()
}

func TestNativeKeys(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	project := newTestProject(t, "project", "http://127.0.0.1:9")
	settings := "keys:\n  sidebar: f2\n  recent: \"\"\n  colour: red\nforward:\n  title: on\n"
	if err := os.WriteFile(filepath.Join(project.agent, "omp-tabs.yml"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	w := project.start(100, 28)
	w.has("omp-tabs.yml: 第 4 行")
	// The composer shows each line of a draft on its own row. A sent message
	// gets a rail instead, and only one line would be left in the composer.
	w.send("first line" + shiftEnter)
	time.Sleep(200 * time.Millisecond)
	w.send("第二行" + ctrlJ)
	time.Sleep(200 * time.Millisecond)
	w.send("third line")
	draft := regexp.MustCompile(`╰─ first line *\n +第二行 *\n +third line *\n`)
	w.wait("three-line draft", func(v string) bool {
		return draft.MatchString(strings.ReplaceAll(v, "\r", "")+"\n") && !strings.Contains(v, "▎")
	})
	// F2 opens the sidebar. Alt+B is OMP's again and moves back one word.
	w.send("\x1bbXX")
	w.has("third XXline")
	w.send("\x1bOQ")
	w.wait("remapped sidebar", func(v string) bool { return strings.Contains(v, "全部") && strings.Contains(v, "[F2]") })
}

func TestDoubleEscRewind(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		reply := ""
		for _, m := range req.Messages {
			if text := fmt.Sprint(m["content"]); m["role"] != "user" {
				continue
			} else if strings.Contains(text, "second-request") {
				reply = "second-completed"
			} else if strings.Contains(text, "first-request") {
				for i := 1; i <= 45; i++ {
					reply += fmt.Sprintf("Line %02d of a long reply.\n\n", i)
				}
				reply += "first-completed"
			}
		}
		fixtureReply(w, reply)
	}))
	defer server.Close()
	w := newTestProject(t, "project", server.URL).start(100, 28)
	w.send("first-request\r")
	w.has("first-completed")
	w.send("second-request\r")
	w.has("second-completed")

	// The status line can show the test directory, TestDoubleEscRewind123/…
	// Match the picker's title as a separate word on both open and close.
	rewindOpen := regexp.MustCompile(`\bRewind\b`).MatchString
	atBottom := func(v string) bool {
		return !rewindOpen(v) && strings.Contains(v, "second-completed")
	}
	scrollUp := func() {
		t.Helper()
		// OMP writes a finished turn to scrollback a few seconds later.
		// Until then there is nothing for PgUp to show.
		for until := time.Now().Add(15 * time.Second); time.Now().Before(until); {
			w.send("\x1b[5~")
			time.Sleep(250 * time.Millisecond)
			if v := w.view(); strings.Contains(v, "Line ") && !strings.Contains(v, "second-completed") {
				return
			}
		}
		t.Fatalf("could not scroll up\n%s", w.compact())
	}
	// OMP pairs presses within 500 ms and ignores Esc for as long after
	// opening Rewind.
	const settle = 700 * time.Millisecond

	scrollUp()
	w.send("\x1b")
	w.wait("one Esc returns to the bottom", atBottom)
	time.Sleep(settle)
	if !atBottom(w.view()) {
		t.Fatalf("one Esc opened Rewind\n%s", w.compact())
	}
	for _, scrolled := range []bool{false, true} {
		for _, gap := range []time.Duration{0, 30 * time.Millisecond, 180 * time.Millisecond} {
			t.Logf("scrolled=%v gap=%v", scrolled, gap)
			if scrolled {
				scrollUp()
			}
			w.send("\x1b")
			time.Sleep(gap)
			w.send("\x1b")
			w.wait("Rewind opened", rewindOpen)
			time.Sleep(settle)
			w.send("\x1b")
			w.wait("Rewind canceled", atBottom)
			time.Sleep(settle)
		}
	}
	scrollUp()
	w.send("\x1b")
	time.Sleep(100 * time.Millisecond)
	w.send("\x1b")
	w.wait("Rewind opened", rewindOpen)
	w.send("\x1b[A")
	time.Sleep(150 * time.Millisecond)
	w.send("\r")
	w.wait("second request back in the composer", func(v string) bool {
		return !rewindOpen(v) && !strings.Contains(v, "second-completed") && strings.Contains(v, "second-request")
	})
}

// A role from the sidebar's library opens a tab whose requests carry the
// role, and a prompt from it lands in the composer as its template.
func TestRoleAndPromptLibrary(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	var roleSeen, promptSeen, plainRole, roleOverride, plainOverride atomic.Bool
	// The override swaps a sentence of OMP's own prompt and adds a section.
	overridden := func(system string) bool {
		return strings.Contains(system, "OVERRIDE-MARKER") && strings.Contains(system, "ADDED-SECTION-MARKER") &&
			!strings.Contains(system, "NEVER run checks just to confirm")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		system, user := "", ""
		for _, m := range req.Messages {
			switch m["role"] {
			case "system", "developer":
				system += fmt.Sprint(m["content"])
			case "user":
				user = fmt.Sprint(m["content"])
			}
		}
		reply := ""
		switch {
		case strings.Contains(user, "role-request"):
			roleSeen.Store(strings.Contains(system, "ROLE-MARKER"))
			roleOverride.Store(overridden(system))
			reply = "role-completed"
		case strings.Contains(user, "PROMPT-MARKER typed-args"):
			promptSeen.Store(true)
			reply = "prompt-completed"
		case strings.Contains(user, "plain-request"):
			plainRole.Store(strings.Contains(system, "ROLE-MARKER"))
			plainOverride.Store(overridden(system))
			reply = "plain-completed"
		default:
			http.Error(w, "unknown", 400)
			return
		}
		fixtureReply(w, reply)
	}))
	defer server.Close()
	project := newTestProject(t, "library", server.URL)
	for file, data := range map[string]string{
		filepath.Join(project.agent, "roles", "审查", "reviewer.md"):     "---\nname: reviewer\ndescription: finds defects\nmodel: local-fixture/probe\n---\nROLE-MARKER: report only real defects.\n",
		filepath.Join(project.agent, "prompts", "审查", "check.md"):      "---\ndescription: check a change\n---\nPROMPT-MARKER $ARGUMENTS\n",
		filepath.Join(project.cwd, ".omp", "prompts", "local-note.md"): "Project note $ARGUMENTS\n",
		filepath.Join(project.agent, "system-overrides", "mine.md"):    "```replace\nUser-reported errors, failures, observations are fact, NEVER run checks just to confirm.\n```\n```with\nOVERRIDE-MARKER\n```\n# 我的规则\nADDED-SECTION-MARKER\n",
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LOCALAPPDATA", project.localData)
	t.Setenv("XDG_STATE_HOME", project.localData)
	t.Setenv("PI_CODING_AGENT_DIR", project.agent)
	w := project.start(121, 29)
	w.send("\x1bb")
	w.has("提示词")
	w.send("\x1b[C\x1b[C")
	w.wait("library", func(v string) bool {
		return strings.Contains(v, "审查") && strings.Contains(v, "◆ reviewer") && strings.Contains(v, "/ check") && strings.Contains(v, "local-note")
	})
	// The first row is the 审查 heading: down to the role, then open it.
	w.send("\x1b[B\r")
	w.wait("role tab", func(v string) bool {
		return strings.Count(strings.Split(v, "\n")[0], "×") == 2 && strings.Contains(v, "Local Probe")
	})
	w.send("role-request\r")
	w.has("role-completed")
	if !roleSeen.Load() || !roleOverride.Load() {
		t.Fatal("the role tab's request had no role or override", roleSeen.Load(), roleOverride.Load(), w.compact())
	}
	// The sidebar names the role of its tab.
	closed := func(v string) bool { return !strings.Contains(v, "提示词") }
	// The console host can take a second Alt+B right after the first as
	// part of it, as the other tests leave it time to settle.
	toggle := func() { w.send("\x1bb"); time.Sleep(500 * time.Millisecond) }
	toggle()
	w.wait("sidebar closed", closed)
	toggle()
	w.has("提示词")
	w.send("\x1b[D\x1b[D")
	w.has("reviewer ·")
	// A prompt goes into the composer ahead of the typed text.
	toggle()
	w.wait("sidebar closed", closed)
	w.send("typed-args")
	w.has("typed-args")
	toggle()
	w.has("提示词")
	w.send("\x1b[C\x1b[C")
	w.has("/ check")
	w.send("\x1b[B\x1b[B\r")
	w.has("check typed-args")
	w.send("\r")
	w.has("prompt-completed")
	if !promptSeen.Load() {
		t.Fatal("the prompt template did not expand", w.compact())
	}
	// Another tab has no role.
	w.send("\x1bt")
	w.wait("third tab", func(v string) bool {
		return strings.Count(strings.Split(v, "\n")[0], "×") == 3 && strings.Contains(v, "Local Probe")
	})
	time.Sleep(300 * time.Millisecond)
	w.send("plain-request\r")
	w.has("plain-completed")
	if plainRole.Load() || !plainOverride.Load() {
		t.Fatal("a plain tab carried the role or missed the override", plainRole.Load(), plainOverride.Load())
	}
	w.stop()
}

// The newest commands open by themselves and move while they run. The next
// words turn them into one line, which a click opens again.
func TestLiveLook(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	proceed := make(chan struct{})
	finish := sync.OnceFunc(func() { close(proceed) }) // OMP may ask more than once
	written := make(chan struct{})
	write := sync.OnceFunc(func() { close(written) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		replies := 0
		for _, m := range req.Messages {
			if m["role"] == "assistant" {
				replies++
			}
		}
		if replies > 0 {
			select {
			case <-proceed:
			case <-r.Context().Done():
				return
			}
			fixtureReply(w, "All done here.")
			return
		}
		chunk := func(delta map[string]any, reason any) {
			data, _ := json.Marshal(map[string]any{"id": "x", "model": "probe", "object": "chat.completion.chunk",
				"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}})
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunk(map[string]any{"role": "assistant", "content": "Look around first."}, nil)
		for i, c := range [][2]string{{"echo QUICK-OUT", "Quick step"}, {"for i in 1 2 3 4 5; do echo step-$i; sleep 0.5; done", "Slow step"}} {
			args, _ := json.Marshal(map[string]string{"command": c[0], "i": c[1]})
			// The model takes a while to write the last few characters.
			head, tail := string(args[:len(args)-2]), string(args[len(args)-2:])
			chunk(map[string]any{"tool_calls": []any{map[string]any{"index": i, "id": fmt.Sprint("call_", i), "type": "function",
				"function": map[string]any{"name": "bash", "arguments": head}}}}, nil)
			w.(http.Flusher).Flush()
			select {
			case <-written:
			case <-r.Context().Done():
				return
			}
			chunk(map[string]any{"tool_calls": []any{map[string]any{"index": i, "function": map[string]any{"arguments": tail}}}}, nil)
		}
		chunk(map[string]any{}, "tool_calls")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	defer finish()
	defer write()
	w := newTestProject(t, "project", server.URL).start(100, 32)
	w.send("look-request\r")
	w.has("● Look around first.")
	w.wait("the call being written", func(v string) bool {
		return strings.Contains(v, "● Quick") && strings.Contains(v, "echo QUICK-OUT") && !strings.Contains(v, "#1") && !strings.Contains(v, "• Bash")
	})
	t.Log("being written\n" + w.compact())
	write()
	w.has("● 正在运行 2 条命令")
	w.has("● Quick step  echo QUICK-OUT  #1.1 ▸")
	w.has("⎿ step-1")
	ink := map[string]bool{}
	w.wait("a breathing dot", func(string) bool {
		for _, line := range strings.Split(w.vt.Render(), "\n") {
			if before, _, ok := strings.Cut(line, "●"); ok && strings.Contains(ansi.Strip(line), "正在运行") {
				ink[before] = true
			}
		}
		return len(ink) >= 4
	})
	w.has("step-5")
	w.has("● 运行 2 条命令  #1 ▾")
	// Select the last child while the live group is still open.
	w.send("\x1b[18;3~")
	time.Sleep(150 * time.Millisecond)
	finish()
	w.has("● All done here.")
	w.wait("one quiet line", func(v string) bool {
		return strings.Contains(v, "\n▎ 运行 2 条命令  #1 ▸") && !strings.Contains(v, "step-5")
	})
	w.send("\x0f")
	w.has("Slow step")
	w.has("#1 ▾")
	detail11 := regexp.MustCompile(`(?m)╰\s+[^\n]*复制\s+[^\n]*#1\.1(?:\s|$)`)
	w.send("\x1b[19;3~\x0f")
	w.wait("detail #1.1 open", detail11.MatchString)
	w.send("\x1b[111;6u")
	w.wait("forced native tools", func(v string) bool { return !strings.Contains(v, "#1.1") && strings.Contains(v, "QUICK-OUT") })
	w.send("\x0f")
	w.wait("detail #1.1 restored", detail11.MatchString)
	w.send("\x1bfQuick step")
	w.has("Ctrl+O")
	w.send("\x0f")
	w.has("#1.1 ▸")
	w.send("\x1b[27u\x0f")
	w.wait("detail #1.1 reopened", detail11.MatchString)
}

func TestPromptInspector(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fixtureReply(w, "inspect-complete") }))
	defer server.Close()
	project := newTestProject(t, "inspector", server.URL)
	dir := filepath.Join(project.cwd, ".omp", "system-overrides")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "review.md")
	put := func(s string) {
		if err := os.WriteFile(file, []byte("# Audit policy\n"+s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("ORIGINAL-INSTRUCTIONS")
	w := project.start(115, 30)
	w.send("/prompt inspect\r")
	w.has("提示词检查器")
	w.has("review.md")
	w.send("\x1b[C")
	w.has("ORIGINAL-INSTRUCTIONS")
	w.send("\x1b")
	w.wait("closed", func(v string) bool { return !strings.Contains(v, "提示词检查器") })
	w.send("hello audit\r")
	w.has("inspect-complete")
	put("CHANGED-INSTRUCTIONS")
	w.send("/prompt diff\r")
	w.has("上一轮")
	w.has("ORIGINAL-INSTRUCTIONS")
	w.send("\x1b")
	w.wait("closed", func(v string) bool { return !strings.Contains(v, "提示词检查器") })
	w.send("/prompt preview\r")
	w.has("预览")
	w.send("\x1b[C")
	w.has("CHANGED-INSTRUCTIONS")
}

func TestWatchSession(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	var turns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		last := ""
		for _, m := range req.Messages {
			if m["role"] == "user" {
				last = fmt.Sprint(m["content"])
			}
		}
		switch {
		case strings.Contains(last, "watch-next"):
			turns.Add(1)
			fixtureReply(w, "watch-answer-2")
		case strings.Contains(last, "watch-source"):
			turns.Add(1)
			fixtureReply(w, "watch-answer-1")
		default:
			http.Error(w, "unknown", 400)
		}
	}))
	defer server.Close()
	p := newTestProject(t, "watch", server.URL)
	t.Setenv("LOCALAPPDATA", p.localData)
	t.Setenv("XDG_STATE_HOME", p.localData)
	t.Setenv("PI_CODING_AGENT_DIR", p.agent)
	t.Setenv("PI_PROFILE", "")
	t.Setenv("OMP_PROFILE", "")
	dir, _ := workspaceDir(p.cwd)
	source, viewer := filepath.Join(dir, "window-1.json"), filepath.Join(dir, "window-2.json")
	a := p.start(120, 30)
	a.send("watch-source\r")
	a.has("watch-answer-1")
	id := loadCheckpoint(source).Active
	b := p.start(120, 30)
	own := loadCheckpoint(viewer).Active
	if own == id || id == "" || own == "" {
		t.Fatal("expected two different sessions", own, id)
	}
	b.send("\x1bb")
	b.has("历史会话")
	b.has("只读 1·1")
	b.click(5, 6)
	b.has("只读   窗口 1")
	b.has("watch-answer-1")
	b.send("xyz\r")
	a.send("watch-next\r")
	a.has("watch-answer-2")
	b.has("watch-answer-2")
	if s := loadCheckpoint(viewer); s.Active != own || len(s.Tabs) != 1 || turns.Load() != 2 {
		t.Fatal("view activated a writer", s, turns.Load())
	}
	t.Log("viewer", b.compact())
	a.send("\x1bt")
	a.wait("another source tab", func(v string) bool {
		return loadCheckpoint(source).Active != id && strings.Contains(v, "Local Probe") && !strings.Contains(v, "watch-answer-2")
	})
	b.send("o")
	a.has("watch-answer-2")
	b.wait("closed viewer", func(v string) bool { return !strings.Contains(v, "F  分叉") })
	b.send("/resume " + id + "\r")
	b.has("F  分叉")
	if loadCheckpoint(viewer).Active != own {
		t.Fatal("resume took the live session")
	}
	b.send("f")
	b.has("分叉已保存的会话")
	b.send("\r")
	b.wait("fork in separate tab", func(v string) bool {
		s := loadCheckpoint(viewer)
		return len(s.Tabs) == 2 && s.Active != id && s.Active != own && strings.Contains(v, "watch-answer-2") && strings.Contains(v, "Local Probe")
	})
	b.send("/resume " + id + "\r")
	b.has("F  分叉")
	a.stop()
	b.has("接管")
	b.send("\r")
	b.wait("take over", func(v string) bool {
		return loadCheckpoint(viewer).Active == id && !strings.Contains(v, "接管") && strings.Contains(v, "watch-answer-2")
	})
	if turns.Load() != 2 {
		t.Fatal("opening a saved session replayed a turn")
	}
}
