import { expect, test } from "bun:test";
import { EOL } from "node:os";
import { installFolds } from "../src/omp-tabs-folds.ts";
import { paintRows } from "../src/omp-tabs-look.ts";

const text = (text) => ({ type: "text", text });
const theme = { fg: (_, s) => s, style: (_, s) => s };
const tool = (name, source) => ({ name, sourceInfo: { source } });
async function setup({ lang = "zh", tools = [], branch = [], labels = true } = {}) {
  const events = new Map(),
    copied = [];
  let draw;
  const toggle = installFolds(
    {
      getAllTools: () => tools,
      registerTranscriptPresenter: (fn) => {
        draw = fn;
      },
      on: (k, fn) => events.set(k, fn),
    },
    lang,
    (value) => copied.push(value),
    async () => ({ labels, dispose() {} })
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => branch.map((message) => ({ type: "message", message })) },
    ui: { refreshTranscript() {} },
  };
  const fire = (k, ev = {}) => events.get(k)(ev, ctx);
  const start = (id, toolName, args) => fire("tool_execution_start", { toolName, toolCallId: id, args });
  const end = (id, result, isError = false) =>
    fire("tool_execution_end", {
      toolCallId: id,
      result: typeof result === "string" ? { content: [text(result)] } : result,
      isError,
    });
  const show = (id, toolName, extra = {}) => draw({ type: "toolCall", id, toolName, ...extra });
  const rows = (id, name, width = 128) => {
    const { label, rows } = show(id, name).compact;
    if (labels) return paintRows(label[0].look, width, theme, () => 0).map((r) => Bun.stripANSI(r).trimEnd());
    return [label, ...(rows ?? [])].map((r) => r.map((p) => p.t).join(""));
  };
  await fire("session_start");
  return { start, end, show, rows, fire, copied, toggle, stop: () => fire("session_shutdown") };
}

test("admin_run shares a group with bash, strips the header only for display and preserves the raw receipt", async () => {
  const s = await setup();
  const out = "exit code 0 · 900ms · pwsh as Administrator\nRunning  AtlasSync";
  const command = "Get-Service AtlasSync";
  s.start("a", "bash", { command: "pwd" });
  s.end("a", "here");
  s.start("b", "admin_run", { command, timeout_sec: 120 });
  const rows = () => s.rows("a", "bash");
  expect(rows()[0]).toContain("正在运行 2 条命令");
  s.end("b", out);
  expect(rows()[2]).toContain("管理员  pwsh  Get-Service AtlasSync  #1.2 ▸");
  expect(rows()[3]).toContain("⎿ Running  AtlasSync");
  expect(rows().join(" ")).not.toMatch(/900ms|timeout_sec|exit code|as Administrator/);
  expect(s.show("b", "admin_run")).toBe("hidden");
  s.toggle("1.2");
  expect(rows()[2]).toContain("管理员  pwsh  900ms  #1.2 ▾");
  expect(rows()[3]).toContain("$ " + command);
  expect(rows().at(-1)).toContain("原始回执");
  await s.toggle("1.2:copy");
  expect(s.copied).toEqual(["$ " + command + EOL + out.replaceAll("\n", EOL)]);
  s.toggle("1.2:raw");
  expect(rows().join("\n")).toContain("as Administrator");
  s.toggle("1");
  expect(rows()).toHaveLength(1);
  expect(rows()[0]).toContain("含管理员请求");
  s.toggle("1");
  expect(rows().join(" ")).not.toContain("as Administrator");
  s.stop();
});

