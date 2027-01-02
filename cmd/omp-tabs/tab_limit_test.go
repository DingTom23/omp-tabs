package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// limitFixture builds a full layout of 15 ordinary tabs with tabs[5] selected.
// tabs carry ascending visit counts so tabs[0] is the least recently visited
// unpinned tab and tabs[5] is the selected victim when it is eligible.
func limitFixture(t *testing.T) (*app, []*tab) {
	t.Helper()
	tabs := make([]*tab, 0, maxOpenTabs)
	for i := range maxOpenTabs {
		tabs = append(tabs, &tab{id: newID(), dormant: true, label: label{number: i + 1}})
	}
	for _, tb := range tabs {
		tb.visited = uint64(tb.number)
	}
	active := tabs[5]
	active.dormant = false
	active.visited = 1000
	a, dir := loadTestApp(t, tabs, active)
	active.channel = filepath.Join(dir, "5.close")
	t.Cleanup(func() { cleanupSpawnedTabs(a) })
	return a, tabs
}

func TestTabLimitConfirmsProtectedTargets(t *testing.T) {
	cases := []struct {
		name string
		prep func(*tab) tabReplaceRisk
	}{
		{"working", func(tb *tab) tabReplaceRisk {
			tb.working = true
			return tabReplaceRisk{working: true}
		}},
		{"working title", func(tb *tab) tabReplaceRisk {
			tb.busy = true
			return tabReplaceRisk{working: true}
		}},
		{"waiting approval", func(tb *tab) tabReplaceRisk {
			tb.stateWaiting = true
			return tabReplaceRisk{waiting: true}
		}},
		{"waiting title", func(tb *tab) tabReplaceRisk {
			tb.waiting = true
			return tabReplaceRisk{waiting: true}
		}},
		{"admin request", func(tb *tab) tabReplaceRisk {
			tb.asking = true
			return tabReplaceRisk{waiting: true}
		}},
		{"draft", func(tb *tab) tabReplaceRisk {
			tb.draft = true
			return tabReplaceRisk{draft: true}
		}},
		{"draft from fresh beacon", func(tb *tab) tabReplaceRisk {
			// The periodic poll has not seen this yet; the replacement check
			// must read the state file before deciding.
			raw := `{"v":1,"seq":3,"state":"idle","mode":"idle","draft":true}`
			_ = os.WriteFile(tb.channel+".state", []byte(raw), 0600)
			return tabReplaceRisk{draft: true}
		}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, tabs := limitFixture(t)
			active := tabs[5]
			want := tc.prep(active)
			if tc.name == "draft from fresh beacon" && active.draft {
				t.Fatal("beacon refresh test requires an initially clean draft")
			}
			id := newID()
			if err := a.openTab(id); err != nil {
				t.Fatalf("openTab: %v", err)
			}
			if a.replace == nil || a.replace.victim != active {
				t.Fatalf("case %d (%s): expected a confirmation dialog for the selected tab: %+v", i, tc.name, a.replace)
			}
			if a.replace.risk != want {
				t.Fatalf("risk = %+v, want %+v", a.replace.risk, want)
			}
			if a.serial != 0 || len(a.tabs) != maxOpenTabs || a.active != active {
				t.Fatalf("pending confirmation changed layout: serial=%d tabs=%d active=%v", a.serial, len(a.tabs), a.active == active)
			}
			if slices.ContainsFunc(a.tabs, func(tb *tab) bool { return tb.id == id }) {
				t.Fatal("new tab was created before confirmation")
			}

			// Esc cancels and keeps the original tab and its content/state.
			a.typeIn([]byte("\x1b"))
			if a.replace != nil {
				t.Fatal("Esc did not dismiss the replacement dialog")
			}
			if len(a.tabs) != maxOpenTabs || a.active != active || a.serial != 0 {
				t.Fatalf("cancel changed layout: tabs=%d serial=%d active=%v", len(a.tabs), a.serial, a.active == active)
			}
			if !slices.Contains(a.tabs, active) {
				t.Fatal("cancel removed the original tab")
			}
			if got := a.tabReplaceRiskOf(active, false); got != want {
				t.Fatalf("cancel lost protected state: %+v, want %+v", got, want)
			}
		})
	}
}

