// Mini 2D pixel-game chibi bookworm pet that runs along the top border of the
// OMP Prompt input box via `ui.setWidget(..., { placement: "aboveEditor" })`.
// Total height: 7 terminal rows (14 half-block pixels) — ultra-compact!
import { PET_HEIGHT, PET_PALETTE, PET_SPRITES, PET_WIDTH } from "./omp-tabs-girl-pet-art.ts";

export { PET_HEIGHT, PET_PALETTE, PET_SPRITES, PET_WIDTH };
export const GIRL_PET_WIDGET_KEY = "omp-tabs-girl-pet";
export const PET_ROWS = PET_HEIGHT / 2; // 7 terminal rows

export type PetSessionState = "idle" | "typing" | "working" | "waiting" | "done";
export type PetActivity = "idle" | "walk" | "read" | "sleep" | "yawn" | "wave" | "dance" | "jump" | "peek" | "busy" | "alert";

const RGB_MAP: Record<string, [number, number, number]> = {};
for (const [sym, hex] of Object.entries(PET_PALETTE)) {
  RGB_MAP[sym] = [
    parseInt(hex.slice(1, 3), 16),
    parseInt(hex.slice(3, 5), 16),
    parseInt(hex.slice(5, 7), 16),
  ];
}

const spriteCache = new Map<string, string[]>();

export function renderPetSprite(name: string, { flipX = false, truecolor = true }: { flipX?: boolean; truecolor?: boolean } = {}): string[] {
  const key = `${name}:${flipX ? "L" : "R"}:${truecolor ? "tc" : "mono"}`;
  const cached = spriteCache.get(key);
  if (cached) return cached;

  const grid = PET_SPRITES[name] ?? PET_SPRITES.idle;
  const lines: string[] = [];
  for (let r = 0; r < PET_ROWS; r++) {
    const topRow = grid[r * 2];
    const botRow = grid[r * 2 + 1];
    let out = "";
    let lastFg = "";
    let lastBg = "";
    for (let x = 0; x < PET_WIDTH; x++) {
      const sx = flipX ? PET_WIDTH - 1 - x : x;
      const t = topRow[sx];
      const b = botRow[sx];
      const tVis = t !== "." && Boolean(RGB_MAP[t]);
      const bVis = b !== "." && Boolean(RGB_MAP[b]);
      if (!truecolor) {
        out += (!tVis && !bVis) ? " " : (tVis && bVis) ? "█" : tVis ? "▀" : "▄";
        continue;
      }
      let ch = " ";
      let fg = "39";
      let bg = "49";
      if (tVis && !bVis) {
        const [r0, g0, b0] = RGB_MAP[t];
        ch = "▀";
        fg = `38;2;${r0};${g0};${b0}`;
      } else if (!tVis && bVis) {
        const [r1, g1, b1] = RGB_MAP[b];
        ch = "▄";
        fg = `38;2;${r1};${g1};${b1}`;
      } else if (tVis && bVis) {
        const [r0, g0, b0] = RGB_MAP[t];
        const [r1, g1, b1] = RGB_MAP[b];
        ch = "▀";
        fg = `38;2;${r0};${g0};${b0}`;
        bg = `48;2;${r1};${g1};${b1}`;
      }
      const codes: string[] = [];
      if (fg !== lastFg) { codes.push(fg); lastFg = fg; }
      if (bg !== lastBg) { codes.push(bg); lastBg = bg; }
      if (codes.length) out += `\x1b[${codes.join(";")}m`;
      out += ch;
    }
    lines.push(truecolor ? out + "\x1b[39;49m" : out);
  }
  spriteCache.set(key, lines);
  return lines;
}

export interface PetEngineOptions {
  width?: number;
  rand?: () => number;
}

export class GirlPetEngine {
  x: number;
  facing: -1 | 1 = 1;
  activity: PetActivity = "walk";
  sessionState: PetSessionState = "idle";
  tickCount = 0;
  stateTicks = 0;
  stateDuration = 16;
  idleTicksSinceInput = 0;
  celebrateTicks = 0;
  private targetX: number | null = null;
  private rand: () => number;
  width: number;

  constructor(options: PetEngineOptions = {}) {
    this.width = Math.max(PET_WIDTH + 6, options.width ?? 100);
    this.rand = options.rand ?? Math.random;
    this.x = Math.max(2, Math.floor((this.width - PET_WIDTH) * 0.65));
    this.facing = -1;
    this.pickNextAutonomous();
  }

