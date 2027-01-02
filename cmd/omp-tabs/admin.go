package main

// The admin channel lets an agent run commands as Administrator, or as root
// on Linux, without elevating the terminal it lives in. "omp-tabs admin-mcp"
// is a stdio MCP server. Inside OMP Tabs the extension starts a private one
// per conversation (--private); elsewhere an MCP client starts it, and OMP may
// share that process between sessions. On first use "omp-tabs admin-broker" is
// elevated. It owns the elevated processes and has the user approve each
// request. On Windows the server elevates it through UAC and it asks in a
// dialog of its own. On Linux the launcher elevates it through sudo and asks
// in the window; see admin_linux.go.

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/cvt"
	"github.com/DingTom23/omp-tabs/internal/stream"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// adminRequest travels from the MCP server to the broker, one per pipe connection.
type adminRequest struct {
	ID            string   `json:"id"`
	Op            string   `json:"op"` // run, open, send, read, close, cancel
	Client        string   `json:"client,omitempty"`
	Command       string   `json:"command,omitempty"`
	Shell         string   `json:"shell,omitempty"`
	Cwd           string   `json:"cwd,omitempty"`
	Timeout       int      `json:"timeout,omitempty"` // seconds
	Session       string   `json:"session,omitempty"`
	Input         string   `json:"input,omitempty"`
	Enter         bool     `json:"enter,omitempty"`
	CtrlC         bool     `json:"ctrl_c,omitempty"`
	Keys          []string `json:"keys,omitempty"`
	Paste         string   `json:"paste,omitempty"`
	WaitFor       string   `json:"wait_for,omitempty"`
	IdleMs        int      `json:"idle_ms,omitempty"`
	SpoolFile     string   `json:"spool_file,omitempty"`
	QueryMode     string   `json:"query_mode,omitempty"`
	Pattern       string   `json:"pattern,omitempty"`
	Exclude       string   `json:"exclude,omitempty"`
	FromLine      int64    `json:"from_line,omitempty"`
	ToLine        int64    `json:"to_line,omitempty"`
	Limit         int      `json:"limit,omitempty"`
	Context       int      `json:"context,omitempty"`
	WatchAction   string   `json:"watch_action,omitempty"`
	WatchID       string   `json:"watch_id,omitempty"`
	Label         string   `json:"label,omitempty"`
	OnExit        bool     `json:"on_exit,omitempty"`
	WatchMode     string   `json:"watch_mode,omitempty"`
	Wake          string   `json:"wake,omitempty"`
	ContextBefore int      `json:"context_before,omitempty"`
	ContextAfter  int      `json:"context_after,omitempty"`
	CooldownMs    int      `json:"cooldown_ms,omitempty"`
	Cols          int      `json:"cols,omitempty"`
	Rows          int      `json:"rows,omitempty"`
	Admin         bool     `json:"-"` // shell_open as Administrator; decides the side, never sent
}

// Control data is returned only to the private extension, outside the transcript.
type adminStatus struct {
	Active    bool `json:"active"`
	Granted   bool `json:"granted"`
	Terminals int  `json:"terminals"`
	Starting  bool `json:"starting,omitempty"`
}

type adminReply struct {
	Status        *adminStatus   `json:"status,omitempty"`
	Session       string         `json:"session,omitempty"` // the terminal an open created or a close found gone
	Text          string         `json:"text"`
	Error         bool           `json:"error,omitempty"`
	Events        []stream.Event `json:"events,omitempty"`
	ActiveWatches int            `json:"active_watches,omitempty"`
}

// terminalID names an Administrator terminal. A random name keeps an agent
// that shares a server with others from reaching their terminals by counting.
func terminalID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// What the elevated account is called, in replies and in dialogs.
var adminName = map[bool]string{true: "Administrator", false: "root"}[runtime.GOOS == "windows"]

func adminLabel() string {
	if runtime.GOOS == "windows" {
		return local("管理员", adminName)
	}
	return local(" root ", adminName)
}

// The user's answer to one approval.
const (
	choiceDeny = iota
	choiceAllow
	choiceConversation
)

func failed(format string, args ...any) adminReply {
	return adminReply{Text: fmt.Sprintf(format, args...), Error: true}
}

const (
	runTimeout     = 120
	maxRunTimeout  = 3600
	shellTimeout   = 30
	maxShellWait   = 600
	shellIdle      = 3000
	keepHead       = 16 << 10
	keepTail       = 48 << 10
	maxSessions    = 16
	sessionColumns = 200
	sessionRows    = 50

	minSessionColumns = 10
	maxSessionColumns = 500
	minSessionRows    = 4
	maxSessionRows    = 200
)

