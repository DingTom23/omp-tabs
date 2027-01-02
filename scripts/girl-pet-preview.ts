#!/usr/bin/env bun
// Interactive Prompt-Rooftop playground for the mini chibi bookworm pet!
// Type directly into the Prompt box at the bottom and watch her react live:
//   - Type characters  : she trots over and peeks curiously with `?`
//   - Press Enter      : simulates AI working (busy reading + sparkles) -> Done (happy jump!)
//   - Ctrl+1 / F1      : autonomous roam (walk / read / hop / nap)
//   - Ctrl+2 / F2      : sit & read book
//   - Ctrl+3 / F3      : sleepy nap (zZ)
//   - Ctrl+4 / F4      : AI working mode
//   - Ctrl+5 / F5      : approval waiting alert (`!`)
//   - Tab              : force happy jump!
//   - Esc / Ctrl+C     : quit
import { GirlPetEngine, PET_ROWS, PET_WIDTH } from "../extension/src/omp-tabs-girl-pet.ts";

const out = process.stdout;
const input = process.stdin;
const truecolor =
  /truecolor|24bit/i.test(process.env.COLORTERM ?? "")
  || /^(kitty|wezterm|alacritty|ghostty)$/i.test(process.env.TERM_PROGRAM ?? "")
  || /kitty|wezterm|alacritty|direct/i.test(process.env.TERM ?? "")
  || Boolean(process.env.WT_SESSION);

const engine = new GirlPetEngine({ width: Math.max(PET_WIDTH + 10, (out.columns || 100) - 4) });
let draft = "";
let mockJobTimer: ReturnType<typeof setTimeout> | null = null;
let statusNote = "自由巡逻中 — 直接打字看她跑过来偷看，按回车模拟 AI 干活！";
let closed = false;

function padCenter(text: string, width: number): string {
  const w = Bun.stringWidth(text);
  return " ".repeat(Math.max(0, Math.floor((width - w) / 2))) + text;
}

function draw() {
  const termW = out.columns || 100;
  const termH = out.rows || 24;
  const margin = 2;
  const boxW = Math.max(30, termW - margin * 2);
  const innerW = boxW - 2;
  const pad = " ".repeat(margin);

  const petLines = engine.renderLines({ width: boxW, truecolor });

  const border = "\x1b[38;2;96;110;132m";
  const accent = "\x1b[38;2;244;206;106m";
  const textCol = "\x1b[38;2;236;228;214m";
  const muted = "\x1b[38;2;126;138;158m";
  const green = "\x1b[38;2;136;173;76m";
  const reset = "\x1b[39m";

  const promptContent = draft.length > 0
    ? `${accent}❯${reset} ${textCol}${draft}█${reset}`
    : `${accent}❯${reset} ${muted}直接在这里打字测试小人互动，按回车模拟任务运行…${reset}`;
  const visibleLen = draft.length > 0
    ? 2 + Bun.stringWidth(draft) + 1
    : 2 + Bun.stringWidth("直接在这里打字测试小人互动，按回车模拟任务运行…");
  const fill = " ".repeat(Math.max(0, innerW - 2 - visibleLen));

  const promptBox = [
    `${pad}${border}╭${"─".repeat(innerW)}╮${reset}`,
    `${pad}${border}│${reset} ${promptContent}${fill} ${border}│${reset}`,
    `${pad}${border}╰${"─".repeat(innerW)}╯${reset}`,
  ];

  const hud1 = ` 状态:${engine.sessionState} │ 动作:${engine.activity} │ 坐标:x=${engine.x} │ ${statusNote} `;
  const hud2 = " [直接打字]偷看  [Enter]模拟干活→完成跳跃  [Tab]原地蹦  [F1]自由逛 [F2]看书 [F3]打盹 [F4]忙碌 [F5]提醒  [Esc]退出 ";

  // Position the Prompt rooftop nicely in the lower-middle of the screen
  const block = [
    ...petLines.map((l) => pad + l),
    ...promptBox,
    "",
    `${green}${padCenter(hud1, termW)}${reset}`,
    `${muted}${padCenter(hud2, termW)}${reset}`,
  ];

  const topPad = Math.max(1, termH - block.length - 1);
  const screen = [...new Array(topPad).fill(""), ...block].slice(0, termH);
  out.write("\x1b[H" + screen.map((l) => l + "\x1b[K").join("\r\n") + "\x1b[J");
}

