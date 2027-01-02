import { test, expect } from "bun:test";
import { groupLook, installFolds } from "../src/omp-tabs-folds.ts";
import { appearance, cut, elapsed, paintLabel, paintRows, paintShine } from "../src/omp-tabs-look.ts";
import { workRow } from "../src/omp-tabs-progress.ts";

const theme = {
  dark: true,
  depth: "truecolor",
  hex: (token) => ({ accent: "#3399ff", success: "#33cc66", error: "#ff5555", muted: "#888888", dim: "#555555", text: "#dddddd" })[token],
  fg: (token, text) => `\x1b[36m${text}\x1b[39m`,
  style: (tokens, text) => `\x1b[35m${text}\x1b[39m`,
};
const plain = (rows) => rows.map((r) => Bun.stripANSI(r).trimEnd());
test("cut and paintRows clip long ASCII spans without scanning their full width", () => {
  expect(cut("a".repeat(5000), 10)).toBe("aaaaaaaaa…");
  expect(cut("cmd " + "x".repeat(5000), 8)).toBe("cmd xxx…");
  expect(cut(" ".repeat(5000), 10)).toBe("…");
  expect(cut("中文".repeat(100), 5)).toBe("中文…");
  const [line] = paintRows(
    { rows: [{ spans: [{ t: "cmd " + "a".repeat(5000), c: "text", give: 2 }, { t: "  +1", c: "success" }] }] },
    40,
    theme,
    () => 0,
    0,
    "subtle"
  );
  expect(Bun.stringWidth(line)).toBeLessThanOrEqual(40);
  expect(plain([line])[0]).toContain("…");
  // Long CJK spans still truncate on grapheme boundaries within the row.
  const [wide] = paintRows(
    { rows: [{ spans: [{ t: "命令" + "字".repeat(2500), c: "text", give: 2 }] }] },
    40,
    theme,
    () => 0,
    0,
    "subtle"
  );
  expect(Bun.stringWidth(wide)).toBeLessThanOrEqual(40);
});
const draw = (look, { width = 100, at = 0, wall = 10_000 } = {}) => {
  let ticks = 0;
  const rows = paintRows(look, width, theme, () => (ticks++, at), wall);
  return { rows, ticks };
};

function setup(lang = "zh", history = [], options = {}) {
  const events = new Map();
  const refreshed = [];
  let present;
  const toggle = installFolds(
    { on: (name, fn) => events.set(name, fn), registerTranscriptPresenter: (fn) => (present = fn) },
    lang,
    undefined,
    async () => ({ labels: true, dispose() {} }),
    undefined, options
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => history.map((message) => ({ type: "message", message })) },
    ui: { refreshTranscript: (ids) => refreshed.push(...ids) },
  };
  const fire = (name, ev = {}) => events.get(name)(ev, ctx);
  const ask = (id, extra = {}) => present({ type: "toolCall", toolName: "bash", id, ...extra });
  const look = (id, extra = {}) => ask(id, extra).compact?.label[0].look;
  return {
    fire,
    toggle,
    ask,
    present,
    look,
    refreshed,
    text: (id, opts) => plain(draw(look(id), opts).rows),
    start: (id, args = {}, name = "bash") =>
      fire("tool_execution_start", { toolCallId: id, toolName: name, args: { command: "echo " + id, ...args } }),
    end: (id, text = "", isError = false) =>
      fire("tool_execution_end", { toolCallId: id, isError, result: { content: [{ type: "text", text }] } }),
    say: (delta, timestamp = 1) =>
      fire("message_update", { message: { role: "assistant", timestamp }, assistantMessageEvent: { type: "text_delta", delta } }),
  };
}

test("card index follows insertions, rejects stale requests and never exports tool content", async () => {
  let index;
  const s = setup("en", [], { publishIndex(value) { index = value; } });
  await s.fire("session_start");
  s.start("secret_a");
  s.start("secret_b");
  s.toggle.publishIndex();
  const initial = index;
  const slot = index.refs["1.2"];
  expect(slot).toBeGreaterThan(0);
  s.fire("tool_execution_end", {
    toolCallId: "secret_a",
    result: { details: { changes: [{ tool: "write", args: { path: "secret.txt", content: "secret" } }] } },
  });
  await Promise.resolve();
  expect(index.refs["1.3"]).toBe(slot);
  expect(index.refs["1.2"]).not.toBe(slot);
  expect(JSON.stringify(index)).not.toContain("secret");
  const prefix = "@" + initial.epoch + "/" + slot + "/";
  s.toggle(prefix + "1.2");
  expect(s.text("secret_a").join("\n")).toContain("#1.2 ▸");
  s.toggle(prefix + "1.3");
  expect(s.text("secret_a").join("\n")).toContain("#1.3 ▾");
  s.fire("session_switch");
  s.start("foo");
  s.start("bar");
  s.toggle.publishIndex();
  expect(index.epoch).not.toBe(initial.epoch);
  s.toggle("@" + initial.epoch + "/0/1");
  expect(s.text("foo")[0]).toContain("#1 ▾");
  s.toggle("1");
  expect(s.text("foo")[0]).toContain("#1 ▸");
  s.fire("session_shutdown");
});

