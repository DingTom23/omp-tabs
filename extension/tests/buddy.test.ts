import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, dirname, join } from "node:path";
import {
  BUDDY_ACTIVE_TOOLS, BUDDY_CONTEXT_MARKER, BUDDY_CONTEXT_MAX_CHARS, BUDDY_ESSENTIAL_TOOLS, BUDDY_MEMORY_MARKER,
  BUDDY_ONBOARDING_MARKER, BUDDY_ONBOARDING_TEXT, BUDDY_PROMPT, BUDDY_PROMPT_MARKER, applyBuddySystemPrompt,
  buddyConfigPath, buddyStatusSummary, buildBuddyContext, installBuddy, isBuddyMcpServerAllowed, markBuddyOnboarded,
  normalizeBuddyMcpServers, parseBuddyAction, parseBuddyCommand, readBuddyConfig, readBuddyMcpConfig,
  readBuddyOnboarded, saveBuddyMcpConfig,
} from "../src/omp-tabs-buddy.ts";
import { createRelayGuard } from "../src/omp-tabs-buddy-relay.ts";
import { appendMemoryEntry, readMemoryEntries } from "../src/omp-tabs-buddy-memory.ts";
import { projectMemoryDir, projectMemoryFile } from "../src/omp-tabs-memory.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const dir of temp) rmSync(dir, { recursive: true, force: true });
  temp.clear();
});
function dir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-buddy-"));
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

function host({ sessionDir = dir(), sessionId = "11111111-2222-3333-4444-555555555555", env = {}, kind = "main", mode = "tui", options = {}, sessionName: initialName = "", activeTools: initialActiveTools, allTools: initialAllTools, cwd: initialCwd } = {}) {
  const handlers = new Map();
  const commands = new Map();
  const tools = new Map();
  const notices = [];
  const customViews = [];
  let sessionName = initialName;
  let activeTools = initialActiveTools ?? [...BUDDY_ACTIVE_TOOLS, "bash", "edit", "write", "task", "mcp__rea_scan"];
  const allTools = initialAllTools ?? activeTools.map((name) => ({ name }));
  const pi = {
    typebox: { Type: T },
    on: (name, fn) => {
      handlers.set(name, [...(handlers.get(name) ?? []), fn]);
      return pi;
    },
    registerCommand: (name, command) => commands.set(name, command),
    registerTool: (tool) => tools.set(tool.name, tool),
    getSessionName: () => sessionName,
    setSessionName: (name) => { sessionName = String(name ?? ""); },
    getAllTools: () => allTools,
    getActiveTools: () => [...activeTools],
    setActiveTools: async (next) => { activeTools = [...next]; },
  };
  const channel = join(dir(), "tab.close");
  const handle = installBuddy(pi, channel, env, options);
  const ctx = {
    mode,
    agent: { kind },
    cwd: initialCwd ?? dir(),
    sessionManager: {
      getSessionId: () => sessionId,
      getSessionDir: () => sessionDir,
      getCwd: () => ctx.cwd,
    },
    ui: {
      notify: (text, level) => notices.push({ text, level }),
      custom: (factory) => {
        const view = factory({ requestRender() {}, size: () => ({ rows: 20 }) }, { fg: (_c, s) => s }, {}, () => {});
        customViews.push(view);
        return undefined;
      },
    },
  };
  const run = async (args, override) => {
    const c = override ?? ctx;
    await commands.get("buddy").handler(args, c);
  };
  const fire = (name, ev = {}, override) => {
    let last;
    for (const fn of handlers.get(name) ?? []) {
      const result = fn(ev, override ?? ctx);
      if (result !== undefined) last = result;
    }
    return last;
  };
  return {
    channel, commands, tools, notices, customViews, ctx, run, fire, handle,
    sessionName: () => sessionName,
    activeTools: () => [...activeTools],
  };
}

test("buddy command writes atomic control packets for every lifecycle action", async () => {
  const h = host();
  expect(h.commands.get("buddy")?.description).toBe("Open or manage the project Buddy");
  const cases = [
    ["", "open"],
    ["open", "open"],
    ["pause", "pause"],
    ["resume", "resume"],
    ["reset", "reset"],
    ["delete", "delete"],
    ["delete --purge", "purge"],
    ["  RESET  ", "reset"],
  ];
  for (const [args, action] of cases) {
    await h.run(args);
    const file = h.channel + ".buddy";
    expect(existsSync(file)).toBe(true);
    expect(existsSync(file + ".tmp")).toBe(false);
    expect(JSON.parse(readFileSync(file, "utf8"))).toEqual({
      v: 1,
      action,
      sessionDir: h.ctx.sessionManager.getSessionDir(),
    });
    rmSync(file);
  }
  expect(h.notices).toEqual([]);
});

