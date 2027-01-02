import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  DEFAULT_WORKFLOW_TIMEOUT_SECONDS, MAX_WORKFLOW_AGENTS, MAX_WORKFLOW_CONCURRENCY,
  MAX_WORKFLOW_RESULT_CHARS, MAX_WORKFLOW_TIMEOUT_SECONDS, WORKFLOW_HINT_MARKER,
  buildWorkflowEvalCode, findEvalTool, findWorkflowScript, installWorkflow,
  listWorkflowScripts, parseWorkflowCommandArgs, parseWorkflowMeta,
  parseWorkflowToolArgs, prepareWorkflowBody, readWorkflowSource,
  runWorkflow, workflowHint, workflowSearchDirs,
} from "../src/omp-tabs-workflow.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const dir of temp) rmSync(dir, { recursive: true, force: true });
  temp.clear();
});

function dir() {
  const value = mkdtempSync(join(tmpdir(), "omp-tabs-workflow-"));
  temp.add(value);
  return value;
}

const T = {
  Object: (fields = {}) => ({ kind: "object", fields }),
  String: (o = {}) => ({ kind: "string", ...o }),
  Number: (o = {}) => ({ kind: "number", ...o }),
  Optional: (x) => ({ optional: true, ...x }),
};

function fakeEval({ onAgent, fail } = {}) {
  const calls = [];
  const phases = [];
  const tool = {
    async execute(callId, params) {
      calls.push({ callId, ...params });
      if (fail) throw new Error(fail);
      const previous = {
        agent: globalThis.agent,
        phase: globalThis.phase,
      };
      globalThis.agent = (prompt, opts) => ({
        wait: async () => {
          if (onAgent) return await onAgent(prompt, opts, calls);
          if (opts?.schema) return { prompt };
          return "reply:" + prompt;
        },
      });
      globalThis.phase = (title) => phases.push(title);
      try {
        const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
        await new AsyncFunction(params.code)();
        return { content: [{ type: "text", text: "" }] };
      } catch (error) {
        return { content: [{ type: "text", text: String(error?.stack || error) }], isError: true };
      } finally {
        for (const key of ["agent", "phase"]) {
          if (previous[key] === undefined) delete globalThis[key];
          else globalThis[key] = previous[key];
        }
      }
    },
  };
  tool.calls = calls;
  tool.phases = phases;
  return tool;
}

function host({ cwd = dir(), env = {}, evalTool, evalAvailable = () => true, home } = {}) {
  const handlers = new Map();
  const commands = new Map();
  const tools = new Map();
  const notices = [];
  const views = [];
  const statuses = [];
  const session = { getToolByName: (name) => (name === "eval" && evalAvailable() ? evalTool : undefined) };
  const pi = {
    typebox: { Type: T },
    pi: { AgentRegistry: { global: () => ({ list: () => [{ id: "Main", session }] }) } },
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    registerTool: (tool) => tools.set(tool.name, tool),
    registerCommand: (name, command) => commands.set(name, command),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    cwd,
    sessionManager: {
      getSessionId: () => "11111111-2222-3333-4444-555555555555",
      getSessionDir: () => join(cwd, ".sessions"),
      getCwd: () => cwd,
    },
    ui: {
      notify: (text, level) => notices.push({ text, level }),
      setStatus: (key, value) => statuses.push([key, value]),
      custom: (factory) => {
        const view = factory({ requestRender() {}, size: () => ({ rows: 20 }) }, { fg: (_color, s) => s }, {}, () => {});
        views.push(view);
        return undefined;
      },
    },
  };
  installWorkflow(pi, { env, home, cwd });
  return { pi, ctx, tools, commands, notices, views, statuses, handlers };
}

test("meta parsing is literal-only and body preparation strips module syntax", () => {
  const source = `export const meta = {
  name: "triage",
  description: 'Find {bugs} in the code',
  phases: [
    { title: "Scan", detail: "serial" },
    { title: \`Verify\` },
  ],
};
import { readFileSync } from "node:fs";
export const helper = 1;
export default async function () { return helper; }
const body = 2;
`;
  expect(parseWorkflowMeta(source)).toEqual({
    name: "triage",
    description: "Find {bugs} in the code",
    phases: ["Scan", "Verify"],
  });
  const prepared = prepareWorkflowBody(source);
  expect(prepared.imports).toContain('import { readFileSync } from "node:fs";');
  expect(prepared.body).not.toContain("export const meta");
  expect(prepared.body).not.toContain("export const helper");
  expect(prepared.body).not.toContain("export default");
  expect(prepared.body).toContain("const helper = 1;");
  expect(prepared.body).toContain("return async function () { return helper; }");
  expect(prepared.body).toContain("const body = 2;");
  expect(parseWorkflowMeta("return 1;")).toEqual({ name: "", description: "", phases: [] });
});

