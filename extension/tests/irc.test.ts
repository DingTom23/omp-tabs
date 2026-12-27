import { expect, test } from "bun:test";
import {
  WIDGET_KEY,
  extractIrcFromCard,
  extractIrcFromMessage,
  extractIrcFromWrite,
  formatIrcReaderLines,
  formatIrcWidgetLines,
  installIrc,
} from "../src/omp-tabs-irc.ts";

test("extracts and formats all IRC directions and hides/re-shows cleanly", async () => {
  const events = new Map();
  const commands = new Map();
  const widgets = new Map();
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
      setWidget: (key, lines) => widgets.set(key, lines),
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
  expect(widgets.get(WIDGET_KEY)?.join("\n")).toContain("Worker 1 → 主会话");
  expect(widgets.get(WIDGET_KEY)?.join("\n")).toContain("hello from history");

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
  expect(widgets.get(WIDGET_KEY)?.join("\n")).toContain("agent_a → agent_b");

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
  const widgetText = Bun.stripANSI(widgets.get(WIDGET_KEY).join("\n"));
  expect(widgetText).toContain("IRC 消息 6 · /irc 查看全部");
  expect(widgetText).toContain("主会话 → Reviewer 0");
  expect(widgetText).toContain("please check auth.go");

  // /irc hide clears the widget without losing log entries.
  await commands.get("irc").handler("hide", ctx);
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
  expect(irc.getEntries()).toHaveLength(6);

  // /irc opens the full reader showing all 6 entries.
  await commands.get("irc").handler("", ctx);
  const readerText = customView.render(100).join("\n");
  expect(readerText).toContain("hello from history");
  expect(readerText).toContain("relay payload");
  expect(readerText).toContain("please check auth.go");

  // A new message re-shows the widget.
  fire("tool_execution_end", {
    toolCallId: "w2",
    toolName: "write",
    args: { path: "agent://12345", content: "ping peer" },
    result: { isError: true },
    isError: true,
  });
  expect(widgets.get(WIDGET_KEY)?.join("\n")).toContain("ping peer");
  expect(widgets.get(WIDGET_KEY)?.join("\n")).toContain("失败");

  // Pure helpers sanity checks.
  expect(extractIrcFromWrite({ path: "agent://a/model", content: "x" }, {}, false, true)).toBeNull();
  expect(extractIrcFromMessage({ role: "custom", customType: "other", content: "x" }, true)).toBeNull();
  expect(extractIrcFromCard({ kind: "incoming", from: "a", body: "" }, true)).toBeNull();
  expect(formatIrcWidgetLines([], true)).toEqual([]);
  expect(formatIrcReaderLines([], true)[0][0]).toContain("No IRC messages");

  fire("session_shutdown");
  expect(paintHook).toBeUndefined();
  expect(widgets.get(WIDGET_KEY)).toBeUndefined();
});
