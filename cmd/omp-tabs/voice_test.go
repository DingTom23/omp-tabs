package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

const voiceTestSession = "11111111-1111-4111-8111-111111111111"

func voiceTestLang(t *testing.T, lang string) {
	t.Helper()
	old := uiLanguage
	uiLanguage = lang
	t.Cleanup(func() { uiLanguage = old })
}

func newVoiceApp(t *testing.T, voiceYAML string) (*app, *tab, string) {
	t.Helper()
	dir := t.TempDir()
	vt := cvt.NewEmulator(90, 26)
	t.Cleanup(func() { _ = vt.Close() })
	front := &tab{id: voiceTestSession, vt: vt, modes: map[int]bool{}, out: make(chan []byte, 64), done: make(chan struct{}), channel: filepath.Join(dir, "1.close")}
	text := "voice:\n  enabled: on\n" + voiceYAML
	s, issues := parseSettings([]byte(text))
	if len(issues) > 0 {
		t.Fatalf("test settings: %v", issues)
	}
	file := filepath.Join(dir, "omp-tabs.yml")
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{
		active: front, tabs: []*tab{front}, w: 90, h: 26, events: make(chan event, 4),
		controlDir: dir, settings: s, keys: s.keys, settingsFile: file,
	}
	return a, front, dir
}

func voiceCommands(t *testing.T, dir string) []map[string]any {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*.vcmd.*"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	var out []map[string]any
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var cmd map[string]any
		if err := json.Unmarshal(b, &cmd); err != nil {
			t.Fatalf("command %s: %v", filepath.Base(name), err)
		}
		out = append(out, cmd)
	}
	return out
}

func clearVoiceCommands(t *testing.T, dir string) {
	t.Helper()
	names, _ := filepath.Glob(filepath.Join(dir, "*.vcmd.*"))
	for _, name := range names {
		_ = os.Remove(name)
	}
}

func lastVoiceCommand(t *testing.T, dir string) map[string]any {
	t.Helper()
	cmds := voiceCommands(t, dir)
	if len(cmds) == 0 {
		t.Fatal("no voice commands written")
	}
	return cmds[len(cmds)-1]
}

func writeVoiceSnap(t *testing.T, tab *tab, snap voiceSnapshot) {
	t.Helper()
	snap.V = 1
	if snap.Updated == 0 {
		snap.Updated = time.Now().UnixNano()
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tab.channel+".voice", b, 0600); err != nil {
		t.Fatal(err)
	}
}

func voiceCaptureFor(id, target, state string) voiceCapture {
	return voiceCapture{
		ID: id, Kind: "dictate", Target: target, State: state, Model: "whisper-large-v3-turbo",
		Language: "zh", KeyLabel: "Alt+X", Mode: "tap", Preview: true, Levels: make([]float64, 12),
	}
}

func assertNoTabOutput(t *testing.T, tab *tab) {
	t.Helper()
	select {
	case b := <-tab.out:
		t.Fatalf("unexpected output delivered to tab: %q", b)
	default:
	}
}

func readTabOutput(t *testing.T, tab *tab) []byte {
	t.Helper()
	var all []byte
	for {
		select {
		case b := <-tab.out:
			all = append(all, b...)
		default:
			return all
		}
	}
}

func voiceRowIndex(t *testing.T, a *app, name string) int {
	t.Helper()
	for i, r := range a.preferences() {
		if r.name == name {
			return i
		}
	}
	t.Fatalf("voice preference %q not found", name)
	return -1
}

func openVoiceSettings(t *testing.T, a *app) {
	t.Helper()
	a.total, a.h = 80, 20
	a.toggleSettings()
	if a.page == nil {
		t.Fatal("settings did not open")
	}
	a.typeIn([]byte("\t"))
	a.typeIn([]byte("\t"))
	if a.page.group != settingsVoiceGroup {
		t.Fatalf("group = %d, want voice", a.page.group)
	}
}

// --- configuration -----------------------------------------------------------

func TestVoiceSettingsParseAndSave(t *testing.T) {
	voiceTestLang(t, "en")
	s, issues := parseSettings(nil)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	v := s.voice
	if v.Enabled || v.Key != "Alt+X" || v.Trigger != "both" || v.Model != "whisper-large-v3-turbo" || v.Language != "zh" || !v.Preview || v.AutoSend || len(v.Dictionary) != 0 {
		t.Fatalf("voice defaults = %+v", v)
	}
	src := `voice:
  enabled: on
  key: Ctrl+Alt+V
  trigger: hold
  model: whisper-small
  language: auto
  preview: off
  autoSend: on
  dictionary:
    OMP 塔布斯: omp-tabs
    "Git   Hub": GitHub
    "M C P": MCP
`
	s, issues = parseSettings([]byte(src))
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	v = s.voice
	c, _ := parseChord("Ctrl+Alt+V")
	if !v.Enabled || v.Key != c.String() || v.Trigger != "hold" || v.Model != "whisper-small" || v.Language != "auto" || v.Preview || !v.AutoSend {
		t.Fatalf("parsed voice = %+v", v)
	}
	want := []voiceRule{{"OMP 塔布斯", "omp-tabs"}, {"Git Hub", "GitHub"}, {"M C P", "MCP"}}
	if fmt.Sprint(v.Dictionary) != fmt.Sprint(want) {
		t.Fatalf("dictionary = %#v, want %#v", v.Dictionary, want)
	}

	// Case-insensitive duplicate sources update the existing position.
	s, issues = parseSettings([]byte("voice:\n  dictionary:\n    A: first\n    a: second\n"))
	if len(issues) > 0 || len(s.voice.Dictionary) != 1 || s.voice.Dictionary[0].From != "A" || s.voice.Dictionary[0].To != "second" {
		t.Fatalf("duplicates = %+v %v", s.voice.Dictionary, issues)
	}

	bad := []string{
		"voice:\n  enabled: maybe\n",
		"voice:\n  key: x\n",
		"voice:\n  key: F5\n",
		"voice:\n  trigger: double\n",
		"voice:\n  model: fluid-speech-pro\n",
		"voice:\n  language: fr\n",
		"voice:\n  dictionary: [a, b]\n",
		"voice:\n  dictionary:\n    \"\": x\n",
		"voice:\n  dictionary:\n    a:\n      b: c\n",
		"voice:\n  unknown: on\n",
	}
	for _, input := range bad {
		if _, issues := parseSettings([]byte(input)); len(issues) == 0 {
			t.Errorf("accepted invalid voice config %q", input)
		}
	}

	// A shortcut and the voice key may not collide while voice is enabled.
	s, issues = parseSettings([]byte("keys:\n  newTab: Alt+X\nvoice:\n  enabled: on\n  key: Alt+X\n"))
	if len(issues) == 0 || s.voice.Enabled {
		t.Fatalf("voice key conflict: enabled=%v issues=%v", s.voice.Enabled, issues)
	}
	// A disabled voice key does not block existing shortcuts from loading.
	s, issues = parseSettings([]byte("keys:\n  newTab: Alt+X\nvoice:\n  key: Alt+X\n"))
	if len(issues) != 0 || s.voice.Enabled || s.keys.labels[addTab] != "Alt+X" {
		t.Fatalf("disabled voice conflict: enabled=%v labels=%v issues=%v", s.voice.Enabled, s.keys.labels, issues)
	}
}

