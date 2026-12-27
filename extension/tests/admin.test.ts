import { expect, test } from "bun:test";
import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import { installAdmin, serverArgs } from "../src/omp-tabs-admin.ts";

const shellTools = [
  { name: "shell_open", description: "open", inputSchema: { type: "object" } },
  { name: "shell_read", description: "read", inputSchema: { type: "object" } },
  { name: "shell_query", description: "query", inputSchema: { type: "object" } },
  { name: "shell_watch", description: "watch", inputSchema: { type: "object" } },
  { name: "shell_send", description: "send", inputSchema: { type: "object" } },
];
const tools = [{ name: "admin_run", description: "run", inputSchema: { type: "object" } }, ...shellTools];

// A fake private server: it answers MCP over two pipes and counts calls, so
// a shared or a fresh server shows in the replies.
function fakeServer(log) {
  const child = new EventEmitter();
  child.stdin = new PassThrough();
  child.stdout = new PassThrough();
  child.id = log.started.length + 1;
  child.kill = () => child.emit("exit", 1);
  log.started.push(child);
  let calls = 0,
    buffer = "";
  const hung = [];
  const reply = (id, result) => child.stdout.write(JSON.stringify({ jsonrpc: "2.0", id, result }) + "\n");
  child.stdin.on("data", (chunk) => {
    buffer += chunk;
    for (let end; (end = buffer.indexOf("\n")) >= 0; ) {
      const m = JSON.parse(buffer.slice(0, end));
      buffer = buffer.slice(end + 1);
      log.messages.push({ server: child.id, ...m });
      if (m.method === "initialize") reply(m.id, { protocolVersion: "2025-06-18" });
      if (m.method === "omp-tabs/status") reply(m.id, { active: true, terminals: 2, granted: true });
      if (m.method === "omp-tabs/revoke") {
        if (log.revokeFails) {
          child.stdout.write(JSON.stringify({ jsonrpc: "2.0", id: m.id, error: { code: -32603, message: "no" } }) + "\n");
          continue;
        }
        // The elevated helper quits: what it was doing fails, the server stays.
        for (const id of hung.splice(0)) reply(id, { content: [{ type: "text", text: "helper stopped" }], isError: true });
        reply(m.id, { revoked: true });
      }
      if (m.method === "tools/call") {
        if (m.params.arguments.hang) {
          hung.push(m.id);
          continue;
        }
        calls++;
        const text = `server ${child.id} call ${calls}`;
        reply(m.id, { content: [{ type: "text", text }], isError: m.params.arguments.fail === true });
      }
    }
  });
  child.stdin.on("finish", () => {
    log.ended.push(child.id);
    child.emit("exit", 0);
  });
  return child;
}

let sessions = 0;
function session(log, agent = { kind: "main", id: "Main" }, mode = "ask", list = tools) {
  const commands = new Map(), notices = [], sentMessages = [], widgets = new Map(), renderers = new Map();
  const handlers = new Map(),
    registered = new Map();
  const pi = {
    on: (event, fn) => handlers.set(event, [...(handlers.get(event) ?? []), fn]),
    registerTool: (tool) => registered.set(tool.name, tool),
    registerCommand: (key, value) => commands.set(key, value),
    registerMessageRenderer: (type, fn) => renderers.set(type, fn),
    sendMessage: (msg, opts) => sentMessages.push({ msg, opts }),
    typebox: { Type: { Unsafe: (schema) => ({ unsafe: schema }) } },
  };
  installAdmin(pi, { exe: "omp-tabs.exe", mode, tools: list, start: (cwd, rule) => (log.modes.push(rule), log.cwds.push(cwd), fakeServer(log)) });
  let id = "11111111-" + ++sessions,
    name = "Fix the printer";
  const ui = {
    notify: (s) => notices.push(s),
    setWidget: (key, lines) => (lines ? widgets.set(key, lines) : widgets.delete(key)),
    custom: async (fn) => {
      const done = [];
      fn(null, null, null, (v) => done.push(v));
      return done;
    },
  };
  const ctx = () => ({
    cwd: "D:\\project",
    agent,
    mode: "tui",
    ui,
    sessionManager: { getSessionId: () => id, getSessionName: () => name },
  });
  return {
    registered, notices, sentMessages, widgets, renderers,
    changeId: (value) => (id = value),
    command: (args, select) => commands.get("admin").handler(args, {
      ...ctx(), mode: "tui", ui: { ...ui, select },
    }),
    watchesCommand: (args) => commands.get("watches").handler(args, ctx()),
    fire: (event, data = {}) => (handlers.get(event) ?? []).forEach((fn) => fn(data, ctx())),
    rename: (next) => (name = next),
    call: async (tool, args = {}, signal) => {
      const r = await registered.get(tool).execute("call", args, signal, undefined, ctx());
      return { text: r.content[0].text, isError: r.isError };
    },
  };
}

