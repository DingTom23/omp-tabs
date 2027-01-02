import { afterEach, beforeEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  ANCHOR_TYPE,
  MESSAGE_TYPE,
  STATE_DIR,
  buildWidgetLines,
  canonicalModel,
  cleanSubName,
  hiddenChildSessions,
  installSubsessions,
  normalizeEffort,
  parentEffort,
  splitModelSelector,
} from "../src/omp-tabs-subsessions.ts";
import { installChildBridge, meshSystemPrompt } from "../src/omp-tabs-child.ts";
import {
  consumePendingReport,
  detectCrossInstance,
  pendingReportPath,
  readRoutes,
  resolveRouteTarget,
  routeName,
  writePendingReport,
  writeRoutes,
} from "../src/omp-tabs-mesh.ts";
import { readTree, treeFile } from "../src/omp-tabs-tree.ts";

const cleanup = [];
// The supervisor assertions below cover the English UI. Keep the host's
// language out of these fixtures and restore it before the next suite.
beforeEach(() => {
  const previous = process.env.OMP_TABS_LANG;
  process.env.OMP_TABS_LANG = "en";
  cleanup.push(() => {
    if (previous === undefined) delete process.env.OMP_TABS_LANG;
    else process.env.OMP_TABS_LANG = previous;
  });
});
afterEach(() => {
  for (const fn of cleanup.splice(0)) fn();
  children.length = 0;
});
async function until(check, ms = 2000) {
  for (const end = Date.now() + ms; Date.now() < end; await Bun.sleep(10)) if (check()) return true;
  return check();
}

const children = [];
let nextChildPid = 41000;
class FakeChild {
  constructor(config) {
    this.config = config;
    this.args = config.args;
    this.env = config.env;
    this.pid = config.pid ?? ++nextChildPid;
    const flag = (name) => {
      const at = this.args.indexOf(name);
      return at >= 0 ? this.args[at + 1] : undefined;
    };
    this.model = flag("--model");
    this.effort = flag("--thinking");
    this.sessionId = flag("--session-id");
    this.requests = [];
    this.sent = [];
    this.disposed = false;
    this.waiters = new Map();
    this.onEvent = () => {};
    this.onExit = () => {};
    this.stderr = "";
    this.ready = Promise.resolve().then(() => {
      if (String(this.model).includes("missing")) {
        this.stderr = `Model "${this.model}" not found.`;
        throw new Error("OMP exited (code 1)");
      }
      return { type: "ready" };
    });
    this.ready.catch(() => {});
    cleanup.push(() => rmSync(this.env.OMP_TABS_CHILD_DIR, { recursive: true, force: true }));
    children.push(this);
  }
  async request(frame) {
    this.requests.push(frame);
    if (frame.type === "get_state") {
      const [provider, rest] = String(this.model).split("/");
      const id = rest.split("@")[0];
      const levels = id === "beta" ? ["off", "auto", "low", "high"] : ["off", "auto", "low", "medium", "high"];
      const configured = this.effort ?? "high";
      const effective = configured === "auto" ? "high" : configured;
      return {
        type: "response",
        id: frame.id,
        success: true,
        data: {
          model: { provider, id, name: id === "beta" ? "Beta Model" : "Model M" },
          thinkingLevel: effective,
          configuredThinkingLevel: configured,
          thinkingLevels: levels,
          messageCount: this.requests.filter((r) => r.type === "prompt").length * 2,
          sessionFile: `/tmp/${this.sessionId}.jsonl`,
        },
      };
    }
    if (frame.type === "prompt") {
      this.current = frame.id;
      return { type: "response", id: frame.id, success: true };
    }
    return { type: "response", id: frame.id, success: true };
  }
  waitPrompt(id) {
    return new Promise((resolve) => this.waiters.set(id, resolve));
  }
  resolveWait(id, frame) {
    const resolve = this.waiters.get(id);
    this.waiters.delete(id);
    if (resolve) resolve(frame ?? { type: "prompt_result", id, status: "aborted" });
  }
  cancelWait(id) {
    this.waiters.delete(id);
  }
  write(frame) {
    this.sent.push(frame);
  }
  send(frame) {
    this.sent.push(frame);
    return true;
  }
  async dispose() {
    this.disposed = true;
  }
  emit(frame) {
    this.onEvent(frame);
  }
  finish(text, status = "completed") {
    const id = this.current;
    if (text != null && status === "completed") {
      this.emit({ type: "message_end", message: { role: "assistant", content: [{ type: "text", text }] } });
    }
    const resolve = this.waiters.get(id);
    this.waiters.delete(id);
    resolve?.({
      type: "prompt_result",
      id,
      status,
      ...(status === "failed" ? { error: { message: text || "failed", httpStatus: 400 } } : {}),
    });
  }
  emitUser(text) {
    this.emit({ type: "message_end", message: { role: "user", content: [{ type: "text", text }] } });
  }
}

function harness({ dir, sessionId = "11111111-1111-4111-8111-111111111111", model, branch, createChild, crossInstance = false, irc, onMessage, listSessions, env } = {}) {
  dir ??= mkdtempSync(join(tmpdir(), "omp-subs-test-"));
  cleanup.push(() => rmSync(dir, { recursive: true, force: true }));
  const channel = join(dir, "1.close");
  const handlers = new Map();
  const tools = new Map();
  const renderers = new Map();
  const messages = [];
  const jobs = [];
  const widgets = new Map();
  const commands = new Map();
  const notices = [];
  const piBranch = branch ?? [{ type: "model_change", model: "p/m" }];
  let activeTools = ["task", "read", "bash"];
  let seq = 0;
  const ctx = {
    mode: "tui",
    agent: { kind: "main", id: "Main" },
    cwd: dir,
    model: model ?? { provider: "p", id: "m", name: "Model M" },
    ui: {
      setWidget(key, value) {
        if (value === undefined) widgets.delete(key);
        else widgets.set(key, value);
      },
      notify(text, level) {
        notices.push({ text: String(text), level });
      },
    },
    sessionManager: {
      getSessionId: () => sessionId,
      getSessionDir: () => dir,
      getBranch: () => piBranch,
      getCwd: () => dir,
    },
    startAsyncJob(label, run, options) {
      const id = "job" + ++seq;
      const ac = new AbortController();
      const job = { jobId: id, signal: ac.signal, isShutdown: () => false, reportProgress: async () => {} };
      const entry = { id, label, options, ac, aborted: false };
      entry.done = Promise.resolve()
        .then(() => run(job))
        .then((value) => {
          entry.value = value;
          return value;
        })
        .catch((error) => {
          entry.error = error;
        });
      jobs.push(entry);
      return id;
    },
  };
  const pi = {
    typebox: {
      Type: { Object: (x) => x, Optional: (x) => x, String: () => ({}), Union: (x) => x, Literal: (x) => ({}) },
    },
    on(event, fn) {
      handlers.set(event, [...(handlers.get(event) ?? []), fn]);
    },
    registerTool(tool) {
      tools.set(tool.name, tool);
    },
    registerMessageRenderer(type, fn) {
      renderers.set(type, fn);
    },
    registerCommand(name, cmd) {
      commands.set(name, cmd);
    },
    getActiveTools: () => [...activeTools],
    async setActiveTools(names) {
      activeTools = [...names];
    },
    sendMessage(message, options) {
      messages.push({ message, options });
    },
    appendEntry(type, data) {
      piBranch.push({ type: "custom", id: "e" + (piBranch.length + 1), customType: type, data });
    },
    pi: {},
  };
  const supervisor = installSubsessions(pi, channel, {
    exe: "omp.exe",
    bridgePath: "/bridge/omp-tabs-child.ts",
    crossInstance,
    irc,
    onMessage,
    listSessions,
    env,
    createChild(config) {
      const c = createChild ? createChild(config) : new FakeChild(config);
      return c;
    },
  });
  function fire(event, payload = {}, c = ctx) {
    let last;
    for (const fn of handlers.get(event) ?? []) last = fn({ type: event, ...payload }, c);
    return last;
  }
  async function call(params) {
    const result = await tools.get("subsession").execute("call", params, undefined, undefined, ctx);
    return result.content[0].text;
  }
  function snap() {
    const path = channel + ".subs";
    return existsSync(path) ? JSON.parse(readFileSync(path, "utf8")) : undefined;
  }
  const dirState = () => join(dir, STATE_DIR, sessionId + ".json");
  const readState = () => JSON.parse(readFileSync(dirState(), "utf8"));
  return { dir, channel, pi, ctx, supervisor, tools, renderers, messages, jobs, widgets, commands, notices, piBranch, fire, call, snap, dirState, readState, get activeTools() { return activeTools; }, setCtxModel(m) { ctx.model = m; } };
}

test("model identity keeps provider, id and aggregator pin", () => {
  expect(canonicalModel({ provider: "openrouter", id: "z-ai/glm" })).toBe("openrouter/z-ai/glm");
  expect(
    canonicalModel({ provider: "openrouter", id: "z-ai/glm", compat: { openRouterRouting: { only: ["cerebras"] } } }),
  ).toBe("openrouter/z-ai/glm@cerebras");
  expect(
    canonicalModel({ provider: "openrouter", id: "z-ai/glm", compat: { openRouterRouting: { only: ["a", "b"] } } }),
  ).toBe("openrouter/z-ai/glm");
  expect(
    canonicalModel({ provider: "vercel-ai-gateway", id: "x", baseUrl: "https://ai-gateway.vercel.sh/v1", compat: { vercelGatewayRouting: { only: ["one"] } } }),
  ).toBe("vercel-ai-gateway/x@one");
  expect(splitModelSelector("openrouter/z-ai/glm@cerebras")).toEqual({
    provider: "openrouter",
    id: "z-ai/glm",
    base: "openrouter/z-ai/glm",
    pin: "cerebras",
  });
  expect(splitModelSelector("missing-provider")).toBeUndefined();
  expect(normalizeEffort(" AUTO ")).toBe("auto");
  expect(normalizeEffort("inherit")).toBe("");
  expect(() => normalizeEffort("ludicrous")).toThrow("low");
  expect(cleanSubName("  修复\n 登录 ")).toBe("修复 登录");
});

