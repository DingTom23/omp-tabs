package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Voice input keeps the launcher in charge of keys, destination and drafts.
// The OMP extension in the origin tab captures audio and talks to OMP's local
// speech worker; the launcher publishes commands through .vcmd.* files and
// reads the extension's .voice snapshot.
const (
	voiceHoldThreshold = 350 * time.Millisecond
	voiceErrorLinger   = 7 * time.Second
	defaultVoiceModel  = "whisper-large-v3-turbo"
)

type voiceSnapshot struct {
	V        int            `json:"v"`
	Updated  int64          `json:"updated"`
	Lang     string         `json:"lang"`
	Capture  *voiceCapture  `json:"capture"`
	Download *voiceDownload `json:"download"`
	Cache    *voiceCache    `json:"cache"`
}

type voiceCapture struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"`
	Target         string    `json:"target"`
	Route          string    `json:"route"`
	State          string    `json:"state"`
	Code           string    `json:"code"`
	Detail         string    `json:"detail"`
	Model          string    `json:"model"`
	Language       string    `json:"language"`
	KeyLabel       string    `json:"keyLabel"`
	Mode           string    `json:"mode"`
	Preview        bool      `json:"preview"`
	Confirmed      string    `json:"confirmed"`
	Pending        string    `json:"pending"`
	FinalText      string    `json:"finalText"`
	RawText        string    `json:"rawText"`
	Inserted       bool      `json:"inserted"`
	Level          float64   `json:"level"`
	Levels         []float64 `json:"levels"`
	ElapsedMs      int64     `json:"elapsedMs"`
	StartedAt      int64     `json:"startedAt"`
	DeviceFallback string    `json:"deviceFallback"`
}

type voiceDownload struct {
	Model     string `json:"model"`
	State     string `json:"state"`
	Code      string `json:"code"`
	Detail    string `json:"detail"`
	Percent   int    `json:"percent"`
	Loaded    int64  `json:"loaded"`
	Total     int64  `json:"total"`
	File      string `json:"file"`
	StartedAt int64  `json:"startedAt"`
}

type voiceCache struct {
	Request   string `json:"request"`
	Model     string `json:"model"`
	Cached    bool   `json:"cached"`
	Bytes     int64  `json:"bytes"`
	Path      string `json:"path"`
	CheckedAt int64  `json:"checkedAt"`
	Code      string `json:"code"`
	Detail    string `json:"detail"`
}

type voiceTabState struct {
	raw  string
	snap voiceSnapshot
}

type voiceRuntime struct {
	origin       *tab
	id           string
	target       string // parent or child
	child        string
	route        string
	keyLabel     string
	session      string
	capture      *voiceCapture
	startedAt    time.Time
	errorAt      time.Time
	handled      string
	pressDown    bool
	pressHold    bool
	pressStart   bool
	pressVK      int
	pressAt      time.Time
	pressTrigger string
}

func voiceIsActive(c *voiceCapture) bool {
	return c != nil && (c.State == "starting" || c.State == "recording" || c.State == "transcribing")
}

func (a *app) voiceCapture() *voiceCapture {
	if a.voice.origin == nil || a.voice.id == "" || a.voice.capture == nil || a.voice.capture.ID != a.voice.id {
		return nil
	}
	return a.voice.capture
}

func (a *app) voiceActive() bool { return voiceIsActive(a.voiceCapture()) }

func (a *app) voiceErrorShown() bool {
	c := a.voiceCapture()
	return c != nil && c.State == "error"
}

func (a *app) voiceMarkFor(t *tab) bool {
	if t == nil || a.voice.origin != t {
		return false
	}
	c := a.voiceCapture()
	if c == nil || c.Kind == "test" || c.Target == "test" {
		return false
	}
	return voiceIsActive(c) || c.State == "error"
}

