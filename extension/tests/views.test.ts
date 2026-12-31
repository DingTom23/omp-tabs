import { afterEach, expect, test } from "bun:test";
import { appendFileSync, mkdtempSync, readFileSync, rmSync, truncateSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  parseSessionJsonl,
  readSessionFileAppend,
  readSessionFileWindow,
  transcript,
  inspectPrompt,
  reader,
} from "../src/omp-tabs-views.ts";
import { applyOverride, parseOverride } from "../src/omp-tabs-library.ts";

const tempViews = new Set<string>();
afterEach(() => {
  for (const d of tempViews) rmSync(d, { recursive: true, force: true });
  tempViews.clear();
});
function tempDir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-views-"));
  tempViews.add(d);
  return d;
}

test("reader shows only the persisted active branch and hides tool data and thinking", () => {
  const entries = [
    { type: "session", id: "s" },
    { type: "message", id: "a", parentId: null, message: { role: "user", content: "question" } },
    { type: "message", id: "b", parentId: "a", message: { role: "assistant", content: [{ type: "text", text: "old branch" }] } },
    { type: "message", id: "c", parentId: "a", message: { role: "assistant", content: [
      { type: "thinking", thinking: "private" }, { type: "text", text: "new answer" },
      { type: "toolCall", name: "read", arguments: { path: "secret" } },
    ] } },
    { type: "message", id: "d", parentId: "c", message: { role: "toolResult", toolName: "read", content: "hidden" } },
    { type: "model_usage", id: "e", parentId: "b", activeLeafId: "d" },
  ];
  const shown = JSON.stringify(transcript(entries, "s", true));
  expect(shown).toContain("question");
  expect(shown).toContain("new answer");
  expect(shown).toContain("✓ read");
  expect(shown).not.toMatch(/hidden|private|secret|old branch/);
  expect(() => transcript(entries, "other", false)).toThrow();
});

function harness(rows = 30) {
  let view, finished = false;
  const ctx = { ui: { custom: (factory) => {
    view = factory({ requestRender() {}, size: () => ({ rows }) }, { fg: (_, s) => s }, {}, () => { finished = true; });
  } } };
  return { ctx, show: (width = 100) => view.render(width).join("\n"), key: (k) => view.handleInput(k), closed: () => finished };
}

test("inspector identifies missed and applied edits and displays the same result as the request hook", async () => {
  const h = harness();
  const base = ["# Style\nold\n# Keep\ncontent"];
  const steps = [
    { source: "User · a.md", override: parseOverride("# Style\nmine\n# Gone\n") },
    { source: "Project · b.md", override: parseOverride("# Style\nproject\n") },
    { source: "Role · r.md", label: "# Role: Reviewer", override: parseOverride("Review.") },
  ];
  await inspectPrompt(h.ctx, { base, steps }, applyOverride, true, 0);
  const summary = h.show();
  expect(summary).toContain("No match  # Gone");
  expect(summary).toContain("User · a.md");
  expect(summary).toContain("Role · r.md");
  h.key("\x1b[C");
  expect(h.show()).toContain("− mine");
  expect(h.show()).toContain("+ project");
  h.key("\x1b[C");
  const final = h.show();
  expect(final).toContain("project");
  expect(final).toContain("Review.");
  expect(final).not.toContain("mine");
  h.key("\x1b[C");
  expect(h.show()).toContain("old");
  expect(h.show()).not.toContain("Review.");
  h.key("\x1b");
  expect(h.closed()).toBe(true);
});

test("the reader follows new lines only at the bottom and renders terminal controls as text", () => {
  const h = harness(8);
  const page = { name: "demo", lines: [["\x1b[2J\none\ntwo\nthree\nfour\nfive"]] };
  reader(h.ctx, { pages: [page], title: () => "Read", hint: () => "Esc", follow: true });
  expect(h.show()).toContain("five");
  h.key("g");
  expect(h.show()).not.toContain("\x1b[2J");
  expect(h.show()).toContain("one");
  page.lines = [...page.lines, ["six"]];
  expect(h.show()).not.toContain("six");
  h.key("G");
  expect(h.show()).toContain("six");
});

test("read-only transcript includes persisted IRC and subsession messages", () => {
  const entries = [
    { type: "session", id: "s2" },
    { type: "message", id: "m1", parentId: null, message: { role: "user", content: "start" } },
    {
      type: "custom_message",
      id: "m2",
      parentId: "m1",
      customType: "irc:incoming",
      display: true,
      content: "raw",
      details: { fromLabel: "Worker A", message: "found offset" },
    },
    {
      type: "message",
      id: "m3",
      parentId: "m2",
      message: {
        role: "custom",
        customType: "omp-tabs-subsession-message",
        display: true,
        details: { name: "Audit", text: "patch ready" },
      },
    },
    {
      type: "custom_message",
      id: "m4",
      parentId: "m3",
      customType: "irc:incoming",
      display: false,
      content: "hidden irc",
      details: { fromLabel: "Secret", message: "hidden" },
    },
  ];
  const shown = JSON.stringify(transcript(entries, "s2", true));
  expect(shown).toContain("Worker A → main");
  expect(shown).toContain("found offset");
  expect(shown).toContain("Audit → main");
  expect(shown).toContain("patch ready");
  expect(shown).not.toContain("hidden");
});