test("parent effort preserves auto from the branch and leaves unknown defaults to OMP", () => {
  const ctx = (entries) => ({ sessionManager: { getBranch: () => entries } });
  expect(parentEffort(ctx([{ type: "thinking_level_change", thinkingLevel: "high", configured: "auto" }]))).toBe("auto");
  expect(parentEffort(ctx([{ type: "thinking_level_change", thinkingLevel: "low", configured: null }]))).toBe("low");
  expect(parentEffort(ctx([{ type: "thinking_level_change", thinkingLevel: "auto", configured: "auto" }]))).toBe("auto");
  expect(parentEffort(ctx([]))).toBeUndefined();
});

test("widget lines are compact and end with clickable markers", () => {
  const lines = buildWidgetLines(
    [
      { ref: 1, name: "修复登录", state: "running", model: "Claude Opus 5.6", effort: "high", activity: "运行测试", activeSince: 1000, startedAt: 1000 },
      { ref: 2, name: "补丁", state: "waiting", model: "Sonnet", effort: "auto", effective: "low", prompt: { title: "Allow tool" } },
      { ref: 3, name: "调研", state: "completed", model: "Opus", effort: "medium", startedAt: 1000, endedAt: 4000, report: "ok" },
    ],
    false,
    5000,
  );
  expect(lines[0]).toContain("子会话 3");
  expect(lines[0]).toContain("▎");
  const plain = lines.map((line) => line.replace(/\x1b\[[0-9;]*m/g, ""));
  for (const row of plain.slice(1)) {
    expect(row).toMatch(/#s[1-3] ▸$/);
    expect(Bun.stringWidth(row)).toBe(Bun.stringWidth(plain[1]));
  }
  const markerColumns = plain.slice(1).map((row) => Bun.stringWidth(row) - Bun.stringWidth("#s1 ▸"));
  expect(new Set(markerColumns).size).toBe(1);
  expect(plain[2]).toContain("auto → low");
  expect(buildWidgetLines([], false)).toEqual([]);
});

test("spawn inherits model/effort, isolates env, validates, reports once and continues in context", async () => {
  const h = harness();
  h.fire("session_start");
  expect(h.activeTools).toContain("subsession");
  expect(h.activeTools).toContain("task"); // native task stays until a subsession exists
  expect(await h.call({ action: "list" })).toContain("No subsessions");

  const spawned = await h.call({ action: "spawn", name: "Alpha", prompt: "do the work" });
  expect(h.activeTools).toContain("subsession");
  expect(h.activeTools).not.toContain("task");
  expect(spawned).toContain("s1");
  expect(spawned).toContain("Model M");
  expect(spawned).toContain("high");
  expect(children).toHaveLength(1);
  const child = children[0];
  const flag = (n) => {
    const at = child.args.indexOf(n);
    return at >= 0 ? child.args[at + 1] : undefined;
  };
  expect(child.args).toContain("--mode");
  expect(flag("--mode")).toBe("rpc");
  expect(flag("--model")).toBe("p/m");
  expect(flag("--thinking")).toBeUndefined(); // unresolved parent default stays OMP's own
  expect(child.args).toContain("--no-extensions");
  expect(child.args).toContain("--extension");
  expect(child.args).toContain("--no-title");
  expect(child.sessionId).toMatch(/^[0-9a-f-]{36}$/);
  expect(child.env.OMP_TABS_CHILD_DIR).toBeTruthy();
  expect(child.env.OMP_TABS_ACTIVE).toBeUndefined();
  if (process.env.OMP_TABS_CHANNEL) expect(child.env.OMP_TABS_CHANNEL).toBeUndefined();

  let snap = h.snap();
  expect(snap.session).toBe(h.ctx.sessionManager.getSessionId());
  expect(snap.subs[0]).toMatchObject({ id: "s1", name: "Alpha", state: "running", model: "Model M", effort: "high" });
  expect(h.jobs).toHaveLength(1);
  expect(h.jobs[0].label).toBe("Subsession · Alpha");
  expect(h.widgets.get("omp-tabs-subsessions")?.[1]).toContain("#s1");

  // Assistant text arrives through the event stream; the final one becomes the report.
  child.emit({ type: "message_update", assistantMessageEvent: JSON.stringify({ type: "text_delta", delta: "Working" }) });
  h.supervisor.poll();
  expect(h.snap().subs[0].stream).toBe("Working");
  child.finish("All done: fixed it", "completed");
  expect(await h.jobs[0].done).toBe("All done: fixed it");
  h.supervisor.poll();
  snap = h.snap();
  expect(snap.subs[0].state).toBe("completed");
  expect(snap.subs[0].report).toBe("All done: fixed it");
  expect(snap.subs[0].blocks.at(-1)).toMatchObject({ k: "say", text: "All done: fixed it", report: true });
  expect(h.readState().subs[0].report).toBe("All done: fixed it");
  // The message renderer draws a compact report line with a clickable ref.
  const rendered = h.renderers.get("async-result")({ details: { jobs: [{ jobId: "job1", agentId: "ignored", status: "completed" }] } });
  expect(rendered.join("\n")).toContain("All done: fixed it");
  expect(rendered[0].replace(/\x1b\[[0-9;]*m/g, "")).toMatch(/#s1 ▸$/);

  // Continue in the same process and session, preserving the queued/delivered state.
  const again = await h.call({ action: "send", id: "s1", message: "and check tests" });
  expect(again).toContain("Resumed");
  expect(children).toHaveLength(1);
  expect(h.jobs).toHaveLength(2);
  const prompt = child.requests.filter((r) => r.type === "prompt").at(-1);
  expect(prompt.message).toContain("and check tests");
  expect(prompt.message).toContain("parent session");
  child.emitUser(prompt.message);
  h.supervisor.poll();
  expect(h.snap().subs[0].blocks.find((b) => b.k === "msg")).toMatchObject({ state: "delivered", text: "and check tests" });
  child.finish("Second report", "completed");
  expect(await h.jobs[1].done).toBe("Second report");
  h.supervisor.poll();
  expect(h.snap().subs[0].report).toBe("Second report");
  expect(h.snap().subs[0].blocks.at(-1)).toMatchObject({ k: "say", text: "Second report", report: true });
});

test("explicit model and effort are validated; invalid requests never fall back or create a row", async () => {
  const h = harness();
  h.fire("session_start");
  let error;
  try {
    await h.call({ action: "spawn", name: "Bad", prompt: "x", model: "p/beta", reasoning_effort: "xhigh" });
  } catch (e) {
    error = e;
  }
  expect(existsSync(children.at(-1).env.OMP_TABS_CHILD_DIR)).toBe(false);
  expect(String(error)).toContain("xhigh");
  expect(String(error)).toContain("low, high");
  expect(h.snap().subs).toEqual([]);
  expect(h.widgets.has("omp-tabs-subsessions")).toBe(false);
  const rejected = children.at(-1);
  expect(rejected.args[rejected.args.indexOf("--model") + 1]).toBe("p/beta");
  expect(rejected.args[rejected.args.indexOf("--thinking") + 1]).toBe("xhigh");
  expect(rejected.disposed).toBe(true);

  error = undefined;
  try {
    await h.call({ action: "spawn", name: "Missing", prompt: "x", model: "p/missing" });
  } catch (e) {
    error = e;
  }
  expect(String(error)).toContain("p/missing");
  expect(String(error)).toContain("not found");
  expect(h.snap().subs).toEqual([]);

  // Both parameters together, then auto.
  const both = await h.call({ action: "spawn", name: "Both", prompt: "x", model: "p/beta", reasoning_effort: "low" });
  expect(both).toContain("Beta Model");
  expect(both).toContain("low");
  const beta = children.at(-1);
  expect(beta.args[beta.args.indexOf("--model") + 1]).toBe("p/beta");
  expect(beta.args[beta.args.indexOf("--thinking") + 1]).toBe("low");
  beta.finish("ok");
  await h.jobs.at(-1).done;

  const automatic = await h.call({
    action: "spawn",
    name: "Auto",
    prompt: "x",
    model: "p/m",
    reasoning_effort: "auto",
  });
  expect(automatic).toContain("auto → high");
  const autoChild = children.at(-1);
  expect(autoChild.args[autoChild.args.indexOf("--thinking") + 1]).toBe("auto");
  const auto = h.snap().subs.find((s) => s.name === "Auto");
  expect(auto).toMatchObject({ effort: "auto", effective: "high" });
  autoChild.finish("ok");
  await h.jobs.at(-1).done;

  error = undefined;
  try {
    await h.call({ action: "spawn", name: "BadFormat", prompt: "x", model: "just-a-name" });
  } catch (e) {
    error = e;
  }
  expect(String(error)).toContain("provider/model-id");
});

test("spawn inherits an auto effort recorded on the parent branch instead of the resolved value", async () => {
  const h = harness({
    branch: [
      { type: "model_change", model: "p/m" },
      { type: "thinking_level_change", thinkingLevel: "low", configured: "auto" },
    ],
  });
  h.fire("session_start");
  const result = await h.call({ action: "spawn", name: "AutoInherit", prompt: "x" });
  expect(result).toContain("auto → high");
  const child = children.at(-1);
  expect(child.args[child.args.indexOf("--thinking") + 1]).toBe("auto");
  expect(h.snap().subs[0]).toMatchObject({ effort: "auto", effective: "high" });
});

test("subsession messages signal the parent state beacon once", async () => {
  const seen = [];
  const h = harness({ onMessage: (text) => seen.push(text) });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Signal", prompt: "start" });
  const child = children.at(-1);
  const bridgeDir = child.env.OMP_TABS_CHILD_DIR;
  writeFileSync(join(bridgeDir, "outbox", "m1.json"), JSON.stringify({ id: "m1", text: "ping parent", at: Date.now() }));
  h.supervisor.poll();
  expect(seen).toEqual(["ping parent"]);
  h.supervisor.poll();
  expect(seen).toEqual(["ping parent"]);
  expect(h.supervisor.waiting()).toBe(false);
  h.fire("session_shutdown");
});

test("running messages steer, child messages reach the parent once, and stop cancels with a report", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Talk", prompt: "start" });
  const child = children.at(-1);
  const promptId = child.current;

  // Steering while running: no abort, queued block until the user message arrives.
  const queued = await h.call({ action: "send", id: "s1", message: "change of plan" });
  expect(queued).toContain("next step boundary");
  expect(child.requests.some((r) => r.type === "steer" && r.message.includes("change of plan"))).toBe(true);
  expect(child.requests.some((r) => r.type === "abort")).toBe(false);
  expect(h.snap().subs[0].blocks.find((b) => b.k === "msg")).toMatchObject({ state: "queued" });
  child.emitUser("Message from the parent session (s1):\nchange of plan");
  h.supervisor.poll();
  expect(h.snap().subs[0].blocks.find((b) => b.k === "msg").state).toBe("delivered");

  // Tool rows are grouped and send_message is not duplicated as a tool row.
  child.emit({ type: "tool_execution_start", toolCallId: "t1", toolName: "read", args: { path: "a.ts" } });
  h.supervisor.poll();
  expect(h.snap().subs[0].blocks.at(-1)).toMatchObject({ k: "group" });
  expect(h.snap().subs[0].activity).toContain("a.ts");
  child.emit({ type: "tool_execution_end", toolCallId: "t1", toolName: "read", result: { content: [{ type: "text", text: "line one\nline two" }] }, isError: false });
  h.supervisor.poll();
  expect(h.snap().subs[0].blocks.at(-1).rows[0]).toMatchObject({ state: "done", lines: ["line one", "line two"] });
  child.emit({ type: "tool_execution_start", toolCallId: "t2", toolName: "send_message", args: { message: "x" } });
  h.supervisor.poll();
  expect(h.snap().subs[0].blocks.at(-1).rows).toHaveLength(1);

  // Child -> parent message through the private outbox.
  const bridgeDir = child.env.OMP_TABS_CHILD_DIR;
  writeFileSync(join(bridgeDir, "outbox", "m1.json"), JSON.stringify({ id: "m1", text: "upstream dependency changed", at: Date.now() }));
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  expect(h.messages[0].message.customType).toBe(MESSAGE_TYPE);
  expect(h.messages[0].message.content).toContain("upstream dependency changed");
  expect(h.messages[0].message.content).toContain("Talk");
  expect(h.messages[0].options).toEqual({ deliverAs: "aside", triggerTurn: true });
  expect(JSON.parse(readFileSync(join(bridgeDir, "ack", "m1.json"), "utf8"))).toEqual({ ok: true });
  expect(h.snap().subs[0].blocks.at(-1)).toMatchObject({ k: "out", text: "upstream dependency changed", state: "delivered" });
  // A second poll never delivers the same message twice.
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  const rendered = h.renderers.get(MESSAGE_TYPE)(h.messages[0].message);
  expect(rendered.join("\n")).toContain("upstream dependency changed");

  // Stop sends RPC abort; the aborted result is returned once as the turn text.
  const stop = await h.call({ action: "stop", id: "s1" });
  expect(stop).toContain("Stopping");
  expect(child.requests.some((r) => r.type === "abort")).toBe(true);
  expect(h.snap().subs[0].prompt).toBeNull();
  child.finish(null, "aborted");
  const cancelled = await h.jobs.at(-1).done;
  expect(cancelled).toContain("stopped");
  expect(cancelled).toContain("context is kept");
  h.supervisor.poll();
  const snap = h.snap();
  expect(snap.subs[0].state).toBe("cancelled");
  expect(snap.subs[0].report).toBe(cancelled);

  // Continuing after cancel reuses the same OMP session and keeps prior context.
  await h.call({ action: "send", id: "s1", message: "carry on" });
  expect(children).toHaveLength(1);
  expect(child.requests.filter((r) => r.type === "prompt")).toHaveLength(2);
  child.finish("Continued report", "completed");
  expect(await h.jobs.at(-1).done).toBe("Continued report");
  h.supervisor.poll();
  expect(h.snap().subs[0].state).toBe("completed");
});

test("failure and process exit are reported, approvals answer the RPC dialog, and unknown ids fail", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Approve", prompt: "run a command" });
  const child = children.at(-1);
  expect(() => h.call({ action: "send", id: "nope", message: "x" })).toThrow;
  let error;
  try {
    await h.call({ action: "send", id: "nope", message: "x" });
  } catch (e) {
    error = e;
  }
  expect(String(error)).toContain("nope");

  // Approval select pops a prompt and pauses the run.
  child.emit({
    type: "extension_ui_request",
    id: "ui1",
    method: "select",
    title: "Allow tool: bash\nCommand: echo hi",
    options: ["Approve", "Approve bash for this session", "Deny"],
    approval: true,
  });
  expect(h.snap().subs[0].state).toBe("waiting");
  expect(h.snap().subs[0].prompt).toMatchObject({ id: "ui1", kind: "select", title: "Allow tool: bash\nCommand: echo hi" });
  expect(h.snap().subs[0].prompt.options.map((o) => o.label)).toEqual(["Approve", "Approve bash for this session", "Deny"]);
  // A launcher command file answers with the selected option index.
  writeFileSync(h.channel + ".subcmd.1", JSON.stringify({ owner: h.snap().owner, op: "answer", sub: "s1", request: "ui1", index: 1 }));
  h.supervisor.poll();
  expect(await until(() => child.sent.some((f) => f.type === "extension_ui_response"))).toBe(true);
  expect(child.sent.find((f) => f.type === "extension_ui_response")).toEqual({
    type: "extension_ui_response",
    id: "ui1",
    value: "Approve bash for this session",
  });
  expect(h.snap().subs[0].prompt).toBeNull();
  expect(h.snap().subs[0].state).toBe("running");

  // Input dialog and unsupported form: input replies text, form is declined.
  child.emit({ type: "extension_ui_request", id: "ui2", method: "input", title: "Token?", placeholder: "paste", secret: true });
  expect(h.snap().subs[0].prompt.kind).toBe("input");
  await h.call({ action: "list" });
  writeFileSync(h.channel + ".subcmd.2", JSON.stringify({ owner: h.snap().owner, op: "answer", sub: "s1", request: "ui2", value: "sekret" }));
  h.supervisor.poll();
  await until(() => child.sent.some((f) => f.id === "ui2"));
  expect(child.sent.find((f) => f.id === "ui2")).toEqual({ type: "extension_ui_response", id: "ui2", value: "sekret" });
  child.emit({ type: "extension_ui_request", id: "ui3", method: "form", html: "<form></form>" });
  expect(h.snap().subs[0].prompt.kind).toBe("unsupported");
  writeFileSync(h.channel + ".subcmd.3", JSON.stringify({ owner: h.snap().owner, op: "answer", sub: "s1", request: "ui3", cancelled: true }));
  h.supervisor.poll();
  await until(() => child.sent.some((f) => f.id === "ui3"));
  expect(child.sent.find((f) => f.id === "ui3")).toEqual({ type: "extension_ui_response", id: "ui3", cancelled: true });

  // Failure rejects the wrapper (so OMP delivers a failed job) and marks the row failed.
  child.finish("boom", "failed");
  expect(await h.jobs.at(-1).done).toBeUndefined();
  expect(h.jobs.at(-1).error.message).toBe("boom");
  expect(h.snap().subs[0]).toMatchObject({ state: "failed", error: "boom", report: "boom" });
});

test("session switch clears widgets and stops children; resume reloads anchors after reset boundaries", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Keep", prompt: "first" });
  const firstChild = children.at(-1);
  firstChild.finish("kept report");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  const anchorCount = h.piBranch.filter((e) => e.customType === ANCHOR_TYPE).length;
  expect(anchorCount).toBe(1);
  expect(h.widgets.has("omp-tabs-subsessions")).toBe(true);

  // Forked history can contain copied anchors. Only the original parent
  // owns the child, including older anchors without a parent field.
  const fork = harness({ dir: h.dir, sessionId: "fork", branch: structuredClone(h.piBranch) });
  fork.fire("session_start");
  expect(fork.snap().subs).toEqual([]);
  delete fork.piBranch.find((e) => e.customType === ANCHOR_TYPE).data.parentSessionId;
  fork.fire("session_switch");
  expect(fork.snap().subs).toEqual([]);

  // Switch away and back to the same session/branch. Completed history reloads.
  // Another extension can cancel the switch to present a read-only view.
  h.fire("session_before_switch");
  expect(firstChild.disposed).toBe(false);
  expect(h.widgets.has("omp-tabs-subsessions")).toBe(true);
  h.fire("session_switch", { reason: "resume" });
  expect(firstChild.disposed).toBe(true);
  expect(h.snap().subs).toHaveLength(1);
  expect(h.snap().subs[0]).toMatchObject({ id: "s1", name: "Keep", state: "completed", report: "kept report" });
  expect(hiddenChildSessions(h.dir).has(firstChild.sessionId)).toBe(true);

  // Continuing a resumed, idle history entry starts a fresh RPC process with
  // the saved session id and shows the message immediately.
  await h.call({ action: "send", id: "s1", message: "after resume" });
  expect(children).toHaveLength(2);
  expect(children[1].sessionId).toBe(firstChild.sessionId);
  expect(children[1].args[children[1].args.indexOf("--model") + 1]).toBe("p/m");
  expect(await until(() => children[1].current)).toBe(true);
  children[1].finish("resumed report");
  await h.jobs.at(-1).done;

  // /clear appends a reset boundary in place: older anchors stop counting.
  h.piBranch.push({ type: "reset_boundary", id: "rb1" });
  h.fire("session_clear");
  expect(h.snap().subs).toEqual([]);
  expect(h.widgets.has("omp-tabs-subsessions")).toBe(false);
  expect(h.activeTools).toContain("task"); // no subsessions left: native task returns
  await h.call({ action: "list" });
  expect(h.snap().subs).toEqual([]);

  // A new child after /clear gets a fresh ref that cannot collide with saved history.
  await h.call({ action: "spawn", name: "Fresh", prompt: "new" });
  expect(h.snap().subs.map((s) => s.id)).toEqual(["s2"]);
  const fresh = children.at(-1);
  fresh.finish("fresh report");
  await h.jobs.at(-1).done;

  // Switching to another session starts empty and leaves the old snapshot file alone.
  const other = {
    ...h.ctx,
    sessionManager: {
      ...h.ctx.sessionManager,
      getSessionId: () => "22222222-2222-4222-8222-222222222222",
      getBranch: () => [],
    },
  };
  h.fire("session_before_switch");
  h.fire("session_switch", { reason: "new" }, other);
  expect(h.snap().subs).toEqual([]);
  expect(h.snap().session).toBe("22222222-2222-4222-8222-222222222222");
  expect(existsSync(join(h.dir, STATE_DIR, "22222222-2222-4222-8222-222222222222.json"))).toBe(false);
  expect(readdirSync(join(h.dir, STATE_DIR)).some((name) => name.endsWith(".json"))).toBe(true);
  // Shutdown removes the widget and disposes any child process.
  await h.call({ action: "spawn", name: "Doomed", prompt: "x" });
  const doomed = children.at(-1);
  h.fire("session_shutdown");
  expect(doomed.disposed).toBe(true);
  expect(h.widgets.has("omp-tabs-subsessions")).toBe(false);
});

test("an interrupted running child is marked failed on resume and can still be continued", async () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-subs-resume-"));
  cleanup.push(() => rmSync(dir, { recursive: true, force: true }));
  const h = harness({ dir });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Running", prompt: "work" });
  const old = children.at(-1);
  // Simulate an abnormal parent exit without a clean leave: persisted state is still running.
  const state = h.readState();
  expect(state.subs[0].state).toBe("running");
  // A fresh extension instance loads the anchor and state file, as a resumed parent would.
  const fresh = harness({ dir });
  fresh.piBranch.push({ type: "custom", customType: ANCHOR_TYPE, data: { id: "s1", ref: 1, name: "Running", sessionId: old.sessionId, modelKey: "p/m", model: "Model M", effort: "high", createdAt: Date.now() } });
  fresh.fire("session_start");
  const snap = fresh.snap();
  expect(snap.subs[0]).toMatchObject({ id: "s1", state: "failed", activity: "Interrupted" });
  expect(snap.subs[0].error).toContain("before this run finished");
  expect(snap.subs[0].blocks.at(-1)).toMatchObject({ k: "note", tone: "error" });
  expect(children).toHaveLength(1); // resume itself never restarts a child
  // Explicit follow-up resumes from the saved session file.
  await fresh.call({ action: "send", id: "s1", message: "try again" });
  expect(children).toHaveLength(2);
  expect(children[1].sessionId).toBe(old.sessionId);
  expect(await until(() => children[1].current)).toBe(true);
  children[1].finish("recovered");
  await fresh.jobs.at(-1).done;
  fresh.supervisor.poll();
  expect(fresh.snap().subs[0].state).toBe("completed");
});

