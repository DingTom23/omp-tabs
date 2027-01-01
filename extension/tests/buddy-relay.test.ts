import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, unlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import {
  ADVISORY_GUIDANCE, buildTargets, createRelayGuard, evaluateModelReport, explicitSteerRequested, installBuddyRelay,
  installCreateSession, installSessionRelay, publishOpenSession, resolveRelayTarget, sendSessionMessage, strictModelSelector, wrapAdvisory,
} from "../src/omp-tabs-buddy-relay.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});
function dir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-relay-"));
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
  return {
    tools, handlers,
    pi: {
      typebox: { Type: T },
      registerTool: (tool) => tools.set(tool.name, tool),
      on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    },
  };
}

const A = "11111111-1111-4111-8111-111111111111";
const B = "22222222-2222-4222-8222-222222222222";
const C = "33333333-3333-4333-8333-333333333333";

function targetFixtures() {
  const sessionDir = dir();
  mkdirSync(join(sessionDir, ".omp-tabs-subsessions"), { recursive: true });
  writeFileSync(join(sessionDir, ".omp-tabs-subsessions", A + ".json"), JSON.stringify({
    v: 1, parent: A, nextRef: 2, subs: [{ id: "s1", name: "Worker", sessionId: C, state: "running" }],
  }));
  const peers = [
    { pid: 1001, project: "/p", title: "Memory design", sessionId: A, status: "idle" },
    { pid: 1002, project: "/p", title: "Cooking", sessionId: B, status: "running" },
    { pid: 1003, project: "/p", title: "Worker", sessionId: C, status: "running" },
    { pid: 1004, project: "/p", title: "Cooking helper", sessionId: "44444444-4444-4444-8444-444444444444", status: "idle" },
  ];
  const targets = buildTargets(peers, sessionDir, []);
  return { sessionDir, peers, targets };
}

test("target resolution supports natural name, title fragment, subId, sessionId and pid; ambiguity never sends", async () => {
  const fx = targetFixtures();
  expect(fx.targets.map((t) => t.pid).sort()).toEqual([1001, 1002, 1003, 1004]);
  const worker = fx.targets.find((t) => t.pid === 1003);
  expect(worker).toMatchObject({ subId: "s1", name: "Worker", sessionId: C, path: "agent://1003" });

  const byName = resolveRelayTarget("Memory design", fx.targets, { selfPid: 1 });
  expect(byName.ok && byName.target.pid).toBe(1001);
  const byFragment = resolveRelayTarget("Memory", fx.targets, { selfPid: 1 });
  expect(byFragment.ok && byFragment.target.pid).toBe(1001);
  const bySubId = resolveRelayTarget("s1", fx.targets, { selfPid: 1 });
  expect(bySubId.ok && bySubId.target.pid).toBe(1003);
  const bySession = resolveRelayTarget(B, fx.targets, { selfPid: 1 });
  expect(bySession.ok && bySession.target.pid).toBe(1002);
  const byPid = resolveRelayTarget("agent://1002", fx.targets, { selfPid: 1 });
  expect(byPid.ok && byPid.target.pid).toBe(1002);
  const byBarePid = resolveRelayTarget("1002", fx.targets, { selfPid: 1 });
  expect(byBarePid.ok && byBarePid.target.pid).toBe(1002);
  expect(resolveRelayTarget("1002", fx.targets, { selfPid: 1002 }).ok).toBe(false);

  const ambiguous = resolveRelayTarget("Cook", fx.targets, { selfPid: 1 });
  expect(ambiguous.ok).toBe(false);
  expect(ambiguous.reason).toBe("ambiguous");
  expect(ambiguous.candidates.map((c) => c.pid).sort()).toEqual([1002, 1004]);
  expect(ambiguous.message).toContain("Nothing was sent");
  expect(ambiguous.message).toContain("Cooking helper");
  expect(ambiguous.message).toContain("id 22222222");
  expect(ambiguous.message).toContain("p:1002");

  let sent = 0;
  const blocked = await sendSessionMessage({
    target: "Cook", message: "hello", targets: fx.targets, selfPid: 1,
    send: async () => { sent++; return "ok"; },
  });
  expect(blocked.ok).toBe(false);
  expect(blocked.reason).toBe("ambiguous");
  expect(sent).toBe(0);

  const missing = resolveRelayTarget("no-such-session", fx.targets, { selfPid: 1 });
  expect(missing.ok).toBe(false);
  expect(missing.reason).toBe("not_found");
  expect(missing.candidates.length).toBeGreaterThan(0);
  expect(missing.message).toContain("Known targets");
});

test("stable session ids keep resolving after a closed tab renumbers #N display positions", async () => {
  const authId = "11111111-1111-4111-8111-111111111111";
  const docsId = "22222222-2222-4222-8222-222222222223";
  const shortDocs = "22222222";
  const peers = [
    { pid: 1001, project: "/p", title: "Auth", sessionId: authId, status: "idle" },
    { pid: 1002, project: "/p", title: "Docs", sessionId: docsId, status: "idle" },
  ];
  const beforeRoster = { folder: "omp-tabs", tabs: [
    { number: 1, id: authId, pid: 1001, name: "登录鉴权", title: "Auth", serial: 1 },
    { number: 2, id: docsId, pid: 1002, name: "文档", title: "Docs", serial: 2 },
  ] };
  const afterRoster = { folder: "omp-tabs", tabs: [
    { number: 1, id: docsId, pid: 1002, name: "文档", title: "Docs", serial: 2 },
  ] };
  const beforeTargets = buildTargets(peers, "", [], beforeRoster);
  expect(resolveRelayTarget("#1", beforeTargets, { selfPid: 1, roster: beforeRoster }))
    .toMatchObject({ ok: true, target: { pid: 1001, sessionId: authId } });

  // Closing the first tab makes Docs #1; its stable ids still resolve to Docs.
  const afterTargets = buildTargets(peers, "", [], afterRoster);
  expect(resolveRelayTarget("#1", afterTargets, { selfPid: 1, roster: afterRoster }))
    .toMatchObject({ ok: true, target: { pid: 1002, sessionId: docsId } });
  expect(resolveRelayTarget(shortDocs, afterTargets, { selfPid: 1, roster: afterRoster }))
    .toMatchObject({ ok: true, target: { pid: 1002, sessionId: docsId } });
  expect(resolveRelayTarget(docsId, afterTargets, { selfPid: 1, roster: afterRoster }))
    .toMatchObject({ ok: true, target: { pid: 1002, sessionId: docsId } });

  const sent = [];
  const res = await sendSessionMessage({
    target: shortDocs, message: "follow up", peers, roster: afterRoster, selfPid: 1,
    send: async (path, content) => { sent.push([path, content]); return "Delivered."; },
  });
  expect(res.ok).toBe(true);
  expect(res.path).toBe("agent://1002?progress");
  expect(res.target.sessionId).toBe(docsId);
  expect(res.message).toContain("Delivered to 文档");
  expect(res.message).toContain(`sessionId ${docsId}`);
  expect(sent).toEqual([["agent://1002?progress", "follow up"]]);
});

test("session links wake the exact dormant tab and never fall back to names or the parent", async () => {
  const sent = [], woke = [];
  const peers = [{ pid: 2002, sessionId: B, title: `Discuss session://${A}` }];
  const options = {
    selfPid: 1, message: "ping", peers, sessions: [{ id: B, firstMessage: `Discuss session://${A}` }],
    wakeSession: async (id) => { woke.push(id); return true; },
    wakePollMs: 10, wakeTimeoutMs: 100,
    pollPeers: async () => [...peers, { pid: 2001, sessionId: A, title: "Restored" }],
    send: async (path) => { sent.push(path); return "Delivered."; },
  };
  for (const target of [`session://${A}`, "session://2002", "session://#1", "session://"]) {
    const result = await sendSessionMessage({ ...options, target, defaultTarget: "parent",
      routes: { parent: { pid: 2002 }, siblings: [{ name: A, sessionId: B, pid: 2002 }] },
    });
    expect(result.ok).toBe(false);
  }
  expect(woke).toEqual([]);
  expect(sent).toEqual([]);
  const result = await sendSessionMessage({ ...options, target: `session://${A}`,
    roster: { tabs: [{ number: 4, id: A, title: "Restored", dormant: true }] },
  });
  expect(result).toMatchObject({ ok: true, woke: true });
  expect(woke).toEqual([A]);
  expect(sent).toEqual(["agent://2001?progress"]);
});

test("message_session resolves a short stable session id for a closed saved session and wakes it", async () => {
  const closedId = "55555555-5555-4555-8555-555555555555";
  const woke = [];
  const result = await sendSessionMessage({
    target: "55555555", message: "resume work", peers: [],
    sessions: [{ id: closedId, title: "Release checklist" }], selfPid: 1,
    wakeSession: async (id) => { woke.push(id); return true; },
    wakePollMs: 10, wakeTimeoutMs: 100,
    pollPeers: async () => [{ pid: 2001, project: "/p", title: "Release checklist", sessionId: closedId, status: "idle" }],
    send: async () => "Delivered.",
  });
  expect(result.ok).toBe(true);
  expect(result.woke).toBe(true);
  expect(result.path).toBe("agent://2001?progress");
  expect(woke).toEqual([closedId]);
});

test("aside is the default and uses ?progress without advisory wrapping", async () => {
  const fx = targetFixtures();
  const calls = [];
  const result = await sendSessionMessage({
    target: "Memory", message: "进度更新：正在整理快照", targets: fx.targets, selfPid: 1,
    send: async (path, content) => { calls.push([path, content]); return "Delivered to 1001."; },
  });
  expect(result.ok).toBe(true);
  expect(result.mode).toBe("aside");
  expect(result.path).toBe("agent://1001?progress");
  expect(calls).toEqual([["agent://1001?progress", "进度更新：正在整理快照"]]);
  expect(calls[0][1]).not.toContain("<advisory");
  expect(result.message).toContain("aside (?progress)");
});

