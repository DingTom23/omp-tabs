import { expect, test } from "bun:test";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import tabHost, { createStateBeacon, installStateBeacon } from "../src/omp-tabs-host.ts";
import { installIrc } from "../src/omp-tabs-irc.ts";

test("state beacon dedupes live modes and preserves one-shot events in a recent log", () => {
  const emitted = [];
  const beacon = createStateBeacon((doc) => emitted.push(JSON.parse(doc)));
  beacon.sync("idle");
  beacon.sync("idle");
  expect(emitted).toHaveLength(1);
  expect(emitted[0]).toMatchObject({ v: 1, seq: 1, state: "idle", mode: "idle" });

  beacon.sync("working");
  beacon.event("message");
  beacon.event("message");
  expect(emitted.map((doc) => doc.state)).toEqual(["idle", "working", "message", "message"]);
  expect(emitted.at(-1)).toMatchObject({ seq: 4, state: "message", mode: "working" });
  expect(emitted.at(-1).recent.map((entry) => entry.state)).toEqual(["idle", "working", "message", "message"]);

  beacon.event("done");
  beacon.sync("idle");
  expect(emitted.at(-1)).toMatchObject({ seq: 5, state: "done", mode: "idle" });

  beacon.sync("waiting");
  beacon.event("bogus");
  expect(emitted.at(-1)).toMatchObject({ seq: 6, state: "waiting", mode: "waiting" });

  for (let i = 0; i < 30; i++) beacon.sync(i % 2 ? "idle" : "working");
  expect(emitted.at(-1).recent).toHaveLength(24);
  expect(emitted.at(-1).seq).toBe(36);
});

test("state beacon publishes drafts without advancing turn events", () => {
  const emitted = [];
  const beacon = createStateBeacon((doc) => emitted.push(JSON.parse(doc)));
  beacon.sync("idle");
  expect(emitted.at(-1)).toMatchObject({ seq: 1, state: "idle", mode: "idle", draft: false });
  beacon.setDraft(false);
  expect(emitted).toHaveLength(1);
  beacon.setDraft(true);
  expect(emitted.at(-1)).toMatchObject({ seq: 1, state: "idle", mode: "idle", draft: true });
  beacon.setDraft(true);
  expect(emitted).toHaveLength(2);
  beacon.sync("working");
  expect(emitted.at(-1)).toMatchObject({ seq: 2, state: "working", mode: "working", draft: true });

  beacon.setDraft(false);
  expect(emitted.at(-1)).toMatchObject({ seq: 2, state: "working", mode: "working", draft: false });
  expect(emitted.at(-1).recent.map((entry) => entry.state)).toEqual(["idle", "working"]);
  beacon.reset();
  expect(emitted.at(-1)).toMatchObject({ seq: 3, state: "idle", mode: "idle", draft: false });
});

test("state beacon mirrors the composer draft option", () => {
  const handlers = new Map();
  const emitted = [];
  const pi = { on(name, fn) { handlers.set(name, [...(handlers.get(name) ?? []), fn]); } };
  let draft = "";
  let mode = "idle";
  const state = installStateBeacon(pi, (doc) => emitted.push(JSON.parse(doc)), {
    runtime: () => mode,
    draft: () => draft.length > 0,
  });
  const fire = (name) => {
    for (const fn of handlers.get(name) ?? []) fn({ type: name }, { mode: "tui", agent: { kind: "main" }, ui: {} });
  };
  fire("session_start");
  expect(emitted.at(-1)).toMatchObject({ state: "idle", mode: "idle", draft: false });
  draft = "unsent";
  state.sync();
  expect(emitted.at(-1)).toMatchObject({ state: "idle", mode: "idle", draft: true });
  fire("agent_start");
  expect(emitted.at(-1)).toMatchObject({ state: "working", mode: "working", draft: true });
  draft = "";
  mode = "working";
  state.sync();
  expect(emitted.at(-1)).toMatchObject({ state: "working", mode: "working", draft: false });
});