  setWidth(width: number) {
    this.width = Math.max(PET_WIDTH + 4, width);
    const maxX = Math.max(2, this.width - PET_WIDTH - 2);
    if (this.x > maxX) this.x = maxX;
  }

  setSessionState(next: PetSessionState) {
    const prev = this.sessionState;
    this.sessionState = next;
    if (next === "typing") {
      this.idleTicksSinceInput = 0;
      if (prev !== "typing") {
        // Trot toward the left side of the prompt to peek curiously!
        this.targetX = Math.min(Math.max(4, Math.floor(this.width * 0.18)), Math.max(4, this.width - PET_WIDTH - 4));
      }
    } else if (next === "done" && prev !== "done") {
      this.celebrateTicks = 10;
      this.idleTicksSinceInput = 0;
      this.activity = "jump";
      this.stateTicks = 0;
    } else if (next === "working" || next === "waiting") {
      this.idleTicksSinceInput = 0;
    }
  }

  forceAction(action: PetActivity, durationTicks = 24) {
    this.activity = action;
    this.stateTicks = 0;
    this.stateDuration = durationTicks;
    if (action === "walk") {
      this.facing = this.x > this.width / 2 ? -1 : 1;
    }
  }

  private pickNextAutonomous() {
    this.stateTicks = 0;
    const r = this.rand();
    if (this.activity === "yawn") {
      this.activity = "sleep";
      this.stateDuration = 28 + Math.floor(this.rand() * 24);
      return;
    }
    if (this.idleTicksSinceInput > 75 && r < 0.48) {
      this.activity = "yawn";
      this.stateDuration = 6;
      return;
    }
    if (r < 0.42) {
      this.activity = "walk";
      const minX = 2;
      const maxX = Math.max(minX + 2, this.width - PET_WIDTH - 2);
      if (this.x <= minX + 6) this.facing = 1;
      else if (this.x >= maxX - 6) this.facing = -1;
      else this.facing = this.rand() < 0.5 ? -1 : 1;
      this.stateDuration = 14 + Math.floor(this.rand() * 26);
    } else if (r < 0.68) {
      this.activity = "read";
      this.stateDuration = 20 + Math.floor(this.rand() * 20);
    } else if (r < 0.80) {
      this.activity = "wave";
      this.stateDuration = 10;
    } else if (r < 0.92) {
      this.activity = "idle";
      this.stateDuration = 10 + Math.floor(this.rand() * 14);
    } else {
      this.activity = "jump";
      this.stateDuration = 6;
    }
  }

  step() {
    this.tickCount++;
    this.stateTicks++;
    const minX = 2;
    const maxX = Math.max(minX, this.width - PET_WIDTH - 2);

    // 1. Celebratory jump after task finishes
    if (this.celebrateTicks > 0) {
      this.celebrateTicks--;
      this.activity = this.celebrateTicks % 2 === 1 ? "jump" : "idle";
      if (this.celebrateTicks === 0 && this.sessionState === "done") {
        this.sessionState = "idle";
        this.pickNextAutonomous();
      }
      return;
    }

    // 2. Waiting for approval -> bounce & wave alert!
    if (this.sessionState === "waiting") {
      this.activity = "alert";
      return;
    }

    // 3. AI working -> focused busy pacing / reading with sparkles!
    if (this.sessionState === "working") {
      this.activity = "busy";
      // Gently patrol back and forth while busy reading
      if (this.tickCount % 3 === 0) {
        this.x += this.facing;
        if (this.x <= minX) { this.x = minX; this.facing = 1; }
        else if (this.x >= maxX) { this.x = maxX; this.facing = -1; }
      }
      return;
    }

    // 4. User typing -> trot over near the prompt cursor & peek curiously!
    if (this.sessionState === "typing") {
      const target = this.targetX ?? minX + 4;
      if (Math.abs(this.x - target) > 2) {
        this.activity = "walk";
        this.facing = target > this.x ? 1 : -1;
        this.x = Math.max(minX, Math.min(maxX, this.x + this.facing * 2));
      } else {
        this.activity = "peek";
        this.facing = 1;
      }
      return;
    }

    // 5. Autonomous roaming, sitting to read, hopping, and napping!
    this.idleTicksSinceInput++;
    if (this.activity === "walk") {
      this.x += this.facing;
      if (this.x <= minX) {
        this.x = minX;
        this.facing = 1;
        if (this.rand() < 0.45) this.pickNextAutonomous();
      } else if (this.x >= maxX) {
        this.x = maxX;
        this.facing = -1;
        if (this.rand() < 0.45) this.pickNextAutonomous();
      }
    }
    if (this.stateTicks >= this.stateDuration) {
      this.pickNextAutonomous();
    }
  }

