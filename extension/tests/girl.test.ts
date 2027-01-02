import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test } from "bun:test";
import girlExtension, {
  GIRL_AMBIENT,
  GIRL_ART,
  GIRL_ENTRANCE,
  GIRL_FRAMES,
  GIRL_IDLE,
  GIRL_KEY_POSES,
  GIRL_QUAD_CHARS,
  installGirl,
  pickGirlTier,
  plainGirlArt,
  renderGirlArt,
  renderGirlScreen,
} from "../src/omp-tabs-girl.ts";
import {
  GIRL_PET_WIDGET_KEY,
  GirlPetEngine,
  PET_ROWS,
  PET_SPRITES,
  PET_WIDTH,
  createGirlPetController,
  renderPetSprite,
} from "../src/omp-tabs-girl-pet.ts";

const stripAnsi = (text: string) => text.replace(/\x1b\[[0-9;]*m/g, "");
const truecolor = { depth: "truecolor", fg: (_token: string, text: string) => text };

function fakeClock() {
  let next = 1;
  const items = new Map<number, { fn: () => void; ms: number }>();
  return {
    schedule(fn: () => void, ms: number) {
      const id = next++;
      items.set(id, { fn, ms });
      return id;
    },
    cancel(id: number) {
      items.delete(id);
    },
    pending() {
      return [...items.values()];
    },
    fireNext() {
      const first = items.entries().next().value;
      if (!first) throw new Error("no scheduled timer");
      const [id, item] = first;
      items.delete(id);
      item.fn();
      return item.ms;
    },
  };
}

test("all four size tiers decode cleanly with sparse-diff animation frames", () => {
  expect(Object.keys(GIRL_ART)).toEqual(["sm", "md", "lg", "xl"]);
  expect(GIRL_FRAMES).toContain("peek");
  expect(GIRL_FRAMES).toContain("front");
  expect(GIRL_FRAMES).toContain("front_push");
  expect(GIRL_FRAMES).toContain("front_glint2");
  expect(GIRL_FRAMES).toContain("cheek");
  expect(GIRL_FRAMES).toContain("shh");
  expect(GIRL_FRAMES).toContain("side_3q");
  expect(GIRL_FRAMES).toContain("side_3q_blink");
  expect(GIRL_FRAMES).toContain("side_3q_wave0");
  expect(GIRL_FRAMES).toContain("side_3q_wave4");
  expect(GIRL_FRAMES).toContain("front_glint3");
  expect(GIRL_AMBIENT.frames.length).toBe(8);

  for (const tier of ["sm", "md", "lg", "xl"] as const) {
    const art = GIRL_ART[tier];
    const open = renderGirlArt(tier, "side_3q", truecolor);
    const blink = renderGirlArt(tier, "side_3q_blink", truecolor);
    const wave0 = renderGirlArt(tier, "side_3q_wave0", truecolor);
    const wave3 = renderGirlArt(tier, "side_3q_wave3", truecolor);
    expect(open.length).toBe(art.rows);
    expect(blink.length).toBe(art.rows);
    expect(stripAnsi(open[Math.floor(art.rows / 2)]).length).toBe(art.cols);
    // Blink & hair-breeze waves must differ while keeping frame dimensions locked
    expect(blink.join("\n")).not.toBe(open.join("\n"));
    expect(wave3.join("\n")).not.toBe(wave0.join("\n"));
    // Uses Unicode quadrant block characters
    expect(stripAnsi(open.join("")).split("").some((ch) => GIRL_QUAD_CHARS.includes(ch) && ch !== " ")).toBe(true);
  }
});

test("tier selection auto-fits height so head and ahoge never clip", () => {
  expect(pickGirlTier(200, 48, "welcome")).toBe("xl");
  expect(pickGirlTier(180, 40, "welcome")).toBe("lg");
  expect(pickGirlTier(80, 34, "welcome")).toBe("md");
  expect(pickGirlTier(50, 24, "welcome")).toBe("sm");
  expect(pickGirlTier(200, 50, "icon")).toBe("md");
  expect(pickGirlTier(45, 24, "icon")).toBe("sm");
});

test("welcome layout places title on left, XL girl on right, with no dialogue captions", () => {
  const lines = renderGirlScreen("side_3q", { layout: "welcome", width: 180, height: 48, en: false, theme: truecolor });
  expect(lines.length).toBe(48);
  const plain = lines.map(stripAnsi).join("\n");
  expect(plain).toContain("多标签 AI 终端工作台");
  expect(plain).not.toContain("陪我读完这一页");
  expect(plain).not.toContain("正看到精彩的地方");
});

test("icon layout renders medium static portrait cleanly without welcome banner", () => {
  const lines = renderGirlScreen("side_3q", { layout: "icon", width: 140, height: 40, en: false, theme: truecolor });
  expect(lines.length).toBe(40);
  const plain = lines.map(stripAnsi).join("\n");
  expect(plain).not.toContain("多标签 AI 终端工作台");
  expect(plainGirlArt("side_3q", "sm").length).toBe(GIRL_ART.sm.rows);
});

test("/girl command plays entrance into living idle loop and toggles welcome/icon mode", async () => {
  const clock = fakeClock();
  const commands = new Map<string, any>();
  const pi = { registerCommand: (name: string, def: any) => commands.set(name, def) };
  expect(installGirl(pi, { schedule: clock.schedule, cancel: clock.cancel, random: () => 0.1, env: { OMP_TABS_LANG: "zh" } })).toBeTruthy();
  expect(commands.has("girl")).toBe(true);

  let closed = false;
  let renders = 0;
  let component: any;
  const ctx = {
    mode: "tui",
    ui: {
      custom: async (factory: any) => {
        component = factory({ size: () => ({ cols: 180, rows: 48 }), requestRender: () => { renders++; } }, truecolor, null, () => { closed = true; });
      },
    },
  };

  await commands.get("girl").handler("", ctx);
  expect(component).toBeDefined();
  expect(clock.pending().length).toBe(1);

  // Step through all entrance frames -> transitions into continuous ambient breeze + idle timer!
  for (let i = 0; i < GIRL_ENTRANCE.length - 1; i++) {
    clock.fireNext();
  }
  // Both ambient wave tick and next idle action timer are scheduled
  expect(clock.pending().length).toBe(2);
  expect(clock.pending().some((t) => t.ms === GIRL_AMBIENT.stepMs)).toBe(true);
  expect(clock.pending().some((t) => t.ms >= GIRL_IDLE.minIntervalMs)).toBe(true);

  // Fire ambient hair-breeze tick -> renders next wave frame
  clock.fireNext();
  expect(renders).toBeGreaterThan(GIRL_ENTRANCE.length - 1);

  // Press M to switch to static icon mode -> cancels idle timers
  component.handleInput("m");
  expect(clock.pending().length).toBe(0);
  const iconScreen = component.render(180).map(stripAnsi).join("\n");
  expect(iconScreen).not.toContain("多标签 AI 终端工作台");

  // Press Esc to close cleanly
  component.handleInput("\x1b");
  expect(closed).toBe(true);
  expect(clock.pending().length).toBe(0);
});

test("default export installs /shiori and /girl for standalone extension usage", () => {
  const registered: string[] = [];
  expect(girlExtension({ registerCommand: (name: string) => registered.push(name) })).toBeTruthy();
  expect(registered).toEqual(["shiori", "girl"]);
  expect(GIRL_KEY_POSES).toEqual(["peek", "front", "front_push", "cheek", "shh", "side_3q"]);
});

test("mini chibi pet renders 7-row half-block sprites, walks, peeks on typing, jumps on done", () => {
  for (const name of Object.keys(PET_SPRITES)) {
    const right = renderPetSprite(name, { flipX: false, truecolor: true });
    const left = renderPetSprite(name, { flipX: true, truecolor: true });
    expect(right.length).toBe(PET_ROWS);
    expect(left.length).toBe(PET_ROWS);
    expect(stripAnsi(right[3]).length).toBe(PET_WIDTH);
  }

  const engine = new GirlPetEngine({ width: 80, rand: () => 0.2 });
  const x0 = engine.x;
  engine.forceAction("walk", 20);
  engine.step();
  engine.step();
  expect(engine.x).not.toBe(x0);

  // Typing makes her trot over & peek curiously
  engine.setSessionState("typing");
  for (let i = 0; i < 40; i++) engine.step();
  expect(engine.activity).toBe("peek");

  // Working switches to busy mode
  engine.setSessionState("working");
  engine.step();
  expect(engine.activity).toBe("busy");

  // Done triggers celebratory jump!
  engine.setSessionState("done");
  engine.step();
  expect(engine.activity).toBe("jump");
});

test("/girl pet toggles aboveEditor widget on and off cleanly", async () => {
  const commands = new Map<string, any>();
  const pi = { registerCommand: (name: string, def: any) => commands.set(name, def) };
  const widgets = new Map<string, any>();
  const notices: string[] = [];
  const ctx = {
    mode: "tui",
    ui: {
      size: () => ({ cols: 100, rows: 30 }),
      setWidget: (key: string, val: any, opts?: any) => widgets.set(key, { val, opts }),
      notify: (msg: string) => notices.push(msg),
    },
  };

  const pet = installGirl(pi, { env: { OMP_TABS_LANG: "zh" } });
  expect(pet).toBeTruthy();

  await commands.get("girl").handler("pet", ctx);
  expect(widgets.get(GIRL_PET_WIDGET_KEY)?.opts?.placement).toBe("aboveEditor");
  expect(widgets.get(GIRL_PET_WIDGET_KEY)?.val?.length).toBe(PET_ROWS);

  await commands.get("girl").handler("pet off", ctx);
  expect(widgets.get(GIRL_PET_WIDGET_KEY)?.val).toBeUndefined();
  expect(notices.length).toBe(2);
});

test("Go-routed /girl commands write channel command silently without transcript notify spam", async () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-girl-ch-"));
  try {
    const channel = join(dir, "tab1");
    const commands = new Map<string, any>();
    const pi = { registerCommand: (name: string, def: any) => commands.set(name, def) };
    const notices: string[] = [];
    const ctx = {
      mode: "tui",
      ui: { notify: (msg: string) => notices.push(msg) },
    };
    installGirl(pi, { channel, env: { OMP_TABS_LANG: "zh" } });
    expect(commands.has("shiori")).toBe(true);
    for (const [arg, want] of [["mini", "mini"], ["chibi", "mini"], ["pet", "mini"], ["welcome", "welcome"], ["auto", "auto"], ["off", "off"], ["replay", "replay"]]) {
      await commands.get("shiori").handler(arg, ctx);
      expect(readFileSync(channel + ".girl", "utf8")).toBe(want);
    }
    expect(notices).toEqual([]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