test("the newest group opens by itself and turns into one line when the next words come", async () => {
  const s = setup();
  await s.fire("session_start");
  s.start("a", { i: "检查工具链" });
  s.end("a", "gcc\nbinutils\nmake\n\n[took 3.01s]");
  // One call is one row with the end of its output.
  expect(s.text("a")).toEqual(["● 检查工具链  echo a  #1.1 ▸", "  ⎿ binutils", "    make"]);
  s.start("b");
  s.end("b", "built");
  expect(s.text("a")).toEqual(["● 运行 2 条命令  #1 ▾", "  ├ ● 检查工具链  echo a  #1.1 ▸", "  └ ● echo b  #1.2 ▸", "      ⎿ built"]);
  expect(s.look("a").band).toBe(true);
  s.fire("message_end", { message: { role: "assistant", timestamp: 0, content: [] } });
  s.say("  ");
  expect(s.text("a").length).toBe(4);
  s.say("接下来");
  expect(s.text("a")).toEqual(["  运行 2 条命令  #1 ▸"]);
  expect(s.look("a").band).toBeUndefined();
  // Opened by hand, it stays open whatever comes next.
  s.toggle(1);
  s.fire("message_end", { message: { role: "assistant", timestamp: 1, content: [{ type: "text", text: "接下来" }] } });
  s.start("c");
  expect(s.text("a")[0]).toBe("● 运行 2 条命令  #1 ▾");
  s.fire("session_shutdown");
});

test("closing the newest group by hand holds, and a detail opened in it stays", async () => {
  const s = setup("en");
  await s.fire("session_start");
  for (const id of ["a", "b"]) s.start(id);
  expect(s.text("a")[0]).toContain("Running 2 commands");
  s.toggle(1);
  expect(s.text("a").length).toBe(1);
  s.end("a");
  s.start("c");
  expect(s.text("a").length).toBe(1);
  s.toggle(1);
  s.toggle("1.1");
  for (const id of ["b", "c"]) s.end(id);
  s.fire("message_end", { message: { role: "assistant", timestamp: 0, content: [] } });
  s.say("Next");
  expect(s.look("a").band).toBeUndefined();
  expect(s.text("a").join("\n")).toContain("#1.1 ▾");
  s.fire("session_shutdown");
});

test("a late delta of the reply that started the tools leaves them open", async () => {
  const s = setup();
  await s.fire("session_start");
  s.start("a");
  s.say("前一句的结尾", 7);
  expect(s.look("a").band).toBe(true);
  s.fire("message_end", {
    message: { role: "assistant", timestamp: 7, content: [{ type: "text", text: "前一句的结尾" }, { type: "toolCall", id: "a", name: "bash", arguments: {} }] },
  });
  s.end("a");
  s.say("结尾", 7);
  expect(s.look("a").band).toBe(true);
  s.say("新的一句", 8);
  expect(s.look("a").band).toBeUndefined();
  s.fire("session_shutdown");
});

test("a restored call without a result neither runs nor opens", async () => {
  const call = (id) => ({ type: "toolCall", id, name: "bash", arguments: { command: "echo " + id } });
  const s = setup("zh", [{ role: "assistant", content: [call("a"), call("b")] }]);
  await s.fire("session_start");
  expect(s.text("a")).toEqual(["  运行 2 条命令  #1 ▸"]);
  expect(draw(s.look("a")).ticks).toBe(0);
  s.fire("session_shutdown");
});

test("only what went wrong is red", async () => {
  const s = setup();
  await s.fire("session_start");
  s.start("a");
  s.end("a", "CC := gcc\nmake: *** [boot.o] Error 1\n\n[exit code 2]", true);
  expect(s.text("a")).toEqual(["● echo a  失败  #1.1 ▸", "  ⎿ make: *** [boot.o] Error 1"]);
  s.toggle("1.1");
  const inks = Object.fromEntries(
    s.look("a").rows.filter((r) => r.native).map((r) => [r.spans.at(-1).t, r.spans.at(-1).s])
  );
  expect(inks["CC := gcc"]).toBeUndefined();
  expect(inks["make: *** [boot.o] Error 1"]).toBe("error");
  s.fire("session_shutdown");
});

// OMP draws the whole history again when a row that reached it changes. A
// group belongs to its first call and may be there once that call is done.
const call = (id, extra = {}) => ({ id, name: "bash", what: "echo " + id, args: {}, startedAt: 1, done: false, error: false, open: false, ...extra });
test("a group moves only while its rows can't have reached the history", () => {
  const items = [call("a", { done: true }), call("b", { partial: { content: [{ type: "text", text: "step 1" }] } })];
  const live = { seq: 1, items, auto: true, current: true };
  const text = (look) => plain(draw(look).rows).join("\n");
  let look = groupLook(live, true, 40);
  expect(look.still).toBeUndefined();
  expect(text(look)).toContain("step 1");
  expect(draw(look).ticks).toBe(1);
  expect(draw(look, { at: 0 }).rows).not.toEqual(draw(look, { at: 400 }).rows);
  // Another card went below it.
  look = groupLook({ ...live, buried: true }, true, 40);
  expect(text(look)).not.toContain("step 1");
  expect(draw(look).ticks).toBe(0);
  expect(draw(look, { wall: 5000 }).rows).toEqual(draw(look, { wall: 9000 }).rows);
  // Its first call still runs, which keeps it out of the history.
  look = groupLook({ ...live, items: [call("a"), items[1]], buried: true }, true, 40);
  expect(draw(look).ticks).toBe(1);
  // Too tall for a short window.
  const many = Array.from({ length: 30 }, (_, i) => call("x" + i, { done: i < 29 }));
  expect(groupLook({ seq: 1, items: many, open: true, auto: true, current: true }, true, 40).still).toBe(true);
  // The run is over.
  expect(draw(groupLook({ ...live, ended: true }, true, 40)).ticks).toBe(0);
});

