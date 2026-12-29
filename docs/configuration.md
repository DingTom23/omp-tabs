# OMP Tabs settings

[简体中文](configuration.zh-CN.md) · [Back to README](../README.md)

Press **Alt+Shift+S**, click **Settings** at the bottom of the sidebar or type `/tabs settings`. **Alt+S** stays with OMP for asides and `/btw`. Use **Tab** to change groups, **↑↓** to select a row, **←→** to adjust, **Backspace** to restore that default and **Esc** to return. You can also click a group or the arrows beside a value.

Under Shortcuts, press **Enter** or click a row, then press the new shortcut. This replaces the first binding and keeps the others. **Del** clears all bindings for that action. **Esc** cancels capture. The launcher checks for conflicts with its other bindings.

Under Voice, use **←→** to change choices and **Enter** to rebind the voice shortcut or activate Download model, the dictionary editor or Microphone test. The dictionary editor uses **n** to add, **Enter** to edit, **Del** to remove and **Esc** to go back; edits save immediately.

Under Project MCP (or via `/pmcp`, available in both ordinary and Project Buddy tabs; `/workflow` and `/session` remain ordinary-tab only), toggle discovered MCP servers with **Space**, **Enter**, **←→** or click. Unchecked servers are saved as `mcp:<name>` entries under `disabledExtensions` in `<project>/.omp/config.yml` (blacklist only, preserving comments and non-`mcp:` items). Disabling hides tools immediately in running tabs; re-enabling a server that was not loaded at startup takes effect after a new tab or `/reload`. **Backspace** clears the project MCP blacklist. `/pmcp` also accepts `list`, `off <name...>`, `on <name...>`, `only <name...>` and `reset`.

Changes save automatically to the user file below. If it doesn't exist, the defaults apply until you make your first change.

| System | Location |
| --- | --- |
| Windows | `%USERPROFILE%\.omp\agent\omp-tabs.yml` |
| Linux, macOS | `~/.omp/agent/omp-tabs.yml` |

It sits beside OMP's own `keybindings.yml`, so upgrading OMP Tabs never overwrites it. When `PI_CODING_AGENT_DIR` is set, the file is read from that directory. `OMP_TABS_CONFIG` can name a full path instead. The file of the same name beside the launcher is OMP configuration that ships with the program. Leave that one alone.

Scrolling, appearance, chimes, shortcuts and the IME Enter guard take effect immediately. Other windows pick up changes in about a second. If a manual edit introduces an error, the bar reports it and the window keeps its last valid settings. Edit forwarding and Administrator options in the file and restart the launcher for those changes.

## Every setting and its default

Write only the lines you want to change.

```yaml
keys:
  newTab: [Alt+T, Alt+Shift+T, Ctrl+Shift+T]
  closeTab: [Alt+W, Alt+Shift+W]
  recent: Ctrl+Q
  reopenTab: Alt+Shift+R
  switcher: Alt+P
  pinTab: Alt+Shift+P
  renameTab: Alt+Shift+N
  moveTabLeft: Alt+Shift+Left
  moveTabRight: Alt+Shift+Right
  prevTab: [Alt+Left, "Alt+,"]
  nextTab: [Alt+Right, Alt+.]
  prevCard: Alt+F7
  nextCard: Alt+F8
  globalDetails: Ctrl+Shift+O
  sidebar: [Alt+B, Alt+Shift+B]
  jump: Alt
  pageUp: PageUp
  pageDown: PageDown
  bottom: Ctrl+End
  find: [Alt+F, Ctrl+Shift+F]
  settings: Alt+Shift+S
  imeEnter: smart

scroll:
  wheel: 3
  detail: 3
  page: full

sound:
  chimes: on
  after: 5

voice:
  enabled: off
  key: Alt+X
  trigger: both
  model: whisper-large-v3-turbo
  language: zh
  preview: on
  autoSend: off
  dictionary: {}

appearance:
  motion: subtle
  liveGroup: auto
  outputPreview: 2
  highlightFailures: true
  detailRows: auto
  sidebarWidth: auto
  tabBarHeight: 1
  tabWidth: normal

forward:
  title: off
  notify: off
  progress: off
  clipboard: off
  cursor: off

admin:
  mode: off
```

