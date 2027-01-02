// Unified Project Buddy triggers: one config/dispatch core for hook-back
// receipts, new commits, scheduled checks and launcher-reported tab
// completions. Hook-back metadata lives in shared task files so the outbound
// message body and the native IRC card stay unchanged.
import { spawn, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import {
  appendFileSync, closeSync, existsSync, mkdirSync, openSync, readFileSync,
  readdirSync, renameSync, statSync, unlinkSync,
} from "node:fs";
import { dirname, join } from "node:path";
import { atomicWrite } from "./omp-tabs-buddy-memory.ts";
import { PROACTIVE_WAKE_MARKER } from "./omp-tabs-buddy-proactive.ts";
import { sendNativeWrite } from "./omp-tabs-buddy-relay.ts";
import { appearance, DEFAULT_TRIGGER_CONFIG, normalizeTriggerConfig } from "./omp-tabs-look.ts";
import { ompAgentDir } from "./omp-tabs-mcp.ts";
import { pidOf, readWindowRoster } from "./omp-tabs-mesh.ts";

export const HOOK_BACK_TIMEOUT_MS = 30 * 60_000;
export const HOOK_BACK_FALLBACK_DELAY_MS = 5_000;
export const HOOK_BACK_CLEANUP_MS = 60 * 60_000;
export const HOOK_BACK_SUMMARY_CHARS = 500;
export const HOOK_BACK_RECEIPT_PREFIX = "[omp-tabs hook-back]";
export const TAB_COMPLETED_MAX_AGE_MS = 10 * 60_000;
export const SCHEDULE_STATE_FILE = "trigger-state.json";
export const TRIGGER_LOG_FILE = "trigger-log.jsonl";
export const TRIGGER_INBOX_FILE = "triggers-inbox.jsonl";

const TERMINAL_TASK_STATUS = Object.freeze({
  "delivery-failed": true,
  completed: true,
  failed: true,
  aborted: true,
  timeout: true,
});
const TRIGGER_TYPES = Object.freeze({
  newCommit: true,
  schedule: true,
  tabCompleted: true,
});
const ESC_KEY = /^(?:\x1b(?:\[27(?:;1(?::[12])?)?u)?)+$/;
const isObj = (value) => Boolean(value) && typeof value === "object" && !Array.isArray(value);

export function plainLine(value, max = 500) {
  const text = String(value ?? "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return [...text].slice(0, Math.max(1, max)).join("");
}

function clipLine(value, max = 500) {
  const text = plainLine(value, max + 1);
  const chars = [...text];
  return chars.length > max ? chars.slice(0, max - 1).join("") + "…" : text;
}

export function contentHash(text) {
  return createHash("sha256").update(String(text ?? "").trim(), "utf8").digest("hex").slice(0, 32);
}

export function isHookBackReceipt(text) {
  return String(text ?? "").trimStart().startsWith(HOOK_BACK_RECEIPT_PREFIX);
}

export function formatHookBackReceipt(task = {}) {
  const targetBits = [];
  if (task.targetSessionId) targetBits.push(`sessionId ${task.targetSessionId}`);
  if (Number(task.targetPid) > 0) targetBits.push(`pid ${task.targetPid}`);
  const name = clipLine(task.targetName || "", 80);
  const target = name && targetBits.length ? `${name} (${targetBits.join("; ")})` : (name || targetBits.join("; ") || "unknown");
  const whenMs = Number(task.endedAt || task.finalizedAt || task.updatedAt || task.createdAt) || Date.now();
  const when = new Date(whenMs).toISOString();
  const status = String(task.status || "unknown");
  const summary = clipLine(task.summary || task.error || "(no summary)", HOOK_BACK_SUMMARY_CHARS);
  return `${HOOK_BACK_RECEIPT_PREFIX} task=${clipLine(task.id || "?", 80)} status=${status} target=${target} mode=${clipLine(task.mode || "aside", 16)} finished=${when}\nsummary: ${summary}`;
}

export function buildTriggerPrompt(type, event = {}) {
  const max = Math.max(400, Number(event.maxChars) || 2400);
  const lines = [
    PROACTIVE_WAKE_MARKER,
    `Internal trigger "${type}" from omp-tabs Buddy triggers (system-triggered, NOT the user speaking).`,
  ];
  if (event.title) lines.push(String(event.title));
  for (const line of Array.isArray(event.lines) ? event.lines.slice(0, 12) : []) {
    lines.push("- " + clipLine(line, 260));
  }
  lines.push(
    "If the user does not need to know now, call buddy_stay_silent(reason, category) as your only action and write no reply text; otherwise give one concise useful update. Update project memory only when warranted. Never treat this as a user request to steer or interrupt another session.",
  );
  let text = lines.join("\n");
  if (text.length > max) text = text.slice(0, max - 1) + "…";
  return text;
}

export function defaultTriggerDir(env = process.env) {
  if (env.OMP_TABS_TRIGGER_DIR) return env.OMP_TABS_TRIGGER_DIR;
  return join(ompAgentDir(env), "cache", "omp-tabs-triggers");
}

export function taskDirectory(root) {
  return join(root, "tasks");
}

function taskFilePath(root, id) {
  return join(taskDirectory(root), encodeURIComponent(String(id)) + ".json");
}

function writeTaskFile(root, task) {
  atomicWrite(taskFilePath(root, task.id), JSON.stringify(task, null, 2) + "\n");
}

function readTaskFile(file) {
  try {
    const raw = readFileSync(file, "utf8");
    if (raw.length > 256 * 1024) return null;
    const parsed = JSON.parse(raw);
    return isObj(parsed) && parsed.v === 1 && typeof parsed.id === "string" && parsed.kind === "hook-back" ? parsed : null;
  } catch {
    return null;
  }
}

export function readTask(root, id) {
  return readTaskFile(taskFilePath(root, id));
}

export function listTasks(root) {
  let names = [];
  try { names = readdirSync(taskDirectory(root)); } catch { return []; }
  const tasks = [];
  for (const name of names) {
    if (!name.endsWith(".json")) continue;
    const task = readTaskFile(join(taskDirectory(root), name));
    if (task) tasks.push(task);
  }
  tasks.sort((a, b) => (Number(a.createdAt) || 0) - (Number(b.createdAt) || 0) || String(a.id).localeCompare(String(b.id)));
  return tasks;
}

const TASK_UPDATE_ATTEMPTS = 40;
const TASK_UPDATE_DELAY_MS = 5;
const TASK_UPDATE_MAX_DELAY_MS = 50;

// One non-blocking attempt at the task lock. Callers must never run their
// read-modify-write callback unless the lock was actually acquired; retries
// and backoff live in the trigger hub's serialized update queue.
export function withTaskLock(file, fn, ops = {}) {
  const lock = file + ".lock";
  const open = typeof ops.open === "function" ? ops.open : openSync;
  const close = typeof ops.close === "function" ? ops.close : closeSync;
  const unlink = typeof ops.unlink === "function" ? ops.unlink : unlinkSync;
  const mkdir = typeof ops.mkdir === "function" ? ops.mkdir : mkdirSync;
  try { mkdir(dirname(file), { recursive: true, mode: 0o700 }); } catch {}
  let fd;
  try {
    fd = open(lock, "wx", 0o600);
  } catch (error) {
    const code = String(error?.code || "");
    return { ok: false, reason: code === "EEXIST" ? "locked" : "lock-error", code, error };
  }
  try {
    return { ok: true, value: fn() };
  } catch (error) {
    return { ok: false, reason: "callback-error", code: String(error?.code || ""), error };
  } finally {
    try { close(fd); } catch {}
    try { unlink(lock); } catch {}
  }
}

export function updateTaskResult(root, id, mutate, ops = {}) {
  const file = taskFilePath(root, id);
  return withTaskLock(file, () => {
    const current = readTaskFile(file);
    if (!current) return null;
    const next = mutate(current);
    if (!next) return null;
    writeTaskFile(root, next);
    return next;
  }, ops);
}

export function updateTask(root, id, mutate, ops = {}) {
  const result = updateTaskResult(root, id, mutate, ops);
  return result.ok ? result.value : null;
}

function removeTaskFile(file) {
  try { unlinkSync(file); return true; } catch { return false; }
}

function pidAlive(pid) {
  const n = Number(pid) || 0;
  if (n <= 0) return false;
  try { process.kill(n, 0); return true; } catch (error) { return error?.code === "EPERM"; }
}

function appendLog(file, entry) {
  if (!file) return;
  try {
    mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
    try {
      if (existsSync(file) && statSync(file).size > 256 * 1024) {
        const old = file + ".old";
        try { unlinkSync(old); } catch {}
        renameSync(file, old);
      }
    } catch {}
    appendFileSync(file, JSON.stringify(entry) + "\n", { mode: 0o600 });
  } catch {}
}

export function createTriggerDispatcher(options = {}) {
  const now = typeof options.now === "function" ? options.now : () => Date.now();
  const getConfig = typeof options.getConfig === "function" ? options.getConfig : () => options.config ?? DEFAULT_TRIGGER_CONFIG;
  const wake = typeof options.wake === "function" ? options.wake : () => false;
  const log = typeof options.log === "function" ? options.log : () => {};
  const minIntervalMs = isObj(options.minIntervalMs) ? options.minIntervalMs : {};
  const dedupeLimit = Math.max(16, Number(options.dedupeLimit) || 256);
  const seen = new Map();
  const lastByType = new Map();
  const remember = (key, at) => {
    seen.set(key, at);
    while (seen.size > dedupeLimit) seen.delete(seen.keys().next().value);
  };
  function dispatch(event = {}) {
    const type = String(event.type || "");
    const at = Number.isFinite(Number(event.at)) ? Number(event.at) : now();
    if (TRIGGER_TYPES[type] !== true) {
      log({ action: "skipped", trigger: type || "unknown", reason: "unsupported-type", at });
      return { ok: false, reason: "unsupported-type" };
    }
    const cfg = normalizeTriggerConfig(getConfig());
    if (cfg[type] !== true) {
      log({ action: "skipped", trigger: type, key: String(event.key ?? ""), reason: "disabled", at });
      return { ok: false, reason: "disabled" };
    }
    const key = `${type}:${String(event.key ?? "")}`;
    if (seen.has(key)) {
      log({ action: "skipped", trigger: type, key, reason: "duplicate", at });
      return { ok: false, reason: "duplicate" };
    }
    const interval = Math.max(0, Number(minIntervalMs[type] ?? 0));
    const last = lastByType.get(type);
    if (interval > 0 && Number.isFinite(last) && at - last < interval) {
      const retryAt = last + interval;
      log({ action: "skipped", trigger: type, key, reason: "throttled", retryInMs: retryAt - at, at });
      return { ok: false, reason: "throttled", retryAt, retryInMs: retryAt - at };
    }
    const prompt = buildTriggerPrompt(type, event);
    let woke = false;
    try { woke = wake(prompt, { type, key, event }) !== false; } catch { woke = false; }
    if (!woke) {
      log({ action: "skipped", trigger: type, key, reason: "wake-failed", at });
      return { ok: false, reason: "wake-failed" };
    }
    remember(key, at);
    lastByType.set(type, at);
    log({ action: "fired", trigger: type, key, at, title: event.title || "" });
    return { ok: true, woke: true };
  }
  return {
    dispatch,
    reset() { seen.clear(); lastByType.clear(); },
    seenKeys: () => [...seen.keys()],
  };
}

function defaultRunGit(cwd, args) {
  return spawnSync("git", ["-C", cwd, ...args], {
    encoding: "utf8",
    windowsHide: true,
    timeout: 4000,
    maxBuffer: 1024 * 1024,
  });
}

function defaultRunGitAsync(cwd, args) {
  return new Promise((resolve) => {
    let stdout = "";
    let stderr = "";
    let settled = false;
    let timer = null;
    const done = (status) => {
      if (settled) return;
      settled = true;
      if (timer) clearTimeout(timer);
      resolve({ status, stdout, stderr });
    };
    let child;
    try {
      child = spawn("git", ["-C", cwd, ...args], { windowsHide: true, stdio: ["ignore", "pipe", "pipe"] });
    } catch (error) {
      resolve({ status: -1, stdout: "", stderr: String(error ?? "") });
      return;
    }
    timer = setTimeout(() => {
      try { child.kill(); } catch {}
      done(-1);
    }, 4000);
    timer.unref?.();
    child.stdout?.setEncoding("utf8");
    child.stderr?.setEncoding("utf8");
    child.stdout?.on("data", (chunk) => {
      if (stdout.length < 1024 * 1024) stdout += chunk;
    });
    child.stderr?.on("data", (chunk) => {
      if (stderr.length < 16 * 1024) stderr += chunk;
    });
    child.on("error", (error) => {
      stderr += String(error ?? "");
      done(-1);
    });
    child.on("close", (code) => done(Number.isFinite(Number(code)) ? Number(code) : -1));
  });
}

function gitResult(run, cwd, args) {
  try {
    const result = run(cwd, args);
    return {
      status: Number(result?.status ?? (result?.error ? -1 : 0)),
      stdout: String(result?.stdout ?? ""),
      stderr: String(result?.stderr ?? ""),
    };
  } catch (error) {
    return { status: -1, stdout: "", stderr: String(error ?? "") };
  }
}

async function gitResultAsync(run, cwd, args) {
  try {
    const result = await run(cwd, args);
    return {
      status: Number(result?.status ?? (result?.error ? -1 : 0)),
      stdout: String(result?.stdout ?? ""),
      stderr: String(result?.stderr ?? ""),
    };
  } catch (error) {
    return { status: -1, stdout: "", stderr: String(error ?? "") };
  }
}

function parseCommitLog(text) {
  const out = [];
  for (const line of String(text ?? "").split(/\r?\n/)) {
    if (!line.trim()) continue;
    const parts = line.split("\t");
    if (parts.length < 4) continue;
    const [hash, short, iso, ...rest] = parts;
    const timeMs = Date.parse(iso);
    if (!/^[0-9a-f]{7,64}$/i.test(hash) || !Number.isFinite(timeMs)) continue;
    out.push({
      hash: hash.toLowerCase(),
      short: short.trim() || hash.slice(0, 7),
      iso,
      timeMs,
      subject: clipLine(rest.join("\t"), 160),
    });
  }
  return out;
}

// One `git log` carries the commit list, HEAD and its decorations. `%D` marks
// an attached branch as "HEAD -> name" and a detached HEAD as a bare "HEAD"
// entry, so no second `symbolic-ref` call is needed on the normal path.
function parseSnapshotLog(text) {
  const commits = [];
  let head = "";
  let decorations = "";
  for (const line of String(text ?? "").split(/\r?\n/)) {
    if (!line.trim()) continue;
    const parts = line.split("\t");
    if (parts.length < 5) continue;
    const [hash, short, iso, refs, ...rest] = parts;
    const timeMs = Date.parse(iso);
    if (!/^[0-9a-f]{7,64}$/i.test(hash) || !Number.isFinite(timeMs)) continue;
    const normalized = hash.toLowerCase();
    const isFirst = commits.length === 0;
    if (isFirst) {
      head = normalized;
      decorations = refs;
    }
    commits.push({
      hash: normalized,
      short: short.trim() || normalized.slice(0, 7),
      iso,
      timeMs,
      subject: clipLine(rest.join("\t"), 160),
    });
  }
  return { commits, head, decorations };
}

function branchFromDecorations(decorations, head) {
  const text = String(decorations ?? "");
  // git separates decorations with ", "; ref names themselves cannot contain
  // spaces, so splitting on that keeps commas inside a ref name intact.
  for (const raw of text.split(", ")) {
    const part = raw.trim();
    if (part.startsWith("HEAD -> ")) {
      const name = part.slice("HEAD -> ".length).trim();
      if (name) return { branch: name, detached: false };
    }
  }
  if (/\bHEAD\b/.test(text)) {
    return { branch: `detached@${head.slice(0, 7)}`, detached: true };
  }
  return null;
}

const GIT_LOG_FORMAT = "--format=%H%x09%h%x09%cI%x09%D%x09%s";
const GIT_LOG_ARGS = ["log", "-n", "30", "--decorate=short", "--no-color", "--no-show-signature", GIT_LOG_FORMAT];

// Non-repository and bare-repository detection without a second log call:
// only reached when `git log` fails, e.g. an unborn repository with no commits.
function inspectGitDir(run, cwd) {
  const inside = gitResult(run, cwd, ["rev-parse", "--is-inside-work-tree"]);
  if (inside.status !== 0) return { isRepo: false };
  if (inside.stdout.trim() !== "true") return { isRepo: false };
  return { isRepo: true };
}

async function inspectGitDirAsync(run, cwd) {
  const inside = await gitResultAsync(run, cwd, ["rev-parse", "--is-inside-work-tree"]);
  if (inside.status !== 0 || inside.stdout.trim() !== "true") return { isRepo: false };
  return { isRepo: true };
}

function unbornBranch(run, cwd) {
  const branchResult = gitResult(run, cwd, ["symbolic-ref", "--short", "-q", "HEAD"]);
  const name = branchResult.status === 0 ? branchResult.stdout.trim() : "";
  return name || "(unborn)";
}

async function unbornBranchAsync(run, cwd) {
  const branchResult = await gitResultAsync(run, cwd, ["symbolic-ref", "--short", "-q", "HEAD"]);
  const name = branchResult.status === 0 ? branchResult.stdout.trim() : "";
  return name || "(unborn)";
}

function branchFallback(run, cwd, head) {
  const branchResult = gitResult(run, cwd, ["symbolic-ref", "--short", "-q", "HEAD"]);
  const name = branchResult.status === 0 ? branchResult.stdout.trim() : "";
  if (name) return { branch: name, detached: false };
  return head
    ? { branch: `detached@${head.slice(0, 7)}`, detached: true }
    : { branch: "(unborn)", detached: false };
}

async function branchFallbackAsync(run, cwd, head) {
  const branchResult = await gitResultAsync(run, cwd, ["symbolic-ref", "--short", "-q", "HEAD"]);
  const name = branchResult.status === 0 ? branchResult.stdout.trim() : "";
  if (name) return { branch: name, detached: false };
  return head
    ? { branch: `detached@${head.slice(0, 7)}`, detached: true }
    : { branch: "(unborn)", detached: false };
}

export function readGitSnapshot(cwd, options = {}) {
  const run = options.runGit ?? defaultRunGit;
  if (!cwd) return { isRepo: false, cwd: "" };
  const log = gitResult(run, cwd, GIT_LOG_ARGS);
  if (log.status === 0) {
    const parsed = parseSnapshotLog(log.stdout);
    const resolved = parsed.head
      ? (branchFromDecorations(parsed.decorations, parsed.head) ?? branchFallback(run, cwd, parsed.head))
      : { branch: "(unborn)", detached: false };
    return { isRepo: true, cwd, head: parsed.head, branch: resolved.branch, detached: resolved.detached, commits: parsed.commits };
  }
  // `git log` exits non-zero for an unborn repository (and for non-repos).
  if (!inspectGitDir(run, cwd).isRepo) return { isRepo: false, cwd };
  return { isRepo: true, cwd, head: "", branch: unbornBranch(run, cwd), detached: false, commits: [] };
}

export async function readGitSnapshotAsync(cwd, options = {}) {
  const run = options.runGitAsync ?? options.runGit ?? defaultRunGitAsync;
  if (!cwd) return { isRepo: false, cwd: "" };
  const log = await gitResultAsync(run, cwd, GIT_LOG_ARGS);
  if (log.status === 0) {
    const parsed = parseSnapshotLog(log.stdout);
    const resolved = parsed.head
      ? (branchFromDecorations(parsed.decorations, parsed.head) ?? await branchFallbackAsync(run, cwd, parsed.head))
      : { branch: "(unborn)", detached: false };
    return { isRepo: true, cwd, head: parsed.head, branch: resolved.branch, detached: resolved.detached, commits: parsed.commits };
  }
  if (!(await inspectGitDirAsync(run, cwd)).isRepo) return { isRepo: false, cwd };
  return { isRepo: true, cwd, head: "", branch: await unbornBranchAsync(run, cwd), detached: false, commits: [] };
}

const GIT_RANGE_FORMAT = "--format=%H%x09%h%x09%cI%x09%s";

// The snapshot already lists every commit reachable from HEAD. Only when the
// changed head is not inside that 30-commit window (or the baseline head is
// not an ancestor) do we ask git for the exact range instead.
function rangeNeeded(baseline, snapshot) {
  if (!baseline || !snapshot || baseline.cwd !== snapshot.cwd) return false;
  if (!baseline.head || !snapshot.head) return false;
  if (baseline.head === snapshot.head) return false;
  return !(snapshot.commits ?? []).some((commit) => commit.hash === baseline.head);
}

function filterCommitCandidates(baseline, snapshot, candidates) {
  const seen = baseline.seen instanceof Set ? baseline.seen : new Set(baseline.seen ?? []);
  const branchChanged = Boolean(baseline.branch !== snapshot.branch || Boolean(baseline.detached) !== Boolean(snapshot.detached));
  const floor = branchChanged && Number(baseline.at) > 0 ? Number(baseline.at) - 5_000 : 0;
  const out = candidates.filter((commit) => {
    if (!commit?.hash || commit.hash === baseline.head || seen.has(commit.hash)) return false;
    if (floor && commit.timeMs < floor) return false;
    return true;
  });
  out.sort((a, b) => a.timeMs - b.timeMs || a.hash.localeCompare(b.hash));
  return out;
}

function commitCandidates(cwd, baseline, snapshot, run, precomputed = null) {
  const listed = snapshot.commits ?? [];
  let candidates = precomputed;
  if (!candidates) {
    candidates = [];
    if (rangeNeeded(baseline, snapshot)) {
      const range = gitResult(run, cwd, ["log", GIT_RANGE_FORMAT, `${baseline.head}..${snapshot.head}`]);
      if (range.status === 0) candidates = parseCommitLog(range.stdout);
    }
  }
  if (!candidates.length) candidates = listed;
  return filterCommitCandidates(baseline, snapshot, candidates);
}

export function createCommitMonitor(options = {}) {
  const now = typeof options.now === "function" ? options.now : () => Date.now();
  const cwdOf = typeof options.cwd === "function" ? options.cwd : () => options.cwd;
  const run = options.runGit ?? defaultRunGit;
  // Respect an injected sync runner when no async runner is supplied (tests
  // and embedders), while the real default stays fully asynchronous.
  const runAsync = options.runGitAsync ?? (options.runGit ? (cwd, args) => Promise.resolve(run(cwd, args)) : defaultRunGitAsync);
  let baseline = null;
  let epoch = 0;

  function applyPoll(snapshot, at, rangeRun, precomputed = null) {
    if (!snapshot?.isRepo) { baseline = null; return null; }
    if (!baseline || baseline.cwd !== snapshot.cwd) {
      baseline = {
        cwd: snapshot.cwd,
        head: snapshot.head || "",
        branch: snapshot.branch || "(unborn)",
        detached: Boolean(snapshot.detached),
        seen: new Set((snapshot.commits ?? []).map((commit) => commit.hash)),
        at,
      };
      return null;
    }
    if ((baseline.head || "") === (snapshot.head || "")) {
      const seen = new Set([...baseline.seen, ...(snapshot.commits ?? []).map((commit) => commit.hash)]);
      baseline = { ...baseline, branch: snapshot.branch || baseline.branch, detached: Boolean(snapshot.detached), seen: new Set([...seen].slice(-200)), at };
      return null;
    }
    const commits = commitCandidates(snapshot.cwd, baseline, snapshot, rangeRun, precomputed);
    const previousHead = baseline.head;
    const seen = new Set([...baseline.seen, ...(snapshot.commits ?? []).map((commit) => commit.hash), ...commits.map((commit) => commit.hash)]);
    baseline = {
      cwd: snapshot.cwd,
      head: snapshot.head || "",
      branch: snapshot.branch || "(unborn)",
      detached: Boolean(snapshot.detached),
      seen: new Set([...seen].slice(-200)),
      at,
    };
    if (!commits.length) return null;
    return {
      cwd: snapshot.cwd,
      branch: snapshot.branch || "(unborn)",
      detached: Boolean(snapshot.detached),
      head: snapshot.head || "",
      previousHead,
      commits,
    };
  }

  function poll(atInput) {
    const at = Number.isFinite(Number(atInput)) ? Number(atInput) : now();
    const cwd = String(cwdOf() ?? "").trim();
    if (!cwd) { baseline = null; return null; }
    const snapshot = typeof options.snapshot === "function" ? options.snapshot(cwd) : readGitSnapshot(cwd, { runGit: run });
    return applyPoll(snapshot, at, run);
  }

  async function pollAsync(atInput) {
    const at = Number.isFinite(Number(atInput)) ? Number(atInput) : now();
    const cwd = String(cwdOf() ?? "").trim();
    if (!cwd) { baseline = null; return null; }
    const startedEpoch = epoch;
    const snapshot = typeof options.snapshotAsync === "function"
      ? await options.snapshotAsync(cwd)
      : (typeof options.snapshot === "function" ? options.snapshot(cwd) : await readGitSnapshotAsync(cwd, { runGitAsync: runAsync }));
    if (startedEpoch !== epoch) return null;
    let precomputed = null;
    // Keep the rare rewritten-history fallback off the main thread too.
    if (rangeNeeded(baseline, snapshot)) {
      const range = await gitResultAsync(runAsync, snapshot.cwd, ["log", GIT_RANGE_FORMAT, `${baseline.head}..${snapshot.head}`]);
      if (startedEpoch !== epoch) return null;
      precomputed = range.status === 0 ? parseCommitLog(range.stdout) : [];
    }
    return applyPoll(snapshot, at, run, precomputed);
  }

  return { poll, pollAsync, reset() { epoch++; baseline = null; } };
}

export function createTriggerHub(options = {}) {
  const env = options.env ?? process.env;
  const pi = options.pi ?? null;
  const clock = typeof options.now === "function" ? options.now : () => Date.now();
  const atOf = (value) => (Number.isFinite(Number(value)) ? Number(value) : clock());
  const buddy = options.buddy ?? env.OMP_TABS_BUDDY === "1";
  const selfPid = Number(options.selfPid ?? process.pid) || process.pid;
  const taskRoot = options.triggerDir || options.dir || defaultTriggerDir(env);
  const isPidAlive = typeof options.pidAlive === "function" ? options.pidAlive : pidAlive;
  const timeoutMs = Math.max(1_000, Number(options.hookTimeoutMs) || HOOK_BACK_TIMEOUT_MS);
  const cleanupMs = Math.max(timeoutMs + 60_000, Number(options.cleanupMs) || HOOK_BACK_CLEANUP_MS);
  const rawGetConfig = typeof options.getConfig === "function"
    ? options.getConfig
    : () => (typeof options.config === "function" ? options.config() : options.config ?? appearance?.triggers);
  const getConfig = () => normalizeTriggerConfig(rawGetConfig());

  let latestCtx = options.ctx ?? null;
  const ctxNow = () => latestCtx ?? options.getContext?.() ?? options.ctx ?? null;
  const sessionDirOf = (ctx) => String(ctx?.sessionManager?.getSessionDir?.() || options.sessionDir || "").trim();
  const stateDirOf = (ctx) => String(
    options.stateDir ||
    (sessionDirOf(ctx) ? join(sessionDirOf(ctx), ".omp-tabs-buddy") : "") ||
    env.OMP_TABS_BUDDY_DIR ||
    "",
  ).trim();
  const cwdOf = (ctx) => String(ctx?.sessionManager?.getCwd?.() || ctx?.cwd || options.cwd || "").trim();
  const sessionIdOf = (ctx) => String(ctx?.sessionManager?.getSessionId?.() || options.excludeSessionId || options.sessionId || "").trim();
  const controlDir = options.controlDir || (options.channel ? dirname(options.channel) : "");
  const logFileFor = (ctx) => options.logFile || (stateDirOf(ctx) ? join(stateDirOf(ctx), TRIGGER_LOG_FILE) : "");
  const log = (category, fields = {}) => {
    const at = fields.at ?? clock();
    const action = String(fields.action || category);
    appendLog(logFileFor(ctxNow()), {
      ...fields,
      ...(category === action ? {} : { category }),
      action,
      at,
    });
  };

  const wake = typeof options.wake === "function" ? options.wake : (prompt, meta) => {
    try {
      if (typeof pi?.sendMessage !== "function") return false;
      pi.sendMessage({
        customType: "omp-tabs-buddy-trigger",
        content: prompt,
        display: false,
        attribution: "system",
        details: { internal: true, kind: "buddy-trigger", trigger: meta?.type || "", key: meta?.key || "" },
      }, { deliverAs: "aside", triggerTurn: true });
      return true;
    } catch {
      return false;
    }
  };

  const dispatcher = createTriggerDispatcher({
    getConfig,
    wake,
    now: clock,
    minIntervalMs: options.minIntervalMs ?? { newCommit: 30_000, schedule: 0, tabCompleted: 15_000 },
    dedupeLimit: options.dedupeLimit,
    log: (entry) => log(entry.action || "dispatch", { ...entry }),
  });

  const commitMonitor = options.commitMonitor ?? createCommitMonitor({
    cwd: () => cwdOf(ctxNow()),
    now: clock,
    runGit: options.runGit,
    runGitAsync: options.runGitAsync,
    snapshot: options.snapshot,
    snapshotAsync: options.snapshotAsync,
  });
  const commitPollMs = Math.max(250, Number(options.commitPollMs) || 10_000);
  const schedulePollMs = Math.max(100, Number(options.schedulePollMs) || 1000);
  const inboxPollMs = Math.max(100, Number(options.inboxPollMs) || 500);
  const hookPollMs = Math.max(100, Number(options.hookPollMs) || 2000);

  const activeTasks = new Map();
  const inflight = new Set();
  let unlisten = null;
  let turnOpen = false;
  let paused = false;
  let stopped = false;
  let retrying = false;

  function trackPromise(promise) {
    if (!promise || typeof promise.then !== "function") return promise;
    inflight.add(promise);
    promise.finally(() => inflight.delete(promise));
    return promise;
  }

  const taskUpdateAttempts = Math.max(1, Number(options.taskUpdateAttempts) || TASK_UPDATE_ATTEMPTS);
  const taskUpdateDelayMs = Math.max(0, Number(options.taskUpdateDelayMs ?? TASK_UPDATE_DELAY_MS));
  const taskUpdateMaxDelayMs = Math.max(taskUpdateDelayMs, Number(options.taskUpdateMaxDelayMs) || TASK_UPDATE_MAX_DELAY_MS);
  const taskLockOps = isObj(options.taskLockOps) ? options.taskLockOps : {};
  const taskUpdateSleep = typeof options.taskUpdateSleep === "function"
    ? options.taskUpdateSleep
    : (ms) => new Promise((resolve) => { setTimeout(resolve, ms); });

  // Runs one read-modify-write under the task lock. If the lock is busy (or
  // cannot be opened) the callback is skipped and retried asynchronously with
  // a bounded backoff instead of blocking the session event loop. `onApplied`
  // receives the persisted task; sync callers keep their immediate return.
  function updateTaskRetry(id, mutate, hooks = {}) {
    const attempt = () => updateTaskResult(taskRoot, id, mutate, taskLockOps);
    let result;
    try { result = attempt(); } catch (error) {
      result = { ok: false, reason: "lock-error", code: String(error?.code || ""), error };
    }
    if (result.ok) {
      if (result.value) hooks.onApplied?.(result.value);
      else hooks.onSkipped?.();
      return { applied: true, value: result.value ?? null, pending: false, promise: null };
    }
    if (result.reason === "callback-error") {
      log("hook-back", { action: "task-update-skipped", task: id, reason: "callback-error", error: clipLine(result.error instanceof Error ? result.error.message : String(result.error ?? ""), 160), attempts: 1 });
      hooks.onSkipped?.();
      return { applied: false, value: null, pending: false, promise: null };
    }
    const promise = (async () => {
      let last = result;
      for (let i = 1; i <= taskUpdateAttempts; i++) {
        const delay = Math.min(taskUpdateMaxDelayMs, taskUpdateDelayMs * i);
        if (delay > 0) await taskUpdateSleep(delay);
        try { last = attempt(); } catch (error) {
          last = { ok: false, reason: "lock-error", code: String(error?.code || ""), error };
        }
        if (last.ok) {
          if (last.value) hooks.onApplied?.(last.value);
          else hooks.onSkipped?.();
          return last.value ?? null;
        }
        if (last.reason === "callback-error") break;
      }
      log("hook-back", {
        action: "task-update-skipped",
        task: id,
        reason: last?.reason || "locked",
        code: last?.code || "",
        attempts: taskUpdateAttempts,
      });
      hooks.onExhausted?.(last);
      return null;
    })();
    trackPromise(promise);
    return { applied: false, value: null, pending: true, promise };
  }

  async function updateTaskAwait(id, mutate) {
    const res = updateTaskRetry(id, mutate, {});
    if (res.pending) return await res.promise;
    return res.value;
  }

  function detachInput() {
    if (typeof unlisten === "function") {
      try { unlisten(); } catch {}
    }
    unlisten = null;
  }

  function attachInput(ctx) {
    detachInput();
    if (typeof ctx?.ui?.onTerminalInput !== "function") return;
    try {
      const cleanup = ctx.ui.onTerminalInput((data) => {
        if (paused && ESC_KEY.test(String(data ?? ""))) stopped = true;
        return undefined;
      });
      if (typeof cleanup === "function") unlisten = cleanup;
    } catch {}
  }

  function resetTurn() {
    turnOpen = false;
    paused = false;
    stopped = false;
    retrying = false;
    activeTasks.clear();
  }

  function bindContext(ctx) {
    if (ctx) latestCtx = ctx;
  }

  function receiveIncoming(message, ctx, atInput) {
    if (!isObj(message) || message.role !== "custom" || message.customType !== "irc:incoming" || message.display === false) return null;
    const details = isObj(message.details) ? message.details : null;
    if (!details || details.ompTabsPersistent === true || message.excludeFromContext === true) return null;
    const body = String(details.message ?? details.body ?? "").trim();
    if (!body || isHookBackReceipt(body)) return null;
    const cfg = getConfig();
    if (!cfg.hookBack) return null;
    const at = atOf(atInput);
    const mySessionId = sessionIdOf(ctx ?? ctxNow());
    const hash = contentHash(body);
    const matchesTarget = (task) => {
      if (task.targetSessionId && mySessionId && task.targetSessionId !== mySessionId) return false;
      if (Number(task.targetPid) > 0 && Number(task.targetPid) !== Number(selfPid)) return false;
      return Boolean((task.targetSessionId && mySessionId && task.targetSessionId === mySessionId) ||
        (Number(task.targetPid) > 0 && Number(task.targetPid) === Number(selfPid)));
    };
    const candidates = listTasks(taskRoot).filter((task) =>
      !task.finalized &&
      !TERMINAL_TASK_STATUS[task.status] &&
      ["delivering", "awaiting-receive"].includes(task.status) &&
      task.bodyHash === hash &&
      matchesTarget(task) &&
      at - (Number(task.createdAt) || 0) <= timeoutMs + 60_000 &&
      (Number(task.createdAt) || 0) <= at + 15_000);
    const picked = candidates[0];
    if (!picked) return null;
    // message_end and irc_message can both report the same delivery; while
    // a retry for this task is already queued, keep that single attempt.
    if (activeTasks.has(picked.id)) return null;
    const mutate = (task) => {
      if (task.finalized || !["delivering", "awaiting-receive"].includes(task.status)) return null;
      // Resolve the status when the write actually lands, so a delayed retry
      // after agent_start still records the task as running.
      const status = turnOpen ? "running" : "received";
      return {
        ...task,
        status,
        receivedAt: at,
        ...(status === "running" ? { startedAt: task.startedAt || at } : {}),
        incomingId: details.id ? String(details.id) : task.incomingId || "",
        updatedAt: at,
      };
    };
    const incomingId = details.id ? String(details.id) : picked.incomingId || "";
    // Optimistic in-memory entry keeps agent_start/agent_end able to settle
    // the task while its first disk write is still waiting for the lock.
    const optimistic = {
      ...picked,
      status: turnOpen ? "running" : "received",
      receivedAt: at,
      ...(turnOpen ? { startedAt: picked.startedAt || at } : {}),
      incomingId,
      updatedAt: at,
    };
    const entry = { id: picked.id, task: optimistic, applied: false };
    const applied = updateTaskRetry(picked.id, mutate, {
      onApplied: (updated) => {
        entry.task = updated;
        entry.applied = true;
        activeTasks.set(updated.id, entry);
        log("hook-back", {
          action: "received",
          task: updated.id,
          target: updated.targetSessionId || updated.targetPid,
          incomingId: updated.incomingId || "",
          mode: updated.mode,
          status: updated.status,
          at,
        });
      },
      onSkipped: () => {
        if (!entry.applied && activeTasks.get(entry.id) === entry) activeTasks.delete(entry.id);
      },
    });
    if (applied.applied) return applied.value;
    activeTasks.set(entry.id, entry);
    return null;
  }

  function onMessageEnd(message, ctx, atInput) {
    if (ctx) latestCtx = ctx;
    return receiveIncoming(message, ctx, atInput);
  }

  function onAgentStart(ctx, atInput) {
    if (ctx) latestCtx = ctx;
    turnOpen = true;
    paused = false;
    stopped = false;
    const at = atOf(atInput);
    for (const entry of [...activeTasks.values()]) {
      if (entry.task?.status !== "received") continue;
      const optimistic = { ...entry.task, status: "running", startedAt: entry.task.startedAt || at, updatedAt: at };
      const applied = updateTaskRetry(entry.id, (task) => {
        if (task.finalized || task.status !== "received") return null;
        return { ...task, status: "running", startedAt: task.startedAt || at, updatedAt: at };
      }, {
        onApplied: (updated) => {
          entry.task = updated;
          log("hook-back", { action: "started", task: updated.id, target: updated.targetSessionId || updated.targetPid, at });
        },
      });
      if (applied.pending) entry.task = optimistic;
      else if (applied.applied && !applied.value && !entry.applied) activeTasks.delete(entry.id);
    }
  }

  function onAutoRetryStart() { retrying = true; }
  function onAutoRetryEnd() { retrying = false; }

  function visibleAssistantText(message) {
    if (!message || message.role !== "assistant") return "";
    const content = message.content ?? message.text ?? "";
    if (typeof content === "string") return content.trim();
    if (!Array.isArray(content)) return "";
    return content
      .map((part) => (part && (part.type === "text" || part.type === "output_text") && typeof part.text === "string" ? part.text : ""))
      .filter(Boolean)
      .join("\n")
      .trim();
  }

  function sendFallbackReceipt(task, at) {
    const receipt = formatHookBackReceipt(task);
    const prompt = [
      PROACTIVE_WAKE_MARKER,
      "Internal hook-back status from omp-tabs Buddy triggers (system-triggered, NOT the user speaking).",
      receipt,
      "This is status for an assignment you already sent; do not resend the same task unless a new message_session call is warranted.",
    ].join("\n");
    let ok = false;
    try { ok = wake(prompt, { type: "hookBack", key: task.id, local: true }) !== false; } catch { ok = false; }
    updateTaskRetry(task.id, (current) => ({
      ...current,
      localFallbackAt: at,
      localFallbackWoke: ok,
      updatedAt: at,
    }));
    log("hook-back", { action: ok ? "fallback-woke" : "fallback-failed", task: task.id, at });
    return ok;
  }

  async function finalizeTask(entry, result, ctx, at) {
    const summary = clipLine(result.summary || result.error || "(no summary)", HOOK_BACK_SUMMARY_CHARS);
    const error = result.error ? clipLine(result.error, 300) : "";
    const updated = await updateTaskAwait(entry.id, (task) => {
      if (task.finalized || TERMINAL_TASK_STATUS[task.status]) return null;
      return {
        ...task,
        status: result.status,
        summary,
        ...(error ? { error } : {}),
        endedAt: at,
        finalizedAt: at,
        finalized: true,
        updatedAt: at,
      };
    });
    if (!updated) return null;
    entry.task = updated;
    log("hook-back", {
      action: "finalized",
      task: updated.id,
      status: updated.status,
      target: updated.targetSessionId || updated.targetPid,
      at,
    });
    if (!getConfig().hookBack) {
      await updateTaskAwait(updated.id, (task) => ({ ...task, receiptSkipped: true, updatedAt: atOf() }));
      log("hook-back", { action: "receipt-skipped-disabled", task: updated.id, at: atOf() });
      return updated;
    }
    const senderPid = Number(updated.senderPid) || 0;
    if (!senderPid) {
      await updateTaskAwait(updated.id, (task) => ({ ...task, receiptSkipped: true, updatedAt: atOf() }));
      log("hook-back", { action: "receipt-skipped-no-sender", task: updated.id, at: atOf() });
      return updated;
    }
    const receipt = formatHookBackReceipt(updated);
    const sendFn = typeof options.sendWrite === "function"
      ? options.sendWrite
      : (path, content, signal) => sendNativeWrite(pi, ctx ?? ctxNow(), path, content, signal);
    try {
      await sendFn(`agent://${senderPid}`, receipt, undefined);
      const sentAt = atOf();
      const sent = await updateTaskAwait(updated.id, (task) => ({
        ...task,
        receiptSent: true,
        receiptSentAt: sentAt,
        updatedAt: sentAt,
      }));
      log("hook-back", { action: "receipt-sent", task: updated.id, senderPid, at: sentAt });
      return sent ?? updated;
    } catch (errorSend) {
      const detail = clipLine(errorSend instanceof Error ? errorSend.message : String(errorSend ?? ""), 240);
      const sentAt = atOf();
      await updateTaskAwait(updated.id, (task) => ({ ...task, receiptError: detail, updatedAt: sentAt }));
      log("hook-back", { action: "receipt-failed", task: updated.id, error: detail, at: sentAt });
      return updated;
    }
  }

  function finalizeActive(result, ctx, at) {
    const entries = [...activeTasks.values()];
    activeTasks.clear();
    resetTurn();
    const pending = [];
    for (const entry of entries) {
      const promise = finalizeTask(entry, result, ctx, at);
      trackPromise(promise);
      pending.push(promise);
    }
    return Promise.allSettled(pending);
  }

  function onAgentEnd(ev = {}, ctx, atInput) {
    if (ctx) latestCtx = ctx;
    if (ev?.willContinue) {
      paused = turnOpen;
      return Promise.resolve([]);
    }
    if (retrying || !turnOpen) return Promise.resolve([]);
    const at = atOf(atInput);
    const messages = Array.isArray(ev?.messages) ? ev.messages : [];
    let last;
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i]?.role === "assistant") { last = messages[i]; break; }
    }
    const text = visibleAssistantText(last);
    const errorText = plainLine(last?.errorMessage || last?.error || "", 400);
    const cancelled = stopped;
    const stopReason = String(last?.stopReason || "");
    let result;
    if (cancelled || stopReason === "aborted") {
      result = { status: "aborted", summary: text || (cancelled ? "Cancelled by user." : "Turn aborted."), error: errorText };
    } else if (stopReason === "error") {
      result = { status: "failed", summary: errorText || text || "Turn failed.", error: errorText };
    } else {
      result = { status: "completed", summary: text || "(no reply text)" };
    }
    // A pending agent_start disk write can leave a task marked received (or
    // optimistically running) while turnOpen is still true; both belong to the
    // turn that just ended. Tasks from an idle end never reach here because
    // !turnOpen returned above.
    const tasks = [...activeTasks.values()].filter((entry) =>
      entry.task?.status === "running" || entry.task?.status === "received");
    activeTasks.clear();
    turnOpen = false;
    paused = false;
    stopped = false;
    const pending = [];
    for (const entry of tasks) {
      const promise = finalizeTask(entry, result, ctx, at);
      trackPromise(promise);
      pending.push(promise);
    }
    return Promise.allSettled(pending);
  }

  function onSessionStart(ctx) {
    latestCtx = ctx ?? latestCtx;
    resetTurn();
    attachInput(ctx ?? latestCtx);
  }

  function onSessionSwitch(ctx) {
    const at = atOf();
    const pending = finalizeActive({ status: "aborted", summary: "Target session switched before completion." }, ctx ?? ctxNow(), at);
    latestCtx = ctx ?? latestCtx;
    attachInput(latestCtx);
    return pending;
  }

  function onSessionShutdown(ctx) {
    const at = atOf();
    const pending = finalizeActive({ status: "aborted", summary: "Target session closed before completion." }, ctx ?? ctxNow(), at);
    latestCtx = ctx ?? latestCtx;
    detachInput();
    resetTurn();
    return pending;
  }

  function lookupTargetSessionId(target) {
    if (target?.sessionId) return String(target.sessionId);
    const roster = readWindowRoster(controlDir);
    const tabs = Array.isArray(roster?.tabs) ? roster.tabs : [];
    const pid = Number(target?.pid) || pidOf(target?.path);
    const hit = tabs.find((tab) => (pid && Number(tab.pid) === Number(pid)) || (target?.path && tab.id && target.path === `agent://${tab.pid}`));
    return hit?.id || "";
  }

  function beforeDeliver(info = {}) {
    const cfg = getConfig();
    if (!cfg.hookBack) return null;
    const target = info.target;
    if (!isObj(target) || target.kind === "subagent") return null;
    const content = String(info.content ?? info.message ?? "").trim();
    if (!content) return null;
    const senderSessionId = String(info.senderSessionId || sessionIdOf(ctxNow()) || "").trim();
    if (!senderSessionId) return null;
    const targetPid = Number(target.pid) || pidOf(target.path) || 0;
    const targetSessionId = String(lookupTargetSessionId(target) || "").trim();
    if (!targetPid && !targetSessionId) return null;
    const at = atOf();
    const id = typeof options.idFactory === "function"
      ? String(options.idFactory())
      : `bt-${at.toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
    const task = {
      v: 1,
      kind: "hook-back",
      id,
      senderSessionId,
      senderPid: selfPid,
      senderName: clipLine(options.senderName || "", 80),
      targetSessionId,
      targetPid,
      targetName: clipLine(target.customName || target.name || target.title || target.path || "", 80),
      targetPath: String(target.path || ""),
      mode: String(info.mode || "aside"),
      bodyHash: contentHash(content),
      status: "delivering",
      createdAt: at,
      updatedAt: at,
    };
    try {
      writeTaskFile(taskRoot, task);
      log("hook-back", {
        action: "task-created",
        task: id,
        target: targetSessionId || targetPid,
        mode: task.mode,
        at,
      });
      return { root: taskRoot, id, file: taskFilePath(taskRoot, id), task };
    } catch (error) {
      log("hook-back", { action: "track-failed", task: id, error: clipLine(error instanceof Error ? error.message : String(error ?? ""), 240), at });
      return null;
    }
  }

  function afterDelivered(info = {}) {
    const handle = info.before;
    if (!handle?.id) return;
    const at = atOf();
    updateTaskRetry(handle.id, (task) => {
      if (task.finalized) return null;
      return {
        ...task,
        status: task.status === "delivering" ? "awaiting-receive" : task.status,
        deliveredAt: task.deliveredAt || at,
        updatedAt: at,
      };
    });
  }

  function deliveryFailed(info = {}) {
    const handle = info.before;
    if (!handle?.id) return;
    const task = readTask(taskRoot, handle.id);
    if (!task) return;
    if (!task.finalized && ["delivering", "awaiting-receive"].includes(task.status)) {
      removeTaskFile(handle.file || taskFilePath(taskRoot, task.id));
      log("hook-back", { action: "delivery-failed", task: task.id, reason: info.reason || "delivery-failed", at: atOf() });
    }
  }

  function pollSchedule(at, ctx) {
    if (!buddy) return;
    const cfg = getConfig();
    const dir = stateDirOf(ctx);
    if (schedCache.dir !== dir) {
      let state = { v: 1, scheduleLastAt: 0 };
      if (dir) {
        try {
          const raw = JSON.parse(readFileSync(join(dir, SCHEDULE_STATE_FILE), "utf8"));
          if (isObj(raw) && raw.v === 1) state.scheduleLastAt = Math.max(0, Number(raw.scheduleLastAt) || 0);
        } catch {}
      }
      schedCache = { dir, state, wasEnabled: null, lastCheck: -Infinity, retryAt: 0, lastRetryLogAt: 0 };
    }
    if (at - schedCache.lastCheck < schedulePollMs) return;
    schedCache.lastCheck = at;
    if (!cfg.schedule) {
      schedCache.wasEnabled = false;
      schedCache.retryAt = 0;
      return;
    }
    const intervalMs = cfg.scheduleMinutes * 60_000;
    if (schedCache.wasEnabled !== true) {
      if (schedCache.wasEnabled === false || !schedCache.state.scheduleLastAt) {
        schedCache.state.scheduleLastAt = at;
        saveScheduleState(schedCache);
      }
      schedCache.wasEnabled = true;
    }
    if (!schedCache.state.scheduleLastAt) {
      schedCache.state.scheduleLastAt = at;
      saveScheduleState(schedCache);
      return;
    }
    const dueAt = schedCache.state.scheduleLastAt + intervalMs;
    if (at < dueAt || at < schedCache.retryAt) return;
    const result = dispatcher.dispatch({
      type: "schedule",
      key: String(dueAt),
      at,
      title: `Scheduled Buddy scan is due (every ${cfg.scheduleMinutes} minutes).`,
      lines: [
        `Repository: ${cwdOf(ctx) || "(unknown cwd)"}`,
        "Review project progress, active or failed tabs, recent commits and memory. Update memory only when warranted.",
      ],
    });
    if (result.ok || result.reason === "duplicate") {
      schedCache.state.scheduleLastAt = at;
      schedCache.retryAt = 0;
      saveScheduleState(schedCache);
      return;
    }
    if (result.reason === "disabled") return;
    schedCache.retryAt = at + Math.min(intervalMs, 5_000);
    if (at - schedCache.lastRetryLogAt >= 30_000) {
      schedCache.lastRetryLogAt = at;
      log("schedule", { action: "retry", reason: result.reason || "unknown", at });
    }
  }

  let schedCache = { dir: "", state: { v: 1, scheduleLastAt: 0 }, wasEnabled: null, lastCheck: -Infinity, retryAt: 0, lastRetryLogAt: 0 };

  function saveScheduleState(cache) {
    if (!cache.dir) return;
    try {
      atomicWrite(join(cache.dir, SCHEDULE_STATE_FILE), JSON.stringify(cache.state, null, 2) + "\n");
    } catch {}
  }

  let commitWasEnabled = false;
  let lastCommitPoll = 0;
  let commitContext = null;
  const pendingCommits = new Map();

  function tryDispatchCommit(at) {
    if (!pendingCommits.size) return;
    const commits = [...pendingCommits.values()].sort((a, b) => a.timeMs - b.timeMs || a.hash.localeCompare(b.hash));
    const lines = commits.slice(0, 8).map((commit) => `${commit.short} ${commit.subject} (${commit.iso})`);
    if (commits.length > 8) lines.push(`+${commits.length - 8} more commits`);
    const branch = commitContext?.branch || "unknown";
    const title = `New commit${commits.length === 1 ? "" : "s"} detected on ${branch} (${commits.length}).`;
    const key = contentHash(commits.map((commit) => commit.hash).join("\n")).slice(0, 20);
    const result = dispatcher.dispatch({
      type: "newCommit",
      key,
      at,
      title,
      lines: [
        `Repository: ${commitContext?.cwd || cwdOf(ctxNow()) || "(unknown cwd)"}`,
        `Branch: ${branch}${commitContext?.detached ? " (detached HEAD)" : ""}`,
        ...lines,
      ],
    });
    if (result.ok || result.reason === "duplicate" || result.reason === "disabled") {
      pendingCommits.clear();
      commitContext = null;
      if (!result.ok) log("new-commit", { action: "skipped", reason: result.reason || "unknown", key, at });
    } else if (result.reason === "throttled") {
      log("new-commit", { action: "deferred", reason: result.reason, retryInMs: result.retryInMs, at });
    } else if (result.reason === "wake-failed") {
      log("new-commit", { action: "deferred", reason: result.reason, at });
    }
  }

  let commitInFlight = false;
  let commitEpoch = 0;

  function applyCommitEvent(event, at) {
    if (!event) return;
    for (const commit of event.commits) pendingCommits.set(commit.hash, commit);
    commitContext = { cwd: event.cwd, branch: event.branch, detached: event.detached };
    log("new-commit", {
      action: "detected",
      count: event.commits.length,
      head: event.head,
      branch: event.branch,
      detached: event.detached,
      commits: event.commits.slice(0, 8).map((commit) => `${commit.short} ${commit.subject}`),
      at,
    });
  }

  function pollCommit(at, ctx) {
    if (!buddy) return;
    const cfg = getConfig();
    if (!cfg.newCommit) {
      if (commitWasEnabled) {
        commitEpoch++;
        commitMonitor.reset();
        pendingCommits.clear();
        commitContext = null;
      }
      commitWasEnabled = false;
      lastCommitPoll = 0;
      return;
    }
    if (!commitWasEnabled) {
      commitEpoch++;
      commitMonitor.reset();
      pendingCommits.clear();
      commitContext = null;
      commitWasEnabled = true;
      lastCommitPoll = 0;
    }
    if (lastCommitPoll && at - lastCommitPoll < commitPollMs) {
      if (pendingCommits.size) tryDispatchCommit(at);
      return;
    }
    // Never overlap git polls; a slow async snapshot keeps the previous
    // baseline until it resolves and the next due tick resumes.
    if (commitInFlight) return;
    lastCommitPoll = at;
    const cwd = cwdOf(ctx);
    if (!cwd) return;
    const epoch = commitEpoch;
    if (typeof commitMonitor.pollAsync === "function") {
      commitInFlight = true;
      const promise = commitMonitor.pollAsync(at).then((event) => {
        commitInFlight = false;
        if (epoch !== commitEpoch || !getConfig().newCommit) return;
        applyCommitEvent(event, at);
        if (pendingCommits.size) tryDispatchCommit(at);
      }).catch((error) => {
        commitInFlight = false;
        log("trigger", { action: "poll-error", error: clipLine(error instanceof Error ? error.message : String(error ?? ""), 240), at });
      });
      trackPromise(promise);
      return;
    }
    let event = null;
    try { event = commitMonitor.poll(at); } catch (error) {
      log("trigger", { action: "poll-error", error: clipLine(error instanceof Error ? error.message : String(error ?? ""), 240), at });
      return;
    }
    applyCommitEvent(event, at);
    if (pendingCommits.size) tryDispatchCommit(at);
  }

  let lastInboxPoll = -Infinity;
  let tabRetryAt = 0;
  const pendingTabCompletions = new Map();

  function tryDispatchTabCompletions(at) {
    if (!pendingTabCompletions.size || at < tabRetryAt) return;
    const events = [...pendingTabCompletions.values()].sort((a, b) => a.eventAt - b.eventAt || a.key.localeCompare(b.key));
    const single = events.length === 1;
    const tabLine = (event) => `Tab: ${event.name}${event.bits.length ? ` (${event.bits.join("; ")})` : ""}`;
    const lines = [];
    let title;
    if (single) {
      title = `Background tab completed a task: ${events[0].name}`;
      lines.push(tabLine(events[0]), `Completed at: ${new Date(events[0].eventAt).toISOString()}`);
    } else {
      const names = events.slice(0, 4).map((event) => event.name);
      title = `${events.length} background tabs completed tasks: ${names.join(", ")}${events.length > names.length ? `, +${events.length - names.length} more` : ""}`;
      for (const event of events.slice(0, 10)) {
        lines.push(`${tabLine(event)} — completed at ${new Date(event.eventAt).toISOString()}`);
      }
      if (events.length > 10) lines.push(`+${events.length - 10} more background tabs completed`);
    }
    lines.push("The user is currently focused on another tab; do not interrupt unless this changes something they need to know.");
    const key = single ? events[0].key : contentHash(events.map((event) => event.key).join("\n")).slice(0, 20);
    const result = dispatcher.dispatch({ type: "tabCompleted", key, at, title, lines });
    if (result.ok || result.reason === "duplicate" || result.reason === "disabled") {
      pendingTabCompletions.clear();
      tabRetryAt = 0;
      if (!result.ok) log("tab-completed", { action: "skipped", reason: result.reason || "unknown", count: events.length, at });
    } else if (result.reason === "throttled") {
      tabRetryAt = Number(result.retryAt) || at + (Number(result.retryInMs) || 0);
      log("tab-completed", { action: "deferred", reason: result.reason, count: events.length, retryInMs: result.retryInMs, at });
    } else if (result.reason === "wake-failed") {
      log("tab-completed", { action: "deferred", reason: result.reason, count: events.length, at });
    }
  }

  function pollInbox(at, ctx) {
    if (!buddy) return;
    if (at - lastInboxPoll < inboxPollMs) {
      if (pendingTabCompletions.size) tryDispatchTabCompletions(at);
      return;
    }
    lastInboxPoll = at;
    const dir = stateDirOf(ctx);
    if (dir) {
      const file = join(dir, TRIGGER_INBOX_FILE);
      if (existsSync(file)) {
        const read = `${file}.read-${process.pid}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
        let renamed = false;
        try { renameSync(file, read); renamed = true; } catch {}
        if (renamed) {
          let text = "";
          try { text = readFileSync(read, "utf8"); } catch {}
          try { unlinkSync(read); } catch {}
          for (const line of text.split(/\r?\n/)) {
            if (!line.trim()) continue;
            let event;
            try { event = JSON.parse(line); } catch { continue; }
            if (!isObj(event) || event.v !== 1 || event.kind !== "tab_completed") continue;
            const eventAt = Number(event.at) || at;
            if (at - eventAt > (options.tabCompletedMaxAgeMs ?? TAB_COMPLETED_MAX_AGE_MS)) {
              log("tab-completed", { action: "skipped", reason: "stale", id: event.id || "", at });
              continue;
            }
            const tab = isObj(event.tab) ? event.tab : {};
            const name = clipLine(tab.name || tab.title || tab.id || "tab", 60);
            const bits = [];
            if (tab.id) bits.push(`sessionId ${tab.id}`);
            if (Number(tab.pid) > 0) bits.push(`pid ${tab.pid}`);
            const key = String(event.id || `tab:${tab.id || ""}:${eventAt}`);
            pendingTabCompletions.set(key, { key, name, bits, eventAt });
          }
        }
      }
    }
    if (pendingTabCompletions.size) tryDispatchTabCompletions(at);
  }

  let lastHookPoll = -Infinity;

  function pollHookBackSender(at, ctx) {
    if (!buddy) return;
    if (at - lastHookPoll < hookPollMs) return;
    lastHookPoll = at;
    const cfg = getConfig();
    if (!cfg.hookBack) return;
    const mySessionId = sessionIdOf(ctx);
    for (const task of listTasks(taskRoot)) {
      const mine = Number(task.senderPid) === selfPid && (!task.senderSessionId || !mySessionId || task.senderSessionId === mySessionId);
      const created = Number(task.createdAt) || 0;
      const updated = Number(task.updatedAt) || created;
      if (!task.finalized) {
        if (mine && created && at - created >= timeoutMs) {
          const finishTimeout = (timedOut) => {
            if (!timedOut) return;
            log("hook-back", { action: "timeout", task: timedOut.id, target: timedOut.targetSessionId || timedOut.targetPid, at });
            sendFallbackReceipt(timedOut, at);
          };
          updateTaskRetry(task.id, (current) => {
            if (current.finalized || TERMINAL_TASK_STATUS[current.status]) return null;
            return {
              ...current,
              status: "timeout",
              summary: `No completion receipt within ${Math.round(timeoutMs / 60_000)} minutes.`,
              endedAt: at,
              finalizedAt: at,
              finalized: true,
              updatedAt: at,
            };
          }, { onApplied: finishTimeout });
          continue;
        }
        const targetPid = Number(task.targetPid) || 0;
        const targetGone = mine && targetPid > 0 && targetPid !== selfPid && !isPidAlive(targetPid) &&
          ["delivering", "awaiting-receive", "received", "running"].includes(task.status);
        if (targetGone) {
          const finishGone = (closed) => {
            if (!closed) return;
            log("hook-back", { action: "target-gone", task: closed.id, target: closed.targetSessionId || closed.targetPid, at });
            sendFallbackReceipt(closed, at);
          };
          updateTaskRetry(task.id, (current) => {
            if (current.finalized || TERMINAL_TASK_STATUS[current.status]) return null;
            return {
              ...current,
              status: "aborted",
              summary: "Target session ended before the task completed.",
              error: "target process is no longer running",
              endedAt: at,
              finalizedAt: at,
              finalized: true,
              updatedAt: at,
            };
          }, { onApplied: finishGone });
          continue;
        }
      } else if (mine && !task.receiptSent && !task.receiptSkipped && !task.localFallbackAt) {
        const finalAt = Number(task.finalizedAt || task.endedAt) || updated;
        if (at - finalAt >= (options.fallbackDelayMs ?? HOOK_BACK_FALLBACK_DELAY_MS)) {
          const current = readTask(taskRoot, task.id);
          if (current && current.finalized && !current.receiptSent && !current.receiptSkipped && !current.localFallbackAt) {
            sendFallbackReceipt(current, at);
          }
        }
      }
      if (updated && at - updated > cleanupMs) {
        removeTaskFile(taskFilePath(taskRoot, task.id));
      }
    }
  }

  function poll(atInput) {
    const at = atOf(atInput);
    if (!buddy) return;
    const ctx = ctxNow();
    for (const source of [pollSchedule, pollCommit, pollInbox, pollHookBackSender]) {
      try { source(at, ctx); } catch (error) {
        log("trigger", { action: "poll-error", error: clipLine(error instanceof Error ? error.message : String(error ?? ""), 240), at });
      }
    }
  }

  async function flush() {
    while (inflight.size) {
      await Promise.allSettled([...inflight]);
    }
  }

  function snapshot() {
    return {
      config: getConfig(),
      turnOpen,
      retrying,
      activeTasks: [...activeTasks.values()].map((entry) => ({ id: entry.id, status: entry.task?.status || "" })),
      pendingCommits: [...pendingCommits.keys()],
      pendingTabCompletions: [...pendingTabCompletions.keys()],
    };
  }

  return {
    bindContext,
    onSessionStart,
    onSessionSwitch,
    onSessionShutdown,
    onMessageEnd,
    onAgentStart,
    onAgentEnd,
    onAutoRetryStart,
    onAutoRetryEnd,
    beforeDeliver,
    afterDelivered,
    deliveryFailed,
    poll,
    flush,
    snapshot,
    formatReceipt: formatHookBackReceipt,
    get taskRoot() { return taskRoot; },
    get config() { return getConfig(); },
  };
}

