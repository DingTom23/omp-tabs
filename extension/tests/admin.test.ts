import { expect, test } from "bun:test";
import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import { installAdmin } from "../omp-tabs-admin.ts";

const tools = [
  { name: "admin_run", description: "run", inputSchema: { type: "object" } },
  { name: "admin_shell_read", description: "read", inputSchema: { type: "object" } },
  { name: "admin_shell_send", description: "send", inputSchema: { type: "object" } },
];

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
  const reply = (id, result) => child.stdout.write(JSON.stringify({ jsonrpc: "2.0", id, result }) + "\n");
  child.stdin.on("data", (chunk) => {
    buffer += chunk;
    for (let end; (end = buffer.indexOf("\n")) >= 0; ) {
      const m = JSON.parse(buffer.slice(0, end));
      buffer = buffer.slice(end + 1);
      log.messages.push({ server: child.id, ...m });
      if (m.method === "initialize") reply(m.id, { protocolVersion: "2025-06-18" });
      if (m.method === "omp-tabs/status") reply(m.id, { active: true, terminals: 2, granted: true });
      if (m.method === "tools/call") {
        if (m.params.arguments.hang) continue;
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

function session(log, agent = { kind: "main", id: "Main" }, mode = "ask") {
  const commands = new Map(), notices = [];
  const handlers = new Map(),
    registered = new Map();
  const pi = {
    on: (event, fn) => handlers.set(event, [...(handlers.get(event) ?? []), fn]),
    registerTool: (tool) => registered.set(tool.name, tool),
    registerCommand: (key, value) => commands.set(key, value),
    typebox: { Type: { Unsafe: (schema) => ({ unsafe: schema }) } },
  };
  installAdmin(pi, { exe: "omp-tabs.exe", mode, tools, start: (cwd, rule) => (log.modes.push(rule), log.cwds.push(cwd), fakeServer(log)) });
  let id = "11111111-aaaa",
    name = "Fix the printer";
  const ctx = () => ({
    cwd: "D:\\project",
    agent,
    sessionManager: { getSessionId: () => id, getSessionName: () => name },
  });
  return {
    registered, notices,
    changeId: (value) => (id = value),
    command: (args, select) => commands.get("admin").handler(args, {
      ...ctx(), mode: "tui", ui: { notify: (s) => notices.push(s), select },
    }),
    fire: (event) => (handlers.get(event) ?? []).forEach((fn) => fn({}, ctx())),
    rename: (next) => (name = next),
    call: async (tool, args = {}, signal) => {
      const r = await registered.get(tool).execute("call", args, signal, undefined, ctx());
      return { text: r.content[0].text, isError: r.isError };
    },
  };
}

const newLog = () => ({ started: [], ended: [], messages: [], cwds: [], modes: [] });
const calls = (log) => log.messages.filter((m) => m.method === "tools/call");

test("tools come from the binary's catalog and stay top-level", () => {
  const s = session(newLog());
  expect([...s.registered.keys()]).toEqual(["admin_run", "admin_shell_read", "admin_shell_send"]);
  const run = s.registered.get("admin_run");
  expect(run.loadMode).toBe("essential");
  expect(run.approval).toBe("exec");
  expect(run.label).toBe("Admin run");
  expect(run.parameters).toEqual({ unsafe: { type: "object" } });
  expect(s.registered.get("admin_shell_read").approval).toBe("read");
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
  main.fire("agent_end");
  sub.fire("agent_end");
  await Bun.sleep(5);
  expect(log.ended).toEqual([2]);
  expect((await main.call("admin_run", { command: "x" })).text).toBe("server 1 call 2");
  expect((await sub.call("admin_run", { command: "x" })).text).toBe("server 3 call 1");
});

test("/admin status never starts a process and off mode registers no tools", async () => {
  const log = newLog();
  const off = session(log, undefined, "off");
  expect(off.registered.size).toBe(0);
  await off.command("status");
  expect(off.notices[0]).toContain("off");
  const s = session(log);
  await s.command("status");
  await s.command("revoke");
  expect(log.started).toHaveLength(0);
  await s.call("admin_run");
  await s.command("status");
  expect(s.notices.at(-1)).toContain("2");
  expect(calls(log)).toHaveLength(1);
});

test("/admin revoke detaches only this conversation and asks again, including in bypass", async () => {
  const log = newLog();
  const a = session(log, undefined, "bypass"), b = session(log);
  await a.call("admin_run");
  await b.call("admin_run");
  const pending = a.call("admin_shell_read", { hang: true });
  await Bun.sleep(5);
  const check = pending.catch((e) => e);
  await a.command("revoke");
  expect(await check).toBeInstanceOf(Error);
  await Bun.sleep(5);
  expect(log.ended).toEqual([1]);
  expect((await b.call("admin_run")).text).toBe("server 2 call 2");
  await a.call("admin_run");
  a.fire("session_tree");
  await a.call("admin_run");
  a.fire("session_switch");
  await a.call("admin_run");
  expect(log.modes).toEqual(["bypass", "ask", "ask", "ask", "bypass"]);
});

test("menu cancellation keeps the channel, a stale menu cannot revoke another conversation", async () => {
  const log = newLog(), s = session(log);
  await s.call("admin_run");
  await s.command("", async (_title, items) => items[0]);
  expect((await s.call("admin_run")).text).toBe("server 1 call 2");
  await s.command("", async (_title, items) => {
    s.fire("session_switch");
    await s.call("admin_run");
    return items[1];
  });
  expect((await s.call("admin_run")).text).toBe("server 2 call 2");
  await s.command("", async (_title, items) => items[1]);
  expect((await s.call("admin_run")).text).toBe("server 3 call 1");
  s.changeId("different");
  expect((await s.call("admin_run")).text).toBe("server 4 call 1");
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
  await s.call("admin_shell_send", { id: "ab12cd34", input: "y" });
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
  expect(pending).rejects.toThrow("Administrator channel closed");
  await s.call("admin_run", { command: "x" });
  log.started.at(-1).emit("exit", 3);
  expect((await s.call("admin_run", { command: "x" })).text).toBe("server 3 call 1");
});
