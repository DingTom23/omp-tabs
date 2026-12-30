// Project Buddy compaction hook: preserves human thought continuity, confirmed
// decisions vs rejected directions, open WorkThreads, cross-session links, and
// unpersisted ideas across /compact, auto-compaction and speculative compaction.
import { MEMORY_FILES, readMemoryEntries } from "./omp-tabs-buddy-memory.ts";

export const BUDDY_COMPACTION_PROMPT = [
  "You are compacting the conversation history of Project Buddy, a long-lived companion that serves the human user's continuity of thought (NOT a coding worker).",
  "Do NOT optimize for file diffs or raw build logs. Instead, preserve a crisp, accurate handoff structured with these sections:",
  "1. **Resume hook (接着想)**: Exactly what the user was last thinking about, deciding, or about to do before compaction, so the next reply can pick up seamlessly.",
  "2. **Confirmed decisions vs rejected directions**: Every decision the user explicitly confirmed (with dates and brief reasons) and every direction they explicitly rejected or postponed. Keep agent/advisor suggestions strictly separate — NEVER promote an agent suggestion into a user decision.",
  "3. **Active WorkThreads & open questions**: Ongoing topics, unresolved questions, user preferences, phrasing nuances, and any commitments.",
  "4. **Cross-session context**: Which tabs, subsessions, or historical sessions relate to or conflict with each other. Record stable session identities (full sessionId or the short id shown in project_overview, plus name/title); never preserve an ephemeral tab display number #N as an identity because it renumbers when tabs close.",
  "5. **Unpersisted thoughts**: Important ideas, conclusions, or follow-ups discussed in chat that do NOT yet appear in the persisted ledger index provided in context.",
  "6. **Verified vs unverified claims**: Keep clear which facts were checked against the repo/sessions versus merely recalled or suggested.",
  "",
  "If a `<previous-summary>` block is present, MERGE and UPDATE it cleanly — do NOT drop earlier user decisions, rejected directions, or unresolved threads unless the user explicitly superseded or resolved them. Keep quotes concise and preserve exact session locators (`sessionId#turn`), entry IDs, dates, and file paths when present.",
].join("\n");

const clip = (s, max = 90) => {
  const clean = String(s ?? "").replace(/\s+/g, " ").trim();
  return clean.length > max ? clean.slice(0, max - 1) + "…" : clean;
};

export function collectLedgerCounts(sessionDir, options = {}) {
  const counts = {};
  for (const file of MEMORY_FILES) {
    try {
      counts[file] = readMemoryEntries(sessionDir, file, options).length;
    } catch {
      counts[file] = 0;
    }
  }
  return counts;
}

export function buildBuddyCompactionContext(sessionDir, options = {}) {
  const lines = [
    "Persisted Buddy memory ledger index (already saved on disk — do not treat chat-only ideas as persisted):",
  ];
  if (!sessionDir) {
    lines.push("- (no session directory)");
    return lines.join("\n");
  }
  for (const file of MEMORY_FILES) {
    let entries = [];
    try {
      entries = readMemoryEntries(sessionDir, file, options);
    } catch {
      entries = [];
    }
    lines.push(`- ${file}.md (${entries.length}):`);
    for (const e of entries.slice(-25)) {
      const meta = [e.confirmation, e.status].filter(Boolean).join(" · ");
      lines.push(`  * [${e.id || "?"}] ${clip(e.title || "Untitled", 80)}${meta ? ` (${meta})` : ""}`);
    }
    if (entries.length > 25) lines.push(`  * … +${entries.length - 25} older entries`);
  }
  return lines.join("\n");
}

export function installBuddyCompaction(pi, options = {}) {
  const env = options.env ?? process.env;
  if (env.OMP_TABS_BUDDY !== "1") return false;

  const sessionDirOf = (ctx) => {
    const dir = ctx?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
    return dir ? String(dir) : "";
  };

  pi.on?.("session.compacting", (_ev, ctx) => {
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    try {
      options.onBeforeCompact?.();
    } catch {}
    const c = ctx ?? options.getContext?.();
    const sessionDir = sessionDirOf(c);
    const ledgerCounts = sessionDir ? collectLedgerCounts(sessionDir, { env, memoryDir: options.memoryDir }) : {};
    return {
      prompt: BUDDY_COMPACTION_PROMPT,
      context: [buildBuddyCompactionContext(sessionDir, { env, memoryDir: options.memoryDir })],
      preserveData: { buddy: true, ledgerCounts },
    };
  });

  return true;
}
