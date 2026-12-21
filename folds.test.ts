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
    show: (toolName, id, extra = {}) => draw({ type: "toolCall", toolName, id, ...extra }),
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

const bodyText = (block) => block.compact.rows.map((r) => r.map((s) => s.t).join("")).join("\n");

test("read starts with the returned slice and keeps source line numbers across elisions", () => {
  const { fire, toggle, show } = setup();
  const args = { i: "explain ".repeat(300), path: "source.ts:51-102" };
  fire("tool_execution_start", { toolCallId: "r", toolName: "read", args });
  fire("tool_execution_end", {
    toolCallId: "r",
    result: {
      details: {
        displayContent: { text: "标题\n结尾", startLine: 51, lineNumbers: [51, 102] },
        totalLines: 200,
      },
      content: [{ type: "text", text: "model-view-only" }],
    },
  });
  fire("message_end", { message: { role: "toolResult", toolCallId: "r", content: [], details: {} } });
  toggle("1.1");
  const view = bodyText(show("read", "r"));
  expect(view.split("\n")[1]).toContain("51  标题");
  expect(view).toContain("102  结尾");
  expect(view).not.toContain("model-view-only");
  fire("session_shutdown");
});
test("edit displays the actual diff ahead of a large multiline patch and preserves the edit path", () => {
  const { fire, toggle, show } = setup();
  const args = { i: "intent", input: "@@:open sample.md\n@@:find\n" + "data\n".repeat(500) };
  fire("tool_execution_start", { toolName: "edit", toolCallId: "e", args });
  fire("tool_execution_end", {
    toolCallId: "e",
    result: {
      details: { diff: "-2|before\n+2|after", path: "absolute/sample.md" },
      content: [{ type: "text", text: "Updated" }],
    },
  });
  fire("message_end", { message: { role: "toolResult", toolCallId: "e", content: [] } });
  toggle("1.1");
  const view = show("edit", "e");
  expect(view.compact.label.at(-1).t).toBe("sample.md");
  expect(bodyText(view).split("\n")[1]).toContain("-2|before");
  expect(bodyText(view).split("\n")[2]).toContain("+2|after");
  expect(view.compact.rows[1][1].fg).not.toBe(view.compact.rows[2][1].fg);
  expect(bodyText(view)).not.toContain("@@:find");
  fire("session_shutdown");
});
test("file cards can use presenter results, plain output and old/new snapshots without a live result", () => {
  const { fire, toggle, show, call } = setup("en");
  call("edit", "e");
  toggle("1.1");
  const shared = "not modified\n".repeat(500);
  const result = { details: { oldText: shared + "old", newText: shared + "new" } };
  const edit = bodyText(show("edit", "e", { result, isPartial: false }));
  expect(edit).toContain("- old");
  expect(edit).toContain("+ new");
  expect(edit).not.toContain("not modified");
  fire("agent_end");
  call("read", "r");
  toggle("2.1");
  expect(bodyText(show("read", "r", { result: { content: "file data" } }))).toContain("file data");
  fire("session_shutdown");
});
test("a failed edit leads with the error and clearly identifies the requested patch", () => {
  const { fire, toggle, show } = setup("en");
  fire("tool_execution_start", {
    toolCallId: "e",
    toolName: "edit",
    args: { input: "@@:open notes\n@@:find\nbefore" },
  });
  fire("tool_execution_end", {
    toolCallId: "e",
    isError: true,
    result: { content: [{ type: "text", text: "Failed to match" }] },
  });
  toggle("1.1");
  const text = bodyText(show("edit", "e"));
  expect(text.split("\n")[1]).toContain("Failed to match");
  expect(text).toContain("Requested edit");
  fire("session_shutdown");
});