  currentSpriteName(): string {
    const t = this.tickCount;
    switch (this.activity) {
      case "walk": {
        const frames = ["walk1", "walk2", "walk3", "walk4"];
        return frames[t % 4];
      }
      case "read": {
        const frames = ["read1", "read2", "read3"];
        return frames[Math.floor(t / 5) % 3];
      }
      case "sleep":
        return Math.floor(t / 4) % 2 === 0 ? "sleep1" : "sleep2";
      case "yawn":
        return "yawn";
      case "wave":
        return Math.floor(t / 2) % 2 === 0 ? "wave1" : "wave2";
      case "dance":
        return "dance";
      case "jump":
        return t % 2 === 0 ? "jump" : "idle";
      case "peek":
        return "peek";
      case "alert":
        return t % 3 === 0 ? "jump" : "alert";
      case "busy":
        return Math.floor(t / 2) % 2 === 0 ? "busy1" : "busy2";
      case "idle":
      default:
        return t % 17 === 0 ? "blink" : "idle";
    }
  }

  renderLines({ width, truecolor = true }: { width?: number; truecolor?: boolean } = {}): string[] {
    if (width) this.setWidth(width);
    const spriteName = this.currentSpriteName();
    const flipX = this.facing < 0;
    const spriteLines = renderPetSprite(spriteName, { flipX, truecolor });
    const leftPad = " ".repeat(Math.max(0, Math.min(this.x, Math.max(0, this.width - PET_WIDTH))));
    return spriteLines.map((line) => leftPad + line);
  }
}

export interface GirlPetController {
  isEnabled(): boolean;
  setEnabled(on: boolean, ctx?: any): boolean;
  toggle(ctx?: any): boolean;
  poll(ctx?: any, state?: PetSessionState): void;
  dispose(): void;
}

export function createGirlPetController(options: {
  enabled?: boolean;
  truecolor?: boolean;
  intervalMs?: number;
  rand?: () => number;
} = {}): GirlPetController {
  let enabled = Boolean(options.enabled);
  const truecolor = options.truecolor ?? true;
  const intervalMs = options.intervalMs ?? 200;
  const engine = new GirlPetEngine({ rand: options.rand });
  let ownerCtx: any = null;
  let timer: any = null;
  let lastRenderKey = "";
  let widgetMounted = false;

  const clearWidget = () => {
    if (!widgetMounted) return;
    try {
      ownerCtx?.ui?.setWidget?.(GIRL_PET_WIDGET_KEY, undefined);
    } catch {}
    widgetMounted = false;
    lastRenderKey = "";
  };

  const stopTimer = () => {
    if (timer) {
      clearInterval(timer);
      timer = null;
    }
  };

  const drawNow = () => {
    if (!enabled || !ownerCtx?.ui?.setWidget) return;
    const cols = ownerCtx.ui?.size?.()?.cols ?? process.stdout.columns ?? 100;
    const lines = engine.renderLines({ width: Math.max(PET_WIDTH + 6, cols - 4), truecolor });
    const key = lines.join("\n");
    if (key === lastRenderKey) return;
    lastRenderKey = key;
    try {
      ownerCtx.ui.setWidget(GIRL_PET_WIDGET_KEY, lines, { placement: "aboveEditor" });
      widgetMounted = true;
    } catch {}
  };

  const startTimer = () => {
    if (timer || !enabled || !ownerCtx?.ui?.setWidget) return;
    drawNow();
    timer = setInterval(() => {
      if (!enabled || !ownerCtx?.ui?.setWidget) return;
      engine.step();
      drawNow();
    }, intervalMs);
    timer?.unref?.();
  };

  return {
    isEnabled: () => enabled,
    setEnabled(on: boolean, ctx?: any) {
      if (ctx) ownerCtx = ctx;
      enabled = on;
      if (enabled) {
        startTimer();
      } else {
        stopTimer();
        clearWidget();
      }
      return enabled;
    },
    toggle(ctx?: any) {
      return this.setEnabled(!enabled, ctx);
    },
    poll(ctx?: any, state?: PetSessionState) {
      if (ctx) ownerCtx = ctx;
      if (!enabled) return;
      if (state) engine.setSessionState(state);
      if (!timer && ownerCtx?.ui?.setWidget) startTimer();
    },
    dispose() {
      stopTimer();
      clearWidget();
      ownerCtx = null;
    },
  };
}
