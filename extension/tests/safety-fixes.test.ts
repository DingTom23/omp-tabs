import { expect, test } from "bun:test";
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { explicitSteerRequested, sendSessionMessage } from "../src/omp-tabs-buddy-relay.ts";
import {
  folderKey,
  folderOf,
  parseScopedTarget,
  resolveRouteTarget,
  writeJsonAtomic,
} from "../src/omp-tabs-mesh.ts";
import { publicSub, sanitizeSubText } from "../src/omp-tabs-subsessions.ts";

const temp = new Set<string>();
const dir = () => {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-safety-"));
  temp.add(d);
  return d;
};
process.on("exit", () => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
});

test("folderKey keeps full basenames for round-trippable folder:pid anchors", () => {
  const cwd = "/home/dev/very-long-project-folder-name";
  expect(folderOf(cwd)).toBe("very-long-p…");
  expect(folderKey(cwd)).toBe("very-long-project-folder-name");
  expect(folderKey("D:\\work\\My Project #2 (x86)\\")).toBe("My Project #2 (x86)");
  const parsed = parseScopedTarget(`${folderKey("D:\\work\\My Project #2 (x86)\\")}:42`);
  expect(parsed).toEqual({ kind: "scopedPid", folder: "My Project #2 (x86)", pid: 42 });
  expect(parseScopedTarget("中文 目录:7")).toEqual({ kind: "scopedPid", folder: "中文 目录", pid: 7 });
  expect(parseScopedTarget("a:b:9")).toEqual({ kind: "scopedPid", folder: "a:b", pid: 9 });
  expect(parseScopedTarget("#3")).toEqual({ kind: "tabNumber", number: 3 });
  // Path separators are never part of a folder basename.
  expect(parseScopedTarget("agent://32912")).toBeUndefined();
  expect(parseScopedTarget("dir/sub:12")).toBeUndefined();
});

test("resolveRouteTarget never turns #N, empty, malformed or unknown pids into parent", () => {
  const routes = {
    parent: { name: "main", pid: 9001, sessionId: "parent-uuid" },
    siblings: [{ name: "Tester", subId: "s2", pid: 9002, sessionId: "sib-uuid" }],
    self: { name: "Child", subId: "s1", pid: 9003, sessionId: "self-uuid" },
  };
  expect(resolveRouteTarget(routes, "", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "   ", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "#3", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "agent://#3", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "?progress", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "agent://?progress", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "99999", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "agent://99999?progress", "main")).toBeUndefined();
  expect(resolveRouteTarget(routes, "parent", "main")).toEqual({ name: "main", pid: 9001 });
  expect(resolveRouteTarget(routes, "parent-uuid", "main")).toEqual({ name: "main", pid: 9001 });
  expect(resolveRouteTarget(routes, "tester", "main")).toEqual({ name: "Tester", pid: 9002 });
  expect(resolveRouteTarget(routes, "9002", "main")).toEqual({ name: "Tester", pid: 9002 });
  expect(resolveRouteTarget(routes, "agent://9001?progress", "main")).toEqual({ name: "main", pid: 9001 });
  expect(resolveRouteTarget(routes, "s1", "main")).toBeUndefined();
});

test("child message_session keeps #N / unknown numeric targets as not_found instead of sending to parent", async () => {
  const routes = { crossInstance: true, parent: { name: "main", pid: 9001 }, siblings: [{ name: "Tester", subId: "s2", pid: 9002 }] };
  const sent = [];
  const base = {
    routes,
    selfPid: 1,
    mode: "aside",
    defaultTarget: "parent",
    guard: undefined,
    send: async (path, content) => {
      sent.push([path, content]);
      return "Delivered.";
    },
  };
  // Default (empty) target still reaches the parent.
  const parent = await sendSessionMessage({ ...base, message: "hi parent" });
  expect(parent.ok).toBe(true);
  expect(sent.at(-1)).toEqual(["agent://9001?progress", "hi parent"]);
  sent.length = 0;

  for (const target of ["#3", "#1", "?progress", "agent://?foo", "99999"]) {
    const res = await sendSessionMessage({ ...base, target, message: "wrong recipient" });
    expect(res.ok).toBe(false);
    expect(res.reason).toBe("not_found");
    expect(sent).toHaveLength(0);
  }
  // Named siblings and their pids still resolve through routes.
  const sibling = await sendSessionMessage({ ...base, target: "Tester", message: "ping" });
  expect(sibling.ok).toBe(true);
  expect(sent.at(-1)).toEqual(["agent://9002?progress", "ping"]);
});