// toolCatalog lists the tools a server offers: interactive terminals always,
// and with admin also admin_run and the admin option of shell_open.
func toolCatalog(admin bool) []map[string]any {
	idProp := prop("string", "Terminal id from shell_open.")
	waitProps := func(extra map[string]any) map[string]any {
		props := map[string]any{
			"id":          idProp,
			"wait_for":    prop("string", "Regular expression (Go syntax) to wait for in the new output."),
			"timeout_sec": limit(prop("integer", "Longest wait. Default 30."), 1, maxShellWait),
			"idle_ms":     limit(prop("integer", "Quiet time that ends the wait. Default 3000."), 100, 600000),
		}
		maps.Copy(props, extra)
		return props
	}
	windows := runtime.GOOS == "windows"
	examples, exampleCommands := "python, ssh or gdb", "python3, ssh host or gdb -p 1234"
	if windows {
		examples, exampleCommands = "python, ssh or cdb", "python, ssh host or cdb.exe -p 1234"
	}
	openProps := map[string]any{
		"shell":       shellProp,
		"command":     prop("string", "A program command line to run in the terminal instead of a shell, for example: "+exampleCommands),
		"cwd":         prop("string", "Working directory. Defaults to the agent's working directory."),
		"timeout_sec": limit(prop("integer", "Longest wait for the first output. Default 30."), 1, maxShellWait),
		"spool_file":  prop("string", "Optional new file path (must not exist) to save the ANSI-stripped, line-numbered stream log and keep it after shell_close (local non-admin terminals only)."),
	}
	open := "Open an interactive terminal (PTY), either a shell or a program such as " + examples + ", and return its id and first screen. " +
		"Use it for programs that need an interactive terminal and turn-by-turn input, such as REPLs, debuggers, ssh, installers or TUI programs. " +
		"For one-off commands use the bash tool; for long-lived non-interactive services (dev servers, watchers, databases) use the bash tool's name, ready and notify options, then o2ctl services, proc:// and wait. " +
		"Type into it with shell_send, collect later output with shell_read, inspect history without consuming screen deltas using shell_query, attach async regex/exit triggers with shell_watch, change its size with shell_resize, and end it with shell_close. It also ends when the server serving you stops."
	if admin {
		openProps["admin"] = prop("boolean", "Run the terminal as "+adminName+". Default false.")
		open += " It runs with your normal privileges unless admin is true. Opening a terminal as " + adminName + " and typing into it may require user approval."
	}
	tools := []map[string]any{
		{"name": "shell_open", "description": open, "inputSchema": object(openProps)},
		{
			"name": "shell_send",
			"description": "Type into a terminal and return the output that follows. " +
				"Give input text, a bracketed paste, or a sequence of named keys. " +
				"It returns when the program waits at a prompt, when wait_for matches, when output has been quiet for idle_ms, when the program exits or at timeout_sec. " +
				"Call shell_read for output that arrives later.",
			"inputSchema": object(waitProps(map[string]any{
				"input":  prop("string", "Text to type. Cannot be combined with keys or paste."),
				"enter":  prop("boolean", "Press Enter after the payload. Default true for input or paste, false for keys."),
				"ctrl_c": prop("boolean", "Send Ctrl+C instead of text."),
				"keys": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
					"description": "Named keys pressed in order, e.g. [\"Down\",\"Enter\"] or [\"Ctrl+O\"]. Supports Up, Down, Left, Right, Home, End, PageUp, PageDown, Insert, Delete, Enter, Esc, Tab, Shift+Tab, Backspace, Space, F1-F12, single characters, Ctrl+<letter>, Alt+<key> and modifier combinations on navigation keys. " +
						"Cannot be combined with input, paste or ctrl_c.",
				},
				"paste": prop("string", "Text sent as a bracketed paste (ESC[200~ … ESC[201~), so multi-line text is inserted instead of submitted line by line. Cannot be combined with input, keys or ctrl_c."),
			}), "id"),
		},
		{
			"name":        "shell_read",
			"description": "Return new output from a terminal without typing. It waits the same way as shell_send.",
			"inputSchema": object(waitProps(nil), "id"),
		},
		{
			"name": "shell_query",
			"description": "Query the terminal without blocking or consuming shell_read deltas. " +
				"Use mode=tail for recent ANSI-stripped stream lines, slice for a line range [from_line, to_line], search for Go regex matches with context, stats for stream/watch status, or screen for the current rendered screen with its size, cursor and alternate-screen state.",
			"inputSchema": object(map[string]any{
				"id":        idProp,
				"mode":      map[string]any{"type": "string", "enum": []string{"tail", "slice", "search", "stats", "screen"}, "description": "Query mode. Default tail. screen snapshots the rendered screen."},
				"pattern":   prop("string", "Go regular expression to match (required for search, optional filter for tail)."),
				"exclude":   prop("string", "Go regular expression for lines to exclude."),
				"from_line": limit(prop("integer", "1-based start line number (0 means start of stream)."), 0, 1000000000),
				"to_line":   limit(prop("integer", "1-based end line number (0 means end of stream)."), 0, 1000000000),
				"limit":     limit(prop("integer", "Max lines or matches to return (1..500). Default 50 (tail/slice) or 30 (search)."), 1, stream.MaxQueryLimit),
				"context":   limit(prop("integer", "Context lines before and after each search match (0..10)."), 0, stream.MaxContext),
			}, "id"),
		},
		{
			"name": "shell_watch",
			"description": "Manage async event triggers on a terminal's output stream (e.g. debugger breakpoints, Frida send() events, tshark matches, or process exit). " +
				"When wake=turn (default), matching events wake the conversation asynchronously with line context; wake=passive records and notifies without starting a turn.",
			"inputSchema": object(map[string]any{
				"id":             idProp,
				"action":         map[string]any{"type": "string", "enum": []string{"add", "list", "remove", "clear"}, "description": "Action to perform. Defaults to add if pattern or on_exit is set, else list."},
				"watch_id":       prop("string", "Watch id to remove (required when action=remove)."),
				"label":          prop("string", "Short human-readable label for the trigger."),
				"pattern":        prop("string", "Go regular expression to trigger on."),
				"exclude":        prop("string", "Go regular expression for lines to ignore."),
				"on_exit":        prop("boolean", "Trigger when the terminal process exits."),
				"mode":           map[string]any{"type": "string", "enum": []string{"once", "continuous"}, "description": "once (default) disarms after firing; continuous coalesces hits during cooldown_ms."},
				"wake":           map[string]any{"type": "string", "enum": []string{"turn", "passive"}, "description": "turn (default) wakes the agent; passive only notifies the UI and logs to /watches."},
				"context_before": limit(prop("integer", "Lines of context before match (0..10). Default 2."), 0, stream.MaxContext),
				"context_after":  limit(prop("integer", "Lines of context after match (0..10). Default 2."), 0, stream.MaxContext),
				"cooldown_ms":    limit(prop("integer", "Coalescing window in ms for continuous mode (200..60000). Default 1500."), stream.MinCoolMs, stream.MaxCoolMs),
			}, "id"),
		},
		{
			"name":        "shell_resize",
			"description": "Resize a terminal's pseudo console to cols columns by rows rows. Use it so a TUI program can lay out at a readable size.",
			"inputSchema": object(map[string]any{
				"id":   idProp,
				"cols": limit(prop("integer", "Columns (10..500)."), minSessionColumns, maxSessionColumns),
				"rows": limit(prop("integer", "Rows (4..200)."), minSessionRows, maxSessionRows),
			}, "id", "cols", "rows"),
		},
		{
			"name":        "shell_close",
			"description": "End a terminal and every process it started.",
			"inputSchema": object(map[string]any{"id": idProp}, "id"),
		},
	}
	if !admin {
		return tools
	}
	instead := "Use this instead of sudo, su, doas or pkexec, whose password prompt you cannot answer. Your environment variables are not passed on, and files the command creates belong to root. "
	if windows {
		instead = "Use this instead of Start-Process -Verb RunAs, runas, sudo or gsudo, which open a separate window whose output you cannot read. "
	}
	run := map[string]any{
		"name": "admin_run",
		"description": "Run one command as " + adminName + " and return its exit code and output, with stdout and stderr merged. " +
			"Standard input is closed. Any remaining child processes stop when the command ends. " + instead +
			"Requests may require user approval in an OMP Tabs dialog. " +
			"A denial is the user's decision: do not repeat the same request. For interactive or long-running programs use shell_open with admin set to true.",
		"inputSchema": object(map[string]any{
			"command":     prop("string", "The command to run elevated."),
			"shell":       shellProp,
			"cwd":         prop("string", "Working directory. Defaults to the agent's working directory."),
			"timeout_sec": limit(prop("integer", "Seconds before the whole process tree is killed. Default 120."), 1, maxRunTimeout),
		}, "command"),
	}
	return append([]map[string]any{run}, tools...)
}