test("status, exit code, timeout and cleanup take precedence over the happy path", async () => {
  for (const [raw, status, body] of [
    ["exit code 1 · 800ms · bash as root\nerror: example", "失败", "退出码 1"],
    ["timed out after 2m0s\npartial", "超时", "partial"],
    ["cancelled", "已取消", "原始回执"],
    ["The user denied this request. Do not repeat it unchanged.", "已拒绝", "未执行"],
    [
      "exit code 0 · 1.2s · pwsh as Administrator · cleanup not confirmed: pipe open\nOK",
      "清理未确认",
      "pipe open",
    ],
    ["unrecognized error from a future broker", "失败", "unrecognized error"],
  ]) {
    const s = await setup();
    s.start("a", "admin_run", { command: "echo example", i: "检查服务" });
    s.end("a", raw, raw.startsWith("unrecognized"));
    const rows = () => s.rows("a", "admin_run");
    expect(rows()[0]).toContain(status);
    expect(rows()[0]).toContain("检查服务");
    s.toggle("1.1");
    expect(rows().join(" ")).toContain(body);
    const look = s.show("a", "admin_run").compact.label[0].look;
    expect(look.rows[0].dot).toBe("fail");
    expect(look.rows.at(-1).spans[0].s).toBe("error");
    s.stop();
  }
});

test("a silent success has no bogus output and a presenter result works without an end event", async () => {
  const s = await setup({ lang: "en" });
  s.start("a", "admin_run", { command: "true" });
  const block = s.show("a", "admin_run", { result: { content: [text("exit code 0 · 1.2s · bash as root")] } });
  expect(block.compact.label[0].look.rows).toHaveLength(1);
  expect(s.rows("a", "admin_run")[0]).toContain("Admin  bash  true  1.2s");
  s.toggle("1.1");
  expect(s.rows("a", "admin_run").join(" ")).not.toContain("no text output");
  s.stop();
});

test("short terminal names follow call order, ownership, Ctrl+C and exit notes", async () => {
  const s = await setup();
  s.start("a", "shell_open", { shell: "pwsh", admin: true });
  s.start("b", "shell_open", { shell: "cmd" });
  s.end("b", "Terminal ffffffff started: cmd\nprompt");
  s.end("a", "Administrator terminal abcdef01 started: pwsh\nready");
  s.start("c", "shell_send", { id: "#abcdef01", ctrl_c: true });
  s.end("c", "(no new output)\n[still running after 3s; call shell_read for more output]");
  s.start("d", "shell_read", { id: "ffffffff" });
  s.end("d", "data\n[session ffffffff exited with code 7]");
  s.start("e", "shell_close", { id: "abcdef01" });
  s.end("e", "Administrator terminal abcdef01 closed");
  const rows = () => s.rows("a", "shell_open").join("\n");
  expect(rows()).toContain("2 个终端 · 5 次操作");
  expect(rows()).toContain("管理员  T1  打开终端");
  expect(rows()).toContain("● T2  打开终端");
  expect(rows()).toContain("管理员  T1  输入  Ctrl+C");
  expect(rows()).toContain("等待 3s 后仍在运行");
  expect(rows()).toContain("T2  读取终端  1 行新输出  退出码 7");
  expect(rows()).toContain("管理员  T1  关闭终端");
  expect(rows()).not.toMatch(/abcdef01|ffffffff|still running/);
  s.toggle("1.5");
  expect(rows()).toContain("shell_close · 管理员 · abcdef01");
  s.stop();
});

test("shell_send input and echo are opt-in, including fallback labels, copying and re-opening", async () => {
  for (const labels of [true, false]) {
    const s = await setup({ labels });
    const secret = "CANARY🔑";
    s.start("a", "shell_send", { id: "aaaa1234", input: secret, enter: false });
    s.end("a", "PS> " + secret + "\nreceived");
    const view = () => s.rows("a", "shell_send").join(" ");
    expect(view()).toContain("7 个字符");
    expect(view()).not.toContain("↵");
    s.toggle("1.1");
    expect(view()).toContain("显示输入");
    expect(JSON.stringify(s.show("a", "shell_send"))).not.toContain(secret);
    await s.toggle("1.1:copy");
    expect(s.copied).toEqual([]);
    s.toggle("1.1:input");
    expect(view()).toContain(secret);
    expect(view()).toContain("隐藏输入");
    await s.toggle("1.1:copy");
    expect(s.copied).toEqual([secret]);
    s.toggle("1.1");
    s.toggle("1.1");
    expect(view()).not.toContain(secret);
    s.stop();
  }
});

