import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import tabHost from "../src/omp-tabs-host.ts";

const cleanup = [];
afterEach(() => {
  for (const fn of cleanup.splice(0)) fn();
});

const TIMERS_KEY = Symbol.for("omp-tabs.host.timers.v1");

function host(channel, work) {
  const handlers = new Map();
  const pi = {
    on: (event, fn) => handlers.set(event, [...(handlers.get(event) ?? []), fn]),
    registerCommand() {},
    registerTool() {},
    pi: { SessionManager: { listForPicker: async () => ({ complete: Promise.resolve([]) }) } },
  };
  const saved = { ...process.env };
  process.env.OMP_TABS_CHANNEL = channel;
  process.env.OMP_TABS_ACTIVE = "1";
  process.env.OMP_TABS_MESSAGES = "classic";
  for (const name of ["OMP_TABS_FOLDS", "OMP_TABS_CHIMES", "OMP_TABS_WORKSPACE", "OMP_TABS_BUDDY", "OMP_TABS_EXE", "OMP_TABS_ADMIN"]) {
    delete process.env[name];
  }
  try {
    tabHost(pi);
  } finally {
    for (const name of Object.keys(process.env)) if (!(name in saved)) delete process.env[name];
    Object.assign(process.env, saved);
  }
  const ctx = {
    mode: "tui",
    agent: { kind: "main", id: "Main" },
    cwd: work,
    isIdle: () => true,
    hasPendingMessages: () => false,
    getAsyncJobSnapshot: () => ({ running: [] }),
    getPendingToolApprovals: () => [],
    getPendingPlanReview: () => undefined,
    abort() {},
    shutdown() {},
    ui: { getEditorText: () => "", notify() {}, setWidget() {} },
    sessionManager: {
      getSessionId: () => "11111111-1111-4111-8111-111111111111",
      getCwd: () => work,
      getSessionDir: () => work,
      getBranch: () => [],
    },
  };
  const fire = (event) => {
    let last;
    for (const fn of handlers.get(event) ?? []) last = fn({ type: event }, ctx);
    return last;
  };
  return { fire };
}

test("one host polling timer per channel survives reload overlap and token-checked shutdown", () => {
  const work = mkdtempSync(join(tmpdir(), "omp-tabs-host-timer-"));
  cleanup.push(() => rmSync(work, { recursive: true, force: true }));
  const channel = join(work, "1.close");
  const first = host(channel, work);
  first.fire("session_start");
  const timers = Reflect.get(globalThis, TIMERS_KEY);
  expect(timers?.get(channel)).toBeDefined();
  const firstHandle = timers.get(channel);

  // A new module/instance binding the same channel replaces the old timer.
  const second = host(channel, work);
  second.fire("session_start");
  const secondHandle = timers.get(channel);
  expect(secondHandle).toBeDefined();
  expect(secondHandle).not.toBe(firstHandle);

  // The old instance's late shutdown must not clear the new timer.
  first.fire("session_shutdown");
  expect(timers.get(channel)).toBe(secondHandle);
  second.fire("session_shutdown");
  expect(timers.has(channel)).toBe(false);
});
