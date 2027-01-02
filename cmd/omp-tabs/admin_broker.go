//go:build windows || linux

package main

// The broker owns the processes behind the tools: one-shot commands and
// terminals. The elevated helper runs one that asks and keeps an audit log.
// localTerminals runs another at the user's own privilege. What differs by
// system, such as starting, ending and approving, lives in admin_windows.go
// and admin_linux.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/DingTom23/omp-tabs/internal/stream"
	"github.com/aymanbagabas/go-pty"
)

type broker struct {
	local   bool // terminals at the caller's own privilege: no dialogs, no audit
	bypass  bool // from the settings or the command line
	private bool // serves one conversation, so a standing grant cannot leak
	granted atomic.Bool
	// prompt shows one approval and returns a choice. Without one, nothing is approved.
	prompt    func(ctx context.Context, instruction, detail, footer string, conversation bool) int
	cancels   sync.Map // request id -> *cancelSlot
	ask       sync.Mutex
	mu        sync.Mutex
	sessions  map[string]*session
	audit     sync.Mutex
	auditSink func([]byte) error // tests use an isolated sink
	onEvent   func(stream.Event)
	eventMu   sync.Mutex
	events    []stream.Event
	eventWake chan struct{}
}

func (b *broker) emitEvent(ev stream.Event) {
	if b.onEvent != nil {
		b.onEvent(ev)
		return
	}
	b.eventMu.Lock()
	if b.eventWake == nil {
		b.eventWake = make(chan struct{}, 1)
	}
	b.events = append(b.events, ev)
	if len(b.events) > stream.MaxPendingEv {
		cut := len(b.events) - stream.MaxPendingEv
		b.events = append([]stream.Event(nil), b.events[cut:]...)
	}
	wake := b.eventWake
	b.eventMu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (b *broker) drainEvents() []stream.Event {
	b.eventMu.Lock()
	defer b.eventMu.Unlock()
	if len(b.events) == 0 {
		return nil
	}
	out := b.events
	b.events = nil
	return out
}

func (b *broker) pollEvents(ctx context.Context, timeout time.Duration) []stream.Event {
	b.eventMu.Lock()
	if b.eventWake == nil {
		b.eventWake = make(chan struct{}, 1)
	}
	wake := b.eventWake
	if len(b.events) > 0 {
		out := b.events
		b.events = nil
		b.eventMu.Unlock()
		return out
	}
	b.eventMu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-wake:
		return b.drainEvents()
	case <-timer.C:
		return b.drainEvents()
	case <-ctx.Done():
		return nil
	}
}

func (b *broker) activeWatchCount() int {
	b.mu.Lock()
	list := make([]*session, 0, len(b.sessions))
	for _, s := range b.sessions {
		list = append(list, s)
	}
	b.mu.Unlock()
	total := 0
	for _, s := range list {
		if s.stream != nil {
			total += s.stream.ActiveWatchCount()
		}
	}
	return total
}

// A cancellation can arrive on its own pipe before the original request.
// Hold that decision until the sender retires the request. Never interpret an
// out-of-order cancel as an acknowledgement that the action ran.
type cancelSlot struct{ cancel context.CancelFunc }