test("read-only transcript renders compaction, branch summary, handoff, advisor, exec and process entries", () => {
  const entries = [
    { type: "session", id: "s3" },
    { type: "compaction", id: "c1", parentId: null, summary: "compacted context", tokensBefore: 8000, tokensAfter: 1200 },
    { type: "branch_summary", id: "bs1", parentId: "c1", summary: "branch notes" },
    {
      type: "custom_message",
      id: "h1",
      parentId: "bs1",
      customType: "handoff",
      display: true,
      content: "handover text",
    },
    {
      type: "custom_message",
      id: "a1",
      parentId: "h1",
      customType: "advisor",
      display: true,
      details: { notes: [{ severity: "warning", note: "check bounds" }] },
    },
    {
      type: "message",
      id: "b1",
      parentId: "a1",
      message: { role: "bashExecution", command: "echo ok", output: "ok", exitCode: 0 },
    },
    {
      type: "message",
      id: "p1",
      parentId: "b1",
      message: { role: "pythonExecution", code: "1/0", output: "ZeroDivisionError", exitCode: 1 },
    },
    {
      type: "custom_message",
      id: "lc1",
      parentId: "p1",
      customType: "launch-completion",
      display: true,
      details: { daemons: [{ key: "api", state: "failed", exitCode: 2 }] },
    },
    {
      type: "custom_message",
      id: "an1",
      parentId: "lc1",
      customType: "async-notify",
      display: true,
      details: { reports: [{ id: "watch", lines: ["hit line"], omitted: 1, stopped: true }] },
    },
    {
      type: "custom_message",
      id: "we1",
      parentId: "an1",
      customType: "omp-tabs-watch-event",
      display: true,
      details: {
        short: "T1",
        label: "bp",
        kind: "match",
        seq: 12,
        line: "Breakpoint 1 hit",
        before: [{ seq: 11, text: "Continuing." }],
        after: [{ seq: 13, text: "(gdb)" }],
        coalesced: 2,
      },
    },
  ];
  const shown = JSON.stringify(transcript(entries, "s3", true));
  expect(shown).toContain("Compaction summary");
  expect(shown).toContain("8000 → 1200 tokens");
  expect(shown).toContain("compacted context");
  expect(shown).toContain("Branch summary");
  expect(shown).toContain("branch notes");
  expect(shown).toContain("Handoff");
  expect(shown).toContain("handover text");
  expect(shown).toContain("Advisor");
  expect(shown).toContain("[warning] check bounds");
  expect(shown).toContain("$ echo ok");
  expect(shown).toContain(">>> 1/0 (exit 1)");
  expect(shown).toContain("ZeroDivisionError");
  expect(shown).toContain("api · failed · exit 2");
  expect(shown).toContain("hit line");
  expect(shown).toContain("1 more lines omitted");
  expect(shown).toContain("Matched too often");
  expect(shown).toContain("⚡ T1 · bp · L12 (+2)");
  expect(shown).toContain("> L12: Breakpoint 1 hit");
});

test("read-only transcript shows unified native IRC reports with readable labels", () => {
  const entries = [
    { type: "session", id: "s4" },
    { type: "message", id: "m1", parentId: null, message: { role: "user", content: "start" } },
    {
      type: "custom_message",
      id: "m2",
      parentId: "m1",
      customType: "irc:incoming",
      display: true,
      content: "<irc>",
      details: { from: "4242", fromLabel: "Reviewer", message: "audit complete" },
    },
    {
      type: "custom_message",
      id: "m3",
      parentId: "m2",
      customType: "irc:incoming",
      display: true,
      content: "<irc>",
      details: { from: "7777", fromLabel: "Other project", message: "remote ping" },
    },
    {
      type: "custom_message",
      id: "m4",
      parentId: "m3",
      customType: "irc:incoming",
      display: false,
      content: "hidden",
      details: { fromLabel: "Hidden", message: "hidden" },
    },
  ];
  const shown = JSON.stringify(transcript(entries, "s4", true));
  expect(shown).toContain("Reviewer → main");
  expect(shown).toContain("Other project → main");
  expect(shown).toContain("audit complete");
  expect(shown).toContain("remote ping");
  expect(shown).not.toContain("hidden");
});

