package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"go.yaml.in/yaml/v3"
)

const (
	shiftState = 0x10
	altState   = 0x2
	ctrlState  = 0x8
)

func pressed(vk, char, state int) string {
	return keyRecord{vk, 1, char, 1, state, 1}.String() + keyRecord{vk, 1, char, 0, state, 1}.String()
}

// The console relays text the user composed, and the terminal's own reports,
// one UTF-16 unit at a time.
func relayedText(s string) string {
	var b strings.Builder
	for _, unit := range encodeUnits(s) {
		b.WriteString(pressed(0, unit, 0))
	}
	return b.String()
}
func encodeUnits(s string) (units []int) {
	for _, r := range s {
		if r > 0xffff {
			r -= 0x10000
			units = append(units, int(0xd800+r>>10), int(0xdc00+r&0x3ff))
			continue
		}
		units = append(units, int(r))
	}
	return units
}

func TestKeyRecords(t *testing.T) {
	for _, tc := range []struct {
		name            string
		vk, char, state int
		want            string
	}{
		{"Enter", 13, 13, 0, "\r"}, {"Shift+Enter", 13, 13, shiftState, "\x1b[13;2u"}, {"Ctrl+Enter", 13, 10, ctrlState, "\x1b[13;5u"},
		{"Ctrl+J", 'J', 10, ctrlState, "\x1b[106;5u"}, {"Ctrl+P", 'P', 16, ctrlState, "\x1b[112;5u"}, {"Ctrl+Shift+P", 'P', 16, ctrlState | shiftState, "\x1b[112;6u"},
		{"Ctrl+I", 'I', 9, ctrlState, "\x1b[105;5u"}, {"Tab", 9, 9, 0, "\t"}, {"Shift+Tab", 9, 9, shiftState, "\x1b[Z"},
		{"Backspace", 8, 8, 0, "\x7f"}, {"Ctrl+Backspace", 8, 127, ctrlState, "\x1b[127;5u"}, {"Alt+Backspace", 8, 8, altState, "\x1b\x7f"}, {"Ctrl+H", 'H', 8, ctrlState, "\x1b[104;5u"},
		{"Esc", 27, 27, 0, "\x1b[27u"}, {"Alt+T", 'T', 't', altState, "\x1bt"}, {"A", 'A', 'A', shiftState, "A"}, {"Space", 32, 32, 0, " "}, {"Shift+Space", 32, 32, shiftState, " "}, {"Ctrl+Space", 32, 0, ctrlState, "\x1b[32;5u"},
		{"PageUp", 33, 0, 0x100, "\x1b[5~"}, {"Alt+Left", 37, 0, 0x100 | altState, "\x1b[1;3D"}, {"Ctrl+Delete", 46, 0, ctrlState, "\x1b[3;5~"}, {"F5", 116, 0, 0, "\x1b[15~"}, {"F1", 112, 0, 0, "\x1bOP"},
		{"AltGr+Q", 'Q', '@', ctrlState | 1, "@"}, {"Ctrl+]", 221, 29, ctrlState, "\x1d"},
	} {
		text := pressed(tc.vk, tc.char, tc.state)
		r, n := readRecord([]byte(text))
		if n != strings.IndexByte(text, '_')+1 || r.String() != text[:n] {
			t.Fatalf("%s record %+v length %d", tc.name, r, n)
		}
		if got := r.sequence(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		for i := 1; i < n; i++ {
			if _, m := readRecord([]byte(text[:i])); m >= 0 {
				t.Fatalf("%s: cut at %d gave %d", tc.name, i, m)
			}
		}
	}
	for _, s := range []string{"\x1b[5~", "\x1b[<0;1;2M", "\x1b[1;2;3_", "\x1b[1;2;3;4;5;6;7_", "\x1b[" + strings.Repeat("1", 60), "\x1bx"} {
		if _, n := readRecord([]byte(s)); n != 0 {
			t.Errorf("%q read as a record: %d", s, n)
		}
	}
}

func TestRecordInput(t *testing.T) {
	ctrlJ := pressed('J', 10, ctrlState)
	s := pressed(17, 0, ctrlState) + pressed('A', 'a', 0) + relayedText("中文😀") + pressed(13, 13, shiftState) +
		relayedText("\x1b[<0;6;4M") + pressed('T', 't', altState) + pressed(27, 27, 0) + ctrlJ +
		relayedText("\x1b[200~") + pressed('X', 'X', shiftState) + ctrlJ + relayedText("字\x1b[<0;5;1M") + pressed('Q', 17, ctrlState) + relayedText("\x1b[201~") + pressed('Z', 'z', 0)
	for step := 1; step <= len(s); step += 1 + step/9 {
		k := parser{records: true}
		var r recorder
		for i := 0; i < len(s); i += step {
			k.feed(&r, []byte(s[i:min(i+step, len(s))]))
		}
		if got := r.input.String(); got != "a中文😀\x1b[13;2u\x1b[27u\x1b[106;5uX\n字\x1b[<0;5;1M\x11z" {
			t.Fatalf("step=%d input %q", step, got)
		}
		if fmt.Sprint(r.events) != fmt.Sprint([]int{addTab}) || len(r.mice) != 1 || fmt.Sprint(r.pastes) != "[true false]" {
			t.Fatalf("step=%d events %v mice %v pastes %v", step, r.events, r.mice, r.pastes)
		}
		// Bare modifiers are silent. Pasted characters have no releases.
		if fmt.Sprint(r.ups) != fmt.Sprint([]int{'A', 13, 'T', 27, 'J', 'Z'}) {
			t.Fatalf("step=%d releases %v", step, r.ups)
		}
		if i := slices.Index(r.chunks, "\x1b[13;2u"); r.records[i] != (keyRecord{13, 1, 13, 1, shiftState, 1}).String() {
			t.Fatalf("Shift+Enter record %q", r.records[i])
		}
	}
	// A held key repeats, once per record.
	k := parser{records: true}
	var r recorder
	k.feed(&r, []byte(keyRecord{'A', 1, 'a', 1, 0, 3}.String()))
	if r.input.String() != "aaa" || r.records[0] != (keyRecord{'A', 1, 'a', 1, 0, 1}).String() {
		t.Fatalf("repeat %q %q", r.input.String(), r.records)
	}
}

func TestDeliverRecords(t *testing.T) {
	first := &tab{vt: cvt.NewEmulator(20, 4), modes: map[int]bool{9001: true}, out: make(chan []byte, 8), done: make(chan struct{})}
	second := &tab{vt: cvt.NewEmulator(20, 4), modes: map[int]bool{}, out: make(chan []byte, 8), done: make(chan struct{})}
	a := &app{active: first, w: 20, h: 4}
	k := parser{records: true}
	down, up := keyRecord{13, 28, 13, 1, shiftState, 1}.String(), keyRecord{13, 28, 13, 0, shiftState, 1}.String()
	k.feed(a, []byte(down))
	a.active = second
	k.feed(a, []byte(up+up+pressed('J', 10, ctrlState)))
	if got := string(<-first.out) + string(<-first.out); got != down+up || len(first.out) != 0 {
		t.Fatalf("record and its release must reach the same tab: %q", got)
	}
	// A console host without key records gets what it got before.
	if got := string(<-second.out); got != "\n" || len(second.out) != 0 {
		t.Fatalf("plain host got %q", got)
	}
}

func TestSpell(t *testing.T) {
	for _, tc := range []struct{ seq, plain, xterm, kitty string }{
		{"\x1b[27u", "\x1b", "\x1b", "\x1b[27u"},
		{"\x1b", "\x1b", "\x1b", "\x1b[27u"},
		{"\x1b[13;2u", "\r", "\x1b[27;2;13~", "\x1b[13;2u"},
		{"\x1b[27;2;13~", "\r", "\x1b[27;2;13~", "\x1b[13;2u"},
		{"\x1b[99;5u", "\x03", "\x1b[27;5;99~", "\x1b[99;5u"},
		{"\x1b[99;69u", "\x03", "\x1b[27;5;99~", "\x1b[99;5u"}, // Caps Lock on
		{"\x1b[112;3u", "\x1bp", "\x1b[27;3;112~", "\x1b[112;3u"},
		{"\x1b[112;4u", "\x1bP", "\x1b[27;4;112~", "\x1b[112;4u"},
		{"\x1b[57401u", "2", "2", "\x1b[50u"},
		{"\x1b[1;5D", "\x1b[1;5D", "\x1b[1;5D", "\x1b[1;5D"},
		{"\x1b[5~", "\x1b[5~", "\x1b[5~", "\x1b[5~"},
		{"中文 text", "中文 text", "中文 text", "中文 text"}, {"\x1b[200~", "\x1b[200~", "\x1b[200~", "\x1b[200~"},
	} {
		plain, xterm, kitty := &tab{}, &tab{otherKeys: 2}, &tab{keyFlags: []int{0, 5}}
		if p, x, k := string(plain.spell([]byte(tc.seq))), string(xterm.spell([]byte(tc.seq))), string(kitty.spell([]byte(tc.seq))); p != tc.plain || x != tc.xterm || k != tc.kitty {
			t.Errorf("%q: plain %q xterm %q kitty %q", tc.seq, p, x, k)
		}
	}
	// An editor in application cursor mode reads plain arrows, Home and End
	// as SS3. Modified keys and other programs keep the CSI form.
	app := &tab{modes: map[int]bool{1: true}}
	for seq, want := range map[string]string{"\x1b[A": "\x1bOA", "\x1b[H": "\x1bOH", "\x1b[1;5A": "\x1b[1;5A", "\x1b[5~": "\x1b[5~"} {
		if got := string(app.spell([]byte(seq))); got != want {
			t.Errorf("application cursor mode %q: %q, want %q", seq, got, want)
		}
	}
	if got := string((&tab{}).spell([]byte("\x1b[A"))); got != "\x1b[A" {
		t.Errorf("normal cursor mode: %q", got)
	}
}

// A sequence-like Alt key that only a timeout settles is still a shortcut.
func TestTimedOutKeyIsAShortcut(t *testing.T) {
	s, problems := parseSettings([]byte("keys:\n  newTab: alt+[\n"))
	if problems != nil {
		t.Fatal(problems)
	}
	k := parser{keys: s.keys}
	var r recorder
	k.feed(&r, []byte("\x1b["))
	k.since = time.Now().Add(-time.Second)
	k.flush(&r)
	if len(r.events) != 1 || r.input.Len() != 0 {
		t.Fatalf("events %v typed %q", r.events, r.input.String())
	}
}

func TestSettings(t *testing.T) {
	run := func(yml, input string) (events []int, typed string, problems []error) {
		s, problems := parseSettings([]byte(yml))
		k := parser{keys: s.keys}
		var r recorder
		k.feed(&r, []byte(input))
		return r.events, r.input.String(), problems
	}
	all := "\x11\x1bt\x1bT\x1bw\x1bb\x1b[1;3D\x1b[1;3C\x1b,\x1b.\x1b3\x1b[116;6u\x1b[27;5;113~\x1b[113;5u\x1b[98;3u\x1b[5~"
	events, typed, problems := run("", all)
	if fmt.Sprint(events) != fmt.Sprint([]int{recentTab, addTab, addTab, closeActive, toggleSidebar, prevTab, nextTab, prevTab, nextTab, jumpTabBase - 2, addTab, recentTab, recentTab, toggleSidebar}) || typed != "\x1b[5~" || problems != nil {
		t.Fatalf("defaults %v %q %v", events, typed, problems)
	}
	// Commented-out sections and an empty file are both fine.
	for _, yml := range []string{"# nothing\n", "keys:\n  # recent: ctrl+q\nforward:\n"} {
		if _, _, problems := run(yml, ""); problems != nil {
			t.Fatal(yml, problems)
		}
	}
	yml := "keys:\n  recent: Ctrl+T\n  prevTab: \"\"\n  nextTab: []\n  sidebar: [F2, alt+q]\n  closeTab: ctrl+q # was recent\n  jump: ctrl+alt\n"
	events, typed, problems = run(yml, "a\x14b\x11\x1b[1;3D\x1b,\x1b[1;3C\x1bb\x1bOQ\x1bq\x1b1\x1b[49;7u")
	if fmt.Sprint(events) != fmt.Sprint([]int{recentTab, closeActive, toggleSidebar, toggleSidebar, jumpTabBase}) || typed != "ab\x1b[1;3D\x1b,\x1b[1;3C\x1bb\x1b1" || problems != nil {
		t.Fatalf("custom %v %q %v", events, typed, problems)
	}
	// Each mistake is reported with its line and costs only itself.
	yml = "keys:\n  recent: ctrl+qq\n  sidebar: b\n  closeTab: ctrl+c\n  newTab: ctrl+t\n  bottom: ctrl+t\n  colour: x\n  jump: 5\nforward:\n  notify: loud\n  title: yes please\n  progress: on\nother: 1\n"
	s, problems := parseSettings([]byte(yml))
	var lines []string
	for _, p := range problems {
		lines = append(lines, strings.Join(strings.FieldsFunc(p.Error()[:strings.IndexAny(p.Error(), ":：")], func(r rune) bool { return r < '0' || r > '9' }), ""))
	}
	slices.Sort(lines)
	if fmt.Sprint(lines) != "[10 11 13 2 3 4 6 7 8]" {
		t.Fatalf("problem lines %v: %v", lines, problems)
	}
	if !s.forward.progress || s.forward.title || s.forward.notify != "" || s.keys.labels[recentTab] != "Ctrl+Q" || s.keys.labels[addTab] != "Ctrl+T" {
		t.Fatalf("%+v %v", s.forward, s.keys.labels)
	}
	if _, problems := parseSettings([]byte("keys: [\n")); len(problems) != 1 {
		t.Fatal("broken YAML must be reported", problems)
	}
}

func TestSettingsFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OMP_TABS_CONFIG", "")
	t.Setenv("PI_CODING_AGENT_DIR", dir)
	if s, problems := loadSettings(settingsPath()); problems != nil || s.keys.labels[recentTab] != "Ctrl+Q" {
		t.Fatal("a missing file is not a problem", problems)
	}
	if err := os.WriteFile(filepath.Join(dir, "omp-tabs.yml"), []byte("\xef\xbb\xbfkeys:\r\n  recent: ctrl+r\r\nforward:\r\n  notify: all\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if s, problems := loadSettings(settingsPath()); problems != nil || s.keys.labels[recentTab] != "Ctrl+R" || s.forward.notify != "all" {
		t.Fatal(s, problems)
	}
	t.Setenv("OMP_TABS_CONFIG", filepath.Join(dir, "missing.yml"))
	if _, problems := loadSettings(settingsPath()); len(problems) != 1 {
		t.Fatal("a named file must exist", problems)
	}
}

func TestAppearanceSettings(t *testing.T) {
	s, issues := parseSettings([]byte("appearance:\n  motion: off\n  liveGroup: collapsed\n  outputPreview: 0\n  highlightFailures: false\n"))
	want1 := appearanceSettings{Motion: "off", LiveGroup: "collapsed", OutputPreview: 0, HighlightFailures: false, DetailRows: 0, DetailStyle: "gutter", DetailLineNumbers: true, TabBarHeight: 1, TabWidth: "normal", TabWrap: "auto", ThemeSync: "follow"}
	if len(issues) != 0 || s.appearance != want1 {
		t.Fatal(s.appearance, issues)
	}
	s, issues = parseSettings([]byte("appearance:\n  motion: full\n  liveGroup: never\n  outputPreview: 9\n  highlightFailures: maybe\n"))
	want2 := appearanceSettings{Motion: "full", LiveGroup: "auto", OutputPreview: 2, HighlightFailures: true, DetailRows: 0, DetailStyle: "gutter", DetailLineNumbers: true, TabBarHeight: 1, TabWidth: "normal", TabWrap: "auto", ThemeSync: "follow"}
	if len(issues) != 3 || s.appearance != want2 {
		t.Fatal(s.appearance, issues)
	}
}

func documentedSettingKeys(t *testing.T, sample string) []string {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(sample), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Content) == 0 {
		t.Fatal("empty settings sample")
	}
	var keys []string
	var walk func(prefix string, n *yaml.Node)
	walk = func(prefix string, n *yaml.Node) {
		if n.Kind != yaml.MappingNode {
			t.Fatalf("%s is not a mapping", prefix)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			name, value := n.Content[i].Value, n.Content[i+1]
			path := name
			if prefix != "" {
				path = prefix + "." + name
			}
			if value.Kind == yaml.MappingNode && len(value.Content) > 0 {
				walk(path, value)
				continue
			}
			keys = append(keys, path)
		}
	}
	walk("", doc.Content[0])
	slices.Sort(keys)
	return keys
}

