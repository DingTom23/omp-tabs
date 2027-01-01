// Draws a dedicated thinking-effort segment in OMP's composer status bar.
// OMP's statusLine schema only accepts its built-in segment ids, so the
// extension injects a synthetic seg node through the status-role painters.
// With Claude shape, side "left" lands in the bottom bar below the prompt.
import { appearance, wrapPainter } from "./omp-tabs-look.ts";
import { thinkingLevelOf } from "./omp-tabs-thinking.ts";

const DEFAULT_SIDE = "left";

const THINKING_TOKENS = {
  off: "thinkingOff",
  minimal: "thinkingMinimal",
  low: "thinkingLow",
  medium: "thinkingMedium",
  high: "thinkingHigh",
  xhigh: "thinkingXhigh",
  max: "thinkingMax",
  persistent: "thinkingPersistent",
};

export function parseEffortPlacement(value) {
  const raw = typeof value === "string" ? value.trim().toLowerCase().replace(/\s+/g, " ") : "";
  if (!raw) return { side: DEFAULT_SIDE, index: null };
  const parts = raw.split(" ");
  if (parts[0] === "off") return { side: "off", index: null };
  if (parts[0] !== "left" && parts[0] !== "right") return { side: DEFAULT_SIDE, index: null };
  if (parts.length === 1) return { side: parts[0], index: null };
  const index = Number(parts[1]);
  if (Number.isInteger(index) && index >= 0 && index <= 99) return { side: parts[0], index };
  return { side: parts[0], index: null };
}

export function effortThemeToken(level) {
  const key = String(level || "").trim().toLowerCase();
  if (!key) return "";
  if (key === "auto") return "muted";
  return THINKING_TOKENS[key] ?? "thinkingOff";
}

export function effortLook(level) {
  const key = String(level || "").trim().toLowerCase();
  if (!key) return null;
  const token = effortThemeToken(key);
  if (key === "off") {
    return {
      title: "Thinking effort: off",
      pieces: [
        { icon: "status.disabled", s: token },
        { t: "off", s: token },
      ],
    };
  }
  // OMP's thinking.<level> symbols already carry the level text (for example
  // "◒ high" in unicode and "[high]" in ascii). Unknown levels fall back to
  // the plain level word.
  return {
    title: `Thinking effort: ${key}`,
    pieces: [{ icon: `thinking.${key}`, else: key, s: token, space: "none" }],
  };
}

function stateOf(value) {
  return value && typeof value === "object" ? value : { level: "", side: DEFAULT_SIDE, index: null };
}

function effortLevelFromModelProps(props) {
  const pieces = props?.term?.pieces;
  if (Array.isArray(pieces)) {
    for (let i = 0; i < pieces.length; i++) {
      const piece = pieces[i];
      const icon = typeof piece?.icon === "string" ? piece.icon : "";
      if (icon.startsWith("thinking.")) {
        const key = icon.slice("thinking.".length);
        if (key === "autoPending") return "auto";
        if (key) return key;
        if (typeof piece.else === "string" && piece.else.trim()) return piece.else.trim();
      }
      if (icon === "status.disabled") {
        const next = pieces[i + 1];
        if (typeof next?.t === "string" && next.t.trim()) return next.t.trim();
      }
    }
  }
  const spans = props?.spans;
  if (Array.isArray(spans)) {
    for (const span of spans) {
      if (typeof span?.s === "string" && span.s.toLowerCase().startsWith("thinking") && typeof span.t === "string" && span.t.trim()) {
        return span.t.trim();
      }
      if (span?.t === "auto" && span?.s === "muted") return "auto";
    }
  }
  return "";
}

// OMP keeps the live thinking level on the model status segment (its spans
// and look pieces). Reading it from the sibling segment keeps the injected
// effort badge in sync with /effort without depending on event delivery.
export function effortLevelFromSegs(segs) {
  if (!Array.isArray(segs)) return "";
  for (const seg of segs) {
    try {
      const props = seg?.props?.();
      if (props?.role !== "omp.status.model") continue;
      const level = effortLevelFromModelProps(props);
      if (level) return level;
    } catch {
      /* ignore a host segment that is mid-disposal */
    }
  }
  return "";
}

