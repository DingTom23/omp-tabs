package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Replacing a tab at the tab limit is destructive: the old session is closed
// and a running turn, pending approval or unsent draft would be lost. A tab
// that is busy, waiting for the user or holding a draft therefore needs an
// explicit confirmation before the replacement starts.

type tabReplaceRisk struct {
	working bool // live turn, background job, subsession or queued message
	waiting bool // approval, plan review, ask or administrator prompt
	draft   bool // unsent composer text
}

func (r tabReplaceRisk) any() bool { return r.working || r.waiting || r.draft }

// tabReplaceRiskOf inspects a tab before it is replaced. refresh re-reads the
// extension beacon so the decision uses the latest state file instead of the
// previous 120ms poll.
func (a *app) tabReplaceRiskOf(t *tab, refresh bool) tabReplaceRisk {
	if t == nil || t.dormant {
		return tabReplaceRisk{}
	}
	if refresh {
		a.refreshTabState(t)
	}
	subWorking, subWaiting := tabSubsState(t)
	return tabReplaceRisk{
		working: t.working || t.busy || subWorking,
		waiting: t.waiting || t.stateWaiting || t.asking || subWaiting,
		draft:   t.draft,
	}
}

type tabReplaceConfirm struct {
	victim *tab
	risk   tabReplaceRisk
	run    func() error
	choice int // 0 = cancel, 1 = replace

	// Layout from the last paint, for pointer hit testing.
	left, top, width int
	choiceAt         []int
}

// guardTabLimit decides whether a foreground open may start at the tab limit.
// It returns the victim to replace (nil when there is room), whether the user
// explicitly approved replacing a protected tab, and pending=true when a
// confirmation dialog is now waiting for an answer. The caller must not start
// the new tab while pending.
func (a *app) guardTabLimit(run func() error) (victim *tab, confirmed, pending bool, err error) {
	if a.replace != nil {
		return nil, false, false, errors.New(local("请先处理标签替换确认", "Answer the tab replacement prompt first"))
	}
	victim, err = a.tabLimitTarget()
	if err != nil || victim == nil {
		return victim, false, false, err
	}
	if victim == a.replaceApproved {
		return victim, true, false, nil
	}
	risk := a.tabReplaceRiskOf(victim, true)
	if !risk.any() {
		return victim, false, false, nil
	}
	if a.side.open && a.side.width == a.total {
		a.togglePanel()
	}
	a.replace = &tabReplaceConfirm{victim: victim, risk: risk, run: run}
	a.dirty, a.barDirty = true, true
	return nil, false, true, nil
}

func (a *app) closeReplaceConfirm() {
	if a.replace == nil {
		return
	}
	a.replace = nil
	a.dirty, a.barDirty = true, true
}

// settleReplaceConfirm closes the dialog and, when the user chose Replace,
// re-runs the pending open with that victim explicitly approved.
func (a *app) settleReplaceConfirm(choice int) {
	rc := a.replace
	if rc == nil {
		return
	}
	a.replace = nil
	a.dirty, a.barDirty = true, true
	if choice != 1 {
		return
	}
	prev := a.replaceApproved
	a.replaceApproved = rc.victim
	err := rc.run()
	a.replaceApproved = prev
	if err != nil {
		a.alert(err.Error())
	}
}

// replaceKey handles the tab replacement confirmation modal.
func (a *app) replaceKey(k press) bool {
	rc := a.replace
	if rc == nil {
		return false
	}
	if len(k.seq) == 0 || a.pasting {
		return true
	}
	c, ok := readChord(k.seq)
	if !ok {
		return true
	}
	switch {
	case c == (chord{keyEsc, 0}):
		a.closeReplaceConfirm()
	case c == (chord{keyEnter, 0}):
		a.settleReplaceConfirm(rc.choice)
	case c == (chord{keyLeft, 0}) || c == (chord{keyRight, 0}) || c == (chord{keyUp, 0}) || c == (chord{keyDown, 0}) || c == (chord{keyTab, 0}) || c == (chord{keyTab, shiftMod}):
		rc.choice = 1 - rc.choice
		a.dirty = true
	}
	return true
}

func (a *app) replaceMouse(p pointer) {
	rc := a.replace
	if rc == nil || p.release || p.code != 0 {
		return
	}
	px := p.x - 1 - a.panelOffset()
	py := a.paneY(p.y)
	row := py - rc.top
	if px < rc.left || px >= rc.left+rc.width || row < 0 || row >= len(rc.choiceAt) {
		return
	}
	if i := rc.choiceAt[row]; i >= 0 {
		a.settleReplaceConfirm(i)
	}
}

