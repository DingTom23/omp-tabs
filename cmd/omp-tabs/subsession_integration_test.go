package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type subMockRequest struct {
	Parent     bool
	Model      string
	Effort     string
	Last       string
	Tools      []string
	ToolResult bool
	ToolText   string
	Messages   []string
	Done       <-chan struct{}
}

type subMock struct {
	t      *testing.T
	mu     sync.Mutex
	reqs   []subMockRequest
	handle func(req subMockRequest) (text string, tool string, args any)
	fail   func(req subMockRequest) bool
}

func (m *subMock) record(r subMockRequest) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqs = append(m.reqs, r)
}
func (m *subMock) requests() []subMockRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]subMockRequest(nil), m.reqs...)
}

func mockContent(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, part := range v {
			if p, ok := part.(map[string]any); ok {
				if s, ok := p["text"].(string); ok {
					b.WriteString(s)
				}
			}
		}
		return b.String()
	}
	return fmt.Sprint(raw)
}

func newSubMock(t *testing.T, handle func(subMockRequest) (string, string, any)) (*subMock, *httptest.Server) {
	t.Helper()
	m := &subMock{t: t, handle: handle}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model     string `json:"model"`
			Reasoning string `json:"reasoning_effort"`
			Tools     []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Tools) == 0 {
			http.Error(w, "auxiliary model disabled", 400)
			return
		}
		req := subMockRequest{Model: body.Model, Effort: body.Reasoning, Done: r.Context().Done()}
		for _, tool := range body.Tools {
			req.Tools = append(req.Tools, tool.Function.Name)
			if tool.Function.Name == "subsession" {
				req.Parent = true
			}
		}
		lastUser := -1
		for i, msg := range body.Messages {
			text := mockContent(msg.Content)
			req.Messages = append(req.Messages, msg.Role+": "+text)
			if msg.Role == "user" {
				lastUser = i
				req.Last = text
			}
		}
		for _, msg := range body.Messages[min(lastUser+1, len(body.Messages)):] {
			if msg.Role == "tool" {
				req.ToolResult = true
				req.ToolText += mockContent(msg.Content) + "\n"
			}
		}
		m.record(req)
		m.mu.Lock()
		fail := m.fail
		handle := m.handle
		m.mu.Unlock()
		if fail != nil && fail(req) {
			http.Error(w, "provider exploded: simulated failure", 400)
			return
		}
		reply, tool, args := handle(req)
		w.Header().Set("Content-Type", "text/event-stream")
		model := body.Model
		if model == "" {
			model = "probe"
		}
		writeChunk := func(delta map[string]any, finish any) {
			chunk := map[string]any{"id": "chatcmpl-sub", "model": model, "object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}}
			b, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		if tool != "" {
			raw, _ := json.Marshal(args)
			writeChunk(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "call_sub", "type": "function", "function": map[string]any{"name": tool, "arguments": string(raw)}}}}, nil)
			writeChunk(map[string]any{}, "tool_calls")
		} else {
			writeChunk(map[string]any{"role": "assistant", "content": reply}, nil)
			writeChunk(map[string]any{}, "stop")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)
	return m, server
}

