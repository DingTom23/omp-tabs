// Project Buddy observation: fuse the launcher's .state beacon files, the
// subsession tree, native agent://peers?json (including git worktrees) and a
// tiny git status check into one compact, plain-text project snapshot.
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync, realpathSync } from "node:fs";
import { dirname, isAbsolute, join, resolve } from "node:path";
import { readWindowRoster } from "./omp-tabs-mesh.ts";
import { readSubsessionStates, readTree } from "./omp-tabs-tree.ts";

export const SNAPSHOT_TOKEN_BUDGET = 400;
export const SNAPSHOT_MARKER = "# Project snapshot";

export function canonicalPath(value) {
  const abs = resolve(String(value || "."));
  try {
    const real = realpathSync.native(abs);
    return process.platform === "win32" ? real.toLowerCase() : real;
  } catch {
    return process.platform === "win32" ? abs.toLowerCase() : abs;
  }
}

function git(cwd, args) {
  try {
    const r = spawnSync("git", ["-C", cwd, ...args], {
      encoding: "utf8", timeout: 1500, windowsHide: true, maxBuffer: 128 * 1024,
    });
    return r.status === 0 ? String(r.stdout || "").trim() : "";
  } catch {
    return "";
  }
}

export function gitCommonDir(cwd) {
  if (!cwd) return "";
  const rel = git(cwd, ["rev-parse", "--git-common-dir"]);
  return rel ? canonicalPath(isAbsolute(rel) ? rel : resolve(cwd, rel)) : "";
}

export function sameProject(a, b, commonA, commonB) {
  const ca = canonicalPath(a || "");
  const cb = canonicalPath(b || "");
  if (!ca || !cb) return false;
  if (ca === cb) return true;
  const ga = commonA === undefined ? gitCommonDir(a) : commonA;
  const gb = commonB === undefined ? gitCommonDir(b) : commonB;
  return Boolean(ga && gb && ga === gb);
}

export function readGitState(cwd) {
  if (!cwd) return { isRepo: false, branch: "", dirty: 0, changes: [], recent: [] };
  let branch = git(cwd, ["branch", "--show-current"]);
  if (!branch) branch = git(cwd, ["rev-parse", "--short", "HEAD"]);
  if (!branch) return { isRepo: false, branch: "", dirty: 0, changes: [], recent: [] };
  const status = git(cwd, ["status", "--porcelain"]);
  const rawLines = status ? status.split(/\r?\n/).filter(Boolean) : [];
  const changes = rawLines.slice(0, 6).map((line) => line.slice(3).trim().split(" -> ").pop());
  const log = git(cwd, ["log", "-n", "5", "--date=short", "--pretty=format:%h%x09%ad%x09%s"]);
  const recent = log ? log.split(/\r?\n/).filter(Boolean).map((line) => line.replace(/\t/g, " ")) : [];
  return { isRepo: true, branch, dirty: rawLines.length, changes, recent };
}

const STATUS_WORDS = {
  working: "working", active: "working", running: "working", busy: "working",
  waiting: "waiting", ask: "waiting", approval: "waiting",
  done: "completed", completed: "completed",
  error: "failed", failed: "failed",
  message: "message", new: "message",
  idle: "idle", paused: "idle", dormant: "dormant",
};

export function stateStatus(raw) {
  const text = String(raw ?? "").trim();
  if (!text) return "idle";
  let doc = null;
  try { doc = JSON.parse(text); } catch {}
  if (doc && typeof doc === "object" && !Array.isArray(doc)) {
    const mode = String(doc.mode || doc.state || "").toLowerCase();
    if (mode === "waiting" || doc.state === "waiting") return "waiting";
    if (mode === "working" || doc.state === "working") return "working";
    const states = [
      ...(Array.isArray(doc.recent) ? doc.recent.map((entry) => String(entry?.state || "")) : []),
      String(doc.state || ""),
    ];
    for (let i = states.length - 1; i >= 0; i--) {
      const s = states[i];
      if (s === "message") return "message";
      if (STATUS_WORDS[s]) return STATUS_WORDS[s];
    }
    return "idle";
  }
  return STATUS_WORDS[text.toLowerCase()] || "unknown";
}

