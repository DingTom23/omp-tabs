package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"
)

// ---- Launcher side. It starts the broker through sudo, holds its pipes and
// asks the user, so neither the password nor an approval passes the agent.

type adminGate struct {
	app        *app
	bypass     bool
	image      *os.File // this program as it was started, whatever happens to its path
	sum        [sha256.Size]byte
	listen     net.Listener
	mu         sync.Mutex
	open       map[*adminConversation]bool
	stopped    bool
	done       chan struct{}
	acceptDone chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup
}

// startAdminGate opens the socket that a tab's admin-mcp connects to.
func (a *app) startAdminGate() (func(), error) {
	nothing := func() {}
	if a.admin != "ask" && a.admin != "bypass" {
		return nothing, nil
	}
	image, err := os.Open("/proc/self/exe")
	if err != nil {
		return nothing, err
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, image); err != nil {
		return nothing, errors.Join(err, image.Close())
	}
	// Programs of the same user, the agent's included, may otherwise trace
	// this process or open the broker's pipes through /proc.
	if err = unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return nothing, errors.Join(err, image.Close())
	}
	socket := filepath.Join(a.controlDir, "admin.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return nothing, errors.Join(err, image.Close())
	}
	g := &adminGate{app: a, bypass: a.admin == "bypass", image: image, listen: ln, open: map[*adminConversation]bool{}, done: make(chan struct{}), acceptDone: make(chan struct{})}
	hash.Sum(g.sum[:0])
	a.adminSocket = socket
	go g.accept()
	return g.stop, nil
}

// closed reports whether stop has begun. A nil done channel only arises in
// hand-built tests, where the gate is not considered closed yet.
func (g *adminGate) closed() bool {
	if g == nil {
		return true
	}
	g.mu.Lock()
	stopped := g.stopped
	g.mu.Unlock()
	if stopped {
		return true
	}
	if g.done == nil {
		return false
	}
	select {
	case <-g.done:
		return true
	default:
		return false
	}
}

// goTracked starts work that must finish before stop returns. Add and the
// stopped check share g.mu so no goroutine can slip in after Wait begins.
func (g *adminGate) goTracked(fn func()) bool {
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return false
	}
	g.wg.Add(1)
	g.mu.Unlock()
	go func() {
		defer g.wg.Done()
		fn()
	}()
	return true
}

func (g *adminGate) accept() {
	if g.acceptDone != nil {
		defer close(g.acceptDone)
	}
	for {
		conn, err := g.listen.Accept()
		if err != nil {
			return
		}
		c := &adminConversation{gate: g, conn: conn, link: newLink(conn), requests: map[string]context.CancelFunc{}}
		g.mu.Lock()
		if g.stopped {
			g.mu.Unlock()
			_ = conn.Close()
			return
		}
		if g.open == nil {
			g.open = map[*adminConversation]bool{}
		}
		g.open[c] = true
		g.wg.Add(1)
		g.mu.Unlock()
		go func() {
			defer g.wg.Done()
			defer conn.Close()
			c.link.read(conn, c.handle)
			g.mu.Lock()
			delete(g.open, c)
			g.mu.Unlock()
			c.end(true)
		}()
	}
}

// stop ends every conversation and broker: listener and accepted connections
// close, pending requests and helper starts are cancelled, helper pipes, PTYs
// and prompts are released, then the image descriptor used to start root
// helpers is closed. It is idempotent and never blocks the UI teardown: after
// done is closed, ui/tab calls return instead of enqueueing work nobody reads.
func (g *adminGate) stop() {
	if g == nil {
		return
	}
	g.stopOnce.Do(func() {
		g.mu.Lock()
		g.stopped = true
		convs := make([]*adminConversation, 0, len(g.open))
		for c := range g.open {
			convs = append(convs, c)
		}
		g.mu.Unlock()
		if g.done != nil {
			close(g.done)
		}
		if g.listen != nil {
			_ = g.listen.Close()
		}
		if g.acceptDone != nil {
			select {
			case <-g.acceptDone:
			case <-time.After(time.Second):
			}
		}
		for _, c := range convs {
			if c.conn != nil {
				_ = c.conn.Close()
			}
			c.end(true)
		}
		g.wg.Wait()
		if g.image != nil {
			_ = g.image.Close()
		}
	})
}

func (g *adminGate) ui(f func()) {
	if g == nil || g.closed() {
		return
	}
	select {
	case g.app.events <- event{call: f, stamp: traceStamp()}:
	case <-g.done:
	}
}

