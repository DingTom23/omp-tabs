package main

import (
	"os"
	"regexp"

	"github.com/charmbracelet/x/ansi"
)

// Match the actual painted row, including a scrolled viewport. A click only
// sends a local numeric group index. It never writes into the child console.
var commandFold = regexp.MustCompile(`[▸▾]\s+[1-9][0-9]* (?:条命令|commands)\s+#([1-9][0-9]{0,8})(?:\s|$)`)

func (a *app) foldedAt(p pointer) string {
	y := p.y - 2
	if y < 0 || y >= len(a.frames) || a.active == nil || a.active.vt == nil || a.active.vt.IsAltScreen() {
		return ""
	}
	line := ansi.Strip(a.frames[y])
	if p.x < 1 || p.x > ansi.StringWidth(line)+1 {
		return ""
	}
	if m := commandFold.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}
func (a *app) handleFold(p pointer) bool {
	if a.foldDown != nil {
		if p.release {
			t, id := a.foldDown, a.foldID
			a.foldDown = nil
			if p.code == 0 && t == a.active && id == a.foldedAt(p) {
				if err := os.WriteFile(t.channel+".fold", []byte(id), 0600); err != nil {
					a.alert(local("无法切换命令组，可按 Ctrl+O 查看详情", "Can't toggle this group. Try Ctrl+O."))
				}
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
