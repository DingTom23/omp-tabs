// Persistent IRC visibility on the main page. OMP removes live irc_message
// cards after ~10 seconds (or once more than four arrive). Capture them from
// the card painter, message_end, outgoing agent:// writes, and session history
// without writing to session JSONL or changing model context.
import { isAgentMessage } from "./omp-tabs-folds.ts";
import { cut, wrapPainter } from "./omp-tabs-look.ts";
import { labelParty } from "./omp-tabs-mesh.ts";
import { reader } from "./omp-tabs-views.ts";

export const WIDGET_KEY = "omp-tabs-irc";
export const IRC_TYPES = new Set([
  "irc:incoming",
  "irc:autoreply",
  "irc:relay",
  "irc:workpool",
]);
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

function contentKey(entry) {
  return [
    entry.kind || "relay",
    entry.from || "",
    entry.to || "",
    Math.floor((Number(entry.ts) || 0) / 1000),
    bodyHash(entry),
  ].join("|");
}

export function ircKey(entry) {
  if (entry?.id) return "id:" + String(entry.id);
  return "c:" + contentKey(entry ?? {});
}

const kindMap = {
  "irc:incoming": "incoming",
  "irc:autoreply": "autoreply",
  "irc:relay": "relay",
  "irc:workpool": "workpool",
};

