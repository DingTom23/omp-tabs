// How the transcript looks: one column of dots, a breathing newest group and
// quiet finished ones. The fold module describes each row as plain data on
// the first span of its label (`look`), and the painters here draw it. Where
// they can't attach, OMP draws the label itself, as it did before.

export const DOT = "●";
const FLASH_MS = 600;
const HEX_RE = /^#[0-9a-f]{6}$/i;
const TRIGGER_MIN_MINUTES = 5;
const TRIGGER_MAX_MINUTES = 1440;
export const DEFAULT_TRIGGER_CONFIG = Object.freeze({
  hookBack: true,
  newCommit: false,
  schedule: false,
  scheduleMinutes: 60,
  tabCompleted: false,
});

export function normalizeTriggerConfig(raw) {
  const source = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  const bool = (value, fallback) => {
    if (typeof value === "boolean") return value;
    if (typeof value === "string") {
      const text = value.trim().toLowerCase();
      if (["on", "true", "1", "yes"].includes(text)) return true;
      if (["off", "false", "0", "no"].includes(text)) return false;
    }
    return fallback;
  };
  const minutes =
    typeof source.scheduleMinutes === "number"
      ? source.scheduleMinutes
      : typeof source.scheduleMinutes === "string" && source.scheduleMinutes.trim()
        ? Number(source.scheduleMinutes)
        : NaN;
  const scheduleMinutes = Number.isFinite(minutes)
    ? Math.min(TRIGGER_MAX_MINUTES, Math.max(TRIGGER_MIN_MINUTES, Math.round(minutes)))
    : DEFAULT_TRIGGER_CONFIG.scheduleMinutes;
  return {
    hookBack: bool(source.hookBack, DEFAULT_TRIGGER_CONFIG.hookBack),
    newCommit: bool(source.newCommit, DEFAULT_TRIGGER_CONFIG.newCommit),
    schedule: bool(source.schedule, DEFAULT_TRIGGER_CONFIG.schedule),
    scheduleMinutes,
    tabCompleted: bool(source.tabCompleted, DEFAULT_TRIGGER_CONFIG.tabCompleted),
  };
}

function normalizeStatusEffort(value) {
  const raw = typeof value === "string" ? value.trim().toLowerCase().replace(/\s+/g, " ") : "";
  if (!raw) return "";
  if (raw === "off" || raw === "left" || raw === "right") return raw;
  const match = /^(left|right) (\d+)$/.exec(raw);
  if (!match) return "";
  const index = Number(match[2]);
  return index >= 0 && index <= 99 ? `${match[1]} ${index}` : "";
}

function numberIn(value, low, high, fallback) {
  return typeof value === "number" && Number.isInteger(value) && value >= low && value <= high ? value : fallback;
}

// Normalize a .look payload (or the startup environment) into a complete
// appearance snapshot. Missing, null or invalid fields fall back to defaults,
// so deleting a setting clears it instead of leaving stale extension state.
export function normalizeAppearance(raw) {
  const source = raw && typeof raw === "object" && !Array.isArray(raw) ? raw : {};
  const detailRows = numberIn(source.detailRows, 0, 40, 0);
  const motion = typeof source.motion === "string" ? source.motion : "";
  const detailStyle = typeof source.detailStyle === "string" ? source.detailStyle : "";
  const accent = typeof source.accentOverride === "string" ? source.accentOverride.trim() : "";
  return {
    motion: ["full", "subtle", "off"].includes(motion) ? motion : "subtle",
    liveGroup: source.liveGroup === "collapsed" ? "collapsed" : "auto",
    outputPreview: numberIn(source.outputPreview, 0, 8, 2),
    highlightFailures: typeof source.highlightFailures === "boolean" ? source.highlightFailures : true,
    detailRows: detailRows === 0 || detailRows >= 3 ? detailRows : 0,
    detailStyle: ["gutter", "surface", "minimal"].includes(detailStyle) ? detailStyle : "gutter",
    detailLineNumbers: typeof source.detailLineNumbers === "boolean" ? source.detailLineNumbers : true,
    accentOverride: HEX_RE.test(accent) ? accent.toLowerCase() : "",
    statusEffort: normalizeStatusEffort(source.statusEffort),
    chimeAfter: numberIn(source.chimeAfter, 0, 600, 5),
    nativeHint:
      typeof source.nativeHint === "string" && source.nativeHint.trim() ? source.nativeHint : "Ctrl+Shift+O",
    triggers: normalizeTriggerConfig(source.triggers),
  };
}

