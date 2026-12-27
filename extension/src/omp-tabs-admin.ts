import { execFileSync, spawn } from "node:child_process";
import {
  WATCH_EVENT_TYPE,
  WATCH_WIDGET_KEY,
  formatWatchCardLines,
  formatWatchEventMessage,
  formatWatchReaderLines,
  formatWatchSummary,
  formatWatchWidgetLines,
} from "./omp-tabs-terminals.ts";
import { reader } from "./omp-tabs-views.ts";

// Interactive terminals and Administrator tools, one private channel per
// conversation. On Linux, Administrator means root.
//
// OMP binds extension factories to every session, subagents included, so the
// state in installAdmin belongs to one conversation. Its first terminal or
// Administrator request starts a private `omp-tabs shell-mcp`, or with
// admin.mode `omp-tabs admin-mcp`. Terminals run in that process at the
// user's own privilege. Administrator requests go on to an elevated helper of
// its own, where "Allow for this conversation" lives. Replacing or ending the
// conversation closes the channel with all its terminals and the grant; /admin
// revoke ends only the elevated helper. Nothing here passes through OMP's MCP
// servers, which OMP shares between sessions.

const zh = process.env.OMP_TABS_LANG === "zh";
const closedText = zh ? "这个对话的终端通道已关闭" : "this conversation's terminal channel closed";

const catalogs = new Map();

// Subagents run in the main conversation's process, so a revoke there reaches
// them through this state, keyed by the main session id: running subagents
// lose their elevated side and later ones start asking. Replacing the main
// conversation drops its entry.
const conversations = new Map();
let mainId;
function conversation(id) {
  let entry = conversations.get(id);
  if (!entry) conversations.set(id, (entry = { id, revoked: false, subagents: new Set() }));
  return entry;
}

// The tool definitions come from the binary, so they never drift from the server.
export function toolCatalog(exe, admin) {
  if (catalogs.has(admin)) return catalogs.get(admin);
  let tools = null;
  try {
    const out = execFileSync(exe, ["tool-catalog", ...(admin ? ["--admin"] : [])], { encoding: "utf8", windowsHide: true, timeout: 15000 });
    tools = JSON.parse(out).tools ?? null;
  } catch {
    tools = null;
  }
  catalogs.set(admin, tools);
  return tools;
}

// serverArgs starts terminals only, or with admin.mode also the Administrator side.
export function serverArgs(admin, policy) {
  return admin ? ["admin-mcp", "--private", "--mode=" + policy] : ["shell-mcp", "--private"];
}

function startServer(exe, admin, policy, cwd) {
  const child = spawn(exe, serverArgs(admin, policy), {
    cwd,
    stdio: ["pipe", "pipe", "ignore"],
    windowsHide: true,
  });
  child.unref();
  return child;
}

