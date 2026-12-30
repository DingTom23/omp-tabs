// Project-level MCP blacklist manager and /pmcp slash command for OMP Tabs.
import {
  chmodSync,
  existsSync,
  lstatSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  renameSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { homedir } from "node:os";
import { isAbsolute, join, relative } from "node:path";

const BOM = "\uFEFF";
const MCP_PREFIX = "mcp:";
const DISABLED_KEY = "disabledExtensions";

function isZh(env = process.env) {
  return env.OMP_TABS_LANG === "zh";
}

function t(zh, en, env = process.env) {
  return isZh(env) ? zh : en;
}

export function ompAgentDir(env = process.env) {
  if (env.PI_CODING_AGENT_DIR) return env.PI_CODING_AGENT_DIR;
  return join(homedir(), ".omp", "agent");
}

export function projectConfigPath(cwd) {
  return cwd ? join(cwd, ".omp", "config.yml") : "";
}

function unquoteYamlScalar(raw) {
  const s = raw.trim();
  if (!s) return "";
  if (s.startsWith("\"") && s.endsWith("\"") && s.length >= 2) {
    try {
      return String(JSON.parse(s));
    } catch {
      return s.slice(1, -1);
    }
  }
  if (s.startsWith("'") && s.endsWith("'") && s.length >= 2) {
    return s.slice(1, -1).replaceAll("''", "'");
  }
  // Strip inline comment outside quotes.
  const at = findInlineComment(s);
  return (at >= 0 ? s.slice(0, at) : s).trim();
}

function findInlineComment(s) {
  let quote = "";
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (quote) {
      if (ch === "\\" && quote === "\"") {
        i++;
      } else if (ch === quote) {
        quote = "";
      }
    } else if (ch === "\"" || ch === "'") {
      quote = ch;
    } else if (ch === "#" && i > 0 && (s[i - 1] === " " || s[i - 1] === "\t")) {
      return i;
    }
  }
  return -1;
}

function quoteYamlString(s) {
  let out = '"';
  for (const ch of s) {
    const cp = ch.codePointAt(0);
    if (ch === '"' || ch === "\\") out += "\\" + ch;
    else if (ch === "\n") out += "\\n";
    else if (ch === "\r") out += "\\r";
    else if (ch === "\t") out += "\\t";
    else if (
      cp < 0x20 ||
      (cp >= 0x7f && cp <= 0x9f) ||
      cp === 0x2028 ||
      cp === 0x2029 ||
      (cp >= 0xd800 && cp <= 0xdfff)
    ) {
      out += "\\u" + cp.toString(16).padStart(4, "0");
    } else {
      out += ch;
    }
  }
  return out + '"';
}

const SAFE_PLAIN_SCALAR = /^[A-Za-z0-9_][A-Za-z0-9_.:/-]*$/;

function formatYamlScalar(value) {
  const s = String(value);
  if (s && SAFE_PLAIN_SCALAR.test(s) && !/^(?:true|false|null|yes|no|on|off|~)$/i.test(s)) {
    return s;
  }
  return quoteYamlString(s);
}

function splitLinesPreserve(text) {
  if (!text) return [];
  const out = [];
  let start = 0;
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (ch === "\r" && text[i + 1] === "\n") {
      out.push(text.slice(start, i + 2));
      i++;
      start = i + 1;
    } else if (ch === "\n" || ch === "\r" || ch === "\u0085" || ch === "\u2028" || ch === "\u2029") {
      out.push(text.slice(start, i + 1));
      start = i + 1;
    }
  }
  if (start < text.length) out.push(text.slice(start));
  return out;
}

function stripLineEnding(line) {
  return line.replace(/(?:\r\n|[\n\r\u0085\u2028\u2029])$/, "");
}

function lineBody(line) {
  return stripLineEnding(line).replace(/^\uFEFF/, "");
}

function lineIndent(body) {
  let n = 0;
  while (n < body.length && body[n] === " ") n++;
  return n;
}

function detectLineEnding(text) {
  const m = /\r\n|[\n\r\u0085\u2028\u2029]/.exec(text);
  return m ? m[0] : "\n";
}

function parseYamlDoubleQuoted(s, start) {
  let out = "";
  const simple = {
    0: "\0",
    a: "\x07",
    b: "\b",
    t: "\t",
    "\t": "\t",
    n: "\n",
    v: "\v",
    f: "\f",
    r: "\r",
    e: "\x1b",
    " ": " ",
    '"': '"',
    "/": "/",
    "\\": "\\",
    N: "\u0085",
    _: "\u00a0",
    L: "\u2028",
    P: "\u2029",
  };
  for (let i = start + 1; i < s.length; i++) {
    const ch = s[i];
    if (ch === '"') return { value: out, end: i + 1 };
    if (ch === "\\") {
      if (i + 1 >= s.length) return null;
      const esc = s[++i];
      if (esc in simple) {
        out += simple[esc];
        continue;
      }
      const hexLen = esc === "x" ? 2 : esc === "u" ? 4 : esc === "U" ? 8 : 0;
      if (hexLen) {
        const hex = s.slice(i + 1, i + 1 + hexLen);
        if (hex.length === hexLen && /^[0-9a-fA-F]+$/.test(hex)) {
          const cp = parseInt(hex, 16);
          if (cp <= 0x10ffff) {
            out += String.fromCodePoint(cp);
            i += hexLen;
            continue;
          }
        }
      }
      return null;
    }
    out += ch;
  }
  return null;
}

