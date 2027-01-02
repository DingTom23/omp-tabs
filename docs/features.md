# Core Features, Prompts & Preferences

[简体中文](features.zh-CN.md) · [Back to README](../README.md) · [Configuration](configuration.md)

This reference covers the detailed behavior of OMP Tabs' command folding, session restoration, read-only viewer, prompts & system prompt overrides, Shiori companion, preferences, and operational boundaries.

---

## Command Groups, Folding & Live Look

One column of dots marks what the model says, with its commands indented below.

- **Newest group**: Opens automatically without a background box and shows each step with the last two lines of output. Hovering any foldable command group or card lights up its left accent rail (`▎`), foreground text, and `#ref ▸` handle without painting a background block.
- **Live motion**: A running command's dot breathes and counts elapsed time. Set [`appearance.motion`](configuration.md#motion-and-command-groups) to `full` for a theme-tinted sweep across the text. A finished command flashes and turns green, or red on failure. When the model replies next, the group collapses into one gray line; groups you opened manually stay open.
- **Quiet guardrails**: Only a group at the bottom of the screen animates. In a short window, with a long detail open, or with another card below it, the group holds still and updates on completion. Reducing Motion in OMP stops animations too. Without truecolor, moving light and tints are omitted.
- **Descriptions & errors**: Commands with model descriptions show the description first with the raw command dimmed after it. Failed commands highlight only the error lines in red (or all lines if none match) and open scrolled near the error with a red rail beside the output.
- **Turn timestamps**: A dim timestamp under the final reply shows local completion time (or interruption time for cancelled turns). Earlier dates include month and day, plus the year for previous years.

### Navigating & Toggling Cards

