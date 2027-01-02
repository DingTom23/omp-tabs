package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The .look payload is a complete snapshot of every setting the extension
// renders. Empty values are meaningful: they reset the extension to its
// default instead of leaving the previous value in place.
func TestLookSerializesCompleteSnapshotAndClears(t *testing.T) {
	defaults, issues := parseSettings(nil)
	if len(issues) != 0 {
		t.Fatalf("default settings rejected: %v", issues)
	}
	def := lookMap(t, defaults.look())
	for _, key := range []string{
		"motion", "liveGroup", "outputPreview", "highlightFailures", "detailRows",
		"detailStyle", "detailLineNumbers", "accentOverride", "statusEffort",
		"chimeAfter", "nativeHint", "queueDelivery", "triggers",
	} {
		if _, ok := def[key]; !ok {
			t.Fatalf("default look missing %q: %s", key, defaults.look())
		}
	}
	for _, key := range []string{"tabBarHeight", "tabWidth", "tabWrap", "themeSync", "ompTheme"} {
		if _, ok := def[key]; ok {
			t.Fatalf("default look leaked %q: %s", key, defaults.look())
		}
	}
	if def["accentOverride"] != "" || def["statusEffort"] != "" {
		t.Fatalf("default look did not emit empty clear values: %s", defaults.look())
	}
	if def["queueDelivery"] != "default" || def["chimeAfter"] != float64(5) {
		t.Fatalf("default look queue/chime = %v/%v", def["queueDelivery"], def["chimeAfter"])
	}

	changed, issues := parseSettings([]byte(`appearance:
  motion: full
  liveGroup: collapsed
  outputPreview: 5
  highlightFailures: off
  detailRows: 7
  detailStyle: minimal
  detailLineNumbers: off
  accentOverride: "#5ce1e6"
  statusEffort: right 2
queue:
  delivery: all
sound:
  after: 12
triggers:
  hookBack: off
  newCommit: on
  schedule: on
  scheduleMinutes: 120
  tabCompleted: on
keys:
  globalDetails: Alt+G
`))
	if len(issues) != 0 {
		t.Fatalf("changed settings rejected: %v", issues)
	}
	got := lookMap(t, changed.look())
	want := map[string]any{
		"motion":            "full",
		"liveGroup":         "collapsed",
		"outputPreview":     float64(5),
		"highlightFailures": false,
		"detailRows":        float64(7),
		"detailStyle":       "minimal",
		"detailLineNumbers": false,
		"accentOverride":    "#5ce1e6",
		"statusEffort":      "right 2",
		"chimeAfter":        float64(12),
		"nativeHint":        "Alt+G",
		"queueDelivery":     "all",
		"triggers": map[string]any{
			"hookBack":        false,
			"newCommit":       true,
			"schedule":        true,
			"scheduleMinutes": float64(120),
			"tabCompleted":    true,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("changed look = %#v\nwant %#v", got, want)
	}

	// Explicitly clearing the two previously omitted values, plus every other
	// field, produces the same payload as the defaults.
	cleared, issues := parseSettings([]byte(`appearance:
  accentOverride: none
  statusEffort: ""
queue:
  delivery: default
sound:
  after: 5
triggers:
  hookBack: on
  newCommit: off
  schedule: off
  scheduleMinutes: 60
  tabCompleted: off
`))
	if len(issues) != 0 {
		t.Fatalf("cleared settings rejected: %v", issues)
	}
	if got := lookMap(t, cleared.look()); !reflect.DeepEqual(got, def) {
		t.Fatalf("cleared look = %#v\nwant defaults %#v\nraw: %s", got, def, cleared.look())
	}
}

func TestSameLookCoversEveryLookField(t *testing.T) {
	defaults, _ := parseSettings(nil)
	cases := []struct {
		name string
		yaml string
	}{
		{"motion", "appearance:\n  motion: full\n"},
		{"liveGroup", "appearance:\n  liveGroup: collapsed\n"},
		{"outputPreview", "appearance:\n  outputPreview: 5\n"},
		{"highlightFailures", "appearance:\n  highlightFailures: off\n"},
		{"detailRows", "appearance:\n  detailRows: 7\n"},
		{"detailStyle", "appearance:\n  detailStyle: minimal\n"},
		{"detailLineNumbers", "appearance:\n  detailLineNumbers: off\n"},
		{"accentOverride", "appearance:\n  accentOverride: \"#5ce1e6\"\n"},
		{"statusEffort", "appearance:\n  statusEffort: right 2\n"},
		{"chimeAfter", "sound:\n  after: 8\n"},
		{"queueDelivery", "queue:\n  delivery: all\n"},
		{"triggers.hookBack", "triggers:\n  hookBack: off\n"},
		{"triggers.newCommit", "triggers:\n  newCommit: on\n"},
		{"triggers.schedule", "triggers:\n  schedule: on\n"},
		{"triggers.scheduleMinutes", "triggers:\n  scheduleMinutes: 120\n"},
		{"triggers.tabCompleted", "triggers:\n  tabCompleted: on\n"},
		{"nativeHint", "keys:\n  globalDetails: Alt+G\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changed, issues := parseSettings([]byte(tc.yaml))
			if len(issues) != 0 {
				t.Fatalf("parse: %v", issues)
			}
			if defaults.sameLook(changed) {
				t.Fatal("sameLook ignored a look field change")
			}
			if bytes.Equal(defaults.look(), changed.look()) {
				t.Fatalf("look JSON did not change:\n%s", changed.look())
			}
		})
	}

	// Launcher-only preferences stay out of .look and do not trigger a broadcast.
	launcherOnly, issues := parseSettings([]byte("appearance:\n  tabBarHeight: 3\n  tabWidth: wide\n  tabWrap: off\n  themeSync: classic\n"))
	if len(issues) != 0 {
		t.Fatalf("launcher-only parse: %v", issues)
	}
	if !defaults.sameLook(launcherOnly) {
		t.Fatal("sameLook reacted to launcher-only preferences")
	}
}

