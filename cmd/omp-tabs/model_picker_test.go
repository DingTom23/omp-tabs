package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestParseMissingModelTextAndLog(t *testing.T) {
	if got := parseMissingModelText("\x1b[31mSessionModelRestoreError: Could not restore model magpie/devin/swe-2-1\x1b[0m"); got != "magpie/devin/swe-2-1" {
		t.Fatalf("parseMissingModelText = %q, want magpie/devin/swe-2-1", got)
	}
	if got := parseMissingModelText("unrelated error: exit status 1"); got != "" {
		t.Fatalf("unexpected match: %q", got)
	}
	logJSON := `{"timestamp":"2026-12-31T21:40:23.505+08:00","level":"error","pid":35456,"message":"Fatal error","err":{"name":"SessionModelRestoreError","message":"Could not restore model magpie/devin/swe-2-1","stack":"..."}}` + "\n"
	if got := parseMissingModelLog([]byte(logJSON)); got != "magpie/devin/swe-2-1" {
		t.Fatalf("parseMissingModelLog = %q, want magpie/devin/swe-2-1", got)
	}
	if got := parseMissingModelLog([]byte(`{"level":"warn","message":"something else"}` + "\n")); got != "" {
		t.Fatalf("unexpected log match: %q", got)
	}
}

func TestDetectMissingModelFromVTAndPIDLog(t *testing.T) {
	// Detection from live emulator output.
	vt := cvt.NewEmulator(80, 10)
	defer vt.Close()
	_, _ = vt.Write([]byte("SessionModelRestoreError: Could not restore model magpie/old/model\r\n"))
	tb := &tab{vt: vt}
	if got := detectMissingModel(tb, time.Now()); got != "magpie/old/model" {
		t.Fatalf("detectMissingModel(vt) = %q, want magpie/old/model", got)
	}

	// Detection from per-PID OMP log file when vt is blank.
	root := t.TempDir()
	agentDir := filepath.Join(root, "agent")
	logsDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(agentDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(logsDir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	now := time.Now()
	pid := os.Getpid()
	logPath := filepath.Join(logsDir, fmt.Sprintf("omp.%s.%d.log", now.Format("2006-01-02"), pid))
	content := fmt.Sprintf(`{"level":"error","pid":%d,"message":"Fatal error","err":{"name":"SessionModelRestoreError","message":"Could not restore model magpie/devin/swe-2-1"}}`+"\n", pid)
	if err := os.WriteFile(logPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	emptyVT := cvt.NewEmulator(80, 10)
	defer emptyVT.Close()
	tb2 := &tab{vt: emptyVT, process: &os.Process{Pid: pid}, started: now}
	if got := detectMissingModel(tb2, now); got != "magpie/devin/swe-2-1" {
		t.Fatalf("detectMissingModel(pid log) = %q, want magpie/devin/swe-2-1", got)
	}
}

func TestLoadLocalModelCatalogAndMergeJSON(t *testing.T) {
	agentDir := t.TempDir()
	cfg := `
modelRoles:
  default: magpie/opencode-go/deepseek-v4.1-flash
  slow: '@default'
  special: anthropic/claude-sonnet-4-6
`
	models := `
providers:
  magpie:
    models:
      - id: auto/glm-5.4
        name: GLM-5.4
        contextWindow: 700000
        reasoning: true
      - id: opencode-go/deepseek-v4.1-flash
        name: DeepSeek V4.1 Flash
        contextWindow: 700000
        reasoning: true
      - id: codex/gpt-image-2
        name: GPT Image
        kind: image
      - id: opencode-go/deepseek-v4.1-flash
        name: Duplicate DeepSeek
`
	if err := os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "models.yml"), []byte(models), 0600); err != nil {
		t.Fatal(err)
	}

	got := loadLocalModelCatalog(agentDir)
	if len(got) != 3 {
		t.Fatalf("catalog len = %d, want 3: %+v", len(got), got)
	}
	if got[0].Selector != "magpie/opencode-go/deepseek-v4.1-flash" || !got[0].IsDefault || got[0].Name != "DeepSeek V4.1 Flash" {
		t.Fatalf("default model not pinned/enriched first: %+v", got[0])
	}
	if got[1].Selector != "magpie/auto/glm-5.4" {
		t.Fatalf("second model = %+v", got[1])
	}
	if got[2].Selector != "anthropic/claude-sonnet-4-6" {
		t.Fatalf("concrete role model missing: %+v", got[2])
	}

	// Merging omp models --json adds new chat models, skips image kinds and duplicates.
	payload := []byte(`{"models":[
		{"provider":"magpie","kind":"chat","id":"auto/glm-5.4","selector":"magpie/auto/glm-5.4","name":"GLM Dup"},
		{"provider":"openai","kind":"chat","id":"gpt-5.2","selector":"openai/gpt-5.2","name":"GPT 5.2","reasoning":true},
		{"provider":"openai","kind":"image","id":"gpt-image-2","selector":"openai/gpt-image-2","name":"Image"}
	]}`)
	merged := mergeOMPModelsJSON(got, payload)
	if len(merged) != 4 || !merged[0].IsDefault || merged[3].Selector != "openai/gpt-5.2" {
		t.Fatalf("merged = %+v", merged)
	}
}

func TestExitedMissingModelFlowActiveAndBackground(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "zh"
	t.Cleanup(func() { uiLanguage = oldLang })

	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	cfg := "modelRoles:\n  default: magpie/default-model\n"
	models := "providers:\n  magpie:\n    models:\n      - id: default-model\n        name: Default Model\n      - id: alt-model\n        name: Alt Model\n"
	_ = os.WriteFile(filepath.Join(agentDir, "config.yml"), []byte(cfg), 0600)
	_ = os.WriteFile(filepath.Join(agentDir, "models.yml"), []byte(models), 0600)

	dir := t.TempDir()
	surv := &tab{id: newID(), vt: cvt.NewEmulator(80, 20), modes: map[int]bool{}, out: make(chan []byte, 4), channel: filepath.Join(dir, "s"), painted: true, label: label{number: 1, name: "Survivor"}}
	crash := &tab{id: newID(), vt: cvt.NewEmulator(80, 20), modes: map[int]bool{}, out: make(chan []byte, 4), channel: filepath.Join(dir, "c"), painted: true, label: label{number: 2, name: "OldSession"}}
	defer surv.vt.Close()
	_, _ = crash.vt.Write([]byte("SessionModelRestoreError: Could not restore model magpie/devin/swe-2-1\r\n"))

	a := &app{
		w: 80, h: 20, total: 80,
		storage:    &workspace{file: filepath.Join(dir, "window-1.json")},
		controlDir: dir,
		config:     filepath.Join(dir, "omp-tabs.yml"),
		exe:        os.Args[0],
		events:     make(chan event, 16),
		tabs:       []*tab{surv, crash},
		active:     crash, current: 1,
	}
	defer cleanupSpawnedTabs(a)

	// Active tab crashing on missing model switches to survivor and auto-opens picker.
	a.exited(crash, errors.New("exit status 1"))
	if a.active != surv {
		t.Fatalf("active = %v, want survivor", a.active)
	}
	parked := a.tabs[1]
	if !parked.dormant || !parked.failed || parked.missingModel != "magpie/devin/swe-2-1" {
		t.Fatalf("parked = %+v", parked)
	}
	if a.modelPick == nil || a.modelPick.tab != parked || a.modelPick.missingModel != "magpie/devin/swe-2-1" {
		t.Fatalf("model picker did not auto-open: %+v", a.modelPick)
	}
	if !a.owns(chord{'t', altMod}) || !a.owns(chord{'x', 0}) {
		t.Fatal("model picker did not own keyboard")
	}

	// Render check: stays within bounds and shows dim backdrop + missing model.
	box := a.modelPickerBox()
	if box == nil || !box.dimBackdrop {
		t.Fatalf("expected dimmed overlayBox, got %+v", box)
	}
	for _, r := range box.rows {
		if w := ansi.StringWidth(r); w > box.width {
			t.Fatalf("modelPicker row width %d > %d: %q", w, box.width, ansi.Strip(r))
		}
	}
	if !strings.Contains(ansi.Strip(strings.Join(box.rows, "\n")), "magpie/devin/swe-2-1") {
		t.Fatal("model picker missing original model name")
	}

	// Paste is literal and never triggers Enter.
	var p parser
	a.tabs[0].modes = map[int]bool{2004: true}
	p.feed(a, []byte("\x1b[200~alt"))
	p.feed(a, []byte("\r"))
	p.feed(a, []byte("\x1b[201~"))
	if a.modelPick == nil || a.modelPick.query != "alt" || a.pasting {
		t.Fatalf("paste mishandled: pick=%+v pasting=%v", a.modelPick, a.pasting)
	}

	// Esc closes picker while keeping parked.missingModel so clicking tab reopens it.
	a.typeIn([]byte("\x1b"))
	if a.modelPick != nil || parked.missingModel != "magpie/devin/swe-2-1" {
		t.Fatalf("Esc mishandled: pick=%v missing=%q", a.modelPick != nil, parked.missingModel)
	}
	a.selectTab(1)
	if a.modelPick == nil || a.active != surv {
		t.Fatal("re-selecting parked missing-model tab did not reopen picker without respawning")
	}

	// Selecting a replacement model via Enter clears missingModel, sets launchModel, and starts tab.
	a.modelPickerSetQuery("alt-m")
	items := filteredModelChoices(a.modelPick.models, a.modelPick.query)
	if len(items) == 0 || items[0].Selector != "magpie/alt-model" {
		t.Fatalf("filtered items = %+v", items)
	}
	a.typeIn([]byte("\r"))
	if a.modelPick != nil {
		t.Fatal("picker stayed open after Enter")
	}
	if parked.missingModel != "" || parked.failed || parked.dormant || a.active != parked {
		t.Fatalf("parked tab not relaunched with chosen model: %+v active=%v", parked, a.active == parked)
	}

	// Background tab crashing on missing model must NOT hijack focus/keyboard.
	bg := &tab{id: newID(), vt: cvt.NewEmulator(80, 20), modes: map[int]bool{}, out: make(chan []byte, 4), channel: filepath.Join(dir, "bg"), painted: true, label: label{number: 3, name: "BG"}}
	_, _ = bg.vt.Write([]byte("Could not restore model magpie/bg-missing\r\n"))
	a.tabs = append(a.tabs, bg)
	a.exited(bg, errors.New("exit status 1"))
	if a.modelPick != nil {
		t.Fatal("background missing-model crash hijacked focus with picker")
	}
	if !strings.Contains(a.notice, "magpie/bg-missing") {
		t.Fatalf("background missing-model alert unclear: %q", a.notice)
	}
	if a.tabs[2].missingModel != "magpie/bg-missing" {
		t.Fatalf("background missingModel not stored: %+v", a.tabs[2])
	}
}

func TestModelPickerCustomQueryMouseAndCompactBounds(t *testing.T) {
	oldLang := uiLanguage
	uiLanguage = "en"
	t.Cleanup(func() { uiLanguage = oldLang })

	items := filteredModelChoices([]modelChoice{buildModelChoice("magpie/a", "Model A", "magpie", 0, false, true)}, "custom/new-model")
	if len(items) != 1 || !items[0].Custom || items[0].Selector != "custom/new-model" {
		t.Fatalf("custom query fallback wrong: %+v", items)
	}

	var many []modelChoice
	for i := range 30 {
		many = append(many, buildModelChoice(fmt.Sprintf("p/m-%02d", i), fmt.Sprintf("Model %02d", i), "p", 0, false, i == 0))
	}
	target := &tab{id: newID(), dormant: true, failed: true, missingModel: "p/gone", label: label{number: 2}}
	surv := &tab{id: newID(), vt: cvt.NewEmulator(80, 20), modes: map[int]bool{}, label: label{number: 1}}
	defer surv.vt.Close()
	a := &app{w: 80, h: 18, total: 80, tabs: []*tab{surv, target}, active: surv}
	a.modelPick = &modelPickerState{tab: target, tabNumber: 2, missingModel: "p/gone", models: many, selected: many[0].Selector}

	box := a.modelPickerBox()
	if !strings.Contains(strings.Join(box.rows, "\n"), scrollThumbColor+"┃") {
		t.Fatal("overflowing model picker missing scrollbar thumb ┃")
	}

	// Compact layout bounds.
	for _, sz := range [][2]int{{10, 2}, {24, 8}, {27, 9}, {80, 18}} {
		a.w, a.h = sz[0], sz[1]
		b := a.modelPickerBox()
		for _, r := range b.rows {
			if w := ansi.StringWidth(r); w > b.width {
				t.Fatalf("%dx%d row width %d > %d: %q", a.w, a.h, w, b.width, ansi.Strip(r))
			}
		}
	}

	// Click outside modal closes it; hover moves selection.
	a.w, a.h = 80, 18
	g := a.modelPickerGeometry(len(many))
	a.modelPickerHover(pointer{code: 35, x: g.boxLeft + 5, y: a.screenY(g.listTopY + 2)})
	if a.modelPick.cursor != 2 {
		t.Fatalf("modelPickerHover cursor = %d, want 2", a.modelPick.cursor)
	}
	a.modelPickerMouse(pointer{code: 0, x: 1, y: a.screenY(0)})
	if a.modelPick != nil {
		t.Fatal("click outside model picker did not close it")
	}
}
