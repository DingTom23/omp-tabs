import { expect, test, vi } from "bun:test";
import {
  INCOMING_PERSIST_PREFIX,
  incomingPersistMode,
  installFolds,
  ircPaintedCard,
} from "../src/omp-tabs-folds.ts";
import { createPartyFormatter } from "../src/omp-tabs-mesh.ts";
import { wrapPainter } from "../src/omp-tabs-look.ts";

function incomingBlock(id, details, extra = {}) {
  return {
    type: "message",
    id,
    message: {
      role: "custom",
      customType: "irc:incoming",
      display: true,
      content: "<irc>incoming</irc>",
      details,
      attribution: "agent",
      timestamp: Number(details.ts) || Date.now(),
      ...extra,
    },
  };
}

test("incoming cards persist after OMP's live expiry and ignore display-only twins", async () => {
  const handlers = new Map();
  const sent = [];
  const oldTs = Date.now() - 20_000;
  const details = { id: "m1", from: "48000", message: "first line\nsecond line", progress: true, ts: oldTs };
  const branch = [
    {
      type: "custom_message",
      customType: "irc:incoming",
      display: true,
      content: "<irc>incoming</irc>",
      details,
      timestamp: new Date(oldTs).toISOString(),
    },
  ];
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    getAllTools: () => [],
    registerTranscriptPresenter: () => {},
    sendMessage: (message, options) => sent.push({ message, options }),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    isIdle: () => true,
    sessionManager: { getBranch: () => branch, getSessionId: () => "sid" },
    ui: { refreshTranscript() {}, setWidget() {} },
  };
  installFolds(pi, "zh", async () => {}, async () => undefined, async () => () => {});
  for (const fn of handlers.get("session_start") ?? []) await fn({ type: "session_start" }, ctx);
  for (const fn of handlers.get("message_end") ?? []) await fn({ message: incomingBlock("orig", details).message }, ctx);
  expect(sent).toHaveLength(1);
  const { message: twin } = sent[0];
  expect(twin.role).toBe("custom");
  expect(twin.customType).toBe("irc:incoming");
  expect(twin.display).toBe(true);
  expect(twin.excludeFromContext).toBe(true);
  expect(twin.details.id).toBeUndefined();
  expect(twin.details.ompTabsId).toBe("m1");
  expect(twin.details.ompTabsPersistent).toBe(true);
  expect(twin.details.mode).toBe(incomingPersistMode(""));
  expect(twin.details.mode.startsWith(INCOMING_PERSIST_PREFIX)).toBe(true);

  // The twin's own message_end must not schedule another twin.
  for (const fn of handlers.get("message_end") ?? []) await fn({ message: twin }, ctx);
  expect(sent).toHaveLength(1);

  // Two identical observations of the same delivery collapse in /irc.
  const painted = ircPaintedCard(
    { kind: "incoming", from: "48000", body: details.message, timestamp: oldTs, mode: incomingPersistMode("") },
    true,
  );
  const original = ircPaintedCard({ kind: "incoming", from: "48000", body: details.message, timestamp: oldTs }, true);
  expect(painted.key).toBe(original.key);
  for (const fn of handlers.get("session_shutdown") ?? []) await fn({}, ctx);
});

test("a long-running receiver keeps incoming messages visible above the composer until idle", async () => {
  vi.useFakeTimers();
  const handlers = new Map();
  const sent = [];
  const widgets = [];
  const oldTs = Date.now() - 20_000;
  const details = { id: "m2", from: "48000", fromLabel: "Buddy", message: "slow task details", ts: oldTs };
  const branch = [
    {
      type: "custom_message",
      customType: "irc:incoming",
      display: true,
      content: "<irc>incoming</irc>",
      details,
      timestamp: new Date(oldTs).toISOString(),
    },
  ];
  let idle = false;
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    getAllTools: () => [],
    registerTranscriptPresenter: () => {},
    sendMessage: (message) => sent.push(message),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    isIdle: () => idle,
    sessionManager: { getBranch: () => branch, getSessionId: () => "sid" },
    ui: {
      refreshTranscript() {},
      setWidget: (key, lines, options) => widgets.push({ key, lines, options }),
    },
  };
  installFolds(pi, "zh", async () => {}, async () => undefined, async () => () => {});
  try {
    for (const fn of handlers.get("session_start") ?? []) await fn({ type: "session_start" }, ctx);
    for (const fn of handlers.get("message_end") ?? []) await fn({ message: incomingBlock("orig", details).message }, ctx);
    expect(sent).toHaveLength(0);
    const shown = widgets.filter((w) => w.lines);
    expect(shown.length).toBeGreaterThan(0);
    const text = Bun.stripANSI(shown.at(-1).lines.join("\n"));
    expect(text).toContain("IRC");
    expect(text).toContain("Buddy");
    expect(text).toContain("slow task details");
    expect(shown.at(-1).options).toEqual({ placement: "aboveEditor" });

    idle = true;
    vi.advanceTimersByTime(700);
    expect(sent).toHaveLength(1);
    expect(sent[0].details.ompTabsPersistent).toBe(true);
    expect(sent[0].details.mode).toBe(incomingPersistMode(""));
    const last = widgets.at(-1);
    expect(last.lines).toBeUndefined();
    for (const fn of handlers.get("session_shutdown") ?? []) await fn({}, ctx);
  } finally {
    vi.useRealTimers();
  }
});