func (a *app) voiceCommand(t *tab, payload map[string]any) error {
	if t == nil || t.channel == "" {
		return errors.New(local("标签尚未连接", "the tab is not connected yet"))
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	a.voiceSerial++
	// Zero padding keeps lexical command order equal to send order past 9.
	path := fmt.Sprintf("%s.vcmd.%010d", t.channel, a.voiceSerial)
	return writeControl(path, b)
}

func (a *app) voiceReset() {
	a.voice = voiceRuntime{}
	a.dirty = true
	a.barDirty = true
}

func (a *app) voiceDismissError() {
	if origin := a.voice.origin; origin != nil && a.voice.id != "" {
		_ = a.voiceCommand(origin, map[string]any{"op": "dismiss", "id": a.voice.id})
	}
	a.voiceReset()
}

func (a *app) voiceCancel() {
	if origin := a.voice.origin; origin != nil && a.voice.id != "" && origin.channel != "" {
		_ = a.voiceCommand(origin, map[string]any{"op": "cancel", "id": a.voice.id})
	}
	a.voiceReset()
}

func (a *app) voiceStop() {
	c := a.voiceCapture()
	if c == nil || !voiceIsActive(c) || c.State == "transcribing" {
		return
	}
	if origin := a.voice.origin; origin != nil {
		_ = a.voiceCommand(origin, map[string]any{"op": "stop", "id": a.voice.id})
	}
}

func (a *app) voiceStart(k press) bool {
	t := a.active
	now := time.Now()
	if t == nil || t.channel == "" || t.dormant {
		a.alert(local("语音输入尚未就绪", "Voice input is not ready yet"))
		return true
	}
	target, child, route := "parent", "", ""
	if a.subviewActive(t) {
		sub := subByID(t.subs.data, t.subs.view)
		if sub != nil {
			if sub.Prompt != nil {
				a.alert(local("请先处理子会话请求，再开始语音输入", "Resolve the subsession request before recording"))
				return true
			}
			target, child = "child", sub.ID
			route = sub.Name
			if route == "" {
				route = sub.ID
			}
		}
	}
	if t.waiting || t.asking {
		a.alert(local("请先处理等待中的请求，再开始语音输入", "Resolve the pending request before recording"))
		return true
	}
	model := a.settings.voice.Model
	if !slices.Contains(voiceModels, model) {
		model = defaultVoiceModel
	}
	key := a.settings.voice.chord().String()
	a.voiceSerial++
	id := fmt.Sprintf("v%d", a.voiceSerial)
	trigger := a.settings.voice.Trigger
	if trigger != "tap" && trigger != "hold" {
		trigger = "both"
	}
	// A terminal without key release records cannot implement hold-to-talk.
	// It falls back to press-to-toggle so a tap can never stay stuck recording.
	if trigger == "hold" && k.vk == 0 {
		trigger = "tap"
	}
	mode := "tap"
	if trigger == "hold" {
		mode = "hold"
	}
	rules := append([]voiceRule{}, a.settings.voice.Dictionary...)
	payload := map[string]any{
		"op":       "start",
		"id":       id,
		"kind":     "dictate",
		"target":   target,
		"route":    route,
		"model":    model,
		"language": a.settings.voice.Language,
		"rules":    rules,
		"preview":  a.settings.voice.Preview,
		"keyLabel": key,
	}
	if err := a.voiceCommand(t, payload); err != nil {
		a.alert(local("无法启动语音输入：", "Could not start voice input: ") + err.Error())
		return true
	}
	a.voice = voiceRuntime{
		origin: t, id: id, target: target, child: child, route: route, keyLabel: key,
		session: t.id, startedAt: now, pressTrigger: trigger,
		capture: &voiceCapture{
			ID: id, Kind: "dictate", Target: target, Route: route, State: "starting",
			Model: model, Language: a.settings.voice.Language, KeyLabel: key, Mode: mode,
			Preview: a.settings.voice.Preview,
		},
		pressDown: k.vk != 0, pressStart: true, pressVK: k.vk, pressAt: now,
	}
	if trigger == "hold" {
		a.voice.pressHold = true
		_ = a.voiceCommand(t, map[string]any{"op": "hold", "id": id})
	}
	a.dirty, a.barDirty = true, true
	return true
}

func (a *app) voiceStopFromKey(k press) {
	a.voice.pressDown = k.vk != 0
	a.voice.pressVK = k.vk
	a.voice.pressStart = false
	a.voice.pressHold = false
	a.voice.pressAt = time.Now()
	a.voiceStop()
}

// voiceKey handles the voice shortcut and keeps typing out of the bound tab
// while a recording is active. It never touches prompts, Settings or editors.
func (a *app) voiceKey(k press) bool {
	if a.page != nil || a.pasting || a.shown != nil || a.activePrompt() != nil {
		return false
	}
	if a.side.open && a.side.width == a.total {
		return false
	}
	if a.active == nil || a.active.vt == nil {
		return false
	}
	c, one := readChord(k.seq)
	active := a.voiceActive()
	errorShown := a.voiceErrorShown()
	if isEsc(k.seq) {
		if active {
			a.voiceCancel()
			return true
		}
		if errorShown && a.active == a.voice.origin {
			a.voiceDismissError()
			return true
		}
		return false
	}
	if !a.settings.voice.Enabled && !active && !errorShown {
		return false
	}
	if one && c == a.settings.voice.chord() {
		if active {
			if a.voice.pressDown && k.vk != 0 && a.voice.pressVK == k.vk {
				return true // key repeat of the starting press
			}
			if cur := a.voiceCapture(); cur != nil && cur.State != "transcribing" {
				a.voiceStopFromKey(k)
			}
			return true
		}
		if errorShown {
			a.voiceDismissError()
		}
		if a.active.vt.IsAltScreen() {
			return false
		}
		return a.voiceStart(k)
	}
	if active {
		if a.voice.pressDown && k.vk != 0 && a.voice.pressVK == k.vk {
			return true
		}
		if a.active == a.voice.origin {
			return true // the bound input ignores edits until the capture settles
		}
	}
	return false
}

func (a *app) voiceKeyUp(vk int) bool {
	if !a.voice.pressDown || a.voice.pressVK != vk {
		return false
	}
	a.voice.pressDown = false
	started := a.voice.pressStart
	a.voice.pressStart = false
	if !started || !a.voiceActive() {
		return true
	}
	// both: held past the threshold is hold-to-talk; a short press toggles.
	// hold: any release finishes. tap: release never stops.
	if a.voice.pressTrigger == "both" && a.voice.pressHold || a.voice.pressTrigger == "hold" {
		a.voiceStop()
	}
	return true
}

func (a *app) voiceTick(now time.Time) {
	if a.voice.origin == nil {
		return
	}
	origin := a.voice.origin
	if !slices.Contains(a.tabs, origin) || origin.channel == "" || origin.dormant {
		a.voiceReset()
		return
	}
	if a.voiceActive() && a.voice.session != "" && origin.id != a.voice.session {
		a.voiceCancel()
		a.alert(local("会话已切换，本次录音已取消", "The conversation changed; recording cancelled"))
		return
	}
	c := a.voiceCapture()
	if voiceIsActive(c) && a.voice.target == "child" {
		if sub := subByID(origin.subs.data, a.voice.child); sub == nil {
			a.voiceCancel()
			a.alert(local("目标子会话已结束，已取消语音输入", "The target subsession ended; voice input cancelled"))
			return
		}
	}
	if a.voice.pressDown && a.voice.pressStart && !a.voice.pressHold && a.voice.pressVK != 0 &&
		a.voice.pressTrigger == "both" && voiceIsActive(c) && now.Sub(a.voice.pressAt) >= voiceHoldThreshold {
		a.voice.pressHold = true
		a.voice.capture.Mode = "hold"
		_ = a.voiceCommand(origin, map[string]any{"op": "hold", "id": a.voice.id})
		a.dirty = true
	}
	if c != nil && c.State == "error" && !a.voice.errorAt.IsZero() && now.Sub(a.voice.errorAt) > voiceErrorLinger {
		a.voiceDismissError()
	}
}

func (a *app) voiceDropTab(t *tab) {
	if t != nil && a.voice.origin == t {
		if a.voiceActive() {
			_ = a.voiceCommand(t, map[string]any{"op": "cancel", "id": a.voice.id})
		}
		a.voiceReset()
	}
}

// pollVoices reads the latest extension snapshot for each live tab.
func (a *app) pollVoices() {
	for _, t := range a.tabs {
		if t == nil || t.channel == "" || t.dormant {
			continue
		}
		b, err := os.ReadFile(t.channel + ".voice")
		if err != nil {
			continue
		}
		raw := string(b)
		if raw == t.voice.raw {
			continue
		}
		var snap voiceSnapshot
		if json.Unmarshal(b, &snap) != nil || snap.V != 1 {
			continue
		}
		t.voice.raw, t.voice.snap = raw, snap
		if t == a.active && a.page != nil && a.page.group == settingsVoiceGroup {
			if d := a.page.cacheEditor; d != nil && d.request != "" && snap.Cache != nil && snap.Cache.Request == d.request {
				if snap.Cache.Code != "" {
					d.request, d.message, d.original = "", clean(snap.Cache.Detail), snap.Cache.Path
				} else {
					a.page.cacheEditor = nil
					a.page.message = local("缓存位置已更新", "Cache location updated")
				}
			}
			a.dirty = true
		}
		if t == a.voice.origin {
			a.voiceSnapshotUpdate(t, &snap)
		}
	}
	if a.voice.origin != nil {
		a.voiceTick(time.Now())
	}
}

func (a *app) voiceSnapshotUpdate(t *tab, snap *voiceSnapshot) {
	c := snap.Capture
	if c == nil || c.ID != a.voice.id {
		return
	}
	cp := *c
	if c.Levels != nil {
		cp.Levels = append([]float64(nil), c.Levels...)
	}
	if a.voice.pressHold && cp.State == "recording" && cp.Mode == "" {
		cp.Mode = "hold"
	}
	if cp.State == "error" && a.voice.errorAt.IsZero() {
		a.voice.errorAt = time.Now()
	}
	a.voice.capture = &cp
	if t == a.active || a.page != nil {
		a.dirty = true
	}
	switch cp.State {
	case "done":
		if a.voice.handled == cp.ID {
			return
		}
		a.voice.handled = cp.ID
		a.voiceFinishDictation(t, &cp)
	case "cancelled":
		if a.voice.handled == cp.ID {
			return
		}
		a.voice.handled = cp.ID
		a.voiceReset()
	}
}

func voiceNeedsSpace(current, next string) bool {
	ascii := func(r rune) bool { return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }
	last := []rune(current)
	first := []rune(next)
	return len(last) > 0 && len(first) > 0 && ascii(last[len(last)-1]) && ascii(first[0])
}

func (a *app) voiceInsertChildDraft(t *tab, child, text string) bool {
	if t == nil || child == "" || text == "" || t.id != a.voice.session {
		return false
	}
	if subByID(t.subs.data, child) == nil {
		return false
	}
	if t.subs.drafts == nil {
		t.subs.drafts = map[string]string{}
	}
	cur := t.subs.drafts[child]
	add := text
	if voiceNeedsSpace(cur, add) {
		add = " " + add
	}
	t.subs.drafts[child] = cur + add
	t.subs.follow = true
	if t == a.active {
		a.dirty = true
	}
	return true
}

func (a *app) voiceFinishDictation(t *tab, c *voiceCapture) {
	id, child := a.voice.id, a.voice.child
	// A completion snapshot can arrive in the same poll that observes a
	// session switch, before voiceTick has a chance to cancel the capture.
	autoSend := a.settings.voice.AutoSend && a.active == t && t.id == a.voice.session &&
		a.activePrompt() == nil && a.page == nil && a.shown == nil && !a.pasting &&
		a.rename == nil && a.menu == nil && a.switcher == nil && a.find == nil &&
		!(a.side.open && (a.side.focus || a.side.width == a.total)) &&
		!t.waiting && !t.asking && t.vt != nil && !t.vt.IsAltScreen()
	switch c.Target {
	case "child":
		inserted := a.voiceInsertChildDraft(t, child, c.FinalText)
		if !inserted {
			a.alert(local("目标子会话已不存在，语音未插入", "The target subsession is gone; voice text was not inserted"))
			break
		}
		if autoSend && t.subs.view == child && t.channel != "" {
			if sub := subByID(t.subs.data, child); sub != nil && sub.Prompt == nil {
				a.subSubmitDraft(t, sub)
			}
		}
	case "parent":
		if c.Inserted && autoSend && !a.subviewActive(t) {
			a.deliver(t, press{seq: []byte("\r")})
		}
	}
	_ = a.voiceCommand(t, map[string]any{"op": "dismiss", "id": id})
	a.voiceReset()
}

func voiceTime(ms int64) string {
	s := max(0, ms/1000)
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

func voiceWave(levels []float64) string {
	wave := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for i := 0; i < 12; i++ {
		v := 0.0
		if i < len(levels) {
			v = min(1, max(0, levels[i]))
		}
		b.WriteRune(wave[int(v*float64(len(wave)-1)+0.5)])
	}
	return b.String()
}

func voiceErrorText(c *voiceCapture, en bool) string {
	if c == nil {
		return ""
	}
	label := voiceModelLabel(c.Model)
	var text string
	switch c.Code {
	case "model_missing":
		if en {
			text = label + " is not downloaded. Download it in Settings."
		} else {
			text = "尚未下载 " + label + " · 在设置中下载"
		}
	case "mic_unavailable":
		text = local("无法打开麦克风", "Microphone unavailable")
	case "mic_denied":
		text = local("麦克风权限被拒绝", "Microphone permission was denied")
	case "worker_unavailable":
		text = local("本地语音识别进程不可用", "The local speech worker is unavailable")
	case "no_speech":
		text = local("没有检测到语音", "No speech detected")
	case "decode_failed":
		text = local("识别失败", "Could not transcribe the recording")
	case "session_changed":
		text = local("会话已切换，本次录音已取消", "The conversation changed; recording discarded")
	case "busy":
		text = local("语音输入正忙", "Voice input is busy")
	case "unsupported_host":
		text = local("当前 OMP 不支持本地语音输入", "This OMP version does not expose local speech input")
	case "invalid_model":
		text = local("不支持的语音模型", "Unsupported speech model")
	case "insert_failed":
		text = local("无法写入输入框", "Could not insert into the composer")
	default:
		if c.Detail != "" {
			text = clean(c.Detail)
		} else {
			text = local("语音输入不可用", "Voice input unavailable")
		}
	}
	return text
}

type voiceTextRun struct {
	text  string
	style string
}

// voicePreviewLines wraps the confirmed and pending preview, keeping only the
// last few rows so the live edge stays visible.
func voicePreviewLines(confirmed, pending string, width, maxLines int) []subLine {
	if width < 1 || maxLines < 1 {
		return nil
	}
	runs := []voiceTextRun{{confirmed, subBright}, {pending, subDim}}
	var rows [][]subSeg
	var cur []subSeg
	used, lastStyle := 0, ""
	flush := func() {
		if len(cur) > 0 {
			rows = append(rows, cur)
			cur = nil
			used, lastStyle = 0, ""
		}
	}
	for _, run := range runs {
		for _, r := range run.text {
			if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
				continue
			}
			if used == 0 && unicode.IsSpace(r) {
				continue
			}
			part := string(r)
			w := ansi.StringWidth(part)
			if used+w > width && used > 0 {
				flush()
				if unicode.IsSpace(r) {
					continue
				}
			}
			if n := len(cur); n > 0 && lastStyle == run.style {
				seg := &cur[n-1]
				seg.plain += part
				seg.raw = run.style + seg.plain + reset
			} else {
				cur = append(cur, subSeg{raw: run.style + part + reset, plain: part})
				lastStyle = run.style
			}
			used += w
		}
	}
	flush()
	if len(rows) == 0 {
		return nil
	}
	if len(rows) > maxLines {
		rows = rows[len(rows)-maxLines:]
	}
	out := make([]subLine, 0, len(rows))
	for _, row := range rows {
		line := subSegs(append([]subSeg{subPlainSeg("  ", "")}, row...), 0)
		out = append(out, line)
	}
	return out
}

// voiceBarLines draws the launcher-owned voice bar for the child view. In the
// parent view the extension paints the same state as an OMP widget.
func (a *app) voiceBarLines(t *tab, w int, now time.Time) []subLine {
	if t == nil || a.voice.origin != t {
		return nil
	}
	c := a.voiceCapture()
	if c == nil || c.Kind == "test" || c.Target == "test" || c.State == "done" || c.State == "cancelled" {
		return nil
	}
	en := uiLanguage == "en"
	label, color, glyph := "", accent, "◌"
	switch c.State {
	case "starting":
		if en {
			label = "Starting…"
		} else {
			label = "正在启动…"
		}
	case "recording":
		label, color, glyph = local("正在听", "Listening"), subGreen, "●"
	case "transcribing":
		if en {
			label = "Transcribing…"
		} else {
			label = "正在识别…"
		}
	case "error":
		label, color, glyph = local("语音输入不可用", "Voice input unavailable"), subRed, "!"
	default:
		return nil
	}
	key := a.voice.keyLabel
	if key == "" {
		key = a.settings.voice.chord().String()
	}
	hint := local("Esc 取消", "Esc cancel")
	switch c.State {
	case "error":
		hint = local("Esc 关闭", "Esc dismiss")
	case "recording":
		if c.Mode == "hold" {
			hint = local("松开 "+key+" 结束 · Esc 取消", "Release "+key+" to finish · Esc cancels")
		} else {
			hint = local("再按 "+key+" 结束 · Esc 取消", key+" again to finish · Esc cancels")
		}
	}
	left := []subSeg{
		subPlainSeg(" "+glyph+" ", color),
		subPlainSeg(label, subBright),
	}
	route := clean(a.voice.route)
	if a.voice.target == "child" {
		if route == "" {
			route = a.voice.child
		}
		left = append(left, subPlainSeg("  → "+cut(route, 24), subDim))
	} else if a.voice.target == "parent" {
		left = append(left, subPlainSeg(local("  → 主会话", "  → main chat"), subDim))
	}
	if c.State == "recording" || c.State == "transcribing" {
		elapsed := c.ElapsedMs
		if c.State == "recording" && !a.voice.startedAt.IsZero() && c.ElapsedMs == 0 {
			elapsed = now.Sub(a.voice.startedAt).Milliseconds()
		}
		left = append(left, subPlainSeg("  "+voiceTime(elapsed), muted))
	}
	if c.State == "recording" {
		left = append(left, subPlainSeg("  "+voiceWave(c.Levels), color))
	}
	flex := 2
	if len(left) <= flex {
		flex = len(left) - 1
	}
	lines := []subLine{subBetween(left, []subSeg{subPlainSeg(hint+" ", subDim)}, flex, w)}
	if c.State == "error" {
		msg := voiceErrorText(c, en)
		lines = append(lines, subLine{
			raw:   "   " + subRed + cut(msg, max(1, w-4)) + reset,
			plain: "   " + cut(msg, max(1, w-4)),
		})
		if c.Detail != "" {
			lines = append(lines, subLine{
				raw:   "   " + subDim + cut(clean(c.Detail), max(1, w-4)) + reset,
				plain: "   " + cut(clean(c.Detail), max(1, w-4)),
			})
		}
	}
	if c.State != "error" && c.Preview {
		preview := voicePreviewLines(c.Confirmed, c.Pending, max(1, w-2), 3)
		if len(preview) > 0 {
			lines = append(lines, preview...)
		} else if c.State == "recording" {
			text := local("开始说话…", "Speak now…")
			lines = append(lines, subLine{raw: "  " + subDim + text + reset, plain: "  " + text})
		}
	}
	return lines
}
