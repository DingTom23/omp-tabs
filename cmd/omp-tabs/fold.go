package main

import (
	"os"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// Match the actual painted row, including a scrolled viewport. A click only
// sends a local group or notice reference. It never writes into the child console.
var commandFold = regexp.MustCompile(`[▸▾]\s+[1-9][0-9]* (?:条命令|commands|项操作|actions)\s+#([1-9][0-9]{0,8})(?:\s|$)`)

const detailRef = `(N[1-9][0-9]{0,8}|[1-9][0-9]{0,8}\.[1-9][0-9]{0,8})`

var commandItem = regexp.MustCompile(`^\s*(?:[•●·]\s*)?[▸▾]\s+#` + detailRef + `(?:\s|$)`)
var detailFooter = regexp.MustCompile(`^\s*╰─ #` + detailRef + `\s+`)

// Only page the last detail the user interacted with. An open detail in a
// different tab, off screen, or with a single page must not eat PgUp/PgDn.
var detailPages = regexp.MustCompile("[0-9]+–[0-9]+/[0-9]+")

func (a *app) pageDetail(action string) bool {
	t := a.active
	if t == nil || t.detailFocus == "" || t.vt.IsAltScreen() {
		return false
	}
	for _, frame := range a.frames {
		line := ansi.Strip(frame)
		if m := detailFooter.FindStringSubmatch(line); m != nil && m[1] == t.detailFocus && detailPages.MatchString(line) {
			a.sendFold(t, t.detailFocus+action)
			return true
		}
	}
	t.detailFocus = ""
	return false
}

// Find the owning detail even when its command row is above the viewport.
func (a *app) detailAt(row int) string {
	if row < 0 || row >= len(a.frames) {
		return ""
	}
	for j := row; j < len(a.frames) && j <= row+12; j++ {
		line := strings.TrimSpace(ansi.Strip(a.frames[j]))
		if end := detailFooter.FindStringSubmatch(line); end != nil {
			return end[1]
		}
		if !strings.HasPrefix(line, "│") && !strings.HasPrefix(line, "╭─") {
			break
		}
	}
	return ""
}

func (a *app) sendFold(t *tab, id string) {
	ref, _, _ := strings.Cut(id, ":")
	if strings.Contains(ref, ".") || strings.HasPrefix(ref, "N") {
		t.detailFocus = ref
	} else {
		t.detailFocus = ""
	}
	path := t.channel + ".fold"
	// The reader renames the batch before consuming it. Several scroll ticks
	// arriving in the same frame must not overwrite each other.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err == nil {
		if info, e := f.Stat(); e == nil && info.Size() > 0 {
			id = "\n" + id
		}
		_, err = f.WriteString(id)
		f.Close()
	}
	if err != nil {
		a.alert(local("无法切换命令详情，可按 Ctrl+O 查看", "Can't toggle this command. Try Ctrl+O."))
	}
}

func (a *app) scrollDetail(p pointer) bool {
	if p.release || (p.code != 64 && p.code != 65) || p.y < 2 || p.y-2 >= len(a.frames) || a.active == nil || a.active.vt == nil || a.active.vt.IsAltScreen() {
		return false
	}
	row := p.y - 2
	value := strings.TrimSpace(ansi.Strip(a.frames[row]))
	if !strings.HasPrefix(value, "│") && !strings.HasPrefix(value, "╭─") && !strings.HasPrefix(value, "╰─") {
		return false
	}
	for i := row; i >= 0 && i >= row-13; i-- {
		text := strings.TrimSpace(ansi.Strip(a.frames[i]))
		if m := detailFooter.FindStringSubmatch(text); m != nil {
			if i == row && (strings.Contains(text, "上页") || strings.Contains(text, "Prev")) {
				a.sendFold(a.active, m[1]+scrollDirection(p.code))
				return true
			}
			break
		}
		if m := commandItem.FindStringSubmatch(text); m != nil && strings.Contains(text, "▾") {
			for j := row; j < len(a.frames) && j <= row+12; j++ {
				line := ansi.Strip(a.frames[j])
				if end := detailFooter.FindStringSubmatch(line); end != nil && end[1] == m[1] {
					if !strings.Contains(line, "上页") && !strings.Contains(line, "Prev") {
						return false
					}
					break
				}
			}
			a.sendFold(a.active, m[1]+scrollDirection(p.code))
			return true
		}
		if !strings.HasPrefix(text, "│") && !strings.HasPrefix(text, "╭─") {
			break
		}
	}
	return false
}
func scrollDirection(code int) string {
	if code == 64 {
		return ":up"
	}
	return ":down"
}

func (a *app) foldedAt(p pointer) string {
	y := p.y - 2
	if y < 0 || y >= len(a.frames) || a.active == nil || a.active.vt == nil || a.active.vt.IsAltScreen() {
		return ""
	}
	line := ansi.Strip(a.frames[y])
	if p.x < 1 || p.x > ansi.StringWidth(line)+1 {
		return ""
	}
	if m := commandItem.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if m := detailFooter.FindStringSubmatch(line); m != nil {
		for _, b := range []struct{ label, op string }{
			{"‹ 上页", ":prev"}, {"下页 ›", ":next"}, {"‹ Prev", ":prev"}, {"Next ›", ":next"},
			{"复制全部", ":copy"}, {"Copy all", ":copy"}, {"复制预览", ":copy"}, {"Copy preview", ":copy"},
			{"已复制", ":copy"}, {"Copied", ":copy"}, {"复制失败", ":copy"}, {"Retry copy", ":copy"},
		} {
			pos := strings.Index(line, b.label)
			if pos < 0 {
				continue
			}
			start := ansi.StringWidth(line[:pos]) + 1
			if p.x >= start-1 && p.x <= start+ansi.StringWidth(b.label) {
				return m[1] + b.op
			}
		}
		return m[1]
	}
	if m := commandFold.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}
func (a *app) handleFold(p pointer) bool {
	if a.active != nil && p.y >= 2 && !p.release && p.code == 0 {
		a.active.detailFocus = a.detailAt(p.y - 2)
	}
	if a.scrollDetail(p) {
		return true
	}
	if a.foldDown != nil {
		if p.release {
			t, id := a.foldDown, a.foldID
			a.foldDown = nil
			if p.code == 0 && t == a.active && id == a.foldedAt(p) {
				a.sendFold(t, id)
			}
			return true
		}
		if p.code >= 32 && p.code < 64 {
			return true
		}
		a.foldDown = nil
	}
	if p.code != 0 || p.release || a.closeDown != nil || a.clickBar {
		return false
	}
	if id := a.foldedAt(p); id != "" {
		a.foldDown = a.active
		a.foldID = id
		return true
	}
	return false
}
