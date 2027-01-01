package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBuddyHookBackTriggerIntegration drives the real OMP release in an
// isolated profile: Buddy assigns a task to background tab #1 through the
// native message_session tool, the worker completes it, and its hook-back
// receipt reaches Buddy through AgentMesh and wakes Buddy's own model.
func TestBuddyHookBackTriggerIntegration(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY integration pass with a real omp.exe")
	}
	hasTool := func(req subMockRequest, name string) bool {
		for _, tool := range req.Tools {
			if tool == name {
				return true
			}
		}
		return false
	}
	isBuddyReq := func(req subMockRequest) bool {
		return hasTool(req, "message_session") && !hasTool(req, "bash")
	}
	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		if isBuddyReq(req) {
			if strings.Contains(req.Last, "[omp-tabs hook-back]") {
				return "BUDDY_GOT_RECEIPT", "", nil
			}
			if strings.Contains(req.Last, "BUDDY_HOOKBACK") {
				if req.ToolResult {
					return "BUDDY_DISPATCHED", "", nil
				}
				return "", "message_session", map[string]any{
					"target":  "#1",
					"message": "WORKER_HOOKBACK_TASK fix the fixture file",
					"mode":    "aside",
				}
			}
			return "BUDDY_IDLE", "", nil
		}
		if strings.Contains(req.Last, "WORKER_HOOKBACK_TASK") {
			return "WORKER_DONE_FIXED typed the fixture and verified it", "", nil
		}
		return "WORKER_IDLE", "", nil
	})
	project := newSubProject(t, "buddy-hookback", server.URL, "")
	w := project.start(120, 36)

	// Opening Buddy through the real /buddy command leaves the first tab live
	// as background tab #1 for the relay's ephemeral #N target.
	w.send("/buddy\r")
	w.wait("Buddy tab opened", func(v string) bool {
		header := strings.Split(v, "\n")[0]
		return strings.Contains(header, "Buddy") && strings.Contains(header, "◇")
	})
	// Let the new Buddy OMP process join AgentMesh before dispatching.
	time.Sleep(1200 * time.Millisecond)
	w.send("BUDDY_HOOKBACK\r")

	var workerSeen, receiptSeen bool
	deadline := time.Now().Add(30 * time.Second)
	for {
		workerSeen, receiptSeen = false, false
		for _, req := range mock.requests() {
			if !isBuddyReq(req) && strings.Contains(req.Last, "WORKER_HOOKBACK_TASK") {
				workerSeen = true
			}
			if isBuddyReq(req) && strings.Contains(req.Last, "[omp-tabs hook-back]") {
				receiptSeen = true
			}
		}
		if workerSeen && receiptSeen {
			break
		}
		if time.Now().After(deadline) {
			var summary strings.Builder
			for _, req := range mock.requests() {
				summary.WriteString("  buddy=")
				if isBuddyReq(req) {
					summary.WriteString("yes")
				} else {
					summary.WriteString("no")
				}
				summary.WriteString(" last=" + strings.ReplaceAll(req.Last, "\n", " "))
				if len(summary.String()) > 6000 {
					break
				}
				summary.WriteString("\n")
			}
			t.Fatalf("hook-back flow incomplete (worker=%v receipt=%v)\nrequests:\n%s\nview:\n%s",
				workerSeen, receiptSeen, summary.String(), w.compact())
		}
		time.Sleep(100 * time.Millisecond)
	}

	var receiptReq *subMockRequest
	for _, req := range mock.requests() {
		if isBuddyReq(req) && strings.Contains(req.Last, "[omp-tabs hook-back]") {
			copy := req
			receiptReq = &copy
			break
		}
	}
	if receiptReq == nil {
		t.Fatal("missing Buddy receipt request")
	}
	for _, want := range []string{
		"[omp-tabs hook-back]",
		"status=completed",
		"mode=aside",
		"summary: WORKER_DONE_FIXED typed the fixture and verified it",
	} {
		if !strings.Contains(receiptReq.Last, want) {
			t.Fatalf("receipt prompt missing %q:\n%s", want, receiptReq.Last)
		}
	}

	// The recipient-side trigger log records the lifecycle in the isolated
	// profile's session state.
	var logText string
	logDeadline := time.Now().Add(8 * time.Second)
	for {
		var files []string
		_ = filepath.WalkDir(project.agent, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && entry.Name() == "trigger-log.jsonl" {
				files = append(files, path)
			}
			return nil
		})
		var combined strings.Builder
		for _, file := range files {
			if data, err := os.ReadFile(file); err == nil {
				combined.Write(data)
			}
		}
		logText = combined.String()
		if strings.Contains(logText, `"action":"receipt-sent"`) &&
			strings.Contains(logText, `"status":"completed"`) {
			break
		}
		if time.Now().After(logDeadline) {
			t.Fatalf("trigger log missing receipt-sent/completed (files=%v):\n%s", files, logText)
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, want := range []string{
		`"action":"finalized"`,
		`"action":"receipt-sent"`,
		`"status":"completed"`,
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("trigger log missing %s:\n%s", want, logText)
		}
	}
	// The receipt marker must not create another hook-back task or loop.
	time.Sleep(1200 * time.Millisecond)
	receiptRequests, workerRequests := 0, 0
	for _, req := range mock.requests() {
		if isBuddyReq(req) && strings.Contains(req.Last, "[omp-tabs hook-back]") {
			receiptRequests++
		}
		if !isBuddyReq(req) && strings.Contains(req.Last, "WORKER_HOOKBACK_TASK") {
			workerRequests++
		}
	}
	if workerRequests != 1 || receiptRequests != 1 {
		t.Fatalf("hook-back looped or duplicated: worker=%d receipt=%d", workerRequests, receiptRequests)
	}
	t.Logf("real OMP hook-back verified: worker=%d receipt=%d\nlog:\n%s", workerRequests, receiptRequests, logText)
}