test("workflow lookup searches project then user folders and rejects bad names", () => {
  const root = dir();
  const cwd = join(root, "project");
  const home = join(root, "home");
  const write = (base, relativePath, text) => {
    const target = join(base, relativePath);
    mkdirSync(join(target, ".."), { recursive: true });
    writeFileSync(target, text);
    return target;
  };
  write(cwd, join(".omp", "workflows", "triage.js"), `export const meta = { name: "triage", description: "project triage", phases: [{ title: "Scan" }] };\nreturn "project";`);
  write(cwd, join(".claude", "workflows", "review.js"), `export const meta = { name: "review", description: "review it" };\nreturn "review";`);
  write(home, join(".claude", "workflows", "triage.js"), `export const meta = { name: "triage", description: "home triage" };\nreturn "home";`);
  write(home, join(".omp", "workflows", "personal.js"), `export const meta = { name: "personal" };\nreturn "personal";`);
  write(cwd, join(".omp", "workflows", "bad name.js"), "return 1;");
  write(cwd, join(".omp", "workflows", "notes.txt"), "not js");

  const options = { cwd, home, env: {} };
  expect(workflowSearchDirs(options)).toEqual([
    { scope: "project", dir: join(cwd, ".omp", "workflows") },
    { scope: "project", dir: join(cwd, ".claude", "workflows") },
    { scope: "user", dir: join(home, ".omp", "workflows") },
    { scope: "user", dir: join(home, ".claude", "workflows") },
  ]);
  const scripts = listWorkflowScripts(options);
  expect(scripts.map((script) => script.name)).toEqual(["personal", "review", "triage"]);
  expect(scripts.find((script) => script.name === "triage")).toMatchObject({
    scope: "project",
    description: "project triage",
    phases: ["Scan"],
  });
  expect(scripts.some((script) => script.name === "bad name")).toBe(false);

  expect(findWorkflowScript("triage", options)).toMatchObject({
    name: "triage",
    scope: "project",
    path: join(cwd, ".omp", "workflows", "triage.js"),
  });
  expect(findWorkflowScript("../triage", options)).toBeNull();
  expect(findWorkflowScript("missing", options)).toBeNull();

  const named = readWorkflowSource({ name: "triage" }, options);
  expect(named).toMatchObject({ ok: true, name: "triage", scope: "project" });
  expect(named.meta.description).toBe("project triage");
  const missing = readWorkflowSource({ name: "missing" }, options);
  expect(missing.ok).toBe(false);
  expect(missing.error).toContain("Available: personal, review, triage");
  expect(readWorkflowSource({ name: "triage", script: "return 1;" }, options).ok).toBe(false);
  expect(readWorkflowSource({ name: "../triage" }, options).ok).toBe(false);

  const inline = readWorkflowSource({ script: `export const meta = { name: "inline-demo" };\nreturn 1;` }, options);
  expect(inline).toMatchObject({ ok: true, name: "inline-demo", scope: "inline" });
  const inlineDefault = readWorkflowSource({ script: "return 2;" }, options);
  expect(inlineDefault.name).toBe("inline");

  const byPath = readWorkflowSource({ path: join(cwd, ".claude", "workflows", "review.js") }, options);
  expect(byPath).toMatchObject({ ok: true, scope: "project", name: "review" });
  const userPath = readWorkflowSource({ path: join(home, ".omp", "workflows", "personal.js") }, options);
  expect(userPath).toMatchObject({ ok: true, scope: "user", name: "personal" });
});

test("tool and command argument parsing", () => {
  expect(parseWorkflowToolArgs(undefined)).toBeUndefined();
  expect(parseWorkflowToolArgs("  ")).toBeUndefined();
  expect(parseWorkflowToolArgs('{"items":[1,2]}')).toEqual({ items: [1, 2] });
  expect(() => parseWorkflowToolArgs("{bad")).toThrow();
  expect(parseWorkflowCommandArgs("")).toBeUndefined();
  expect(parseWorkflowCommandArgs("hello world")).toBe("hello world");
  expect(parseWorkflowCommandArgs('["a","b"]')).toEqual(["a", "b"]);
  expect(parseWorkflowCommandArgs("2")).toBe(2);
  expect(parseWorkflowCommandArgs("true")).toBe(true);
});

