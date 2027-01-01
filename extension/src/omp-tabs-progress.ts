// Live status for one foreground agent. No content is copied to the
// launcher. The small, transient tokenization batch is discarded on flush.
import { existsSync, readFileSync, renameSync } from "node:fs";
import { appearance, breath, cut, mix, paintShine, wrapPainter } from "./omp-tabs-look.ts";

const number = new Intl.NumberFormat("en-US");
const seconds = (ms) => Math.max(0, Math.floor(ms / 1000));
function duration(ms) {
  const s = seconds(ms);
  return s < 60 ? s + "s" : Math.floor(s / 60) + "m" + String(s % 60).padStart(2, "0") + "s";
}

export function createMeter(now = () => performance.now()) {
  let started, lastData, phase, reported, estimated, pending, counter;
  let settled, provisional, highWater;
  function reset() {
    phase = "off";
    started = lastData = undefined;
    reported = estimated = 0;
    settled = highWater = 0;
    provisional = false;
    pending = "";
    counter = undefined;
  }
  reset();
  function begin(count) {
    reset();
    request(count);
  }
  // One user turn may span many model requests separated by tool use.
  // Usage snapshots are cumulative within a request, never across requests.
  function request(count) {
    counter = count;
    started ??= now();
    lastData = now();
    reported = estimated = 0;
    pending = "";
    phase = "waiting";
  }
  function flush() {
    if (!pending) return;
    const batch = pending;
    pending = "";
    let n;
    try {
      n = counter?.(batch);
    } catch {
      /* unknown encoding */
    }
    estimated += Number.isFinite(n) && n > 0 ? n : Math.ceil(Buffer.byteLength(batch, "utf8") / 4);
  }
  // Some providers report output only at the end of a request (Anthropic
  // sends 1 when it starts), so the local estimate keeps running beside it.
  function report(usage) {
    const value = usage?.output || usage?.reasoningTokens;
    if (Number.isSafeInteger(value) && value > reported) {
      reported = value;
      lastData = now();
    }
  }
  function update(event, usage) {
    if (!event || !/^(thinking|text|toolcall)_(start|delta)$/.test(event.type)) return;
    if (phase === "off") begin();
    phase = event.type.startsWith("thinking_") ? "thinking" : "streaming";
    report(usage);
    if (event.type.endsWith("_delta") && typeof event.delta === "string" && event.delta.length) {
      lastData = now();
      pending += event.delta;
      if (pending.length >= 4096) flush();
    }
  }
  // A request that ended normally has the provider's final count. One that
  // was stopped or failed may only have the count it started with.
  function finish(usage, stopReason) {
    if (phase === "off" || phase === "tools") return;
    report(usage);
    flush();
    const cut = stopReason === "aborted" || stopReason === "error";
    const count = reported && !cut ? reported : Math.max(reported, estimated);
    settled += count;
    if (count > reported) provisional = true;
    reported = estimated = 0;
    counter = undefined;
    phase = "tools";
  }
  function sample() {
    if (phase === "off") return;
    flush();
    const time = now();
    const total = settled + Math.max(reported, estimated);
    // A provider can reconcile a slightly high estimate at message end.
    // Keep the visible counter monotonic, marked approximate until caught up.
    highWater = Math.max(highWater, total);
    return {
      phase,
      elapsed: duration(time - started),
      count: highWater,
      approx: provisional || estimated > reported || total < highWater,
      quiet:
        phase !== "tools" && lastData != null && time - lastData >= 8000 ? duration(time - lastData) : "",
    };
  }
  return { begin, request, finish, reset, update, sample };
}

export function meterLabel(state, en, room) {
  if (!state || room < 2 || (!state.count && state.phase === "tools")) return "";
  const count = state.count > 0 ? (state.approx ? "≈" : "") + number.format(state.count) + " tokens" : "";
  const quiet = state.quiet ? (en ? "idle " + state.quiet : state.quiet + " 无新数据") : "";
  const waiting = (en ? "Waiting " : "等待响应 ") + state.elapsed;
  const candidates = count
    ? [[count, state.elapsed, quiet].filter(Boolean).join(" · "), count + " · " + state.elapsed, count]
    : [waiting];
  return (
    candidates.find((s) => Bun.stringWidth(s) <= room) ?? (state.elapsed.length <= room ? state.elapsed : "")
  );
}

