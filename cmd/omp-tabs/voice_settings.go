package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	settingsVoiceGroup    = 2
	settingsShortcutGroup = 3
)

var voiceModelLabels = map[string]string{
	"whisper-large-v3-turbo": "Whisper Large V3 Turbo",
	"whisper-small":          "Whisper Small",
	"whisper-base":           "Whisper Base",
}

var voiceModelSizes = map[string]string{
	"whisper-large-v3-turbo": "727 MiB",
	"whisper-small":          "190 MB",
	"whisper-base":           "60 MB",
}

func voiceModelLabel(model string) string {
	if label, ok := voiceModelLabels[model]; ok {
		return label
	}
	return model
}

func voiceModelDesc(model string) string {
	label := voiceModelLabel(model)
	switch model {
	case "whisper-large-v3-turbo":
		return label + local(" 支持中文、英文等 99 种语言，准确率最高。", " Supports 99 languages including Chinese and English with the best accuracy.")
	case "whisper-small":
		return label + local(" 速度与准确率均衡，适合日常中英文听写。", " Balanced speed and accuracy for everyday dictation.")
	case "whisper-base":
		return label + local(" 最快最小，准确率较低，适合低配置设备。", " Fastest and smallest, with lower accuracy for modest machines.")
	}
	return label
}

func voiceBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func voiceShortBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (a *app) voiceRequestStatus() {
	t := a.active
	if t == nil || t.channel == "" || t.dormant {
		return
	}
	_ = a.voiceCommand(t, map[string]any{"op": "status", "model": a.settings.voice.Model})
}

func (a *app) voiceStatusSnap() voiceSnapshot {
	if a.active == nil {
		return voiceSnapshot{}
	}
	return a.active.voice.snap
}

func (a *app) voiceModelStatus(snap voiceSnapshot, model string) (string, string) {
	if dl := snap.Download; dl != nil && dl.Model == model {
		switch dl.State {
		case "downloading":
			text := fmt.Sprintf(local("下载中 %d%%", "Downloading %d%%"), dl.Percent)
			if dl.Total > 0 {
				text += fmt.Sprintf(" · %s / %s", voiceShortBytes(dl.Loaded), voiceShortBytes(dl.Total))
			}
			if f := clean(dl.File); f != "" {
				text += " · " + f
			}
			return text, local("模型下载到本机缓存。取消会保留已下载分片，稍后可继续。", "Downloading into the local cache. Cancelling keeps downloaded parts for later.")
		case "error":
			text := local("下载失败", "Download failed")
			if dl.Code == "unsupported_host" {
				text = local("本地语音依赖不可用", "Local speech support unavailable")
			}
			if d := clean(dl.Detail); d != "" {
				text += " · " + d
			}
			return text, local("检查网络或 OMP 的本地语音组件后重试。", "Check the network or OMP's local speech component and retry.")
		case "cancelled":
			return local("已取消下载", "Download cancelled"), local("模型尚未下载。随时可以重新开始，已下载的分片会保留。", "The model is not downloaded. Start again later; downloaded parts are kept.")
		}
	}
	cache := snap.Cache
	if cache == nil || cache.Model != model || cache.CheckedAt == 0 {
		return local("正在检查…", "Checking…"), local("正在读取本机模型缓存和实际磁盘占用。", "Reading the local model cache and disk usage.")
	}
	if cache.Code == "unsupported_host" {
		return local("本地语音不可用", "Local speech unavailable"), local("OMP 的本地语音模块不可用：", "OMP's local speech module is unavailable: ") + clean(cache.Detail)
	}
	desc := voiceModelDesc(model)
	if cache.Cached {
		return local("已下载", "Downloaded") + " · " + voiceBytes(cache.Bytes), desc + local(" 占用来自本机缓存目录的实际磁盘大小。", " Disk usage is measured from the local cache directory.")
	}
	return local("未下载", "Not downloaded") + " · " + local("约 ", "~") + voiceModelSizes[model], desc + local(" 不会自动下载；下载一次后保存在本机，可离线使用。", " Nothing downloads automatically; once cached it works offline.")
}

func voiceRuleCount(n int) string {
	if uiLanguage == "zh" {
		return fmt.Sprintf("%d 条规则 ›", n)
	}
	if n == 1 {
		return "1 rule ›"
	}
	return fmt.Sprintf("%d rules ›", n)
}

