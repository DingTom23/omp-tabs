import { afterEach, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  clearSearchCache,
  classifyMessageSource, cleanSearchText, formatSearchResults, installBuddySearch, mmrSelect, readSession,
  resolveSessionTarget, searchSessions, sourceLabel, tokenize,
} from "../src/omp-tabs-buddy-search.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});
function dir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-search-"));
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
const A = "11111111-1111-4111-8111-111111111111";
const B = "22222222-2222-4222-8222-222222222222";
const C = "33333333-3333-4333-8333-333333333333";
const D = "44444444-4444-4444-8444-444444444444";
const E = "55555555-5555-4555-8555-555555555555";

function writeJsonl(root, id, records, title) {
  const file = join(root, id + ".jsonl");
  const lines = [];
  if (title) lines.push(JSON.stringify({ type: "title", v: 1, title }));
  lines.push(JSON.stringify({ type: "session", version: 3, id, timestamp: records[0]?.timestamp || "2026-12-20T09:00:00.000Z", cwd: root }));
  for (const r of records) lines.push(JSON.stringify(r));
  writeFileSync(file, lines.join("\n") + "\n");
  return file;
}
function msg(id, parentId, timestamp, role, content, extra = {}) {
  return { type: "message", id, parentId, timestamp, message: { role, content, ...extra } };
}
function custom(id, parentId, timestamp, customType, content, details = {}) {
  return { type: "custom_message", id, parentId, timestamp, customType, display: true, content, details };
}

function fixtures() {
  const root = dir();
  const stateDir = join(root, ".omp-tabs-subsessions");
  mkdirSync(stateDir, { recursive: true });
  const recordsA = [
    msg("a1", null, "2026-12-20T09:00:01.000Z", "user", [{ type: "text", text: "我们来设计 Buddy 的记忆模块和 project memory。" }]),
    msg("a2", "a1", "2026-12-20T09:00:02.000Z", "assistant", [
      { type: "thinking", thinking: "private reasoning about 记忆模块" },
      { type: "text", text: "建议使用 decisions.md 和 open.md，并结合 MMR search。" },
    ]),
    { type: "message", id: "a3", parentId: "a2", timestamp: "2026-12-20T09:00:03.000Z",
      message: { role: "toolResult", toolName: "bash", content: "largeUniqueToolOutput " + "QUJDREVGR0hJSktMTU5PUA".repeat(200),
        extra: { base64: "data:image/png;base64," + "A".repeat(600) } } },
    msg("a4", "a3", "2026-12-20T09:00:04.000Z", "user", [{ type: "text", text: "确认：决定使用五个 Markdown 文件。" }], { attribution: "user" }),
    custom("a5", "a4", "2026-12-20T09:00:05.000Z", "irc:incoming", "irc body", { fromLabel: "Reviewer", message: "Agent report: 记忆模块 建议加 cache" }),
    custom("a6", "a5", "2026-12-20T09:00:06.000Z", "advisor", "advisor body", { notes: [{ severity: "warning", note: "Advisor infers 记忆模块 should use SQLite" }] }),
    custom("a7", "a6", "2026-12-20T09:00:07.000Z", "omp-tabs-subsession-message", "sub body", { name: "Worker", text: "Subsession report: 记忆模块 tests pass" }),
    custom("a8", "a7", "2026-12-20T09:00:08.000Z", "omp-tabs-watch-event", "System injected watch note", { kind: "exit" }),
  ];
  // Inactive branch: b2 is replaced by b3 below; only b3 should be searchable.
  const recordsOldBranch = [
    msg("b1", null, "2026-12-21T10:00:01.000Z", "user", "How to cook 红烧肉?"),
    msg("b2", "b1", "2026-12-21T10:00:02.000Z", "assistant", [{ type: "text", text: "old secret branch 秘制配方" }]),
    msg("b3", "b1", "2026-12-21T10:00:03.000Z", "assistant", [{ type: "text", text: "Use 冰糖 and 酱油 for 红烧肉." }]),
  ];
  const recordsDup = [
    msg("d1", null, "2026-12-22T10:00:01.000Z", "user", "记忆模块 缓存 老化 讨论"),
    ...Array.from({ length: 10 }, (_, i) =>
      msg(`d${i + 2}`, i === 0 ? "d1" : `d${i + 1}`, `2026-12-22T10:00:${String(i + 2).padStart(2, "0")}.000Z`,
        "assistant", [{ type: "text", text: "记忆模块 缓存 老化 重复建议 同一话题" }])),
    msg("d20", "d12", "2026-12-22T10:01:00.000Z", "assistant", [{ type: "text", text: "记忆模块 MMR 去重 检索 不同话题" }]),
  ];
  const recordsE = [msg("e1", null, "2026-12-23T10:00:01.000Z", "user", [{ type: "text", text: "Header title session content." }])];
  const paths = {
    [A]: writeJsonl(root, A, recordsA),
    [B]: writeJsonl(root, B, recordsOldBranch),
    [D]: writeJsonl(root, D, recordsDup),
    [E]: writeJsonl(root, E, recordsE, "Header title session"),
  };
  const sessions = [
    { id: A, path: paths[A], title: "Memory design 设计", modified: Date.parse("2026-12-20T09:00:08Z"), cwd: root },
    { id: B, path: paths[B], title: "Cooking 菜谱", modified: Date.parse("2026-12-21T10:00:03Z"), cwd: root },
    { id: D, path: paths[D], title: "Duplicate topic 话题", modified: Date.parse("2026-12-22T10:01:00Z"), cwd: root },
    { id: E, path: paths[E], modified: Date.parse("2026-12-23T10:00:01Z"), cwd: root },
  ];
  writeFileSync(join(stateDir, C + ".json"), JSON.stringify({
    v: 1, parent: C, nextRef: 2, subs: [{ id: "s1", name: "Worker", sessionId: A, state: "running" }],
  }));
  const peers = [{ pid: 42424, sessionId: B, sessionFile: paths[B], title: "Cooking 菜谱" }];
  return { root, sessions, paths, peers };
}

