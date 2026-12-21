// Display only: events reference OMP's records. Closing a detail clears
// its wrapped text cache. Neither session data nor tool execution changes.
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

function detailLines(entry, width, en) {
  if (entry.cache?.width === width) return entry.cache.lines;
  const lines = [];
  let remaining = 1024 * 1024;
  function put(raw, color) {
    if (remaining <= 0) return;
    const s = formatText(String(raw).slice(0, remaining));
    remaining -= String(raw).length;
    for (const line of s.split("\n")) {
      for (const part of wrapLine(line, width)) {
        if (lines.length >= 30000) {
          remaining = 0;
          return;
        }
        lines.push(span(part || " ", color));
      }
    }
  }
  const a = entry.args ?? {};
  const input = a.command ?? a.cmd ?? a.code ?? a.script;
  if (input != null) {
    put("$ " + (Array.isArray(input) ? input.join(" ") : input), "#dce5ef");
  } else if (entry.name === "write" && typeof a.content === "string") {
    put(a.path || entry.what, blue);
    put(a.content, "#dce5ef");
  } else {
    put(JSON.stringify(a, null, 2) ?? entry.what, "#dce5ef");
  }
  const result = entry.result;
  const diff = result?.details?.diff;
  if (typeof diff === "string" && diff) {
    put(en ? "── Changes" : "── 改动", blue);
    put(diff, "#c5dece");
  }
  put(en ? "── Output" : "── 输出", blue);
  const parts = Array.isArray(result?.content)
    ? result.content
    : typeof result?.text === "string"
      ? [{ type: "text", text: result.text }]
      : [];
  if (parts.length) {
    for (const p of parts) {
      const body =
        typeof p === "string" ? p : p?.type === "text" ? p.text : "[" + (clean(p?.type, 24) || "media") + "]";
      if (body) put(body, entry.error ? red : "#c6ced8");
    }
  } else put(entry.done ? (en ? "(no text output)" : "（无文本输出）") : en ? "Running…" : "执行中…", muted);
  if (remaining <= 0)
    lines.push(span(en ? "… Ctrl+O for the native card" : "… 按 Ctrl+O 查看原生详情", amber));
  entry.cache = { width, lines };
  return lines;
}

function paintDetails(rows, entry, ref, en) {
  const width = Math.max(8, (process.stdout.columns || 80) - 14);
  const limit = Math.max(3, Math.min(10, Math.floor((process.stdout.rows || 26) / 3)));
  const lines = detailLines(entry, width, en);
  entry.limit = limit;
  entry.offset = Math.max(0, Math.min(entry.offset || 0, Math.max(0, lines.length - limit)));
  const last = Math.min(lines.length, entry.offset + limit);
  const title = entry.name === "bash" ? "Shell" : entry.name;
  const duration =
    entry.ms === undefined
      ? ""
      : "  ·  " +
        (entry.ms < 1000 ? Math.max(1, Math.round(entry.ms)) + " ms" : (entry.ms / 1000).toFixed(1) + " s");
  rows.push([span("    ╭─ " + clean(title) + duration, blue)]);
  for (const line of lines.slice(entry.offset, last)) rows.push([span("    │ ", muted), line]);
  const status = entry.error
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
    span(status, entry.error ? red : entry.done ? green : amber),
  ];
  if (lines.length > limit) {
    footer.push(span("  " + (entry.offset + 1) + "–" + last + "/" + lines.length + "  ", muted));
    footer.push(span(en ? "‹ Prev" : "‹ 上页", entry.offset > 0 ? blue : muted));
    footer.push(span(en ? "    Next ›" : "    下页 ›", last < lines.length ? blue : muted));
  }
  rows.push(footer);
}
function itemRow(entry, ref) {
  const glyph = entry.error ? "×" : entry.done ? "✓" : "·";
  const c = entry.error ? red : entry.done ? green : amber;
  const spans = [
    span((entry.open ? "▾ #" : "▸ #") + ref + "  ", blue),
    span(glyph + " ", c),
    span(entry.name + "  ", muted),
    span(entry.what, "#d7e1ed"),
  ];
  if (entry.name === "write" && typeof entry.args?.content === "string") {
    const count = entry.args.content.length
      ? entry.args.content.split("\n").length - (entry.args.content.endsWith("\n") ? 1 : 0)
      : 0;
    spans.push(span("  " + count + (entry.en ? " lines" : " 行"), muted));
  }
  return spans;
}
const span = (t, fg) => ({ t, fg });
const muted = "#8b99ab",
  blue = "#84baf1",
  green = "#83cda2",
  red = "#f28580",
  amber = "#f0bb6b";

