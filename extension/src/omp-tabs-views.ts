// Local full-screen readers. Text never goes into the editor, a session
// entry or the launcher's control files.
import { cut } from "./omp-tabs-look.ts";
import { loadCounter } from "./omp-tabs-progress.ts";
import { closeSync, existsSync, openSync, readFileSync, readSync, renameSync, statSync, unlinkSync, writeFileSync } from "node:fs";
import { stat } from "node:fs/promises";

const safe = (s) => String(s).replace(/\r\n?/g, "\n").replace(/\t/g, "    ").replace(/[\x00-\x09\x0b-\x1f\x7f-\x9f\u202a-\u202e\u2066-\u2069]/g, "�");
const segments = new Intl.Segmenter(undefined, { granularity: "grapheme" });
function wrap(text, width) {
  const rows = [];
  for (const line of safe(text).split("\n")) {
    if (Bun.stringWidth(line) <= width) {
      rows.push(line);
      continue;
    }
    let row = "", used = 0;
    for (const { segment } of segments.segment(line)) {
      const w = Bun.stringWidth(segment);
      if (row && w + used > width) {
        rows.push(row);
        row = "";
        used = 0;
      }
      row += segment;
      used += w;
    }
    rows.push(row);
  }
  return rows;
}

// A page is a list of [text, theme token] pairs. Rewrap only on a change
// of content or width. A reader at the live edge follows new saved rows.
export function reader(ctx, { title, pages, hint, initial = 0, follow = false, onKey, subscribe }) {
  return ctx.ui.custom((ui, theme, _, done) => {
    let index = initial, top = follow ? Infinity : 0, height = 1, rows = [], cached, columns;
    const redraw = () => ui.requestRender();
    const dispose = subscribe?.(redraw);
    return {
      dispose,
      render(width) {
        const page = pages[index];
        const room = Math.max(1, width - 4);
        height = Math.max(1, ui.size().rows - 4);
        if (cached !== page.lines || columns !== room) {
          cached = page.lines;
          columns = room;
          rows = cached.flatMap(([text, color]) => wrap(text, room).map((s) => [s, color]));
        }
        top = follow ? Math.max(0, rows.length - height) : Math.max(0, Math.min(top, rows.length - height));
        const painted = (s, color = "text") => theme.fg(color, cut("  " + safe(s).replaceAll("\n", " "), width));
        const tabs = pages.map((p, i) => (i === index ? "● " : "  ") + p.name).join("    ");
        const body = rows.slice(top, top + height).map(([s, c]) => painted(s, c));
        while (body.length < height) body.push("");
        return [
          painted(title(), "accent"), painted(tabs, "muted"), ...body,
          painted((rows.length ? top + 1 : 0) + "–" + Math.min(top + height, rows.length) + "/" + rows.length + "   ↑↓  PgUp/PgDn  Home/End", "dim"),
          painted(hint(), "accent"),
        ];
      },
      handleInput(key) {
        if (/^(?:\x1b|\x1b\[27(?:;1)?u|q|\x03)$/.test(key)) return done();
        if (key === "\x1b[A" || key === "\x1bOA" || key === "k") top--;
        else if (key === "\x1b[B" || key === "\x1bOB" || key === "j") top++;
        else if (/^\x1b\[5(?:;1)?~$/.test(key)) top -= Math.max(1, height - 1);
        else if (/^\x1b\[6(?:;1)?~$/.test(key) || key === " ") top += Math.max(1, height - 1);
        else if (/^\x1b(?:\[H|OH|\[1~)$/.test(key) || key === "g") top = 0;
        else if (/^\x1b(?:\[F|OF|\[4~)$/.test(key) || key === "G") top = Infinity;
        else if (pages.length > 1 && ["\t", "\x1b[C", "\x1b[D", "\x1b[9u"].includes(key)) {
          index = (index + (key === "\x1b[D" ? -1 : 1) + pages.length) % pages.length;
          top = 0;
        } else return onKey?.(key, done);
        follow = pages.length === 1 && (top === Infinity || (top > 0 && top >= rows.length - height));
        redraw();
      },
    };
  }, { overlay: true, fullscreen: true });
}

export async function inspectPrompt(ctx, snapshot, apply, en, page) {
  const t = (a, b) => en ? a : b;
  const counter = (await loadCounter())?.(snapshot.model);
  const tokens = (prompt) => {
    const s = prompt.join("\n\n");
    try {
      const n = counter?.(s);
      if (Number.isFinite(n)) return n;
    } catch { /* estimate below */ }
    return Math.ceil(Buffer.byteLength(s, "utf8") / 4);
  };
  const summary = [], diff = [];
  let prompt = snapshot.base, count = tokens(prompt);
  const base = count;
  summary.push([t("OMP input", "OMP 输入") + "   ≈" + count + " tokens", "muted"]);
  const labels = {
    replace: t("Replaced", "替换"), remove: t("Removed", "删除"), add: t("Added", "新增"),
    missing: t("No match", "未命中"), unpaired: t("Unpaired block", "未配对的块"),
  };
  for (const step of snapshot.steps) {
    const changes = [];
    prompt = apply(prompt, step.override, (s) => changes.push(["missing", s]), step.label,
      (op, target, before, after) => changes.push([op, target, before, after]));
    for (const p of step.override.problems) changes.push([p.kind, p.text]);
    const next = tokens(prompt), delta = next - count;
    count = next;
    const header = [step.source + "   " + (delta >= 0 ? "+" : "") + delta + " tokens", "accent"];
    summary.push([""], header);
    diff.push([""], header);
    for (const [kind, name, before, after] of changes) {
      const miss = kind === "missing" || kind === "unpaired";
      const row = [(miss ? "! " : "✓ ") + labels[kind] + "  " + cut(safe(name).split("\n")[0], 96), miss ? "warning" : "muted"];
      summary.push(row);
      diff.push(row);
      if (before) for (const l of before.trimEnd().split("\n")) diff.push(["− " + l, "error"]);
      if (after) for (const l of after.trimEnd().split("\n")) diff.push(["+ " + l, "success"]);
    }
  }
  if (!snapshot.steps.length) {
    const empty = [t("No overrides or role applied.", "没有应用覆盖文件或角色。"), "dim"];
    summary.push(empty);
    diff.push(empty);
  }
  summary.unshift([t("System prompt", "系统提示词") + "   ≈" + count + " tokens  (" + (count >= base ? "+" : "") + (count - base) + ")", "success"]);
  summary.push([""], [t("Local estimates at the OMP Tabs hook. Later extensions can change the request.",
    "用量为本地估算，内容截至 OMP Tabs 处理完成，后续扩展仍可能修改。"), "dim"]);
  return reader(ctx, {
    title: () => t("Prompt inspector", "提示词检查器") + "  ·  " +
      (snapshot.preview ? t("Preview", "预览") : t("Last turn", "上一轮")) + "  ·  " + (snapshot.model?.id ?? ""),
    pages: [
      { name: t("Sources", "来源"), lines: summary },
      { name: t("Changes", "改动"), lines: diff },
      { name: t("Result", "最终内容"), lines: [[prompt.join("\n\n")]] },
      { name: t("Original", "原始内容"), lines: [[snapshot.base.join("\n\n")]] },
    ],
    initial: page,
    hint: () => t("← →  Switch view    Esc  Close", "← →  切换视图    Esc  关闭"),
  });
}

export const PEEK_FULL_BYTES = 4 * 1024 * 1024;
export const PEEK_TAIL_BYTES = 2 * 1024 * 1024;
const CHUNK_BYTES = 256 * 1024;
const FAST_SKIP_MIN_LINE_BYTES = 16 * 1024;
const MAX_INCREMENTAL_ENTRIES = 20_000;

function parseJsonlLineFast(line, options = {}) {
  const trimmed = line.trim();
  if (!trimmed) return null;
  if (options.stripToolBodies && trimmed.length > FAST_SKIP_MIN_LINE_BYTES && !trimmed.includes('"activeLeafId"')) {
    const head = trimmed.slice(0, 1024);
    const tail = trimmed.slice(-1024);
    if (/"type"\s*:\s*"message"/.test(head)) {
      const roleMatch = /"role"\s*:\s*"(toolResult|bashExecution|pythonExecution)"/.exec(head);
      const role = roleMatch?.[1];
      const canSkip = role === "toolResult" || ((role === "bashExecution" || role === "pythonExecution") && options.stripExecBodies === true);
      if (canSkip) {
        const idMatch = /"id"\s*:\s*"([^"\\]+)"/.exec(head);
        const parentMatch = /"parentId"\s*:\s*(null|"([^"\\]+)")/.exec(head);
        if (idMatch && parentMatch) {
          const tsMatch = /"timestamp"\s*:\s*(?:"([^"\\]+)"|(\d+))/.exec(head);
          const timestamp = tsMatch ? (tsMatch[1] ?? Number(tsMatch[2])) : undefined;
          let toolName;
          let isError = false;
          if (role === "toolResult" && !options.stripExecBodies) {
            const tnMatch = /"toolName"\s*:\s*"([^"\\]+)"/.exec(head) ?? /"toolName"\s*:\s*"([^"\\]+)"/.exec(tail);
            if (!tnMatch) {
              try {
                return JSON.parse(trimmed);
              } catch {
                return null;
              }
            }
            toolName = tnMatch[1];
            const errMatch = /"isError"\s*:\s*(true|false)/.exec(tail) ?? /"isError"\s*:\s*(true|false)/.exec(head);
            isError = errMatch?.[1] === "true";
          }
          return {
            type: "message",
            id: idMatch[1],
            parentId: parentMatch[1] === "null" ? null : parentMatch[2],
            ...(timestamp !== undefined ? { timestamp } : {}),
            message: {
              role,
              ...(toolName ? { toolName } : {}),
              ...(isError ? { isError: true } : {}),
            },
          };
        }
      }
    }
  }
  try {
    return JSON.parse(trimmed);
  } catch {
    return null;
  }
}

function collapseLeadingTitle(entries) {
  if (entries[0]?.type === "title") {
    const slot = entries.shift();
    if (entries[0]?.type === "session" && typeof slot.title === "string" && slot.title) {
      entries[0] = { ...entries[0], title: slot.title };
    }
  }
  return entries;
}

function streamLinesFromFd(fd, startOffset, endOffset, options = {}, skipFirstPartial = false) {
  const entries = [];
  const buf = Buffer.allocUnsafe(Math.min(CHUNK_BYTES, Math.max(1, endOffset - startOffset)));
  let pos = startOffset;
  let carry = Buffer.alloc(0);
  let skipFirst = skipFirstPartial;
  let lastCompleteOffset = startOffset;

  while (pos < endOffset) {
    const toRead = Math.min(buf.length, endOffset - pos);
    const n = readSync(fd, buf, 0, toRead, pos);
    if (n <= 0) break;
    const chunk = buf.subarray(0, n);
    let idx = 0;
    while (idx < n) {
      const nl = chunk.indexOf(0x0a, idx);
      if (nl < 0) {
        if (!skipFirst) {
          const slice = chunk.subarray(idx, n);
          carry = carry.length ? Buffer.concat([carry, slice]) : Buffer.from(slice);
        }
        break;
      }
      const lineEndOffset = pos + nl + 1;
      if (skipFirst) {
        skipFirst = false;
        carry = Buffer.alloc(0);
      } else {
        const piece = chunk.subarray(idx, nl);
        const lineBuf = carry.length ? Buffer.concat([carry, piece]) : piece;
        carry = Buffer.alloc(0);
        if (lineBuf.length > 0) {
          const obj = parseJsonlLineFast(lineBuf.toString("utf8"), options);
          if (obj) entries.push(obj);
        }
      }
      lastCompleteOffset = lineEndOffset;
      idx = nl + 1;
    }
    pos += n;
  }

  if (!options.completeLinesOnly && !skipFirst && carry.length > 0) {
    const obj = parseJsonlLineFast(carry.toString("utf8"), options);
    if (obj) entries.push(obj);
  }
  return { entries, lastCompleteOffset };
}

export function readSessionFileWindow(path, expectedId, options = {}) {
  const maxFullBytes = options.maxFullBytes ?? 16 * 1024 * 1024;
  const tailBytes = options.tailBytes ?? 8 * 1024 * 1024;
  const st = statSync(path);
  const fileSize = st.size;
  const fd = openSync(path, "r");
  try {
    if (fileSize <= maxFullBytes) {
      const { entries, lastCompleteOffset } = streamLinesFromFd(fd, 0, fileSize, options, false);
      collapseLeadingTitle(entries);
      return { entries, offset: lastCompleteOffset, size: fileSize, mtimeMs: st.mtimeMs, truncated: false };
    }
    const headerCap = Math.min(8192, fileSize);
    const headerBuf = Buffer.allocUnsafe(headerCap);
    const hn = readSync(fd, headerBuf, 0, headerCap, 0);
    const headerEntries = [];
    let headerEndOffset = 0;
    let cursor = 0;
    let foundSession = false;
    while (cursor < hn) {
      const nl = headerBuf.indexOf(0x0a, cursor);
      if (nl < 0) break;
      const line = headerBuf.subarray(cursor, nl).toString("utf8");
      cursor = nl + 1;
      const trimmed = line.trim();
      if (!trimmed) continue;
      let obj;
      try {
        obj = JSON.parse(trimmed);
      } catch {
        break;
      }
      headerEntries.push(obj);
      if (obj?.type === "session") {
        headerEndOffset = cursor;
        foundSession = true;
        break;
      }
      if (obj?.type !== "title") break;
    }
    if (!foundSession) {
      const { entries, lastCompleteOffset } = streamLinesFromFd(fd, 0, fileSize, options, false);
      collapseLeadingTitle(entries);
      return { entries, offset: lastCompleteOffset, size: fileSize, mtimeMs: st.mtimeMs, truncated: false };
    }
    collapseLeadingTitle(headerEntries);
    if (expectedId && headerEntries[0]?.id !== expectedId) {
      return { entries: headerEntries, offset: fileSize, size: fileSize, mtimeMs: st.mtimeMs, truncated: false };
    }
    const tailStart = Math.max(headerEndOffset, fileSize - tailBytes);
    const { entries: tailEntries, lastCompleteOffset } = streamLinesFromFd(
      fd,
      tailStart,
      fileSize,
      options,
      tailStart > headerEndOffset,
    );
    return {
      entries: [...headerEntries, ...tailEntries],
      offset: lastCompleteOffset,
      size: fileSize,
      mtimeMs: st.mtimeMs,
      truncated: tailStart > headerEndOffset,
    };
  } finally {
    closeSync(fd);
  }
}

export function readSessionFileAppend(path, state, options = {}) {
  const st = statSync(path);
  if (!state || !Array.isArray(state.entries) || st.size < state.offset || state.entries.length >= MAX_INCREMENTAL_ENTRIES) {
    return -1;
  }
  if (st.size === state.offset) {
    state.size = st.size;
    state.mtimeMs = st.mtimeMs;
    return 0;
  }
  const fd = openSync(path, "r");
  try {
    const { entries, lastCompleteOffset } = streamLinesFromFd(
      fd,
      state.offset,
      st.size,
      { ...options, completeLinesOnly: true },
      false,
    );
    if (entries.length) state.entries.push(...entries);
    state.offset = lastCompleteOffset;
    state.size = st.size;
    state.mtimeMs = st.mtimeMs;
    return entries.length;
  } finally {
    closeSync(fd);
  }
}

// Lenient JSONL reader shared by transcript/search readers. OMP's own loader
// remains the primary source; this only avoids a second branch parser.
export function parseSessionJsonl(text) {
  const entries = [];
  for (const line of String(text ?? "").split(/\r?\n/)) {
    if (!line.trim()) continue;
    try {
      entries.push(JSON.parse(line));
    } catch {
      /* skip a truncated tail line */
    }
  }
  return collapseLeadingTitle(entries);
}

// Follow the persisted active branch only. Pure so read-only views and Buddy
// search use the exact same branch walk; tool data and thinking stay private.
export function sessionBranch(entries, id) {
  if (entries[0]?.type !== "session" || entries[0].id !== id) throw Error("Session changed");
  const byID = new Map();
  let leaf;
  for (const e of entries) {
    if (!e.id || e.type === "session") continue;
    byID.set(e.id, e);
    leaf = e.activeLeafId === undefined ? e.id : e.activeLeafId;
  }
  const branch = [];
  while (byID.has(leaf)) {
    const e = byID.get(leaf);
    byID.delete(leaf);
    if (e.type === "message" && e.message) {
      branch.push(e.message.timestamp === undefined && e.timestamp !== undefined
        ? { ...e.message, timestamp: e.timestamp }
        : e.message);
    } else if (e.type === "custom_message") {
      branch.push({
        role: "custom",
        customType: e.customType,
        content: e.content,
        display: e.display,
        details: e.details,
        timestamp: e.timestamp,
      });
    } else if (e.type === "compaction") {
      branch.push({
        role: "compactionSummary",
        summary: e.summary || e.shortSummary || "",
        tokensBefore: e.tokensBefore,
        tokensAfter: e.tokensAfter,
        timestamp: e.timestamp,
      });
    } else if (e.type === "branch_summary") {
      branch.push({
        role: "branchSummary",
        summary: e.summary || "",
        timestamp: e.timestamp,
      });
    }
    leaf = e.parentId;
  }
  return branch.reverse();
}

// Display the persisted branch. In particular, never open a writable
// SessionManager to look at another tab, or show thinking or raw tool data.
export function transcript(entries, id, en) {
  const branch = sessionBranch(entries, id);
  const ircTypes = new Set(["irc:incoming", "irc:autoreply", "irc:relay", "irc:workpool"]);
  const seenIncoming = new Set();
  const textOf = (content) =>
    typeof content === "string"
      ? content
      : Array.isArray(content)
        ? content.map((p) => (p?.type === "text" && typeof p.text === "string" ? p.text : "")).filter(Boolean).join("\n")
        : "";
  const lines = [];
  for (const m of branch) {
    if (m.role === "compactionSummary") {
      const suffix = m.tokensBefore > 0 && m.tokensAfter !== undefined
        ? ` · ${m.tokensBefore} → ${m.tokensAfter} tokens`
        : "";
      lines.push([""], [(en ? "— Compaction summary" : "— 上下文压缩摘要") + suffix, "muted"]);
      if (m.summary) for (const l of safe(m.summary).split("\n")) lines.push(["  " + l]);
      continue;
    }
    if (m.role === "branchSummary") {
      lines.push([""], [en ? "— Branch summary" : "— 分支摘要", "muted"]);
      if (m.summary) for (const l of safe(m.summary).split("\n")) lines.push(["  " + l]);
      continue;
    }
    if (m.role === "bashExecution" || m.role === "pythonExecution") {
      const cmd = String(m.command ?? m.code ?? "");
      if (m.excludeFromContext === true && !cmd) continue;
      const prefix = m.role === "bashExecution" ? "$ " : ">>> ";
      const first = safe(cmd).split("\n")[0] ?? "";
      const exit = m.exitCode ? ` (exit ${m.exitCode})` : "";
      lines.push([""], [prefix + first + exit, m.exitCode ? "error" : "accent"]);
      if (typeof m.output === "string" && m.output.trim()) {
        const outLines = safe(m.output).split("\n");
        const shown = outLines.slice(0, 40);
        for (const l of shown) lines.push(["  " + l, "dim"]);
        if (outLines.length > shown.length) {
          lines.push([en ? `  … ${outLines.length - shown.length} more lines` : `  … 还有 ${outLines.length - shown.length} 行`, "dim"]);
        }
      }
      continue;
    }
    if (m.role === "custom" && m.display !== false) {
      const d = m.details && typeof m.details === "object" ? m.details : {};
      if (m.customType === "omp-tabs-subsession-message") {
        const from = safe(d.name || "subsession");
        const body = String(d.text ?? textOf(m.content) ?? "");
        lines.push([""], [`◇ ${from} → ${en ? "main" : "主会话"}`, "accent"]);
        for (const l of safe(body).split("\n")) lines.push(["  " + l]);
        continue;
      }
      if (m.customType === "omp-tabs-watch-event") {
        const target = safe(d.short || d.session || "?");
        const label = safe(d.label || d.pattern || d.watch_id || (d.kind === "exit" ? "exit" : "watch"));
        const head =
          d.kind === "exit"
            ? `⚡ ${target} · ${label} · ${en ? "exit" : "退出"} ${d.exit_code ?? "?"}`
            : `⚡ ${target} · ${label}${d.seq ? ` · L${d.seq}` : ""}${d.coalesced > 0 ? ` (+${d.coalesced})` : ""}`;
        lines.push([""], [head, d.kind === "exit" && d.exit_code ? "error" : "warning"]);
        for (const l of Array.isArray(d.before) ? d.before : []) {
          lines.push([`  L${l.seq}: ${safe(l.text)}`, "dim"]);
        }
        if (d.kind !== "exit" && d.line) {
          lines.push([`> L${d.seq}: ${safe(d.line)}`]);
        }
        for (const l of Array.isArray(d.after) ? d.after : []) {
          lines.push([`  L${l.seq}: ${safe(l.text)}`, "dim"]);
        }
        continue;
      }
      if (ircTypes.has(m.customType)) {
        const main = en ? "main" : "主会话";
        const incomingKind = m.customType === "irc:incoming";
        const from = m.customType === "irc:workpool" ? `pool:${safe(d.pool || d.from || "?")}` : safe(d.fromLabel || d.from || "?");
        const to = incomingKind ? safe(d.to || main) : safe(d.toLabel || d.to || main);
        const body = String((incomingKind ? d.message : d.body) ?? d.message ?? d.body ?? textOf(m.content) ?? "");
        const id = typeof d.id === "string" && d.id ? d.id : (typeof d.ompTabsId === "string" ? d.ompTabsId : "");
        const key = id ? `id:${id}` : `c:${from}:${to}:${body}`;
        if (seenIncoming.has(key)) continue;
        seenIncoming.add(key);
        lines.push([""], [`◇ ${from} → ${to}`, "accent"]);
        for (const l of safe(body).split("\n")) lines.push(["  " + l]);
        continue;
      }
      if (m.customType === "handoff") {
        lines.push([""], [en ? "◇ Handoff" : "◇ 会话交接", "accent"]);
        const body = textOf(m.content);
        if (body) for (const l of safe(body).split("\n")) lines.push(["  " + l]);
        continue;
      }
      if (m.customType === "advisor") {
        lines.push([""], [en ? "⚠ Advisor" : "⚠ 建议", "warning"]);
        const notes = Array.isArray(d.notes) ? d.notes : [];
        if (notes.length) {
          for (const note of notes) {
            const sev = safe(note?.severity || "note");
            const text = safe(note?.note ?? note?.message ?? note?.text ?? "");
            for (const l of text.split("\n")) lines.push([`  [${sev}] ${l}`]);
          }
        } else {
          const body = textOf(m.content);
          if (body) for (const l of safe(body).split("\n")) lines.push(["  " + l]);
        }
        continue;
      }
      if (m.customType === "launch-completion") {
        lines.push([""], [en ? "· Process" : "· 后台进程", "muted"]);
        const daemons = Array.isArray(d.daemons) ? d.daemons : [];
        if (daemons.length) {
          for (const x of daemons) {
            const name = safe(x?.key || x?.name || "daemon");
            const state = x?.state ? ` · ${safe(x.state)}` : "";
            const exit = x?.exitCode !== undefined ? ` · exit ${x.exitCode}` : "";
            lines.push(["  " + name + state + exit, x?.state === "failed" || x?.exitCode ? "error" : "dim"]);
          }
        } else {
          const body = textOf(m.content);
          if (body) for (const l of safe(body).split("\n")) lines.push(["  " + l]);
        }
        continue;
      }
      if (m.customType === "async-notify") {
        lines.push([""], [en ? "· Process output" : "· 进程输出", "muted"]);
        const reports = Array.isArray(d.reports) ? d.reports : [];
        if (reports.length) {
          for (const r of reports) {
            const idText = safe(r?.id || "process");
            lines.push(["  " + idText, "accent"]);
            for (const line of Array.isArray(r?.lines) ? r.lines : []) lines.push(["    " + safe(line), "dim"]);
            if (r?.omitted > 0) lines.push([en ? `    … ${r.omitted} more lines omitted` : `    … 省略 ${r.omitted} 行`, "dim"]);
            if (r?.stopped) lines.push([en ? "    Matched too often: notify is off for it" : "    匹配过于频繁：已关闭该进程的通知", "warning"]);
          }
        } else {
          const body = textOf(m.content);
          if (body) for (const l of safe(body).split("\n")) lines.push(["  " + l]);
        }
        continue;
      }
    }
    if (m.role === "toolResult") {
      lines.push([(m.isError ? "× " : "✓ ") + (m.toolName ?? "tool"), m.isError ? "error" : "dim"]);
      continue;
    }
    if (m.role !== "assistant" && m.role !== "user") continue;
    const user = m.role === "user";
    const parts = typeof m.content === "string" ? [{ type: "text", text: m.content }] : m.content;
    if (!Array.isArray(parts)) continue;
    const body = [];
    for (const part of parts) {
      if (part?.type === "text" && typeof part.text === "string") body.push([part.text]);
      else if (part?.type === "toolCall") body.push(["› " + part.name, "muted"]);
      else if (part?.type === "image") body.push([en ? "[image]" : "[图片]", "dim"]);
    }
    if (!body.length) continue;
    lines.push([""], [user ? (en ? "You" : "用户") : "● " + (m.model ?? "OMP"), user ? "accent" : "success"], ...body);
  }
  return lines.length ? lines : [[en ? "No saved messages yet." : "暂无已保存的消息。", "muted"]];
}

const uuid = /^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/;
export function installWatch(pi, channel, projectKey, en = process.env.OMP_TABS_LANG !== "zh") {
  const project = projectKey(process.cwd());
  const t = (a,b) => en ? a : b;
  // Serialize ownership checks with actions so a poll cannot overwrite a
  // user request. Nonces keep a late answer from enabling a different view.
  let chain = Promise.resolve(), watching = false;
  function request(op, id) {
    const run = chain.then(async () => {
      const nonce = crypto.randomUUID();
      writeFileSync(channel + ".query.tmp", JSON.stringify({ op, id, nonce }));
      renameSync(channel + ".query.tmp", channel + ".query");
      for (let i = 0; i < 60; i++) {
        await Bun.sleep(50);
        if (!existsSync(channel + ".answer")) continue;
        const reply = JSON.parse(readFileSync(channel + ".answer","utf8"));
        unlinkSync(channel + ".answer");
        if (reply.nonce !== nonce) continue;
        if (reply.error) throw Error(reply.error);
        return reply;
      }
      throw Error(t("Window did not respond", "窗口未响应"));
    });
    chain = run.catch(() => {});
    return run;
  }
  async function view(ctx, id) {
    if (watching || !uuid.test(id)) return;
    watching = true;
    try {
      const sm = ctx.sessionManager, cwd = sm.getCwd(), dir = sm.getSessionDir();
      if (projectKey(cwd) !== project) throw Error("Project changed");
      const picker = await pi.pi.SessionManager.listForPicker(cwd,dir,undefined,"directory");
      const match = (await picker.complete).find((s) => s.path && s.id === id && s.cwd && projectKey(s.cwd) === project);
      if (!match) throw Error(t("No saved session in this project", "本项目中还没有该会话的记录"));
      let status, stamp, readState = null, closed = false, updating = false, issue = "";
      const page = { name: safe(match.title || match.firstMessage || id).split("\n")[0], lines: [] };
      async function refresh() {
        if (updating || closed) return;
        updating = true;
        try {
          status = await request("probe",id);
          if (closed) return;
          const info = await stat(match.path);
          const key = info.size + ":" + info.mtimeMs;
          if (key !== stamp) {
            let loadedOk = false;
            try {
              const added = readState
                ? readSessionFileAppend(match.path, readState, { stripToolBodies: true, stripExecBodies: false })
                : -1;
              if (!readState || added < 0) {
                readState = readSessionFileWindow(match.path, id, {
                  maxFullBytes: PEEK_FULL_BYTES,
                  tailBytes: PEEK_TAIL_BYTES,
                  stripToolBodies: true,
                  stripExecBodies: false,
                });
              }
              const lines = transcript(readState.entries, id, en);
              if (readState.truncated) {
                lines.unshift([
                  en
                    ? "… Earlier history omitted (showing recent tail of large session)"
                    : "… 更早历史已省略（大型会话仅展示近期片段）",
                  "dim",
                ]);
              }
              page.lines = lines;
              loadedOk = true;
            } catch (readErr) {
              if (!pi.pi.loadSessionFile) throw readErr;
              readState = null;
              const {entries} = await pi.pi.loadSessionFile(match.path, undefined, {throwIfMissing:true});
              page.lines = transcript(entries,id,en);
              loadedOk = true;
            }
            if (loadedOk) stamp = key;
          }
          issue = "";
        } catch (e) {
          issue = String(e);
          status = undefined;
        } finally {
          updating = false;
        }
      }
      const states = en ? {running:"Running",waiting:"Waiting",dormant:"Dormant",idle:"Idle"}
        : {running:"运行中",waiting:"等待输入",dormant:"未启动",idle:"空闲"};
      await refresh();
      const action = await reader(ctx, {
        pages:[page], follow:true,
        title() {
          const o = status?.owner;
          const where = o ? t("Window ","窗口 ") + o.window + " · " + t("Tab ","标签 ") + o.tab + " · " + (states[o.state] ?? "—")
            : t("Available","已释放");
          return t("Read only","只读") + "   " + (issue || where);
        },
        hint: () => (issue ? "" : (status?.owner ? t("O  Original", "O  原标签") : t("Enter  Open", "Enter  接管")) +
          t("    F  Fork", "    F  分叉")) + t("    Esc  Close", "    Esc  返回"),
        onKey(key,done) {
          if (!status || issue) return;
          if (key.toLowerCase() === "f") done("fork");
          else if (status.owner && key.toLowerCase() === "o") done("jump");
          else if (!status.owner && ["\r","\n","\x1b[13u"].includes(key)) done("open");
        },
        subscribe(redraw) {
          const timer = setInterval(async () => { await refresh(); if (!closed) redraw(); },1200);
          return () => { closed = true; clearInterval(timer); };
        },
      });
      if (action === "fork") {
        if (!await ctx.ui.confirm(t("Fork saved conversation?","分叉已保存的会话？"),
          t("Open a separate writable copy with its artifacts in a new tab.","复制会话与附件，在新标签里独立继续。"))) return;
        if (await pi.pi.readSessionHeaderId(match.path) !== id) throw Error("Session changed");
        const copy = await pi.pi.SessionManager.forkFrom(match.path,cwd,dir,undefined,{repairInterruptedTail:true,suppressBreadcrumb:true});
        const newId = copy.getSessionId();
        await copy.close();
        if (!uuid.test(newId) || newId === id) throw Error("Invalid fork ID");
        await request("open", newId);
      } else if (action) await request(action,id);
    } catch (e) {
      ctx.ui.notify(t("Read only · ","只读 · ") + safe(e).slice(0,180),"warning");
    } finally {
      watching = false;
    }
  }
  pi.on("session_before_switch",async (ev,ctx) => {
    if (ev.reason !== "resume" || !ev.targetSessionFile || ctx.mode !== "tui" || ctx.agent.kind !== "main") return;
    try {
      const id = await pi.pi.readSessionHeaderId(ev.targetSessionFile);
      if (!uuid.test(id) || id === ctx.sessionManager.getSessionId()) return;
      const {owner} = await request("resume",id);
      if (!owner) return;
      // Return control to /resume before opening another full-screen view.
      setTimeout(() => void view(ctx,id), 0);
    } catch {
      ctx.ui.notify(t("Cannot verify ownership. Try resuming again.","暂时无法确认会话归属，请稍后重试。"),"warning");
    }
    return { cancel: true };
  });
  return (ctx) => {
    if (!existsSync(channel + ".peek")) return;
    try {
      const id = readFileSync(channel + ".peek","utf8");
      unlinkSync(channel + ".peek");
      void view(ctx,id);
    } catch { /* window closed */ }
  };
}