test("generated code embeds args/meta and executes agent, parallel and pipeline", async () => {
  const src = `export const meta = { name: "demo", description: "Demo", phases: [{ title: "Plan" }, { title: "Work" }] };
const items = (args && args.items) || ["a", "b"];
const planned = await parallel(items.map((item) => () => agent("plan " + item, { label: "plan-" + item, phase: "Plan" })));
const reviewed = await pipeline(
  planned,
  (value) => agent("review " + value, { phase: "Work", schema: { type: "object" } }),
  (value, index) => ({ index, result: value, name: meta.name }),
);
return reviewed;
`;
  const code = buildWorkflowEvalCode({
    source: src,
    args: { items: ["x", "y"] },
    resultPath: join(dir(), "result.json"),
    meta: parseWorkflowMeta(src),
  });
  expect(code).toContain('const args = {"items":["x","y"]};');
  expect(code).toContain('const meta = {"name":"demo","description":"Demo","phases":["Plan","Work"]};');

  const evalTool = fakeEval();
  const result = await runWorkflow({ script: src }, { cwd: dir(), env: {}, args: { items: ["x", "y"] }, evalTool, ctx: host().ctx });
  expect(result.ok).toBe(true);
  expect(result.name).toBe("demo");
  expect(result.meta.phases).toEqual(["Plan", "Work"]);
  expect(result.text).toBe(JSON.stringify([
    { index: 0, result: { prompt: "review reply:plan x" }, name: "demo" },
    { index: 1, result: { prompt: "review reply:plan y" }, name: "demo" },
  ], null, 2));
  expect(evalTool.phases).toEqual(["Plan", "Work"]);
  expect(evalTool.calls).toHaveLength(1);
  expect(evalTool.calls[0].language).toBe("js");
  expect(evalTool.calls[0].timeout).toBe(DEFAULT_WORKFLOW_TIMEOUT_SECONDS);
  const logged = [];
  const onAgent = (prompt, opts) => {
    logged.push({ prompt, opts });
    if (opts?.schema) return { prompt, structured: true };
    return "reply:" + prompt;
  };
  const second = await runWorkflow({ script: src }, { cwd: dir(), env: {}, args: { items: ["q"] }, evalTool: fakeEval({ onAgent }), ctx: host().ctx });
  expect(second.ok).toBe(true);
  expect(second.value).toEqual([{ index: 0, result: { prompt: "review reply:plan q", structured: true }, name: "demo" }]);
  expect(logged[0].opts).toEqual({ label: "plan-q" });
  expect(logged[1].opts).toEqual({ schema: { type: "object" } });
});

test("args and meta are visible; undefined args stay undefined", async () => {
  const withArgs = await runWorkflow(
    { script: `export const meta = { name: "args-demo" };\nreturn { x: args.x, list: args.list, name: meta.name };` },
    { cwd: dir(), env: {}, args: { x: 1, list: ["q"] }, evalTool: fakeEval() },
  );
  expect(withArgs.ok).toBe(true);
  expect(withArgs.value).toEqual({ x: 1, list: ["q"], name: "args-demo" });
  expect(withArgs.text).toContain('"x": 1');

  const withoutArgs = await runWorkflow(
    { script: `return { undef: typeof args === "undefined", name: meta.name };` },
    { cwd: dir(), env: {}, evalTool: fakeEval() },
  );
  expect(withoutArgs.ok).toBe(true);
  expect(withoutArgs.value).toEqual({ undef: true, name: "" });
});

test("Claude agent options map onto OMP agent(), including model aliases", async () => {
  const log = [];
  const onAgent = (prompt, opts) => {
    log.push({ prompt, opts });
    return prompt;
  };
  const script = `const a = await agent("h", { model: "haiku", phase: "P" });
const b = await agent("o", { model: "opus" });
const c = await agent("m", { model: "provider/model-x" });
const d = await agent("t", { agentType: "scout", model: "haiku" });
const e = await agent("s", { schemaMode: "strict", model: "haiku", label: "  lab  ", isolated: true });
const f = await agent("p", { phase: "P" });
return [a, b, c, d, e, f];`;
  const evalTool = fakeEval({ onAgent });
  const result = await runWorkflow({ script }, { cwd: dir(), env: {}, evalTool });
  expect(result.ok).toBe(true);
  expect(log).toEqual([
    { prompt: "h", opts: { agent: "sonic" } },
    { prompt: "o", opts: {} },
    { prompt: "m", opts: { model: "provider/model-x" } },
    { prompt: "t", opts: { agent: "scout" } },
    { prompt: "s", opts: { label: "lab", schemaMode: "strict", agent: "sonic", isolated: true } },
    { prompt: "p", opts: {} },
  ]);
  expect(evalTool.phases).toEqual(["P"]);
});

