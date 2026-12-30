package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegacyVoiceConfigIgnored(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "voice section",
			yaml: "voice:\n  enabled: on\n  key: Alt+F\n  trigger: hold\n  model: whisper-base\n  language: en\n  preview: off\n  autoSend: on\n  dictionary:\n    OMP 塔布斯: omp-tabs\n",
		},
		{
			name: "invalid voice section",
			yaml: "voice:\n  enabled: banana\n  key: not-a-chord\n  trigger: sideways\n  model: nope\n  dictionary: []\n",
		},
		{
			name: "scalar voice section",
			yaml: "voice: on\n",
		},
		{
			name: "keys voice scalar",
			yaml: "keys:\n  voice: Alt+F\n",
		},
		{
			name: "keys voice list",
			yaml: "keys:\n  voice: [Alt+F, Alt+G]\n",
		},
		{
			name: "keys voice mapping",
			yaml: "keys:\n  voice:\n    key: Alt+F\n",
		},
	}
	altX, err := parseChord("Alt+X")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, issues := parseSettings([]byte(tc.yaml))
			if len(issues) != 0 {
				t.Fatalf("legacy voice config produced issues: %v", issues)
			}
			if s.keys.labels[findAction] != "Alt+F" || len(s.keys.names(findAction)) != 2 {
				t.Fatalf("find defaults changed by legacy config: %q %q", s.keys.labels[findAction], s.keys.names(findAction))
			}
			if _, bound := s.keys.actions[altX]; bound {
				t.Fatalf("legacy voice config bound Alt+X to %d", s.keys.actions[altX])
			}
		})
	}
}

func TestLegacyVoiceConfigKeepsOtherSettings(t *testing.T) {
	const input = "scroll:\n  wheel: 7\nvoice:\n  enabled: on\nkeys:\n  voice: Alt+F\n  find: Alt+G\nadmin:\n  mode: bypass\n"
	s, issues := parseSettings([]byte(input))
	if len(issues) != 0 {
		t.Fatalf("mixed legacy config produced issues: %v", issues)
	}
	if s.scrolling.wheel != 7 || s.admin != "bypass" {
		t.Fatalf("other settings lost: wheel=%d admin=%q", s.scrolling.wheel, s.admin)
	}
	if s.keys.labels[findAction] != "Alt+G" || len(s.keys.names(findAction)) != 1 {
		t.Fatalf("explicit shortcut lost: %q %q", s.keys.labels[findAction], s.keys.names(findAction))
	}
}

func TestLegacyVoiceConfigLoadsAndSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "omp-tabs.yml")
	const input = "voice:\n  enabled: on\n  key: Alt+F\nkeys:\n  voice: Alt+X\n"
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	if _, issues := loadSettings(path); len(issues) != 0 {
		t.Fatalf("legacy config failed validation: %v", issues)
	}
	if err := saveSetting(path, "scroll", "wheel", "7"); err != nil {
		t.Fatalf("could not save into legacy config: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "voice:") {
		t.Fatalf("save dropped unrelated legacy section: %s", data)
	}
	s, issues := loadSettings(path)
	if len(issues) != 0 || s.scrolling.wheel != 7 {
		t.Fatalf("saved legacy config invalid: wheel=%d issues=%v", s.scrolling.wheel, issues)
	}
}

func TestAltXUnboundByDefault(t *testing.T) {
	s, issues := parseSettings(nil)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	c, err := parseChord("Alt+X")
	if err != nil {
		t.Fatal(err)
	}
	if action, bound := s.keys.actions[c]; bound {
		t.Fatalf("Alt+X is still bound by default to action %d", action)
	}
}
