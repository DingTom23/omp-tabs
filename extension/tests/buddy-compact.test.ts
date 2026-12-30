import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  BUDDY_COMPACTION_PROMPT, buildBuddyCompactionContext, installBuddyCompaction,
} from "../src/omp-tabs-buddy-compact.ts";
import { appendMemoryEntry } from "../src/omp-tabs-buddy-memory.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});
function dir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-buddy-compact-"));
  temp.add(d);
  return d;
}

test("session.compacting returns Buddy compaction prompt, ledger index, preserveData and flushes state", () => {
  const sessionDir = dir();
  appendMemoryEntry(sessionDir, "decisions", {
    title: "Split cache blocks", text: "Keep memory separate from volatile snapshot.",
    source: "s1#3", confirmation: "user",
  });
  appendMemoryEntry(sessionDir, "open", {
    title: "Cross-project relay", goal: "Support scope=all", source: "s1#5", confirmation: "agent",
  });

  const normalHandlers = new Map();
  expect(installBuddyCompaction({ on: (n, fn) => normalHandlers.set(n, fn) }, { env: {} })).toBe(false);
  expect(normalHandlers.size).toBe(0);

  let flushed = 0;
  const handlers = new Map();
  const ok = installBuddyCompaction(
    { on: (n, fn) => handlers.set(n, [...(handlers.get(n) ?? []), fn]) },
    { env: { OMP_TABS_BUDDY: "1" }, sessionDir, onBeforeCompact: () => { flushed++; } },
  );
  expect(ok).toBe(true);
  const ctx = { agent: { kind: "main" }, sessionManager: { getSessionDir: () => sessionDir } };
  const fire = (override) => handlers.get("session.compacting")[0]({ messages: [] }, override ?? ctx);

  // Subagents are ignored.
  expect(fire({ ...ctx, agent: { kind: "sub" } })).toBeUndefined();
  expect(flushed).toBe(0);

  const res = fire();
  expect(flushed).toBe(1);
  expect(res.prompt).toBe(BUDDY_COMPACTION_PROMPT);
  expect(res.prompt).toContain("Resume hook");
  expect(res.prompt).toContain("Confirmed decisions vs rejected directions");
  expect(res.prompt).toContain("<previous-summary>");
  expect(res.prompt).toContain("Record stable session identities");
  expect(res.prompt).toContain("never preserve an ephemeral tab display number #N as an identity");
  expect(res.context).toHaveLength(1);
  expect(res.context[0]).toContain("Split cache blocks");
  expect(res.context[0]).toContain("Cross-project relay");
  expect(res.preserveData).toEqual({
    buddy: true,
    ledgerCounts: { identity: 0, project: 0, decisions: 1, open: 1, later: 0 },
  });

  expect(buildBuddyCompactionContext("")).toContain("(no session directory)");
});
