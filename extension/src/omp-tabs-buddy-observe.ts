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
  working: "active", active: "active", running: "active", busy: "active",
  waiting: "waiting", ask: "waiting", approval: "waiting",
  done: "completed", completed: "completed",
  error: "failed", failed: "failed",
  message: "message", new: "message",
  idle: "idle", paused: "idle",
};

export function stateStatus(raw) {
  const text = String(raw ?? "").trim();
  if (!text) return "idle";
  let doc = null;
  try { doc = JSON.parse(text); } catch {}
  if (doc && typeof doc === "object" && !Array.isArray(doc)) {
    const mode = String(doc.mode || doc.state || "").toLowerCase();
    if (mode === "waiting" || doc.state === "waiting") return "waiting";
    if (mode === "working" || doc.state === "working") return "active";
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
    const g = groups.get(m[1]) ?? {};
    g[m[2]] = join(controlDir, name);
    groups.set(m[1], g);
  }
  const sessionDir = options.sessionDir || "";
  const roster = readWindowRoster(controlDir);
  const rosterTabs = Array.isArray(roster?.tabs) ? roster.tabs : [];
  const states = sessionDir ? readSubsessionStates(sessionDir) : new Map();
  const tree = sessionDir ? readTree(sessionDir) : { overrides: {} };
  const tabs = [];
  for (const [base, g] of groups) {
    let id = "";
    try { id = g.id ? readFileSync(g.id, "utf8").trim() : ""; } catch {}
    if (options.excludeSessionId && id === options.excludeSessionId) continue;
    if (!id && !g.state && !g.subs) continue;
    let status = "idle";
    try { status = g.state ? stateStatus(readFileSync(g.state, "utf8")) : "idle"; } catch {}
    let role = "";
    try { role = g.role ? readFileSync(g.role, "utf8").trim() : ""; } catch {}
    const subs = [];
    const snap = g.subs ? readJson(g.subs) : undefined;
    for (const sub of Array.isArray(snap?.subs) ? snap.subs : []) {
      if (!sub || typeof sub !== "object") continue;
      subs.push({
        id: String(sub.id || ""), name: cleanText(sub.name || sub.id || "sub", 60),
        state: cleanText(sub.state || "unknown", 20), sessionId: String(sub.sessionId || ""),
        activity: cleanText(sub.activity || "", 80), promoted: tree.overrides?.[sub.sessionId]?.promoted === true,
      });
    }
    for (const [sid, state] of states) {
      if (state.parentId !== id) continue;
      if (subs.some((sub) => sub.sessionId === sid || (state.subId && sub.id === state.subId))) continue;
      subs.push({
        id: state.subId || "", name: cleanText(state.name || state.subId || "sub", 60),
        state: cleanText(state.state || "unknown", 20), sessionId: sid, activity: "",
        promoted: state.promoted || tree.overrides?.[sid]?.promoted === true,
      });
    }
    const serial = Number(base.split(".")[0]) || 0;
    const rTab = id ? rosterTabs.find((r) => r.id === id) : undefined;
    tabs.push({
      id, role: cleanText(role, 60), status, subs, serial, base,
      ...(rTab && !rTab.buddy && rTab.number > 0 ? { number: rTab.number } : {}),
      ...(rTab?.name ? { customName: cleanText(rTab.name, 60) } : {}),
    });
  }
  tabs.sort((a, b) => a.serial - b.serial || a.base.localeCompare(b.base));
  return tabs;
}

