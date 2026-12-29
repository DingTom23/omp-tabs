// Standalone lightweight project memory for ordinary coding agents.
// Reads <sessionDir>/memory/MEMORY.md once per session (Claude Code style:
// first 200 lines or 25 KB UTF-8 after stripping frontmatter / HTML comments)
// and freezes the injected block for the lifetime of the session so mid-session
// edits never bust Prompt Cache. Physically isolated from Buddy's memory dir.
import { closeSync, existsSync, fstatSync, openSync, readSync } from "node:fs";
import { isAbsolute, join, normalize, resolve } from "node:path";

export const PROJECT_MEMORY_DIR = "memory";
export const PROJECT_MEMORY_FILE = "MEMORY.md";
export const PROJECT_MEMORY_MARKER = "<!-- omp-tabs-project-memory -->";
export const PROJECT_MEMORY_MAX_LINES = 200;
export const PROJECT_MEMORY_MAX_BYTES = 25 * 1024;

export function projectMemoryDir(sessionDir) {
  return sessionDir ? join(String(sessionDir), PROJECT_MEMORY_DIR) : "";
}

export function projectMemoryFile(sessionDir) {
  return sessionDir ? join(String(sessionDir), PROJECT_MEMORY_DIR, PROJECT_MEMORY_FILE) : "";
}

function stripMetadata(raw) {
  return String(raw ?? "")
    .replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n?/, "")
    .replace(/<!--[\s\S]*?-->\r?\n?/g, "");
}

function utf8Bytes(str) {
  return Buffer.byteLength(str, "utf8");
}

function sliceUtf8(str, maxBytes) {
  if (utf8Bytes(str) <= maxBytes) return str;
  let out = "";
  let used = 0;
  for (const ch of str) {
    const b = utf8Bytes(ch);
    if (used + b > maxBytes) break;
    out += ch;
    used += b;
  }
  return out;
}

function measureAndTruncate(text, maxLines, maxBytes, knownSize) {
  const normalized = String(text ?? "").replace(/\r\n?/g, "\n").replace(/\n$/, "");
  if (!normalized.trim()) {
    return { content: "", truncated: false, lines: 0, bytes: 0, totalLines: 0, totalBytes: 0 };
  }
  const allLines = normalized.split("\n");
  const totalLines = knownSize?.incomplete ? null : allLines.length;
  const totalBytes = knownSize?.bytes ?? utf8Bytes(normalized);

  let capped = allLines.length > maxLines ? allLines.slice(0, maxLines).join("\n") : normalized;
  let truncated = Boolean(knownSize?.incomplete) || allLines.length > maxLines;
  if (utf8Bytes(capped) > maxBytes) {
    capped = sliceUtf8(capped, maxBytes);
    truncated = true;
  }
  const content = capped.trimEnd();
  return {
    content,
    truncated,
    lines: content ? content.split("\n").length : 0,
    bytes: utf8Bytes(content),
    totalLines,
    totalBytes,
  };
}

// MEMORY.md can grow by accident; reading only a bounded prefix keeps a huge
// file from blocking the extension process on every session start or edit.
const READ_OVERHEAD_BYTES = 4096;
function readMemoryPrefix(path, maxBytes) {
  let fd;
  try {
    fd = openSync(path, "r");
    const stat = fstatSync(fd);
    const limit = Math.min(stat.size, maxBytes * 2 + READ_OVERHEAD_BYTES);
    const buffer = Buffer.allocUnsafe(limit);
    let filled = 0;
    while (filled < limit) {
      const read = readSync(fd, buffer, filled, limit - filled, filled);
      if (read <= 0) break;
      filled += read;
    }
    const raw = new TextDecoder("utf-8").decode(buffer.subarray(0, filled), { stream: true });
    return { raw, bytes: stat.size, incomplete: stat.size > filled };
  } catch {
    return null;
  } finally {
    if (fd !== undefined) {
      try {
        closeSync(fd);
      } catch {
        /* ignore */
      }
    }
  }
}

export function readProjectAgentMemory(sessionDir, options = {}) {
  const dir = projectMemoryDir(sessionDir);
  const path = projectMemoryFile(sessionDir);
  const maxLines = Math.max(1, Number(options.maxLines) || PROJECT_MEMORY_MAX_LINES);
  const maxBytes = Math.max(128, Number(options.maxBytes) || PROJECT_MEMORY_MAX_BYTES);
  const empty = { exists: false, path, dir, content: "", truncated: false, lines: 0, bytes: 0, totalLines: 0, totalBytes: 0 };
  if (!path || !existsSync(path)) return empty;
  const prefix = readMemoryPrefix(path, maxBytes);
  if (!prefix) return empty;
  const stripped = stripMetadata(prefix.raw);
  const result = measureAndTruncate(stripped, maxLines, maxBytes, { bytes: prefix.bytes, incomplete: prefix.incomplete });
  return { exists: true, path, dir, ...result };
}

