package main

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const doubleEscWindow = 500 * time.Millisecond

func isEsc(b []byte) bool {
	c, ok := readChord(b)
	return ok && c == chord{keyEsc, 0}
}

type pointer struct {
	code, x, y int
	release    bool
}

// A press is one key, or a run of typed text. A Windows console also gives
// the original record, which the program in the tab can read in full.
type press struct {
	seq    []byte
	record []byte
	vk     int
	// textStream marks a press produced by the parser's text-stream path
	// (relayed IME/composed text, or strict's text-enter classification).
	// CR/LF in seq are inline text, never a submit key. Programmatic typeIn
	// and physical keys through press() never carry this mark.
	textStream bool
}

type inputHandler interface {
	typeKey(press)
	keyUp(vk int, record []byte)
	owns(chord) bool // the page in front has its own use for this shortcut
	action(int)
	pointer(pointer)
	pasteMode(bool)
	focus(bool)
	reply(string)
}

type parser struct {
	keys         *keymap
	records      bool // the console was asked for key records
	partial      []byte
	high         rune // first half of a surrogate pair
	pending      []byte
	since        time.Time
	pasting      bool
	imeEnter     string        // keys.imeEnter: off, smart or strict; empty means smart
	imeWindow    time.Duration // strict no-key window; zero means 80ms
	now          func() time.Time
	lastNonASCII time.Time
}

const (
	colorReply = "\x1b]11;"
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

const defaultIMEEnterWindow = 80 * time.Millisecond

// imeMode returns the effective keys.imeEnter mode. An unset parser follows
// the empty-config default, smart.
func (s *parser) imeMode() string {
	switch s.imeEnter {
	case "off", "smart", "strict":
		return s.imeEnter
	default:
		return "smart"
	}
}

func (s *parser) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *parser) strictWindow() time.Duration {
	if s.imeWindow > 0 {
		return s.imeWindow
	}
	return defaultIMEEnterWindow
}

func (s *parser) recentNonASCII(now time.Time) bool {
	if s.lastNonASCII.IsZero() {
		return false
	}
	elapsed := now.Sub(s.lastNonASCII)
	return elapsed >= 0 && elapsed <= s.strictWindow()
}

func (s *parser) flush(h inputHandler) {
	if len(s.partial)+len(s.pending) == 0 {
		return
	}
	quiet := time.Since(s.since)
	if quiet <= 65*time.Millisecond {
		return
	}
	if len(s.partial) > 0 {
		p := s.partial
		s.partial = nil
		s.tokens(h, p)
	}
	if s.pasting && strings.HasPrefix(pasteEnd, string(s.pending)) {
		// A paste always ends with its marker. Typing half of it would leave
		// every later key read as pasted text.
		return
	}
	if bytes.HasPrefix(s.pending, []byte(colorReply)) {
		// The rest of a reply can be late, but it must never be typed.
		if quiet > time.Second {
			s.pending = nil
		}
		return
	}
	if len(s.pending) > 0 {
		p := s.pending
		s.pending = nil
		// A lone Alt+[ or Alt+O can't be told from the start of a sequence
		// until it times out. It can still be a shortcut.
		s.press(h, press{seq: p}, 1)
	}
}