test("renderer registration is optional and a host without widgets or typebox does not crash", () => {
  expect(typeof installSubsessions({}, "/tmp/x", {}).poll).toBe("function");
  const h = harness();
  // Re-install with a minimal ExtensionAPI that has no message renderer hook.
  const tools = new Map();
  const handlers = new Map();
  const pi = {
    typebox: h.pi.typebox,
    on: (event, fn) => handlers.set(event, [...(handlers.get(event) ?? []), fn]),
    registerTool: (tool) => tools.set(tool.name, tool),
    getActiveTools: () => ["task"],
    setActiveTools: async () => {},
    sendMessage() {},
    appendEntry() {},
  };
  const noRenderer = installSubsessions(pi, join(tmpdir(), "omp-no-renderer.close"), { exe: "omp", bridgePath: "/x.ts" });
  expect(typeof noRenderer.poll).toBe("function");
  expect(tools.has("subsession")).toBe(true);
  for (const fn of handlers.get("session_start") ?? []) fn({ type: "session_start" }, { ...h.ctx, ui: {}, agent: { kind: "main" } });
});

test("simultaneous spawns allocate separate handles and route to the requested child", async () => {
  const h = harness();
  h.fire("session_start");
  await Promise.all(["A", "B"].map(name => h.call({ action: "spawn", name, prompt: name })));
  const subs = h.snap().subs;
  expect(subs.map(s => s.id).sort()).toEqual(["s1", "s2"]);
  const target = subs.find(s => s.name === "B");
  await h.call({ action: "send", id: target.id, message: "only B" });
  expect(children[0].requests.some(r => r.type === "steer")).toBe(false);
  expect(children[1].requests.some(r => r.type === "steer")).toBe(true);
});

