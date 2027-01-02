package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
)

// The optional 'go test -c' launcher records cue names in the isolated test
// home, so integration tests never have to ring the user's speakers.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--fixture-mcp" {
		serveFixtureMCP()
		return
	}
	// The launcher starts tabs with --session-id=<uuid>. A test binary used
	// as a stand-in OMP process would otherwise print its usage and exit
	// immediately, so roster/ownership assertions would race a dead child.
	if ompStubArgs(os.Args[1:]) {
		ompStubMain()
		return
	}
	if os.Getenv("OMP_TABS_RECORD_TEST") == "1" {
		if len(os.Args) > 1 && (os.Args[1] == "tool-catalog" || os.Args[1] == "shell-mcp") {
			main()
			return
		}
		writeSelectedText = func(s string) error {
			return os.WriteFile(filepath.Join(os.Getenv("USERPROFILE"), "selection.txt"), []byte(s), 0600)
		}
		playSoundFile = func(p string) bool {
			f, err := os.OpenFile(filepath.Join(os.Getenv("USERPROFILE"), "cues.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				return false
			}
			defer f.Close()
			_, err = fmt.Fprintln(f, filepath.Base(p))
			return err == nil
		}
		if e := run(); e != nil {
			fmt.Println(e)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// Minimal local stdio MCP server for exercising OMP's real tool bridge.
func serveFixtureMCP() {
	input, output := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var req struct {
			ID     json.RawMessage
			Method string
			Params map[string]any
		}
		if input.Decode(&req) != nil {
			return
		}
		if len(req.ID) == 0 {
			continue
		}
		result := map[string]any{}
		switch req.Method {
		case "initialize":
			result["protocolVersion"] = req.Params["protocolVersion"]
			result["capabilities"] = map[string]any{"tools": map[string]any{}}
			result["serverInfo"] = map[string]string{"name": "fixture", "version": "1"}
		case "tools/list":
			result["tools"] = []any{map[string]any{"name": "inspect_item", "description": "Show a local fixture",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]string{"type": "string"}, "limit": map[string]string{"type": "integer"}, "flags": map[string]string{"type": "object"}}}}}
		case "tools/call":
			result["content"] = []any{map[string]string{"type": "text", "text": "MCP-FIXTURE-RESULT"}}
		}
		if output.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			return
		}
	}
}