function peerStatus(peer) {
  return STATUS_WORDS[String(peer?.status || "").toLowerCase()] || "idle";
}

function readJson(path) {
  try { return JSON.parse(readFileSync(path, "utf8")); } catch { return undefined; }
}

function cleanText(value, max = 120) {
  const s = String(value ?? "").replace(/[\p{Cc}\p{Cf}]+/gu, " ").replace(/\s+/gu, " ").trim();
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}

export function collectTabs(controlDir, options = {}) {
  if (!controlDir || !existsSync(controlDir)) return [];
  let names = [];
  try { names = readdirSync(controlDir); } catch { return []; }
  const groups = new Map();
  for (const name of names) {
    const m = /^(.*)\.(id|state|subs|role)$/.exec(name);
    if (!m) continue;
    const g = groups.get(m[1]) ?? { base: m[1], serial: 0 };
    g[m[2]] = join(controlDir, name);
    groups.set(m[1], g);
  }
  for (const g of groups.values()) {
    const m = /^(\d+)(?:\.|$)/.exec(g.base);
    g.serial = m ? Number(m[1]) : 0;
  }
  const sessionDir = options.sessionDir || "";
  const roster = readWindowRoster(controlDir);
  const rosterTabs = Array.isArray(roster?.tabs) ? roster.tabs : [];
  const states = sessionDir ? readSubsessionStates(sessionDir) : new Map();
  const tree = sessionDir ? readTree(sessionDir) : { overrides: {} };
  const selfPid = options.selfPid ?? process.pid;
  const excludeSessionId = String(options.excludeSessionId || "").trim();
  const isSelfTab = (id, pid) =>
    Boolean((excludeSessionId && id && id === excludeSessionId) ||
      (Number(pid) > 0 && Number(selfPid) > 0 && Number(pid) === Number(selfPid)));

  const buildTab = (spec) => {
    const id = String(spec.id || "").trim();
    let status = spec.dormant ? "dormant" : "idle";
    if (!spec.dormant && spec.statePath) {
      try { status = stateStatus(readFileSync(spec.statePath, "utf8")); } catch {}
    }
    let role = "";
    if (spec.rolePath) {
      try { role = readFileSync(spec.rolePath, "utf8").trim(); } catch {}
    }
    const subs = [];
    const snap = spec.subsPath ? readJson(spec.subsPath) : undefined;
    for (const sub of Array.isArray(snap?.subs) ? snap.subs : []) {
      if (!sub || typeof sub !== "object") continue;
      subs.push({
        id: String(sub.id || ""), name: cleanText(sub.name || sub.id || "sub", 60),
        state: cleanText(sub.state || "unknown", 20), sessionId: String(sub.sessionId || ""),
        activity: cleanText(sub.activity || "", 80), promoted: tree.overrides?.[sub.sessionId]?.promoted === true,
      });
    }
    for (const [sid, state] of states) {
      if (!id || state.parentId !== id) continue;
      if (subs.some((sub) => sub.sessionId === sid || (state.subId && sub.id === state.subId))) continue;
      subs.push({
        id: state.subId || "", name: cleanText(state.name || state.subId || "sub", 60),
        state: cleanText(state.state || "unknown", 20), sessionId: sid, activity: "",
        promoted: state.promoted || tree.overrides?.[sid]?.promoted === true,
      });
    }
    const number = Number(spec.number) || 0;
    const pid = Number(spec.pid) || 0;
    return {
      id,
      role: cleanText(role, 60),
      status,
      subs,
      serial: Number(spec.serial) || 0,
      base: spec.base || "",
      ...(number > 0 ? { number } : {}),
      ...(spec.buddy ? { buddy: true } : {}),
      ...(spec.dormant ? { dormant: true } : {}),
      ...(pid > 0 ? { pid } : {}),
      ...(spec.customName ? { customName: cleanText(spec.customName, 60) } : {}),
      ...(spec.title ? { title: cleanText(spec.title, 60) } : {}),
    };
  };

  const tabs = [];
  const consumed = new Set();
  const includedIds = new Set();
  if (rosterTabs.length) {
    for (const r of rosterTabs) {
      if (!r || typeof r !== "object") continue;
      const id = String(r.id || "").trim();
      const pid = Number(r.pid) || 0;
      if (isSelfTab(id, pid)) continue;
      const serial = Number(r.serial) || 0;
      let group;
      if (serial > 0) {
        group = groups.get(`${serial}.close`) ??
          [...groups.values()].find((g) => g.serial === serial && !consumed.has(g.base));
      }
      if (!group && id) {
        for (const g of groups.values()) {
          if (consumed.has(g.base)) continue;
          let gid = "";
          try { gid = g.id ? readFileSync(g.id, "utf8").trim() : ""; } catch {}
          if (gid === id) { group = g; break; }
        }
      }
      if (group) consumed.add(group.base);
      if (id) includedIds.add(id);
      tabs.push(buildTab({
        id, rolePath: group?.role, statePath: group?.state, subsPath: group?.subs,
        serial: serial || group?.serial || 0,
        base: group?.base || (serial > 0 ? `${serial}.close` : ""),
        number: r.number, customName: r.name, title: r.title,
        buddy: r.buddy, dormant: r.dormant, pid,
      }));
    }
  }
  const leftovers = [];
  for (const [base, g] of groups) {
    if (consumed.has(base)) continue;
    let id = "";
    try { id = g.id ? readFileSync(g.id, "utf8").trim() : ""; } catch {}
    if (excludeSessionId && id === excludeSessionId) continue;
    if (id && includedIds.has(id)) continue;
    // With roster.json present, anonymous state/subs groups are already covered
    // by roster entries (or their one-shot .id was consumed by the launcher).
    if (rosterTabs.length && !id) continue;
    if (!id && !g.state && !g.subs) continue;
    const rTab = id ? rosterTabs.find((r) => String(r?.id || "").trim() === id) : undefined;
    if (rTab && isSelfTab(id, Number(rTab.pid) || 0)) continue;
    if (id) includedIds.add(id);
    leftovers.push(buildTab({
      id, rolePath: g.role, statePath: g.state, subsPath: g.subs,
      serial: g.serial, base, number: rTab?.number, customName: rTab?.name,
      title: rTab?.title, buddy: rTab?.buddy, dormant: rTab?.dormant, pid: rTab?.pid,
    }));
  }
  leftovers.sort((a, b) => a.serial - b.serial || a.base.localeCompare(b.base));
  tabs.push(...leftovers);
  return tabs;
}