// feed takes console input apart. Key records become presses here. All other
// bytes, including those a record relays, go on to tokens.
func (s *parser) feed(h inputHandler, p []byte) {
	if !s.records {
		s.tokens(h, p)
		return
	}
	if len(s.partial) > 0 {
		p = append(s.partial, p...)
		s.partial = nil
	}
	var text []byte
	relayedText := false
	relayedInFeed := false
	settle := func() {
		if len(text) > 0 {
			s.emitTokens(h, text, relayedText)
			text = nil
			relayedText = false
		}
	}
	addCharacter := func(text []byte, r keyRecord) []byte {
		before := len(text)
		text = s.character(text, r)
		if len(text) > before {
			relayedText = true
			relayedInFeed = true
		}
		return text
	}
	for len(p) > 0 {
		i := bytes.IndexByte(p, 27)
		if i < 0 {
			text = append(text, p...)
			break
		}
		text = append(text, p[:i]...)
		p = p[i:]
		r, n := readRecord(p)
		if n < 0 {
			s.partial = bytes.Clone(p)
			s.since = time.Now()
			break
		}
		if n == 0 {
			text = append(text, p[0])
			p = p[1:]
			continue
		}
		raw := p[:n]
		p = p[n:]
		if r.relayed() {
			text = addCharacter(text, r)
			continue
		}
		// Ignored records (a relayed character's key-up, modifiers) must not
		// split a relayed text run: keeping them together pairs CRLF and lets
		// one IME segment become one paste block.
		if !s.pasting {
			switch r.vk {
			case 0, vkPacket, 16, 17, vkMenu, 20, 91, 92, 93, 144, 145, 160, 161, 162, 163, 164, 165:
				continue
			}
		}
		// The relayed bytes before this key may have opened or closed a paste.
		if !s.pasting || len(s.pending) > 0 || bytes.IndexByte(text, 27) >= 0 {
			settle()
		}
		if s.pasting {
			// The host picks some key that types each pasted character, such
			// as Ctrl+J for a line feed. Only the character was pasted.
			if r.down != 0 {
				text = addCharacter(text, r)
			}
			continue
		}
		switch r.vk {
		case 0, vkPacket, 16, 17, vkMenu, 20, 91, 92, 93, 144, 145, 160, 161, 162, 163, 164, 165:
			continue
		}
		if r.down == 0 {
			h.keyUp(r.vk, raw)
			continue
		}
		seq := r.sequence()
		if seq == "" && r.state&0xf == 0 {
			continue
		}
		if len(s.pending) > 0 {
			h.typeKey(press{seq: s.pending})
			s.pending = nil
		}
		mode := s.imeMode()
		plainEnter := r.vk == int(keyEnter) && r.state&0x1f == 0
		if mode == "strict" && plainEnter && (relayedInFeed || s.recentNonASCII(s.clock())) {
			// Strict treats this Enter as IME/text input: keep the record so
			// local editors and full-screen pages see the original key, but
			// mark it so the composer inserts a newline instead of submitting.
			k := press{seq: []byte("\r"), record: raw, vk: r.vk, textStream: true}
			for range max(1, min(r.repeat, 1000)) {
				h.typeKey(k)
			}
		} else {
			s.press(h, press{seq: []byte(seq), record: raw, vk: r.vk}, max(1, r.repeat))
		}
		relayedInFeed = false
		if mode == "strict" {
			// A physical key breaks the non-ASCII burst. This also makes the
			// second Enter after an intercepted one submit normally.
			s.lastNonASCII = time.Time{}
		}
	}
	settle()
}

func (s *parser) character(text []byte, r keyRecord) []byte {
	unit := rune(r.char)
	if unit == 0 {
		return text
	}
	for range max(1, min(r.repeat, 1000)) {
		switch {
		case unit >= 0xd800 && unit < 0xdc00:
			s.high = unit
		case s.high != 0:
			text = utf8.AppendRune(text, utf16.DecodeRune(s.high, unit))
			s.high = 0
		default:
			text = utf8.AppendRune(text, unit)
		}
	}
	return text
}

func (s *parser) shortcuts() *keymap {
	if s.keys != nil {
		return s.keys
	}
	return defaultKeys
}

func (s *parser) press(h inputHandler, k press, repeat int) {
	c, action, bound := s.shortcuts().lookup(k.seq)
	if !bound && len(k.seq) > 1 && k.seq[0] == 27 && k.seq[1] >= utf8.RuneSelf {
		// Alt with a key of another script, such as Cyrillic: shortcuts name
		// the key on a US layout. The key still types what it typed.
		var latin byte
		r, _ := utf8.DecodeRune(k.seq[1:])
		switch {
		case k.vk >= 'A' && k.vk <= 'Z':
			latin = byte(k.vk) + 'a' - 'A'
			if unicode.IsUpper(r) {
				latin = byte(k.vk)
			}
		case !unicode.IsUpper(r):
			latin = byte(plainKey(k.vk))
		}
		if latin != 0 {
			c, action, bound = s.shortcuts().lookup([]byte{27, latin})
		}
	}
	if bound && !scrolls(action) && action != globalDetails && !h.owns(c) {
		h.action(action)
		return
	}
	if repeat > 1 && k.record != nil {
		r, _ := readRecord(k.record)
		r.repeat = 1
		k.record = []byte(r.String())
	}
	for range min(repeat, 1000) {
		h.typeKey(k)
	}
}

