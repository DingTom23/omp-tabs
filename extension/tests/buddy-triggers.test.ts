import { afterEach, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  HOOK_BACK_RECEIPT_PREFIX, SCHEDULE_STATE_FILE, TRIGGER_INBOX_FILE,
  createCommitMonitor, createTriggerDispatcher, createTriggerHub, formatHookBackReceipt,
  installBuddyTriggers, isHookBackReceipt, listTasks, readGitSnapshot, readGitSnapshotAsync, readTask,
  updateTask, updateTaskResult, withTaskLock,
} from "../src/omp-tabs-buddy-triggers.ts";
import { DEFAULT_TRIGGER_CONFIG, normalizeTriggerConfig } from "../src/omp-tabs-look.ts";
import { sendSessionMessage } from "../src/omp-tabs-buddy-relay.ts";

const temp = new Set();
afterEach(() => {
  for (const path of temp) rmSync(path, { recursive: true, force: true });
  temp.clear();
});
function dir(prefix = "omp-tabs-triggers-") {
  const path = mkdtempSync(join(tmpdir(), prefix));
  temp.add(path);
  return path;
}

const BUDDY = "11111111-1111-4111-8111-111111111111";
const WORKER = "22222222-2222-4222-8222-222222222222";
const SENDER_PID = 1001;
const TARGET_PID = 2002;

const defaultConfig = (extra = {}) => ({ ...DEFAULT_TRIGGER_CONFIG, ...extra });
function ctxFor(sessionId, sessionDir = "") {
  return {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: {
      getSessionId: () => sessionId,
      getSessionDir: () => sessionDir,
      getCwd: () => "",
    },
    ui: {},
  };
}
function incoming(body, extra = {}) {
  return {
    role: "custom",
    customType: "irc:incoming",
    display: true,
    content: `<irc>${body}</irc>`,
    details: {
      id: extra.id || `in-${Math.random().toString(36).slice(2)}`,
      from: String(extra.from || SENDER_PID),
      fromLabel: extra.fromLabel || "Buddy",
      message: body,
      ...(extra.details || {}),
    },
    timestamp: Date.now(),
  };
}
function makeHub({
  buddy = false, selfPid = TARGET_PID, sessionId = WORKER, triggerDir = dir(), stateDir = dir(),
  config = defaultConfig(), now = () => Date.now(), cwd = "", ...rest
} = {}) {
  const wakes = [], sends = [];
  const hub = createTriggerHub({
    buddy,
    env: buddy ? { OMP_TABS_BUDDY: "1" } : {},
    selfPid,
    excludeSessionId: sessionId,
    triggerDir,
    stateDir,
    cwd,
    config,
    now,
    wake: (prompt, meta) => { wakes.push({ prompt, meta }); return true; },
    sendWrite: async (path, content) => { sends.push({ path, content }); return "Delivered."; },
    ...rest,
  });
  return { hub, wakes, sends, triggerDir, stateDir, config };
}
function targetInfo(overrides = {}) {
  return { pid: TARGET_PID, sessionId: WORKER, name: "Worker", kind: "peer", path: `agent://${TARGET_PID}`, ...overrides };
}
function createTask(sender, content = "fix tests", target = targetInfo()) {
  const handle = sender.hub.beforeDeliver({
    target, mode: "aside", content, senderSessionId: BUDDY, senderPid: SENDER_PID,
  });
  expect(handle).toBeTruthy();
  sender.hub.afterDelivered({ before: handle });
  return handle;
}

test("trigger defaults are conservative and normalize old/partial config", () => {
  expect(normalizeTriggerConfig()).toEqual({
    hookBack: true, newCommit: false, schedule: false, scheduleMinutes: 60, tabCompleted: false,
  });
  expect(normalizeTriggerConfig({ hookBack: "off", newCommit: "on", schedule: true, scheduleMinutes: 2, tabCompleted: "true" }))
    .toEqual({ hookBack: false, newCommit: true, schedule: true, scheduleMinutes: 5, tabCompleted: true });
  expect(normalizeTriggerConfig({ scheduleMinutes: 9999 }).scheduleMinutes).toBe(1440);
  expect(normalizeTriggerConfig({ scheduleMinutes: "bad" }).scheduleMinutes).toBe(60);
});

test("dispatcher routes only enabled types, dedupes, throttles and logs decisions", () => {
  const config = defaultConfig();
  const wakes = [], logs = [];
  let now = 1_000;
  const dispatcher = createTriggerDispatcher({
    getConfig: () => config,
    wake: (prompt, meta) => { wakes.push({ prompt, meta }); return true; },
    log: (entry) => logs.push(entry),
    now: () => now,
    minIntervalMs: { newCommit: 5_000 },
  });
  const event = { type: "newCommit", key: "head-1", at: 1_000, title: "New commit detected", lines: ["abc1234 fix"] };
  expect(dispatcher.dispatch(event)).toEqual({ ok: false, reason: "disabled" });
  expect(wakes).toHaveLength(0);
  config.newCommit = true;
  expect(dispatcher.dispatch(event).ok).toBe(true);
  expect(wakes).toHaveLength(1);
  expect(wakes[0].prompt).toContain("<!-- omp-tabs-buddy-proactive -->");
  expect(wakes[0].prompt).toContain("New commit detected");
  expect(wakes[0].prompt).toContain("abc1234 fix");
  expect(wakes[0].meta).toMatchObject({ type: "newCommit", key: "newCommit:head-1" });
  expect(dispatcher.dispatch({ ...event, at: 2_000 })).toMatchObject({ ok: false, reason: "duplicate" });
  expect(dispatcher.dispatch({ ...event, key: "head-2", at: 2_000 })).toMatchObject({ ok: false, reason: "throttled", retryAt: 6_000 });
  now = 6_000;
  expect(dispatcher.dispatch({ ...event, key: "head-2", at: 6_000 }).ok).toBe(true);
  expect(wakes).toHaveLength(2);
  expect(dispatcher.dispatch({ type: "unknown", key: "x", at: 7_000 })).toMatchObject({ ok: false, reason: "unsupported-type" });
  expect(dispatcher.dispatch({ type: "schedule", key: "slot", at: 7_000 })).toMatchObject({ ok: false, reason: "disabled" });
  expect(logs.some((entry) => entry.reason === "duplicate")).toBe(true);
  expect(logs.some((entry) => entry.reason === "throttled")).toBe(true);
  expect(logs.some((entry) => entry.action === "fired")).toBe(true);
});

