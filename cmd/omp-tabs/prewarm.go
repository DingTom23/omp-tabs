package main

import (
	"slices"
	"time"
)

// Restored tabs start in the background one at a time. The selected tab and
// Buddy launch first; the rest follow after a short quiet gap so a reopened
// window does not pay for every OMP process at once.
const (
	prewarmFirstDelay    = 800 * time.Millisecond
	prewarmGap           = 600 * time.Millisecond
	prewarmBuddyGrace    = 2500 * time.Millisecond
	prewarmSettleTimeout = 6 * time.Second
)

// prewarm advances the background loader. It never steals focus or alerts;
// a restored tab that fails here stays dormant so a click can retry it.
func (a *app) prewarm(now time.Time) {
	if a.booting || a.active == nil || !a.active.painted {
		return
	}
	if a.prewarmSince.IsZero() {
		a.prewarmSince = now
		a.prewarmAt = now.Add(prewarmFirstDelay)
		return
	}
	if a.prewarmTab != nil {
		if !a.prewarmSettled(a.prewarmTab, now) {
			return
		}
		a.prewarmTab.warming = false
		a.prewarmTab = nil
		a.prewarmAt = now.Add(prewarmGap)
		return
	}
	if now.Before(a.prewarmAt) || a.prewarmAwaitBuddy(now) {
		return
	}
	t := a.nextDormantTab()
	if t == nil {
		return
	}
	if err := a.startTab(t); err != nil {
		t.failed = true
		a.prewarmAt = now.Add(prewarmGap)
		return
	}
	t.warming = true
	a.prewarmTab = t
}

// finishWarming ends a tab's quiet prewarm state immediately, for example
// when the user selects or closes it. The background queue may advance after
// the usual gap instead of waiting for the prewarm settle timeout.
func (a *app) finishWarming(t *tab) {
	if t == nil {
		return
	}
	t.warming = false
	if a.prewarmTab == t {
		a.prewarmTab = nil
		a.prewarmAt = time.Now().Add(prewarmGap)
	}
}

// prewarmSettled reports whether a background tab has reached session start
// (the state beacon is written after session_start), or has run long enough
// that the queue should not wait on it forever.
func (a *app) prewarmSettled(t *tab, now time.Time) bool {
	if t == nil || t.dormant || !slices.Contains(a.tabs, t) {
		return true
	}
	if t.ready || t.stateSeq > 0 {
		return true
	}
	return !t.started.IsZero() && now.Sub(t.started) >= prewarmSettleTimeout
}

// prewarmAwaitBuddy holds ordinary tabs briefly while Buddy is still being
// discovered or started, so the current tab and Buddy load first.
func (a *app) prewarmAwaitBuddy(now time.Time) bool {
	if !a.buddyLoaded {
		return now.Sub(a.prewarmSince) < prewarmBuddyGrace
	}
	if !a.buddy.Enabled {
		return false
	}
	t := a.buddyTab()
	if t == nil || t == a.active || t.dormant {
		return false
	}
	return !a.prewarmSettled(t, now)
}

func (a *app) nextDormantTab() *tab {
	for _, t := range a.tabs {
		if t == nil || t.buddy || !t.dormant || t.failed || t.missingModel != "" {
			continue
		}
		if owned, err := a.ownedElsewhere(t.id); err != nil || owned {
			continue
		}
		return t
	}
	return nil
}