// The keys in the guides are copied by hand into real files.
func TestDocumentedSettings(t *testing.T) {
	wantApp := appearanceSettings{Motion: "subtle", LiveGroup: "auto", OutputPreview: 2, HighlightFailures: true, DetailRows: 0, DetailStyle: "gutter", DetailLineNumbers: true, TabBarHeight: 1, TabWidth: "normal", TabWrap: "auto", ThemeSync: "follow"}
	wantKeys := []string{
		"admin.mode",
		"appearance.accentOverride", "appearance.detailLineNumbers", "appearance.detailRows", "appearance.detailStyle",
		"appearance.highlightFailures", "appearance.liveGroup", "appearance.motion", "appearance.outputPreview",
		"appearance.sidebarWidth", "appearance.statusEffort", "appearance.tabBarHeight", "appearance.tabWidth",
		"appearance.tabWrap", "appearance.themeSync",
		"forward.clipboard", "forward.cursor", "forward.notify", "forward.progress", "forward.title",
		"keys.bottom", "keys.closeTab", "keys.find", "keys.globalDetails", "keys.imeEnter", "keys.jump",
		"keys.moveTabLeft", "keys.moveTabRight", "keys.newTab", "keys.nextCard", "keys.nextTab",
		"keys.pageDown", "keys.pageUp", "keys.pinTab", "keys.prevCard", "keys.prevTab", "keys.recent",
		"keys.renameTab", "keys.reopenTab", "keys.settings", "keys.sidebar", "keys.switcher",
		"queue.delivery",
		"scroll.bar", "scroll.detail", "scroll.page", "scroll.wheel",
		"sound.after", "sound.chimes",
		"triggers.hookBack", "triggers.newCommit", "triggers.schedule", "triggers.scheduleMinutes",
		"triggers.tabCompleted",
	}
	slices.Sort(wantKeys)
	for _, name := range []string{"docs/configuration.md", "docs/configuration.zh-CN.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		_, rest, _ := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "```yaml\n")
		sample, _, ok := strings.Cut(rest, "```")
		if !ok {
			t.Fatalf("%s has no settings sample", name)
		}
		if got := documentedSettingKeys(t, sample); !slices.Equal(got, wantKeys) {
			t.Fatalf("%s settings sample keys differ:\n got %v\nwant %v", name, got, wantKeys)
		}
		s, problems := parseSettings([]byte(sample))
		if problems != nil || s.forward != (forwarding{}) || s.appearance != wantApp || s.imeEnter != "smart" ||
			fmt.Sprint(s.keys.actions) != fmt.Sprint(defaultKeys.actions) ||
			s.queueMode() != "default" || s.triggers != defaultTriggerSettings() ||
			s.admin != "off" || s.scrolling != (scrolling{wheel: 3, detail: 3, bar: "auto"}) || s.sound != (soundSettings{after: 5}) {
			t.Fatalf("%s must list the defaults: %v %+v %+v\n%v", name, problems, s.forward, s.triggers, s.keys.actions)
		}
	}
}