export function filterProjectPeers(peers, cwd, options = {}) {
  const current = canonicalPath(cwd || ".");
  const common = options.commonDir === undefined ? gitCommonDir(cwd) : options.commonDir;
  const selfPid = options.selfPid ?? process.pid;
  const excludeSessionId = String(options.excludeSessionId || "").trim();
  const out = [], seen = new Set(), cache = new Map();
  const commonOf = (p) => {
    const key = canonicalPath(p);
    if (!cache.has(key)) cache.set(key, gitCommonDir(p));
    return cache.get(key);
  };
  for (const peer of Array.isArray(peers) ? peers : []) {
    if (!peer || typeof peer !== "object") continue;
    const pid = Number(peer.pid) || 0;
    if (!pid || (options.includeSelf !== true && pid === selfPid)) continue;
    if (excludeSessionId && String(peer.sessionId || "").trim() === excludeSessionId) continue;
    const paths = [peer.project, peer.cwd].filter((p) => typeof p === "string" && p.trim());
    const match = paths.some((p) => canonicalPath(p) === current || Boolean(common && commonOf(p) === common));
    if (!match || seen.has(pid)) continue;
    seen.add(pid);
    out.push(peer);
  }
  return out;
}

export function contentText(content) {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .map((part) => (typeof part === "string" ? part : part?.type === "text" && typeof part.text === "string" ? part.text : ""))
    .filter(Boolean).join("\n");
}