func TestVoiceSettingsYAMLAndDictionaryRoundTrip(t *testing.T) {
	voiceTestLang(t, "en")
	path := filepath.Join(t.TempDir(), "omp-tabs.yml")
	before := "# keep this comment\nvoice:\n  enabled: on\n  key: Alt+K\n"
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	dict := `{"OMP 塔布斯": "omp-tabs", "M C P": "MCP", "引号\"测试": "替换\\文本"}`
	if err := saveSetting(path, "voice", "dictionary", dict); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "# keep this comment") {
		t.Fatalf("comment lost:\n%s", data)
	}
	s, issues := loadSettings(path)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	if len(s.voice.Dictionary) != 3 || s.voice.Dictionary[0].From != "OMP 塔布斯" || s.voice.Dictionary[1].To != "MCP" || s.voice.Dictionary[2].From != `引号"测试` || s.voice.Dictionary[2].To != `替换\文本` {
		t.Fatalf("dictionary round trip: %#v", s.voice.Dictionary)
	}
	// Reorder and verify order is preserved in the flow mapping.
	if err := saveSetting(path, "voice", "dictionary", `{"M C P": "MCP", "Git Hub": "GitHub"}`); err != nil {
		t.Fatal(err)
	}
	s, issues = loadSettings(path)
	if len(issues) > 0 || len(s.voice.Dictionary) != 2 || s.voice.Dictionary[0].From != "M C P" || s.voice.Dictionary[1].From != "Git Hub" {
		t.Fatalf("reordered dictionary: %#v %v", s.voice.Dictionary, issues)
	}
	if err := saveSetting(path, "voice", "dictionary", ""); err != nil {
		t.Fatal(err)
	}
	s, issues = loadSettings(path)
	if len(issues) > 0 || len(s.voice.Dictionary) != 0 {
		t.Fatalf("dictionary not cleared: %#v %v", s.voice.Dictionary, issues)
	}
	if err := saveSetting(path, "voice", "key", "Alt+K"); err != nil {
		t.Fatal(err)
	}
	s, _ = loadSettings(path)
	if s.voice.Key != "Alt+K" || s.keys.labels[addTab] == "Alt+K" {
		t.Fatalf("voice key save: %+v %v", s.voice, s.keys.labels)
	}
	if err := saveSetting(path, "voice", "key", "Alt+T"); err == nil {
		t.Fatal("saved a voice key conflicting with shortcuts")
	}
	if err := saveSetting(path, "voice", "key", "x"); err == nil {
		t.Fatal("saved a voice key without a modifier")
	}
}

// --- key state machine -------------------------------------------------------

func TestVoiceShortPressToggleAndEsc(t *testing.T) {
	voiceTestLang(t, "en")
	a, tab, dir := newVoiceApp(t, "")
	a.typeIn([]byte("\x1bx"))
	cmd := lastVoiceCommand(t, dir)
	if cmd["op"] != "start" || cmd["target"] != "parent" || cmd["model"] != "whisper-large-v3-turbo" || cmd["keyLabel"] != "Alt+X" {
		t.Fatalf("start command = %+v", cmd)
	}
	if !a.voiceActive() || a.voiceCapture().State != "starting" || a.voice.target != "parent" {
		t.Fatalf("optimistic capture = %+v", a.voiceCapture())
	}
	if !a.voiceMarkFor(tab) {
		t.Fatal("active origin tab should show the voice mark")
	}
	assertNoTabOutput(t, tab)

	// Typing in the bound tab is ignored while recording.
	a.typeIn([]byte("abc"))
	assertNoTabOutput(t, tab)

	// A second press stops; no key release is needed on this terminal.
	a.typeIn([]byte("\x1bx"))
	cmds := voiceCommands(t, dir)
	if len(cmds) != 2 || cmds[1]["op"] != "stop" || cmds[1]["id"] != a.voice.id {
		t.Fatalf("stop commands = %+v", cmds)
	}

	// Esc cancels and returns to normal input.
	a.typeIn([]byte("\x1b"))
	cmds = voiceCommands(t, dir)
	if len(cmds) != 3 || cmds[2]["op"] != "cancel" || cmds[2]["id"] != "v1" {
		t.Fatalf("cancel commands = %+v", cmds)
	}
	if a.voice.origin != nil || a.voiceActive() {
		t.Fatal("Esc did not reset voice state")
	}
	assertNoTabOutput(t, tab)

	// Esc with no active voice still goes to OMP.
	a.typeIn([]byte("\x1b"))
	if got := string(readTabOutput(t, tab)); got != "\x1b" {
		t.Fatalf("Esc after reset delivered %q", got)
	}

	// Disabled voice leaves the key to OMP.
	s, _ := parseSettings(nil)
	a.settings = s
	a.typeIn([]byte("\x1bx"))
	if len(voiceCommands(t, dir)) != 3 {
		t.Fatal("disabled voice still sent a command")
	}
	if got := string(readTabOutput(t, tab)); got != "\x1bx" {
		t.Fatalf("disabled voice key delivered %q", got)
	}
}

