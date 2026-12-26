package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Scrolling depends on what has focus, so typeKey resolves these three.
// Every other action runs as soon as the parser sees its shortcut.
const (
	pageUp   = -20
	pageDown = -21
	toBottom = -22
)

var keyActions = []struct {
	name     string
	action   int
	defaults []string
}{
	{"newTab", addTab, []string{"Alt+T", "Alt+Shift+T", "Ctrl+Shift+T"}},
	{"closeTab", closeActive, []string{"Alt+W", "Alt+Shift+W"}},
	{"recent", recentTab, []string{"Ctrl+Q"}},
	{"prevTab", prevTab, []string{"Alt+Left", "Alt+,"}},
	{"nextTab", nextTab, []string{"Alt+Right", "Alt+."}},
	{"sidebar", toggleSidebar, []string{"Alt+B", "Alt+Shift+B"}},
	{"pageUp", pageUp, []string{"PageUp"}},
	{"pageDown", pageDown, []string{"PageDown"}},
	{"bottom", toBottom, []string{"Ctrl+End"}},
}

// keymap holds the launcher's shortcuts. Every other key belongs to OMP.
type keymap struct {
	actions map[chord]int
	labels  map[int]string // the first key of each action, for hints
}

func (m *keymap) bind(action int, keys []chord) error {
	for _, c := range keys {
		if old, taken := m.actions[c]; taken && old != action {
			return fmt.Errorf(local("%s 被重复使用", "%s is used twice"), c)
		}
		m.actions[c] = action
		if m.labels[action] == "" {
			m.labels[action] = c.String()
		}
	}
	return nil
}

func jumpKeys(mods uint8) []chord {
	keys := make([]chord, 9)
	for i := range keys {
		keys[i] = chord{'1' + rune(i), mods}
	}
	return keys
}

func (m *keymap) lookup(seq []byte) (chord, int, bool) {
	c, ok := readChord(seq)
	if !ok {
		return c, 0, false
	}
	action, bound := m.actions[c]
	return c, action, bound
}

func scrolls(action int) bool { return action <= pageUp && action >= toBottom }

// Relays from OMP to the terminal around the launcher. All start switched off.
type forwarding struct {
	title, progress, clipboard, cursor bool
	notify                             string // "", "active" or "all"
}

type settings struct {
	appearance appearanceSettings
	keys       *keymap
	forward    forwarding
	admin      string // admin.mode: "off", "ask" or "bypass"
}

type appearanceSettings struct {
	Motion            string `json:"motion"`
	LiveGroup         string `json:"liveGroup"`
	OutputPreview     int    `json:"outputPreview"`
	HighlightFailures bool   `json:"highlightFailures"`
}

func (s appearanceSettings) env() string {
	data, _ := json.Marshal(s)
	return "OMP_TABS_APPEARANCE=" + string(data)
}

