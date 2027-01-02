import { afterEach, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  ULTRA_ENTRY,
  ULTRA_MARKER,
  installUltra,
  promptWantsUltra,
  ultraEnabled,
  ultraPrompt,
} from "../src/omp-tabs-ultra.ts";
import { WORKFLOW_HINT_MARKER } from "../src/omp-tabs-workflow.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const dir of temp) rmSync(dir, { recursive: true, force: true });
  temp.clear();
});

function dir() {
  const value = mkdtempSync(join(tmpdir(), "omp-tabs-ultra-"));
  temp.add(value);
  return value;
}

function put(path, text) {
  mkdirSync(join(path, ".."), { recursive: true });
  writeFileSync(path, text);
}

function host({ cwd = dir(), home = dir(), env = {} } = {}) {
  const handlers = new Map();
  const commands = new Map();
  const notices = [];
  const statuses = [];
  const branch = [];
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    registerCommand: (name, command) => commands.set(name, command),
    appendEntry: (customType, data) => branch.push({ type: "custom", customType, data }),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    cwd,
    sessionManager: { getBranch: () => branch, getCwd: () => cwd },
    ui: {
      notify: (text, level) => notices.push({ text, level }),
      setStatus: (key, value) => statuses.push([key, value]),
    },
  };
  const fire = (name, ev = {}, c = ctx) => {
    let result;
    for (const fn of handlers.get(name) ?? []) result = fn(ev, c) ?? result;
    return result;
  };
  installUltra(pi, { env, home, cwd });
  return { pi, ctx, commands, notices, statuses, branch, fire };
}

test("ultra state reads the newest session entry and survives a /clear reset boundary", () => {
  expect(ultraEnabled(undefined)).toBe(false);
  expect(ultraEnabled({ getBranch: () => [] })).toBe(false);
  const branch = [
    { type: "custom", customType: ULTRA_ENTRY, data: { on: true } },
    { type: "custom", customType: "other", data: { on: false } },
  ];
  expect(ultraEnabled({ getBranch: () => branch })).toBe(true);
  // OMP's /clear keeps the branch and appends a reset_boundary; the session
  // work mode carries across it, so scanning past it must still find the entry.
  branch.push({ type: "reset_boundary" });
  expect(ultraEnabled({ getBranch: () => branch })).toBe(true);
  branch.push({ type: "custom", customType: ULTRA_ENTRY, data: { on: false } });
  expect(ultraEnabled({ getBranch: () => branch })).toBe(false);
  expect(ultraEnabled({ getBranch: () => { throw new Error("no session"); } })).toBe(false);
});

test("/ultra toggles, reports status and persists on the session branch", async () => {
  const h = host();
  const command = h.commands.get("ultra");
  expect(command).toBeTruthy();
  expect(command.description).toContain("workflow");

  await command.handler("", h.ctx);
  expect(h.branch).toEqual([{ type: "custom", customType: ULTRA_ENTRY, data: { on: true } }]);
  expect(h.statuses.at(-1)).toEqual(["ultra", "⚡ Ultra mode"]);
  expect(h.notices.at(-1).text).toContain("ON");

  await command.handler("status", h.ctx);
  expect(h.notices.at(-1).text).toContain("ON");

  await command.handler("off", h.ctx);
  expect(h.branch.at(-1).data).toEqual({ on: false });
  expect(h.statuses.at(-1)).toEqual(["ultra", undefined]);
  expect(h.notices.at(-1).text).toContain("OFF");

  await command.handler("status", h.ctx);
  expect(h.notices.at(-1).text).toContain("OFF");

  await command.handler("bogus", h.ctx);
  expect(h.notices.at(-1)).toEqual({ text: "Usage: /ultra [on|off|status]", level: "warning" });

  await command.handler("on", { ...h.ctx, agent: { kind: "sub" } });
  expect(h.branch.length).toBe(2);
});

test("/clear appends a reset_boundary and keeps the session's Ultra setting", async () => {
  const h = host();
  const command = h.commands.get("ultra");
  await command.handler("on", h.ctx);
  h.branch.push({ type: "reset_boundary" });
  h.fire("session_clear");
  expect(h.statuses.at(-1)).toEqual(["ultra", "⚡ Ultra mode"]);

  await command.handler("status", h.ctx);
  expect(h.notices.at(-1).text).toContain("ON");

  const injected = h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" });
  expect(injected.systemPrompt.length).toBe(2);
  expect(injected.systemPrompt[1]).toContain(ULTRA_MARKER);

  // The next toggle sees ON and switches off rather than re-enabling.
  await command.handler("", h.ctx);
  expect(h.branch.at(-1)).toEqual({ type: "custom", customType: ULTRA_ENTRY, data: { on: false } });
  expect(h.statuses.at(-1)).toEqual(["ultra", undefined]);
  expect(h.notices.at(-1).text).toContain("OFF");
});