test("readSessionFileWindow fast-skips large toolResult bodies while matching full parse transcript", () => {
  const dir = tempDir();
  const file = join(dir, "fast-skip.jsonl");
  const big = "X".repeat(24 * 1024);
  const lines = [
    JSON.stringify({ type: "session", id: "fs1", timestamp: "2026-12-30T10:00:00Z" }),
    JSON.stringify({ type: "message", id: "m1", parentId: null, message: { role: "user", content: "run checks" } }),
    JSON.stringify({ type: "message", id: "m2", parentId: "m1", message: { role: "toolResult", toolName: "bash", content: big, isError: false } }),
    JSON.stringify({ type: "message", id: "m3", parentId: "m2", message: { role: "toolResult", toolName: "grep", content: big, isError: true } }),
    // activeLeafId forces full JSON.parse even on a large line.
    JSON.stringify({ type: "message", id: "m4", parentId: "m3", activeLeafId: "m3", message: { role: "toolResult", toolName: "read", content: big, isError: false } }),
    JSON.stringify({ type: "message", id: "m5", parentId: "m3", message: { role: "assistant", content: [{ type: "text", text: "all done" }] } }),
  ];
  writeFileSync(file, lines.join("\n") + "\n");
  const win = readSessionFileWindow(file, "fs1", { stripToolBodies: true, stripExecBodies: false });
  expect(win.truncated).toBe(false);
  const full = parseSessionJsonl(readFileSync(file, "utf8"));
  // m4 has activeLeafId: "m3", so m5 is excluded from the active branch on both paths.
  expect(transcript(win.entries, "fs1", true)).toEqual(transcript(full, "fs1", true));
  const shown = JSON.stringify(transcript(win.entries, "fs1", true));
  expect(shown).toContain("✓ bash");
  expect(shown).toContain("× grep");
});

test("readSessionFileWindow tail-truncates huge sessions cleanly across CJK UTF-8 boundaries", () => {
  const dir = tempDir();
  const file = join(dir, "huge-cjk.jsonl");
  const header = [
    JSON.stringify({ type: "title", title: "中文大文件会话" }),
    JSON.stringify({ type: "session", id: "cjk1", timestamp: "2026-12-30T10:00:00Z" }),
  ];
  const body = [];
  for (let i = 0; i < 60; i++) {
    body.push(
      JSON.stringify({
        type: "message",
        id: `c${i}`,
        parentId: i === 0 ? null : `c${i - 1}`,
        message: { role: i % 2 === 0 ? "user" : "assistant", content: `第${i}条消息：中文多字节边界测试内容 ${"测试".repeat(30)}` },
      }),
    );
  }
  writeFileSync(file, [...header, ...body].join("\n") + "\n");
  const win = readSessionFileWindow(file, "cjk1", { maxFullBytes: 1024, tailBytes: 2048, stripToolBodies: true });
  expect(win.truncated).toBe(true);
  expect(win.entries[0]?.id).toBe("cjk1");
  expect(win.entries[0]?.title).toBe("中文大文件会话");
  const rendered = JSON.stringify(transcript(win.entries, "cjk1", false));
  expect(rendered).toContain("第59条消息");
  expect(rendered).not.toContain("\uFFFD");
  expect(rendered).not.toContain("第0条消息");
});

test("readSessionFileAppend handles incremental writes, partial trailing lines and truncation", () => {
  const dir = tempDir();
  const file = join(dir, "append.jsonl");
  const initial = [
    JSON.stringify({ type: "session", id: "ap1" }),
    JSON.stringify({ type: "message", id: "a1", parentId: null, message: { role: "user", content: "first" } }),
  ].join("\n") + "\n";
  writeFileSync(file, initial);
  const state = readSessionFileWindow(file, "ap1", { stripToolBodies: true });
  expect(state.entries).toHaveLength(2);
  const savedOffset = state.offset;

  // Unterminated line must not advance offset or fail.
  const partial = JSON.stringify({ type: "message", id: "a2", parentId: "a1", message: { role: "assistant", content: [{ type: "text", text: "second" }] } });
  appendFileSync(file, partial);
  expect(readSessionFileAppend(file, state, { stripToolBodies: true })).toBe(0);
  expect(state.offset).toBe(savedOffset);
  expect(state.entries).toHaveLength(2);

  // Completing the line appends exactly one entry.
  appendFileSync(file, "\n");
  expect(readSessionFileAppend(file, state, { stripToolBodies: true })).toBe(1);
  expect(state.entries).toHaveLength(3);
  expect(state.offset).toBeGreaterThan(savedOffset);
  expect(JSON.stringify(transcript(state.entries, "ap1", true))).toContain("second");

  // File shrink signals caller to reload the window.
  truncateSync(file, 10);
  expect(readSessionFileAppend(file, state, { stripToolBodies: true })).toBe(-1);
});