test("replay rebuilds terminal identity and resetting a conversation forgets it", async () => {
  const branch = [
    {
      role: "assistant",
      content: [{ type: "toolCall", id: "a", name: "shell_open", arguments: { shell: "bash" } }],
    },
    { role: "toolResult", toolCallId: "a", content: [text("Root terminal aabbccdd started: bash\n$")] },
    {
      role: "assistant",
      content: [
        text("Next step"),
        { type: "toolCall", id: "b", name: "shell_read", arguments: { id: "aabbccdd" } },
      ],
    },
    { role: "toolResult", toolCallId: "b", content: [text("hello")] },
  ];
  const s = await setup({ branch, lang: "en" });
  expect(s.rows("b", "shell_read")[0]).toContain("Admin  T1  Read terminal");
  s.fire("session_switch");
  expect(s.rows("b", "shell_read")[0]).toContain("Admin  T1  Read terminal");
  branch.length = 0;
  s.fire("session_clear");
  s.start("new", "shell_read", { id: "aabbccdd" });
  expect(s.rows("new", "shell_read")[0]).toContain("T1  Read terminal");
  expect(s.rows("new", "shell_read")[0]).not.toContain("Admin");
  s.stop();
});

test("only registry extensions use the generic renderer, beside MCP and built-ins", async () => {
  const tools = [
    tool("project_info", "extension"),
    tool("other_builtin", "builtin"),
    tool("sdk_tool", "sdk"),
    tool("ask", "extension"),
  ];
  const s = await setup({ tools });
  for (const name of ["other_builtin", "sdk_tool", "ask", "unknown"]) {
    s.start(name, name, {});
    expect(s.show(name, name)).toBeUndefined();
  }
  s.start("a", "project_info", { flags: { enabled: false, limit: 0 }, path: "." });
  s.end("a", { details: { structuredContent: { ok: true } } });
  s.start("b", "mcp__files__stat", { path: "." });
  s.end("b", "stat");
  const view = () => s.rows("a", "project_info").join("\n");
  expect(view()).toContain("调用 1 次扩展工具，调用 1 次 MCP 工具");
  expect(view()).toContain("project_info  扩展 · 2 个参数");
  expect(view()).toContain("files › stat  MCP · 1 个参数");
  s.toggle("1.1");
  expect(view()).toContain("enabled  false");
  expect(view()).toContain("limit  0");
  expect(view()).toContain('"ok": true');
  s.stop();
});

test("a privileged step above the live window keeps its warning and a narrow title keeps its reference", async () => {
  const s = await setup();
  s.start("admin", "admin_run", { command: "whoami" });
  s.end("admin", "exit code 0 · 1s · pwsh as Administrator");
  for (let i = 0; i < 8; i++) {
    s.start("other" + i, "bash", { command: "echo ok" });
    s.end("other" + i, "ok");
  }
  const rows = s.rows("admin", "admin_run", 42);
  expect(rows[0]).toContain("含管理员请求");
  expect(rows[0]).toEndWith("#1 ▾");
  expect(rows.join(" ")).not.toContain("whoami");
  s.stop();
});

test("collapsing a group hides the input even when its details reopen automatically", async () => {
  const s = await setup();
  s.start("a", "shell_open", { shell: "cmd" });
  s.end("a", "Terminal abcdef00 started: cmd");
  s.start("b", "shell_send", { id: "abcdef00", input: "marker" });
  s.end("b", "echoed-marker");
  s.toggle("1.2");
  s.toggle("1.2:input");
  expect(s.rows("a", "shell_open").join(" ")).toContain("echoed-marker");
  s.toggle("1");
  s.toggle("1");
  const view = s.rows("a", "shell_open").join(" ");
  expect(view).not.toContain("marker");
  expect(view).toContain("显示输入");
  s.stop();
});

