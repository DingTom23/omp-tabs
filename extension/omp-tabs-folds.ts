// Display only: events reference OMP's records. Closing a detail clears
// its wrapped text cache. Neither session data nor tool execution changes.
import { readWriteDiffs } from "./omp-tabs-writes.ts";

const families = new Map([
  ["write", "写入"],
  ["edit", "编辑"],
  ["bash", "终端"],
  ["shell", "终端"],
  ["exec", "终端"],
  ["powershell", "终端"],
  ["python", "执行"],
  ["eval", "执行"],
  ["js", "执行"],
  ["read", "读取"],
  ["ls", "读取"],
  ["glob", "搜索"],
  ["find", "搜索"],
  ["grep", "搜索"],
  ["search", "搜索"],
  ["web_search", "搜索"],
]);
const isMcp = (name) => typeof name === "string" && name.startsWith("mcp__");
// A write to agent:// or proc:// (a message, process input, a kill) changes
// no file, and OMP says so in its result.
const isFileWrite = (entry) => entry.name === "write" && !entry.result?.details?.touchesNoFiles;
const supported = (name) => families.has(name) || isMcp(name);

function mcpName(entry) {
  const d = entry.result?.details;
  const server = clean(d?.serverName || entry.info?.mcpServerName);
  const tool = clean(d?.mcpToolName || entry.info?.mcpToolName);
  if (server && tool) return server + " › " + tool;
  // A single underscore is ambiguous when both names contain underscores.
  const id = clean(entry.name.slice(5));
  if (id.includes("__")) return id.replace("__", " › ");
  return id.split("_").length === 2 ? id.replace("_", " › ") : id;
}

function clean(value, max = 140) {
  if (typeof value !== "string") return "";
  const s = value
    .slice(0, 1024)
    .replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return s.length <= max ? s : [...s].slice(0, max - 1).join("") + "…";
}
function what(name, args) {
  const a = args ?? {};
  if (name === "edit" && typeof a.input === "string") {
    const file =
      a.input.match(/^@@:open\s+(.+)$/m)?.[1] ??
      a.input.match(/^\*\*\* (?:Update|Add|Delete) File: (.+)$/m)?.[1];
    if (file) return clean(file);
  }
  const cmd = a.command ?? a.cmd ?? a.code ?? a.script ?? a.pattern ?? a.query ?? a.path ?? a.file ?? a.url;
  return clean(Array.isArray(cmd) ? cmd.join(" ") : cmd) || clean(a.intent) || name;
}
// Render text only. Never replay a tool, interpret output as markup, or
// write arguments/results to the launcher's control channel.
function formatText(s) {
  return String(s ?? "")
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, "")
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "")
    .replace(/\r\n?/g, "\n")
    .replace(/\t/g, "    ")
    .replace(/[\u0000-\u0009\u000b-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/g, "");
}
const segmenter = new Intl.Segmenter(undefined, { granularity: "grapheme" });
function wrapLine(text, width) {
  if (Bun.stringWidth(text) <= width) return [text];
  if (/^[\x20-\x7e]+$/.test(text)) {
    const lines = [];
    for (let i = 0; i < text.length; i += width) lines.push(text.slice(i, i + width));
    return lines;
  }
  const lines = [];
  let buf = "",
    cols = 0;
  for (const { segment } of segmenter.segment(text)) {
    const w = Bun.stringWidth(segment);
    if (cols + w > width && buf) {
      lines.push(buf);
      buf = "";
      cols = 0;
    }
    cols += w;
    buf += segment;
  }
  lines.push(buf);
  return lines;
}

function hasText(s) {
  return typeof s === "string" && s.length > 0;
}

// OMP draws a divider above the first block of a reply whose request was
// retried, waited a minute for its first token or went silent for a minute
// (requestNote in OMP's request-line.tsx). The reply's commands start a new
// run, so the divider stays between the commands before and after it.
const NOTE_MS = 60_000;
export function requestNoted(m) {
  return !!(m?.providerRetries?.length || m?.ttft >= NOTE_MS || m?.longestSilenceMs >= NOTE_MS);
}

function readDisplay(result) {
  const content = result?.details?.displayContent;
  return typeof content === "string" ? { text: content } : content;
}
function textParts(result) {
  if (typeof result === "string") return [result];
  if (hasText(result?.content)) return [result.content];
  const chunks = Array.isArray(result?.content) ? result.content : [];
  const out = chunks
    .map((p) => (typeof p === "string" ? p : p?.type === "text" ? p.text : undefined))
    .filter(hasText);
  if (!out.length && hasText(result?.text)) out.push(result.text);
  return out;
}

// Keep notices and standalone tool results in their own timeline positions.
// Only opt in known, non-interactive records. Native dialogs and active agent
// rows own their input and click targets, even when other cards are folded.
const recordTools = new Map([
  ["todo", "Todo"],
  ["goal", "Goal"],
  ["debug", "Debug"],
  ["github", "GitHub"],
  ["gitlab", "GitLab"],
  ["ast_edit", "AST Edit"],
  ["apply_patch", "Patch"],
  ["task", "Task"],
]);

function todoSummary(result, failed, en) {
  const tasks = (result?.details?.phases ?? []).flatMap((p) => p.tasks ?? []);
  const closed = tasks.filter((t) => t.status === "completed" || t.status === "abandoned").length;
  const progress = tasks.length ? closed + "/" + tasks.length : "";
  if (failed) {
    const error = textParts(result)[0] ?? "";
    const reason = /must be a task's exact text|Task "[\s\S]*?" not found/.test(error)
      ? en ? "Task name not found" : "任务名未匹配"
      : en ? "Update failed" : "更新失败";
    return [reason, progress].filter(Boolean).join(" · ");
  }
  const active = tasks.find((t) => t.status === "in_progress");
  return [progress, active?.content].filter(Boolean).join(" · ") || (en ? "Updated" : "已更新");
}