export async function loadCounter() {
  try {
    const { countTokens, Encoding } = await import("@oh-my-pi/pi-natives");
    const { tokenizerEncodingForModel } = await import("@oh-my-pi/pi-agent-core");
    return (model) => {
      const encoding = tokenizerEncodingForModel(model) ?? Encoding.O200kBase;
      return (text) => countTokens(text, encoding);
    };
  } catch {
    return undefined;
  }
}

// The dock never reaches scrollback, so this row may move freely: a turning
// star, the meter, what the agent is doing with light over it, then the key
// that stops it. The launcher finds the row by its star or key and the meter.
// None of these has an emoji form. Windows Terminal draws ✳ as a green tile.
const STAR = ["✢", "✶", "✻", "✽", "✻", "✶"];
export function workRow(label, doing, key, quiet, cx, motion = appearance.motion) {
  const { theme } = cx;
  if (theme.depth !== "truecolor" || cx.reduceMotion || motion === "off") return;
  const now = cx.now(true);
  let room = cx.width - 2 - Bun.stringWidth(label);
  if (room < 0) return;
  const stop = room >= 3 + Bun.stringWidth(key) ? "   " + key : "";
  room -= Bun.stringWidth(stop) + 3;
  let text = "";
  const strong = theme.dark === false ? "#000000" : "#ffffff";
  const accentHex = theme.hex(quiet ? "warning" : "accent") || (quiet ? "#f0bb6b" : "#84baf1");
  if (doing && room >= 8) {
    const title = cut(doing, room);
    text = theme.fg("dim", " · ");
    if (motion === "full") {
      text += paintShine(title, theme.hex("muted") || "#8b99ab", strong, now, accentHex);
    } else text += theme.fg("muted", title);
  }
  const starGlyph = STAR[Math.floor(now / 125) % STAR.length];
  const starHex = mix(accentHex, strong, 0.1 + 0.55 * breath(now));
  const starR = Number.parseInt(starHex.slice(1, 3), 16);
  const starG = Number.parseInt(starHex.slice(3, 5), 16);
  const starB = Number.parseInt(starHex.slice(5, 7), 16);
  return (
    `\x1b[38;2;${starR};${starG};${starB}m${starGlyph}\x1b[39m ` +
    theme.fg(quiet ? "warning" : "muted", label) +
    text +
    theme.fg("dim", stop)
  );
}

const EN_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

export function replyTime(at, now = new Date(), en = false) {
  const d = new Date(at);
  if (!Number.isFinite(d.getTime())) return "";
  const clock = [d.getHours(), d.getMinutes()].map((n) => String(n).padStart(2, "0")).join(":");
  const sameYear = d.getFullYear() === now.getFullYear();
  if (sameYear && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) return clock;
  if (en) {
    const day = EN_MONTHS[d.getMonth()] + " " + d.getDate();
    return (sameYear ? day : day + ", " + d.getFullYear()) + " " + clock;
  }
  return (sameYear ? "" : d.getFullYear() + "年") + (d.getMonth() + 1) + "月" + d.getDate() + "日 " + clock;
}

// The node's "at" identifies the start of a response. The clock belongs to
// its end, including on replay when the provider didn't record completedAt.
// An interrupted turn ends at the abort, even when it kept no final text.
export function replyEnd(m, recordedAt) {
  if (m?.role !== "assistant" || !Number.isFinite(m.timestamp)) return;
  if (m.stopReason !== "aborted") {
    if (!["stop", "length"].includes(m.stopReason)) return;
    if (!Array.isArray(m.content) || m.content.some((p) => p.type === "toolCall") ||
        !m.content.some((p) => p.type === "text" && p.text?.trim())) return;
  }
  if (Number.isFinite(m.completedAt) && m.completedAt >= m.timestamp) return m.completedAt;
  if (Number.isFinite(m.duration) && m.duration > 0) return m.timestamp + m.duration;
  return Number.isFinite(recordedAt) ? recordedAt : m.timestamp;
}

export function turnUsageText(node) {
  const children = node?.children?.();
  if (!Array.isArray(children)) return "";
  for (let i = children.length - 1; i >= 0; i--) {
    const child = children[i];
    if (child?.props?.()?.role !== "omp.turn.usage") continue;
    const textNode = child.children?.()?.find?.((c) => c?.key?.() === "text");
    const text = textNode?.props?.()?.text;
    return typeof text === "string" ? text.trim() : "";
  }
  return "";
}