test("hook-back completes through a shared task file and sends a compact AgentMesh receipt", async () => {
  const shared = dir();
  const clock = Date.now();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(), now: () => clock });
  const target = makeHub({ buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(), now: () => clock });
  const handle = createTask(sender, "please fix the failing tests");
  expect(readTask(shared, handle.id).status).toBe("awaiting-receive");
  expect(target.sends).toHaveLength(0);

  const received = target.hub.onMessageEnd(incoming("please fix the failing tests"), ctxFor(WORKER), clock);
  expect(received.status).toBe("received");
  expect(readTask(shared, handle.id).status).toBe("received");
  expect(target.sends).toHaveLength(0);

  target.hub.onAgentStart(ctxFor(WORKER), clock);
  expect(readTask(shared, handle.id).status).toBe("running");
  await target.hub.onAgentEnd({
    messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "Done: fixed 3 tests." }] }],
  }, ctxFor(WORKER), clock + 5_000);
  await target.hub.flush();

  expect(target.sends).toHaveLength(1);
  expect(target.sends[0].path).toBe(`agent://${SENDER_PID}`);
  const receipt = target.sends[0].content;
  expect(receipt.startsWith(HOOK_BACK_RECEIPT_PREFIX)).toBe(true);
  expect(isHookBackReceipt(receipt)).toBe(true);
  expect(receipt).toContain(`task=${handle.id}`);
  expect(receipt).toContain("status=completed");
  expect(receipt).toContain("Worker");
  expect(receipt).toContain(`sessionId ${WORKER}`);
  expect(receipt).toContain(`pid ${TARGET_PID}`);
  expect(receipt).toContain("mode=aside");
  expect(receipt).toContain(new Date(clock + 5_000).toISOString());
  expect(receipt).toContain("summary: Done: fixed 3 tests.");
  const finished = readTask(shared, handle.id);
  expect(finished).toMatchObject({ status: "completed", finalized: true, receiptSent: true });
  expect(finished.summary).toBe("Done: fixed 3 tests.");

  // A receipt arriving at the sender is never treated as a new tracked task.
  const before = listTasks(shared).length;
  const ignored = sender.hub.onMessageEnd(incoming(receipt, { from: TARGET_PID, fromLabel: "Worker" }), ctxFor(BUDDY));
  expect(ignored).toBeNull();
  expect(listTasks(shared)).toHaveLength(before);
  expect(existsSync(join(sender.stateDir, "trigger-log.jsonl"))).toBe(true);
  expect(readFileSync(join(sender.stateDir, "trigger-log.jsonl"), "utf8")).toContain('"action":"task-created"');
  const targetLog = readFileSync(join(target.stateDir, "trigger-log.jsonl"), "utf8");
  expect(targetLog).toContain('"action":"received"');
  expect(targetLog).toContain('"action":"finalized"');
  expect(targetLog).toContain('"action":"receipt-sent"');
  expect(targetLog).toContain('"category":"hook-back"');
  expect(sender.wakes).toHaveLength(0);
});

test("hook-back reports failed and aborted turns and ignores an idle agent_end before work starts", async () => {
  const shared = dir();
  const clock = Date.now();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(), now: () => clock });
  const target = makeHub({ buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(), now: () => clock });

  for (const [name, endEvent, expectedStatus, expectedText] of [
    ["failed", { messages: [{ role: "assistant", stopReason: "error", errorMessage: "build exploded", content: [] }] }, "failed", "build exploded"],
    ["aborted", { messages: [{ role: "assistant", stopReason: "aborted", content: [{ type: "text", text: "stopped halfway" }] }] }, "aborted", "stopped halfway"],
 	]) {
    const handle = createTask(sender, `task ${name}`);
    const sendsBefore = target.sends.length;
    const received = target.hub.onMessageEnd(incoming(`task ${name}`), ctxFor(WORKER), clock);
    expect(received.status).toBe("received");
    // An agent_end while the incoming task has not started must not settle it.
    await target.hub.onAgentEnd({ messages: [{ role: "assistant", stopReason: "stop", content: "unrelated idle end" }] }, ctxFor(WORKER), clock);
    expect(target.sends).toHaveLength(sendsBefore);
    expect(readTask(shared, handle.id)).toMatchObject({ status: "received" });
    target.hub.onAgentStart(ctxFor(WORKER), clock);
    await target.hub.onAgentEnd(endEvent, ctxFor(WORKER), clock + 1_000);
    await target.hub.flush();
    const done = readTask(shared, handle.id);
    expect(done).toMatchObject({ status: expectedStatus, finalized: true, receiptSent: true });
    expect(done.summary).toContain(expectedText);
    const receipt = target.sends.at(-1).content;
    expect(receipt).toContain(`status=${expectedStatus}`);
    expect(receipt).toContain(expectedText);
  }
});

test("hook-back ignores idle completion without agent_start and completes work arriving during an active turn", async () => {
  const shared = dir();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir() });
  const target = makeHub({ buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir() });
  const idle = createTask(sender, "idle task");
  target.hub.onMessageEnd(incoming("idle task"), ctxFor(WORKER));
  await target.hub.onAgentEnd({ messages: [{ role: "assistant", stopReason: "stop", content: "still idle" }] }, ctxFor(WORKER));
  expect(target.sends).toHaveLength(0);
  expect(readTask(shared, idle.id).status).toBe("received");

  target.hub.onAgentStart(ctxFor(WORKER));
  await target.hub.onAgentEnd({ messages: [{ role: "assistant", stopReason: "stop", content: "first turn" }] }, ctxFor(WORKER));
  await target.hub.flush();
  expect(target.sends).toHaveLength(1);
  expect(readTask(shared, idle.id).status).toBe("completed");
  expect(target.sends[0].content).toContain("first turn");

  target.hub.onAgentStart(ctxFor(WORKER));
  const active = createTask(sender, "during active turn");
  const received = target.hub.onMessageEnd(incoming("during active turn"), ctxFor(WORKER));
  expect(received.status).toBe("running");
  await target.hub.onAgentEnd({ messages: [{ role: "assistant", stopReason: "stop", content: "handled mid-turn" }] }, ctxFor(WORKER));
  await target.hub.flush();
  expect(readTask(shared, active.id).status).toBe("completed");
  expect(target.sends).toHaveLength(2);
  expect(target.sends[1].content).toContain("handled mid-turn");
});

