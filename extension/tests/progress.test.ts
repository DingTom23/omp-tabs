import { expect, test } from "bun:test";
import { createMeter, meterLabel, replyTime, replyEnd, turnUsageText, appendReplyTime } from "../src/omp-tabs-progress.ts";

test("Waiting, estimated increments, silence and recovery are separate states", () => {
  let clock = 0;
  const meter = createMeter(() => clock);
  meter.begin((s) => s.length);
  clock = 3100;
  expect(meterLabel(meter.sample(), false, 72)).toBe("等待响应 3s");
  meter.update({ type: "thinking_start" });
  expect(meter.sample().count).toBe(0);
  meter.update({ type: "thinking_delta", delta: "a".repeat(1000) });
  meter.update({ type: "thinking_delta", delta: "中文" });
  expect(meterLabel(meter.sample(), true, 60)).toBe("≈1,002 tokens · 3s");
  clock += 8050;
  expect(meterLabel(meter.sample(), false, 80)).toBe("≈1,002 tokens · 11s · 8s 无新数据");
  meter.update({ type: "thinking_delta", delta: "abcd" });
  expect(meterLabel(meter.sample(), true, 80)).toBe("≈1,006 tokens · 11s");
  meter.update({ type: "text_start" });
  expect(meter.sample().phase).toBe("streaming");
  expect(meter.sample().count).toBe(1006);
});
test("No-data quiet counter waits for a reply and hides while tools run", () => {
  let clock = 0;
  const meter = createMeter(() => clock);
  meter.begin(() => 1);
  meter.update({ type: "text_delta", delta: "x" });
  clock = 10_000;
  expect(meter.sample().quiet).toBe("10s");
  meter.finish({ output: 5 });
  clock = 30_000;
  const tool = meter.sample();
  expect(tool.phase).toBe("tools");
  expect(tool.quiet).toBe("");
  expect(meterLabel(tool, false, 80)).not.toContain("无新数据");
  meter.request(() => 1);
  expect(meter.sample().quiet).toBe("");
  clock = 40_000;
  expect(meter.sample().quiet).toBe("10s");
});
test("Cumulative provider usage is never added twice or mixed with input", () => {
  let clock = 0;
  const meter = createMeter(() => clock);
  meter.begin(() => 7);
  meter.update({ type: "thinking_delta", delta: "synthetic" }, { input: 55000, output: 0 });
  expect(meter.sample().count).toBe(7);
  for (const n of [25, 35, 35, 12])
    meter.update(
      { type: "thinking_delta", delta: "synthetic" },
      { input: 55555, output: n, reasoningTokens: 1 }
    );
  clock = 62000;
  expect(meterLabel(meter.sample(), true, 64)).toBe("35 tokens · 1m02s · idle 1m02s");
  meter.reset();
  meter.begin();
  expect(meter.sample().count).toBe(0);
  meter.update({ type: "thinking_delta", delta: "synthetic" }, { output: 72 });
  expect(meterLabel(meter.sample(), true, 12)).toBe("72 tokens");
  meter.update({ type: "toolcall_start" });
  expect(meter.sample().phase).toBe("streaming");
});
test("turn count survives tools and reconciles partial output only once", () => {
  const m = createMeter(() => 0);
  m.begin((t) => t.length);
  for (const type of ["thinking_delta", "text_delta", "toolcall_delta"]) m.update({ type, delta: "test" });
  expect(m.sample().count).toBe(12);
  m.finish({ input: 81000, output: 16, reasoningTokens: 4 });
  m.finish({ output: 16 });
  expect(m.sample().count).toBe(16);
  m.request((s) => s.length);
  m.update({ type: "thinking_delta", delta: "test" });
  expect(m.sample().count).toBe(20);
  m.finish({ output: 3 });
  expect(m.sample().count).toBe(20);
  expect(m.sample().approx).toBe(true);
  m.request();
  m.update({ type: "text_delta", delta: "ok" }, { output: 5 });
  expect(m.sample().count).toBe(24);
  expect(m.sample().approx).toBe(false);
  m.begin();
  expect(m.sample().count).toBe(0);
});
test("Only deltas count, bounded labels and no stale estimate after reset", () => {
  const m = createMeter(() => 0);
  m.begin(() => {
    throw Error("not available");
  });
  m.update({ type: "thinking_delta", delta: "abcdefghijkl" });
  m.update({ type: "thinking_delta", delta: "" });
  m.update({ type: "thinking_end", content: "not another delta" });
  const s = m.sample();
  expect(s.count).toBe(3);
  for (const width of [1, 3, 9, 22, 44])
    expect(Bun.stringWidth(meterLabel(s, false, width))).toBeLessThanOrEqual(width);
  m.update({ type: "thinking_delta", delta: "buffered" });
  m.reset();
  expect(m.sample()).toBeUndefined();
});
test("A provider that reports output only at the end still shows the stream, and a stopped one keeps it", () => {
  const m = createMeter(() => 0);
  // Anthropic reports one output token when a request starts.
  m.begin((s) => s.length / 4);
  for (let i = 0; i < 20; i++) m.update({ type: "thinking_delta", delta: "x".repeat(100) }, { input: 900, output: 1 });
  expect(m.sample()).toMatchObject({ count: 500, approx: true });
  m.finish({ input: 900, output: 640 }, "stop");
  expect(m.sample()).toMatchObject({ count: 640, approx: false });
  m.request((s) => s.length / 4);
  m.update({ type: "text_delta", delta: "y".repeat(400) }, { output: 1 });
  m.finish({ output: 1 }, "aborted");
  expect(m.sample()).toMatchObject({ count: 740, approx: true });
});

