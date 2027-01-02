// IRC history collection for the top-bar ✉ beacon, Ctrl+Q jumps and the /irc
// reader. OMP removes live irc_message cards after ~10 seconds (or once more
// than four arrive), so capture them from the card painter, message_end,
// outgoing agent:// writes, and session history without writing to session
// JSONL or changing model context. No persistent widget is mounted above the
// editor; only stale widgets from older versions are cleaned up.
import { IRC_TYPES, isAgentMessage, originalIncomingMode } from "./omp-tabs-folds.ts";
import { cut, wrapPainter } from "./omp-tabs-look.ts";
import { labelParty } from "./omp-tabs-mesh.ts";
import { reader } from "./omp-tabs-views.ts";

export const WIDGET_KEY = "omp-tabs-irc";
// The card types live in the folds module, which presents them as folded
// cards. Kept exported here for callers that already import it from IRC.
export { IRC_TYPES };
const MAX_IRC = 80;
const WIDGET_LIMIT = 4;
const PREVIEW_WIDTH = 64;

const C = {
  reset: "\x1b[0m",
  dim: "\x1b[38;2;93;104;119m",
  muted: "\x1b[38;2;137;153;171m",
  accent: "\x1b[38;2;132;186;241m",
  bright: "\x1b[38;2;215;225;237m",
  red: "\x1b[38;2;242;133;128m",
};

const plain = (value, max = 200) => {
  const s = String(value ?? "")
    .replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return [...s].slice(0, max).join("");
};

function contentText(content) {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .map((part) => (typeof part === "string" ? part : part?.type === "text" && typeof part.text === "string" ? part.text : ""))
    .filter(Boolean)
    .join("\n");
}

