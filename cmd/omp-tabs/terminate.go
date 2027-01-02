package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// A lifecycle stop (Buddy reset/delete, tab eviction) asks OMP through its
// close channel first, then force-terminates the process tree if it does not
// exit in time or cannot be asked. Callers release the channel and claim only
// after stopTabProcess reports the tree is gone.
const tabChannelPoll = 20 * time.Millisecond

var tabRetireGrace = 2 * time.Second

type retireJob struct {
	tab          *tab
	finalize     bool // the tab is still in a.tabs and needs UI removal
	allowConfirm bool // the user explicitly approved stopping this busy/drafting tab
	force        chan struct{}
	done         chan struct{}
	forceOne     sync.Once
	err          error
}

func (j *retireJob) requestForce() {
	j.forceOne.Do(func() { close(j.force) })
}

type stopOptions struct {
	ask          bool
	wait         bool
	allowConfirm bool
	grace        time.Duration
	force        <-chan struct{}
}

func tabProcessDone(t *tab) bool {
	if t == nil || t.process == nil {
		return true
	}
	if t.done == nil {
		return false
	}
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

// waitForTabExit lets an asked session shut down cleanly and answer a
// working/draft confirmation. It stops early when force is requested. Only
// when allowConfirm reports that the user explicitly approved stopping this
// tab does it confirm a busy reply or draft; an unapproved stop never
// auto-confirms.
func waitForTabExit(t *tab, grace time.Duration, allowConfirm bool, force <-chan struct{}) bool {
	deadline := time.Now().Add(grace)
	var lastConfirm time.Time
	confirmed := false
	for {
		if tabProcessDone(t) {
			return true
		}
		select {
		case <-force:
			return false
		default:
		}
		now := time.Now()
		if !now.Before(deadline) {
			return false
		}
		if allowConfirm && !confirmed && t.channel != "" && now.Sub(lastConfirm) >= 150*time.Millisecond {
			if b, err := os.ReadFile(t.channel); err == nil {
				if s := string(b); s == "working" || s == "draft" {
					_ = os.WriteFile(t.channel, []byte(fmt.Sprintf("confirm %d", now.UnixMilli())), 0600)
					confirmed = true
					lastConfirm = now
				}
			}
		}
		time.Sleep(tabChannelPoll)
	}
}

// stopTabProcess is the single safe stop path for a live tab. It optionally
// asks OMP to close, confirms work/drafts while waiting, and always falls back
// to the platform tree termination before returning success. It never touches
// PID-reused processes once the tab's process completion is observed.
func stopTabProcess(t *tab, opt stopOptions) error {
	if t == nil || t.process == nil {
		return nil
	}
	if !tabProcessDone(t) {
		asked := false
		if opt.ask && t.channel != "" {
			if err := os.WriteFile(t.channel, []byte(fmt.Sprintf("close %d", time.Now().UnixMilli())), 0600); err == nil {
				asked = true
			}
		}
		wait := (opt.ask && asked) || (!opt.ask && opt.wait && t.channel != "")
		if wait && opt.grace > 0 {
			_ = waitForTabExit(t, opt.grace, opt.allowConfirm, opt.force)
		}
	}
	if err := shutdownTabs([]*tab{t}); err != nil {
		if processTreeStopped(t) {
			return nil
		}
		return err
	}
	if !processTreeStopped(t) {
		return errors.New(local("进程仍在运行", "process is still running"))
	}
	return nil
}

func (a *app) newRetireJob(t *tab, finalize, allowConfirm bool) *retireJob {
	if a.retiring == nil {
		a.retiring = make(map[*tab]*retireJob)
	}
	if job := a.retiring[t]; job != nil {
		return job
	}
	job := &retireJob{tab: t, finalize: finalize, allowConfirm: allowConfirm, force: make(chan struct{}), done: make(chan struct{})}
	a.retiring[t] = job
	return job
}

func (a *app) isRetiring(t *tab) bool {
	if a == nil || t == nil || a.retiring == nil {
		return false
	}
	_, ok := a.retiring[t]
	return ok
}

// retireTab stops a tab already removed from a.tabs (tab-limit eviction) and
// releases its channel/claim in the background once the process tree is gone.
// allowConfirm carries the user's explicit approval to replace a busy, waiting
// or drafting tab; without it a busy reply is never auto-confirmed.
func (a *app) retireTab(t *tab, allowConfirm bool) *retireJob {
	if t == nil || t.process == nil {
		return nil
	}
	if job := a.retiring[t]; job != nil {
		return job
	}
	job := a.newRetireJob(t, false, allowConfirm)
	go func() {
		err := stopTabProcess(t, stopOptions{ask: true, allowConfirm: allowConfirm, grace: tabRetireGrace, force: job.force})
		if err == nil {
			t.removeChannel()
		}
		job.err = err
		close(job.done)
	}()
	return job
}

// retireTrackedTab stops a tab that stays in a.tabs until its retirement
// completes (Buddy reset/delete). wait reports that a close request was
// already written to its channel. The lifecycle action is explicit, so a busy
// or drafting Buddy may be confirmed.
func (a *app) retireTrackedTab(t *tab, wait bool) *retireJob {
	if t == nil || t.process == nil {
		return nil
	}
	if job := a.retiring[t]; job != nil {
		return job
	}
	job := a.newRetireJob(t, true, true)
	go func() {
		err := stopTabProcess(t, stopOptions{wait: wait, allowConfirm: true, grace: tabRetireGrace, force: job.force})
		job.err = err
		close(job.done)
	}()
	return job
}

// awaitRetirement joins an in-flight retirement for id before a new process
// claims the same session, so reopening cannot race the old process or its
// lock. A retirement the user explicitly approved is forced immediately so a
// reopen does not wait out the full grace; an unapproved one is allowed to
// finish its graceful window (never auto-confirming busy work or drafts).
func (a *app) awaitRetirement(id string) error {
	for t, job := range a.retiring {
		if t == nil || t.id != id {
			continue
		}
		if job.allowConfirm {
			job.requestForce()
		}
		<-job.done
		err := job.err
		delete(a.retiring, t)
		if err != nil {
			return err
		}
	}
	return nil
}

// pollRetirements finalizes completed retirements on the UI goroutine.
func (a *app) pollRetirements() {
	if len(a.retiring) == 0 {
		return
	}
	var ready []*retireJob
	for _, job := range a.retiring {
		select {
		case <-job.done:
			ready = append(ready, job)
		default:
		}
	}
	for _, job := range ready {
		t := job.tab
		err := job.err
		delete(a.retiring, t)
		if !job.finalize {
			if err != nil {
				a.alert(local("无法终止已淘汰标签的进程：", "Could not stop evicted tab process: ") + err.Error())
			}
			continue
		}
		if err != nil {
			t.closeSent = time.Time{}
			t.closeHint = ""
			a.invalidateBarLayout()
			a.barDirty = true
			a.alert(local("无法终止 Buddy 进程：", "Could not stop Buddy process: ") + err.Error())
			continue
		}
		if slices.Contains(a.tabs, t) {
			a.remove(t, nil)
		}
	}
}