test("mixed CJK/English tokenizer, base64 filtering and message provenance classification", () => {
  const tokens = tokenize("Buddy 记忆模块 MMR!");
  expect(tokens).toEqual(expect.arrayContaining(["buddy", "mmr", "记忆", "忆模", "模块"]));
  const dirty = "data:image/png;base64," + "A".repeat(300) + "\nkeep me " + "B".repeat(400);
  const cleaned = cleanSearchText(dirty, 300);
  expect(cleaned).toContain("[base64 omitted]");
  expect(cleaned).toContain("[long data omitted]");
  expect(cleaned.length).toBeLessThanOrEqual(300);
  expect(classifyMessageSource({ role: "user", content: "hi", attribution: "user" })).toBe("user");
  expect(classifyMessageSource({ role: "user", attribution: "agent" })).toBe("agent");
  expect(classifyMessageSource({ role: "user", parentIrc: { body: "x" } })).toBe("agent");
  expect(classifyMessageSource({ role: "assistant" })).toBe("agent");
  expect(classifyMessageSource({ role: "custom", customType: "irc:incoming" })).toBe("agent");
  expect(classifyMessageSource({ role: "custom", customType: "advisor" })).toBe("agent");
  expect(classifyMessageSource({ role: "custom", customType: "omp-tabs-subsession-message" })).toBe("agent");
  expect(classifyMessageSource({ role: "custom", customType: "omp-tabs-watch-event" })).toBe("system");
  expect(classifyMessageSource({ role: "custom", customType: "plan-mode-context" })).toBe("system");
});