test("the folded irc painter hides duplicate persistent twins but keeps the original card", async () => {
  const painters = new Map();
  const basePaint = () => ({ rows: ["NATIVE IRC CARD"] });
  const fakePaint = {
    rolePainterRegistrations: () => new Map(),
    defineRolePainter: (kind, role, paint, opts = {}) => {
      painters.set(`${kind}|${role}${opts.prefix ? ".*" : ""}`, paint);
    },
    painterFor: (node) => painters.get(`${node.kind}|${node.props().role}`) ?? painters.get(`${node.kind}|omp.irc.*`),
  };
  const wrap = (kind, role, apply, opts = {}) => wrapPainter(kind, role, apply, { ...opts, api: fakePaint });
  const handlers = new Map();
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [], getSessionId: () => "sid" },
    ui: { refreshTranscript() {}, setWidget() {} },
  };
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    getAllTools: () => [],
    registerTranscriptPresenter: () => {},
  };
  fakePaint.defineRolePainter("card", "omp.irc", basePaint, { prefix: true });
  installFolds(pi, "en", async () => {}, async () => ({ labels: true, dispose() {} }), wrap);
  for (const fn of handlers.get("session_start") ?? []) await fn({ type: "session_start" }, ctx);
  for (let i = 0; i < 12; i++) await Promise.resolve();
  const theme = {
    dark: true,
    depth: "truecolor",
    hex: () => "",
    fg: (_token, text) => `\x1b[36m${text}\x1b[39m`,
    style: (_tokens, text) => `\x1b[35m${text}\x1b[39m`,
  };
  const cx = { width: 80, theme, reduceMotion: true, now: () => 1_700_000_000_000 };
  const node = (message) => ({
    kind: "card",
    props: () => ({ role: "omp.irc", term: { message } }),
  });
  const paint = (message) => (fakePaint.painterFor(node(message))(node(message), cx)?.rows ?? []).map((row) => Bun.stripANSI(row).trimEnd());
  const ts = Date.parse("2026-12-30T10:00:00Z");
  const base = { kind: "incoming", from: "Buddy", to: "main", body: "hello from buddy", timestamp: ts };
  const original = paint(base);
  expect(original.some((row) => row.includes("IRC") && row.includes("Buddy") && row.includes("hello from buddy"))).toBe(true);
  expect(paint({ ...base, mode: incomingPersistMode("") })).toEqual([]);
  expect(paint({ ...base, mode: "aside" }).some((row) => row.includes("hello from buddy"))).toBe(true);
  for (const fn of handlers.get("session_shutdown") ?? []) await fn({}, ctx);
});

test("stable incoming sender formatting names Buddy and same-window sessions without relying on #N", () => {
  const roster = {
    folder: "demo",
    tabs: [
      { number: 0, id: "buddy-id", pid: 1, name: "Buddy", buddy: true },
      { number: 2, id: "worker-id", pid: 2, name: "Worker" },
      { number: 3, id: "plain-id", pid: 3, name: "", title: "" },
    ],
  };
  const peers = [
    { pid: 48000, sessionId: "buddy-id", title: "" },
    { pid: 48001, sessionId: "worker-id", title: "" },
    { pid: 48002, sessionId: "plain-id", title: "" },
    { pid: 48003, sessionId: "external-id", title: "Remote Worker" },
  ];
  const format = createPartyFormatter({ selfPid: 99999, en: false, getRoster: () => roster, getPeers: () => peers });
  expect(format({ id: "48000", label: "48000", kind: "incoming", stable: true }).compact).toBe("◇ Buddy");
  expect(format({ id: "48001", label: "48001", kind: "incoming", stable: true }).compact).toBe("Worker");
  expect(format({ id: "48002", label: "48002", kind: "incoming", stable: true }).compact).toBe("session plain-id");
  expect(format({ id: "48003", label: "48003", kind: "incoming", stable: true })).toEqual({
    compact: "Remote Worker",
    detail: "Remote Worker",
    unknown: false,
  });
  // Non-incoming cards keep their existing #N and folder:pid presentation.
  expect(format({ id: "2" }).compact).toBe("#2 Worker");
});

test("hidden and parentIrc messages never become duplicate incoming cards", async () => {
  const handlers = new Map();
  const sent = [];
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    isIdle: () => true,
    sessionManager: { getBranch: () => [], getSessionId: () => "sid" },
    ui: { refreshTranscript() {}, setWidget() {} },
  };
  installFolds(
    {
      on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
      getAllTools: () => [],
      registerTranscriptPresenter: () => {},
      sendMessage: (message) => sent.push(message),
    },
    "zh",
    async () => {},
    async () => undefined,
    async () => () => {},
  );
  for (const fn of handlers.get("session_start") ?? []) await fn({ type: "session_start" }, ctx);
  const oldTs = Date.now() - 20_000;
  for (const fn of handlers.get("message_end") ?? []) {
    await fn(
      {
        message: incomingBlock("hidden", { id: "h1", from: "Buddy", message: "hidden", ts: oldTs }, { display: false }).message,
      },
      ctx,
    );
    await fn(
      {
        message: { role: "user", content: "parent steer", parentIrc: { from: "parent", body: "parent steer" }, timestamp: oldTs },
      },
      ctx,
    );
  }
  expect(sent).toEqual([]);
  for (const fn of handlers.get("message_end") ?? []) {
    await fn(
      {
        message: {
          role: "custom",
          customType: "irc:relay",
          display: true,
          content: "relay",
          details: { from: "a", to: "b", body: "relay body", progress: false },
          attribution: "agent",
          timestamp: oldTs,
        },
      },
      ctx,
    );
  }
  expect(sent).toHaveLength(1);
  expect(sent[0].customType).toBe("irc:relay");
  expect(sent[0].display).toBe(true);
  expect(sent[0].excludeFromContext).toBe(true);
  for (const fn of handlers.get("session_shutdown") ?? []) await fn({}, ctx);
});
