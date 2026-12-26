package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Real local terminal, real extension registry. The isolated profile has
// Administrator tools disabled. Only the fixture supplies an admin_run receipt.
func TestExtensionRows(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") != "1" {
		t.Skip("run the ConPTY fold pass")
	}
	idPattern := regexp.MustCompile("Terminal ([a-f0-9]{8}) started:")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		var done []string
		var id string
		for _, m := range req.Messages {
			if m["role"] != "tool" {
				continue
			}
			s := fmt.Sprint(m["content"])
			done = append(done, s)
			if match := idPattern.FindStringSubmatch(s); match != nil {
				id = match[1]
			}
		}
		call := func(name string, args map[string]any) {
			payload, _ := json.Marshal(args)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_%d\",\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%q}}]},\"finish_reason\":null}]}\n\n", len(done), name, string(payload))
			fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
		}
		if len(done) > 1 && id == "" {
			t.Errorf("no terminal opened: %q", done)
			fixtureReply(w, "fixture failed")
			return
		}
		switch len(done) {
		case 0:
			call("admin_run", map[string]any{"command": "Get-Service AtlasSync"})
		case 1:
			call("shell_open", map[string]any{"shell": "cmd", "timeout_sec": 3})
		case 2:
			call("shell_send", map[string]any{"id": id, "input": "echo INPUT-CANARY", "timeout_sec": 2})
		case 3:
			call("shell_read", map[string]any{"id": id, "timeout_sec": 1})
		case 4:
			call("shell_close", map[string]any{"id": id})
		case 5:
			call("project_info", map[string]any{"path": "probe.txt"})
		default:
			if !strings.Contains(done[2], "INPUT-CANARY") || !strings.Contains(done[4], " closed") {
				t.Errorf("terminal results %q", done)
			}
			fixtureReply(w, "Extension check complete.")
		}
	}))
	defer server.Close()
	project := newTestProject(t, "extension-rows", server.URL)
	dir := filepath.Join(project.agent, "extensions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	fixture := `export default function(pi) {
 for (const [name,field,text] of [["admin_run","command","exit code 0 · 900ms · pwsh as Administrator\nRunning  AtlasSync"],["project_info","path","EXTENSION-RESULT"]]) {
   pi.registerTool({ name,label:name,description:"Isolated display fixture",loadMode:"essential",
      parameters:pi.typebox.Type.Object({[field]:pi.typebox.Type.String()}),
      async execute(){return {content:[{type:"text",text}],details:{}}}
   });
 }
}`
	if err := os.WriteFile(filepath.Join(dir, "probe.ts"), []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	w := project.start(125, 44)
	w.send("check extension rendering\r")
	w.has("Extension check complete.")
	w.has("含管理员请求")
	click := func(label string) {
		t.Helper()
		w.has(label)
		for i, line := range strings.Split(w.view(), "\n") {
			if before, _, ok := strings.Cut(line, label); ok {
				w.click(ansi.StringWidth(before)+1, i+1)
				return
			}
		}
		t.Fatalf("missing %q\n%s", label, w.compact())
	}
	time.Sleep(180 * time.Millisecond)
	click("#1 ▸")
	w.has("管理员  pwsh")
	w.has("1 个终端 · 4 次操作")
	w.has("project_info  扩展 · 1 个参数")
	for _, s := range []string{"打开终端", "输入", "读取终端", "关闭终端"} {
		w.has("T1  " + s)
	}
	click("#1.1 ▸")
	w.has("Running  AtlasSync")
	if strings.Contains(w.view(), "as Administrator") {
		t.Fatal(w.compact())
	}
	click("原始回执")
	w.has("exit code 0 · 900ms · pwsh as Administrator")
	click("整理视图")
	w.has("原始回执")
	click("#1.3 ▸")
	w.has("显示输入")
	if strings.Contains(w.view(), "INPUT-CANARY") {
		t.Fatal("input visible before reveal", w.compact())
	}
	click("显示输入")
	w.has("echo INPUT-CANARY")
	click("隐藏输入")
	w.wait("hide typed text and echo", func(s string) bool { return !strings.Contains(s, "INPUT-CANARY") })
	click("#1.6 ▸")
	w.has("EXTENSION-RESULT")
	w.has("probe.txt")
	t.Log(w.compact())
}