func TestVoicePressModesWithKeyRelease(t *testing.T) {
	voiceTestLang(t, "en")
	pressX := press{seq: []byte("\x1bx"), vk: 88, record: []byte("down")}

	t.Run("short press toggles and repeats are ignored", func(t *testing.T) {
		a, _, dir := newVoiceApp(t, "")
		a.typeIn([]byte("\x1bx"))
		clearVoiceCommands(t, dir)
		a.typeKey(pressX)
		// That was already active: this second press stops rather than starting.
		if cmds := voiceCommands(t, dir); len(cmds) != 1 || cmds[0]["op"] != "stop" {
			t.Fatalf("second press = %+v", cmds)
		}
		a.typeIn([]byte("\x1b"))
		clearVoiceCommands(t, dir)

		a.typeKey(pressX)
		// Repeated key-down from auto-repeat before release is ignored.
		a.typeKey(pressX)
		a.typeKey(pressX)
		if cmds := voiceCommands(t, dir); len(cmds) != 1 || cmds[0]["op"] != "start" {
			t.Fatalf("repeat commands = %+v", cmds)
		}
		a.keyUp(88, []byte("up"))
		if cmds := voiceCommands(t, dir); len(cmds) != 1 {
			t.Fatalf("short release stopped capture: %+v", cmds)
		}
		if !a.voiceActive() {
			t.Fatal("short release should leave toggle recording active")
		}
		a.typeKey(pressX)
		a.keyUp(88, []byte("up"))
		cmds := voiceCommands(t, dir)
		if len(cmds) != 2 || cmds[1]["op"] != "stop" {
			t.Fatalf("second tap commands = %+v", cmds)
		}
		assertNoTabOutput(t, a.active)
	})

	t.Run("holding past threshold switches to hold-to-talk", func(t *testing.T) {
		a, _, dir := newVoiceApp(t, "")
		base := time.Now()
		a.voice = voiceRuntime{}
		a.typeKey(pressX)
		// Simulate time passing while the key remains down.
		a.voice.pressAt = base.Add(-voiceHoldThreshold - 20*time.Millisecond)
		a.voiceTick(base)
		cmds := voiceCommands(t, dir)
		if len(cmds) != 2 || cmds[1]["op"] != "hold" || a.voiceCapture().Mode != "hold" {
			t.Fatalf("hold commands = %+v mode=%s", cmds, a.voiceCapture().Mode)
		}
		a.keyUp(88, []byte("up"))
		cmds = voiceCommands(t, dir)
		if len(cmds) != 3 || cmds[2]["op"] != "stop" {
			t.Fatalf("hold release commands = %+v", cmds)
		}
	})

	t.Run("hold-only trigger stops on release and falls back on terminals without records", func(t *testing.T) {
		a, _, dir := newVoiceApp(t, "  trigger: hold\n")
		a.typeKey(pressX)
		cmds := voiceCommands(t, dir)
		if len(cmds) != 2 || cmds[0]["op"] != "start" || cmds[1]["op"] != "hold" {
			t.Fatalf("hold trigger start = %+v", cmds)
		}
		a.keyUp(88, []byte("up"))
		cmds = voiceCommands(t, dir)
		if len(cmds) != 3 || cmds[2]["op"] != "stop" {
			t.Fatalf("hold trigger release = %+v", cmds)
		}

		b, _, bdir := newVoiceApp(t, "  trigger: hold\n")
		b.typeIn([]byte("\x1bx")) // no vk: no key release on this terminal
		cmds = voiceCommands(t, bdir)
		if len(cmds) != 1 || cmds[0]["op"] != "start" || b.voiceCapture().Mode != "tap" {
			t.Fatalf("fallback start = %+v mode=%s", cmds, b.voiceCapture().Mode)
		}
		b.typeIn([]byte("\x1bx"))
		cmds = voiceCommands(t, bdir)
		if len(cmds) != 2 || cmds[1]["op"] != "stop" {
			t.Fatalf("fallback second press = %+v", cmds)
		}
	})

	t.Run("tap-only trigger never stops on release", func(t *testing.T) {
		a, _, dir := newVoiceApp(t, "  trigger: tap\n")
		a.typeKey(pressX)
		a.voice.pressAt = time.Now().Add(-voiceHoldThreshold - 10*time.Millisecond)
		a.voiceTick(time.Now())
		a.keyUp(88, []byte("up"))
		cmds := voiceCommands(t, dir)
		if len(cmds) != 1 || cmds[0]["op"] != "start" || a.voiceCapture().Mode != "tap" {
			t.Fatalf("tap-only commands = %+v mode=%s", cmds, a.voiceCapture().Mode)
		}
	})
}

// --- snapshot lifecycle ------------------------------------------------------

