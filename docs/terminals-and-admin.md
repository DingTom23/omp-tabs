# Interactive Terminals & Administrator Commands

[简体中文](terminals-and-admin.zh-CN.md) · [Back to README](../README.md) · [Configuration](configuration.md)

Available on **Windows and Linux** (not yet available on macOS).

---

## Interactive Terminals (`shell_*`)

Every conversation includes interactive pseudo-terminals for programs that require turn-by-turn input — Python REPLs, SSH sessions, debuggers, TUI menus, or interactive shells. (Use the `bash` tool for one-off commands, or `bash` named services with `o2ctl services`, `proc://`, and `wait` for long-lived dev servers and watchers.)

### Tools

- **`shell_open`**: Starts an interactive terminal and returns its ID (`T1`, `T2`, …) and initial screen. Passing `spool_file` (ordinary non-admin terminals only) creates a new ANSI-stripped, 1-based line-numbered log file (refuses existing files) and preserves it after `shell_close`.
- **`shell_send`**: Sends text input and waits for a prompt, pattern match, output quiet window, or timeout. Also supports:
  - `keys`: Named keys (`Down`, `Tab`, `Esc`, `Shift+Tab`, `Ctrl+O`, etc.) for interactive menus and dialogs.
  - `paste`: Bracketed paste so multi-line text is inserted verbatim instead of submitted line by line.
- **`shell_read`**: Collects incremental output without sending input.
- **`shell_resize`**: Changes terminal columns and rows so TUI programs lay out cleanly.
- **`shell_query`**: Non-blocking stream inspection (never consumes `shell_read` deltas) over the 4,096-line memory ring + 128 MiB disk spool. Supports `tail`, `slice`, `search` (Go regex with optional `exclude` and `context`), `stats`, and **`screen`** (opt-in full rendered screen snapshot with dimensions, cursor position, and alt-screen state).
- **`shell_watch`**: Attaches async triggers (`add`, `list`, `remove`, `clear`) matching Go regexes and/or `on_exit`, in `once` (default) or `continuous` (burst-coalesced via `cooldown_ms`) mode with `context_before` / `context_after`. `wake: "turn"` (default) wakes the conversation asynchronously with a compact event card; `wake: "passive"` logs and shows in the watch bar without starting a turn. Manage via `/watches`, `/watches hide`, `/watches show`, `/watches clear`.
- **`shell_close`**: Terminates the terminal and every process it spawned.

Ordinary terminals run with your normal user privileges, require no settings, ask no confirmations, and end with the conversation. Outside OMP Tabs, run **`omp-tabs shell-mcp`** to expose the exact same tools to any MCP client.

---

## Administrator Commands

An agent cannot elevate its own terminal (`Start-Process -Verb RunAs` detaches output; on Linux `sudo` requires interactive password entry). OMP Tabs provides per-conversation elevated tools — **`admin_run`** and **`shell_open` with `admin: true`** (running as `root` on Linux).

Enable in [settings](configuration.md#administrator-commands) (`~/.omp/agent/omp-tabs.yml`):

```yaml
admin:
  mode: ask      # or bypass; off by default
```

### Slash Commands

- `/admin`: Inspects current mode, helper connection, and open admin terminal count; offers revocation when active (defaults to **Back**).
- `/admin status`: Checks state without launching a helper or requesting elevation.
- `/admin revoke`: Stops elevated helpers for this conversation and its subagents, closes their admin terminals (keeping ordinary terminals and history intact), and forces confirmation on the next admin request even under `bypass`. Completed OS actions cannot be undone.

---

## Windows Behavior

- **`admin_run`**: Runs one command with closed stdin (default timeout 120 s, max 1 h). Terminates all descendants in the same Windows Job Object on completion, cancellation, or timeout; fails closed if job setup fails and reports unconfirmed cleanup as an error. Use `shell_open` (`admin: true`) for persistent processes.
- **Safe path & shell resolution**: Searches `PATH` only (never the working directory; scripts there require `.\`). Uses PowerShell 7 only from Program Files or Microsoft Store, falling back to Windows PowerShell (never an arbitrary `pwsh.exe` on PATH). While active, `omp-tabs.exe` cannot be renamed or replaced.
- **Per-conversation approval**: First admin request spawns a dedicated elevated helper (Windows may display UAC). In `ask` mode, OMP Tabs prompts separately for commands, new admin terminals, and terminal input (including `Ctrl+C`) with **Allow**, **Allow for this conversation**, or **Deny** (default focus). Unanswered dialogs time out after 10 min; undisplayable requests are refused.
- **Lifecycle**: Survives tab switches; discarded on tab close, `/new`, `/resume`, `/fork`, rewind, and `/clear`. Subagents close their own channels when their run finishes.
- **Audit log**: Records timestamp, request ID, operation, decision, and outcome to `%ProgramData%\omp-tabs\admin-audit.log` (never logs commands, input text, titles, terminal IDs, or working directories). Failed decision logging blocks execution; failed outcome logging adds a warning.
- **Standalone MCP (`omp-tabs admin-mcp`)**: Exposes `admin_run` and admin terminals to external MCP clients (no standing conversation grant; `ask` confirms reads and closes too). Do not duplicate in `mcp.json` inside OMP Tabs.
- **Elevating stdio desktop automation (`omp-tabs elevate`)**: Relays stdin/stdout of an elevated stdio server (e.g. a UI automation server that needs to interact with admin windows):

```json
"cua-driver": {
  "command": "C:\\path\\to\\omp-tabs.exe",
  "args": ["elevate", "--", "C:\\path\\to\\cua-driver.exe", "mcp"]
}
```

Requires `admin.mode` set to `ask` or `bypass`, or `--mode=ask` / `--mode=bypass` before `--`. In `ask` mode, one confirmation runs before launch (note: an elevated UI driver can also click OMP Tabs approval dialogs, so `ask` no longer isolates conversations using it). Runs inside a Windows Job Object and exits with its client.

---

## Linux Behavior

- **In-pane `sudo` & approval**: First admin request spawns a helper via `sudo`. Password prompts and `ask` approvals render over the lower pane (**↑ / ↓** select, **Enter** confirm, **Esc** deny; default **Deny**). Keys typed in the initial moments after a prompt appears still route to the conversation to prevent accidental approvals; long commands must be scrolled to the end before allowing, and control/invisible characters are spelled out. Background requests mark their tab **!** without stealing focus.
- **Clean root environment**: Runs in `bash` (or `sh`/`zsh` on request) without startup files, clean `PATH` skipping non-root-writable directories, and only locale/timezone inherited.
- **Process cleanup**: Assigns each command/terminal its own cgroup so ending it stops all descendants including detached processes (systemd services remain separate). Without cgroups (e.g. containers), falls back to session/parent/env-marker matching.
- **Private binary & audit**: Helper executes from a private copy of `omp-tabs` and exits with the conversation/window. Audit log lives at `/var/log/omp-tabs/admin-audit.log`.
- **Availability**: Requires sudo rights to run commands (root launches skip the password prompt but still respect `ask`). Password entry pauses if the window is too small or covered by a full-screen sidebar. External `omp-tabs admin-mcp` opens ordinary terminals only; `omp-tabs elevate` is Windows-only. Linux approvals protect against unintended agent actions, not against hostile processes already running under your user account.