test("explicitSteerRequested honors negation scope, first-person and plain statements", () => {
  for (const yes of [
    "请立刻打断 Cooking 并提醒他",
    "please steer Memory right now",
    "告诉 Worker 马上停一下",
    "请转告 Memory 暂停当前任务",
    "通知 Cooking 立即检查构建",
    "传话给 Worker：先别改代码",
    "跟 Memory 说一声，马上回来处理",
    "提醒 Worker 检查构建",
    "tell Cooking to check the build now",
    "请立即提醒 Memory 核对构建",
  ]) {
    expect(explicitSteerRequested(yes)).toBe(true);
  }
  for (const no of [
    "帮我看看 Cooking 在干嘛",
    "跟 Memory 说一下这个方案",
    "不要打断 Cooking",
    "不要马上告诉 Worker 停",
    "别提醒 Worker 检查",
    "先别告诉 Worker 马上修复",
    "帮我看看 Cooking 在干嘛，不用提醒",
    "don't tell Worker to stop now",
    "never tell Worker to fix it right now",
    "告诉我你现在在做什么",
    "告诉我现在几点了",
    "我马上回来",
    "你赶紧吃饭吧",
    "今天就到这里，马上到点了",
    "",
  ]) {
    expect(explicitSteerRequested(no)).toBe(false);
  }
});

test("writeJsonAtomic writes, overwrites and leaves no temp files", () => {
  const d = dir();
  const file = join(d, "routes.json");
  expect(writeJsonAtomic(file, { v: 1 })).toBeUndefined();
  expect(JSON.parse(readFileSync(file, "utf8"))).toEqual({ v: 1 });
  writeJsonAtomic(file, { v: 2 });
  expect(JSON.parse(readFileSync(file, "utf8"))).toEqual({ v: 2 });
  expect(readdirSync(d).filter((name) => name.includes(".tmp-"))).toEqual([]);
  expect(existsSync(file)).toBe(true);
});

test("sanitizeSubText strips ESC/C1/OSC/CSI/Cf while keeping newlines, and publicSub sanitizes snapshots", () => {
  const evil = "ok\x1b[31mred\x1b[0m\x1b]52;c;cHdlbGxv\x07\nline2\u009b2J\u009d0;t\x07\u202eend\x07";
  const clean = sanitizeSubText(evil);
  expect(clean.includes("\x1b")).toBe(false);
  expect(clean.includes("\u009b")).toBe(false);
  expect(clean.includes("\u202e")).toBe(false);
  expect(clean.includes("\x07")).toBe(false);
  expect(clean.includes("]52;")).toBe(false);
  expect(clean).toContain("okred\nline2");
  expect(clean).toContain("end");
  expect(sanitizeSubText("plain\r\ntext\ttab")).toBe("plain\ntext tab");
  expect(sanitizeSubText("abc", 2)).toBe("ab");

  const out = publicSub({
    ref: 1,
    id: "s1",
    name: "Bad\x1b]0;title\x07",
    state: "completed",
    model: "m\x1b[2J",
    modelKey: "p/m",
    effort: "",
    effective: "",
    activity: "a\x1b[31m",
    report: "done\x1b]52;c;eA==\x07\nsecond",
    error: "err\u009b2J",
    stream: "stream\x1b[1m",
    prompt: { title: "t\x1b[31m", detail: "d\u009b2J\nline", options: [{ label: "o\x1b[0m", detail: "x\x07" }] },
    blocks: [
      null,
      { k: "say", text: "hello\x1b]0;pwn\x07" },
      { k: "group", rows: [null, { id: "c", name: "bash\x1b[31m", label: "Run", target: "a\x1b[0m", lines: ["out\x1b[2J"], state: "done" }] },
      { k: "weird", text: "x" },
    ],
  });
  expect(JSON.stringify(out).includes("\\u001b")).toBe(false);
  expect(JSON.stringify(out).includes("\\u009b")).toBe(false);
  expect(out.report).toBe("done\nsecond");
  expect(out.prompt.detail).toBe("d\nline");
  expect(out.prompt.options[0].label).toBe("o");
  expect(out.blocks).toHaveLength(3);
  expect(out.blocks[0]).toEqual({ k: "say", text: "hello" });
  expect(out.blocks[1].rows[0].lines).toEqual(["out"]);
  expect(out.blocks[1].rows[0].label).toBe("Run");
  expect(out.blocks[1].rows[0].id).toBeUndefined();
});