func (b *broker) dispatch(r adminRequest) (reply adminReply) {
	if r.Op == "quit" {
		return adminReply{Text: "ok"}
	}
	if r.Op == "status" {
		b.mu.Lock()
		defer b.mu.Unlock()
		return adminReply{Status: &adminStatus{Active: true, Granted: b.granted.Load(), Terminals: len(b.sessions)}}
	}
	if r.Op == "watch_poll" {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		slot := &cancelSlot{cancel}
		if r.ID != "" {
			if old, exists := b.cancels.LoadOrStore(r.ID, slot); exists {
				if old.(*cancelSlot).cancel == nil {
					return adminReply{ActiveWatches: b.activeWatchCount()}
				}
			} else {
				defer b.cancels.CompareAndDelete(r.ID, slot)
			}
		}
		events := b.pollEvents(ctx, time.Duration(clampSeconds(r.Timeout, 20, 30))*time.Second)
		return adminReply{Events: events, ActiveWatches: b.activeWatchCount()}
	}
	if r.Op == "cancel" {
		slot := &cancelSlot{}
		if v, exists := b.cancels.LoadOrStore(r.ID, slot); exists {
			if cancel := v.(*cancelSlot).cancel; cancel != nil {
				cancel()
			}
		} else {
			// Late cancels after a completed request must not accumulate.
			time.AfterFunc(time.Minute, func() { b.cancels.CompareAndDelete(r.ID, slot) })
		}
		return adminReply{Text: "ok"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	slot := &cancelSlot{cancel}
	if old, exists := b.cancels.LoadOrStore(r.ID, slot); exists {
		if old.(*cancelSlot).cancel == nil {
			return failed("cancelled before dispatch")
		}
		return failed("duplicate request")
	}
	defer b.cancels.CompareAndDelete(r.ID, slot)
	defer func() {
		result := "complete"
		if reply.Error {
			result = "failed"
		}
		if ctx.Err() != nil {
			result = "cancelled"
		}
		if err := b.record(r, result); err != nil {
			b.granted.Store(false)
			reply.Text += "\n[Warning: could not write the audit result. Do not repeat the action.]"
		}
	}()
	switch r.Op {
	case "run":
		return b.run(ctx, r)
	case "open":
		return b.open(ctx, r)
	case "send", "read":
		return b.talk(ctx, r)
	case "query":
		return b.query(ctx, r)
	case "watch":
		return b.watch(ctx, r)
	case "resize":
		return b.resize(ctx, r)
	case "close":
		if err := b.authorize(ctx, r, fmt.Sprintf(local("关闭%s终端？", "Close %s terminal?"), adminLabel()), r.Session); err != nil {
			return refusal(err)
		}
		if ctx.Err() != nil {
			return failed("cancelled")
		}
		return b.closeSession(r.Session)
	}
	return failed("unknown operation %q", r.Op)
}

func (b *broker) authorize(ctx context.Context, r adminRequest, instruction, detail string) error {
	if b.local {
		return ctx.Err()
	}
	var err error
	decision := "private"
	// A private read, query, watch, resize or close touches only this conversation's own terminals.
	if !b.private || r.Op != "read" && r.Op != "close" && r.Op != "query" && r.Op != "watch" && r.Op != "resize" {
		decision, err = b.approve(ctx, r, instruction, detail)
	}
	if e := b.record(r, decision); e != nil {
		b.granted.Store(false)
		return errors.New("audit log unavailable, request refused")
	}
	if ctx.Err() != nil {
		if decision == "allowed conversation" {
			b.granted.Store(false)
		}
		return ctx.Err()
	}
	return err
}

var errDenied = errors.New("denied")

// approve asks the user unless bypass mode was set in the settings or on the
// command line. Dialogs come one at a time.
//
// Only a private broker offers to allow the rest of the conversation. OMP runs
// one shared process per stdio MCP server for every session in a directory and
// strips the session from each request, so on a shared server such a grant
// would also answer the agents in the neighbouring tabs.
func (b *broker) approve(ctx context.Context, r adminRequest, instruction, detail string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "cancelled", err
	}
	if b.bypass {
		return "bypass", nil
	}
	if b.granted.Load() {
		return "conversation", nil
	}
	b.ask.Lock()
	defer b.ask.Unlock()
	if err := ctx.Err(); err != nil {
		return "cancelled", err
	}
	if b.granted.Load() {
		return "conversation", nil
	}
	if utf8.RuneCountInString(detail) > 30000 || utf8.RuneCountInString(instruction) > 4000 ||
		utf8.RuneCountInString(r.Cwd) > 4096 || utf8.RuneCountInString(r.Client) > 1024 ||
		strings.ContainsRune(detail+instruction+r.Cwd+r.Client, 0) {
		return "unreviewable", errors.New("request cannot be displayed in full, refused")
	}
	who := r.Client
	if who == "" {
		who = local("未知 agent", "unknown agent")
	}
	footer := fmt.Sprintf(local("来源：%s", "From: %s"), who)
	if r.Cwd != "" {
		footer = fmt.Sprintf(local("目录：%s\n来源：%s", "Folder: %s\nFrom: %s"), r.Cwd, who)
	}
	dialogCtx, stop := context.WithTimeout(ctx, approvalWait)
	defer stop()
	answer := choiceDeny
	if b.prompt != nil {
		answer = b.prompt(dialogCtx, instruction, detail, footer, b.private)
	}
	if err := dialogCtx.Err(); err != nil {
		return "cancelled", err
	}
	switch answer {
	case choiceAllow:
		return "allowed", nil
	case choiceConversation:
		if !b.private {
			return "denied", errDenied
		}
		b.granted.Store(true)
		return "allowed conversation", nil
	}
	if ctx.Err() != nil {
		return "cancelled", ctx.Err()
	}
	return "denied", errDenied
}

func refusal(err error) adminReply {
	if errors.Is(err, errDenied) {
		return failed("The user denied this request. Do not repeat it unchanged; ask the user if it is still needed.")
	}
	return failed("%v", err)
}

// Keep request and outcome linked without logging raw input, directory names,
// dialog titles, terminal handles or the content of refused requests.
func (b *broker) record(r adminRequest, decision string) error {
	if b.local {
		return nil
	}
	op := r.Op
	if op == "send" && r.CtrlC {
		op = "interrupt"
	}
	line, err := json.Marshal(map[string]any{"time": time.Now().UTC().Format(time.RFC3339Nano), "request": r.ID, "op": op, "decision": decision})
	if err != nil {
		return err
	}
	b.audit.Lock()
	defer b.audit.Unlock()
	line = append(line, '\n')
	if b.auditSink != nil {
		return b.auditSink(line)
	}
	dir, err := auditDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "admin-audit.log")
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return errors.New("audit target is not a regular file")
		}
		if st.Size() > 8<<20 {
			if err := os.Rename(path, path+".1"); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, auditMode)
	if err != nil {
		return err
	}
	_, err = f.Write(line)
	return errors.Join(err, f.Close())
}