function parseYamlSingleQuoted(s, start) {
  let out = "";
  for (let i = start + 1; i < s.length; i++) {
    const ch = s[i];
    if (ch === "'") {
      if (s[i + 1] === "'") {
        out += "'";
        i++;
        continue;
      }
      return { value: out, end: i + 1 };
    }
    out += ch;
  }
  return null;
}

function parseTopLevelKeyLine(body, rootIndent) {
  if (body.length <= rootIndent) return null;
  for (let k = 0; k < rootIndent; k++) {
    if (body[k] !== " ") return null;
  }
  let pos = rootIndent;
  if (body[pos] === " " || body[pos] === "\t") return null;
  for (;;) {
    const m = /^(?:![^\s]*|&[^\s]+)(?:[ \t]+|$)/.exec(body.slice(pos));
    if (!m) break;
    pos += m[0].length;
  }
  if (/^-(?:[ \t]|$)/.test(body.slice(pos))) return null;
  let key = "";
  if (body[pos] === '"') {
    const q = parseYamlDoubleQuoted(body, pos);
    if (!q) return null;
    key = q.value;
    pos = q.end;
  } else if (body[pos] === "'") {
    const q = parseYamlSingleQuoted(body, pos);
    if (!q) return null;
    key = q.value;
    pos = q.end;
  } else {
    let colon = -1;
    for (let i = pos; i < body.length; i++) {
      const ch = body[i];
      if (ch === "#" && (i === pos || body[i - 1] === " " || body[i - 1] === "\t")) break;
      if (ch === ":" && (i + 1 >= body.length || body[i + 1] === " " || body[i + 1] === "\t")) {
        colon = i;
        break;
      }
    }
    if (colon < 0) return null;
    key = body.slice(pos, colon).replace(/[ \t]+$/, "");
    if (!key || /[\[\]{}]/.test(key)) return null;
    pos = colon;
  }
  while (pos < body.length && (body[pos] === " " || body[pos] === "\t")) pos++;
  if (body[pos] !== ":") return null;
  const after = body[pos + 1];
  if (after !== undefined && after !== " " && after !== "\t") return null;
  return { key, rest: body.slice(pos + 1) };
}

function detectRootIndent(lines) {
  for (let i = 0; i < lines.length; i++) {
    const body = lineBody(lines[i]);
    const trimmed = body.trim();
    if (!trimmed || trimmed.startsWith("#") || /^(?:---|\.\.\.)(?:\s|$)/.test(trimmed)) continue;
    return { indent: lineIndent(body), index: i };
  }
  return null;
}

function flowClosed(s) {
  const stack = [];
  let quote = "";
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    if (quote) {
      if (quote === '"' && ch === "\\") {
        i++;
        continue;
      }
      if (ch === quote) {
        if (quote === "'" && s[i + 1] === "'") {
          i++;
          continue;
        }
        quote = "";
      }
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
    } else if (ch === "#" && i > 0 && (s[i - 1] === " " || s[i - 1] === "\t")) {
      break;
    } else if (ch === "[" || ch === "{") {
      stack.push(ch);
    } else if (ch === "]" || ch === "}") {
      if (!stack.length) return false;
      stack.pop();
      if (!stack.length) return true;
    }
  }
  return false;
}

function splitFlowSequence(inner) {
  const items = [];
  let cur = "";
  let quote = "";
  for (let i = 0; i < inner.length; i++) {
    const ch = inner[i];
    if (quote) {
      cur += ch;
      if (ch === "\\" && quote === "\"" && i + 1 < inner.length) {
        cur += inner[++i];
      } else if (ch === quote) {
        quote = "";
      }
      continue;
    }
    if (ch === "\"" || ch === "'") {
      quote = ch;
      cur += ch;
    } else if (ch === ",") {
      const val = unquoteYamlScalar(cur);
      if (val) items.push(val);
      cur = "";
    } else {
      cur += ch;
    }
  }
  const tail = unquoteYamlScalar(cur);
  if (tail) items.push(tail);
  return items;
}