test("tab host reports the composer draft in its state beacon", async () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-tabs-state-"));
  const channel = join(dir, "1.close");
  const env = { ...process.env };
  Object.assign(process.env, {
    OMP_TABS_CHANNEL: channel,
    OMP_TABS_ACTIVE: "1",
    OMP_TABS_WORKSPACE: "1",
    OMP_TABS_MESSAGES: "classic",
  });
  for (const name of ["OMP_TABS_FOLDS", "OMP_TABS_CHIMES", "OMP_TABS_EXE", "OMP_TABS_ADMIN", "OMP_TABS_BUDDY"]) delete process.env[name];
  const handlers = new Map();
  const pi = {
    on(event, fn) {
      handlers.set(event, [...(handlers.get(event) ?? []), fn]);
    },
    registerCommand() {},
    registerTool() {},
    pi: { SessionManager: { listForPicker: async () => ({ complete: Promise.resolve([]) }) } },
  };
  try {
    tabHost(pi);
  } finally {
    for (const name of Object.keys(process.env)) if (!(name in env)) delete process.env[name];
    Object.assign(process.env, env);
  }
  let draft = "";
  const ctx = {
    mode: "tui",
    agent: { kind: "main", id: "Main" },
    isIdle: () => true,
    abort() {},
    shutdown() {},
    hasPendingMessages: () => false,
    getAsyncJobSnapshot: () => ({ running: [] }),
    getPendingToolApprovals: () => [],
    getPendingPlanReview: () => undefined,
    ui: { getEditorText: () => draft, notify() {} },
    sessionManager: {
      getSessionId: () => "11111111-1111-4111-8111-111111111111",
      getCwd: () => process.cwd(),
      getSessionDir: () => dir,
    },
  };
  const fire = (event, ev = {}) => (handlers.get(event) ?? []).forEach((fn) => fn({ type: event, ...ev }, ctx));
  const read = () => (existsSync(channel + ".state") ? JSON.parse(readFileSync(channel + ".state", "utf8")) : null);
  try {
    fire("session_start");
    for (const end = Date.now() + 3000; Date.now() < end && !read(); await Bun.sleep(20));
    expect(read()).toMatchObject({ state: "idle", mode: "idle", draft: false });
    draft = "unsent text";
    for (const end = Date.now() + 3000; Date.now() < end && !read()?.draft; await Bun.sleep(20));
    expect(read()).toMatchObject({ state: "idle", mode: "idle", draft: true });
    draft = "";
    for (const end = Date.now() + 3000; Date.now() < end && read()?.draft; await Bun.sleep(20));
    expect(read()).toMatchObject({ state: "idle", mode: "idle", draft: false });
  } finally {
    fire("session_shutdown");
    rmSync(dir, { recursive: true, force: true });
  }
});

test("state transitions cover working, waiting, done, error, message and cancellation", () => {
  const handlers = new Map();
  const emitted = [];
  const pi = {
    on(name, fn) {
      handlers.set(name, [...(handlers.get(name) ?? []), fn]);
    },
  };
  let keys;
  let runtime = "idle";
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    ui: {
      onTerminalInput(fn) {
        keys = fn;
        return () => {
          keys = undefined;
        };
      },
    },
  };
  const subCtx = { mode: "tui", agent: { kind: "subagent" } };
  const fire = (name, ev = {}, c = ctx) => {
    for (const fn of handlers.get(name) ?? []) fn({ type: name, ...ev }, c);
  };
  const state = installStateBeacon(pi, (doc) => emitted.push(JSON.parse(doc)), { runtime: () => runtime });
  const last = () => emitted.at(-1);

  fire("session_start");
  expect(last()).toMatchObject({ state: "idle", mode: "idle" });
  fire("agent_start", {}, subCtx);
  expect(last().state).toBe("idle");

  runtime = "working";
  fire("agent_start");
  expect(last()).toMatchObject({ state: "working", mode: "working" });

  fire("tool_execution_start", { toolName: "ask", toolCallId: "a1" });
  expect(last()).toMatchObject({ state: "waiting", mode: "waiting" });
  fire("tool_execution_end", { toolName: "ask", toolCallId: "a1" });
  expect(last()).toMatchObject({ state: "working", mode: "working" });

  fire("tool_approval_requested", { approvalId: 1 });
  expect(last()).toMatchObject({ state: "waiting", mode: "waiting" });
  fire("tool_approval_resolved", { approvalId: 1 });
  expect(last()).toMatchObject({ state: "working", mode: "working" });
  fire("plan_review_requested", { reviewId: 2 });
  expect(last()).toMatchObject({ state: "waiting", mode: "waiting" });
  fire("plan_review_resolved", { reviewId: 2 });
  expect(last()).toMatchObject({ state: "working", mode: "working" });

  state.message();
  expect(last()).toMatchObject({ state: "message", mode: "working" });
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }], willContinue: true });
  expect(last().state).toBe("message");

  runtime = "idle";
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] });
  expect(last()).toMatchObject({ state: "done", mode: "idle" });
  expect(last().recent.map((entry) => entry.state)).toContain("message");

  fire("agent_start");
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "error" }] });
  expect(last()).toMatchObject({ state: "error", mode: "idle" });

  // A still-running managed subsession keeps working after the parent turn settles.
  runtime = "working";
  fire("agent_start");
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] });
  expect(last().recent.map((entry) => entry.state).slice(-2)).toEqual(["done", "working"]);
  expect(last()).toMatchObject({ state: "working", mode: "working" });

  // Aborted turns go idle, without a done event.
  runtime = "idle";
  fire("agent_start");
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "aborted" }] });
  expect(last()).toMatchObject({ state: "idle", mode: "idle" });

  // Esc while a run is paused cancels the settled result.
  fire("agent_start");
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }], willContinue: true });
  keys("\x1b");
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] });
  expect(last()).toMatchObject({ state: "idle", mode: "idle" });
  expect(last().recent.at(-1).state).toBe("idle");

  // A pending ask/approval that never resolved is cleared when the turn ends
  // fatally or is aborted, so the amber ! cannot stick.
  fire("agent_start");
  fire("tool_execution_start", { toolName: "ask", toolCallId: "stuck" });
  expect(state.waiting()).toBe(true);
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "error" }] });
  expect(state.waiting()).toBe(false);
  expect(last()).toMatchObject({ state: "error", mode: "idle" });

  fire("agent_start");
  fire("tool_approval_requested", { approvalId: 9 });
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "aborted" }] });
  expect(state.waiting()).toBe(false);
  expect(last()).toMatchObject({ state: "idle", mode: "idle" });

  // A normal end keeps waiting while the runtime still reports a pending
  // approval, then clears it once that approval disappears.
  fire("agent_start");
  fire("tool_execution_start", { toolName: "ask", toolCallId: "held" });
  runtime = "waiting";
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] });
  expect(state.waiting()).toBe(true);
  expect(last()).toMatchObject({ state: "waiting", mode: "waiting" });
  runtime = "idle";
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] });
  expect(state.waiting()).toBe(false);
  expect(last()).toMatchObject({ state: "done", mode: "idle" });

  fire("session_shutdown");
  expect(keys).toBeUndefined();
});