function recordCard(block, en) {
  if (block.type === "event") {
    const event = block.event;
    if (event?.type === "ttsr_triggered" && event.rules?.length) {
      const rules = event.rules;
      return {
        name: en ? "Rule" : "规则",
        summary: (rules.length > 1 ? rules.length + " · " : "") + rules.map((r) => r.name).join(", "),
        ink: amber,
        detail(put) {
          for (const r of rules) {
            put(r.name, amber);
            const body = r.description?.trim() || r.content?.trim();
            if (body) put(body, "text");
          }
        },
      };
    }
    if (event?.type === "todo_reminder" && event.todos?.length) {
      const count = event.todos.filter((t) => !["completed", "abandoned"].includes(t.status)).length;
      return {
        name: "Todo",
        summary: count + (en ? " open · reminder " : " 项未完成 · 提醒 ") + event.attempt + "/" + event.maxAttempts,
        ink: amber,
        detail(put) {
          for (const t of event.todos) put("[" + t.status + "] " + t.content, t.status === "in_progress" ? blue : "text");
        },
      };
    }
    return;
  }
  if (block.type === "toolCall") {
    const name = recordTools.get(block.toolName);
    if (!name) return;
    const result = block.result;
    const running = block.isPartial || !result;
    if (running && block.toolName === "task") return;
    const args = block.args ?? {};
    const failed = block.isError || result?.details?.isError;
    const target = args.op ?? args.action ?? args.intent ?? args.i ?? args.path ?? args.objective ?? args.agent;
    return {
      name,
      todoError: failed && name === "Todo" ? clean(textParts(result)[0], 200) : undefined,
      summary: block.toolName === "todo" && !running
        ? todoSummary(result, failed, en)
        : [failed ? (en ? "Failed" : "失败") : "", clean(target)].filter(Boolean).join(" · "),
      ink: failed ? red : running ? muted : green,
      detail(put) {
        const body = textParts(result);
        for (const text of body) put(text, failed ? red : "text");
        if (!body.length && result?.details?.phases) {
          for (const p of result.details.phases) {
            put(p.name, blue);
            for (const t of p.tasks) put("[" + t.status + "] " + t.content, "text");
          }
        } else if (!body.length) {
          put(running ? (en ? "Running…" : "执行中…") : (en ? "No text · Ctrl+O" : "无文本 · Ctrl+O"), muted);
        }
        if (Object.keys(args).length) {
          put(en ? "Arguments" : "参数", blue);
          put(JSON.stringify(args, null, 2), muted);
        }
      },
    };
  }
  if (block.type !== "message") return;
  const m = block.message;
  if (!m || m.display === false || m.role !== "custom") return;
  const d = m.details ?? {};
  if (m.customType === "lsp-late-diagnostic" && d.files?.length) {
    const failed = d.files.some((file) => file.errored);
    return {
      name: en ? "Diagnostics" : "诊断",
      summary: d.files.length + (en ? " files · " : " 个文件 · ") + (d.files[0].summary || d.files[0].path || "LSP"),
      ink: failed ? red : amber,
      detail(put) {
        for (const file of d.files) {
          if (file.path) put(file.path, blue);
          if (file.summary) put(file.summary, muted);
          for (const line of file.messages ?? []) put(line, file.errored ? red : "text");
        }
      },
    };
  }
  if (m.customType !== "skill-prompt" && m.customType !== "async-result") return;
  if (Array.isArray(m.content) && m.content.some((p) => typeof p !== "string" && p?.type !== "text")) return;
  const body = textParts(m);
  if (!body.length) return;
  const skill = m.customType === "skill-prompt";
  const jobs = d.jobs?.length ? d.jobs : [d];
  const failed = jobs.some((j) => j.status === "failed" || j.exitCode || j.meta?.artifactError);
  return {
    name: skill ? (en ? "Skill" : "技能") : (en ? "Background" : "后台任务"),
    summary: skill ? d.name : jobs.map((j) => j.intent || j.label || j.jobId || j.status).filter(Boolean).join(", "),
    ink: skill ? blue : failed ? red : jobs.some((j) => j.status === "cancelled") ? amber : green,
    detail(put) {
      for (const text of body) put(text, failed ? red : "text");
    },
  };
}

// OMP 19.8 also emits a plain warning containing the first 110 cells of
// each Todo error. Deduplicate only a matching preview of a rendered error.
export function duplicateTodoWarning(line, errors) {
  const prefix = "Todo update failed: ";
  if (!line?.message?.startsWith(prefix)) return false;
  const preview = clean(line.message.slice(prefix.length), 200);
  if (errors.has(preview)) return true;
  const stem = preview.replace(/(?:…|\.{3})$/, "").trimEnd();
  if (stem === preview || Bun.stringWidth(stem) < 90) return false;
  for (const error of errors) if (error.startsWith(stem)) return true;
  return false;
}

async function foldTodoWarnings(errors) {
  try {
    const { painterFor, defineRolePainter, rolePainterRegistrations } = await import("@oh-my-pi/pi-tui/term/paint");
    const role = "omp.notice.warning";
    const spec = { kind: "row", props: () => ({ role }) };
    const registered = rolePainterRegistrations();
    if (registered.has("row|" + role) || registered.get("row|omp.notice.*") !== 1) return;
    const native = painterFor(spec);
    if (!native) return;
    const paint = (node, cx) =>
      duplicateTodoWarning(node.props().term?.line, errors) ? { rows: [] } : native(node, cx);
    defineRolePainter("row", role, paint);
    return () => {
      if (painterFor(spec) === paint) defineRolePainter("row", role, native);
    };
  } catch {
    // Older versions still show the extra warning.
  }
}
// OMP can send both a live result and a persisted toolResult. Keep the
// display payload if a later event is only an acknowledgement.
function mergeResult(previous, next) {
  if (!previous) return next;
  if (!next || previous === next) return previous;
  const details = { ...previous.details, ...next.details };
  if (!hasText(readDisplay(next)?.text) && hasText(readDisplay(previous)?.text))
    details.displayContent = previous.details.displayContent;
  if (!hasText(next.details?.diff) && hasText(previous.details?.diff)) details.diff = previous.details.diff;
  const base = textParts(next).length || !textParts(previous).length ? next : previous;
  return typeof base === "string" ? { text: base, details } : { ...base, details };
}

