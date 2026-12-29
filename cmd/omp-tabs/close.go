package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Each PTY has a private channel in this launcher's temporary directory.
// Only a timestamp and an acknowledgement are exchanged, never session text.
const closeBase = -100
const closeActive = -5

func (a *app) requestClose(i int) {
	a.requestTabClose(i, true)
}

// Only an explicit close of this particular tab can confirm stopping work
// or discarding a draft. Bulk actions always issue a fresh close request.
func (a *app) requestTabClose(i int, allowConfirm bool) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	t := a.tabs[i]
	if t.buddy {
		a.alert(local("Buddy 是常驻标签，请用右键菜单或 /buddy delete 删除", "Buddy stays here. Use its context menu or /buddy delete."))
		return
	}
	if t.pinned {
		a.alert(local("标签已固定，先取消固定再关闭", "Tab is pinned. Unpin it before closing."))
		return
	}
	if t.dormant {
		a.remove(t, nil)
		return
	}
	now := time.Now()
	if !t.closeSent.IsZero() {
		return
	}
	op := "close"
	if allowConfirm && !t.confirm.IsZero() && now.Before(t.confirm) {
		op = "confirm"
	}
	if err := os.WriteFile(t.channel, []byte(fmt.Sprintf("%s %d", op, now.UnixMilli())), 0600); err != nil {
		a.alert(local("关闭请求失败，请在对应标签输入 /exit", "Could not request close. Try /exit in that tab."))
		return
	}
	t.closeSent = now
	t.confirm = time.Time{}
	t.closeHint = local("正在关闭…", "Closing…")
	a.barDirty = true
}
func (a *app) checkClose(now time.Time) {
	for _, t := range a.tabs {
		if !t.confirm.IsZero() && now.After(t.confirm) {
			t.confirm = time.Time{}
			t.closeHint = ""
			a.barDirty = true
		}
		if t.closeSent.IsZero() {
			continue
		}
		b, _ := os.ReadFile(t.channel)
		if string(b) == "closing" {
			// OMP took the close. Its shutdown waits for a run to end and for
			// servers to stop, so give it longer, and count the exit as asked.
			t.closing = true
			if now.Sub(t.closeSent) > 30*time.Second {
				_ = os.Remove(t.channel)
				t.closeSent = time.Time{}
				t.closeHint = ""
				a.alert(local("OMP 仍在关闭，可再点 × 重试或输入 /exit", "OMP is still closing. Press × again or try /exit."))
			}
		} else if string(b) == "draft" || string(b) == "working" {
			if t.buddy {
				// Buddy deletion/reset is explicit; confirm immediately so a
				// busy or drafting companion cannot strand the lifecycle action.
				_ = os.WriteFile(t.channel, []byte(fmt.Sprintf("confirm %d", now.UnixMilli())), 0600)
				a.barDirty = true
				continue
			}
			t.closeSent = time.Time{}
			t.confirm = now.Add(4500 * time.Millisecond)
			t.closeHint = local("有草稿 · 再点 × 关闭", "Draft · × again to close")
			if string(b) == "working" {
				t.closeHint = local("任务中 · 再点 × 停止", "Busy · × again to stop")
			}
			_ = os.Remove(t.channel)
			a.barDirty = true
		} else if now.Sub(t.closeSent) > 5*time.Second {
			_ = os.Remove(t.channel)
			t.closeSent = time.Time{}
			t.closeHint = ""
			a.alert(local("OMP 未确认关闭，保留会话。可在对应标签输入 /exit", "No response from OMP. Tab kept open. Try /exit."))
		}
	}
}
func (a *app) handleX(p pointer) bool {
	// A close is issued only on release over the same visible close button.
	if a.closeDown != nil {
		if p.release {
			t := a.closeDown
			a.closeDown = nil
			if a.onBar(p.y) && p.code == 0 {
				i := closeBase - tabAt(a.hits, p.x-1)
				if i >= 0 && i < len(a.tabs) && a.tabs[i] == t {
					a.requestClose(i)
				}
			}
		} else if p.code == 0 {
			a.closeDown = nil
			return a.handleX(p)
		}
		return true
	}
	if a.onBar(p.y) && p.code == 0 && !p.release {
		i := closeBase - tabAt(a.hits, p.x-1)
		if i >= 0 && i < len(a.tabs) {
			a.closeDown = a.tabs[i]
			return true
		}
	}
	return false
}

func (a *app) cleanup() {
	a.voiceReset()
	shutdownTabs(a.tabs)
	// Delete only control files created for this instance.
	for _, t := range a.tabs {
		if filepath.Dir(t.channel) == a.controlDir {
			t.removeChannel()
			_ = os.Remove(t.channel + ".buddy")
			_ = os.Remove(t.channel + ".buddy.tmp")
		}
	}
	a.removeRoster()
	_ = os.Remove(a.controlDir)
}