test("outbox retries acknowledge a message once and stop suppresses late messages", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "A", prompt: "work" });
  const dir = children[0].env.OMP_TABS_CHILD_DIR;
  function deliver(id) {
    writeFileSync(join(dir, "outbox", id + ".json"), JSON.stringify({ id, text: "news" }));
    h.supervisor.poll();
  }
  deliver("first");
  deliver("first");
  expect(h.messages).toHaveLength(1);
  await h.call({ action: "stop", id: "s1" });
  deliver("late");
  expect(h.messages).toHaveLength(1);
});

test("launcher commands target the current parent visit, ignore temp files and respect numeric order", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "A", prompt: "work" });
  const old = h.snap().owner;
  h.fire("session_switch");
  const current = h.snap().owner;
  expect(current).toBeTruthy();
  expect(current).not.toBe(old);
  const send = (index, owner) => writeFileSync(h.channel + ".subcmd." + index, JSON.stringify({
    op: "send", sub: "s1", owner, text: "message " + index,
  }));
  send("8", old);
  send("9", current);
  send("10", current);
  send("11.tmp", current);
  h.supervisor.poll();
  await until(() => { h.supervisor.poll(); return children.at(-1).requests.some(r => r.type === "steer"); });
  expect(children.at(-1).requests.filter(r => r.message).map(r => r.message)).toEqual(["message 9", "message 10"]);
  expect(existsSync(h.channel + ".subcmd.11.tmp")).toBe(true);
});

test("a new turn does not rewrite earlier reports", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "A", prompt: "work" });
  children[0].finish("first report");
  await h.jobs[0].done;
  await h.call({ action: "send", id: "s1", message: "follow-up" });
  children[0].finish("next report");
  await h.jobs[1].done;
  const old = h.renderers.get("async-result")({details:{jobs:[{jobId:"job1",status:"completed"}]}});
  expect(old.join("\n")).toContain("first report");
});

test("subsession tool renders spawn, send, stop and captures irc_message frames", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Worker", prompt: "investigate bug" });
  const subTool = h.tools.get("subsession");
  const renderCall = subTool.renderCall;
  const renderResult = subTool.renderResult;
  expect(typeof renderCall).toBe("function");
  expect(typeof renderResult).toBe("function");

  const spawnLines = Bun.stripANSI(renderCall({ action: "spawn", name: "Worker", prompt: "line 1\nline 2" }, { expanded: false }).render(80).join("\n"));
  expect(spawnLines).toContain("Worker");
  expect(spawnLines).not.toContain("line 1");
  expect(spawnLines.split("\n")).toHaveLength(1);
  const spawnExpanded = Bun.stripANSI(renderCall({ action: "spawn", name: "Worker", prompt: "line 1\nline 2" }, { expanded: true }).render(80).join("\n"));
  expect(spawnExpanded).toContain("line 1");
  expect(spawnExpanded).toContain("line 2");

  const sendLines = Bun.stripANSI(renderCall({ action: "send", id: "s1", message: "check tests" }, { expanded: false }).render(80).join("\n"));
  expect(sendLines).toContain("Worker (s1)");
  expect(sendLines).not.toContain("check tests");
  const sendExpanded = Bun.stripANSI(renderCall({ action: "send", id: "s1", message: "check tests" }, { expanded: true }).render(80).join("\n"));
  expect(sendExpanded).toContain("check tests");

  const stopLines = Bun.stripANSI(renderCall({ action: "stop", id: "s1" }, { expanded: false }).render(80).join("\n"));
  expect(stopLines).toContain("Worker (s1)");

  const errLines = Bun.stripANSI(renderResult({ isError: true, content: [{ type: "text", text: "boom" }] }, { expanded: false }).render(80).join("\n"));
  expect(errLines).toContain("boom");

  // Settled success output stays hidden in the compact fallback until expanded.
  const settledText = 'Spawned subsession s1 "Worker" (p/m · auto). It runs in the background.';
  const successCollapsed = renderResult({ content: [{ type: "text", text: settledText }] }, { expanded: false });
  expect(successCollapsed.render(80)).toEqual([]);
  const successExpanded = Bun.stripANSI(
    renderResult({ content: [{ type: "text", text: settledText }] }, { expanded: true }).render(80).join("\n"),
  );
  expect(successExpanded).toContain("Spawned subsession s1");

  // Long line truncation must keep ANSI sequences balanced and not cut mid-escape.
  const longLines = renderCall({ action: "spawn", name: "W".repeat(40), prompt: "x".repeat(120) }, { expanded: false }).render(20);
  expect(longLines[0]).toContain("\x1b[0m");

  children[0].onEvent({
    type: "irc_message",
    message: {
      role: "custom",
      customType: "irc:incoming",
      details: { fromLabel: "Peer A", message: "heads up from peer" },
    },
  });
  await until(() => {
    h.supervisor.poll();
    return h.snap()?.subs[0]?.blocks.some((b) => b.k === "msg" && b.from === "Peer A");
  });
  const msgBlock = h.snap().subs[0].blocks.find((b) => b.k === "msg" && b.from === "Peer A");
  expect(msgBlock.text).toBe("heads up from peer");
  expect(msgBlock.state).toBe("delivered");
});

