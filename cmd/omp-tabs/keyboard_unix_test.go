//go:build linux || darwin

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// The test binary plays all three parts: the test, the launcher in a PTY and
// the program in its tab. That covers the keyboard without a copy of OMP.
func TestMain(m *testing.M) {
	switch {
	case len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "admin-"):
		main() // the server beside the agent, and the helper that runs as root
	case ompStubArgs(os.Args[1:]):
		// The launcher starts tabs with --session-id=<uuid>; stay alive like
		// OMP so roster/ownership assertions do not race an instant exit.
		ompStubMain()
	case os.Getenv("OMP_TABS_TEST_INSIDE") == "agent":
		if os.Getenv("OMP_TABS_ACTIVE") == "" {
			main()
		} else {
			agentInTab()
		}
	case os.Getenv("OMP_TABS_TEST_INSIDE") == "":
		os.Exit(m.Run())
	case os.Getenv("OMP_TABS_ACTIVE") == "":
		main()
	default:
		programInTab(os.Getenv("OMP_TABS_TEST_INSIDE"))
	}
}

// programInTab logs every byte it reads. As "omp" it negotiates the keyboard
// like OMP does. As "editor" it asks for nothing.
func programInTab(kind string) {
	if _, err := term.MakeRaw(os.Stdin.Fd()); err != nil {
		panic(err)
	}
	log, err := os.OpenFile(os.Getenv("OMP_TABS_TEST_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	if kind == "omp" {
		fmt.Print("\x1b[?u\x1b[c")
	} else {
		fmt.Print("ready")
	}
	buf := make([]byte, 4096)
	asked := kind == "omp"
	var answer []byte
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		in := buf[:n]
		if asked {
			// The two replies can arrive in separate reads.
			answer = append(answer, in...)
			if bytes.HasSuffix(answer, []byte("c")) {
				if bytes.HasPrefix(answer, []byte("\x1b[?0u")) {
					fmt.Print("\x1b[>5uready kitty")
				} else {
					fmt.Print("\x1b[>4;2mready xterm")
				}
				asked = false
			}
			continue
		}
		log.Write(in)
		if bytes.IndexByte(in, 'q') >= 0 {
			return
		}
	}
}

type rawOutput struct {
	sync.Mutex
	bytes.Buffer
}

func (c *rawOutput) Write(p []byte) (int, error) {
	c.Lock()
	defer c.Unlock()
	return c.Buffer.Write(p)
}
func (c *rawOutput) text() string { c.Lock(); defer c.Unlock(); return c.String() }

func TestKeyboardProtocols(t *testing.T) {
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "omp-tabs")
	if err := os.WriteFile(bin, self, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range launcherAssets {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Shift+Enter, Ctrl+J, Ctrl+C, Alt+K, text and Esc as each terminal
	// spells them, and what each program may see. Alt+K is unbound; Alt+P is
	// the quick switcher shortcut.
	type keys []string
	kitty := keys{"\x1b[13;2u", "\x1b[106;5u", "\x1b[99;5u", "\x1b[107;3u", "中", "\x1b[27u"}
	xterm := keys{"\x1b[27;2;13~", "\n", "\x03", "\x1bk", "中", "\x1b"}
	plain := keys{"\r", "\n", "\x03", "\x1bk", "中", "\x1b"}
	for _, tc := range []struct {
		name, inside, ready string
		kitty               bool
		send, want          keys
		on, off             string
		delay               time.Duration // of the terminal's replies, as over SSH
	}{
		{"kitty terminal, OMP", "omp", "ready kitty", true, kitty, kitty, "\x1b[>1u", "\x1b[<u", 0},
		{"kitty terminal, slow link", "omp", "ready kitty", true, kitty, kitty, "\x1b[>1u", "\x1b[<u", 150 * time.Millisecond},
		{"kitty terminal, editor", "editor", "ready", true, kitty, plain, "\x1b[>1u", "\x1b[<u", 0},
		{"xterm, OMP", "omp", "ready xterm", false, xterm, xterm, "\x1b[>4;1m", "\x1b[>4m", 0},
		{"xterm, editor", "editor", "ready", false, xterm, plain, "\x1b[>4;1m", "\x1b[>4m", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			log := filepath.Join(home, "keys")
			pt, err := pty.New()
			if err != nil {
				t.Fatal(err)
			}
			if err := pt.Resize(80, 20); err != nil {
				t.Fatal(err)
			}
			cmd := pt.Command(bin)
			cmd.Dir = home
			cmd.Env = []string{"HOME=" + home, "XDG_STATE_HOME=" + home, "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "OMP_TABS_SOUND=off",
				"OMP_TABS_OMP=" + bin, "OMP_TABS_TEST_INSIDE=" + tc.inside, "OMP_TABS_TEST_LOG=" + log}
			screen, raw := cvt.NewSafeEmulator(80, 20), &rawOutput{}
			if tc.kitty {
				screen.RegisterCsiHandler(ansi.Command('?', 0, 'u'), func(ansi.Params) bool {
					screen.Emulator.SendText("\x1b[?0u")
					return true
				})
			}
			w := &testWindow{t: t, p: pt, vt: screen, done: make(chan error, 1)}
			t.Cleanup(w.stop)
			w.stopChild = startTestWindow(t, cmd)
			go func() { w.done <- cmd.Wait() }()
			go io.Copy(io.MultiWriter(raw, screen), pt)
			go func() {
				time.Sleep(tc.delay)
				io.Copy(pt, screen)
			}()
			w.has(tc.ready)
			want := ""
			for i, key := range tc.send {
				want += tc.want[i]
				w.send(key)
				for until := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
					got, _ := os.ReadFile(log)
					if string(got) == want {
						break
					}
					if time.Now().After(until) {
						t.Fatalf("sent %q\ngot  %q\nwant %q", key, got, want)
					}
				}
			}
			w.send("q")
			select {
			case err := <-w.done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the launcher did not exit")
			}
			time.Sleep(100 * time.Millisecond)
			out := raw.text()
			enter, on, off, leave := strings.Index(out, "\x1b[?1049h"), strings.Index(out, tc.on), strings.LastIndex(out, tc.off), strings.LastIndex(out, "\x1b[?1049l")
			if enter < 0 || on < enter || off < on || leave < off {
				t.Fatalf("keyboard mode must be set and undone on the launcher's own screen: %d %d %d %d", enter, on, off, leave)
			}
		})
	}
}
