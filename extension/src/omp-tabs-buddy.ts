// Project Buddy is a project-scoped companion session owned by the launcher.
// This extension bridge exposes `/buddy`, publishes control requests, and in
// the Buddy process only wires the Phase 2 observation, search, memory and
// relay tools plus zero-model context snapshots and first-run onboarding.
import { existsSync, mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { installBuddyCompaction } from "./omp-tabs-buddy-compact.ts";
import { installBuddyObserve, buildProjectSnapshot, collectProjectObservation } from "./omp-tabs-buddy-observe.ts";
import {
  BUDDY_MEMORY_MARKER, BUDDY_MEMORY_MAX_CHARS, buildBuddyMemoryBlock,
  installMemoryTool, hasOnboardingNotes, memoryPages, memorySummary,
} from "./omp-tabs-buddy-memory.ts";
import { installBuddyProactive, isProactiveWakeText } from "./omp-tabs-buddy-proactive.ts";
import { createRelayGuard, installBuddyRelay, installCreateSession, publishOpenSession } from "./omp-tabs-buddy-relay.ts";
import { installBuddyTriggers } from "./omp-tabs-buddy-triggers.ts";
import { installBuddySearch } from "./omp-tabs-buddy-search.ts";
import {
  discoverProjectMcpServers,
  ompAgentDir,
  parseProjectDisabledMcps,
  projectConfigPath,
} from "./omp-tabs-mcp.ts";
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
const BUDDY_FORBIDDEN_TOOLS = new Set([
  "bash", "eval", "edit", "write", "task", "admin_run", "subsession", "workflow",
  "shell_open", "shell_send", "shell_read", "shell_query", "shell_watch", "shell_close",
]);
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
  "- Hook-back receipts from other sessions report the result of work you assigned; they are not new user requests and must not be echoed back as a new task. A fresh message_session call is a new assignment.",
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
    case "mcp": {
      const parts = restText ? restText.split(/\s+/).filter(Boolean) : [];
      if (parts.length === 0) return { action: "mcp", op: "list", names: [] };
      const sub = parts[0].toLowerCase();
      const names = parts.slice(1);
      if (sub === "list" || sub === "status") {
        return names.length === 0 ? { action: "mcp", op: "list", names: [] } : { action: "mcp", op: "help", names: [] };
      }
      if (sub === "help" || sub === "-h" || sub === "--help") {
        return { action: "mcp", op: "help", names: [] };
      }
      if (sub === "all") {
        return names.length === 0 ? { action: "mcp", op: "all", names: [] } : { action: "mcp", op: "help", names: [] };
      }
      if (sub === "none" || sub === "reset" || sub === "clear") {
        return names.length === 0 ? { action: "mcp", op: "none", names: [] } : { action: "mcp", op: "help", names: [] };
      }
      if (sub === "on" || sub === "add" || sub === "allow" || sub === "enable") {
        return { action: "mcp", op: "on", names };
      }
      if (sub === "off" || sub === "remove" || sub === "deny" || sub === "disable") {
        return { action: "mcp", op: "off", names };
      }
      if (sub === "only") {
        return { action: "mcp", op: "only", names };
      }
      return { action: "mcp", op: "unknown", rawOp: parts[0], names: [] };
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

export function normalizeBuddyMcpServers(list) {
  const seen = new Set();
  const out = [];
  for (const raw of Array.isArray(list) ? list : []) {
    if (typeof raw !== "string") continue;
    const name = raw.trim();
    if (!name || seen.has(name)) continue;
    seen.add(name);
    out.push(name);
  }
  return out.sort();
}

export function readBuddyMcpConfig(sessionDir) {
  const fallback = { mcpAll: false, mcpServers: [] };
  if (!sessionDir) return fallback;
  try {
    const data = readFileSync(buddyConfigPath(sessionDir), "utf8");
    if (data.length > 1024 * 1024) return fallback;
    const raw = JSON.parse(data);
    if (!raw || typeof raw !== "object" || Array.isArray(raw) || raw.version !== 1) return fallback;
    const mcpAll = raw.mcpAll === true;
    const mcpServers = mcpAll ? [] : normalizeBuddyMcpServers(raw.mcpServers);
    return { mcpAll, mcpServers };
  } catch {
    return fallback;
  }
}

// Persist Buddy's MCP allowlist into buddy.json atomically without disturbing
// other config fields managed by the launcher.
export function saveBuddyMcpConfig(sessionDir, { mcpAll = false, mcpServers = [] } = {}) {
  if (!sessionDir) return false;
  const file = buddyConfigPath(sessionDir);
  const nextAll = Boolean(mcpAll);
  const nextServers = nextAll ? [] : normalizeBuddyMcpServers(mcpServers);
  let raw = null;
  try {
    const parsed = JSON.parse(readFileSync(file, "utf8"));
    if (parsed && typeof parsed === "object" && !Array.isArray(parsed) && parsed.version === 1) {
      raw = parsed;
    }
  } catch {
    // Missing or unreadable file: create a minimal disabled v1 config so
    // enableBuddy preserves the MCP preference when Buddy is opened later.
  }
  if (!raw) {
    raw = {
      version: 1,
      enabled: false,
      name: "Buddy",
      proactivity: "balanced",
      paused: false,
      createdAt: Math.floor(Date.now() / 1000),
    };
  }
  if (nextAll) {
    raw.mcpAll = true;
    delete raw.mcpServers;
  } else {
    delete raw.mcpAll;
    if (nextServers.length > 0) raw.mcpServers = nextServers;
    else delete raw.mcpServers;
  }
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
}

export function isBuddyMcpServerAllowed(serverName, mcpConfig, disabledServers = []) {
  if (typeof serverName !== "string" || !serverName) return false;
  const disabledSet = disabledServers instanceof Set ? disabledServers : new Set((disabledServers ?? []).filter(Boolean));
  if (disabledSet.has(serverName)) return false;
  if (mcpConfig?.mcpAll === true) return true;
  const allowed = Array.isArray(mcpConfig?.mcpServers) ? mcpConfig.mcpServers : [];
  return allowed.includes(serverName);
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

function formatBuddyMcpLabel(mcpCfg, en = true) {
  if (mcpCfg?.mcpAll) return en ? "all" : "全部项目已启用";
  const list = Array.isArray(mcpCfg?.mcpServers) ? mcpCfg.mcpServers : [];
  if (list.length === 0) return en ? "none" : "未启用";
  if (list.length <= 2) return list.map(plain).join(", ");
  return en ? `${list.length} servers` : `${list.length} 项`;
}

export function buddyStatusSummary(sessionDir, en = true) {
  const cfg = readBuddyConfig(sessionDir);
  const mcpCfg = readBuddyMcpConfig(sessionDir);
  const name = plain(cfg.name) || "Buddy";
  const dir = sessionDir ? join(sessionDir, BUDDY_STATE_DIR) : BUDDY_STATE_DIR;
  if (en) {
    return [
      `Buddy: ${name}`, `proactivity: ${cfg.proactivity}`, `paused: ${cfg.paused ? "yes" : "no"}`,
      `enabled: ${cfg.enabled ? "yes" : "no"}`, `mcp: ${formatBuddyMcpLabel(mcpCfg, true)}`, `storage: ${dir}`,
    ].join(" · ");
  }
  const label = { quiet: "安静", balanced: "适中", active: "积极" }[cfg.proactivity] || "适中";
  return [
    `Buddy：${name}`, `主动程度：${label}（${cfg.proactivity}）`, `已暂停：${cfg.paused ? "是" : "否"}`,
    `已启用：${cfg.enabled ? "是" : "否"}`, `MCP：${formatBuddyMcpLabel(mcpCfg, false)}`, `存储：${dir}`,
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

function buddyMcpUsageText(en = true) {
  return (en ? [
    "Usage:",
    "  /buddy mcp                 Show Buddy MCP allowlist status",
    "  /buddy mcp on <name...>    Allow MCP server(s) in Buddy for this project",
    "  /buddy mcp off <name...>   Remove MCP server(s) from Buddy allowlist",
    "  /buddy mcp only <name...>  Allow only the listed MCP server(s) in Buddy",
    "  /buddy mcp all             Allow all project-enabled direct MCP servers",
    "  /buddy mcp none            Disable all MCP tools in Buddy (default)",
  ] : [
    "用法：",
    "  /buddy mcp                 查看当前项目 Buddy 的 MCP 放行状态",
    "  /buddy mcp on <name...>    允许 Buddy 在本项目中调用指定 MCP",
    "  /buddy mcp off <name...>   从 Buddy 放行名单中移除指定 MCP",
    "  /buddy mcp only <name...>  仅允许 Buddy 调用指定 MCP",
    "  /buddy mcp all             允许 Buddy 调用本项目所有已启用的直出 MCP",
    "  /buddy mcp none            恢复默认：Buddy 不加载任何 MCP 工具",
  ]).join("\n");
}

function formatBuddyMcpStatusLines(items, mcpCfg, en = true) {
  const modeLine = en
    ? `Buddy MCP: ${formatBuddyMcpLabel(mcpCfg, true)}`
    : `Buddy MCP：${formatBuddyMcpLabel(mcpCfg, false)}`;
  const byName = new Map(items.map((it) => [it.name, it]));
  for (const extra of mcpCfg?.mcpServers ?? []) {
    if (!byName.has(extra)) {
      byName.set(extra, {
        name: extra,
        source: "unknown",
        globalDisabled: false,
        projectDisabled: false,
        projectJsonDisabled: false,
        loaded: false,
      });
    }
  }
  const merged = [...byName.values()].sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()) || a.name.localeCompare(b.name));
  if (merged.length === 0) {
    return `${modeLine}\n${en ? "No MCP servers found." : "未发现 MCP 服务器。"}`;
  }
  const allowedSet = new Set(mcpCfg?.mcpServers ?? []);
  const lines = [modeLine];
  for (const item of merged) {
    const allowedInBuddy = Boolean(mcpCfg?.mcpAll) || allowedSet.has(item.name);
    const projectBlocked = item.globalDisabled || item.projectDisabled || item.projectJsonDisabled;
    const active = allowedInBuddy && !projectBlocked;
    const box = active ? "☑" : "☐";
    let status;
    if (allowedInBuddy && item.globalDisabled && !item.projectDisabled) {
      status = en ? "allowed in Buddy · disabled globally" : "Buddy 已放行 · 全局已禁用";
    } else if (allowedInBuddy && item.projectDisabled) {
      status = en ? "allowed in Buddy · disabled by /pmcp" : "Buddy 已放行 · 本项目已禁用";
    } else if (allowedInBuddy && item.projectJsonDisabled) {
      status = en ? "allowed in Buddy · disabled in mcp.json" : "Buddy 已放行 · 项目配置已禁用";
    } else if (allowedInBuddy && !item.loaded) {
      status = en ? "allowed in Buddy · reload" : "Buddy 已放行 · 需重载";
    } else if (allowedInBuddy) {
      status = en ? "allowed in Buddy" : "Buddy 已放行";
    } else if (item.globalDisabled && !item.projectDisabled) {
      status = en ? "disabled globally" : "全局已禁用";
    } else if (item.projectDisabled) {
      status = en ? "disabled in project" : "本项目已禁用";
    } else if (item.projectJsonDisabled) {
      status = en ? "disabled in mcp.json" : "项目配置已禁用";
    } else {
      status = en ? "workers only" : "仅普通标签";
    }
    lines.push(`${box} ${plain(item.name)}  (${status})`);
  }
  return lines.join("\n");
}

function openBuddyMcpOverlay(ctx, { sessionDir, cwd, env, en, loaded, onUpdate }) {
  const initial = readBuddyMcpConfig(sessionDir);
  const discovered = discoverProjectMcpServers(cwd, ompAgentDir(env), loaded);
  const byName = new Map(discovered.map((it) => [it.name, it]));
  for (const extra of initial.mcpServers) {
    if (!byName.has(extra)) {
      byName.set(extra, {
        name: extra,
        source: "unknown",
        globalDisabled: false,
        projectDisabled: false,
        projectJsonDisabled: false,
        loaded: false,
      });
    }
  }
  const items = [...byName.values()].sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()) || a.name.localeCompare(b.name));
  const state = {
    mcpAll: initial.mcpAll,
    servers: new Set(initial.mcpServers),
    index: 0,
  };
  const totalRows = 1 + items.length;
  const commit = async () => {
    const next = {
      mcpAll: state.mcpAll,
      mcpServers: state.mcpAll ? [] : normalizeBuddyMcpServers([...state.servers]),
    };
    await onUpdate(next);
  };
  return ctx.ui.custom((ui, theme, _kb, done) => {
    const redraw = () => ui.requestRender();
    const toggleCurrent = async () => {
      if (state.index === 0) {
        state.mcpAll = !state.mcpAll;
        if (state.mcpAll) state.servers.clear();
      } else {
        const item = items[state.index - 1];
        if (!item) return;
        if (state.mcpAll) {
          // Switching from "all" by unchecking one server keeps the remaining
          // project-enabled servers in an explicit allowlist.
          state.mcpAll = false;
          state.servers = new Set(
            items
              .filter((it) => it.name !== item.name && !it.globalDisabled && !it.projectDisabled && !it.projectJsonDisabled)
              .map((it) => it.name),
          );
        } else if (state.servers.has(item.name)) {
          state.servers.delete(item.name);
        } else {
          state.servers.add(item.name);
        }
      }
      await commit();
      redraw();
    };
    return {
      render(width) {
        const w = Math.max(24, width);
        const rows = [
          en ? "  Buddy MCP allowlist (direct MCP tools only; bash/eval stay blocked)" : "  Buddy MCP 放行名单（仅直出 MCP 工具；bash/eval 保持禁用）",
          "",
          `${state.index === 0 ? "› " : "  "}${state.mcpAll ? "☑" : "☐"} ${en ? "Allow all project-enabled MCP" : "允许全部本项目已启用 MCP"}`,
        ];
        if (items.length === 0) {
          rows.push(en ? "    (No MCP servers discovered)" : "    （未发现 MCP 服务器）");
        } else {
          for (let i = 0; i < items.length; i++) {
            const it = items[i];
            const selected = state.index === i + 1;
            const allowed = state.mcpAll || state.servers.has(it.name);
            const blocked = it.globalDisabled || it.projectDisabled || it.projectJsonDisabled;
            const box = allowed && !blocked ? "☑" : allowed ? "▣" : "☐";
            let note = "";
            if (it.globalDisabled && !it.projectDisabled) note = en ? " (disabled globally)" : "（全局已禁用）";
            else if (it.projectDisabled) note = en ? " (disabled by /pmcp)" : "（本项目已禁用）";
            else if (it.projectJsonDisabled) note = en ? " (disabled in mcp.json)" : "（项目配置已禁用）";
            else if (allowed && !it.loaded) note = en ? " (reload)" : "（需重载）";
            rows.push(`${selected ? "› " : "  "}${box} ${plain(it.name)}${note}`);
          }
        }
        rows.push("", en ? "  ↑↓ Select   Space/Enter Toggle   c Clear   Esc Back" : "  ↑↓ 选择   Space/回车 切换   c 清空   Esc 返回");
        return rows.map((line, idx) => {
          const text = line.length > w ? line.slice(0, w - 1) + "…" : line;
          const isSelected = idx === state.index + 2 && (state.index === 0 || items.length > 0);
          const color = idx === 0 ? "accent" : idx === rows.length - 1 ? "dim" : isSelected ? "accent" : "text";
          return theme.fg(color, text);
        });
      },
      async handleInput(key) {
        if (/^(?:\x1b|\x1b\[27(?:;1)?u|q|\x03)$/.test(key)) return done();
        if (key === "\x1b[A" || key === "\x1bOA" || key === "k") {
          state.index = (state.index + totalRows - 1) % totalRows;
          redraw();
        } else if (key === "\x1b[B" || key === "\x1bOB" || key === "j") {
          state.index = (state.index + 1) % totalRows;
          redraw();
        } else if (key === "\r" || key === "\n" || key === " " || key === "\x1b[C" || key === "\x1bOC" || key === "\x1b[D" || key === "\x1bOD") {
          await toggleCurrent();
        } else if (key === "c" || key === "C" || key === "\x7f" || key === "\b") {
          state.mcpAll = false;
          state.servers.clear();
          await commit();
          redraw();
        }
      },
    };
  }, { overlay: true, fullscreen: true });
}

function openSettingsOverlay(ctx, { channel, sessionDir, en, openMemory, openMcp }) {
  const cfg = readBuddyConfig(sessionDir);
  const mcpCfg = readBuddyMcpConfig(sessionDir);
  const state = {
    name: plain(cfg.name) || "Buddy",
    proactivity: PROACTIVITIES.includes(cfg.proactivity) ? cfg.proactivity : "balanced",
    paused: cfg.paused === true,
    mcpLabel: formatBuddyMcpLabel(mcpCfg, en),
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
      else if (state.index === 2) {
        done();
        await openMcp();
      } else {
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
          `${state.index === 2 ? "› " : "  "}${en ? "Buddy MCP" : "Buddy MCP"}     ‹ ${state.mcpLabel} ›`,
          `${state.index === 3 ? "› " : "  "}${en ? "View memory ledgers" : "查看记忆账本"}`,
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
        if (key === "\x1b[A" || key === "\x1bOA" || key === "k") { state.index = (state.index + 3) % 4; redraw(); }
        else if (key === "\x1b[B" || key === "\x1bOB" || key === "j") { state.index = (state.index + 1) % 4; redraw(); }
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
  const usage = "/buddy [open|memory|settings|mcp|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]";
  let latestCtx = null, onboardingInjected = false;
  let liveMcpCfg = null;
  let lastBroadcastDisabled = null;
  const flushRef = { save: null };
  const cwdOf = (ctx) => ctx?.sessionManager?.getCwd?.() || ctx?.cwd || options.cwd || "";
  const loadedMcpServers = () => {
    const seen = new Set();
    for (const tool of pi.getAllTools?.() ?? []) {
      if (typeof tool?.mcpServerName === "string" && tool.mcpServerName) {
        seen.add(tool.mcpServerName);
      }
    }
    return [...seen].sort();
  };
  const currentMcpConfig = (ctx) => {
    const dir = sessionDirOf(ctx ?? latestCtx, env);
    if (dir && existsSync(buddyConfigPath(dir))) {
      return readBuddyMcpConfig(dir);
    }
    return liveMcpCfg ?? { mcpAll: false, mcpServers: [] };
  };
  const currentDisabledSet = (ctx, overrideDisabled) => {
    if (Array.isArray(overrideDisabled)) {
      lastBroadcastDisabled = new Set(overrideDisabled.filter((x) => typeof x === "string" && x));
      return lastBroadcastDisabled;
    }
    const cwd = cwdOf(ctx ?? latestCtx);
    if (cwd) {
      const cfgFile = projectConfigPath(cwd);
      if (cfgFile && existsSync(cfgFile)) {
        try {
          return new Set(parseProjectDisabledMcps(readFileSync(cfgFile, "utf8")));
        } catch {
          // Fall back to last broadcast or empty set on unreadable YAML.
        }
      }
    }
    return lastBroadcastDisabled ?? new Set();
  };
  const isMcpToolAllowed = (tool, ctx = latestCtx, overrideDisabled) => {
    if (!tool?.name || BUDDY_FORBIDDEN_TOOLS.has(tool.name)) return false;
    if (typeof tool.mcpServerName !== "string" || !tool.mcpServerName) return false;
    const mcpCfg = currentMcpConfig(ctx);
    const disabledSet = currentDisabledSet(ctx, overrideDisabled);
    return isBuddyMcpServerAllowed(tool.mcpServerName, mcpCfg, disabledSet);
  };
  const nextBuddyTools = (ctx = latestCtx, overrideDisabled) => {
    const active = pi.getActiveTools?.();
    if (!Array.isArray(active)) return undefined;
    const allTools = pi.getAllTools?.() ?? [];
    const toolByName = new Map();
    for (const tool of allTools) {
      if (tool?.name) toolByName.set(tool.name, tool);
    }
    const mcpCfg = currentMcpConfig(ctx);
    const disabledSet = currentDisabledSet(ctx, overrideDisabled);
    const allowTool = (tool) => Boolean(
      tool?.name &&
      !BUDDY_FORBIDDEN_TOOLS.has(tool.name) &&
      typeof tool.mcpServerName === "string" &&
      tool.mcpServerName &&
      isBuddyMcpServerAllowed(tool.mcpServerName, mcpCfg, disabledSet),
    );
    const next = [];
    const seen = new Set();
    for (const name of active) {
      if (seen.has(name)) continue;
      if (BUDDY_ACTIVE_TOOL_SET.has(name) || allowTool(toolByName.get(name))) {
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
    // Include loaded direct MCP tools allowed by Buddy's project allowlist
    // and not disabled by /pmcp, so toggling /buddy mcp takes effect immediately.
    for (const tool of allTools) {
      if (!tool?.name || seen.has(tool.name)) continue;
      if (allowTool(tool)) {
        seen.add(tool.name);
        next.push(tool.name);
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
  const syncBuddyTools = (ctx = latestCtx, overrideDisabled) => {
    if (env.OMP_TABS_BUDDY !== "1") return undefined;
    let next;
    try { next = nextBuddyTools(ctx, overrideDisabled); } catch { return undefined; }
    return next ? applyNextTools(next) : undefined;
  };
  const prepareBuddySession = (ctx) => {
    if (env.OMP_TABS_BUDDY !== "1") return undefined;
    liveMcpCfg = null;
    try {
      const current = pi.getSessionName?.() ?? ctx?.sessionManager?.getSessionName?.() ?? "";
      if (!String(current).trim()) pi.setSessionName?.(BUDDY_SESSION_NAME);
    } catch {}
    return syncBuddyTools(ctx);
  };
  pi.on?.("session_start", (_ev, ctx) => { latestCtx = ctx; return prepareBuddySession(ctx); });
  pi.on?.("session_switch", (_ev, ctx) => { latestCtx = ctx; return prepareBuddySession(ctx); });
  pi.on?.("before_agent_start", (_ev, ctx) => {
    if (env.OMP_TABS_BUDDY !== "1") return;
    const c = ctx ?? latestCtx;
    if (c?.agent && c.agent.kind !== "main") return;
    return syncBuddyTools(c);
  });

  const commitBuddyMcp = async (ctx, nextCfg) => {
    const sessionDir = sessionDirOf(ctx ?? latestCtx, env);
    const normalized = {
      mcpAll: Boolean(nextCfg?.mcpAll),
      mcpServers: nextCfg?.mcpAll ? [] : normalizeBuddyMcpServers(nextCfg?.mcpServers),
    };
    if (sessionDir) saveBuddyMcpConfig(sessionDir, normalized);
    liveMcpCfg = normalized;
    publishBuddy(channel, "mcp", sessionDir, normalized);
    if (env.OMP_TABS_BUDDY === "1") {
      await syncBuddyTools(ctx ?? latestCtx);
    }
    return normalized;
  };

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

  const openMcpPicker = async (ctx) => {
    const sessionDir = sessionDirOf(ctx, env);
    if (!sessionDir) {
      ctx?.ui?.notify?.(en ? "No active session directory for Buddy MCP settings." : "当前没有可用的 Buddy 会话目录。", "warning");
      return;
    }
    if (typeof ctx?.ui?.custom !== "function") return;
    const cwd = cwdOf(ctx) || process.cwd();
    await openBuddyMcpOverlay(ctx, {
      sessionDir, cwd, env, en,
      loaded: loadedMcpServers(),
      onUpdate: (nextCfg) => commitBuddyMcp(ctx, nextCfg),
    });
  };

  const handleBuddyMcpCommand = async (cmd, ctx) => {
    const sessionDir = sessionDirOf(ctx, env);
    const cwd = cwdOf(ctx) || process.cwd();
    const loaded = loadedMcpServers();
    const loadedSet = new Set(loaded);
    const notify = (msg, level = "info") => ctx?.ui?.notify?.(msg, level);
    const show = (list) => list.map(plain).join(", ");
    const discovered = discoverProjectMcpServers(cwd, ompAgentDir(env), loaded);
    const byName = new Map(discovered.map((it) => [it.name, it]));
    const current = currentMcpConfig(ctx);

    if (cmd.op === "help") {
      notify(buddyMcpUsageText(en));
      return;
    }
    if (cmd.op === "unknown") {
      notify((en ? "Unknown subcommand: " : "未知子命令：") + plain(cmd.rawOp) + "\n" + buddyMcpUsageText(en), "warning");
      return;
    }
    if (cmd.op === "list") {
      notify(formatBuddyMcpStatusLines(discovered, current, en));
      return;
    }

    const reportApplied = (lead, targetNames) => {
      const checkNames = targetNames ?? [];
      const blocked = checkNames.filter((n) => {
        const it = byName.get(n);
        return Boolean(it && (it.globalDisabled || it.projectDisabled || it.projectJsonDisabled));
      });
      const activeNames = checkNames.filter((n) => !blocked.includes(n));
      const needReload = env.OMP_TABS_BUDDY === "1"
        ? activeNames.filter((n) => !loadedSet.has(n))
        : [];
      const parts = [lead];
      if (needReload.length > 0) {
        parts.push(
          (en ? "run /reload or reopen Buddy to connect: " : "运行 /reload 或重新打开 Buddy 后连接：") +
          show(needReload),
        );
      }
      if (blocked.length > 0) {
        parts.push(
          (en ? "still disabled by project/global config (/pmcp on to enable): " : "仍被项目或全局配置禁用（可用 /pmcp on 启用）：") +
          show(blocked),
        );
      }
      notify(parts.join(en ? "; " : "；"));
    };

    if (cmd.op === "all") {
      await commitBuddyMcp(ctx, { mcpAll: true, mcpServers: [] });
      const enabledNames = discovered
        .filter((it) => !it.globalDisabled && !it.projectDisabled && !it.projectJsonDisabled)
        .map((it) => it.name);
      reportApplied(
        en ? "Buddy MCP: allowing all project-enabled direct MCP servers" : "Buddy MCP：已允许本项目全部已启用的直出 MCP",
        enabledNames,
      );
      return;
    }

    if (cmd.op === "none") {
      await commitBuddyMcp(ctx, { mcpAll: false, mcpServers: [] });
      notify(en ? "Buddy MCP: disabled all MCP tools (default)" : "Buddy MCP：已恢复默认（不加载任何 MCP 工具）");
      return;
    }

    if (cmd.op === "on") {
      const names = normalizeBuddyMcpServers(cmd.names);
      if (names.length === 0) {
        notify(en ? "Specify MCP name(s): /buddy mcp on <name...>" : "请指定要放行的 MCP 名称：/buddy mcp on <name...>", "warning");
        return;
      }
      if (current.mcpAll) {
        reportApplied(
          (en ? "Buddy MCP is already set to all project-enabled servers: " : "Buddy MCP 当前已允许全部项目已启用服务器：") + show(names),
          names,
        );
        return;
      }
      const next = normalizeBuddyMcpServers([...current.mcpServers, ...names]);
      await commitBuddyMcp(ctx, { mcpAll: false, mcpServers: next });
      reportApplied((en ? "Allowed in Buddy: " : "已在 Buddy 放行：") + show(names), names);
      return;
    }

    if (cmd.op === "off") {
      const names = normalizeBuddyMcpServers(cmd.names);
      if (names.length === 0) {
        notify(en ? "Specify MCP name(s): /buddy mcp off <name...>" : "请指定要移除的 MCP 名称：/buddy mcp off <name...>", "warning");
        return;
      }
      const removeSet = new Set(names);
      const base = current.mcpAll
        ? discovered
            .filter((it) => !it.globalDisabled && !it.projectDisabled && !it.projectJsonDisabled)
            .map((it) => it.name)
        : current.mcpServers;
      const next = normalizeBuddyMcpServers(base.filter((n) => !removeSet.has(n)));
      await commitBuddyMcp(ctx, { mcpAll: false, mcpServers: next });
      notify((en ? "Removed from Buddy MCP: " : "已从 Buddy 放行名单移除：") + show(names));
      return;
    }

    if (cmd.op === "only") {
      const names = normalizeBuddyMcpServers(cmd.names);
      if (names.length === 0) {
        notify(en ? "Specify MCP name(s): /buddy mcp only <name...>" : "请指定仅保留的 MCP 名称：/buddy mcp only <name...>", "warning");
        return;
      }
      await commitBuddyMcp(ctx, { mcpAll: false, mcpServers: names });
      reportApplied((en ? "Buddy MCP keeping only: " : "Buddy MCP 仅放行：") + show(names), names);
      return;
    }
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
          openMcp: () => openMcpPicker(ctx),
        });
        return;
      }
      if (cmd.action === "mcp") {
        await handleBuddyMcpCommand(cmd, ctx);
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

  const getContext = () => latestCtx ?? options.getContext?.();
  const triggerHandle = installBuddyTriggers(pi, {
    ...(options.triggers ?? {}),
    env, channel, getContext,
    sessionDir: options.sessionDir,
    cwd: options.cwd,
    controlDir: channel ? dirname(channel) : options.controlDir,
    selfPid: options.selfPid,
    excludeSessionId: options.excludeSessionId,
  });

  if (env.OMP_TABS_BUDDY === "1") {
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
    const userRelay = options.relay ?? {};
    const userBeforeDeliver = userRelay.beforeDeliver;
    const userRelayDelivered = userRelay.onDelivered;
    const userRelayFailed = userRelay.onDeliverFailed;
    installBuddyRelay(pi, {
      ...userRelay, env, channel, getContext, sessionDir: options.sessionDir, sessions: options.sessions,
      listSessions: options.listSessions, peers: options.peers, listPeers: options.listPeers,
      onPeers: options.onPeers ?? userRelay.onPeers,
      selfPid: options.selfPid, excludeSessionId: options.excludeSessionId,
      send: options.send, guard: relayGuard, routes: options.routes,
      beforeDeliver: (info) => {
        const handle = triggerHandle.beforeDeliver(info);
        try { userBeforeDeliver?.(info); } catch {}
        return handle;
      },
      onDelivered: (info) => {
        try { triggerHandle.afterDelivered(info); } catch {}
        userRelayDelivered?.(info);
      },
      onDeliverFailed: (info) => {
        try { triggerHandle.deliveryFailed(info); } catch {}
        userRelayFailed?.(info);
      },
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

  return {
    poll() {
      try { triggerHandle.poll(); } catch {}
      if (env.OMP_TABS_BUDDY !== "1" || !channel) return;
      const reqPath = channel + ".buddy-mcp";
      if (!existsSync(reqPath)) return;
      try {
        const readPath = reqPath + ".read";
        renameSync(reqPath, readPath);
        const raw = readFileSync(readPath, "utf8");
        unlinkSync(readPath);
        const parsed = JSON.parse(raw);
        const mcpAll = parsed?.mcpAll === true;
        const mcpServers = mcpAll ? [] : normalizeBuddyMcpServers(parsed?.mcpServers);
        liveMcpCfg = { mcpAll, mcpServers };
        void syncBuddyTools(latestCtx);
      } catch {
        // Channel disappeared during poll.
      }
    },
    syncMcp(disabledNames) {
      return syncBuddyTools(latestCtx, disabledNames);
    },
    isMcpToolAllowed(tool, disabledNames) {
      return isMcpToolAllowed(tool, latestCtx, disabledNames);
    },
  };
}
