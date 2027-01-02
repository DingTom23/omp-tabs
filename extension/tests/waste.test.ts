import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  WASTE_DEFAULT_CAST,
  WASTE_ENTRY,
  WASTE_MARKER,
  WASTE_STATUS_TEXT,
  WASTE_TRIVIAL_CAST,
  installWaste,
  promptWantsWaste,
  wasteEnabled,
  wastePrompt,
} from "../src/omp-tabs-waste.ts";
import { WORKFLOW_HINT_MARKER } from "../src/omp-tabs-workflow.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const dir of temp) rmSync(dir, { recursive: true, force: true });
  temp.clear();
});

function dir() {
  const value = mkdtempSync(join(tmpdir(), "omp-tabs-waste-"));
  temp.add(value);
  return value;
}

function host({ cwd = dir(), env = {} } = {}) {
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
  installWaste(pi, { env, cwd });
  return { pi, ctx, commands, notices, statuses, branch, fire };
}

test("waste state reads the newest session entry and survives a /clear reset boundary", () => {
  expect(wasteEnabled(undefined)).toBe(false);
  expect(wasteEnabled({ getBranch: () => [] })).toBe(false);
  const branch = [
    { type: "custom", customType: WASTE_ENTRY, data: { on: true } },
    { type: "custom", customType: "other", data: { on: false } },
  ];
  expect(wasteEnabled({ getBranch: () => branch })).toBe(true);
  branch.push({ type: "reset_boundary" });
  expect(wasteEnabled({ getBranch: () => branch })).toBe(true);
  branch.push({ type: "custom", customType: WASTE_ENTRY, data: { on: false } });
  expect(wasteEnabled({ getBranch: () => branch })).toBe(false);
  expect(wasteEnabled({ getBranch: () => { throw new Error("no session"); } })).toBe(false);
});

test("/waste toggles, supports fmtbm alias, reports status and persists on the session branch", async () => {
  const h = host();
  const command = h.commands.get("waste");
  expect(command).toBeTruthy();
  expect(command.description).toContain("Fuck My Token Budget Mode");
  expect(command.description).toContain("workflow");

  await command.handler("", h.ctx);
  expect(h.branch).toEqual([{ type: "custom", customType: WASTE_ENTRY, data: { on: true } }]);
  expect(h.statuses.at(-1)).toEqual(["waste", WASTE_STATUS_TEXT]);
  expect(h.notices.at(-1).text).toContain("ON");
  expect(h.notices.at(-1).text).not.toContain("circus");
  expect(h.notices.at(-1).text).not.toContain("brace your quota");

  await command.handler("status", h.ctx);
  expect(h.notices.at(-1).text).toContain("ON");
  expect(h.notices.at(-1).text).toContain("fan-out/reduce/verify");

  await command.handler("off", h.ctx);
  expect(h.branch.at(-1).data).toEqual({ on: false });
  expect(h.statuses.at(-1)).toEqual(["waste", undefined]);
  expect(h.notices.at(-1).text).toBe("Fuck My Token Budget Mode OFF.");
  expect(h.notices.at(-1).text).not.toContain("Sanity restored");

  await command.handler("fmtbm", h.ctx);
  expect(h.branch.at(-1).data).toEqual({ on: true });
  expect(h.statuses.at(-1)).toEqual(["waste", WASTE_STATUS_TEXT]);

  await command.handler("off", h.ctx);
  await command.handler("status", h.ctx);
  expect(h.notices.at(-1).text).toContain("OFF");

  await command.handler("bogus", h.ctx);
  expect(h.notices.at(-1)).toEqual({ text: "Usage: /waste [on|off|status]", level: "warning" });

  await command.handler("on", { ...h.ctx, agent: { kind: "sub" } });
  expect(h.branch.length).toBe(4);
});

test("/clear appends a reset_boundary and keeps the session's FMTBM setting", async () => {
  const h = host();
  const command = h.commands.get("waste");
  await command.handler("on", h.ctx);
  h.branch.push({ type: "reset_boundary" });
  h.fire("session_clear");
  expect(h.statuses.at(-1)).toEqual(["waste", WASTE_STATUS_TEXT]);
});