test("session events mirror the persisted setting into the status line", () => {
  const h = host();
  h.fire("session_start");
  expect(h.statuses.at(-1)).toEqual(["ultra", undefined]);
  h.branch.push({ type: "custom", customType: ULTRA_ENTRY, data: { on: true } });
  h.fire("session_switch");
  expect(h.statuses.at(-1)).toEqual(["ultra", "⚡ Ultra mode"]);
  h.fire("session_shutdown");
  expect(h.statuses.at(-1)).toEqual(["ultra", undefined]);
});

test("before_agent_start appends the Ultra block only while active, without duplicates", () => {
  const h = host();
  expect(h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" })).toBeUndefined();

  h.branch.push({ type: "custom", customType: ULTRA_ENTRY, data: { on: true } });
  const first = h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" });
  expect(first.systemPrompt.length).toBe(2);
  expect(first.systemPrompt[0]).toBe("base");
  const block = first.systemPrompt[1];
  expect(block).toContain(ULTRA_MARKER);
  for (const needle of ["workflow", "subsession", "task", "parallel(", "pipeline("]) expect(block).toContain(needle);

  // OMP chains handlers: feeding the block back must leave it alone, not stack copies.
  const again = h.fire("before_agent_start", { systemPrompt: ["base", block], prompt: "hello" });
  expect(again).toBeUndefined();

  // Subagents keep their own prompts.
  expect(
    h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" }, { ...h.ctx, agent: { kind: "sub" } })
  ).toBeUndefined();

  // Turning the mode off removes the block even from an already-extended prompt.
  h.branch.push({ type: "custom", customType: ULTRA_ENTRY, data: { on: false } });
  expect(h.fire("before_agent_start", { systemPrompt: ["base", block], prompt: "hello" })).toEqual({
    systemPrompt: ["base"],
  });
  expect(h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" })).toBeUndefined();

  // Turning Ultra on strips the default lightweight workflow hint so there is no duplication.
  h.branch.push({ type: "custom", customType: ULTRA_ENTRY, data: { on: true } });
  const replaced = h.fire("before_agent_start", {
    systemPrompt: ["base", `${WORKFLOW_HINT_MARKER}\n# Multi-agent orchestration`],
    prompt: "hello",
  });
  expect(replaced.systemPrompt.length).toBe(2);
  expect(replaced.systemPrompt[1]).toContain(ULTRA_MARKER);
  expect(replaced.systemPrompt[1]).toContain("parallelSettled");
  expect(replaced.systemPrompt[1]).toContain("workflowStats()");
});

test("ultracode keyword opts one prompt in and ignores code spans and fences", () => {
  expect(promptWantsUltra("ultracode: audit every route under src/routes")).toBe(true);
  expect(promptWantsUltra("Please use ULTRAcode for this migration")).toBe(true);
  expect(promptWantsUltra("`ultracode`")).toBe(false);
  expect(promptWantsUltra("find the file that mentions `ultracode`")).toBe(false);
  expect(promptWantsUltra("```\nultracode\n```")).toBe(false);
  expect(promptWantsUltra("ultracodes")).toBe(false);
  expect(promptWantsUltra("")).toBe(false);

  const h = host();
  const result = h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "ultracode: audit the repo" });
  expect(result.systemPrompt.length).toBe(2);
  expect(result.systemPrompt[1]).toContain(ULTRA_MARKER);
  // The keyword does not persist the session setting.
  expect(ultraEnabled(h.ctx.sessionManager)).toBe(false);
});

test("the Ultra block lists saved workflows and falls back when there are none", () => {
  const cwd = dir();
  const home = dir();
  put(
    join(cwd, ".omp", "workflows", "triage.js"),
    `export const meta = { name: "triage", description: "Scan and verify", phases: [{ title: "Scan" }, { title: "Verify" }] };\nreturn 1;`
  );
  const withSaved = ultraPrompt({ cwd, env: {}, home });
  expect(withSaved).toContain("- `triage` (project) — Scan and verify — phases: Scan → Verify");

  const empty = ultraPrompt({ cwd: dir(), env: {}, home: dir() });
  expect(empty).toContain("None saved yet");
});