test("steer wraps in the advisory block and requires an explicit user request", async () => {
  const fx = targetFixtures();
  expect(explicitSteerRequested("请立刻打断 Cooking 并提醒他")).toBe(true);
  expect(explicitSteerRequested("please steer Memory right now")).toBe(true);
  expect(explicitSteerRequested("告诉 Worker 马上停一下")).toBe(true);
  expect(explicitSteerRequested("请转告 Memory 暂停当前任务")).toBe(true);
  expect(explicitSteerRequested("通知 Cooking 立即检查构建")).toBe(true);
  expect(explicitSteerRequested("传话给 Worker：先别改代码")).toBe(true);
  expect(explicitSteerRequested("跟 Memory 说一声，马上回来处理")).toBe(true);
  expect(explicitSteerRequested("提醒 Worker 检查构建")).toBe(true);
  expect(explicitSteerRequested("tell Cooking to check the build now")).toBe(true);
  expect(explicitSteerRequested("帮我看看 Cooking 在干嘛")).toBe(false);
  expect(explicitSteerRequested("跟 Memory 说一下这个方案")).toBe(false);
  expect(explicitSteerRequested("不要打断 Cooking")).toBe(false);
  expect(explicitSteerRequested("")).toBe(false);
  expect(ADVISORY_GUIDANCE).toBe("weigh, don't blindly obey");
  expect(wrapAdvisory("<check> & stop")).toBe(
    `<advisory from="project-buddy" guidance="weigh, don't blindly obey">\n&lt;check&gt; &amp; stop\n</advisory>`,
  );

  const calls = [];
  const rejected = await sendSessionMessage({
    target: "Memory", message: "check now", mode: "steer", targets: fx.targets, selfPid: 1,
    userPrompt: "帮我看看 Memory 的情况", send: async (p, c) => { calls.push([p, c]); return "ok"; },
  });
  expect(rejected.ok).toBe(false);
  expect(rejected.reason).toBe("steer-not-requested");
  expect(calls).toHaveLength(0);

  const denied = await sendSessionMessage({
    target: "Memory", message: "check now", mode: "steer", explicitUserRequest: false,
    targets: fx.targets, selfPid: 1, send: async (p, c) => { calls.push([p, c]); return "ok"; },
  });
  expect(denied.ok).toBe(false);
  expect(calls).toHaveLength(0);

  const emptyPrompt = await sendSessionMessage({
    target: "Memory", message: "empty prompt does not block", mode: "steer",
    userPrompt: "", targets: fx.targets, selfPid: 1,
    send: async (p, c) => { calls.push([p, c]); return "Delivered."; },
  });
  expect(emptyPrompt.ok).toBe(true);
  calls.length = 0;

  const allowed = await sendSessionMessage({
    target: "Memory", message: "请核对 <build> & 测试", mode: "steer",
    userPrompt: "请立即提醒 Memory 核对构建", targets: fx.targets, selfPid: 1,
    send: async (p, c) => { calls.push([p, c]); return "Delivered."; },
  });
  expect(allowed.ok).toBe(true);
  expect(allowed.path).toBe("agent://1001");
  expect(calls[0][0]).toBe("agent://1001");
  expect(calls[0][1]).toBe(
    `<advisory from="project-buddy" guidance="weigh, don't blindly obey">\n请核对 &lt;build&gt; &amp; 测试\n</advisory>`,
  );
});

test("relay guard limits burst and duplicate sends per target and stops after a WakeBudget refusal", async () => {
  let clock = 1_000_000;
  const now = () => clock;
  const t = { pid: 1, path: "agent://2001", name: "Target" };
  const guard = createRelayGuard({ maxPerTarget: 2, windowMs: 60_000, now });
  expect(guard.admit(t, "first").allowed).toBe(true);
  expect(guard.admit(t, "first").reason).toBe("duplicate");
  expect(guard.admit(t, "second").allowed).toBe(true);
  const limited = guard.admit(t, "third");
  expect(limited.allowed).toBe(false);
  expect(limited.reason).toBe("rate-limit");
  expect(limited.message).toContain("Restricted");
  expect(limited.message).toContain("Stop retrying");
  clock += 60_001;
  expect(guard.admit(t, "fourth").allowed).toBe(true);

  const calls = [];
  const guarded = createRelayGuard({ maxPerTarget: 2, windowMs: 60_000, now });
  for (const message of ["a", "b", "c"]) {
    const res = await sendSessionMessage({
      target: "Memory", message, targets: targetFixtures().targets, selfPid: 1, guard: guarded,
      send: async (path, content) => { calls.push([path, content]); return "ok"; },
    });
    if (message === "c") {
      expect(res.ok).toBe(false);
      expect(res.reason).toBe("rate-limit");
    } else expect(res.ok).toBe(true);
  }
  expect(calls).toHaveLength(2);

  clock = 5_000_000;
  let attempts = 0;
  let refuse = true;
  const wakeGuard = createRelayGuard({ maxPerTarget: 5, windowMs: 60_000, now });
  const send = async () => {
    attempts++;
    if (refuse) throw Error("Refused: instance 1002 accepts at most 20 messages per 10 minutes from one peer until its user types.");
    return "ok";
  };
  const fx = targetFixtures();
  const refused = await sendSessionMessage({ target: "Cooking", message: "wake 1", targets: fx.targets, selfPid: 1, guard: wakeGuard, send });
  expect(refused.ok).toBe(false);
  expect(refused.reason).toBe("wake-budget");
  expect(refused.message).toContain("Restricted");
  expect(refused.message).toContain("WakeBudget");
  expect(refused.message).toContain("Stop retrying");
  expect(attempts).toBe(1);
  expect(wakeGuard.isBlocked(fx.targets.find((x) => x.pid === 1002))).toBe(true);

  const afterBlock = await sendSessionMessage({ target: "Cooking", message: "wake 2", targets: fx.targets, selfPid: 1, guard: wakeGuard, send });
  expect(afterBlock.ok).toBe(false);
  expect(afterBlock.reason).toBe("wake-budget");
  expect(attempts).toBe(1);
  clock += 60_001;
  refuse = false;
  const recovered = await sendSessionMessage({ target: "Cooking", message: "wake 3", targets: fx.targets, selfPid: 1, guard: wakeGuard, send });
  expect(recovered.ok).toBe(true);
  expect(attempts).toBe(2);
});

test("message_session tool registers only for Buddy sessions and respects explicit steer prompts", async () => {
  const fx = targetFixtures();
  const normal = fakePi();
  expect(installBuddyRelay(normal.pi, { env: { OMP_TABS_BUDDY: "0" }, peers: fx.peers })).toBe(false);
  expect(normal.tools.size).toBe(0);

  const buddy = fakePi();
  const calls = [];
  expect(installBuddyRelay(buddy.pi, {
    env: { OMP_TABS_BUDDY: "1" }, peers: fx.peers, selfPid: 1, sessionDir: fx.sessionDir,
    send: async (path, content) => { calls.push([path, content]); return "Delivered."; },
  })).toBe(true);
  const tool = buddy.tools.get("message_session");
  expect(tool.description).toContain("aside");
  expect(tool.description).toContain("ONLY when the user explicitly asks");
  expect(tool.description).toContain("WakeBudget");
  expect(tool.description).toContain("Prefer stable targets");
  expect(tool.description).toContain("renumbers when tabs close");
  expect(tool.parameters.fields.target.description).toContain("Stable target");
  expect(tool.parameters.fields.target.description).toContain("renumbers when tabs close");
  const ctx = {
    sessionManager: {
      getSessionDir: () => fx.sessionDir, getSessionId: () => A,
      getBranch: () => [{ type: "message", message: { role: "user", content: "帮我看看 Memory 的情况" } }],
    },
  };

  const aside = await tool.execute("id", { target: "Memory", message: "aside hi" }, undefined, undefined, ctx);
  expect(aside.content[0].text).toContain("Delivered to Memory design");
  expect(calls.at(-1)).toEqual(["agent://1001?progress", "aside hi"]);

  const rejected = await tool.execute("id", { target: "Memory", message: "steer no", mode: "steer" }, undefined, undefined, ctx);
  expect(rejected.details.ok).toBe(false);
  expect(rejected.details.reason).toBe("steer-not-requested");
  expect(calls).toHaveLength(1);

  for (const fn of buddy.handlers.get("before_agent_start") ?? []) {
    fn({ prompt: "请立刻提醒 Memory 检查构建" }, ctx);
  }
  const steer = await tool.execute("id", { target: "Memory", message: "steer yes", mode: "steer" }, undefined, undefined, ctx);
  expect(steer.details.ok).toBe(true);
  expect(calls.at(-1)[0]).toBe("agent://1001");
  expect(calls.at(-1)[1]).toContain('<advisory from="project-buddy" guidance="weigh, don\'t blindly obey">');
});

