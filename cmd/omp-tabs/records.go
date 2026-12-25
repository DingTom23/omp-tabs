package main

import (
	"fmt"
	"unicode/utf16"
)

// win32-input-mode (CSI ? 9001 h) reports every key on a Windows console as
// CSI Vk ; Sc ; Uc ; Kd ; Cs ; Rc _. Plain VT input folds Shift+Enter into
// Enter and Ctrl+J into Ctrl+Enter, which made a line break send the prompt.
type keyRecord struct {
	vk, scan, char, down, state, repeat int
}

const (
	vkMenu   = 18
	vkPacket = 231
)

// readRecord returns the record at the start of p and its length. The length
// is zero for anything else and negative when the next read may complete it.
func readRecord(p []byte) (keyRecord, int) {
	const longest = 40
	var field [6]int
	at, digits := 0, 0
	for i, c := range p {
		switch {
		case i == 0 && c == 27, i == 1 && c == '[':
		case i < 2 || i > longest:
			return keyRecord{}, 0
		case c >= '0' && c <= '9' && digits < 6:
			field[at] = field[at]*10 + int(c-'0')
			digits++
		case c == ';' && digits > 0 && at < 5:
			at++
			digits = 0
		case c == '_' && digits > 0 && at == 5:
			return keyRecord{field[0], field[1], field[2], field[3], field[4], field[5]}, i + 1
		default:
			return keyRecord{}, 0
		}
	}
	return keyRecord{}, -1
}

func (r keyRecord) String() string {
	return fmt.Sprintf("\x1b[%d;%d;%d;%d;%d;%d_", r.vk, r.scan, r.char, r.down, r.state, r.repeat)
}

// relayed records carry a character and no key. The host spells the
// terminal's own reports, pastes and composed text with them.
func (r keyRecord) relayed() bool {
	if r.down == 0 {
		return r.vk == vkMenu && r.char != 0 // Alt+Numpad types on release
	}
	return r.vk == 0 || r.vk == vkPacket
}

var navigation = map[int]rune{
	33: keyPageUp, 34: keyPageDown, 35: keyEnd, 36: keyHome, 37: keyLeft, 38: keyUp, 39: keyRight, 40: keyDown,
	45: keyInsert, 46: keyDelete,
}

// sequence spells a pressed key the way OMP decodes the same record.
// Modifiers on their own give nothing.
func (r keyRecord) sequence() string {
	var mods uint8
	if r.state&0x10 != 0 {
		mods |= shiftMod
	}
	if r.state&0x3 != 0 {
		mods |= altMod
	}
	if r.state&0xc != 0 {
		mods |= ctrlMod
	}
	ctrl, alt := mods&ctrlMod != 0, mods&altMod != 0
	text := ""
	if r.char != 0 && !utf16.IsSurrogate(rune(r.char)) {
		text = string(rune(r.char))
	}
	if ctrl && alt && r.char >= 32 {
		return text // AltGr composed a character
	}
	key, ok := navigation[r.vk]
	if r.vk >= 112 && r.vk <= 123 {
		key, ok = keyF1-rune(r.vk-112), true
	}
	if ok {
		return string(chord{key, mods}.legacy())
	}
	switch rune(r.vk) {
	case keyEnter, keyTab, keySpace:
		if r.char > 32 {
			return text // a dead key was waiting for this one
		}
		if mods == 0 || r.vk == int(keyTab) && mods == shiftMod {
			return string(chord{rune(r.vk), mods}.legacy())
		}
		if r.vk == int(keySpace) && !ctrl {
			return string(chord{keySpace, mods &^ shiftMod}.legacy())
		}
		return fmt.Sprintf("\x1b[%d;%du", r.vk, mods+1)
	case 8:
		if mods&^altMod == 0 {
			return string(chord{keyBackspace, mods}.legacy())
		}
		return fmt.Sprintf("\x1b[127;%du", mods+1)
	case keyEsc:
		if mods == 0 {
			return "\x1b[27u"
		}
		return fmt.Sprintf("\x1b[27;%du", mods+1)
	}
	// A control character can't tell Ctrl+J from Ctrl+Enter.
	if ctrl && r.vk >= 'A' && r.vk <= 'Z' {
		return fmt.Sprintf("\x1b[%d;%du", r.vk+32, mods+1)
	}
	// Ctrl with a digit or punctuation key types no character either.
	if ctrl && text == "" {
		if c := plainKey(r.vk); c != 0 {
			return fmt.Sprintf("\x1b[%d;%du", c, mods+1)
		}
	}
	if alt && !ctrl && text != "" {
		return "\x1b" + text
	}
	return text
}

// plainKey names a digit or punctuation key by its character on a US
// layout, which is how shortcuts and the kitty protocol name it.
func plainKey(vk int) rune {
	if vk >= '0' && vk <= '9' {
		return rune(vk)
	}
	switch vk {
	case 0xba:
		return ';'
	case 0xbb:
		return '='
	case 0xbc:
		return ','
	case 0xbd:
		return '-'
	case 0xbe:
		return '.'
	case 0xbf:
		return '/'
	case 0xc0:
		return '`'
	case 0xdb:
		return '['
	case 0xdc:
		return '\\'
	case 0xdd:
		return ']'
	case 0xde:
		return '\''
	}
	return 0
}