let lastNativePeersError = "";

export function getLastNativePeersError() {
  return lastNativePeersError;
}

export async function readNativePeers(pi, ctx, signal, options = {}) {
  const path = options.allProjects === true ? "agent://peers?all&json" : "agent://peers?json";
  const retries = Math.max(0, Math.min(5, Number(options.retries ?? 2)));
  const retryDelayMs = Math.max(0, Number(options.retryDelayMs ?? 80));
  let lastError = "";

  const attempt = async () => {
    const invokers = [];
    // OMP exposes ctx.invokeTool when the current invocation can delegate to a
    // native built-in; prefer it because it is bound to the current session.
    if (typeof ctx?.invokeTool === "function") {
      invokers.push(async () => await ctx.invokeTool("read", { path }, { signal }));
    }
    const registry = pi?.pi?.AgentRegistry?.global?.();
    const entries = registry?.list?.() ?? [];
    const withRead = entries.filter((e) => e?.session?.getToolByName?.("read")?.execute);
    const currentSessionId = String(ctx?.sessionManager?.getSessionId?.() || ctx?.sessionId || "").trim();
    const sessionIdOf = (e) => String(e?.session?.sessionManager?.getSessionId?.() || e?.session?.sessionId || "").trim();
    const chosen = withRead.find((e) => currentSessionId && sessionIdOf(e) === currentSessionId) ??
      withRead.find((e) => e?.id === "Main" && !e?.parentId) ??
      withRead.find((e) => e?.id === "Main") ??
      withRead.find((e) => e?.kind === "main") ??
      withRead[0];
    if (chosen) {
      const tool = chosen.session.getToolByName("read");
      const callId = `omp-tabs-buddy-peers-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
      invokers.push(async () => await tool.execute(callId, { path }, signal, undefined, {
        ...(ctx && typeof ctx === "object" ? ctx : {}),
        programmatic: true,
      }));
    }
    if (!invokers.length) {
      lastError = "no current-session read tool is available for agent://peers";
      return undefined;
    }
    for (const invoke of invokers) {
      let result;
      try {
        result = await invoke();
      } catch (err) {
        lastError = `reading agent://peers failed: ${err instanceof Error ? err.message : String(err ?? "")}`;
        continue;
      }
      if (result?.isError) {
        lastError = `reading agent://peers returned an error: ${contentText(result?.content).trim().slice(0, 200) || "unknown error"}`;
        continue;
      }
      const text = contentText(result?.content).trim();
      try {
        const parsed = JSON.parse(text);
        if (Array.isArray(parsed)) {
          lastError = "";
          return parsed;
        }
        lastError = "agent://peers response was not a JSON array";
      } catch {
        lastError = `agent://peers response was not JSON: ${text.slice(0, 120)}`;
      }
    }
    return undefined;
  };

  for (let i = 0; i <= retries; i++) {
    if (signal?.aborted) break;
    const peers = await attempt();
    if (Array.isArray(peers)) {
      lastNativePeersError = "";
      return peers;
    }
    if (i < retries && retryDelayMs > 0) {
      await new Promise((resolve) => setTimeout(resolve, retryDelayMs));
    }
  }
  lastNativePeersError = lastError || "agent://peers lookup failed";
  try { options.onError?.(lastNativePeersError); } catch {}
  return [];
}

function gitFor(cwd, options) {
  if (typeof options.git === "function") return options.git(cwd);
  if (options.git && typeof options.git === "object") return options.git;
  return readGitState(cwd);
}