const CREATE_UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const CREATE_MODEL = "local-fixture/worker";
const writeModelReport = (work, serial, sessionId, extra = {}) => {
  writeFileSync(join(work, `${serial}.close.model`), JSON.stringify({
    v: 1, sessionId, model: CREATE_MODEL, fallback: false, ...extra,
  }));
};
function createRequestFiles(channel) {
  const work = dirname(channel);
  const base = basename(channel) + ".buddy";
  if (!existsSync(work)) return [];
  return readdirSync(work)
    .filter((name) => name === base || (name.startsWith(base + ".") && CREATE_UUID_RE.test(name.slice(base.length + 1))))
    .sort()
    .map((name) => join(work, name));
}
function readCreateRequest(channel) {
  const file = createRequestFiles(channel)[0];
  if (!file) throw new Error(`create_session request missing for ${channel}`);
  return JSON.parse(readFileSync(file, "utf8"));
}
function drainCreateRequests(channel) {
  const work = dirname(channel);
  const base = basename(channel) + ".buddy";
  const drained = [];
  for (const name of readdirSync(work)) {
    if (name !== base && !(name.startsWith(base + ".") && CREATE_UUID_RE.test(name.slice(base.length + 1)))) continue;
    const file = join(work, name);
    let req;
    try {
      req = JSON.parse(readFileSync(file, "utf8"));
      if (req?.action !== "create-session") continue;
      unlinkSync(file);
    } catch {
      continue;
    }
    drained.push(req);
  }
  return drained;
}

test("create_session registers only for Buddy sessions with a required model and optional name/prompt schema", () => {
  const normal = fakePi();
  expect(installCreateSession(normal.pi, { env: { OMP_TABS_BUDDY: "0" }, channel: "/tmp/unused" })).toBe(false);
  expect(normal.tools.size).toBe(0);

  const buddy = fakePi();
  expect(installCreateSession(buddy.pi, { env: { OMP_TABS_BUDDY: "1" }, channel: "" })).toBe(true);
  const tool = buddy.tools.get("create_session");
  expect(tool.loadMode).toBe("essential");
  expect(tool.parameters.fields.model.optional).toBeUndefined();
  expect(tool.parameters.fields.reasoning_effort.optional).toBe(true);
  expect(tool.parameters.fields.name.optional).toBe(true);
  expect(tool.parameters.fields.prompt.optional).toBe(true);
  expect(tool.description).toContain("background");
  expect(tool.description).toContain("provider/model-id");
  expect(tool.description).toContain("reasoning_effort");
  expect(tool.description).toContain("low-cost");
  expect(tool.description).toContain("never inherits Buddy's model");
  expect(tool.description).toContain("message_session");
});

test("create_session writes an atomic per-request buddy file with UUID and returns created tab details", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const fake = fakePi();
  let seenRequest;
  let polls = 0;
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" },
    channel, sessionDir: work, selfPid: 10,
    createPollMs: 10, createTimeoutMs: 200,
    listPeers: async () => {
      polls++;
      const req = readCreateRequest(channel);
      seenRequest = req;
      writeFileSync(join(work, "roster.json"), JSON.stringify({
        v: 1,
        tabs: [{ number: 3, id: req.id, name: "Review helper", title: "", pid: 5101, buddy: false, dormant: false, serial: 2 }],
      }));
      writeModelReport(work, 2, req.id);
      if (polls < 2) return [];
      return [{ pid: 5101, project: work, title: "Review helper", sessionId: req.id, status: "idle" }];
    },
  });
  const res = await fake.tools.get("create_session").execute(
    "id", { name: "Review helper", model: CREATE_MODEL }, undefined, undefined, { sessionManager: { getSessionDir: () => work } },
  );
  expect(polls).toBeGreaterThanOrEqual(1);
  expect(createRequestFiles(channel)).toEqual([channel + ".buddy." + seenRequest.id]);
  expect(existsSync(channel + ".buddy")).toBe(false);
  expect(existsSync(channel + ".buddy." + seenRequest.id + ".tmp")).toBe(false);
  expect(seenRequest).toEqual({ action: "create-session", id: seenRequest.id, name: "Review helper", model: CREATE_MODEL });
  expect(res.details.requestedModel).toBe(CREATE_MODEL);
  expect(res.details.actualModel).toBe(CREATE_MODEL);
  expect(res.details.fallback).toBe(false);
  expect(seenRequest.id).toMatch(CREATE_UUID_RE);
  expect(res.details.ok).toBe(true);
  expect(res.details.created).toBe(true);
  expect(res.details.sessionId).toBe(seenRequest.id);
  expect(res.details.pid).toBe(5101);
  expect(res.details.name).toBe("Review helper");
  expect(res.details.tabNumber).toBe(3);
  expect(res.details.promptDelivered).toBeUndefined();
  expect(res.content[0].text).toContain(seenRequest.id);
  expect(res.content[0].text).toContain("5101");
  expect(res.content[0].text).toContain("Review helper");
  expect(res.content[0].text).toContain("message_session");
});

test("concurrent create_session calls each create and deliver their own tab", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const fake = fakePi();
  const tabs = new Map();
  const delivered = [];
  const pumpLauncher = () => {
    for (const req of drainCreateRequests(channel)) {
      const serial = tabs.size + 2;
      const pid = 8100 + serial;
      const tab = {
        number: serial, id: req.id, name: req.name || "", title: "", pid, buddy: false, dormant: false, serial,
      };
      tabs.set(req.id, tab);
      writeFileSync(join(work, "roster.json"), JSON.stringify({ v: 1, folder: "omp-tabs", tabs: [...tabs.values()] }));
      writeFileSync(join(work, `${serial}.close.model`), JSON.stringify({
        v: 1, sessionId: req.id, model: req.model, fallback: false, thinkingLevel: req.reasoning_effort || "",
      }));
    }
  };
  let waiting = [];
  let pumped = false;
  // Model the launcher's first poll landing after both concurrent callers
  // have published. Under a single-slot .buddy file this drains only one request.
  const waitForLauncherPoll = () => {
    if (pumped) return Promise.resolve();
    const { promise, resolve } = Promise.withResolvers();
    waiting.push(resolve);
    if (waiting.length >= 2) {
      pumped = true;
      pumpLauncher();
      const done = waiting;
      waiting = [];
      for (const fn of done) fn();
    }
    return promise;
  };
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" },
    channel, controlDir: work, sessionDir: work, selfPid: 1,
    createPollMs: 10, createTimeoutMs: 120,
    listPeers: async () => {
      await waitForLauncherPoll();
      return [...tabs.values()].map((tab) => ({
        pid: tab.pid, project: work, title: tab.name, sessionId: tab.id, status: "idle",
      }));
    },
    send: async (path, content) => {
      delivered.push([path, content]);
      return "Delivered.";
    },
  });
  const tool = fake.tools.get("create_session");
  const ctx = { sessionManager: { getSessionDir: () => work } };
  const [alpha, beta] = await Promise.all([
    tool.execute(
      "alpha-call",
      { name: "并行甲", model: "local-fixture/alpha", reasoning_effort: "low", prompt: "TASK_ALPHA" },
      undefined, undefined, ctx,
    ),
    tool.execute(
      "beta-call",
      { name: "并行乙", model: "local-fixture/beta", reasoning_effort: "max", prompt: "TASK_BETA" },
      undefined, undefined, ctx,
    ),
  ]);
  expect(tabs.size).toBe(2);
  expect(alpha.details.ok).toBe(true);
  expect(beta.details.ok).toBe(true);
  expect(alpha.details.sessionId).not.toBe(beta.details.sessionId);
  expect(alpha.details).toMatchObject({
    name: "并行甲", requestedModel: "local-fixture/alpha", actualModel: "local-fixture/alpha",
    reasoningEffort: "low", thinkingLevel: "low", promptDelivered: true,
  });
  expect(beta.details).toMatchObject({
    name: "并行乙", requestedModel: "local-fixture/beta", actualModel: "local-fixture/beta",
    reasoningEffort: "max", thinkingLevel: "max", promptDelivered: true,
  });
  const alphaTab = tabs.get(alpha.details.sessionId);
  const betaTab = tabs.get(beta.details.sessionId);
  expect(alphaTab.name).toBe("并行甲");
  expect(betaTab.name).toBe("并行乙");
  expect(delivered).toHaveLength(2);
  expect(delivered).toContainEqual([`agent://${alphaTab.pid}?progress`, "TASK_ALPHA"]);
  expect(delivered).toContainEqual([`agent://${betaTab.pid}?progress`, "TASK_BETA"]);
  expect(createRequestFiles(channel)).toHaveLength(0);
});

test("create_session waits for a delayed peer and delivers prompt as an aside to its path", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const fake = fakePi();
  const calls = [];
  let polls = 0;
  let requestId = "";
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1" },
    channel, sessionDir: work, selfPid: 20,
    createPollMs: 10, createTimeoutMs: 200,
    listPeers: async () => {
      polls++;
      const req = readCreateRequest(channel);
      requestId = req.id;
      writeModelReport(work, 2, req.id);
      const self = { pid: 20, project: work, title: "self", sessionId: "99999999-9999-4999-8999-999999999999", status: "idle" };
      if (polls < 3) return [self];
      return [self, { pid: 6101, project: work, title: "Clean task", sessionId: req.id, status: "idle" }];
    },
    send: async (path, content) => { calls.push([path, content]); return "Delivered."; },
  });
  const res = await fake.tools.get("create_session").execute(
    "id", { prompt: "  Fix the failing test  ", model: CREATE_MODEL }, undefined, undefined, { sessionManager: { getSessionDir: () => work } },
  );
  expect(polls).toBeGreaterThanOrEqual(3);
  expect(res.details.ok).toBe(true);
  expect(res.details.created).toBe(true);
  expect(res.details.promptDelivered).toBe(true);
  expect(res.details.sessionId).toBe(requestId);
  expect(res.details.pid).toBe(6101);
  expect(res.details.path).toBe("agent://6101?progress");
  expect(res.details.requestedModel).toBe(CREATE_MODEL);
  expect(res.details.actualModel).toBe(CREATE_MODEL);
  expect(calls).toEqual([["agent://6101?progress", "Fix the failing test"]]);
  expect(readCreateRequest(channel)).toEqual({ action: "create-session", id: requestId, model: CREATE_MODEL });
  expect(res.content[0].text).toContain("prompt");
  expect(res.content[0].text).toContain(requestId);
  expect(res.content[0].text).toContain(CREATE_MODEL);
});

