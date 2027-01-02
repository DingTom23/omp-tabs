import { test, expect } from "bun:test";
import { appearance } from "../src/omp-tabs-look.ts";
import { EOL } from "node:os";
import { commandSteps, compactionStatusLabel, duplicateTodoWarning, installFolds, isAgentMessage, isNativeWrite, redundantCompactionStatus, requestNoted } from "../src/omp-tabs-folds.ts";

function setup(lang = "zh", session = {}, tools = [], copyText?, attach?) {
  const events = new Map();
  const refreshed = [];
  let draw;
  const toggle = installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      getAllTools: () => tools,
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
    },
    lang,
    copyText,
    attach
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [], ...session },
    ui: { refreshTranscript: (ids) => refreshed.push(...ids) },
  };
  const fire = (name, ev = {}) => events.get(name)(ev, ctx);
  const started = fire("session_start");
  return {
    fire,
    started,
    toggle,
    draw,
    refreshed,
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
  expect(rows).toMatch(/▏  1  bad ab\n    ▏  2  cd/);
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
test("File and shell detail rows in one batch open independently", () => {
  const { fire, call, show, toggle } = setup();
  fire("tool_execution_start", {
    toolName: "write",
    toolCallId: "w",
    args: { path: "new.txt", content: "one\ntwo\nthree" },
  });
  call("bash", "s");
  fire("tool_execution_end", {
    toolCallId: "w",
    result: { content: [{ type: "text", text: "written ok" }] },
  });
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

test("An open command shows its steps quietly above the output", () => {
  const { fire, show, toggle } = setup("en");
  const command = 'cd /work/app; uname -a; echo ===; echo "a | b" 2>/dev/null | head -5';
  fire("tool_execution_start", { toolCallId: "s", toolName: "bash", args: { command } });
  fire("tool_execution_end", { toolCallId: "s", result: { text: "Linux\n===\necho --plain | head\n====" } });
  toggle("1.1");
  const card = show("bash", "s");
  expect(bodyText(card).split("\n")).toEqual([
    expect.stringMatching(/^  ▎ \$ cd \/work\/app\s+bash · \d+ms$/),
    expect.stringMatching(/^  ▎ \$ uname -a\s*$/),
    expect.stringMatching(/^  ▎ \$ echo "a \| b" 2>\/dev\/null \| head -5\s*$/),
    "  ▏  1  Linux",
    // The line that `echo ===` drew between two steps, and only that one.
    "  ▏  2  ────────────────",
    "  ▏  3  echo --plain | head",
    "  ▏  4  ====",
    expect.stringMatching(/^  ╰  Copy\s+1–4\/4  #1\.1$/),
  ]);
  const input = card.compact.rows.slice(0, 3).map((r) => r.slice(2));
  const cmds = input.flat().filter((s) => s.s === "cmd");
  expect(cmds.map((s) => s.t)).toEqual(["uname", "echo", "head"]);
  expect(input[0].filter((s) => s.t.trim()).every((s) => s.s === "dim" || s.s === "accent")).toBe(true);
  expect(card.compact.rows.slice(0, 3).every((r) => r[1].s === "accent")).toBe(true);
  expect(card.compact.rows.slice(3).every((r) => r[1].s === "borderMuted")).toBe(true);
  fire("session_shutdown");
});

test("Commands split only where a shell ends a step", () => {
  expect(commandSteps("a; b && c || d\ne | f; ")).toEqual(["a", "b &&", "c ||", "d", "e | f"]);
  expect(commandSteps(`echo "x; y" 'p && q'; (cd z; ls); echo $(a; b) "$(c "d;" ; e)"`)).toEqual([
    `echo "x; y" 'p && q'`, "(cd z; ls)", `echo $(a; b) "$(c "d;" ; e)"`,
  ]);
  expect(commandSteps("echo a\\;b; c # it's; fine\nd")).toEqual(["echo a\\;b", "c # it's; fine", "d"]);
  expect(commandSteps("cat <<< x; b")).toEqual(["cat <<< x", "b"]);
  expect(commandSteps("sleep 1 & echo b")).toEqual(["sleep 1 & echo b"]);
  expect(commandSteps("cd 'C:\\'; dir", true)).toEqual(["cd 'C:\\'", "dir"]);
  for (const whole of ["for x in 1 2; do echo $x; done", "cat <<EOF\na; b\nEOF", "case x in a) b;; esac", "echo 'open; x", "f() { a; }; f", ") ; a"])
    expect(commandSteps(whole)).toBeUndefined();
});

test("A long command stays short until it is asked for, and copies in full", async () => {
  const copied = [];
  const { fire, show, toggle } = setup("zh", {}, [], (s) => copied.push(s));
  const command = Array.from({ length: 7 }, (_, i) => "step" + i + " --flag").join("; ");
  fire("tool_execution_start", { toolCallId: "p", toolName: "bash", args: { command, i: "Many steps" } });
  fire("tool_execution_end", { toolCallId: "p", result: { text: "out" } });
  toggle("1.1");
  const view = () => bodyText(show("bash", "p"));
  expect(view()).toContain("$ step1 --flag");
  expect(view()).not.toContain("step3");
  expect(view()).toMatch(/还有 \d 段 · 展开命令/);
  toggle("1.1:cmd");
  expect(view().replace(/\n\s*▏\s*\d+\s*/g, "")).toContain("$ " + command);
  expect(view()).toContain("收起命令");
  await toggle("1.1:copy");
  expect(copied).toEqual(["$ " + command + EOL + "out"]);
  toggle("1.1:cmd");
  expect(view()).toContain("展开命令");
  fire("session_shutdown");
});

test("A failed command opens at what went wrong, with a red rail and a dim one for the tree", async () => {
  const { fire, show, toggle } = setup("zh");
  fire("tool_execution_start", { toolCallId: "p", toolName: "powershell", args: { script: "go test" } });
  const output = Array.from({ length: 40 }, (_, i) => (i === 25 ? "Error: broken" : "row " + i));
  fire("tool_execution_end", { toolCallId: "p", isError: true, result: { text: output.join("\n") } });
  toggle("1.1");
  const rows = () => show("powershell", "p").compact.rows;
  expect(bodyText(show("powershell", "p"))).toContain("Error: broken");
  expect(bodyText(show("powershell", "p"))).not.toContain("row 1\n");
  expect(rows().every((row) => row[1].s === "error")).toBe(true);
  expect(rows().at(-1).map((s) => s.t).join("")).toMatch(/╰  ↑ 前面 \d+ 行   还有 \d+ 行 ↓   复制\s+\d+–\d+\/40  #1\.1$/);
  // The wheel moves by the number of lines the launcher asks for.
  const above = () => Number(/前面 (\d+)/.exec(bodyText(show("powershell", "p")))[1]);
  const before = above();
  toggle("1.1:up5");
  expect(above()).toBe(before - 5);
  toggle("1.1:down");
  expect(above()).toBe(before - 2);
  fire("session_shutdown");
});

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
  expect(view.split("\n")[0]).toContain("51  标题");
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
  expect(labelText(view)).toContain("sample.md");
  expect(bodyText(view).split("\n")[0]).toContain("-2|before");
  expect(bodyText(view).split("\n")[1]).toContain("+2|after");
  expect(view.compact.rows[0].at(-1).fg).not.toBe(view.compact.rows[1].at(-1).fg);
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
  expect(text.split("\n")[0]).toContain("Failed to match");
  expect(text).toContain("Requested edit");
  fire("session_shutdown");
});

const labelText = (block) => block.compact.label.map((s) => s.t).join("");

test("only suppress a second warning for an error the folded Todo already displays", () => {
  const first = 'Errors: Task "unknown" not found';
  const second = "Errors: " + "missing ".repeat(32);
  const errors = new Set([first, second]);
  const check = (message) => duplicateTodoWarning({ message }, errors);
  expect(check("Todo update failed: " + first)).toBe(true);
  expect(check("Todo update failed: " + second.slice(0, 108) + "…")).toBe(true);
  expect(check("Todo update failed: other problem")).toBe(false);
  expect(check("Todo update failed: Errors: …")).toBe(false);
  expect(check("Connection failed: " + first)).toBe(false);
  expect(check("Todo update failed. Progress may be stale until todo succeeds.")).toBe(false);
});

test("rules stay one row, merge on the same id and never join a command group across a warning", () => {
  const { call, show, draw, fire, toggle } = setup();
  call("bash", "before");
  const rule = Object.freeze({ name: "ts-no-tiny-functions", description: "Use inline expressions" });
  const event = { type: "ttsr_triggered", rules: [rule] };
  const view = (value = event) => draw({ type: "event", id: "ttsr_triggered:3", event: value });
  expect(labelText(view())).toContain("⚠ 规则  ts-no-tiny-functions");
  expect(view().compact.rows).toBeUndefined();
  toggle("N1");
  expect(bodyText(view())).toContain("Use inline expressions");
  const merged = { ...event, rules: [rule, { name: "next", content: "second rule" }] };
  expect(bodyText(view(merged))).toContain("second rule");
  expect(labelText(view(merged))).toContain("▾ #N1");
  call("bash", "after");
  expect(labelText(show("bash", "before"))).toContain("#1.1");
  expect(labelText(show("bash", "after"))).toContain("#2.1");
  toggle("N1");
  expect(view(merged).compact.rows).toBeUndefined();
  fire("session_switch");
  expect(labelText(view())).toContain("▸ #N1");
  fire("session_shutdown");
});

test("an erroneous Todo, a later success and a reminder fold independently with original details", async () => {
  const copied = [];
  const { draw, show, fire, toggle } = setup("en", {}, [], (s) => copied.push(s));
  const tasks = Array.from({ length: 16 }, (_, i) => ({ content: "row " + i, status: i ? "pending" : "in_progress" }));
  const text = 'Errors: Task "<item>A</item>" not found\n' + tasks.map((t) => t.content).join("\n");
  const details = { phases: [{ name: "build", tasks }] };
  const result = { content: [{ type: "text", text }], details };
  const failed = () => show("todo", "bad", { isError: true, result, args: { op: "done", task: "A" } });
  expect(labelText(failed())).toContain("× Todo  Task name not found · 0/16");
  expect(failed().compact.rows).toBeUndefined();
  const reminder = () => draw({
    type: "event",
    id: "todo_reminder:5",
    event: { type: "todo_reminder", todos: tasks, attempt: 1, maxAttempts: 3 },
  });
  expect(labelText(reminder())).toContain("16 open · reminder 1/3");
  const updated = { details: { phases: [{ tasks: [{ ...tasks[0], status: "completed" }] }] } };
  expect(labelText(show("todo", "ok", { result: updated }))).toContain("✓ Todo  1/1");
  toggle("N1");
  expect(bodyText(failed())).toContain("<item>A</item>");
  toggle("N1:next");
  expect(bodyText(failed())).not.toContain("<item>A</item>");
  toggle("N2");
  expect(bodyText(reminder())).toContain("[in_progress] row 0");
  await toggle("N1:copy");
  expect(copied[0]).toContain(text.replaceAll("\n", EOL));
  expect(copied[0]).not.toContain("in_progress");
  expect(bodyText(failed())).toContain("Copied");
  expect(result.content[0].text).toBe(text);
  fire("session_shutdown");
});

test("preserve active agents, prompts, interactive messages and unknown events", () => {
  const { draw, show, fire, toggle } = setup();
  const result = { content: [{ type: "text", text: "completed" }] };
  for (const name of ["task", "ask", "approve", "unknown"])
    expect(show(name, name, { result, isPartial: true })).toBeUndefined();
  for (const name of ["ask", "approve", "unknown"])
    expect(show(name, name, { result })).toBeUndefined();
  expect(draw({ type: "event", id: "wait", event: { type: "auth_required" } })).toBeUndefined();
  expect(draw({ type: "message", id: "usr", message: { role: "user", content: "hello" } })).toBeUndefined();
  for (const name of ["task", "goal", "debug", "github", "gitlab", "ast_edit", "apply_patch"]) {
    const tool = () => show(name, name, { result, args: { op: "sample" } });
    expect(tool().compact.rows).toBeUndefined();
    toggle(labelText(tool()).match(/#(N\d+)/)[1]);
    expect(bodyText(tool())).toContain("completed");
  }
  fire("session_shutdown");
});

test("same-millisecond background messages can be opened separately and media stays native", () => {
  const { draw, fire, toggle } = setup();
  const background = { role: "custom", customType: "async-result", content: "job failed", details: { jobs: [{ status: "failed", label: "check" }] } };
  const diagnostics = { role: "custom", customType: "lsp-late-diagnostic", details: { files: [{ path: "a.ts", errored: true, messages: ["bad type"] }] } };
  const skill = { role: "custom", customType: "skill-prompt", content: "instructions", details: { name: "test" } };
  const view = (message) => draw({ type: "message", id: "12345", message });
  expect(labelText(view(background))).toContain("× 后台任务");
  expect(labelText(view(diagnostics))).toContain("× 诊断");
  expect(labelText(view(skill))).toContain("技能  test");
  expect(view({ ...skill, content: [{ type: "image" }] })).toBeUndefined();
  expect(view({ ...skill, display: false })).toBeUndefined();
  toggle("N2");
  expect(bodyText(view(diagnostics))).toContain("bad type");
  expect(view(background).compact.rows).toBeUndefined();
  expect(view(skill).compact.rows).toBeUndefined();
  fire("session_shutdown");
});

test("Copy all joins logical rows across pages and does not reflow or leak another card", async () => {
  const copied = [];
  const { fire, toggle, show, call } = setup("zh", {}, [], (text) => copied.push(text));
  const lines = ["start", "一行中文".repeat(76), ...Array.from({ length: 30 }, (_, i) => "row " + i), "end"];
  call("bash", "copy");
  fire("tool_execution_end", {
    toolCallId: "copy",
    result: { content: [{ type: "text", text: "\x1b[33m" + lines.join("\n") + "\x1b[0m" }] },
  });
  call("bash", "other");
  await toggle("1.1:copy");
  expect(copied.length).toBe(0);
  toggle(1);
  toggle("1.1");
  const card = () => bodyText(show("bash", "copy"));
  expect(card()).toContain("复制");
  toggle("1.1:next");
  expect(card()).not.toContain("start");
  await toggle("1.2:copy");
  await toggle("1.1:copy");
  expect(copied).toEqual([["$ echo copy", ...lines].join(EOL)]);
  expect(card()).toContain("已复制");
  expect(card()).not.toContain("start");
  fire("session_shutdown");
});

test("truncated detail labels and clipboard failures are explicit", async () => {
  const { fire, toggle, show, call } = setup("en", {}, [], async () => {
    throw Error("busy");
  });
  call("read", "r");
  fire("tool_execution_end", {
    toolCallId: "r",
    result: { details: { displayContent: "Hello\n".repeat(30), truncation: { truncated: true } } },
  });
  toggle("1.1");
  expect(bodyText(show("read", "r"))).toContain("Copy preview");
  await toggle("1.1:copy");
  expect(bodyText(show("read", "r"))).toContain("Retry copy");
  fire("session_shutdown");
});
const creation = (path, content = "saved\n") => ({
  tool: "write",
  args: { path, content },
  inner: { resolvedPath: path },
});

test("ordinary settled writes and edits stay in the same group while changesOmitted starts a new group", () => {
  const { fire, call, show, toggle } = setup();
  const write = { type: "toolCall", id: "w", name: "write", arguments: { path: "report.md", content: "hello" } };
  const edit = { type: "toolCall", id: "e", name: "edit", arguments: { path: "report.md" } };
  call("bash", "a");
  fire("tool_execution_start", { toolName: "write", toolCallId: "w", args: write.arguments });
  fire("tool_execution_end", { toolCallId: "w", result: { content: "saved" } });
  fire("message_end", { message: { role: "assistant", content: [run(["a"]).content[0], write] } });
  call("bash", "b");
  fire("tool_execution_start", { toolName: "edit", toolCallId: "e", args: edit.arguments });
  fire("tool_execution_end", { toolCallId: "e", result: { content: "failed" }, isError: true });
  fire("message_end", { message: { role: "assistant", content: [run(["b"]).content[0], edit] } });
  call("bash", "c");
  fire("message_end", { message: run(["c"]) });
  fire("tool_execution_end", { toolCallId: "c", result: { details: { changesOmitted: true } } });
  fire("message_end", { message: { role: "toolResult", toolCallId: "c", details: { changesOmitted: true } } });
  call("bash", "d");
  toggle(1);
  expect(bodyText(show("bash", "a"))).toContain("write  report.md");
  expect(bodyText(show("bash", "a"))).toContain("echo b");
  expect(bodyText(show("bash", "a"))).toContain("edit  report.md");
  expect(bodyText(show("bash", "a"))).toContain("echo c");
  expect(bodyText(show("bash", "a"))).not.toContain("echo d");
  expect(labelText(show("bash", "d"))).toContain("#2.1");
  fire("session_shutdown");
});

test("parallel calls keep file effects beside their owner, including late and duplicate events", () => {
  const { fire, call, show, toggle } = setup();
  call("bash", "a");
  call("eval", "b");
  call("bash", "c");
  const finish = (id, changes) => {
    const result = { details: { changes } };
    fire("tool_execution_end", { toolCallId: id, result });
    fire("message_end", { message: { role: "toolResult", toolCallId: id, ...result } });
  };
  finish("b", [{ tool: "edit", args: { path: "middle.txt" }, inner: { diff: "-1|old\n+1|new" } }]);
  finish("c", []);
  finish("a", [creation("one.txt"), creation("two.txt")]);
  expect(labelText(show("bash", "a"))).toContain("6 项操作");
  toggle(1);
  const view = () => bodyText(show("bash", "a"));
  expect(
    view()
      .split("\n")
      .map((s) => s.split("✓ ")[1])
  ).toEqual([
    "bash  echo a",
    "write  one.txt  新建  +1",
    "write  two.txt  新建  +1",
    "eval  echo b",
    "edit  middle.txt",
    "bash  echo c",
  ]);
  expect(show("write", "a:change:1")).toBe("hidden");
  expect(show("edit", "b:change:0")).toBe("hidden");
  expect(show("write", "unrelated:change:0")).toBe("compact");
  toggle("1.2");
  toggle("1.5");
  expect(view()).toContain("+1|saved");
  expect(view()).toContain("-1|old");
  fire("session_switch");
  expect(show("write", "a:change:1")).toBe("compact");
  fire("session_shutdown");
});

test("the same boundary is rebuilt from history and native batch cards do not appear twice", () => {
  const changes = Array.from({ length: 10 }, (_, i) =>
    creation("item" + i + ".txt", i ? "ok" : "preview\n… (truncated)")
  );
  const branch = [
    {
      role: "assistant",
      content: [{ type: "toolCall", name: "bash", id: "before", arguments: { command: "emit" } }],
    },
    { role: "toolResult", toolCallId: "before", details: { changes } },
    {
      role: "assistant",
      content: [{ type: "toolCall", name: "bash", id: "after", arguments: { command: "later" } }],
    },
    { role: "toolResult", toolCallId: "after", details: { changesOmitted: true } },
    {
      role: "assistant",
      content: [{ type: "toolCall", name: "bash", id: "split", arguments: { command: "after-omitted" } }],
    },
  ].map((message) => ({ type: "message", message }));
  const { show, fire, toggle } = setup("en", { getBranch: () => branch });
  expect(show("changes", "before:changes")).toBe("hidden");
  expect(show("changes", "other:changes")).toBeUndefined();
  expect(labelText(show("bash", "before"))).toContain("12 actions");
  expect(labelText(show("bash", "split"))).toContain("#2.1");
  toggle("1");
  toggle("1.2");
  const body = bodyText(show("bash", "before"));
  expect(body).toContain("item0.txt  Created  preview");
  expect(body).toContain("(truncated)");
  expect(body).toContain("later");
  expect(body).not.toContain("after-omitted");
  fire("session_shutdown");
});

test("MCP names, nested fields, literal values, results and independent paging", () => {
  const name = "mcp__team_tools_get_item";
  const { fire, show, toggle, call } = setup("zh", {}, [
    { name, mcpServerName: "team_tools", mcpToolName: "get_item" },
  ]);
  const args = Object.freeze({
    query: "hello",
    flags: { enabled: false, limit: 0 },
    fields: ["a", "b"],
    none: null,
    empty: "",
  });
  fire("tool_execution_start", { toolName: name, toolCallId: "m", args });
  expect(labelText(show(name, "m"))).toContain("team_tools › get_item");
  expect(labelText(show(name, "m"))).not.toContain("hello");
  fire("tool_execution_end", {
    toolCallId: "m",
    result: {
      details: { serverName: "team-tools", mcpToolName: "get.item", structuredContent: { match: 1 } },
    },
  });
  call("bash", "s");
  expect(labelText(show(name, "m"))).toContain("MCP 1");
  toggle("1");
  toggle("1.1");
  const body = () => bodyText(show(name, "m"));
  const start = body();
  expect(start).toContain("team-tools › get.item");
  expect(start).toContain("参数 · 5");
  expect(start).toContain('query  "hello"');
  expect(start).toContain("  enabled  false");
  expect(start).toContain("  limit  0");
  toggle("1.1:next");
  const full = start + body();
  expect(full).toContain('[0]  "a"');
  expect(full).toContain("none  null");
  expect(full).toContain('empty  ""');
  expect(full).toContain("返回结果");
  expect(full).toContain('"match": 1');
  expect(full).not.toContain("╭─ Shell");
  toggle("1.1:prev");
  expect(body()).toBe(start);
  fire("session_shutdown");
});

test("MCP history keeps errors, empty inputs and safe text without replay or media bytes", () => {
  const name = "mcp__fixture__inspect";
  const branch = [
    {
      type: "message",
      message: { role: "assistant", content: [{ type: "toolCall", id: "c", name, arguments: {} }] },
    },
    {
      type: "message",
      message: {
        role: "toolResult",
        toolCallId: "c",
        details: { isError: true },
        content: [
          { type: "text", text: "Rejected\x1b[2J!" },
          { type: "image", data: "RAW_BINARY" },
        ],
      },
    },
  ];
  const { fire, show, toggle } = setup("en", { getBranch: () => branch });
  toggle("1.1");
  const card = show(name, "c"),
    text = bodyText(card);
  expect(labelText(card)).toContain("fixture › inspect");
  expect(text).toContain("(none)");
  expect(text).toContain("Error");
  expect(text).toContain("Rejected!");
  expect(card.compact.rows[0][1].s).toBe("error");
  expect(text).not.toContain("RAW_BINARY");
  expect(text).toContain("[image] · " + appearance.nativeHint);
  const hint = appearance.nativeHint;
  try {
    appearance.nativeHint = "Alt+K";
    toggle.restyle();
    expect(bodyText(show(name, "c"))).toContain("[image] · Alt+K");
  } finally {
    appearance.nativeHint = hint;
  }
  expect(text).not.toContain("\x1b");
  fire("session_shutdown");
});

test("write prefers saved diff and never turns failed or unverified requests into additions", () => {
  const { fire, show, toggle } = setup();
  for (const [i, details] of [{ diff: "-8|old\n+8|new" }, {}, { diff: "+1|not-applied" }].entries()) {
    const id = String(i + 1);
    fire("tool_execution_start", {
      toolName: "write",
      toolCallId: id,
      args: { path: "test", content: "requested" },
    });
    fire("tool_execution_end", { toolCallId: id, result: { details, content: "result" }, isError: i === 2 });
    toggle(id + ".1");
    const text = bodyText(show("write", id));
    if (!i) {
      expect(text).toContain("-8|old");
      expect(text).not.toContain("requested");
    } else {
      expect(text).toContain(i === 1 ? "无差异记录" : "写入请求");
      expect(text).toContain("requested");
      expect(text).not.toContain("+1|");
    }
    fire("agent_end");
  }
  fire("session_shutdown");
});

// A reply that waited a minute for its first token carries OMP's divider above
// its first block. Its commands must not join the run before that divider.
test("a reply with a request note starts a new group, in either event order and in history", () => {
  const reply = (ids, extra = {}) => ({
    role: "assistant",
    content: ids.map((id) => ({ type: "toolCall", id, name: "bash", arguments: { command: "echo " + id } })),
    ...extra,
  });
  const heads = (show) => ["a", "b", "c", "d", "e", "f", "g"].map((id) => {
    const r = show("bash", id);
    return r === "hidden" ? "-" : r.compact.label.slice(0, 2).map((x) => x.t).join("").replace(/\s+/g, " ").trim();
  });
  // Reply first, then its tools (the usual order).
  let s = setup();
  s.fire("message_end", { message: reply(["a", "b", "c"]) });
  s.fire("message_end", { message: reply(["d", "e", "f", "g"], { ttft: 75_000 }) });
  expect(heads(s.show)).toEqual(["▸ 3 条命令 #1", "-", "-", "▸ 4 条命令 #2", "-", "-", "-"]);
  // Tools started while the reply streamed: they move out of the earlier run.
  s = setup();
  s.fire("message_end", { message: reply(["a", "b", "c"]) });
  for (const id of ["d", "e", "f", "g"]) s.call("bash", id);
  expect(heads(s.show)[0]).toBe("▸ 7 条命令 #1");
  s.fire("message_end", { message: reply(["d", "e", "f", "g"], { providerRetries: [{}] }) });
  expect(heads(s.show)).toEqual(["▸ 3 条命令 #1", "-", "-", "▸ 4 条命令 #2", "-", "-", "-"]);
  // A quiet request keeps one run; history rebuilds the same split.
  s = setup();
  s.fire("message_end", { message: reply(["a", "b", "c"]) });
  s.fire("message_end", { message: reply(["d", "e", "f", "g"], { ttft: 59_000, longestSilenceMs: 2_000 }) });
  expect(heads(s.show)[0]).toBe("▸ 7 条命令 #1");
  const history = [reply(["a", "b", "c"]), reply(["d", "e", "f", "g"], { longestSilenceMs: 61_000 })];
  s = setup("zh", { getBranch: () => history.map((message) => ({ type: "message", message })) });
  expect(heads(s.show)).toEqual(["▸ 3 条命令 #1", "-", "-", "▸ 4 条命令 #2", "-", "-", "-"]);
  expect([requestNoted({ ttft: 60_000 }), requestNoted({ providerRetries: [] }), requestNoted(undefined)]).toEqual([true, false, false]);
});

const run = (ids, extra = {}) => ({
  role: "assistant",
  content: ids.map((id) => ({ type: "toolCall", id, name: "bash", arguments: { command: "echo " + id } })),
  ...extra,
});
const ran = (id, extra = {}) => ({
  role: "toolResult",
  toolCallId: id,
  toolName: "bash",
  content: [{ type: "text", text: "out " + id }],
  ...extra,
});
const heads = (show, ids) =>
  ids.map((id) => {
    const r = show("bash", id);
    if (typeof r !== "object") return r === "hidden" ? "-" : String(r);
    return r.compact.label.slice(0, 2).map((x) => x.t).join("").replace(/\s+/g, " ").trim();
  });
const restore = (messages) =>
  setup("en", {
    getBranch: () =>
      messages.map((m) =>
        m.role === "custom" ? { type: "custom_message", ...m } : { type: "message", message: m }
      ),
  });

test("starting a standalone card does not split the commands already placed after it", () => {
  for (const name of ["todo", "task", "ask"]) {
    const card = { type: "toolCall", id: "card", name, arguments: {} };
    const batch = run(["a", "b"]);
    batch.content.unshift(card);
    const messages = [run(["before"]), batch, run(["c"])];
    const ids = ["before", "a", "b", "c"];
    const expected = ["▸ #1.1 ·", "▸ 3 commands #2", "-", "-"];
    for (const early of [false, true]) {
      const live = setup("en");
      live.fire("message_end", { message: messages[0] });
      const start = () => {
        for (const part of batch.content) live.call(part.name, part.id);
      };
      if (early) start();
      live.fire("message_end", { message: batch });
      if (!early) start();
      live.fire("message_end", { message: messages[2] });
      expect(heads(live.show, ids)).toEqual(expected);
      live.fire("session_shutdown");
    }
    expect(heads(restore(messages).show, ids)).toEqual(expected);
  }
});

test("a silent rule reminder never splits a run; only a visible rule notice does", () => {
  const before = run(["before"]);
  const edit = { role: "assistant", content: [{ type: "toolCall", id: "edit", name: "edit", arguments: { path: "sample.ts" } }] };
  const after = run(["after"]);
  const reminder = { role: "developer", content: [{ type: "text", text: "rule reminder" }], timestamp: 21 };
  const live = setup("en");
  live.fire("message_end", { message: before });
  live.fire("message_end", { message: edit });
  live.call("edit", "edit");
  live.fire("message_end", { message: reminder });
  live.fire("message_end", { message: after });
  const history = [
    { type: "message", message: before }, { type: "message", message: edit },
    { type: "ttsr_injection", injectedRules: ["sample"] }, { type: "message", message: reminder },
    { type: "message", message: after },
  ];
  const restored = setup("en", { getBranch: () => history });
  for (const s of [live, restored]) {
    expect(labelText(s.show("bash", "before"))).toContain("3 actions  #1");
    expect(s.show("edit", "edit")).toBe("hidden");
    expect(s.show("bash", "after")).toBe("hidden");
    s.fire("session_shutdown");
  }
  // A rule notice that is actually drawn still keeps following calls in a
  // new group below it.
  const shown = setup("en");
  shown.fire("message_end", { message: before });
  shown.fire("message_end", { message: edit });
  shown.call("edit", "edit");
  const notice = shown.draw({ type: "event", id: "ttsr_triggered:1", event: { type: "ttsr_triggered", rules: [{ name: "sample" }] } });
  expect(labelText(notice)).toContain("Rule");
  shown.fire("message_end", { message: after });
  expect(labelText(shown.show("bash", "before"))).toContain("2 actions  #1");
  expect(labelText(shown.show("bash", "after"))).toContain("#2.1");
  shown.fire("session_shutdown");
});

test("a visible rule notice keeps the streaming call that triggered it in its run", async () => {
  const before = run(["a1", "a2"]);
  const edit = { type: "toolCall", id: "e3", name: "edit", arguments: { input: "@@:open sample.ts" } };
  const trigger = { role: "assistant", content: [edit] };
  const text = { role: "assistant", content: [{ type: "text", text: "Next." }] };
  const after = run(["a3"]);
  const labels = async () => ({ labels: true, dispose() {} });
  const live = setup("en", {}, [], undefined, labels);
  await live.started;
  live.fire("agent_start");
  live.fire("message_end", { message: before });
  for (const id of ["a1", "a2"]) {
    live.call("bash", id);
    live.fire("tool_execution_end", { toolCallId: id, result: { content: [{ type: "text", text: "ok" }] } });
  }
  // OMP draws the streaming toolCall block before the rule notice for its args
  // and confirms the call through message_end only after that notice.
  live.show("edit", "e3", { args: edit.arguments });
  const notice = live.draw({
    type: "event",
    id: "ttsr_triggered:1",
    event: { type: "ttsr_triggered", rules: [{ name: "sample" }] },
  });
  expect(labelText(notice)).toContain("Rule");
  live.fire("message_end", { message: trigger });
  live.fire("tool_execution_start", { toolCallId: "e3", toolName: "edit", args: edit.arguments });
  live.fire("tool_execution_end", { toolCallId: "e3", result: { content: [{ type: "text", text: "ok" }] } });
  live.fire("message_end", { message: text });
  live.fire("message_end", { message: after });
  live.call("bash", "a3");
  expect(labelText(live.show("bash", "a1"))).toContain("3 actions  #1");
  expect(live.show("edit", "e3")).toBe("hidden");
  expect(labelText(live.show("bash", "a3"))).toContain("#2.1");
  live.fire("session_shutdown");

  const restored = setup(
    "en",
    {
      getBranch: () => [
        { type: "message", message: before },
        { type: "message", message: trigger },
        { type: "ttsr_injection", injectedRules: ["sample"] },
        { type: "message", message: text },
        { type: "message", message: after },
      ],
    },
    [],
    undefined,
    labels,
  );
  await restored.started;
  expect(labelText(restored.show("bash", "a1"))).toContain("3 actions  #1");
  expect(restored.show("edit", "e3")).toBe("hidden");
  expect(labelText(restored.show("bash", "a3"))).toContain("#2.1");
  restored.fire("session_shutdown");
});

// OMP draws nothing for a hidden custom message (a mid-run todo nudge, an
// injected rule), so the commands around it stay one run, live and restored.
test("a hidden custom message never splits a run, live or restored, while a visible one does", () => {
  for (const display of [false, true]) {
    const note = { role: "custom", customType: "todo-mid-run-nudge", content: "check todos", display, timestamp: 5 };
    const messages = [run(["a", "b"]), ran("a"), ran("b"), note, run(["c"])];
    const live = setup("en");
    for (const message of messages) live.fire("message_end", { message });
    const restored = restore(messages);
    const expected = display ? ["▸ 2 commands #1", "-", "▸ #2.1 ·"] : ["▸ 3 commands #1", "-", "-"];
    expect(heads(live.show, ["a", "b", "c"])).toEqual(expected);
    expect(heads(restored.show, ["a", "b", "c"])).toEqual(expected);
  }
});

test("late diagnostics fold into the mutation's group as an expandable item, live and restored", () => {
  const writeCall = {
    role: "assistant",
    timestamp: 10,
    content: [{ type: "toolCall", id: "w", name: "write", arguments: { path: "src/a.ts", content: "x" } }],
  };
  const writeResult = {
    role: "toolResult",
    toolCallId: "w",
    toolName: "write",
    content: [{ type: "text", text: "written" }],
    timestamp: 11,
  };
  const diagnostic = {
    role: "custom",
    customType: "lsp-late-diagnostic",
    display: true,
    content: "fix these",
    timestamp: 20,
    details: {
      files: [
        { path: "src/a.ts", summary: "11 error(s)", errored: true, messages: ["src/a.ts:1:1 [error] bad type"] },
      ],
    },
  };
  const block = { type: "message", id: "20", message: diagnostic };
  const messages = [writeCall, writeResult, diagnostic];
  const live = setup("en");
  live.fire("message_end", { message: writeCall });
  live.fire("message_end", { message: writeResult });
  const restored = restore(messages);
  for (const s of [live, restored]) {
    // Attached diagnostics leave no standalone notice row.
    expect(s.draw(block)).toBe("hidden");
    expect(labelText(s.show("write", "w"))).toContain("Diagnostics 1");
    expect(labelText(s.show("write", "w"))).toContain("11 error(s)");
    expect(labelText(s.show("write", "w"))).not.toContain("#N");
    s.toggle("1");
    const open = bodyText(s.show("write", "w"));
    expect(open).toContain("#1.2");
    expect(open).toContain("Diagnostics");
    expect(open).toContain("11 error(s)");
    expect(open).not.toContain("bad type");
    s.toggle("1.2");
    expect(bodyText(s.show("write", "w"))).toContain("bad type");
    s.fire("session_shutdown");
  }
});

test("a folded late diagnostic keeps following commands in the same run, live and restored", () => {
  const diagnostic = {
    role: "custom",
    customType: "lsp-late-diagnostic",
    display: true,
    timestamp: 20,
    details: { files: [{ path: "src/a.ts", summary: "2 error(s)", errored: true, messages: ["src/a.ts:1:1 [error] bad"] }] },
  };
  const live = setup();
  live.fire("tool_execution_start", { toolCallId: "w", toolName: "write", args: { path: "src/a.ts", content: "x" } });
  live.fire("tool_execution_end", { toolCallId: "w", result: { content: [{ type: "text", text: "ok" }] } });
  expect(live.draw({ type: "message", id: "20", message: diagnostic })).toBe("hidden");
  live.call("bash", "b");
  expect(live.show("bash", "b")).toBe("hidden");
  expect(labelText(live.show("write", "w"))).toContain("诊断 1");
  live.toggle("1");
  const open = bodyText(live.show("write", "w"));
  expect(open).toContain("#1.2");
  expect(open).toContain("#1.3");
  live.fire("session_shutdown");
  const history = [
    { role: "assistant", timestamp: 10, content: [{ type: "toolCall", id: "w", name: "write", arguments: { path: "src/a.ts", content: "x" } }] },
    { role: "toolResult", toolCallId: "w", toolName: "write", content: [{ type: "text", text: "ok" }], timestamp: 11 },
    diagnostic,
    { role: "assistant", timestamp: 22, content: [{ type: "toolCall", id: "b", name: "bash", arguments: { command: "echo b" } }] },
    { role: "toolResult", toolCallId: "b", toolName: "bash", content: [{ type: "text", text: "b" }], timestamp: 23 },
  ];
  const restored = restore(history);
  // load() attaches restored diagnostics before the message block is asked
  // for, so a reload or retained presenter cache cannot drop the item.
  expect(labelText(restored.show("write", "w"))).toContain("Diagnostics 1");
  expect(restored.draw({ type: "message", id: "20", message: diagnostic })).toBe("hidden");
  expect(restored.show("bash", "b")).toBe("hidden");
  restored.toggle("1");
  const rows = bodyText(restored.show("write", "w"));
  expect(rows).toContain("#1.2");
  expect(rows).toContain("#1.3");
  restored.fire("session_shutdown");
});

// Buddy's stay-silent tool registers empty native renderers, so the fold
// layer must leave it hidden instead of claiming it as an extension card.
test("buddy_stay_silent stays hidden and out of fold groups, live and restored", () => {
  const tools = [
    { name: "buddy_stay_silent", sourceInfo: { source: "extension" } },
    { name: "project_overview", sourceInfo: { source: "extension" } },
  ];
  const silentArgs = { reason: "nothing to report", category: "quiet" };
  const silentResult = {
    content: [{ type: "text", text: "Silent recorded; turn ended." }],
    details: { outcome: "silent" },
  };
  const replies = [
    {
      role: "assistant",
      content: [
        { type: "toolCall", id: "p1", name: "project_overview", arguments: { a: 1 } },
        { type: "toolCall", id: "s2", name: "buddy_stay_silent", arguments: silentArgs },
        { type: "toolCall", id: "p2", name: "project_overview", arguments: { a: 2 } },
      ],
      timestamp: 10,
    },
    { role: "toolResult", toolCallId: "p1", toolName: "project_overview", content: [{ type: "text", text: "ok" }], timestamp: 11 },
    { role: "toolResult", toolCallId: "s2", toolName: "buddy_stay_silent", ...silentResult, timestamp: 12 },
    { role: "toolResult", toolCallId: "p2", toolName: "project_overview", content: [{ type: "text", text: "ok" }], timestamp: 13 },
  ];

  // A silent-only wake leaves no row and consumes no group number.
  const live = setup("zh", {}, tools);
  live.fire("agent_start");
  expect(live.show("buddy_stay_silent", "s1", { args: silentArgs, isPartial: true })).toBe("hidden");
  live.fire("tool_execution_start", { toolCallId: "s1", toolName: "buddy_stay_silent", args: silentArgs });
  live.fire("tool_execution_end", { toolCallId: "s1", result: silentResult });
  expect(live.show("buddy_stay_silent", "s1", { args: silentArgs, result: silentResult })).toBe("hidden");
  live.fire("agent_end");
  live.call("project_overview", "p1");
  expect(labelText(live.show("project_overview", "p1"))).toContain("#1.1");

  // Mixed turn: the two visible extension calls fold together, the silent call is not counted.
  const mixed = setup("zh", {}, tools);
  mixed.fire("tool_execution_start", { toolCallId: "p1", toolName: "project_overview", args: { a: 1 } });
  mixed.fire("tool_execution_start", { toolCallId: "s2", toolName: "buddy_stay_silent", args: silentArgs });
  mixed.fire("tool_execution_start", { toolCallId: "p2", toolName: "project_overview", args: { a: 2 } });
  expect(mixed.show("buddy_stay_silent", "s2", { args: silentArgs, result: silentResult })).toBe("hidden");
  const mixedLabel = labelText(mixed.show("project_overview", "p1", { args: { a: 1 } }));
  expect(mixedLabel).toContain("2 项操作");
  expect(mixedLabel).not.toContain("3 项操作");

  // Restored history rebuilds the same rows without the silent call.
  const restored = setup("zh", { getBranch: () => replies.map((message) => ({ type: "message", message })) }, tools);
  expect(restored.show("buddy_stay_silent", "s2", { args: silentArgs, result: silentResult })).toBe("hidden");
  expect(labelText(restored.show("project_overview", "p1", { args: { a: 1 } }))).toContain("2 项操作");
});

// OMP persists a compaction as a `compaction` entry (and, for idle/shake
// compactions, a `shake-delta-v1` custom entry carrying the marker). The live
// extension event is `session_compact`. Both paths must end the current run.
const compactionEntry = (method = "soft", extra = {}) => ({
  type: "compaction",
  id: "cmp1",
  parentId: "leaf",
  summary: "Summary of earlier work",
  shortSummary: "Earlier work",
  firstKeptEntryId: "keep1",
  tokensBefore: 612000,
  tokensAfter: 104000,
  method,
  ...extra,
});
const idleMarker = (method = "soft") => ({
  method,
  trigger: "idle-timer",
  tokensBefore: 612000,
  tokensAfter: 104000,
  tokensFreed: 508000,
});
const noticeMessage = () => ({
  role: "custom",
  customType: "advisor",
  display: true,
  content: "Review note",
  details: { notes: [{ severity: "note", note: "Check boundary" }] },
  timestamp: 77,
});
const branchEntries = (blocks) => {
  const entries = [];
  let serial = 0;
  const id = () => "entry-" + ++serial;
  for (const block of blocks) {
    if (block.type === "tools") {
      entries.push({ type: "message", id: id(), message: run(block.ids) });
      for (const message of block.ids.map((i) => ran(i))) entries.push({ type: "message", id: id(), message });
    } else if (block.type === "compact") {
      entries.push({ ...compactionEntry(block.method, block.extra), id: id() });
      if (block.marker) {
        entries.push({
          type: "custom",
          id: id(),
          customType: "shake-delta-v1",
          data: { at: 1, ops: [], marker: block.marker },
          timestamp: "2026-12-29T00:00:00.000Z",
        });
      }
    } else if (block.type === "branch") {
      entries.push({ type: "branch_summary", id: id(), summary: "Branch notes", fromId: "prev", timestamp: "2026-12-29T00:00:00.000Z" });
    } else if (block.type === "notice") {
      const message = block.message;
      entries.push({
        type: "custom_message",
        id: block.id ?? id(),
        customType: message.customType,
        content: message.content,
        display: message.display,
        details: message.details,
        timestamp: "2026-12-29T00:00:00.000Z",
      });
    }
  }
  return entries;
};
const fireTools = (s, ids) => {
  s.fire("message_end", { message: run(ids) });
  for (const id of ids) {
    s.fire("tool_execution_start", { toolCallId: id, toolName: "bash", args: { command: "echo " + id } });
    s.fire("tool_execution_end", { toolCallId: id, result: { content: [{ type: "text", text: "out " + id }] } });
    s.fire("message_end", { message: ran(id) });
  }
};
const replayLive = (blocks) => {
  const s = setup("en");
  for (const block of blocks) {
    if (block.type === "tools") fireTools(s, block.ids);
    else if (block.type === "compact")
      s.fire("session_compact", { compactionEntry: compactionEntry(block.method, block.extra), fromExtension: false });
    else if (block.type === "notice") {
      if (block.detached) s.draw({ type: "message", id: block.id, message: block.message });
      else s.fire("message_end", { message: block.message });
    }
  }
  return s;
};
const groupsOf = (show, ids) => {
  const groups = [];
  for (const id of ids) {
    const card = show("bash", id);
    if (typeof card === "object" && card?.compact?.label) {
      const text = card.compact.label.map((part) => part.t).join("");
      const match = /#(\d+)(?:\.\d+)?/.exec(text);
      groups.push({ seq: match ? Number(match[1]) : null, ids: [id] });
    } else if (card === "hidden" && groups.length) {
      groups[groups.length - 1].ids.push(id);
    }
  }
  return groups;
};

// Real OMP soft compaction: three calls, compaction entry (+ shake-delta
// marker for the idle path), four calls. The live stream and a load() from
// the persisted branch must produce the same two runs in the same order.
test("a soft compaction splits the command groups, live and restored alike", () => {
  const blocks = [
    { type: "tools", ids: ["a1", "a2", "a3"] },
    { type: "compact", method: "soft", marker: idleMarker("soft") },
    { type: "tools", ids: ["b1", "b2", "b3", "b4"] },
  ];
  const ids = ["a1", "a2", "a3", "b1", "b2", "b3", "b4"];
  const live = replayLive(blocks);
  const restored = setup("en", { getBranch: () => branchEntries(blocks) });
  const expected = [
    { seq: 1, ids: ["a1", "a2", "a3"] },
    { seq: 2, ids: ["b1", "b2", "b3", "b4"] },
  ];
  expect(groupsOf(live.show, ids)).toEqual(expected);
  expect(groupsOf(restored.show, ids)).toEqual(expected);
  // The live group heading and the restored one are the same object shape.
  expect(JSON.stringify(groupsOf(live.show, ids))).toBe(JSON.stringify(groupsOf(restored.show, ids)));
  // In block order the summary card sits between the two runs; the post
  // group's heading is first painted on b1, never moved above the card.
  const paintedOrder = [];
  for (const block of blocks) {
    if (block.type === "compact") paintedOrder.push("compaction-card");
    else
      for (const id of block.ids) {
        const card = live.show("bash", id);
        if (typeof card === "object" && card?.compact?.label) {
          const text = card.compact.label.map((part) => part.t).join("");
          paintedOrder.push("group:" + /#(\d+)/.exec(text)?.[1] + ":" + id);
        }
      }
  }
  expect(paintedOrder).toEqual(["group:1:a1", "compaction-card", "group:2:b1"]);
  const pre = live.show("bash", "a1").compact.label.map((part) => part.t).join("");
  const post = live.show("bash", "b1").compact.label.map((part) => part.t).join("");
  expect(pre).toContain("3 commands");
  expect(pre).toContain("#1");
  expect(post).toContain("4 commands");
  expect(post).toContain("#2");
  expect(post).not.toContain("7 commands");
  expect(live.show("bash", "b1").compact.label[0].t).not.toContain("#1");
  live.fire("session_shutdown");
  restored.fire("session_shutdown");
});

test("ordinary compaction, handoff and a visible notice keep the same live/restored runs", () => {
  for (const [method, marker] of [
    ["handoff", undefined],
    ["soft", idleMarker("soft")],
    [undefined, undefined],
  ]) {
    const blocks = [
      { type: "tools", ids: ["a1", "a2"] },
      { type: "notice", message: noticeMessage() },
      { type: "tools", ids: ["a3"] },
      { type: "compact", method, marker },
      { type: "tools", ids: ["b1", "b2", "b3"] },
    ];
    const ids = ["a1", "a2", "a3", "b1", "b2", "b3"];
    const live = replayLive(blocks);
    const restored = setup("en", { getBranch: () => branchEntries(blocks) });
    const expected = [
      { seq: 1, ids: ["a1", "a2"] },
      { seq: 2, ids: ["a3"] },
      { seq: 3, ids: ["b1", "b2", "b3"] },
    ];
    expect(groupsOf(live.show, ids)).toEqual(expected);
    expect(groupsOf(restored.show, ids)).toEqual(expected);
    expect(groupsOf(live.show, ids)).toEqual(groupsOf(restored.show, ids));
    live.fire("session_shutdown");
    restored.fire("session_shutdown");
  }
});

test("branch summaries and handoff cards are boundaries in the restored branch", () => {
  const branch = [
    { type: "tools", ids: ["a1", "a2"] },
    { type: "branch" },
    { type: "tools", ids: ["b1", "b2"] },
  ];
  const restored = setup("en", { getBranch: () => branchEntries(branch) });
  expect(groupsOf(restored.show, ["a1", "a2", "b1", "b2"])).toEqual([
    { seq: 1, ids: ["a1", "a2"] },
    { seq: 2, ids: ["b1", "b2"] },
  ]);
  restored.fire("session_shutdown");

  const handoff = [
    { type: "tools", ids: ["a1"] },
    { type: "compact", method: "handoff" },
    { type: "tools", ids: ["b1", "b2"] },
  ];
  const live = replayLive(handoff);
  const loaded = setup("en", { getBranch: () => branchEntries(handoff) });
  expect(groupsOf(live.show, ["a1", "b1", "b2"])).toEqual([{ seq: 1, ids: ["a1"] }, { seq: 2, ids: ["b1", "b2"] }]);
  expect(groupsOf(loaded.show, ["a1", "b1", "b2"])).toEqual(groupsOf(live.show, ["a1", "b1", "b2"]));
  live.fire("session_shutdown");
  loaded.fire("session_shutdown");
});

// sendMessage with display:true and no triggerTurn emits message_start and
// message_end with detachExtensions, so the live folds extension only sees the
// notice when the transcript presenter draws its block. That first draw must
// split the run like the persisted custom_message entry does, while repainting
// the same block must not split a newer run.
test("a detached visible notice splits live runs once, matching its persisted entry", () => {
  const notice = { type: "notice", id: "notice-1", detached: true, message: noticeMessage() };
  const blocks = [
    { type: "tools", ids: ["a1", "a2"] },
    notice,
    { type: "tools", ids: ["b1", "b2", "b3"] },
  ];
  const ids = ["a1", "a2", "b1", "b2", "b3"];
  const live = setup("en");
  fireTools(live, ["a1", "a2"]);
  const block = { type: "message", id: notice.id, message: notice.message };
  live.draw(block);
  fireTools(live, ["b1", "b2"]);
  live.draw(block);
  fireTools(live, ["b3"]);
  const restored = setup("en", { getBranch: () => branchEntries(blocks) });
  const expected = [
    { seq: 1, ids: ["a1", "a2"] },
    { seq: 2, ids: ["b1", "b2", "b3"] },
  ];
  expect(groupsOf(live.show, ids)).toEqual(expected);
  expect(groupsOf(restored.show, ids)).toEqual(expected);
  live.fire("session_shutdown");
  restored.fire("session_shutdown");
});

test("compaction completion notices are folded only when they repeat the compaction card", () => {
  expect(compactionStatusLabel("🪶 Soft compacted")).toBe(true);
  expect(compactionStatusLabel("🪶 Soft compacted · while idle")).toBe(true);
  expect(compactionStatusLabel("Compacted")).toBe(true);
  expect(compactionStatusLabel("🪶 Soft compacted · extra detail")).toBe(false);
  expect(compactionStatusLabel("🪶 Shaken")).toBe(false);
  expect(compactionStatusLabel("Copied to clipboard")).toBe(false);
  expect(redundantCompactionStatus("🪶 Soft compacted · 14→11K", "🪶 Soft compacted")).toBe(true);
  expect(redundantCompactionStatus("🪶 Soft compacted · while idle · 14→11K", "🪶 Soft compacted · while idle")).toBe(true);
  expect(redundantCompactionStatus("🪶 Soft compacted · 14→11K", "🪶 Soft compacted · extra detail")).toBe(false);
});

// /retry runs a failed batch again under the same ids and OMP draws a new card
// at the bottom. The call shows its new attempt there, earlier runs keep their
// numbers, and the old attempt's output, status and duration are gone.
test("a replayed call leaves its old run and shows only its new attempt", async () => {
  const { fire, show, toggle } = setup("en");
  const start = (id) => fire("tool_execution_start", { toolCallId: id, toolName: "bash", args: { command: "echo " + id } });
  const end = (id, isError, text, details = {}) =>
    fire("tool_execution_end", { toolCallId: id, isError, result: { content: [{ type: "text", text }], details } });
  fire("agent_start");
  fire("message_end", { message: run(["x"]) });
  start("x");
  end("x", false, "fine");
  fire("message_end", { message: run(["a1", "a2"]) });
  for (const id of ["a1", "a2"]) {
    start(id);
    end(id, true, "aborted " + id, { changes: [creation(id + ".txt")] });
  }
  fire("agent_end");
  expect(labelText(show("bash", "x"))).toContain("5 actions  #1  2 failed");
  toggle(1);
  toggle("1.2");
  fire("agent_start");
  start("a1");
  start("a2");
  // a1's detail was open, so its new run opens with it.
  expect(heads(show, ["x", "a1", "a2"])).toEqual(["▸ #1.1 ✓", "▾ 2 commands #2", "-"]);
  const view = () => bodyText(show("bash", "a1"));
  expect(labelText(show("bash", "a1"))).toContain("2 running");
  expect(view()).toContain("▾ #2.1  · bash  echo a1");
  expect(view()).toContain("Running…");
  expect(view()).not.toContain("aborted");
  expect(view()).not.toContain("a1.txt");
  await Bun.sleep(60);
  end("a1", false, "done a1");
  end("a2", false, "done a2", { changes: [creation("a2.txt")] });
  expect(labelText(show("bash", "a1"))).toContain("3 actions  #2");
  expect(labelText(show("bash", "a1"))).not.toContain("failed");
  expect(view()).toContain("done a1");
  expect(Number(/echo a1  (\d+)ms/.exec(view())[1])).toBeGreaterThanOrEqual(40);
  // A replay that already starts the newest run stays where it is.
  fire("agent_end");
  fire("agent_start");
  start("a1");
  expect(heads(show, ["x", "a1", "a2"])).toEqual(["▸ #1.1 ✓", "▾ 3 actions #2", "-"]);
  expect(labelText(show("bash", "a1"))).toContain("1 running");
  fire("session_shutdown");
});

// OMP rebuilds custom messages as new objects after a compaction or a
// settings change. A rewind or fork keeps earlier rows without asking again.
test("notice numbers and open state survive rebuilds, rewinds and forks without reuse", () => {
  const { draw, fire, toggle } = setup("en");
  const skill = (name, timestamp) => () => ({
    role: "custom",
    customType: "skill-prompt",
    content: "instructions for " + name,
    details: { name },
    display: true,
    timestamp,
  });
  const first = skill("first", 1),
    second = skill("second", 2);
  const view = (message) => draw({ type: "message", id: String(message().timestamp), message: message() });
  expect(labelText(view(first))).toContain("▸ #N1");
  toggle("N1");
  expect(labelText(view(first))).toContain("▾ #N1");
  expect(bodyText(view(first))).toContain("instructions for first");
  for (const event of ["session_tree", "session_branch"]) {
    fire(event);
    expect(labelText(view(first))).toContain("▾ #N1");
  }
  expect(labelText(view(second))).toContain("▸ #N2");
  toggle("N1");
  expect(view(first).compact.rows).toBeUndefined();
  expect(view(second).compact.rows).toBeUndefined();
  // Same id and type, different content: still separate notices.
  const twin = () => ({ ...second(), content: "other" });
  expect(labelText(view(twin))).toContain("▸ #N3");
  fire("session_shutdown");
});

test("a switch asks again for rows that showed notices it forgets", async () => {
  const { draw, fire, refreshed } = setup("en");
  const message = { role: "custom", customType: "skill-prompt", content: "body", details: { name: "s" }, display: true, timestamp: 9 };
  draw({ type: "message", id: "9", message });
  await Bun.sleep(30);
  refreshed.length = 0;
  fire("session_switch");
  await Bun.sleep(30);
  expect(refreshed).toContain("9");
  fire("session_shutdown");
});

// Calls can start while their reply still streams. Its text and a changesOmitted
// block that settled before it must still separate them as the restored view does.
test("calls started before their reply ended follow its boundaries, as restored", () => {
  const text = (value) => ({ type: "text", text: value });
  const write = { type: "toolCall", id: "w", name: "write", arguments: { path: "w.txt", content: "w" } };
  const omitted = { type: "toolCall", id: "w", name: "bash", arguments: { command: "bulk-edit" } };
  const cases = [
    // Text between two calls that both started early.
    [
      [run(["a"]), ran("a"), { role: "assistant", content: [run(["b"]).content[0], text("Next."), run(["c"]).content[0]] }],
      ["b", "c"],
      ["▸ 2 commands #1", "compact", "-", "▸ #2.1 ·"],
    ],
    // Text before the reply's calls.
    [
      [run(["a"]), ran("a"), { role: "assistant", content: [text("Now."), ...run(["b", "c"]).content] }],
      ["b", "c"],
      ["▸ #1.1 ✓", "compact", "▸ 2 commands #2", "-"],
    ],
    // An ordinary write that settled before the next reply stays in the same group.
    [
      [{ role: "assistant", content: [write] }, { ...ran("w"), toolName: "write" }, run(["b", "c"])],
      ["b", "c"],
      ["compact", "▸ 3 actions #1", "-", "-"],
    ],
    // A changesOmitted command that settled after the next reply's call started separates them.
    [
      [{ role: "assistant", content: [omitted] }, { ...ran("w"), details: { changesOmitted: true } }, run(["b", "c"])],
      ["b", "c"],
      ["compact", "▸ #1.1 ✓", "▸ 2 commands #2", "-"],
    ],
  ];
  for (const [messages, started, expected] of cases) {
    const live = setup("en");
    for (const message of messages) {
      if (message === messages.at(-1)) for (const id of started) live.call("bash", id);
      if (message.role === "toolResult" && message.toolCallId === "w") {
        const isOmitted = Boolean(message.details?.changesOmitted);
        live.fire("tool_execution_start", {
          toolCallId: "w",
          toolName: isOmitted ? "bash" : "write",
          args: isOmitted ? omitted.arguments : write.arguments,
        });
        live.call("bash", started[0]);
        live.fire("tool_execution_end", {
          toolCallId: "w",
          result: isOmitted ? { content: [text("ok")], details: { changesOmitted: true } } : { content: [text("saved")] },
        });
      }
      live.fire("message_end", { message });
    }
    const ids = ["a", "w", "b", "c"];
    expect(heads(live.show, ids)).toEqual(expected);
    expect(heads(restore(messages).show, ids)).toEqual(expected);
  }
});

test("a write that settles while its reply streams keeps the reply's later calls in its run, as restored", () => {
  const write = { type: "toolCall", id: "w", name: "write", arguments: { path: "w.txt", content: "w" } };
  const reply = { role: "assistant", content: [run(["a"]).content[0], write, run(["c"]).content[0]] };
  const messages = [reply, ran("a"), { ...ran("w"), toolName: "write" }, ran("c"), run(["d"])];
  const live = setup("en");
  live.call("bash", "a");
  live.fire("tool_execution_start", { toolCallId: "w", toolName: "write", args: write.arguments });
  live.fire("tool_execution_end", { toolCallId: "w", result: { content: [{ type: "text", text: "saved" }] } });
  live.call("bash", "c");
  for (const message of messages) live.fire("message_end", { message });
  const ids = ["a", "w", "c", "d"];
  const expected = ["▸ 4 actions #1", "-", "-", "-"];
  expect(heads(live.show, ids)).toEqual(expected);
  expect(heads(restore(messages).show, ids)).toEqual(expected);
});

test("a write that touches no file neither ends the run nor reads as a file", () => {
  const message = { type: "toolCall", id: "m", name: "write", arguments: { path: "agent://reviewer_0/effort", content: "high" } };
  const messages = [
    { role: "assistant", content: [run(["a"]).content[0], message] },
    ran("a"),
    { role: "toolResult", toolCallId: "m", toolName: "write", content: [{ type: "text", text: "Sent" }], details: { touchesNoFiles: true } },
    run(["b"]),
  ];
  const live = setup("en");
  for (const m of messages) live.fire("message_end", { message: m });
  const ids = ["a", "m", "b"];
  const expected = ["▸ 3 commands #1", "-", "-"];
  expect(heads(live.show, ids)).toEqual(expected);
  const restored = restore(messages);
  expect(heads(restored.show, ids)).toEqual(expected);
  expect(labelText(restored.show("bash", "a"))).not.toContain("agent://");
});

test("outgoing agent://, proc://, cfg:// writes fold as standalone IRC/Process/Config cards while model/effort controls still fold", () => {
  expect(isAgentMessage("write", { path: "agent://reviewer_0" })).toBe(true);
  expect(isAgentMessage("write", { path: "agent://12345" })).toBe(true);
  expect(isAgentMessage("write", { path: "agent://all?foo=1" })).toBe(true);
  expect(isAgentMessage("write", { path: "agent://reviewer_0/model" })).toBe(false);
  expect(isAgentMessage("write", { path: "agent://reviewer_0/effort" })).toBe(false);
  expect(isAgentMessage("write", { path: "agent://reviewer_0/model?x=1" })).toBe(false);
  expect(isAgentMessage("write", { path: "proc://1/stdin" })).toBe(false);

  // These stay out of command groups even though recordCard now shows them.
  expect(isNativeWrite("write", { path: "agent://reviewer_0" })).toBe(true);
  expect(isNativeWrite("write", { path: "proc://1/stdin" })).toBe(true);
  expect(isNativeWrite("write", { path: "proc://1/kill" })).toBe(true);
  expect(isNativeWrite("write", { path: "cfg://tui/motion" })).toBe(true);
  expect(isNativeWrite("write", { path: "agent://reviewer_0/model" })).toBe(false);
  expect(isNativeWrite("write", { path: "agent://reviewer_0/effort" })).toBe(false);
  expect(isNativeWrite("write", { path: "src/index.ts" })).toBe(false);

  const tools = [{ name: "subsession", sourceInfo: { source: "extension" } }];
  const live = setup("en", {}, tools);
  live.fire("tool_execution_start", { toolCallId: "a", toolName: "bash", args: { command: "echo a" } });
  live.fire("tool_execution_end", { toolCallId: "a", result: { text: "a" } });
  live.fire("tool_execution_start", { toolCallId: "msg", toolName: "write", args: { path: "agent://reviewer_0", content: "hi\nsecond line" } });
  live.fire("tool_execution_end", { toolCallId: "msg", result: { text: "Sent", details: { touchesNoFiles: true } } });
  live.fire("tool_execution_start", { toolCallId: "proc", toolName: "write", args: { path: "proc://1/stdin", content: "y\n" } });
  live.fire("tool_execution_end", { toolCallId: "proc", result: { text: "ok", details: { touchesNoFiles: true } } });
  live.fire("tool_execution_start", { toolCallId: "cfg", toolName: "write", args: { path: "cfg://tui/motion", content: "off" } });
  live.fire("tool_execution_end", { toolCallId: "cfg", result: { text: "ok", details: { touchesNoFiles: true } } });
  live.fire("tool_execution_start", { toolCallId: "ctrl", toolName: "write", args: { path: "agent://reviewer_0/effort", content: "high" } });
  live.fire("tool_execution_end", { toolCallId: "ctrl", result: { text: "ok", details: { touchesNoFiles: true } } });
  live.fire("tool_execution_start", { toolCallId: "sub", toolName: "subsession", args: { action: "send", id: "s1", message: "ping" } });
  live.fire("tool_execution_end", { toolCallId: "sub", result: { text: "queued" } });
  live.fire("tool_execution_start", { toolCallId: "b", toolName: "bash", args: { command: "echo b" } });
  live.fire("tool_execution_end", { toolCallId: "b", result: { text: "b" } });

  const msg = live.show("write", "msg", { args: { path: "agent://reviewer_0", content: "hi\nsecond line" }, result: { text: "Sent", details: { touchesNoFiles: true } } });
  expect(labelText(msg)).toContain("#N1");
  expect(labelText(msg)).toContain("IRC");
  expect(labelText(msg)).toContain("main → reviewer_0");
  expect(labelText(msg)).toContain("hi");
  expect(labelText(msg)).not.toContain("second line");
  expect(msg.compact.rows).toBeUndefined();
  live.toggle("N1");
  const msgOpen = bodyText(live.show("write", "msg", { args: { path: "agent://reviewer_0", content: "hi\nsecond line" }, result: { text: "Sent", details: { touchesNoFiles: true } } }));
  expect(msgOpen).toContain("◇ main → reviewer_0");
  expect(msgOpen).toContain("outgoing");
  expect(msgOpen).toContain("second line");
  expect(msgOpen).toContain("Sent");

  const procArgs = { args: { path: "proc://1/stdin", content: "y\n" }, result: { text: "ok", details: { touchesNoFiles: true } } };
  const proc = live.show("write", "proc", procArgs);
  expect(labelText(proc)).toContain("#N2");
  expect(labelText(proc)).toContain("Process");
  expect(labelText(proc)).toContain("1 · Input · y");
  live.toggle("N2");
  const procOpen = bodyText(live.show("write", "proc", procArgs));
  expect(procOpen).toContain("◇ proc://1/stdin");
  expect(procOpen).toContain("Input");
  expect(procOpen).toContain("ok");

  const cfgArgs = { args: { path: "cfg://tui/motion", content: "off" }, result: { text: "ok", details: { touchesNoFiles: true } } };
  const cfg = live.show("write", "cfg", cfgArgs);
  expect(labelText(cfg)).toContain("#N3");
  expect(labelText(cfg)).toContain("Config");
  expect(labelText(cfg)).toContain("tui/motion · off");
  live.toggle("N3");
  const cfgOpen = bodyText(live.show("write", "cfg", cfgArgs));
  expect(cfgOpen).toContain("◇ cfg://tui/motion");
  expect(cfgOpen).toContain("written");
  expect(cfgOpen).toContain("off");

  const sub = live.show("subsession", "sub", { args: { action: "send", id: "s1", message: "ping" } });
  expect(labelText(sub)).toContain("Subsession");
  expect(labelText(sub)).toContain("Send → s1");
  expect(labelText(sub)).not.toContain("ping");
  expect(labelText(sub)).not.toContain("queued");
  const ref = labelText(sub).match(/#(N\d+)/)[1];
  live.toggle(ref);
  const opened = live.show("subsession", "sub", {
    args: { action: "send", id: "s1", message: "ping" },
    result: { text: "queued" },
  });
  expect(bodyText(opened)).toContain("ping");
  expect(bodyText(opened)).toContain("queued");
  expect(heads(live.show, ["ctrl", "b"])).toEqual(["▸ #2.1 ✓", "▸ #3.1 ✓"]);
  live.fire("session_shutdown");
});

test("subsession tools render as independent single-line record cards for every action and failure", () => {
  const { show, toggle, fire } = setup("zh");
  const done = (text) => ({ content: [{ type: "text", text }] });
  const spawn = show("subsession", "sp", {
    args: { action: "spawn", name: "Worker", prompt: "very private prompt", model: "p/m", reasoning_effort: "high" },
    result: done("Spawned subsession s1 \"Worker\"."),
  });
  expect(labelText(spawn)).toContain("子会话  启动 Worker");
  expect(labelText(spawn)).toContain("✓");
  expect(labelText(spawn)).not.toContain("very private prompt");
  expect(labelText(spawn)).not.toContain("Spawned subsession");
  expect(spawn.compact.rows).toBeUndefined();
  const spawnRef = labelText(spawn).match(/#(N\d+)/)[1];
  toggle(spawnRef);
  const spawnOpen = show("subsession", "sp", {
    args: { action: "spawn", name: "Worker", prompt: "very private prompt", model: "p/m", reasoning_effort: "high" },
    result: done("Spawned subsession s1 \"Worker\"."),
  });
  expect(bodyText(spawnOpen)).toContain("very private prompt");
  expect(bodyText(spawnOpen)).toContain("p/m");
  expect(bodyText(spawnOpen)).toContain("reasoning_effort");
  expect(bodyText(spawnOpen)).toContain("Spawned subsession");

  const send = show("subsession", "se", { args: { action: "send", id: "s1", message: "secret message" }, result: done("Message queued for s1.") });
  expect(labelText(send)).toContain("子会话  发消息 → s1");
  expect(labelText(send)).not.toContain("secret message");
  expect(labelText(send)).not.toContain("Message queued");
  const sendRef = labelText(send).match(/#(N\d+)/)[1];
  toggle(sendRef);
  expect(bodyText(show("subsession", "se", { args: { action: "send", id: "s1", message: "secret message" }, result: done("Message queued for s1.") }))).toContain("secret message");

  const stop = show("subsession", "st", { args: { action: "stop", name: "Worker" }, result: done("Stopping s1.") });
  expect(labelText(stop)).toContain("子会话  停止 Worker");
  expect(stop.compact.rows).toBeUndefined();

  const list = show("subsession", "ls", { args: { action: "list" }, result: done("s1 Worker running") });
  expect(labelText(list)).toContain("子会话  查看列表");
  expect(labelText(list)).not.toContain("s1 Worker running");
  const listRef = labelText(list).match(/#(N\d+)/)[1];
  toggle(listRef);
  expect(bodyText(show("subsession", "ls", { args: { action: "list" }, result: done("s1 Worker running") }))).toContain("s1 Worker running");

  const running = show("subsession", "run", { args: { action: "spawn", name: "Slow" }, isPartial: true });
  expect(labelText(running)).toContain("· 子会话  启动 Slow");
  expect(running.compact.rows).toBeUndefined();

  const failed = show("subsession", "bad", {
    args: { action: "spawn", name: "Bad", prompt: "hidden prompt" },
    isError: true,
    result: done("Model not found."),
  });
  expect(labelText(failed)).toContain("× 子会话  启动 Bad");
  expect(labelText(failed)).toContain("失败");
  expect(labelText(failed)).not.toContain("hidden prompt");
  expect(labelText(failed)).not.toContain("Model not found.");
  const failRef = labelText(failed).match(/#(N\d+)/)[1];
  toggle(failRef);
  const failedOpen = show("subsession", "bad", {
    args: { action: "spawn", name: "Bad", prompt: "hidden prompt" },
    isError: true,
    result: done("Model not found."),
  });
  expect(bodyText(failedOpen)).toContain("hidden prompt");
  expect(bodyText(failedOpen)).toContain("Model not found.");
  fire("session_shutdown");
});

test("subsession reports and messages keep their dedicated renderers", () => {
  const { draw, fire } = setup("en");
  const report = draw({
    type: "message",
    id: "r1",
    message: { role: "custom", customType: "omp-tabs-subsession-message", display: true, content: "final report", details: {} },
  });
  expect(report).toBeUndefined();
  const background = draw({
    type: "message",
    id: "r2",
    message: {
      role: "custom",
      customType: "async-result",
      display: true,
      content: "final report",
      details: { jobs: [{ status: "completed", label: "Subsession · Alpha" }] },
    },
  });
  expect(background).toBeUndefined();
  fire("session_shutdown");
});

test("Ctrl+O passes explicit seen block IDs to refreshTranscript and flips both folded and native blocks", async () => {
  let expanded = false;
  let inputHandler;
  const refreshed = [];
  const events = new Map();
  let draw;
  const toggle = installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      getAllTools: () => [],
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
    },
    "en",
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: {
      getToolsExpanded: () => expanded,
      refreshTranscript: (ids) => {
        if (!Array.isArray(ids) || !ids.length) {
          throw new Error("empty refreshTranscript is a no-op in real OMP");
        }
        refreshed.push([...ids]);
      },
      onTerminalInput: (fn) => {
        inputHandler = fn;
        return () => {
          inputHandler = undefined;
        };
      },
    },
  };
  const fire = (name, ev = {}) => events.get(name)?.(ev, ctx);
  await fire("session_start");
  fire("tool_execution_start", { toolCallId: "b1", toolName: "bash", args: { command: "echo hi" } });
  fire("tool_execution_end", {
    toolCallId: "b1",
    result: {
      content: [{ type: "text", text: "hi" }],
      details: { changes: [{ tool: "write", args: { path: "a.txt", content: "x\n" } }] },
    },
  });
  fire("message_end", { message: { role: "assistant", content: [] } });
  const noticeBlock = {
    type: "message",
    id: "n1",
    message: { role: "custom", customType: "skill-prompt", display: true, content: "skill body", details: { name: "demo" } },
  };
  const bashExecBlock = {
    type: "message",
    id: "bashExec1",
    message: { role: "bashExecution", command: "ls", output: "a\nb" },
  };
  // An interactive ask card stays a native OMP block.
  const msgBlock = {
    type: "toolCall",
    id: "msg1",
    toolName: "ask",
    args: { questions: [{ question: "Ship it?" }] },
  };
  expect(draw({ type: "toolCall", toolName: "bash", id: "b1" })?.compact).toBeTruthy();
  expect(draw({ type: "toolCall", toolName: "write", id: "b1:change:0" })).toBe("hidden");
  expect(draw(noticeBlock)?.compact).toBeTruthy();
  expect(draw(bashExecBlock)).toBeUndefined();
  expect(draw(msgBlock)).toBeUndefined();

  refreshed.length = 0;
  expanded = true;
  inputHandler("\x0f");
  await new Promise((r) => setTimeout(r, 30));
  expect(refreshed.length).toBe(1);
  for (const id of ["b1", "b1:change:0", "n1", "bashExec1", "msg1"]) {
    expect(refreshed[0]).toContain(id);
  }
  expect(draw({ type: "toolCall", toolName: "bash", id: "b1" })).toBe("full");
  expect(draw({ type: "toolCall", toolName: "write", id: "b1:change:0" })).toBe("full");
  expect(draw(noticeBlock)).toBe("full");
  expect(draw(bashExecBlock)).toBe("full");
  expect(draw(msgBlock)).toBe("full");

  refreshed.length = 0;
  // Live updates are suppressed while native cards are expanded.
  fire("tool_execution_start", { toolCallId: "b2", toolName: "bash", args: { command: "echo 2" } });
  await new Promise((r) => setTimeout(r, 35));
  expect(refreshed).toEqual([]);

  expanded = false;
  toggle.syncExpanded();
  expect(refreshed.length).toBe(1);
  for (const id of ["b1", "b1:change:0", "n1", "bashExec1", "msg1"]) {
    expect(refreshed[0]).toContain(id);
  }
  expect(draw({ type: "toolCall", toolName: "bash", id: "b1" })?.compact).toBeTruthy();
  expect(draw({ type: "toolCall", toolName: "write", id: "b1:change:0" })).toBe("hidden");
  expect(draw(noticeBlock)?.compact).toBeTruthy();
  expect(draw(bashExecBlock)).toBeUndefined();
  expect(draw(msgBlock)).toBeUndefined();

  // Also works with CSI-u Ctrl+O sequence.
  expanded = true;
  inputHandler("\x1b[111;5u");
  await new Promise((r) => setTimeout(r, 30));
  expect(draw({ type: "toolCall", toolName: "bash", id: "b1" })).toBe("full");
  fire("session_shutdown");
  expect(inputHandler).toBeUndefined();
});

test("advisor, launch-completion, and async-notify fold as clickable notices and expand on Ctrl+O", async () => {
  let expanded = false;
  const events = new Map();
  let draw;
  const toggle = installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      getAllTools: () => [],
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
    },
    "en",
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: {
      getToolsExpanded: () => expanded,
      refreshTranscript: () => {},
    },
  };
  events.get("session_start")?.({}, ctx);

  const advisor = {
    type: "message",
    id: "adv1",
    message: {
      role: "custom",
      customType: "advisor",
      display: true,
      content: "fallback",
      details: {
        notes: [
          { severity: "blocker", advisor: "sec", note: "missing auth check" },
          { severity: "note", source: "perf", message: "cache hot loop" },
        ],
      },
    },
  };
  const launch = {
    type: "message",
    id: "lc1",
    message: {
      role: "custom",
      customType: "launch-completion",
      display: true,
      content: "daemon done",
      details: {
        daemons: [
          { key: "server", state: "failed", exitCode: 1, startedAt: 1000, exitedAt: 3500 },
        ],
      },
    },
  };
  const notify = {
    type: "message",
    id: "an1",
    message: {
      role: "custom",
      customType: "async-notify",
      display: true,
      content: "notify body",
      details: {
        reports: [
          { id: "watcher", lines: ["ready on 3000"], omitted: 2, stopped: true },
        ],
      },
    },
  };

  expect(labelText(draw(advisor))).toContain("Advisor");
  expect(labelText(draw(advisor))).toContain("2 notes · 1 blocker");
  expect(labelText(draw(launch))).toContain("server (exit 1)");
  expect(labelText(draw(notify))).toContain("watcher · 3 lines · notify stopped");

  toggle("N1");
  expect(bodyText(draw(advisor))).toContain("missing auth check");
  expect(bodyText(draw(advisor))).toContain("cache hot loop");

  toggle("N2");
  expect(bodyText(draw(launch))).toContain("server · failed · exit 1 · 2.5s");

  toggle("N3");
  expect(bodyText(draw(notify))).toContain("ready on 3000");
  expect(bodyText(draw(notify))).toContain("2 more lines omitted");
  expect(bodyText(draw(notify))).toContain("Matched too often: notify is off for it");

  expanded = true;
  toggle.syncExpanded();
  expect(draw(advisor)).toBe("full");
  expect(draw(launch)).toBe("full");
  expect(draw(notify)).toBe("full");
  events.get("session_shutdown")?.({}, ctx);
});

test("full command stays collapsible across pages and restores the output position", async () => {
  const saved = appearance.detailRows;
  const copied = [];
  const { fire, show, toggle } = setup("en", {}, [], (text) => copied.push(text));
  try {
    appearance.detailRows = 3;
    const command = "echo\tstart;\n" + "echo next; ".repeat(80) + "echo end  ";
    const output = Array.from({ length: 20 }, (_, i) => "value " + i);
    fire("tool_execution_start", { toolCallId: "c", toolName: "bash", args: { command, i: "Steps" } });
    fire("tool_execution_end", { toolCallId: "c", result: { text: output.join("\n") } });
    toggle("1.1");
    const detail = () => bodyText(show("bash", "c"));
    expect(detail()).toContain("17 more ↓");
    toggle("1.1:down5");
    expect(detail()).toContain("value 5");
    toggle("1.1:cmd");
    expect(detail()).toContain("Short command");
    toggle("1.1:next");
    expect(detail()).toContain("Short command");
    toggle("1.1:cmd");
    expect(detail()).toContain("↑ 5 above");
    expect(detail()).toContain("12 more ↓");
    appearance.detailRows = 4;
    toggle.restyle();
    expect(detail()).toContain("11 more ↓");
    await toggle("1.1:copy");
    expect(copied).toEqual(["$ " + command.replaceAll("\n", EOL) + EOL + output.join(EOL)]);
  } finally {
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("IRC messages fold into clickable one-line cards for every type and expand to the full message", async () => {
  const copied = [];
  const { call, draw, fire, show, toggle } = setup("en", {}, [], (s) => copied.push(s));
  const time = Date.parse("2026-12-27T10:05:00Z");
  const msg = (customType, details, extra = {}) => ({
    role: "custom",
    customType,
    display: true,
    timestamp: time,
    details,
    ...extra,
  });
  const block = (id, message) => ({ type: "message", id, message });

  // Commands before and after IRC keep their own groups: an IRC card never
  // joins a bash/file run.
  call("bash", "a");
  fire("tool_execution_end", { toolCallId: "a", result: { text: "a out" } });
  const incoming = block("irc1", msg("irc:incoming", { id: "m1", from: "4242", fromLabel: "Reviewer", message: "found a bug\nsecond line of the report" }));
  const relay = block("irc2", msg("irc:relay", { from: "agent_a", to: "agent_b", body: "relay payload", replyTo: true }));
  const autoreply = block("irc3", msg("irc:autoreply", { from: "agent_a", to: "main", body: "automatic ack" }));
  const workpool = block("irc4", msg("irc:workpool", { pool: "review", to: "agent_b", body: "take task 2", mode: "broadcast" }));
  const failed = block("irc5", msg("irc:relay", { from: "agent_a", to: "agent_b", body: "could not deliver", error: true }));
  for (const b of [incoming, relay, autoreply, workpool, failed]) {
    fire("message_end", { message: b.message });
    expect(draw(b).compact.rows).toBeUndefined();
  }

  const n1 = labelText(draw(incoming));
  expect(n1).toContain("#N1");
  expect(n1).toContain("IRC");
  expect(n1).toContain("Reviewer → main · found a bug");
  expect(n1).not.toContain("second line");
  const n2 = labelText(draw(relay));
  expect(n2).toContain("#N2");
  expect(n2).toContain("agent_a → agent_b · reply · relay payload");
  const n3 = labelText(draw(autoreply));
  expect(n3).toContain("#N3");
  expect(n3).toContain("agent_a → main · auto · automatic ack");
  const n4 = labelText(draw(workpool));
  expect(n4).toContain("#N4");
  expect(n4).toContain("pool:review → agent_b · broadcast · take task 2");
  const n5 = labelText(draw(failed));
  expect(n5).toContain("#N5");
  expect(n5).toContain("× IRC");
  expect(n5).toContain("failed");

  // Opening incoming shows the whole body, direction, time and metadata.
  toggle("N1");
  const openIncoming = bodyText(draw(incoming));
  expect(openIncoming).toContain("◇ Reviewer → main");
  expect(openIncoming).toContain("found a bug");
  expect(openIncoming).toContain("second line of the report");
  expect(openIncoming).toMatch(/incoming/);
  expect(openIncoming).toContain("id m1");
  expect(openIncoming).toMatch(/\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}/);
  expect(openIncoming).toContain("#N1");
  await toggle("N1:copy");
  expect(copied[0]).toContain("found a bug");
  expect(copied[0]).toContain("second line of the report");

  // Relay metadata (reply), workpool mode and failures stay in the detail.
  toggle("N2");
  const openRelay = bodyText(draw(relay));
  expect(openRelay).toMatch(/relay · reply/);
  expect(openRelay).toContain("relay payload");
  toggle("N4");
  const openPool = bodyText(draw(workpool));
  expect(openPool).toContain("pool:review → agent_b");
  expect(openPool).toContain("mode broadcast");
  expect(openPool).toContain("take task 2");
  toggle("N5");
  expect(bodyText(draw(failed))).toContain("could not deliver");

  call("bash", "b");
  fire("tool_execution_end", { toolCallId: "b", result: { text: "b out" } });
  expect(labelText(show("bash", "a"))).toContain("#1.1");
  expect(labelText(show("bash", "b"))).toContain("#2.1");
  fire("session_shutdown");
});

test("IRC cards use violet, blue and green look rows and a red dot on failure", async () => {
  const events = new Map();
  let draw;
  const toggle = installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      getAllTools: () => [],
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
    },
    "en",
    undefined,
    async () => ({ labels: true, dispose() {} }),
  );
  const ctx = { mode: "tui", agent: { kind: "main" }, sessionManager: { getBranch: () => [] }, ui: { refreshTranscript() {} } };
  await events.get("session_start")({}, ctx);
  const block = (id, customType, details, extra = {}) => ({
    type: "message",
    id,
    message: { role: "custom", customType, display: true, details, timestamp: 1000, ...extra },
  });
  const first = (b) => draw(b).compact.label[0].look.rows[0];
  const incomingBlock = block("i1", "irc:incoming", { from: "a", message: "hi" });
  const incoming = first(incomingBlock);
  expect(incoming.dot).toBe("notice");
  expect(incoming.spans[0]).toEqual({ t: "IRC", c: "notice" });
  expect(first(block("i2", "irc:relay", { from: "a", body: "hi" })).dot).toBe("info");
  expect(first(block("i3", "irc:autoreply", { from: "a", body: "hi" })).dot).toBe("done");
  expect(first(block("i4", "irc:workpool", { pool: "p", body: "hi" })).dot).toBe("notice");
  const bad = first(block("i5", "irc:relay", { from: "a", body: "hi", error: true }));
  expect(bad.dot).toBe("fail");
  expect(bad.spans[0].c).toBe("error");

  // Opening the card adds the native rail rows under the same look label.
  toggle("N1");
  const rows = draw(incomingBlock).compact.label[0].look.rows;
  expect(rows.length).toBeGreaterThan(2);
  expect(rows[1].native).toBe(true);
  expect(rows[1].spans[0].t).toBe("▏ ");
  events.get("session_shutdown")({}, ctx);
});

test("uncertain shell syntax keeps literal lines, even echo dividers", () => {
  const { fire, show, toggle } = setup("en");
  fire("tool_execution_start", { toolCallId: "p", toolName: "bash", args: { command: "cat <<END\necho ===\nEND" } });
  fire("tool_execution_end", { toolCallId: "p", result: { text: "===" } });
  toggle("1.1");
  expect(bodyText(show("bash", "p"))).toContain("echo ===");
  expect(bodyText(show("bash", "p"))).toMatch(/▏  1  ===/);
  expect(commandSteps("[[ x && y ]]; z")).toBeUndefined();
  fire("session_shutdown");
});

test("the remaining OMP 19.8 builtin tools fold as record cards or command items", () => {
  const { fire, show, toggle } = setup("en");
  const cards = [
    ["lsp", "LSP"],
    ["checkpoint", "Checkpoint"],
    ["rewind", "Rewind"],
    ["context_notes", "Context Notes"],
    ["new_context", "New Context"],
    ["security_scan", "Security Scan"],
    ["wait", "Wait"],
    ["memory_edit", "Memory Edit"],
    ["retain", "Retain"],
    ["recall", "Recall"],
    ["reflect", "Reflect"],
    ["learn", "Learn"],
    ["manage_skill", "Skills"],
    ["yield", "Yield"],
    ["think", "Think"],
  ];
  for (const [tool, name] of cards) {
    const extra = {
      args: { op: "sample-op" },
      result: { content: [{ type: "text", text: tool + " output" }] },
    };
    const view = () => show(tool, "id-" + tool, extra);
    const text = labelText(view());
    expect(text).toContain(name);
    expect(text).toContain("sample-op");
    expect(text).toContain("#N");
    expect(view().compact.rows).toBeUndefined();
    const ref = text.match(/#(N\d+)/)[1];
    toggle(ref);
    const open = bodyText(view());
    expect(open).toContain(tool + " output");
    expect(open).toContain("sample-op");
  }
  // Search-like and read-like tools ride in the existing command groups.
  fire("tool_execution_start", { toolCallId: "ag", toolName: "ast_grep", args: { pattern: "foo(" } });
  fire("tool_execution_end", { toolCallId: "ag", result: { text: "a.ts:1" } });
  const ag = show("ast_grep", "ag", { args: { pattern: "foo(" }, result: { text: "a.ts:1" } });
  expect(labelText(ag)).toContain("#1.1");
  expect(labelText(ag)).toContain("ast_grep");
  expect(labelText(ag)).toContain("foo(");
  expect(labelText(ag)).not.toContain("#N");
  fire("message_end", { message: { role: "assistant", content: [{ type: "text", text: "Next." }] } });
  fire("tool_execution_start", { toolCallId: "vr", toolName: "video_read", args: { path: "clip.mp4" } });
  fire("tool_execution_end", { toolCallId: "vr", result: { text: "frames" } });
  const vr = show("video_read", "vr", { args: { path: "clip.mp4" }, result: { text: "frames" } });
  expect(labelText(vr)).toContain("#2.1");
  expect(labelText(vr)).toContain("video_read");
  expect(labelText(vr)).toContain("clip.mp4");
  expect(labelText(vr)).not.toContain("#N");

  // Interactive ask and a running task keep their native cards.
  expect(show("ask", "ask1", { args: { questions: [] }, result: { content: [] } })).toBeUndefined();
  expect(show("task", "task-run", { args: { prompt: "work" }, isPartial: true })).toBeUndefined();
  fire("session_shutdown");
});


test("A long single command is not repeated below and offers Full command", () => {
  const { fire, show, toggle } = setup("en");
  const command =
    "curl -sS -X POST 'https://example.com/api/v1/very/long/endpoint' " +
    "-H 'Authorization: Bearer abcdefghijklmnopqrstuvwxyz' " +
    "-H 'Content-Type: application/json' --data '{\"alpha\":1}' --retry 3 --max-time 30 --verbose";
  fire("tool_execution_start", { toolCallId: "long", toolName: "bash", args: { command } });
  fire("tool_execution_end", { toolCallId: "long", result: { text: "line1\nline2" } });
  toggle("1.1");
  const body = () => bodyText(show("bash", "long"));
  expect(body()).not.toContain("$ curl");
  expect(body()).toContain("Full command");
  expect(body()).toContain("line1");
  toggle("1.1:cmd");
  const expanded = body();
  expect(expanded).toContain("Short command");
  expect(expanded).toContain("$ curl -sS -X POST");
  expect(expanded).toContain("--verbose");
  toggle("1.1:cmd");
  expect(body()).toContain("Full command");
  fire("session_shutdown");
});

test("Whitespace differences do not make the detail repeat a short command", () => {
  for (const command of ["echo    hi", "echo\thi", "  echo hi  "]) {
    const { fire, show, toggle } = setup("en");
    fire("tool_execution_start", { toolCallId: "ws", toolName: "bash", args: { command } });
    fire("tool_execution_end", { toolCallId: "ws", result: { text: "hi" } });
    toggle("1.1");
    const text = bodyText(show("bash", "ws"));
    expect(text).not.toContain("$ echo");
    expect(text).toContain("hi");
    fire("session_shutdown");
  }
});

test("read groups, edit calls and derived file-change blocks never surface beside the fold", async () => {
  const { fire, show, started } = setup("zh", {}, [], undefined, async () => ({ labels: true, dispose() {} }));
  await started;
  fire("agent_start");
  fire("message_end", {
    message: {
      role: "assistant",
      content: [{ type: "toolCall", id: "g1", name: "grep", arguments: { pattern: "x", path: "a" } }],
    },
  });
  // A streaming read the extension has not seen yet keeps our running look,
  // never OMP's native read row.
  const draft = show("read", "r1", { args: { path: "a.ts:1-5" }, isPartial: true });
  expect(draft).not.toBe("compact");
  expect(draft.compact.label[0].look).toBeTruthy();
  // OMP can ask for the read group (or a file-change block) with its result
  // before the call's events reach us: hide it instead of drawing it natively.
  const result = { content: [{ type: "text", text: "x" }] };
  const blank = (view) => {
    expect(view).not.toBe("hidden");
    expect(view).not.toBe("compact");
    expect(view.compact.label[0].look.rows).toEqual([]);
  };
  blank(show("read", "r1", { args: { path: "a.ts:1-5" }, result, isPartial: false }));
  expect(show("edit", "e9", { args: { path: "b.ts" }, result })).toBe("hidden");
  // A bash call still running can emit derived file-change blocks before its
  // result reaches placeFileCards: they stay hidden as well.
  fire("tool_execution_start", { toolCallId: "b1", toolName: "bash", args: { command: "echo" } });
  expect(show("edit", "b1:change:0", { args: { path: "b.ts" }, result })).toBe("hidden");
  expect(show("changes", "b1:changes", { args: { path: "b.ts" }, result })).toBe("hidden");
  // Once the read is known and is not the first item of its group it stays
  // hidden; the fold group's own rows already list it.
  fire("message_end", {
    message: {
      role: "assistant",
      content: [{ type: "toolCall", id: "r1", name: "read", arguments: { path: "a.ts:1-5" } }],
    },
  });
  fire("tool_execution_start", { toolCallId: "r1", toolName: "read", args: { path: "a.ts:1-5" } });
  fire("tool_execution_end", { toolCallId: "r1", result });
  blank(show("read", "r1", { args: { path: "a.ts:1-5" }, result, isPartial: false }));
  fire("session_shutdown");
});

test("a streaming read never switches to OMP's hidden presentation", async () => {
  const { fire, show, started } = setup("zh", {}, [], undefined, async () => ({ labels: true, dispose() {} }));
  await started;
  fire("agent_start");
  fire("tool_execution_start", { toolCallId: "b1", toolName: "bash", args: { command: "echo" } });
  // The read joins the active fold group immediately as a zero-row blankRead
  // presentation (never "hidden"), while the group's own live look already
  // displays it.
  const draft = show("read", "r1", { args: { path: "a.ts:1-5" }, isPartial: true });
  expect(draft).not.toBe("hidden");
  expect(draft).not.toBe("compact");
  expect(draft.compact.label[0].look.rows).toEqual([]);
  const liveGroupLook = show("bash", "b1").compact.label[0].look;
  expect(liveGroupLook.live).toBe(true);
  expect(liveGroupLook.rows.map((r) => r.spans.map((s) => s.t).join("")).join("\n")).toContain("a.ts:1-5");
  // ...then joins the fold group as a non-first item. OMP's read-group block
  // paints a native `• Read path` row when an entry moves from a compact label
  // to `hidden`, so the row must stay a zero-row compact presentation instead.
  fire("message_end", {
    message: {
      role: "assistant",
      content: [
        { type: "toolCall", id: "b1", name: "bash", arguments: { command: "echo" } },
        { type: "toolCall", id: "r1", name: "read", arguments: { path: "a.ts:1-5" } },
      ],
    },
  });
  const result = { content: [{ type: "text", text: "x" }] };
  fire("tool_execution_end", { toolCallId: "r1", result });
  const view = show("read", "r1", { args: { path: "a.ts:1-5" }, result, isPartial: false });
  expect(view).not.toBe("hidden");
  expect(view.compact.label[0].look.rows).toEqual([]);
  fire("session_shutdown");
});

test("a read that owns its fold group paints the fold look, not a native read row", async () => {
  const { fire, show, started } = setup("zh", {}, [], undefined, async () => ({ labels: true, dispose() {} }));
  await started;
  fire("agent_start");
  fire("message_end", {
    message: {
      role: "assistant",
      content: [{ type: "toolCall", id: "r2", name: "read", arguments: { path: "a.ts:1-5" } }],
    },
  });
  const result = { content: [{ type: "text", text: "x" }] };
  const view = show("read", "r2", { args: { path: "a.ts:1-5" }, result, isPartial: false });
  expect(view.compact.label[0].look).toBeTruthy();
  const text = view.compact.label[0].look.rows.map((row) => row.spans.map((s) => s.t).join("")).join("\n");
  expect(text).toContain("a.ts:1-5");
  fire("session_shutdown");
});

test("a reloaded presenter hides unknown blocks until session_start rebuilds the calls", () => {
  let draw;
  const events = new Map();
  installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      getAllTools: () => [],
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
    },
    "en"
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: { refreshTranscript: () => {} },
  };
  const result = { content: [{ type: "text", text: "x" }] };
  // Registered but not loaded yet: never let the native read row flash.
  const read = draw({ type: "toolCall", id: "r1", toolName: "read", args: { path: "a.ts:1-5" }, result, isPartial: false });
  expect(read).not.toBe("compact");
  expect(read.compact.label[0].look.rows).toEqual([]);
  expect(draw({ type: "toolCall", id: "b1", toolName: "bash", args: { command: "echo" }, result, isPartial: false })).toBe("hidden");
  events.get("session_start")({}, ctx);
  expect(draw({ type: "toolCall", id: "r1", toolName: "read", args: { path: "a.ts:1-5" }, result, isPartial: false })).toBe("compact");
  events.get("session_shutdown")();
});

test("without look painters an unknown call keeps the native compact fallback", () => {
  const { fire, show } = setup("en");
  fire("agent_start");
  expect(show("read", "r9", { args: { path: "a.ts:1-5" }, result: { content: [{ type: "text", text: "x" }] }, isPartial: false })).toBe("compact");
  fire("session_shutdown");
});

test("rebuilding a session refreshes folded call ids so stale native rows are re-evaluated", () => {
  const events = new Map();
  let draw;
  const refreshed = [];
  installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      getAllTools: () => [],
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
    },
    "en"
  );
  const branch = [
    {
      type: "message",
      message: {
        role: "assistant",
        content: [{ type: "toolCall", id: "r1", name: "read", arguments: { path: "a.ts:1-5" } }],
      },
    },
    {
      type: "message",
      message: { role: "toolResult", toolCallId: "r1", toolName: "read", content: [{ type: "text", text: "x" }] },
    },
  ];
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => branch },
    ui: { refreshTranscript: (ids) => refreshed.push(...ids) },
  };
  const fire = (name, ev = {}) => events.get(name)(ev, ctx);
  fire("session_start");
  refreshed.length = 0;
  fire("session_switch");
  expect(refreshed).toContain("r1");
  expect(draw({ type: "toolCall", id: "r1", toolName: "read", args: { path: "a.ts:1-5" } })).toBeTruthy();
  fire("session_shutdown");
});

test("A wrapped command head never exceeds its cap", () => {
  const { fire, show, toggle } = setup("en");
  const command = Array.from({ length: 3 }, (_, i) => "run" + i + " " + "x".repeat(90)).join("; ");
  fire("tool_execution_start", { toolCallId: "cap", toolName: "bash", args: { command } });
  fire("tool_execution_end", { toolCallId: "cap", result: { text: "done" } });
  toggle("1.1");
  const rows = show("bash", "cap").compact.rows.map((r) => r.map((p) => p.t).join(""));
  const head = rows
    .slice(0, rows.findIndex((r) => r.includes("done") && r.includes("▏")));
  const cap = (process.stdout.rows || 26) < 30 ? 3 : 4;
  expect(head.length).toBeLessThanOrEqual(cap);
  expect(head.at(-1)).toContain("Full command");
  fire("session_shutdown");
});

test("single-pass load triggers refreshTranscript once and preserves historical IRC suppression", async () => {
  const events = new Map();
  const refreshCalls = [];
  const sent = [];
  const oldTs = Date.now() - 20_000;
  const branch = [
    {
      type: "message",
      message: {
        role: "assistant",
        content: [
          { type: "toolCall", id: "c1", name: "bash", arguments: { command: "echo 1" } },
          { type: "toolCall", id: "c2", name: "bash", arguments: { command: "echo 2" } },
        ],
      },
    },
    { type: "message", message: { role: "toolResult", toolCallId: "c1", toolName: "bash", content: [{ type: "text", text: "1" }] } },
    { type: "message", message: { role: "toolResult", toolCallId: "c2", toolName: "bash", content: [{ type: "text", text: "2" }] } },
    {
      type: "custom_message",
      id: "irc-hist-1",
      customType: "irc:incoming",
      display: true,
      content: "raw",
      details: { id: "m1", from: "Buddy", message: "hello", ts: oldTs },
      timestamp: new Date(oldTs).toISOString(),
    },
    {
      type: "message",
      message: { role: "assistant", content: [{ type: "toolCall", id: "c3", name: "read", arguments: { path: "a.ts" } }] },
    },
    { type: "message", message: { role: "toolResult", toolCallId: "c3", toolName: "read", content: [{ type: "text", text: "ok" }] } },
  ];
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    isIdle: () => true,
    sessionManager: { getBranch: () => branch, getSessionId: () => "sid" },
    ui: { refreshTranscript: (ids) => refreshCalls.push(ids), setWidget() {} },
  };
  installFolds(
    {
      on: (name, fn) => events.set(name, fn),
      getAllTools: () => [],
      registerTranscriptPresenter: () => {},
      sendMessage: (msg) => sent.push(msg),
    },
    "en",
    async () => {},
    async () => undefined,
    async () => () => {},
  );
  events.get("session_start")({}, ctx);
  expect(refreshCalls).toHaveLength(1);
  expect(refreshCalls[0]).toEqual(expect.arrayContaining(["c1", "c2", "c3"]));
  // Wait past the 20ms refresh debounce timer to confirm no duplicate delayed batch fired.
  await new Promise((resolve) => setTimeout(resolve, 45));
  expect(refreshCalls).toHaveLength(1);
  // Historical IRC message recorded during the single pass must not emit a duplicate twin.
  expect(sent).toHaveLength(0);
  events.get("session_shutdown")({}, ctx);
});

test("large command details window their output and materialize copy on demand", async () => {
  const saved = appearance.detailRows;
  const copied = [];
  const { fire, show, toggle } = setup("en", {}, [], (text) => copied.push(text));
  try {
    appearance.detailRows = 4;
    const lines = Array.from({ length: 6000 }, (_, i) => "row " + i + " payload");
    fire("tool_execution_start", { toolCallId: "big", toolName: "bash", args: { command: "echo big" } });
    fire("tool_execution_end", { toolCallId: "big", result: { content: [{ type: "text", text: lines.join("\n") }] } });
    toggle("1.1");
    const body = () => bodyText(show("bash", "big"));
    const first = body();
    expect(first).toContain("row 0 payload");
    expect(first).not.toContain("row 5000 payload");
    expect(first).toContain("1–4/6000");
    expect(first).toContain("5996 more ↓");
    toggle("1.1:down99");
    expect(body()).toContain("row 99 payload");
    expect(body()).not.toContain("row 0 payload");
    expect(body()).toContain("100–103/6000");
    for (let i = 0; i < 62; i++) toggle("1.1:down99");
    const end = body();
    expect(end).toContain("row 5999 payload");
    expect(end).toContain("5997–6000/6000");
    expect(end).not.toContain("more ↓");
    // The window cache was filled before copy; plain text is still the whole preview.
    await toggle("1.1:copy");
    expect(copied).toEqual([["$ echo big", ...lines].join(EOL)]);
    expect(body()).toContain("row 5999 payload");
  } finally {
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("large MCP results page lazily and copy their complete formatted output", async () => {
  const saved = appearance.detailRows;
  const copied = [];
  const name = "mcp__fixture__dump";
  const { fire, show, toggle } = setup("en", {}, [{ name, mcpServerName: "fixture", mcpToolName: "dump" }], (text) => copied.push(text));
  try {
    appearance.detailRows = 6;
    const text = JSON.stringify(Array.from({ length: 1500 }, (_, i) => ({ i, v: "value " + i })), null, 2);
    fire("tool_execution_start", { toolCallId: "m", toolName: name, args: { query: "wide" } });
    fire("tool_execution_end", { toolCallId: "m", result: { content: [{ type: "text", text }] } });
    toggle("1.1");
    const body = () => bodyText(show(name, "m"));
    expect(body()).toContain("── Parameters · 1");
    expect(body()).toContain("query  \"wide\"");
    expect(body()).toContain("── Result");
    expect(body()).toContain('"i": 0,');
    expect(body()).not.toContain('"i": 1499');
    toggle("1.1:down99");
    expect(body()).not.toContain('"i": 0,');
    toggle("1.1:down99");
    expect(body()).toContain('"i":');
    await toggle("1.1:copy");
    const formatted = JSON.stringify(JSON.parse(text), null, 2);
    expect(copied).toEqual([["── Parameters · 1", 'query  "wide"', "── Result", ...formatted.split("\n")].join(EOL)]);
  } finally {
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("a failed large command seeks to its last error and windows it", () => {
  const saved = appearance.detailRows;
  const { fire, show, toggle } = setup("en");
  try {
    appearance.detailRows = 6;
    const lines = Array.from({ length: 5000 }, (_, i) => (i === 4100 ? "Error: exploded here" : "line " + i));
    fire("tool_execution_start", { toolCallId: "e", toolName: "bash", args: { command: "run-check" } });
    fire("tool_execution_end", { toolCallId: "e", isError: true, result: { content: [{ type: "text", text: lines.join("\n") }] } });
    toggle("1.1");
    const body = bodyText(show("bash", "e"));
    expect(body).toContain("Error: exploded here");
    expect(body).toContain("line 4096");
    expect(body).not.toContain("line 0\n");
    expect(body).toContain("4097–4102/5000");
  } finally {
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("clipped detail previews keep their limit and copy only shown rows", async () => {
  const saved = appearance.detailRows;
  const copied = [];
  const { fire, show, toggle } = setup("en", {}, [], (text) => copied.push(text));
  try {
    appearance.detailRows = 6;
    const lines = Array.from({ length: 31000 }, (_, i) => "row " + i);
    fire("tool_execution_start", { toolCallId: "c", toolName: "bash", args: { command: "big-cat" } });
    fire("tool_execution_end", { toolCallId: "c", result: { content: [{ type: "text", text: lines.join("\n") }] } });
    toggle("1.1");
    const body = () => bodyText(show("bash", "c"));
    expect(body()).toContain("Copy preview");
    for (let i = 0; i < 310; i++) toggle("1.1:down99");
    const end = body();
    expect(end).toContain("row 29999");
    expect(end).not.toContain("row 30000");
    expect(end).toContain(appearance.nativeHint);
    await toggle("1.1:copy");
    const out = copied[0].split(EOL);
    expect(out).toHaveLength(30001);
    expect(out[0]).toBe("$ big-cat");
    expect(out[1]).toBe("row 0");
    expect(out.at(-1)).toBe("row 29999");
  } finally {
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("a one-megabyte preview clips at the character budget and copies only that prefix", async () => {
  const copied = [];
  const { fire, show, toggle } = setup("en", {}, [], (text) => copied.push(text));
  try {
    fire("tool_execution_start", { toolCallId: "m", toolName: "bash", args: { command: "huge" } });
    fire("tool_execution_end", { toolCallId: "m", result: { content: [{ type: "text", text: "a".repeat(1024 * 1024 + 512) }] } });
    toggle("1.1");
    const body = bodyText(show("bash", "m"));
    expect(body).toContain("Copy preview");
    expect(body).toMatch(/\d+–\d+\/\d+/);
    await toggle("1.1:copy");
    expect(copied).toEqual(["$ huge" + EOL + "a".repeat(1024 * 1024 - "$ huge".length)]);
  } finally {
    fire("session_shutdown");
  }
});

test("large detail windows follow full-command toggles, replay and session reload", () => {
  const saved = appearance.detailRows;
  const { fire, show, toggle } = setup("en");
  try {
    appearance.detailRows = 4;
    const lines = Array.from({ length: 2000 }, (_, i) => "out " + i + " " + "x".repeat(15));
    fire("tool_execution_start", { toolCallId: "r", toolName: "bash", args: { command: "echo first" } });
    fire("tool_execution_end", { toolCallId: "r", result: { content: [{ type: "text", text: lines.join("\n") }] } });
    toggle("1.1");
    toggle("1.1:down99");
    toggle("1.1:down99");
    expect(bodyText(show("bash", "r"))).toContain("out 198 ");
    toggle("1.1:cmd");
    const full = bodyText(show("bash", "r"));
    expect(full).toContain("Short command");
    expect(full).toContain("$ echo first");
    expect(full).toContain("out 0 ");
    toggle("1.1:cmd");
    const restored = bodyText(show("bash", "r"));
    expect(restored).toContain("out 198 ");
    expect(restored).not.toContain("Short command");
    fire("agent_start");
    fire("tool_execution_start", { toolCallId: "r", toolName: "bash", args: { command: "echo second" } });
    expect(bodyText(show("bash", "r"))).not.toContain("out 198 ");
    fire("tool_execution_end", { toolCallId: "r", result: { content: [{ type: "text", text: "fresh\nline" }] } });
    const replayed = bodyText(show("bash", "r"));
    expect(replayed).toContain("fresh");
    expect(replayed).not.toContain("out 198 ");
  } finally {
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("restored large tool results rebuild detail windows lazily", () => {
  const saved = appearance.detailRows;
  const lines = Array.from({ length: 600 }, (_, i) => "hist " + i + " payload");
  const branch = [
    { type: "message", message: { role: "assistant", content: [{ type: "toolCall", id: "h", name: "bash", arguments: { command: "echo hist" } }] } },
    { type: "message", message: { role: "toolResult", toolCallId: "h", toolName: "bash", content: [{ type: "text", text: lines.join("\n") }] } },
  ];
  const { fire, show, toggle } = setup("en", { getBranch: () => branch });
  try {
    appearance.detailRows = 4;
    toggle("1.1");
    expect(bodyText(show("bash", "h"))).toContain("hist 0 payload");
    toggle("1.1:down99");
    expect(bodyText(show("bash", "h"))).toContain("hist 99 payload");
    fire("session_switch");
    expect(show("bash", "h").compact.rows).toBeUndefined();
    toggle("1.1");
    expect(bodyText(show("bash", "h"))).toContain("hist 0 payload");
    toggle("1.1:down99");
    expect(bodyText(show("bash", "h"))).toContain("hist 99 payload");
  } finally {
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("resizing rebuilds large detail windows at the same offset", () => {
  const saved = appearance.detailRows;
  const columnDescriptor = Object.getOwnPropertyDescriptor(process.stdout, "columns");
  const { fire, show, toggle } = setup("en");
  const setColumns = (value) => Object.defineProperty(process.stdout, "columns", { value, configurable: true, writable: true });
  try {
    appearance.detailRows = 4;
    const lines = Array.from({ length: 200 }, (_, i) => "long-" + i + " " + "x".repeat(100));
    fire("tool_execution_start", { toolCallId: "w", toolName: "bash", args: { command: "rows" } });
    fire("tool_execution_end", { toolCallId: "w", result: { content: [{ type: "text", text: lines.join("\n") }] } });
    setColumns(120);
    toggle("1.1");
    expect(bodyText(show("bash", "w"))).toContain("1–4/200");
    toggle("1.1:down10");
    expect(bodyText(show("bash", "w"))).toContain("long-10");
    expect(bodyText(show("bash", "w"))).toContain("11–14/200");
    setColumns(40);
    const narrow = bodyText(show("bash", "w"));
    expect(narrow).toContain("↑ 10");
    expect(narrow).toContain("786 ↓");
    expect(narrow).not.toContain("long-10");
    setColumns(120);
    const wide = bodyText(show("bash", "w"));
    expect(wide).toContain("11–14/200");
    expect(wide).toContain("long-10");
  } finally {
    if (columnDescriptor) Object.defineProperty(process.stdout, "columns", columnDescriptor);
    else delete process.stdout.columns;
    appearance.detailRows = saved;
    fire("session_shutdown");
  }
});

test("image read results fold into the group in order and keep a media hint in detail", () => {
  const { fire, show, toggle } = setup("en");
  const imageResult = (data) => ({
    content: [
      { type: "text", text: "Read image file [image/png]" },
      { type: "image", data, mimeType: "image/png" },
    ],
    details: { mediaPath: "frame.png" },
  });
  fire("tool_execution_start", { toolCallId: "r1", toolName: "read", args: { path: "frame1.png" } });
  fire("tool_execution_end", { toolCallId: "r1", result: imageResult("AAAA") });
  fire("tool_execution_start", { toolCallId: "r2", toolName: "read", args: { path: "frame2.png" } });
  fire("tool_execution_end", { toolCallId: "r2", result: imageResult("BBBB") });
  const collapsed = show("read", "r1");
  expect(labelText(collapsed)).toContain("#1");
  toggle(1);
  const open = bodyText(show("read", "r1"));
  expect(open.indexOf("frame1.png")).toBeLessThan(open.indexOf("frame2.png"));
  toggle("1.1");
  const detail = bodyText(show("read", "r1"));
  expect(detail).toContain("Read image file [image/png]");
  expect(detail).toContain("[image] · " + appearance.nativeHint);
  expect(detail).not.toContain("AAAA");
  fire("session_shutdown");
});