export function filterProjectPeers(peers, cwd, options = {}) {
  const current = canonicalPath(cwd || ".");
  const common = options.commonDir === undefined ? gitCommonDir(cwd) : options.commonDir;
  const out = [], seen = new Set(), cache = new Map();
  const commonOf = (p) => {
    const key = canonicalPath(p);
    if (!cache.has(key)) cache.set(key, gitCommonDir(p));
    return cache.get(key);
  };
  for (const peer of Array.isArray(peers) ? peers : []) {
    if (!peer || typeof peer !== "object") continue;
    const pid = Number(peer.pid) || 0;
    if (!pid || (options.includeSelf !== true && pid === (options.selfPid ?? process.pid))) continue;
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

export async function readNativePeers(pi, ctx, signal, options = {}) {
  const registry = pi?.pi?.AgentRegistry?.global?.();
  const entries = registry?.list?.() ?? [];
  const me = entries.find((e) => e?.id === "Main" && e?.session) ?? entries.find((e) => e?.session);
  const tool = me?.session?.getToolByName?.("read");
  if (!tool?.execute) return [];
  const callId = `omp-tabs-buddy-peers-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
  const path = options.allProjects === true ? "agent://peers?all&json" : "agent://peers?json";
  const result = await tool.execute(callId, { path }, signal, undefined, ctx);
  if (result?.isError) return [];
  try {
    const parsed = JSON.parse(contentText(result?.content).trim());
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    return [];
  }
}

function gitFor(cwd, options) {
  if (typeof options.git === "function") return options.git(cwd);
  if (options.git && typeof options.git === "object") return options.git;
  return readGitState(cwd);
}

export function collectProjectObservation(options = {}) {
  const cwd = options.cwd || process.cwd();
  const sessionDir = options.sessionDir || "";
  const tabs = collectTabs(options.controlDir || "", { sessionDir, excludeSessionId: options.excludeSessionId });
  const peers = Array.isArray(options.peers)
    ? (options.filterPeers === false ? options.peers : filterProjectPeers(options.peers, cwd, options))
    : [];
  const live = tabs.map((tab) => ({ ...tab }));
  for (const peer of peers) {
    const pid = Number(peer.pid) || 0;
    const sessionId = String(peer.sessionId || "");
    const existing = live.find((tab) => sessionId && tab.id === sessionId);
    if (existing) {
      if (!existing.role && peer.title) existing.title = cleanText(peer.title, 60);
      existing.peerPid = pid;
      existing.status = existing.status === "idle" ? peerStatus(peer) : existing.status;
      continue;
    }
    live.push({
      id: sessionId || `pid:${pid}`, role: "", title: cleanText(peer.title || "", 60),
      status: peerStatus(peer), subs: [], peerPid: pid, peerCwd: peer.cwd || peer.project || "",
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
  for (const tab of tabs.slice(0, 12)) {
    const label = cleanText(tab.customName || tab.title || tab.role || String(tab.id || "").replace(/-/g, "").slice(0, 8) || "?", 56);
    const subs = (tab.subs ?? []).slice(0, 4).map((sub) => `${sub.id ? sub.id + " " : ""}${sub.name}[${sub.state}${sub.promoted ? ",promoted" : ""}]`);
    if ((tab.subs?.length ?? 0) > 4) subs.push(`+${tab.subs.length - 4}`);
    const id = String(tab.id || "").replace(/-/g, "").slice(0, 8);
    const badge = tab.number > 0 ? `#${tab.number} ${tab.status}` : tab.status;
    lines.push(`- [${badge}] ${label}${id ? ` (${id})` : ""}${subs.length ? ` · subs: ${subs.join("; ")}` : ""}`);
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
      "Return the latest compact project snapshot: git branch and dirty state, active/waiting/failed/completed tabs and subsession tree, same-project peers (including worktrees), and recent commits.",
    parameters: T.Object({}),
    async execute(_callId, _params, signal, _onUpdate, ctx) {
      const c = ctx ?? options.getContext?.();
      const cwd = c?.sessionManager?.getCwd?.() || c?.cwd || options.cwd || process.cwd();
      const sessionDir = c?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
      const controlDir = options.controlDir || (options.channel ? dirname(options.channel) : "");
      let peers = options.peers;
      if (!Array.isArray(peers)) {
        try {
          const raw = await (options.listPeers?.(c, signal) ?? readNativePeers(pi, c, signal));
          peers = filterProjectPeers(raw, cwd, { selfPid: options.selfPid });
        } catch {
          peers = [];
        }
      } else if (options.filterPeers !== false) {
        peers = filterProjectPeers(peers, cwd, { selfPid: options.selfPid });
      }
      const text = projectOverviewText({
        cwd, sessionDir, controlDir, peers, filterPeers: false,
        excludeSessionId: c?.sessionManager?.getSessionId?.() || options.excludeSessionId,
        git: options.git,
      });
      return { content: [{ type: "text", text }] };
    },
  });
  return true;
}

export const installObserveTools = installBuddyObserve;