func (a *app) voicePreferences(onOff func(bool) string) []preference {
	s := a.settings.voice
	var rows []preference
	choice := func(section, name, label, help, value string, options ...string) {
		rows = append(rows, preference{section: section, name: name, label: label, help: help, value: value, options: options})
	}
	choice("voice", "enabled", local("启用语音输入", "Voice input"), local("按语音快捷键开始本地识别。关闭时不占用按键，也不会打开麦克风。", "Use the voice shortcut for local transcription. Off leaves the key alone and never opens the microphone."), onOff(s.Enabled), "off", "on")
	rows = append(rows, preference{
		section: "voice", name: "key", kind: "keycap", label: local("语音快捷键", "Voice shortcut"), value: s.Key,
		help: local("Enter 修改快捷键，需带 Alt、Ctrl 或 Super。默认 Alt+X；短按切换，按住说话。", "Enter changes it. It needs Alt, Ctrl or Super. Default Alt+X: short press toggles, holding talks."),
	})
	choice("voice", "trigger", local("按键方式", "Key behavior"), local("短按切换、长按说话，或只用按住说话。没有按键释放事件的终端会自动使用短按切换。", "Short press toggles, long press holds, or hold only. Terminals without key release events always toggle."), s.Trigger, "both", "tap", "hold")
	choice("voice", "model", local("本地模型", "Local model"), local("语音始终在本机识别，不会回退到云端。切换模型后可下载对应文件。", "Speech is always recognized on this machine, with no cloud fallback. Download the selected model separately."), s.Model, voiceModels...)
	choice("voice", "language", local("识别语言", "Language"), local("指定中文或英文通常更稳定；自动检测在较短语句上可能偏差。", "Choosing Chinese or English is usually more stable; auto detection can guess wrong on short phrases."), s.Language, "zh", "auto", "en")
	choice("voice", "preview", local("实时预览", "Live preview"), local("录音时在输入框上方显示波形、已确认文本和未确认预览。", "Show the waveform, confirmed text and volatile preview above the composer while recording."), onOff(s.Preview), "off", "on")
	choice("voice", "autoSend", local("识别后自动发送", "Auto-send after recognition"), local("默认只写入输入框或子会话草稿，不自动发送。目标视图离开前台时仍只写入草稿。", "Off inserts into the composer or subsession draft without sending. Background targets only keep the draft even when on."), onOff(s.AutoSend), "off", "on")

	snap := a.voiceStatusSnap()
	model := s.Model
	status, statusHelp := a.voiceModelStatus(snap, model)
	rows = append(rows, preference{kind: "info", name: "modelStatus", label: local("模型状态", "Model status"), value: status, help: statusHelp})
	dl := snap.Download
	downloadActive := dl != nil && dl.Model == model && dl.State == "downloading"
	cache := snap.Cache
	cached := cache != nil && cache.Model == model && cache.CheckedAt != 0 && cache.Cached
	switch {
	case downloadActive:
		rows = append(rows, preference{kind: "action", name: "download", label: local("取消下载", "Cancel download"), value: fmt.Sprintf("%d%% ›", dl.Percent), help: local("停止下载并保留已下载的分片。不会删除其他已缓存模型。", "Stop downloading and keep partial files. Other cached models are untouched.")})
	case cached:
		rows = append(rows, preference{kind: "action", name: "download", label: local("模型下载", "Model download"), value: local("已下载", "Downloaded"), help: local("该模型已在本地缓存中，无需重复下载。", "This model is already cached locally; no download is needed.")})
	default:
		rows = append(rows, preference{kind: "action", name: "download", label: local("下载模型", "Download model"), value: local("开始 ›", "Start ›"), help: local("把所选模型下载到本机缓存并显示进度。只有按下这里才会下载，语音过程不会访问云端。", "Download the selected model into the local cache with progress. Only this action downloads; speech never goes to the cloud.")})
	}
	pathValue, cacheHelp := "—", local("检查模型状态后显示本机缓存目录与实际磁盘占用。", "The local cache path and disk usage appear after checking the model.")
	if cache != nil && cache.Model == model && cache.CheckedAt != 0 && cache.Path != "" {
		pathValue = cache.Path
		cacheHelp = local("Enter 修改 · ", "Enter to edit · ") + voiceBytes(cache.Bytes) + " · " + cache.Path
	}
	rows = append(rows, preference{kind: "action", name: "cachePath", label: local("缓存位置", "Cache location"), value: pathValue, help: cacheHelp})
	rows = append(rows, preference{kind: "info", name: "device", label: local("推理设备", "Device"), value: local("跟随 OMP 设置", "Follows OMP"), help: local("默认使用 CPU；OMP 会按其本地模型设置选择设备或回退到 CPU。语音输入不修改 OMP 配置。", "CPU by default; OMP selects the device from its local model settings and falls back to CPU when needed. Voice input never edits OMP settings.")})
	rows = append(rows, preference{kind: "action", name: "dictionary", label: local("项目术语词典", "Dictionary"), value: voiceRuleCount(len(s.Dictionary)), help: local("识别结果按固定规则替换，不送入模型改写；不区分大小写，长词优先，只替换一次。Enter 打开编辑器。", "Deterministic replacements after recognition, never sent to a model. Case-insensitive, longest match first, single pass. Enter opens the editor.")})
	rows = append(rows, preference{kind: "action", name: "micTest", label: local("麦克风测试", "Microphone test"), value: local("开始 ›", "Start ›"), help: local("录制约 5 秒并显示识别结果，不会提交或写入任何草稿、输入框。", "Records for about 5 seconds and shows the result without submitting or touching any draft or composer.")})
	return rows
}

