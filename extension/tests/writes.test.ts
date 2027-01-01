import { test, expect, afterEach } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { readWriteDiffs } from "../src/omp-tabs-writes.ts";
import { installFolds } from "../src/omp-tabs-folds.ts";
const hash = (s) => Bun.hash(s).toString(36);
const temp = new Set<string>();
afterEach(() => {
  for (const dir of temp) rmSync(dir, { recursive: true, force: true });
  temp.clear();
});
function fixture() {
  const dir = mkdtempSync(join(tmpdir(), "omp-tabs-write-"));
  temp.add(dir);
  mkdirSync(join(dir, "blobs"));
  const path = join(dir, "never-created.txt");
  const blob = (s) => {
    const bytes = Buffer.from(s);
    const id = bytes.length.toString(36) + "-" + hash(bytes);
    writeFileSync(join(dir, "blobs", id), Bun.gzipSync(bytes));
    return id;
  };
  const item = (at, content) => ({
    at,
    args: { path: "relative.txt", content },
    result: { details: { resolvedPath: path } },
  });
  const change = (at, content, fields) => ({
    type: "change",
    agent: "Main",
    tool: "write",
    path,
    at,
    sum: hash(content),
    ...fields,
  });
  const journal = (...records) =>
    writeFileSync(join(dir, "changes.jsonl"), records.map((r) => JSON.stringify(r)).join("\n") + "\n{");
  const find = (items, claimed?) => readWriteDiffs(dir, dir, "Main", items, claimed);
  return { dir, blob, item, change, journal, find };
}

test("a delayed journal updates an open write and CRLF stays on one display row per line", async () => {
  const { dir, item, change, journal } = fixture();
  const content = "first\r\nsecond\r\n";
  const now = Date.now();
  const entry = item(now, content);
  const handlers = new Map();
  let draw;
  const toggle = installFolds(
    { on: (name, fn) => handlers.set(name, fn), registerTranscriptPresenter: (fn) => (draw = fn) },
    "zh"
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main", id: "Main" },
    ui: { refreshTranscript() {} },
    sessionManager: { getBranch: () => [], getArtifactsDir: () => dir },
  };
  const fire = (name, event = {}) => handlers.get(name)(event, ctx);
  const render = () =>
    draw({ type: "toolCall", toolName: "write", id: "w" })
      .compact.rows.map((row) => row.map((s) => s.t).join(""))
      .join("\n");
  try {
    fire("session_start");
    fire("tool_execution_start", { toolName: "write", toolCallId: "w", args: entry.args });
    fire("tool_execution_end", { toolCallId: "w", result: entry.result });
    toggle("1.1");
    await Bun.sleep(65);
    expect(render()).toContain("无差异记录");
    journal(change(now, content, { base: null, edit: [[0, 0, content.split("\n")]] }));
    for (let i = 0; i < 60 && !render().includes("+1|"); i++) await Bun.sleep(20);
    expect(render()).toContain("+1|first\n  ▏ +2|second");
    fire("session_switch");
    expect(draw({ type: "toolCall", toolName: "write", id: "w" })).toBe("compact");
  } finally {
    fire("session_shutdown");
  }
});

test("created file has a display row for each real line, including compressed changes", async () => {
  const { blob, item, change, journal, find } = fixture();
  const content = "long sample line\n".repeat(298);
  const created = item(1001, content);
  journal(change(1000, content, { base: null, edit: blob(JSON.stringify([[0, 0, content.split("\n")]])) }));
  const claimed = new Set();
  const diff = (await find([created], claimed)).get(created);
  expect(diff.created).toBe(true);
  expect(diff.added).toBe(298);
  expect(diff.removed).toBe(0);
  expect(diff.hunks[0].fresh.length).toBe(298);
  expect((await find([item(1020, content)], claimed)).size).toBe(0);
});

