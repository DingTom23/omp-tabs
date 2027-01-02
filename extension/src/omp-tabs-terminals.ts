import { cut } from "./omp-tabs-look.ts";

// Interpret only the envelopes written by admin_broker.go. This state is
// local to the transcript. It never participates in routing or authorization.
export const WATCH_EVENT_TYPE = "omp-tabs-watch-event";
export const WATCH_WIDGET_KEY = "omp-tabs-watches";

export const sessionVerbs = new Map([
  ["shell_open", ["打开终端", "Open terminal"]],
  ["shell_send", ["输入", "Send"]],
  ["shell_read", ["读取终端", "Read terminal"]],
  ["shell_query", ["检索终端流", "Query stream"]],
  ["shell_watch", ["监控终端流", "Watch stream"]],
  ["shell_resize", ["调整终端大小", "Resize terminal"]],
  ["shell_close", ["关闭终端", "Close terminal"]],
]);

const key = (id) => (typeof id === "string" ? id.trim().replace(/^#/, "") : "");
const opened = /^(Terminal|Administrator terminal|Root terminal) ([a-f0-9]{8}) started: (.*)$/;
const closed = /^(Terminal|Administrator terminal|Root terminal) ([a-f0-9]{8}) closed$/;
const resized = /^(Terminal|Administrator terminal|Root terminal) ([a-f0-9]{8}) resized to (\d+)x(\d+)$/;
const exit = /^exit code (-?\d+) · ([\d.hmsµ]+) · ([\w.-]+) as (Administrator|root)$/;
const ended = /^\[session ([a-f0-9]{8}) exited with code (-?\d+)\]$/;
const waiting = /^\[still running after ([\d.hmsµ]+); call shell_read for more output\]$/;

function milliseconds(text) {
  let total = 0;
  for (const [, n, unit] of text.matchAll(/(\d+(?:\.\d+)?)(ms|µs|h|m|s)/g))
    total += Number(n) * { h: 3600000, m: 60000, s: 1000, ms: 1, µs: 0.001 }[unit];
  return total;
}

// Reserve short names in call order, even if two opens finish in reverse.
// Each row keeps its binding when a terminal exits or its ID is reused.
export function terminalHistory() {
  const sessions = new Map();
  let serial = 0;
  return {
    lookup(id) {
      return sessions.get(key(id));
    },
    bind(item) {
      const args = item.args ?? {};
      if (item.name === "shell_open") {
        item.terminal ??= { short: "T" + ++serial };
        item.terminal.admin = args.admin === true;
      } else if (sessionVerbs.has(item.name)) {
        const id = key(args.id);
        if (!id) return;
        if (!sessions.has(id)) sessions.set(id, { id, short: "T" + ++serial });
        item.terminal = sessions.get(id);
      }
    },
    register(item, id, admin) {
      const t = item.terminal;
      if (t.id === id) return;
      t.id = id;
      t.admin ||= admin;
      sessions.set(id, t);
    },
    reset() {
      sessions.clear();
      serial = 0;
    },
  };
}

export const privateText = (item) => {
  const args = item.args ?? {};
  if (item.name !== "shell_send" || args.ctrl_c) return "";
  if (typeof args.paste === "string" && args.paste) return args.paste;
  return typeof args.input === "string" ? args.input : "";
};
export const elevated = (item) => item.name === "admin_run" || item.terminal?.admin === true;
export const privateInput = (item) => privateText(item) !== "";
export const concealed = (item) => privateInput(item) && !item.reveal;

export function sendLabel(item) {
  const args = item.args ?? {};
  if (args.ctrl_c) return "Ctrl+C";
  if (Array.isArray(args.keys) && args.keys.length) {
    return args.keys.map((k) => plainLine(k, 24)).filter(Boolean).join(" ");
  }
  if (typeof args.paste === "string" && args.paste) {
    const n = Array.from(args.paste).length;
    return [(item.en ? "paste " : "粘贴 ") + n + (item.en ? " chars" : " 个字符"), args.enter === false ? "" : "↵"]
      .filter(Boolean)
      .join(" ");
  }
  const input = typeof args.input === "string" ? args.input : "";
  const n = Array.from(input).length;
  return [n ? n + (item.en ? " chars" : " 个字符") : "", args.enter === false ? "" : "↵"]
    .filter(Boolean)
    .join(" ");
}

export function readReceipt(item, text, history) {
  const { name, en } = item;
  const raw = text.replace(/\r\n?/g, "\n").replace(/\n$/, "");
  const cut = raw.indexOf("\n");
  const first = cut < 0 ? raw : raw.slice(0, cut);
  const body = cut < 0 ? "" : raw.slice(cut + 1);
  const receipt = {
    raw,
    output: raw,
    status: "",
    note: "",
    shell: "",
    code: undefined,
    cleanup: "",
    denied: false,
  };
  const fail = (zh, english) => {
    item.error = true;
    receipt.status = en ? english : zh;
  };
  if (name === "admin_run") {
    const [status, ...cleanup] = first.split(" · cleanup not confirmed: ");
    const run = exit.exec(status);
    const timeout = /^timed out after ([\d.hmsµ]+)$/.exec(status);
    if (run || timeout || status === "cancelled") {
      receipt.output = body;
      if (run) {
        receipt.shell = run[3];
        item.ms = milliseconds(run[2]);
        receipt.code = Number(run[1]);
        if (receipt.code !== 0) fail("失败", "failed");
      } else if (timeout) {
        item.ms = milliseconds(timeout[1]);
        fail("超时", "timed out");
      } else fail("已取消", "cancelled");
      if (cleanup.length) {
        receipt.cleanup = cleanup.join(" · cleanup not confirmed: ");
        fail("清理未确认", "cleanup unconfirmed");
      }
      return receipt;
    }
  }
  if (name === "shell_open") {
    const match = opened.exec(first);
    if (match) {
      history.register(item, match[2], match[1] !== "Terminal");
      if (!item.args?.command && /^(?:pwsh|powershell|cmd|bash|sh|zsh)$/.test(match[3])) receipt.shell = match[3];
      receipt.output = body;
    }
  }
  if (name === "shell_close") {
    const match = closed.exec(raw);
    if (match && match[2] === item.terminal?.id) {
      item.terminal.admin ||= match[1] !== "Terminal";
      receipt.output = "";
      receipt.note = en ? "Terminal closed" : "终端已关闭";
    }
  }
  if (name === "shell_resize") {
    const match = resized.exec(raw);
    if (match && match[2] === item.terminal?.id) {
      item.terminal.admin ||= match[1] !== "Terminal";
      receipt.output = "";
      receipt.note = (en ? "Resized to " : "已调整为 ") + match[3] + "x" + match[4];
    }
  }
  if (sessionVerbs.has(name) && name !== "shell_close") {
    const at = receipt.output.lastIndexOf("\n");
    const tail = receipt.output.slice(at + 1);
    const done = ended.exec(tail),
      more = waiting.exec(tail);
    if (more || (done && done[1] === item.terminal?.id)) {
      receipt.output = receipt.output.slice(0, Math.max(0, at));
      if (more) {
        receipt.note = en ? "Still running after " + more[1] : "等待 " + more[1] + " 后仍在运行";
      } else {
        receipt.code = Number(done[2]);
        receipt.note = (en ? "Terminal exited · code " : "终端已退出 · 退出码 ") + receipt.code;
        if (receipt.code !== 0) fail("退出码 " + receipt.code, "exit " + receipt.code);
      }
    }
    if (receipt.output === "(no new output)") receipt.output = "";
  }
  if (/^(?:\[cancelled\]|cancelled(?: before dispatch)?|aborted)$/i.test(raw)) {
    fail("已取消", "cancelled");
    receipt.output = "";
  } else if (
    /^(?:The user denied this request\.|the user declined the Windows UAC prompt|Request denied$)/i.test(raw)
  ) {
    receipt.denied = true;
    fail("已拒绝", "denied");
    receipt.output = "";
    receipt.note = en ? "Request denied · not executed" : "请求被拒绝 · 未执行";
  } else if (/^(?:terminal cleanup|process exit) not confirmed:/.test(raw)) {
    fail("清理未确认", "cleanup unconfirmed");
  }
  return receipt;
}

const WC = {
  reset: "\x1b[0m",
  dim: "\x1b[38;2;93;104;119m",
  muted: "\x1b[38;2;137;153;171m",
  accent: "\x1b[38;2;132;186;241m",
  amber: "\x1b[38;2;240;187;107m",
  red: "\x1b[38;2;242;133;128m",
  bright: "\x1b[38;2;215;225;237m",
};

const plainLine = (value, max = 200) => {
  const s = String(value ?? "")
    .replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return [...s].slice(0, max).join("");
};

function clockTime(ts) {
  if (!Number.isFinite(ts) || ts <= 0) return "";
  const d = new Date(ts);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}:${String(d.getSeconds()).padStart(2, "0")}`;
}

export function resizeLabel(item) {
  const args = item?.args ?? {};
  const cols = plainLine(args.cols, 8);
  const rows = plainLine(args.rows, 8);
  return cols && rows ? `${cols}x${rows}` : "";
}

export function queryLabel(item) {
  const args = item?.args ?? {};
  const mode = plainLine(typeof args.mode === "string" && args.mode ? args.mode : "tail", 16) || "tail";
  const parts = [mode];
  if (args.pattern) parts.push(plainLine(args.pattern, 32));
  if (mode === "slice" && (args.from_line || args.to_line)) {
    const from = plainLine(args.from_line || 1, 16) || "1";
    const to = plainLine(args.to_line || "end", 16) || "end";
    parts.push(`L${from}..${to}`);
  }
  return parts.join(" · ");
}

export function watchLabel(item) {
  const args = item?.args ?? {};
  const rawAction = typeof args.action === "string" && args.action ? args.action : "";
  const action = rawAction
    ? plainLine(rawAction, 16) || "?"
    : args.pattern || args.on_exit
      ? "add"
      : "list";
  const parts = [action];
  if (args.watch_id) parts.push(plainLine(args.watch_id, 16));
  if (action === "add") {
    const what = args.label || args.pattern || (args.on_exit ? "on_exit" : "");
    if (what) parts.push(plainLine(what, 32));
    if (args.wake === "passive") parts.push("passive");
  }
  return parts.join(" · ");
}

export function formatWatchSummary(ev, short, en = process.env.OMP_TABS_LANG !== "zh") {
  const target = plainLine(short || ev?.session || "?", 24) || "?";
  const label = plainLine(ev?.label || ev?.pattern || ev?.watch_id || (ev?.kind === "exit" ? "exit" : "watch"), 40);
  if (ev?.kind === "exit") {
    return `${target} · ${label} · ${en ? "exited code" : "已退出，退出码"} ${ev.exit_code ?? "?"}`;
  }
  const extra = ev?.coalesced > 0 ? ` (+${ev.coalesced})` : "";
  const preview = cut(plainLine(ev?.line ?? "", 96), 48);
  return `${target} · ${label} · L${ev?.seq ?? "?"}${extra}${preview ? "  " + preview : ""}`;
}

export function formatWatchEventMessage(ev, short, en = process.env.OMP_TABS_LANG !== "zh") {
  const target = plainLine(short || ev?.session || "?", 24) || "?";
  const id = plainLine(ev?.session || "", 24);
  const label = plainLine(ev?.label || ev?.pattern || ev?.watch_id || (ev?.kind === "exit" ? "exit" : "watch"), 60);
  const lines = [];
  if (ev?.kind === "exit") {
    lines.push(
      `[watch:${plainLine(ev.watch_id, 16)}] ${target} (${id}) · ${label} — process exited with code ${ev.exit_code ?? "?"} (total_lines=${ev.total_lines ?? 0})`,
    );
  } else {
    const coal = ev?.coalesced > 0 ? ` (+${ev.coalesced} more coalesced during cooldown)` : "";
    lines.push(
      `[watch:${plainLine(ev?.watch_id, 16)}] ${target} (${id}) · ${label} — matched at L${ev?.seq ?? "?"}${coal}`,
    );
    for (const l of Array.isArray(ev?.before) ? ev.before : []) {
      lines.push(`  L${l.seq}: ${plainLine(l.text, 240)}`);
    }
    if (ev?.line !== undefined && ev.line !== "") {
      lines.push(`> L${ev.seq}: ${plainLine(ev.line, 240)}`);
    }
    for (const l of Array.isArray(ev?.after) ? ev.after : []) {
      lines.push(`  L${l.seq}: ${plainLine(l.text, 240)}`);
    }
  }
  if (ev?.spool_path) lines.push(`spool: ${plainLine(ev.spool_path, 200)}`);
  const from = Math.max(1, (Number(ev?.seq) || Number(ev?.total_lines) || 1) - 10);
  const hint = en
    ? `Use shell_query(id="${id}", mode="slice", from_line=${from}) or shell_read(id="${id}") for more output.`
    : `可用 shell_query(id="${id}", mode="slice", from_line=${from}) 或 shell_read(id="${id}") 查看更多输出。`;
  lines.push(hint);
  return lines.join("\n");
}

export function formatWatchCardLines(ev, short, en = process.env.OMP_TABS_LANG !== "zh") {
  const target = plainLine(short || ev?.session || "?", 24) || "?";
  const label = plainLine(ev?.label || ev?.pattern || ev?.watch_id || (ev?.kind === "exit" ? "exit" : "watch"), 48);
  const time = clockTime(ev?.timestamp);
  const isErr = ev?.kind === "exit" && Boolean(ev.exit_code);
  const glyphColor = isErr ? WC.red : WC.amber;
  const meta =
    ev?.kind === "exit"
      ? `${en ? "exit" : "退出"} ${ev.exit_code ?? "?"}`
      : `L${ev?.seq ?? "?"}${ev?.coalesced > 0 ? ` (+${ev.coalesced})` : ""}`;
  const head = `${glyphColor}⚡${WC.reset} ${WC.bright}${target}${WC.reset} ${WC.dim}·${WC.reset} ${WC.accent}${label}${WC.reset} ${WC.dim}· ${meta}${time ? " · " + time : ""}${WC.reset}`;
  const lines = [head];
  for (const l of Array.isArray(ev?.before) ? ev.before : []) {
    lines.push(`  ${WC.dim}L${l.seq}: ${cut(plainLine(l.text, 160), 80)}${WC.reset}`);
  }
  if (ev?.kind !== "exit" && ev?.line) {
    lines.push(`  ${WC.bright}> L${ev.seq}: ${cut(plainLine(ev.line, 160), 80)}${WC.reset}`);
  }
  for (const l of Array.isArray(ev?.after) ? ev.after : []) {
    lines.push(`  ${WC.dim}L${l.seq}: ${cut(plainLine(l.text, 160), 80)}${WC.reset}`);
  }
  return lines;
}

export function formatWatchWidgetLines(watches, events, en = process.env.OMP_TABS_LANG !== "zh") {
  const wList = Array.isArray(watches) ? watches : [];
  const eList = Array.isArray(events) ? events : [];
  if (!wList.length && !eList.length) return [];
  const head = en
    ? `Watches ${wList.length} active · ${eList.length} event${eList.length === 1 ? "" : "s"} · /watches`
    : `监控 ${wList.length} 活跃 · ${eList.length} 事件 · /watches 查看`;
  const lines = [`${WC.dim}${head}${WC.reset}`];
  for (const ev of eList.slice(-3)) {
    const isErr = ev?.kind === "exit" && Boolean(ev.exit_code);
    const glyphColor = isErr ? WC.red : WC.amber;
    const summary = cut(formatWatchSummary(ev, ev.short, en), 72);
    const time = clockTime(ev?.timestamp);
    lines.push(`  ${glyphColor}⚡${WC.reset} ${WC.muted}${summary}${WC.reset}${time ? `  ${WC.dim}${time}${WC.reset}` : ""}`);
  }
  return lines;
}

export function formatWatchReaderLines(watches, events, en = process.env.OMP_TABS_LANG !== "zh") {
  const wList = Array.isArray(watches) ? watches : [];
  const eList = Array.isArray(events) ? events : [];
  if (!wList.length && !eList.length) {
    return [[en ? "No active watches or watch events in this session." : "当前会话没有活跃监控或触发事件。", "muted"]];
  }
  const lines = [];
  if (wList.length) {
    lines.push([en ? `Active watches (${wList.length})` : `活跃监控（${wList.length}）`, "accent"]);
    for (const w of wList) {
      const target = plainLine(w.short || w.session, 24);
      const desc = plainLine(w.label || w.pattern || (w.onExit ? "on_exit" : w.id), 64);
      lines.push([
        `  · ${w.id} [${target}] ${desc}  (${w.mode} · wake=${w.wake} · hits=${w.hits || 0})`,
        "text",
      ]);
    }
    if (eList.length) lines.push([""]);
  }
  if (eList.length) {
    lines.push([en ? `Recent events (${eList.length})` : `最近触发事件（${eList.length}）`, "warning"]);
    for (let i = 0; i < eList.length; i++) {
      const ev = eList[i];
      if (i > 0) lines.push([""]);
      const time = clockTime(ev.timestamp);
      const head = `⚡ ${formatWatchSummary(ev, ev.short, en)}${time ? " · " + time : ""}`;
      lines.push([head, ev.kind === "exit" && ev.exit_code ? "error" : "warning"]);
      for (const l of Array.isArray(ev.before) ? ev.before : []) {
        lines.push([`  L${l.seq}: ${plainLine(l.text, 200)}`, "dim"]);
      }
      if (ev.kind !== "exit" && ev.line) {
        lines.push([`> L${ev.seq}: ${plainLine(ev.line, 200)}`, "text"]);
      }
      for (const l of Array.isArray(ev.after) ? ev.after : []) {
        lines.push([`  L${l.seq}: ${plainLine(l.text, 200)}`, "dim"]);
      }
    }
  }
  return lines;
}