const newLog = () => ({ started: [], ended: [], messages: [], cwds: [], modes: [] });
const calls = (log) => log.messages.filter((m) => m.method === "tools/call");
const revokes = (log) => log.messages.filter((m) => m.method === "omp-tabs/revoke").map((m) => m.server);

test("tools come from the binary's catalog and stay top-level", () => {
  const s = session(newLog());
  expect([...s.registered.keys()]).toEqual(["admin_run", "shell_open", "shell_read", "shell_query", "shell_watch", "shell_send"]);
  const run = s.registered.get("admin_run");
  expect(run.loadMode).toBe("essential");
  expect(run.approval).toBe("exec");
  expect(run.label).toBe("Admin run");
  expect(run.parameters).toEqual({ unsafe: { type: "object" } });
  expect(s.registered.get("shell_open").label).toBe("Shell open");
  expect(s.registered.get("shell_open").approval).toBe("exec");
  expect(s.registered.get("shell_read").approval).toBe("read");
  expect(s.registered.get("shell_query").approval).toBe("read");
  expect(s.registered.get("shell_watch").approval).toBe("read");
});

test("terminals need no admin.mode, and the server matches the mode", async () => {
  expect(serverArgs(false, "off")).toEqual(["shell-mcp", "--private"]);
  expect(serverArgs(true, "bypass")).toEqual(["admin-mcp", "--private", "--mode=bypass"]);
  const log = newLog();
  const off = session(log, undefined, "off", shellTools);
  expect([...off.registered.keys()]).toEqual(["shell_open", "shell_read", "shell_query", "shell_watch", "shell_send"]);
  expect((await off.call("shell_open", {})).text).toBe("server 1 call 1");
  expect(log.modes).toEqual(["off"]);
  expect(calls(log)[0].params.arguments.cwd).toBe("D:\\project");
  await off.command("status");
  expect(off.notices.at(-1)).toContain("off");
});

test("one conversation keeps one server until it is replaced", async () => {
  const log = newLog();
  const s = session(log);
  expect(log.started.length).toBe(0); // nothing starts before the first request
  expect((await s.call("admin_run", { command: "whoami" })).text).toBe("server 1 call 1");
  expect((await s.call("admin_run", { command: "whoami" })).text).toBe("server 1 call 2");
  for (const event of ["session_switch", "session_branch", "session_tree", "session_clear", "session_shutdown"]) {
    const before = log.started.length;
    s.fire(event);
    await Bun.sleep(5);
    expect(log.ended).toContain(before);
    expect((await s.call("admin_run", { command: "whoami" })).text).toBe(`server ${before + 1} call 1`);
  }
  // Session start alone never drops a working channel.
  const current = log.started.length;
  s.fire("session_start");
  expect((await s.call("admin_run", { command: "whoami" })).text).toBe(`server ${current} call 2`);
});

test("a subagent's channel ends with its run, the main conversation's does not", async () => {
  const log = newLog();
  const main = session(log),
    sub = session(log, { kind: "sub", id: "0-Task" });
  await main.call("admin_run", { command: "x" });
  await sub.call("admin_run", { command: "x" });
  // A loop that pauses while the run goes on (a reminder, a retry, background
  // work) keeps the subagent's terminals.
  sub.fire("agent_end", { willContinue: true });
  await Bun.sleep(5);
  expect(log.ended).toEqual([]);
  expect((await sub.call("admin_run", { command: "x" })).text).toBe("server 2 call 2");
  main.fire("agent_end");
  sub.fire("agent_end");
  await Bun.sleep(5);
  expect(log.ended).toEqual([2]);
  expect((await main.call("admin_run", { command: "x" })).text).toBe("server 1 call 2");
  expect((await sub.call("admin_run", { command: "x" })).text).toBe("server 3 call 1");
});

test("/admin status never starts a process", async () => {
  const log = newLog();
  const s = session(log);
  await s.command("status");
  await s.command("revoke");
  expect(log.started).toHaveLength(0);
  await s.call("admin_run");
  await s.command("status");
  expect(s.notices.at(-1)).toContain("2");
  expect(calls(log)).toHaveLength(1);
});

