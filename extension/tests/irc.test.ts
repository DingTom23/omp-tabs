import { expect, test } from "bun:test";
import { installFolds } from "../src/omp-tabs-folds.ts";
import {
  IRC_TYPES,
  WIDGET_KEY,
  extractIrcFromCard,
  extractIrcFromMessage,
  extractIrcFromWrite,
  formatIrcReaderLines,
  formatIrcWidgetLines,
  installIrc,
} from "../src/omp-tabs-irc.ts";

test("extracts IRC traffic for the /irc reader without mounting a bottom widget", async () => {
  const events = new Map();
  const commands = new Map();
  const widgets = new Map();
  const widgetCalls = [];
  const notified = [];
  let paintHook;
  let customView;
  let branch = [
    {
      type: "custom_message",
      customType: "irc:incoming",
      display: true,
      content: "fallback",
      details: { id: "m1", from: "worker_1", fromLabel: "Worker 1", message: "hello from history" },
      timestamp: Date.parse("2026-12-27T10:05:00Z"),
    },
  ];
  const pi = {
    on: (name, fn) => events.set(name, fn),
    registerCommand: (name, cmd) => commands.set(name, cmd),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => branch },
    ui: {
      setWidget: (key, lines) => {
        widgetCalls.push({ key, lines });
        if (lines === undefined) widgets.delete(key);
        else widgets.set(key, lines);
      },
      custom: (factory) => {
        customView = factory(
          { requestRender() {}, size: () => ({ rows: 20 }) },
          { fg: (_, s) => s },
          {},
          () => {},
        );
      },
    },
  };
  const irc = installIrc(pi, {
    lang: "zh",
    onMessage: (entry) => notified.push(entry),
    wrap: async (_kind, _role, apply) => {
      paintHook = apply;
      return () => {
        paintHook = undefined;
      };
    },
  });
  const fire = (name, ev = {}) => events.get(name)?.(ev, ctx);
  fire("session_start");
  await new Promise((r) => setTimeout(r, 10));

  expect(irc.getEntries()).toHaveLength(1);
  // No persistent aboveEditor widget is mounted on the main screen.
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  expect(widgetCalls.filter((c) => c.key === WIDGET_KEY && c.lines !== undefined)).toHaveLength(0);
  expect(notified).toEqual([]);

  // Duplicate from message_end (same id) is ignored.
  fire("message_end", {
    message: {
      role: "custom",
      customType: "irc:incoming",
      display: true,
      details: { id: "m1", from: "worker_1", fromLabel: "Worker 1", message: "hello from history" },
      timestamp: Date.parse("2026-12-27T10:05:00Z"),
    },
  });
  expect(irc.getEntries()).toHaveLength(1);

  // Live relay captured via omp.irc painter hook.
  paintHook(
    () => ({ rows: ["ok"] }),
    {
      props: () => ({
        term: {
          message: {
            kind: "relay",
            from: "agent_a",
            to: "agent_b",
            body: "relay payload",
            timestamp: Date.parse("2026-12-27T10:06:00Z"),
          },
        },
      }),
    },
    {},
  );
  await new Promise((r) => setTimeout(r, 10));
  expect(irc.getEntries()).toHaveLength(2);
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  // Live cards still feed the beacon callback for background tabs.
  expect(notified.map((entry) => entry.kind)).toEqual(["relay"]);

  // Autoreply, workpool, parentIrc, and outgoing write agent://
  fire("message_end", {
    message: {
      role: "custom",
      customType: "irc:autoreply",
      display: true,
      details: { from: "main", to: "agent_a", body: "auto ack" },
      timestamp: Date.parse("2026-12-27T10:06:10Z"),
    },
  });
  fire("message_end", {
    message: {
      role: "custom",
      customType: "irc:workpool",
      display: true,
      details: { pool: "review", to: "agent_b", body: "take task 2", mode: "broadcast" },
      timestamp: Date.parse("2026-12-27T10:06:20Z"),
    },
  });
  fire("message_end", {
    message: {
      role: "user",
      parentIrc: { from: "parent", body: "steer note" },
      timestamp: Date.parse("2026-12-27T10:06:30Z"),
    },
  });
  fire("tool_execution_start", {
    toolCallId: "w1",
    toolName: "write",
    args: { path: "agent://reviewer_0", content: "please check auth.go" },
  });
  fire("tool_execution_end", {
    toolCallId: "w1",
    toolName: "write",
    result: { details: { message: { toLabel: "Reviewer 0" } } },
  });
  expect(irc.getEntries()).toHaveLength(6);
  // Incoming traffic notifies the ✉ beacon; own outgoing frames do not.
  expect(notified.some((entry) => entry.kind === "relay")).toBe(true);
  expect(notified.some((entry) => entry.kind === "workpool")).toBe(true);
  expect(notified.some((entry) => entry.kind === "outgoing")).toBe(false);
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  expect(widgetCalls.filter((c) => c.key === WIDGET_KEY && c.lines !== undefined)).toHaveLength(0);

  // /irc hide keeps the log and never mounts a widget.
  await commands.get("irc").handler("hide", ctx);
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  expect(irc.getEntries()).toHaveLength(6);

  // /irc opens the full reader showing all 6 entries.
  await commands.get("irc").handler("", ctx);
  const readerText = Bun.stripANSI(customView.render(100).join("\n"));
  expect(readerText).toContain("hello from history");
  expect(readerText).toContain("relay payload");
  expect(readerText).toContain("主会话 → Reviewer 0");
  expect(readerText).toContain("please check auth.go");
  expect(readerText).toContain("auto ack");
  expect(readerText).toContain("steer note");

  // A new message is still collected for the reader, without any widget.
  fire("tool_execution_end", {
    toolCallId: "w2",
    toolName: "write",
    args: { path: "agent://12345", content: "ping peer" },
    result: { isError: true },
    isError: true,
  });
  expect(irc.getEntries()).toHaveLength(7);
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  expect(widgetCalls.filter((c) => c.key === WIDGET_KEY && c.lines !== undefined)).toHaveLength(0);
  await commands.get("irc").handler("", ctx);
  const latestReader = Bun.stripANSI(customView.render(100).join("\n"));
  expect(latestReader).toContain("ping peer");
  expect(latestReader).toContain("失败");

  // `formatIrcWidgetLines` stays exported for backwards compatibility.
  expect(formatIrcWidgetLines(irc.getEntries(), true).length).toBeLessThanOrEqual(5);
  expect(formatIrcWidgetLines(irc.getEntries(), true).join("\n")).toContain("ping peer");

  // Pure helpers sanity checks.
  expect(extractIrcFromWrite({ path: "agent://a/model", content: "x" }, {}, false, true)).toBeNull();
  expect(extractIrcFromMessage({ role: "custom", customType: "other", content: "x" }, true)).toBeNull();
  expect(extractIrcFromCard({ kind: "incoming", from: "a", body: "" }, true)).toBeNull();
  expect(formatIrcWidgetLines([], true)).toEqual([]);
  expect(formatIrcReaderLines([], true)[0][0]).toContain("No IRC messages");

  fire("session_shutdown");
  expect(paintHook).toBeUndefined();
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  expect(widgetCalls.filter((c) => c.key === WIDGET_KEY && c.lines !== undefined)).toHaveLength(0);
});