// tab finds the tab whose OMP was given this channel.
func (g *adminGate) tab(channel string) *tab {
	if g == nil || g.closed() {
		return nil
	}
	found := make(chan *tab, 1)
	g.ui(func() {
		i := slices.IndexFunc(g.app.tabs, func(t *tab) bool { return channel != "" && t.channel == channel && !t.dormant })
		if i < 0 {
			found <- nil
			return
		}
		found <- g.app.tabs[i]
	})
	select {
	case t := <-found:
		return t
	case <-g.done:
		return nil
	}
}

// adminConversation is one admin-mcp with the broker it asked for.
type adminConversation struct {
	gate     *adminGate
	conn     net.Conn
	link     *link
	mu       sync.Mutex
	hello    adminHello
	requests map[string]context.CancelFunc
	starting *helperStart
	helper   *rootHelper
	ended    bool
}

type helperStart struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiting int
	helper  *rootHelper
	err     error
}

func (c *adminConversation) handle(f frame) {
	if f.Hello != nil {
		c.mu.Lock()
		c.hello = *f.Hello
		c.mu.Unlock()
		return
	}
	if f.Request == nil {
		return
	}
	r := *f.Request
	reply := func(out adminReply) { _ = c.link.send(frame{N: f.N, Reply: &out}) }
	switch r.Op {
	case "status":
		c.gate.goTracked(func() { reply(c.status()) })
	case "revoke":
		c.gate.goTracked(func() {
			c.end(false)
			reply(adminReply{Text: "revoked"})
		})
	case "cancel":
		c.mu.Lock()
		if cancel := c.requests[r.ID]; cancel != nil {
			cancel()
		}
		c.mu.Unlock()
	case "watch_poll":
		c.mu.Lock()
		h := c.helper
		c.mu.Unlock()
		if h == nil || !h.link.alive() {
			c.gate.goTracked(func() { reply(adminReply{}) })
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		c.mu.Lock()
		if c.ended {
			c.mu.Unlock()
			cancel()
			return
		}
		c.requests[r.ID] = cancel
		c.mu.Unlock()
		if !c.gate.goTracked(func() {
			defer func() {
				cancel()
				c.mu.Lock()
				delete(c.requests, r.ID)
				c.mu.Unlock()
			}()
			out, err := h.link.call(ctx, r)
			if ctx.Err() != nil {
				reply(adminReply{})
				return
			}
			if err != nil {
				reply(failed("the root helper stopped answering: %v", err))
				return
			}
			reply(out)
		}) {
			cancel()
			c.mu.Lock()
			delete(c.requests, r.ID)
			c.mu.Unlock()
		}
	case "run", "open", "send", "read", "query", "watch", "close":
		ctx, cancel := context.WithCancel(context.Background())
		c.mu.Lock()
		if c.ended {
			c.mu.Unlock()
			cancel()
			return
		}
		c.requests[r.ID] = cancel
		c.mu.Unlock()
		if !c.gate.goTracked(func() {
			defer func() {
				cancel()
				c.mu.Lock()
				delete(c.requests, r.ID)
				c.mu.Unlock()
			}()
			reply(c.forward(ctx, r))
		}) {
			cancel()
			c.mu.Lock()
			delete(c.requests, r.ID)
			c.mu.Unlock()
		}
	default:
		reply(failed("unknown operation %q", r.Op))
	}
}

func (c *adminConversation) forward(ctx context.Context, r adminRequest) adminReply {
	h, err := c.ensure(ctx, r)
	if err != nil {
		return failed("%v", err)
	}
	out, err := h.link.call(ctx, r)
	switch {
	case ctx.Err() != nil:
		return failed("cancelled")
	case err != nil:
		return failed("the root helper stopped answering: %v", err)
	}
	return out
}

func (c *adminConversation) status() adminReply {
	c.mu.Lock()
	h, starting := c.helper, c.starting != nil
	c.mu.Unlock()
	if h == nil || !h.link.alive() {
		return adminReply{Status: &adminStatus{Starting: starting}}
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	out, err := h.link.call(ctx, adminRequest{Op: "status"})
	if err != nil {
		return failed("helper status unavailable")
	}
	return out
}

// end stops the broker with its terminals and its grant. After a revoke the
// next one asks, whatever the configured mode.
func (c *adminConversation) end(gone bool) {
	c.mu.Lock()
	c.ended = c.ended || gone
	c.hello.Bypass = false
	h, s := c.helper, c.starting
	c.helper, c.starting = nil, nil
	if gone {
		for _, cancel := range c.requests {
			cancel()
		}
		c.requests = nil
	}
	c.mu.Unlock()
	if s != nil {
		s.cancel()
	}
	if h != nil {
		h.close(!gone)
	}
}

// ensure returns the running broker or starts one. Requests that arrive
// meanwhile share the start, and it is given up when none is left waiting.
func (c *adminConversation) ensure(ctx context.Context, r adminRequest) (*rootHelper, error) {
	c.mu.Lock()
	if c.ended {
		c.mu.Unlock()
		return nil, errors.New("the conversation ended")
	}
	if c.helper != nil && c.helper.link.alive() {
		defer c.mu.Unlock()
		return c.helper, nil
	}
	s := c.starting
	if s == nil {
		start, cancel := context.WithTimeout(context.Background(), approvalWait)
		s = &helperStart{done: make(chan struct{}), cancel: cancel}
		c.starting = s
		hello := c.hello
		startFn := func() {
			defer cancel()
			h, err := c.gate.elevate(start, hello, r)
			var orphan *rootHelper
			c.mu.Lock()
			if err == nil && c.starting != s {
				orphan = h
				h, err = nil, errors.New("the request was withdrawn, so nothing ran as root")
			}
			if c.starting == s {
				c.starting = nil
				c.helper = h
			}
			s.helper, s.err = h, err
			c.mu.Unlock()
			close(s.done)
			if orphan != nil {
				// The conversation ended while elevation was finishing. Closing
				// is tracked unless stop already owns the wait, in which case it
				// runs before this tracked function returns.
				if !c.gate.goTracked(func() { orphan.close(false) }) {
					orphan.close(false)
				}
			}
		}
		if !c.gate.goTracked(startFn) {
			c.starting = nil
			c.mu.Unlock()
			cancel()
			return nil, errors.New("the conversation ended")
		}
	}
	s.waiting++
	c.mu.Unlock()
	select {
	case <-s.done:
		return s.helper, s.err
	case <-ctx.Done():
		c.mu.Lock()
		defer c.mu.Unlock()
		if s.waiting--; s.waiting == 0 {
			s.cancel()
			if c.starting == s {
				c.starting = nil
			}
		}
		return nil, errors.New("cancelled")
	}
}

// rootHelper is one admin-broker running as root.
type rootHelper struct {
	gate   *adminGate
	tab    *tab
	in     *os.File
	out    *os.File
	link   *link
	term   pty.Pty // sudo's terminal
	ready  chan struct{}
	exited chan struct{}
	once   sync.Once
	ioWG   sync.WaitGroup
}

// loadHelper runs as root and starts the broker from a copy of the launcher
// that only root can write. The program on disk belongs to the user, so an
// agent could replace it at any time; the copy arrives through the pipe, from
// the launcher itself. /run may be mounted noexec, hence the probe.
const loadHelper = `PATH=/usr/sbin:/usr/bin:/sbin:/bin:/run/current-system/sw/bin
export PATH
umask 077
dir=
for base in /run /var/lib /root /tmp; do
  dir=$(mktemp -d "$base/omp-tabs.XXXXXXXXXX" 2>/dev/null) || continue
  printf '#!/bin/sh\n' >"$dir/probe" && chmod 700 "$dir/probe" && "$dir/probe" 2>/dev/null && break
  rm -rf "$dir"
  dir=
done
if [ -z "$dir" ]; then
  echo "found no folder to run the root helper from" >&2
  exit 1
fi
size=$1
shift
head -c "$size" >"$dir/omp-tabs" && chmod 700 "$dir/omp-tabs" && exec "$dir/omp-tabs" admin-broker "--image=$dir" "$@"
rm -rf "$dir"
exit 1`

// findSudo takes sudo only from where the system installs it, and only as a
// program that root owns: the user's PATH may name another one first.
func findSudo() (string, error) {
	for _, p := range []string{"/usr/bin/sudo", "/run/wrappers/bin/sudo", "/usr/local/bin/sudo", "/bin/sudo"} {
		st, err := os.Stat(p)
		if err == nil && st.Mode().IsRegular() && st.Mode()&os.ModeSetuid != 0 && rootOnly(st) {
			return p, nil
		}
	}
	return "", errors.New("sudo is not installed, so nothing can run as root")
}

// readImage returns this program's bytes, checked against those it started with.
func (g *adminGate) readImage() ([]byte, error) {
	st, err := g.image.Stat()
	if err != nil {
		return nil, err
	}
	data := make([]byte, st.Size())
	if _, err = g.image.ReadAt(data, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if sha256.Sum256(data) != g.sum {
		return nil, errors.New("omp-tabs was changed while it ran, so nothing was started as root; restart OMP Tabs")
	}
	return data, nil
}

func (g *adminGate) elevate(ctx context.Context, hello adminHello, r adminRequest) (*rootHelper, error) {
	t := g.tab(hello.Channel)
	if t == nil {
		return nil, errors.New("this request does not come from an open tab of this window")
	}
	image, err := g.readImage()
	if err != nil {
		return nil, err
	}
	args := []string{"/bin/sh", "-c", loadHelper, "omp-tabs", strconv.Itoa(len(image)), "--lang=" + uiLanguage}
	if g.bypass && hello.Bypass {
		args = append(args, "--bypass")
	}
	if hello.Private {
		args = append(args, "--private")
	}
	if os.Geteuid() != 0 {
		sudo, err := findSudo()
		if err != nil {
			return nil, err
		}
		// -k leaves no cached password behind that a later sudo could use.
		args = append([]string{sudo, "-k", "--"}, args...)
	}
	h := &rootHelper{gate: g, tab: t, ready: make(chan struct{}), exited: make(chan struct{})}
	out, err := h.start(args)
	if err != nil {
		return nil, fmt.Errorf("could not start sudo: %w", err)
	}
	h.ioWG.Add(2)
	go func() { // read once sudo lets the script run
		defer h.ioWG.Done()
		_, _ = h.in.Write(image)
	}()
	go func() {
		defer h.ioWG.Done()
		defer out.Close()
		h.link.read(out, h.handle)
	}()

	dismissed := make(chan struct{})
	question, screen := h.showSudo(r, func() { close(dismissed) })
	var problem error
	select {
	case <-h.ready:
	case <-h.exited:
		problem = fmt.Errorf("sudo did not start the root helper: %s", screen())
	case <-dismissed:
		problem = errors.New("the user dismissed the sudo password prompt, so nothing ran as root. Do not repeat the request unchanged; ask the user if it is still needed")
	case <-ctx.Done():
		problem = errors.New("the request was withdrawn, so nothing ran as root")
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			problem = errors.New("nobody answered the sudo password prompt, so nothing ran as root")
		}
	}
	// Close the terminal outside the UI callback: during shutdown the UI
	// loop may already be gone and must not leave the prompt PTY open.
	_ = question.term.Close()
	g.ui(func() { g.app.dropPrompts(func(p *prompt) bool { return p == question }) })
	if problem != nil {
		h.close(false)
		return nil, problem
	}
	return h, nil
}

const sudoColumns, sudoRows = 72, 8

// start runs args with the pipes as standard input and output and a terminal
// of its own for sudo to ask on.
func (h *rootHelper) start(args []string) (*os.File, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, inR.Close(), inW.Close())
	}
	defer inR.Close()
	defer outW.Close()
	fail := func(err error) (*os.File, error) { return nil, errors.Join(err, inW.Close(), outR.Close()) }
	p, err := pty.New()
	if err != nil {
		return fail(err)
	}
	if err = p.Resize(sudoColumns, sudoRows); err != nil {
		return fail(errors.Join(err, p.Close()))
	}
	slave := p.(pty.UnixPty).Slave()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = "/"
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, slave
	cmd.ExtraFiles = []*os.File{slave}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "TERM=xterm-256color"}
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); name == "LANG" || name == "LANGUAGE" || name == "TZ" || strings.HasPrefix(name, "LC_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	if err = cmd.Start(); err != nil {
		return fail(errors.Join(err, p.Close()))
	}
	_ = slave.Close()
	h.in, h.out, h.term, h.link = inW, outR, p, newLink(inW)
	go func() {
		_ = cmd.Wait()
		close(h.exited)
	}()
	return outR, nil
}