function clockTime(ts) {
  if (!Number.isFinite(ts) || ts <= 0) return "";
  const d = new Date(ts);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

function bodyHash(entry) {
  const body = String(entry.body ?? "").replace(/\r\n?/g, "\n").trim();
  return typeof Bun !== "undefined" && Bun.hash ? Bun.hash(body).toString(36) : body.slice(0, 120);
}

// Session history stores ISO strings while live events and OMP's painted
// cards carry millisecond numbers. Normalize both so one delivery keeps the
// same timestamp in the log, dedupe keys and beacon decisions.
function timestampMs(value) {
  if (typeof value === "number") return Number.isFinite(value) && value > 0 ? value : 0;
  if (typeof value !== "string") return 0;
  const text = value.trim();
  if (!text) return 0;
  const numeric = Number(text);
  if (Number.isFinite(numeric) && numeric > 0) return numeric;
  const parsed = Date.parse(text);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 0;
}

function contentKey(entry) {
  return [
    entry.kind || "relay",
    entry.from || "",
    entry.to || "",
    Math.floor((Number(entry.ts) || 0) / 1000),
    bodyHash(entry),
  ].join("|");
}

// One delivery can be observed from session history, message_end and OMP
// repainting the native card. Party labels resolve differently between those
// paths, so the delivery signature keeps kind, exact time and body only.
function deliveryKey(entry) {
  const ts = timestampMs(entry.ts);
  if (!ts) return contentKey(entry);
  return [entry.kind || "relay", ts, bodyHash(entry)].join("|");
}

const kindMap = {
  "irc:incoming": "incoming",
  "irc:autoreply": "autoreply",
  "irc:relay": "relay",
  "irc:workpool": "workpool",
};

function applyFormatParty(formatParty, spec, fallback) {
  if (typeof formatParty !== "function") return { compact: fallback, detail: undefined, unknown: false };
  try {
    const res = formatParty(spec);
    if (res && typeof res === "object") {
      return {
        compact: plain(res.compact, 40) || fallback,
        detail: plain(res.detail, 140) || plain(res.compact, 40) || fallback,
        unknown: Boolean(res.unknown),
      };
    }
  } catch {}
  return { compact: fallback, detail: fallback, unknown: false };
}

export function extractIrcFromMessage(message, en = process.env.OMP_TABS_LANG !== "zh", resolve, formatParty) {
  if (!message || typeof message !== "object") return null;
  const main = en ? "main" : "主会话";
  if (message.role === "user" && message.parentIrc && typeof message.parentIrc === "object") {
    const p = message.parentIrc;
    const body = String(p.body ?? "").trim();
    if (!body) return null;
    const rawFrom = p.from || "parent";
    const fallbackFrom = plain(labelParty(rawFrom, resolve, main, en), 40) || "parent";
    const fromFmt = applyFormatParty(formatParty, { id: rawFrom, label: fallbackFrom }, fallbackFrom);
    const entry = {
      kind: "incoming",
      from: fromFmt.compact,
      ...(fromFmt.detail ? { fromDetail: fromFmt.detail, toDetail: main } : {}),
      to: main,
      body,
      ts: timestampMs(message.timestamp) || Date.now(),
    };
    if (fromFmt.unknown) Object.defineProperty(entry, "_unknownParty", { value: true, enumerable: false });
    return entry;
  }
  if (message.display === false) return null;
  const type = message.customType;
  if (!IRC_TYPES.has(type)) return null;
  const d = message.details && typeof message.details === "object" ? message.details : {};
  const kind = kindMap[type] || "relay";
  const body = String((kind === "incoming" ? d.message : d.body) ?? d.message ?? d.body ?? contentText(message.content) ?? "").trim();
  if (!body) return null;
  // Prefer the readable fromLabel OMP computed from the AgentMesh roster;
  // otherwise resolve numeric pids through the caller's route map.
  const rawFrom = kind === "workpool" ? `pool:${d.pool || d.from || "?"}` : d.fromLabel || d.from || "?";
  const fallbackFrom = plain(kind === "workpool" ? rawFrom : labelParty(rawFrom, resolve, main, en), 40) || "?";
  const fromFmt = applyFormatParty(
    formatParty,
    {
      id: d.from,
      label: kind === "workpool" ? rawFrom : (d.fromLabel || d.from),
      kind,
      pool: d.pool,
      ...(kind === "incoming" ? { stable: true } : {}),
    },
    fallbackFrom,
  );
  const rawTo = kind === "incoming" ? d.to || main : d.toLabel || d.to || main;
  const fallbackTo = plain(labelParty(rawTo, resolve, main, en), 40) || main;
  const toFmt = applyFormatParty(formatParty, { id: d.to, label: d.toLabel || d.to || main }, fallbackTo);
  const originalId = typeof d.id === "string" && d.id ? d.id : (typeof d.ompTabsId === "string" ? d.ompTabsId : "");
  const mode = originalIncomingMode(d.mode);
  const entry = {
    ...(originalId ? { id: originalId } : {}),
    kind,
    from: fromFmt.compact,
    to: toFmt.compact,
    ...(fromFmt.detail ? { fromDetail: fromFmt.detail } : {}),
    ...(toFmt.detail ? { toDetail: toFmt.detail } : {}),
    body,
    ...(d.replyTo ? { replyTo: true } : {}),
    ...(mode ? { mode: plain(mode, 24) } : {}),
    ...(d.deliveryMode ? { deliveryMode: plain(d.deliveryMode, 24) } : {}),
    ts: timestampMs(message.timestamp) || Date.now(),
  };
  if (fromFmt.unknown || toFmt.unknown) Object.defineProperty(entry, "_unknownParty", { value: true, enumerable: false });
  return entry;
}

export function extractIrcFromCard(msg, en = process.env.OMP_TABS_LANG !== "zh", resolve, formatParty) {
  if (!msg || typeof msg !== "object") return null;
  const body = String(msg.body ?? "").trim();
  if (!body) return null;
  const main = en ? "main" : "主会话";
  const kind = msg.kind || "relay";
  const rawFrom = kind === "workpool" ? `pool:${msg.pool || msg.from || "?"}` : msg.from || "?";
  const fallbackFrom = plain(kind === "workpool" ? rawFrom : labelParty(rawFrom, resolve, main, en), 40) || "?";
  const fromFmt = applyFormatParty(
    formatParty,
    { id: msg.fromPid || msg.fromId || msg.from, label: kind === "workpool" ? rawFrom : (msg.fromLabel || msg.from), kind, pool: msg.pool },
    fallbackFrom,
  );
  const rawTo = msg.toLabel || msg.to || main;
  const fallbackTo = plain(labelParty(rawTo, resolve, main, en), 40) || main;
  const toFmt = applyFormatParty(
    formatParty,
    { id: msg.toPid || msg.toId || msg.to, label: msg.toLabel || msg.to || main },
    fallbackTo,
  );
  const entry = {
    ...(typeof msg.id === "string" && msg.id ? { id: msg.id } : {}),
    kind,
    from: fromFmt.compact,
    to: toFmt.compact,
    ...(fromFmt.detail ? { fromDetail: fromFmt.detail } : {}),
    ...(toFmt.detail ? { toDetail: toFmt.detail } : {}),
    body,
    ...(msg.replyTo ? { replyTo: true } : {}),
    ...(msg.mode ? { mode: plain(msg.mode, 24) } : {}),
    ...(msg.deliveryMode ? { deliveryMode: plain(msg.deliveryMode, 24) } : {}),
    ts: timestampMs(msg.timestamp) || Date.now(),
  };
  if (fromFmt.unknown || toFmt.unknown) Object.defineProperty(entry, "_unknownParty", { value: true, enumerable: false });
  return entry;
}

export function extractIrcFromWrite(
  args,
  result,
  isError = false,
  en = process.env.OMP_TABS_LANG !== "zh",
  ts = Date.now(),
  resolve,
  formatParty,
) {
  if (!isAgentMessage("write", args)) return null;
  const body = String(args?.content ?? "").trim();
  if (!body) return null;
  const main = en ? "main" : "主会话";
  const msg = result?.details?.message;
  const rawPath = String(args.path).trim().replace(/^agent:\/\//i, "");
  const qIdx = rawPath.search(/[?#]/);
  const target = (qIdx >= 0 ? rawPath.slice(0, qIdx) : rawPath).replace(/\/+$/, "");
  const query = qIdx >= 0 ? rawPath.slice(qIdx) : "";
  const deliveryMode = /\bprogress\b/i.test(query) ? "aside" : "steer";
  const fallbackTo = plain(labelParty(msg?.toLabel || msg?.to || target || "?", resolve, main, en), 40) || "?";
  const toFmt = applyFormatParty(
    formatParty,
    { id: target, label: msg?.toLabel || msg?.to || target },
    fallbackTo,
  );
  const failed = Boolean(isError || result?.isError);
  const entry = {
    kind: "outgoing",
    from: main,
    to: toFmt.compact,
    ...(toFmt.detail ? { fromDetail: main, toDetail: toFmt.detail } : {}),
    deliveryMode,
    body,
    ...(failed ? { error: true } : {}),
    ts: Number(ts) || Date.now(),
  };
  if (toFmt.unknown) Object.defineProperty(entry, "_unknownParty", { value: true, enumerable: false });
  return entry;
}

export function extractIrcFromMessageSession(
  args,
  result,
  isError = false,
  en = process.env.OMP_TABS_LANG !== "zh",
  ts = Date.now(),
  resolve,
  formatParty,
) {
  const body = String(args?.message ?? "").trim();
  if (!body) return null;
  const main = en ? "main" : "主会话";
  const details = result?.details && typeof result.details === "object" ? result.details : {};
  const t = details.target && typeof details.target === "object" ? details.target : undefined;
  const rawLabel = t?.name || t?.title || args?.target || (en ? "parent" : "父会话");
  const fallbackTo = plain(labelParty(rawLabel, resolve, main, en), 40) || "?";
  const toFmt = applyFormatParty(
    formatParty,
    {
      id: t?.pid || t?.sessionId || args?.target || "",
      label: t?.name || t?.title || args?.target || "",
      subId: t?.subId,
      sessionId: t?.sessionId,
      cwd: t?.cwd,
    },
    fallbackTo,
  );
  const deliveryMode = plain(details.mode || args?.mode || "aside", 24);
  const failed = Boolean(isError || result?.isError || details.ok === false);
  const entry = {
    kind: "outgoing",
    from: main,
    to: toFmt.compact,
    ...(toFmt.detail ? { fromDetail: main, toDetail: toFmt.detail } : {}),
    ...(deliveryMode ? { deliveryMode } : {}),
    ...(details.woke ? { woke: true } : {}),
    body,
    ...(failed ? { error: true } : {}),
    ts: Number(ts) || Date.now(),
  };
  if (toFmt.unknown) Object.defineProperty(entry, "_unknownParty", { value: true, enumerable: false });
  return entry;
}

function directionLabel(entry) {
  return `${entry.from || "?"} → ${entry.to || "?"}`;
}

export function formatIrcWidgetLines(entries, en = process.env.OMP_TABS_LANG !== "zh") {
  if (!Array.isArray(entries) || !entries.length) return [];
  const head = en
    ? `IRC ${entries.length} · /irc`
    : `IRC 消息 ${entries.length} · /irc 查看全部`;
  const lines = [`${C.dim}${head}${C.reset}`];
  const recent = entries.slice(-WIDGET_LIMIT);
  for (const entry of recent) {
    const dir = directionLabel(entry);
    const preview = cut(plain(entry.body, PREVIEW_WIDTH * 2), PREVIEW_WIDTH);
    const time = clockTime(entry.ts);
    const tags = [];
    if (entry.kind === "autoreply") tags.push("auto");
    if (entry.kind === "workpool" && entry.mode) tags.push(entry.mode);
    if (entry.replyTo) tags.push("reply");
    if (entry.error) tags.push(en ? "failed" : "失败");
    const tagStr = tags.length ? ` ${C.dim}(${tags.join(" · ")})${C.reset}` : "";
    const timeStr = time ? `  ${C.dim}${time}${C.reset}` : "";
    const glyphColor = entry.error ? C.red : C.accent;
    lines.push(`  ${glyphColor}◇${C.reset} ${C.bright}${dir}${C.reset}${tagStr}  ${C.muted}${preview}${C.reset}${timeStr}`);
  }
  return lines;
}

export function formatIrcReaderLines(entries, en = process.env.OMP_TABS_LANG !== "zh") {
  if (!Array.isArray(entries) || !entries.length) {
    return [[en ? "No IRC messages in this session yet." : "当前会话还没有 IRC 消息。", "muted"]];
  }
  const lines = [];
  for (let i = 0; i < entries.length; i++) {
    const entry = entries[i];
    if (i > 0) lines.push([""]);
    const meta = [];
    const time = clockTime(entry.ts);
    if (time) meta.push(time);
    if (entry.kind === "autoreply") meta.push("auto");
    if (entry.deliveryMode) meta.push(entry.deliveryMode);
    if (entry.mode && entry.mode !== entry.deliveryMode) meta.push(entry.mode);
    if (entry.replyTo) meta.push("reply");
    if (entry.woke) meta.push(en ? "woke" : "已唤醒");
    if (entry.error) meta.push(en ? "failed" : "失败");
    const headDir = `${entry.fromDetail || entry.from || "?"} → ${entry.toDetail || entry.to || "?"}`;
    const head = `◇ ${headDir}${meta.length ? "  ·  " + meta.join(" · ") : ""}`;
    lines.push([head, entry.error ? "error" : "accent"]);
    const bodyLines = String(entry.body ?? "").replace(/\r\n?/g, "\n").split("\n");
    for (const line of bodyLines) lines.push(["  " + line, "text"]);
  }
  return lines;
}

export function installIrc(pi, options = {}) {
  const en = (options.lang ?? process.env.OMP_TABS_LANG) !== "zh";
  const wrap = options.wrap ?? wrapPainter;
  const resolve = options.resolveName;
  const formatParty = typeof options.formatParty === "function" ? options.formatParty : undefined;
  const onUnknownParty = typeof options.onUnknownParty === "function" ? options.onUnknownParty : undefined;
  const onMessage = typeof options.onMessage === "function" ? options.onMessage : undefined;
  const main = en ? "main" : "主会话";
  let owner = null;
  let entries = [];
  const seenIds = new Set();
  const seenContent = new Set();
  const seenDeliveries = new Set();
  let restorePainter;
  let attached = false;

  // Older versions mounted a five-line preview above the editor. Clear any
  // residue when a session starts or shuts down, but never mount the widget
  // again: messages stay available through inline cards, the ✉ beacon and
  // the /irc full-screen reader.
  function clearWidget(ctx) {
    const ui = (ctx ?? owner)?.ui;
    if (!ui?.setWidget) return;
    try {
      ui.setWidget(WIDGET_KEY, undefined);
    } catch {}
  }

  function normalizeEntry(entry) {
    if (!entry) return entry;
    const copy = { ...entry };
    if (typeof copy.from === "string" && typeof copy.fromDetail !== "string") {
      copy.from = labelParty(copy.from, resolve, main, en);
    }
    if (typeof copy.to === "string" && typeof copy.toDetail !== "string") {
      copy.to = labelParty(copy.to, resolve, main, en);
    }
    return copy;
  }

  function record(entry, { notify = true } = {}) {
    if (!entry) return false;
    if (entry._unknownParty && onUnknownParty) {
      try {
        onUnknownParty();
      } catch {}
    }
    entry = normalizeEntry(entry);
    const ck = contentKey(entry);
    if (entry.id && seenIds.has(entry.id)) return false;
    if (seenContent.has(ck)) return false;
    const dk = deliveryKey(entry);
    if (seenDeliveries.has(dk)) return false;
    // The same native IRC delivery can be observed from both endpoints (for
    // example a child's outgoing write and the parent's irc:incoming card).
    // Keep one timeline entry when direction, parties, body and time agree.
    const hash = bodyHash(entry);
    const ts = Number(entry.ts) || 0;
    const duplicate = entries.some(
      (other) =>
        other.kind !== entry.kind &&
        other.from === entry.from &&
        other.to === entry.to &&
        Math.abs((Number(other.ts) || 0) - ts) <= 4000 &&
        bodyHash(other) === hash,
    );
    if (duplicate) return false;
    if (entry.id) seenIds.add(entry.id);
    seenContent.add(ck);
    seenDeliveries.add(dk);
    entries.push(entry);
    if (entries.length > MAX_IRC) entries.splice(0, entries.length - MAX_IRC);
    // Outgoing messages written by this tab and automatic replies are not
    // new mail waiting for the user.
    const ownOutgoing = (entry.kind === "outgoing" && entry.from === main) || entry.kind === "autoreply";
    if (notify && onMessage && !ownOutgoing) {
      try {
        onMessage(entry);
      } catch {
        /* never disrupt message rendering */
      }
    }
    return true;
  }

  function reset(ctx) {
    entries = [];
    seenIds.clear();
    seenContent.clear();
    seenDeliveries.clear();
    owner = ctx ?? owner;
    clearWidget(owner);
    try {
      const branch = ctx?.sessionManager?.getBranch?.() ?? [];
      for (const item of branch) {
        const msg = item?.type === "message"
          ? item.message
          : item?.type === "custom_message"
            ? {
                role: "custom",
                customType: item.customType,
                content: item.content,
                display: item.display,
                details: item.details,
                timestamp: item.timestamp,
              }
            : null;
        if (!msg) continue;
        const extracted = extractIrcFromMessage(msg, en, resolve, formatParty);
        if (extracted) record(extracted, { show: true, notify: false });
      }
    } catch {
      /* older host or empty session */
    }
  }

  async function attachPainter() {
    if (attached) return;
    attached = true;
    try {
      restorePainter = await wrap(
        "card",
        "omp.irc",
        (next, node, cx) => {
          try {
            const msg = node?.props?.()?.term?.message;
            const entry = extractIrcFromCard(msg, en, resolve, formatParty);
            if (entry) record(entry, { show: true });
          } catch {
            /* never disrupt OMP card painting */
          }
          return next(node, cx);
        },
        { prefix: true, probe: "omp.irc.incoming" },
      );
    } catch {
      /* older OMP versions without the painter registry */
    }
  }

  function onMain(name, fn) {
    pi.on(name, (ev, ctx) => {
      if (ctx?.mode === "tui" && ctx?.agent?.kind === "main") fn(ev, ctx);
    });
  }

  onMain("session_start", (_ev, ctx) => {
    reset(ctx);
    void attachPainter();
  });
  for (const name of ["session_switch", "session_clear"]) {
    onMain(name, (_ev, ctx) => reset(ctx));
  }
  onMain("session_shutdown", () => {
    restorePainter?.();
    restorePainter = undefined;
    attached = false;
    entries = [];
    seenIds.clear();
    seenContent.clear();
    seenDeliveries.clear();
    clearWidget(owner);
    owner = null;
  });
  onMain("message_end", (ev, ctx) => {
    owner = ctx;
    const entry = extractIrcFromMessage(ev?.message, en, resolve, formatParty);
    if (entry) record(entry, { show: true });
  });
  // Remember args from start so tool_execution_end can extract outgoing
  // agent:// and message_session messages even when OMP omits args on end.
  const pendingWrites = new Map();
  onMain("tool_execution_start", (ev) => {
    if (ev?.toolCallId && (isAgentMessage(ev.toolName, ev.args) || ev.toolName === "message_session")) {
      pendingWrites.set(ev.toolCallId, { toolName: ev.toolName, args: ev.args });
    }
  });
  onMain("tool_execution_end", (ev, ctx) => {
    owner = ctx;
    const pending = pendingWrites.get(ev?.toolCallId);
    pendingWrites.delete(ev?.toolCallId);
    const toolName = ev?.toolName || pending?.toolName;
    const args = ev?.args ?? pending?.args;
    if (toolName === "message_session") {
      const entry = extractIrcFromMessageSession(args, ev?.result, ev?.isError, en, Date.now(), resolve, formatParty);
      if (entry) record(entry, { show: true });
      return;
    }
    if (toolName && toolName !== "write") return;
    const entry = extractIrcFromWrite(args, ev?.result, ev?.isError, en, Date.now(), resolve, formatParty);
    if (entry) record(entry, { show: true });
  });

  if (typeof pi.registerCommand === "function") {
    pi.registerCommand("irc", {
      description: en ? "Show or hide IRC messages between sessions" : "查看或隐藏会话间 IRC 消息",
      handler: async (args, ctx) => {
        if (ctx?.mode !== "tui" || ctx?.agent?.kind !== "main") return;
        owner = ctx;
        const cmd = String(args ?? "").trim().toLowerCase();
        if (cmd === "hide") {
          return;
        }
        if (cmd === "clear") {
          entries = [];
          seenIds.clear();
          seenContent.clear();
          seenDeliveries.clear();
          return;
        }
        await reader(ctx, {
          title: () => (en ? `IRC messages (${entries.length})` : `IRC 消息（${entries.length}）`),
          pages: [{ name: en ? "Log" : "记录", lines: formatIrcReaderLines(entries, en) }],
          follow: true,
          hint: () => (en ? "Esc  Close" : "Esc  关闭"),
        });
      },
    });
  }

  return {
    getEntries: () => entries.slice(),
    record: (entry, opts) => record(entry, opts),
    clear: () => {
      entries = [];
      seenIds.clear();
      seenContent.clear();
      seenDeliveries.clear();
    },
    hide: () => {},
  };
}