test("disabled hook-back neither tracks new tasks nor sends receipts when switched off mid-flight", async () => {
  const shared = dir();
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(),
    config: defaultConfig({ hookBack: false }),
  });
  const off = sender.hub.beforeDeliver({
    target: targetInfo(), mode: "aside", content: "nope", senderSessionId: BUDDY, senderPid: SENDER_PID,
  });
  expect(off).toBeNull();
  expect(listTasks(shared)).toHaveLength(0);

  sender.config.hookBack = true;
  const disabledTarget = makeHub({
    buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(),
    config: defaultConfig({ hookBack: false }),
  });
  const ignored = createTask(sender, "target disabled");
  expect(disabledTarget.hub.onMessageEnd(incoming("target disabled"), ctxFor(WORKER))).toBeNull();
  expect(readTask(shared, ignored.id).status).toBe("awaiting-receive");
  disabledTarget.hub.onAgentStart(ctxFor(WORKER));
  await disabledTarget.hub.onAgentEnd({ messages: [{ role: "assistant", stopReason: "stop", content: "done anyway" }] }, ctxFor(WORKER));
  await disabledTarget.hub.flush();
  expect(disabledTarget.sends).toHaveLength(0);
  expect(readTask(shared, ignored.id).finalized).toBeFalsy();

  const target = makeHub({ buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir() });
  const active = createTask(sender, "switch off mid-flight");
  target.hub.onMessageEnd(incoming("switch off mid-flight"), ctxFor(WORKER));
  target.hub.onAgentStart(ctxFor(WORKER));
  target.config.hookBack = false;
  await target.hub.onAgentEnd({ messages: [{ role: "assistant", stopReason: "stop", content: "finished after toggle" }] }, ctxFor(WORKER));
  await target.hub.flush();
  expect(target.sends).toHaveLength(0);
  expect(readTask(shared, active.id)).toMatchObject({ status: "completed", finalized: true, receiptSkipped: true });
});

test("hook-back timeout, target loss, session shutdown and failed receipt fallback wake Buddy", async () => {
  const shared = dir();
  const clock = { now: Date.now() };
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(),
    now: () => clock.now, hookTimeoutMs: 10_000, hookPollMs: 100, pidAlive: (pid) => pid === TARGET_PID,
  });
  let now = clock.now;
  const late = createTask(sender, "never picked up");
  now += 10_001;
  clock.now = now;
  sender.hub.poll(now);
  const timedOut = readTask(shared, late.id);
  expect(timedOut).toMatchObject({ status: "timeout", finalized: true });
  expect(timedOut.summary).toContain("No completion receipt");
  expect(sender.wakes).toHaveLength(1);
  expect(sender.wakes[0].prompt).toContain("status=timeout");
  expect(sender.wakes[0].prompt).toContain(`task=${late.id}`);
  expect(sender.wakes[0].prompt).toContain("<!-- omp-tabs-buddy-proactive -->");

  const target = makeHub({ buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(), now: () => clock.now });
  // A task finalized by timeout can no longer be picked up or finalized by the target.
  expect(target.hub.onMessageEnd(incoming("never picked up"), ctxFor(WORKER))).toBeNull();
  expect(target.sends).toHaveLength(0);

  // Target process disappearance aborts promptly without waiting for timeout.
  const senderClosed = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(),
    now: () => clock.now, hookTimeoutMs: 600_000, hookPollMs: 100, pidAlive: () => false,
  });
  const closed = createTask(senderClosed, "target vanished");
  senderClosed.hub.poll(clock.now);
  const gone = readTask(shared, closed.id);
  expect(gone).toMatchObject({ status: "aborted", finalized: true });
  expect(gone.summary).toContain("Target session ended");
  expect(senderClosed.wakes.some((item) => item.prompt.includes(`task=${closed.id}`))).toBe(true);

  // Graceful shutdown aborts active work; if the receipt write fails, the
  // sender falls back to a local hidden wake after five seconds.
  const failSend = { value: false };
  const shutdownTarget = makeHub({
    buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(),
    now: () => clock.now,
    sendWrite: async () => { if (failSend.value) throw new Error("AgentMesh unavailable"); return "Delivered."; },
  });
  const running = createTask(sender, "closed mid-flight");
  shutdownTarget.hub.onMessageEnd(incoming("closed mid-flight"), ctxFor(WORKER));
  shutdownTarget.hub.onAgentStart(ctxFor(WORKER));
  failSend.value = true;
  await shutdownTarget.hub.onSessionShutdown(ctxFor(WORKER));
  await shutdownTarget.hub.flush();
  const closedTask = readTask(shared, running.id);
  expect(closedTask).toMatchObject({ status: "aborted", finalized: true });
  expect(closedTask.summary).toContain("Target session closed");
  expect(closedTask.receiptSent).toBeFalsy();
  expect(closedTask.receiptError).toContain("AgentMesh unavailable");
  const wakesBefore = sender.wakes.length;
  clock.now += 5_001;
  sender.hub.poll(clock.now);
  expect(sender.wakes.length).toBe(wakesBefore + 1);
  expect(sender.wakes.at(-1).prompt).toContain("Target session closed");
  expect(readTask(shared, running.id).localFallbackAt).toBe(clock.now);
});

test("schedule persists its baseline, catches up once after restart and resets on re-enable", () => {
  const stateDir = dir();
  let now = 10_000_000;
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, stateDir, now: () => now,
    config: defaultConfig({ schedule: true, scheduleMinutes: 5 }), schedulePollMs: 100,
  });
  sender.hub.poll(now);
  const statePath = join(stateDir, SCHEDULE_STATE_FILE);
  expect(JSON.parse(readFileSync(statePath, "utf8")).scheduleLastAt).toBe(now);
  expect(sender.wakes).toHaveLength(0);

  now += 4 * 60_000;
  sender.hub.poll(now);
  expect(sender.wakes).toHaveLength(0);
  now += 60_000 + 1_000;
  sender.hub.poll(now);
  expect(sender.wakes).toHaveLength(1);
  expect(sender.wakes[0].prompt).toContain("Scheduled Buddy scan is due");
  expect(sender.wakes[0].meta.type).toBe("schedule");
  const firedAt = now;
  expect(JSON.parse(readFileSync(statePath, "utf8")).scheduleLastAt).toBe(firedAt);
  sender.hub.poll(now + 1_000);
  expect(sender.wakes).toHaveLength(1);

  // Restart after the interval elapsed fires one catch-up, then resumes waiting.
  const restarted = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, stateDir, now: () => now,
    config: defaultConfig({ schedule: true, scheduleMinutes: 5 }), schedulePollMs: 100,
  });
  restarted.hub.poll(firedAt + 5 * 60_000 + 1_000);
  expect(restarted.wakes).toHaveLength(1);
  restarted.hub.poll(firedAt + 5 * 60_000 + 2_000);
  expect(restarted.wakes).toHaveLength(1);

  // Disabling stops scans; re-enabling starts a fresh baseline instead of an immediate catch-up.
  restarted.config.schedule = false;
  restarted.hub.poll(firedAt + 20 * 60_000);
  restarted.config.schedule = true;
  restarted.hub.poll(firedAt + 20 * 60_000 + 1_000);
  expect(restarted.wakes).toHaveLength(1);
  restarted.hub.poll(firedAt + 20 * 60_000 + 4 * 60_000);
  expect(restarted.wakes).toHaveLength(1);
  restarted.hub.poll(firedAt + 20 * 60_000 + 5 * 60_000 + 2_000);
  expect(restarted.wakes).toHaveLength(2);
});