test("parallel and pipeline isolate agent failures as null", async () => {
  const onAgent = (prompt) => {
    if (String(prompt).includes("FAIL")) throw new Error("agent boom");
    return "reply:" + prompt;
  };
  const script = `const failedParallel = await parallel([
  () => agent("FAIL"),
  () => agent("ok"),
  () => Promise.reject(new Error("nope")),
  () => { throw new Error("sync"); },
  () => "plain",
]);
const objectParallel = await parallel({ a: () => agent("A"), b: () => agent("FAIL") });
const ordered = await pipeline(["ok", "FAIL", "ok2"], (item) => agent(item));
const skipped = await pipeline([1, 2], [
  (n) => n + 1,
  (n) => { if (n === 3) throw new Error("stop"); return n * 10; },
  (n) => n + 100,
]);
const nullStage = await pipeline(["x"], () => null, () => { throw new Error("must not run"); });
return { failedParallel, objectParallel, ordered, skipped, nullStage };`;
  const result = await runWorkflow({ script }, { cwd: dir(), env: {}, evalTool: fakeEval({ onAgent }) });
  expect(result.ok).toBe(true);
  expect(result.value).toEqual({
    failedParallel: [null, "reply:ok", null, null, "plain"],
    objectParallel: { a: "reply:A", b: null },
    ordered: ["reply:ok", null, "reply:ok2"],
    skipped: [120, null],
    nullStage: [null],
  });
});

test("top-level failures and syntax errors return errors", async () => {
  const failed = await runWorkflow(
    { script: `return await agent("FAIL");` },
    { cwd: dir(), env: {}, evalTool: fakeEval({ onAgent: () => { throw new Error("agent boom"); } }) },
  );
  expect(failed.ok).toBe(false);
  expect(failed.text).toContain("agent boom");

  const thrown = await runWorkflow({ script: `throw new Error("top boom");` }, { cwd: dir(), env: {}, evalTool: fakeEval() });
  expect(thrown.ok).toBe(false);
  expect(thrown.text).toContain("top boom");

  const syntax = await runWorkflow({ script: `return ???;` }, { cwd: dir(), env: {}, evalTool: fakeEval() });
  expect(syntax.ok).toBe(false);
  expect(syntax.text.length).toBeGreaterThan(0);
});

test("concurrency, agent-call caps, timeouts and result truncation", async () => {
  let active = 0;
  let peak = 0;
  const gates = [];
  const onAgent = async (prompt) => {
    active++;
    peak = Math.max(peak, active);
    await new Promise((resolve) => gates.push(resolve));
    active--;
    return prompt;
  };
  const running = runWorkflow(
    { script: `return await parallel([1, 2, 3, 4].map((n) => () => agent("job" + n)));` },
    { cwd: dir(), env: {}, limits: { maxConcurrent: 2 }, evalTool: fakeEval({ onAgent }) },
  );
  let released = 0;
  while (released < 4) {
    while (gates.length <= released) await new Promise((resolve) => setTimeout(resolve, 1));
    expect(peak).toBeLessThanOrEqual(2);
    gates[released++]();
  }
  const result = await running;
  expect(result.ok).toBe(true);
  expect(result.value).toEqual(["job1", "job2", "job3", "job4"]);
  expect(peak).toBe(2);

  const capped = await runWorkflow(
    { script: `return await parallel(["a", "b", "c"].map((n) => () => agent(n)));` },
    { cwd: dir(), env: {}, limits: { maxAgents: 2 }, evalTool: fakeEval() },
  );
  expect(capped.ok).toBe(true);
  expect(capped.value).toEqual(["reply:a", "reply:b", null]);
  expect(MAX_WORKFLOW_AGENTS).toBe(1000);
  expect(MAX_WORKFLOW_CONCURRENCY).toBe(16);

  const evalTool = fakeEval();
  const timed = await runWorkflow({ script: `return 1;`, timeout: 99999 }, { cwd: dir(), env: {}, evalTool });
  expect(timed.ok).toBe(true);
  expect(evalTool.calls[0].timeout).toBe(MAX_WORKFLOW_TIMEOUT_SECONDS);
  const timedDefault = await runWorkflow({ script: `return 1;`, timeout: -5 }, { cwd: dir(), env: {}, evalTool });
  expect(timedDefault.ok).toBe(true);
  expect(evalTool.calls[1].timeout).toBe(DEFAULT_WORKFLOW_TIMEOUT_SECONDS);

  const long = "x".repeat(MAX_WORKFLOW_RESULT_CHARS + 50);
  const truncated = await runWorkflow({ script: `return ${JSON.stringify(long)};` }, { cwd: dir(), env: {}, evalTool: fakeEval() });
  expect(truncated.ok).toBe(true);
  expect(truncated.text).toContain("truncated 50 of");
  expect(truncated.text.startsWith("x".repeat(MAX_WORKFLOW_RESULT_CHARS))).toBe(true);
  expect(truncated.text.length).toBeLessThan(long.length + 200);
});