test("IRC beacon callback fires once per incoming message and /irc clear empties the log", async () => {
  const events = new Map();
  const commands = new Map();
  const widgets = new Map();
  const notified = [];
  let customView;
  const pi = {
    on: (name, fn) => events.set(name, fn),
    registerCommand: (name, cmd) => commands.set(name, cmd),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: {
      setWidget: (key, lines) => {
        if (lines === undefined) widgets.delete(key);
        else widgets.set(key, lines);
      },
      custom: (factory) => {
        customView = factory({ requestRender() {}, size: () => ({ rows: 20 }) }, { fg: (_, s) => s }, {}, () => {});
      },
    },
  };
  const irc = installIrc(pi, { lang: "en", onMessage: (entry) => notified.push(entry), wrap: async () => () => {} });
  const fire = (name, ev = {}) => events.get(name)?.(ev, ctx);
  fire("session_start");
  await new Promise((r) => setTimeout(r, 10));
  const incoming = {
    role: "custom",
    customType: "irc:incoming",
    display: true,
    details: { id: "beacon-1", from: "4242", message: "background ping" },
    timestamp: 20_000,
  };
  fire("message_end", { message: incoming });
  fire("message_end", { message: incoming });
  expect(notified).toHaveLength(1);
  expect(notified[0]).toMatchObject({ kind: "incoming", body: "background ping" });
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  await commands.get("irc").handler("", ctx);
  expect(Bun.stripANSI(customView.render(80).join("\n"))).toContain("background ping");
  await commands.get("irc").handler("hide", ctx);
  expect(irc.getEntries()).toHaveLength(1);
  await commands.get("irc").handler("clear", ctx);
  expect(irc.getEntries()).toHaveLength(0);
  await commands.get("irc").handler("", ctx);
  expect(Bun.stripANSI(customView.render(80).join("\n"))).toContain("No IRC messages in this session yet.");
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
});