export const appearance = (() => {
  try {
    return normalizeAppearance(JSON.parse(process.env.OMP_TABS_APPEARANCE || "{}"));
  } catch {
    return normalizeAppearance({});
  }
})();

export function applyAppearanceLook(raw) {
  const next = normalizeAppearance(raw);
  for (const key of Object.keys(next)) appearance[key] = next[key];
  return next;
}

// Painters are shared by every session in the process. Keep one chain per role
// in a store shared across /reload module loads, keyed by the painter module
// instance itself. Never gate on rolePainterRegistrations counts: those only
// ever increment, so they exceed 1 after any wrap or restore.
const WRAP_PAINTERS_KEY = Symbol.for("omp-tabs.wrapPainter.registries.v1");

function painterChains(painters) {
  let registries = Reflect.get(globalThis, WRAP_PAINTERS_KEY);
  if (!registries) {
    registries = new WeakMap();
    Reflect.set(globalThis, WRAP_PAINTERS_KEY, registries);
  }
  let store = registries.get(painters);
  if (!store) {
    store = { chains: new Map(), knownPaints: new Map() };
    registries.set(painters, store);
  }
  return store;
}

/** Chain `apply` after the painter of `role`. Returns a function that ends it, or undefined. */
export async function wrapPainter(kind, role, apply, { prefix = false, probe = role, api } = {}) {
  // pi-tui is provided by the host runtime and is absent from node_modules in tests.
  const painters = api ?? (await import("@oh-my-pi/pi-tui/term/paint"));
  const { painterFor, defineRolePainter } = painters;
  const store = painterChains(painters);
  const key = kind + "|" + role + (prefix ? ".*" : "");
  let chain = store.chains.get(key);
  if (!chain) {
    let original = painterFor({ kind, props: () => ({ role: probe }) });
    // Unwrap any painter from an earlier chain of ours before saving `original`.
    while (store.knownPaints.has(original)) original = store.knownPaints.get(original).original;
    if (typeof original !== "function") return;
    chain = { kind, role, prefix, original, applies: new Set(), paint: null, registered: false };
    chain.paint = (node, cx) => {
      // Later wrappers are outermost: each one gets the rest as `next`.
      let next = chain.original;
      for (const fn of chain.applies) {
        const inner = next;
        next = (n, c) => {
          try {
            return fn(inner, n, c) ?? inner(n, c);
          } catch {
            return inner(n, c);
          }
        };
      }
      return next(node, cx);
    };
    store.chains.set(key, chain);
    store.knownPaints.set(chain.paint, chain);
  }
  if (!prefix) {
    // painterFor on an exact role returns that exact role's registered painter.
    const current = painterFor({ kind, props: () => ({ role }) });
    if (current !== chain.paint) {
      if (chain.applies.size === 0 && typeof current === "function" && !store.knownPaints.has(current)) {
        chain.original = current;
      }
      defineRolePainter(kind, role, chain.paint);
      chain.registered = true;
    }
  } else if (!chain.registered || chain.applies.size === 0) {
    defineRolePainter(kind, role, chain.paint, { prefix: true });
    chain.registered = true;
  }
  chain.applies.add(apply);
  let done = false;
  return () => {
    if (done) return;
    done = true;
    chain.applies.delete(apply);
  };
}

