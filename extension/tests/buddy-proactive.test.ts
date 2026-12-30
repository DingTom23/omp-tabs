import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  BUDDY_STATE_FILE, DECISION_LOG_LIMIT, DEFAULT_DEBOUNCE_MS, PROACTIVE_WAKE_MARKER, WAITING_DEBOUNCE_MS,
  appendDecision, createProactiveMonitor, emptyProactiveState, evaluateRevisits, installBuddyProactive,
  isProactiveWakeText, isSignalStale, loadProactiveState, normalizeProactiveState, observationHash,
  proactiveStatePath, readProactiveConfig, saveProactiveState,
} from "../src/omp-tabs-buddy-proactive.ts";
import { appendMemoryEntry } from "../src/omp-tabs-buddy-memory.ts";
import { collectTabs } from "../src/omp-tabs-buddy-observe.ts";
import { explicitSteerRequested, installBuddyRelay } from "../src/omp-tabs-buddy-relay.ts";
import { installStateBeacon } from "../src/omp-tabs-host.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});
function dir(prefix = "omp-tabs-proactive-") {
  const d = mkdtempSync(join(tmpdir(), prefix));
  temp.add(d);
  return d;
}
const T = {
  Object: (fields = {}) => ({ kind: "object", fields }),
  String: (o = {}) => ({ kind: "string", ...o }),
  Number: (o = {}) => ({ kind: "number", ...o }),
  Optional: (x) => ({ optional: true, ...x }),
  Union: (list) => ({ kind: "union", list }),
  Literal: (v) => ({ kind: "literal", v }),
};
function fakePi() {
  const tools = new Map(), handlers = new Map();
  const pi = {
    typebox: { Type: T },
    on: (name, fn) => { handlers.set(name, [...(handlers.get(name) ?? []), fn]); return pi; },
    registerTool: (tool) => tools.set(tool.name, tool),
  };
  return {
    pi, tools, handlers,
    fire: (name, ev = {}, ctx) => { let last; for (const fn of handlers.get(name) ?? []) { const r = fn(ev, ctx); if (r !== undefined) last = r; } return last; },
    fireAsync: async (name, ev = {}, ctx) => { let last; for (const fn of handlers.get(name) ?? []) { const r = await fn(ev, ctx); if (r !== undefined) last = r; } return last; },
  };
}
const TAB_A = "aaaaaaaa-1111-4111-8111-111111111111";
const TAB_B = "bbbbbbbb-2222-4222-8222-222222222222";
const TAB_C = "cccccccc-3333-4333-8333-333333333333";
function writeConfig(sessionDir, { proactivity = "balanced", paused = false, onboarded = true } = {}) {
  mkdirSync(join(sessionDir, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(join(sessionDir, ".omp-tabs-buddy", "buddy.json"), JSON.stringify({
    version: 1, enabled: true, sessionId: "buddy-session", name: "Buddy", proactivity, paused, onboarded, createdAt: 1,
  }));
}
function setTab(controlDir, serial, id, state, role = "") {
  writeFileSync(join(controlDir, `${serial}.close.id`), id);
  writeFileSync(join(controlDir, `${serial}.close.state`), JSON.stringify({
    v: 1, seq: 1, state, mode: state === "working" ? "working" : state === "waiting" ? "waiting" : "idle", recent: [],
  }));
  if (role) writeFileSync(join(controlDir, `${serial}.close.role`), role);
}
function setup({ proactivity = "balanced", paused = false, onboarded = true } = {}) {
  const sessionDir = dir(), controlDir = dir(), cwd = dir();
  writeConfig(sessionDir, { proactivity, paused, onboarded });
  return { sessionDir, controlDir, cwd };
}
function project({ proactivity = "balanced", paused = false, onboarded = true, text = "" } = {}) {
  const fx = setup({ proactivity, paused, onboarded });
  const git = { isRepo: true, branch: "feat/buddy", dirty: 0, changes: [], recent: [] as string[] };
  setTab(fx.controlDir, 1, TAB_A, "working", "Worker");
  let clock = 1_000_000;
  const prompts: string[] = [];
  const promptsCtx: any[] = [];
  const monitor = createProactiveMonitor({
    sessionDir: fx.sessionDir, controlDir: fx.controlDir, cwd: fx.cwd, git,
    env: { OMP_TABS_BUDDY: "1" }, now: () => clock,
    wake: (prompt) => { prompts.push(prompt); promptsCtx.push(monitor); return true; },
    ...(text ? { text } : {}),
  });
  return { ...fx, git, monitor, prompts, clock: () => clock, setClock: (v) => { clock = v; }, advance: (ms) => { clock += ms; } };
}
const fakeCtx = (fx, id = "buddy-session") => ({
  mode: "tui", agent: { kind: "main" }, cwd: fx.cwd,
  sessionManager: { getSessionDir: () => fx.sessionDir, getCwd: () => fx.cwd, getSessionId: () => id, getBranch: () => [] },
});

test("state.json is atomic, trims decisionLog to 60, and corrupt/missing files fall back safely", () => {
  const sessionDir = dir();
  expect(proactiveStatePath(sessionDir)).toBe(join(sessionDir, ".omp-tabs-buddy", BUDDY_STATE_FILE));
  const state = emptyProactiveState();
  for (let i = 0; i < 75; i++) appendDecision(state, { trigger: "scan", outcome: "notify", reason: `reason-${i}` }, 1000 + i);
  expect(state.decisionLog).toHaveLength(DECISION_LOG_LIMIT);
  expect(state.decisionLog[0].reason).toBe("reason-15");
  expect(state.decisionLog.at(-1).reason).toBe("reason-74");
  state.lastSeenUserAt = 1234;
  state.lastCatchupAt = 5678;
  state.lastObservationHash = "abc12345";
  expect(saveProactiveState(sessionDir, state)).toBe(true);
  const file = proactiveStatePath(sessionDir);
  expect(existsSync(file)).toBe(true);
  expect(readdirSync(join(sessionDir, ".omp-tabs-buddy")).filter((n) => n.includes(".tmp-"))).toEqual([]);
  const loaded = loadProactiveState(sessionDir);
  expect(loaded).toMatchObject({ v: 1, lastSeenUserAt: 1234, lastCatchupAt: 5678, lastObservationHash: "abc12345" });
  expect(loaded.decisionLog).toHaveLength(60);
  expect(loaded.decisionLog[0].reason).toBe("reason-15");
  expect(loaded.decisionLog.at(-1).reason).toBe("reason-74");

  // Direct over-limit save also trims on disk.
  const raw = JSON.parse(readFileSync(file, "utf8"));
  raw.decisionLog.push({ at: 9999, trigger: "scan", outcome: "silent", reason: "extra" });
  writeFileSync(file, JSON.stringify(raw));
  expect(loadProactiveState(sessionDir).decisionLog).toHaveLength(60);

  for (const bad of ["{not json", "[]", "null", JSON.stringify({ v: 9, cursors: {} })]) {
    const corruptDir = dir();
    mkdirSync(join(corruptDir, ".omp-tabs-buddy"), { recursive: true });
    writeFileSync(proactiveStatePath(corruptDir), bad);
    const fallback = loadProactiveState(corruptDir);
    expect(fallback).toEqual(emptyProactiveState());
  }
  expect(loadProactiveState(dir()).v).toBe(1);
  expect(normalizeProactiveState({ v: 1, cursors: { bad: 1, ok: { status: "active", subStates: { s1: "waiting" }, updatedAt: 5 } } }).cursors.ok).toEqual({ status: "active", subStates: { s1: "waiting" }, updatedAt: 5 });
  expect(readProactiveConfig(dir()).proactivity).toBe("balanced");
});

test("paused and quiet modes never wake; balanced wakes on failed/waiting but suppresses a single stray completion", () => {
  const paused = project({ paused: true });
  paused.monitor.scan(1_000_000);
  setTab(paused.controlDir, 1, TAB_A, "error", "Worker");
  const pausedRes = paused.monitor.scan(1_000_100);
  expect(pausedRes.outcome).toBe("skipped-paused");
  expect(paused.prompts).toHaveLength(0);
  expect(paused.monitor.state.pendingSignals).toHaveLength(0);
  expect(paused.monitor.state.cursors[TAB_A].status).toBe("failed");
  expect(paused.monitor.state.decisionLog.at(-1).outcome).toBe("skipped-paused");
  paused.monitor.scan(1_000_200);
  expect(paused.monitor.state.decisionLog.filter((d) => d.outcome === "skipped-paused")).toHaveLength(1);

  const quiet = project({ proactivity: "quiet" });
  quiet.monitor.scan(1_000_000);
  setTab(quiet.controlDir, 1, TAB_A, "error", "Worker");
  const quietRes = quiet.monitor.scan(1_000_100);
  expect(quietRes.outcome).toBe("skipped-quiet");
  expect(quiet.prompts).toHaveLength(0);
  expect(quiet.monitor.state.decisionLog.at(-1).outcome).toBe("skipped-quiet");
  const quietCatchup = quiet.monitor.catchup(1_000_500);
  expect(quietCatchup.woke).toBe(false);
  expect(["skipped-quiet", "skipped-no-change"]).toContain(quietCatchup.outcome);

  const balanced = project({ proactivity: "balanced" });
  balanced.monitor.scan(1_000_000);
  setTab(balanced.controlDir, 1, TAB_A, "error", "Worker");
  const pending = balanced.monitor.scan(1_000_100);
  expect(pending.outcome).toBe("pending");
  expect(balanced.prompts).toHaveLength(0);
  balanced.advance(DEFAULT_DEBOUNCE_MS);
  const woke = balanced.monitor.scan(1_000_100 + DEFAULT_DEBOUNCE_MS);
  expect(woke.outcome).toBe("notify");
  expect(woke.woke).toBe(true);
  expect(balanced.prompts).toHaveLength(1);
  expect(balanced.prompts[0]).toContain(PROACTIVE_WAKE_MARKER);
  expect(balanced.prompts[0]).toContain("failed");
  expect(balanced.prompts[0]).toContain("Worker");
  expect(balanced.prompts[0]).toContain("buddy_stay_silent");
  // The model decides first: no notify decision or attention exists until it actually replies.
  expect(balanced.monitor.state.decisionLog.filter((d) => d.outcome === "notify")).toHaveLength(0);
  expect(balanced.monitor.state.attention).toHaveLength(0);
  expect(balanced.monitor.confirmNotify()).toMatchObject({ outcome: "notify", trigger: "failed" });
  expect(balanced.monitor.state.decisionLog.at(-1)).toMatchObject({ outcome: "notify", trigger: "failed" });
  expect(balanced.monitor.state.attention.at(-1)).toMatchObject({ kind: "action", status: "unread", source: "proactive" });

  const single = project({ proactivity: "balanced" });
  single.monitor.scan(1_000_000);
  setTab(single.controlDir, 1, TAB_A, "done", "Worker");
  single.monitor.scan(1_000_100);
  single.advance(DEFAULT_DEBOUNCE_MS);
  const silent = single.monitor.scan(1_000_100 + DEFAULT_DEBOUNCE_MS);
  expect(silent.woke).toBe(false);
  expect(single.prompts).toHaveLength(0);
  expect(single.monitor.state.decisionLog.at(-1)).toMatchObject({ outcome: "silent" });
  expect(single.monitor.state.decisionLog.at(-1).reason).toContain("single completion");

  const batch = project({ proactivity: "balanced" });
  writeConfig(batch.sessionDir, { proactivity: "balanced", onboarded: true });
  setTab(batch.controlDir, 2, TAB_B, "working", "Second");
  batch.monitor.scan(1_000_000);
  setTab(batch.controlDir, 1, TAB_A, "done", "Worker");
  setTab(batch.controlDir, 2, TAB_B, "done", "Second");
  batch.monitor.scan(1_000_100);
  batch.advance(DEFAULT_DEBOUNCE_MS);
  const batchWake = batch.monitor.scan(1_000_100 + DEFAULT_DEBOUNCE_MS);
  expect(batchWake.woke).toBe(true);
  expect(batch.prompts).toHaveLength(1);
  expect(batch.prompts[0]).toContain("Signals (2)");
  batch.monitor.confirmNotify();
  expect(batch.monitor.state.decisionLog.at(-1)).toMatchObject({ outcome: "notify", trigger: "batch" });
});

test("active mode checks revisitWhen for open/later on long intervals with new changes; balanced does not", () => {
  const seedMemory = (sessionDir) => appendMemoryEntry(sessionDir, "later", {
    title: "Revisit caching idea",
    text: "Caching layer deferred until commit activity resumes.",
    source: "s1#1", reason: "wait for traffic", revisitWhen: "when commit appears", confirmation: "agent",
  });
  const active = project({ proactivity: "active" });
  seedMemory(active.sessionDir);
  const activeMonitor = createProactiveMonitor({
    sessionDir: active.sessionDir, controlDir: active.controlDir, cwd: active.cwd, git: active.git,
    env: { OMP_TABS_BUDDY: "1" }, now: active.clock, wake: (p) => { active.prompts.push(p); return true; },
    revisitIntervalMs: 60_000,
  });
  activeMonitor.scan(1_000_000);
  active.setClock(1_060_001);
  active.git.recent = ["abc1234 add new commit"];
  const revisitWake = activeMonitor.scan(1_060_001);
  expect(revisitWake.woke).toBe(true);
  expect(active.prompts).toHaveLength(1);
  expect(active.prompts[0]).toContain("Revisit");
  expect(active.prompts[0]).toContain("Revisit caching idea");
  activeMonitor.confirmNotify();
  expect(activeMonitor.state.decisionLog.at(-1)).toMatchObject({ outcome: "notify", trigger: "revisit" });
  expect(evaluateRevisits(active.sessionDir, { tabs: [], git: active.git }, 1_060_001, {})).toHaveLength(1);

  const balanced = project({ proactivity: "balanced" });
  seedMemory(balanced.sessionDir);
  const balancedMonitor = createProactiveMonitor({
    sessionDir: balanced.sessionDir, controlDir: balanced.controlDir, cwd: balanced.cwd, git: balanced.git,
    env: { OMP_TABS_BUDDY: "1" }, now: balanced.clock, wake: (p) => { balanced.prompts.push(p); return true; },
    revisitIntervalMs: 60_000,
  });
  balancedMonitor.scan(1_000_000);
  balanced.setClock(1_060_001);
  balanced.git.recent = ["abc1234 add new commit"];
  const noRevisit = balancedMonitor.scan(1_060_001);
  expect(noRevisit.woke).toBe(false);
  expect(balanced.prompts).toHaveLength(0);
});

test("debounce coalesces concurrent events into one wake and waiting uses the shorter window", () => {
  const fx = project({ proactivity: "balanced" });
  setTab(fx.controlDir, 2, TAB_B, "working", "Second");
  setTab(fx.controlDir, 3, TAB_C, "working", "Third");
  fx.monitor.scan(1_000_000);
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  setTab(fx.controlDir, 2, TAB_B, "error", "Second");
  setTab(fx.controlDir, 3, TAB_C, "waiting", "Approver");
  const pending = fx.monitor.scan(1_000_100);
  expect(pending.outcome).toBe("pending");
  expect(fx.monitor.state.pendingSignals).toHaveLength(3);
  expect(fx.prompts).toHaveLength(0);
  fx.setClock(1_000_100 + WAITING_DEBOUNCE_MS);
  const wake = fx.monitor.scan(1_000_100 + WAITING_DEBOUNCE_MS);
  expect(wake.outcome).toBe("notify");
  expect(wake.woke).toBe(true);
  expect(fx.prompts).toHaveLength(1);
  expect(fx.prompts[0]).toContain("coalesced after debounce");
  expect(fx.prompts[0]).toContain("Signals (3)");
  expect(fx.prompts[0]).toContain("Approver");
  expect(fx.prompts[0]).toContain("Worker");
  expect(fx.prompts[0]).toContain("Second");
  expect(fx.monitor.state.pendingSignals).toHaveLength(0);
  fx.monitor.confirmNotify();
  expect(fx.monitor.state.decisionLog.at(-1)).toMatchObject({ outcome: "notify", trigger: "waiting" });
  fx.advance(DEFAULT_DEBOUNCE_MS * 2);
  fx.monitor.scan(fx.clock());
  expect(fx.prompts).toHaveLength(1);
});

test("pre-send recheck cancels stale signals with zero wake and records cancelled-stale", () => {
  const fx = project({ proactivity: "balanced" });
  fx.monitor.scan(1_000_000);
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  fx.monitor.scan(1_000_100);
  expect(fx.monitor.state.pendingSignals).toHaveLength(1);
  setTab(fx.controlDir, 1, TAB_A, "working", "Worker");
  fx.setClock(1_000_100 + DEFAULT_DEBOUNCE_MS);
  const stale = fx.monitor.scan(fx.clock());
  expect(stale.outcome).toBe("cancelled-stale");
  expect(stale.woke).toBe(false);
  expect(fx.prompts).toHaveLength(0);
  expect(fx.monitor.state.pendingSignals).toHaveLength(0);
  const entry = fx.monitor.state.decisionLog.at(-1);
  expect(entry.outcome).toBe("cancelled-stale");
  expect(entry.reason).toContain("tab Worker recovered before notification");
  expect(entry.reason).toContain("now working");

  // A failure that recovers to completed is also stale; waiting handled by user is stale too.
  const fx2 = project({ proactivity: "balanced" });
  setTab(fx2.controlDir, 2, TAB_B, "working", "Second");
  fx2.monitor.scan(1_000_000);
  setTab(fx2.controlDir, 1, TAB_A, "error", "Worker");
  setTab(fx2.controlDir, 2, TAB_B, "waiting", "Approver");
  fx2.monitor.scan(1_000_100);
  setTab(fx2.controlDir, 1, TAB_A, "done", "Worker");
  setTab(fx2.controlDir, 2, TAB_B, "working", "Approver");
  fx2.setClock(1_000_100 + DEFAULT_DEBOUNCE_MS);
  const stale2 = fx2.monitor.scan(fx2.clock());
  expect(stale2.outcome).toBe("cancelled-stale");
  expect(fx2.prompts).toHaveLength(0);
  const staleEntries = fx2.monitor.state.decisionLog.filter((d) => d.outcome === "cancelled-stale");
  expect(staleEntries).toHaveLength(2);
  expect(staleEntries.some((d) => d.reason.includes("now completed"))).toBe(true);
  expect(staleEntries.some((d) => d.reason.includes("Approver") && d.reason.includes("now working"))).toBe(true);
  expect(isSignalStale({ kind: "failed", target: TAB_A }, [{ id: TAB_A, status: "completed", subs: [] }])).toBe(true);
  expect(isSignalStale({ kind: "failed", target: TAB_A }, [{ id: TAB_A, status: "failed", subs: [] }])).toBe(false);
});

test("cooldown suppresses rapid repeat wakes and retries after it expires", () => {
  const fx = project({ proactivity: "balanced" });
  fx.monitor.scan(1_000_000);
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  fx.monitor.scan(1_000_100);
  fx.setClock(1_000_100 + DEFAULT_DEBOUNCE_MS);
  const first = fx.monitor.scan(fx.clock());
  expect(first.woke).toBe(true);
  expect(fx.prompts).toHaveLength(1);
  fx.monitor.confirmNotify();
  const firstAt = fx.clock();
  setTab(fx.controlDir, 1, TAB_A, "working", "Worker");
  fx.monitor.scan(firstAt + 100);
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  fx.monitor.scan(firstAt + 200);
  fx.setClock(firstAt + 200 + DEFAULT_DEBOUNCE_MS);
  const cooled = fx.monitor.scan(fx.clock());
  expect(cooled.outcome).toBe("skipped-cooldown");
  expect(cooled.woke).toBe(false);
  expect(fx.prompts).toHaveLength(1);
  expect(fx.monitor.state.pendingSignals).toHaveLength(1);
  expect(fx.monitor.state.decisionLog.filter((d) => d.outcome === "skipped-cooldown")).toHaveLength(1);
  fx.monitor.scan(fx.clock() + 500);
  expect(fx.monitor.state.decisionLog.filter((d) => d.outcome === "skipped-cooldown")).toHaveLength(1);
  fx.setClock(firstAt + 90_001);
  const later = fx.monitor.scan(fx.clock());
  expect(later.woke).toBe(true);
  expect(fx.prompts).toHaveLength(2);
});

test("buddy_stay_silent records silent and suppresses done/message beacon alerts; buddy_decisions explains choices", async () => {
  const fx = setup();
  const seeded = emptyProactiveState();
  seeded.attention.push({ id: "att-old", kind: "action", status: "unread", summary: "Old attention item", source: "proactive", updatedAt: 1 });
  seeded.decisionLog.push({ at: 1, trigger: "scan", outcome: "notify", reason: "old reason" });
  saveProactiveState(fx.sessionDir, seeded);
  const git = { isRepo: true, branch: "feat/buddy", dirty: 0, changes: [], recent: [] };
  const { pi, tools, handlers, fire } = fakePi();
  const gate = { suppressCompletion: false };
  expect(installBuddyProactive(pi, {
    env: { OMP_TABS_BUDDY: "1" }, sessionDir: fx.sessionDir, controlDir: fx.controlDir, cwd: fx.cwd,
    git, now: () => 5000, gate, scanIntervalMs: 600000, wake: () => true,
  })).toBe(true);
  expect([...tools.keys()].sort()).toEqual(["buddy_decisions", "buddy_stay_silent"]);
  const ctx = fakeCtx(fx);
  const decisionsTool = tools.get("buddy_decisions"), stayTool = tools.get("buddy_stay_silent");
  const before = await decisionsTool.execute("id", { limit: 5 }, undefined, undefined, ctx);
  expect(before.content[0].text).toContain("old reason");
  expect(before.content[0].text).toContain("Old attention item");
  expect(before.details.decisionLog.at(-1).reason).toBe("old reason");
  expect(before.details.attention).toHaveLength(1);

  // Real user messages update lastSeenUserAt; wake prompts and injected rows do not.
  let clock = 10_000;
  const hooks = fakePi();
  installBuddyProactive(hooks.pi, {
    env: { OMP_TABS_BUDDY: "1" }, sessionDir: fx.sessionDir, controlDir: fx.controlDir, cwd: fx.cwd,
    git, now: () => clock, gate, wake: () => true,
  });
  hooks.fire("message_start", { message: { role: "user", content: "你好 Buddy" } }, ctx);
  expect(loadProactiveState(fx.sessionDir).lastSeenUserAt).toBe(10_000);
  clock = 20_000;
  hooks.fire("message_start", { message: { role: "user", content: `${PROACTIVE_WAKE_MARKER}\nInternal check` } }, ctx);
  hooks.fire("message_end", { message: { role: "user", parentIrc: { body: "peer" }, content: "hello" } }, ctx);
  expect(loadProactiveState(fx.sessionDir).lastSeenUserAt).toBe(10_000);
  clock = 30_000;
  hooks.fire("before_agent_start", { prompt: "继续看看" }, ctx);
  expect(loadProactiveState(fx.sessionDir).lastSeenUserAt).toBe(30_000);

  const silent = await stayTool.execute("id", { reason: "Nothing urgent", category: "low-value" }, undefined, undefined, ctx);
  expect(silent.content).toEqual([{ type: "text", text: "Silent recorded." }]);
  expect(silent.details.outcome).toBe("silent");
  expect(silent.details.reason).toContain("Nothing urgent");
  expect(stayTool.renderCall({}, {}).render(80)).toEqual([]);
  expect(stayTool.renderResult(silent, {}).render(80)).toEqual([]);
  expect(gate.suppressCompletion).toBe(true);
  const saved = loadProactiveState(fx.sessionDir);
  expect(saved.decisionLog.at(-1)).toMatchObject({ outcome: "silent" });
  expect(saved.attention.every((a) => a.status === "handled")).toBe(true);
  const after = await decisionsTool.execute("id", {}, undefined, undefined, ctx);
  expect(after.content[0].text).toContain("Nothing urgent");
  expect(after.content[0].text).toContain("Unhandled attention (0)");
  expect(after.details.attention).toHaveLength(0);

  // State beacon suppresses done/message alerts while the gate is set for this proactive turn.
  const beacon = fakePi();
  const emitted: any[] = [];
  const stateBeacon = installStateBeacon(beacon.pi, (doc) => emitted.push(JSON.parse(doc)), {
    runtime: () => "idle",
    shouldMarkDone: () => !gate.suppressCompletion,
    shouldMarkMessage: () => !gate.suppressCompletion,
    onTurnSettled: () => { gate.suppressCompletion = false; },
  });
  beacon.fire("session_start", {}, ctx);
  beacon.fire("agent_start", {}, ctx);
  gate.suppressCompletion = true;
  stateBeacon.message();
  expect(emitted.some((d) => d.state === "message")).toBe(false);
  beacon.fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] }, ctx);
  expect(emitted.some((d) => d.state === "done")).toBe(false);
  expect(emitted.at(-1)).toMatchObject({ state: "idle", mode: "idle" });
  expect(gate.suppressCompletion).toBe(false);
  beacon.fire("agent_start", {}, ctx);
  stateBeacon.message();
  expect(emitted.at(-1)).toMatchObject({ state: "message" });
  beacon.fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] }, ctx);
  expect(emitted.some((d) => d.state === "done")).toBe(true);
  beacon.fire("session_shutdown", {}, ctx);
  expect(handlers.has("session_start")).toBe(true);
  // Proactive no longer clears the gate from its own agent_end handler.
  gate.suppressCompletion = true;
  fire("agent_end", {}, ctx);
  await Promise.resolve();
  expect(gate.suppressCompletion).toBe(true);
  gate.suppressCompletion = false;
});

