# Project Buddy, Workflows, Subsessions & Session Tree

[简体中文](buddy-and-workflows.zh-CN.md) · [Back to README](../README.md) · [Configuration](configuration.md)

---

## Project Buddy & Project Memory

Run **`/buddy`** inside any tab to open a project-scoped companion tab (`◇ Buddy`) pinned to the leftmost slot of the top bar.

### Capabilities & Guardrails

- **Five Markdown ledgers**: Maintains cross-session continuity under `<sessionDir>/.omp-tabs-buddy/memory/`: `identity.md`, `project.md`, `decisions.md`, `open.md`, and `later.md`. The stable memory block is separated from the compact live snapshot to stay prompt-cache friendly.
- **Read-only by default**: Keeps `bash`, `eval`, `edit`, `write`, and `task` disabled, and starts with no MCP tools. Opt in specific direct MCP servers per project via `/buddy mcp on <name...>` (or **Buddy MCP** in `/buddy settings`), while still honoring the project `/pmcp` blacklist.
- **Cross-session observation & messaging**:
  - `search_sessions` / `read_session`: Search and inspect past project sessions.
  - `project_overview`: Compact live snapshot of open tabs, subsessions, peers, and git state.
  - `message_session`: Deliver messages across tabs, waking dormant or closed saved sessions automatically in the background (pass `scope: "all"` for live cross-project peers).
  - `create_session`: Launches a fresh ordinary coding tab in the background with clean context (full tool set, without stealing focus). Requires an exact `provider/model-id` (never inherits Buddy's model; prefers low-cost models for ordinary tasks; verifies reported model, fallback state, and optional `reasoning_effort` before delivering an optional self-contained `prompt`, failing closed on mismatch or unconfirmed status).
  - Dedicated `session.compacting` prompt preserves confirmed decisions, rejected directions, open threads, and resume hooks.

### Mentioning Tabs (`#1`)

Type `#1` at the start of a prompt or after a space to mention an open tab (`Tab #1` ranks ahead of GitHub PRs and Issues; type `pr #1` or `issue #1` to narrow to GitHub). Selecting a tab inserts a durable `session://<full-session-id>` link that keeps pointing to the same conversation even after tabs renumber or close; `message_session` resolves the link and can wake closed sessions automatically. Plain untagged `#N` continues to refer to the current window position.

### Commands & Triggers

- `/buddy [open|memory|settings|mcp [list|on <name...>|off <name...>|only <name...>|all|none]|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]`
- **Buddy Triggers** (**Settings → Triggers** / `triggers:` in `omp-tabs.yml`): By default, only **hook-back receipts** are enabled — when a tab finishes work assigned by Buddy via `message_session`, a compact receipt arrives via the normal incoming card and wakes Buddy automatically. Ambient **new commits**, **scheduled scans** (5–1440 min, default 60), and **background tab completion** triggers default off. See [Buddy triggers](configuration.md#buddy-triggers-and-hook-back-receipts).

### Project Memory (Ordinary Tabs)

Ordinary coding tabs persist lasting preferences, corrections, and project decisions under `<sessionDir>/memory/MEMORY.md` (created on first save). Ask the agent in plain language to remember, update, or forget anything. Each session loads a fixed snapshot of the first 200 lines or 25 KB and reads topic files on demand. Buddy can read `MEMORY.md` while keeping its own five ledgers separate.

---

## Dynamic Workflows & Ultra Mode

`/workflow` executes Claude Code–style dynamic JavaScript workflows on OMP's `eval` kernel. Save scripts under `.omp/workflows/<name>.js`, `.claude/workflows/<name>.js`, `~/.omp/workflows/`, or `~/.claude/workflows/`. Models can also invoke the `workflow` tool with a saved `name`, `path`, or inline `script` plus optional JSON `args`.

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

- **Commands**: `/workflow` or `/workflow list`, `/workflow <name> [args]`, `/workflow help`.
- **Prelude API**: `agent(prompt, { label, phase, schema, model, agent, agentType, reasoning_effort, timeout, isolated, apply, merge })`, `parallel(thunks)` (failures become `null`), `parallelSettled(thunks)` (returns `{ ok, value }` or `{ ok, error }` per item), `pipeline(items, ...stages)` (streaming; failed stages yield `null` and skip remaining stages for that item), `workflowStats()` (`{ total, running, completed, failed, phases, errors }`), `phase`, `log`, `budget`, `args`, `meta`. Default-exported functions (`export default async (args) => ...`) are invoked with `args`.
- **Observability & backgrounding**: Live progress streams through `onUpdate`, custom `renderCall`/`renderResult` views, and `/workflow` status text. Auto-backgrounded `eval` cells preserve the pending result file and return a backgrounded status instead of failing; when any agent fails, a compact `[workflow stats: ...]` summary is appended to the report.
- **Default orchestration hint**: Ordinary coding tabs append a concise multi-agent orchestration hint (`<!-- omp-tabs-workflow -->`) distinguishing `task`, `subsession`, and `workflow`; Ultra mode and FMTBM replace it without duplication.
- **Limits**: 16 concurrent agents, 1,000 agent calls, 4,096 pipeline items.
- **Model selection**: Accepts exact OMP `provider/model` selectors or Claude's `haiku` tier (mapped to `sonic`); `sonnet`/`opus` use OMP's default subagent config (role aliases such as `@smol` are not accepted).
- **Trust model**: Scripts run locally with Bun and filesystem access (`workflow` tool is `exec`-tier under OMP approval; `/workflow` is explicit user invocation). Static imports are hoisted; checkpoint/resume caching is not yet implemented.

### Ultra Mode

Session-scoped orchestration policy inspired by Claude Code's `ultracode` (does not alter reasoning effort). When active, the extension appends a system-prompt block instructing the model to plan substantive tasks as dynamic workflows and parallel subagents with independent cross-checks.

- Toggle with `/ultra on`, `/ultra off`, `/ultra`, or `/ultra status`. Persisted on the conversation branch, surviving `/clear`, resume, and fork; `/new` starts off.
- Prefix any single prompt with `ultracode` to opt that turn in (occurrences inside backticks or code fences are ignored).
- Status bar shows `⚡ Ultra mode`. Turn off for routine small edits to save tokens.

### Fuck My Token Budget Mode (beta)

Intentionally oversized session-scoped orchestration mode (does not alter reasoning effort). Runs real 3-stage orchestration — orthogonal **Fan-out**, hierarchical chunked **Reduce** (`chunkSize = 8`), and adversarial **Verify** — inside a single `workflow` call using `parallelSettled` to saturate the 16 concurrent `agent()` slots (at least 8 seats for trivial requests, 64 by default for substantive work, or a user-specified headcount; split >1,000 into sequential waves).

- Toggle with `/waste on`, `/waste off`, `/waste`, or `/waste status` (`/waste fmtbm` enables). Stored on the conversation branch as `omp-tabs-waste`, surviving `/clear`, resume, and fork; `/new` starts off; subagents do not inherit it.
- Include standalone `fmtbm`, `fwtm`, or `wastemode` (case-insensitive, outside inline code and fenced blocks) in a prompt to opt a single turn in.
- Ends every reply with a compact factual **Run receipt** with real `workflowStats()` counts, the verified answer, and any notable dissent or uncertainty. Status bar shows `💸 Fuck My Token Budget Mode`. Keep it off for ordinary work.

---

## Subsessions

The `subsession` tool lets the main model spawn named parallel subsessions with isolated OMP contexts inside the same tab (without adding top-bar tabs).

- **Model & isolation**: Inherits the parent's model and reasoning effort (including `auto`) unless an exact `provider/model-id[@upstream]` or effort (`off`/`low`/…/`max`) is specified; unavailable combinations fail loudly with no silent substitution. Subsessions load no other extensions and never receive Administrator or terminal tools.
- **In-tab view**: When a tab has subsessions, a compact list sits above the composer (`▎ Subsessions N · Alt+J`). Click any row or press **Alt+J** to enter its live view; **■ Stop** cancels only that subsession's current turn while keeping its context; send messages directly to steer running subsessions at the next step boundary or resume finished ones. **Esc** returns to the parent.
- **Lifecycle**:
  - Finished subsessions report their final answer once over AgentMesh IRC (waiting for a busy parent to turn idle) without leaking child tool history into parent context.
  - Once a subsession exists, OMP's native `task` tool is hidden in favor of `subsession`, returning when no subsessions remain (`/clear`, rewind, `/new`).
  - Tool approvals appear inside the subsession view (**Allow** / **Allow for this session** / **Deny**); HTML forms are declined with an explanation.
  - `/new`, `/clear`, rewind, tab close, or cancelling an unstarted parent turn with **Esc** cancels live subsessions while preserving saved history. Restored subsessions stay dormant until messaged.

---

## Native AgentMesh IRC & Progressive Session Tree

All sessions — ordinary tabs, Project Buddy, and subsessions — communicate over OMP's native AgentMesh (IRC) through the single unified **`message_session`** tool:

- Resolves targets by logical name (`parent`/`main`, custom tab name, title fragment, `subId`, `sessionId`, or pid), rejects ambiguous matches, and enforces duplicate, rate-limit, and WakeBudget guards.
- Defaults to `mode: "aside"` (`?progress`, non-interrupting) and wakes dormant or closed saved sessions in the background automatically on main tabs and Buddy; pass `mode: "steer"` for immediate delivery/wake (Buddy wraps steer in `<advisory>` and requires explicit user intent), and `scope: "all"` for cross-project live peers.
- Native `write` (`agent://<pid>`) uses the same channel. With `task.crossInstance` off, `message_session` falls back to the private inbox for parent delivery; promoted subsessions stop auto-reporting to their former parent while remaining reachable on AgentMesh.
- Traffic renders as inline OMP IRC cards, raises the purple **✉** beacon on background tabs (jump via **Ctrl+Q**), persists as compact folded inbound cards after live cards expire, and aggregates in the full-screen **`/irc`** reader.

### Progressive Session Tree

The sidebar (`Alt+B`) displays a multi-level tree nesting subsessions and `/fork` children (from JSONL `parentSession`) beneath their parent with live status dots even when inactive. Collapse state persists in `.omp-tabs-subsessions/tree.json` (with cycle breaking and orphan rooting).

- **`/session move [root|up|<id or title>]`** (or **M** in the sidebar): Reparents a session inside `tree.json` overrides without modifying OMP JSONL files (strict cycle prevention).
- **`/session promote [subId] [root|up|<target>]`** (or **P** in the sidebar): Graduates an idle/finished managed subsession into an independent top-level interactive tab (`promoted: true` in `tree.json`), detaching RPC management and parent close/auto-report hooks while preserving full context and history. Refuses to interrupt a running turn.
