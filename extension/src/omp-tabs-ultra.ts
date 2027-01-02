// Ultra mode: a session-scoped orchestration policy for OMP Tabs, inspired by
// Claude Code's ultracode setting. It does not change reasoning effort; it
// appends a standing system-prompt block so the model plans substantive work
// as dynamic workflows and parallel subagents instead of doing everything
// serially in the main context.
//
// Enable it with `/ultra on` (persisted as a custom session entry), toggle
// with `/ultra`, or prefix a single prompt with the `ultracode` keyword.
import { homedir } from "node:os";
import { WORKFLOW_HINT_MARKER, listWorkflowScripts } from "./omp-tabs-workflow.ts";

export const ULTRA_ENTRY = "omp-tabs-ultra";
export const ULTRA_MARKER = "<!-- omp-tabs-ultra -->";
export const ULTRA_STATUS_KEY = "ultra";
export const ULTRA_KEYWORD_RE = /\bultracode\b/i;

// The newest omp-tabs-ultra entry on the conversation's branch wins. Ultra is a
// session-scoped work mode: /clear appends a reset_boundary but keeps the
// branch history, so the setting survives /clear as it does resume/fork; only
// /new (a fresh branch with no entry) starts off.
export function ultraEnabled(sessionManager) {
  try {
    const branch = sessionManager?.getBranch?.();
    if (!Array.isArray(branch)) return false;
    for (let i = branch.length - 1; i >= 0; i--) {
      const entry = branch[i];
      if (entry?.type === "custom" && entry.customType === ULTRA_ENTRY && entry.data && typeof entry.data.on === "boolean") {
        return entry.data.on;
      }
    }
  } catch {
    /* no session yet */
  }
  return false;
}

// A prompt keyword opts one request in even when the session toggle is off.
// Code spans and fenced blocks are documentation, not an opt-in.
export function promptWantsUltra(prompt) {
  if (typeof prompt !== "string" || !prompt) return false;
  const text = prompt.replace(/(?:```|~~~)[\s\S]*?(?:```|~~~)/g, " ").replace(/`[^`\n]*`/g, " ");
  return ULTRA_KEYWORD_RE.test(text);
}

function savedWorkflowLines(options) {
  let entries = [];
  try {
    entries = listWorkflowScripts(options);
  } catch {
    entries = [];
  }
  if (!entries.length) {
    return ["- None saved yet. Pass an inline `script`, or save one under `.omp/workflows/<name>.js` (project) or `~/.omp/workflows/<name>.js` (user)."];
  }
  return entries.slice(0, 20).map((entry) => {
    const scope = entry.scope === "user" ? "user" : "project";
    const description = entry.description ? ` — ${entry.description}` : "";
    const phases = entry.phases?.length ? ` — phases: ${entry.phases.join(" → ")}` : "";
    return `- \`${entry.name}\` (${scope})${description}${phases}`;
  });
}

// The standing block appended to OMP's system prompt while Ultra mode is on.
export function ultraPrompt(options = {}) {
  const lines = [
    ULTRA_MARKER,
    "# Ultra mode",
    "Ultra mode is an orchestration policy for this conversation; it is independent of your reasoning effort. For every substantive request, plan and delegate the work across multiple agents instead of doing all of it serially in the main context.",
    "",
    "## Decide first",
    "- Trivial requests (a quick lookup, one tiny edit, a yes/no question, casual chat): answer directly; do not spawn agents or write a workflow.",
    "- Substantive requests (multi-file changes, codebase-wide audits, large migrations, cross-checked research, multi-angle design, generate→verify loops, repeated checks, or anything larger than one context can hold): orchestrate by default. Do not wait for the user to ask for a workflow.",
    "",
    "## Pick the mechanism",
    "- Use the `workflow` tool (dynamic workflow script) when the work fans out across many files, items or angles, has multiple stages (scan → verify → synthesize), or needs cross-checking. The script holds the loop, branching and intermediate results, so only the final report returns to your context. Prefer an inline `script` for a task-specific workflow; use a saved `name` or `path` when a saved workflow fits.",
    "- Use `subsession` (persistent, visible workers you can steer mid-run) for independent slices that need conversation, the full tool set, or long-running parallel work. When `subsession` is unavailable, or for lightweight one-shot scouting/reviewing, use `task` subagents. Launch independent slices in parallel, not one after another.",
    "- Keep the main context for planning, judging results, resolving conflicts and talking to the user. Delegate heavy reading, implementation and test runs.",
    "",
    "## Workflow script cheatsheet",
    "- Start with `export const meta = { name, description, phases: [{ title }] }` and `return` a final report.",
    "- Globals: `agent(prompt, { label, phase, schema, model, agent, agentType, reasoning_effort, timeout, isolated, apply, merge })` returns text or schema-validated data; `parallel(thunks)` maps failed items to `null`; `parallelSettled(thunks)` returns `{ ok, value }` or `{ ok, error }`; `pipeline(items, ...stages)` runs stages per item and skips later stages for a failed item; `workflowStats()` returns `{ total, running, completed, failed, phases, errors }`; `phase(title)`, `log(message)`, `args`, `meta`, `budget`.",
    "- `model` accepts an exact `provider/model` selector or `haiku`; omit it to inherit. Limits: 16 concurrent agents, 1,000 agent() calls, 4,096 pipeline items, 1800s default timeout.",
    "- Example:",
    "```js",
    'export const meta = { name: "audit", description: "Scan and verify", phases: [{ title: "Scan" }, { title: "Verify" }] };',
    'const items = args?.items ?? ["path/a", "path/b"];',
    'const found = await parallel(items.map((item) => () => agent(`Inspect ${item}. Report concrete issues.`, { label: `scan ${item}`, phase: "Scan" })));',
    'const verified = await pipeline(found, (f, i) => agent(`Verify against the repo: ${JSON.stringify(f)}`, { phase: "Verify" }));',
    "return { verified };",
    "```",
    "- The `workflow` tool is exec-tier and may show the user one approval prompt; that is expected.",
    "",
    "## Saved workflows",
    "- Call the `workflow` tool with no `name`/`script`/`path` to list saved workflows again at any time.",
    ...savedWorkflowLines(options),
    "",
    "## Quality bar",
    "- Cross-check important findings with independent agents (for example one agent per file, then verifier agents, or adversarial reviewers). Do not report a single agent's claim as fact when verification is cheap.",
    "- After changing code, verify with a fresh agent or workflow stage that runs the relevant checks; iterate until checks pass or two rounds make no progress.",
    "- When you orchestrate, state the decomposition in one short line, then call the tool; do not just describe a plan and then do the work serially yourself.",
    "- Finish with a concise synthesis: what was done, what was verified, and what remains uncertain.",
  ];
  return lines.join("\n");
}