export function extractIrcFromMessage(message, en = process.env.OMP_TABS_LANG !== "zh", resolve) {
  if (!message || typeof message !== "object") return null;
  const main = en ? "main" : "主会话";
  if (message.role === "user" && message.parentIrc && typeof message.parentIrc === "object") {
    const p = message.parentIrc;
    const body = String(p.body ?? "").trim();
    if (!body) return null;
    const from = plain(labelParty(p.from || "parent", resolve, main, en), 40) || "parent";
    return {
      kind: "incoming",
      from,
      to: main,
      body,
      ts: Number(message.timestamp) || Date.now(),
    };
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
  const from = plain(kind === "workpool" ? rawFrom : labelParty(rawFrom, resolve, main, en), 40) || "?";
  const rawTo = kind === "incoming" ? d.to || main : d.toLabel || d.to || main;
  const to = plain(labelParty(rawTo, resolve, main, en), 40) || main;
  return {
    ...(typeof d.id === "string" && d.id ? { id: d.id } : {}),
    kind,
    from,
    to,
    body,
    ...(d.replyTo ? { replyTo: true } : {}),
    ...(d.mode ? { mode: plain(d.mode, 24) } : {}),
    ts: Number(message.timestamp) || Date.now(),
  };
}

export function extractIrcFromCard(msg, en = process.env.OMP_TABS_LANG !== "zh", resolve) {
  if (!msg || typeof msg !== "object") return null;
  const body = String(msg.body ?? "").trim();
  if (!body) return null;
  const main = en ? "main" : "主会话";
  const kind = msg.kind || "relay";
  const rawFrom = kind === "workpool" ? `pool:${msg.pool || msg.from || "?"}` : msg.from || "?";
  const from = plain(kind === "workpool" ? rawFrom : labelParty(rawFrom, resolve, main, en), 40) || "?";
  const rawTo = msg.toLabel || msg.to || main;
  const to = plain(labelParty(rawTo, resolve, main, en), 40) || main;
  return {
    ...(typeof msg.id === "string" && msg.id ? { id: msg.id } : {}),
    kind,
    from,
    to,
    body,
    ...(msg.replyTo ? { replyTo: true } : {}),
    ...(msg.mode ? { mode: plain(msg.mode, 24) } : {}),
    ts: Number(msg.timestamp) || Date.now(),
  };
}

export function extractIrcFromWrite(
  args,
  result,
  isError = false,
  en = process.env.OMP_TABS_LANG !== "zh",
  ts = Date.now(),
  resolve,
) {
  if (!isAgentMessage("write", args)) return null;
  const body = String(args?.content ?? "").trim();
  if (!body) return null;
  const main = en ? "main" : "主会话";
  const msg = result?.details?.message;
  const target = String(args.path).trim().replace(/^agent:\/\//i, "").split(/[?#]/, 1)[0];
  const to = plain(labelParty(msg?.toLabel || msg?.to || target || "?", resolve, main, en), 40) || "?";
  const failed = Boolean(isError || result?.isError);
  return {
    kind: "outgoing",
    from: main,
    to,
    body,
    ...(failed ? { error: true } : {}),
    ts: Number(ts) || Date.now(),
  };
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
    if (entry.kind === "workpool" && entry.mode) meta.push(entry.mode);
    if (entry.replyTo) meta.push("reply");
    if (entry.error) meta.push(en ? "failed" : "失败");
    const head = `◇ ${directionLabel(entry)}${meta.length ? "  ·  " + meta.join(" · ") : ""}`;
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
  const onMessage = typeof options.onMessage === "function" ? options.onMessage : undefined;
  const main = en ? "main" : "主会话";
  let owner = null;
  let entries = [];
  const seenIds = new Set();
  const seenContent = new Set();
  let hidden = false;
  let widgetShown = false;
  let widgetText = "";
  let flushQueued = false;
  let restorePainter;
  let attached = false;

  function renderWidget(force = false) {
    const ui = owner?.ui;
    if (!ui?.setWidget) return;
    if (hidden || !entries.length) {
      if (widgetShown || force) {
        try {
          ui.setWidget(WIDGET_KEY, undefined);
        } catch {}
        widgetShown = false;
        widgetText = "";
      }
      return;
    }
    const lines = formatIrcWidgetLines(entries, en);
    const key = lines.join("\n");
    if (!force && key === widgetText) return;
    widgetText = key;
    try {
      ui.setWidget(WIDGET_KEY, lines, { placement: "aboveEditor" });
      widgetShown = true;
    } catch {}
  }

  function scheduleRender() {
    if (flushQueued) return;
    flushQueued = true;
    queueMicrotask(() => {
      flushQueued = false;
      renderWidget();
    });
  }

  function normalizeEntry(entry) {
    if (!entry) return entry;
    const copy = { ...entry };
    if (typeof copy.from === "string") copy.from = labelParty(copy.from, resolve, main, en);
    if (typeof copy.to === "string") copy.to = labelParty(copy.to, resolve, main, en);
    return copy;
  }

  function record(entry, { show = true, defer = false, notify = true } = {}) {
    if (!entry) return false;
    entry = normalizeEntry(entry);
    const ck = contentKey(entry);
    if (entry.id && seenIds.has(entry.id)) return false;
    if (seenContent.has(ck)) return false;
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
    entries.push(entry);
    if (entries.length > MAX_IRC) entries.splice(0, entries.length - MAX_IRC);
    if (show) hidden = false;
    if (defer) scheduleRender();
    else renderWidget();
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
    hidden = false;
    widgetText = "";
    owner = ctx ?? owner;
    renderWidget(true);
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
        const extracted = extractIrcFromMessage(msg, en, resolve);
        if (extracted) record(extracted, { show: true, defer: true, notify: false });
      }
    } catch {
      /* older host or empty session */
    }
    renderWidget();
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
            const entry = extractIrcFromCard(msg, en, resolve);
            if (entry) record(entry, { show: true, defer: true });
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
    hidden = false;
    entries = [];
    seenIds.clear();
    seenContent.clear();
    widgetText = "";
    renderWidget(true);
    owner = null;
  });
  onMain("message_end", (ev, ctx) => {
    owner = ctx;
    const entry = extractIrcFromMessage(ev?.message, en, resolve);
    if (entry) record(entry, { show: true });
  });
  // Remember args from start so tool_execution_end can extract outgoing agent:// messages
  // even when OMP omits args on the end event.
  const pendingWrites = new Map();
  onMain("tool_execution_start", (ev) => {
    if (ev?.toolCallId && isAgentMessage(ev.toolName, ev.args)) {
      pendingWrites.set(ev.toolCallId, ev.args);
    }
  });
  onMain("tool_execution_end", (ev, ctx) => {
    owner = ctx;
    if (ev?.toolName && ev.toolName !== "write") return;
    const args = ev?.args ?? pendingWrites.get(ev?.toolCallId);
    pendingWrites.delete(ev?.toolCallId);
    const entry = extractIrcFromWrite(args, ev?.result, ev?.isError, en, Date.now(), resolve);
    if (entry) record(entry, { show: true });
  });

  if (typeof pi.registerCommand === "function") {
    pi.registerCommand("irc", {
      description: en ? "Show or hide IRC messages between sessions" : "查看或隐藏会话间 IRC 消息",
      handler: async (args, ctx) => {
        if (ctx?.mode !== "tui" || ctx?.agent?.kind !== "main") return;
        owner = ctx;
        const cmd = String(args ?? "").trim().toLowerCase();
        if (cmd === "hide" || cmd === "clear") {
          hidden = true;
          renderWidget(true);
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
      widgetText = "";
      renderWidget(true);
    },
    hide: () => {
      hidden = true;
      renderWidget(true);
    },
  };
}