export function buildProjectMemoryBlock(sessionDir, options = {}) {
  const info = readProjectAgentMemory(sessionDir, options);
  const dir = info.dir || projectMemoryDir(sessionDir);
  const file = info.path || projectMemoryFile(sessionDir);
  const lines = [
    PROJECT_MEMORY_MARKER,
    "# Project Memory",
    `Path: \`${file}\` (topic files in \`${dir}/\`).`,
    `Only the first ${PROJECT_MEMORY_MAX_LINES} lines or ${Math.round(PROJECT_MEMORY_MAX_BYTES / 1024)} KB of MEMORY.md auto-load at session start (frozen per session to preserve prompt cache).`,
    "Keep MEMORY.md as a concise index linking to topic `.md` files in this directory. When saving durable project facts (build/test commands, architecture pitfalls, verified conventions), read the latest file and prefer `edit` over blind overwrite. Never store secrets or ephemeral task logs.",
    "",
  ];
  if (info.content) {
    lines.push(info.content);
    if (info.truncated) {
      const count = info.totalLines == null ? `${info.lines}` : `${info.lines}/${info.totalLines}`;
      lines.push("", `_(Truncated: loaded ${count} lines, ${info.bytes}/${info.totalBytes} bytes. Read the file or split details into topic files.)_`);
    }
  } else {
    lines.push("(empty — not created yet)");
  }
  return lines.join("\n");
}

function samePath(a, b) {
  if (!a || !b) return false;
  const na = normalize(resolve(a));
  const nb = normalize(resolve(b));
  return process.platform === "win32" ? na.toLowerCase() === nb.toLowerCase() : na === nb;
}

function targetPathFromEvent(ev, ctx) {
  const input = ev?.input ?? ev?.args ?? {};
  const raw = input.path ?? input.file_path ?? input.filePath ?? "";
  if (typeof raw !== "string" || !raw.trim()) return "";
  if (isAbsolute(raw)) return raw;
  const cwd = ctx?.sessionManager?.getCwd?.() || ctx?.cwd || process.cwd();
  return resolve(cwd, raw);
}

export function installProjectMemory(pi, env = process.env, options = {}) {
  // Buddy owns its own five-ledger memory system and reads MEMORY.md read-only.
  if (env.OMP_TABS_BUDDY === "1") return false;

  let frozenSessionKey = null;
  let frozenBlock = null;

  const sessionDirOf = (ctx) => {
    const dir = ctx?.sessionManager?.getSessionDir?.() || options.sessionDir || "";
    return dir ? String(dir) : "";
  };
  const sessionKeyOf = (ctx) => {
    const id = ctx?.sessionManager?.getSessionId?.() || "";
    const dir = sessionDirOf(ctx);
    return dir ? `${dir}::${id}` : "";
  };
  const reset = () => {
    frozenSessionKey = null;
    frozenBlock = null;
  };
  const ensureFrozen = (ctx) => {
    const key = sessionKeyOf(ctx);
    if (!key) return "";
    if (frozenSessionKey !== key || frozenBlock === null) {
      frozenSessionKey = key;
      frozenBlock = buildProjectMemoryBlock(sessionDirOf(ctx), options);
    }
    return frozenBlock;
  };

  pi.on?.("session_start", (_ev, ctx) => {
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    reset();
    if (sessionDirOf(ctx)) ensureFrozen(ctx);
  });
  pi.on?.("session_switch", (_ev, ctx) => {
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    reset();
  });
  pi.on?.("session_clear", (_ev, ctx) => {
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    reset();
  });

  pi.on?.("before_agent_start", (ev, ctx) => {
    if (!Array.isArray(ev?.systemPrompt) || ctx?.agent?.kind !== "main") return;
    const block = ensureFrozen(ctx);
    if (!block) return;
    const next = ev.systemPrompt.filter((b) => !(typeof b === "string" && b.includes(PROJECT_MEMORY_MARKER)));
    next.push(block);
    if (next.length === ev.systemPrompt.length && next.every((b, i) => b === ev.systemPrompt[i])) return;
    return { systemPrompt: next };
  });

  pi.on?.("tool_result", (ev, ctx) => {
    if (ctx?.agent?.kind !== "main" || ev?.isError) return;
    const toolName = String(ev?.toolName ?? ev?.name ?? "").toLowerCase();
    if (toolName !== "write" && toolName !== "edit") return;
    const sessionDir = sessionDirOf(ctx);
    if (!sessionDir) return;
    const memFile = projectMemoryFile(sessionDir);
    const hit = targetPathFromEvent(ev, ctx);
    if (!samePath(hit, memFile)) return;
    const info = readProjectAgentMemory(sessionDir, options);
    if (!info.exists || !info.truncated) return;
    const size = info.totalLines == null ? `${info.totalBytes} bytes` : `${info.totalLines} lines / ${info.totalBytes} bytes`;
    return {
      additionalContext: `MEMORY.md is now ${size}, exceeding the ${PROJECT_MEMORY_MAX_LINES}-line / ${Math.round(PROJECT_MEMORY_MAX_BYTES / 1024)} KB auto-load limit. Move detailed notes into topic .md files under ${projectMemoryDir(sessionDir)}/ and keep MEMORY.md as a concise index.`,
    };
  });

  return true;
}
