// Project Buddy relay: resolve a live session target (name/title/subId/pid),
// deliver through OMP's native AgentMesh `write` tool, default to non-waking
// `?progress` asides, wrap explicit steer requests in <advisory>, and stop
// hard on rate limits or the recipient's WakeBudget refusal.
import { randomUUID } from "node:crypto";
import { readFileSync, readdirSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { SESSION_UUID_RE, folderKey, folderOf, parseScopedTarget, pidOf, readRoutes, readWindowRoster, resolveRouteTarget, sessionTargetText } from "./omp-tabs-mesh.ts";
import { readSubsessionStates } from "./omp-tabs-tree.ts";
import { contentText, getLastNativePeersError, readNativePeers } from "./omp-tabs-buddy-observe.ts";
import { isProactiveWakeText } from "./omp-tabs-buddy-proactive.ts";
import { resolveSessionTarget } from "./omp-tabs-buddy-search.ts";
import { EFFORT_NAMES, splitModelSelector } from "./omp-tabs-subsessions.ts";

export const ADVISORY_GUIDANCE = "weigh, don't blindly obey";
const DEFAULT_WAKE_POLL_MS = 250;
const DEFAULT_WAKE_TIMEOUT_MS = 12_000;
const DEFAULT_CREATE_POLL_MS = 250;
const DEFAULT_CREATE_TIMEOUT_MS = 25_000;
const DEFAULT_CREATE_DELIVERY_TIMEOUT_MS = 15_000;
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
  // Negation only counts when it governs the relay/steer verb ("不要马上告诉
  // Worker 停", "don't tell Worker to stop"), not when it appears inside the
  // message to relay ("传话给 Worker：先别改代码").
  const vetoZh = /(?:不要|不用|不必|无需|不需要|没必要|先别|暂时别|千万别|(?<![特区告分类型个离识])别|勿)\s*(?:马上|立即|立刻|先|再|急着|着急|随便|直接|赶紧)?\s*.{0,12}?(?:告诉|转告|通知|传话|提醒|让|叫|steer|interrupt|打断|催促|催)/;
  const vetoEn = /(?:don'?t|do not|never|no need to|avoid|stop)\s+(?:[a-z]+\s+){0,6}(?:tell|steer|interrupt|message|notify|remind|wake|disturb)\b/i;
  if (vetoZh.test(text) || vetoEn.test(text)) return false;
  // First-person relays ("告诉我…", "tell me…") are questions/statements about
  // the user, not requests to steer another session.
  const body = text
    .replace(/(?:告诉|转告|通知|提醒|传话给)\s*我/g, " ")
    .replace(/(?:跟|和|对)\s*我\s*(?:说|讲)/g, " ")
    .replace(/\b(?:tell|remind|notify|message|ask)\s+me\b/gi, " ");
  const explicit = /(?:steer|interrupt|打断|催促)/i.test(body);
  const tone = /(?:请|麻烦|帮|please|could you|can you|立刻|立即|马上|赶紧|right now|urgent|紧急)/i.test(text);
  if (explicit && tone) return true;
  const relay = /(?:告诉|转告|通知|传话|提醒|(?:跟|和|对).{0,40}(?:说|讲)|tell\b.{0,40}\b(?:to|that)|remind\b.{0,40}\bto\b|let\b.{0,40}\bknow)/i;
  const action = /(?:检查|核对|确认|停止|停下|停一下|暂停|继续|回来|处理|看一下|看下|查一下|查下|修复|改代码|改一下|改掉|注意|等我|动手|重启|关闭|打开|check|stop|pause|continue|fix|remind|wait|come back)/i;
  return relay.test(body) && action.test(body);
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

export function buildTargets(peers, sessionDir = "", sessions = [], roster = undefined) {
  const states = sessionDir ? readSubsessionStates(sessionDir) : new Map();
  const titles = new Map((Array.isArray(sessions) ? sessions : []).map((s) => [s?.id, s?.title || s?.firstMessage || ""]));
  const rosterTabs = Array.isArray(roster?.tabs) ? roster.tabs : [];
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
    const rTab = rosterTabs.find((r) => (sessionId && r.id && r.id === sessionId) || (r.pid && Number(r.pid) === pid));
    const title = String(peer.title || titles.get(sessionId) || rTab?.title || "").trim();
    const customName = String(rTab?.name || "").trim();
    const name = String(state?.name || customName || title || (sessionId ? `session ${sessionId.slice(0, 8)}` : `pid ${pid}`)).slice(0, 120);
    const cwd = peer.cwd || peer.project || "";
    add({
      pid, path: `agent://${pid}`, kind: "peer", name, title: title.slice(0, 160), sessionId,
      subId: state?.subId || "", status: String(peer.status || "unknown"), cwd,
      folder: folderOf(cwd), folderKey: folderKey(cwd),
      ...(rTab?.buddy ? { buddy: true } : {}),
      ...(rTab && !rTab.buddy && rTab.number > 0 ? { tabNumber: rTab.number } : {}),
      ...(customName ? { customName } : {}),
    });
    for (const agent of Array.isArray(peer.agents) ? peer.agents : []) {
      if (!agent?.id) continue;
      add({
        pid, path: `agent://${pid}/${agent.id}`, kind: "subagent", name: String(agent.id), title: "",
        sessionId: "", subId: String(agent.id), status: String(agent.status || "unknown"), cwd,
        folder: folderOf(cwd), folderKey: folderKey(cwd),
      });
    }
  }
  return out;
}

function shortSessionId(value) {
  const raw = String(value ?? "").trim();
  const compact = raw.replace(/-/g, "");
  return /^[0-9a-f]{4,}$/i.test(compact) ? compact.slice(0, 8) : raw.slice(0, 12);
}

function stableTargetRef(t) {
  if (!t) return "";
  if (t.sessionId) return `sessionId ${t.sessionId}`;
  if (t.subId) return `subId ${t.subId}`;
  if (Number(t.pid) > 0) return `pid ${t.pid}`;
  return "";
}

function candidateList(candidates, empty = "(none)") {
  if (!candidates?.length) return `- ${empty}`;
  return candidates.slice(0, 8).map((t) => {
    const display = t.buddy ? "◇ Buddy" : t.tabNumber ? `display #${t.tabNumber}` : "";
    const anchorFolder = t.folderKey || t.folder;
    const externalAnchor = !t.buddy && !t.tabNumber && anchorFolder && t.pid ? `${anchorFolder}:${t.pid}` : "";
    const meta = [
      t.sessionId ? `id ${shortSessionId(t.sessionId)}` : "",
      display,
      externalAnchor,
      t.subId,
      !externalAnchor && t.pid ? `pid ${t.pid}` : "",
    ].filter(Boolean).join(" · ");
    return `- ${t.name || t.title || t.path}${meta ? ` (${meta})` : ""}`;
  }).join("\n");
}

export function resolveRelayTarget(target, targets, options = {}) {
  const raw = sessionTargetText(target);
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
  const scoped = parseScopedTarget(raw);
  if (scoped?.kind === "tabNumber") {
    const rosterTabs = Array.isArray(options.roster?.tabs) ? options.roster.tabs : [];
    const tab = rosterTabs.find((t) => !t.buddy && Number(t.number) === scoped.number);
    if (!tab) {
      return {
        ok: false, reason: "not_found", candidates: all.slice(0, 8),
        message: `No tab #${scoped.number} in this window. Nothing was sent. Known targets:\n${candidateList(all)}`,
      };
    }
    if ((tab.pid && Number(tab.pid) === Number(selfPid)) || (tab.id && options.excludeSessionId && tab.id === options.excludeSessionId)) {
      return { ok: false, reason: "self", candidates: [], message: `Tab #${scoped.number} is the current session. Nothing was sent.` };
    }
    const hit = all.find((t) => t.kind === "peer" && ((tab.id && t.sessionId === tab.id) || (tab.pid && Number(t.pid) === Number(tab.pid))));
    if (hit) return { ok: true, target: hit };
    return {
      ok: false, reason: "not_found",
      wakeSessionId: tab.id || "",
      wakeLabel: tab.name || tab.title || `#${scoped.number}`,
      candidates: all.slice(0, 8),
      message: `Tab #${scoped.number} is not currently live in AgentMesh.`,
    };
  }
  if (!all.length) return { ok: false, reason: "not_found", candidates: [], message: "No live peer sessions are reachable through AgentMesh." };
  if (scoped?.kind === "scopedPid") {
    const hit = all.find((t) => t.kind === "peer" && Number(t.pid) === scoped.pid);
    if (hit) {
      if (hit.cwd) {
        const actual = folderKey(hit.cwd);
        if (actual && actual.toLowerCase() !== scoped.folder.toLowerCase()) {
          return {
            ok: false, reason: "not_found", candidates: all.slice(0, 8),
            message: `PID ${scoped.pid} belongs to project "${actual}", not "${scoped.folder}". Nothing was sent.`,
          };
        }
      }
      return { ok: true, target: hit };
    }
    const hint = options.scope !== "all" ? ' Use scope="all" to reach live peers in other projects.' : "";
    return {
      ok: false, reason: "not_found", candidates: all.slice(0, 8),
      message: `No live session matches "${raw}".${hint} Nothing was sent. Known targets:\n${candidateList(all)}`,
    };
  }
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
  // A title (or a message quoted in it) can itself contain another session's ID.
  const byId = SESSION_UUID_RE.test(raw);
  const exact = byId ? all.filter((t) => t.sessionId?.toLowerCase() === low) : all.filter((t) =>
    t.path.toLowerCase() === `agent://${lowClean}` || t.path.toLowerCase() === low ||
    (t.sessionId && t.sessionId.toLowerCase() === low) || (t.subId && t.subId.toLowerCase() === low) ||
    (t.name && t.name.toLowerCase() === low) || (t.title && t.title.toLowerCase() === low));
  let hits = exact;
  if (!byId && !hits.length) {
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

function resolveWindowRosterTarget(rawTarget, roster, options = {}) {
  const raw = String(rawTarget ?? "").trim();
  const tabs = Array.isArray(roster?.tabs) ? roster.tabs.filter((t) => t && typeof t === "object") : [];
  if (!raw || !tabs.length) return { status: "none" };
  const selfPid = options.selfPid ?? process.pid;
  const excludeSessionId = String(options.excludeSessionId || "").trim();
  const labelOf = (t) => String(
    t.name || t.title || String(t.id || "").trim().slice(0, 8) || (Number(t.number) > 0 ? `#${t.number}` : "tab"),
  ).trim();
  const classify = (t) => {
    const id = String(t.id || "").trim();
    const pid = Number(t.pid) || 0;
    if ((excludeSessionId && id && id === excludeSessionId) || (pid > 0 && pid === Number(selfPid))) {
      return { status: "self", tab: t };
    }
    if (!t.dormant) return { status: "live", tab: t };
    if (pid > 0) {
      try {
        process.kill(pid, 0);
        return { status: "live", tab: t };
      } catch (err) {
        if (err?.code === "EPERM") return { status: "live", tab: t };
      }
    }
    return { status: "dormant", tab: t };
  };
  let hits = [];
  const numberMatch = /^#(\d+)$/.exec(raw);
  if (numberMatch) {
    const n = Number(numberMatch[1]);
    hits = tabs.filter((t) => !t.buddy && Number(t.number) === n);
  } else {
    const cleaned = raw.replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0].trim();
    const low = cleaned.toLowerCase();
    if (/^\d+$/.test(cleaned)) {
      hits = tabs.filter((t) => Number(t.pid) === Number(cleaned));
    }
    if (!hits.length && low) {
      hits = tabs.filter((t) => String(t.id || "").trim().toLowerCase() === low);
    }
    if (!hits.length && SESSION_UUID_RE.test(low)) return { status: "none" };
    if (!hits.length && /^[0-9a-f]{4,36}$/i.test(low)) {
      const norm = low.replace(/-/g, "");
      hits = tabs.filter((t) => {
        const id = String(t.id || "").trim().toLowerCase();
        return id.startsWith(low) || id.replace(/-/g, "").startsWith(norm);
      });
    }
    if (!hits.length && low) {
      hits = tabs.filter((t) => {
        const names = [t.name, t.title].map((v) => String(v || "").trim().toLowerCase()).filter(Boolean);
        return names.includes(low);
      });
    }
    if (!hits.length && low) {
      hits = tabs.filter((t) =>
        [t.name, t.title].some((v) => {
          const s = String(v || "").trim().toLowerCase();
          return s.length > 0 && s.includes(low);
        }));
    }
  }
  if (!hits.length) return { status: "none" };
  if (hits.length > 1) return { status: "ambiguous", tabs: hits, labels: hits.map(labelOf) };
  return classify(hits[0]);
}

export async function sendSessionMessage(options = {}) {
  const mode = normalizeMode(options.mode);
  if (!mode) return { ok: false, reason: "invalid-mode", message: 'mode must be "aside" (default) or "steer".' };
  const message = String(options.message ?? "").trim();
  if (!message) return { ok: false, reason: "empty", message: "message is required." };
  const advisory = options.advisory !== false;
  const requireExplicitSteer = options.requireExplicitSteer !== false;
  if (mode === "steer" && requireExplicitSteer) {
    const prompt = typeof options.userPrompt === "string" ? options.userPrompt.trim() : "";
    if (options.explicitUserRequest === false || (prompt && !explicitSteerRequested(prompt))) {
      return { ok: false, reason: "steer-not-requested", message: 'Steer mode is only allowed when the user explicitly asks for an immediate reminder. Use mode "aside" by default.' };
    }
  }
  const targetText = String(options.target ?? "").trim() || options.defaultTarget;
  const rawTarget = sessionTargetText(targetText);
  if (targetText && !rawTarget) {
    return { ok: false, reason: "not_found", message: "Expected session:// followed by a full session ID. Nothing was sent." };
  }
  const mainName = options.mainName || "main";
  const isParentTarget = (t) => {
    const low = String(t ?? "").toLowerCase();
    return !low || low === "parent" || low === "main" || t === "主会话" || Boolean(options.routes?.parent?.sessionId && t === options.routes.parent.sessionId);
  };
  if (options.crossInstance === false) {
    if (!isParentTarget(rawTarget)) {
      return { ok: false, reason: "cross-instance-disabled", message: "Native IRC is disabled (task.crossInstance: false); message_session can only reach the parent session." };
    }
    if (typeof options.sendFallback === "function") {
      try {
        const fb = await options.sendFallback(message, options.signal);
        const text = typeof fb === "string" ? fb : contentText(fb?.content) || "Delivered to the parent session.";
        return { ok: true, mode, fallback: true, text, message: text };
      } catch (err) {
        const detail = err instanceof Error ? err.message : String(err ?? "");
        return { ok: false, reason: "delivery-failed", message: detail || "The parent session did not accept the message." };
      }
    }
    return { ok: false, reason: "cross-instance-disabled", message: "Native IRC is disabled (task.crossInstance: false); message_session cannot deliver." };
  }
  const roster = options.roster ?? (options.controlDir ? readWindowRoster(options.controlDir) : options.channel ? readWindowRoster(dirname(options.channel)) : undefined);
  const initialTargets = options.targets ?? buildTargets(options.peers ?? [], options.sessionDir || "", options.sessions ?? [], roster);
  let resolved = resolveRelayTarget(rawTarget, initialTargets, { ...options, roster });
  if (!resolved.ok && resolved.reason === "not_found" && options.routes) {
    const route = resolveRouteTarget(options.routes, rawTarget, mainName);
    if (route?.pid) {
      resolved = {
        ok: true,
        target: {
          pid: route.pid, path: `agent://${route.pid}`, kind: "peer", name: route.name || mainName,
          title: "", sessionId: "", subId: "", status: "live", cwd: "",
        },
      };
    } else if (!initialTargets.length) {
      const known = [];
      if (options.routes.parent?.name || options.routes.parent?.pid) {
        known.push(`- ${options.routes.parent.name || mainName}${options.routes.parent.pid ? ` (pid ${options.routes.parent.pid})` : ""}`);
      }
      for (const s of options.routes.siblings ?? []) {
        if (s?.pid) known.push(`- ${s.name || s.subId || s.sessionId}${s.subId ? ` (${s.subId} · pid ${s.pid})` : ` (pid ${s.pid})`}`);
      }
      if (known.length) {
        resolved = {
          ok: false, reason: "not_found", candidates: [],
          message: `No live session matches "${rawTarget}". Nothing was sent. Known targets:\n${known.join("\n")}`,
        };
      }
    }
  }
  const meshUnreachable = (tab) => {
    const label = String(
      tab?.name || tab?.title || String(tab?.id || "").trim().slice(0, 8) ||
      (Number(tab?.number) > 0 ? `#${tab.number}` : "tab"),
    ).trim();
    return {
      ok: false,
      reason: "mesh-unreachable",
      sessionId: String(tab?.id || "").trim(),
      ...(Number(tab?.number) > 0 ? { tabNumber: Number(tab.number) } : {}),
      message: `标签「${label}」当前正在窗口中运行，但消息网络（AgentMesh）暂时不可达，未发送消息，也没有触发后台唤醒。请稍候重试，或直接到该标签输入。`,
    };
  };
  const refreshPeersList = typeof options.refreshPeers === "function"
    ? options.refreshPeers
    : (typeof options.pollPeers === "function" ? options.pollPeers : null);
  const refreshAttempts = Math.max(0, Math.min(3, Number(options.refreshAttempts ?? 2)));
  const refreshDelayMs = Math.max(0, Number(options.refreshDelayMs ?? 120));
  const tryRefreshResolve = async () => {
    if (!refreshPeersList || refreshAttempts === 0) return false;
    for (let i = 0; i < refreshAttempts; i++) {
      if (options.signal?.aborted) return false;
      try {
        const fresh = await refreshPeersList();
        if (Array.isArray(fresh)) {
          const targetsNow = buildTargets(fresh, options.sessionDir || "", Array.isArray(options.sessions) ? options.sessions : [], roster);
          const re = resolveRelayTarget(rawTarget, targetsNow, { ...options, roster });
          if (re.ok) {
            resolved = re;
            return true;
          }
        }
      } catch {}
      if (i + 1 < refreshAttempts && refreshDelayMs > 0) {
        await sleep(refreshDelayMs, options.signal);
      }
    }
    return false;
  };
  if (!resolved.ok && resolved.reason === "not_found") {
    const windowMatch = resolveWindowRosterTarget(rawTarget, roster, {
      selfPid: options.selfPid ?? process.pid,
      excludeSessionId: options.excludeSessionId,
    });
    const zh = (options.env ?? process.env).OMP_TABS_LANG === "zh";
    if (windowMatch.status === "live") {
      const tab = windowMatch.tab;
      const recovered = await tryRefreshResolve();
      if (!recovered || !resolved.ok) return meshUnreachable(tab);
    } else if (windowMatch.status === "self") {
      return {
        ok: false,
        reason: "self",
        message: zh ? "目标就是当前会话自身，未发送。" : "That target is the current session itself. Nothing was sent.",
      };
    } else if (windowMatch.status === "dormant" && windowMatch.tab.id === rawTarget) {
      resolved.wakeSessionId = rawTarget;
      resolved.wakeLabel = windowMatch.tab.name || windowMatch.tab.title;
    } else if (windowMatch.status === "ambiguous") {
      const list = (windowMatch.labels ?? []).slice(0, 8).map((label) => `- ${label}`).join("\n");
      return {
        ok: false,
        reason: "ambiguous",
        message: zh
          ? `目标「${rawTarget}」匹配到多个当前窗口标签。未发送消息：\n${list}`
          : `Ambiguous target "${rawTarget}" among current-window tabs. Nothing was sent:\n${list}`,
      };
    }
  }
  let woke = false;
  if (!resolved.ok && resolved.reason === "not_found") {
    const wakeSession = typeof options.wakeSession === "function"
      ? options.wakeSession
      : options.channel ? (id) => publishOpenSession(options.channel, id, true) : null;
    const hasCatalog = Array.isArray(options.sessions) || typeof options.loadSessions === "function";
    const directWakeId = resolved.wakeSessionId && SESSION_UUID_RE.test(String(resolved.wakeSessionId)) ? String(resolved.wakeSessionId) : "";
    if (wakeSession && (directWakeId || hasCatalog)) {
      // A transient peer-discovery failure is not proof that the target is closed.
      const beforeRefreshError = typeof options.getPeersError === "function" ? options.getPeersError() : options.peersError;
      if (beforeRefreshError) {
        await tryRefreshResolve();
      }
      const peersErrorNow = typeof options.getPeersError === "function" ? options.getPeersError() : options.peersError;
      if (!resolved.ok && peersErrorNow) {
        return {
          ok: false,
          reason: "peer-lookup-failed",
          message: `暂时无法读取当前在线会话列表（${peersErrorNow}），未发送消息，也未触发后台唤醒。为避免把运行中的会话误判为休眠，请稍后重试。`,
        };
      }
      let catalog = Array.isArray(options.sessions) ? options.sessions : [];
      let sid = directWakeId;
      let wakeLabel = resolved.wakeLabel || sid;
      if (!sid) {
        try { catalog = Array.isArray(options.sessions) ? options.sessions : await options.loadSessions(); } catch {}
        const saved = resolveSessionTarget(rawTarget, catalog, { sessionDir: options.sessionDir, peers: options.peers });
        if (saved.reason === "ambiguous") {
          const list = (saved.candidates ?? []).slice(0, 8)
            .map((s) => `- ${s.title || s.name || s.id} (${[s.subId, s.id].filter(Boolean).join(" · ")})`).join("\n");
          return { ok: false, reason: "ambiguous", candidates: saved.candidates ?? [], message: `Ambiguous saved session "${rawTarget}". Nothing was woken or sent. Candidates:\n${list}` };
        }
        sid = saved.ok ? String(saved.session?.id || "") : "";
        wakeLabel = saved.session?.title || sid;
      }
      if (sid && SESSION_UUID_RE.test(sid) && sid !== options.excludeSessionId) {
        // Never write .open for an id that is already non-dormant in this window's roster.
        const rosterDir = options.controlDir || (options.channel ? dirname(options.channel) : "");
        const freshRoster = (rosterDir ? readWindowRoster(rosterDir) : undefined) ?? roster;
        const liveCheck = resolveWindowRosterTarget(sid, freshRoster, {
          selfPid: options.selfPid ?? process.pid,
          excludeSessionId: options.excludeSessionId,
        });
        if (liveCheck.status === "live") {
          await tryRefreshResolve();
          if (!resolved.ok || !resolved.target) return meshUnreachable(liveCheck.tab);
        }
        if (!resolved.ok || !resolved.target) {
          let opened = false;
          try { opened = (await wakeSession(sid)) !== false; } catch (err) {
            return { ok: false, reason: "wake-failed", sessionId: sid, message: `Could not wake session ${sid}: ${err instanceof Error ? err.message : String(err)}` };
          }
          if (!opened) return { ok: false, reason: "wake-failed", sessionId: sid, message: `Could not wake session ${sid} through the launcher channel.` };
          const pollMs = Math.max(10, Number(options.wakePollMs) || DEFAULT_WAKE_POLL_MS);
          const timeoutMs = Math.max(pollMs, Number(options.wakeTimeoutMs) || DEFAULT_WAKE_TIMEOUT_MS);
          const deadline = Date.now() + timeoutMs;
          const selfPid = options.selfPid ?? process.pid;
          const pollPeers = options.pollPeers ?? (async () => {
            const injected = typeof options.listPeers === "function"
              ? await options.listPeers(options.ctx, options.signal, { allProjects: options.scope === "all" })
              : undefined;
            return injected !== undefined
              ? injected
              : await readNativePeers(options.pi, options.ctx, options.signal, { allProjects: options.scope === "all" });
          });
          let found;
          while (!options.signal?.aborted) {
            let fresh = [];
            try { fresh = await pollPeers(); } catch {}
            const candidates = buildTargets(fresh, options.sessionDir || "", catalog, roster);
            found = candidates.find((t) => t.kind === "peer" && t.sessionId === sid && Number(t.pid) !== Number(selfPid));
            if (found || Date.now() >= deadline) break;
            await sleep(Math.min(pollMs, Math.max(0, deadline - Date.now())), options.signal);
          }
          if (!found) {
            return { ok: false, reason: "wake-timeout", sessionId: sid, message: `Session ${wakeLabel} was requested to wake in the background, but did not join AgentMesh within ${Math.round(timeoutMs / 1000)}s. Do not retry blindly.` };
          }
          resolved = { ok: true, target: found };
          woke = true;
        }
      }
    }
  }
  if (!resolved.ok) return resolved;
  const target = resolved.target;
  const guard = options.guard ?? createRelayGuard(options.guardOptions);
  const admitted = guard.admit(target, message);
  if (!admitted.allowed) return { ok: false, reason: admitted.reason, target, message: admitted.message };
  const path = mode === "steer" ? target.path : `${target.path}?progress`;
  const content = mode === "steer" && advisory ? wrapAdvisory(message) : message;
  const deliveryInfo = {
    target, mode, path, content, woke,
    senderSessionId: String(options.excludeSessionId ?? ""),
    senderPid: options.selfPid ?? process.pid,
    scope: options.scope,
  };
  let before;
  try { before = options.beforeDeliver?.({ ...deliveryInfo }); } catch { before = undefined; }
  const delivered = (extra = {}) => {
    try { options.onDelivered?.({ ...deliveryInfo, before, ...extra }); } catch {}
  };
  const failed = (reason, error, extra = {}) => {
    try { options.onDeliverFailed?.({ ...deliveryInfo, before, reason, error, ...extra }); } catch {}
  };
  const send = options.send ?? ((p, c, signal) => sendNativeWrite(options.pi, options.ctx, p, c, signal));
  try {
    const receipt = await send(path, content, options.signal);
    const text = typeof receipt === "string" ? receipt : contentText(receipt?.content) || "Delivered.";
    delivered();
    const modeLabel = mode === "aside" ? "aside (?progress)" : advisory ? "steer advisory" : "steer";
    return {
      ok: true, target, mode, path, text, ...(woke ? { woke: true } : {}),
      message: `${woke ? `Woke ${target.name} in background and delivered` : `Delivered to ${target.name}`}${stableTargetRef(target) ? ` (${stableTargetRef(target)})` : ""} via ${modeLabel}: ${text}`,
    };
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error ?? "");
    if (guard.isWakeBudgetError(error) || guard.isWakeBudgetError(detail)) {
      guard.markWakeBlocked(target);
      failed("wake-budget", detail);
      return {
        ok: false, reason: "wake-budget", target, mode, path,
        message: `Restricted: ${target.name} refused delivery via WakeBudget (${detail}). Stop retrying; wait for the user to engage that session.`,
      };
    }
    const isParentPid = Boolean(options.routes?.parent?.pid && Number(target.pid) === Number(options.routes.parent.pid));
    if (isParentPid && typeof options.sendFallback === "function") {
      try {
        const fb = await options.sendFallback(message, options.signal);
        const text = typeof fb === "string" ? fb : contentText(fb?.content) || "Delivered to the parent session.";
        delivered({ fallback: true });
        return { ok: true, target, mode, fallback: true, text, message: text };
      } catch (fbErr) {
        const fbDetail = fbErr instanceof Error ? fbErr.message : String(fbErr ?? "");
        failed("delivery-failed", fbDetail, { fallback: true });
        return { ok: false, reason: "delivery-failed", target, mode, path, message: `Delivery to ${target.name} failed: ${fbDetail || detail}` };
      }
    }
    failed("delivery-failed", detail);
    return { ok: false, reason: "delivery-failed", target, mode, path, message: `Delivery to ${target.name} failed: ${detail}` };
  }
}

function relayDescription(role) {
  if (role === "child") {
    return "Send a concise message to another session (defaults to the parent session that started this subsession; resolves stable sessionId/name/subId/pid or <folder>:<pid> e.g. zzz:32912, and also accepts #N as the ephemeral current-window display position — it renumbers when tabs close, so never use #N as a durable identity; pass scope='all' for live peers in other projects). Default mode 'aside' writes agent://<pid>?progress so a busy session is not interrupted; pass mode 'steer' to deliver/wake immediately. Your final answer at the end of the turn is delivered to the parent automatically — do not repeat it here. When task.crossInstance is disabled, only the parent session is reachable via fallback inbox. Rate limits and WakeBudget refusals are hard stops.";
  }
  if (role === "main") {
    return "Send a concise message to another session (live in this project by default; dormant or closed saved sessions are woken in the background automatically when reachable via the launcher; pass scope='all' to reach live peers in other projects). Prefer stable targets: sessionId (or the short id from project_overview), natural name, tab title fragment, subId, pid or <folder>:<pid> (e.g. zzz:32912). #N is only the current-window display position and renumbers when tabs close — a human shortcut, never a durable identity. Default mode 'aside' writes agent://<pid>?progress so a busy session is not interrupted; pass mode 'steer' to deliver/wake immediately. Ambiguous targets return candidates and nothing is woken or sent. Rate limits and WakeBudget refusals are hard stops: report the restriction and do not retry.";
  }
  return "Send a concise message to another session (live in this project by default; dormant or closed saved sessions are woken in the background automatically when reachable via the launcher; pass scope='all' to reach live peers in other projects). Prefer stable targets: sessionId (or the short id from project_overview), natural name, tab title fragment, subId, pid or <folder>:<pid> (e.g. zzz:32912). #N is only the current-window display position and renumbers when tabs close — a human shortcut, never a durable identity. Default mode 'aside' writes agent://<pid>?progress so a busy session is not interrupted. Use mode 'steer' ONLY when the user explicitly asks for an immediate reminder; steer wraps the text in <advisory from=\"project-buddy\" guidance=\"weigh, don't blindly obey\">. Ambiguous targets return candidates and nothing is woken or sent. Rate limits and WakeBudget refusals are hard stops: report the restriction and do not retry.";
}

export function installSessionRelay(pi, options = {}) {
  const env = options.env ?? process.env;
  const role = options.role ?? "buddy";
  if (role === "buddy" && env.OMP_TABS_BUDDY !== "1") return false;
  const T = pi.typebox?.Type;
  if (!pi.registerTool || !T) return false;
  const guard = options.guard ?? createRelayGuard(options.guardOptions);
  const en = env.OMP_TABS_LANG !== "zh";
  const mainName = options.mainName || (en ? "main" : "主会话");
  const getRoutes = () => (typeof options.getRoutes === "function" ? options.getRoutes() : options.routes ?? readRoutes(env.OMP_TABS_CHILD_DIR));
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
  if (role === "buddy") {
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
  }
  const opt = (schema) => (typeof T.Optional === "function" ? T.Optional(schema) : schema);
  const literalUnion = (values) => (typeof T.Union === "function" && typeof T.Literal === "function"
    ? T.Union(values.map((v) => T.Literal(v)))
    : T.String({ description: values.join(" | ") }));
  const targetSchema = role === "child"
    ? opt(T.String({ description: "Target session: parent/main (default), stable sessionId (or short id), sibling name/subId (s1...), pid, or <folder>:<pid> (e.g. zzz:32912). #N is the current-window display position only and renumbers when tabs close." }))
    : T.String({ description: "Stable target: session://<sessionId> from a tab mention, sessionId (or short id), name, title fragment, subId (s1...), pid, or <folder>:<pid> (e.g. zzz:32912). #N (current-window display position) still works for quick addressing but renumbers when tabs close." });
  const isBuddy = role === "buddy";
  pi.registerTool({
    name: "message_session", label: "Message session", loadMode: "essential",
    description: relayDescription(role),
    parameters: T.Object({
      target: targetSchema,
      message: T.String({ description: "Concise self-contained message." }),
      mode: opt(literalUnion(["aside", "steer"])),
      scope: opt(literalUnion(["project", "all"])),
    }),
    async execute(_callId, params, signal, _onUpdate, execCtx) {
      const c = execCtx ?? ctx ?? options.getContext?.();
      let prompt = "", blockedWake = false;
      if (isBuddy) {
        const customPrompt = options.getUserPrompt?.(c);
        if (typeof customPrompt === "string" && customPrompt.trim()) {
          if (isProactiveWakeText(customPrompt)) blockedWake = true; else prompt = customPrompt.trim();
        }
        if (!prompt && !blockedWake) {
          if (wakePrompt) blockedWake = true;
          else if (lastPrompt.trim()) prompt = lastPrompt.trim();
          else { const b = branchPromptState(c); prompt = b.text; blockedWake = b.wake; }
        }
      }
      const routes = getRoutes();
      const sessionDir = c?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
      const scope = params?.scope === "all" ? "all" : "project";
      let peersFetchError = "";
      const fetchPeers = async () => {
        peersFetchError = "";
        try {
          const injected = typeof options.listPeers === "function"
            ? await options.listPeers(c, signal, { allProjects: scope === "all" })
            : undefined;
          const list = injected !== undefined
            ? injected
            : await readNativePeers(pi, c, signal, { allProjects: scope === "all", retries: options.retries, retryDelayMs: options.retryDelayMs });
          if (!Array.isArray(list)) {
            peersFetchError = getLastNativePeersError() || "peer list source returned non-array data";
            return [];
          }
          if (injected === undefined && list.length === 0 && getLastNativePeersError()) {
            peersFetchError = getLastNativePeersError();
          }
          try { options.onPeers?.(list); } catch {}
          return list;
        } catch (err) {
          peersFetchError = err instanceof Error ? err.message : String(err ?? "peer lookup failed");
          return [];
        }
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
      const send = typeof options.send === "function" ? (p, content, sig) => options.send(p, content, sig, c) : undefined;
      const result = await sendSessionMessage({
        target: params?.target, defaultTarget: role === "child" ? "parent" : undefined,
        message: params?.message, mode: params?.mode ?? "aside", scope,
        advisory: isBuddy, requireExplicitSteer: isBuddy,
        crossInstance: role === "child" ? routes?.crossInstance : undefined,
        sendFallback: role === "child" ? options.sendFallback : undefined,
        mainName,
        targets: options.targets, peers, sessionDir, sessions: options.sessions, loadSessions,
        channel: role === "child" ? undefined : options.channel,
        controlDir: options.controlDir ?? (options.channel ? dirname(options.channel) : undefined),
        roster: options.roster,
        wakeSession: role === "child" ? undefined : options.wakeSession,
        wakePollMs: options.wakePollMs, wakeTimeoutMs: options.wakeTimeoutMs,
        pollPeers: options.pollPeers ?? fetchPeers, listPeers: options.listPeers,
        refreshPeers: options.refreshPeers ?? fetchPeers,
        refreshAttempts: options.refreshAttempts, refreshDelayMs: options.refreshDelayMs,
        getPeersError: () => peersFetchError,
        excludeSessionId: c?.sessionManager?.getSessionId?.() || options.excludeSessionId,
        selfPid: options.selfPid, guard, routes, env,
        pi, ctx: c, signal, send,
        userPrompt: isBuddy ? (prompt || undefined) : undefined,
        explicitUserRequest: isBuddy && blockedWake ? false : undefined,
        beforeDeliver: options.beforeDeliver,
        onDelivered: (info) => {
          if (routes?.parent?.pid && Number(info.target?.pid) === Number(routes.parent.pid)) {
            options.onParentIrcSent?.(info);
          }
          options.onDelivered?.(info);
        },
        onDeliverFailed: options.onDeliverFailed,
      });
      return { content: [{ type: "text", text: result.message }], details: result };
    },
  });
  return true;
}

/** Exact provider/model-id selector, optionally pinned with @upstream. */
export function strictModelSelector(selector) {
  const text = String(selector ?? "").trim();
  if (!text || text.length > 200 || text.startsWith("-") || /[\s\x00-\x1f\x7f*]/.test(text)) return "";
  const parsed = splitModelSelector(text);
  if (!parsed || !parsed.provider || !parsed.id) return "";
  if (parsed.pin) {
    if (text.indexOf("@") !== text.lastIndexOf("@") || parsed.pin.includes("@")) return "";
  } else if (text.includes("@")) {
    return "";
  }
  return text;
}

/**
 * Checks a model report published by the new tab's host extension. Any
 * mismatch, fallback, missing model, or unknown fallback flag fails closed.
 * When an effort was requested, the reported thinking level must be present
 * and equal to it; otherwise effort verification fails closed as well.
 */
export function evaluateModelReport(report, requestedModel, requestedEffort = "") {
  const requested = strictModelSelector(requestedModel);
  const effort = String(requestedEffort ?? "").trim().toLowerCase();
  if (!report || report.v !== 1 || typeof report.sessionId !== "string" || !report.sessionId ||
      typeof report.model !== "string" || typeof report.fallback !== "boolean") {
    return { ok: false, reason: "model-unconfirmed", actualModel: "", fallback: false, thinkingLevel: "" };
  }
  const actual = report.model.trim();
  if (!actual) return { ok: false, reason: "model-unavailable", actualModel: "", fallback: report.fallback, thinkingLevel: "" };
  const thinkingLevel = typeof report.thinkingLevel === "string" ? report.thinkingLevel.trim() : "";
  const details = {
    actualModel: actual,
    fallback: report.fallback,
    thinkingLevel,
    ...(typeof report.from === "string" && report.from ? { fallbackFrom: report.from } : {}),
    ...(typeof report.to === "string" && report.to ? { fallbackTo: report.to } : {}),
    ...(typeof report.reason === "string" && report.reason ? { fallbackReason: report.reason } : {}),
  };
  if (report.fallback) return { ok: false, reason: "model-fallback", ...details };
  if (!requested || actual !== requested) {
    return { ok: false, reason: "model-mismatch", ...details, requestedModel: requested };
  }
  if (effort) {
    if (!thinkingLevel) return { ok: false, reason: "effort-unconfirmed", ...details };
    if (thinkingLevel !== effort) return { ok: false, reason: "effort-mismatch", ...details };
  }
  return { ok: true, ...details, fallback: false };
}

function readModelReport(controlDir, sessionId, tab) {
  if (!controlDir) return undefined;
  const match = (path) => {
    try {
      const report = JSON.parse(readFileSync(path, "utf8"));
      return report && report.v === 1 && String(report.sessionId || "") === sessionId ? report : undefined;
    } catch {
      return undefined;
    }
  };
  const serial = Number(tab?.serial) || 0;
  if (serial > 0) {
    const direct = match(join(controlDir, `${serial}.close.model`));
    if (direct) return direct;
  }
  try {
    for (const name of readdirSync(controlDir)) {
      if (!name.endsWith(".model") || (serial > 0 && name === `${serial}.close.model`)) continue;
      const report = match(join(controlDir, name));
      if (report) return report;
    }
  } catch {}
  return undefined;
}

function publishCreateSession(channel, sessionId, name, model, reasoningEffort = "") {
  if (!channel || !SESSION_UUID_RE.test(String(sessionId ?? ""))) return false;
  // Each create_session call owns a distinct atomic request file. The shared
  // .buddy channel still carries pause/resume/rename/delete commands, and
  // concurrent creations must not overwrite each other or those commands.
  const file = channel + ".buddy." + sessionId;
  const tmp = file + ".tmp";
  const payload = {
    action: "create-session", id: sessionId, ...(name ? { name } : {}), model,
    ...(reasoningEffort ? { reasoning_effort: reasoningEffort } : {}),
  };
  try {
    writeFileSync(tmp, JSON.stringify(payload));
    renameSync(tmp, file);
    return true;
  } catch {
    try { unlinkSync(tmp); } catch {}
    return false;
  }
}

export function installCreateSession(pi, options = {}) {
  const env = options.env ?? process.env;
  if (env.OMP_TABS_BUDDY !== "1") return false;
  const T = pi.typebox?.Type;
  if (!pi.registerTool || !T) return false;
  const guard = options.guard ?? createRelayGuard(options.guardOptions);
  const en = env.OMP_TABS_LANG !== "zh";
  const tr = (enText, zhText) => (en ? enText : zhText);
  let ctx = options.ctx ?? null;
  pi.on?.("session_start", (_ev, c) => { ctx = c; });
  pi.on?.("session_switch", (_ev, c) => { ctx = c; });
  const opt = (schema) => (typeof T.Optional === "function" ? T.Optional(schema) : schema);
  pi.registerTool({
    name: "create_session",
    label: "Create session",
    loadMode: "essential",
    description:
      "Create a brand-new ordinary coding session tab in the current project, running in the background without stealing focus. The new tab has its own clean context, normal role and full tool set — it has none of this conversation's history. `model` is required and must be an exact provider/model-id selector; the new tab starts on that model and never inherits Buddy's model. Optional `reasoning_effort` sets the new tab's thinking level (auto, off, minimal, low, medium, high, xhigh, max or persistent); omit it for OMP's default, and pass it when the user asks for a specific effort such as max. Prefer a low-cost model for ordinary coding work. You may check recent successful ordinary Worker sessions for model ideas, but past usage never authorizes an expensive model, and do not assume one provider. When passing prompt, make it self-contained with background, goal, constraints and acceptance criteria. The tool verifies the new session's actual model and fallback state, plus the actual thinking level when reasoning_effort is set, before delivering prompt. Use message_session to follow up with existing sessions; if creation succeeds but prompt delivery fails or times out, use message_session with the returned sessionId instead of calling create_session again.",
    parameters: T.Object({
      name: opt(T.String({ description: "Optional custom tab name for the new session." })),
      prompt: opt(T.String({ description: "Optional self-contained task to deliver immediately after the new session starts." })),
      model: T.String({ description: "Required exact provider/model-id selector for the new session. Choose a low-cost model for ordinary work; never omit it or inherit Buddy's model." }),
      reasoning_effort: opt(T.String({ description: "Optional thinking level: auto, off, minimal, low, medium, high, xhigh, max or persistent. Omit for OMP's default thinking level; when set, the new session's actual thinking level is verified before delivering prompt." })),
    }),
    async execute(_callId, params, signal, _onUpdate, execCtx) {
      const c = execCtx ?? ctx ?? options.getContext?.();
      const fail = (reason, message, extra = {}) => ({
        content: [{ type: "text", text: message }],
        details: { ok: false, reason, ...extra, message },
      });
      const rawModel = typeof params?.model === "string" ? params.model.trim() : "";
      if (!rawModel) {
        return fail("model-required", tr(
          "Cannot create a session: `model` is required as an exact provider/model-id selector. No tab was created.",
          "无法创建会话：必须提供精确的 provider/model-id 模型选择器（model 必填），未创建标签。",
        ), { created: false });
      }
      const requestedModel = strictModelSelector(rawModel);
      if (!requestedModel) {
        return fail("model-invalid", tr(
          `Cannot create a session: model "${rawModel}" is not an exact provider/model-id selector. No tab was created.`,
          `无法创建会话：模型 "${rawModel}" 不是精确的 provider/model-id 格式，未创建标签。`,
        ), { created: false, requestedModel: rawModel });
      }
      const rawEffort = params?.reasoning_effort === undefined || params?.reasoning_effort === null
        ? ""
        : String(params.reasoning_effort).trim().toLowerCase();
      if (rawEffort && !EFFORT_NAMES.includes(rawEffort)) {
        return fail("effort-invalid", tr(
          `Cannot create a session: reasoning_effort "${String(params.reasoning_effort)}" is invalid. Use one of: ${EFFORT_NAMES.join(", ")}. No tab was created.`,
          `无法创建会话：思考强度 reasoning_effort "${String(params.reasoning_effort)}" 无效。可选值：${EFFORT_NAMES.join(", ")}，未创建标签。`,
        ), { created: false, requestedModel, requestedEffort: String(params.reasoning_effort) });
      }
      const requestedEffort = rawEffort;
      const channel = String(options.channel ?? env.OMP_TABS_CHANNEL ?? "");
      if (!channel) {
        return fail("channel-missing", tr(
          "Cannot create a session: the omp-tabs launcher channel is unavailable. No tab was requested.",
          "无法创建会话：omp-tabs 启动器通道不可用，未请求新标签。",
        ), { created: false });
      }
      const rawName = typeof params?.name === "string" ? params.name : "";
      const name = rawName.trim() ? rawName : "";
      const displayHint = name.trim();
      const prompt = typeof params?.prompt === "string" ? params.prompt.trim() : "";
      const sessionId = randomUUID();
      if (!publishCreateSession(channel, sessionId, name, requestedModel, requestedEffort)) {
        return fail("publish-failed", tr(
          "Could not reach the omp-tabs window to request a new session. No tab was created.",
          "无法联系 omp-tabs 窗口来请求新会话，未创建标签。",
        ), { sessionId, created: false });
      }

      const sessionDir = c?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
      const controlDir = options.controlDir ?? dirname(channel);
      const selfPid = options.selfPid ?? process.pid;
      const pollPeers = async () => {
        try {
          const injected = typeof options.listPeers === "function"
            ? await options.listPeers(c, signal, { allProjects: false })
            : undefined;
          const list = injected !== undefined
            ? injected
            : await readNativePeers(pi, c, signal, { allProjects: false });
          return Array.isArray(list) ? list : [];
        } catch {
          return [];
        }
      };
      let peer, createdTab, report, check;
      const readCreatedTab = () => {
        const roster = readWindowRoster(controlDir) ?? options.roster;
        const tab = roster?.tabs?.find((t) => String(t?.id || "").trim() === sessionId && !t.buddy);
        return tab && !tab.dormant ? tab : undefined;
      };
      const readReport = () => readModelReport(controlDir, sessionId, createdTab);
      const failModel = (result) => {
        const pid = Number(createdTab?.pid ?? peer?.pid) || 0;
        const tabName = String(createdTab?.name || displayHint || createdTab?.title || peer?.title || `session ${sessionId.slice(0, 8)}`).trim();
        const tabNumber = Number(createdTab?.number) || 0;
        const labelEn = tabNumber > 0 ? `background tab #${tabNumber} "${tabName}"` : `background tab "${tabName}"`;
        const actual = result.actualModel || "";
        const fallbackFrom = result.fallbackFrom || "";
        const fallbackTo = result.fallbackTo || "";
        const fallbackReason = result.fallbackReason || "";
        const fallbackDetail = fallbackFrom || fallbackTo
          ? tr(` (${fallbackFrom || "?"} -> ${fallbackTo || actual || "?"}${fallbackReason ? `: ${fallbackReason}` : ""})`,
              `（${fallbackFrom || "?"} → ${fallbackTo || actual || "?"}${fallbackReason ? `：${fallbackReason}` : ""}）`)
          : "";
        const tabZh = tabNumber ? `标签 #${tabNumber}「${tabName}」` : `名称「${tabName}」`;
        const actualThinking = result.thinkingLevel || "";
        let message;
        if (result.reason === "effort-mismatch") {
          message = tr(
            `The ${labelEn} was created (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}), but effort verification failed: requested reasoning effort "${requestedEffort}", actual thinking level "${actualThinking || "unknown"}". The initial prompt was NOT delivered. Do not call create_session again or send work to this tab blindly; inspect it manually.`,
            `标签已创建（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}，${tabZh}），但思考强度核验失败：指定思考强度 "${requestedEffort}"，新会话实际思考强度为 "${actualThinking || "未知"}"，二者不一致；未投递初始任务。请勿再次调用 create_session，也不要向该标签盲目投递任务；请手动检查该标签。`,
          );
        } else if (result.reason === "effort-unconfirmed") {
          message = tr(
            `The ${labelEn} was created (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}), but its actual thinking level could not be confirmed for requested reasoning effort "${requestedEffort}"${actualThinking ? ` (reported "${actualThinking}")` : ""}. The initial prompt was NOT delivered. Do not call create_session again or send work to this tab blindly; inspect it manually.`,
            `标签已创建（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}，${tabZh}），但无法确认新会话的实际思考强度（指定思考强度 "${requestedEffort}"${actualThinking ? `，报告强度 "${actualThinking}"` : ""}），思考强度核验失败；未投递初始任务。请勿再次调用 create_session，也不要向该标签盲目投递任务；请手动检查该标签。`,
          );
        } else if (result.reason === "model-fallback") {
          message = tr(
            `The ${labelEn} was created (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}), but model verification failed: the new session is on a fallback model${fallbackDetail}; specified "${requestedModel}", actual "${actual || "unknown"}". The initial prompt was NOT delivered. Do not call create_session again or send work to this tab blindly; inspect it manually.`,
            `标签已创建（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}，${tabZh}），但模型核验失败：新会话正在使用回退模型${fallbackDetail}（指定模型 "${requestedModel}"，实际模型 "${actual || "未知"}"）；未投递初始任务。请勿再次调用 create_session，也不要向该标签盲目投递任务；请手动检查该标签。`,
          );
        } else if (result.reason === "model-mismatch") {
          message = tr(
            `The ${labelEn} was created (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}), but model verification failed: specified "${requestedModel}", actual "${actual || "unknown"}". The initial prompt was NOT delivered. Do not call create_session again or send work to this tab blindly; inspect it manually.`,
            `标签已创建（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}，${tabZh}），但模型核验失败：指定模型 "${requestedModel}"，新会话实际模型为 "${actual || "未知"}"，二者不一致；未投递初始任务。请勿再次调用 create_session，也不要向该标签盲目投递任务；请手动检查该标签。`,
          );
        } else if (result.reason === "model-unavailable") {
          message = tr(
            `The ${labelEn} was created (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}), but OMP reported no active model for it (requested "${requestedModel}"). The initial prompt was NOT delivered. Do not call create_session again or send work to this tab blindly; inspect it manually.`,
            `标签已创建（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}，${tabZh}），但 OMP 报告该新会话没有可用模型（指定模型 "${requestedModel}"），模型核验失败；未投递初始任务。请勿再次调用 create_session，也不要向该标签盲目投递任务；请手动检查该标签。`,
          );
        } else {
          message = tr(
            `The ${labelEn} was created (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}), but its actual model and fallback state could not be confirmed (requested "${requestedModel}"${actual ? `, reported "${actual}"` : ""}). The initial prompt was NOT delivered. Do not call create_session again or send work to this tab blindly; inspect it manually.`,
            `标签已创建（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}，${tabZh}），但无法确认新会话的实际模型与回退状态（指定模型 "${requestedModel}"${actual ? `，报告模型 "${actual}"` : ""}），模型核验失败；未投递初始任务。请勿再次调用 create_session，也不要向该标签盲目投递任务；请手动检查该标签。`,
          );
        }
        return {
          content: [{ type: "text", text: message }],
          details: {
            ok: false,
            created: true,
            sessionId,
            ...(pid ? { pid } : {}),
            name: tabName,
            ...(tabNumber ? { tabNumber } : {}),
            requestedModel,
            actualModel: actual,
            fallback: result.fallback === true,
            ...(requestedEffort ? { reasoningEffort: requestedEffort, thinkingLevel: actualThinking } : {}),
            ...(fallbackFrom ? { fallbackFrom } : {}),
            ...(fallbackTo ? { fallbackTo } : {}),
            ...(fallbackReason ? { fallbackReason } : {}),
            reason: result.reason,
            promptDelivered: false,
            message,
          },
        };
      };
      const effortClause = (result) => requestedEffort
        ? tr(`; requested reasoning effort "${requestedEffort}", actual thinking level "${result.thinkingLevel || ""}"`,
            `；指定思考强度 "${requestedEffort}"，实际思考强度 "${result.thinkingLevel || ""}"`)
        : "";
      const pollMs = Math.max(10, Number(options.createPollMs) || DEFAULT_CREATE_POLL_MS);
      const timeoutMs = Math.max(pollMs, Number(options.createTimeoutMs) || DEFAULT_CREATE_TIMEOUT_MS);
      const deadline = Date.now() + timeoutMs;
      while (!signal?.aborted) {
        const fresh = await pollPeers();
        peer = fresh.find((p) =>
          p && String(p.sessionId || "").trim() === sessionId &&
          Number(p.pid) > 0 && Number(p.pid) !== Number(selfPid));
        createdTab = readCreatedTab();
        report = readReport();
        if (report) {
          check = evaluateModelReport(report, requestedModel, requestedEffort);
          if (!check.ok) break;
          if (peer && (prompt || createdTab)) break;
          if (!prompt && (createdTab || peer)) break;
        }
        if (Date.now() >= deadline) break;
        await sleep(Math.min(pollMs, Math.max(0, deadline - Date.now())), signal);
      }
      if (check && !check.ok) return failModel(check);
      if (!report) {
        if (createdTab || peer) return failModel({ reason: "model-unconfirmed", actualModel: "", fallback: false });
        const label = displayHint
          ? (en ? ` named "${displayHint}"` : `「${displayHint}」`)
          : "";
        const why = signal?.aborted
          ? (en ? "the request was cancelled before it joined AgentMesh" : "请求在接入 AgentMesh 前已取消")
          : (en
            ? `it did not join AgentMesh within ${Math.round(timeoutMs / 1000)}s`
            : `在 ${Math.round(timeoutMs / 1000)}s 内未接入 AgentMesh`);
        const message = tr(
          `Requested a new background tab${label} (sessionId ${sessionId}), but ${why}. No initial task was delivered. Do not retry blindly with create_session; check the tab list or use message_session with sessionId ${sessionId} once it is live.`,
          `已请求在后台新建标签${label}（sessionId ${sessionId}），但${why}，未投递初始任务。不要盲目重试 create_session；请检查标签栏，或在它上线后使用 message_session（目标 ${sessionId}）。`,
        );
        return fail(signal?.aborted ? "aborted" : "create-timeout", message, {
          sessionId,
          created: false,
          ...(displayHint ? { name: displayHint } : {}),
        });
      }
      check = check ?? evaluateModelReport(report, requestedModel, requestedEffort);
      if (!check.ok) return failModel(check);
      if (!peer) {
        const pid = Number(createdTab?.pid) || 0;
        const tabName = String(createdTab?.name || displayHint || createdTab?.title || `session ${sessionId.slice(0, 8)}`).trim();
        const tabNumber = Number(createdTab?.number) || 0;
        const tabLabel = en
          ? (tabNumber > 0 ? `a background tab #${tabNumber} "${tabName}"` : `a background tab "${tabName}"`)
          : (tabNumber > 0 ? `后台标签 #${tabNumber}「${tabName}」` : `后台标签「${tabName}」`);
        const createdDetails = {
          created: true,
          sessionId,
          ...(pid ? { pid } : {}),
          name: tabName,
          ...(tabNumber ? { tabNumber } : {}),
          requestedModel,
          actualModel: check.actualModel,
          fallback: false,
          ...(requestedEffort ? { reasoningEffort: requestedEffort, thinkingLevel: check.thinkingLevel || "" } : {}),
        };
        if (!prompt) {
          const message = tr(
            `Created ${tabLabel} in the background (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}); specified model "${requestedModel}", actual model "${check.actualModel}" (no fallback)${effortClause(check)}. Its AgentMesh peer is not visible yet; use message_session (target ${sessionId}) once it is online to send a task.`,
            `已创建${tabLabel}（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}），指定模型 "${requestedModel}"，实际模型 "${check.actualModel}"（未回退${effortClause(check)}）。其 AgentMesh peer 暂未上线；稍后可用 message_session（目标 ${sessionId}）发送任务。`,
          );
          return {
            content: [{ type: "text", text: message }],
            details: { ok: true, ...createdDetails, message },
          };
        }
        const message = tr(
          `The ${tabLabel} was already created (sessionId ${sessionId}${pid ? `, pid ${pid}` : ""}; specified model "${requestedModel}", actual model "${check.actualModel}", no fallback${effortClause(check)}), but delivering the initial prompt failed (mesh-unreachable): the new tab is running, yet its AgentMesh peer did not become reachable before the timeout. Do not call create_session again. Retry delivery with message_session (target ${sessionId}).`,
          `标签已创建（sessionId ${sessionId}${pid ? `，pid ${pid}` : ""}${tabNumber ? `，标签 #${tabNumber}「${tabName}」` : `，名称「${tabName}」`}；指定模型 "${requestedModel}"，实际模型 "${check.actualModel}"，未回退${effortClause(check)}），但初始任务投递失败（AgentMesh 不可达）：新标签已在窗口中运行，但在超时前未能连接到其 AgentMesh peer。请勿再次调用 create_session；改用 message_session（目标 ${sessionId}）重试投递。`,
        );
        return {
          content: [{ type: "text", text: message }],
          details: {
            ok: false,
            ...createdDetails,
            reason: "delivery-failed",
            deliveryReason: "mesh-unreachable",
            message,
          },
        };
      }

      const latest = readReport() ?? report;
      const finalCheck = evaluateModelReport(latest, requestedModel, requestedEffort);
      if (!finalCheck.ok) return failModel(finalCheck);
      check = finalCheck;
      const roster = options.roster ?? readWindowRoster(controlDir);
      const built = buildTargets([peer], sessionDir, [], roster);
      const target = built.find((t) => t.kind === "peer" && t.sessionId === sessionId && Number(t.pid) === Number(peer.pid)) ?? {
        pid: Number(peer.pid), path: `agent://${Number(peer.pid)}`, kind: "peer",
        name: displayHint || String(peer.title || `session ${sessionId.slice(0, 8)}`),
        title: String(peer.title || ""), sessionId, subId: "", status: String(peer.status || "unknown"),
        cwd: peer.cwd || peer.project || "", folder: "", folderKey: "",
      };
      const displayName = target.customName || displayHint || target.name || `session ${sessionId.slice(0, 8)}`;
      const tabNumber = Number(target.tabNumber) || 0;
      const tabLabel = en
        ? (tabNumber > 0 ? `background tab #${tabNumber} "${displayName}"` : `background tab "${displayName}"`)
        : (tabNumber > 0 ? `后台标签 #${tabNumber}「${displayName}」` : `后台标签「${displayName}」`);
      const createdDetails = {
        created: true,
        sessionId,
        pid: target.pid,
        name: displayName,
        ...(tabNumber ? { tabNumber } : {}),
        requestedModel,
        actualModel: check.actualModel,
        fallback: false,
        ...(requestedEffort ? { reasoningEffort: requestedEffort, thinkingLevel: check.thinkingLevel || "" } : {}),
      };

      if (!prompt) {
        const message = tr(
          `Created a ${tabLabel} in the background (sessionId ${sessionId}, pid ${target.pid}); specified model "${requestedModel}", actual model "${check.actualModel}" (no fallback)${effortClause(check)}. It has no history from this conversation; send it a task with message_session (target ${sessionId} or "${displayName}").`,
          `已创建${tabLabel}（sessionId ${sessionId}，pid ${target.pid}），指定模型 "${requestedModel}"，实际模型 "${check.actualModel}"（未回退${effortClause(check)}）。新会话没有当前对话历史；可用 message_session（目标 ${sessionId} 或「${displayName}」）给它发任务。`,
        );
        return {
          content: [{ type: "text", text: message }],
          details: { ok: true, ...createdDetails, message },
        };
      }

      const send = typeof options.send === "function" ? (p, content, sig) => options.send(p, content, sig, c) : undefined;
      const deliveryTimeoutMs = Math.max(10, Number(options.deliveryTimeoutMs) || DEFAULT_CREATE_DELIVERY_TIMEOUT_MS);
      const controller = typeof AbortController === "function" ? new AbortController() : null;
      const onAbort = () => controller?.abort();
      if (signal?.aborted) controller?.abort();
      else signal?.addEventListener?.("abort", onAbort, { once: true });
      let timer;
      const { promise: timeoutResult, resolve: resolveTimeout } = Promise.withResolvers();
      timer = setTimeout(() => {
        controller?.abort();
        resolveTimeout({
          ok: false,
          reason: "delivery-timeout",
          message: tr(
            `The initial prompt delivery timed out after ${Math.round(deliveryTimeoutMs / 1000)}s.`,
            `初始任务投递在 ${Math.round(deliveryTimeoutMs / 1000)}s 后超时。`,
          ),
        });
      }, deliveryTimeoutMs);
      let delivery;
      try {
        delivery = await Promise.race([
          sendSessionMessage({
            target: sessionId,
            targets: [target],
            message: prompt,
            mode: "aside",
            advisory: false,
            guard,
            selfPid,
            sessionDir,
            roster,
            send,
            env,
            pi, ctx: c, signal: controller?.signal ?? signal,
            excludeSessionId: c?.sessionManager?.getSessionId?.() || options.excludeSessionId,
          }).catch((error) => ({
            ok: false,
            reason: "delivery-failed",
            message: error instanceof Error ? error.message : String(error ?? ""),
          })),
          timeoutResult,
        ]);
      } finally {
        clearTimeout(timer);
        signal?.removeEventListener?.("abort", onAbort);
      }
      if (delivery?.ok) {
        const path = delivery.path || `agent://${target.pid}?progress`;
        const message = tr(
          `Created a ${tabLabel} in the background (sessionId ${sessionId}, pid ${target.pid}); specified model "${requestedModel}", actual model "${check.actualModel}" (no fallback${effortClause(check)}), and delivered the initial prompt via aside (${path}).`,
          `已创建${tabLabel}（sessionId ${sessionId}，pid ${target.pid}），指定模型 "${requestedModel}"，实际模型 "${check.actualModel}"（未回退${effortClause(check)}），并通过 aside（${path}）投递了初始任务。`,
        );
        return {
          content: [{ type: "text", text: message }],
          details: {
            ok: true,
            ...createdDetails,
            promptDelivered: true,
            mode: delivery.mode || "aside",
            path,
            message,
          },
        };
      }
      const reason = delivery?.reason === "delivery-timeout"
        ? "delivery-timeout"
        : delivery?.reason === "wake-budget"
        ? "wake-budget"
        : "delivery-failed";
      const detailText = delivery?.message || delivery?.reason || "unknown error";
      const message = tr(
        `The ${tabLabel} was already created (sessionId ${sessionId}, pid ${target.pid}; specified model "${requestedModel}", actual model "${check.actualModel}", no fallback${effortClause(check)}), but delivering the initial prompt failed (${reason}): ${detailText} Do not call create_session again. Retry delivery with message_session (target ${sessionId}).`,
        `标签已创建（sessionId ${sessionId}，pid ${target.pid}；指定模型 "${requestedModel}"，实际模型 "${check.actualModel}"，未回退${effortClause(check)}），但初始任务投递失败（${reason}）：${detailText} 请勿再次调用 create_session；改用 message_session（目标 ${sessionId}）重试投递。`,
      );
      return {
        content: [{ type: "text", text: message }],
        details: {
          ok: false,
          ...createdDetails,
          reason,
          deliveryReason: delivery?.reason,
          delivery,
          message,
        },
      };
    },
  });
  return true;
}

export function installBuddyRelay(pi, options = {}) {
  return installSessionRelay(pi, { ...options, role: "buddy" });
}

export const installRelayTool = installBuddyRelay;
