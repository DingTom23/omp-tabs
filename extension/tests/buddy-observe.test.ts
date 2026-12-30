import { afterEach, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  SNAPSHOT_MARKER, SNAPSHOT_TOKEN_BUDGET, buildProjectSnapshot, collectTabs, estimateTokens,
  filterProjectPeers, getLastNativePeersError, gitCommonDir, installBuddyObserve, projectOverviewText,
  readGitState, readNativePeers, sameProject, stateStatus,
} from "../src/omp-tabs-buddy-observe.ts";
import { ROSTER_FILE, readWindowRoster } from "../src/omp-tabs-mesh.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const dir of temp) rmSync(dir, { recursive: true, force: true });
  temp.clear();
});
function dir(prefix = "omp-tabs-observe-") {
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
  const tools = new Map();
  return {
    tools,
    pi: { typebox: { Type: T }, registerTool: (tool) => tools.set(tool.name, tool), on: () => {} },
  };
}

test("state beacon maps the seven observations to stable statuses", () => {
  const doc = (state, mode, recent = []) => JSON.stringify({ v: 1, seq: 1, state, mode, recent });
  expect(stateStatus("")).toBe("idle");
  expect(stateStatus(doc("working", "working"))).toBe("working");
  expect(stateStatus(doc("waiting", "waiting"))).toBe("waiting");
  expect(stateStatus(doc("done", "idle"))).toBe("completed");
  expect(stateStatus(doc("error", "idle"))).toBe("failed");
  expect(stateStatus(doc("message", "working"))).toBe("working");
  expect(stateStatus(doc("message", "idle", [{ seq: 1, state: "message" }]))).toBe("message");
  expect(stateStatus(doc("done", "idle", [{ seq: 1, state: "error" }]))).toBe("completed");
  expect(stateStatus(JSON.stringify({ v: 1, seq: 1, state: "bogus", mode: "idle", recent: [{ seq: 1, state: "error" }] }))).toBe("failed");
  expect(stateStatus("working")).toBe("working");
  expect(stateStatus("waiting")).toBe("waiting");
  expect(stateStatus("done")).toBe("completed");
  expect(stateStatus("error")).toBe("failed");
  expect(stateStatus("message")).toBe("message");
  expect(stateStatus("strange")).toBe("unknown");
});

