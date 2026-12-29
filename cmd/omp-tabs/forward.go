package main

import (
	"bytes"
	"image/color"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// The launcher paints OMP's screen itself, so nothing OMP tells the terminal
// gets through on its own. This file answers what OMP asks and relays what
// omp-tabs.yml allows. Image data can't be relayed: it belongs to a place on
// a screen the launcher scrolls and redraws.

const askColor = "\x1b]11;?\x1b\\"

// outerTerminal is what the launcher learned from the terminal around it, and
// what it last told it.
type outerTerminal struct {
	out                     io.Writer
	kitty                   bool
	dropKeys                string
	background              color.Color
	title, progress, cursor string
	titleSaved              bool
}

func (o *outerTerminal) write(s string) {
	out := o.out
	if out == nil {
		out = os.Stdout
	}
	_, _ = io.WriteString(out, s)
}

// restore undoes everything the launcher still has set.
func (o *outerTerminal) restore() string {
	var s string
	if o.titleSaved {
		s += "\x1b[23;2t"
	}
	if o.progress != "" {
		s += "\x1b]9;4;0;\x1b\\"
	}
	if o.cursor != "" {
		s += "\x1b[0 q"
	}
	return s + o.dropKeys + dropKeys
}

var lastReply = regexp.MustCompile(`\x1b\[\?[0-9;]*c`)

// awaitReplies gives the terminal a moment to describe its keyboard before
// the first tab starts. OMP asks once, early, and keeps the answer. Whatever
// else arrives meanwhile is returned too.
func awaitReplies(events <-chan event, limit time.Duration) (early event) {
	if keyRecords {
		return early
	}
	timeout := time.After(limit)
	for !lastReply.Match(early.data) {
		select {
		case e := <-events:
			early.data = append(early.data, e.data...)
			if e.ended {
				early.ended, early.err = true, e.err
				return early
			}
		case <-timeout:
			return early
		}
	}
	return early
}

// reply handles an answer from the outer terminal. None is ever typed.
func (a *app) reply(seq string) {
	o := &a.outer
	switch {
	case strings.HasPrefix(seq, colorReply):
		if c := ansi.XParseColor(seq[len(colorReply):]); c != nil {
			o.background = c
			for _, t := range a.tabs {
				if t.vt != nil {
					t.vt.SetDefaultBackgroundColor(c)
				}
			}
		}
	case keyRecords || o.dropKeys != "":
	case strings.HasSuffix(seq, "u"):
		o.kitty = true
		o.dropKeys = "\x1b[<u"
		o.write("\x1b[>1u")
	case strings.HasSuffix(seq, "c"):
		o.dropKeys = "\x1b[>4m"
		o.write("\x1b[>4;1m")
	}
}

var numbered = regexp.MustCompile(`^[0-9]+(;|$)`)
var base64Text = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)

// listen replaces the emulator's handling of what it drops or gets wrong.
func (a *app) listen(t *tab) {
	if a.outer.background != nil {
		t.vt.SetDefaultBackgroundColor(a.outer.background)
	}
	// The emulator ignores a title with a semicolon in it.
	for _, cmd := range []int{0, 2} {
		t.vt.RegisterOscHandler(cmd, func(data []byte) bool {
			if _, name, ok := bytes.Cut(data, []byte{';'}); ok {
				a.retitle(t, string(name))
			}
			return true
		})
	}
	t.vt.RegisterOscHandler(9, func(data []byte) bool {
		_, body, _ := bytes.Cut(data, []byte{';'})
		if state, ok := bytes.CutPrefix(body, []byte("4;")); ok {
			t.progress = ""
			if !bytes.HasPrefix(state, []byte{'0'}) {
				t.progress = osc(data)
			}
		} else if !numbered.Match(body) {
			a.notify(t, osc(data))
		}
		return true
	})
	t.vt.RegisterOscHandler(99, func(data []byte) bool {
		if parts := strings.SplitN(string(data), ";", 3); len(parts) == 3 && !strings.Contains(parts[1], "p=?") {
			a.notify(t, osc(data))
		}
		return true
	})
	t.vt.RegisterOscHandler(777, func(data []byte) bool {
		if bytes.HasPrefix(data, []byte("777;notify;")) {
			a.notify(t, osc(data))
		}
		return true
	})
	// Copying is one way. A program in a tab can never read the clipboard.
	t.vt.RegisterOscHandler(52, func(data []byte) bool {
		parts := strings.SplitN(string(data), ";", 3)
		if a.forward.clipboard && t == a.active && len(parts) == 3 && len(parts[2]) <= 1<<20 && base64Text.MatchString(parts[2]) {
			a.outer.write(osc(data))
		}
		return true
	})
	t.vt.RegisterCsiHandler(ansi.Command(0, ' ', 'q'), func(p ansi.Params) bool {
		t.cursor = ""
		if n, _, _ := p.Param(0, 0); n > 0 {
			t.cursor = "\x1b[" + strconv.Itoa(n) + " q"
		}
		return false // the emulator keeps its own copy
	})
	a.listenKeys(t)
}