const clamp = (x) => Math.max(0, Math.min(1, x));
const HEX_RGB_CACHE = new Map();
const FG_ESC_CACHE = new Map();
const BG_ESC_CACHE = new Map();
const MAX_COLOR_CACHE = 1024;
const ASCII_RE = /^[\x20-\x7e]*$/;
const PALETTE_CACHE = new WeakMap();
const LOOK_CACHE = new WeakMap();
const ROW_CACHE = new WeakMap();

function hexToRgb(hex) {
  let c = HEX_RGB_CACHE.get(hex);
  if (c !== undefined) return c;
  c =
    (Number.parseInt(hex.slice(1, 3), 16) << 16) |
    (Number.parseInt(hex.slice(3, 5), 16) << 8) |
    Number.parseInt(hex.slice(5, 7), 16);
  if (HEX_RGB_CACHE.size >= MAX_COLOR_CACHE) HEX_RGB_CACHE.clear();
  HEX_RGB_CACHE.set(hex, c);
  return c;
}

function mixRgb(a, b, share) {
  const k = clamp(share);
  if (k <= 0) return a;
  if (k >= 1) return b;
  const ar = (a >> 16) & 255,
    ag = (a >> 8) & 255,
    ab = a & 255;
  const br = (b >> 16) & 255,
    bg = (b >> 8) & 255,
    bb = b & 255;
  return (
    (Math.round(ar + (br - ar) * k) << 16) |
    (Math.round(ag + (bg - ag) * k) << 8) |
    Math.round(ab + (bb - ab) * k)
  );
}

function fgEsc(c) {
  let s = FG_ESC_CACHE.get(c);
  if (s !== undefined) return s;
  s = `\x1b[38;2;${(c >> 16) & 255};${(c >> 8) & 255};${c & 255}m`;
  if (FG_ESC_CACHE.size >= MAX_COLOR_CACHE) FG_ESC_CACHE.clear();
  FG_ESC_CACHE.set(c, s);
  return s;
}

function bgEsc(c) {
  let s = BG_ESC_CACHE.get(c);
  if (s !== undefined) return s;
  s = `\x1b[48;2;${(c >> 16) & 255};${(c >> 8) & 255};${c & 255}m`;
  if (BG_ESC_CACHE.size >= MAX_COLOR_CACHE) BG_ESC_CACHE.clear();
  BG_ESC_CACHE.set(c, s);
  return s;
}

export function mix(from, to, share) {
  const c = mixRgb(hexToRgb(from), hexToRgb(to), share);
  return "#" + c.toString(16).padStart(6, "0");
}