function git(cwd, args) {
  return spawnSync("git", ["-C", cwd, ...args], { encoding: "utf8", windowsHide: true });
}
function setupRepo() {
  const repo = dir("omp-tabs-commit-repo-");
  if (spawnSync("git", ["--version"], { windowsHide: true }).status !== 0) return null;
  expect(git(repo, ["init", "-b", "main"]).status).toBe(0);
  git(repo, ["config", "user.email", "buddy@example.test"]);
  git(repo, ["config", "user.name", "Buddy Test"]);
  writeFileSync(join(repo, "README.md"), "hello\n");
  expect(git(repo, ["add", "README.md"]).status).toBe(0);
  expect(git(repo, ["commit", "-m", "initial commit"]).status).toBe(0);
  return repo;
}
function commitFile(repo, name, message) {
  writeFileSync(join(repo, name), message + "\n");
  expect(git(repo, ["add", name]).status).toBe(0);
  expect(git(repo, ["commit", "-m", message]).status).toBe(0);
}

test("new commit monitor baselines first, merges multiple commits, handles detached/branch and non-git", () => {
  const repo = setupRepo();
  if (!repo) return;
  let now = Date.now();
  const monitor = createCommitMonitor({ cwd: repo, now: () => now });
  expect(monitor.poll(now)).toBeNull();

  commitFile(repo, "one.txt", "commit one");
  now += 2_000;
  let event = monitor.poll(now);
  expect(event.commits.map((commit) => commit.subject)).toEqual(["commit one"]);
  expect(event.branch).toBe("main");
  expect(event.detached).toBe(false);
  expect(monitor.poll(now + 1_000)).toBeNull();

  commitFile(repo, "two.txt", "commit two");
  commitFile(repo, "three.txt", "commit three");
  now += 2_000;
  event = monitor.poll(now);
  expect(event.commits.map((commit) => commit.subject).sort()).toEqual(["commit three", "commit two"]);

  expect(git(repo, ["checkout", "--detach"]).status).toBe(0);
  commitFile(repo, "four.txt", "detached commit");
  now += 2_000;
  event = monitor.poll(now);
  expect(event.detached).toBe(true);
  expect(event.branch).toMatch(/^detached@/);
  expect(event.commits.map((commit) => commit.subject)).toEqual(["detached commit"]);

  // Switching back to an existing branch is not a new commit.
  expect(git(repo, ["checkout", "main"]).status).toBe(0);
  now += 2_000;
  expect(monitor.poll(now)).toBeNull();

  const outside = dir("omp-tabs-not-git-");
  expect(readGitSnapshot(outside)).toMatchObject({ isRepo: false });
  const nonGit = createCommitMonitor({ cwd: outside, now: () => now });
  expect(nonGit.poll(now)).toBeNull();
});

test("new commit hub wakes once per batch, defers during throttle and keeps pending commits", async () => {
  const repo = setupRepo();
  if (!repo) return;
  let now = Date.now();
  const config = defaultConfig({ newCommit: true });
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: dir(), stateDir: dir(),
    cwd: repo, config, now: () => now, commitPollMs: 1_000, minIntervalMs: { newCommit: 5_000, schedule: 0, tabCompleted: 15_000 },
  });
  sender.hub.poll(now);
  await sender.hub.flush();
  expect(sender.wakes).toHaveLength(0);

  commitFile(repo, "one.txt", "commit one");
  now += 1_500;
  sender.hub.poll(now);
  await sender.hub.flush();
  expect(sender.wakes).toHaveLength(1);
  expect(sender.wakes[0].prompt).toContain("commit one");
  expect(sender.hub.snapshot().pendingCommits).toHaveLength(0);

  commitFile(repo, "two.txt", "commit two");
  now += 1_500;
  sender.hub.poll(now);
  await sender.hub.flush();
  expect(sender.wakes).toHaveLength(1);
  expect(sender.hub.snapshot().pendingCommits).toHaveLength(1);
  now += 5_000;
  sender.hub.poll(now);
  await sender.hub.flush();
  expect(sender.wakes).toHaveLength(2);
  expect(sender.wakes[1].prompt).toContain("commit two");
  expect(sender.hub.snapshot().pendingCommits).toHaveLength(0);
});

test("background tab completion inbox wakes once with attribution, dedupes and ignores stale/disabled events", () => {
  const stateDir = dir();
  const config = defaultConfig({ tabCompleted: true });
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, stateDir, config,
    now: () => 50_000_000, inboxPollMs: 100,
  });
  const now = 50_000_000;
  const file = join(stateDir, TRIGGER_INBOX_FILE);
  mkdirSync(stateDir, { recursive: true });
  writeFileSync(file, [
    JSON.stringify({ v: 1, kind: "tab_completed", id: "tab:worker:2", at: now - 1_000, tab: { id: WORKER, name: "Worker", pid: TARGET_PID } }),
    JSON.stringify({ v: 1, kind: "tab_completed", id: "tab:old:1", at: now - 20 * 60_000, tab: { id: "old", name: "Old" } }),
    "{broken",
  ].join("\n") + "\n");
  sender.hub.poll(now);
  expect(sender.wakes).toHaveLength(1);
  expect(sender.wakes[0].prompt).toContain("Background tab completed a task: Worker");
  expect(sender.wakes[0].prompt).toContain(`sessionId ${WORKER}`);
  expect(sender.wakes[0].prompt).toContain("focused on another tab");
  expect(existsSync(file)).toBe(false);

  // Replaying the same event is deduped by id.
  writeFileSync(file, JSON.stringify({ v: 1, kind: "tab_completed", id: "tab:worker:2", at: now - 500, tab: { id: WORKER, name: "Worker" } }) + "\n");
  sender.hub.poll(now + 1_000);
  expect(sender.wakes).toHaveLength(1);

  config.tabCompleted = false;
  writeFileSync(file, JSON.stringify({ v: 1, kind: "tab_completed", id: "tab:worker:3", at: now + 1_000, tab: { id: WORKER, name: "Worker" } }) + "\n");
  sender.hub.poll(now + 2_000);
  expect(sender.wakes).toHaveLength(1);
  const log = readFileSync(join(stateDir, "trigger-log.jsonl"), "utf8");
  expect(log).toContain('"trigger":"tabCompleted"');
  expect(log).toContain('"reason":"disabled"');
});

