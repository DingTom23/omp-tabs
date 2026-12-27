import { test, expect } from "bun:test";
import { groupLook, installFolds } from "../src/omp-tabs-folds.ts";
import { appearance, cut, elapsed, paintLabel, paintRows } from "../src/omp-tabs-look.ts";
import { workRow } from "../src/omp-tabs-progress.ts";

const theme = {
  dark: true,
  depth: "truecolor",
  hex: (token) => ({ accent: "#3399ff", success: "#33cc66", error: "#ff5555", muted: "#888888", dim: "#555555", text: "#dddddd" })[token],
  fg: (token, text) => `\x1b[36m${text}\x1b[39m`,
  style: (tokens, text) => `\x1b[35m${text}\x1b[39m`,
};
const plain = (rows) => rows.map((r) => Bun.stripANSI(r).trimEnd());
const draw = (look, { width = 100, at = 0, wall = 10_000 } = {}) => {
  let ticks = 0;
  const rows = paintRows(look, width, theme, () => (ticks++, at), wall);
  return { rows, ticks };
};

function setup(lang = "zh", history = []) {
  const events = new Map();
  let present;
  const toggle = installFolds(
    { on: (name, fn) => events.set(name, fn), registerTranscriptPresenter: (fn) => (present = fn) },
    lang,
    undefined,
    async () => ({ labels: true, dispose() {} })
  );
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => history.map((message) => ({ type: "message", message })) },
    ui: { refreshTranscript() {} },
  };
  const fire = (name, ev = {}) => events.get(name)(ev, ctx);
  const ask = (id, extra = {}) => present({ type: "toolCall", toolName: "bash", id, ...extra });
  const look = (id) => ask(id).compact?.label[0].look;
  return {
    fire,
    toggle,
    ask,
    look,
    text: (id, opts) => plain(draw(look(id), opts).rows),
    start: (id, args = {}, name = "bash") =>
      fire("tool_execution_start", { toolCallId: id, toolName: name, args: { command: "echo " + id, ...args } }),
    end: (id, text = "", isError = false) =>
      fire("tool_execution_end", { toolCallId: id, isError, result: { content: [{ type: "text", text }] } }),
    say: (delta, timestamp = 1) =>
      fire("message_update", { message: { role: "assistant", timestamp }, assistantMessageEvent: { type: "text_delta", delta } }),
  };
}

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
  // The tint covers the whole row and survives resets inside it.
  expect(Bun.stringWidth(Bun.stripANSI(after.rows[0]))).toBe(100);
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
  expect(show("full", 100)).not.toContain("scanning");
  expect(show("subtle", 100)).toContain("scanning");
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
    expect.stringMatching(/^● 列出文件  \d+ms  #1\.1 ▾$/), "│ $ ls -la src", "│", "│ one", "│ two", "╰ 复制   #1.1",
  ]);
  s.start("b", { i: "第二条" });
  s.end("b", "end");
  expect(s.text("a").slice(1)).toEqual([
    expect.stringMatching(/^  ├ ● 列出文件  \d+ms  #1\.1 ▾$/),
    "  │ │ $ ls -la src", "  │ │", "  │ │ one", "  │ │ two", "  │ ╰ 复制   #1.1",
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