export function collectProjectObservation(options = {}) {
  const cwd = options.cwd || process.cwd();
  const sessionDir = options.sessionDir || "";
  const selfPid = options.selfPid ?? process.pid;
  const excludeSessionId = String(options.excludeSessionId || "").trim();
  const tabs = collectTabs(options.controlDir || "", { sessionDir, excludeSessionId, selfPid });
  const peers = Array.isArray(options.peers)
    ? (options.filterPeers === false
      ? options.peers
      : filterProjectPeers(options.peers, cwd, { ...options, selfPid, excludeSessionId }))
    : [];
  const live = tabs.map((tab) => ({ ...tab }));
  for (const peer of peers) {
    if (!peer || typeof peer !== "object") continue;
    const pid = Number(peer.pid) || 0;
    const sessionId = String(peer.sessionId || "").trim();
    if (sessionId && sessionId === excludeSessionId) continue;
    if (pid && pid === Number(selfPid)) continue;
    const existing = live.find((tab) =>
      (sessionId && tab.id === sessionId) ||
      (pid && (Number(tab.peerPid) === pid || Number(tab.pid) === pid)));
    if (existing) {
      if (!existing.title && peer.title) existing.title = cleanText(peer.title, 60);
      existing.peerPid = pid;
      if (existing.status === "idle" || existing.status === "dormant") {
        existing.status = peerStatus(peer);
        delete existing.dormant;
      }
      continue;
    }
    live.push({
      id: sessionId || `pid:${pid}`, role: "", title: cleanText(peer.title || "", 60),
      status: peerStatus(peer), subs: [], peerPid: pid, ...(pid ? { pid } : {}),
      peerCwd: peer.cwd || peer.project || "",
    });
  }
  return {
    at: Number(options.now) || Date.now(), cwd, sessionDir, git: gitFor(cwd, options), tabs: live, peers,
    tree: sessionDir ? readTree(sessionDir) : { overrides: {} },
  };
}

export function estimateTokens(text) {
  let cjk = 0, other = 0;
  for (const ch of String(text ?? "")) {
    const cp = ch.codePointAt(0);
    if ((cp >= 0x2e80 && cp <= 0x9fff) || (cp >= 0xac00 && cp <= 0xd7af) ||
        (cp >= 0x3040 && cp <= 0x30ff) || (cp >= 0xf900 && cp <= 0xfaff)) cjk++;
    else other++;
  }
  return Math.ceil(cjk + other / 4);
}

function fitLines(lines, maxTokens) {
  const out = [];
  for (const line of lines) {
    const clipped = cleanText(line, 170);
    if (estimateTokens([...out, clipped].join("\n")) <= maxTokens) {
      out.push(clipped);
      continue;
    }
    let text = clipped;
    while (text && estimateTokens([...out, text + "…"].join("\n")) > maxTokens) text = text.slice(0, -1);
    if (text) out.push(text + "…");
    break;
  }
  while (out.length && estimateTokens(out.join("\n")) > maxTokens) out.pop();
  return out.join("\n");
}

