package main

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func reqsOf(m *subMock) []subMockRequest { return m.requests() }

func TestSubsessionSteerWhileRunning(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	gate := make(chan struct{})
	var release sync.Once
	unlock := func() { release.Do(func() { close(gate) }) }
	t.Cleanup(unlock)
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				if strings.Contains(req.Last, "relay-parent-steer") {
					return "PARENT_RELAY_DONE", "", nil
				}
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-gated") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "Gate", "prompt": "GATED_TASK for gate"}
			}
			if strings.Contains(req.Last, "relay-parent-steer") {
				return "", "subsession", map[string]any{"action": "send", "id": "s1", "message": "PARENT_STEER_MARKER"}
			}
			return "PARENT_ECHO", "", nil
		}
		if req.ToolResult {
			return "CHILD_OTHER", "", nil
		}
		if strings.Contains(req.Last, "GATED_TASK") {
			select {
			case <-gate:
			case <-time.After(25 * time.Second):
			}
			return "CHILD_FIRST_DONE", "", nil
		}
		if strings.Contains(req.Last, "USER_STEER_MARKER") || strings.Contains(req.Last, "PARENT_STEER_MARKER") {
			return "CHILD_AFTER_STEER", "", nil
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(unlock) // after server.Close was registered, so it runs first
	project := newSubProject(t, "subs-steer", server.URL, "")
	w := project.start(120, 34)
	w.send("spawn-gated\r")
	w.wait("running child", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "Gate") && strings.Contains(v, "#s1") &&
			(strings.Contains(v, "等待模型响应") || strings.Contains(v, "运行中"))
	})

	// Direct user message into the running child.
	w.send("\x1bj")
	w.has("← 主会话")
	w.send("USER_STEER_MARKER\r")
	w.wait("user steer queued", func(v string) bool {
		return strings.Contains(v, "USER_STEER_MARKER") && (strings.Contains(v, "下一步边界送达") || strings.Contains(v, "已送达"))
	})
	w.send("\x1b")
	w.has("子会话 1")

	// Parent model sends a message while the child still runs.
	w.send("relay-parent-steer\r")
	w.has("PARENT_RELAY_DONE")
	beforeRelease := len(mock.requests())
	unlock()
	w.wait("child completed after both steers", func(v string) bool {
		return strings.Contains(v, "CHILD_AFTER_STEER") && strings.Contains(v, "已完成")
	})
	// Parent is woken with the final report as well.
	w.wait("parent woke with final report", func(v string) bool {
		return strings.Contains(v, "CHILD_AFTER_STEER") && strings.Contains(v, "PARENT_ECHO")
	})
	var first, after []string
	for _, req := range childRequests(mock.requests()) {
		if strings.Contains(req.Last, "GATED_TASK") {
			first = req.Messages
			continue
		}
		after = append(after, strings.Join(req.Messages, "\n"))
	}
	if len(first) == 0 {
		t.Fatalf("no initial child request: %+v", mock.requests())
	}
	if strings.Contains(strings.Join(first, "\n"), "STEER_MARKER") {
		t.Fatalf("steering must not abort and replay inside the first request:\n%s", strings.Join(first, "\n"))
	}
	joined := strings.Join(after, "\n")
	if !strings.Contains(joined, "USER_STEER_MARKER") || !strings.Contains(joined, "PARENT_STEER_MARKER") {
		t.Fatalf("child model never received both steers in a later request:\n%s\nrequests=%+v", joined, mock.requests()[beforeRelease:])
	}
	w.send("\x1bj")
	w.has("最终报告")
	w.has("CHILD_AFTER_STEER")
	if !strings.Contains(w.view(), "主会话 → Gate") || !strings.Contains(w.view(), "你 → Gate") {
		t.Fatalf("child view should show both message directions\n%s", w.compact())
	}
	t.Log("steered child:\n" + w.compact())
}