function findTopLevelKeyRange(lines, keyName) {
  const rootInfo = detectRootIndent(lines);
  if (!rootInfo) return null;
  const rootIndent = rootInfo.indent;
  const lower = keyName.toLowerCase();
  for (let i = rootInfo.index; i < lines.length; i++) {
    const body = lineBody(lines[i]);
    const parsed = parseTopLevelKeyLine(body, rootIndent);
    if (!parsed || parsed.key.toLowerCase() !== lower) continue;
    const rest = parsed.rest;
    const commentIdx = findInlineComment(rest);
    const comment = commentIdx >= 0 ? "  " + rest.slice(commentIdx).trim() : "";
    let valueText = (commentIdx >= 0 ? rest.slice(0, commentIdx) : rest).trim();
    // Node properties (tags/anchors) may precede the value, e.g. "disabledExtensions: !!seq".
    for (;;) {
      const m = /^(?:![^\s]*|&[^\s]+)(?:[ \t]+|$)/.exec(valueText);
      if (!m) break;
      valueText = valueText.slice(m[0].length).trim();
    }
    if (valueText.startsWith("[") || valueText.startsWith("{")) {
      let end = i + 1;
      let joined = valueText;
      while (!flowClosed(joined) && end < lines.length) {
        joined += " " + lineBody(lines[end]).trim();
        end++;
      }
      let flowComment = comment;
      if (!flowComment && end > i + 1) {
        const last = lineBody(lines[end - 1]);
        const close = Math.max(last.lastIndexOf("]"), last.lastIndexOf("}"));
        if (close >= 0) {
          const tail = last.slice(close + 1);
          const at = findInlineComment(tail);
          if (at >= 0) flowComment = "  " + tail.slice(at).trim();
        }
      }
      return { key: parsed.key, start: i, stop: end, comment: flowComment, rawVal: joined, rootIndent, flow: true };
    }
    if (valueText) {
      if (/^[|>]/.test(valueText)) {
        let end = i + 1;
        while (end < lines.length) {
          const nb = lineBody(lines[end]);
          if (!nb.trim() || lineIndent(nb) > rootIndent) {
            end++;
            continue;
          }
          break;
        }
        return { key: parsed.key, start: i, stop: end, comment, rawVal: valueText, rootIndent, flow: false };
      }
      return { key: parsed.key, start: i, stop: i + 1, comment, rawVal: valueText, rootIndent, flow: false };
    }
    // Block sequence or empty value: scan following lines, accepting indented
    // content, indentless sequence items, and comments/blank lines that sit
    // between them. Trailing comments stay outside the replaced range.
    let stop = i + 1;
    for (let j = i + 1; j < lines.length; j++) {
      const nb = lineBody(lines[j]);
      const trimmed = nb.trim();
      if (!trimmed || trimmed.startsWith("#")) continue;
      const ind = lineIndent(nb);
      const indentlessItem = ind === rootIndent && /^-(?:[ \t]|$)/.test(nb.slice(rootIndent));
      if (ind > rootIndent || indentlessItem) {
        stop = j + 1;
        continue;
      }
      break;
    }
    return { key: parsed.key, start: i, stop, comment, rawVal: "", rootIndent, flow: false };
  }
  return null;
}

export function parseProjectDisabledExtensions(yamlText) {
  if (!yamlText) return [];
  const text = yamlText.replace(/^\uFEFF/, "");
  if (!text.trim()) return [];

  const bunYaml = globalThis.Bun?.YAML;
  if (bunYaml?.parse) {
    try {
      const parsed = bunYaml.parse(text);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        for (const [k, v] of Object.entries(parsed)) {
          if (k.toLowerCase() === DISABLED_KEY.toLowerCase()) {
            return Array.isArray(v) ? v.filter((x) => typeof x === "string") : [];
          }
        }
        return [];
      }
    } catch {
      // Fall through to line parser.
    }
  }

  const lines = splitLinesPreserve(text);
  const found = findTopLevelKeyRange(lines, DISABLED_KEY);
  if (!found) return [];
  if (found.rawVal.startsWith("[")) {
    const start = found.rawVal.indexOf("[");
    const close = found.rawVal.lastIndexOf("]");
    if (close <= start) return [];
    return splitFlowSequence(found.rawVal.slice(start + 1, close));
  }
  const out = [];
  for (let i = found.start + 1; i < found.stop; i++) {
    const body = lineBody(lines[i]);
    const m = /^[ \t]*-[ \t]+(.*)$/.exec(body);
    if (m) {
      const val = unquoteYamlScalar(m[1]);
      if (val) out.push(val);
    }
  }
  return out;
}

export function extractMcpDisabledNames(entries) {
  const seen = new Set();
  for (const entry of entries ?? []) {
    if (typeof entry !== "string" || !entry.startsWith(MCP_PREFIX)) continue;
    const name = entry.slice(MCP_PREFIX.length);
    if (name) seen.add(name);
  }
  return [...seen].sort();
}

export function parseProjectDisabledMcps(yamlText) {
  return extractMcpDisabledNames(parseProjectDisabledExtensions(yamlText));
}

function parseYamlDoc(text) {
  const bunYaml = globalThis.Bun?.YAML;
  if (!bunYaml?.parse) return { available: false, ok: false, value: undefined };
  try {
    return { available: true, ok: true, value: bunYaml.parse(text.replace(/^\uFEFF/, "")) };
  } catch {
    return { available: true, ok: false, value: undefined };
  }
}

function hasDisabledKey(parsed) {
  return Boolean(
    parsed &&
      typeof parsed === "object" &&
      !Array.isArray(parsed) &&
      Object.keys(parsed).some((k) => k.toLowerCase() === DISABLED_KEY.toLowerCase()),
  );
}

function validateProjectConfigUpdate(source, out, merged) {
  const parsed = parseYamlDoc(out);
  if (!parsed.available) return true;
  if (!parsed.ok) return false;
  const value = parsed.value;
  if (merged.length === 0) {
    if (value == null) {
      // Empty or comment-only output is fine.
    } else if (typeof value === "object" && !Array.isArray(value)) {
      if (hasDisabledKey(value)) return false;
    } else {
      return false;
    }
  } else {
    if (!value || typeof value !== "object" || Array.isArray(value)) return false;
    const entry = Object.entries(value).find(([k]) => k.toLowerCase() === DISABLED_KEY.toLowerCase());
    if (!entry) return false;
    const got = entry[1];
    if (!Array.isArray(got) || got.length !== merged.length) return false;
    for (let i = 0; i < merged.length; i++) {
      if (got[i] !== merged[i]) return false;
    }
  }
  const src = parseYamlDoc(source);
  if (
    src.available &&
    src.ok &&
    src.value &&
    typeof src.value === "object" &&
    !Array.isArray(src.value) &&
    value &&
    typeof value === "object" &&
    !Array.isArray(value)
  ) {
    const strip = (o) => {
      const c = {};
      for (const [k, v] of Object.entries(o)) {
        if (k.toLowerCase() !== DISABLED_KEY.toLowerCase()) c[k] = v;
      }
      return c;
    };
    try {
      if (JSON.stringify(strip(src.value)) !== JSON.stringify(strip(value))) return false;
    } catch {
      return false;
    }
  }
  return true;
}