export function buildProjectSnapshot(observation, options = {}) {
  const maxTokens = Math.max(40, Number(options.maxTokens) || SNAPSHOT_TOKEN_BUDGET);
  const git = observation?.git ?? {};
  const lines = [];
  const day = new Date(observation?.at || Date.now()).toISOString().slice(0, 10);
  lines.push(`${SNAPSHOT_MARKER} (${day})`);
  if (git.isRepo) {
    const dirty = git.dirty ? ` · dirty ${git.dirty}${git.changes?.length ? ` (${git.changes.slice(0, 3).join(", ")})` : ""}` : " · clean";
    lines.push(`Branch: ${git.branch || "?"}${dirty}`);
  } else {
    lines.push("Branch: (not a git repository)");
  }
  const tabs = Array.isArray(observation?.tabs) ? observation.tabs : [];
  lines.push(`Tabs (${tabs.length}):`);
  lines.push("Identity: use stable id / name / pid in memory and references. #N is the current display position only and renumbers when tabs close.");
  for (const tab of tabs.slice(0, 12)) {
    const rawId = String(tab.id || "").trim();
    const compactId = rawId.replace(/-/g, "");
    const pid = Number(tab.pid) || 0;
    const stableId = rawId && !rawId.startsWith("pid:")
      ? (/^[0-9a-f]{4,}$/i.test(compactId) ? compactId.slice(0, 8) : cleanText(rawId, 16))
      : "";
    const label = cleanText(tab.customName || tab.title || tab.role || stableId || (pid ? `pid ${pid}` : "unnamed"), 56);
    const subs = (tab.subs ?? []).slice(0, 4).map((sub) => `${sub.id ? sub.id + " " : ""}${sub.name}[${sub.state}${sub.promoted ? ",promoted" : ""}]`);
    if ((tab.subs?.length ?? 0) > 4) subs.push(`+${tab.subs.length - 4}`);
    const identity = stableId ? ` · id ${stableId}` : pid ? ` · pid ${pid}` : "";
    const display = !tab.buddy && tab.number > 0 ? ` · display #${tab.number}` : "";
    const badge = tab.buddy ? `◇ Buddy ${tab.status}` : tab.status;
    lines.push(`- [${badge}] ${label}${identity}${display}${subs.length ? ` · subs: ${subs.join("; ")}` : ""}`);
  }
  if (tabs.length > 12) lines.push(`- … +${tabs.length - 12} more tabs`);
  if (Array.isArray(git.recent) && git.recent.length) {
    lines.push("Recent commits:");
    for (const commit of git.recent.slice(0, 5)) lines.push(`- ${cleanText(commit, 110)}`);
  }
  return fitLines(lines, maxTokens);
}

export function projectOverviewText(options = {}) {
  return buildProjectSnapshot(collectProjectObservation(options), options);
}

export function installBuddyObserve(pi, options = {}) {
  const env = options.env ?? process.env;
  if (env.OMP_TABS_BUDDY !== "1") return false;
  const T = pi.typebox?.Type;
  if (!pi.registerTool || !T) return false;
  pi.registerTool({
    name: "project_overview",
    label: "Project overview",
    loadMode: "essential",
    description:
      "Return the latest compact project snapshot: git branch and dirty state, active/waiting/failed/completed tabs and subsession tree, same-project peers (including worktrees), and recent commits. Each tab lists a stable session id/name/pid; #N is only the current display position and renumbers when tabs close.",
    parameters: T.Object({}),
    async execute(_callId, _params, signal, _onUpdate, ctx) {
      const c = ctx ?? options.getContext?.();
      const cwd = c?.sessionManager?.getCwd?.() || c?.cwd || options.cwd || process.cwd();
      const sessionDir = c?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
      const controlDir = options.controlDir || (options.channel ? dirname(options.channel) : "");
      const selfPid = options.selfPid ?? process.pid;
      const excludeSessionId = c?.sessionManager?.getSessionId?.() || options.excludeSessionId || "";
      let peers = options.peers;
      if (!Array.isArray(peers)) {
        try {
          const injected = typeof options.listPeers === "function" ? await options.listPeers(c, signal) : undefined;
          const raw = injected !== undefined ? injected : await readNativePeers(pi, c, signal);
          peers = filterProjectPeers(raw, cwd, { selfPid, excludeSessionId });
        } catch {
          peers = [];
        }
      } else if (options.filterPeers !== false) {
        peers = filterProjectPeers(peers, cwd, { selfPid, excludeSessionId });
      }
      const text = projectOverviewText({
        cwd, sessionDir, controlDir, peers, filterPeers: false,
        excludeSessionId, selfPid, git: options.git,
      });
      return { content: [{ type: "text", text }] };
    },
  });
  return true;
}

export const installObserveTools = installBuddyObserve;
