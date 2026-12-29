package main

import (
	"os"
	"strings"
	"testing"
)

func TestSubsessionApproval(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-approval") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "WinFix", "prompt": "NEED_APPROVAL_TASK run echo"}
			}
			if strings.Contains(req.Last, "spawn-deny") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "DenyFix", "prompt": "DENY_TASK run echo"}
			}
			return "PARENT_ECHO", "", nil
		}
		if req.ToolResult {
			if strings.Contains(req.ToolText, "APPROVED_OUTPUT") {
				return "CHILD_APPROVAL_FINISHED", "", nil
			}
			return "CHILD_DENIED_FINISHED", "", nil
		}
		if strings.Contains(req.Last, "NEED_APPROVAL_TASK") {
			return "", "bash", map[string]any{"command": "echo APPROVED_OUTPUT"}
		}
		if strings.Contains(req.Last, "DENY_TASK") {
			return "", "bash", map[string]any{"command": "echo SHOULD_NOT_RUN"}
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("approval requests:\n" + mockDump(mock))
		}
	})
	extra := "tools:\n  approvalMode: always-ask\n  approval:\n    subsession: allow\n    message_session: allow\n    read: allow\n    task: allow\n"
	project := newSubProject(t, "subs-approval", server.URL, extra)
	w := project.start(120, 36)
	w.send("spawn-approval\r")
	w.wait("waiting for approval in parent", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "WinFix") && strings.Contains(v, "等待批准")
	})
	w.send("\x1bj")
	w.has("需要你的批准")
	w.has("Allow tool: bash")
	w.has("echo APPROVED_OUTPUT")
	w.has("[ 允许 ]")
	t.Log("approval prompt:\n" + w.compact())
	clickView(t, w, "[ 允许 ]")
	w.wait("approved child completed", func(v string) bool {
		return strings.Contains(v, "CHILD_APPROVAL_FINISHED") && strings.Contains(v, "已完成")
	})
	ran := false
	for _, req := range childRequests(mock.requests()) {
		if strings.Contains(req.ToolText, "APPROVED_OUTPUT") {
			ran = true
		}
		if strings.Contains(strings.Join(req.Messages, "\n"), "SHOULD_NOT_RUN") {
			t.Fatalf("denied command appeared before denial test: %+v", req)
		}
	}
	if !ran {
		t.Fatalf("approved bash tool did not run in the child: %+v", childRequests(mock.requests()))
	}

	// Deny path: the child receives the denial and never executes the command.
	w.send("\x1b")
	w.has("子会话 1")
	w.send("spawn-deny\r")
	w.wait("second child waiting", func(v string) bool {
		return strings.Contains(v, "子会话 2") && strings.Contains(v, "DenyFix") && strings.Contains(v, "等待批准")
	})
	w.send("\x1bj") // cycles to the next subsession
	w.has("需要你的批准")
	w.has("echo SHOULD_NOT_RUN")
	clickView(t, w, "[ 拒绝 ]")
	w.wait("denied child completed", func(v string) bool {
		return strings.Contains(v, "CHILD_DENIED_FINISHED") && strings.Contains(v, "已完成")
	})
	for _, req := range childRequests(mock.requests()) {
		if strings.Contains(req.ToolText, "SHOULD_NOT_RUN") {
			t.Fatalf("denied command ran in the child: %+v", req)
		}
	}
	t.Log("denied child:\n" + w.compact())
}
