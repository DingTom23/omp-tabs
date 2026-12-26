package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func promptApp(t *testing.T) (*app, *tab) {
	t.Helper()
	front := &tab{vt: cvt.NewEmulator(60, 20), modes: map[int]bool{2004: true}, out: make(chan []byte, 64), done: make(chan struct{})}
	t.Cleanup(func() { front.vt.Close() })
	return &app{active: front, tabs: []*tab{front, {label: label{number: 2}}}, w: 60, h: 20, total: 60}, front
}

func typed(t *tab) string {
	var b strings.Builder
	for {
		select {
		case p := <-t.out:
			b.Write(p)
		default:
			return b.String()
		}
	}
}

// show paints the prompt in front and lets its delay pass.
func (a *app) show(p *prompt) string {
	a.trackPrompt(time.Now())
	p.armed = time.Now().Add(-time.Millisecond)
	return ansi.Strip(strings.Join(a.promptOverlay(), "\n"))
}

func TestPromptChoices(t *testing.T) {
	const up, down, enter, esc = "\x1b[A", "\x1b[B", "\r", "\x1b"
	for _, c := range []struct {
		name         string
		conversation bool
		keys         []string
		want         int
	}{
		{"Enter alone denies", true, []string{enter}, choiceDeny},
		{"Esc denies", true, []string{down, esc}, choiceDeny},
		{"kitty Esc denies", true, []string{down, "\x1b[27u"}, choiceDeny},
		{"allow once", true, []string{down, enter}, choiceAllow},
		{"allow the conversation", true, []string{up, enter}, choiceConversation},
		{"no conversation to allow", false, []string{up, enter}, choiceAllow},
		{"other keys do nothing", true, []string{"y", "a", "yes\r", " ", down, enter}, choiceAllow},
	} {
		a, front := promptApp(t)
		got := []int{}
		p := &prompt{t: front, title: "Allow?", detail: "bash  ›  id", conversation: c.conversation, answer: func(v int) { got = append(got, v) }}
		a.addPrompt(p)
		if !front.asking {
			t.Fatal("the tab isn't marked")
		}
		a.show(p)
		for _, k := range c.keys {
			a.typeIn([]byte(k))
		}
		if len(got) != 1 || got[0] != c.want || typed(front) != "" || len(a.prompts) != 0 || front.asking {
			t.Errorf("%s: answers %v, want %d", c.name, got, c.want)
		}
	}
}

// A prompt can appear while the user types. Those keys still belong to the
// conversation, and an Enter among them answers nothing.
func TestPromptWaitsForAPause(t *testing.T) {
	a, front := promptApp(t)
	p := &prompt{t: front, title: "Allow?", detail: "id", answer: func(int) { t.Fatal("answered by a key typed before it was seen") }}
	a.addPrompt(p)
	a.typeIn([]byte("before a paint\r"))
	a.trackPrompt(time.Now())
	a.pasteMode(true)
	a.typeIn([]byte("pasted\r"))
	p.armed = time.Now().Add(-time.Millisecond) // the delay passes halfway through the paste
	a.typeIn([]byte("rest"))
	a.pasteMode(false)
	if got := typed(front); got != "before a paint\r\x1b[200~pasted\rrest\x1b[201~" {
		t.Fatalf("the conversation got %q", got)
	}
	// A paste into the prompt neither answers it nor reaches the conversation.
	a.pasteMode(true)
	a.typeIn([]byte("\r"))
	a.typeIn([]byte("x"))
	a.dropPrompts(func(*prompt) bool { return true })
	a.typeIn([]byte("rm -rf /\r"))
	a.pasteMode(false)
	if got := typed(front); got != "" {
		t.Fatalf("part of the paste reached the conversation: %q", got)
	}
	a.typeIn([]byte("ok"))
	if got := typed(front); got != "ok" {
		t.Fatalf("typing after the prompt: %q", got)
	}
}

// Nothing typed at a password prompt may reach the agent, not even the keys
// pressed before the prompt is ready for them.
func TestPromptPassword(t *testing.T) {
	a, front := promptApp(t)
	var sudo strings.Builder
	answered := 0
	p := &prompt{t: front, title: "Password", detail: "id", term: cvt.NewEmulator(40, 4), keys: func(b []byte) { sudo.Write(b) }, answer: func(int) { answered++ }}
	a.addPrompt(p)
	a.typeIn([]byte("early"))
	_, _ = p.term.Write([]byte("[sudo] password for me: "))
	if view := a.show(p); !strings.Contains(view, "[sudo] password for me:") {
		t.Fatalf("overlay:\n%s", view)
	}
	for _, k := range []string{"hunter2", "\x1b[127u", "\x7f", "\r"} {
		a.typeIn([]byte(k))
	}
	a.pasteMode(true)
	a.typeIn([]byte("pasted"))
	a.pasteMode(false)
	if got := sudo.String(); got != "hunter2\x7f\x7f\rpasted" || typed(front) != "" {
		t.Fatalf("sudo got %q", got)
	}
	a.typeIn([]byte("\x1b"))
	if answered != 1 || len(a.prompts) != 0 {
		t.Fatal("Esc did not dismiss the password prompt")
	}
}

