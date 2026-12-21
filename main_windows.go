package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"charm.land/cvt"
	"github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
)

type event struct {
	t     *tab
	data  []byte
	ended bool
	err   error
}
type tab struct {
	channel            string
	scroll             int
	closeSent, confirm time.Time
	label
	p       pty.Pty
	vt      *cvt.Emulator
	modes   map[int]bool
	out     chan []byte
	done    chan struct{}
	started time.Time
	painted bool
}
type app struct {
	sel                       *selection
	clipboard                 func(string) error
	copiedUntil               time.Time
	controlDir                string
	serial                    int
	closeDown                 *tab
	foldDown                  *tab
	foldID                    string
	exe, cwd, folder, config  string
	tabs                      []*tab
	hits                      []hit
	current, w, h, first      int
	frames                    []string
	active                    *tab
	events                    chan event
	chimes                    chan string
	dirty, barDirty, clickBar bool
	dragSource                *tab
	dragMoved                 bool
	notice                    string
	until                     time.Time
}

// Keep both sides of each ConPTY serviced even when another tab has focus.
// The single UI goroutine owns all emulators and tab selection.
func (t *tab) pump(cmd *pty.Cmd, events chan<- event) {
	go func() {
		for {
			select {
			case <-t.done:
				return
			case b := <-t.out:
				if _, err := t.p.Write(b); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		// Responses to terminal queries such as cursor position and device attributes.
		buf := make([]byte, 4096)
		for {
			n, err := t.vt.Read(buf)
			if n > 0 {
				t.send(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 32768)
		for {
			n, err := t.p.Read(buf)
			if n > 0 {
				events <- event{t: t, data: bytes.Clone(buf[:n])}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		close(t.done)
		events <- event{t: t, ended: true, err: err}
		_ = t.p.Close()
	}()
}

func (t *tab) send(data []byte) {
	if len(data) == 0 {
		return
	}
	select {
	case <-t.done:
	case t.out <- bytes.Clone(data):
	}
}

func (a *app) spawn() error {
	p, err := pty.New()
	if err != nil {
		return err
	}
	if err = p.Resize(a.w, a.h); err != nil {
		p.Close()
		return err
	}
	// No shell and no interpolated command line. Every tab starts fresh in the
	// folder from which this group was launched, never in the user's home by default.
	a.serial++
	channel := filepath.Join(a.controlDir, fmt.Sprintf("%d.close", a.serial))
	cmd := p.Command(a.exe, "--config", a.config, "--extension", filepath.Join(filepath.Dir(a.exe), "omp-tabs-host.ts"))
	cmd.Dir = a.cwd
	cmd.Env = append(os.Environ(), "OMP_TABS_ACTIVE=1", "OMP_TABS_OVERLAY="+a.config, "OMP_TABS_CHANNEL="+channel, "OMP_TABS_FOLDS=1", "OMP_TABS_LANG="+uiLanguage)
	if a.chimes != nil {
		cmd.Env = append(cmd.Env, "OMP_TABS_CHIMES=1")
	}
	if err = cmd.Start(); err != nil {
		p.Close()
		return err
	}
	t := &tab{p: p, vt: cvt.NewEmulator(a.w, a.h), label: label{number: len(a.tabs) + 1}, modes: map[int]bool{},
		out: make(chan []byte, 128), done: make(chan struct{}), started: time.Now()}
	t.channel = channel
	t.vt.SetScrollbackSize(4096)
	t.vt.SetCallbacks(cvt.Callbacks{
		Title: func(raw string) {
			name, busy, wait := title(raw, a.folder)
			if t.name != name || t.busy != busy || t.waiting != wait {
				if a.active != t && ((t.busy && !busy) || wait) {
					t.unread = true
				}
				t.name = name
				t.busy = busy
				t.waiting = wait
				a.barDirty = true
			}
		},
		Bell: func() {
			if t != a.active {
				t.unread = true
				a.barDirty = true
			}
		},
		EnableMode:  func(m ansi.Mode) { t.modes[m.Mode()] = true },
		DisableMode: func(m ansi.Mode) { delete(t.modes, m.Mode()) },
	})
	a.tabs = append(a.tabs, t)
	t.pump(cmd, a.events)
	a.selectTab(len(a.tabs) - 1)
	return nil
}

func (a *app) selectTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	a.deselect()
	if a.active != nil && a.active != a.tabs[i] {
		a.focus(false)
	}
	a.active = a.tabs[i]
	a.current = i
	a.hits = nil
	a.active.unread = false
	a.frames = nil
	a.dirty = true
	a.barDirty = true
	a.focus(true)
}
func (a *app) action(i int) {
	switch i {
	case closeActive:
		a.requestClose(a.current)
		return
	case ignore:
		return
	case addTab:
		if err := a.spawn(); err != nil {
			a.alert("New tab: " + err.Error())
		}
		return
	case nextTab:
		i = (a.current + 1) % len(a.tabs)
	case prevTab:
		i = (a.current + len(a.tabs) - 1) % len(a.tabs)
	}
	if i != a.current {
		a.selectTab(i)
	}
}
func (a *app) alert(s string) {
	a.notice = clean(s)
	a.until = time.Now().Add(4 * time.Second)
	a.barDirty = true
}
func (a *app) typeIn(b []byte) {
	if a.sel.showing() {
		if string(b) == "\x03" || string(b) == "\x1b[99;5u" || string(b) == "\x1b[99;6u" {
			a.copySelection()
			return
		}
		a.deselect()
		if string(b) == "\x1b" {
			return
		}
	}
	t := a.active
	if !t.vt.IsAltScreen() {
		switch string(b) {
		case "\x1b[5~":
			a.scrollBy(max(1, a.h-2))
			return
		case "\x1b[6~":
			a.scrollBy(-max(1, a.h-2))
			return
		}
		if t.scroll != 0 {
			t.scroll = 0
			a.dirty = true
		}
	}
	t.send(b)
}
func (a *app) scrollBy(delta int) {
	t := a.active
	t.scroll = max(0, min(t.vt.ScrollbackLen(), t.scroll+delta))
	a.dirty = true
}
func (a *app) pasteMode(on bool) {
	if a.active.modes[2004] {
		if on {
			a.typeIn([]byte("\x1b[200~"))
		} else {
			a.typeIn([]byte("\x1b[201~"))
		}
	}
}
func (a *app) focus(on bool) {
	if a.active != nil && a.active.modes[1004] {
		if on {
			a.typeIn([]byte("\x1b[I"))
		} else {
			a.typeIn([]byte("\x1b[O"))
		}
	}
}
func (a *app) pointer(p pointer) {
	if a.selectionMouse(p) {
		return
	}
	if a.handleFold(p) {
		return
	}
	if a.handleX(p) {
		return
	}
	if p.y == 1 && p.code == 32 && a.dragSource != nil {
		a.dragMoved = true
		return
	}
	if p.release && a.clickBar {
		if p.y == 1 && a.dragSource != nil && a.dragMoved {
			dst := tabAt(a.hits, p.x-1)
			from := slices.Index(a.tabs, a.dragSource)
			if dst >= 0 && dst < len(a.tabs) && from >= 0 && dst != from {
				if from < dst {
					copy(a.tabs[from:dst], a.tabs[from+1:dst+1])
				} else {
					copy(a.tabs[dst+1:from+1], a.tabs[dst:from])
				}
				a.tabs[dst] = a.dragSource
				for i, t := range a.tabs {
					t.number = i + 1
				}
				a.current = dst
				a.barDirty = true
				a.hits = nil
			}
		}
		a.dragSource = nil
		a.clickBar = false
		a.dragMoved = false
		return
	}
	if p.y == 1 {
		if !p.release && p.code == 0 {
			a.clickBar = true
			id := tabAt(a.hits, p.x-1)
			a.dragSource = nil
			a.dragMoved = false
			if id >= 0 && id < len(a.tabs) {
				a.dragSource = a.tabs[id]
			}
			a.action(id)
		} else if !p.release && p.code == 64 {
			a.action(prevTab)
		} else if !p.release && p.code == 65 {
			a.action(nextTab)
		}
		if p.release {
			a.clickBar = false
		}
		return
	}
	if a.clickBar {
		if p.code >= 32 && p.code < 64 {
			return
		}
		a.clickBar = false
		a.dragSource = nil
	}
	t := a.active
	if t.modes[1000] || t.modes[1002] || t.modes[1003] {
		t.send(p.sequence())
	} else if !t.vt.IsAltScreen() && !p.release {
		if p.code == 64 {
			a.scrollBy(3)
		} else if p.code == 65 {
			a.scrollBy(-3)
		}
	}
}

func (a *app) remove(t *tab, err error) {
	idx := slices.Index(a.tabs, t)
	if idx < 0 {
		return
	}
	t.removeChannel()
	_ = t.vt.Close()
	a.tabs = slices.Delete(a.tabs, idx, idx+1)
	for i, remaining := range a.tabs {
		remaining.number = i + 1
	}
	a.hits = nil
	a.barDirty = true
	if t == a.active {
		a.active = nil
		if len(a.tabs) > 0 {
			a.selectTab(min(idx, len(a.tabs)-1))
		}
	} else if idx < a.current {
		a.current--
	}
	if err != nil {
		a.alert(fmt.Sprintf("Tab %d: %v", t.number, err))
	}
}

func size() (int, int, error) {
	var info windows.ConsoleScreenBufferInfo
	err := windows.GetConsoleScreenBufferInfo(windows.Stdout, &info)
	return int(info.Window.Right - info.Window.Left + 1), int(info.Window.Bottom - info.Window.Top + 1), err
}
func (a *app) resize() {
	w, h, err := size()
	if err != nil || w < 10 || h < 4 {
		return
	}
	h--
	if w == a.w && h == a.h {
		return
	}
	a.deselect()
	a.w = w
	a.h = h
	a.hits = nil
	a.frames = nil
	a.dirty = true
	a.barDirty = true
	for _, t := range a.tabs {
		t.vt.Resize(w, h)
		_ = t.p.Resize(w, h)
	}
}
func (a *app) paint() {
	if !a.copiedUntil.IsZero() && time.Now().After(a.copiedUntil) {
		a.copiedUntil = time.Time{}
		a.barDirty = true
	}
	if a.notice != "" && time.Now().After(a.until) {
		a.notice = ""
		a.barDirty = true
	}
	if !a.barDirty && !a.dirty {
		return
	}
	t := a.active
	if t.vt.IsAltScreen() {
		t.scroll = 0
	} else {
		t.scroll = min(t.scroll, t.vt.ScrollbackLen())
	}
	var out strings.Builder
	if a.barDirty || a.frames == nil {
		labels := make([]label, len(a.tabs))
		for i, s := range a.tabs {
			labels[i] = s.label
		}
		line, hits, first := bar(labels, a.current, a.w, a.first)
		if !a.copiedUntil.IsZero() && len(hits) > 0 && a.w-hits[len(hits)-1].to >= 10 {
			line = ansi.Cut(line, 0, a.w-10) + reset + bg + "\x1b[38;2;131;205;162m" + local("✓ 已复制  ", "✓ Copied  ") + reset
		}
		a.first = first
		if a.notice != "" {
			line = "\x1b[33m" + cut(a.notice, a.w) + reset
			hits = nil
		}
		a.hits = hits
		out.WriteString("\x1b[H\x1b[2K" + line)
		a.barDirty = false
	}
	if a.dirty {
		lines := strings.Split(t.vt.Render(), "\n")
		if a.frames == nil {
			a.frames = make([]string, a.h)
			for i := range a.frames {
				a.frames[i] = "\x00"
			}
		}
		for y := 0; y < a.h; y++ {
			line := ""
			if y < t.scroll {
				row := t.vt.Scrollback().Line(t.vt.ScrollbackLen() - t.scroll + y)
				line = cut(row.Render(), a.w)
			} else if y-t.scroll < len(lines) {
				line = strings.TrimSuffix(lines[y-t.scroll], "\r")
			}
			if !t.painted && time.Since(t.started) < 2*time.Second && y == 1 {
				line = muted + "  Starting omp…" + reset
			}
			if a.sel.showing() {
				line = a.sel.line(y, a.w, true)
			}
			if a.frames[y] != line {
				fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K%s%s", y+2, line, reset)
				a.frames[y] = line
			}
		}
		a.dirty = false
	}
	pos := t.vt.CursorPosition()
	fmt.Fprintf(&out, "\x1b[%d;%dH", max(2, min(a.h+1, pos.Y+2)), max(1, min(a.w, pos.X+1)))
	if !t.vt.CursorHidden() && t.scroll == 0 && !a.sel.showing() {
		out.WriteString("\x1b[?25h")
	}
	fmt.Fprint(os.Stdout, "\x1b[?25l"+out.String())
}

func readConsole(in chan<- event) {
	buf := make([]uint16, 8192)
	var lead uint16
	for {
		var n uint32
		err := windows.ReadConsole(windows.Stdin, &buf[0], uint32(len(buf)), &n, nil)
		if err != nil || n == 0 {
			if err == nil {
				err = io.EOF
			}
			in <- event{err: err, ended: true}
			return
		}
		data := buf[:n]
		if lead != 0 {
			data = append([]uint16{lead}, data...)
			lead = 0
		}
		if last := data[len(data)-1]; last >= 0xd800 && last <= 0xdbff {
			lead = last
			data = data[:len(data)-1]
		}
		if len(data) > 0 {
			in <- event{data: []byte(string(utf16.Decode(data)))}
		}
	}
}

const version = "1.4.0"

// Prefer a pinned OMP installation. Never pick up omp.exe from the project
// being worked on through a relative PATH component.
func resolveOMP(dir string) (string, error) {
	if env := os.Getenv("OMP_TABS_OMP"); env != "" {
		if !filepath.IsAbs(env) || !strings.EqualFold(filepath.Ext(env), ".exe") {
			return "", errors.New("OMP_TABS_OMP must be an absolute path to an executable")
		}
		if f, e := os.Stat(env); e != nil || f.IsDir() {
			return "", errors.New("OMP_TABS_OMP does not point to a file")
		}
		return env, nil
	}
	sibling := filepath.Join(dir, "omp.exe")
	if f, e := os.Stat(sibling); e == nil && !f.IsDir() {
		return sibling, nil
	}
	if path, e := exec.LookPath("omp.exe"); e == nil && filepath.IsAbs(path) {
		return path, nil
	}
	return "", errors.New("omp.exe not found. Install Oh My Pi, then set OMP_TABS_OMP to its full path or add its directory to PATH")
}

func run() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(self)
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	exe, err := resolveOMP(dir)
	if err != nil {
		return err
	}
	config := filepath.Join(dir, "omp-tabs.yml")
	for _, p := range []string{exe, config, filepath.Join(dir, "omp-tabs-host.ts"), filepath.Join(dir, "omp-tabs-folds.ts")} {
		if _, err := os.Stat(p); err != nil {
			return err
		}
	}
	if os.Getenv("OMP_TABS_ACTIVE") == "1" {
		return errors.New("already running in OMP Tabs; use Alt+T")
	}
	w, h, err := size()
	if err != nil || w < 10 || h < 4 {
		return errors.New("start omp-tabs inside a terminal")
	}
	var inMode, outMode uint32
	if err = windows.GetConsoleMode(windows.Stdin, &inMode); err != nil {
		return err
	}
	if err = windows.GetConsoleMode(windows.Stdout, &outMode); err != nil {
		return err
	}
	if err = windows.SetConsoleMode(windows.Stdout, outMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT|windows.DISABLE_NEWLINE_AUTO_RETURN); err != nil {
		return err
	}
	defer windows.SetConsoleMode(windows.Stdout, outMode)
	if err = windows.SetConsoleMode(windows.Stdin, windows.ENABLE_EXTENDED_FLAGS|windows.ENABLE_VIRTUAL_TERMINAL_INPUT|windows.ENABLE_MOUSE_INPUT|windows.ENABLE_WINDOW_INPUT); err != nil {
		return err
	}
	defer windows.SetConsoleMode(windows.Stdin, inMode)
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H\x1b[?1002h\x1b[?1006h\x1b[?2004h")
	defer fmt.Print("\x1b[0m\x1b[?2004l\x1b[?1006l\x1b[?1002l\x1b[?25h\x1b[?1049l")
	a := &app{exe: exe, cwd: cwd, folder: filepath.Base(cwd), config: config, w: w, h: h - 1, events: make(chan event, 128)}
	a.clipboard = writeSelectedText
	a.controlDir, err = os.MkdirTemp("", "omp-tabs-ctrl-")
	if err != nil {
		return err
	}
	defer a.cleanup()
	a.startSound(dir)
	if a.chimes != nil {
		defer close(a.chimes)
	}
	if err = a.spawn(); err != nil {
		return err
	}
	go readConsole(a.events)
	timer := time.NewTicker(25 * time.Millisecond)
	defer timer.Stop()
	var keys parser
	last := time.Now()
	for len(a.tabs) > 0 {
		select {
		case e := <-a.events:
			if e.t == nil {
				if e.ended {
					return e.err
				}
				keys.feed(a, e.data)
			} else if e.ended {
				a.remove(e.t, e.err)
				if len(a.tabs) == 0 {
					return e.err
				}
			} else if slices.Contains(a.tabs, e.t) {
				oldHistory := e.t.vt.ScrollbackLen()
				if _, err := e.t.vt.Write(e.data); err != nil {
					return err
				}
				if e.t.scroll > 0 {
					e.t.scroll += max(0, e.t.vt.ScrollbackLen()-oldHistory)
				}
				e.t.painted = true
				if e.t == a.active {
					a.dirty = true
				}
			}
		case now := <-timer.C:
			keys.flush(a)
			if now.Sub(last) > 120*time.Millisecond {
				a.resize()
				a.checkClose(now)
				a.checkSounds()
				last = now
			}
			a.paint()
		}
	}
	return nil
}

func main() {
	if len(os.Args) > 1 {
		fmt.Println("OMP Tabs " + version + " | Alt+T new, Alt+1…9 switch, Alt+W close, click command groups or Ctrl+O for details")
		if os.Args[1] != "--version" {
			fmt.Println("Run omp-tabs without arguments in a terminal. See README.md for setup.")
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "OMP Tabs:", err)
		os.Exit(1)
	}
}
