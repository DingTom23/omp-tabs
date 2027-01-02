// Independent subsessions: each one is a stock OMP RPC process with its own
// context, file history and tools. The parent extension supervises turns,
// reuses OMP's native background-job delivery for final reports, and only
// exposes a compact snapshot and private command files to the launcher.
import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  renameSync,
  rmSync,
  statSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { cut } from "./omp-tabs-look.ts";
import {
  clearPendingReport,
  consumePendingReport,
  detectCrossInstance,
  writeJsonAtomic,
  writePendingReport,
  writeRoutes,
} from "./omp-tabs-mesh.ts";
import {
  buildHistory,
  descendantsOf,
  findSessionTarget,
  markPromoted,
  moveSession,
  readTree,
  readSubsessionStates,
} from "./omp-tabs-tree.ts";
import { extractIrcFromMessage, extractIrcFromWrite } from "./omp-tabs-irc.ts";

export const ANCHOR_TYPE = "omp-tabs-subsession";
export const MESSAGE_TYPE = "omp-tabs-subsession-message";
export const STATE_DIR = ".omp-tabs-subsessions";
const WIDGET_KEY = "omp-tabs-subsessions";
const MAX_BLOCKS = 140;
const MAX_TOOL_ROWS = 16;
const MAX_ROWS_SHOWN = 5;
const MAX_RECEIPTS = 512;
const RECEIPT_TTL_MS = 10 * 60 * 1000;
const MAX_WRAPPER_JOBS = 200;
const MAX_PENDING_REPORTS = 32;
const MAX_OUTBOX_ACKS = 256;
const BRIDGE_PREFIX = "omp-tabs-sub-";
const TEARDOWN_WAIT_MS = 1500;

const C = {
  reset: "\x1b[0m",
  dim: "\x1b[38;2;93;104;119m",
  muted: "\x1b[38;2;137;153;171m",
  accent: "\x1b[38;2;132;186;241m",
  green: "\x1b[38;2;131;205;162m",
  amber: "\x1b[38;2;240;187;107m",
  red: "\x1b[38;2;242;133;128m",
  bright: "\x1b[38;2;248;248;248m",
};

export function errorText(value) {
  if (typeof value === "string") return value;
  if (value && typeof value === "object") {
    if (typeof value.message === "string" && value.message) return value.message;
    if (typeof value.error === "string" && value.error) return value.error;
    try {
      return JSON.stringify(value);
    } catch {
      return String(value);
    }
  }
  return value == null ? "" : String(value);
}

const plain = (value, max) => {
  const s = sanitizeSubText(value)
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return [...s].slice(0, max).join("");
};

// C0/C1 controls (except newline/tab) and the common Unicode format characters
// that can spoof or reorder rendered terminal text.
const UNSAFE_TEXT_RE = /[\x00-\x08\x0b-\x1f\x7f-\x9f\u061c\u200b-\u200f\u202a-\u202e\u2060-\u206f\ufeff\ufff9-\ufffb]/;

/**
 * Terminal-safe text for snapshots, persisted state and Go-side rendering:
 * removes complete OSC/CSI/DCS sequences, then drops remaining C0/C1/Cf
 * characters while preserving newlines (and folding tabs to spaces).
 */
export function sanitizeSubText(value, max = 0) {
  let s = String(value ?? "");
  if (max && s.length > max * 2 + 128) s = s.slice(0, max * 2 + 128);
  if (UNSAFE_TEXT_RE.test(s)) {
    s = s.replace(/\r\n?/g, "\n");
    if (/[\x1b\x90\x98\x9b\x9d\x9e\x9f]/.test(s)) {
      s = s
        .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?/g, "")
        .replace(/\x1b[P^_X][^\x1b]*(?:\x1b\\)?/g, "")
        .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "")
        .replace(/\x1b[ -/]*[0-~]/g, "")
        .replace(/\x9b[0-?]*[ -/]*[@-~]/g, "")
        .replace(/\x9d[^\x07\x9c]*(?:\x07|\x9c)?/g, "")
        .replace(/\x90[^\x9c]*(?:\x9c)?/g, "")
        .replace(/\x9e[^\x9c]*(?:\x9c)?/g, "")
        .replace(/\x9f[^\x9c]*(?:\x9c)?/g, "")
        .replace(/\x98[^\x9c]*(?:\x9c)?/g, "");
    }
    s = s.replace(/[\p{Cc}\p{Cf}]/gu, (ch) => (ch === "\n" ? "\n" : ch === "\t" ? " " : ""));
  } else if (s.includes("\r")) {
    s = s.replace(/\r\n?/g, "\n");
  }
  return max && s.length > max ? s.slice(0, max) : s;
}

export function cleanSubName(value) {
  return plain(value, 40);
}
export function clipText(value, max) {
  const s = String(value ?? "");
  return s.length > max ? s.slice(0, max) + "…" : s;
}
function cutWidth(value, width) {
  try {
    return cut(String(value ?? ""), width);
  } catch {
    return clipText(plain(value, width), width);
  }
}
function cellWidth(value) {
  try {
    return Bun.stringWidth(String(value ?? ""));
  } catch {
    return [...String(value ?? "")].length;
  }
}
function padWidth(value, width) {
  const text = cutWidth(value, width);
  return text + " ".repeat(Math.max(0, width - cellWidth(text)));
}

function upstreamPin(model) {
  const compat = model?.compat;
  if (!compat || typeof compat !== "object") return "";
  const provider = String(model.provider ?? "").toLowerCase();
  const base = String(model.baseUrl ?? "").toLowerCase();
  const routing = (value) => {
    const only = value?.only;
    return Array.isArray(only) && only.length === 1 && typeof only[0] === "string" && only[0] ? only[0] : "";
  };
  if ((provider === "openrouter" || base.includes("openrouter.ai")) && "openRouterRouting" in compat) {
    return routing(compat.openRouterRouting);
  }
  if (
    (provider === "vercelaigateway" || provider === "vercel-ai-gateway" || base.includes("ai-gateway.vercel.sh")) &&
    "vercelGatewayRouting" in compat
  ) {
    return routing(compat.vercelGatewayRouting);
  }
  return "";
}

/** Exact provider/model identity, with the aggregator upstream pin when present. */
export function canonicalModel(model) {
  if (!model || !model.provider || !model.id) return "";
  const pin = upstreamPin(model);
  return `${model.provider}/${model.id}${pin ? "@" + pin : ""}`;
}

export function splitModelSelector(selector) {
  const text = String(selector ?? "").trim();
  const slash = text.indexOf("/");
  if (slash <= 0 || slash === text.length - 1) return undefined;
  const base = text;
  const provider = text.slice(0, slash);
  const rest = text.slice(slash + 1);
  const at = rest.lastIndexOf("@");
  if (at > 0 && at < rest.length - 1) {
    return { provider, id: rest.slice(0, at), base: `${provider}/${rest.slice(0, at)}`, pin: rest.slice(at + 1) };
  }
  return { provider, id: rest, base, pin: "" };
}

export function canonicalStateModel(model) {
  return canonicalModel(model);
}

export const EFFORT_NAMES = ["auto", "off", "minimal", "low", "medium", "high", "xhigh", "max", "persistent"];

export function normalizeEffort(value) {
  const level = String(value ?? "").trim().toLowerCase();
  if (level === "inherit") return "";
  if (!EFFORT_NAMES.includes(level)) {
    throw new Error(`Unknown reasoning_effort "${value}". Use one of: ${EFFORT_NAMES.join(", ")}.`);
  }
  return level;
}

/** The selector the user chose on the current parent branch, preserving auto. */
export function parentEffort(ctx, pi) {
  let configured;
  try {
    const branch = ctx?.sessionManager?.getBranch?.() ?? [];
    for (const entry of branch) {
      if (entry?.type !== "thinking_level_change") continue;
      const value = entry.configured ?? entry.thinkingLevel;
      if (value) configured = String(value);
    }
  } catch {
    /* older hosts */
  }
  if (configured) return configured === "inherit" ? "" : configured;
  // No branch entry: the session never changed effort in-session. Returning
  // undefined lets the child resolve the same OMP default instead of treating
  // getThinkingLevel()'s auto-resolved value as the user's choice.
  return undefined;
}

function processAlive(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    return error?.code === "EPERM";
  }
}

/** Best-effort cleanup of bridge dirs left behind by dead/past processes. */
function scavengeStaleBridges() {
  let names = [];
  try {
    names = readdirSync(tmpdir()).filter((name) => name.startsWith(BRIDGE_PREFIX));
  } catch {
    return;
  }
  const now = Date.now();
  for (const name of names) {
    const path = join(tmpdir(), name);
    try {
      const stat = statSync(path);
      if (!stat.isDirectory()) continue;
      const owner = /^(\d+)-/.exec(name.slice(BRIDGE_PREFIX.length));
      if (owner) {
        const pid = Number(owner[1]);
        if (pid && pid !== process.pid && processAlive(pid)) continue;
        if (pid && pid !== process.pid) {
          try {
            rmSync(path, { recursive: true, force: true });
          } catch {}
          continue;
        }
      }
      if (now - stat.mtimeMs > 24 * 60 * 60 * 1000) {
        try {
          rmSync(path, { recursive: true, force: true });
        } catch {}
      }
    } catch {}
  }
}

export function hiddenChildSessions(sessionDir) {
  const ids = new Set();
  if (!sessionDir) return ids;
  const dir = join(sessionDir, STATE_DIR);
  let files = [];
  try {
    files = readdirSync(dir).filter((name) => name.endsWith(".json"));
  } catch {
    return ids;
  }
  for (const name of files) {
    try {
      const data = JSON.parse(readFileSync(join(dir, name), "utf8"));
      for (const sub of data?.subs ?? []) if (typeof sub?.sessionId === "string" && sub.sessionId) ids.add(sub.sessionId);
    } catch {
      /* a half-written or foreign file is ignored */
    }
  }
  return ids;
}

// --- RPC child process -------------------------------------------------------

export class RpcChild {
  get pid() {
    return Number(this.p?.pid) || 0;
  }
  constructor({ exe, args, cwd, env }) {
    this.seq = 0;
    this.pending = new Map();
    this.promptWaiters = new Map();
    this.onEvent = () => {};
    this.onExit = () => {};
    this.stderr = "";
    this.exited = false;
    this.disposed = false;
    this.expectedClose = false;
    this.disposing = undefined;
    this.p = spawn(exe, args, { cwd, env, stdio: ["pipe", "pipe", "pipe"], windowsHide: true });
    let resolveReady, rejectReady;
    this.ready = new Promise((resolve, reject) => {
      resolveReady = resolve;
      rejectReady = reject;
    });
    this.ready.catch(() => {});
    this.resolveReady = resolveReady;
    this.rejectReady = rejectReady;
    let buffer = "";
    const startup = setTimeout(() => rejectReady(new Error("Subsession RPC startup timed out.")), 30000);
    startup.unref?.();
    this.ready.then(() => clearTimeout(startup), () => clearTimeout(startup));
    this.p.stdout.setEncoding("utf8");
    this.p.stdout.on("data", (chunk) => {
      buffer += chunk;
      for (let at; (at = buffer.indexOf("\n")) >= 0; ) {
        const line = buffer.slice(0, at).replace(/\r$/, "");
        buffer = buffer.slice(at + 1);
        if (!line.trim()) continue;
        let frame;
        try {
          frame = JSON.parse(line);
        } catch {
          continue;
        }
        this.frame(frame);
      }
    });
    this.p.stderr.setEncoding("utf8");
    this.p.stderr.on("data", (chunk) => {
      this.stderr = (this.stderr + chunk).slice(-4000);
    });
    this.p.stdin.on("error", () => {});
    this.p.on("error", (error) => this.exit(-1, null, error?.message || String(error)));
    this.p.on("exit", (code, signal) => this.exit(code, signal));
  }
  frame(frame) {
    if (frame?.type === "ready") {
      const resolve = this.resolveReady;
      this.resolveReady = null;
      this.rejectReady = null;
      resolve?.(frame);
      this.onEvent(frame);
      return;
    }
    if (frame?.type === "response" && frame.id && this.pending.has(frame.id)) {
      const pending = this.pending.get(frame.id);
      this.pending.delete(frame.id);
      clearTimeout(pending.timer);
      if (frame.success === false) pending.reject(new Error(String(frame.error || "RPC command failed")));
      else pending.resolve(frame);
      return;
    }
    if (frame?.type === "rpc_chunk") return;
    try {
      this.onEvent(frame);
    } catch {
      /* never let a UI reducer break the RPC reader */
    }
    if (frame?.type === "prompt_result" && frame.id && this.promptWaiters.has(frame.id)) {
      const resolve = this.promptWaiters.get(frame.id);
      this.promptWaiters.delete(frame.id);
      resolve(frame);
    }
  }
  write(frame) {
    if (this.exited || this.disposed) throw new Error("Subsession process is not running.");
    this.p.stdin.write(JSON.stringify(frame) + "\n");
  }
  request(frame, timeout = 20000) {
    const id = frame.id || `r${++this.seq}`;
    const payload = { ...frame, id };
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`Subsession RPC timeout: ${frame.type}`));
      }, timeout);
      timer.unref?.();
      this.pending.set(id, { resolve, reject, timer });
      try {
        this.write(payload);
      } catch (error) {
        clearTimeout(timer);
        this.pending.delete(id);
        reject(error);
      }
    });
  }
  waitPrompt(id) {
    return new Promise((resolve) => this.promptWaiters.set(id, resolve));
  }
  resolveWait(id, frame) {
    const resolve = this.promptWaiters.get(id);
    this.promptWaiters.delete(id);
    if (resolve && frame) resolve(frame);
  }
  cancelWait(id) {
    this.promptWaiters.delete(id);
  }
  send(frame) {
    try {
      this.write(frame);
      return true;
    } catch {
      return false;
    }
  }
  exit(code, signal, error) {
    if (this.exited) return;
    this.exited = true;
    this.disposed = true;
    const message = error || `OMP exited (${signal || "code " + (code ?? "?")})`;
    const rejectReady = this.rejectReady;
    this.resolveReady = this.rejectReady = null;
    rejectReady?.(new Error(message));
    for (const pending of this.pending.values()) {
      clearTimeout(pending.timer);
      pending.reject(new Error(message));
    }
    this.pending.clear();
    for (const resolve of this.promptWaiters.values()) {
      resolve({ type: "prompt_result", status: "failed", error: message, exited: true });
    }
    this.promptWaiters.clear();
    if (!this.expectedClose) {
      try {
        this.onExit(code, signal, message);
      } catch {
        /* teardown */
      }
    }
  }
  dispose() {
    if (this.disposing) return this.disposing;
    this.disposing = (async () => {
      this.expectedClose = true;
      if (this.exited) return;
      try {
        this.p.stdin.end();
      } catch {}
      const exited = await new Promise((resolve) => {
        const timer = setTimeout(() => resolve(false), 1200);
        timer.unref?.();
        this.p.once("exit", () => {
          clearTimeout(timer);
          resolve(true);
        });
        if (this.exited) {
          clearTimeout(timer);
          resolve(true);
        }
      });
      if (!exited && this.p.pid) {
        if (process.platform === "win32") {
          try {
            spawn("taskkill", ["/PID", String(this.p.pid), "/T", "/F"], { windowsHide: true, stdio: "ignore" }).unref?.();
          } catch {
            try {
              this.p.kill();
            } catch {}
          }
        } else {
          try {
            this.p.kill("SIGKILL");
          } catch {}
        }
      }
    })();
    return this.disposing;
  }
}

// --- formatting helpers ------------------------------------------------------