test("missing eval tool, throwing eval tool and empty results are reported", async () => {
  const ctx = host().ctx;
  const missing = await runWorkflow({ script: `return 1;` }, { cwd: dir(), env: {}, pi: { pi: { AgentRegistry: { global: () => ({ list: () => [] }) } } }, ctx });
  expect(missing.ok).toBe(false);
  expect(missing.text).toContain("eval tool is unavailable");

  const throwing = fakeEval({ fail: "kernel down" });
  const started = await runWorkflow({ script: `return 1;` }, { cwd: dir(), env: {}, evalTool: throwing, ctx });
  expect(started.ok).toBe(false);
  expect(started.text).toContain("failed to start");
  expect(started.text).toContain("kernel down");

  const noFile = {
    async execute() {
      return { isError: true, content: [{ type: "text", text: "SyntaxError: broken" }] };
    },
  };
  const broken = await runWorkflow({ script: `return 1;` }, { cwd: dir(), env: {}, evalTool: noFile, ctx });
  expect(broken.ok).toBe(false);
  expect(broken.text).toContain("SyntaxError: broken");

  const empty = await runWorkflow({ script: `return "";` }, { cwd: dir(), env: {}, evalTool: fakeEval() });
  expect(empty.ok).toBe(true);
  expect(empty.text).toContain("empty string");
  const nothing = await runWorkflow({ script: `const x = 1;` }, { cwd: dir(), env: {}, evalTool: fakeEval() });
  expect(nothing.ok).toBe(true);
  expect(nothing.text).toContain("no value");
});

test("workflow tool and /workflow command run saved scripts and render output", async () => {
  const cwd = dir();
  const wfDir = join(cwd, ".omp", "workflows");
  mkdirSync(wfDir, { recursive: true });
  writeFileSync(
    join(wfDir, "saved.js"),
    `export const meta = { name: "saved", description: "Add numbers", phases: [{ title: "Calc" }] };\nreturn { sum: (args?.a ?? 0) + (args?.b ?? 42) };`,
  );
  let available = true;
  const evalTool = fakeEval();
  const h = host({ cwd, evalTool, evalAvailable: () => available });
  const workflow = h.tools.get("workflow");
  expect(workflow?.loadMode).toBe("essential");
  expect(workflow?.approval).toBe("exec");
  expect(workflow?.description).toContain("export const meta");
  expect(h.commands.get("workflow")?.description).toContain(".omp/workflows");

  const saved = await workflow.execute("call-1", { name: "saved", args: '{"a":2,"b":3}' }, undefined, undefined, h.ctx);
  expect(saved.isError).toBeUndefined();
  expect(saved.content[0].text).toContain('"sum": 5');
  expect(saved.details).toMatchObject({
    ok: true,
    workflow: { name: "saved", description: "Add numbers", phases: ["Calc"] },
    source: { scope: "project" },
  });
  expect(evalTool.calls[0].timeout).toBe(DEFAULT_WORKFLOW_TIMEOUT_SECONDS);

  const inline = await workflow.execute("call-2", { script: "return 6 * 7;" }, undefined, undefined, h.ctx);
  expect(inline.isError).toBeUndefined();
  expect(inline.content[0].text).toBe("42");
  expect(inline.details.source.scope).toBe("inline");

  const both = await workflow.execute("call-3", { name: "saved", script: "return 1;" }, undefined, undefined, h.ctx);
  expect(both.isError).toBe(true);
  expect(both.content[0].text).toContain("exactly one");
  const badArgs = await workflow.execute("call-4", { name: "saved", args: "{" }, undefined, undefined, h.ctx);
  expect(badArgs.isError).toBe(true);
  expect(badArgs.content[0].text).toContain("Invalid workflow args JSON");
  const missing = await workflow.execute("call-5", { name: "ghost" }, undefined, undefined, h.ctx);
  expect(missing.isError).toBe(true);
  expect(missing.content[0].text).toContain('Workflow "ghost" not found');
  expect(missing.content[0].text).toContain("Available: saved");

  available = false;
  const noEval = await workflow.execute("call-6", { name: "saved" }, undefined, undefined, h.ctx);
  expect(noEval.isError).toBe(true);
  expect(noEval.content[0].text).toContain("eval tool is unavailable");
  available = true;

  const command = h.commands.get("workflow");
  await command.handler("", h.ctx);
  const listRows = h.views.at(-1).render(120).join("\n");
  expect(listRows).toContain("Workflows (1)");
  expect(listRows).toContain("saved (project) — Add numbers · Calc");

  await command.handler('saved {"a":4,"b":6}', h.ctx);
  const runRows = h.views.at(-1).render(120).join("\n");
  expect(runRows).toContain('"sum": 10');
  expect(h.statuses).toContainEqual(["workflow", "Running saved…"]);
  expect(h.statuses.at(-1)).toEqual(["workflow", undefined]);

  await command.handler("ghost", h.ctx);
  expect(h.views.at(-1).render(120).join("\n")).toContain('Workflow "ghost" not found');

  await command.handler("help", h.ctx);
  expect(h.views.at(-1).render(120).join("\n")).toContain("Usage: /workflow");

  const emptyCwd = dir();
  const emptyHost = host({ cwd: emptyCwd, evalTool });
  await emptyHost.commands.get("workflow").handler("", emptyHost.ctx);
  expect(emptyHost.notices.at(-1).text).toContain("No saved workflows");
});