test("create_session handles missing channel, peer timeout, and delivery failure/timeout after creation", async () => {
  // Missing channel: explicit failure and nothing written.
  const noChannel = fakePi();
  expect(installCreateSession(noChannel.pi, { env: { OMP_TABS_BUDDY: "1" }, channel: "", listPeers: async () => [] })).toBe(true);
  const missing = await noChannel.tools.get("create_session").execute("x", { name: "N", model: CREATE_MODEL }, undefined, undefined, {});
  expect(missing.details.ok).toBe(false);
  expect(missing.details.reason).toBe("channel-missing");
  expect(missing.details.sessionId).toBeUndefined();
  expect(missing.content[0].text).toContain("channel");

  // Peer never joins AgentMesh.
  const work1 = dir();
  const channel1 = join(work1, "1.close");
  const timers = fakePi();
  installCreateSession(timers.pi, {
    env: { OMP_TABS_BUDDY: "1" }, channel: channel1, sessionDir: work1, selfPid: 1,
    createPollMs: 10, createTimeoutMs: 30, listPeers: async () => [],
  });
  const timedOut = await timers.tools.get("create_session").execute("x", { model: CREATE_MODEL }, undefined, undefined, {});
  expect(timedOut.details.ok).toBe(false);
  expect(timedOut.details.reason).toBe("create-timeout");
  expect(timedOut.details.created).toBe(false);
  expect(timedOut.details.sessionId).toMatch(CREATE_UUID_RE);
  expect(timedOut.content[0].text).toContain(timedOut.details.sessionId);
  expect(timedOut.content[0].text.toLowerCase()).toContain("do not retry blindly");

  // Tab created, then delivery throws.
  const work2 = dir();
  const channel2 = join(work2, "1.close");
  const failing = fakePi();
  let requestId2 = "";
  installCreateSession(failing.pi, {
    env: { OMP_TABS_BUDDY: "1" }, channel: channel2, sessionDir: work2, selfPid: 1,
    createPollMs: 10, createTimeoutMs: 100,
    listPeers: async () => {
      const req = readCreateRequest(channel2);
      requestId2 = req.id;
      writeModelReport(work2, 2, req.id);
      return [{ pid: 7001, project: work2, title: "Task", sessionId: req.id, status: "idle" }];
    },
    send: async () => { throw Error("socket lost"); },
  });
  const failed = await failing.tools.get("create_session").execute("x", { prompt: "Do the task", model: CREATE_MODEL }, undefined, undefined, {});
  expect(failed.details.ok).toBe(false);
  expect(failed.details.created).toBe(true);
  expect(failed.details.sessionId).toBe(requestId2);
  expect(failed.details.pid).toBe(7001);
  expect(failed.details.reason).toBe("delivery-failed");
  expect(failed.content[0].text).toContain(requestId2);
  expect(failed.content[0].text).toContain("7001");
  expect(failed.content[0].text).toContain("message_session");
  expect(failed.content[0].text.toLowerCase()).toContain("do not call create_session again");
  expect(failed.content[0].text).toContain("socket lost");

  // Tab created, then delivery hangs past its timeout.
  const work3 = dir();
  const channel3 = join(work3, "1.close");
  const hanging = fakePi();
  let requestId3 = "";
  installCreateSession(hanging.pi, {
    env: { OMP_TABS_BUDDY: "1" }, channel: channel3, sessionDir: work3, selfPid: 1,
    createPollMs: 10, createTimeoutMs: 100, deliveryTimeoutMs: 20,
    listPeers: async () => {
      const req = readCreateRequest(channel3);
      requestId3 = req.id;
      writeModelReport(work3, 2, req.id);
      return [{ pid: 7101, project: work3, title: "Hang", sessionId: req.id, status: "idle" }];
    },
    send: () => new Promise(() => {}),
  });
  const deliveryTimeout = await hanging.tools.get("create_session").execute("x", { prompt: "Hang", model: CREATE_MODEL }, undefined, undefined, {});
  expect(deliveryTimeout.details.ok).toBe(false);
  expect(deliveryTimeout.details.created).toBe(true);
  expect(deliveryTimeout.details.reason).toBe("delivery-timeout");
  expect(deliveryTimeout.details.sessionId).toBe(requestId3);
  expect(deliveryTimeout.details.pid).toBe(7101);
  expect(deliveryTimeout.content[0].text).toContain(requestId3);
  expect(deliveryTimeout.content[0].text).toContain("7101");
  expect(deliveryTimeout.content[0].text).toContain("message_session");
  expect(deliveryTimeout.content[0].text.toLowerCase()).toContain("do not call create_session again");
});

test("message_session refuses to wake a live window tab when AgentMesh peers are missing", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const buddyId = "00000000-0000-4000-8000-000000000001";
  const liveId = "8570e92d-3466-472e-b740-c73d811e3e27";
  const roster = {
    folder: "omp-tabs",
    tabs: [
      { number: 0, id: buddyId, pid: 9100, name: "Buddy", buddy: true, serial: 1 },
      { number: 2, id: liveId, pid: 9101, name: "实现", title: "Implementation", serial: 3 },
    ],
  };
  let wakes = 0;
  const sends = [];
  const res = await sendSessionMessage({
    target: liveId,
    message: "aside ping",
    roster,
    channel,
    sessions: [{ id: liveId, title: "Implementation" }],
    selfPid: 9100,
    excludeSessionId: buddyId,
    wakeSession: async () => { wakes++; return true; },
    wakePollMs: 10,
    wakeTimeoutMs: 30,
    env: { OMP_TABS_LANG: "zh" },
    send: async (path, content) => { sends.push([path, content]); return "Delivered."; },
  });
  expect(res.ok).toBe(false);
  expect(res.reason).toBe("mesh-unreachable");
  expect(res.sessionId).toBe(liveId);
  expect(res.message).toContain("窗口中运行");
  expect(res.message).toContain("消息网络");
  expect(res.message).toContain("不可达");
  expect(wakes).toBe(0);
  expect(sends).toHaveLength(0);
  expect(existsSync(channel + ".open")).toBe(false);

  const byNumber = await sendSessionMessage({
    target: "#2",
    message: "ping #2",
    roster,
    channel,
    selfPid: 9100,
    excludeSessionId: buddyId,
    wakeSession: async () => { wakes++; return true; },
    env: { OMP_TABS_LANG: "zh" },
    send: async (path, content) => { sends.push([path, content]); return "Delivered."; },
  });
  expect(byNumber.ok).toBe(false);
  expect(byNumber.reason).toBe("mesh-unreachable");
  expect(wakes).toBe(0);
  expect(sends).toHaveLength(0);
  expect(existsSync(channel + ".open")).toBe(false);
});

test("create_session trusts a live launcher roster entry when peers stay empty", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const fake = fakePi();
  let requestId = "";
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel,
    sessionDir: work,
    selfPid: 1,
    createPollMs: 10,
    createTimeoutMs: 80,
    listPeers: async () => {
      if (!createRequestFiles(channel).length) return [];
      const req = readCreateRequest(channel);
      requestId = req.id;
      writeFileSync(join(work, "roster.json"), JSON.stringify({
        v: 1,
        folder: "omp-tabs",
        tabs: [{ number: 4, id: req.id, pid: 4242, name: "新任务", title: "", serial: 5 }],
      }));
      writeModelReport(work, 5, req.id);
      return [];
    },
  });
  const noPrompt = await fake.tools.get("create_session").execute(
    "id", { name: "新任务", model: CREATE_MODEL }, undefined, undefined, { sessionManager: { getSessionDir: () => work } },
  );
  expect(noPrompt.details.ok).toBe(true);
  expect(noPrompt.details.created).toBe(true);
  expect(noPrompt.details.sessionId).toBe(requestId);
  expect(noPrompt.details.pid).toBe(4242);
  expect(noPrompt.details.name).toBe("新任务");
  expect(noPrompt.details.tabNumber).toBe(4);
  expect(noPrompt.content[0].text).toContain("已创建");
  expect(noPrompt.content[0].text).toContain("后台标签");
  expect(noPrompt.content[0].text).toContain(requestId);
  expect(noPrompt.content[0].text).toContain("4242");
  expect(noPrompt.content[0].text).toContain("message_session");

  // Prompt delivery cannot reach AgentMesh: still report created:true and
  // direct the model to retry via message_session, never create a duplicate.
  const work2 = dir();
  const channel2 = join(work2, "1.close");
  const fake2 = fakePi();
  let requestId2 = "";
  installCreateSession(fake2.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel: channel2,
    sessionDir: work2,
    selfPid: 1,
    createPollMs: 10,
    createTimeoutMs: 40,
    listPeers: async () => {
      if (!createRequestFiles(channel2).length) return [];
      const req = readCreateRequest(channel2);
      requestId2 = req.id;
      writeFileSync(join(work2, "roster.json"), JSON.stringify({
        v: 1,
        folder: "omp-tabs",
        tabs: [{ number: 6, id: req.id, pid: 5252, name: "构建修复", title: "", serial: 7 }],
      }));
      writeModelReport(work2, 7, req.id);
      return [];
    },
  });
  const failed = await fake2.tools.get("create_session").execute(
    "id", { prompt: "修复构建", model: CREATE_MODEL }, undefined, undefined, { sessionManager: { getSessionDir: () => work2 } },
  );
  expect(failed.details.ok).toBe(false);
  expect(failed.details.created).toBe(true);
  expect(failed.details.reason).toBe("delivery-failed");
  expect(failed.details.deliveryReason).toBe("mesh-unreachable");
  expect(failed.details.sessionId).toBe(requestId2);
  expect(failed.details.pid).toBe(5252);
  expect(failed.details.tabNumber).toBe(6);
  const text = failed.content[0].text;
  expect(text).toContain("标签已创建");
  expect(text).toContain(requestId2);
  expect(text).toContain("5252");
  expect(text).toContain("message_session");
  expect(text).toContain("请勿再次调用 create_session");
});