test("reply clocks use local calendar days, including midnight and New Year", () => {
  const now = new Date(2026, 11, 27, 0, 2);
  expect(replyTime(new Date(2026, 11, 27, 0, 1), now)).toBe("00:01");
  expect(replyTime(new Date(2026, 11, 26, 23, 59), now)).toBe("12月26日 23:59");
  expect(replyTime(new Date(2025, 2, 7, 9, 4), now)).toBe("2025年3月7日 09:04");
  expect(replyTime(new Date(2026, 11, 27, 0, 1), now, true)).toBe("00:01");
  expect(replyTime(new Date(2026, 11, 26, 23, 59), now, true)).toBe("Dec 26 23:59");
  expect(replyTime(new Date(2025, 2, 7, 9, 4), now, true)).toBe("Mar 7, 2025 09:04");
  expect(replyTime(NaN, now)).toBe("");
});

test("finished answers and interrupted turns get their completion clock", () => {
  const m = { role: "assistant", stopReason: "stop", timestamp: 1000, content: [{type: "text", text: "reply"}] };
  expect(replyEnd({...m, completedAt: 1800, duration: 700}, 2000)).toBe(1800);
  expect(replyEnd({...m, duration: 700}, 2000)).toBe(1700);
  expect(replyEnd(m, 2000)).toBe(2000);
  for (const stopReason of ["toolUse", "error", undefined])
    expect(replyEnd({...m, stopReason}, 2000)).toBeUndefined();
  expect(replyEnd({...m, content: [...m.content, {type: "toolCall"}]}, 2000)).toBeUndefined();
  expect(replyEnd({...m, content: [{type: "thinking"}]}, 2000)).toBeUndefined();
  // Interrupted turns are saved without final text, so the abort clock is the end.
  const interrupted = { role: "assistant", stopReason: "aborted", timestamp: 1000, content: [] };
  expect(replyEnd({...interrupted, completedAt: 1800, duration: 700}, 2000)).toBe(1800);
  expect(replyEnd({...interrupted, duration: 700}, 2000)).toBe(1700);
  expect(replyEnd(interrupted, 2000)).toBe(2000);
  expect(replyEnd(interrupted)).toBe(1000);
  expect(replyEnd({...m, stopReason: "aborted", completedAt: 1800}, 2000)).toBe(1800);
  expect(replyEnd({...m, content: [{type: "toolCall"}], stopReason: "aborted"}, 2000)).toBe(2000);
});

test("reply clock merges inline onto omp.turn.usage when present and falls back otherwise", () => {
  const stripEscapes = (s: string) => s.replace(/\x1b\[[0-9;]*m/g, "");
  const visibleWidth = (s: string) => Bun.stringWidth(stripEscapes(s));
  const sliceColumns = (s: string, start: number, end: number) => {
    let out = "", col = 0, i = 0;
    while (i < s.length) {
      if (s[i] === "\x1b" && s[i + 1] === "[") {
        const stop = s.indexOf("m", i);
        if (stop >= 0) {
          out += s.slice(i, stop + 1);
          i = stop + 1;
          continue;
        }
      }
      const ch = s[i++];
      const w = Bun.stringWidth(ch);
      if (col >= start && col + w <= end) out += ch;
      col += w;
    }
    return out;
  };
  const helpers = { stripEscapes, visibleWidth, sliceColumns };
  const theme = { fg: (role: string, text: string) => `<${role}:${text}>` };
  const usageText = "31.4s · 4.9K tok · $0.01 this turn";
  const usageNode = {
    props: () => ({ role: "omp.turn.usage" }),
    children: () => [{ key: () => "text", props: () => ({ text: usageText }) }],
  };
  const markerNode = {
    props: () => ({ role: "omp.marker.note" }),
    children: () => [],
  };
  const label = "2026年12月29日 16:35";

  // 1. Inline merge onto omp.turn.usage (even when rows.length === cx.height), trimming trailing spaces.
  const usageLine = " \x1b[36m⏱\x1b[39m \x1b[2m" + usageText + "\x1b[22m   ";
  const block1 = { rows: [" 之后正常用电脑观察就行。", usageLine] };
  const node1 = { children: () => [usageNode] };
  expect(turnUsageText(node1)).toBe(usageText);
  const res1 = appendReplyTime(block1, label, { width: 80, height: 2, theme }, node1, helpers);
  expect(res1.rows).toHaveLength(2);
  expect(stripEscapes(res1.rows[1])).toBe(" ⏱ " + usageText + "<dim: · " + label + ">");

  // 2. Inline merge when omp.turn.usage is followed by an omp.marker.* row.
  const block2 = { rows: [" done", usageLine, " marker"] };
  const node2 = { children: () => [usageNode, markerNode] };
  const res2 = appendReplyTime(block2, label, { width: 80, height: 3, theme }, node2, helpers);
  expect(res2.rows).toHaveLength(3);
  expect(stripEscapes(res2.rows[1])).toBe(" ⏱ " + usageText + "<dim: · " + label + ">");
  expect(res2.rows[2]).toBe(" marker");

  // 3. Narrow terminal width falls back to a separate row when height allows.
  const res3 = appendReplyTime(block1, label, { width: 50, height: 5, theme }, node1, helpers);
  expect(res3.rows).toHaveLength(3);
  expect(res3.rows[1]).toBe(usageLine);
  expect(res3.rows[2]).toBe("  <dim:" + label + ">");

  // 4. No omp.turn.usage child keeps the separate row behavior.
  const block4 = { rows: [" plain answer"] };
  const res4 = appendReplyTime(block4, label, { width: 80, height: 5, theme }, { children: () => [] }, helpers);
  expect(res4.rows).toEqual([" plain answer", "  <dim:" + label + ">"]);
});
