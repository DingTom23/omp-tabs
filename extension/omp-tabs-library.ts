// Prompt templates and roles for the sidebar's library, grouped by the folder
// each file sits in. Prompts are OMP's own templates (prompts/<category>/
// <name>.md, run as /name). A role (roles/<category>/<name>.md) adds its text
// to the system prompt of the conversations started with it. The launcher only
// receives names, folders, descriptions and models. A role's first nonempty
// line supplies the description if the author omitted it.
import {
  existsSync,
  lstatSync,
  readdirSync,
  readFileSync,
  realpathSync,
  renameSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { join, relative, resolve, sep } from "node:path";
import { inspectPrompt } from "./omp-tabs-views.ts";

export const roleEntry = "omp-tabs-role";
const maxFile = 256 * 1024;
const maxItems = 500;
const promptName = /^[^\s/\\\x00-\x1f\x7f][^\s\x00-\x1f\x7f]{0,99}$/;
const modelName = /^[^\s\-\x00-\x1f\x7f][^\s\x00-\x1f\x7f]{0,199}$/;

function plain(value, max) {
  const s = String(value ?? "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return [...s].slice(0, max).join("");
}

// A role file may start with a frontmatter block of `key: value` lines.
export function splitFrontmatter(text) {
  const t = String(text).replace(/^\uFEFF/, "");
  const m = /^---\r?\n([\s\S]*?)\r?\n---[ \t]*(?:\r?\n|$)/.exec(t);
  if (!m) return { meta: {}, body: t };
  const meta = {};
  for (const line of m[1].split(/\r?\n/)) {
    const kv = /^([A-Za-z][\w-]*):[ \t]*(.*?)[ \t]*$/.exec(line);
    if (kv) meta[kv[1].toLowerCase()] = kv[2].replace(/^(["'])(.*)\1$/, "$2");
  }
  return { meta, body: t.slice(m[0].length) };
}

function firstLine(body) {
  return (
    body
      .split(/\r?\n/)
      .map((l) => l.replace(/^#+\s*/, "").trim())
      .find(Boolean) ?? ""
  );
}

// The roles folders of a project: its own first, then the user's.
export function roleDirs(agentDir, cwd) {
  return { project: join(cwd, ".omp", "roles"), user: join(agentDir, "roles") };
}

// A role key names a file inside its roles folder, never outside it.
export function rolePath(dir, key) {
  if (typeof key !== "string" || !key || key.length > 200 || /[\x00-\x1f]|(^|[\\/])\.\.?([\\/]|$)/.test(key)) return;
  const file = resolve(dir, key + ".md");
  const rel = relative(resolve(dir), file);
  if (!rel || rel.startsWith("..") || rel.includes(":") || resolve(dir, rel) !== file) return;
  return file;
}

function readRole(dir, key) {
  const file = rolePath(dir, key);
  if (!file || !existsSync(file)) return;
  try {
    const st = lstatSync(file);
    if (!st.isFile() || st.size > maxFile) return;
    // A link may not lead out of the roles folder.
    const real = realpathSync.native(file);
    const root = realpathSync.native(dir);
    if (real !== root && !real.startsWith(root + sep)) return;
    return splitFrontmatter(readFileSync(file, "utf8"));
  } catch {
    return;
  }
}

export async function scanRoles(dir, location) {
  const out = [];
  if (!existsSync(dir)) return out;
  try {
    for await (const entry of new Bun.Glob("**/*.md").scan({ cwd: dir, onlyFiles: true, followSymlinks: false })) {
      if (out.length >= maxItems) break;
      const key = entry.replace(/\\/g, "/").slice(0, -3);
      const role = readRole(dir, key);
      if (!role?.body.trim()) continue;
      const parts = key.split("/");
      const file = parts.pop();
      const model = plain(role.meta.model, 200);
      const name = plain(role.meta.name || file, 60) || file;
      out.push({
        kind: "role",
        name,
        title: name,
        key,
        category: parts.join("/"),
        location,
        description: plain(role.meta.description || firstLine(role.body), 120),
        model: modelName.test(model) ? model : "",
      });
    }
  } catch {
    /* an unreadable folder lists what was read */
  }
  return out;
}

// OMP names a template's folder in its source: "(user)", "(project:review)".
// On Windows it reads folders into the name instead ("review\check", run as
// /review\check) and leaves the source bare, so take the folder from there.
export function promptItems(templates) {
  const out = [];
  for (const t of templates ?? []) {
    const m = /^\((user|project)(?::(.+))?\)$/.exec(String(t?.source ?? ""));
    if (!m || !promptName.test(String(t.name))) continue;
    const description = String(t.description ?? "").endsWith(t.source)
      ? String(t.description).slice(0, -String(t.source).length)
      : t.description;
    const parts = String(t.name).split("\\");
    const title = parts.pop();
    if (!title) continue;
    out.push({
      kind: "prompt",
      name: t.name,
      title,
      key: "",
      category: [...(m[2] ?? "").split(":"), ...parts].filter(Boolean).join("/"),
      location: m[1],
      description: plain(description, 120),
      model: "",
    });
    if (out.length >= maxItems) break;
  }
  return out;
}

// The role a conversation carries: the newest record on its branch.
export function currentRole(sessionManager) {
  try {
    const entry = sessionManager
      .getBranch()
      .findLast((e) => e.type === "custom" && e.customType === roleEntry && e.data && typeof e.data.key === "string");
    const { location, key } = entry?.data ?? {};
    if ((location === "user" || location === "project") && key) return { location, key };
  } catch {
    /* no session yet */
  }
}

// System prompt overrides edit the prompt OMP built from its template, so
// the rest of OMP's prompt keeps up with its updates. In an override file:
//   ```replace + ```with   swap exact text; an empty `with` removes it
//   ```delete              remove exact text
//   # Title + text         replace the section of that title, with its subsections
//   # Title, nothing under it  remove that section
//   # A title OMP lacks    added at the end
// A heading over nothing but replace/delete blocks only groups them.
const fenceOpen = /^ {0,3}(`{3,}|~{3,})[ \t]*([^\s`]*)[^`]*$/;
const headingLine = /^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/;
const titleKey = (title) => String(title).replace(/\s+/g, " ").trim().toLowerCase();

export function parseOverride(text) {
  const lines = String(text ?? "").replace(/\r\n?/g, "\n").split("\n");
  const edits = [],
    problems = [],
    kept = [];
  let replace;
  const unpaired = () => {
    if (replace === undefined) return;
    problems.push({ kind: "unpaired", text: replace });
    replace = undefined;
  };
  for (let i = 0; i < lines.length; i++) {
    const open = fenceOpen.exec(lines[i]);
    if (open) {
      const close = new RegExp("^ {0,3}" + (open[1][0] === "`" ? "`" : "~") + "{" + open[1].length + ",}[ \\t]*$");
      let j = i + 1;
      while (j < lines.length && !close.test(lines[j])) j++;
      const body = lines.slice(i + 1, j).join("\n");
      const kind = open[2].toLowerCase();
      if (kind === "replace" || kind === "with" || kind === "delete") {
        if (kind === "with") {
          if (replace === undefined) problems.push({ kind: "unpaired", text: body });
          else edits.push({ from: replace, to: body });
          replace = undefined;
        } else {
          unpaired();
          if (kind === "replace") replace = body;
          else edits.push({ from: body, to: "" });
        }
        kept.push({ edit: true });
      } else {
        unpaired();
        for (let k = i; k <= Math.min(j, lines.length - 1); k++) kept.push({ line: lines[k] });
      }
      i = j;
      continue;
    }
    if (lines[i].trim()) unpaired();
    const h = headingLine.exec(lines[i]);
    kept.push(h ? { line: lines[i], level: h[1].length, title: h[2] } : { line: lines[i] });
  }
  unpaired();
  // A section runs to the next heading of its level or above. Deeper
  // headings belong to the section they sit in.
  const preamble = [],
    sections = [];
  let top;
  for (const item of kept) {
    if (item.level && (!top || item.level <= top.level)) {
      top = { level: item.level, title: item.title, heading: item.line, lines: [], edit: false };
      sections.push(top);
    } else if (top) {
      if (item.edit) top.edit = true;
      else top.lines.push(item.line);
    } else if (!item.edit) preamble.push(item.line);
  }
  return {
    edits: edits.filter((e) => e.from.length),
    problems,
    preamble: preamble.join("\n").trim(),
    sections: sections
      .map((s) => ({ ...s, content: s.lines.join("\n").trim() }))
      .filter((s) => s.content || !s.edit)
      .map(({ title, heading, content }) => ({ title, heading, content, remove: !content })),
  };
}

// The first heading with this title, and where its section ends.
function findSection(blocks, title) {
  const want = titleKey(title);
  for (let b = 0; b < blocks.length; b++) {
    const text = blocks[b];
    let at = 0,
      fence,
      found;
    for (const line of text.split("\n")) {
      const open = fenceOpen.exec(line);
      if (fence) {
        if (new RegExp("^ {0,3}" + (fence[0] === "`" ? "`" : "~") + "{" + fence.length + ",}[ \\t]*$").test(line))
          fence = undefined;
      } else if (open) fence = open[1];
      else {
        const h = headingLine.exec(line);
        if (h && found && h[1].length <= found.level) return { block: b, ...found, end: at };
        if (h && !found && titleKey(h[2]) === want) found = { start: at, level: h[1].length, line };
      }
      at += line.length + 1;
    }
    if (found) return { block: b, ...found, end: text.length };
  }
}

// Apply one parsed override. `label` heads its leading text when added,
// as a role's name does. `missing` hears of text or a section not found.
export function applyOverride(prompt, override, missing = () => {}, label, trace) {
  const blocks = [...prompt];
  for (const { from, to } of override.edits) {
    const b = blocks.findIndex((text) => text.includes(from));
    if (b < 0) {
      missing(from);
      continue;
    }
    const text = blocks[b];
    const start = text.indexOf(from);
    let end = start + from.length;
    // Removing whole lines takes their line break along.
    if (!to && (start === 0 || text[start - 1] === "\n") && text[end] === "\n") end++;
    blocks[b] = text.slice(0, start) + to + text.slice(end);
    trace?.(to ? "replace" : "remove", from, from, to);
  }
  const added = [];
  if (override.preamble) {
    added.push(label ? label + "\n\n" + override.preamble : override.preamble);
    trace?.("add", label ?? override.preamble, "", added.at(-1));
  }
  for (const s of override.sections) {
    const hit = findSection(blocks, s.title);
    if (!hit) {
      if (s.remove) missing(s.heading);
      else {
        added.push(s.heading + "\n" + s.content);
        trace?.("add", s.heading, "", added.at(-1));
      }
      continue;
    }
    const text = blocks[hit.block];
    const rest = text.slice(hit.end);
    // A section removed from the end leaves no blank lines behind.
    const before = s.remove && !rest ? text.slice(0, hit.start).replace(/\s+$/, "") : text.slice(0, hit.start);
    const body = s.remove ? "" : hit.line + "\n" + s.content + (rest ? "\n\n" : "");
    blocks[hit.block] = before + body + rest;
    trace?.(s.remove ? "remove" : "replace", s.heading, text.slice(hit.start, hit.end), body);
  }
  if (added.length) blocks.push(added.join("\n\n"));
  return blocks;
}

// Override files: the user's, then the project's, each folder in name order.
export function overrideDirs(agentDir, cwd) {
  return [join(agentDir, "system-overrides"), join(cwd, ".omp", "system-overrides")];
}

export function installLibrary(pi, channel, env = process.env) {
  let current,
    listing = false,
    names = new Set(),
    selected,
    lastTurn,
    publishedRole,
    missingRole,
    launch = env.OMP_TABS_ROLE;
  const parsed = new Map();
  const warned = new Set();
  const announced = new Set();
  const en = env.OMP_TABS_LANG !== "zh";
  function overrides(ctx) {
    const out = [];
    const cwd = ctx.sessionManager.getCwd?.() || ctx.cwd || process.cwd();
    for (const [index, dir] of overrideDirs(pi.pi.getAgentDir(), cwd).entries()) {
      const source = index === 1 ? (en ? "Project" : "项目") : (en ? "User" : "用户");
      let names;
      try {
        names = readdirSync(dir).filter((n) => n.toLowerCase().endsWith(".md")).sort().slice(0, 50);
      } catch {
        continue;
      }
      for (const name of names) {
        const file = join(dir, name);
        try {
          const st = lstatSync(file);
          if (!st.isFile() || st.size > maxFile) continue;
          const id = st.mtimeMs + ":" + st.size;
          let hit = parsed.get(file);
          if (hit?.id !== id) {
            const { meta, body } = splitFrontmatter(readFileSync(file, "utf8"));
            hit = { id, file, all: String(meta.agents ?? "").toLowerCase() === "all", override: parseOverride(body) };
            parsed.set(file, hit);
          }
          out.push({ ...hit, source: source + " · " + file, project: index === 1 });
        } catch {
          /* unreadable: skipped */
        }
      }
    }
    return out;
  }
  // Say once when an override no longer finds its text, such as after OMP
  // reworded its prompt, or pairs a replace block with nothing.
  function warn(ctx, file, problem, text) {
    const key = file + "\n" + problem + "\n" + text;
    if (warned.has(key) || ctx.agent.kind !== "main" || !ctx.hasUI) return;
    warned.add(key);
    const quote = plain(text, 40) + (plain(text, 41).length > 40 ? "…" : "");
    const name = file.split(/[\\/]/).slice(-2).join("/");
    ctx.ui.notify(
      problem === "unpaired"
        ? en
          ? `${name}: a replace block needs a with block after it: "${quote}"`
          : `${name}：replace 块后面要跟一个 with 块：「${quote}」`
        : en
          ? `${name}: not found in the system prompt: "${quote}"`
          : `${name}：系统提示词里找不到「${quote}」`,
      "warning"
    );
  }
  const dirs = (ctx) => roleDirs(pi.pi.getAgentDir(), ctx.sessionManager.getCwd?.() || ctx.cwd || process.cwd());
  const publish = (suffix, data) => {
    try {
      writeFileSync(channel + suffix + ".tmp", data);
      renameSync(channel + suffix + ".tmp", channel + suffix);
      return true;
    } catch {
      /* the window is already gone */
    }
  };
  // Resolve the role and its label together. A missing file leaves the
  // session record intact so restoring it takes effect on the next request.
  function role(ctx) {
    const found = currentRole(ctx.sessionManager);
    const dir = found && dirs(ctx)[found.location];
    const read = found && readRole(dir, found.key);
    const value = read?.body.trim()
      ? {
          name: plain(read.meta.name || found.key.split("/").pop(), 60),
          file: rolePath(dir, found.key),
          override: parseOverride(read.body.trim()),
        }
      : undefined;
    const label = value?.name ?? "";
    if (ctx.mode === "tui" && publishedRole !== label && publish(".role", label)) publishedRole = label;
    if (!found || value) missingRole = undefined;
    else if (ctx.hasUI) {
      const id = dir + "\n" + found.key;
      if (missingRole !== id) {
        missingRole = id;
        const name = plain(found.key, 100);
        ctx.ui.notify(
          en ? `Role "${name}" is inactive. Its file is missing, unreadable or empty.`
             : `角色「${name}」未生效，文件不存在、无法读取或内容为空。`,
          "warning"
        );
      }
    }
    return value;
  }
  function bind(_ev, ctx) {
    if (ctx.agent.kind !== "main") return;
    current = ctx;
    lastTurn = undefined;
    selected = undefined;
    publishedRole = undefined;
    // The tab that started with a role records it in its first conversation.
    if (launch) {
      const [id, location, key] = launch.split("\t");
      if (id === ctx.sessionManager.getSessionId()) {
        launch = undefined;
        if (!currentRole(ctx.sessionManager) && rolePath(dirs(ctx)[location] ?? "", key))
          pi.appendEntry(roleEntry, { location, key });
      }
    }
    if (ctx.mode === "tui") role(ctx);
  }
  for (const name of ["session_start", "session_switch", "session_branch", "session_tree", "session_clear"])
    pi.on(name, bind);
  function stepsFor(ctx, main) {
    const steps = overrides(ctx).filter((o) => main || o.all);
    const r = main ? role(ctx) : undefined;
    if (r) steps.push({ ...r, label: "# Role: " + r.name, source: (en ? "Role" : "角色") + " · " + r.file });
    return steps;
  }
  pi.on("session_shutdown", () => { lastTurn = undefined; });
  pi.registerCommand?.("prompt", {
    description: en ? "Inspect system prompt sources and changes" : "查看系统提示词来源和改动",
    handler: async (args, ctx) => {
      if (ctx.agent.kind !== "main" || ctx.mode !== "tui") return;
      const op = (args ?? "").trim().toLowerCase();
      const page = ["inspect", "diff", "final", "base"].indexOf(op || "inspect");
      if (page < 0 && op !== "preview") return ctx.ui.notify("/prompt inspect · preview · diff · final · base", "info");
      const snapshot = (op !== "preview" && lastTurn) || {
        base: [...ctx.getSystemPrompt()], steps: stepsFor(ctx, true), model: ctx.model, preview: true,
      };
      return inspectPrompt(ctx, snapshot, applyOverride, en, Math.max(0, page));
    },
  });
  // Overrides apply first, user before project, then the conversation's
  // role. Subagents get only the overrides marked `agents: all`.
  pi.on("before_agent_start", (ev, ctx) => {
    if (!Array.isArray(ev.systemPrompt)) return;
    const main = ctx.agent.kind === "main";
    const steps = stepsFor(ctx, main);
    if (main && ctx.mode === "tui") {
      lastTurn = { base: [...ev.systemPrompt], steps, model: ctx.model };
      const files = steps.filter((s) => s.project && !announced.has(s.file));
      if (ctx.hasUI && files.length) {
        for (const { file } of files) announced.add(file);
        const list = files.slice(0, 3).map((s) => plain(s.file.split(/[\\/]/).pop(), 60)).join(", ") + (files.length > 3 ? " …" : "");
        ctx.ui.notify((en ? "Project prompt overrides · " : "项目提示词覆盖 · ") + list + "   /prompt inspect", "info");
      }
    }
    if (!steps.length) return;
    let prompt = ev.systemPrompt;
    for (const { file, override, label } of steps) {
      for (const p of override.problems) warn(ctx, file, p.kind, p.text);
      prompt = applyOverride(prompt, override, (text) => warn(ctx, file, "missing", text), label);
    }
    return { systemPrompt: prompt };
  });
  async function list(ctx) {
    listing = true;
    try {
      const cwd = ctx.sessionManager.getCwd?.() || ctx.cwd || process.cwd();
      const where = dirs(ctx);
      const prompts = promptItems(await pi.pi.loadPromptTemplates({ cwd }));
      names = new Set(prompts.map((p) => p.name));
      const roles = [...(await scanRoles(where.project, "project")), ...(await scanRoles(where.user, "user"))];
      publish(".library", JSON.stringify([...roles, ...prompts].slice(0, maxItems)));
    } catch {
      publish(".library", "null");
    } finally {
      listing = false;
    }
  }
  // Put /name in front of what the composer holds, replacing a template
  // chosen before, so the text typed so far becomes its arguments.
  function insert(ctx, name) {
    if (!promptName.test(name)) return;
    let rest = String(ctx.ui.getEditorText() ?? "").replace(/^\s+/, "");
    const prev = /^\/(\S+)(?:\s+|$)/.exec(rest);
    // Another tab may have loaded the shared sidebar's catalog. Remember
    // what this editor received even when its local catalog is empty.
    if (prev && (prev[1] === selected || names.has(prev[1]))) rest = rest.slice(prev[0].length);
    ctx.ui.setEditorText("/" + name + " " + rest);
    selected = name;
  }
  return () => {
    const ctx = current;
    if (!ctx || ctx.mode !== "tui") return;
    if (!listing && existsSync(channel + ".catalog")) {
      try {
        unlinkSync(channel + ".catalog");
        void list(ctx);
      } catch {
        /* read next time */
      }
    }
    if (existsSync(channel + ".insert")) {
      try {
        renameSync(channel + ".insert", channel + ".insert.read");
        const name = readFileSync(channel + ".insert.read", "utf8");
        unlinkSync(channel + ".insert.read");
        insert(ctx, name.trim());
      } catch {
        /* the tab may have closed */
      }
    }
  };
}
