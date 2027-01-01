import { expect, test } from "bun:test";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { EOL } from "node:os";
import { installFolds } from "../src/omp-tabs-folds.ts";
import { appearance, paintRows } from "../src/omp-tabs-look.ts";
import { installThemeBridge, readThemeSnapshot } from "../src/omp-tabs-theme.ts";

const makeTheme = (overrides = {}) => ({
  name: "neon-titanium",
  dark: true,
  depth: "truecolor",
  hex: (token) =>
    ({
      background: "#0d0f14",
      text: "#e4eaf2",
      accent: "#ff4f8b",
      success: "#4ade80",
      warning: "#f5c451",
      error: "#ff5c7a",
      muted: "#8a96a8",
      dim: "#586274",
      border: "#303848",
      borderAccent: "#ff4f8b",
      borderMuted: "#222836",
      syntaxString: "#4ade80",
      syntaxOperator: "#5ce1e6",
      customMessageLabel: "#c084fc",
    })[token] ?? "#e4eaf2",
  fg: (_t, s) => s,
  style: (_t, s) => s,
  ...overrides,
});

function setupFolds(lang = "en", copyText = () => {}) {
  const events = new Map();
  let present;
  const pi = {
    on: (name, fn) => events.set(name, fn),
    registerTranscriptPresenter: (fn) => (present = fn),
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getBranch: () => [] },
    ui: { refreshTranscript: () => {} },
  };
  const toggle = installFolds(pi, lang, copyText, async () => ({ labels: false, dispose: () => {} }), async () => undefined);
  const fire = (name, ev = {}) => events.get(name)?.(ev, ctx);
  fire("session_start");
  const show = (toolName, id) => present({ type: "toolCall", id, toolName, args: {} });
  return { fire, show, toggle };
}

