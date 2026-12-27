package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSubsessionInheritAutoEffort(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if strings.Contains(req.Last, "What is 17 times 23") {
			return "40", "", nil
		}
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-auto-inherit") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "AutoInherit", "prompt": "CHILD_TASK auto-inherit"}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "CHILD_TASK auto-inherit") {
			return "DONE_AUTO_INHERIT", "", nil
		}
		return "CHILD_OTHER", "", nil
	})
	project := newSubProject(t, "subs-auto", server.URL, "")
	config := filepath.Join(project.agent, "config.yml")
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(strings.Replace(string(data), "defaultThinkingLevel: high", "defaultThinkingLevel: auto", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	w := project.start(124, 34)
	w.send("spawn-auto-inherit\r")
	w.wait("auto child visible", func(v string) bool {
		return strings.Contains(v, "AutoInherit") && strings.Contains(v, "auto →") && strings.Contains(v, "#s1")
	})
	w.wait("auto child report", func(v string) bool { return strings.Contains(v, "DONE_AUTO_INHERIT") })
	var child *subMockRequest
	for _, req := range childRequests(mock.requests()) {
		if strings.Contains(req.Last, "CHILD_TASK auto-inherit") {
			copy := req
			child = &copy
		}
	}
	if child == nil || child.Model != "alpha" {
		t.Fatalf("auto child request missing: %+v", child)
	}
	if child.Effort != "low" && child.Effort != "medium" && child.Effort != "high" {
		t.Fatalf("auto child request carried unexpected effort %q", child.Effort)
	}
	// The run really was configured as auto, not pinned to its resolved level.
	if !strings.Contains(w.view(), "auto →") {
		t.Fatalf("UI does not show configured auto\n%s", w.compact())
	}
	t.Log("auto-inherit view:\n" + w.compact())
}

func TestSubsessionResumeAfterRestart(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-persist") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "Persist", "prompt": "PERSIST_TASK first"}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "PERSIST_FOLLOWUP") {
			return "PERSIST_SECOND", "", nil
		}
		if strings.Contains(req.Last, "PERSIST_TASK") {
			return "PERSIST_REPORT", "", nil
		}
		return "CHILD_OTHER", "", nil
	})
	project := newSubProject(t, "subs-resume", server.URL, "")
	w := project.start(124, 34)
	w.send("spawn-persist\r")
	w.wait("report before restart", func(v string) bool {
		return strings.Contains(v, "PERSIST_REPORT") && strings.Contains(v, "子会话 1") && strings.Contains(v, "已完成")
	})
	beforeRestart := len(mock.requests())
	w.stop()

	w = project.start(124, 34)
	w.wait("history restored after restart", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "Persist") && strings.Contains(v, "已完成") && strings.Contains(v, "#s1")
	})
	// Restoring the parent must not silently start another child turn.
	time.Sleep(500 * time.Millisecond)
	for _, req := range mock.requests()[beforeRestart:] {
		if !req.Parent {
			t.Fatalf("restore started a child request: %+v", req)
		}
	}
	w.send("\x1bj")
	w.has("← 主会话")
	w.has("最终报告")
	w.has("PERSIST_REPORT")
	// Ask the restored child for more work: it reloads the same OMP session.
	before := len(mock.requests())
	w.send("PERSIST_FOLLOWUP\r")
	w.wait("continued after restart", func(v string) bool {
		return strings.Contains(v, "PERSIST_SECOND") && strings.Contains(v, "最终报告") && strings.Contains(v, "已完成")
	})
	var follow *subMockRequest
	for _, req := range mock.requests()[before:] {
		if !req.Parent && strings.Contains(req.Last, "PERSIST_FOLLOWUP") {
			copy := req
			follow = &copy
		}
	}
	if follow == nil {
		t.Fatalf("restored child never reached the model: %+v", mock.requests()[before:])
	}
	joined := strings.Join(follow.Messages, "\n")
	if !strings.Contains(joined, "PERSIST_TASK first") || !strings.Contains(joined, "PERSIST_REPORT") {
		t.Fatalf("restored child lost its previous context:\n%s", joined)
	}
	if follow.Model != "alpha" || follow.Effort != "high" {
		t.Fatalf("restored child changed model/effort: %s/%s", follow.Model, follow.Effort)
	}
	t.Log("restored child view:\n" + w.compact())
}