func TestVoiceParentCompletionAutoSendAndErrors(t *testing.T) {
	voiceTestLang(t, "en")
	a, tab, dir := newVoiceApp(t, "")
	a.typeIn([]byte("\x1bx"))
	id := a.voice.id
	rec := voiceCaptureFor(id, "parent", "recording")
	rec.Confirmed, rec.Pending = "hello", " world"
	writeVoiceSnap(t, tab, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	if c := a.voiceCapture(); c == nil || c.State != "recording" || c.Confirmed != "hello" {
		t.Fatalf("recording snapshot = %+v", c)
	}
	clearVoiceCommands(t, dir)
	done := voiceCaptureFor(id, "parent", "done")
	done.FinalText, done.RawText, done.Inserted = "hello world", "hello world", true
	writeVoiceSnap(t, tab, voiceSnapshot{Capture: &done})
	a.pollVoices()
	if a.voice.origin != nil || a.voiceActive() {
		t.Fatal("done capture was not cleared")
	}
	if cmds := voiceCommands(t, dir); len(cmds) != 1 || cmds[0]["op"] != "dismiss" {
		t.Fatalf("done dismiss = %+v", cmds)
	}
	assertNoTabOutput(t, tab)

	// Auto-send submits only when the parent view is the active view.
	a2, tab2, dir2 := newVoiceApp(t, "  autoSend: on\n")
	a2.typeIn([]byte("\x1bx"))
	id2 := a2.voice.id
	writeVoiceSnap(t, tab2, voiceSnapshot{Capture: func() *voiceCapture {
		c := voiceCaptureFor(id2, "parent", "done")
		c.FinalText, c.Inserted = "send me", true
		return &c
	}()})
	a2.pollVoices()
	if got := string(readTabOutput(t, tab2)); got != "\r" {
		t.Fatalf("autoSend delivered %q", got)
	}
	if cmds := voiceCommands(t, dir2); len(cmds) != 2 || cmds[0]["op"] != "start" || cmds[1]["op"] != "dismiss" {
		t.Fatalf("autoSend commands = %+v", cmds)
	}

	// Error codes remain visible until Esc, then dismiss.
	a3, tab3, dir3 := newVoiceApp(t, "")
	a3.typeIn([]byte("\x1bx"))
	id3 := a3.voice.id
	errCap := voiceCaptureFor(id3, "parent", "error")
	errCap.Code, errCap.Detail = "model_missing", "whisper"
	writeVoiceSnap(t, tab3, voiceSnapshot{Capture: &errCap})
	a3.pollVoices()
	if !a3.voiceErrorShown() || !a3.voiceMarkFor(tab3) {
		t.Fatal("error capture not visible")
	}
	a3.typeIn([]byte("\x1b"))
	if cmds := voiceCommands(t, dir3); len(cmds) != 2 || cmds[1]["op"] != "dismiss" || cmds[1]["id"] != id3 {
		t.Fatalf("Esc error commands = %+v", cmds)
	}
	if a3.voice.origin != nil {
		t.Fatal("Esc did not dismiss error")
	}

	// Errors auto-dismiss after the linger window.
	a4, tab4, dir4 := newVoiceApp(t, "")
	a4.typeIn([]byte("\x1bx"))
	id4 := a4.voice.id
	err4 := voiceCaptureFor(id4, "parent", "error")
	err4.Code = "no_speech"
	writeVoiceSnap(t, tab4, voiceSnapshot{Capture: &err4})
	a4.pollVoices()
	if !a4.voiceErrorShown() {
		t.Fatal("expected error")
	}
	clearVoiceCommands(t, dir4)
	a4.voiceTick(time.Now().Add(voiceErrorLinger + time.Second))
	if a4.voice.origin != nil {
		t.Fatal("error did not auto-dismiss")
	}
	if cmds := voiceCommands(t, dir4); len(cmds) != 1 || cmds[0]["op"] != "dismiss" {
		t.Fatalf("auto dismiss commands = %+v", cmds)
	}
}

func TestVoiceAutoSendNeedsOriginalEditor(t *testing.T) {
	for _, state := range []string{"changed session", "approval", "sidebar"} {
		t.Run(state, func(t *testing.T) {
			a, front, _ := newVoiceApp(t, "  autoSend: on\n")
			a.typeIn([]byte("\x1bx"))
			done := voiceCaptureFor(a.voice.id, "parent", "done")
			done.FinalText, done.Inserted = "hello", true
			switch state {
			case "changed session":
				front.id = "22222222-2222-4222-8222-222222222222"
			case "approval":
				a.prompts = append(a.prompts, &prompt{t: front})
			case "sidebar":
				a.side.open, a.side.focus = true, true
			}
			writeVoiceSnap(t, front, voiceSnapshot{Capture: &done})
			a.pollVoices()
			assertNoTabOutput(t, front)
		})
	}
}

func TestVoiceChildTargetBindingDraftAndAutoSend(t *testing.T) {
	voiceTestLang(t, "en")
	a, front, dir := newVoiceApp(t, "")
	snap := subFixture()
	snap.Session = front.id
	front.subs.data = snap
	front.subs.open("s1")
	if !a.subviewActive(front) {
		t.Fatal("child view should be active")
	}

	a.typeIn([]byte("\x1bx"))
	start := lastVoiceCommand(t, dir)
	if start["op"] != "start" || start["target"] != "child" || start["route"] != "Alpha" {
		t.Fatalf("child start = %+v", start)
	}
	id := a.voice.id
	rec := voiceCaptureFor(id, "child", "recording")
	rec.Route, rec.Confirmed, rec.Pending = "Alpha", "GitHub", " MCP"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &rec})
	a.pollVoices()

	rows := a.subsessionRows(front)
	view := strings.Join(rows, "\n")
	plain := ansi.Strip(view)
	for _, want := range []string{"Listening", "→ Alpha", "Alt+X again to finish", "GitHub MCP"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("child voice bar missing %q:\n%s", want, plain)
		}
	}
	if !strings.Contains(view, "\x1b[38;2;93;104;119m") {
		t.Fatal("pending preview should use the dim style")
	}
	if len(front.subs.drafts) != 0 {
		t.Fatalf("draft changed during recording: %v", front.subs.drafts)
	}
	a.typeIn([]byte("x"))
	if len(front.subs.drafts) != 0 {
		t.Fatalf("typing leaked into draft during recording: %v", front.subs.drafts)
	}

	clearVoiceCommands(t, dir)
	done := voiceCaptureFor(id, "child", "done")
	done.FinalText = "MCP"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &done})
	a.pollVoices()
	if front.subs.drafts["s1"] != "MCP" {
		t.Fatalf("child draft = %q", front.subs.drafts["s1"])
	}
	if a.voice.origin != nil {
		t.Fatal("child done did not clear voice state")
	}
	if cmds := voiceCommands(t, dir); len(cmds) != 1 || cmds[0]["op"] != "dismiss" {
		t.Fatalf("child dismiss = %+v", cmds)
	}
	if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("1.close.subcmd.%d", a.subSerial))); err == nil {
		t.Fatal("autoSend off should not send a subsession message")
	}

	// Existing Latin draft gets a separating space; Chinese draft does not.
	front.subs.drafts["s1"] = "hello"
	a.typeIn([]byte("\x1bx"))
	id = a.voice.id
	done = voiceCaptureFor(id, "child", "done")
	done.Target, done.FinalText = "child", "world"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &done})
	a.pollVoices()
	if front.subs.drafts["s1"] != "hello world" {
		t.Fatalf("spaced draft = %q", front.subs.drafts["s1"])
	}
	front.subs.drafts["s1"] = "你好"
	a.typeIn([]byte("\x1bx"))
	id = a.voice.id
	done = voiceCaptureFor(id, "child", "done")
	done.FinalText = "GitHub"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &done})
	a.pollVoices()
	if front.subs.drafts["s1"] != "你好GitHub" {
		t.Fatalf("Chinese draft = %q", front.subs.drafts["s1"])
	}

	// Auto-send submits into the same child view and clears the draft.
	s, _ := parseSettings([]byte("voice:\n  enabled: on\n  autoSend: on\n"))
	a.settings, a.keys = s, s.keys
	front.subs.drafts["s1"] = ""
	a.typeIn([]byte("\x1bx"))
	id = a.voice.id
	done = voiceCaptureFor(id, "child", "done")
	done.FinalText = "go"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &done})
	a.pollVoices()
	if front.subs.view != "s1" || front.subs.drafts["s1"] != "" {
		t.Fatalf("autoSend draft/view = %q %q", front.subs.drafts["s1"], front.subs.view)
	}
	b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("1.close.subcmd.%d", a.subSerial)))
	if err != nil {
		t.Fatalf("autoSend subcmd: %v", err)
	}
	var sent map[string]any
	if json.Unmarshal(b, &sent) != nil || sent["op"] != "send" || sent["text"] != "go" || sent["sub"] != "s1" {
		t.Fatalf("autoSend subcmd = %s", b)
	}

	// When the target view is left before completion, only the draft is kept.
	a.typeIn([]byte("\x1bx"))
	id = a.voice.id
	front.subs.closeView()
	front.subs.drafts["s1"] = ""
	done = voiceCaptureFor(id, "child", "done")
	done.FinalText = "background"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &done})
	a.pollVoices()
	if front.subs.drafts["s1"] != "background" {
		t.Fatalf("background draft = %q", front.subs.drafts["s1"])
	}
	if _, err := os.Stat(filepath.Join(dir, fmt.Sprintf("1.close.subcmd.%d", a.subSerial+1))); err == nil {
		t.Fatal("autoSend sent while another view was active")
	}
}

