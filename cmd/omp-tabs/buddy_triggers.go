package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	buddyTriggerInbox    = "triggers-inbox.jsonl"
	buddyTriggerInboxMax = 64 * 1024
)

type buddyTriggerInboxEvent struct {
	V    int                  `json:"v"`
	Kind string               `json:"kind"`
	ID   string               `json:"id"`
	At   int64                `json:"at"` // Unix milliseconds
	Tab  buddyTriggerInboxTab `json:"tab"`
}

type buddyTriggerInboxTab struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	Title string `json:"title,omitempty"`
	PID   int    `json:"pid,omitempty"`
}

// queueBuddyTabCompleted hands a background tab's completed turn to the
// Buddy extension through its state inbox, then wakes dormant/closed Buddy in
// the background. The extension consumes the inbox during its normal poll,
// applies the tabCompleted setting and throttles duplicates.
func (a *app) queueBuddyTabCompleted(t *tab, seq uint64) {
	if t == nil || t.buddy || t == a.active || a.active == nil || seq == 0 {
		return
	}
	if !a.settings.triggers.TabCompleted || !a.buddyEnabled() {
		return
	}
	root := a.buddySessionRoot()
	if root == "" || t.id == "" {
		return
	}
	pid := 0
	if t.process != nil {
		pid = t.process.Pid
	}
	name := clean(t.customName)
	if name == "" {
		name = clean(t.name)
	}
	event := buddyTriggerInboxEvent{
		V: 1, Kind: "tab_completed",
		ID:  "tab:" + t.id + ":" + strconv.FormatUint(seq, 10),
		At:  time.Now().UnixMilli(),
		Tab: buddyTriggerInboxTab{ID: t.id, Name: name, Title: clean(t.name), PID: pid},
	}
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	dir := buddyStateDirFor(root)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	path := filepath.Join(dir, buddyTriggerInbox)
	if info, err := os.Stat(path); err == nil && info.Size() >= buddyTriggerInboxMax {
		old := path + ".old"
		_ = os.Remove(old)
		_ = os.Rename(path, old)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()

	if bt := a.buddyTab(); bt != nil {
		if bt.dormant && bt.id != "" {
			_ = a.openTabInBackground(bt.id, "", "")
		}
	} else {
		a.openBuddyTab(false)
	}
}