test("background tab completions in one batch or throttle window merge into one wake", () => {
  const stateDir = dir();
  const config = defaultConfig({ tabCompleted: true });
  let now = 60_000_000;
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, stateDir, config,
    now: () => now, inboxPollMs: 100,
    minIntervalMs: { newCommit: 30_000, schedule: 0, tabCompleted: 15_000 },
  });
  const file = join(stateDir, TRIGGER_INBOX_FILE);
  mkdirSync(stateDir, { recursive: true });
  const event = (id, name, at) => JSON.stringify({
    v: 1, kind: "tab_completed", id, at,
    tab: { id: `worker-${id}`, name },
  });

  writeFileSync(file, [
    event("tab:a:1", "Worker A", now),
    event("tab:b:1", "Worker B", now),
  ].join("\n") + "\n");
  sender.hub.poll(now);
  expect(sender.wakes).toHaveLength(1);
  expect(sender.wakes[0].prompt).toContain("2 background tabs completed tasks");
  expect(sender.wakes[0].prompt).toContain("Worker A");
  expect(sender.wakes[0].prompt).toContain("Worker B");
  expect(sender.wakes[0].prompt).toContain("sessionId worker-tab:a:1");
  expect(sender.wakes[0].prompt).toContain("sessionId worker-tab:b:1");
  expect(sender.hub.snapshot().pendingTabCompletions).toHaveLength(0);

  // A second completion inside the 15s throttle window is retained.
  now += 5_000;
  writeFileSync(file, event("tab:c:1", "Worker C", now) + "\n");
  sender.hub.poll(now);
  expect(sender.wakes).toHaveLength(1);
  expect(sender.hub.snapshot().pendingTabCompletions).toHaveLength(1);

  // Another completion arriving before the retry merges into the same pending batch.
  now += 3_000;
  writeFileSync(file, event("tab:d:1", "Worker D", now) + "\n");
  sender.hub.poll(now);
  expect(sender.wakes).toHaveLength(1);
  expect(sender.hub.snapshot().pendingTabCompletions).toHaveLength(2);

  // At the end of the throttle window one wake lists both workers.
  now += 7_000;
  sender.hub.poll(now);
  expect(sender.wakes).toHaveLength(2);
  expect(sender.wakes[1].prompt).toContain("Worker C");
  expect(sender.wakes[1].prompt).toContain("Worker D");
  expect(sender.hub.snapshot().pendingTabCompletions).toHaveLength(0);
});

test("installBuddyTriggers wires receiver lifecycle events and keeps receipt formatting bounded", async () => {
  const shared = dir();
  const stateDir = dir();
  const handlers = new Map();
  const sentMessages = [];
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) || []), fn]),
    sendMessage: (message, options) => sentMessages.push({ message, options }),
  };
  const fire = async (name, event = {}, ctx = undefined) => {
    let result;
    for (const fn of handlers.get(name) || []) result = await fn(event, ctx);
    return result;
  };
  const config = defaultConfig();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir() });
  const handle = createTask(sender, "wired task");
  const writes = [];
  const hub = installBuddyTriggers(pi, {
    env: {}, buddy: false, selfPid: TARGET_PID, sessionId: WORKER, excludeSessionId: WORKER,
    triggerDir: shared, stateDir, config,
    sendWrite: async (path, content) => { writes.push({ path, content }); return "Delivered."; },
  });
  await fire("session_start", {}, ctxFor(WORKER, dir()));
  await fire("message_end", { message: incoming("wired task") }, ctxFor(WORKER));
  await fire("agent_start", {}, ctxFor(WORKER));
  const long = "x".repeat(900);
  await fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: long }] }] }, ctxFor(WORKER));
  await hub.flush();
  const receipt = formatHookBackReceipt(readTask(shared, handle.id));
  expect(receipt).toContain("status=completed");
  expect(receipt.split("summary: ")[1].length).toBeLessThanOrEqual(500);
  expect(receipt.length).toBeLessThan(900);
  expect(writes).toHaveLength(1);
  expect(writes[0].path).toBe(`agent://${SENDER_PID}`);
  expect(writes[0].content).toContain(`task=${handle.id}`);
  expect(sentMessages).toHaveLength(0);
});

test("message_session exposes beforeDeliver/delivered/failed hooks with stable sender info", async () => {
  const peers = [{ pid: TARGET_PID, project: "/p", title: "Worker", sessionId: WORKER, status: "idle" }];
  const calls = [];
  let handle;
  const ok = await sendSessionMessage({
    target: "Worker", message: "hello worker", peers, selfPid: SENDER_PID, excludeSessionId: BUDDY, sessionId: BUDDY,
    send: async () => "Delivered.",
    beforeDeliver: (info) => {
      calls.push(["before", info.path, info.content, info.senderSessionId, info.senderPid]);
      handle = { id: "hook-1" };
      return handle;
    },
    onDelivered: (info) => calls.push(["delivered", info.before?.id, info.target.sessionId, info.woke, info.content]),
    onDeliverFailed: (info) => calls.push(["failed", info.reason, info.error]),
  });
  expect(ok.ok).toBe(true);
  expect(calls[0]).toEqual(["before", `agent://${TARGET_PID}?progress`, "hello worker", BUDDY, SENDER_PID]);
  expect(calls[1]).toEqual(["delivered", "hook-1", WORKER, false, "hello worker"]);

  let failed;
  const bad = await sendSessionMessage({
    target: "Worker", message: "boom", peers, selfPid: SENDER_PID, excludeSessionId: BUDDY,
    send: async () => { throw new Error("delivery exploded"); },
    beforeDeliver: () => ({ id: "hook-2" }),
    onDeliverFailed: (info) => { failed = info; },
  });
  expect(bad.ok).toBe(false);
  expect(failed).toMatchObject({ reason: "delivery-failed", error: "delivery exploded", senderSessionId: BUDDY, senderPid: SENDER_PID });
  expect(failed.before?.id).toBe("hook-2");
});

test("receipt prefix guard detects receipts and does not treat them as tasks", () => {
  const body = formatHookBackReceipt({
    id: "bt-1", status: "completed", targetName: "Worker", targetSessionId: WORKER, targetPid: TARGET_PID,
    mode: "aside", endedAt: 1_700_000_000_000, summary: "done",
  });
  expect(isHookBackReceipt(body)).toBe(true);
  expect(isHookBackReceipt("ordinary message")).toBe(false);
  expect(body).toContain("task=bt-1");
  expect(body).toContain("status=completed");
});

