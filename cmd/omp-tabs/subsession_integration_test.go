package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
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
	if strings.Count(strings.Split(w.view(), "\n")[0], "+ New session") != 1 {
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