function setUltraStatus(ctx, on) {
  try {
    if (typeof ctx?.ui?.setStatus === "function") ctx.ui.setStatus(ULTRA_STATUS_KEY, on ? "⚡ Ultra mode" : undefined);
  } catch {
    /* UI may not support statuses in every mode */
  }
}

export function installUltra(pi, options = {}) {
  const env = options.env ?? process.env;
  const en = env.OMP_TABS_LANG !== "zh";
  const home = options.home || env?.HOME || env?.USERPROFILE || homedir();
  let current;

  const bind = (_ev, ctx) => {
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    current = ctx;
    setUltraStatus(ctx, ultraEnabled(ctx?.sessionManager));
  };
  for (const name of ["session_start", "session_switch", "session_tree", "session_branch", "session_clear"]) pi.on?.(name, bind);
  pi.on?.("session_shutdown", () => {
    setUltraStatus(current, false);
    current = undefined;
  });

  if (typeof pi.registerCommand === "function") {
    pi.registerCommand("ultra", {
      description: en
        ? "Toggle Ultra mode: proactively orchestrate with workflow and subagents (/ultra on|off|status)"
        : "开关 Ultra 模式：让模型主动用 workflow 与子代理编排（/ultra on|off|status）",
      handler: async (args, ctx) => {
        const c = ctx ?? options.getContext?.();
        if (c?.agent?.kind && c.agent.kind !== "main") return;
        if (c?.mode && c.mode !== "tui") return;
        const op = String(args ?? "").trim().toLowerCase();
        const on = ultraEnabled(c?.sessionManager);
        if (op === "status") {
          c?.ui?.notify?.(
            on
              ? en
                ? "Ultra mode is ON: substantive requests default to workflow/subagent orchestration. /ultra off to disable."
                : "Ultra 模式已开启：实质任务默认用 workflow / 子代理编排。/ultra off 关闭。"
              : en
                ? "Ultra mode is OFF. /ultra on to enable; prefix a prompt with `ultracode` for one request."
                : "Ultra 模式已关闭。/ultra on 开启；在单条提示里加 `ultracode` 可只对这一条生效。"
          );
          return;
        }
        if (op && !["on", "off", "toggle", "ultracode"].includes(op)) {
          c?.ui?.notify?.(en ? "Usage: /ultra [on|off|status]" : "用法：/ultra [on|off|status]", "warning");
          return;
        }
        const next = op === "on" || op === "ultracode" ? true : op === "off" ? false : !on;
        if (typeof pi.appendEntry === "function") pi.appendEntry(ULTRA_ENTRY, { on: next });
        setUltraStatus(c, next);
        c?.ui?.notify?.(
          next
            ? en
              ? "Ultra mode ON: the model will orchestrate substantive work with workflow and subagents. /ultra off to disable."
              : "Ultra 模式已开启：模型会对实质任务主动使用 workflow 与子代理编排。/ultra off 关闭。"
            : en
              ? "Ultra mode OFF."
              : "Ultra 模式已关闭。"
        );
      },
    });
  }

  pi.on?.("before_agent_start", (ev, ctx) => {
    if (!Array.isArray(ev?.systemPrompt)) return;
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    const c = ctx ?? options.getContext?.();
    const active = ultraEnabled(c?.sessionManager) || promptWantsUltra(ev?.prompt);
    const stripped = ev.systemPrompt.filter(
      (block) => !(typeof block === "string" && (block.includes(ULTRA_MARKER) || (active && block.includes(WORKFLOW_HINT_MARKER)))),
    );
    if (!active) {
      if (stripped.length !== ev.systemPrompt.length) return { systemPrompt: stripped };
      return;
    }
    const cwd = c?.sessionManager?.getCwd?.() || c?.cwd || options.cwd || process.cwd();
    stripped.push(ultraPrompt({ cwd, env, home }));
    if (stripped.length === ev.systemPrompt.length && stripped.every((block, i) => block === ev.systemPrompt[i])) return;
    return { systemPrompt: stripped };
  });

  return true;
}
