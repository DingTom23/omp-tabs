import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  MEMORY_FILES, appendMemoryEntry, atomicWrite, deferMemory, hasOnboardingNotes, initMemory, installMemoryTool, listMemory,
  memoryAction, memoryDirFor, memoryPages, memorySummary, readMemoryEntries, readMemoryFile, resolveMemory,
  updateMemoryEntry,
} from "../src/omp-tabs-buddy-memory.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});
function sessionDir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-memory-"));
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

test("atomicWrite treats a successful Windows rename fallback as success, not failure", () => {
  const dir = sessionDir();
  const file = join(dir, "fallback.md");
  expect(() => atomicWrite(file, "fallback body\n", { rename: () => { throw new Error("EPERM"); } })).not.toThrow();
  expect(readFileSync(file, "utf8")).toBe("fallback body\n");
  expect(readdirSync(dir).filter((name) => name.includes(".tmp-"))).toEqual([]);

  const broken = join(dir, "broken.md");
  expect(() => atomicWrite(broken, "x", { write: () => { throw new Error("disk full"); } })).toThrow("disk full");
  expect(existsSync(broken)).toBe(false);
});

test("all five Markdown ledgers are initialized, readable and human editable", () => {
  const dir = sessionDir();
  const memoryDir = initMemory(dir);
  expect(memoryDir).toBe(join(dir, ".omp-tabs-buddy", "memory"));
  expect(memoryDir).toBe(memoryDirFor(dir, {}));
  for (const file of MEMORY_FILES) {
    const path = join(memoryDir, file + ".md");
    expect(existsSync(path)).toBe(true);
    const raw = readFileSync(path, "utf8");
    expect(raw.startsWith("# ")).toBe(true);
    expect(readMemoryFile(dir, file)).toBe(raw);
  }
  const pages = memoryPages(dir, true);
  expect(pages.map((p) => p.file)).toEqual(MEMORY_FILES);
  expect(pages.map((p) => p.name)).toEqual(["Identity", "Project", "Decisions", "WorkThreads", "Deferred ideas"]);
  expect(memoryPages(dir, false).map((p) => p.name)).toEqual(["身份", "项目", "决定", "未决事项", "暂缓想法"]);
  expect(listMemory(dir).files.every((f) => Array.isArray(f.entries))).toBe(true);
});

test("append preserves date, source citation and explicit confirmation on every ledger", () => {
  const dir = sessionDir();
  const identity = memoryAction(dir, "append", {
    file: "identity", title: "Working style", text: "Prefers concise updates.",
    source: "user message", confirmation: "user", date: "2026-12-29",
  });
  expect(identity.entry.confirmation).toBe("user");
  expect(identity.entry.source).toBe("user message");
  expect(identity.entry.date).toBe("2026-12-29");

  const project = appendMemoryEntry(dir, "project", { title: "Stack", text: "Go launcher + Bun extension.", source: "README", confirmation: "agent" });
  expect(readMemoryEntries(dir, "project")[0].title).toBe("Stack");

  const decision = appendMemoryEntry(dir, "decisions", {
    title: "Keep storage in sessionDir", text: "Never create JSON files in the Git root.",
    source: "11111111-1111-4111-8111-111111111111#7", confirmation: "user-confirmed", date: "2026-12-29",
  });
  expect(decision.confirmation).toBe("user");
  const suggestion = appendMemoryEntry(dir, "decisions", {
    title: "Maybe add a cache", text: "Agent proposal only.", source: "11111111-1111-4111-8111-111111111111#8", confirmation: "agent",
  });
  expect(suggestion.confirmation).toBe("agent");
  const inferred = appendMemoryEntry(dir, "decisions", {
    title: "Advisor thought", text: "Inferred from logs.", source: "advisor", confirmation: "advisor",
  });
  expect(inferred.confirmation).toBe("advisor");

  const thread = appendMemoryEntry(dir, "open", {
    title: "Buddy Phase 2", text: "Implementation notes.", goal: "Finish four modules",
    conclusion: "Observe/search/memory/relay decoupled", questions: "Relay steer guard; context budget",
    sessions: "11111111-1111-4111-8111-111111111111, 22222222-2222-4222-8222-222222222222",
    source: "11111111-1111-4111-8111-111111111111#3", confirmation: "user",
  });
  expect(thread.sessions).toHaveLength(2);
  expect(thread.questions).toEqual(["Relay steer guard", "context budget"]);
  expect(thread.status).toBe("open");

  const later = memoryAction(dir, "defer", {
    title: "Voice notes", text: "Could capture quick voice memos.", reason: "Focus on Phase 2 first",
    revisitWhen: "After Buddy relay is stable", source: "11111111-1111-4111-8111-111111111111#10",
    sessions: "11111111-1111-4111-8111-111111111111", confirmation: "agent",
  });
  expect(later.entry.revisitWhen).toBe("After Buddy relay is stable");
  expect(later.entry.reason).toBe("Focus on Phase 2 first");
  const laterText = readMemoryFile(dir, "later");
  expect(laterText).toContain("Reason: Focus on Phase 2 first");
  expect(laterText).toContain("Revisit when: After Buddy relay is stable");
  expect(laterText).toContain("Source: 11111111-1111-4111-8111-111111111111#10");

  expect(readMemoryFile(dir, "decisions")).toContain("Source: 11111111-1111-4111-8111-111111111111#7");
  expect(readMemoryFile(dir, "decisions")).toContain("Date: 2026-12-29");
  expect(readMemoryFile(dir, "open")).toContain("Sessions: 11111111-1111-4111-8111-111111111111, 22222222-2222-4222-8222-222222222222");
  const listed = memoryAction(dir, "list");
  expect(listed.text).toContain("identity.md (1)");
  expect(listed.text).toContain("WT-");
});