export function appendReplyTime(block, label, cx, node, { stripEscapes, visibleWidth, sliceColumns }) {
  if (!label || !block?.rows?.length) return block;
  const usage = turnUsageText(node);
  if (usage) {
    let target = -1;
    for (let i = block.rows.length - 1; i >= Math.max(0, block.rows.length - 4); i--) {
      if (stripEscapes(block.rows[i]).trimEnd().endsWith(usage)) {
        target = i;
        break;
      }
    }
    if (target < 0) {
      const children = node?.children?.();
      const lastChild = Array.isArray(children) ? children.at(-1) : undefined;
      if (lastChild?.props?.()?.role === "omp.turn.usage") {
        const tail = usage.split(/\s+/).at(-1);
        if (tail && stripEscapes(block.rows.at(-1)).trimEnd().endsWith(tail)) {
          target = block.rows.length - 1;
        }
      }
    }
    if (target >= 0) {
      const used = visibleWidth(stripEscapes(block.rows[target]).trimEnd());
      const suffix = " · " + label;
      if (used + visibleWidth(suffix) <= cx.width) {
        const rows = block.rows.slice();
        rows[target] = sliceColumns(rows[target], 0, used) + cx.theme.fg("dim", suffix);
        return { ...block, rows };
      }
    }
  }
  if (block.rows.length >= cx.height || visibleWidth(label) + 2 > cx.width) return block;
  return { ...block, rows: [...block.rows, "  " + cx.theme.fg("dim", label)] };
}

async function decorate(en, replies) {
  const { stripEscapes } = await import("@oh-my-pi/pi-tui/text/ansi");
  const { sliceColumns, visibleWidth, truncate } = await import("@oh-my-pi/pi-tui/text/width");
  const { signal } = await import("@oh-my-pi/pi-tui");
  const reading = signal(undefined);
  const restore = [];
  const revision = signal(0);
  let version = 0;
  await wrap("col", "omp.assistant", (block, _term, cx, { at }, node) => {
    if (!at || !block.rows.length) return block;
    revision(); // the final paint can precede agent_end
    const end = replies.get(at);
    if (!end) return block;
    const label = replyTime(end, new Date(), en);
    return appendReplyTime(block, label, cx, node, { stripEscapes, visibleWidth, sliceColumns });
  });
  async function wrap(kind, role, apply) {
    const off = await wrapPainter(kind, role, (next, node, cx) => {
      const block = next(node, cx);
      try {
        const props = node.props();
        return apply(block, props.term, cx, props, node) ?? block;
      } catch {
        return block;
      }
    });
    if (off) restore.push(off);
  }
  await wrap("col", "omp.assistant", (block, term, cx) => {
    if (!term?.thinkingDots) return;
    const state = reading();
    if (state?.phase !== "thinking") return;
    for (let i = block.rows.length - 1; i >= 0; i--) {
      const line = block.rows[i];
      const stem = stripEscapes(line).match(/^\s*[✻✼❉❊✺✹✸✶✳] Thinking(?= · |$)/u)?.[0];
      if (!stem) continue;
      const w = visibleWidth(stem);
      const label = meterLabel(state, en, cx.width - w - 3);
      if (!label) return;
      const rows = block.rows.slice();
      rows[i] =
        sliceColumns(line, 0, w) +
        cx.theme.fg("muted", " · ") +
        cx.theme.fg(state.quiet ? "warning" : "accent", label);
      return { ...block, rows };
    }
  });
  await wrap("row", "omp.working", (block, term, cx) => {
    if (term?.look !== "working") return;
    const state = reading();
    if (!state || state.phase === "thinking") return;
    const line = block.rows.at(-1);
    const plain = stripEscapes(line);
    const key = plain.match(/^\s*(?:⎋|esc)\s+/i)?.[0];
    if (!key) return;
    const w = visibleWidth(key);
    const label = meterLabel(state, en, cx.width - w);
    if (!label) return;
    const idle = /^Working(?:…|\.\.\.)?\s*$/.test(plain.slice(key.length));
    const rows = block.rows.slice();
    const work = workRow(label, idle ? "" : plain.slice(key.length).trim(), key.trim(), state.quiet, cx);
    if (work) {
      rows[rows.length - 1] = work;
      return { ...block, rows };
    }
    const tail = idle ? "" : " · " + sliceColumns(line, w, cx.width);
    rows[rows.length - 1] = truncate(
      sliceColumns(line, 0, w) + cx.theme.fg(state.quiet ? "warning" : "muted", label) + tail,
      cx.width
    );
    return { ...block, rows };
  });
  return { set: (value) => reading.set(value), redraw: () => revision.set(++version), dispose: () => restore.forEach((fn) => fn()) };
}