test("project snapshot fuses state tabs, subsession tree, peers and git within 400 tokens", () => {
  const sessionDir = dir();
  const controlDir = dir();
  const child = "22222222-2222-4222-8222-222222222222";
  const makeTab = (serial, id, state, extra = {}) => {
    writeFileSync(join(controlDir, `${serial}.close.id`), id);
    if (state) writeFileSync(join(controlDir, `${serial}.close.state`), state);
    for (const [suffix, text] of Object.entries(extra)) writeFileSync(join(controlDir, `${serial}.close.${suffix}`), text);
  };
  makeTab(1, "11111111-1111-4111-8111-111111111111",
    JSON.stringify({ v: 1, seq: 2, state: "working", mode: "working", recent: [] }),
    {
      role: "审查",
      subs: JSON.stringify({ v: 1, session: "11111111-1111-4111-8111-111111111111", subs: [
        { id: "s1", name: "Reviewer", state: "waiting", sessionId: child, activity: "approval" },
      ] }),
    });
  makeTab(2, "33333333-3333-4333-8333-333333333333", JSON.stringify({ v: 1, seq: 1, state: "error", mode: "idle", recent: [] }));
  makeTab(3, "44444444-4444-4444-8444-444444444444", JSON.stringify({ v: 1, seq: 1, state: "done", mode: "idle", recent: [] }));
  makeTab(4, "55555555-5555-4555-8555-555555555555", JSON.stringify({ v: 1, seq: 1, state: "waiting", mode: "waiting", recent: [] }));
  mkdirSync(join(sessionDir, ".omp-tabs-subsessions"), { recursive: true });
  writeFileSync(join(sessionDir, ".omp-tabs-subsessions", "tree.json"), JSON.stringify({ version: 1, overrides: {}, collapsed: [] }));

  const tabs = collectTabs(controlDir, { sessionDir });
  expect(tabs.map((t) => t.status)).toEqual(["working", "failed", "completed", "waiting"]);
  const snapshot = projectOverviewText({
    cwd: "C:\\does-not-exist",
    sessionDir, controlDir, now: Date.parse("2026-12-29T10:00:00Z"),
    git: { isRepo: true, branch: "feat/buddy", dirty: 2, changes: ["a.go", "b.ts"], recent: ["abc1234 2026-12-28 add snapshot"] },
    filterPeers: false, selfPid: 1,
    peers: [{ pid: 99, project: "C:\\does-not-exist", cwd: "C:\\does-not-exist", title: "Worktree task", sessionId: "66666666-6666-4666-8666-666666666666", status: "running" }],
  });
  expect(snapshot.startsWith(SNAPSHOT_MARKER)).toBe(true);
  expect(snapshot).toContain("Branch: feat/buddy · dirty 2 (a.go, b.ts)");
  expect(snapshot).toContain("[working] 审查");
  expect(snapshot).toContain("Reviewer[waiting]");
  expect(snapshot).toContain("[failed]");
  expect(snapshot).toContain("[completed]");
  expect(snapshot).toContain("Worktree task");
  expect(snapshot).toContain("abc1234 2026-12-28 add snapshot");
  expect(snapshot).not.toContain("11111111-1111-4111-8111-111111111111");
  expect(estimateTokens(snapshot)).toBeLessThanOrEqual(SNAPSHOT_TOKEN_BUDGET);
});

test("snapshot stays under the token budget with many tabs, subsessions and commits", () => {
  const controlDir = dir();
  for (let i = 0; i < 40; i++) {
    const id = `${String(i).padStart(8, "0")}-1111-4111-8111-111111111111`;
    writeFileSync(join(controlDir, `${i}.close.id`), id);
    writeFileSync(join(controlDir, `${i}.close.state`), JSON.stringify({ v: 1, seq: 1, state: i % 2 ? "working" : "error", mode: i % 2 ? "working" : "idle" }));
    writeFileSync(join(controlDir, `${i}.close.subs`), JSON.stringify({ subs: Array.from({ length: 10 }, (_, j) => ({
      id: `s${j}`, name: `很长的子会话名称${j}`, state: "running", sessionId: `${i}${j}`, activity: "x".repeat(200),
    })) }));
  }
  const observation = {
    at: Date.now(), cwd: "/tmp", sessionDir: "",
    git: { isRepo: true, branch: "main", dirty: 99, changes: Array(20).fill("file.ts"), recent: Array(20).fill("abc1234 2026-12-28 很长的提交说明".repeat(4)) },
    tabs: collectTabs(controlDir),
  };
  const small = buildProjectSnapshot(observation, { maxTokens: 180 });
  expect(estimateTokens(small)).toBeLessThanOrEqual(180);
  expect(small.startsWith(SNAPSHOT_MARKER)).toBe(true);
  const normal = buildProjectSnapshot(observation);
  expect(estimateTokens(normal)).toBeLessThanOrEqual(400);
});

