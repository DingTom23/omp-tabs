// Hidden easter egg: /girl.
// Renders our bookworm girl as a 2x2 Unicode quadrant truecolor TUI sprite
// (with transparent background and mono fallback) in two modes:
//   - "welcome": right-aligned large/XL animated portrait (entrance push-glasses
//     + lens glint -> tilt -> 3/4 settle -> gentle blink/ahoge-sway idle loop)
//     paired with left-side OMP-TABS title & info, sitting cleanly above the
//     bottom prompt area.
//   - "icon": calm medium static portrait for lightweight / compact display.
import { renameSync, writeFileSync } from "node:fs";
import { GIRL_AMBIENT, GIRL_ART, GIRL_ENTRANCE, GIRL_IDLE, GIRL_KEY_POSES } from "./omp-tabs-girl-art.ts";
import { createGirlPetController, type GirlPetController, type PetSessionState } from "./omp-tabs-girl-pet.ts";

export { GIRL_AMBIENT, GIRL_ART, GIRL_ENTRANCE, GIRL_IDLE, GIRL_KEY_POSES };
export { createGirlPetController, type GirlPetController, type PetSessionState };

export const GIRL_QUAD_CHARS = [
  " ", "▘", "▝", "▀",
  "▖", "▌", "▞", "▛",
  "▗", "▚", "▐", "▜",
  "▄", "▙", "▟", "█",
];

export const GIRL_FRAMES = Object.keys(GIRL_ART.md.frames);
const TRANSPARENT = 255;
const RAMP = " .:-=+*#%@";

