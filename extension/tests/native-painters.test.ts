import { expect, test, vi } from "bun:test";
import { installFolds, ircPaintedCard, sectionPaintedCard } from "../src/omp-tabs-folds.ts";
import { installIrc } from "../src/omp-tabs-irc.ts";
import { wrapPainter } from "../src/omp-tabs-look.ts";

function collect(card) {
  const lines = [];
  card.detail((text) => lines.push(String(text)));
  return lines.join("\n");
}

test("painted native card builders keep IRC and section summaries, details and identity", () => {
  const ts = Date.parse("2026-12-27T10:05:00Z");
  const incoming = ircPaintedCard(
    { kind: "incoming", from: "agent_a", to: "main", body: "hello from peer\nsecond line", timestamp: ts },
    true,
  );
  expect(incoming.card.name).toBe("IRC");
  expect(incoming.card.summary).toBe("agent_a → main · hello from peer");
  const incomingText = collect(incoming.card);
  expect(incomingText).toContain("◇ agent_a → main");
  expect(incomingText).toContain("incoming");
  expect(incomingText).toContain("hello from peer\nsecond line");

  const relay = ircPaintedCard({ kind: "relay", from: "agent_a", to: "agent_b", body: "relay payload", replyTo: true, timestamp: ts }, true);
  expect(relay.card.summary).toBe("agent_a → agent_b · reply · relay payload");
  const auto = ircPaintedCard({ kind: "autoreply", from: "agent_a", to: "main", body: "auto ack", timestamp: ts }, true);
  expect(auto.card.summary).toBe("agent_a → main · auto · auto ack");
  expect(auto.card.ink).not.toBe(relay.card.ink);
  const pool = ircPaintedCard(
    { kind: "workpool", from: "pool:review", pool: "review", to: "agent_b", body: "take task 2", mode: "broadcast", timestamp: ts },
    true,
  );
  expect(pool.card.summary).toBe("pool:review → agent_b · broadcast · take task 2");
  expect(ircPaintedCard({ kind: "incoming", from: "a", body: "   " }, true)).toBeUndefined();
  // The same message keeps its ref across repaints; a changed body is a new card.
  const again = ircPaintedCard({ kind: "relay", from: "agent_a", to: "agent_b", body: "relay payload", replyTo: true, timestamp: ts }, true);
  expect(again.key).toBe(relay.key);
  expect(ircPaintedCard({ kind: "relay", from: "agent_a", to: "agent_b", body: "other", replyTo: true, timestamp: ts }, true).key).not.toBe(relay.key);

  const comp = sectionPaintedCard("omp.compaction", { label: "Compacted from 12,345 tokens", detail: "**Summary** earlier work" }, true);
  expect(comp.card.name).toBe("Compaction");
  expect(comp.card.summary).toBe("Compacted from 12,345 tokens");
  expect(collect(comp.card)).toContain("Summary earlier work");
  expect(collect(comp.card)).not.toContain("**");
  const warned = sectionPaintedCard("omp.compaction", { label: "Compacted", warning: true, detail: "text" }, true);
  expect(collect(warned.card)).toContain("warning");
  const branch = sectionPaintedCard("omp.branch", { label: "branch", detail: "**Branch summary** fixed the parser" }, true);
  expect(branch.card.name).toBe("Branch summary");
  expect(branch.card.summary).toBe("fixed the parser");
  const handoff = sectionPaintedCard("omp.handoff", { label: "Handoff", detail: "**Handoff context**\nContinue the migration" }, true);
  expect(handoff.card.name).toBe("Handoff");
  expect(handoff.card.summary).toBe("Continue the migration");
  expect(collect(handoff.card)).toContain("Handoff context");
  expect(collect(handoff.card)).toContain("Continue the migration");
  expect(sectionPaintedCard("omp.task.context", { label: "x" }, true)).toBeUndefined();
});