test("git branch/dirty check and git worktree ownership detection", () => {
  const root = dir();
  const repo = join(root, "repo");
  mkdirSync(repo);
  const run = (cwd, args) => spawnSync("git", ["-C", cwd, ...args], { encoding: "utf8", windowsHide: true });
  if (run(root, ["--version"]).status !== 0) return;
  expect(run(repo, ["init", "-b", "main"]).status).toBe(0);
  run(repo, ["config", "user.email", "buddy@example.test"]);
  run(repo, ["config", "user.name", "Buddy Test"]);
  writeFileSync(join(repo, "README.md"), "hello\n");
  expect(run(repo, ["add", "README.md"]).status).toBe(0);
  expect(run(repo, ["commit", "-m", "initial commit"]).status).toBe(0);
  writeFileSync(join(repo, "dirty.txt"), "dirty\n");
  const state = readGitState(repo);
  expect(state.isRepo).toBe(true);
  expect(state.branch).toBe("main");
  expect(state.dirty).toBeGreaterThanOrEqual(1);
  expect(state.changes.join(",")).toContain("dirty.txt");
  expect(state.recent[0]).toContain("initial commit");

  const wt = join(root, "wt");
  expect(run(repo, ["worktree", "add", "-b", "wt-branch", wt]).status).toBe(0);
  expect(gitCommonDir(repo)).toBe(gitCommonDir(wt));
  expect(sameProject(repo, wt)).toBe(true);
  const outside = dir();
  expect(sameProject(repo, outside)).toBe(false);
  const peers = [
    { pid: 10, project: wt, cwd: wt, title: "Worktree" },
    { pid: 11, project: outside, cwd: outside, title: "Elsewhere" },
    { pid: 12, project: wt, cwd: wt, title: "Self session", sessionId: "self-session" },
    { pid: 1, project: wt, cwd: wt, title: "Self pid", sessionId: "other-session" },
  ];
  expect(filterProjectPeers(peers, repo, { selfPid: 1, excludeSessionId: "self-session" }).map((p) => p.pid)).toEqual([10]);
});

test("roster is authoritative after one-shot .id files are gone and peers dedupe by id/pid", () => {
  const controlDir = dir();
  const sessionDir = dir();
  const buddyId = "00000000-0000-4000-8000-000000000001";
  const authId = "11111111-1111-4111-8111-111111111111";
  const docsId = "22222222-2222-4222-8222-222222222223";
  const childId = "33333333-3333-4333-8333-333333333334";
  const buddyPid = 9000;
  writeFileSync(join(controlDir, ROSTER_FILE), JSON.stringify({
    v: 1,
    folder: "omp-tabs",
    tabs: [
      { number: 0, id: buddyId, pid: buddyPid, name: "Buddy", title: "Buddy", buddy: true, serial: 1 },
      { number: 1, id: authId, pid: 9001, name: "登录鉴权", title: "Auth Flow", serial: 7 },
      { number: 2, id: docsId, pid: 9002, name: "", title: "", serial: 9 },
    ],
  }));
  // The launcher removed every one-shot .id file; state/subs files remain.
  writeFileSync(join(controlDir, "1.close.state"), JSON.stringify({ v: 1, seq: 1, state: "working", mode: "working", recent: [] }));
  writeFileSync(join(controlDir, "7.close.state"), JSON.stringify({ v: 1, seq: 1, state: "working", mode: "working", recent: [] }));
  writeFileSync(join(controlDir, "7.close.subs"), JSON.stringify({
    v: 1, session: authId, subs: [{ id: "s1", name: "Reviewer", state: "waiting", sessionId: childId, activity: "approval" }],
  }));
  writeFileSync(join(controlDir, "9.close.state"), JSON.stringify({ v: 1, seq: 1, state: "waiting", mode: "waiting", recent: [] }));
  mkdirSync(join(sessionDir, ".omp-tabs-subsessions"), { recursive: true });
  writeFileSync(join(sessionDir, ".omp-tabs-subsessions", "tree.json"), JSON.stringify({ version: 1, overrides: {}, collapsed: [] }));

  expect(readWindowRoster(controlDir)?.tabs.map((t) => t.serial)).toEqual([1, 7, 9]);

  const peers = [
    { pid: buddyPid, project: "C:\\proj", cwd: "C:\\proj", title: "Buddy peer", sessionId: buddyId, status: "running" },
    { pid: 9001, project: "C:\\proj", cwd: "C:\\proj", title: "Auth peer", sessionId: authId, status: "running" },
    { pid: 9002, project: "C:\\proj", cwd: "C:\\proj", title: "Docs peer", sessionId: docsId, status: "running" },
  ];
  const text = projectOverviewText({
    cwd: "C:\\proj", controlDir, sessionDir,
    excludeSessionId: buddyId, selfPid: buddyPid,
    git: { isRepo: false }, filterPeers: false, peers,
    now: Date.parse("2026-12-29T10:00:00Z"),
  });
  const tabLines = text.split("\n").filter((line) => line.startsWith("- ["));
  expect(tabLines).toEqual([
    "- [working] 登录鉴权 · id 11111111 · display #1 · subs: s1 Reviewer[waiting]",
    "- [waiting] Docs peer · id 22222222 · display #2",
  ]);
  expect(text).toContain("Tabs (2):");
  expect(text).toContain("stable id / name / pid");
  expect(text).toContain("#N is the current display position only and renumbers when tabs close");
  expect(text).not.toContain("?");
  expect(text).not.toContain("◇ Buddy");
  expect(tabLines).toHaveLength(2);

  const allTabs = collectTabs(controlDir, { sessionDir, selfPid: 123456 });
  expect(allTabs.map((t) => t.id)).toEqual([buddyId, authId, docsId]);
  const buddySnapshot = buildProjectSnapshot({
    at: Date.parse("2026-12-29T10:00:00Z"), git: { isRepo: false }, tabs: allTabs,
  });
  expect(buddySnapshot).toContain("- [◇ Buddy working] Buddy · id 00000000");
});

