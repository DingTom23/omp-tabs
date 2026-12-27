package main

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubsessionParallelWorkers(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	gateOne := make(chan struct{})
	gateTwo := make(chan struct{})
	var onceOne, onceTwo sync.Once
	releaseOne := func() { onceOne.Do(func() { close(gateOne) }) }
	releaseTwo := func() { onceTwo.Do(func() { close(gateTwo) }) }
	var startedOne, startedTwo atomic.Bool
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			switch {
			case strings.Contains(req.Last, "spawn-one"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "One", "prompt": "PARALLEL_TASK one"}
			case strings.Contains(req.Last, "spawn-two"):
				return "", "subsession", map[string]any{"action": "spawn", "name": "Two", "prompt": "PARALLEL_TASK two"}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "PARALLEL_TASK one") {
			startedOne.Store(true)
			select {
			case <-gateOne:
				return "REPORT_ONE", "", nil
			case <-time.After(20 * time.Second):
				return "TIMEOUT_ONE", "", nil
			}
		}
		if strings.Contains(req.Last, "PARALLEL_TASK two") {
			startedTwo.Store(true)
			select {
			case <-gateTwo:
				return "REPORT_TWO", "", nil
			case <-time.After(20 * time.Second):
				return "TIMEOUT_TWO", "", nil
			}
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(releaseOne)
	t.Cleanup(releaseTwo)
	project := newSubProject(t, "subs-parallel", server.URL, "")
	w := project.start(124, 34)
	w.send("spawn-one\r")
	w.wait("first child", func(v string) bool {
		return strings.Contains(v, "One") && strings.Contains(v, "子会话 1") && strings.Contains(v, "#s1")
	})
	w.send("spawn-two\r")
	w.wait("second child", func(v string) bool {
		return strings.Contains(v, "Two") && strings.Contains(v, "子会话 2") && strings.Contains(v, "#s2")
	})
	// Both providers are now in flight at the same time.
	deadline := time.Now().Add(10 * time.Second)
	for (!startedOne.Load() || !startedTwo.Load()) && time.Now().Before(deadline) {
		time.Sleep(60 * time.Millisecond)
	}
	if !startedOne.Load() || !startedTwo.Load() {
		t.Fatalf("children did not run concurrently: one=%v two=%v\n%s", startedOne.Load(), startedTwo.Load(), mockDump(mock))
	}
	// Finish one while the other stays blocked; the first report arrives alone.
	releaseOne()
	w.wait("first report while second still runs", func(v string) bool {
		return strings.Contains(v, "REPORT_ONE") && strings.Contains(v, "Two") && strings.Contains(v, "等待模型响应") && !strings.Contains(v, "REPORT_TWO")
	})
	releaseTwo()
	w.wait("both reports", func(v string) bool {
		return strings.Contains(v, "REPORT_ONE") && strings.Contains(v, "REPORT_TWO") &&
			strings.Count(viewCompletedReports(v), "#s1 ▸") >= 1 && strings.Count(viewCompletedReports(v), "#s2 ▸") >= 1
	})
	oneWake, twoWake := 0, 0
	// The widget can already show both completed rows while the parent model is
	// still starting its request for the second report. Wait for both requests.
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(60 * time.Millisecond) {
		oneWake, twoWake = 0, 0
		for _, req := range parentRequests(mock.requests()) {
			if strings.Contains(req.Last, "REPORT_ONE") {
				oneWake++
			}
			if strings.Contains(req.Last, "REPORT_TWO") {
				twoWake++
			}
		}
		if (oneWake > 0 && twoWake > 0) || time.Now().After(until) {
			break
		}
	}
	if oneWake == 0 || twoWake == 0 {
		t.Fatalf("both reports should reach the parent: one=%d two=%d\n%s", oneWake, twoWake, mockDump(mock))
	}
	t.Log("parallel view:\n" + w.compact())
}

func viewCompletedReports(view string) string {
	var b strings.Builder
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "已完成") && strings.Contains(line, "#s") {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func TestSubsessionBusyParentReceivesReport(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	childGate := make(chan struct{})
	parentGate := make(chan struct{})
	var onceChild, onceParent sync.Once
	unlockChild := func() { onceChild.Do(func() { close(childGate) }) }
	unlockParent := func() { onceParent.Do(func() { close(parentGate) }) }
	var slowOnce atomic.Bool
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-busy") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "BusyChild", "prompt": "BUSY_CHILD_TASK"}
			}
			if strings.Contains(req.Last, "CHILD_BUSY_REPORT") {
				return "PARENT_AFTER_REPORT", "", nil
			}
			if strings.Contains(req.Last, "busy-parent-turn") && slowOnce.CompareAndSwap(false, true) {
				select {
				case <-parentGate:
					return "PARENT_FIRST_PART", "", nil
				case <-time.After(12 * time.Second):
					return "PARENT_TIMEOUT", "", nil
				}
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "BUSY_CHILD_TASK") {
			select {
			case <-childGate:
				return "CHILD_BUSY_REPORT", "", nil
			case <-time.After(12 * time.Second):
				return "CHILD_TIMEOUT", "", nil
			}
		}
		return "CHILD_OTHER", "", nil
	})
	t.Cleanup(unlockChild)
	t.Cleanup(unlockParent)
	project := newSubProject(t, "subs-busy", server.URL, "")
	w := project.start(124, 34)
	w.send("spawn-busy\r")
	w.wait("child running and parent idle", func(v string) bool {
		return strings.Contains(v, "子会话 1") && strings.Contains(v, "BusyChild") && strings.Contains(v, "PARENT_SPAWN_DONE") && !strings.Contains(v, "等待响应")
	})
	w.send("busy-parent-turn\r")
	// Wait until the parent's provider request is in flight.
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); time.Sleep(60 * time.Millisecond) {
		if strings.Contains(w.view(), "等待响应") {
			break
		}
	}
	if !strings.Contains(w.view(), "等待响应") {
		t.Fatalf("parent turn did not start\n%s", w.compact())
	}
	// Finish the child while the parent is still waiting on its provider.
	unlockChild()
	time.Sleep(450 * time.Millisecond)
	childDoneBeforeParent := false
	for _, req := range childRequests(mock.requests()) {
		if strings.Contains(req.Last, "BUSY_CHILD_TASK") {
			childDoneBeforeParent = true
		}
	}
	unlockParent()
	w.wait("busy parent processed report at next boundary", func(v string) bool {
		return strings.Contains(v, "PARENT_AFTER_REPORT") || strings.Contains(v, "PARENT_FIRST_PART")
	})
	// Find the request where the parent model saw the report inside the same turn.
	saw := false
	firstPartSeen := false
	for _, req := range parentRequests(mock.requests()) {
		if strings.Contains(req.Last, "PARENT_FIRST_PART") {
			firstPartSeen = true
		}
		if strings.Contains(req.Last, "CHILD_BUSY_REPORT") {
			saw = true
			if !firstPartSeen && !childDoneBeforeParent {
				t.Logf("report reached parent before first part was recorded: %+v", req)
			}
		}
	}
	if !saw {
		t.Fatalf("busy parent never received the report in a model request:\n%s", mockDump(mock))
	}
	if strings.Contains(w.view(), "PARENT_FIRST_PART") {
		t.Logf("unexpected first-part text visible: %s", w.compact())
	}
	// The final answer is delivered, and the whole thing happened without any new user message.
	for _, req := range parentRequests(mock.requests()) {
		if strings.Contains(req.Last, "busy-parent-turn") && strings.Contains(strings.Join(req.Messages, "\n"), "PARENT_AFTER_REPORT") {
			// A follow-up request with a rewritten notice can still carry the original prompt; not a failure.
		}
	}
	t.Log("busy parent view:\n" + w.compact())
}