test("wrapPainter takes over IRC, compaction, branch and handoff cards and chains with omp-tabs-irc", async () => {
  // A minimal stand-in for @oh-my-pi/pi-tui/term/paint (not installed in the
  // test tree) with the same role lookup and prefix rules, so the real
  // wrapPainter chain composition is exercised.
  const painters = new Map();
  const counts = new Map();
  const fakePaint = {
    rolePainterRegistrations: () => counts,
    defineRolePainter: (kind, role, paint, opts = {}) => {
      const key = `${kind}|${role}${opts.prefix ? ".*" : ""}`;
      painters.set(key, paint);
      counts.set(key, (counts.get(key) ?? 0) + 1);
    },
    painterFor: (node) => {
      const role = node.props().role;
      const direct = painters.get(`${node.kind}|${role}`);
      if (direct) return direct;
      for (let i = role.lastIndexOf("."); i > 0; i = role.lastIndexOf(".", i - 1)) {
        const prefixed = painters.get(`${node.kind}|${role.slice(0, i)}.*`);
        if (prefixed) return prefixed;
      }
      return undefined;
    },
  };
  const wrap = (kind, role, apply, opts = {}) => wrapPainter(kind, role, apply, { ...opts, api: fakePaint });
  let nativeCalls = 0;
  fakePaint.defineRolePainter("card", "omp.irc", (_node, _cx) => {
    nativeCalls++;
    return { rows: ["NATIVE IRC CARD"] };
  }, { prefix: true });
  for (const role of ["omp.compaction", "omp.branch", "omp.handoff"]) {
    fakePaint.defineRolePainter("section", role, (node, _cx) => {
      nativeCalls++;
      return { rows: ["NATIVE " + node.props().role] };
    });
  }
  fakePaint.defineRolePainter("col", "omp.toast.status", (node) => ({
    rows: ["", "NATIVE TOAST " + node.props().term.message],
  }));

  const theme = {
    dark: true,
    depth: "truecolor",
    hex: () => "",
    fg: (_token, text) => `\x1b[36m${text}\x1b[39m`,
    style: (_tokens, text) => `\x1b[35m${text}\x1b[39m`,
  };
  const nowCalls = [];
  let now = 1_700_000_000_000;
  const cx = {
    width: 80,
    height: undefined,
    theme,
    reduceMotion: true,
    now: (fast) => {
      nowCalls.push(!!fast);
      return now;
    },
    focused: () => false,
    hovered: () => undefined,
    hyperlinks: false,
    textSizing: false,
    images: {},
  };

  const handlers = new Map();
  const commands = new Map();
  const notified = [];
  const copied = [];
  let draw;
  let inputHandler;
  let expanded = false;
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    registerCommand: (name, cmd) => commands.set(name, cmd),
    registerTranscriptPresenter: (fn) => {
      draw = fn;
    },
    getAllTools: () => [],
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: {
      setWidget() {},
      refreshTranscript() {},
      getToolsExpanded: () => expanded,
      onTerminalInput: (fn) => {
        inputHandler = fn;
        return () => {
          inputHandler = undefined;
        };
      },
    },
  };
  const toggle = installFolds(pi, "en", async (text) => {
    copied.push(String(text));
  }, async () => ({ labels: true, dispose() {} }), wrap);
  const irc = installIrc(pi, {
    lang: "en",
    onMessage: (entry) => notified.push(entry),
    wrap,
  });
  const fire = async (name, ev = {}) => {
    for (const fn of handlers.get(name) ?? []) await fn({ type: name, ...ev }, ctx);
  };
  await fire("session_start");

  // Resolve the composed painter on every paint: wrapPainter may replace the
  // registered role painter while session_start handlers attach.
  const painted = (node) => {
    const res = fakePaint.painterFor(node)(node, cx);
    return (res?.rows ?? []).map((row) => Bun.stripANSI(row).trimEnd());
  };
  const ircNode = (message) => ({
    kind: "card",
    props: () => ({ role: "omp.irc." + message.kind, term: { message, expanded: false }, head: [] }),
  });
  const ts = Date.parse("2026-12-27T10:05:00Z");
  const incoming = { kind: "incoming", from: "agent_a", to: "main", body: "hello from peer\nsecond line", timestamp: ts };
  const node = ircNode(incoming);
  const folded = async (target) => {
    const end = Date.now() + 1000;
    let out = painted(target);
    while (!out.some((row) => /#N\d+ [▸▾]$/.test(row)) && Date.now() < end) {
      await Bun.sleep(10);
      out = painted(target);
    }
    return out;
  };

  // Native IRC cards become folded #N cards; omp-tabs-irc still collects them.
  let out = await folded(node);
  expect(out[0]).toContain("● IRC");
  expect(out[0]).toContain("agent_a → main · hello from peer");
  expect(out[0]).toMatch(/#N1 ▸$/);
  expect(irc.getEntries()).toHaveLength(1);
  expect(notified).toHaveLength(1);
  expect(notified[0]).toMatchObject({ kind: "incoming", body: "hello from peer\nsecond line" });
  expect(nativeCalls).toBeGreaterThan(0);
  // Static cards don't read OMP's clock; without a reactive module toggles
  // fall back to asking for a fast tick.
  expect(nowCalls).toEqual([]);

  // Clicking / local Ctrl+O sends N1 through the existing fold channel.
  toggle("N1");
  await Bun.sleep(30);
  expect(nowCalls).toContain(true);
  out = painted(node);
  expect(out[0]).toMatch(/#N1 ▾$/);
  expect(out.some((row) => row.startsWith("▏ ") && row.includes("hello from peer"))).toBe(true);
  expect(out.some((row) => row.startsWith("▏ ") && row.includes("incoming"))).toBe(true);
  expect(out.at(-1)).toMatch(/^╰ .*#N1$/);

  // Detail paging controls and copy reuse paintDetails/copyDetail.
  await toggle("N1:copy");
  expect(copied[0]).toContain("hello from peer");
  expect(copied[0]).toContain("second line");
  out = painted(node);
  expect(out.at(-1)).toContain("Copied");

  toggle("N1");
  out = painted(node);
  expect(out).toHaveLength(1);
  expect(out[0]).toMatch(/#N1 ▸$/);

  // Relay, autoreply and workpool flow through the same painter.
  const relay = ircNode({ kind: "relay", from: "agent_a", to: "agent_b", body: "relay payload", replyTo: true, timestamp: ts + 1 });
  const auto = ircNode({ kind: "autoreply", from: "agent_a", to: "main", body: "auto ack", timestamp: ts + 2 });
  const pool = ircNode({ kind: "workpool", from: "pool:review", pool: "review", to: "agent_b", body: "take task 2", mode: "broadcast", timestamp: ts + 3 });
  expect(painted(relay)[0]).toContain("agent_a → agent_b · reply · relay payload");
  expect(painted(relay)[0]).toMatch(/#N2 ▸$/);
  expect(painted(auto)[0]).toContain("agent_a → main · auto · auto ack");
  expect(painted(pool)[0]).toContain("pool:review → agent_b · broadcast · take task 2");
  expect(irc.getEntries()).toHaveLength(4);
  expect(notified.map((entry) => entry.kind)).toEqual(["incoming", "relay", "workpool"]);

  // Compaction, branch and handoff sections become folded cards too.
  const compNode = {
    kind: "section",
    props: () => ({
      role: "omp.compaction",
      collapsible: true,
      collapsed: () => true,
      term: () => ({ label: "Compacted from 12,345 tokens", warning: false, detail: "**Summary** earlier work", marks: [] }),
    }),
  };
  out = painted(compNode);
  expect(out[0]).toContain("Compaction");
  expect(out[0]).toContain("Compacted from 12,345 tokens");
  const compRef = out[0].match(/#(N\d+) ▸$/)[1];
  toggle(compRef);
  out = painted(compNode);
  expect(out[0]).toMatch(new RegExp(`#${compRef} ▾$`));
  expect(out.join("\n")).toContain("Summary earlier work");
  expect(out.at(-1)).toMatch(new RegExp(`^╰ .*#${compRef}$`));

  // OMP follows the compaction card with a terminal status toast. When it
  // only repeats the card label (even if painted before the section), the
  // toast painter yields no rows; unrelated status messages stay visible.
  const statusNode = (message) => ({
    kind: "col",
    props: () => ({ role: "omp.toast.status", term: { message, color: "dim", delivery: "terminal" } }),
  });
  expect(painted(statusNode("🪶 Soft compacted"))).toEqual([]);
  expect(painted(statusNode("Compacted"))).toEqual([]);
  expect(painted(statusNode("Copied to clipboard"))).toEqual(["", "NATIVE TOAST Copied to clipboard"]);
  expect(painted(statusNode("🪶 Shaken"))).toEqual(["", "NATIVE TOAST 🪶 Shaken"]);
  // The card still exposes the compaction details when opened.
  const softNode = {
    kind: "section",
    props: () => ({
      role: "omp.compaction",
      collapsible: true,
      collapsed: () => true,
      term: () => ({
        label: "🪶 Soft compacted · 612K→104K",
        warning: false,
        detail: "**Soft compacted from 612,000 to 104,000 tokens**\n\nEarlier work summary",
        marks: [],
      }),
    }),
  };
  out = painted(softNode);
  expect(out[0]).toContain("Compaction");
  expect(out[0]).toContain("🪶 Soft compacted");
  const softRef = out[0].match(/#(N\d+) ▸$/)[1];
  toggle(softRef);
  expect(painted(softNode).join("\n")).toContain("Soft compacted from 612,000 to 104,000 tokens");
  expect(painted(statusNode("🪶 Soft compacted"))).toEqual([]);

  const branchNode = {
    kind: "section",
    props: () => ({
      role: "omp.branch",
      collapsible: true,
      collapsed: () => true,
      term: { glyph: "icon.branch", label: "branch", detail: "**Branch summary** fixed the parser", marks: [] },
    }),
  };
  out = painted(branchNode);
  expect(out[0]).toContain("Branch summary");
  expect(out[0]).toContain("fixed the parser");
  const branchRef = out[0].match(/#(N\d+) ▸$/)[1];
  toggle(branchRef);
  expect(painted(branchNode).join("\n")).toContain("Branch summary fixed the parser");

  const handoffNode = {
    kind: "section",
    props: () => ({
      role: "omp.handoff",
      collapsible: true,
      collapsed: () => true,
      term: () => ({ label: "Handoff", detail: "**Handoff context**\nContinue the migration", marks: [] }),
    }),
  };
  out = painted(handoffNode);
  expect(out[0]).toContain("Handoff");
  expect(out[0]).toContain("Continue the migration");
  const handoffRef = out[0].match(/#(N\d+) ▸$/)[1];
  toggle(handoffRef);
  out = painted(handoffNode);
  expect(out[0]).toMatch(new RegExp(`#${handoffRef} ▾$`));
  expect(out.join("\n")).toContain("Handoff context");
  expect(out.join("\n")).toContain("Continue the migration");

  // Global Ctrl+O (OMP's tools expanded) switches every wrapped card back to
  // its native painter; collapsing restores the folded cards and their state.
  expanded = true;
  toggle.syncExpanded();
  expect(painted(node)).toEqual(["NATIVE IRC CARD"]);
  expect(painted(compNode)).toEqual(["NATIVE omp.compaction"]);
  expect(painted(handoffNode)).toEqual(["NATIVE omp.handoff"]);
  expect(irc.getEntries()).toHaveLength(4);
  expanded = false;
  toggle.syncExpanded();
  expect(painted(node)[0]).toMatch(/#N1 ▸$/);
  out = painted(compNode);
  expect(out[0]).toMatch(new RegExp(`#${compRef} ▾$`));
  expect(out.join("\n")).toContain("Summary earlier work");

  // Paste / typing must not break the composed chain.
  inputHandler("plain text");
  await fire("session_shutdown");
  expect(inputHandler).toBeUndefined();
  expect(painted(node)).toEqual(["NATIVE IRC CARD"]);
  expect(irc.getEntries()).toHaveLength(0);
});

test("folded read result images leave assistant blocks and return with native Ctrl+O", async () => {
  const painters = new Map();
  const fakePaint = {
    rolePainterRegistrations: () => new Map(),
    defineRolePainter: (kind, role, paint) => painters.set(`${kind}|${role}`, paint),
    painterFor: (node) => {
      const role = node.props?.()?.role;
      return role ? painters.get(`${node.kind}|${role}`) : undefined;
    },
  };
  const wrap = (kind, role, apply, opts = {}) => wrapPainter(kind, role, apply, { ...opts, api: fakePaint });
  fakePaint.defineRolePainter("col", "omp.assistant", (node) => {
    const rows = [];
    for (const child of node.children()) {
      if (child.kind === "image") rows.push("[Image: " + (child.props().mime ?? "image") + "]");
      else if (child.key?.() === "text") rows.push(child.props().text);
    }
    return { rows };
  });
  const signals = [];
  const reactive = {
    signal(initial) {
      const state = { reads: 0, bumps: 0, value: initial };
      const read = () => {
        state.reads++;
        return state.value;
      };
      read.peek = () => state.value;
      read.set = (next) => {
        state.value = next;
        state.bumps++;
      };
      signals.push(state);
      return read;
    },
  };
  const handlers = new Map();
  let expanded = false;
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    registerCommand: () => {},
    registerTranscriptPresenter: () => {},
    getAllTools: () => [],
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: {
      setWidget() {},
      refreshTranscript() {},
      getToolsExpanded: () => expanded,
      onTerminalInput: () => () => {},
    },
  };
  const toggle = installFolds(pi, "en", async () => {}, async () => ({ labels: true, dispose() {} }), wrap, { reactive });
  const fire = async (name, ev = {}) => {
    for (const fn of handlers.get(name) ?? []) await fn({ type: name, ...ev }, ctx);
  };
  const nativeAssistant = fakePaint.painterFor({ kind: "col", props: () => ({ role: "omp.assistant" }) });
  await fire("session_start");
  for (let i = 0; i < 100 && fakePaint.painterFor({ kind: "col", props: () => ({ role: "omp.assistant" }) }) === nativeAssistant; i++)
    await Promise.resolve();
  await fire("tool_execution_start", { toolCallId: "read_1", toolName: "read", args: { path: "a.png" } });
  const image = (key) => ({ kind: "image", key: () => key, props: () => ({ mime: "image/png" }) });
  const text = (key, value) => ({ kind: "text", key: () => key, props: () => ({ text: value }) });
  const assistant = (children) => ({
    kind: "col",
    key: () => undefined,
    props: () => ({ role: "omp.assistant" }),
    children: () => children,
  });
  const node = assistant([text("t0", "final reply"), image("i0"), image("rread_1:0"), image("rread_2:1"), image("runknown:0")]);
  const painted = () => fakePaint.painterFor(node)(node, { width: 80 }).rows;

  // The folded read's picture is gone; inline and unknown media stay.
  expect(painted()).toEqual(["[Image: image/png]", "[Image: image/png]", "[Image: image/png]"]);
  expect(painted()).not.toContain("[Image: image/png]".repeat(4));
  // A second read joins the fold and its picture disappears too.
  await fire("tool_execution_start", { toolCallId: "read_2", toolName: "read", args: { path: "b.png" } });
  expect(painted()).toHaveLength(2);
  // Native Ctrl+O shows every image again; returning to the fold hides them.
  expanded = true;
  toggle.syncExpanded();
  expect(painted()).toHaveLength(4);
  expect(signals.some((s) => s.bumps > 0)).toBe(true);
  expanded = false;
  toggle.syncExpanded();
  expect(painted()).toHaveLength(2);
  await fire("session_shutdown");
  expect(fakePaint.painterFor(node)(node, { width: 80 }).rows).toHaveLength(4);
});

test("painted cards repaint live and trigger replay when retired", async () => {
  const signals = [];
  const reactive = {
    signal(initial) {
      const state = { reads: 0, bumps: 0, value: initial };
      const read = () => {
        state.reads++;
        return state.value;
      };
      read.peek = () => state.value;
      read.set = (next) => {
        state.value = next;
        state.bumps++;
      };
      signals.push(state);
      return read;
    },
  };
  const painters = new Map();
  const fakePaint = {
    rolePainterRegistrations: () => new Map(),
    defineRolePainter: (kind, role, paint) => painters.set(`${kind}|${role}`, paint),
    painterFor: (node) => {
      const role = node.props?.()?.role;
      return role ? painters.get(`${node.kind}|${role}`) : undefined;
    },
  };
  for (const role of ["omp.compaction", "omp.branch", "omp.handoff"]) {
    fakePaint.defineRolePainter("section", role, () => ({ rows: ["NATIVE " + role] }));
  }
  const wrap = (kind, role, apply, opts = {}) => wrapPainter(kind, role, apply, { ...opts, api: fakePaint });
  const theme = {
    dark: true,
    depth: "truecolor",
    hex: () => "",
    fg: (_token, text) => `\x1b[36m${text}\x1b[39m`,
    style: (_tokens, text) => `\x1b[35m${text}\x1b[39m`,
  };
  const nowCalls = [];
  const cx = {
    width: 80,
    theme,
    reduceMotion: true,
    now: (fast) => {
      nowCalls.push(!!fast);
      return 1_700_000_000_000;
    },
    focused: () => false,
    hovered: () => undefined,
    hyperlinks: false,
    textSizing: false,
    images: {},
  };
  const handlers = new Map();
  let draw;
  const pi = {
    on: (name, fn) => handlers.set(name, [...(handlers.get(name) ?? []), fn]),
    registerCommand: () => {},
    registerTranscriptPresenter: (fn) => {
      draw = fn;
    },
    getAllTools: () => [],
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: {
      setWidget() {},
      refreshTranscript() {},
      getToolsExpanded: () => false,
      onTerminalInput: () => () => {},
    },
  };
  const toggle = installFolds(pi, "en", async () => {}, async () => ({ labels: true, dispose() {} }), wrap, { reactive });
  const nativeSection = painters.get("section|omp.compaction");
  for (const fn of handlers.get("session_start") ?? []) await fn({ type: "session_start" }, ctx);
  for (let i = 0; i < 100 && painters.get("section|omp.compaction") === nativeSection; i++) await Promise.resolve();

  const node = {
    kind: "section",
    props: () => ({
      role: "omp.compaction",
      collapsible: true,
      collapsed: () => true,
      term: () => ({ label: "Soft compacted · 595K→91K", warning: false, detail: "**Summary** earlier work", marks: [] }),
    }),
  };
  const painted = () => (fakePaint.painterFor(node)(node, cx).rows ?? []).map((row) => Bun.stripANSI(row).trimEnd());
  let out = painted();
  expect(out[0]).toMatch(/#N\d+ ▸$/);
  const [paint, replay] = signals;
  expect(paint.reads).toBe(1);
  expect(paint.bumps).toBe(0);

  const canary = { type: "event", id: "canary-1", event: { type: "ttsr_triggered", rules: [{ name: "Rule A", description: "desc" }] } };
  const firstCard = draw(canary);
  const firstJson = JSON.stringify(firstCard);
  expect(firstCard.compact.label[0].rev).toBe(0);
  expect(replay.reads).toBe(1);
  expect(replay.bumps).toBe(0);

  const ref = out[0].match(/#(N\d+) ▸$/)[1];
  vi.useFakeTimers();
  try {
    toggle(ref);
    vi.advanceTimersByTime(20);
    expect(paint.bumps).toBe(1);
    out = painted();
    expect(paint.reads).toBe(2);
    expect(out[0]).toMatch(new RegExp(`#${ref} ▾$`));
    expect(out.join("\n")).toContain("Summary earlier work");
    // A live card repaints itself; its replay check must not fire.
    vi.advanceTimersByTime(90);
    expect(replay.bumps).toBe(0);

    // A retired card never repaints after the wake: bump the presenter
    // revision so a retired canary makes OMP replay the transcript.
    toggle(ref);
    vi.advanceTimersByTime(20);
    expect(paint.bumps).toBe(2);
    vi.advanceTimersByTime(90);
    expect(replay.bumps).toBe(1);
    const refreshedCard = draw(canary);
    expect(JSON.stringify(refreshedCard)).not.toBe(firstJson);
    expect(refreshedCard.compact.label[0].rev).toBe(1);
    expect(replay.reads).toBe(2);
    out = painted();
    expect(out[0]).toMatch(new RegExp(`#${ref} ▸$`));
  } finally {
    vi.useRealTimers();
  }
  // The wake no longer depends on OMP's clock tick for static cards.
  expect(nowCalls).toEqual([]);
});