test("source and defer trigger are mandatory and update keeps untouched blocks intact", () => {
  const dir = sessionDir();
  expect(() => appendMemoryEntry(dir, "decisions", { title: "No source", text: "x" })).toThrow(/source/);
  expect(() => deferMemory(dir, { title: "No trigger", reason: "r", source: "s#1" })).toThrow(/revisitWhen/);
  expect(() => deferMemory(dir, { title: "No reason", revisitWhen: "later", source: "s#1" })).toThrow(/reason/);

  appendMemoryEntry(dir, "identity", { title: "One", text: "first", source: "u" });
  const two = appendMemoryEntry(dir, "identity", { title: "Two", text: "", source: "u" });
  const before = readMemoryFile(dir, "identity");
  updateMemoryEntry(dir, "identity", two.id, { title: "Two updated", text: "second body" });
  const after = readMemoryFile(dir, "identity");
  expect(after).toContain("One");
  expect(after).toContain("first");
  expect(after).toContain("Two updated");
  expect(after).toContain("second body");
  expect(before).toContain("Two");
});

test("open WorkThreads update/resolve preserves many-to-many sessions and resolutions", () => {
  const dir = sessionDir();
  const thread = appendMemoryEntry(dir, "open", {
    title: "Attention ledger", goal: "Track open threads", conclusion: "Early draft",
    questions: "How to rank?", sessions: "sess-a, sess-b", source: "sess-a#1", confirmation: "agent",
  });
  const updated = updateMemoryEntry(dir, "open", thread.id, {
    conclusion: "Ranked by recency", questions: "Which trigger?", sessions: ["sess-a", "sess-b", "sess-c"],
    text: "Updated notes", confirmation: "user",
  });
  expect(updated.sessions).toEqual(["sess-a", "sess-b", "sess-c"]);
  expect(updated.conclusion).toBe("Ranked by recency");
  expect(updated.questions).toEqual(["Which trigger?"]);
  expect(updated.status).toBe("open");
  const openRaw = readMemoryFile(dir, "open");
  expect(openRaw).not.toContain("- revisitwhen:");
  expect(openRaw).not.toContain("- openquestions:");
  expect(openRaw).toContain("- Open questions: Which trigger?");
  const resolved = resolveMemory(dir, thread.id, { resolution: "Shipped", source: "sess-c#4" });
  expect(resolved.status).toBe("resolved");
  expect(resolved.resolution).toBe("Shipped");
  expect(readMemoryFile(dir, "open")).toContain("Status: resolved");
});

test("decisions are append-only: an update preserves the original human-confirmed decision", () => {
  const dir = sessionDir();
  const human = appendMemoryEntry(dir, "decisions", {
    title: "Never store state in project root", text: "User confirmed this boundary.",
    source: "sess#1", confirmation: "user",
  });
  updateMemoryEntry(dir, "decisions", human.id, {
    text: "Agent wants to overwrite with a cache rule", source: "sess#2",
  });
  const raw = readMemoryFile(dir, "decisions");
  expect(raw).toContain(human.id);
  expect(raw).toContain("User confirmed this boundary.");
  expect(raw).toContain("Supersedes: " + human.id);
  expect(raw).toContain("Confirmation: user");
  expect(raw).toContain("Confirmation: agent");
  const entries = readMemoryEntries(dir, "decisions");
  expect(entries.filter((e) => e.id === human.id)).toHaveLength(1);
  expect(entries.find((e) => e.id === human.id).body).toContain("User confirmed this boundary.");
  expect(() => resolveMemory(dir, human.id)).toThrow(/append-only/);
});

