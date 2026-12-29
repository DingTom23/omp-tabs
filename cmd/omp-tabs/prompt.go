package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

// A prompt asks the user something for the conversation in one tab: to
// approve a request as root, or to answer sudo. It covers the lower part of
// that tab and waits, marked on the tab bar, while another tab is in front.
// The agent can write to its tab but can't reach the launcher's input, so
// it can't answer. Windows shows its own dialogs instead.
type prompt struct {
	owner any // drops the prompt when it ends
	id    int
	t     *tab

	title, detail string
	conversation  bool      // offer to allow the rest of the conversation
	answer        func(int) // called once, on the UI goroutine

	// sudo's side of a password prompt: its screen, and where keys go.
	term *cvt.Emulator
	keys func([]byte)

	choice, pressed int
	top, page       int
	read            bool // the last line of detail has been on screen
	armed           time.Time
	rows            []string
	first           int    // row of the first choice within rows
	choiceAt        []int  // choice index shown at each row, or -1
	pending         []byte // password keys typed before the prompt was ready
}

const (
	// A prompt can appear in the middle of a word. It takes no answer until
	// it has been on screen this long without a key.
	promptDelay = 600 * time.Millisecond
	// The least room for a title, some text, the choices and a hint.
	promptRows, promptColumns = 9, 30
	// How long the user has to answer.
	approvalWait = 10 * time.Minute
)

type promptChoice struct {
	value       int
	name, about string
}

func (p *prompt) choices() []promptChoice {
	list := []promptChoice{
		{choiceDeny, local("拒绝", "Deny"), local("不运行，并告诉 agent 你拒绝了", "Do not run it, and tell the agent")},
		{choiceAllow, local("允许", "Allow"), local("只放行这一次", "Run this one request")},
	}
	if p.conversation {
		list = append(list, promptChoice{choiceConversation, local("本次对话全部允许", "Allow for this conversation"), local("之后不再询问，直到对话结束或 /admin revoke", "Stop asking until it ends or /admin revoke")})
	}
	return list
}

