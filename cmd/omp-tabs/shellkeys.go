package main

// Named-key and paste input for shell_send. This is the lightweight path: it
// writes raw bytes to the terminal's pseudo console and renders nothing.

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// sendPayload turns a send request into the bytes written to the terminal and
// the text shown in an approval dialog.
func sendPayload(r adminRequest) (data, shown string, err error) {
	if r.CtrlC {
		return "\x03", "Ctrl+C", nil
	}
	if len(r.Keys) > 0 {
		data, err = encodeKeys(r.Keys)
		if err != nil {
			return "", "", err
		}
		shown = strings.Join(r.Keys, " ")
		if r.Enter {
			data += "\r"
			shown += " ⏎"
		}
		return data, shown, nil
	}
	if r.Paste != "" {
		data = "\x1b[200~" + normalizeLines(r.Paste) + "\x1b[201~"
		shown = r.Paste
	} else {
		data = normalizeLines(r.Input)
		shown = r.Input
	}
	if r.Enter {
		data += "\r"
		shown += " ⏎"
	}
	return data, shown, nil
}

func normalizeLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\r"), "\n", "\r")
}

var namedKeySequences = map[string]string{
	"enter": "\r", "return": "\r",
	"tab": "\t",
	"esc": "\x1b", "escape": "\x1b",
	"space":     " ",
	"backspace": "\x7f", "bs": "\x7f",
}

// Navigation keys that end in a CSI final byte (ESC [ A, ESC [ H, ...).
var navKeyFinals = map[string]byte{
	"up": 'A', "down": 'B', "right": 'C', "left": 'D',
	"home": 'H', "end": 'F',
}

// Keys encoded as ESC [ number ~.
var tildeKeyNums = map[string]int{
	"insert": 2, "ins": 2,
	"delete": 3, "del": 3,
	"pageup": 5, "pgup": 5,
	"pagedown": 6, "pgdn": 6,
}

var functionKeySequences = map[string]string{
	"f1": "\x1bOP", "f2": "\x1bOQ", "f3": "\x1bOR", "f4": "\x1bOS",
	"f5": "\x1b[15~", "f6": "\x1b[17~", "f7": "\x1b[18~", "f8": "\x1b[19~",
	"f9": "\x1b[20~", "f10": "\x1b[21~", "f11": "\x1b[23~", "f12": "\x1b[24~",
}

func unsupportedKey(token string) error {
	return fmt.Errorf("unsupported key %q; use e.g. Down, Enter, Tab, Esc, Shift+Tab, Ctrl+C, Alt+T", token)
}

// encodeKeys turns named keys into the byte sequence a terminal program
// expects. Tokens are trimmed, case-insensitive for names and modifiers, and
// sent in order.
func encodeKeys(keys []string) (string, error) {
	var b strings.Builder
	for _, raw := range keys {
		token := strings.TrimSpace(raw)
		if token == "" {
			return "", errors.New("keys: empty key name")
		}
		seq, err := encodeKey(token)
		if err != nil {
			return "", err
		}
		b.WriteString(seq)
	}
	if b.Len() == 0 {
		return "", errors.New("keys: empty key sequence")
	}
	return b.String(), nil
}

// encodeKey accepts a single character, a named key, or a modifier combination
// such as Ctrl+C, Alt+T, Shift+Tab, Alt+Left or Ctrl+Shift+PageUp.
func encodeKey(token string) (string, error) {
	if utf8.RuneCountInString(token) == 1 {
		return token, nil
	}
	parts := strings.Split(token, "+")
	var mods int // shift=1, alt=2, ctrl=4; matches the xterm modifier parameter minus one
	for len(parts) > 1 {
		switch strings.ToLower(strings.TrimSpace(parts[0])) {
		case "ctrl", "control":
			mods |= 4
		case "alt", "meta":
			mods |= 2
		case "shift":
			mods |= 1
		default:
			return "", unsupportedKey(token)
		}
		parts = parts[1:]
	}
	base := strings.TrimSpace(strings.Join(parts, "+"))
	if base == "" {
		return "", unsupportedKey(token)
	}
	if utf8.RuneCountInString(base) == 1 {
		r, _ := utf8.DecodeRuneInString(base)
		switch {
		case mods == 0:
			return base, nil
		case mods == 1: // Shift
			if unicode.IsLetter(r) {
				return string(unicode.ToUpper(r)), nil
			}
			return "", fmt.Errorf("unsupported key %q: Shift only works with letters", token)
		case mods == 2: // Alt
			if unicode.IsLetter(r) {
				return "\x1b" + string(unicode.ToLower(r)), nil
			}
			return "\x1b" + base, nil
		case mods == 4: // Ctrl
			switch {
			case r >= 'a' && r <= 'z':
				return string(rune(r - 'a' + 1)), nil
			case r >= 'A' && r <= 'Z':
				return string(rune(r - 'A' + 1)), nil
			case r >= '@' && r <= '_':
				return string(rune(r - '@')), nil
			case r == ' ':
				return "\x00", nil
			}
			return "", fmt.Errorf("unsupported key %q: Ctrl works with letters, @[\\]^_ or Space", token)
		default:
			return "", unsupportedKey(token)
		}
	}
	lower := strings.ToLower(base)
	if mods == 0 {
		if seq, ok := namedKeySequences[lower]; ok {
			return seq, nil
		}
		if seq, ok := functionKeySequences[lower]; ok {
			return seq, nil
		}
		if final, ok := navKeyFinals[lower]; ok {
			return "\x1b[" + string(final), nil
		}
		if num, ok := tildeKeyNums[lower]; ok {
			return fmt.Sprintf("\x1b[%d~", num), nil
		}
		return "", unsupportedKey(token)
	}
	if lower == "tab" && mods == 1 {
		return "\x1b[Z", nil
	}
	if lower == "space" && mods == 4 {
		return "\x00", nil
	}
	if final, ok := navKeyFinals[lower]; ok {
		return fmt.Sprintf("\x1b[1;%d%c", 1+mods, final), nil
	}
	if num, ok := tildeKeyNums[lower]; ok {
		return fmt.Sprintf("\x1b[%d;%d~", num, 1+mods), nil
	}
	return "", unsupportedKey(token)
}