// The console can deliver an escape sequence across several reads. Treat
// bracketed pastes as literal text even if they contain a shortcut sequence.
func (s *parser) tokens(h inputHandler, p []byte) {
	s.emitTokens(h, p, false)
}

func (s *parser) emitTokens(h inputHandler, p []byte, fromText bool) {
	if len(s.pending) > 0 {
		p = append(s.pending, p...)
		s.pending = nil
	}
	mode := s.imeMode()
	now := s.clock()
	blockText := false
	printable, nonASCII, hasCR, multiline := scanIMEBlock(p, s.pasting)
	if mode != "off" {
		if fromText {
			blockText = true
		} else if printable && hasCR && (nonASCII || multiline) {
			// Plain VT input is a raw byte stream: a single ASCII line ending
			// in CR is an ordinary submit, even when the terminal, a paste or
			// automation coalesces it into one read. Only non-ASCII or
			// multiline blocks are IME/text-stream commits whose CR stays in
			// the composer.
			blockText = true
		} else if mode == "strict" && !s.pasting && bytes.Equal(p, []byte("\r")) && s.recentNonASCII(now) {
			blockText = true
			s.lastNonASCII = time.Time{}
		}
		if mode == "strict" && nonASCII && !fromText {
			s.lastNonASCII = now
		}
	}
	if mode == "strict" && fromText && nonASCII {
		s.lastNonASCII = now
	}
	mark := blockText
	for len(p) > 0 {
		i := bytes.IndexByte(p, 27)
		if !s.pasting {
			// Typed text can share a read with a control character.
			run := p
			if i >= 0 {
				run = p[:i]
			}
			if q := slices.IndexFunc(run, func(b byte) bool {
				if b >= 32 {
					return false
				}
				c, _, bound := s.shortcuts().lookup([]byte{b})
				// A text-stream line break is literal text in the composer;
				// never let it trigger a launcher shortcut. Local editors
				// still split it exactly as they did with this guard off.
				if mark && (b == '\r' || b == '\n') && !h.owns(c) {
					return false
				}
				// Settings handles control keys locally. A PTY can deliver
				// e.g. Ctrl+U and Enter together in a single read.
				// Ctrl+O is resolved by typeKey even without a keymap entry.
				return b == '\x0f' || bound || h.owns(c)
			}); q >= 0 {
				if q > 0 {
					h.typeKey(press{seq: p[:q], textStream: mark})
				}
				s.press(h, press{seq: p[q : q+1]}, 1)
				p = p[q+1:]
				continue
			}
		}
		if i < 0 {
			h.typeKey(press{seq: p, textStream: mark})
			return
		}
		if i > 0 {
			h.typeKey(press{seq: p[:i], textStream: mark})
			p = p[i:]
		}
		if s.pasting {
			const end = pasteEnd
			if bytes.HasPrefix(p, []byte(end)) {
				h.pasteMode(false)
				s.pasting = false
				p = p[len(end):]
				continue
			}
			if strings.HasPrefix(end, string(p[:min(len(p), len(end))])) {
				break
			}
			h.typeKey(press{seq: p[:1]})
			p = p[1:]
			continue
		}
		if len(p) < 2 {
			break
		}
		// Never pair two Esc bytes into one sequence; the first is a standalone
		// Esc and the second may be another Esc or start the next sequence.
		if p[1] == 27 {
			h.typeKey(press{seq: p[:1]})
			p = p[1:]
			continue
		}
		if strings.HasPrefix(colorReply, string(p[:min(len(p), len(colorReply))])) {
			end := bytes.IndexAny(p[1:], "\x07\x1b")
			if end < 0 && len(p) < 96 {
				break
			}
			if end >= 0 {
				end++
				stop := end + 1
				if p[end] == 27 {
					if stop == len(p) {
						break
					}
					if p[stop] == '\\' {
						stop++
					} else {
						stop-- // cut short by the next sequence
					}
				}
				h.reply(string(p[:end]))
				p = p[stop:]
				continue
			}
		}
		n := 2
		if p[1] == '[' || p[1] == 'O' {
			for n < len(p) && (p[n] < 0x40 || p[n] > 0x7e) && n < 96 {
				n++
			}
			if n == len(p) {
				break
			}
			n++
		} else if size := sequenceLen(p[1:]); size > len(p)-1 {
			break
		} else {
			n = 1 + size
		}
		seq := string(p[:n])
		switch {
		case seq == pasteStart:
			s.pasting = true
			h.pasteMode(true)
		case seq == "\x1b[I", seq == "\x1b[O":
			h.focus(seq == "\x1b[I")
		case strings.HasPrefix(seq, "\x1b[?") && (seq[n-1] == 'u' || seq[n-1] == 'c'):
			h.reply(seq)
		case strings.HasPrefix(seq, "\x1b[<") && (seq[n-1] == 'M' || seq[n-1] == 'm'):
			vals := strings.Split(seq[3:n-1], ";")
			if len(vals) == 3 {
				b, e := strconv.Atoi(vals[0])
				x, f := strconv.Atoi(vals[1])
				y, g := strconv.Atoi(vals[2])
				if e == nil && f == nil && g == nil && b >= 0 && x > 0 && y > 0 {
					h.pointer(pointer{b, x, y, seq[n-1] == 'm'})
				}
			}
		default:
			s.press(h, press{seq: p[:n]}, 1)
		}
		p = p[n:]
	}
	if len(p) != 0 {
		s.pending = bytes.Clone(p)
		s.since = time.Now()
	}
}