// parseSettings keeps every valid line. A typo never costs the other keys.
func parseSettings(data []byte) (settings, []error) {
	var problems []error
	fail := func(n *yaml.Node, err error) {
		problems = append(problems, fmt.Errorf(local("第 %d 行：%w", "line %d: %w"), n.Line, err))
	}
	unknown := func(n *yaml.Node) {
		fail(n, fmt.Errorf(local("不认识的设置 %q", "unknown setting %q"), n.Value))
	}
	chosen := map[int][]chord{}
	where := map[int]*yaml.Node{}
	var result settings
	result.appearance = appearanceSettings{"subtle", "auto", 2, true}
	jump := altMod

	section := func(n *yaml.Node, each func(name, value *yaml.Node)) {
		if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
			return // everything below the heading is commented out
		}
		if n.Kind != yaml.MappingNode {
			fail(n, errors.New(local("这里应当是「名称: 值」", "expected name: value pairs")))
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			each(n.Content[i], n.Content[i+1])
		}
	}
	keys := func(name, value *yaml.Node) {
		names := []*yaml.Node{value}
		if value.Kind == yaml.SequenceNode {
			names = value.Content
		}
		if strings.EqualFold(name.Value, "jump") {
			text := strings.ToLower(strings.TrimSpace(value.Value))
			if text == "" {
				jump = 0
				return
			}
			mods, err := parseMods(strings.Split(text, "+"))
			if err != nil || mods&^shiftMod == 0 {
				fail(value, errors.New(local("jump 只写修饰键，例如 alt", "jump takes modifiers only, such as alt")))
				return
			}
			jump = mods
			return
		}
		for _, k := range keyActions {
			if !strings.EqualFold(name.Value, k.name) {
				continue
			}
			list := []chord{}
			for _, n := range names {
				if strings.TrimSpace(n.Value) == "" {
					continue
				}
				c, err := parseChord(n.Value)
				if err != nil {
					fail(n, err)
					return
				}
				list = append(list, c)
			}
			chosen[k.action], where[k.action] = list, value
			return
		}
		unknown(name)
	}
	forward := func(name, value *yaml.Node) {
		text := strings.ToLower(strings.TrimSpace(value.Value))
		if strings.EqualFold(name.Value, "notify") {
			switch text {
			case "active", "all":
				result.forward.notify = text
			case "off", "false", "":
				result.forward.notify = ""
			default:
				fail(value, errors.New(local("notify 只能是 off、active 或 all", "notify is off, active or all")))
			}
			return
		}
		for _, f := range []struct {
			name string
			on   *bool
		}{
			{"title", &result.forward.title}, {"progress", &result.forward.progress},
			{"clipboard", &result.forward.clipboard}, {"cursor", &result.forward.cursor},
		} {
			if !strings.EqualFold(name.Value, f.name) {
				continue
			}
			switch text {
			case "on", "true":
				*f.on = true
			case "off", "false", "":
				*f.on = false
			default:
				fail(value, fmt.Errorf(local("%s 只能是 on 或 off", "%s is on or off"), f.name))
			}
			return
		}
		unknown(name)
	}
	appearance := func(name, value *yaml.Node) {
		v := strings.ToLower(strings.TrimSpace(value.Value))
		if value.Kind == yaml.ScalarNode {
			switch strings.ToLower(name.Value) {
			case "motion":
				if v == "full" || v == "subtle" || v == "off" {
					result.appearance.Motion = v
					return
				}
			case "livegroup":
				if v == "auto" || v == "collapsed" {
					result.appearance.LiveGroup = v
					return
				}
			case "outputpreview":
				if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 8 {
					result.appearance.OutputPreview = n
					return
				}
			case "highlightfailures":
				switch v {
				case "true", "on", "false", "off":
					result.appearance.HighlightFailures = v == "on" || v == "true"
					return
				}
			default:
				unknown(name)
				return
			}
		}
		fail(value, fmt.Errorf(local("appearance.%s 的值无效", "invalid value for appearance.%s"), name.Value))
	}
	var adminSection, adminMode bool
	admin := func(name, value *yaml.Node) {
		if !strings.EqualFold(name.Value, "mode") {
			unknown(name)
			return
		}
		if adminMode {
			fail(name, errors.New(local("admin.mode 重复", "duplicate admin.mode")))
			return
		}
		adminMode = true
		if value.Kind != yaml.ScalarNode {
			fail(value, errors.New(local("mode 必须是单个值", "mode must be a scalar")))
			return
		}
		switch mode := strings.ToLower(strings.TrimSpace(value.Value)); mode {
		case "", "off":
			result.admin = "off"
		case "ask", "bypass":
			result.admin = mode
		default:
			fail(value, errors.New(local("mode 只能是 off、ask 或 bypass", "mode is off, ask or bypass")))
		}
	}

	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil && err != io.EOF {
		problems = append(problems, err)
	} else if len(doc.Content) > 0 {
		if err := dec.Decode(&yaml.Node{}); err != io.EOF {
			problems = append(problems, errors.New(local("设置文件只能有一个 YAML 文档", "settings must contain a single YAML document")))
		}
		section(doc.Content[0], func(name, value *yaml.Node) {
			switch strings.ToLower(name.Value) {
			case "keys":
				section(value, keys)
			case "forward":
				section(value, forward)
			case "appearance":
				section(value, appearance)
			case "admin":
				if adminSection {
					fail(name, errors.New(local("admin 重复", "duplicate admin section")))
					return
				}
				adminSection = true
				section(value, admin)
			default:
				unknown(name)
			}
		})
	}

	// The user's own keys go first. A default that would clash gives way.
	m := &keymap{actions: map[chord]int{}, labels: map[int]string{}}
	for _, k := range keyActions {
		if list, ok := chosen[k.action]; ok {
			if err := m.bind(k.action, list); err != nil {
				fail(where[k.action], err)
			}
		}
	}
	if jump != 0 {
		for i, c := range jumpKeys(jump) {
			if _, taken := m.actions[c]; !taken {
				_ = m.bind(i, []chord{c})
			}
		}
	}
	for _, k := range keyActions {
		if _, ok := chosen[k.action]; ok {
			continue
		}
		for _, name := range k.defaults {
			c, err := parseChord(name)
			if _, taken := m.actions[c]; err == nil && !taken {
				_ = m.bind(k.action, []chord{c})
			}
		}
	}
	// Keep valid shortcuts, but never take privileged settings from a broken file.
	if len(problems) > 0 {
		result.admin = ""
	}
	result.keys = m
	return result, problems
}

// The file sits beside OMP's keybindings.yml, so an upgrade never touches it.
func settingsPath() string {
	if path := os.Getenv("OMP_TABS_CONFIG"); path != "" {
		return path
	}
	dir := os.Getenv("PI_CODING_AGENT_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".omp", "agent")
	}
	return filepath.Join(dir, "omp-tabs.yml")
}

func loadSettings(path string) (settings, []error) {
	data, err := os.ReadFile(path)
	if err != nil && (path == "" || errors.Is(err, os.ErrNotExist) && os.Getenv("OMP_TABS_CONFIG") == "") {
		err = nil
	}
	s, problems := parseSettings(data)
	if err != nil {
		problems = append(problems, err)
	}
	return s, problems
}

var defaultKeys = func() *keymap {
	s, _ := parseSettings(nil)
	return s.keys
}()