// connect speaks newline-delimited JSON-RPC (MCP) to one private server.
export function connect(child, client, onNotify?) {
  const waiting = new Map();
  let killTimer;
  let seq = 0,
    buffer = "",
    closed = false;
  const fail = (error) => {
    closed = true;
    for (const w of waiting.values()) w.reject(error);
    waiting.clear();
  };
  const send = (message) => {
    if (!closed) child.stdin.write(JSON.stringify(message) + "\n");
  };
  const disconnect = (error) => {
    if (closed) return;
    fail(error);
    child.stdin.end();
    if (child.exitCode == null) {
      killTimer = setTimeout(() => child.kill(), 5000);
      killTimer.unref?.();
    }
  };
  child.stdin.on("error", disconnect);
  child.stdout.on("error", disconnect);
  child.stdout.on("end", () => disconnect(new Error(closedText)));
  child.stdout.setEncoding("utf8");
  child.stdout.on("data", (chunk) => {
    buffer += chunk;
    for (let end; (end = buffer.indexOf("\n")) >= 0; ) {
      const line = buffer.slice(0, end);
      buffer = buffer.slice(end + 1);
      let message;
      try {
        message = JSON.parse(line);
      } catch {
        disconnect(new Error("Invalid terminal channel response"));
        return;
      }
      if (message.method && message.id === undefined) {
        onNotify?.(message.method, message.params);
        continue;
      }
      const w = waiting.get(message.id);
      if (!w) continue;
      waiting.delete(message.id);
      if (message.error) w.reject(new Error(String(message.error.message)));
      else w.resolve(message.result);
    }
  });
  child.on("error", disconnect);
  child.on("exit", () => {
    clearTimeout(killTimer);
    fail(new Error(closedText));
  });

  function request(method, params, signal) {
    return new Promise((resolve, reject) => {
      if (closed) return reject(new Error(closedText));
      if (signal?.aborted) return reject(signal.reason ?? new Error("aborted"));
      const id = ++seq;
      const abort = () => {
        if (!waiting.delete(id)) return;
        // The server withdraws the request, which also closes its dialog.
        send({ jsonrpc: "2.0", method: "notifications/cancelled", params: { requestId: id } });
        reject(signal.reason ?? new Error("aborted"));
      };
      const settle = (fn) => (value) => {
        signal?.removeEventListener("abort", abort);
        fn(value);
      };
      waiting.set(id, { resolve: settle(resolve), reject: settle(reject) });
      signal?.addEventListener("abort", abort, { once: true });
      send({ jsonrpc: "2.0", id, method, params });
    });
  }

  const ready = request("initialize", {
    protocolVersion: "2025-06-18",
    capabilities: {},
    clientInfo: { name: client, version: "" },
  }).then(() => send({ jsonrpc: "2.0", method: "notifications/initialized" }));
  const initTimer = setTimeout(() => {
    fail(new Error("Terminal channel initialization timed out"));
    child.kill();
  }, 15000);
  initTimer.unref?.();
  ready.then(() => clearTimeout(initTimer), (error) => {
    clearTimeout(initTimer);
    disconnect(error);
  });

  return {
    get closed() {
      return closed;
    },
    async status() {
      const timeout = AbortSignal.timeout(1500);
      await ready;
      return request("omp-tabs/status", {}, timeout);
    },
    async revoke() {
      await ready;
      return request("omp-tabs/revoke", {}, AbortSignal.timeout(10000));
    },
    async call(name, args, label, signal) {
      await ready;
      return request("tools/call", { name, arguments: args, _meta: { "omp-tabs/client": label } }, signal);
    },
    close() {
      // End of input stops the server, its helper and the terminals it owns.
      disconnect(new Error(closedText));
    },
  };
}

// label names the conversation in the approval dialog.
function label(ctx) {
  const sm = ctx.sessionManager;
  const title = String(sm?.getSessionName?.() ?? "")
    .trim()
    .split(/\r?\n/, 1)[0]
    .slice(0, 60);
  let name = "OMP Tabs · " + (title || String(sm?.getSessionId?.() ?? "").slice(0, 8) || "?");
  if (ctx.agent?.kind === "sub") name += " · " + ctx.agent.id;
  return name;
}