test("steer prompt capture survives missing before_agent_start.prompt, message events and branch fallback", async () => {
  const fx = targetFixtures();
  const makeRelay = () => {
    const fake = fakePi();
    const calls = [];
    installBuddyRelay(fake.pi, {
      env: { OMP_TABS_BUDDY: "1" }, peers: fx.peers, selfPid: 1, sessionDir: fx.sessionDir,
      send: async (path, content) => { calls.push([path, content]); return "Delivered."; },
    });
    return { ...fake, calls, tool: fake.tools.get("message_session") };
  };
  const fire = (fake, name, ev, ctx) => {
    for (const fn of fake.handlers.get(name) ?? []) fn(ev, ctx);
  };

  // OMP omitted ev.prompt and no prompt can be recovered: steer must not be falsely locked.
  const noPrompt = makeRelay();
  const bareCtx = { sessionManager: { getSessionDir: () => fx.sessionDir, getBranch: () => [] } };
  fire(noPrompt, "before_agent_start", {}, bareCtx);
  const free = await noPrompt.tool.execute("id", { target: "Memory", message: "free steer", mode: "steer" }, undefined, undefined, bareCtx);
  expect(free.details.ok).toBe(true);
  expect(noPrompt.calls.at(-1)[0]).toBe("agent://1001");

  // Recover the latest real user message from message_start / message_end.
  const messageDriven = makeRelay();
  const ctxWithBranch = (branch) => ({ sessionManager: { getSessionDir: () => fx.sessionDir, getBranch: () => branch } });
  fire(messageDriven, "before_agent_start", {}, ctxWithBranch([]));
  fire(messageDriven, "message_start", { message: { role: "user", content: [{ type: "text", text: "告诉 Worker 马上停一下" }] } }, ctxWithBranch([]));
  const viaMessage = await messageDriven.tool.execute("id", { target: "Memory", message: "via message", mode: "steer" }, undefined, undefined, ctxWithBranch([]));
  expect(viaMessage.details.ok).toBe(true);
  // Assistant messages and agent-injected user rows must not overwrite the human prompt.
  fire(messageDriven, "message_end", { message: { role: "assistant", content: "帮我看看" } }, ctxWithBranch([]));
  fire(messageDriven, "message_end", { message: { role: "user", parentIrc: { body: "peer" }, content: "帮我看看" } }, ctxWithBranch([]));
  const kept = await messageDriven.tool.execute("id", { target: "Memory", message: "kept", mode: "steer" }, undefined, undefined, ctxWithBranch([]));
  expect(kept.details.ok).toBe(true);
  // A new, non-explicit human prompt replaces it.
  fire(messageDriven, "message_end", { message: { role: "user", content: "帮我看看 Cooking 在干嘛" } }, ctxWithBranch([]));
  const blocked = await messageDriven.tool.execute("id", { target: "Memory", message: "blocked", mode: "steer" }, undefined, undefined, ctxWithBranch([]));
  expect(blocked.details.ok).toBe(false);
  expect(blocked.details.reason).toBe("steer-not-requested");

  // Branch fallback: the latest real user message decides.
  const branchRelay = makeRelay();
  const explicitBranch = ctxWithBranch([
    { type: "message", message: { role: "user", content: "请转告 Memory 立即检查构建" } },
    { type: "message", message: { role: "assistant", content: "好的" } },
  ]);
  const viaBranch = await branchRelay.tool.execute("id", { target: "Memory", message: "branch yes", mode: "steer" }, undefined, undefined, explicitBranch);
  expect(viaBranch.details.ok).toBe(true);
  const implicitBranch = ctxWithBranch([
    { type: "message", message: { role: "user", content: "请转告 Memory 立即检查构建" } },
    { type: "message", message: { role: "user", parentIrc: { body: "peer" }, content: "马上打断" } },
    { type: "message", message: { role: "user", content: "帮我看看 Cooking 在干嘛" } },
  ]);
  const viaBranchBlocked = await branchRelay.tool.execute("id", { target: "Memory", message: "branch no", mode: "steer" }, undefined, undefined, implicitBranch);
  expect(viaBranchBlocked.details.ok).toBe(false);
  expect(viaBranchBlocked.details.reason).toBe("steer-not-requested");
});

test("wakes dormant/closed saved sessions in background, refuses ambiguous targets, and handles timeout/scope=all", async () => {
  const fx = targetFixtures();
  const D = "55555555-5555-4555-8555-555555555555";
  const E = "66666666-6666-4666-8666-666666666666";
  const saved = [
    { id: D, title: "Release checklist" },
    { id: E, title: "Release notes" },
  ];
  const channel = join(fx.sessionDir, "tab.close");
  expect(publishOpenSession(channel, D, true)).toBe(true);
  expect(JSON.parse(readFileSync(channel + ".open", "utf8"))).toEqual({ id: D, background: true });
  rmSync(channel + ".open");

  // Ambiguous saved session: neither woken nor sent.
  let wokeIds = [];
  let sentCalls = [];
  const ambig = await sendSessionMessage({
    target: "Release", message: "hi", peers: fx.peers, sessions: saved, selfPid: 1,
    wakeSession: async (id) => { wokeIds.push(id); return true; },
    send: async (p, c) => { sentCalls.push([p, c]); return "ok"; },
  });
  expect(ambig.ok).toBe(false);
  expect(ambig.reason).toBe("ambiguous");
  expect(wokeIds).toEqual([]);
  expect(sentCalls).toEqual([]);

  // Exact saved match: wake in background, poll until peer appears, deliver aside.
  let pollCount = 0;
  const woke = await sendSessionMessage({
    target: "Release checklist", message: "check v1.12", peers: fx.peers, sessions: saved, selfPid: 1,
    channel, wakePollMs: 10, wakeTimeoutMs: 200,
    pollPeers: async () => {
      pollCount++;
      if (pollCount >= 2) return [...fx.peers, { pid: 2099, project: "/p", title: "Release checklist", sessionId: D, status: "idle" }];
      return fx.peers;
    },
    send: async (p, c) => { sentCalls.push([p, c]); return "Delivered."; },
  });
  expect(woke.ok).toBe(true);
  expect(woke.woke).toBe(true);
  expect(woke.path).toBe("agent://2099?progress");
  expect(woke.message).toContain("Woke Release checklist in background");
  expect(JSON.parse(readFileSync(channel + ".open", "utf8"))).toEqual({ id: D, background: true });
  expect(existsSync(channel + ".open.tmp")).toBe(false);

  // Wake timeout reports cleanly.
  const timedOut = await sendSessionMessage({
    target: "Release notes", message: "ping", peers: fx.peers, sessions: saved, selfPid: 1,
    wakeSession: async () => true, wakePollMs: 10, wakeTimeoutMs: 40,
    pollPeers: async () => fx.peers,
    send: async () => "ok",
  });
  expect(timedOut.ok).toBe(false);
  expect(timedOut.reason).toBe("wake-timeout");

  // scope="all" forwards allProjects=true to listPeers.
  const scopes = [];
  const fake = fakePi();
  installBuddyRelay(fake.pi, {
    env: { OMP_TABS_BUDDY: "1" }, selfPid: 1, sessionDir: fx.sessionDir,
    listPeers: async (_c, _s, opts) => { scopes.push(opts); return [{ pid: 3001, project: "/other", title: "Other proj", sessionId: D, status: "idle" }]; },
    send: async () => "Delivered.",
  });
  const resAll = await fake.tools.get("message_session").execute("id", { target: "Other proj", message: "hi", scope: "all" }, undefined, undefined, { sessionManager: { getSessionDir: () => fx.sessionDir } });
  expect(resAll.details.ok).toBe(true);
  expect(scopes[0]).toEqual({ allProjects: true });
});

test("installSessionRelay main role uses unified message_session with default aside, direct steer and auto-wake", async () => {
  const fx = targetFixtures();
  const D = "77777777-7777-4777-8777-777777777777";
  const saved = [{ id: D, title: "Background note" }];
  const channel = join(fx.sessionDir, "main.close");
  const calls = [];
  const scopes = [];
  const fake = fakePi();
  expect(installSessionRelay(fake.pi, {
    role: "main", env: { OMP_TABS_LANG: "en" }, channel, selfPid: 1, sessionDir: fx.sessionDir,
    sessions: saved, wakePollMs: 10, wakeTimeoutMs: 200,
    listPeers: async (_c, _s, opts) => {
      scopes.push(opts);
      return [...fx.peers, { pid: 3100, project: "/p", title: "Background note", sessionId: D, status: "idle" }];
    },
    send: async (p, c) => { calls.push([p, c]); return "Delivered."; },
  })).toBe(true);
  const tool = fake.tools.get("message_session");
  expect(tool).toBeTruthy();

  // Default mode is aside (?progress).
  const aside = await tool.execute("m1", { target: "Memory", message: "status note" }, undefined, undefined, { sessionManager: { getSessionDir: () => fx.sessionDir } });
  expect(aside.details.ok).toBe(true);
  expect(calls.at(-1)).toEqual(["agent://1001?progress", "status note"]);

  // Main role steer skips Buddy's <advisory> wrapper and user-prompt gate.
  const steer = await tool.execute("m2", { target: "Memory", message: "check now", mode: "steer" }, undefined, undefined, { sessionManager: { getSessionDir: () => fx.sessionDir } });
  expect(steer.details.ok).toBe(true);
  expect(calls.at(-1)).toEqual(["agent://1001", "check now"]);
  expect(calls.at(-1)[1]).not.toContain("<advisory");

  // scope="all" forwards allProjects=true.
  const cross = await tool.execute("m3", { target: "Background note", message: "cross hi", scope: "all" }, undefined, undefined, { sessionManager: { getSessionDir: () => fx.sessionDir } });
  expect(cross.details.ok).toBe(true);
  expect(scopes.at(-1)).toEqual({ allProjects: true });

  // Auto-wake kicks in when target is saved but not in live peers.
  const wakeFake = fakePi();
  let polls = 0;
  const wakeCalls = [];
  installSessionRelay(wakeFake.pi, {
    role: "main", env: { OMP_TABS_LANG: "en" }, channel, selfPid: 1, sessionDir: fx.sessionDir,
    peers: fx.peers, sessions: saved, wakePollMs: 10, wakeTimeoutMs: 200,
    pollPeers: async () => (++polls >= 2 ? [...fx.peers, { pid: 3200, project: "/p", title: "Background note", sessionId: D, status: "idle" }] : fx.peers),
    send: async (p, c) => { wakeCalls.push([p, c]); return "Delivered."; },
  });
  const woken = await wakeFake.tools.get("message_session").execute("m4", { target: "Background note", message: "wake up" }, undefined, undefined, { sessionManager: { getSessionDir: () => fx.sessionDir } });
  expect(woken.details.ok).toBe(true);
  expect(woken.details.woke).toBe(true);
  expect(wakeCalls.at(-1)).toEqual(["agent://3200?progress", "wake up"]);
});