## Scrolling, layout and sound

- `scroll.wheel` sets the number of rows per wheel tick in chat, the sidebar and drag selections, from 1 to 20.
- `scroll.detail` sets the wheel step inside details, from 1 to 20. Set it to `off` to scroll the conversation everywhere. The page keys and footer buttons still work. Scrolling past either end of a detail also scrolls the conversation.
- `scroll.page` moves through chat history by a screen with two rows of overlap (`full`) or half a screen (`half`).
- `appearance.detailRows` follows the window height by default (`auto`). Set it to 3–40 for a fixed page size, limited by window height. The command summary sits above the output.
- `appearance.sidebarWidth` accepts `auto` or 20–80 columns. Chat keeps at least 40 columns when shown alongside the sidebar. Below 82 columns the sidebar uses the whole screen.
- `appearance.tabBarHeight` accepts `1`, `2` or `3` rows (default `1`). Two rows add a full-width rule with a bold blue bar under the active tab; three rows add an extra active fill row above the tab strip. Very short windows fall back to one row so the content keeps at least three rows. All bar rows share the same click targets.
- `appearance.tabWidth` accepts `compact`, `normal` (default) or `wide`. Compact hugs titles; normal gives regular tabs a comfortable minimum of 24 cells (soft cap 38); wide uses 30 cells (soft cap 44). When space tightens, padding shrinks back to natural title widths before close buttons are hidden.
- `sound.chimes` accepts `on` or `off`. Set `sound.after` to 0–600 seconds to mute shorter turns. Zero allows turns of any length. The environment variables `OMP_TABS_SOUND=off` and `PI_NOTIFICATIONS=off` take priority.

## IME Enter guard

`keys.imeEnter` protects the main composer from multiline or voice input methods that commit text with a trailing bare Enter (`\r` or `\r\n`). It has three values: `off`, `smart` (default) and `strict`. An invalid value is reported like any other setting error. Change it in **Settings → Shortcuts → IME Enter guard** or under `keys:` in `omp-tabs.yml`; changes save immediately, hot-reload in this window and are picked up by other windows in about a second.

- `off` keeps the old behavior: a bare Enter from the text stream submits immediately.
- `smart` (default) has zero delay and never intercepts a physical Enter. With Windows key records, any `\r` or `\r\n` arriving in relayed/composed text is an inline line break and never submits; physical Enter key records keep going straight through. Without key records (plain VT input), when a single input block contains printable text together with `\r`, the block's `\r`/`\r\n` become inline line breaks; a block containing only a bare `\r` still submits immediately. A `\r\n` pair is normalized to one line break, even when the two halves arrive in separate reads.
- A line-break segment sent to a tab with bracketed paste mode (`mode 2004`) is wrapped in `\x1b[200~` … `\x1b[201~`; inside the paste an inline line break is spelled as one `\r` (OMP drops LF inside a paste block) and ESC bytes are removed so text cannot close the paste early or inject escapes. If the target has not enabled mode 2004, the line break is degraded to an ordinary space to keep the text on one unsent line, because the tested OMP 19.8.16 still submits on a bare LF (`0x0A`) in the composer.
- `strict` adds two heuristics on top of `smart`: a physical-style Enter key record arriving later in the same input read block directly after relayed text (with no other non-text function key between), and a lone bare `\r` arriving within 80 ms after a non-ASCII text input burst (for example Chinese IME speech). An intercepted Enter is always inserted as a newline or placed in the paste block and is never replayed as a submit; the window/rule resets afterwards. Ordinary ASCII typing followed by physical Enter is not intercepted. In strict mode, pressing Enter immediately after finishing non-ASCII input may only insert a line break; press Enter once more to submit.
- The guard applies only to the ordinary main composer. Rename, quick switcher, search, tab menu, settings, approval/password dialogs, sidebar keyboard focus and subsession draft input behave exactly as with `off`. Full-screen AltScreen pages are conservatively left untouched, as is programmatic launcher input such as paste markers or voice auto-insert.

```yaml
keys:
  imeEnter: strict   # off | smart (default) | strict
```

## Voice input

