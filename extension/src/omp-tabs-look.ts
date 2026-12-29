// How the transcript looks: one column of dots, a breathing newest group and
// quiet finished ones. The fold module describes each row as plain data on
// the first span of its label (`look`), and the painters here draw it. Where
// they can't attach, OMP draws the label itself, as it did before.

export const DOT = "●";
const FLASH_MS = 600;
export const appearance = (() => {
  const defaults = { motion: "subtle", liveGroup: "auto", outputPreview: 2, highlightFailures: true, detailRows: 0, chimeAfter: 5, nativeHint: "Esc → Ctrl+O" };
  try {
    return { ...defaults, ...JSON.parse(process.env.OMP_TABS_APPEARANCE || "{}") };
  } catch {
    return defaults;
  }
})();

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

const rgb = (hex) => [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16));
const clamp = (x) => Math.max(0, Math.min(1, x));
export function mix(from, to, share) {
  const a = rgb(from),
    b = rgb(to);
  return "#" + a.map((v, i) => Math.round(v + (b[i] - v) * clamp(share)).toString(16).padStart(2, "0")).join("");
}

// Colors come from the theme, so light themes and custom ones keep working.
// `strong` is the brightest ink against the theme's background.
function palette(theme) {
  const dark = theme.dark !== false;
  const get = (token, fallback) => {
    try {
      const hex = theme.hex(token);
      return /^#[0-9a-f]{6}$/i.test(hex) ? hex : fallback;
    } catch {
      return fallback;
    }
  };
  return {
    strong: dark ? "#ffffff" : "#000000",
    ground: dark ? "#0b0d10" : "#ffffff",
    text: get("text", dark ? "#d7e1ed" : "#24292f"),
    accent: get("accent", "#84baf1"),
    success: get("success", "#83cda2"),
    error: get("error", "#f28580"),
    warning: get("warning", "#f0bb6b"),
    muted: get("muted", "#8b99ab"),
    dim: get("dim", "#5d6877"),
    // IRC notices carry their own soft violet; themes have no key for it.
    notice: dark ? "#c696ff" : "#8250df",
  };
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
export function cut(text, width) {
  if (cells(text) <= width) return text;
  if (width < 1) return "";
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
  const colors = palette(theme);
  const full = theme.depth === "truecolor";
  const live = look.live && !look.still && motion !== "off";
  const flash = (at) => (at && !look.still && motion !== "off" ? clamp(1 - (wall - at) / FLASH_MS) : 0);
  const moving = live || look.rows.some((r) => flash(r.at) > 0 || r.spans.some((p) => flash(p.at) > 0));
  const now = moving ? clock(true) : 0;
  const ink = (hex, token, text) => {
    if (!text) return "";
    // Themes don't define `notice`; 16-color terminals fall back to accent.
    if (!full) return theme.fg(token === "notice" ? "accent" : token, text);
    return `\x1b[38;2;${rgb(hex).join(";")}m${text}\x1b[39m`;
  };
  const strong = (text) => "\x1b[1m" + text + "\x1b[22m";
  // Without truecolor there is nothing to fade through: pulse between two tokens.
  const dot = (state, at) => {
    const token = { run: "accent", work: "warning", done: "success", fail: "error", warn: "warning", info: "accent", notice: "notice", say: "text", quiet: "dim" }[state] ?? "dim";
    if (state === "say") return ink(colors.strong, "text", DOT);
    const base = colors[token];
    if ((state === "run" || state === "work") && live) {
      const k = breath(now);
      return ink(mix(mix(colors.ground, base, 0.35), base, k), k > 0.4 ? token : "dim", DOT);
    }
    return ink(mix(base, colors.strong, flash(at)), token, DOT);
  };
  const paint = (part) => {
    const token = part.c ?? "text";
    if (part.fx === "dot") return dot(part.state, part.at);
    if (part.fx === "shine" && live && motion === "full" && full) {
      const chars = [...segments.segment(part.t)].map((x) => x.segment);
      const lit = sweep(chars.length, now);
      return chars.map((ch, i) => ink(mix(mix(colors.dim, colors.text, 0.8), colors.strong, lit[i]), "text", ch)).join("");
    }
    const text = ink(part.c === "strong" ? colors.strong : colors[token] ?? colors.text, token === "strong" ? "text" : token, part.t);
    return part.b ? strong(text) : text;
  };
  const band = full && look.band ? mix(colors.ground, colors.strong, live ? 0.075 : 0.045) : undefined;

  return look.rows.map((row) => {
    let line;
    if (row.native) {
      line = row.spans.map((p) => (p.s ? theme.style(p.s, p.t) : p.t)).join("");
    } else {
      const spans = [];
      for (const part of row.spans) {
        if (part.fx !== "clock") spans.push({ ...part, t: part.fx === "dot" ? DOT : part.t });
        else if (live) spans.push({ ...part, t: part.t + elapsed(wall - part.since), optional: true });
      }
      const tail = row.ref ? `  #${row.ref} ${row.open ? "▾" : "▸"}` : "";
      const room = width - cells(tail) - 2;
      let over = spans.reduce((n, p) => n + cells(p.t), 0) - room;
      // Leave a readable piece of the main label. A clock or a diff
      // count is useful only if it fits in full.
      if (over > 0) {
        const spare = spans.reduce((n, p) => n + (p.give === 1 ? cells(p.t) : p.give === 2 ? Math.max(0, cells(p.t) - 4) : 0), 0);
        for (let i = spans.length - 1; over > spare && i >= 0; i--) {
          if (!spans[i].optional) continue;
          over -= cells(spans[i].t);
          spans.splice(i, 1);
        }
      }
      for (const level of [1, 2]) {
        if (over <= 0) break;
        for (const part of spans) {
          if (part.give !== level || over <= 0) continue;
          const had = cells(part.t);
          // A stub of a command says nothing. Drop it instead.
          const keep = Math.max(0, had - over);
          part.t = level === 1 && keep < 8 ? "" : cut(part.t, Math.max(level === 1 ? 0 : 4, keep));
          over -= had - cells(part.t);
        }
      }
      // Fixed text (branches, verbs, failure labels) may itself be too
      // wide. Clip the body before painting, never the reference after it.
      if (over > 0) {
        let left = Math.max(0, room);
        for (const part of spans) {
          part.t = cut(part.t, left);
          left -= cells(part.t);
        }
      }
      if (room < 0 && tail) line = ink(colors.dim, "dim", cut(tail.trimStart(), width));
      else line = (row.dot ? dot(row.dot, row.at) : " ") + " " + spans.filter((p) => p.t).map(paint).join("") + ink(colors.dim, "dim", tail);
    }
    if (!band) return line;
    const open = `\x1b[48;2;${rgb(band).join(";")}m`;
    const pad = " ".repeat(Math.max(0, width - cells(Bun.stripANSI(line))));
    return open + line.replace(/\x1b\[(?:0|49)m/g, "$&" + open) + pad + "\x1b[49m";
  });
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
