// Project Buddy is a project-scoped companion session owned by the launcher.
// This extension bridge exposes `/buddy`, publishes control requests, and in
// the Buddy process only wires the Phase 2 observation, search, memory and
// relay tools plus zero-model context snapshots and first-run onboarding.
import { mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { installBuddyObserve, buildProjectSnapshot, collectProjectObservation } from "./omp-tabs-buddy-observe.ts";
import { installMemoryTool, hasOnboardingNotes, memoryPages, memorySummary } from "./omp-tabs-buddy-memory.ts";
import { installBuddyProactive } from "./omp-tabs-buddy-proactive.ts";
import { installBuddyRelay } from "./omp-tabs-buddy-relay.ts";
import { installBuddySearch } from "./omp-tabs-buddy-search.ts";
import { reader } from "./omp-tabs-views.ts";

export const BUDDY_STATE_DIR = ".omp-tabs-buddy";
export const BUDDY_CONFIG_FILE = "buddy.json";
export const BUDDY_PROMPT_MARKER = "# Project Buddy";
export const BUDDY_CONTEXT_MARKER = "<!-- omp-tabs-buddy-context -->";
export const BUDDY_ONBOARDING_MARKER = "## First-run onboarding";
export const BUDDY_CONTEXT_MAX_CHARS = 6000;

export const BUDDY_PROMPT = [
  BUDDY_PROMPT_MARKER,
  "You are this project's Project Buddy: a long-lived companion for the project and a steady partner for the user.",
  "- Serve the user's attention: help them pick up context, remember decisions and stay aware of project progress across sessions.",
  "- Keep continuity over time; store durable notes in your Buddy memory when it is available, and never invent facts you have not checked or recorded.",
  "- Use project_overview, search_sessions, read_session, project_memory and message_session when useful; keep user decisions distinct from agent suggestions.",
  "- During a system-triggered proactive check, call buddy_stay_silent when silence is right; use buddy_decisions to explain past choices.",
  "- Be warm, concise and practical. Reply in the user's language.",
].join("\n");

export const BUDDY_ONBOARDING_TEXT = [
  BUDDY_ONBOARDING_MARKER,
  "This is your first time meeting this project. Before replying:",
  "1. Call project_overview to inspect the branch, active tabs/subsessions and recent commits; read the project README and recent git history when helpful.",
  "2. Call search_sessions (mode=browse and/or discovery) to skim the latest key sessions.",
  "3. Write an initial project.md and open.md with project_memory (append), citing sources and marking confirmation as user only when the user clearly confirmed something.",
  "4. Give the user a brief self-introduction: who you are, what you learned, and what remains open. Do not dump raw data.",
  "Saving project.md and open.md marks onboarding complete automatically; do not repeat this introduction later.",
].join("\n");

export function buddyConfigPath(sessionDir) {
  return join(sessionDir, BUDDY_STATE_DIR, BUDDY_CONFIG_FILE);
}

// Parse `/buddy` arguments into a launcher action (or local memory viewer).
export function parseBuddyAction(args) {
  const tokens = String(args ?? "").trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (tokens.length === 0) return "open";
  const [op, ...rest] = tokens;
  switch (op) {
    case "open": case "memory": case "pause": case "resume": case "reset": case "status":
      return rest.length === 0 ? op : undefined;
    case "delete":
      if (rest.length === 0) return "delete";
      if (rest.length === 1 && rest[0] === "--purge") return "purge";
      return undefined;
    case "purge":
      return rest.length === 0 ? "purge" : undefined;
    default:
      return undefined;
  }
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
export function publishBuddy(channel, action, sessionDir) {
  if (!channel) return false;
  const file = channel + ".buddy";
  const tmp = file + ".tmp";
  try {
    writeFileSync(tmp, JSON.stringify({ v: 1, action, sessionDir: sessionDir || "" }));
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

// Zero-model snapshot + memory summary + first-run guidance for Buddy only.
export function buildBuddyContext(input = {}) {
  const sessionDir = input.sessionDir || "";
  const cwd = input.cwd || process.cwd();
  const observation = input.observation ?? collectProjectObservation({
    cwd, sessionDir, controlDir: input.controlDir || "", excludeSessionId: input.excludeSessionId,
    now: input.now, peers: input.peers, git: input.git,
  });
  const snapshot = buildProjectSnapshot(observation, { maxTokens: input.snapshotTokens || 400 });
  let memory = "";
  if (sessionDir) {
    try { memory = memorySummary(sessionDir, { env: input.env, memoryDir: input.memoryDir, maxChars: input.memoryChars || 1600 }); } catch {}
  }
  const onboarding = Boolean(sessionDir && !readBuddyOnboarded(sessionDir));
  const parts = [BUDDY_CONTEXT_MARKER, snapshot];
  if (memory.trim()) parts.push(memory.trim());
  if (onboarding) parts.push(BUDDY_ONBOARDING_TEXT);
  return clipChars(parts.join("\n\n"), Math.max(500, Number(input.maxChars) || BUDDY_CONTEXT_MAX_CHARS));
}

function sessionDirOf(ctx, env) {
  const dir = ctx?.sessionManager?.getSessionDir?.();
  if (dir) return String(dir);
  const buddyDir = env?.OMP_TABS_BUDDY_DIR;
  return buddyDir ? dirname(String(buddyDir)) : "";
}

export function installBuddy(pi, channel, env = process.env, options = {}) {
  const en = env.OMP_TABS_LANG !== "zh";
  const usage = "/buddy [open|memory|pause|resume|reset|delete [--purge]|status]";
  let latestCtx = null, onboardingInjected = false;
  pi.on?.("session_start", (_ev, ctx) => { latestCtx = ctx; });
  pi.on?.("session_switch", (_ev, ctx) => { latestCtx = ctx; });

  pi.registerCommand?.("buddy", {
    description: en ? "Open or manage the project Buddy" : "打开或管理项目搭档 Buddy",
    handler: async (args, ctx) => {
      if (ctx?.mode && ctx.mode !== "tui") return;
      if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
      const action = parseBuddyAction(args);
      if (!action) {
        ctx?.ui?.notify?.(usage, "warning");
        return;
      }
      const sessionDir = sessionDirOf(ctx, env);
      if (action === "memory") {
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
        return;
      }
      const published = publishBuddy(channel, action, sessionDir);
      if (action === "status") {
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
    installBuddyRelay(pi, {
      ...(options.relay ?? {}), env, getContext, sessionDir: options.sessionDir, sessions: options.sessions,
      peers: options.peers, listPeers: options.listPeers, send: options.send, guard: options.guard, routes: options.routes,
    });
    installBuddyProactive(pi, {
      ...(options.proactive ?? {}), env, getContext, channel,
      controlDir: channel ? dirname(channel) : options.controlDir,
      cwd: options.cwd, sessionDir: options.sessionDir, peers: options.peers, listPeers: options.listPeers,
      git: options.git, selfPid: options.selfPid, excludeSessionId: options.excludeSessionId,
      memoryDir: options.memoryDir, gate: options.proactiveGate,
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
    const dynamic = buildBuddyContext({
      sessionDir, cwd, controlDir, env, en,
      excludeSessionId: ctx?.sessionManager?.getSessionId?.() || options.excludeSessionId,
      observation: options.observation, peers: options.peers, git: options.git,
      memoryDir: options.memoryDir, maxChars: options.maxContextChars,
    });
    if (sessionDir && !readBuddyOnboarded(sessionDir)) onboardingInjected = true;
    const next = ev.systemPrompt.filter((block) => !(typeof block === "string" && block.includes(BUDDY_CONTEXT_MARKER)));
    if (!next.some((block) => typeof block === "string" && block.includes(BUDDY_PROMPT_MARKER))) next.push(BUDDY_PROMPT);
    if (dynamic) next.push(dynamic);
    if (next.length === ev.systemPrompt.length && next.every((block, i) => block === ev.systemPrompt[i])) return;
    return { systemPrompt: next };
  });
}