// visible spells out characters that a terminal would act on or hide, so
// that a command can't disguise what it is.
func visible(s string) string {
	var b strings.Builder
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		switch {
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		case r < 32 || r == 127:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r != ' ' && !unicode.IsPrint(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func wrapped(s string, w int) []string {
	return strings.Split(ansi.Hardwrap(s, max(1, w), true), "\n")
}

func (a *app) addPrompt(p *prompt) {
	// Administrator requests belong to the parent. Show that conversation
	// before arming its prompt, leaving the child's draft intact.
	p.t.subs.closeView()
	p.pressed = -1
	a.prompts = append(a.prompts, p)
	a.promptsChanged()
	if p.t != a.active {
		a.alert(fmt.Sprintf(local("标签 %d 有管理员请求等你处理", "Tab %d has an administrator request for you"), p.t.number))
	}
	a.chime("ask")
}

// dropPrompts withdraws prompts without an answer.
func (a *app) dropPrompts(match func(*prompt) bool) {
	a.prompts = slices.DeleteFunc(a.prompts, func(p *prompt) bool {
		if !match(p) {
			return false
		}
		p.pending = nil
		if p.term != nil {
			_ = p.term.Close()
		}
		return true
	})
	a.promptsChanged()
}

func (a *app) promptsChanged() {
	for _, t := range a.tabs {
		asking := slices.ContainsFunc(a.prompts, func(p *prompt) bool { return p.t == t })
		if asking && !t.asking {
			a.touchAttention(t)
		}
		t.asking = asking
	}
	a.dirty, a.barDirty = true, true
}

// The active tab owns its password input even when the overlay cannot fit.
func (a *app) activePrompt() *prompt {
	for _, p := range a.prompts {
		if p.t == a.active {
			return p
		}
	}
	return nil
}

func (a *app) frontPrompt() *prompt {
	if a.h < promptRows || a.w < promptColumns || a.side.open && a.side.width == a.total {
		return nil
	}
	return a.activePrompt()
}

// trackPrompt runs before each paint and starts the delay when another
// prompt comes to the front.
func (a *app) trackPrompt(now time.Time) {
	p := a.frontPrompt()
	if p == a.shown {
		if p != nil && p.term != nil && p.ready(now) && len(p.pending) > 0 {
			pending := p.pending
			p.pending = nil
			p.keys(pending)
		}
		return
	}
	a.shown = p
	a.dirty = true
	if p != nil {
		p.armed = now.Add(promptDelay)
	} else if a.activePrompt() != nil && (a.h < promptRows || a.w < promptColumns) {
		a.alert(local("窗口太小，放不下管理员请求", "Window too small to show the administrator request"))
	}
}

func (p *prompt) ready(now time.Time) bool { return !p.armed.IsZero() && !now.Before(p.armed) }

func (a *app) settle(p *prompt, choice int) {
	a.dropPrompts(func(q *prompt) bool { return q == p })
	p.answer(choice)
}

// promptKey reports whether a prompt took the key.
func (a *app) promptKey(k press) bool {
	if a.pasteThrough {
		return false
	}
	p := a.frontPrompt()
	if a.pasting && p != a.pastePrompt {
		// A paste cannot move to another prompt or back to the composer.
		return true
	}
	if p == nil {
		if pending := a.activePrompt(); pending != nil && pending.term != nil {
			if a.side.open && a.side.width == a.total {
				if !a.pasting && isEsc(k.seq) {
					a.togglePanel()
				}
			} else {
				a.alert(local("密码输入已暂停，请放大窗口", "Password input paused. Enlarge the window."))
			}
			return true
		}
		// The cache path is a text field in Settings. Its paste is local
		// and must not be discarded by the generic prompt guard.
		return a.pasting && !(a.page != nil && a.page.cacheEditor != nil && a.activePrompt() == nil)
	}
	now := time.Now()
	if p == a.shown && p.term != nil && !p.ready(now) {
		// The prompt is visible but still inside its initial gate. Hold a
		// password typed immediately instead of discarding it or shifting
		// the gate forward on every key.
		c, one := readChord(k.seq)
		if one && c == (chord{keyEsc, 0}) {
			p.pending = nil
			a.settle(p, choiceDeny)
			return true
		}
		if len(p.pending)+len(k.seq) <= 4096 {
			p.pending = append(p.pending, k.seq...)
		}
		return true
	}
	if p != a.shown || !p.ready(now) {
		// Still typing to the conversation. Keep a password meant for sudo,
		// or the start of one, from landing there.
		p.armed = now.Add(promptDelay)
		return p.term != nil
	}
	c, one := readChord(k.seq)
	if one && c == (chord{keyEsc, 0}) {
		p.pending = nil
		a.settle(p, choiceDeny)
		return true
	}
	if p.term != nil {
		if len(p.pending) > 0 {
			pending := p.pending
			p.pending = nil
			p.keys(pending)
		}
		if one && extended(k.seq) {
			k.seq = c.legacy()
		}
		p.keys(k.seq)
		return true
	}
	if !one || a.pasting {
		return true
	}
	count := len(p.choices())
	scroll := a.scrollKey(k.seq)
	switch {
	case c == chord{keyUp, 0} || c == chord{keyTab, shiftMod}:
		p.choice = (p.choice + count - 1) % count
	case c == chord{keyDown, 0} || c == chord{keyTab, 0}:
		p.choice = (p.choice + 1) % count
	case c == chord{keyPageUp, 0} || scroll == pageUp:
		p.top -= max(1, p.page-1)
	case c == chord{keyPageDown, 0} || scroll == pageDown:
		p.top += max(1, p.page-1)
	case c == chord{keyEnter, 0}:
		a.pickChoice(p, p.choice)
	}
	a.dirty = true
	return true
}

// pickChoice answers, but approves only what the user could read to its end.
func (a *app) pickChoice(p *prompt, i int) {
	choice := p.choices()[i].value
	if choice != choiceDeny && !p.read {
		p.top += max(1, p.page-1)
		a.dirty = true
		return
	}
	a.settle(p, choice)
}

// promptMouse handles the wheel and clicks over a prompt. x counts from the
// left edge of the window.
func (a *app) promptMouse(m pointer) bool {
	p := a.frontPrompt()
	if p == nil || p != a.shown || a.clickBar || a.closeDown != nil || a.side.held || a.sel != nil && a.sel.dragging {
		return false
	}
	row := a.paneY(m.y) - (a.h - len(p.rows))
	if row < 0 || m.x <= a.panelOffset() {
		p.pressed = -1
		return false
	}
	i := -1
	if row >= 0 && row < len(p.choiceAt) {
		i = p.choiceAt[row]
	} else if len(p.choiceAt) == 0 && row >= 0 {
		i = row - p.first
	}
	if p.term != nil || i < 0 || i >= len(p.choices()) {
		i = -1
	}
	switch {
	case m.code == 64 && !m.release:
		p.top--
	case m.code == 65 && !m.release:
		p.top++
	case m.code == 0 && !m.release:
		p.pressed = -1
		if i >= 0 && p.ready(time.Now()) {
			p.pressed, p.choice = i, i
		}
	case m.code == 0 && i >= 0 && p.pressed == i:
		p.pressed = -1
		a.pickChoice(p, i)
	}
	a.dirty = true
	return true
}

// promptOverlay lays out the prompt in front for the lower rows of the tab.
func (a *app) promptOverlay() []string {
	p := a.frontPrompt()
	if p == nil {
		return nil
	}
	w := a.w
	line := func(style, text string) string { return reset + panelBG + style + fillLine("  "+text, w) + reset }
	rows := []string{reset + selectedBG + "\x1b[38;2;255;193;108m\x1b[1m" + fillLine(" ! "+local("管理员权限 · OMP Tabs", "Administrator access · OMP Tabs"), w) + reset}
	choiceAt := []int{-1}
	// A title is one line of context, never raw terminal text. Keep at most
	// two wrapped rows so it can't push the choices or hint out of the window.
	title := strings.Join(strings.Fields(visible(p.title)), " ")
	titleRows := wrapped(title, w-4)
	if len(titleRows) > 2 {
		titleRows = titleRows[:2]
		titleRows[1] = ansi.Truncate(titleRows[1], max(1, w-5), "") + "…"
	}
	for _, l := range titleRows {
		rows = append(rows, line(pale+"\x1b[1m", l))
		choiceAt = append(choiceAt, -1)
	}
	text := wrapped(p.detail, w-4)
	var tail []string
	var tailChoices []int
	hint := ""
	if p.term != nil {
		screen := strings.Split(p.term.Render(), "\n")
		for len(screen) > 0 && strings.TrimSpace(ansi.Strip(screen[len(screen)-1])) == "" {
			screen = screen[:len(screen)-1]
		}
		for _, l := range screen {
			tail = append(tail, line(pale, strings.TrimRight(ansi.Strip(l), " \r")))
			tailChoices = append(tailChoices, -1)
		}
		// The request is only context here. It is shown in full for approval.
		if room := max(1, a.h-len(rows)-len(tail)-1); len(text) > min(room, 6) {
			text = append(text[:min(room, 6)-1:min(room, 6)-1], "…")
		}
		hint = local("输入密码后按 Enter · Esc 取消", "Type the password, then Enter · Esc cancels")
	} else {
		for i, c := range p.choices() {
			mark, style := "  ", muted
			if i == p.choice {
				mark, style = "› ", selectedBG+pale+"\x1b[1m"
			}
			tail = append(tail, line(style, mark+c.name+"  "+c.about))
			tailChoices = append(tailChoices, i)
		}
		hint = local("↑↓ 选择 · Enter 确认 · Esc 拒绝", "↑↓ choose · Enter confirms · Esc denies")
	}
	fixed := len(rows) + len(tail) + 1
	p.page = max(1, min(len(text), max(a.h*2/3, promptRows)-fixed, a.h-fixed))
	p.top = max(0, min(p.top, len(text)-p.page))
	if p.top+p.page >= len(text) {
		p.read = true
	} else {
		more := fmt.Sprintf(local("还有 %d 行，PgDn 翻到末尾才能允许 · ", "%d more lines, PgDn to the end to allow · "), len(text)-p.top-p.page)
		hint = more + hint
	}
	for _, l := range text[p.top : p.top+p.page] {
		rows = append(rows, line(accent, l))
		choiceAt = append(choiceAt, -1)
	}
	rows = append(rows, tail...)
	choiceAt = append(choiceAt, tailChoices...)
	rows = append(rows, line(muted, hint))
	choiceAt = append(choiceAt, -1)
	if len(rows) > a.h {
		drop := len(rows) - a.h
		rows = rows[drop:]
		choiceAt = choiceAt[drop:]
	}
	p.choiceAt = choiceAt
	p.first = len(rows)
	for i, c := range choiceAt {
		if c >= 0 {
			p.first = i
			break
		}
	}
	p.rows = rows
	return rows
}
