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

test("Only adjacent commands fold, never approvals, edits, or user-facing text", () => {
  const { fire, call, show, toggle } = setup();
  call("bash", "a");
  call("grep", "b");
  for (const name of ["edit", "write", "ask", "task"]) {
    call(name, name);
    expect(show(name, name)).toBeUndefined();
  }
  call("read", "c");
  fire("message_end", { message: { role: "assistant", content: [{ type: "text", text: "Next stage." }] } });
  call("bash", "d");
  expect(show("read", "c")).toBe("compact");
  expect(show("bash", "d")).toBe("compact");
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
  expect(JSON.stringify(show("bash", "z"))).toContain("bad ab cd");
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
