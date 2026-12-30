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

func fixtureParallelCreateSessionCalls(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	write := func(delta map[string]any, finish any) {
		b, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-create-session-parallel", "model": "probe", "object": "chat.completion.chunk",
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
		})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	write(map[string]any{"role": "assistant", "content": ""}, nil)
	for i, call := range []struct {
		id, name, model, effort, prompt string
	}{
		{"call_parallel_alpha", "并行甲", "local-fixture/alpha", "low", "TASK_PARALLEL_ALPHA_ONCE"},
		{"call_parallel_beta", "并行乙", "local-fixture/beta", "max", "TASK_PARALLEL_BETA_ONCE"},
	} {
		args, _ := json.Marshal(map[string]any{
			"name": call.name, "model": call.model, "reasoning_effort": call.effort, "prompt": call.prompt,
		})
		write(map[string]any{"tool_calls": []any{map[string]any{
			"index": i, "id": call.id, "type": "function",
			"function": map[string]any{"name": "create_session", "arguments": string(args)},
		}}}, nil)
	}
	write(map[string]any{}, "tool_calls")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// Real launcher + real OMP against a loopback model fixture: one Buddy reply
// asks the model to call create_session twice in parallel. Both requests must
// produce their own named background tab with the requested model/effort and
// deliver their initial prompt exactly once, without stealing focus.
func TestCreateSessionParallel(t *testing.T) {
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
			if !strings.Contains(req.AllUser, "parallel-create-case") {
				fixtureReply(w, "BUDDY_IDLE")
				return
			}
			if afterTool {
				fixtureReply(w, "PARALLEL_CREATE_DONE")
			} else {
				fixtureParallelCreateSessionCalls(w)
			}
			return
		}
		if strings.Contains(req.AllUser, "TASK_PARALLEL_ALPHA_ONCE") {
			fixtureReply(w, "WORKER_ALPHA_DONE")
			return
		}
		if strings.Contains(req.AllUser, "TASK_PARALLEL_BETA_ONCE") {
			fixtureReply(w, "WORKER_BETA_DONE")
			return
		}
		fixtureReply(w, "UNEXPECTED_WORKER_REQUEST")
	}))
	defer server.Close()

	project := newSubProject(t, "create-session-parallel", server.URL, "")
	// beta must accept max so the second parallel tab can verify its exact effort.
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

	w.send("parallel-create-case")
	time.Sleep(150 * time.Millisecond)
	w.send("\r")

	var reqs []createSessionModelRecord
	gotAlpha, gotBeta := false, false
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		reqs = snapshot()
		gotAlpha, gotBeta = false, false
		for _, req := range reqs {
			if slices.Contains(req.Tools, "create_session") {
				continue
			}
			if strings.Contains(req.AllUser, "TASK_PARALLEL_ALPHA_ONCE") {
				gotAlpha = true
			}
			if strings.Contains(req.AllUser, "TASK_PARALLEL_BETA_ONCE") {
				gotBeta = true
			}
		}
		if gotAlpha && gotBeta {
			break
		}
	}
	if !gotAlpha || !gotBeta {
		t.Fatalf("parallel tabs did not both receive their initial task: alpha=%v beta=%v\nscreen:\n%s\nrequests: %+v", gotAlpha, gotBeta, w.compact(), snapshot())
	}
	w.has("PARALLEL_CREATE_DONE")
	time.Sleep(500 * time.Millisecond)
	reqs = snapshot()

	alphaRequests, betaRequests := 0, 0
	for _, req := range reqs {
		if slices.Contains(req.Tools, "create_session") {
			continue
		}
		if strings.Contains(req.AllUser, "TASK_PARALLEL_ALPHA_ONCE") {
			alphaRequests++
			if req.Model != "alpha" {
				t.Fatalf("alpha tab requested model %q, want alpha: %+v", req.Model, req)
			}
			if slices.Contains(req.Tools, "create_session") {
				t.Fatalf("alpha tab inherited Buddy toolset: %+v", req)
			}
		}
		if strings.Contains(req.AllUser, "TASK_PARALLEL_BETA_ONCE") {
			betaRequests++
			if req.Model != "beta" {
				t.Fatalf("beta tab requested model %q, want beta: %+v", req.Model, req)
			}
			if slices.Contains(req.Tools, "create_session") {
				t.Fatalf("beta tab inherited Buddy toolset: %+v", req)
			}
		}
		if !strings.Contains(req.AllUser, "TASK_PARALLEL_ALPHA_ONCE") && !strings.Contains(req.AllUser, "TASK_PARALLEL_BETA_ONCE") {
			t.Fatalf("unexpected worker request without either parallel task: %+v", req)
		}
	}
	if alphaRequests != 1 || betaRequests != 1 {
		t.Fatalf("initial tasks reached workers alpha=%d beta=%d, want exactly 1 each: %+v", alphaRequests, betaRequests, reqs)
	}
	if !strings.Contains(w.view(), "PARALLEL_CREATE_DONE") {
		t.Fatalf("create_session stole focus from Buddy:\n%s", w.compact())
	}

	dir, _ := workspaceDir(project.cwd)
	stateFile := filepath.Join(dir, "window-1.json")
	var saved checkpoint
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(80 * time.Millisecond) {
		saved = loadCheckpoint(stateFile)
		if len(saved.Tabs) == 3 && saved.Buddy != "" {
			break
		}
	}
	if len(saved.Tabs) != 3 || saved.Buddy == "" {
		t.Fatalf("checkpoint after parallel create_session = %+v\n%s", saved, w.compact())
	}
	names := map[string]bool{}
	for _, name := range saved.Names {
		names[name] = true
	}
	if !names["并行甲"] || !names["并行乙"] {
		t.Fatalf("checkpoint names = %v, want both parallel tab names: %+v", saved.Names, saved)
	}
}
