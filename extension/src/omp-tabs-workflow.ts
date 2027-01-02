// Claude-style dynamic workflows for OMP Tabs: saved JS scripts with
// `export const meta`, agent()/parallel()/pipeline()/args globals, executed on
// OMP's eval kernel with a small compatibility layer.
import { existsSync, readdirSync, readFileSync, statSync, unlinkSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { isAbsolute, join, relative, resolve } from "node:path";
import { reader } from "./omp-tabs-views.ts";

export const WORKFLOW_NAME_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;
export const MAX_WORKFLOW_RESULT_CHARS = 64 * 1024;
export const DEFAULT_WORKFLOW_TIMEOUT_SECONDS = 1800;
export const MAX_WORKFLOW_TIMEOUT_SECONDS = 3600;
export const MAX_WORKFLOW_CONCURRENCY = 16;
export const MAX_WORKFLOW_AGENTS = 1000;
export const MAX_WORKFLOW_ITEMS = 4096;
export const WORKFLOW_HINT_MARKER = "<!-- omp-tabs-workflow -->";
const ULTRA_HINT_MARKER = "<!-- omp-tabs-ultra -->";
const WASTE_HINT_MARKER = "<!-- omp-tabs-waste -->";
const MAX_SCRIPT_BYTES = 512 * 1024;
const PROGRESS_POLL_MS = 250;

export function workflowHint() {
  return [
    WORKFLOW_HINT_MARKER,
    "# Multi-agent orchestration",
    "- 1–4 quick one-shot scouts/workers: use `task`.",
    "- Long-running, steerable, or sidebar-visible workers: use `subsession`.",
    "- Wide fan-out (5+ files/items/angles), multi-stage pipelines (`scan → verify → synthesize`), or keeping intermediate outputs out of main context: use `workflow` with an inline `script` directly (no saved file required).",
  ].join("\n");
}

function contextCwd(ctx, options = {}) {
  const value = ctx?.cwd ?? ctx?.sessionManager?.getCwd?.() ?? options.cwd;
  return typeof value === "string" && value ? value : process.cwd();
}

function homeDir(env = process.env, explicit) {
  return explicit || env?.HOME || env?.USERPROFILE || homedir();
}

export function workflowSearchDirs(options = {}) {
  const env = options.env ?? process.env;
  const cwd = options.cwd ?? process.cwd();
  const home = homeDir(env, options.home);
  const dirs = [];
  if (cwd) {
    dirs.push({ scope: "project", dir: join(cwd, ".omp", "workflows") });
    dirs.push({ scope: "project", dir: join(cwd, ".claude", "workflows") });
  }
  if (home) {
    dirs.push({ scope: "user", dir: join(home, ".omp", "workflows") });
    dirs.push({ scope: "user", dir: join(home, ".claude", "workflows") });
  }
  const configDir = String(env.CLAUDE_CONFIG_DIR ?? "").trim();
  if (configDir) {
    dirs.push({ scope: "user", dir: join(isAbsolute(configDir) ? configDir : resolve(cwd || process.cwd(), configDir), "workflows") });
  }
  return dirs;
}

function pathInside(file, dir) {
  try {
    const rel = relative(resolve(dir), resolve(file));
    return Boolean(rel) && !rel.startsWith("..") && !isAbsolute(rel);
  } catch {
    return false;
  }
}

function readWorkflowText(file, scope) {
  let stat;
  try {
    stat = statSync(file);
  } catch {
    return { ok: false, error: `Workflow file not found: ${file}` };
  }
  if (!stat.isFile()) return { ok: false, error: `Not a workflow file: ${file}` };
  if (stat.size > MAX_SCRIPT_BYTES) return { ok: false, error: `Workflow file is too large (${stat.size} bytes; limit ${MAX_SCRIPT_BYTES}).` };
  let source;
  try {
    source = readFileSync(file, "utf8");
  } catch (error) {
    return { ok: false, error: `Could not read workflow: ${errorMessage(error)}` };
  }
  const meta = parseWorkflowMeta(source);
  const fallback = file.replace(/\\/g, "/").split("/").pop().replace(/\.js$/i, "");
  return { ok: true, source, meta, path: file, scope, name: cleanName(meta.name) || cleanName(fallback) || "workflow" };
}

function cleanName(value) {
  return String(value ?? "").replace(/[\u0000-\u001f\u007f]/g, " ").replace(/\s+/g, " ").trim().slice(0, 80);
}

function scanWorkflowFiles(options = {}) {
  const found = new Map();
  for (const entry of workflowSearchDirs(options)) {
    let files;
    try {
      files = readdirSync(entry.dir);
    } catch {
      continue;
    }
    for (const file of files) {
      if (!file.endsWith(".js")) continue;
      const name = file.slice(0, -3);
      if (!WORKFLOW_NAME_RE.test(name) || found.has(name)) continue;
      const path = join(entry.dir, file);
      try {
        if (!statSync(path).isFile()) continue;
      } catch {
        continue;
      }
      found.set(name, { name, path, scope: entry.scope, dir: entry.dir });
    }
  }
  return [...found.values()];
}

export function findWorkflowScript(name, options = {}) {
  const raw = String(name ?? "").trim();
  if (!WORKFLOW_NAME_RE.test(raw)) return null;
  const env = options.env ?? process.env;
  const cwd = options.cwd ?? process.cwd();
  const home = homeDir(env, options.home);
  for (const entry of workflowSearchDirs({ cwd, env, home })) {
    const file = join(entry.dir, raw + ".js");
    if (!existsSync(file)) continue;
    try {
      if (!statSync(file).isFile()) continue;
    } catch {
      continue;
    }
    return { name: raw, path: file, scope: entry.scope, dir: entry.dir };
  }
  return null;
}

export function listWorkflowScripts(options = {}) {
  const env = options.env ?? process.env;
  const cwd = options.cwd ?? process.cwd();
  const home = homeDir(env, options.home);
  const entries = [];
  for (const item of scanWorkflowFiles({ cwd, env, home })) {
    const read = readWorkflowText(item.path, item.scope);
    const meta = read.ok ? read.meta : { name: "", description: "", phases: [] };
    entries.push({
      name: item.name,
      title: cleanName(meta.name) || item.name,
      description: meta.description || "",
      phases: meta.phases || [],
      scope: item.scope,
      path: item.path,
    });
  }
  entries.sort((a, b) => a.name.localeCompare(b.name));
  return entries;
}

// Minimal, side-effect-free reader for the object literal in `export const meta`.
function findMatchingBrace(text, open) {
  let depth = 0;
  let quote = "";
  for (let i = open; i < text.length; i++) {
    const ch = text[i];
    if (quote) {
      if (ch === "\\") {
        i++;
      } else if (ch === quote) {
        quote = "";
      }
      continue;
    }
    if (ch === "/" && text[i + 1] === "/") {
      while (i < text.length && text[i] !== "\n") i++;
      continue;
    }
    if (ch === "/" && text[i + 1] === "*") {
      const end = text.indexOf("*/", i + 2);
      if (end < 0) return -1;
      i = end + 1;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") {
      quote = ch;
      continue;
    }
    if (ch === "{") depth++;
    else if (ch === "}" && --depth === 0) return i;
  }
  return -1;
}

function stringField(block, key) {
  const re = new RegExp(`(?:^|[,{\\s])["']?${key}["']?\\s*:\\s*("(?:\\\\.|[^"\\\\])*"|'(?:\\\\.|[^'\\\\])*'|\`(?:\\\\.|[^\`\\\\])*\`)`);
  const match = re.exec(block);
  if (!match) return "";
  const raw = match[1].slice(1, -1);
  return raw.replace(/\\(['"`\\])/g, "$1");
}

export function parseWorkflowMeta(source) {
  const text = String(source ?? "");
  const match = /(?:^|\n)[ \t]*(?:export[ \t]+)?(?:const|let|var)[ \t]+meta[ \t]*=[ \t]*\{/.exec(text);
  if (!match) return { name: "", description: "", phases: [] };
  const brace = match.index + match[0].lastIndexOf("{");
  const end = findMatchingBrace(text, brace);
  if (end < 0) return { name: "", description: "", phases: [] };
  const block = text.slice(brace, end + 1);
  const phases = [];
  for (const m of block.matchAll(/\btitle\s*:\s*("(?:\\\\.|[^"\\\\])*"|'(?:\\\\.|[^'\\\\])*'|`(?:\\\\.|[^`\\\\])*`)/g)) {
    const title = m[1].slice(1, -1).replace(/\\(['"`\\])/g, "$1");
    if (title && !phases.includes(title)) phases.push(title);
  }
  return { name: stringField(block, "name"), description: stringField(block, "description"), phases };
}

function stripMetaStatement(source) {
  const text = String(source ?? "");
  const match = /(^|\n)([ \t]*)(?:export[ \t]+)?(?:const|let|var)[ \t]+meta[ \t]*=[ \t]*\{/.exec(text);
  if (!match) return text;
  const brace = match.index + match[0].length - 1;
  const end = findMatchingBrace(text, brace);
  if (end < 0) return text;
  let stop = end + 1;
  while (stop < text.length && /[ \t]/.test(text[stop])) stop++;
  if (text[stop] === ";") stop++;
  const start = match.index + match[1].length + match[2].length;
  return text.slice(0, start) + text.slice(stop);
}

// Static imports must sit at the top level of the eval cell; move simple
// leading/standalone import statements out of the wrapped function body.
function extractStaticImports(source) {
  const lines = String(source ?? "").split(/\r?\n/);
  const imports = [];
  const rest = [];
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const trimmed = line.trimStart();
    if (/^import\b/.test(trimmed) && !/^import\s*[.(:]/.test(trimmed)) {
      let statement = line;
      const complete = (value) =>
        /^import\s+["'][^"']+["']\s*;?\s*$/.test(value.trim()) || /\bfrom\s+["'][^"']+["']\s*;?\s*$/.test(value.trim());
      let j = i;
      while (!complete(statement) && j + 1 < lines.length && j - i < 20) {
        j++;
        statement += "\n" + lines[j];
      }
      i = j;
      imports.push(statement);
      rest.push("");
      continue;
    }
    rest.push(line);
  }
  return { imports: imports.join("\n"), text: rest.join("\n") };
}

export function prepareWorkflowBody(source) {
  let text = stripMetaStatement(String(source ?? ""));
  const extracted = extractStaticImports(text);
  text = extracted.text
    .replace(/^([ \t]*)export[ \t]+(?=(?:async[ \t]+)?function\b|const\b|let\b|var\b|class\b)/gm, "$1")
    .replace(/^([ \t]*)export[ \t]+default\b/gm, "$1return");
  return { imports: extracted.imports, body: text };
}

function jsLiteral(value) {
  const json = JSON.stringify(value);
  return json === undefined ? "undefined" : json.replace(/\u2028/g, "\\u2028").replace(/\u2029/g, "\\u2029");
}

export function buildWorkflowEvalCode({ source, args, resultPath, progressPath = "", meta, limits = {} }) {
  const { imports, body } = prepareWorkflowBody(source);
  const metaData = meta && typeof meta === "object"
    ? { name: meta.name || "", description: meta.description || "", phases: Array.isArray(meta.phases) ? meta.phases : [] }
    : { name: "", description: "", phases: [] };
  const maxConcurrent = Math.max(1, Math.trunc(Number(limits.maxConcurrent) || MAX_WORKFLOW_CONCURRENCY));
  const maxAgents = Math.max(1, Math.trunc(Number(limits.maxAgents) || MAX_WORKFLOW_AGENTS));
  const maxItems = Math.max(1, Math.trunc(Number(limits.maxItems) || MAX_WORKFLOW_ITEMS));
  const lines = [];
  if (imports) lines.push(imports, "");
  lines.push(
    "return await (async () => {",
    `  const __resultPath = ${jsLiteral(resultPath)};`,
    `  const __progressPath = ${jsLiteral(progressPath || "")};`,
    `  const args = ${args === undefined ? "undefined" : jsLiteral(args)};`,
    `  const meta = ${jsLiteral(metaData)};`,
    `  const __maxConcurrent = ${maxConcurrent};`,
    `  const __maxAgents = ${maxAgents};`,
    `  const __maxItems = ${maxItems};`,
    `  const __maxResultChars = ${MAX_WORKFLOW_RESULT_CHARS};`,
    `  const __ompAgent = globalThis.agent;`,
    "  let __active = 0;",
    "  const __queue = [];",
    "  const __acquire = () => {",
    "    if (__active < __maxConcurrent) { __active++; return Promise.resolve(); }",
    "    return new Promise((resolve) => __queue.push(resolve));",
    "  };",
    "  const __release = () => {",
    "    const next = __queue.shift();",
    "    if (next) next(); else __active--;",
    "  };",
    "  let __agentCalls = 0;",
    "  let __lastPhase = \"\";",
    "  const __stats = { total: 0, running: 0, completed: 0, failed: 0, phases: [], errors: [] };",
    "  const __recordedErrors = new WeakSet();",
    "  let __progressSeq = 0;",
    "  let __lastProgressWrite = 0;",
    "  let __progressChain = Promise.resolve();",
    "  const __clipError = (err) => {",
    "    let msg = \"\";",
    "    try { msg = err && typeof err === \"object\" ? String(err.message || err) : String(err); } catch { msg = \"Unknown error\"; }",
    "    return msg.replace(/[\\u0000-\\u001f\\u007f]/g, \" \").replace(/\\s+/g, \" \").trim().slice(0, 240) || \"Unknown error\";",
    "  };",
    "  const __recordError = (err, info = {}) => {",
    "    if (err && typeof err === \"object\") {",
    "      if (__recordedErrors.has(err)) return __clipError(err);",
    "      __recordedErrors.add(err);",
    "    }",
    "    const message = __clipError(err);",
    "    if (__stats.errors.length < 25) {",
    "      __stats.errors.push({ label: String(info.label || \"\"), phase: String(info.phase || __lastPhase || \"\"), message });",
    "    }",
    "    return message;",
    "  };",
    "  const workflowStats = () => ({",
    "    ...__stats,",
    "    phases: [...__stats.phases],",
    "    errors: __stats.errors.map((e) => ({ ...e })),",
    "  });",
    "  const __emitProgress = (lastLabel = \"\", force = false) => {",
    "    if (!__progressPath || typeof Bun === \"undefined\" || typeof Bun.write !== \"function\") return;",
    "    const now = Date.now();",
    "    if (!force && now - __lastProgressWrite < 100 && __stats.running > 0) return;",
    "    __lastProgressWrite = now;",
    "    const snap = JSON.stringify({",
    "      seq: ++__progressSeq,",
    "      phase: __lastPhase,",
    "      total: __stats.total,",
    "      running: __stats.running,",
    "      completed: __stats.completed,",
    "      failed: __stats.failed,",
    "      lastLabel: String(lastLabel || \"\").slice(0, 120),",
    "      updatedAt: now,",
    "    });",
    "    __progressChain = __progressChain.then(() => Bun.write(__progressPath, snap)).catch(() => {});",
    "  };",
    "  const __trackPhase = (title) => {",
    "    if (typeof title === \"string\" && title && title !== __lastPhase) {",
    "      __lastPhase = title;",
    "      if (!__stats.phases.includes(title)) __stats.phases.push(title);",
    "      if (typeof globalThis.phase === \"function\") globalThis.phase(title);",
    "      __emitProgress(title, true);",
    "    }",
    "  };",
    "  const __mapModel = (model) => {",
    "    if (typeof model !== \"string\") return {};",
    "    const trimmed = model.trim();",
    "    if (!trimmed) return {};",
    "    if (trimmed.includes(\"/\")) return { model: trimmed };",
    "    if (/^haiku$/i.test(trimmed)) return { agent: \"sonic\" };",
    "    return {};",
    "  };",
    "  const agent = async (prompt, opts = {}) => {",
    "    const o = opts && typeof opts === \"object\" ? opts : {};",
    "    const label = typeof o.label === \"string\" ? o.label.trim().slice(0, 160) : \"\";",
    "    const phaseName = typeof o.phase === \"string\" && o.phase ? o.phase : __lastPhase;",
    "    __stats.total++;",
    "    const __fail = (err) => {",
    "      const wrapped = err && typeof err === \"object\" ? err : new Error(String(err));",
    "      __stats.failed++;",
    "      __recordError(wrapped, { label, phase: phaseName });",
    "      __emitProgress(label || phaseName, true);",
    "      throw wrapped;",
    "    };",
    "    if (typeof prompt !== \"string\" || !prompt.trim()) __fail(new Error(\"agent() requires a non-empty prompt string\"));",
    "    if (__agentCalls >= __maxAgents) __fail(new Error(\"workflow exceeded \" + __maxAgents + \" agent() calls\"));",
    "    __agentCalls++;",
    "    if (typeof __ompAgent !== \"function\") __fail(new Error(\"OMP eval agent() bridge is unavailable.\"));",
    "    if (typeof o.phase === \"string\" && o.phase) __trackPhase(o.phase);",
    "    const out = {};",
    "    if (label) out.label = label;",
    "    if (o.schema !== undefined) out.schema = o.schema;",
    "    if (o.schemaMode === \"permissive\" || o.schemaMode === \"strict\") out.schemaMode = o.schemaMode;",
    "    const agentName = o.agent ?? o.agentType;",
    "    if (typeof agentName === \"string\" && agentName.trim()) out.agent = agentName.trim();",
    "    const mapped = __mapModel(o.model);",
    "    if (mapped.model) out.model = mapped.model;",
    "    else if (mapped.agent && !out.agent) out.agent = mapped.agent;",
    "    const effort = o.reasoning_effort ?? o.reasoningEffort ?? o.thinkingLevel;",
    "    if (typeof effort === \"string\" && effort.trim()) out.reasoning_effort = effort.trim();",
    "    if (typeof o.timeout === \"number\" && Number.isFinite(o.timeout) && o.timeout > 0) out.timeout = o.timeout;",
    "    if (typeof o.isolated === \"boolean\") out.isolated = o.isolated;",
    "    if (typeof o.apply === \"boolean\") out.apply = o.apply;",
    "    if (typeof o.merge === \"boolean\") out.merge = o.merge;",
    "    if (Array.isArray(o.tools)) out.tools = o.tools;",
    "    await __acquire();",
    "    __stats.running++;",
    "    __emitProgress(label || phaseName);",
    "    let __ok = false;",
    "    try {",
    "      const handle = await __ompAgent(prompt, out);",
    "      let res;",
    "      if (handle && typeof handle.wait === \"function\") res = await handle.wait();",
    "      else if (typeof globalThis.wait === \"function\" && handle && typeof handle === \"object\") {",
    "        const waited = await globalThis.wait([handle]);",
    "        res = Array.isArray(waited) ? waited[0] : waited;",
    "      } else {",
    "        res = handle;",
    "      }",
    "      __ok = true;",
    "      __stats.completed++;",
    "      return res;",
    "    } catch (err) {",
    "      __fail(err);",
    "    } finally {",
    "      __stats.running--;",
    "      __release();",
    "      if (__ok) __emitProgress(label || phaseName);",
    "    }",
    "  };",
    "  const __runTask = (task, label = \"\") => Promise.resolve().then(() => (typeof task === \"function\" ? task() : task)).catch((err) => { __recordError(err, { label }); return null; });",
    "  const __runTaskSettled = (task, label = \"\") => Promise.resolve().then(() => (typeof task === \"function\" ? task() : task)).then((value) => ({ ok: true, value }), (err) => ({ ok: false, error: __recordError(err, { label }) }));",
    "  const parallel = async (tasks, ...more) => {",
    "    const list = more.length ? [tasks, ...more] : tasks;",
    "    if (Array.isArray(list)) return await Promise.all(list.map((t, i) => __runTask(t, String(i))));",
    "    if (list && typeof list === \"object\" && typeof list[Symbol.iterator] !== \"function\") {",
    "      const keys = Object.keys(list);",
    "      const values = await Promise.all(keys.map((key) => __runTask(list[key], key)));",
    "      const out = {};",
    "      for (let i = 0; i < keys.length; i++) out[keys[i]] = values[i];",
    "      return out;",
    "    }",
    "    if (list && typeof list !== \"string\" && typeof list[Symbol.iterator] === \"function\") {",
    "      return await Promise.all(Array.from(list, (t, i) => __runTask(t, String(i))));",
    "    }",
    "    throw new TypeError(\"parallel(tasks) expects an array of thunks or promises\");",
    "  };",
    "  const parallelSettled = async (tasks, ...more) => {",
    "    const list = more.length ? [tasks, ...more] : tasks;",
    "    if (Array.isArray(list)) return await Promise.all(list.map((t, i) => __runTaskSettled(t, String(i))));",
    "    if (list && typeof list === \"object\" && typeof list[Symbol.iterator] !== \"function\") {",
    "      const keys = Object.keys(list);",
    "      const values = await Promise.all(keys.map((key) => __runTaskSettled(list[key], key)));",
    "      const out = {};",
    "      for (let i = 0; i < keys.length; i++) out[keys[i]] = values[i];",
    "      return out;",
    "    }",
    "    if (list && typeof list !== \"string\" && typeof list[Symbol.iterator] === \"function\") {",
    "      return await Promise.all(Array.from(list, (t, i) => __runTaskSettled(t, String(i))));",
    "    }",
    "    throw new TypeError(\"parallelSettled(tasks) expects an array of thunks or promises\");",
    "  };",
    "  const pipeline = async (items, ...stageArgs) => {",
    "    if (!items || typeof items === \"string\" || typeof items[Symbol.iterator] !== \"function\")",
    "      throw new TypeError(\"pipeline(items, ...stages) expects an array of items and stage functions\");",
    "    const list = Array.from(items);",
    "    if (list.length > __maxItems) throw new RangeError(\"pipeline supports at most \" + __maxItems + \" items\");",
    "    const stages = stageArgs.flat();",
    "    for (const stage of stages) if (typeof stage !== \"function\") throw new TypeError(\"pipeline stages must be functions\");",
    "    if (!stages.length) return list;",
    "    return await Promise.all(list.map(async (item, index) => {",
    "      let value = item;",
    "      for (const stage of stages) {",
    "        if (value === null || value === undefined) return value;",
    "        try {",
    "          value = await stage(value, index);",
    "        } catch (err) {",
    "          __recordError(err, { label: `item-${index}` });",
    "          return null;",
    "        }",
    "      }",
    "      return value;",
    "    }));",
    "  };",
    "  const __formatReturn = (val, stats) => {",
    "    let text;",
    "    if (val === null || val === undefined) text = \"(workflow returned no value)\";",
    "    else if (typeof val === \"string\") text = val.trim() ? val : \"(workflow returned an empty string)\";",
    "    else { try { text = JSON.stringify(val, null, 2) ?? String(val); } catch { text = String(val); } }",
    "    if (stats && stats.failed > 0) {",
    "      const firstErr = stats.errors && stats.errors[0] ? stats.errors[0].message : \"\";",
    "      text += `\\n\\n[workflow stats: ${stats.completed}/${stats.total} agents succeeded, ${stats.failed} failed${firstErr ? ` — first error: ${firstErr}` : \"\"}]`;",
    "    }",
    "    if (text.length > __maxResultChars) {",
    "      const omitted = text.length - __maxResultChars;",
    "      text = `${text.slice(0, __maxResultChars)}\\n\\n… (truncated ${omitted} of ${text.length} characters; return a shorter report or write details to a file)`;",
    "    }",
    "    return text;",
    "  };",
    "  const __main = async function () {",
    body,
    "  };",
    "  try {",
    "    const __raw = await __main();",
    "    const value = typeof __raw === \"function\" ? await __raw(args) : __raw;",
    "    const __out = typeof value === \"undefined\" ? null : value;",
    "    const __finalStats = workflowStats();",
    "    await __progressChain.catch(() => {});",
    "    await Bun.write(__resultPath, JSON.stringify({ ok: true, value: __out, stats: __finalStats }));",
    "    return __formatReturn(__out, __finalStats);",
    "  } catch (error) {",
    "    let message = String(error);",
    "    try { if (error && typeof error === \"object\" && typeof error.stack === \"string\") message = error.stack; } catch {}",
    "    const __finalStats = workflowStats();",
    "    await __progressChain.catch(() => {});",
    "    try { await Bun.write(__resultPath, JSON.stringify({ ok: false, error: message, stats: __finalStats })); } catch {}",
    "    return `Workflow failed:\\n${message}`;",
    "  }",
    "})();",
  );
  return lines.join("\n") + "\n";
}

export function parseWorkflowToolArgs(raw) {
  if (raw === undefined || raw === null) return undefined;
  if (typeof raw !== "string") return raw;
  const text = raw.trim();
  if (!text) return undefined;
  return JSON.parse(text);
}

export function parseWorkflowCommandArgs(raw) {
  const text = String(raw ?? "").trim();
  if (!text) return undefined;
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

export function readWorkflowSource(params = {}, options = {}) {
  const env = options.env ?? process.env;
  const cwd = options.cwd ?? process.cwd();
  const home = homeDir(env, options.home);
  const name = typeof params.name === "string" ? params.name.trim() : "";
  const script = typeof params.script === "string" ? params.script : "";
  const path = typeof params.path === "string" ? params.path.trim() : "";
  const given = [name, script.trim(), path].filter(Boolean).length;
  if (given !== 1) return { ok: false, error: "Provide exactly one of name, script, or path." };
  if (script.trim()) {
    const meta = parseWorkflowMeta(script);
    return { ok: true, source: script, meta, name: cleanName(meta.name) || "inline", path: "", scope: "inline" };
  }
  if (path) {
    const file = isAbsolute(path) ? resolve(path) : resolve(cwd, path);
    const userDirs = workflowSearchDirs({ cwd, env, home }).filter((entry) => entry.scope === "user");
    const scope = userDirs.some((entry) => pathInside(file, entry.dir)) ? "user" : "project";
    return readWorkflowText(file, scope);
  }
  if (!WORKFLOW_NAME_RE.test(name)) {
    return { ok: false, error: `Invalid workflow name "${name}". Use letters, digits, ".", "_" or "-".` };
  }
  const found = findWorkflowScript(name, { cwd, env, home });
  if (!found) {
    const available = scanWorkflowFiles({ cwd, env, home }).map((entry) => entry.name).sort((a, b) => a.localeCompare(b));
    const hint = available.length ? ` Available: ${available.join(", ")}.` : " Save one under .omp/workflows/<name>.js or run /workflow help.";
    return { ok: false, error: `Workflow "${name}" not found.${hint}` };
  }
  return readWorkflowText(found.path, found.scope);
}

export function findEvalTool(pi, ctx) {
  const direct = ctx?.session?.getToolByName?.("eval");
  if (direct) return direct;
  const registry = pi?.pi?.AgentRegistry?.global?.();
  if (ctx?.agent?.id) {
    const own = registry?.get?.(ctx.agent.id)?.session?.getToolByName?.("eval");
    if (own) return own;
  }
  const entries = registry?.list?.() ?? [];
  const me = entries.find((entry) => entry?.id === "Main" && entry?.session) ?? entries.find((entry) => entry?.session);
  return me?.session?.getToolByName?.("eval") ?? null;
}

function errorMessage(error) {
  if (!error) return "Unknown error";
  if (typeof error === "string") return error;
  return String(error?.stack || error?.message || error);
}

function resultText(content) {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .map((part) => (typeof part === "string" ? part : part?.type === "text" && typeof part.text === "string" ? part.text : ""))
    .filter(Boolean)
    .join("\n");
}

function clampWorkflowTimeout(raw) {
  const value = Number(raw);
  if (!Number.isFinite(value) || value <= 0) return DEFAULT_WORKFLOW_TIMEOUT_SECONDS;
  return Math.max(1, Math.min(MAX_WORKFLOW_TIMEOUT_SECONDS, Math.trunc(value)));
}

function formatWorkflowValue(value) {
  if (value === null || value === undefined) return "(workflow returned no value)";
  if (typeof value === "string") return value.trim() ? value : "(workflow returned an empty string)";
  try {
    return JSON.stringify(value, null, 2) ?? String(value);
  } catch {
    return String(value);
  }
}

function truncateWorkflowText(text) {
  if (text.length <= MAX_WORKFLOW_RESULT_CHARS) return text;
  const omitted = text.length - MAX_WORKFLOW_RESULT_CHARS;
  return `${text.slice(0, MAX_WORKFLOW_RESULT_CHARS)}\n\n… (truncated ${omitted} of ${text.length} characters; return a shorter report or write details to a file)`;
}

function cleanupFile(path) {
  try {
    unlinkSync(path);
  } catch {
    /* already gone */
  }
}

function workflowCallId() {
  return `omp-tabs-workflow-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

function formatStatsFooter(stats) {
  if (!stats || !(stats.failed > 0)) return "";
  const firstError = stats.errors?.[0]?.message ? ` — first error: ${stats.errors[0].message}` : "";
  return `\n\n[workflow stats: ${stats.completed ?? 0}/${stats.total ?? 0} agents succeeded, ${stats.failed} failed${firstError}]`;
}

function formatProgressLine(progress) {
  if (!progress || typeof progress !== "object") return "running…";
  const phase = cleanName(progress.phase);
  const done = Number(progress.completed) || 0;
  const total = Number(progress.total) || 0;
  const failed = Number(progress.failed) || 0;
  const running = Number(progress.running) || 0;
  const parts = [];
  if (phase) parts.push(phase);
  parts.push(`${done}/${total} agents`);
  if (running > 0) parts.push(`${running} running`);
  if (failed > 0) parts.push(`${failed} failed`);
  return parts.join(" · ");
}

function isAutoBackgrounded(evalResult, raw) {
  if (evalResult?.isError) return false;
  if (evalResult?.details?.backgrounded === true) return true;
  if (evalResult?.details?.jobId) return true;
  return /\[?backgrounded\b|background job\b/i.test(raw);
}

export async function runWorkflow(params = {}, options = {}) {
  const env = options.env ?? process.env;
  const ctx = options.ctx;
  const cwd = options.cwd ?? contextCwd(ctx, options);
  const home = homeDir(env, options.home);
  const source = readWorkflowSource(params, { cwd, env, home });
  if (!source.ok) return { ok: false, error: source.error, text: source.error };
  const meta = source.meta;
  const evalTool = options.evalTool ?? findEvalTool(options.pi, ctx);
  if (!evalTool || typeof evalTool.execute !== "function") {
    const text = "OMP eval tool is unavailable. Enable OMP's eval tool to run workflows.";
    return { ok: false, error: text, text, name: source.name, meta, path: source.path, scope: source.scope };
  }
  const stamp = `${process.pid}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
  const resultPath = join(tmpdir(), `omp-tabs-workflow-${stamp}.json`);
  const progressPath = join(tmpdir(), `omp-tabs-workflow-${stamp}.progress.json`);
  const startedAt = Date.now();
  let code;
  try {
    code = buildWorkflowEvalCode({ source: source.source, args: options.args, resultPath, progressPath, meta, limits: options.limits });
  } catch (error) {
    const message = errorMessage(error);
    return { ok: false, error: message, text: `Workflow failed to prepare: ${message}`, name: source.name, meta, path: source.path, scope: source.scope };
  }
  const onProgress = typeof options.onProgress === "function" ? options.onProgress : undefined;
  let lastProgress = null;
  let lastProgressKey = "";
  const readProgress = () => {
    try {
      const snap = JSON.parse(readFileSync(progressPath, "utf8"));
      if (!snap || typeof snap !== "object") return;
      const key = `${snap.seq ?? ""}:${snap.updatedAt ?? ""}`;
      if (key === lastProgressKey) return;
      lastProgressKey = key;
      lastProgress = snap;
      onProgress?.(snap);
    } catch {
      /* progress file may not exist yet or be mid-write */
    }
  };
  const pollTimer = onProgress ? setInterval(readProgress, PROGRESS_POLL_MS) : undefined;
  pollTimer?.unref?.();
  const stopPolling = () => {
    if (pollTimer) clearInterval(pollTimer);
    if (onProgress) readProgress();
  };
  const timeout = clampWorkflowTimeout(params.timeout);
  let evalResult;
  try {
    evalResult = await evalTool.execute(
      options.callId || workflowCallId(),
      { language: "js", code, title: `workflow ${source.name}`.slice(0, 80), timeout },
      options.signal,
      options.evalOnUpdate,
      ctx,
    );
  } catch (error) {
    stopPolling();
    cleanupFile(resultPath);
    cleanupFile(progressPath);
    const message = errorMessage(error);
    return { ok: false, error: message, text: `Workflow failed to start: ${message}`, name: source.name, meta, path: source.path, scope: source.scope, durationMs: Date.now() - startedAt };
  }
  stopPolling();
  let payload = null;
  try {
    payload = JSON.parse(readFileSync(resultPath, "utf8"));
  } catch {
    payload = null;
  }
  cleanupFile(progressPath);
  const durationMs = Date.now() - startedAt;
  const base = { name: source.name, meta, path: source.path, scope: source.scope, durationMs };
  if (!payload) {
    const raw = resultText(evalResult?.content).trim();
    if (isAutoBackgrounded(evalResult, raw)) {
      const jobId = evalResult?.details?.jobId ?? null;
      const progressLine = lastProgress ? `\nCurrent progress: ${formatProgressLine(lastProgress)}` : "";
      const head = raw || (jobId ? `Workflow auto-backgrounded as job ${jobId}.` : "Workflow auto-backgrounded.");
      const text = `${head}${progressLine}\nResult will be written to: ${resultPath}\nWait for the background eval job to complete instead of assuming failure or re-running it.`;
      return { ok: true, backgrounded: true, ...base, jobId, resultPath, progress: lastProgress, text };
    }
    cleanupFile(resultPath);
    const text = raw || (evalResult?.isError ? "Workflow evaluation failed without output." : "Workflow finished without a result.");
    return { ok: false, ...base, error: text, text };
  }
  cleanupFile(resultPath);
  if (!payload.ok) {
    const text = `Workflow failed:\n${String(payload.error || "Unknown error")}`;
    return { ok: false, ...base, stats: payload.stats ?? null, error: String(payload.error || "Unknown error"), text };
  }
  const formatted = formatWorkflowValue(payload.value) + formatStatsFooter(payload.stats);
  const text = truncateWorkflowText(formatted);
  return { ok: true, ...base, value: payload.value, stats: payload.stats ?? null, text };
}

function workflowErrorResult(text) {
  return { content: [{ type: "text", text }], details: { ok: false, error: text }, isError: true };
}

async function showWorkflowOutput(ctx, title, text, options = {}) {
  const en = options.en !== false;
  if (typeof ctx?.ui?.custom === "function") {
    const lines = String(text ?? "").split(/\r?\n/).map((line) => [line, options.error ? "error" : "text"]);
    await reader(ctx, {
      title: () => title,
      pages: [{ name: en ? "Output" : "输出", lines: lines.length ? lines : [["(empty)", "dim"]] }],
      hint: () => (en ? "Esc  Close" : "Esc  关闭"),
    });
    return;
  }
  const clipped = String(text ?? "");
  ctx?.ui?.notify?.(clipped.length > 2000 ? clipped.slice(0, 2000) + "…" : clipped, options.error ? "error" : "info");
}

function workflowListLines(entries, en) {
  if (!entries.length) return [];
  return entries.map((entry) => {
    const scope = entry.scope === "user" ? (en ? "user" : "用户") : (en ? "project" : "项目");
    const phases = entry.phases?.length ? ` · ${entry.phases.join(" → ")}` : "";
    const description = entry.description ? ` — ${entry.description}` : "";
    return [`${entry.name} (${scope})${description}${phases}`, "text"];
  });
}

const WF_C = {
  reset: "\x1b[0m",
  dim: "\x1b[2m",
  accent: "\x1b[38;5;75m",
  green: "\x1b[38;5;71m",
  amber: "\x1b[38;5;214m",
  red: "\x1b[38;5;203m",
};

function cleanDisplay(value, max = 120) {
  return String(value ?? "").replace(/[\u0000-\u001f\u007f-\u009f]/g, " ").replace(/\s+/g, " ").trim().slice(0, max);
}

function cutWidth(text, max) {
  const s = String(text ?? "");
  if (max <= 0) return "";
  const widthOf = typeof Bun?.stringWidth === "function" ? (v) => Bun.stringWidth(v) : (v) => v.length;
  if (widthOf(s) <= max) return s;
  if (max === 1) return "…";
  let out = "";
  let used = 0;
  for (const ch of s) {
    const cw = widthOf(ch);
    if (used + cw > max - 1) break;
    out += ch;
    used += cw;
  }
  return out + "…";
}

export function installWorkflow(pi, options = {}) {
  const T = pi?.typebox?.Type;
  if (!pi?.registerTool || !T) return false;
  const env = options.env ?? process.env;
  const en = env.OMP_TABS_LANG !== "zh";
  const context = (ctx) => ctx ?? options.getContext?.();

  pi.on?.("before_agent_start", (ev, ctx) => {
    if (!Array.isArray(ev?.systemPrompt)) return;
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    if (
      ev.systemPrompt.some(
        (block) =>
          typeof block === "string" &&
          (block.includes(WORKFLOW_HINT_MARKER) || block.includes(ULTRA_HINT_MARKER) || block.includes(WASTE_HINT_MARKER)),
      )
    )
      return;
    return { systemPrompt: [...ev.systemPrompt, workflowHint()] };
  });

  pi.registerTool({
    name: "workflow",
    label: "Workflow",
    loadMode: "essential",
    approval: "exec",
    description:
      "Use for substantive multi-step work that benefits from many parallel agents: wide fan-out (5+ files/items/angles), codebase-wide audits, large migrations, cross-checked research, or generate→verify loops. Choose `task` for 1–4 quick one-shot workers, `subsession` for long-running or steerable sidebar workers, and `workflow` when intermediate outputs should stay in script variables instead of your context. Inline example: `const out = await parallel(items.map(x => () => agent(\`Inspect ${x}\`, { label: x }))); return out;`. Optional `export const meta = {name, description, phases}` annotates saved or inline scripts. Globals: `agent(prompt, {label, phase, schema, model, agent, agentType, reasoning_effort, timeout, isolated, apply, merge})`, `parallel(thunks)` (failures→null), `parallelSettled(thunks)` ({ok,value}|{ok,error}), `pipeline(items, ...stages)`, `workflowStats()`, `phase(title)`, `log(message)`, `args`, `meta`, `budget`. Saved workflows live in `.omp/workflows/<name>.js` or `.claude/workflows/<name>.js` (project) and `~/.omp/workflows/` or `~/.claude/workflows/` (user). Call with no `name`/`script`/`path` to list saved workflows.",
    parameters: T.Object({
      name: T.Optional(T.String({ description: "Saved workflow name (file name without .js)." })),
      script: T.Optional(T.String({ description: "Inline workflow JS source for this task (trusted code)." })),
      path: T.Optional(T.String({ description: "Path to a workflow .js file, relative to the session cwd or absolute." })),
      args: T.Optional(T.String({ description: "JSON-encoded value passed to the script as the global args." })),
      timeout: T.Optional(T.Number({ description: "Timeout in seconds (default 1800, max 3600)." })),
    }),
    async execute(callId, params, signal, onUpdate, ctx) {
      const c = context(ctx);
      const p = params ?? {};
      let args;
      try {
        args = parseWorkflowToolArgs(p.args);
      } catch (error) {
        return workflowErrorResult(`Invalid workflow args JSON: ${errorMessage(error)}`);
      }
      const cwd = contextCwd(c, options);
      const home = homeDir(env, options.home);
      if (!p.name && !p.script && !p.path) {
        const entries = listWorkflowScripts({ cwd, env, home });
        const text = entries.length
          ? entries
              .map((entry) => {
                const scope = entry.scope === "user" ? "user" : "project";
                const description = entry.description ? ` — ${entry.description}` : "";
                const phases = entry.phases?.length ? ` — phases: ${entry.phases.join(" → ")}` : "";
                return `- ${entry.name} (${scope})${description}${phases}`;
              })
              .join("\n")
          : "No saved workflows. Save one under .omp/workflows/<name>.js or .claude/workflows/<name>.js (project) or ~/.omp/workflows/ (user), or pass an inline script.";
        return {
          content: [{ type: "text", text }],
          details: { ok: true, workflows: entries.map((entry) => entry.name) },
        };
      }
      const labelName = p.name || (p.path ? cleanName(p.path) : "inline");
      const result = await runWorkflow(
        { name: p.name, script: p.script, path: p.path, timeout: p.timeout },
        {
          ...options,
          pi,
          env,
          ctx: c,
          cwd,
          home,
          args,
          signal,
          callId,
          onProgress: (progress) => {
            if (typeof onUpdate !== "function") return;
            const summary = formatProgressLine(progress);
            try {
              onUpdate({
                content: [{ type: "text", text: summary }],
                details: { ok: true, running: true, workflow: { name: labelName }, progress },
              });
            } catch {
              /* ignore UI callback errors */
            }
          },
        },
      );
      const details = {
        ok: result.ok,
        backgrounded: Boolean(result.backgrounded),
        workflow: result.meta ?? null,
        source: result.path ? { path: result.path, scope: result.scope } : { scope: result.scope ?? "inline" },
        durationMs: result.durationMs ?? 0,
        stats: result.stats ?? null,
        ...(result.jobId ? { jobId: result.jobId } : {}),
      };
      return {
        content: [{ type: "text", text: result.text }],
        details,
        ...(result.ok ? {} : { isError: true }),
      };
    },
    renderCall(args, opts) {
      const expanded = Boolean(opts?.expanded);
      const p = args ?? {};
      let title;
      let suffix = "";
      if (p.name) {
        title = `◇ workflow ${cleanDisplay(p.name, 48)}`;
        if (p.args) suffix = `  ${cleanDisplay(typeof p.args === "string" ? p.args : JSON.stringify(p.args), 48)}`;
      } else if (p.path) {
        title = `◇ workflow ${cleanDisplay(p.path, 60)}`;
      } else if (p.script) {
        const meta = parseWorkflowMeta(p.script);
        title = `◇ workflow ${cleanDisplay(meta.name || "(inline)", 48)}`;
        suffix = meta.description ? `  ${cleanDisplay(meta.description, 48)}` : "  inline";
      } else {
        title = "◇ workflow list";
      }
      const rows = [{ text: title, suffix, color: WF_C.accent }];
      if (expanded && p.script) {
        for (const line of String(p.script).replace(/\r\n?/g, "\n").split("\n").slice(0, 20)) {
          rows.push({ text: "  " + line.replace(/[\u0000-\u001f\u007f-\u009f]/g, " "), suffix: "", color: WF_C.dim });
        }
      }
      return {
        render(width) {
          const w = Math.max(10, Number(width) || 80);
          return rows.map((row) => {
            const head = cutWidth(row.text, w);
            if (!row.suffix) return `${row.color}${head}${WF_C.reset}`;
            const widthOf = typeof Bun?.stringWidth === "function" ? (v) => Bun.stringWidth(v) : (v) => v.length;
            const left = Math.max(0, w - widthOf(head));
            const tail = left > 2 ? cutWidth(row.suffix, left) : "";
            return `${row.color}${head}${WF_C.reset}${tail ? `${WF_C.dim}${tail}${WF_C.reset}` : ""}`;
          });
        },
        invalidate() {},
      };
    },
    renderResult(result, opts) {
      const expanded = Boolean(opts?.expanded);
      const details = result?.details ?? {};
      const isError = Boolean(result?.isError);
      const running = Boolean(details.running);
      const backgrounded = Boolean(details.backgrounded);
      const text = resultText(result?.content).trim();
      const lines = [];
      let color = WF_C.dim;
      if (running) {
        color = WF_C.accent;
        lines.push(`  ⋯ ${cleanDisplay(formatProgressLine(details.progress), 140)}`);
      } else if (backgrounded) {
        color = WF_C.amber;
        const job = details.jobId ? ` (${cleanDisplay(details.jobId, 32)})` : "";
        lines.push(`  ↗ backgrounded${job}`);
        if (expanded && text) {
          for (const line of text.replace(/\r\n?/g, "\n").split("\n").slice(0, 12)) {
            lines.push("  " + line.replace(/[\u0000-\u001f\u007f-\u009f]/g, " "));
          }
        }
      } else if (isError) {
        color = WF_C.red;
        for (const line of (text || "Workflow failed.").replace(/\r\n?/g, "\n").split("\n").slice(0, expanded ? 24 : 6)) {
          lines.push("  " + line.replace(/[\u0000-\u001f\u007f-\u009f]/g, " "));
        }
      } else if (details.stats && typeof details.stats === "object") {
        const s = details.stats;
        const secs = `${((Number(details.durationMs) || 0) / 1000).toFixed(1)}s`;
        const failed = Number(s.failed) || 0;
        color = failed > 0 ? WF_C.amber : WF_C.green;
        lines.push(`  ${failed > 0 ? "!" : "✓"} ${Number(s.completed) || 0}/${Number(s.total) || 0} agents${failed > 0 ? ` (${failed} failed)` : ""} · ${secs}`);
        if (expanded && text) {
          for (const line of text.replace(/\r\n?/g, "\n").split("\n").slice(0, 24)) {
            lines.push("  " + line.replace(/[\u0000-\u001f\u007f-\u009f]/g, " "));
          }
        }
      } else if (expanded && text) {
        for (const line of text.replace(/\r\n?/g, "\n").split("\n").slice(0, 24)) {
          lines.push("  " + line.replace(/[\u0000-\u001f\u007f-\u009f]/g, " "));
        }
      } else {
        return { render: () => [], invalidate() {} };
      }
      return {
        render(width) {
          const w = Math.max(10, Number(width) || 80);
          return lines.map((line) => `${color}${cutWidth(line, w)}${WF_C.reset}`);
        },
        invalidate() {},
      };
    },
  });

  if (typeof pi.registerCommand === "function") {
    pi.registerCommand("workflow", {
      description: en ? "List or run saved workflows (.omp/workflows, .claude/workflows)" : "列出或运行已保存的 Workflow 脚本（.omp/workflows、.claude/workflows）",
      handler: async (args, ctx) => {
        if (ctx?.mode && ctx.mode !== "tui") return;
        if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
        const c = context(ctx);
        const cwd = contextCwd(c, options);
        const commandEnv = options.env ?? process.env;
        const cmdEn = commandEnv.OMP_TABS_LANG !== "zh";
        const text = String(args ?? "").trim();
        if (!text || /^(?:list|ls)$/i.test(text)) {
          const entries = listWorkflowScripts({ cwd, env: commandEnv, home: homeDir(commandEnv, options.home) });
          if (!entries.length) {
            const dirs = workflowSearchDirs({ cwd, env: commandEnv, home: homeDir(commandEnv, options.home) }).map((entry) => entry.dir).join(", ");
            c?.ui?.notify?.(
              cmdEn
                ? `No saved workflows. Add <project>/.omp/workflows/<name>.js or see /workflow help. Searched: ${dirs}`
                : `没有已保存的 Workflow。可添加 <项目>/.omp/workflows/<name>.js，或输入 /workflow help 查看用法。已查找：${dirs}`,
              "info",
            );
            return;
          }
          await showWorkflowOutput(c, cmdEn ? `Workflows (${entries.length})` : `Workflow（${entries.length}）`, workflowListLines(entries, cmdEn).map(([line]) => line).join("\n"), { en: cmdEn });
          return;
        }
        if (/^(?:help|-h|--help)$/i.test(text)) {
          const usage = cmdEn
            ? [
                "Usage: /workflow [list | help | <name> [args]]",
                "  /workflow list          List saved workflows in project and user workflow folders.",
                "  /workflow <name> [args] Run a saved workflow; args may be JSON (objects, arrays, numbers) or plain text.",
                "Workflow scripts use export const meta = {...} and globals agent(), parallel(), pipeline(), phase(), log(), args, budget.",
                "Saved locations: .omp/workflows/, .claude/workflows/, ~/.omp/workflows/, ~/.claude/workflows/.",
              ].join("\n")
            : [
                "用法：/workflow [list | help | <名称> [参数]]",
                "  /workflow list          列出项目与用户 Workflow 目录中的已保存脚本。",
                "  /workflow <名称> [参数] 运行已保存的 Workflow；参数可以是 JSON（对象、数组、数字）或普通文本。",
                "脚本使用 export const meta = {...}，可用全局函数 agent()、parallel()、pipeline()、phase()、log() 及 args、budget。",
                "保存位置：.omp/workflows/、.claude/workflows/、~/.omp/workflows/、~/.claude/workflows/。",
              ].join("\n");
          await showWorkflowOutput(c, cmdEn ? "Workflow help" : "Workflow 帮助", usage, { en: cmdEn });
          return;
        }
        const match = /^(\S+)(?:\s+([\s\S]*))?$/.exec(text);
        const name = match?.[1] ?? text;
        const rest = (match?.[2] ?? "").trim();
        let statusSet = false;
        try {
          if (typeof c?.ui?.setStatus === "function") {
            c.ui.setStatus("workflow", `${cmdEn ? "Running" : "运行中"} ${name}…`);
            statusSet = true;
          }
        } catch {
          /* UI may not support statuses in every mode */
        }
        try {
          const result = await runWorkflow(
            { name },
            {
              ...options,
              pi,
              env: commandEnv,
              ctx: c,
              cwd,
              home: homeDir(commandEnv, options.home),
              args: parseWorkflowCommandArgs(rest),
              onProgress: (progress) => {
                if (!statusSet) return;
                try {
                  c.ui.setStatus("workflow", `${name} · ${formatProgressLine(progress)}`);
                } catch {
                  /* ignore */
                }
              },
            },
          );
          const title = result.ok
            ? `${result.name || name} · ${((result.durationMs ?? 0) / 1000).toFixed(1)}s`
            : `${name} · ${cmdEn ? "failed" : "失败"}`;
          await showWorkflowOutput(c, title, result.text, { en: cmdEn, error: !result.ok });
        } finally {
          if (statusSet) {
            try {
              c.ui.setStatus("workflow", undefined);
            } catch {
              /* ignore */
            }
          }
        }
      },
    });
  }
  return true;
}
