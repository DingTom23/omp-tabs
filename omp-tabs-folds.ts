// Display-only. All tools still execute independently. The session manager
// owns the original input and output; keep only bounded, single-line previews.
const families = new Map([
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
function preview(result) {
  const text = result?.content?.find((x) => x.type === "text")?.text ?? result?.text;
  return clean(text, 90);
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
    return en ? { 终端: "Shell", 搜索: "Search", 读取: "Read", 执行: "Run" }[key] : key;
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
    const item = { id, name, what: what(name, args), group: last, done: false, error: false, preview: "" };
    last.items.push(item);
    calls.set(id, item);
    refresh(last);
  }
  function finish(id, result, failed) {
    const item = calls.get(id);
    if (!item) return;
    item.done = true;
    item.error = !!failed;
    item.preview = preview(result);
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
  on("tool_execution_start", (ev) => add(ev.toolCallId, ev.toolName, ev.args));
  on("tool_execution_end", (ev) => finish(ev.toolCallId, ev.result, ev.isError));
  on("agent_end", () => {
    last = undefined;
  });

  pi.registerTranscriptPresenter((block) => {
    if (block.type !== "toolCall" || !families.has(block.toolName)) return;
    const item = calls.get(block.id),
      g = item?.group;
    if (!g || g.items.length < 2) return "compact";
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
    const label = [
      span((g.open ? "▾ " : "▸ ") + g.items.length + (en ? " commands" : " 条命令"), blue),
      span("  #" + g.seq + "  ", muted),
    ];
    if (failed) label.push(span(failed + (en ? " failed  " : " 条失败  "), red));
    if (running) label.push(span(running + (en ? " running  " : " 条运行中  "), amber));
    if (counts.size === 1) label.push(span(category(item.name), muted));
    else label.push(span([...counts].map(([k, n]) => k + " " + n).join(" · "), muted));
    if (!g.open) return { compact: { label } };
    const rows = [];
    for (const entry of g.items) {
      rows.push([
        span(
          entry.error ? "  × " : entry.done ? "  ✓ " : "  · ",
          entry.error ? red : entry.done ? green : amber
        ),
        span(entry.name + "  ", muted),
        span(entry.what, "#d7e1ed"),
      ]);
      if (entry.preview && entry.preview !== entry.what)
        rows.push([span("    └ " + entry.preview, entry.error ? red : muted)]);
    }
    return { compact: { label, rows } };
  });
  return (seq) => {
    const g = groups.get(seq);
    if (!g || g.items.length < 2) return;
    g.open = !g.open;
    refresh(g);
  };
}