func TestSubsessionFlow(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_TOOL_DONE", "", nil
			}
			if strings.Contains(req.Last, "go-spawn") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "Alpha", "prompt": "CHILD_TASK alpha"}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "FOLLOWUP_MARKER") {
			return "CHILD_REPORT_SECOND", "", nil
		}
		if strings.Contains(req.Last, "CHILD_TASK alpha") {
			return "CHILD_REPORT_ALPHA", "", nil
		}
		return "CHILD_OTHER", "", nil
	})
	project := newTestProject(t, "subs", server.URL)
	w := project.start(120, 34)
	w.send("go-spawn\r")
	w.wait("subsession widget", func(v string) bool { return strings.Contains(v, "子会话 1") && strings.Contains(v, "#s1") })
	w.wait("report delivered and parent woken", func(v string) bool {
		return strings.Contains(v, "CHILD_REPORT_ALPHA") && strings.Contains(v, "PARENT_ECHO")
	})
	// Parent model actually received the report in a request.
	gotReport := false
	woke := false
	for _, req := range mock.requests() {
		if !req.Parent {
			continue
		}
		for _, msg := range req.Messages {
			if strings.Contains(msg, "CHILD_REPORT_ALPHA") {
				gotReport = true
			}
		}
		if strings.Contains(req.Last, "CHILD_REPORT_ALPHA") {
			woke = true
		}
	}
	if !gotReport || !woke {
		t.Fatalf("parent did not receive the report: got=%v wake=%v reqs=%+v", gotReport, woke, mock.requests())
	}
	t.Log("parent after report:\n" + w.compact())

	// Alt+J opens the only subsession in place; the parent tab bar is unchanged.
	w.send("\x1bj")
	w.has("← 主会话")
	w.has("最终报告")
	w.has("CHILD_REPORT_ALPHA")
	if strings.Count(strings.Split(w.view(), "\n")[0], " + ") != 1 {
		t.Fatalf("subsession must not add a top-bar tab\n%s", w.compact())
	}
	t.Log("child view:\n" + w.compact())

	// Follow up in the completed subsession; its previous context is in the request.
	before := len(mock.requests())
	w.send("FOLLOWUP_MARKER\r")
	w.wait("follow-up report", func(v string) bool {
		return strings.Contains(v, "CHILD_REPORT_SECOND") && strings.Contains(v, "最终报告")
	})
	var follow *subMockRequest
	for _, req := range mock.requests()[before:] {
		if !req.Parent && strings.Contains(req.Last, "FOLLOWUP_MARKER") {
			copy := req
			follow = &copy
		}
	}
	if follow == nil {
		t.Fatalf("child never received the follow-up request: %+v", mock.requests()[before:])
	}
	joined := strings.Join(follow.Messages, "\n")
	if !strings.Contains(joined, "CHILD_TASK alpha") || !strings.Contains(joined, "CHILD_REPORT_ALPHA") {
		t.Fatalf("follow-up did not keep the existing context:\n%s", joined)
	}
	// Back to the parent with Esc.
	w.send("\x1b")
	w.has("PARENT_ECHO")
	if !strings.Contains(w.view(), "子会话 1") {
		t.Fatalf("parent widget missing after returning\n%s", w.compact())
	}
}

func TestSubsessionNativeIrc(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-native-irc") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "IrcWorker", "prompt": "NATIVE_IRC_TASK run"}
			}
			if strings.Contains(req.Last, "IRCHILD_TO_PARENT_MARKER") {
				return "PARENT_SAW_IRC", "", nil
			}
			return "PARENT_ECHO", "", nil
		}
		if req.ToolResult {
			return "IRCHILD_FINAL_REPORT", "", nil
		}
		if strings.Contains(req.Last, "NATIVE_IRC_TASK") {
			return "", "message_session", map[string]any{"message": "IRCHILD_TO_PARENT_MARKER from child", "mode": "steer"}
		}
		return "CHILD_OTHER", "", nil
	})
	project := newSubProject(t, "subs-irc", server.URL, "")
	w := project.start(120, 34)
	w.send("spawn-native-irc\r")
	w.wait("native IRC message and completion report reached the parent", func(v string) bool {
		return strings.Contains(v, "IRCHILD_TO_PARENT_MARKER from child") &&
			strings.Contains(v, "PARENT_SAW_IRC") &&
			strings.Contains(v, "IRCHILD_FINAL_REPORT") &&
			strings.Contains(v, "已完成")
	})
	// The native IRC message is shown immediately; the parent model wakes after
	// OMP's short debounce, so wait for both wake requests before asserting.
	markerReq, reportReq := 0, 0
	var markerLast, reportLast string
	for until := time.Now().Add(12 * time.Second); ; time.Sleep(80 * time.Millisecond) {
		markerReq, reportReq = 0, 0
		for _, req := range parentRequests(mock.requests()) {
			if strings.Contains(req.Last, "IRCHILD_TO_PARENT_MARKER") {
				markerReq++
				markerLast = req.Last
			}
			if strings.Contains(req.Last, "IRCHILD_FINAL_REPORT") {
				reportReq++
				reportLast = req.Last
			}
		}
		if (markerReq > 0 && reportReq > 0) || time.Now().After(until) {
			break
		}
	}
	if markerReq != 1 || reportReq != 1 {
		t.Fatalf("native IRC should deliver the message and final report once each: marker=%d report=%d\n%s", markerReq, reportReq, mockDump(mock))
	}
	if !strings.Contains(markerLast, "Incoming IRC message") || !strings.Contains(reportLast, "Incoming IRC message") {
		t.Fatalf("reports were not delivered with native IRC framing:\nmarker=%q\nreport=%q", markerLast, reportLast)
	}
	for _, req := range parentRequests(mock.requests()) {
		if strings.Contains(req.Last, `Message from subsession`) {
			t.Fatalf("legacy outbox card duplicated the native IRC message:\n%s", req.Last)
		}
	}
	// The child view records its outgoing message and final report too.
	w.send("\x1bj")
	w.wait("child view", func(v string) bool {
		return strings.Contains(v, "← 主会话") && strings.Contains(v, "最终报告") && strings.Contains(v, "IRCHILD_FINAL_REPORT")
	})
	if !strings.Contains(w.view(), "IrcWorker → 主会话") && !strings.Contains(w.view(), "已送达主会话") {
		t.Fatalf("child view missing outgoing message row:\n%s", w.compact())
	}
}

