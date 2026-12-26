import { execFileSync, spawn } from "node:child_process";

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
export function connect(child, client) {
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
  let channel, owner, shared;
  let policy = mode;
  let generation = 0;
  const subagent = (ctx) => ctx?.agent?.kind === "sub";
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
  if (!tools?.length) return;
  pi.on("session_start", (_event, ctx) => {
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
      approval: tool.name === "shell_read" ? "read" : "exec",
      async execute(_id, params, signal, _update, ctx) {
        const args = { ...params };
        if ((tool.name === "admin_run" || tool.name === "shell_open") && !args.cwd) args.cwd = ctx.cwd;
        // A helper that crashed is replaced; the new one asks again.
        if (signal?.aborted) throw signal.reason ?? new Error("aborted");
        const id = syncOwner(ctx);
        const entry = group(ctx);
        if (!channel || channel.closed) {
          owner = id;
          channel = connect(start(ctx.cwd, entry.revoked ? "ask" : policy), label(ctx));
          if (subagent(ctx)) entry.subagents.add(revokeHelper);
        }
        const result = await channel.call(tool.name, args, label(ctx), signal);
        const text = (result?.content ?? []).map((c) => c.text ?? "").join("\n") || "(no output)";
        return { content: [{ type: "text", text }], details: {}, isError: result?.isError === true };
      },
    });
  }
}
