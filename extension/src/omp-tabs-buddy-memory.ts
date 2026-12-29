// Structured project memory under <sessionDir>/.omp-tabs-buddy/memory/.
// Five human-readable Markdown ledgers keep durable notes separate from chat
// history. Decisions and deferred ideas always keep a date, source citation
// and explicit confirmation level (user-confirmed vs agent/advisor).
import { existsSync, mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { readProjectAgentMemory } from "./omp-tabs-memory.ts";

export const MEMORY_DIR = "memory";
export const MEMORY_FILES = ["identity", "project", "decisions", "open", "later"];
export const MEMORY_TITLES = { identity: "Identity", project: "Project", decisions: "Decisions", open: "WorkThreads", later: "Deferred ideas" };
export const BUDDY_MEMORY_MARKER = "<!-- omp-tabs-buddy-memory -->";
export const BUDDY_MEMORY_MAX_CHARS = 24000;
const ZH_TITLES = { identity: "身份", project: "项目", decisions: "决定", open: "未决事项", later: "暂缓想法" };
const HEADERS = {
  identity: "# Identity\n\n", project: "# Project\n\n", open: "# WorkThreads\n\n", later: "# Deferred ideas\n\n",
  decisions: "# Decisions\n\n> 用户明确确认 (user-confirmed) 与 Agent 建议 / 顾问推断分开记录；Agent 不得覆盖人类决定。\n\n",
};
const PREFIX = { identity: "I", project: "P", decisions: "D", open: "WT", later: "L" };
const ORDER = {
  identity: [["date", "Date"], ["updated", "Updated"], ["source", "Source"], ["confirmation", "Confirmation"], ["sessions", "Sessions"]],
  project: [["date", "Date"], ["updated", "Updated"], ["source", "Source"], ["confirmation", "Confirmation"], ["sessions", "Sessions"]],
  decisions: [["date", "Date"], ["source", "Source"], ["confirmation", "Confirmation"], ["sessions", "Sessions"], ["supersedes", "Supersedes"]],
  open: [["date", "Date"], ["updated", "Updated"], ["status", "Status"], ["source", "Source"], ["confirmation", "Confirmation"], ["sessions", "Sessions"], ["goal", "Goal"], ["conclusion", "Conclusion"], ["questions", "Open questions"], ["resolution", "Resolution"]],
  later: [["date", "Date"], ["source", "Source"], ["confirmation", "Confirmation"], ["sessions", "Sessions"], ["reason", "Reason"], ["revisitWhen", "Revisit when"], ["status", "Status"], ["resolution", "Resolution"]],
};
const KNOWN_META = new Set([...Object.values(ORDER).flat().map(([k]) => k.toLowerCase()), "openquestions", "confirmedby", "trigger", "id"]);
const oneLine = (v, max = 500) => String(v ?? "").replace(/[\r\n]+/g, " ").replace(/\s+/g, " ").trim().slice(0, max);
const clean = (v, max = 4000) => String(v ?? "").replace(/\r\n?/g, "\n").trim().slice(0, max);
const clipChars = (v, max) => String(v ?? "").length > max ? String(v).slice(0, max - 1) + "…" : String(v ?? "");
const today = (now) => new Date(Number.isFinite(now) ? now : Date.now()).toISOString().slice(0, 10);

export function memoryDirFor(sessionDir, options = {}) {
  if (options.memoryDir) return options.memoryDir;
  if (options.env?.OMP_TABS_BUDDY_DIR) return join(options.env.OMP_TABS_BUDDY_DIR, MEMORY_DIR);
  return sessionDir ? join(sessionDir, ".omp-tabs-buddy", MEMORY_DIR) : "";
}
function checkFile(file) {
  if (!MEMORY_FILES.includes(file)) throw Error(`Unknown memory file "${file}". Use: ${MEMORY_FILES.join(", ")}`);
  return file;
}
export function atomicWrite(file, text, ops = {}) {
  const write = ops.write ?? writeFileSync, rename = ops.rename ?? renameSync, unlink = ops.unlink ?? unlinkSync;
  mkdirSync(join(file, ".."), { recursive: true, mode: 0o700 });
  const tmp = file + `.tmp-${process.pid}-${Date.now().toString(36)}`;
  try {
    write(tmp, text, { mode: 0o600 });
    rename(tmp, file);
  } catch (error) {
    try { write(file, text, { mode: 0o600 }); try { unlink(tmp); } catch {} return; } catch {}
    try { unlink(tmp); } catch {}
    throw error;
  }
}
export function normalizeConfirmation(value) {
  const v = String(value ?? "").trim().toLowerCase();
  if (/advisor|顾问/.test(v)) return "advisor";
  if (/^(user|user-confirmed|confirmed|human|用户|用户明确确认|明确确认)$/.test(v) || /user.?confirm/.test(v)) return "user";
  return "agent";
}
export function confirmationLabel(value) {
  const c = normalizeConfirmation(value);
  return c === "user" ? "user-confirmed (用户明确确认)" : c === "advisor" ? "advisor-inference (顾问推断，非用户决定)" : "agent-suggestion (Agent 建议，非用户决定)";
}
function splitList(value) {
  if (Array.isArray(value)) return value.map((v) => oneLine(v, 200)).filter(Boolean);
  return String(value ?? "").split(/[;,\n]+/).map((v) => oneLine(v, 200)).filter(Boolean);
}
export function parseMemoryText(file, text) {
  checkFile(file);
  const lines = String(text ?? "").replace(/\r\n?/g, "\n").split("\n");
  const pre = [], blocks = [];
  let cur = null;
  const flush = () => { if (cur) blocks.push(cur); cur = null; };
  for (const line of lines) {
    if (line.startsWith("## ")) { flush(); cur = [line]; }
    else if (cur) cur.push(line);
    else pre.push(line);
  }
  flush();
  const entries = blocks.map((block) => {
    const heading = block[0].slice(3).trim();
    const bracket = /^\[([^\]]+)\]\s*(.*)$/.exec(heading);
    const meta = {};
    let i = 1;
    for (; i < block.length && block[i].trim(); i++) {
      const m = /^-\s+([^:]+):\s*(.*)$/.exec(block[i]);
      if (m) meta[m[1].trim().toLowerCase().replace(/\s+/g, "")] = m[2].trim();
    }
    const confirmation = normalizeConfirmation(meta.confirmation || meta.confirmedby || "agent");
    return {
      id: meta.id || bracket?.[1] || "", title: bracket ? bracket[2] : heading, meta,
      date: meta.date || "", updated: meta.updated || "", source: meta.source || "", confirmation,
      sessions: splitList(meta.sessions), status: meta.status || "", goal: meta.goal || "",
      conclusion: meta.conclusion || "", questions: splitList(meta.openquestions || meta.questions),
      reason: meta.reason || "", revisitWhen: meta.revisitwhen || meta.trigger || "",
      supersedes: meta.supersedes || "", resolution: meta.resolution || "",
      body: block.slice(i).join("\n").trim(), raw: block.join("\n").trimEnd(),
    };
  });
  return { preamble: pre.join("\n").trimEnd(), entries };
}