// Colors come from the theme, so light themes and custom ones keep working.
// `strong` is the brightest ink against the theme's background.
function palette(theme) {
  const dark = theme.dark !== false;
  const accentOverride = typeof appearance.accentOverride === "string" && HEX_RE.test(appearance.accentOverride)
    ? appearance.accentOverride.toLowerCase()
    : "";
  const cached = PALETTE_CACHE.get(theme);
  if (cached && cached.dark === dark && cached.hex === theme.hex && cached.accentOverride === accentOverride) return cached.rgb;
  const get = (token, fallback) => {
    try {
      const hex = theme.hex(token);
      return HEX_RE.test(hex) ? hex : fallback;
    } catch {
      return fallback;
    }
  };
  const groundHex = get("background", dark ? "#0b0d10" : "#f8f6f1");
  const accentHex = accentOverride || get("accent", dark ? "#84baf1" : "#2563eb");
  const successHex = get("success", dark ? "#83cda2" : "#16a34a");
  const errorHex = get("error", dark ? "#f28580" : "#dc2626");
  const warningHex = get("warning", dark ? "#f0bb6b" : "#d97706");
  const mutedHex = get("muted", dark ? "#8b99ab" : "#5f6672");
  const dimHex = get("dim", dark ? "#5d6877" : "#8b929e");
  const textHex = get("text", dark ? "#d7e1ed" : "#24292f");
  const rgb = {
    strong: hexToRgb(dark ? "#ffffff" : "#000000"),
    ground: hexToRgb(groundHex),
    text: hexToRgb(textHex),
    accent: hexToRgb(accentHex),
    success: hexToRgb(get("toolDiffAdded", successHex)),
    error: hexToRgb(get("toolDiffRemoved", errorHex)),
    warning: hexToRgb(warningHex),
    muted: hexToRgb(mutedHex),
    dim: hexToRgb(dimHex),
    border: hexToRgb(get("border", dimHex)),
    borderAccent: hexToRgb(accentOverride || get("borderAccent", accentHex)),
    borderMuted: hexToRgb(get("borderMuted", dimHex)),
    // IRC notices carry their own soft violet; themes have no key for it.
    notice: hexToRgb(get("customMessageLabel", dark ? "#c696ff" : "#8250df")),
  };
  rgb.shineBase = mixRgb(rgb.dim, rgb.text, 0.8);
  rgb.gutter = mixRgb(rgb.dim, rgb.muted, 0.35);
  rgb.cmd = mixRgb(rgb.text, rgb.strong, 0.65);
  rgb.flag = mixRgb(rgb.accent, rgb.text, 0.35);
  rgb.str = hexToRgb(get("syntaxString", successHex));
  rgb.op = hexToRgb(get("syntaxOperator", accentHex));
  // Subtle borderless surface tints derived from the active theme.
  rgb.cmdBar = mixRgb(rgb.ground, rgb.accent, dark ? 0.08 : 0.06);
  rgb.cmdBarErr = mixRgb(rgb.ground, rgb.error, dark ? 0.11 : 0.08);
  rgb.chip = mixRgb(rgb.ground, rgb.text, dark ? 0.11 : 0.08);
  rgb.chipAccent = mixRgb(rgb.ground, rgb.accent, dark ? 0.18 : 0.12);
  rgb.diffAdd = mixRgb(rgb.ground, rgb.success, dark ? 0.10 : 0.08);
  rgb.diffDel = mixRgb(rgb.ground, rgb.error, dark ? 0.10 : 0.08);
  PALETTE_CACHE.set(theme, { dark, hex: theme.hex, accentOverride, rgb });
  return rgb;
}

/** The lit share of each character while light sweeps over `count` of them. */
export function sweep(count, now) {
  const at = ((now / 1000) * 18) % (count + 16);
  return Array.from({ length: count }, (_, i) => {
    const d = Math.abs(i + 8 - at);
    return d >= 6 ? 0 : 0.5 * (1 + Math.cos((Math.PI * d) / 6));
  });
}
export const breath = (now) => 0.5 + 0.5 * Math.sin((now / 1000) * 4.2);

const segments = new Intl.Segmenter(undefined, { granularity: "grapheme" });
const cells = (text) => Bun.stringWidth(text);

// Measure a span only as far as a row can ever use. Printable ASCII counts
// one cell per code unit; wide text falls back to the grapheme measurer.
function cappedWidth(text, cap) {
  const n = Math.min(text.length, cap);
  for (let i = 0; i < n; i++) {
    const c = text.charCodeAt(i);
    if (c < 0x20 || c > 0x7e) return Math.min(cells(text), cap);
  }
  return text.length <= cap ? text.length : cap;
}

/**
 * Paint a sweeping highlight over `text`, coalescing adjacent characters that
 * share the same RGB color into one escape run with a single trailing reset.
 * When `accent` is provided, the beam's outer halo tints through the theme
 * accent before blooming into `strong` at the crest.
 */