- Click a group to list its commands, then click an individual row to toggle its input, output, duration, and status. Single commands open directly. Long commands show a few steps above the output; click **Full command** to view the original.
- Use the mouse wheel or click the arrowed line counts to page through long output; scrolling past either end continues scrolling the conversation.
- **Ctrl+O** toggles the selected card, or all native tool cards when nothing is selected. **Ctrl+Shift+O** always toggles native details across the conversation. **Alt+F7** / **Alt+F8** select the previous / next foldable card and scroll it into view.
- **PgUp / PgDn** page through the last selected multi-page detail. Click inside another open card to target it; collapse it or click outside to resume paging the transcript.
- **Smart expansion**: At the bottom, expanding any group or command lifts the transcript above it like new output until the clicked row reaches the top, and collapsing lowers it back. While reading history, the clicked row stays anchored and opens downward, scrolling only as much as needed to keep the expanded view visible.
- **Bottom-anchored composer**: The Prompt editor stays pinned to the bottom of the viewport even on short or fresh sessions (matching Claude Code's layout), with working progress and background jobs attached directly above it. When OMP leaves blank rows after a collapse on longer chats, earlier output fills the space above via scrollback.

### Tool-Specific Cards

- **`read`**: Leads with the recorded text and source line numbers when available; parameters follow. Historical reads never reload a newer file from disk.
- **`edit`**: Leads with the saved diff (red deletions, green additions) or before/after snapshots when available.
- **`write`**: Shows change counts in the summary and numbered deletions/additions in the detail. Footer pagination counts wrapped screen rows. For local files, the extension verifies OMP's saved change journal and snapshots (including on resume); unverified writes are labeled as fallback previews, and failed writes show request + error.
- **`MCP`**: Shows server, tool, and argument count. Expanded calls list named parameters, indented objects, indexed arrays, and separate result/error blocks (falling back to the registered identifier if original names are unavailable). Be mindful that expanded arguments may include sensitive values.
- **Administrator & interactive terminals**: `admin_run` counts as a command with an amber **Admin** badge even when collapsed; open **Raw receipt** for exit code, execution identity, and cleanup state. `shell_open`, `shell_send`, `shell_read`, `shell_query`, `shell_watch`, `shell_resize`, and `shell_close` link to the same terminal via **T1**, **T2**, etc. (rebuilt on resume without reconnecting). **Show input** / **Copy input** inspect or copy a single send's text without altering OMP records.
- **Extension tools**: Registry-identified extension tools share the MCP parameter tree and result layout. Unrecognized tools keep their native display.
- **Grouping rules**: Actions follow invocation order. File changes reported by `bash` and `eval` appear directly beneath the command that produced them. Ordinary edits, writes, and embedded file changes stay inside the current group so edit-and-test loops fold into one row; a new group starts only when OMP emits a standalone summary block, marks a reply as retried/slow/silent mid-stream, or inserts a **Compaction**, branch summary, or handoff card (duplicate compaction completion notices fold away).
- **Notices & late diagnostics**: Rule hits, Todo reminders/updates, background results, and skills use `#N1`, `#N2` references and start as a single row. Late diagnostics fold into the write/edit group that triggered them, displaying file and error counts in the heading and an expandable diagnostic row inside. Questions, approvals, and running agents keep native controls. Detail rendering caps at ~1M characters or 30,000 lines per item.

### Subagent Lists

In **Subagents**, click **… N more — expand** or **… show less** to resize the list. Click an agent row to inspect its live conversation and tool calls; press **Esc** with an empty composer to return to the main session. **Ctrl+O** toggles native tool details and shared context inside an agent. Leave OMP's `tui.mouse` at `false` so OMP Tabs handles drag selection and wheel scrolling cleanly.

---

## Shiori (栞) Companion & Transparent Compositor

OMP Tabs ships a native Go zero-flicker transparent sprite compositor featuring **Shiori (栞)** — named after the Japanese word for *bookmark / tab*.

- **Commands**: `/shiori [auto | welcome | mini | off | replay | icon]` (alias `/girl`). All Go-routed toggles take effect silently without cluttering your chat transcript.
- **Modes**:
  - `auto` (default): Shows the right-aligned animated **Welcome Stage** (entrance push-glasses + 3-frame lens glint + 8-frame breathing hair breeze + left OMP-TABS banner & live startup info) on fresh empty tabs, then transitions seamlessly to **Mini Shiori** once you start chatting.
  - `welcome`: Keeps the Welcome Stage portrait active.
  - `mini` (aliases `chibi`, `pet`): Places a 16×7 pixel **Mini Shiori** standing flush on top of your bottom-pinned Prompt editor. She walks, reads (3-frame page flip), naps, peeks curiously when you type, works alongside busy turns, alerts on approvals, and celebrates (`jump → dance → jump`) when a turn finishes.
  - `off`: Hides Shiori (you can also launch with `OMP_TABS_GIRL=off`).
  - `replay`: Replays Shiori's entrance animation.
  - `icon`: Opens the calm medium static portrait overlay.
- **Hover Dodge & Pure Copy**: Moving the mouse over Mini Shiori makes her step aside cleanly, and dragging/copying text always copies the pure underlying terminal text with zero sprite characters.
- **Safety**: Automatically yields to loading/restoring hints (`Starting OMP…` / `Restoring session…`), scrollback, text selection, search, settings, alt-screen apps, and respects `appearance.motion: off`.

---

## Picking Up Where You Left Off

Reopening OMP Tabs in the **same directory** restores your tab strip, order, active tab, pinned tabs, custom titles, and sidebar visibility (up to 15 ordinary tabs: active and pinned first, then remaining saved order).

- **Fast startup & adaptive prewarm**: The selected tab starts immediately, and Project Buddy follows right after the first frame (launching in the background immediately when a cached session directory exists, with retry backoff). While a tab starts or resumes, the pane displays `"Starting OMP…"` or `"Restoring session…"` until the extension reports `session_start`. Remaining restored tabs warm up gently in the background without stealing focus or marking unread (starting at 1 concurrent tab, widening to 2 once a tab warms promptly, and stepping back on failure/timeout). Selecting any dormant tab starts it immediately.
- **Tab limit (15 ordinary tabs)**: Opening a 16th ordinary tab replaces the selected tab (or the least-recently-used unpinned tab when the active tab is pinned or Buddy) and saves the replaced conversation in the **Alt+Shift+R** reopen stack. Replacing a tab that is working, waiting for approval, or holds a draft asks for confirmation first. An all-pinned layout refuses with a notice.
- **Crash recovery**: A tab whose OMP process crashes or fails to start stays in the layout and restarts when selected; background prewarm failures remain dormant silently.
- **Tab bar adaptation**: `appearance.tabWidth` (`compact` / `normal` / `wide`) adjusts tab width smoothly as space tightens, dimming and then hiding inactive close buttons first. `appearance.tabBarHeight` supports 1–3 rows. Left/right overflow counters inherit the most urgent status color among hidden tabs.
- **Storage**: Workspace layouts are stored under `%LOCALAPPDATA%\omp-tabs\workspaces` (Windows), `~/.local/state/omp-tabs/workspaces` (Linux, or `$XDG_STATE_HOME`), and `~/Library/Application Support/omp-tabs/workspaces` (macOS). Transcripts remain in OMP (`--session-id`, never `--restore`).

### Seven Semantic States

Shared across the top bar, overflow counters, and sidebar (highest urgency wins):

| Symbol | State | Color |
| :---: | --- | --- |
| **!** | Waiting for approval or input | Amber |
| **◆** | Failed in the background | Red |
| **✉** | Unread background message (AgentMesh IRC) | Purple |
| **◉** | Working | Blue |
| **●** | Finished in the background | Green |
| **○** / **◌** | Restored (dormant) / warming up in background | Dim |
| **·** | Idle | Dim |

---

## Read-Only Session Viewer

Select any session in the sidebar and press **V**, or click a history entry marked **View** (within the same project/profile, `/resume` also opens this reader if another tab owns the session).

- Displays the saved branch over the current tab, refreshing every ~1.2 seconds; follows new rows at the bottom and holds position when scrolled up.
- Drafts, streaming fragments, thinking, and tool arguments stay hidden; tools display name and outcome.
- **O** selects the owning tab (or indicates the owning window); **F** confirms and forks the session + artifacts into a writable tab; **Enter** takes over once released; **Esc** closes the viewer.

---

## Prompts, Roles & System Prompt Overrides

The sidebar's third view (**Prompts**) groups Markdown templates and roles by folder from `~/.omp/agent/{prompts,roles}/` (global) and `.omp/{prompts,roles}/` (project). Files directly inside `prompts/` or `roles/` appear under **Uncategorized**.

- **Prompt** (`/`): OMP's own templates. Selecting one prepends `/name` in front of your current draft (replacing a previous template prefix). On Windows, subfolder templates include their folder path (e.g. `/review\check`).
- **Role** (`◆`): Adds the file's content to every request's system prompt in a new tab. Roles persist across restarts, restores, and history reopens; edits apply on the next request, and `/new` clears the role. Optional YAML frontmatter sets `name`, `description`, and starting `model`. Missing/empty role files warn once and resume automatically if restored.

### Prompt Inspector

Run `/prompt inspect` (or jump directly via `/prompt diff`, `/prompt final`, `/prompt base`, `/prompt preview`) to inspect user overrides, project overrides, role contributions, match/miss status, and estimated token deltas in memory without sending any message to the model. Use **← / →** to switch views, **PgUp / PgDn** to page, and **Esc** to close.

### System Prompt Overrides

Place override files in `~/.omp/agent/system-overrides/*.md` (global) or `.omp/system-overrides/*.md` (project). They apply in filename order (user → project → role) after OMP renders its own template, so untouched sections automatically follow OMP updates:

````markdown
```replace
Exact text from OMP's prompt.
```
```with
Replacement text. Leave empty to delete the matched text.
```

```delete
Another exact text to remove.
```

# Personality
A heading that exists in OMP's prompt replaces that section and its subsections.

# Tool Commands

# My rules
A heading OMP lacks is appended at the end. An empty section (like Tool Commands above) removes OMP's section.
````

- Matches apply to the rendered prompt (`omp render-system` prints the exact text to copy from).
- A heading containing only `replace` / `delete` blocks acts purely as a grouping header.
- Add `agents: all` in frontmatter to apply overrides to subagents as well. Unmatched text/sections trigger a one-time warning per tab.

---

## Preferences, Environment Variables & Boundaries

- **Settings file**: `~/.omp/agent/omp-tabs.yml` — see [Configuration](configuration.md) for every key and default (including `queue.delivery`, `triggers:`, and `keys.imeEnter` smart/strict/off IME Enter guard).
- **Turn counters & idle indicators**: Displays elapsed time and streamed output tokens (`≈` marks local estimate until provider final usage arrives). Silence > 8 s after output begins shows an idle indicator (except during tool calls). While scrolled up, new output or status changes show **New activity · ↓ Back to bottom**.
- **Sent message styling**: Thin left accent bar, tight single-line or max-line-width card. Set `OMP_TABS_MESSAGES=classic` for OMP's full-width style.
- **Joined status & queues**: When detailed thinking is hidden, `Thinking` and live progress share one row with `Steering` / `After yield` queues directly below (**Alt+↑** restores the last queued message).
- **Environment overrides**:
  - `OMP_TABS_OMP`: Absolute path to a pinned `omp` executable.
  - `OMP_TABS_GIRL`: `auto` (default), `welcome`, `mini`, or `off`.
  - `OMP_TABS_LANG`: `en` or `zh` (launcher UI and fold labels; does not alter model language).
  - `OMP_TABS_SOUND=off` (or `PI_NOTIFICATIONS=off`): Mute completion/ask/error chimes (turns < 5 s and cancelled turns stay silent by default).
  - `OMP_TABS_MESSAGES=classic`: Restore OMP's original full-width sent message blocks.
  - `OMP_TABS_TRACE=1` (or file path) + `OMP_TABS_TRACE_MS`: Opt-in stall tracing for slow frames/polls (`omp-tabs-trace-<pid>.log`).
- **Boundaries**: Tabs share project files, provider accounts, and user OMP config — avoid overlapping edits to the same file. Each tab keeps a 4,096-line scrollback ring. Closing the outer terminal ends all tabs without per-tab confirmation; unsaved drafts and live processes do not survive exit. Window titles, notifications, progress, OSC 52 clipboard writes, and cursor shapes stay inside the launcher unless enabled in [Configuration](configuration.md). Image protocols are not forwarded.