Voice input stays local: capture runs in the source tab's OMP extension and uses OMP's local speech worker, with no cloud fallback. It never edits OMP's own `stt`, `modelRoles.dictation` or `keybindings.yml`; the tab extension's private client is released after each recording or download so the shared worker can idle out. Requires an OMP version exporting `@oh-my-pi/pi-coding-agent/stt` and `AudioCapture` (tested with OMP 19.8.14).

- `voice.enabled` defaults to `off`. Off leaves the key alone and never opens the microphone.
- `voice.key` defaults to `Alt+X` and must include Alt, Ctrl or Super. A key already bound by a shortcut (or a shortcut key already used here) is rejected as a conflict; with voice disabled a shortcut may use that key, but enabling voice then fails validation until one is changed.
- `voice.trigger` is `both` (default), `tap` or `hold`. With `both`, releasing before about 350 ms toggles recording and holding longer ends on release. Hold requires key-release events (Windows console records); terminals without them fall back to tap-to-toggle.
- `voice.model` is `whisper-large-v3-turbo` (default, ~727 MiB, 99 languages), `whisper-small` (~190 MB) or `whisper-base` (~60 MB). Models never download automatically. The Voice tab shows cache status, path, actual disk usage, download progress and cancel; the inference device follows OMP's local model settings and can fall back to CPU.
- `voice.language` is `zh` (default), `auto` or `en`. Supplying the language is usually more stable on short phrases than auto detection.
- `voice.preview` (`on` by default) shows the waveform, confirmed text and dimmed volatile preview above the composer while recording.
- `voice.autoSend` defaults to `off`. Finished text is inserted into the parent composer or the bound subsession draft, never sent automatically unless enabled. Even when on, it submits only if the target view is still in front; otherwise the draft is kept. The target is fixed when recording starts, so switching tabs or views never reroutes text.
- `voice.dictionary` maps recognized phrases to fixed replacements. It is deterministic post-recognition text replacement, not an LLM rewrite, and OMP's STT protocol has no acoustic hotword bias. Matching is ASCII case-insensitive, collapses runs of whitespace, prefers the longest source phrase, and runs in one pass without re-replacing results. A replacement of `""` removes the phrase. YAML mapping order is preserved by the editor.

```yaml
voice:
  enabled: on
  dictionary:
    OMP 塔布斯: omp-tabs
    M C P: MCP
    Git Hub: GitHub
```

**Esc** cancels an active capture or dismisses an error without touching the draft. The **Microphone test** in the Voice tab records for about five seconds and displays the raw and dictionary-processed results without writing to any composer. Errors use stable states such as `model_missing`, `mic_unavailable`, `mic_denied`, `worker_unavailable`, `no_speech`, `session_changed`, `unsupported_host` and `decode_failed`.

## Motion and command groups

- `motion` defaults to `subtle`, keeping the animated dots and working star. `full` adds a sweep across the text on truecolor terminals. `off` stops OMP Tabs animations. OMP's reduced motion setting takes precedence.
- `liveGroup` opens the latest group automatically with `auto`. Choose `collapsed` to open groups by hand.
- `outputPreview` sets the maximum preview lines per command, from 0 to 8. At 0 you can still open the details.
- `highlightFailures` set to `false` disables red text in failure output. Failure status and counts remain visible.

## Shortcuts

Each entry takes one key, or several in `[ ]`. **Leave it empty to give the key back to OMP.**

```yaml
keys:
  recent: Ctrl+T     # Ctrl+T now returns to the last tab
  prevTab: ""        # Alt+Left is OMP's again and moves by word
  nextTab: ""
```