test("numeric pids resolve to readable session and subsession names in every IRC direction", () => {
  const resolve = (id) => (String(id) === "4242" ? "Reviewer" : String(id) === "5151" ? "Tester" : undefined);
  const incoming = extractIrcFromMessage(
    {
      role: "custom",
      customType: "irc:incoming",
      details: { id: "m1", from: "4242", message: "found a bug" },
      timestamp: 1000,
    },
    true,
    resolve,
  );
  expect(incoming).toMatchObject({ from: "Reviewer", to: "main", body: "found a bug" });
  // A readable fromLabel from AgentMesh (for example another project's title)
  // wins over the raw pid.
  const remote = extractIrcFromMessage(
    {
      role: "custom",
      customType: "irc:incoming",
      details: { from: "7777", fromLabel: "Other project", message: "cross project" },
      timestamp: 1000,
    },
    true,
    resolve,
  );
  expect(remote).toMatchObject({ from: "Other project", to: "main" });
  const card = extractIrcFromCard({ kind: "incoming", from: "5151", body: "relay body" }, false, resolve);
  expect(card).toMatchObject({ from: "Tester", to: "主会话" });
  const out = extractIrcFromWrite(
    { path: "agent://4242", content: "please check auth" },
    {},
    false,
    true,
    1200,
    resolve,
  );
  expect(out).toMatchObject({ kind: "outgoing", from: "main", to: "Reviewer", body: "please check auth" });
  const toSelf = extractIrcFromMessage(
    { role: "user", parentIrc: { from: String(process.pid), body: "steer" }, timestamp: 1000 },
    true,
    resolve,
  );
  expect(toSelf.from).toBe("main");
});

test("IRC collection and onMessage keep working while folds present the cards", async () => {
  const handlers = new Map();
  const commands = new Map();
  const notified = [];
  let draw;
  let customView;
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    registerCommand: (name, cmd) => commands.set(name, cmd),
    getAllTools: () => [],
    registerTranscriptPresenter: (fn) => {
      draw = fn;
    },
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: {
      setWidget: () => {},
      refreshTranscript: () => {},
      custom: (factory) => {
        customView = factory({ requestRender() {}, size: () => ({ rows: 20 }) }, { fg: (_, s) => s }, {}, () => {});
      },
    },
  };
  const toggle = installFolds(pi, "en", undefined, async () => ({ labels: false, dispose() {} }));
  const irc = installIrc(pi, {
    lang: "en",
    onMessage: (entry) => notified.push(entry),
    wrap: async () => () => {},
  });
  const fire = async (name, ev = {}) => {
    for (const fn of handlers.get(name) ?? []) await fn({ type: name, ...ev }, ctx);
  };
  await fire("session_start");

  expect([...IRC_TYPES].sort()).toEqual(["irc:autoreply", "irc:incoming", "irc:relay", "irc:workpool"]);
  const relay = {
    role: "custom",
    customType: "irc:relay",
    display: true,
    details: { from: "agent_a", to: "agent_b", body: "relay payload\nwith details" },
    timestamp: Date.now(),
  };
  await fire("message_end", { message: relay });
  // Folds take over the visible card as one compact line.
  const closed = draw({ type: "message", id: "irc-relay-1", message: relay });
  expect(closed.compact.label.map((s) => s.t).join("")).toContain("#N1");
  expect(closed.compact.label.map((s) => s.t).join("")).toContain("agent_a → agent_b · relay payload");
  expect(closed.compact.rows).toBeUndefined();
  // The IRC host still collects it, de-duplicates it and notifies the ✉ beacon.
  await fire("message_end", { message: relay });
  expect(irc.getEntries()).toHaveLength(1);
  expect(notified).toHaveLength(1);
  expect(notified[0]).toMatchObject({ kind: "relay", body: "relay payload\nwith details" });
  // Opening the folded card shows the full message; the /irc reader still has it.
  toggle("N1");
  const open = draw({ type: "message", id: "irc-relay-1", message: relay })
    .compact.rows.map((row) => row.map((s) => s.t).join(""))
    .join("\n");
  expect(open).toContain("with details");
  await commands.get("irc").handler("", ctx);
  expect(Bun.stripANSI(customView.render(80).join("\n"))).toContain("relay payload");
  await fire("session_shutdown");
});

