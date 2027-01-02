package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTriggerSettingsDefaultsParsingAndValidation(t *testing.T) {
	s, issues := parseSettings(nil)
	if len(issues) != 0 || s.triggers != defaultTriggerSettings() {
		t.Fatalf("trigger defaults = %+v issues=%v", s.triggers, issues)
	}
	if !s.triggers.HookBack || s.triggers.NewCommit || s.triggers.Schedule ||
		s.triggers.TabCompleted || s.triggers.ScheduleMinutes != 60 {
		t.Fatalf("unexpected conservative defaults: %+v", s.triggers)
	}

	s, issues = parseSettings([]byte("triggers:\n  hookBack: off\n  newCommit: on\n  schedule: true\n  scheduleMinutes: 240\n  tabCompleted: on\n"))
	if len(issues) != 0 {
		t.Fatalf("valid triggers rejected: %v", issues)
	}
	want := triggerSettings{HookBack: false, NewCommit: true, Schedule: true, ScheduleMinutes: 240, TabCompleted: true}
	if s.triggers != want {
		t.Fatalf("triggers = %+v, want %+v", s.triggers, want)
	}

	for _, bad := range []string{
		"triggers:\n  hookBack: maybe\n",
		"triggers:\n  newCommit: [on]\n",
		"triggers:\n  scheduleMinutes: 4\n",
		"triggers:\n  scheduleMinutes: 1441\n",
		"triggers:\n  scheduleMinutes: sixty\n",
		"triggers:\n  unknown: on\n",
	} {
		if _, problems := parseSettings([]byte(bad)); len(problems) == 0 {
			t.Fatalf("invalid triggers accepted: %q", bad)
		}
	}
}

func TestTriggerSettingsLookAndLiveUI(t *testing.T) {
	sDefault, _ := parseSettings(nil)
	look := string(sDefault.look())
	if !strings.Contains(look, `"triggers":{"hookBack":true,"newCommit":false,"schedule":false,"scheduleMinutes":60,"tabCompleted":false}`) {
		t.Fatalf("look() missing default triggers: %s", look)
	}
	sChanged, issues := parseSettings([]byte("triggers:\n  newCommit: on\n"))
	if len(issues) != 0 || sDefault.sameLook(sChanged) {
		t.Fatalf("sameLook ignored trigger changes: issues=%v", issues)
	}
	if !strings.Contains(string(sChanged.look()), `"newCommit":true`) {
		t.Fatalf("look() missing updated triggers: %s", sChanged.look())
	}

	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	a, _, _ := newTestApp(t)
	a.settingsFile = filepath.Join(t.TempDir(), "agent", "omp-tabs.yml")
	a.settings, _ = parseSettings(nil)
	a.page = &settingsPage{group: settingsTriggerGroup}
	rows := func() []preference {
		a.page.group = settingsTriggerGroup
		return a.preferences()
	}
	findRow := func(name string) preference {
		for _, r := range rows() {
			if r.section == "triggers" && r.name == name {
				return r
			}
		}
		t.Fatalf("missing triggers.%s row", name)
		return preference{}
	}
	// settingsGroups is localized once at process init, while this test forces
	// zh for row display; accept either init-time label so CI's English locale
	// and a Chinese developer shell both exercise the same page.
	groups := strings.Join(settingsGroups, "|")
	if !strings.Contains(groups, "Buddy 触发") && !strings.Contains(groups, "Triggers") {
		t.Fatalf("trigger group missing: %v", settingsGroups)
	}
	if row := findRow("hookBack"); row.value != "on" || row.display() != "开启" {
		t.Fatalf("hookBack default row = %+v display=%q", row, row.display())
	}
	if row := findRow("scheduleMinutes"); row.value != "60" || row.display() != "60 分钟" {
		t.Fatalf("scheduleMinutes default row = %+v display=%q", row, row.display())
	}
	if row := findRow("scheduleMinutes"); !slices.Contains(row.options, "5") || !slices.Contains(row.options, "1440") {
		t.Fatalf("scheduleMinutes options = %v, want 5..1440 presets", row.options)
	}
	if row := findRow("newCommit"); row.value != "off" || row.display() != "关闭" {
		t.Fatalf("newCommit default row = %+v display=%q", row, row.display())
	}

	// Turning a toggle off saves to omp-tabs.yml and reloads live.
	a.changePreference(findRow("hookBack"), "off")
	saved, problems := loadSettings(a.settingsFile)
	if len(problems) != 0 || saved.triggers.HookBack || a.settings.triggers.HookBack {
		t.Fatalf("hookBack change not applied/saved: saved=%+v current=%+v issues=%v", saved.triggers, a.settings.triggers, problems)
	}

	// Clearing the value (Backspace) removes the key and restores its default.
	a.changePreference(findRow("hookBack"), "")
	saved, problems = loadSettings(a.settingsFile)
	if len(problems) != 0 || !saved.triggers.HookBack || !a.settings.triggers.HookBack {
		t.Fatalf("hookBack reset failed: saved=%+v current=%+v issues=%v", saved.triggers, a.settings.triggers, problems)
	}

	a.changePreference(findRow("schedule"), "on")
	a.changePreference(findRow("scheduleMinutes"), "120")
	saved, problems = loadSettings(a.settingsFile)
	if len(problems) != 0 || !saved.triggers.Schedule || saved.triggers.ScheduleMinutes != 120 {
		t.Fatalf("schedule settings not saved: %+v issues=%v", saved.triggers, problems)
	}
	if got := findRow("scheduleMinutes").display(); got != "120 分钟" {
		t.Fatalf("scheduleMinutes display = %q", got)
	}
	data, err := os.ReadFile(a.settingsFile)
	if err != nil || !strings.Contains(string(data), "scheduleMinutes: 120") {
		t.Fatalf("saved YAML = %q err=%v", data, err)
	}
}

