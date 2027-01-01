// Reads the configured thinking effort for a main OMP session. Prefer the
// configured level (so "auto" stays visible) and fall back to OMP's effective
// state for older hosts.
export function thinkingLevelOf(ctx) {
  try {
    for (const value of [
      ctx?.thinkingLevel,
      ctx?.effectiveThinkingLevel,
      ctx?.agent?.state?.thinkingLevel,
      typeof ctx?.sessionManager?.getState === "function" ? ctx.sessionManager.getState()?.thinkingLevel : undefined,
    ]) {
      if (typeof value === "string" && value.trim()) return value.trim();
    }
    const branch = ctx?.sessionManager?.getBranch?.();
    if (!Array.isArray(branch)) return "";
    let sawThinkingChange = false;
    for (let i = branch.length - 1; i >= 0; i--) {
      const entry = branch[i];
      if (!entry || entry.type !== "thinking_level_change") continue;
      sawThinkingChange = true;
      if (typeof entry.thinkingLevel === "string" && entry.thinkingLevel.trim()) return entry.thinkingLevel.trim();
    }
    // OMP 19.9 records no thinking_level_change for --thinking auto (the
    // configured mode is automatic), while unsupported levels leave an entry
    // with a null thinkingLevel. Distinguish those so auto can be confirmed
    // and unconfirmed explicit levels still fail closed.
    if (!sawThinkingChange && ctx?.model?.provider && ctx?.model?.id) return "auto";
  } catch {
    /* fall through to unconfirmed */
  }
  return "";
}
