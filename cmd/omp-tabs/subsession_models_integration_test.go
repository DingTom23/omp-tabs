package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSubsessionModelAndEffort(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if strings.Contains(req.Last, "What is 17 times 23") {
			return "40", "", nil
		}
		if req.Parent {
			if req.ToolResult {
				return "PARENT_RESULT_SEEN", "", nil
			}
			switch {
			case strings.Contains(req.Last, "spawn inherit"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "Inherit", "prompt": "CHILD_TASK inherit"}
			case strings.Contains(req.Last, "spawn effort"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "EffortOnly", "prompt": "CHILD_TASK effort", "reasoning_effort": "low"}
			case strings.Contains(req.Last, "spawn model"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "ModelOnly", "prompt": "CHILD_TASK model", "model": "local-fixture/beta"}
			case strings.Contains(req.Last, "spawn both"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "Both", "prompt": "CHILD_TASK both", "model": "local-fixture/beta", "reasoning_effort": "low"}
			case strings.Contains(req.Last, "spawn auto"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "Auto", "prompt": "CHILD_TASK auto", "reasoning_effort": "auto"}
			case strings.Contains(req.Last, "spawn bad effort"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "BadEffort", "prompt": "CHILD_TASK bad-effort", "model": "local-fixture/beta", "reasoning_effort": "xhigh"}
			case strings.Contains(req.Last, "spawn bad model"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "BadModel", "prompt": "CHILD_TASK bad-model", "model": "local-fixture/missing"}
			}
			return "PARENT_ECHO", "", nil
		}
		for _, token := range []string{"inherit", "effort", "model", "both", "auto"} {
			if strings.Contains(req.Last, "CHILD_TASK "+token) {
				return "DONE_" + token, "", nil
			}
		}
		return "CHILD_OTHER", "", nil
	})
	project := newSubProject(t, "subs-models", server.URL, "")
	// Even with the parent's Administrator tools enabled, a subsession must
	// never receive them: it runs stock OMP without omp-tabs' host extension.
	if err := os.WriteFile(filepath.Join(project.agent, "omp-tabs.yml"), []byte("admin: {mode: bypass}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	w := project.start(124, 36)
	spawn := func(prompt, id, token string, n int) {
		t.Helper()
		w.send(prompt + "\r")
		w.wait("subsession "+id+" visible", func(v string) bool {
			return strings.Contains(v, "#"+id) && strings.Contains(v, "子会话 "+fmt.Sprint(n))
		})
		w.wait("report "+token, func(v string) bool {
			return strings.Contains(v, "DONE_"+token) || (id == "s5" && strings.Contains(v, "auto →"))
		})
		time.Sleep(150 * time.Millisecond)
	}
	spawn("spawn inherit", "s1", "inherit", 1)
	spawn("spawn effort", "s2", "effort", 2)
	spawn("spawn model", "s3", "model", 3)
	spawn("spawn both", "s4", "both", 4)
	w.send("spawn auto\r")
	w.wait("auto subsession visible", func(v string) bool {
		return strings.Contains(v, "#s5") && strings.Contains(v, "子会话 5") && strings.Contains(v, "auto →")
	})
	// Wait for the auto child's real task request to finish and report.
	autoDone := false
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(80 * time.Millisecond) {
		for _, req := range childRequests(mock.requests()) {
			if strings.Contains(req.Last, "CHILD_TASK auto") {
				autoDone = true
			}
		}
		if autoDone {
			break
		}
	}
	if !autoDone {
		t.Fatalf("auto subsession never reached the model: %+v", childRequests(mock.requests()))
	}
	time.Sleep(250 * time.Millisecond)

	// Two failures: unsupported effort must not clamp; missing model must not
	// fall back. Neither creates a child or widget row. Each prompt waits for
	// its own tool result so the second is not folded into the first turn.
	waitToolError := func(needle string) bool {
		for until := time.Now().Add(25 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
			for _, req := range parentRequests(mock.requests()) {
				if req.ToolResult && strings.Contains(req.ToolText, needle) {
					return true
				}
			}
		}
		return false
	}
	w.send("spawn bad effort\r")
	badEffort := waitToolError("xhigh")
	if !badEffort {
		t.Fatalf("unsupported effort was not returned to the parent model\n%s", mockDump(mock))
	}
	w.send("spawn bad model\r")
	badModel := waitToolError("missing")
	if !badModel {
		t.Fatalf("missing model error was not returned to the parent model\n%s", mockDump(mock))
	}
	for _, req := range parentRequests(mock.requests()) {
		if req.ToolResult && strings.Contains(req.ToolText, "xhigh") && !strings.Contains(req.ToolText, "low, high") {
			t.Fatalf("unsupported effort error should list supported levels: %s", req.ToolText)
		}
		if req.ToolResult && strings.Contains(req.ToolText, "missing") && !strings.Contains(req.ToolText, "local-fixture/missing") {
			t.Fatalf("missing model error should name the requested model: %s", req.ToolText)
		}
	}
	if !strings.Contains(w.view(), "子会话 5") || strings.Contains(w.view(), "#s6") {
		t.Fatalf("failed spawns must not create subsessions\n%s", w.compact())
	}

	// Check the actual provider requests: model identity, effort, and no fallback.
	findChild := func(token string) *subMockRequest {
		for _, req := range childRequests(mock.requests()) {
			if strings.Contains(req.Last, "CHILD_TASK "+token) {
				copy := req
				return &copy
			}
		}
		return nil
	}
	expect := []struct {
		token, model, effort string
	}{
		{"inherit", "alpha", "high"},
		{"effort", "alpha", "low"},
		{"model", "beta", "high"},
		{"both", "beta", "low"},
	}
	for _, e := range expect {
		req := findChild(e.token)
		if req == nil {
			t.Fatalf("no child request for %s\n%s", e.token, mockDump(mock))
		}
		if req.Model != e.model || req.Effort != e.effort {
			t.Errorf("%s used model=%q effort=%q, want %q/%q", e.token, req.Model, req.Effort, e.model, e.effort)
		}
	}
	auto := findChild("auto")
	if auto == nil || auto.Model != "alpha" {
		t.Fatalf("auto child request missing or wrong model: %+v", auto)
	}
	if auto.Effort != "low" && auto.Effort != "medium" && auto.Effort != "high" {
		t.Fatalf("auto child request had unexpected effort %q", auto.Effort)
	}
	if findChild("bad-effort") != nil || findChild("bad-model") != nil {
		t.Fatalf("a failed spawn reached a model:\n%s", mockDump(mock))
	}
	// The parent kept its own model and effort throughout. Before the first
	// subsession native task is still available; once a subsession exists the
	// main session delegates through subsession only, with no native task.
	parentHasAdmin := false
	var parentWithSubsession []subMockRequest
	for _, req := range parentRequests(mock.requests()) {
		if len(req.Tools) > 0 && strings.Contains(strings.Join(req.Tools, ","), "subsession") {
			parentWithSubsession = append(parentWithSubsession, req)
			if req.Model == "alpha" && req.Effort != "high" {
				t.Fatalf("parent effort changed unexpectedly: %q", req.Effort)
			}
			if req.Model != "alpha" {
				t.Fatalf("parent model changed unexpectedly: %q", req.Model)
			}
			for _, name := range req.Tools {
				if name == "admin_run" {
					parentHasAdmin = true
				}
			}
		}
	}
	if len(parentWithSubsession) == 0 {
		t.Fatalf("parent never saw the subsession tool")
	}
	lastParent := parentWithSubsession[len(parentWithSubsession)-1]
	if strings.Contains(strings.Join(lastParent.Tools, ","), ",task,") || slices.Contains(lastParent.Tools, "task") {
		t.Fatalf("native task tool should be hidden in the main session once subsessions exist: %v", lastParent.Tools)
	}
	if !parentHasAdmin {
		t.Fatalf("parent should still have its configured Administrator tools")
	}
	// Child processes are stock OMP with only the private bridge: no omp-tabs
	// administrator or terminal tools, no nested subsession tool.
	for _, req := range childRequests(mock.requests()) {
		for _, name := range req.Tools {
			switch name {
			case "admin_run", "shell_open", "shell_send", "shell_read", "shell_close", "subsession":
				t.Fatalf("child exposed forbidden tool %q: %v", name, req.Tools)
			}
		}
		if !strings.Contains(strings.Join(req.Tools, ","), "message_session") {
			t.Fatalf("child bridge tool missing: %v", req.Tools)
		}
	}
	t.Log("model matrix view:\n" + w.compact())
	t.Log(mockDump(mock))
}

func mockDump(m *subMock) string {
	var b strings.Builder
	for _, req := range m.requests() {
		role := "child"
		if req.Parent {
			role = "parent"
		}
		last, tool := strings.ReplaceAll(req.Last, "\n", " "), strings.ReplaceAll(req.ToolText, "\n", " ")
		if len(last) > 240 {
			last = last[len(last)-240:]
		}
		if len(tool) > 220 {
			tool = tool[:220]
		}
		b.WriteString(role + " model=" + req.Model + " effort=" + req.Effort + " last=" + last + " tool=" + tool + "\n")
	}
	return b.String()
}