test("stay_silent clears a pending wake without recording notify or attention, and silence still anchors cooldown", () => {
  const fx = project({ proactivity: "balanced" });
  fx.monitor.scan(1_000_000);
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  fx.monitor.scan(1_000_100);
  const firstAt = 1_000_100 + DEFAULT_DEBOUNCE_MS;
  fx.setClock(firstAt);
  const woke = fx.monitor.scan(firstAt);
  expect(woke.outcome).toBe("notify");
  expect(fx.monitor.state.decisionLog.filter((d) => d.outcome === "notify")).toHaveLength(0);
  expect(fx.monitor.state.attention).toHaveLength(0);
  const silent = fx.monitor.staySilent("not worth pinging", "low-value");
  expect(silent).toMatchObject({ outcome: "silent", trigger: "failed" });
  expect(fx.monitor.state.attention).toHaveLength(0);
  expect(fx.monitor.confirmNotify()).toBeNull();
  expect(fx.monitor.state.decisionLog.filter((d) => d.outcome === "notify")).toHaveLength(0);

  // A silent wake still consumes cooldown so repeated signals do not wake every scan.
  setTab(fx.controlDir, 1, TAB_A, "working", "Worker");
  fx.monitor.scan(firstAt + 100);
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  fx.monitor.scan(firstAt + 200);
  fx.setClock(firstAt + 200 + DEFAULT_DEBOUNCE_MS);
  const cooled = fx.monitor.scan(fx.clock());
  expect(cooled.outcome).toBe("skipped-cooldown");
  expect(fx.prompts).toHaveLength(1);
});