// discardStartedTab stops a tab that was started but could not be placed.
// It was never shown, so it is shut down without touching the layout or the
// reopen stack.
func (a *app) discardStartedTab(t *tab) {
	if t == nil {
		return
	}
	if t.process != nil {
		_ = t.process.Kill()
		if t.done != nil {
			select {
			case <-t.done:
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	if t.p != nil {
		_ = t.p.Close()
	}
	if t.vt != nil {
		_ = t.vt.Close()
	}
	if t.channel != "" {
		t.removeChannel()
	}
	a.writeRoster()
}

func replaceDialogTitle() string {
	return fmt.Sprintf(local("标签已达上限（%d 个）· 替换标签？", "Tab limit reached (%d) · Replace this tab?"), maxOpenTabs)
}

func replaceDialogDetail(t *tab, r tabReplaceRisk) string {
	subject := fmt.Sprintf(local("标签 #%d", "Tab #%d"), t.number)
	if name := clean(tabTitle(t)); name != "" {
		if uiLanguage == "zh" {
			subject += "「" + name + "」"
		} else {
			subject += " \"" + name + "\""
		}
	}
	var parts []string
	if r.waiting {
		parts = append(parts, local("正在等待你的审批", "is waiting for your approval"))
	}
	if r.working {
		parts = append(parts, local("任务进行中", "is working"))
	}
	if r.draft {
		parts = append(parts, local("有未发送的草稿", "has an unsent draft"))
	}
	if len(parts) == 0 {
		return subject + local(" 将被替换，它的会话会关闭。", " will be replaced and its session closed.")
	}
	if uiLanguage == "zh" {
		return subject + strings.Join(parts, "、") + "。替换会停止该标签并关闭它的会话。"
	}
	joined := parts[0]
	for i := 1; i < len(parts); i++ {
		if i == len(parts)-1 {
			joined += " and " + parts[i]
		} else {
			joined += ", " + parts[i]
		}
	}
	return subject + " " + joined + ". Replacing it stops the tab and closes its session."
}

// replaceBox lays out the confirmation dialog centered over the pane and
// records its choice rows for pointer clicks.
func (a *app) replaceBox() *overlayBox {
	rc := a.replace
	if rc == nil || a.w <= 0 || a.h <= 0 || rc.victim == nil {
		return nil
	}
	boxW := min(64, a.w-4)
	compact := a.w < 30 || a.h < 8 || boxW < 26
	if compact {
		boxW = a.w
	}
	inner := boxW
	if !compact {
		inner = boxW - 2
	}
	if inner < 8 {
		return nil
	}
	pad := func(style, text string) string {
		return style + fillLine(" "+text, inner) + reset
	}
	spacer := panelBG + fillLine(" ", inner) + reset
	title := replaceDialogTitle()
	detail := replaceDialogDetail(rc.victim, rc.risk)

	rows := make([]string, 0, 10)
	choiceAt := make([]int, 0, 10)
	add := func(row string, choice int) {
		rows = append(rows, row)
		choiceAt = append(choiceAt, choice)
	}
	add(panelBG+stateAmber+"\x1b[1m"+fillLine(" ! "+cut(title, max(0, inner-4)), inner)+reset, -1)
	add(spacer, -1)
	for _, l := range wrapped(detail, max(8, inner-2)) {
		add(pad(pale, cut(l, max(0, inner-2))), -1)
	}
	add(spacer, -1)
	choices := []struct{ name, about string }{
		{local("取消", "Cancel"), local("保留当前标签与内容", "Keep the tab and its content")},
		{local("替换", "Replace"), local("停止该标签并打开新标签", "Stop it and open the new tab")},
	}
	for i, c := range choices {
		style, fg, mark := panelBG, pale, "  "
		if rc.choice == i {
			style, fg, mark = selectedBG, accent+"\x1b[1m", "› "
		}
		add(style+fg+fillLine(" "+mark+c.name+"  "+c.about, inner)+reset, i)
	}
	add(spacer, -1)
	hint := local("↑↓ 选择 · Enter 确认 · Esc 取消", "↑↓ choose · Enter confirms · Esc cancels")
	add(pad(muted, cut(hint, max(0, inner-2))), -1)

	if compact {
		top := max(0, (a.h-len(rows))/2)
		rc.left, rc.top, rc.width = 0, top, a.w
		rc.choiceAt = choiceAt
		return &overlayBox{top: top, left: 0, width: a.w, rows: rows, dimBackdrop: true}
	}

	border := panelBG + muted
	wrap := func(content string) string {
		return border + "│" + reset + content + border + "│" + reset
	}
	box := make([]string, 0, len(rows)+2)
	boxChoice := make([]int, 0, len(rows)+2)
	box = append(box, border+"╭"+strings.Repeat("─", inner)+"╮"+reset)
	boxChoice = append(boxChoice, -1)
	for i, row := range rows {
		box = append(box, wrap(row))
		boxChoice = append(boxChoice, choiceAt[i])
	}
	box = append(box, border+"╰"+strings.Repeat("─", inner)+"╯"+reset)
	boxChoice = append(boxChoice, -1)

	left := max(0, (a.w-boxW)/2)
	top := max(0, (a.h-len(box))/2)
	rc.left, rc.top, rc.width = left, top, boxW
	rc.choiceAt = boxChoice
	return &overlayBox{top: top, left: left, width: boxW, rows: box, dimBackdrop: true}
}
