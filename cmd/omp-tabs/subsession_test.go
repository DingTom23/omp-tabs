package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func subFixture() subSnapshot {
	now := time.Now().UnixMilli()
	return subSnapshot{
		V: 1, Session: "11111111-1111-4111-8111-111111111111", Owner: "visit-one",
		Subs: []subInfo{{
			Ref: 1, ID: "s1", Name: "Alpha", State: "running", Model: "Local Probe", ModelKey: "p/alpha",
			Effort: "auto", Effective: "low", Activity: "运行测试 npm test", StartedAt: now - 3000, ActiveSince: now - 3000, ContextCount: 4,
			Blocks: []subBlock{
				{K: "task", From: "主会话", Text: "修好登录并补测试"},
				{K: "group", Rows: []subToolRow{{Label: "读取", Target: "src/auth.ts", State: "done"}, {Label: "运行", Target: "npm test -- auth", State: "running", Since: now - 2000, Lines: []string{"✓ first", "✓ second"}}}},
				{K: "msg", From: "主会话", Text: "先别改公共接口", State: "delivered"},
				{K: "msg", From: "你", Text: "顺便看 Windows", State: "queued"},
				{K: "say", Text: "暂时结论", Report: false},
			},
		}},
	}
}

func newSubTab(t *testing.T, snap subSnapshot) (*app, *tab, string) {
	t.Helper()
	dir := t.TempDir()
	vt := cvt.NewEmulator(90, 26)
	t.Cleanup(func() { vt.Close() })
	front := &tab{id: snap.Session, vt: vt, modes: map[int]bool{}, out: make(chan []byte, 8), channel: filepath.Join(dir, "1.close")}
	write := func() {
		b, _ := json.Marshal(snap)
		if err := os.WriteFile(front.channel+".subs", b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	a := &app{active: front, tabs: []*tab{front}, w: 90, h: 26, events: make(chan event, 4), controlDir: dir}
	a.pollSubsessions()
	return a, front, dir
}

func readSubCmd(t *testing.T, dir string, serial int) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "1.close.subcmd."+itoaTest(serial)))
	if err != nil {
		t.Fatalf("command file: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("command JSON: %v %q", err, b)
	}
	return out
}
func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func subTestLanguage(t *testing.T, lang string) {
	t.Helper()
	previous := uiLanguage
	t.Cleanup(func() { uiLanguage = previous })
	uiLanguage = lang
}

func TestSubsessionEnglishApproval(t *testing.T) {
	subTestLanguage(t, "en")
	snap := subFixture()
	snap.Subs[0].State = "waiting"
	snap.Subs[0].Prompt = &subPrompt{
		ID: "ui1", Kind: "select", Title: "Allow tool: bash",
		Options: []subOption{{Label: "Approve"}, {Label: "Deny"}},
	}
	a, front, _ := newSubTab(t, snap)
	a.openSub(front, "s1")
	view := ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	for _, want := range []string{"waiting for approval", "[ Approve ]", "[ Deny ]"} {
		if !strings.Contains(view, want) {
			t.Errorf("English approval missing %q:\n%s", want, view)
		}
	}
}

