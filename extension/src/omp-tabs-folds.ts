// Display only: events reference OMP's records. Closing a detail clears
// its wrapped text cache. Neither session data nor tool execution changes.
import { appearance, attachLook, cut, elapsed, paintLabel, paintRows, wrapPainter } from "./omp-tabs-look.ts";
import {
  concealed,
  elevated,
  privateInput,
  privateText,
  queryLabel,
  readReceipt,
  resizeLabel,
  sendLabel,
  sessionVerbs,
  terminalHistory,
  watchLabel,
} from "./omp-tabs-terminals.ts";
import { readWriteDiffs } from "./omp-tabs-writes.ts";

const families = new Map([
  ["write", "写入"],
  ["edit", "编辑"],
  ["bash", "终端"],
  ["admin_run", "终端"],
  ...Array.from(sessionVerbs.keys(), (name) => [name, "终端会话"]),
  ["shell", "终端"],
  ["exec", "终端"],
  ["powershell", "终端"],
  ["python", "执行"],
  ["eval", "执行"],
  ["js", "执行"],
  ["read", "读取"],
  ["ls", "读取"],
  ["video_read", "读取"],
  ["glob", "搜索"],
  ["find", "搜索"],
  ["grep", "搜索"],
  ["ast_grep", "搜索"],
  ["search", "搜索"],
  ["web_search", "搜索"],
]);
const isMcp = (name) => typeof name === "string" && name.startsWith("mcp__");
// Buddy's stay-silent call registers empty native renderers so proactive
// checks leave no row. Keep it out of fold groups and hidden in the presenter
// too, since any other extension tool is claimed by the fold lookup below.
const hiddenTools: Record<string, true> = { buddy_stay_silent: true };
// IRC traffic between sessions. These custom messages fold into compact IRC
// cards here; omp-tabs-irc.ts collects the same messages for the ✉ beacon,
// Ctrl+Q jumps and the /irc reader.
export const IRC_TYPES = new Set([
  "irc:incoming",
  "irc:autoreply",
  "irc:relay",
  "irc:workpool",
]);
export const INCOMING_PERSIST_PREFIX = "omp-tabs:persist";
export const incomingPersistMode = (mode) =>
  INCOMING_PERSIST_PREFIX + (typeof mode === "string" && mode ? ":" + mode : "");
const isIncomingPersistMode = (mode) =>
  typeof mode === "string" && (mode === INCOMING_PERSIST_PREFIX || mode.startsWith(INCOMING_PERSIST_PREFIX + ":"));