test("defaultWake sends only invisible sendMessage, settles notify/attention on a visible reply, and async agent_end cannot race suppression", async () => {
  const crashed = () => {
    const state = emptyProactiveState();
    state.pendingSignals.push({ id: "sig-1", kind: "failed", target: TAB_A, summary: "tab Worker failed", createdAt: 1, readyAt: 1 });
    return state;
  };
  const makeCatchupHost = (sessionDir, controlDir, cwd, git, seed) => {
    saveProactiveState(sessionDir, seed);
    const fake = fakePi();
    const sentMessages: any[] = [], sentUsers: any[] = [];
    (fake.pi as any).sendMessage = (message, options) => sentMessages.push([message, options]);
    (fake.pi as any).sendUserMessage = (prompt, options) => sentUsers.push([prompt, options]);
    installBuddyProactive(fake.pi, {
      env: { OMP_TABS_BUDDY: "1" }, sessionDir, controlDir, cwd, git, now: () => 1000, scanIntervalMs: 600000,
    });
    return { fake, sentMessages, sentUsers };
  };
  const fx = setup();
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  const git = { isRepo: true, branch: "feat/buddy", dirty: 0, changes: [], recent: [] };
  const host = makeCatchupHost(fx.sessionDir, fx.controlDir, fx.cwd, git, crashed());
  host.fake.fire("session_start", {}, fakeCtx(fx));
  expect(host.sentMessages).toHaveLength(1);
  expect(host.sentUsers).toHaveLength(0);
  const [message, options] = host.sentMessages[0];
  expect(message).toMatchObject({ customType: "omp-tabs-buddy-proactive", display: false, attribution: "system", details: { internal: true } });
  expect(message.content).toContain(PROACTIVE_WAKE_MARKER);
  expect(options).toEqual({ deliverAs: "aside", triggerTurn: true });
  // Woken, not yet notified: no decision or attention until the model actually replies.
  let saved = loadProactiveState(fx.sessionDir);
  expect(saved.decisionLog.filter((d) => d.outcome === "notify")).toHaveLength(0);
  expect(saved.attention).toHaveLength(0);
  host.fake.fire("message_end", { message: { role: "assistant", content: [{ type: "text", text: "Worker failed; want me to look?" }] } }, fakeCtx(fx));
  saved = loadProactiveState(fx.sessionDir);
  expect(saved.decisionLog.at(-1)).toMatchObject({ outcome: "notify", trigger: "catchup" });
  expect(saved.attention.at(-1)).toMatchObject({ kind: "action", status: "unread", source: "catchup" });
  host.fake.fire("session_shutdown", {}, fakeCtx(fx));

  // No visible sendUserMessage fallback: without sendMessage the wake is skipped and pending events stay queued.
  const fx2 = setup();
  setTab(fx2.controlDir, 1, TAB_A, "error", "Worker");
  const fallback = fakePi();
  const userPrompts: any[] = [];
  (fallback.pi as any).sendUserMessage = (prompt, options) => userPrompts.push([prompt, options]);
  saveProactiveState(fx2.sessionDir, crashed());
  installBuddyProactive(fallback.pi, { env: { OMP_TABS_BUDDY: "1" }, sessionDir: fx2.sessionDir, controlDir: fx2.controlDir, cwd: fx2.cwd, git, now: () => 1000, scanIntervalMs: 600000 });
  fallback.fire("session_start", {}, fakeCtx(fx2));
  expect(userPrompts).toHaveLength(0);
  expect(loadProactiveState(fx2.sessionDir).pendingSignals).toHaveLength(1);
  expect(loadProactiveState(fx2.sessionDir).decisionLog.filter((d) => d.outcome === "notify")).toHaveLength(0);
  fallback.fire("session_shutdown", {}, fakeCtx(fx2));

  // Async await-each-listener chain: gate stays pinned until beacon consumes allowAlert and calls onTurnSettled.
  const fx3 = setup();
  const gate = { suppressCompletion: false };
  const combined = fakePi();
  const emitted: any[] = [];
  installBuddyProactive(combined.pi, {
    env: { OMP_TABS_BUDDY: "1" }, sessionDir: fx3.sessionDir, controlDir: fx3.controlDir, cwd: fx3.cwd,
    git, now: () => 5000, gate, scanIntervalMs: 600000, wake: () => true,
  });
  installStateBeacon(combined.pi, (doc) => emitted.push(JSON.parse(doc)), {
    runtime: () => "idle",
    shouldMarkDone: () => !gate.suppressCompletion,
    shouldMarkMessage: () => !gate.suppressCompletion,
    onTurnSettled: () => { gate.suppressCompletion = false; },
  });
  const ctx3 = fakeCtx(fx3);
  await combined.fireAsync("agent_start", {}, ctx3);
  const silent = await combined.tools.get("buddy_stay_silent").execute("id", { reason: "quiet" }, undefined, undefined, ctx3);
  expect(silent.details.outcome).toBe("silent");
  expect(gate.suppressCompletion).toBe(true);
  await combined.fireAsync("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] }, ctx3);
  expect(emitted.some((d) => d.state === "done")).toBe(false);
  expect(gate.suppressCompletion).toBe(false);
  await combined.fireAsync("agent_start", {}, ctx3);
  await combined.fireAsync("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }] }, ctx3);
  expect(emitted.some((d) => d.state === "done")).toBe(true);
});

test("buddy_stay_silent ends its own run via terminal-tool-result abort, keeps decision log, and never kills sibling or queued user turns", async () => {
  const TERMINAL_REASON = Symbol.for("pi-agent-core.terminal-tool-result");
  const setupRunHost = (options = {}) => {
    const fx = setup();
    const gate = { suppressCompletion: false };
    const h = fakePi();
    const abortReasons = [];
    const lookups = [];
    const runAgent = { state: { isStreaming: options.isStreaming ?? true }, abort: (reason) => { abortReasons.push(reason); } };
    const ref = { id: "Main", kind: "main", session: { agent: runAgent } };
    const registry = {
      get: (id) => { lookups.push(id); if (options.throwOnGet) throw new Error("registry unavailable"); return ref; },
    };
    if (!options.noPiPi) Object.defineProperty(h.pi, "pi", { value: { AgentRegistry: { global: () => registry } }, configurable: true });
    installBuddyProactive(h.pi, {
      env: { OMP_TABS_BUDDY: "1" }, sessionDir: fx.sessionDir, controlDir: fx.controlDir, cwd: fx.cwd,
      now: () => 5000, gate, scanIntervalMs: 600000, wake: () => true,
    });
    const runCtx = (overrides = {}) => ({
      ...fakeCtx(fx),
      agent: { kind: options.agentKind ?? "main", id: options.agentId ?? "Main" },
      toolContext: { toolCall: { id: "c1", name: "buddy_stay_silent", toolCalls: options.batch ?? [{ id: "c1", name: "buddy_stay_silent" }] } },
      ...overrides,
    });
    return { fx, gate, h, runAgent, abortReasons, lookups, runCtx, stay: h.tools.get("buddy_stay_silent") };
  };

  // 1) Sole silent tool call in main streaming run aborts with official terminal reason and preserves exact decision reason.
  const solo = setupRunHost();
  const ctx = solo.runCtx();
  const silent = await solo.stay.execute("c1", { reason: "routine completion noise", category: "low-value" }, undefined, undefined, ctx);
  expect(solo.abortReasons).toEqual([TERMINAL_REASON]);
  expect(solo.lookups).toEqual(["Main"]);
  expect(silent.content).toEqual([{ type: "text", text: "Silent recorded; turn ended." }]);
  expect(silent.details.outcome).toBe("silent");
  expect(solo.stay.renderCall({}, {}).render(80)).toEqual([]);
  expect(solo.stay.renderResult(silent, {}).render(80)).toEqual([]);
  expect(solo.gate.suppressCompletion).toBe(true);

  // After loop exits cleanly, agent_end maintenance/settle hooks must not overwrite the silent reason.
  await solo.h.fireAsync("agent_end", { messages: [{ role: "assistant", stopReason: "stop", content: [] }] }, ctx);
  let saved = loadProactiveState(solo.fx.sessionDir);
  const silentEntries = saved.decisionLog.filter((d) => d.outcome === "silent");
  expect(silentEntries).toHaveLength(1);
  expect(silentEntries[0].reason).toBe("routine completion noise [low-value]");
  expect(saved.decisionLog.some((d) => d.reason === "no visible reply" || d.outcome === "notify")).toBe(false);

  // 2) Next real user input, subsequent real turn settle and normal buddy_decisions tool all work untouched.
  solo.h.fire("message_start", { message: { role: "user", content: "请直接回复收到两个字" } }, ctx);
  expect(loadProactiveState(solo.fx.sessionDir).lastSeenUserAt).toBe(5000);
  expect(solo.gate.suppressCompletion).toBe(true);
  await solo.h.fireAsync("agent_start", {}, ctx);
  expect(solo.gate.suppressCompletion).toBe(false);
  const decisions = await solo.h.tools.get("buddy_decisions").execute("c2", {}, undefined, undefined, ctx);
  expect(decisions.details.decisionLog.some((d) => d.reason === "routine completion noise [low-value]")).toBe(true);
  expect(solo.abortReasons).toHaveLength(1);

  // 3) Mixed batch: sibling normal tools run in the same turn -> do not abort the shared batch, still record silent.
  const mixed = setupRunHost({ batch: [{ id: "c1", name: "buddy_stay_silent" }, { id: "c2", name: "project_overview" }] });
  const mixedSilent = await mixed.stay.execute("c1", { reason: "also quiet" }, undefined, undefined, mixed.runCtx());
  expect(mixed.abortReasons).toHaveLength(0);
  expect(mixedSilent.content).toEqual([{ type: "text", text: "Silent recorded." }]);
  expect(mixedSilent.details.outcome).toBe("silent");
  expect(mixedSilent.details.reason).toContain("also quiet");

  // 4) Safe fallbacks: subagent runs, non-streaming agents, missing host SDK or throwing registry never throw or abort wrongly.
  const sub = setupRunHost({ agentKind: "sub", agentId: "sub-1" });
  const subSilent = await sub.stay.execute("c1", { reason: "sub quiet" }, undefined, undefined, sub.runCtx());
  expect(sub.abortReasons).toHaveLength(0);
  expect(sub.lookups).toHaveLength(0);
  expect(subSilent.details.outcome).toBe("silent");

  const idle = setupRunHost({ isStreaming: false });
  await idle.stay.execute("c1", { reason: "idle" }, undefined, undefined, idle.runCtx());
  expect(idle.abortReasons).toHaveLength(0);

  const legacyHost = setupRunHost({ noPiPi: true });
  const legacySilent = await legacyHost.stay.execute("c1", { reason: "legacy" }, undefined, undefined, legacyHost.runCtx());
  expect(legacyHost.abortReasons).toHaveLength(0);
  expect(legacySilent.details.outcome).toBe("silent");

  const brokenRegistry = setupRunHost({ throwOnGet: true });
  const brokenSilent = await brokenRegistry.stay.execute("c1", { reason: "broken registry" }, undefined, undefined, brokenRegistry.runCtx());
  expect(brokenRegistry.abortReasons).toHaveLength(0);
  expect(brokenSilent.details.outcome).toBe("silent");
  saved = loadProactiveState(brokenRegistry.fx.sessionDir);
  expect(saved.decisionLog.at(-1).reason).toContain("broken registry");
});

test("restart catch-up skips unchanged state with zero wake, wakes on changes or residual pending signals", () => {
  // Unchanged: seed the matching observation hash and no pending signals.
  const unchanged = setup();
  setTab(unchanged.controlDir, 1, TAB_A, "working", "Worker");
  const git = { isRepo: true, branch: "feat/buddy", dirty: 0, changes: [], recent: [] };
  const tabs = collectTabs(unchanged.controlDir, { sessionDir: unchanged.sessionDir });
  const hash = observationHash({ tabs, git }, { sessionDir: unchanged.sessionDir, excludeSessionId: "buddy-session" });
  const seeded = emptyProactiveState();
  seeded.lastObservationHash = hash;
  seeded.lastCatchupAt = 100;
  saveProactiveState(unchanged.sessionDir, seeded);
  const unchangedPrompts: string[] = [];
  const unchangedMonitor = createProactiveMonitor({
    sessionDir: unchanged.sessionDir, controlDir: unchanged.controlDir, cwd: unchanged.cwd, git,
    env: { OMP_TABS_BUDDY: "1" }, now: () => 500_000, wake: (p) => { unchangedPrompts.push(p); return true; },
  });
  const skip = unchangedMonitor.catchup(500_000);
  expect(skip.outcome).toBe("skipped-no-change");
  expect(skip.woke).toBe(false);
  expect(unchangedPrompts).toHaveLength(0);
  expect(unchangedMonitor.state.lastCatchupAt).toBe(100);
  // Routine no-op catch-up stays out of the decision log.
  expect(unchangedMonitor.state.decisionLog).toHaveLength(0);

  // A changed observation hash alone never wakes the model on open; the checkpoint just advances.
  const changed = project({ proactivity: "balanced" });
  const changedSeeded = emptyProactiveState();
  changedSeeded.lastObservationHash = "stalehash";
  saveProactiveState(changed.sessionDir, changedSeeded);
  setTab(changed.controlDir, 1, TAB_A, "done", "Worker");
  const changedMonitor = createProactiveMonitor({
    sessionDir: changed.sessionDir, controlDir: changed.controlDir, cwd: changed.cwd, git: changed.git,
    env: { OMP_TABS_BUDDY: "1" }, now: changed.clock, wake: (p) => { changed.prompts.push(p); return true; },
  });
  const opened = changedMonitor.catchup(1_000_000);
  expect(opened.outcome).toBe("skipped-no-change");
  expect(opened.woke).toBe(false);
  expect(changed.prompts).toHaveLength(0);
  expect(changedMonitor.state.lastCatchupAt).toBe(0);
  expect(changedMonitor.state.lastObservationHash).not.toBe("stalehash");
  expect(changedMonitor.state.decisionLog).toHaveLength(0);
  expect(changedMonitor.state.attention).toHaveLength(0);

  // Crash residual: valid pendingSignals wake catch-up even when the hash is unchanged.
  const crash = project({ proactivity: "balanced" });
  setTab(crash.controlDir, 1, TAB_A, "error", "Worker");
  const crashTabs = collectTabs(crash.controlDir, { sessionDir: crash.sessionDir });
  const crashHash = observationHash({ tabs: crashTabs, git: crash.git }, { sessionDir: crash.sessionDir, excludeSessionId: "buddy-session" });
  const crashed = emptyProactiveState();
  crashed.lastObservationHash = crashHash;
  crashed.pendingSignals.push({ id: "sig-1", kind: "failed", target: TAB_A, summary: "tab Worker failed", createdAt: 10, readyAt: 20 });
  saveProactiveState(crash.sessionDir, crashed);
  const crashPrompts: string[] = [];
  const crashMonitor = createProactiveMonitor({
    sessionDir: crash.sessionDir, controlDir: crash.controlDir, cwd: crash.cwd, git: crash.git,
    env: { OMP_TABS_BUDDY: "1" }, now: () => 900_000, wake: (p) => { crashPrompts.push(p); return true; },
  });
  const recovered = crashMonitor.catchup(900_000);
  expect(recovered.outcome).toBe("notify");
  expect(recovered.woke).toBe(true);
  expect(crashPrompts).toHaveLength(1);
  expect(crashPrompts[0]).toContain("Unhandled events left from before closing/crash");
  expect(crashPrompts[0]).toContain("tab Worker failed");
  expect(crashMonitor.state.pendingSignals).toHaveLength(0);
  expect(crashMonitor.state.lastCatchupAt).toBe(900_000);
  expect(crashMonitor.state.decisionLog.filter((d) => d.outcome === "notify")).toHaveLength(0);
  expect(crashMonitor.confirmNotify()).toBeTruthy();
  expect(crashMonitor.state.decisionLog.at(-1)).toMatchObject({ outcome: "notify", trigger: "catchup" });
  expect(crashMonitor.state.decisionLog.at(-1).reason).toContain("tab Worker failed");
  expect(crashMonitor.state.attention.at(-1)).toMatchObject({ kind: "action", status: "unread", source: "catchup" });

  // Catch-up respects quiet/paused and onboarded gating.
  const quiet = setup({ proactivity: "quiet" });
  setTab(quiet.controlDir, 1, TAB_A, "working");
  const qs = emptyProactiveState(); qs.lastObservationHash = "old"; saveProactiveState(quiet.sessionDir, qs);
  const qm = createProactiveMonitor({ sessionDir: quiet.sessionDir, controlDir: quiet.controlDir, cwd: quiet.cwd, git, env: { OMP_TABS_BUDDY: "1" }, now: () => 42, wake: () => { throw Error("must not wake"); } });
  expect(qm.catchup(42).outcome).toBe("skipped-quiet");
  expect(qm.state.decisionLog.at(-1).outcome).toBe("skipped-quiet");
});

test("proactive wake prompts are marked internal and never authorize relay steer", async () => {
  const fx = project({ proactivity: "balanced" });
  fx.monitor.scan(1_000_000);
  setTab(fx.controlDir, 1, TAB_A, "error", "Worker");
  fx.monitor.scan(1_000_100);
  fx.setClock(1_000_100 + DEFAULT_DEBOUNCE_MS);
  fx.monitor.scan(fx.clock());
  expect(fx.prompts).toHaveLength(1);
  const wakePrompt = fx.prompts[0];
  expect(wakePrompt.toLowerCase()).toContain("steer");
  expect(isProactiveWakeText(wakePrompt)).toBe(true);
  expect(explicitSteerRequested(wakePrompt)).toBe(false);

  const target = { pid: 2001, path: "agent://2001", kind: "peer", name: "Other", title: "", sessionId: "", subId: "", status: "running", cwd: "" };
  const calls: any[] = [];
  const relay = fakePi();
  installBuddyRelay(relay.pi, {
    env: { OMP_TABS_BUDDY: "1" }, targets: [target], selfPid: 1, sessionDir: fx.sessionDir,
    send: async (p, c) => { calls.push([p, c]); return "Delivered."; },
  });
  const tool = relay.tools.get("message_session");
  const ctx = (branch) => ({ sessionManager: { getSessionDir: () => fx.sessionDir, getBranch: () => branch } });
  const olderExplicit = { type: "message", message: { role: "user", content: "请立刻提醒 Other 检查构建" } };
  const wakeRow = { type: "message", message: { role: "user", content: wakePrompt } };
  relay.fire("before_agent_start", { prompt: wakePrompt }, ctx([olderExplicit, wakeRow]));
  const blocked = await tool.execute("id", { target: "Other", message: "steer now", mode: "steer" }, undefined, undefined, ctx([olderExplicit, wakeRow]));
  expect(blocked.details.ok).toBe(false);
  expect(blocked.details.reason).toBe("steer-not-requested");
  expect(calls).toHaveLength(0);

  // Branch fallback treats the wake message as a boundary and ignores older explicit requests.
  const relay2 = fakePi();
  installBuddyRelay(relay2.pi, {
    env: { OMP_TABS_BUDDY: "1" }, targets: [target], selfPid: 1, sessionDir: fx.sessionDir,
    send: async (p, c) => { calls.push([p, c]); return "Delivered."; },
  });
  const blockedBranch = await relay2.tools.get("message_session").execute("id", { target: "Other", message: "steer branch", mode: "steer" }, undefined, undefined, ctx([olderExplicit, wakeRow]));
  expect(blockedBranch.details.ok).toBe(false);
  expect(blockedBranch.details.reason).toBe("steer-not-requested");
  expect(calls).toHaveLength(0);
  const aside = await relay2.tools.get("message_session").execute("id", { target: "Other", message: "just an aside", mode: "aside" }, undefined, undefined, ctx([olderExplicit, wakeRow]));
  expect(aside.details.ok).toBe(true);
  expect(calls.at(-1)).toEqual(["agent://2001?progress", "just an aside"]);
});

test("normal sessions install no proactive handlers, timers or tools and return false", () => {
  const normal = fakePi();
  expect(installBuddyProactive(normal.pi, { env: {} })).toBe(false);
  expect(normal.tools.size).toBe(0);
  expect(normal.handlers.size).toBe(0);
  const off = fakePi();
  expect(installBuddyProactive(off.pi, { env: { OMP_TABS_BUDDY: "0" } })).toBe(false);
  expect(off.tools.size).toBe(0);
  expect(off.handlers.size).toBe(0);
});