function serializeEntry(file, entry) {
  const lines = [`## [${entry.id || "note"}] ${oneLine(entry.title || "Untitled", 140)}`];
  for (const [key, label] of ORDER[file]) {
    let value = entry[key] ?? entry.meta?.[key] ?? "";
    if (key === "sessions") value = (Array.isArray(value) ? value : splitList(value)).join(", ");
    if (key === "questions") value = (Array.isArray(value) ? value : splitList(value)).join("; ");
    if (key === "confirmation") value = normalizeConfirmation(value);
    if (value !== "" && value !== undefined && value !== null) lines.push(`- ${label}: ${oneLine(value, 800)}`);
  }
  for (const [key, value] of Object.entries(entry.meta ?? {})) {
    if (!KNOWN_META.has(key) && value) lines.push(`- ${key}: ${oneLine(value, 800)}`);
  }
  const body = clean(entry.body ?? "", 8000);
  return lines.join("\n") + (body ? `\n\n${body}` : "");
}
export function initMemory(sessionDir, options = {}) {
  const dir = memoryDirFor(sessionDir, options);
  if (!dir) throw Error("Memory directory is unavailable (missing session directory)");
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  for (const file of MEMORY_FILES) {
    const path = join(dir, file + ".md");
    if (!existsSync(path)) atomicWrite(path, HEADERS[file]);
  }
  return dir;
}
export function readMemoryFile(sessionDir, file, options = {}) {
  checkFile(file);
  const dir = initMemory(sessionDir, options);
  try { return readFileSync(join(dir, file + ".md"), "utf8"); } catch { return HEADERS[file]; }
}