test("discovery search finds mixed CJK+English active-branch results with locators and filters tool/base64 data", async () => {
  const fx = fixtures();
  const results = await searchSessions("Buddy 记忆模块", { sessions: fx.sessions, limit: 8 });
  expect(results.length).toBeGreaterThan(0);
  const first = results.find((r) => r.sessionId === A);
  expect(first).toBeTruthy();
  expect(first.title).toBe("Memory design 设计");
  expect(first.date).toBe("2026-12-20");
  expect(first.locator).toBe(`${A}#${first.turn}`);
  expect(first.excerpt).toContain("记忆模块");
  expect(formatSearchResults(results, true)).toContain(`${A}#`);
  expect(results.every((r) => r.locator === `${r.sessionId}#${r.turn}`)).toBe(true);

  const chinese = await searchSessions("红烧肉", { sessions: fx.sessions });
  expect(chinese.some((r) => r.sessionId === B)).toBe(true);
  expect(JSON.stringify(chinese)).not.toContain("old secret branch");
  expect(JSON.stringify(chinese)).not.toContain("秘制配方");

  expect(await searchSessions("largeUniqueToolOutput", { sessions: fx.sessions })).toEqual([]);
  expect(await searchSessions("QUJDREVGR0hJSktMTU5PUA", { sessions: fx.sessions })).toEqual([]);
  expect(JSON.stringify(results)).not.toContain("private reasoning");
});

test("session mode, browse mode and header title fallback behave as documented", async () => {
  const fx = fixtures();
  await expect(searchSessions("记忆模块", { sessions: fx.sessions, mode: "session" })).rejects.toThrow(/sessionId/);
  await expect(searchSessions("x", { sessions: fx.sessions, mode: "bogus" })).rejects.toThrow(/Unknown search mode/);
  const one = await searchSessions("记忆模块", { sessions: fx.sessions, mode: "session", sessionId: B });
  expect(one).toEqual([]);
  const onlyA = await searchSessions("记忆模块", { sessions: fx.sessions, mode: "session", sessionId: A, limit: 10 });
  expect(onlyA.length).toBeGreaterThan(0);
  expect(onlyA.every((r) => r.sessionId === A)).toBe(true);

  const browse = await searchSessions("", { sessions: fx.sessions, mode: "browse", limit: 5 });
  expect(browse.length).toBe(4);
  expect(browse[0].sessionId).toBe(E);
  expect(browse[0].title).toBe("Header title session");
  expect(browse[0].date).toBe("2026-12-23");
  const dates = browse.map((r) => r.ts);
  expect(dates.every((ts, i) => i === 0 || dates[i - 1] >= ts)).toBe(true);

  const browseQuery = await searchSessions("记忆模块", { sessions: fx.sessions, mode: "browse", limit: 3 });
  expect(browseQuery.length).toBeGreaterThan(0);
  expect(browseQuery.every((r, i) => i === 0 || browseQuery[i - 1].ts >= r.ts)).toBe(true);
});

test("MMR de-duplication stops one topic flooding the result list", async () => {
  const candidates = Array.from({ length: 10 }, (_, i) => ({
    id: i, score: 10 - i * 0.01, tokenSet: new Set(["记忆", "忆模", "模块", "缓存", "方案"]), excerptNorm: "same-topic",
  }));
  candidates.push({ id: 99, score: 8, tokenSet: new Set(["搜索", "mmr", "去重"]), excerptNorm: "different-topic" });
  const picked = mmrSelect(candidates, 3);
  expect(picked.map((p) => p.id)).toContain(99);
  expect(picked.filter((p) => p.excerptNorm === "same-topic")).toHaveLength(1);

  const fx = fixtures();
  const results = await searchSessions("记忆模块", { sessions: fx.sessions, limit: 5 });
  expect(results.length).toBeGreaterThan(1);
  expect(new Set(results.map((r) => r.excerpt)).size).toBe(results.length);
  expect(results.some((r) => r.excerpt.includes("MMR"))).toBe(true);
  expect(results.filter((r) => r.excerpt.includes("重复建议")).length).toBeLessThanOrEqual(1);
});