test("buddy command rejects unknown arguments and ignores subagents or non-tui sessions", async () => {
  const h = host();
  await h.run("delete --everything");
  await h.run("nonsense");
  expect(existsSync(h.channel + ".buddy")).toBe(false);
  expect(h.notices.map((n) => n.text)).toEqual([
    "/buddy [open|memory|settings|mcp|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]",
    "/buddy [open|memory|settings|mcp|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]",
  ]);
  expect(h.notices.every((n) => n.level === "warning")).toBe(true);
  h.notices.length = 0;

  await h.run("open", { ...h.ctx, agent: { kind: "sub" } });
  await h.run("open", { ...h.ctx, mode: "print" });
  expect(existsSync(h.channel + ".buddy")).toBe(false);

  await h.run("status", { ...h.ctx, agent: { kind: "sub" } });
  expect(h.notices).toEqual([]);
});

test("parseBuddyAction accepts only the documented subcommands", () => {
  expect(parseBuddyAction(undefined)).toBe("open");
  expect(parseBuddyAction("")).toBe("open");
  expect(parseBuddyAction("pause")).toBe("pause");
  expect(parseBuddyAction("resume")).toBe("resume");
  expect(parseBuddyAction("reset")).toBe("reset");
  expect(parseBuddyAction("memory")).toBe("memory");
  expect(parseBuddyAction("memory now")).toBeUndefined();
  expect(parseBuddyAction("settings")).toBe("settings");
  expect(parseBuddyAction("settings now")).toBeUndefined();
  expect(parseBuddyAction("status")).toBe("status");
  expect(parseBuddyAction("delete")).toBe("delete");
  expect(parseBuddyAction("delete --purge")).toBe("purge");
  expect(parseBuddyAction("purge")).toBe("purge");
  expect(parseBuddyAction("open now")).toBeUndefined();
  expect(parseBuddyAction("delete --keep")).toBeUndefined();
  expect(parseBuddyAction("other")).toBeUndefined();
  expect(parseBuddyCommand("rename 小智 2")).toEqual({ action: "rename", name: "小智 2" });
  expect(parseBuddyCommand("rename   ")).toBeUndefined();
  expect(parseBuddyCommand("jump 11111111-2222-3333-4444-555555555555#12")).toEqual({
    action: "jump", target: "11111111-2222-3333-4444-555555555555", turn: 12,
  });
  expect(parseBuddyCommand("jump not-a-uuid")).toBeUndefined();
  expect(parseBuddyAction("mcp")).toBe("mcp");
  expect(parseBuddyCommand("mcp")).toEqual({ action: "mcp", op: "list", names: [] });
  expect(parseBuddyCommand("mcp status")).toEqual({ action: "mcp", op: "list", names: [] });
  expect(parseBuddyCommand("mcp on cairn rea")).toEqual({ action: "mcp", op: "on", names: ["cairn", "rea"] });
  expect(parseBuddyCommand("mcp off cairn")).toEqual({ action: "mcp", op: "off", names: ["cairn"] });
  expect(parseBuddyCommand("mcp only cairn")).toEqual({ action: "mcp", op: "only", names: ["cairn"] });
  expect(parseBuddyCommand("mcp all")).toEqual({ action: "mcp", op: "all", names: [] });
  expect(parseBuddyCommand("mcp none")).toEqual({ action: "mcp", op: "none", names: [] });
  expect(parseBuddyCommand("mcp reset")).toEqual({ action: "mcp", op: "none", names: [] });
  expect(parseBuddyCommand("mcp bogus")).toEqual({ action: "mcp", op: "unknown", rawOp: "bogus", names: [] });
});