export function installProgress(pi, channel) {
  const meter = createMeter();
  let ui,
    counter,
    last,
    activityAt = 0,
    active = false;
  const on = (name, fn) =>
    pi.on(name, (ev, ctx) => {
      if (ctx?.mode === "tui" && ctx?.agent?.kind === "main") return fn(ev, ctx);
    });
  function refresh() {
    const next = meter.sample();
    if (
      next?.phase === last?.phase &&
      next?.count === last?.count &&
      next?.approx === last?.approx &&
      next?.elapsed === last?.elapsed &&
      next?.quiet === last?.quiet
    )
      return;
    last = next;
    ui?.set(next);
  }
  function reset() {
    meter.reset();
    refresh();
  }
  function activity() {
    activityAt = Date.now();
  }
  const replies = new Map();
  function restoreReplies(_, ctx) {
    replies.clear();
    for (const entry of ctx.sessionManager?.getBranch?.() ?? []) {
      if (entry.type !== "message") continue;
      const end = replyEnd(entry.message, Date.parse(entry.timestamp));
      if (end) replies.set(entry.message.timestamp, end);
    }
    ui?.redraw();
  }
  for (const name of ["session_start", "session_switch", "session_clear", "session_branch", "session_tree", "session_compact"])
    on(name, restoreReplies);
  on("session_start", async () => {
    if (ui) return;
    try {
      ui = await decorate(process.env.OMP_TABS_LANG === "en", replies);
    } catch {
      /* native UI on other versions */
    }
    counter = await loadCounter();
  });
  on("agent_start", (_, ctx) => {
    active = true;
    meter.begin(counter?.(ctx.model));
    refresh();
  });
  on("turn_start", (_, ctx) => {
    active = true;
    meter.request(counter?.(ctx.model));
    refresh();
  });
  on("message_start", (ev, ctx) => {
    if (ev.message?.role !== "assistant") return;
    active = true;
    if (!last || last.phase === "tools") meter.request(counter?.(ctx.model));
  });
  // OMP hands message_update to extensions later than message_end, so the
  // last deltas of a reply can arrive after it ended. They are counted.
  let ended;
  on("message_update", (ev) => {
    if (!active || ev.message?.role !== "assistant" || ev.message.timestamp === ended) return;
    const delta = ev.assistantMessageEvent;
    if (delta?.delta?.length) activity();
    meter.update(delta, ev.message.usage);
  });
  on("message_end", (ev) => {
    if (ev.message?.role === "assistant") {
      activity();
      ended = ev.message.timestamp;
      meter.finish(ev.message.usage, ev.message.stopReason);
      refresh();
    }
  });
  for (const event of ["tool_execution_start", "tool_execution_end"]) on(event, activity);
  on("agent_end", (ev) => {
    if (!ev.willContinue) {
      const reply = ev.messages?.findLast((m) => m.role === "assistant");
      const end = replyEnd(reply, Date.now());
      if (end) {
        replies.set(reply.timestamp, end);
        ui?.redraw();
      }
    }
    activity();
    active = false;
    reset();
  });
  for (const event of [
    "session_switch",
    "session_clear",
    "session_branch",
    "session_tree",
    "session_compact",
    "auto_retry_start",
  ])
    on(event, () => {
      active = false;
      reset();
    });
  on("session_shutdown", () => {
    active = false;
    reset();
    ui?.dispose();
    ui = undefined;
  });
  return () => {
    refresh();
    if (!activityAt) return;
    const stamp = activityAt;
    activityAt = 0;
    // While reading history the launcher leaves a timestamp. Signal only
    // once, without sending any text or writing on each animation frame.
    try {
      const watch = channel + ".watch";
      if (existsSync(watch) && Number(readFileSync(watch, "utf8")) <= stamp)
        renameSync(watch, channel + ".activity");
    } catch {
      /* already returned to the bottom */
    }
  };
}
