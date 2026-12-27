// Run with bun scripts/benchmark-look.ts. Replay 10 seconds of synthetic
// command output through the actual painters, without starting any model.
// Counts changed ANSI rows before PTY compression, not OS terminal bytes.
import { paintRows } from "../extension/src/omp-tabs-look.ts";
import { groupLook } from "../extension/src/omp-tabs-folds.ts";
import { workRow } from "../extension/src/omp-tabs-progress.ts";

const theme = {
  dark: true, depth: "truecolor",
  hex: (key) => ({ muted: "#888888", dim: "#555555", text: "#dddddd", accent: "#84baf1" })[key],
  fg: (_, text) => "\x1b[36m" + text + "\x1b[39m",
};
function simulate(tabs, motion, frames) {
  const sessions = Array.from({ length: tabs }, () => ({
    rows: [], group: { seq: 1, current: true, auto: true, items: ["build", "test", "lint"].map((task, i) => ({
      name: "bash", what: "bun run " + task, args: { i: "Checking project " + task }, en: true,
      startedAt: 1, done: i < 2, ms: i === 0 ? 1200 : 0,
    })) },
  }));
  let bytes = 0, changes = 0, paints = 0;
  const start = process.cpuUsage();
  for (let tick = 0; tick < frames; tick++) {
    // 20 Hz motion, with a new output line at 5 Hz even when motion is off.
    if (motion === "off" && tick % 4 !== 0) continue;
    const ms = tick * 50 + 1;
    for (const session of sessions) {
      if (tick % 4 === 0) {
        session.group.items[2].partial = { content: [{ type: "text", text: "checked " + tick + " files" }] };
        session.look = groupLook(session.group, true, 32);
      }
      const rows = paintRows(session.look, 100, theme, () => ms, ms, motion);
      const label = "1,234 tokens · " + Math.floor(ms / 1000) + "s";
      rows.push(workRow(label, "Checking project lint", "⎋", "", { width: 100, theme, now: () => ms }, motion) ?? label);
      paints++;
      for (let i = 0; i < rows.length; i++) {
        if (rows[i] !== session.rows[i]) {
          changes++;
          bytes += Buffer.byteLength(rows[i]);
        }
      }
      session.rows = rows;
    }
  }
  const cpu = process.cpuUsage(start);
  return { tabs, motion, paints, changedRows: changes, KiB: Math.round(bytes / 1024), cpuMs: (cpu.user + cpu.system) / 1000 };
}
const results = [];
for (const motion of ["full", "subtle", "off"]) {
  simulate(2, motion, 80);
  for (const tabs of [1, 5, 10]) {
    const runs = Array.from({ length: 3 }, () => simulate(tabs, motion, 200));
    results.push(runs.sort((a, b) => a.cpuMs - b.cpuMs)[1]);
  }
}
console.table(results);
