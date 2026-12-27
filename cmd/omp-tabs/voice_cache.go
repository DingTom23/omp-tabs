package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

type voiceCacheEditor struct {
	tab                                      *tab
	model, original, input, request, message string
}

func (a *app) voiceCacheKey(k press) bool {
	p := a.page
	d := p.cacheEditor
	a.dirty = true
	if !a.pasting && isEsc(k.seq) {
		p.cacheEditor = nil
		return true
	}
	if d.request != "" {
		return true
	}
	c, one := readChord(k.seq)
	d.message = ""
	switch {
	case !a.pasting && one && c == (chord{keyEnter, 0}):
		if a.w < 32 || a.h < 9 {
			return true
		}
		path := strings.TrimSpace(d.input)
		if len(path) >= 2 && path[0] == '"' && path[len(path)-1] == '"' {
			path = path[1 : len(path)-1]
		}
		if path == d.original {
			p.cacheEditor = nil
			return true
		}
		if path != "" && !filepath.IsAbs(path) {
			d.message = local("请填写绝对路径", "Enter an absolute path")
			return true
		}
		if d.tab != a.active || a.settings.voice.Model != d.model {
			d.message = local("标签或模型已切换，按 Esc 返回", "Tab or model changed. Press Esc.")
			return true
		}
		d.request = fmt.Sprintf("cache-%d", a.voiceSerial+1)
		err := a.voiceCommand(d.tab, map[string]any{"op": "cache_path", "id": d.request, "model": d.model, "expected": d.original, "path": path})
		if err != nil {
			d.request = ""
			d.message = clean(err.Error())
		}
	case !a.pasting && one && c == (chord{keyBackspace, 0}):
		r := []rune(d.input)
		if len(r) > 0 {
			d.input = string(r[:len(r)-1])
		}
	case !a.pasting && one && c == (chord{'u', ctrlMod}):
		d.input = ""
	default:
		text := string(k.seq)
		if strings.IndexFunc(text, unicode.IsControl) == -1 {
			d.input += text
		}
	}
	return true
}

func (a *app) voiceCacheRows() []string {
	d := a.page.cacheEditor
	lines := make([]string, a.h)
	left, w, _, _ := a.settingsLayout()
	put := func(y int, s string) {
		if y >= 0 && y < a.h {
			lines[y] = strings.Repeat(" ", left) + cut(s, w) + reset
		}
	}
	if w < 32 || a.h < 9 {
		put(0, accent+local("请放大窗口 · Esc 返回", "Enlarge window · Esc back"))
		return lines
	}
	put(0, pale+" OMP Tabs  /  "+local("缓存位置", "Cache location")+"  /  "+voiceModelLabel(d.model))
	put(1, muted+local(" 输入新的绝对路径，留空恢复默认目录。", " Enter a new absolute path. Leave blank to restore the default."))
	input := wrapped(d.input+"▌", w-4)
	input = input[max(0, len(input)-(a.h-7)):]
	for i, line := range input {
		put(3+i, panelBG+accent+"  "+line)
	}
	put(a.h-4, muted+local(" 同一模型的所有标签和 OMP 共用这个目录。", " All tabs and native OMP share this model directory."))
	put(a.h-3, muted+local(" 复制模型并保留原文件。请使用不存在的新目录。", " Copies the model and keeps the original. Use a new directory."))
	put(a.h-2, "\x1b[33m "+d.message)
	put(a.h-1, accent+local(" Enter 保存 · Ctrl+U 清空 · Esc 取消", " Enter save · Ctrl+U clear · Esc cancel"))
	if d.request != "" {
		put(a.h-1, accent+local(" 正在更新缓存目录… · Esc 返回后台继续", " Updating cache… · Esc to continue in background"))
	}
	return lines
}