func TestSubsessionViewAndComposer(t *testing.T) {
	subTestLanguage(t, "zh")
	snap := subFixture()
	a, front, dir := newSubTab(t, snap)
	if len(front.subs.data.Subs) != 1 || front.subs.data.Subs[0].Name != "Alpha" {
		t.Fatalf("snapshot not loaded: %+v", front.subs.data)
	}

	// A click on a "#s1 ▸" row opens the in-tab child view.
	a.frames = make([]string, a.h)
	for i := range a.frames {
		a.frames[i] = ""
	}
	a.frames[3] = "  ● Alpha  运行测试  #s1 ▸"
	a.pointer(pointer{0, 5, 5, false})
	a.pointer(pointer{32, 10, 5, false})
	a.pointer(pointer{0, 10, 5, true})
	if front.subs.view != "" || !a.sel.showing() {
		t.Fatal("drag opened the child view")
	}
	a.deselect()
	a.pointer(pointer{0, 5, 5, false})
	a.pointer(pointer{0, 5, 5, true})
	if front.subs.view != "s1" {
		t.Fatalf("marker click did not open child: %q", front.subs.view)
	}
	rows := a.subsessionRows(front)
	view := ansi.Strip(strings.Join(rows, "\n"))
	for _, want := range []string{"← 主会话", "Alpha", "Local Probe · auto → low", "任务", "修好登录并补测试", "读取 1 个文件，运行 1 条命令", "src/auth.ts", "✓ first", "主会话 → Alpha", "已送达", "你 → Alpha", "下一步边界送达", "暂时结论"} {
		if !strings.Contains(view, want) {
			t.Errorf("child view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "█") || len(front.subs.hits) == 0 {
		t.Fatalf("expected hit targets and no broken glyphs\n%s", view)
	}
	// The group heading has a click target that collapses it.
	foundGroup := false
	for _, h := range front.subs.hits {
		if h.kind == subHitGroup {
			foundGroup = true
		}
	}
	if !foundGroup {
		t.Fatalf("no group hit: %+v", front.subs.hits)
	}

	// Typing and Enter send through a private command file; Esc leaves the view.
	a.typeIn([]byte("hello"))
	a.typeIn([]byte(" \x7f!"))
	a.typeIn([]byte("\r"))
	cmd := readSubCmd(t, dir, a.subSerial)
	if cmd["owner"] != snap.Owner || cmd["op"] != "send" || cmd["sub"] != "s1" || cmd["text"] != "hello !" {
		t.Fatalf("send command = %+v", cmd)
	}
	if front.subs.drafts["s1"] != "" {
		t.Fatalf("draft not cleared: %q", front.subs.drafts["s1"])
	}
	a.typeIn([]byte("\x1b"))
	if front.subs.view != "" {
		t.Fatalf("Esc should return to the parent view, got %q", front.subs.view)
	}

	// Alt+J opens the first running/waiting subsession from the parent view.
	a.typeIn([]byte("\x1bj"))
	if front.subs.view != "s1" {
		t.Fatalf("Alt+J did not open subsession: %q", front.subs.view)
	}
	if !strings.Contains(ansi.Strip(strings.Join(a.subsessionRows(front), "\n")), "■ 停止") {
		t.Fatalf("running child should offer stop\n%s", ansi.Strip(strings.Join(a.subsessionRows(front), "\n")))
	}
}

func TestSubsessionClicksApprovalAndInput(t *testing.T) {
	subTestLanguage(t, "zh")
	snap := subFixture()
	snap.Subs[0].State = "waiting"
	snap.Subs[0].Prompt = &subPrompt{
		ID: "ui1", Kind: "select", Title: "Allow tool: bash\nCommand: echo hi",
		Options: []subOption{{Label: "Approve"}, {Label: "Approve bash for this session"}, {Label: "Deny"}}, Initial: 0,
	}
	a, front, dir := newSubTab(t, snap)
	a.openSub(front, "s1")
	rows := a.subsessionRows(front)
	view := ansi.Strip(strings.Join(rows, "\n"))
	for _, want := range []string{"需要你的批准", "Allow tool: bash", "Command: echo hi", "[ 允许 ]", "[ 本次对话允许 ]", "[ 拒绝 ]", "等待批准"} {
		if !strings.Contains(view, want) {
			t.Errorf("approval view missing %q:\n%s", want, view)
		}
	}
	var opt, stop, back *subHit
	for i := range front.subs.hits {
		h := &front.subs.hits[i]
		switch {
		case h.kind == subHitOption && h.index == 1:
			opt = h
		case h.kind == subHitStop:
			stop = h
		case h.kind == subHitBack:
			back = h
		}
	}
	if opt == nil || stop == nil || back == nil {
		t.Fatalf("missing hits opt=%v stop=%v back=%v all=%+v", opt, stop, back, front.subs.hits)
	}
	// Click the second option ("Approve ... for this session").
	if !a.subMouse(pointer{0, opt.from + 2, opt.row + 2, false}) {
		t.Fatal("option click not consumed")
	}
	cmd := readSubCmd(t, dir, a.subSerial)
	if cmd["op"] != "answer" || cmd["request"] != "ui1" || cmd["index"] != float64(1) {
		t.Fatalf("answer command = %+v", cmd)
	}
	// Clicking Stop writes a stop command for this child only.
	if !a.subMouse(pointer{0, stop.from + 1, stop.row + 2, false}) {
		t.Fatal("stop click not consumed")
	}
	stopCmd := readSubCmd(t, dir, a.subSerial)
	if stopCmd["op"] != "stop" || stopCmd["sub"] != "s1" {
		t.Fatalf("stop command = %+v", stopCmd)
	}
	// Clicking the breadcrumb returns to the parent.
	a.subMouse(pointer{0, back.from + 1, back.row + 2, false})
	if front.subs.view != "" {
		t.Fatal("back hit did not close the child view")
	}

	// Input prompts capture text, backspace, and Enter; Esc cancels.
	snap.Subs[0].Prompt = &subPrompt{ID: "ui2", Kind: "input", Title: "Name?", Placeholder: "type here"}
	b, _ := json.Marshal(snap)
	if err := os.WriteFile(front.channel+".subs", b, 0600); err != nil {
		t.Fatal(err)
	}
	a.pollSubsessions()
	a.openSub(front, "s1")
	view = ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	if !strings.Contains(view, "子会话需要输入") || !strings.Contains(view, "Name?") {
		t.Fatalf("input prompt missing:\n%s", view)
	}
	a.typeIn([]byte("ab"))
	a.typeIn([]byte("\x7f"))
	a.typeIn([]byte("c"))
	a.typeIn([]byte("\r"))
	inCmd := readSubCmd(t, dir, a.subSerial)
	if inCmd["op"] != "answer" || inCmd["value"] != "ac" {
		t.Fatalf("input answer = %+v", inCmd)
	}
	a.typeIn([]byte("\x1b"))
	cancel := readSubCmd(t, dir, a.subSerial)
	if cancel["op"] != "answer" || cancel["cancelled"] != true {
		t.Fatalf("cancel answer = %+v", cancel)
	}
	// A non-input prompt: Esc sends cancelled; Up/Down changes the chosen index.
	snap.Subs[0].Prompt = &subPrompt{ID: "ui3", Kind: "confirm", Title: "Continue?", Options: []subOption{{Label: "确认"}, {Label: "取消"}}}
	b, _ = json.Marshal(snap)
	os.WriteFile(front.channel+".subs", b, 0600)
	a.pollSubsessions()
	a.subsessionRows(front)
	a.typeIn([]byte("\x1b[B"))
	a.typeIn([]byte("\r"))
	confirm := readSubCmd(t, dir, a.subSerial)
	if confirm["op"] != "answer" || confirm["index"] != float64(1) {
		t.Fatalf("confirm answer = %+v", confirm)
	}
}

func TestSubsessionCannotAnswerAnUnseenRequest(t *testing.T) {
	snap := subFixture()
	snap.Subs[0].Prompt = &subPrompt{ID: "request", Kind: "confirm", Title: "Allow?", Options: []subOption{{Label: "Confirm"}, {Label: "Deny"}}}
	a, front, _ := newSubTab(t, snap)
	a.openSub(front, "s1")
	a.typeIn([]byte("\r")) // before the first paint
	a.w, a.h = 40, 5
	a.subsessionRows(front)
	a.typeIn([]byte("\r"))
	if a.subSerial != 0 {
		t.Fatal("submitted an invisible request")
	}
	a.w, a.h = 90, 26
	a.subsessionRows(front)
	front.subs.data.Subs[0].Prompt.ID = "replacement"
	a.typeIn([]byte("\r"))
	if a.subSerial != 0 {
		t.Fatal("an old choice applied to a new request")
	}
}

func TestSubsessionCannotCoverParentApproval(t *testing.T) {
	a, front, _ := newSubTab(t, subFixture())
	a.total = a.w
	a.openSub(front, "s1")
	a.typeIn([]byte("child draft"))
	p := &prompt{t: front, title: "Parent approval", detail: "test", answer: func(int) {}}
	a.addPrompt(p)
	a.openSub(front, "s1")
	if front.subs.view != "" || !strings.Contains(strings.Join(a.repaint(t), "\n"), "Parent approval") {
		t.Fatal("parent approval hidden behind child")
	}
	a.settle(p, choiceDeny)
	a.openSub(front, "s1")
	if front.subs.drafts["s1"] != "child draft" {
		t.Fatal("child draft lost")
	}
}

func TestSubsessionSnapshotIsolationAndUnsupportedPrompt(t *testing.T) {
	subTestLanguage(t, "zh")
	snap := subFixture()
	a, front, _ := newSubTab(t, snap)
	a.openSub(front, "s1")
	// A snapshot for another conversation never overwrites this tab or keeps a child view alive.
	front.subs.drafts = map[string]string{"s1": "private draft"}
	other := subFixture()
	other.Session = "22222222-2222-4222-8222-222222222222"
	other.Subs[0].Name = "Wrong"
	b, _ := json.Marshal(other)
	os.WriteFile(front.channel+".subs", b, 0600)
	a.pollSubsessions()
	if front.subs.view != "" || len(front.subs.data.Subs) != 0 || len(front.subs.drafts) != 0 {
		t.Fatalf("wrong-session snapshot leaked: view=%q subs=%+v", front.subs.view, front.subs.data.Subs)
	}
	// Restoring the right snapshot reloads it, but not the view; Alt+J opens it again.
	b, _ = json.Marshal(snap)
	os.WriteFile(front.channel+".subs", b, 0600)
	a.pollSubsessions()
	if len(front.subs.data.Subs) != 1 || front.subs.view != "" {
		t.Fatalf("snapshot did not reload cleanly: %q %d", front.subs.view, len(front.subs.data.Subs))
	}
	a.typeIn([]byte("\x1bj"))
	if front.subs.view != "s1" {
		t.Fatal("Alt+J did not reopen")
	}
	// A form request is declined rather than pretending to collect answers.
	snap.Subs[0].State = "waiting"
	snap.Subs[0].Prompt = &subPrompt{ID: "f1", Kind: "unsupported", Title: "子会话请求输入", Detail: "当前窗口无法显示。"}
	b, _ = json.Marshal(snap)
	os.WriteFile(front.channel+".subs", b, 0600)
	a.pollSubsessions()
	view := ansi.Strip(strings.Join(a.subsessionRows(front), "\n"))
	if !strings.Contains(view, "[ 拒绝 ]") || !strings.Contains(view, "无法显示") {
		t.Fatalf("unsupported prompt not explained:\n%s", view)
	}
	// A removed subsession closes its view.
	snap.Subs = nil
	b, _ = json.Marshal(snap)
	os.WriteFile(front.channel+".subs", b, 0600)
	a.pollSubsessions()
	if front.subs.view != "" {
		t.Fatal("removed subsession kept its view")
	}
	// Notice delivery only once per timestamp.
	snap.Notice = &subNotice{Text: "模型不可用", At: 42}
	b, _ = json.Marshal(snap)
	os.WriteFile(front.channel+".subs", b, 0600)
	a.pollSubsessions()
	if a.notice != "模型不可用" || front.subs.noticeAt != 42 {
		t.Fatalf("notice not shown once: %q %d", a.notice, front.subs.noticeAt)
	}
}

func TestSubsessionTextWrappingAndNarrowLayout(t *testing.T) {
	rows := subWrap("中文测试abc", 4)
	if len(rows) < 2 || ansi.StringWidth(rows[0]) > 4 {
		t.Fatalf("wrap = %q", rows)
	}
	snap := subFixture()
	a, front, _ := newSubTab(t, snap)
	a.w, a.h = 24, 8
	a.openSub(front, "s1")
	rowsOut := a.subsessionRows(front)
	if len(rowsOut) != 8 {
		t.Fatalf("narrow layout produced %d rows", len(rowsOut))
	}
	for i, raw := range rowsOut {
		plain := ansi.Strip(raw)
		if ansi.StringWidth(plain) > a.w {
			t.Errorf("row %d wider than %d: %d %q", i, a.w, ansi.StringWidth(plain), plain)
		}
	}
	// A very small window does not panic or emit rows.
	a.w, a.h = 8, 2
	if got := a.subsessionRows(front); got != nil {
		t.Fatalf("tiny window rendered %d rows", len(got))
	}
}
