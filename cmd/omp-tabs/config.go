package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Scrolling and native expansion depend on focus, so typeKey resolves them.
// Every other action runs as soon as the parser sees its shortcut.
const (
	pageUp        = -20
	pageDown      = -21
	toBottom      = -22
	globalDetails = -23
	// Alt+1..9 (or the configured jump modifier) address ordinary tabs by
	// ordinal, independently of their index in a.tabs (Buddy stays unnumbered).
	jumpTabBase = -30
)

var keyActions = []struct {
	name     string
	action   int
	defaults []string
}{
	{"newTab", addTab, []string{"Alt+T", "Alt+Shift+T", "Ctrl+Shift+T"}},
	{"closeTab", closeActive, []string{"Alt+W", "Alt+Shift+W"}},
	{"recent", recentTab, []string{"Ctrl+Q"}},
	{"reopenTab", reopenTabAction, []string{"Alt+Shift+R"}},
	{"switcher", switcherAction, []string{"Alt+P"}},
	{"pinTab", pinTabAction, []string{"Alt+Shift+P"}},
	{"renameTab", renameTabAction, []string{"Alt+Shift+N"}},
	{"moveTabLeft", moveTabLeftAction, []string{"Alt+Shift+Left"}},
	{"moveTabRight", moveTabRightAction, []string{"Alt+Shift+Right"}},
	{"prevTab", prevTab, []string{"Alt+Left", "Alt+,"}},
	{"nextTab", nextTab, []string{"Alt+Right", "Alt+."}},
	{"prevCard", prevCard, []string{"Alt+F7"}},
	{"nextCard", nextCard, []string{"Alt+F8"}},
	{"globalDetails", globalDetails, []string{"Ctrl+Shift+O"}},
	{"sidebar", toggleSidebar, []string{"Alt+B", "Alt+Shift+B"}},
	{"pageUp", pageUp, []string{"PageUp"}},
	{"pageDown", pageDown, []string{"PageDown"}},
	{"bottom", toBottom, []string{"Ctrl+End"}},
	{"find", findAction, []string{"Alt+F", "Ctrl+Shift+F"}},
	{"settings", openSettings, []string{"Alt+Shift+S"}},
}

// keymap holds the launcher's shortcuts. Every other key belongs to OMP.
type keymap struct {
	actions map[chord]int
	labels  map[int]string // the first key of each action, for hints
}

// names lists the keys of an action, the one shown in hints first.
func (m *keymap) names(action int) []string {
	var list []string
	for c, a := range m.actions {
		if a == action {
			list = append(list, c.String())
		}
	}
	slices.SortFunc(list, func(p, q string) int {
		return cmp.Or(cmp.Compare(rank(p != m.labels[action]), rank(q != m.labels[action])), strings.Compare(p, q))
	})
	return list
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
	scrolling  scrolling
	sound      soundSettings
	voice      voiceSettings
	sidebar    int    // columns, or 0 for a quarter of the window
	imeEnter   string // keys.imeEnter: "off", "smart" or "strict"
}

// voiceSettings never leaves the machine: recognition uses OMP's local worker
// and the dictionary is a deterministic text replacement after recognition.
type voiceSettings struct {
	Enabled    bool
	Key        string
	Trigger    string // both, tap or hold
	Model      string
	Language   string // zh, auto or en
	Preview    bool
	AutoSend   bool
	Dictionary []voiceRule
}

type voiceRule struct {
	From string `json:"from"`
	To   string `json:"to"`
}

var voiceModels = []string{"whisper-large-v3-turbo", "whisper-small", "whisper-base"}

func (v voiceSettings) chord() chord {
	c, err := parseChord(v.Key)
	if err != nil {
		c, _ = parseChord("Alt+X")
	}
	return c
}

