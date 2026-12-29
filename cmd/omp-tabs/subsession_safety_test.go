package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSubsessionSnapshotSanitizesControlSequences(t *testing.T) {
	evil := "ok\x1b]52;c;U0VDUkVU\x07\x1b[2J\u009b31m\u202ereport\nsecond line"
	snap := subFixture()
	snap.Notice = &subNotice{Text: "notice\x1b]0;pwn\x07", At: 1}
	sub := &snap.Subs[0]
	sub.Name = "Alpha\x1b[31m\u202e"
	sub.Activity = "doing\x1b[2Jbad"
	sub.Report = evil
	sub.Error = evil
	sub.Stream = "stream\x07\u009b"
	sub.Model = "model\x1b[0m"
	sub.Prompt = &subPrompt{
		ID: "ui1", Kind: "input", Title: "title\x1b]0;pwn\x07\nnext", Detail: "detail\x1b[2J",
		Placeholder: "ph\u009b", Options: []subOption{{Label: "opt\x1b[31m", Detail: "det\u202e"}},
	}
	for i := range sub.Blocks {
		sub.Blocks[i].From += "\x1b[31m"
		sub.Blocks[i].Text += "\x1b]0;x\x07"
		for j := range sub.Blocks[i].Rows {
			sub.Blocks[i].Rows[j].Label += "\u009b"
			sub.Blocks[i].Rows[j].Target += "\u202e"
			for k := range sub.Blocks[i].Rows[j].Lines {
				sub.Blocks[i].Rows[j].Lines[k] += "\x1b[2J"
			}
		}
	}

	_, front, _ := newSubTab(t, snap)
	loaded := front.subs.data.Subs[0]
	for name, got := range map[string]string{
		"name": loaded.Name, "activity": loaded.Activity, "report": loaded.Report, "error": loaded.Error,
		"stream": loaded.Stream, "model": loaded.Model,
	} {
		if strings.ContainsAny(got, "\x1b\x07\u009b\u202e") {
			t.Errorf("%s kept control characters: %q", name, got)
		}
	}
	if !strings.Contains(loaded.Report, "\nsecond line") {
		t.Errorf("multi-line report lost newline: %q", loaded.Report)
	}
	if p := loaded.Prompt; p == nil || strings.ContainsAny(p.Title+p.Detail+p.Placeholder, "\x1b\u009b\u202e") {
		t.Errorf("prompt not sanitized: %+v", p)
	}
	if strings.ContainsAny(front.subs.data.Notice.Text, "\x1b\x07") {
		t.Errorf("notice not sanitized: %q", front.subs.data.Notice.Text)
	}
	if front.subs.raw == "" || !front.subs.subsTracked {
		t.Fatalf("raw snapshot tracking lost")
	}

	// Completed report, waiting prompt and failed error all reach header rows clean.
	cases := []struct {
		state string
		edit  func(*subInfo)
	}{
		{"completed", func(s *subInfo) { s.Report = evil }},
		{"failed", func(s *subInfo) { s.Report = ""; s.Error = evil }},
		{"waiting", func(s *subInfo) { s.Prompt.Title = evil }},
	}
	for _, tc := range cases {
		t.Run(tc.state, func(t *testing.T) {
			s := subFixture()
			s.Subs[0].State = tc.state
			s.Subs[0].Prompt = &subPrompt{ID: "u1", Kind: "input", Title: "ok"}
			tc.edit(&s.Subs[0])
			a, front, _ := newSubTab(t, s)
			a.openSub(front, "s1")
			a.w, a.h = 100, 20
			rows := a.subsessionRows(front)
			plain := ansi.Strip(strings.Join(rows, "\n"))
			for _, bad := range []string{"]52;", "[2J", "\u009b", "\u202e", "\x07"} {
				if strings.Contains(plain, bad) {
					t.Fatalf("subsession row leaked %q:\n%s", bad, plain)
				}
			}
			if !strings.Contains(plain, "ok31mreport") {
				t.Fatalf("sanitized report text missing:\n%s", plain)
			}
		})
	}
}

func TestSubsessionSidebarFocusOwnsKeys(t *testing.T) {
	subTestLanguage(t, "zh")
	snap := subFixture()
	a, front, _ := newSubTab(t, snap)
	a.w, a.h, a.total = 120, 26, 120
	a.openSub(front, "s1")
	a.side.open = true
	a.side.width = 25
	a.showView(viewOpen)
	if !a.side.focus {
		t.Fatal("sidebar did not take focus")
	}
	before := front.subs.top
	a.typeIn([]byte("\x1b[B"))
	if !a.side.focus || front.subs.view != "s1" {
		t.Fatalf("Down key escaped sidebar: focus=%v view=%q", a.side.focus, front.subs.view)
	}
	if front.subs.top != before {
		t.Fatalf("child scrolled while sidebar focused: %d -> %d", before, front.subs.top)
	}
	a.typeIn([]byte("x"))
	if a.side.focus {
		t.Fatal("typing should release sidebar focus")
	}
	if front.subs.drafts["s1"] != "" {
		t.Fatalf("key typed into hidden child draft: %q", front.subs.drafts["s1"])
	}
	select {
	case data := <-front.out:
		if !strings.Contains(string(data), "x") {
			t.Fatalf("forwarded bytes = %q", data)
		}
	default:
		t.Fatal("typed key was not forwarded to OMP")
	}
	a.side.focus = true
	a.typeIn([]byte("\x1b"))
	if a.side.open {
		t.Fatal("Esc did not close focused sidebar")
	}
	if front.subs.view != "s1" {
		t.Fatalf("Esc closed child view instead of sidebar: %q", front.subs.view)
	}
}

