// Native AgentMesh (OMP IRC) routing and address helpers. Each OMP process
// joins the mesh under its own pid; child sessions learn the parent's pid and
// their siblings through a small routes.json inside their private bridge dir.
import { mkdirSync, readdirSync, readFileSync, renameSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";

export const ROUTES_FILE = "routes.json";
export const PENDING_REPORT_FILE = "pending-report.json";
export const ROSTER_FILE = "roster.json";
export const SESSION_UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function routesPath(bridgeDir) {
  return join(bridgeDir, ROUTES_FILE);
}

export function pendingReportPath(bridgeDir) {
  return join(bridgeDir, PENDING_REPORT_FILE);
}

export function writeJsonAtomic(file, value) {
  const tmp = file + ".tmp-" + process.pid + "-" + Math.random().toString(36).slice(2, 8);
  const payload = JSON.stringify(value);
  writeFileSync(tmp, payload, { mode: 0o600 });
  try {
    renameSync(tmp, file);
  } catch (error) {
    // Windows can briefly refuse rename with EPERM/EBUSY while a reader or
    // indexer holds the destination. Writing the destination directly is a
    // non-atomic but real success: report it as success so callers never see
    // a failed result while the file already holds the new value.
    try {
      writeFileSync(file, payload, { mode: 0o600 });
    } catch {
      try {
        unlinkSync(tmp);
      } catch {}
      throw error;
    }
    try {
      unlinkSync(tmp);
    } catch {}
  }
}

export function writeRoutes(bridgeDir, routes) {
  if (!bridgeDir) return false;
  try {
    mkdirSync(bridgeDir, { recursive: true, mode: 0o700 });
    writeJsonAtomic(routesPath(bridgeDir), routes);
    return true;
  } catch {
    return false;
  }
}

export function readRoutes(bridgeDir) {
  if (!bridgeDir) return undefined;
  try {
    const data = JSON.parse(readFileSync(routesPath(bridgeDir), "utf8"));
    return data && typeof data === "object" && !Array.isArray(data) ? data : undefined;
  } catch {
    return undefined;
  }
}

export function writePendingReport(bridgeDir, value) {
  if (!bridgeDir) return false;
  try {
    writeJsonAtomic(pendingReportPath(bridgeDir), value ?? { at: Date.now() });
    return true;
  } catch {
    return false;
  }
}

const CLAIM_RE = /^pending-report\.json\.claim-/;

/**
 * Atomically claim and remove the marker for the parent-launched turn, if any.
 * Concurrent parent/child consumers each try to rename the same source; only
 * one rename can succeed, so a marker is delivered at most once. A claim whose
 * turnId does not match expectedTurnId is put back for its real turn.
 */
export function consumePendingReport(bridgeDir, expectedTurnId) {
  if (!bridgeDir) return undefined;
  const file = pendingReportPath(bridgeDir);
  const claim = `${file}.claim-${process.pid}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
  try {
    renameSync(file, claim);
  } catch {
    return undefined;
  }
  let raw;
  try {
    raw = readFileSync(claim, "utf8");
  } catch {
    raw = "";
  }
  let parsed;
  try {
    const value = JSON.parse(raw);
    parsed = value && typeof value === "object" ? value : {};
  } catch {
    parsed = {};
  }
  if (expectedTurnId && parsed.turnId && parsed.turnId !== expectedTurnId) {
    // Do not steal a marker written for a different turn; restore it.
    try {
      renameSync(claim, file);
    } catch {
      try {
        unlinkSync(claim);
      } catch {}
    }
    return undefined;
  }
  try {
    unlinkSync(claim);
  } catch {}
  return parsed;
}

export function clearPendingReport(bridgeDir) {
  if (!bridgeDir) return;
  const file = pendingReportPath(bridgeDir);
  try {
    unlinkSync(file);
  } catch {}
  try {
    for (const name of readdirSync(bridgeDir)) {
      if (name.startsWith("pending-report.json.claim-") || CLAIM_RE.test(name)) {
        try {
          unlinkSync(join(bridgeDir, name));
        } catch {}
      }
    }
  } catch {}
}

export function pidOf(value) {
  const raw = String(value ?? "")
    .trim()
    .replace(/^agent:\/\//i, "")
    .split(/[?#]/, 1)[0];
  const head = raw.split("/", 1)[0];
  return /^\d+$/.test(head) ? Number(head) : 0;
}

/**
 * Build a readable label for a pid / agent address. Numeric pids are resolved
 * through the caller's local route map (main pid, managed children, siblings).
 */
export function labelParty(value, resolve, main, en = true) {
  const raw = String(value ?? "").trim();
  if (!raw) return "";
  const cleaned = raw.replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0];
  const slash = cleaned.indexOf("/");
  const head = slash >= 0 ? cleaned.slice(0, slash) : cleaned;
  const tail = slash >= 0 ? cleaned.slice(slash + 1) : "";
  let name;
  try {
    name = resolve?.(raw);
  } catch {}
  if (!name && head !== raw) {
    try {
      name = resolve?.(head);
    } catch {}
  }
  if (!name && /^\d+$/.test(head)) {
    const pid = Number(head);
    if (pid === process.pid) name = main;
    else {
      try {
        name = resolve?.(head) ?? resolve?.(pid);
      } catch {}
    }
  }
  if (!name) return raw;
  return tail ? `${name}/${tail}` : name;
}

/** Resolve a logical route name or pid/session id inside a child's route table. */
export function routeName(routes, query, main) {
  const raw = String(query ?? "").trim();
  if (!raw) return undefined;
  const cleaned = raw.replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0];
  const head = cleaned.split("/", 1)[0];
  const low = head.toLowerCase();
  if (low === "parent" || low === "main" || head === "主会话") return routes?.parent?.name || main;
  if (low === "self") return routes?.self?.name;
  if (routes?.parent) {
    const pid = Number(head);
    if ((/^\d+$/.test(head) && pid === routes.parent.pid) || head === routes.parent.sessionId) {
      return routes.parent.name || main;
    }
  }
  if (routes?.self) {
    if (head === routes.self.subId || head === routes.self.sessionId) return routes.self.name;
  }
  for (const sibling of routes?.siblings ?? []) {
    if (!sibling || typeof sibling !== "object") continue;
    if (
      head === sibling.subId ||
      head === sibling.sessionId ||
      (/^\d+$/.test(head) && Number(head) === sibling.pid) ||
      (sibling.name && low === String(sibling.name).toLowerCase())
    ) {
      return sibling.name || sibling.subId;
    }
  }
  return undefined;
}

/** Resolve a target for send_message: logical name, pid string, or agent:// URL. */
export function resolveRouteTarget(routes, target, main) {
  const raw = String(target ?? "").trim();
  // Only agent:// URLs carry a query/fragment suffix; stripping ?/# from bare
  // targets turned "#3" and "?progress" into an empty head and delivered them
  // to the parent session.
  const isUrl = /^agent:\/\//i.test(raw);
  const cleaned = isUrl ? raw.replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0] : raw;
  const head = cleaned.split("/", 1)[0];
  const low = head.toLowerCase();
  if (!head) return undefined;
  if (low === "parent" || low === "main" || head === "主会话" || head === routes?.parent?.sessionId) {
    const pid = Number(routes?.parent?.pid) || 0;
    return pid > 0 ? { name: routes?.parent?.name || main, pid } : undefined;
  }
  if (/^\d+$/.test(head)) {
    const pid = Number(head);
    if (!pid) return undefined;
    if (Number(routes?.parent?.pid) === pid) return { name: routes?.parent?.name || main, pid };
    for (const sibling of routes?.siblings ?? []) {
      if (!sibling || typeof sibling !== "object") continue;
      if (Number(sibling.pid) === pid) return { name: sibling.name || sibling.subId || `pid ${pid}`, pid };
    }
    return undefined;
  }
  const byId = SESSION_UUID_RE.test(head);
  for (const sibling of routes?.siblings ?? []) {
    if (!sibling || typeof sibling !== "object") continue;
    if (
      head === sibling.sessionId ||
      (!byId && (head === sibling.subId || (sibling.name && low === String(sibling.name).toLowerCase())))
    ) {
      const pid = Number(sibling.pid) || 0;
      return pid > 0 ? { name: sibling.name || sibling.subId, pid } : undefined;
    }
  }
  if (routes?.self && (head === routes.self.subId || head === routes.self.sessionId || low === String(routes.self.name ?? "").toLowerCase())) {
    return undefined; // never send to self
  }
  return undefined;
}

/** Read OMP's effective task.crossInstance setting (default true). */
export function detectCrossInstance(pi, env = process.env) {
  const forced = String(env.OMP_TABS_CROSS_INSTANCE ?? "").trim().toLowerCase();
  if (forced === "1" || forced === "true" || forced === "on") return true;
  if (forced === "0" || forced === "false" || forced === "off") return false;
  try {
    const registry = pi?.pi?.AgentRegistry?.global?.();
    const entries = registry?.list?.() ?? [];
    const me = entries.find((entry) => entry?.session?.settings) ?? entries[0];
    const settings = me?.session?.settings;
    if (!settings) return true;
    const project = settings.getProjectSettings?.() ?? {};
    const global = settings.getGlobalSettings?.() ?? {};
    const pick = (value) => (value && typeof value === "object" ? value.task?.crossInstance : undefined);
    const projectValue = pick(project);
    if (typeof projectValue === "boolean") return projectValue;
    const globalValue = pick(global);
    if (typeof globalValue === "boolean") return globalValue;
  } catch {
    /* hosts without the settings registry keep OMP's default */
  }
  return true;
}

const rosterCache = new Map();
const graphemeSegmenter = new Intl.Segmenter(undefined, { granularity: "grapheme" });

function textWidth(text) {
  if (typeof Bun !== "undefined" && typeof Bun.stringWidth === "function") return Bun.stringWidth(text);
  return [...String(text ?? "")].length;
}

function truncateWidth(text, maxCols) {
  const s = String(text ?? "");
  const limit = Math.max(1, Number(maxCols) || 1);
  if (textWidth(s) <= limit) return s;
  if (limit === 1) return "…";
  let out = "";
  let cols = 0;
  for (const { segment } of graphemeSegmenter.segment(s)) {
    const w = textWidth(segment);
    if (cols + w > limit - 1) break;
    out += segment;
    cols += w;
  }
  return out.trimEnd() + "…";
}

function stripPlain(value, max = 120) {
  const s = String(value ?? "")
    .replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return [...s].slice(0, max).join("");
}

function stripLeadingEmoji(text) {
  return String(text ?? "").replace(/^[\p{Extended_Pictographic}\p{So}\uFE0F\u200D\s]+/u, "").trim();
}

function normalizeMatch(text) {
  return stripLeadingEmoji(stripPlain(text, 160)).toLowerCase();
}

/**
 * Read this window's ephemeral roster.json from controlDir, cached by mtime+size
 * so synchronous paint hooks stay cheap. Returns undefined if absent/invalid.
 */
export function readWindowRoster(controlDir) {
  if (!controlDir) return undefined;
  const file = join(controlDir, ROSTER_FILE);
  try {
    const st = statSync(file);
    const stamp = `${st.mtimeMs}:${st.size}`;
    const cached = rosterCache.get(file);
    if (cached && cached.stamp === stamp) return cached.doc;
    const raw = JSON.parse(readFileSync(file, "utf8"));
    if (!raw || typeof raw !== "object" || !Array.isArray(raw.tabs)) {
      rosterCache.delete(file);
      return undefined;
    }
    const tabs = raw.tabs
      .filter((t) => t && typeof t === "object")
      .map((t) => ({
        number: Number(t.number) || 0,
        id: typeof t.id === "string" ? t.id : "",
        pid: Number(t.pid) || 0,
        name: typeof t.name === "string" ? t.name : "",
        title: typeof t.title === "string" ? t.title : "",
        buddy: Boolean(t.buddy),
        dormant: Boolean(t.dormant),
        serial: Number(t.serial) || 0,
      }));
    const doc = { folder: typeof raw.folder === "string" ? raw.folder : "", tabs };
    rosterCache.set(file, { stamp, doc });
    return doc;
  } catch {
    rosterCache.delete(file);
    return undefined;
  }
}

// A malformed link must never be reinterpreted as a name, PID or tab number.
export function sessionTargetText(target) {
  const raw = String(target ?? "").trim();
  if (!raw.startsWith("session://")) return raw;
  const id = raw.slice("session://".length);
  return SESSION_UUID_RE.test(id) ? id : "";
}

// Let OMP parse the token, render the session chip and persist its URL. The
// window position and title are only for choosing a tab, never for routing.
export function withTabMentions(provider, controlDir) {
  if (!provider.trySyncMentionCompletion) return provider;

  function prependTab(snapshot) {
    if (snapshot?.query?.trigger !== "#" || !/^#[1-9]\d*$/.test(snapshot.prefix)) return snapshot;
    const number = Number(snapshot.prefix.slice(1));
    const tab = readWindowRoster(controlDir)?.tabs.find((t) => !t.buddy && t.number === number);
    if (!tab || !SESSION_UUID_RE.test(tab.id)) return snapshot;

    const value = `session://${tab.id}`;
    if (snapshot.items[0]?.value === value) return snapshot;
    const label = `Tab #${number}`;
    const detail = stripPlain(tab.name || tab.title) || tab.id.slice(0, 8);
    const pickerItem = { id: `session:${tab.id}`, label, detail, icon: "message" };
    const item = {
      category: "vcs", tier: 1, value, insertText: value, appendSpace: true,
      label, description: detail, nativeDetail: detail, icon: "◇", iconName: "message", pickerItem,
    };
    const { mention } = snapshot;
    return {
      ...snapshot,
      items: [item, ...snapshot.items],
      mention: { ...mention, pickerItems: [pickerItem, ...mention.pickerItems], order: [pickerItem.id, ...mention.order] },
    };
  }

  // GitHub search can replace the initial menu several times as results arrive.
  const sync = (...args) => prependTab(provider.trySyncMentionCompletion(...args));
  const suggest = async (lines, line, col, signal, onPartial, lock) => {
    const partial = onPartial && ((snapshot) => onPartial(prependTab(snapshot)));
    return prependTab(await provider.getMentionSuggestions(lines, line, col, signal, partial, lock));
  };
  return new Proxy(provider, {
    get(target, key) {
      if (key === "trySyncMentionCompletion") return sync;
      if (key === "getMentionSuggestions" && target.getMentionSuggestions) return suggest;
      // Native methods access private fields on the original provider.
      const value = target[key];
      return typeof value === "function" ? value.bind(target) : value;
    },
  });
}