function fileDetail(entry, put, en) {
  const a = entry.args ?? {},
    result = entry.result,
    details = result?.details ?? {};
  const parts = textParts(result);
  const visible = readDisplay(result);
  const messages = (items = parts) => {
    for (const part of items) put(part, entry.error ? red : "#d0dbe7");
  };
  const read = entry.name === "read";
  let displayed = false;
  if (entry.error && parts.length) {
    messages();
    displayed = true;
  }
  if (read && !entry.error && hasText(visible?.text)) {
    // Display the recorded slice, never re-read the working file. Summary
    // output and prefixes already supplied by OMP keep their own numbering.
    const numbers = Array.isArray(visible.lineNumbers) ? visible.lineNumbers : null;
    const start = Number.isInteger(visible.startLine) ? visible.startLine : null;
    const lineAt = (i) => (numbers ? numbers[i] : start != null && !details.summary ? start + i : null);
    const digits = String(details.totalLines || numbers?.at(-1) || start || 1).length;
    const linePrefix = (i) => {
      const n = lineAt(i);
      if (details.rowPrefixes || !Number.isInteger(n)) return "";
      return String(n).padStart(digits) + "  ";
    };
    put(visible.text, "#d0dbe7", linePrefix);
    displayed = true;
  } else if (!read) {
    const diff = details.diff;
    if (hasText(diff)) {
      put(diff, (line) =>
        line.startsWith("+") ? green : line.startsWith("-") ? red : line.startsWith("@@") ? blue : "#c6ced8"
      );
      displayed = true;
    } else if (typeof details.oldText === "string" && typeof details.newText === "string") {
      const left = details.oldText.split("\n"),
        right = details.newText.split("\n");
      let from = 0,
        tail = 0;
      while (from < left.length && from < right.length && left[from] === right[from]) from++;
      while (
        tail < left.length - from &&
        tail < right.length - from &&
        left[left.length - tail - 1] === right[right.length - tail - 1]
      )
        tail++;
      if (from < left.length || from < right.length) {
        put("@@ " + (from + 1) + " @@", blue);
        for (const line of left.slice(from, left.length - tail)) put("- " + line, red);
        for (const line of right.slice(from, right.length - tail)) put("+ " + line, green);
        displayed = true;
      }
    }
  }
  if (!displayed && parts.length) {
    messages();
    displayed = true;
  }
  if (!displayed) {
    const media = result?.content?.[0]?.type;
    const note = !entry.done
      ? en
        ? "Running…"
        : "执行中…"
      : media && media !== "text"
        ? en
          ? "Non-text result · Ctrl+O"
          : "非文本结果 · Ctrl+O"
        : en
          ? "No recorded text · Ctrl+O"
          : "没有保存文本结果 · Ctrl+O";
    put(note, muted);
  }
  if (!read && !hasText(details.diff) && typeof details.newText !== "string" && hasText(a.input)) {
    put(en ? "── Requested edit" : "── 编辑请求", blue);
    put(a.input, "#c6ced8");
  }
  const { input, ...other } = a;
  const args = read ? a : other;
  if (Object.keys(args).length) {
    put(en ? "── Parameters" : "── 参数", muted);
    put(JSON.stringify(args, null, 2), muted);
  }
}

