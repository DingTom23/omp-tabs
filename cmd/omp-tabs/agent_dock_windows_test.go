package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestAgentDock(t *testing.T) {
	if os.Getenv("OMP_TABS_TEST_EXE") == "" || os.Getenv("OMP_TABS_TEST_FOLDS") != "1" {
		t.Skip("run the ConPTY fold pass")
	}
	var first atomic.Bool
	finish := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []json.RawMessage
			Messages []map[string]any
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Tools) == 0 {
			http.Error(w, "no auxiliary calls", 400)
			return
		}
		if !first.Load() && !strings.Contains(fmt.Sprint(req.Messages), "check the fruit") {
			fixtureReply(w, countedRows("Previous discussion.", 1, 90)+"Earlier reply complete.")
			return
		}
		// Keep the live agent rows in place while the user inspects them.
		if first.Swap(true) {
			select {
			case <-finish:
			case <-r.Context().Done():
			}
			return
		}

		var tasks []map[string]any
		for _, name := range []string{"Apple", "Berry", "Cherry", "Fig"} {
			tasks = append(tasks, map[string]any{"name": name, "solutionSpace": "single check", "task": "Inspect fruit " + name})
		}
		payload, _ := json.Marshal(map[string]any{"i": "Check fruit", "context": "Inspect names", "tasks": tasks})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_task\",\"type\":\"function\",\"function\":{\"name\":\"task\",\"arguments\":%q}}]},\"finish_reason\":null}]}\n\n", string(payload))
		fmt.Fprint(w, "data: {\"id\":\"chatcmpl-X\",\"model\":\"probe\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	defer close(finish)
	project := newTestProject(t, "dock", server.URL)
	w := project.start(142, 44)
	w.send("previous topic\r")
	w.has("Earlier reply complete.")
	// Wait until OMP has retired the previous turn into scrollback.
	w.wait("history ready", func(s string) bool {
		if !strings.Contains(s, "Earlier reply complete.") && strings.Contains(s, "Previous discussion.") {
			return true
		}
		w.send("\x1b[5~")
		time.Sleep(160 * time.Millisecond)
		return false
	})
	w.send("\x1b[1;5F")
	w.has("Earlier reply complete.")
	w.send("check the fruit\r")
	dockItem := func(s string) (int, int) {
		t.Helper()
		dock := false
		for i, line := range strings.Split(w.view(), "\n") {
			if strings.Contains(line, "Subagents ·") {
				dock = true
			}
			if before, _, ok := strings.Cut(line, s); ok && dock {
				return ansi.StringWidth(before) + 1, i + 1
			}
		}
		t.Fatal("not found", s, w.compact())
		return 0, 0
	}
	w.has("more — expand")
	time.Sleep(420 * time.Millisecond)
	x, y := dockItem("Apple Inspect")
	w.send(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<32;%d;%dM\x1b[<0;%d;%dm\x03", x, y, x+4, y, x+4, y))
	w.wait("drag copies agent name", func(s string) bool {
		data, _ := os.ReadFile(filepath.Join(project.home, "selection.txt"))
		return string(data) == "Apple" && !strings.Contains(s, "shared context")
	})
	w.send(strings.Repeat(fmt.Sprintf("\x1b[<64;%d;%dM", x, y), 3))
	w.wait("wheel scrolls transcript", func(s string) bool {
		return !strings.Contains(s, "╰─ ") && strings.Contains(s, "Previous discussion.")
	})
	w.send("\x1b[5~")
	w.wait("history", func(s string) bool {
		return !strings.Contains(s, "Subagents ·") && strings.Contains(s, "Previous discussion.")
	})
	w.send("\x0f")
	time.Sleep(600 * time.Millisecond)
	if strings.Contains(w.view(), "Subagents ·") {
		t.Fatal("Ctrl+O returned to bottom", w.compact())
	}
	w.send("\x1b[1;5F")
	w.has("    Inspect fruit Fig")
	w.send("\x0f")
	w.wait("live collapsed list", func(s string) bool {
		return !strings.Contains(s, "    Inspect fruit Fig") && strings.Contains(s, "more — expand")
	})
	w.click(dockItem("more — expand"))
	w.has("show less")
	w.click(dockItem("show less"))
	w.has("more — expand")
	w.click(dockItem("more — expand"))
	w.has("show less")
	w.send("\x0f")
	w.has("    Inspect fruit Fig")
	w.send("\x0f")
	w.wait("compact task", func(s string) bool {
		return !strings.Contains(s, "    Inspect fruit Fig") && strings.Contains(s, "show less")
	})
	w.click(dockItem("Fig Inspect fruit Fig"))
	w.has("shared context")
	w.has("▎ Inspect fruit Fig")
	w.send("\x1b[111;5u")
	w.has("Inspect names")
	w.send("\x1b[111;5u")
	w.wait("hide shared context", func(s string) bool {
		return !strings.Contains(s, "Inspect names") && strings.Contains(s, "shared context")
	})
	w.click(dockItem("Apple Inspect fruit Apple"))
	w.has("▎ Inspect fruit Apple")
	w.send("\x1b")
	w.has("▎ check the fruit")
}
