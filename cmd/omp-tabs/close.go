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
	a.invalidateBarLayout()
	a.barDirty = true
}
func (a *app) checkClose(now time.Time) {
	a.pollRetirements()
	for _, t := range a.tabs {
		if a.isRetiring(t) {
			continue
		}
		if !t.confirm.IsZero() && now.After(t.confirm) {
			t.confirm = time.Time{}
			t.closeHint = ""
			a.invalidateBarLayout()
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
				a.invalidateBarLayout()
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
			a.invalidateBarLayout()
			if string(b) == "working" {
				t.closeHint = local("任务中 · 再点 × 停止", "Busy · × again to stop")
				a.invalidateBarLayout()
			}
			_ = os.Remove(t.channel)
			a.barDirty = true
		} else if now.Sub(t.closeSent) > 5*time.Second {
			_ = os.Remove(t.channel)
			t.closeSent = time.Time{}
			t.closeHint = ""
			a.invalidateBarLayout()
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
				i := closeBase - a.barActionAt(p)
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
		i := closeBase - a.barActionAt(p)
		if i >= 0 && i < len(a.tabs) {
			a.closeDown = a.tabs[i]
			return true
		}
	}
	return false
}

func (a *app) cleanup() {
	// A debounced tab-switch checkpoint must reach disk before teardown.
	a.flushCheckpoint(time.Now(), true)
	visible := make([]*tab, 0, len(a.tabs))
	for _, t := range a.tabs {
		if t != nil && !a.isRetiring(t) {
			visible = append(visible, t)
		}
	}
	releaseTabs(visible)
	pending := make([]*tab, 0, len(a.tabs)+len(a.retiring))
	seen := make(map[*tab]bool, len(a.tabs)+len(a.retiring))
	add := func(t *tab) {
		if t != nil && !seen[t] {
			seen[t] = true
			pending = append(pending, t)
		}
	}
	for _, t := range a.tabs {
		add(t)
	}
	for t, job := range a.retiring {
		job.requestForce()
		add(t)
	}
	_ = shutdownTabs(pending)
	for _, job := range a.retiring {
		<-job.done
	}
	// Release claims/channels only for tabs whose process tree is gone.
	for _, t := range pending {
		if processTreeStopped(t) && (t.channel != "" || t.claim != nil || t.resume != nil) {
			t.removeChannel()
		}
	}
	a.retiring = nil
	a.removeStaleSerialFiles()
	// Delete only control files created for this instance. A tab whose
	// process tree could not be stopped keeps its control surface so the
	// live process is never left with files another window removed.
	live := false
	owned := a.controlDir != ""
	for _, t := range a.tabs {
		if t == nil || t.channel == "" || !a.controlDirOwned(filepath.Dir(t.channel)) {
			continue
		}
		if t.process != nil && !tabProcessDone(t) && !processTreeStopped(t) {
			live = true
			continue
		}
		a.removeOwnedChannel(t.channel)
	}
	for _, t := range pending {
		if t != nil && t.process != nil && !tabProcessDone(t) && !processTreeStopped(t) {
			live = true
		}
	}
	if live {
		// A process that could not be stopped still needs its control
		// directory. Keep its roster entry live so the next launcher treats
		// the directory as in use instead of reclaiming it as stale.
		a.publishLivePendingRoster(pending)
	} else {
		a.removeRoster()
	}
	a.releaseControlLock()
	if owned && !live && a.controlDir != "" && a.controlDirOwned(a.controlDir) {
		cleanupOwnedControlDir(a.controlDir)
	}
}

// Tab-limit and Buddy retirement live in terminate.go. A replacement only
// confirms a busy reply or draft when the user explicitly approved replacing
// that tab (allowConfirm); an unapproved retirement never auto-confirms.
// releaseWait covers one close-channel poll (the host checks every 120ms), a
// confirm round trip when the session is busy, and the following shutdown.
const releaseWait = 3 * time.Second

// releaseTabs asks each live session to exit through its close channel before
// the window tears the console down. OMP records that path as a normal
// dispose. A dispose with nothing still running is not an abandoned turn, so
// a session that already finished (including one whose last line is a
// successful buddy_stay_silent) is not reopened as "Previous OMP process
// exited before completing the turn." A session that does not answer in time
// is left to the shared shutdownTabs fallback.
func releaseTabs(tabs []*tab) {
	deadline := time.Now().Add(releaseWait)
	pending := make([]*tab, 0, len(tabs))
	for _, t := range tabs {
		if t == nil || t.dormant || t.channel == "" || t.process == nil || t.done == nil {
			continue
		}
		select {
		case <-t.done:
			continue
		default:
		}
		if err := os.WriteFile(t.channel, []byte(fmt.Sprintf("close %d", time.Now().UnixMilli())), 0600); err != nil {
			continue
		}
		pending = append(pending, t)
	}
	confirmed := make(map[*tab]bool, len(pending))
	for len(pending) > 0 && time.Now().Before(deadline) {
		remaining := pending[:0]
		for _, t := range pending {
			select {
			case <-t.done:
				continue
			default:
			}
			if !confirmed[t] {
				b, _ := os.ReadFile(t.channel)
				if s := string(b); s == "working" || s == "draft" {
					_ = os.WriteFile(t.channel, []byte(fmt.Sprintf("confirm %d", time.Now().UnixMilli())), 0600)
					confirmed[t] = true
				}
			}
			remaining = append(remaining, t)
		}
		pending = remaining
		if len(pending) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}