// Once effort lives in its own segment, drop OMP's compact thinking prefix
// from the model segment so the same state is not shown twice.
function stripThinkingFromModelProps(props) {
  if (!props || props.role !== "omp.status.model") return props;
  let changed = false;
  let pieces = props.term?.pieces;
  if (Array.isArray(pieces)) {
    const kept = [];
    for (let i = 0; i < pieces.length; i++) {
      const piece = pieces[i];
      const icon = typeof piece?.icon === "string" ? piece.icon : "";
      if (icon.startsWith("thinking.")) {
        changed = true;
        continue;
      }
      if (icon === "status.disabled") {
        const next = pieces[i + 1];
        if (typeof next?.t === "string" && next.t.trim().toLowerCase() === "off") {
          changed = true;
          i++;
          continue;
        }
      }
      kept.push(piece);
    }
    if (changed) pieces = kept;
  }
  let spans = props.spans;
  if (Array.isArray(spans)) {
    const kept = [];
    for (let i = 0; i < spans.length; i++) {
      const span = spans[i];
      if (typeof span?.s === "string" && span.s.toLowerCase().startsWith("thinking")) {
        changed = true;
        continue;
      }
      const next = spans[i + 1];
      const dotBeforeLevel =
        span?.t === " · " &&
        span?.s === "dim" &&
        next &&
        ((typeof next.s === "string" && next.s.toLowerCase().startsWith("thinking")) ||
          (next.s === "muted" && typeof next.t === "string" && /^(auto|off)$/i.test(next.t.trim())));
      if (dotBeforeLevel) {
        changed = true;
        i++;
        continue;
      }
      kept.push(span);
    }
    if (changed) spans = kept;
  }
  if (!changed) return props;
  const next = { ...props };
  if (Array.isArray(props.term?.pieces)) next.term = { ...props.term, pieces };
  if (Array.isArray(props.spans)) next.spans = spans;
  return next;
}

const MODEL_SEG_PROXIES = new WeakMap();

function modelSegmentWithoutThinking(node) {
  let wrapped = MODEL_SEG_PROXIES.get(node);
  if (!wrapped) {
    wrapped = {
      kind: node.kind,
      key: (...args) => (typeof node.key === "function" ? node.key(...args) : undefined),
      children: (...args) => (typeof node.children === "function" ? node.children(...args) : []),
      onDispose: (...args) => (typeof node.onDispose === "function" ? node.onDispose(...args) : undefined),
      props: () => stripThinkingFromModelProps(node.props()),
    };
    MODEL_SEG_PROXIES.set(node, wrapped);
  }
  return wrapped;
}

export function injectEffortSegments(segs, effortNode, state) {
  if (!Array.isArray(segs) || !effortNode || !state || state.side === "off" || !state.level) return segs;
  const side = state.side === "right" ? "right" : "left";
  const sideOf = (node) => {
    try {
      return node?.props?.()?.side === "right" ? "right" : "left";
    } catch {
      return "left";
    }
  };
  const peers = segs.filter((node) => sideOf(node) === side);
  const index = state.index == null ? peers.length : Math.max(0, Math.min(peers.length, state.index));
  if (index < peers.length) {
    const at = segs.indexOf(peers[index]);
    if (at >= 0) return [...segs.slice(0, at), effortNode, ...segs.slice(at)];
  }
  let last = -1;
  for (let i = 0; i < segs.length; i++) if (sideOf(segs[i]) === side) last = i;
  if (last >= 0) return [...segs.slice(0, last + 1), effortNode, ...segs.slice(last + 1)];
  return side === "left" ? [effortNode, ...segs] : [...segs, effortNode];
}

function makeEffortNode(state) {
  const look = state.side === "off" ? null : effortLook(state.level);
  return {
    kind: "seg",
    key: () => "effort",
    children: () => [],
    onDispose: () => {},
    props: () => {
      if (!look) return { hidden: true };
      return {
        role: "omp.status.effort",
        side: state.side === "right" ? "right" : "left",
        priority: 999,
        term: look,
      };
    },
  };
}