func TestVoiceTargetIsolationSwitchTabAndLifecycleCancel(t *testing.T) {
	voiceTestLang(t, "en")
	a, first, dir := newVoiceApp(t, "")
	snap := subFixture()
	snap.Session = first.id
	first.subs.data = snap
	first.subs.open("s1")

	// A second tab lets typing continue while the first tab records.
	dir2 := filepath.Join(dir, "tab2")
	if err := os.MkdirAll(dir2, 0700); err != nil {
		t.Fatal(err)
	}
	vt2 := cvt.NewEmulator(90, 26)
	t.Cleanup(func() { _ = vt2.Close() })
	second := &tab{id: "22222222-2222-4222-8222-222222222222", vt: vt2, modes: map[int]bool{}, out: make(chan []byte, 16), done: make(chan struct{}), channel: filepath.Join(dir2, "2.close")}
	a.tabs = append(a.tabs, second)
	a.selectTab(1)
	if a.active != second {
		t.Fatal("selectTab failed")
	}
	// Start in the second tab's parent view.
	a.typeIn([]byte("\x1bx"))
	start := lastVoiceCommand(t, dir2)
	if start["op"] != "start" || start["target"] != "parent" {
		t.Fatalf("tab2 start = %+v", start)
	}
	id := a.voice.id
	// Switching back to the first tab must not reroute the capture.
	a.selectTab(0)
	a.typeKey(press{seq: []byte("a")})
	if got := string(readTabOutput(t, first)); got != "a" {
		t.Fatalf("typing in the other tab delivered %q", got)
	}
	assertNoTabOutput(t, second)
	// Completion still goes to tab two (inserted by its extension), not tab one.
	clearVoiceCommands(t, dir2)
	done := voiceCaptureFor(id, "parent", "done")
	done.FinalText, done.Inserted = "second tab text", true
	writeVoiceSnap(t, second, voiceSnapshot{Capture: &done})
	a.pollVoices()
	if a.voice.origin != nil {
		t.Fatal("second tab capture not finished")
	}
	if cmds := voiceCommands(t, dir2); len(cmds) != 1 || cmds[0]["op"] != "dismiss" {
		t.Fatalf("second tab dismiss = %+v", cmds)
	}
	if len(a.tabs[0].subs.drafts) != 0 {
		t.Fatal("text leaked into the first tab")
	}

	// Esc cancels an active background tab capture globally.
	a.selectTab(1)
	a.typeIn([]byte("\x1bx"))
	id = a.voice.id
	a.selectTab(0)
	clearVoiceCommands(t, dir2)
	a.typeIn([]byte("\x1b"))
	if cmds := voiceCommands(t, dir2); len(cmds) != 1 || cmds[0]["op"] != "cancel" || cmds[0]["id"] != id {
		t.Fatalf("background Esc commands = %+v", cmds)
	}
	if a.voice.origin != nil {
		t.Fatal("background capture not cleared by Esc")
	}

	// Session change cancels the capture and reports a notice.
	a.selectTab(1)
	a.typeIn([]byte("\x1bx"))
	clearVoiceCommands(t, dir2)
	second.id = "33333333-3333-4333-8333-333333333333"
	a.voiceTick(time.Now())
	if cmds := voiceCommands(t, dir2); len(cmds) != 1 || cmds[0]["op"] != "cancel" {
		t.Fatalf("session change commands = %+v", cmds)
	}
	if a.voice.origin != nil || a.notice == "" {
		t.Fatalf("session change state origin=%v notice=%q", a.voice.origin, a.notice)
	}

	// Removing the target child cancels an active capture in that tab.
	a.selectTab(0)
	first.subs.open("s1")
	a.typeIn([]byte("\x1bx"))
	if lastVoiceCommand(t, dir)["target"] != "child" {
		t.Fatal("expected child target")
	}
	clearVoiceCommands(t, dir)
	first.subs.data.Subs = nil
	a.voiceTick(time.Now())
	if cmds := voiceCommands(t, dir); len(cmds) != 1 || cmds[0]["op"] != "cancel" {
		t.Fatalf("missing child commands = %+v", cmds)
	}
	if a.voice.origin != nil {
		t.Fatal("missing child did not cancel capture")
	}

	// Removing the origin tab drops the capture without touching another tab.
	first.subs.data = snap
	first.subs.open("s1")
	a.typeIn([]byte("\x1bx"))
	if cmd := lastVoiceCommand(t, dir); cmd["op"] != "start" || cmd["target"] != "child" {
		t.Fatalf("final origin start = %+v (voice=%+v)", cmd, a.voice)
	}
	clearVoiceCommands(t, dir)
	a.remove(first, nil)
	if a.voice.origin != nil {
		t.Fatal("remove kept voice origin")
	}
	// Removing the tab also cleans its control files, including any cancel
	// queued for the exiting extension.
	if cmds := voiceCommands(t, dir); len(cmds) != 0 {
		t.Fatalf("removed tab left commands = %+v", cmds)
	}
}

func TestVoiceChildBarStatesAndLayout(t *testing.T) {
	voiceTestLang(t, "en")
	a, front, _ := newVoiceApp(t, "")
	snap := subFixture()
	snap.Session = front.id
	front.subs.data = snap
	front.subs.open("s1")

	a.typeIn([]byte("\x1bx"))
	id := a.voice.id
	rec := voiceCaptureFor(id, "child", "recording")
	rec.Route, rec.Mode, rec.Confirmed, rec.Pending = "Alpha", "hold", "fixed", " volatile"
	rec.Levels = []float64{0, 0.2, 0.5, 1, 0.8, 0.3, 0.1, 0, 0.6, 0.9, 0.4, 0.2}
	rec.Preview = true
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	plain := ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	for _, want := range []string{"Listening", "→ Alpha", "Release Alt+X to finish", "fixed volatile"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("hold bar missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "▁▁▁▁▁▁▁▁▁▁▁▁") {
		t.Fatal("waveform should reflect levels")
	}

	// Preview off hides text while keeping the status line.
	rec.Preview = false
	rec.Confirmed, rec.Pending = "hidden", " words"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	plain = ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	if strings.Contains(plain, "hidden") || strings.Contains(plain, "words") {
		t.Fatalf("preview off leaked text:\n%s", plain)
	}
	if !strings.Contains(plain, "Listening") {
		t.Fatal("preview off hid the status line")
	}

	// Error bar explains the stable code and Esc dismisses it.
	errCap := voiceCaptureFor(id, "child", "error")
	errCap.Route, errCap.Code, errCap.Detail = "Alpha", "model_missing", "missing.onnx"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &errCap})
	a.pollVoices()
	plain = ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	for _, want := range []string{"Voice input unavailable", "Whisper Large V3 Turbo is not downloaded", "Esc dismiss", "missing.onnx"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("error bar missing %q:\n%s", want, plain)
		}
	}
	a.typeIn([]byte("\x1b"))
	if a.voice.origin != nil {
		t.Fatal("Esc did not dismiss the error bar")
	}

	// Chinese labels are only asserted under an explicit Chinese locale.
	voiceTestLang(t, "zh")
	a.typeIn([]byte("\x1bx"))
	id = a.voice.id
	rec = voiceCaptureFor(id, "child", "recording")
	rec.Route, rec.Mode = "Alpha", "hold"
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	plain = ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	if !strings.Contains(plain, "正在听") || !strings.Contains(plain, "松开 Alt+X 结束 · Esc 取消") {
		t.Fatalf("Chinese hold bar:\n%s", plain)
	}
	voiceTestLang(t, "en")
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &rec})
	a.pollVoices()

	// Narrow layouts must stay inside the window.
	for _, w := range []int{20, 32, 45, 90} {
		for _, h := range []int{8, 12, 26} {
			a.w, a.h = w, h
			front.vt.Resize(w, h)
			rows := a.subsessionRows(front)
			if len(rows) != h {
				t.Fatalf("%dx%d: rows=%d", w, h, len(rows))
			}
			for _, row := range rows {
				if ansi.StringWidth(row) > w {
					t.Fatalf("%dx%d: overflow %q", w, h, ansi.Strip(row))
				}
			}
		}
	}
}