test("withTaskLock never runs the write callback without the lock", () => {
  const root = dir();
  const file = join(root, "task.json");
  writeFileSync(file, "{}");
  const lock = file + ".lock";
  writeFileSync(lock, "other-owner");
  let called = 0;
  const busy = withTaskLock(file, () => { called++; return "written"; });
  expect(busy).toMatchObject({ ok: false, reason: "locked", code: "EEXIST" });
  expect(called).toBe(0);
  expect(existsSync(lock)).toBe(true);
  expect(readFileSync(lock, "utf8")).toBe("other-owner");

  // A non-EEXIST open error (blocked parent path, permissions, ...) also skips
  // the callback rather than writing without mutual exclusion.
  const missingParent = join(root, "missing-file", "task.json");
  writeFileSync(join(root, "missing-file"), "not a directory");
  const errored = withTaskLock(missingParent, () => { called++; return "written"; });
  expect(errored.ok).toBe(false);
  expect(errored.reason).toBe("lock-error");
  expect(errored.code).not.toBe("EEXIST");
  expect(called).toBe(0);
  expect(existsSync(missingParent + ".lock")).toBe(false);

  // An injected EACCES is treated the same as any other non-EEXIST failure.
  const denied = withTaskLock(file, () => { called++; return "written"; }, {
    open: () => { const error = new Error("denied"); error.code = "EACCES"; throw error; },
  });
  expect(denied).toMatchObject({ ok: false, reason: "lock-error", code: "EACCES" });
  expect(called).toBe(0);

  // The lock is released even when the callback throws.
  rmSync(lock);
  const threw = withTaskLock(file, () => { throw new Error("boom"); });
  expect(threw).toMatchObject({ ok: false, reason: "callback-error" });
  expect(existsSync(lock)).toBe(false);

  let ran = 0;
  const ok = withTaskLock(file, () => { ran++; return 42; });
  expect(ok).toEqual({ ok: true, value: 42 });
  expect(ran).toBe(1);
  expect(existsSync(lock)).toBe(false);
});

test("updateTaskResult skips when locked and serializes concurrent updates once free", async () => {
  const root = dir();
  const clock = 1_700_000_000_000;
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: root, stateDir: dir(), now: () => clock });
  const handle = createTask(sender, "concurrent task");
  const file = join(root, "tasks", `${encodeURIComponent(handle.id)}.json`);
  const lock = file + ".lock";

  // Pre-held lock: no callback runs, the task file is untouched, the foreign
  // lock survives, and the call returns immediately (no 200ms spin).
  writeFileSync(lock, "peer");
  const before = readFileSync(file, "utf8");
  let mutations = 0;
  const started = performance.now();
  const skipped = updateTaskResult(root, handle.id, (task) => { mutations++; return { ...task, status: "received" }; });
  const elapsed = performance.now() - started;
  expect(skipped).toMatchObject({ ok: false, reason: "locked", code: "EEXIST" });
  expect(mutations).toBe(0);
  expect(readFileSync(file, "utf8")).toBe(before);
  expect(readFileSync(lock, "utf8")).toBe("peer");
  expect(elapsed).toBeLessThan(50);

  // Direct updateTask helper keeps its falsy-on-lock contract.
  expect(updateTask(root, handle.id, (task) => ({ ...task, status: "running" }))).toBeNull();
  expect(readTask(root, handle.id).status).toBe("awaiting-receive");

  // Two synchronous writers after release serialize: both mutations land and
  // neither overwrites the other's field.
  rmSync(lock);
  const first = updateTask(root, handle.id, (task) => ({ ...task, receivedAt: 111 }));
  const second = updateTask(root, handle.id, (task) => ({ ...task, startedAt: 222 }));
  expect(first).toMatchObject({ receivedAt: 111 });
  expect(second).toMatchObject({ receivedAt: 111, startedAt: 222 });
  expect(readTask(root, handle.id)).toMatchObject({ receivedAt: 111, startedAt: 222, status: "awaiting-receive" });
  expect(existsSync(lock)).toBe(false);

  // A non-EEXIST failure skips the write callback too.
  let deniedMutations = 0;
  const denied = updateTaskResult(root, handle.id, (task) => { deniedMutations++; return { ...task, status: "failed" }; }, {
    open: () => { const error = new Error("denied"); error.code = "EACCES"; throw error; },
  });
  expect(denied).toMatchObject({ ok: false, reason: "lock-error", code: "EACCES" });
  expect(deniedMutations).toBe(0);
  expect(readTask(root, handle.id).status).toBe("awaiting-receive");
});

test("contended hook-back skips without blocking and retries asynchronously until the lock clears", async () => {
  const shared = dir();
  const clock = Date.now();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(), now: () => clock });
  const target = makeHub({
    buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(), now: () => clock,
    taskUpdateAttempts: 40, taskUpdateDelayMs: 5,
  });
  const handle = createTask(sender, "contended work");
  const file = join(shared, "tasks", `${encodeURIComponent(handle.id)}.json`);
  const lock = file + ".lock";
  writeFileSync(lock, "other-window");

  // Even with the task lock held, onMessageEnd returns immediately without
  // blocking the event loop and without touching the shared file.
  const started = performance.now();
  const received = target.hub.onMessageEnd(incoming("contended work"), ctxFor(WORKER), clock);
  const elapsed = performance.now() - started;
  expect(elapsed).toBeLessThan(50);
  expect(received).toBeNull();
  expect(readTask(shared, handle.id).status).toBe("awaiting-receive");
  expect(readFileSync(lock, "utf8")).toBe("other-window");
  // The target still tracks the task in memory and records the start.
  target.hub.onAgentStart(ctxFor(WORKER), clock);
  expect(target.hub.snapshot().activeTasks).toHaveLength(1);

  // Releasing the lock lets the queued update land as running (turn already
  // started), after which the agent_end settles and sends the receipt.
  rmSync(lock);
  await target.hub.flush();
  expect(readTask(shared, handle.id)).toMatchObject({ status: "running", receivedAt: clock });
  await target.hub.onAgentEnd({
    messages: [{ role: "assistant", stopReason: "stop", content: [{ type: "text", text: "finished after contention" }] }],
  }, ctxFor(WORKER), clock + 1_000);
  await target.hub.flush();
  expect(readTask(shared, handle.id)).toMatchObject({ status: "completed", finalized: true, receiptSent: true });
  expect(target.sends).toHaveLength(1);
  expect(target.sends[0].content).toContain("finished after contention");
  expect(existsSync(lock)).toBe(false);
});

test("exhausted task-lock retries log a skip instead of writing without a lock", async () => {
  const shared = dir();
  const clock = Date.now();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(), now: () => clock });
  const stateDir = dir();
  const target = makeHub({
    buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir, now: () => clock,
    taskUpdateAttempts: 3, taskUpdateDelayMs: 1,
  });
  const handle = createTask(sender, "stuck lock");
  const file = join(shared, "tasks", `${encodeURIComponent(handle.id)}.json`);
  const lock = file + ".lock";
  writeFileSync(lock, "stuck");
  const before = readFileSync(file, "utf8");
  const started = performance.now();
  expect(target.hub.onMessageEnd(incoming("stuck lock"), ctxFor(WORKER), clock)).toBeNull();
  await target.hub.flush();
  expect(performance.now() - started).toBeLessThan(150);
  expect(readFileSync(file, "utf8")).toBe(before);
  expect(existsSync(lock)).toBe(true);
  const log = readFileSync(join(stateDir, "trigger-log.jsonl"), "utf8");
  expect(log).toContain('"action":"task-update-skipped"');
  expect(log).toContain('"reason":"locked"');
  expect(log).toContain(`"task":"${handle.id}"`);
});