| Name | Action | What it takes from OMP |
| --- | --- | --- |
| `newTab` | Open a tab | |
| `closeTab` | Close the current tab | |
| `recent` | Switch to the last used tab; background tabs needing attention are visited first | Queue a follow-up and approve a tool. Ctrl+Enter also does both in OMP |
| `reopenTab` | Reopen the most recently closed tab in this window | |
| `switcher` | Toggle the global fuzzy quick switcher | |
| `pinTab` | Pin or unpin the current tab | |
| `renameTab` | Rename the current tab in place | |
| `moveTabLeft`, `moveTabRight` | Move the current tab left or right within its zone | |
| `prevTab`, `nextTab` | Switch to the tab on the left or right | Move by word. Ctrl+Left / Right also does this in OMP |
| `prevCard`, `nextCard` | Select the previous or next foldable card and scroll it into view (default **Alt+F7** / **Alt+F8**). With nothing selected, they start from the viewport edges. While searching, they step between matches | |
| `globalDetails` | Toggle native tool details across the whole transcript even when a card is selected | |
| `sidebar` | Toggle the sidebar | Move back one word |
| `settings` | Toggle OMP Tabs settings | |
| `jump` | Go straight to a tab, together with 1 to 9. Takes modifiers only | |
| `pageUp`, `pageDown` | Page through the transcript or a paged detail | Page through the composer |
| `bottom` | Return from history to the latest output | Taken only while viewing history |
| `find` | Search the current tab's scrollback and screen | Replaces forward-word in the composer when bound to `Alt+F` (rebind via `keys.find`; `Ctrl+Shift+F` remains a fallback where the terminal passes it through). While the bar is open it owns every key |

On full-screen pages such as `/model` and `/tree`, **Alt+Left / Right and Alt+B** go to OMP automatically. **Alt+Up** and **Alt+Down** are not bound by default, so they always reach OMP directly — in normal chat **Alt+↑** restores the last queued message (`Alt+↑ to edit`).

Keys are written as in `keybindings.yml`, in any letter case. Modifiers are `Ctrl`, `Alt`, `Shift` and `Super`. Other key names are `Left`, `Right`, `Up`, `Down`, `Home`, `End`, `PageUp`, `PageDown`, `Insert`, `Delete` and `F1` to `F12`. A key that types text needs Ctrl, Alt or Super. Ctrl+C can't be reassigned.

### Card focus and local Ctrl+O

Every foldable card in the conversation — a command group, a command detail, a sub-session tool card or an IRC notice — can be selected on its own. **Alt+F7** / **Alt+F8** (`keys.prevCard` / `keys.nextCard`) move the selection between cards in scrollback and on screen and scroll just enough to keep the selected heading visible; with nothing selected they pick the nearest card from the viewport edge (nextCard from the top down, prevCard from the bottom up). The selected card gets a soft background band over its heading and, once open, its detail rail and footer. **Alt+↑ / Alt+↓** stay with OMP by default (Alt+↑ restores the last queued message).

- **Ctrl+O** with a card selected expands or collapses only that card through the folding host instead of asking OMP to expand the whole transcript. With no card selected, Ctrl+O keeps its original OMP behaviour.
- **Ctrl+Shift+O** (`keys.globalDetails`) toggles native details across the transcript, including from the search bar. If your terminal cannot distinguish the two shortcuts, press **Esc** to clear the selection in the conversation, then **Ctrl+O**.
- When a live group closes automatically, focus returns to the parent group. Scrolling away keeps the card selected. **Ctrl+O** brings it back into view.
- **Esc** clears the selection and is consumed instead of interrupting OMP; typing any text or other key into OMP also clears it. While reading history, the first Esc only drops the selection and the next one returns to the bottom as before.
- Clicking a card heading, its detail rail, footer or buttons selects that card; clicking any other conversation row clears the selection.
- Card focus is inactive on OMP's full-screen pages and while settings, prompts, subsessions, the switcher or rename menus are open.

### Tab bar and statuses

The top bar adapts to the available width. In the default `normal` width mode regular tabs keep a comfortable minimum of 24 cells (soft cap 38) with breathing room before a right-aligned ×, and `wide` raises that to 30 cells (soft cap 44); `compact` hugs titles. When space tightens, padding is reclaimed smoothly back to natural title widths before inactive close buttons dim and disappear; the active tab and close confirmations keep theirs. Pinned tabs stay compact without a close button. Adjacent tabs are separated by one blank cell while room allows. Left and right overflow counters (`‹N` / `N›`) mark hidden tabs and use the most urgent status colour among them. The add button is a compact ` + `.

`appearance.tabBarHeight` switches between one, two and three bar rows. One row keeps the active fill, bold text and underline. Two rows put the tab strip above a thin rule with a bold blue indicator under the active tab (amber for a close confirmation). Three rows add an active-fill padding row above the strip without taking extra horizontal space. On short windows the bar falls back to one row.