export function installFolds(pi, lang = process.env.OMP_TABS_LANG) {
  const en = lang === "en";
  const category = (name) => {
    const key = families.get(name);
    return en
      ? { 终端: "Shell", 搜索: "Search", 读取: "Read", 执行: "Run", 写入: "Write", 编辑: "Edit" }[key]
      : key;
  };
  const calls = new Map(),
    groups = new Map();
  let last,
    serial = 0,
    owner,
    timer;
  const dirty = new Set();
  function refresh(group) {
    if (!owner || !group?.items.length) return;
    dirty.add(group);
    timer ??= setTimeout(() => {
      timer = undefined;
      const ids = [];
      for (const g of dirty) for (const item of g.items) ids.push(item.id);
      dirty.clear();
      if (ids.length) owner?.ui.refreshTranscript(ids);
    }, 20);
  }
  function add(id, name, args) {
    if (!id || !families.has(name)) {
      last = undefined;
      return;
    }
    if (calls.has(id)) return;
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
    if (last.items.length === 1 && last.items[0].open) last.open = true;
    last.items.push(item);
    calls.set(id, item);
    refresh(last);
  }
  function finish(id, result, failed) {
    const item = calls.get(id);
    if (!item) return;
    if (item.start !== undefined && !item.done) item.ms = Math.max(0, performance.now() - item.start);
    item.done = true;
    item.error = !!failed;
    item.result = result;
    item.cache = undefined;
    refresh(item.group);
  }
  function message(m) {
    if (!m) return;
    if (m.role === "toolResult") {
      finish(m.toolCallId, m, m.isError);
      return;
    }
    if (m.role !== "assistant" || !Array.isArray(m.content)) {
      last = undefined;
      return;
    }
    for (const part of m.content) {
      if (part.type === "text" && part.text?.trim()) last = undefined;
      if (part.type === "toolCall") add(part.id, part.name, part.arguments);
    }
  }
  function clear() {
    clearTimeout(timer);
    timer = undefined;
    dirty.clear();
    calls.clear();
    groups.clear();
    serial = 0;
    last = owner = undefined;
  }
  function load(_ev, ctx) {
    clear();
    owner = ctx;
    // Rebuild on /resume and /chats, including old sessions made before
    // this extension. No session files or model-visible messages are edited.
    for (const entry of ctx.sessionManager.getBranch()) {
      if (entry.type === "message") message(entry.message);
      else if (entry.type === "custom_message" && entry.display) last = undefined;
    }
    last = undefined;
  }
  function on(name, fn) {
    pi.on(name, (ev, ctx) => {
      if (ctx.mode === "tui" && ctx.agent.kind === "main") fn(ev, ctx);
    });
  }
  for (const event of ["session_start", "session_switch", "session_tree", "session_branch", "session_clear"])
    on(event, load);
  on("session_shutdown", clear);
  on("agent_start", () => {
    last = undefined;
  });
  on("message_end", (ev) => message(ev.message));
  on("tool_execution_start", (ev) => {
    add(ev.toolCallId, ev.toolName, ev.args);
    const entry = calls.get(ev.toolCallId);
    if (entry) entry.start = performance.now();
  });
  on("tool_execution_end", (ev) => finish(ev.toolCallId, ev.result, ev.isError));
  on("agent_end", () => {
    last = undefined;
  });

  pi.registerTranscriptPresenter((block) => {
    if (block.type !== "toolCall" || !families.has(block.toolName)) return;
    const item = calls.get(block.id),
      g = item?.group;
    if (!g) return "compact";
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
    const files = g.items.filter((x) => x.name === "edit" || x.name === "write");
    const unit = files.length ? (en ? " actions" : " 项操作") : en ? " commands" : " 条命令";
    const label = [
      span((g.open ? "▾ " : "▸ ") + g.items.length + unit, blue),
      span("  #" + g.seq + "  ", muted),
    ];
    if (failed) label.push(span(failed + (en ? " failed  " : " 条失败  "), red));
    if (running) label.push(span(running + (en ? " running  " : " 条运行中  "), amber));
    if (files.length === 1) label.push(span(clean(files[0].what, 34) + "  ", "#d7e1ed"));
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
  const toggle = (code) => {
    const match = /^([1-9]\d{0,8})(?:\.([1-9]\d{0,8})(?::(up|down|prev|next))?)?$/.exec(String(code));
    if (!match) return;
    const group = groups.get(Number(match[1]));
    if (!group) return;
    if (!match[2]) {
      if (group.items.length < 2) return;
      group.open = !group.open;
      if (!group.open) for (const item of group.items) item.cache = undefined;
    } else {
      const entry = group.items[Number(match[2]) - 1];
      if (!entry || (group.items.length > 1 && !group.open)) return;
      const action = match[3];
      if (action) {
        if (!entry.open) return;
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
    for (const g of groups.values())
      if ((g.open || g.items.length === 1) && g.items.some((x) => x.open)) refresh(g);
  };
  return toggle;
}
