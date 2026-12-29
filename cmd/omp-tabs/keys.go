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
	keys    *keymap
	records bool // the console was asked for key records
	partial []byte
	high    rune // first half of a surrogate pair
	pending []byte
	since   time.Time
	pasting bool
}

const (
	colorReply = "\x1b]11;"
	pasteEnd   = "\x1b[201~"
)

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
	settle := func() {
		if len(text) > 0 {
			s.tokens(h, text)
			text = nil
		}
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
			text = s.character(text, r)
			continue
		}
		// The relayed bytes before this key may have opened or closed a paste.
		if !s.pasting || len(s.pending) > 0 || bytes.IndexByte(text, 27) >= 0 {
			settle()
		}
		if s.pasting {
			// The host picks some key that types each pasted character, such
			// as Ctrl+J for a line feed. Only the character was pasted.
			if r.down != 0 {
				text = s.character(text, r)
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
		s.press(h, press{seq: []byte(seq), record: raw, vk: r.vk}, max(1, r.repeat))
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
	if len(s.pending) > 0 {
		p = append(s.pending, p...)
		s.pending = nil
	}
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
				// Settings handles control keys locally. A PTY can deliver
				// e.g. Ctrl+U and Enter together in a single read.
				// Ctrl+O is resolved by typeKey even without a keymap entry.
				return b == '\x0f' || bound || h.owns(c)
			}); q >= 0 {
				if q > 0 {
					h.typeKey(press{seq: p[:q]})
				}
				s.press(h, press{seq: p[q : q+1]}, 1)
				p = p[q+1:]
				continue
			}
		}
		if i < 0 {
			h.typeKey(press{seq: p})
			return
		}
		if i > 0 {
			h.typeKey(press{seq: p[:i]})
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
		case seq == "\x1b[200~":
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