test("status reports name, proactivity, pause state and storage path without touching control files", async () => {
  const sessionDir = dir();
  mkdirSync(join(sessionDir, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(
    buddyConfigPath(sessionDir),
    JSON.stringify({
      version: 1,
      enabled: true,
      sessionId: "11111111-2222-3333-4444-555555555555",
      name: "小伴",
      proactivity: "quiet",
      paused: true,
      createdAt: 1,
    })
  );
  expect(readBuddyConfig(sessionDir)).toEqual({
    name: "小伴",
    proactivity: "quiet",
    paused: true,
    enabled: true,
  });
  const h = host({ sessionDir });
  await h.run("status");
  const statusFile = h.channel + ".buddy";
  expect(existsSync(statusFile)).toBe(true);
  expect(JSON.parse(readFileSync(statusFile, "utf8"))).toEqual({ v: 1, action: "status", sessionDir });
  rmSync(statusFile);
  expect(h.notices).toHaveLength(1);
  expect(h.notices[0].level).toBe("info");
  const text = h.notices[0].text;
  expect(text).toContain("小伴");
  expect(text).toContain("quiet");
  expect(text).toContain("paused: yes");
  expect(text).toContain(join(sessionDir, ".omp-tabs-buddy"));

  const zh = host({ sessionDir, env: { OMP_TABS_LANG: "zh" } });
  expect(zh.commands.get("buddy")?.description).toBe("打开或管理项目搭档 Buddy");
  await zh.run("status");
  expect(zh.notices[0].text).toContain("主动程度：安静（quiet）");
  expect(zh.notices[0].text).toContain("已暂停：是");
  expect(zh.notices[0].text).toContain(join(sessionDir, ".omp-tabs-buddy"));
  expect(existsSync(zh.channel + ".buddy")).toBe(true);
  rmSync(zh.channel + ".buddy");

  // Missing or corrupt files fall back to safe defaults.
  const empty = dir();
  expect(readBuddyConfig(empty)).toEqual({ name: "Buddy", proactivity: "balanced", paused: false, enabled: false });
  mkdirSync(join(empty, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(buddyConfigPath(empty), "{not json");
  expect(buddyStatusSummary(empty, true)).toContain("Buddy");
  expect(buddyStatusSummary(empty, true)).toContain("balanced");
  expect(buddyStatusSummary(empty, true)).toContain("storage:");
});

test("the Buddy process gets a concise identity prompt, normal sessions do not", () => {
  const buddy = host({ env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" } });
  const base = { systemPrompt: ["base prompt"] };
  const out = buddy.fire("before_agent_start", base);
  expect(out.systemPrompt.slice(0, 2)).toEqual([BUDDY_PROMPT, "base prompt"]);
  expect(out.systemPrompt[2]).toContain(BUDDY_CONTEXT_MARKER);
  expect(BUDDY_PROMPT).toContain(BUDDY_PROMPT_MARKER);
  expect(BUDDY_PROMPT).toContain("long-lived companion");
  expect(BUDDY_PROMPT.toLowerCase()).toContain("project progress");
  expect(BUDDY_PROMPT.toLowerCase()).toContain("continuity");
  expect(BUDDY_PROMPT).toContain("verify with read-only tools");
  expect(BUDDY_PROMPT).toContain("NOT a generic coding assistant");
  expect(BUDDY_PROMPT).toContain("NEVER recite a brochure/list of your tools");
  expect(BUDDY_PROMPT).toContain("message_session");
  expect(BUDDY_PROMPT).toContain("create_session");
  expect(BUDDY_PROMPT).toContain("self-contained");
  expect(BUDDY_PROMPT).toContain("provider/model-id");
  expect(BUDDY_PROMPT).toContain("low-cost model");
  expect(BUDDY_PROMPT).toContain("ordinary Worker sessions");
  expect(BUDDY_PROMPT).toContain("never authorizes an expensive model");
  expect(BUDDY_PROMPT).toContain("Context serves the user");
  expect(BUDDY_PROMPT).toContain("do not delegate for the sake of delegating");
  expect(BUDDY_PROMPT).toContain("product defaults");
  expect(BUDDY_PROMPT).toContain("Never deliver 'edit your local personal config");
  expect(BUDDY_PROMPT).toContain("reasoning_effort");
  expect(BUDDY_PROMPT).toContain("stable identity");
  expect(BUDDY_PROMPT).toContain("sessionId (or the short id shown in project_overview)");
  expect(BUDDY_PROMPT).toContain("NEVER use the tab display number #N as a durable identity");
  expect(BUDDY_PROMPT).toContain("renumbers when tabs close");
  expect(BUDDY_PROMPT).toContain("message_session wakes dormant/closed saved sessions by sessionId");
  expect(BUDDY_ONBOARDING_TEXT).toContain("Do NOT give a self-introduction");
  expect(BUDDY_ONBOARDING_TEXT).toContain("empty, non-git, or scratch directory");
  // Already injected and unchanged: never duplicate on later turns.
  expect(buddy.fire("before_agent_start", out)).toBeUndefined();
  // Subagents and malformed prompts are left alone.
  expect(buddy.fire("before_agent_start", base, { ...buddy.ctx, agent: { kind: "sub" } })).toBeUndefined();
  expect(buddy.fire("before_agent_start", { systemPrompt: "base" })).toBeUndefined();

  const normal = host({ env: { OMP_TABS_LANG: "en" } });
  expect(normal.fire("before_agent_start", base)).toBeUndefined();
  const other = host({ env: { OMP_TABS_BUDDY: "0" } });
  expect(other.fire("before_agent_start", base)).toBeUndefined();

  // Existing unrelated blocks are preserved after BUDDY_PROMPT.
  const tagged = host({ env: { OMP_TABS_BUDDY: "1" } });
  const res = tagged.fire("before_agent_start", { systemPrompt: ["a", "b"] });
  expect(res.systemPrompt.slice(0, 3)).toEqual([BUDDY_PROMPT, "a", "b"]);
  expect(res.systemPrompt[3]).toContain(BUDDY_CONTEXT_MARKER);
});

test("applyBuddySystemPrompt replaces OMP coding-assistant persona while preserving runtime and MCP blocks", () => {
  const combined = [
    "You are omp's trusted coding assistant.\n\n# Engineering\n- Delete deadweight.\n\n⁂ Runtime\n\n# Internal URLs\n- agent://<id>",
    "# Tool Policy\n- Keep MCP instructions",
  ];
  const out = applyBuddySystemPrompt(combined, { memoryBlock: "MEM", volatileBlock: "VOL" });
  expect(out[0]).toBe(BUDDY_PROMPT);
  expect(out[1]).toContain("# Internal URLs");
  expect(out[1]).not.toContain("trusted coding assistant");
  expect(out[1]).not.toContain("# Engineering");
  expect(out[2]).toBe("# Tool Policy\n- Keep MCP instructions");
  expect(out[3]).toBe("MEM");
  expect(out[4]).toBe("VOL");

  const standalone = [
    "You are omp's trusted coding assistant.\n\n# Engineering\n- Write code.",
    "# Tool Inventory\nread, bash, write",
  ];
  const out2 = applyBuddySystemPrompt(standalone, { volatileBlock: "VOL" });
  expect(out2).toEqual([BUDDY_PROMPT, "# Tool Inventory\nread, bash, write", "VOL"]);
});

test("/buddy memory opens a five-file read-only viewer without touching launcher control files", async () => {
  const sessionDir = dir();
  appendMemoryEntry(sessionDir, "decisions", {
    title: "Use sessionDir", text: "Keep Buddy state out of the Git root.",
    source: "s#1", confirmation: "user",
  });
  const h = host({ sessionDir, env: { OMP_TABS_LANG: "en" } });
  await h.run("memory");
  expect(existsSync(h.channel + ".buddy")).toBe(false);
  expect(h.customViews).toHaveLength(1);
  const view = h.customViews[0];
  const first = view.render(100).join("\n");
  expect(first).toContain("Buddy memory (5)");
  expect(first).toContain("Identity");
  expect(first).toContain("Decisions");
  expect(first).toContain("WorkThreads");
  // Tabs order: identity, project, decisions, open, later.
  view.handleInput("\x1b[C");
  view.handleInput("\x1b[C");
  const decisions = view.render(100).join("\n");
  expect(decisions).toContain("Use sessionDir");
  expect(decisions).toContain("Keep Buddy state out of the Git root.");
});

test("Buddy context injects snapshot, memory summary and onboarding, then stops onboarding once marked", () => {
  const sessionDir = dir();
  mkdirSync(join(sessionDir, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(buddyConfigPath(sessionDir), JSON.stringify({
    version: 1, enabled: true, sessionId: "11111111-2222-3333-4444-555555555555",
    name: "小伴", proactivity: "balanced", paused: false, onboarded: false, createdAt: 1,
  }));
  appendMemoryEntry(sessionDir, "decisions", {
    title: "Storage boundary", text: "Never write json into the project root.",
    source: "sess#2", confirmation: "user",
  });
  appendMemoryEntry(sessionDir, "decisions", {
    title: "Cache idea", text: "Agent suggested a cache.", source: "sess#3", confirmation: "agent",
  });
  appendMemoryEntry(sessionDir, "open", {
    title: "Phase 2 modules", goal: "Ship four decoupled modules", conclusion: "In progress",
    questions: "Relay limits", sessions: "sess#1", source: "sess#4", confirmation: "user",
  });
  mkdirSync(projectMemoryDir(sessionDir), { recursive: true });
  writeFileSync(projectMemoryFile(sessionDir), "- Repo uses bun test for extension tests.\n");
  const h = host({
    sessionDir, env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" },
    options: {
      selfPid: 1, maxContextChars: 2400,
      git: { isRepo: true, branch: "feat/buddy", dirty: 1, changes: ["a.go"], recent: ["abc1234 2026-12-28 add snapshot"] },
    },
  });
  const controlDir = dirname(h.channel);
  writeFileSync(join(controlDir, "1.close.id"), "aaaaaaaa-1111-4111-8111-111111111111");
  writeFileSync(join(controlDir, "1.close.state"), JSON.stringify({ v: 1, seq: 1, state: "working", mode: "working", recent: [] }));
  const out = h.fire("before_agent_start", { systemPrompt: ["base"] });
  const memoryBlock = out.systemPrompt.find((block) => block.includes(BUDDY_MEMORY_MARKER));
  const dynamic = out.systemPrompt.find((block) => block.includes(BUDDY_CONTEXT_MARKER));
  expect(memoryBlock).toBeTruthy();
  expect(dynamic).toBeTruthy();
  expect(out.systemPrompt.indexOf(memoryBlock)).toBeLessThan(out.systemPrompt.indexOf(dynamic));
  expect(dynamic).toContain("Branch: feat/buddy · dirty 1 (a.go)");
  expect(dynamic).toContain("[working]");
  expect(dynamic).toContain("abc1234 2026-12-28 add snapshot");
  expect(memoryBlock).toContain("Storage boundary");
  expect(memoryBlock).toContain("用户明确确认");
  expect(memoryBlock).toContain("compact");
  expect(memoryBlock).toContain("Cache idea");
  expect(memoryBlock).toContain("Phase 2 modules");
  expect(memoryBlock).toContain("Project Agent MEMORY.md (read-only)");
  expect(memoryBlock).toContain("bun test for extension tests");
  // Single verify-before-claim rule lives in BUDDY_PROMPT only, not duplicated in memoryBlock.
  expect(memoryBlock.toLowerCase()).not.toContain("verify with read-only tools");
  expect(dynamic).toContain(BUDDY_ONBOARDING_MARKER);
  expect(dynamic).toContain("project_overview");
  expect(dynamic).toContain("search_sessions");
  expect(dynamic).toContain("README");
  expect(dynamic).toContain("project.md");
  expect(dynamic).toContain("open.md");
  expect(out.systemPrompt.filter((block) => String(block).includes(BUDDY_CONTEXT_MARKER))).toHaveLength(1);
  expect(out.systemPrompt.filter((block) => String(block).includes(BUDDY_MEMORY_MARKER))).toHaveLength(1);

  // Repeated turns replace the volatile block rather than stacking snapshots.
  const second = h.fire("before_agent_start", out);
  if (second) {
    expect(second.systemPrompt.filter((block) => String(block).includes(BUDDY_CONTEXT_MARKER))).toHaveLength(1);
    expect(second.systemPrompt.filter((block) => String(block).includes(BUDDY_MEMORY_MARKER))).toHaveLength(1);
  }

  // Huge memory files stay bounded by maxChars.
  appendMemoryEntry(sessionDir, "project", { title: "Huge", text: "x".repeat(20000), source: "u" });
  const bounded = buildBuddyContext({
    sessionDir, cwd: h.ctx.cwd, controlDir, env: { OMP_TABS_BUDDY: "1" },
    git: { isRepo: true, branch: "main", dirty: 0, changes: [], recent: [] }, maxChars: 900,
  });
  expect(bounded.length).toBeLessThanOrEqual(900);
  expect(bounded).toContain(BUDDY_CONTEXT_MARKER);

  expect(readBuddyOnboarded(sessionDir)).toBe(false);
  expect(markBuddyOnboarded(sessionDir)).toBe(true);
  expect(readBuddyOnboarded(sessionDir)).toBe(true);
  const after = h.fire("before_agent_start", { systemPrompt: ["base"] });
  const afterDynamic = after.systemPrompt.find((block) => block.includes(BUDDY_CONTEXT_MARKER));
  expect(afterDynamic).not.toContain(BUDDY_ONBOARDING_MARKER);
  expect(afterDynamic).toContain("Branch: feat/buddy");
  expect(BUDDY_CONTEXT_MAX_CHARS).toBeLessThanOrEqual(6000);
});

test("/buddy settings, rename and jump commands publish launcher packets cleanly", async () => {
  const sessionDir = dir();
  mkdirSync(join(sessionDir, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(buddyConfigPath(sessionDir), JSON.stringify({
    version: 1, enabled: true, sessionId: "11111111-2222-3333-4444-555555555555",
    name: "Buddy", proactivity: "balanced", paused: false, createdAt: 1,
  }));
  const h = host({ sessionDir, env: { OMP_TABS_LANG: "en" } });

  await h.run("rename 小智");
  expect(JSON.parse(readFileSync(h.channel + ".buddy", "utf8"))).toEqual({
    v: 1, action: "rename", sessionDir, name: "小智",
  });
  rmSync(h.channel + ".buddy");

  await h.run("jump 11111111-2222-3333-4444-555555555555#7");
  expect(JSON.parse(readFileSync(h.channel + ".open", "utf8"))).toEqual({
    id: "11111111-2222-3333-4444-555555555555", background: false,
  });
  expect(h.notices.at(-1).text).toContain("#7");
  rmSync(h.channel + ".open");

  await h.run("settings");
  expect(h.customViews).toHaveLength(1);
  const view = h.customViews[0];
  expect(view.render(80).join("\n")).toContain("Buddy settings");
  // Enter cycles proactivity from balanced -> active.
  await view.handleInput("\r");
  expect(JSON.parse(readFileSync(h.channel + ".buddy", "utf8"))).toEqual({
    v: 1, action: "proactivity", sessionDir, proactivity: "active",
  });
  // Move down to Outreach and toggle pause.
  await view.handleInput("\x1b[B");
  await view.handleInput("\r");
  expect(JSON.parse(readFileSync(h.channel + ".buddy", "utf8"))).toEqual({
    v: 1, action: "pause", sessionDir,
  });
  rmSync(h.channel + ".buddy");
});

test("first-run onboarding marks buddy.json onboarded after initial project/open notes are saved", async () => {
  const sessionDir = dir();
  mkdirSync(join(sessionDir, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(buddyConfigPath(sessionDir), JSON.stringify({
    version: 1, enabled: true, sessionId: "11111111-2222-3333-4444-555555555555",
    name: "小伴", proactivity: "quiet", paused: true, onboarded: false, createdAt: 7,
  }));
  const h = host({ sessionDir, env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" } });
  expect(h.tools.has("project_memory")).toBe(true);
  const tool = h.tools.get("project_memory");
  const call = async (params) => tool.execute("id", params, undefined, undefined, h.ctx);
  await call({ action: "append", file: "project", title: "Overview", text: "Go launcher + Bun extension.", source: "README", confirmation: "agent" });
  expect(readBuddyOnboarded(sessionDir)).toBe(false);
  await call({ action: "append", file: "open", title: "Current work", goal: "Ship Phase 2", source: "s#1", confirmation: "user" });
  expect(readBuddyOnboarded(sessionDir)).toBe(true);
  const saved = JSON.parse(readFileSync(buddyConfigPath(sessionDir), "utf8"));
  expect(saved.onboarded).toBe(true);
  expect(saved.name).toBe("小伴");
  expect(saved.proactivity).toBe("quiet");
  expect(saved.paused).toBe(true);
  expect(readMemoryEntries(sessionDir, "project")).toHaveLength(1);
  // Onboarding block is gone on the next turn.
  const out = h.fire("before_agent_start", { systemPrompt: ["base"] });
  expect(out.systemPrompt.at(-1)).not.toContain(BUDDY_ONBOARDING_MARKER);
});

test("normal sessions register no Buddy tools and receive no Buddy context", () => {
  const normal = host({ env: { OMP_TABS_LANG: "en" } });
  expect(normal.tools.size).toBe(0);
  expect(normal.fire("before_agent_start", { systemPrompt: ["base"] })).toBeUndefined();
  const off = host({ env: { OMP_TABS_BUDDY: "0" } });
  expect(off.tools.size).toBe(0);
  expect(off.fire("before_agent_start", { systemPrompt: ["base"] })).toBeUndefined();

  const buddy = host({ env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" } });
  expect([...buddy.tools.keys()].sort()).toEqual([
    "buddy_decisions", "buddy_stay_silent", "create_session", "message_session", "project_memory", "project_overview",
    "read_session", "search_sessions",
  ]);
  expect(BUDDY_ACTIVE_TOOLS).toContain("create_session");
  expect(BUDDY_ESSENTIAL_TOOLS).toContain("create_session");
});

test("Buddy sessions are named buddy and narrow active tools to Buddy and read-only tools", () => {
  const h = host({ env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" } });
  h.fire("session_start", {}, h.ctx);
  expect(h.sessionName()).toBe("buddy");
  expect(h.activeTools()).toEqual([...BUDDY_ACTIVE_TOOLS]);
  expect(h.activeTools()).not.toContain("bash");
  expect(h.activeTools()).not.toContain("edit");
  expect(h.activeTools()).not.toContain("task");

  // A user-chosen session name is preserved.
  const named = host({ sessionName: "OPS review", env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" } });
  named.fire("session_switch", {}, named.ctx);
  expect(named.sessionName()).toBe("OPS review");
  expect(named.activeTools()).not.toContain("write");

  // Ordinary sessions keep their name and full tool set.
  const normal = host({ env: { OMP_TABS_LANG: "en" } });
  normal.fire("session_start", {}, normal.ctx);
  expect(normal.sessionName()).toBe("");
  expect(normal.activeTools()).toContain("bash");
  expect(normal.activeTools()).toContain("mcp__rea_scan");
});

test("old Buddy sessions gain missing essential tools including create_session on start", () => {
  const oldTools = BUDDY_ACTIVE_TOOLS.filter((name) => name !== "create_session").concat(["bash", "mcp__rea_scan"]);
  const h = host({ env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" }, activeTools: oldTools });
  expect(h.activeTools()).not.toContain("create_session");
  h.fire("session_start", {}, h.ctx);
  expect(h.activeTools()).toContain("create_session");
  for (const name of BUDDY_ESSENTIAL_TOOLS) expect(h.activeTools()).toContain(name);
  expect(h.activeTools()).not.toContain("bash");
  expect(h.activeTools()).not.toContain("mcp__rea_scan");
  expect(h.activeTools().filter((name) => name === "read")).toHaveLength(1);

  const empty = host({ env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" }, activeTools: [] });
  empty.fire("session_start", {}, empty.ctx);
  for (const name of BUDDY_ESSENTIAL_TOOLS) expect(empty.activeTools()).toContain(name);
});

test("create_session and message_session share the relay guard in a Buddy session", async () => {
  const calls = [];
  const sessionDir = dir();
  const h = host({
    sessionDir,
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" },
    options: {
      selfPid: 1,
      guard: createRelayGuard({ maxPerTarget: 1, windowMs: 60_000 }),
      createPollMs: 10,
      createTimeoutMs: 200,
      listPeers: async () => {
        const work = dirname(h.channel);
        const prefix = basename(h.channel) + ".buddy.";
        const reqName = readdirSync(work).find((name) => name.startsWith(prefix) && !name.endsWith(".tmp"));
        const req = reqName ? JSON.parse(readFileSync(join(work, reqName), "utf8")) : null;
        const base = {
          pid: 8100, project: h.ctx.cwd, title: "Base",
          sessionId: "aaaaaaaa-1111-4111-8111-111111111111", status: "idle",
        };
        if (!req || req.action !== "create-session") return [base];
        writeFileSync(h.channel + ".model", JSON.stringify({ v: 1, sessionId: req.id, model: "local-fixture/worker", fallback: false }));
        return [base, { pid: 8101, project: h.ctx.cwd, title: "Fresh work", sessionId: req.id, status: "idle" }];
      },
      send: async (path, content) => { calls.push([path, content]); return "Delivered."; },
    },
  });
  const createTool = h.tools.get("create_session");
  const messageTool = h.tools.get("message_session");
  expect(createTool).toBeTruthy();
  expect(messageTool).toBeTruthy();
  const created = await createTool.execute("c1", { prompt: "Build it", model: "local-fixture/worker" }, undefined, undefined, h.ctx);
  expect(created.details.ok).toBe(true);
  expect(created.details.promptDelivered).toBe(true);
  expect(created.details.pid).toBe(8101);
  expect(calls).toEqual([["agent://8101?progress", "Build it"]]);

  const follow = await messageTool.execute(
    "m1", { target: created.details.sessionId, message: "Follow up" }, undefined, undefined, h.ctx,
  );
  expect(follow.details.ok).toBe(false);
  expect(follow.details.reason).toBe("rate-limit");
  expect(calls).toHaveLength(1);
});

test("proactive internal wakes never inject first-run onboarding", () => {
  const sessionDir = dir();
  const h = host({ sessionDir, env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" } });
  const wake = h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "<!-- omp-tabs-buddy-proactive -->\nInternal failed check" });
  const wakeDynamic = wake.systemPrompt.find((block) => String(block).includes(BUDDY_CONTEXT_MARKER));
  expect(wakeDynamic).not.toContain(BUDDY_ONBOARDING_MARKER);
  const real = h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "帮我看看这个项目" });
  const realDynamic = real.systemPrompt.find((block) => String(block).includes(BUDDY_CONTEXT_MARKER));
  expect(realDynamic).toContain(BUDDY_ONBOARDING_MARKER);
});

test("Buddy MCP allowlist opts in direct MCP servers while keeping bash/eval and /pmcp-disabled servers blocked", async () => {
  const sessionDir = dir();
  const cwd = dir();
  const agentDir = dir();
  mkdirSync(join(sessionDir, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(
    buddyConfigPath(sessionDir),
    JSON.stringify({
      version: 1,
      enabled: true,
      sessionId: "11111111-2222-3333-4444-555555555555",
      name: "Buddy",
      proactivity: "balanced",
      paused: false,
      onboarded: true,
      createdAt: 1,
    }),
  );
  writeFileSync(
    join(agentDir, "mcp.json"),
    JSON.stringify({
      mcpServers: {
        cairn: { command: "cairn" },
        browse: { command: "browse" },
        unloaded: { command: "unloaded" },
      },
    }),
  );
  const allTools = [
    ...BUDDY_ACTIVE_TOOLS.map((name) => ({ name })),
    { name: "bash", mcpServerName: "cairn" },
    { name: "eval", mcpServerName: "cairn" },
    { name: "edit" },
    { name: "write" },
    { name: "mcp__cairn_list", mcpServerName: "cairn" },
    { name: "mcp__cairn_record", mcpServerName: "cairn" },
    { name: "mcp__browse_execute", mcpServerName: "browse" },
  ];
  const h = host({
    sessionDir,
    cwd,
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en", PI_CODING_AGENT_DIR: agentDir },
    activeTools: allTools.map((t) => t.name),
    allTools,
  });

  // Default: zero MCP tools and no bash/eval/edit/write.
  await h.fire("session_start", {}, h.ctx);
  expect(h.activeTools()).toEqual([...BUDDY_ACTIVE_TOOLS]);
  expect(buddyStatusSummary(sessionDir, true)).toContain("mcp: none");
  expect(buddyStatusSummary(sessionDir, false)).toContain("MCP：未启用");

  // /buddy mcp on cairn persists to buddy.json, publishes launcher packet,
  // and immediately exposes only cairn direct MCP tools (never bash/eval/browse).
  await h.run("mcp on cairn");
  expect(readBuddyMcpConfig(sessionDir)).toEqual({ mcpAll: false, mcpServers: ["cairn"] });
  expect(JSON.parse(readFileSync(h.channel + ".buddy", "utf8"))).toEqual({
    v: 1, action: "mcp", sessionDir, mcpAll: false, mcpServers: ["cairn"],
  });
  expect(h.activeTools()).toContain("mcp__cairn_list");
  expect(h.activeTools()).toContain("mcp__cairn_record");
  expect(h.activeTools()).not.toContain("mcp__browse_execute");
  expect(h.activeTools()).not.toContain("bash");
  expect(h.activeTools()).not.toContain("eval");
  expect(buddyStatusSummary(sessionDir, true)).toContain("mcp: cairn");

  // Existing Buddy config fields stay intact.
  const rawDisk = JSON.parse(readFileSync(buddyConfigPath(sessionDir), "utf8"));
  expect(rawDisk.onboarded).toBe(true);
  expect(rawDisk.enabled).toBe(true);
  expect(rawDisk.mcpServers).toEqual(["cairn"]);

  // Project /pmcp blacklist overrides Buddy's allowlist.
  mkdirSync(join(cwd, ".omp"), { recursive: true });
  writeFileSync(join(cwd, ".omp", "config.yml"), "disabledExtensions:\n  - mcp:cairn\n");
  await h.fire("before_agent_start", {}, h.ctx);
  expect(h.activeTools()).not.toContain("mcp__cairn_list");
  expect(h.activeTools()).not.toContain("mcp__cairn_record");

  // /buddy mcp list reflects project-disabled status clearly.
  await h.run("mcp list");
  expect(h.notices.at(-1).text).toContain("cairn");
  expect(h.notices.at(-1).text).toContain("disabled by /pmcp");

  // Clearing project blacklist restores cairn on next sync.
  rmSync(join(cwd, ".omp", "config.yml"));
  await h.fire("before_agent_start", {}, h.ctx);
  expect(h.activeTools()).toContain("mcp__cairn_list");

  // /buddy mcp all allows all project-enabled direct MCPs; /buddy mcp off browse
  // converts to an explicit allowlist without browse.
  await h.run("mcp all");
  expect(readBuddyMcpConfig(sessionDir)).toEqual({ mcpAll: true, mcpServers: [] });
  expect(h.activeTools()).toContain("mcp__cairn_list");
  expect(h.activeTools()).toContain("mcp__browse_execute");
  expect(buddyStatusSummary(sessionDir, true)).toContain("mcp: all");

  await h.run("mcp off browse");
  expect(readBuddyMcpConfig(sessionDir)).toEqual({ mcpAll: false, mcpServers: ["cairn", "unloaded"] });
  expect(h.activeTools()).toContain("mcp__cairn_list");
  expect(h.activeTools()).not.toContain("mcp__browse_execute");

  // /buddy mcp on unloaded warns that reload/reopen is needed to connect.
  await h.run("mcp only unloaded");
  expect(h.notices.at(-1).text).toContain("/reload");
  expect(h.activeTools()).not.toContain("mcp__cairn_list");

  // /buddy mcp none restores default zero-MCP tool set.
  await h.run("mcp none");
  expect(readBuddyMcpConfig(sessionDir)).toEqual({ mcpAll: false, mcpServers: [] });
  expect(h.activeTools()).toEqual([...BUDDY_ACTIVE_TOOLS]);

  // .buddy-mcp sync file pushed by launcher updates live Buddy tools immediately.
  saveBuddyMcpConfig(sessionDir, { mcpAll: false, mcpServers: ["cairn"] });
  writeFileSync(h.channel + ".buddy-mcp", JSON.stringify({ mcpAll: false, mcpServers: ["cairn"] }));
  h.handle.poll();
  await Bun.sleep(10);
  expect(existsSync(h.channel + ".buddy-mcp")).toBe(false);
  expect(h.activeTools()).toContain("mcp__cairn_list");
  expect(h.activeTools()).not.toContain("mcp__browse_execute");

  // Helper unit checks.
  expect(normalizeBuddyMcpServers([" rea ", "cairn", "cairn", ""])).toEqual(["cairn", "rea"]);
  expect(isBuddyMcpServerAllowed("cairn", { mcpAll: false, mcpServers: ["cairn"] }, [])).toBe(true);
  expect(isBuddyMcpServerAllowed("cairn", { mcpAll: false, mcpServers: ["cairn"] }, ["cairn"])).toBe(false);
  expect(isBuddyMcpServerAllowed("browse", { mcpAll: true, mcpServers: [] }, [])).toBe(true);
});

test("/buddy settings exposes Buddy MCP picker overlay and toggles servers cleanly", async () => {
  const sessionDir = dir();
  const cwd = dir();
  const agentDir = dir();
  mkdirSync(join(sessionDir, ".omp-tabs-buddy"), { recursive: true });
  writeFileSync(
    buddyConfigPath(sessionDir),
    JSON.stringify({
      version: 1, enabled: true, sessionId: "11111111-2222-3333-4444-555555555555",
      name: "Buddy", proactivity: "balanced", paused: false, createdAt: 1,
    }),
  );
  writeFileSync(join(agentDir, "mcp.json"), JSON.stringify({ mcpServers: { cairn: { command: "cairn" } } }));
  const h = host({
    sessionDir, cwd,
    env: { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en", PI_CODING_AGENT_DIR: agentDir },
    activeTools: [...BUDDY_ACTIVE_TOOLS],
    allTools: [...BUDDY_ACTIVE_TOOLS.map((name) => ({ name })), { name: "mcp__cairn_list", mcpServerName: "cairn" }],
  });

  await h.run("settings");
  const settingsView = h.customViews.at(-1);
  expect(settingsView.render(80).join("\n")).toContain("Buddy MCP");
  // Move down twice to Buddy MCP (index 2) and press Enter to open picker.
  await settingsView.handleInput("\x1b[B");
  await settingsView.handleInput("\x1b[B");
  await settingsView.handleInput("\r");
  expect(h.customViews).toHaveLength(2);
  const mcpView = h.customViews.at(-1);
  expect(mcpView.render(80).join("\n")).toContain("cairn");
  // Move down to cairn (row 1) and toggle it on.
  await mcpView.handleInput("\x1b[B");
  await mcpView.handleInput(" ");
  expect(readBuddyMcpConfig(sessionDir)).toEqual({ mcpAll: false, mcpServers: ["cairn"] });
  expect(h.activeTools()).toContain("mcp__cairn_list");
  // Press 'c' to clear back to none.
  await mcpView.handleInput("c");
  expect(readBuddyMcpConfig(sessionDir)).toEqual({ mcpAll: false, mcpServers: [] });
  expect(h.activeTools()).not.toContain("mcp__cairn_list");
});