test("installSessionRelay child role defaults to parent, supports routes fallback and crossInstance=false", async () => {
  const fx = targetFixtures();
  const routes = {
    crossInstance: true,
    parent: { name: "main", pid: 9001, sessionId: A },
    siblings: [{ name: "Tester", subId: "s2", pid: 9002, sessionId: B }],
  };
  const sent = [];
  const parentHits = [];
  const fake = fakePi();
  let fallbackCalls = 0;
  let failParent = false;
  installSessionRelay(fake.pi, {
    role: "child", env: { OMP_TABS_LANG: "en" }, getRoutes: () => routes, peers: [],
    send: async (p, c) => {
      if (failParent && p.startsWith("agent://9001")) throw Error("socket lost");
      sent.push([p, c]);
      return "Delivered.";
    },
    sendFallback: async (msg) => { fallbackCalls++; return { content: [{ type: "text", text: `fallback:${msg}` }] }; },
    onParentIrcSent: (info) => parentHits.push(info.path),
  });
  const tool = fake.tools.get("message_session");

  const toParent = await tool.execute("c1", { message: "hello parent" }, undefined, undefined, {});
  expect(toParent.details.ok).toBe(true);
  expect(sent.at(-1)).toEqual(["agent://9001?progress", "hello parent"]);
  expect(parentHits).toEqual(["agent://9001?progress"]);

  const steerSibling = await tool.execute("c2", { target: "Tester", message: "ping", mode: "steer" }, undefined, undefined, {});
  expect(steerSibling.details.ok).toBe(true);
  expect(sent.at(-1)).toEqual(["agent://9002", "ping"]);

  failParent = true;
  const recovered = await tool.execute("c3", { message: "via fallback" }, undefined, undefined, {});
  expect(recovered.details.ok).toBe(true);
  expect(recovered.details.fallback).toBe(true);
  expect(fallbackCalls).toBe(1);

  routes.crossInstance = false;
  const offline = await tool.execute("c4", { message: "offline parent" }, undefined, undefined, {});
  expect(offline.details.ok).toBe(true);
  expect(offline.details.fallback).toBe(true);
  expect(fallbackCalls).toBe(2);

  const blockedSibling = await tool.execute("c5", { target: "Tester", message: "no" }, undefined, undefined, {});
  expect(blockedSibling.details.ok).toBe(false);
  expect(blockedSibling.details.reason).toBe("cross-instance-disabled");
});

test("message_session recovers when readNativePeers hits transient isError and non-JSON (current session registry read)", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const liveId = "8570e92d-3466-472e-b740-c73d811e3e27";
  writeFileSync(join(work, "roster.json"), JSON.stringify({
    v: 1,
    folder: "omp-tabs",
    tabs: [
      { number: 0, id: A, pid: 9100, name: "Buddy", buddy: true, serial: 1 },
      { number: 2, id: liveId, pid: 9101, name: "实现", title: "Impl", buddy: false, serial: 2 },
    ],
  }));
  let readCalls = 0;
  const mockRead = async () => {
    readCalls++;
    if (readCalls === 1) return { isError: true, content: [{ type: "text", text: "temporary mesh read error" }] };
    if (readCalls === 2) return { content: [{ type: "text", text: "not valid json output" }] };
    return {
      content: [{
        type: "text",
        text: JSON.stringify([{ pid: 9101, sessionId: liveId, title: "Impl", status: "idle", project: work, cwd: work }]),
      }],
    };
  };
  const fake = fakePi();
  fake.pi.pi = {
    AgentRegistry: {
      global: () => ({
        list: () => [{
          id: "Main",
          session: {
            sessionManager: { getSessionId: () => A },
            getToolByName: (name) => (name === "read" ? { execute: mockRead } : undefined),
          },
        }],
      }),
    },
  };
  const sent = [];
  installSessionRelay(fake.pi, {
    role: "buddy",
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel,
    controlDir: work,
    retryDelayMs: 0,
    refreshDelayMs: 0,
    sessions: [{ id: liveId, title: "Impl" }],
    selfPid: 9100,
    send: async (p, content) => { sent.push([p, content]); return "Delivered."; },
  });
  const execCtx = { sessionManager: { getSessionId: () => A, getSessionDir: () => work } };
  const res = await fake.tools.get("message_session").execute("c1", { target: liveId, message: "继续推进" }, undefined, undefined, execCtx);
  expect(res.details.ok).toBe(true);
  expect(sent).toEqual([["agent://9101?progress", "继续推进"]]);
  expect(readCalls).toBe(3);
  expect(existsSync(channel + ".open")).toBe(false);
});

test("message_session never writes .open for a live roster tab when readNativePeers keeps failing", async () => {
  for (const env of [{ OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" }, { OMP_TABS_BUDDY: "1" }]) {
    const work = dir();
    const channel = join(work, "1.close");
    const liveId = "8570e92d-3466-472e-b740-c73d811e3e27";
    writeFileSync(join(work, "roster.json"), JSON.stringify({
      v: 1,
      folder: "omp-tabs",
      tabs: [
        { number: 0, id: A, pid: 9100, name: "Buddy", buddy: true, serial: 1 },
        { number: 2, id: liveId, pid: 9101, name: "实现", title: "Impl", buddy: false, serial: 2 },
      ],
    }));
    let readCalls = 0;
    const mockRead = async () => {
      readCalls++;
      if (readCalls % 2 === 1) return { isError: true, content: [{ type: "text", text: "peer read failed" }] };
      return { content: [{ type: "text", text: "broken non-json payload" }] };
    };
    const fake = fakePi();
    fake.pi.pi = {
      AgentRegistry: {
        global: () => ({
          list: () => [{
            id: "Main",
            session: {
              sessionManager: { getSessionId: () => A },
              getToolByName: (name) => (name === "read" ? { execute: mockRead } : undefined),
            },
          }],
        }),
      },
    };
    installSessionRelay(fake.pi, {
      role: "buddy",
      env,
      channel,
      controlDir: work,
      retryDelayMs: 0,
      refreshDelayMs: 0,
      sessions: [{ id: liveId, title: "Impl" }],
      selfPid: 9100,
      wakePollMs: 10,
      wakeTimeoutMs: 40,
      send: async () => "should not send",
    });
    const execCtx = { sessionManager: { getSessionId: () => A, getSessionDir: () => work } };
    const res = await fake.tools.get("message_session").execute("c1", { target: liveId, message: "ping" }, undefined, undefined, execCtx);
    expect(res.details.ok).toBe(false);
    expect(res.details.reason).toBe("mesh-unreachable");
    expect(res.details.message).toContain("窗口中运行");
    expect(res.details.message).toContain("不可达");
    expect(res.details.message).not.toContain("did not join AgentMesh");
    expect(res.details.message).not.toContain("Do not retry blindly");
    expect(existsSync(channel + ".open")).toBe(false);
    expect(readCalls).toBeGreaterThanOrEqual(3);
  }
});

test("message_session refreshes peers on live roster miss and delivers when refresh finds the peer", async () => {
  const liveId = "8570e92d-3466-472e-b740-c73d811e3e27";
  const roster = {
    folder: "omp-tabs",
    tabs: [
      { number: 0, id: A, pid: 9100, name: "Buddy", buddy: true, serial: 1 },
      { number: 2, id: liveId, pid: 9101, name: "实现", title: "Impl", serial: 2 },
    ],
  };
  const sent = [];
  let refreshes = 0;
  const res = await sendSessionMessage({
    target: liveId,
    message: "刷新后送达",
    peers: [],
    roster,
    selfPid: 9100,
    excludeSessionId: A,
    refreshAttempts: 2,
    refreshDelayMs: 0,
    refreshPeers: async () => {
      refreshes++;
      return [{ pid: 9101, sessionId: liveId, title: "Impl", status: "idle" }];
    },
    send: async (p, content) => { sent.push([p, content]); return "Delivered."; },
  });
  expect(res.ok).toBe(true);
  expect(refreshes).toBe(1);
  expect(sent).toEqual([["agent://9101?progress", "刷新后送达"]]);
});

test("message_session treats persistent peer-lookup failure as failure, never as closed sessions to wake", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const closedCandidate = "33333333-3333-4333-8333-333333333333";
  const fake = fakePi();
  installSessionRelay(fake.pi, {
    role: "buddy",
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel,
    controlDir: work,
    retryDelayMs: 0,
    refreshDelayMs: 0,
    listPeers: async () => { throw Error("mesh socket down"); },
    sessions: [{ id: closedCandidate, title: "Historical" }],
    selfPid: 9100,
    wakePollMs: 10,
    wakeTimeoutMs: 40,
  });
  const execCtx = { sessionManager: { getSessionId: () => A, getSessionDir: () => work } };
  const res = await fake.tools.get("message_session").execute(
    "c1", { target: closedCandidate, message: "hi" }, undefined, undefined, execCtx,
  );
  expect(res.details.ok).toBe(false);
  expect(res.details.reason).toBe("peer-lookup-failed");
  expect(res.details.message).toContain("暂时无法读取当前在线会话列表");
  expect(existsSync(channel + ".open")).toBe(false);
});

test("create_session never reports created:false when native peer reads fail but launcher roster shows the tab", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  let newId = "";
  const mockRead = async () => {
    if (!newId && createRequestFiles(channel).length) {
      newId = readCreateRequest(channel).id;
      writeFileSync(join(work, "roster.json"), JSON.stringify({
        v: 1,
        folder: "omp-tabs",
        tabs: [{ number: 4, id: newId, pid: 6666, name: "新任务", buddy: false, serial: 9 }],
      }));
      writeModelReport(work, 9, newId);
    }
    return { isError: true, content: [{ type: "text", text: "agent://peers isError" }] };
  };
  const fake = fakePi();
  fake.pi.pi = {
    AgentRegistry: {
      global: () => ({
        list: () => [{
          id: "Main",
          session: {
            sessionManager: { getSessionId: () => A },
            getToolByName: (name) => (name === "read" ? { execute: mockRead } : undefined),
          },
        }],
      }),
    },
  };
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel,
    controlDir: work,
    sessionDir: work,
    selfPid: 9100,
    createPollMs: 10,
    createTimeoutMs: 400,
  });
  const execCtx = { sessionManager: { getSessionId: () => A, getSessionDir: () => work } };
  const res = await fake.tools.get("create_session").execute("cr1", { name: "新任务", model: CREATE_MODEL }, undefined, undefined, execCtx);
  expect(newId).toBe(res.details.sessionId);
  expect(res.details.created).toBe(true);
  expect(res.details.ok).toBe(true);
  expect(res.details.reason).not.toBe("create-timeout");
});