test("/admin revoke ends only this conversation's Administrator side and asks again, including in bypass", async () => {
  const log = newLog();
  const a = session(log, undefined, "bypass"), b = session(log);
  await a.call("admin_run");
  await b.call("admin_run");
  const pending = a.call("shell_read", { hang: true });
  await Bun.sleep(5);
  await a.command("revoke");
  // The helper's pending request fails; the channel and its terminals stay.
  expect(await pending).toEqual({ text: "helper stopped", isError: true });
  await Bun.sleep(5);
  expect(revokes(log)).toEqual([1]);
  expect(log.ended).toEqual([]);
  expect((await b.call("admin_run")).text).toBe("server 2 call 2");
  expect((await a.call("admin_run")).text).toBe("server 1 call 2");
  // A server started again in this conversation asks as well; a new conversation follows the settings.
  a.fire("session_tree");
  await a.call("admin_run");
  a.fire("session_switch");
  await a.call("admin_run");
  expect(log.modes).toEqual(["bypass", "ask", "ask", "bypass"]);
});

test("a revoke in the main conversation reaches its subagents until the conversation is replaced", async () => {
  const log = newLog();
  const main = session(log, undefined, "bypass");
  const subagent = (n) => session(log, { kind: "sub", id: n + "-Task" }, "bypass");
  main.fire("session_start");
  const running = subagent(0);
  await running.call("admin_run");
  const pending = running.call("shell_read", { hang: true });
  await Bun.sleep(5);
  await main.command("revoke");
  // The running subagent loses its elevated side and keeps its terminals.
  expect(revokes(log)).toEqual([1]);
  expect(await pending).toEqual({ text: "helper stopped", isError: true });
  expect(log.ended).toEqual([]);
  expect((await running.call("admin_run")).text).toBe("server 1 call 2");
  // Later subagents, and a parked one that runs again, ask.
  await subagent(1).call("admin_run");
  running.fire("agent_end");
  await running.call("admin_run");
  // Rewinding the tree in place keeps the revoke.
  main.fire("session_tree");
  await subagent(2).call("admin_run");
  // A replaced main conversation follows the settings again.
  main.changeId("22222222-new");
  main.fire("session_switch");
  await subagent(3).call("admin_run");
  expect(log.modes).toEqual(["bypass", "ask", "ask", "ask", "bypass"]);
  // Another conversation's revoke never reaches these subagents.
  const other = session(log, undefined, "bypass");
  await other.command("revoke");
  main.fire("session_start");
  await subagent(4).call("admin_run");
  expect(log.modes.at(-1)).toBe("bypass");
});

test("a revoke the server can't answer closes the whole channel", async () => {
  const log = { ...newLog(), revokeFails: true };
  const s = session(log, undefined, "bypass");
  await s.call("admin_run");
  await s.command("revoke");
  await Bun.sleep(5);
  expect(log.ended).toEqual([1]);
  expect((await s.call("admin_run")).text).toBe("server 2 call 1");
  expect(log.modes).toEqual(["bypass", "ask"]);
});

test("menu cancellation keeps the channel, a stale menu cannot revoke another conversation", async () => {
  const log = newLog(), s = session(log);
  await s.call("admin_run");
  await s.command("", async (_title, items) => items[0]);
  expect((await s.call("admin_run")).text).toBe("server 1 call 2");
  expect(revokes(log)).toEqual([]);
  await s.command("", async (_title, items) => {
    s.fire("session_switch");
    await s.call("admin_run");
    return items[1];
  });
  // The menu belonged to the replaced conversation, so nothing was revoked.
  expect(revokes(log)).toEqual([]);
  expect((await s.call("admin_run")).text).toBe("server 2 call 2");
  await s.command("", async (_title, items) => items[1]);
  expect(revokes(log)).toEqual([2]);
  expect((await s.call("admin_run")).text).toBe("server 2 call 3");
  s.changeId("different");
  expect((await s.call("admin_run")).text).toBe("server 3 call 1");
});

test("other conversations and subagents never share a server", async () => {
  const log = newLog();
  const a = session(log),
    b = session(log),
    sub = session(log, { kind: "sub", id: "0-Task" });
  expect((await a.call("admin_run", { command: "x" })).text).toBe("server 1 call 1");
  expect((await b.call("admin_run", { command: "x" })).text).toBe("server 2 call 1");
  expect((await sub.call("admin_run", { command: "x" })).text).toBe("server 3 call 1");
  expect((await a.call("admin_run", { command: "x" })).text).toBe("server 1 call 2");
  a.fire("session_switch");
  expect((await b.call("admin_run", { command: "x" })).text).toBe("server 2 call 2");
});