func TestBackgroundTabDoneQueuesBuddyInbox(t *testing.T) {
	a, front, dir := newTestApp(t)
	a.settings.triggers.TabCompleted = true
	buddyID := "99999999-9999-4999-8999-999999999999"
	a.buddy = buddyConfig{Version: 1, Enabled: true, SessionID: buddyID, Name: "Buddy"}
	a.buddyLoaded = true
	a.buddySessionDir = t.TempDir()
	bt := &tab{id: buddyID, channel: filepath.Join(dir, "buddy.close"), label: label{buddy: true}}
	bg := &tab{id: "33333333-3333-4333-8333-333333333333", label: label{number: 1, name: "Worker"}}
	bg.customName = "Worker"
	a.tabs = append(a.tabs, bt, bg)
	a.active = front

	inbox := filepath.Join(buddyStateDirFor(a.buddySessionDir), buddyTriggerInbox)
	readEvents := func() []buddyTriggerInboxEvent {
		data, err := os.ReadFile(inbox)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			t.Fatal(err)
		}
		var out []buddyTriggerInboxEvent
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var event buddyTriggerInboxEvent
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatalf("bad inbox line %q: %v", line, err)
			}
			out = append(out, event)
		}
		return out
	}

	done := func(seq uint64) []byte {
		return []byte(fmt.Sprintf(`{"v":1,"seq":%d,"state":"done","mode":"idle","recent":[{"seq":%d,"state":"done"}]}`, seq, seq))
	}
	a.applyStateBeacon(bg, done(2))
	events := readEvents()
	if len(events) != 1 {
		t.Fatalf("inbox events = %+v, want 1", events)
	}
	event := events[0]
	if event.V != 1 || event.Kind != "tab_completed" || event.ID != "tab:"+bg.id+":2" || event.At <= 0 {
		t.Fatalf("inbox event = %+v", event)
	}
	if event.Tab.ID != bg.id || event.Tab.Name != "Worker" || event.Tab.Title != "Worker" {
		t.Fatalf("inbox tab = %+v", event.Tab)
	}

	// Repeated polls of the same beacon sequence do not duplicate the event.
	a.applyStateBeacon(bg, done(2))
	if got := len(readEvents()); got != 1 {
		t.Fatalf("duplicate inbox events: %d", got)
	}

	// The focused tab never triggers, nor does Buddy itself.
	front.stateRaw, front.stateSeq = "", 0
	a.active = front
	a.applyStateBeacon(front, done(1))
	if got := len(readEvents()); got != 1 {
		t.Fatalf("active tab queued a trigger: %d", got)
	}
	a.applyStateBeacon(bt, done(3))
	if got := len(readEvents()); got != 1 {
		t.Fatalf("Buddy tab queued a trigger: %d", got)
	}

	// Disabling the trigger drops new background completions.
	a.settings.triggers.TabCompleted = false
	bg.stateRaw, bg.stateSeq = "", 0
	a.applyStateBeacon(bg, done(4))
	if got := len(readEvents()); got != 1 {
		t.Fatalf("disabled trigger queued an event: %d", got)
	}

	// No active tab (startup/no focused session) is not a background completion.
	a.settings.triggers.TabCompleted = true
	a.active = nil
	bg.stateRaw, bg.stateSeq = "", 0
	a.applyStateBeacon(bg, done(5))
	if got := len(readEvents()); got != 1 {
		t.Fatalf("missing active tab queued an event: %d", got)
	}
}