func TestVoiceParentTargetInChildViewAndTabMark(t *testing.T) {
	voiceTestLang(t, "en")
	a, front, dir := newVoiceApp(t, "")
	a.typeIn([]byte("\x1bx"))
	start := lastVoiceCommand(t, dir)
	if start["target"] != "parent" {
		t.Fatalf("start target = %v", start["target"])
	}
	id := a.voice.id
	snap := subFixture()
	snap.Session = front.id
	front.subs.data = snap
	front.subs.open("s1")
	rec := voiceCaptureFor(id, "parent", "recording")
	writeVoiceSnap(t, front, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	plain := ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	if !strings.Contains(plain, "main chat") || !strings.Contains(plain, "→ main chat") {
		t.Fatalf("parent route missing in child view:\n%s", plain)
	}
	line, _, _ := bar([]label{{name: "Alpha", voice: true}}, 0, 40, 0)
	if !strings.Contains(ansi.Strip(line), "♪") {
		t.Fatalf("voice tab mark missing: %q", ansi.Strip(line))
	}
	// An unnamed first tab keeps the voice mark instead of reverting to its number.
	line, _, _ = bar([]label{{voice: true}}, 0, 40, 0)
	if plain := ansi.Strip(line); !strings.Contains(plain, "♪") || strings.Contains(plain, " 1 ") {
		t.Fatalf("unnamed voice tab mark: %q", plain)
	}
}

func TestVoiceSettingsKeepsBackgroundCapture(t *testing.T) {
	voiceTestLang(t, "en")
	a, first, dir := newVoiceApp(t, "")
	vt := cvt.NewEmulator(90, 26)
	t.Cleanup(func() { _ = vt.Close() })
	second := &tab{id: "22222222-2222-4222-8222-222222222222", vt: vt, modes: map[int]bool{}, out: make(chan []byte, 8), done: make(chan struct{}), channel: filepath.Join(dir, "2.close")}
	a.tabs = append(a.tabs, second)
	a.selectTab(0)
	a.typeIn([]byte("\x1bx"))
	clearVoiceCommands(t, dir)
	a.selectTab(1)
	a.total, a.h = 80, 20
	a.toggleSettings()
	if a.page == nil {
		t.Fatal("settings did not open")
	}
	if !a.voiceActive() || a.voice.origin != first {
		t.Fatal("opening Settings in another tab cancelled the background capture")
	}
	if cmds := voiceCommands(t, dir); len(cmds) != 0 {
		t.Fatalf("background capture received %+v", cmds)
	}
	a.closeSettings()
}

// --- settings: voice tab -----------------------------------------------------

func TestVoiceSettingsRowsAndActions(t *testing.T) {
	voiceTestLang(t, "en")
	a, tab, dir := newVoiceApp(t, "  model: whisper-base\n")
	openVoiceSettings(t, a)
	statusCmd := lastVoiceCommand(t, dir)
	if statusCmd["op"] != "status" || statusCmd["model"] != "whisper-base" {
		t.Fatalf("status request = %+v", statusCmd)
	}
	clearVoiceCommands(t, dir)

	if got := voiceBytes(1572864); got != "1.5 MB" {
		t.Fatalf("voiceBytes = %q", got)
	}
	cache := &voiceCache{Model: "whisper-base", Cached: true, Bytes: 1572864, Path: "/cache/whisper-base", CheckedAt: 1}
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: cache})
	a.pollVoices()
	rows := a.preferences()
	byName := map[string]preference{}
	for _, r := range rows {
		byName[r.name] = r
	}
	if byName["enabled"].value != "on" || byName["model"].value != "whisper-base" || byName["trigger"].value != "both" || byName["language"].value != "zh" {
		t.Fatalf("voice values = %+v", byName)
	}
	if !strings.Contains(byName["modelStatus"].value, "Downloaded") || !strings.Contains(byName["modelStatus"].value, "1.5 MB") {
		t.Fatalf("model status = %q", byName["modelStatus"].value)
	}
	if byName["cachePath"].value != "/cache/whisper-base" || !strings.Contains(byName["cachePath"].help, "1.5 MB") {
		t.Fatalf("cache row = %+v", byName["cachePath"])
	}
	if byName["download"].value != "Downloaded" || byName["download"].kind != "action" {
		t.Fatalf("download row = %+v", byName["download"])
	}
	if byName["key"].kind != "keycap" || byName["dictionary"].kind != "action" || byName["micTest"].kind != "action" {
		t.Fatalf("row kinds = %+v", byName)
	}

	// Rows render inside the settings page at every size without overflowing.
	for _, w := range []int{32, 45, 80, 135} {
		for _, h := range []int{6, 10, 20} {
			a.total, a.w, a.h = w, w, h
			page := a.settingsRows()
			if len(page) != h {
				t.Fatalf("%dx%d rows=%d", w, h, len(page))
			}
			for _, line := range page {
				if ansi.StringWidth(line) > w {
					t.Fatalf("%dx%d overflow %q", w, h, ansi.Strip(line))
				}
			}
		}
	}
	a.total, a.w, a.h = 80, 80, 20

	// Adjusting a choice saves it and reloading keeps the file valid.
	a.page.index = voiceRowIndex(t, a, "trigger")
	a.typeIn([]byte("\x1b[C"))
	if a.settings.voice.Trigger != "tap" {
		t.Fatalf("trigger = %q", a.settings.voice.Trigger)
	}
	s, issues := loadSettings(a.settingsFile)
	if len(issues) > 0 || s.voice.Trigger != "tap" {
		t.Fatalf("saved trigger: %+v %v", s.voice, issues)
	}
	clearVoiceCommands(t, dir)
	a.page.index = voiceRowIndex(t, a, "model")
	a.typeIn([]byte("\x1b[C"))
	if a.settings.voice.Model != "whisper-large-v3-turbo" {
		t.Fatalf("model = %q", a.settings.voice.Model)
	}
	if cmd := lastVoiceCommand(t, dir); cmd["op"] != "status" || cmd["model"] != "whisper-large-v3-turbo" {
		t.Fatalf("model change status = %+v", cmd)
	}
	a.typeIn([]byte("\x1b[D"))
	if a.settings.voice.Model != "whisper-base" {
		t.Fatalf("model back = %q", a.settings.voice.Model)
	}

	// Already-cached model does not start another download.
	clearVoiceCommands(t, dir)
	a.page.index = voiceRowIndex(t, a, "download")
	a.typeIn([]byte("\r"))
	if len(voiceCommands(t, dir)) != 0 || a.page.message == "" {
		t.Fatalf("cached download action: cmds=%v msg=%q", voiceCommands(t, dir), a.page.message)
	}

	// Not cached: Enter requests a download, then the row becomes cancel.
	cache = &voiceCache{Model: "whisper-base", Cached: false, Bytes: 0, Path: "/cache/whisper-base", CheckedAt: 2}
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: cache})
	a.pollVoices()
	if !strings.Contains(byNameValue(t, a, "modelStatus"), "Not downloaded") {
		t.Fatalf("not downloaded status = %q", byNameValue(t, a, "modelStatus"))
	}
	a.page.index = voiceRowIndex(t, a, "download")
	a.typeIn([]byte("\r"))
	if cmd := lastVoiceCommand(t, dir); cmd["op"] != "download" || cmd["model"] != "whisper-base" {
		t.Fatalf("download command = %+v", cmd)
	}
	clearVoiceCommands(t, dir)
	dl := &voiceDownload{Model: "whisper-base", State: "downloading", Percent: 40, Loaded: 252, Total: 630, File: "decoder.onnx"}
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: cache, Download: dl})
	a.pollVoices()
	if status := byNameValue(t, a, "modelStatus"); !strings.Contains(status, "Downloading 40%") || !strings.Contains(status, "decoder.onnx") {
		t.Fatalf("downloading status = %q", status)
	}
	if dlRow := byNamePref(t, a, "download"); dlRow.value != "40% ›" || !strings.Contains(strings.ToLower(dlRow.label), "cancel") {
		t.Fatalf("download row while active = %+v", dlRow)
	}
	a.typeIn([]byte("\r"))
	if cmd := lastVoiceCommand(t, dir); cmd["op"] != "cancel_download" {
		t.Fatalf("cancel download command = %+v", cmd)
	}
	cancelled := &voiceDownload{Model: "whisper-base", State: "cancelled", Percent: 40}
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: cache, Download: cancelled})
	a.pollVoices()
	if status := byNameValue(t, a, "modelStatus"); !strings.Contains(status, "Download cancelled") {
		t.Fatalf("cancelled status = %q", status)
	}
	failed := &voiceDownload{Model: "whisper-base", State: "error", Code: "download_failed", Detail: "network down"}
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: cache, Download: failed})
	a.pollVoices()
	if status := byNameValue(t, a, "modelStatus"); !strings.Contains(status, "Download failed") || !strings.Contains(status, "network down") {
		t.Fatalf("failed status = %q", status)
	}
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: &voiceCache{Model: "whisper-base", Cached: true, Bytes: 630, Path: "/cache/whisper-base", CheckedAt: 3}})
	a.pollVoices()
	if status := byNameValue(t, a, "modelStatus"); !strings.Contains(status, "Downloaded") || !strings.Contains(status, "630") {
		t.Fatalf("downloaded status = %q", status)
	}
}