test("shell_query and shell_watch bind to terminal short names and show concise labels", async () => {
  const s = await setup();
  s.start("a", "shell_open", { command: "gdb" });
  s.end("a", "Terminal abcdef00 started: gdb");
  s.start("b", "shell_query", { id: "abcdef00", mode: "search", pattern: "Breakpoint" });
  s.end("b", "1 match(es) for \"Breakpoint\"\n> L5: Breakpoint 1");
  s.start("c", "shell_watch", { id: "abcdef00", action: "add", label: "bp", pattern: "Breakpoint", wake: "passive" });
  s.end("c", "Watch w1 added on abcdef00 (bp): Breakpoint");
  const rows = s.rows("a", "shell_open").join("\n");
  expect(rows).toContain("T1  检索终端流  search · Breakpoint");
  expect(rows).toContain("T1  监控终端流  add · bp · passive");
  s.toggle("1.2");
  expect(s.rows("a", "shell_open").join("\n")).toContain("search · Breakpoint");
  s.stop();
});

test("shell_send keys and paste stay concise, and paste input stays hidden until revealed", async () => {
  const s = await setup();
  s.start("a", "shell_open", { command: "omp-tabs" });
  s.end("a", "Terminal abcdef00 started: omp-tabs");
  s.start("b", "shell_send", { id: "abcdef00", keys: ["Down", "Tab"] });
  s.end("b", "(no new output)");
  s.start("c", "shell_send", { id: "abcdef00", paste: "line1\nCANARY", enter: false });
  s.end("c", "pasted");
  const view = () => s.rows("a", "shell_open").join(" ");
  expect(view()).toContain("T1  输入  Down Tab");
  expect(view()).toContain("粘贴 12 个字符");
  expect(view()).not.toContain("CANARY");
  s.toggle("1.2");
  expect(view()).not.toContain("显示输入");
  s.toggle("1.2");
  s.toggle("1.3");
  expect(view()).toContain("显示输入");
  s.toggle("1.3:input");
  expect(view()).toContain("CANARY");
  await s.toggle("1.3:copy");
  expect(s.copied).toEqual(["line1" + EOL + "CANARY"]);
  s.stop();
});

test("shell_resize and shell_query screen bind to terminal short names", async () => {
  const s = await setup();
  s.start("a", "shell_open", { command: "omp-tabs" });
  s.end("a", "Terminal abcdef00 started: omp-tabs");
  s.start("b", "shell_resize", { id: "abcdef00", cols: 120, rows: 36 });
  s.end("b", "Terminal abcdef00 resized to 120x36");
  s.start("c", "shell_query", { id: "abcdef00", mode: "screen" });
  s.end("c", "[screen 120x36 · alt-screen · cursor row 2 col 1]\nhello");
  const rows = () => s.rows("a", "shell_open").join("\n");
  expect(rows()).toContain("T1  调整终端大小  120x36");
  expect(rows()).toContain("T1  检索终端流  screen");
  s.toggle("1.2");
  const view = s.rows("a", "shell_open").join(" ");
  expect(view).toContain("已调整为 120x36");
  expect(view).not.toContain("resized to 120x36");
  s.stop();
});

test("shell_query and shell_watch labels strip control characters from raw args", async () => {
  const s = await setup();
  s.start("a", "shell_open", { command: "gdb" });
  s.end("a", "Terminal abcdef00 started: gdb");
  s.start("b", "shell_query", {
    id: "abcdef00",
    mode: "\x1b[2J\x1b[31mRED\x07",
    from_line: "5\x1b[1A",
    to_line: "9\nFAKE",
    pattern: "x",
  });
  s.end("b", "no matches");
  s.start("c", "shell_watch", { id: "abcdef00", action: "add\nFAKE ROW", pattern: "x" });
  s.end("c", "Watch w1 added");
  const out = s.rows("a", "shell_open").join("\n");
  expect(out).not.toMatch(/\x1b|\x07/);
  expect(out).not.toContain("\nFAKE ROW");
  expect(out).toContain("RED · x");
  expect(out).toContain("add FAKE ROW");
  s.stop();
});