// showSudo relays sudo's terminal to a prompt, which appears with its first
// output: where sudo needs no password there is none. It returns the prompt
// and a function that gives the last thing sudo said.
func (h *rootHelper) showSudo(r adminRequest, dismiss func()) (*prompt, func() string) {
	g := h.gate
	detail := local("要以 root 身份运行 agent 的请求，需要先通过 sudo 启动辅助进程。密码只交给 sudo，agent 看不到。\n请求：",
		"Running the agent's request as root needs a helper started through sudo. Only sudo receives the password, never the agent.\nRequest: ")
	switch {
	case r.Command != "":
		detail += visible(r.Command)
	case r.Op == "open":
		detail += local("打开 root 终端", "open a terminal as root")
	default:
		detail += r.Op
	}
	// Keys arrive in order on the UI thread. One writer preserves that order
	// even when a paste and Enter arrive together. If the PTY stalls, cancel
	// the request instead of blocking the UI or sending a partial password.
	input := make(chan []byte, 256)
	done := make(chan struct{})
	stop := sync.OnceFunc(func() { close(done) })
	cancel := sync.OnceFunc(func() { stop(); dismiss() })
	write := func(b []byte) {
		select {
		case <-done:
			return
		default:
		}
		select {
		case input <- bytes.Clone(b):
		default:
			cancel()
		}
	}
	go func() {
		for {
			select {
			case <-done:
				return
			case <-h.ready:
				return
			case <-h.exited:
				return
			case b := <-input:
				select {
				case <-done:
					return
				default:
				}
				n, err := h.term.Write(b)
				clear(b)
				if err != nil || n != len(b) {
					cancel()
					return
				}
			}
		}
	}()
	p := &prompt{owner: h, t: h.tab, title: local("需要你的 sudo 密码", "Your sudo password is needed"), detail: detail,
		term:   cvt.NewEmulator(sudoColumns, sudoRows),
		keys:   write,
		answer: func(int) { cancel() },
	}
	var mu sync.Mutex
	var tail []byte
	go func() { // answers to terminal queries
		defer stop()
		buf := make([]byte, 256)
		for {
			n, err := p.term.Read(buf)
			if n > 0 {
				write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 4096)
		added := false // only the UI goroutine uses it
		for {
			n, err := h.term.Read(buf)
			if n > 0 {
				data := bytes.Clone(buf[:n])
				mu.Lock()
				tail = append(tail, data...)
				tail = tail[max(0, len(tail)-2048):]
				mu.Unlock()
				g.ui(func() {
					select {
					case <-h.ready: // no longer sudo's; there is no one to read it
						return
					case <-h.exited:
						return
					default:
					}
					if !added {
						g.app.addPrompt(p)
						added = true
					}
					if slices.Contains(g.app.prompts, p) {
						_, _ = p.term.Write(data)
						g.app.dirty = true
					}
				})
			}
			if err != nil {
				return
			}
		}
	}()
	return p, func() string {
		time.Sleep(50 * time.Millisecond) // its last words may still be on the way
		mu.Lock()
		defer mu.Unlock()
		lines := strings.FieldsFunc(ansi.Strip(string(tail)), func(r rune) bool { return r == '\r' || r == '\n' })
		for i := len(lines) - 1; i >= 0; i-- {
			if l := clean(lines[i]); l != "" {
				return l
			}
		}
		return "it exited without a message"
	}
}

func (h *rootHelper) handle(f frame) {
	g := h.gate
	switch {
	case f.Ready:
		select {
		case <-h.ready:
		default:
			close(h.ready)
		}
	case f.Dismiss:
		g.ui(func() { g.app.dropPrompts(func(p *prompt) bool { return p.owner == h && p.id == f.N }) })
	case f.Ask != nil:
		p := &prompt{owner: h, id: f.N, t: h.tab, title: f.Ask.Instruction, detail: visible(f.Ask.Detail + "\n\n" + f.Ask.Footer), conversation: f.Ask.Conversation,
			answer: func(choice int) { go func() { _ = h.link.send(frame{N: f.N, Answer: &choice}) }() }}
		g.ui(func() { g.app.addPrompt(p) })
	}
}

// close ends the broker. It cleans up when its input ends; a polite quit
// first lets it confirm that and record the revoke.
func (h *rootHelper) close(quit bool) {
	h.once.Do(func() {
		if quit {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = h.link.call(ctx, adminRequest{ID: "quit", Op: "quit"})
			stop()
		}
		_ = h.in.Close()
		select {
		case <-h.exited:
		case <-h.ready:
			select {
			case <-h.exited:
			case <-time.After(5 * time.Second):
			}
		default: // still at the password: hanging up ends sudo, which this user can't kill
		}
		if h.term != nil {
			_ = closePty(h.term)
		}
		if h.out != nil {
			_ = h.out.Close()
		}
		h.ioWG.Wait()
		if h.gate != nil {
			h.gate.ui(func() { h.gate.app.dropPrompts(func(p *prompt) bool { return p.owner == h }) })
		}
	})
}