test("project snapshot keeps stable identities when closing a middle tab renumbers display positions", () => {
  const controlDir = dir();
  const authId = "11111111-1111-4111-8111-111111111111";
  const docsId = "22222222-2222-4222-8222-222222222223";
  const writeRoster = (tabs) => writeFileSync(join(controlDir, ROSTER_FILE), JSON.stringify({
    v: 1, folder: "omp-tabs", tabs,
  }));
  const linesOf = () => projectOverviewText({
    cwd: "C:\\proj", controlDir, selfPid: 1,
    git: { isRepo: false }, filterPeers: false, peers: [],
    now: Date.parse("2026-12-29T10:00:00Z"),
  }).split("\n").filter((line) => line.startsWith("- ["));
  writeRoster([
    { number: 1, id: authId, pid: 9001, name: "登录鉴权", title: "Auth Flow", serial: 1 },
    { number: 2, id: docsId, pid: 9002, name: "文档", title: "Docs", serial: 2 },
  ]);
  const before = linesOf();
  expect(before).toEqual([
    "- [idle] 登录鉴权 · id 11111111 · display #1",
    "- [idle] 文档 · id 22222222 · display #2",
  ]);

  // Closing the middle tab shifts the display number, never the stable identity.
  writeRoster([
    { number: 1, id: docsId, pid: 9002, name: "文档", title: "Docs", serial: 2 },
  ]);
  const after = linesOf();
  expect(after).toEqual([
    "- [idle] 文档 · id 22222222 · display #1",
  ]);
  expect(after[0]).toContain("id 22222222");
  expect(after[0]).toContain("文档");
  expect(after[0]).not.toContain("id 11111111");
});

