package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type createSessionModelRecord struct {
	Model           string
	ReasoningEffort string
	Tools           []string
	LastUser        string
	AllUser         string
	ToolResults     string
}

func fixtureToolCall(w http.ResponseWriter, tool string, args any) {
	w.Header().Set("Content-Type", "text/event-stream")
	raw, _ := json.Marshal(args)
	write := func(delta map[string]any, finish any) {
		b, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-create-session", "model": "probe", "object": "chat.completion.chunk",
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
		})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	write(map[string]any{
		"role": "assistant",
		"tool_calls": []any{map[string]any{
			"index": 0, "id": "call_create_session", "type": "function",
			"function": map[string]any{"name": tool, "arguments": string(raw)},
		}},
	}, nil)
	write(map[string]any{}, "tool_calls")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// Real launcher + real OMP against a loopback model fixture: Buddy must pass
// the required exact model, the new ordinary tab must actually request that
// model, unknown/invalid/missing models must never receive the first task,
// and a successful creation delivers it exactly once without stealing focus.
func TestCreateSessionExplicitModel(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	var mu sync.Mutex
	var recorded []createSessionModelRecord
	snapshot := func() []createSessionModelRecord {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(recorded)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model           string `json:"model"`
			ReasoningEffort string `json:"reasoning_effort"`
			Tools           []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Tools) == 0 {
			http.Error(w, "auxiliary model disabled", 400)
			return
		}
		req := createSessionModelRecord{Model: body.Model, ReasoningEffort: body.ReasoningEffort}
		for _, tool := range body.Tools {
			req.Tools = append(req.Tools, tool.Function.Name)
		}
		lastUser := -1
		for i, msg := range body.Messages {
			text := mockContent(msg.Content)
			if msg.Role == "user" {
				lastUser = i
				req.LastUser = text
				req.AllUser += text + "\n"
			}
		}
		if lastUser >= 0 {
			for _, msg := range body.Messages[lastUser+1:] {
				if msg.Role == "tool" {
					req.ToolResults += mockContent(msg.Content) + "\n"
				}
			}
		}
		mu.Lock()
		recorded = append(recorded, req)
		mu.Unlock()

		afterTool := strings.TrimSpace(req.ToolResults) != ""
		if slices.Contains(req.Tools, "create_session") {
			switch {
			case strings.Contains(req.LastUser, "missing-model-case"):
				if afterTool {
					fixtureReply(w, "MISSING_MODEL_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Missing model", "prompt": "MISSING_TASK_MUST_NOT_RUN"})
				}
			case strings.Contains(req.LastUser, "invalid-model-case"):
				if afterTool {
					fixtureReply(w, "INVALID_MODEL_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Invalid model", "model": "worker", "prompt": "INVALID_TASK_MUST_NOT_RUN"})
				}
			case strings.Contains(req.LastUser, "unknown-model-case"):
				if afterTool {
					fixtureReply(w, "UNKNOWN_MODEL_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Unknown model", "model": "local-fixture/missing", "prompt": "UNKNOWN_TASK_MUST_NOT_RUN"})
				}
			case strings.Contains(req.LastUser, "invalid-effort-case"):
				if afterTool {
					fixtureReply(w, "INVALID_EFFORT_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Bad Effort", "model": "local-fixture/beta", "reasoning_effort": "turbo", "prompt": "BAD_EFFORT_TASK_MUST_NOT_RUN"})
				}
			case strings.Contains(req.LastUser, "effort-mismatch-case"):
				if afterTool {
					fixtureReply(w, "EFFORT_MISMATCH_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Clamped Effort", "model": "local-fixture/alpha", "reasoning_effort": "max", "prompt": "CLAMPED_TASK_MUST_NOT_RUN"})
				}
			case strings.Contains(req.LastUser, "default-effort-case"):
				if afterTool {
					fixtureReply(w, "DEFAULT_EFFORT_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Default Worker", "model": "local-fixture/beta", "prompt": "DEFAULT_TASK_ONCE"})
				}
			case strings.Contains(req.LastUser, "auto-effort-case"):
				if afterTool {
					fixtureReply(w, "AUTO_EFFORT_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Auto Worker", "model": "local-fixture/beta", "reasoning_effort": "auto", "prompt": "AUTO_TASK_ONCE"})
				}
			case strings.Contains(req.LastUser, "success-model-case"):
				if afterTool {
					fixtureReply(w, "SUCCESS_MODEL_DONE")
				} else {
					fixtureToolCall(w, "create_session", map[string]any{"name": "Real Worker", "model": "local-fixture/beta", "reasoning_effort": "max", "prompt": "REAL_TASK_ONCE"})
				}
			default:
				fixtureReply(w, "BUDDY_IDLE")
			}
			return
		}
		if strings.Contains(req.AllUser, "REAL_TASK_ONCE") {
			fixtureReply(w, "WORKER_REAL_DONE")
			return
		}
		if strings.Contains(req.AllUser, "DEFAULT_TASK_ONCE") {
			fixtureReply(w, "WORKER_DEFAULT_DONE")
			return
		}
		if strings.Contains(req.AllUser, "AUTO_TASK_ONCE") {
			fixtureReply(w, "WORKER_AUTO_DONE")
			return
		}
		fixtureReply(w, "UNEXPECTED_WORKER_REQUEST")
	}))
	defer server.Close()

	project := newSubProject(t, "create-session-model", server.URL, "")
	// Give beta enough reasoning levels for max, while alpha stays capped at
	// high so OMP clamps max there and the effort verification can catch it.
	modelsPath := filepath.Join(project.agent, "models.yml")
	rawModels, err := os.ReadFile(modelsPath)
	if err != nil {
		t.Fatal(err)
	}
	var modelsDoc map[string]any
	if err := json.Unmarshal(rawModels, &modelsDoc); err != nil {
		t.Fatal(err)
	}
	provider := modelsDoc["providers"].(map[string]any)["local-fixture"].(map[string]any)
	for _, entry := range provider["models"].([]any) {
		model := entry.(map[string]any)
		if model["id"] == "beta" {
			model["thinking"] = map[string]any{"mode": "effort", "efforts": []any{"low", "high", "max"}}
		}
	}
	if out, err := json.Marshal(modelsDoc); err != nil {
		t.Fatal(err)
	} else if err := os.WriteFile(modelsPath, out, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", project.localData)
	t.Setenv("XDG_STATE_HOME", project.localData)
	t.Setenv("PI_CODING_AGENT_DIR", project.agent)
	t.Setenv("PI_PROFILE", "")
	t.Setenv("OMP_PROFILE", "")
	w := project.start(124, 34)
	w.send("/buddy\r")
	w.wait("Buddy tab", func(v string) bool {
		return strings.Contains(v, "◇ Buddy") && strings.Contains(v, "buddy")
	})
	time.Sleep(1500 * time.Millisecond)

	for _, tc := range []struct{ prompt, done string }{
		{"missing-model-case", "MISSING_MODEL_DONE"},
		{"invalid-model-case", "INVALID_MODEL_DONE"},
		{"unknown-model-case", "UNKNOWN_MODEL_DONE"},
		{"invalid-effort-case", "INVALID_EFFORT_DONE"},
		{"effort-mismatch-case", "EFFORT_MISMATCH_DONE"},
		{"default-effort-case", "DEFAULT_EFFORT_DONE"},
		{"auto-effort-case", "AUTO_EFFORT_DONE"},
		{"success-model-case", "SUCCESS_MODEL_DONE"},
	} {
		w.send(tc.prompt)
		time.Sleep(150 * time.Millisecond)
		w.send("\r")
		w.has(tc.done)
		time.Sleep(350 * time.Millisecond)
	}

	var reqs []createSessionModelRecord
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		reqs = snapshot()
		foundReal, foundDefault, foundAuto := false, false, false
		for _, req := range reqs {
			if strings.Contains(req.AllUser, "REAL_TASK_ONCE") {
				foundReal = true
			}
			if strings.Contains(req.AllUser, "DEFAULT_TASK_ONCE") {
				foundDefault = true
			}
			if strings.Contains(req.AllUser, "AUTO_TASK_ONCE") {
				foundAuto = true
			}
		}
		if foundReal && foundDefault && foundAuto {
			break
		}
	}
	time.Sleep(600 * time.Millisecond)
	reqs = snapshot()
	var missingResult, invalidResult, unknownResult, invalidEffortResult, effortMismatchResult, defaultSuccessResult, autoSuccessResult, successResult string
	workerRequests, defaultWorkerRequests, autoWorkerRequests := 0, 0, 0
	for _, req := range reqs {
		if strings.Contains(req.LastUser, "missing-model-case") && strings.TrimSpace(req.ToolResults) != "" {
			missingResult = req.ToolResults
		}
		if strings.Contains(req.LastUser, "invalid-model-case") && strings.TrimSpace(req.ToolResults) != "" {
			invalidResult = req.ToolResults
		}
		if strings.Contains(req.LastUser, "unknown-model-case") && strings.TrimSpace(req.ToolResults) != "" {
			unknownResult = req.ToolResults
		}
		if strings.Contains(req.LastUser, "invalid-effort-case") && strings.TrimSpace(req.ToolResults) != "" {
			invalidEffortResult = req.ToolResults
		}
		if strings.Contains(req.LastUser, "effort-mismatch-case") && strings.TrimSpace(req.ToolResults) != "" {
			effortMismatchResult = req.ToolResults
		}
		if strings.Contains(req.LastUser, "default-effort-case") && strings.TrimSpace(req.ToolResults) != "" {
			defaultSuccessResult = req.ToolResults
		}
		if strings.Contains(req.LastUser, "auto-effort-case") && strings.TrimSpace(req.ToolResults) != "" {
			autoSuccessResult = req.ToolResults
		}
		if strings.Contains(req.LastUser, "success-model-case") && strings.TrimSpace(req.ToolResults) != "" {
			successResult = req.ToolResults
		}
		if strings.Contains(req.AllUser, "REAL_TASK_ONCE") {
			workerRequests++
			if req.Model != "beta" {
				t.Fatalf("new ordinary tab requested model %q, want beta: %+v", req.Model, req)
			}
			if req.ReasoningEffort != "max" {
				t.Logf("worker request reasoning_effort = %q (report verification is authoritative)", req.ReasoningEffort)
			}
			if slices.Contains(req.Tools, "create_session") {
				t.Fatalf("new ordinary tab inherited Buddy toolset instead of a normal tab: %+v", req)
			}
			if !slices.Contains(req.Tools, "bash") && !slices.Contains(req.Tools, "read") {
				t.Fatalf("new ordinary tab has no normal tools: %+v", req)
			}
		}
		if strings.Contains(req.AllUser, "DEFAULT_TASK_ONCE") {
			defaultWorkerRequests++
			if req.Model != "beta" {
				t.Fatalf("default-effort tab requested model %q, want beta: %+v", req.Model, req)
			}
			if slices.Contains(req.Tools, "create_session") {
				t.Fatalf("default-effort tab inherited Buddy toolset: %+v", req)
			}
		}
		if strings.Contains(req.AllUser, "AUTO_TASK_ONCE") {
			autoWorkerRequests++
			if req.Model != "beta" {
				t.Fatalf("auto-effort tab requested model %q, want beta: %+v", req.Model, req)
			}
			if slices.Contains(req.Tools, "create_session") {
				t.Fatalf("auto-effort tab inherited Buddy toolset: %+v", req)
			}
		}
		for _, forbidden := range []string{"MISSING_TASK_MUST_NOT_RUN", "INVALID_TASK_MUST_NOT_RUN", "UNKNOWN_TASK_MUST_NOT_RUN", "BAD_EFFORT_TASK_MUST_NOT_RUN", "CLAMPED_TASK_MUST_NOT_RUN"} {
			if strings.Contains(req.AllUser, forbidden) {
				t.Fatalf("a rejected session received its first task %q: %+v", forbidden, req)
			}
		}
	}
	if workerRequests != 1 {
		t.Fatalf("successful first task reached the model %d times, want exactly once: %+v", workerRequests, reqs)
	}
	if defaultWorkerRequests != 1 {
		t.Fatalf("default-effort first task reached the model %d times, want exactly once: %+v", defaultWorkerRequests, reqs)
	}
	if autoWorkerRequests != 1 {
		t.Fatalf("auto-effort first task reached the model %d times, want exactly once: %+v", autoWorkerRequests, reqs)
	}
	if strings.TrimSpace(missingResult) == "" {
		t.Fatalf("missing-model tool call produced no tool result: %+v", reqs)
	}
	if !strings.Contains(invalidResult, "未创建标签") || !strings.Contains(invalidResult, "provider/model-id") {
		t.Fatalf("invalid model result = %q", invalidResult)
	}
	if !strings.Contains(unknownResult, "标签已创建") || !strings.Contains(unknownResult, "没有可用模型") || !strings.Contains(unknownResult, "未投递初始任务") {
		t.Fatalf("unknown model result = %q", unknownResult)
	}
	if !strings.Contains(invalidEffortResult, "思考强度") || !strings.Contains(invalidEffortResult, "可选值") || !strings.Contains(invalidEffortResult, "未创建标签") {
		t.Fatalf("invalid effort result = %q", invalidEffortResult)
	}
	if !strings.Contains(effortMismatchResult, "标签已创建") || !strings.Contains(effortMismatchResult, "思考强度核验失败") ||
		!strings.Contains(effortMismatchResult, `指定思考强度 "max"`) || !strings.Contains(effortMismatchResult, `实际思考强度为 "high"`) ||
		!strings.Contains(effortMismatchResult, "未投递初始任务") {
		t.Fatalf("effort clamp/mismatch result = %q", effortMismatchResult)
	}
	if !strings.Contains(defaultSuccessResult, "指定模型") || !strings.Contains(defaultSuccessResult, "实际模型") ||
		!strings.Contains(defaultSuccessResult, "投递了初始任务") || strings.Contains(defaultSuccessResult, "指定思考强度") {
		t.Fatalf("default-effort success result = %q", defaultSuccessResult)
	}
	if !strings.Contains(autoSuccessResult, `指定思考强度 "auto"`) || !strings.Contains(autoSuccessResult, `实际思考强度 "auto"`) ||
		!strings.Contains(autoSuccessResult, "投递了初始任务") {
		t.Fatalf("auto-effort success result = %q", autoSuccessResult)
	}
	if !strings.Contains(successResult, "指定模型") || !strings.Contains(successResult, "实际模型") || !strings.Contains(successResult, "local-fixture/beta") ||
		!strings.Contains(successResult, `指定思考强度 "max"`) || !strings.Contains(successResult, `实际思考强度 "max"`) ||
		!strings.Contains(successResult, "投递了初始任务") {
		t.Fatalf("success result = %q", successResult)
	}
	if !strings.Contains(w.view(), "SUCCESS_MODEL_DONE") {
		t.Fatalf("create_session stole focus from Buddy:\n%s", w.compact())
	}

	// Missing/invalid model and invalid effort created no tab; unknown,
	// clamped-effort, default-effort, auto-effort and max-effort success
	// created exactly five ordinary tabs (original + 5), with Buddy attached.
	dir, _ := workspaceDir(project.cwd)
	stateFile := filepath.Join(dir, "window-1.json")
	var saved checkpoint
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(80 * time.Millisecond) {
		saved = loadCheckpoint(stateFile)
		if len(saved.Tabs) == 6 && saved.Buddy != "" {
			break
		}
	}
	if len(saved.Tabs) != 6 || saved.Buddy == "" {
		t.Fatalf("checkpoint after create_session = %+v\n%s", saved, w.compact())
	}
}