// scanIMEBlock reports whether a token block contains external printable or
// non-ASCII text (outside escapes and bracketed paste), whether it has a
// carriage return outside a paste block, and whether printable text follows a
// line break (multiline text). Escape payload bytes do not count as typed
// text; paste contents are already protected by the paste markers.
func scanIMEBlock(p []byte, pasting bool) (printable, nonASCII, hasCR, multiline bool) {
	afterBreak := false
	for i := 0; i < len(p); {
		if pasting {
			j := bytes.Index(p[i:], []byte(pasteEnd))
			if j < 0 {
				return
			}
			i += j + len(pasteEnd)
			pasting = false
			continue
		}
		if bytes.HasPrefix(p[i:], []byte(pasteStart)) {
			pasting = true
			i += len(pasteStart)
			continue
		}
		if p[i] == 27 {
			n := escapeLength(p[i:])
			if n < 1 {
				n = 1
			}
			i += n
			continue
		}
		r, size := utf8.DecodeRune(p[i:])
		if r == utf8.RuneError && size == 1 {
			if p[i] >= utf8.RuneSelf {
				nonASCII = true
			}
			i++
			continue
		}
		if r == '\r' {
			hasCR = true
			afterBreak = true
		} else if r == '\n' {
			afterBreak = true
		} else if unicode.IsPrint(r) {
			printable = true
			if afterBreak {
				multiline = true
			}
		}
		if r >= utf8.RuneSelf {
			nonASCII = true
		}
		i += size
	}
	return
}

// escapeLength estimates the byte length of the escape sequence at p[0] for
// block scanning. The real token parser stays authoritative.
func escapeLength(p []byte) int {
	if len(p) < 2 {
		return 1
	}
	switch p[1] {
	case '[':
		for i := 2; i < len(p); i++ {
			if p[i] >= 0x40 && p[i] <= 0x7e {
				return i + 1
			}
		}
		return len(p)
	case ']', 'P', 'X', '^', '_':
		for i := 2; i < len(p); i++ {
			if p[i] == 0x07 {
				return i + 1
			}
			if p[i] == 27 && i+1 < len(p) && p[i+1] == '\\' {
				return i + 2
			}
		}
		return len(p)
	case 'O':
		if len(p) >= 3 {
			return 3
		}
		return len(p)
	}
	_, size := utf8.DecodeRune(p[1:])
	if size < 1 {
		size = 1
	}
	return 1 + size
}

// sequenceLen is the length of the UTF-8 character p starts with, whether or
// not all of it has arrived.
func sequenceLen(p []byte) int {
	switch c := p[0]; {
	case c >= 0xf0 && c < 0xf8:
		return 4
	case c >= 0xe0 && c < 0xf0:
		return 3
	case c >= 0xc0 && c < 0xe0:
		return 2
	}
	return 1
}

// sequence encodes the pointer for the program in the tab. The optional
// argument is the current top-bar height in rows; without it the historical
// one-row offset is kept.
func (p pointer) sequence(barRows ...int) []byte {
	rows := 1
	if len(barRows) > 0 && barRows[0] > 0 {
		rows = barRows[0]
	}
	end := "M"
	if p.release {
		end = "m"
	}
	return []byte(fmt.Sprintf("\x1b[<%d;%d;%d%s", p.code, p.x, max(1, p.y-rows), end))
}