The bar, overflow counters and sidebar share seven semantic states, with the most urgent one winning: **!** waiting for approval or input (amber), **◆** a background turn failed (red), **✉** a background message arrived (purple), **◉** working (blue), **●** finished in the background and still unread (green), **○** a restored session not started yet (dim) and **·** idle (dim, brightened on the active tab for contrast). **♪** marks the tab capturing voice input. Close confirmations temporarily replace the tab title in amber.

### Tabs: reopen, pin, rename and reorder

- **Alt+Shift+R** (`keys.reopenTab`) reopens the most recently closed tab in this window. The closed-tab stack lives in memory for the window and keeps up to 20 entries. Reopening restores the tab at its original position inside the matching zone, with its pin and custom name. If that session is already open in this window, the command just switches to it and removes the stack entry. A session held by another window or one that fails to start is reported and stays on the stack.
- **Alt+Shift+P** (`keys.pinTab`) or the tab's right-click menu pins/unpins a tab. Pinned tabs always occupy the leftmost zone, stay compact, hide their close button and refuse × / Alt+W / middle-click / Close current with a short notice until unpinned. Pin and unpin move the tab to the boundary of its new zone. Keyboard moves (**Alt+Shift+Left / Right**, `keys.moveTabLeft` / `moveTabRight`) and drag reordering never cross between pinned and normal zones. Restoring a layout always groups pinned tabs on the left, including older layouts without pin data.
- Double-click a tab, press **Alt+Shift+N** (`keys.renameTab`) or choose **Rename** from its menu to edit the title in place on the top bar. **Enter** saves, **Backspace** deletes, **Ctrl+U** clears and **Esc** cancels. Saving an empty value removes the custom name and restores the automatic title. Custom names are limited to 80 characters, are shown in the bar and sidebar, and automatic title updates never overwrite them.
- Middle-click a tab to close it; pinned tabs refuse as above.
- Right-click a tab for a compact menu: **Rename**, **Pin/Unpin**, **Close others** (keeps pinned tabs and the clicked tab), **Close right** (keeps pinned tabs) and **Close current**. ↑↓ or Ctrl+K/J select, Enter runs and Esc closes; clicking outside also closes the menu.

### Pending jumps with Ctrl+Q

**Ctrl+Q** (`keys.recent`) checks background tabs for pending attention states before falling back to most-recently-used cycling. It jumps in priority order **! waiting approval → ◆ failed → ✉ new message → ● finished**, and within the same priority the newest event first. A short hint on the right of the tab bar explains each jump, such as `→ ! Waiting approval`, and the first jump remembers the tab you started from. Pressing Ctrl+Q after all pending tabs have been visited returns to that original tab (`↩ Back to original tab`). Selecting or opening a tab manually ends the tour. Selecting a tab clears its latched done/failed/message marker, while a live waiting state remains until the tab itself clears it. Tabs that cannot be started or are owned by another window are skipped for the rest of that tour, and a tab that receives a new event after being visited can be visited again. With one tab open, Ctrl+Q toggles the sidebar instead.

### Quick switcher

**Alt+P** (`keys.switcher`) opens a centered fuzzy quick-switch overlay. In narrow or short windows it falls back to a full-width list. Items are grouped in this order:

1. **Needs attention** — background tabs with pending states, ordered `! > ◆ > ✉ > ●` and newest first.
2. **Open tabs** — every other open tab in bar order.
3. **Active subsessions** — running, waiting or input-awaiting subsessions, with their parent tab number.
4. **Recently closed** — the window's closed-tab stack, newest first.
5. **History** — saved sessions not open, in the closed stack or active as a subsession.

Type to filter. Matching is a case-insensitive fuzzy subsequence over the title, custom name, tab number (`#2` or `2`), role and status keywords such as `waiting`, `approval`, `failed`, `error`, `pinned`, `running`, `done`, `dormant`, `idle`, `closed`, `history`, `fork` or `subsession`; Chinese equivalents work too. Multiple space-separated terms must all match. **↑ / ↓** wrap through results, **Home / End** jump to the ends, **PgUp / PgDn** move by a page, **Backspace** deletes and **Ctrl+U** clears the query. **Enter** opens the selection: pending/open tabs switch, a subsession opens inside its parent tab, a recently closed tab reopens with its position, pin and name, and history opens or resumes in a tab. **Alt+Enter** opens the read-only preview for that saved session instead of switching. **Esc** or the switcher shortcut closes the overlay.