test("wake branch re-checks fresh roster by resolved sid before writing .open", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const liveId = "d0428f9d-cef4-4d9d-8744-c752d6d74d3f";
  writeFileSync(join(work, "roster.json"), JSON.stringify({
    v: 1,
    folder: "omp-tabs",
    tabs: [{ number: 3, id: liveId, pid: 30384, name: "", title: "思考排查", buddy: false, serial: 4 }],
  }));
  let wakes = 0;
  const res = await sendSessionMessage({
    target: "special-catalog-title",
    message: "should never wake",
    peers: [],
    channel,
    controlDir: work,
    sessions: [{ id: liveId, title: "special-catalog-title" }],
    selfPid: 999999,
    excludeSessionId: A,
    refreshDelayMs: 0,
    wakeSession: async () => { wakes++; return true; },
    send: async () => "no send",
  });
  expect(res.ok).toBe(false);
  expect(res.reason).toBe("mesh-unreachable");
  expect(wakes).toBe(0);
  expect(existsSync(channel + ".open")).toBe(false);
});

test("strict model selectors accept exact provider/model-id and reject malformed values", () => {
  expect(strictModelSelector(" local-fixture/worker ")).toBe("local-fixture/worker");
  expect(strictModelSelector("openrouter/z-ai/glm@cerebras")).toBe("openrouter/z-ai/glm@cerebras");
  for (const bad of ["", "   ", "worker", "provider/", "/model", "local-fixture/*", "-local-fixture/worker", "local fixture/worker", "local-fixture/worker extra", "local-fixture/worker@", "local-fixture/worker@a@b", "local-fixture/@pin", "a@b/model"]) {
    expect(strictModelSelector(bad)).toBe("");
  }
});

test("create_session rejects missing or malformed models before requesting a tab", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const fake = fakePi();
  let polls = 0, sends = 0;
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel, sessionDir: work, selfPid: 1,
    listPeers: async () => { polls++; return []; },
    send: async () => { sends++; return "unexpected"; },
  });
  const tool = fake.tools.get("create_session");
  const cases = [
    [{ name: "No model" }, "model-required", "未创建标签"],
    [{ model: "   " }, "model-required", "model 必填"],
    [{ model: "worker" }, "model-invalid", "provider/model-id"],
    [{ model: "local-fixture/*" }, "model-invalid", "provider/model-id"],
    [{ model: "-local-fixture/worker" }, "model-invalid", "provider/model-id"],
    [{ model: "local-fixture/worker extra" }, "model-invalid", "provider/model-id"],
    [{ model: "local-fixture/" }, "model-invalid", "provider/model-id"],
  ];
  for (const [params, reason, needle] of cases) {
    const res = await tool.execute("bad", params, undefined, undefined, { sessionManager: { getSessionDir: () => work } });
    expect(res.details.ok).toBe(false);
    expect(res.details.created).toBe(false);
    expect(res.details.reason).toBe(reason);
    expect(res.details.sessionId).toBeUndefined();
    expect(res.content[0].text).toContain(needle);
    expect(createRequestFiles(channel)).toHaveLength(0);
  }
  expect(polls).toBe(0);
  expect(sends).toBe(0);
});

test("model report evaluation fails closed on mismatch, fallback, unavailability and missing status", () => {
  const sessionId = A;
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker", fallback: false }, "local-fixture/worker")).toMatchObject({
    ok: true, actualModel: "local-fixture/worker", fallback: false,
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/other", fallback: false }, "local-fixture/worker")).toMatchObject({
    ok: false, reason: "model-mismatch", actualModel: "local-fixture/other",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker", fallback: true, from: "a/b", to: "local-fixture/worker", reason: "rate limit" }, "local-fixture/worker")).toMatchObject({
    ok: false, reason: "model-fallback", actualModel: "local-fixture/worker", fallback: true,
    fallbackFrom: "a/b", fallbackTo: "local-fixture/worker", fallbackReason: "rate limit",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "", fallback: false }, "local-fixture/worker")).toMatchObject({
    ok: false, reason: "model-unavailable", actualModel: "",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker" }, "local-fixture/worker")).toMatchObject({
    ok: false, reason: "model-unconfirmed",
  });
  expect(evaluateModelReport(undefined, "local-fixture/worker")).toMatchObject({
    ok: false, reason: "model-unconfirmed",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker", fallback: false }, "worker").ok).toBe(false);
  // Effort is optional when not requested, and exact when requested.
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker", fallback: false }, "local-fixture/worker", "max")).toMatchObject({
    ok: false, reason: "effort-unconfirmed", thinkingLevel: "",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker", fallback: false, thinkingLevel: "max" }, "local-fixture/worker", "max")).toMatchObject({
    ok: true, actualModel: "local-fixture/worker", thinkingLevel: "max",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker", fallback: false, thinkingLevel: "high" }, "local-fixture/worker", "max")).toMatchObject({
    ok: false, reason: "effort-mismatch", thinkingLevel: "high",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/other", fallback: false, thinkingLevel: "max" }, "local-fixture/worker", "max")).toMatchObject({
    ok: false, reason: "model-mismatch", thinkingLevel: "max",
  });
  expect(evaluateModelReport({ v: 1, sessionId, model: "local-fixture/worker", fallback: false }, "local-fixture/worker")).toMatchObject({
    ok: true, thinkingLevel: "",
  });
});

test("create_session never delivers when the new session model is mismatched, fallback, unknown or unconfirmed", async () => {
  const cases = [
    {
      name: "mismatch",
      report: { model: "local-fixture/other", fallback: false },
      reason: "model-mismatch",
      needles: ["不一致", "\"local-fixture/other\"", "未投递初始任务", "请勿再次调用 create_session"],
    },
    {
      name: "fallback",
      report: { model: "local-fixture/worker", fallback: true, from: "local-fixture/buddy", to: "local-fixture/worker", reason: "rate limit" },
      reason: "model-fallback",
      needles: ["回退", "local-fixture/buddy", "rate limit", "未投递初始任务", "请勿再次调用 create_session"],
    },
    {
      name: "unknown",
      report: { model: "", fallback: false },
      reason: "model-unavailable",
      needles: ["没有可用模型", "未投递初始任务", "请勿再次调用 create_session"],
    },
    {
      name: "unconfirmed",
      report: null,
      reason: "model-unconfirmed",
      needles: ["无法确认", "未投递初始任务", "请勿再次调用 create_session"],
    },
  ];
  for (const tc of cases) {
    const work = dir();
    const channel = join(work, "1.close");
    const fake = fakePi();
    let sends = 0, requestId = "";
    installCreateSession(fake.pi, {
      env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
      channel, sessionDir: work, selfPid: 1,
      createPollMs: 10, createTimeoutMs: 80,
      listPeers: async () => {
        if (!createRequestFiles(channel).length) return [];
        const req = readCreateRequest(channel);
        requestId = req.id;
        writeFileSync(join(work, "roster.json"), JSON.stringify({
          v: 1, tabs: [{ number: 3, id: req.id, name: "Worker", title: "", pid: 8101, buddy: false, dormant: false, serial: 4 }],
        }));
        if (tc.report) writeFileSync(join(work, "4.close.model"), JSON.stringify({ v: 1, sessionId: req.id, ...tc.report }));
        return [{ pid: 8101, project: work, title: "Worker", sessionId: req.id, status: "idle" }];
      },
      send: async () => { sends++; return "unexpected"; },
    });
    const res = await fake.tools.get("create_session").execute(
      "id", { name: "Worker", model: CREATE_MODEL, prompt: "Do not deliver on bad model" }, undefined, undefined,
      { sessionManager: { getSessionDir: () => work } },
    );
    expect(res.details.ok).toBe(false);
    expect(res.details.created).toBe(true);
    expect(res.details.reason).toBe(tc.reason);
    expect(res.details.promptDelivered).toBe(false);
    expect(res.details.sessionId).toBe(requestId);
    expect(res.details.requestedModel).toBe(CREATE_MODEL);
    expect(sends).toBe(0);
    const text = res.content[0].text;
    expect(text).toContain("标签已创建");
    for (const needle of tc.needles) expect(text).toContain(needle);
    // The model request must never have been sent.
    expect(text).not.toContain("投递了初始任务");
  }
});