type capture struct {
	mu    sync.Mutex
	head  []byte
	tail  []byte
	total int
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	c.total += n
	if room := keepHead - len(c.head); room > 0 {
		k := min(room, len(p))
		c.head = append(c.head, p[:k]...)
		p = p[k:]
	}
	c.tail = append(c.tail, p...)
	if len(c.tail) > 4*keepTail {
		c.tail = append([]byte(nil), c.tail[len(c.tail)-keepTail:]...)
	}
	return n, nil
}

func (c *capture) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	tail := c.tail
	if len(tail) > keepTail {
		tail = tail[len(tail)-keepTail:]
		for i := 0; i < 3 && len(tail) > 0 && !utf8.RuneStart(tail[0]); i++ {
			tail = tail[1:]
		}
	}
	omitted := c.total - len(c.head) - len(tail)
	if omitted <= 0 {
		return cleanOutput(append(append([]byte(nil), c.head...), tail...))
	}
	head := c.head
	// Only trim an incomplete final rune. Leave other output that isn't UTF-8
	// to cleanOutput.
	if !utf8.Valid(head) && len(head) > 0 {
		k := len(head) - 1
		for k > 0 && !utf8.RuneStart(head[k]) {
			k--
		}
		if !utf8.FullRune(head[k:]) && utf8.Valid(head[:k]) {
			omitted += len(head) - k
			head = head[:k]
		}
	}
	return fmt.Sprintf("%s\n… %d bytes omitted …\n%s", cleanOutput(head), omitted, cleanOutput(tail))
}

func (b *broker) run(ctx context.Context, r adminRequest) adminReply {
	l, err := commandLaunch(r.Shell, r.Command, !b.local)
	if err != nil {
		return failed("%v", err)
	}
	if r.Cwd != "" {
		if st, err := os.Stat(r.Cwd); err != nil || !st.IsDir() {
			return failed("cwd %q is not a folder", r.Cwd)
		}
	}
	err = b.authorize(ctx, r, fmt.Sprintf(local("允许 agent 以%s身份运行这条命令吗？", "Allow the agent to run this command as %s?"), adminLabel()), l.used+"  ›  "+r.Command)
	if err != nil {
		return refusal(err)
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return failed("%v", err)
	}
	defer rd.Close()
	start := time.Now()
	cmd, err := startPiped(ctx, l, r.Cwd, b.childEnv(), wr)
	_ = wr.Close()
	if err != nil {
		return failed("could not start %s: %v", l.used, err)
	}
	out := &capture{}
	copied := make(chan struct{})
	go func() { _, _ = io.Copy(out, rd); close(copied) }()
	timeout := time.Duration(clampSeconds(r.Timeout, runTimeout, maxRunTimeout)) * time.Second
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	stopped := ""
	select {
	case <-cmd.done:
	case <-timer.C:
		stopped = fmt.Sprintf("timed out after %s", timeout)
	case <-ctx.Done():
		stopped = "cancelled"
	}
	cleanupErr := stopJob(cmd.job)
	select {
	case <-cmd.done:
		cleanupErr = errors.Join(cleanupErr, cmd.err)
	case <-time.After(time.Second):
		return failed("process exit not confirmed: %v", cleanupErr)
	}
	select {
	case <-copied:
	case <-time.After(500 * time.Millisecond):
		cleanupErr = errors.Join(cleanupErr, errors.New("output pipe did not close"))
	}
	code := cmd.code
	text := out.text()
	head := fmt.Sprintf("exit code %d · %s · %s as %s", code, time.Since(start).Round(100*time.Millisecond), l.used, adminName)
	if stopped != "" {
		head = stopped
	}
	if cleanupErr != nil {
		head += " · cleanup not confirmed: " + cleanupErr.Error()
	}
	if text != "" {
		head += "\n" + text
	}
	return adminReply{Text: head, Error: stopped != "" || code != 0 || cleanupErr != nil}
}