func byNamePref(t *testing.T, a *app, name string) preference {
	t.Helper()
	for _, r := range a.preferences() {
		if r.name == name {
			return r
		}
	}
	t.Fatalf("preference %q missing", name)
	return preference{}
}

func byNameValue(t *testing.T, a *app, name string) string {
	t.Helper()
	return byNamePref(t, a, name).value
}

func TestVoiceSettingsKeyCaptureAndConflicts(t *testing.T) {
	voiceTestLang(t, "en")
	a, _, _ := newVoiceApp(t, "")
	openVoiceSettings(t, a)
	a.page.index = voiceRowIndex(t, a, "key")
	a.typeIn([]byte("\r"))
	if !a.page.capture {
		t.Fatal("Enter did not start voice key capture")
	}
	a.typeIn([]byte("\x1bk"))
	if a.page.capture || a.settings.voice.Key != "Alt+K" {
		t.Fatalf("voice key capture: capture=%v key=%q msg=%q", a.page.capture, a.settings.voice.Key, a.page.message)
	}
	s, issues := loadSettings(a.settingsFile)
	if len(issues) > 0 || s.voice.Key != "Alt+K" {
		t.Fatalf("saved voice key: %+v %v", s.voice, issues)
	}

	// A shortcut collision leaves capture open with an explanation.
	a.typeIn([]byte("\r"))
	a.typeIn([]byte("\x1bt"))
	if !a.page.capture || a.page.message == "" || a.settings.voice.Key != "Alt+K" {
		t.Fatalf("conflict capture: capture=%v msg=%q key=%q", a.page.capture, a.page.message, a.settings.voice.Key)
	}
	a.typeIn([]byte("\x1b"))
	if a.page.capture {
		t.Fatal("Esc did not leave capture")
	}
	// No modifier is rejected.
	a.typeIn([]byte("\r"))
	a.typeIn([]byte("\x1b[15~"))
	if !a.page.capture || a.page.message == "" || a.settings.voice.Key != "Alt+K" {
		t.Fatalf("F5 capture: capture=%v msg=%q", a.page.capture, a.page.message)
	}
	a.typeIn([]byte("\x1b"))

	// Shortcut rebinding cannot steal the voice key.
	a.typeIn([]byte("\t")) // shortcuts group
	if a.page.group != settingsShortcutGroup {
		t.Fatalf("shortcut group = %d", a.page.group)
	}
	a.page.index = 0 // addTab
	a.typeIn([]byte("\r"))
	a.typeIn([]byte("\x1bk"))
	if !a.page.capture || a.page.message == "" || a.keys.labels[addTab] == "Alt+K" {
		t.Fatalf("shortcut stole voice key: capture=%v msg=%q labels=%v", a.page.capture, a.page.message, a.keys.labels)
	}
	a.typeIn([]byte("\x1b"))
}

// --- settings: dictionary editor --------------------------------------------

