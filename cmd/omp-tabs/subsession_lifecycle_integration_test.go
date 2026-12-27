package main

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubsessionClearAndNewIsolation(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	oldGate := make(chan struct{})
	var release sync.Once
	unlock := func() { release.Do(func() { close(oldGate) }) }
	var oldCanceled atomic.Bool
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			switch {
			case strings.Contains(req.Last, "spawn-clear"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "ClearMe", "prompt": "CLEAR_TASK one"}
			case strings.Contains(req.Last, "spawn-old"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "OldChild", "prompt": "OLD_TASK gated"}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "CLEAR_TASK") {
			return "CLEAR_REPORT_ONE", "", nil
		}
		if strings.Contains(req.Last, "OLD_TASK") {
			select {
			case <-oldGate:
				return "OLD_STALE_REPORT", "", nil
			case <-req.Done:
				oldCanceled.Store(true)
				return "", "", nil
			case <-time.After(20 * time.Second):
				return "OLD_TIMEOUT", "", nil
			}
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(unlock) // registered after server.Close so it runs first
	project := newSubProject(t, "subs-life", server.URL, "")
	w := project.start(120, 34)
	w.send("spawn-clear\r")
	w.wait("first report", func(v string) bool {
		return strings.Contains(v, "CLEAR_REPORT_ONE") && strings.Contains(v, "子会话 1")
	})

	// /clear removes the subsessions from this conversation; old reports must
	// not return on the next request.
	w.send("/clear\r")
	w.wait("widget gone after clear", func(v string) bool {
		return !strings.Contains(v, "子会话 1") && !strings.Contains(v, "CLEAR_REPORT_ONE") && !strings.Contains(v, "#s1")
	})
	w.send("after-clear\r")
	w.has("PARENT_ECHO")
	for _, req := range parentRequests(mock.requests()) {
		if strings.Contains(req.Last, "after-clear") && strings.Contains(strings.Join(req.Messages, "\n"), "CLEAR_REPORT_ONE") {
			t.Fatalf("cleared conversation leaked an old subsession report into a new request:\n%s", strings.Join(req.Messages, "\n"))
		}
	}

	// /new while a child is running: the old worker is stopped, and its late
	// result never enters the new conversation.
	w.send("spawn-old\r")
	w.wait("old child running", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "OldChild") && strings.Contains(v, "#s2")
	})
	time.Sleep(300 * time.Millisecond)
	w.send("/new\r")
	w.wait("new conversation without old subsessions", func(v string) bool {
		return !strings.Contains(v, "子会话 1") && !strings.Contains(v, "OldChild") && !strings.Contains(v, "#s2")
	})
	deadline := time.Now().Add(4 * time.Second)
	for !oldCanceled.Load() && time.Now().Before(deadline) {
		time.Sleep(80 * time.Millisecond)
	}
	oldChildStopped := oldCanceled.Load()
	unlock()
	time.Sleep(1200 * time.Millisecond)
	if strings.Contains(w.view(), "OLD_STALE_REPORT") {
		t.Fatalf("old child report appeared in the new conversation\n%s", w.compact())
	}
	before := len(mock.requests())
	w.send("new-session-ping\r")
	w.has("PARENT_ECHO")
	for _, req := range mock.requests()[before:] {
		if !req.Parent {
			continue
		}
		if strings.Contains(strings.Join(req.Messages, "\n"), "OLD_STALE_REPORT") || strings.Contains(req.Last, "OLD_STALE_REPORT") {
			t.Fatalf("old child report reached the new conversation's model:\n%s", strings.Join(req.Messages, "\n"))
		}
	}
	if !oldChildStopped {
		t.Errorf("old child process was not stopped when /new replaced the parent conversation")
	}
	t.Log("after new:\n" + w.compact())
}

func TestSubsessionTabCloseStopsChild(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	gate := make(chan struct{})
	var release sync.Once
	unlock := func() { release.Do(func() { close(gate) }) }
	var childStarted, childCanceled atomic.Bool
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-close") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "CloseChild", "prompt": "CLOSE_TASK wait"}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "CLOSE_TASK") {
			childStarted.Store(true)
			select {
			case <-gate:
				return "CLOSE_LATE_REPORT", "", nil
			case <-req.Done:
				childCanceled.Store(true)
				return "", "", nil
			case <-time.After(15 * time.Second):
				return "CLOSE_TIMEOUT", "", nil
			}
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(unlock)
	project := newSubProject(t, "subs-close", server.URL, "")
	w := project.start(120, 34)
	// Closing the last tab exits the launcher. Keep an identifiable
	// conversation open to check that it never receives the late report.
	w.send("keep-open\r")
	w.has("PARENT_ECHO")
	w.send("\x1bt")
	w.wait("second tab ready", func(v string) bool {
		return strings.Count(strings.Split(v, "\n")[0], "×") == 2 &&
			strings.Contains(v, "Local Probe") && !strings.Contains(v, "PARENT_ECHO")
	})
	w.send("spawn-close\r")
	w.wait("running child", func(v string) bool {
		return childStarted.Load() && strings.Contains(v, "子会话 1") && strings.Contains(v, "CloseChild") && strings.Contains(v, "#s1")
	})
	w.send("\x1bw")
	w.wait("close asks again because a job is running", func(v string) bool {
		return strings.Contains(v, "再点") || strings.Contains(v, "任务中")
	})
	w.send("\x1bw")
	w.wait("parent closed and original tab restored", func(v string) bool {
		return strings.Contains(v, "PARENT_ECHO") && !strings.Contains(v, "CloseChild") && !strings.Contains(v, "子会话 1")
	})
	deadline := time.Now().Add(8 * time.Second)
	for !childCanceled.Load() && time.Now().Before(deadline) {
		time.Sleep(80 * time.Millisecond)
	}
	if !childCanceled.Load() {
		t.Fatalf("closing the parent tab did not stop the child process: %s", mockDump(mock))
	}
	unlock()
	time.Sleep(500 * time.Millisecond)
	if strings.Contains(w.view(), "CLOSE_LATE_REPORT") {
		t.Fatalf("late child report appeared after closing the parent tab\n%s", w.compact())
	}
}