test("native IRC prepares routes, skips the async job wrapper, and unifies child IRC frames", async () => {
  const recorded = [];
  const irc = {
    record: (entry) => {
      recorded.push(entry);
      return true;
    },
  };
  const h = harness({ crossInstance: true, irc });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Alpha", prompt: "work" });
  expect(h.jobs).toHaveLength(0); // no async-result wrapper: no duplicate report
  const first = children.at(-1);
  expect(await until(() => first.requests.some((r) => r.type === "prompt"))).toBe(true);
  expect(first.requests.find((r) => r.type === "prompt").message).toContain("work");
  const bridge = first.env.OMP_TABS_CHILD_DIR;
  let routes = JSON.parse(readFileSync(join(bridge, "routes.json"), "utf8"));
  expect(routes.crossInstance).toBe(true);
  expect(routes.autoReport).toBe(true);
  expect(routes.parent).toMatchObject({ pid: process.pid, sessionId: h.ctx.sessionManager.getSessionId() });
  expect(routes.self).toMatchObject({ subId: "s1", name: "Alpha", sessionId: first.sessionId });
  expect(existsSync(pendingReportPath(bridge))).toBe(true);

  await h.call({ action: "spawn", name: "Beta", prompt: "second" });
  const second = children.at(-1);
  expect(await until(() => second.requests.some((r) => r.type === "prompt"))).toBe(true);
  routes = JSON.parse(readFileSync(join(bridge, "routes.json"), "utf8"));
  expect(routes.siblings).toEqual([expect.objectContaining({ subId: "s2", name: "Beta", pid: second.pid })]);
  const secondRoutes = JSON.parse(readFileSync(join(second.env.OMP_TABS_CHILD_DIR, "routes.json"), "utf8"));
  expect(secondRoutes.siblings).toEqual([expect.objectContaining({ subId: "s1", name: "Alpha", pid: first.pid })]);

  first.emit({
    type: "irc_message",
    message: { role: "custom", customType: "irc:incoming", details: { fromLabel: "Beta", message: "from beta" } },
  });
  first.emit({
    type: "tool_execution_start",
    toolCallId: "w1",
    toolName: "write",
    args: { path: `agent://${process.pid}`, content: "to parent" },
  });
  first.emit({ type: "tool_execution_end", toolCallId: "w1", toolName: "write", result: { content: [{ type: "text", text: "Delivered" }] } });
  first.emit({
    type: "tool_execution_start",
    toolCallId: "m1",
    toolName: "send_message",
    args: { to: "Beta", message: "to sibling" },
  });
  first.emit({
    type: "tool_execution_end",
    toolCallId: "m1",
    toolName: "send_message",
    result: { content: [{ type: "text", text: "Delivered" }] },
  });
  expect(recorded).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ kind: "incoming", from: "Beta", to: "Alpha", body: "from beta" }),
      expect.objectContaining({ kind: "outgoing", from: "Alpha", to: "main", body: "to parent" }),
      expect.objectContaining({ kind: "outgoing", from: "Alpha", to: "Beta", body: "to sibling" }),
    ]),
  );
  expect(h.supervisor.resolveName(process.pid)).toBe("main");
  expect(h.supervisor.resolveName(first.pid)).toBe("Alpha");
  first.finish("first done");
  second.finish("second done");
  expect(await until(() => h.snap().subs.every((s) => s.state === "completed"))).toBe(true);
});

test("unclaimed mesh failures wake the parent once while a claimed report stays native", async () => {
  const h = harness({ crossInstance: true });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Audit", prompt: "check" });
  const child = children.at(-1);
  expect(await until(() => child.current)).toBe(true);
  child.finish("unexpected RPC exit", "failed");
  expect(await until(() => h.snap().subs[0].state === "failed")).toBe(true);
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  expect(h.messages[0].message.content).toContain("unexpected RPC exit");
  expect(h.messages[0].options.triggerTurn).toBe(true);
  const old = child.current;
  await h.call({ action: "send", id: "s1", message: "retry" });
  expect(await until(() => child.current !== old)).toBe(true);
  expect(consumePendingReport(child.env.OMP_TABS_CHILD_DIR)?.turnId).toBe(child.current);
  child.finish("native result");
  expect(await until(() => h.snap().subs[0].state === "completed")).toBe(true);
  expect(h.messages).toHaveLength(1);
});

test("a stale short handle cannot promote a different child, even after an async picker lookup", async () => {
  let resolve;
  const listing = new Promise((r) => { resolve = r; });
  const h = harness({ crossInstance: true, listSessions: () => listing });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Audit", prompt: "check" });
  const child = children.at(-1);
  expect(await until(() => child.current)).toBe(true);
  child.finish("complete");
  expect(await until(() => h.snap().subs[0]?.state === "completed")).toBe(true);
  writeFileSync(h.channel + ".subcmd.1", JSON.stringify({ owner: h.snap().owner, op: "promote", sub: "s1", session: "different" }));
  h.supervisor.poll();
  expect(await until(() => h.snap().notice?.text.includes("not found"))).toBe(true);
  const pending = h.fire("input", { text: "/session promote s1 up" });
  await h.call({ action: "send", id: "s1", message: "more work" });
  resolve([]);
  await pending;
  expect(h.notices.at(-1).text).toContain("running a turn");
  expect(child.disposed).toBe(false);
  expect(existsSync(treeFile(h.dir))).toBe(false);
});

test("promotion refuses a running turn, then detaches, marks tree.json and opens a tab", async () => {
  const tid = "aaaaaaaa-1111-4111-8111-111111111111";
  const h = harness({ sessionId: tid, crossInstance: true });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Reviewer", prompt: "review" });
  const child = children.at(-1);
  expect(await until(() => child.current)).toBe(true);

  // Running: refused cleanly, child stays alive, tree.json untouched.
  writeFileSync(h.channel + ".subcmd.1", JSON.stringify({ owner: h.snap().owner, op: "promote", sub: "s1", placement: "root" }));
  h.supervisor.poll();
  expect(await until(() => (h.snap().notice?.text ?? "").includes("running a turn"))).toBe(true);
  expect(child.disposed).toBe(false);
  expect(h.snap().subs[0].state).toBe("running");
  expect(existsSync(treeFile(h.dir))).toBe(false);

  child.finish("all good");
  expect(await until(() => h.snap().subs[0]?.state === "completed")).toBe(true);
  writeFileSync(h.channel + ".subcmd.2", JSON.stringify({ owner: h.snap().owner, op: "promote", sub: "s1", placement: "root" }));
  h.supervisor.poll();
  expect(await until(() => h.snap().subs.length === 0)).toBe(true);
  expect(child.disposed).toBe(true);
  expect(h.widgets.has("omp-tabs-subsessions")).toBe(false);
  expect(await until(() => existsSync(h.channel + ".open"))).toBe(true);
  expect(JSON.parse(readFileSync(h.channel + ".open", "utf8")).id).toBe(child.sessionId);
  expect(readTree(h.dir).overrides[child.sessionId]).toEqual({ parent: null, promoted: true });
  expect(h.readState().subs.find((s) => s.id === "s1")).toMatchObject({ promoted: true });

  // Resuming the parent never reattaches the promoted child.
  const fresh = harness({ dir: h.dir, sessionId: tid, crossInstance: true });
  fresh.piBranch.push({
    type: "custom",
    customType: ANCHOR_TYPE,
    data: { id: "s1", ref: 1, name: "Reviewer", sessionId: child.sessionId, modelKey: "p/m", createdAt: Date.now() },
  });
  fresh.fire("session_start");
  expect(fresh.snap().subs).toEqual([]);
  expect(fresh.widgets.has("omp-tabs-subsessions")).toBe(false);
});

