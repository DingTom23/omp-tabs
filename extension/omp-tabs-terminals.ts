// Interpret only the envelopes written by admin_broker.go. This state is
// local to the transcript. It never participates in routing or authorization.
export const sessionVerbs = new Map([
  ["shell_open", ["打开终端", "Open terminal"]],
  ["shell_send", ["输入", "Send"]],
  ["shell_read", ["读取终端", "Read terminal"]],
  ["shell_close", ["关闭终端", "Close terminal"]],
]);

const key = (id) => (typeof id === "string" ? id.trim().replace(/^#/, "") : "");
const opened = /^(Terminal|Administrator terminal|Root terminal) ([a-f0-9]{8}) started: (.*)$/;
const closed = /^(Terminal|Administrator terminal|Root terminal) ([a-f0-9]{8}) closed$/;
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

export const elevated = (item) => item.name === "admin_run" || item.terminal?.admin === true;
export const privateInput = (item) =>
  item.name === "shell_send" && !item.args?.ctrl_c && typeof item.args?.input === "string" && !!item.args.input;
export const concealed = (item) => privateInput(item) && !item.reveal;

export function sendLabel(item) {
  const args = item.args ?? {};
  if (args.ctrl_c) return "Ctrl+C";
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