test("hook-back remains settled when agent_end arrives during a delayed received write", async () => {
  const shared = dir();
  const clock = Date.now();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(), now: () => clock });
  const target = makeHub({
    buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(), now: () => clock,
    taskUpdateAttempts: 40, taskUpdateDelayMs: 2,
  });
  const handle = createTask(sender, "late lock release");
  const file = join(shared, "tasks", `${encodeURIComponent(handle.id)}.json`);
  writeFileSync(file + ".lock", "busy");
  expect(target.hub.onMessageEnd(incoming("late lock release"), ctxFor(WORKER), clock)).toBeNull();
  target.hub.onAgentStart(ctxFor(WORKER), clock);
  // agent_end fires before the lock clears; the in-memory optimistic entry is
  // still settled and finalizeTask waits for the same lock before writing.
  const ending = target.hub.onAgentEnd({
    messages: [{ role: "assistant", stopReason: "stop", content: "late but done" }],
  }, ctxFor(WORKER), clock + 2_000);
  // Let a couple of retry delays elapse while the lock is still held.
  await new Promise((resolve) => setTimeout(resolve, 25));
  expect(readTask(shared, handle.id).finalized).toBeFalsy();
  rmSync(file + ".lock");
  await ending;
  await target.hub.flush();
  expect(readTask(shared, handle.id)).toMatchObject({ status: "completed", finalized: true, receiptSent: true });
  expect(target.sends).toHaveLength(1);
  expect(target.sends[0].content).toContain("late but done");
});

test("readGitSnapshot uses one git call on the normal path and handles unborn/detached/non-git", () => {
  const repo = setupRepo();
  if (!repo) return;
  const countCalls = (cwd, result) => {
    const calls = [];
    const runGit = (dir, args) => { calls.push(args[0]); return result ? result(dir, args) : git(dir, args); };
    return { calls, runGit };
  };

  // Normal branch: one call, full commit fields and branch from %D.
  let counted = countCalls();
  const snapshot = readGitSnapshot(repo, { runGit: counted.runGit });
  expect(counted.calls).toEqual(["log"]);
  expect(snapshot).toMatchObject({ isRepo: true, cwd: repo, branch: "main", detached: false });
  expect(snapshot.commits[0].subject).toBe("initial commit");
  expect(snapshot.commits[0].hash).toMatch(/^[0-9a-f]{40}$/);
  expect(snapshot.head).toBe(snapshot.commits[0].hash);

  // Detached HEAD with the branch on the same commit still reads as detached.
  expect(git(repo, ["checkout", "--detach"]).status).toBe(0);
  counted = countCalls();
  const detached = readGitSnapshot(repo, { runGit: counted.runGit });
  expect(counted.calls).toEqual(["log"]);
  expect(detached.detached).toBe(true);
  expect(detached.branch).toBe(`detached@${detached.head.slice(0, 7)}`);
  commitFile(repo, "det.txt", "detached one");
  counted = countCalls();
  const detachedAhead = readGitSnapshot(repo, { runGit: counted.runGit });
  expect(counted.calls).toEqual(["log"]);
  expect(detachedAhead).toMatchObject({ detached: true, branch: `detached@${detachedAhead.head.slice(0, 7)}` });
  expect(detachedAhead.commits.map((c) => c.subject)).toEqual(["detached one", "initial commit"]);

  // log.decorate=no must not hide %D decorations.
  expect(git(repo, ["config", "log.decorate", "no"]).status).toBe(0);
  expect(git(repo, ["checkout", "main"]).status).toBe(0);
  counted = countCalls();
  const noDecorate = readGitSnapshot(repo, { runGit: counted.runGit });
  expect(counted.calls).toEqual(["log"]);
  expect(noDecorate).toMatchObject({ branch: "main", detached: false });

  // Non-git directory falls back to rev-parse and reports isRepo=false.
  const outside = dir("omp-tabs-not-git-");
  counted = countCalls();
  const outsideSnap = readGitSnapshot(outside, { runGit: counted.runGit });
  expect(outsideSnap).toMatchObject({ isRepo: false });
  expect(counted.calls).toEqual(["log", "rev-parse"]);
});

test("readGitSnapshot handles an unborn repository in the injected git path", () => {
  const noCommits = dir("omp-tabs-unborn-");
  const calls = [];
  const runGit = (cwd, args) => {
    calls.push(args[0]);
    if (args[0] === "log") return { status: 128, stdout: "", stderr: "fatal: your current branch 'trunk' does not have any commits yet\n" };
    if (args[0] === "rev-parse") return { status: 0, stdout: "true\n", stderr: "" };
    if (args[0] === "symbolic-ref") return { status: 0, stdout: "trunk\n", stderr: "" };
    return { status: 1, stdout: "", stderr: "" };
  };
  expect(readGitSnapshot(noCommits, { runGit })).toEqual({
    isRepo: true, cwd: noCommits, head: "", branch: "trunk", detached: false, commits: [],
  });
  expect(calls).toEqual(["log", "rev-parse", "symbolic-ref"]);
});

test("commit monitor range fallback only runs when baseline head is missing from the 30-commit snapshot", () => {
  const repo = setupRepo();
  if (!repo) return;
  const base = readGitSnapshot(repo);
  commitFile(repo, "one.txt", "commit one");
  const next = readGitSnapshot(repo);

  // Normal incremental history: the baseline head is still inside the new
  // snapshot, so detection needs no extra git call.
  const normalCalls = [];
  const normalMonitor = createCommitMonitor({
    cwd: repo, now: () => 10_000,
    snapshot: (cwd) => {
      normalCalls.push("snapshot");
      return normalCalls.length === 1
        ? { ...base, commits: [base.commits[0]] }
        : { ...next, commits: next.commits };
    },
    runGit: () => { normalCalls.push("range"); return { status: 1, stdout: "", stderr: "" }; },
  });
  expect(normalMonitor.poll(10_000)).toBeNull();
  expect(normalCalls).toEqual(["snapshot"]);
  // In the real repo, base.commits[0] is the baseline head, which is still in next.commits.
  expect(next.commits.some((c) => c.hash === base.head)).toBe(true);
  const incremental = normalMonitor.poll(12_000);
  expect(incremental?.commits.map((c) => c.subject)).toEqual(["commit one"]);
  expect(normalCalls).toEqual(["snapshot", "snapshot"]);

  // Rewritten history (>30 commits or rebase): baseline head is absent from
  // the snapshot, so the explicit range is queried once.
  const rangeCalls = [];
  const rangeLine = `${next.head}\t${next.head.slice(0, 7)}\t${next.commits[0].iso}\trewritten commit\n`;
  const rewritten = createCommitMonitor({
    cwd: repo, now: () => 10_000,
    snapshot: (cwd) => {
      rangeCalls.push("snapshot");
      return rangeCalls.length === 1
        ? { ...base, commits: [{ hash: base.head, short: base.head.slice(0, 7), iso: next.commits[0].iso, timeMs: next.commits[0].timeMs - 5_000, subject: "old root" }] }
        : { ...next, commits: [{ hash: next.head, short: next.head.slice(0, 7), iso: next.commits[0].iso, timeMs: next.commits[0].timeMs, subject: "rewritten commit" }] };
    },
    runGit: (cwd, args) => {
      rangeCalls.push(args[0]);
      if (args[0] === "log") return { status: 0, stdout: rangeLine, stderr: "" };
      return git(cwd, args);
    },
  });
  expect(rewritten.poll(10_000)).toBeNull();
  const rewrittenEvent = rewritten.poll(12_000);
  expect(rangeCalls).toEqual(["snapshot", "snapshot", "log"]);
  expect(rewrittenEvent?.commits.map((c) => c.subject)).toEqual(["rewritten commit"]);
});