func TestSubsessionPromoteToTopLevelTab(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-promote") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "Reviewer", "prompt": "PROMOTE_TASK work"}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "PROMOTE_TASK") {
			return "PROMOTE_REPORT", "", nil
		}
		return "CHILD_OTHER", "", nil
	})
	project := newSubProject(t, "subs-promote", server.URL, "")
	w := project.start(124, 36)
	w.send("spawn-promote\r")
	w.wait("completed child reported", func(v string) bool {
		return strings.Contains(v, "Reviewer") && strings.Contains(v, "已完成") && strings.Contains(v, "PROMOTE_REPORT")
	})
	time.Sleep(800 * time.Millisecond)
	w.send("/session promote s1\r")
	w.wait("promoted session opened in a second tab", func(v string) bool {
		return strings.Count(strings.Split(v, "\n")[0], "×") == 2
	})
	// tree.json records the promotion and the launcher saved two tabs with the
	// promoted child active.
	foundTree := false
	_ = filepath.Walk(project.agent, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || info.Name() != "tree.json" {
			return nil
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return nil
		}
		var tree struct {
			Overrides map[string]map[string]any `json:"overrides"`
		}
		if json.Unmarshal(data, &tree) == nil {
			for _, ov := range tree.Overrides {
				if ov["promoted"] == true {
					foundTree = true
				}
			}
		}
		return nil
	})
	if !foundTree {
		t.Fatalf("tree.json has no promoted override\n%s", mockDump(mock))
	}
	slot := filepath.Join(project.localData, "omp-tabs", "workspaces")
	activeChild := false
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until) && !activeChild; time.Sleep(80 * time.Millisecond) {
		_ = filepath.Walk(slot, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() || info.Name() != "window-1.json" {
				return nil
			}
			var cp checkpoint
			if b, e := os.ReadFile(path); e == nil && json.Unmarshal(b, &cp) == nil && len(cp.Tabs) == 2 && cp.Active == cp.Tabs[1] {
				activeChild = true
			}
			return nil
		})
	}
	if !activeChild {
		t.Fatalf("promoted child was not saved as the active second tab\n%s", w.compact())
	}
	// The new top-level tab resumes the exact child session with its history.
	w.wait("promoted tab resumed child history", func(v string) bool {
		return strings.Contains(v, "PROMOTE_TASK work") && strings.Contains(v, "PROMOTE_REPORT")
	})
	if !strings.Contains(w.view(), "Reviewer") && !strings.Contains(w.view(), "PROMOTE") {
		t.Fatalf("promoted tab did not show child conversation\n%s", w.compact())
	}
}
