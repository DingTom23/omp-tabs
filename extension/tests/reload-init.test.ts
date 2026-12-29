import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { installCompactMessages } from "../src/omp-tabs-host.ts";
import { wrapPainter } from "../src/omp-tabs-look.ts";
import { installBuddy, BUDDY_ACTIVE_TOOLS, BUDDY_ESSENTIAL_TOOLS } from "../src/omp-tabs-buddy.ts";

const tempDirs = new Set<string>();
afterEach(() => {
  for (const dir of tempDirs) rmSync(dir, { recursive: true, force: true });
  tempDirs.clear();
});
function tempDir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-reload-init-"));
  tempDirs.add(d);
  return d;
}

const textTools = {
  visibleWidth: (s) => Bun.stringWidth(s),
  stripEscapes: (s) => Bun.stripANSI(s),
  sliceColumns: (s, start, end) => {
    let out = "";
    for (const ch of s) {
      if (Bun.stringWidth(out + ch) > end) break;
      out += ch;
    }
    return out;
  },
};
const cx = { width: 28, theme: { fg: (_color, text) => text } };
const pad = (s = "") => s + " ".repeat(cx.width - Bun.stringWidth(s));
const userSpec = { kind: "card", props: () => ({ role: "omp.user" }) };

// Same data structures and monotonic registration counter as pi-tui term/paint.ts.
// `roleRegistrations` never decrements, even when a painter is replaced or restored.
function createPainterRegistry() {
  const rolePainters = new Map();
  const roleRegistrations = new Map();
  const native = (node) => ({ rows: node.props().nativeRows ?? [pad(), pad(" 原生消息"), pad()] });
  const byRole = (kind, role) => {
    const exact = rolePainters.get(`${kind}|${role}`);
    if (exact) return exact;
    for (let i = role.lastIndexOf("."); i > 0; i = role.lastIndexOf(".", i - 1)) {
      const pref = rolePainters.get(`${kind}|${role.slice(0, i)}.*`);
      if (pref) return pref;
    }
    return undefined;
  };
  const api = {
    defineRolePainter: (kind, role, paint, opts = {}) => {
      const key = `${kind}|${role}${opts.prefix ? ".*" : ""}`;
      rolePainters.set(key, paint);
      roleRegistrations.set(key, (roleRegistrations.get(key) ?? 0) + 1);
    },
    painterFor: (node) => byRole(node.kind, node.props().role),
    rolePainterRegistrations: () => roleRegistrations,
  };
  for (const role of ["omp.user", "omp.hook", "omp.custom"]) {
    api.defineRolePainter("card", role, native);
  }
  return { api, native, roleRegistrations };
}

function createFakePi() {
  const handlers = new Map();
  return {
    handlers,
    on(name, fn) {
      handlers.set(name, [...(handlers.get(name) ?? []), fn]);
    },
    async emit(name, ev, ctx) {
      for (const fn of handlers.get(name) ?? []) await fn(ev, ctx);
    },
  };
}

const drawUser = (api) =>
  api.painterFor(userSpec)(
    { props: () => ({ role: "omp.user", nativeRows: [pad(), pad(" 你好，question"), pad()] }) },
    cx,
  ).rows;

test("compact messages wrap native painters on load, survive reload shutdown + start, and stay single-wrapped", async () => {
  const reg = createPainterRegistry();
  const ctx = { mode: "tui", agent: { kind: "main" } };
  const pi1 = createFakePi();
  const dispose1 = installCompactMessages(pi1, { api: reg.api, textTools });
  await pi1.emit("before_agent_start", {}, ctx);
  expect(drawUser(reg.api)[0]).toBe("▎ 你好，question ");
  const wrappedPainter = reg.api.painterFor(userSpec);
  expect(wrappedPainter).not.toBe(reg.native);
  expect(reg.roleRegistrations.get("card|omp.user")).toBe(2);

  // /reload: session_shutdown restores native and advances the monotonic counter.
  await pi1.emit("session_shutdown", { type: "session_shutdown", reason: "reload" }, ctx);
  expect(reg.api.painterFor(userSpec)).toBe(reg.native);
  expect(reg.roleRegistrations.get("card|omp.user")).toBe(3);
  expect(drawUser(reg.api)[0]).not.toBe("▎ 你好，question ");

  // New extension instance after reload: even if session_start is skipped, factory load re-attaches.
  const pi2 = createFakePi();
  const dispose2 = installCompactMessages(pi2, { api: reg.api, textTools });
  await pi2.emit("before_agent_start", { type: "before_agent_start" }, ctx);
  expect(reg.api.painterFor(userSpec)).toBe(wrappedPainter);
  expect(drawUser(reg.api)[0]).toBe("▎ 你好，question ");
  await pi2.emit("session_start", { type: "session_start" }, ctx);
  const afterStartCount = reg.roleRegistrations.get("card|omp.user");

  // /resume emits session_switch: must not wrap again or lose the painter.
  await pi2.emit("session_switch", { type: "session_switch", reason: "resume" }, ctx);
  await pi2.emit("before_agent_start", { type: "before_agent_start" }, ctx);
  expect(reg.api.painterFor(userSpec)).toBe(wrappedPainter);
  expect(reg.roleRegistrations.get("card|omp.user")).toBe(afterStartCount);
  dispose2();
  dispose1();
  expect(reg.api.painterFor(userSpec)).toBe(reg.native);
});

