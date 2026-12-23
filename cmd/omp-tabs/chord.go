package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A chord is one key with its modifiers, however the terminal spelled it.
// The key is a Unicode code point, or one of the negative constants for a
// key that types nothing. Letters are always lower case.
type chord struct {
	key  rune
	mods uint8
}

// The bit order is the one CSI sequences use for their modifier parameter.
const (
	shiftMod uint8 = 1 << iota
	altMod
	ctrlMod
	superMod
)

const (
	keyTab       rune = 9
	keyEnter     rune = 13
	keyEsc       rune = 27
	keySpace     rune = 32
	keyBackspace rune = 127
)

const (
	keyUp rune = -1 - iota
	keyDown
	keyLeft
	keyRight
	keyHome
	keyEnd
	keyPageUp
	keyPageDown
	keyInsert
	keyDelete
	keyF1 // F2 to F12 follow downwards
)

var keyNames = func() map[rune]string {
	names := map[rune]string{
		keyTab: "Tab", keyEnter: "Enter", keyEsc: "Esc", keySpace: "Space", keyBackspace: "Backspace",
		keyUp: "Up", keyDown: "Down", keyLeft: "Left", keyRight: "Right", keyHome: "Home", keyEnd: "End",
		keyPageUp: "PageUp", keyPageDown: "PageDown", keyInsert: "Insert", keyDelete: "Delete",
	}
	for i := range rune(12) {
		names[keyF1-i] = fmt.Sprintf("F%d", i+1)
	}
	return names
}()
var keyCodes = func() map[string]rune {
	codes := map[string]rune{"escape": keyEsc, "return": keyEnter, "pgup": keyPageUp, "pgdn": keyPageDown, "del": keyDelete, "ins": keyInsert}
	for key, name := range keyNames {
		codes[strings.ToLower(name)] = key
	}
	return codes
}()
var csiLetters = map[byte]rune{'A': keyUp, 'B': keyDown, 'C': keyRight, 'D': keyLeft, 'F': keyEnd, 'H': keyHome, 'P': keyF1, 'Q': keyF1 - 1, 'R': keyF1 - 2, 'S': keyF1 - 3}
var csiNumbers = map[int]rune{
	1: keyHome, 2: keyInsert, 3: keyDelete, 4: keyEnd, 5: keyPageUp, 6: keyPageDown, 7: keyHome, 8: keyEnd,
	11: keyF1, 12: keyF1 - 1, 13: keyF1 - 2, 14: keyF1 - 3, 15: keyF1 - 4, 17: keyF1 - 5, 18: keyF1 - 6,
	19: keyF1 - 7, 20: keyF1 - 8, 21: keyF1 - 9, 23: keyF1 - 10, 24: keyF1 - 11,
}

// The kitty protocol gives the keypad its own code points from 57399 on.
var keypad = []rune{'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', '.', '/', '*', '-', '+', keyEnter, '=', ',',
	keyLeft, keyRight, keyUp, keyDown, keyPageUp, keyPageDown, keyHome, keyEnd, keyInsert, keyDelete}

func plainChord(b []byte) (chord, bool) {
	r, n := utf8.DecodeRune(b)
	switch {
	case n == 0 || n != len(b) || r == utf8.RuneError:
		return chord{}, false
	case r == 0:
		return chord{keySpace, ctrlMod}, true
	case r == keyTab || r == keyEnter || r == keyEsc || r == keyBackspace:
		return chord{r, 0}, true
	case r < 27:
		return chord{r + 'a' - 1, ctrlMod}, true
	case r < 32:
		return chord{r + '@', ctrlMod}, true
	case unicode.IsUpper(r):
		return chord{unicode.ToLower(r), shiftMod}, true
	}
	return chord{r, 0}, true
}

// readChord recognizes exactly one key. Text, mouse reports and replies from
// the terminal are not chords.
func readChord(b []byte) (chord, bool) {
	if len(b) == 0 || b[0] != 27 {
		return plainChord(b)
	}
	if len(b) == 1 {
		return chord{keyEsc, 0}, true
	}
	if len(b) == 3 && b[1] == 'O' {
		key, ok := csiLetters[b[2]]
		return chord{key, 0}, ok
	}
	if len(b) == 2 || b[1] != '[' {
		c, ok := plainChord(b[1:])
		c.mods |= altMod
		return c, ok
	}
	final := b[len(b)-1]
	var fields [3]int
	for i, field := range strings.Split(string(b[2:len(b)-1]), ";") {
		// Sub-parameters carry alternate keys and event types.
		field, _, _ = strings.Cut(field, ":")
		if field == "" {
			continue
		}
		n, err := strconv.Atoi(field)
		if err != nil || i >= len(fields) {
			return chord{}, false
		}
		fields[i] = n
	}
	// Caps Lock and Num Lock also arrive as modifiers. They change no chord.
	mods := uint8(max(0, fields[1]-1)) & (shiftMod | altMod | ctrlMod | superMod)
	code := 0
	switch {
	case final == 'Z':
		return chord{keyTab, mods | shiftMod}, true
	case final == 'u':
		code = fields[0]
	case final == '~' && fields[0] == 27:
		code = fields[2]
	case final == '~':
		key, ok := csiNumbers[fields[0]]
		return chord{key, mods}, ok
	default:
		key, ok := csiLetters[final]
		return chord{key, mods}, ok
	}
	key := rune(code)
	if i := code - 57399; i >= 0 && i < len(keypad) {
		key = keypad[i]
	}
	if key == 8 {
		key = keyBackspace
	}
	if unicode.IsUpper(key) {
		key, mods = unicode.ToLower(key), mods|shiftMod
	}
	return chord{key, mods}, code > 0 && utf8.ValidRune(rune(code))
}

