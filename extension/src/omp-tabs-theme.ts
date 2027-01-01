// Live theme bridge between OMP and omp-tabs. Duck-types ctx.ui theme APIs
// so older or minimal hosts keep working without throwing.
import { writeJsonAtomic } from "./omp-tabs-mesh.ts";

const THEME_TOKENS = [
  "accent",
  "text",
  "muted",
  "dim",
  "success",
  "warning",
  "error",
  "border",
  "borderAccent",
  "borderMuted",
  "selectedBg",
  "userMessageBg",
  "toolPendingBg",
  "toolSuccessBg",
  "toolErrorBg",
  "customMessageBg",
  "customMessageLabel",
];

const HEX_RE = /^#[0-9a-f]{6}$/i;

function resolveThemeColor(raw, value, depth = 0) {
  if (typeof value !== "string" || depth > 8) return "";
  const text = value.trim();
  if (HEX_RE.test(text)) return text.toLowerCase();
  if (!raw || typeof raw !== "object") return "";
  const vars = raw.vars && typeof raw.vars === "object" ? raw.vars : {};
  const key = text.startsWith("$") ? text.slice(1) : text;
  if (key && Object.hasOwn(vars, key)) return resolveThemeColor(raw, vars[key], depth + 1);
  return "";
}

function isLightHex(hex) {
  if (!HEX_RE.test(hex || "")) return false;
  const n = Number.parseInt(hex.slice(1), 16);
  const r = ((n >> 16) & 255) / 255;
  const g = ((n >> 8) & 255) / 255;
  const b = (n & 255) / 255;
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.55;
}

function themePaletteTokens(themeObj, fallbackRaw = null) {
  const tokens = {};
  const source = themeObj?.json && typeof themeObj.json === "object" ? themeObj.json : fallbackRaw;
  if (themeObj && typeof themeObj.hex === "function") {
    for (const token of THEME_TOKENS) {
      try {
        const value = themeObj.hex(token);
        if (typeof value === "string" && HEX_RE.test(value)) {
          tokens[token] = value.toLowerCase();
        }
      } catch {
        // Ignore unknown tokens on older OMP versions.
      }
    }
  } else if (source && typeof source === "object" && source.colors && typeof source.colors === "object") {
    for (const token of THEME_TOKENS) {
      if (tokens[token]) continue;
      const value = resolveThemeColor(source, source.colors[token]);
      if (value) tokens[token] = value;
    }
  }
  if (source && typeof source === "object") {
    const bg =
      resolveThemeColor(source, source.terminal?.background) ||
      resolveThemeColor(source, source.export?.pageBg) ||
      resolveThemeColor(source, source.vars?.background);
    if (bg) tokens.background = bg;
  }
  return tokens;
}

function themeIsDark(themeObj, raw, name) {
  if (themeObj && typeof themeObj.dark === "boolean") return themeObj.dark;
  if (raw && typeof raw === "object") {
    const bg =
      resolveThemeColor(raw, raw.vars?.background) ||
      resolveThemeColor(raw, raw.terminal?.background) ||
      resolveThemeColor(raw, raw.export?.pageBg) ||
      resolveThemeColor(raw, raw.colors?.statusLineBg);
    if (bg) return !isLightHex(bg);
  }
  const key = String(name ?? "").toLowerCase();
  if (key.startsWith("light-") || key.includes("light") || key.includes("latte") || key.includes("day")) return false;
  return true;
}

async function collectThemes(ui) {
  let listed = [];
  try {
    const value = typeof ui?.getAllThemes === "function" ? await ui.getAllThemes() : [];
    if (Array.isArray(value)) {
      listed = value;
    } else if (value && typeof value === "object") {
      listed = Object.entries(value).map(([name, item]) =>
        item && typeof item === "object" ? { name, ...item } : name,
      );
    }
  } catch {
    listed = [];
  }
  const seen = new Set();
  const entries = [];
  for (const item of listed) {
    const name = (typeof item === "string" ? item : typeof item?.name === "string" ? item.name : "").trim();
    if (!name) continue;
    const key = name.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    entries.push({ name, raw: item && typeof item === "object" ? item : null });
  }
  const enriched = await Promise.all(
    entries.map(async ({ name, raw }) => {
      let themeObj = null;
      if (typeof ui?.getTheme === "function") {
        try {
          themeObj = await ui.getTheme(name);
        } catch {
          themeObj = null;
        }
      }
      const itemRaw = themeObj?.json && typeof themeObj.json === "object" ? themeObj.json : raw;
      const tokens = themePaletteTokens(themeObj, itemRaw);
      const dark = themeIsDark(themeObj, itemRaw, name);
      return { name, dark, tokens };
    }),
  );
  return enriched;
}

export async function readThemeSnapshot(ctx) {
  const ui = ctx?.ui;
  const theme = ui?.theme;
  const tokens = themePaletteTokens(theme);
  const themes = await collectThemes(ui);
  const activeName = typeof theme?.name === "string" ? theme.name.trim() : "";
  if (activeName) {
    const existing = themes.find((item) => item.name.toLowerCase() === activeName.toLowerCase());
    if (existing) {
      existing.dark = theme?.dark !== false;
      if (Object.keys(tokens).length > 0) existing.tokens = tokens;
    } else {
      themes.push({ name: activeName, dark: theme?.dark !== false, tokens });
    }
  }
  return {
    name: activeName,
    dark: theme?.dark !== false,
    tokens,
    themes,
    updated: Date.now(),
  };
}

export function installThemeBridge(pi, channel, options = {}) {
  const onApplied = typeof options.onApplied === "function" ? options.onApplied : undefined;
  let lastWrittenKey = "";
  let lastAppliedName = "";

  const publish = async (ctx, force = false) => {
    if (!channel || !ctx) return false;
    try {
      const snap = await readThemeSnapshot(ctx);
      const key = JSON.stringify([snap.name, snap.dark, snap.tokens, snap.themes]);
      if (!force && key === lastWrittenKey) return false;
      lastWrittenKey = key;
      writeJsonAtomic(channel + ".theme", snap);
      return true;
    } catch {
      return false;
    }
  };

  const applyTheme = async (name, ctx) => {
    const target = typeof name === "string" ? name.trim() : "";
    if (!target || target === lastAppliedName) return false;
    const setTheme = ctx?.ui?.setTheme;
    if (typeof setTheme !== "function") {
      await publish(ctx, true);
      return false;
    }
    try {
      lastAppliedName = target;
      const result = await setTheme.call(ctx.ui, target);
      if (result && typeof result === "object" && result.success === false) {
        lastAppliedName = "";
        return false;
      }
      await publish(ctx, true);
      onApplied?.();
      return true;
    } catch {
      lastAppliedName = "";
      return false;
    }
  };

  const on = (event, fn) =>
    pi?.on?.(event, (ev, ctx) => {
      if (ctx?.mode === "tui" && ctx?.agent?.kind === "main") return fn(ev, ctx);
    });
  on("session_start", (_ev, ctx) => publish(ctx, true));
  on("session_switch", (_ev, ctx) => publish(ctx, true));

  return {
    publish,
    applyTheme,
  };
}