test("compact messages reload without shutdown, fresh module instances, and external painter overwrites never stack wrappers", async () => {
  // Load a second, genuinely separate module instance via a cache-busting query
  // (intentional module-boundary test).
  const freshMod = await import(`../src/omp-tabs-host.ts?reload-init-test=${Date.now()}`);
  const reg = createPainterRegistry();
  const ctx = { mode: "tui", agent: { kind: "main" } };

  // Case A: repeated reloads WITHOUT session_shutdown.
  const allPi = [];
  const pi1 = createFakePi();
  allPi.push(pi1);
  installCompactMessages(pi1, { api: reg.api, textTools });
  await pi1.emit("before_agent_start", {}, ctx);
  const firstPaint = reg.api.painterFor(userSpec);
  for (let i = 0; i < 5; i++) {
    const pi = createFakePi();
    allPi.push(pi);
    const mod = i % 2 === 0 ? { installCompactMessages } : freshMod;
    mod.installCompactMessages(pi, { api: reg.api, textTools });
    await pi.emit("session_start", {}, ctx); // no session_shutdown sent!
  }
  // Same wrapper function reference everywhere: no new wrapper was created.
  expect(reg.api.painterFor(userSpec)).toBe(firstPaint);
  expect(reg.roleRegistrations.get("card|omp.user")).toBe(2);
  expect(drawUser(reg.api)[0]).toBe("▎ 你好，question ");

  // Case B: external code (OMP theme/UI reload) replaces painter with a new native painter while running.
  const native2 = (node) => ({ rows: node.props().nativeRows ?? [pad(), pad("新原生"), pad()] });
  reg.api.defineRolePainter("card", "omp.user", native2); // count becomes 3, painter is native2
  expect(reg.api.painterFor(userSpec)).toBe(native2);
  // Recover on the next lifecycle event even though count is > 1.
  const piLate = createFakePi();
  allPi.push(piLate);
  installCompactMessages(piLate, { api: reg.api, textTools });
  await piLate.emit("session_switch", { type: "session_switch", reason: "resume" }, ctx);
  const rewrapped = reg.api.painterFor(userSpec);
  expect(rewrapped).not.toBe(native2);
  expect(drawUser(reg.api)[0]).toBe("▎ 你好，question ");
  // Only after ALL live owners shut down is native2 restored (not native1, not another wrapper).
  await pi1.emit("session_shutdown", { reason: "reload" }, ctx);
  expect(reg.api.painterFor(userSpec)).toBe(rewrapped); // piLate etc. still live
  for (const pi of allPi) await pi.emit("session_shutdown", { reason: "unload" }, ctx);
  expect(reg.api.painterFor(userSpec)).toBe(native2);
  expect(drawUser(reg.api)[0]).not.toBe("▎ 你好，question ");
});

test("compact messages respect owner leases so an old shutdown cannot strip a new owner's wrapper", async () => {
  const reg = createPainterRegistry();
  const ctx = { mode: "tui", agent: { kind: "main" } };
  const pi1 = createFakePi();
  const pi2 = createFakePi();
  installCompactMessages(pi1, { api: reg.api, textTools });
  await pi1.emit("session_start", {}, ctx);

  // New factory attaches BEFORE old session_shutdown arrives (overlap case).
  installCompactMessages(pi2, { api: reg.api, textTools });
  await pi2.emit("session_start", {}, ctx);
  const activeWrap = reg.api.painterFor(userSpec);
  await pi1.emit("session_shutdown", { reason: "reload" }, ctx);
  expect(reg.api.painterFor(userSpec)).toBe(activeWrap);
  expect(drawUser(reg.api)[0]).toBe("▎ 你好，question ");

  await pi2.emit("session_shutdown", { reason: "unload" }, ctx);
  expect(reg.api.painterFor(userSpec)).toBe(reg.native);
});

