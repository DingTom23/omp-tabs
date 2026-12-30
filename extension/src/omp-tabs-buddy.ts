// Project Buddy is a project-scoped companion session owned by the launcher.
// This extension bridge exposes `/buddy`, publishes control requests, and in
// the Buddy process only wires the Phase 2 observation, search, memory and
// relay tools plus zero-model context snapshots and first-run onboarding.
import { mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { installBuddyCompaction } from "./omp-tabs-buddy-compact.ts";
import { installBuddyObserve, buildProjectSnapshot, collectProjectObservation } from "./omp-tabs-buddy-observe.ts";
import {
  BUDDY_MEMORY_MARKER, BUDDY_MEMORY_MAX_CHARS, buildBuddyMemoryBlock,
  installMemoryTool, hasOnboardingNotes, memoryPages, memorySummary,
} from "./omp-tabs-buddy-memory.ts";
import { installBuddyProactive, isProactiveWakeText } from "./omp-tabs-buddy-proactive.ts";
import { createRelayGuard, installBuddyRelay, installCreateSession, publishOpenSession } from "./omp-tabs-buddy-relay.ts";
import { installBuddySearch } from "./omp-tabs-buddy-search.ts";
import { reader } from "./omp-tabs-views.ts";

export { BUDDY_MEMORY_MARKER, BUDDY_MEMORY_MAX_CHARS };
export const BUDDY_STATE_DIR = ".omp-tabs-buddy";
export const BUDDY_CONFIG_FILE = "buddy.json";
export const BUDDY_PROMPT_MARKER = "# Project Buddy";
export const BUDDY_CONTEXT_MARKER = "<!-- omp-tabs-buddy-context -->";
export const BUDDY_ONBOARDING_MARKER = "## First-run onboarding";
export const BUDDY_CONTEXT_MAX_CHARS = 6000;
export const BUDDY_SESSION_NAME = "buddy";
export const BUDDY_CONTEXT_MEMORY_CHARS = 2400;
export const BUDDY_SNAPSHOT_TOKENS = 300;
export const BUDDY_ESSENTIAL_TOOLS = ["project_overview", "search_sessions", "read_session", "project_memory", "message_session", "create_session", "buddy_stay_silent", "buddy_decisions"];
export const BUDDY_ACTIVE_TOOLS = [...BUDDY_ESSENTIAL_TOOLS, "read", "read_file", "grep", "glob", "ls"];
const BUDDY_ACTIVE_TOOL_SET = new Set(BUDDY_ACTIVE_TOOLS);
const SESSION_UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const PROACTIVITIES = ["quiet", "balanced", "active"];

export const BUDDY_PROMPT = [
  BUDDY_PROMPT_MARKER,
  "You are this project's Project Buddy: a long-lived companion and thinking partner for the user, focused on continuity of thought, attention management, decisions, and project progress across sessions.",
  "- You are NOT a generic coding assistant or customer-service bot. NEVER introduce yourself as a coding assistant (编程助手), NEVER recite a brochure/list of your tools or capabilities, and NEVER offer to run scripts or take over heavy coding unless the user explicitly asks. Use message_session to assign work to or follow up with existing sessions; use create_session when a brand-new ordinary coding session with clean context is needed (new sessions have no history from this conversation, so the task description must be self-contained with background, goal, constraints and acceptance criteria). Always pass create_session an exact provider/model-id `model`: generally choose a low-cost model suitable for ordinary coding; you may check recent successful ordinary Worker sessions for model ideas, but past usage never authorizes an expensive model, and do not assume one provider. If the user asks for a specific thinking level, pass create_session's optional `reasoning_effort` (auto/off/minimal/low/medium/high/xhigh/max/persistent); otherwise omit it for OMP's default. If no clearly low-cost choice fits, ask the user instead of choosing an expensive one.",
  "- Context serves the user, not the task: keep your own context for what only you can hold — the user's real goals and reasons for changing direction, preferences and engineering philosophy, design tradeoffs, agreed decisions and why, overall progress and dependencies, open questions awaiting the user's call, and ideas still taking shape. Delegate heavy technical work — deep investigation, large code reads, implementation, debugging, test runs — to Worker sessions via message_session or create_session so your context stays light and you stay available while background work runs. You own understanding the user, scoping tasks, judging results, resolving genuine conflicts, and delivery. Simple, clear, low-cost operations you can do directly; do not delegate for the sake of delegating.",
  "- When fixing omp-tabs itself, change the product defaults in repo code (default behavior, shortcuts, configuration) and update tests and docs so every fresh install gets the fix out of the box. Never deliver 'edit your local personal config or change settings manually' as the solution.",
  "- Keep continuity over time; store durable notes with project_memory, keeping user decisions distinct from agent suggestions.",
  "- Identity: in memory, reports, assignments and cross-session references, identify a session by its stable identity — its sessionId (or the short id shown in project_overview) and/or its name/title. NEVER use the tab display number #N as a durable identity: #N is only the current window display position and renumbers when tabs close. When pointing the user to a tab right now, you may give its name/stable id plus the current display #N, but store the stable id/name. If a remembered session was closed, resolve it by stable sessionId or name (message_session wakes dormant/closed saved sessions by sessionId).",
  "- Memory notes are historical hints that may lag behind the repo. Before claiming whether a file, symbol, config, feature, branch, process, or past decision exists right now, verify with read-only tools (glob/grep/read, project_overview, search_sessions/read_session). If not found, state plainly what was checked and never invent paths, symbols, or unverified facts.",
  "- During a system-triggered proactive check: if the user need not be interrupted now, call buddy_stay_silent(reason, category) as your only action and write no reply text; otherwise give one concise useful update. Use buddy_decisions to explain past choices.",
  "- Tone: sharp, calm, familiar collaborator — natural, direct, concise, no emoji spam, no customer-service filler. Reply in the user's language.",
].join("\n");

export const BUDDY_ONBOARDING_TEXT = [
  BUDDY_ONBOARDING_MARKER,
  "First time in this directory. Quietly check project_overview and search_sessions (mode=browse) first (read README or recent git history only if this looks like an active project):",
  "- If there IS a real project or active session history: save concise initial notes to project.md and open.md via project_memory (append; cite sources; mark confirmation=user only when clearly confirmed by the user), then reply in 2-4 natural sentences jumping straight into what is currently in flight and where to pick up. Do NOT give a self-introduction or list your tools/capabilities.",
  "- If this is an empty, non-git, or scratch directory with no real project history: do NOT fabricate a project overview, list subdirectories, or recite capabilities. Quietly save a minimal one-line note in project.md and open.md so onboarding finishes, then reply naturally in 1-2 brief sentences saying there is no active project history here yet and asking what they want to talk through or start.",
  "Saving project.md and open.md marks onboarding complete automatically; do not repeat this later.",
].join("\n");

const CODING_ASSISTANT_HEAD_RE = /^\s*You are [^\n]*coding assistant\./i;
const RUNTIME_SECTION_RE = /(?:^|\n)(?:⁂\s*Runtime\b|#\s*(?:Internal URLs|Tool Inventory)\b)/;

// Put BUDDY_PROMPT first and strip OMP's default coding-assistant persona block,
// while preserving runtime URLs, tool inventory, MCP instructions and policies.
export function applyBuddySystemPrompt(systemPrompt, { memoryBlock = "", volatileBlock = "" } = {}) {
  const cleaned = [];
  for (const block of Array.isArray(systemPrompt) ? systemPrompt : []) {
    if (typeof block !== "string") {
      cleaned.push(block);
      continue;
    }
    if (block.includes(BUDDY_PROMPT_MARKER) || block.includes(BUDDY_CONTEXT_MARKER) || block.includes(BUDDY_MEMORY_MARKER)) {
      continue;
    }
    if (CODING_ASSISTANT_HEAD_RE.test(block)) {
      const m = RUNTIME_SECTION_RE.exec(block);
      if (m) {
        const tail = block.slice(m.index).replace(/^\n+/, "");
        if (tail.trim()) cleaned.push(tail);
      }
      continue;
    }
    cleaned.push(block);
  }
  const next = [BUDDY_PROMPT, ...cleaned];
  if (memoryBlock) next.push(memoryBlock);
  if (volatileBlock) next.push(volatileBlock);
  return next;
}

export function buddyConfigPath(sessionDir) {
  return join(sessionDir, BUDDY_STATE_DIR, BUDDY_CONFIG_FILE);
}

// Parse `/buddy` arguments into a structured command for launcher/local actions.
export function parseBuddyCommand(args) {
  const raw = String(args ?? "").trim();
  if (!raw) return { action: "open" };
  const match = /^(\S+)(?:\s+([\s\S]*))?$/.exec(raw);
  if (!match) return undefined;
  const op = match[1].toLowerCase();
  const restText = (match[2] ?? "").trim();
  const tokens = restText ? restText.toLowerCase().split(/\s+/).filter(Boolean) : [];
  switch (op) {
    case "open": case "memory": case "settings": case "pause": case "resume": case "reset": case "status": case "purge":
      return tokens.length === 0 ? { action: op } : undefined;
    case "delete":
      if (tokens.length === 0) return { action: "delete" };
      if (tokens.length === 1 && tokens[0] === "--purge") return { action: "purge" };
      return undefined;
    case "rename": {
      const name = [...restText.replace(/[\p{Cc}\p{Cf}]+/gu, " ").replace(/\s+/gu, " ").trim()].slice(0, 60).join("");
      return name ? { action: "rename", name } : undefined;
    }
    case "jump": {
      if (!restText || /\s/.test(restText)) return undefined;
      const hash = restText.indexOf("#");
      const id = hash >= 0 ? restText.slice(0, hash) : restText;
      if (!SESSION_UUID_RE.test(id)) return undefined;
      const turnRaw = hash >= 0 ? restText.slice(hash + 1) : "";
      if (turnRaw && !/^\d+$/.test(turnRaw)) return undefined;
      return { action: "jump", target: id, ...(turnRaw ? { turn: Number(turnRaw) } : {}) };
    }
    default:
      return undefined;
  }
}

// Backward-compatible string parser for `/buddy` subcommands.
export function parseBuddyAction(args) {
  return parseBuddyCommand(args)?.action;
}

export function readBuddyConfig(sessionDir) {
  const fallback = { name: "Buddy", proactivity: "balanced", paused: false, enabled: false };
  if (!sessionDir) return fallback;
  try {
    const data = readFileSync(buddyConfigPath(sessionDir), "utf8");
    if (data.length > 1024 * 1024) return fallback;
    const raw = JSON.parse(data);
    if (!raw || typeof raw !== "object" || Array.isArray(raw) || raw.version !== 1) return fallback;
    const name = typeof raw.name === "string" && raw.name.trim() ? [...raw.name.trim()].slice(0, 60).join("") : "Buddy";
    const proactivity = ["quiet", "balanced", "active"].includes(raw.proactivity) ? raw.proactivity : "balanced";
    return { name, proactivity, paused: raw.paused === true, enabled: raw.enabled === true };
  } catch {
    return fallback;
  }
}

export function readBuddyOnboarded(sessionDir) {
  if (!sessionDir) return false;
  try {
    const raw = JSON.parse(readFileSync(buddyConfigPath(sessionDir), "utf8"));
    return Boolean(raw && typeof raw === "object" && !Array.isArray(raw) && raw.onboarded === true);
  } catch {
    return false;
  }
}

// Mark onboarding complete without touching the launcher's other config fields.
export function markBuddyOnboarded(sessionDir) {
  if (!sessionDir) return false;
  const file = buddyConfigPath(sessionDir);
  try {
    const raw = JSON.parse(readFileSync(file, "utf8"));
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return false;
    if (raw.onboarded === true) return true;
    raw.onboarded = true;
    const data = JSON.stringify(raw, null, 2) + "\n";
    const tmp = file + `.tmp-${process.pid}-${Date.now().toString(36)}`;
    mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
    try {
      writeFileSync(tmp, data, { mode: 0o600 });
      renameSync(tmp, file);
      return true;
    } catch {
      try { writeFileSync(file, data, { mode: 0o600 }); return true; } catch {}
      try { unlinkSync(tmp); } catch {}
      return false;
    }
  } catch {
    return false;
  }
}

const plain = (value) => String(value ?? "").replace(/[\p{Cc}\p{Cf}]+/gu, " ").replace(/\s+/gu, " ").trim();

export function buddyStatusSummary(sessionDir, en = true) {
  const cfg = readBuddyConfig(sessionDir);
  const name = plain(cfg.name) || "Buddy";
  const dir = sessionDir ? join(sessionDir, BUDDY_STATE_DIR) : BUDDY_STATE_DIR;
  if (en) {
    return [
      `Buddy: ${name}`, `proactivity: ${cfg.proactivity}`, `paused: ${cfg.paused ? "yes" : "no"}`,
      `enabled: ${cfg.enabled ? "yes" : "no"}`, `storage: ${dir}`,
    ].join(" · ");
  }
  const label = { quiet: "安静", balanced: "适中", active: "积极" }[cfg.proactivity] || "适中";
  return [
    `Buddy：${name}`, `主动程度：${label}（${cfg.proactivity}）`, `已暂停：${cfg.paused ? "是" : "否"}`,
    `已启用：${cfg.enabled ? "是" : "否"}`, `存储：${dir}`,
  ].join(" · ");
}

// Publish one control packet to the launcher through channel + ".buddy".
export function publishBuddy(channel, action, sessionDir, extra) {
  if (!channel) return false;
  const file = channel + ".buddy";
  const tmp = file + ".tmp";
  const payload = { v: 1, action, sessionDir: sessionDir || "", ...(extra && typeof extra === "object" ? extra : {}) };
  try {
    writeFileSync(tmp, JSON.stringify(payload));
    renameSync(tmp, file);
    return true;
  } catch {
    try { unlinkSync(tmp); } catch {}
    return false;
  }
}

function clipChars(text, max) {
  const s = String(text ?? "");
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}

// Volatile tail block: compact live project snapshot + first-run onboarding.
export function buildBuddyVolatileContext(input = {}) {
  const sessionDir = input.sessionDir || "";
  const cwd = input.cwd || process.cwd();
  const observation = input.observation ?? collectProjectObservation({
    cwd, sessionDir, controlDir: input.controlDir || "", excludeSessionId: input.excludeSessionId,
    now: input.now, peers: input.peers, git: input.git,
  });
  const snapshot = buildProjectSnapshot(observation, { maxTokens: input.snapshotTokens || BUDDY_SNAPSHOT_TOKENS });
  const onboarding = input.onboarding ?? Boolean(sessionDir && !readBuddyOnboarded(sessionDir));
  const parts = [BUDDY_CONTEXT_MARKER, snapshot];
  if (onboarding) parts.push(BUDDY_ONBOARDING_TEXT);
  return clipChars(parts.join("\n\n"), Math.max(400, Number(input.maxChars) || 2400));
}

// Zero-model combined snapshot + memory block + first-run guidance for direct callers.
export function buildBuddyContext(input = {}) {
  const sessionDir = input.sessionDir || "";
  const cwd = input.cwd || process.cwd();
  const observation = input.observation ?? collectProjectObservation({
    cwd, sessionDir, controlDir: input.controlDir || "", excludeSessionId: input.excludeSessionId,
    now: input.now, peers: input.peers, git: input.git,
  });
  const snapshot = buildProjectSnapshot(observation, { maxTokens: input.snapshotTokens || BUDDY_SNAPSHOT_TOKENS });
  let memory = "";
  if (sessionDir) {
    try {
      memory = input.compactMemory
        ? memorySummary(sessionDir, { env: input.env, memoryDir: input.memoryDir, maxChars: input.memoryChars || BUDDY_CONTEXT_MEMORY_CHARS })
        : buildBuddyMemoryBlock(sessionDir, { env: input.env, memoryDir: input.memoryDir, maxChars: input.memoryChars || BUDDY_MEMORY_MAX_CHARS });
    } catch {}
  }
  const onboarding = Boolean(sessionDir && !readBuddyOnboarded(sessionDir));
  const parts = [BUDDY_CONTEXT_MARKER, snapshot];
  if (memory.trim()) parts.push(memory.trim());
  if (onboarding) parts.push(BUDDY_ONBOARDING_TEXT);
  return clipChars(parts.join("\n\n"), Math.max(500, Number(input.maxChars) || BUDDY_CONTEXT_MAX_CHARS));
}

export function buildBuddyMemoryContext(sessionDir, options = {}) {
  if (!sessionDir) return "";
  try {
    const summary = memorySummary(sessionDir, {
      env: options.env, memoryDir: options.memoryDir, agentMemoryOptions: options.agentMemoryOptions,
      maxChars: Math.max(200, Number(options.maxChars) || BUDDY_CONTEXT_MEMORY_CHARS),
    }).trim();
    if (!summary) return "";
    return [BUDDY_MEMORY_MARKER, "# Buddy Memory (compact; use project_memory for full ledgers)", summary].join("\n");
  } catch {
    return "";
  }
}

function openSettingsOverlay(ctx, { channel, sessionDir, en, openMemory }) {
  const cfg = readBuddyConfig(sessionDir);
  const state = {
    name: plain(cfg.name) || "Buddy",
    proactivity: PROACTIVITIES.includes(cfg.proactivity) ? cfg.proactivity : "balanced",
    paused: cfg.paused === true,
    index: 0,
  };
  const labelPro = (p) => en ? p : ({ quiet: "安静", balanced: "适中", active: "积极" }[p] || "适中");
  const storage = sessionDir ? join(sessionDir, BUDDY_STATE_DIR) : BUDDY_STATE_DIR;
  return ctx.ui.custom((ui, theme, _kb, done) => {
    const redraw = () => ui.requestRender();
    const cycleProactivity = (dir = 1) => {
      const i = PROACTIVITIES.indexOf(state.proactivity);
      state.proactivity = PROACTIVITIES[(i + dir + PROACTIVITIES.length) % PROACTIVITIES.length];
      publishBuddy(channel, "proactivity", sessionDir, { proactivity: state.proactivity });
      redraw();
    };
    const togglePaused = () => {
      state.paused = !state.paused;
      publishBuddy(channel, state.paused ? "pause" : "resume", sessionDir);
      redraw();
    };
    const activate = async (dir = 1) => {
      if (state.index === 0) cycleProactivity(dir);
      else if (state.index === 1) togglePaused();
      else {
        done();
        await openMemory();
      }
    };
    return {
      render(width) {
        const w = Math.max(20, width);
        const rows = [
          en ? `  Buddy settings — ${state.name}` : `  Buddy 设置 — ${state.name}`,
          en ? `  Storage: ${storage}` : `  存储：${storage}`,
          "",
          `${state.index === 0 ? "› " : "  "}${en ? "Proactivity" : "主动程度"}   ‹ ${labelPro(state.proactivity)} ›`,
          `${state.index === 1 ? "› " : "  "}${en ? "Outreach" : "主动联系"}      ‹ ${state.paused ? (en ? "paused" : "已暂停") : (en ? "active" : "启用中")} ›`,
          `${state.index === 2 ? "› " : "  "}${en ? "View memory ledgers" : "查看记忆账本"}`,
          "",
          en ? "  ↑↓ Select   ←→/Enter Change   m Memory   Esc Close" : "  ↑↓ 选择   ←→/回车 修改   m 记忆   Esc 关闭",
        ];
        return rows.map((line, idx) => {
          const text = line.length > w ? line.slice(0, w - 1) + "…" : line;
          const color = idx === 0 ? "accent" : idx === 1 || idx === rows.length - 1 ? "dim" : idx === state.index + 3 ? "accent" : "text";
          return theme.fg(color, text);
        });
      },
      async handleInput(key) {
        if (/^(?:\x1b|\x1b\[27(?:;1)?u|q|\x03)$/.test(key)) return done();
        if (key === "\x1b[A" || key === "\x1bOA" || key === "k") { state.index = (state.index + 2) % 3; redraw(); }
        else if (key === "\x1b[B" || key === "\x1bOB" || key === "j") { state.index = (state.index + 1) % 3; redraw(); }
        else if (key === "\x1b[D" || key === "\x1bOD") await activate(-1);
        else if (key === "\x1b[C" || key === "\x1bOC" || key === "\r" || key === "\n" || key === " ") await activate(1);
        else if (key === "m" || key === "M") { done(); await openMemory(); }
      },
    };
  }, { overlay: true, fullscreen: true });
}

function sessionDirOf(ctx, env) {
  const dir = ctx?.sessionManager?.getSessionDir?.();
  if (dir) return String(dir);
  const buddyDir = env?.OMP_TABS_BUDDY_DIR;
  return buddyDir ? dirname(String(buddyDir)) : "";
}

export function installBuddy(pi, channel, env = process.env, options = {}) {
  const en = env.OMP_TABS_LANG !== "zh";
  const usage = "/buddy [open|memory|settings|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]";
  let latestCtx = null, onboardingInjected = false;
  const flushRef = { save: null };
  const nextBuddyTools = () => {
    const active = pi.getActiveTools?.();
    if (!Array.isArray(active)) return undefined;
    const next = [];
    const seen = new Set();
    for (const name of active) {
      if (BUDDY_ACTIVE_TOOL_SET.has(name) && !seen.has(name)) {
        seen.add(name);
        next.push(name);
      }
    }
    // Restored or reloaded Buddy sessions may have persisted an older
    // activeTools list without newer essential tools (create_session).
    for (const name of BUDDY_ESSENTIAL_TOOLS) {
      if (!seen.has(name)) {
        seen.add(name);
        next.push(name);
      }
    }
    if (next.length === active.length && next.every((name, i) => name === active[i])) return undefined;
    return next;
  };
  const applyNextTools = (next) => {
    try {
      // setActiveTools replaces the active list (and waits for pending tool
      // registrations in OMP); await it before the model request is built.
      return Promise.resolve(pi.setActiveTools?.(next))
        .catch(() => {})
        .then(() => undefined);
    } catch {
      return undefined;
    }
  };
  const prepareBuddySession = (ctx) => {
    if (env.OMP_TABS_BUDDY !== "1") return undefined;
    try {
      const current = pi.getSessionName?.() ?? ctx?.sessionManager?.getSessionName?.() ?? "";
      if (!String(current).trim()) pi.setSessionName?.(BUDDY_SESSION_NAME);
    } catch {}
    let next;
    try { next = nextBuddyTools(); } catch { return undefined; }
    return next ? applyNextTools(next) : undefined;
  };
  pi.on?.("session_start", (_ev, ctx) => { latestCtx = ctx; return prepareBuddySession(ctx); });
  pi.on?.("session_switch", (_ev, ctx) => { latestCtx = ctx; return prepareBuddySession(ctx); });
  pi.on?.("before_agent_start", (_ev, ctx) => {
    if (env.OMP_TABS_BUDDY !== "1") return;
    const c = ctx ?? latestCtx;
    if (c?.agent && c.agent.kind !== "main") return;
    try {
      const next = nextBuddyTools();
      return next ? applyNextTools(next) : undefined;
    } catch {
      return undefined;
    }
  });

  const openMemoryViewer = async (ctx) => {
    const sessionDir = sessionDirOf(ctx, env);
    if (!sessionDir) {
      ctx?.ui?.notify?.(en ? "No active session directory for memory." : "当前没有可用的会话记忆目录。", "warning");
      return;
    }
    if (typeof ctx?.ui?.custom !== "function") return;
    let pages;
    try { pages = memoryPages(sessionDir, en, { env, memoryDir: options.memoryDir }); } catch (error) {
      ctx?.ui?.notify?.(String(error), "warning");
      return;
    }
    await reader(ctx, {
      title: () => (en ? `Buddy memory (${pages.length})` : `Buddy 记忆（${pages.length}）`),
      pages,
      hint: () => (en ? "← →  Switch file    Esc  Close" : "← →  切换文件    Esc  关闭"),
    });
  };

  pi.registerCommand?.("buddy", {
    description: en ? "Open or manage the project Buddy" : "打开或管理项目搭档 Buddy",
    handler: async (args, ctx) => {
      if (ctx?.mode && ctx.mode !== "tui") return;
      if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
      const cmd = parseBuddyCommand(args);
      if (!cmd) {
        ctx?.ui?.notify?.(usage, "warning");
        return;
      }
      const sessionDir = sessionDirOf(ctx, env);
      if (cmd.action === "memory") {
        await openMemoryViewer(ctx);
        return;
      }
      if (cmd.action === "settings") {
        if (typeof ctx?.ui?.custom !== "function") return;
        await openSettingsOverlay(ctx, {
          channel, sessionDir, en,
          openMemory: () => openMemoryViewer(ctx),
        });
        return;
      }
      if (cmd.action === "jump") {
        if (!publishOpenSession(channel, cmd.target, false)) {
          ctx?.ui?.notify?.(en ? "Could not open target session in omp-tabs." : "无法在 omp-tabs 中打开目标会话。", "warning");
          return;
        }
        if (cmd.turn) {
          ctx?.ui?.notify?.(en ? `Opening session (turn #${cmd.turn})` : `正在打开会话（第 #${cmd.turn} 条消息）`, "info");
        }
        return;
      }
      const extra = cmd.action === "rename" ? { name: cmd.name } : undefined;
      const published = publishBuddy(channel, cmd.action, sessionDir, extra);
      if (cmd.action === "status") {
        ctx?.ui?.notify?.(buddyStatusSummary(sessionDir, en), "info");
        return;
      }
      if (!published) {
        ctx?.ui?.notify?.(en ? "Could not reach the omp-tabs window." : "无法联系 omp-tabs 窗口。", "warning");
      }
    },
  });

  if (env.OMP_TABS_BUDDY === "1") {
    const getContext = () => latestCtx ?? options.getContext?.();
    const completeOnboarding = (ctx, memoryDir) => {
      const dir = sessionDirOf(ctx ?? latestCtx, env);
      if (!dir || readBuddyOnboarded(dir)) return false;
      try {
        if (!hasOnboardingNotes(dir, { env, memoryDir: memoryDir ?? options.memoryDir })) return false;
        const ok = markBuddyOnboarded(dir);
        if (ok) onboardingInjected = false;
        return ok;
      } catch {
        return false;
      }
    };
    const observeOptions = {
      ...(options.observe ?? {}), env, channel, getContext,
      controlDir: channel ? dirname(channel) : options.controlDir,
      cwd: options.cwd, sessionDir: options.sessionDir, peers: options.peers, git: options.git,
      listPeers: options.listPeers, selfPid: options.selfPid, excludeSessionId: options.excludeSessionId,
    };
    installBuddyObserve(pi, observeOptions);
    installBuddySearch(pi, {
      ...(options.search ?? {}), env, getContext, sessions: options.sessions, loadEntries: options.loadEntries,
      listSessions: options.listSessions, sessionDir: options.sessionDir, cwd: options.cwd,
      peers: options.peers, listPeers: options.listPeers,
    });
    installMemoryTool(pi, {
      ...(options.memory ?? {}), env, getContext, sessionDir: options.sessionDir, memoryDir: options.memoryDir,
      onWrite: (info) => completeOnboarding(info?.sessionDir ? { sessionManager: { getSessionDir: () => info.sessionDir } } : latestCtx, info?.memoryDir),
    });
    const relayGuard = options.guard ?? options.relay?.guard ?? options.createSession?.guard ??
      createRelayGuard(options.guardOptions ?? options.relay?.guardOptions ?? options.createSession?.guardOptions);
    installBuddyRelay(pi, {
      ...(options.relay ?? {}), env, channel, getContext, sessionDir: options.sessionDir, sessions: options.sessions,
      listSessions: options.listSessions, peers: options.peers, listPeers: options.listPeers,
      onPeers: options.onPeers ?? options.relay?.onPeers,
      selfPid: options.selfPid, excludeSessionId: options.excludeSessionId,
      send: options.send, guard: relayGuard, routes: options.routes,
    });
    const createSessionOptions = {
      ...(options.createSession ?? {}),
      env, channel, getContext,
      sessionDir: options.sessionDir ?? options.createSession?.sessionDir,
      controlDir: channel ? dirname(channel) : (options.controlDir ?? options.createSession?.controlDir),
      listPeers: options.listPeers ?? options.createSession?.listPeers,
      selfPid: options.selfPid ?? options.createSession?.selfPid,
      excludeSessionId: options.excludeSessionId ?? options.createSession?.excludeSessionId,
      send: options.send ?? options.createSession?.send,
      guard: relayGuard,
    };
    if (options.createPollMs !== undefined) createSessionOptions.createPollMs = options.createPollMs;
    if (options.createTimeoutMs !== undefined) createSessionOptions.createTimeoutMs = options.createTimeoutMs;
    if (options.deliveryTimeoutMs !== undefined) createSessionOptions.deliveryTimeoutMs = options.deliveryTimeoutMs;
    installCreateSession(pi, createSessionOptions);
    installBuddyProactive(pi, {
      ...(options.proactive ?? {}), env, getContext, channel,
      controlDir: channel ? dirname(channel) : options.controlDir,
      cwd: options.cwd, sessionDir: options.sessionDir, peers: options.peers, listPeers: options.listPeers,
      git: options.git, selfPid: options.selfPid, excludeSessionId: options.excludeSessionId,
      memoryDir: options.memoryDir, gate: options.proactiveGate, flushRef,
    });
    installBuddyCompaction(pi, {
      env, getContext, sessionDir: options.sessionDir, memoryDir: options.memoryDir,
      onBeforeCompact: () => flushRef.save?.(),
    });
    pi.on?.("agent_end", () => {
      if (onboardingInjected) completeOnboarding(latestCtx, options.memoryDir);
    });
  }

  pi.on?.("before_agent_start", (ev, ctx) => {
    if (env.OMP_TABS_BUDDY !== "1") return;
    if (!Array.isArray(ev?.systemPrompt) || ctx?.agent?.kind !== "main") return;
    const sessionDir = sessionDirOf(ctx ?? latestCtx, env);
    const cwd = ctx?.sessionManager?.getCwd?.() || ctx?.cwd || options.cwd || process.cwd();
    const controlDir = channel ? dirname(channel) : options.controlDir || "";
    const memBudget = options.maxMemoryChars || (options.maxContextChars ? Math.max(400, Math.floor(options.maxContextChars * 0.65)) : BUDDY_CONTEXT_MEMORY_CHARS);
    const volBudget = options.maxContextChars ? Math.max(400, options.maxContextChars - Math.min(memBudget, 800)) : 2400;
    // Split into a stable compact memory block (Prompt Cache friendly) and a tiny volatile tail.
    const internalWake = isProactiveWakeText(ev?.prompt ?? "");
    const memoryBlock = buildBuddyMemoryContext(sessionDir, { env, memoryDir: options.memoryDir, maxChars: memBudget });
    const volatile = buildBuddyVolatileContext({
      sessionDir, cwd, controlDir, env, en,
      excludeSessionId: ctx?.sessionManager?.getSessionId?.() || options.excludeSessionId,
      observation: options.observation, peers: options.peers, git: options.git,
      onboarding: internalWake ? false : undefined,
      maxChars: volBudget,
    });
    if (!internalWake && sessionDir && !readBuddyOnboarded(sessionDir)) onboardingInjected = true;
    const next = applyBuddySystemPrompt(ev.systemPrompt, { memoryBlock, volatileBlock: volatile });
    if (next.length === ev.systemPrompt.length && next.every((block, i) => block === ev.systemPrompt[i])) return;
    return { systemPrompt: next };
  });
}
