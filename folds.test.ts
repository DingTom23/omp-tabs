import { test, expect } from "bun:test";
import { installFolds } from "./omp-tabs-folds.ts";

function setup(lang = "zh") {
  const events = new Map();
  let draw;
  const toggle = installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
    },
    lang
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: { refreshTranscript() {} },
  };
  const fire = (name, ev = {}) => events.get(name)(ev, ctx);
  fire("session_start");
  return {
    fire,
    toggle,
    call: (toolName, id) =>
      fire("tool_execution_start", { toolName, toolCallId: id, args: { command: "echo " + id } }),
    show: (toolName, id) => draw({ type: "toolCall", toolName, id }),
  };
}

test("Fold adjacent calls and preserve input requests and user-facing text", () => {
  const { fire, call, show, toggle } = setup();
  call("bash", "a");
  call("grep", "b");
  for (const name of ["ask", "task"]) {
    call(name, name);
    expect(show(name, name)).toBeUndefined();
  }
  call("read", "c");
  fire("message_end", { message: { role: "assistant", content: [{ type: "text", text: "Next stage." }] } });
  call("bash", "d");
  expect(show("read", "c").compact.label[0].t).toContain("#2.1");
  expect(show("bash", "d").compact.label[0].t).toContain("#3.1");
  expect(show("bash", "a").compact.label[0].t).toContain("2 条命令");
  expect(show("grep", "b")).toBe("hidden");
  toggle(1);
  expect(show("bash", "a").compact.rows.length).toBe(2);
  toggle(1);
  expect(show("bash", "a").compact.rows).toBeUndefined();
  fire("session_shutdown");
});
test("Failed calls show up in the heading and controls cannot escape the preview", () => {
  const { fire, call, show, toggle } = setup();
  call("bash", "z");
  call("bash", "y");
  const result = Object.freeze({ content: [Object.freeze({ type: "text", text: "bad \x1b[2Jab\ncd" })] });
  fire("tool_execution_end", { toolCallId: "z", isError: true, result });
  expect(JSON.stringify(show("bash", "z"))).toContain("1 条失败");
  toggle(1);
  expect(JSON.stringify(show("bash", "z"))).not.toContain("bad ab");
  toggle("1.1");
  const rows = show("bash", "z")
    .compact.rows.map((row) => row.map((part) => part.t).join(""))
    .join("\n");
  expect(rows).toContain("│ bad ab\n    │ cd");
  expect(rows).not.toContain("\x1b");
  expect(result.content[0].text).toContain("\x1b[2J");
  fire("session_switch");
  expect(show("bash", "z")).toBe("compact");
  fire("session_shutdown");
});
test("English display preserves click targets", () => {
  const { fire, call, show, toggle } = setup("en");
  call("bash", "a");
  call("read", "b");
  expect(show("bash", "a").compact.label[0].t).toBe("▸ 2 commands");
  toggle(1);
  expect(show("bash", "a").compact.label[0].t).toBe("▾ 2 commands");
  fire("session_shutdown");
});
test("File and shell detail rows open independently", () => {
  const { fire, call, show, toggle } = setup();
  fire("tool_execution_start", {
    toolName: "write",
    toolCallId: "w",
    args: { path: "new.txt", content: "one\ntwo\nthree" },
  });
  fire("tool_execution_end", {
    toolCallId: "w",
    result: { content: [{ type: "text", text: "written ok" }] },
  });
  call("bash", "s");
  fire("tool_execution_end", {
    toolCallId: "s",
    result: { content: [{ type: "text", text: "hello from shell\nnext line" }] },
  });
  const view = () => JSON.stringify(show("write", "w"));
  expect(view()).toContain("2 项操作");
  expect(view()).not.toContain("written ok");
  toggle(1);
  expect(view()).toContain("3 行");
  toggle("1.1");
  expect(view()).toContain("written ok");
  expect(view()).not.toContain("hello from shell");
  toggle("1.2");
  expect(view()).toContain("next line");
  expect(view()).toContain("written ok");
  toggle("1.1");
  expect(view()).not.toContain("written ok");
  expect(view()).toContain("next line");
  fire("session_shutdown");
});
test("A single command has a detail toggle, and control sequences never pass through", () => {
  const { fire, call, show, toggle } = setup("en");
  call("bash", "s");
  fire("tool_execution_end", {
    toolCallId: "s",
    result: { content: [{ type: "text", text: "\x1b]52;c;AAAA\x07displayed" }] },
  });
  toggle("1.1");
  const state = JSON.stringify(show("bash", "s"));
  expect(state).toContain("displayed");
  expect(state).not.toContain("AAAA");
  toggle("1.1");
  expect(JSON.stringify(show("bash", "s"))).not.toContain("displayed");
  fire("session_shutdown");
});