test("memory summary keeps user/agent/advisor labels distinct and respects maxChars", () => {
  const dir = sessionDir();
  appendMemoryEntry(dir, "decisions", { title: "User decision", text: "Keep existing API.", source: "s#1", confirmation: "user", date: "2026-12-01" });
  appendMemoryEntry(dir, "decisions", { title: "Agent idea", text: "Rewrite storage.", source: "s#2", confirmation: "agent", date: "2026-12-02" });
  appendMemoryEntry(dir, "decisions", { title: "Advisor inference", text: "Likely refactor.", source: "s#3", confirmation: "advisor", date: "2026-12-03" });
  appendMemoryEntry(dir, "open", {
    title: "Context budget", goal: "Stay small", conclusion: "Cap blocks", questions: "How many chars?",
    sessions: "s#1, s#2", source: "s#4", confirmation: "user",
  });
  const summary = memorySummary(dir);
  expect(summary).toContain("[user] 2026-12-01 User decision");
  expect(summary).toContain("[agent] 2026-12-02 Agent idea");
  expect(summary).toContain("[advisor] 2026-12-03 Advisor inference");
  expect(summary).toContain("user-confirmed=用户明确确认");
  expect(summary).toContain("agent-suggestion=Agent 建议");
  expect(summary).toContain("advisor-inference=顾问推断");
  expect(summary).toContain("Open WorkThreads (1)");
  expect(summary).toContain("goal=Stay small");
  expect(summary).toContain("sessions=s#1,s#2");
  const huge = memorySummary(dir, { maxChars: 260 });
  expect(huge.length).toBeLessThanOrEqual(260);
});

test("onboarding readiness requires both project.md and open.md notes", () => {
  const dir = sessionDir();
  expect(hasOnboardingNotes(dir)).toBe(false);
  appendMemoryEntry(dir, "project", { title: "Overview", text: "A Go/Bun launcher.", source: "README" });
  expect(hasOnboardingNotes(dir)).toBe(false);
  appendMemoryEntry(dir, "open", { title: "Current thread", goal: "Ship", source: "s#1" });
  expect(hasOnboardingNotes(dir)).toBe(true);
});

test("project_memory tool registers only for Buddy sessions and dispatches all actions", async () => {
  const dir = sessionDir();
  const normal = fakePi();
  expect(installMemoryTool(normal.pi, { env: { OMP_TABS_BUDDY: "0" } })).toBe(false);
  expect(normal.tools.size).toBe(0);

  const buddy = fakePi();
  const writes = [];
  expect(installMemoryTool(buddy.pi, { env: { OMP_TABS_BUDDY: "1" }, onWrite: (info) => writes.push(info) })).toBe(true);
  const tool = buddy.tools.get("project_memory");
  expect(tool.description).toContain("append-only");
  const ctx = { sessionManager: { getSessionDir: () => dir, getSessionId: () => "sess-tool" } };
  const call = async (params) => (await tool.execute("id", params, undefined, undefined, ctx)).content[0].text;

  expect(await call({ action: "append", file: "project", title: "Overview", text: "Project notes", source: "README", confirmation: "agent" }))
    .toContain("Saved");
  expect(await call({ action: "append", file: "open", title: "Thread", goal: "Goal", source: "sess-tool#1", confirmation: "user" }))
    .toContain("Saved");
  expect(await call({ action: "update", file: "open", id: readMemoryEntries(dir, "open")[0].id, conclusion: "Done soon" }))
    .toContain("Updated");
  expect(await call({ action: "defer", title: "Later thing", reason: "busy", revisitWhen: "next week", source: "sess-tool#2" }))
    .toContain("Deferred");
  expect(await call({ action: "resolve", id: readMemoryEntries(dir, "open")[0].id, resolution: "Finished" }))
    .toContain("Resolved");
  expect(await call({ action: "list" })).toContain("project.md");
  expect(await call({ action: "read", file: "project" })).toContain("Project notes");
  expect(writes.length).toBeGreaterThanOrEqual(4);
  expect(writes[0].sessionDir).toBe(dir);
  await expect(call({ action: "append", file: "decisions", title: "No source", text: "x" })).rejects.toThrow(/source/);
});