function stateLabel(state, en) {
  if (en) {
    return { running: "running", waiting: "waiting for approval", completed: "completed", failed: "failed", cancelled: "cancelled" }[state] || state;
  }
  return { running: "运行中", waiting: "等待批准", completed: "已完成", failed: "已失败", cancelled: "已取消" }[state] || state;
}
function glyph(state) {
  return state === "waiting" ? "!" : state === "running" ? "●" : state === "completed" ? "●" : state === "failed" ? "●" : "○";
}
function stateColor(state) {
  return { running: C.accent, waiting: C.amber, completed: C.green, failed: C.red, cancelled: C.dim }[state] || C.dim;
}
export function formatDuration(ms) {
  const s = Math.max(0, Math.floor(ms / 1000));
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m${String(s % 60).padStart(2, "0")}s`;
}
function shortModel(model) {
  return String(model || "").replace(/^Claude\s+/i, "");
}
function effortText(sub) {
  if (!sub.effort) return sub.effective || "auto";
  if (sub.effort === "auto" && sub.effective) return `auto → ${sub.effective}`;
  return sub.effort;
}
function firstLine(text) {
  return plain(String(text ?? "").split(/\r?\n/).find((line) => line.trim()) || "", 100);
}
function parseMaybe(value) {
  if (typeof value === "string") {
    try {
      return JSON.parse(value);
    } catch {
      return undefined;
    }
  }
  return value;
}
function contentText(content) {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .filter((part) => part?.type === "text" && typeof part.text === "string")
    .map((part) => part.text)
    .join("\n");
}
function toolResultText(result) {
  const parsed = parseMaybe(result);
  if (typeof parsed === "string") return parsed;
  if (parsed?.content) return contentText(parsed.content);
  return "";
}
function parseArgs(args) {
  const parsed = parseMaybe(args);
  return parsed && typeof parsed === "object" ? parsed : {};
}
function toolLabel(name, args, en) {
  const arg = parseArgs(args);
  if (/^(read|read_file)$/i.test(name)) return en ? "Read" : "读取";
  if (/^(write|write_file)$/i.test(name)) return en ? "Write" : "写入";
  if (/^(edit|apply_patch|ast_edit)$/i.test(name)) return en ? "Edit" : "编辑";
  if (/^(grep|search|find|glob)$/i.test(name)) return en ? "Search" : "搜索";
  if (/^(bash|shell|exec)$/i.test(name)) return en ? "Run" : "运行";
  if (/^(?:message_session|send_message)$/.test(name)) {
    const dest = String(arg.target ?? arg.to ?? "").trim().toLowerCase();
    if (!dest || dest === "parent" || dest === "main" || dest === "主会话") return en ? "Message parent" : "发消息给主会话";
    return en ? "Message session" : "发消息给会话";
  }
  if (name === "ask") return en ? "Ask" : "询问";
  if (name === "task") return en ? "Subagent" : "子任务";
  return name;
}
function toolTarget(name, args) {
  const arg = parseArgs(args);
  const pick =
    arg.command ??
    arg.cmd ??
    arg.path ??
    arg.file_path ??
    arg.pattern ??
    arg.query ??
    arg.url ??
    (arg.task ? plain(arg.task, 80) : undefined) ??
    "";
  return plain(pick, 96);
}
function markQueuedDelivered(sub, text) {
  for (let i = sub.blocks.length - 1; i >= 0; i--) {
    const block = sub.blocks[i];
    if (block.k !== "msg" || block.state !== "queued") continue;
    const match = block.raw || block.text;
    if (!match || text.includes(match)) {
      block.state = "delivered";
      delete block.raw;
    }
  }
}
function pruneBlocks(sub) {
  if (sub.blocks.length <= MAX_BLOCKS) return;
  const drop = sub.blocks.length - MAX_BLOCKS;
  sub.blocks = sub.blocks.slice(drop);
  sub.groupIndex = sub.groupIndex >= drop ? sub.groupIndex - drop : -1;
  sub.lastSayIndex = sub.lastSayIndex >= drop ? sub.lastSayIndex - drop : -1;
}
function pushBlock(sub, block) {
  sub.blocks.push(block);
  pruneBlocks(sub);
  return block;
}
function sanitizeBlock(block) {
  if (!block || typeof block !== "object") return null;
  const { raw, id, doneAt, ...rest } = block;
  const out = { ...rest };
  if (typeof out.text === "string") out.text = sanitizeSubText(out.text);
  if (typeof out.from === "string") out.from = sanitizeSubText(out.from, 120);
  if (typeof out.tone === "string") out.tone = sanitizeSubText(out.tone, 40);
  if (out.k === "group") {
    const rows = Array.isArray(out.rows) ? out.rows : [];
    out.rows = rows
      .filter((row) => row && typeof row === "object")
      .slice(-MAX_TOOL_ROWS)
      .map((row) => {
        const { id: rid, ...restRow } = row;
        const clean = { ...restRow };
        if (typeof clean.name === "string") clean.name = sanitizeSubText(clean.name, 80);
        if (typeof clean.label === "string") clean.label = sanitizeSubText(clean.label, 160);
        if (typeof clean.target === "string") clean.target = sanitizeSubText(clean.target, 400);
        if (Array.isArray(clean.lines)) clean.lines = clean.lines.map((line) => sanitizeSubText(line, 400));
        return clean;
      });
  }
  return out;
}
function serializeBlocks(blocks) {
  return (Array.isArray(blocks) ? blocks : [])
    .slice(-MAX_BLOCKS)
    .map(sanitizeBlock)
    .filter(Boolean);
}
function normalizeHydratedBlock(block) {
  if (!block || typeof block !== "object" || Array.isArray(block)) return null;
  const k = String(block.k ?? "");
  if (!["say", "msg", "out", "note", "task", "group"].includes(k)) return null;
  const out = { ...block, k };
  if (k === "group") {
    delete out.text;
    delete out.from;
    delete out.tone;
    const rows = Array.isArray(block.rows) ? block.rows : [];
    out.rows = rows.flatMap((row) => {
      if (!row || typeof row !== "object" || Array.isArray(row)) return [];
      const r = { ...row };
      if (typeof r.name !== "string") r.name = "";
      if (typeof r.label !== "string") r.label = "";
      if (typeof r.target !== "string") r.target = "";
      if (!["running", "waiting", "done", "fail", "quiet"].includes(r.state)) r.state = "done";
      r.name = sanitizeSubText(r.name, 80);
      r.label = sanitizeSubText(r.label, 160);
      r.target = sanitizeSubText(r.target, 400);
      r.lines = Array.isArray(r.lines) ? r.lines.filter((l) => typeof l === "string").map((l) => sanitizeSubText(l, 400)) : [];
      r.since = Number.isFinite(r.since) ? r.since : 0;
      delete r.id;
      return [r];
    }).slice(-MAX_TOOL_ROWS);
    return out;
  }
  if (typeof out.text !== "string") out.text = "";
  out.text = sanitizeSubText(out.text);
  if (typeof out.from === "string") out.from = sanitizeSubText(out.from, 120);
  if (typeof out.tone === "string") out.tone = sanitizeSubText(out.tone, 40);
  return out;
}
function pruneReceipts(sub) {
  if (!sub.receipts?.size) return;
  const cutoff = Date.now() - RECEIPT_TTL_MS;
  for (const [id, entry] of sub.receipts) {
    if (!entry || entry.at < cutoff) sub.receipts.delete(id);
  }
  while (sub.receipts.size > MAX_RECEIPTS) {
    const oldest = sub.receipts.keys().next().value;
    if (oldest === undefined) break;
    sub.receipts.delete(oldest);
  }
}
function rememberReceipt(sub, id, reply) {
  if (!sub.receipts) sub.receipts = new Map();
  sub.receipts.delete(id);
  sub.receipts.set(id, { reply: { ...reply }, at: Date.now() });
  pruneReceipts(sub);
}
function receiptFor(sub, id) {
  pruneReceipts(sub);
  const entry = sub.receipts.get(id);
  if (!entry) return undefined;
  entry.at = Date.now();
  return { ...entry.reply };
}
function sanitizePrompt(prompt) {
  if (!prompt || typeof prompt !== "object" || Array.isArray(prompt)) return null;
  const out = { ...prompt };
  if (typeof out.title === "string") out.title = sanitizeSubText(out.title, 1000);
  if (typeof out.detail === "string") out.detail = sanitizeSubText(out.detail, 4000);
  if (typeof out.placeholder === "string") out.placeholder = sanitizeSubText(out.placeholder, 500);
  if (Array.isArray(out.options)) {
    out.options = out.options.map((option) => {
      if (!option || typeof option !== "object") return option;
      const clean = { ...option };
      if (typeof clean.label === "string") clean.label = sanitizeSubText(clean.label, 400);
      if (typeof clean.detail === "string") clean.detail = sanitizeSubText(clean.detail, 400);
      return clean;
    });
  }
  return out;
}
export function publicSub(sub) {
  return {
    ref: sub.ref,
    id: sub.id,
    name: sanitizeSubText(sub.name, 120),
    state: sub.state,
    model: sanitizeSubText(sub.model, 120),
    modelKey: sanitizeSubText(sub.modelKey, 160),
    effort: sanitizeSubText(sub.effort, 40),
    effective: sanitizeSubText(sub.effective, 40),
    activity: sanitizeSubText(sub.activity, 500),
    createdAt: sub.createdAt,
    startedAt: sub.startedAt,
    endedAt: sub.endedAt,
    activeSince: sub.activeSince,
    contextCount: sub.contextCount,
    report: sanitizeSubText(errorText(sub.report)),
    error: sanitizeSubText(errorText(sub.error)),
    sessionId: sub.sessionId,
    sessionFile: sub.sessionFile || "",
    wrapperJob: sub.wrapperJob || "",
    prompt: sanitizePrompt(sub.prompt),
    blocks: serializeBlocks(sub.blocks),
    stream: sanitizeSubText(sub.stream || "", 60000),
    ...(sub.promoted ? { promoted: true } : {}),
  };
}
function hydrate(saved) {
  return {
    ...saved,
    effort: saved.effort || "",
    effective: saved.effective || "",
    activity: sanitizeSubText(saved.activity || "", 500),
    contextCount: Number(saved.contextCount) || 0,
    report: sanitizeSubText(errorText(saved.report)),
    error: sanitizeSubText(errorText(saved.error)),
    prompt: sanitizePrompt(saved.prompt),
    blocks: Array.isArray(saved.blocks)
      ? saved.blocks.map(normalizeHydratedBlock).filter(Boolean).slice(-MAX_BLOCKS)
      : [],
    stream: "",
    promoted: saved.promoted === true,
    pid: 0,
    child: null,
    bridgeDir: "",
    turn: null,
    starting: false,
    finalized: false,
    runToken: 0,
    finishedRuns: [],
    outgoing: [],
    stopRequested: false,
    externAborted: false,
    receipts: new Map(),
    pendingAcks: new Map(),
    pendingReports: [],
    disposing: null,
    ensuring: null,
    cancelStart: null,
    toolArgs: new Map(),
    groupIndex: -1,
    lastSayIndex: -1,
    lastAssistantText: "",
    flushing: false,
  };
}
function rememberRunResult(sub, token, result) {
  if (!token) return;
  const list = Array.isArray(sub.finishedRuns) ? sub.finishedRuns : (sub.finishedRuns = []);
  const index = list.findIndex((entry) => entry.token === token);
  if (index >= 0) list.splice(index, 1);
  list.push({ token, ...result });
  if (list.length > 4) list.splice(0, list.length - 4);
}
function resultForToken(sub, token) {
  const found = (sub.finishedRuns || []).find((entry) => entry.token === token);
  if (found) {
    return found.status === "failed"
      ? { status: "failed", error: found.error || found.text || "" }
      : { status: found.status || "cancelled", text: found.text || "" };
  }
  if (sub.state === "failed") return { status: "failed", error: sub.error || "" };
  if (sub.state === "completed") return { status: "completed", text: sub.report || "" };
  return { status: "cancelled", text: "" };
}
function finalizedResult(sub) {
  if (sub.state === "failed") return { status: "failed", error: sub.error || sub.report || "" };
  if (sub.state === "completed") return { status: "completed", text: sub.report || "" };
  return { status: "cancelled", text: sub.report || "" };
}

const WIDGET_NAME_W = 13;
const WIDGET_ACTIVITY_W = 26;
const WIDGET_MODEL_W = 24;

function widgetActivity(sub, en, now) {
  if (sub.state === "running") {
    return `${sub.activity || (en ? "Working…" : "正在执行…")} · ${formatDuration(now - (sub.activeSince || sub.startedAt))}`;
  }
  if (sub.state === "waiting") {
    return `${en ? "Needs approval" : "等待批准"} · ${firstLine(sub.prompt?.title || sub.activity)}`;
  }
  const label =
    sub.state === "completed"
      ? en ? "Completed" : "已完成"
      : sub.state === "failed"
        ? en ? "Failed" : "已失败"
        : en ? "Cancelled" : "已取消";
  return `${label} · ${formatDuration((sub.endedAt || now) - sub.startedAt)}`;
}

export function buildWidgetLines(subs, en, now = Date.now()) {
  if (!subs.length) return [];
  const title = en ? `Subsessions ${subs.length}` : `子会话 ${subs.length}`;
  const lines = [` ${C.accent}▎${C.reset} ${C.bright}${title}${C.reset} ${C.dim}· Alt+J${C.reset}`];
  for (const sub of subs.slice(0, MAX_ROWS_SHOWN)) {
    const active = sub.state === "running" || sub.state === "waiting";
    const name = padWidth(sub.name || sub.id || "", WIDGET_NAME_W);
    const activity = padWidth(widgetActivity(sub, en, now), WIDGET_ACTIVITY_W);
    const model = padWidth(`${shortModel(sub.model)} · ${effortText(sub)}`, WIDGET_MODEL_W);
    const activityColor = sub.state === "waiting" ? C.amber : sub.state === "failed" ? C.red : C.muted;
    lines.push(
      ` ${stateColor(sub.state)}${glyph(sub.state)}${C.reset} ${active ? C.bright : C.muted}${name}${C.reset}  ` +
        `${activityColor}${activity}${C.reset}  ${C.dim}${model}${C.reset}  ${C.accent}#s${sub.ref} ▸${C.reset}`,
    );
  }
  if (subs.length > MAX_ROWS_SHOWN) lines.push(`${C.dim}  … +${subs.length - MAX_ROWS_SHOWN}${C.reset}`);
  return lines;
}

// --- supervisor --------------------------------------------------------------