While open, the switcher owns every key and paste: nothing reaches OMP, and the pointer cannot click through or scroll other panes (the wheel moves the selection). Status, title, history or closed-stack changes repaint the list live. The header shows the filtered/total count when a filter is active.

### Searching history

**Alt+F** (fallback **Ctrl+Shift+F**, or your `keys.find` binding) opens a compact search bar under the tab bar for the current tab. Typing scans the full 4,096-line scrollback and the visible screen as plain text, ignoring ANSI styles. All visible matches are highlighted: the focused match uses a bright colour and the rest a dimmer one. The counter shows its position, such as `3/17`, or `0/0` when nothing matches. Chinese and other wide characters are aligned by display column.

- **Enter** / **F3** jumps to the next match and **Shift+Enter** / **Shift+F3** to the previous one, wrapping at the ends and scrolling the match into a clear part of the pane.
- **Alt+C** toggles case-sensitive matching and **Alt+R** toggles regular expressions. An invalid pattern shows a short notice and `0/0` instead of failing.
- **Backspace** deletes the last character, **Ctrl+U** clears the query and **Esc** closes the bar while keeping the current scroll position and the selected card.
- When the focused match lies in a card — its heading, an open detail's rail or footer, or an indented preview under a heading — that card becomes the selected card. **Ctrl+O** then toggles it right from the search bar and rescans the matches without moving the view. The `prevCard` / `nextCard` keys (**Alt+F7** / **Alt+F8** by default) also step to the previous or next match, like Shift+Enter / Enter. Closing the bar keeps the card selected so Ctrl+O or the highlight still applies; the next **Esc** or typing clears it. The bar shows a short `Ctrl+O toggle` hint when a card is selected and there is room.
- While the bar is open it owns every key, so nothing typed while searching reaches OMP. The mouse wheel still scrolls the content without changing the focused match; other pointer actions stay with the bar. Switching or closing the searched tab closes the bar; resizing or new output rescans without out-of-range rows or stale highlights, and if a full 4,096-line ring drops rows, the same occurrence stays focused (or the nearest one after it if that row was dropped) without scrolling.

## Project Buddy & Project Memory

Project Buddy stores its config, proactive state and five memory ledgers inside `<sessionDir>/.omp-tabs-buddy/` (never in the project Git root):

- `buddy.json` — name, proactivity (`quiet` / `balanced` / `active`), paused state, `onboarded` flag, fixed `sessionId`.
- `state.json` — proactive monitor cursors, bounded decision log (60 entries) and catch-up hash.
- `memory/{identity,project,decisions,open,later}.md` — human-oriented continuity ledgers (`decisions.md` is append-only).

Buddy keeps a compact context: its prompt, a ~2,400-character memory summary (latest project entries, decisions/open threads and a clipped read-only `MEMORY.md` view) and a small live snapshot, capped at 6,000 characters total. Sessions run under the name `buddy` with a slim read-only tool set; proactive checks wake invisibly and call `buddy_stay_silent` with no visible message, notification or attention badge when there is nothing worth surfacing. During `/compact`, auto-compaction or speculative compaction, Buddy uses a custom `session.compacting` prompt tailored for human thought continuity and appends an index of persisted ledger IDs.

Subcommands: `/buddy [open|memory|settings|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]`.

Ordinary coding tabs use a separate **Project Memory** at `<sessionDir>/memory/MEMORY.md` (with topic `.md` files in the same directory). At session start it loads the first **200 lines or 25 KB** (UTF-8, after stripping leading YAML frontmatter and HTML comments) and freezes that block for the entire session so edits from any tab never invalidate prompt cache. Editing or writing `MEMORY.md` past the cap triggers a concise `tool_result` reminder to move details into topic files.

## Workflows

`/workflow [list | help | <name> [args]]` lists and runs Claude-style workflow JS scripts saved in project `.omp/workflows/` or `.claude/workflows/`, or user `~/.omp/workflows/` / `~/.claude/workflows/` (plus `$CLAUDE_CONFIG_DIR/workflows` when set). Project scripts shadow user scripts with the same name. Plain script names match `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`.