func TestVoiceDictionaryEditorPersistsOrderedRules(t *testing.T) {
	voiceTestLang(t, "en")
	a, _, _ := newVoiceApp(t, "")
	if err := os.WriteFile(a.settingsFile, []byte("# keep\nvoice:\n  enabled: on\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.reloadSettings(fileStamp(a.settingsFile))
	openVoiceSettings(t, a)
	a.page.index = voiceRowIndex(t, a, "dictionary")
	a.typeIn([]byte("\r"))
	if a.page.dict == nil {
		t.Fatal("Enter did not open dictionary editor")
	}
	keys := func(s string) { a.typeIn([]byte(s)) }
	add := func(from, to string) {
		keys("n")
		keys(from)
		keys("\r")
		keys(to)
		keys("\r")
	}
	keys("n")
	if !a.page.dict.editing || a.page.dict.field != 0 {
		t.Fatal("n did not start a new rule")
	}
	keys("   ")
	keys("\r")
	if a.page.dict.field != 0 || a.page.dict.msg == "" {
		t.Fatal("empty source was accepted")
	}
	keys("\x1b")
	if a.page.dict.editing {
		t.Fatal("Esc did not cancel editing")
	}

	add("Git Hub", "GitHub")
	add("M C P", "MCP")
	d := a.page.dict
	if len(d.rows) != 2 || d.rows[0] != (voiceRule{"Git Hub", "GitHub"}) || d.rows[1] != (voiceRule{"M C P", "MCP"}) {
		t.Fatalf("dictionary rows = %#v", d.rows)
	}
	s, issues := loadSettings(a.settingsFile)
	if len(issues) > 0 || len(s.voice.Dictionary) != 2 || s.voice.Dictionary[0].From != "Git Hub" || s.voice.Dictionary[1].From != "M C P" {
		t.Fatalf("saved dictionary = %#v %v", s.voice.Dictionary, issues)
	}
	data, _ := os.ReadFile(a.settingsFile)
	if !strings.Contains(string(data), "# keep") {
		t.Fatalf("comment lost:\n%s", data)
	}

	// Duplicate source (case-insensitive) updates the existing rule in place.
	add("git hub", "gh")
	d = a.page.dict
	if len(d.rows) != 2 || d.rows[0] != (voiceRule{"git hub", "gh"}) || d.rows[1].From != "M C P" {
		t.Fatalf("deduplicated rows = %#v", d.rows)
	}

	// Edit the selected rule. Ctrl+U clears the source field.
	d.index = 0
	keys("\r")
	if !d.editing || d.field != 0 || d.input != "git hub" {
		t.Fatalf("edit start = %+v", d)
	}
	keys("\x15")
	keys("OMP 塔布斯")
	keys("\r")
	if d.field != 1 || d.input != "gh" {
		t.Fatalf("edit replacement = %+v", d)
	}
	keys("\x7f")
	keys("\x7f")
	keys("omp-tabs")
	keys("\r")
	d = a.page.dict
	if len(d.rows) != 2 || d.rows[0] != (voiceRule{"OMP 塔布斯", "omp-tabs"}) || d.rows[1].From != "M C P" {
		t.Fatalf("edited rows = %#v", d.rows)
	}
	s, _ = loadSettings(a.settingsFile)
	if len(s.voice.Dictionary) != 2 || s.voice.Dictionary[0] != (voiceRule{"OMP 塔布斯", "omp-tabs"}) {
		t.Fatalf("edited file = %#v", s.voice.Dictionary)
	}

	// Delete rows and clear the mapping when empty.
	d.index = 1
	keys("\x1b[3~")
	if len(d.rows) != 1 || d.rows[0].From != "OMP 塔布斯" {
		t.Fatalf("after delete = %#v", d.rows)
	}
	keys("\x1b[3~")
	if len(d.rows) != 0 {
		t.Fatalf("after second delete = %#v", d.rows)
	}
	s, issues = loadSettings(a.settingsFile)
	if len(issues) > 0 || len(s.voice.Dictionary) != 0 {
		t.Fatalf("cleared mapping = %#v %v", s.voice.Dictionary, issues)
	}
	data, _ = os.ReadFile(a.settingsFile)
	if strings.Contains(string(data), "dictionary:") {
		t.Fatalf("empty dictionary key was kept:\n%s", data)
	}

	// Esc leaves the editor without closing settings.
	keys("\x1b")
	if a.page.dict != nil || a.page == nil || a.page.group != settingsVoiceGroup {
		t.Fatalf("Esc editor state: dict=%v page=%+v", a.page.dict != nil, a.page)
	}
}

// --- settings: microphone test ----------------------------------------------

func TestVoiceMicrophoneTestOverlay(t *testing.T) {
	voiceTestLang(t, "en")
	a, tab, dir := newVoiceApp(t, "  model: whisper-base\n")
	openVoiceSettings(t, a)
	clearVoiceCommands(t, dir)
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: &voiceCache{Model: "whisper-base", Cached: true, Bytes: 100, Path: "/cache", CheckedAt: 1}})
	a.pollVoices()
	startByTest := func() string {
		a.page.index = voiceRowIndex(t, a, "micTest")
		a.typeIn([]byte("\r"))
		if a.page.testID == "" {
			t.Fatalf("mic test did not start: %q", a.page.message)
		}
		return a.page.testID
	}

	id := startByTest()
	cmd := lastVoiceCommand(t, dir)
	if cmd["op"] != "start" || cmd["kind"] != "test" || cmd["target"] != "test" || cmd["id"] != id || cmd["model"] != "whisper-base" {
		t.Fatalf("mic test start command = %+v", cmd)
	}
	plain := ansi.Strip(strings.Join(a.settingsRows(), "\n"))
	if !strings.Contains(plain, "Starting microphone test") || !strings.Contains(plain, "never edits a draft") {
		t.Fatalf("starting overlay:\n%s", plain)
	}
	rec := voiceCaptureFor(id, "test", "recording")
	rec.Kind, rec.Confirmed, rec.Pending, rec.ElapsedMs = "test", "GitHub", " MCP", 1200
	rec.Levels = []float64{0.9, 0.8, 0.7, 0.6, 0.5, 0.4, 0.3, 0.2, 0.1, 0, 0.5, 1}
	writeVoiceSnap(t, tab, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	plain = ansi.Strip(strings.Join(a.settingsRows(), "\n"))
	for _, want := range []string{"Listening", "00:01", "GitHub MCP", "Enter finish early"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("recording test overlay missing %q:\n%s", want, plain)
		}
	}
	clearVoiceCommands(t, dir)
	a.typeIn([]byte("\r"))
	if cmd := lastVoiceCommand(t, dir); cmd["op"] != "stop" || cmd["id"] != id {
		t.Fatalf("early stop command = %+v", cmd)
	}
	done := voiceCaptureFor(id, "test", "done")
	done.Kind, done.FinalText, done.RawText, done.Confirmed = "test", "GitHub 测试", "Git Hub 测试", "GitHub 测试"
	writeVoiceSnap(t, tab, voiceSnapshot{Capture: &done})
	a.pollVoices()
	plain = ansi.Strip(strings.Join(a.settingsRows(), "\n"))
	for _, want := range []string{"Test complete", "GitHub 测试", "Git Hub 测试", "Raw recognition", "never inserted", "never inserted or sent"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("done test overlay missing %q:\n%s", want, plain)
		}
	}
	clearVoiceCommands(t, dir)
	a.typeIn([]byte("\r"))
	if a.page.testID != "" {
		t.Fatal("Enter did not close the done test overlay")
	}
	cmds := voiceCommands(t, dir)
	if len(cmds) != 2 || cmds[0]["op"] != "cancel" || cmds[1]["op"] != "dismiss" {
		t.Fatalf("test close commands = %+v", cmds)
	}
	if len(a.preferences()) == 0 || !strings.Contains(ansi.Strip(strings.Join(a.settingsRows(), "\n")), "Microphone test") {
		t.Fatal("did not return to voice preferences")
	}

	// Esc cancels an active test and returns without closing Settings.
	clearVoiceCommands(t, dir)
	id = startByTest()
	rec = voiceCaptureFor(id, "test", "recording")
	rec.Kind = "test"
	writeVoiceSnap(t, tab, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	a.typeIn([]byte("\x1b"))
	if a.page == nil || a.page.testID != "" || a.page.group != settingsVoiceGroup {
		t.Fatalf("Esc test overlay: %+v", a.page)
	}
	cmds = voiceCommands(t, dir)
	if len(cmds) != 3 || cmds[1]["op"] != "cancel" || cmds[2]["op"] != "dismiss" {
		t.Fatalf("Esc test commands = %+v", cmds)
	}

	// Closing Settings also cancels a running test.
	clearVoiceCommands(t, dir)
	id = startByTest()
	rec = voiceCaptureFor(id, "test", "recording")
	rec.Kind = "test"
	writeVoiceSnap(t, tab, voiceSnapshot{Capture: &rec})
	a.pollVoices()
	a.closeSettings()
	if a.page != nil {
		t.Fatal("settings did not close")
	}
	cmds = voiceCommands(t, dir)
	if len(cmds) != 3 || cmds[1]["op"] != "cancel" || cmds[2]["op"] != "dismiss" {
		t.Fatalf("close settings test commands = %+v", cmds)
	}

	// A known-missing model blocks the test without issuing a command.
	a.toggleSettings()
	a.page.group = settingsVoiceGroup
	clearVoiceCommands(t, dir)
	writeVoiceSnap(t, tab, voiceSnapshot{Cache: &voiceCache{Model: "whisper-base", Cached: false, CheckedAt: 2}})
	a.pollVoices()
	a.page.index = voiceRowIndex(t, a, "micTest")
	a.typeIn([]byte("\r"))
	if a.page.testID != "" || a.page.message == "" || len(voiceCommands(t, dir)) != 0 {
		t.Fatalf("missing-model test: id=%q msg=%q cmds=%v", a.page.testID, a.page.message, voiceCommands(t, dir))
	}
}