var shellNames, shellProp = func() ([]string, map[string]any) {
	names, about := []string{"bash", "sh", "zsh"}, "bash (default, falls back to sh), sh or zsh. Startup files are not read."
	if runtime.GOOS == "windows" {
		names, about = []string{"pwsh", "powershell", "cmd"}, "pwsh (default, falls back to Windows PowerShell), powershell for Windows PowerShell 5.1, or cmd."
	}
	return names, map[string]any{"type": "string", "enum": names, "description": about}
}()

func prop(kind, description string) map[string]any {
	return map[string]any{"type": kind, "description": description}
}

func limit(p map[string]any, lo, hi int) map[string]any {
	p["minimum"], p["maximum"] = lo, hi
	return p
}

func object(props map[string]any, required ...string) map[string]any {
	o := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}

// toolRequest checks the agent's arguments before anything is elevated.
func toolRequest(name string, raw json.RawMessage) (adminRequest, error) {
	var a struct {
		Command       string   `json:"command"`
		Shell         string   `json:"shell"`
		Cwd           string   `json:"cwd"`
		TimeoutSec    int      `json:"timeout_sec"`
		ID            string   `json:"id"`
		Input         *string  `json:"input"`
		Enter         *bool    `json:"enter"`
		CtrlC         bool     `json:"ctrl_c"`
		Keys          []string `json:"keys"`
		Paste         *string  `json:"paste"`
		WaitFor       string   `json:"wait_for"`
		IdleMs        int      `json:"idle_ms"`
		Admin         bool     `json:"admin"`
		SpoolFile     string   `json:"spool_file"`
		Mode          string   `json:"mode"`
		Pattern       string   `json:"pattern"`
		Exclude       string   `json:"exclude"`
		FromLine      int64    `json:"from_line"`
		ToLine        int64    `json:"to_line"`
		Limit         int      `json:"limit"`
		Context       int      `json:"context"`
		Action        string   `json:"action"`
		WatchID       string   `json:"watch_id"`
		Label         string   `json:"label"`
		OnExit        bool     `json:"on_exit"`
		Wake          string   `json:"wake"`
		ContextBefore *int     `json:"context_before"`
		ContextAfter  *int     `json:"context_after"`
		CooldownMs    int      `json:"cooldown_ms"`
		Cols          int      `json:"cols"`
		Rows          int      `json:"rows"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return adminRequest{}, fmt.Errorf("invalid arguments: %w", err)
		}
	}
	if a.Shell != "" && !slices.Contains(shellNames, a.Shell) {
		return adminRequest{}, fmt.Errorf("shell must be one of %s", strings.Join(shellNames, ", "))
	}
	if strings.ContainsAny(a.Command+a.Cwd+a.SpoolFile, "\x00") || a.Input != nil && strings.ContainsRune(*a.Input, 0) || a.Paste != nil && strings.ContainsRune(*a.Paste, 0) {
		return adminRequest{}, errors.New("NUL is not allowed in a command, directory, spool_file, input or paste")
	}
	if a.IdleMs > 600000 {
		return adminRequest{}, errors.New("idle_ms exceeds 600000")
	}
	if a.TimeoutSec < 0 || a.IdleMs < 0 {
		return adminRequest{}, errors.New("timeout_sec and idle_ms cannot be negative")
	}
	r := adminRequest{Command: a.Command, Shell: a.Shell, Cwd: a.Cwd, Timeout: a.TimeoutSec, Session: a.ID, WaitFor: a.WaitFor, IdleMs: a.IdleMs}
	needID := func() error {
		if strings.TrimSpace(a.ID) == "" {
			return errors.New("id is required")
		}
		return nil
	}
	switch name {
	case "admin_run":
		r.Op = "run"
		if strings.TrimSpace(a.Command) == "" {
			return r, errors.New("command is required")
		}
		r.Timeout = clampSeconds(a.TimeoutSec, runTimeout, maxRunTimeout)
	case "shell_open":
		r.Op = "open"
		r.Admin = a.Admin
		r.SpoolFile = strings.TrimSpace(a.SpoolFile)
		if r.SpoolFile != "" && r.Admin {
			return r, errors.New("spool_file is only supported on normal (non-admin) terminals; use shell_query to inspect elevated terminal streams")
		}
		r.Timeout = clampSeconds(a.TimeoutSec, shellTimeout, maxShellWait)
	case "shell_send":
		r.Op = "send"
		if a.Input != nil {
			r.Input = *a.Input
		}
		hasKeys := len(a.Keys) > 0
		hasPaste := a.Paste != nil && *a.Paste != ""
		r.Enter = a.Enter == nil || *a.Enter
		if hasKeys && a.Enter == nil {
			r.Enter = false
		}
		r.CtrlC = a.CtrlC
		if r.CtrlC && (r.Input != "" || a.Enter != nil && *a.Enter || hasKeys || hasPaste) {
			return r, errors.New("ctrl_c cannot be combined with input, enter, keys or paste")
		}
		if r.CtrlC {
			r.Enter = false
		}
		if hasKeys {
			if r.Input != "" || hasPaste {
				return r, errors.New("keys cannot be combined with input or paste")
			}
			if _, err := encodeKeys(a.Keys); err != nil {
				return r, err
			}
			r.Keys = a.Keys
		}
		if r.Input != "" && hasPaste {
			return r, errors.New("input and paste cannot be combined")
		}
		if hasPaste {
			r.Paste = *a.Paste
		}
		if r.Input == "" && !hasPaste && !hasKeys && !r.Enter && !r.CtrlC {
			return r, errors.New("nothing to send: give input, paste, keys, enter or ctrl_c")
		}
		r.Timeout = clampSeconds(a.TimeoutSec, shellTimeout, maxShellWait)
		return r, needID()
	case "shell_read":
		r.Op = "read"
		r.Timeout = clampSeconds(a.TimeoutSec, shellTimeout, maxShellWait)
		return r, needID()
	case "shell_query":
		r.Op = "query"
		if err := needID(); err != nil {
			return r, err
		}
		mode := a.Mode
		if mode == "" {
			mode = "tail"
		}
		if !slices.Contains([]string{"tail", "slice", "search", "stats", "screen"}, mode) {
			return r, fmt.Errorf("mode must be one of tail, slice, search, stats, screen")
		}
		if mode == "search" && a.Pattern == "" {
			return r, errors.New("pattern is required for search mode")
		}
		if a.Limit < 0 || a.Limit > stream.MaxQueryLimit {
			return r, fmt.Errorf("limit must be between 1 and %d", stream.MaxQueryLimit)
		}
		if a.Context < 0 || a.Context > stream.MaxContext {
			return r, fmt.Errorf("context must be between 0 and %d", stream.MaxContext)
		}
		if a.FromLine < 0 || a.ToLine < 0 {
			return r, errors.New("from_line and to_line cannot be negative")
		}
		r.QueryMode = mode
		r.Pattern = a.Pattern
		r.Exclude = a.Exclude
		r.FromLine = a.FromLine
		r.ToLine = a.ToLine
		r.Limit = a.Limit
		r.Context = a.Context
		return r, nil
	case "shell_watch":
		r.Op = "watch"
		if err := needID(); err != nil {
			return r, err
		}
		action := a.Action
		if action == "" {
			if a.Pattern != "" || a.OnExit {
				action = "add"
			} else {
				action = "list"
			}
		}
		if !slices.Contains([]string{"add", "list", "remove", "clear"}, action) {
			return r, fmt.Errorf("action must be one of add, list, remove, clear")
		}
		r.WatchAction = action
		r.WatchID = strings.TrimSpace(a.WatchID)
		switch action {
		case "add":
			if a.Pattern == "" && !a.OnExit {
				return r, errors.New("pattern or on_exit is required when action=add")
			}
			mode := a.Mode
			if mode == "" {
				mode = "once"
			}
			if mode != "once" && mode != "continuous" {
				return r, errors.New("mode must be once or continuous")
			}
			wake := a.Wake
			if wake == "" {
				wake = "turn"
			}
			if wake != "turn" && wake != "passive" {
				return r, errors.New("wake must be turn or passive")
			}
			cb, ca := 2, 2
			if a.ContextBefore != nil {
				cb = *a.ContextBefore
			}
			if a.ContextAfter != nil {
				ca = *a.ContextAfter
			}
			if cb < 0 || cb > stream.MaxContext || ca < 0 || ca > stream.MaxContext {
				return r, fmt.Errorf("context_before and context_after must be between 0 and %d", stream.MaxContext)
			}
			if a.CooldownMs != 0 && (a.CooldownMs < stream.MinCoolMs || a.CooldownMs > stream.MaxCoolMs) {
				return r, fmt.Errorf("cooldown_ms must be between %d and %d", stream.MinCoolMs, stream.MaxCoolMs)
			}
			r.Label = a.Label
			r.Pattern = a.Pattern
			r.Exclude = a.Exclude
			r.OnExit = a.OnExit
			r.WatchMode = mode
			r.Wake = wake
			r.ContextBefore = cb
			r.ContextAfter = ca
			r.CooldownMs = a.CooldownMs
		case "remove":
			if r.WatchID == "" {
				return r, errors.New("watch_id is required when action=remove")
			}
		}
		return r, nil
	case "shell_resize":
		r.Op = "resize"
		if err := needID(); err != nil {
			return r, err
		}
		if a.Cols < minSessionColumns || a.Cols > maxSessionColumns {
			return r, fmt.Errorf("cols must be between %d and %d", minSessionColumns, maxSessionColumns)
		}
		if a.Rows < minSessionRows || a.Rows > maxSessionRows {
			return r, fmt.Errorf("rows must be between %d and %d", minSessionRows, maxSessionRows)
		}
		r.Cols, r.Rows = a.Cols, a.Rows
		return r, nil
	case "shell_close":
		r.Op = "close"
		return r, needID()
	default:
		return r, fmt.Errorf("unknown tool %q", name)
	}
	return r, nil
}

func clampSeconds(v, fallback, most int) int {
	if v <= 0 {
		return fallback
	}
	return min(v, most)
}

// adminCaller reaches a broker: the elevated helper, or the terminals served
// in this process. Cancelling ctx withdraws the request.
type adminCaller func(ctx context.Context, r adminRequest) adminReply

type liveRequest struct{ cancel context.CancelFunc }

type mcpServer struct {
	private    bool
	admin      adminCaller // the elevated helper; nil when the elevated tools are off
	local      adminCaller // terminals at the caller's own privilege
	owners     sync.Map    // terminal id -> "admin" or "local"
	cwd        string
	client     atomic.Value // string
	mu         sync.Mutex
	out        io.Writer
	seq        atomic.Int64
	live       sync.Map // canonical JSON-RPC id -> *liveRequest
	wg         sync.WaitGroup
	pollMu     sync.Mutex
	pollCancel context.CancelFunc
	pollAgain  bool
	pollClosed bool
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// serve reads newline-delimited JSON-RPC until the client closes stdin.
func (s *mcpServer) serve(in io.Reader) error {
	s.client.Store("")
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if line[0] == '[' { // batches from protocol 2025-03-26
			var batch []json.RawMessage
			if err := json.Unmarshal([]byte(line), &batch); err != nil {
				s.reply(nil, nil, &rpcError{-32700, "parse error"})
				continue
			}
			for _, m := range batch {
				s.handle(m)
			}
			continue
		}
		s.handle(json.RawMessage(line))
	}
	s.live.Range(func(_, v any) bool { v.(*liveRequest).cancel(); return true })
	s.stopAdminWatchPoll(true)
	s.wg.Wait()
	return sc.Err()
}

func (s *mcpServer) notify(method string, params any) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.out.Write(append(b, '\n'))
}

func (s *mcpServer) ensureAdminWatchPoll() {
	if s.admin == nil {
		return
	}
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	if s.pollClosed {
		return
	}
	if s.pollCancel != nil {
		// An in-flight poll may have taken its snapshot before this add.
		s.pollAgain = true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.pollCancel = cancel
	s.pollAgain = false
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		for ctx.Err() == nil {
			out := s.admin(ctx, adminRequest{
				ID:      fmt.Sprintf("%d-poll-%d", os.Getpid(), s.seq.Add(1)),
				Op:      "watch_poll",
				Timeout: 20,
			})
			if ctx.Err() != nil {
				return
			}
			for _, ev := range out.Events {
				s.notify("omp-tabs/watch_event", ev)
			}
			s.pollMu.Lock()
			if ctx.Err() != nil {
				// Revoked. A newer poll might already own pollCancel.
				s.pollMu.Unlock()
				return
			}
			if !s.pollAgain && (out.Error || (out.ActiveWatches == 0 && len(out.Events) == 0)) {
				s.pollCancel = nil
				s.pollMu.Unlock()
				return
			}
			s.pollAgain = false
			s.pollMu.Unlock()
		}
	}()
}

func (s *mcpServer) stopAdminWatchPoll(closing bool) {
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	s.pollClosed = s.pollClosed || closing
	if s.pollCancel != nil {
		s.pollCancel()
		s.pollCancel = nil
	}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *mcpServer) reply(id json.RawMessage, result any, e *rpcError) {
	if id == nil && e == nil {
		return
	}
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if id == nil {
		msg["id"] = nil
	}
	if e != nil {
		msg["error"] = e
	} else {
		msg["result"] = result
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.out.Write(append(b, '\n'))
}

// MCP request IDs are strings or integers. Keep "1" and 1 distinct, but
// match different JSON escapes of the same string for cancellation.
func requestKey(id json.RawMessage) (string, bool) {
	if len(id) == 0 {
		return "", false
	}
	if id[0] == '"' {
		var key string
		if json.Unmarshal(id, &key) != nil {
			return "", false
		}
		return "s:" + key, true
	}
	if (id[0] == '-' || id[0] >= '0' && id[0] <= '9') && !strings.ContainsAny(string(id), ".eE") {
		if string(id) == "-0" {
			return "0", true
		}
		return string(id), true
	}
	return "", false
}

func (s *mcpServer) handle(raw json.RawMessage) {
	var m rpcMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		s.reply(nil, nil, &rpcError{-32700, "parse error"})
		return
	}
	if m.Method == "" {
		return // a response to something we never send
	}
	key, valid := requestKey(m.ID)
	if m.JSONRPC != "2.0" || m.ID != nil && !valid {
		s.reply(nil, nil, &rpcError{-32600, "invalid request"})
		return
	}
	if !valid && !strings.HasPrefix(m.Method, "notifications/") {
		return
	}
	switch m.Method {
	case "omp-tabs/status":
		// Private control message. This never starts a helper or runs a command.
		if !s.private {
			s.reply(m.ID, nil, &rpcError{-32601, "method not found"})
			return
		}
		if s.admin == nil {
			s.reply(m.ID, adminStatus{}, nil)
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			out := s.admin(context.Background(), adminRequest{Op: "status"})
			if out.Status == nil {
				s.reply(m.ID, nil, &rpcError{-32603, "status unavailable"})
				return
			}
			s.reply(m.ID, out.Status, nil)
		}()
	case "omp-tabs/revoke":
		// Private control message: end the elevated helper with its terminals
		// and grant. Terminals at the user's own privilege stay open.
		if !s.private {
			s.reply(m.ID, nil, &rpcError{-32601, "method not found"})
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.stopAdminWatchPoll(false)
			if s.admin != nil {
				s.admin(context.Background(), adminRequest{ID: fmt.Sprintf("%d-%d", os.Getpid(), s.seq.Add(1)), Op: "revoke"})
			}
			s.owners.Range(func(id, side any) bool {
				if side == "admin" {
					s.owners.Delete(id)
				}
				return true
			})
			s.reply(m.ID, map[string]any{"revoked": true}, nil)
		}()
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
			ClientInfo      struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"clientInfo"`
		}
		_ = json.Unmarshal(m.Params, &p)
		s.client.Store(strings.TrimSpace(p.ClientInfo.Name + " " + p.ClientInfo.Version))
		chosen := mcpVersions[0]
		for _, v := range mcpVersions {
			if v == p.ProtocolVersion {
				chosen = v
			}
		}
		name, instructions := "omp-tabs-shell", "Run interactive programs such as REPLs, debuggers and ssh in a terminal: shell_open, shell_send, shell_read and shell_close."
		if s.admin != nil {
			name, instructions = "omp-tabs-admin", "Run commands as "+adminName+" with admin_run. "+
				"For interactive or long-running programs open a terminal with shell_open, with admin set to true to run it as "+adminName+". "
			if runtime.GOOS == "windows" {
				instructions += "Never elevate with Start-Process -Verb RunAs, runas, sudo or gsudo: their output never comes back."
			} else {
				instructions += "Never elevate with sudo, su, doas or pkexec: nobody can answer their password prompt."
			}
		}
		s.reply(m.ID, map[string]any{
			"protocolVersion": chosen,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": name, "version": version},
			"instructions":    instructions,
		}, nil)
	case "ping":
		s.reply(m.ID, map[string]any{}, nil)
	case "tools/list":
		s.reply(m.ID, map[string]any{"tools": toolCatalog(s.admin != nil)}, nil)
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Meta      struct {
				Client string `json:"omp-tabs/client"` // the conversation asking, as the extension names it
			} `json:"_meta"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			s.reply(m.ID, nil, &rpcError{-32602, "invalid params"})
			return
		}
		r, err := toolRequest(p.Name, p.Arguments)
		if err != nil {
			s.reply(m.ID, toolResult(failed("%v", err)), nil)
			return
		}
		target, side, err := s.route(p.Name, r)
		if err != nil {
			s.reply(m.ID, toolResult(failed("%v", err)), nil)
			return
		}
		if r.Cwd == "" && r.Op != "send" && r.Op != "read" && r.Op != "close" {
			r.Cwd = s.cwd
		}
		r.ID = fmt.Sprintf("%d-%d", os.Getpid(), s.seq.Add(1))
		r.Client, _ = s.client.Load().(string)
		r.Client = shorten(strings.ReplaceAll(r.Client, "\x00", ""), 120)
		if c := strings.TrimSpace(p.Meta.Client); c != "" {
			r.Client = shorten(strings.ReplaceAll(c, "\x00", ""), 120)
		}
		ctx, cancel := context.WithCancel(context.Background())
		pending := &liveRequest{cancel}
		if _, exists := s.live.LoadOrStore(key, pending); exists {
			cancel()
			s.reply(m.ID, nil, &rpcError{-32600, "duplicate pending request ID"})
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer cancel()
			out := target(ctx, r)
			switch {
			case r.Op == "open" && out.Session != "" && !out.Error:
				s.owners.Store(out.Session, side)
			case r.Op == "watch" && side == "admin" && !out.Error:
				// A once watch can fire before the add reply. Drain its
				// queued event even if the active count already reached zero.
				if r.WatchAction == "add" || out.ActiveWatches > 0 {
					s.ensureAdminWatchPoll()
				}
			case r.Op == "close" && out.Session != "" && out.Session == terminalKey(r.Session):
				// Forget a terminal only once its side no longer has it. After a
				// denied, cancelled or failed close it still runs and stays reachable.
				s.owners.CompareAndDelete(out.Session, side)
			}
			if s.live.CompareAndDelete(key, pending) && ctx.Err() == nil {
				s.reply(m.ID, toolResult(out), nil)
			}
		}()
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			cancelKey, ok := requestKey(p.RequestID)
			if !ok {
				return
			}
			if v, ok := s.live.LoadAndDelete(cancelKey); ok {
				v.(*liveRequest).cancel()
			}
		}
	default:
		if m.ID != nil {
			s.reply(m.ID, nil, &rpcError{-32601, "method not found: " + m.Method})
		}
	}
}

// route picks the side that serves a request: admin_run and Administrator
// terminals go to the elevated helper, and later terminal requests to
// whichever side opened that terminal.
func (s *mcpServer) route(tool string, r adminRequest) (adminCaller, string, error) {
	switch r.Op {
	case "run":
		if s.admin == nil {
			return nil, "", fmt.Errorf("unknown tool %q", tool)
		}
		return s.admin, "admin", nil
	case "open":
		if r.Admin {
			if s.admin == nil {
				return nil, "", fmt.Errorf("terminals as %s are not enabled here", adminName)
			}
			return s.admin, "admin", nil
		}
		if s.local == nil {
			return nil, "", errors.New("terminals are not available here")
		}
		return s.local, "local", nil
	}
	side, ok := s.owners.Load(terminalKey(r.Session))
	switch {
	case ok && side == "admin" && s.admin != nil:
		return s.admin, "admin", nil
	case ok && side == "local" && s.local != nil:
		return s.local, "local", nil
	}
	return nil, "", fmt.Errorf("no terminal %q; open one with shell_open", r.Session)
}

// terminalKey matches how the broker looks up an id the agent typed.
func terminalKey(id string) string { return strings.TrimPrefix(strings.TrimSpace(id), "#") }

func toolResult(r adminReply) map[string]any {
	text := r.Text
	if text == "" {
		text = "(no output)"
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": r.Error}
}

func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// clip keeps the start and the end of long output, where errors usually are.
func clip(b []byte) string {
	if len(b) <= keepHead+keepTail {
		return string(b)
	}
	// Never split a character: step at most three bytes to a rune start.
	cut, from := keepHead, len(b)-keepTail
	for i := 0; i < 3 && !utf8.RuneStart(b[cut]); i++ {
		cut--
	}
	for i := 0; i < 3 && !utf8.RuneStart(b[from]); i++ {
		from++
	}
	head, tail := b[:cut], b[from:]
	return fmt.Sprintf("%s\n… %d bytes omitted …\n%s", head, len(b)-len(head)-len(tail), tail)
}

// screenLog turns a terminal into text for the agent: lines scrolled off the
// top since the last read, followed by the visible screen. Each read returns
// only lines that changed, starting from the first line that differs.
type screenLog struct {
	vt      *cvt.Emulator
	title   string
	pending []string // scrolled off since the last read
	dropped int
	shown   []string // the screen at the last read
}

const pendingLimit = 5000

func newScreenLog(w, h int) *screenLog {
	s := &screenLog{vt: cvt.NewEmulator(w, h)}
	s.vt.SetCallbacks(cvt.Callbacks{Title: func(name string) { s.title = name }})
	s.vt.SetScrollbackSize(1)
	s.vt.Scrollback().SetSink(func(l uv.Line) {
		s.pending = append(s.pending, strings.TrimRight(l.String(), " "))
		if len(s.pending) > pendingLimit {
			cut := len(s.pending) - pendingLimit
			s.pending = append(s.pending[:0], s.pending[cut:]...)
			s.dropped += cut
		}
	})
	return s
}

func (s *screenLog) screen() []string {
	w, h := s.vt.Width(), s.vt.Height()
	rows := make([]string, h)
	line := make(uv.Line, w)
	for y := range h {
		for x := range w {
			if c := s.vt.CellAt(x, y); c != nil {
				line[x] = *c
			} else {
				line[x] = uv.Cell{}
			}
		}
		rows[y] = strings.TrimRight(line.String(), " ")
	}
	last := len(rows)
	for last > 0 && rows[last-1] == "" {
		last--
	}
	if cur := s.vt.CursorPosition().Y + 1; cur > last && cur <= len(rows) {
		last = cur
	}
	return rows[:last]
}

// snapshot renders the visible screen with its geometry and cursor state.
// It changes nothing shell_read would later return.
func (s *screenLog) snapshot() string {
	w, h := s.vt.Width(), s.vt.Height()
	pos := s.vt.CursorPosition()
	mode := "normal-screen"
	if s.vt.IsAltScreen() {
		mode = "alt-screen"
	}
	cursor := fmt.Sprintf("cursor row %d col %d", pos.Y+1, pos.X+1)
	if s.vt.CursorHidden() {
		cursor += " hidden"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[screen %dx%d · %s · %s", w, h, mode, cursor)
	if s.title != "" {
		fmt.Fprintf(&b, " · title %q", shorten(s.title, 120))
	}
	b.WriteString("]")
	rows := s.screen()
	if len(rows) == 0 {
		b.WriteString("\n(blank screen)")
		return b.String()
	}
	const limit = 32 << 10
	for i, row := range rows {
		if b.Len()+len(row)+1 > limit {
			fmt.Fprintf(&b, "\n… %d more rows omitted …", len(rows)-i)
			break
		}
		b.WriteByte('\n')
		b.WriteString(row)
	}
	return b.String()
}

// delta returns what changed since the last committed read.
func (s *screenLog) delta(commit bool) string {
	cur := s.screen()
	all := append(append([]string(nil), s.pending...), cur...)
	k := 0
	if s.dropped == 0 {
		for k < len(all) && k < len(s.shown) && all[k] == s.shown[k] {
			k++
		}
	}
	out := all[k:]
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	text := strings.Join(out, "\n")
	if s.dropped > 0 {
		text = fmt.Sprintf("… %d earlier lines dropped …\n%s", s.dropped, text)
	}
	if commit {
		s.pending, s.dropped, s.shown = s.pending[:0], 0, cur
	}
	return text
}

// waiting reports whether the program sits at a prompt: the cursor rests at
// the end of the last line and that line ends like a prompt.
func (s *screenLog) waiting() bool {
	rows := s.screen()
	pos := s.vt.CursorPosition()
	if len(rows) == 0 || pos.Y != len(rows)-1 || s.vt.IsAltScreen() {
		return false
	}
	line := rows[pos.Y]
	trimmed := strings.TrimRight(line, " ")
	if trimmed == "" {
		return false
	}
	if w := ansi.StringWidth(trimmed); pos.X < w || pos.X > w+1 {
		return false
	}
	// Shells end with > $ #, questions with : ? or a choice like (y/n) or [Y/n].
	return strings.ContainsAny(trimmed[len(trimmed)-1:], ">$#:?)]")
}

// waitPlan describes when a session read is complete.
type waitPlan struct {
	fresh   bool // a send must wait for its own output, even if the previous read left text
	timeout time.Duration
	idle    time.Duration
	match   func(string) bool
	typed   string // what a send typed: its echo never satisfies match
}

func planFor(r adminRequest, compile func(string) (func(string) bool, error)) (waitPlan, error) {
	p := waitPlan{fresh: r.Op == "send" || r.Op == "open", timeout: time.Duration(clampSeconds(r.Timeout, shellTimeout, maxShellWait)) * time.Second, idle: shellIdle * time.Millisecond}
	if r.Op == "send" && !r.CtrlC {
		switch {
		case len(r.Keys) > 0:
			p.typed = ""
		case r.Paste != "":
			p.typed = r.Paste
		default:
			p.typed = r.Input
		}
	}
	if r.IdleMs > 0 {
		p.idle = time.Duration(r.IdleMs) * time.Millisecond
	}
	if r.WaitFor != "" {
		m, err := compile(r.WaitFor)
		if err != nil {
			return p, fmt.Errorf("wait_for: %w", err)
		}
		p.match = m
	}
	return p, nil
}

// matches tests wait_for against the new output without the terminal's echo
// of what was just typed, so "build; echo DONE" waits for DONE from the build
// rather than finding it in the command line.
func (p waitPlan) matches(text string) bool {
	return p.match != nil && p.match(withoutEcho(text, p.typed))
}

// withoutEcho removes the echo of typed from text: each typed line at its
// first place after the previous one, even where the screen wrapped it or
// dropped its trailing spaces, and the start of a line whose echo is still
// arriving at the end of text. Lines that never appear leave text as it is.
func withoutEcho(text, typed string) string {
	pos := 0
	for _, line := range strings.FieldsFunc(typed, func(r rune) bool { return r == '\r' || r == '\n' }) {
		want, _ := squeezed(line)
		if want == "" {
			continue
		}
		hay, at := squeezed(text[pos:])
		if i := strings.Index(hay, want); i >= 0 {
			start, end := pos+at[i], pos+at[i+len(want)-1]+1
			text, pos = text[:start]+text[end:], start
			continue
		}
		for n := len(want) - 1; n > 0; n-- {
			if utf8.RuneStart(want[n]) && strings.HasSuffix(hay, want[:n]) {
				text = text[:pos+at[len(hay)-n]]
				break
			}
		}
		break
	}
	return text
}

// squeezed returns s without white space, and for each byte kept its offset in s.
func squeezed(s string) (string, []int) {
	var b strings.Builder
	at := make([]int, 0, len(s))
	for i, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		_, n := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+n])
		for k := range n {
			at = append(at, i+k)
		}
	}
	return b.String(), at
}

// adminMain runs the admin subcommands. It reports whether args named one.
func adminMain(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "admin-mcp":
		bypass, private := false, false
		s, problems := loadSettings(settingsPath())
		if len(problems) == 0 {
			bypass = s.admin == "bypass"
		} else {
			fmt.Fprintln(os.Stderr, "omp-tabs.yml:", problems[0])
		}
		for _, a := range args[1:] {
			switch a {
			case "--mode=bypass":
				bypass = true
			case "--mode=ask":
				bypass = false
			case "--private":
				// Only the OMP Tabs extension passes this: the server then serves
				// one conversation, so its dialog may offer to allow the rest of it.
				private = true
			default:
				return true, fmt.Errorf("unknown option %q; use --mode=ask or --mode=bypass", a)
			}
		}
		cwd, _ := os.Getwd()
		call, stop := adminClient(bypass, private)
		defer stop()
		srv := &mcpServer{admin: call, private: private, cwd: cwd, out: os.Stdout}
		local, closeLocal := localTerminals(func(ev stream.Event) { srv.notify("omp-tabs/watch_event", ev) })
		defer closeLocal()
		srv.local = local
		return true, srv.serve(os.Stdin)
	case "shell-mcp":
		// Interactive terminals at the caller's own privilege, nothing elevated.
		private := false
		for _, a := range args[1:] {
			if a != "--private" {
				return true, fmt.Errorf("unknown option %q", a)
			}
			private = true
		}
		cwd, _ := os.Getwd()
		srv := &mcpServer{private: private, cwd: cwd, out: os.Stdout}
		local, closeLocal := localTerminals(func(ev stream.Event) { srv.notify("omp-tabs/watch_event", ev) })
		defer closeLocal()
		srv.local = local
		return true, srv.serve(os.Stdin)
	case "admin-broker":
		return true, adminBroker(args[1:])
	case "tool-catalog":
		// The OMP Tabs extension registers the same tools from this list.
		admin := false
		for _, a := range args[1:] {
			if a != "--admin" {
				return true, fmt.Errorf("unknown option %q; use: omp-tabs tool-catalog [--admin]", a)
			}
			admin = true
		}
		return true, json.NewEncoder(os.Stdout).Encode(map[string]any{"tools": toolCatalog(admin)})
	case "elevate":
		configured := ""
		if s, problems := loadSettings(settingsPath()); len(problems) == 0 {
			configured = s.admin
		} else {
			fmt.Fprintln(os.Stderr, "omp-tabs.yml:", problems[0])
		}
		mode, command, err := elevateArgs(args[1:], configured)
		if err != nil {
			return true, err
		}
		return true, adminElevate(mode, command)
	case "elevate-host":
		return true, adminElevateHost(args[1:])
	}
	return false, nil
}

// elevateArgs reads "omp-tabs elevate [--mode=ask|bypass] -- program [args...]".
// It runs a stdio program, typically an MCP server, as Administrator. That
// needs admin.mode set to ask or bypass, or the same --mode option.
func elevateArgs(args []string, configured string) (mode string, command []string, err error) {
	mode = configured
	for i, a := range args {
		if a == "--" {
			command = args[i+1:]
			break
		}
		switch a {
		case "--mode=ask", "--mode=bypass":
			mode = strings.TrimPrefix(a, "--mode=")
		default:
			return "", nil, fmt.Errorf("unknown option %q; use: omp-tabs elevate [--mode=ask|bypass] -- program [args...]", a)
		}
	}
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return "", nil, errors.New("nothing to run; use: omp-tabs elevate [--mode=ask|bypass] -- program [args...]")
	}
	if mode != "ask" && mode != "bypass" {
		return "", nil, errors.New("elevate needs admin.mode set to ask or bypass in omp-tabs.yml, or --mode=ask or --mode=bypass")
	}
	return mode, command, nil
}
