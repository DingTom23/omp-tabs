package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
)

func imeApp(t *testing.T, mode string, paste, records bool) (*app, *tab) {
	t.Helper()
	vt := cvt.NewEmulator(48, 10)
	t.Cleanup(func() { _ = vt.Close() })
	modes := map[int]bool{2004: paste}
	if records {
		modes[9001] = true
	}
	pane := &tab{vt: vt, modes: modes, out: make(chan []byte, 128), done: make(chan struct{})}
	s, issues := parseSettings(nil)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	s.imeEnter = mode
	a := &app{active: pane, tabs: []*tab{pane}, w: 48, h: 10, total: 48, settings: s, keys: s.keys}
	return a, pane
}

func imeParser(a *app, mode string, records bool, now func() time.Time) *parser {
	return &parser{keys: a.keys, records: records, imeEnter: mode, now: now}
}

func imeDrain(tab *tab) []string {
	var got []string
	for {
		select {
		case b := <-tab.out:
			got = append(got, string(b))
		default:
			return got
		}
	}
}

func imeJoin(tab *tab) string { return strings.Join(imeDrain(tab), "") }

func TestIMEEnterSettings(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	s, issues := parseSettings(nil)
	if len(issues) > 0 || s.imeEnter != "smart" {
		t.Fatalf("default imeEnter = %q issues=%v", s.imeEnter, issues)
	}
	for _, tc := range []struct {
		yml, want string
	}{
		{"keys:\n  imeEnter: off\n", "off"},
		{"keys:\n  imeEnter: smart\n", "smart"},
		{"keys:\n  imeEnter: strict\n", "strict"},
		{"keys:\n  imeEnter: ''\n", "smart"},
	} {
		s, issues := parseSettings([]byte(tc.yml))
		if len(issues) > 0 || s.imeEnter != tc.want {
			t.Fatalf("%q => %q issues=%v", tc.yml, s.imeEnter, issues)
		}
	}
	for _, yml := range []string{"keys:\n  imeEnter: maybe\n", "keys:\n  imeEnter: [smart]\n"} {
		s, issues := parseSettings([]byte(yml))
		if len(issues) != 1 || !strings.Contains(issues[0].Error(), "imeEnter") || s.imeEnter != "smart" {
			t.Fatalf("invalid %q => %q issues=%v", yml, s.imeEnter, issues)
		}
	}

	a := foldViewport(t, 80)
	a.total, a.h = 80, 20
	a.settingsFile = filepath.Join(t.TempDir(), "agent", "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.keys = a.settings.keys
	a.toggleSettings()
	if a.page == nil {
		t.Fatal("settings did not open")
	}
	a.page.group = settingsShortcutGroup
	rows := a.preferences()
	index := -1
	var row preference
	for i, r := range rows {
		if r.name == "imeEnter" {
			index, row = i, r
			break
		}
	}
	if index < 0 {
		t.Fatal("settings has no imeEnter row")
	}
	if row.section != "keys" || row.label != "输入法回车保护" || row.value != "smart" || row.display() != "智能" {
		t.Fatalf("imeEnter row = %+v display=%q", row, row.display())
	}
	a.page.index = index
	a.typeIn([]byte("\x1b[C"))
	if a.settings.imeEnter != "strict" || rowDisplay(t, a, "imeEnter") != "严格" {
		t.Fatalf("right did not select strict: %q display=%q", a.settings.imeEnter, rowDisplay(t, a, "imeEnter"))
	}
	data, err := os.ReadFile(a.settingsFile)
	if err != nil || !strings.Contains(string(data), "imeEnter: strict") {
		t.Fatalf("persisted %q err=%v", data, err)
	}
	a.typeIn([]byte("\x1b[D"))
	a.typeIn([]byte("\x1b[D"))
	if a.settings.imeEnter != "off" || rowDisplay(t, a, "imeEnter") != "关闭" {
		t.Fatalf("left did not select off: %q", a.settings.imeEnter)
	}
	a.typeIn([]byte("\x7f"))
	if a.settings.imeEnter != "smart" {
		t.Fatalf("reset did not restore smart: %q", a.settings.imeEnter)
	}
	if err := os.WriteFile(a.settingsFile, []byte("keys:\n  imeEnter: off\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a.pollSettings(a.settingsCheck.Add(time.Second))
	if a.settings.imeEnter != "off" {
		t.Fatalf("hot reload = %q", a.settings.imeEnter)
	}
}

func rowDisplay(t *testing.T, a *app, name string) string {
	t.Helper()
	for _, r := range a.preferences() {
		if r.name == name {
			return r.display()
		}
	}
	t.Fatalf("preference %q missing", name)
	return ""
}

func TestIMEEnterSmartAndStrictRecords(t *testing.T) {
	t.Run("smart relayed text lines", func(t *testing.T) {
		app, tab := imeApp(t, "smart", true, false)
		k := imeParser(app, "smart", true, nil)
		k.feed(app, []byte(relayedText("第一段\r第二段\r\n第三段\r最后")))
		got := imeJoin(tab)
		want := pasteStart + "第一段\r第二段\r第三段\r最后" + pasteEnd
		if got != want || strings.Contains(got, "\n") {
			t.Fatalf("smart relayed paste = %q, want %q", got, want)
		}
	})
	t.Run("smart multiple relayed segments then physical enter", func(t *testing.T) {
		for _, tc := range []struct {
			paste bool
			want  []string
		}{
			{true, []string{pasteStart + "第一段\r" + pasteEnd, pasteStart + "第二段\r" + pasteEnd, "最后", "\r"}},
			{false, []string{"第一段 ", "第二段 ", "最后", "\r"}},
		} {
			app, tab := imeApp(t, "smart", tc.paste, false)
			k := imeParser(app, "smart", true, nil)
			k.feed(app, []byte(relayedText("第一段\r")))
			k.feed(app, []byte(relayedText("第二段\r\n")))
			k.feed(app, []byte(relayedText("最后")))
			if mid := imeDrain(tab); len(mid) != 3 || mid[0] != tc.want[0] || mid[1] != tc.want[1] || mid[2] != tc.want[2] {
				t.Fatalf("paste=%v segments = %q want %q", tc.paste, mid, tc.want[:3])
			}
			k.feed(app, []byte(pressed(13, 13, 0)))
			if got := imeDrain(tab); len(got) != 1 || got[0] != "\r" {
				t.Fatalf("paste=%v physical enter = %q", tc.paste, got)
			}
		}
	})
	t.Run("smart relayed CRLF split across feeds", func(t *testing.T) {
		app, tab := imeApp(t, "smart", true, true)
		k := imeParser(app, "smart", true, nil)
		k.feed(app, []byte(relayedText("第一段\r")))
		k.feed(app, []byte(relayedText("\n第二段")))
		got := imeJoin(tab)
		want := pasteStart + "第一段\r" + pasteEnd + "第二段"
		if got != want || strings.Count(got, "\r") != 1 || strings.Count(got, "\n") != 0 {
			t.Fatalf("split CRLF = %q want %q", got, want)
		}
		app2, tab2 := imeApp(t, "smart", false, true)
		k2 := imeParser(app2, "smart", true, nil)
		k2.feed(app2, []byte(relayedText("a\r")))
		k2.feed(app2, []byte(relayedText("\n")))
		if got := imeJoin(tab2); got != "a " {
			t.Fatalf("split CRLF non-paste = %q", got)
		}
	})
	t.Run("physical enter record passes in smart and strict", func(t *testing.T) {
		for _, mode := range []string{"smart", "strict"} {
			app, tab := imeApp(t, mode, true, true)
			k := imeParser(app, mode, true, nil)
			k.feed(app, []byte(pressed(13, 13, 0)))
			got := imeDrain(tab)
			want := []string{
				keyRecord{13, 1, 13, 1, 0, 1}.String(),
				keyRecord{13, 1, 13, 0, 0, 1}.String(),
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("%s physical enter = %q want %q", mode, got, want)
			}
		}
	})
	t.Run("strict same feed relayed text then physical enter", func(t *testing.T) {
		for _, text := range []string{"中文", "hello"} {
			app, tab := imeApp(t, "strict", false, true)
			now := time.Unix(0, 0)
			k := imeParser(app, "strict", true, func() time.Time { return now })
			k.feed(app, []byte(relayedText(text)+pressed(13, 13, 0)))
			got := imeDrain(tab)
			if len(got) != 2 || got[0] != text || got[1] != " " {
				t.Fatalf("strict same feed %q = %q", text, got)
			}
			// The next Enter is a real submit, not another text newline.
			k.feed(app, []byte(pressed(13, 13, 0)))
			got = imeDrain(tab)
			want := []string{
				keyRecord{13, 1, 13, 1, 0, 1}.String(),
				keyRecord{13, 1, 13, 0, 0, 1}.String(),
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("strict second enter = %q want %q", got, want)
			}
		}
	})
	t.Run("strict functional key breaks same feed relay", func(t *testing.T) {
		app, tab := imeApp(t, "strict", false, true)
		k := imeParser(app, "strict", true, nil)
		k.feed(app, []byte(relayedText("中文")+pressed(8, 8, 0)+pressed(13, 13, 0)))
		got := imeDrain(tab)
		backDown := keyRecord{8, 1, 8, 1, 0, 1}.String()
		backUp := keyRecord{8, 1, 8, 0, 0, 1}.String()
		down := keyRecord{13, 1, 13, 1, 0, 1}.String()
		up := keyRecord{13, 1, 13, 0, 0, 1}.String()
		want := []string{"中文", backDown, backUp, down, up}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("strict with backspace = %q want %q", got, want)
		}
	})
	t.Run("strict time window records", func(t *testing.T) {
		now := time.Unix(100, 0)
		app, tab := imeApp(t, "strict", false, true)
		k := imeParser(app, "strict", true, func() time.Time { return now })
		k.feed(app, []byte(relayedText("中文")))
		imeDrain(tab)
		now = now.Add(79 * time.Millisecond)
		k.feed(app, []byte(pressed(13, 13, 0)))
		if got := imeDrain(tab); len(got) != 1 || got[0] != " " {
			t.Fatalf("strict 79ms enter = %q", got)
		}

		now2 := time.Unix(100, 0)
		app2, tab2 := imeApp(t, "strict", false, true)
		k2 := imeParser(app2, "strict", true, func() time.Time { return now2 })
		k2.imeWindow = 50 * time.Millisecond
		k2.feed(app2, []byte(relayedText("中文")))
		imeDrain(tab2)
		now2 = now2.Add(49 * time.Millisecond)
		k2.feed(app2, []byte(pressed(13, 13, 0)))
		if got := imeDrain(tab2); len(got) != 1 || got[0] != " " {
			t.Fatalf("strict 49/50ms enter = %q", got)
		}

		now3 := time.Unix(100, 0)
		app3, tab3 := imeApp(t, "strict", false, true)
		k3 := imeParser(app3, "strict", true, func() time.Time { return now3 })
		k3.feed(app3, []byte(relayedText("中文")))
		imeDrain(tab3)
		now3 = now3.Add(81 * time.Millisecond)
		k3.feed(app3, []byte(pressed(13, 13, 0)))
		got := imeDrain(tab3)
		want := []string{
			keyRecord{13, 1, 13, 1, 0, 1}.String(),
			keyRecord{13, 1, 13, 0, 0, 1}.String(),
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("strict 81ms enter = %q want %q", got, want)
		}
	})
	t.Run("strict does not intercept ascii physical typing", func(t *testing.T) {
		var r recorder
		now := time.Unix(100, 0)
		k := &parser{records: true, imeEnter: "strict", now: func() time.Time { return now }}
		k.feed(&r, []byte(pressed('A', 'a', 0)+pressed(13, 13, 0)))
		if !reflect.DeepEqual(r.chunks, []string{"a", "\r"}) || !reflect.DeepEqual(r.streams, []bool{false, false}) {
			t.Fatalf("ascii physical = chunks %q streams %v", r.chunks, r.streams)
		}
		if r.records[1] == "" {
			t.Fatal("ascii physical enter lost its record")
		}
		// Physical ASCII after relayed Chinese breaks the non-ASCII burst.
		var r2 recorder
		k2 := &parser{records: true, imeEnter: "strict", now: func() time.Time { return now }}
		k2.feed(&r2, []byte(relayedText("中文")+pressed('B', 'b', 0)+pressed(13, 13, 0)))
		if len(r2.chunks) < 2 || r2.chunks[len(r2.chunks)-1] != "\r" || r2.streams[len(r2.streams)-1] || r2.records[len(r2.records)-1] == "" {
			t.Fatalf("relayed then ascii = chunks %q streams %v records %q", r2.chunks, r2.streams, r2.records)
		}
	})
}

func TestIMEEnterSmartAndStrictVT(t *testing.T) {
	t.Run("smart block with text and CR", func(t *testing.T) {
		for _, tc := range []struct {
			paste bool
			in    string
			want  string
		}{
			{false, "第一行\r第二行", "第一行 第二行"},
			{true, "第一段\r\n第二段\r", pasteStart + "第一段\r第二段\r" + pasteEnd},
		} {
			app, tab := imeApp(t, "smart", tc.paste, false)
			k := imeParser(app, "smart", false, nil)
			k.feed(app, []byte(tc.in))
			if got := imeJoin(tab); got != tc.want {
				t.Fatalf("paste=%v smart VT %q = %q want %q", tc.paste, tc.in, got, tc.want)
			}
		}
	})
	t.Run("smart raw single ASCII line with CR submits", func(t *testing.T) {
		for _, paste := range []bool{false, true} {
			app, tab := imeApp(t, "smart", paste, false)
			k := imeParser(app, "smart", false, nil)
			k.feed(app, []byte("alpha-request\r"))
			if got := imeJoin(tab); got != "alpha-request\r" {
				t.Fatalf("paste=%v smart VT ASCII line = %q, want direct submit", paste, got)
			}
		}
		var r recorder
		k := &parser{records: false, imeEnter: "smart"}
		k.feed(&r, []byte("status\r"))
		if !reflect.DeepEqual(r.chunks, []string{"status\r"}) || !reflect.DeepEqual(r.streams, []bool{false}) {
			t.Fatalf("raw ASCII line classification = chunks %q streams %v", r.chunks, r.streams)
		}
	})
	t.Run("smart raw multiline ASCII stays text", func(t *testing.T) {
		app, tab := imeApp(t, "smart", true, false)
		k := imeParser(app, "smart", false, nil)
		k.feed(app, []byte("line-one\rline-two\r"))
		got := imeJoin(tab)
		want := pasteStart + "line-one\rline-two\r" + pasteEnd
		if got != want {
			t.Fatalf("smart VT multiline ASCII = %q want %q", got, want)
		}
	})
	t.Run("smart pure CR stays direct", func(t *testing.T) {
		app, tab := imeApp(t, "smart", true, false)
		k := imeParser(app, "smart", false, nil)
		k.feed(app, []byte("\r"))
		if got := imeJoin(tab); got != "\r" {
			t.Fatalf("pure CR smart = %q", got)
		}
		// A separate block after text is still a physical Enter in smart.
		k.feed(app, []byte("中文"))
		if got := imeJoin(tab); got != "中文" {
			t.Fatalf("smart text = %q", got)
		}
		k.feed(app, []byte("\r"))
		if got := imeJoin(tab); got != "\r" {
			t.Fatalf("smart separate CR = %q", got)
		}
	})
	t.Run("smart paste block keeps trailing submit", func(t *testing.T) {
		app, tab := imeApp(t, "smart", false, false)
		k := imeParser(app, "smart", false, nil)
		k.feed(app, []byte("\x1b[200~第一行\r\r第二行\x1b[201~\r"))
		got := imeDrain(tab)
		if joined := strings.Join(got, ""); joined != "第一行\r\r第二行\r" {
			t.Fatalf("paste + trailing submit = %q", joined)
		}
		if len(got) == 0 || got[len(got)-1] != "\r" {
			t.Fatalf("trailing Enter was not sent as a separate submit: %q", got)
		}
	})
	t.Run("strict non-ASCII window in VT", func(t *testing.T) {
		now := time.Unix(200, 0)
		app, tab := imeApp(t, "strict", false, false)
		k := imeParser(app, "strict", false, func() time.Time { return now })
		k.feed(app, []byte("中文"))
		if got := imeDrain(tab); len(got) != 1 || got[0] != "中文" {
			t.Fatalf("strict VT text = %q", got)
		}
		now = now.Add(79 * time.Millisecond)
		k.feed(app, []byte("\r"))
		if got := imeDrain(tab); len(got) != 1 || got[0] != " " {
			t.Fatalf("strict VT 79ms CR = %q", got)
		}
		k.feed(app, []byte("\r"))
		if got := imeDrain(tab); len(got) != 1 || got[0] != "\r" {
			t.Fatalf("strict VT second CR = %q", got)
		}

		now2 := time.Unix(200, 0)
		app2, tab2 := imeApp(t, "strict", false, false)
		k2 := imeParser(app2, "strict", false, func() time.Time { return now2 })
		k2.feed(app2, []byte("中文"))
		if got := imeDrain(tab2); len(got) != 1 || got[0] != "中文" {
			t.Fatalf("strict VT text = %q", got)
		}
		now2 = now2.Add(81 * time.Millisecond)
		k2.feed(app2, []byte("\r"))
		if got := imeDrain(tab2); len(got) != 1 || got[0] != "\r" {
			t.Fatalf("strict VT 81ms CR = %q", got)
		}
	})
}

func TestIMEEnterBoundaryAndDelivery(t *testing.T) {
	t.Run("marker only on parser text stream", func(t *testing.T) {
		var r recorder
		k := &parser{records: true, imeEnter: "smart"}
		k.feed(&r, []byte(relayedText("a\rb")))
		k.feed(&r, []byte(pressed('X', 'x', 0)))
		if !reflect.DeepEqual(r.chunks, []string{"a\rb", "x"}) || !reflect.DeepEqual(r.streams, []bool{true, false}) {
			t.Fatalf("markers = chunks %q streams %v", r.chunks, r.streams)
		}
		var rs recorder
		ks := &parser{records: true, imeEnter: "smart"}
		ks.feed(&rs, []byte(relayedText("中文")+pressed(13, 13, 0)))
		if !reflect.DeepEqual(rs.chunks, []string{"中文", "\r"}) || !reflect.DeepEqual(rs.streams, []bool{true, false}) {
			t.Fatalf("smart physical enter markers = chunks %q streams %v", rs.chunks, rs.streams)
		}
		var rst recorder
		kst := &parser{records: true, imeEnter: "strict"}
		kst.feed(&rst, []byte(relayedText("中文")+pressed(13, 13, 0)))
		if !reflect.DeepEqual(rst.chunks, []string{"中文", "\r"}) || !reflect.DeepEqual(rst.streams, []bool{true, true}) {
			t.Fatalf("strict physical enter markers = chunks %q streams %v", rst.chunks, rst.streams)
		}
	})
	t.Run("paste content is sanitized", func(t *testing.T) {
		app, tab := imeApp(t, "smart", true, false)
		app.deliver(tab, press{seq: []byte("a\x1b[201~b\r\nc"), textStream: true})
		got := imeJoin(tab)
		want := pasteStart + "a[201~b\rc" + pasteEnd
		if got != want || strings.Count(got, pasteEnd) != 1 || strings.Count(got, "\n") != 0 {
			t.Fatalf("sanitized paste = %q want %q", got, want)
		}
	})
	t.Run("typeIn is not converted", func(t *testing.T) {
		app, tab := imeApp(t, "smart", true, true)
		app.typeIn([]byte("a\rb"))
		if got := imeJoin(tab); got != "a\rb" {
			t.Fatalf("typeIn = %q", got)
		}
	})
	t.Run("AltScreen stays conservative", func(t *testing.T) {
		app, tab := imeApp(t, "smart", true, false)
		tab.vt.WriteString("\x1b[?1049h")
		k := imeParser(app, "smart", true, nil)
		k.feed(app, []byte(relayedText("中文\r")))
		if got := imeJoin(tab); got != "中文\r" {
			t.Fatalf("AltScreen = %q", got)
		}
	})
}

func TestIMEEnterLocalUIUnchanged(t *testing.T) {
	modes := []string{"off", "smart", "strict"}
	variants := []struct {
		name  string
		input string
	}{
		{"relayed", "relayed"},
		{"physical", "physical"},
	}
	for _, ui := range []string{"rename", "switcher", "find", "menu", "settings"} {
		for _, variant := range variants {
			t.Run(ui+"/"+variant.name, func(t *testing.T) {
				snapshots := map[string]string{}
				for _, mode := range modes {
					a := livePane(t, 80, 20, "needle\r\nneedle\r\n")
					findSetup(t, a)
					s, issues := parseSettings([]byte("keys:\n  imeEnter: " + mode + "\n"))
					if len(issues) > 0 {
						t.Fatal(issues)
					}
					a.settings, a.keys = s, s.keys
					a.settingsFile = filepath.Join(t.TempDir(), "omp-tabs.yml")
					var input string
					if ui == "rename" {
						if !a.startRename(a.active) {
							t.Fatal("startRename")
						}
						if variant.name == "relayed" {
							input = relayedText("名字\r")
						} else {
							input = relayedText("名字") + pressed(13, 13, 0)
						}
					} else if ui == "switcher" {
						a.active.name = "Alpha"
						a.openSwitcher()
						if a.switcher == nil {
							t.Fatal("openSwitcher")
						}
						if variant.name == "relayed" {
							input = relayedText("Alpha\r")
						} else {
							input = relayedText("Alpha") + pressed(13, 13, 0)
						}
					} else if ui == "find" {
						a.openFind()
						if a.find == nil {
							t.Fatal("openFind")
						}
						if variant.name == "relayed" {
							input = relayedText("needle\r")
						} else {
							input = relayedText("needle") + pressed(13, 13, 0)
						}
					} else if ui == "menu" {
						a.openTabMenu(0, 2)
						if a.menu == nil {
							t.Fatal("openTabMenu")
						}
						if variant.name == "relayed" {
							input = relayedText("\r")
						} else {
							input = relayedText("中文") + pressed(13, 13, 0)
						}
					} else {
						a.toggleSettings()
						if a.page == nil {
							t.Fatal("toggleSettings")
						}
						if variant.name == "relayed" {
							input = relayedText("中文\r")
						} else {
							input = relayedText("中文") + pressed(13, 13, 0)
						}
					}
					k := imeParser(a, mode, true, nil)
					k.feed(a, []byte(input))
					var snap string
					switch ui {
					case "rename":
						snap = fmt.Sprintf("renameNil=%v name=%q", a.rename == nil, a.active.customName)
					case "switcher":
						q := ""
						if a.switcher != nil {
							q = a.switcher.query
						}
						snap = fmt.Sprintf("switcherNil=%v query=%q", a.switcher == nil, q)
					case "find":
						if a.find == nil {
							snap = "findNil=true"
						} else {
							snap = fmt.Sprintf("findNil=false query=%q current=%d matches=%d", a.find.query, a.find.current, len(a.find.matches))
						}
					case "menu":
						snap = fmt.Sprintf("menuNil=%v rename=%v", a.menu == nil, a.rename != nil)
					case "settings":
						snap = fmt.Sprintf("pageOpen=%v wheel=%d", a.page != nil, a.settings.scrolling.lines())
					}
					out := imeDrain(a.active)
					if len(out) != 0 {
						snap += fmt.Sprintf(" out=%q", out)
					}
					snapshots[mode] = snap
				}
				if snapshots["smart"] != snapshots["off"] || snapshots["strict"] != snapshots["off"] {
					t.Fatalf("local UI differs: off=%s smart=%s strict=%s", snapshots["off"], snapshots["smart"], snapshots["strict"])
				}
			})
		}
	}
}