/** Extract a short project folder name from POSIX or Windows paths. */
export function folderOf(cwd, maxCols = 12) {
  const raw = String(cwd ?? "").trim().replace(/[\\/]+$/, "");
  if (!raw) return "";
  const parts = raw.split(/[\\/]+/).filter(Boolean);
  const name = parts.length ? parts[parts.length - 1] : basename(raw);
  return truncateWidth(stripPlain(name, 80), maxCols);
}

/**
 * Stable, untruncated folder basename used as the addressing key in
 * `<folder>:<pid>` anchors. Display code keeps using folderOf().
 */
export function folderKey(cwd) {
  const raw = String(cwd ?? "").trim().replace(/[\\/]+$/, "");
  if (!raw) return "";
  const parts = raw.split(/[\\/]+/).filter(Boolean);
  const name = parts.length ? parts[parts.length - 1] : basename(raw);
  return stripPlain(name, 200);
}

/** Strip ANSI, control chars and leading emoji, then truncate by display width. */
export function cleanShortTitle(value, maxCols = 10) {
  const cleaned = stripLeadingEmoji(stripPlain(value, 160));
  if (!cleaned) return "";
  return truncateWidth(cleaned, maxCols);
}

/**
 * Parse compact addressing anchors:
 *   #3           -> { kind: "tabNumber", number: 3 }
 *   zzz:32912    -> { kind: "scopedPid", folder: "zzz", pid: 32912 }
 */