test("/session move and /session promote commands update tree.json in place", async () => {
  const tid = "bbbbbbbb-1111-4111-8111-111111111111";
  const other = "cccccccc-1111-4111-8111-111111111111";
  const sessions = [
    { id: tid, title: "Current work", modified: 20 },
    { id: other, title: "Target area", modified: 10 },
  ];
  const h = harness({ sessionId: tid, crossInstance: false, listSessions: async () => sessions });
  h.fire("session_start");
  const cmd = h.commands.get("session");
  expect(cmd).toBeTruthy();
  await cmd.handler("move Target area", h.ctx);
  expect(h.notices.at(-1).text).toContain("moved");
  expect(JSON.parse(readFileSync(treeFile(h.dir), "utf8")).overrides[tid]).toEqual({ parent: other });
  await cmd.handler("move root", h.ctx);
  // The session was already top-level, so the redundant override is cleared.
  expect(JSON.parse(readFileSync(treeFile(h.dir), "utf8")).overrides[tid]).toBeUndefined();
  await cmd.handler("unknown", h.ctx);
  expect(h.notices.at(-1).level).toBe("error");
  // OMP reserves the built-in /session command, so real TUI input is
  // intercepted through the input hook; other /session subcommands pass through.
  const input = await h.fire("input", { text: "/session move Target area" }, h.ctx);
  expect(input).toEqual({ handled: true });
  expect(JSON.parse(readFileSync(treeFile(h.dir), "utf8")).overrides[tid]).toEqual({ parent: other });
  expect(await h.fire("input", { text: "/session info" }, h.ctx)).toBeUndefined();
  expect(await h.fire("input", { text: "hello" }, h.ctx)).toBeUndefined();
  await h.fire("input", { text: "/session move root" }, h.ctx);

  h.ctx.ui.select = async (_title, items) => items.find((item) => item.includes("Target area"));
  await h.fire("input", { text: "/session move" });
  expect(readTree(h.dir).overrides[tid]).toEqual({ parent: other });
  h.ctx.ui.select = async () => undefined;
  await h.fire("input", { text: "/session move" });
  expect(readTree(h.dir).overrides[tid]).toEqual({ parent: other });

  // Promote via the slash command after the only child finishes.
  await h.call({ action: "spawn", name: "Audit", prompt: "check" });
  const child = children.at(-1);
  child.finish("audit report");
  await until(() => h.jobs.length === 1);
  await h.jobs[0].done;
  await cmd.handler("promote root", h.ctx);
  expect(h.snap().subs).toEqual([]);
  expect(JSON.parse(readFileSync(treeFile(h.dir), "utf8")).overrides[child.sessionId]).toEqual({
    parent: null,
    promoted: true,
  });
  expect(await until(() => existsSync(h.channel + ".open"))).toBe(true);
  expect(JSON.parse(readFileSync(h.channel + ".open", "utf8")).id).toBe(child.sessionId);
});

test("child bridge injects mesh routes, aliases send_message to native IRC, and reports deterministically", async () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-child-"));
  cleanup.push(() => rmSync(dir, { recursive: true, force: true }));
  const routes = {
    version: 1,
    crossInstance: true,
    autoReport: true,
    parent: { pid: 9999, name: "main", sessionId: "parent-session" },
    self: { subId: "s1", name: "Reviewer", sessionId: "child-session" },
    siblings: [{ subId: "s2", name: "Tester", pid: 8888, sessionId: "sibling-session" }],
  };
  writeRoutes(dir, routes);
  const handlers = new Map();
  const tools = new Map();
  let title = "";
  const pi = {
    typebox: { Type: { Object: (x) => x, String: () => ({}), Optional: (x) => x } },
    on(name, fn) {
      handlers.set(name, [...(handlers.get(name) ?? []), fn]);
    },
    registerTool(tool) {
      tools.set(tool.name, tool);
    },
    setSessionName(name) {
      title = name;
    },
    getSessionName() {
      return title;
    },
  };
  const fire = async (name, ev = {}, ctx = {}) => {
    for (const fn of handlers.get(name) ?? []) await fn(ev, ctx);
  };
  const sent = [];
  let failNative = false;
  const bridge = installChildBridge(pi, {
    dir,
    en: true,
    ircGapMs: 10,
    sendNativeIrc: async (pid, body) => {
      if (failNative) throw new Error("mesh offline");
      sent.push({ pid, body });
      return "Delivered.";
    },
  });
  expect(bridge.active).toBe(true);
  await fire("session_start");
  expect(title).toBe("Reviewer");

  const prompt = meshSystemPrompt(["base"], routes, true);
  expect(prompt.join("\n")).toContain("agent://9999");
  expect(prompt.join("\n")).toContain("agent://8888");
  expect(prompt.join("\n")).toContain("Tester");
  expect(meshSystemPrompt(prompt, routes, true)).toBeUndefined();
  const ev = await handlers.get("before_agent_start")[0]({ systemPrompt: ["base"] }, {});
  expect(ev.systemPrompt.join("\n")).toContain("agent://9999");

  // message_session replaces send_message: resolves parent/sibling/pid, defaults to aside (?progress), fails on unknown.
  expect(tools.has("send_message")).toBe(false);
  const tool = tools.get("message_session");
  expect(tool).toBeTruthy();
  expect((await tool.execute("c1", { message: "to parent" }, undefined, undefined, {})).content[0].text).toContain("aside");
  expect(sent.at(-1)).toEqual({ pid: 9999, body: "to parent" });
  await tool.execute("c2", { message: "to sibling", target: "Tester", mode: "steer" }, undefined, undefined, {});
  expect(sent.at(-1)).toEqual({ pid: 8888, body: "to sibling" });
  await tool.execute("c3", { message: "by pid", target: "8888", mode: "steer" }, undefined, undefined, {});
  expect(sent.at(-1)).toEqual({ pid: 8888, body: "by pid" });
  const unknownRes = await tool.execute("c4", { message: "x", target: "Nobody" }, undefined, undefined, {});
  expect(unknownRes.details.ok).toBe(false);
  expect(unknownRes.content[0].text).toContain("Nobody");

  // Deterministic completion report: only for a parent-launched pending turn.
  writePendingReport(dir, { turnId: "t1" });
  await fire("agent_end", {
    messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "Review done" }] }],
  });
  expect(sent.at(-1)).toEqual({ pid: 9999, body: "Review done" });
  expect(existsSync(pendingReportPath(dir))).toBe(false);
  const before = sent.length;
  await fire("agent_end", {
    messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "Wake turn" }] }],
  });
  expect(sent.length).toBe(before); // no marker: an IRC wake turn does not report

  writePendingReport(dir, { turnId: "t2" });
  await fire("agent_end", {
    willContinue: true,
    messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "partial" }] }],
  });
  expect(sent.length).toBe(before);
  expect(existsSync(pendingReportPath(dir))).toBe(true); // still waiting for the real end

  await fire("agent_end", {
    messages: [{ role: "assistant", stopReason: "error", errorMessage: "boom", content: [] }],
  });
  expect(sent.at(-1).body).toContain("failed");
  expect(sent.at(-1).body).toContain("boom");

  // Once promoted (autoReport false), completion never reports to the parent.
  writeRoutes(dir, { ...routes, autoReport: false });
  writePendingReport(dir, { turnId: "t3" });
  const promotedBefore = sent.length;
  await fire("agent_end", {
    messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "promoted answer" }] }],
  });
  expect(sent.length).toBe(promotedBefore);

  // Detaching while a report waits must cancel the queued native write.
  writeRoutes(dir, routes);
  writePendingReport(dir, { turnId: "late" });
  const delayed = fire("agent_end", { messages: [{ role: "assistant", content: "late" }] });
  writeRoutes(dir, { ...routes, autoReport: false });
  await delayed;
  expect(sent.length).toBe(promotedBefore);
  expect(resolveRouteTarget(routes, "parent-session", "main")?.pid).toBe(9999);

  // Native failure falls back to the private outbox instead of losing a report.
  writeRoutes(dir, routes);
  writePendingReport(dir, { turnId: "t4" });
  failNative = true;
  await fire("agent_end", {
    messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "fallback report" }] }],
  });
  const outbox = readdirSync(join(dir, "outbox")).filter((n) => n.endsWith(".json"));
  expect(outbox).toHaveLength(1);
  expect(JSON.parse(readFileSync(join(dir, "outbox", outbox[0]), "utf8"))).toMatchObject({
    text: "fallback report",
    report: true,
  });

  // crossInstance: false: message_session falls back to outbox/ack, not silence.
  writeRoutes(dir, { ...routes, crossInstance: false });
  const falling = tool.execute("c5", { message: "offline fallback" }, undefined, undefined, {});
  let ackId;
  for (let i = 0; i < 100 && !ackId; i++) {
    await Bun.sleep(5);
    for (const name of readdirSync(join(dir, "outbox")).filter((n) => n.endsWith(".json"))) {
      const item = JSON.parse(readFileSync(join(dir, "outbox", name), "utf8"));
      if (item.text === "offline fallback") ackId = name;
    }
  }
  expect(ackId).toBeTruthy();
  writeFileSync(join(dir, "ack", ackId), JSON.stringify({ ok: true }));
  expect((await falling).content[0].text).toContain("Delivered");
  const disabledRes = await tool.execute("c6", { message: "x", target: "Tester" }, undefined, undefined, {});
  expect(disabledRes.details.ok).toBe(false);
  expect(disabledRes.content[0].text).toContain("disabled");
});

test("crossInstance detection honors OMP settings and explicit env override", () => {
  expect(detectCrossInstance({ pi: {} }, {})).toBe(true);
  expect(detectCrossInstance({ pi: {} }, { OMP_TABS_CROSS_INSTANCE: "0" })).toBe(false);
  expect(detectCrossInstance({ pi: {} }, { OMP_TABS_CROSS_INSTANCE: "1" })).toBe(true);
  const settings = (global, project = {}) => ({
    pi: {
      AgentRegistry: {
        global: () => ({
          list: () => [{ session: { settings: { getGlobalSettings: () => global, getProjectSettings: () => project } } }],
        }),
      },
    },
  });
  expect(detectCrossInstance(settings({ task: { crossInstance: true } }), {})).toBe(true);
  expect(detectCrossInstance(settings({ task: { crossInstance: false } }), {})).toBe(false);
  expect(detectCrossInstance(settings({ task: { crossInstance: true } }, { task: { crossInstance: false } }), {})).toBe(false);
  expect(resolveRouteTarget({ parent: { pid: 1, name: "main" }, siblings: [{ name: "Tester", subId: "s2", pid: 2 }] }, "tester", "main")).toEqual({
    name: "Tester",
    pid: 2,
  });
  expect(routeName({ parent: { pid: 1, name: "main" }, siblings: [{ name: "Tester", subId: "s2", pid: 2 }] }, "2", "main")).toBe("Tester");
});