test("readNativePeers prefers current-session invokeTool, retries transient failures and records errors", async () => {
  let invoked = 0;
  const invokeCtx = {
    sessionManager: { getSessionId: () => "buddy-session" },
    invokeTool: async (name, args) => {
      invoked++;
      expect(name).toBe("read");
      expect(args).toEqual({ path: "agent://peers?json" });
      return { content: [{ type: "text", text: JSON.stringify([{ pid: 501, title: "Current" }]) }] };
    },
  };
  expect(await readNativePeers({}, invokeCtx, undefined, { retries: 0 }))
    .toEqual([{ pid: 501, title: "Current" }]);
  expect(invoked).toBe(1);
  expect(getLastNativePeersError()).toBe("");

  let calls = 0;
  let seenCtx = null;
  const registryPi = {
    pi: {
      AgentRegistry: {
        global: () => ({
          list: () => [
            { id: "sub-1", session: { sessionManager: { getSessionId: () => "other" }, getToolByName: () => undefined } },
            {
              id: "Main",
              session: {
                sessionManager: { getSessionId: () => "buddy-session" },
                getToolByName: () => ({
                  execute: async (_callId, params, _signal, _onUpdate, execCtx) => {
                    calls++;
                    seenCtx = execCtx;
                    expect(params).toEqual({ path: "agent://peers?json" });
                    if (calls === 1) return { isError: true, content: [{ type: "text", text: "mesh temporary error" }] };
                    if (calls === 2) return { content: [{ type: "text", text: "not json" }] };
                    return { content: [{ type: "text", text: JSON.stringify([{ pid: 777, title: "Recovered" }]) }] };
                  },
                }),
              },
            },
          ],
        }),
      },
    },
  };
  const ctx = { sessionManager: { getSessionId: () => "buddy-session" } };
  expect(await readNativePeers(registryPi, ctx, undefined, { retries: 2, retryDelayMs: 0 }))
    .toEqual([{ pid: 777, title: "Recovered" }]);
  expect(calls).toBe(3);
  expect(seenCtx.programmatic).toBe(true);
  expect(getLastNativePeersError()).toBe("");

  const errors = [];
  const failingPi = {
    pi: {
      AgentRegistry: {
        global: () => ({
          list: () => [{ id: "Main", session: { getToolByName: () => ({
            execute: async () => ({ content: [{ type: "text", text: "broken" }] }),
          }) } }],
        }),
      },
    },
  };
  expect(await readNativePeers(failingPi, ctx, undefined, {
    retries: 0, retryDelayMs: 0, onError: (reason) => errors.push(reason),
  })).toEqual([]);
  expect(getLastNativePeersError()).toContain("not JSON");
  expect(errors).toEqual([getLastNativePeersError()]);

  const emptyPi = {
    pi: {
      AgentRegistry: {
        global: () => ({
          list: () => [{ id: "Main", session: { getToolByName: () => ({
            execute: async () => ({ content: [{ type: "text", text: "[]" }] }),
          }) } }],
        }),
      },
    },
  };
  expect(await readNativePeers(emptyPi, ctx, undefined, { retries: 0 })).toEqual([]);
  expect(getLastNativePeersError()).toBe("");
});

test("project_overview tool registers only for Buddy sessions and returns a fresh snapshot", async () => {
  const controlDir = dir();
  writeFileSync(join(controlDir, "1.close.id"), "11111111-1111-4111-8111-111111111111");
  writeFileSync(join(controlDir, "1.close.state"), JSON.stringify({ v: 1, seq: 1, state: "working", mode: "working" }));
  const normal = fakePi();
  expect(installBuddyObserve(normal.pi, { env: { OMP_TABS_BUDDY: "0" } })).toBe(false);
  expect(normal.tools.size).toBe(0);

  const buddy = fakePi();
  expect(installBuddyObserve(buddy.pi, {
    env: { OMP_TABS_BUDDY: "1" }, controlDir, filterPeers: false, selfPid: 1,
    git: { isRepo: true, branch: "main", dirty: 0, changes: [], recent: [] },
    peers: [{ pid: 42, project: "/p", title: "Other", status: "waiting", sessionId: "22222222-2222-4222-8222-222222222222" }],
  })).toBe(true);
  const tool = buddy.tools.get("project_overview");
  expect(tool).toBeTruthy();
  const ctx = {
    sessionManager: {
      getCwd: () => "/p", getSessionDir: () => dir(), getSessionId: () => "99999999-9999-4999-8999-999999999999",
    },
  };
  const result = await tool.execute("call", {}, undefined, undefined, ctx);
  const text = result.content[0].text;
  expect(text).toContain("Branch: main · clean");
  expect(text).toContain("[working]");
  expect(text).toContain("[waiting] Other");
});