func TestPagesKeepTheirKeys(t *testing.T) {
	vt := cvt.NewEmulator(40, 4)
	front := &tab{vt: vt, modes: map[int]bool{}, out: make(chan []byte, 8), done: make(chan struct{})}
	a := &app{active: front, total: 40, w: 40, h: 4}
	owned := func(names ...string) (all bool) {
		all = true
		for _, name := range names {
			c, err := parseChord(name)
			if err != nil {
				t.Fatal(err)
			}
			all = all && a.owns(c)
		}
		return all
	}
	if owned("alt+left") {
		t.Fatal("the composer gives up tab switching")
	}
	vt.WriteString("\x1b[?1049h")
	if !owned("alt+left", "alt+right", "alt+b") || owned("ctrl+q") || owned("alt+t") {
		t.Fatal("wrong keys for a full-screen page")
	}
	var k parser
	k.feed(a, []byte("\x1b[1;3D\x1bb"))
	if string(<-front.out) != "\x1b[1;3D" || string(<-front.out) != "\x1bb" {
		t.Fatal("the page did not get its keys")
	}
	a.side = sidebar{open: true, focus: true, width: 25}
	if owned("alt+b") {
		t.Fatal("Alt+B must still close a focused sidebar")
	}
}

func TestForward(t *testing.T) {
	newApp := func(yml string) (*app, *tab, *tab, *bytes.Buffer) {
		s, problems := parseSettings([]byte(yml))
		if problems != nil {
			t.Fatal(problems)
		}
		out := &bytes.Buffer{}
		a := &app{forward: s.forward, folder: "proj", outer: outerTerminal{out: out}}
		for range 2 {
			tab := &tab{vt: cvt.NewEmulator(20, 4), modes: map[int]bool{}, out: make(chan []byte, 8), done: make(chan struct{})}
			a.tabs = append(a.tabs, tab)
			a.listen(tab)
		}
		a.active = a.tabs[0]
		return a, a.tabs[0], a.tabs[1], out
	}
	everything := "\x1b]0;π ⠋ fix; login\x07\x1b]9;done\x1b\\\x1b]99;;ready\x1b\\\x1b]99;i=1:p=?;\x1b\\\x1b]777;notify;omp;hi\x07\x1b]9;4;3\x07\x1b]52;c;aGk=\x07\x1b]52;c;?\x07\x1b[5 q\x1b]9;9;C:/x\x07"
	a, front, _, out := newApp("")
	front.vt.WriteString(everything)
	a.relay()
	if out.Len() != 0 {
		t.Fatalf("forwarding is off by default: %q", out)
	}
	if front.name != "fix; login" || !front.busy {
		t.Fatalf("title with a semicolon: %q busy=%v", front.name, front.busy)
	}

	a, front, back, out := newApp("forward: {title: on, notify: active, progress: on, clipboard: on, cursor: on}")
	front.vt.WriteString(everything)
	back.vt.WriteString(strings.ReplaceAll(everything, "fix", "back"))
	a.relay()
	a.relay()
	want := "\x1b]9;done\x1b\\\x1b]99;;ready\x1b\\\x1b]777;notify;omp;hi\x1b\\\x1b]52;c;aGk=\x1b\\" +
		"\x1b[22;2t\x1b]2;π ⠋ fix; login\x1b\\\x1b]9;4;3\x1b\\\x1b[5 q"
	if out.String() != want {
		t.Fatalf("got  %q\nwant %q", out, want)
	}
	// Switching shows the other tab's state. Leaving puts all of it back.
	out.Reset()
	back.vt.WriteString("\x1b]9;4;0;\x07\x1b[0 q")
	a.active = back
	a.relay()
	if out.String() != "\x1b]2;π ⠋ back; login\x1b\\\x1b]9;4;0;\x1b\\\x1b[0 q" {
		t.Fatalf("after switching %q", out)
	}
	if got := a.outer.restore(); got != "\x1b[23;2t"+dropKeys {
		t.Fatalf("restore %q", got)
	}
	a, _, back, out = newApp("forward: {notify: all}")
	back.vt.WriteString(everything)
	a.relay()
	if out.String() != "\x1b]9;done\x1b\\\x1b]99;;ready\x1b\\\x1b]777;notify;omp;hi\x1b\\" {
		t.Fatalf("background notifications %q", out)
	}
}