export const originalIncomingMode = (mode) => {
  if (typeof mode !== "string") return "";
  if (mode === INCOMING_PERSIST_PREFIX) return "";
  if (mode.startsWith(INCOMING_PERSIST_PREFIX + ":")) return mode.slice(INCOMING_PERSIST_PREFIX.length + 1);
  return mode;
};
function incomingContentKey(message) {
  const d = message?.details && typeof message.details === "object" ? message.details : {};
  const from = String(d.fromLabel || d.from || "");
  const body = String(d.message ?? d.body ?? message?.content ?? "").trim();
  if (!body) return "";
  try {
    return Bun.hash(JSON.stringify([from, body])).toString(36);
  } catch {
    return from + ":" + body.slice(0, 120);
  }
}
// Outgoing agent:// peer messages (not /model or /effort controls) keep their
// native IRC card so inter-session communication stays visible on the main page.
export function isAgentMessage(name, args) {
  if (name !== "write" || typeof args?.path !== "string") return false;
  const raw = args.path.trim();
  if (!/^agent:\/\//i.test(raw)) return false;
  const base = raw.split(/[?#]/, 1)[0];
  return !/\/(?:model|effort)\/?$/i.test(base);
}
// Outgoing agent://, proc://, and cfg:// writes are special write targets
// rather than files. They stay out of command groups and render as standalone
// record cards (IRC / Process / Config) in recordCard below.
export function isNativeWrite(name, args) {
  if (isAgentMessage(name, args)) return true;
  if (name !== "write" || typeof args?.path !== "string") return false;
  return /^(?:proc|cfg):\/\//i.test(args.path.trim());
}
function maybeNativeWrite(name, args) {
  if (name !== "write") return false;
  if (typeof args?.path !== "string") return true;
  const raw = args.path.trim().toLowerCase();
  if (!raw) return true;
  return ["agent://", "proc://", "cfg://"].some((scheme) => scheme.startsWith(raw) || raw.startsWith(scheme));
}
// A write to agent:// or proc:// (a message, process input, a kill) changes
// no file, and OMP says so in its result.
const isFileWrite = (entry) => entry.name === "write" && !entry.result?.details?.touchesNoFiles;
const structured = (entry) => isMcp(entry.name) || entry.extension;
const toolKind = (entry) => entry.diagnostic ? "诊断" : isMcp(entry.name) ? "MCP" : entry.extension ? "扩展" : families.get(entry.name);
const isTerminal = (name) => name === "admin_run" || sessionVerbs.has(name);

function mcpName(entry) {
  const d = entry.result?.details;
  const server = clean(d?.serverName || entry.info?.mcpServerName);
  const tool = clean(d?.mcpToolName || entry.info?.mcpToolName);
  if (server && tool) return server + " › " + tool;
  // A single underscore is ambiguous when both names contain underscores.
  const id = clean(entry.name.slice(5));
  if (id.includes("__")) return id.replace("__", " › ");
  return id.split("_").length === 2 ? id.replace("_", " › ") : id;
}

function clean(value, max = 140) {
  if (typeof value !== "string") return "";
  const s = value
    .slice(0, 1024)
    .replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return s.length <= max ? s : [...s].slice(0, max - 1).join("") + "…";
}
function what(name, args) {
  const a = args ?? {};
  if (name === "edit" && typeof a.input === "string") {
    const file =
      a.input.match(/^@@:open\s+(.+)$/m)?.[1] ??
      a.input.match(/^\*\*\* (?:Update|Add|Delete) File: (.+)$/m)?.[1];
    if (file) return clean(file);
  }
  const cmd = a.command ?? a.cmd ?? a.code ?? a.script ?? a.pattern ?? a.query ?? a.path ?? a.file ?? a.url;
  return clean(Array.isArray(cmd) ? cmd.join(" ") : cmd) || clean(a.intent) || name;
}
// A failed command often prints pages of ordinary output first. Color the
// lines that say what went wrong, or all of them when none stands out.
const trouble =
  /\b(?:error|errors|fail|failed|failure|fatal|panic|exception|traceback|denied|not found|no such|cannot|can't|undefined reference|unable to)\b|\*\*\*|错误|失败|找不到|无法|拒绝/i;
function errorInk(text) {
  return trouble.test(text) ? (line) => (trouble.test(line) ? red : "#c6ced8") : red;
}
// The model's own line about a call: the label of "Label: question".
function intentOf(args) {
  const text = clean(args?.i);
  return text.match(/^(.+?):\s/)?.[1] ?? text;
}
// Render text only. Never replay a tool, interpret output as markup, or
// write arguments/results to the launcher's control channel.
function formatText(s, keepTabs = false) {
  return String(s ?? "")
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, "")
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "")
    .replace(/\r\n?/g, "\n")
    .replace(/\t/g, keepTabs ? "\t" : "    ")
    .replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/g, "");
}
const segmenter = new Intl.Segmenter(undefined, { granularity: "grapheme" });
function wrapLine(text, width) {
  if (Bun.stringWidth(text) <= width) return [text];
  if (/^[\x20-\x7e]+$/.test(text)) {
    const lines = [];
    for (let i = 0; i < text.length; i += width) lines.push(text.slice(i, i + width));
    return lines;
  }
  const lines = [];
  let buf = "",
    cols = 0;
  for (const { segment } of segmenter.segment(text)) {
    const w = Bun.stringWidth(segment);
    if (cols + w > width && buf) {
      lines.push(buf);
      buf = "";
      cols = 0;
    }
    cols += w;
    buf += segment;
  }
  lines.push(buf);
  return lines;
}

function hasText(s) {
  return typeof s === "string" && s.length > 0;
}

// Same normalization `what` uses for a heading, without the 140-character cut,
// so the detail head can tell whether the heading already shows the command.
function normalizeCommand(value) {
  return String(value ?? "")
    .slice(0, 1024)
    .replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
}

// Wrap styled spans to a column width, preferring spaces over splitting a
// word when a line break fits. Spaces at a break stay at the end of the row
// they follow, so continuation rows never gain extra indentation and joining
// the rows reproduces the original text.
function wrapSpans(spans, width) {
  width = Math.max(1, width);
  const units = [];
  for (const sp of spans) {
    for (const { segment } of segmenter.segment(sp.t)) {
      units.push({ sp, t: segment, w: Bun.stringWidth(segment), space: /^\s+$/.test(segment) });
    }
  }
  const rows = [];
  let cur = [], used = 0;
  const flush = () => {
    rows.push(cur);
    cur = [];
    used = 0;
  };
  for (const u of units) {
    if (cur.length && used + u.w > width) {
      if (u.space) {
        cur.push(u);
        used += u.w;
        continue;
      }
      let at = -1;
      for (let i = cur.length - 1; i >= 0; i--) {
        if (cur[i].space) {
          at = i;
          break;
        }
      }
      if (at > 0 && at < cur.length - 1 && !cur[cur.length - 1].space) {
        const carry = cur.slice(at + 1);
        cur = cur.slice(0, at + 1);
        flush();
        cur = carry;
        used = carry.reduce((n, x) => n + x.w, 0);
      } else {
        flush();
      }
    }
    cur.push(u);
    used += u.w;
  }
  if (cur.length || !rows.length) flush();
  return rows.map((list) => {
    const out = [];
    for (const u of list) {
      if (!u.t) continue;
      const last = out.at(-1);
      if (last && last.s === u.sp.s && last.fg === u.sp.fg) last.t += u.t;
      else out.push({ ...u.sp, t: u.t });
    }
    return out;
  });
}

// OMP draws a divider above the first block of a reply whose request was
// retried, waited a minute for its first token or went silent for a minute
// (requestNote in OMP's request-line.tsx). The reply's commands start a new
// run, so the divider stays between the commands before and after it.
const NOTE_MS = 60_000;
export function requestNoted(m) {
  return !!(m?.providerRetries?.length || m?.ttft >= NOTE_MS || m?.longestSilenceMs >= NOTE_MS);
}

function readDisplay(result) {
  const content = result?.details?.displayContent;
  return typeof content === "string" ? { text: content } : content;
}
function textParts(result) {
  if (typeof result === "string") return [result];
  if (hasText(result?.content)) return [result.content];
  const chunks = Array.isArray(result?.content) ? result.content : [];
  const out = chunks
    .map((p) => (typeof p === "string" ? p : p?.type === "text" ? p.text : undefined))
    .filter(hasText);
  if (!out.length && hasText(result?.text)) out.push(result.text);
  return out;
}

// Keep notices and standalone tool results in their own timeline positions.
// Only opt in known, non-interactive records. Native dialogs and active agent
// rows own their input and click targets, even when other cards are folded.
const recordTools = new Map([
  ["todo", "Todo"],
  ["goal", "Goal"],
  ["debug", "Debug"],
  ["github", "GitHub"],
  ["gitlab", "GitLab"],
  ["ast_edit", "AST Edit"],
  ["apply_patch", "Patch"],
  ["task", "Task"],
  ["subsession", "Subsession"],
  ["message_session", "IRC"],
  ["lsp", "LSP"],
  ["checkpoint", "Checkpoint"],
  ["rewind", "Rewind"],
  ["context_notes", "Context Notes"],
  ["new_context", "New Context"],
  ["security_scan", "Security Scan"],
  ["wait", "Wait"],
  ["memory_edit", "Memory Edit"],
  ["retain", "Retain"],
  ["recall", "Recall"],
  ["reflect", "Reflect"],
  ["learn", "Learn"],
  ["manage_skill", "Skills"],
  ["yield", "Yield"],
  ["think", "Think"],
]);

function todoSummary(result, failed, en) {
  const tasks = (result?.details?.phases ?? []).flatMap((p) => p.tasks ?? []);
  const closed = tasks.filter((t) => t.status === "completed" || t.status === "abandoned").length;
  const progress = tasks.length ? closed + "/" + tasks.length : "";
  if (failed) {
    const error = textParts(result)[0] ?? "";
    const reason = /must be a task's exact text|Task "[\s\S]*?" not found/.test(error)
      ? en ? "Task name not found" : "任务名未匹配"
      : en ? "Update failed" : "更新失败";
    return [reason, progress].filter(Boolean).join(" · ");
  }
  const active = tasks.find((t) => t.status === "in_progress");
  return [progress, active?.content].filter(Boolean).join(" · ") || (en ? "Updated" : "已更新");
}

function subsessionSummary(args, en) {
  const action = String(args?.action ?? "").trim().toLowerCase();
  const name = clean(args?.name, 40);
  const id = clean(args?.id, 40);
  const target = name || id || "?";
  switch (action) {
    case "spawn":
      return (en ? "Spawn " : "启动 ") + (target === "?" ? (en ? "subsession" : "子会话") : target);
    case "send":
      return (en ? "Send → " : "发消息 → ") + target;
    case "stop":
      return (en ? "Stop " : "停止 ") + target;
    case "list":
      return en ? "List" : "查看列表";
    default:
      return clean(action || (en ? "run" : "执行"), 24);
  }
}

function subsessionDetail(args, result, failed, running, en) {
  return (put) => {
    const body = textParts(result);
    for (const text of body) put(text, failed ? red : "text");
    if (!body.length) {
      put(running ? (en ? "Running…" : "执行中…") : (en ? "No text · " : "无文本 · ") + appearance.nativeHint, muted);
    }
    const entries = Object.entries(args ?? {});
    if (!entries.length) return;
    put(en ? "Arguments" : "参数", blue);
    for (const [key, value] of entries) {
      const label = clean(key, 40) || key;
      if (typeof value === "string" && value.includes("\n")) {
        put(label, "key");
        put(value, failed ? red : "text", () => "  ");
      } else if (value !== undefined) {
        const shown = typeof value === "string" ? value : JSON.stringify(value);
        put(label + ": " + shown, failed && label === "error" ? red : "text");
      }
    }
  };
}

function subsessionCard(block, en) {
  const args = block.args && typeof block.args === "object" ? block.args : {};
  const result = block.result;
  const failed = !!(block.isError || result?.isError || result?.details?.isError);
  const running = !failed && (block.isPartial || !result);
  return {
    name: en ? "Subsession" : "子会话",
    summary: subsessionSummary(args, en) + (failed ? (en ? " · Failed" : " · 失败") : ""),
    ink: failed ? red : running ? muted : green,
    detail: subsessionDetail(args, result, failed, running, en),
  };
}

const ircKinds = {
  "irc:incoming": "incoming",
  "irc:autoreply": "autoreply",
  "irc:relay": "relay",
  "irc:workpool": "workpool",
};

function ircTime(ts) {
  const n = Number(ts);
  if (!Number.isFinite(n) || n <= 0) return "";
  const d = new Date(n);
  const p = (v) => String(v).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

// Messages between sessions stay one calm line: direction, a short preview of
// the first line and the usual fold reference. The open card shows the whole
// message, who sent it to whom, when, and its metadata (mode, reply, id).
function ircCard(fields, en) {
  const { kind = "relay", replyTo, mode, deliveryMode, woke, id, timestamp, failed } = fields;
  const body = String(fields.body ?? "").trim();
  if (!body) return;
  const main = en ? "main" : "主会话";
  const from = clean(fields.from, 40) || "?";
  const to = clean(fields.to || main, 40) || main;
  const fromDetail = clean(fields.fromDetail || from, 140) || from;
  const toDetail = clean(fields.toDetail || to, 140) || to;
  const receipt = String(fields.receipt ?? "").trim();
  const modeTag = clean(deliveryMode || (kind === "workpool" ? mode : ""), 24);
  const tags = [];
  if (kind === "autoreply") tags.push("auto");
  if (modeTag) tags.push(modeTag);
  if (replyTo) tags.push("reply");
  if (woke) tags.push(en ? "woke" : "已唤醒");
  if (failed) tags.push(en ? "failed" : "失败");
  const first = body.replace(/\r\n?/g, "\n").split("\n").find((line) => line.trim()) ?? body;
  const summary = [`${from} → ${to}`, ...tags, clean(first, 96)].filter(Boolean).join(" · ");
  return {
    name: "IRC",
    summary,
    ink: failed ? red : kind === "autoreply" ? green : kind === "relay" || kind === "outgoing" ? blue : purple,
    detail(put) {
      put(`${fromDetail.startsWith("◇ ") ? fromDetail : "◇ " + fromDetail} → ${toDetail}`, failed ? red : blue);
      const meta = [];
      const time = ircTime(timestamp);
      if (time) meta.push(time);
      meta.push(kind);
      if (deliveryMode) meta.push(clean(deliveryMode, 24));
      if (mode && mode !== deliveryMode) meta.push("mode " + clean(mode, 24));
      if (replyTo) meta.push("reply");
      if (woke) meta.push(en ? "woke" : "已唤醒");
      if (id) meta.push("id " + clean(id, 40));
      if (failed) meta.push(en ? "failed" : "失败");
      put(meta.join(" · "), failed ? red : muted);
      put(body, failed ? red : "text");
      if (receipt) put(receipt, failed ? red : muted);
    },
  };
}

function formatIrcParty(formatParty, spec, fallback) {
  if (typeof formatParty !== "function") return { compact: fallback, detail: fallback };
  try {
    const res = formatParty(spec);
    if (res && typeof res === "object") {
      return {
        compact: clean(res.compact, 40) || fallback,
        detail: clean(res.detail, 140) || clean(res.compact, 40) || fallback,
      };
    }
  } catch {}
  return { compact: fallback, detail: fallback };
}

function ircCardFromMessage(m, d, en, formatParty) {
  const kind = ircKinds[m.customType] ?? "relay";
  const body = String(
    (kind === "incoming" ? d.message : d.body) ?? d.message ?? d.body ?? textParts(m).join("\n") ?? "",
  );
  if (!body.trim()) return;
  const main = en ? "main" : "主会话";
  const fromRaw = kind === "workpool" ? `pool:${d.pool || d.from || "?"}` : d.fromLabel || d.from || "?";
  const toRaw = kind === "incoming" ? d.to || main : d.toLabel || d.to || main;
  const fromFmt = formatIrcParty(
    formatParty,
    {
      id: d.from,
      label: kind === "workpool" ? fromRaw : (d.fromLabel || d.from),
      kind,
      pool: d.pool,
      ...(kind === "incoming" ? { stable: true } : {}),
    },
    fromRaw,
  );
  const toFmt = formatIrcParty(
    formatParty,
    { id: d.to, label: d.toLabel || d.to || main },
    toRaw,
  );
  return ircCard({
    kind,
    from: fromFmt.compact,
    fromDetail: fromFmt.detail,
    to: toFmt.compact,
    toDetail: toFmt.detail,
    body,
    replyTo: !!d.replyTo,
    mode: originalIncomingMode(d.mode),
    deliveryMode: d.deliveryMode || (kind !== "workpool" ? originalIncomingMode(d.mode) : ""),
    id: d.id || d.ompTabsId || "",
    timestamp: m.timestamp,
    failed: !!(m.isError || d.isError || d.error || d.failed || d.deliveryError || d.status === "failed"),
  }, en);
}

// A folded card for an IRC message painted by OMP's native `card|omp.irc`
// painter. OMP hands the painter the same fields omp-tabs-irc.ts collects.
export function ircPaintedCard(message, en = true, formatParty) {
  if (!message || typeof message !== "object") return;
  const kind = ["incoming", "autoreply", "relay", "workpool", "outgoing"].includes(message.kind) ? message.kind : "relay";
  const body = String(message.body ?? "");
  if (!body.trim()) return;
  const main = en ? "main" : "主会话";
  const rawFrom = kind === "workpool"
    ? (String(message.from ?? "").startsWith("pool:")
      ? String(message.from)
      : `pool:${message.pool || message.from || "?"}`)
    : message.from || "?";
  const rawTo = message.toLabel || message.to || main;
  const fromFmt = formatIrcParty(
    formatParty,
    {
      id: message.fromPid || message.fromId || message.from,
      label: kind === "workpool" ? rawFrom : (message.fromLabel || message.from),
      kind,
      pool: message.pool,
      ...(kind === "incoming" ? { stable: true } : {}),
    },
    rawFrom,
  );
  const toFmt = formatIrcParty(
    formatParty,
    {
      id: message.toPid || message.toId || message.to,
      label: message.toLabel || message.to || main,
    },
    rawTo,
  );
  const ts = Number(message.timestamp) || 0;
  const mode = originalIncomingMode(typeof message.mode === "string" ? message.mode : "");
  const deliveryMode = typeof message.deliveryMode === "string" ? message.deliveryMode : "";
  const card = ircCard({
    kind,
    from: fromFmt.compact,
    fromDetail: fromFmt.detail,
    to: toFmt.compact,
    toDetail: toFmt.detail,
    body,
    replyTo: !!message.replyTo,
    mode,
    deliveryMode,
    timestamp: ts,
    failed: !!message.error,
  }, en);
  if (!card) return;
  let key;
  try {
    key = "irc:" + Bun.hash(JSON.stringify([kind, rawFrom, rawTo, message.pool ?? "", mode, !!message.replyTo, ts, body])).toString(36);
  } catch {
    key = "irc:" + kind + ":" + ts + ":" + clean(body, 80);
  }
  return { key, card };
}

function specialWrite(args) {
  const path = typeof args?.path === "string" ? args.path.trim() : "";
  const m = /^(agent|proc|cfg):\/\/+(.+)$/i.exec(path);
  if (!m) return;
  const scheme = m[1].toLowerCase();
  // agent://<id>/model and /effort are model controls, not messages; they
  // keep folding as ordinary write calls.
  if (scheme === "agent" && !isAgentMessage("write", args)) return;
  return { scheme, rest: m[2] };
}

function writePreview(content) {
  const first = String(content ?? "").replace(/\r\n?/g, "\n").split("\n").find((line) => line.trim());
  return clean(first ?? "", 96);
}

// Outgoing agent:// messages, proc:// controls and cfg:// writes render as
// their own compact record cards: IRC / Process / Config.
function specialWriteCard(block, en, formatParty) {
  const args = block.args && typeof block.args === "object" ? block.args : {};
  const info = specialWrite(args);
  if (!info) return;
  const result = block.result;
  const failed = !!(block.isError || result?.isError || result?.details?.isError);
  const running = !failed && (block.isPartial || !result);
  const receipt = textParts(result).join("\n").trim();
  const content = typeof args.content === "string" ? args.content : args.content == null ? "" : String(args.content);
  const timestamp = Number(block.timestamp) || 0;
  const state = failed ? (en ? "failed" : "失败") : running ? (en ? "running…" : "执行中…") : "";
  if (info.scheme === "agent") {
    const qIdx = info.rest.search(/[?#]/);
    const target = (qIdx >= 0 ? info.rest.slice(0, qIdx) : info.rest).replace(/\/+$/, "");
    const query = qIdx >= 0 ? info.rest.slice(qIdx) : "";
    const deliveryMode = /\bprogress\b/i.test(query) ? "aside" : "steer";
    const main = en ? "main" : "主会话";
    const msg = result?.details?.message;
    const toFmt = formatIrcParty(
      formatParty,
      { id: target, label: msg?.toLabel || msg?.to || target },
      msg?.toLabel || target || "?",
    );
    return ircCard({
      kind: "outgoing",
      from: main,
      fromDetail: main,
      to: toFmt.compact,
      toDetail: toFmt.detail,
      deliveryMode,
      body: content,
      timestamp,
      failed,
      receipt,
    }, en);
  }
  const path = clean(info.rest.split(/[?#]/, 1)[0], 80) || "?";
  if (info.scheme === "proc") {
    const [rawTarget, ...segs] = info.rest.split(/[?#]/, 1)[0].split("/");
    const target = clean(rawTarget || "?", 40) || "?";
    const action = (segs[0] || "stdin").toLowerCase();
    const verb = action === "kill" ? (en ? "Stop" : "停止") : action === "mode" ? (en ? "Mode" : "模式") : (en ? "Input" : "输入");
    const preview = writePreview(content);
    return {
      name: en ? "Process" : "进程",
      summary: [target, verb, preview, failed ? (en ? "failed" : "失败") : ""].filter(Boolean).join(" · "),
      ink: failed ? red : running ? muted : blue,
      detail(put) {
        put(`◇ proc://${path}`, failed ? red : blue);
        put([verb, state].filter(Boolean).join(" · "), failed ? red : muted);
        if (content) put(content, failed ? red : "text");
        if (receipt) put(receipt, failed ? red : muted);
        else if (running && !content) put(en ? "Running…" : "执行中…", muted);
      },
    };
  }
  const preview = writePreview(content);
  return {
    name: en ? "Config" : "配置",
    summary: [path, preview, failed ? (en ? "failed" : "失败") : ""].filter(Boolean).join(" · "),
    ink: failed ? red : running ? muted : blue,
    detail(put) {
      put(`◇ cfg://${path}`, failed ? red : blue);
      put(state || (en ? "written" : "已写入"), failed ? red : muted);
      if (content) put(content, failed ? red : "text");
      if (receipt) put(receipt, failed ? red : muted);
      else if (running && !content) put(en ? "Running…" : "执行中…", muted);
    },
  };
}

function mdPlain(text) {
  return String(text ?? "")
    .replace(/\r\n?/g, "\n")
    .replace(/^\s{0,3}#{1,6}\s+/gm, "")
    .replace(/^\s*>\s?/gm, "")
    .replace(/\*\*|__/g, "");
}

function mdPreview(text, skipFirst = false) {
  let lines = mdPlain(text)
    .split("\n")
    .map((line) => line.replace(/`/g, "").trim())
    .filter((line) => line && !/^[-*_=]{3,}$/.test(line));
  if (skipFirst && lines.length > 1) lines = lines.slice(1);
  return clean(lines[0] ?? "", 96);
}

// Folded cards for OMP's native section cards: compaction summaries, branch
// summaries and handoff context. `term` is the resolved section term.
export function sectionPaintedCard(role, term, en = true) {
  if (role !== "omp.compaction" && role !== "omp.handoff" && role !== "omp.branch") return;
  if (!term || typeof term !== "object") return;
  const detail = typeof term.detail === "string" ? term.detail : "";
  const label = clean(term.label ?? "", 100);
  if (!label && !detail.trim()) return;
  let name, summary, ink = blue;
  if (role === "omp.compaction") {
    name = en ? "Compaction" : "压缩摘要";
    summary = label || mdPreview(detail) || name;
    if (term.warning) ink = amber;
  } else if (role === "omp.handoff") {
    name = en ? "Handoff" : "交接";
    ink = purple;
    summary = mdPreview(detail, /^\s*handoff context\b/i.test(mdPlain(detail))) || label || name;
  } else {
    name = en ? "Branch summary" : "分支摘要";
    summary = mdPreview(mdPlain(detail).replace(/^\s*branch summary[:\s-]*/i, "")) || label || name;
  }
  let key;
  try {
    key = role + ":" + Bun.hash(JSON.stringify([label, detail])).toString(36);
  } catch {
    key = role + ":" + clean(label + detail, 120);
  }
  return {
    key,
    card: {
      name,
      summary,
      ink,
      detail(put) {
        if (term.warning) put(en ? "OMP recorded a warning for this compaction." : "此次压缩带有警告。", amber);
        const text = mdPlain(detail).trim();
        if (text) put(text, "text");
        else if (label) put(label, "text");
      },
    },
  };
}

// OMP follows a finished compaction card with a short status line
// (Soft compacted, Shaken...). When that text only repeats the card's
// own label, the status block is dropped so no bare line hangs below the
// folded card. Extra details keep their own notice.
function compactionLabelKey(text) {
  return clean(String(text ?? ""))
    .normalize("NFKC")
    .replace(/^[^\p{L}\p{N}]+/u, "")
    .toLowerCase();
}

const compactionDoneStatus = /^(?:compacted|soft compacted|server compacted|snapcompacted|handed off|smolscanned)(?: · (?:while idle|on model switch)| \[cold\])?$/;

export function redundantCompactionStatus(cardLabel, statusMessage) {
  const card = compactionLabelKey(cardLabel);
  const status = compactionLabelKey(statusMessage);
  if (!card || !status) return false;
  return card === status || card.startsWith(status + " ") || card.startsWith(status + " ·");
}

// The status toast can be painted before the compaction section on a frame.
// These completion labels always belong to a compaction/compaction summary
// card, so they are folded away even when that card has not painted yet.
export function compactionStatusLabel(statusMessage) {
  return compactionDoneStatus.test(compactionLabelKey(statusMessage));
}

function messageSessionCard(block, en, formatParty) {
  const args = block.args && typeof block.args === "object" ? block.args : {};
  const result = block.result;
  const details = result?.details && typeof result.details === "object" ? result.details : {};
  const t = details.target && typeof details.target === "object" ? details.target : undefined;
  const body = String(args.message ?? "").trim();
  if (!body) return;
  const main = en ? "main" : "主会话";
  const rawTo = t?.name || t?.title || args.target || (en ? "parent" : "父会话");
  const toFmt = formatIrcParty(
    formatParty,
    {
      id: t?.pid || t?.sessionId || args.target || "",
      label: t?.name || t?.title || args.target || "",
      subId: t?.subId,
      sessionId: t?.sessionId,
      cwd: t?.cwd,
    },
    rawTo,
  );
  const failed = Boolean(block.isError || result?.isError || details.ok === false);
  const running = !failed && (block.isPartial || !result);
  const receiptText = textParts(result).join("\n").trim();
  const deliveryMode = String(details.mode || args.mode || "aside").toLowerCase();
  return ircCard({
    kind: "outgoing",
    from: main,
    fromDetail: main,
    to: toFmt.compact,
    toDetail: toFmt.detail,
    deliveryMode,
    woke: Boolean(details.woke),
    body,
    timestamp: Number(block.timestamp) || 0,
    failed,
    receipt: running ? (en ? "Sending…" : "发送中…") : receiptText,
  }, en);
}

function recordCard(block, en, formatParty) {
  // Subsession traffic has its own compact rows and renders its reports itself,
  // rather than folding them into generic background-job notices.
  if (block.type === "message") {
    const message = block.message;
    if (message?.customType === "omp-tabs-subsession-message" || message?.customType === "omp-tabs-watch-event") return;
    if (message?.customType === "async-result") {
      const jobs = message.details?.jobs ?? [message.details];
      if (Array.isArray(jobs) && jobs.some((job) => typeof job?.label === "string" && job.label.startsWith("Subsession · "))) return;
    }
  }
  if (block.type === "event") {
    const event = block.event;
    if (event?.type === "ttsr_triggered" && event.rules?.length) {
      const rules = event.rules;
      return {
        name: en ? "Rule" : "规则",
        summary: (rules.length > 1 ? rules.length + " · " : "") + rules.map((r) => r.name).join(", "),
        ink: amber,
        detail(put) {
          for (const r of rules) {
            put(r.name, amber);
            const body = r.description?.trim() || r.content?.trim();
            if (body) put(body, "text");
          }
        },
      };
    }
    if (event?.type === "todo_reminder" && event.todos?.length) {
      const count = event.todos.filter((t) => !["completed", "abandoned"].includes(t.status)).length;
      return {
        name: "Todo",
        summary: count + (en ? " open · reminder " : " 项未完成 · 提醒 ") + event.attempt + "/" + event.maxAttempts,
        ink: amber,
        detail(put) {
          for (const t of event.todos) put("[" + t.status + "] " + t.content, t.status === "in_progress" ? blue : "text");
        },
      };
    }
    return;
  }
  if (block.type === "toolCall") {
    if (block.toolName === "write") {
      const special = specialWriteCard(block, en, formatParty);
      if (special) return special;
    }
    if (block.toolName === "message_session") {
      const msgCard = messageSessionCard(block, en, formatParty);
      if (msgCard) return msgCard;
    }
    const name = recordTools.get(block.toolName);
    if (!name) return;
    if (block.toolName === "subsession") return subsessionCard(block, en);
    const result = block.result;
    const running = block.isPartial || !result;
    if (running && block.toolName === "task") return;
    const args = block.args ?? {};
    const failed = block.isError || result?.details?.isError;
    const target = args.op ?? args.action ?? args.intent ?? args.i ?? args.path ?? args.objective ?? args.agent ??
      args.query ?? args.name ?? args.key ?? args.file ?? args.tool ?? args.skill ?? args.ids;
    return {
      name,
      todoError: failed && name === "Todo" ? clean(textParts(result)[0], 200) : undefined,
      summary: block.toolName === "todo" && !running
        ? todoSummary(result, failed, en)
        : [failed ? (en ? "Failed" : "失败") : "", clean(target)].filter(Boolean).join(" · "),
      ink: failed ? red : running ? muted : green,
      detail(put) {
        const body = textParts(result);
        for (const text of body) put(text, failed ? red : "text");
        if (!body.length && result?.details?.phases) {
          for (const p of result.details.phases) {
            put(p.name, blue);
            for (const t of p.tasks) put("[" + t.status + "] " + t.content, "text");
          }
        } else if (!body.length) {
          put(running ? (en ? "Running…" : "执行中…") : (en ? "No text · " : "无文本 · ") + appearance.nativeHint, muted);
        }
        if (Object.keys(args).length) {
          put(en ? "Arguments" : "参数", blue);
          put(JSON.stringify(args, null, 2), muted);
        }
      },
    };
  }
  if (block.type !== "message") return;
  const m = block.message;
  if (!m || m.display === false || m.role !== "custom") return;
  const d = m.details ?? {};
  if (IRC_TYPES.has(m.customType)) return ircCardFromMessage(m, d, en, formatParty);
  if (m.customType === "lsp-late-diagnostic" && d.files?.length) {
    const failed = d.files.some((file) => file.errored);
    return {
      name: en ? "Diagnostics" : "诊断",
      summary: d.files.length + (en ? " files · " : " 个文件 · ") + (d.files[0].summary || d.files[0].path || "LSP"),
      ink: failed ? red : amber,
      diagnostic: true,
      detail(put) {
        for (const file of d.files) {
          if (file.path) put(file.path, blue);
          if (file.summary) put(file.summary, muted);
          for (const line of file.messages ?? []) put(line, file.errored ? red : "text");
        }
      },
    };
  }
  if (m.customType === "advisor") {
    const notes = Array.isArray(d.notes) ? d.notes : [];
    const blockers = notes.filter((n) => n?.severity === "blocker").length;
    const warnings = notes.filter((n) => n?.severity === "warning").length;
    const body = textParts(m);
    if (!notes.length && !body.length) return;
    const summaryParts = [];
    if (notes.length) {
      summaryParts.push(notes.length + (en ? (notes.length === 1 ? " note" : " notes") : " 条建议"));
      if (blockers) summaryParts.push(blockers + (en ? (blockers === 1 ? " blocker" : " blockers") : " 条阻塞"));
    }
    return {
      name: en ? "Advisor" : "建议",
      summary: summaryParts.length ? summaryParts.join(" · ") : clean(body[0], 100),
      ink: blockers ? red : warnings ? amber : blue,
      detail(put) {
        if (notes.length) {
          for (const note of notes) {
            const sev = clean(note?.severity || "note", 24);
            const who = clean(note?.advisor || note?.source || note?.name || "", 40);
            const head = "[" + sev + "]" + (who ? " " + who : "");
            put(head, sev === "blocker" ? red : sev === "warning" ? amber : blue);
            const text = note?.note ?? note?.message ?? note?.text;
            if (hasText(text)) put(text, "text");
          }
        } else {
          for (const text of body) put(text, "text");
        }
      },
    };
  }
  if (m.customType === "launch-completion") {
    const daemons = Array.isArray(d.daemons) ? d.daemons : [];
    const body = textParts(m);
    if (!daemons.length && !body.length) return;
    const failed = daemons.some((x) => x?.state === "failed" || (x?.exitCode !== undefined && x.exitCode !== 0));
    const summary = daemons.length
      ? daemons
          .map((x) => {
            const label = clean(x?.key || x?.name || "daemon", 40);
            return x?.exitCode !== undefined && x.exitCode !== 0 ? `${label} (exit ${x.exitCode})` : label;
          })
          .join(", ")
      : clean(body[0], 100);
    return {
      name: en ? "Process" : "后台进程",
      summary,
      ink: failed ? red : green,
      detail(put) {
        for (const x of daemons) {
          const isBad = x?.state === "failed" || (x?.exitCode !== undefined && x.exitCode !== 0);
          const parts = [clean(x?.key || x?.name || "daemon", 60)];
          if (x?.state) parts.push(clean(x.state, 24));
          if (x?.exitCode !== undefined) parts.push("exit " + x.exitCode);
          if (Number.isFinite(x?.startedAt) && Number.isFinite(x?.exitedAt)) parts.push(elapsed(x.exitedAt - x.startedAt));
          put(parts.join(" · "), isBad ? red : green);
        }
        for (const text of body) put(text, failed ? red : "text");
      },
    };
  }
  if (m.customType === "async-notify") {
    const reports = Array.isArray(d.reports) ? d.reports : [];
    const body = textParts(m);
    if (!reports.length && !body.length) return;
    const stopped = reports.some((r) => r?.stopped);
    const totalLines = reports.reduce(
      (n, r) => n + (Array.isArray(r?.lines) ? r.lines.length : 0) + (Number(r?.omitted) || 0),
      0,
    );
    const ids = reports.map((r) => clean(r?.id || "process", 40)).join(", ");
    const parts = [];
    if (ids) parts.push(ids);
    if (totalLines) parts.push(totalLines + (en ? (totalLines === 1 ? " line" : " lines") : " 行"));
    if (stopped) parts.push(en ? "notify stopped" : "已停用通知");
    return {
      name: en ? "Process" : "进程输出",
      summary: parts.length ? parts.join(" · ") : clean(body[0], 100),
      ink: stopped ? amber : blue,
      detail(put) {
        if (reports.length) {
          for (const r of reports) {
            const lines = Array.isArray(r?.lines) ? r.lines : [];
            const omitted = Number(r?.omitted) || 0;
            const count = lines.length + omitted;
            put(
              clean(r?.id || "process", 60) + (count ? " · " + count + (en ? (count === 1 ? " line" : " lines") : " 行") : ""),
              blue,
            );
            for (const line of lines) put(String(line), "text");
            if (omitted > 0) put(en ? `… ${omitted} more lines omitted` : `… 省略 ${omitted} 行`, muted);
            if (r?.stopped) put(en ? "Matched too often: notify is off for it" : "匹配过于频繁：已关闭该进程的通知", amber);
          }
        } else {
          for (const text of body) put(text, "text");
        }
      },
    };
  }
  if (m.customType !== "skill-prompt" && m.customType !== "async-result") return;
  if (Array.isArray(m.content) && m.content.some((p) => typeof p !== "string" && p?.type !== "text")) return;
  const body = textParts(m);
  if (!body.length) return;
  const skill = m.customType === "skill-prompt";
  const jobs = d.jobs?.length ? d.jobs : [d];
  const failed = jobs.some((j) => j.status === "failed" || j.exitCode || j.meta?.artifactError);
  return {
    name: skill ? (en ? "Skill" : "技能") : (en ? "Background" : "后台任务"),
    summary: skill ? d.name : jobs.map((j) => j.intent || j.label || j.jobId || j.status).filter(Boolean).join(", "),
    ink: skill ? blue : failed ? red : jobs.some((j) => j.status === "cancelled") ? amber : green,
    detail(put) {
      for (const text of body) put(text, failed ? red : "text");
    },
  };
}

// OMP 19.8 also emits a plain warning containing the first 110 cells of
// each Todo error. Deduplicate only a matching preview of a rendered error.
export function duplicateTodoWarning(line, errors) {
  const prefix = "Todo update failed: ";
  if (!line?.message?.startsWith(prefix)) return false;
  const preview = clean(line.message.slice(prefix.length), 200);
  if (errors.has(preview)) return true;
  const stem = preview.replace(/(?:…|\.{3})$/, "").trimEnd();
  if (stem === preview || Bun.stringWidth(stem) < 90) return false;
  for (const error of errors) if (error.startsWith(stem)) return true;
  return false;
}

async function foldTodoWarnings(errors) {
  try {
    const { painterFor, defineRolePainter, rolePainterRegistrations } = await import("@oh-my-pi/pi-tui/term/paint");
    const role = "omp.notice.warning";
    const spec = { kind: "row", props: () => ({ role }) };
    const registered = rolePainterRegistrations();
    if (registered.has("row|" + role) || registered.get("row|omp.notice.*") !== 1) return;
    const native = painterFor(spec);
    if (!native) return;
    const paint = (node, cx) =>
      duplicateTodoWarning(node.props().term?.line, errors) ? { rows: [] } : native(node, cx);
    defineRolePainter("row", role, paint);
    return () => {
      if (painterFor(spec) === paint) defineRolePainter("row", role, native);
    };
  } catch {
    // Older versions still show the extra warning.
  }
}
// OMP can send both a live result and a persisted toolResult. Keep the
// display payload if a later event is only an acknowledgement.
function mergeResult(previous, next) {
  if (!previous) return next;
  if (!next || previous === next) return previous;
  const details = { ...previous.details, ...next.details };
  if (!hasText(readDisplay(next)?.text) && hasText(readDisplay(previous)?.text))
    details.displayContent = previous.details.displayContent;
  if (!hasText(next.details?.diff) && hasText(previous.details?.diff)) details.diff = previous.details.diff;
  const base = textParts(next).length || !textParts(previous).length ? next : previous;
  return typeof base === "string" ? { text: base, details } : { ...base, details };
}

function fileDetail(entry, put, en) {
  const a = entry.args ?? {},
    result = entry.result,
    details = result?.details ?? {};
  const parts = textParts(result);
  const visible = readDisplay(result);
  const messages = (items = parts) => {
    for (const part of items) put(part, entry.error ? red : "#d0dbe7");
  };
  const read = entry.name === "read";
  const mediaParts = read && Array.isArray(result?.content)
    ? result.content.filter((p) => p?.type && p.type !== "text")
    : [];
  let displayed = false;
  if (entry.error && parts.length) {
    messages();
    displayed = true;
  }
  if (read && !entry.error && hasText(visible?.text)) {
    // Display the recorded slice, never re-read the working file. Summary
    // output and prefixes already supplied by OMP keep their own numbering.
    const numbers = Array.isArray(visible.lineNumbers) ? visible.lineNumbers : null;
    const start = Number.isInteger(visible.startLine) ? visible.startLine : null;
    const lineAt = (i) => (numbers ? numbers[i] : start != null && !details.summary ? start + i : null);
    const digits = String(details.totalLines || numbers?.at(-1) || start || 1).length;
    const linePrefix = (i) => {
      const n = lineAt(i);
      if (details.rowPrefixes || !Number.isInteger(n)) return "";
      return String(n).padStart(digits) + "  ";
    };
    put(visible.text, "#d0dbe7", linePrefix);
    displayed = true;
  } else if (!read) {
    const diff = details.diff;
    if (hasText(diff)) {
      put(diff, (line) =>
        line.startsWith("+") ? green : line.startsWith("-") ? red : line.startsWith("@@") ? blue : "#c6ced8"
      );
      displayed = true;
    } else if (typeof details.oldText === "string" && typeof details.newText === "string") {
      const left = details.oldText.split("\n"),
        right = details.newText.split("\n");
      let from = 0,
        tail = 0;
      while (from < left.length && from < right.length && left[from] === right[from]) from++;
      while (
        tail < left.length - from &&
        tail < right.length - from &&
        left[left.length - tail - 1] === right[right.length - tail - 1]
      )
        tail++;
      if (from < left.length || from < right.length) {
        put("@@ " + (from + 1) + " @@", blue);
        for (const line of left.slice(from, left.length - tail)) put("- " + line, red);
        for (const line of right.slice(from, right.length - tail)) put("+ " + line, green);
        displayed = true;
      }
    }
  }
  if (!displayed && parts.length) {
    messages();
    displayed = true;
  }
  if (!displayed) {
    const media = result?.content?.[0]?.type;
    const note = !entry.done
      ? en
        ? "Running…"
        : "执行中…"
      : media && media !== "text"
        ? (en ? "Non-text result · " : "非文本结果 · ") + appearance.nativeHint
        : (en ? "No recorded text · " : "没有保存文本结果 · ") + appearance.nativeHint;
    put(note, muted);
  }
  if (displayed) for (const p of mediaParts) put("[" + clean(p.type, 24) + "] · " + appearance.nativeHint, muted);
  if (!read && !hasText(details.diff) && typeof details.newText !== "string" && hasText(a.input)) {
    put(en ? "── Requested edit" : "── 编辑请求", blue);
    put(a.input, "#c6ced8");
  }
  const { input, ...other } = a;
  const args = read ? a : other;
  if (Object.keys(args).length) {
    put(en ? "── Parameters" : "── 参数", muted);
    put(JSON.stringify(args, null, 2), muted);
  }
}

function structuredDetail(entry, put, en) {
  const args = entry.args ?? {};
  const fields = Object.entries(args);
  put((en ? "── Parameters" : "── 参数") + " · " + fields.length, blue);
  if (!fields.length) put(en ? "(none)" : "（无参数）", muted);
  // Preserve JSON types, including false, 0 and null. Never flatten nested
  // keys into paths that could be confused with a literal key containing dots.
  let budget = 10000;
  function field(name, value, depth) {
    const indent = "  ".repeat(depth);
    const label = indent + (name ? formatText(name).replaceAll("\n", "\\n") : '""');
    if (--budget < 0 || depth > 24) {
      put(label + "  … " + appearance.nativeHint, amber);
      return;
    }
    if (value !== null && typeof value === "object") {
      const list = Array.isArray(value);
      const keys = Object.keys(value);
      put(label + (list ? "  [" + keys.length + "]" : keys.length ? "" : "  {}"), "key");
      for (const k of keys) {
        field(list ? "[" + k + "]" : k, value[k], depth + 1);
        if (budget < 0) break;
      }
    } else if (typeof value === "string" && value.includes("\n")) {
      put(label, "key");
      put(value, "text", () => indent + "  ");
    } else {
      put(label + "  " + JSON.stringify(value), typeof value === "string" ? "text" : amber, undefined, label);
    }
  }
  for (const [name, value] of fields) {
    field(name, value, 0);
    if (budget < 0) break;
  }
  put(
    entry.error ? (en ? "── Error" : "── 错误") : en ? "── Result" : "── 返回结果",
    entry.error ? red : blue
  );
  const d = entry.result?.details;
  const parts = textParts(entry.result);
  if (!parts.length && d?.rawContent) parts.push(...textParts({ content: d.rawContent }));
  if (!parts.length && d?.structuredContent != null) parts.push(JSON.stringify(d.structuredContent, null, 2));
  for (let part of parts) {
    if (part.length < 65536 && /^\s*[\[{]/.test(part) && !/\d{16}/.test(part)) {
      try {
        part = JSON.stringify(JSON.parse(part), null, 2);
      } catch {}
    }
    put(part, entry.error ? red : "text");
  }
  const media = Array.isArray(entry.result?.content)
    ? entry.result.content.filter((p) => p?.type && p.type !== "text")
    : [];
  for (const p of media) put("[" + clean(p.type, 24) + "] · " + appearance.nativeHint, muted);
  if (!parts.length && !media.length)
    put(entry.done ? (en ? "(no text output)" : "（无文本输出）") : en ? "Running…" : "执行中…", muted);
}

function writeDetail(entry, put, en) {
  const d = entry.result?.details;
  const diff = entry.writeDiff;
  if (!entry.error && diff) {
    for (const h of diff.hunks) {
      // Keep shifted line numbers on their respective sides of a hunk.
      for (let i = 0; i < h.old.length; i++)
        if (!put("-" + (h.start + i + 1) + "|" + h.old[i].replace(/^\uFEFF|\r$/g, ""), red)) return;
      for (let i = 0; i < h.fresh.length; i++)
        if (!put("+" + (h.next + i + 1) + "|" + h.fresh[i].replace(/^\uFEFF|\r$/g, ""), green)) return;
    }
    if (diff.eol)
      put(
        diff.eol > 0
          ? en
            ? "+ Final newline"
            : "+ 文件末尾换行"
          : en
            ? "- Final newline"
            : "- 文件末尾换行",
        diff.eol > 0 ? green : red
      );
    if (diff.clipped) put(en ? "… (truncated)" : "…（已截断）", muted);
    else if (diff.created && !diff.added) put(en ? "(empty file)" : "（空文件）", muted);
    return;
  }
  if (
    !entry.error &&
    (hasText(d?.diff) || (typeof d?.oldText === "string" && typeof d?.newText === "string"))
  ) {
    fileDetail({ ...entry, args: {} }, put, en);
    return;
  }
  const parts = textParts(entry.result);
  if (entry.error) for (const p of parts) put(p, red);
  put(
    entry.done && !entry.error
      ? en
        ? "── Write content · diff unavailable"
        : "── 写入内容 · 无差异记录"
      : en
        ? "── Requested write"
        : "── 写入请求",
    muted
  );
  put(entry.args?.content ?? "", "text");
  if (!entry.error) for (const p of parts) put(p, "text");
}

const shellTools = new Set(["bash", "shell", "exec", "powershell", "admin_run"]);
// One step of a command, over one or more rows. Semantic tokens let the look
// painter tint executables, flags, strings and operators using the active theme.
function shellRows(parts) {
  const text = parts.join("");
  const token = /\s+|"(?:\\.|[^"\\])*"?|'[^']*'?|[|&;]+|\d*[<>]+(?:&\d+)?|[^\s"'|&;<>]+/gu;
  const place = /^\s*cd\s/.test(text);
  let head = true,
    pos = 0,
    ink = "text",
    bold = false;
  return parts.map((part) => {
    const row = [];
    const end = pos + part.length;
    while (pos < end) {
      if (pos === token.lastIndex) {
        const word = token.exec(text)[0];
        bold = false;
        if (place) {
          ink = "dim";
        } else if (/^\s+$/.test(word)) {
          ink = "text";
        } else if (/^[|&;]/.test(word)) {
          ink = "op";
          head = true;
        } else if (/^\d*[<>]+/.test(word)) {
          ink = "op";
        } else if (/^["']/.test(word)) {
          ink = "str";
          head = false;
        } else if (head) {
          ink = "cmd";
          bold = true;
          head = false;
        } else if (/^-{1,2}[A-Za-z0-9]/.test(word)) {
          ink = "flag";
        } else {
          ink = "text";
        }
      }
      const stop = Math.min(end, token.lastIndex);
      const piece = text.slice(pos, stop);
      row.push(bold ? span(piece, ink, { b: true }) : span(piece, ink));
      pos = stop;
    }
    return row;
  });
}

/**
 * Split a shell command at its top-level ; && || and line ends, for display.
 * A loop, a here-document or anything else that has no such steps gives
 * undefined, and so does whatever this can't read with certainty.
 */
export function commandSteps(text, powershell = false) {
  if (text.length > 8192 || /\[\[|\]\]/.test(text) || (powershell && /@["']|<#/.test(text))) return;
  const steps = [],
    nest = [];
  let from = 0;
  const take = (to, next) => {
    const step = text.slice(from, to).trim();
    from = next;
    if (step) steps.push(step);
  };
  for (let i = 0; i < text.length; i++) {
    const c = text[i],
      top = nest.at(-1);
    if (c === (powershell ? "`" : "\\")) {
      i++;
    } else if (top === '"') {
      if (c === '"') nest.pop();
      else if (c === "$" && text[i + 1] === "(") nest.push(text[++i]);
      else if (c === "`") nest.push(c);
    } else if (c === "'") {
      i = text.indexOf("'", i + 1);
      if (i < 0) return;
    } else if (c === "`" && top === "`") nest.pop();
    else if (c === '"' || c === "(" || c === "{" || c === "`") nest.push(c);
    else if (c === ")" || c === "}") {
      if (nest.pop() !== (c === ")" ? "(" : "{")) return;
    } else if (c === "<" && text[i + 1] === "<") {
      if (text[i + 2] !== "<") return;
      i += 2;
    } else if (c === "#" && (i === 0 || /\s/.test(text[i - 1]))) {
      const end = text.indexOf("\n", i);
      i = (end < 0 ? text.length : end) - 1;
    } else if (!nest.length) {
      if (c === ";" && text[i + 1] === ";") return;
      if (c === ";" || c === "\n") take(i, i + 1);
      else if ((c === "&" || c === "|") && text[i + 1] === c) take(i + 2, ++i + 1);
    }
  }
  if (nest.length) return;
  take(text.length, text.length);
  const block = /^(?:for|foreach|while|until|if|case|select|function|do|then|else|elif|fi|done|esac|try|switch|param)\b|^\w+\s*\(\)/i;
  return steps.some((step) => block.test(step)) ? undefined : steps;
}
// `echo ===` only draws a line between the outputs of two steps.
const divider = /^echo\s+(["']?)(([=\-_*#~])\3{2,})\1$/;

// The command as it stands above its output: a step per row, a few at most.
function commandHead(entry, command, width, en) {
  const shell = shellTools.has(entry.name);
  const powershell = entry.name === "powershell" || (entry.name === "admin_run" && /^(pwsh|powershell)$/.test(shellName(entry)));
  const steps = shell ? commandSteps(command, powershell) : undefined;
  const rules = new Set((steps ?? []).map((step) => divider.exec(step)?.[2]).filter(Boolean));
  const shown = steps ? steps.filter((step) => !divider.test(step)) : command.split("\n");
  if (!shown.length) shown.push(command);
  // The heading already shows a single command without a model label. Do not
  // repeat it below; when the heading cut it short, keep only the Full command
  // control so the reader can unfold the rest.
  const norm = normalizeCommand(command);
  const matchesHeading = !!entry.what && (norm === entry.what ||
    (entry.what.endsWith("…") && norm.startsWith(entry.what.slice(0, -1))));
  if (entry.name !== "admin_run" && shown.length === 1 && !intentOf(entry.args) && matchesHeading) {
    if (norm === entry.what) return { rules, rows: [] };
    return { rules, rows: [[span("  ", "dim"), span(en ? "Full command" : "展开命令", blue)]] };
  }
  const cap = ((process.stdout.rows || 26) < 30 ? 3 : 4) * (shell ? 1 : 2);
  const room = width - 2;
  const paintOne = (step, index) => {
    const text = cut(step.replace(/\s*\n\s*/g, " "), room);
    const mark = shell && (steps || index === 0) ? "$ " : "  ";
    const spans = shell ? shellRows([text])[0] ?? [] : [span(text, muted)];
    return [[span(mark, shell && mark === "$ " ? "accent" : "dim", shell && mark === "$ " ? { b: true } : undefined), ...spans]];
  };
  const paint = (step, index) => {
    const out = [];
    for (const line of step.split("\n")) {
      const rows = shell
        ? wrapSpans(shellRows([line])[0] ?? [], room)
        : wrapLine(line, room).map((part) => [span(part, muted)]);
      for (const row of rows) {
        const mark = shell && out.length === 0 && (steps || index === 0) ? "$ " : "  ";
        out.push([span(mark, shell && mark === "$ " ? "accent" : "dim", shell && mark === "$ " ? { b: true } : undefined), ...row]);
      }
    }
    return out;
  };
  if (shown.length <= cap && command.length <= 8192) {
    const wrapped = shown.flatMap((step, i) => paint(step, i));
    if (wrapped.length <= cap) return { rules, rows: wrapped };
  }
  // Reserve the last row for Full command so the head never exceeds cap.
  const limit = shown.length > cap ? cap - 1 : cap - 1;
  const rows = [];
  let taken = 0;
  for (const [index, step] of shown.slice(0, Math.max(0, limit)).entries()) {
    rows.push(...paintOne(step, index));
    taken++;
  }
  const rest = shown.length - taken;
  const count = !rest ? "" : steps ? (en ? rest + " more steps · " : "还有 " + rest + " 段 · ") : en ? rest + " more lines · " : "还有 " + rest + " 行 · ";
  const more = en ? "Full command" : "展开命令";
  rows.push([span("  " + (Bun.stringWidth(count + more) <= room ? count : ""), "dim"), span(more, blue)]);
  return { rules, rows };
}

function shellName(entry) {
  return clean(entry.receipt?.shell || entry.args?.shell, 32) || (process.platform === "win32" ? "pwsh" : "bash");
}

function terminalDetail(entry, put, en) {
  const t = entry.terminal, receipt = entry.receipt, args = entry.args ?? {};
  const role = t?.admin === undefined ? "" : t.admin ? (en ? "Admin" : "管理员") : en ? "User" : "普通用户";
  put([entry.name, role, t?.id].filter(Boolean).join(" · "), muted);
  if (entry.name === "shell_open") put("$ " + (args.command || shellName(entry)), muted);
  if (entry.name === "shell_query") put(queryLabel(entry), muted);
  if (entry.name === "shell_watch") put(watchLabel(entry), muted);
  if (entry.name === "shell_resize") put(resizeLabel(entry), muted);
  if (entry.name === "shell_send") {
    if (concealed(entry)) {
      put((en ? "Input and echo hidden · " : "输入和回显已隐藏 · ") + sendLabel(entry), muted);
      return;
    }
    if (privateInput(entry)) put(privateText(entry) + (args.enter === false ? "" : " ↵"), muted);
    else put(sendLabel(entry), muted);
  }
  if (receipt?.output) put(receipt.output, entry.error && appearance.highlightFailures ? errorInk(receipt.output) : "text");
  if (receipt?.note) put(receipt.note, entry.error ? red : muted);
  else if (!entry.done) put(en ? "Running…" : "执行中…", muted);
  else if (!receipt?.output && !entry.error) put(en ? "No new output" : "无新输出", muted);
}

const DETAIL_MAX_CHARS = 1024 * 1024;
const DETAIL_MAX_LINES = 30000;
// Only characters that formatText would change need the full pass.
const DETAIL_SPECIAL = /[\x1b\r\t\u0000-\u0008\u000b-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/;
const DETAIL_PLAIN_ASCII = /^[\x20-\x7e\n]*$/;
const DETAIL_ASCII = /^[\x20-\x7e]*$/;
const DETAIL_OVERSCAN = 32;
const DETAIL_PAGE = 256;

function detailWrapChunks(text, width, ascii) {
  if (text.length <= width && (ascii || Bun.stringWidth(text) <= width)) return [text];
  if (ascii || DETAIL_ASCII.test(text)) {
    const out = [];
    for (let i = 0; i < text.length; i += width) out.push(text.slice(i, i + width));
    if (!out.length) out.push("");
    return out;
  }
  return wrapLine(text, width);
}

function detailWrapCount(text, width, ascii) {
  if (ascii) return text.length <= width ? 1 : Math.ceil(text.length / width);
  if (DETAIL_ASCII.test(text)) return text.length <= width ? 1 : Math.ceil(text.length / width);
  return wrapLine(text, width).length;
}

// Match `wrapped.slice(0, available).length` including negative available.
function detailShownCount(wrapped, available) {
  if (wrapped <= available) return wrapped;
  return available >= 0 ? available : Math.max(0, wrapped + available);
}

function detailShellRows(line, width) {
  const body = line.startsWith("$ ") ? line.slice(2) : line;
  const first = line.startsWith("$ ") ? "$ " : "";
  const bodyWidth = Math.max(1, width - Bun.stringWidth(first));
  return wrapSpans(shellRows([body])[0] ?? [], bodyWidth).map((row, i) =>
    i === 0 && first ? [span(first, "dim"), ...row] : row
  );
}

// Count one detail block without building its spans or copy text. Periodic
// checkpoints let a window jump into a huge block without scanning its head.
function detailBlock(textInput, color, prefix, label, width, availableStart, blockAscii) {
  const block = {
    text: textInput,
    color,
    prefix,
    label,
    ascii: blockAscii,
    availableStart,
    rows: 0,
    plainRows: 0,
    clipped: false,
    labelActiveInitial: Boolean(label),
  };
  const checkpoints = [];
  const len = textInput.length;
  const dynamicColor = typeof color === "function";
  // A constant color and ASCII text need only widths here; strings and spans
  // are built later for the visible window.
  const fast = blockAscii && !dynamicColor && !label && !prefix && color !== "rule" && color !== "shell";
  if (fast) {
    // Plain ASCII output with one colour: only line widths matter until a
    // visible window is rendered or copied.
    let rows = 0,
      plainRows = 0,
      clipped = false,
      pos = 0,
      lineIndex = 0,
      endChar = 0;
    while (true) {
      const nl = textInput.indexOf("\n", pos);
      const lineEnd = nl < 0 ? len : nl;
      if (lineIndex > 0 && lineIndex % 32 === 0) checkpoints.push({ ch: pos, rows, line: lineIndex, labelActive: false });
      const lineLen = lineEnd - pos;
      const columns = lineLen <= width ? 1 : Math.ceil(lineLen / width);
      const available = availableStart - rows;
      const shown = detailShownCount(columns, available);
      if (shown > 0) plainRows++;
      rows += shown;
      lineIndex++;
      if (columns > available) {
        clipped = true;
        endChar = lineEnd;
        break;
      }
      if (nl < 0) break;
      pos = nl + 1;
    }
    if (clipped) block.text = endChar === len ? textInput : textInput.slice(0, endChar);
    if (checkpoints.length) block.checkpoints = checkpoints;
    block.rows = rows;
    block.plainRows = plainRows;
    block.clipped = clipped;
    return block;
  }
  let rows = 0,
    plainRows = 0,
    labelActive = Boolean(label),
    clipped = false,
    pos = 0,
    lineIndex = 0,
    endChar = 0;
  while (true) {
    const nl = textInput.indexOf("\n", pos);
    const lineEnd = nl < 0 ? len : nl;
    if (lineIndex > 0 && lineIndex % 32 === 0)
      checkpoints.push({ ch: pos, rows, line: lineIndex, labelActive });
    const lineLen = lineEnd - pos;
    const lead = prefix ? prefix(lineIndex) ?? "" : "";
    const leadAscii = DETAIL_ASCII.test(lead);
    if (blockAscii && leadAscii && !dynamicColor && color !== "rule" && color !== "shell") {
      const columns = lead.length + lineLen;
      const wrapped = columns <= width ? 1 : Math.ceil(columns / width);
      const available = availableStart - rows;
      const shown = detailShownCount(wrapped, available);
      if (shown > 0) plainRows++;
      if (labelActive && shown > 0) {
        const parts = detailWrapChunks(lead + textInput.slice(pos, lineEnd), width, true);
        for (let p = 0; p < shown && p < parts.length; p++) {
          if (parts[p].startsWith(label)) {
            labelActive = false;
            break;
          }
        }
      }
      rows += shown;
      lineIndex++;
      if (wrapped > available) {
        clipped = true;
        endChar = lineEnd;
        break;
      }
      if (nl < 0) break;
      pos = nl + 1;
      continue;
    }
    const line = textInput.slice(pos, lineEnd);
    const ink = dynamicColor ? color(line) : color;
    const wrapped = detailWrapCount(lead + line, width, blockAscii && leadAscii);
    const rule = ink === "rule";
    const shell = !rule && ink === "shell" && lineLen > 0 && lineLen <= 8192;
    const available = availableStart - rows;
    const shown = detailShownCount(wrapped, available);
    const lineRows = rule ? 1 : shell ? detailShellRows(line, width).length : shown;
    // The copy preview keeps one row per source line that showed anything.
    if (shown > 0) plainRows++;
    if (labelActive && !rule && !shell && shown > 0) {
      const parts = wrapLine(lead + line, width);
      for (let p = 0; p < shown && p < parts.length; p++) {
        if (parts[p].startsWith(label)) {
          labelActive = false;
          break;
        }
      }
    }
    rows += lineRows;
    lineIndex++;
    if (wrapped > available) {
      clipped = true;
      endChar = lineEnd;
      break;
    }
    if (nl < 0) break;
    pos = nl + 1;
  }
  if (clipped) block.text = endChar === len ? textInput : textInput.slice(0, endChar);
  if (checkpoints.length) block.checkpoints = checkpoints;
  block.rows = rows;
  block.plainRows = plainRows;
  block.clipped = clipped;
  return block;
}

function detailCache(entry, width, en) {
  const tall = (process.stdout.rows || 26) >= 30;
  if (entry.cache?.width === width && entry.cache.tall === tall && Array.isArray(entry.cache.blocks)) return entry.cache;
  const blocks = [];
  let head = [],
    outputStart = 0,
    linesCount = 0,
    plainCount = 0,
    remaining = DETAIL_MAX_CHARS,
    copyOriginal,
    copyEnvelope;
  function put(raw, color, prefix, label?) {
    if (remaining <= 0) return;
    const rawStr = String(raw);
    const sliced = rawStr.length > remaining ? rawStr.slice(0, remaining) : rawStr;
    let text = sliced;
    let ascii = DETAIL_PLAIN_ASCII.test(sliced);
    if (!ascii && DETAIL_SPECIAL.test(sliced)) {
      text = formatText(sliced);
      ascii = DETAIL_PLAIN_ASCII.test(text);
    }
    remaining -= rawStr.length;
    const block = detailBlock(text, color, prefix, label, width, DETAIL_MAX_LINES - linesCount, ascii);
    block.start = linesCount;
    linesCount += block.rows;
    blocks.push(block);
    plainCount += block.plainRows;
    if (block.clipped) {
      remaining = 0;
      return;
    }
    return true;
  }
  if (entry.card) entry.card.detail(put);
  else if (entry.name === "read" || entry.name === "edit") fileDetail(entry, put, en);
  else if (entry.name === "write") writeDetail(entry, put, en);
  else if (structured(entry)) structuredDetail(entry, put, en);
  else if (sessionVerbs.has(entry.name)) terminalDetail(entry, put, en);
  else {
    const a = entry.args ?? {};
    const input = a.command ?? a.cmd ?? a.code ?? a.script;
    const shell = shellTools.has(entry.name);
    let command;
    if (input != null) command = String(Array.isArray(input) ? input.join(" ") : input);
    else
      command = Object.entries(a)
        .filter(([key]) => key !== "i")
        .map(([key, value]) => clean(key) + ": " + formatText(typeof value === "string" ? value : JSON.stringify(value)))
        .join("\n");
    const original = (shell ? "$ " : "") + (command || entry.what);
    put(original, shell ? "shell" : muted);
    const originalBlock = blocks.pop();
    linesCount -= originalBlock.rows;
    plainCount -= originalBlock.plainRows;
    // Keep the original separators, tabs and trailing whitespace on copy.
    const replaced = remaining > 0;
    plainCount += replaced ? formatText(original, true).split("\n").length : originalBlock.plainRows;
    copyOriginal = { original, replaced, block: originalBlock };
    const brief = commandHead(entry, formatText((command || entry.what).slice(0, 1024 * 1024)).trimEnd(), width, en);
    if (entry.full) {
      originalBlock.start = 0;
      blocks.push(originalBlock);
      linesCount += originalBlock.rows;
      head = [[span(en ? "Short command" : "收起命令", blue)]];
      blocks.push({ fixedRows: [span(" ", muted)], rows: 1, plainRows: 0, start: linesCount });
      linesCount += 1;
    } else {
      head = brief.rows;
      linesCount = 0;
    }
    outputStart = linesCount;
    const result = entry.result;
    const diff = result?.details?.diff;
    if (typeof diff === "string" && diff) {
      put(en ? "── Changes" : "── 改动", blue);
      put(diff, "#c5dece");
    }
    const receipt = entry.receipt;
    const copyStart = plainCount;
    if (receipt && !entry.raw) {
      if (receipt.code) put((en ? "Exit code " : "退出码 ") + receipt.code, red);
      if (receipt.cleanup) put((en ? "Cleanup unconfirmed · " : "清理未确认 · ") + receipt.cleanup, red);
      if (receipt.note) put(receipt.note, muted);
    }
    const parts = receipt ? [entry.raw ? receipt.raw : receipt.output] : Array.isArray(result?.content)
      ? result.content
      : typeof result?.text === "string"
        ? [{ type: "text", text: result.text }]
        : [];
    if (parts.length) {
      for (const p of parts) {
        const body =
          typeof p === "string"
            ? p
            : p?.type === "text"
              ? p.text
              : "[" + (clean(p?.type, 24) || "media") + "]";
        if (!body) continue;
        const ink = entry.error && appearance.highlightFailures ? errorInk(body) : "#c6ced8";
        if (!brief.rules.size) put(body, ink);
        else put(body, (line) => (brief.rules.has(line.trim()) ? "rule" : typeof ink === "function" ? ink(line) : ink));
      }
    } else
      put(entry.done ? (en ? "(no text output)" : "（无文本输出）") : en ? "Running…" : "执行中…", muted);
    // Keep the broker envelope in a copy even in the quiet, parsed view.
    if (receipt && remaining > 0 && !entry.raw && receipt.raw !== receipt.output) {
      copyEnvelope = {
        start: copyStart,
        text: formatText(receipt.raw, true).replaceAll("\n", process.platform === "win32" ? "\r\n" : "\n"),
      };
    }
  }
  if (remaining <= 0) {
    blocks.push({
      fixedRows: [span(en ? "… " + appearance.nativeHint + " for the native card" : "… 按 " + appearance.nativeHint + " 查看原生详情", amber)],
      rows: 1,
      plainRows: 0,
      start: linesCount,
      hint: true,
    });
    linesCount += 1;
  }
  const cache = {
    width,
    tall,
    head,
    outputStart,
    blocks,
    total: linesCount,
    clipped: remaining <= 0,
    plain: undefined,
    win: undefined,
    copyOriginal,
    copyEnvelope,
  };
  entry.cache = cache;
  return cache;
}

function detailRenderBlock(cache, block, from, to, out) {
  if (from >= to) return;
  const width = cache.width;
  const text = block.text;
  const len = text.length;
  const { color, prefix, label } = block;
  let cp;
  const cps = block.checkpoints;
  if (cps?.length) {
    let lo = 0,
      hi = cps.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (cps[mid].rows <= from) lo = mid + 1;
      else hi = mid;
    }
    if (lo > 0) cp = cps[lo - 1];
  }
  let pos = cp ? cp.ch : 0,
    localRows = cp ? cp.rows : 0,
    lineIndex = cp ? cp.line : 0,
    labelActive = cp ? cp.labelActive : block.labelActiveInitial;
  while (true) {
    const nl = text.indexOf("\n", pos);
    const lineEnd = nl < 0 ? len : nl;
    const line = text.slice(pos, lineEnd);
    const lead = prefix ? prefix(lineIndex) ?? "" : "";
    const ink = typeof color === "function" ? color(line) : color;
    const leadLine = lead + line;
    const ascii = block.ascii && DETAIL_ASCII.test(lead);
    const wrappedCount = detailWrapCount(leadLine, width, ascii);
    const available = block.availableStart - localRows;
    const shownCount = detailShownCount(wrappedCount, available);
    const rule = ink === "rule";
    const shell = !rule && ink === "shell" && line.length > 0 && line.length <= 8192;
    const lineRows = rule ? 1 : shell ? detailShellRows(line, width).length : shownCount;
    const rowLo = localRows,
      rowHi = localRows + lineRows;
    if (rowHi > from && rowLo < to) {
      const a = Math.max(from, rowLo),
        z = Math.min(to, rowHi);
      if (rule) out.push(span("─".repeat(Math.min(width, 16)), "dim"));
      else if (shell) {
        const rows = detailShellRows(line, width);
        for (let r = a - rowLo; r < z - rowLo; r++) out.push(rows[r]);
      } else {
        const wrapped = detailWrapChunks(leadLine, width, ascii);
        const shown = wrapped.length > shownCount ? wrapped.slice(0, shownCount) : wrapped;
        let active = labelActive;
        for (let p = 0; p < shown.length; p++) {
          const part = shown[p];
          // Later rows only need the label state, not the spans.
          if (rowLo + p < from || rowLo + p >= to) {
            if (active && label && part.startsWith(label)) active = false;
            continue;
          }
          let row;
          if (active && label && part.startsWith(label)) {
            row = [span(label, "key"), span(part.slice(label.length), ink)];
            active = false;
          } else row = [span(part || " ", ink === "shell" ? "#dce5ef" : ink)];
          out.push(row);
        }
      }
    }
    if (labelActive && !rule && !shell && shownCount > 0) {
      const parts = ascii ? detailWrapChunks(leadLine, width, true) : wrapLine(leadLine, width);
      for (let p = 0; p < shownCount && p < parts.length; p++) {
        if (parts[p].startsWith(label)) {
          labelActive = false;
          break;
        }
      }
    }
    localRows = rowHi;
    if (localRows >= to || nl < 0) break;
    pos = nl + 1;
    lineIndex++;
  }
}

function detailRender(cache, from, to) {
  if (!(to > from)) return [];
  const rows = [];
  const blocks = cache.blocks;
  let lo = 0,
    hi = blocks.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    const b = blocks[mid];
    if (b.start + b.rows > from) hi = mid;
    else lo = mid + 1;
  }
  for (let i = lo; i < blocks.length; i++) {
    const b = blocks[i];
    if (b.start >= to) break;
    if (b.rows <= 0) continue;
    const a = Math.max(from, b.start),
      z = Math.min(to, b.start + b.rows);
    if (a >= z) continue;
    if (b.fixedRows) {
      for (let r = a - b.start; r < z - b.start; r++) rows.push(b.fixedRows[r]);
    } else detailRenderBlock(cache, b, a - b.start, z - b.start, rows);
  }
  return rows;
}

function detailRows(cache, from, to) {
  if (!(to > from)) return [];
  const win = cache.win;
  if (win && from >= win.from && to <= win.to) return win.rows.slice(from - win.from, to - win.from);
  // Page-aligned overscan lets small wheel steps reuse one rendered window.
  const total = cache.total;
  const a = Math.floor(Math.max(0, from - DETAIL_OVERSCAN) / DETAIL_PAGE) * DETAIL_PAGE;
  const z = Math.min(total, Math.ceil(Math.min(total, to + DETAIL_OVERSCAN) / DETAIL_PAGE) * DETAIL_PAGE);
  const rows = detailRender(cache, a, z);
  cache.win = { from: a, to: z, rows };
  return rows.slice(from - a, to - a);
}

function detailLastTrouble(cache, from) {
  const total = cache.total;
  const CHUNK = 256;
  for (let hi = total; hi > from; ) {
    const lo = Math.max(from, hi - CHUNK);
    const rows = detailRender(cache, lo, hi);
    for (let i = rows.length - 1; i >= 0; i--) {
      const raw = rows[i];
      const text = Array.isArray(raw) ? raw.map((p) => p.t).join("") : raw.t;
      if (trouble.test(text)) return lo + i;
    }
    hi = lo;
  }
  return -1;
}

function detailPlainBlock(cache, block) {
  const out = [];
  if (!block || block.fixedRows || !block.plainRows) return out;
  const width = cache.width;
  const text = block.text;
  const len = text.length;
  const { color, prefix } = block;
  let pos = 0,
    lineIndex = 0,
    localRows = 0;
  while (true) {
    const nl = text.indexOf("\n", pos);
    const lineEnd = nl < 0 ? len : nl;
    const line = text.slice(pos, lineEnd);
    const lead = prefix ? prefix(lineIndex) ?? "" : "";
    const ink = typeof color === "function" ? color(line) : color;
    const leadLine = lead + line;
    const ascii = block.ascii && DETAIL_ASCII.test(lead);
    const wrappedCount = detailWrapCount(leadLine, width, ascii);
    const available = block.availableStart - localRows;
    const shownCount = detailShownCount(wrappedCount, available);
    if (shownCount > 0) {
      const wrapped = detailWrapChunks(leadLine, width, ascii);
      out.push((wrapped.length > shownCount ? wrapped.slice(0, shownCount) : wrapped).join(""));
    }
    const rule = ink === "rule";
    const shell = !rule && ink === "shell" && line.length > 0 && line.length <= 8192;
    localRows += rule ? 1 : shell ? detailShellRows(line, width).length : shownCount;
    if (wrappedCount > available || nl < 0) break;
    pos = nl + 1;
    lineIndex++;
  }
  return out;
}

function detailPlain(entry) {
  const cache = entry.cache;
  if (!cache) return [];
  if (cache.plain) return cache.plain;
  const out = [];
  const co = cache.copyOriginal;
  if (co) {
    if (co.replaced) out.push(...formatText(co.original, true).split("\n"));
    else out.push(...detailPlainBlock(cache, co.block));
  }
  for (const block of cache.blocks) {
    if (co && block === co.block) continue;
    if (block.fixedRows || block.hint) continue;
    out.push(...detailPlainBlock(cache, block));
  }
  if (cache.copyEnvelope) {
    out.splice(cache.copyEnvelope.start);
    out.push(cache.copyEnvelope.text);
  }
  cache.plain = out;
  return out;
}

// An open command grows out of its own row: a rail under its dot, the command
// in short, then the output. The last row ends with the reference, which the
// launcher reads to tell whose detail the rail belongs to.
function paintDetails(rows, entry, ref, en, lead = "", outer = 2, reserve = 0) {
  // Width available to detail content: the current viewport minus the actual
  // branch/rail prefix and any rows the group/block already shows above it.
  const style = appearance.detailStyle === "surface" || appearance.detailStyle === "minimal" ? appearance.detailStyle : "gutter";
  const hasNativeNums =
    (entry.name === "read" && !entry.error && hasText(readDisplay(entry.result)?.text)) ||
    (entry.name === "write" && !entry.error && Boolean(entry.writeDiff));
  const showLineNums = style === "gutter" && appearance.detailLineNumbers !== false && !hasNativeNums;
  const gutterW = showLineNums ? 4 : 0;
  const prefix = Bun.stringWidth(lead) + 2 + outer;
  const width = Math.max(8, (process.stdout.columns || 80) - prefix);
  const contentWidth = Math.max(8, width - gutterW);
  const cache = detailCache(entry, contentWidth, en);
  const { head, outputStart, total } = cache;
  const height = process.stdout.rows || 26;
  const room = Math.max(3, height - head.length - 5 - reserve);
  let limit = Math.min(room, appearance.detailRows || Math.max(3, Math.min(16, Math.floor(height / 3))));
  // Automatic sizing can spare the reader a page for a row or two.
  if (!appearance.detailRows && total <= Math.min(room, limit + 2)) limit = total;
  entry.limit = limit;
  if (entry.seek) {
    // A failure opens where it says what went wrong.
    entry.seek = false;
    const at = detailLastTrouble(cache, outputStart);
    entry.offset = at < 0 ? total : at - Math.floor((limit * 2) / 3);
  }
  entry.offset = Math.max(0, Math.min(entry.offset || 0, Math.max(0, total - limit)));
  const last = Math.min(total, entry.offset + limit);
  const lines = detailRows(cache, entry.offset, last);
  const isError = Boolean(entry.error || entry.card?.ink === red);
  const running = !isError && entry.done === false;
  const railTone = isError ? red : "borderMuted";
  const headRailTone = isError ? red : running ? amber : blue;
  const minimal = style === "minimal";
  const bodyRailGlyph = minimal ? "┆ " : "▏ ";
  const headRailGlyph = minimal ? "⎿ " : "▎ ";
  const cells = (spans) => spans.reduce((n, part) => n + Bun.stringWidth(part.t), 0);
  const stripW = Math.min(width, 96);
  const leadSpans = lead ? [span(lead, "dim")] : [];
  const row = (mark, tone, spans) => rows.push([...leadSpans, span(mark, tone), ...spans]);

  // Command header strip: subtle borderless theme-tinted surface capped to
  // comfort width (never sprawling full-width on ultrawide monitors).
  const headBg = minimal ? undefined : isError ? "cmdBarErr" : "cmdBar";
  const badgeText = (() => {
    if (!shellTools.has(entry.name) && !sessionVerbs.has(entry.name)) return "";
    const parts = [];
    if (entry.name === "powershell") parts.push("pwsh");
    else if (entry.name === "admin_run") parts.push(shellName(entry));
    else parts.push(entry.name);
    if (isError && entry.receipt?.code) parts.push("exit " + entry.receipt.code);
    else if (running) parts.push(en ? "running" : "运行中");
    else if (entry.ms !== undefined) parts.push(took(entry.ms));
    return parts.join(" · ");
  })();
  for (let hi = 0; hi < head.length; hi++) {
    const rawSpans = head[hi];
    const tinted = headBg
      ? rawSpans.map((p) => ({ ...p, bg: p.bg ?? headBg }))
      : rawSpans;
    if (hi === 0 && headBg) {
      const used = cells(tinted);
      const badgeTone = isError ? "error" : running ? "warning" : "dim";
      if (badgeText && used + 2 + Bun.stringWidth(badgeText) <= stripW) {
        const gap = Math.max(2, stripW - used - Bun.stringWidth(badgeText));
        tinted.push(span(" ".repeat(gap), "dim", { bg: headBg }), span(badgeText, badgeTone, { bg: headBg }));
      } else if (used < stripW) {
        tinted.push(span(" ".repeat(stripW - used), "dim", { bg: headBg }));
      }
    } else if (headBg) {
      const used = cells(tinted);
      if (used < stripW) tinted.push(span(" ".repeat(stripW - used), "dim", { bg: headBg }));
    }
    const mark = minimal ? (hi === 0 ? headRailGlyph : "  ") : headRailGlyph;
    row(mark, hi === 0 || !minimal ? headRailTone : "dim", tinted);
  }

  // Output body: transparent background, crisp hairline rail, optional dim
  // line numbers in gutter mode, and soft diff row tints for write/edit.
  const numDigits = showLineNums ? Math.max(2, String(last).length) : 0;
  const isDiffEntry = entry.name === "edit" || entry.name === "write";
  for (let i = entry.offset; i < last; i++) {
    const line = lines[i - entry.offset];
    const raw = Array.isArray(line) ? line : [line];
    const lineText = raw.map((p) => p.t).join("");
    const lineErr = isError && appearance.highlightFailures && trouble.test(lineText);
    const out = [];
    if (showLineNums) {
      const numStr = String(i + 1);
      if (lineErr) {
        out.push(span(("!" + numStr).padStart(numDigits + 1) + " ", "error"));
      } else {
        out.push(span(numStr.padStart(numDigits) + "  ", "gutter"));
      }
    }
    let lineBg;
    if (!minimal && isDiffEntry) {
      if (/^\+(?!\+\+)/.test(lineText)) lineBg = "diffAdd";
      else if (/^-(?!--)/.test(lineText)) lineBg = "diffDel";
    }
    for (const p of raw) {
      out.push(lineBg && !p.bg ? { ...p, bg: lineBg } : p);
    }
    row(bodyRailGlyph, railTone, out);
  }

  const details = entry.result?.details;
  const above = entry.offset, below = total - last;
  const preview = cache.clipped || entry.writeDiff?.clipped || details?.truncation?.truncated;
  const copy = entry.copyStatus || (preview ? (en ? "Copy preview" : "复制预览") : en ? "Copy" : "复制");
  const rangeText = total > 0 ? `${entry.offset + 1}–${last}/${total}` : "";
  // Keep the reference and page controls intact when the sidebar narrows a tab.
  const footer = (compact, short = false) => {
    const spans = [];
    const chip = (text, ink, bg = "chip") => {
      if (minimal) spans.push(span(text, ink), span(compact ? " " : "   ", muted));
      else spans.push(span(" " + text + " ", ink, { bg }), span(" ", muted));
    };
    const note = (text, ink) => spans.push(span(text, ink), span(compact ? " " : "  ", muted));
    if (above) chip(compact ? "↑ " + above : en ? "↑ " + above + " above" : "↑ 前面 " + above + " 行", blue);
    if (below) chip(compact ? below + " ↓" : en ? below + " more ↓" : "还有 " + below + " 行 ↓", blue);
    if (entry.name === "admin_run" && entry.receipt?.raw)
      chip(entry.raw ? (en ? "Summary" : "整理视图") : short ? (en ? "Raw" : "原文") : en ? "Raw receipt" : "原始回执", blue);
    if (privateInput(entry))
      chip(entry.reveal ? (short ? (en ? "Hide" : "隐藏") : en ? "Hide input" : "隐藏输入")
        : short ? (en ? "Show" : "显示") : en ? "Show input" : "显示输入", blue);
    if (!concealed(entry)) {
      const label = !short && privateInput(entry) && !entry.copyStatus && !preview ? (en ? "Copy input" : "复制输入") : copy;
      const ink = entry.copyStatus ? (entry.copyFailed ? red : green) : blue;
      chip(label, ink, entry.copyStatus ? "chip" : "chipAccent");
    }
    if (!compact && entry.name === "read") {
      if (details?.summary) note(en ? "summary" : "摘要", muted);
      if (details?.truncation?.truncated) note(en ? "clipped" : "已截断", muted);
      if (details?.isDirectory) note(en ? "directory" : "目录", muted);
    }
    const refText = !compact && rangeText ? `${rangeText}  #${ref}` : `#${ref}`;
    const used = cells(spans);
    const refW = Bun.stringWidth(refText);
    if (used + 2 + refW <= stripW) {
      spans.push(span(" ".repeat(stripW - used - refW), "dim"));
    } else if (spans.length) {
      spans.push(span(" ", "dim"));
    }
    spans.push(span(refText, "dim"));
    return spans;
  };
  let controls = footer(false);
  if (cells(controls) > width) controls = footer(true);
  if (cells(controls) > width) controls = footer(true, true);
  row("╰ ", railTone, controls);
}
function diffLabel(spans, entry) {
  const d = entry.writeDiff;
  if (!d) return;
  if (d.created) spans.push(span(entry.en ? "  Created" : "  新建", muted));
  if (d.clipped) spans.push(span(entry.en ? "  preview" : "  预览", amber));
  else if (d.added || d.created) spans.push(span("  +" + d.added, green));
  if (d.removed) spans.push(span("  -" + d.removed, red));
  if (!d.added && !d.removed && d.eol)
    spans.push(span(d.eol > 0 ? "  +EOL" : "  -EOL", d.eol > 0 ? green : red));
}

function itemRow(entry, ref) {
  if (entry.diagnostic) {
    const failed = entry.errored || entry.card?.ink === red;
    const c = failed ? red : amber;
    return [
      span((entry.open ? "▾ #" : "▸ #") + ref + "  ", blue),
      span((failed ? "×" : "⚠") + " ", c),
      span(entry.card?.name || (entry.en ? "Diagnostics" : "诊断"), c),
      span("  " + clean(entry.card?.summary || ""), "#d7e1ed"),
    ];
  }
  const glyph = entry.error ? "×" : entry.done ? "✓" : "·";
  const c = entry.error ? red : entry.done ? green : amber;
  if (isTerminal(entry.name) || entry.extension) {
    const ink = { dim: "dim", warning: amber, error: red, muted };
    return [span((entry.open ? "▾ #" : "▸ #") + ref + "  ", blue), span(glyph + " ", c),
      ...lookSpans(entry, false).map((p) => span(p.t, ink[p.c] ?? "#d7e1ed"))];
  }
  const spans = [
    span((entry.open ? "▾ #" : "▸ #") + ref + "  ", blue),
    span(glyph + " ", c),
    span((isMcp(entry.name) ? "MCP" : entry.name) + "  ", muted),
    span(isMcp(entry.name) ? mcpName(entry) : entry.what, "#d7e1ed"),
  ];
  if (isMcp(entry.name))
    spans.push(span("  " + Object.keys(entry.args ?? {}).length + (entry.en ? " params" : " 个参数"), muted));
  if (entry.writeDiff) diffLabel(spans, entry);
  else if (entry.name === "write" && typeof entry.args?.content === "string") {
    const count = entry.args.content.length
      ? entry.args.content.split("\n").length - (entry.args.content.endsWith("\n") ? 1 : 0)
      : 0;
    spans.push(span("  " + count + (entry.en ? " lines" : " 行"), muted));
  }
  if (entry.open && entry.ms !== undefined) spans.push(span("  " + took(entry.ms), muted));
  return spans;
}
const muted = "#8b99ab",
  blue = "#84baf1",
  purple = "#c696ff",
  green = "#83cda2",
  red = "#f28580",
  amber = "#f0bb6b";
// The terminal presenter uses semantic roles. Wire clients may also
// honor the explicit RGB foreground.
const roles = new Map([
  [red, "error"],
  [green, "success"],
  [blue, "accent"],
  [amber, "warning"],
  [muted, "muted"],
  ["key", "accent"],
  ["dim", "dim"],
  ["accent", "accent"],
  ["error", "error"],
  ["success", "success"],
  ["warning", "warning"],
  ["muted", "muted"],
  ["text", "text"],
  ["strong", "strong"],
  ["gutter", "gutter"],
  ["cmd", "cmd"],
  ["flag", "flag"],
  ["str", "str"],
  ["op", "op"],
  ["border", "border"],
  ["borderMuted", "borderMuted"],
  ["borderAccent", "borderAccent"],
]);
// The look painter has a violet token for IRC notices. Native spans keep the
// explicit RGB foreground only, since themes have no such role.
const lookInk = (fg) => (fg === purple ? "notice" : roles.get(fg));
const span = (t, fg, opts?) => {
  const s = roles.get(fg);
  const out = { t, fg: typeof fg === "string" && fg.startsWith("#") ? fg : undefined, s };
  if (opts?.bg) out.bg = opts.bg;
  if (opts?.b) out.b = true;
  return out;
};

// The look rows of a folded notice/record card: its one-line heading with the
// `#N ▸` reference, followed by the painted detail rows when open. Shared by
// presenter-backed notices and painter-backed native cards.
function noticeLook(item, ref, rows) {
  const ink = lookInk(item.card.ink);
  const dot = { error: "fail", success: "done", warning: "warn", accent: "info", notice: "notice" }[ink] ?? "quiet";
  const spans = [{ t: item.card.name, c: ink }, { t: "  " + clean(item.card.summary), c: "text", give: 2 }];
  const at = item.arrivedAt;
  return {
    ...(at ? {} : { still: true }),
    rows: [{ dot, ...(at ? { at } : {}), spans, ref, open: item.open }, ...rows.map((r) => ({ native: true, spans: r }))],
  };
}

// OMP records bash/eval file effects on the parent result, not as toolCall
// messages. A write here specifically means the file did not exist before.
function recordedCreation(content) {
  const clipped = content.endsWith("\n… (truncated)");
  const fresh = content.split("\n");
  if (clipped || fresh.at(-1) === "") fresh.pop();
  return {
    created: true,
    clipped,
    added: fresh.length,
    removed: 0,
    hunks: [{ start: 0, next: 0, old: [], fresh }],
  };
}

// ---- The look: the same rows as plain data for omp-tabs-look.ts to draw.

const shellLike = (name) => ["终端", "执行"].includes(families.get(name));
const phrases = {
  终端: ["运行 # 条命令", "running # command", "ran # command"],
  执行: ["执行 # 段代码", "running # script", "ran # script"],
  读取: ["读取 # 个文件", "reading # file", "read # file"],
  搜索: ["搜索 # 次", "running # search", "ran # search"],
  写入: ["写入 # 个文件", "writing # file", "wrote # file"],
  编辑: ["编辑 # 个文件", "editing # file", "edited # file"],
  发送: ["发送 # 条消息", "sending # message", "sent # message"],
  扩展: ["调用 # 次扩展工具", "calling # extension tool", "called # extension tool"],
  MCP: ["调用 # 次 MCP 工具", "making # MCP call", "made # MCP call"],
  诊断: ["诊断 # 个文件", "diagnosing # file", "diagnosed # file"],
};
function groupSummary(items, live, en) {
  const counts = new Map();
  let diagnosticErrors = 0;
  for (const item of items) {
    const kind = item.name === "write" && !isFileWrite(item) ? "发送" : toolKind(item);
    if (!kind) continue;
    if (kind === "诊断") {
      diagnosticErrors += item.errorCount || 0;
      if (!counts.has(kind)) counts.set(kind, new Set());
      for (const key of item.fileKeys?.length ? item.fileKeys : [item.id]) counts.get(kind).add(key);
      continue;
    }
    // The same file edited twice is still one file.
    const files = kind === "写入" || kind === "编辑" || kind === "读取";
    if (!counts.has(kind)) counts.set(kind, new Set());
    counts.get(kind).add(files ? item.what : item);
  }
  const parts = [...counts].map(([kind, set]) => {
    if (kind === "终端会话") {
      const n = new Set(Array.from(set, (x) => x.terminal ?? x)).size;
      if (!en) return n + " 个终端 · " + set.size + " 次操作";
      return n + (n === 1 ? " terminal" : " terminals") + " · " + set.size + (set.size === 1 ? " action" : " actions");
    }
    let text = phrases[kind][en ? (live ? 1 : 2) : 0].replace("#", String(set.size));
    if (kind === "诊断" && diagnosticErrors > 0) text += " · " + diagnosticErrors + " error(s)";
    return en && set.size > 1 ? text.replace(/search$/, "searche") + "s" : text;
  });
  if (!en) return (live ? "正在" : "") + parts.join("，");
  const text = parts.join(", ");
  return text[0].toUpperCase() + text.slice(1);
}

const took = (ms) => (ms < 1000 ? Math.max(1, Math.round(ms)) + "ms" : elapsed(ms));

function lookSpans(entry, live) {
  if (entry.diagnostic) {
    const failed = entry.errored || entry.card?.ink === red;
    return [
      { t: entry.card?.name || (entry.en ? "Diagnostics" : "诊断"), c: failed ? "error" : "warning" },
      { t: "  " + clean(entry.card?.summary || ""), c: "text", give: 2 },
    ];
  }
  const { en } = entry;
  const intent = intentOf(entry.args);
  const running = live;
  const main = { c: running ? "strong" : "text", give: 2, ...(running ? { fx: "shine" } : {}) };
  const spans = [];
  if (elevated(entry)) {
    const refused = entry.receipt?.denied;
    spans.push({ t: refused ? (en ? "Admin requested  " : "请求管理员  ") : en ? "Admin  " : "管理员  ", c: "warning" });
  }
  if (structured(entry)) {
    const count = Object.keys(entry.args ?? {}).length;
    const kind = entry.extension ? (en ? "Extension" : "扩展") : "MCP";
    spans.push({ ...main, t: entry.extension ? clean(entry.name) : mcpName(entry) },
      { t: "  " + kind + " · " + count + (en ? " params" : " 个参数"), c: "dim", give: 1 });
  } else if (entry.name === "admin_run") {
    spans.push({ ...main, t: intent || shellName(entry) });
    if (!entry.open && entry.what !== intent) spans.push({ t: "  " + entry.what, c: "dim", give: 1 });
  } else if (sessionVerbs.has(entry.name)) {
    if (entry.terminal?.short) spans.push({ t: entry.terminal.short + "  ", c: "muted" });
    spans.push({ ...main, t: sessionVerbs.get(entry.name)[en ? 1 : 0] });
    if (!entry.open) {
      const args = entry.args ?? {};
      let sub = "";
      if (entry.name === "shell_open") sub = clean(args.command) || shellName(entry);
      if (entry.name === "shell_send") sub = sendLabel(entry);
      if (entry.name === "shell_read" && entry.receipt?.output) {
        const n = entry.receipt.output.split("\n").length;
        sub = n + (en ? " new lines" : " 行新输出");
      }
      if (entry.name === "shell_query") sub = queryLabel(entry);
      if (entry.name === "shell_watch") sub = watchLabel(entry);
      if (entry.name === "shell_resize") sub = resizeLabel(entry);
      if (sub) spans.push({ t: "  " + sub, c: "dim", give: 1 });
    }
  } else if (shellLike(entry.name)) {
    // An open command shows the whole of it below.
    if (intent && entry.what !== intent)
      spans.push({ ...main, t: intent }, ...(entry.open ? [] : [{ t: "  " + entry.what, c: "dim", give: 1 }]));
    else spans.push({ ...main, t: entry.what });
  } else {
    const kind = families.get(entry.name);
    const verb = en ? { 搜索: "Search", 读取: "Read", 写入: "Write", 编辑: "Edit" }[kind] : kind;
    spans.push({ t: (entry.name === "write" && !isFileWrite(entry) ? (en ? "Send" : "发送") : verb) + " ", c: "muted" }, { ...main, t: entry.what });
  }
  if (entry.writeDiff) {
    const plain = [];
    diffLabel(plain, entry);
    for (const p of plain) spans.push({ t: p.t, c: p.s ?? "muted", optional: true });
  }
  if (!entry.done) {
    if (live && entry.startedAt) spans.push({ t: "  ", c: "warning", fx: "clock", since: entry.startedAt });
  } else {
    if (entry.error) spans.push({ t: "  " + (entry.receipt?.status || (en ? "failed" : "失败")), c: "error" });
    else if (entry.receipt?.note && entry.name !== "shell_close" && !entry.open)
      spans.push({ t: "  " + entry.receipt.note, c: "muted", give: 1 });
    if (entry.ms >= 1000 || (entry.open && entry.ms !== undefined))
      spans.push({ t: "  " + took(entry.ms), c: "dim", optional: true });
  }
  return spans;
}

// The last lines a command printed, or the ones that say why it failed.
function lastLines(entry, limit) {
  if (privateInput(entry) || (!entry.error && !shellLike(entry.name) && !entry.extension && !sessionVerbs.has(entry.name))) return [];
  const text = entry.receipt ? entry.receipt.cleanup || entry.receipt.output :
    textParts(entry.done ? entry.result : (entry.partial ?? entry.result)).join("\n");
  // Only the end can show. Never walk megabytes of output for two rows.
  const all = formatText(text.slice(-8192)).split("\n").map((l) => l.trim()).filter(Boolean);
  // OMP appends notes for the model. They matter only when nothing else was printed.
  const own = all.filter((l) => !/^\[(?:took|exit code|ended by|exited|wall time)\b[^\]]*\]$/i.test(l));
  const lines = own.length || !entry.error ? own : all;
  if (entry.error) {
    const told = lines.filter((l) => trouble.test(l));
    if (told.length) return told.slice(-limit);
  }
  return lines.slice(-limit);
}

/**
 * Rows for one group. `group.current` marks the newest one: it is tinted and
 * moves while something in it runs. `group.auto` says it is open by itself,
 * until the user closes it. Everything else is one gray line until opened.
 */
export function groupLook(group, en, height = process.stdout.rows || 30, held = false) {
  const { items, auto, current } = group;
  const all = group.drafts?.length ? [...items, ...group.drafts] : items;
  const rows = [];
  const room = Math.max(8, Math.floor(height * 0.45));
  // A restored call may have no result, because its session ended first.
  const active = (x) => Boolean(x.draft) || (!x.done && !group.ended && (current || !!x.startedAt));
  const running = all.some(active);
  const doneAt = running ? undefined : Math.max(...all.map((x) => x.settledAt ?? 0)) || undefined;
  // Quieter than its text, so old groups recede.
  const recede = (spans) => (current ? spans : spans.map((p) => (p.c === "text" ? { ...p, c: "muted" } : p)));
  const output = (entry, lead) => {
    if (entry.diagnostic || entry.open || !(current || entry.error) || (held && active(entry))) return;
    if (!appearance.outputPreview) return;
    const lines = lastLines(entry, appearance.outputPreview);
    for (const [i, line] of lines.entries())
      rows.push({
        spans: [
          { t: lead + (i ? "  " : "⎿ "), c: "dim" },
          { t: line, c: appearance.highlightFailures && entry.error && (trouble.test(line) || !lines.some((l) => trouble.test(l))) ? "error" : "muted", give: 2 },
        ],
      });
  };
  const details = (entry, ref, lead) => {
    if (!entry.open) return;
    const native = [];
    paintDetails(native, entry, ref, en, lead, 2, rows.length);
    for (const spans of native) rows.push({ native: true, spans });
  };
  const state = (entry, busy = "run") => (active(entry) ? busy : entry.error ? "fail" : entry.done ? "done" : "quiet");
  if (all.length === 1) {
    const [item] = all;
    if (item.draft) {
      rows.push({ dot: "run", spans: lookSpans(item, true) });
    } else {
      const dot = current || running ? state(item) : item.open ? (item.error ? "fail" : "quiet") : undefined;
      rows.push({ dot, at: current ? item.settledAt : undefined, spans: recede(lookSpans(item, active(item))), ref: group.seq + ".1", open: item.open });
      if (current) output(item, "");
      details(item, group.seq + ".1");
    }
  } else {
    const open = group.open || auto;
    const failures = all.filter((x) => x.error);
    const failed = failures.length;
    const spans = [
      { t: groupSummary(all, running, en), c: current ? "strong" : "muted", give: 2, ...(current && running ? { fx: "shine" } : current ? { b: true } : {}) },
    ];
    // Manual expansion shows everything. Automatic expansion keeps open
    // details in view and flags any elevated calls hidden above them.
    const recent = Math.max(0, all.length - Math.max(3, Math.min(6, room - 5)));
    const firstOpen = all.findIndex((item) => item.open);
    const from = group.open ? 0 : firstOpen < 0 ? recent : Math.min(recent, firstOpen);
    if (all.slice(0, open ? from : all.length).some(elevated))
      spans.push({ t: en ? " · Admin requested" : " · 含管理员请求", c: "warning" });
    if (failed) {
      const reason = failed === 1 && failures[0].receipt?.status;
      spans.push({ t: " · " + (reason ? (en ? "1 " : "1 项") + reason : failed + (en ? " failed" : " 条失败")), c: "error" });
    }
    const files = all.filter((x) => x.name === "edit" || isFileWrite(x));
    if (files.length === 1) {
      spans.push({ t: "  " + clean(files[0].what, 34), c: "dim", give: 1 });
      const plain = [];
      diffLabel(plain, files[0]);
      for (const p of plain) spans.push({ t: p.t, c: p.s ?? "muted", optional: true });
    }
    const since = Math.min(...all.map((x) => x.startedAt ?? Infinity));
    if (running && since < Infinity) spans.push({ t: "  ", c: "muted", fx: "clock", since });
    const lastTool = all.filter((x) => !x.diagnostic).at(-1) ?? all.at(-1);
    rows.push({
      dot: running ? "run" : current ? state(lastTool) : open ? "quiet" : undefined,
      at: current ? doneAt : undefined,
      spans,
      ref: group.seq !== undefined ? String(group.seq) : undefined,
      open,
    });
    if (open) {
      if (from) rows.push({ spans: [{ t: "├ " + (en ? from + " earlier" : "前面还有 " + from + " 项"), c: "dim" }] });
      for (let i = from; i < all.length; i++) {
        const entry = all[i],
          end = i === all.length - 1,
          ref = entry.draft || group.seq === undefined ? undefined : group.seq + "." + (i + 1);
        rows.push({
          spans: [
            { t: end ? "└ " : "├ ", c: "dim" },
            {
              t: "",
              fx: "dot",
              state: entry.diagnostic ? (entry.errored ? "fail" : "warn") : state(entry, "work"),
              at: current && !entry.diagnostic ? entry.settledAt : undefined,
            },
            { t: " ", c: "dim" },
            ...recede(lookSpans(entry, active(entry))),
          ],
          ref,
          open: entry.open,
        });
        if (!entry.draft && !entry.diagnostic && (entry.error || active(entry) || end)) output(entry, end ? "    " : "│   ");
        if (!entry.draft) details(entry, ref, end ? "    " : "  │ ");
      }
    }
  }
  // OMP moves a settled block into scrollback once it no longer fits, and a
  // row that changes there makes it draw the whole history again. The group
  // belongs to its first call. Hold still when that one is settled and the
  // group is tall, or has other rows under it, or its run is over.
  const pinned = !!current && Boolean(items[0]?.done) && (group.buried || rows.length > room);
  // The output of a running command changes too. Leave it out as well.
  if (pinned && running && !held) return groupLook(group, en, height, true);
  group.held = held || pinned;
  const still = !current || group.ended || group.held;
  return { rows, ...(current ? { band: true } : {}), ...(running && current ? { live: true } : {}), ...(still ? { still: true } : {}) };
}

async function copyDetailText(text) {
  const { copyToClipboard } = await import("@oh-my-pi/pi-natives/clipboard");
  await copyToClipboard(text);
}

export function installFolds(pi, lang = process.env.OMP_TABS_LANG, copyText = copyDetailText, attach = attachLook, wrap = wrapPainter, options = {}) {
  const en = lang === "en";
  const formatParty = typeof options?.formatParty === "function" ? options.formatParty : undefined;
  const terminals = terminalHistory();
  function toolInfo(name) {
    if (!tools) {
      try {
        tools = new Map((pi.getAllTools?.() ?? []).map(({ name, mcpServerName, mcpToolName, sourceInfo }) =>
          [name, { mcpServerName, mcpToolName, source: sourceInfo?.source }]));
      } catch {
        return; // No registry during early startup. Leave unknown tools native.
      }
    }
    return tools.get(name);
  }
  const supported = (name, args) => {
    if (hiddenTools[name]) return false;
    if (isNativeWrite(name, args)) return false;
    return families.has(name) || isMcp(name) ||
      (name !== "ask" && !recordTools.has(name) && toolInfo(name)?.source === "extension");
  };
  const category = (entry) => {
    const key = toolKind(entry);
    if (key === "MCP") return key;
    return en
      ? { 终端: "Shell", 终端会话: "Terminal", 扩展: "Extension", 搜索: "Search", 读取: "Read", 执行: "Run", 写入: "Write", 编辑: "Edit", 诊断: "Diagnostics" }[key]
      : key;
  };
  const calls = new Map(),
    records = new Map(),
    // Late diagnostics attached to their mutation's fold group, keyed by
    // message identity, and restored hints captured while load() replays.
    diagItems = new Map(),
    diagHints = new Map(),
    todoErrors = new Set(),
    groups = new Map(),
    notices = new Map(),
    painted = new Map(),
    fileCards = new Set(),
    seenIds = new Set(),
    scheduledIncoming = new Set(),
    incomingTimers = new Set(),
    incomingWidgets = new Map(),
    incomingPending = new Map(),
    historicalIncoming = new Set(),
    // Calls that started before their reply's message_end confirmed them.
    early = new Set(),
    // Standalone cards already placed by message_end in this run.
    standalone = new Set(),
    noticeKeys = new WeakMap();
  let last,
    // Draft calls already streaming into the run when a visible rule notice
    // was drawn; they finish placing in that run before the next one starts.
    ruleSplit,
    lastCompaction = "",
    serial = 0,
    noticeSerial = 0,
    incomingPollTimer,
    run = 0,
    owner,
    look, // the painters, once they are attached
    paintRevision, // reactive signal OMP's painter cache re-reads on toggle
    replayRevision, // bumps presenter canaries so OMP replays retired history
    front, // the newest group: open by itself until something follows it
    busy = false, // a run is under way
    replied, // timestamp of the last reply that ended
    timer,
    nativeExpanded = false,
    loaded = false, // load() rebuilt the calls for this session
    loading = false, // suppress per-item refresh() while load() replays branch
    unlistenInput,
    restorePainters;
  // #group.position is a display label. File effects, retries and splitAt
  // can move a command after the launcher has already selected it. Share
  // only opaque numbers with the launcher, never arguments or call IDs.
  let epoch = "", slot = 0, indexDirty = false;
  const slots = new WeakMap();
  function publishIndex() {
    if (!indexDirty || !owner || !options.publishIndex) return;
    const refs = {};
    for (const group of groups.values()) {
      for (const [i, item] of group.items.entries()) {
        if (!slots.has(item)) slots.set(item, ++slot);
        refs[group.seq + "." + (i + 1)] = slots.get(item);
      }
    }
    try {
      options.publishIndex({ v: 1, epoch, native: nativeExpanded, refs });
      indexDirty = false;
    } catch {
      // Retry from the host poll if the atomic replace raced a reader.
    }
  }
  function indexChanged() {
    if (indexDirty || !options.publishIndex) return;
    indexDirty = true;
    queueMicrotask(publishIndex);
  }
  const expandKey = /\x0f|\x1b\[(?:111|79);(?:5|6|13|14)(?::[12])?u|\x1b\[79;\d+;\d+;1;[^_]*_/;
  function syncExpanded() {
    if (!owner?.ui?.getToolsExpanded) return;
    const next = Boolean(owner.ui.getToolsExpanded());
    if (next === nativeExpanded) return;
    nativeExpanded = next;
    indexChanged();
    clearTimeout(timer);
    timer = undefined;
    dirty.clear();
    dirtyIds.clear();
    wakePainted();
    const ids = new Set(seenIds);
    for (const id of calls.keys()) ids.add(id);
    for (const id of fileCards) ids.add(id);
    for (const item of records.values()) if (item.id) ids.add(item.id);
    for (const item of calls.values()) if (item.hasFileCards) ids.add(item.id + ":changes");
    if (ids.size) owner.ui.refreshTranscript([...ids]);
  }
  const draftIndex = new Map(); // id -> { group, entry }
  const dirty = new Set();
  const dirtyIds = new Set();
  let pendingGroup; // ephemeral draft group when no real `last` group hosts streaming calls
  let streamingText = false;
  const owns = (group) => (typeof group.seq === "number" ? groups : notices).get(group.seq) === group;
  let pending = new Set(),
    claimed = new Set(),
    writeTimer,
    tools;
  function queueWrite(item, delay = 35) {
    if (
      !isFileWrite(item) ||
      item.error ||
      item.writeDiff ||
      !owner?.sessionManager.getArtifactsDir ||
      hasText(item.result?.details?.diff) ||
      typeof item.args?.content !== "string"
    )
      return;
    pending.add(item);
    writeTimer ??= setTimeout(async () => {
      writeTimer = undefined;
      const batch = pending,
        session = owner;
      pending = new Set();
      const sm = session.sessionManager;
      try {
        const found = await readWriteDiffs(
          sm.getArtifactsDir(),
          sm.getCwd?.() || process.cwd(),
          session.agent.id,
          batch,
          claimed
        );
        for (const entry of batch) {
          // A replay may have reset the call while this lookup was running.
          if (calls.get(entry.id) !== entry || !entry.done || entry.error || entry.writeDiff) continue;
          if (found.has(entry)) {
            entry.writeDiff = found.get(entry);
            entry.cache = undefined;
            entry.offset = 0;
            refresh(entry.group);
          } else if (Date.now() - entry.at < 3000 && (entry.retries ?? 0) < 3) {
            // OMP queues journal writes; a result may precede its blob.
            entry.retries = (entry.retries ?? 0) + 1;
            queueWrite(entry, 100 * entry.retries ** 2);
          }
        }
      } catch {
        /* Keep the plain write card when storage is unavailable. */
      }
    }, delay);
    writeTimer.unref?.();
  }
  function scheduleFlush() {
    timer ??= setTimeout(() => {
      timer = undefined;
      const ids = new Set(dirtyIds);
      dirtyIds.clear();
      for (const g of dirty) {
        if (g.items?.length) {
          for (const item of g.items) {
            // Painter-backed cards have no presenter id; wake their next paint.
            if (item.painted) {
              try {
                item.wake?.();
              } catch {}
              schedulePaintedReplay(item);
              continue;
            }
            ids.add(item.id);
            if (item.hasFileCards) ids.add(item.id + ":changes");
          }
        } else if (g.drafts?.length) {
          ids.add(g.drafts[0].id);
        }
      }
      dirty.clear();
      if (ids.size) owner?.ui.refreshTranscript([...ids]);
    }, 20);
  }
  function refresh(group) {
    if (loading || !owner || (!group?.items?.length && !group?.drafts?.length) || nativeExpanded) return;
    dirty.add(group);
    scheduleFlush();
  }
  function refreshIds(ids) {
    if (loading || !owner || !ids?.length || nativeExpanded) return;
    for (const id of ids) dirtyIds.add(id);
    scheduleFlush();
  }
  function draftFields(name, args) {
    const a = args && typeof args === "object" ? args : {};
    const w = what(name, a);
    const extension = !families.has(name) && !isMcp(name);
    const info = isMcp(name) ? toolInfo(name) : undefined;
    let terminal;
    if (name === "shell_open") terminal = { admin: a.admin === true };
    else if (sessionVerbs.has(name)) terminal = terminals.lookup(a.id);
    const temp = { name, args: a, en, what: w, extension, info, terminal };
    let sub = "";
    if (name === "shell_open") sub = clean(a.command) || shellName(temp);
    else if (name === "shell_send") sub = sendLabel(temp);
    else if (name === "shell_query") sub = queryLabel(temp);
    else if (name === "shell_watch") sub = watchLabel(temp);
    else if (name === "shell_resize") sub = resizeLabel(temp);
    const sig = JSON.stringify([name, w, intentOf(a), terminal?.short ?? "", terminal?.admin ? "1" : "", structured(temp) ? Object.keys(a).length : "", sub]);
    return { args: a, what: w, extension, info, terminal, sig };
  }
  function canJoinLast(name, args) {
    if (maybeNativeWrite(name, args) || streamingText) return false;
    if (!last || !last.items.length || front !== last) return false;
    if (last.held || last.buried || last.ended) return false;
    const tail = last.items.at(-1);
    if (endsRun(tail) && !early.has(tail.owner ?? tail)) return false;
    return true;
  }
  function detachDraft(id, doRefresh = true) {
    const rec = draftIndex.get(id);
    if (!rec) return undefined;
    draftIndex.delete(id);
    if (rec.group.drafts) {
      const idx = rec.group.drafts.indexOf(rec.entry);
      if (idx >= 0) rec.group.drafts.splice(idx, 1);
    }
    if (rec.group === pendingGroup && !rec.group.drafts?.length) pendingGroup = undefined;
    if (doRefresh) {
      if (!rec.group.pending) refresh(rec.group);
      else if (rec.group.drafts?.length) {
        if (rec.group.ownerId === id) {
          rec.group.ownerId = rec.group.drafts[0].id;
          refreshIds([id, rec.group.ownerId]);
        }
        refresh(rec.group);
      }
    }
    return rec;
  }
  function clearDrafts(doRefresh = true) {
    pendingGroup = undefined;
    if (!draftIndex.size) return;
    const ids = [];
    const affected = new Set();
    for (const [id, rec] of draftIndex) {
      ids.push(id);
      if (rec.group.drafts) {
        const idx = rec.group.drafts.indexOf(rec.entry);
        if (idx >= 0) rec.group.drafts.splice(idx, 1);
      }
      if (!rec.group.pending) affected.add(rec.group);
    }
    draftIndex.clear();
    if (doRefresh) {
      for (const g of affected) refresh(g);
      refreshIds(ids);
    }
  }
  function wakePainted() {
    try {
      paintRevision?.bump?.();
    } catch {}
    for (const item of painted.values()) {
      try {
        item.wake?.();
      } catch {}
    }
  }
  // A retired painter or grouped read can miss its normal refresh. If its
  // rows are still cached after the wake, trigger a transcript replay.
  function schedulePaintedReplay(item) {
    if (!replayRevision) return;
    const paints = item.paints ?? 0;
    clearTimeout(item.repaintCheck);
    item.repaintCheck = setTimeout(() => {
      item.repaintCheck = undefined;
      if ((item.paints ?? 0) !== paints || !owns(item.group) || nativeExpanded) return;
      try {
        replayRevision.bump();
      } catch {}
    }, 90);
    item.repaintCheck.unref?.();
  }
  // One card per `#N` group: the same notices map, noticeSerial and toggle
  // actions serve both presenter-backed notices and painter-backed native
  // cards (IRC, compaction/branch summaries, handoff context).
  function paintedItem(entry) {
    let item = painted.get(entry.key);
    if (!item) {
      const group = { seq: "N" + ++noticeSerial, items: [], open: false };
      item = { painted: true, key: entry.key, group, offset: 0, open: false, card: entry.card, name: entry.card.name, arrivedAt: loaded ? Date.now() : undefined };
      group.items.push(item);
      notices.set(group.seq, group);
      painted.set(entry.key, item);
    } else {
      if (entry.card.summary !== item.card?.summary || entry.card.ink !== item.card?.ink || entry.card.name !== item.card?.name)
        item.cache = undefined;
      item.card = entry.card;
      item.name = entry.card.name;
    }
    return item;
  }
  function paintPainted(entry, cx, native) {
    if (nativeExpanded || !look?.labels || !cx || !(cx.width > 0)) return native ?? { rows: [] };
    const item = paintedItem(entry);
    item.paints = (item.paints ?? 0) + 1;
    const ref = item.group.seq;
    const rows = [];
    if (item.open) paintDetails(rows, item, ref, en, "", 0, 1);
    const lookRows = noticeLook(item, ref, rows);
    // OMP caches a painter's rows in a reactive memo and re-runs the painter
    // only when a signal it read changes. Static cards never read the clock,
    // so a clock tick cannot wake them; reading our revision signal subscribes
    // this card to the wake below. paintRows still reads the clock while moving.
    const wall = Date.now();
    const now = typeof cx.now === "function" ? (fast) => cx.now(fast) : undefined;
    if (paintRevision) {
      paintRevision.read();
      item.wake = paintRevision.bump;
    } else {
      try {
        if (now) item.wake = () => now(true);
      } catch {}
    }
    const out = paintRows(
      lookRows,
      cx.width,
      cx.theme,
      now ?? (() => wall),
      wall,
      cx.reduceMotion ? "off" : appearance.motion,
    );
    const truncate = paintLabel.truncate;
    const rowsOut = truncate ? out.map((row) => truncate(row, cx.width)) : out;
    return { ...(native && typeof native === "object" ? native : {}), rows: rowsOut };
  }
  const ircPaintApply = (next, node, cx) => {
    const native = next(node, cx);
    try {
      const props = node?.props?.() ?? {};
      const raw = props.term?.message;
      if (isIncomingPersistMode(raw?.mode)) return { ...(native && typeof native === "object" ? native : {}), rows: [] };
      const entry = ircPaintedCard(raw, en, formatParty);
      if (entry) {
        if (raw?.kind === "incoming") {
          const message = paintedIncomingMessage(raw);
          if (!historicalIncoming.has(incomingKey(message))) persistIncoming(message, owner);
        }
        return paintPainted(entry, cx, native);
      }
    } catch {
      /* keep the native card if its props don't match */
    }
    return native;
  };
  function paintedIncomingMessage(raw) {
    const details = {
      from: raw?.from ?? "",
      message: String(raw?.body ?? ""),
      ...(raw?.replyTo ? { replyTo: true } : {}),
      ...(raw?.pool ? { pool: raw.pool } : {}),
      ...(raw?.mode ? { mode: raw.mode } : {}),
    };
    return {
      role: "custom",
      customType: "irc:incoming",
      content: "",
      display: true,
      details,
      attribution: "agent",
      timestamp: Number(raw?.timestamp) || Date.now(),
    };
  }
  const sectionPaintApply = (role) => (next, node, cx) => {
    const native = next(node, cx);
    try {
      const props = node?.props?.() ?? {};
      const raw = props.term;
      const term = typeof raw === "function" ? raw() : raw;
      const entry = sectionPaintedCard(role, term, en);
      if (entry) {
        if (role === "omp.compaction") lastCompaction = typeof term?.label === "string" ? term.label : "";
        return paintPainted(entry, cx, native);
      }
    } catch {
      /* keep the native section if its props don't match */
    }
    return native;
  };
  const statusPaintApply = (next, node, cx) => {
    const native = next(node, cx);
    try {
      const raw = node?.props?.()?.term;
      const term = typeof raw === "function" ? raw() : raw;
      if (redundantCompactionStatus(lastCompaction, term?.message) || compactionStatusLabel(term?.message))
        return { ...native, rows: [] };
    } catch {
      /* keep the native status line */
    }
    return native;
  };
  // OMP paints the image parts of read results inside the assistant message
  // block (as `[Image: image/png]` without a graphics protocol), apart from
  // the read call's own block. While a fold group owns a read call, remove
  // those image children so collapsing the group hides them in order; the
  // expanded group already lists each read call in sequence, and Ctrl+O still
  // opens OMP's native transcript with the pictures.
  const withChildren = (node, children) =>
    Object.create(node, { children: { value: () => children, configurable: true } });
  const foldedRead = (id) => {
    if (nativeExpanded) return false;
    const entry = calls.get(id);
    return !!entry && entry.name === "read";
  };
  const readMediaKey = (key) => {
    if (typeof key !== "string" || !key) return false;
    const direct = /^r(.+):\d+$/.exec(key);
    if (direct && foldedRead(direct[1])) return true;
    const indexed = /^(.+):\d+$/.exec(key);
    if (indexed && foldedRead(indexed[1])) return true;
    return foldedRead(key);
  };
  const stripReadMedia = (node) => {
    try {
      if (!node) return node;
      if (node.kind === "image" || node.kind === "media" || node.kind === "attachment")
        return readMediaKey(node.key?.()) ? null : node;
      if (node.kind !== "row" && node.kind !== "col") return node;
      const children = node.children?.();
      if (!Array.isArray(children) || !children.length) return node;
      let changed = false;
      const kept = [];
      for (const child of children) {
        const next = stripReadMedia(child);
        if (next !== child) changed = true;
        if (next) kept.push(next);
      }
      if (!changed) return node;
      return kept.length ? withChildren(node, kept) : null;
    } catch {
      return node;
    }
  };
  const assistantMediaChild = (child) => {
    try {
      if (child?.kind === "image" && readMediaKey(child.key?.())) return null;
      const role = child?.props?.()?.role;
      if (typeof role === "string" && role.startsWith("omp.reads")) return stripReadMedia(child);
      return child;
    } catch {
      return child;
    }
  };
  const assistantMediaApply = (next, node, cx) => {
    let target = node;
    try {
      if (!nativeExpanded && node && typeof node.children === "function") {
        paintRevision?.read?.();
        const children = node.children();
        if (Array.isArray(children) && children.length) {
          let changed = false;
          const kept = [];
          for (const child of children) {
            const nextChild = assistantMediaChild(child);
            if (nextChild !== child) changed = true;
            if (nextChild) kept.push(nextChild);
          }
          if (changed) target = withChildren(node, kept);
        }
      }
    } catch {
      /* keep the native assistant block */
    }
    return next(target, cx);
  };
  async function attachPainted() {
    if (!paintRevision) {
      try {
        // Lazy attach-time load keeps non-TUI runs and unit tests free of an eager pi-tui import.
        const reactive = options.reactive ?? (await import("@oh-my-pi/pi-tui"));
        const revision = reactive.signal(0);
        const replay = reactive.signal(0);
        paintRevision = {
          read: () => revision(),
          bump: () => { revision.set(revision.peek() + 1); },
        };
        replayRevision = {
          read: () => replay(),
          bump: () => { replay.set(replay.peek() + 1); },
        };
      } catch {
        /* older hosts fall back to the clock tick */
      }
    }
    const off = [];
    const add = async (register) => {
      try {
        const undo = await register();
        if (typeof undo === "function") off.push(undo);
      } catch {
        /* role painter missing on this OMP version */
      }
    };
    await add(() => wrap("card", "omp.irc", ircPaintApply, { prefix: true, probe: "omp.irc.incoming" }));
    // Compaction, handoff and branch summaries are section cards in OMP.
    for (const role of ["omp.compaction", "omp.branch", "omp.handoff"]) {
      await add(() => wrap("section", role, sectionPaintApply(role)));
    }
    // OMP shows the compaction completion as a dock status line right below
    // the summary card. When it only repeats that card, fold it away.
    for (const kind of ["col", "toast"]) await add(() => wrap(kind, "omp.toast.status", statusPaintApply));
    for (const role of ["omp.assistant", "omp.assistant.rewound"])
      await add(() => wrap("col", role, assistantMediaApply));
    return () => {
      for (const undo of off.splice(0)) {
        try {
          undo();
        } catch {}
      }
    };
  }
  // Only live work opens by itself. Restored groups start as one line.
  function bringUp(group) {
    if (front === group) return;
    settleFront();
    if (!look?.labels) return;
    front = group;
    group.current = true;
    group.auto = appearance.liveGroup === "auto";
    refresh(group);
  }
  function settleFront() {
    const group = front;
    front = undefined;
    if (!group) return;
    // Details the user opened stay open.
    if (group.auto && group.items.length > 1 && group.items.some((x) => x.open)) group.open = true;
    group.auto = group.current = false;
    refresh(group);
  }
  // End a run only when OMP omits file-change cards and emits a native summary
  // block below the command, so later commands stay below that native block.
  // Ordinary write/edit calls and embedded derived file cards stay in the
  // current group so edit-and-test loops fold into one row.
  function endsRun(tail) {
    const owner = tail?.owner ?? tail;
    return !!owner?.done && !!owner.result?.details?.changesOmitted;
  }
  function breakRun() {
    last = undefined;
    ruleSplit = undefined;
  }
  function add(id, name, args, started = false) {
    // A hidden call never enters a group, splits a run or buries the live group.
    if (hiddenTools[name]) return;
    if (!id || !supported(name, args)) {
      // A late start for a card such as Todo must not split the commands
      // that followed that card in the same assistant message a second time.
      if (started && standalone.has(id)) return;
      if (id && !started && !loading) standalone.add(id);
      if (id) detachDraft(id, true);
      pendingGroup = undefined;
      breakRun();
      // Its card goes below the newest group.
      if (front && !front.buried) {
        front.buried = true;
        refresh(front);
      }
      return;
    }
    if (calls.has(id)) return;
    const prevRec = detachDraft(id, false);
    if (ruleSplit) {
      if (ruleSplit.group !== last) ruleSplit = undefined;
      else if (!ruleSplit.ids.has(id)) {
        // A call that was not streaming when the notice was drawn belongs
        // below the notice.
        ruleSplit = undefined;
        last = undefined;
      }
    }
    // A change that settled while its own reply still streamed does not end
    // the run: the restored transcript reads the whole reply before any result.
    const tail = last?.items.at(-1);
    if (endsRun(tail) && !early.has(tail.owner ?? tail)) breakRun();
    if (!last) {
      last = { seq: ++serial, items: [], open: false };
      groups.set(last.seq, last);
    }
    if (prevRec?.group?.pending && prevRec.group.drafts?.length > 0 && last.items.length === 0) {
      const siblings = prevRec.group.drafts.splice(0);
      (last.drafts ??= []).push(...siblings);
      for (const s of siblings) draftIndex.set(s.id, { group: last, entry: s });
      if (pendingGroup === prevRec.group) pendingGroup = undefined;
      if (prevRec.group.ownerId && prevRec.group.ownerId !== id) refreshIds([prevRec.group.ownerId]);
    } else if (prevRec) {
      if (prevRec.group === pendingGroup && !prevRec.group.drafts?.length) pendingGroup = undefined;
      if (prevRec.group !== last) {
        if (!prevRec.group.pending) refresh(prevRec.group);
        else if (prevRec.group.drafts?.length) {
          prevRec.group.ownerId = prevRec.group.drafts[0].id;
          refresh(prevRec.group);
        }
      }
    }
    const item = {
      id,
      name,
      args,
      en,
      what: what(name, args),
      group: last,
      done: false,
      error: false,
      open: false,
      offset: 0,
    };
    if (isMcp(name)) item.info = toolInfo(name);
    else if (!families.has(name)) item.extension = true;
    terminals.bind(item);
    if (last.items.length === 1 && last.items[0].open) last.open = true;
    last.items.push(item);
    indexChanged();
    calls.set(id, item);
    if (name === "read" && !loading) {
      try {
        paintRevision?.bump?.();
      } catch {}
    }
    if (started) {
      early.add(item);
      bringUp(last);
    }
    refresh(last);
    if (ruleSplit?.group === last) {
      ruleSplit.ids.delete(id);
      if (!ruleSplit.ids.size) {
        ruleSplit = undefined;
        last = undefined;
      }
    }
  }

  // Move an item, and everything after it in its run, into a new run. Only
  // the newest run may be split, so no group number ever changes.
  function splitAt(item) {
    const group = item.group,
      at = group.items.indexOf(item);
    if (at <= 0 || group.seq !== serial) return;
    const moved = group.items.splice(at);
    indexChanged();
    last = { seq: ++serial, items: moved, open: false };
    groups.set(last.seq, last);
    for (const entry of moved) entry.group = last;
    if (group.drafts?.length) {
      last.drafts = group.drafts.splice(0);
      for (const d of last.drafts) draftIndex.set(d.id, { group: last, entry: d });
    }
    if (front === group) bringUp(last);
    refresh(group);
    refresh(last);
  }

  // /retry and --restore run a failed batch again under the same call ids.
  // OMP replaces the old card with a new one at the bottom, so the call
  // leaves its old run unless it already starts the newest one.
  function replay(item) {
    indexChanged();
    const old = item.group;
    if (item.hasFileCards) {
      old.items.splice(old.items.indexOf(item) + 1, old.items.filter((x) => x.owner === item).length);
      item.hasFileCards = false;
    }
    pending.delete(item);
    Object.assign(item, {
      done: false,
      error: false,
      result: undefined,
      ms: undefined,
      at: undefined,
      partial: undefined,
      settledAt: undefined,
      retries: 0,
      receipt: undefined,
      terminal: undefined,
      raw: false,
      reveal: false,
      full: false,
      writeDiff: undefined,
      cache: undefined,
      offset: 0,
      copyStatus: undefined,
    });
    if (last === old || (!last && old.seq === serial && old.items[0] === item)) {
      last = old;
      old.ended = old.buried = false;
      bringUp(old);
      refresh(old);
      return;
    }
    old.items.splice(old.items.indexOf(item), 1);
    refresh(old);
    if (last?.seq === serial) {
      if (last.items.length === 1 && last.items[0].open) last.open = true;
      last.items.push(item);
    } else {
      last = { seq: ++serial, items: [item], open: false };
      groups.set(last.seq, last);
    }
    item.group = last;
    bringUp(last);
    refresh(last);
  }

  // OMP emits separate native blocks derived from a tool call's result
  // (`<callId>:change:<n>` and `<callId>:changes` for bash/eval file changes).
  // They are represented inside the fold group already.
  function derivedBlock(id) {
    const m = /^(.+):(?:change:\d+|changes)$/.exec(id);
    return !!m && (calls.has(m[1]) || fileCards.has(id));
  }
  function placeFileCards(item) {
    if (item.hasFileCards || (item.name !== "bash" && item.name !== "eval")) return;
    const changes = item.result?.details?.changes;
    if (!Array.isArray(changes) || !changes.length) return;
    const group = item.group;
    const cards = [];
    for (const [index, change] of changes.entries()) {
      const name = change?.tool,
        args = change?.args;
      if ((name !== "write" && name !== "edit") || !args || typeof args !== "object" || Array.isArray(args))
        continue;
      const id = item.id + ":change:" + index;
      const card = {
        id,
        owner: item,
        name,
        args,
        en,
        group,
        what: what(name, args),
        done: true,
        error: false,
        open: false,
        offset: 0,
        result: { content: [], details: change.inner },
        writeDiff:
          name === "write" && typeof args.content === "string" ? recordedCreation(args.content) : undefined,
      };
      cards.push(card);
      fileCards.add(id);
    }
    if (!cards.length) return;
    // The native transcript emits either individual :change:N blocks or
    // a single :changes block. Suppress only copies we already represent.
    item.hasFileCards = true;
    fileCards.add(item.id + ":changes");
    if (group.items.length === 1 && item.open) group.open = true;
    group.items.splice(group.items.indexOf(item) + 1, 0, ...cards);
    indexChanged();
    refresh(group);
  }

  // OMP can ask for a row with its result before the tool's end event comes.
  function settle(item) {
    if (item.start !== undefined && !item.done) {
      item.ms = Math.max(0, performance.now() - item.start);
      item.settledAt = Date.now();
    }
    item.partial = undefined;
    item.done = true;
  }
  function applyResult(item, result, failed) {
    settle(item);
    item.result = mergeResult(item.result, result);
    item.error = !!(failed || item.result?.isError || item.result?.details?.isError);
    if (isTerminal(item.name)) item.receipt = readReceipt(item, textParts(item.result).join("\n"), terminals);
    placeFileCards(item);
    item.cache = undefined;
    item.seek = item.open && item.error && shellLike(item.name);
  }
  function finish(id, result, failed, at = Date.now()) {
    const item = calls.get(id);
    if (!item) return;
    applyResult(item, result, failed);
    item.at = at;
    if (item.error) item.writeDiff = undefined;
    queueWrite(item);
    if (
      item.name === "edit" &&
      (!item.what || item.what === "edit" || item.what === clean(item.args?.intent)) &&
      hasText(item.result?.details?.path)
    )
      item.what = clean(item.result.details.path);
    item.cache = undefined;
    refresh(item.group);
  }
  // Start a run at this reply. Tools that started before the reply ended may
  // already have joined the previous run; move them out while that run is
  // still the newest, so no group number changes.
  function startRun(m) {
    const first = m.content.find((part) => part.type === "toolCall" && calls.has(part.id));
    if (!first) {
      breakRun();
      return;
    }
    splitAt(calls.get(first.id));
  }
  function message(m) {
    if (!m) return;
    if (m.role === "toolResult") {
      finish(m.toolCallId, m, m.isError, m.timestamp);
      return;
    }
    if (m.role !== "assistant" || !Array.isArray(m.content)) {
      // OMP draws nothing for a hidden custom message (a mid-run reminder,
      // an injected rule) or a developer-role rule reminder, live or
      // restored, so neither separates commands.
      if ((m.role === "custom" || m.role === "hookMessage") && !m.display) return;
      if (m.role === "developer" || m.role === "system") return;
      // Late diagnostics join the group that caused them (or fall back to a
      // notice); the presenter decides, so they never split a run here.
      if (m.role === "custom" && m.customType === "lsp-late-diagnostic") return;
      breakRun();
      return;
    }
    if (requestNoted(m)) startRun(m);
    // Calls that started while this reply streamed were placed before its
    // text was known. Apply the boundaries the restored transcript applies.
    let split = false;
    for (const part of m.content) {
      if (part.type === "text" && part.text?.trim()) {
        breakRun();
        split = true;
      }
      if (part.type !== "toolCall") continue;
      const placed = calls.get(part.id);
      if (placed && early.has(placed)) {
        const items = placed.group.items,
          prev = items[items.indexOf(placed) - 1];
        if (split || (prev && !early.has(prev.owner ?? prev) && endsRun(prev))) splitAt(placed);
        last = placed.group;
        split = false;
      } else {
        add(part.id, part.name, part.arguments);
        split = !last;
      }
    }
    early.clear();
  }
  function clearCommands() {
    clearTimeout(writeTimer);
    pending.clear();
    claimed = new Set();
    tools = writeTimer = undefined;
    loaded = false;
    terminals.reset();
    for (const g of dirty) if (typeof g.seq === "number") dirty.delete(g);
    calls.clear();
    early.clear();
    standalone.clear();
    fileCards.clear();
    diagItems.clear();
    diagHints.clear();
    groups.clear();
    serial = 0;
    last = front = undefined;
    ruleSplit = undefined;
    clearDrafts(false);
    streamingText = false;
    busy = false;
  }
  function clearNotices() {
    const shown = [...records.values()];
    for (const item of shown) dirty.delete(item.group);
    records.clear();
    painted.clear();
    notices.clear();
    todoErrors.clear();
    seenIds.clear();
    scheduledIncoming.clear();
    historicalIncoming.clear();
    for (const timer of incomingTimers) clearTimeout(timer);
    incomingTimers.clear();
    incomingPending.clear();
    clearInterval(incomingPollTimer);
    incomingPollTimer = undefined;
    clearIncomingWidget();
    noticeSerial = 0;
    return shown;
  }
  const INCOMING_WIDGET_KEY = "omp-tabs-incoming";
  function clearIncomingWidget() {
    incomingWidgets.clear();
    const ui = owner?.ui;
    if (!ui?.setWidget) return;
    try {
      ui.setWidget(INCOMING_WIDGET_KEY, undefined);
    } catch {}
  }
  function renderIncomingWidget() {
    const ui = owner?.ui;
    if (!ui?.setWidget) return;
    try {
      if (!incomingWidgets.size) {
        ui.setWidget(INCOMING_WIDGET_KEY, undefined);
        return;
      }
      ui.setWidget(INCOMING_WIDGET_KEY, [...incomingWidgets.values()].slice(-3), { placement: "aboveEditor" });
    } catch {}
  }
  function ensureIncomingPoll() {
    if (incomingPollTimer) return;
    incomingPollTimer = setInterval(() => {
      if (!owner || owner.isIdle?.() === false) return;
      clearInterval(incomingPollTimer);
      incomingPollTimer = undefined;
      const jobs = [...incomingPending.values()];
      incomingPending.clear();
      clearIncomingWidget();
      for (const job of jobs) {
        try { job(); } catch {}
      }
    }, 600);
    incomingPollTimer.unref?.();
  }
  function watchIncomingWidget(key, message, details) {
    const card = ircCardFromMessage(message, details, en, formatParty);
    const summary = clean(card?.summary || "", 120);
    if (summary) incomingWidgets.set(key, `\x1b[38;2;132;186;241m● IRC  \x1b[38;2;215;225;237m${summary}\x1b[0m`);
    renderIncomingWidget();
  }
  function hasPersistedIncoming(m) {
    try {
      const key = incomingContentKey(m);
      if (!key) return false;
      for (const entry of owner?.sessionManager?.getBranch?.() ?? []) {
        if (entry.type !== "custom_message" || !entry.display || !IRC_TYPES.has(entry.customType)) continue;
        const d = entry.details && typeof entry.details === "object" ? entry.details : {};
        if (d.ompTabsPersistent === true) continue;
        if (incomingContentKey({ details: d, content: entry.content }) === key) return true;
      }
    } catch {}
    return false;
  }
  function incomingKey(message) {
    if (!message || typeof message !== "object") return "";
    const content = incomingContentKey(message);
    if (!content) return "";
    const ts = Number(message.timestamp) || 0;
    return ts ? `c:${content}:${ts}` : `c:${content}`;
  }
  // OMP removes live custom irc:incoming cards after ten seconds. Once that
  // deadline passes, append a display-only twin (excluded from model context)
  // to make OMP repaint the persisted message as a durable folded card; while
  // a turn is still running keep a compact line above the composer instead.
  function persistIncoming(m, ctx) {
    if (ctx) owner = ctx;
    if (!m || m.role !== "custom" || m.display === false || !IRC_TYPES.has(m.customType)) return;
    const details = m.details && typeof m.details === "object" ? m.details : {};
    if (details.ompTabsPersistent === true) return;
    const key = incomingKey(m);
    if (!key || scheduledIncoming.has(key)) return;
    scheduledIncoming.add(key);
    const sessionId = String((ctx ?? owner)?.sessionManager?.getSessionId?.() ?? "");
    const ts = Number(m.timestamp) || Date.now();
    const due = ts + 10_000 + 250;
    const dispatch = () => {
      if (!owner || (sessionId && String(owner?.sessionManager?.getSessionId?.() ?? "") !== sessionId)) return;
      const hasOriginal = hasPersistedIncoming(m);
      const next = { ...details };
      const originalId = typeof next.id === "string" ? next.id : "";
      if (originalId) {
        delete next.id;
        next.ompTabsId = originalId;
      }
      next.ompTabsPersistent = true;
      if (hasOriginal) next.mode = incomingPersistMode(typeof next.mode === "string" ? next.mode : "");
      const twin = {
        role: "custom",
        customType: m.customType,
        content: typeof m.content === "string" || Array.isArray(m.content) ? m.content : textParts(m).join("\n"),
        display: true,
        details: next,
        attribution: "agent",
        excludeFromContext: true,
        timestamp: ts,
      };
      try {
        if (typeof pi.sendMessage === "function") {
          pi.sendMessage(twin, {});
          return;
        }
        if (typeof owner?.agent?.emitExternalEvent === "function") {
          owner.agent.emitExternalEvent({ type: "message_start", message: twin });
          owner.agent.emitExternalEvent({ type: "message_end", message: twin });
        }
      } catch {
        /* older hosts keep the original card */
      }
    };
    const send = () => {
      if (!owner || (sessionId && String(owner?.sessionManager?.getSessionId?.() ?? "") !== sessionId)) return;
      if (typeof owner?.isIdle === "function" && owner.isIdle() === false) {
        watchIncomingWidget(incomingContentKey(m) || key, m, details);
        incomingPending.set(key, dispatch);
        ensureIncomingPoll();
        return;
      }
      dispatch();
    };
    const delay = Math.max(0, due - Date.now());
    if (delay === 0) {
      send();
      return;
    }
    const timer = setTimeout(() => {
      incomingTimers.delete(timer);
      send();
    }, delay);
    timer.unref?.();
    incomingTimers.add(timer);
  }
  function load(ctx, keepNotices = false) {
    clearCommands();
    epoch = crypto.randomUUID();
    indexChanged();
    const shown = keepNotices ? [] : clearNotices();
    if (!keepNotices) {
      clearTimeout(timer);
      timer = undefined;
      dirty.clear();
      dirtyIds.clear();
    }
    owner = ctx;
    const wasExpanded = nativeExpanded;
    nativeExpanded = Boolean(ctx?.ui?.getToolsExpanded?.());
    if (nativeExpanded !== wasExpanded && keepNotices) wakePainted();
    const branch = ctx.sessionManager.getBranch();
    // Rebuild on /resume and /chats in a single pass, suppressing per-item
    // refresh timers until the whole branch is reconstructed.
    loading = true;
    try {
      for (const entry of branch) {
        if (entry.type === "message") message(entry.message);
        else if (entry.type === "custom_message" && entry.display) {
          if (IRC_TYPES.has(entry.customType)) {
            const d = entry.details && typeof entry.details === "object" ? entry.details : {};
            if (d.ompTabsPersistent !== true) {
              const ts = Date.parse(entry.timestamp ?? "") || 0;
              const key = incomingKey({ role: "custom", details: d, content: entry.content, timestamp: ts });
              if (key) historicalIncoming.add(key);
            }
          }
          let keepsRun = false;
          if (entry.customType === "lsp-late-diagnostic") {
            // Attach now, in branch order, so reloads and presenter order
            // cannot lose or misplace the diagnostic. Keep a hint for any
            // block the presenter sees without an eager item.
            const files = Array.isArray(entry.details?.files) ? entry.details.files : [];
            const group = diagnosticHost(files.map((file) => normalizedPath(file?.path)));
            diagHints.set(diagnosticKey(entry), group ?? null);
            if (group) {
              const stamp = diagnosticStamp(entry);
              const block = {
                type: "message",
                id: String(stamp || entry.id || ""),
                message: {
                  role: "custom",
                  customType: entry.customType,
                  content: entry.content,
                  details: entry.details,
                  display: entry.display,
                  timestamp: stamp || entry.timestamp,
                },
              };
              const card = recordCard(block, en, formatParty);
              keepsRun = Boolean(card?.diagnostic && attachDiagnostic(block, card));
            }
          }
          if (entry.id) seenIds.add(entry.id);
          if (!keepsRun) last = undefined;
        } else if (entry.type === "compaction" || entry.type === "branch_summary" || entry.type === "reset_boundary") last = undefined;
        else if (entry.type === "custom" && entry.data && typeof entry.data === "object" && entry.data.marker) last = undefined;
      }
    } finally {
      loading = false;
    }
    last = undefined;
    // A reload or switch can ask the presenter before load() has rebuilt the
    // calls (empty calls, idle): ask OMP to evaluate every rebuilt block again
    // now that its fold group is known, so no native row stays cached.
    loaded = true;
    try {
      paintRevision?.bump?.();
    } catch {}
    const ids = new Set();
    for (const g of groups.values()) for (const item of g.items) ids.add(item.id);
    for (const id of fileCards) ids.add(id);
    for (const item of calls.values()) if (item.hasFileCards) ids.add(item.id + ":changes");
    if (ids.size) owner?.ui?.refreshTranscript?.([...ids]);
    // Ask again for any row still showing a forgotten notice, so its number
    // never names a different notice.
    if (shown.length) refresh({ items: shown });
  }
  function on(name, fn) {
    pi.on(name, (ev, ctx) => {
      if (ctx?.mode === "tui" && ctx?.agent?.kind === "main") fn(ev, ctx);
    });
  }
  // /resume, /new and /clear draw the transcript again. A rewind or fork
  // can keep earlier rows on screen without asking for them again, so their
  // notices keep their numbers and state.
  for (const event of ["session_switch", "session_clear"]) on(event, (_ev, ctx) => load(ctx));
  for (const event of ["session_tree", "session_branch"]) on(event, (_ev, ctx) => load(ctx, true));
  let restoreWarnings;
  on("session_start", async (_ev, ctx) => {
    load(ctx);
    unlistenInput ??= ctx.ui?.onTerminalInput?.((data) => {
      if (expandKey.test(data)) {
        queueMicrotask(syncExpanded);
        setTimeout(syncExpanded, 16).unref?.();
      }
      return undefined;
    });
    try {
      look ??= await attach();
    } catch {
      /* OMP draws the labels on versions without these painters. */
    }
    if (look?.labels) {
      restorePainters ??= await attachPainted();
    }
    restoreWarnings ??= await foldTodoWarnings(todoErrors);
  });
  on("session_shutdown", () => {
    unlistenInput?.();
    unlistenInput = undefined;
    nativeExpanded = false;
    restoreWarnings?.();
    restoreWarnings = undefined;
    restorePainters?.();
    restorePainters = undefined;
    look?.dispose();
    look = undefined;
    clearCommands();
    clearNotices();
    clearTimeout(timer);
    timer = undefined;
    dirty.clear();
    dirtyIds.clear();
    owner = undefined;
  });
  // A compaction rewrites the conversation between two model requests.
  // Tools issued before it stay in the older run; anything after it starts a
  // new run (and the restored branch reads the compaction entry the same way).
  on("session_compact", () => {
    clearDrafts(true);
    streamingText = false;
    breakRun();
    early.clear();
  });
  on("agent_start", () => {
    run++;
    tools = undefined;
    clearDrafts(true);
    streamingText = false;
    breakRun();
    early.clear();
    settleFront();
    busy = true;
  });
  on("message_end", (ev, ctx) => {
    if (ev?.message?.role === "custom") {
      const d = ev.message.details && typeof ev.message.details === "object" ? ev.message.details : {};
      if (d.ompTabsPersistent === true) {
        const key = incomingContentKey(ev.message);
        if (key && incomingWidgets.delete(key)) renderIncomingWidget();
      }
      persistIncoming(ev.message, ctx);
    }
    if (ev.message?.role === "assistant") replied = ev.message.timestamp;
    message(ev.message);
    if (ev.message?.role !== "assistant") return;
    streamingText = false;
    clearDrafts(true);
    if (last) bringUp(last);
    else if (front && !front.items.some((x) => !x.done) && ev.message.content?.some?.((c) => c.type === "text" && c.text?.trim()))
      settleFront();
  });
  // The next words take over from the newest group. OMP can deliver a reply's
  // last deltas after it ended or after its first tool started.
  on("message_update", (ev) => {
    const delta = ev.assistantMessageEvent;
    if (delta?.type !== "text_delta" || !delta.delta?.trim()) return;
    if (ev.message?.timestamp === replied) return;
    if (front && front.items.some((x) => !x.done || early.has(x))) return;
    streamingText = true;
    pendingGroup = undefined;
    if (front) settleFront();
  });
  // Show what a running command prints, a few times a second at most.
  on("tool_execution_update", (ev) => {
    const entry = calls.get(ev.toolCallId);
    if (!entry || entry.done || entry.group !== front || !shellLike(entry.name)) return;
    const { group } = entry;
    if (group.held) return;
    entry.partial = ev.partialResult;
    if (group.paced) return;
    group.paced = setTimeout(() => {
      group.paced = undefined;
      if (front === group) refresh(group);
    }, 200);
    group.paced.unref?.();
  });
  on("tool_execution_start", (ev) => {
    const known = calls.get(ev.toolCallId);
    if (known?.done && known.run !== run) replay(known);
    add(ev.toolCallId, ev.toolName, ev.args, true);
    const entry = calls.get(ev.toolCallId);
    if (entry) {
      entry.start = performance.now();
      entry.startedAt = Date.now();
      bringUp(entry.group);
      entry.run = run;
      if ((structured(entry) || isTerminal(entry.name)) && ev.args) {
        entry.args = ev.args;
        entry.what = what(entry.name, ev.args);
        terminals.bind(entry);
        entry.cache = undefined;
        refresh(entry.group);
      }
    }
  });
  on("tool_execution_end", (ev) => finish(ev.toolCallId, ev.result, ev.isError));
  on("agent_end", () => {
    breakRun();
    early.clear();
    standalone.clear();
    streamingText = false;
    busy = false;
    clearDrafts(true);
    // A stopped run keeps its last group open, but nothing in it moves.
    if (front) {
      front.ended = true;
      refresh(front);
    }
  });
  on("irc_message", (ev, ctx) => {
    persistIncoming(ev?.message, ctx);
  });
  on("todo_reminder", () => { breakRun(); });
  pi.on("agent_view_changed", () => {
    if (!owner?.ui?.getToolsExpanded) return;
    const next = Boolean(owner.ui.getToolsExpanded());
    if (next === nativeExpanded) return;
    nativeExpanded = next;
    indexChanged();
    wakePainted();
  });

  // Message ids are millisecond timestamps and can collide, and OMP rebuilds
  // custom messages as new objects (after a compaction or a settings change).
  // Key a message by its id, type and content so a rebuilt row keeps its
  // number and state. refreshTranscript still needs the native id.
  function noticeKey(block) {
    if (block.type !== "message") return block.type + ":" + block.id;
    const m = block.message;
    let key = noticeKeys.get(m);
    if (key === undefined) {
      let body;
      try {
        body = JSON.stringify([m.content, m.details]);
      } catch {
        body = textParts(m).join("\n");
      }
      key = ["message", block.id, m.customType, Bun.hash(body ?? "").toString(36)].join(":");
      noticeKeys.set(m, key);
    }
    return key;
  }
  function diagnosticStamp(source, fallbackId) {
    const raw = source?.timestamp ?? fallbackId;
    let ts = Number(raw);
    if (!Number.isFinite(ts)) {
      const parsed = Date.parse(String(raw ?? ""));
      ts = Number.isFinite(parsed) ? parsed : 0;
    }
    return Math.trunc(ts || 0);
  }
  function diagnosticHash(source) {
    let body;
    try {
      body = JSON.stringify([source?.content, source?.details]);
    } catch {
      body = String(source?.content ?? "");
    }
    return Bun.hash(body ?? "").toString(36);
  }
  function diagnosticKey(source, fallbackId) {
    return ["lsp-late-diagnostic", diagnosticStamp(source, fallbackId), diagnosticHash(source)].join(":");
  }
  function normalizedPath(value) {
    let s = String(value ?? "").trim();
    if (!s) return "";
    if (/^file:\/\//i.test(s)) {
      try {
        s = decodeURIComponent(new URL(s).pathname);
        if (/^\/[a-zA-Z]:\//.test(s)) s = s.slice(1);
      } catch {}
    }
    s = s.replace(/\\/g, "/");
    if (!/^[a-zA-Z]:\//.test(s) && !s.startsWith("/")) {
      let cwd = "";
      try {
        cwd = String(owner?.sessionManager?.getCwd?.() || "");
      } catch {}
      if (cwd) s = cwd.replace(/\\/g, "/").replace(/\/+$/, "") + "/" + s;
    }
    const parts = [];
    for (const part of s.split("/")) {
      if (part === "..") parts.pop();
      else if (part && part !== ".") parts.push(part);
    }
    s = (s.startsWith("/") ? "/" : "") + parts.join("/");
    return process.platform === "win32" ? s.toLowerCase() : s;
  }
  function diagnosticMeta(block, card) {
    const files = Array.isArray(block.message?.details?.files) ? block.message.details.files : [];
    const keys = [];
    let errors = 0;
    for (const [index, file] of files.entries()) {
      const key = normalizedPath(file?.path);
      if (key) {
        if (!keys.includes(key)) keys.push(key);
      } else {
        keys.push("summary:" + index + ":" + String(file?.summary ?? ""));
      }
      const messages = Array.isArray(file?.messages) ? file.messages : [];
      const match = /(\d+)\s*error/i.exec(String(file?.summary ?? ""));
      let count = match ? Number(match[1]) || 0 : messages.filter((line) => /\[error\]/i.test(String(line))).length;
      if (!count && file?.errored) count = 1;
      errors += count;
    }
    if (!keys.length) keys.push("card:" + card.summary);
    return { keys, errors, failed: card.ink === red };
  }
  function diagnosticHost(fileKeys) {
    const want = new Set(fileKeys.filter((key) => key && !key.startsWith("summary:") && !key.startsWith("card:")));
    const list = [...groups.values()];
    const touches = (item) => {
      if (item.diagnostic || (item.name !== "edit" && item.name !== "write")) return false;
      const path = normalizedPath(item.args?.path ?? item.args?.file ?? item.what);
      if (!path) return false;
      if (want.has(path)) return true;
      for (const key of want) if (path.endsWith("/" + key) || key.endsWith("/" + path)) return true;
      return false;
    };
    for (let i = list.length - 1; i >= 0; i--) if (list[i].items.some(touches)) return list[i];
    for (let i = list.length - 1; i >= 0; i--)
      if (list[i].items.some((x) => !x.diagnostic && (x.name === "edit" || x.name === "write"))) return list[i];
    return list.at(-1);
  }
  function attachDiagnostic(block, card) {
    const source = block.message ?? {};
    const key = diagnosticKey(source, block.id);
    const hash = diagnosticHash(source);
    const stamp = diagnosticStamp(source, block.id);
    const meta = diagnosticMeta(block, card);
    let item = diagItems.get(key);
    if (item && !(item.group && owns(item.group) && item.group.items.includes(item))) {
      diagItems.delete(key);
      item = undefined;
    }
    if (!item) {
      // OMP can rebuild the persisted message (timestamp form, object order),
      // so the same diagnostic may arrive under a different key.
      for (const candidate of diagItems.values()) {
        if (candidate.diagHash !== hash) continue;
        if (candidate.diagStamp && stamp && candidate.diagStamp !== stamp) continue;
        if (candidate.group && owns(candidate.group) && candidate.group.items.includes(candidate)) {
          item = candidate;
          diagItems.set(key, item);
          break;
        }
      }
    }
    if (item) {
      if (item.card?.summary !== card.summary || item.card?.ink !== card.ink) {
        item.card = card;
        item.errorCount = meta.errors;
        item.errored = meta.failed;
        item.cache = undefined;
        refresh(item.group);
      }
      return item;
    }
    const hint = diagHints.get(key);
    if (hint === null) return undefined;
    const group = hint && owns(hint) && hint.items?.length ? hint : diagnosticHost(meta.keys);
    if (!group || !owns(group)) return undefined;
    item = {
      id: block.id,
      diagnostic: true,
      name: "diagnostics",
      en,
      group,
      done: true,
      error: false,
      open: false,
      offset: 0,
      card,
      errored: meta.failed,
      errorCount: meta.errors,
      fileKeys: meta.keys,
      diagHash: hash,
      diagStamp: stamp,
    };
    group.items.push(item);
    diagItems.set(key, item);
    indexChanged();
    refresh(group);
    return item;
  }

  // OMP's transcript presenter cache compares these presentations by JSON.
  // Reading the replay revision subscribes the block; storing it on a label
  // span (ignored by every renderer) changes the JSON without changing rows,
  // so a retired block makes OMP replay the transcript after a card toggle.
  function revisioned(label) {
    if (replayRevision && Array.isArray(label) && label[0] && typeof label[0] === "object")
      label[0].rev = replayRevision.read();
    return label;
  }
  // OMP's read-group block paints a native `• Read path` row when one of its
  // entries changes from a compact label to `hidden` while its column slot is
  // still mounted. An empty look paints no rows through every transition.
  function blankRead() {
    const label = [span("", "muted")];
    label[0].look = { rows: [] };
    return { compact: { label: revisioned(label) } };
  }

  pi.registerTranscriptPresenter((block) => {
    // Never let a hidden call reach OMP's native card or the fold rows,
    // not even while native details are expanded.
    if (block?.type === "toolCall" && hiddenTools[block.toolName]) return "hidden";
    const wasSeen = Boolean(block?.id && seenIds.has(block.id));
    if (block?.id) {
      // A visible custom notice sent without triggerTurn is delivered live
      // with detached message events, so no message_end reaches this
      // extension. Its first presentation is the live boundary the persisted
      // custom_message entry gives load(). Repaints of the same block keep
      // the run intact.
      const m = block.message;
      if (
        !wasSeen &&
        block.type === "message" &&
        m?.display &&
        (m.role === "custom" || m.role === "hookMessage") &&
        m.customType !== "lsp-late-diagnostic"
      )
        breakRun();
      // A rule notice only separates runs when OMP actually draws the event
      // block; silent developer-role reminders leave no row between calls.
      // A call can already be streaming into the run when its rule notice is
      // drawn: keep those drafts in their run, then split once they settle so
      // the notice still separates the calls that follow it.
      else if (!wasSeen && block.type === "event" && block.event?.type === "ttsr_triggered" && block.event.rules?.length) {
        if (last?.drafts?.length) {
          const ids = ruleSplit?.group === last ? ruleSplit.ids : new Set();
          for (const draft of last.drafts) ids.add(draft.id);
          ruleSplit = { group: last, ids };
        } else breakRun();
      }
      seenIds.add(block.id);
    }
    // Returning "full" for every seen block flips presentationOf() between
    // compact/hidden/undefined and "full" so OMP's inline host replays retired
    // blocks on Ctrl+O even when a session has no folded commands.
    if (nativeExpanded && block?.id) return "full";
    const card = recordCard(block, en, formatParty);
    if (card && block.id) {
      if (card.diagnostic) {
        if (attachDiagnostic(block, card)) return "hidden";
        if (!wasSeen) breakRun();
      }
      if (card.todoError) todoErrors.add(card.todoError);
      const key = noticeKey(block);
      let item = records.get(key);
      if (!item) {
        // Notices can arrive before their triggering command settles. They
        // must not renumber commands in the live or restored transcript.
        const group = { seq: "N" + ++noticeSerial, items: [], open: false };
        item = { id: block.id, group, offset: 0, open: false, arrivedAt: loaded && !wasSeen ? Date.now() : undefined };
        group.items.push(item);
        notices.set(group.seq, group);
        records.set(key, item);
      }
      // OMP can merge later rule hits into an already displayed notice.
      const source = block.event ?? block.result ?? block.message;
      if (source !== item.source || card.summary !== item.card?.summary || card.ink !== item.card?.ink)
        item.cache = undefined;
      Object.assign(item, { source, card, name: card.name });
      const ref = item.group.seq;
      const glyph = card.ink === red ? "×" : card.ink === amber ? "⚠" : card.ink === green ? "✓" : "·";
      const label = [
        span((item.open ? "▾ #" : "▸ #") + ref + "  ", muted),
        span(glyph + " " + card.name, card.ink),
        span("  " + clean(card.summary), "#d7e1ed"),
      ];
      const rows = [];
      if (item.open) paintDetails(rows, item, ref, en, look?.labels ? "" : "  ", look?.labels ? 0 : 2, 1);
      if (look?.labels) label[0].look = noticeLook(item, ref, rows);
      revisioned(label);
      return { compact: item.open ? { label, rows } : { label } };
    }
    if (block.type !== "toolCall") return;
    if (fileCards.has(block.id) && !calls.has(block.id)) return "hidden";
    // OMP draws derived data as extra native blocks named after their call
    // (`<callId>:change:<n>`, `<callId>:changes` for bash/eval file changes).
    // The fold group already carries those rows, so never let a derived block
    // reach the native renderer.
    if (!calls.has(block.id) && derivedBlock(block.id)) return "hidden";
    if (!calls.has(block.id) && !supported(block.toolName, block.args)) return;
    const item = calls.get(block.id),
      g = item?.group;
    if (!g) {
      // A reload registers the presenter before session_start rebuilds the
      // calls: hide unknown blocks during that window so OMP never paints a
      // native flash beside the fold.
      if (!loaded) return block.toolName === "read" ? blankRead() : "hidden";
      // Outside a live run, or without the look painters, OMP's native
      // compact row is the fallback for a call we do not know.
      if (!look?.labels || !busy) return "compact";
      // OMP can ask for a read group or a file-change block with its result
      // before the call's events reach us. Hide it instead of letting a
      // native card surface beside the fold; refresh(group) re-asks once the
      // call is known.
      if (block.result) return block.toolName === "read" ? blankRead() : "hidden";
      // The model is still writing this call. Its row has no result yet, so
      // OMP keeps it out of the history and it may move.
      const args = block.args && typeof block.args === "object" ? block.args : {};
      const fields = draftFields(block.toolName, args);
      const maybeNative = maybeNativeWrite(block.toolName, args);
      let rec = draftIndex.get(block.id);
      if (rec && rec.group.pending && rec.group.sealed && !maybeNative && (canJoinLast(block.toolName, args) || (pendingGroup && !pendingGroup.sealed))) {
        detachDraft(block.id, false);
        rec = undefined;
      }
      if (!rec) {
        const entry = {
          id: block.id,
          name: block.toolName,
          en,
          draft: true,
          done: false,
          error: false,
          open: false,
          ...fields,
        };
        let target;
        if (maybeNative) {
          target = { pending: true, sealed: true, ownerId: block.id, items: [], drafts: [entry], current: true };
        } else if (canJoinLast(block.toolName, args)) {
          target = last;
          if (last.items.length === 1 && last.items[0].open) last.open = true;
          (target.drafts ??= []).push(entry);
        } else if (pendingGroup && !pendingGroup.sealed) {
          target = pendingGroup;
          target.drafts.push(entry);
        } else {
          const lastHeld = Boolean(last && front === last && !streamingText && last.held);
          target = { pending: true, sealed: lastHeld, ownerId: block.id, items: [], drafts: [entry], current: true };
          if (!lastHeld) pendingGroup = target;
        }
        rec = { group: target, entry };
        draftIndex.set(block.id, rec);
        if (!target.pending || target.drafts[0] !== entry) refresh(target);
      } else {
        const changed = rec.entry.sig !== fields.sig;
        Object.assign(rec.entry, fields);
        if (changed && (!rec.group.pending || rec.group.drafts[0] !== rec.entry)) refresh(rec.group);
      }
      if (!rec.group.pending || rec.group.drafts[0] !== rec.entry) {
        return block.toolName === "read" ? blankRead() : "hidden";
      }
      const label = [span(clean(block.toolName) + (isTerminal(rec.entry.name) || rec.entry.extension ? "" : "  " + rec.entry.what), muted)];
      label[0].look = groupLook({ ...rec.group, auto: appearance.liveGroup === "auto" }, en);
      return { compact: { label: revisioned(label) } };
    }
    if (block.result && !block.isPartial && (!item.done || !item.result)) {
      applyResult(item, block.result, block.isError);
    }
    if (item.repaintCheck && g.items[0] === item) item.paints = (item.paints ?? 0) + 1;
    if (g.items.length === 1) {
      const ref = g.seq + ".1",
        rows = [];
      if (item.open) paintDetails(rows, item, ref, en, "  ", 2, 1);
      const label = itemRow(item, ref);
      if (look?.labels) label[0].look = groupLook(g, en);
      revisioned(label);
      return { compact: item.open ? { label, rows } : { label } };
    }
    if (g.items[0] !== item) return block.toolName === "read" ? blankRead() : "hidden";
    const counts = new Map();
    let failed = 0,
      running = 0;
    for (const entry of g.items) {
      const k = category(entry);
      if (k) counts.set(k, (counts.get(k) ?? 0) + 1);
      if (entry.error) failed++;
      if (!entry.done) running++;
    }
    const ops = g.items.filter((entry) => !entry.diagnostic);
    const files = ops.filter((x) => x.name === "edit" || isFileWrite(x));
    const unit =
      files.length || ops.some((x) => structured(x) || sessionVerbs.has(x.name)) ? (en ? " actions" : " 项操作") : en ? " commands" : " 条命令";
    const label = [
      span((g.open ? "▾ " : "▸ ") + ops.length + unit, blue),
      span("  #" + g.seq + "  ", muted),
    ];
    if (!g.open && g.items.some(elevated)) label.push(span(en ? "Admin requested  " : "含管理员请求  ", amber));
    if (failed) label.push(span(failed + (en ? " failed  " : " 条失败  "), red));
    if (running) label.push(span(running + (en ? " running  " : " 条运行中  "), amber));
    if (files.length === 1) {
      label.push(span(clean(files[0].what, 34), "#d7e1ed"));
      diffLabel(label, files[0]);
      label.push(span("  ", muted));
    }
    const diagErrors = g.items.reduce((n, entry) => n + (entry.diagnostic ? entry.errorCount || 0 : 0), 0);
    if (counts.size === 1) label.push(span(category(item), muted));
    else
      label.push(
        span(
          [...counts].map(([k, n]) => k + " " + n).join(" · ") + (diagErrors > 0 ? " · " + diagErrors + " error(s)" : ""),
          muted,
        ),
      );
    if (look?.labels) label[0].look = groupLook(g, en);
    revisioned(label);
    if (!g.open) return { compact: { label } };
    const rows = [];
    for (const [index, entry] of g.items.entries()) {
      const ref = g.seq + "." + (index + 1);
      rows.push([span("  ", muted), ...itemRow(entry, ref)]);
      if (entry.open) paintDetails(rows, entry, ref, en, "    ", 2, rows.length + 1);
    }
    return { compact: { label, rows } };
  });
  function refreshInteraction(group) {
    // OMP can combine reads under a different block id. The first call
    // presents the whole group, including actions on non-read children.
    const head = group.items[0];
    if (head.name === "read") schedulePaintedReplay(head);
    refresh(group);
  }
  const copyDetail = async (entry) => {
    if (!entry.cache || entry.copyStatus || concealed(entry)) return;
    const eol = process.platform === "win32" ? "\r\n" : "\n";
    const text = privateInput(entry) && !entry.cache.clipped
      ? formatText(privateText(entry), true).replaceAll("\n", eol)
      : detailPlain(entry).join(eol);
    if (!text.trim()) return;
    entry.copyStatus = en ? "Copying…" : "复制中…";
    entry.copyFailed = false;
    try {
      await copyText(text);
      entry.copyStatus = en ? "Copied" : "已复制";
    } catch {
      entry.copyStatus = en ? "Retry copy" : "复制失败";
      entry.copyFailed = true;
    }
    if (!owns(entry.group)) return;
    refreshInteraction(entry.group);
    setTimeout(() => {
      entry.copyStatus = undefined;
      if (owns(entry.group) && entry.open) refreshInteraction(entry.group);
    }, 1300).unref?.();
  };
  const toggle = (code) => {
    // Older launchers send the bare ref. Versioned packets must still
    // refer to the very same session and item at consumption time.
    let expected;
    if (typeof code === "string" && code.startsWith("@")) {
      const packet = /^@([0-9a-f-]{36})\/(\d{1,10})\/(.+)$/.exec(code);
      if (!packet || packet[1] !== epoch || nativeExpanded) return;
      expected = Number(packet[2]);
      code = packet[3];
    }
    const match = /^(N?[1-9]\d{0,8})(?:\.([1-9]\d{0,8}))?(?::(up|down|prev|next|copy|cmd|raw|input)(\d{0,2}))?$/.exec(String(code));
    if (!match || (match[4] && match[3] !== "up" && match[3] !== "down")) return;
    const notice = match[1].startsWith("N");
    if (notice && match[2]) return;
    const group = notice ? notices.get(match[1]) : groups.get(Number(match[1]));
    if (!group) return;
    if (expected !== undefined) {
      const actual = match[2] ? slots.get(group.items[Number(match[2]) - 1]) : 0;
      if (expected !== actual) return;
    }
    if (!notice && !match[2]) {
      if (match[3]) return;
      if (group.items.length + (group.drafts?.length ?? 0) < 2) return;
      const open = !(group.open || group.auto);
      group.open = open;
      group.auto = false;
      if (!group.open) for (const item of group.items) {
        item.cache = undefined;
        item.reveal = false;
        item.raw = false;
      }
    } else {
      const entry = group.items[notice ? 0 : Number(match[2]) - 1];
      if (!entry || (group.items.length > 1 && !group.open && !group.auto)) return;
      const action = match[3];
      if (action) {
        if (!entry.open) return;
        if (action === "copy") return copyDetail(entry);
        if (action === "raw" || action === "input") {
          if (action === "raw" && entry.name === "admin_run") entry.raw = !entry.raw;
          else if (action === "input" && privateInput(entry)) entry.reveal = !entry.reveal;
          else return;
          entry.offset = 0;
          entry.seek = false;
          entry.cache = undefined;
        } else if (action === "cmd") {
          if (!entry.full) entry.outputOffset = entry.offset;
          entry.full = !entry.full;
          entry.offset = entry.full ? 0 : entry.outputOffset;
          entry.seek = false;
          entry.cache = undefined;
        } else {
          const delta = action === "prev" || action === "next" ? entry.limit || 6 : Number(match[4]) || 3;
          entry.offset += action === "up" || action === "prev" ? -delta : delta;
        }
      } else {
        entry.open = !entry.open;
        entry.seek = entry.open && entry.error && shellLike(entry.name);
        if (!entry.open) {
          entry.offset = 0;
          entry.full = entry.raw = entry.reveal = false;
          entry.cache = undefined;
        }
      }
    }
    refreshInteraction(group);
  };
  let size = "";
  toggle.restyle = () => {
    wakePainted();
    if (pendingGroup) refresh(pendingGroup);
    if (front) {
      if (front.auto && appearance.liveGroup === "collapsed") {
        front.open = front.items.some((x) => x.open);
        front.auto = false;
      }
      refresh(front);
    }
    for (const g of [...groups.values(), ...notices.values()]) {
      if (!(g.open || g.auto || g.items.length === 1)) continue;
      for (const item of g.items) {
        if (item.open) item.cache = undefined;
        if (item.open || item.error) refresh(g);
      }
    }
  };
  toggle.resize = () => {
    const next = process.stdout.columns + "x" + process.stdout.rows;
    if (size === next) return;
    size = next;
    for (const g of [...groups.values(), ...notices.values()])
      if ((g.open || g.auto || g.items.length === 1) && g.items.some((x) => x.open)) refresh(g);
  };
  toggle.syncExpanded = syncExpanded;
  toggle.publishIndex = publishIndex;
  return toggle;
}