function rewriteProjectConfigDisabledMcps(source, merged) {
  const bunYaml = globalThis.Bun?.YAML;
  if (!bunYaml?.parse || !bunYaml?.stringify) return null;
  const parsed = parseYamlDoc(source);
  if (!parsed.ok) return null;
  let root = parsed.value;
  if (root == null) root = {};
  if (typeof root !== "object" || Array.isArray(root)) return null;
  const next = {};
  let replaced = false;
  for (const [k, v] of Object.entries(root)) {
    if (k.toLowerCase() === DISABLED_KEY.toLowerCase()) {
      replaced = true;
      if (merged.length > 0) next[k] = merged.slice();
    } else {
      next[k] = v;
    }
  }
  if (!replaced && merged.length > 0) next[DISABLED_KEY] = merged.slice();
  if (Object.keys(next).length === 0) return "";
  let out;
  try {
    out = bunYaml.stringify(next);
  } catch {
    return null;
  }
  if (typeof out !== "string") return null;
  return out.endsWith("\n") ? out : out + "\n";
}

function lineEditProjectConfig(source, merged, found, lines, end, rootInfo, srcDoc, sourceIsBlank) {
  const finalize = (nextLines) => {
    const out = nextLines.join("");
    return out.replace(/^\uFEFF/, "").trim() === "" ? "" : out;
  };

  if (!found) {
    if (merged.length === 0) {
      if (sourceIsBlank) return source;
      // Only report a no-op when the document really parses as a mapping
      // without this key; otherwise let the structured path handle it.
      const value = srcDoc.available && srcDoc.ok ? srcDoc.value : null;
      if (srcDoc.available && srcDoc.ok && value && typeof value === "object" && !Array.isArray(value) && !hasDisabledKey(value)) {
        return source;
      }
      return null;
    }
    if (!sourceIsBlank) {
      if (srcDoc.available && !srcDoc.ok) return null;
      if (rootInfo && rootInfo.indent > 0) return null;
      if (srcDoc.available && srcDoc.ok) {
        const value = srcDoc.value;
        if (value != null && (typeof value !== "object" || Array.isArray(value) || hasDisabledKey(value))) return null;
      }
    }
    if (lines.length > 0) {
      const last = lines.at(-1);
      if (!/(?:\r\n|[\n\r\u0085\u2028\u2029])$/.test(last)) lines[lines.length - 1] = last + end;
      if (lineBody(lines.at(-1)).trim() !== "") lines.push(end);
    }
    lines.push(`${DISABLED_KEY}:${end}`);
    for (const item of merged) lines.push(`  - ${formatYamlScalar(item)}${end}`);
    return finalize(lines);
  }

  if (merged.length === 0) {
    lines.splice(found.start, found.stop - found.start);
    if (found.start > 0 && found.start <= lines.length && lineBody(lines[found.start - 1]).trim() === "") {
      if (found.start === lines.length || lineBody(lines[found.start]).trim() === "") {
        lines.splice(found.start - 1, 1);
      }
    }
    return finalize(lines);
  }

  // Preserve standalone comments that lived inside the old block.
  const inner = [];
  for (let i = found.start + 1; i < found.stop; i++) {
    if (lineBody(lines[i]).trim().startsWith("#")) inner.push(stripLineEnding(lines[i]) + end);
  }
  const block = [`${found.key}:${found.comment}${end}`, ...inner];
  for (const item of merged) block.push(`  - ${formatYamlScalar(item)}${end}`);
  lines.splice(found.start, found.stop - found.start, ...block);
  return finalize(lines);
}

