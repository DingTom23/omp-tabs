package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"
)

// ---- MCP side: hand every request to the launcher.

// launcherClient runs beside the agent, so it holds nothing an agent could
// use: no pipe to the broker and no say in approvals.
type launcherClient struct {
	mu              sync.Mutex
	bypass, private bool
	conn            net.Conn
	link            *link
}

func adminClient(bypass, private bool) (adminCaller, func()) {
	c := &launcherClient{bypass: bypass, private: private}
	return c.call, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.conn != nil {
			_ = c.conn.Close()
		}
	}
}

func (c *launcherClient) connect() (*link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link != nil && c.link.alive() {
		return c.link, nil
	}
	socket := os.Getenv("OMP_TABS_ADMIN_SOCKET")
	if socket == "" {
		return nil, errors.New("running commands as root works inside OMP Tabs only, with admin.mode set to ask or bypass: its window asks for the sudo password and for approval")
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return nil, fmt.Errorf("could not reach the OMP Tabs window: %w", err)
	}
	c.conn, c.link = conn, newLink(conn)
	go c.link.read(conn, func(frame) {})
	return c.link, c.link.send(frame{Hello: &adminHello{Channel: os.Getenv("OMP_TABS_CHANNEL"), Bypass: c.bypass, Private: c.private}})
}

func (c *launcherClient) call(ctx context.Context, r adminRequest) adminReply {
	if r.Op == "status" || r.Op == "revoke" || r.Op == "watch_poll" {
		// Neither starts anything.
		c.mu.Lock()
		if r.Op == "revoke" {
			c.bypass = false
		}
		l := c.link
		c.mu.Unlock()
		if l == nil || !l.alive() {
			if r.Op == "watch_poll" {
				return adminReply{}
			}
			return adminReply{Status: &adminStatus{}, Text: "revoked"}
		}
		out, err := l.call(ctx, r)
		if err != nil {
			return failed("the OMP Tabs window did not answer: %v", err)
		}
		return out
	}
	if ctx.Err() != nil {
		return failed("cancelled")
	}
	l, err := c.connect()
	if err != nil {
		return failed("%v", err)
	}
	out, err := l.call(ctx, r)
	switch {
	case ctx.Err() != nil:
		return failed("cancelled")
	case err != nil:
		return failed("the OMP Tabs window stopped answering: %v", err)
	}
	return out
}

// ---- Broker side. It runs as root and serves the launcher that holds its pipes.

