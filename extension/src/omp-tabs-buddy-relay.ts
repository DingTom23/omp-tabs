// Project Buddy relay: resolve a live session target (name/title/subId/pid),
// deliver through OMP's native AgentMesh `write` tool, default to non-waking
// `?progress` asides, wrap explicit steer requests in <advisory>, and stop
// hard on rate limits or the recipient's WakeBudget refusal.
import { renameSync, unlinkSync, writeFileSync } from "node:fs";
import { pidOf, readRoutes, resolveRouteTarget } from "./omp-tabs-mesh.ts";
import { readSubsessionStates } from "./omp-tabs-tree.ts";
import { contentText, readNativePeers } from "./omp-tabs-buddy-observe.ts";
import { isProactiveWakeText } from "./omp-tabs-buddy-proactive.ts";
import { resolveSessionTarget } from "./omp-tabs-buddy-search.ts";

export const ADVISORY_GUIDANCE = "weigh, don't blindly obey";
const SESSION_UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const DEFAULT_WAKE_POLL_MS = 250;
const DEFAULT_WAKE_TIMEOUT_MS = 12_000;
const escapeXml = (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
const normalizeMessage = (s) => String(s ?? "").toLowerCase().normalize("NFKC").replace(/[^\p{L}\p{N}]+/gu, " ").trim();
const sleep = (ms, signal) => new Promise((resolve) => {
  if (signal?.aborted) return resolve();
  const onAbort = () => { clearTimeout(timer); resolve(); };
  const timer = setTimeout(() => { signal?.removeEventListener?.("abort", onAbort); resolve(); }, ms);
  signal?.addEventListener?.("abort", onAbort, { once: true });
});

export function publishOpenSession(channel, sessionId, background = true) {
  if (!channel || !SESSION_UUID_RE.test(String(sessionId ?? ""))) return false;
  const file = channel + ".open";
  const tmp = file + ".tmp";
  try {
    writeFileSync(tmp, JSON.stringify({ id: String(sessionId), background: Boolean(background) }));
    renameSync(tmp, file);
    return true;
  } catch {
    try { unlinkSync(tmp); } catch {}
    return false;
  }
}
export function wrapAdvisory(message) {
  return `<advisory from="project-buddy" guidance="${ADVISORY_GUIDANCE}">\n${escapeXml(message)}\n</advisory>`;
}
export function explicitSteerRequested(prompt) {
  if (isProactiveWakeText(prompt)) return false;
  const text = String(prompt ?? "").normalize("NFKC").toLowerCase().trim();
  if (!text) return false;
  const veto = /(?:不要|不用|不必|无需|先别|别|勿).{0,8}(?:立刻|立即|马上|赶紧|打断|催促|steer|interrupt)|(?:don't|do not|never)\s+(?:steer|interrupt|immediately|right now)/i;
  if (!veto.test(text) && /(?:steer|interrupt|打断|立即|立刻|马上|赶紧|紧急|催促|直接提醒|直接告诉|immediately|right now|urgent)/i.test(text)) return true;
  const relay = /(?:告诉|转告|通知|传话|提醒|(?:跟|和|对).{0,40}(?:说|讲)|tell\b.{0,40}\b(?:to|that)|let\b.{0,40}\bknow)/i;
  const action = /(?:马上|立即|立刻|现在|赶紧|快点|抓紧|提醒|检查|核对|确认|停止|停下|停一下|暂停|继续|回来|处理|看一下|看下|查一下|查下|修复|改一下|改掉|注意|等我|先别|不要|别|停|改|查|now|check|stop|pause|continue|fix|remind|wait|come back)/i;
  return relay.test(text) && action.test(text);
}
function rawMessageText(message) {
  const content = message?.content ?? message?.text ?? "";
  return typeof content === "string" ? content : Array.isArray(content)
    ? content.map((p) => (typeof p === "string" ? p : p?.type === "text" && typeof p.text === "string" ? p.text : "")).filter(Boolean).join("\n") : "";
}
function messageUserText(message) {
  if (!message || message.role !== "user" || message.parentIrc || message.attribution === "agent" || message.attribution === "system") return "";
  const text = rawMessageText(message).trim();
  return text && !isProactiveWakeText(text) ? text : "";
}
function branchPromptState(ctx) {
  try {
    const branch = ctx?.sessionManager?.getBranch?.() ?? [];
    for (let i = branch.length - 1; i >= 0; i--) {
      const e = branch[i];
      const message = e?.type === "message" ? e.message : e?.role === "user" ? e : null;
      if (!message || message.role !== "user") continue;
      if (isProactiveWakeText(rawMessageText(message))) return { text: "", wake: true };
      const text = messageUserText(message);
      if (text) return { text, wake: false };
    }
  } catch {}
  return { text: "", wake: false };
}
function normalizeMode(mode) {
  const m = String(mode ?? "aside").trim().toLowerCase() || "aside";
  if (m !== "aside" && m !== "steer") return undefined;
  return m;
}

export function buildTargets(peers, sessionDir = "", sessions = []) {
  const states = sessionDir ? readSubsessionStates(sessionDir) : new Map();
  const titles = new Map((Array.isArray(sessions) ? sessions : []).map((s) => [s?.id, s?.title || s?.firstMessage || ""]));
  const out = [], seen = new Set();
  const add = (target) => {
    if (!target?.path || seen.has(target.path)) return;
    seen.add(target.path);
    out.push(target);
  };
  for (const peer of Array.isArray(peers) ? peers : []) {
    if (!peer || typeof peer !== "object") continue;
    const pid = Number(peer.pid) || pidOf(peer.pid);
    if (!pid) continue;
    const sessionId = String(peer.sessionId || "").trim();
    const state = sessionId ? states.get(sessionId) : undefined;
    const title = String(peer.title || titles.get(sessionId) || "").trim();
    const name = String(state?.name || title || (sessionId ? `session ${sessionId.slice(0, 8)}` : `pid ${pid}`)).slice(0, 120);
    add({
      pid, path: `agent://${pid}`, kind: "peer", name, title: title.slice(0, 160), sessionId,
      subId: state?.subId || "", status: String(peer.status || "unknown"), cwd: peer.cwd || peer.project || "",
    });
    for (const agent of Array.isArray(peer.agents) ? peer.agents : []) {
      if (!agent?.id) continue;
      add({
        pid, path: `agent://${pid}/${agent.id}`, kind: "subagent", name: String(agent.id), title: "",
        sessionId: "", subId: String(agent.id), status: String(agent.status || "unknown"), cwd: peer.cwd || peer.project || "",
      });
    }
  }
  return out;
}

function candidateList(candidates, empty = "(none)") {
  if (!candidates?.length) return `- ${empty}`;
  return candidates.slice(0, 8).map((t) => {
    const meta = [t.subId, t.sessionId ? t.sessionId.slice(0, 8) : "", t.pid ? `pid ${t.pid}` : ""].filter(Boolean).join(" · ");
    return `- ${t.name || t.title || t.path}${meta ? ` (${meta})` : ""}`;
  }).join("\n");
}

export function resolveRelayTarget(target, targets, options = {}) {
  const raw = String(target ?? "").trim();
  if (!raw) return { ok: false, reason: "not_found", candidates: [], message: "target is required." };
  const selfPid = options.selfPid ?? process.pid;
  const all = [];
  const seen = new Set();
  for (const t of Array.isArray(targets) ? targets : []) {
    if (!t?.path || seen.has(t.path)) continue;
    if (options.includeSelf !== true && Number(t.pid) === Number(selfPid)) continue;
    seen.add(t.path);
    all.push(t);
  }
  if (!all.length) return { ok: false, reason: "not_found", candidates: [], message: "No live peer sessions are reachable through AgentMesh." };
  const low = raw.toLowerCase();
  const cleaned = raw.replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0];
  const lowClean = cleaned.toLowerCase();
  if (/^\d+$/.test(cleaned)) {
    const main = all.find((t) => t.kind === "peer" && Number(t.pid) === Number(cleaned));
    if (main) return { ok: true, target: main };
  }
  const route = options.routes ? resolveRouteTarget(options.routes, raw, options.mainName || "main") : undefined;
  if (route?.pid) {
    const hit = all.find((t) => Number(t.pid) === Number(route.pid) && t.kind === "peer");
    if (hit) return { ok: true, target: hit };
  }
  const exact = all.filter((t) =>
    t.path.toLowerCase() === `agent://${lowClean}` || t.path.toLowerCase() === low ||
    (t.sessionId && t.sessionId.toLowerCase() === low) || (t.subId && t.subId.toLowerCase() === low) ||
    (t.name && t.name.toLowerCase() === low) || (t.title && t.title.toLowerCase() === low));
  let hits = exact;
  if (!hits.length) {
    hits = all.filter((t) => [t.name, t.title, t.subId, t.sessionId, t.path, `pid ${t.pid}`]
      .some((v) => v && String(v).toLowerCase().includes(low)));
  }
  if (hits.length === 1) return { ok: true, target: hits[0] };
  if (hits.length > 1) {
    return {
      ok: false, reason: "ambiguous", candidates: hits.slice(0, 8),
      message: `Ambiguous target "${raw}". Nothing was sent. Ask the user to choose one:\n${candidateList(hits)}`,
    };
  }
  return {
    ok: false, reason: "not_found", candidates: all.slice(0, 8),
    message: `No live session matches "${raw}". Nothing was sent. Known targets:\n${candidateList(all)}`,
  };
}

export function createRelayGuard(options = {}) {
  const maxPerTarget = Math.max(1, Number(options.maxPerTarget) || 3);
  const windowMs = Math.max(1000, Number(options.windowMs) || 60_000);
  const now = typeof options.now === "function" ? options.now : () => Date.now();
  const sent = new Map(), blocked = new Map();
  const keyOf = (t) => t?.path || String(t?.pid ?? "") || "unknown";
  const labelOf = (t) => t?.name || t?.title || keyOf(t);
  function check(target, message) {
    const key = keyOf(target), at = now(), label = labelOf(target);
    const until = blocked.get(key);
    if (until && until > at) {
      return { allowed: false, reason: "wake-budget", message: `Restricted: ${label} already refused delivery via WakeBudget. Stop retrying; wait for the user to engage that session.` };
    }
    if (until) blocked.delete(key);
    const rec = sent.get(key) ?? { times: [], text: "" };
    rec.times = rec.times.filter((t) => at - t < windowMs);
    const norm = normalizeMessage(message);
    if (rec.times.length && norm && norm === rec.text) {
      sent.set(key, rec);
      return { allowed: false, reason: "duplicate", message: `Duplicate message to ${label} suppressed. Do not send the same notice again.` };
    }
    if (rec.times.length >= maxPerTarget) {
      const retry = Math.max(0, windowMs - (at - rec.times[0]));
      sent.set(key, rec);
      return { allowed: false, reason: "rate-limit", message: `Restricted: already sent ${rec.times.length} messages to ${label} within ${Math.round(windowMs / 1000)}s. Stop retrying (wait ~${Math.ceil(retry / 1000)}s only if still needed).` };
    }
    return { allowed: true, key, rec, norm, target };
  }
  function record(handle) {
    if (!handle?.allowed) return false;
    handle.rec.times.push(now());
    handle.rec.text = handle.norm;
    sent.set(handle.key, handle.rec);
    return true;
  }
  function admit(target, message) {
    const res = check(target, message);
    if (res.allowed) record(res);
    return res;
  }
  const isWakeBudgetError = (error) => {
    const s = String(error?.message ?? error ?? "").toLowerCase();
    return /wake\s*budget|accepts at most \d+ messages|refused:.*accepts at most|rate[ -]?limit/.test(s);
  };
  return {
    check, record, admit, keyOf, isWakeBudgetError,
    markWakeBlocked(target, until) { const key = keyOf(target); blocked.set(key, Number(until) || now() + windowMs); },
    isBlocked(target) { const until = blocked.get(keyOf(target)); return Boolean(until && until > now()); },
    reset() { sent.clear(); blocked.clear(); },
  };
}

export async function sendNativeWrite(pi, ctx, path, content, signal) {
  const registry = pi?.pi?.AgentRegistry?.global?.();
  const entries = registry?.list?.() ?? [];
  const me = entries.find((e) => e?.id === "Main" && e?.session) ?? entries.find((e) => e?.session);
  const tool = me?.session?.getToolByName?.("write");
  if (!tool?.execute) throw Error("OMP native write tool is unavailable in this process");
  const callId = `omp-tabs-buddy-relay-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
  const result = await tool.execute(callId, { path, content }, signal, undefined, ctx);
  const text = contentText(result?.content).trim();
  if (result?.isError || /^(failed|refused)/i.test(text)) throw Error(text || "AgentMesh delivery failed");
  return text || "Delivered.";
}

export async function sendSessionMessage(options = {}) {
  const mode = normalizeMode(options.mode);
  if (!mode) return { ok: false, reason: "invalid-mode", message: 'mode must be "aside" (default) or "steer".' };
  const message = String(options.message ?? "").trim();
  if (!message) return { ok: false, reason: "empty", message: "message is required." };
  if (mode === "steer") {
    const prompt = typeof options.userPrompt === "string" ? options.userPrompt.trim() : "";
    if (options.explicitUserRequest === false || (prompt && !explicitSteerRequested(prompt))) {
      return { ok: false, reason: "steer-not-requested", message: 'Steer mode is only allowed when the user explicitly asks for an immediate reminder. Use mode "aside" by default.' };
    }
  }
  const initialTargets = options.targets ?? buildTargets(options.peers ?? [], options.sessionDir || "", options.sessions ?? []);
  let resolved = resolveRelayTarget(options.target, initialTargets, options);
  let woke = false;
  if (!resolved.ok && resolved.reason === "not_found") {
    const wakeSession = typeof options.wakeSession === "function"
      ? options.wakeSession
      : options.channel ? (id) => publishOpenSession(options.channel, id, true) : null;
    const hasCatalog = Array.isArray(options.sessions) || typeof options.loadSessions === "function";
    if (wakeSession && hasCatalog) {
      let catalog = [];
      try { catalog = Array.isArray(options.sessions) ? options.sessions : await options.loadSessions(); } catch {}
      const saved = resolveSessionTarget(options.target, catalog, { sessionDir: options.sessionDir, peers: options.peers });
      if (saved.reason === "ambiguous") {
        const list = (saved.candidates ?? []).slice(0, 8)
          .map((s) => `- ${s.title || s.name || s.id} (${[s.subId, s.id].filter(Boolean).join(" · ")})`).join("\n");
        return { ok: false, reason: "ambiguous", candidates: saved.candidates ?? [], message: `Ambiguous saved session "${options.target}". Nothing was woken or sent. Candidates:\n${list}` };
      }
      const sid = saved.ok ? String(saved.session?.id || "") : "";
      if (sid && SESSION_UUID_RE.test(sid) && sid !== options.excludeSessionId) {
        let opened = false;
        try { opened = (await wakeSession(sid)) !== false; } catch (err) {
          return { ok: false, reason: "wake-failed", sessionId: sid, message: `Could not wake session ${sid}: ${err instanceof Error ? err.message : String(err)}` };
        }
        if (!opened) return { ok: false, reason: "wake-failed", sessionId: sid, message: `Could not wake session ${sid} through the launcher channel.` };
        const pollMs = Math.max(10, Number(options.wakePollMs) || DEFAULT_WAKE_POLL_MS);
        const timeoutMs = Math.max(pollMs, Number(options.wakeTimeoutMs) || DEFAULT_WAKE_TIMEOUT_MS);
        const deadline = Date.now() + timeoutMs;
        const selfPid = options.selfPid ?? process.pid;
        const pollPeers = options.pollPeers ?? (async () => await (options.listPeers?.(options.ctx, options.signal, { allProjects: options.scope === "all" }) ?? readNativePeers(options.pi, options.ctx, options.signal, { allProjects: options.scope === "all" })));
        let found;
        while (!options.signal?.aborted) {
          let fresh = [];
          try { fresh = await pollPeers(); } catch {}
          const candidates = buildTargets(fresh, options.sessionDir || "", catalog);
          found = candidates.find((t) => t.kind === "peer" && t.sessionId === sid && Number(t.pid) !== Number(selfPid));
          if (found || Date.now() >= deadline) break;
          await sleep(Math.min(pollMs, Math.max(0, deadline - Date.now())), options.signal);
        }
        if (!found) {
          return { ok: false, reason: "wake-timeout", sessionId: sid, message: `Session ${saved.session?.title || sid} was requested to wake in the background, but did not join AgentMesh within ${Math.round(timeoutMs / 1000)}s. Do not retry blindly.` };
        }
        resolved = { ok: true, target: found };
        woke = true;
      }
    }
  }
  if (!resolved.ok) return resolved;
  const target = resolved.target;
  const guard = options.guard ?? createRelayGuard(options.guardOptions);
  const admitted = guard.admit(target, message);
  if (!admitted.allowed) return { ok: false, reason: admitted.reason, target, message: admitted.message };
  const path = mode === "steer" ? target.path : `${target.path}?progress`;
  const content = mode === "steer" ? wrapAdvisory(message) : message;
  const send = options.send ?? ((p, c, signal) => sendNativeWrite(options.pi, options.ctx, p, c, signal));
  try {
    const receipt = await send(path, content, options.signal);
    const text = typeof receipt === "string" ? receipt : contentText(receipt?.content) || "Delivered.";
    return {
      ok: true, target, mode, path, text, ...(woke ? { woke: true } : {}),
      message: `${woke ? `Woke ${target.name} in background and delivered` : `Delivered to ${target.name}`} via ${mode === "aside" ? "aside (?progress)" : "steer advisory"}: ${text}`,
    };
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error ?? "");
    if (guard.isWakeBudgetError(error) || guard.isWakeBudgetError(detail)) {
      guard.markWakeBlocked(target);
      return {
        ok: false, reason: "wake-budget", target, mode, path,
        message: `Restricted: ${target.name} refused delivery via WakeBudget (${detail}). Stop retrying; wait for the user to engage that session.`,
      };
    }
    return { ok: false, reason: "delivery-failed", target, mode, path, message: `Delivery to ${target.name} failed: ${detail}` };
  }
}

export function installBuddyRelay(pi, options = {}) {
  const env = options.env ?? process.env;
  if (env.OMP_TABS_BUDDY !== "1") return false;
  const T = pi.typebox?.Type;
  if (!pi.registerTool || !T) return false;
  const guard = options.guard ?? createRelayGuard(options.guardOptions);
  const routes = options.routes ?? readRoutes(process.env.OMP_TABS_CHILD_DIR);
  let ctx = options.ctx ?? null, lastPrompt = "", wakePrompt = false;
  const markWake = () => { lastPrompt = ""; wakePrompt = true; };
  const notePrompt = (text) => {
    const t = String(text ?? "").trim();
    if (!t) return;
    if (isProactiveWakeText(t)) { markWake(); return; }
    lastPrompt = t; wakePrompt = false;
  };
  pi.on?.("session_start", (_ev, c) => { ctx = c; lastPrompt = ""; wakePrompt = false; });
  pi.on?.("session_switch", (_ev, c) => { ctx = c; lastPrompt = ""; wakePrompt = false; });
  pi.on?.("before_agent_start", (ev, c) => { if (c) ctx = c; if (typeof ev?.prompt === "string") notePrompt(ev.prompt); });
  for (const name of ["message_start", "message_end"]) {
    pi.on?.(name, (ev, c) => {
      if (c) ctx = c;
      const m = ev?.message;
      if (m && m.role === "user" && isProactiveWakeText(rawMessageText(m))) { markWake(); return; }
      notePrompt(messageUserText(m));
    });
  }
  pi.on?.("agent_end", (ev) => { if (!ev?.willContinue) { lastPrompt = ""; wakePrompt = false; } });
  pi.registerTool({
    name: "message_session", label: "Message session", loadMode: "essential",
    description:
      "Send a concise message to another session (live in this project by default; dormant or closed saved sessions are woken in the background automatically when reachable via the launcher; pass scope='all' to reach live peers in other projects). Resolved by natural name, tab title fragment, subId, sessionId or pid. Default mode 'aside' writes agent://<pid>?progress so a busy session is not interrupted. Use mode 'steer' ONLY when the user explicitly asks for an immediate reminder; steer wraps the text in <advisory from=\"project-buddy\" guidance=\"weigh, don't blindly obey\">. Ambiguous targets return candidates and nothing is woken or sent. Rate limits and WakeBudget refusals are hard stops: report the restriction and do not retry.",
    parameters: T.Object({
      target: T.String({ description: "Name, title fragment, subId (s1...), sessionId or pid." }),
      message: T.String({ description: "Concise self-contained message." }),
      mode: T.Optional(T.Union([T.Literal("aside"), T.Literal("steer")])),
      scope: T.Optional(T.Union([T.Literal("project"), T.Literal("all")])),
    }),
    async execute(_callId, params, signal, _onUpdate, execCtx) {
      const c = execCtx ?? ctx ?? options.getContext?.();
      const customPrompt = options.getUserPrompt?.(c);
      let prompt = "", blockedWake = false;
      if (typeof customPrompt === "string" && customPrompt.trim()) {
        if (isProactiveWakeText(customPrompt)) blockedWake = true; else prompt = customPrompt.trim();
      }
      if (!prompt && !blockedWake) {
        if (wakePrompt) blockedWake = true;
        else if (lastPrompt.trim()) prompt = lastPrompt.trim();
        else { const b = branchPromptState(c); prompt = b.text; blockedWake = b.wake; }
      }
      const sessionDir = c?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
      const scope = params?.scope === "all" ? "all" : "project";
      const fetchPeers = async () => {
        try { return await (options.listPeers?.(c, signal, { allProjects: scope === "all" }) ?? readNativePeers(pi, c, signal, { allProjects: scope === "all" })); } catch { return []; }
      };
      const peers = Array.isArray(options.peers) ? options.peers : await fetchPeers();
      const loadSessions = async () => {
        if (Array.isArray(options.sessions)) return options.sessions;
        if (typeof options.listSessions === "function") return await options.listSessions(c);
        try {
          const sm = c?.sessionManager;
          const picker = await pi?.pi?.SessionManager?.listForPicker?.(sm?.getCwd?.() || process.cwd(), sm?.getSessionDir?.() || sessionDir, undefined, "repo");
          return picker ? await picker.complete : [];
        } catch { return []; }
      };
      const result = await sendSessionMessage({
        target: params?.target, message: params?.message, mode: params?.mode ?? "aside", scope,
        targets: options.targets, peers, sessionDir, sessions: options.sessions, loadSessions,
        channel: options.channel, wakeSession: options.wakeSession,
        wakePollMs: options.wakePollMs, wakeTimeoutMs: options.wakeTimeoutMs,
        pollPeers: options.pollPeers ?? fetchPeers, listPeers: options.listPeers,
        excludeSessionId: c?.sessionManager?.getSessionId?.() || options.excludeSessionId,
        selfPid: options.selfPid, guard, routes,
        pi, ctx: c, signal, send: options.send, userPrompt: prompt || undefined,
        explicitUserRequest: blockedWake ? false : undefined,
      });
      return { content: [{ type: "text", text: result.message }], details: result };
    },
  });
  return true;
}

export const installRelayTool = installBuddyRelay;