func TestTabLimitConfirmReplacesProtectedTab(t *testing.T) {
	a, tabs := limitFixture(t)
	active := tabs[5]
	active.working = true
	id := newID()
	if err := a.openTab(id); err != nil {
		t.Fatal(err)
	}
	if a.replace == nil {
		t.Fatal("missing confirmation dialog")
	}
	if a.replace.choice != 0 {
		t.Fatalf("default choice = %d, want Cancel", a.replace.choice)
	}
	// Enter on the default choice cancels without touching anything.
	a.typeIn([]byte("\r"))
	if a.replace != nil {
		t.Fatal("Enter did not settle the dialog")
	}
	if len(a.tabs) != maxOpenTabs || a.active != active || a.serial != 0 {
		t.Fatal("default Enter replaced the tab without explicit confirmation")
	}

	if err := a.openTab(id); err != nil {
		t.Fatal(err)
	}
	if a.replace == nil {
		t.Fatal("missing confirmation dialog on retry")
	}
	a.typeIn([]byte("\x1b[B")) // Down selects Replace.
	if a.replace == nil || a.replace.choice != 1 {
		t.Fatalf("Down did not select Replace: %+v", a.replace)
	}
	a.typeIn([]byte("\r"))
	if a.replace != nil {
		t.Fatal("dialog remained open after confirmation")
	}
	if len(a.tabs) != maxOpenTabs {
		t.Fatalf("tabs after replacement = %d, want %d", len(a.tabs), maxOpenTabs)
	}
	if slices.Contains(a.tabs, active) {
		t.Fatal("confirmed victim was not replaced")
	}
	if a.active == nil || a.active.id != id {
		t.Fatalf("new tab not selected: %+v", a.active)
	}
	if len(a.closed) == 0 || a.closed[0].ID != active.id {
		t.Fatalf("replaced tab missing from reopen stack: %+v", a.closed)
	}
}

func TestTabLimitConfirmMouseClick(t *testing.T) {
	a, tabs := limitFixture(t)
	active := tabs[5]
	active.working = true
	if err := a.openTab(newID()); err != nil {
		t.Fatal(err)
	}
	box := a.replaceBox()
	if box == nil || a.replace == nil {
		t.Fatal("dialog did not lay out")
	}
	replaceRow := -1
	for i, c := range a.replace.choiceAt {
		if c == 1 {
			replaceRow = i
			break
		}
	}
	if replaceRow < 0 {
		t.Fatalf("Replace row missing from dialog layout: %+v", a.replace.choiceAt)
	}
	a.pointer(pointer{
		code: 0,
		x:    a.replace.left + 2,
		y:    a.screenY(a.replace.top + replaceRow),
	})
	if a.replace != nil {
		t.Fatal("clicking Replace did not settle the dialog")
	}
	if len(a.tabs) != maxOpenTabs || slices.Contains(a.tabs, active) {
		t.Fatal("clicking Replace did not replace the busy tab")
	}
}

func TestTabLimitIdleTargetReplacesWithoutConfirm(t *testing.T) {
	a, tabs := limitFixture(t)
	active := tabs[5]
	id := newID()
	if err := a.openTab(id); err != nil {
		t.Fatal(err)
	}
	if a.replace != nil {
		t.Fatalf("idle replacement asked for confirmation: %+v", a.replace.risk)
	}
	if len(a.tabs) != maxOpenTabs || slices.Contains(a.tabs, active) {
		t.Fatal("idle selected tab was not replaced")
	}
	if a.active == nil || a.active.id != id {
		t.Fatal("new tab not selected after idle replacement")
	}
}

func TestTabLimitNeverEvictsPinnedOrBuddy(t *testing.T) {
	a, tabs := limitFixture(t)
	active := tabs[5]
	active.pinned = true // selected, but pinned: must not be evicted.
	tabs[1].pinned = true
	tabs[1].visited = 0 // pinned and least recently visited: still not a victim.

	buddy := &tab{id: newID(), dormant: true, label: label{buddy: true}}
	a.tabs = append([]*tab{buddy}, a.tabs...)
	a.current = slices.Index(a.tabs, active)

	id := newID()
	if err := a.openTab(id); err != nil {
		t.Fatal(err)
	}
	if a.replace != nil {
		t.Fatalf("pinned active with idle victim asked for confirmation: %+v", a.replace.risk)
	}
	if !slices.Contains(a.tabs, buddy) {
		t.Fatal("Buddy tab was evicted")
	}
	if !slices.Contains(a.tabs, active) || !slices.Contains(a.tabs, tabs[1]) {
		t.Fatal("pinned tab was evicted")
	}
	if slices.Contains(a.tabs, tabs[0]) {
		t.Fatal("least recently visited unpinned tab was not evicted")
	}
	if a.ordinaryTabCount() != maxOpenTabs {
		t.Fatalf("ordinary tabs = %d, want %d", a.ordinaryTabCount(), maxOpenTabs)
	}
	if len(a.tabs) != maxOpenTabs+1 {
		t.Fatalf("total tabs = %d, want Buddy + %d ordinary", len(a.tabs), maxOpenTabs)
	}
}

