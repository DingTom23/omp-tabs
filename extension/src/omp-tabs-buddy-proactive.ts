// Project Buddy proactive monitoring: deterministic local event detection,
// debounce/coalesce, pre-send recheck, cooldown, explainable decision log,
// stay-silent tooling and restart catch-up. Runs only in the Buddy process.
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { atomicWrite, readMemoryEntries } from "./omp-tabs-buddy-memory.ts";
import { collectTabs, readGitState } from "./omp-tabs-buddy-observe.ts";
export const PROACTIVE_WAKE_MARKER = "<!-- omp-tabs-buddy-proactive -->", BUDDY_STATE_FILE = "state.json", DECISION_LOG_LIMIT = 60;
export const DEFAULT_DEBOUNCE_MS = 12_000, WAITING_DEBOUNCE_MS = 3_000, DEFAULT_COOLDOWN_MS = 90_000, WAITING_COOLDOWN_MS = 30_000;
export const REVISIT_INTERVAL_MS = 15 * 60_000, DEFAULT_AWAY_MS = 10 * 60_000;
const OUTCOMES = new Set(["notify", "silent", "cancelled-stale", "skipped-paused", "skipped-quiet", "skipped-no-change", "skipped-cooldown"]);
const SUB_STATUS = { running: "active", active: "active", working: "active", waiting: "waiting", ask: "waiting", approval: "waiting", completed: "completed", done: "completed", failed: "failed", error: "failed" };
const isObj = (v) => Boolean(v) && typeof v === "object" && !Array.isArray(v);
// OMP's native terminal-tool-result reason (pi-agent-core): after the tool result is committed
// the loop stops without a follow-up model request, without user-abort queue withdrawal, and
// runs normal turn_end/agent_end bookkeeping. Decides only this tool's own run, never global retry settings.
const TERMINAL_TOOL_RESULT_REASON = Symbol.for("pi-agent-core.terminal-tool-result");
// Public ExtensionContext only exposes agent identity; pi.pi.AgentRegistry resolves this session's live
// Agent so we can pass TERMINAL_TOOL_RESULT_REASON to Agent.abort (the same stop OMP's yield tool uses).
// Skips mixed batches so sibling tool calls are never cut off; returns false if unsupported so the
// silent decision still stands on its own.
function endSilentTurn(pi, ctx) {
  try {
    if (ctx?.agent?.kind === "sub") return false;
    const calls = ctx?.toolContext?.toolCall?.toolCalls;
    if (Array.isArray(calls) && calls.length > 1) return false;
    const agentId = ctx?.agent?.id;
    if (!agentId) return false;
    const registry = pi?.pi?.AgentRegistry?.global?.();
    if (!isObj(registry) || typeof registry.get !== "function") return false;
    const ref = registry.get(agentId);
    const agent = isObj(ref) && isObj(ref.session) ? ref.session.agent : null;
    if (!isObj(agent) || typeof agent.abort !== "function") return false;
    if (isObj(agent.state) && agent.state.isStreaming === false) return false;
    agent.abort(TERMINAL_TOOL_RESULT_REASON);
    return true;
  } catch {
    return false;
  }
}
const num = (v, fallback = 0) => (Number.isFinite(Number(v)) ? Math.max(0, Number(v)) : fallback);
const plain = (v, max = 500) => String(v ?? "").replace(/[\p{Cc}\p{Cf}]+/gu, " ").replace(/\s+/g, " ").trim().slice(0, max);
const subStatus = (s) => SUB_STATUS[String(s ?? "").toLowerCase()] || "idle";
const actionable = (s) => s === "failed" || s === "waiting" || s === "completed";
const rid = (prefix) => `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`.slice(0, 80);
export const isProactiveWakeText = (text) => String(text ?? "").includes(PROACTIVE_WAKE_MARKER);
export const emptyProactiveState = () => ({ v: 1, lastSeenUserAt: 0, lastCatchupAt: 0, lastWakeAt: 0, lastObservationHash: "", cursors: {}, pendingSignals: [], attention: [], decisionLog: [] });
export const proactiveStatePath = (sessionDir, options = {}) => options.stateFile || (options.stateDir ? join(options.stateDir, BUDDY_STATE_FILE) : sessionDir ? join(sessionDir, ".omp-tabs-buddy", BUDDY_STATE_FILE) : "");
export function normalizeProactiveState(raw) {
  const base = emptyProactiveState();
  if (!isObj(raw) || (raw.v !== undefined && raw.v !== 1)) return base;
  base.lastSeenUserAt = num(raw.lastSeenUserAt); base.lastCatchupAt = num(raw.lastCatchupAt); base.lastWakeAt = num(raw.lastWakeAt);
  base.lastObservationHash = typeof raw.lastObservationHash === "string" ? raw.lastObservationHash : "";
  if (isObj(raw.cursors)) for (const [k, c] of Object.entries(raw.cursors)) if (isObj(c)) {
    const subStates = {}; if (isObj(c.subStates)) for (const [sk, sv] of Object.entries(c.subStates)) subStates[sk] = plain(sv, 40);
    base.cursors[String(k)] = { status: plain(c.status, 40), ...(Object.keys(subStates).length ? { subStates } : {}), updatedAt: num(c.updatedAt) };
  }
  if (Array.isArray(raw.pendingSignals)) base.pendingSignals = raw.pendingSignals.filter(isObj).map((s) => ({ id: plain(s.id, 80) || rid("sig"), kind: plain(s.kind, 40) || "event", target: plain(s.target, 160), summary: plain(s.summary, 300), createdAt: num(s.createdAt), readyAt: num(s.readyAt) })).slice(-50);
  if (Array.isArray(raw.attention)) base.attention = raw.attention.filter(isObj).map((a) => ({ id: plain(a.id, 80) || rid("att"), kind: a.kind === "action" ? "action" : "info", status: ["unread", "handled", "snoozed"].includes(a.status) ? a.status : "unread", summary: plain(a.summary, 300), ...(a.source ? { source: plain(a.source, 120) } : {}), ...(num(a.snoozedUntil) ? { snoozedUntil: num(a.snoozedUntil) } : {}), updatedAt: num(a.updatedAt) })).slice(-40);
  if (Array.isArray(raw.decisionLog)) base.decisionLog = raw.decisionLog.filter(isObj).map((d) => ({ at: num(d.at), trigger: plain(d.trigger, 80), outcome: OUTCOMES.has(d.outcome) ? d.outcome : "silent", reason: plain(d.reason, 400) })).slice(-DECISION_LOG_LIMIT);
  return base;
}
export const loadProactiveState = (sessionDir, options = {}) => {
  const file = proactiveStatePath(sessionDir, options);
  if (!file) return emptyProactiveState();
  try { const raw = readFileSync(file, "utf8"); return raw.length > 2 * 1024 * 1024 ? emptyProactiveState() : normalizeProactiveState(JSON.parse(raw)); } catch { return emptyProactiveState(); }
};
export const saveProactiveState = (sessionDir, state, options = {}) => {
  const file = proactiveStatePath(sessionDir, options);
  if (!file || !state) return false;
  state.v = 1; if (state.decisionLog.length > DECISION_LOG_LIMIT) state.decisionLog = state.decisionLog.slice(-DECISION_LOG_LIMIT);
  try { atomicWrite(file, JSON.stringify(state, null, 2) + "\n"); return true; } catch { return false; }
};
export const appendDecision = (state, entry, now = Date.now()) => {
  state.decisionLog.push({ at: num(entry?.at ?? now), trigger: plain(entry?.trigger, 80), outcome: OUTCOMES.has(entry?.outcome) ? entry.outcome : "silent", reason: plain(entry?.reason, 400) });
  if (state.decisionLog.length > DECISION_LOG_LIMIT) state.decisionLog = state.decisionLog.slice(-DECISION_LOG_LIMIT);
  return state.decisionLog.at(-1);
};
const fnv = (text) => {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) { h ^= text.charCodeAt(i); h = Math.imul(h, 0x01000193) >>> 0; }
  return h.toString(16).padStart(8, "0");
};
export function observationHash(observation, _options = {}) {
  const git = observation?.git ?? {}, tabs = (Array.isArray(observation?.tabs) ? observation.tabs : []).filter((t) => t && (t.base !== undefined || !t.peerPid))
    .map((t) => `${t.id || t.base || t.title || ""}:${t.status || ""}:${(t.subs ?? []).map((s) => `${s.id || s.sessionId || ""}:${s.state || ""}`).sort().join(",")}`).sort();
  return fnv([git.isRepo ? `g:${git.branch}:${git.dirty}` : "g:-", ...(git.changes ?? []).slice(0, 20), ...(git.recent ?? []).slice(0, 10), ...tabs].join("\n"));
}
export function readProactiveConfig(sessionDir) {
  const fallback = { paused: false, proactivity: "balanced", onboarded: false }, file = sessionDir ? join(sessionDir, ".omp-tabs-buddy", "buddy.json") : "";
  if (!file) return fallback;
  try { const raw = JSON.parse(readFileSync(file, "utf8")); if (!isObj(raw) || (raw.version !== undefined && raw.version !== 1)) return fallback; return { paused: raw.paused === true, proactivity: ["quiet", "balanced", "active"].includes(raw.proactivity) ? raw.proactivity : "balanced", onboarded: raw.onboarded === true }; } catch { return fallback; }
}
const tabKey = (tab) => String(tab.id || tab.base || tab.role || "tab"), tabLabel = (tab) => plain(tab.title || tab.role || tabKey(tab), 48), subKeyOf = (sub) => String(sub.id || sub.sessionId || sub.name || "sub");
function diffCursors(cursors, tabs, now, baseline) {
  const next = {}, signals = [];
  for (const tab of tabs) {
    const key = tabKey(tab), prev = cursors[key], status = tab.status || "idle", subStates = {};
    for (const sub of tab.subs ?? []) {
      const sk = subKeyOf(sub), ss = subStatus(sub.state); subStates[sk] = ss;
      if (actionable(ss) && prev?.subStates?.[sk] !== ss && (prev || !baseline)) signals.push({ kind: ss, target: `${key}#${sk}`, summary: `subsession ${plain(sub.name || sk, 40)} (${tabLabel(tab)}) ${ss}` });
    }
    if (actionable(status) && (prev ? prev.status !== status : !baseline)) signals.push({ kind: status, target: key, summary: `tab ${tabLabel(tab)} ${status}` });
    const changed = !prev || prev.status !== status || JSON.stringify(prev.subStates ?? {}) !== JSON.stringify(subStates);
    next[key] = { status, ...(Object.keys(subStates).length ? { subStates } : {}), updatedAt: changed ? now : prev.updatedAt };
  }
  return { cursors: next, signals };
}
function targetState(signal, tabs) {
  const target = String(signal?.target ?? ""), at = target.indexOf("#"), key = at >= 0 ? target.slice(0, at) : target, sk = at >= 0 ? target.slice(at + 1) : "", tab = (tabs ?? []).find((t) => tabKey(t) === key);
  if (!tab) return { status: "gone", label: key };
  if (sk) { const sub = (tab.subs ?? []).find((s) => subKeyOf(s) === sk); return { status: sub ? subStatus(sub.state) : "gone", label: sub ? plain(sub.name || sk, 40) : sk }; }
  return { status: tab.status || "idle", label: tabLabel(tab) };
}
export const isSignalStale = (signal, tabs) => ["failed", "waiting", "completed"].includes(signal?.kind) && targetState(signal, tabs).status !== signal.kind;
const staleReason = (signal, tabs) => { const cur = targetState(signal, tabs); return `tab ${cur.label} recovered before notification (now ${cur.status})`; };
function revisitCorpus(obs) {
  const git = obs?.git ?? {}, tabs = Array.isArray(obs?.tabs) ? obs.tabs : [], statuses = new Set(), parts = [git.branch ?? "", ...(git.changes ?? []), ...(git.recent ?? [])];
  for (const t of tabs) {
    parts.push(t.title ?? "", t.role ?? "", t.id ?? "", t.status ?? ""); statuses.add(t.status);
    for (const s of t.subs ?? []) { parts.push(s.name ?? "", s.id ?? "", subStatus(s.state)); statuses.add(subStatus(s.state)); }
  }
  const add = (ok, text) => { if (ok) parts.push(text); };
  add(statuses.has("failed"), "failed error 失败 报错 错误"); add(statuses.has("waiting"), "waiting approval 等待 审批"); add(statuses.has("completed"), "completed done 完成 结束");
  add(Number(git.dirty) > 0, "dirty changes 改动 修改 未提交"); add(Boolean(git.recent?.length), "commit 提交"); add(Boolean(git.branch), "branch 分支");
  return parts.join(" ").toLowerCase();
}
const STOP_WORDS = new Set(["when", "after", "before", "once", "the", "and", "or", "with", "then", "revisit", "check", "new", "change", "changes", "ready", "again", "trigger", "condition", "branch", "commit", "done"]);
const CJK_STOP = /[当时候如果再就请并在以及或者的了要]/g;
const semanticRevisit = (t, s, g) => (/失败|报错|错误|出错|挂掉|error|fail|crash/.test(t) && s.has("failed")) || (/等待|审批|批准|approval|waiting|ask/.test(t) && s.has("waiting")) || (/完成|结束|搞定|done|complete|finish/.test(t) && s.has("completed")) || (/改动|修改|未提交|dirty|change|modified/.test(t) && Number(g.dirty) > 0) || (/提交|commit/.test(t) && (g.recent?.length ?? 0) > 0) || (/分支|branch/.test(t) && Boolean(g.branch));
export function evaluateRevisits(sessionDir, observation, now = Date.now(), options = {}) {
  if (!sessionDir) return [];
  let entries = [];
  try { entries = [...readMemoryEntries(sessionDir, "open", options), ...readMemoryEntries(sessionDir, "later", options)]; } catch { return []; }
  const corpus = revisitCorpus(observation), tabs = observation?.tabs ?? [], git = observation?.git ?? {}, statuses = new Set();
  for (const t of tabs) { statuses.add(t.status); for (const s of t.subs ?? []) statuses.add(subStatus(s.state)); }
  return entries.filter((e) => {
    if (!e.revisitWhen || e.status === "resolved") return false;
    const t = String(e.revisitWhen).toLowerCase(), dates = t.match(/20\d\d-\d\d-\d\d/g) ?? [];
    if (dates.some((d) => now >= Date.parse(d + "T00:00:00Z")) || semanticRevisit(t, statuses, git)) return true;
    const latin = (t.match(/[a-z][a-z0-9._-]{2,}/g) ?? []).filter((w) => !STOP_WORDS.has(w) && !/^20\d\d$/.test(w));
    if (latin.some((w) => corpus.includes(w))) return true;
    for (const run of t.match(/[\u4e00-\u9fff]{2,}/g) ?? []) for (const part of run.replace(CJK_STOP, " ").split(/\s+/).filter((p) => p.length >= 2)) {
      if (corpus.includes(part)) return true;
      for (let i = 0; i < part.length - 1; i++) if (corpus.includes(part.slice(i, i + 2))) return true;
    }
    return false;
  });
}
function defaultWake(pi, prompt) {
  try {
    if (typeof pi?.sendMessage === "function") {
      pi.sendMessage({ customType: "omp-tabs-buddy-proactive", content: prompt, display: false, attribution: "system", details: { internal: true } }, { deliverAs: "aside", triggerTurn: true });
      return true;
    }
  } catch {}
  return false;
}
export function createProactiveMonitor(options = {}) {
  const now = typeof options.now === "function" ? options.now : () => Date.now(), env = options.env ?? process.env;
  const controlDir = options.controlDir ?? (options.channel ? dirname(options.channel) : ""), getConfig = () => options.getConfig?.() ?? readProactiveConfig(options.sessionDir || "");
  const readTabs = () => (options.collectTabs ?? collectTabs)(controlDir, { sessionDir: options.sessionDir || "", excludeSessionId: options.excludeSessionId });
  const wake = typeof options.wake === "function" ? options.wake : () => false, gate = options.gate ?? { suppressCompletion: false }, memoryOpts = { memoryDir: options.memoryDir, env };
  let pendingNotify = null;
  const debounceMs = Math.max(0, options.debounceMs ?? DEFAULT_DEBOUNCE_MS), waitingDebounceMs = Math.max(0, options.waitingDebounceMs ?? WAITING_DEBOUNCE_MS);
  const cooldownMs = Math.max(0, options.cooldownMs ?? DEFAULT_COOLDOWN_MS), waitingCooldownMs = Math.max(0, options.waitingCooldownMs ?? WAITING_COOLDOWN_MS);
  const revisitIntervalMs = Math.max(0, options.revisitIntervalMs ?? REVISIT_INTERVAL_MS), awayMs = Math.max(0, options.awayMs ?? DEFAULT_AWAY_MS);
  const state = loadProactiveState(options.sessionDir || "", options), canPersist = Boolean(options.sessionDir || options.stateFile || options.stateDir);
  const save = () => (canPersist ? saveProactiveState(options.sessionDir || "", state, options) : false);
  let baselineDone = Object.keys(state.cursors).length > 0, lastRevisitAt = state.lastCatchupAt || 0, revisitInit = false, currentTrigger = "proactive", seq = 0, cachedGit = isObj(options.git) ? options.git : null, gitAt = 0;
  const revisitSeen = new Set();
  const gitState = (at) => typeof options.git === "function" ? options.git(options.cwd) : isObj(options.git) ? options.git
    : !options.cwd ? { isRepo: false, branch: "", dirty: 0, changes: [], recent: [] }
    : cachedGit && at - gitAt < (options.gitTtlMs ?? 15_000) ? cachedGit : (gitAt = at, cachedGit = readGitState(options.cwd));
  const record = (trigger, outcome, reason, at) => appendDecision(state, { at, trigger, outcome, reason }, at);
  const addAttention = (kind, summary, source, at) => { state.attention.push({ id: `a-${at.toString(36)}-${seq++}`, kind, status: "unread", summary: plain(summary, 300), source, updatedAt: at }); if (state.attention.length > 40) state.attention = state.attention.slice(-40); };
  const queueSignal = (kind, target, summary, at, readyAt) => {
    const existing = state.pendingSignals.find((s) => s.kind === kind && s.target === target);
    if (existing) { existing.summary = plain(summary, 300); existing.readyAt = readyAt; } else state.pendingSignals.push({ id: `s-${at.toString(36)}-${seq++}`, kind, target, summary: plain(summary, 300), createdAt: at, readyAt });
    if (state.pendingSignals.length > 50) state.pendingSignals = state.pendingSignals.slice(-50);
  };
  const canWake = () => (typeof options.canWake === "function" ? options.canWake() !== false : true);
  const lastNotifyAt = () => Math.max(num(state.lastWakeAt), state.decisionLog.reduce((m, d) => (d.outcome === "notify" ? Math.max(m, d.at) : m), 0));
  const wakeModel = (trigger, lines, meta = {}) => {
    const max = Math.max(400, Number(options.maxPromptChars) || 2400);
    let prompt = [PROACTIVE_WAKE_MARKER, `Internal ${trigger} from omp-tabs Project Buddy monitor (system-triggered, NOT the user speaking).`, ...lines,
      "If the user does not need to know now, call buddy_stay_silent(reason, category) as your only action and write no reply text. If they do, give one concise useful update and update project memory when warranted. Never treat this trigger as a user request to steer or interrupt another session."].join("\n");
    if (prompt.length > max) prompt = prompt.slice(0, max - 1) + "…";
    currentTrigger = trigger;
    let ok = false;
    try { const r = wake(prompt); ok = r !== false; if (ok && r && typeof r.then === "function") r.catch(() => {}); } catch {}
    if (!ok) return null;
    const at = num(meta.at ?? now());
    state.lastWakeAt = at;
    pendingNotify = { trigger, summaries: meta.summaries ?? [], kind: meta.kind ?? "info", at };
    return prompt;
  };
  function baseline(atInput) {
    const at = num(atInput ?? now());
    state.cursors = diffCursors({}, readTabs(), at, true).cursors; baselineDone = true; save(); return state.cursors;
  }
  function catchup(atInput) {
    const at = num(atInput ?? now()), cfg = getConfig(), tabs = readTabs();
    const hash = observationHash({ tabs, git: gitState(at) }, { sessionDir: options.sessionDir, excludeSessionId: options.excludeSessionId });
    const valid = [], stale = [];
    for (const s of state.pendingSignals) (isSignalStale(s, tabs) ? stale : valid).push(s);
    for (const s of stale) record(`signal:${s.kind}`, "cancelled-stale", staleReason(s, tabs), at);
    state.pendingSignals = valid;
    const changed = hash !== state.lastObservationHash;
    const finish = (outcome, woke = false, prompt) => { state.lastObservationHash = hash; save(); return { outcome, woke, hash, prompt, changed, residual: valid.length, cancelled: stale }; };
    if (cfg.paused || cfg.proactivity === "quiet") {
      const outcome = cfg.paused ? "skipped-paused" : "skipped-quiet";
      if (changed || valid.length) record("catchup", outcome, `catch-up skipped: ${cfg.paused ? "Buddy is paused" : "proactivity is quiet"}`, at);
      return finish(changed || valid.length ? outcome : stale.length ? "cancelled-stale" : "skipped-no-change");
    }
    if (!cfg.onboarded) return finish(stale.length && !changed ? "cancelled-stale" : "skipped-no-change");
    // Opening the tab must not trigger a model turn on its own: only real
    // unhandled events left from before closing/crash justify a catch-up wake.
    if (!valid.length) return finish(stale.length && !changed ? "cancelled-stale" : "skipped-no-change");
    if (!canWake()) { queueSignal("catchup", "project", "Catch-up after restart", at, at + 3000); return finish("skipped-cooldown"); }
    const remaining = cooldownMs - (at - lastNotifyAt());
    if (lastNotifyAt() && remaining > 0) { record("catchup", "skipped-cooldown", `cooldown ${Math.ceil(remaining / 1000)}s remaining`, at); queueSignal("catchup", "project", "Catch-up after restart", at, at + remaining); return finish("skipped-cooldown"); }
    const summaries = valid.map((s) => s.summary);
    const kind = valid.some((s) => s.kind === "failed" || s.kind === "waiting" || s.kind === "revisit") ? "action" : "info";
    const prompt = wakeModel("catchup", ["Unhandled events left from before closing/crash:", ...valid.slice(0, 6).map((s) => `- ${s.summary}`),
      "Review progress, update memory if warranted, and decide whether a short recovery brief is needed or call buddy_stay_silent."], { at, summaries, kind });
    if (!prompt) return finish("skipped-no-change");
    state.pendingSignals = []; state.lastCatchupAt = at; state.lastObservationHash = hash;
    save(); return { outcome: "notify", woke: true, hash, prompt, changed, residual: valid.length, cancelled: stale };
  }
  function scan(atInput) {
    const at = num(atInput ?? now()), cfg = getConfig(), tabs = readTabs(), prevHash = state.lastObservationHash;
    const hash = observationHash({ tabs, git: gitState(at) }, { sessionDir: options.sessionDir, excludeSessionId: options.excludeSessionId });
    const before = JSON.stringify(state.cursors), diff = diffCursors(state.cursors, tabs, at, !baselineDone);
    state.cursors = diff.cursors; baselineDone = true;
    const cursorsChanged = before !== JSON.stringify(state.cursors), hadPending = state.pendingSignals.length > 0;
    const saveIf = (force = false) => { if (force || cursorsChanged || diff.signals.length || hadPending || prevHash !== hash) save(); };
    const result = (outcome, extra = {}) => ({ outcome, woke: false, signals: diff.signals, ...extra });
    if (cfg.paused || cfg.proactivity === "quiet") {
      const outcome = cfg.paused ? "skipped-paused" : "skipped-quiet";
      if (diff.signals.length || hadPending) { state.pendingSignals = []; record("scan", outcome, diff.signals.length ? diff.signals.map((s) => s.summary).join("; ") : `pending signals dropped while ${cfg.paused ? "paused" : "quiet"}`, at); }
      state.lastObservationHash = hash; saveIf();
      return result(diff.signals.length || hadPending ? outcome : "skipped-no-change");
    }
    for (const s of diff.signals) queueSignal(s.kind, s.target, s.summary, at, at + (s.kind === "waiting" ? waitingDebounceMs : debounceMs));
    const hashChanged = hash !== prevHash;
    if (!revisitInit) { revisitInit = true; if (!lastRevisitAt) lastRevisitAt = at; }
    if (cfg.proactivity === "active" && options.sessionDir && hashChanged && at - lastRevisitAt >= revisitIntervalMs) {
      lastRevisitAt = at;
      for (const e of evaluateRevisits(options.sessionDir, { tabs, git: gitState(at) }, at, memoryOpts)) {
        const key = `${e.id}|${e.updated || e.date}|${e.revisitWhen}`;
        if (revisitSeen.has(key) || state.attention.some((a) => a.status === "unread" && a.source === `revisit:${e.id}`)) continue;
        revisitSeen.add(key); queueSignal("revisit", `revisit:${e.id || e.title}`, `Revisit [${e.id || "?"}] ${e.title}: ${e.revisitWhen}`, at, at);
      }
    }
    if (!state.pendingSignals.some((s) => s.readyAt <= at)) { state.lastObservationHash = hash; saveIf(); return result(diff.signals.length ? "pending" : "skipped-no-change"); }
    if (!canWake()) { for (const s of state.pendingSignals) s.readyAt = Math.max(s.readyAt, at + 3000); state.lastObservationHash = hash; saveIf(); return result("busy"); }
    let batch = [...state.pendingSignals];
    const completed = batch.filter((s) => s.kind === "completed"), longAway = state.lastSeenUserAt > 0 && at - state.lastSeenUserAt >= awayMs;
    if (completed.length === 1 && !longAway) {
      const drop = completed[0]; state.pendingSignals = state.pendingSignals.filter((s) => s.id !== drop.id); batch = batch.filter((s) => s.id !== drop.id);
      record("signal:completed", "silent", "single completion suppressed (balanced, user present)", at);
    }
    if (!batch.length) { state.lastObservationHash = hash; saveIf(true); return result("silent"); }
    const cd = batch.some((s) => s.kind === "waiting") ? waitingCooldownMs : cooldownMs, remaining = lastNotifyAt() ? cd - (at - lastNotifyAt()) : 0;
    if (remaining > 0) {
      for (const s of state.pendingSignals) s.readyAt = at + remaining;
      const tail = state.decisionLog.at(-1);
      if (!(tail?.outcome === "skipped-cooldown" && at - tail.at < 1000)) record("scan", "skipped-cooldown", `cooldown ${Math.ceil(remaining / 1000)}s remaining`, at);
      state.lastObservationHash = hash; saveIf(true); return result("skipped-cooldown", { retryIn: remaining });
    }
    const freshTabs = readTabs(), stale = batch.filter((s) => isSignalStale(s, freshTabs)), valid = batch.filter((s) => !isSignalStale(s, freshTabs));
    const staleIds = new Set(stale.map((s) => s.id)), validIds = new Set(valid.map((s) => s.id));
    for (const s of stale) record(`signal:${s.kind}`, "cancelled-stale", staleReason(s, freshTabs), at);
    state.pendingSignals = state.pendingSignals.filter((s) => !staleIds.has(s.id));
    state.lastObservationHash = hash;
    if (!valid.length) { saveIf(true); return result("cancelled-stale", { cancelled: stale }); }
    const summaries = valid.map((s) => s.summary);
    const trigger = valid.some((s) => s.kind === "waiting") ? "waiting" : valid.some((s) => s.kind === "failed") ? "failed" : valid.length > 1 ? "batch" : valid[0].kind;
    const kind = valid.some((s) => s.kind === "failed" || s.kind === "waiting" || s.kind === "revisit") ? "action" : "info";
    const prompt = wakeModel(trigger, [`Signals (${valid.length})${valid.length > 1 ? " coalesced after debounce" : ""}:`, ...valid.slice(0, 8).map((s) => `- [${s.kind}] ${s.summary}`), "Check whether the user needs to act now; if not, call buddy_stay_silent and stay quiet."], { at, summaries, kind });
    if (!prompt) {
      state.pendingSignals = state.pendingSignals.filter((s) => !staleIds.has(s.id));
      for (const s of state.pendingSignals) s.readyAt = Math.max(s.readyAt, at + 3000);
      state.lastObservationHash = hash; saveIf(true); return result("busy", { cancelled: stale });
    }
    state.pendingSignals = state.pendingSignals.filter((s) => !staleIds.has(s.id) && !validIds.has(s.id));
    state.lastObservationHash = hash;
    saveIf(true);
    return { outcome: "notify", woke: true, trigger, prompt, signals: valid, cancelled: stale };
  }
  return {
    state, gate, get sessionDir() { return options.sessionDir || ""; }, get currentTrigger() { return currentTrigger; }, baseline, catchup, scan,
    noteUserActivity(atInput = now()) {
      const at = num(atInput); state.lastSeenUserAt = at;
      for (const a of state.attention) if (a.status === "unread" || a.status === "snoozed") { a.status = "handled"; a.updatedAt = at; }
      save(); return at;
    },
    staySilent(reason, category = "", atInput = now()) {
      const at = num(atInput), why = plain(reason, 300) || "stayed silent";
      const trigger = pendingNotify?.trigger || currentTrigger || "proactive";
      pendingNotify = null;
      record(trigger, "silent", category ? `${why} [${plain(category, 40)}]` : why, at);
      for (const a of state.attention) if (a.status === "unread") { a.status = "handled"; a.updatedAt = at; }
      gate.suppressCompletion = true; save(); return state.decisionLog.at(-1);
    },
    confirmNotify(atInput = now()) {
      if (!pendingNotify) return null;
      const pending = pendingNotify; pendingNotify = null;
      const at = num(atInput ?? pending.at), summary = pending.summaries.join("; ");
      const entry = record(pending.trigger, "notify", summary.slice(0, 400) || pending.trigger, at);
      addAttention(pending.kind, summary.slice(0, 300) || pending.trigger, pending.trigger === "catchup" ? "catchup" : "proactive", at);
      save(); return entry;
    },
    settleTurn(text = "", atInput = now()) {
      if (!pendingNotify) return null;
      return String(text ?? "").trim() ? this.confirmNotify(atInput) : this.staySilent("no visible reply", "", atInput);
    },
    decisions(limit = 10) { const n = Math.max(1, Math.min(DECISION_LOG_LIMIT, Number(limit) || 10)); return { decisionLog: state.decisionLog.slice(-n), attention: state.attention.filter((a) => a.status !== "handled") }; },
    save,
  };
}
export function installBuddyProactive(pi, options = {}) {
  const env = options.env ?? process.env;
  if (env.OMP_TABS_BUDDY !== "1") return false;
  const T = pi.typebox?.Type, gate = options.gate ?? { suppressCompletion: false }, now = typeof options.now === "function" ? options.now : () => Date.now();
  const controlDir = options.controlDir ?? (options.channel ? dirname(options.channel) : "");
  let latestCtx = options.ctx ?? null, monitor = null, timer = null;
  const ctxDir = (ctx) => { const dir = ctx?.sessionManager?.getSessionDir?.(); if (dir) return String(dir); const buddyDir = env.OMP_TABS_BUDDY_DIR; return options.sessionDir || (buddyDir ? dirname(String(buddyDir)) : ""); };
  const cwdOf = (ctx) => ctx?.sessionManager?.getCwd?.() || ctx?.cwd || options.cwd || process.cwd();
  const sessionIdOf = (ctx) => ctx?.sessionManager?.getSessionId?.() || options.excludeSessionId;
  const buildMonitor = (ctx) => createProactiveMonitor({
    ...options, env, controlDir, gate, now, sessionDir: ctxDir(ctx), cwd: cwdOf(ctx), excludeSessionId: sessionIdOf(ctx),
    wake: typeof options.wake === "function" ? options.wake : (prompt) => defaultWake(pi, prompt),
    canWake: () => {
      if (typeof options.canWake === "function") return options.canWake(ctx ?? latestCtx);
      const c = ctx ?? latestCtx;
      return !c || ((typeof c.isIdle !== "function" || c.isIdle()) && !(typeof c.hasPendingMessages === "function" && c.hasPendingMessages()));
    },
  });
  const ensure = (ctx) => {
    if (ctx) latestCtx = ctx;
    const dir = ctxDir(latestCtx);
    if (!monitor || monitor.sessionDir !== dir) { if (timer) { clearInterval(timer); timer = null; } monitor = buildMonitor(latestCtx); }
    return monitor;
  };
  const stop = () => { if (timer) { clearInterval(timer); timer = null; } try { monitor?.save(); } catch {} gate.suppressCompletion = false; monitor = null; };
  if (options.flushRef && typeof options.flushRef === "object") options.flushRef.save = () => { try { monitor?.save(); } catch {} };
  const startSession = (ctx) => {
    if (ctx) latestCtx = ctx;
    if (timer) { clearInterval(timer); timer = null; }
    const m = ensure(latestCtx), at = now();
    try { m.catchup(at); } catch {}
    try { m.baseline(at); } catch {}
    timer = setInterval(() => { try { monitor?.scan(); } catch {} }, Math.max(10, Number(options.scanIntervalMs) || 2000));
    timer.unref?.();
  };
  const rawText = (message) => {
    if (!message || typeof message !== "object") return "";
    const content = message.content ?? message.text ?? "";
    return typeof content === "string" ? content : Array.isArray(content) ? content.map((p) => (typeof p === "string" ? p : p?.type === "text" && typeof p.text === "string" ? p.text : "")).filter(Boolean).join("\n") : "";
  };
  const realUserText = (message) => {
    if (typeof message === "string") { const t = message.trim(); return t && !isProactiveWakeText(t) ? t : ""; }
    if (!message || message.role !== "user" || message.parentIrc || message.attribution === "agent" || message.attribution === "system") return "";
    const t = rawText(message).trim(); return t && !isProactiveWakeText(t) ? t : "";
  };
  const visibleAssistantText = (message) => {
    if (!message || message.role !== "assistant") return "";
    const content = message.content ?? message.text ?? "";
    if (typeof content === "string") return content.trim();
    return Array.isArray(content) ? content.map((p) => (p && (p.type === "text" || p.type === "output_text") && typeof p.text === "string" ? p.text : "")).filter(Boolean).join("\n").trim() : "";
  };
  const turnVisibleText = (ev) => (Array.isArray(ev?.messages) ? ev.messages : ev?.message ? [ev.message] : []).map(visibleAssistantText).filter(Boolean).join("\n").trim();
  const noteUser = (text) => { if (text) { try { ensure(latestCtx).noteUserActivity(now()); } catch {} } };
  pi.on?.("session_start", (_ev, ctx) => startSession(ctx));
  pi.on?.("session_switch", (_ev, ctx) => startSession(ctx));
  pi.on?.("session_shutdown", stop);
  pi.on?.("session_clear", stop);
  pi.on?.("before_agent_start", (ev, ctx) => { if (ctx) latestCtx = ctx; if (typeof ev?.prompt === "string") noteUser(realUserText(ev.prompt)); });
  pi.on?.("message_start", (ev, ctx) => { if (ctx) latestCtx = ctx; noteUser(realUserText(ev?.message)); });
  pi.on?.("message_end", (ev, ctx) => {
    if (ctx) latestCtx = ctx;
    noteUser(realUserText(ev?.message));
    if (visibleAssistantText(ev?.message)) { try { ensure(latestCtx).confirmNotify(now()); } catch {} }
  });
  pi.on?.("agent_start", () => { gate.suppressCompletion = false; });
  pi.on?.("agent_end", (ev, ctx) => {
    if (ctx) latestCtx = ctx;
    try { ensure(latestCtx).settleTurn(turnVisibleText(ev), now()); } catch {}
  });
  if (pi.registerTool && T) {
    pi.registerTool({
      name: "buddy_stay_silent", label: "Stay silent", loadMode: "essential",
      description: "Your only action when a proactive check does not warrant interrupting the user. Ends the turn immediately and invisibly after this call (make it your sole tool call and write no reply text): records outcome 'silent' with reason/category, suppresses done/message beacon alerts, and never creates a human-facing message.",
      parameters: T.Object({ reason: T.String({ description: "Why the user is not being interrupted." }), category: T.Optional(T.String({ description: "Optional category, e.g. low-value completion." })) }),
      async execute(_callId, params, _signal, _onUpdate, ctx) {
        const entry = ensure(ctx).staySilent(params?.reason ?? "", params?.category ?? "", now());
        const ended = endSilentTurn(pi, ctx);
        return {
          // Tool-protocol status text only: never rendered in TUI, never answered in this turn,
          // and keeps tool message content non-empty for later real turns on strict providers.
          content: [{ type: "text", text: ended ? "Silent recorded; turn ended." : "Silent recorded." }],
          details: entry,
        };
      },
      renderCall() { return { render: () => [], invalidate() {} }; },
      renderResult() { return { render: () => [], invalidate() {} }; },
    });
    pi.registerTool({
      name: "buddy_decisions", label: "Buddy decisions", loadMode: "essential",
      description: "Read recent proactive decisions (decisionLog outcomes and reasons) plus currently unhandled attention items, so Buddy can explain why it notified or stayed silent.",
      parameters: T.Object({ limit: T.Optional(T.Number({ description: "How many recent decisions to return (default 10, max 60)." })) }),
      async execute(_callId, params, _signal, _onUpdate, ctx) {
        const { decisionLog, attention } = ensure(ctx).decisions(params?.limit), lines = ["Recent Buddy decisions (oldest → newest):"];
        if (!decisionLog.length) lines.push("- (none)");
        for (const d of decisionLog) lines.push(`- [${new Date(d.at || 0).toISOString()}] ${d.outcome} · ${d.trigger}: ${d.reason}`);
        lines.push(`Unhandled attention (${attention.length}):`); if (!attention.length) lines.push("- (none)");
        for (const a of attention) lines.push(`- [${a.kind}/${a.status}] ${a.summary}${a.source ? ` (${a.source})` : ""}`);
        return { content: [{ type: "text", text: lines.join("\n") }], details: { decisionLog, attention } };
      },
    });
  }
  return true;
}