export function updateProjectConfigDisabledMcps(yamlText, disabledNames) {
  const source = typeof yamlText === "string" ? yamlText : "";
  const existing = parseProjectDisabledExtensions(source);
  const seen = new Set();
  const merged = [];
  for (const entry of existing) {
    if (entry.startsWith(MCP_PREFIX)) continue;
    if (entry && !seen.has(entry)) {
      seen.add(entry);
      merged.push(entry);
    }
  }
  const cleanMcp = [...new Set((disabledNames ?? []).map((s) => String(s).trim()).filter(Boolean))].sort();
  for (const name of cleanMcp) {
    const key = MCP_PREFIX + name;
    if (!seen.has(key)) {
      seen.add(key);
      merged.push(key);
    }
  }

  const lines = splitLinesPreserve(source);
  const found = findTopLevelKeyRange(lines, DISABLED_KEY);
  const end = detectLineEnding(source);
  const rootInfo = detectRootIndent(lines);
  const srcDoc = parseYamlDoc(source);
  const sourceIsBlank = source.replace(/^\uFEFF/, "").trim() === "";
  const unresolved = () =>
    new Error(t("无法安全更新 .omp/config.yml，请手动编辑", "Unable to update .omp/config.yml safely; edit it by hand"));

  // Never rewrite a config that does not parse as YAML: the user may have a
  // typo elsewhere, and a "successful" reset would hide it or drop data.
  if (!sourceIsBlank && srcDoc.available && !srcDoc.ok) throw unresolved();

  let out = lineEditProjectConfig(source, merged, found, lines, end, rootInfo, srcDoc, sourceIsBlank);
  if (out === null) {
    out = rewriteProjectConfigDisabledMcps(source, merged);
    if (out === null) throw unresolved();
  }
  if (out === source) return source;
  if (!validateProjectConfigUpdate(source, out, merged)) {
    const fallback = rewriteProjectConfigDisabledMcps(source, merged);
    if (fallback === null || !validateProjectConfigUpdate(source, fallback, merged)) throw unresolved();
    out = fallback;
  }
  return out;
}

function readJsonSafe(path) {
  try {
    if (!existsSync(path)) return null;
    const raw = readFileSync(path, "utf8").replace(/^\uFEFF/, "");
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : null;
  } catch {
    return null;
  }
}

function readTextSafe(path) {
  try {
    return existsSync(path) ? readFileSync(path, "utf8") : "";
  } catch {
    return "";
  }
}

function readTextStrict(path) {
  try {
    return readFileSync(path, "utf8");
  } catch (err) {
    if (err && typeof err === "object" && err.code === "ENOENT") return "";
    throw err;
  }
}

export function discoverProjectMcpServers(cwd, agentDir = ompAgentDir(), loaded = []) {
  const entries = new Map();
  const get = (name) => {
    let e = entries.get(name);
    if (!e) {
      e = { name, hasUser: false, userDisabled: false, hasProject: false, projectDisabled: false };
      entries.set(name, e);
    }
    return e;
  };

  const userDisabledServers = new Set();
  if (agentDir) {
    for (const filename of ["mcp.json", ".mcp.json"]) {
      const cfg = readJsonSafe(join(agentDir, filename));
      if (!cfg) continue;
      if (Array.isArray(cfg.disabledServers)) {
        for (const d of cfg.disabledServers) {
          if (typeof d === "string" && d) userDisabledServers.add(d);
        }
      }
      if (cfg.mcpServers && typeof cfg.mcpServers === "object" && !Array.isArray(cfg.mcpServers)) {
        for (const [srvName, srv] of Object.entries(cfg.mcpServers)) {
          if (!srvName) continue;
          const e = get(srvName);
          if (!e.hasUser) {
            e.hasUser = true;
            e.userDisabled = Boolean(srv && typeof srv === "object" && srv.enabled === false);
          }
        }
      }
    }
  }

  if (cwd) {
    const projectFiles = [
      join(cwd, ".omp", "mcp.json"),
      join(cwd, ".omp", ".mcp.json"),
      join(cwd, "mcp.json"),
      join(cwd, ".mcp.json"),
    ];
    for (const file of projectFiles) {
      const cfg = readJsonSafe(file);
      if (!cfg) continue;
      if (cfg.mcpServers && typeof cfg.mcpServers === "object" && !Array.isArray(cfg.mcpServers)) {
        for (const [srvName, srv] of Object.entries(cfg.mcpServers)) {
          if (!srvName) continue;
          const e = get(srvName);
          if (!e.hasProject) {
            e.hasProject = true;
            e.projectDisabled = Boolean(srv && typeof srv === "object" && srv.enabled === false);
          }
        }
      }
    }
  }

  const globalDisabledExt = new Set(
    agentDir ? parseProjectDisabledMcps(readTextSafe(join(agentDir, "config.yml"))) : [],
  );
  const projectDisabledList = cwd ? parseProjectDisabledMcps(readTextSafe(projectConfigPath(cwd))) : [];
  const projectDisabledSet = new Set(projectDisabledList);
  for (const name of projectDisabledSet) get(name);

  const loadedSet = new Set();
  for (const name of loaded ?? []) {
    if (name) {
      loadedSet.add(name);
      get(name);
    }
  }

  return [...entries.values()]
    .map((e) => {
      const source = e.hasProject ? "project" : e.hasUser ? "user" : "runtime";
      let globalDisabled = false;
      let projectJsonDisabled = false;
      if (globalDisabledExt.has(e.name) || userDisabledServers.has(e.name)) {
        globalDisabled = true;
      } else if (e.hasProject) {
        projectJsonDisabled = e.projectDisabled;
      } else if (e.hasUser) {
        globalDisabled = e.userDisabled;
      }
      return {
        name: e.name,
        source,
        globalDisabled,
        projectDisabled: projectDisabledSet.has(e.name),
        projectJsonDisabled,
        loaded: loadedSet.has(e.name),
      };
    })
    .sort((a, b) => {
      const la = a.name.toLowerCase();
      const lb = b.name.toLowerCase();
      return la < lb ? -1 : la > lb ? 1 : a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
    });
}

function isInsideRoot(root, target) {
  const rel = relative(root, target);
  return rel !== "" && !rel.startsWith("..") && !isAbsolute(rel);
}

