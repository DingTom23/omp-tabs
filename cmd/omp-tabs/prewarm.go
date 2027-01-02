package main

import (
	"slices"
	"time"
)

// Restored tabs warm up in the background, paced so a reopened window does
// not start every OMP process at once. The queue starts with one warming tab
// and widens to two once a warming tab reports readiness; a failed start or a
// settle timeout drops it back to one until another tab proves it can become
// ready promptly. Ownership checks that find a tab busy in another window (or
// fail with I/O errors) back off per candidate instead of rescanning the
// workspace directory and checkpoints every tick.
const (
	prewarmFirstDelay    = 800 * time.Millisecond
	prewarmGap           = 600 * time.Millisecond
	prewarmBuddyGrace    = 2500 * time.Millisecond
	prewarmSettleTimeout = 6 * time.Second
	prewarmMaxParallel   = 2
	prewarmRetryBase     = time.Second
	prewarmRetryLimit    = 8 * time.Second
)

type prewarmRetry struct {
	until    time.Time
	attempts int
}

// prewarm advances the background loader. It never steals focus or alerts;
// a restored tab that fails here stays dormant so a click can retry it.
func (a *app) prewarm(now time.Time) {
	if a.booting || a.active == nil || !a.prewarmReady(now) {
		return
	}
	if a.prewarmSince.IsZero() {
		a.prewarmSince = now
		a.prewarmAt = now.Add(prewarmFirstDelay)
		return
	}
	a.prewarmSettle(now)
	if len(a.prewarmTabs) >= a.prewarmLimit() {
		return
	}
	if now.Before(a.prewarmAt) || a.prewarmAwaitBuddy(now) {
		return
	}
	t := a.nextDormantTab(now)
	if t == nil {
		return
	}
	if err := a.startTab(t); err != nil {
		t.failed = true
		a.prewarmWide = false
		a.prewarmAt = now.Add(prewarmGap)
		return
	}
	t.warming = true
	a.prewarmTabs = append(a.prewarmTabs, t)
	a.prewarmAt = now.Add(prewarmGap)
	a.barDirty = true
}

// prewarmReady gates the queue on the active tab. First PTY bytes or a ready
// signal release it at once; an active tab that stays silent still opens the
// gate after the startup-hint window so the queue can never stall behind a
// prompt that produced no output.
func (a *app) prewarmReady(now time.Time) bool {
	t := a.active
	if t == nil || t.dormant {
		return false
	}
	if t.painted || t.ready || t.stateSeq > 0 {
		return true
	}
	return !t.started.IsZero() && now.Sub(t.started) >= loadHintStartLimit
}

// prewarmSettle retires warming tabs that reached session start or ran past
// the settle timeout. A tab that reported readiness widens concurrency to two;
// a timeout without any ready signal drops the queue back to one.
func (a *app) prewarmSettle(now time.Time) {
	if len(a.prewarmTabs) == 0 {
		return
	}
	kept := a.prewarmTabs[:0]
	settled := false
	anyReady, anyTimeout := false, false
	for _, t := range a.prewarmTabs {
		if t == nil {
			settled = true
			continue
		}
		if !a.prewarmSettled(t, now) {
			kept = append(kept, t)
			continue
		}
		settled = true
		if t.warming {
			t.warming = false
			a.barDirty = true
		}
		if !t.dormant && slices.Contains(a.tabs, t) {
			if t.ready || t.stateSeq > 0 {
				anyReady = true
			} else {
				anyTimeout = true
			}
		}
	}
	a.prewarmTabs = kept
	if anyTimeout {
		a.prewarmWide = false
	} else if anyReady {
		a.prewarmWide = true
	}
	if settled {
		a.prewarmAt = now.Add(prewarmGap)
	}
}

// prewarmLimit is the adaptive concurrency limit: one at first, two after a
// warming tab reaches readiness.
func (a *app) prewarmLimit() int {
	if a.prewarmWide {
		return prewarmMaxParallel
	}
	return 1
}

// stopWarming ends a tab's quiet prewarm state immediately and frees its
// queue slot.
func (a *app) stopWarming(t *tab) bool {
	if t == nil {
		return false
	}
	was := t.warming
	t.warming = false
	for i, wt := range a.prewarmTabs {
		if wt == t {
			a.prewarmTabs = slices.Delete(a.prewarmTabs, i, i+1)
			a.prewarmAt = time.Now().Add(prewarmGap)
			return true
		}
	}
	return was
}

// finishWarming ends a tab's quiet prewarm state immediately, for example
// when the user selects or closes it. The bar is marked dirty so the ◌
// warming marker is replaced even when nothing else changed on screen.
func (a *app) finishWarming(t *tab) {
	if t == nil {
		return
	}
	if a.stopWarming(t) {
		a.barDirty = true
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
	if t == nil {
		if a.buddyPending {
			return now.Sub(a.prewarmSince) < prewarmBuddyGrace
		}
		return false
	}
	if t == a.active || t.dormant {
		return false
	}
	return !a.prewarmSettled(t, now)
}

// nextDormantTab picks the next restored tab to warm. A candidate owned by
// another live window (or whose ownership check failed) is skipped with
// exponential backoff; other free candidates are still considered.
func (a *app) nextDormantTab(now time.Time) *tab {
	a.prunePrewarmRetries()
	for _, t := range a.tabs {
		if t == nil || t.buddy || !t.dormant || t.failed || t.missingModel != "" || t.warming {
			continue
		}
		if slices.Contains(a.prewarmTabs, t) {
			continue
		}
		if r, ok := a.prewarmRetries[t.id]; ok && now.Before(r.until) {
			continue
		}
		owned, err := a.ownedElsewhere(t.id)
		if err != nil || owned {
			a.deferPrewarm(t.id, now)
			continue
		}
		delete(a.prewarmRetries, t.id)
		return t
	}
	return nil
}

func (a *app) deferPrewarm(id string, now time.Time) {
	if a.prewarmRetries == nil {
		a.prewarmRetries = make(map[string]prewarmRetry)
	}
	r := a.prewarmRetries[id]
	r.attempts++
	delay := prewarmRetryBase << min(r.attempts-1, 3)
	if delay > prewarmRetryLimit {
		delay = prewarmRetryLimit
	}
	r.until = now.Add(delay)
	a.prewarmRetries[id] = r
}

func (a *app) prunePrewarmRetries() {
	for id := range a.prewarmRetries {
		keep := false
		for _, t := range a.tabs {
			if t != nil && t.id == id && t.dormant && !t.failed {
				keep = true
				break
			}
		}
		if !keep {
			delete(a.prewarmRetries, id)
		}
	}
}