func TestOuterReplies(t *testing.T) {
	out := &bytes.Buffer{}
	front := &tab{vt: cvt.NewEmulator(20, 4), modes: map[int]bool{}, out: make(chan []byte, 8), done: make(chan struct{})}
	a := &app{active: front, tabs: []*tab{front}, w: 20, h: 4, outer: outerTerminal{out: out}}
	a.listen(front)
	replies := "\x1b[?1u\x1b[?62;4c\x1b]11;rgb:ffff/ffff/f0f0\x1b\\"
	for step := 1; step <= len(replies); step++ {
		var k parser
		var r recorder
		for i := 0; i < len(replies); i += step {
			k.feed(&r, []byte(replies[i:min(i+step, len(replies))]))
		}
		if r.input.Len() != 0 || fmt.Sprintf("%q", r.replies) != fmt.Sprintf("%q", []string{"\x1b[?1u", "\x1b[?62;4c", "\x1b]11;rgb:ffff/ffff/f0f0"}) {
			t.Fatalf("step=%d typed %q replies %q", step, r.input.String(), r.replies)
		}
	}
	// Alt+] starts like a reply. It is typed once nothing follows.
	var k parser
	var r recorder
	k.feed(&r, []byte("\x1b]"))
	k.since = time.Now().Add(-time.Second)
	k.flush(&r)
	k.feed(&r, []byte("\x1b]11;rgb:ff"))
	k.since = time.Now().Add(-2 * time.Second)
	k.flush(&r)
	k.feed(&r, []byte("x"))
	if fmt.Sprintf("%q", r.chunks) != `["\x1b]" "x"]` {
		t.Fatalf("%q", r.chunks)
	}

	var live parser
	live.feed(a, []byte(replies))
	reply := make(chan string, 1)
	go func() { b := make([]byte, 99); n, _ := front.vt.Read(b); reply <- string(b[:n]) }()
	front.vt.WriteString("\x1b]11;?\x07")
	if got := <-reply; got != "\x1b]11;rgb:ffff/ffff/f0f0\x07" {
		t.Fatalf("OMP was told the background is %q", got)
	}
	if front.vt.Render() != cvt.NewEmulator(20, 4).Render() {
		t.Fatal("the reported background must not be painted")
	}
	if keyRecords {
		return
	}
	if out.String() != "\x1b[>1u" || a.outer.restore() != "\x1b[<u" {
		t.Fatalf("kitty terminal: %q then %q", out, a.outer.restore())
	}
	front.vt.WriteString("\x1b[?u\x1b[>5u")
	if got := string(<-front.out); got != "\x1b[?0u" || front.kitty() != 1 {
		t.Fatalf("%q %v", got, front.keyFlags)
	}
	front.vt.WriteString("\x1b[<u")
	if front.kitty() != 0 {
		t.Fatal(front.keyFlags)
	}
	out.Reset()
	a.outer = outerTerminal{out: out}
	live.feed(a, []byte("\x1b[?62c"))
	front.vt.WriteString("\x1b[?u\x1b[>5u\x1b[>4;2m")
	if out.String() != "\x1b[>4;1m" || a.outer.restore() != "\x1b[>4m" || len(front.out) != 0 || front.kitty() != 0 || front.otherKeys != 2 {
		t.Fatalf("plain terminal: %q %v %d", out, front.keyFlags, front.otherKeys)
	}
}

