import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  PROJECT_MEMORY_MARKER, PROJECT_MEMORY_MAX_BYTES, PROJECT_MEMORY_MAX_LINES,
  installProjectMemory, projectMemoryDir, projectMemoryFile, readProjectAgentMemory,
} from "../src/omp-tabs-memory.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});
function dir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-mem-"));
  temp.add(d);
  return d;
}
function fakeHost({ sessionDir = dir(), sessionId = "s-1", env = {} } = {}) {
  const handlers = new Map();
  const pi = { on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]) };
  const installed = installProjectMemory(pi, env);
  const ctx = {
    agent: { kind: "main" },
    cwd: dir(),
    sessionManager: {
      getSessionDir: () => sessionDir,
      getSessionId: () => sessionId,
      getCwd: () => ctx.cwd,
    },
  };
  const fire = (name, ev = {}, override) => {
    let last;
    for (const fn of handlers.get(name) ?? []) {
      const res = fn(ev, override ?? ctx);
      if (res !== undefined) last = res;
    }
    return last;
  };
  return { installed, sessionDir, ctx, fire };
}

test("readProjectAgentMemory strips frontmatter and HTML comments and enforces 200 lines / 25 KB", () => {
  const sessionDir = dir();
  expect(readProjectAgentMemory(sessionDir).exists).toBe(false);
  mkdirSync(projectMemoryDir(sessionDir), { recursive: true });
  const file = projectMemoryFile(sessionDir);

  const fm = "---\ntitle: demo\nversion: 1\n---\n<!-- hidden note\nmulti-line -->\n";
  const bodyLines = Array.from({ length: 240 }, (_, i) => `line-${i + 1}`);
  writeFileSync(file, fm + bodyLines.join("\n"));
  const byLines = readProjectAgentMemory(sessionDir);
  expect(byLines.exists).toBe(true);
  expect(byLines.truncated).toBe(true);
  expect(byLines.lines).toBe(PROJECT_MEMORY_MAX_LINES);
  expect(byLines.totalLines).toBe(240);
  expect(byLines.content).not.toContain("hidden note");
  expect(byLines.content).not.toContain("title: demo");
  expect(byLines.content).toContain("line-200");
  expect(byLines.content).not.toContain("line-201");

  // A trailing newline terminates the last line; exactly 200 lines must not warn.
  writeFileSync(file, bodyLines.slice(0, PROJECT_MEMORY_MAX_LINES).join("\n") + "\n");
  const exact = readProjectAgentMemory(sessionDir);
  expect(exact.truncated).toBe(false);
  expect(exact.lines).toBe(PROJECT_MEMORY_MAX_LINES);
  expect(exact.totalLines).toBe(PROJECT_MEMORY_MAX_LINES);

  // Byte cap triggers before line cap when lines are huge (including multibyte CJK).
  const big = Array.from({ length: 10 }, () => "你好世界".repeat(1000)).join("\n");
  writeFileSync(file, big);
  const byBytes = readProjectAgentMemory(sessionDir);
  expect(byBytes.truncated).toBe(true);
  expect(byBytes.bytes).toBeLessThanOrEqual(PROJECT_MEMORY_MAX_BYTES);
  expect(byBytes.totalBytes).toBeGreaterThan(PROJECT_MEMORY_MAX_BYTES);

  // Huge files are read only up to a bounded prefix, never loaded whole.
  writeFileSync(file, "x".repeat(2 * 1024 * 1024));
  const huge = readProjectAgentMemory(sessionDir);
  expect(huge.truncated).toBe(true);
  expect(huge.totalLines).toBeNull();
  expect(huge.totalBytes).toBe(2 * 1024 * 1024);
  expect(huge.bytes).toBeLessThanOrEqual(PROJECT_MEMORY_MAX_BYTES);
});

test("ordinary tabs share a memory index, keep independent snapshots and load no topic bodies", () => {
  const first = fakeHost();
  const { sessionDir } = first;
  const directory = projectMemoryDir(sessionDir);
  const file = projectMemoryFile(sessionDir);
  const prompt = (host) => host.fire("before_agent_start", { systemPrompt: ["base"] }).systemPrompt[1];
  first.fire("session_start");
  expect(existsSync(directory)).toBe(false);
  const empty = prompt(first);
  expect(empty).toContain(file);
  expect(empty).toMatch(/remember.*correct.*forget/i);
  expect(empty).toMatch(/proactively save/i);
  expect(empty).toContain("read-only");
  expect(empty).toContain("secrets");
  expect(existsSync(directory)).toBe(false);

  mkdirSync(directory);
  const entry = "- [Release decisions](release.md)";
  writeFileSync(join(directory, "release.md"), "Detailed rollout schedule");
  writeFileSync(file, entry);
  const second = fakeHost({ sessionDir, sessionId: "s-2" });
  const loaded = prompt(second);
  expect(loaded).toContain(entry);
  expect(loaded.split("--- Saved project memory ---")[0]).toBe(empty.split("--- Saved project memory ---")[0]);
  expect(loaded).not.toContain("Detailed rollout schedule");
  expect(prompt(first)).toBe(empty);
  expect(prompt(fakeHost())).not.toContain(entry);
});

