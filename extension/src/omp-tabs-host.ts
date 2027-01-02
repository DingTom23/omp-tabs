// Loaded only by omp-tabs. Signalling never types into the user's composer.
import { existsSync, readFileSync, realpathSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { resolve, normalize, dirname } from "node:path";
import { installAdmin } from "./omp-tabs-admin.ts";
import { installBuddy } from "./omp-tabs-buddy.ts";
import { readNativePeers } from "./omp-tabs-buddy-observe.ts";
import { installSessionRelay } from "./omp-tabs-buddy-relay.ts";
import { createPartyFormatter, withTabMentions, writeJsonAtomic } from "./omp-tabs-mesh.ts";
import { installProjectMemory } from "./omp-tabs-memory.ts";
import { installProjectMcp } from "./omp-tabs-mcp.ts";
import { installFolds } from "./omp-tabs-folds.ts";
import { installLibrary } from "./omp-tabs-library.ts";
import { installWatch } from "./omp-tabs-views.ts";
import { appearance, applyAppearanceLook } from "./omp-tabs-look.ts";
import { installProgress } from "./omp-tabs-progress.ts";
import { canonicalModel, installSubsessions } from "./omp-tabs-subsessions.ts";
import { installIrc } from "./omp-tabs-irc.ts";
import { installThemeBridge } from "./omp-tabs-theme.ts";
import { thinkingLevelOf } from "./omp-tabs-thinking.ts";
import { installStatusEffort } from "./omp-tabs-statusline.ts";
import { buildHistory, treeFile } from "./omp-tabs-tree.ts";
import { installWorkflow } from "./omp-tabs-workflow.ts";
import { installUltra } from "./omp-tabs-ultra.ts";
import { installWaste } from "./omp-tabs-waste.ts";
import { installGirl } from "./omp-tabs-girl.ts";

// Restyle only OMP's sent user card, after its own Markdown, chips and
// wrapping have been painted. Keep the transcript and editor untouched.
export function compactUserBlock(block, cx, { stripEscapes, visibleWidth, sliceColumns }) {
  const { rows, historyMark } = block;
  const width = cx.width;
  if (width < 5 || rows.length < 3 || block.hits?.length || block.cursor) return block;

  // OMP 19.8 places images after a literal empty separator. Empty lines
  // inside the message itself have a full-width background fill.
  const images = rows.indexOf("");
  const bottom = (images < 0 ? rows.length : images) - 1;
  if (bottom < 2) return block;
  const head = stripEscapes(rows[0]);
  const foot = stripEscapes(rows[bottom]);
  if (visibleWidth(head) !== width || foot.length !== width || foot.trim()) return block;
  const body = rows.slice(1, bottom);
  let longest = 0;
  for (const row of body) {
    const text = stripEscapes(row).trimEnd();
    if (text && !text.startsWith(" ")) return block;
    longest = Math.max(longest, visibleWidth(text));
  }
  if (longest >= width) return block;

  // Leave the native one-cell left inset. Align a multiline fill to the
  // longest line, keeping one trailing cell when the terminal has room.
  const edge = Math.min(width - 1, longest + 1);
  const rail = cx.theme.fg("accent", "▎");
  const compact = body.map((row) => rail + sliceColumns(row, 0, edge));
  // Steering and reactions normally occupy the empty top row.
  const badge = head.trim().replace(/ +/g, " ");
  if (badge) {
    const tag = cx.theme.fg("accent", badge);
    if (edge + 2 + visibleWidth(badge) <= width) compact[0] += " " + tag;
    else compact.push("  " + tag);
  }
  // Without an image protocol the picture under the bubble is only its alt,
  // a lone "#1". The attachment is already the camera chip in the text, and
  // this window cannot draw the graphics protocol, so drop that placeholder.
  // A real image payload stays.
  const tail = rows.slice(bottom + 1);
  let placeholder = false;
  for (const row of tail) {
    const text = stripEscapes(row).trim();
    if (!text) continue;
    if (!/^#\d+$|^\[Image(?::[^\]]*)?\]$/.test(text)) {
      placeholder = false;
      break;
    }
    placeholder = true;
  }
  const kept = placeholder ? [] : tail;
  const result = { ...block, rows: compact.concat(kept) };
  if (historyMark) result.historyMark = { ...historyMark, row: Math.max(0, historyMark.row - 1) };
  return result;
}

// Plain hook and extension cards don't have a presenter id. Trim only the
// shell of OMP's standard frame. Preserve its Markdown, folding and links.
export function trimMessageFrame(block, cx, { stripEscapes, visibleWidth, sliceColumns }) {
  const { rows } = block;
  if (rows.length < 5 || block.hits?.length || block.cursor || block.historyMark) return block;
  const box = cx.theme.symbols.box;
  const width = cx.width;
  if (width < 5 || stripEscapes(rows[0]) !== box.topLeft + box.horizontal.repeat(width - 2) + box.topRight ||
      stripEscapes(rows.at(-1)) !== box.bottomLeft + box.horizontal.repeat(width - 2) + box.bottomRight) return block;
  const fill = cx.theme.bg("customMessageBg", "").split("\x1b[49m")[0];
  const body = [];
  for (const row of rows.slice(1, -1)) {
    const plain = stripEscapes(row);
    if (!plain.startsWith(box.vertical) || !plain.endsWith(box.vertical) || visibleWidth(plain) !== width)
      return block;
    const right = visibleWidth(plain.slice(0, -box.vertical.length).trimEnd());
    const content = right > 1 ? sliceColumns(row, 1, right) : "";
    body.push(fill ? content.replaceAll(fill, "") : content);
  }
  if (body[0] || body.at(-1)) return block;
  const rail = cx.theme.fg("muted", "│");
  return { ...block, rows: body.slice(1, -1).map((line) => rail + line) };
}

// Keyed by the painter module instance and shared across /reload module loads,
// so every reload agrees on which wrapper is ours and what native painter is beneath.
const COMPACT_PAINTERS_KEY = Symbol.for("omp-tabs.compactMessages.registries.v1");

// One polling timer per control channel across extension module reloads.
const HOST_TIMERS_KEY = Symbol.for("omp-tabs.host.timers.v1");
function activeHostTimers() {
  let timers = Reflect.get(globalThis, HOST_TIMERS_KEY);
  if (!(timers instanceof Map)) {
    timers = new Map();
    Reflect.set(globalThis, HOST_TIMERS_KEY, timers);
  }
  return timers;
}

function compactPainterStore(painters, helpers) {
  let registries = Reflect.get(globalThis, COMPACT_PAINTERS_KEY);
  if (!registries) {
    registries = new WeakMap();
    Reflect.set(globalThis, COMPACT_PAINTERS_KEY, registries);
  }
  let store = registries.get(painters);
  if (store) {
    if (helpers) store.helpers = helpers;
    return store;
  }
  const paintFns = new Set();
  const entries = [
    ["omp.user", compactUserBlock],
    ["omp.hook", trimMessageFrame],
    ["omp.custom", trimMessageFrame],
  ].map(([role, transform]) => {
    const entry = { role, original: null, paint: null };
    entry.paint = (message, cx) => {
      const native = entry.original(message, cx);
      try {
        return transform(native, cx, store.helpers);
      } catch {
        return native;
      }
    };
    paintFns.add(entry.paint);
    return entry;
  });
  store = { painters, helpers, entries, paintFns, owners: new Set() };
  registries.set(painters, store);
  return store;
}

function attachCompactStore(store) {
  const { painters } = store;
  for (const entry of store.entries) {
    const node = { kind: "card", props: () => ({ role: entry.role }) };
    const current = painters.painterFor(node);
    // Already our wrapper: leave it in place instead of wrapping it again.
    if (current === entry.paint) continue;
    if (typeof current !== "function" || store.paintFns.has(current)) continue;
    entry.original = current;
    painters.defineRolePainter("card", entry.role, entry.paint);
  }
}

function restoreCompactStore(store) {
  const { painters } = store;
  for (const entry of store.entries) {
    if (typeof entry.original !== "function") continue;
    const node = { kind: "card", props: () => ({ role: entry.role }) };
    try {
      if (painters.painterFor(node) === entry.paint) {
        painters.defineRolePainter("card", entry.role, entry.original);
      }
    } catch {
      // Painter registry may already be gone during teardown.
    }
  }
}

export function installCompactMessages(pi, options = {}) {
  const diagnose = (error) => {
    try {
      if (options.onError) options.onError(error);
      else console.error("[omp-tabs] compact message painters:", error);
    } catch {
      // Diagnostics must never break a lifecycle event.
    }
  };
  let modulesPromise;
  // pi-tui is provided by the host runtime and is absent from node_modules in tests.
  function loadModules() {
    if (!modulesPromise) {
      modulesPromise = (async () => {
        const painters = options.api ?? (await import("@oh-my-pi/pi-tui/term/paint"));
        const textTools = options.textTools ?? {
          stripEscapes: (await import("@oh-my-pi/pi-tui/text/ansi")).stripEscapes,
          sliceColumns: (await import("@oh-my-pi/pi-tui/text/width")).sliceColumns,
          visibleWidth: (await import("@oh-my-pi/pi-tui/text/width")).visibleWidth,
        };
        return { painters, helpers: textTools };
      })();
    }
    return modulesPromise;
  }

  const owner = Symbol("compact-messages-owner");
  let store = null;
  let released = false;
  async function sync(ctx, checkContext) {
    try {
      if (released) return;
      if (checkContext && ctx && (ctx.mode !== "tui" || ctx?.agent?.kind !== "main")) return;
      const { painters, helpers } = await loadModules();
      if (released) return;
      const nextStore = compactPainterStore(painters, helpers);
      store = nextStore;
      nextStore.owners.add(owner);
      attachCompactStore(nextStore);
    } catch (error) {
      diagnose(error);
    }
  }
  const release = () => {
    try {
      if (released) return;
      released = true;
      if (!store) return;
      store.owners.delete(owner);
      if (store.owners.size === 0) restoreCompactStore(store);
    } catch (error) {
      diagnose(error);
    }
  };

  pi.on("session_start", (_ev, ctx) => sync(ctx, true));
  pi.on("session_switch", (_ev, ctx) => sync(ctx, true));
  pi.on("before_agent_start", (_ev, ctx) => sync(ctx, true));
  pi.on("session_shutdown", (_ev, ctx) => {
    try {
      if (ctx && ctx.agent && ctx.agent.kind !== "main") return;
    } catch {
      // Ignore malformed context; still clean up our owner below.
    }
    release();
  });
  // Attach at extension load as well as session events: compact painters must
  // survive extension reloads even if no session event follows.
  void sync(undefined, false);
  return release;
}

// A chime describes a settled user turn. Title changes and terminal BEL are
// also emitted by other activity, and don't distinguish success from errors.
// Esc as legacy bytes or a kitty press or repeat, never a release.
const escKey = /^(?:\x1b(?:\[27(?:;1(?::[12])?)?u)?)+$/;

export function installChimes(pi, emit, now = () => performance.now()) {
  const minimum = () => appearance.chimeAfter * 1000;
  const pending = new Set<string>();
  let started,
    retrying = false,
    paused = false,
    stopped = false,
    waiting,
    unlisten;
  const main = (ctx) => ctx.mode === "tui" && ctx.agent.kind === "main";
  function reset() {
    started = undefined;
    retrying = paused = stopped = false;
    clearTimeout(waiting);
    pending.clear();
  }
  function request(id) {
    if (pending.has(id)) return;
    pending.add(id);
    if (pending.size > 1) return;
    // Only alert for a real pause. A prompt already answered when the
    // short-turn grace period ends must not ring after the fact.
    const elapsed = started === undefined ? 0 : now() - started;
    waiting = setTimeout(
      () => {
        if (pending.size) emit("ask");
      },
      Math.max(250, minimum() - elapsed)
    );
    waiting.unref?.();
  }
  function resolve(id) {
    pending.delete(id);
    if (!pending.size) clearTimeout(waiting);
  }
  function on(name, handler) {
    pi.on(name, (ev, ctx) => {
      if (main(ctx)) handler(ev, ctx);
    });
  }
  // A paused run reports no cancellation: Esc ends it with the reply it
  // paused on, so a run that ends after an Esc without going on stays quiet.
  on("session_start", (_ev, ctx) => {
    reset();
    unlisten ??= ctx.ui?.onTerminalInput?.((data) => {
      if (paused && escKey.test(data)) stopped = true;
      return undefined;
    });
  });
  for (const ev of ["session_switch", "session_clear"]) on(ev, reset);
  on("session_shutdown", () => {
    reset();
    unlisten?.();
    unlisten = undefined;
  });
  on("agent_start", () => {
    started ??= now();
    paused = stopped = false;
  });
  on("auto_retry_start", () => {
    retrying = true;
  });
  on("auto_retry_end", () => {
    retrying = false;
  });
  on("tool_execution_start", (ev) => {
    if (ev.toolName === "ask") request("ask-" + ev.toolCallId);
  });
  on("tool_execution_end", (ev) => {
    if (ev.toolName === "ask") resolve("ask-" + ev.toolCallId);
  });
  on("tool_approval_requested", (ev) => request("tool-" + ev.approvalId));
  on("tool_approval_resolved", (ev) => resolve("tool-" + ev.approvalId));
  on("plan_review_requested", (ev) => request("plan-" + ev.reviewId));
  on("plan_review_resolved", (ev) => resolve("plan-" + ev.reviewId));
  on("agent_end", (ev) => {
    // A loop that pauses while the run goes on (a reminder, a compaction
    // continuation, background work) has not settled. The run's end decides.
    if (ev.willContinue) paused = started !== undefined;
    if (ev.willContinue || retrying || started === undefined) return;
    const elapsed = now() - started;
    const last = ev.messages?.findLast((m) => m.role === "assistant");
    const cancelled = stopped;
    started = undefined;
    paused = stopped = false;
    if (
      elapsed < minimum() ||
      !last ||
      cancelled ||
      last.stopReason === "aborted" ||
      last.stopReason === "toolUse" ||
      pending.size
    )
      return;
    emit(last.stopReason === "error" ? "error" : "complete");
  });
  return reset;
}

// Lightweight semantic state beacon. Live mode is one of idle/working/waiting;
// done/error/message are one-shot events kept in a short recent log so a fast
// follow-up transition (for example message -> working) cannot overwrite an
// event before the launcher's next poll. No prompt, title or message content
// ever enters this file.
export function createStateBeacon(emit) {
  const recent = [];
  let mode = "idle",
    seq = 0,
    started = false,
    draft = false;
  const normalize = (next) => (next === "working" || next === "waiting" ? next : "idle");
  function emitDoc(state, advance) {
    if (advance) {
      seq++;
      recent.push({ seq, state });
      if (recent.length > 24) recent.shift();
    }
    const doc = { v: 1, seq, state, mode, draft, recent: recent.map((entry) => ({ ...entry })) };
    try {
      emit(JSON.stringify(doc));
    } catch {
      /* the launcher may have exited */
    }
  }
  return {
    sync(next) {
      next = normalize(next);
      if (!started) {
        started = true;
        mode = next;
        emitDoc(mode, true);
        return;
      }
      if (next === mode) return;
      mode = next;
      emitDoc(mode, true);
    },
    event(kind) {
      if (kind !== "message" && kind !== "done" && kind !== "error") return;
      if (kind === "done" || kind === "error") mode = "idle";
      started = true;
      emitDoc(kind, true);
    },
    reset() {
      started = true;
      mode = "idle";
      draft = false;
      emitDoc("idle", true);
    },
    // Draft is a property of the composer, not a turn event: publish it in
    // place without advancing the event sequence or the recent log.
    setDraft(next) {
      next = Boolean(next);
      if (next === draft) return;
      draft = next;
      if (!started) return;
      emitDoc(recent.length ? recent[recent.length - 1].state : mode, false);
    },
    mode: () => mode,
  };
}

export function installStateBeacon(pi, emit, options = {}) {
  const beacon = createStateBeacon(emit);
  const allowAlert = () => options.shouldMarkDone?.() !== false && options.suppressCompletion?.() !== true;
  const allowMessage = () => allowAlert() && options.shouldMarkMessage?.() !== false;
  const runtime = typeof options.runtime === "function" ? options.runtime : () => "idle";
  const waiting = new Set();
  let retrying = false,
    paused = false,
    stopped = false,
    unlisten;
  const on = (name, fn) =>
    pi.on?.(name, (ev, ctx) => {
      if (ctx?.mode === "tui" && ctx?.agent?.kind === "main") fn(ev ?? {}, ctx);
    });
  const sync = () => {
    if (waiting.size) beacon.sync("waiting");
    else beacon.sync(runtime());
    beacon.setDraft(typeof options.draft === "function" ? options.draft() : false);
  };
  const markWaiting = (key) => {
    waiting.add(key);
    sync();
  };
  const clearWaiting = (key) => {
    waiting.delete(key);
    sync();
  };
  on("session_start", (_ev, ctx) => {
    waiting.clear();
    retrying = paused = stopped = false;
    if (!unlisten) {
      unlisten = ctx?.ui?.onTerminalInput?.((data) => {
        if (paused && escKey.test(data)) stopped = true;
        return undefined;
      });
    }
    beacon.reset();
  });
  for (const name of ["session_switch", "session_clear"])
    on(name, () => {
      waiting.clear();
      retrying = paused = stopped = false;
      beacon.reset();
    });
  for (const name of ["session_branch", "session_tree", "session_compact"])
    on(name, () => {
      waiting.clear();
      retrying = paused = stopped = false;
      sync();
    });
  on("session_shutdown", () => {
    waiting.clear();
    retrying = paused = stopped = false;
    unlisten?.();
    unlisten = undefined;
    beacon.sync("idle");
  });
  on("agent_start", () => {
    waiting.clear();
    retrying = paused = stopped = false;
    beacon.sync("working");
  });
  on("turn_start", () => {
    if (!waiting.size) beacon.sync("working");
  });
  on("message_start", (ev) => {
    if (ev?.message?.role === "assistant" && !waiting.size) beacon.sync("working");
  });
  on("auto_retry_start", () => {
    retrying = true;
    if (!waiting.size) beacon.sync("working");
  });
  on("auto_retry_end", () => {
    retrying = false;
    sync();
  });
  on("tool_execution_start", (ev) => {
    if (ev?.toolName === "ask") {
      markWaiting("ask-" + (ev.toolCallId ?? ""));
      return;
    }
    if (!waiting.size) beacon.sync("working");
  });
  on("tool_execution_end", (ev) => {
    if (ev?.toolName === "ask") {
      clearWaiting("ask-" + (ev.toolCallId ?? ""));
      return;
    }
    sync();
  });
  on("tool_approval_requested", (ev) => markWaiting("tool-" + (ev?.approvalId ?? "")));
  on("tool_approval_resolved", (ev) => clearWaiting("tool-" + (ev?.approvalId ?? "")));
  on("plan_review_requested", (ev) => markWaiting("plan-" + (ev?.reviewId ?? "")));
  on("plan_review_resolved", (ev) => clearWaiting("plan-" + (ev?.reviewId ?? "")));
  on("agent_end", (ev) => {
    if (ev?.willContinue) {
      paused = true;
      if (!waiting.size) beacon.sync("working");
      return;
    }
    if (retrying) return;
    const last = ev?.messages?.findLast?.((message) => message?.role === "assistant");
    if (waiting.size) {
      // A run that dies while waiting for an ask/approval never sends its
      // matching resolved event. Clear that stale wait on fatal/aborted ends
      // or when the runtime no longer reports any pending approval.
      const fatal = last?.stopReason === "error" || last?.stopReason === "aborted";
      if (!fatal && runtime() === "waiting") return;
      waiting.clear();
    }
    const cancelled = stopped;
    paused = stopped = false;
    if (!last) {
      sync();
      options.onTurnSettled?.();
      return;
    }
    if (last.stopReason === "error") beacon.event("error");
    else if (cancelled || last.stopReason === "aborted" || last.stopReason === "toolUse") beacon.sync("idle");
    else if (allowAlert()) beacon.event("done");
    else beacon.sync("idle");
    // A managed subsession or async job may still keep the tab working;
    // done/working are separate log events, so neither observation is lost.
    sync();
    options.onTurnSettled?.();
  });
  return {
    sync,
    message: () => {
      if (!allowMessage()) return;
      beacon.event("message");
    },
    event: (kind) => beacon.event(kind),
    waiting: () => waiting.size > 0,
  };
}

// On macOS /var and /private/var can refer to the same project. Compare the
// physical directory without folding distinct names on case-sensitive volumes.
export function projectKey(p) {
  const path = normalize(resolve(p));
  try {
    const physical = realpathSync.native(path);
    return process.platform === "win32" ? physical.toLowerCase() : physical;
  } catch {
    return process.platform === "win32" ? path.toLowerCase() : path;
  }
}

// The launcher stores opaque IDs only. History comes from the same
// directory-scoped picker as OMP, and only when the panel asks for it.
function attachWorkspace(pi, channel) {
  let current,
    listing = false;
  const publish = (suffix, data) => {
    try {
      const file = channel + suffix;
      writeFileSync(file + ".tmp", data);
      renameSync(file + ".tmp", file);
    } catch {
      /* the window is already gone */
    }
  };
  function bind(_ev, ctx) {
    if (ctx.mode !== "tui" || ctx.agent.kind !== "main") return;
    current = ctx;
    publish(".id", ctx.sessionManager.getSessionId());
    const sessionDir = ctx.sessionManager.getSessionDir?.() || "";
    if (sessionDir) publish(".tree", treeFile(sessionDir));
  }
  for (const name of ["session_start", "session_switch", "session_branch", "session_clear", "agent_end"])
    pi.on(name, bind);
  pi.registerCommand("tabs", {
    description: process.env.OMP_TABS_LANG === "zh" ? "开关项目会话侧边栏" : "Toggle project sidebar",
    handler: async (args, ctx) => {
      if (ctx.mode === "tui" && ctx.agent.kind === "main") publish(".toggle", args?.trim() === "settings" ? "settings" : "toggle");
    },
  });
  const project = projectKey(process.cwd());
  const watch = installWatch(pi, channel, projectKey);
  const list = async () => {
    listing = true;
    try {
      const sm = current.sessionManager;
      const cwd = sm.getCwd();
      if (projectKey(cwd) !== project) throw Error("Directory changed");
      const listing = await pi.pi.SessionManager.listForPicker(
        cwd,
        sm.getSessionDir(),
        undefined,
        "directory"
      );
      const matches = new Map([[cwd, true]]);
      const sessionDir = sm.getSessionDir();
      const sessions = (await listing.complete).filter((s) => {
        if (!s.id || !s.path || !s.cwd) return false;
        if (!matches.has(s.cwd)) matches.set(s.cwd, projectKey(s.cwd) === project);
        return matches.get(s.cwd);
      });
      // Subsession children stay in the list; the tree fields tell the
      // launcher where to nest them instead of hiding them at the source.
      const rows = buildHistory(sessions, sessionDir);
      publish(".history", JSON.stringify(rows));
      if (sessionDir) publish(".tree", treeFile(sessionDir));
    } catch (error) {
      if (process.env.OMP_TABS_RECORD_TEST === "1")
        current.ui.notify("History lookup: " + String(error).slice(0, 180), "error");
      publish(".history", "null");
    } finally {
      listing = false;
    }
  };
  return () => {
    if (!current) return;
    watch(current);
    if (listing || !existsSync(channel + ".list")) return;
    try {
      unlinkSync(channel + ".list");
    } catch {
      return;
    }
    void list();
  };
}

// Keep the model's shell choices clear: official bash handles one-off
// commands and named services; our shell_* tools are for interactive terminals.
export function shellGuidance(admin = false) {
  const lines = [
    "# Terminals and services",
    "- One-off commands: use bash.",
    "- Long-lived non-interactive services (dev servers, watchers, databases): start them with bash's name, ready and notify options, then manage them with o2ctl services, proc:// and wait; prefer ready and notify over sleep and polling.",
    "- Interactive programs that need turn-by-turn input (REPLs, debuggers, ssh, installers, TUI programs): use shell_open, shell_send, shell_read, shell_query, shell_watch, shell_resize and shell_close. shell_send can type text, paste, or press named keys; shell_query mode=screen snapshots a TUI screen on demand.",
  ];
  if (admin) lines.push("- Administrator commands: use admin_run, or shell_open with admin set to true.");
  return lines.join("\n");
}

export function installShellGuidance(pi, admin = process.env.OMP_TABS_ADMIN === "ask" || process.env.OMP_TABS_ADMIN === "bypass") {
  const text = shellGuidance(admin);
  pi.on?.("before_agent_start", (ev, ctx) => {
    if (!Array.isArray(ev?.systemPrompt) || ctx?.agent?.kind !== "main") return;
    if (ev.systemPrompt.some((block) => typeof block === "string" && block.includes("# Terminals and services"))) return;
    return { systemPrompt: [...ev.systemPrompt, text] };
  });
  return text;
}

function branchFallbackInfo(ctx) {
  const branch = ctx?.sessionManager?.getBranch?.();
  if (!Array.isArray(branch)) return null;
  for (let i = branch.length - 1; i >= 0; i--) {
    const entry = branch[i];
    if (!entry || entry.type !== "model_change") continue;
    const fallback = entry.fallback && typeof entry.fallback === "object" ? entry.fallback : undefined;
    if (entry.resolvedModelIsFallback !== true && !fallback) return null;
    return {
      from: typeof fallback?.from === "string" ? fallback.from : "",
      to: typeof fallback?.to === "string" ? fallback.to : typeof entry.model === "string" ? entry.model : "",
      reason: typeof fallback?.reason === "string" ? fallback.reason : "",
    };
  }
  return null;
}

export function modelReportDoc(ctx, fallbackInfo) {
  const info = fallbackInfo === undefined ? branchFallbackInfo(ctx) : fallbackInfo;
  const model = canonicalModel(ctx?.model);
  const sessionId = String(ctx?.sessionManager?.getSessionId?.() ?? "");
  return {
    v: 1,
    sessionId,
    model: model || "",
    fallback: Boolean(info),
    thinkingLevel: thinkingLevelOf(ctx),
    ...(info?.from ? { from: String(info.from) } : {}),
    ...(info?.to ? { to: String(info.to) } : {}),
    ...(info?.reason ? { reason: String(info.reason) } : {}),
  };
}

// Publishes <channel>.model for callers that must confirm the exact active
// model and fallback state of a tab before sending it work. The report is
// overwritten atomically on session start and every model change; an unknown
// model still leaves a report with an empty model so the caller can fail
// closed instead of waiting forever or assuming the requested model loaded.
export function installModelReport(pi, channel, options = {}) {
  if (!channel || !pi?.on) return undefined;
  const accept = typeof options.accept === "function" ? options.accept : (ctx) => ctx?.mode === "tui" && ctx?.agent?.kind === "main";
  const publish = (ctx, fallbackInfo) => {
    if (!accept(ctx)) return;
    const doc = modelReportDoc(ctx, fallbackInfo === undefined ? branchFallbackInfo(ctx) : fallbackInfo);
    if (!doc.sessionId) return;
    try {
      writeJsonAtomic(channel + ".model", doc);
    } catch {
      /* the launcher or caller may be gone */
    }
  };
  const on = (name, fn) => pi.on?.(name, (ev, ctx) => fn(ev ?? {}, ctx));
  on("session_start", (_ev, ctx) => publish(ctx, branchFallbackInfo(ctx)));
  on("session_switch", (_ev, ctx) => publish(ctx, branchFallbackInfo(ctx)));
  on("model_changed", (_ev, ctx) => publish(ctx, branchFallbackInfo(ctx)));
  on("thinking_level_changed", (_ev, ctx) => publish(ctx, branchFallbackInfo(ctx)));
  on("retry_fallback_applied", (ev, ctx) => {
    const info = {
      from: typeof ev?.from === "string" ? ev.from : "",
      to: typeof ev?.to === "string" ? ev.to : (ctx?.model ? canonicalModel(ctx.model) : ""),
      reason: typeof ev?.reason === "string" ? ev.reason : "",
    };
    publish(ctx, info);
  });
  return { publish };
}

export function normalizeQueueDelivery(value) {
  const v = typeof value === "string" ? value.trim().toLowerCase() : "";
  return v === "all" || v === "one-at-a-time" ? v : "default";
}

// Apply one complete .look snapshot. Deleted/invalid appearance fields reset
// to defaults; queue delivery falls back to default; ompTheme stays one-shot.
export function applyLookPayload(next, live = {}) {
  applyAppearanceLook(next);
  live.statusEffort?.refresh?.();
  live.queueSync?.update?.(normalizeQueueDelivery(next?.queueDelivery), live.active);
  const theme = typeof next?.ompTheme === "string" ? next.ompTheme.trim() : "";
  if (theme) void live.themeBridge?.applyTheme?.(theme, live.active);
  live.toggle?.restyle?.();
}

export function createQueueDeliverySync(pi, initialMode = "default") {
  let mode = normalizeQueueDelivery(initialMode);
  const defaults = new WeakMap();
  const resolveTarget = (ctx) => {
    try {
      const agentId = ctx?.agent?.id;
      if (!agentId) return {};
      const ref = pi?.pi?.AgentRegistry?.global?.()?.get?.(agentId);
      if (!ref || typeof ref !== "object") return {};
      return { session: ref.session, agent: ref.session?.agent ?? ref.agent };
    } catch {
      return {};
    }
  };
  const applyTo = (ctx) => {
    const { session, agent } = resolveTarget(ctx);
    const key = agent ?? session;
    if (!key || typeof key !== "object") return false;
    const setSteering = (m) => {
      if (typeof agent?.setSteeringMode === "function") agent.setSteeringMode(m);
      else if (typeof session?.setSteeringMode === "function") session.setSteeringMode(m);
    };
    const setFollowUp = (m) => {
      if (typeof agent?.setFollowUpMode === "function") agent.setFollowUpMode(m);
      else if (typeof session?.setFollowUpMode === "function") session.setFollowUpMode(m);
    };
    if (mode === "default") {
      const saved = defaults.get(key);
      if (!saved) return false;
      if (saved.steering === "all" || saved.steering === "one-at-a-time") setSteering(saved.steering);
      if (saved.followUp === "all" || saved.followUp === "one-at-a-time") setFollowUp(saved.followUp);
      return true;
    }
    if (!defaults.has(key)) {
      defaults.set(key, {
        steering: agent?.getSteeringMode?.() ?? session?.steeringMode ?? "",
        followUp: agent?.getFollowUpMode?.() ?? session?.followUpMode ?? "",
      });
    }
    setSteering(mode);
    setFollowUp(mode);
    return true;
  };
  return {
    getMode: () => mode,
    apply: (ctx) => applyTo(ctx),
    update: (next, ctx) => {
      mode = normalizeQueueDelivery(next);
      return applyTo(ctx);
    },
  };
}

export default function tabHost(pi) {
  const channel = process.env.OMP_TABS_CHANNEL;
  if (!channel || process.env.OMP_TABS_ACTIVE !== "1") return;
  let initialQueueDelivery = "default";
  try {
    const parsed = JSON.parse(process.env.OMP_TABS_APPEARANCE || "{}");
    if (parsed && typeof parsed === "object") initialQueueDelivery = parsed.queueDelivery;
  } catch {
    /* ignore malformed startup appearance payload */
  }
  const queueSync = createQueueDeliverySync(pi, initialQueueDelivery);
  const progress = installProgress(pi, channel);
  if (process.platform === "win32" || process.platform === "linux")
    installAdmin(pi, { exe: process.env.OMP_TABS_EXE, mode: process.env.OMP_TABS_ADMIN ?? "off" });
  if (process.env.OMP_TABS_MESSAGES !== "classic") installCompactMessages(pi);
  let subsessions, active, timer, confirmUntil = 0;
  let peerCache = [], peerRefreshAt = 0, peerRefreshing = false;
  const updatePeers = (list) => {
    if (Array.isArray(list) && list.length) peerCache = list;
  };
  const refreshPeers = (ctx) => {
    const now = Date.now();
    if (!ctx || peerRefreshing || now - peerRefreshAt < 5000) return;
    peerRefreshing = true;
    peerRefreshAt = now;
    void readNativePeers(pi, ctx, undefined, { allProjects: true })
      .then((list) => updatePeers(list))
      .catch(() => {})
      .finally(() => { peerRefreshing = false; });
  };
  const formatParty = createPartyFormatter({
    controlDir: dirname(channel),
    resolveSub: (id) => subsessions?.resolveSub?.(id),
    resolveName: (id) => subsessions?.resolveName?.(id),
    getPeers: () => peerCache,
    en: process.env.OMP_TABS_LANG !== "zh",
  });
  const publishIndex = (index) => {
    const path = channel + ".cards";
    writeFileSync(path + ".tmp", JSON.stringify(index), { mode: 0o600 });
    renameSync(path + ".tmp", path);
  };
  const toggle = process.env.OMP_TABS_FOLDS === "1"
    ? installFolds(pi, undefined, undefined, undefined, undefined, { formatParty, publishIndex })
    : undefined;
  const themeBridge = installThemeBridge(pi, channel, { onApplied: () => toggle?.restyle() });
  const workspace = process.env.OMP_TABS_WORKSPACE === "1" ? attachWorkspace(pi, channel) : undefined;
  const library = installLibrary(pi, channel);
  const buddyGate = { suppressCompletion: false };
  const buddyHandle = installBuddy(pi, channel, process.env, { proactiveGate: buddyGate, onPeers: updatePeers });
  if (process.env.OMP_TABS_BUDDY !== "1") {
    installSessionRelay(pi, { role: "main", channel, env: process.env, onPeers: updatePeers });
  }
  installProjectMemory(pi, process.env);
  if (process.env.OMP_TABS_BUDDY !== "1") installShellGuidance(pi);
  const state = installStateBeacon(
    pi,
    (doc) => {
      try {
        writeFileSync(channel + ".state.tmp", doc);
        renameSync(channel + ".state.tmp", channel + ".state");
      } catch {
        /* the launcher may have exited */
      }
    },
    {
      shouldMarkDone: () => !buddyGate.suppressCompletion,
      shouldMarkMessage: () => !buddyGate.suppressCompletion,
      onTurnSettled: () => { buddyGate.suppressCompletion = false; },
      draft: () => Boolean(active?.ui?.getEditorText?.()?.length),
      runtime: () => {
        if (!active) return "idle";
        if (
          active.getPendingToolApprovals?.()?.length ||
          active.getPendingPlanReview?.() ||
          subsessions?.waiting?.()
        )
          return "waiting";
        const working =
          !active.isIdle?.() ||
          Boolean(active.hasPendingMessages?.()) ||
          Boolean(active.getAsyncJobSnapshot?.()?.running?.length) ||
          Boolean(subsessions?.busy?.());
        return working ? "working" : "idle";
      },
    },
  );
  installModelReport(pi, channel);
  const irc = installIrc(pi, {
    resolveName: (id) => subsessions?.resolveName?.(id),
    formatParty,
    onUnknownParty: () => refreshPeers(active),
    onMessage: () => state.message(),
  });
  // Buddy keeps its own lightweight tool set; subsession delegation and
  // workflow execution stay out of its context. Project MCP settings and sync
  // apply to every tab (including Buddy) so disabled servers hide immediately
  // and .mcp-state reports what the tab actually loaded.
  const buddy = process.env.OMP_TABS_BUDDY === "1";
  subsessions = buddy ? undefined : installSubsessions(pi, channel, {
    irc,
    onMessage: () => state.message(),
  });
  const projectMcp = installProjectMcp(pi, channel, buddy ? {
    isToolAllowed: (tool, disabled) => buddyHandle?.isMcpToolAllowed?.(tool, disabled) ?? false,
    onSync: (disabled) => buddyHandle?.syncMcp?.(disabled),
  } : undefined);
  if (!buddy) {
    installWorkflow(pi, { env: process.env });
    installUltra(pi, { env: process.env });
    installWaste(pi, { env: process.env });
  }
  const statusEffort = installStatusEffort(pi);
  const girlPet = installGirl(pi, { channel, env: process.env });
  let prevGirlBusy = false;
  const foldPath = channel + ".fold";
  // Publish just a fixed cue name, never prompt, title or message data.
  const resetChimes =
    process.env.OMP_TABS_CHIMES === "1"
      ? installChimes(pi, (cue) => {
          try {
            writeFileSync(channel + ".cue.tmp", cue);
            renameSync(channel + ".cue.tmp", channel + ".cue");
          } catch {
            /* The launcher may have exited. Never interrupt a session. */
          }
        })
      : undefined;
  function bind(_event, ctx) {
    if (ctx.mode !== "tui" || ctx.agent.kind !== "main") return;
    active = ctx;
    confirmUntil = 0;
    queueSync.apply(ctx);
    refreshPeers(ctx);
    if (timer) return;
    ctx.ui?.addAutocompleteProvider?.((provider) => withTabMentions(provider, dirname(channel)));
    const timers = activeHostTimers();
    clearInterval(timers.get(channel));
    const safe = (fn) => {
      try {
        return fn();
      } catch {
        // One subsystem failure must not starve the rest of this tick.
        return undefined;
      }
    };
    const handle = setInterval(() => {
      safe(() => progress());
      safe(() => workspace?.());
      safe(() => library());
      safe(() => subsessions?.poll());
      safe(() => buddyHandle?.poll?.());
      safe(() => projectMcp.poll());
      safe(() => state.sync());
      safe(() => {
        if (!girlPet || typeof girlPet === "boolean" || !girlPet.isEnabled()) return;
        const waiting = Boolean(
          active.getPendingToolApprovals?.()?.length ||
          active.getPendingPlanReview?.() ||
          subsessions?.waiting?.()
        );
        const working = Boolean(
          !active.isIdle?.() ||
          active.hasPendingMessages?.() ||
          active.getAsyncJobSnapshot?.()?.running?.length ||
          subsessions?.busy?.()
        );
        const typing = Boolean(active?.ui?.getEditorText?.()?.length);
        let petState: "idle" | "typing" | "working" | "waiting" | "done" = "idle";
        if (waiting) petState = "waiting";
        else if (working) petState = "working";
        else if (prevGirlBusy) petState = "done";
        else if (typing) petState = "typing";
        prevGirlBusy = working;
        girlPet.poll(active, petState);
      });
      safe(() => {
        const look = channel + ".look";
        if (!existsSync(look)) return;
        try {
          renameSync(look, look + ".read");
          const data = readFileSync(look + ".read", "utf8");
          unlinkSync(look + ".read");
          applyLookPayload(JSON.parse(data), { statusEffort, queueSync, active, themeBridge, toggle });
        } catch {
          // The window can disappear while we read.
        }
      });
      safe(() => toggle?.resize());
      safe(() => toggle?.syncExpanded?.());
      safe(() => toggle?.publishIndex?.());
      safe(() => {
        if (!toggle || !existsSync(foldPath)) return;
        try {
          const packet = foldPath + ".read";
          renameSync(foldPath, packet);
          const requested = readFileSync(packet, "utf8");
          unlinkSync(packet);
          for (const op of requested.split("\n")) if (op.length <= 80) toggle(op);
        } catch {
          /* The tab may have closed. */
        }
      });
      safe(() => {
        if (!existsSync(channel)) return;
        try {
          const [op, stamp] = readFileSync(channel, "utf8").split(" ");
          if (op !== "close" && op !== "confirm") return;
          if (!Number.isFinite(Number(stamp)) || Math.abs(Date.now() - Number(stamp)) > 4000) return;
          const running =
            !active.isIdle() ||
            active.hasPendingMessages() ||
            active.getAsyncJobSnapshot()?.running?.length ||
            subsessions?.busy?.() ||
            active.getPendingToolApprovals()?.length ||
            active.getPendingPlanReview();
          const draft = active.ui.getEditorText().length > 0;
          if ((running || draft) && !(op === "confirm" && Date.now() < confirmUntil)) {
            confirmUntil = Date.now() + 5000;
            writeFileSync(channel, running ? "working" : "draft");
            return;
          }
          writeFileSync(channel, "closing");
          resetChimes?.();
          // A run paused on background work is idle but still open, and OMP
          // defers shutdown until it ends. Interrupting it ends the run too.
          if (running) active.abort();
          active.shutdown();
          // Keep polling until session_shutdown. A deferred exit still needs
          // progress, history and folds, and a later close request.
        } catch {
          // A missing channel can mean the terminal was closed during the read.
          // No partial or malformed message is ever sufficient to exit.
        }
      });
    }, 120);
    timer = handle;
    timers.set(channel, handle);
    timer.unref?.();
  }
  pi.on("session_start", bind);
  pi.on("session_switch", bind);
  pi.on("session_shutdown", () => {
    if (girlPet && typeof girlPet !== "boolean") girlPet.dispose();
    const handle = timer;
    timer = undefined;
    clearInterval(handle);
    const timers = activeHostTimers();
    if (timers.get(channel) === handle) timers.delete(channel);
  });
}