// ---- Interactive sessions on a pseudo console.

type session struct {
	id, title string
	p         pty.Pty
	job       jobHandle
	mu        sync.Mutex // guards log and last
	log       *screenLog
	stream    *stream.Log
	last      time.Time
	wake      chan struct{}
	exited    chan struct{}
	code      int
	turn      sync.Mutex // one send or read at a time
	closing   sync.Once
	stopErr   error
}

func (s *session) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (b *broker) open(ctx context.Context, r adminRequest) adminReply {
	if r.SpoolFile != "" && !b.local {
		return failed("spool_file is only supported on normal (non-admin) terminals")
	}
	b.mu.Lock()
	full := len(b.sessions) >= maxSessions
	b.mu.Unlock()
	if full {
		return failed("too many %ss; close one with shell_close", b.noun())
	}
	l, err := terminalLaunch(r.Shell, r.Command, !b.local)
	if err != nil {
		return failed("%v", err)
	}
	title := l.used
	if strings.TrimSpace(r.Command) != "" {
		title = r.Command
	}
	if r.Cwd != "" {
		if st, err := os.Stat(r.Cwd); err != nil || !st.IsDir() {
			return failed("cwd %q is not a folder", r.Cwd)
		}
	}
	err = b.authorize(ctx, r, fmt.Sprintf(local("允许 agent 打开%s终端吗？", "Allow the agent to open a terminal as %s?"), adminLabel()), title)
	if err != nil {
		return refusal(err)
	}
	p, err := pty.New()
	if err != nil {
		return failed("pseudo console: %v", err)
	}
	if err = p.Resize(sessionColumns, sessionRows); err != nil {
		_ = p.Close()
		return failed("pseudo console: %v", err)
	}
	spoolPath := ""
	keepSpool := false
	if r.SpoolFile != "" && b.local {
		spoolPath = r.SpoolFile
		if !filepath.IsAbs(spoolPath) {
			if r.Cwd != "" {
				spoolPath = filepath.Join(r.Cwd, spoolPath)
			} else if cwd, err := os.Getwd(); err == nil {
				spoolPath = filepath.Join(cwd, spoolPath)
			}
		}
		keepSpool = true
	}
	// Reserve the output file before executing anything. A rejected log
	// path must not leave a command running or cause side effects on retry.
	id := terminalID()
	st, err := stream.NewLog(id, spoolPath, keepSpool, b.local, b.emitEvent)
	if err != nil {
		_ = p.Close()
		return failed("could not initialize stream log: %v", err)
	}
	start := time.Now()
	c, err := startOnPty(ctx, l, r.Cwd, b.childEnv(), p)
	if err != nil {
		st.Close()
		_ = p.Close()
		return failed("could not start terminal: %v", err)
	}
	s := &session{id: id, stream: st, title: title, p: p, job: c.job, log: newScreenLog(sessionColumns, sessionRows), wake: make(chan struct{}, 1), exited: make(chan struct{})}
	b.mu.Lock()
	if len(b.sessions) >= maxSessions || ctx.Err() != nil {
		b.mu.Unlock()
		_ = s.stop()
		return failed("terminal opening cancelled or limit reached")
	}
	for b.sessions[s.id] != nil {
		s.id = terminalID()
		st.SetSessionID(s.id)
	}
	b.sessions[s.id] = s
	b.mu.Unlock()

	go func() { // terminal replies such as cursor reports go back to the program
		buf := make([]byte, 1024)
		for {
			n, err := s.log.vt.Read(buf)
			if n > 0 {
				_, _ = p.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				s.mu.Lock()
				_, _ = s.log.vt.Write(buf[:n])
				s.last = time.Now()
				s.mu.Unlock()
				if s.stream != nil {
					_, _ = s.stream.Write(buf[:n])
				}
				s.poke()
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		<-c.done
		s.code = int(c.code)
		if c.err != nil {
			s.code = -1
		}
		time.Sleep(200 * time.Millisecond) // let the last output arrive
		if s.stream != nil {
			s.stream.NotifyExit(s.code)
		}
		close(s.exited)
		s.poke()
	}()
	plan, _ := planFor(adminRequest{Op: "open", Timeout: r.Timeout}, nil)
	plan.idle = 1500 * time.Millisecond
	text := s.collect(ctx, plan, start)
	if ctx.Err() != nil {
		b.closeSession(s.id)
		return failed("cancelled")
	}
	return adminReply{Session: s.id, Text: fmt.Sprintf("%s %s started: %s\n%s", capital(b.noun()), s.id, title, text)}
}

// noun names this broker's terminals in replies to the agent.
func (b *broker) noun() string {
	if b.local {
		return "terminal"
	}
	return adminName + " terminal"
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func (b *broker) find(id string) *session {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessions[terminalKey(id)]
}

func (b *broker) talk(ctx context.Context, r adminRequest) adminReply {
	s := b.find(r.Session)
	if s == nil {
		return failed("no %s %q; open one with shell_open", b.noun(), r.Session)
	}
	plan, err := planFor(r, func(expr string) (func(string) bool, error) {
		re, err := regexp.Compile(expr)
		if err != nil {
			return nil, err
		}
		return re.MatchString, nil
	})
	if err != nil {
		return failed("%v", err)
	}
	s.turn.Lock()
	defer s.turn.Unlock()
	if ctx.Err() != nil {
		return failed("cancelled")
	}
	if r.Op == "read" {
		if err := b.authorize(ctx, r, fmt.Sprintf(local("读取%s终端？", "Read %s terminal?"), adminLabel()), s.id); err != nil {
			return refusal(err)
		}
	}
	start := time.Now()
	if r.Op == "send" {
		select {
		case <-s.exited:
			return failed("terminal %s has exited with code %d; close it with shell_close", s.id, s.code)
		default:
		}
		data, shown, err := sendPayload(r)
		if err != nil {
			return failed("%v", err)
		}
		err = b.authorize(ctx, r, fmt.Sprintf(local("允许 agent 向%s终端 #%s（%s）输入吗？", "Allow the agent to type into %s terminal #%s (%s)?"), adminLabel(), s.id, shorten(s.title, 60)), shown)
		if err != nil {
			return refusal(err)
		}
		if ctx.Err() != nil {
			return failed("cancelled")
		}
		start = time.Now()
		if _, err := s.p.Write([]byte(data)); err != nil {
			return failed("could not type into session %s: %v", s.id, err)
		}
	}
	return adminReply{Text: s.collect(ctx, plan, start)}
}

// collect waits until the output is complete by plan and returns it.
func (s *session) collect(ctx context.Context, plan waitPlan, since time.Time) string {
	deadline := time.Now().Add(plan.timeout)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	note := ""
	for {
		if ctx.Err() != nil {
			return "[cancelled]"
		}
		s.mu.Lock()
		text := s.log.delta(false)
		last := s.last
		prompt := s.log.waiting()
		s.mu.Unlock()
		quiet := time.Since(last)
		if last.Before(since) && (text == "" || plan.fresh) {
			quiet = time.Since(since)
		}
		exited := false
		select {
		case <-s.exited:
			exited = true
		default:
		}
		done := false
		switch {
		case exited:
			done, note = true, fmt.Sprintf("[session %s exited with code %d]", s.id, s.code)
		case plan.matches(text):
			done = true
		case prompt && quiet >= 250*time.Millisecond && (!plan.fresh || last.After(since)):
			// After a send, a prompt counts once the program has answered: the
			// one still on screen may be the old one, before any echo arrived.
			done = true
		case (last.After(since) || !plan.fresh && text != "") && quiet >= plan.idle:
			done = true
		}
		if !done && time.Now().After(deadline) {
			done = true
			note = fmt.Sprintf("[still running after %s; call shell_read for more output]", plan.timeout)
		}
		if done {
			s.mu.Lock()
			if ctx.Err() != nil {
				s.mu.Unlock()
				return "[cancelled]"
			}
			if !s.last.Equal(last) && note == "" {
				s.mu.Unlock()
				continue
			}
			text = s.log.delta(true)
			s.mu.Unlock()
			text = clip([]byte(text))
			if text == "" {
				text = "(no new output)"
			}
			if note != "" {
				text += "\n" + note
			}
			return text
		}
		select {
		case <-s.wake:
		case <-tick.C:
		case <-ctx.Done():
		}
	}
}

func (b *broker) query(ctx context.Context, r adminRequest) adminReply {
	s := b.find(r.Session)
	if s == nil {
		return failed("no %s %q; open one with shell_open", b.noun(), r.Session)
	}
	if err := b.authorize(ctx, r, fmt.Sprintf(local("查询%s终端？", "Query %s terminal?"), adminLabel()), s.id); err != nil {
		return refusal(err)
	}
	if r.QueryMode == "screen" {
		s.mu.Lock()
		text := s.log.snapshot()
		s.mu.Unlock()
		return adminReply{Text: text}
	}
	if s.stream == nil {
		return failed("stream log unavailable for %s", s.id)
	}
	text, err := s.stream.Query(stream.QueryReq{
		Mode:     r.QueryMode,
		Pattern:  r.Pattern,
		Exclude:  r.Exclude,
		FromLine: r.FromLine,
		ToLine:   r.ToLine,
		Limit:    r.Limit,
		Context:  r.Context,
	})
	if err != nil {
		return failed("%v", err)
	}
	return adminReply{Text: text}
}

func (b *broker) watch(ctx context.Context, r adminRequest) adminReply {
	s := b.find(r.Session)
	if s == nil {
		return failed("no %s %q; open one with shell_open", b.noun(), r.Session)
	}
	if err := b.authorize(ctx, r, fmt.Sprintf(local("管理%s终端监控？", "Manage %s terminal watches?"), adminLabel()), s.id); err != nil {
		return refusal(err)
	}
	if s.stream == nil {
		return failed("stream log unavailable for %s", s.id)
	}
	action := r.WatchAction
	if action == "" {
		action = "list"
	}
	switch action {
	case "add":
		w, err := s.stream.AddWatch(stream.WatchReq{
			Label:         r.Label,
			Pattern:       r.Pattern,
			Exclude:       r.Exclude,
			OnExit:        r.OnExit,
			Mode:          r.WatchMode,
			Wake:          r.Wake,
			ContextBefore: r.ContextBefore,
			ContextAfter:  r.ContextAfter,
			CooldownMs:    r.CooldownMs,
		})
		if err != nil {
			return failed("%v", err)
		}
		target := w.Pattern
		if target == "" && w.OnExit {
			target = "on_exit"
		} else if w.OnExit {
			target += " + on_exit"
		}
		labelPart := ""
		if w.Label != "" {
			labelPart = " (" + w.Label + ")"
		}
		return adminReply{
			Text:          fmt.Sprintf("Watch %s added on %s%s: %s [mode=%s, wake=%s, before=%d, after=%d, cooldown=%dms]", w.ID, s.id, labelPart, target, w.Mode, w.Wake, w.ContextBefore, w.ContextAfter, w.CooldownMs),
			ActiveWatches: b.activeWatchCount(),
		}
	case "list":
		list := s.stream.ListWatches()
		if len(list) == 0 {
			return adminReply{Text: fmt.Sprintf("No watches on %s.", s.id), ActiveWatches: b.activeWatchCount()}
		}
		var out strings.Builder
		fmt.Fprintf(&out, "Watches on %s:\n", s.id)
		for _, w := range list {
			state := "done"
			if w.Active {
				state = "active"
			}
			desc := w.Pattern
			if desc == "" && w.OnExit {
				desc = "on_exit"
			} else if w.OnExit {
				desc += " + on_exit"
			}
			label := ""
			if w.Label != "" {
				label = " (" + w.Label + ")"
			}
			fmt.Fprintf(&out, "- %s [%s · %s · wake=%s · hits=%d]%s %s\n", w.ID, state, w.Mode, w.Wake, w.Hits, label, desc)
		}
		return adminReply{Text: strings.TrimRight(out.String(), "\n"), ActiveWatches: b.activeWatchCount()}
	case "remove":
		if !s.stream.RemoveWatch(r.WatchID) {
			return adminReply{Text: fmt.Sprintf("no watch %q on %s", r.WatchID, s.id), Error: true, ActiveWatches: b.activeWatchCount()}
		}
		return adminReply{Text: fmt.Sprintf("Watch %s removed from %s.", r.WatchID, s.id), ActiveWatches: b.activeWatchCount()}
	case "clear":
		n := s.stream.ClearWatches()
		return adminReply{Text: fmt.Sprintf("Cleared %d watch(es) from %s.", n, s.id), ActiveWatches: b.activeWatchCount()}
	default:
		return failed("unknown watch action %q", action)
	}
}

func (b *broker) resize(ctx context.Context, r adminRequest) adminReply {
	s := b.find(r.Session)
	if s == nil {
		return failed("no %s %q; open one with shell_open", b.noun(), r.Session)
	}
	if err := b.authorize(ctx, r, fmt.Sprintf(local("调整%s终端 #%s 的大小？", "Resize %s terminal #%s?"), adminLabel(), s.id), fmt.Sprintf("%dx%d", r.Cols, r.Rows)); err != nil {
		return refusal(err)
	}
	if ctx.Err() != nil {
		return failed("cancelled")
	}
	if err := s.resize(r.Cols, r.Rows); err != nil {
		return failed("could not resize terminal %s: %v", s.id, err)
	}
	return adminReply{Text: fmt.Sprintf("%s %s resized to %dx%d", capital(b.noun()), s.id, r.Cols, r.Rows)}
}

// resize changes the pseudo console and the emulator that watches it. The
// emulator changes first so the program's redraw is captured at the new size.
func (s *session) resize(cols, rows int) error {
	s.mu.Lock()
	oldW, oldH := s.log.vt.Width(), s.log.vt.Height()
	s.log.vt.Resize(cols, rows)
	if err := s.p.Resize(cols, rows); err != nil {
		s.log.vt.Resize(oldW, oldH)
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.poke()
	return nil
}

func (s *session) stop() error {
	s.closing.Do(func() {
		s.stopErr = endTerminal(s.job, s.p)
		_ = s.log.vt.Close()
		if s.stream != nil {
			s.stream.Close()
		}
	})
	return s.stopErr
}

// closeSession ends a terminal. Session in the reply names a terminal this
// broker no longer has: closed now, even when ending its processes was not
// confirmed, or already gone. Only then does the caller stop routing to it.
func (b *broker) closeSession(id string) adminReply {
	s := b.find(id)
	if s == nil {
		out := failed("no %s %q", b.noun(), id)
		out.Session = terminalKey(id)
		return out
	}
	b.mu.Lock()
	delete(b.sessions, s.id)
	b.mu.Unlock()
	if err := s.stop(); err != nil {
		return adminReply{Session: s.id, Text: fmt.Sprintf("terminal cleanup not confirmed: %v", err), Error: true}
	}
	return adminReply{Session: s.id, Text: fmt.Sprintf("%s %s closed", capital(b.noun()), s.id)}
}

func (b *broker) closeAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, s := range b.sessions {
		s.stop()
		delete(b.sessions, id)
	}
}

// withoutSessionEnv drops OMP Tabs' session markers. A program started in a
// terminal must not inherit the tab's channel or ACTIVE flag: otherwise an
// `omp-tabs` started there is refused as already running, and a nested `omp`
// could mistake itself for the outer tab's extension host.
func withoutSessionEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(name), "OMP_TABS_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// localTerminals serves interactive terminals at the caller's own privilege,
// in this process: the same sessions as the elevated helper, without
// approvals, audit or elevation.
func localTerminals(onEvent func(stream.Event)) (adminCaller, func()) {
	b := &broker{local: true, private: true, sessions: map[string]*session{}, onEvent: onEvent}
	stopOnSignal(b.closeAll)
	return func(ctx context.Context, r adminRequest) adminReply {
		done := make(chan adminReply, 1)
		go func() { done <- b.dispatch(r) }()
		select {
		case out := <-done:
			return out
		case <-ctx.Done():
			b.dispatch(adminRequest{ID: r.ID, Op: "cancel"})
			return failed("cancelled")
		}
	}, b.closeAll
}
