package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type limitBeaconDoc struct {
	V     int    `json:"v"`
	Mode  string `json:"mode"`
	State string `json:"state"`
	Draft bool   `json:"draft"`
}

func limitWait(t *testing.T, label string, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", label)
}

func limitBeaconFile(ctrlDir, id string) string {
	entries, err := os.ReadDir(ctrlDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".close.model") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(ctrlDir, e.Name()))
		if err != nil {
			continue
		}
		var model struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(b, &model) == nil && model.SessionID == id {
			return strings.TrimSuffix(filepath.Join(ctrlDir, e.Name()), ".model") + ".state"
		}
	}
	return ""
}

func limitReadBeacon(path string) (limitBeaconDoc, bool) {
	if path == "" {
		return limitBeaconDoc{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return limitBeaconDoc{}, false
	}
	var doc limitBeaconDoc
	if json.Unmarshal(b, &doc) != nil || doc.V != 1 {
		return limitBeaconDoc{}, false
	}
	return doc, true
}

// TestTabLimitReplaceConfirm drives the real launcher, real OMP and the real
// extension from a restored window of 15 tabs. It covers idle replacement,
// and the draft, working and waiting-approval protections with cancel and
// confirm through the actual terminal UI and the real close channel.
func TestTabLimitReplaceConfirm(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") == "1" {
		t.Skip("run the PTY workspace pass")
	}
	releaseWork := make(chan struct{})
	defer close(releaseWork)

	mock, server := newSubMock(t, func(req subMockRequest) (string, string, any) {
		switch {
		case req.ToolResult:
			return "TOOL_DONE", "", nil
		case strings.Contains(req.Last, "slow-work"):
			select {
			case <-releaseWork:
			case <-req.Done:
			}
			return "SLOW_DONE", "", nil
		case strings.Contains(req.Last, "approval-work"):
			return "", "bash", map[string]any{"command": "echo APPROVAL_RAN"}
		default:
			return "PLAIN_REPLY", "", nil
		}
	})
	defer server.Close()
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("requests:\n" + mockDump(mock))
		}
	})

	extra := "tools:\n  approvalMode: always-ask\n  approval:\n    subsession: allow\n    message_session: allow\n    read: allow\n    task: allow\n"
	project := newSubProject(t, "tab-limit", server.URL, extra)
	ctrlRoot := filepath.Join(project.localData, "ctrl")
	if err := os.MkdirAll(ctrlRoot, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", project.localData)
	t.Setenv("XDG_STATE_HOME", project.localData)
	t.Setenv("PI_CODING_AGENT_DIR", project.agent)
	t.Setenv("PI_PROFILE", "")
	t.Setenv("OMP_PROFILE", "")
	t.Setenv("TEMP", ctrlRoot)
	t.Setenv("TMP", ctrlRoot)

	// Restore a full window: the active tab runs OMP, the other 14 stay dormant.
	ids := make([]string, maxOpenTabs)
	for i := range ids {
		ids[i] = newID()
	}
	dir, err := workspaceDir(project.cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(dir, "window-1.json")
	seeded, err := json.Marshal(checkpoint{Version: 1, Tabs: ids, Active: ids[0]})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, seeded, 0600); err != nil {
		t.Fatal(err)
	}

	w := project.start(140, 34)
	limitWait(t, "seeded workspace", 10*time.Second, func() bool {
		cp := loadCheckpoint(stateFile)
		return cp.Active == ids[0] && len(cp.Tabs) == maxOpenTabs
	})
	var ctrlDir string
	limitWait(t, "control directory", 10*time.Second, func() bool {
		matches, _ := filepath.Glob(filepath.Join(ctrlRoot, "omp-tabs-ctrl-*"))
		if len(matches) == 1 {
			ctrlDir = matches[0]
			return true
		}
		return false
	})
	waitBeacon := func(label, id string, want func(limitBeaconDoc) bool) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if doc, ok := limitReadBeacon(limitBeaconFile(ctrlDir, id)); ok && want(doc) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		entries, _ := os.ReadDir(ctrlDir)
		var dump []string
		for _, e := range entries {
			b, _ := os.ReadFile(filepath.Join(ctrlDir, e.Name()))
			dump = append(dump, e.Name()+"="+string(b))
		}
		t.Fatalf("timed out waiting for %s (id=%s): %s", label, id, strings.Join(dump, " | "))
	}
	waitBeacon("active tab idle", ids[0], func(d limitBeaconDoc) bool {
		return d.Mode == "idle" && !d.Draft
	})
	waitActiveChange := func(prev string) string {
		t.Helper()
		next := ""
		limitWait(t, "active tab to change", 20*time.Second, func() bool {
			cp := loadCheckpoint(stateFile)
			if len(cp.Tabs) != maxOpenTabs || cp.Active == "" || cp.Active == prev {
				return false
			}
			next = cp.Active
			return true
		})
		return next
	}
	waitDialog := func(label string, lines ...string) {
		t.Helper()
		w.wait("replacement dialog", func(v string) bool {
			if !strings.Contains(v, "标签已达上限") || !strings.Contains(v, "替换标签？") {
				return false
			}
			for _, line := range lines {
				if !strings.Contains(v, line) {
					return false
				}
			}
			return true
		})
	}
	cancelDialog := func() {
		t.Helper()
		w.send("\x1b")
		w.wait("dialog dismissed", func(v string) bool { return !strings.Contains(v, "标签已达上限") })
	}
	confirmDialog := func() {
		t.Helper()
		w.send("\x1b[B") // select Replace
		w.send("\r")
	}
	waitFreshTab := func(label string) {
		t.Helper()
		w.wait(label, func(v string) bool {
			return !strings.Contains(v, "标签已达上限") && strings.Contains(v, "Local Probe")
		})
	}

	// 1. Idle selected tab: replaced immediately, no confirmation dialog.
	w.send("\x1bt")
	active1 := waitActiveChange(ids[0])
	if len(loadCheckpoint(stateFile).Tabs) != maxOpenTabs {
		t.Fatalf("idle replacement exceeded the limit: %+v", loadCheckpoint(stateFile).Tabs)
	}
	waitFreshTab("idle replacement tab")
	if strings.Contains(w.view(), "标签已达上限") {
		t.Fatal("idle replacement showed a confirmation dialog")
	}
	waitBeacon("replacement tab idle", active1, func(d limitBeaconDoc) bool { return d.Mode == "idle" && !d.Draft })

	// 2. Draft: Alt+T asks first. Esc keeps the draft and the tab; Replace
	// discards the draft and swaps in a new tab at the same limit.
	w.send("draft-marker-123")
	w.has("draft-marker-123")
	waitBeacon("draft beacon", active1, func(d limitBeaconDoc) bool { return d.Draft })
	w.send("\x1bt")
	waitDialog("draft dialog", "有未发送的草稿")
	cancelDialog()
	if !strings.Contains(w.view(), "draft-marker-123") {
		t.Fatalf("cancel lost the draft content:\n%s", w.compact())
	}
	if cp := loadCheckpoint(stateFile); cp.Active != active1 || len(cp.Tabs) != maxOpenTabs {
		t.Fatalf("cancel changed the active tab or count: %+v", cp)
	}
	waitBeacon("draft survives cancel", active1, func(d limitBeaconDoc) bool { return d.Draft })

	w.send("\x1bt")
	waitDialog("draft dialog again", "有未发送的草稿")
	confirmDialog()
	active2 := waitActiveChange(active1)
	waitFreshTab("draft replacement tab")
	if len(loadCheckpoint(stateFile).Tabs) != maxOpenTabs {
		t.Fatalf("draft replacement exceeded the limit: %+v", loadCheckpoint(stateFile).Tabs)
	}
	waitBeacon("after draft replacement", active2, func(d limitBeaconDoc) bool { return d.Mode == "idle" && !d.Draft })

	// 3. Working turn: Alt+T asks first. Esc keeps the running tab; Replace
	// aborts the old turn and opens the new tab.
	w.send("slow-work\r")
	waitBeacon("working beacon", active2, func(d limitBeaconDoc) bool { return d.Mode == "working" })
	w.send("\x1bt")
	waitDialog("working dialog", "任务进行中")
	cancelDialog()
	if cp := loadCheckpoint(stateFile); cp.Active != active2 || len(cp.Tabs) != maxOpenTabs {
		t.Fatalf("working cancel changed the active tab or count: %+v", cp)
	}
	waitBeacon("working survives cancel", active2, func(d limitBeaconDoc) bool { return d.Mode == "working" })

	w.send("\x1bt")
	waitDialog("working dialog again", "任务进行中")
	confirmDialog()
	active3 := waitActiveChange(active2)
	waitFreshTab("working replacement tab")
	if len(loadCheckpoint(stateFile).Tabs) != maxOpenTabs {
		t.Fatalf("working replacement exceeded the limit: %+v", loadCheckpoint(stateFile).Tabs)
	}
	waitBeacon("after working replacement", active3, func(d limitBeaconDoc) bool { return d.Mode == "idle" && !d.Draft })

	// 4. Waiting for approval: Alt+T asks first. Esc keeps the pending request;
	// Replace closes the old session without running the approved tool.
	w.send("approval-work\r")
	waitBeacon("waiting beacon", active3, func(d limitBeaconDoc) bool { return d.Mode == "waiting" })
	w.send("\x1bt")
	waitDialog("waiting dialog", "等待你的审批")
	cancelDialog()
	if cp := loadCheckpoint(stateFile); cp.Active != active3 || len(cp.Tabs) != maxOpenTabs {
		t.Fatalf("waiting cancel changed the active tab or count: %+v", cp)
	}
	waitBeacon("waiting survives cancel", active3, func(d limitBeaconDoc) bool { return d.Mode == "waiting" })

	w.send("\x1bt")
	waitDialog("waiting dialog again", "等待你的审批")
	confirmDialog()
	waitActiveChange(active3)
	waitFreshTab("waiting replacement tab")
	if cp := loadCheckpoint(stateFile); len(cp.Tabs) != maxOpenTabs || cp.Active == active3 || cp.Active == "" {
		t.Fatalf("waiting replacement state = %+v", cp)
	}
}