test("read_session resolves by title/PID/subId/sessionId, labels sources and scrolls context", async () => {
  const fx = fixtures();
  const byId = await readSession(A, { sessions: fx.sessions });
  expect(byId).toContain(`Session: Memory design 设计 · ${A}`);
  expect(byId).toContain("[USER]");
  expect(byId).toContain("五个 Markdown 文件");
  expect(byId).toContain("[AGENT (assistant)]");
  expect(byId).toContain("[AGENT REPORT]");
  expect(byId).toContain("[AGENT (advisor suggestion — not a user decision)]");
  expect(byId).toContain("[SYSTEM (system notification)]");
  expect(byId).not.toContain("private reasoning");
  expect(byId).not.toContain("largeUniqueToolOutput");

  expect(await readSession(`session://${B}`, { sessions: fx.sessions })).toContain("红烧肉");
  expect(resolveSessionTarget(`session://${B}`, [{ id: A, firstMessage: `Check session://${B}` }]).ok).toBe(false);
  expect(resolveSessionTarget("session://Cooking", fx.sessions).ok).toBe(false);
  const byTitle = await readSession("Cooking", { sessions: fx.sessions });
  expect(byTitle).toContain(`${B}`);
  expect(byTitle).toContain("红烧肉");
  const byPid = await readSession("42424", { sessions: fx.sessions, peers: fx.peers });
  expect(byPid).toContain(`${B}`);
  const bySubId = await readSession("s1", { sessions: fx.sessions, sessionDir: fx.root });
  expect(bySubId).toContain(`${A}`);
  const byWorker = await readSession("Worker", { sessions: fx.sessions, sessionDir: fx.root });
  expect(byWorker).toContain(`${A}`);
  const headerTitle = await readSession(E, { sessions: fx.sessions });
  expect(headerTitle).toContain("Session: Header title session");

  const around = await readSession(A, { sessions: fx.sessions, aroundTurn: 5, turns: 1 });
  expect(around).toContain("#4 [USER]");
  expect(around).toContain("#5 [AGENT REPORT]");
  expect(around).toContain("#6 [AGENT (advisor suggestion");
  expect(around).not.toContain("#1 [USER]");
  const byQuery = await readSession(A, { sessions: fx.sessions, query: "五个 Markdown", turns: 1 });
  expect(byQuery).toContain("#4 [USER]");
  expect(byQuery).toContain("五个 Markdown");
  const lastTwo = await readSession(A, { sessions: fx.sessions, turns: 2 });
  expect(lastTwo).toContain("#7 [AGENT REPORT]");
  expect(lastTwo).toContain("#8 [SYSTEM (system notification)]");
  expect(lastTwo).not.toContain("#1 [USER]");

  const catalog = [
    { id: A, path: fx.paths[A], title: "Alpha one" },
    { id: B, path: fx.paths[B], title: "Alpha two" },
  ];
  const ambiguous = resolveSessionTarget("Alpha", catalog);
  expect(ambiguous.ok).toBe(false);
  expect(ambiguous.reason).toBe("ambiguous");
  expect(ambiguous.candidates).toHaveLength(2);
  const ambiguousText = await readSession("Alpha", { sessions: catalog });
  expect(ambiguousText).toContain("Ambiguous session");
  expect(ambiguousText).toContain(A);
  expect(ambiguousText).toContain(B);
  expect(await readSession("does-not-exist", { sessions: catalog })).toContain("No saved session");
});