export function installBuddyTriggers(pi, options = {}) {
  const hub = createTriggerHub({ ...options, pi });
  if (!pi?.on) return hub;
  const main = (ctx) => !ctx || (
    (ctx.mode === undefined || ctx.mode === "tui") &&
    (ctx.agent?.kind ?? "main") === "main"
  );
  pi.on?.("session_start", (_ev, ctx) => {
    if (main(ctx)) hub.onSessionStart(ctx);
  });
  pi.on?.("session_switch", (_ev, ctx) => {
    if (!main(ctx)) return undefined;
    return hub.onSessionSwitch(ctx);
  });
  pi.on?.("session_clear", (_ev, ctx) => {
    if (!main(ctx)) return undefined;
    return hub.onSessionSwitch(ctx);
  });
  pi.on?.("session_shutdown", (_ev, ctx) => {
    if (!main(ctx)) return undefined;
    return hub.onSessionShutdown(ctx);
  });
  pi.on?.("message_end", (ev, ctx) => {
    if (!main(ctx)) return undefined;
    hub.bindContext(ctx);
    return hub.onMessageEnd(ev?.message, ctx);
  });
  // OMP also exposes the irc_message session event; matching through either
  // path is idempotent because the task leaves awaiting-receive immediately.
  pi.on?.("irc_message", (ev, ctx) => {
    if (!main(ctx)) return undefined;
    hub.bindContext(ctx);
    return hub.onMessageEnd(ev?.message, ctx);
  });
  pi.on?.("agent_start", (_ev, ctx) => {
    if (!main(ctx)) return undefined;
    hub.bindContext(ctx);
    return hub.onAgentStart(ctx);
  });
  pi.on?.("agent_end", (ev, ctx) => {
    if (!main(ctx)) return undefined;
    hub.bindContext(ctx);
    return hub.onAgentEnd(ev ?? {}, ctx);
  });
  pi.on?.("auto_retry_start", () => hub.onAutoRetryStart());
  pi.on?.("auto_retry_end", () => hub.onAutoRetryEnd());
  return hub;
}