test("readThemeSnapshot and installThemeBridge publish and apply themes safely", async () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-theme-bridge-"));
  const channel = join(dir, "tab1");
  try {
    const events = new Map();
    const applied = [];
    let activeName = "titanium";
    let restyleCount = 0;
    const pi = { on: (name, fn) => events.set(name, fn) };
    const ctx = {
      mode: "tui",
      agent: { kind: "main" },
      ui: {
        theme: makeTheme({ name: activeName }),
        getAllThemes: () => [{ name: "titanium", dark: true }, "light"],
        setTheme: async (name) => {
          applied.push(name);
          activeName = name;
          ctx.ui.theme = makeTheme({ name });
          return { success: true };
        },
      },
    };
    const bridge = installThemeBridge(pi, channel, { onApplied: () => restyleCount++ });
    const snap = await readThemeSnapshot(ctx);
    expect(snap.name).toBe("titanium");
    expect(snap.tokens.accent).toBe("#ff4f8b");
    expect(snap.themes.map((t) => t.name)).toEqual(["titanium", "light"]);

    await events.get("session_start")({}, ctx);
    const written = JSON.parse(readFileSync(channel + ".theme", "utf8"));
    expect(written.name).toBe("titanium");
    expect(written.tokens.accent).toBe("#ff4f8b");

    const ok = await bridge.applyTheme("neon-titanium", ctx);
    expect(ok).toBe(true);
    expect(applied).toEqual(["neon-titanium"]);
    expect(restyleCount).toBe(1);
    const updated = JSON.parse(readFileSync(channel + ".theme", "utf8"));
    expect(updated.name).toBe("neon-titanium");

    // Older hosts without setTheme do not throw.
    const fallbackCtx = { mode: "tui", agent: { kind: "main" }, ui: { theme: { name: "dark" } } };
    expect(await bridge.applyTheme("light", fallbackCtx)).toBe(false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("theme bridge awaits async getAllThemes and publishes per-theme palettes", async () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-theme-catalog-"));
  const channel = join(dir, "tab1");
  try {
    const draculaRaw = {
      vars: { background: "#282A36", purple: "#BD93F9" },
      colors: { accent: "purple" },
      terminal: { background: "background" },
    };
    const latteRaw = {
      vars: { background: "#EFF1F5", accent: "#8839EF" },
      colors: { accent: "accent" },
      export: { pageBg: "background" },
    };
    const make = (name, dark, json) =>
      makeTheme({
        name,
        dark,
        json,
        hex: (token) => {
          const map = {
            accent: dark ? "#bd93f9" : "#8839ef",
            text: dark ? "#f8f8f2" : "#4c4f69",
            muted: dark ? "#8f98b8" : "#6c6f85",
            dim: dark ? "#6272a4" : "#9ca0b0",
            success: "#50fa7b",
            warning: "#f1fa8c",
            error: "#ff5555",
            border: "#44475a",
            borderAccent: "#bd93f9",
            borderMuted: "#6272a4",
            selectedBg: "#44475a",
            userMessageBg: "#282a36",
            toolPendingBg: "#282a36",
            customMessageLabel: "#ff79c6",
          };
          return map[token] ?? "#f8f8f2";
        },
      });
    const themesByName = {
      "dark-dracula": make("dark-dracula", true, draculaRaw),
      "light-catppuccin": make("light-catppuccin", false, latteRaw),
    };
    const ctx = {
      mode: "tui",
      agent: { kind: "main" },
      ui: {
        theme: themesByName["dark-dracula"],
        getAllThemes: async () => [{ name: "dark-dracula" }, { name: "light-catppuccin" }],
        getTheme: async (name) => themesByName[name],
      },
    };
    const snap = await readThemeSnapshot(ctx);
    expect(snap.themes.map((t) => t.name)).toEqual(["dark-dracula", "light-catppuccin"]);
    const dracula = snap.themes.find((t) => t.name === "dark-dracula");
    const latte = snap.themes.find((t) => t.name === "light-catppuccin");
    expect(dracula.dark).toBe(true);
    expect(dracula.tokens.background).toBe("#282a36");
    expect(dracula.tokens.accent).toBe("#bd93f9");
    expect(latte.dark).toBe(false);
    expect(latte.tokens.background).toBe("#eff1f5");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("detailStyle modes, line numbers toggle, shell syntax tokens and copy purity", async () => {
  const prevStyle = appearance.detailStyle;
  const prevNums = appearance.detailLineNumbers;
  try {
    const copied = [];
    const { fire, show, toggle } = setupFolds("en", (text) => copied.push(text));
    const cmd = 'echo "hello" --flag | grep foo';
    fire("tool_execution_start", { toolCallId: "s1", toolName: "bash", args: { command: cmd, i: "Demo" } });
    fire("tool_execution_end", { toolCallId: "s1", result: { text: "alpha\nbeta" } });
    toggle("1.1");

    const rowText = (block) => block.compact.rows.map((r) => r.map((p) => p.t).join(""));

    // gutter mode (default): hairline rail + dim line numbers + tinted cmd strip + chip footer.
    appearance.detailStyle = "gutter";
    appearance.detailLineNumbers = true;
    const gutterRows = show("bash", "s1").compact.rows;
    const gutterLines = rowText(show("bash", "s1"));
    expect(gutterLines[0]).toMatch(/^  ▎ \$ echo "hello" --flag \| grep foo\s+bash · \d+ms$/);
    expect(gutterLines[1]).toBe("  ▏  1  alpha");
    expect(gutterLines[2]).toBe("  ▏  2  beta");
    expect(gutterLines.at(-1)).toMatch(/^  ╰  Copy\s+1–2\/2  #1\.1$/);
    const cmdRoles = new Set(gutterRows[0].map((s) => s.s));
    expect(cmdRoles.has("cmd")).toBe(true);
    expect(cmdRoles.has("str")).toBe(true);
    expect(cmdRoles.has("flag")).toBe(true);
    expect(cmdRoles.has("op")).toBe(true);

    // Copy stays 100% pure (no rails, line numbers, badges, or chips).
    await toggle("1.1:copy");
    expect(copied).toEqual(["$ " + cmd + EOL + "alpha" + EOL + "beta"]);

    // gutter mode with line numbers off.
    appearance.detailLineNumbers = false;
    const noNumLines = rowText(show("bash", "s1"));
    expect(noNumLines[1]).toBe("  ▏ alpha");

    // surface mode: clean hairline rail without line numbers.
    appearance.detailStyle = "surface";
    appearance.detailLineNumbers = true;
    const surfaceLines = rowText(show("bash", "s1"));
    expect(surfaceLines[0]).toMatch(/^  ▎ \$ echo/);
    expect(surfaceLines[1]).toBe("  ▏ alpha");

    // minimal mode: ⎿ command mark, subtle ┆ rail, no tinted bg.
    appearance.detailStyle = "minimal";
    const minimalRows = show("bash", "s1").compact.rows;
    const minimalLines = rowText(show("bash", "s1"));
    expect(minimalLines[0]).toBe('  ⎿ $ echo "hello" --flag | grep foo');
    expect(minimalLines[1]).toBe("  ┆ alpha");
    expect(minimalRows.flat().some((p) => p.bg)).toBe(false);

    fire("session_shutdown");
  } finally {
    appearance.detailStyle = prevStyle;
    appearance.detailLineNumbers = prevNums;
  }
});

test("accentOverride tints truecolor palette and invalidates look cache", () => {
  const prev = appearance.accentOverride;
  try {
    const th = makeTheme();
    const look = {
      rows: [{ native: true, spans: [{ t: "▎ ", s: "accent" }, { t: "cmd", s: "cmd", bg: "cmdBar" }] }],
    };
    appearance.accentOverride = "";
    const [baseRow] = paintRows(look, 60, th, () => 0, 1000, "off");
    expect(baseRow).toContain("\x1b[38;2;255;79;139m");

    appearance.accentOverride = "#5ce1e6";
    const [tintedRow] = paintRows(look, 60, th, () => 0, 1000, "off");
    expect(tintedRow).toContain("\x1b[38;2;92;225;230m");
    expect(tintedRow).toContain("\x1b[48;2;");
  } finally {
    appearance.accentOverride = prev;
  }
});