test("the dialog names the conversation, and the working folder is filled in", async () => {
  const log = newLog();
  const s = session(log),
    sub = session(log, { kind: "sub", id: "0-Task" });
  await s.call("admin_run", { command: "x" });
  s.rename("Second title");
  await s.call("admin_run", { command: "x", cwd: "C:\\other" });
  await s.call("shell_send", { id: "ab12cd34", input: "y" });
  await sub.call("admin_run", { command: "x" });
  const sent = calls(log);
  expect(sent.map((m) => m.params._meta["omp-tabs/client"])).toEqual([
    "OMP Tabs · Fix the printer",
    "OMP Tabs · Second title",
    "OMP Tabs · Second title",
    "OMP Tabs · Fix the printer · 0-Task",
  ]);
  expect(sent.map((m) => m.params.arguments.cwd)).toEqual(["D:\\project", "C:\\other", undefined, "D:\\project"]);
  expect(log.cwds).toEqual(["D:\\project", "D:\\project"]);
  const init = log.messages.find((m) => m.method === "initialize");
  expect(init.params.clientInfo.name).toBe("OMP Tabs · Fix the printer");
});

test("errors stay errors, and an abort withdraws the request", async () => {
  const log = newLog();
  const s = session(log);
  expect(await s.call("admin_run", { command: "x", fail: true })).toEqual({ text: "server 1 call 1", isError: true });
  const stop = new AbortController();
  const pending = s.call("admin_run", { command: "x", hang: true }, stop.signal);
  await Bun.sleep(10);
  stop.abort(new Error("stopped"));
  expect(pending).rejects.toThrow("stopped");
  const hung = calls(log).at(-1).id;
  await Bun.sleep(10);
  expect(log.messages.at(-1)).toMatchObject({ method: "notifications/cancelled", params: { requestId: hung } });
  // The channel still works afterwards.
  expect((await s.call("admin_run", { command: "x" })).text).toBe("server 1 call 2");
});

test("a request in flight fails when the conversation changes, and a crashed server is replaced", async () => {
  const log = newLog();
  const s = session(log);
  const pending = s.call("admin_run", { command: "x", hang: true });
  await Bun.sleep(10);
  s.fire("session_switch");
  await expect(pending).rejects.toThrow(process.env.OMP_TABS_LANG === "zh" ? "终端通道已关闭" : "terminal channel closed");
  await s.call("admin_run", { command: "x" });
  log.started.at(-1).emit("exit", 3);
  expect((await s.call("admin_run", { command: "x" })).text).toBe("server 3 call 1");
});

test("watch notifications wake turns, notify passive events, manage /watches, and clear on switch", async () => {
  const log = newLog();
  const s = session(log);
  await s.call("shell_open", { command: "gdb" });
  const child = log.started.at(-1);
  expect(s.renderers.has("omp-tabs-watch-event")).toBe(true);

  child.stdout.write(JSON.stringify({
    jsonrpc: "2.0",
    method: "omp-tabs/watch_event",
    params: {
      watch_id: "w1",
      label: "bp",
      session: "abcd1234",
      kind: "match",
      seq: 12,
      line: "Breakpoint 1 hit",
      before: [{ seq: 11, text: "Continuing." }],
      after: [{ seq: 13, text: "(gdb)" }],
      wake: "turn",
      total_lines: 13,
      remaining_active: 1,
      timestamp: Date.now(),
    },
  }) + "\n");
  await Bun.sleep(10);
  expect(s.sentMessages.length).toBe(1);
  expect(s.sentMessages[0].opts).toEqual({ deliverAs: "aside", triggerTurn: true });
  expect(s.sentMessages[0].msg.customType).toBe("omp-tabs-watch-event");
  expect(s.sentMessages[0].msg.content).toContain("Breakpoint 1 hit");
  expect(s.widgets.has("omp-tabs-watches")).toBe(true);
  const rendered = s.renderers.get("omp-tabs-watch-event")(s.sentMessages[0].msg).join("\n");
  expect(rendered).toContain("Breakpoint 1 hit");

  // Passive event notifies without triggering a turn.
  child.stdout.write(JSON.stringify({
    jsonrpc: "2.0",
    method: "omp-tabs/watch_event",
    params: {
      watch_id: "w2",
      label: "frida",
      session: "abcd1234",
      kind: "match",
      seq: 20,
      line: "FRIDA: ping",
      wake: "passive",
      coalesced: 3,
      total_lines: 20,
      remaining_active: 1,
      timestamp: Date.now(),
    },
  }) + "\n");
  await Bun.sleep(10);
  expect(s.sentMessages.length).toBe(1);
  expect(s.notices.at(-1)).toContain("FRIDA: ping");

  // /watches hide, show, and clear.
  await s.watchesCommand("hide");
  expect(s.widgets.has("omp-tabs-watches")).toBe(false);
  await s.watchesCommand("show");
  expect(s.widgets.has("omp-tabs-watches")).toBe(true);
  await s.watchesCommand("clear");
  expect(s.widgets.has("omp-tabs-watches")).toBe(false);

  // Switching session clears active watches and widget.
  s.fire("session_switch");
  expect(s.widgets.has("omp-tabs-watches")).toBe(false);
});
