import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import tabHost from "../src/omp-tabs-host.ts";

const cleanup = [];
afterEach(() => {
  for (const fn of cleanup.splice(0)) fn();
});

async function until(check, ms = 3000) {
  for (const end = Date.now() + ms; Date.now() < end; await Bun.sleep(20)) if (check()) return true;
  return check();
}

// One tab as the launcher sees it: the control channel plus a main session
// whose state the test sets. shutdown() only records the call, as when OMP
// defers the exit until the run ends.
function tab(state) {
  const dir = mkdtempSync(join(tmpdir(), "omp-tabs-close-"));
  const channel = join(dir, "1.close");
  const env = { ...process.env };
  Object.assign(process.env, {
    OMP_TABS_CHANNEL: channel,
    OMP_TABS_ACTIVE: "1",
    OMP_TABS_WORKSPACE: "1",
    OMP_TABS_MESSAGES: "classic",
  });
  for (const name of ["OMP_TABS_FOLDS", "OMP_TABS_CHIMES", "OMP_TABS_EXE", "OMP_TABS_ADMIN"]) delete process.env[name];
  const handlers = new Map();
  const pi = {
    on: (event, fn) => handlers.set(event, [...(handlers.get(event) ?? []), fn]),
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
  const calls = [];
  const ctx = {
    mode: "tui",
    agent: { kind: "main", id: "Main" },
    isIdle: () => state.idle,
    abort: () => calls.push("abort"),
    shutdown: () => calls.push("shutdown"),
    hasPendingMessages: () => false,
    getAsyncJobSnapshot: () => ({ running: Array(state.jobs).fill({}) }),
    getPendingToolApprovals: () => [],
    getPendingPlanReview: () => undefined,
    ui: { getEditorText: () => state.draft, notify() {} },
    sessionManager: {
      getSessionId: () => "11111111-1111-4111-8111-111111111111",
      getCwd: () => process.cwd(),
      getSessionDir: () => dir,
    },
  };
  const fire = (event, ev = {}) => (handlers.get(event) ?? []).forEach((fn) => fn(ev, ctx));
  cleanup.push(() => {
    fire("session_shutdown");
    rmSync(dir, { recursive: true, force: true });
  });
  const read = () => (existsSync(channel) ? readFileSync(channel, "utf8") : "");
  const send = (op) => writeFileSync(channel, op + " " + Date.now());
  const history = async () => {
    writeFileSync(channel + ".list", "list");
    const served = await until(() => existsSync(channel + ".history"), 1500);
    rmSync(channel + ".history", { force: true });
    rmSync(channel + ".list", { force: true });
    return served;
  };
  return { calls, fire, read, send, history, channel };
}

test("a confirmed close interrupts a run paused on background work and keeps the tab served", async () => {
  // Nothing streams while the run waits on a job, so the session is idle.
  const t = tab({ idle: true, jobs: 1, draft: "" });
  t.fire("session_start");
  t.send("close");
  expect(await until(() => t.read() === "working")).toBe(true);
  t.send("confirm");
  expect(await until(() => t.read() === "closing")).toBe(true);
  expect(t.calls).toEqual(["abort", "shutdown"]);
  // OMP may still defer the exit: history, progress, folds and a later close
  // request keep working.
  expect(await t.history()).toBe(true);
  t.send("close");
  expect(await until(() => t.read() === "working")).toBe(true);
  // Only session_shutdown stops the poller, and the next bind starts it again.
  t.fire("session_shutdown");
  expect(await t.history()).toBe(false);
  t.fire("session_switch");
  expect(await t.history()).toBe(true);
});

test("a close interrupts only work, never an idle session or a draft", async () => {
  const state = { idle: true, jobs: 0, draft: "" };
  const t = tab(state);
  t.fire("session_start");
  state.draft = "unsent";
  t.send("close");
  expect(await until(() => t.read() === "draft")).toBe(true);
  t.send("confirm");
  expect(await until(() => t.read() === "closing")).toBe(true);
  expect(t.calls).toEqual(["shutdown"]);
  state.draft = "";
  t.send("close");
  expect(await until(() => t.calls.length === 2)).toBe(true);
  expect(t.calls).toEqual(["shutdown", "shutdown"]);
});

test("tab host publishes semantic state without chimes, including short failed turns", async () => {
  const state = { idle: true, jobs: 0, draft: "" };
  const t = tab(state);
  t.fire("session_start");
  expect(await until(() => existsSync(t.channel + ".state"))).toBe(true);
  const readState = () => JSON.parse(readFileSync(t.channel + ".state", "utf8"));
  expect(readState()).toMatchObject({ v: 1, state: "idle", mode: "idle" });

  state.idle = false;
  t.fire("agent_start");
  expect(await until(() => readState().state === "working" && readState().mode === "working")).toBe(true);

  state.idle = true;
  t.fire("agent_end", { messages: [{ role: "assistant", stopReason: "error" }] });
  expect(await until(() => readState().state === "error" && readState().mode === "idle")).toBe(true);
  expect(readState().recent.at(-1)).toMatchObject({ state: "error" });
});