test("command falls back to notify without a custom UI and ignores non-main contexts", async () => {
  const cwd = dir();
  const wfDir = join(cwd, ".omp", "workflows");
  mkdirSync(wfDir, { recursive: true });
  writeFileSync(join(wfDir, "echo.js"), `return args;`);
  const h = host({ cwd, evalTool: fakeEval() });
  await h.commands.get("workflow").handler("echo hi there", {
    ...h.ctx,
    ui: { notify: h.ctx.ui.notify },
  });
  expect(h.notices.at(-1)).toMatchObject({ text: "hi there", level: "info" });

  const before = h.statuses.length;
  await h.commands.get("workflow").handler("echo nope", { ...h.ctx, agent: { kind: "child" } });
  expect(h.statuses.length).toBe(before);
  expect(h.notices.at(-1).text).toBe("hi there");
});

test("workflow tool lists saved workflows when called without a source and steers toward orchestration", async () => {
  const cwd = dir();
  const home = dir();
  mkdirSync(join(cwd, ".omp", "workflows"), { recursive: true });
  writeFileSync(
    join(cwd, ".omp", "workflows", "triage.js"),
    `export const meta = { name: "triage", description: "Scan and verify", phases: [{ title: "Scan" }, { title: "Verify" }] };\nreturn 1;`
  );
  const h = host({ cwd, home });
  const tool = h.tools.get("workflow");
  expect(tool.description).toContain("Use for substantive multi-step work");
  expect(tool.description).toContain("Call with no `name`/`script`/`path` to list saved workflows");
  const listed = await tool.execute("call-list", {}, undefined, undefined, h.ctx);
  expect(listed.isError).toBeUndefined();
  expect(listed.content[0].text).toBe("- triage (project) — Scan and verify — phases: Scan → Verify");
  expect(listed.details).toEqual({ ok: true, workflows: ["triage"] });

  const empty = host({ cwd: dir(), home: dir() });
  const none = await empty.tools.get("workflow").execute("call-empty", {}, undefined, undefined, empty.ctx);
  expect(none.content[0].text).toContain("No saved workflows");
});

test("export default functions are invoked with args instead of returning the function", async () => {
  const asyncDefault = await runWorkflow(
    { script: `export default async function (input) { return { doubled: (input?.n ?? 0) * 2 }; }` },
    { cwd: dir(), env: {}, args: { n: 21 }, evalTool: fakeEval() },
  );
  expect(asyncDefault.ok).toBe(true);
  expect(asyncDefault.value).toEqual({ doubled: 42 });

  const syncArrow = await runWorkflow(
    { script: `export default (input) => ({ msg: "hi " + input?.who });` },
    { cwd: dir(), env: {}, args: { who: "world" }, evalTool: fakeEval() },
  );
  expect(syncArrow.ok).toBe(true);
  expect(syncArrow.value).toEqual({ msg: "hi world" });
});