// Drive the actual release of OMP using an isolated home, a loopback-only
// completion server and two nested ConPTYs (outer terminal and each child).
func TestProjectTabs(t *testing.T) {
	bin := os.Getenv("OMP_TABS_TEST_EXE")
	if bin == "" {
		t.Skip("set OMP_TABS_TEST_EXE to an isolated deployment next to omp.exe")
	}
	base := t.TempDir()
	cwd := filepath.Join(base, "项目 with space")
	dir := filepath.Join(base, ".omp", "agent")
	tmp := filepath.Join(base, "tmp")
	for _, d := range []string{cwd, dir, tmp, filepath.Join(base, "local"), filepath.Join(base, "roaming")} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var requests atomic.Int32
	folds := os.Getenv("OMP_TABS_TEST_FOLDS") == "1"
	if folds {
		// OMP's shell reports file effects for the destination worktree.
		if data, err := exec.Command("git", "init", "--quiet", cwd).CombinedOutput(); err != nil {
			t.Fatal(err, string(data))
		}
	}
	trace := os.Getenv("OMP_TABS_TEST_CHIMES") == "1"
	gate := make(chan struct{})
	dockStream := make(chan struct{}, 2)
	stream := make(chan int, 4)
	var release sync.Once
	unlock := func() { release.Do(func() { close(gate) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte("fold-call-demo")) {
			var req struct{ Tools []json.RawMessage }
			_ = json.Unmarshal(body, &req)
			if len(req.Tools) == 0 {
				http.Error(w, "no auxiliary model", 400)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if bytes.Contains(body, []byte("scroll-anchor-request")) {
				var filler strings.Builder
				for i := range 44 {
					fmt.Fprintf(&filler, "Following paragraph %02d\n\n", i)
				}
				filler.WriteString("End of scroll fixture.")
				fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-scroll\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", filler.String())
				return
			}
			more := bytes.Contains(body, []byte("mixed-detail-request"))
			fileView := bytes.Contains(body, []byte("file-detail-request"))
			overwrite := bytes.Contains(body, []byte("overwrite-detail-request"))
			mcp := bytes.Contains(body, []byte("mcp-detail-request"))
			timeline := bytes.Contains(body, []byte("timeline-request"))
			notices := bytes.Contains(body, []byte("notice-card-request"))
			finalCall := "call_fe"
			switch {
			case notices:
				finalCall = "call_bad_todo"
			case timeline:
				finalCall = "call_later"
			case mcp:
				finalCall = "call_fixture"
			case overwrite:
				finalCall = "call_rewrite"
			case fileView:
				finalCall = "call_change"
			case more:
				finalCall = "call_solo"
			}
			if bytes.Contains(body, []byte(finalCall)) {
				fmt.Fprint(w, "data: {\"id\":\"chatcmpl-test\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Group test finished.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				return
			}
			call := func(index int, name, id string, args any) {
				arg, _ := json.Marshal(args)
				fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":%d,\"id\":%q,\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%q}}]},\"finish_reason\":null}]}\n\n", index, id, name, string(arg))
			}
			if notices && !bytes.Contains(body, []byte("call_rule_trigger")) {
				call(0, "write", "call_rule_trigger", map[string]string{"path": "sample.ts", "content": "function double(x: number) { return x * 2; }\n"})
			} else if notices {
				call(0, "todo", "call_bad_todo", map[string]string{"op": "done", "task": "MISSING-TODO-412"})
			} else if timeline && !bytes.Contains(body, []byte("call_redirect")) {
				call(0, "bash", "call_redirect", map[string]string{"command": "echo TIMELINE-CONTENT > timeline.txt"})
			} else if timeline {
				call(0, "bash", "call_later", map[string]string{"command": "echo AFTER-FILE"})
			} else if mcp {
				call(0, "mcp__fixture_inspect_item", "call_fixture", map[string]any{"query": "sample-query", "limit": 0, "flags": map[string]bool{"archived": false}})
			} else if overwrite {
				call(0, "write", "call_rewrite", map[string]string{"path": "notes.txt", "content": "after-overwrite\nsecond-line-from-file\n"})
			} else if fileView && !bytes.Contains(body, []byte("call_readback")) {
				call(0, "read", "call_readback", map[string]string{"path": "notes.txt"})
			} else if fileView {
				call(0, "edit", "call_change", map[string]string{"input": "@@:open notes.txt\n@@:find\nfirst-line-from-file\n@@:rep\nnew-line-from-edit\n" + strings.Repeat("追加行\n", 22)})
			} else if more && !bytes.Contains(body, []byte("call_file")) {
				call(0, "write", "call_file", map[string]string{"path": "notes.txt", "content": "first-line-from-file\nsecond-line-from-file\n"})
				call(1, "bash", "call_next", map[string]string{"command": "echo MIXED"})
			} else if more {
				fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"One last command.\"},\"finish_reason\":null}]}\n\n")
				call(0, "bash", "call_solo", map[string]string{"i": "Single check", "command": "echo SOLO; echo ===; echo DONE"})
			} else if !bytes.Contains(body, []byte("call_fa")) {
				call(0, "read", "call_fa", map[string]string{"path": "apple.txt"})
				call(1, "read", "call_fb", map[string]string{"path": "berry.txt"})
			} else if !bytes.Contains(body, []byte("call_fc")) {
				call(0, "bash", "call_fc", map[string]string{"command": "echo SOUND-PROBE"})
			} else {
				// Hold a tool result on screen across an inline replay, then
				// switch to the thinking pulse without changing the transcript.
				<-dockStream
				fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"Example\"},\"finish_reason\":null}]}\n\n")
				w.(http.Flusher).Flush()
				<-dockStream
				fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Next command pair.\"},\"finish_reason\":null}]}\n\n")
				call(0, "bash", "call_fd", map[string]string{"command": "echo SECOND-PROBE"})
				call(1, "bash", "call_fe", map[string]string{"command": "exit 1"})
			}
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		if bytes.Contains(body, []byte("failure-test-103")) && !bytes.Contains(body, []byte("question-test-120")) {
			time.Sleep(5300 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			fmt.Fprint(w, "{\"error\":{\"type\":\"invalid_request_error\",\"message\":\"Simulated failure\"}}")
			return
		}
		if bytes.Contains(body, []byte("question-test-120")) && !bytes.Contains(body, []byte("call_local")) {
			w.Header().Set("Content-Type", "text/event-stream")
			args, _ := json.Marshal(map[string]string{"html": "<form><label>Choose the label<input name='label' required></label></form>"})
			fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_local\",\"type\":\"function\",\"function\":{\"name\":\"ask\",\"arguments\":%q}}]},\"finish_reason\":null}]}\n\n", string(args))
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		if bytes.Contains(body, []byte("prefill-messages")) && !bytes.Contains(body, []byte("tab-one-123")) {
			w.Header().Set("Content-Type", "text/event-stream")
			for i := 1; i <= 84; i += 4 {
				var history strings.Builder
				for j := i; j < i+4; j++ {
					fmt.Fprintf(&history, "History line %02d\n\n", j)
				}
				fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-setup\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", history.String())
				w.(http.Flusher).Flush()
				time.Sleep(110 * time.Millisecond)
			}
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-setup\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		if !bytes.Contains(body, []byte("tab-one-123")) && !bytes.Contains(body, []byte("tab-two-456")) {
			http.Error(w, "not a test question", 400)
			return
		}
		first := bytes.Contains(body, []byte("tab-one-123"))
		if first {
			var req struct{ Tools []json.RawMessage }
			_ = json.Unmarshal(body, &req)
			if len(req.Tools) == 0 {
				http.Error(w, "no auxiliary model", 400)
				return
			}
			requests.Add(1)
			select {
			case <-stream:
			case <-gate:
				return
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"HIDDEN-SYNTHETIC-TEST\"},\"finish_reason\":null}]}\n\n")
		w.(http.Flusher).Flush()
		reply := "Tab two received."
		if first {
		live:
			for {
				select {
				case <-gate:
					break live
				case n := <-stream:
					fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":%q},\"finish_reason\":null}]}\n\n", " Sample start: "+strings.Repeat(" sample", n)+".\n")
					w.(http.Flusher).Flush()
					time.Sleep(140 * time.Millisecond)
				case <-r.Context().Done():
					return
				case <-time.After(25 * time.Second):
					break live
				}
			}
			reply = "Background job finished."
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"HIDDEN-MARKER-142\"},\"finish_reason\":null}]}\n\n")
		fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", reply)
		fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":6,\"completion_tokens\":5,\"total_tokens\":11}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	defer unlock()
	defer close(dockStream)
	config := "setupVersion: 3\ncomposer:\n  shape: box\nupdate:\n  auto: false\nmodelRoles:\n  default: local-fixture/probe\nmodels:\n  offline: true\n  noJudge: true\n  noSpotlight: true\nretry:\n  enabled: false\n"
	models, _ := json.Marshal(map[string]any{"providers": map[string]any{"local-fixture": map[string]any{"api": "openai-completions", "apiKey": "test-dummy", "baseUrl": server.URL + "/v1", "models": []any{map[string]any{"name": "Local Probe", "id": "probe", "input": []string{"text"}, "contextWindow": 200000, "maxTokens": 4096}, map[string]any{"name": "Other Choice", "id": "other-choice", "input": []string{"text"}, "contextWindow": 200000, "maxTokens": 4096}}}}})
	config += "hideThinkingBlock: true\nthinkingProgressUpdates: true\npersonality: none\nedit:\n  mode: sloppy\n"
	if folds {
		fixture, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		mcp, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"fixture": map[string]any{"command": fixture, "args": []string{"--fixture-mcp"}}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "mcp.json"), mcp, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for file, data := range map[string]string{"config.yml": config, "models.yml": string(models), "last-changelog-version": "19.8.6", "omp-tabs.yml": "keys:\n  switcher: \"\"\n"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "extensions"), 0700); err != nil {
		t.Fatal(err)
	}
	history, err := os.ReadFile(filepath.Join("testdata", "history.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "extensions", "history.ts"), history, 0600); err != nil {
		t.Fatal(err)
	}
	pt, e := pty.New()
	if e != nil {
		t.Fatal(e)
	}
	defer pt.Close()
	w, h := 112, 29
	if folds {
		h = 38 // opening two paged details takes the dock to the bottom
	}
	if e = pt.Resize(w, h); e != nil {
		t.Fatal(e)
	}
	cmd := pt.Command(bin)
	if override := os.Getenv("OMP_TABS_TEST_OMP"); override != "" {
		cmd.Env = append(cmd.Env, "OMP_TABS_OMP="+override)
	}
	if trace {
		cmd.Env = append(cmd.Env, "OMP_TABS_RECORD_TEST=1")
	} else {
		cmd.Env = append(cmd.Env, "OMP_TABS_SOUND=off")
	}
	cmd.Dir = cwd
	// Keep OMP's private temporary files separate from the fixture worktree.
	// The shell intentionally does not report writes under its own temp root.
	cmd.Env = append(cmd.Env, "TEMP="+tmp, "TMP="+tmp)
	for _, k := range strings.Fields("SYSTEMROOT WINDIR SYSTEMDRIVE PROGRAMFILES PROGRAMDATA COMSPEC PATH PATHEXT USERNAME NUMBER_OF_PROCESSORS PROCESSOR_ARCHITECTURE") {
		cmd.Env = append(cmd.Env, k+"="+os.Getenv(k))
	}
	cmd.Env = append(cmd.Env, "OMP_TABS_LANG=zh", "USERPROFILE="+base, "HOME="+base, "LOCALAPPDATA="+filepath.Join(base, "local"), "APPDATA="+filepath.Join(base, "roaming"), "PI_CODING_AGENT_DIR="+dir, "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost", "OMP_OFFLINE=1", "TERM=xterm-256color")
	// Keep the OMP worker daemon in this test's lifetime so it releases
	// the native addon in t.TempDir even when a case fails.
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { windows.CloseHandle(job); time.Sleep(450 * time.Millisecond) }()
	var lim windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	lim.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&lim)), uint32(unsafe.Sizeof(lim))); e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	proc, e := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(proc)
	if e = windows.AssignProcessToJobObject(job, proc); e != nil {
		cmd.Process.Kill()
		t.Fatal(e)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	screen := cvt.NewSafeEmulator(w, h)
	defer screen.Close()
	go io.Copy(pt, screen)
	go io.Copy(screen, pt)
	send := func(s string) {
		t.Helper()
		if _, err := pt.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	// SafeEmulator embeds String from its unsynchronized inner emulator.
	// Render holds the read lock while ConPTY's output pump writes.
	view := func() string { return ansi.Strip(screen.Render()) }
	wait := func(s string, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatalf("timeout waiting for %s\n%s", s, view())
			}
			select {
			case err := <-ended:
				t.Fatalf("early exit waiting for %s: %v\n%s", s, err, view())
			case <-time.After(60 * time.Millisecond):
			}
		}
	}
	has := func(s string) { t.Helper(); wait(s, func() bool { return strings.Contains(view(), s) }) }
	header := func() string { return strings.Split(view(), "\n")[0] }
	click := func(x int) { send(fmt.Sprintf("\x1b[<0;%d;1M\x1b[<0;%d;1m", x, x)) }
	// Locate header controls from the rendered bar so adaptive widths do not
	// pin the test to fixed tab coordinates.
	clickClose := func(nth int) {
		t.Helper()
		h := header()
		start, seen := 0, 0
		for {
			i := strings.Index(h[start:], "×")
			if i < 0 {
				t.Fatalf("close button #%d missing in header %q", nth, h)
			}
			pos := start + i
			start = pos + len("×")
			// A close hint may itself contain "×" (for example "再点 × 关闭").
			// The real close segment is followed by spacing or the add button.
			after := h[start:]
			if !strings.HasPrefix(after, "  ") && !strings.HasPrefix(after, " +") {
				continue
			}
			seen++
			if seen == nth {
				click(ansi.StringWidth(h[:pos]) + 1)
				return
			}
		}
	}
	clickTab := func(n int) {
		t.Helper()
		h := header()
		needle := fmt.Sprintf(" %d ", n)
		start := 0
		for {
			i := strings.Index(h[start:], needle)
			if i < 0 {
				t.Fatalf("tab %d missing in header %q", n, h)
			}
			pos := start + i
			after := h[pos+len(needle):]
			for _, icon := range []string{"·", "◉", "!", "●", "○", "◌", "◆", "✉"} {
				if strings.HasPrefix(after, icon) {
					click(ansi.StringWidth(h[:pos]) + 2)
					return
				}
			}
			start = pos + len(needle)
		}
	}
	clickNewTab := func() {
		t.Helper()
		h := header()
		i := strings.LastIndex(h, " + ")
		if i < 0 {
			t.Fatalf("new-tab button missing in header %q", h)
		}
		click(ansi.StringWidth(h[:i+1]) + 1)
	}
	has("Local Probe")
	time.Sleep(300 * time.Millisecond)
	t.Log("initial", header())
	if !strings.Contains(header(), "×") {
		t.Fatal("missing close button\n" + view())
	}
	// Short sessions have no scrollback to fill, so the Prompt editor is
	// anchored to the viewport bottom (see dock.pinEditorToBottom).
	pinned := false
	for y, line := range strings.Split(view(), "\n") {
		if strings.Contains(line, "Local Probe") {
			t.Log("prompt row", y+1, "of", h)
			if y < h-4 || y >= h {
				t.Fatalf("composer not pinned to bottom: row %d of %d", y+1, h)
			}
			pinned = true
		}
	}
	if !pinned {
		t.Fatalf("composer row missing\n%s", view())
	}
	has("项目 with space")
	if folds {
		send("\x1bS")
		has("对话滚轮")
		send("\x1b[C")
		wait("saved wheel setting", func() bool {
			b, _ := os.ReadFile(filepath.Join(dir, "omp-tabs.yml"))
			return bytes.Contains(b, []byte("wheel: 4")) && strings.Contains(view(), "4 行")
		})
		t.Log("settings\n" + view())
		send("\x7f\x1bS")
		has("Local Probe")
		wait("restored default", func() bool {
			b, _ := os.ReadFile(filepath.Join(dir, "omp-tabs.yml"))
			return !bytes.Contains(b, []byte("wheel:"))
		})
		for _, file := range []string{"apple.txt", "berry.txt"} {
			body := "sample " + file
			if file == "apple.txt" {
				for i := 1; i <= 30; i++ {
					body += fmt.Sprintf("\nfruit line %02d", i)
				}
			}
			if err := os.WriteFile(filepath.Join(cwd, file), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		const prompt = "继续测试一下，保留 question 和中文。fold-call-demo"
		checkPrompt := func() {
			t.Helper()
			for i, line := range strings.Split(screen.Render(), "\n") {
				if !strings.Contains(ansi.Strip(line), prompt) {
					continue
				}
				t.Logf("sent prompt on row %d: %s", i, strings.TrimSpace(ansi.Strip(line)))
				if strings.TrimSpace(ansi.Strip(line)) != "▎ "+prompt {
					t.Fatalf("unexpected sent prompt style: %q", line)
				}
				if ansi.StringWidth(strings.TrimRight(line, " ")) > ansi.StringWidth(prompt)+3 {
					t.Fatalf("short prompt still fills the terminal: %q", line)
				}
				return
			}
			t.Fatal("missing prompt", view())
		}
		toggle := func(match string) {
			for i, line := range strings.Split(view(), "\n") {
				if strings.Contains(line, match) {
					send(fmt.Sprintf("\x1b[<0;8;%dM\x1b[<0;8;%dm", i+1, i+1))
					return
				}
			}
			t.Fatal("No group in transcript", view())
		}
		hasDetail := func(ref string) bool {
			re := regexp.MustCompile(`(?m)╰\s+[^\n]*复制\s+[^\n]*#` + regexp.QuoteMeta(ref) + `(?:\s|$)`)
			return re.MatchString(view())
		}
		send(prompt + "\r")
		// The newest group opens by itself.
		has("读取 2 个文件，运行 1 条命令  #1 ▾")
		has("berry.txt")
		toggle("apple.txt")
		wait("detail #1.1", func() bool { return hasDetail("1.1") })
		toggle("berry.txt")
		wait("detail #1.2", func() bool { return hasDetail("1.2") })
		toggle("#1 ▾")
		wait("collapsed tools", func() bool { return !strings.Contains(view(), "berry.txt") })
		rowOf := func(needle string) int {
			for y, line := range strings.Split(view(), "\n") {
				// OMP's randomized welcome tips can also contain ⎋.
				if needle == "⎋" && !strings.Contains(line, "tokens") {
					continue
				}
				if strings.Contains(line, needle) {
					return y
				}
			}
			return -1
		}
		wait("inline progress after collapse", func() bool {
			y := rowOf("#1 ▸")
			return y > 0 && rowOf("⎋") == y+2
		})
		meter, editor := rowOf("⎋"), rowOf("Local Probe")
		// Nothing lies below the live edge. Wheel ticks there leave the dock alone.
		send("\x1b[<65;15;20M\x1b[<65;15;20M")
		time.Sleep(300 * time.Millisecond)
		if rowOf("⎋") != meter || rowOf("Local Probe") != editor {
			t.Fatal("wheel moved the dock past the bottom\n" + view())
		}
		dockStream <- struct{}{}
		has("Thinking")
		wait("no jump into thinking", func() bool { return rowOf("Thinking") == meter && rowOf("Local Probe") == editor })
		t.Logf("inline dock held at %d and composer at %d", meter+1, editor+1)
		dockStream <- struct{}{}
		has("Group test finished.")
		h = 56 // leave space for full cards during Ctrl+O and reply timestamps on resume
		if err := pt.Resize(w, h); err != nil {
			t.Fatal(err)
		}
		screen.Resize(w, h)
		time.Sleep(500 * time.Millisecond)
		checkPrompt()
		t.Log("folded\n" + view())
		if strings.Contains(view(), "apple.txt") || strings.Contains(view(), "SOUND-PROBE") {
			t.Fatal("exposed details")
		}
		toggle("#1 ▸")
		has("apple.txt")
		has("berry.txt")
		has("SOUND-PROBE")
		// Reopening the group restores the two expanded read cards.
		wait("detail #1.1", func() bool { return hasDetail("1.1") })
		toggle("apple.txt")
		wait("collapse first read", func() bool { return !hasDetail("1.1") })
		toggle("berry.txt")
		wait("collapse second read", func() bool { return !hasDetail("1.2") })
		if trace {
			for i, line := range strings.Split(view(), "\n") {
				start, _, found := strings.Cut(line, "echo SOUND-PROBE")
				if !found {
					continue
				}
				left := ansi.StringWidth(start) + 1
				right := left + len("echo SOUND-PROBE") - 1
				y := i + 1
				send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<32;%d;%dM\x1b[<0;%d;%dm", left, y, right, y, right, y))
				time.Sleep(160 * time.Millisecond)
				send(fmt.Sprintf("\x1b[<2;%d;%dM\x1b[<2;%d;%dm", left, y, left, y))
				break
			}
			wait("right click copy", func() bool {
				data, _ := os.ReadFile(filepath.Join(base, "selection.txt"))
				return string(data) == "echo SOUND-PROBE"
			})
			t.Log("verified left drag -> right click on expanded command")
		}
		toggle("echo SOUND-PROBE")
		has("#1.3 ▾")
		wait("detail #1.3", func() bool { return hasDetail("1.3") })
		soundOutput := regexp.MustCompile(`(?m)[│▏┆]\s+(?:\d+\s+)?SOUND-PROBE`)
		wait("sound output", func() bool { return soundOutput.MatchString(view()) })
		if strings.Contains(view(), "fruit line 01") {
			t.Fatal("other command also opened")
		}
		t.Log("open\n" + view())
		toggle("echo SOUND-PROBE")
		wait("close shell detail", func() bool { return !strings.Contains(view(), "#1.3 ▾") })
		toggle("apple.txt")
		has("fruit line 01")
		has("还有 ")
		// Change page size in an existing tab, then restore automatic sizing.
		send("\x1bS\x1b[B\x1b[B\x1b[B\x1b[C")
		has("详情每页行数")
		send("\x1bS")
		wait("live detail size", func() bool {
			return strings.Contains(view(), "fruit line 01") && !strings.Contains(view(), "fruit line 08")
		})
		send("\x1bS\x1b[B\x1b[B\x1b[B\x7f")
		has("详情每页行数")
		send("\x1bS")
		has("fruit line 08")
		send("\x1b[6~")
		has("fruit line 19")
		send("\x1b[5~")
		has("fruit line 01")
		wait("read first page without raw parameters", func() bool {
			return !strings.Contains(view(), "fruit line 19") && !strings.Contains(view(), "\"path\":")
		})
		for i, line := range strings.Split(view(), "\n") {
			if strings.Contains(line, "fruit line 01") {
				send(fmt.Sprintf("\x1b[<65;14;%dM", i+1))
				break
			}
		}
		wait("detail scroll", func() bool { return strings.Contains(view(), "前面 3 行") && strings.Contains(view(), "还有 ") })
		for i, line := range strings.Split(view(), "\n") {
			if before, _, ok := strings.Cut(line, "还有 "); ok {
				col := ansi.StringWidth(before) + 2
				send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", col, i+1, col, i+1))
				break
			}
		}
		has("fruit line 24")
		wait("detail #1.1", func() bool { return hasDetail("1.1") })
		if trace {
			fixture, err := os.ReadFile(filepath.Join("testdata", "copy-fixture.ts"))
			staged, readErr := os.ReadFile(filepath.Join(filepath.Dir(bin), "omp-tabs-folds.ts"))
			if err != nil || readErr != nil || !bytes.Equal(fixture, staged) {
				t.Fatal("Stage the clipboard fixture with scripts/integration.ps1 before testing Copy all")
			}
			for i, line := range strings.Split(view(), "\n") {
				if strings.Contains(line, "╰") && strings.Contains(line, "复制") && strings.Contains(line, "#1.1") {
					if before, _, ok := strings.Cut(line, "复制"); ok {
						col := ansi.StringWidth(before) + 2
						send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", col, i+1, col, i+1))
						break
					}
				}
			}
			wait("multi-page copy", func() bool {
				data, _ := os.ReadFile(filepath.Join(base, "detail-copy.txt"))
				return bytes.Contains(data, []byte("fruit line 01")) && bytes.Contains(data, []byte("fruit line 30")) && bytes.Count(data, []byte("fruit line ")) == 30
			})
			has("已复制")
			has("fruit line 24")
			t.Log("copied all 30 lines from the middle page")
		}
		toggle("apple.txt")
		wait("close read detail", func() bool { return !strings.Contains(view(), "fruit line 24") })
		toggle("#1 ▾")
		wait("closed again", func() bool { return !strings.Contains(view(), "apple.txt") && strings.Contains(view(), "#1 ▸") })
		has("1 条失败")
		toggle("2 条命令")
		has("SECOND-PROBE")
		has("exit 1")
		toggle("exit 1")
		has("exit code 1")
		has("#2.2 ▾")
		toggle("exit 1")
		if strings.Contains(view(), "apple.txt") {
			t.Fatal("unrelated group toggled")
		}
		toggle("2 条命令")
		wait("close second", func() bool { return !strings.Contains(view(), "SECOND-PROBE") })
		send("\x1b[111;6u")
		wait("native cards", func() bool { return !strings.Contains(view(), "条命令") && strings.Contains(view(), "SOUND-PROBE") })
		send("\x0f")
		has("运行 1 条命令  #1 ▸")
		has("2 条命令")
		// The native cards pushed OMP's banner into history. After they fold,
		// OMP leaves blank rows below its composer. Show the banner there again.
		wait("history above the shrunken transcript", func() bool { return strings.Contains(view(), "████████████") })
		send("/chats\r")
		has("＋ 新对话")
		send("n")
		wait("new chat", func() bool {
			return !strings.Contains(view(), "条命令") && !strings.Contains(view(), "条对话") && strings.Contains(view(), "Local Probe")
		})
		send("/chats\r")
		has("＋ 新对话")
		send("\x1b[B\r")
		has("运行 1 条命令  #1 ▸")
		has("2 条命令")
		checkPrompt()
		toggle("2 条命令")
		has("SECOND-PROBE")
		toggle("exit 1")
		has("exit code 1")
		t.Log("resumed\n" + view())
		toggle("2 条命令")
		// The short row and the end of a wrapped paragraph must both survive.
		send("\x1b[200~mixed-detail-request\r\r" + strings.Repeat("这是长消息，", 12) + "换行结束\x1b[201~\r")
		has("写入 1 个文件，运行 1 条命令")
		has("echo SOLO")
		has("▎ mixed-detail-request")
		has("换行结束")
		paragraph := strings.Join(strings.Fields(view()), " ")
		if !strings.Contains(paragraph, "▎ mixed-detail-request ▎ ▎ ") ||
			!strings.Contains(strings.ReplaceAll(paragraph, " ▎ ", ""), strings.Repeat("这是长消息，", 12)+"换行结束") {
			t.Fatal("wrapped message or paragraph break was lost", view())
		}
		time.Sleep(400 * time.Millisecond)
		toggle("echo SOLO")
		has("$ echo SOLO")
		soloDone := regexp.MustCompile(`(?m)▏\s+\d+\s+DONE`)
		soloRule := regexp.MustCompile(`(?m)▏\s+\d+\s+─────`)
		wait("solo done", func() bool { return soloDone.MatchString(view()) })
		wait("solo rule", func() bool { return soloRule.MatchString(view()) })
		wait("command and output share a quiet rail", func() bool {
			for y, line := range strings.Split(view(), "\n") {
				before, _, ok := strings.Cut(line, "▎ $ echo SOLO")
				if !ok {
					continue
				}
				x := ansi.StringWidth(before)
				input, output := screen.CellAt(x, y), screen.CellAt(x, y+3)
				cmd, arg := screen.CellAt(x+4, y), screen.CellAt(x+9, y)
				return input != nil && output != nil && cmd != nil && arg != nil &&
					output.Content == "▏" && output.Style.Fg != nil && input.Style.Fg != nil &&
					(cmd.Style.Fg != arg.Style.Fg || cmd.Style.Attrs != arg.Style.Attrs) && arg.Style.Fg != nil &&
					!strings.Contains(view(), "── 输出")
			}
			return false
		})
		toggle("#4.1 ▾")
		wait("close single", func() bool { return !strings.Contains(view(), "$ echo SOLO") })
		toggle("#3 ")
		has("echo MIXED")
		toggle("写入 notes.txt")
		has("新建  +2")
		has("+2|second-line-from-file")
		if strings.Contains(view(), "+3|") {
			t.Fatal("counted trailing newline as a line")
		}
		// Check the actual foreground delivered through both ConPTYs, not
		// just the extension's span metadata.
		lineInk := func(needle string) string {
			for _, line := range strings.Split(screen.Render(), "\n") {
				if before, _, ok := strings.Cut(line, needle); ok {
					if i := strings.LastIndex(before, "\x1b["); i >= 0 {
						return before[i:]
					}
				}
			}
			return ""
		}
		addInk := lineInk("+2|second-line-from-file")
		if !strings.HasPrefix(addInk, "\x1b[38;") {
			t.Fatalf("missing write color: %q", addInk)
		}
		if strings.Contains(view(), "$ echo MIXED") {
			t.Fatal("opening a write expanded the shell")
		}
		t.Log("mixed details", strings.Join(strings.Fields(view()), " "))
		toggle("#3 ")
		wait("file group closed", func() bool { return !strings.Contains(view(), "second-line-from-file") })
		send("file-detail-request\r")
		has("#5 ")
		wait("test edit on disk", func() bool {
			data, _ := os.ReadFile(filepath.Join(cwd, "notes.txt"))
			return bytes.Contains(data, []byte("new-line-from-edit"))
		})
		time.Sleep(300 * time.Millisecond)
		toggle("#5 ")
		has("读取 notes.txt")
		has("编辑 notes.txt")
		toggle("读取 notes.txt")
		has("first-line-from-file")
		toggle("编辑 notes.txt")
		has("new-line-from-edit")
		has("追加行")
		if strings.Contains(view(), "@@:rep") {
			t.Fatal("exposed patch payload instead of diff")
		}
		t.Log("file details", strings.Join(strings.Fields(view()), " "))
		send("\x1b[6~")
		wait("page edit independently", func() bool {
			return !strings.Contains(view(), "new-line-from-edit") && strings.Contains(view(), "first-line-from-file") && strings.Contains(view(), "追加行")
		})
		send("\x1b[5~")
		has("new-line-from-edit")
		toggle("#5 ")
		wait("edit group closed", func() bool { return !strings.Contains(view(), "new-line-from-edit") })
		send("overwrite-detail-request\r")
		has("+1  -23")
		toggle("#6.1")
		has("-1|new-line-from-edit")
		if delInk := lineInk("-1|new-line-from-edit"); !strings.HasPrefix(delInk, "\x1b[38;") || addInk == delInk {
			t.Fatalf("diff colors: %q, %q", addInk, delInk)
		}
		send("\x1b[6~\x1b[6~")
		has("+1|after-overwrite")
		toggle("#6.1 ▾")
		wait("overwrite closed", func() bool { return !strings.Contains(view(), "+1|after-overwrite") })
		send("mcp-detail-request\r")
		has("fixture › inspect_item")
		toggle("#7.1")
		has("MCP-FIXTURE-RESULT")
		has("参数 · 3")
		has("limit  0")
		has("archived  false")
		has("sample-query")
		has("返回结果")
		t.Log("mcp details", strings.Join(strings.Fields(view()), " "))
		toggle("#7.1")
		wait("mcp closed", func() bool { return !strings.Contains(view(), "MCP-FIXTURE-RESULT") })
		send("timeline-request\r")
		checkTimeline := func() {
			t.Helper()
			// Rows still move until the reply ends. A click then can miss.
			wait("finished timeline", func() bool {
				return strings.Contains(view(), "#8 ▸") && !strings.Contains(view(), "⎋")
			})
			time.Sleep(200 * time.Millisecond)
			toggle("#8 ▸")
			has("写入 ")
			has("TIMELINE-CONTENT > timeline.txt")
			has("#8.2")
			has("#8.3")
			has("echo AFTER-FILE")
			screenText := view()
			parent := strings.Index(screenText, "TIMELINE-CONTENT > timeline.txt")
			write := strings.Index(screenText, "#8.2")
			next := strings.Index(screenText, "echo AFTER-FILE")
			if !(parent < write && write < next) || strings.Contains(screenText, "Write ·") {
				t.Fatal("out of order or duplicated file change", screenText)
			}
			toggle("#8.2")
			has("+1|TIMELINE-CONTENT")
			t.Log("timeline", strings.Join(strings.Fields(screenText[parent:]), " "))
			toggle("#8 ")
			wait("timeline closed", func() bool { return !strings.Contains(view(), "+1|TIMELINE-CONTENT") })
		}
		checkTimeline()
		send("notice-card-request\r")
		has("ts-no-tiny-functions")
		has("任务名未匹配")
		has("#N1")
		has("#N2")
		if strings.Contains(view(), "Injecting rule:") || strings.Contains(view(), "MISSING-TODO-412") ||
			strings.Contains(view(), "Todo update failed:") {
			t.Fatal("unfolded notice or Todo error", view())
		}
		toggle("ts-no-tiny-functions")
		has("Do not extract")
		toggle("任务名未匹配")
		has("MISSING-TODO-412")
		toggle("ts-no-tiny-functions")
		wait("rule closed without closing Todo", func() bool {
			return !strings.Contains(view(), "Do not extract") && strings.Contains(view(), "MISSING-TODO-412")
		})
		toggle("任务名未匹配")
		wait("Todo closed", func() bool { return !strings.Contains(view(), "MISSING-TODO-412") })
		send("\x1b[27u\x0f") // release local selection before native details
		has("Injecting rule:")
		has("MISSING-TODO-412")
		send("\x0f")
		wait("compact notices restored", func() bool {
			return strings.Contains(view(), "任务名未匹配") && !strings.Contains(view(), "Injecting rule:")
		})
		send("/chats\r")
		has("＋ 新对话")
		send("n")
		wait("empty after files", func() bool {
			return !strings.Contains(view(), "条命令") && !strings.Contains(view(), "条对话") && strings.Contains(view(), "Local Probe")
		})
		send("/chats\r")
		has("＋ 新对话")
		send("\x1b[B\r")
		has("fixture › inspect_item")
		has("+1  -23")
		has("新建  +2")
		has("任务名未匹配")
		checkTimeline()
		toggle("#6.1")
		has("-1|new-line-from-edit")
		toggle("#7.1")
		has("MCP-FIXTURE-RESULT")
		if trace {
			// Shrink the live view so there is scrollback above the selection.
			const height = 18
			if err := pt.Resize(w, height); err != nil {
				t.Fatal(err)
			}
			screen.Resize(w, height)
			time.Sleep(750 * time.Millisecond)
			send(fmt.Sprintf("\x1b[<0;90;%dM\x1b[<32;1;2M\x1b[5~", height))
			time.Sleep(250 * time.Millisecond)
			send("\x1b[<0;1;2m\x1b[<2;3;3M\x1b[<2;3;3m")
			wait("cross-screen selection", func() bool {
				b, _ := os.ReadFile(filepath.Join(base, "selection.txt"))
				return bytes.Count(b, []byte("\r\n")) >= height && bytes.Contains(b, []byte("MCP-FIXTURE-RESULT"))
			})
			t.Log("copied a range larger than one screen")
		}
		// Keep both the target and the rows below it in scrollback. Changing
		// a retired block makes OMP replay history across multiple PTY reads.
		const viewport = 30
		if err := pt.Resize(w, viewport); err != nil {
			t.Fatal(err)
		}
		screen.Resize(w, viewport)
		time.Sleep(600 * time.Millisecond)
		send("scroll-anchor-request\r")
		has("End of scroll fixture.")
		time.Sleep(350 * time.Millisecond)
		// Native tool expansion above the viewport must not move the prose
		// we're reading. Verify that each toggle actually reached the host.
		send("\x1b[5~")
		wait("reading earlier paragraphs", func() bool {
			return !strings.Contains(view(), "End of scroll fixture.") && strings.Contains(view(), "Following paragraph")
		})
		before := strings.Split(view(), "\n")[1:7]
		for _, native := range []bool{true, false} {
			send("\x0f")
			wait("native expansion state", func() bool {
				paths, _ := filepath.Glob(filepath.Join(tmp, "omp-tabs-ctrl-*", "*.close.cards"))
				for _, path := range paths {
					var index cardIndex
					b, err := os.ReadFile(path)
					if err == nil && json.Unmarshal(b, &index) == nil && index.Native == native && index.Version == 1 {
						return true
					}
				}
				return false
			})
			time.Sleep(450 * time.Millisecond)
			if got := strings.Split(view(), "\n")[1:7]; strings.Join(got, "\n") != strings.Join(before, "\n") {
				t.Fatalf("native=%v moved prose from %q to %q", native, before, got)
			}
		}
		heading := func() int {
			for i, line := range strings.Split(view(), "\n") {
				if strings.Contains(line, "#8 ") {
					return i + 1
				}
			}
			return -1
		}
		for i := 0; i < 55 && heading() < 8; i++ {
			send("\x1b[<64;8;29M")
			time.Sleep(85 * time.Millisecond)
		}
		y := heading()
		if y < 8 || y > viewport-6 {
			t.Fatalf("could not position old heading: %d\n%s", y, view())
		}
		top := strings.Split(view(), "\n")[1]
		for _, open := range []bool{true, false, true, false} {
			send(fmt.Sprintf("\x1b[<0;8;%dM\x1b[<0;8;%dm", y, y))
			wait("scrollback fold redraw", func() bool {
				return heading() > 0 && strings.Contains(view(), "#8.2") == open
			})
			time.Sleep(150 * time.Millisecond)
			if got := heading(); got != y || strings.Contains(view(), "#8.2") != open || strings.Split(view(), "\n")[1] != top {
				t.Fatalf("fold moved on open=%v: row %d -> %d\n%s", open, y, got, view())
			}
		}
		// OMP combines consecutive reads into a separate transcript block.
		// Once retired, it must redraw without a click on another group.
		for i := 0; i < 6 && rowOf("#1 ▸") < 0; i++ {
			send("\x1b[5~")
			time.Sleep(150 * time.Millisecond)
		}
		toggle("#1 ▸")
		has("#1.2 ▸")
		toggle("#1.2 ▸")
		has("#1.2 ▾")
		toggle("#1.2 ▾")
		has("#1.2 ▸")
		toggle("#1 ▾")
		wait("retired read group closed", func() bool { return rowOf("#1 ▸") > 0 && rowOf("#1.2") < 0 })
		send("\x1b[1;5F")
		has("End of scroll fixture.")
		t.Logf("scrollback heading held at row %d through four toggles", y)
		clickClose(1)
		select {
		case err := <-ended:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(6 * time.Second):
			t.Fatal("exit", view())
		}
		return
	}
	send("prefill-messages\r")
	has("History line 84")
	time.Sleep(400 * time.Millisecond)
	startFirst := time.Now()
	send("tab-one-123\r")
	wait("first active", func() bool { return requests.Load() > 0 })
	has("等待响应 1s")
	stream <- 1
	joinedStatus := func() bool {
		for _, line := range strings.Split(view(), "\n") {
			if strings.Contains(line, "Thinking") && strings.Contains(line, "Reviewing fixture files") {
				return true
			}
		}
		return false
	}
	wait("one live status row", joinedStatus)
	has(" tokens")
	t.Log("meter verified", strings.Join(strings.Fields(view()), " "))
	send("\x1b[5~")
	wait("scroll up", func() bool {
		return !strings.Contains(view(), "Reviewing fixture files") && strings.Contains(view(), "History line ")
	})
	time.Sleep(340 * time.Millisecond)
	if strings.Contains(view(), "回到底部") {
		t.Fatal("spinner triggered new activity")
	}
	stream <- 240
	stream <- 6
	has("有新动态")
	has("回到底部")
	for y, line := range strings.Split(view(), "\n") {
		if before, _, ok := strings.Cut(line, "回到底部"); ok {
			x := ansi.StringWidth(before) + 1
			send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x, y+1, x, y+1))
			break
		}
	}
	wait("click returns to live status", joinedStatus)
	has(" tokens")
	send("\x1b[5~")
	time.Sleep(300 * time.Millisecond)
	stream <- 1000
	stream <- 8
	has("有新动态")
	send("\x1b")
	wait("Esc returns without aborting", joinedStatus)
	has("≈1,")
	t.Log("activity verified", strings.Join(strings.Fields(view()), " "))
	queued := []string{"第一条消息", "second note", "第三条消息"}
	for i, msg := range queued {
		send(msg + "\r")
		has(fmt.Sprintf("Steering · %d", i+1))
		wait("joined while adding messages", joinedStatus)
	}
	has("to edit")
	for i, msg := range queued {
		has(fmt.Sprintf("%d. %s", i+1, msg))
	}
	t.Log("queued messages\n" + view())
	wait("one live status row with queued messages", joinedStatus)
	for i := len(queued) - 1; i >= 0; i-- {
		send("\x1b[1;3A")
		wait("edit queued message", func() bool {
			v := view()
			return strings.Contains(v, queued[i]) && !strings.Contains(v, fmt.Sprintf("Steering · %d", i+1))
		})
		wait("joined with a restored draft", joinedStatus)
		send("\x15")
		wait("clear draft", func() bool { return !strings.Contains(view(), queued[i]) })
	}
	wait("one live status after draining queue", joinedStatus)
	if strings.Contains(view(), "HIDDEN-SYNTHETIC-TEST") {
		t.Fatal("exposed hidden block")
	}
	t.Log("stream", strings.Join(strings.Fields(view()), " "))
	t.Log("running", header())
	clickNewTab()
	wait("second session", func() bool {
		return strings.Count(header(), "×") == 2 && strings.Contains(header(), " + ") && strings.Contains(view(), "Local Probe") && !strings.Contains(view(), "tab-one-123")
	})
	t.Log("new", header())
	clickClose(1)
	has("任务中")
	wait("still on second tab", func() bool {
		return strings.Contains(view(), "Local Probe") && !strings.Contains(view(), "tab-one-123") && strings.Count(header(), "×") == 2
	})
	time.Sleep(230 * time.Millisecond)
	send("tab-two-456\r")
	has("Tab two received.")
	if strings.Contains(view(), "HIDDEN-MARKER-142") {
		t.Fatal("thinking block exposed")
	}
	cues := func() string {
		b, _ := os.ReadFile(filepath.Join(base, "cues.txt"))
		return strings.Join(strings.Fields(string(b)), " ")
	}
	if trace {
		time.Sleep(5500*time.Millisecond - time.Since(startFirst))
		if cues() != "" {
			t.Fatal("short completion rang", cues())
		}
	}
	unlock()
	time.Sleep(4900 * time.Millisecond)
	if trace && cues() != "complete.wav" {
		t.Fatal("background completion", cues(), view())
	}
	t.Log("reply", header())
	if strings.Contains(view(), "Background job finished.") {
		t.Fatal("leaked output")
	}
	clickTab(1)
	has("Background job finished.")
	t.Log("switched", header())
	send("\x1b2")
	has("Tab two received.")
	send("中文草稿")
	has("中文草稿")
	send("\x1b1")
	has("Background job finished.")
	send("\x1b2")
	has("中文草稿")
	send("\x15")
	time.Sleep(180 * time.Millisecond)
	send("/chats\r")
	has("条对话")
	t.Log("picker", strings.Join(strings.Fields(view()), " "))
	rows := strings.Split(view(), "\n")
	row := 0
	for n, s := range rows {
		if n > 0 && strings.Contains(s, "＋ 新对话") {
			row = n + 1
			break
		}
	}
	if row == 0 {
		t.Fatal("New chat row missing")
	}
	send(fmt.Sprintf("\x1b[<0;7;%dM\x1b[<0;7;%dm", row, row))
	wait("click in child /chats", func() bool {
		return !strings.Contains(view(), "条对话") && !strings.Contains(view(), "tab-two-456") && strings.Contains(view(), "Local Probe")
	})
	send("/chats\r")
	has("条对话")
	row = 0
	for n, s := range strings.Split(view(), "\n") {
		if n > 0 && strings.Contains(s, "tab-two-456") {
			row = n + 1
			break
		}
	}
	if row == 0 {
		t.Fatal("previous session not found", view())
	}
	send(fmt.Sprintf("\x1b[<0;7;%dM\x1b[<0;7;%dm", row, row))
	has("Tab two received.")
	time.Sleep(200 * time.Millisecond)
	if e := pt.Resize(62, 21); e != nil {
		t.Fatal(e)
	}
	screen.Resize(62, 21)
	time.Sleep(700 * time.Millisecond)
	t.Log("resized", header())
	clickTab(1)
	has("Background job finished.")
	if e := pt.Resize(w, h); e != nil {
		t.Fatal(e)
	}
	screen.Resize(w, h)
	time.Sleep(700 * time.Millisecond)
	clickTab(2)
	has("Tab two received.")
	// Display of the underlying OMP controls remains usable through the overlay.
	// The test config returns Alt+P to OMP by clearing keys.switcher.
	send("\x1bp")
	has("Switch Model")
	send("Other Choice")
	time.Sleep(400 * time.Millisecond)
	send("\r")
	wait("second model", func() bool {
		return !strings.Contains(view(), "Switch Model") && strings.Contains(view(), "Other Choice")
	})

	send("\x1bt")
	wait("third tab hotkey", func() bool {
		return strings.Count(header(), "×") == 3 && strings.Contains(header(), " + ") && (strings.Contains(view(), "Local Probe") || strings.Contains(view(), "Other Choice")) && !strings.Contains(view(), "Simulated answer") && !strings.Contains(view(), "tab-two-456")
	})
	time.Sleep(300 * time.Millisecond)
	send("keep-this-draft")
	has("keep-this-draft")
	clickClose(3)
	has("有草稿")
	has("keep-this-draft")
	clickClose(3)
	has("Tab two received.")
	clickClose(2)
	has("Background job finished.")

	wait("one tab left", func() bool { return !strings.Contains(header(), "Tab two received") })
	if trace {
		send("failure-test-103\r")
		wait("error sound", func() bool { return cues() == "complete.wav error.wav" })
		send("question-test-120\r")
		wait("waiting sound", func() bool { return cues() == "complete.wav error.wav ask.wav" })
		t.Log("observed real OMP events", cues())
		has("Choose the label")
		clickClose(1)
		has("任务中")
		if cues() != "complete.wav error.wav ask.wav" {
			t.Fatal("extra cue on close", cues())
		}
	}
	clickClose(1)
	select {
	case e := <-ended:
		if e != nil {
			t.Fatal(e)
		}
		if trace && cues() != "complete.wav error.wav ask.wav" {
			t.Fatal("extra chime during cancellation", cues())
		}
	case <-time.After(6 * time.Second):
		t.Fatal("last exit", view())
	}
}