export const readMemoryEntries = (sessionDir, file, options = {}) => parseMemoryText(file, readMemoryFile(sessionDir, file, options)).entries;
function newId(file, entries) {
  const used = new Set(entries.map((e) => e.id));
  for (let i = 0; i < 20; i++) {
    const id = `${PREFIX[file]}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`;
    if (!used.has(id)) return id;
  }
  return `${PREFIX[file]}-${Date.now().toString(36)}-x`;
}
function normalizeInput(file, input = {}, options = {}) {
  const source = oneLine(input.source ?? options.defaultSource ?? "", 240);
  if ((file === "decisions" || file === "later") && !source) throw Error(`source citation is required for ${file} (for example sessionId#turn)`);
  if (file === "later" && (!oneLine(input.reason ?? "", 500) || !oneLine(input.revisitWhen ?? input.trigger ?? "", 500))) {
    throw Error("deferring requires both reason and revisitWhen (trigger condition)");
  }
  const title = oneLine(input.title ?? "", 120) || oneLine(String(input.text ?? input.body ?? "").split("\n")[0], 80) || "Untitled";
  return {
    id: oneLine(input.id ?? "", 80), title, date: oneLine(input.date ?? today(options.now), 40), source,
    confirmation: normalizeConfirmation(input.confirmation ?? input.confirmedBy ?? "agent"),
    sessions: splitList(input.sessions ?? input.session ?? options.defaultSessions ?? []),
    status: oneLine(input.status ?? (file === "open" ? "open" : ""), 40), goal: oneLine(input.goal ?? "", 500), conclusion: oneLine(input.conclusion ?? "", 800),
    questions: splitList(input.questions ?? []), reason: oneLine(input.reason ?? "", 500), revisitWhen: oneLine(input.revisitWhen ?? input.trigger ?? "", 500),
    supersedes: oneLine(input.supersedes ?? "", 80), resolution: oneLine(input.resolution ?? "", 800), updated: file === "open" ? today(options.now) : "",
    body: clean(input.text ?? input.body ?? input.notes ?? "", 8000), meta: {},
  };
}
export function appendMemoryEntry(sessionDir, file, input = {}, options = {}) {
  checkFile(file);
  const dir = initMemory(sessionDir, options);
  const raw = readFileSync(join(dir, file + ".md"), "utf8");
  const parsed = parseMemoryText(file, raw);
  const entry = normalizeInput(file, input, options);
  if (!entry.id) entry.id = newId(file, parsed.entries);
  atomicWrite(join(dir, file + ".md"), raw.trimEnd() + "\n\n" + serializeEntry(file, entry) + "\n");
  return entry;
}
export function updateMemoryEntry(sessionDir, file, target, patch = {}, options = {}) {
  checkFile(file);
  const dir = initMemory(sessionDir, options);
  const raw = readFileSync(join(dir, file + ".md"), "utf8");
  const parsed = parseMemoryText(file, raw);
  const key = String(target ?? "").trim().toLowerCase();
  const idx = parsed.entries.findIndex((e) => e.id.toLowerCase() === key || e.title.toLowerCase() === key);
  if (idx < 0) throw Error(`Entry not found in ${file}: ${target}`);
  const old = parsed.entries[idx];
  if (file === "decisions") {
    // Human decisions are append-only: never rewrite or delete the original block.
    const revision = normalizeInput(file, {
      ...patch, title: patch.title || `Revision: ${old.title}`, source: patch.source || old.source,
      confirmation: patch.confirmation ?? patch.confirmedBy ?? "agent",
      sessions: patch.sessions ?? old.sessions, supersedes: old.id || old.title,
      text: patch.text ?? patch.body ?? old.body,
    }, options);
    revision.id = newId(file, parsed.entries);
    atomicWrite(join(dir, file + ".md"), raw.trimEnd() + "\n\n" + serializeEntry(file, revision) + "\n");
    return { ...revision, preserved: old.id || old.title };
  }
  const next = { ...old };
  for (const k of ["title", "source", "sessions", "status", "goal", "conclusion", "questions", "reason", "revisitWhen", "resolution", "body"]) {
    if (patch[k] !== undefined) next[k] = k === "body" ? clean(patch[k], 8000) : k === "sessions" || k === "questions" ? splitList(patch[k]) : oneLine(patch[k], 800);
  }
  if (patch.text !== undefined) next.body = clean(patch.text, 8000);
  if (patch.confirmation !== undefined || patch.confirmedBy !== undefined) next.confirmation = normalizeConfirmation(patch.confirmation ?? patch.confirmedBy);
  next.updated = today(options.now);
  const blocks = parsed.entries.map((entry, i) => (i === idx ? serializeEntry(file, next) : entry.raw));
  atomicWrite(join(dir, file + ".md"), [parsed.preamble, ...blocks].filter(Boolean).join("\n\n") + "\n");
  return next;
}