func adminBroker(args []string) error {
	fs := flag.NewFlagSet("admin-broker", flag.ContinueOnError)
	image := fs.String("image", "", "")
	bypass := fs.Bool("bypass", false, "")
	private := fs.Bool("private", false, "")
	lang := fs.String("lang", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *image == "" {
		return errors.New("admin-broker is started by OMP Tabs")
	}
	if os.Geteuid() != 0 {
		return errors.New("admin-broker must run as root")
	}
	// The private copy of this program is in memory now.
	_ = os.Remove(filepath.Join(*image, "omp-tabs"))
	_ = os.Remove(filepath.Join(*image, "probe"))
	_ = os.Remove(*image)
	if *lang == "zh" || *lang == "en" {
		uiLanguage = *lang
	}
	unix.Umask(0o022) // the copy was made under a tighter one
	if err := os.Chdir("/"); err != nil {
		return err
	}
	l := newLink(os.Stdout)
	b := &broker{bypass: *bypass, private: *private, prompt: l.ask, sessions: map[string]*session{}}
	stopOnSignal(b.closeAll)
	if err := l.send(frame{Ready: true}); err != nil {
		return err
	}
	l.read(os.Stdin, func(f frame) {
		if f.Request == nil {
			return
		}
		r := *f.Request
		if r.Op == "cancel" {
			b.dispatch(r) // in order, so it can't overtake the request
			return
		}
		go func() {
			out := b.dispatch(r)
			if r.Op == "quit" {
				// /admin revoke: the terminals and the grant end with this process.
				_ = b.record(adminRequest{ID: r.ID, Op: "revoke"}, "revoked")
				b.closeAll()
				endJobs()
			}
			_ = l.send(frame{N: f.N, Reply: &out})
			if r.Op == "quit" {
				os.Exit(0)
			}
		}()
	})
	// The launcher closed its end, or is gone.
	b.closeAll()
	endJobs()
	return nil
}

// stopOnSignal ends the processes this one started before a signal ends it.
// Closing a tab hangs up OMP's whole process group, and nothing else would
// stop a process that left its terminal.
func stopOnSignal(stop func()) {
	end := make(chan os.Signal, 1)
	signal.Notify(end, unix.SIGHUP, unix.SIGINT, unix.SIGTERM)
	// Writing to a client that is gone must return an error, not end this
	// process early. Caught rather than ignored, so that children don't inherit it.
	signal.Notify(make(chan os.Signal, 1), unix.SIGPIPE)
	go func() {
		<-end
		stop()
		endJobs()
		os.Exit(0)
	}()
}

const auditMode = 0644

// auditDir returns /var/log/omp-tabs, which only root can write.
func auditDir() (string, error) {
	const dir = "/var/log/omp-tabs"
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if st, err := os.Lstat(dir); err != nil {
		return "", err
	} else if !st.IsDir() || !rootOnly(st) {
		return "", fmt.Errorf("%s is not a folder that only root can write", dir)
	}
	return dir, nil
}

// rootOnly reports whether no one but root may change what st describes.
func rootOnly(st os.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && sys.Uid == 0 && (st.Mode().Perm()&0o020 == 0 || sys.Gid == 0) && st.Mode().Perm()&0o002 == 0
}

// ---- Programs and their environment.

// launch is a resolved program. used names the shell.
type launch struct {
	args, env []string
	used      string
}

// rootPath is the search path for root: the usual system folders, without
// any that somebody else can write. /usr/local/bin often belongs to the user.
func rootPath() string {
	var dirs []string
	for _, dir := range []string{"/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin", "/run/current-system/sw/bin", "/snap/bin"} {
		if st, err := os.Stat(dir); err == nil && st.IsDir() && rootOnly(st) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, ":")
}

// findShell looks for a shell. As root it never uses the caller's PATH,
// which lists folders where an agent could put a bash of its choosing.
func findShell(name string, elevated bool) (string, bool) {
	if !elevated {
		p, err := exec.LookPath(name)
		if err == nil && filepath.IsAbs(p) {
			return p, true
		}
	}
	for _, dir := range strings.Split(rootPath(), ":") {
		if p := filepath.Join(dir, name); dir != "" && unix.Access(p, unix.X_OK) == nil {
			return p, true
		}
	}
	return "", false
}

func shellLaunch(shell string, elevated bool) (launch, error) {
	try := []string{shell}
	if shell == "" {
		try = []string{"bash", "sh"}
	}
	for _, name := range try {
		p, ok := findShell(name, elevated)
		if !ok {
			continue
		}
		l := launch{args: []string{p}, used: name}
		switch name {
		case "bash":
			l.args = append(l.args, "--noprofile", "--norc")
		case "zsh":
			// Its own prompt ends in %, as progress does. This one ends like the others.
			l.args, l.env = append(l.args, "-f"), []string{"PS1=%~ %(!.#.$) "}
		}
		return l, nil
	}
	return launch{}, fmt.Errorf("%s is not installed", strings.Join(try, " or "))
}

func commandLaunch(shell, command string, elevated bool) (launch, error) {
	l, err := shellLaunch(shell, elevated)
	l.args = append(l.args, "-c", "--", command)
	return l, err
}

// terminalLaunch is a shell to type into, or the program command names.
func terminalLaunch(shell, command string, elevated bool) (launch, error) {
	if strings.TrimSpace(command) != "" {
		return commandLaunch(shell, command, elevated)
	}
	l, err := shellLaunch(shell, elevated)
	l.args = append(l.args, "-i")
	return l, err
}

// childEnv is the environment of the programs the broker starts. Root's holds
// nothing of the caller's but the locale and what sudo says about the user.
// Terminals at the user's own privilege inherit theirs. TERM names what the
// terminals emulate.
func (b *broker) childEnv() []string {
	const term = "TERM=xterm-256color"
	if b.local {
		return append(withoutSessionEnv(os.Environ()), term)
	}
	home := "/root"
	if u, err := user.LookupId("0"); err == nil && u.HomeDir != "" {
		home = u.HomeDir
	}
	env := []string{"HOME=" + home, "USER=root", "LOGNAME=root", "SHELL=/bin/sh", "PATH=" + rootPath(), term}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case name == "LANG", name == "LANGUAGE", strings.HasPrefix(name, "LC_"), name == "TZ",
			name == "SUDO_USER", name == "SUDO_UID", name == "SUDO_GID":
			env = append(env, kv)
		}
	}
	return env
}

func cleanOutput(b []byte) string {
	s := strings.ToValidUTF8(string(b), "\uFFFD")
	return strings.TrimRight(strings.ReplaceAll(ansi.Strip(s), "\r\n", "\n"), "\n")
}

const stopWait = 3 * time.Second