const LOGO_WIDE = [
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

const decodedTiers = new Map<string, any>();
const truecolorCache = new Map<string, string[]>();

function decodeTier(name: string) {
  let entry = decodedTiers.get(name);
  if (entry) return entry;
  const art = (GIRL_ART as Record<string, any>)[name];
  const rgb: [number, number, number][] = art.palette.map((hex: string) => [
    parseInt(hex.slice(1, 3), 16),
    parseInt(hex.slice(3, 5), 16),
    parseInt(hex.slice(5, 7), 16),
  ]);
  const cells: Record<string, Uint8Array> = {};
  const decodeFrame = (frameId: string): Uint8Array => {
    if (cells[frameId]) return cells[frameId];
    const spec = art.frames[frameId];
    if (spec.raw) {
      const buf = new Uint8Array(Buffer.from(spec.raw, "base64"));
      cells[frameId] = buf;
      return buf;
    }
    const base = new Uint8Array(decodeFrame(spec.base));
    for (const [cellIdx, mask, fg, bg] of spec.p) {
      const off = cellIdx * 3;
      base[off] = mask;
      base[off + 1] = fg;
      base[off + 2] = bg;
    }
    cells[frameId] = base;
    return base;
  };
  for (const frameId of Object.keys(art.frames)) decodeFrame(frameId);
  entry = { art, rgb, cells };
  decodedTiers.set(name, entry);
  return entry;
}

export function pickGirlTier(width: number, height: number, layout: "welcome" | "icon" = "welcome"): "sm" | "md" | "lg" | "xl" {
  // Reserve space for footer hint so her head & ahoge NEVER clip off the top edge
  const usableH = layout === "welcome" ? Math.max(12, height - 2) : Math.max(12, height - 2);
  if (layout === "icon") {
    if (width >= GIRL_ART.md.cols + 4 && usableH >= GIRL_ART.md.rows) return "md";
    return "sm";
  }
  if (width >= GIRL_ART.xl.cols + 6 && usableH >= GIRL_ART.xl.rows) return "xl";
  if (width >= GIRL_ART.lg.cols + 4 && usableH >= GIRL_ART.lg.rows) return "lg";
  if (width >= GIRL_ART.md.cols + 4 && usableH >= GIRL_ART.md.rows) return "md";
  return "sm";
}

function truecolorLines(tier: string, frame: string): string[] {
  const key = `${tier}:${frame}`;
  let lines = truecolorCache.get(key);
  if (lines) return lines;
  const { art, rgb, cells } = decodeTier(tier);
  const buf: Uint8Array = cells[frame] ?? cells.side_3q;
  const cols: number = art.cols;
  const rows: number = art.rows;
  lines = [];
  for (let r = 0; r < rows; r++) {
    let line = "";
    let lastFg = -2;
    let lastBg = -2;
    for (let c = 0; c < cols; c++) {
      const off = (r * cols + c) * 3;
      const mask = buf[off];
      const fg = buf[off + 1];
      const bg = buf[off + 2];
      const codes: string[] = [];
      if (fg !== lastFg) {
        if (fg === TRANSPARENT) codes.push("39");
        else {
          const [r0, g0, b0] = rgb[fg];
          codes.push(`38;2;${r0};${g0};${b0}`);
        }
        lastFg = fg;
      }
      if (bg !== lastBg) {
        if (bg === TRANSPARENT) codes.push("49");
        else {
          const [r1, g1, b1] = rgb[bg];
          codes.push(`48;2;${r1};${g1};${b1}`);
        }
        lastBg = bg;
      }
      if (codes.length) line += `\x1b[${codes.join(";")}m`;
      line += GIRL_QUAD_CHARS[mask] ?? " ";
    }
    lines.push(line + "\x1b[39;49m");
  }
  truecolorCache.set(key, lines);
  return lines;
}

function monoCell(entry: any, frame: string, r: number, c: number) {
  const { art, rgb, cells } = entry;
  const buf: Uint8Array = cells[frame] ?? cells.side_3q;
  const off = (r * art.cols + c) * 3;
  const mask = buf[off];
  const fg = buf[off + 1];
  const bg = buf[off + 2];
  if (mask === 0 || (fg === TRANSPARENT && bg === TRANSPARENT)) return { ch: " ", token: "" };
  const samples: [number, number, number][] = [];
  if (fg !== TRANSPARENT) samples.push(rgb[fg]);
  if (bg !== TRANSPARENT) samples.push(rgb[bg]);
  const red = samples.reduce((s, x) => s + x[0], 0) / samples.length;
  const green = samples.reduce((s, x) => s + x[1], 0) / samples.length;
  const blue = samples.reduce((s, x) => s + x[2], 0) / samples.length;
  const lum = 0.299 * red + 0.587 * green + 0.114 * blue;
  const ch = RAMP[Math.min(RAMP.length - 1, Math.max(0, Math.floor((lum / 256) * RAMP.length)))];
  let token = "dim";
  if (green > red * 1.05 && green > blue * 1.2 && green > 45) token = "success";
  else if (red > green * 1.3 && red > blue * 1.1 && red > 60) token = "error";
  else if (lum > 170) token = "text";
  else if (lum > 90) token = "muted";
  return { ch, token };
}

export function plainGirlArt(frame = "side_3q", tier = "sm"): string[] {
  const resolved = (GIRL_ART as Record<string, any>)[tier] ? tier : "sm";
  const entry = decodeTier(resolved);
  const lines: string[] = [];
  for (let r = 0; r < entry.art.rows; r++) {
    let line = "";
    for (let c = 0; c < entry.art.cols; c++) line += monoCell(entry, frame, r, c).ch;
    lines.push(line.replace(/\s+$/, ""));
  }
  return lines;
}

export function renderGirlArt(tier: string, frame: string, theme?: any): string[] {
  const resolved = (GIRL_ART as Record<string, any>)[tier] ? tier : "md";
  if (theme?.depth === "truecolor") return truecolorLines(resolved, frame);
  const fg = typeof theme?.fg === "function" ? (token: string, text: string) => theme.fg(token, text) : (_t: string, text: string) => text;
  const entry = decodeTier(resolved);
  const lines: string[] = [];
  for (let r = 0; r < entry.art.rows; r++) {
    let line = "";
    let run = "";
    let runToken = "";
    const flush = () => {
      if (!run) return;
      line += runToken ? fg(runToken, run) : run;
      run = "";
    };
    for (let c = 0; c < entry.art.cols; c++) {
      const { ch, token } = monoCell(entry, frame, r, c);
      if (token !== runToken) {
        flush();
        runToken = token;
      }
      run += ch;
    }
    flush();
    lines.push(line);
  }
  return lines;
}

function colorLogoLine(line: string, row: number, truecolor: boolean, fg: (token: string, text: string) => string): string {
  if (!truecolor) return fg("accent", line);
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

function fitText(text: string, maxW: number): string {
  if (Bun.stringWidth(text) <= maxW) return text;
  let out = "";
  for (const ch of [...text]) {
    if (Bun.stringWidth(out + ch) > maxW) break;
    out += ch;
  }
  return out;
}

export function renderGirlScreen(
  frame = "side_3q",
  {
    tier,
    layout = "welcome",
    width = 120,
    height = 40,
    en = true,
    theme,
  }: {
    tier?: "sm" | "md" | "lg" | "xl";
    layout?: "welcome" | "icon";
    width?: number;
    height?: number;
    en?: boolean;
    theme?: any;
  } = {},
): string[] {
  const resolved = tier && (GIRL_ART as Record<string, any>)[tier] ? tier : pickGirlTier(width, height, layout);
  const art = (GIRL_ART as Record<string, any>)[resolved];
  const artLines = renderGirlArt(resolved, frame, theme);
  const truecolor = theme?.depth === "truecolor";
  const fg = typeof theme?.fg === "function" ? (token: string, text: string) => theme.fg(token, text) : (_t: string, text: string) => text;

  const hint = en
    ? "Space replay · M welcome/icon · ← → pose · Esc close"
    : "空格 重播 · M 欢迎台/图标 · ← → 姿势 · Esc 关闭";
  const compactHint = en ? "Space · M · ← → · Esc" : "空格 · M · ← → · Esc";
  const hintLine = Bun.stringWidth(hint) <= width ? hint : compactHint;
  const padCenter = (plain: string) => " ".repeat(Math.max(0, Math.floor((width - Bun.stringWidth(plain)) / 2)));

  const footerRows = height >= art.rows + 2 ? 1 : 0;
  const stageH = Math.max(art.rows, height - footerRows);
  const stage: string[] = new Array(stageH).fill("");

  if (layout === "welcome" && width >= art.cols + 32) {
    // Right-aligned girl sitting cleanly on the lower edge, left side holds title + info
    const rightMargin = Math.max(2, Math.floor(width * 0.04));
    const artX = Math.max(0, width - art.cols - rightMargin);
    const artY = Math.max(0, stageH - art.rows);

    const leftAreaW = Math.max(0, artX - 4);
    const leftPad = Math.max(3, Math.floor(leftAreaW * 0.10));
    const usableLeftW = Math.max(0, leftAreaW - leftPad);

    const logoLines = usableLeftW >= 68 ? LOGO_WIDE : usableLeftW >= 36 ? LOGO_COMPACT : [];
    const infoLines = en
      ? [
          { token: "text", rgb: "238;226;206", text: "Multi-tab AI Workspace · Terminal Orchestrator" },
          { token: "success", rgb: "150;178;132", text: "Tabs · Memory · Subsessions · Themes" },
          { token: "dim", rgb: "130;142;160", text: "Space replay · M icon mode · Esc return to prompt" },
        ]
      : [
          { token: "text", rgb: "238;226;206", text: "多标签 AI 终端工作台 · OMP-TABS" },
          { token: "success", rgb: "150;178;132", text: "多标签 · 记忆 · 子会话 · 主题联动" },
          { token: "dim", rgb: "130;142;160", text: "空格 重播入场 · M 切静态图标 · Esc 返回输入" },
        ];

    const leftBlockH = logoLines.length + (logoLines.length ? 3 : 0) + infoLines.length * 2;
    const leftStartY = Math.max(1, Math.floor((stageH - leftBlockH) * 0.42));
    const leftRendered = new Map<number, string>();

    if (usableLeftW >= 24) {
      let ry = leftStartY;
      for (let i = 0; i < logoLines.length && ry < stageH; i++, ry++) {
        const raw = logoLines[i];
        const w = Bun.stringWidth(raw);
        leftRendered.set(
          ry,
          " ".repeat(leftPad) + colorLogoLine(raw, i, truecolor, fg) + " ".repeat(Math.max(0, artX - leftPad - w)),
        );
      }
      if (logoLines.length && ry + 1 < stageH) {
        ry += 1;
        const barW = Math.min(usableLeftW, 44);
        const bar = "━━━ ✦ " + "━".repeat(Math.max(4, barW - 10)) + " ✦ ━━━";
        const bw = Bun.stringWidth(bar);
        const styledBar = truecolor ? `\x1b[38;2;182;66;80m${bar}\x1b[39m` : fg("error", bar);
        leftRendered.set(ry, " ".repeat(leftPad) + styledBar + " ".repeat(Math.max(0, artX - leftPad - bw)));
        ry += 2;
      }
      for (const item of infoLines) {
        if (ry >= stageH) break;
        const txt = fitText(item.text, usableLeftW);
        const tw = Bun.stringWidth(txt);
        const styled = truecolor ? `\x1b[38;2;${item.rgb}m${txt}\x1b[39m` : fg(item.token, txt);
        leftRendered.set(ry, " ".repeat(leftPad) + styled + " ".repeat(Math.max(0, artX - leftPad - tw)));
        ry += 2;
      }
    }

    const blankLeft = " ".repeat(artX);
    for (let r = 0; r < stageH; r++) {
      const leftPart = leftRendered.get(r) ?? "";
      const artRow = r - artY;
      stage[r] = artRow >= 0 && artRow < art.rows ? (leftPart || blankLeft) + artLines[artRow] : leftPart;
    }
  } else {
    // Centered portrait (icon mode or narrow terminal fallback)
    const artX = Math.max(0, Math.floor((width - art.cols) / 2));
    const artY = Math.max(0, Math.floor((stageH - art.rows) / 2));
    const prefix = " ".repeat(artX);
    for (let r = 0; r < art.rows; r++) {
      const y = artY + r;
      if (y >= 0 && y < stageH) stage[y] = prefix + artLines[r];
    }
  }

  if (footerRows) {
    stage.push(padCenter(hintLine) + fg("dim", hintLine));
  }
  return stage.slice(0, height);
}

export function pickIdleSequence(rand = Math.random) {
  const seqs = GIRL_IDLE.sequences ?? [];
  if (!seqs.length) return null;
  const total = seqs.reduce((sum: number, item: any) => sum + (item.weight ?? 1), 0);
  let r = rand() * total;
  for (const item of seqs) {
    r -= item.weight ?? 1;
    if (r <= 0) return item;
  }
  return seqs[0];
}

export function installGirl(pi: any, options: any = {}) {
  if (typeof pi?.registerCommand !== "function") return false;
  const readEnv = () => options.env ?? process.env;
  const rand = options.random ?? Math.random;
  const channel: string = options.channel ?? "";
  const pet: GirlPetController = options.pet ?? createGirlPetController({
    enabled: readEnv().OMP_TABS_GIRL_PET === "1",
    rand,
  });

  const sendGoGirlCmd = (cmd: string) => {
    if (!channel) return false;
    try {
      const tmp = channel + ".girl.tmp";
      writeFileSync(tmp, cmd, { mode: 0o600 });
      renameSync(tmp, channel + ".girl");
      return true;
    } catch {
      return false;
    }
  };

  pi.registerCommand("girl", {
    description: readEnv().OMP_TABS_LANG === "zh"
      ? "像素书虫少女：/girl [auto | welcome | pet | off | replay | icon]"
      : "Pixel bookworm girl: /girl [auto | welcome | pet | off | replay | icon]",
    handler: async (args: any, ctx: any) => {
      const tokens = String(args ?? "").trim().toLowerCase().split(/\s+/).filter(Boolean);
      const en = tokens.includes("en") ? true : (tokens.includes("zh") || tokens.includes("中文")) ? false : readEnv().OMP_TABS_LANG !== "zh";

      // When running inside the Go omp-tabs compositor, route live mode toggles
      // straight to Go's zero-flicker transparent overlay engine!
      if (channel && tokens.length > 0 && !tokens.includes("overlay") && !tokens.includes("icon") && !tokens.includes("static")) {
        const goCmd = tokens.find((t) => ["auto", "welcome", "pet", "chibi", "off", "replay"].includes(t));
        if (goCmd && sendGoGirlCmd(goCmd === "chibi" ? "pet" : goCmd)) {
          const labelsZh: Record<string, string> = {
            auto: "已切回自动模式：空会话右侧大立绘，聊天后变身屋顶 Q 版小人！",
            welcome: "已切到欢迎大立绘模式（空会话右侧透明展示）",
            pet: "Q 版书虫小人已跳上输入框屋顶透明巡逻！",
            chibi: "Q 版书虫小人已跳上输入框屋顶透明巡逻！",
            off: "已隐藏像素书虫少女（随时 /girl auto 召回）",
            replay: "重播书虫少女入场演出！",
          };
          const labelsEn: Record<string, string> = {
            auto: "Girl mode: auto (welcome portrait on empty tab, chibi rooftop pet while chatting).",
            welcome: "Girl mode: welcome portrait on empty right pane.",
            pet: "Girl mode: mini chibi pet roaming transparently on the Prompt roof!",
            chibi: "Girl mode: mini chibi pet roaming transparently on the Prompt roof!",
            off: "Pixel bookworm girl hidden (/girl auto to summon back).",
            replay: "Replaying bookworm girl entrance!",
          };
          ctx?.ui?.notify?.(en ? labelsEn[goCmd] : labelsZh[goCmd], "info");
          return;
        }
      }

      if (tokens.includes("pet") || tokens.includes("chibi")) {
        const next = tokens.includes("off") ? false : tokens.includes("on") ? true : !pet.isEnabled();
        pet.setEnabled(next, ctx);
        ctx?.ui?.notify?.(
          next
            ? (en ? "Chibi bookworm pet is now roaming above your prompt!" : "Q版书虫小人已跳上输入框屋顶开始巡逻！")
            : (en ? "Chibi bookworm pet tucked away." : "Q版书虫小人已收起。"),
          "info",
        );
        return;
      }
      const initialLayout: "welcome" | "icon" = tokens.includes("icon") || tokens.includes("static") ? "icon" : "welcome";

      const schedule = options.schedule ?? ((fn: () => void, ms: number) => {
        const timer = setTimeout(fn, ms);
        timer?.unref?.();
        return timer;
      });
      const cancel = options.cancel ?? ((timer: any) => clearTimeout(timer));

      if (ctx?.mode === "tui" && typeof ctx?.ui?.custom === "function") {
        await ctx.ui.custom((ui: any, theme: any, _kb: any, done: () => void) => {
          let layout: "welcome" | "icon" = initialLayout;
          let frame: string = layout === "welcome" ? GIRL_ENTRANCE[0].frame : GIRL_IDLE.baseFrame;
          let closed = false;
          let manual = layout === "icon";
          let waveIdx = 0;
          let timers: any[] = [];

          const clearTimers = () => {
            for (const t of timers) cancel(t);
            timers = [];
          };
          const after = (ms: number, fn: () => void) => {
            const t = schedule(() => {
              timers = timers.filter((x) => x !== t);
              if (!closed) fn();
            }, ms);
            timers.push(t);
          };

          const startAmbientLoop = () => {
            clearTimers();
            if (closed || layout !== "welcome" || manual) return;
            const waveFrames: string[] = GIRL_AMBIENT?.frames?.length ? GIRL_AMBIENT.frames : [GIRL_IDLE.baseFrame];
            const stepMs: number = GIRL_AMBIENT?.stepMs ?? 220;
            frame = waveFrames[waveIdx % waveFrames.length];
            ui.requestRender?.();

            let active = true;
            const tickWave = () => {
              if (closed || !active || layout !== "welcome" || manual) return;
              waveIdx = (waveIdx + 1) % waveFrames.length;
              frame = waveFrames[waveIdx];
              ui.requestRender?.();
              after(stepMs, tickWave);
            };
            after(stepMs, tickWave);

            const minMs = GIRL_IDLE.minIntervalMs ?? 2800;
            const maxMs = GIRL_IDLE.maxIntervalMs ?? 5000;
            const wait = Math.round(minMs + rand() * (maxMs - minMs));
            after(wait, () => {
              if (layout !== "welcome" || manual) return;
              const seq = pickIdleSequence(rand);
              if (!seq) return;
              active = false;
              clearTimers();
              const runStep = (idx: number) => {
                const step = seq.steps[idx];
                if (!step) return startAmbientLoop();
                frame = step.frame;
                ui.requestRender?.();
                if (step.ms > 0 && idx < seq.steps.length - 1) after(step.ms, () => runStep(idx + 1));
                else startAmbientLoop();
              };
              runStep(0);
            });
          };

          const playEntrance = () => {
            clearTimers();
            if (layout !== "welcome") {
              manual = true;
              frame = GIRL_IDLE.baseFrame;
              ui.requestRender?.();
              return;
            }
            manual = false;
            const runStep = (idx: number) => {
              const step = GIRL_ENTRANCE[idx];
              if (!step) return startAmbientLoop();
              frame = step.frame;
              ui.requestRender?.();
              if (step.ms > 0 && idx < GIRL_ENTRANCE.length - 1) after(step.ms, () => runStep(idx + 1));
              else startAmbientLoop();
            };
            runStep(0);
          };

          if (layout === "welcome") playEntrance();

          return {
            render(width: number) {
              return renderGirlScreen(frame, {
                layout,
                width,
                height: ui.size?.().rows ?? 36,
                en,
                theme,
              });
            },
            handleInput(key: string) {
              if (closed) return;
              if (/^(?:\x1b|\x1b\[27(?:;1)?u|q|Q|\x03)$/.test(key)) {
                closed = true;
                clearTimers();
                done();
                return;
              }
              if (key === " " || key === "\r" || key === "\n" || key === "\x1b[13u") {
                playEntrance();
                return;
              }
              if (key === "m" || key === "M") {
                layout = layout === "welcome" ? "icon" : "welcome";
                if (layout === "welcome") playEntrance();
                else {
                  clearTimers();
                  manual = true;
                  frame = GIRL_IDLE.baseFrame;
                  ui.requestRender?.();
                }
                return;
              }
              if (key === "\x1b[D" || key === "\x1bOD" || key === "\x1b[C" || key === "\x1bOC") {
                clearTimers();
                manual = true;
                const delta = (key === "\x1b[D" || key === "\x1bOD") ? -1 : 1;
                const cur = Math.max(0, GIRL_KEY_POSES.indexOf(frame));
                frame = GIRL_KEY_POSES[(cur + delta + GIRL_KEY_POSES.length) % GIRL_KEY_POSES.length];
                ui.requestRender?.();
              }
            },
            dispose() {
              closed = true;
              clearTimers();
            },
          };
        }, { overlay: true, fullscreen: true });
        return;
      }
      ctx?.ui?.notify?.(plainGirlArt("side_3q", "sm").join("\n"), "info");
    },
  });
  return pet;
}

// Standalone OMP extension entry:
//   omp --no-session --no-extensions --extension=<path to this file>
export default function girlExtension(pi: any) {
  return installGirl(pi, { env: process.env });
}