export const deferMemory = (sessionDir, input = {}, options = {}) => appendMemoryEntry(sessionDir, "later", { ...input, status: "deferred" }, options);

export function resolveMemory(sessionDir, target, patch = {}, options = {}) {
  const key = String(target ?? "").trim();
  if (!key) throw Error("resolve requires an entry id");
  for (const file of ["open", "later"]) {
    const entries = readMemoryEntries(sessionDir, file, options);
    const hit = entries.find((e) => e.id.toLowerCase() === key.toLowerCase() || e.title.toLowerCase() === key.toLowerCase());
    if (!hit) continue;
    return updateMemoryEntry(sessionDir, file, hit.id || hit.title, {
      ...patch, status: "resolved", resolution: patch.resolution ?? patch.text ?? patch.conclusion ?? "resolved",
      source: patch.source ?? hit.source, confirmation: patch.confirmation ?? patch.confirmedBy ?? hit.confirmation,
    }, options);
  }
  const decision = readMemoryEntries(sessionDir, "decisions", options).find((e) => e.id === key || e.title.toLowerCase() === key.toLowerCase());
  if (decision) throw Error("Decisions are append-only; append a revision instead of resolving or overwriting a decision.");
  throw Error(`No open WorkThread or deferred idea matches "${target}"`);
}
export function listMemory(sessionDir, options = {}) {
  const dir = initMemory(sessionDir, options);
  const files = MEMORY_FILES.map((file) => ({ name: file, title: MEMORY_TITLES[file], entries: readMemoryEntries(sessionDir, file, options) }));
  return { dir, files };
}
export function buildBuddyMemoryBlock(sessionDir, options = {}) {
  const maxChars = Math.max(200, Number(options.maxChars) || BUDDY_MEMORY_MAX_CHARS);
  if (!memoryDirFor(sessionDir, options)) return "";
  const heading = [
    BUDDY_MEMORY_MARKER,
    "# Buddy Memory",
    "Confirmation key: user=用户明确确认, agent=Agent 建议, advisor=顾问推断. Never treat agent/advisor notes as user decisions.",
  ].join("\n");
  const ledgerText = {};
  for (const file of MEMORY_FILES) {
    try {
      const entries = readMemoryEntries(sessionDir, file, options);
      if (file === "open") {
        const active = entries.filter((e) => e.status !== "resolved");
        const resolved = entries.filter((e) => e.status === "resolved");
        ledgerText[file] = [...active, ...resolved].map((e) => e.raw).join("\n\n");
      } else {
        ledgerText[file] = entries.map((e) => e.raw).join("\n\n");
      }
    } catch {
      ledgerText[file] = "";
    }
  }
  let agentMem = "";
  try {
    const info = readProjectAgentMemory(sessionDir, options.agentMemoryOptions);
    if (info.content) agentMem = info.content + (info.truncated ? "\n\n_(MEMORY.md truncated to auto-load limit.)_" : "");
  } catch {}
  const sections = [];
  const addSection = (key, title, body, priority) => {
    const cleanBody = String(body ?? "").trim();
    if (!cleanBody) return;
    sections.push({ key, title, body: cleanBody, priority });
  };
  addSection("identity", "Identity (identity.md)", ledgerText.identity, 1);
  addSection("open", "WorkThreads (open.md)", ledgerText.open, 2);
  addSection("decisions", "Decisions (decisions.md)", ledgerText.decisions, 3);
  addSection("project", "Project (project.md)", ledgerText.project, 4);
  addSection("later", "Deferred ideas (later.md)", ledgerText.later, 5);
  addSection("agent_memory", "Project Agent MEMORY.md (read-only)", agentMem, 6);
  const render = (list) => {
    const parts = [heading];
    for (const s of list) parts.push(`## ${s.title}\n\n${s.body}`);
    return parts.join("\n\n");
  };
  if (!sections.length) return "";
  const ordered = sections.sort((a, b) => a.priority - b.priority);
  const full = render(ordered);
  if (full.length <= maxChars) return full;
  // Trim lowest-priority sections first so identity, open threads and decisions survive.
  const keep = ordered.map((s) => ({ ...s }));
  const trimOrder = ["agent_memory", "later", "project", "decisions", "open", "identity"];
  for (const key of trimOrder) {
    if (render(keep).length <= maxChars) break;
    const item = keep.find((s) => s.key === key);
    if (!item) continue;
    const others = render(keep.filter((s) => s.key !== key)).length;
    const headerLen = `## ${item.title}\n\n`.length + 2;
    const room = maxChars - others - headerLen;
    if (room < 120) {
      keep.splice(keep.indexOf(item), 1);
    } else if (key === "decisions") {
      // Preserve newest decisions when trimming.
      item.body = "…\n" + item.body.slice(-(room - 2));
    } else {
      item.body = item.body.slice(0, room - 1) + "…";
    }
  }
  return clipChars(render(keep), maxChars);
}