test("session events mirror the persisted setting into the status line", () => {
  const h = host();
  h.fire("session_start");
  expect(h.statuses.at(-1)).toEqual(["waste", undefined]);
  h.branch.push({ type: "custom", customType: WASTE_ENTRY, data: { on: true } });
  h.fire("session_switch");
  expect(h.statuses.at(-1)).toEqual(["waste", WASTE_STATUS_TEXT]);
  h.fire("session_shutdown");
  expect(h.statuses.at(-1)).toEqual(["waste", undefined]);
});

test("before_agent_start appends the FMTBM block only while active, without duplicates, and strips workflow hint", () => {
  const h = host();
  expect(h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" })).toBeUndefined();

  h.branch.push({ type: "custom", customType: WASTE_ENTRY, data: { on: true } });
  const first = h.fire("before_agent_start", {
    systemPrompt: ["base", `${WORKFLOW_HINT_MARKER}\n# Multi-agent orchestration`],
    prompt: "hello",
  });
  expect(first.systemPrompt.length).toBe(2);
  expect(first.systemPrompt[0]).toBe("base");
  const block = first.systemPrompt[1];
  expect(block).toContain(WASTE_MARKER);
  for (const needle of [
    "Fuck My Token Budget Mode",
    "Fan-out",
    "Reduce",
    "Verify",
    "chunkSize",
    "parallelSettled(",
    "workflowStats()",
    "16 concurrent",
    "1,000",
    "subsession",
    "Run receipt",
  ]) {
    expect(block).toContain(needle);
  }
  expect(block).not.toContain("More tokens");
  expect(block).not.toContain("Sanity restored");
  expect(block).toContain(`default`);
  expect(block).toContain(`${WASTE_DEFAULT_CAST} seats`);
  expect(block).toContain(`at least ${WASTE_TRIVIAL_CAST} seats`);

  const again = h.fire("before_agent_start", { systemPrompt: ["base", block], prompt: "hello" });
  expect(again).toBeUndefined();

  expect(
    h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" }, { ...h.ctx, agent: { kind: "sub" } }),
  ).toBeUndefined();

  h.branch.push({ type: "custom", customType: WASTE_ENTRY, data: { on: false } });
  expect(h.fire("before_agent_start", { systemPrompt: ["base", block], prompt: "hello" })).toEqual({
    systemPrompt: ["base"],
  });
  expect(h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "hello" })).toBeUndefined();
});

test("fmtbm/fwtm/wastemode keywords opt one prompt in and ignore code spans and fences", () => {
  expect(promptWantsWaste("fmtbm: refactor the auth layer")).toBe(true);
  expect(promptWantsWaste("fwtm: what is 1+1")).toBe(true);
  expect(promptWantsWaste("Please use WASTEMODE for this migration")).toBe(true);
  expect(promptWantsWaste("don't waste tokens on this")).toBe(false);
  expect(promptWantsWaste("`fmtbm`")).toBe(false);
  expect(promptWantsWaste("find the file that mentions `fwtm`")).toBe(false);
  expect(promptWantsWaste("```\nfmtbm\n```")).toBe(false);
  expect(promptWantsWaste("fmtbms")).toBe(false);
  expect(promptWantsWaste("")).toBe(false);

  const h = host();
  const result = h.fire("before_agent_start", { systemPrompt: ["base"], prompt: "fmtbm: audit the repo" });
  expect(result.systemPrompt.length).toBe(2);
  expect(result.systemPrompt[1]).toContain(WASTE_MARKER);
  expect(wasteEnabled(h.ctx.sessionManager)).toBe(false);
});

test("wastePrompt renders the full Chinese block when OMP_TABS_LANG=zh", () => {
  const zh = wastePrompt({ env: { OMP_TABS_LANG: "zh" } });
  expect(zh).toContain(WASTE_MARKER);
  expect(zh).toContain("# Fuck My Token Budget Mode（FMTBM，beta）");
  expect(zh).toContain("扇出");
  expect(zh).toContain("归约");
  expect(zh).toContain("验证");
  expect(zh).toContain("chunkSize");
  expect(zh).toContain("parallelSettled(");
  expect(zh).toContain("workflowStats()");
  expect(zh).toContain("运行回执");
  expect(zh).not.toContain("理智");
  expect(zh).not.toContain("冷幽默");
  expect(zh).toContain("16 个并发");
  expect(zh).toContain("1,000");
});
