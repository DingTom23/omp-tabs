// Prompt templates and roles for the sidebar's library, grouped by the folder
// each file sits in. Prompts are OMP's own templates (prompts/<category>/
// <name>.md, run as /name). A role (roles/<category>/<name>.md) adds its text
// to the system prompt of the conversations started with it. The launcher only
// receives names, folders, descriptions and models, never prompt or role text.
import { existsSync, lstatSync, readFileSync, realpathSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { join, relative, resolve, sep } from "node:path";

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

export function installLibrary(pi, channel, env = process.env) {
  let current,
    listing = false,
    names = new Set(),
    launch = env.OMP_TABS_ROLE;
  const cache = new Map();
  const dirs = (ctx) => roleDirs(pi.pi.getAgentDir(), ctx.sessionManager.getCwd?.() || ctx.cwd || process.cwd());
  const publish = (suffix, data) => {
    try {
      writeFileSync(channel + suffix + ".tmp", data);
      renameSync(channel + suffix + ".tmp", channel + suffix);
    } catch {
      /* the window is already gone */
    }
  };
  function role(ctx) {
    const found = currentRole(ctx.sessionManager);
    if (!found) return;
    const dir = dirs(ctx)[found.location];
    const id = found.location + "\n" + found.key;
    let mtime = 0;
    try {
      mtime = lstatSync(rolePath(dir, found.key) ?? "").mtimeMs;
    } catch {
      /* gone: read below reports nothing */
    }
    const hit = cache.get(id);
    if (hit && hit.mtime === mtime) return hit.role;
    const read = readRole(dir, found.key);
    const value = read?.body.trim()
      ? { name: plain(read.meta.name || found.key.split("/").pop(), 60), text: read.body.trim() }
      : undefined;
    cache.set(id, { mtime, role: value });
    return value;
  }
  function bind(_ev, ctx) {
    if (ctx.agent.kind !== "main") return;
    current = ctx;
    // The tab that started with a role records it in its first conversation.
    if (launch) {
      const [id, location, key] = launch.split("\t");
      if (id === ctx.sessionManager.getSessionId()) {
        launch = undefined;
        if (!currentRole(ctx.sessionManager) && rolePath(dirs(ctx)[location] ?? "", key))
          pi.appendEntry(roleEntry, { location, key });
      }
    }
    if (ctx.mode === "tui") publish(".role", role(ctx)?.name ?? "");
  }
  for (const name of ["session_start", "session_switch", "session_branch", "session_tree", "session_clear"])
    pi.on(name, bind);
  pi.on("before_agent_start", (ev, ctx) => {
    if (ctx.agent.kind !== "main" || !Array.isArray(ev.systemPrompt)) return;
    const r = role(ctx);
    if (!r) return;
    return { systemPrompt: [...ev.systemPrompt, "# Role: " + r.name + "\n\n" + r.text] };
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
    if (prev && names.has(prev[1])) rest = rest.slice(prev[0].length);
    ctx.ui.setEditorText("/" + name + " " + rest);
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