test("parallelSettled and workflowStats expose failures without breaking parallel() compatibility", async () => {
  const onAgent = (prompt) => {
    if (String(prompt).includes("BAD")) throw new Error("boom: rate limit");
    return "ok:" + prompt;
  };
  const settled = await runWorkflow(
    {
      script: `const res = await parallelSettled([
  () => agent("GOOD", { label: "seat-1", phase: "Review" }),
  () => agent("BAD", { label: "seat-2", phase: "Review" }),
  () => { throw new Error("plain failure"); },
]);
return { res, stats: workflowStats() };`,
    },
    { cwd: dir(), env: {}, evalTool: fakeEval({ onAgent }) },
  );
  expect(settled.ok).toBe(true);
  expect(settled.value.res).toEqual([
    { ok: true, value: "ok:GOOD" },
    { ok: false, error: "boom: rate limit" },
    { ok: false, error: "plain failure" },
  ]);
  expect(settled.value.stats).toMatchObject({ total: 2, running: 0, completed: 1, failed: 1, phases: ["Review"] });
  expect(settled.value.stats.errors).toHaveLength(2);
  expect(settled.text).toContain("[workflow stats: 1/2 agents succeeded, 1 failed");
  expect(settled.text).toContain("boom: rate limit");

  const clean = await runWorkflow(
    { script: `return await parallel([() => agent("A")]);` },
    { cwd: dir(), env: {}, evalTool: fakeEval() },
  );
  expect(clean.ok).toBe(true);
  expect(clean.stats).toMatchObject({ total: 1, completed: 1, failed: 0 });
  expect(clean.text).not.toContain("[workflow stats:");
});

test("auto-backgrounded eval preserves resultPath and reports backgrounded status", async () => {
  const byDetails = {
    async execute() {
      return { content: [{ type: "text", text: "Still running." }], details: { backgrounded: true, jobId: "j1" } };
    },
  };
  const r1 = await runWorkflow({ script: `return 1;` }, { cwd: dir(), env: {}, evalTool: byDetails });
  expect(r1.ok).toBe(true);
  expect(r1.backgrounded).toBe(true);
  expect(r1.jobId).toBe("j1");
  expect(r1.text).toContain("Result will be written to:");
  expect(r1.resultPath).toBeTruthy();

  const byText = {
    async execute() {
      return { content: [{ type: "text", text: "[backgrounded as j2]" }] };
    },
  };
  const r2 = await runWorkflow({ script: `return 1;` }, { cwd: dir(), env: {}, evalTool: byText });
  expect(r2.ok).toBe(true);
  expect(r2.backgrounded).toBe(true);
  expect(r2.text).toContain("[backgrounded as j2]");
  expect(existsSync(r2.resultPath)).toBe(false); // eval mock never wrote it, but runWorkflow didn't error out
});

test("agent() bridge supports globalThis.wait fallback, direct values, reasoning_effort and timeout", async () => {
  const seen = [];
  const evalTool = {
    async execute(_callId, params) {
      const prev = { agent: globalThis.agent, wait: globalThis.wait };
      globalThis.agent = (prompt, opts) => {
        seen.push({ prompt, opts });
        if (prompt === "direct") return "inline-value";
        return { id: "h-" + prompt }; // no .wait() method
      };
      globalThis.wait = async (handles) => handles.map((h) => "waited:" + h.id);
      try {
        const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
        const ret = await new AsyncFunction(params.code)();
        return { content: [{ type: "text", text: String(ret ?? "") }] };
      } finally {
        for (const k of ["agent", "wait"]) {
          if (prev[k] === undefined) delete globalThis[k];
          else globalThis[k] = prev[k];
        }
      }
    },
  };
  const result = await runWorkflow(
    {
      script: `const a = await agent("one", { reasoning_effort: "low", timeout: 45 });
const b = await agent("direct", { thinkingLevel: "high" });
return { a, b };`,
    },
    { cwd: dir(), env: {}, evalTool },
  );
  expect(result.ok).toBe(true);
  expect(result.value).toEqual({ a: "waited:h-one", b: "inline-value" });
  expect(seen).toEqual([
    { prompt: "one", opts: { reasoning_effort: "low", timeout: 45 } },
    { prompt: "direct", opts: { reasoning_effort: "high" } },
  ]);
});