function assertProjectPathSafe(path, root, label) {
  let st;
  try {
    st = lstatSync(path);
  } catch (err) {
    if (err && typeof err === "object" && err.code === "ENOENT") return;
    throw err;
  }
  if (st.isSymbolicLink()) {
    throw new Error(t(`拒绝写入符号链接：${label}`, `Refusing to write through a symlink: ${label}`));
  }
  let real;
  try {
    real = realpathSync(path);
  } catch (err) {
    if (err && typeof err === "object" && err.code === "ENOENT") return;
    throw err;
  }
  if (!isInsideRoot(root, real)) {
    throw new Error(t(`拒绝写入项目目录之外的路径：${label}`, `Refusing to write outside the project: ${label}`));
  }
}

export function saveProjectDisabledMcps(cwd, disabledNames) {
  if (!cwd) throw new Error(t("未找到项目目录", "Project directory is unavailable"));
  const root = realpathSync(cwd);
  const ompDir = join(cwd, ".omp");
  const file = join(cwd, ".omp", "config.yml");
  assertProjectPathSafe(ompDir, root, ".omp");
  assertProjectPathSafe(file, root, ".omp/config.yml");
  const current = readTextStrict(file);
  const next = updateProjectConfigDisabledMcps(current, disabledNames);
  if (next === current) return;
  if (next === "") {
    try {
      unlinkSync(file);
    } catch (err) {
      if (!(err && typeof err === "object" && err.code === "ENOENT")) throw err;
    }
    return;
  }
  if (!existsSync(ompDir)) mkdirSync(ompDir, { recursive: true });
  // Re-check after creating .omp in case it appeared as a link meanwhile.
  assertProjectPathSafe(ompDir, root, ".omp");
  assertProjectPathSafe(file, root, ".omp/config.yml");
  let mode = 0o600;
  try {
    const st = lstatSync(file);
    if (st.isFile() && (st.mode & 0o777) !== 0) mode = st.mode & 0o777;
  } catch (err) {
    if (!(err && typeof err === "object" && err.code === "ENOENT")) throw err;
  }
  const tmp = `${file}.${process.pid}.${Date.now().toString(36)}.${Math.random().toString(36).slice(2, 8)}.tmp`;
  try {
    writeFileSync(tmp, next, { encoding: "utf8", mode, flag: "wx" });
    try {
      chmodSync(tmp, mode);
    } catch {
      // Best effort where chmod is restricted.
    }
    renameSync(tmp, file);
  } catch (err) {
    try {
      unlinkSync(tmp);
    } catch {
      // Ignore cleanup failure.
    }
    throw err;
  }
}

export function computeMcpToolSync(
  allTools,
  activeTools,
  disabledNames,
  hiddenByPmcp = new Set(),
  isToolAllowed,
) {
  const disabledSet = new Set((disabledNames ?? []).filter(Boolean));
  const toolByName = new Map();
  for (const tool of allTools ?? []) {
    if (tool?.name) toolByName.set(tool.name, tool);
  }
  const active = Array.isArray(activeTools) ? activeTools : [];
  const activeSet = new Set(active);
  const nextHidden = new Set();
  const nextActive = [];
  const keptSet = new Set();

  for (const name of active) {
    const srv = toolByName.get(name)?.mcpServerName;
    if (typeof srv === "string" && disabledSet.has(srv)) {
      nextHidden.add(name);
      continue;
    }
    if (!keptSet.has(name)) {
      keptSet.add(name);
      nextActive.push(name);
    }
  }

  for (const name of hiddenByPmcp) {
    if (keptSet.has(name)) continue;
    const tool = toolByName.get(name);
    if (!tool) continue;
    const srv = tool.mcpServerName;
    if (typeof srv === "string" && disabledSet.has(srv)) {
      nextHidden.add(name);
      continue;
    }
    if (typeof isToolAllowed === "function" && !isToolAllowed(tool)) {
      continue;
    }
    keptSet.add(name);
    nextActive.push(name);
  }

  const changed =
    nextActive.length !== active.length || nextActive.some((name, i) => name !== active[i]);

  return { nextActive, changed, hiddenByPmcp: nextHidden, activeSet };
}

function atomicWrite(path, content) {
  const tmp = path + ".tmp";
  writeFileSync(tmp, content, "utf8");
  renameSync(tmp, path);
}

function loadedServerNames(pi) {
  const seen = new Set();
  for (const tool of pi.getAllTools?.() ?? []) {
    if (typeof tool?.mcpServerName === "string" && tool.mcpServerName) {
      seen.add(tool.mcpServerName);
    }
  }
  return [...seen].sort();
}

function cleanNoticeText(s) {
  return String(s ?? "")
    .replace(/\r\n?/g, "\n")
    .replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F-\u009F]/g, "")
    .replace(/\p{Cf}/gu, "")
    .replace(/\t/g, " ");
}

function cleanName(s) {
  return String(s ?? "")
    .replace(/[\p{Cc}\p{Cf}]/gu, "")
    .replace(/\s+/g, " ")
    .trim();
}