export function paintShine(text, base, strong, now, accent) {
  if (!text) return "";
  const baseRgb = typeof base === "number" ? base : hexToRgb(base);
  const strongRgb = typeof strong === "number" ? strong : hexToRgb(strong);
  const accentRgb = accent === undefined ? undefined : typeof accent === "number" ? accent : hexToRgb(accent);
  const colorAt = (d) => {
    if (d >= 6) return baseRgb;
    const lit = 0.5 * (1 + Math.cos((Math.PI * d) / 6));
    if (accentRgb === undefined) return mixRgb(baseRgb, strongRgb, lit);
    if (lit <= 0.55) return mixRgb(baseRgb, accentRgb, lit / 0.55);
    return mixRgb(accentRgb, strongRgb, (lit - 0.55) / 0.45);
  };
  if (ASCII_RE.test(text)) {
    const len = text.length;
    const at = ((now / 1000) * 18) % (len + 16);
    let out = "";
    let runColor = -1;
    let runStart = 0;
    for (let i = 0; i < len; i++) {
      const color = colorAt(Math.abs(i + 8 - at));
      if (color !== runColor) {
        if (runColor !== -1) out += fgEsc(runColor) + text.slice(runStart, i);
        runColor = color;
        runStart = i;
      }
    }
    if (runColor !== -1) out += fgEsc(runColor) + text.slice(runStart) + "\x1b[39m";
    return out;
  }
  const chars = [...segments.segment(text)].map((x) => x.segment);
  const len = chars.length;
  const at = ((now / 1000) * 18) % (len + 16);
  let out = "";
  let runColor = -1;
  let runText = "";
  for (let i = 0; i < len; i++) {
    const color = colorAt(Math.abs(i + 8 - at));
    if (color !== runColor) {
      if (runColor !== -1) out += fgEsc(runColor) + runText;
      runColor = color;
      runText = chars[i];
    } else {
      runText += chars[i];
    }
  }
  if (runColor !== -1) out += fgEsc(runColor) + runText + "\x1b[39m";
  return out;
}
export function cut(text, width) {
  if (width < 1) return "";
  // Check only the cells a cut can keep. Pure printable ASCII is one cell
  // per character, so a long span never needs a full-width scan.
  const n = Math.min(text.length, width + 1);
  let ascii = true;
  for (let i = 0; i < n; i++) {
    const c = text.charCodeAt(i);
    if (c < 0x20 || c > 0x7e) {
      ascii = false;
      break;
    }
  }
  if (ascii) {
    if (text.length <= width) return text;
    return text.slice(0, width - 1).trimEnd() + "…";
  }
  if (cells(text) <= width) return text;
  let out = "",
    used = 0;
  for (const { segment } of segments.segment(text)) {
    const w = cells(segment);
    if (used + w > width - 1) break;
    used += w;
    out += segment;
  }
  return out.trimEnd() + "…";
}

export function elapsed(ms) {
  if (ms < 10_000) return (Math.max(0, ms) / 1000).toFixed(1) + "s";
  const s = Math.floor(ms / 1000);
  return s < 60 ? s + "s" : Math.floor(s / 60) + "m" + String(s % 60).padStart(2, "0") + "s";
}

/**
 * Draw look rows. A row is { dot?, at?, spans: [{ t, c, b?, fx?, since?, give? }], ref?, open?, band? }:
 * - `dot`: "run" breathes; "done" and "fail" flash once after `at`; "quiet" is dim
 * - `fx`: "shine" sweeps light over the text, "clock" counts from `since`, "dot" is an inline status dot
 * - `give`: 1 shortens this span first when the row is too wide, 2 next
 * - `optional`: drop whole statistics from the right before losing the click target
 * - `ref`: ends the row with "#ref ▸" (▾ when open), which the launcher reads for clicks
 * - `spans[].s` on rows with `native`: OMP's own style names, drawn as they are
 * `clock(fast)` asks OMP to repaint on its timer. Rows call it only while they move.
 */