test("live progress polling updates onUpdate, /workflow status, and renderCall/renderResult", async () => {
  const evalTool = fakeEval({
    onAgent: async (prompt) => {
      await new Promise((resolve) => setTimeout(resolve, 15));
      return "done:" + prompt;
    },
  });
  const updates = [];
  const cwd = dir();
  mkdirSync(join(cwd, ".omp", "workflows"), { recursive: true });
  writeFileSync(
    join(cwd, ".omp", "workflows", "prog.js"),
    `export const meta = { name: "prog", description: "Progress demo", phases: [{ title: "Scan" }] };\nreturn await parallel(["a", "b"].map((x) => () => agent(x, { label: x, phase: "Scan" })));`,
  );
  const h = host({ cwd, evalTool });
  const tool = h.tools.get("workflow");
  const res = await tool.execute(
    "call-prog",
    { name: "prog" },
    undefined,
    (u) => updates.push(u),
    h.ctx,
  );
  expect(res.isError).toBeUndefined();
  expect(res.details.stats).toMatchObject({ total: 2, completed: 2, failed: 0 });
  expect(updates.length).toBeGreaterThan(0);
  expect(updates.at(-1).details.running).toBe(true);

  const callView = tool.renderCall({ name: "prog", args: '{"x":1}' }, { expanded: false }).render(80).join("\n");
  expect(callView).toContain("workflow prog");
  const inlineCall = tool.renderCall({ script: 'export const meta = { name: "x" };\nreturn 1;' }, { expanded: true }).render(80).join("\n");
  expect(inlineCall).toContain("workflow x");
  expect(inlineCall).toContain("return 1;");
  const listCall = tool.renderCall({}, { expanded: false }).render(80).join("\n");
  expect(listCall).toContain("workflow list");

  const runningView = tool.renderResult(updates.at(-1), { expanded: false }).render(80).join("\n");
  expect(runningView).toContain("agents");
  const doneView = tool.renderResult(res, { expanded: false }).render(80).join("\n");
  expect(doneView).toContain("2/2 agents");
  const bgView = tool.renderResult({ content: [{ type: "text", text: "bg" }], details: { backgrounded: true, jobId: "j9" } }, { expanded: true }).render(80).join("\n");
  expect(bgView).toContain("backgrounded (j9)");
  const errView = tool.renderResult({ isError: true, content: [{ type: "text", text: "boom" }], details: {} }, { expanded: false }).render(80).join("\n");
  expect(errView).toContain("boom");

  await h.commands.get("workflow").handler("prog", h.ctx);
  expect(h.statuses.some(([k, v]) => k === "workflow" && typeof v === "string" && v.includes("agents"))).toBe(true);
});

test("findEvalTool prefers ctx.session and matching agent id before Main", () => {
  const ctxTool = { id: "ctx" };
  const agentTool = { id: "agent" };
  const mainTool = { id: "main" };
  const pi = {
    pi: {
      AgentRegistry: {
        global: () => ({
          get: (id) => (id === "worker-1" ? { session: { getToolByName: () => agentTool } } : undefined),
          list: () => [{ id: "Main", session: { getToolByName: () => mainTool } }],
        }),
      },
    },
  };
  expect(findEvalTool(pi, { session: { getToolByName: () => ctxTool }, agent: { id: "worker-1" } })).toBe(ctxTool);
  expect(findEvalTool(pi, { agent: { id: "worker-1" } })).toBe(agentTool);
  expect(findEvalTool(pi, { agent: { id: "other" } })).toBe(mainTool);
});

test("before_agent_start appends the concise workflow hint once and yields to Ultra/Waste", () => {
  const h = host();
  const [handler] = h.handlers.get("before_agent_start");
  expect(handler).toBeTruthy();
  const first = handler({ systemPrompt: ["base"] }, h.ctx);
  expect(first.systemPrompt).toEqual(["base", workflowHint()]);
  expect(first.systemPrompt[1]).toContain(WORKFLOW_HINT_MARKER);
  expect(handler(first, h.ctx)).toBeUndefined();
  expect(handler({ systemPrompt: ["base"] }, { ...h.ctx, agent: { kind: "sub" } })).toBeUndefined();
  expect(handler({ systemPrompt: ["base", "<!-- omp-tabs-ultra -->\n# Ultra mode"] }, h.ctx)).toBeUndefined();
  expect(handler({ systemPrompt: ["base", "<!-- omp-tabs-waste -->\n# FMTBM"] }, h.ctx)).toBeUndefined();
});