test("the newest group lists its last steps in a short window, and all of them once opened", () => {
  const items = Array.from({ length: 9 }, (_, i) => call("x" + i, { done: true }));
  const rows = plain(draw(groupLook({ seq: 3, items, auto: true, current: true }, false, 20)).rows);
  expect(rows[1]).toBe("  ├ 前面还有 5 项".replace("5", String(9 - rows.filter((r) => /#3\.\d/.test(r)).length)));
  expect(rows.at(-1)).toContain("#3.9 ▸");
  expect(rows.length).toBeLessThanOrEqual(9);
  expect(draw(groupLook({ seq: 3, items, open: true }, false, 20)).rows.length).toBe(10);
});

test("rows keep their click target at any width, and the title outlives the command", () => {
  const row = { dot: "done", ref: "12.3", spans: [{ t: "用 QEMU 启动内核", c: "text", give: 2 }, { t: "  timeout 8 qemu-system-x86_64 -kernel build/kernel.elf", c: "dim", give: 1 }] };
  for (let width = 24; width < 100; width++) {
    const [line] = plain(draw({ rows: [row], still: true }, { width }).rows);
    expect(line).toEndWith("#12.3 ▸");
    expect(Bun.stringWidth(line)).toBeLessThanOrEqual(width);
    if (width > 32) expect(line).toContain("用 QEMU 启动内核");
  }
  expect([cut("中文字", 4), cut("abc", 3), elapsed(1240), elapsed(65_000)]).toEqual(["中…", "abc", "1.2s", "1m05s"]);
});

test("narrow write and failure rows make room for the complete click target", () => {
  const write = call("write", { name: "write", en: true, what: "文档.md", done: true, ms: 1245, writeDiff: { added: 120, removed: 114 } });
  const fail = call("fail", { name: "read", en: true, done: true, error: true, ms: 12345 });
  for (const items of [[write], [write, fail]]) {
    const look = groupLook({ seq: 12, items, open: true }, true, 24);
    for (let width = 10; width <= 50; width++) {
      const rows = plain(draw(look, { width }).rows);
      for (const [i, { ref }] of look.rows.entries()) {
        if (!ref) continue;
        expect(Bun.stringWidth(rows[i])).toBeLessThanOrEqual(width);
        expect(rows[i]).toEndWith("#" + ref + (look.rows[i].open ? " ▾" : " ▸"));
      }
    }
    expect(plain(draw(look).rows).join("\n")).toContain("+120  -114  1.2s");
  }
});

test("a live group retains a manually opened detail until it is closed", async () => {
  const s = setup();
  await s.fire("session_start");
  for (let i = 1; i <= 9; i++) {
    s.start(String(i));
    s.end(String(i), "output-" + i);
    if (i === 2) s.toggle("1.1");
  }
  expect(s.text("1").join("\n")).toContain("#1.1 ▾");
  expect(s.text("1").join("\n")).toContain("output-1");
  expect(s.text("1").join("\n")).toContain("#1.9 ▸");
  s.toggle("1.1");
  expect(s.text("1").join("\n")).not.toContain("#1.1");
  s.fire("session_shutdown");
});

test("a finished step flashes once, then its rows stay as they are", () => {
  const look = { band: true, rows: [{ dot: "done", at: 10_000, spans: [{ t: "ok", c: "text" }], ref: "1.1" }] };
  const flash = draw(look, { wall: 10_100 });
  const after = draw(look, { wall: 11_000 });
  expect(flash.ticks).toBe(1);
  expect(after.ticks).toBe(0);
  expect(flash.rows).not.toEqual(after.rows);
  // No full-width background tint or trailing space padding on active groups.
  expect(after.rows[0]).not.toContain("\x1b[48;2;");
  expect(Bun.stripANSI(after.rows[0])).toBe("● ok  #1.1 ▸");
});

test("the working row keeps the meter first and the stop key last", () => {
  const cx = { theme, width: 60, reduceMotion: false, now: () => 0 };
  const show = (doing, width = 60) => Bun.stripANSI(workRow("1,693 tokens · 23s", doing, "⎋", "", { ...cx, width }));
  expect(show("Building scaffold")).toBe("✢ 1,693 tokens · 23s · Building scaffold   ⎋");
  expect(show("")).toBe("✢ 1,693 tokens · 23s   ⎋");
  for (let width = 20; width < 60; width++) expect(Bun.stringWidth(show("Building scaffold inside", width))).toBeLessThanOrEqual(width);
  expect(workRow("1s", "", "⎋", "", { ...cx, reduceMotion: true })).toBeUndefined();
});

test("a call the model is still writing has the same look, only while the run lasts", async () => {
  const s = setup();
  await s.fire("session_start");
  const args = { command: "du -sh", i: "看看目录大小" };
  expect(s.ask("a", { args })).toBe("compact");
  s.fire("agent_start");
  const drawn = draw(s.ask("a", { args }).compact.label[0].look);
  expect(plain(drawn.rows)).toEqual(["● 看看目录大小  du -sh"]);
  expect(drawn.ticks).toBe(1);
  expect(plain(draw(s.ask("a", { args: undefined }).compact.label[0].look).rows)).toEqual(["● bash"]);
  s.fire("agent_end");
  expect(s.ask("a", { args })).toBe("compact");
  s.fire("session_shutdown");
});

test("no glyph turns into an emoji", () => {
  const frames = Array.from({ length: 12 }, (_, i) => workRow("1s", "x", "⎋", "", { theme, width: 40, now: () => i * 125 }));
  expect(new Set(frames.map((f) => Bun.stripANSI(f)[0])).size).toBe(4);
  expect(Bun.stripANSI(frames.join(""))).not.toMatch(/[\u2733\u2734\u2744\u2747]/);
});

test("motion modes keep static rows stable and limit per-character color to full", () => {
  const look = { live: true, rows: [{ dot: "run", spans: [{ t: "scanning", fx: "shine", c: "text" }] }] };
  const show = (mode, time) => paintRows(look, 80, theme, () => time, 0, mode)[0];
  // At 500ms the sweep beam crosses "scanning" and colors characters individually;
  // at 100ms the beam has not reached it yet so unlit characters coalesce into one run.
  expect(show("full", 500)).not.toContain("scanning");
  expect(show("full", 100)).toContain("scanning");
  expect(show("subtle", 500)).toContain("scanning");
  expect(show("subtle", 100)).not.toBe(show("subtle", 800));
  expect(show("off", 100)).toBe(show("off", 800));
  paintRows(look, 80, theme, () => { throw Error("animated"); }, 100, "off");
});

test("collapsed live groups, preview size and failure color are independent", async () => {
  const original = { ...appearance };
  const s = setup();
  try {
    Object.assign(appearance, { liveGroup: "collapsed", outputPreview: 1, highlightFailures: false });
    await s.fire("session_start");
    s.start("a");
    s.end("a","first\nsecond");
    expect(s.text("a")).toHaveLength(2);
    expect(s.text("a")[1]).toContain("second");
    appearance.outputPreview = 0;
    expect(s.text("a")).toHaveLength(1);
    s.start("b");
    s.end("b","Error: missing",true);
    expect(s.text("a")).toHaveLength(1);
    expect(s.text("a")[0]).toContain("1 条失败");
    s.toggle(1);
    appearance.outputPreview = 1;
    expect(s.look("a").rows.at(-1).spans.at(-1).c).toBe("muted");
  } finally {
    s.fire("session_shutdown");
    Object.assign(appearance, original);
  }
});

test("an open row grows a rail under its dot and keeps the branch beside it", async () => {
  const s = setup();
  await s.fire("session_start");
  s.start("a", { i: "列出文件", command: "ls -la src" });
  s.end("a", "one\ntwo");
  s.toggle("1.1");
  // The heading leaves the command to the detail.
  expect(s.text("a")).toEqual([
    expect.stringMatching(/^● 列出文件  \d+ms  #1\.1 ▾$/),
    expect.stringMatching(/^▎ \$ ls -la src\s+bash · \d+ms$/),
    "▏  1  one",
    "▏  2  two",
    expect.stringMatching(/^╰  复制\s+1–2\/2  #1\.1$/),
  ]);
  s.start("b", { i: "第二条" });
  s.end("b", "end");
  expect(s.text("a").slice(1)).toEqual([
    expect.stringMatching(/^  ├ ● 列出文件  \d+ms  #1\.1 ▾$/),
    expect.stringMatching(/^  │ ▎ \$ ls -la src\s+bash · \d+ms$/),
    "  │ ▏  1  one",
    "  │ ▏  2  two",
    expect.stringMatching(/^  │ ╰  复制\s+1–2\/2  #1\.1$/),
    "  └ ● 第二条  echo b  #1.2 ▸", "      ⎿ end",
  ]);
  s.fire("session_shutdown");
});

test("paintLabel skips compact look rows when a tool node is expanded", () => {
  const look = { rows: [{ dot: "done", spans: [{ t: "compact", c: "text" }] }] };
  const expanded = { props: () => ({ target: [{ t: "compact", look }], term: { expanded: true } }) };
  const compact = { props: () => ({ target: [{ t: "compact", look }], term: { expanded: true, compact: "label" } }) };
  expect(paintLabel(() => {}, expanded, { width: 80, theme, now: () => 0, reduceMotion: true })).toBeUndefined();
  paintLabel.truncate = (s) => s;
  expect(paintLabel(() => {}, compact, { width: 80, theme, now: () => 0, reduceMotion: true }).rows[0]).toContain("compact");
});

test("subsession calls fold into one-line #N cards and reveal prompts and results on open", async () => {
  const s = setup("zh");
  await s.fire("session_start");
  const spawnArgs = {
    action: "spawn",
    name: "Worker",
    prompt: "line one\nline two",
    model: "p/m",
    reasoning_effort: "high",
  };
  const renderSub = (id, args, result, extra = {}) =>
    s.present({ type: "toolCall", toolName: "subsession", id, args, result, ...extra });
  const rowsOf = (block, opts) => plain(draw(block.compact.label[0].look, opts).rows);
  const textOf = (block, opts) => rowsOf(block, opts).join("\n");

  // Running: a single quiet-dot card without leaking the prompt.
  const running = renderSub("sub1", spawnArgs, undefined, { isPartial: true });
  expect(running.compact.rows).toBeUndefined();
  expect(running.compact.label[0].look.rows[0].dot).toBe("quiet");
  const runningText = textOf(running);
  expect(runningText).toBe("● 子会话  启动 Worker  #N1 ▸");
  expect(runningText).not.toContain("line one");
  expect(runningText).not.toContain("Spawned subsession");

  // Settled success: green dot, compact single line; English output too.
  const spawnResult = {
    content: [{ type: "text", text: 'Spawned subsession s1 "Worker" (p/m · high). It runs in the background.' }],
  };
  const spawn = renderSub("sub1", spawnArgs, spawnResult);
  expect(spawn.compact.label[0].look.rows[0].dot).toBe("done");
  const spawnText = textOf(spawn);
  expect(spawnText).toBe("● 子会话  启动 Worker  #N1 ▸");
  expect(spawnText).not.toContain("line one");
  expect(spawnText).not.toContain("Spawned subsession");
  expect(spawn.compact.rows).toBeUndefined();

  // Opening through the #N reference shows full parameters and result text.
  s.toggle("N1");
  const opened = renderSub("sub1", spawnArgs, spawnResult);
  expect(opened.compact.label[0].look.rows[0].open).toBe(true);
  const openedText = textOf(opened);
  expect(openedText).toContain("line one");
  expect(openedText).toContain("line two");
  expect(openedText).toContain("prompt");
  expect(openedText).toContain("model");
  expect(openedText).toContain("reasoning_effort");
  expect(openedText).toContain("Spawned subsession");
  s.toggle("N1");

  // Send, stop and list are independent records with their own numbers.
  const sendResult = { content: [{ type: "text", text: "Message queued for s1." }] };
  const send = renderSub("sub2", { action: "send", id: "s1", message: "secret message" }, sendResult);
  expect(send.compact.label[0].look.rows[0].dot).toBe("done");
  const sendText = textOf(send);
  expect(sendText).toBe("● 子会话  发消息 → s1  #N2 ▸");
  expect(sendText).not.toContain("secret message");
  expect(sendText).not.toContain("Message queued");
  s.toggle("N2");
  const sendOpen = renderSub("sub2", { action: "send", id: "s1", message: "secret message" }, sendResult);
  expect(textOf(sendOpen)).toContain("secret message");
  expect(textOf(sendOpen)).toContain("Message queued");
  s.toggle("N2");

  const stop = renderSub("sub3", { action: "stop", name: "Worker" }, { content: [{ type: "text", text: "Stopping s1." }] });
  expect(textOf(stop)).toBe("● 子会话  停止 Worker  #N3 ▸");

  const listResult = { content: [{ type: "text", text: "s1 Worker running" }] };
  const list = renderSub("sub4", { action: "list" }, listResult);
  expect(textOf(list)).toBe("● 子会话  查看列表  #N4 ▸");
  expect(textOf(list)).not.toContain("s1 Worker running");
  s.toggle("N4");
  expect(textOf(renderSub("sub4", { action: "list" }, listResult))).toContain("s1 Worker running");

  // Failure: red dot, failure marker, red error detail when opened.
  const failArgs = { action: "spawn", name: "Bad", prompt: "hidden fail prompt" };
  const failResult = { content: [{ type: "text", text: "Model not found." }] };
  const failed = renderSub("sub5", failArgs, failResult, { isError: true });
  expect(failed.compact.label[0].look.rows[0].dot).toBe("fail");
  const failedText = textOf(failed);
  expect(failedText).toContain("● 子会话  启动 Bad");
  expect(failedText).toContain("失败");
  expect(failedText).toMatch(/#N5 ▸$/);
  expect(failedText).not.toContain("hidden fail prompt");
  expect(failedText).not.toContain("Model not found.");
  expect(failed.compact.rows).toBeUndefined();
  s.toggle("N5");
  const failedOpen = renderSub("sub5", failArgs, failResult, { isError: true });
  const failedOpenText = textOf(failedOpen);
  expect(failedOpenText).toContain("hidden fail prompt");
  expect(failedOpenText).toContain("Model not found.");
  const errorRow = failedOpen.compact.label[0].look.rows.find((r) => r.spans?.some((p) => p.t?.includes("Model not found")));
  expect(errorRow?.spans.some((p) => p.s === "error")).toBe(true);
  s.fire("session_shutdown");
});

test("English subsession cards keep their action summaries", async () => {
  const s = setup("en");
  await s.fire("session_start");
  const renderSub = (id, args, result) => s.present({ type: "toolCall", toolName: "subsession", id, args, result });
  const head = (id, args, result, extra) => {
    const block = renderSub(id, args, result, extra);
    return plain(draw(block.compact.label[0].look).rows)[0];
  };
  const ok = (text) => ({ content: [{ type: "text", text }] });
  expect(head("en1", { action: "spawn", name: "Worker" }, ok("Spawned subsession s1."))).toBe(
    "● Subsession  Spawn Worker  #N1 ▸",
  );
  expect(head("en2", { action: "send", id: "s1" }, ok("queued"))).toBe("● Subsession  Send → s1  #N2 ▸");
  expect(head("en3", { action: "stop", id: "s1" }, ok("stopping"))).toBe("● Subsession  Stop s1  #N3 ▸");
  expect(head("en4", { action: "list" }, ok("none"))).toBe("● Subsession  List  #N4 ▸");
  s.fire("session_shutdown");
});

test("IRC notice rows paint with the violet notice dot and fall back to accent without truecolor", async () => {
  const s = setup("en");
  await s.fire("session_start");
  const block = s.present({
    type: "message",
    id: "irc-look-1",
    message: {
      role: "custom",
      customType: "irc:incoming",
      display: true,
      details: { from: "agent_a", to: "main", message: "heads up" },
      timestamp: 1000,
    },
  });
  const look = block.compact.label[0].look;
  const rows = plain(draw(look).rows);
  expect(rows).toEqual(["● IRC  agent_a → main · heads up  #N1 ▸"]);
  const [line] = paintRows(look, 60, theme, () => 0, 1000);
  expect(line).toContain("38;2;198;150;255mIRC");
  // 16-colour themes have no notice key: paint with accent instead of failing.
  const seen = [];
  const lowColor = { dark: true, depth: "ansi", hex: () => "", style: (_, t) => t, fg: (token, text) => (seen.push(token), text) };
  const [flat] = paintRows(look, 60, lowColor, () => 0, 1000);
  expect(Bun.stripANSI(flat)).toContain("● IRC  agent_a → main · heads up");
  expect(seen).not.toContain("notice");
  s.fire("session_shutdown");
});

test("paintShine coalesces unlit runs and preserves exact ASCII and CJK text", () => {
  const ascii = "Checking project build and running tests across workspace";
  const lit = paintShine(ascii, "#666666", "#ffffff", 1500);
  expect(Bun.stripANSI(lit)).toBe(ascii);
  // Single trailing reset and far fewer foreground SGR sequences than character count.
  expect(lit.match(/\x1b\[39m/g)?.length).toBe(1);
  expect(lit.match(/\x1b\[38;2;/g)?.length).toBeLessThan(20);

  const cjk = "正在编译并运行全部测试套件";
  const litCjk = paintShine(cjk, "#666666", "#ffffff", 200);
  expect(Bun.stripANSI(litCjk)).toBe(cjk);
  expect(litCjk.match(/\x1b\[39m/g)?.length).toBe(1);
});

test("paintRows caches static output per width/theme while keeping flash and live animations fresh", () => {
  const look = {
    still: false,
    rows: [
      { dot: "done", at: 10_000, ref: "1.1", spans: [{ t: "Finished step", c: "text" }] },
    ],
  };
  // Active flash is never frozen by the static cache.
  const flashing = paintRows(look, 60, theme, () => 0, 10_100, "subtle");
  const settled1 = paintRows(look, 60, theme, () => 0, 11_000, "subtle");
  const settled2 = paintRows(look, 60, theme, () => 0, 12_000, "subtle");
  expect(flashing).not.toEqual(settled1);
  // Identical static call hits the cache and returns the same array reference.
  expect(settled2).toBe(settled1);
  // Different width or theme invalidates the cache key cleanly.
  const narrow = paintRows(look, 30, theme, () => 0, 12_000, "subtle");
  expect(narrow).not.toBe(settled1);
  const light = { ...theme, dark: false };
  const lightRows = paintRows(look, 60, light, () => 0, 12_000, "subtle");
  expect(lightRows).not.toBe(settled1);
});

test("chromatic paintShine tints beam edges with accent, workRow star breathes, and live notices flash briefly", async () => {
  const plainBeam = paintShine("Checking project build", "#666666", "#ffffff", 600);
  const tintedBeam = paintShine("Checking project build", "#666666", "#ffffff", 600, "#3399ff");
  expect(Bun.stripANSI(tintedBeam)).toBe("Checking project build");
  expect(tintedBeam).not.toBe(plainBeam);

  // workRow spinning star breathes in truecolor across time.
  const star1 = workRow("2s", "linting", "⎋", "", { theme, width: 50, now: () => 0 }, "subtle");
  const star2 = workRow("2s", "linting", "⎋", "", { theme, width: 50, now: () => 400 }, "subtle");
  expect(star1).toContain("\x1b[38;2;");
  expect(star1).not.toBe(star2);

  // Live notice arrives with a brief 600ms dot flash and then settles statically.
  const s = setup("en");
  await s.fire("session_start");
  const block = s.present({
    type: "message",
    id: "irc-flash-1",
    message: {
      role: "custom",
      customType: "irc:incoming",
      display: true,
      details: { from: "buddy", to: "main", message: "ready" },
      timestamp: Date.now(),
    },
  });
  const look = block.compact.label[0].look;
  const at = look.rows[0].at;
  expect(typeof at).toBe("number");
  const during = paintRows(look, 60, theme, () => 0, at + 50, "subtle");
  const settled = paintRows(look, 60, theme, () => 0, at + 1000, "subtle");
  expect(during[0]).not.toBe(settled[0]);
  s.fire("session_shutdown");
});

test("newest live command group renders without a full-width background block", async () => {
  const s = setup("en");
  await s.fire("session_start");
  s.start("a");
  s.end("a", "ok");
  const rows = paintRows(s.look("a"), 80, theme, () => 0, 10_000, "subtle");
  expect(rows.join("\n")).not.toContain("\x1b[48;2;");
  s.fire("session_shutdown");
});

test("streaming drafts join the active group directly and promote in place without flashing outside", async () => {
  const original = { ...appearance };
  const s = setup("zh");
  try {
    await s.fire("session_start");
    s.fire("agent_start");
    // 1 -> 2: first real item + streaming draft
    s.start("a", { command: "echo a" });
    expect(s.text("a")).toEqual(["● echo a  0.0s  #1.1 ▸"]);
    const draftB = s.ask("b", { args: { command: "echo b" } });
    expect(draftB).toBe("hidden");
    expect(s.text("a")).toEqual([
      "● 正在运行 2 条命令  0.0s  #1 ▾",
      "  ├ ● echo a  0.0s  #1.1 ▸",
      "  └ ● echo b",
    ]);
    // 2 -> 3: another streaming draft joins before b starts
    expect(s.ask("c", { args: { command: "echo c" } })).toBe("hidden");
    expect(s.text("a")).toEqual([
      "● 正在运行 3 条命令  0.0s  #1 ▾",
      "  ├ ● echo a  0.0s  #1.1 ▸",
      "  ├ ● echo b",
      "  └ ● echo c",
    ]);
    // Promote b in place: ref #1.2 appears inside the group without losing c.
    s.start("b", { command: "echo b" });
    expect(s.text("a")).toEqual([
      "● 正在运行 3 条命令  0.0s  #1 ▾",
      "  ├ ● echo a  0.0s  #1.1 ▸",
      "  ├ ● echo b  0.0s  #1.2 ▸",
      "  └ ● echo c",
    ]);
    // Respects manual collapse and liveGroup: "collapsed"
    s.toggle(1);
    expect(s.text("a")).toEqual(["● 正在运行 3 条命令  0.0s  #1 ▸"]);
    expect(s.ask("d", { args: { command: "echo d" } })).toBe("hidden");
    expect(s.text("a")).toEqual(["● 正在运行 4 条命令  0.0s  #1 ▸"]);
    // message_end promotes remaining or clears unexecuted drafts
    s.fire("message_end", {
      message: {
        role: "assistant",
        timestamp: 10,
        content: [
          { type: "toolCall", id: "a", name: "bash", arguments: { command: "echo a" } },
          { type: "toolCall", id: "b", name: "bash", arguments: { command: "echo b" } },
        ],
      },
    });
    expect(s.text("a")).toEqual(["● 正在运行 2 条命令  0.0s  #1 ▸"]);
    // Also respects liveGroup: "collapsed" on a fresh active group
    Object.assign(appearance, { liveGroup: "collapsed" });
    s.start("e", { command: "echo e" });
    expect(s.ask("f", { args: { command: "echo f" } })).toBe("hidden");
    expect(s.text("a")).toEqual(["● 正在运行 4 条命令  0.0s  #1 ▸"]);
  } finally {
    s.fire("session_shutdown");
    Object.assign(appearance, original);
  }
});

test("parallel first-turn streaming drafts group in the first draft block and transfer into group #1", async () => {
  const s = setup("en");
  await s.fire("session_start");
  s.fire("agent_start");
  const first = s.ask("p1", { args: { command: "echo 1" } });
  expect(first.compact.label[0].look.live).toBe(true);
  expect(s.ask("p2", { args: { command: "echo 2" } })).toBe("hidden");
  expect(s.ask("p3", { args: { command: "echo 3" } })).toBe("hidden");
  expect(plain(draw(s.look("p1", { args: { command: "echo 1" } })).rows)).toEqual([
    "● Running 3 commands",
    "  ├ ● echo 1",
    "  ├ ● echo 2",
    "  └ ● echo 3",
  ]);
  // Start p2 first (out-of-order execution): remaining drafts p1, p3 move into group #1,
  // and p1's old owner block is refreshed.
  s.refreshed.length = 0;
  s.start("p2", { command: "echo 2" });
  expect(s.text("p2")).toEqual([
    "● Running 3 commands  0.0s  #1 ▾",
    "  ├ ● echo 2  0.0s  #1.1 ▸",
    "  ├ ● echo 1",
    "  └ ● echo 3",
  ]);
  await Bun.sleep(30);
  expect(s.refreshed).toContain("p1");
  expect(s.refreshed).toContain("p2");
  expect(s.ask("p1", { args: { command: "echo 1" } })).toBe("hidden");
  s.fire("session_shutdown");
});

test("assistant text_delta isolates later streaming drafts into a new pending group below prose", async () => {
  const s = setup("en");
  await s.fire("session_start");
  s.fire("agent_start");
  s.start("a", { command: "echo a" });
  s.fire("message_end", {
    message: {
      role: "assistant",
      timestamp: 1,
      content: [{ type: "toolCall", id: "a", name: "bash", arguments: { command: "echo a" } }],
    },
  });
  s.end("a", "ok");
  // Prose arrives on a new message timestamp: settle group #1 and isolate subsequent drafts.
  s.say("Now checking next step.", 2);
  expect(s.text("a")).toEqual(["  echo a  #1.1 ▸"]);
  const d1 = s.ask("b", { args: { command: "echo b" } });
  expect(d1.compact.label[0].look).toBeTruthy();
  expect(s.ask("c", { args: { command: "echo c" } })).toBe("hidden");
  expect(s.text("a")).toEqual(["  echo a  #1.1 ▸"]);
  expect(plain(draw(s.look("b", { args: { command: "echo b" } })).rows)).toEqual([
    "● Running 2 commands",
    "  ├ ● echo b",
    "  └ ● echo c",
  ]);
  s.fire("session_shutdown");
});

test("streaming draft guards: held groups stay untouched, ambiguous writes stay standalone until path settles, content chunks do not spam refresh, and agent_end cleans up", async () => {
  const s = setup("en");
  await s.fire("session_start");
  s.fire("agent_start");
  // 1) A held (scrollback-pinned) group must not absorb new streaming drafts.
  s.start("h1", { command: "echo h1" });
  s.end("h1", "done");
  // Force held via a buried call (e.g. unsupported native tool card below it).
  s.fire("tool_execution_start", { toolCallId: "ask1", toolName: "ask", args: { questions: [] } });
  s.text("h1"); // recomputes group.held
  s.start("h2", { command: "echo h2" });
  s.end("h2", "done2");
  // Directly simulate buried/held on group #2's front
  s.fire("tool_execution_start", { toolCallId: "ask2", toolName: "ask", args: { questions: [] } });
  expect(s.look("h2").still).toBe(true);
  const standalone = s.ask("afterHeld", { args: { command: "echo after" } });
  expect(standalone.compact?.label?.[0]?.look).toBeTruthy();
  expect(s.text("h2")).toEqual(["● echo h2  #2.1 ▸", "  ⎿ done2"]);

  // 2) Fresh turn: write with missing/empty path or special scheme stays standalone,
  //    joins once a normal path arrives, and ignores streaming content updates.
  s.fire("agent_start");
  s.start("base", { command: "echo base" });
  const wMissing = s.present({ type: "toolCall", id: "w1", toolName: "write", args: {} });
  expect(wMissing.compact?.label?.[0]?.look).toBeTruthy();
  const wScheme = s.present({ type: "toolCall", id: "w2", toolName: "write", args: { path: "agent://peer" } });
  expect(wScheme).toBeUndefined();
  const wPrefix = s.present({ type: "toolCall", id: "w3", toolName: "write", args: { path: "cfg:" } });
  expect(wPrefix.compact?.label?.[0]?.look).toBeTruthy();
  // Once w1's path settles to a regular file, it joins the active group immediately.
  const wFile = s.present({ type: "toolCall", id: "w1", toolName: "write", args: { path: "src/app.ts", content: "a" } });
  expect(wFile).toBe("hidden");
  expect(s.text("base").join("\n")).toContain("src/app.ts");

  await Bun.sleep(30);
  s.refreshed.length = 0;
  // Streaming more content for the same file path must not trigger refreshTranscript.
  s.present({ type: "toolCall", id: "w1", toolName: "write", args: { path: "src/app.ts", content: "a\nb\nc\nd".repeat(50) } });
  await Bun.sleep(30);
  expect(s.refreshed).toEqual([]);

  // 3) agent_end clears aborted drafts from the group and refreshes both the group and aborted draft IDs.
  s.refreshed.length = 0;
  s.fire("agent_end");
  await Bun.sleep(30);
  expect(s.text("base")).toEqual(["● echo base  #3.1 ▸"]);
  expect(s.refreshed).toContain("base");
  expect(s.refreshed).toContain("w1");
  expect(s.refreshed).toContain("w3");
  expect(s.refreshed).not.toContain("w2");
  s.fire("session_shutdown");
});

test("large details paint only their visible window and follow scrolling", async () => {
  const saved = appearance.detailRows;
  const s = setup("en");
  try {
    appearance.detailRows = 4;
    await s.fire("session_start");
    const lines = Array.from({ length: 3000 }, (_, i) => "row " + i + " " + "x".repeat(20));
    s.start("big", { command: "echo big" });
    s.end("big", lines.join("\n"));
    s.toggle("1.1");
    const body = () => s.text("big").join("\n");
    expect(s.look("big").rows.length).toBeLessThan(30);
    expect(body()).toContain("row 0 ");
    expect(body()).not.toContain("row 1500 ");
    expect(body()).toContain("1–4/3000");
    expect(body()).toContain("2996 more ↓");
    s.toggle("1.1:down99");
    expect(body()).toContain("row 99 ");
    expect(body()).not.toContain("row 0 ");
    expect(body()).toContain("100–103/3000");
    s.toggle("1.1:prev");
    expect(body()).toContain("row 95 ");
    expect(body()).toContain("96–99/3000");
  } finally {
    appearance.detailRows = saved;
    s.fire("session_shutdown");
  }
});

test("late diagnostics fold into the group and paint as a row with a header summary", async () => {
  const s = setup("zh");
  await s.fire("session_start");
  s.fire("tool_execution_start", { toolCallId: "w", toolName: "write", args: { path: "src/a.ts", content: "x" } });
  s.fire("tool_execution_end", { toolCallId: "w", result: { content: [{ type: "text", text: "ok" }] } });
  s.fire("tool_execution_start", { toolCallId: "b", toolName: "bash", args: { command: "go test ./..." } });
  s.fire("tool_execution_end", { toolCallId: "b", result: { content: [{ type: "text", text: "ok" }] } });
  const diagnostic = {
    role: "custom",
    customType: "lsp-late-diagnostic",
    display: true,
    timestamp: 20,
    content: "fix",
    details: { files: [{ path: "src/a.ts", summary: "11 error(s)", errored: true, messages: ["src/a.ts:1:1 [error] bad type"] }] },
  };
  expect(s.present({ type: "message", id: "20", message: diagnostic })).toBe("hidden");
  const open = s.text("w").join("\n");
  expect(open).toContain("写入 1 个文件");
  expect(open).toContain("运行 1 条命令");
  expect(open).toContain("诊断 1 个文件 · 11 error(s)");
  expect(open).toContain("#1 ▾");
  expect(open).toContain("诊断  1 个文件 · 11 error(s)");
  expect(open).toContain("#1.3 ▸");
  expect(open).not.toContain("#N");
  s.toggle("1");
  expect(s.text("w").join("\n")).toContain("诊断 1 个文件 · 11 error(s)  src/a.ts  #1 ▸");
  s.toggle("1");
  s.toggle("1.3");
  const detail = s.text("w").join("\n");
  expect(detail).toContain("src/a.ts");
  expect(detail).toContain("bad type");
  s.fire("session_shutdown");
});