export function paintRows(look, width, theme, clock, wall = Date.now(), motion = appearance.motion) {
  const full = theme.depth === "truecolor";
  const dark = theme.dark !== false;
  const styleKey = `${appearance.detailStyle}|${appearance.detailLineNumbers}|${appearance.accentOverride}`;
  const live = look.live && !look.still && motion !== "off";
  const flash = (at) => (at && !look.still && motion !== "off" && wall >= at ? clamp(1 - (wall - at) / FLASH_MS) : 0);
  const moving = live || look.rows.some((r) => flash(r.at) > 0 || r.spans.some((p) => flash(p.at) > 0));
  if (!moving) {
    const hit = LOOK_CACHE.get(look);
    if (hit && hit.width === width && hit.theme === theme && hit.full === full && hit.dark === dark && hit.motion === motion && hit.styleKey === styleKey) {
      return hit.rows;
    }
  }
  const colors = palette(theme);
  const now = moving ? clock(true) : 0;
  const ink = (cInt, token, text) => {
    if (!text) return "";
    // Themes don't define `notice`; 16-color terminals fall back to accent.
    if (!full) return theme.fg(token === "notice" ? "accent" : token, text);
    return fgEsc(cInt) + text + "\x1b[39m";
  };
  const strong = (text) => "\x1b[1m" + text + "\x1b[22m";
  // Without truecolor there is nothing to fade through: pulse between two tokens.
  const dot = (state, at) => {
    const token = { run: "accent", work: "warning", done: "success", fail: "error", warn: "warning", info: "accent", notice: "notice", say: "text", quiet: "dim" }[state] ?? "dim";
    if (state === "say") return ink(colors.strong, "text", DOT);
    const base = colors[token];
    if ((state === "run" || state === "work") && live) {
      const k = breath(now);
      return ink(mixRgb(mixRgb(colors.ground, base, 0.35), base, k), k > 0.4 ? token : "dim", DOT);
    }
    return ink(mixRgb(base, colors.strong, flash(at)), token, DOT);
  };
  const paint = (part) => {
    const token = part.c ?? "text";
    if (part.fx === "dot") return dot(part.state, part.at);
    if (part.fx === "shine" && live && motion === "full" && full) {
      return paintShine(part.t, colors.shineBase, colors.strong, now, colors.accent);
    }
    const text = ink(part.c === "strong" ? colors.strong : colors[token] ?? colors.text, token === "strong" ? "text" : token, part.t);
    return part.b ? strong(text) : text;
  };
  const dimTailCache = full ? fgEsc(colors.dim) : "";

  const result = look.rows.map((row) => {
    let rowAnimated = false;
    if (!row.native) {
      if (flash(row.at) > 0 || (live && (row.dot === "run" || row.dot === "work"))) {
        rowAnimated = true;
      } else {
        for (const p of row.spans) {
          if (
            flash(p.at) > 0 ||
            (live &&
              (p.fx === "clock" ||
                (p.fx === "shine" && motion === "full" && full) ||
                (p.fx === "dot" && (p.state === "run" || p.state === "work"))))
          ) {
            rowAnimated = true;
            break;
          }
        }
      }
    }
    if (!rowAnimated) {
      const hit = ROW_CACHE.get(row);
      if (hit && hit.width === width && hit.theme === theme && hit.full === full && hit.dark === dark && hit.motion === motion && hit.styleKey === styleKey) {
        return hit.line;
      }
    }
    let line;
    if (row.native) {
      const fallbackToken = {
        cmd: "text",
        flag: "accent",
        str: "success",
        op: "accent",
        gutter: "dim",
        border: "dim",
        borderMuted: "dim",
        borderAccent: "accent",
        notice: "accent",
        strong: "text",
      };
      line = row.spans
        .map((p) => {
          if (!p.t) return "";
          if (!full) {
            const tok = p.s ? (fallbackToken[p.s] ?? p.s) : undefined;
            if (!tok) return p.t;
            return typeof theme.style === "function" ? theme.style(tok, p.t) : theme.fg(tok, p.t);
          }
          const fg = p.s && colors[p.s] !== undefined
            ? colors[p.s]
            : (typeof p.fg === "string" && HEX_RE.test(p.fg) ? hexToRgb(p.fg) : undefined);
          const bg = p.bg && colors[p.bg] !== undefined ? colors[p.bg] : undefined;
          if (fg === undefined && bg === undefined && !p.b) return p.t;
          return (
            (bg !== undefined ? bgEsc(bg) : "") +
            (fg !== undefined ? fgEsc(fg) : "") +
            (p.b ? "\x1b[1m" : "") +
            p.t +
            (p.b ? "\x1b[22m" : "") +
            (fg !== undefined ? "\x1b[39m" : "") +
            (bg !== undefined ? "\x1b[49m" : "")
          );
        })
        .join("");
    } else {
      const spans = [];
      for (const part of row.spans) {
        if (part.fx !== "clock") {
          const text = part.fx === "dot" ? DOT : part.t;
          spans.push({ ...part, t: text, w: cappedWidth(text, width) });
        } else if (live) {
          const text = part.t + elapsed(wall - part.since);
          spans.push({ ...part, t: text, w: cells(text), optional: true });
        }
      }
      const tail = row.ref ? `  #${row.ref} ${row.open ? "▾" : "▸"}` : "";
      const tailW = tail ? cells(tail) : 0;
      const room = width - tailW - 2;
      let totalSpanW = 0;
      for (const p of spans) totalSpanW += p.w;
      let over = totalSpanW - room;
      // Leave a readable piece of the main label. A clock or a diff
      // count is useful only if it fits in full.
      if (over > 0) {
        let spare = 0;
        for (const p of spans) {
          if (p.give === 1) spare += p.w;
          else if (p.give === 2 && p.w > 4) spare += p.w - 4;
        }
        for (let i = spans.length - 1; over > spare && i >= 0; i--) {
          if (!spans[i].optional) continue;
          over -= spans[i].w;
          totalSpanW -= spans[i].w;
          spans.splice(i, 1);
        }
      }
      for (const level of [1, 2]) {
        if (over <= 0) break;
        for (const part of spans) {
          if (part.give !== level || over <= 0) continue;
          const had = part.w;
          // A stub of a command says nothing. Drop it instead.
          const keep = Math.max(0, had - over);
          part.t = level === 1 && keep < 8 ? "" : cut(part.t, Math.max(level === 1 ? 0 : 4, keep));
          part.w = part.t ? cells(part.t) : 0;
          const saved = had - part.w;
          over -= saved;
          totalSpanW -= saved;
        }
      }
      // Fixed text (branches, verbs, failure labels) may itself be too
      // wide. Clip the body before painting, never the reference after it.
      if (over > 0) {
        let left = Math.max(0, room);
        for (const part of spans) {
          part.t = cut(part.t, left);
          part.w = part.t ? cells(part.t) : 0;
          left -= part.w;
        }
      }
      if (room < 0 && tail) {
        const clippedTail = cut(tail.trimStart(), width);
        line = ink(colors.dim, "dim", clippedTail);
      } else {
        let body = (row.dot ? dot(row.dot, row.at) : " ") + " ";
        for (const p of spans) {
          if (p.t) body += paint(p);
        }
        if (tail) {
          body += full ? dimTailCache + tail + "\x1b[39m" : theme.fg("dim", tail);
        }
        line = body;
      }
    }
    if (!rowAnimated) {
      ROW_CACHE.set(row, { width, theme, full, dark, motion, styleKey, line });
    }
    return line;
  });
  if (!moving) {
    LOOK_CACHE.set(look, { width, theme, full, dark, motion, styleKey, rows: result });
  }
  return result;
}

