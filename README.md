# OMP Tabs

[简体中文](README.zh-CN.md) · [Download for Windows · Linux · macOS](https://github.com/DingTom23/omp-tabs/releases/latest) · [MIT](LICENSE)

Keep several [Oh My Pi](https://github.com/can1357/oh-my-pi) conversations in one terminal. Each tab has its own OMP process and draft. Start a long task, switch tabs, and come back when the dot or chime tells you it finished.

```text
  ● Check the build     ×    2 New session      ×    +

  ● The toolchain is there. Build it, then boot it.

    Read 2 files, ran 1 command  #1 ▸

  ● Running 2 commands  4.2s  #2 ▾
    ├ ● Build the kernel  make -C /tmp/kbuild  #2.1 ▸
    └ ● Boot it in QEMU  timeout 8 qemu-system-x86_64 …  1.7s  #2.2 ▸
        ⎿ Multiboot OK

  ✶ 1,693 tokens · 23s · Boot it in QEMU   ⎋
```

A dim timestamp under the final reply shows when the turn finished in local time, and an interrupted turn shows when it was stopped. Earlier dates include the month and day, plus the year for previous years.

One column of dots marks what the model says, with its commands indented below. The **newest group** opens by itself cleanly without a background box and shows each step with the last two lines of output. Hovering any foldable command group or card lights up its left accent rail, foreground text and `#ref ▸` handle without painting a background block. The dot of a running command breathes and its time counts up. Set [appearance.motion](docs/configuration.md#motion-and-command-groups) to `full` for a theme-tinted sweep across the text. A finished one flashes and turns green, or red if it failed. When the model says something next, the group turns into one gray line. Groups you opened yourself stay open. A command the model described shows that description first, with the command itself dimmed after it. In a failed command only the lines that say what went wrong are red, or all of them if none do.

Only a group at the bottom of the screen moves. In a very short window, with a long detail open or with another card below it, the group holds still and updates when a command ends. Turning down Motion in OMP stops the animation too. Without truecolor there is no moving light or tint.

Click a group to list its commands, then click an individual row to show its input, output, duration when available and final status. Each row toggles independently. A single command opens directly. Long commands show a few steps above the output. Click **Full command** to see the original. Failed commands open near the error with a red line beside the output. Use the wheel or click the line counts with arrows to page through output. Scrolling past either end scrolls the conversation. **Ctrl+O** toggles the selected card, or all native tool cards when nothing is selected. **Ctrl+Shift+O** always toggles native details across the conversation. **Alt+F7** / **Alt+F8** select the previous / next foldable card and scroll it into view.

At the bottom, expanding any group or command lifts the transcript above it like new output, stopping when the clicked row reaches the top. Collapsing there lowers the transcript again. While reading earlier output, the clicked row keeps its place and opens downward. If what opens would run past the bottom, the pane scrolls just enough to show it.

At the bottom, the composer stays on the last row with progress and background jobs right above it. When OMP leaves blank rows after a collapse, earlier output fills the space above. The wheel stops at the latest output. Details and the sidebar still scroll independently.

**PgUp / PgDn** page through the last selected multi-page detail. Click inside another open card to target it. Collapse the card or click outside it to page the transcript again. The sidebar takes these keys while it has keyboard focus.

**read** starts with the recorded text and any available source line numbers. **edit** leads with the saved diff, or compares before/after snapshots when available. Parameters follow the result. Historical reads never load a newer copy from disk. OMP may retain a summary or truncated result only.

**write** shows change counts in the summary and numbered deletions and additions in the detail. The footer counts wrapped screen rows. For local files the extension checks the saved OMP change journal and snapshots, including on resume. If a change cannot be verified, the card labels the write content as a fallback. A failed write shows the request and error.

**MCP** shows the server, tool and argument count. Open a call to see the recorded inputs by name, indented objects, indexed arrays and a separate result or error. If the original names are unavailable the card keeps the registered identifier. Expanded arguments can contain sensitive values.

**Administrator commands and interactive terminals** appear alongside ordinary commands. `admin_run` counts as a command. An amber **Admin** label marks the request, even in a collapsed group. The heading shows duration and status. Open **Raw receipt** for the exit code, execution identity and cleanup information. Timeouts, cancellations, denials and unconfirmed cleanup have distinct labels. Approvals work as before.

**T1**, **T2** and similar labels link `shell_open`, `shell_send`, `shell_read`, `shell_query`, `shell_watch`, `shell_resize` and `shell_close` to the same terminal. Expand a row for its full ID. Resuming history rebuilds the labels without reconnecting. **Show input** reveals the input and response of one send. **Copy input** copies only the typed text. Collapse the row or group to hide it again. This display option leaves OMP records, native details, separate reads and other tool outputs untouched.

**Extension** tools identified by OMP’s registry show their name and argument count. They use the same parameter tree and result layout as MCP calls. Unrecognized tools with no source metadata keep their native display.

Actions follow invocation order. File changes reported by **bash** and **eval** appear immediately after the command that produced them. Open the corresponding **write** or **edit** row for details. Ordinary edits, writes and embedded file changes stay in the current group so edit-and-test loops fold into one row; only when OMP omits file-change cards with a native summary block does the next command start a fresh group. So does a reply that OMP marks as retried, slow to its first token or silent mid-stream, so that OMP's divider stays between the commands before and after it. Calls from one reply keep their original order regardless of completion time, and a file change among them doesn't split them even if it finishes first. **Compaction**, branch summaries and handoff cards also end the current group: calls before them stay in the earlier group, and calls issued after them start a new group. A compaction completion notice that repeats the summary card is folded away instead of hanging below it.

Questions and approvals remain separate. Opening a detail reads recorded results without executing anything again. Only changes OMP recorded are displayed. Truncated writes are marked as previews. Detail rendering stops at about one million characters or 30,000 lines per item.

**Notices and activity** use separate `#N1`, `#N2` references. Rule hits, Todo reminders and updates, background results and skills start as a single row. Click for details, paging and copying. Late diagnostics fold into the write/edit group that triggered them: its heading shows the diagnostic file and error counts, and an expanded group exposes the diagnostic as its own expando row. Plain hook and extension messages keep their text without the outer frame. Questions, approvals and running agents retain native controls. Rules still apply.

In **Subagents**, click **… N more — expand** or **… show less** to resize the list. Click an agent row to inspect its live conversation and tool calls. Press **Esc** with an empty composer to return to the main session. **Ctrl+O** toggles native tool details and reveals shared context inside an agent. Leave OMP's `tui.mouse` at its default of `false` to keep drag selection and wheel scrolling in OMP Tabs.

## Quick start

Install [standalone Oh My Pi](https://github.com/can1357/oh-my-pi/releases) and check that `omp` (`omp.exe` on Windows) works on its own. Integration tests use OMP 19.8.14. Extension APIs may change between versions. Choose the matching archive from [Releases](https://github.com/DingTom23/omp-tabs/releases/latest) and **extract it in full**. Keep the TypeScript files, YAML and sounds beside the launcher.

| Platform | x86-64 | ARM64 |
| --- | --- | --- |
| Windows | `windows-amd64.zip` | — |
| Linux | `linux-amd64.tar.gz` | `linux-arm64.tar.gz` |
| macOS | `darwin-amd64.tar.gz` | `darwin-arm64.tar.gz` |

**Linux and macOS** · In your downloads directory, substitute the filename for your platform. This example uses Linux x86-64. Then run `omp-tabs` in a project directory.

```sh
mkdir -p "$HOME/.local/opt"
tar -xzf omp-tabs-v1.17.0-linux-amd64.tar.gz -C "$HOME/.local/opt"
export PATH="$HOME/.local/opt/omp-tabs:$PATH"
omp-tabs --version
```

macOS uses `pbcopy` and `afplay`. Set Option to Meta in your terminal for Alt shortcuts if needed. Linux uses `wl-copy` on Wayland or `xclip` / `xsel` on X11 for selections, and `pw-play`, `paplay` or `aplay` for chimes. All are optional. Over headless SSH, use the local terminal's native selection. Use a persistent session such as tmux to keep tasks running across disconnects.

**Windows** · Extract the ZIP into `$HOME\Tools\omp-tabs`, then run this in your project directory.

```powershell
& "$HOME\Tools\omp-tabs\omp-tabs.exe"
```

The launcher checks an absolute `OMP_TABS_OMP` override, a sibling OMP executable, then PATH. No shell profile edits are required. To uninstall, finish your sessions and remove the extracted launcher folder. Keep OMP and your settings.

## Controls

| Input | Action |
| --- | --- |
| **+** or **Alt+T** | Open a session in the directory where the launcher started. Up to 15 ordinary tabs stay open; when full a new tab replaces the selected tab (pinned tabs and Buddy are protected); replacing a tab that is working, waiting for approval or has an unsent draft asks first and can be cancelled |
| **Alt+Shift+S**, **Settings** in the sidebar or **/tabs settings** | Adjust wheel speed, detail size, sidebar width, motion, chimes, shortcuts and project MCP servers. Changes save automatically |
| **/pmcp** | Open **Settings → Project MCP** to check/uncheck MCP servers for this project (persisted as `disabledExtensions: [mcp:<name>]` in `.omp/config.yml`). Also supports `list`, `off <name...>`, `on <name...>`, `only <name...>` and `reset`. Available in both ordinary and Project Buddy tabs; `/workflow` and `/session` remain ordinary-tab only |
| **/workflow** | List or run Claude-style workflow scripts saved under `.omp/workflows/`, `.claude/workflows/`, `~/.omp/workflows/` or `~/.claude/workflows/`. Supports `list`, `<name> [args]` and `help` |
| **Ctrl+Q** | Jump to background tabs that need attention first — waiting approval, failed, new message, then done, newest first — and return to the original tab at the end. With nothing pending, cycle recent tabs. With a single tab, show the project sidebar |
| **Alt+Shift+R** | Reopen the most recently closed tab in this window (up to 20), restoring its position, pin and custom name. If the session is still open here it switches to it; a session owned by another window or one that fails to start stays on the stack |
| **Alt+P** | Open the global fuzzy quick switcher. It lists pending events, open tabs, active subsessions, recently closed tabs and history in that order. Type to filter by title, custom name, number or status keywords; ↑↓ / Home / End / PgUp / PgDn move, Enter opens, Alt+Enter previews read-only, Esc closes. While open it owns every key |
| **Alt+Shift+P** | Pin or unpin the current tab (or use its right-click menu). Pinned tabs stay compact in the left zone and refuse to close until unpinned |
| Double-click a tab or **Alt+Shift+N** | Rename the tab in place on the top bar. Enter saves, an empty name restores the automatic title, Esc cancels, Ctrl+U clears. Custom names persist across restarts |
| **Alt+Shift+← / →** | Move the current tab one position within its pinned or normal zone |
| **Alt+B**, click **[Alt+B]**, or **/tabs** | Toggle the project sidebar. Use ↑ / ↓ and Enter, ← / → or the arrow to fold a subtree, **M** to move a session and **P** to promote a managed subsession; clicking a subsession opens it inside its parent tab |
| Click a tab or **Alt+1…9** | Switch without pausing other sessions |
| **Alt+← / →** or wheel over the bar | Previous or next tab |
| Drag a tab | Reorder visible tabs within the same zone; pinned and normal tabs never cross |
| **×** or **Alt+W** | Close the chosen tab or the current one. Pinned tabs refuse with a notice until unpinned. Click again within 4.5 s to discard a draft or interrupt work |
| Middle-click a tab | Close that non-pinned tab |
| Right-click a tab | Menu: Rename, Pin/Unpin, Close others (keeps pinned tabs and this tab), Close right (keeps pinned tabs), Close current. ↑↓ / Ctrl+K/J and Enter work too; Esc or clicking outside closes it |
| Left-drag, then right-click or **Ctrl+C** | Copy the selected text. With no selection, Ctrl+C reaches OMP |
| Hold the left button near the top or bottom row | Scroll automatically after a short pause. You can also use the wheel while dragging |
| **PgUp / PgDn** with a selection | Move the selection endpoint by a page. Reverse direction to shrink it |
| **Copy** in a detail | Copy text across all pages without the frame or soft wraps. **Copy preview** indicates clipped content |
| **Alt+F** (or **Ctrl+Shift+F**) | Search this tab's scrollback and screen. **Enter** / **Shift+Enter** or **F3** / **Shift+F3** move between hits, **Alt+C** toggles case, **Alt+R** toggles regex, **Esc** closes and keeps the scroll position |
| **Alt+J** | Open the first running or waiting subsession; press again inside a subsession to move to the next one |
| **Alt+F7** / **Alt+F8** | Select the previous / next foldable card and scroll it into view; with the search bar open, step to the previous / next match. **Alt+↑** is left to OMP for restoring the last queued message |
| **Esc** with a selection | Clear the selection and resume the live display |
| Click **New activity · ↓ Back to bottom**, press **Esc** or **Ctrl+End** | Return from scrollback to the latest output. When idle, pressing Esc twice also opens OMP rewind; at the bottom, Esc goes straight to OMP |
| **PgUp / PgDn** | Page the focused detail, sidebar or transcript |
| Mouse wheel | Scroll the detail, sidebar or transcript under the pointer |
| **Shift+Enter** or **Ctrl+J** | Start a new line in the composer |
| **/exit** | Exit the active OMP. Closing the last tab returns to the shell |

Every tab shortcut above can be changed or given back to OMP. See [settings](docs/configuration.md). On full-screen pages such as `/model` and `/tree`, Alt+Left / Right and Alt+B belong to OMP.

The tab bar adapts to the window. With `appearance.tabWidth` (default `normal`) regular tabs keep a comfortable width when room allows (`compact` hugs titles, `wide` is roomier), padding shrinks smoothly back to natural titles when space tightens, and inactive close buttons are dimmed when room is plentiful and hidden first when tight. The active tab keeps its close target and uses a stronger fill and bold text, plus an underline on one row or a bold indicator bar below on two and three rows (`appearance.tabBarHeight`, 1–3). Pinned tabs stay compact without a close button. Left and right overflow counters show hidden tabs and borrow the most urgent status colour among them.

## Project Buddy & Project Memory

Run **`/buddy`** inside any tab to open a project-scoped companion tab (`◇ Buddy`) pinned to the leftmost slot of the top bar. Buddy keeps continuity across sessions using five Markdown ledgers under `<sessionDir>/.omp-tabs-buddy/memory/` (`identity.md`, `project.md`, `decisions.md`, `open.md`, `later.md`), searches history (`search_sessions` / `read_session`), observes live tabs and git state (`project_overview`), wakes dormant or closed saved sessions in the background to deliver messages (`message_session`, with optional `scope: "all"` for cross-project live peers), creates a brand-new ordinary coding tab in the background with clean context via `create_session` (default in the project directory with the full tool set and without stealing focus; it requires an exact `provider/model-id` and never inherits Buddy's model, and an ordinary no-role tab is actually launched with that `--model`; prefer a low-cost model for ordinary work and you may check recent successful ordinary Worker sessions for ideas, but past usage never authorizes an expensive model and no provider is hard-coded. The tool verifies the new session's reported actual model and fallback state first: a mismatch, fallback, unknown model, or unconfirmed status never delivers the initial task, and errors clearly say whether the tab was created; a successful receipt includes both the specified and actual model. An optional `prompt` is delivered once, only after verification passes; an optional `reasoning_effort` accepts the same levels as OMP's `--thinking` (auto/off/minimal/low/medium/high/xhigh/max/persistent), is omitted to keep OMP's default thinking level, and when specified is verified against the new session's actual thinking level before delivery, failing closed if it did not apply or cannot be confirmed), and uses a dedicated `session.compacting` summary prompt that preserves your decisions, rejected directions, open threads, and resume hook. Because a new session has none of the current conversation's history, `create_session` prompts must be self-contained (background, goal, constraints and acceptance criteria); if prompt delivery fails after creation, retry with `message_session` using the returned `sessionId` instead of creating another tab. Its memory block is split from the small live snapshot to stay prompt-cache friendly, and its system prompt requires lightweight read-only verification before claiming whether code, configs, or past decisions exist. Buddy runs with session name `buddy`, a slim read-only tool set and a compact context (memory summary plus a small live snapshot); proactive checks that have nothing worth showing stay completely silent.

**Mention a tab.** Type `#1` at the start of a prompt or after a space. If the window has a `Tab #1`, it appears first, ahead of PR and Issue. Press Enter to select it and keep typing. The menu shows the tab name or title. The selected reference displays the session title or short ID. Type `pr #1` or `issue #1` to narrow the menu to that GitHub type.

Selecting a tab inserts `session://<full-session-id>`. The reference keeps pointing to the same session after tabs renumber or you resume a conversation. `message_session` accepts the link and can wake a closed saved session by ID. A plain `#N` typed without selecting a tab still refers to the current window position.

Commands: `/buddy [open|memory|settings|mcp [list|on <name...>|off <name...>|only <name...>|all|none]|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]`. Buddy keeps `bash`, `eval`, `edit`, `write` and `task` disabled, and starts with no MCP tools by default; use `/buddy mcp on <name...>` (or **Buddy MCP** under `/buddy settings`) to opt in specific direct MCP servers per project (for example `cairn`) while still respecting the project `/pmcp` blacklist.

**Buddy triggers** live under **Settings → Triggers** (`triggers:` in `omp-tabs.yml`). By default only **hook-back receipts** are on: when a session finishes work Buddy assigned with `message_session`, a compact receipt returns through the normal incoming card and wakes Buddy automatically. Ambient **new commits**, **scheduled scans** and **background tab completion** triggers default off and can be enabled independently. See [Buddy triggers](docs/configuration.md#buddy-triggers-and-hook-back-receipts).

Ordinary coding tabs can save lasting preferences, corrections and project decisions for future sessions in **Project Memory** (`<sessionDir>/memory/MEMORY.md`). You can ask the agent to remember, correct or forget a detail in plain language. The agent creates the index when it first saves a note. Each session starts with a fixed snapshot of the first 200 lines or 25 KB and reads topic files on demand. Buddy can read the index and keeps its own five ledgers separate.

## Workflows

`/workflow` runs Claude Code–style dynamic workflow scripts on OMP's `eval` kernel. Save a JS script in `.omp/workflows/<name>.js` or `.claude/workflows/<name>.js` inside the project, or in `~/.omp/workflows/` / `~/.claude/workflows/` for your user; the `workflow` tool can run a saved `name`, a `path`, or inline `script` with optional JSON-encoded `args`.

```js
export const meta = {
  name: "triage",
  description: "Scan files and verify findings",
  phases: [{ title: "Scan" }, { title: "Verify" }],
};

const files = args?.files ?? ["src/app.ts"];
const findings = await parallel(files.map((file) => () =>
  agent(`Review ${file}. Report concrete risks.`, {
    label: `scan ${file}`,
    phase: "Scan",
    schema: { type: "object", properties: { summary: { type: "string" } } },
  })
));
return await pipeline(
  findings,
  (finding) => agent(`Verify against the repo: ${JSON.stringify(finding)}`, { phase: "Verify" }),
  (result, i) => ({ file: files[i], result })
);
```

- `/workflow` or `/workflow list` lists saved scripts; `/workflow <name> [args]` runs one (`args` may be JSON or plain text); `/workflow help` shows usage.
- Against OMP's eval prelude, scripts get `agent(prompt, { label, phase, schema, model, agent, agentType, isolated, apply, merge })`, `parallel(thunks)` (failed items become `null`), `pipeline(items, ...stages)` (streams items, a failed stage yields `null` and skips later stages for that item), `phase`, `log`, `budget`, `args` and `meta`. Limits: 16 concurrent agents, 1,000 agent calls, 4,096 pipeline items; the script returns its final report.
- `model` accepts an exact OMP `provider/model` selector or Claude's `haiku` tier (mapped to the bundled `sonic` agent); `sonnet`/`opus` use OMP's default subagent configuration. OMP eval does not accept role aliases such as `@smol` here.
- Workflow scripts are local trusted JavaScript with Bun and filesystem access. The `workflow` tool is an `exec`-tier tool (subject to OMP approval), and `/workflow` is explicit user invocation. Static imports are hoisted; there is no checkpoint/resume cache yet.

### Ultra mode

Ultra mode is a session-scoped orchestration policy inspired by Claude Code's `ultracode` setting. It does not change reasoning effort: while it is on, the extension appends a system-prompt block telling the model to plan substantive tasks as dynamic workflows and parallel subagents instead of doing everything serially in the main context.

- Toggle it with `/ultra on`, `/ultra off`, or `/ultra` (toggle); `/ultra status` reports the current state. The setting is recorded on the conversation branch, so `/clear`, resume and fork keep it (clearing the chat does not change the work mode); `/new` starts off.
- Prefix a single prompt with the `ultracode` keyword to opt that request in even when the session toggle is off; occurrences inside backticks or fenced code blocks are ignored.
- While active, the block lists saved workflows, explains when to use `workflow` versus `subsession`/`task`, includes a short workflow-script cheatsheet and asks the model to cross-check findings with independent agents. The status line shows `⚡ Ultra mode`.
- The `workflow` tool description also tells the model when to use it; calling `workflow` with no `name`/`script`/`path` lists saved workflows.
- Ultra mode spends more tokens and agent calls than working serially; turn it off for routine edits.

Tabs share seven semantic states across the bar, overflow counters and sidebar, with the most urgent one winning: **!** waiting for approval or input (amber) · **◆** failed in the background (red) · **✉** unread background message (purple) · **◉** working (blue) · **●** finished in the background (green) · **○** restored but not started yet (dim), **◌** warming up in the background (dim) · **·** idle (dim). Dragging a selection holds the tab's terminal and scrollback while output continues in the background. In a mouse-driven dialog, hold Shift and drag to use Windows Terminal selection. Multi-page copies include arguments, commands and results that may contain sensitive values.

## Subsessions

The `subsession` tool lets the main model start named subsessions that work in parallel with their own OMP context. A subsession inherits the main session's model and reasoning effort (including `auto`) unless the caller names an exact `provider/model-id[@upstream]` or an `off`/`low`/…/`max` effort. Unsupported or unavailable combinations fail with a clear error; nothing is substituted. Other extensions are not loaded into a subsession, and it never receives OMP Tabs' Administrator or terminal tools.

While a conversation has subsessions, a quiet list sits above its composer:

```text
 ▎ 子会话 2 · Alt+J
 ● 修复登录       运行测试 npm test -- auth…  Opus 5.6 · high           #s1 ▸
 ! 补丁           等待批准 · npm test -- win  Sonnet 5.6 · auto → low   #s2 ▸
```

Click a row or press **Alt+J** to open that subsession in place of the conversation; the top tab bar is unchanged. Inside it, **■ 停止** cancels only that subsession's current run while keeping its context, and the composer sends a message to it. A running subsession receives the message at its next step boundary without aborting the current tool; a completed, cancelled or failed one resumes the same OMP session and context. Messages from the parent or user appear in the child transcript with their delivery state. **Esc** returns to the parent.

When a subsession finishes, its final answer is reported once to the parent over OMP's native AgentMesh (IRC), waiting for a busy parent to become idle before waking it; it never copies the child's tool history into the parent context. Continue a finished subsession with `subsession send` or the child composer. `subsession stop` cancels, and `subsession list` gives compact status. Before a conversation creates its first subsession, OMP's native `task` tool and Agent Hub remain available. Once a subsession exists, the main session's native `task` is hidden so only `subsession` handles delegation; it returns when the conversation has no subsessions left, such as after `/clear`, a rewind before their creation, or `/new`. Tool approvals from a subsession appear in its view with Allow / Allow for this session / Deny; HTML form requests are declined with an explanation. The parent session's own Administrator tools and terminals are unaffected.

`/new`, `/clear`, a branch/rewind or closing the tab stops live subsessions and stops their results from entering the new conversation. Completed subsessions are saved with their parent conversation and reappear after restoring it or restarting OMP Tabs; restoring never restarts one until you message it. Cancelling the parent's unstarted turn with **Esc** also cancels its live subsessions, keeping their saved context for a later message.

### Native IRC and the session tree

All sessions — ordinary tabs, Project Buddy and subsessions — use OMP's own AgentMesh (IRC) through the single unified **`message_session`** tool. It resolves targets by logical name (`parent`/`main`, custom tab name, title fragment, `subId`, `sessionId` or pid), rejects ambiguous matches, enforces duplicate/rate-limit/WakeBudget guards, defaults to `mode: "aside"` (`?progress`, non-interrupting), and wakes dormant or closed saved sessions in the background automatically on main tabs and Buddy; pass `mode: "steer"` to deliver/wake immediately (Buddy still wraps steer in `<advisory>` and requires explicit user intent), and `scope: "all"` for live cross-project peers. When a subsession process starts or resumes, its prompt also receives the parent's pid and known siblings' routes, so native `write` (`agent://<pid>`) reaches the same channel. With `task.crossInstance` off, `message_session` can only reach the parent via fallback inbox and OMP background jobs deliver final reports. With it on, failed IRC deliveries to the parent fall back to the private inbox. Once a subsession is promoted, it stops auto-reporting to its former parent, while both remain reachable through the shared AgentMesh.

All of this traffic — parent ↔ child, child ↔ sibling and cross-project — appears inline as OMP's IRC cards, raises the purple ✉ beacon on a background tab (and Ctrl+Q jumps to it), and is collected for the full-screen `/irc` reader. Incoming messages remain as a compact folded card in the receiving session after OMP's live card expires (sender shown as `◇ Buddy`, the peer name, or a short session ID; click to expand the full text), and duplicate observations of the same delivery are collapsed. During a long-running turn a one-line reminder stays above the composer until the card can be restored; otherwise no persistent IRC widget occupies that space.

The sidebar shows a progressive session tree. Subsession children (including multi-level nested ones) and `/fork` children (from the session JSONL header `parentSession`) hang under their source session; running, completed and failed subsessions carry live status dots even when the parent tab is not active. Rows fold with `∨` / `▸`, **←** / **→** or a click on the arrow, and the collapsed set persists in `.omp-tabs-subsessions/tree.json` inside OMP's session directory (never in the launcher's workspace slots). The tree builder detects cycles and moves them to the top level, and roots orphaned parents. Clicking a managed subsession switches to its parent tab and opens the in-tab child view; finished/history children and ordinary sessions open or resume (with **V** for read-only preview), and the **Open** view keeps open tabs with their attached subsession subtrees.

- `/session move` opens the destination picker. `/session move root` moves the current session to the top level; `/session move up` raises it one level; `/session move <id or title>` reparents it under any session that is not its descendant. The sidebar's **M** picker does the same. Only `tree.json` overrides change; OMP JSONL files are never rewritten, and cycles are rejected.
- `/session promote [subId] [root|up|<target>]` graduates a managed subsession. If it is running a turn, OMP Tabs refuses and asks you to wait or stop it first (never killing a writing JSONL). Otherwise it marks `promoted: true` in `tree.json` (default top level), disposes the RPC wrapper, detaches it from the parent tab's close/auto-report lifecycle, and opens the same child session id as a full interactive top-level tab with all context and history preserved. The sidebar's **P** shortcut promotes the selected subsession to the top level.

## Picking up where you left off

Open OMP Tabs from the **same directory** again to bring back the tab strip, order, selected tab and sidebar visibility (at most 15 ordinary tabs are restored: the selected tab and pinned tabs first, then the earliest remaining tabs in saved order). The selected tab launches first, and Project Buddy follows right after the first frame (when the saved layout has a cached session directory, Buddy starts in the background without waiting for the extension's report, and a failed start is retried with backoff); while a tab starts or restores its session the pane shows “Starting OMP…” or “Restoring session…”, which clears once the extension confirms session start and has a fallback timeout. The other restored ordinary tabs are then warmed up in the background after the current screen settles, without taking focus or marking unread: one at a time, widening to two in parallel once a warmed tab proves it becomes ready promptly, and falling back to one after a failure or timeout. Selecting a restored tab starts it immediately instead of waiting for its turn. If Project Buddy was the last active tab, it restores directly into Buddy and ordinary tabs are warmed up the same way. Already-running tabs continue to work when you switch away. An explicit ×, Alt+W or /exit removes that tab from the layout, leaving its saved chat in history. When 15 ordinary tabs are already open, opening another replaces the selected tab and keeps the replaced conversation in the Alt+Shift+R reopen stack; when the selected tab is pinned or Buddy, the least recently used unpinned tab is replaced instead, and an all-pinned layout refuses the new tab with a notice. If the tab being replaced is working, waiting for approval or holds an unsent draft, the launcher asks first; Esc cancels and keeps the tab and its content. A tab whose OMP crashes, is killed or fails to start stays in the layout and starts again when you select it; a background prewarm failure stays dormant without a notice. When no tab is left running, the window closes with the error and the next launch begins with another tab.

The sidebar counts each session once and arranges sessions as a tree (subsessions and forks nest under their parents with `2 * depth` indentation). **All** includes this directory’s saved conversations, nested children and the tabs in this window. **Open** shows the tabs on the top bar plus their attached active subsession subtrees. Row numbers such as `#2` match the tab positions. Clicking a filter or pressing ← / → on a row without children switches views; on a parent row ← collapses and → expands its subtree, persisted in `tree.json`. Closing a saved tab leaves its conversation available in All.

Click **+** for a fresh conversation or **↕** to sort history by title. The wheel scrolls the list. Click the footer to refresh. On narrow screens the list takes the whole viewport until you choose a session. OMP's native **/tree** still navigates branches of the current session.

Layout files store the format version, ordered session IDs, active ID, panel visibility, and optional pinned session IDs, custom tab names, active Buddy ID and cached project session directory. Older layout files without those optional fields load with no pinned tabs and automatic titles; optional data are written only when present. Live windows use separate locked slots. Session transcripts stay in OMP. OMP Tabs uses `--session-id` to open a saved conversation, never `--restore` to resume unfinished work. Missing or still-empty sessions may reopen as blank tabs. The first launch cannot infer which tabs were open in an older launcher. The storage roots are `%LOCALAPPDATA%` on Windows, `~/.local/state` on Linux and `~/Library/Application Support` on macOS. Layouts live under `omp-tabs/workspaces` in each root. An absolute `XDG_STATE_HOME` overrides the Unix defaults.

## Reading a session without opening a writer

Select a session in the sidebar and press **V**, or click a history entry marked **View**. Within the same project and profile, `/resume` opens this reader when another tab owns the session. It shows the saved branch over the current tab, refreshing about every 1.2 seconds. It follows new rows at the bottom and holds your place when you scroll up. Drafts, streaming fragments, thinking and tool arguments stay out of the view. Tools show their name and outcome.

- **O** selects the original tab. For another window, switch to the indicated terminal window.
- **F** asks for confirmation and forks the session and its artifacts into a separate writable tab.
- **Enter** opens the original once its owner releases it. **Esc** returns to your tab.

Window presence files contain only session IDs, window and tab numbers and activity states. Session locks coordinate updated OMP Tabs windows sharing the same workspace. A standalone OMP process does not use those locks.

## Prompts and roles

The sidebar's third view, **Prompts**, lists prompt templates and roles grouped by the folder they sit in. Put Markdown files in `prompts/<category>/<name>.md` or `roles/<category>/<name>.md`, under `~/.omp/agent` for every project or under the project's `.omp` folder for that project only. Files directly in `prompts` or `roles` appear under **Uncategorized**. Click the footer to read the folders again.

- **Prompt** (`/`): OMP's own templates. Choosing one puts `/name` in front of the text in the composer, so what you typed becomes its arguments. Choosing another replaces it. OMP expands the template when you send. On Windows, OMP names a template in a subfolder with its folder, such as `/审查\check`.
- **Role** (`◆`): the file's text is added to the system prompt of every request in the conversation a role tab starts. Choosing one opens a new tab. The role is recorded in that conversation, so it keeps the role after a restart, a restore or a reopen from history. Edits to the file apply from the next request. `/new` in that tab starts a conversation without a role. Optional frontmatter sets `name`, `description` and `model`, which the new tab starts on. Subagents keep their own prompts. The sidebar shows a tab's role before its title. A role file follows the rules of system prompt overrides below. Text before its first heading is added under `# Role: name`.

Role names can contain spaces, as in `Code Reviewer`. If the role file is missing, unreadable or empty, OMP Tabs warns once and clears the sidebar label when you next load the conversation or send a request. The conversation remembers the role and uses it again on the next request after you restore the file.

The library sends names, folders, descriptions and models to the launcher. If a role has no `description`, the library uses up to 120 characters from the first nonempty line of its body.

### Inspecting the prompt

`/prompt inspect` opens a local reader. Use **← / →** for sources, changes, result and original, **PgUp / PgDn** to page and **Esc** to close. `/prompt diff`, `/prompt final` and `/prompt base` jump to a view.

The reader shows the last turn in the current tab and conversation at the OMP Tabs hook, including each override file, the role, matches, misses and estimated token changes. Before the first turn, or with `/prompt preview`, it previews the current files. Later extensions and the provider can change the request. The snapshot stays in memory and inspecting it sends no model message. Be mindful of screen sharing.

## Changing OMP's system prompt

Override files change parts of the system prompt OMP builds, before every request in OMP Tabs. OMP still renders its own template first, so everything you leave alone follows OMP's updates. Put them in `~/.omp/agent/system-overrides/*.md` for every project or in the project's `.omp/system-overrides/*.md`. They apply in file name order, the user's before the project's, and a conversation's role last.

````markdown
```replace
Exact text from OMP's prompt.
```
```with
What it should say instead. Leave this block empty to remove the text.
```

```delete
Another exact text to remove.
```

# Personality
A heading OMP's prompt also has replaces that section, including its subsections.

# Tool Commands

# My rules
A heading OMP's prompt lacks is added at the end. One with nothing under it, as Tool Commands above, removes OMP's section.
````

- Text matches exactly, after OMP has filled in its template, so `{% if %}` and other template tags don't work here. `omp render-system` prints the prompt a new session in the current folder sends. Copy from it.
- A heading whose section holds only replace or delete blocks just groups them. Any other text under it replaces the section.
- Each file applies to the main conversation. `agents: all` in its frontmatter applies it to subagents too.
- When a text or section is no longer found, for example after OMP rewords its prompt, the tab shows a warning once.
- Project files come with the repository, as OMP's own `.omp/SYSTEM.md` does.

Without OMP Tabs, OMP offers `SYSTEM_TEMPLATE.md` to replace its whole template and `model-instructions/*.md` to add text at one of its named sections.

## Preferences

- Shortcuts, terminal forwarding and the Administrator mode live in `~/.omp/agent/omp-tabs.yml`. See [settings](docs/configuration.md) for every option and its default.
- **Queued messages** (`queue.delivery`): choose whether queued steering and follow-up messages are sent together (`all`) or one at a time (`one-at-a-time`); `default` follows OMP's own settings. It is also under **Settings → Personalize → Layout & status**. See [Queued message delivery](docs/configuration.md#queued-message-delivery).
- Buddy trigger rules (`triggers:`) are configured under **Settings → Triggers**: hook-back receipts are on by default (a session reports completion/failure/abort back to Buddy through its normal incoming card); new-commit, scheduled and background-tab-completion triggers default off. The scheduled scan interval accepts 5–1440 minutes (default 60). See [Buddy triggers](docs/configuration.md#buddy-triggers-and-hook-back-receipts).
- Bare Enter from a multiline or IME commit no longer splits a message: `keys.imeEnter` defaults to `smart`, keeping line breaks in the composer until one physical Enter submits the whole draft. Choose `strict` or `off` as needed (`strict` may turn the first immediate Enter after IME text into a line break, requiring one more press). See [IME Enter guard](docs/configuration.md#ime-enter-guard).
- The main session shows elapsed time and output tokens for this turn, including streamed reasoning, text and tool arguments across requests. Prompts, history, tool results and other agents are excluded. **≈** marks local estimates. While a request streams, the higher of the local estimate and the provider's count is shown. Its final provider usage takes precedence once it completes. Counts reset on a new turn, compaction or retry.
- While waiting for the first output, only elapsed time is shown. After output starts, eight seconds of silence adds an idle indicator, except during tool execution. While reading scrollback, new output or a tool status change shows a jump button. Animations and elapsed time alone do not trigger it.

- Sent messages have a thin accent line on the left. Short messages occupy one row. Longer messages retain paragraph breaks and the background fits the longest line. Set `$env:OMP_TABS_MESSAGES = 'classic'` before launch to use OMP's original full-width style.
- When OMP hides detailed thinking, `Thinking` and live progress share one row. The `Steering` and `After yield` queues appear directly below it with the original item order and edit hint. **Alt+↑** restores the last queued message. Intervening replies or tool output keep the two status rows separate. Highlights are preserved, long labels shorten to fit, and a generic `Working…` is omitted.
- Set `$env:OMP_TABS_SOUND = 'off'` before launch to mute. `PI_NOTIFICATIONS=off` also silences chimes. Turn completion, input requests and errors have separate [WAVs](sounds). By default, turns under five seconds stay quiet. Cancelling a turn skips its completion sound.
- Set `$env:OMP_TABS_LANG = 'en'` or `'zh'` for launcher messages and fold labels. The default follows the system language. This does not set the model's language.
- If tabs stall, set `$env:OMP_TABS_TRACE = '1'` before launch to write slow launcher frames and polls to `omp-tabs-trace-<pid>.log` in the temp directory (or set it to a custom path). `OMP_TABS_TRACE_MS` changes the 100 ms reporting threshold. It is off by default and records nothing while off.
- [omp-tabs.yml](https://github.com/DingTom23/omp-tabs/blob/main/extension/omp-tabs.yml) is a session-only overlay. The launcher uses inline rendering and OMP's transcript presenter. It never installs a prompt, selects a model or edits your profile.

## Interactive terminals and Administrator commands (Windows and Linux)

Every conversation gets interactive terminals for programs that need turn-by-turn input, such as python, ssh, a debugger or a shell. For one-off commands use the bash tool. For long-lived services such as dev servers or watchers, use the bash tool's named services (`name`, `ready`, `notify`) with `o2ctl services`, `proc://` and `wait`. `shell_open` starts one and returns its id and first screen. `shell_send` types into it and returns the output that follows, once the program waits at a prompt, a pattern appears, output goes quiet or the timeout ends. `shell_send` can also send named keys (`keys`, such as `Down`, `Tab`, `Esc`, `Shift+Tab`, `Ctrl+O`) for menus and dialogs, or a bracketed `paste` so multi-line text is inserted instead of submitted line by line. `shell_resize` changes the terminal's columns and rows, so a TUI program can lay out at a readable size. `shell_read` collects later output without typing, and `shell_close` ends the terminal with every process it started. Terminals run with your normal privileges, need no setting and ask nothing, like the agent's own shell commands. They end with the conversation. Outside OMP Tabs, `omp-tabs shell-mcp` offers the same tools to any MCP client.

Each terminal also keeps an ANSI-stripped, 1-based line-numbered stream log (a 4,096-line in-memory ring buffer backed by a disk spool capped at 128 MiB). Passing `spool_file` to `shell_open` (local non-admin terminals only) creates a new log file (existing files are refused) and keeps it after `shell_close`. `shell_query` inspects the stream without blocking or consuming `shell_read` deltas, supporting `tail`, `slice`, `search` (Go regex with optional `exclude` and `context`) and `stats`. Its `screen` mode is the opt-in full view: it returns the current rendered screen with its size, cursor position and alternate-screen state, while ordinary reads stay incremental. `shell_watch` attaches async triggers (`add`, `list`, `remove`, `clear`) matching Go regexes and/or `on_exit`, in `once` mode (default, disarms after firing) or `continuous` mode (coalesces bursts over `cooldown_ms`), with `context_before` and `context_after`. With `wake: "turn"` (default), hits wake the conversation asynchronously with a compact event card; with `wake: "passive"`, hits are logged and shown in the watch bar without starting a turn. Use `/watches` to open the scrollable watch reader, or `/watches hide`, `/watches show` and `/watches clear`.

An agent can't elevate the terminal it runs in, and `Start-Process -Verb RunAs` opens a window whose output it never sees. On Linux it can't answer sudo's password prompt. OMP Tabs can give each conversation its own Administrator tools instead: `admin_run`, and terminals opened with `admin` set to true. On Linux they run as root. Turn them on in the [settings](docs/configuration.md#administrator-commands):

```yaml
admin:
  mode: ask      # or bypass; off by default
```

Use `/admin` to check the mode, connection and terminal count for this conversation. When a connection or grant is present, the menu offers revocation and defaults to **Back**.

- `/admin status` checks the current state without starting a helper or requesting elevation.
- `/admin revoke` ends the elevated helpers of this conversation and its subagents and closes their Administrator terminals. Their other terminals stay open. The next Administrator request here, including from subagents, asks for confirmation even if the configuration says `bypass`. Your chat history, settings and other tabs stay intact. Completed actions cannot be undone.

What follows describes Windows. [Linux](#administrator-commands-on-linux) works the same way except where that section says otherwise.

`admin_run` runs one command with closed stdin and returns its exit code and output. The default timeout is 120 seconds, with a one-hour maximum. On completion, cancellation or timeout, the helper stops descendants in the same Windows job. Failed job setup prevents launch. Unconfirmed cleanup is reported as an error. To keep a process alive, open a terminal with `shell_open` and `admin` set to true. Elevated commands find programs on PATH but not in the working folder, so a script there needs `.\`. Their pwsh is PowerShell 7 from Program Files or the Microsoft Store, and otherwise Windows PowerShell, never a pwsh.exe found elsewhere on PATH. While the Administrator tools run, `omp-tabs.exe` can't be renamed or replaced.

The first Administrator request in each conversation starts a dedicated elevated helper. Windows may show a UAC prompt. In `ask` mode, OMP Tabs separately prompts for commands, new Administrator terminals and input to them including Ctrl+C. Choose **Allow**, **Allow for this conversation** or **Deny**. Deny has initial focus. Unanswered dialogs time out after ten minutes. Requests that cannot be fully displayed for approval are refused.

Switching tabs preserves the connection. Closing the tab, `/new`, `/resume`, `/fork`, rewind and `/clear` discard the old channel with all its terminals and the temporary grant. Subagents close their own channels at the end of each run. New conversations use the launch configuration. In `bypass` mode the application skips its own confirmation dialogs.

The helper logs the time, request ID, operation, decision and outcome to `%ProgramData%\omp-tabs\admin-audit.log`. Commands, input text, conversation titles, terminal IDs and working directories are omitted. A failed decision log prevents the action. If the outcome cannot be logged, the result includes a warning.

Other clients can run `omp-tabs admin-mcp` separately, which adds `admin_run` and Administrator terminals to the terminal tools. A shared server cannot tell conversations apart, so it offers no standing conversation grant. In `ask` mode it also confirms reads and terminal closures. Avoid registering a second copy in `mcp.json` inside OMP Tabs.

A desktop automation server running normally can see an Administrator window but can't operate it: Windows hides the window's controls from it and drops its input. `omp-tabs elevate -- program [args...]` runs such a stdio program as Administrator and relays its input and output, so it can be registered in `mcp.json` as is:

```json
"cua-driver": {
  "command": "C:\\path\\to\\omp-tabs.exe",
  "args": ["elevate", "--", "C:\\path\\to\\cua-driver.exe", "mcp"]
}
```

It needs `admin.mode` set to `ask` or `bypass`, or `--mode=ask` or `--mode=bypass` before `--`. In `ask` mode one dialog asks before the program starts, and nothing it does afterwards is asked about. An elevated program that drives the screen can also click OMP Tabs approval dialogs, so `ask` no longer protects the conversations that use it. OMP shares the server between the sessions of a folder. The program gets the caller's environment and folder, runs in a Windows job, and ends when its client closes it or exits. Each start is logged with its decision.

### Administrator commands on Linux

The first Administrator request in a conversation starts a helper through `sudo`. When sudo wants a password, its prompt appears over the lower part of that conversation's tab. Only sudo receives what you type there. In `ask` mode each request then waits in the same place, with **Deny** selected: **↑ / ↓** choose, **Enter** confirms, **Esc** denies. Keys typed in the first moments after an approval appears still go to the conversation, so finishing a sentence can't approve anything. A long command has to be read to its end before it can be allowed. Control and invisible characters are spelled out. A request from a background tab marks that tab with **!** and doesn't take the keyboard.

- Commands run in bash, or in `sh` or `zsh` on request, without startup files. Root gets a fresh environment: system folders on PATH, skipping any that someone other than root can write, and none of your variables except the locale and time zone.
- Each command or terminal gets a cgroup of its own, and ending it ends everything inside, detached processes included. Services started through systemd live elsewhere and stay. Where cgroups aren't available, as in many containers, OMP Tabs looks for the processes by session, parent and a mark in their environment. A process that sheds all three escapes. Ordinary terminals work the same way.
- The helper runs from a private copy of the running `omp-tabs`, so replacing the file on disk changes nothing. It ends with the conversation or the window.
- The audit log is `/var/log/omp-tabs/admin-audit.log`.
- Password input pauses while the window is too small or the full-screen sidebar covers the prompt. Enlarge the window or press Esc to close the sidebar. Wait for the prompt to return before continuing. Input during the pause is discarded.
- Your account needs sudo rights to run any command. If OMP Tabs itself runs as root, no password is asked, but `ask` still asks.
- These tools need the OMP Tabs window. `omp-tabs admin-mcp` started by another client can open ordinary terminals only. `omp-tabs elevate` is for Windows.

Approvals on Linux keep an agent from going further than you meant. They are no barrier against a hostile program running under your account, which could, for example, type into your terminal through tmux. Windows separates the two; Linux doesn't.

macOS has neither the terminals nor the Administrator tools yet.

## Boundaries

Tabs share project files, provider accounts and OMP's normal user configuration. Avoid overlapping edits. A tab is a live pseudo-terminal with a 4,096-line display buffer. Closing the entire terminal ends the group and bypasses individual close confirmations. Unsaved drafts and running processes do not survive exit.

Command folding groups consecutive shell, read, search, edit, write, evaluation and MCP calls in the main view. Group counts include the individual file changes shown under a shell or evaluation call. The window title, notifications, progress, OSC 52 clipboard writes and cursor shape stay inside the launcher unless you switch them on in the [settings](docs/configuration.md). Image protocols can't be forwarded. For raw terminal features or other CLI flags, run `omp` (`omp.exe` on Windows) directly.

## Build and test

The launcher and PTY tests live in `cmd/omp-tabs/`, reusable modules in `internal/`, and the extension sources, overlay and Bun tests in `extension/` (`src/`, `omp-tabs.yml`, `tests/`). Packaging stages the extension files flat beside the executable. Run these commands with Go 1.26.2 or newer. Bun is only needed for the extension tests. Integration tests use a standalone OMP with a temporary home and a loopback model fixture. Race detection requires a C compiler.

```sh
go mod verify
go vet ./...
go test ./...
bun test ./extension/tests
```

On Linux or macOS, build and test the packaged launcher.

```sh
./scripts/package.sh
./scripts/integration.sh "$(command -v omp)" "dist/omp-tabs-v1.17.0-$(go env GOOS)-$(go env GOARCH).tar.gz"
```

On Windows, use PowerShell 7. Add `-Race` to the integration command for race detection.

```powershell
./scripts/package.ps1
./scripts/integration.ps1 -Omp (Get-Command omp.exe).Source
```

To benchmark the extension's look painters without starting a model, run `bun scripts/benchmark-look.ts`. It replays 10 seconds of synthetic command output through the real painters for 1, 5 and 10 tabs under `full`, `subtle` and `off` motion and prints the median CPU time, paint count, changed rows and KiB of changed ANSI rows before PTY compression.

Regenerate the original audio with `python scripts/compose.py` (NumPy and SciPy).

## Credits

[OpenCode's adaptive tab layout](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/context/session-tabs-model.ts) was ported to Go in [layout.go](https://github.com/DingTom23/omp-tabs/blob/main/cmd/omp-tabs/layout.go). See [its MIT license](https://github.com/DingTom23/omp-tabs/blob/main/licenses/LICENSE-OpenCode.txt) and [third-party notices](https://github.com/DingTom23/omp-tabs/blob/main/licenses/THIRD_PARTY_NOTICES.txt). Oh My Pi is installed separately.