test("two hook-back tasks queued behind one held lock both persist after release", async () => {
  const shared = dir();
  const clock = Date.now();
  const sender = makeHub({ buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: shared, stateDir: dir(), now: () => clock });
  const target = makeHub({
    buddy: false, selfPid: TARGET_PID, sessionId: WORKER, triggerDir: shared, stateDir: dir(), now: () => clock,
    taskUpdateAttempts: 40, taskUpdateDelayMs: 2,
  });
  const a = createTask(sender, "first queued task");
  const b = createTask(sender, "second queued task");
  const lockA = join(shared, "tasks", `${encodeURIComponent(a.id)}.json`) + ".lock";
  const lockB = join(shared, "tasks", `${encodeURIComponent(b.id)}.json`) + ".lock";
  writeFileSync(lockA, "other");
  writeFileSync(lockB, "other");
  expect(target.hub.onMessageEnd(incoming("first queued task"), ctxFor(WORKER), clock)).toBeNull();
  expect(target.hub.onMessageEnd(incoming("second queued task"), ctxFor(WORKER), clock)).toBeNull();
  target.hub.onAgentStart(ctxFor(WORKER), clock);
  expect(target.hub.snapshot().activeTasks).toHaveLength(2);
  rmSync(lockA);
  rmSync(lockB);
  await target.hub.flush();
  for (const task of [a, b]) {
    expect(readTask(shared, task.id)).toMatchObject({ status: "running", receivedAt: clock });
  }
  await target.hub.onAgentEnd({ messages: [{ role: "assistant", stopReason: "stop", content: "both done" }] }, ctxFor(WORKER), clock + 1_000);
  await target.hub.flush();
  for (const task of [a, b]) {
    expect(readTask(shared, task.id)).toMatchObject({ status: "completed", finalized: true, receiptSent: true });
  }
  expect(target.sends).toHaveLength(2);
});

test("Buddy tick with an async git poll stays under 50ms and never overlaps git calls", async () => {
  const repo = setupRepo();
  if (!repo) return;
  let now = Date.now();
  const config = defaultConfig({ newCommit: true });
  const pending = [];
  let gitCalls = 0;
  const runGitAsync = () => {
    gitCalls++;
    return new Promise((resolve) => { pending.push(resolve); });
  };
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: dir(), stateDir: dir(),
    cwd: repo, config, now: () => now, commitPollMs: 1_000, runGitAsync,
    minIntervalMs: { newCommit: 5_000, schedule: 0, tabCompleted: 15_000 },
  });
  // First tick schedules the baseline snapshot.
  let started = performance.now();
  sender.hub.poll(now);
  expect(performance.now() - started).toBeLessThan(50);
  expect(gitCalls).toBe(1);
  // While git is still running, later ticks must neither block nor spawn more git.
  now += 1_500;
  started = performance.now();
  sender.hub.poll(now);
  sender.hub.poll(now + 1_500);
  expect(performance.now() - started).toBeLessThan(50);
  expect(gitCalls).toBe(1);
  // Resolve the baseline snapshot.
  const snap = await readGitSnapshotAsync(repo);
  pending.shift()({ status: 0, stdout: `${snap.commits.map((c) => `${c.hash}\t${c.short}\t${c.iso}\tHEAD -> main\t${c.subject}`).join("\n")}\n`, stderr: "" });
  await sender.hub.flush();
  expect(sender.wakes).toHaveLength(0);
  expect(sender.hub.snapshot().pendingCommits).toHaveLength(0);
});

test("Buddy tick without a due commit poll and with a fast injected git stays under 50ms", async () => {
  const repo = setupRepo();
  if (!repo) return;
  let now = Date.now();
  const config = defaultConfig({ newCommit: true });
  let gitCalls = 0;
  const sender = makeHub({
    buddy: true, selfPid: SENDER_PID, sessionId: BUDDY, triggerDir: dir(), stateDir: dir(),
    cwd: repo, config, now: () => now, commitPollMs: 10_000,
    runGitAsync: async (cwd, args) => {
      gitCalls++;
      return { status: 0, stdout: `${"a".repeat(40)}\t${"a".repeat(7)}\t${new Date(now).toISOString()}\tHEAD -> main\tbaseline\n`, stderr: "" };
    },
  });
  let started = performance.now();
  sender.hub.poll(now);
  await sender.hub.flush();
  expect(performance.now() - started).toBeLessThan(50);
  expect(gitCalls).toBe(1);
  // Ticks inside the 10s interval must not call git again.
  for (let i = 1; i <= 5; i++) {
    now += 100;
    sender.hub.poll(now);
  }
  expect(gitCalls).toBe(1);
  expect(sender.wakes).toHaveLength(0);
});

test("commit monitor async path resolves snapshots with a single git log call on real repos", async () => {
  const repo = setupRepo();
  if (!repo) return;
  const calls = [];
  const runGitAsync = async (cwd, args) => { calls.push(args[0]); return git(cwd, args); };
  let now = Date.now();
  const monitor = createCommitMonitor({ cwd: repo, now: () => now, runGitAsync });
  expect(await monitor.pollAsync(now)).toBeNull();
  expect(calls).toEqual(["log"]);
  commitFile(repo, "async.txt", "async commit");
  now += 2_000;
  const event = await monitor.pollAsync(now);
  expect(calls).toEqual(["log", "log"]);
  expect(event.commits.map((c) => c.subject)).toEqual(["async commit"]);
  expect(event.branch).toBe("main");
  const snap = await readGitSnapshotAsync(repo, { runGitAsync });
  expect(snap).toMatchObject({ isRepo: true, branch: "main", detached: false });
  expect(calls).toEqual(["log", "log", "log"]);
});
