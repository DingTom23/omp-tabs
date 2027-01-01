// Project Buddy cross-session search: views.ts active-branch reuse, CJK/English tokens, MMR and provenance.
import { readFileSync, statSync } from "node:fs";
import { readSubsessionStates } from "./omp-tabs-tree.ts";
import { parseSessionJsonl, readSessionFileWindow, sessionBranch } from "./omp-tabs-views.ts";
import { readNativePeers } from "./omp-tabs-buddy-observe.ts";
import { SESSION_UUID_RE, sessionTargetText } from "./omp-tabs-mesh.ts";
const MAX_MESSAGE_CHARS = 1800, MAX_EXCERPT = 220;
const SEARCH_FULL_BYTES = 16 * 1024 * 1024;
const SEARCH_TAIL_BYTES = 8 * 1024 * 1024;
const MAX_CACHED_SESSIONS = 64;
const SESSION_CACHE = new Map();
export function clearSearchCache() { SESSION_CACHE.clear(); }
const IRC_TYPES = new Set(["irc:incoming", "irc:autoreply", "irc:relay", "irc:workpool"]);
const oneLine = (v, max = 400) => String(v ?? "").replace(/\s+/g, " ").trim().slice(0, max);
const toMs = (v) => {
  const n = typeof v === "number" ? v : Number(v);
  if (Number.isFinite(n) && n > 0) return n < 1e11 ? n * 1000 : n;
  const t = Date.parse(String(v ?? ""));
  return Number.isFinite(t) && t > 0 ? t : 0;
};
const fmtDate = (ms) => (ms > 0 ? new Date(ms).toISOString().slice(0, 10) : "");
const contentText = (content) => typeof content === "string" ? content : Array.isArray(content)
  ? content.map((p) => (typeof p === "string" ? p : p?.type === "text" && typeof p.text === "string" ? p.text : "")).filter(Boolean).join("\n") : "";