test("main IRC card and /irc reader unify child, sibling and cross-project traffic without duplicates", async () => {
  const events = new Map();
  const commands = new Map();
  const widgets = new Map();
  let customView;
  let branch = [];
  const pi = {
    on: (name, fn) => events.set(name, fn),
    registerCommand: (name, cmd) => commands.set(name, cmd),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => branch },
    ui: {
      setWidget: (key, lines) => widgets.set(key, lines),
      custom: (factory) => {
        customView = factory({ requestRender() {}, size: () => ({ rows: 30 }) }, { fg: (_, s) => s }, {}, () => {});
      },
    },
  };
  const irc = installIrc(pi, {
    lang: "en",
    resolveName: (id) => (String(id) === "4242" ? "Reviewer" : String(id) === "5151" ? "Tester" : undefined),
    wrap: async () => () => {},
  });
  const fire = (name, ev = {}) => events.get(name)?.(ev, ctx);
  fire("session_start");
  await new Promise((r) => setTimeout(r, 10));

  // Parent receives a native IRC completion report from its child pid.
  fire("message_end", {
    message: {
      role: "custom",
      customType: "irc:incoming",
      display: true,
      details: { id: "r1", from: "4242", message: "Reviewer finished the audit" },
      timestamp: 10_000,
    },
  });
  // The same delivery observed from the child's outgoing frame must collapse.
  expect(
    irc.record({ kind: "outgoing", from: "Reviewer", to: "main", body: "Reviewer finished the audit", ts: 10_500 }),
  ).toBe(false);
  // Sibling -> sibling traffic captured from the child RPC stream.
  expect(irc.record({ kind: "incoming", from: "Tester", to: "Reviewer", body: "second opinion", ts: 11_000 })).toBe(true);
  // Parent -> child write resolves the target pid to Reviewer.
  fire("tool_execution_start", {
    toolCallId: "w1",
    toolName: "write",
    args: { path: "agent://4242", content: "check the patch" },
  });
  fire("tool_execution_end", { toolCallId: "w1", toolName: "write", result: {} });
  // Cross-project IRC shows the remote title supplied by AgentMesh.
  fire("message_end", {
    message: {
      role: "custom",
      customType: "irc:incoming",
      display: true,
      details: { id: "r2", from: "7777", fromLabel: "Other project", message: "ping from elsewhere" },
      timestamp: 12_000,
    },
  });
  expect(irc.getEntries()).toHaveLength(4);
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();

  await commands.get("irc").handler("", ctx);
  const readerText = customView.render(120).join("\n");
  for (const want of [
    "Reviewer → main",
    "Reviewer finished the audit",
    "Tester → Reviewer",
    "second opinion",
    "main → Reviewer",
    "check the patch",
    "Other project → main",
    "ping from elsewhere",
  ]) {
    expect(readerText).toContain(want);
  }
});

test("restored IRC cards repainted by OMP do not notify the beacon again", async () => {
  const events = new Map();
  const notified = [];
  let paintHook;
  const iso = "2026-12-30T07:11:44.639Z";
  const ts = Date.parse(iso);
  const branch = [
    {
      type: "custom_message",
      customType: "irc:incoming",
      display: true,
      content: "",
      details: { id: "m1", from: "36380", fromLabel: "Worker", message: "old history" },
      timestamp: iso,
    },
  ];
  const pi = {
    on: (name, fn) => events.set(name, fn),
    registerCommand() {},
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => branch },
    ui: { setWidget() {} },
  };
  // History formats by pid while the painted card only carries the label.
  const formatParty = (spec) => ({ compact: spec.id === "36380" ? "#2 Worker" : spec.label || spec.id, detail: "" });
  const irc = installIrc(pi, {
    lang: "en",
    formatParty,
    onMessage: (entry) => notified.push(entry),
    wrap: async (_kind, _role, apply) => {
      paintHook = apply;
      return () => {
        paintHook = undefined;
      };
    },
  });
  events.get("session_start")({}, ctx);
  await Promise.resolve();
  expect(irc.getEntries()).toHaveLength(1);
  expect(irc.getEntries()[0]).toMatchObject({ id: "m1", from: "#2 Worker", ts });

  // OMP converts the ISO entry timestamp to milliseconds before painting.
  const restored = { kind: "incoming", from: "Worker", body: "old history", timestamp: ts };
  paintHook(() => ({ rows: ["ok"] }), { props: () => ({ term: { message: restored } }) }, {});
  paintHook(() => ({ rows: ["ok"] }), { props: () => ({ term: { message: restored } }) }, {});
  expect(irc.getEntries()).toHaveLength(1);
  expect(notified).toEqual([]);

  // A genuinely new card still raises the message event once.
  const fresh = { kind: "incoming", from: "Worker", body: "fresh ping", timestamp: ts + 1000 };
  paintHook(() => ({ rows: ["ok"] }), { props: () => ({ term: { message: fresh } }) }, {});
  expect(irc.getEntries()).toHaveLength(2);
  expect(notified.map((entry) => entry.body)).toEqual(["fresh ping"]);
});
