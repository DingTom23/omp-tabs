package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type pointer struct {
	code, x, y int
	release    bool
}

type inputHandler interface {
	typeIn([]byte)
	action(int)
	pointer(pointer)
	pasteMode(bool)
	focus(bool)
}

type parser struct {
	pending []byte
	since   time.Time
	pasting bool
}

func (s *parser) flush(h inputHandler) {
	if len(s.pending) > 0 && time.Since(s.since) > 65*time.Millisecond {
		h.typeIn(s.pending)
		s.pending = nil
	}
}

// The console can deliver an escape sequence across several reads. Treat
// bracketed pastes as literal text even if they contain a shortcut sequence.
func (s *parser) feed(h inputHandler, p []byte) {
	if len(s.pending) > 0 {
		p = append(s.pending, p...)
		s.pending = nil
	}
	for len(p) > 0 {
		i := bytes.IndexByte(p, 27)
		if !s.pasting {
			if q := bytes.IndexByte(p, 17); q >= 0 && (i < 0 || q < i) {
				if q > 0 {
					h.typeIn(p[:q])
				}
				h.action(recentTab)
				p = p[q+1:]
				continue
			}
		}
		if i < 0 {
			h.typeIn(p)
			return
		}
		if i > 0 {
			h.typeIn(p[:i])
			p = p[i:]
		}
		if s.pasting {
			const end = "\x1b[201~"
			if bytes.HasPrefix(p, []byte(end)) {
				h.pasteMode(false)
				s.pasting = false
				p = p[len(end):]
				continue
			}
			if strings.HasPrefix(end, string(p[:min(len(p), len(end))])) {
				break
			}
			h.typeIn(p[:1])
			p = p[1:]
			continue
		}
		if len(p) < 2 {
			break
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
		}
		seq := string(p[:n])
		switch seq {
		case "\x1b[113;5u", "\x1b[27;5;113~":
			h.action(recentTab)
		case "\x1bb", "\x1bB", "\x1b[98;3u":
			h.action(toggleSidebar)
		case "\x1bw", "\x1bW", "\x1b[119;3u":
			h.action(closeActive)
		case "\x1bt", "\x1bT", "\x1b[116;3u", "\x1b[116;4u", "\x1b[116;6u":
			h.action(addTab)
		case "\x1b[1;3D", "\x1b,":
			h.action(prevTab)
		case "\x1b[1;3C", "\x1b.":
			h.action(nextTab)
		case "\x1b[200~":
			s.pasting = true
			h.pasteMode(true)
		case "\x1b[I", "\x1b[O":
			h.focus(seq == "\x1b[I")
		default:
			switch {
			case n == 2 && p[1] >= '1' && p[1] <= '9':
				h.action(int(p[1] - '1'))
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
				h.typeIn(p[:n])
			}
		}
		p = p[n:]
	}
	if len(p) != 0 {
		s.pending = bytes.Clone(p)
		s.since = time.Now()
	}
}

func (p pointer) sequence() []byte {
	end := "M"
	if p.release {
		end = "m"
	}
	return []byte(fmt.Sprintf("\x1b[<%d;%d;%d%s", p.code, p.x, max(1, p.y-1), end))
}
