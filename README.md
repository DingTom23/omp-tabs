<div align="center">

<a href="https://github.com/DingTom23/omp-tabs/releases/latest">
  <img src="docs/assets/hero-banner.png" alt="OMP Tabs — Multi-tab AI Workspace & Terminal Orchestrator for Oh My Pi" width="100%" />
</a>

<h1>OMP Tabs</h1>

<p>
  <strong>Multi-tab AI Workspace &amp; Terminal Orchestrator for <a href="https://github.com/can1357/oh-my-pi">Oh My Pi</a></strong>
</p>

<p>
  Run up to 15 parallel OMP conversations in one terminal — with borderless foldable tool cards,<br />
  a Claude-Code style bottom composer, Project Buddy, subsessions, dynamic workflows, and <strong>Shiori (栞)</strong>.
</p>

<p>
  <a href="https://github.com/DingTom23/omp-tabs/releases/latest"><img src="https://img.shields.io/github/v/release/DingTom23/omp-tabs?style=flat-square&color=F5D682&labelColor=181D29" alt="Latest Release" /></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-96B284?style=flat-square&labelColor=181D29" alt="Platforms" />
  <img src="https://img.shields.io/badge/Go-1.26%2B-68AEFF?style=flat-square&labelColor=181D29" alt="Go 1.26+" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-C24E5E?style=flat-square&labelColor=181D29" alt="MIT License" /></a>
</p>

<p>
  <strong>English</strong> &nbsp;·&nbsp;
  <a href="README.zh-CN.md">简体中文</a> &nbsp;·&nbsp;
  <a href="https://github.com/DingTom23/omp-tabs/releases/latest">Download</a> &nbsp;·&nbsp;
  <a href="#quick-start">Quick Start</a> &nbsp;·&nbsp;
  <a href="docs/configuration.md">Configuration</a>
</p>

</div>

---

## Highlights

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>Multi-Tab Parallel Workspace</h3>
      <p>
        Run up to <strong>15 independent OMP sessions</strong> in one terminal, each with its own process, draft, and 4,096-line scrollback. Adaptive tab bar, <strong>7 semantic status beacons</strong>, background prewarming, fuzzy quick switcher (<code>Alt+P</code>), and priority attention jump (<code>Ctrl+Q</code>).
      </p>
    </td>
    <td width="50%" valign="top">
      <h3>Borderless Cards &amp; Bottom Composer</h3>
      <p>
        Consecutive tool calls fold into clean, borderless groups with a hover accent rail (<code>▎</code>), breathing status dots, and inline diffs for <code>read</code> / <code>edit</code> / <code>write</code> / <code>MCP</code>. The Prompt editor stays <strong>pinned to the bottom</strong> even on short sessions.
      </p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>Meet Shiori (栞) — Zero-Flicker TUI Companion</h3>
      <p>
        Native Go transparent sprite compositor featuring <strong>Shiori</strong> (<em>bookmark</em> in Japanese): an animated Welcome Stage on empty tabs and a 16×7 <strong>Mini Shiori</strong> roaming your composer roof — complete with <strong>mouse hover-dodge</strong> and pure underlying text copy.
      </p>
    </td>
    <td width="50%" valign="top">
      <h3>Project Buddy &amp; Persistent Memory</h3>
      <p>
        Pin a read-only <code>◇ Buddy</code> tab per project backed by five editable Markdown ledgers, cross-session history search, durable <code>#1</code> tab mentions, background session spawning, and automatic <strong>hook-back completion receipts</strong>.
      </p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>Subsessions, Workflows &amp; Ultra Mode</h3>
      <p>
        Spawn named parallel <strong>subsessions</strong> inside a tab (<code>Alt+J</code>), organize forks and children in a progressive <strong>Session Tree</strong>, communicate over native <strong>AgentMesh IRC</strong>, and run Claude-style JS <code>/workflow</code> scripts or <code>/ultra</code> orchestration.
      </p>
    </td>
    <td width="50%" valign="top">
      <h3>Interactive Terminals &amp; Safe Elevation</h3>
      <p>
        Built-in interactive PTYs (<code>shell_open/send/query/watch/resize</code>) with named keys, bracketed paste, regex watches, and <code>screen</code> snapshots — plus per-conversation Windows UAC / Linux <code>sudo</code> elevation with audit logging.
      </p>
    </td>
  </tr>
</table>

---

## Live Workspace in Action