func normalizeVoicePhrase(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// How far the view moves. Zero means the default.
type scrolling struct {
	wheel  int
	detail int // -1 leaves details to the page keys and their buttons
	half   bool
}

func (s scrolling) lines() int { return cmp.Or(s.wheel, 3) }
func (s scrolling) detailLines() int {
	return max(0, cmp.Or(s.detail, 3))
}
func (s scrolling) page(height int) int {
	if s.half {
		return max(1, height/2)
	}
	return max(1, height-2)
}

type soundSettings struct {
	off   bool
	after int // seconds a turn takes before its end is worth a chime
}

type appearanceSettings struct {
	Motion            string `json:"motion"`
	LiveGroup         string `json:"liveGroup"`
	OutputPreview     int    `json:"outputPreview"`
	HighlightFailures bool   `json:"highlightFailures"`
	DetailRows        int    `json:"detailRows"` // 0 follows the window height
	// Launcher-only top bar preferences. They never reach the extension's .look.
	TabBarHeight int    `json:"-"`
	TabWidth     string `json:"-"`
}

func (s settings) nativeHint() string {
	if s.keys != nil && s.keys.labels[globalDetails] != "" {
		return s.keys.labels[globalDetails]
	}
	return "Esc → Ctrl+O"
}

// look is what the extension in each tab needs to know.
func (s settings) look() []byte {
	data, _ := json.Marshal(struct {
		appearanceSettings
		ChimeAfter int    `json:"chimeAfter"`
		NativeHint string `json:"nativeHint"`
	}{s.appearance, s.sound.after, s.nativeHint()})
	return data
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
	result.appearance = appearanceSettings{Motion: "subtle", LiveGroup: "auto", OutputPreview: 2, HighlightFailures: true, DetailRows: 0, TabBarHeight: 1, TabWidth: "normal"}
	result.sound.after = 5
	result.voice = voiceSettings{Key: "Alt+X", Trigger: "both", Model: "whisper-large-v3-turbo", Language: "zh", Preview: true}
	result.imeEnter = "smart"
	var voiceKeyNode *yaml.Node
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
		if strings.EqualFold(name.Value, "imeEnter") {
			if value.Kind != yaml.ScalarNode {
				fail(value, errors.New(local("keys.imeEnter 只能是 off、smart 或 strict", "keys.imeEnter is off, smart or strict")))
				return
			}
			switch v := strings.ToLower(strings.TrimSpace(value.Value)); v {
			case "", "smart":
				result.imeEnter = "smart"
			case "off", "strict":
				result.imeEnter = v
			default:
				fail(value, errors.New(local("keys.imeEnter 只能是 off、smart 或 strict", "keys.imeEnter is off, smart or strict")))
			}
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
	// number reads a whole number in a range, or a word that stands for one.
	number := func(value *yaml.Node, low, high int, word string, meaning int) (int, bool) {
		v := strings.ToLower(strings.TrimSpace(value.Value))
		if value.Kind == yaml.ScalarNode && word != "" && v == word {
			return meaning, true
		}
		n, err := strconv.Atoi(v)
		return n, value.Kind == yaml.ScalarNode && err == nil && n >= low && n <= high
	}
	scroll := func(name, value *yaml.Node) {
		ok := false
		var n int
		switch strings.ToLower(name.Value) {
		case "wheel":
			if n, ok = number(value, 1, 20, "", 0); ok {
				result.scrolling.wheel = n
			}
		case "detail":
			if n, ok = number(value, 1, 20, "off", -1); ok {
				result.scrolling.detail = n
			}
		case "page":
			v := strings.ToLower(strings.TrimSpace(value.Value))
			if ok = v == "full" || v == "half"; ok {
				result.scrolling.half = v == "half"
			}
		default:
			unknown(name)
			return
		}
		if !ok {
			fail(value, fmt.Errorf(local("scroll.%s 的值无效", "invalid value for scroll.%s"), name.Value))
		}
	}
	sound := func(name, value *yaml.Node) {
		switch v := strings.ToLower(strings.TrimSpace(value.Value)); strings.ToLower(name.Value) {
		case "chimes":
			switch v {
			case "on", "true", "off", "false":
				result.sound.off = v == "off" || v == "false"
				return
			}
		case "after":
			if n, ok := number(value, 0, 600, "", 0); ok {
				result.sound.after = n
				return
			}
		default:
			unknown(name)
			return
		}
		fail(value, fmt.Errorf(local("sound.%s 的值无效", "invalid value for sound.%s"), name.Value))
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
			case "detailrows":
				if n, ok := number(value, 3, 40, "auto", 0); ok {
					result.appearance.DetailRows = n
					return
				}
			case "sidebarwidth":
				if n, ok := number(value, 20, 80, "auto", 0); ok {
					result.sidebar = n
					return
				}
			case "highlightfailures":
				switch v {
				case "true", "on", "false", "off":
					result.appearance.HighlightFailures = v == "on" || v == "true"
					return
				}
			case "tabbarheight":
				if n, ok := number(value, 1, 3, "", 0); ok {
					result.appearance.TabBarHeight = n
					return
				}
			case "tabwidth":
				if v == "compact" || v == "normal" || v == "wide" {
					result.appearance.TabWidth = v
					return
				}
			default:
				unknown(name)
				return
			}
		}
		fail(value, fmt.Errorf(local("appearance.%s 的值无效", "invalid value for appearance.%s"), name.Value))
	}
	voice := func(name, value *yaml.Node) {
		setting := strings.ToLower(strings.TrimSpace(name.Value))
		word := func() (string, bool) {
			if value.Kind != yaml.ScalarNode {
				fail(value, fmt.Errorf(local("voice.%s 的值无效", "invalid value for voice.%s"), name.Value))
				return "", false
			}
			return strings.ToLower(strings.TrimSpace(value.Value)), true
		}
		onOff := func(target *bool) {
			switch v, ok := word(); v {
			case "on", "true":
				if ok {
					*target = true
					return
				}
			case "off", "false", "":
				if ok {
					*target = false
					return
				}
			}
			fail(value, fmt.Errorf(local("voice.%s 只能是 on 或 off", "voice.%s is on or off"), name.Value))
		}
		switch setting {
		case "enabled":
			onOff(&result.voice.Enabled)
		case "preview":
			onOff(&result.voice.Preview)
		case "autosend":
			onOff(&result.voice.AutoSend)
		case "key":
			if value.Kind != yaml.ScalarNode {
				fail(value, errors.New(local("voice.key 必须是单个快捷键", "voice.key must be a shortcut")))
				return
			}
			c, err := parseChord(value.Value)
			if err != nil {
				fail(value, err)
				return
			}
			if c.mods&(altMod|ctrlMod|superMod) == 0 {
				fail(value, errors.New(local("voice.key 需要 Alt、Ctrl 或 Super 组合键", "voice.key needs Alt, Ctrl or Super")))
				return
			}
			result.voice.Key = c.String()
			voiceKeyNode = value
		case "trigger":
			v, ok := word()
			if !ok {
				return
			}
			switch v {
			case "", "both":
				result.voice.Trigger = "both"
			case "tap", "hold":
				result.voice.Trigger = v
			default:
				fail(value, errors.New(local("voice.trigger 只能是 both、tap 或 hold", "voice.trigger is both, tap or hold")))
			}
		case "model":
			v, ok := word()
			if !ok {
				return
			}
			if !slices.Contains(voiceModels, v) {
				fail(value, errors.New(local("voice.model 不是受支持的本地模型", "voice.model is not a supported local model")))
				return
			}
			result.voice.Model = v
		case "language":
			v, ok := word()
			if !ok {
				return
			}
			switch v {
			case "", "zh", "auto", "en":
				result.voice.Language = cmp.Or(v, "zh")
			default:
				fail(value, errors.New(local("voice.language 只能是 zh、auto 或 en", "voice.language is zh, auto or en")))
			}
		case "dictionary":
			if value.Kind == yaml.ScalarNode && value.Tag == "!!null" {
				return
			}
			if value.Kind != yaml.MappingNode {
				fail(value, errors.New(local("voice.dictionary 应当是「识别文本: 替换」映射", "voice.dictionary must map phrases to replacements")))
				return
			}
			var rules []voiceRule
			for i := 0; i+1 < len(value.Content); i += 2 {
				k, v := value.Content[i], value.Content[i+1]
				from := normalizeVoicePhrase(k.Value)
				if from == "" {
					fail(k, errors.New(local("词典原文不能为空", "dictionary source cannot be empty")))
					continue
				}
				if v.Kind != yaml.ScalarNode {
					fail(v, errors.New(local("词典替换文本必须是字符串", "dictionary replacement must be a string")))
					continue
				}
				to := strings.TrimSpace(v.Value)
				replaced := false
				for j := range rules {
					if strings.EqualFold(rules[j].From, from) {
						rules[j].To = to
						replaced = true
						break
					}
				}
				if !replaced {
					rules = append(rules, voiceRule{From: from, To: to})
				}
			}
			result.voice.Dictionary = rules
		default:
			unknown(name)
		}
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
			case "scroll":
				section(value, scroll)
			case "sound":
				section(value, sound)
			case "voice":
				section(value, voice)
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
				_ = m.bind(jumpTabBase-i, []chord{c})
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
	if result.voice.Enabled {
		if c, err := parseChord(result.voice.Key); err == nil {
			if _, taken := m.actions[c]; taken {
				node := voiceKeyNode
				if node == nil {
					node = &yaml.Node{Line: 1}
				}
				fail(node, fmt.Errorf(local("语音快捷键 %s 与已绑定快捷键冲突", "voice key %s conflicts with a bound shortcut"), c))
				result.voice.Enabled = false
			}
		}
	}
	result.keys = m
	return result, problems
}

func ompAgentDir() string {
	dir := os.Getenv("PI_CODING_AGENT_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".omp", "agent")
	}
	return dir
}

// The file sits beside OMP's keybindings.yml, so an upgrade never touches it.
func settingsPath() string {
	if path := os.Getenv("OMP_TABS_CONFIG"); path != "" {
		return path
	}
	dir := ompAgentDir()
	if dir == "" {
		return ""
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