function formatStatusLines(items, env = process.env) {
  if (items.length === 0) {
    return t("未发现 MCP 服务器。", "No MCP servers found.", env);
  }
  return items
    .map((item) => {
      const checked = !item.projectDisabled && !item.globalDisabled && !item.projectJsonDisabled;
      const box = checked ? "☑" : "☐";
      let status;
      if (item.globalDisabled && !item.projectDisabled) {
        status = t("全局已禁用", "disabled globally", env);
      } else if (item.projectDisabled) {
        status = t("本项目已禁用", "disabled here", env);
      } else if (item.projectJsonDisabled) {
        status = t("项目配置已禁用", "disabled in mcp.json", env);
      } else if (!item.loaded) {
        status = t("已启用 · 需重载", "enabled · reload", env);
      } else {
        status = t("已启用", "enabled", env);
      }
      return `${box} ${cleanName(item.name)}  (${status})`;
    })
    .join("\n");
}

function usageText(env = process.env) {
  return [
    t("用法：", "Usage:"),
    "  /pmcp                  " + t("打开设置页的项目 MCP 标签", "Open Project MCP in Settings", env),
    "  /pmcp list             " + t("查看项目 MCP 状态", "List project MCP status", env),
    "  /pmcp off <name...>    " + t("在本项目中禁用指定 MCP", "Disable MCP(s) in this project", env),
    "  /pmcp on <name...>     " + t("在本项目中重新启用指定 MCP", "Enable MCP(s) in this project", env),
    "  /pmcp only <name...>   " + t("仅保留指定 MCP（其余写入黑名单）", "Keep only listed MCP(s) via blacklist", env),
    "  /pmcp reset            " + t("清空本项目 MCP 黑名单", "Clear project MCP blacklist", env),
  ].join("\n");
}