test("compact messages guard ctx safely and report async module errors without throwing", async () => {
  const reg = createPainterRegistry();
  const errors = [];
  const pi = createFakePi();
  installCompactMessages(pi, {
    api: {
      painterFor() {
        throw new Error("simulated painter registry failure");
      },
    },
    textTools,
    onError: (err) => errors.push(err),
  });
  // Undefined ctx, missing agent, non-tui, non-main must never throw or reject.
  await pi.emit("session_start", {}, undefined);
  await pi.emit("session_start", {}, { mode: "tui" });
  await pi.emit("session_switch", { reason: "resume" }, {});
  await pi.emit("session_switch", { reason: "resume" }, { mode: "tui", agent: { kind: "subagent" } });
  await pi.emit("session_switch", { reason: "resume" }, { mode: "print", agent: { kind: "main" } });
  await pi.emit("session_shutdown", { reason: "reload" }, {});
  await pi.emit("session_shutdown", { reason: "reload" }, undefined);
  expect(errors.length).toBeGreaterThan(0);
  expect(reg.api.painterFor(userSpec)).toBe(reg.native);

  // With a working registry: undefined/missing ctx guards never throw.
  const reg2 = createPainterRegistry();
  const pi2 = createFakePi();
  installCompactMessages(pi2, { api: reg2.api, textTools });
  await pi2.emit("session_switch", { reason: "resume" }, { mode: "tui" }); // missing agent.kind
  await pi2.emit("session_switch", { reason: "resume" }, { mode: "tui", agent: { kind: "subagent" } });
  await pi2.emit("before_agent_start", {}, undefined);
  expect(drawUser(reg2.api)[0]).toBe("▎ 你好，question ");
});

test("wrapPainter keeps one chain per registry across counter growth, idle disposals, and stale wrappers", async () => {
  const reg = createPainterRegistry();
  const applyA = (next, node, cx2) => {
    const block = next(node, cx2);
    return { ...block, rows: [...block.rows, "APPLY_A"] };
  };
  const off1 = await wrapPainter("card", "omp.user", applyA, { api: reg.api });
  expect(typeof off1).toBe("function");
  const paintChain = reg.api.painterFor(userSpec);
  expect(reg.roleRegistrations.get("card|omp.user")).toBe(2);
  const node = { kind: "card", props: () => ({ role: "omp.user" }) };
  expect(reg.api.painterFor(node)(node, cx).rows).toContain("APPLY_A");

  // Dispose (empties applies without unregistering paint) then re-attach after reload: counter already 2.
  off1();
  off1(); // idempotent off
  expect(reg.api.painterFor(node)(node, cx).rows).not.toContain("APPLY_A");
  let outerCalls = 0;
  const applyB = (next, n, c) => {
    outerCalls++;
    return next(n, c);
  };
  const off2 = await wrapPainter("card", "omp.user", applyB, { api: reg.api });
  expect(typeof off2).toBe("function");
  expect(reg.api.painterFor(userSpec)).toBe(paintChain); // reused the same chain painter
  reg.api.painterFor(node)(node, cx);
  expect(outerCalls).toBe(1); // ran once, not stacked twice
  expect(reg.roleRegistrations.get("card|omp.user")).toBe(2); // still installed, no redundant defineRolePainter

  // External replacement while idle: wrapPainter re-installs chain.paint without wrapping itself.
  off2();
  reg.api.defineRolePainter("card", "omp.user", reg.native); // external overwrite -> count 3
  expect(reg.api.painterFor(userSpec)).toBe(reg.native);
  const off3 = await wrapPainter("card", "omp.user", applyB, { api: reg.api });
  expect(reg.api.painterFor(userSpec)).toBe(paintChain);
  expect(reg.roleRegistrations.get("card|omp.user")).toBe(4);
  off3();
  expect(reg.api.painterFor(node)(node, cx)).toEqual(reg.native(node, cx));
});

// --- Buddy create_session activeTools timing ---