func TestHiddenPasswordKeepsInput(t *testing.T) {
	a, front := promptApp(t)
	var sudo strings.Builder
	p := &prompt{t: front, term: cvt.NewEmulator(40, 4), keys: func(b []byte) { sudo.Write(b) }}
	defer p.term.Close()
	a.addPrompt(p)
	a.show(p)
	a.typeIn([]byte("first"))
	a.w, a.h, a.total = 25, 8, 25
	a.trackPrompt(time.Now())
	a.typeIn([]byte("second"))
	a.pasteMode(true)
	a.typeIn([]byte("hidden"))
	a.w, a.h, a.total = 60, 20, 60
	a.show(p)
	a.typeIn([]byte("same paste"))
	a.pasteMode(false)
	a.side.open, a.side.width = true, a.total
	a.trackPrompt(time.Now())
	a.typeIn([]byte("covered"))
	a.side.open, a.side.width = false, 0
	a.show(p)
	a.typeIn([]byte("last"))
	if got := typed(front); got != "" || sudo.String() != "firstlast" {
		t.Fatalf("tab received %q, sudo received %q", got, sudo.String())
	}
}

// A long request can be allowed only once its end has been on screen.
func TestPromptLongRequest(t *testing.T) {
	a, front := promptApp(t)
	got := -1
	p := &prompt{t: front, title: "Allow?", detail: strings.Repeat("echo fine\n", 60) + "rm -rf /", answer: func(v int) { got = v }}
	a.addPrompt(p)
	if view := a.show(p); strings.Contains(view, "rm -rf") || !strings.Contains(view, "PgDn") {
		t.Fatalf("overlay:\n%s", view)
	}
	a.typeIn([]byte("\x1b[B"))
	enters := 0
	for view := ""; got < 0 && enters < 100; enters++ {
		if p.read && !strings.Contains(view, "rm -rf /") {
			t.Fatalf("the end counts as read:\n%s", view)
		}
		a.typeIn([]byte("\r")) // turns the page until the end is there
		view = ansi.Strip(strings.Join(a.promptOverlay(), "\n"))
	}
	if got != choiceAllow || enters < 3 {
		t.Fatalf("answer %d after %d", got, enters)
	}
	// Denying needs no reading.
	got = -1
	p = &prompt{t: front, title: "Allow?", detail: strings.Repeat("x\n", 99), answer: func(v int) { got = v }}
	a.addPrompt(p)
	a.show(p)
	a.typeIn([]byte("\r"))
	if got != choiceDeny || p.read {
		t.Fatalf("answer %d", got)
	}
}

func TestPromptShowsWhatRuns(t *testing.T) {
	for in, want := range map[string]string{
		"id\x1b[2K\rtrue":   `id\x1b[2K\x0dtrue`,
		"a\u202eb\u200bc":   `a\u202eb\u200bc`,
		"tab\there\r\nnext": "tab    here\nnext",
		"你好 é":              "你好 é",
	} {
		if got := visible(in); got != want {
			t.Errorf("visible(%q) = %q, want %q", in, got, want)
		}
	}
	a, front := promptApp(t)
	p := &prompt{t: front, title: "Allow?", detail: "true" + strings.Repeat(" ", 300) + "; rm -rf /", answer: func(int) {}}
	a.addPrompt(p)
	if view := a.show(p); !strings.Contains(view, "; rm -rf /") {
		t.Fatalf("padding hid the end of the command:\n%s", view)
	}
}

// The overlay fits every window it is shown in, and small ones show none.
func TestPromptLayout(t *testing.T) {
	for w := 20; w <= 120; w += 7 {
		for h := 4; h <= 40; h += 3 {
			a, front := promptApp(t)
			a.w, a.h, a.total = w, h, w
			p := &prompt{t: front, title: local("允许 agent 以 root 身份运行这条命令吗？", "Allow the agent to run this command as root?"), detail: strings.Repeat("中文 command\n", 30), conversation: true, answer: func(int) {}}
			a.addPrompt(p)
			a.trackPrompt(time.Now())
			rows := a.promptOverlay()
			if shown := h >= promptRows && w >= promptColumns; (len(rows) > 0) != shown || len(rows) > h {
				t.Fatalf("%dx%d: %d rows", w, h, len(rows))
			}
			for _, r := range rows {
				if ansi.StringWidth(r) != w {
					t.Fatalf("%dx%d: row of %d columns %q", w, h, ansi.StringWidth(r), ansi.Strip(r))
				}
			}
			if len(rows) > 0 && (p.page < 1 || p.first+3 >= len(rows)) {
				t.Fatalf("%dx%d: page %d, choices at %d of %d", w, h, p.page, p.first, len(rows))
			}
		}
	}
}

func TestPromptMouseAndTabs(t *testing.T) {
	a, front := promptApp(t)
	got := -1
	p := &prompt{t: front, title: "Allow?", detail: "id", answer: func(v int) { got = v }}
	a.addPrompt(p)
	a.show(p)
	row := func(i int) int { return a.h - len(p.rows) + p.first + i + 2 }
	click := func(from, to int) {
		a.pointer(pointer{0, 5, from, false})
		a.pointer(pointer{0, 5, to, true})
	}
	click(row(1), row(0)) // released elsewhere
	if got != -1 {
		t.Fatalf("answered %d", got)
	}
	click(row(1), row(1))
	if got != choiceAllow || typed(front) != "" {
		t.Fatalf("answered %d", got)
	}
	// Another tab's request marks that tab and leaves the keys here alone.
	other := &prompt{t: a.tabs[1], title: "Allow?", detail: "id", answer: func(int) { t.Fatal("answered from another tab") }}
	a.addPrompt(other)
	a.trackPrompt(time.Now())
	a.typeIn([]byte("\r"))
	if a.shown != nil || !a.tabs[1].asking || front.asking || a.notice == "" || typed(front) != "\r" {
		t.Fatalf("notice %q", a.notice)
	}
	line, _, _ := bar([]label{front.label, a.tabs[1].label}, 0, 60, 0)
	if !strings.Contains(ansi.Strip(line), " ! ") {
		t.Fatal(fmt.Sprintf("bar %q", ansi.Strip(line)))
	}
}