function quit() {
  if (closed) return;
  closed = true;
  if (mockJobTimer) clearTimeout(mockJobTimer);
  clearInterval(tickTimer);
  out.off("resize", draw);
  input.off("data", onData);
  input.setRawMode?.(false);
  input.pause();
  out.write("\x1b[?25h\x1b[?1049l");
}

function onData(chunk: string) {
  if (chunk === "\x1b" || chunk === "\x03") return quit();
  if (chunk === "\t") {
    engine.forceAction("jump", 6);
    statusNote = "原地开心蹦一下！";
    return draw();
  }
  // Function keys F1..F5 (xterm & VT sequences)
  if (chunk === "\x1bOP" || chunk === "\x1b[11~") {
    if (mockJobTimer) clearTimeout(mockJobTimer);
    draft = "";
    engine.setSessionState("idle");
    engine.forceAction("walk", 24);
    statusNote = "恢复自由巡逻！";
    return draw();
  }
  if (chunk === "\x1bOQ" || chunk === "\x1b[12~") {
    if (mockJobTimer) clearTimeout(mockJobTimer);
    engine.setSessionState("idle");
    engine.forceAction("read", 40);
    statusNote = "坐下看迷你绿皮书～";
    return draw();
  }
  if (chunk === "\x1bOR" || chunk === "\x1b[13~") {
    if (mockJobTimer) clearTimeout(mockJobTimer);
    engine.setSessionState("idle");
    engine.forceAction("sleep", 50);
    statusNote = "靠着书打盹中 zZ…";
    return draw();
  }
  if (chunk === "\x1bOS" || chunk === "\x1b[14~") {
    if (mockJobTimer) clearTimeout(mockJobTimer);
    engine.setSessionState("working");
    statusNote = "模拟 AI 干活中（哒哒哒忙碌翻书）";
    return draw();
  }
  if (chunk === "\x1b[15~") {
    if (mockJobTimer) clearTimeout(mockJobTimer);
    engine.setSessionState("waiting");
    statusNote = "模拟等待审批（挥手提醒 ！）";
    return draw();
  }
  if (chunk === "\r" || chunk === "\n") {
    if (mockJobTimer) clearTimeout(mockJobTimer);
    draft = "";
    engine.setSessionState("working");
    statusNote = "已发送指令！AI 干活中（3秒后完成庆祝跳跃）…";
    mockJobTimer = setTimeout(() => {
      if (closed) return;
      engine.setSessionState("done");
      statusNote = "任务完成！开心连跳庆祝 ✨";
      draw();
    }, 3000);
    return draw();
  }
  if (chunk === "\x7f" || chunk === "\b") {
    draft = [...draft].slice(0, -1).join("");
    engine.setSessionState(draft.length > 0 ? "typing" : "idle");
    statusNote = draft.length > 0 ? "正在打字，小人跑过来看你写啥！" : "清空输入框，继续自由巡逻～";
    return draw();
  }
  // Printable typing into the mock Prompt box
  if (!chunk.startsWith("\x1b") && chunk >= " ") {
    draft += chunk;
    if (draft.length > 50) draft = draft.slice(-50);
    engine.setSessionState("typing");
    statusNote = "正在打字，小人跑过来看你写啥！";
    return draw();
  }
}

const tickTimer = setInterval(() => {
  if (closed) return;
  engine.step();
  draw();
}, 190);

if (!out.isTTY || !input.isTTY) {
  clearInterval(tickTimer);
  out.write(engine.renderLines({ width: 80, truecolor: true }).join("\n") + "\n");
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
  draw();
}