const T = {
  Object: (fields = {}) => ({ kind: "object", fields }),
  String: (o = {}) => ({ kind: "string", ...o }),
  Number: (o = {}) => ({ kind: "number", ...o }),
  Optional: (x) => ({ optional: true, ...x }),
  Union: (list) => ({ kind: "union", list }),
  Literal: (v) => ({ kind: "literal", v }),
};

function createBuddyHarness({ activeTools, throwOnce = false } = {}) {
  const handlers = new Map();
  const tools = new Map();
  const initialList = [...(activeTools ?? [...BUDDY_ACTIVE_TOOLS, "bash"])];
  const agentState = { tools: [...initialList] };
  let currentActive = [...initialList];
  let sessionName = "";
  let setCalls = 0;
  let shouldThrow = throwOnce;
  let nextApplyGate = null;
  let queue = Promise.resolve();

  const applyNow = (next) => {
    currentActive = [...next];
    agentState.tools = [...next];
  };
  const setActiveTools = (next) => {
    setCalls++;
    const run = async () => {
      if (shouldThrow) {
        shouldThrow = false;
        throw new Error("simulated tool registry contention");
      }
      // Yield two microtasks like OMP's async tool-registry mutation queue before agent.setTools.
      await Promise.resolve();
      await Promise.resolve();
      if (nextApplyGate) {
        const gate = nextApplyGate;
        nextApplyGate = null;
        await gate.promise;
      }
      applyNow(next);
    };
    queue = queue.then(run, run);
    return queue;
  };
  const pi = {
    typebox: { Type: T },
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    registerCommand: () => {},
    registerTool: (t) => tools.set(t.name, t),
    getSessionName: () => sessionName,
    setSessionName: (n) => { sessionName = String(n ?? ""); },
    getAllTools: () => [...currentActive].map((name) => ({ name })),
    getActiveTools: () => [...currentActive],
    setActiveTools,
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main", state: agentState },
    cwd: tempDir(),
    sessionManager: {
      getSessionId: () => "00000000-1111-4222-8333-444444444444",
      getSessionDir: () => tempDir(),
      getCwd: () => ctx.cwd,
      getBranch: () => [],
    },
    ui: { notify() {}, refreshTranscript() {} },
  };
  installBuddy(pi, "", { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" });

  // Mirrors ExtensionRunner.emitBeforeAgentStart: awaits each handler, merges only systemPrompt/message.
  const modelRequest = async (prompt = "hello") => {
    let sys = ["base system prompt"];
    for (const fn of handlers.get("before_agent_start") ?? []) {
      const res = await fn({ type: "before_agent_start", reason: "prompt", prompt, systemPrompt: sys }, ctx);
      if (res && res.systemPrompt !== undefined) sys = res.systemPrompt;
    }
    return { tools: ctx.agent.state.tools.map((t) => (typeof t === "string" ? t : t.name)), systemPrompt: sys };
  };
  const emitAll = async (name, ev = {}, overrideCtx) => {
    for (const fn of handlers.get(name) ?? []) await fn({ type: name, ...ev }, overrideCtx ?? ctx);
  };
  return {
    ctx, pi, handlers, emitAll, modelRequest, setActiveTools,
    activeTools: () => [...currentActive],
    forceExternalActiveTools: (list) => applyNow(list),
    gateNextApply: () => {
      nextApplyGate = Promise.withResolvers();
      return nextApplyGate;
    },
    setActiveCalls: () => setCalls,
  };
}

test("Buddy before_agent_start awaits async setActiveTools so model request includes create_session even after late activeTools overwrite", async () => {
  const initial = BUDDY_ACTIVE_TOOLS.filter((n) => n !== "create_session").concat(["bash", "edit"]);
  const h = createBuddyHarness({ activeTools: initial });

  // Simulate session_start where tool update and a later persisted activeTools restore race:
  // persisted restore lands AFTER session_start's setActiveTools was queued, overwriting create_session.
  const startDone = h.emitAll("session_start");
  await h.setActiveTools([...initial]); // queued after session_start's setActiveTools -> runs later
  await startDone;
  expect(h.activeTools()).not.toContain("create_session");

  // Also overwrite agent.state.tools directly just before before_agent_start, and gate the next setActiveTools
  // so we can prove before_agent_start blocks until setActiveTools actually finishes applying tools.
  h.forceExternalActiveTools([...initial]);
  const gate = h.gateNextApply();
  let settled = false;
  const pending = h.modelRequest("request right after restore").then((r) => {
    settled = true;
    return r;
  });
  // Flush microtasks: before_agent_start must still be waiting on setActiveTools.
  for (let i = 0; i < 6; i++) await Promise.resolve();
  expect(settled).toBe(false);
  gate.resolve();
  const req = await pending;
  expect(req.tools).toContain("create_session");
  for (const name of BUDDY_ESSENTIAL_TOOLS) expect(req.tools).toContain(name);
  expect(req.tools).not.toContain("bash");
  expect(req.tools).not.toContain("edit");
  expect(Array.isArray(req.systemPrompt)).toBe(true);
  expect(req.systemPrompt).toContain("base system prompt");
});

test("Buddy before_agent_start is steady-state no-op, survives setActiveTools failures, and guards agent kind", async () => {
  const h = createBuddyHarness({ throwOnce: true });
  // First before_agent_start hits the simulated rejection: must not throw or reject.
  await h.modelRequest("turn with transient rejection");
  // Next turn succeeds.
  const req = await h.modelRequest("turn after recovery");
  expect(req.tools).toContain("create_session");
  for (const name of BUDDY_ESSENTIAL_TOOLS) expect(req.tools).toContain(name);

  const callsAfterSettle = h.setActiveCalls();
  const req2 = await h.modelRequest("steady state");
  expect(req2.tools).toEqual(req.tools);
  expect(h.setActiveCalls()).toBe(callsAfterSettle); // no redundant setActiveTools calls in steady state

  // Subagent / undefined ctx must not run tool top-up or throw.
  await h.setActiveTools(["bash"]);
  const subCtx = { ...h.ctx, agent: { kind: "subagent", state: { tools: ["bash"] } } };
  for (const fn of h.handlers.get("before_agent_start") ?? []) {
    await fn({ type: "before_agent_start", systemPrompt: ["x"] }, undefined);
    await fn({ type: "before_agent_start", systemPrompt: ["x"] }, subCtx);
  }
  expect(subCtx.agent.state.tools).toEqual(["bash"]);
});

test("Buddy survives multiple reload cycles simulated as fresh installBuddy instances without losing create_session", async () => {
  let activeTools = BUDDY_ACTIVE_TOOLS.filter((n) => n !== "create_session").concat(["bash"]);
  const makeInstance = () => {
    const handlers = new Map();
    const tools = new Map();
    const agentState = { tools: [...activeTools] };
    const pi = {
      typebox: { Type: T },
      on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
      registerCommand: () => {},
      registerTool: (t) => tools.set(t.name, t),
      getSessionName: () => "buddy",
      setSessionName: () => {},
      getAllTools: () => activeTools.map((name) => ({ name })),
      getActiveTools: () => [...activeTools],
      setActiveTools: async (next) => {
        await Promise.resolve();
        await Promise.resolve();
        activeTools = [...next];
        agentState.tools = [...next];
      },
    };
    installBuddy(pi, "", { OMP_TABS_BUDDY: "1", OMP_TABS_LANG: "en" });
    return { handlers, agentState, ctx: { mode: "tui", agent: { kind: "main", state: agentState } } };
  };
  const fireTurn = async (inst) => {
    for (const fn of inst.handlers.get("before_agent_start") ?? []) {
      await fn({ type: "before_agent_start", reason: "prompt", systemPrompt: ["s"] }, inst.ctx);
    }
    return inst.agentState.tools.map((t) => (typeof t === "string" ? t : t.name));
  };

  const first = makeInstance();
  expect(await fireTurn(first)).toContain("create_session");

  for (let cycle = 0; cycle < 3; cycle++) {
    // /reload: old shutdown, fresh installBuddy, tool list restored without create_session after start.
    for (const fn of first.handlers.get("session_shutdown") ?? []) fn({ reason: "reload" }, first.ctx);
    const nextInst = makeInstance();
    await Promise.all((nextInst.handlers.get("session_start") ?? []).map((fn) => fn({ type: "session_start" }, nextInst.ctx)));
    // Subsequent restore clobbers activeTools without create_session:
    activeTools = activeTools.filter((n) => n !== "create_session");
    nextInst.agentState.tools = [...activeTools];
    expect(await fireTurn(nextInst)).toContain("create_session");
    expect(await fireTurn(nextInst)).toContain("create_session");
  }
});