func (a *app) bindVoiceKey(c chord) {
	p := a.page
	if _, err := parseChord(c.String()); err != nil {
		p.message = clean(err.Error())
		return
	}
	if c.mods&(altMod|ctrlMod|superMod) == 0 {
		p.message = local("语音快捷键需要 Alt、Ctrl 或 Super 组合键", "Voice shortcut needs Alt, Ctrl or Super")
		return
	}
	if _, taken := a.shortcuts().actions[c]; taken {
		p.message = fmt.Sprintf(local("%s 已被其他快捷键占用，换一个组合", "%s is already bound to another shortcut. Try another combination."), c)
		return
	}
	a.changePreference(preference{section: "voice", name: "key", kind: "keycap"}, c.String())
}

func (a *app) voiceAction(name string) {
	p := a.page
	t := a.active
	if p == nil {
		return
	}
	p.message = ""
	switch name {
	case "cachePath":
		snap := a.voiceStatusSnap()
		c := snap.Cache
		if a.voiceActive() || snap.Download != nil && snap.Download.State == "downloading" {
			p.message = local("请先结束录音或下载", "Finish recording or downloading first")
			return
		}
		if c == nil || c.Path == "" || c.Model != a.settings.voice.Model {
			a.voiceRequestStatus()
			p.message = local("正在获取缓存目录，请稍后再试", "Checking cache location. Try again shortly.")
			return
		}
		p.cacheEditor = &voiceCacheEditor{tab: t, model: c.Model, original: c.Path, input: c.Path}
	case "download":
		if t == nil || t.channel == "" || t.dormant {
			p.message = local("当前标签尚未就绪", "The active tab is not ready")
			return
		}
		snap := a.voiceStatusSnap()
		model := a.settings.voice.Model
		if dl := snap.Download; dl != nil && dl.Model == model && dl.State == "downloading" {
			if err := a.voiceCommand(t, map[string]any{"op": "cancel_download"}); err != nil {
				p.message = clean(err.Error())
			}
			return
		}
		if cache := snap.Cache; cache != nil && cache.Model == model && cache.CheckedAt != 0 && cache.Cached {
			p.message = local("模型已下载，无需重复下载", "The model is already downloaded")
			return
		}
		if !slices.Contains(voiceModels, model) {
			model = defaultVoiceModel
		}
		if err := a.voiceCommand(t, map[string]any{"op": "download", "model": model}); err != nil {
			p.message = local("无法开始下载：", "Could not start download: ") + clean(err.Error())
		}
	case "dictionary":
		rows := append([]voiceRule{}, a.settings.voice.Dictionary...)
		p.dict = &voiceDictEditor{rows: rows, original: -1}
	case "micTest":
		a.startVoiceTest()
	}
}

// --- microphone test overlay ------------------------------------------------

type voiceDictEditor struct {
	rows             []voiceRule
	index, top       int
	editing          bool
	field            int // 0 source, 1 replacement
	input, from, msg string
	original         int // -1 for a new rule
}