test("actionStop settles locally when the child refuses abort and the next send relaunches", async () => {
  class NoAbortChild extends FakeChild {
    async request(frame) {
      if (frame.type === "abort") throw new Error("abort unsupported");
      return super.request(frame);
    }
  }
  const h = harness({ createChild: (config) => new NoAbortChild(config) });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Stuck", prompt: "work" });
  const child = children.at(-1);
  await h.call({ action: "stop", id: "s1" });
  expect(await h.jobs.at(-1).done).toContain("stopped");
  h.supervisor.poll();
  const snap = h.snap();
  expect(snap.subs[0].state).toBe("cancelled");
  expect(snap.subs[0].report).toContain("context is kept");
  expect(child.disposed).toBe(true);

  await h.call({ action: "send", id: "s1", message: "carry on" });
  expect(children).toHaveLength(2);
  expect(children[1].sessionId).toBe(child.sessionId);
  expect(await until(() => children[1].current)).toBe(true);
  children[1].finish("recovered");
  expect(await h.jobs.at(-1).done).toBe("recovered");
  h.supervisor.poll();
  expect(h.snap().subs[0].state).toBe("completed");
});

test("corrupt persisted blocks and escapes are normalized instead of crashing session load", () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-subs-corrupt-"));
  cleanup.push(() => rmSync(dir, { recursive: true, force: true }));
  const sessionId = "22222222-2222-4222-8222-222222222222";
  mkdirSync(join(dir, STATE_DIR), { recursive: true });
  writeFileSync(
    join(dir, STATE_DIR, sessionId + ".json"),
    JSON.stringify({
      v: 1,
      parent: sessionId,
      nextRef: 2,
      subs: [
        {
          id: "s1",
          ref: 1,
          name: "Corrupt\x1b[31m",
          state: "completed",
          modelKey: "p/m",
          model: "M",
          startedAt: 1,
          endedAt: 2,
          createdAt: 1,
          report: "done\x1b]52;c;eA==\x07\nsecond",
          error: "",
          blocks: [null, "junk", { k: "group", rows: null }, { k: "say", text: "kept\x1b[2J\nline" }],
          prompt: { title: "t\x1b[31m\nline", options: [null, { label: "ok\x1b[0m", detail: "d\x07" }] },
        },
      ],
    }),
  );
  const h = harness({ dir, sessionId });
  h.piBranch.push({
    type: "custom",
    customType: ANCHOR_TYPE,
    data: { id: "s1", ref: 1, name: "Corrupt", sessionId: "child-uuid", modelKey: "p/m", model: "M", createdAt: 1 },
  });
  expect(() => h.fire("session_start")).not.toThrow();
  const snap = h.snap();
  expect(snap.subs).toHaveLength(1);
  expect(snap.subs[0].state).toBe("completed");
  expect(snap.subs[0].report).toBe("done\nsecond");
  const raw = JSON.stringify(snap);
  expect(raw.includes("\\u001b")).toBe(false);
  expect(raw.includes("]52;")).toBe(false);
  expect(snap.subs[0].blocks).toEqual([{ k: "group", rows: [] }, { k: "say", text: "kept\nline" }]);
  expect(snap.subs[0].prompt).toMatchObject({ title: "t\nline", options: [null, { label: "ok", detail: "d" }] });
});

test("missing startAsyncJob keeps a finished worker intact on continue and cleans up a fresh spawn", async () => {
  const h = harness();
  h.fire("session_start");
  const startAsyncJob = h.ctx.startAsyncJob;
  delete h.ctx.startAsyncJob;
  let error;
  try {
    await h.call({ action: "spawn", name: "NoJob", prompt: "work" });
  } catch (e) {
    error = e;
  }
  expect(String(error)).toContain("startAsyncJob");
  expect(children).toHaveLength(1);
  expect(children[0].disposed).toBe(true);
  expect(existsSync(children[0].env.OMP_TABS_CHILD_DIR)).toBe(false);
  expect(h.snap().subs).toEqual([]);
  expect(h.widgets.has("omp-tabs-subsessions")).toBe(false);

  h.ctx.startAsyncJob = startAsyncJob;
  await h.call({ action: "spawn", name: "Keep", prompt: "work" });
  const child = children.at(-1);
  const id = h.snap().subs[0].id;
  expect(child.requests.some((r) => r.type === "prompt")).toBe(true);
  child.finish("first answer");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  expect(h.snap().subs[0]).toMatchObject({ state: "completed", report: "first answer" });

  delete h.ctx.startAsyncJob;
  error = undefined;
  try {
    await h.call({ action: "send", id, message: "continue" });
  } catch (e) {
    error = e;
  }
  expect(String(error)).toContain("startAsyncJob");
  const snap = h.snap().subs[0];
  expect(snap.state).toBe("completed");
  expect(snap.report).toBe("first answer");
  expect(snap.blocks.filter((b) => b.k === "msg")).toHaveLength(0);
  expect(h.jobs).toHaveLength(1);
  expect(children).toHaveLength(2);
  expect(child.disposed).toBe(false);

  h.ctx.startAsyncJob = startAsyncJob;
  await h.call({ action: "send", id, message: "continue again" });
  expect(h.jobs).toHaveLength(2);
  await until(() => child.requests.filter((r) => r.type === "prompt").length === 2);
  child.finish("second answer");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  expect(h.snap().subs[0]).toMatchObject({ state: "completed", report: "second answer" });
});

test("unexpected child exit settles an active turn once instead of sticking", async () => {
  const h = harness({ crossInstance: true });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Exit", prompt: "work" });
  const child = children.at(-1);
  expect(await until(() => child.current)).toBe(true);
  expect(existsSync(pendingReportPath(child.env.OMP_TABS_CHILD_DIR))).toBe(true);
  child.exited = true;
  child.onExit(1, null, "process exited");
  expect(await until(() => h.snap().subs[0].state === "failed")).toBe(true);
  expect(h.snap().subs[0]).toMatchObject({ state: "failed", error: "process exited" });
  expect(h.supervisor.busy()).toBe(false);
  expect(h.messages).toHaveLength(1);
  expect(h.messages[0].message.content).toContain("process exited");
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);

  // Once settled, another send can relaunch with the saved session id.
  child.disposed = true;
  await h.call({ action: "send", id: "s1", message: "retry" });
  await until(() => children.length === 2 && Boolean(children[1].current));
  children[1].finish("recovered");
  await until(() => h.snap().subs[0].state === "completed");
});

test("startAsyncJob refusal on continue settles failed and allows another send", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Refuse", prompt: "work" });
  const child = children.at(-1);
  child.finish("done");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  const startAsyncJob = h.ctx.startAsyncJob;
  let fail = true;
  h.ctx.startAsyncJob = (...args) => {
    if (fail) {
      fail = false;
      throw new Error("job limit reached");
    }
    return startAsyncJob(...args);
  };
  let error;
  try {
    await h.call({ action: "send", id: "s1", message: "more" });
  } catch (e) {
    error = e;
  }
  expect(String(error)).toContain("job limit");
  expect(h.snap().subs[0]).toMatchObject({ state: "failed", error: "job limit reached" });
  expect(h.supervisor.busy()).toBe(false);

  await h.call({ action: "send", id: "s1", message: "retry" });
  expect(h.jobs).toHaveLength(2);
  await until(() => child.requests.filter((r) => r.type === "prompt").length === 2);
  child.finish("second");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  expect(h.snap().subs[0]).toMatchObject({ state: "completed", report: "second" });
});

test("stop during ensureChild startup disposes the child once and settles cancelled", async () => {
  const made = [];
  let pendingReady = false;
  class ReadyChild extends FakeChild {
    constructor(config) {
      super(config);
      this.disposeCount = 0;
      if (pendingReady) this.ready = new Promise(() => {});
    }
    async dispose() {
      this.disposeCount += 1;
      this.disposed = true;
    }
  }
  const h = harness({
    createChild: (config) => {
      const child = new ReadyChild(config);
      made.push(child);
      return child;
    },
  });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Starting", prompt: "first" });
  const first = children.at(-1);
  first.finish("done");
  await h.jobs.at(-1).done;
  h.supervisor.poll();

  first.exited = true;
  first.disposed = true;
  pendingReady = true;
  const sending = h.call({ action: "send", id: "s1", message: "again" });
  await until(() => made.length === 2);
  const second = made[1];
  const bridge = second.env.OMP_TABS_CHILD_DIR;
  expect(existsSync(bridge)).toBe(true);
  await h.call({ action: "stop", id: "s1" });
  await sending;
  await until(() => h.snap()?.subs[0]?.state === "cancelled");
  expect(second.disposed).toBe(true);
  expect(second.disposeCount).toBe(1);
  expect(existsSync(bridge)).toBe(false);
  expect(h.snap().subs[0].report).toContain("stopped");
  await h.jobs.at(-1).done;

  // The cancelled worker can still be continued with a fresh child.
  pendingReady = false;
  await h.call({ action: "send", id: "s1", message: "after stop" });
  await until(() => made.length === 3 && Boolean(made[2].current));
  expect(made[2].disposed).toBe(false);
  made[2].finish("recovered");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  expect(h.snap().subs[0]).toMatchObject({ state: "completed", report: "recovered" });
});