export function installProjectMcp(pi, channel, options = {}) {
  let hiddenByPmcp = new Set();
  let lastPublishedLoaded = "";

  const publishLoadedState = () => {
    if (!channel) return;
    const loaded = loadedServerNames(pi);
    const key = JSON.stringify(loaded);
    if (key === lastPublishedLoaded) return;
    try {
      atomicWrite(channel + ".mcp-state", JSON.stringify({ loaded }));
      lastPublishedLoaded = key;
    } catch {
      // Launcher may have closed.
    }
  };

  const applyDisabledList = async (disabledNames) => {
    const allTools = pi.getAllTools?.() ?? [];
    const activeTools = pi.getActiveTools?.() ?? [];
    const isAllowed = typeof options.isToolAllowed === "function"
      ? (tool) => options.isToolAllowed(tool, disabledNames)
      : undefined;
    const sync = computeMcpToolSync(allTools, activeTools, disabledNames, hiddenByPmcp, isAllowed);
    hiddenByPmcp = sync.hiddenByPmcp;
    if (sync.changed) {
      await Promise.resolve(pi.setActiveTools?.(sync.nextActive)).catch(() => {});
    }
    if (typeof options.onSync === "function") {
      await Promise.resolve(options.onSync(disabledNames)).catch(() => {});
    }
  };

  const notifySync = () => {
    if (!channel) return;
    try {
      atomicWrite(channel + ".mcp-sync", "sync");
    } catch {
      // Ignore launcher disappearance.
    }
  };

  const onBind = (_ev, ctx) => {
    if (ctx?.mode !== "tui" || ctx?.agent?.kind !== "main") return;
    publishLoadedState();
  };
  pi.on?.("session_start", onBind);
  pi.on?.("session_switch", onBind);

  pi.registerCommand?.("pmcp", {
    description: t("管理当前项目的 MCP 服务器黑名单", "Manage project MCP server blacklist"),
    handler: async (args, ctx) => {
      const tokens = String(args ?? "").trim().split(/\s+/).filter(Boolean);
      const cwd = ctx?.sessionManager?.getCwd?.() || process.cwd();
      const loaded = loadedServerNames(pi);
      const notify = (msg, level = "info") => ctx?.ui?.notify?.(cleanNoticeText(msg), level);
      const show = (list) => list.map(cleanName).join(", ");

      if (tokens.length === 0) {
        if (channel && ctx?.mode === "tui" && ctx?.agent?.kind === "main") {
          try {
            atomicWrite(channel + ".toggle", "mcp");
            publishLoadedState();
            return;
          } catch {
            // Fall through to status text.
          }
        }
        notify(formatStatusLines(discoverProjectMcpServers(cwd, ompAgentDir(), loaded)));
        return;
      }

      const cmd = tokens[0].toLowerCase();
      const names = tokens.slice(1);
      const loadedSet = new Set(loaded);

      if (cmd === "list" || cmd === "status") {
        notify(formatStatusLines(discoverProjectMcpServers(cwd, ompAgentDir(), loaded)));
        return;
      }

      if (cmd === "help" || cmd === "-h" || cmd === "--help") {
        notify(usageText());
        return;
      }

      let currentDisabled;
      try {
        currentDisabled = parseProjectDisabledMcps(readTextStrict(projectConfigPath(cwd)));
      } catch (err) {
        notify(t("读取 .omp/config.yml 失败：", "Failed to read .omp/config.yml: ") + String(err), "error");
        return;
      }
      const stillDisabledIn = (list) => {
        const after = new Map(discoverProjectMcpServers(cwd, ompAgentDir(), loaded).map((s) => [s.name, s]));
        return list.filter((n) => {
          const it = after.get(n);
          return Boolean(it && (it.globalDisabled || it.projectDisabled || it.projectJsonDisabled));
        });
      };

      if (cmd === "off" || cmd === "disable") {
        if (names.length === 0) {
          notify(t("请指定要禁用的 MCP 名称：/pmcp off <name...>", "Specify MCP name(s): /pmcp off <name...>"), "warning");
          return;
        }
        const next = [...new Set([...currentDisabled, ...names])].sort();
        try {
          saveProjectDisabledMcps(cwd, next);
        } catch (err) {
          notify(t("写入 .omp/config.yml 失败：", "Failed to update .omp/config.yml: ") + String(err), "error");
          return;
        }
        await applyDisabledList(next);
        notifySync();
        notify(t("已在本项目禁用：", "Disabled in project: ") + show(names));
        return;
      }

      if (cmd === "on" || cmd === "enable") {
        if (names.length === 0) {
          notify(t("请指定要启用的 MCP 名称：/pmcp on <name...>", "Specify MCP name(s): /pmcp on <name...>"), "warning");
          return;
        }
        const removeSet = new Set(names);
        const next = currentDisabled.filter((n) => !removeSet.has(n));
        try {
          saveProjectDisabledMcps(cwd, next);
        } catch (err) {
          notify(t("写入 .omp/config.yml 失败：", "Failed to update .omp/config.yml: ") + String(err), "error");
          return;
        }
        await applyDisabledList(next);
        notifySync();
        const stillDisabled = stillDisabledIn(names);
        const enabled = names.filter((n) => !stillDisabled.includes(n));
        const needReload = enabled.filter((n) => !loadedSet.has(n));
        const parts = [];
        if (enabled.length > 0) {
          let msg = t("已重新启用：", "Re-enabled: ") + show(enabled);
          if (needReload.length > 0) {
            msg +=
              t("（新开标签页或运行 /reload 后连接：", " (open a new tab or run /reload to connect: ") +
              show(needReload) +
              ")";
          }
          parts.push(msg);
        }
        if (stillDisabled.length > 0) {
          parts.push(t("仍被配置禁用：", "Still disabled by config: ") + show(stillDisabled));
        }
        notify(parts.join(t("；", "; ")));
        return;
      }

      if (cmd === "only") {
        if (names.length === 0) {
          notify(t("请指定要保留的 MCP 名称：/pmcp only <name...>", "Specify MCP name(s) to keep: /pmcp only <name...>"), "warning");
          return;
        }
        const keep = new Set(names);
        const all = discoverProjectMcpServers(cwd, ompAgentDir(), loaded);
        const next = all.map((s) => s.name).filter((n) => !keep.has(n)).sort();
        try {
          saveProjectDisabledMcps(cwd, next);
        } catch (err) {
          notify(t("写入 .omp/config.yml 失败：", "Failed to update .omp/config.yml: ") + String(err), "error");
          return;
        }
        await applyDisabledList(next);
        notifySync();
        const stillDisabled = stillDisabledIn(names);
        const enabled = names.filter((n) => !stillDisabled.includes(n));
        const needReload = enabled.filter((n) => !loadedSet.has(n));
        let msg = t("已仅保留：", "Keeping only: ") + show(names);
        if (next.length > 0) msg += t("（已禁用：", " (disabled: ") + show(next) + ")";
        if (needReload.length > 0) {
          msg += t("；新开标签页或 /reload 后连接：", "; open a new tab or run /reload to connect: ") + show(needReload);
        }
        if (stillDisabled.length > 0) {
          msg += t("；仍被配置禁用：", "; still disabled by config: ") + show(stillDisabled);
        }
        notify(msg);
        return;
      }

      if (cmd === "reset") {
        try {
          saveProjectDisabledMcps(cwd, []);
        } catch (err) {
          notify(t("写入 .omp/config.yml 失败：", "Failed to update .omp/config.yml: ") + String(err), "error");
          return;
        }
        await applyDisabledList([]);
        notifySync();
        const stillDisabled = stillDisabledIn(currentDisabled);
        const cleared = currentDisabled.filter((n) => !stillDisabled.includes(n));
        const needReload = cleared.filter((n) => !loadedSet.has(n));
        const parts = [];
        if (cleared.length > 0 || stillDisabled.length === 0) {
          let msg = t("已清空本项目 MCP 黑名单。", "Cleared project MCP blacklist.");
          if (needReload.length > 0) {
            msg =
              t(
                "已清空本项目 MCP 黑名单（新开标签页或运行 /reload 后连接：",
                "Cleared project MCP blacklist (open a new tab or run /reload to connect: ",
              ) +
              show(needReload) +
              ")";
          }
          parts.push(msg);
        }
        if (stillDisabled.length > 0) {
          parts.push(t("仍被配置禁用：", "Still disabled by config: ") + show(stillDisabled));
        }
        notify(parts.join(t("；", "; ")));
        return;
      }

      notify(t("未知子命令：", "Unknown subcommand: ") + cmd + "\n" + usageText(), "warning");
    },
  });

  return {
    poll() {
      publishLoadedState();
      if (!channel) return;
      const reqPath = channel + ".mcp";
      if (!existsSync(reqPath)) return;
      try {
        const readPath = reqPath + ".read";
        renameSync(reqPath, readPath);
        const raw = readFileSync(readPath, "utf8");
        unlinkSync(readPath);
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed?.disabled)) {
          void applyDisabledList(parsed.disabled.filter((x) => typeof x === "string"));
        }
      } catch {
        // Channel disappeared during poll.
      }
    },
  };
}