func TestSubsessionParentEscDoesNotRestart(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	childGate := make(chan struct{})
	parentGate := make(chan struct{})
	var releaseChild, releaseParent sync.Once
	unlockChild := func() { releaseChild.Do(func() { close(childGate) }) }
	unlockParent := func() { releaseParent.Do(func() { close(parentGate) }) }
	var slowOnce atomic.Bool
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-esc") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "EscChild", "prompt": "ESC_TASK wait"}
			}
			if strings.Contains(req.Last, "parent-slow") && slowOnce.CompareAndSwap(false, true) {
				select {
				case <-parentGate:
					return "PARENT_SLOW_FINISHED", "", nil
				case <-time.After(12 * time.Second):
					return "PARENT_SLOW_TIMEOUT", "", nil
				}
			}
			if strings.Contains(req.Last, "after-esc") {
				return "PARENT_AFTER_ESC", "", nil
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "ESC_TASK") {
			select {
			case <-childGate:
				return "ESC_CHILD_DONE", "", nil
			case <-req.Done:
				return "", "", nil
			case <-time.After(12 * time.Second):
				return "ESC_CHILD_TIMEOUT", "", nil
			}
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(unlockChild)
	t.Cleanup(unlockParent)
	project := newSubProject(t, "subs-esc", server.URL, "")
	w := project.start(120, 34)
	w.send("spawn-esc\r")
	w.wait("child running and parent idle", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "EscChild") && strings.Contains(v, "PARENT_SPAWN_DONE") && !strings.Contains(v, "等待响应")
	})
	time.Sleep(250 * time.Millisecond)
	w.send("parent-slow\r")
	// Wait until the parent's provider request is actually in flight.
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); time.Sleep(80 * time.Millisecond) {
		if strings.Contains(w.view(), "等待响应") {
			break
		}
	}
	if !strings.Contains(w.view(), "等待响应") {
		t.Fatalf("parent request did not start\n%s", w.compact())
	}
	// User stops the parent's current turn; the child keeps running.
	w.send("\x1b")
	w.wait("parent stopped and idle", func(v string) bool {
		return !strings.Contains(v, "等待响应") && !strings.Contains(v, "PARENT_SLOW_FINISHED")
	})
	stoppedAt := len(mock.requests())
	unlockChild()
	// Let the child finish and its wrapper deliver the result.
	time.Sleep(1800 * time.Millisecond)
	for _, req := range mock.requests()[stoppedAt:] {
		if req.Parent && len(req.Tools) > 0 {
			t.Fatalf("a parent model request started after the user stopped it: %+v", req)
		}
	}
	if strings.Contains(w.view(), "PARENT_ECHO") && !strings.Contains(w.view(), "after-esc") {
		t.Fatalf("late report restarted the stopped parent\n%s", w.compact())
	}
	w.send("\x1bj")
	time.Sleep(250 * time.Millisecond)
	childView := w.compact()
	if !strings.Contains(childView, "已取消") || !strings.Contains(childView, "已保存") && !strings.Contains(childView, "上下文") {
		t.Fatalf("cancelling the parent's turn should cancel, not fail, its live child:\n%s", childView)
	}
	t.Log("child after parent Esc:\n" + childView)
	w.send("\x1b")
	time.Sleep(150 * time.Millisecond)
	// Clear any prompt OMP restored to the editor, then resume explicitly.
	w.send("\x15")
	time.Sleep(120 * time.Millisecond)
	w.send("after-esc\r")
	w.has("PARENT_AFTER_ESC")
	var resumed *subMockRequest
	for _, req := range mock.requests()[stoppedAt:] {
		if req.Parent && strings.Contains(req.Last, "after-esc") {
			copy := req
			resumed = &copy
		}
	}
	if resumed == nil {
		t.Fatalf("no request after explicit resume: %+v", mock.requests()[stoppedAt:])
	}
	for _, req := range mock.requests()[stoppedAt:] {
		if req.Parent && strings.Contains(req.Last, "Background job") && strings.Contains(req.Last, "ESC_CHILD_DONE") {
			t.Fatalf("late report auto-woke the parent after Esc: %+v", req)
		}
	}
	t.Logf("held report in next explicit request: %v\n%s", strings.Contains(strings.Join(resumed.Messages, "\n"), "ESC_CHILD_DONE"), w.compact())
}