// Keys that Windows reports without a character still reach shortcuts:
// Ctrl with a digit or punctuation key, and Alt with a key of a non-Latin
// layout, match the same bindings as their kitty and legacy forms.
func TestRecordShortcutsWithoutLatinText(t *testing.T) {
	events := func(s settings, records bool, input string) []int {
		k := parser{keys: s.keys, records: records}
		var r recorder
		k.feed(&r, []byte(input))
		return r.events
	}
	custom, problems := parseSettings([]byte("keys:\n  jump: ctrl\n  nextTab: ctrl+.\n"))
	if problems != nil {
		t.Fatal(problems)
	}
	want := events(custom, false, "\x1b[49;5u\x1b[46;5u")
	if got := events(custom, true, pressed('1', 0, ctrlState)+pressed(190, 0, ctrlState)); len(want) != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("Ctrl+1 and Ctrl+. records: %v, kitty forms: %v", got, want)
	}
	defaults, _ := parseSettings(nil)
	want = events(defaults, false, "\x1bt\x1b.")
	// Alt+T and Alt+. on a Russian layout type е and ю.
	if got := events(defaults, true, pressed('T', 0x435, altState)+pressed(190, 0x44e, altState)); len(want) != 2 || !reflect.DeepEqual(got, want) {
		t.Fatalf("Alt records on a Cyrillic layout: %v, Latin forms: %v", got, want)
	}
	k := parser{keys: defaults.keys, records: true}
	var r recorder
	k.feed(&r, []byte(pressed('Z', 0x44f, altState)))
	if len(r.events) != 0 || r.input.String() != "\x1bя" {
		t.Fatalf("an unbound Alt key must still type its own letter: %v %q", r.events, r.input.String())
	}
}

// A paste whose end marker arrives in two reads with a pause between them
// ends, and no half marker is typed.
func TestSplitPasteEnd(t *testing.T) {
	var k parser
	var r recorder
	k.feed(&r, []byte("\x1b[200~hello\x1b[20"))
	k.since = time.Now().Add(-time.Second)
	k.flush(&r)
	k.feed(&r, []byte("1~"))
	if k.pasting || !reflect.DeepEqual(r.pastes, []bool{true, false}) || r.input.String() != "hello" {
		t.Fatalf("pasting=%v pastes=%v typed %q", k.pasting, r.pastes, r.input.String())
	}
}