test("IRC live messages notify the state beacon but history and own outgoing do not", async () => {
  const handlers = new Map();
  const notified = [];
  const pi = {
    on(name, fn) {
      handlers.set(name, [...(handlers.get(name) ?? []), fn]);
    },
    registerCommand() {},
  };
  const oldTs = Date.parse("2026-12-27T10:05:00Z");
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: {
      getBranch: () => [
        {
          type: "custom_message",
          customType: "irc:incoming",
          display: true,
          content: "old",
          details: { id: "m0", from: "worker_1", fromLabel: "Worker 1", message: "old history" },
          timestamp: oldTs,
        },
      ],
    },
    ui: { setWidget() {} },
  };
  const fire = (name, ev = {}) => {
    for (const fn of handlers.get(name) ?? []) fn({ type: name, ...ev }, ctx);
  };
  const irc = installIrc(pi, {
    lang: "en",
    wrap: async () => () => {},
    onMessage: (entry) => notified.push(entry),
  });
  fire("session_start");
  await Bun.sleep(10);
  expect(notified).toEqual([]);

  const incoming = {
    role: "custom",
    customType: "irc:incoming",
    display: true,
    details: { id: "m1", from: "agent_a", toLabel: "main", message: "hello" },
    timestamp: Date.now(),
  };
  fire("message_end", { message: incoming });
  expect(notified).toHaveLength(1);
  expect(notified[0]).toMatchObject({ kind: "incoming", body: "hello" });
  fire("message_end", { message: incoming });
  expect(notified).toHaveLength(1);

  // Outgoing agent:// writes from this main tab are not new mail for itself.
  fire("tool_execution_start", {
    toolCallId: "w1",
    toolName: "write",
    args: { path: "agent://peer", content: "outgoing note" },
  });
  fire("tool_execution_end", { toolCallId: "w1", toolName: "write", result: {} });
  expect(notified).toHaveLength(1);

  // Automatic replies are not unread mail for the replying tab either.
  fire("message_end", {
    message: {
      role: "custom",
      customType: "irc:autoreply",
      display: true,
      details: { from: "agent_a", to: "main", body: "auto ack" },
      timestamp: Date.now(),
    },
  });
  expect(notified).toHaveLength(1);

  // A managed subsession reporting back to main is incoming mail.
  expect(irc.record({ kind: "outgoing", from: "Reviewer", to: "main", body: "sub report", ts: Date.now() })).toBe(true);
  expect(notified).toHaveLength(2);
  expect(notified[1]).toMatchObject({ from: "Reviewer", to: "main", body: "sub report" });
  fire("session_shutdown");
});
