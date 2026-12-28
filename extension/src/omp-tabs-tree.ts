// Session hierarchy metadata shared by the launcher sidebar and the host
// extension. OMP's own session JSONL files are never modified: natural parents
// come from subsession state files and fork headers, while user moves,
// promotions and collapsed rows live in one tree.json in STATE_DIR.
import {
  closeSync,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  readSync,
  readdirSync,
  renameSync,
  statSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";

export const STATE_DIR = ".omp-tabs-subsessions";
export const TREE_FILE = "tree.json";
export const TREE_VERSION = 1;

const isObject = (v) => v !== null && typeof v === "object" && !Array.isArray(v);
const isID = (v) => typeof v === "string" && v.trim().length > 0;

export function treeFile(sessionDir) {
  return join(sessionDir, STATE_DIR, TREE_FILE);
}

export function emptyTree() {
  return { version: TREE_VERSION, overrides: {}, collapsed: [] };
}

export function normalizeTree(raw) {
  const tree = emptyTree();
  if (!isObject(raw) || raw.version !== TREE_VERSION) return tree;
  if (isObject(raw.overrides)) {
    for (const [id, value] of Object.entries(raw.overrides)) {
      if (!isID(id) || !isObject(value)) continue;
      const entry = {};
      if (Object.hasOwn(value, "parent")) {
        if (value.parent === null) entry.parent = null;
        else if (isID(value.parent)) entry.parent = value.parent;
      }
      if (value.promoted === true) entry.promoted = true;
      if (Object.hasOwn(entry, "parent") || entry.promoted) tree.overrides[id] = entry;
    }
  }
  if (Array.isArray(raw.collapsed)) {
    const seen = new Set();
    for (const id of raw.collapsed) {
      if (!isID(id) || seen.has(id)) continue;
      seen.add(id);
      tree.collapsed.push(id);
    }
  }
  return tree;
}

export function readTree(sessionDir) {
  if (!sessionDir) return emptyTree();
  try {
    const data = readFileSync(treeFile(sessionDir), "utf8");
    if (data.length > 1024 * 1024) return emptyTree();
    return normalizeTree(JSON.parse(data));
  } catch {
    return emptyTree();
  }
}

// Same nonblocking lock as beginTreeEdit in the launcher. Never overwrite
// unreadable metadata with an empty tree when updating one entry.
function editTree(sessionDir, edit) {
  if (!sessionDir) return false;
  const file = treeFile(sessionDir);
  const lock = file + ".lock";
  const tmp = file + ".tmp-" + process.pid + "-" + Date.now().toString(36);
  try {
    mkdirSync(join(sessionDir, STATE_DIR), { recursive: true, mode: 0o700 });
    if (existsSync(lock) && Date.now() - statSync(lock).mtimeMs > 30000) unlinkSync(lock);
    closeSync(openSync(lock, "wx", 0o600));
  } catch {
    return false;
  }
  try {
    let current = emptyTree();
    if (existsSync(file)) {
      const data = readFileSync(file);
      if (data.length > 1024 * 1024) return false;
      const parsed = JSON.parse(data.toString("utf8"));
      if (parsed?.version !== TREE_VERSION) return false;
      current = normalizeTree(parsed);
    }
    const next = edit(current);
    if (!next) return false;
    const data = JSON.stringify(next);
    if (Buffer.byteLength(data) > 1024 * 1024) return false;
    writeFileSync(tmp, data, { mode: 0o600 });
    renameSync(tmp, file);
    return next;
  } catch {
    try { unlinkSync(tmp); } catch {}
    return false;
  } finally {
    try { unlinkSync(lock); } catch {}
  }
}

/** Merge patch fields into one session's override without dropping others. */
export function setOverride(tree, id, patch) {
  const next = normalizeTree(tree);
  const current = { ...(next.overrides[id] ?? {}) };
  if (Object.hasOwn(patch, "parent")) {
    if (patch.parent === null) current.parent = null;
    else if (isID(patch.parent)) current.parent = patch.parent;
  }
  if (patch.promoted === true) current.promoted = true;
  if (patch.promoted === false) delete current.promoted;
  if (!Object.hasOwn(current, "parent") && !current.promoted) delete next.overrides[id];
  else next.overrides[id] = current;
  return next;
}

/** Move a parent back to its natural level when no override is needed. */
export function clearOverrideIfNatural(tree, id, naturalParent) {
  const next = normalizeTree(tree);
  const current = next.overrides[id];
  if (!current || current.promoted) return next;
  if ((current.parent ?? null) === (naturalParent ?? null)) delete next.overrides[id];
  return next;
}

export function stateFileIds(sessionDir) {
  const dir = join(sessionDir, STATE_DIR);
  let names = [];
  try {
    names = readdirSync(dir);
  } catch {
    return [];
  }
  return names.filter((name) => name.endsWith(".json") && name !== TREE_FILE && !name.startsWith("."));
}

export function normalizeSubState(state) {
  const value = String(state ?? "").trim().toLowerCase();
  if (value === "running" || value === "waiting") return "running";
  if (value === "completed" || value === "failed" || value === "cancelled") return value;
  return undefined;
}

/**
 * Map child session id -> parent relation from the parent extension's state
 * files. Each STATE_DIR/<parentSessionId>.json belongs to one parent tab and
 * lists its subsessions, including finished and promoted ones.
 */
export function readSubsessionStates(sessionDir) {
  const out = new Map();
  if (!sessionDir) return out;
  const dir = join(sessionDir, STATE_DIR);
  for (const name of stateFileIds(sessionDir)) {
    let data;
    try {
      data = JSON.parse(readFileSync(join(dir, name), "utf8"));
    } catch {
      continue;
    }
    if (!isObject(data)) continue;
    const fileParent = name.slice(0, -".json".length);
    const parentId = isID(data.parent) ? data.parent : fileParent;
    if (!Array.isArray(data.subs)) continue;
    for (const sub of data.subs) {
      if (!isObject(sub) || !isID(sub.sessionId)) continue;
      const entry = {
        parentId,
        subId: isID(sub.id) ? sub.id : "",
        name: isID(sub.name) ? String(sub.name) : "",
        state: normalizeSubState(sub.state),
        promoted: sub.promoted === true,
      };
      const previous = out.get(sub.sessionId);
      if (!previous || previous.parentId !== parentId) out.set(sub.sessionId, entry);
      else if (entry.promoted) previous.promoted = true;
    }
  }
  return out;
}

export function headerFileMtime(path) {
  try {
    return statSync(path).mtimeMs + ":" + statSync(path).size;
  } catch {
    return "";
  }
}

/** Read only the header line(s) of an OMP session JSONL. Never parses the body. */
export function readSessionHeader(path) {
  if (!path || !existsSync(path)) return {};
  let text = "";
  try {
    const fd = openSync(path, "r");
    try {
      const buf = Buffer.alloc(8192);
      const n = readSync(fd, buf, 0, buf.length, 0);
      text = buf.toString("utf8", 0, n);
    } finally {
      closeSync(fd);
    }
  } catch {
    return {};
  }
  for (const line of text.split(/\r?\n/)) {
    if (!line.trim()) continue;
    let obj;
    try {
      obj = JSON.parse(line);
    } catch {
      break;
    }
    if (isObject(obj) && obj.type === "title") continue;
    if (!isObject(obj) || obj.type !== "session") return {};
    return {
      ...(isID(obj.id) ? { id: obj.id } : {}),
      ...(isID(obj.parentSession) ? { parentSession: obj.parentSession } : {}),
    };
  }
  return {};
}

const validParent = (id) => isID(id) && id.length <= 200;

/**
 * Apply overrides to natural relations and break orphan/cycle edges.
 * Cycle breaking makes the node whose ancestor chain closes the loop a root,
 * so every remaining node keeps a single acyclic parent.
 */
export function sanitizeRelations(rows, overrides = {}) {
  const ids = new Set(rows.map((r) => r.id));
  const parent = new Map();
  for (const row of rows) {
    let next = validParent(row.naturalParentId) ? row.naturalParentId : null;
    const ov = overrides[row.id];
    if (isObject(ov) && Object.hasOwn(ov, "parent")) {
      next = validParent(ov.parent) ? ov.parent : null;
    }
    if (next && (!ids.has(next) || next === row.id)) next = null;
    parent.set(row.id, next);
  }
  // Follow each chain; when it loops, cut the edge of the node that started
  // the cycle's closure so that node becomes top-level.
  for (const row of rows) {
    const seen = new Set();
    let cur = row.id;
    while (cur) {
      if (seen.has(cur)) {
        parent.set(cur, null);
        break;
      }
      seen.add(cur);
      cur = parent.get(cur) ?? null;
    }
  }
  return parent;
}

/**
 * Turn raw picker sessions into .history rows with tree metadata.
 * sessions: [{ id, path, title, firstMessage, modified, cwd }]
 */
export function buildHistory(sessions, sessionDir, options = {}) {
  const tree = options.tree ?? readTree(sessionDir);
  const states = options.states ?? readSubsessionStates(sessionDir);
  const readHeader = options.readHeader ?? readSessionHeader;
  const seen = new Set();
  const raw = [];
  for (const session of Array.isArray(sessions) ? sessions : []) {
    if (!isObject(session) || !isID(session.id) || seen.has(session.id)) continue;
    seen.add(session.id);
    const state = states.get(session.id);
    let header = {};
    if (!state) {
      try {
        header = readHeader(session.path) ?? {};
      } catch {
        header = {};
      }
    }
    const kind = state ? "subsession" : validParent(header.parentSession) ? "fork" : "session";
    const naturalParentId = state ? state.parentId : kind === "fork" ? header.parentSession : undefined;
    const title = String(
      state?.name || session.title?.trim?.() || session.firstMessage || "",
    )
      .split(/\r?\n/, 1)[0]
      .slice(0, 80);
    raw.push({
      id: session.id,
      title,
      modified: Number(session.modified) || 0,
      naturalParentId,
      kind,
      ...(state ? { subId: state.subId, subState: state.state } : {}),
      promoted: state?.promoted === true || tree.overrides[session.id]?.promoted === true,
    });
  }
  const parents = sanitizeRelations(raw, tree.overrides);
  return raw.map((row) => {
    const parentId = parents.get(row.id);
    return {
      id: row.id,
      title: row.title,
      modified: row.modified,
      ...(parentId ? { parentId } : {}),
      kind: row.kind,
      ...(row.kind === "subsession" ? { ownerId: row.naturalParentId, subId: row.subId || undefined } : {}),
      ...(row.kind === "subsession" && row.subState ? { subState: row.subState } : {}),
      ...(row.promoted ? { promoted: true } : {}),
    };
  });
}

export function historyParent(rows, id) {
  return rows.find((row) => row.id === id)?.parentId ?? null;
}

export function descendantsOf(rows, id) {
  const children = new Map();
  for (const row of rows) {
    if (!row.parentId) continue;
    const list = children.get(row.parentId) ?? [];
    list.push(row.id);
    children.set(row.parentId, list);
  }
  const out = new Set();
  const stack = [...(children.get(id) ?? [])];
  while (stack.length) {
    const cur = stack.pop();
    if (out.has(cur) || cur === id) continue;
    out.add(cur);
    for (const child of children.get(cur) ?? []) stack.push(child);
  }
  return out;
}

/** Find one session by exact id, or by exact/unique case-insensitive title. */
export function findSessionTarget(rows, query) {
  const q = String(query ?? "").trim();
  if (!q) return undefined;
  const byId = rows.find((row) => row.id === q);
  if (byId) return byId;
  const lower = q.toLowerCase();
  let matches = rows.filter((row) => row.title.toLowerCase() === lower);
  if (!matches.length) matches = rows.filter((row) => row.title.toLowerCase().includes(lower));
  return matches.length === 1 ? matches[0] : undefined;
}

export function planMove(rows, currentId, arg) {
  const self = rows.find((row) => row.id === currentId);
  if (!self) return { error: "current session is not in the project history" };
  const choice = String(arg ?? "").trim();
  if (!choice) return { error: "usage: /session move root|up|<target>" };
  const lower = choice.toLowerCase();
  if (lower === "root") return { parentId: null };
  if (lower === "up") {
    const parentId = self.parentId ?? null;
    if (!parentId) return { error: "already at the top level" };
    const parent = rows.find((row) => row.id === parentId);
    return { parentId: parent?.parentId ?? null };
  }
  const target = findSessionTarget(rows, choice);
  if (!target) return { error: `unknown or ambiguous session "${choice}"` };
  if (target.id === currentId) return { error: "cannot move a session under itself" };
  if (descendantsOf(rows, currentId).has(target.id)) return { error: "cannot move a session under its descendant" };
  return { parentId: target.id };
}

/** Apply a move override to tree.json (never touches OMP JSONL). */
export function moveSession(sessionDir, sessions, currentId, arg, options = {}) {
  const states = options.states ?? readSubsessionStates(sessionDir);
  const state = states.get(currentId);
  let natural = state ? state.parentId : null;
  if (!state) {
    const current = (Array.isArray(sessions) ? sessions : []).find((s) => s?.id === currentId);
    const header = current && current.path ? (options.readHeader ?? readSessionHeader)(current.path) ?? {} : {};
    natural = validParent(header.parentSession) ? header.parentSession : null;
  }
  let plan;
  const saved = editTree(sessionDir, (tree) => {
    const rows = buildHistory(sessions, sessionDir, { ...options, tree, states });
    plan = planMove(rows, currentId, arg);
    if (plan.error) return false;
    const next = setOverride(tree, currentId, { parent: plan.parentId });
    return clearOverrideIfNatural(next, currentId, natural);
  });
  if (!saved) return { ok: false, error: plan?.error || "could not write tree.json" };
  return { ok: true, parentId: plan.parentId };
}

/** Mark a subsession as promoted and give it its new parent position. */
export function markPromoted(sessionDir, childSessionId, parentId = null) {
  return editTree(sessionDir, (tree) =>
    setOverride(tree, childSessionId, { parent: parentId, promoted: true }),
  ) || undefined;
}

export function isPromoted(sessionDir, childSessionId) {
  const tree = readTree(sessionDir);
  return tree.overrides[childSessionId]?.promoted === true;
}

export function collapseIds(sessionDir) {
  return new Set(readTree(sessionDir).collapsed);
}

export function setCollapsed(sessionDir, id, collapsed) {
  return Boolean(editTree(sessionDir, (tree) => {
    const set = new Set(tree.collapsed);
    if (collapsed) set.add(id);
    else set.delete(id);
    tree.collapsed = [...set];
    return tree;
  }));
}