func TestTabLimitAllPinnedWithBuddyRefuses(t *testing.T) {
	a, tabs := limitFixture(t)
	for _, tb := range tabs {
		tb.pinned = true
	}
	buddy := &tab{id: newID(), dormant: true, label: label{buddy: true}}
	a.tabs = append([]*tab{buddy}, a.tabs...)
	a.current = slices.Index(a.tabs, tabs[5])
	if err := a.openTab(newID()); err == nil {
		t.Fatal("openTab succeeded with every ordinary tab pinned")
	}
	if a.replace != nil {
		t.Fatal("all-pinned refusal opened a confirmation dialog")
	}
	if !slices.Contains(a.tabs, buddy) || len(a.tabs) != maxOpenTabs+1 || a.serial != 0 {
		t.Fatal("all-pinned refusal changed the layout or Buddy")
	}
}

func TestBackgroundCreateSessionAtLimitNeverPromptsOrEvicts(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "en"
	t.Cleanup(func() { uiLanguage = oldLang })

	a, tabs := limitFixture(t)
	active := tabs[5]
	active.working = true
	if err := a.openTabInBackground(newID(), "local-fixture/alpha", "high"); err == nil {
		t.Fatal("background open bypassed the tab limit")
	}
	if a.replace != nil {
		t.Fatalf("background open opened a foreground confirmation: %+v", a.replace.risk)
	}
	if len(a.tabs) != maxOpenTabs || a.active != active || !slices.Contains(a.tabs, active) || !active.working || a.serial != 0 {
		t.Fatal("background refusal changed the layout or the working tab")
	}

	// create_session reaches the launcher through the buddy request channel
	// and uses the same background path: refuse, never prompt or evict.
	id := newID()
	raw, _ := json.Marshal(buddyRequest{V: 1, Action: "create-session", ID: id, Model: "local-fixture/alpha", ReasoningEffort: "high"})
	a.handleBuddyRequest(raw)
	if a.replace != nil {
		t.Fatalf("create_session opened a foreground confirmation: %+v", a.replace.risk)
	}
	if len(a.tabs) != maxOpenTabs || a.active != active || !slices.Contains(a.tabs, active) || !active.working || a.serial != 0 {
		t.Fatal("create_session refusal changed the layout or the working tab")
	}
	if slices.ContainsFunc(a.tabs, func(tb *tab) bool { return tb.id == id }) {
		t.Fatal("create_session created a tab past the limit")
	}
	if !strings.Contains(a.notice, "Tab limit reached") {
		t.Fatalf("create_session notice = %q, want the tab limit message", a.notice)
	}
}

func TestOpenRoleAtLimitConfirmsProtectedTab(t *testing.T) {
	a, tabs := limitFixture(t)
	active := tabs[5]
	active.working = true
	role := &libraryItem{Kind: "role", Name: "Reviewer", Key: "review/reviewer", Location: "project"}
	if err := a.openRole(role); err != nil {
		t.Fatal(err)
	}
	if a.replace == nil || a.replace.victim != active {
		t.Fatal("openRole did not ask before replacing the busy tab")
	}
	if a.serial != 0 || len(a.tabs) != maxOpenTabs {
		t.Fatal("openRole started a tab before confirmation")
	}
	a.typeIn([]byte("\x1b"))
	if a.replace != nil || a.serial != 0 || len(a.tabs) != maxOpenTabs {
		t.Fatal("openRole cancel changed state")
	}

	if err := a.openRole(role); err != nil {
		t.Fatal(err)
	}
	a.typeIn([]byte("\x1b[B"))
	a.typeIn([]byte("\r"))
	if len(a.tabs) != maxOpenTabs || slices.Contains(a.tabs, active) {
		t.Fatal("role tab did not replace the busy tab after confirmation")
	}
	if a.active == nil || a.active.role != "Reviewer" {
		t.Fatalf("new role tab not selected: %+v", a.active)
	}
}

func TestReopenAtLimitConfirmsProtectedTab(t *testing.T) {
	a, tabs := limitFixture(t)
	active := tabs[5]
	active.draft = true
	closedID := newID()
	a.closed = []closedTab{{ID: closedID, Index: 3, Title: "Old"}}
	a.reopenClosedTab()
	if a.replace == nil || a.replace.victim != active || !a.replace.risk.draft {
		t.Fatal("reopen did not ask before replacing the drafting tab")
	}
	if len(a.closed) != 1 || a.serial != 0 || len(a.tabs) != maxOpenTabs {
		t.Fatal("pending reopen changed state")
	}
	a.typeIn([]byte("\x1b"))
	if a.replace != nil || len(a.closed) != 1 || len(a.tabs) != maxOpenTabs || a.active != active {
		t.Fatal("reopen cancel changed state")
	}

	a.reopenClosedTab()
	a.typeIn([]byte("\x1b[B"))
	a.typeIn([]byte("\r"))
	if len(a.tabs) != maxOpenTabs || slices.Contains(a.tabs, active) {
		t.Fatal("reopen did not replace the drafting tab after confirmation")
	}
	if a.active == nil || a.active.id != closedID {
		t.Fatalf("reopened tab not selected: %+v", a.active)
	}
	if len(a.closed) != 1 || a.closed[0].ID != active.id {
		t.Fatalf("closed stack = %+v, want only the replaced victim", a.closed)
	}
}

