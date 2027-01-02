package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const rosterFile = "roster.json"

type rosterEntry struct {
	Number  int    `json:"number"`
	ID      string `json:"id"`
	PID     int    `json:"pid,omitempty"`
	Name    string `json:"name,omitempty"`
	Title   string `json:"title,omitempty"`
	Buddy   bool   `json:"buddy,omitempty"`
	Dormant bool   `json:"dormant,omitempty"`
	Serial  int    `json:"serial,omitempty"`
	// Started is the process creation time in Unix nanoseconds. It lets the
	// next launch distinguish this tab's process from a reused PID.
	Started int64 `json:"started,omitempty"`
}

// tabChannelSerial extracts the launcher's start serial from a tab's control
// channel (<serial>.close), so extensions can associate roster entries with
// the matching .state/.subs/.role files without relying on the one-shot .id
// message file.
func tabChannelSerial(channel string) int {
	if channel == "" {
		return 0
	}
	base := filepath.Base(channel)
	head, _, _ := strings.Cut(base, ".")
	n, err := strconv.Atoi(head)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

type rosterDoc struct {
	Version int           `json:"v"`
	Folder  string        `json:"folder,omitempty"`
	Tabs    []rosterEntry `json:"tabs"`
}

// writeRoster publishes this window's ephemeral tab numbers, custom names,
// auto titles and live PIDs to controlDir/roster.json so extensions can show
// compact anchors (#N, ◇ Buddy) and address tabs by #N without leaking window
// layout into session JSONL, memory or wire messages.
func (a *app) writeRoster() {
	if a.controlDir == "" || a.booting {
		return
	}
	doc := rosterDoc{
		Version: 1,
		Folder:  a.folder,
		Tabs:    make([]rosterEntry, 0, len(a.tabs)),
	}
	for _, t := range a.tabs {
		if t == nil || (!t.buddy && t.id == "") {
			continue
		}
		pid := 0
		var started int64
		if !t.dormant && t.process != nil && !tabProcessDone(t) && !processTreeStopped(t) {
			pid = t.process.Pid
			if !t.processStarted.IsZero() {
				started = t.processStarted.UnixNano()
			}
		}
		dormant := t.dormant || (t.process != nil && pid == 0)
		serial := 0
		if !dormant {
			serial = tabChannelSerial(t.channel)
		}
		doc.Tabs = append(doc.Tabs, rosterEntry{
			Number:  t.number,
			ID:      t.id,
			PID:     pid,
			Name:    t.customName,
			Title:   t.name,
			Buddy:   t.buddy,
			Dormant: dormant,
			Serial:  serial,
			Started: started,
		})
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return
	}
	encoded := string(data)
	if encoded == a.rosterLast {
		return
	}
	dst := filepath.Join(a.controlDir, rosterFile)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		if err := os.WriteFile(dst, data, 0600); err != nil {
			return
		}
	}
	a.rosterLast = encoded
}

func (a *app) removeRoster() {
	if a.controlDir == "" {
		return
	}
	dst := filepath.Join(a.controlDir, rosterFile)
	_ = os.Remove(dst)
	_ = os.Remove(dst + ".tmp")
	a.rosterLast = ""
}