export function parseScopedTarget(raw) {
  const text = String(raw ?? "").trim();
  const tabMatch = /^#([1-9]\d*)$/.exec(text);
  if (tabMatch) return { kind: "tabNumber", number: Number(tabMatch[1]) };
  // Split at the last colon so folder names may contain spaces, '#', ':' or
  // CJK characters; '/' and '\' are path separators and never part of a
  // basename (also prevents "agent://123" from parsing as a scoped pid).
  const scopedMatch = /^([^\\/]+):(\d+)$/.exec(text);
  if (scopedMatch) {
    const folder = scopedMatch[1].trim();
    const pid = Number(scopedMatch[2]);
    if (folder && pid > 0) return { kind: "scopedPid", folder, pid };
  }
  return undefined;
}

/**
 * Unified party formatter shared by IRC cards, message_session cards and /irc.
 * Compact names stay anchored (#N, ◇ Buddy, s1, folder:pid) while detail views
 * preserve the full title and canonical pid.
 */
export function createPartyFormatter(options = {}) {
  const en = options.en !== false;
  const main = en ? "main" : "主会话";
  const selfPid = Number(options.selfPid ?? process.pid) || 0;
  const controlDir = options.controlDir || "";
  const getRoster = typeof options.getRoster === "function" ? options.getRoster : () => readWindowRoster(controlDir);
  const resolveSub = typeof options.resolveSub === "function" ? options.resolveSub : undefined;
  const resolveName = typeof options.resolveName === "function" ? options.resolveName : undefined;
  const getPeers = typeof options.getPeers === "function" ? options.getPeers : () => [];

  function uniqueMatch(items, predicate) {
    let found;
    for (const item of items) {
      if (!predicate(item)) continue;
      if (found) return undefined;
      found = item;
    }
    return found;
  }

  return function formatParty(input) {
    const spec = typeof input === "string" ? { id: input, label: "" } : (input && typeof input === "object" ? input : {});
    const idRaw = String(spec.id ?? "").trim();
    const labelRaw = String(spec.label ?? "").trim();
    const kind = spec.kind || "";
    const pool = spec.pool ? String(spec.pool).trim() : "";

    if (kind === "workpool" || idRaw.startsWith("pool:") || labelRaw.startsWith("pool:")) {
      const p = pool || idRaw.replace(/^pool:/, "") || labelRaw.replace(/^pool:/, "") || "?";
      const text = `pool:${stripPlain(p, 32) || "?"}`;
      return { compact: text, detail: text, unknown: false };
    }

    const raw = idRaw || labelRaw;
    if (!raw) return { compact: "?", detail: "?", unknown: false };

    const low = raw.toLowerCase();
    const pid = pidOf(idRaw) || pidOf(labelRaw);
    const sid = String(spec.sessionId ?? "").trim();
    const subHint = String(spec.subId ?? "").trim();
    const cleanLabel = stripPlain(labelRaw || (pid ? "" : idRaw), 120);
    const cleanLabelNoPid = cleanLabel && !/^\d+$/.test(cleanLabel) ? cleanLabel : "";

    // "parent" in child sessions should respect resolveName first when it maps to a real name.
    if (low === "parent") {
      try {
        const parentName = resolveName?.("parent");
        if (parentName) {
          const cleanParent = stripPlain(parentName, 80);
          return { compact: cleanShortTitle(cleanParent, 16) || cleanParent, detail: cleanParent, unknown: false };
        }
      } catch {}
    }
    if (low === "main" || raw === "主会话" || (pid > 0 && selfPid > 0 && pid === selfPid)) {
      return { compact: main, detail: main, unknown: false };
    }

    // 1. Managed subsession.
    let sub;
    try {
      sub = (subHint ? resolveSub?.(subHint) : undefined)
        ?? (idRaw ? resolveSub?.(idRaw) : undefined)
        ?? (labelRaw ? resolveSub?.(labelRaw) : undefined)
        ?? (pid > 0 ? resolveSub?.(String(pid)) : undefined);
    } catch {}
    if (sub && typeof sub === "object") {
      const subId = stripPlain(sub.id || subHint, 16);
      const subName = stripPlain(sub.name || subId, 80);
      const short = cleanShortTitle(subName, 10);
      const compact = subId && short && short.toLowerCase() !== subId.toLowerCase()
        ? `${subId} ${short}`
        : (subId || short || "?");
      const sPid = Number(sub.pid) || pid;
      const head = subId && subName && subName.toLowerCase() !== subId.toLowerCase()
        ? `${subId} ${subName}`
        : (subName || subId || "?");
      const detail = `${head}${sPid ? ` (pid ${sPid})` : ""}`;
      return { compact, detail, unknown: false };
    }

    // 2. Current window roster (#N / ◇ Buddy).
    let roster;
    try { roster = getRoster(); } catch {}
    const tabs = Array.isArray(roster?.tabs) ? roster.tabs : [];
    if (tabs.length) {
      const normLabel = normalizeMatch(cleanLabelNoPid);
      let tab = pid > 0 ? tabs.find((t) => Number(t.pid) === pid) : undefined;
      if (!tab && sid) tab = tabs.find((t) => t.id && t.id === sid);
      if (!tab && normLabel) {
        tab = uniqueMatch(tabs, (t) =>
          (t.name && normalizeMatch(t.name) === normLabel) ||
          (t.title && normalizeMatch(t.title) === normLabel));
      }
      if (tab) {
        const tPid = Number(tab.pid) || pid;
        if (tab.buddy) {
          const bName = stripPlain(tab.name, 40) || "Buddy";
          return {
            compact: `◇ ${cleanShortTitle(bName, 12) || "Buddy"}`,
            detail: `◇ ${bName}${tPid ? ` (pid ${tPid})` : ""}`,
            unknown: false,
          };
        }
        if (tab.number > 0) {
          const preferred = stripPlain(tab.name, 80) || stripPlain(tab.title, 80) || cleanLabelNoPid;
          const short = cleanShortTitle(preferred, 10);
          const full = stripPlain(tab.name || tab.title || preferred, 100);
          if (spec.stable) {
            const label = short || `session ${String(tab.id || "").slice(0, 8) || "?"}`;
            const id = String(tab.id || "").trim();
            return {
              compact: label,
              detail: `${full || label}${id ? ` (session ${id.slice(0, 8)})` : ""}`,
              unknown: false,
            };
          }
          return {
            compact: short ? `#${tab.number} ${short}` : `#${tab.number}`,
            detail: `#${tab.number}${full ? " " + full : ""}${tPid ? ` (pid ${tPid})` : ""}`,
            unknown: false,
          };
        }
      }
    }

    // 3. External live peer (other window or other project -> folder:pid).
    let peers = [];
    try { const p = getPeers(); if (Array.isArray(p)) peers = p; } catch {}
    if (peers.length) {
      const normLabel = normalizeMatch(cleanLabelNoPid);
      let peer = pid > 0 ? peers.find((p) => Number(p?.pid) === pid) : undefined;
      if (!peer && sid) peer = peers.find((p) => p?.sessionId && p.sessionId === sid);
      if (!peer && normLabel) {
        peer = uniqueMatch(peers, (p) => p?.title && normalizeMatch(p.title) === normLabel);
      }
      if (peer) {
        if (spec.stable) {
          const peerSessionId = String(peer.sessionId || "").trim();
          let peerTab = peerSessionId ? tabs.find((t) => t.id && t.id === peerSessionId) : undefined;
          if (!peerTab && peer.title) {
            const peerTitle = normalizeMatch(peer.title);
            peerTab = uniqueMatch(tabs, (t) =>
              (t.name && normalizeMatch(t.name) === peerTitle) || (t.title && normalizeMatch(t.title) === peerTitle));
          }
          if (peerTab?.buddy) {
            const bName = stripPlain(peerTab.name, 40) || "Buddy";
            return {
              compact: `◇ ${cleanShortTitle(bName, 12) || "Buddy"}`,
              detail: `◇ ${bName}${peerSessionId ? ` (session ${peerSessionId.slice(0, 8)})` : ""}`,
              unknown: false,
            };
          }
          if (peerTab) {
            const preferred = stripPlain(peerTab.name, 80) || stripPlain(peerTab.title, 80) || "";
            const short = cleanShortTitle(preferred, 16);
            const id = peerSessionId || String(peerTab.id || "").trim();
            return {
              compact: short || `session ${id.slice(0, 8) || "?"}`,
              detail: preferred ? `${preferred}${id ? ` (session ${id.slice(0, 8)})` : ""}` : `session ${id || "?"}`,
              unknown: false,
            };
          }
          if (peerSessionId) {
            const title = stripPlain(peer.title, 120);
            if (title) {
              return {
                compact: cleanShortTitle(title, 16) || truncateWidth(title, 16),
                detail: title,
                unknown: false,
              };
            }
            return { compact: `session ${peerSessionId.slice(0, 8)}`, detail: `session ${peerSessionId}`, unknown: false };
          }
        }
        const pPid = Number(peer.pid) || pid;
        const folder = folderKey(peer.project || peer.cwd || spec.cwd);
        const anchor = folder && pPid ? `${folder}:${pPid}` : (pPid ? `pid ${pPid}` : folder || "?");
        const full = stripPlain(peer.title || cleanLabelNoPid, 100);
        return {
          compact: anchor,
          detail: full ? `${anchor} · ${full}` : anchor,
          unknown: false,
        };
      }
    }

    // 4. Fallback.
    if (spec.cwd && pid > 0) {
      const folder = folderKey(spec.cwd);
      if (folder) {
        const anchor = `${folder}:${pid}`;
        return { compact: anchor, detail: cleanLabelNoPid ? `${anchor} · ${cleanLabelNoPid}` : anchor, unknown: false };
      }
    }
    const resolved = stripPlain(labelParty(labelRaw || idRaw, resolveName, main, en), 120)
      || stripPlain(labelParty(idRaw, resolveName, main, en), 120)
      || raw;
    const onlyNumericPid = pid > 0 && (resolved === String(pid) || resolved === `agent://${pid}`);
    if (onlyNumericPid) {
      return { compact: String(pid), detail: `pid ${pid}`, unknown: true };
    }
    if (textWidth(resolved) > 16) {
      return { compact: cleanShortTitle(resolved, 16) || truncateWidth(resolved, 16), detail: resolved, unknown: false };
    }
    return { compact: resolved, detail: resolved, unknown: false };
  };
}