export function installSubsessions(pi, channel, options = {}) {
  const en = process.env.OMP_TABS_LANG !== "zh";
  const exe = options.exe || process.env.OMP_TABS_OMP || process.execPath;
  const bridgePath = options.bridgePath || fileURLToPath(new URL("./omp-tabs-child.ts", import.meta.url));
  const createChild = options.createChild || ((config) => new RpcChild(config));
  const rpcArgs = options.rpcArgs;
  if (!channel || !pi?.registerTool || !pi?.typebox?.Type) {
    return { poll() {}, resolveName: () => undefined, busy: () => false, waiting: () => false };
  }
  scavengeStaleBridges();
  const ircSink = options.irc ?? null;
  const onMessage = typeof options.onMessage === "function" ? options.onMessage : undefined;

  const S = {
    ctx: null,
    sessionId: "",
    sessionDir: "",
    subs: [],
    saved: new Map(),
    nextRef: 1,
    gen: 0,
    owner: "",
    dirty: false,
    lastPublished: "",
    notice: null,
    widgetText: "",
    widgetShown: false,
    widgetAt: 0,
    turnSeq: 0,
    stateDirty: false,
    crossInstance: false,
  };
  const wrapperJobs = new Map();
  const pendingBySession = new Map();
  const dockRestore = [];
  function pruneWrapperJobs() {
    while (wrapperJobs.size > MAX_WRAPPER_JOBS) {
      const oldest = wrapperJobs.keys().next().value;
      if (oldest === undefined) break;
      wrapperJobs.delete(oldest);
    }
  }
  let dockDecorated = false;
  let hidTask = false;
  let hidTaskSession = "";

  // OMP lists every async job above the composer. Subsession job lines would
  // duplicate the widget there, so hide those rows when every entry is ours.
  async function decorateDock() {
    if (dockDecorated) return;
    dockDecorated = true;
    try {
      const [{ wrapPainter }, { stripEscapes }] = await Promise.all([
        import("./omp-tabs-look.ts"),
        import("@oh-my-pi/pi-tui/text/ansi"),
      ]);
      const ours = (line) => {
        const text = String(line ?? "").trim();
        return text.includes("Subsession · ") || /^[├└]?\s*[─-]?\s*\+\d+ more$/.test(text);
      };
      const offJobs = await wrapPainter("col", "omp.hud.jobs", (next, node, cx) => {
        const block = next(node, cx);
        const lines = (block?.rows ?? []).map((row) => stripEscapes(row).trim()).filter(Boolean);
        if (!lines.length || !lines.every(ours)) return block;
        return { ...block, rows: [], hits: [] };
      });
      if (offJobs) dockRestore.push(offJobs);
    } catch {
      /* other OMP versions or a test host without the painter registry */
    }
  }

  function sendParentMessage(sub, text) {
    const content = `Message from subsession "${sub.name}" (${sub.id}) — another session, not the user:\n${text}`;
    pi.sendMessage(
      {
        customType: MESSAGE_TYPE,
        content,
        display: true,
        attribution: "agent",
        details: { subId: sub.id, name: sub.name, ref: sub.ref, text },
      },
      { deliverAs: "aside", triggerTurn: true },
    );
    try {
      onMessage?.(text);
    } catch {
      /* status signalling must never affect message delivery */
    }
  }

  const mainLabel = () => (en ? "main" : "主会话");
  const parentStatusFile = () =>
    S.sessionDir ? join(S.sessionDir, STATE_DIR, `parent-idle-${process.pid}`) : "";
  const reportSyncFile = () =>
    S.sessionDir ? join(S.sessionDir, STATE_DIR, `irc-send-sync-${process.pid}`) : "";

  // pid -> readable session/subsession name for IRC cards, child frame logging
  // and routing updates. Only live state is consulted; stale pids fall through.
  function resolveName(id) {
    const raw = String(id ?? "")
      .trim()
      .replace(/^agent:\/\//i, "")
      .split(/[?#]/, 1)[0];
    if (!raw) return undefined;
    const head = raw.split("/", 1)[0];
    const low = head.toLowerCase();
    if (low === "parent" || low === "main" || head === "主会话") return mainLabel();
    if (/^\d+$/.test(head)) {
      const pid = Number(head);
      if (pid === process.pid) return mainLabel();
      const sub = S.subs.find((candidate) => Number(candidate.pid || 0) === pid);
      if (sub) return sub.name;
    }
    return undefined;
  }

  function resolveSub(id) {
    const raw = String(id ?? "")
      .trim()
      .replace(/^agent:\/\//i, "")
      .split(/[?#]/, 1)[0];
    if (!raw) return undefined;
    const head = raw.split("/", 1)[0];
    const low = head.toLowerCase();
    let sub;
    if (/^\d+$/.test(head)) {
      const pid = Number(head);
      sub = S.subs.find((candidate) => Number(candidate.pid || 0) === pid);
    }
    if (!sub) {
      sub = S.subs.find(
        (candidate) =>
          candidate.id === head ||
          candidate.sessionId === head ||
          (candidate.name && candidate.name.toLowerCase() === low),
      );
    }
    if (!sub) return undefined;
    return {
      id: sub.id,
      name: sub.name,
      pid: Number(sub.pid || 0),
      sessionId: sub.sessionId || "",
    };
  }

  function resolveSubAddress(sub, id) {
    const raw = String(id ?? "")
      .trim()
      .replace(/^agent:\/\//i, "")
      .split(/[?#]/, 1)[0];
    if (!raw) return undefined;
    const head = raw.split("/", 1)[0];
    const low = head.toLowerCase();
    if (low === "parent" || low === "main" || head === "主会话") return mainLabel();
    if (/^\d+$/.test(head)) {
      const pid = Number(head);
      if (pid === process.pid) return mainLabel();
      if (pid === Number(sub.pid || 0)) return sub.name;
      const sibling = S.subs.find((candidate) => candidate !== sub && Number(candidate.pid || 0) === pid);
      if (sibling) return sibling.name;
    }
    if (head === sub.id || head === sub.sessionId) return sub.name;
    for (const sibling of S.subs) {
      if (sibling === sub) continue;
      if (head === sibling.id || head === sibling.sessionId || (sibling.name && low === String(sibling.name).toLowerCase())) {
        return sibling.name;
      }
    }
    return undefined;
  }

  function meshRoutesFor(sub) {
    const parent = {
      pid: process.pid,
      sessionId: S.sessionId,
      name: mainLabel(),
    };
    const siblings = S.subs
      .filter((candidate) => candidate !== sub && candidate.name)
      .map((candidate) => ({
        subId: candidate.id,
        name: candidate.name,
        pid: Number(candidate.pid || 0),
        sessionId: candidate.sessionId,
      }));
    return {
      version: 1,
      updatedAt: Date.now(),
      crossInstance: S.crossInstance,
      autoReport: !sub.promoted,
      parent,
      self: { subId: sub.id, name: sub.name, sessionId: sub.sessionId },
      siblings,
      ...(S.sessionDir
        ? { reportSync: reportSyncFile(), parentStatus: parentStatusFile() }
        : {}),
    };
  }

  function writeRoutesFor(sub) {
    if (!sub?.bridgeDir) return;
    writeRoutes(sub.bridgeDir, meshRoutesFor(sub));
  }

  function updateRoutes() {
    for (const sub of S.subs) writeRoutesFor(sub);
  }

  // A rejected prompt or dead RPC process may never reach child agent_end.
  // Only take over an unclaimed marker, never repeat a native delivery.
  function finishReport(sub, text) {
    if (!S.crossInstance || sub.externAborted) return;
    if (sub.turn) {
      const marker = consumePendingReport(sub.bridgeDir, sub.turn.id);
      if (!marker) {
        processOutbox(sub);
        return;
      }
    }
    try {
      sendParentMessage(sub, text);
    } catch (error) {
      S.notice = { text: errorText(error), at: Date.now() };
      if (S.subs.includes(sub)) {
        if (!Array.isArray(sub.pendingReports)) sub.pendingReports = [];
        sub.pendingReports.push({ text, at: Date.now() });
        if (sub.pendingReports.length > MAX_PENDING_REPORTS) {
          sub.pendingReports.splice(0, sub.pendingReports.length - MAX_PENDING_REPORTS);
        }
        sync(sub, { persist: true });
      }
    }
  }
  function deliverPendingReports(sub) {
    if (!S.subs.includes(sub) || !Array.isArray(sub.pendingReports) || !sub.pendingReports.length) return;
    while (sub.pendingReports.length) {
      const item = sub.pendingReports[0];
      try {
        sendParentMessage(sub, item.text);
      } catch (error) {
        S.notice = { text: errorText(error), at: Date.now() };
        break;
      }
      sub.pendingReports.shift();
    }
  }

  let parentStatus = "";
  function publishParentStatus(force = false) {
    if (!S.crossInstance || !S.subs.length) return;
    const file = parentStatusFile();
    if (!file) return;
    let idle = true;
    try {
      idle = Boolean(S.ctx?.isIdle?.()) && !S.ctx?.hasPendingMessages?.();
    } catch {
      idle = true;
    }
    const text = idle ? "1" : "0";
    if (!force && text === parentStatus) return;
    try {
      const dir = join(S.sessionDir, STATE_DIR);
      mkdirSync(dir, { recursive: true, mode: 0o700 });
      writeFileSync(file, text, { mode: 0o600 });
      parentStatus = text;
    } catch {}
  }

  function requestOpenTab(id) {
    if (!channel || !id) return;
    try {
      writeJsonAtomic(channel + ".open", { id, at: Date.now() });
    } catch {}
  }

  async function projectSessionList() {
    if (typeof options.listSessions === "function") return await options.listSessions();
    try {
      const sm = S.ctx?.sessionManager;
      const picker = await pi.pi?.SessionManager?.listForPicker?.(sm.getCwd(), sm.getSessionDir(), undefined, "directory");
      return picker ? await picker.complete : [];
    } catch {
      return [];
    }
  }

  async function promoteSub(sub, placement = "root") {
    if (!sub) throw new Error(en ? "Subsession not found." : "找不到子会话。");
    if (!S.ctx || !S.sessionDir) throw new Error(en ? "No active parent session." : "当前没有可用的主会话。");
    const generation = S.gen;
    const choice = String(placement ?? "").trim();
    const lower = choice.toLowerCase();
    const sessions = choice && lower !== "root" ? await projectSessionList() : [];
    // Recheck identity and liveness after the async picker lookup.
    if (generation !== S.gen || !S.subs.includes(sub)) {
      throw new Error(en ? "Subsession changed." : "子会话已切换。");
    }
    if (sub.state === "running" || sub.state === "waiting" || sub.turn || sub.starting) {
      throw new Error(
        en
          ? `Subsession "${sub.name}" is running a turn. Wait for it to finish or stop it first, then promote.`
          : `子会话「${sub.name}」正在执行本轮，请等待本轮结束或先停止再提升。`,
      );
    }
    if (sub.prompt) {
      throw new Error(
        en
          ? `Subsession "${sub.name}" is waiting for an answer. Finish it before promoting.`
          : `子会话「${sub.name}」正在等待处理请求，请先处理后再提升。`,
      );
    }
    let parentId = null;
    if (!choice || lower === "root") {
      parentId = null;
    } else {
      const rows = buildHistory(sessions, S.sessionDir);
      if (lower === "up") {
        const current = rows.find((row) => row.id === sub.sessionId);
        const parentRow = rows.find((row) => row.id === (current ? current.parentId : S.sessionId));
        parentId = parentRow?.parentId ?? null;
      } else {
        const target = findSessionTarget(rows, choice);
        if (!target) {
          throw new Error(en ? `Unknown or ambiguous session "${choice}".` : `找不到会话或名称不唯一：「${choice}」。`);
        }
        if (target.id === sub.sessionId) {
          throw new Error(en ? "Cannot promote a subsession under itself." : "不能把子会话提升到自己下面。");
        }
        if (descendantsOf(rows, sub.sessionId).has(target.id)) {
          throw new Error(en ? "Cannot move a subsession under its own descendant." : "不能移动到自己的后代会话下面。");
        }
        parentId = target.id;
      }
    }
    if (!markPromoted(S.sessionDir, sub.sessionId, parentId)) {
      throw new Error(en ? "Could not write tree.json." : "无法写入 tree.json。");
    }
    // Keep a promoted tombstone in the parent's state file so history still
    // knows this id was a subsession, while loadSession never reattaches it.
    S.saved.set(sub.id, { ...publicSub(sub), promoted: true });
    S.subs = S.subs.filter((candidate) => candidate !== sub);
    if (sub.wrapperJob) {
      wrapperJobs.delete(String(sub.wrapperJob));
      for (const [jobId, saved] of [...wrapperJobs.entries()]) {
        if (saved === sub || saved?.name === sub.name && saved?.ref === sub.ref) wrapperJobs.delete(jobId);
      }
    }
    await disposeChild(sub);
    if (generation !== S.gen) return sub;
    updateRoutes();
    writeState();
    refreshWidget(true);
    publish(true);
    selectSubsessionTools();
    requestOpenTab(sub.sessionId);
    return sub;
  }

  async function runPromoteCommand(tokens, ctx) {
    const list = S.subs.filter((sub) => !sub.promoted);
    if (!list.length) throw new Error(en ? "No managed subsessions to promote." : "当前没有可提升的托管子会话。");
    const token = String(tokens[0] ?? "").trim();
    const low = token.toLowerCase();
    let sub;
    let rest = tokens.slice(1);
    if (token) {
      sub = list.find(
        (candidate) =>
          candidate.id.toLowerCase() === low ||
          candidate.sessionId.toLowerCase() === low ||
          candidate.name.toLowerCase() === low,
      );
    }
    if (!sub) {
      if (list.length === 1) {
        sub = list[0];
        rest = tokens;
      } else {
        const ids = list.map((candidate) => `${candidate.id} (${candidate.name})`).join(", ");
        throw new Error(
          en
            ? `Specify a subsession to promote: ${ids}. Usage: /session promote [subId] [root|up|<target>]`
            : `请指明要提升的子会话：${ids}。用法：/session promote [子会话] [root|up|<目标>]`,
        );
      }
    }
    const placement = rest.join(" ").trim() || "root";
    return await promoteSub(sub, placement);
  }

  async function runSessionCommand(op, tokens, ctx) {
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    const notify = (text, kind = "info") => {
      try {
        (ctx?.ui?.notify ?? S.ctx?.ui?.notify)?.(text, kind);
      } catch {}
    };
    try {
      if (op === "move") {
        const sm = ctx?.sessionManager ?? S.ctx?.sessionManager;
        const current = sm?.getSessionId?.() || S.sessionId;
        const dir = sm?.getSessionDir?.() || S.sessionDir;
        if (!dir || !current) throw new Error(en ? "No active session." : "当前没有活动会话。");
        const generation = S.gen;
        const sessions = await projectSessionList();
        let destination = tokens.join(" ");
        if (generation !== S.gen) return;
        if (!destination && ctx?.ui?.select) {
          const rows = buildHistory(sessions, dir);
          const blocked = descendantsOf(rows, current);
          const choices = new Map([[en ? "Top level" : "顶层", "root"]]);
          if (rows.some((row) => row.id === current && row.parentId)) {
            choices.set(en ? "Move up one level" : "上提一级", "up");
          }
          for (const row of rows) {
            if (row.id === current || blocked.has(row.id)) continue;
            choices.set((choices.size + 1) + ". " + (plain(row.title, 80) || row.id), row.id);
          }
          const picked = await ctx.ui.select(en ? "Move session" : "移动会话", [...choices.keys()]);
          destination = choices.get(picked);
          if (!destination || generation !== S.gen) return;
        }
        const result = moveSession(dir, sessions, current, destination);
        if (!result.ok) throw new Error(result.error);
        notify(en ? "Session moved." : "已调整会话层级。");
        return;
      }
      if (op === "promote") {
        const promoted = await runPromoteCommand(tokens, ctx);
        notify(
          en ? `Promoted "${promoted.name}" to a new top-level tab.` : `已提升子会话「${promoted.name}」到独立标签。`,
        );
        return;
      }
      throw new Error(
        en
          ? "Usage: /session move root|up|<target>  ·  /session promote [subId] [root|up|<target>]"
          : "用法：/session move root|up|<目标>  ·  /session promote [子会话] [root|up|<目标>]",
      );
    } catch (error) {
      notify(error instanceof Error ? error.message : String(error), "error");
    }
  }

  function registerSessionCommand() {
    // OMP 19.8.14 reserves the built-in /session command (info/delete/pin),
    // so extension commands named "session" are skipped. Intercept only the
    // move/promote subcommands through the input hook and let the built-in
    // handle everything else.
    if (typeof pi.on === "function") {
      pi.on("input", async (ev, ctx) => {
        if (ctx?.mode && ctx.mode !== "tui") return;
        if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
        const text = String(ev?.text ?? "").trim();
        const match = /^\/session\s+(move|promote)(?:\s+([\s\S]*))?$/i.exec(text);
        if (!match) return;
        const tokens = String(match[2] ?? "").trim().split(/\s+/).filter(Boolean);
        await runSessionCommand(match[1].toLowerCase(), tokens, ctx);
        return { handled: true };
      });
    }
    if (typeof pi.registerCommand !== "function") return;
    pi.registerCommand("session", {
      description: en ? "Move or promote sessions in the sidebar tree" : "调整会话树层级或提升子会话",
      handler: async (args, ctx) => {
        if (ctx?.mode && ctx.mode !== "tui") return;
        const tokens = String(args ?? "").trim().split(/\s+/).filter(Boolean);
        const op = (tokens.shift() ?? "").toLowerCase();
        await runSessionCommand(op, tokens, ctx);
      },
    });
  }
  function registerRenderers() {
    if (typeof pi.registerMessageRenderer !== "function") return;
    try {
      pi.registerMessageRenderer(MESSAGE_TYPE, (message) => {
        const details = message?.details ?? {};
        const text = String(details.text ?? contentText(message?.content) ?? "");
        const lines = [`${C.accent}◇ ${plain(details.name || "subsession", 40)} → ${en ? "main" : "主会话"}${C.reset}  ${C.dim}${en ? "from subsession" : "来自子会话"}${C.reset}`];
        for (const line of text.replace(/\r\n?/g, "\n").split("\n").slice(0, 24)) lines.push("  " + line.replace(/[\p{Cc}\p{Cf}]/gu, " "));
        return lines;
      });
      pi.registerMessageRenderer("async-result", (message) => {
        const jobs = message?.details?.jobs;
        if (!Array.isArray(jobs) || !jobs.length) return undefined;
        const subs = [];
        for (const job of jobs) {
          const sub = wrapperJobs.get(String(job?.jobId));
          if (!sub) return undefined;
          subs.push({ job, sub });
        }
        const lines = [];
        for (const { job, sub } of subs) {
          const state = sub.state === "failed" ? "failed" : sub.state === "cancelled" ? "cancelled" : "completed";
          const elapsed = formatDuration((sub.endedAt || Date.now()) - sub.startedAt);
          const color = state === "failed" ? C.red : state === "cancelled" ? C.dim : C.green;
          lines.push(
            `${color}● ${C.bright}${plain(sub.name, 40)}${C.reset}  ${C.muted}${stateLabel(state, en)} · ${elapsed}${C.reset}  ${C.accent}#s${sub.ref} ▸${C.reset}`,
          );
          const report = sub.report || errorText(job.error);
          for (const line of report.replace(/\r\n?/g, "\n").split("\n").slice(0, 40)) lines.push("  " + line.replace(/[\p{Cc}\p{Cf}]/gu, " "));
        }
        return lines;
      });
    } catch {
      /* renderer registration is optional on older OMP builds */
    }
  }

  function publish(force = false) {
    if (!channel) return;
    const body = JSON.stringify({
      v: 1,
      session: S.sessionId,
      owner: S.owner,
      updated: Date.now(),
      subs: S.subs.map(publicSub),
      notice: S.notice,
    });
    if (!force && body === S.lastPublished) {
      S.dirty = false;
      return;
    }
    try {
      writeFileSync(channel + ".subs.tmp", body);
      renameSync(channel + ".subs.tmp", channel + ".subs");
      S.dirty = false;
      S.lastPublished = body;
    } catch {
      // A reader or filter can briefly hold the file on Windows. Keep the
      // snapshot dirty so the next poll retries instead of losing an update.
      S.dirty = true;
    }
  }
  function stateFileFor(dir, id) {
    return join(dir, STATE_DIR, id + ".json");
  }
  function readState(dir, id) {
    try {
      const data = JSON.parse(readFileSync(stateFileFor(dir, id), "utf8"));
      return { nextRef: Number(data?.nextRef) || 1, subs: Array.isArray(data?.subs) ? data.subs : [] };
    } catch {
      return { nextRef: 1, subs: [] };
    }
  }
  function writeState() {
    if (!S.sessionDir || !S.sessionId) return;
    const dir = join(S.sessionDir, STATE_DIR);
    const file = stateFileFor(S.sessionDir, S.sessionId);
    try {
      mkdirSync(dir, { recursive: true, mode: 0o700 });
      const data = JSON.stringify({ v: 1, parent: S.sessionId, nextRef: S.nextRef, subs: [...S.saved.values()] });
      writeFileSync(file + ".tmp", data, { mode: 0o600 });
      renameSync(file + ".tmp", file);
      return true;
    } catch {
      // History persistence is best-effort; return false so it is retried.
      return false;
    }
  }
  function sync(sub, { persist = false, immediate = false } = {}) {
    if (S.subs.includes(sub)) S.saved.set(sub.id, publicSub(sub));
    if (persist) S.stateDirty = true;
    if (immediate) {
      if (S.stateDirty) {
        S.stateDirty = false;
        if (!writeState()) S.stateDirty = true;
      }
      refreshWidget(true);
      publish(true);
    } else {
      S.dirty = true;
    }
  }
  function flushState(now) {
    if (S.stateDirty) {
      S.stateDirty = false;
      if (!writeState()) S.stateDirty = true;
    }
    if (S.dirty || now - S.widgetAt > 900) refreshWidget(false);
    if (S.dirty) publish(false);
  }
  function refreshWidget(force = false) {
    const ui = S.ctx?.ui;
    if (!ui?.setWidget) return;
    if (!S.subs.length) {
      if (S.widgetShown || force) {
        try {
          ui.setWidget(WIDGET_KEY, undefined);
        } catch {}
        S.widgetShown = false;
        S.widgetText = "";
      }
      return;
    }
    const lines = buildWidgetLines(S.subs, en);
    const text = lines.join("\n");
    if (!force && text === S.widgetText && Date.now() - S.widgetAt < 900) return;
    S.widgetText = text;
    S.widgetAt = Date.now();
    try {
      ui.setWidget(WIDGET_KEY, lines, { placement: "aboveEditor" });
      S.widgetShown = true;
    } catch {
      /* host without widgets */
    }
  }

  function appendAnchor(sub) {
    try {
      pi.appendEntry?.(ANCHOR_TYPE, {
        parentSessionId: S.sessionId,
        id: sub.id,
        ref: sub.ref,
        name: sub.name,
        sessionId: sub.sessionId,
        modelKey: sub.modelKey,
        model: sub.model,
        effort: sub.effort,
        effective: sub.effective,
        createdAt: sub.createdAt,
      });
    } catch {
      /* the live session still owns the worker */
    }
  }
  function anchors(ctx) {
    let branch = [];
    try {
      branch = ctx?.sessionManager?.getBranch?.() ?? [];
    } catch {
      return [];
    }
    const out = [];
    const seen = new Map();
    // /clear keeps the session id and appends a reset_boundary. Anchors before
    // the latest boundary belong to the cleared conversation and are ignored.
    let start = 0;
    for (let i = 0; i < branch.length; i++) if (branch[i]?.type === "reset_boundary") start = i + 1;
    for (const entry of branch.slice(start)) {
      if (entry?.type !== "custom" || entry?.customType !== ANCHOR_TYPE) continue;
      const data = entry.data ?? {};
      if (typeof data.id !== "string" || !data.id) continue;
      if (seen.has(data.id)) out[seen.get(data.id)] = { ...out[seen.get(data.id)], ...data };
      else {
        seen.set(data.id, out.length);
        out.push({ ...data });
      }
    }
    return out;
  }

  function markInterrupted(sub, reason, finalState = "failed") {
    if (sub.state !== "running" && sub.state !== "waiting") return;
    const text = reason || (en ? "The parent session ended before this run finished." : "父会话已结束，本轮子会话被中断。");
    sub.state = finalState;
    sub.endedAt = Date.now();
    sub.activeSince = 0;
    sub.prompt = null;
    sub.stream = "";
    sub.activity = finalState === "cancelled" ? (en ? "Cancelled" : "已取消") : en ? "Interrupted" : "已中断";
    sub.error = finalState === "failed" ? text : "";
    sub.report = text;
    for (const block of sub.blocks) {
      if (block.k !== "group") continue;
      for (const row of block.rows) if (row.state === "running" || row.state === "waiting") row.state = "quiet";
    }
    pushBlock(sub, { k: "note", tone: finalState === "failed" ? "error" : "muted", text });
    if (finalState === "cancelled") pushBlock(sub, { k: "say", text, report: true });
    if (S.subs.includes(sub)) S.saved.set(sub.id, publicSub(sub));
  }

  function waitForPending(pending) {
    if (!pending.length) return Promise.resolve();
    return new Promise((resolve) => {
      let settled = false;
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        resolve();
      }, TEARDOWN_WAIT_MS);
      Promise.allSettled(pending).then(() => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        resolve();
      });
    });
  }

  function disposeChild(sub) {
    if (sub.disposing) return sub.disposing;
    if (sub.stopWatchdog) { clearTimeout(sub.stopWatchdog); sub.stopWatchdog = 0; }
    const { child, bridgeDir } = sub;
    const generation = S.gen;
    sub.child = null;
    sub.bridgeDir = "";
    sub.pid = 0;
    if (sub.cancelStart) {
      const cancel = sub.cancelStart;
      sub.cancelStart = null;
      try { cancel(); } catch {}
    }
    sub.pendingAcks?.clear?.();
    sub.toolArgs?.clear?.();
    const task = (async () => {
      if (bridgeDir) {
        try {
          writeRoutes(bridgeDir, { ...meshRoutesFor(sub), autoReport: false });
        } catch {}
        clearPendingReport(bridgeDir);
      }
      if (child) {
        try { child.send({ type: "abort" }); } catch {}
        await child.dispose().catch(() => {});
      }
      if (bridgeDir) {
        try { rmSync(bridgeDir, { recursive: true, force: true }); } catch {}
      }
      // A late continuation from a retired session must never rewrite the
      // routes of the replacement session's subsessions.
      if (generation === S.gen && S.subs.length) updateRoutes();
    })();
    const tracked = task.finally(() => {
      if (sub.disposing === tracked) sub.disposing = null;
      if (sub.sessionId && pendingBySession.get(sub.sessionId) === tracked) {
        pendingBySession.delete(sub.sessionId);
      }
    });
    sub.disposing = tracked;
    if (sub.sessionId) {
      const prior = pendingBySession.get(sub.sessionId);
      if (prior && prior !== tracked) {
        const combined = Promise.allSettled([prior, tracked]).then(() => undefined);
        pendingBySession.set(sub.sessionId, combined);
        combined.finally(() => {
          if (pendingBySession.get(sub.sessionId) === combined) pendingBySession.delete(sub.sessionId);
        });
      } else {
        pendingBySession.set(sub.sessionId, tracked);
      }
    }
    return tracked;
  }

  function leaveSession(reason) {
    if (!S.ctx && !S.subs.length) return Promise.resolve();
    const oldCtx = S.ctx;
    const oldSubs = S.subs;
    // Persist interrupted state under the old parent before dropping its context.
    for (const sub of oldSubs) {
      markInterrupted(sub, reason, "cancelled");
      S.saved.set(sub.id, publicSub(sub));
    }
    if (oldCtx && S.saved.size) writeState();
    S.gen++;
    const pending = [];
    for (const sub of oldSubs) {
      sub.stopRequested = true;
      sub.externAborted = true;
      pending.push(disposeChild(sub));
      if (sub.ensuring) pending.push(sub.ensuring.catch(() => {}));
    }
    try {
      oldCtx?.ui?.setWidget?.(WIDGET_KEY, undefined);
    } catch {}
    if (S.sessionDir && S.crossInstance) {
      for (const file of [parentStatusFile(), reportSyncFile()]) {
        try { unlinkSync(file); } catch {}
      }
    }
    const oldId = S.sessionId;
    S.ctx = null;
    S.sessionId = "";
    S.sessionDir = "";
    S.subs = [];
    S.saved = new Map();
    S.dirty = false;
    S.widgetShown = false;
    S.widgetText = "";
    S.stateDirty = false;
    // Clear the launcher's per-tab snapshot until the next session loads.
    if (channel && oldId) {
      S.lastPublished = "";
      const body = JSON.stringify({ v: 1, session: oldId, updated: Date.now(), subs: [], notice: null });
      S.lastPublished = body;
      try {
        writeFileSync(channel + ".subs.tmp", body);
        renameSync(channel + ".subs.tmp", channel + ".subs");
      } catch {}
    }
    return waitForPending(pending);
  }

  function loadSession(ctx, force = false) {
    const id = ctx?.sessionManager?.getSessionId?.();
    if (!id) return;
    if (!force && S.ctx && S.sessionId === id) {
      S.ctx = ctx;
      return;
    }
    const dir = ctx?.sessionManager?.getSessionDir?.() || "";
    // OMP populates AgentRegistry after extension registration.
    S.crossInstance = typeof options.crossInstance === "boolean"
      ? options.crossInstance : detectCrossInstance(pi, options.env ?? process.env);
    const saved = readState(dir, id);
    S.ctx = ctx;
    S.sessionId = id;
    S.owner = randomUUID();
    wrapperJobs.clear();
    S.sessionDir = dir;
    S.gen++;
    S.saved = new Map();
    S.nextRef = Math.max(1, saved.nextRef);
    const tree = readTree(dir);
    const promotedID = (sessionId) => Boolean(sessionId && tree.overrides[sessionId]?.promoted === true);
    for (const pub of saved.subs) {
      if (!pub?.id) continue;
      if (Array.isArray(pub.blocks) && pub.blocks.length > MAX_BLOCKS) S.stateDirty = true;
      const marked = pub.promoted === true || promotedID(pub.sessionId);
      const entry = marked ? { ...pub, promoted: true } : pub;
      S.saved.set(pub.id, entry);
      if (Number(pub.ref) >= S.nextRef) S.nextRef = Number(pub.ref) + 1;
    }
    const active = [];
    const anchorIds = new Set();
    let legacyOwners;
    for (const anchor of anchors(ctx)) {
      try {
        // A fork may copy the custom entries of its source. It must never
        // acquire the source session's RPC children or reuse their handles.
        if (anchor.parentSessionId && anchor.parentSessionId !== id) continue;
        if (!anchor.parentSessionId && anchor.sessionId && !S.saved.has(anchor.id)) {
          legacyOwners ??= readSubsessionStates(dir);
          const original = legacyOwners.get(anchor.sessionId)?.parentId;
          if (original && original !== id) continue;
        }
        anchorIds.add(anchor.id);
        if (promotedID(anchor.sessionId)) continue;
        const prior = S.saved.get(anchor.id);
        if (prior?.promoted) continue;
        const merged = {
          ...anchor,
          ...(prior || {}),
          state: prior?.state || "failed",
          blocks: prior?.blocks || [],
          report: prior?.report || "",
          createdAt: prior?.createdAt || anchor.createdAt || Date.now(),
          startedAt: prior?.startedAt || anchor.createdAt || Date.now(),
          endedAt: prior?.endedAt || 0,
          prompt: prior?.prompt || null,
        };
        const sub = hydrate(merged);
        sub.model = prior?.model || anchor.model || sub.modelKey || "";
        sub.modelKey = prior?.modelKey || anchor.modelKey || "";
        sub.effort = prior?.effort ?? anchor.effort ?? "";
        sub.effective = prior?.effective ?? anchor.effective ?? "";
        sub.sessionId = prior?.sessionId || anchor.sessionId || "";
        sub.ref = Number(anchor.ref) || sub.ref;
        sub.name = anchor.name || sub.name;
        if (Number(sub.ref) >= S.nextRef) S.nextRef = Number(sub.ref) + 1;
        if (sub.state === "running" || sub.state === "waiting") {
          markInterrupted(sub, en ? "The parent session ended or was replaced before this run finished; send a message to continue." : "父会话已结束或被替换，本轮子会话已中断；发消息可继续保留的上下文。");
          sub.state = "failed";
          S.stateDirty = true;
        }
        S.saved.set(sub.id, publicSub(sub));
        if (sub.wrapperJob) wrapperJobs.set(String(sub.wrapperJob), sub);
        active.push(sub);
      } catch {
        // One corrupt persisted entry must not hide every other subsession.
        S.stateDirty = true;
      }
    }
    // Rewinds, branches and /clear can drop anchors. Keep only persisted rows
    // that still belong to a live anchor (plus promoted tombstones) so stale
    // transcripts are not rewritten on every save.
    const trimmed = new Map();
    for (const sub of active) trimmed.set(sub.id, publicSub(sub));
    for (const [id, entry] of S.saved) {
      if (entry?.promoted && anchorIds.has(id)) trimmed.set(id, entry);
    }
    if (trimmed.size !== S.saved.size || [...S.saved.keys()].some((id) => !trimmed.has(id))) {
      S.stateDirty = true;
    }
    S.saved = trimmed;
    S.subs = active;
    S.notice = null;
    parentStatus = "";
    publishParentStatus(true);
    S.widgetText = "";
    refreshWidget(true);
    publish(true);
    if (S.stateDirty) {
      S.stateDirty = false;
      if (!writeState()) S.stateDirty = true;
    }
    // The built-in task tool would compete with subsession for delegation.
    selectSubsessionTools();
    if (ctx.mode === "tui") void decorateDock();
  }

  // --- child lifecycle -------------------------------------------------------
  function childEnv(bridgeDir) {
    const env = {};
    for (const [key, value] of Object.entries(process.env)) {
      if (key.startsWith("OMP_TABS_")) continue;
      if (value !== undefined) env[key] = value;
    }
    env.OMP_TABS_CHILD_DIR = bridgeDir;
    env.PI_NO_TITLE = "1";
    return env;
  }
  function makeBridgeDir() {
    const dir = mkdtempSync(join(tmpdir(), `${BRIDGE_PREFIX}${process.pid}-`));
    mkdirSync(join(dir, "outbox"), { recursive: true });
    mkdirSync(join(dir, "ack"), { recursive: true });
    return dir;
  }
  function validateChildState(sub, state) {
    const expected = splitModelSelector(sub.modelKey);
    const actual = canonicalStateModel(state?.model);
    if (!expected || !actual) {
      throw new Error(
        en
          ? `Model unavailable: could not resolve "${sub.modelKey}".`
          : `模型不可用：无法解析 "${sub.modelKey}"。`,
      );
    }
    if (actual !== sub.modelKey) {
      throw new Error(
        en
          ? `Model "${sub.modelKey}" is unavailable or resolved to "${actual}". No other model was substituted.`
          : `模型 "${sub.modelKey}" 不可用，或被解析成了 "${actual}"；不会自动换成其他模型。`,
      );
    }
    const levels = Array.isArray(state?.thinkingLevels) ? state.thinkingLevels.map(String) : [];
    if (sub.effort) {
      const configured = state?.configuredThinkingLevel;
      if (!levels.includes(sub.effort)) {
        const available = levels.length ? levels.join(", ") : "(none)";
        throw new Error(
          en
            ? `Reasoning effort "${sub.effort}" is not supported by ${sub.modelKey}. Available: ${available}.`
            : `模型 ${sub.modelKey} 不支持推理强度 "${sub.effort}"。可用档位：${available}。`,
        );
      }
      if (configured && configured !== sub.effort) {
        throw new Error(
          en
            ? `Reasoning effort "${sub.effort}" was resolved to "${configured}".`
            : `推理强度 "${sub.effort}" 被解析成了 "${configured}"，与请求不一致。`,
        );
      }
    } else {
      sub.effort = state?.configuredThinkingLevel || state?.thinkingLevel || "auto";
    }
    sub.model = state?.model?.name || shortModel(sub.modelKey) || sub.modelKey;
    sub.effective = state?.thinkingLevel || sub.effective || "";
    sub.sessionFile = state?.sessionFile || sub.sessionFile || "";
    sub.contextCount = Number.isFinite(state?.messageCount) ? Number(state.messageCount) : sub.contextCount;
  }
  async function ensureChild(sub) {
    if (sub.child && !sub.child.exited && !sub.child.disposed) return sub.child;
    if (sub.ensuring) return sub.ensuring;
    const task = ensureChildOnce(sub);
    sub.ensuring = task;
    try {
      return await task;
    } finally {
      if (sub.ensuring === task) sub.ensuring = null;
    }
  }
  async function ensureChildOnce(sub) {
    if (sub.disposing) await sub.disposing.catch(() => {});
    if (sub.bridgeDir) await disposeChild(sub).catch(() => {});
    // Wait until any previous child for this OMP session id has finished
    // exiting. Two OMP processes writing one session JSONL corrupt it.
    for (let i = 0; i < 8; i++) {
      const pending = sub.sessionId ? pendingBySession.get(sub.sessionId) : null;
      if (!pending) break;
      await pending.catch(() => {});
      if (pendingBySession.get(sub.sessionId) === pending) break;
    }
    if (sub.stopRequested || sub.externAborted) {
      throw new Error(en ? "Subsession startup was stopped." : "子会话启动已停止。");
    }
    if (!S.ctx) throw new Error(en ? "No active parent session." : "当前没有可用的主会话。");
    sub.bridgeDir = makeBridgeDir();
    writeRoutesFor(sub);
    const args =
      rpcArgs?.(sub) ??
      [
        "--mode",
        "rpc",
        "--session-id",
        sub.sessionId,
        "--no-extensions",
        "--extension",
        bridgePath,
        "--no-title",
        "--model",
        sub.modelKey,
        ...(sub.effort ? ["--thinking", sub.effort] : []),
      ];
    let child;
    const start = Promise.withResolvers();
    start.promise.catch(() => {});
    const cancelStart = () => start.reject(new Error(en ? "Subsession startup was stopped." : "子会话启动已停止。"));
    sub.cancelStart = cancelStart;
    try {
      const env = childEnv(sub.bridgeDir);
      env.OMP_TABS_SUB_ID = sub.id || "";
      env.OMP_TABS_SUB_NAME = sub.name || "";
      env.OMP_TABS_SUB_SESSION = sub.sessionId || "";
      env.OMP_TABS_LANG = process.env.OMP_TABS_LANG || (en ? "en" : "zh");
      child = createChild({
        exe,
        args,
        cwd: S.ctx.cwd || process.cwd(),
        env,
        sub,
      });
      sub.child = child;
      sub.pid = Number(child?.pid ?? child?.p?.pid) || 0;
      child.onEvent = (frame) => handleFrame(sub, child, frame);
      child.onExit = (code, signal, message) => handleChildExit(sub, child, code, signal, message);
      updateRoutes();
      await Promise.race([child.ready, start.promise]);
      if (sub.child !== child || sub.stopRequested || sub.externAborted) {
        throw new Error(en ? "Subsession startup was stopped." : "子会话启动已停止。");
      }
      const stateResp = await Promise.race([child.request({ type: "get_state" }, 15000), start.promise]);
      if (sub.child !== child || sub.stopRequested || sub.externAborted) {
        throw new Error(en ? "Subsession startup was stopped." : "子会话启动已停止。");
      }
      const state = stateResp?.data ?? {};
      validateChildState(sub, state);
      return child;
    } catch (error) {
      if (!sub.child || sub.child === child) await disposeChild(sub).catch(() => {});
      const message = error instanceof Error ? error.message : String(error);
      const detail = plain(child?.stderr || "", 300);
      const reason = [message, detail].filter(Boolean).join(": ");
      throw new Error(
        (en ? `Could not start subsession with model "${sub.modelKey}": ` : `无法用模型 "${sub.modelKey}" 启动子会话：`) + reason,
      );
    } finally {
      if (sub.cancelStart === cancelStart) sub.cancelStart = null;
    }
  }
  function handleChildExit(sub, child, code, signal, message) {
    if (sub.child !== child) return;
    sub.child = null;
    sub.pid = 0;
    sub.toolArgs?.clear?.();
    updateRoutes();
    const reason = message || "subsession process exited";
    const turnId = sub.turn?.id || "";
    if (turnId) {
      child.resolveWait?.(turnId, { type: "prompt_result", id: turnId, status: "failed", error: reason, exited: true });
    }
    if (S.gen && S.subs.includes(sub) && sub.state === "waiting") {
      sub.prompt = null;
    }
    if (
      S.subs.includes(sub) &&
      !sub.starting &&
      !sub.finalized &&
      !sub.stopRequested &&
      !sub.externAborted &&
      (sub.state === "running" || sub.state === "waiting")
    ) {
      // The process died mid-turn or while waiting for approval. Settle now
      // so busy()/waiting() and the snapshot never stay stuck on a dead child.
      failTurnFrame(sub, reason, S.gen, sub.runToken);
    }
  }

  // --- transcript / RPC events ----------------------------------------------
  function toolRow(sub, callId) {
    for (let i = sub.blocks.length - 1; i >= 0; i--) {
      const block = sub.blocks[i];
      if (block.k !== "group") continue;
      const row = block.rows.find((candidate) => candidate.id === callId);
      if (row) return row;
    }
    return undefined;
  }
  function handleUiRequest(sub, frame) {
    const method = String(frame?.method || "");
    if (method === "cancel") {
      if (sub.prompt && sub.prompt.id === String(frame.targetId || "")) {
        sub.prompt = null;
        if (sub.state === "waiting") sub.state = sub.turn ? "running" : sub.state;
        sync(sub, { persist: true, immediate: true });
      }
      return;
    }
    if (!["select", "confirm", "input", "editor", "ask", "form"].includes(method)) return;
    const id = String(frame.id ?? "");
    let prompt;
    if (method === "select") {
      const options = (Array.isArray(frame.options) ? frame.options : [])
        .map((option, index) => ({
          label: plain(typeof option === "string" ? option : option?.label ?? "", 80),
          detail: plain(frame.optionDetails?.[index]?.description ?? "", 160),
        }))
        .filter((option) => option.label);
      prompt = {
        id,
        kind: "select",
        title: clipText(sanitizeSubText(frame.title ?? "", 400), 400),
        detail: "",
        options,
        initial: Number.isFinite(frame.initialIndex) ? Number(frame.initialIndex) : 0,
      };
    } else if (method === "confirm") {
      prompt = {
        id,
        kind: "confirm",
        title: clipText(sanitizeSubText(frame.title ?? (en ? "Confirm" : "确认"), 400), 400),
        detail: clipText(sanitizeSubText(frame.message ?? "", 800), 800),
        options: [{ label: en ? "Confirm" : "确认" }, { label: en ? "Cancel" : "取消" }],
        initial: 0,
      };
    } else if (method === "input" || method === "editor") {
      prompt = {
        id,
        kind: "input",
        title: clipText(sanitizeSubText(frame.title ?? (en ? "Input" : "输入"), 400), 400),
        detail: clipText(sanitizeSubText(frame.message ?? "", 600), 600),
        placeholder: plain(frame.placeholder ?? "", 120),
        secret: frame.secret === true,
        options: [],
        initial: 0,
      };
    } else {
      prompt = {
        id,
        kind: "unsupported",
        title: en ? "Subsession requests input" : "子会话请求输入",
        detail: en
          ? "This request needs an HTML form or rich question UI that this window cannot show. Decline it and ask the subsession to use a text message instead."
          : "这个请求需要填写表单或富文本问题，当前窗口无法显示。可以拒绝，让子会话改用文字消息提问。",
        options: [],
        initial: 0,
      };
    }
    sub.prompt = prompt;
    if (sub.state === "running") sub.state = "waiting";
    sub.activity = prompt.title ? firstLine(prompt.title) : sub.activity;
    sync(sub, { persist: true, immediate: true });
  }
  function handleFrame(sub, child, frame) {
    if (!frame || sub.child !== child || !S.subs.includes(sub)) return;
    const type = frame.type;
    if (type === "extension_ui_request") return handleUiRequest(sub, frame);
    if (type === "irc_message") {
      const msg = parseMaybe(frame.message);
      const details = msg?.details && typeof msg.details === "object" ? msg.details : {};
      const body = sanitizeSubText(details.message ?? details.body ?? contentText(msg?.content) ?? "").trim();
      if (!body) return;
      const sender = plain(details.fromLabel || details.from || "IRC", 40) || "IRC";
      if (S.crossInstance && ircSink?.record) {
        const entry = extractIrcFromMessage(msg, en, (id) => resolveSubAddress(sub, id));
        if (entry) ircSink.record({ ...entry, kind: "incoming", to: sub.name || entry.to }, { show: true });
      }
      pushBlock(sub, { k: "msg", from: sender, text: body, state: "delivered" });
      sync(sub, { persist: true });
      return;
    }
    if (type === "thinking_level_changed") {
      if (frame.thinkingLevel) sub.effective = String(frame.thinkingLevel);
      if (frame.configured) sub.effort = String(frame.configured);
      sync(sub);
      return;
    }
    if (type === "message_update") {
      const event = parseMaybe(frame.assistantMessageEvent) ?? frame;
      if (event?.type === "text_delta" && typeof event.delta === "string") {
        sub.stream = (sub.stream || "") + sanitizeSubText(event.delta);
        if (sub.stream.length > 60000) sub.stream = sub.stream.slice(-60000);
        sub.activity = firstLine(sub.stream) || (en ? "Writing…" : "正在回复…");
        sync(sub);
      } else if (event?.type === "thinking_delta") {
        if (!sub.stream) sub.activity = en ? "Thinking…" : "思考中…";
        sync(sub);
      }
      return;
    }
    if (type === "message_end") {
      const message = parseMaybe(frame.message);
      if (!message) return;
      if (message.role === "user") {
        const text = contentText(message.content);
        markQueuedDelivered(sub, text);
        sub.contextCount += 1;
        sync(sub, { persist: true });
        return;
      }
      if (message.role === "assistant") {
        const parts = Array.isArray(message.content) ? message.content : [];
        const text = sanitizeSubText(
          parts
            .filter((part) => part?.type === "text" && typeof part.text === "string")
            .map((part) => part.text)
            .join("\n"),
        ).trim();
        sub.stream = "";
        sub.groupIndex = -1;
        if (text) {
          pushBlock(sub, { k: "say", text });
          sub.lastSayIndex = sub.blocks.length - 1;
          sub.lastAssistantText = text;
          sub.activity = firstLine(text) || sub.activity;
        }
        sync(sub);
      }
      return;
    }
    if (type === "tool_execution_start") {
      const name = String(frame.toolName || "tool");
      const callId = String(frame.toolCallId || "");
      if (callId) {
        if (!sub.toolArgs) sub.toolArgs = new Map();
        sub.toolArgs.set(callId, frame.args);
      }
      if (name === "message_session" || name === "send_message") return;
      if (sub.groupIndex < 0 || !sub.blocks[sub.groupIndex] || sub.blocks[sub.groupIndex].k !== "group") {
        sub.blocks.push({ k: "group", rows: [] });
        pruneBlocks(sub);
        sub.groupIndex = sub.blocks.length - 1;
      }
      const row = {
        id: callId,
        name,
        label: toolLabel(name, frame.args, en),
        target: toolTarget(name, frame.args),
        state: "running",
        since: Date.now(),
        lines: [],
      };
      const group = sub.blocks[sub.groupIndex];
      group?.rows.push(row);
      if (group?.rows.length > MAX_TOOL_ROWS) {
        group.rows.splice(0, group.rows.length - MAX_TOOL_ROWS);
      }
      sub.activity = `${row.label}${row.target ? " " + row.target : ""}`;
      sync(sub);
      return;
    }
    if (type === "tool_execution_end") {
      const name = String(frame.toolName || "tool");
      const callId = String(frame.toolCallId || "");
      const args = parseArgs(frame.args ?? sub.toolArgs?.get(callId));
      sub.toolArgs?.delete(callId);
      if (name === "message_session" || name === "send_message") {
        if (S.crossInstance && ircSink?.record) {
          const text = String(args?.message ?? "").trim();
          if (text) {
            const requested = String(args?.target ?? args?.to ?? "parent").trim();
            const low = requested.toLowerCase();
            let to = mainLabel();
            if (low !== "parent" && low !== "main" && requested !== "主会话") {
              const direct = resolveSubAddress(sub, requested);
              if (direct) to = direct;
              else if (/^\d+$/.test(requested.replace(/^agent:\/\//i, ""))) to = resolveName(requested) ?? requested;
              else {
                const sibling = S.subs.find(
                  (candidate) =>
                    candidate !== sub &&
                    (candidate.id === requested ||
                      candidate.sessionId === requested ||
                      candidate.name.toLowerCase() === low),
                );
                to = sibling?.name ?? requested;
              }
            }
            ircSink.record(
              {
                kind: "outgoing",
                from: sub.name,
                to,
                body: text,
                ...(frame.isError ? { error: true } : {}),
                ts: Date.now(),
              },
              { show: true },
            );
            if (to === mainLabel() && S.subs.includes(sub)) {
              pushBlock(sub, { k: "out", text, state: frame.isError ? "failed" : "delivered" });
              sub.activity = en ? "Messaged the main session" : "已发消息给主会话";
              sync(sub, { persist: true });
            }
          }
        }
        return;
      }
      if (name === "write" && S.crossInstance && ircSink?.record) {
        const entry = extractIrcFromWrite(args, frame.result, frame.isError, en, Date.now(), (id) =>
          resolveSubAddress(sub, id),
        );
        if (entry) ircSink.record({ ...entry, from: sub.name || mainLabel() }, { show: true });
      }
      const row = toolRow(sub, callId);
      if (!row) return;
      row.state = frame.isError ? "fail" : "done";
      row.since = 0;
      const output = toolResultText(frame.result);
      row.lines = output
        .replace(/\r\n?/g, "\n")
        .split("\n")
        .map((line) => line.trimEnd())
        .filter((line) => line.trim())
        .slice(0, 4)
        .map((line) => clipText(plain(line, 160), 160));
      sync(sub);
      return;
    }
    if (type === "tool_execution_update") {
      return;
    }
  }

  // --- turns and reports -----------------------------------------------------
  function markReport(sub, text) {
    const trimmed = sanitizeSubText(text || "").trim();
    if (trimmed && sub.lastSayIndex >= 0) {
      const block = sub.blocks[sub.lastSayIndex];
      if (block?.k === "say" && block.text.trim() === trimmed) {
        block.report = true;
        return;
      }
    }
    pushBlock(sub, { k: "say", text: trimmed, report: true });
    sub.lastSayIndex = sub.blocks.length - 1;
  }
  function quietRunningRows(sub, state, note) {
    for (const block of sub.blocks) {
      if (block.k !== "group") continue;
      for (const row of block.rows) {
        if (row.state === "running" || row.state === "waiting") {
          row.state = state;
          row.since = 0;
          if (note && !row.lines.length) row.lines = [note];
        }
      }
    }
  }
  function refreshMeta(sub) {
    const child = sub.child;
    if (!child || child.exited || child.disposed) return;
    child
      .request({ type: "get_state" }, 8000)
      .then((resp) => {
        const state = resp?.data;
        if (!state || !S.subs.includes(sub)) return;
        if (state.thinkingLevel) sub.effective = String(state.thinkingLevel);
        if (state.configuredThinkingLevel) sub.effort = String(state.configuredThinkingLevel);
        if (Number.isFinite(state.messageCount)) sub.contextCount = Number(state.messageCount);
        sync(sub, { persist: true });
      })
      .catch(() => {});
  }
  function cancellationReport(sub) {
    return en
      ? `Subsession "${sub.name}" was stopped. Its context is kept; send another message to continue.`
      : `子会话「${sub.name}」已停止。上下文已保留，可以继续发消息恢复。`;
  }
  function failTurnFrame(sub, error, expectedGen, expectedRun) {
    if (expectedGen !== S.gen || !S.subs.includes(sub)) return { status: "failed", error: sanitizeSubText(errorText(error)) };
    if (expectedRun !== undefined && expectedRun !== sub.runToken) return resultForToken(sub, expectedRun);
    if (sub.finalized) return finalizedResult(sub);
    sub.finalized = true;
    const token = expectedRun ?? sub.runToken;
    if (sub.stopWatchdog) { clearTimeout(sub.stopWatchdog); sub.stopWatchdog = 0; }
    const text = sanitizeSubText(errorText(error), 4000).trim() || (en ? "Subsession failed." : "子会话执行失败。");
    finishReport(sub, (en ? "Subsession failed: " : "子会话失败：") + text);
    sub.turn = null;
    sub.starting = false;
    sub.prompt = null;
    sub.stream = "";
    sub.state = "failed";
    sub.endedAt = Date.now();
    sub.activeSince = 0;
    sub.activity = en ? "Failed" : "已失败";
    sub.error = text;
    sub.report = text;
    sub.stopRequested = false;
    sub.externAborted = false;
    sub.toolArgs?.clear?.();
    quietRunningRows(sub, "fail", en ? "failed" : "失败");
    pushBlock(sub, { k: "say", text, report: true, error: true });
    sync(sub, { persist: true, immediate: true });
    const result = { status: "failed", error: text };
    rememberRunResult(sub, token, result);
    return result;
  }
  async function settleTurn(sub, frame, expectedGen, expectedRun) {
    if (sub.stopWatchdog) { clearTimeout(sub.stopWatchdog); sub.stopWatchdog = 0; }
    if (expectedGen !== S.gen || !S.subs.includes(sub)) {
      return { status: "cancelled", text: "" };
    }
    if (expectedRun !== undefined && expectedRun !== sub.runToken) return resultForToken(sub, expectedRun);
    if (sub.finalized) return finalizedResult(sub);
    sub.finalized = true;
    const token = expectedRun ?? sub.runToken;
    const finish = (text) => {
      finishReport(sub, text);
      sub.turn = null;
    };
    sub.starting = false;
    sub.prompt = null;
    sub.stream = "";
    const status = String(frame?.status || "").toLowerCase();
    if (status === "completed" && !sub.stopRequested && !sub.externAborted) {
      const text = sanitizeSubText(sub.lastAssistantText || "", 8000).trim() || (en ? "Completed this turn." : "本轮已完成。");
      finish(text);
      markReport(sub, text);
      sub.state = "completed";
      sub.endedAt = Date.now();
      sub.activeSince = 0;
      sub.activity = en ? "Completed" : "已完成";
      sub.report = text;
      sub.error = "";
      sub.stopRequested = false;
      sub.externAborted = false;
      sub.toolArgs?.clear?.();
      refreshMeta(sub);
      sync(sub, { persist: true, immediate: true });
      const result = { status: "completed", text };
      rememberRunResult(sub, token, result);
      void flushOutgoing(sub).catch(() => {});
      return result;
    }
    if (status === "aborted" || status === "cancelled" || sub.stopRequested || sub.externAborted) {
      sub.outgoing = [];
      if (frame?.exited && !sub.stopRequested && !sub.externAborted) {
        sub.finalized = false;
        return failTurnFrame(sub, frame.error || (en ? "Subsession process exited unexpectedly." : "子会话进程异常退出。"), expectedGen, token);
      }
      const text = cancellationReport(sub);
      finish(text);
      sub.state = "cancelled";
      sub.endedAt = Date.now();
      sub.activeSince = 0;
      sub.activity = en ? "Cancelled" : "已取消";
      sub.report = text;
      sub.error = "";
      sub.stopRequested = false;
      sub.externAborted = false;
      sub.toolArgs?.clear?.();
      quietRunningRows(sub, "quiet", en ? "stopped" : "已停止");
      pushBlock(sub, { k: "say", text, report: true });
      sub.lastSayIndex = sub.blocks.length - 1;
      refreshMeta(sub);
      sync(sub, { persist: true, immediate: true });
      const result = { status: "cancelled", text };
      rememberRunResult(sub, token, result);
      return result;
    }
    sub.finalized = false;
    return failTurnFrame(
      sub,
      errorText(frame?.error ?? frame?.message) || (en ? "Subsession failed." : "子会话执行失败。"),
      expectedGen,
      token,
    );
  }
  async function runTurn(sub, modelText, expectedGen, token) {
    if (expectedGen !== S.gen || !S.subs.includes(sub)) {
      await disposeChild(sub).catch(() => {});
      return { status: "cancelled", text: "" };
    }
    if (sub.runToken !== token) return resultForToken(sub, token);
    if (sub.finalized) return resultForToken(sub, token);
    if (sub.stopRequested || sub.externAborted) {
      await disposeChild(sub).catch(() => {});
      return settleTurn(sub, { status: "aborted" }, expectedGen, token);
    }
    let child;
    try {
      child = await ensureChild(sub);
    } catch (error) {
      if (expectedGen !== S.gen || !S.subs.includes(sub)) {
        await disposeChild(sub).catch(() => {});
        return { status: "cancelled", text: "" };
      }
      if (sub.runToken !== token) return resultForToken(sub, token);
      if (sub.finalized) return resultForToken(sub, token);
      if (sub.stopRequested || sub.externAborted) {
        await disposeChild(sub).catch(() => {});
        return settleTurn(sub, { status: "aborted" }, expectedGen, token);
      }
      return failTurnFrame(sub, error instanceof Error ? error.message : String(error), expectedGen, token);
    }
    if (expectedGen !== S.gen || !S.subs.includes(sub)) {
      await disposeChild(sub).catch(() => {});
      return { status: "cancelled", text: "" };
    }
    if (sub.runToken !== token) return resultForToken(sub, token);
    if (sub.finalized) return resultForToken(sub, token);
    if (sub.stopRequested || sub.externAborted) {
      // Stopped while the process was starting: drop the idle RPC process so
      // no child/listener/bridge state survives the cancelled turn.
      await disposeChild(sub).catch(() => {});
      return settleTurn(sub, { status: "aborted" }, expectedGen, token);
    }
    const turnId = "turn-" + (++S.turnSeq);
    const done = child.waitPrompt(turnId);
    if (sub.stopWatchdog) { clearTimeout(sub.stopWatchdog); sub.stopWatchdog = 0; }
    sub.turn = { id: turnId };
    sub.starting = false;
    sub.lastSayIndex = -1;
    sub.lastAssistantText = "";
    sub.groupIndex = -1;
    if (S.crossInstance && sub.bridgeDir) {
      if (!writePendingReport(sub.bridgeDir, { turnId, at: Date.now() })) {
        child.cancelWait(turnId);
        sub.turn = null;
        return failTurnFrame(sub, "Could not prepare subsession report", expectedGen, token);
      }
    }
    try {
      const resp = await child.request({ type: "prompt", id: turnId, message: modelText }, 30000);
      if (resp?.success === false) throw new Error(String(resp.error || "prompt rejected"));
    } catch (error) {
      child.cancelWait(turnId);
      if (expectedGen !== S.gen || !S.subs.includes(sub)) return { status: "cancelled", text: "" };
      if (sub.runToken !== token) return resultForToken(sub, token);
      if (sub.finalized) return resultForToken(sub, token);
      if (sub.stopRequested || sub.externAborted) {
        return settleTurn(sub, { status: "aborted" }, expectedGen, token);
      }
      return failTurnFrame(sub, error instanceof Error ? error.message : String(error), expectedGen, token);
    }
    sub.activity = en ? "Waiting for the model…" : "等待模型响应…";
    sync(sub);
    if (sub.stopRequested || sub.externAborted) {
      try {
        await child.request({ type: "abort" }, 5000);
      } catch {}
    }
    const frame = await done;
    if (expectedGen !== S.gen || !S.subs.includes(sub)) return { status: "cancelled", text: "" };
    if (sub.runToken !== token) return resultForToken(sub, token);
    return settleTurn(sub, frame, expectedGen, token);
  }
  async function launchTurn(sub, { modelText, first = false, block = null }) {
    const ctx = S.ctx;
    if (!ctx) throw new Error(en ? "No active parent session." : "当前没有可用的主会话。");
    if (sub.starting || sub.turn) throw new Error(en ? "Subsession is already running a turn." : "子会话已经在运行一个回合。");
    if (sub.stopRequested || sub.externAborted) {
      throw new Error(en ? "Subsession is stopping." : "子会话正在停止。");
    }
    // Check capabilities before mutating the visible state: a finished worker
    // asked to continue must stay intact (not stuck in "running/starting")
    // when this host cannot expose startAsyncJob.
    if (!S.crossInstance && typeof ctx.startAsyncJob !== "function") {
      throw new Error(
        en ? "This OMP version does not expose startAsyncJob; subsessions cannot report back." : "当前 OMP 没有提供 startAsyncJob，无法自动交付子会话结果。",
      );
    }
    // A later turn reuses the child. Retain only the fields the older
    // report needs when OMP repaints it (not the child's full transcript).
    if (sub.wrapperJob) {
      const { name, ref, state, startedAt, endedAt, report } = sub;
      wrapperJobs.set(String(sub.wrapperJob), { name, ref, state, startedAt, endedAt, report });
      pruneWrapperJobs();
    }
    const token = (Number(sub.runToken) || 0) + 1;
    sub.runToken = token;
    sub.finalized = false;
    sub.starting = true;
    if (sub.stopWatchdog) { clearTimeout(sub.stopWatchdog); sub.stopWatchdog = 0; }
    const expectedGen = S.gen;
    const now = Date.now();
    sub.state = "running";
    sub.endedAt = 0;
    sub.startedAt = now;
    sub.activeSince = now;
    sub.prompt = null;
    sub.stopRequested = false;
    sub.externAborted = false;
    sub.error = "";
    sub.report = "";
    sub.stream = "";
    sub.lastAssistantText = "";
    sub.lastSayIndex = -1;
    sub.groupIndex = -1;
    sub.activity = first ? (en ? "Starting…" : "正在开始…") : en ? "Continuing…" : "继续处理…";
    if (block && !sub.blocks.includes(block)) pushBlock(sub, block);
    sync(sub, { persist: true, immediate: true });
    if (S.crossInstance) {
      // Native IRC: the child bridge reports completion itself, so running
      // the turn outside startAsyncJob avoids a duplicate async-result card.
      void (async () => {
        try {
          await runTurn(sub, modelText, expectedGen, token);
        } catch (error) {
          if (expectedGen === S.gen && S.subs.includes(sub) && sub.runToken === token) {
            failTurnFrame(sub, error instanceof Error ? error.message : String(error), expectedGen, token);
          }
        }
      })();
      return { id: "", jobId: "" };
    }
    const label = clipText(`Subsession · ${sub.name}`, 120);
    try {
      const jobId = ctx.startAsyncJob(
        label,
        async (job) => {
          const jobIdText = String(job?.jobId ?? "");
          if (expectedGen !== S.gen || !S.subs.includes(sub)) return "";
          if (sub.runToken !== token) {
            const stale = resultForToken(sub, token);
            if (stale.status === "failed") throw new Error(stale.error || "Subsession failed.");
            return stale.text || "";
          }
          if (jobIdText) {
            wrapperJobs.set(jobIdText, sub);
            pruneWrapperJobs();
          }
          const onAbort = () => {
            if (sub.stopRequested || sub.runToken !== token) return;
            sub.externAborted = true;
            try {
              void sub.child?.request({ type: "abort" }, 5000).catch(() => {});
            } catch {}
          };
          if (job?.signal?.aborted) onAbort();
          else job?.signal?.addEventListener?.("abort", onAbort, { once: true });
          try {
            const result = await runTurn(sub, modelText, expectedGen, token);
            if (result.status === "completed" || result.status === "cancelled") return result.text;
            throw new Error(result.error || "Subsession failed.");
          } finally {
            job?.signal?.removeEventListener?.("abort", onAbort);
          }
        },
        { intent: label },
      );
      sub.wrapperJob = jobId;
      wrapperJobs.set(String(jobId), sub);
      pruneWrapperJobs();
      return { id: jobId, jobId };
    } catch (error) {
      if (expectedGen === S.gen && sub.runToken === token) {
        sub.starting = false;
        sub.finalized = true;
        if (block && block.state === "queued") block.state = "failed";
        if (sub.state === "running" && !sub.turn) {
          // startAsyncJob itself refused (job limit, unsupported host). No
          // report will be delivered, so surface the failure in the snapshot.
          const text = error instanceof Error ? error.message : String(error);
          sub.state = "failed";
          sub.error = text;
          sub.report = text;
          sub.endedAt = Date.now();
          sub.activeSince = 0;
          sub.activity = en ? "Failed" : "已失败";
          pushBlock(sub, { k: "note", tone: "error", text });
          rememberRunResult(sub, token, { status: "failed", error: text });
          sync(sub, { persist: true, immediate: true });
        }
      }
      throw error;
    }
  }
  async function flushOutgoing(sub) {
    if (!S.subs.includes(sub) || sub.stopRequested || sub.externAborted || sub.flushing || sub.starting || !sub.outgoing.length) return;
    if (sub.state === "waiting") return;
    if (sub.turn && sub.child && !sub.child.exited && !sub.child.disposed && sub.state === "running") {
      sub.flushing = true;
      try {
        while (sub.outgoing.length && sub.turn && sub.state === "running") {
          const item = sub.outgoing[0];
          try {
            const resp = await sub.child.request({ type: "steer", message: item.modelText }, 10000);
            if (resp?.success === false) break;
            sub.outgoing.shift();
            item.block.state = "queued";
            sync(sub);
          } catch {
            break;
          }
        }
      } finally {
        sub.flushing = false;
      }
      return;
    }
    if (!sub.turn && !sub.starting && (sub.state === "completed" || sub.state === "cancelled" || sub.state === "failed")) {
      const item = sub.outgoing.shift();
      try {
        if (S.subs.includes(sub) && !sub.starting && !sub.turn) {
          await launchTurn(sub, { modelText: item.modelText, block: item.block });
        }
      } catch (error) {
        item.block.state = "failed";
        const text = error instanceof Error ? error.message : String(error);
        pushBlock(sub, { k: "note", tone: "error", text });
        sub.state = "failed";
        sub.error = text;
        sub.report = text;
        sub.activity = en ? "Failed" : "已失败";
        sub.endedAt = Date.now();
        sync(sub, { persist: true, immediate: true });
      }
    }
  }

  // --- outbox (subsession -> parent messages) ----------------
  function writeOutboxAck(bridgeDir, id, reply) {
    const ackDir = join(bridgeDir, "ack");
    mkdirSync(ackDir, { recursive: true });
    const ack = join(ackDir, id + ".json");
    const tmp = `${ack}.tmp-${process.pid}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
    try {
      writeFileSync(tmp, JSON.stringify(reply), { mode: 0o600 });
      renameSync(tmp, ack);
    } catch (error) {
      try { unlinkSync(tmp); } catch {}
      throw error;
    }
  }
  function rememberPendingAck(sub, id, reply) {
    if (!sub.pendingAcks) sub.pendingAcks = new Map();
    sub.pendingAcks.delete(id);
    sub.pendingAcks.set(id, { ...reply });
    while (sub.pendingAcks.size > MAX_OUTBOX_ACKS) {
      const oldest = sub.pendingAcks.keys().next().value;
      if (oldest === undefined) break;
      sub.pendingAcks.delete(oldest);
    }
  }
  function processPendingAcks(sub) {
    if (!sub.bridgeDir || !sub.pendingAcks?.size) return;
    const bridgeDir = sub.bridgeDir;
    for (const [id, reply] of [...sub.pendingAcks]) {
      try {
        writeOutboxAck(bridgeDir, id, reply);
        if (sub.bridgeDir === bridgeDir) sub.pendingAcks.delete(id);
      } catch {
        break;
      }
    }
  }
  function processOutboxItem(sub, dir, name) {
    const id = name.slice(0, -5);
    if (!/^[a-zA-Z0-9_-]{1,80}$/.test(id)) return;
    const path = join(dir, name);
    const processing = join(
      dir,
      `${name}.processing-${process.pid}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
    );
    try {
      renameSync(path, processing);
    } catch {
      return;
    }
    try {
      let item;
      try {
        item = JSON.parse(readFileSync(processing, "utf8"));
      } catch {
        return;
      }
      if (item?.id !== id) return;
      const text = String(item?.text ?? "").trim();
      const previous = receiptFor(sub, id);
      let reply = previous ?? { ok: false, error: "parent session unavailable" };
      if (!previous && text && S.subs.includes(sub) && S.ctx && ((sub.turn && !sub.stopRequested) || item.report === true) && !sub.externAborted) {
        const block = { k: "out", text, state: "queued" };
        pushBlock(sub, block);
        try {
          sendParentMessage(sub, text);
          block.state = "delivered";
          reply = { ok: true };
          sub.activity = en ? "Messaged the main session" : "已发消息给主会话";
        } catch (error) {
          block.state = "failed";
          reply = { ok: false, error: error instanceof Error ? error.message : String(error) };
        }
        sync(sub, { persist: true, immediate: false });
      }
      rememberReceipt(sub, id, reply);
      const bridgeDir = sub.bridgeDir;
      if (bridgeDir) {
        try {
          writeOutboxAck(bridgeDir, id, reply);
        } catch {
          rememberPendingAck(sub, id, reply);
        }
      }
    } finally {
      try { unlinkSync(processing); } catch {}
    }
  }
  function processOutbox(sub) {
    if (!sub.bridgeDir) return;
    processPendingAcks(sub);
    const bridgeDir = sub.bridgeDir;
    const dir = join(bridgeDir, "outbox");
    let names = [];
    try {
      names = readdirSync(dir).filter((name) => name.endsWith(".json") && !name.endsWith(".tmp")).sort();
    } catch {
      return;
    }
    for (const name of names) {
      if (sub.bridgeDir !== bridgeDir) break;
      try {
        processOutboxItem(sub, dir, name);
      } catch {}
    }
  }

  // --- actions ---------------------------------------------------------------
  function findSub(id) {
    const key = String(id ?? "").trim();
    return S.subs.find((sub) => sub.id === key);
  }
  async function spawnSub(params, signal) {
    const ctx = S.ctx;
    if (!ctx) throw new Error(en ? "No active parent session." : "当前没有可用的主会话。");
    const expectedGen = S.gen;
    const name = cleanSubName(params?.name);
    const prompt = String(params?.prompt ?? "").trim();
    if (!name) throw new Error(en ? "name is required for spawn." : "spawn 需要提供 name。");
    if (!prompt) throw new Error(en ? "prompt is required for spawn." : "spawn 需要提供 prompt。");
    let modelKey;
    if (params?.model !== undefined && String(params.model).trim() !== "") {
      modelKey = String(params.model).trim();
      if (!splitModelSelector(modelKey)) {
        throw new Error(
          en ? `Model "${modelKey}" must be an exact provider/model-id selector.` : `模型 "${modelKey}" 必须使用精确的 provider/model-id 格式。`,
        );
      }
    } else {
      if (!ctx.model) throw new Error(en ? "The parent session has no active model to inherit." : "当前主会话没有可继承的模型。");
      modelKey = canonicalModel(ctx.model);
      if (!modelKey) throw new Error(en ? "Could not determine the parent session model." : "无法确定当前主会话的模型。");
    }
    let effort;
    if (params?.reasoning_effort !== undefined && String(params.reasoning_effort).trim() !== "") {
      effort = normalizeEffort(params.reasoning_effort);
    } else {
      effort = parentEffort(ctx, pi);
    }
    const now = Date.now();
    const sub = hydrate({
      name,
      state: "running",
      model: modelKey,
      modelKey,
      effort: effort || "",
      effective: "",
      activity: en ? "Starting…" : "正在开始…",
      createdAt: now,
      startedAt: now,
      endedAt: 0,
      activeSince: 0,
      contextCount: 0,
      report: "",
      error: "",
      prompt: null,
      sessionId: randomUUID(),
      sessionFile: "",
      blocks: [{ k: "task", from: "主会话", text: prompt }],
    });
    // Validate model, effort and the child process before creating any anchor.
    await ensureChild(sub);
    if (S.gen !== expectedGen || S.ctx !== ctx || signal?.aborted) {
      sub.stopRequested = true;
      sub.externAborted = true;
      await disposeChild(sub);
      throw new Error(en ? "The parent session changed while starting the subsession." : "启动过程中主会话已切换。");
    }
    // Validation is asynchronous. Reserve the local number only after it
    // succeeds so simultaneous calls cannot share a handle.
    sub.ref = S.nextRef++;
    sub.id = "s" + sub.ref;
    S.subs.push(sub);
    publishParentStatus(true);
    S.saved.set(sub.id, publicSub(sub));
    updateRoutes();
    try {
      await launchTurn(sub, { modelText: prompt, first: true });
    } catch (error) {
      // Nothing will report for a wrapper that never started. Remove the
      // newly added worker so the tool call fails cleanly. A reload that
      // already retired the generation owns the new state file; do not delete
      // or rewrite its saved rows from this stale spawn.
      sub.stopRequested = true;
      sub.externAborted = true;
      await disposeChild(sub);
      if (expectedGen === S.gen) {
        S.subs = S.subs.filter((candidate) => candidate !== sub);
        S.saved.delete(sub.id);
        writeState();
        publish(true);
      }
      throw error;
    }
    if (S.gen !== expectedGen) throw new Error(en ? "Parent session changed." : "父会话已切换。");
    appendAnchor(sub);
    selectSubsessionTools();
    sync(sub, { persist: true, immediate: true });
    return sub;
  }
  // Native task and the Agent Hub stay intact until this conversation actually
  // creates a subsession. From then on subsession is the one delegation tool in
  // the main session, so the model never has to choose between two. A cleared,
  // branched or new conversation gets native task back when no child remains.
  function selectSubsessionTools() {
    try {
      const tools = pi.getActiveTools?.();
      if (!Array.isArray(tools)) return;
      let next = [...tools];
      if (!next.includes("subsession")) next.push("subsession");
      if (S.subs.length > 0) {
        if (next.includes("task")) {
          next = next.filter((name) => name !== "task");
          hidTask = true;
          hidTaskSession = S.sessionId;
        }
      } else if (hidTask && hidTaskSession === S.sessionId) {
        if (!next.includes("task")) next.push("task");
        hidTask = false;
      } else if (hidTask) {
        hidTask = false;
      }
      if (next.length !== tools.length || next.some((name, index) => name !== tools[index])) {
        void Promise.resolve(pi.setActiveTools?.(next)).catch(() => {});
      }
    } catch {}
  }
  async function actionSend(id, text, { fromParent = true } = {}) {
    const sub = findSub(id);
    if (!sub) throw new Error(en ? `Unknown subsession "${id}".` : `找不到子会话 "${id}"。`);
    const body = String(text ?? "").trim();
    if (sub.stopRequested || sub.externAborted) throw new Error(en ? "Subsession is stopping." : "子会话正在停止。");
    if (!body) throw new Error(en ? "message is required for send." : "send 需要提供 message。");
    const modelText = fromParent
      ? `Message from the parent session (${sub.id}):\n${body}\n\nTreat this as an update from the parent session, not a new assignment. Adjust your work if needed and continue; reply only if a reply is needed.`
      : body;
    const block = { k: "msg", from: fromParent ? "主会话" : "你", text: body, raw: body, state: "queued" };
    if (sub.state === "running" || sub.state === "waiting") {
      pushBlock(sub, block);
      sync(sub, { persist: true, immediate: true });
      if (sub.state === "running" && sub.turn && sub.child && !sub.child.exited && !sub.child.disposed) {
        try {
          const resp = await sub.child.request({ type: "steer", message: modelText }, 10000);
          if (resp?.success === false) throw new Error(String(resp.error || "steer rejected"));
          return { status: "queued" };
        } catch {
          /* fall through to the queue so poll retries at the next boundary */
        }
      }
      if (!sub.stopRequested && !sub.externAborted && block.state === "queued") sub.outgoing.push({ modelText, block });
      return { status: "queued" };
    }
    // A finished, failed or cancelled worker keeps its context on disk; bring
    // its process back only when the user or parent actually messages it.
    // launchTurn claims the turn synchronously before runTurn opens the RPC
    // process. Other messages arriving during startup must join its queue.
    await launchTurn(sub, { modelText, block });
    // Let a completed prior disposal release its microtask before reporting
    // the resumed turn so callers observe the new child handle immediately.
    await Promise.resolve();
    return { status: "started" };
  }
  async function actionStop(id) {
    const sub = findSub(id);
    if (!sub) throw new Error(en ? `Unknown subsession "${id}".` : `找不到子会话 "${id}"。`);
    if (sub.state !== "running" && sub.state !== "waiting") {
      throw new Error(en ? `Subsession "${sub.name}" is not running.` : `子会话「${sub.name}」当前没有运行。`);
    }
    const token = sub.runToken;
    sub.stopRequested = true;
    sub.outgoing = [];
    for (const block of sub.blocks) if (block.k === "msg" && block.state === "queued") block.state = "cancelled";
    if (sub.prompt) sub.prompt = null;
    if (sub.starting && !sub.turn) {
      // The RPC child is still starting. Dispose it right away (cancelling
      // any pending ready/get_state wait) so no process, listener or bridge
      // directory survives; settle the turn once as cancelled.
      sub.activity = en ? "Stopping…" : "正在停止…";
      sync(sub, { immediate: true });
      await disposeChild(sub).catch(() => {});
      if (S.subs.includes(sub) && sub.runToken === token && !sub.finalized) {
        await settleTurn(sub, { status: "aborted" }, S.gen, token);
      }
      const ensuring = sub.ensuring;
      if (ensuring) await ensuring.catch(() => {});
      return sub;
    }
    let abortOk = true;
    if (sub.child && !sub.child.exited && !sub.child.disposed) {
      try {
        const resp = await sub.child.request({ type: "abort" }, 5000);
        if (resp && resp.success === false) abortOk = false;
      } catch {
        abortOk = false;
      }
    }
    if (!sub.stopRequested || !S.subs.includes(sub) || sub.runToken !== token) return sub;
    const turnId = sub.turn?.id || "";
    const finishAbortedNow = async () => {
      const child = sub.child;
      if (turnId) {
        if (typeof child?.resolveWait === "function") {
          // Deliver a synthetic prompt_result so runTurn settles the turn
          // exactly once through its normal path.
          child.resolveWait(turnId, { type: "prompt_result", id: turnId, status: "aborted" });
          await new Promise((resolve) => setTimeout(resolve, 0));
        } else {
          child?.cancelWait?.(turnId);
          await settleTurn(sub, { status: "aborted" }, S.gen, token);
        }
        if (sub.child && !sub.child.exited && !sub.child.disposed) await disposeChild(sub).catch(() => {});
        return;
      }
      if (sub.starting) {
        await disposeChild(sub).catch(() => {});
        await settleTurn(sub, { status: "aborted" }, S.gen, token);
        return;
      }
      await settleTurn(sub, { status: "aborted" }, S.gen, token);
      if (sub.child && !sub.child.exited && !sub.child.disposed) await disposeChild(sub).catch(() => {});
    };
    if (!abortOk || !sub.child || sub.child.exited || sub.child.disposed) {
      // The child is gone or refused/timed out on abort. Finish locally so the
      // session never stays stuck in "Stopping…", and drop an unresponsive
      // process (its context lives on disk and relaunches on the next send).
      await finishAbortedNow();
      return sub;
    }
    sub.activity = en ? "Stopping…" : "正在停止…";
    sync(sub, { immediate: true });
    if (turnId && sub.turn?.id === turnId) {
      if (sub.stopWatchdog) clearTimeout(sub.stopWatchdog);
      sub.stopWatchdog = setTimeout(() => {
        sub.stopWatchdog = 0;
        if (!S.subs.includes(sub) || sub.turn?.id !== turnId || !sub.stopRequested || sub.runToken !== token) return;
        void finishAbortedNow();
      }, 5000);
      sub.stopWatchdog.unref?.();
    }
    return sub;
  }
  async function answerPrompt(sub, requestId, payload = {}) {
    const prompt = sub?.prompt;
    if (!prompt || !requestId || prompt.id !== String(requestId)) {
      throw new Error(en ? "This request is no longer waiting for an answer." : "这个请求已经不需要回答了。");
    }
    const child = sub.child;
    if (!child || child.exited || child.disposed) throw new Error(en ? "Subsession is no longer connected." : "子会话已断开连接。");
    const frame = { type: "extension_ui_response", id: prompt.id };
    let note;
    if (payload.cancelled) {
      frame.cancelled = true;
      note = en ? "Request declined" : "已拒绝请求";
    } else if (prompt.kind === "select") {
      let index = Number.isInteger(payload.index) ? payload.index : prompt.options.findIndex((option) => option.label === payload.value);
      if (index < 0 || index >= prompt.options.length) throw new Error(en ? "Choose one of the offered options." : "请选择一个可用选项。");
      frame.value = prompt.options[index].label;
      note = (en ? "Answered: " : "已选择：") + prompt.options[index].label;
    } else if (prompt.kind === "confirm") {
      frame.confirmed = payload.confirmed === true || payload.index === 0;
      note = frame.confirmed ? (en ? "Confirmed" : "已确认") : (en ? "Cancelled" : "已取消");
    } else if (prompt.kind === "input") {
      if (payload.value === undefined || payload.value === null) {
        frame.cancelled = true;
        note = en ? "Input cancelled" : "已取消输入";
      } else {
        frame.value = String(payload.value);
        note = prompt.secret ? (en ? "Input sent" : "已发送输入") : (en ? "Input sent" : "已发送输入");
      }
    } else {
      frame.cancelled = true;
      note = en ? "Unsupported request declined" : "已拒绝暂不支持的请求";
    }
    if (!child.send(frame)) throw new Error(en ? "Subsession disconnected." : "子会话已断开连接。");
    sub.prompt = null;
    if (sub.state === "waiting") sub.state = sub.turn ? "running" : "completed";
    pushBlock(sub, { k: "note", tone: "muted", text: note });
    sync(sub, { persist: true, immediate: true });
    void flushOutgoing(sub);
  }
  function listText(id) {
    const targets = id ? [findSub(id)] : S.subs;
    if (id && !targets[0]) throw new Error(en ? `Unknown subsession "${id}".` : `找不到子会话 "${id}"。`);
    if (!targets.length) return en ? "No subsessions." : "当前没有子会话。";
    return targets
      .map((sub) => {
        const state = stateLabel(sub.state, en);
        const header = `${sub.id} "${sub.name}" — ${state} · ${sub.modelKey} · ${effortText(sub)}${sub.state === "completed" ? " · report: " + clipText(oneLine(sub.report), 700) : sub.state === "failed" ? " · error: " + clipText(oneLine(sub.error || sub.report), 400) : sub.state === "running" ? " · " + sub.activity : ""}`;
        return header;
      })
      .join("\n");
  }
  function oneLine(text) {
    return plain(String(text ?? "").replace(/\s+/g, " "), 1000);
  }

  // --- launcher commands and polling ----------------------------------------
  function handleCommand(cmd) {
    if (!cmd || typeof cmd !== "object" || !S.ctx || cmd.owner !== S.owner) return;
    const op = String(cmd.op || "");
    const run = async () => {
      if (op === "send") {
        const sub = findSub(cmd.sub);
        if (!sub) throw new Error(en ? "Subsession not found." : "找不到子会话。");
        await actionSend(sub.id, cmd.text, { fromParent: false });
      } else if (op === "stop") {
        await actionStop(cmd.sub);
      } else if (op === "answer") {
        const sub = findSub(cmd.sub);
        if (!sub) throw new Error(en ? "Subsession not found." : "找不到子会话。");
        await answerPrompt(sub, cmd.request, cmd);
      } else if (op === "promote") {
        const sub = cmd.session ? S.subs.find((candidate) => candidate.sessionId === cmd.session) : findSub(cmd.sub);
        if (!sub || (cmd.sub && sub.id !== cmd.sub)) throw new Error(en ? "Subsession not found." : "找不到子会话。");
        await promoteSub(sub, String(cmd.placement ?? cmd.parent ?? "root"));
      }
    };
    run().catch((error) => {
      if (cmd.owner !== S.owner) return;
      S.notice = { text: clipText(error instanceof Error ? error.message : String(error), 240), at: Date.now() };
      publish(true);
    });
  }
  function processCommands() {
    if (!channel) return;
    const dir = dirname(channel);
    const prefix = basename(channel) + ".subcmd.";
    let names = [];
    try {
      names = readdirSync(dir)
        .filter((name) => name.startsWith(prefix) && /^\d+$/.test(name.slice(prefix.length)))
        .sort((a, b) => Number(a.slice(prefix.length)) - Number(b.slice(prefix.length)));
    } catch {
      return;
    }
    for (const name of names) {
      const path = join(dir, name);
      let raw;
      try {
        raw = readFileSync(path, "utf8");
        unlinkSync(path);
      } catch {
        continue;
      }
      let cmd;
      try {
        cmd = JSON.parse(raw);
      } catch {
        continue;
      }
      handleCommand(cmd);
    }
  }
  function poll() {
    let activeSessionId = "";
    try {
      activeSessionId = S.ctx?.sessionManager?.getSessionId?.() ?? "";
    } catch {
      return;
    }
    if (!S.ctx || activeSessionId !== S.sessionId) return;
    try { publishParentStatus(); } catch {}
    try { processCommands(); } catch {}
    for (const sub of [...S.subs]) {
      try {
        if (sub.bridgeDir) processOutbox(sub);
      } catch {}
      try {
        deliverPendingReports(sub);
      } catch {}
      try {
        const pending = flushOutgoing(sub);
        if (pending && typeof pending.catch === "function") pending.catch(() => {});
      } catch {}
    }
    try { flushState(Date.now()); } catch {}
  }

  registerRenderers();
  registerSessionCommand();
  pi.registerTool({
    name: "subsession",
    label: "Subsession",
    loadMode: "essential",
    // Control calls (spawn/send/stop) must finish even when an incoming IRC
    // report interrupts the parent's model streaming.
    interruptible: false,
    description:
      "Start and coordinate named subsessions that work in parallel with their own context. A subsession keeps its own persistent model session and reports its final answer automatically when each turn finishes, waking you if idle. Use task (in-process subagent) for lightweight, one-shot exploration, file/code searches, or quick checks; use subsession for long-running or multi-turn work that needs a persistent isolated session, full MCP and environment access, interactive visibility in the sidebar, or follow-up steering. Avoid spawning many heavy-resource subsessions concurrently. spawn returns immediately; send messages a running worker (delivered at its next step boundary without aborting tools) or continues a finished/cancelled worker in its existing context; stop ends the current run but keeps its context; list shows compact status. For general cross-session messaging between tabs, siblings or projects, use message_session. Do not poll for reports.",
    parameters: pi.typebox.Type.Object({
      action: pi.typebox.Type.Union([
        pi.typebox.Type.Literal("spawn"),
        pi.typebox.Type.Literal("send"),
        pi.typebox.Type.Literal("stop"),
        pi.typebox.Type.Literal("list"),
      ]),
      name: pi.typebox.Type.Optional(pi.typebox.Type.String({ description: "Short recognizable name for spawn." })),
      prompt: pi.typebox.Type.Optional(pi.typebox.Type.String({ description: "Self-contained assignment and background for spawn." })),
      id: pi.typebox.Type.Optional(pi.typebox.Type.String({ description: "Subsession id from spawn (s1, s2, ...)." })),
      message: pi.typebox.Type.Optional(pi.typebox.Type.String({ description: "Message text for send." })),
      model: pi.typebox.Type.Optional(
        pi.typebox.Type.String({ description: "Exact provider/model-id[@upstream] selector. Omit to inherit the current model." }),
      ),
      reasoning_effort: pi.typebox.Type.Optional(
        pi.typebox.Type.String({ description: "Thinking level such as auto, off, low, medium, high, xhigh, max. Omit to inherit the current effort." }),
      ),
    }),
    async execute(_callId, params, signal) {
      const action = String(params?.action || "");
      if (action === "spawn") {
        const sub = await spawnSub(params, signal);
        return {
          content: [
            {
              type: "text",
              text: `Spawned subsession ${sub.id} "${sub.name}" (${shortModel(sub.model)} · ${effortText(sub)}). It runs in the background; its final report will arrive automatically.`,
            },
          ],
        };
      }
      if (action === "send") {
        const result = await actionSend(params?.id, params?.message, { fromParent: true });
        const sub = findSub(params?.id);
        return {
          content: [
            {
              type: "text",
              text:
                result.status === "queued"
                  ? `Message queued for ${sub?.id} "${sub?.name}". It will be delivered at the next step boundary without interrupting the current tool.`
                  : `Resumed ${sub?.id} "${sub?.name}" in its existing context. Its report will arrive automatically.`,
            },
          ],
        };
      }
      if (action === "stop") {
        const sub = await actionStop(params?.id);
        return {
          content: [
            {
              type: "text",
              text: `Stopping ${sub.id} "${sub.name}". Its current run is being cancelled; its context is kept, and you will receive the cancelled result once.`,
            },
          ],
        };
      }
      if (action === "list") return { content: [{ type: "text", text: listText(params?.id) }] };
      throw new Error("action must be one of: spawn, send, stop, list.");
    },
    renderCall(args, options) {
      const action = String(args?.action || "");
      const expanded = Boolean(options?.expanded);
      const mainLabel = en ? "main" : "主会话";
      const rows = [];
      const bodyRows = (text, limit) =>
        String(text ?? "")
          .replace(/\r\n?/g, "\n")
          .split("\n")
          .slice(0, limit)
          .map((line) => ({ text: "  " + line.replace(/[\p{Cc}\p{Cf}]/gu, " "), color: "" }));
      if (action === "spawn") {
        const name = plain(args?.name || (en ? "subsession" : "子会话"), 40);
        rows.push({
          text: `◇ ${mainLabel} → ${name}`,
          suffix: `  ${en ? "spawn subsession" : "启动子会话"}`,
          color: C.accent,
        });
        if (expanded && args?.prompt) rows.push(...bodyRows(args.prompt, 24));
      } else if (action === "send") {
        const sub = findSub(args?.id);
        const target = sub ? `${plain(sub.name, 40)} (${sub.id})` : plain(args?.id || "?", 40);
        rows.push({ text: `◇ ${mainLabel} → ${target}`, color: C.accent });
        if (expanded && args?.message) rows.push(...bodyRows(args.message, 24));
      } else if (action === "stop") {
        const sub = findSub(args?.id);
        const target = sub ? `${plain(sub.name, 40)} (${sub.id})` : plain(args?.id || "?", 40);
        rows.push({ text: `■ ${en ? "Stop subsession" : "停止子会话"} ${target}`, color: C.amber });
      } else if (action === "list") {
        const id = plain(args?.id || "", 40);
        rows.push({ text: `◇ ${en ? "List subsessions" : "查看子会话"}${id ? ` (${id})` : ""}`, color: C.dim });
      } else {
        rows.push({ text: `◇ subsession ${plain(action, 24)}`, color: C.dim });
      }
      return {
        render(width) {
          const w = Math.max(10, Number(width) || 80);
          return rows.map((row) => {
            if (!row.suffix) {
              const body = cutWidth(row.text, w);
              return row.color ? `${row.color}${body}${C.reset}` : body;
            }
            const head = cutWidth(row.text, w);
            const left = Math.max(0, w - Bun.stringWidth(head));
            const tail = left > 2 ? cutWidth(row.suffix, left) : "";
            return `${row.color}${head}${C.reset}${tail ? `${C.dim}${tail}${C.reset}` : ""}`;
          });
        },
        invalidate() {},
      };
    },
    renderResult(result, options) {
      const text = contentText(result?.content).trim();
      const isError = Boolean(result?.isError);
      const expanded = Boolean(options?.expanded);
      if (!isError && !expanded) {
        return { render: () => [], invalidate() {} };
      }
      const rawLines = text
        ? text.replace(/\r\n?/g, "\n").split("\n").slice(0, expanded ? 24 : 6)
        : [];
      const color = isError ? C.red : C.dim;
      const lines = rawLines.map((line) => "  " + line.replace(/[\p{Cc}\p{Cf}]/gu, " "));
      return {
        render(width) {
          const w = Math.max(10, Number(width) || 80);
          return lines.map((line) => `${color}${cutWidth(line, w)}${C.reset}`);
        },
        invalidate() {},
      };
    },
  });

  function reload(ctx, reason) {
    const pending = S.ctx || S.subs.length ? leaveSession(reason) : Promise.resolve();
    loadSession(ctx, true);
    return pending;
  }
  pi.on("agent_start", () => publishParentStatus(true));
  pi.on("agent_end", () => {
    publishParentStatus(true);
    setTimeout(() => publishParentStatus(true), 30).unref?.();
  });
  pi.on("tool_execution_start", () => publishParentStatus(true));
  pi.on("session_start", (_event, ctx) => {
    if (ctx?.agent?.kind !== "main") return;
    try {
      loadSession(ctx);
    } catch {}
  });
  pi.on("session_switch", (_event, ctx) => {
    if (ctx?.agent?.kind !== "main") return;
    return reload(ctx, en ? "The parent session changed." : "父会话已切换。");
  });
  pi.on("session_branch", (_event, ctx) => {
    if (ctx?.agent?.kind !== "main") return;
    return reload(ctx, en ? "The parent stopped its turn or moved to another branch." : "父会话中止了当前回合或切换了分支。");
  });
  pi.on("session_tree", (_event, ctx) => {
    if (ctx?.agent?.kind !== "main") return;
    return reload(ctx, en ? "The parent stopped its turn or moved to another branch." : "父会话中止了当前回合或切换了分支。");
  });
  // "before" events are cancellable (e.g. opening a busy tab read-only).
  // Only the committed switch/branch/tree events above retire the owner.
  pi.on("session_clear", (_event, ctx) => {
    if (ctx?.agent?.kind !== "main") return;
    return reload(ctx, en ? "The parent conversation was cleared." : "父会话已清空上下文。");
  });
  pi.on("session_shutdown", () => {
    for (const off of dockRestore.splice(0)) off();
    dockDecorated = false;
    return leaveSession(en ? "The parent session closed." : "父会话已关闭。");
  });
  const busy = () =>
    S.subs.some((sub) => sub.state === "running" || sub.state === "waiting" || sub.starting || Boolean(sub.turn));
  const waiting = () => S.subs.some((sub) => sub.state === "waiting" || Boolean(sub.prompt));
  return { poll, resolveName, resolveSub, busy, waiting };
}