func TestSubsessionStopAndResume(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	gate := make(chan struct{})
	var release sync.Once
	unlock := func() { release.Do(func() { close(gate) }) }
	t.Cleanup(unlock)
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-stop") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "Gate", "prompt": "GATED_TASK to stop"}
			}
			if strings.Contains(req.Last, "已停止") {
				return "PARENT_GOT_CANCEL", "", nil
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "AFTER_STOP_MARKER") {
			return "CHILD_AFTER_STOP", "", nil
		}
		if strings.Contains(req.Last, "GATED_TASK") {
			select {
			case <-gate:
			case <-time.After(25 * time.Second):
			}
			return "CHILD_SHOULD_NOT_FINISH", "", nil
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(unlock) // after server.Close was registered, so it runs first
	project := newSubProject(t, "subs-stop", server.URL, "")
	w := project.start(120, 34)
	w.send("spawn-stop\r")
	w.wait("running child", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "Gate") && strings.Contains(v, "#s1")
	})
	w.wait("parent paused on gated child", func(v string) bool {
		return strings.Contains(v, "等待模型响应") || strings.Contains(v, "Waiting for background")
	})
	t.Log("parent while child waits:\n" + w.compact())
	w.send("\x1bj")
	w.has("■ 停止")
	clickView(t, w, "■ 停止")
	w.wait("cancelled in child view", func(v string) bool {
		return strings.Contains(v, "已取消") && strings.Contains(v, "上下文已保留")
	})
	// The cancelled result is delivered to the parent once and wakes it, even
	// while the child view covers the parent transcript.
	wokeCancel := false
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(80 * time.Millisecond) {
		for _, req := range parentRequests(mock.requests()) {
			if strings.Contains(req.Last, "已停止") {
				wokeCancel = true
				break
			}
		}
		if wokeCancel {
			break
		}
	}
	if !wokeCancel {
		t.Fatalf("cancelled report did not reach the parent model: %+v", reqsOf(mock))
	}
	// Continue in the same context from the child composer.
	w.send("AFTER_STOP_MARKER\r")
	w.wait("resumed after cancel", func(v string) bool {
		return strings.Contains(v, "CHILD_AFTER_STOP") && strings.Contains(v, "已完成")
	})
	cancelWakes, follow := 0, -1
	reqs := mock.requests()
	for i, req := range reqs {
		if req.Parent && strings.Contains(req.Last, "已停止") {
			cancelWakes++
		}
		if !req.Parent && strings.Contains(req.Last, "AFTER_STOP_MARKER") {
			follow = i
		}
	}
	if cancelWakes != 1 {
		t.Fatalf("cancelled report should wake the parent once, saw %d: %+v", cancelWakes, parentRequests(reqs))
	}
	if follow < 0 || !strings.Contains(strings.Join(reqs[follow].Messages, "\n"), "GATED_TASK to stop") {
		t.Fatalf("follow-up after cancellation lost the earlier context: %+v", reqs)
	}
	// Leave the gate closed: the aborted request must not resurrect the old turn.
	time.Sleep(500 * time.Millisecond)
	if strings.Contains(w.view(), "CHILD_SHOULD_NOT_FINISH") {
		t.Fatalf("late response from the cancelled request leaked into the view\n%s", w.compact())
	}
	w.send("\x1b")
	w.wait("back at parent", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "CHILD_AFTER_STOP") && !strings.Contains(v, "← 主会话")
	})
	t.Log("after stop and resume:\n" + w.compact())
}

func TestSubsessionChildMessagesParent(t *testing.T) {
	testChildMessagesParent(t, "")
}

func TestSubsessionPrivateMessagesParent(t *testing.T) {
	testChildMessagesParent(t, "task:\n  crossInstance: false\n")
}

func testChildMessagesParent(t *testing.T, config string) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-ping") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "Ping", "prompt": "PING_TASK run"}
			}
			if strings.Contains(req.Last, "CHILD_PING_MSG") {
				return "PARENT_GOT_PING", "", nil
			}
			return "PARENT_ECHO", "", nil
		}
		if req.ToolResult {
			return "CHILD_PING_FINAL", "", nil
		}
		if strings.Contains(req.Last, "PING_TASK") {
			return "", "message_session", map[string]any{"message": "CHILD_PING_MSG from the child", "mode": "steer"}
		}
		return "CHILD_OTHER", "", nil
	})
	project := newSubProject(t, "subs-ping", server.URL, config)
	w := project.start(120, 34)
	w.send("spawn-ping\r")
	w.wait("child messaged and parent woke", func(v string) bool {
		return strings.Contains(v, "CHILD_PING_MSG from the child") &&
			strings.Contains(v, "PARENT_GOT_PING") &&
			strings.Contains(v, "CHILD_PING_FINAL") &&
			strings.Contains(v, "已完成")
	})
	// Native OMP IRC shows an incoming message immediately, then wakes the
	// model after its short idle debounce; wait for the wake request carrying
	// the final report before counting deliveries.
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(60 * time.Millisecond) {
		found := false
		for _, req := range parentRequests(mock.requests()) {
			if strings.Contains(req.Last, "CHILD_PING_FINAL") {
				found = true
				break
			}
		}
		if found || time.Now().After(until) {
			break
		}
	}
	reqs := mock.requests()
	pingSeen, reportSeen := 0, 0
	for _, req := range parentRequests(reqs) {
		if strings.Contains(req.Last, "CHILD_PING_MSG from the child") {
			pingSeen++
			if config != "" && !strings.Contains(req.Last, "Message from subsession") {
				t.Fatalf("private delivery expected when AgentMesh is off: %s", req.Last)
			}
		}
		if strings.Contains(req.Last, "CHILD_PING_FINAL") {
			reportSeen++
			joined := strings.Join(req.Messages, "\n")
			if strings.Contains(joined, "message_session\"") {
				// Only the final answer and the explicit message should reach
				// the parent, never the child's internal tool call history.
				for _, line := range strings.Split(joined, "\n") {
					if strings.HasPrefix(line, "assistant: ") && strings.Contains(line, "message_session") {
						t.Fatalf("child internal tool call leaked into parent context:\n%s", joined)
					}
				}
			}
		}
	}
	if pingSeen == 0 {
		t.Fatalf("parent model never received the child message: %+v", parentRequests(reqs))
	}
	if reportSeen != 1 {
		t.Fatalf("final report should be delivered once, saw %d parent wake requests: %+v", reportSeen, parentRequests(reqs))
	}
	w.send("\x1bj")
	w.has("最终报告")
	w.has("CHILD_PING_FINAL")
	if !strings.Contains(w.view(), "Ping → 主会话") || !strings.Contains(w.view(), "已送达主会话") {
		t.Fatalf("child view should show its outgoing message\n%s", w.compact())
	}
	t.Log("parent after ping:\n" + w.compact())
}