test("installProjectMemory freezes per session for prompt cache and refreshes on session_switch / session_clear", () => {
  const sessionDir = dir();
  mkdirSync(projectMemoryDir(sessionDir), { recursive: true });
  const file = projectMemoryFile(sessionDir);
  writeFileSync(file, "- initial fact\n");

  const h = fakeHost({ sessionDir, sessionId: "sess-a" });
  expect(h.installed).toBe(true);
  h.fire("session_start");
  const first = h.fire("before_agent_start", { systemPrompt: ["base"] });
  expect(first.systemPrompt[1]).toContain(PROJECT_MEMORY_MARKER);
  expect(first.systemPrompt[1]).toContain("initial fact");

  // Mid-session edit MUST NOT change the injected block for this session.
  writeFileSync(file, "- updated fact\n");
  const second = h.fire("before_agent_start", first);
  expect(second).toBeUndefined();
  const third = h.fire("before_agent_start", { systemPrompt: ["base"] });
  expect(third.systemPrompt[1]).toBe(first.systemPrompt[1]);
  expect(third.systemPrompt[1]).not.toContain("updated fact");

  // Switching session resets the frozen block and picks up the latest file.
  const ctxB = { ...h.ctx, sessionManager: { ...h.ctx.sessionManager, getSessionId: () => "sess-b" } };
  h.fire("session_switch", {}, ctxB);
  const switched = h.fire("before_agent_start", { systemPrompt: ["base"] }, ctxB);
  expect(switched.systemPrompt[1]).toContain("updated fact");

  // session_clear also resets so fresh content loads.
  writeFileSync(file, "- cleared fact\n");
  h.fire("session_clear", {}, ctxB);
  const cleared = h.fire("before_agent_start", { systemPrompt: ["base"] }, ctxB);
  expect(cleared.systemPrompt[1]).toContain("cleared fact");
});

test("installProjectMemory warns on oversize MEMORY.md writes and excludes Buddy and subagents", () => {
  const buddy = fakeHost({ env: { OMP_TABS_BUDDY: "1" } });
  expect(buddy.installed).toBe(false);

  const sessionDir = dir();
  mkdirSync(projectMemoryDir(sessionDir), { recursive: true });
  const file = projectMemoryFile(sessionDir);
  const h = fakeHost({ sessionDir });
  expect(h.fire("before_agent_start", { systemPrompt: ["base"] }, { ...h.ctx, agent: { kind: "sub" } })).toBeUndefined();

  writeFileSync(file, Array.from({ length: 220 }, (_, i) => `item ${i}`).join("\n"));
  const warn = h.fire("tool_result", { toolName: "write", input: { path: file } });
  expect(warn?.additionalContext).toContain("exceeding the 200-line / 25 KB");

  const editWarn = h.fire("tool_result", { toolName: "edit", input: { path: file } });
  expect(editWarn?.additionalContext).toContain("topic .md files");

  // OMP provides paths without a single input.path when editing multiple files.
  const topic = join(projectMemoryDir(sessionDir), "topic.md");
  const editMany = (paths) => h.fire("tool_result", { toolName: "edit", input: { paths }, details: { editedPaths: paths } });
  expect(editMany([topic, file])?.additionalContext).toContain("exceeding");
  expect(editMany([topic, join(sessionDir, "other", "MEMORY.md")])).toBeUndefined();
  const relative = { ...h.ctx, sessionManager: { ...h.ctx.sessionManager, getCwd: () => sessionDir } };
  const paths = ["memory/topic.md", "memory/MEMORY.md"];
  expect(h.fire("tool_result", { toolName: "edit", input: { paths } }, relative)?.additionalContext).toContain("exceeding");
  expect(h.fire("tool_result", { toolName: "edit", input: { paths }, details: { editedPaths: [topic] } }, relative)).toBeUndefined();

  // Unrelated files or failed tool calls produce no warning.
  expect(h.fire("tool_result", { toolName: "write", input: { path: join(sessionDir, "other.md") } })).toBeUndefined();
  expect(h.fire("tool_result", { toolName: "write", input: { path: file }, isError: true })).toBeUndefined();
  expect(h.fire("tool_result", { toolName: "write", input: { path: file } }, { ...h.ctx, agent: { kind: "sub" } })).toBeUndefined();

  writeFileSync(file, "- compact index\n");
  expect(editMany([file, topic])).toBeUndefined();
});
