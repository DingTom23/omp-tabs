import { expect, test } from "bun:test";
import { compactUserBlock, trimMessageFrame } from "../src/omp-tabs-host.ts";

// The ConPTY test exercises OMP's actual styled slices. These plain
// fixtures check the layout and preservation of non-text rows.
const tools = {
  visibleWidth: (s) => Bun.stringWidth(s),
  stripEscapes: (s) => Bun.stripANSI(s),
  sliceColumns: (s, start, end) => {
    let out = "";
    for (const c of s) {
      if (Bun.stringWidth(out + c) > end) break;
      out += c;
    }
    return out;
  },
};
const cx = { width: 28, theme: { fg: (_color, text) => text } };
const pad = (s = "") => s + " ".repeat(cx.width - Bun.stringWidth(s));
const mark = { key: {}, row: 1, before: "zone-start", after: "zone-end" };
const draw = (block) => compactUserBlock(block, cx, tools);

test("trim only a known non-interactive frame, keeping blank lines inside the message", () => {
  const box = { topLeft: "╭", topRight: "╮", bottomLeft: "╰", bottomRight: "╯", horizontal: "─", vertical: "│" };
  const context = { width: 10, theme: { ...cx.theme, symbols: { box }, bg: () => "" } };
  const helpers = { ...tools, sliceColumns: (s, from, to) => s.slice(from, to) };
  const rows = ["╭────────╮", "│        │", "│ Hook   │", "│        │", "│  text  │", "│        │", "╰────────╯"];
  const render = (block) => trimMessageFrame(block, context, helpers);
  expect(render({ rows }).rows).toEqual(["│ Hook", "│", "│  text"]);
  for (const block of [{ rows, hits: [{}] }, { rows, historyMark: mark }, { rows: rows.slice(1) }])
    expect(render(block)).toBe(block);
});

test("a one-line prompt occupies one row with a short fill and the same history key", () => {
  const rows = Object.freeze([pad(), pad(" 你好，question"), pad()]);
  const block = draw(Object.freeze({ rows, historyMark: Object.freeze(mark) }));
  expect(block.rows).toEqual(["▎ 你好，question "]);
  expect(block.historyMark).toEqual({ ...mark, row: 0 });
  expect(block.historyMark.key).toBe(mark.key);
  expect(rows.length).toBe(3);
});

test("retain intentional blank lines, wide text, leading spaces and inline image payloads", () => {
  const image = "\x1b_Gfake-image\x1b\\";
  const original = [pad(), pad("   代码"), pad(), pad(" 第二段🙂"), pad(), "", image];
  const result = draw({ rows: original });
  expect(result.rows.slice(0, 3).map((row) => row.trimEnd())).toEqual(["▎   代码", "▎", "▎ 第二段🙂"]);
  expect(new Set(result.rows.slice(0, 3).map((row) => Bun.stringWidth(row))).size).toBe(1);
  expect(result.rows.slice(3)).toEqual(["", image]);
});

test("an undrawable image index under the bubble is dropped, a real image payload stays", () => {
  const faded = "\x1b[38;5;245m#1\x1b[39m";
  const dropped = draw({ rows: [pad(), pad("  看这个"), pad(), "", faded, "  #2"] });
  expect(dropped.rows).toEqual(["▎  看这个 "]);
  expect(dropped.rows.join("\n")).not.toContain("#");
  const image = "\x1b_Gfake-image\x1b\\";
  const kept = draw({ rows: [pad(), pad("  带图"), pad(), "", image] });
  expect(kept.rows.slice(1)).toEqual(["", image]);
});

test("a reaction and steering marker keep their place without covering the last character", () => {
  const badge = " *" + " ".repeat(cx.width - 5) + "👍 ";
  const full = "x".repeat(cx.width - 2);
  const result = draw({ rows: [badge, pad(" " + full), pad()] });
  expect(result.rows).toEqual(["▎ " + full, "  * 👍"]);
  expect(result.rows.every((s) => Bun.stringWidth(s) <= cx.width)).toBe(true);
  expect(draw({ rows: [badge, pad(" ok"), pad()] }).rows).toEqual(["▎ ok  * 👍"]);
});

test("unknown shapes, hit regions and one-row allocations pass through intact", () => {
  for (const block of [
    { rows: [] },
    { rows: ["already tight"] },
    { rows: [pad(), pad(" text"), "another line"] },
    { rows: [pad(), pad(" text"), pad()], cursor: { row: 1, col: 2 } },
    { rows: [pad(), pad(" text"), pad()], hits: [{ row: 1, col: 2 }] },
  ])
    expect(draw(block)).toBe(block);
});
