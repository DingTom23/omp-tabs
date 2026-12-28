// Loaded only by omp-tabs. Signalling never types into the user's composer.
import { existsSync, readFileSync, realpathSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { resolve, normalize } from "node:path";
import { installAdmin } from "./omp-tabs-admin.ts";
import { installFolds } from "./omp-tabs-folds.ts";
import { installLibrary } from "./omp-tabs-library.ts";
import { installWatch } from "./omp-tabs-views.ts";
import { appearance } from "./omp-tabs-look.ts";
import { installProgress } from "./omp-tabs-progress.ts";
import { installSubsessions } from "./omp-tabs-subsessions.ts";
import { installIrc } from "./omp-tabs-irc.ts";
import { buildHistory, treeFile } from "./omp-tabs-tree.ts";
import { installVoice } from "./omp-tabs-voice.ts";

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
  const result = { ...block, rows: compact.concat(rows.slice(bottom + 1)) };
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

function installCompactMessages(pi) {
  let restore;
  async function attach(_ev, ctx) {
    if (restore || ctx.mode !== "tui" || ctx.agent.kind !== "main") return;
    try {
      const { painterFor, defineRolePainter, rolePainterRegistrations } = await import(
        "@oh-my-pi/pi-tui/term/paint"
      );
      const { stripEscapes } = await import("@oh-my-pi/pi-tui/text/ansi");
      const { sliceColumns, visibleWidth } = await import("@oh-my-pi/pi-tui/text/width");
      if (restore) return;
      const helpers = { stripEscapes, visibleWidth, sliceColumns };
      const undo = [];
      restore = () => undo.forEach((fn) => fn());
      for (const role of ["omp.user", "omp.hook", "omp.custom"]) {
        if (rolePainterRegistrations().get("card|" + role) !== 1) continue;
        const node = { kind: "card", props: () => ({ role }) };
        const original = painterFor(node);
        if (!original) continue;
        const transform = role === "omp.user" ? compactUserBlock : trimMessageFrame;
        const paint = (message, cx) => {
          const native = original(message, cx);
          try {
            return transform(native, cx, helpers);
          } catch {
            return native;
          }
        };
        defineRolePainter("card", role, paint);
        undo.push(() => {
          if (painterFor(node) === paint) defineRolePainter("card", role, original);
        });
      }
    } catch {
      // Other OMP versions may not expose the terminal painter registry.
    }
  }
  pi.on("session_start", attach);
  pi.on("session_switch", attach);
  pi.on("session_shutdown", (_ev, ctx) => {
    if (ctx.agent.kind !== "main") return;
    restore?.();
    restore = undefined;
  });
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

export default function tabHost(pi) {
  const channel = process.env.OMP_TABS_CHANNEL;
  if (!channel || process.env.OMP_TABS_ACTIVE !== "1") return;
  const progress = installProgress(pi, channel);
  if (process.platform === "win32" || process.platform === "linux")
    installAdmin(pi, { exe: process.env.OMP_TABS_EXE, mode: process.env.OMP_TABS_ADMIN ?? "off" });
  if (process.env.OMP_TABS_MESSAGES !== "classic") installCompactMessages(pi);
  const toggle = process.env.OMP_TABS_FOLDS === "1" ? installFolds(pi) : undefined;
  const workspace = process.env.OMP_TABS_WORKSPACE === "1" ? attachWorkspace(pi, channel) : undefined;
  const library = installLibrary(pi, channel);
  let subsessions;
  const irc = installIrc(pi, { resolveName: (id) => subsessions?.resolveName?.(id) });
  subsessions = installSubsessions(pi, channel, { irc });
  const voice = installVoice(pi, channel);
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
  let timer,
    active,
    confirmUntil = 0;
  function bind(_event, ctx) {
    if (ctx.mode !== "tui" || ctx.agent.kind !== "main") return;
    active = ctx;
    confirmUntil = 0;
    if (timer) return;
    timer = setInterval(() => {
      progress();
      workspace?.();
      library();
      subsessions.poll();
      voice.poll();
      const look = channel + ".look";
      if (existsSync(look)) {
        try {
          renameSync(look, look + ".read");
          const data = readFileSync(look + ".read", "utf8");
          unlinkSync(look + ".read");
          const next = JSON.parse(data);
          for (const k of Object.keys(appearance)) if (typeof next[k] === typeof appearance[k]) appearance[k] = next[k];
          toggle?.restyle();
        } catch {
          // The window can disappear while we read.
        }
      }
      toggle?.resize();
      toggle?.syncExpanded?.();
      if (toggle && existsSync(foldPath)) {
        try {
          const packet = foldPath + ".read";
          renameSync(foldPath, packet);
          const requested = readFileSync(packet, "utf8");
          unlinkSync(packet);
          for (const op of requested.split("\n")) if (op.length <= 28) toggle(op);
        } catch {
          /* The tab may have closed. */
        }
      }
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
    }, 120);
    timer.unref?.();
  }
  pi.on("session_start", bind);
  pi.on("session_switch", bind);
  pi.on("session_shutdown", () => {
    clearInterval(timer);
    timer = undefined;
  });
}