function mcpDetail(entry, put, en) {
  const args = entry.args ?? {};
  const fields = Object.entries(args);
  put((en ? "── Parameters" : "── 参数") + " · " + fields.length, blue);
  if (!fields.length) put(en ? "(none)" : "（无参数）", muted);
  // Preserve JSON types, including false, 0 and null. Never flatten nested
  // keys into paths that could be confused with a literal key containing dots.
  let budget = 10000;
  function field(name, value, depth) {
    const indent = "  ".repeat(depth);
    const label = indent + (name ? formatText(name).replaceAll("\n", "\\n") : '""');
    if (--budget < 0 || depth > 24) {
      put(label + "  … Ctrl+O", amber);
      return;
    }
    if (value !== null && typeof value === "object") {
      const list = Array.isArray(value);
      const keys = Object.keys(value);
      put(label + (list ? "  [" + keys.length + "]" : keys.length ? "" : "  {}"), "key");
      for (const k of keys) {
        field(list ? "[" + k + "]" : k, value[k], depth + 1);
        if (budget < 0) break;
      }
    } else if (typeof value === "string" && value.includes("\n")) {
      put(label, "key");
      put(value, "text", () => indent + "  ");
    } else {
      put(label + "  " + JSON.stringify(value), typeof value === "string" ? "text" : amber, undefined, label);
    }
  }
  for (const [name, value] of fields) {
    field(name, value, 0);
    if (budget < 0) break;
  }
  put(
    entry.error ? (en ? "── Error" : "── 错误") : en ? "── Result" : "── 返回结果",
    entry.error ? red : blue
  );
  const d = entry.result?.details;
  const parts = textParts(entry.result);
  if (!parts.length && d?.rawContent) parts.push(...textParts({ content: d.rawContent }));
  if (!parts.length && d?.structuredContent != null) parts.push(JSON.stringify(d.structuredContent, null, 2));
  for (let part of parts) {
    if (part.length < 65536 && /^\s*[\[{]/.test(part) && !/\d{16}/.test(part)) {
      try {
        part = JSON.stringify(JSON.parse(part), null, 2);
      } catch {}
    }
    put(part, entry.error ? red : "text");
  }
  const media = Array.isArray(entry.result?.content)
    ? entry.result.content.filter((p) => p?.type && p.type !== "text")
    : [];
  for (const p of media) put("[" + clean(p.type, 24) + "] · Ctrl+O", muted);
  if (!parts.length && !media.length)
    put(entry.done ? (en ? "(no text output)" : "（无文本输出）") : en ? "Running…" : "执行中…", muted);
}

function writeDetail(entry, put, en, startOutput) {
  const d = entry.result?.details;
  const diff = entry.writeDiff;
  if (!entry.error && diff) {
    for (const h of diff.hunks) {
      // Keep shifted line numbers on their respective sides of a hunk.
      for (let i = 0; i < h.old.length; i++)
        if (!put("-" + (h.start + i + 1) + "|" + h.old[i].replace(/^\uFEFF|\r$/g, ""), red)) return;
      for (let i = 0; i < h.fresh.length; i++)
        if (!put("+" + (h.next + i + 1) + "|" + h.fresh[i].replace(/^\uFEFF|\r$/g, ""), green)) return;
    }
    if (diff.eol)
      put(
        diff.eol > 0
          ? en
            ? "+ Final newline"
            : "+ 文件末尾换行"
          : en
            ? "- Final newline"
            : "- 文件末尾换行",
        diff.eol > 0 ? green : red
      );
    if (diff.clipped) put(en ? "… (truncated)" : "…（已截断）", muted);
    else if (diff.created && !diff.added) put(en ? "(empty file)" : "（空文件）", muted);
    return;
  }
  if (
    !entry.error &&
    (hasText(d?.diff) || (typeof d?.oldText === "string" && typeof d?.newText === "string"))
  ) {
    fileDetail({ ...entry, args: {} }, put, en);
    return;
  }
  const parts = textParts(entry.result);
  if (entry.error) for (const p of parts) put(p, red);
  put(
    entry.done && !entry.error
      ? en
        ? "── Write content · diff unavailable"
        : "── 写入内容 · 无差异记录"
      : en
        ? "── Requested write"
        : "── 写入请求",
    muted
  );
  put(entry.args?.content ?? "", "text");
  if (!entry.error && parts.length) {
    startOutput();
    for (const p of parts) put(p, "text");
  }
}

const shellTools = new Set(["bash", "shell", "exec", "powershell"]);
// Tokenize one sanitized logical line. Split the colors at the existing wrap
// boundaries so an argument never becomes a command halfway through a word.
function shellRows(parts) {
  const text = parts.join("");
  const token = /\s+|"(?:\\.|[^"\\])*"?|'[^']*'?|[|&;]+|\d*[<>]+(?:&\d+)?|[^\s"'|&;<>]+/gu;
  let head = true,
    pos = 0,
    ink;
  return parts.map((part) => {
    const row = [];
    const end = pos + part.length;
    while (pos < end) {
      if (pos === token.lastIndex) {
        const word = token.exec(text)[0];
        ink = "#dce5ef";
        if (/^[|&;]/.test(word)) {
          ink = muted;
          head = true;
        } else if (word === "$" || /^\d*[<>]/.test(word)) ink = muted;
        else if (!/^\s/.test(word)) {
          if (/^["']/.test(word)) ink = green;
          else if (head) ink = blue;
          else if (/^-\S/.test(word)) ink = amber;
          head = false;
        }
      }
      const stop = Math.min(end, token.lastIndex);
      row.push(span(text.slice(pos, stop), ink));
      pos = stop;
    }
    return row;
  });
}

function detailLines(entry, width, en) {
  if (entry.cache?.width === width) return entry.cache.lines;
  const lines = [];
  const plain = [];
  let outputStart = Infinity;
  const startOutput = () => { outputStart = lines.length; };
  let remaining = 1024 * 1024;
  function put(raw, color, prefix, label?) {
    if (remaining <= 0) return;
    const s = formatText(String(raw).slice(0, remaining));
    remaining -= String(raw).length;
    let lineIndex = 0;
    for (const line of s.split("\n")) {
      const lead = prefix?.(lineIndex++) ?? "";
      const ink = typeof color === "function" ? color(line) : color;
      const wrapped = wrapLine(lead + line, width);
      const available = 30000 - lines.length;
      // Copy the visible detail across pages, without soft wraps, card
      // borders or ANSI styling. Never include data beyond the preview.
      const shown = wrapped.length > available ? wrapped.slice(0, available) : wrapped;
      if (shown.length) plain.push(shown.join(""));
      if (ink === "shell" && line.length && line.length <= 8192) {
        for (const row of shellRows(shown)) lines.push(row);
      } else {
        for (const part of shown) {
          if (label && part.startsWith(label)) {
            lines.push([span(label, "key"), span(part.slice(label.length), ink)]);
            label = undefined;
          } else lines.push(span(part || " ", ink === "shell" ? "#dce5ef" : ink));
        }
      }
      if (shown.length !== wrapped.length) {
        remaining = 0;
        return;
      }
    }
    return true;
  }
  if (entry.card) entry.card.detail(put);
  else if (entry.name === "read" || entry.name === "edit") fileDetail(entry, put, en);
  else if (entry.name === "write") writeDetail(entry, put, en, startOutput);
  else if (isMcp(entry.name)) mcpDetail(entry, put, en);
  else {
    const a = entry.args ?? {};
    const input = a.command ?? a.cmd ?? a.code ?? a.script;
    if (input != null) {
      const command = Array.isArray(input) ? input.join(" ") : input;
      put("$ " + command, shellTools.has(entry.name) ? "shell" : "#dce5ef");
    } else {
      put(JSON.stringify(a, null, 2) ?? entry.what, "#dce5ef");
    }
    const result = entry.result;
    const diff = result?.details?.diff;
    if (typeof diff === "string" && diff) {
      put(en ? "── Changes" : "── 改动", blue);
      put(diff, "#c5dece");
    }
    startOutput();
    const parts = Array.isArray(result?.content)
      ? result.content
      : typeof result?.text === "string"
        ? [{ type: "text", text: result.text }]
        : [];
    if (parts.length) {
      for (const p of parts) {
        const body =
          typeof p === "string"
            ? p
            : p?.type === "text"
              ? p.text
              : "[" + (clean(p?.type, 24) || "media") + "]";
        if (body) put(body, entry.error ? red : "#c6ced8");
      }
    } else
      put(entry.done ? (en ? "(no text output)" : "（无文本输出）") : en ? "Running…" : "执行中…", muted);
  }
  if (remaining <= 0)
    lines.push(span(en ? "… Ctrl+O for the native card" : "… 按 Ctrl+O 查看原生详情", amber));
  entry.cache = { width, lines, plain, outputStart, clipped: remaining <= 0 };
  return lines;
}

function paintDetails(rows, entry, ref, en) {
  const width = Math.max(8, (process.stdout.columns || 80) - 14);
  const limit = Math.max(3, Math.min(10, Math.floor((process.stdout.rows || 26) / 3)));
  const lines = detailLines(entry, width, en);
  entry.limit = limit;
  entry.offset = Math.max(0, Math.min(entry.offset || 0, Math.max(0, lines.length - limit)));
  const last = Math.min(lines.length, entry.offset + limit);
  let title = entry.name === "bash" ? "Shell" : entry.name;
  const details = entry.result?.details;
  if (isMcp(entry.name)) title = "MCP · " + mcpName(entry);
  else if (entry.name === "write" && entry.writeDiff)
    title += entry.writeDiff.created ? (en ? " · Created" : " · 新建") : en ? " · Changes" : " · 改动";
  else if (entry.name === "read") {
    if (details?.summary) title += en ? " · summary" : " · 摘要";
    if (details?.truncation?.truncated) title += en ? " · clipped" : " · 已截断";
    if (details?.isDirectory) title += en ? " · directory" : " · 目录";
  } else if (entry.name === "edit" && hasText(details?.diff)) {
    title += en ? " · Changes" : " · 改动";
  }
  const duration =
    entry.ms === undefined
      ? ""
      : "  ·  " +
        (entry.ms < 1000 ? Math.max(1, Math.round(entry.ms)) + " ms" : (entry.ms / 1000).toFixed(1) + " s");
  rows.push([span("    ╭─ " + clean(title) + duration, blue)]);
  for (let i = entry.offset; i < last; i++) {
    const line = lines[i];
    const rail = i >= entry.cache.outputStart ? blue : muted;
    rows.push([span("    │ ", rail), ...(Array.isArray(line) ? line : [line])]);
  }
  const status = entry.card ? (en ? "Collapse" : "收起") : entry.error
    ? en
      ? "✗ Failed"
      : "✗ 失败"
    : entry.done
      ? en
        ? "✓ Done"
        : "✓ 成功"
      : en
        ? "· Running"
        : "· 执行中";
  const footer = [
    span("    ╰─ #" + ref + "  ", muted),
    span(status, entry.card ? blue : entry.error ? red : entry.done ? green : amber),
  ];
  if (lines.length > limit) {
    footer.push(span("  " + (entry.offset + 1) + "–" + last + "/" + lines.length + "  ", muted));
    const preview = entry.cache.clipped || entry.writeDiff?.clipped || details?.truncation?.truncated;
    const label =
      entry.copyStatus || (preview ? (en ? "Copy preview" : "复制预览") : en ? "Copy all" : "复制全部");
    const action = span(label, entry.copyStatus ? (entry.copyFailed ? red : green) : blue);
    if (width < 46) footer.push(action, span("   ", muted));
    footer.push(span(en ? "‹ Prev" : "‹ 上页", entry.offset > 0 ? blue : muted));
    footer.push(span(en ? "    Next ›" : "    下页 ›", last < lines.length ? blue : muted));
    if (width >= 46) footer.push(span("   ", muted), action);
    if (width >= 67) footer.push(span("   PgUp / PgDn", muted));
  }
  rows.push(footer);
}
function diffLabel(spans, entry) {
  const d = entry.writeDiff;
  if (!d) return;
  if (d.created) spans.push(span(entry.en ? "  Created" : "  新建", muted));
  if (d.clipped) spans.push(span(entry.en ? "  preview" : "  预览", amber));
  else if (d.added || d.created) spans.push(span("  +" + d.added, green));
  if (d.removed) spans.push(span("  -" + d.removed, red));
  if (!d.added && !d.removed && d.eol)
    spans.push(span(d.eol > 0 ? "  +EOL" : "  -EOL", d.eol > 0 ? green : red));
}

function itemRow(entry, ref) {
  const glyph = entry.error ? "×" : entry.done ? "✓" : "·";
  const c = entry.error ? red : entry.done ? green : amber;
  const spans = [
    span((entry.open ? "▾ #" : "▸ #") + ref + "  ", blue),
    span(glyph + " ", c),
    span((isMcp(entry.name) ? "MCP" : entry.name) + "  ", muted),
    span(isMcp(entry.name) ? mcpName(entry) : entry.what, "#d7e1ed"),
  ];
  if (isMcp(entry.name))
    spans.push(span("  " + Object.keys(entry.args ?? {}).length + (entry.en ? " params" : " 个参数"), muted));
  if (entry.writeDiff) diffLabel(spans, entry);
  else if (entry.name === "write" && typeof entry.args?.content === "string") {
    const count = entry.args.content.length
      ? entry.args.content.split("\n").length - (entry.args.content.endsWith("\n") ? 1 : 0)
      : 0;
    spans.push(span("  " + count + (entry.en ? " lines" : " 行"), muted));
  }
  return spans;
}
const muted = "#8b99ab",
  blue = "#84baf1",
  green = "#83cda2",
  red = "#f28580",
  amber = "#f0bb6b";
// The terminal presenter uses semantic roles. Wire clients may also
// honor the explicit RGB foreground.
const roles = new Map([
  [red, "error"],
  [green, "success"],
  [blue, "accent"],
  [amber, "warning"],
  [muted, "muted"],
  ["key", "accent"],
]);
const span = (t, fg) => ({ t, fg: fg.startsWith("#") ? fg : undefined, s: roles.get(fg) });

// OMP records bash/eval file effects on the parent result, not as toolCall
// messages. A write here specifically means the file did not exist before.
function recordedCreation(content) {
  const clipped = content.endsWith("\n… (truncated)");
  const fresh = content.split("\n");
  if (clipped || fresh.at(-1) === "") fresh.pop();
  return {
    created: true,
    clipped,
    added: fresh.length,
    removed: 0,
    hunks: [{ start: 0, next: 0, old: [], fresh }],
  };
}

async function copyDetailText(text) {
  const { copyToClipboard } = await import("@oh-my-pi/pi-natives/clipboard");
  await copyToClipboard(text);
}

export function installFolds(pi, lang = process.env.OMP_TABS_LANG, copyText = copyDetailText) {
  const en = lang === "en";
  const category = (name) => {
    if (isMcp(name)) return "MCP";
    const key = families.get(name);
    return en
      ? { 终端: "Shell", 搜索: "Search", 读取: "Read", 执行: "Run", 写入: "Write", 编辑: "Edit" }[key]
      : key;
  };
  const calls = new Map(),
    records = new Map(),
    todoErrors = new Set(),
    groups = new Map(),
    notices = new Map(),
    fileCards = new Set(),
    // Calls that started before their reply's message_end confirmed them.
    early = new Set(),
    noticeKeys = new WeakMap();
  let last,
    serial = 0,
    noticeSerial = 0,
    run = 0,
    owner,
    timer;
  const dirty = new Set();
  const owns = (group) => (typeof group.seq === "number" ? groups : notices).get(group.seq) === group;
  let pending = new Set(),
    claimed = new Set(),
    writeTimer,
    tools;
  function queueWrite(item, delay = 35) {
    if (
      !isFileWrite(item) ||
      item.error ||
      item.writeDiff ||
      !owner?.sessionManager.getArtifactsDir ||
      hasText(item.result?.details?.diff) ||
      typeof item.args?.content !== "string"
    )
      return;
    pending.add(item);
    writeTimer ??= setTimeout(async () => {
      writeTimer = undefined;
      const batch = pending,
        session = owner;
      pending = new Set();
      const sm = session.sessionManager;
      try {
        const found = await readWriteDiffs(
          sm.getArtifactsDir(),
          sm.getCwd?.() || process.cwd(),
          session.agent.id,
          batch,
          claimed
        );
        for (const entry of batch) {
          // A replay may have reset the call while this lookup was running.
          if (calls.get(entry.id) !== entry || !entry.done || entry.error || entry.writeDiff) continue;
          if (found.has(entry)) {
            entry.writeDiff = found.get(entry);
            entry.cache = undefined;
            entry.offset = 0;
            refresh(entry.group);
          } else if (Date.now() - entry.at < 3000 && (entry.retries ?? 0) < 3) {
            // OMP queues journal writes; a result may precede its blob.
            entry.retries = (entry.retries ?? 0) + 1;
            queueWrite(entry, 100 * entry.retries ** 2);
          }
        }
      } catch {
        /* Keep the plain write card when storage is unavailable. */
      }
    }, delay);
    writeTimer.unref?.();
  }
  function refresh(group) {
    if (!owner || !group?.items.length) return;
    dirty.add(group);
    timer ??= setTimeout(() => {
      timer = undefined;
      const ids = [];
      for (const g of dirty)
        for (const item of g.items) {
          ids.push(item.id);
          if (item.hasFileCards) ids.push(item.id + ":changes");
        }
      dirty.clear();
      if (ids.length) owner?.ui.refreshTranscript(ids);
    }, 20);
  }
  // End a run at a settled file change. Calls already issued together keep
  // their original slots even if they finish out of order.
  function endsRun(tail) {
    return !!tail?.done && (isFileWrite(tail) || tail.name === "edit" || !!tail.result?.details?.changesOmitted);
  }
  function add(id, name, args, started = false) {
    if (!id || !supported(name)) {
      last = undefined;
      return;
    }
    if (calls.has(id)) return;
    // A change that settled while its own reply still streamed does not end
    // the run: the restored transcript reads the whole reply before any result.
    const tail = last?.items.at(-1);
    if (endsRun(tail) && !early.has(tail.owner ?? tail)) last = undefined;
    if (!last) {
      last = { seq: ++serial, items: [], open: false };
      groups.set(last.seq, last);
    }
    const item = {
      id,
      name,
      args,
      en,
      what: what(name, args),
      group: last,
      done: false,
      error: false,
      open: false,
      offset: 0,
    };
    if (isMcp(name)) {
      tools ??= new Map(
        (pi.getAllTools?.() ?? [])
          .filter((t) => t.mcpServerName)
          .map(({ name, mcpServerName, mcpToolName }) => [name, { mcpServerName, mcpToolName }])
      );
      item.info = tools.get(name);
    }
    if (last.items.length === 1 && last.items[0].open) last.open = true;
    last.items.push(item);
    calls.set(id, item);
    if (started) early.add(item);
    refresh(last);
  }

  // Move an item, and everything after it in its run, into a new run. Only
  // the newest run may be split, so no group number ever changes.
  function splitAt(item) {
    const group = item.group,
      at = group.items.indexOf(item);
    if (at <= 0 || group.seq !== serial) return;
    const moved = group.items.splice(at);
    last = { seq: ++serial, items: moved, open: false };
    groups.set(last.seq, last);
    for (const entry of moved) entry.group = last;
    refresh(group);
    refresh(last);
  }

  // /retry and --restore run a failed batch again under the same call ids.
  // OMP replaces the old card with a new one at the bottom, so the call
  // leaves its old run unless it already starts the newest one.
  function replay(item) {
    const old = item.group;
    if (item.hasFileCards) {
      old.items.splice(old.items.indexOf(item) + 1, old.items.filter((x) => x.owner === item).length);
      item.hasFileCards = false;
    }
    pending.delete(item);
    Object.assign(item, {
      done: false,
      error: false,
      result: undefined,
      ms: undefined,
      at: undefined,
      retries: 0,
      writeDiff: undefined,
      cache: undefined,
      offset: 0,
      copyStatus: undefined,
    });
    if (last === old || (!last && old.seq === serial && old.items[0] === item)) {
      last = old;
      refresh(old);
      return;
    }
    old.items.splice(old.items.indexOf(item), 1);
    refresh(old);
    if (last?.seq === serial) {
      if (last.items.length === 1 && last.items[0].open) last.open = true;
      last.items.push(item);
    } else {
      last = { seq: ++serial, items: [item], open: false };
      groups.set(last.seq, last);
    }
    item.group = last;
    refresh(last);
  }

  function placeFileCards(item) {
    if (item.hasFileCards || (item.name !== "bash" && item.name !== "eval")) return;
    const changes = item.result?.details?.changes;
    if (!Array.isArray(changes) || !changes.length) return;
    const group = item.group;
    const cards = [];
    for (const [index, change] of changes.entries()) {
      const name = change?.tool,
        args = change?.args;
      if ((name !== "write" && name !== "edit") || !args || typeof args !== "object" || Array.isArray(args))
        continue;
      const id = item.id + ":change:" + index;
      const card = {
        id,
        owner: item,
        name,
        args,
        en,
        group,
        what: what(name, args),
        done: true,
        error: false,
        open: false,
        offset: 0,
        result: { content: [], details: change.inner },
        writeDiff:
          name === "write" && typeof args.content === "string" ? recordedCreation(args.content) : undefined,
      };
      cards.push(card);
      fileCards.add(id);
    }
    if (!cards.length) return;
    // The native transcript emits either individual :change:N blocks or
    // a single :changes block. Suppress only copies we already represent.
    item.hasFileCards = true;
    fileCards.add(item.id + ":changes");
    if (group.items.length === 1 && item.open) group.open = true;
    group.items.splice(group.items.indexOf(item) + 1, 0, ...cards);
    refresh(group);
  }

  function finish(id, result, failed, at = Date.now()) {
    const item = calls.get(id);
    if (!item) return;
    if (item.start !== undefined && !item.done) item.ms = Math.max(0, performance.now() - item.start);
    item.done = true;
    item.result = mergeResult(item.result, result);
    item.error = !!failed || !!item.result?.details?.isError;
    item.at = at;
    placeFileCards(item);
    if (item.error) item.writeDiff = undefined;
    queueWrite(item);
    if (
      item.name === "edit" &&
      (!item.what || item.what === "edit" || item.what === clean(item.args?.intent)) &&
      hasText(item.result?.details?.path)
    )
      item.what = clean(item.result.details.path);
    item.cache = undefined;
    refresh(item.group);
  }
  // Start a run at this reply. Tools that started before the reply ended may
  // already have joined the previous run; move them out while that run is
  // still the newest, so no group number changes.
  function startRun(m) {
    const first = m.content.find((part) => part.type === "toolCall" && calls.has(part.id));
    if (!first) {
      last = undefined;
      return;
    }
    splitAt(calls.get(first.id));
  }
  function message(m) {
    if (!m) return;
    if (m.role === "toolResult") {
      finish(m.toolCallId, m, m.isError, m.timestamp);
      return;
    }
    if (m.role !== "assistant" || !Array.isArray(m.content)) {
      // OMP draws nothing for a hidden custom message (a mid-run reminder,
      // an injected rule), live or restored, so it never separates commands.
      if ((m.role === "custom" || m.role === "hookMessage") && !m.display) return;
      last = undefined;
      return;
    }
    if (requestNoted(m)) startRun(m);
    // Calls that started while this reply streamed were placed before its
    // text was known. Apply the boundaries the restored transcript applies.
    let split = false;
    for (const part of m.content) {
      if (part.type === "text" && part.text?.trim()) {
        last = undefined;
        split = true;
      }
      if (part.type !== "toolCall") continue;
      const placed = calls.get(part.id);
      if (placed && early.has(placed)) {
        const items = placed.group.items,
          prev = items[items.indexOf(placed) - 1];
        if (split || (prev && !early.has(prev.owner ?? prev) && endsRun(prev))) splitAt(placed);
        last = placed.group;
        split = false;
      } else {
        add(part.id, part.name, part.arguments);
        split = !last;
      }
    }
    early.clear();
  }
  function clearCommands() {
    clearTimeout(writeTimer);
    pending.clear();
    claimed = new Set();
    tools = writeTimer = undefined;
    for (const g of dirty) if (typeof g.seq === "number") dirty.delete(g);
    calls.clear();
    early.clear();
    fileCards.clear();
    groups.clear();
    serial = 0;
    last = undefined;
  }
  function clearNotices() {
    const shown = [...records.values()];
    for (const item of shown) dirty.delete(item.group);
    records.clear();
    notices.clear();
    todoErrors.clear();
    noticeSerial = 0;
    return shown;
  }
  function load(ctx, keepNotices = false) {
    clearCommands();
    const shown = keepNotices ? [] : clearNotices();
    owner = ctx;
    // Rebuild on /resume and /chats, including old sessions made before
    // this extension. No session files or model-visible messages are edited.
    for (const entry of ctx.sessionManager.getBranch()) {
      if (entry.type === "message") message(entry.message);
      else if (entry.type === "custom_message" && entry.display) last = undefined;
    }
    last = undefined;
    // Ask again for any row still showing a forgotten notice, so its number
    // never names a different notice.
    refresh({ items: shown });
  }
  function on(name, fn) {
    pi.on(name, (ev, ctx) => {
      if (ctx.mode === "tui" && ctx.agent.kind === "main") fn(ev, ctx);
    });
  }
  // /resume, /new and /clear draw the transcript again. A rewind or fork
  // can keep earlier rows on screen without asking for them again, so their
  // notices keep their numbers and state.
  for (const event of ["session_switch", "session_clear"]) on(event, (_ev, ctx) => load(ctx));
  for (const event of ["session_tree", "session_branch"]) on(event, (_ev, ctx) => load(ctx, true));
  let restoreWarnings;
  on("session_start", async (_ev, ctx) => {
    load(ctx);
    restoreWarnings ??= await foldTodoWarnings(todoErrors);
  });
  on("session_shutdown", () => {
    restoreWarnings?.();
    restoreWarnings = undefined;
    clearCommands();
    clearNotices();
    clearTimeout(timer);
    timer = undefined;
    dirty.clear();
    owner = undefined;
  });
  on("agent_start", () => {
    run++;
    last = undefined;
    early.clear();
  });
  on("message_end", (ev) => message(ev.message));
  on("tool_execution_start", (ev) => {
    const known = calls.get(ev.toolCallId);
    if (known?.done && known.run !== run) replay(known);
    add(ev.toolCallId, ev.toolName, ev.args, true);
    const entry = calls.get(ev.toolCallId);
    if (entry) {
      entry.start = performance.now();
      entry.run = run;
      if (isMcp(entry.name) && ev.args) {
        entry.args = ev.args;
        entry.cache = undefined;
        refresh(entry.group);
      }
    }
  });
  on("tool_execution_end", (ev) => finish(ev.toolCallId, ev.result, ev.isError));
  on("agent_end", () => {
    last = undefined;
    early.clear();
  });
  for (const event of ["ttsr_triggered", "todo_reminder"]) on(event, () => { last = undefined; });

  // Message ids are millisecond timestamps and can collide, and OMP rebuilds
  // custom messages as new objects (after a compaction or a settings change).
  // Key a message by its id, type and content so a rebuilt row keeps its
  // number and state. refreshTranscript still needs the native id.
  function noticeKey(block) {
    if (block.type !== "message") return block.type + ":" + block.id;
    const m = block.message;
    let key = noticeKeys.get(m);
    if (key === undefined) {
      let body;
      try {
        body = JSON.stringify([m.content, m.details]);
      } catch {
        body = textParts(m).join("\n");
      }
      key = ["message", block.id, m.customType, Bun.hash(body ?? "").toString(36)].join(":");
      noticeKeys.set(m, key);
    }
    return key;
  }

  pi.registerTranscriptPresenter((block) => {
    const card = recordCard(block, en);
    if (card && block.id) {
      if (card.todoError) todoErrors.add(card.todoError);
      const key = noticeKey(block);
      let item = records.get(key);
      if (!item) {
        // Notices can arrive before their triggering command settles. They
        // must not renumber commands in the live or restored transcript.
        const group = { seq: "N" + ++noticeSerial, items: [], open: false };
        item = { id: block.id, group, offset: 0, open: false };
        group.items.push(item);
        notices.set(group.seq, group);
        records.set(key, item);
      }
      // OMP can merge later rule hits into an already displayed notice.
      const source = block.event ?? block.result ?? block.message;
      if (source !== item.source || card.summary !== item.card?.summary || card.ink !== item.card?.ink)
        item.cache = undefined;
      Object.assign(item, { source, card, name: card.name });
      const ref = item.group.seq;
      const glyph = card.ink === red ? "×" : card.ink === amber ? "⚠" : card.ink === green ? "✓" : "·";
      const label = [
        span((item.open ? "▾ #" : "▸ #") + ref + "  ", muted),
        span(glyph + " " + card.name, card.ink),
        span("  " + clean(card.summary), "#d7e1ed"),
      ];
      if (!item.open) return { compact: { label } };
      const rows = [];
      paintDetails(rows, item, ref, en);
      return { compact: { label, rows } };
    }
    if (block.type !== "toolCall") return;
    if (fileCards.has(block.id) && !calls.has(block.id)) return "hidden";
    if (!supported(block.toolName)) return;
    const item = calls.get(block.id),
      g = item?.group;
    if (!g) return "compact";
    if (block.result && !block.isPartial && (!item.done || !item.result)) {
      item.result = mergeResult(item.result, block.result);
      item.done = true;
      item.error = !!block.isError || !!item.result?.details?.isError;
      placeFileCards(item);
      item.cache = undefined;
    }
    if (g.items.length === 1) {
      const ref = g.seq + ".1",
        rows = [];
      if (item.open) paintDetails(rows, item, ref, en);
      const label = itemRow(item, ref);
      return { compact: item.open ? { label, rows } : { label } };
    }
    if (g.items[0] !== item) return "hidden";
    const counts = new Map();
    let failed = 0,
      running = 0;
    for (const entry of g.items) {
      const k = category(entry.name);
      counts.set(k, (counts.get(k) ?? 0) + 1);
      if (entry.error) failed++;
      if (!entry.done) running++;
    }
    const files = g.items.filter((x) => x.name === "edit" || isFileWrite(x));
    const unit =
      files.length || counts.has("MCP") ? (en ? " actions" : " 项操作") : en ? " commands" : " 条命令";
    const label = [
      span((g.open ? "▾ " : "▸ ") + g.items.length + unit, blue),
      span("  #" + g.seq + "  ", muted),
    ];
    if (failed) label.push(span(failed + (en ? " failed  " : " 条失败  "), red));
    if (running) label.push(span(running + (en ? " running  " : " 条运行中  "), amber));
    if (files.length === 1) {
      label.push(span(clean(files[0].what, 34), "#d7e1ed"));
      diffLabel(label, files[0]);
      label.push(span("  ", muted));
    }
    if (counts.size === 1) label.push(span(category(item.name), muted));
    else label.push(span([...counts].map(([k, n]) => k + " " + n).join(" · "), muted));
    if (!g.open) return { compact: { label } };
    const rows = [];
    for (const [index, entry] of g.items.entries()) {
      const ref = g.seq + "." + (index + 1);
      rows.push([span("  ", muted), ...itemRow(entry, ref)]);
      if (entry.open) paintDetails(rows, entry, ref, en);
    }
    return { compact: { label, rows } };
  });
  const copyDetail = async (entry) => {
    if (!entry.cache || entry.copyStatus || entry.cache.lines.length <= entry.limit) return;
    const text = entry.cache.plain.join(process.platform === "win32" ? "\r\n" : "\n");
    if (!text.trim()) return;
    entry.copyStatus = en ? "Copying…" : "复制中…";
    entry.copyFailed = false;
    try {
      await copyText(text);
      entry.copyStatus = en ? "Copied" : "已复制";
    } catch {
      entry.copyStatus = en ? "Retry copy" : "复制失败";
      entry.copyFailed = true;
    }
    if (!owns(entry.group)) return;
    refresh(entry.group);
    setTimeout(() => {
      entry.copyStatus = undefined;
      if (owns(entry.group) && entry.open) refresh(entry.group);
    }, 1300).unref?.();
  };
  const toggle = (code) => {
    const match = /^(N?[1-9]\d{0,8})(?:\.([1-9]\d{0,8}))?(?::(up|down|prev|next|copy))?$/.exec(String(code));
    if (!match) return;
    const notice = match[1].startsWith("N");
    if (notice && match[2]) return;
    const group = notice ? notices.get(match[1]) : groups.get(Number(match[1]));
    if (!group) return;
    if (!notice && !match[2]) {
      if (match[3]) return;
      if (group.items.length < 2) return;
      group.open = !group.open;
      if (!group.open) for (const item of group.items) item.cache = undefined;
    } else {
      const entry = group.items[notice ? 0 : Number(match[2]) - 1];
      if (!entry || (group.items.length > 1 && !group.open)) return;
      const action = match[3];
      if (action) {
        if (!entry.open) return;
        if (action === "copy") return copyDetail(entry);
        const delta = action === "prev" || action === "next" ? entry.limit || 6 : 3;
        entry.offset += action === "up" || action === "prev" ? -delta : delta;
      } else {
        entry.open = !entry.open;
        if (!entry.open) {
          entry.offset = 0;
          entry.cache = undefined;
        }
      }
    }
    refresh(group);
  };
  let size = "";
  toggle.resize = () => {
    const next = process.stdout.columns + "x" + process.stdout.rows;
    if (size === next) return;
    size = next;
    for (const g of [...groups.values(), ...notices.values()])
      if ((g.open || g.items.length === 1) && g.items.some((x) => x.open)) refresh(g);
  };
  return toggle;
}
