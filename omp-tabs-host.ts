// Loaded only by omp-tabs. Signalling never types into the user's composer.
import { existsSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { installFolds } from "./omp-tabs-folds.ts";

// A chime describes a settled user turn. Title changes and terminal BEL are
// also emitted by other activity, and don't distinguish success from errors.
export function installChimes(pi, emit, now = () => performance.now()) {
  const minimum = 5000;
  const pending = new Set<string>();
  let started,
    retrying = false,
    waiting;
  const main = (ctx) => ctx.mode === "tui" && ctx.agent.kind === "main";
  function reset() {
    started = undefined;
    retrying = false;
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
      Math.max(250, minimum - elapsed)
    );
    waiting.unref?.();
  }
  function resolve(id) {
    pending.delete(id);
    if (!pending.size) clearTimeout(waiting);
  }
  function on(name, handler) {
    pi.on(name, (ev, ctx) => {
      if (main(ctx)) handler(ev);
    });
  }
  for (const ev of ["session_start", "session_switch", "session_clear", "session_shutdown"]) on(ev, reset);
  on("agent_start", () => {
    started ??= now();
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
    if (retrying || started === undefined) return;
    const elapsed = now() - started;
    const last = ev.messages?.findLast((m) => m.role === "assistant");
    started = undefined;
    if (
      elapsed < minimum ||
      !last ||
      last.stopReason === "aborted" ||
      last.stopReason === "toolUse" ||
      pending.size
    )
      return;
    emit(last.stopReason === "error" ? "error" : "complete");
  });
  return reset;
}

export default function tabHost(pi) {
  const channel = process.env.OMP_TABS_CHANNEL;
  if (!channel || process.env.OMP_TABS_ACTIVE !== "1") return;
  const toggle = process.env.OMP_TABS_FOLDS === "1" ? installFolds(pi) : undefined;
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
      if (toggle && existsSync(foldPath)) {
        try {
          const requested = readFileSync(foldPath, "utf8");
          if (/^[1-9]\d{0,8}$/.test(requested)) {
            unlinkSync(foldPath);
            toggle(Number(requested));
          }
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
        clearInterval(timer);
        if (!active.isIdle()) active.abort();
        active.shutdown();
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