test("search tools register only in Buddy sessions and execute both tools", async () => {
  const fx = fixtures();
  const normal = fakePi();
  expect(installBuddySearch(normal.pi, { env: { OMP_TABS_BUDDY: "0" }, sessions: fx.sessions })).toBe(false);
  expect(normal.tools.size).toBe(0);

  const buddy = fakePi();
  expect(installBuddySearch(buddy.pi, { env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" }, sessions: fx.sessions, peers: fx.peers })).toBe(true);
  expect([...buddy.tools.keys()].sort()).toEqual(["read_session", "search_sessions"]);
  const ctx = { sessionManager: { getCwd: () => fx.root, getSessionDir: () => fx.root, getSessionId: () => A } };
  const search = await buddy.tools.get("search_sessions").execute("id", { query: "Buddy 记忆模块", limit: 2 }, undefined, undefined, ctx);
  expect(search.content[0].text).toContain(A + "#");
  expect(search.content[0].text).toContain("Memory design 设计");
  const read = await buddy.tools.get("read_session").execute("id", { target: A, aroundTurn: 4, turns: 0 }, undefined, undefined, ctx);
  expect(read.content[0].text).toContain("USER");
  expect(read.content[0].text).toContain("五个 Markdown");
  const readPid = await buddy.tools.get("read_session").execute("id", { target: "42424" }, undefined, undefined, ctx);
  expect(readPid.content[0].text).toContain(B);
  expect(sourceLabel({ source: "user" })).toBe("USER");
});

test("search caches by file size/mtime, invalidates on update and supports clearSearchCache", async () => {
  clearSearchCache();
  const root = dir();
  const file = writeJsonl(root, A, [
    msg("m1", null, "2026-12-20T09:00:01.000Z", "user", "alpha unique keyword"),
  ], "Cache test");
  const sessions = [{ id: A, path: file, title: "Cache test", modified: Date.parse("2026-12-20T09:00:01Z"), cwd: root }];
  const first = await searchSessions("alpha", { sessions });
  expect(first).toHaveLength(1);
  // Rewrite with new content and bump mtime explicitly to guarantee invalidation.
  writeJsonl(root, A, [
    msg("m1", null, "2026-12-20T09:00:01.000Z", "user", "beta updated keyword"),
  ], "Cache test");
  const later = new Date(Date.now() + 5000);
  utimesSync(file, later, later);
  expect(await searchSessions("alpha", { sessions })).toEqual([]);
  const second = await searchSessions("beta", { sessions });
  expect(second).toHaveLength(1);
  clearSearchCache();
  const third = await searchSessions("beta", { sessions });
  expect(third).toHaveLength(1);
});

test("fast-skip of huge toolResult preserves branch linkage and readSession notes tail truncation", async () => {
  clearSearchCache();
  const root = dir();
  const huge = "TOOLBODY_" + "Z".repeat(24 * 1024);
  const file = writeJsonl(root, A, [
    msg("u1", null, "2026-12-20T09:00:01.000Z", "user", "alphaBeforeTool marker"),
    { type: "message", id: "t1", parentId: "u1", timestamp: "2026-12-20T09:00:02.000Z", message: { role: "toolResult", toolName: "bash", content: huge } },
    msg("a1", "t1", "2026-12-20T09:00:03.000Z", "assistant", "omegaAfterTool marker"),
  ], "Large tool test");
  const sessions = [{ id: A, path: file, title: "Large tool test", modified: Date.parse("2026-12-20T09:00:03Z"), cwd: root }];
  expect(await searchSessions("alphaBeforeTool", { sessions })).toHaveLength(1);
  expect(await searchSessions("omegaAfterTool", { sessions })).toHaveLength(1);
  expect(await searchSessions("TOOLBODY_", { sessions })).toEqual([]);

  const tail = await readSession(A, { sessions, maxFullBytes: 1024, tailBytes: 2048, en: true });
  expect(tail).toContain("recent tail only");
  expect(tail).toContain("omegaAfterTool marker");
  expect(tail).not.toContain("alphaBeforeTool marker");
});

test("empty-query browse mode stops early once enough newer sessions are loaded", async () => {
  clearSearchCache();
  const total = 25;
  const sessions = [];
  const entriesByPath = new Map();
  for (let i = 0; i < total; i++) {
    const id = `00000000-0000-4000-8000-${String(i).padStart(12, "0")}`;
    const path = `/virtual/${id}.jsonl`;
    const ts = Date.parse("2026-12-01T00:00:00Z") + i * 3600_000;
    sessions.push({ id, path, title: `Session ${i}`, modified: ts });
    entriesByPath.set(path, [
      { type: "session", id, timestamp: new Date(ts).toISOString() },
      msg("m1", null, new Date(ts).toISOString(), "user", `content ${i}`),
    ]);
  }
  // Shuffle order to verify catalog sorting handles unsorted input.
  sessions.reverse();
  let calls = 0;
  const results = await searchSessions("", {
    sessions,
    mode: "browse",
    limit: 3,
    loadEntries: async (p) => {
      calls++;
      return entriesByPath.get(p);
    },
  });
  expect(results).toHaveLength(3);
  expect(results.map((r) => r.title)).toEqual(["Session 24", "Session 23", "Session 22"]);
  expect(calls).toBeLessThan(total);
});