const lookOf = (props) => {
  for (const label of [props?.target, props?.term?.presented?.label])
    if (Array.isArray(label) && label[0]?.look) return label[0].look;
};

export function paintLabel(next, node, cx) {
  const props = node.props();
  if (props?.term?.expanded === true && !props?.term?.compact) return;
  const look = lookOf(props);
  if (!look) return;
  const { truncate } = paintLabel;
  const rows = paintRows(look, cx.width, cx.theme, (fast) => cx.now(fast), Date.now(), cx.reduceMotion ? "off" : appearance.motion).map((row) =>
    truncate(row, cx.width)
  );
  return { rows: cx.height === undefined ? rows : rows.slice(0, Math.max(0, cx.height)) };
}

// Prose starts two cells in, with a dot before its first row. The dot marks
// text the model wrote, not its thoughts: those rows come before it, and
// painting them alone tells how many there are.
function paintProse(next, node, cx) {
  if (cx.width < 24) return;
  const { visibleWidth, sliceColumns, stripEscapes } = paintProse.text;
  const shifted = Object.create(cx, { width: { value: cx.width - 1, enumerable: true } });
  const block = next(node, shifted);
  if (!block.rows.length) return block;
  const children = node.children();
  const first = children.findIndex((c) => c.kind === "md" && (c.props().term?.source ?? c.props().text ?? "").trim());
  let from = 0;
  if (first > 0) {
    const before = Object.create(node, {
      children: { value: () => children.slice(0, first) },
      props: { value: () => ({ ...node.props(), term: { ...node.props().term, thinkingDots: undefined } }) },
    });
    from = next(before, shifted).rows.length;
  }
  let marked = first < 0,
    fence = false;
  const rows = block.rows.map((row, i) => {
    const plain = stripEscapes(row);
    // OMP keeps fences at the edge, so that copied code has no indent.
    if (plain.startsWith("```")) {
      fence = !fence;
      return row;
    }
    if (fence) return row;
    if (!marked && i >= from && plain.trim()) {
      marked = true;
      const mark = cx.theme.depth === "truecolor" ? `\x1b[38;2;${cx.theme.dark === false ? "0;0;0" : "255;255;255"}m${DOT}\x1b[39m` : cx.theme.fg("text", DOT);
      return mark + row;
    }
    // Keep the pulse in the column of the dots.
    if (/^\s+[✻✼❉❊✺✹✸✶✳] Thinking(?= · |$)/u.test(plain))
      return sliceColumns(row, plain.length - plain.trimStart().length, visibleWidth(plain));
    return row === "" ? row : " " + row;
  });
  const hits = block.hits?.map((hit) => ({ ...hit, col: hit.col + 1 }));
  const cursor = block.cursor && { ...block.cursor, col: block.cursor.col + 1 };
  return { ...block, rows, ...(hits ? { hits } : {}), ...(cursor ? { cursor } : {}) };
}

/** Attach the painters. Resolves to { labels, dispose }: whether look rows are drawn, and the way out. */
export async function attachLook() {
  const { truncate, sliceColumns, visibleWidth } = await import("@oh-my-pi/pi-tui/text/width");
  const { stripEscapes } = await import("@oh-my-pi/pi-tui/text/ansi");
  paintLabel.truncate = truncate;
  paintProse.text = { visibleWidth, sliceColumns, stripEscapes };
  const undo = [];
  const tools = await wrapPainter("tool", "omp.tool", paintLabel, { prefix: true, probe: "omp.tool.bash" });
  if (tools) undo.push(tools);
  for (const role of ["omp.presented", "omp.notice.ttsr", "omp.notice.todo", "omp.advisor", "omp.skill", "omp.diagnostics.late", "omp.notice.async"]) {
    const off = await wrapPainter("tool", role, paintLabel);
    if (off) undo.push(off);
  }
  const prose = await wrapPainter("col", "omp.assistant", paintProse);
  if (prose) undo.push(prose);
  return { labels: !!tools, dispose: () => undo.forEach((fn) => fn()) };
}
