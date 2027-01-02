#!/usr/bin/env bun
// Interactive 2D TUI stage & animation debugger for /girl art assets.
// Usage: bun scripts/girl-preview.ts [--icon]
//
// Two layout modes:
//   - welcome (欢迎台模式): right-aligned XL/LG girl sitting directly above the
//     bottom Prompt input bar, plays entrance (push glasses + glint -> tilt ->
//     3/4 settle) then stays alive with gentle blink / ahoge sway / lens shimmer.
//   - icon    (静态图标模式): medium/compact static portrait for lightweight view.
//
// Keys:
//   Space          : replay entrance animation (in welcome mode)
//   m              : toggle layout mode (welcome / icon)
//   ← / → or 1..9  : step through poses/frames manually
//   c              : toggle crop (mid 近景带书 / bust 肩领近景)
//   + / -          : cycle size tier (sm 24 / md 30 / lg 38 / xl 44)
//   Tab            : toggle render mode (quad 2x2 / half 1x2)
//   w/a/s/d        : nudge girl position (0 resets)
//   h              : toggle HUD debug bar
//   p / Enter      : save current stage settings to assets/girl/manifest.json
//   Esc / q        : quit
import { gunzipSync } from "node:zlib";
import { readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";

const ROOT = resolve(import.meta.dir, "..");
const COMPILED_PATH = resolve(ROOT, "assets/girl/compiled-preview.json.gz");
const MANIFEST_PATH = resolve(ROOT, "assets/girl/manifest.json");

const bundle = JSON.parse(gunzipSync(readFileSync(COMPILED_PATH)).toString("utf8"));

const FRAME_IDS = Object.keys(bundle.frames);
const KEY_POSES: string[] = bundle.keyPoses ?? ["front", "tilt", "side_3q"];
const CROP_IDS = Object.keys(bundle.crops);
const TIER_IDS = Object.keys(bundle.tiers);
const ENTRANCE: { frame: string; ms: number }[] = bundle.entrance ?? [{ frame: "side_3q", ms: 0 }];
const IDLE = bundle.idle ?? { baseFrame: "side_3q", sequences: [], minIntervalMs: 3000, maxIntervalMs: 4800 };

const LOGO = [
  " ██████╗ ███╗   ███╗██████╗       ████████╗ █████╗ ██████╗ ███████╗",
  "██╔═══██╗████╗ ████║██╔══██╗      ╚══██╔══╝██╔══██╗██╔══██╗██╔════╝",
  "██║   ██║██╔████╔██║██████╔╝█████╗   ██║   ███████║██████╔╝███████╗",
  "██║   ██║██║╚██╔╝██║██╔═══╝ ╚════╝   ██║   ██╔══██║██╔══██╗╚════██║",
  "╚██████╔╝██║ ╚═╝ ██║██║              ██║   ██║  ██║██████╔╝███████║",
  " ╚═════╝ ╚═╝     ╚═╝╚═╝              ╚═╝   ╚═╝  ╚═╝╚═════╝ ╚══════╝",
];

const LOGO_COMPACT = [
  " ██████╗ ███╗   ███╗██████╗ ",
  "██╔═══██╗████╗ ████║██╔══██╗",
  "██║   ██║██╔████╔██║██████╔╝",
  "██║   ██║██║╚██╔╝██║██╔═══╝ ",
  "╚██████╔╝██║ ╚═╝ ██║██║     ",
  " ╚═════╝ ╚═╝     ╚═╝╚═╝     ",
  " ████████╗ █████╗ ██████╗ ███████╗",
  " ╚══██╔══╝██╔══██╗██╔══██╗██╔════╝",
  "    ██║   ███████║██████╔╝███████╗",
  "    ██║   ██╔══██║██╔══██╗╚════██║",
  "    ██║   ██║  ██║██████╔╝███████║",
  "    ╚═╝   ╚═╝  ╚═╝╚═════╝ ╚══════╝",
];

const LOGO_GRAD: [number, number, number][] = [
  [245, 214, 130], [240, 202, 122], [234, 214, 170],
  [210, 210, 180], [164, 188, 146], [116, 156, 110],
];

function colorLogoLine(line: string, row: number): string {
  const [r, g, b] = LOGO_GRAD[row % LOGO_GRAD.length];
  let out = "";
  for (const ch of [...line]) {
    if (ch === " ") out += " ";
    else if ("╔╗╚╝═║".includes(ch)) {
      out += `\x1b[38;2;${Math.round(r * 0.58)};${Math.round(g * 0.56)};${Math.round(b * 0.54)}m${ch}`;
    } else {
      out += `\x1b[38;2;${r};${g};${b}m${ch}`;
    }
  }
  return out + "\x1b[39m";
}

const args = new Set(process.argv.slice(2));
const state = {
  layout: (args.has("--icon") || bundle.stage.defaultLayout === "icon" ? "icon" : "welcome") as "welcome" | "icon",
  frame: bundle.stage.defaultPose ?? "side_3q",
  cropIdx: Math.max(0, CROP_IDS.indexOf(bundle.stage.defaultCrop ?? "mid")),
  tierIdx: Math.max(0, TIER_IDS.indexOf(bundle.stage.defaultTier ?? "xl")),
  iconTierIdx: Math.max(0, TIER_IDS.indexOf(bundle.stage.iconTier ?? "md")),
  mode: (bundle.stage.defaultMode === "half" ? "half" : "quad") as "quad" | "half",
  offsetX: Number(bundle.stage.offsetX ?? 0),
  offsetY: Number(bundle.stage.offsetY ?? 0),
  showHud: true,
  animState: "idle" as "entrance" | "idle" | "manual",
  toast: "",
};

const out = process.stdout;
const input = process.stdin;
let closed = false;
let timers: ReturnType<typeof setTimeout>[] = [];

function clearTimers() {
  for (const t of timers) clearTimeout(t);
  timers = [];
}

function after(ms: number, fn: () => void) {
  const t = setTimeout(() => {
    timers = timers.filter((x) => x !== t);
    if (!closed) fn();
  }, ms);
  timers.push(t);
}

function pickIdleSequence(): { name: string; steps: { frame: string; ms: number }[] } | null {
  const seqs = IDLE.sequences ?? [];
  if (!seqs.length) return null;
  const total = seqs.reduce((s: number, q: any) => s + (q.weight ?? 1), 0);
  let r = Math.random() * total;
  for (const q of seqs) {
    r -= q.weight ?? 1;
    if (r <= 0) return q;
  }
  return seqs[0];
}

function scheduleNextIdle() {
  clearTimers();
  if (closed || state.layout !== "welcome" || state.animState !== "idle") return;
  const minMs = IDLE.minIntervalMs ?? 2600;
  const maxMs = IDLE.maxIntervalMs ?? 4600;
  const wait = Math.round(minMs + Math.random() * (maxMs - minMs));
  after(wait, () => {
    if (state.layout !== "welcome" || state.animState !== "idle") return;
    const seq = pickIdleSequence();
    if (!seq) return;
    const runStep = (idx: number) => {
      const step = seq.steps[idx];
      if (!step) return scheduleNextIdle();
      state.frame = step.frame;
      draw();
      if (step.ms > 0 && idx < seq.steps.length - 1) {
        after(step.ms, () => runStep(idx + 1));
      } else {
        scheduleNextIdle();
      }
    };
    runStep(0);
  });
}

function playEntrance() {
  clearTimers();
  if (state.layout !== "welcome") {
    state.frame = IDLE.baseFrame ?? "side_3q";
    state.animState = "manual";
    draw();
    return;
  }
  state.animState = "entrance";
  const runStep = (idx: number) => {
    const step = ENTRANCE[idx];
    if (!step) {
      state.animState = "idle";
      state.frame = IDLE.baseFrame ?? "side_3q";
      draw();
      return scheduleNextIdle();
    }
    state.frame = step.frame;
    draw();
    if (step.ms > 0 && idx < ENTRANCE.length - 1) {
      after(step.ms, () => runStep(idx + 1));
    } else {
      state.animState = "idle";
      scheduleNextIdle();
    }
  };
  runStep(0);
}

function padCenter(text: string, width: number): string {
  const w = Bun.stringWidth(text);
  const left = Math.max(0, Math.floor((width - w) / 2));
  return " ".repeat(left) + text;
}

function fitText(text: string, maxW: number): string {
  if (Bun.stringWidth(text) <= maxW) return text;
  let outStr = "";
  for (const ch of [...text]) {
    if (Bun.stringWidth(outStr + ch) > maxW) break;
    outStr += ch;
  }
  return outStr;
}

function saveManifest() {
  try {
    const raw = JSON.parse(readFileSync(MANIFEST_PATH, "utf8"));
    raw.stage = {
      defaultLayout: state.layout,
      defaultCrop: CROP_IDS[state.cropIdx],
      defaultTier: TIER_IDS[state.tierIdx],
      iconTier: TIER_IDS[state.iconTierIdx],
      defaultMode: state.mode,
      defaultPose: KEY_POSES.includes(state.frame) ? state.frame : "side_3q",
      offsetX: state.offsetX,
      offsetY: state.offsetY,
    };
    writeFileSync(MANIFEST_PATH, JSON.stringify(raw, null, 2) + "\n", "utf8");
    state.toast = "已保存当前机位到 assets/girl/manifest.json";
  } catch (err) {
    state.toast = `保存失败: ${String(err)}`;
  }
}

function renderPromptBox(termW: number): string[] {
  const margin = 2;
  const innerW = Math.max(20, termW - margin * 2 - 2);
  const pad = " ".repeat(margin);
  const border = "\x1b[38;2;92;104;122m";
  const accent = "\x1b[38;2;242;204;118m";
  const muted = "\x1b[38;2;128;140;158m";
  const reset = "\x1b[39m";
  const promptText = "❯  在这里输入你的指令…   (Prompt 输入框占位区域)";
  const fill = " ".repeat(Math.max(0, innerW - 2 - Bun.stringWidth(promptText)));
  return [
    `${pad}${border}╭${"─".repeat(innerW)}╮${reset}`,
    `${pad}${border}│${reset} ${accent}❯${reset}${muted}${promptText.slice(1)}${reset}${fill} ${border}│${reset}`,
    `${pad}${border}╰${"─".repeat(innerW)}╯${reset}`,
  ];
}

function buildFrameLines(termW: number, termH: number): string[] {
  const cropId = CROP_IDS[state.cropIdx];
  const activeTierIdx = state.layout === "icon" ? state.iconTierIdx : state.tierIdx;
  const tierId = TIER_IDS[activeTierIdx];
  const entry = bundle.art[cropId][tierId];
  const artLines: string[] = entry[state.mode][state.frame] ?? entry[state.mode].side_3q;
  const artW: number = entry.cols;
  const artH: number = entry.rows;

  const hudRows = state.showHud ? 2 : 0;
  const promptRows = state.layout === "welcome" ? 3 : 0;
  const stageH = Math.max(4, termH - hudRows - promptRows);
  const stage: string[] = new Array(stageH).fill("");

  if (state.layout === "welcome") {
    const rightMargin = Math.max(2, Math.floor(termW * 0.04));
    const artX = Math.max(0, Math.min(termW - artW, termW - artW - rightMargin + state.offsetX));
    const artY = Math.min(stageH - artH, Math.max(0, stageH - artH + state.offsetY));

    const leftAreaW = Math.max(0, artX - 4);
    const leftPad = Math.max(3, Math.floor(leftAreaW * 0.10));
    const usableLeftW = Math.max(0, leftAreaW - leftPad);

    const logoLines = usableLeftW >= 68 ? LOGO : usableLeftW >= 36 ? LOGO_COMPACT : [];
    const infoLines = [
      { color: "238;226;206", text: "Multi-tab AI Workspace · Terminal Orchestrator" },
      { color: "150;178;132", text: "Tabs  ·  Memory  ·  Subsessions  ·  Themes" },
      { color: "130;142;160", text: "Tips: /help 查看命令  ·  Ctrl+T 新建标签  ·  /girl 彩蛋" },
    ];

    const leftBlockH = logoLines.length + (logoLines.length ? 3 : 0) + infoLines.length * 2;
    const leftStartY = Math.max(1, Math.floor((stageH - leftBlockH) * 0.42));

    const leftRendered = new Map<number, string>();
    if (usableLeftW >= 24) {
      let ry = leftStartY;
      for (let i = 0; i < logoLines.length && ry < stageH; i++, ry++) {
        const raw = logoLines[i];
        const w = Bun.stringWidth(raw);
        leftRendered.set(ry, " ".repeat(leftPad) + colorLogoLine(raw, i) + " ".repeat(Math.max(0, artX - leftPad - w)));
      }
      if (logoLines.length && ry + 1 < stageH) {
        ry += 1;
        const barW = Math.min(usableLeftW, 44);
        const bar = "━━━ ✦ " + "━".repeat(Math.max(4, barW - 10)) + " ✦ ━━━";
        const bw = Bun.stringWidth(bar);
        leftRendered.set(ry, " ".repeat(leftPad) + `\x1b[38;2;182;66;80m${bar}\x1b[39m` + " ".repeat(Math.max(0, artX - leftPad - bw)));
        ry += 2;
      }
      for (const item of infoLines) {
        if (ry >= stageH) break;
        const txt = fitText(item.text, usableLeftW);
        const tw = Bun.stringWidth(txt);
        leftRendered.set(ry, " ".repeat(leftPad) + `\x1b[38;2;${item.color}m${txt}\x1b[39m` + " ".repeat(Math.max(0, artX - leftPad - tw)));
        ry += 2;
      }
    }

    const blankLeft = " ".repeat(artX);
    for (let r = 0; r < stageH; r++) {
      const leftPart = leftRendered.get(r) ?? "";
      const artRowIdx = r - artY;
      if (artRowIdx >= 0 && artRowIdx < artH) {
        stage[r] = (leftPart || blankLeft) + artLines[artRowIdx];
      } else {
        stage[r] = leftPart;
      }
    }
  } else {
    const artX = Math.max(0, Math.floor((termW - artW) / 2) + state.offsetX);
    const artY = Math.max(0, Math.floor((stageH - artH) / 2) + state.offsetY);
    const prefix = " ".repeat(artX);
    for (let r = 0; r < artH; r++) {
      const y = artY + r;
      if (y >= 0 && y < stageH) stage[y] = prefix + artLines[r];
    }
  }

  const screen = [...stage];
  if (state.layout === "welcome") {
    screen.push(...renderPromptBox(termW));
  }

  if (state.showHud) {
    const layoutLabel = state.layout === "welcome" ? "欢迎台(动态)" : "静态图标";
    const frameLabel = bundle.frames[state.frame]?.label ?? state.frame;
    const cropLabel = bundle.crops[cropId].label;
    const tierLabel = bundle.tiers[tierId].label;
    const modeLabel = state.mode === "quad" ? "四分块 2×2" : "半块 1×2";
    const status = state.toast
      ? ` ✓ ${state.toast} `
      : ` 模式:${layoutLabel} │ 帧:${frameLabel}(${state.frame}) │ 裁切:${cropLabel} │ 尺寸:${tierLabel}[${artW}×${artH}] │ 渲染:${modeLabel} │ 微调:(${state.offsetX},${state.offsetY}) │ 终端:${termW}×${termH} `;
    const keys =
      " [Space]重播入场  [M]欢迎台/图标  [←/→]单步帧  [C]带书/肩领  [+/-]大小  [Tab]四分块/半块  [WASD]微调  [H]藏栏  [P]保存  [Esc/Q]退出 ";
    screen.push(`\x1b[38;2;242;204;118m${padCenter(status, termW)}\x1b[39m`);
    screen.push(`\x1b[38;2;130;142;160m${padCenter(keys, termW)}\x1b[39m`);
  }

  return screen.slice(0, termH);
}

function draw() {
  const termW = out.columns || 160;
  const termH = out.rows || 48;
  const lines = buildFrameLines(termW, termH);
  out.write("\x1b[H" + lines.map((l) => l + "\x1b[K").join("\r\n") + "\x1b[J");
}

function quit() {
  if (closed) return;
  closed = true;
  clearTimers();
  out.off("resize", draw);
  input.off("data", onData);
  input.setRawMode?.(false);
  input.pause();
  out.write("\x1b[?25h\x1b[?1049l");
}

function stepManualFrame(delta: number) {
  clearTimers();
  state.animState = "manual";
  const idx = Math.max(0, FRAME_IDS.indexOf(state.frame));
  state.frame = FRAME_IDS[(idx + delta + FRAME_IDS.length) % FRAME_IDS.length];
  draw();
}

function onData(chunk: string) {
  state.toast = "";
  if (chunk === "\x1b" || chunk === "q" || chunk === "Q" || chunk === "\x03") return quit();
  if (chunk === " ") return playEntrance();
  if (chunk === "m" || chunk === "M") {
    state.layout = state.layout === "welcome" ? "icon" : "welcome";
    if (state.layout === "welcome") return playEntrance();
    clearTimers();
    state.animState = "manual";
    state.frame = IDLE.baseFrame ?? "side_3q";
    return draw();
  }
  if (chunk === "\x1b[D" || chunk === "\x1bOD" || chunk === ",") return stepManualFrame(-1);
  if (chunk === "\x1b[C" || chunk === "\x1bOC" || chunk === ".") return stepManualFrame(1);
  if (chunk >= "1" && chunk <= "4") {
    clearTimers();
    state.animState = "manual";
    state.frame = KEY_POSES[Number(chunk) - 1] ?? "side_3q";
    return draw();
  }
  if (chunk === "c" || chunk === "C") state.cropIdx = (state.cropIdx + 1) % CROP_IDS.length;
  else if (chunk === "+" || chunk === "=" || chunk === "]") {
    if (state.layout === "icon") state.iconTierIdx = Math.min(TIER_IDS.length - 1, state.iconTierIdx + 1);
    else state.tierIdx = Math.min(TIER_IDS.length - 1, state.tierIdx + 1);
  } else if (chunk === "-" || chunk === "_" || chunk === "[") {
    if (state.layout === "icon") state.iconTierIdx = Math.max(0, state.iconTierIdx - 1);
    else state.tierIdx = Math.max(0, state.tierIdx - 1);
  } else if (chunk === "\t") state.mode = state.mode === "quad" ? "half" : "quad";
  else if (chunk === "a" || chunk === "A") state.offsetX -= 2;
  else if (chunk === "d" || chunk === "D") state.offsetX += 2;
  else if (chunk === "w" || chunk === "W" || chunk === "\x1b[A") state.offsetY -= 1;
  else if (chunk === "s" || chunk === "S" || chunk === "\x1b[B") state.offsetY += 1;
  else if (chunk === "0") { state.offsetX = 0; state.offsetY = 0; }
  else if (chunk === "h" || chunk === "H") state.showHud = !state.showHud;
  else if (chunk === "p" || chunk === "P" || chunk === "\r" || chunk === "\n") saveManifest();
  draw();
}

if (!out.isTTY || !input.isTTY) {
  out.write(buildFrameLines(out.columns || 160, out.rows || 48).join("\n") + "\n");
} else {
  out.write("\x1b[?1049h\x1b[?25l");
  input.setRawMode?.(true);
  input.resume();
  input.setEncoding("utf8");
  input.on("data", onData);
  out.on("resize", draw);
  process.on("exit", () => {
    if (!closed) out.write("\x1b[?25h\x1b[?1049l");
  });
  playEntrance();
}