The `workflow` tool is an `exec`-tier extension tool (subject to OMP approval) that accepts `name`, `path`, `script`, JSON-encoded `args` and `timeout` (seconds, default 1800, max 3600). It delegates execution to OMP's `eval` tool, so the eval tool must be available. Scripts are trusted local JavaScript with Bun and filesystem access; static imports are hoisted, `export` keywords on declarations are stripped, and `export const meta` provides `name`, `description` and `phases` for listing/labels. Returned values are formatted as text/JSON and capped at 64 KB.

Compatibility globals: `agent(prompt, opts)` returning the subagent's text or schema-validated data, `parallel(thunks)` and `pipeline(items, ...stages)` mapping failed items/stages to `null` (pipeline skips later stages for a failed item), plus OMP eval's `phase`, `log`, `budget`, `wait` and related helpers. Limits are 16 concurrent agents, 1,000 `agent()` calls and 4,096 pipeline items. `opts.model` accepts an exact `provider/model` selector or `haiku` (mapped to the bundled `sonic` agent); `sonnet`/`opus` use the default subagent model, and role aliases are not accepted by OMP's eval bridge. Scripts can use `opts.phase` for progress labels and `opts.schema`/`opts.schemaMode`, `opts.label`, `opts.agent`/`opts.agentType`, `opts.isolated`, `opts.apply`, `opts.merge` and `opts.tools` are forwarded when present. There is no resume cache yet.

## Terminal forwarding

OMP Tabs draws the screen itself, so by default nothing OMP tells the terminal gets out. Switch on what you need.

| Name | Values | When on |
| --- | --- | --- |
| `title` | `on` `off` | The window title follows the current tab and is restored on exit |
| `notify` | `active` `all` `off` | Forwards the bell and desktop notifications, from the current tab only or from background tabs too |
| `progress` | `on` `off` | Shows progress on the taskbar or terminal tab. Also turn on Native Terminal Progress in OMP's `/settings` |
| `clipboard` | `on` `off` | Lets the current tab copy through the terminal (OSC 52), mostly for SSH. Programs can never read the clipboard |
| `cursor` | `on` `off` | Uses the cursor shape OMP sets, as in Vim mode |

The result depends on what your terminal supports. `notify` sounds alongside the chimes built into OMP Tabs. Set `OMP_TABS_SOUND=off` to silence those. Image protocols can't be forwarded: an image is tied to a place on the screen and would drift as you scroll or switch tabs.

## Administrator commands

Gives each conversation the Administrator tools described in the [README](../README.md#interactive-terminals-and-administrator-commands-windows-and-linux), on Windows and Linux. Off by default. Interactive terminals at your normal privileges don't depend on this setting.

| `mode` | What happens |
| --- | --- |
| `off` | No Administrator tools. Terminals open at your normal privileges only |
| `ask` | Each elevated request waits for Allow, Allow for this conversation or Deny in a dialog, or on Linux in the tab |
| `bypass` | Each elevated request runs without asking. Only the system's own prompt remains when a conversation first elevates: UAC on Windows, the sudo password on Linux |

Restart the launcher after changing the file. Configuration errors, including duplicate Administrator settings, disable the tools in OMP Tabs. Valid shortcuts are preserved.

Use `/admin` for the menu, `/admin status` to inspect this conversation and `/admin revoke` to close its Administrator terminals, keep its other terminals and require confirmation again. Revocation leaves the file and other tabs untouched. New conversations follow the launch configuration.

On Windows, a server started outside OMP Tabs with `omp-tabs admin-mcp` reads `bypass` from this file too, and asks otherwise. `--mode=ask` or `--mode=bypass` after `admin-mcp` overrides the file.

`omp-tabs elevate`, which runs an MCP server such as a desktop automation driver as Administrator, follows the same setting: it refuses to start with `off`, and asks once before starting with `ask`.

## Keyboard support

On Windows, every key reaches OMP in full. Shift+Enter and Ctrl+J both start a new line.

On Linux and macOS, Shift+Enter needs a terminal with the kitty keyboard protocol or xterm's modifyOtherKeys. Other terminals can't tell it from Enter, so use Ctrl+J there.
