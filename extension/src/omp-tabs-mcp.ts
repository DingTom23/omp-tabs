// Project-level MCP blacklist manager and /pmcp slash command for OMP Tabs.
import {
  existsSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  renameSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";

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

function formatYamlScalar(value) {
  const s = String(value);
  if (
    s === "" ||
    /^[\s"'[\]{}&*!|>%@`?,:-]/.test(s) ||
    /[\s]$/.test(s) ||
    /[:#]\s/.test(s) ||
    /[\r\n\t]/.test(s) ||
    /^(?:true|false|null|yes|no|on|off|~|-?\d+(?:\.\d+)?)$/i.test(s)
  ) {
    return JSON.stringify(s);
  }
  return s;
}

function splitLinesPreserve(text) {
  if (!text) return [];
  const out = [];
  let start = 0;
  for (let i = 0; i < text.length; i++) {
    if (text[i] === "\n") {
      out.push(text.slice(start, i + 1));
      start = i + 1;
    }
  }
  if (start < text.length) out.push(text.slice(start));
  return out;
}

function stripLineEnding(line) {
  return line.replace(/\r?\n$/, "");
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
  const lower = keyName.toLowerCase();
  for (let i = 0; i < lines.length; i++) {
    const clean = stripLineEnding(lines[i]).replace(/^\uFEFF/, "");
    const m = /^([A-Za-z0-9_.-]+):(.*)$/.exec(clean);
    if (!m || m[1].toLowerCase() !== lower) continue;
    const key = m[1];
    const rest = m[2];
    const commentIdx = findInlineComment(rest);
    const comment = commentIdx >= 0 ? "  " + rest.slice(commentIdx).trim() : "";
    const rawVal = (commentIdx >= 0 ? rest.slice(0, commentIdx) : rest).trim();
    if (rawVal.startsWith("[")) {
      // Single-line flow sequence (or multi-line flow sequence).
      let end = i + 1;
      let joined = rawVal;
      while (!joined.includes("]") && end < lines.length) {
        joined += " " + stripLineEnding(lines[end]).trim();
        end++;
      }
      return { key, start: i, stop: end, comment, rawVal: joined };
    }
    if (rawVal) {
      return { key, start: i, stop: i + 1, comment, rawVal };
    }
    // Block sequence (or empty value).
    let stop = i + 1;
    for (let j = i + 1; j < lines.length; j++) {
      const body = stripLineEnding(lines[j]);
      const trimmed = body.trim();
      if (!trimmed) {
        // Peek ahead: only include blank line if another indented item follows.
        let k = j + 1;
        while (k < lines.length && !stripLineEnding(lines[k]).trim()) k++;
        if (k < lines.length && /^[ \t]+(?:-|#)/.test(stripLineEnding(lines[k]))) {
          stop = j + 1;
          continue;
        }
        break;
      }
      if (/^[ \t]+/.test(body)) {
        stop = j + 1;
        continue;
      }
      break;
    }
    return { key, start: i, stop, comment, rawVal: "" };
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
    const body = stripLineEnding(lines[i]);
    const m = /^[ \t]+-[ \t]+(.*)$/.exec(body);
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

  const end = source.includes("\r\n") ? "\r\n" : "\n";
  const lines = splitLinesPreserve(source);
  const found = findTopLevelKeyRange(lines, DISABLED_KEY);

  const finalize = (nextLines) => {
    const out = nextLines.join("");
    return out.replace(/^\uFEFF/, "").trim() === "" ? "" : out;
  };

  if (!found) {
    if (merged.length === 0) return source;
    if (lines.length > 0) {
      const last = lines.at(-1);
      if (!last.endsWith("\n")) lines[lines.length - 1] = last + end;
      if (stripLineEnding(lines.at(-1)).replace(/^\uFEFF/, "").trim() !== "") {
        lines.push(end);
      }
    }
    lines.push(`${DISABLED_KEY}:${end}`);
    for (const item of merged) lines.push(`  - ${formatYamlScalar(item)}${end}`);
    return finalize(lines);
  }

  if (merged.length === 0) {
    lines.splice(found.start, found.stop - found.start);
    if (found.start > 0 && found.start <= lines.length && stripLineEnding(lines[found.start - 1]).trim() === "") {
      if (found.start === lines.length || stripLineEnding(lines[found.start]).trim() === "") {
        lines.splice(found.start - 1, 1);
      }
    }
    return finalize(lines);
  }

  const block = [`${found.key}:${found.comment}${end}`];
  for (const item of merged) block.push(`  - ${formatYamlScalar(item)}${end}`);
  lines.splice(found.start, found.stop - found.start, ...block);
  return finalize(lines);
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
      if (globalDisabledExt.has(e.name) || userDisabledServers.has(e.name)) {
        globalDisabled = true;
      } else if (e.hasProject) {
        globalDisabled = e.projectDisabled;
      } else if (e.hasUser) {
        globalDisabled = e.userDisabled;
      }
      return {
        name: e.name,
        source,
        globalDisabled,
        projectDisabled: projectDisabledSet.has(e.name),
        loaded: loadedSet.has(e.name),
      };
    })
    .sort((a, b) => {
      const la = a.name.toLowerCase();
      const lb = b.name.toLowerCase();
      return la < lb ? -1 : la > lb ? 1 : a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
    });
}

export function saveProjectDisabledMcps(cwd, disabledNames) {
  let file = projectConfigPath(cwd);
  if (!file) throw new Error(t("未找到项目目录", "Project directory is unavailable"));
  try {
    if (existsSync(file)) file = realpathSync(file);
  } catch {
    // Keep original path.
  }
  const current = readTextSafe(file);
  const next = updateProjectConfigDisabledMcps(current, disabledNames);
  if (next === "") {
    if (existsSync(file)) unlinkSync(file);
    return;
  }
  if (next === current) return;
  mkdirSync(dirname(file), { recursive: true });
  const tmp = file + ".tmp." + process.pid;
  writeFileSync(tmp, next, "utf8");
  renameSync(tmp, file);
}

export function computeMcpToolSync(allTools, activeTools, disabledNames, hiddenByPmcp = new Set()) {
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

function formatStatusLines(items, env = process.env) {
  if (items.length === 0) {
    return t("未发现 MCP 服务器。", "No MCP servers found.", env);
  }
  return items
    .map((item) => {
      const checked = !item.projectDisabled && !item.globalDisabled;
      const box = checked ? "☑" : "☐";
      let status;
      if (item.globalDisabled && !item.projectDisabled) {
        status = t("全局已禁用", "disabled globally", env);
      } else if (item.projectDisabled) {
        status = t("本项目已禁用", "disabled here", env);
      } else if (!item.loaded) {
        status = t("已启用 · 需重载", "enabled · reload", env);
      } else {
        status = t("已启用", "enabled", env);
      }
      return `${box} ${item.name}  (${status})`;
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

export function installProjectMcp(pi, channel) {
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
    const sync = computeMcpToolSync(allTools, activeTools, disabledNames, hiddenByPmcp);
    hiddenByPmcp = sync.hiddenByPmcp;
    if (sync.changed) {
      await Promise.resolve(pi.setActiveTools?.(sync.nextActive)).catch(() => {});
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
      const notify = (msg, level = "info") => ctx?.ui?.notify?.(msg, level);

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
      const currentDisabled = parseProjectDisabledMcps(readTextSafe(projectConfigPath(cwd)));
      const loadedSet = new Set(loaded);

      if (cmd === "list" || cmd === "status") {
        notify(formatStatusLines(discoverProjectMcpServers(cwd, ompAgentDir(), loaded)));
        return;
      }

      if (cmd === "help" || cmd === "-h" || cmd === "--help") {
        notify(usageText());
        return;
      }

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
        notify(t("已在本项目禁用：", "Disabled in project: ") + names.join(", "));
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
        const needReload = names.filter((n) => !loadedSet.has(n));
        if (needReload.length > 0) {
          notify(
            t("已重新启用：", "Re-enabled: ") +
              names.join(", ") +
              t("（新开标签页或运行 /reload 后连接：", " (open a new tab or run /reload to connect: ") +
              needReload.join(", ") +
              ")",
          );
        } else {
          notify(t("已重新启用：", "Re-enabled: ") + names.join(", "));
        }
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
        const needReload = names.filter((n) => !loadedSet.has(n));
        let msg = t("已仅保留：", "Keeping only: ") + names.join(", ");
        if (next.length > 0) msg += t("（已禁用：", " (disabled: ") + next.join(", ") + ")";
        if (needReload.length > 0) {
          msg += t("；新开标签页或 /reload 后连接：", "; open a new tab or /reload to connect: ") + needReload.join(", ");
        }
        notify(msg);
        return;
      }

      if (cmd === "reset") {
        const needReload = currentDisabled.filter((n) => !loadedSet.has(n));
        try {
          saveProjectDisabledMcps(cwd, []);
        } catch (err) {
          notify(t("写入 .omp/config.yml 失败：", "Failed to update .omp/config.yml: ") + String(err), "error");
          return;
        }
        await applyDisabledList([]);
        notifySync();
        if (needReload.length > 0) {
          notify(
            t("已清空本项目 MCP 黑名单（新开标签页或运行 /reload 后连接：", "Cleared project MCP blacklist (open a new tab or run /reload to connect: ") +
              needReload.join(", ") +
              ")",
          );
        } else {
          notify(t("已清空本项目 MCP 黑名单。", "Cleared project MCP blacklist."));
        }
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
