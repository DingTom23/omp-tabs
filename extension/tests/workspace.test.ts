import { expect, test } from "bun:test";
import { mkdtempSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { projectKey } from "../src/omp-tabs-host.ts";
import {
  STATE_DIR,
  buildHistory,
  isPromoted,
  markPromoted,
  moveSession,
  readTree,
  sanitizeRelations,
  setCollapsed,
  treeFile,
} from "../src/omp-tabs-tree.ts";

test("history accepts a project alias without merging case-sensitive paths", () => {
  const root = mkdtempSync(join(tmpdir(), "omp-tabs-key-"));
  try {
    const dir = join(root, "project");
    const alias = join(root, "alias");
    mkdirSync(dir);
    symlinkSync(dir, alias, process.platform === "win32" ? "junction" : "dir");
    expect(projectKey(dir)).toBe(projectKey(alias));
    if (process.platform !== "win32") {
      expect(projectKey(join(root, "A"))).not.toBe(projectKey(join(root, "a")));
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

function sessionFixture() {
  const dir = mkdtempSync(join(tmpdir(), "omp-tabs-tree-test-"));
  const stateDir = join(dir, STATE_DIR);
  mkdirSync(stateDir, { recursive: true });
  const writeSession = (id, header = {}) => {
    const file = join(dir, id + ".jsonl");
    writeFileSync(file, JSON.stringify({ type: "session", id, ...header }) + "\n");
    return file;
  };
  const parent = "11111111-1111-4111-8111-111111111111";
  const child = "22222222-2222-4222-8222-222222222222";
  const fork = "33333333-3333-4333-8333-333333333333";
  const other = "44444444-4444-4444-8444-444444444444";
  writeFileSync(
    join(stateDir, parent + ".json"),
    JSON.stringify({
      v: 1,
      parent,
      nextRef: 3,
      subs: [
        { id: "s1", name: "Reviewer", sessionId: child, state: "running" },
        { id: "s2", name: "Promoted", sessionId: other, state: "completed", promoted: true },
      ],
    }),
  );
  const forkPath = join(dir, fork + ".jsonl");
  writeFileSync(
    forkPath,
    JSON.stringify({ type: "title", title: "Fork title" }) +
      "\n" +
      JSON.stringify({ type: "session", id: fork, parentSession: parent }) +
      "\n",
  );
  const paths = {
    [parent]: writeSession(parent),
    [child]: writeSession(child),
    [fork]: forkPath,
    [other]: writeSession(other),
  };
  const sessions = [
    { id: parent, path: paths[parent], title: "Parent session", modified: 300 },
    { id: child, path: paths[child], title: "", firstMessage: "long first prompt", modified: 200 },
    { id: fork, path: paths[fork], title: "Forked chat", modified: 250 },
    { id: other, path: paths[other], title: "Promoted work", modified: 100 },
  ];
  return { dir, parent, child, fork, other, sessions, paths };
}

test("history output keeps subsessions and forks with tree relation fields", () => {
  const fx = sessionFixture();
  try {
    // Unmarked promoted subsession still comes back as kind subsession; mark
    // one in tree.json as well to verify overrides win over natural parents.
    const rows = buildHistory(fx.sessions, fx.dir);
    const byId = Object.fromEntries(rows.map((r) => [r.id, r]));
    expect(byId[fx.child]).toMatchObject({
      parentId: fx.parent,
      kind: "subsession",
      subId: "s1",
      subState: "running",
    });
    expect(byId[fx.child].title).toBe("Reviewer");
    expect(byId[fx.fork]).toMatchObject({ parentId: fx.parent, kind: "fork", title: "Forked chat" });
    expect(byId[fx.other]).toMatchObject({ kind: "subsession", promoted: true });
    expect(byId[fx.other].parentId).toBe(fx.parent);
    expect(byId[fx.parent].kind).toBe("session");
    expect(byId[fx.parent].parentId).toBeUndefined();

    // User override: move child to top-level and mark it promoted.
    markPromoted(fx.dir, fx.child, null);
    expect(isPromoted(fx.dir, fx.child)).toBe(true);
    const moved = buildHistory(fx.sessions, fx.dir);
    const childRow = moved.find((r) => r.id === fx.child);
    expect(childRow.parentId).toBeUndefined();
    expect(childRow.ownerId).toBe(fx.parent);
    expect(childRow.promoted).toBe(true);
    expect(childRow.kind).toBe("subsession");
  } finally {
    rmSync(fx.dir, { recursive: true, force: true });
  }
});

test("tree building breaks cycles to the top level and roots orphan parents", () => {
  const rows = [
    { id: "a", naturalParentId: "b", kind: "fork" },
    { id: "b", naturalParentId: "a", kind: "fork" },
    { id: "c", naturalParentId: "missing", kind: "fork" },
    { id: "d", naturalParentId: "d", kind: "fork" },
  ];
  const parents = sanitizeRelations(rows, {});
  expect(parents.get("a")).toBeNull();
  expect(parents.get("b")).toBe("a");
  expect(parents.get("c")).toBeNull();
  expect(parents.get("d")).toBeNull();

  // An override to a missing target is an orphan too, not a crash.
  const overridden = sanitizeRelations(rows.slice(0, 1), { a: { parent: "ghost" } });
  expect(overridden.get("a")).toBeNull();
});

test("tree.json persists overrides, promotions, moves and collapsed ids", () => {
  const fx = sessionFixture();
  try {
    const file = treeFile(fx.dir);
    expect(file.startsWith(join(fx.dir, STATE_DIR))).toBe(true);
    // Move child to top level via the tree helper, then under the other fork.
    const root = moveSession(fx.dir, fx.sessions, fx.child, "root");
    expect(root).toEqual({ ok: true, parentId: null });
    expect(readTree(fx.dir).overrides[fx.child]).toEqual({ parent: null });

    const under = moveSession(fx.dir, fx.sessions, fx.child, "Forked chat");
    expect(under).toEqual({ ok: true, parentId: fx.fork });
    expect(readTree(fx.dir).overrides[fx.child]).toEqual({ parent: fx.fork });

    // Cycle / self moves are rejected and leave the file unchanged.
    const selfMove = moveSession(fx.dir, fx.sessions, fx.parent, "Parent session");
    expect(selfMove.ok).toBe(false);
    expect(moveSession(fx.dir, fx.sessions, fx.parent, "Forked chat").ok).toBe(false); // fork is its descendant

    // Promotion keeps the parent target and adds promoted: true; collapse is
    // preserved when a later promotion writes the same file.
    setCollapsed(fx.dir, fx.parent, true);
    expect(markPromoted(fx.dir, fx.child, null)).toBeTruthy();
    const tree = readTree(fx.dir);
    expect(tree.overrides[fx.child]).toEqual({ parent: null, promoted: true });
    expect(tree.collapsed).toEqual([fx.parent]);
    expect(JSON.parse(readFileSync(file, "utf8")).version).toBe(1);
  } finally {
    rmSync(fx.dir, { recursive: true, force: true });
  }
});

test("tree edits refuse a concurrent writer and preserve unreadable metadata", () => {
  const fx = sessionFixture();
  try {
    const file = treeFile(fx.dir);
    markPromoted(fx.dir, fx.child);
    const before = readFileSync(file, "utf8");
    writeFileSync(file + ".lock", "");
    expect(setCollapsed(fx.dir, fx.parent, true)).toBe(false);
    expect(readFileSync(file, "utf8")).toBe(before);
    rmSync(file + ".lock");
    writeFileSync(file, "broken");
    expect(markPromoted(fx.dir, fx.other)).toBeUndefined();
    expect(readFileSync(file, "utf8")).toBe("broken");
  } finally {
    rmSync(fx.dir, { recursive: true, force: true });
  }
});