func (a *app) voiceTestCapture(p *settingsPage) *voiceCapture {
	if p == nil || p.testID == "" || a.active == nil {
		return nil
	}
	c := a.active.voice.snap.Capture
	if c == nil || c.ID != p.testID {
		return nil
	}
	return c
}

func (a *app) startVoiceTest() {
	p := a.page
	t := a.active
	if p == nil {
		return
	}
	if t == nil || t.channel == "" || t.dormant {
		p.message = local("当前标签尚未就绪", "The active tab is not ready")
		return
	}
	model := a.settings.voice.Model
	if !slices.Contains(voiceModels, model) {
		model = defaultVoiceModel
	}
	snap := a.voiceStatusSnap()
	if cache := snap.Cache; cache != nil && cache.Model == model && cache.CheckedAt != 0 && !cache.Cached {
		if cache.Code == "unsupported_host" {
			p.message = local("本地语音依赖不可用", "Local speech support is unavailable")
		} else {
			p.message = local("请先下载所选模型，再测试麦克风", "Download the selected model before testing the microphone")
		}
		return
	}
	a.voiceSerial++
	id := fmt.Sprintf("t%d", a.voiceSerial)
	rules := append([]voiceRule{}, a.settings.voice.Dictionary...)
	payload := map[string]any{
		"op": "start", "id": id, "kind": "test", "target": "test", "route": "",
		"model": model, "language": a.settings.voice.Language, "rules": rules,
		"preview": true, "keyLabel": "", "testMs": 5000,
	}
	if err := a.voiceCommand(t, payload); err != nil {
		p.message = local("无法开始麦克风测试：", "Could not start the microphone test: ") + clean(err.Error())
		return
	}
	p.testID, p.message = id, ""
}

func (a *app) closeVoiceTest() {
	p := a.page
	if p == nil || p.testID == "" {
		return
	}
	if t := a.active; t != nil && t.channel != "" {
		_ = a.voiceCommand(t, map[string]any{"op": "cancel", "id": p.testID})
		_ = a.voiceCommand(t, map[string]any{"op": "dismiss", "id": p.testID})
	}
	p.testID = ""
	a.dirty = true
}

func (a *app) voiceCloseOverlays() {
	p := a.page
	if p == nil {
		return
	}
	if p.testID != "" {
		a.closeVoiceTest()
	}
	p.dict = nil
}

func (a *app) voiceTestKey(k press) bool {
	p := a.page
	if p == nil || p.testID == "" {
		return false
	}
	if a.pasting {
		return true
	}
	if isEsc(k.seq) {
		a.closeVoiceTest()
		return true
	}
	c := a.voiceTestCapture(p)
	if c == nil {
		return true
	}
	ch, one := readChord(k.seq)
	switch c.State {
	case "starting", "recording":
		if one && ch.key == keyEnter && ch.mods == 0 && a.active != nil {
			_ = a.voiceCommand(a.active, map[string]any{"op": "stop", "id": p.testID})
		}
	case "done", "error", "cancelled":
		if one && (ch.key == keyEnter || ch.key == keySpace) && ch.mods == 0 {
			a.closeVoiceTest()
		}
	}
	return true
}

func (a *app) settingsTabsLine(w, group int) string {
	var tabs string
	for i, name := range settingsGroups {
		style := muted
		if i == group {
			style = selectedBG + accent
		}
		tabs += style + fillLine(" "+name, (i+1)*w/len(settingsGroups)-i*w/len(settingsGroups)) + reset
	}
	return tabs
}