test("create_session ignores a report for another session and succeeds exactly once after verification", async () => {
  // A report with a different sessionId is ignored, so the call fails closed.
  const work = dir();
  const channel = join(work, "1.close");
  const stale = fakePi();
  let staleSends = 0;
  installCreateSession(stale.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel, sessionDir: work, selfPid: 1, createPollMs: 10, createTimeoutMs: 50,
    listPeers: async () => {
      if (!createRequestFiles(channel).length) return [];
      const req = readCreateRequest(channel);
      writeFileSync(join(work, "4.close.model"), JSON.stringify({ v: 1, sessionId: B, model: CREATE_MODEL, fallback: false }));
      return [{ pid: 9001, project: work, title: "Worker", sessionId: req.id, status: "idle" }];
    },
    send: async () => { staleSends++; return "unexpected"; },
  });
  const refused = await stale.tools.get("create_session").execute(
    "id", { model: CREATE_MODEL, prompt: "No stale report" }, undefined, undefined, {},
  );
  expect(refused.details.created).toBe(true);
  expect(refused.details.reason).toBe("model-unconfirmed");
  expect(staleSends).toBe(0);

  // Once the matching report confirms the exact model, delivery runs once.
  const work2 = dir();
  const channel2 = join(work2, "1.close");
  const ok = fakePi();
  let sends = 0, delivered = "";
  installCreateSession(ok.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel: channel2, sessionDir: work2, selfPid: 1, createPollMs: 10, createTimeoutMs: 100,
    listPeers: async () => {
      if (!createRequestFiles(channel2).length) return [];
      const req = readCreateRequest(channel2);
      writeFileSync(join(work2, "roster.json"), JSON.stringify({
        v: 1, tabs: [{ number: 3, id: req.id, name: "Worker", title: "", pid: 9201, buddy: false, dormant: false, serial: 5 }],
      }));
      writeModelReport(work2, 5, req.id);
      return [{ pid: 9201, project: work2, title: "Worker", sessionId: req.id, status: "idle" }];
    },
    send: async (_path, content) => { sends++; delivered = content; return "Delivered."; },
  });
  const res = await ok.tools.get("create_session").execute(
    "id", { name: "Worker", model: CREATE_MODEL, prompt: "Deliver once" }, undefined, undefined, {},
  );
  expect(res.details.ok).toBe(true);
  expect(res.details.created).toBe(true);
  expect(res.details.promptDelivered).toBe(true);
  expect(res.details.requestedModel).toBe(CREATE_MODEL);
  expect(res.details.actualModel).toBe(CREATE_MODEL);
  expect(res.details.fallback).toBe(false);
  expect(sends).toBe(1);
  expect(delivered).toBe("Deliver once");
  expect(res.content[0].text).toContain(`指定模型 "${CREATE_MODEL}"`);
  expect(res.content[0].text).toContain(`实际模型 "${CREATE_MODEL}"`);
});

test("create_session rejects invalid reasoning_effort before requesting a tab", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const fake = fakePi();
  let polls = 0, sends = 0;
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel, sessionDir: work, selfPid: 1,
    listPeers: async () => { polls++; return []; },
    send: async () => { sends++; return "unexpected"; },
  });
  const tool = fake.tools.get("create_session");
  for (const bad of ["turbo", "inherit", "1", "max high"]) {
    const res = await tool.execute("bad", { model: CREATE_MODEL, reasoning_effort: bad, prompt: "Do not deliver" }, undefined, undefined, {});
    expect(res.details.ok).toBe(false);
    expect(res.details.created).toBe(false);
    expect(res.details.reason).toBe("effort-invalid");
    expect(res.details.requestedEffort).toBe(bad);
    expect(res.content[0].text).toContain("思考强度");
    expect(res.content[0].text).toContain("可选值");
    expect(res.content[0].text).toContain("未创建标签");
    expect(createRequestFiles(channel)).toHaveLength(0);
  }
  expect(polls).toBe(0);
  expect(sends).toBe(0);
});

test("create_session passes reasoning_effort and succeeds once after the actual level is verified", async () => {
  const work = dir();
  const channel = join(work, "1.close");
  const fake = fakePi();
  let request = null, sends = 0;
  installCreateSession(fake.pi, {
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
    channel, sessionDir: work, selfPid: 1, createPollMs: 10, createTimeoutMs: 100,
    listPeers: async () => {
      if (!createRequestFiles(channel).length) return [];
      request = readCreateRequest(channel);
      writeFileSync(join(work, "roster.json"), JSON.stringify({
        v: 1, tabs: [{ number: 3, id: request.id, name: "Max Worker", title: "", pid: 9301, buddy: false, dormant: false, serial: 6 }],
      }));
      writeFileSync(join(work, "6.close.model"), JSON.stringify({
        v: 1, sessionId: request.id, model: CREATE_MODEL, fallback: false, thinkingLevel: "max",
      }));
      return [{ pid: 9301, project: work, title: "Max Worker", sessionId: request.id, status: "idle" }];
    },
    send: async () => { sends++; return "Delivered."; },
  });
  const res = await fake.tools.get("create_session").execute(
    "id", { name: "Max Worker", model: CREATE_MODEL, reasoning_effort: " MAX ", prompt: "Work at max" }, undefined, undefined, {},
  );
  expect(request).toMatchObject({ action: "create-session", model: CREATE_MODEL, reasoning_effort: "max" });
  expect(res.details.ok).toBe(true);
  expect(res.details.created).toBe(true);
  expect(res.details.promptDelivered).toBe(true);
  expect(res.details.requestedModel).toBe(CREATE_MODEL);
  expect(res.details.actualModel).toBe(CREATE_MODEL);
  expect(res.details.reasoningEffort).toBe("max");
  expect(res.details.thinkingLevel).toBe("max");
  expect(sends).toBe(1);
  expect(res.content[0].text).toContain(`指定思考强度 "max"`);
  expect(res.content[0].text).toContain(`实际思考强度 "max"`);
});

test("create_session fails closed when effort is mismatched, unconfirmed, or the model check still fails", async () => {
  const cases = [
    {
      name: "effort-mismatch",
      report: { model: CREATE_MODEL, fallback: false, thinkingLevel: "high" },
      reason: "effort-mismatch",
      needles: ["思考强度核验失败", `指定思考强度 "max"`, `实际思考强度为 "high"`, "未投递初始任务"],
    },
    {
      name: "effort-unconfirmed",
      report: { model: CREATE_MODEL, fallback: false },
      reason: "effort-unconfirmed",
      needles: ["无法确认新会话的实际思考强度", `指定思考强度 "max"`, "未投递初始任务"],
    },
    {
      name: "model-still-fails",
      report: { model: "local-fixture/other", fallback: false, thinkingLevel: "max" },
      reason: "model-mismatch",
      needles: ["模型核验失败", "不一致", `"local-fixture/other"`, "未投递初始任务"],
    },
  ];
  for (const tc of cases) {
    const work = dir();
    const channel = join(work, "1.close");
    const fake = fakePi();
    let sends = 0, requestId = "";
    installCreateSession(fake.pi, {
      env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "zh" },
      channel, sessionDir: work, selfPid: 1, createPollMs: 10, createTimeoutMs: 80,
      listPeers: async () => {
        if (!createRequestFiles(channel).length) return [];
        const req = readCreateRequest(channel);
        requestId = req.id;
        writeFileSync(join(work, "roster.json"), JSON.stringify({
          v: 1, tabs: [{ number: 3, id: req.id, name: "Effort Worker", title: "", pid: 9401, buddy: false, dormant: false, serial: 7 }],
        }));
        writeFileSync(join(work, "7.close.model"), JSON.stringify({ v: 1, sessionId: req.id, ...tc.report }));
        return [{ pid: 9401, project: work, title: "Effort Worker", sessionId: req.id, status: "idle" }];
      },
      send: async () => { sends++; return "unexpected"; },
    });
    const res = await fake.tools.get("create_session").execute(
      "id", { name: "Effort Worker", model: CREATE_MODEL, reasoning_effort: "max", prompt: "Do not deliver" }, undefined, undefined, {},
    );
    expect(res.details.ok).toBe(false);
    expect(res.details.created).toBe(true);
    expect(res.details.reason).toBe(tc.reason);
    expect(res.details.requestedModel).toBe(CREATE_MODEL);
    expect(res.details.reasoningEffort).toBe("max");
    expect(res.details.promptDelivered).toBe(false);
    expect(res.details.sessionId).toBe(requestId);
    expect(sends).toBe(0);
    for (const needle of tc.needles) expect(res.content[0].text).toContain(needle);
    expect(res.content[0].text).toContain("请勿再次调用 create_session");
    expect(res.content[0].text).not.toContain("投递了初始任务");
  }
});