export function installStatusEffort(pi, options = {}) {
  const initial = parseEffortPlacement(appearance.statusEffort);
  let current = { level: "", side: initial.side, index: initial.index };
  let effortSignal = null;
  let undo = [];
  let attaching = null;
  let closed = false;
  let lastCtx = null;

  const readState = () => (effortSignal ? effortSignal() : current);
  const publish = () => {
    if (effortSignal) effortSignal.set({ ...current });
  };
  const setLevel = (level) => {
    const next = typeof level === "string" ? level.trim() : "";
    if (next === current.level) return;
    current = { ...current, level: next };
    publish();
  };
  const setPlacement = (raw) => {
    const next = parseEffortPlacement(raw);
    if (next.side === current.side && next.index === current.index) return;
    current = { ...current, side: next.side, index: next.index };
    publish();
  };
  const accept = (ctx) =>
    Boolean(ctx) &&
    (ctx.mode === undefined || ctx.mode === "tui") &&
    (ctx.agent?.kind === undefined || ctx.agent.kind === "main");
  const sync = (ctx) => {
    if (!accept(ctx)) return;
    lastCtx = ctx;
    setLevel(thinkingLevelOf(ctx));
  };

  const apply = (next, node, cx) => {
    try {
      const proxy = {
        kind: node.kind,
        props: () => {
          const props = node.props();
          const term = props?.term;
          const state = stateOf(readState());
          if (!term || state.side === "off") return props;
          const segs = Array.isArray(term.segs) ? term.segs : typeof node.children === "function" ? node.children() : [];
          const level = effortLevelFromSegs(segs) || thinkingLevelOf(lastCtx) || state.level;
          if (!level) return props;
          const effective = { ...state, level };
          const displaySegs = segs.map((seg) => {
            try {
              return seg?.props?.().role === "omp.status.model" ? modelSegmentWithoutThinking(seg) : seg;
            } catch {
              return seg;
            }
          });
          const nextSegs = injectEffortSegments(displaySegs, makeEffortNode(effective), effective);
          return nextSegs === displaySegs ? props : { ...props, term: { ...term, segs: nextSegs } };
        },
        children: (...args) => (typeof node.children === "function" ? node.children(...args) : []),
        key: (...args) => (typeof node.key === "function" ? node.key(...args) : undefined),
        onDispose: (...args) => (typeof node.onDispose === "function" ? node.onDispose(...args) : undefined),
      };
      return next(proxy, cx);
    } catch {
      return next(node, cx);
    }
  };

  const unwrap = () => {
    const pending = undo;
    undo = [];
    for (const off of pending) {
      try {
        off?.();
      } catch {
        /* extension reload or teardown */
      }
    }
  };
  const attach = () => {
    if (closed || attaching) return attaching ?? Promise.resolve();
    if (undo.length) return Promise.resolve();
    attaching = (async () => {
      if (!effortSignal) {
        // @oh-my-pi/pi-tui is supplied by OMP at runtime and absent from node_modules in tests.
        const factory = options.signalFactory ?? (await import("@oh-my-pi/pi-tui")).signal;
        if (typeof factory !== "function") return;
        effortSignal = factory({ ...current });
      }
      const wrap = options.wrap ?? wrapPainter;
      const offs = await Promise.all([
        wrap("status", "omp.status", apply),
        wrap("status", "omp.status.top", apply),
      ]);
      if (closed) {
        for (const off of offs) off?.();
        return;
      }
      undo = offs.filter(Boolean);
    })()
      .catch(() => {})
      .finally(() => {
        attaching = null;
      });
    return attaching;
  };
  // OMP registers its built-in role painters after extensions load. Re-wrap
  // on session start so the chain sits on top of the live painters instead
  // of being overwritten by TUI initialization that follows our load.
  const reattach = async () => {
    if (attaching) await attaching;
    unwrap();
    return attach();
  };

  const events = [
    "session_start",
    "session_switch",
    "session_branch",
    "session_tree",
    "session_clear",
    "model_changed",
    "thinking_level_changed",
    "before_agent_start",
  ];
  for (const name of events) {
    pi?.on?.(name, (_event, ctx) => {
      sync(ctx);
      if (name === "session_start" || name === "session_switch") void reattach();
    });
  }
  pi?.on?.("session_shutdown", () => {
    lastCtx = null;
    unwrap();
  });

  const refresh = () => {
    setPlacement(appearance.statusEffort);
    if (lastCtx) setLevel(thinkingLevelOf(lastCtx));
  };
  const dispose = () => {
    closed = true;
    unwrap();
    effortSignal = null;
  };
  const ready = attach();
  return { ready, attach, reattach, refresh, dispose, state: () => ({ ...current }) };
}