func TestReloadSettingsBroadcastsClearedLook(t *testing.T) {
	dir := t.TempDir()
	settingsFile := filepath.Join(dir, "omp-tabs.yml")
	channel := filepath.Join(dir, "tab")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(settingsFile, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("appearance:\n  accentOverride: \"#5ce1e6\"\n  statusEffort: right 2\nqueue:\n  delivery: all\nsound:\n  after: 12\ntriggers:\n  newCommit: on\n  scheduleMinutes: 120\n")
	tabs := []*tab{{channel: channel}}
	a := &app{settingsFile: settingsFile, tabs: tabs, active: tabs[0], w: 80, h: 20, fullH: 21}
	initial, issues := loadSettings(settingsFile)
	if len(issues) != 0 {
		t.Fatalf("load settings: %v", issues)
	}
	a.settings, a.keys = initial, initial.keys
	if a.settings.appearance.AccentOverride != "#5ce1e6" || a.settings.appearance.StatusEffort != "right 2" {
		t.Fatalf("initial settings = %+v", a.settings.appearance)
	}

	// Deleting the overrides returns the launcher to its defaults and must
	// broadcast explicit empty values so the extension forgets the old ones.
	write("")
	a.reloadSettings(fileStamp(settingsFile))
	data, err := os.ReadFile(channel + ".look")
	if err != nil {
		t.Fatalf("read .look: %v", err)
	}
	got := lookMap(t, data)
	if got["accentOverride"] != "" || got["statusEffort"] != "" || got["queueDelivery"] != "default" || got["chimeAfter"] != float64(5) {
		t.Fatalf("cleared broadcast = %#v\nraw: %s", got, data)
	}
	if !strings.Contains(string(data), `"accentOverride":""`) || !strings.Contains(string(data), `"statusEffort":""`) {
		t.Fatalf(".look did not explicitly clear fields: %s", data)
	}
	triggers, ok := got["triggers"].(map[string]any)
	if !ok || triggers["newCommit"] != false || triggers["scheduleMinutes"] != float64(60) {
		t.Fatalf("cleared triggers = %#v", got["triggers"])
	}
}

func TestLookContractWithExtension(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun not found; the Go-to-TypeScript .look contract needs bun")
	}
	defaults, _ := parseSettings(nil)
	defAppearance := lookAppearance(t, defaults)

	changed, issues := parseSettings([]byte(`appearance:
  motion: full
  liveGroup: collapsed
  outputPreview: 5
  highlightFailures: off
  detailRows: 7
  detailStyle: minimal
  detailLineNumbers: off
  accentOverride: "#5ce1e6"
  statusEffort: right 2
queue:
  delivery: all
sound:
  after: 12
triggers:
  hookBack: off
  newCommit: on
  schedule: on
  scheduleMinutes: 120
  tabCompleted: on
keys:
  globalDetails: Alt+G
`))
	if len(issues) != 0 {
		t.Fatalf("changed settings: %v", issues)
	}
	alternate, issues := parseSettings([]byte(`appearance:
  motion: off
  liveGroup: auto
  outputPreview: 0
  highlightFailures: true
  detailRows: auto
  detailStyle: surface
  detailLineNumbers: true
  accentOverride: "#123456"
  statusEffort: left 1
queue:
  delivery: one-at-a-time
sound:
  after: 0
triggers:
  hookBack: on
  newCommit: false
  schedule: true
  scheduleMinutes: 240
  tabCompleted: true
`))
	if len(issues) != 0 {
		t.Fatalf("alternate settings: %v", issues)
	}

	type step struct {
		name          string
		payload       map[string]any
		appearance    map[string]any
		queueDelivery string
		theme         string
	}
	stepFrom := func(name string, s settings, theme string) step {
		payload := lookMap(t, s.lookWithTheme(theme))
		queue, _ := payload["queueDelivery"].(string)
		appearance := cloneMap(payload)
		delete(appearance, "queueDelivery")
		delete(appearance, "ompTheme")
		return step{name: name, payload: payload, appearance: appearance, queueDelivery: queue, theme: theme}
	}
	steps := []step{
		stepFrom("defaults", defaults, ""),
		stepFrom("changed", changed, ""),
		stepFrom("alternate", alternate, ""),
		stepFrom("cleared", defaults, ""),
		stepFrom("theme switch", defaults, "neon-titanium"),
		stepFrom("theme update without ompTheme", defaults, ""),
	}
	partialAppearance := cloneMap(defAppearance)
	partialAppearance["motion"] = "full"
	steps = append(steps, step{
		name:          "legacy payload with deleted fields",
		payload:       map[string]any{"motion": "full"},
		appearance:    partialAppearance,
		queueDelivery: "default",
		theme:         "",
	})

	requests := make([]map[string]any, len(steps))
	for i, s := range steps {
		requests[i] = s.payload
	}
	input, err := json.Marshal(requests)
	if err != nil {
		t.Fatal(err)
	}
	helper, err := filepath.Abs(filepath.Join("..", "..", "extension", "tests", "look-contract-helper.ts"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bun, "run", helper)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("bun contract helper failed: %v\nstderr: %s\nstdout: %s", err, stderr.String(), out)
	}
	var got []struct {
		Appearance map[string]any `json:"appearance"`
		Events     struct {
			Refreshed int      `json:"refreshed"`
			Queue     []string `json:"queue"`
			Themes    []string `json:"themes"`
			Restyled  int      `json:"restyled"`
		} `json:"events"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("decode helper output: %v\n%s", err, out)
	}
	if len(got) != len(steps) {
		t.Fatalf("helper returned %d results, want %d", len(got), len(steps))
	}
	for i, s := range steps {
		r := got[i]
		if !reflect.DeepEqual(r.Appearance, s.appearance) {
			t.Fatalf("%s: extension appearance = %#v\nwant %#v\npayload: %s", s.name, r.Appearance, s.appearance, input)
		}
		if len(r.Events.Queue) != 1 || r.Events.Queue[0] != s.queueDelivery {
			t.Fatalf("%s: queue events = %v, want [%s]", s.name, r.Events.Queue, s.queueDelivery)
		}
		if r.Events.Refreshed != 1 || r.Events.Restyled != 1 {
			t.Fatalf("%s: refreshed=%d restyled=%d, want 1/1", s.name, r.Events.Refreshed, r.Events.Restyled)
		}
		wantThemes := []string{}
		if s.theme != "" {
			wantThemes = []string{s.theme}
		}
		if !reflect.DeepEqual(r.Events.Themes, wantThemes) {
			t.Fatalf("%s: theme events = %v, want %v", s.name, r.Events.Themes, wantThemes)
		}
	}
}

func lookMap(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode look %q: %v", data, err)
	}
	return out
}

func lookAppearance(t *testing.T, s settings) map[string]any {
	t.Helper()
	out := lookMap(t, s.look())
	delete(out, "queueDelivery")
	delete(out, "ompTheme")
	return out
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