func TestSubsessionNarrowHeaderKeepsBackAndStop(t *testing.T) {
	subTestLanguage(t, "zh")
	for _, state := range []string{"running", "completed"} {
		t.Run(state, func(t *testing.T) {
			snap := subFixture()
			snap.Subs[0].State = state
			if state == "completed" {
				snap.Subs[0].Report = "done"
			}
			a, front, _ := newSubTab(t, snap)
			a.openSub(front, "s1")
			a.h = 10
			for w := 10; w <= 48; w++ {
				a.w = w
				rows := a.subsessionRows(front)
				if len(rows) != a.h {
					t.Fatalf("w=%d: rows=%d want %d", w, len(rows), a.h)
				}
				for i, row := range rows {
					if got := ansi.StringWidth(row); got > w {
						t.Fatalf("w=%d row %d width %d: %q", w, i, got, ansi.Strip(row))
					}
				}
				if ansi.Strip(rows[0]) == "" {
					t.Fatalf("w=%d: header row blank", w)
				}
				var back, stop bool
				for _, h := range front.subs.hits {
					if h.row == 0 && h.kind == subHitBack {
						back = true
					}
					if h.row == 0 && h.kind == subHitStop {
						stop = true
					}
				}
				if !back {
					t.Fatalf("w=%d: back hit missing in row %q", w, ansi.Strip(rows[0]))
				}
				if state == "running" && !stop {
					t.Fatalf("w=%d: stop hit missing in row %q", w, ansi.Strip(rows[0]))
				}
			}
		})
	}
}

func TestSubsessionPollSeesImmediateSameSizeRewrite(t *testing.T) {
	snap := subFixture()
	a, front, _ := newSubTab(t, snap)
	if front.subs.data.Subs[0].Name != "Alpha" {
		t.Fatalf("initial poll failed: %+v", front.subs.data.Subs)
	}
	// Rewrite immediately with the same byte length but a different name.
	snap.Subs[0].Name = "Bravo"
	b, _ := json.Marshal(snap)
	if err := os.WriteFile(front.channel+".subs", b, 0600); err != nil {
		t.Fatal(err)
	}
	a.pollSubsessions()
	if front.subs.data.Subs[0].Name != "Bravo" {
		t.Fatalf("same-size rewrite missed: %q", front.subs.data.Subs[0].Name)
	}
	// A second poll on an unchanged snapshot keeps state stable.
	a.pollSubsessions()
	if front.subs.data.Subs[0].Name != "Bravo" || !front.subs.subsTracked {
		t.Fatalf("unchanged poll broke state: %q tracked=%v", front.subs.data.Subs[0].Name, front.subs.subsTracked)
	}
}

func TestReopenPinnedTabStaysAfterBuddy(t *testing.T) {
	a, buddy, one, _, _, _ := newBuddyTestApp(t)
	dir := t.TempDir()
	a.exe = os.Args[0]
	a.controlDir = dir
	a.config = filepath.Join(dir, "omp-tabs.yml")
	a.events = make(chan event, 32)
	a.tabs = []*tab{buddy, one}
	a.active, a.current = one, 1
	restoredID := newID()
	a.closed = []closedTab{{ID: restoredID, Index: 0, Pinned: true}}
	a.reopenClosedAt(0)
	defer cleanupSpawnedTabs(a)
	if len(a.closed) != 0 {
		t.Fatalf("closed stack not consumed: %d notice=%q", len(a.closed), a.notice)
	}
	if len(a.tabs) != 3 || !a.tabs[0].buddy {
		t.Fatalf("Buddy not leftmost: %v", a.tabs)
	}
	if a.tabs[1].id != restoredID || !a.tabs[1].pinned {
		t.Fatalf("restored pinned tab not right after Buddy: %+v", a.tabs[1].label)
	}
}

func TestSubsessionSanitizeHelpers(t *testing.T) {
	if got := sanitizeSubText("a\tb\x00c\u0085d\u200de\nf"); got != "abcde\nf" {
		t.Fatalf("sanitizeSubText = %q", got)
	}
	if got := subInputText("a\x1b\u009b\u202eb\nc"); got != "ab c" {
		t.Fatalf("subInputText = %q", got)
	}
	if got := subWrap("a\u009b\u202eb", 10); len(got) != 1 || got[0] != "ab" {
		t.Fatalf("subWrap = %q", got)
	}
}