func (a *app) voiceTestRows() []string {
	p := a.page
	lines := make([]string, a.h)
	left, w, top, h := a.settingsLayout()
	put := func(y int, s string) {
		if y >= 0 && y < a.h {
			lines[y] = strings.Repeat(" ", left) + cut(s, w) + reset
		}
	}
	if w < 32 || a.h < 6 {
		put(0, accent+local("语音设置 · Esc 返回", "Voice settings · Esc"))
		put(1, muted+local("请放大窗口", "Enlarge window"))
		return lines
	}
	put(0, pale+"\x1b[1m"+fillLine(" OMP Tabs  /  "+local("语音输入", "Voice")+"  /  "+local("麦克风测试", "Microphone test"), w-8)+reset+muted+"Esc  ×")
	put(1, a.settingsTabsLine(w, settingsVoiceGroup))
	en := uiLanguage == "en"
	c := a.voiceTestCapture(p)
	var content []string
	keys, help := "", ""
	if c == nil {
		content = append(content, accent+local(" ◌ 正在启动麦克风测试…", " ◌ Starting microphone test…")+reset)
		keys = local(" Esc 取消并返回", " Esc cancel and return")
		help = local("测试只显示识别结果，不会写入草稿或提交。", "The test only shows the result; it never edits a draft or submits.")
	} else {
		status := ""
		switch c.State {
		case "starting":
			status = accent + local(" ◌ 正在启动…", " ◌ Starting…") + reset
		case "recording":
			status = subGreen + " ● " + local("正在听", "Listening") + "  " + voiceTime(c.ElapsedMs) + "  " + voiceWave(c.Levels) + reset
		case "transcribing":
			status = accent + " ◌ " + local("正在识别…", "Transcribing…") + "  " + voiceTime(c.ElapsedMs) + reset
		case "done":
			status = subGreen + local(" ✓ 测试完成", " ✓ Test complete") + reset
		case "error":
			status = subRed + " ! " + voiceErrorText(c, en) + reset
		case "cancelled":
			status = subAmber + local(" 已取消", " Cancelled") + reset
		}
		content = append(content, status)
		if c.State == "error" && c.Detail != "" {
			for _, line := range subWrap(clean(c.Detail), max(10, w-4)) {
				content = append(content, "   "+subDim+line+reset)
			}
		}
		if c.State == "recording" || c.State == "transcribing" {
			if preview := voicePreviewLines(c.Confirmed, c.Pending, max(1, w-2), 3); len(preview) > 0 {
				content = append(content, "")
				for _, line := range preview {
					content = append(content, line.raw)
				}
			}
		}
		if c.State == "done" {
			content = append(content, "")
			content = append(content, muted+local(" 识别结果", " Result")+reset)
			text := c.FinalText
			if text == "" {
				text = c.RawText
			}
			wrapped := subWrap(text, max(10, w-6))
			if len(wrapped) > 5 {
				wrapped = append(wrapped[:5], "…")
			}
			for _, line := range wrapped {
				content = append(content, "  "+subBright+line+reset)
			}
			if c.RawText != "" && c.RawText != c.FinalText {
				content = append(content, "")
				content = append(content, muted+local(" 原始识别", " Raw recognition")+reset)
				for _, line := range subWrap(c.RawText, max(10, w-6)) {
					content = append(content, "  "+subDim+line+reset)
				}
			}
		}
		switch c.State {
		case "starting", "recording":
			keys = local(" Enter 提前结束 · Esc 取消并返回", " Enter finish early · Esc cancel and return")
			help = local("测试只显示识别结果，不会写入草稿或提交；约 5 秒后自动结束。", "The test only shows the result and never edits a draft or submits. It stops after about 5 seconds.")
		case "transcribing":
			keys = local(" Esc 取消并返回", " Esc cancel and return")
			help = local("正在本地识别，不会回退到云端。", "Recognizing locally, with no cloud fallback.")
		default:
			keys = local(" Enter / Esc 返回语音设置", " Enter / Esc back to Voice settings")
			help = local("测试结果不会写入输入框，也不会发送。", "The test result is never inserted or sent.")
		}
	}
	for i, line := range content {
		if i >= h {
			break
		}
		put(top+i, line)
	}
	bottom := a.h - 3
	put(bottom, muted+" "+help)
	put(bottom+1, accent+keys)
	put(bottom+2, muted+local(" 测试目标：当前标签 · 不写入任何输入框", " Test target: active tab · never inserted"))
	return lines
}

// --- dictionary editor ------------------------------------------------------

func (a *app) voiceSaveDictionary(rows []voiceRule) error {
	value := ""
	if len(rows) > 0 {
		var b strings.Builder
		b.WriteString("{")
		for i, r := range rows {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(strconv.Quote(normalizeVoicePhrase(r.From)))
			b.WriteString(": ")
			b.WriteString(strconv.Quote(strings.TrimSpace(r.To)))
		}
		b.WriteString("}")
		value = b.String()
	}
	if err := saveSetting(a.settingsFile, "voice", "dictionary", value); err != nil {
		return err
	}
	a.reloadSettings(fileStamp(a.settingsFile))
	return nil
}