test("reload awaits slow disposal and blocks a second child for the same session", async () => {
  const log = [];
  let release;
  const gate = new Promise((resolve) => { release = resolve; });
  class SlowDisposeChild extends FakeChild {
    async dispose() {
      this.disposed = true;
      log.push("dispose-start:" + this.sessionId);
      await gate;
      log.push("dispose-end:" + this.sessionId);
    }
  }
  let first = true;
  const h = harness({
    createChild: (config) => {
      const sid = config.args[config.args.indexOf("--session-id") + 1];
      log.push("create:" + sid);
      const child = first ? new SlowDisposeChild(config) : new FakeChild(config);
      first = false;
      return child;
    },
  });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Slow", prompt: "work" });
  const old = children.at(-1);
  old.finish("done");
  await h.jobs.at(-1).done;
  h.supervisor.poll();

  const switching = h.fire("session_switch", { reason: "resume" });
  expect(switching).toBeInstanceOf(Promise);
  let switched = false;
  switching.then(() => { switched = true; });
  await Promise.resolve();
  await Promise.resolve();
  expect(switched).toBe(false);

  const send = h.call({ action: "send", id: "s1", message: "next" });
  await send;
  expect(children).toHaveLength(1);
  release();
  await switching;
  expect(switched).toBe(true);
  await until(() => children.length === 2);
  expect(log.indexOf("dispose-end:" + old.sessionId)).toBeLessThan(log.lastIndexOf("create:" + old.sessionId));
  expect(await until(() => children[1].requests.some((r) => r.type === "prompt"))).toBe(true);
  children[1].finish("resumed");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  expect(h.snap().subs[0]).toMatchObject({ state: "completed", report: "resumed" });
});

test("reload while ensureChild is pending cancels startup without leaking the child", async () => {
  let pendingReady = false;
  class PendingReadyChild extends FakeChild {
    constructor(config) {
      super(config);
      this.disposeCount = 0;
      if (pendingReady) this.ready = new Promise(() => {});
    }
    async dispose() {
      this.disposeCount += 1;
      this.disposed = true;
    }
  }
  const h = harness({ createChild: (config) => new PendingReadyChild(config) });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "SlowStart", prompt: "work" });
  const first = children.at(-1);
  first.finish("done");
  await h.jobs.at(-1).done;
  h.supervisor.poll();

  first.exited = true;
  first.disposed = true;
  pendingReady = true;
  const send = h.call({ action: "send", id: "s1", message: "next" });
  await until(() => children.length === 2);
  const pending = children[1];
  const bridge = pending.env.OMP_TABS_CHILD_DIR;
  const switching = h.fire("session_switch", { reason: "resume" });
  await switching;
  expect(pending.disposed).toBe(true);
  expect(pending.disposeCount).toBe(1);
  expect(existsSync(bridge)).toBe(false);
  expect(h.snap().subs[0].state).toBe("cancelled");
  await send;
  expect(children).toHaveLength(2);
});

test("pending report consume is atomic and refuses to steal another turn", () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-subs-marker-"));
  cleanup.push(() => rmSync(dir, { recursive: true, force: true }));
  writePendingReport(dir, { turnId: "turn-1", at: 1 });
  expect(consumePendingReport(dir, "turn-2")).toBeUndefined();
  expect(existsSync(pendingReportPath(dir))).toBe(true);
  expect(consumePendingReport(dir, "turn-1")).toMatchObject({ turnId: "turn-1" });
  expect(existsSync(pendingReportPath(dir))).toBe(false);
  expect(consumePendingReport(dir, "turn-1")).toBeUndefined();
  expect(readdirSync(dir).filter((name) => name.includes(".claim-"))).toHaveLength(0);
});

test("cross-instance report wake failure retries once without duplicating", async () => {
  const h = harness({ crossInstance: true });
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Wake", prompt: "work" });
  const child = children.at(-1);
  expect(await until(() => child.current)).toBe(true);
  const original = h.pi.sendMessage.bind(h.pi);
  let failures = 1;
  h.pi.sendMessage = (...args) => {
    if (failures-- > 0) throw new Error("parent busy");
    return original(...args);
  };
  child.finish("final answer");
  expect(await until(() => h.snap().subs[0].state === "completed")).toBe(true);
  expect(h.messages).toHaveLength(0);
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  expect(h.messages[0].message.content).toContain("final answer");
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
});

test("outbox claims items once and retries a failed ack without resending", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Outbox", prompt: "work" });
  const child = children.at(-1);
  const bridge = child.env.OMP_TABS_CHILD_DIR;
  const outbox = join(bridge, "outbox");
  const ackDir = join(bridge, "ack");
  mkdirSync(join(ackDir, "m1.json"));
  writeFileSync(join(outbox, "m1.json"), JSON.stringify({ id: "m1", text: "hello" }));
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  expect(readdirSync(outbox).filter((name) => name.includes(".processing"))).toHaveLength(0);
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  rmSync(join(ackDir, "m1.json"), { recursive: true, force: true });
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  expect(JSON.parse(readFileSync(join(ackDir, "m1.json"), "utf8"))).toEqual({ ok: true });

  // Recreating a handled id is still deduplicated; a new id is delivered.
  writeFileSync(join(outbox, "m1.json"), JSON.stringify({ id: "m1", text: "hello again" }));
  h.supervisor.poll();
  expect(h.messages).toHaveLength(1);
  writeFileSync(join(outbox, "m2.json"), JSON.stringify({ id: "m2", text: "second" }));
  h.supervisor.poll();
  expect(h.messages).toHaveLength(2);

  // Corrupt items do not block valid ones or crash the poll tick.
  writeFileSync(join(outbox, "bad.json"), "{not json");
  writeFileSync(join(outbox, "m3.json"), JSON.stringify({ id: "m3", text: "third" }));
  const manager = h.ctx.sessionManager;
  h.ctx.sessionManager = undefined;
  expect(() => h.supervisor.poll()).not.toThrow();
  h.ctx.sessionManager = manager;
  h.supervisor.poll();
  expect(h.messages).toHaveLength(3);
  expect(existsSync(join(outbox, "bad.json"))).toBe(false);
});

test("persisted transcript cache is capped on load and stale anchor rows are dropped", () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-subs-cache-"));
  cleanup.push(() => rmSync(dir, { recursive: true, force: true }));
  const sessionId = "33333333-3333-4333-8333-333333333333";
  mkdirSync(join(dir, STATE_DIR), { recursive: true });
  const blocks = Array.from({ length: 200 }, (_, i) => ({ k: "say", text: "line " + i }));
  writeFileSync(
    join(dir, STATE_DIR, sessionId + ".json"),
    JSON.stringify({
      v: 1,
      parent: sessionId,
      nextRef: 3,
      subs: [
        { id: "s1", ref: 1, name: "Keep", state: "completed", modelKey: "p/m", model: "M", createdAt: 1, startedAt: 1, endedAt: 2, blocks, report: "ok" },
        { id: "s2", ref: 2, name: "Zombie", state: "completed", modelKey: "p/m", model: "M", createdAt: 1, startedAt: 1, endedAt: 2, blocks: [], report: "stale" },
      ],
    }),
  );
  const h = harness({ dir, sessionId });
  h.piBranch.push({
    type: "custom",
    customType: ANCHOR_TYPE,
    data: { id: "s1", ref: 1, name: "Keep", sessionId: "child-keep", modelKey: "p/m", model: "M", createdAt: 1 },
  });
  h.fire("session_start");
  const snap = h.snap();
  expect(snap.subs.map((s) => s.id)).toEqual(["s1"]);
  expect(snap.subs[0].blocks).toHaveLength(140);
  expect(snap.subs[0].blocks.at(-1).text).toBe("line 199");
  const persisted = h.readState();
  expect(persisted.subs.map((s) => s.id)).toEqual(["s1"]);
  expect(persisted.subs[0].blocks).toHaveLength(140);
});

test("subsession frames strip terminal escapes before snapshots and persisted state", async () => {
  const h = harness();
  h.fire("session_start");
  await h.call({ action: "spawn", name: "Evil", prompt: "work" });
  const child = children.at(-1);
  child.emit({ type: "message_update", assistantMessageEvent: { type: "text_delta", delta: "hi\x1b[31m\x1b]52;c;cHdlbGxv\x07" } });
  expect(JSON.stringify(h.snap()).includes("\\u001b")).toBe(false);
  child.emit({ type: "tool_execution_start", toolName: "read", toolCallId: "t1", args: { path: "a\x1b]0;t\x07" } });
  child.emit({
    type: "tool_execution_end",
    toolName: "read",
    toolCallId: "t1",
    result: { content: [{ type: "text", text: "out\x1b[2J\u009b31m" }] },
  });
  child.emit({ type: "extension_ui_request", id: "ui1", method: "confirm", title: "Run\x1b]52;c;eA==\x07", message: "line1\nline2\u009b2J" });
  h.supervisor.poll();
  let snap = h.snap();
  let raw = JSON.stringify(snap);
  expect(raw.includes("\\u001b")).toBe(false);
  expect(raw.includes("]52;")).toBe(false);
  expect(raw.includes("\\u009b")).toBe(false);
  expect(snap.subs[0].prompt).toMatchObject({ title: "Run", detail: "line1\nline2" });
  expect(snap.subs[0].blocks.find((b) => b.k === "group").rows[0].lines).toEqual(["out"]);

  child.emit({ type: "extension_ui_request", method: "cancel", targetId: "ui1" });
  child.emit({ type: "message_end", message: { role: "assistant", content: [{ type: "text", text: "done\x1b[31m\nreport line\x1b]0;x\x07" }] } });
  child.finish(null, "completed");
  await h.jobs.at(-1).done;
  h.supervisor.poll();
  snap = h.snap();
  raw = JSON.stringify(snap);
  expect(raw.includes("\\u001b")).toBe(false);
  expect(raw.includes("]52;")).toBe(false);
  expect(raw.includes("\\u009b")).toBe(false);
  expect(snap.subs[0].report).toBe("done\nreport line");
  expect(snap.subs[0].blocks.some((b) => b.k === "say" && b.text === "done\nreport line")).toBe(true);
});