<div align="center">
  <img src="docs/assets/workspace-live.gif" alt="OMP Tabs live workspace with foldable command groups, breathing status dots, bottom-pinned composer, and Mini Shiori" width="100%" />
  <br />
  <sub>
    Adaptive tab bar · Borderless foldable command groups (<code>#1 ▸</code> / <code>#2 ▾</code>) · Joined live progress · Bottom-pinned Prompt editor · Mini Shiori reacting to task completion
  </sub>
</div>

> **Seven Semantic Beacons** shared across tabs, overflow counters, and sidebar (most urgent wins):<br />
> **!** Waiting approval (amber) · **◆** Failed (red) · **✉** Unread IRC message (purple) · **◉** Working (blue) · **●** Done (green) · **○ / ◌** Dormant / warming (dim) · **·** Idle (dim)

---

## Meet Shiori (栞)

<div align="center">
  <img src="docs/assets/shiori-welcome.gif" alt="Shiori Welcome Stage entrance animation with glasses glint and 8-frame breathing hair breeze" width="100%" />
  <br />
  <sub>
    <code>/shiori auto</code> — Entrance animation (glasses push + 3-frame lens glint) into an 8-frame breathing hair breeze above the bottom-pinned composer
  </sub>
</div>

Switch modes silently at any time with **`/shiori`** (alias `/girl`) or set `OMP_TABS_GIRL`:

| Command | Mode |
| --- | --- |
| `/shiori auto` | **Default** — Animated Welcome Stage on fresh tabs; transitions seamlessly to Mini Shiori once you chat |
| `/shiori mini` | 16×7 pixel Mini Shiori walking, reading, peeking as you type, and celebrating on task completion |
| `/shiori welcome` | Keep the full Welcome Stage portrait active |
| `/shiori replay` | Replay Shiori's entrance animation |
| `/shiori icon` | Open the calm static portrait overlay |
| `/shiori off` | Hide Shiori completely (`OMP_TABS_GIRL=off` at launch) |

> **Zero interference**: Hovering the mouse over Mini Shiori makes her step aside automatically; dragging a selection always copies pure underlying terminal text without sprite artifacts; respects `appearance.motion: off`.

---

## Multi-Agent Orchestration & Session Tree

<div align="center">
  <img src="docs/assets/subsessions-tree.png" alt="Project Sidebar Session Tree, Project Buddy AgentMesh IRC, and inline Subsessions list" width="100%" />
  <br />
  <sub>
    Progressive Session Tree sidebar (<code>Alt+B</code>) · <code>◇ Buddy</code> with AgentMesh IRC hook-back receipts · Inline Subsessions bar (<code>Alt+J</code>) · <code>#1</code> durable tab mentions
  </sub>
</div>

```mermaid
flowchart LR
  Launcher["OMP Tabs Go Launcher<br/>PTY · Bottom Composer · Shiori · Fold UI"]
  Buddy["◇ Project Buddy<br/>5 Markdown Ledgers · Read-Only"]
  Tab1["Tab #1 · Ordinary Session<br/>Project Memory · /workflow · /ultra"]
  Sub1["Subsession #s1<br/>Isolated OMP Context"]
  Sub2["Subsession #s2<br/>Parallel Worker"]
  Mesh(("AgentMesh IRC<br/>message_session"))
  Admin["Interactive PTYs & Admin<br/>shell_* · admin_run · audit log"]

  Launcher --> Buddy
  Launcher --> Tab1
  Tab1 --> Sub1
  Tab1 --> Sub2
  Buddy <--> Mesh
  Tab1 <--> Mesh
  Sub1 <--> Mesh
  Sub2 <--> Mesh
  Tab1 --> Admin
```

---

## Quick Start

Install [standalone Oh My Pi](https://github.com/can1357/oh-my-pi/releases) and verify `omp` (`omp.exe` on Windows) runs on its own (integration tests target OMP 19.8.14). Download the matching archive from [Releases](https://github.com/DingTom23/omp-tabs/releases/latest) and **extract it in full**, keeping the `.ts`, `.yml`, and `sounds/` files next to the binary.

| Platform | x86-64 | ARM64 |
| --- | --- | --- |
| **Windows** | `omp-tabs-v1.17.0-windows-amd64.zip` | — |
| **Linux** | `omp-tabs-v1.17.0-linux-amd64.tar.gz` | `omp-tabs-v1.17.0-linux-arm64.tar.gz` |
| **macOS** | `omp-tabs-v1.17.0-darwin-amd64.tar.gz` | `omp-tabs-v1.17.0-darwin-arm64.tar.gz` |

**Windows (PowerShell)** — extract into `$HOME\Tools\omp-tabs`, then run inside any project folder:

```powershell
& "$HOME\Tools\omp-tabs\omp-tabs.exe"
```

**Linux & macOS** — extract and add to `PATH`, then run `omp-tabs` in any project folder:

```sh
mkdir -p "$HOME/.local/opt"
tar -xzf omp-tabs-v1.17.0-linux-amd64.tar.gz -C "$HOME/.local/opt"
export PATH="$HOME/.local/opt/omp-tabs:$PATH"
omp-tabs --version
```

<details>
<summary>Platform notes, OMP binary resolution &amp; uninstall</summary>

- **OMP lookup order**: absolute `OMP_TABS_OMP` env override → sibling `omp` binary → `PATH`. No shell profile edits required.
- **macOS**: uses `pbcopy` and `afplay`; map Option to Meta in your terminal for `Alt` shortcuts if needed.
- **Linux**: uses `wl-copy` (Wayland) or `xclip`/`xsel` (X11) for clipboard and `pw-play`/`paplay`/`aplay` for chimes (all optional). Over headless SSH, use your local terminal's native selection and run inside `tmux` for persistence.
- **Uninstall**: exit your sessions and delete the extracted folder — your OMP install and settings remain untouched.

</details>

---

## Essential Controls

| Shortcut / Command | Action |
| --- | --- |
| **`Alt+T`** or **`+`** | Open a new tab in the workspace directory (up to 15 ordinary tabs) |
| **`Alt+P`** | Global fuzzy quick switcher (pending events, tabs, subsessions, closed, history) |
| **`Ctrl+Q`** | Jump to background tabs needing attention (`!` → `◆` → `✉` → `●`), or cycle recent tabs |
| **`Alt+B`** or **`/tabs`** | Toggle the progressive Session Tree & Prompts sidebar |
| **`Alt+J`** | Jump into the next running or waiting subsession (`Esc` returns to parent) |
| **`Alt+F`** / **`Ctrl+Shift+F`** | Search scrollback and screen (`Enter` / `F3` next, `Alt+C` case, `Alt+R` regex) |
| **`Ctrl+O`** / **`Alt+F7, F8`** | Toggle selected card detail / navigate foldable command cards |
| **`Alt+Shift+S`** | Open Settings (scroll speed, motion, chimes, shortcuts, triggers, Project MCP) |
| **`/buddy`** / **`/workflow`** / **`/ultra`** | Open Project Buddy · run dynamic JS workflows · toggle Ultra orchestration |
| **`/shiori [auto\|mini\|off]`** | Switch Shiori companion mode silently |

<details>
<summary><strong>Complete keyboard, mouse &amp; slash-command reference (30+ controls)</strong></summary>

| Input | Action |
| --- | --- |
| **+** or **Alt+T** | Open a session in the startup directory (up to 15 ordinary tabs; when full replaces selected/LRU unpinned tab with confirmation if busy/waiting/draft) |
| **Alt+Shift+S** / **/tabs settings** | Adjust wheel speed, detail size, sidebar width, motion, chimes, shortcuts, triggers, and project MCP servers (auto-saved) |
| **/pmcp** | Open **Settings → Project MCP** (persisted as `disabledExtensions: [mcp:<name>]` in `.omp/config.yml`); also supports `list`, `off`, `on`, `only`, `reset` |
| **/workflow** | List or run Claude-style workflow scripts in `.omp/workflows/`, `.claude/workflows/`, `~/.omp/workflows/`, or `~/.claude/workflows/` |
| **/ultra [on\|off\|status]** | Toggle session-scoped Ultra workflow orchestration (survives `/clear`, resume, fork) |
| **/waste [on\|off\|status]** | Toggle Fuck My Token Budget Mode (beta): oversized 3-stage fan-out/reduce/verify `workflow` mode (`/waste fmtbm` enables; survives `/clear`, resume, fork) |
| **/buddy [...]** | Open or manage the pinned `◇ Buddy` tab (`open`, `memory`, `settings`, `mcp`, `pause`, `resume`, `reset`, `rename`, `jump`, `delete`, `status`) |
| **/session move \| promote** | Reparent a session in the tree (`M` in sidebar) or promote a subsession to a top-level tab (`P` in sidebar) |
| **/irc** / **/watches** / **/admin** | Open full-screen AgentMesh IRC reader · interactive terminal watch reader · Administrator mode & revocation menu |
| **/prompt inspect** | Inspect system prompt overrides, role injection, diffs, and token estimates (`diff`, `final`, `base`, `preview`) |
| **Ctrl+Q** | Priority jump to background tabs needing attention, then return to origin; otherwise cycle recent tabs |
| **Alt+P** | Global fuzzy quick switcher (`Enter` open, `Alt+Enter` read-only preview, `Esc` close) |
| **Alt+Shift+R** | Reopen most recently closed tab in this window (up to 20), restoring slot, pin, and custom name |
| **Alt+Shift+P** | Pin or unpin current tab (pinned tabs stay compact on the left and resist closing) |
| Double-click tab / **Alt+Shift+N** | Rename tab inline (`Enter` save, empty restores auto title, `Esc` cancel, `Ctrl+U` clear) |
| **Alt+Shift+← / →** or drag tab | Reorder tabs within their pinned or normal zone |
| Click tab / **Alt+1…9** / **Alt+←, →** | Switch sessions without pausing background work (wheel over bar also switches) |
| **×** / **Alt+W** / Middle-click | Close tab (double-confirm within 4.5 s if busy or holding a draft; pinned tabs refuse) |
| Right-click a tab | Context menu: Rename, Pin/Unpin, Close others, Close right, Close current |
| Left-drag, then right-click / **Ctrl+C** | Copy selected text (with no selection, `Ctrl+C` passes to OMP; hold near top/bottom edge to auto-scroll; `PgUp`/`PgDn` extends selection) |
| **Copy** in a detail | Copy full multi-page output cleanly without frames or soft wraps |
| **Alt+F** (`Ctrl+Shift+F`) | Search scrollback & screen (`Enter`/`Shift+Enter`/`F3` step, `Alt+C` case, `Alt+R` regex, `Esc` keep scroll) |
| **Alt+J** | Open first running/waiting subsession; press again to cycle |
| **Alt+F7** / **Alt+F8** | Select previous / next foldable card (`Alt+↑` stays with OMP to restore last queued message) |
| **Esc** / **Ctrl+End** | Clear selection or jump back to live bottom (double-Esc at idle opens OMP rewind) |
| **PgUp / PgDn** / Mouse wheel | Scroll focused multi-page detail, sidebar, or transcript |
| **Shift+Enter** or **Ctrl+J** | Insert newline in the composer |
| **/exit** | Exit active OMP session (closing the last tab returns to shell) |

Every tab shortcut can be remapped or returned to OMP in [Configuration](docs/configuration.md). On full-screen OMP pages (`/model`, `/tree`), `Alt+←/→` and `Alt+B` pass through to OMP.

</details>

---

## Documentation

Deep-dive reference guides (available in both English and 简体中文):

| Guide | What's Inside |
| --- | --- |
| [**Core Features, Prompts & Preferences**](docs/features.md) | Foldable command cards, Shiori compositor, workspace restore & prewarm, read-only viewer, roles & system prompt overrides, env vars, boundaries |
| [**Project Buddy, Workflows & Subsessions**](docs/buddy-and-workflows.md) | `◇ Buddy` ledgers & triggers, `#1` tab mentions, Project Memory, `/workflow` JS prelude, `/ultra` & `/waste` modes, Subsessions, AgentMesh IRC & Session Tree |
| [**Interactive Terminals & Admin Elevation**](docs/terminals-and-admin.md) | `shell_open/send/query/watch/resize`, `screen` snapshots, `shell-mcp`, Windows UAC & Linux `sudo` per-conversation elevation, `elevate`, audit logs |
| [**Configuration Reference**](docs/configuration.md) | Complete `~/.omp/agent/omp-tabs.yml` schema — motion, chimes, tab bar layout, keybindings, forwarding, IME Enter guard, queue delivery, Buddy triggers |

---

## Build & Test

<details>
<summary>Development setup, test suites, packaging &amp; benchmarks (Go 1.26.2+ &amp; Bun)</summary>

The Go launcher and PTY tests live in `cmd/omp-tabs/`, shared packages in `internal/`, and TypeScript extensions + Bun tests in `extension/`.

```sh
go mod verify
go vet ./...
go test ./...
bun test ./extension/tests
```

**Package & integration tests (Linux / macOS):**

```sh
./scripts/package.sh
./scripts/integration.sh "$(command -v omp)" "dist/omp-tabs-v1.17.0-$(go env GOOS)-$(go env GOARCH).tar.gz"
```

**Package & integration tests (Windows, PowerShell 7 — add `-Race` for race detection):**

```powershell
./scripts/package.ps1
./scripts/integration.ps1 -Omp (Get-Command omp.exe).Source
```

- **Look painter benchmark**: `bun scripts/benchmark-look.ts` (replays 10 s of synthetic output across 1 / 5 / 10 tabs under `full` / `subtle` / `off` motion).
- **Audio synthesis**: `python scripts/compose.py` (NumPy + SciPy).
- **README visual assets**: `python scripts/render-readme-assets.py` (Pillow, renders directly from embedded Shiori pixel sprites).

</details>

## Credits & License

[OpenCode's adaptive tab layout](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/context/session-tabs-model.ts) was ported to Go in [layout.go](cmd/omp-tabs/layout.go) ([MIT license](licenses/LICENSE-OpenCode.txt), [third-party notices](licenses/THIRD_PARTY_NOTICES.txt)). Oh My Pi is installed separately. Released under the [MIT License](LICENSE).
