// Native AgentMesh (OMP IRC) routing and address helpers. Each OMP process
// joins the mesh under its own pid; child sessions learn the parent's pid and
// their siblings through a small routes.json inside their private bridge dir.
import { mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";

export const ROUTES_FILE = "routes.json";
export const PENDING_REPORT_FILE = "pending-report.json";

export function routesPath(bridgeDir) {
  return join(bridgeDir, ROUTES_FILE);
}

export function pendingReportPath(bridgeDir) {
  return join(bridgeDir, PENDING_REPORT_FILE);
}

export function writeJsonAtomic(file, value) {
  const tmp = file + ".tmp-" + process.pid + "-" + Math.random().toString(36).slice(2, 8);
  writeFileSync(tmp, JSON.stringify(value), { mode: 0o600 });
  try {
    renameSync(tmp, file);
  } catch (error) {
    try {
      writeFileSync(file, JSON.stringify(value), { mode: 0o600 });
    } catch {}
    try {
      unlinkSync(tmp);
    } catch {}
    throw error;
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

/** Read and remove the marker for the parent-launched turn, if any. */
export function consumePendingReport(bridgeDir) {
  if (!bridgeDir) return undefined;
  const file = pendingReportPath(bridgeDir);
  let raw;
  try {
    raw = readFileSync(file, "utf8");
    unlinkSync(file);
  } catch {
    return undefined;
  }
  try {
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    return {};
  }
}

export function clearPendingReport(bridgeDir) {
  if (!bridgeDir) return;
  try {
    unlinkSync(pendingReportPath(bridgeDir));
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
  const cleaned = raw.replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0];
  const head = cleaned.split("/", 1)[0];
  const low = head.toLowerCase();
  if (!head || low === "parent" || low === "main" || head === "主会话" || head === routes?.parent?.sessionId) {
    const pid = Number(routes?.parent?.pid) || 0;
    return pid > 0 ? { name: routes?.parent?.name || main, pid } : undefined;
  }
  if (/^\d+$/.test(head)) {
    const pid = Number(head);
    if (!pid) return undefined;
    const name = routeName(routes, head, main) ?? `#${pid}`;
    return { name, pid };
  }
  for (const sibling of routes?.siblings ?? []) {
    if (!sibling || typeof sibling !== "object") continue;
    if (
      head === sibling.subId ||
      head === sibling.sessionId ||
      (sibling.name && low === String(sibling.name).toLowerCase())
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