test("overwrite replays other tools and external changes before isolating disjoint changes", async () => {
  const { blob, item, change, journal, find } = fixture();
  const result = "one\ntwo\nkept\nlast\n";
  const edit = item(3001, result);
  journal(
    change(1000, "a\nkept\nold\n", { tool: "edit", base: blob("start\nkept\nold\n"), edit: [[0, 1, ["a"]]] }),
    change(2000, "b\nkept\nold\n", { agent: "Other", parent: "Main", edit: [[0, 1, ["b"]]] }),
    change(3000, result, {
      gap: blob('[[0,1,["external"]]]'),
      edit: [
        [0, 1, ["one", "two"]],
        [2, 1, ["last"]],
      ],
    })
  );
  const d = (await find([edit])).get(edit);
  expect([d.created, d.added, d.removed]).toEqual([false, 3, 2]);
  expect(d.hunks).toEqual([
    { start: 0, next: 0, old: ["external"], fresh: ["one", "two"] },
    { start: 2, next: 3, old: ["old"], fresh: ["last"] },
  ]);
});

test("rejects stale, unrelated, corrupted and incomplete data and recovers on a new base", async () => {
  const { item, change, journal, find } = fixture();
  const target = item(9000, "safe");
  const edit = [[0, 0, ["safe"]]];
  const sensible = { base: null, edit };
  for (const bad of [
    { at: 0 },
    { agent: "Other" },
    { parent: "Main" },
    { path: "other" },
    { sum: "bad" },
    { tool: "edit" },
    { edit: [[0, 1, []]] },
    { edit: [[0, 0, ["wrong"]]] },
    { base: "../escape" },
    { edit: "ab-cd" },
    { edit: undefined },
  ]) {
    journal(change(9000, "safe", { ...sensible, ...bad }));
    expect((await find([target])).size).toBe(0);
  }
  journal(change(1000, "lost", { base: "ab-cd", edit }), change(9000, "safe", sensible));
  expect((await find([target])).get(target).added).toBe(1);
});

test("an empty file, a newline-only change and an actual blank line are distinct", async () => {
  const { blob, item, change, journal, find } = fixture();
  for (const [before, text, edit, added, removed, eol] of [
    [null, "", [[0, 0, [""]]], 0, 0, 0],
    ["a", "a\n", [[1, 0, [""]]], 0, 0, 1],
    ["a\n", "a", [[1, 1, []]], 0, 0, -1],
    ["a\n", "a\n\n", [[2, 0, [""]]], 1, 0, 0],
    ["a\n\n", "a\n", [[2, 1, []]], 0, 1, 0],
  ]) {
    const target = item(9000, text);
    journal(change(9000, text, { base: before === null ? null : blob(before), edit }));
    const d = (await find([target])).get(target);
    expect([d.created, d.added, d.removed, d.eol]).toEqual([before === null, added, removed, eol]);
  }
});

test("an LF write over a CRLF or BOM file finds the converted text OMP journaled", async () => {
  const { blob, item, change, journal, find } = fixture();
  const cases = [
    ["a\r\nb\r\n", "a\nB\n", "a\r\nB\r\n", [[1, 1, ["B\r"]]]],
    ["\uFEFFold\n", "new\n", "\uFEFFnew\n", [[0, 1, ["\uFEFFnew"]]]],
    ["\uFEFFx\r\ny\r\n", "x\nY\n", "\uFEFFx\r\nY\r\n", [[1, 1, ["Y\r"]]]],
  ];
  for (const [before, content, written, edit] of cases) {
    journal(change(5000, written, { base: blob(before), edit }));
    const entry = item(5000, content);
    const found = await find([entry]);
    expect(found.get(entry)?.added).toBe(1);
    expect(found.get(entry)?.removed).toBe(1);
  }
  // Content that differs in more than line endings is still no match.
  journal(change(5000, "a\r\nC\r\n", { base: blob("a\r\nb\r\n"), edit: [[1, 1, ["C\r"]]] }));
  expect((await find([item(5000, "a\nB\n")])).size).toBe(0);
});