func TestEvictTabRefusesUnconfirmedProtectedTabs(t *testing.T) {
	a, tabs := limitFixture(t)
	active := tabs[5]
	active.working = true
	if got := a.evictTab(active, false); got != -1 {
		t.Fatalf("evictTab = %d, want -1", got)
	}
	if len(a.tabs) != maxOpenTabs || !slices.Contains(a.tabs, active) || len(a.closed) != 0 {
		t.Fatal("refused eviction changed the layout")
	}
	if got := a.evictTab(tabs[6], false); got != 6 {
		t.Fatalf("idle eviction = %d, want slot 6", got)
	}

	pinned := tabs[7]
	pinned.pinned = true
	buddy := &tab{id: newID(), dormant: true, label: label{buddy: true}}
	a.tabs = append(a.tabs, buddy)
	if got := a.evictTab(pinned, true); got != -1 {
		t.Fatalf("pinned eviction = %d, want -1", got)
	}
	if got := a.evictTab(buddy, true); got != -1 {
		t.Fatalf("Buddy eviction = %d, want -1 (got %d)", got, len(a.tabs))
	}
	if !slices.Contains(a.tabs, pinned) || !slices.Contains(a.tabs, buddy) {
		t.Fatal("pinned or Buddy tab was evicted")
	}
}

func TestRetireTabOnlyConfirmsWhenApproved(t *testing.T) {
	for _, allow := range []bool{false, true} {
		name := "unapproved"
		if allow {
			name = "approved"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			tb := &tab{process: &os.Process{Pid: -1}, channel: filepath.Join(dir, "tab.close"), done: make(chan struct{})}
			var mu sync.Mutex
			confirmed := false
			stop := make(chan struct{})
			go func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					b, err := os.ReadFile(tb.channel)
					if err != nil {
						time.Sleep(10 * time.Millisecond)
						continue
					}
					switch s := string(b); {
					case strings.HasPrefix(s, "close "):
						_ = os.WriteFile(tb.channel, []byte("working"), 0600)
					case strings.HasPrefix(s, "confirm "):
						mu.Lock()
						confirmed = true
						mu.Unlock()
						close(tb.done)
						close(stop)
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
			if err := os.WriteFile(tb.channel, []byte("close 1"), 0600); err != nil {
				t.Fatal(err)
			}
			waited := waitForTabExit(tb, 500*time.Millisecond, allow, nil)
			if allow {
				if !waited {
					t.Fatal("approved retirement never confirmed the busy session")
				}
				mu.Lock()
				got := confirmed
				mu.Unlock()
				if !got {
					t.Fatal("approved retirement did not confirm")
				}
				return
			}
			if waited {
				t.Fatal("unapproved retirement exited without confirmation")
			}
			mu.Lock()
			got := confirmed
			mu.Unlock()
			if got {
				t.Fatal("unapproved retirement auto-confirmed busy work")
			}
			close(tb.done)
			close(stop)
		})
	}
}

func TestTabReplaceDialogLayoutAndRiskText(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	a, tabs := limitFixture(t)
	active := tabs[5]
	active.name = "演示"
	active.stateWaiting = true
	active.draft = true
	if err := a.openTab(newID()); err != nil {
		t.Fatal(err)
	}
	if a.replace == nil {
		t.Fatal("missing dialog")
	}
	box := a.replaceBox()
	if box == nil {
		t.Fatal("dialog box is nil")
	}
	var rendered []string
	for _, row := range box.rows {
		rendered = append(rendered, ansi.Strip(row))
	}
	text := strings.Join(rendered, "\n")
	for _, want := range []string{"标签已达上限", "#6", "演示", "等待你的审批", "有未发送的草稿", "取消", "替换", "Esc 取消"} {
		if !strings.Contains(text, want) {
			t.Fatalf("dialog missing %q:\n%s", want, text)
		}
	}
	if box.left < 0 || box.top < 0 || box.left+box.width > a.w {
		t.Fatalf("dialog outside pane: left=%d width=%d top=%d w=%d", box.left, box.width, box.top, a.w)
	}
}