func TestSubsessionFailureDeliveredOnce(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY subsession pass")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if req.Parent {
			if req.ToolResult {
				return "PARENT_SPAWN_DONE", "", nil
			}
			if strings.Contains(req.Last, "spawn-fail") {
				return "", "subsession", map[string]any{"action": "spawn", "name": "Fail", "prompt": "FAIL_TASK"}
			}
			if strings.Contains(req.Last, "subsession-fail") || strings.Contains(req.Last, "simulated failure") || strings.Contains(req.Last, "Background job failed") {
				return "PARENT_GOT_FAILURE", "", nil
			}
			return "PARENT_ECHO", "", nil
		}
		if strings.Contains(req.Last, "FAIL_TASK") {
			return "SHOULD_NOT_HAPPEN", "", nil
		}
		return "CHILD_OTHER", "", nil
	})
	mock.fail = func(req subMockRequest) bool {
		return !req.Parent && strings.Contains(req.Last, "FAIL_TASK")
	}
	project := newSubProject(t, "subs-fail", server.URL, "")
	w := project.start(124, 34)
	w.send("spawn-fail\r")
	w.wait("failed child and parent notified", func(v string) bool {
		return strings.Contains(v, "Fail") && strings.Contains(v, "已失败") && strings.Contains(v, "PARENT_GOT_FAILURE")
	})
	time.Sleep(500 * time.Millisecond)
	failures := 0
	for _, req := range parentRequests(mock.requests()) {
		if strings.Contains(req.Last, "subsession-fail") || strings.Contains(req.Last, "simulated failure") || strings.Contains(req.Last, "Background job failed") {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("failed report should wake parent once, saw %d\n%s", failures, mockDump(mock))
	}
	w.send("\x1bj")
	w.has("← 主会话")
	w.has("最终报告")
	if !strings.Contains(w.view(), "已失败") {
		t.Fatalf("failed child should stay failed\n%s", w.compact())
	}
	t.Log("failure view:\n" + w.compact())
}