// listenKeys follows the keyboard forms the program in a tab switches on.
// A Windows console host does this itself.
func (a *app) listenKeys(t *tab) {
	if keyRecords {
		return
	}
	csi := func(prefix, final byte, handle func(ansi.Params)) {
		t.vt.RegisterCsiHandler(ansi.Command(prefix, 0, final), func(p ansi.Params) bool {
			handle(p)
			return true
		})
	}
	param := func(p ansi.Params, i, missing int) int {
		n, _, _ := p.Param(i, missing)
		return n
	}
	csi('?', 'u', func(ansi.Params) {
		// Promise only what the outer terminal can deliver.
		if a.outer.kitty {
			t.send([]byte("\x1b[?" + strconv.Itoa(t.kitty()) + "u"))
		}
	})
	csi('>', 'u', func(p ansi.Params) {
		if a.outer.kitty && len(t.keyFlags) < 32 {
			t.keyFlags = append(t.keyFlags, param(p, 0, 0))
		}
	})
	csi('<', 'u', func(p ansi.Params) {
		t.keyFlags = t.keyFlags[:max(0, len(t.keyFlags)-max(1, param(p, 0, 1)))]
	})
	csi('=', 'u', func(p ansi.Params) {
		if !a.outer.kitty {
			return
		}
		if len(t.keyFlags) == 0 {
			t.keyFlags = []int{0}
		}
		top := &t.keyFlags[len(t.keyFlags)-1]
		switch flags := param(p, 0, 0); param(p, 1, 1) {
		case 2:
			*top |= flags
		case 3:
			*top &^= flags
		default:
			*top = flags
		}
	})
	csi('>', 'm', func(p ansi.Params) {
		if param(p, 0, 0) == 4 {
			t.otherKeys = param(p, 1, 0)
		}
	})
}

// osc spells a received command again. One with a stray control character is
// dropped, since the terminal would read the rest as something else.
func osc(data []byte) string {
	for i := 0; i < len(data); {
		b := data[i]
		if b < 0x20 || b == 0x7f {
			return ""
		}
		if b < 0x80 {
			i++
			continue
		}
		r, size := utf8.DecodeRune(data[i:])
		// Reject malformed UTF-8 (raw C1 bytes such as 0x9B) as well as
		// UTF-8-encoded C1 controls (U+0080..U+009F).
		if r == utf8.RuneError && size == 1 || r < 0xa0 {
			return ""
		}
		i += size
	}
	return "\x1b]" + string(data) + "\x1b\\"
}

func (a *app) notify(t *tab, seq string) {
	if a.forward.notify == "all" || a.forward.notify == "active" && t == a.active {
		a.outer.write(seq)
	}
}

// relay keeps the terminal's title, progress and cursor in step with the tab
// in front, including after a switch.
func (a *app) relay() {
	o, t := &a.outer, a.active
	if t == nil {
		return
	}
	var out string
	// Until OMP sets a title, the console reports the path of its program.
	// A tab without a title clears the previous tab's title instead of leaving
	// it stale, while titleSaved keeps the push/pop stack balanced on exit.
	if raw := t.windowTitle; a.forward.title && !strings.Contains(strings.ToLower(raw), "omp.exe") {
		if raw == "" {
			if o.title != "" {
				o.title = ""
				out += "\x1b]2;\x1b\\"
			}
		} else if raw != o.title {
			if !o.titleSaved {
				out += "\x1b[22;2t"
				o.titleSaved = true
			}
			o.title = raw
			out += "\x1b]2;" + raw + "\x1b\\"
		}
	}
	if a.forward.progress && t.progress != o.progress {
		o.progress = t.progress
		if out += t.progress; t.progress == "" {
			out += "\x1b]9;4;0;\x1b\\"
		}
	}
	if a.forward.cursor && t.cursor != o.cursor {
		o.cursor = t.cursor
		if out += t.cursor; t.cursor == "" {
			out += "\x1b[0 q"
		}
	}
	if out != "" {
		o.write(out)
	}
}