func (a *app) voiceDictKey(k press) bool {
	p := a.page
	if p == nil || p.dict == nil {
		return false
	}
	d := p.dict
	if a.pasting {
		return true
	}
	c, one := readChord(k.seq)
	if d.editing {
		if isEsc(k.seq) {
			d.editing, d.field, d.original, d.input, d.from, d.msg = false, 0, -1, "", "", ""
			return true
		}
		if one && c.mods == 0 && c.key == keyEnter {
			a.voiceDictCommit(d)
			return true
		}
		if one && c.mods == 0 && c.key == keyBackspace {
			r := []rune(d.input)
			if len(r) > 0 {
				d.input = string(r[:len(r)-1])
			}
			return true
		}
		if one && c.mods == ctrlMod && c.key == 'u' {
			d.input = ""
			return true
		}
		if len(k.seq) > 0 && k.seq[0] == 27 {
			return true
		}
		text := subInputText(string(k.seq))
		if text != "" {
			r := append([]rune(d.input), []rune(text)...)
			if len(r) > 160 {
				r = r[:160]
			}
			d.input = string(r)
		}
		return true
	}
	if isEsc(k.seq) {
		p.dict = nil
		a.dirty = true
		return true
	}
	d.msg = ""
	if !one || c.mods != 0 {
		return true
	}
	switch c.key {
	case keyUp:
		if len(d.rows) > 0 {
			d.index = (d.index + len(d.rows) - 1) % len(d.rows)
		}
	case keyDown:
		if len(d.rows) > 0 {
			d.index = (d.index + 1) % len(d.rows)
		}
	case keyHome:
		d.index = 0
	case keyEnd:
		d.index = max(0, len(d.rows)-1)
	case 'n', 'N', keyInsert:
		d.editing, d.field, d.original, d.input, d.from = true, 0, -1, "", ""
	case keyEnter, 'e', 'E':
		if len(d.rows) > 0 {
			d.index = max(0, min(d.index, len(d.rows)-1))
			d.editing, d.field, d.original = true, 0, d.index
			d.input, d.from = d.rows[d.index].From, d.rows[d.index].From
		} else {
			d.editing, d.field, d.original, d.input, d.from = true, 0, -1, "", ""
		}
	case keyDelete, 'd', 'D':
		if len(d.rows) > 0 {
			d.index = max(0, min(d.index, len(d.rows)-1))
			rows := append([]voiceRule{}, d.rows[:d.index]...)
			rows = append(rows, d.rows[d.index+1:]...)
			if err := a.voiceSaveDictionary(rows); err != nil {
				d.msg = clean(err.Error())
				return true
			}
			d.rows = rows
			d.index = max(0, min(d.index, len(d.rows)-1))
			d.msg = local("已删除规则", "Rule removed")
		}
	}
	return true
}

func (a *app) voiceDictCommit(d *voiceDictEditor) {
	if d.field == 0 {
		from := normalizeVoicePhrase(d.input)
		if from == "" {
			d.msg = local("原文不能为空", "Source cannot be empty")
			return
		}
		d.from = from
		d.field = 1
		d.input = ""
		if d.original >= 0 && d.original < len(d.rows) {
			d.input = d.rows[d.original].To
		}
		d.msg = ""
		return
	}
	to := strings.TrimSpace(d.input)
	from := d.from
	rows := append([]voiceRule{}, d.rows...)
	if d.original >= 0 && d.original < len(rows) {
		dup := -1
		for i, r := range rows {
			if i != d.original && strings.EqualFold(r.From, from) {
				dup = i
				break
			}
		}
		if dup >= 0 {
			rows[dup].To = to
			rows = append(rows[:d.original], rows[d.original+1:]...)
		} else {
			rows[d.original] = voiceRule{From: from, To: to}
		}
	} else {
		dup := -1
		for i, r := range rows {
			if strings.EqualFold(r.From, from) {
				dup = i
				break
			}
		}
		if dup >= 0 {
			rows[dup] = voiceRule{From: from, To: to}
		} else {
			rows = append(rows, voiceRule{From: from, To: to})
		}
	}
	if err := a.voiceSaveDictionary(rows); err != nil {
		d.msg = clean(err.Error())
		return
	}
	d.rows = rows
	found := 0
	for i, r := range rows {
		if strings.EqualFold(r.From, from) {
			found = i
			break
		}
	}
	d.index = found
	d.top = 0
	d.editing, d.field, d.original, d.input, d.from = false, 0, -1, "", ""
	d.msg = local("已保存规则", "Rule saved")
}