// extended reports keys spelled in a form only some programs understand:
// CSI u and xterm's CSI 27;mod;key~.
func extended(b []byte) bool {
	return len(b) > 3 && b[0] == 27 && b[1] == '[' && b[2] >= '0' && b[2] <= '9' &&
		(b[len(b)-1] == 'u' || strings.HasPrefix(string(b), "\x1b[27;") && b[len(b)-1] == '~')
}

// legacy is what a program sees when it never asked to tell more keys apart.
func (c chord) legacy() []byte {
	if c.key < 0 {
		param := ""
		if c.mods != 0 {
			param = ";" + strconv.Itoa(int(c.mods)+1)
		}
		for final, key := range csiLetters {
			if key == c.key {
				if param != "" {
					param = "1" + param
				} else if final >= 'P' {
					return []byte("\x1bO" + string(final))
				}
				return []byte("\x1b[" + param + string(final))
			}
		}
		// Several numbers can name one key. The lowest common one is 1 for
		// Home, but Home and End were already spelled with a letter above.
		for _, n := range []int{2, 3, 5, 6, 15, 17, 18, 19, 20, 21, 23, 24} {
			if csiNumbers[n] == c.key {
				return []byte("\x1b[" + strconv.Itoa(n) + param + "~")
			}
		}
		return nil
	}
	key, prefix := c.key, ""
	if c.mods&altMod != 0 {
		prefix = "\x1b"
	}
	ctrl, shift := c.mods&ctrlMod != 0, c.mods&shiftMod != 0
	switch {
	case key == keyTab && shift:
		return []byte("\x1b[Z")
	case key == keyEnter && ctrl:
		key = '\n'
	case key == keyBackspace && ctrl:
		key = 8
	case ctrl && key >= 'a' && key <= 'z':
		key -= 'a' - 1
	case ctrl && (key == ' ' || key == '@'):
		key = 0
	case ctrl && key >= '[' && key <= '_':
		key -= '@'
	case ctrl && (key == '/' || key == '-'):
		key = 31
	case ctrl && key == '6':
		key = 30
	case shift:
		key = unicode.ToUpper(key)
	}
	return []byte(prefix + string(key))
}

func (c chord) String() string {
	var parts []string
	for _, m := range []struct {
		bit  uint8
		name string
	}{{ctrlMod, "Ctrl"}, {altMod, "Alt"}, {superMod, "Super"}, {shiftMod, "Shift"}} {
		if c.mods&m.bit != 0 {
			parts = append(parts, m.name)
		}
	}
	name := keyNames[c.key]
	if name == "" {
		name = strings.ToUpper(string(c.key))
	}
	return strings.Join(append(parts, name), "+")
}

func parseMods(names []string) (mods uint8, err error) {
	for _, name := range names {
		switch strings.TrimSpace(name) {
		case "ctrl", "control":
			mods |= ctrlMod
		case "alt", "option", "meta":
			mods |= altMod
		case "shift":
			mods |= shiftMod
		case "super", "cmd", "win":
			mods |= superMod
		default:
			return 0, fmt.Errorf("%q", name)
		}
	}
	return mods, nil
}

// parseChord reads the notation OMP's keybindings.yml uses, such as Ctrl+Q.
func parseChord(text string) (chord, error) {
	name := strings.ToLower(strings.TrimSpace(text))
	parts := strings.Split(name, "+")
	if strings.HasSuffix(name, "++") {
		parts = append(slices.Clone(parts[:len(parts)-2]), "+")
	}
	mods, err := parseMods(parts[:len(parts)-1])
	last := strings.TrimSpace(parts[len(parts)-1])
	key, named := keyCodes[last]
	if !named {
		r, n := utf8.DecodeRuneInString(last)
		if n == 0 || n != len(last) || r <= 32 {
			err = errors.New(text)
		}
		key = r
	}
	c := chord{key, mods}
	if err != nil {
		return c, fmt.Errorf(local("不认识的按键 %q", "unknown key %q"), text)
	}
	// Anything that types text, and the keys every prompt needs, stay OMP's.
	if c.key > 0 && mods&^shiftMod == 0 || c == (chord{'c', ctrlMod}) {
		return c, fmt.Errorf(local("%q 不能用作快捷键", "%q can't be a shortcut"), text)
	}
	return c, nil
}