export function cleanSearchText(text, max = MAX_MESSAGE_CHARS) {
  const s = String(text ?? "").replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "").replace(/\r\n?/g, "\n")
    .replace(/data:[\w/+.-]+;base64,[A-Za-z0-9+/=]{40,}/gi, "[base64 omitted]")
    .replace(/[A-Za-z0-9+/]{120,}={0,2}/g, "[long data omitted]").replace(/\n{3,}/g, "\n\n").trim();
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}
export function classifyMessage(message) {
  if (!message || typeof message !== "object") return { source: "system", origin: "system injected" };
  const role = message.role, type = String(message.customType || "");
  if (role === "user") {
    if (message.parentIrc || message.attribution === "agent") return { source: "agent", origin: "peer message" };
    return message.attribution === "system" ? { source: "system", origin: "system injected" } : { source: "user", origin: "user" };
  }
  if (role === "assistant") return { source: "agent", origin: "assistant" };
  if (role === "compactionSummary" || role === "branchSummary") return { source: "system", origin: "summary" };
  if (IRC_TYPES.has(type) || type.includes("subsession-message") || type.includes("irc:")) return { source: "agent", origin: "agent report" };
  if (type === "advisor") return { source: "agent", origin: "advisor suggestion" };
  if (type === "handoff") return { source: "system", origin: "handoff context" };
  if (type.includes("watch") || type === "async-notify" || type === "launch-completion") return { source: "system", origin: "system notification" };
  if (message.attribution === "user") return { source: "user", origin: "user" };
  return { source: "system", origin: "system injected" };
}
export const classifyMessageSource = (message) => classifyMessage(message).source;
function messageText(m) {
  if (m.role === "compactionSummary" || m.role === "branchSummary") return m.summary || "";
  if (m.role === "custom" || m.customType) {
    const d = m.details && typeof m.details === "object" ? m.details : {};
    if (m.customType === "advisor" && Array.isArray(d.notes)) {
      return d.notes.map((n) => `[${n?.severity || "note"}] ${n?.note ?? n?.message ?? n?.text ?? ""}`).join("\n") || contentText(m.content);
    }
    if (m.customType === "async-notify" && Array.isArray(d.reports)) {
      return d.reports.flatMap((r) => (Array.isArray(r?.lines) ? r.lines : [])).join("\n") || contentText(m.content);
    }
    return d.text ?? d.message ?? d.body ?? contentText(m.content);
  }
  return contentText(m.content);
}
function extractMessages(branch, meta = {}) {
  const out = [];
  branch.forEach((m, idx) => {
    if (!m || typeof m !== "object" || m.role === "toolResult" || m.role === "bashExecution" || m.role === "pythonExecution") return;
    const text = cleanSearchText(messageText(m));
    if (!text) return;
    out.push({ turn: idx + 1, ts: toMs(m.timestamp ?? m.time ?? meta.modified), ...classifyMessage(m), text, rawRole: m.role });
  });
  return out;
}
export function tokenize(text) {
  const norm = String(text ?? "").normalize("NFKC").toLowerCase(), out = [];
  for (const m of norm.matchAll(/[a-z0-9_]+/g)) if (m[0].length >= 2 || /^\d+$/.test(m[0])) out.push(m[0]);
  for (const m of norm.matchAll(/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]+/gu)) {
    const chars = [...m[0]];
    if (chars.length === 1) out.push(chars[0]);
    else for (let i = 0; i < chars.length - 1; i++) out.push(chars[i] + chars[i + 1]);
  }
  return out;
}
const freq = (tokens) => tokens.reduce((map, t) => map.set(t, (map.get(t) || 0) + 1), new Map());
function prepareItem(item) {
  const textNorm = item.text.normalize("NFKC").toLowerCase();
  return { ...item, tf: freq(tokenize(item.text)), titleTf: freq(tokenize(item.title)), excerptNorm: textNorm.slice(0, 300),
    textNorm, titleNorm: String(item.title || "").normalize("NFKC").toLowerCase() };
}
function scoreItem(item, qTokens, qRaw) {
  let score = 0;
  for (const t of new Set(qTokens)) {
    const tf = item.tf.get(t) || 0, titleHits = item.titleTf.get(t) || 0;
    if (tf || titleHits) score += Math.log(1 + tf) + titleHits * 1.8 + 0.6;
  }
  const norm = qRaw.normalize("NFKC").toLowerCase().trim();
  return score + (norm && item.textNorm.includes(norm) ? 4 : 0) + (norm && item.titleNorm.includes(norm) ? 5 : 0);
}
function excerptFor(text, query, maxLen = MAX_EXCERPT) {
  const one = String(text || "").replace(/\s+/g, " ").trim();
  if (one.length <= maxLen) return one;
  const low = one.toLowerCase();
  let at = -1;
  for (const t of tokenize(query).sort((a, b) => b.length - a.length)) {
    const i = low.indexOf(t);
    if (i >= 0 && (at < 0 || i < at)) at = i;
  }
  if (at < 0) return one.slice(0, maxLen - 1) + "…";
  const start = Math.max(0, at - Math.floor(maxLen / 3)), end = Math.min(one.length, start + maxLen);
  return (start > 0 ? "…" : "") + one.slice(start, end).trim() + (end < one.length ? "…" : "");
}
const jaccard = (a, b) => {
  if (!a.size || !b.size) return 0;
  let inter = 0;
  for (const x of a) if (b.has(x)) inter++;
  return inter / (a.size + b.size - inter);
};
export function mmrSelect(candidates, limit, lambda = 0.72) {
  const pool = candidates.slice(), picked = [];
  while (pool.length && picked.length < limit) {
    let best = 0, bestVal = -Infinity;
    for (let i = 0; i < pool.length; i++) {
      const sim = picked.reduce((m, p) => Math.max(m, jaccard(pool[i].tokenSet, p.tokenSet)), 0);
      const val = lambda * pool[i].score - (1 - lambda) * sim;
      if (val > bestVal) { bestVal = val; best = i; }
    }
    const [pick] = pool.splice(best, 1);
    if (!picked.some((p) => jaccard(pick.tokenSet, p.tokenSet) > 0.82 || (pick.excerptNorm && pick.excerptNorm === p.excerptNorm))) picked.push(pick);
  }
  return picked;
}
async function loadCatalog(options, ctx) {
  if (Array.isArray(options.sessions)) return options.sessions;
  if (typeof options.listSessions === "function") return await options.listSessions(ctx);
  try {
    const sm = (ctx ?? options.ctx)?.sessionManager;
    const picker = await options.pi?.pi?.SessionManager?.listForPicker?.(
      sm?.getCwd?.() || options.cwd || process.cwd(), sm?.getSessionDir?.() || options.sessionDir, undefined, "repo");
    return picker ? await picker.complete : [];
  } catch { return []; }
}
async function loadEntries(path, options) {
  if (typeof options.loadEntries === "function") {
    const res = await options.loadEntries(path);
    return Array.isArray(res) ? res : res?.entries;
  }
  if (options.pi?.pi?.loadSessionFile) {
    const res = await options.pi.pi.loadSessionFile(path, undefined, { throwIfMissing: true });
    return Array.isArray(res) ? res : (res?.entries ?? []);
  }
  return parseSessionJsonl(readFileSync(path, "utf8"));
}
function sessionTitle(session, entries) {
  const explicit = oneLine(session.title || session.firstMessage || entries[0]?.title || "", 100);
  if (explicit) return explicit;
  const titleEntry = entries.find((e) => e?.type === "title" && e.title);
  if (titleEntry) return oneLine(titleEntry.title, 100);
  const first = entries.find((e) => e?.type === "message" && e.message?.role === "user");
  return oneLine(first ? contentText(first.message.content) : "", 100) || session.id || "untitled";
}
async function loadSession(session, options = {}) {
  if (!session || !session.path) return undefined;
  const customLoader = typeof options.loadEntries === "function";
  let entries, branch, truncated = false, cacheKey = "";
  if (!customLoader) {
    let st;
    try { st = statSync(session.path); } catch { st = null; }
    if (st) {
      cacheKey = `${session.path}\0${st.size}:${st.mtimeMs}\0${session.title || ""}\0${session.firstMessage || ""}\0${options.maxFullBytes ?? ""}:${options.tailBytes ?? ""}`;
      const hit = SESSION_CACHE.get(cacheKey);
      if (hit) {
        SESSION_CACHE.delete(cacheKey);
        SESSION_CACHE.set(cacheKey, hit);
        return hit;
      }
      try {
        const win = readSessionFileWindow(session.path, session.id, {
          maxFullBytes: options.maxFullBytes ?? SEARCH_FULL_BYTES,
          tailBytes: options.tailBytes ?? SEARCH_TAIL_BYTES,
          stripToolBodies: true,
          stripExecBodies: true,
        });
        entries = win.entries;
        truncated = win.truncated;
      } catch {
        entries = undefined;
      }
    }
  }
  if (!Array.isArray(entries)) {
    try { entries = await loadEntries(session.path, options); } catch { return undefined; }
    truncated = false;
  }
  if (!Array.isArray(entries) || !entries.length || entries[0]?.type !== "session" || !entries[0].id) return undefined;
  if (session.id && session.id !== entries[0].id) return undefined;
  try { branch = sessionBranch(entries, entries[0].id); } catch { return undefined; }
  const title = sessionTitle(session, entries), messages = extractMessages(branch, { modified: session.modified });
  const ts = Math.max(toMs(session.modified), toMs(entries[0]?.timestamp), ...messages.map((m) => m.ts)), date = fmtDate(ts);
  const items = messages.map((m) => ({ ...m, sessionId: entries[0].id, title, sessionTitle: title, date, path: session.path }));
  const prepared = items.map((raw) => withTokens(prepareItem(raw)));
  const record = { id: entries[0].id, title, date, ts, path: session.path, truncated, items, prepared };
  if (cacheKey) {
    if (SESSION_CACHE.size >= MAX_CACHED_SESSIONS) SESSION_CACHE.delete(SESSION_CACHE.keys().next().value);
    SESSION_CACHE.set(cacheKey, record);
  }
  return record;
}
const makeResult = (item, query, score) => ({
  sessionId: item.sessionId, title: item.title, sessionTitle: item.title, date: item.date, ts: item.ts, turn: item.turn,
  locator: `${item.sessionId}#${item.turn}`, source: item.source, origin: item.origin, excerpt: excerptFor(item.text, query), score,
});
const withTokens = (item) => ({ ...item, tokenSet: new Set(item.tf.keys()) });
export function formatSearchResults(results, en = true) {
  if (!Array.isArray(results) || !results.length) return en ? "No matching session messages." : "没有匹配的会话消息。";
  return results.map((r) => `[${r.date || "?"}] ${oneLine(r.title || r.sessionId, 80)} (${r.locator} · ${sourceLabel(r)})\n  ${r.excerpt}`).join("\n");
}
export async function searchSessions(query, options = {}) {
  const mode = String(options.mode || "discovery").toLowerCase();
  if (!["discovery", "session", "browse"].includes(mode)) throw Error(`Unknown search mode "${options.mode}"`);
  const limit = Math.min(20, Math.max(1, Number(options.limit) || 6));
  const q = String(query ?? "").trim();
  const ctx = options.ctx;
  const sessionId = String(options.sessionId || (mode === "session" ? ctx?.sessionManager?.getSessionId?.() : "") || "").trim();
  if (mode === "session" && !sessionId) throw Error("sessionId is required for session mode");
  let catalog = await loadCatalog(options, ctx);
  if (sessionId) catalog = catalog.filter((s) => s.id === sessionId || s.sessionId === sessionId);
  if (mode === "browse" && !q) {
    const ordered = catalog.slice().sort((a, b) => {
      const ma = toMs(a.modified), mb = toMs(b.modified);
      if ((ma === 0) !== (mb === 0)) return ma === 0 ? -1 : 1;
      return mb - ma;
    });
    const rows = [];
    const minInspect = Math.max(limit * 2, limit + 4);
    let inspected = 0;
    for (const s of ordered) {
      const mod = toMs(s.modified);
      if (inspected >= minInspect && rows.length >= limit && mod > 0) {
        const sortedTop = rows.map((r) => r.ts).sort((a, b) => b - a);
        const lowestTopTs = sortedTop[limit - 1];
        if (mod < lowestTopTs) break;
      }
      const one = await loadSession(s, options);
      inspected++;
      if (!one) continue;
      const latest = [...one.prepared].reverse().find((m) => m.source !== "system") || one.prepared.at(-1);
      if (latest) rows.push({ ...latest, score: 0 });
    }
    rows.sort((a, b) => b.ts - a.ts || b.turn - a.turn);
    return rows.slice(0, limit).map((item) => makeResult(item, "", 0));
  }
  if (!q) return [];
  const qTokens = tokenize(q);
  if (!qTokens.length) return [];
  const loaded = [];
  for (const s of catalog) { const one = await loadSession(s, options); if (one) loaded.push(one); }
  let scored = [];
  for (const s of loaded) {
    for (const item of s.prepared) {
      const score = scoreItem(item, qTokens, q);
      if (score > 0) scored.push({ ...item, score });
    }
  }
  if (mode === "browse") {
    scored.sort((a, b) => b.ts - a.ts || b.score - a.score);
    return scored.slice(0, limit).map((item) => makeResult(item, q, item.score));
  }
  scored.sort((a, b) => b.score - a.score || b.ts - a.ts);
  return mmrSelect(scored.slice(0, Math.max(limit * 5, 25)), limit).map((item) => makeResult(item, q, item.score));
}
const candidateLabel = (s) => `- ${oneLine(s.title || s.name || s.id, 80)} (${[s.id || s.sessionId, s.subId, s.pid && `pid ${s.pid}`].filter(Boolean).join(" · ")})`;
function uniqueSessions(list) {
  const seen = new Set();
  return list.filter((s) => { const key = s.id || s.path || s.title; return key && !seen.has(key) && seen.add(key); });
}
export function resolveSessionTarget(target, catalog, options = {}) {
  const raw = sessionTargetText(target);
  if (!raw) return { ok: false, reason: "not_found", candidates: [] };
  const low = raw.toLowerCase(), list = (catalog ?? []).map((s) => ({ ...s, sessionId: s.id }));
  const subs = options.subsessions ?? (options.sessionDir ? readSubsessionStates(options.sessionDir) : new Map());
  if (subs instanceof Map) {
    for (const [sid, state] of subs) {
      let entry = list.find((s) => s.id === sid);
      if (!entry) { entry = { id: sid, sessionId: sid, path: "", title: state.name || sid }; list.push(entry); }
      entry.subId = entry.subId || state.subId; entry.name = entry.name || state.name; entry.parentId = state.parentId;
    }
  }
  if (SESSION_UUID_RE.test(raw)) {
    const session = list.find((s) => s.id.toLowerCase() === low);
    return session ? { ok: true, session } : { ok: false, reason: "not_found", candidates: list.slice(0, 8) };
  }
  const peers = Array.isArray(options.peers) ? options.peers : [];
  const cleaned = raw.replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0];
  if (/^\d+$/.test(cleaned)) {
    const peer = peers.find((p) => Number(p.pid) === Number(cleaned));
    if (peer) {
      const hit = list.find((s) => (peer.sessionId && s.id === peer.sessionId) || (peer.sessionFile && s.path === peer.sessionFile))
        || { id: peer.sessionId || `pid:${peer.pid}`, sessionId: peer.sessionId || "", path: peer.sessionFile || "", title: peer.title || "", pid: Number(peer.pid) };
      if (peer.title && !hit.title) hit.title = peer.title;
      return { ok: true, session: hit };
    }
  }
  let hits = uniqueSessions(list.filter((s) =>
    s.id.toLowerCase() === low || (s.subId && s.subId.toLowerCase() === low) ||
    (s.name && s.name.toLowerCase() === low) || (s.title || "").toLowerCase() === low || (s.firstMessage || "").toLowerCase() === low));
  if (!hits.length) hits = uniqueSessions(list.filter((s) => [s.id, s.subId, s.name, s.title, s.firstMessage].some((v) => v && String(v).toLowerCase().includes(low))));
  if (hits.length === 1) return { ok: true, session: hits[0] };
  if (hits.length > 1) return { ok: false, reason: "ambiguous", candidates: hits.slice(0, 8) };
  return { ok: false, reason: "not_found", candidates: list.slice(0, 8) };
}
export function sourceLabel(item) {
  if (item.source === "user") return "USER";
  if (item.source === "system") return `SYSTEM (${item.origin || "injected"})`;
  if (item.origin === "advisor suggestion") return "AGENT (advisor suggestion — not a user decision)";
  if (item.origin === "assistant") return "AGENT (assistant)";
  if (item.origin === "agent report") return "AGENT REPORT";
  return `AGENT (${item.origin || "agent"})`;
}
export async function readSession(target, options = {}) {
  const ctx = options.ctx;
  const catalog = await loadCatalog(options, ctx);
  const resolved = resolveSessionTarget(target, catalog, options);
  if (!resolved.ok) {
    const en = options.en !== false;
    const head = resolved.reason === "ambiguous"
      ? (en ? `Ambiguous session "${target}". Candidates:` : `会话目标「${target}」不唯一，候选：`)
      : (en ? `No saved session matches "${target}". Known sessions:` : `找不到会话「${target}」。已知会话：`);
    const lines = resolved.candidates?.length ? resolved.candidates.map(candidateLabel) : [en ? "- (none)" : "- （无）"];
    return [head, ...lines].join("\n");
  }
  const session = resolved.session;
  const loaded = await loadSession(session, options);
  if (!loaded) {
    return `Could not read session "${session.title || session.id}": no readable or valid session file.`;
  }
  const { id, title, items, prepared, truncated } = loaded;
  const date = loaded.date || fmtDate(toMs(session.modified));
  const en = options.en !== false;
  const tailNote = truncated ? (en ? " · recent tail only" : " · 仅近期片段") : "";
  const lines = [`Session: ${oneLine(title, 100)} · ${id}${date ? ` · ${date}` : ""}${tailNote}`];
  if (!items.length) return [...lines, "(no visible messages)"].join("\n");
  lines.push("Source key: USER = user's own words; SYSTEM = injected; AGENT = assistant/report/advisor (not a user decision).");
  const turns = Number.isFinite(Number(options.turns)) ? Math.max(1, Math.min(50, Math.trunc(Number(options.turns)))) : null;
  const around = Number.isFinite(Number(options.aroundTurn)) ? Math.trunc(Number(options.aroundTurn)) : null;
  const query = String(options.query ?? "").trim();
  let window;
  if (around !== null) {
    const radius = turns ?? 2;
    let center = items.find((m) => m.turn === around);
    if (!center) center = items.reduce((best, m) => (!best || Math.abs(m.turn - around) < Math.abs(best.turn - around) ? m : best), null);
    window = items.filter((m) => Math.abs(m.turn - center.turn) <= radius);
  } else if (query) {
    const qTokens = tokenize(query);
    let best, bestScore = 0;
    for (const item of prepared) {
      const score = scoreItem(item, qTokens, query);
      if (score > bestScore) { best = item; bestScore = score; }
    }
    if (!best) return [...lines, `No message matches "${oneLine(query, 80)}".`].join("\n");
    const radius = turns ?? 2;
    window = items.filter((m) => Math.abs(m.turn - best.turn) <= radius);
  } else {
    window = items.slice(-(turns ?? 6));
  }
  for (const m of window) {
    const date = fmtDate(m.ts), time = m.ts ? new Date(m.ts).toISOString().slice(11, 16) : "";
    lines.push(`#${m.turn} [${sourceLabel(m)}]${date ? ` ${date}${time ? " " + time : ""}` : ""}: ${cleanSearchText(m.text, 1200)}`);
  }
  return lines.join("\n");
}
export function installBuddySearch(pi, options = {}) {
  const env = options.env ?? process.env;
  if (env.OMP_TABS_BUDDY !== "1") return false;
  const T = pi.typebox?.Type;
  if (!pi.registerTool || !T) return false;
  const en = env.OMP_TABS_LANG !== "zh";
  const baseOptions = (ctx, signal) => ({ ...options, pi, ctx: ctx ?? options.getContext?.(), signal, en,
    sessions: options.sessions, loadEntries: options.loadEntries, listSessions: options.listSessions,
    sessionDir: ctx?.sessionManager?.getSessionDir?.() || options.sessionDir });
  const tool = (name, label, description, parameters, run) => pi.registerTool({
    name, label, loadMode: "essential", description, parameters,
    async execute(_callId, params, signal, _onUpdate, ctx) {
      const result = await run(params ?? {}, baseOptions(ctx, signal));
      return { content: [{ type: "text", text: typeof result === "string" ? result : formatSearchResults(result, en) }], details: result };
    },
  });
  tool("search_sessions", "Search sessions",
    "Search this project's saved session history (active branch only, tool output/base64 filtered) by mixed Chinese/English query. Modes: discovery (all sessions, default), session (requires sessionId), browse (recent by time). Returns compact excerpts with date, title and locator sessionId#turn. Use read_session to inspect context.",
    T.Object({
      query: T.String({ description: "Search terms; empty string is allowed in browse mode." }),
      sessionId: T.Optional(T.String({ description: "Restrict to one session id." })),
      limit: T.Optional(T.Number({ description: "Maximum results (default 6)." })),
      mode: T.Optional(T.Union([T.Literal("discovery"), T.Literal("session"), T.Literal("browse")])),
    }),
    (p, o) => searchSessions(p.query ?? "", { ...o, sessionId: p.sessionId, limit: p.limit, mode: p.mode || "discovery" }));
  tool("read_session", "Read session",
    "Close-read one session by name/title fragment, pid, subId or sessionId. Returns recent turns, or context around aroundTurn (scroll), or around the best query match. Every line is labeled USER (user's own words), SYSTEM (injected), or AGENT (assistant/report/advisor — never a user decision). Ambiguous targets return candidates instead of guessing.",
    T.Object({
      target: T.String({ description: "Session title/name fragment, pid, subId (s1...), or sessionId." }),
      turns: T.Optional(T.Number({ description: "Number of recent turns or radius around aroundTurn/query." })),
      aroundTurn: T.Optional(T.Number({ description: "Message turn number (sessionId#turn) to center context on." })),
      query: T.Optional(T.String({ description: "Find the best matching message and show surrounding context." })),
    }),
    async (p, o) => {
      let peers = o.peers;
      if (!Array.isArray(peers)) { try { peers = await (options.listPeers?.(o.ctx, o.signal) ?? readNativePeers(pi, o.ctx, o.signal)); } catch { peers = []; } }
      return readSession(p.target, { ...o, peers, turns: p.turns, aroundTurn: p.aroundTurn, query: p.query });
    });
  return true;
}
export const installSearchTools = installBuddySearch;