func (a *app) voiceDictRows() []string {
	p := a.page
	d := p.dict
	lines := make([]string, a.h)
	left, w, top, h := a.settingsLayout()
	put := func(y int, s string) {
		if y >= 0 && y < a.h {
			lines[y] = strings.Repeat(" ", left) + cut(s, w) + reset
		}
	}
	if w < 32 || a.h < 6 {
		put(0, accent+local("语音设置 · Esc 返回", "Voice settings · Esc"))
		put(1, muted+local("请放大窗口", "Enlarge window"))
		return lines
	}
	put(0, pale+"\x1b[1m"+fillLine(" OMP Tabs  /  "+local("语音输入", "Voice")+"  /  "+local("项目术语词典", "Dictionary"), w-8)+reset+muted+"Esc  ×")
	put(1, a.settingsTabsLine(w, settingsVoiceGroup))
	bottom := a.h - 3
	if d.editing {
		title := local("新增规则", "New rule")
		if d.original >= 0 {
			title = local("编辑规则", "Edit rule")
		}
		step := local("原文", "Source")
		if d.field == 1 {
			step = local("替换为", "Replacement")
		}
		format := " %s · %s（%d/2）"
		if uiLanguage == "en" {
			format = " %s · %s (%d/2)"
		}
		put(top, accent+fmt.Sprintf(format, title, step, d.field+1))
		placeholder := local("说话时可能出现的写法，例如 OMP 塔布斯", "What recognition produces, e.g. Git Hub")
		if d.field == 1 {
			placeholder = local("替换为，例如 GitHub（留空表示删除这段）", "Replacement, e.g. GitHub (empty removes it)")
		}
		value := subDim + placeholder
		if d.input != "" {
			value = subBright + subInputText(d.input)
		}
		put(top+1, panelBG+accent+" ❯ "+reset+value+accent+"▌"+reset)
		put(top+3, muted+" "+local("固定文本替换，不经过模型改写；匹配时忽略大小写与多余空格。", "Fixed text replacement, never rewritten by a model. Matching ignores case and extra spaces."))
		put(bottom, "\x1b[33m "+d.msg)
		put(bottom+1, accent+local(" Enter 下一步/保存 · Esc 取消 · Ctrl+U 清空", " Enter next/save · Esc cancel · Ctrl+U clear"))
		put(bottom+2, muted+local(" 修改立即保存到 ", " Saved immediately to ")+clean(a.settingsFile))
		return lines
	}
	if len(d.rows) == 0 {
		put(top, muted+local(" 还没有规则。按 n 或 Enter 新增一条。", " No rules yet. Press n or Enter to add one."))
	} else {
		d.index = max(0, min(d.index, len(d.rows)-1))
		d.top = min(d.top, d.index, max(0, len(d.rows)-h))
		d.top = max(d.top, d.index-h+1)
		d.top = max(0, d.top)
		limit := min(len(d.rows), d.top+h)
		for i := d.top; i < limit; i++ {
			r := d.rows[i]
			style, fg, mark := panelBG, muted, "  "
			if i == d.index {
				style, fg, mark = selectedBG, accent, "› "
			}
			to := r.To
			if to == "" {
				to = local("（删除）", "(remove)")
			}
			row := style + fg + mark + subBright + subInputText(r.From) + reset + style + fg + "  →  " + reset + style + subGreen + subInputText(to) + reset
			put(top+i-d.top, row)
		}
	}
	if d.msg != "" {
		put(bottom, "\x1b[33m "+d.msg)
	} else {
		put(bottom, muted+" "+local("匹配不区分大小写，长词优先，只替换一次；不会送入模型。", "Case-insensitive, longest match first, single pass; never sent to a model."))
	}
	put(bottom+1, accent+local(" n 新增 · Enter 编辑 · Del 删除 · ↑↓ 选择 · Esc 返回", " n add · Enter edit · Del remove · ↑↓ select · Esc back"))
	put(bottom+2, muted+local(" 自动保存 · ", " Auto-save · ")+clean(a.settingsFile))
	return lines
}
