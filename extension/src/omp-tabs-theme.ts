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

export function readThemeSnapshot(ctx) {
  const ui = ctx?.ui;
  const theme = ui?.theme;
  const tokens = {};
  if (theme && typeof theme.hex === "function") {
    for (const token of THEME_TOKENS) {
      try {
        const value = theme.hex(token);
        if (typeof value === "string" && HEX_RE.test(value)) {
          tokens[token] = value.toLowerCase();
        }
      } catch {
        // Ignore unknown tokens on older OMP versions.
      }
    }
  }
  const themes = [];
  const seen = new Set();
  const pushTheme = (item) => {
    const name = typeof item === "string" ? item.trim() : typeof item?.name === "string" ? item.name.trim() : "";
    if (!name) return;
    const key = name.toLowerCase();
    if (seen.has(key)) return;
    seen.add(key);
    if (typeof item === "object" && item !== null && typeof item.dark === "boolean") {
      themes.push({ name, dark: item.dark });
    } else {
      themes.push({ name });
    }
  };
  try {
    const listed = typeof ui?.getAllThemes === "function" ? ui.getAllThemes() : [];
    if (Array.isArray(listed)) {
      for (const item of listed) pushTheme(item);
    }
  } catch {
    // Hosts without getAllThemes still publish active tokens.
  }
  const activeName = typeof theme?.name === "string" ? theme.name.trim() : "";
  if (activeName) pushTheme({ name: activeName, ...(typeof theme?.dark === "boolean" ? { dark: theme.dark } : {}) });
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

  const publish = (ctx, force = false) => {
    if (!channel || !ctx) return false;
    try {
      const snap = readThemeSnapshot(ctx);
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
      publish(ctx, true);
      return false;
    }
    try {
      lastAppliedName = target;
      const result = await setTheme.call(ctx.ui, target);
      if (result && typeof result === "object" && result.success === false) {
        lastAppliedName = "";
        return false;
      }
      publish(ctx, true);
      onApplied?.();
      return true;
    } catch {
      lastAppliedName = "";
      return false;
    }
  };

  const on = (event, fn) =>
    pi?.on?.(event, (ev, ctx) => {
      if (ctx?.mode === "tui" && ctx?.agent?.kind === "main") fn(ev, ctx);
    });
  on("session_start", (_ev, ctx) => publish(ctx, true));
  on("session_switch", (_ev, ctx) => publish(ctx, true));

  return {
    publish,
    applyTheme,
  };
}