export function memorySummary(sessionDir, options = {}) {
  const maxChars = Math.max(200, Number(options.maxChars) || 1600);
  if (!memoryDirFor(sessionDir, options)) return "";
  const decisions = readMemoryEntries(sessionDir, "decisions", options);
  const threads = readMemoryEntries(sessionDir, "open", options);
  const project = readMemoryEntries(sessionDir, "project", options);
  let agentInfo = null;
  try { agentInfo = readProjectAgentMemory(sessionDir, options.agentMemoryOptions); } catch {}
  const agentContent = agentInfo?.content?.trim() ?? "";
  if (!decisions.length && !threads.length && !project.length && !agentContent) return "";
  const lines = ["Memory (source-cited; user-confirmed=用户明确确认, agent-suggestion=Agent 建议, advisor-inference=顾问推断; never treat agent/advisor as user decisions):"];
  if (project.length) {
    lines.push(`Project (${project.length}):`);
    for (const e of project.slice(-4)) {
      const body = oneLine(e.body || e.conclusion, 140);
      lines.push(`- [${e.confirmation}] ${e.date || "?"} ${clipChars(e.title, 70)}${body ? `: ${body}` : ""} (${clipChars(e.source || "no-source", 50)})`);
    }
  }
  lines.push(`Decisions (${decisions.length}):`);
  for (const e of decisions.slice(-5)) {
    const body = oneLine(e.body || e.conclusion, 160);
    lines.push(`- [${e.confirmation}] ${e.date || "?"} ${clipChars(e.title, 70)}${body ? `: ${body}` : ""} (${clipChars(e.source || "no-source", 60)})`);
  }
  if (!decisions.length) lines.push("- (none recorded)");
  const ordered = [...threads.filter((e) => e.status !== "resolved"), ...threads.filter((e) => e.status === "resolved")];
  lines.push(`Open WorkThreads (${threads.length}):`);
  for (const e of ordered.slice(0, 5)) {
    const parts = [];
    if (e.goal) parts.push(`goal=${clipChars(oneLine(e.goal, 100), 100)}`);
    if (e.conclusion) parts.push(`conclusion=${clipChars(oneLine(e.conclusion, 100), 100)}`);
    if (e.questions.length) parts.push(`open=${clipChars(e.questions.join("; "), 100)}`);
    if (e.sessions.length) parts.push(`sessions=${e.sessions.slice(0, 2).join(",")}`);
    lines.push(`- [${e.id || "?"} ${e.status || "open"}] ${clipChars(e.title, 70)}${parts.length ? ` · ${parts.join(" · ")}` : ""} (${e.confirmation}; ${clipChars(e.source || "no-source", 50)})`);
  }
  if (!threads.length) lines.push("- (none recorded)");
  if (agentContent) {
    lines.push(`Project Agent MEMORY.md (read-only${agentInfo.truncated ? ", truncated" : ""}):`);
    lines.push(clipChars(agentContent, 800));
  }
  return clipChars(lines.join("\n"), maxChars);
}
export function hasOnboardingNotes(sessionDir, options = {}) {
  const has = (file) => {
    const parsed = parseMemoryText(file, readMemoryFile(sessionDir, file, options));
    return parsed.entries.length > 0 || parsed.preamble.split("\n").some((line) => line.trim() && !line.trim().startsWith("#"));
  };
  return has("project") && has("open");
}
export function memoryAction(sessionDir, action, params = {}, options = {}) {
  const act = String(action ?? "").trim().toLowerCase();
  const file = params.file ? checkFile(String(params.file)) : "";
  const opts = { ...options, defaultSource: params.source ?? options.defaultSource };
  if (act === "read") {
    if (file) {
      const text = readMemoryFile(sessionDir, file, options);
      return { ok: true, action: act, file, text: clipChars(text, 12000), raw: text };
    }
    const files = MEMORY_FILES.map((name) => `# ${name}.md\n${readMemoryFile(sessionDir, name, options).trim()}`).join("\n\n");
    return { ok: true, action: act, text: clipChars(files, 12000) };
  }
  if (act === "append") {
    if (!file) throw Error("append requires file (identity|project|decisions|open|later)");
    const entry = appendMemoryEntry(sessionDir, file, params, opts);
    return { ok: true, action: act, file, entry, text: `Saved [${entry.id}] ${entry.title} to ${file}.md (${confirmationLabel(entry.confirmation)}; source: ${entry.source || "n/a"}).` };
  }
  if (act === "update") {
    if (!file || !params.id) throw Error("update requires file and id");
    const entry = updateMemoryEntry(sessionDir, file, params.id, params, opts);
    return { ok: true, action: act, file, entry, text: `Updated [${entry.id}] ${entry.title} in ${file}.md.${entry.preserved ? ` Original ${entry.preserved} preserved.` : ""}` };
  }
  if (act === "defer") {
    const entry = deferMemory(sessionDir, params, opts);
    return { ok: true, action: act, file: "later", entry, text: `Deferred [${entry.id}] ${entry.title} to later.md (reason: ${entry.reason}; revisit when: ${entry.revisitWhen}).` };
  }
  if (act === "resolve") {
    const entry = resolveMemory(sessionDir, params.id ?? params.title, params, opts);
    return { ok: true, action: act, file: "open", entry, text: `Resolved [${entry.id}] ${entry.title}.` };
  }
  if (act === "list") {
    const list = listMemory(sessionDir, options);
    const lines = [];
    for (const item of list.files) {
      lines.push(`${item.name}.md (${item.entries.length}):`);
      for (const e of item.entries) lines.push(`- [${e.id || "?"}] ${e.date || "?"} ${e.title} · ${e.confirmation}${e.status ? ` · ${e.status}` : ""}${e.source ? ` · ${e.source}` : ""}`);
    }
    return { ok: true, action: act, ...list, text: lines.join("\n") };
  }
  throw Error(`Unknown project_memory action "${action}". Use: read, append, update, defer, resolve, list.`);
}
export function memoryPages(sessionDir, en = true, options = {}) {
  const dir = initMemory(sessionDir, options);
  return MEMORY_FILES.map((file) => {
    const raw = readMemoryFile(sessionDir, file, options).replace(/\s+$/, "");
    const lines = raw
      ? raw.split("\n").map((line) => [line, line.startsWith("#") ? "accent" : line.startsWith("- ") ? "muted" : line.startsWith(">") ? "dim" : "text"])
      : [[en ? "(empty)" : "（空）", "dim"]];
    return { name: en ? MEMORY_TITLES[file] : ZH_TITLES[file], lines, file, path: join(dir, file + ".md") };
  });
}
export function installMemoryTool(pi, options = {}) {
  const env = options.env ?? process.env;
  if (env.OMP_TABS_BUDDY !== "1") return false;
  const T = pi.typebox?.Type;
  if (!pi.registerTool || !T) return false;
  const literals = (values) => T.Union(values.map((v) => T.Literal(v)));
  pi.registerTool({
    name: "project_memory", label: "Project memory", loadMode: "essential",
    description:
      "Read or update the project's five readable memory ledgers (identity, project, decisions, open, later). Decisions and deferred ideas require a date, source citation (sessionId#turn) and explicit confirmation: use confirmation=user ONLY when the user clearly confirmed; otherwise agent (or advisor inference). Decisions are append-only: update never overwrites a human decision. Use defer with reason and revisitWhen (trigger).",
    parameters: T.Object({
      action: literals(["read", "append", "update", "defer", "resolve", "list"]),
      file: T.Optional(literals(MEMORY_FILES)),
      id: T.Optional(T.String()), title: T.Optional(T.String()),
      text: T.Optional(T.String({ description: "Body/content or resolution text." })),
      source: T.Optional(T.String({ description: "Source citation such as sessionId#turn or user message." })),
      confirmation: T.Optional(literals(["user", "agent", "advisor"])),
      sessions: T.Optional(T.String({ description: "Associated session ids, comma separated." })),
      goal: T.Optional(T.String()), conclusion: T.Optional(T.String()),
      questions: T.Optional(T.String({ description: "Open questions, semicolon separated." })),
      reason: T.Optional(T.String({ description: "Why this idea is deferred right now." })),
      revisitWhen: T.Optional(T.String({ description: "Trigger condition for revisiting." })),
      status: T.Optional(T.String()),
    }),
    async execute(_callId, params, _signal, _onUpdate, ctx) {
      const c = ctx ?? options.getContext?.();
      const sessionDir = c?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
      const memoryDir = options.memoryDir || memoryDirFor(sessionDir, { env });
      if (!memoryDir && !sessionDir) throw Error("No active session directory for project memory.");
      const defaultSessions = c?.sessionManager?.getSessionId?.() ? [c.sessionManager.getSessionId()] : [];
      const result = memoryAction(sessionDir || "", params.action, params, { memoryDir, env, defaultSource: params.source, defaultSessions });
      if (["append", "update", "defer", "resolve"].includes(String(params.action))) {
        try { options.onWrite?.({ action: params.action, file: result.file, entry: result.entry, sessionDir, memoryDir }); } catch {}
      }
      return { content: [{ type: "text", text: result.text }], details: result };
    },
  });
  return true;
}

export const installBuddyMemory = installMemoryTool;