export function installAdmin(pi, { exe, mode, tools, start = (cwd, policy) => startServer(exe, mode === "ask" || mode === "bypass", policy, cwd) }) {
  const enabled = mode === "ask" || mode === "bypass";
  tools ??= exe ? toolCatalog(exe, enabled) : null;
  let channel, owner, shared, ownerCtx;
  let policy = mode;
  let generation = 0;
  let watchEvents = [];
  const activeWatches = new Map();
  const terminalShorts = new Map();
  let terminalSerial = 0;
  let watchHidden = false;
  let watchWidgetShown = false;
  let watchWidgetText = "";
  const en = !zh;
  const subagent = (ctx) => ctx?.agent?.kind === "sub";
  function renderWatchWidget(force = false) {
    const ui = ownerCtx?.ui;
    if (!ui?.setWidget) return;
    if (watchHidden || (!activeWatches.size && !watchEvents.length)) {
      if (watchWidgetShown || force) {
        try {
          ui.setWidget(WATCH_WIDGET_KEY, undefined);
        } catch {}
        watchWidgetShown = false;
        watchWidgetText = "";
      }
      return;
    }
    const lines = formatWatchWidgetLines([...activeWatches.values()], watchEvents, en);
    const key = lines.join("\n");
    if (!force && key === watchWidgetText) return;
    watchWidgetText = key;
    try {
      ui.setWidget(WATCH_WIDGET_KEY, lines, { placement: "aboveEditor" });
      watchWidgetShown = true;
    } catch {}
  }
  function clearWatchesState() {
    watchEvents = [];
    activeWatches.clear();
    terminalShorts.clear();
    terminalSerial = 0;
    renderWatchWidget(true);
  }
  function handleWatchEvent(gen, ev) {
    if (gen !== generation || !ev || typeof ev !== "object") return;
    const sessionId = String(ev.session ?? "").trim().replace(/^#/, "");
    const short = terminalShorts.get(sessionId) || sessionId || "?";
    const entry = { ...ev, session: sessionId, short };
    watchEvents.push(entry);
    if (watchEvents.length > 80) watchEvents = watchEvents.slice(-80);
    if (entry.kind === "exit") {
      for (const [k, w] of activeWatches) {
        if (w.session === sessionId) activeWatches.delete(k);
      }
    } else if (entry.watch_id) {
      const key = `${sessionId}:${entry.watch_id}`;
      const existing = activeWatches.get(key);
      if (existing) {
        existing.hits = (existing.hits || 0) + 1 + (Number(entry.coalesced) || 0);
        if (existing.mode === "once" || entry.remaining_active === 0) activeWatches.delete(key);
      }
    }
    renderWatchWidget();
    if (entry.wake === "passive") {
      ownerCtx?.ui?.notify?.(
        (en ? "Watch: " : "监控触发：") + formatWatchSummary(entry, short, en),
        entry.kind === "exit" && entry.exit_code ? "warning" : "info",
      );
      return;
    }
    if (typeof pi.sendMessage === "function") {
      pi.sendMessage(
        {
          customType: WATCH_EVENT_TYPE,
          content: formatWatchEventMessage(entry, short, en),
          display: true,
          attribution: "agent",
          details: entry,
        },
        { deliverAs: "aside", triggerTurn: true },
      );
    } else {
      ownerCtx?.ui?.notify?.(
        (en ? "Watch: " : "监控触发：") + formatWatchSummary(entry, short, en),
        "info",
      );
    }
  }
  // The main conversation this session belongs to. A subagent joins the one
  // that is current when it first needs it.
  const group = (ctx) => {
    if (subagent(ctx)) return (shared ??= conversation(mainId));
    mainId = ctx?.sessionManager?.getSessionId?.();
    if (shared?.id !== mainId) {
      if (shared) conversations.delete(shared.id);
      shared = conversation(mainId);
    }
    return shared;
  };
  function close() {
    generation++;
    channel?.close();
    channel = undefined;
    owner = undefined;
    shared?.subagents.delete(revokeHelper);
    clearWatchesState();
  }
  // A manual revoke also overrides configured bypass until the next conversation.
  // Rewinding the tree or clearing context in place must not undo that choice.
  const reset = (_event, ctx) => {
    close();
    policy = mode;
    if (subagent(ctx)) return;
    // The main conversation was replaced or ended, and its revoke with it.
    if (shared) conversations.delete(shared.id);
    shared = undefined;
    mainId = ctx?.sessionManager?.getSessionId?.();
  };
  const syncOwner = (ctx) => {
    const id = ctx.sessionManager?.getSessionId?.();
    if (channel && id !== owner) close();
    return id;
  };
  // Revoking ends the elevated helper with its terminals and grant. The
  // session's own terminals stay open; if the server can't be asked, it is
  // closed with everything in it.
  async function revokeHelper() {
    policy = "ask";
    const current = channel;
    if (current && !current.closed) {
      try {
        await current.revoke();
      } catch {
        if (current === channel) close();
      }
    }
  }
  // The main conversation's revoke also reaches its subagents.
  const revoke = async (ctx) => {
    const entry = group(ctx);
    entry.revoked = true;
    await Promise.all([revokeHelper(), ...[...entry.subagents].map((helper) => helper())]);
    ctx.ui.notify(zh ? "已撤销本次对话的授权，并关闭了管理员终端，普通终端不受影响。下次管理员请求需要确认。" :
      "Grant revoked and Administrator terminals closed; other terminals stay open. The next Administrator request will ask.", "info");
  };
  pi.registerCommand("admin", {
    description: zh ? "查看本对话的管理员状态或撤销授权" : "Inspect or revoke this conversation's Administrator access",
    handler: async (args, ctx) => {
      const op = (args ?? "").trim().toLowerCase();
      if (!enabled || !tools?.length) {
        ctx.ui.notify(!enabled ? (zh ? "管理员工具已关闭（off）" : "Administrator tools are off") :
          (zh ? "无法加载管理员工具" : "Administrator tools unavailable"), "warning");
        return;
      }
      syncOwner(ctx);
      if (op === "revoke") return revoke(ctx);
      if (op && op !== "status") return ctx.ui.notify("/admin · /admin status · /admin revoke", "warning");
      const before = generation;
      const current = channel;
      let state;
      try {
        state = current && !current.closed ? await current.status() : { active: false };
      } catch {
        state = null;
      }
      if (before !== generation || current !== channel) return;
      const rule = policy === "bypass" ? "bypass" : state?.granted ?
        (zh ? "本次对话已允许" : "allowed for this conversation") : "ask";
      const status = !state ? (zh ? "状态未知" : "status unknown") :
        state.starting ? (zh ? "正在连接" : "connecting") :
        state.active ? (zh ? "已连接 · 管理员终端 " : "connected · Administrator terminals ") + state.terminals :
        (zh ? "未连接" : "disconnected");
      const title = (zh ? "管理员 · " : "Admin · ") + rule + " · " + status;
      if (op || ctx.mode !== "tui" || (!channel && policy !== "bypass")) {
        ctx.ui.notify(title + " · /admin revoke", "info");
        return;
      }
      const action = zh ? "撤销授权并关闭本对话的管理员终端" : "Revoke and close this conversation's Administrator terminals";
      const choice = await ctx.ui.select(title, [zh ? "返回" : "Back", action]);
      if (choice === action && generation === before && current === channel) await revoke(ctx);
    },
  });
  pi.registerCommand("watches", {
    description: zh ? "查看或管理当前会话的终端流监控" : "Inspect or manage terminal stream watches",
    handler: async (args, ctx) => {
      ownerCtx = ctx;
      const op = String(args ?? "").trim().toLowerCase();
      if (op === "hide") {
        watchHidden = true;
        renderWatchWidget(true);
        ctx.ui?.notify?.(en ? "Watch bar hidden. Run /watches show to restore it." : "已隐藏监控栏，可用 /watches show 恢复。", "info");
        return;
      }
      if (op === "show") {
        watchHidden = false;
        renderWatchWidget(true);
        ctx.ui?.notify?.(en ? "Watch bar shown." : "已显示监控栏。", "info");
        return;
      }
      if (op === "clear") {
        watchEvents = [];
        renderWatchWidget(true);
        ctx.ui?.notify?.(en ? "Cleared watch event history." : "已清空监控事件记录。", "info");
        return;
      }
      if (op) {
        ctx.ui?.notify?.("/watches · /watches hide · /watches show · /watches clear", "warning");
        return;
      }
      if (ctx.mode === "tui" && typeof ctx.ui?.custom === "function") {
        const title = en
          ? `Watches · ${activeWatches.size} active · ${watchEvents.length} events`
          : `终端流监控 · ${activeWatches.size} 活跃 · ${watchEvents.length} 事件`;
        await reader(ctx, title, formatWatchReaderLines([...activeWatches.values()], watchEvents, en));
        return;
      }
      ctx.ui?.notify?.(
        en
          ? `Watches: ${activeWatches.size} active, ${watchEvents.length} event(s)`
          : `终端流监控：${activeWatches.size} 活跃，${watchEvents.length} 事件`,
        "info",
      );
    },
  });
  if (typeof pi.registerMessageRenderer === "function") {
    try {
      pi.registerMessageRenderer(WATCH_EVENT_TYPE, (message) => {
        const d = message?.details && typeof message.details === "object" ? message.details : {};
        return formatWatchCardLines(d, d.short, en);
      });
    } catch {
      /* ignore hosts without renderer registry */
    }
  }
  if (!tools?.length) return;
  pi.on("session_start", (_event, ctx) => {
    ownerCtx = ctx;
    if (!subagent(ctx)) group(ctx);
  });
  for (const event of ["session_switch", "session_branch", "session_shutdown"]) pi.on(event, reset);
  for (const event of ["session_tree", "session_clear"]) pi.on(event, close);
  // OMP parks a finished subagent instead of ending its session. A loop that
  // pauses while the run goes on (willContinue) keeps its terminals.
  pi.on("agent_end", (event, ctx) => {
    if (subagent(ctx) && !event?.willContinue) reset(event, ctx);
  });
  for (const tool of tools) {
    pi.registerTool({
      name: tool.name,
      label: tool.name.replace(/^admin_/, "Admin ").replace(/^shell_/, "Shell ").replaceAll("_", " "),
      description: tool.description,
      parameters: pi.typebox.Type.Unsafe(tool.inputSchema),
      loadMode: "essential",
      approval:
        tool.name === "shell_read" || tool.name === "shell_query" || tool.name === "shell_watch"
          ? "read"
          : "exec",
      async execute(_id, params, signal, _update, ctx) {
        ownerCtx = ctx;
        const args = { ...params };
        if ((tool.name === "admin_run" || tool.name === "shell_open") && !args.cwd) args.cwd = ctx.cwd;
        // A helper that crashed is replaced; the new one asks again.
        if (signal?.aborted) throw signal.reason ?? new Error("aborted");
        const id = syncOwner(ctx);
        const entry = group(ctx);
        if (!channel || channel.closed) {
          owner = id;
          const gen = generation;
          channel = connect(start(ctx.cwd, entry.revoked ? "ask" : policy), label(ctx), (method, msgParams) => {
            if (method === "omp-tabs/watch_event") handleWatchEvent(gen, msgParams);
          });
          if (subagent(ctx)) entry.subagents.add(revokeHelper);
        }
        const result = await channel.call(tool.name, args, label(ctx), signal);
        const text = (result?.content ?? []).map((c) => c.text ?? "").join("\n") || "(no output)";
        const isError = result?.isError === true;
        if (!isError) {
          if (tool.name === "shell_open") {
            const m = /^(?:Terminal|Administrator terminal|Root terminal) ([a-f0-9]{8}) started:/.exec(text);
            if (m && !terminalShorts.has(m[1])) terminalShorts.set(m[1], "T" + ++terminalSerial);
          } else if (tool.name === "shell_close") {
            const m = /^(?:Terminal|Administrator terminal|Root terminal) ([a-f0-9]{8}) closed$/.exec(text);
            if (m) {
              for (const [k, w] of activeWatches) {
                if (w.session === m[1]) activeWatches.delete(k);
              }
              renderWatchWidget();
            }
          } else if (tool.name === "shell_watch") {
            const sid = String(args.id ?? "").trim().replace(/^#/, "");
            const added = /^Watch (w\d+) added on ([a-f0-9]+)/.exec(text);
            if (added) {
              const wSession = added[2];
              const wId = added[1];
              activeWatches.set(`${wSession}:${wId}`, {
                session: wSession,
                short: terminalShorts.get(wSession) || wSession,
                id: wId,
                label: args.label || "",
                pattern: args.pattern || "",
                onExit: args.on_exit === true,
                mode: args.mode || "once",
                wake: args.wake || "turn",
                hits: 0,
              });
              renderWatchWidget();
            } else if (/^Watch (w\d+) removed from /.test(text)) {
              const removed = /^Watch (w\d+) removed from ([a-f0-9]+)/.exec(text);
              if (removed) activeWatches.delete(`${removed[2]}:${removed[1]}`);
              renderWatchWidget();
            } else if (/^Cleared \d+ watch/.test(text) && sid) {
              for (const [k, w] of activeWatches) {
                if (w.session === sid) activeWatches.delete(k);
              }
              renderWatchWidget();
            }
          }
        }
        return { content: [{ type: "text", text }], details: {}, isError };
      },
    });
  }
}
