package main

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func plainSubLines(lines []subLine) string {
	parts := make([]string, len(lines))
	for i, line := range lines {
		parts[i] = line.plain
	}
	return strings.Join(parts, "\n")
}

func TestSubsessionEnglishCopyHasNoChinese(t *testing.T) {
	subTestLanguage(t, "en")
	han := regexp.MustCompile(`\p{Han}`)
	now := time.Now()
	st := &subsState{}
	sub := &subInfo{
		ID: "s1", Name: "Alpha", State: "running", ContextCount: 4,
		Model: "Local Probe", ModelKey: "p/alpha", Effort: "auto", Effective: "low",
		Activity: "running tests", Stream: "partial stream",
		Blocks: []subBlock{
			{K: "task", From: "主会话", Text: "fix it"},
			{K: "msg", From: "主会话", Text: "parent note", State: "delivered"},
			{K: "msg", From: "你", Text: "user note", State: "queued"},
			{K: "msg", Text: "cancelled note", State: "cancelled"},
			{K: "msg", From: "IRC", Text: "failed note", State: "failed"},
			{K: "out", Text: "queued out", State: "queued"},
			{K: "out", Text: "sent out", State: "delivered"},
			{K: "say", Text: "final words", Report: true},
		},
	}
	body := plainSubLines(subBlockLines(st, sub, 80, true, now, "off"))
	for _, want := range []string{
		"Parent → Alpha", "task", "Parent → Alpha", "Delivered", "You → Alpha",
		"Sends at next step…", "Cancelled", "Send failed", "Alpha → parent",
		"Sending…", "Delivered to parent", "Final report", "Replying…",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("English sub-session blocks missing %q:\n%s", want, body)
		}
	}
	if han.MatchString(body) {
		t.Fatalf("English sub-session blocks still contain Chinese:\n%s", body)
	}

	sub.Prompt = &subPrompt{ID: "p1", Kind: "select", Title: "Allow tool: bash", Options: []subOption{{Label: "Approve"}, {Label: "Deny"}}}
	selectView := plainSubLines(subPromptLines(st, sub, 80, true))
	for _, want := range []string{"Approval needed", "[ Approve ]", "[ Deny ]", "select · Enter confirm · Esc cancel"} {
		if !strings.Contains(selectView, want) {
			t.Fatalf("English select prompt missing %q:\n%s", want, selectView)
		}
	}
	if han.MatchString(selectView) {
		t.Fatalf("English select prompt contains Chinese:\n%s", selectView)
	}

	sub.Prompt = &subPrompt{ID: "p2", Kind: "input", Title: "Secret token", Secret: true, Placeholder: "value"}
	inputView := plainSubLines(subPromptLines(st, sub, 80, true))
	for _, want := range []string{"Input hidden · Enter submit · Esc cancel", "❯"} {
		if !strings.Contains(inputView, want) {
			t.Fatalf("English secret prompt missing %q:\n%s", want, inputView)
		}
	}
	if han.MatchString(inputView) {
		t.Fatalf("English secret prompt contains Chinese:\n%s", inputView)
	}

	sub.Prompt = &subPrompt{ID: "p3", Kind: "unsupported", Title: "Unsupported request"}
	unsupportedView := plainSubLines(subPromptLines(st, sub, 80, true))
	for _, want := range []string{"[ Deny ]", "Enter or Esc declines · subsession is told it was cancelled"} {
		if !strings.Contains(unsupportedView, want) {
			t.Fatalf("English unsupported prompt missing %q:\n%s", want, unsupportedView)
		}
	}
	if han.MatchString(unsupportedView) {
		t.Fatalf("English unsupported prompt contains Chinese:\n%s", unsupportedView)
	}

	// Full child view: header, body, and composer also stay English.
	snap := subFixture()
	s := &snap.Subs[0]
	s.State = "running"
	s.Activity = "running tests"
	s.Stream = ""
	s.Report = ""
	s.Prompt = nil
	s.Blocks = []subBlock{{K: "task", From: "主会话", Text: "fix it"}}
	a, front, _ := newSubTab(t, snap)
	a.openSub(front, "s1")
	view := ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	for _, want := range []string{"← Parent", "■ Stop", "context 4 msgs", "Parent → Alpha", "task", "Esc back"} {
		if !strings.Contains(view, want) {
			t.Fatalf("English child view missing %q:\n%s", want, view)
		}
	}
	if han.MatchString(view) {
		t.Fatalf("English child view still contains Chinese:\n%s", view)
	}
}
