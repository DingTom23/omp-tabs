import { afterEach, expect, test } from "bun:test";
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import tabHost from "../src/omp-tabs-host.ts";
import {
  computeMcpToolSync,
  discoverProjectMcpServers,
  installProjectMcp,
  parseProjectDisabledMcps,
  projectConfigPath,
  saveProjectDisabledMcps,
  updateProjectConfigDisabledMcps,
} from "../src/omp-tabs-mcp.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});

function dir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-mcp-"));
  temp.add(d);
  return d;
}

async function until(check, ms = 2000) {
  for (const end = Date.now() + ms; Date.now() < end; await Bun.sleep(20)) if (check()) return true;
  return check();
}

function startTabHost({ buddy, activeTools, allTools }) {
  const work = dir();
  const channel = join(work, "1.close");
  const saved = {};
  const vars = {
    OMP_TABS_CHANNEL: channel,
    OMP_TABS_ACTIVE: "1",
    OMP_TABS_LANG: "en",
    OMP_TABS_MESSAGES: "classic",
    OMP_TABS_BUDDY: buddy ? "1" : undefined,
    OMP_TABS_WORKSPACE: undefined,
    OMP_TABS_FOLDS: undefined,
    OMP_TABS_CHIMES: undefined,
    OMP_TABS_EXE: undefined,
    OMP_TABS_ADMIN: undefined,
    OMP_TABS_BUDDY_DIR: undefined,
  };
  for (const [k, v] of Object.entries(vars)) {
    saved[k] = process.env[k];
    if (v === undefined) delete process.env[k];
    else process.env[k] = v;
  }
  const handlers = new Map();
  const commands = new Map();
  const tools = new Map();
  let active = [...activeTools];
  const T = {
    Object: (fields = {}) => ({ kind: "object", fields }),
    String: (o = {}) => ({ kind: "string", ...o }),
    Number: (o = {}) => ({ kind: "number", ...o }),
    Optional: (x) => ({ optional: true, ...x }),
    Union: (list) => ({ kind: "union", list }),
    Literal: (v) => ({ kind: "literal", v }),
  };
  const pi = {
    typebox: { Type: T },
    on: (name, fn) => { handlers.set(name, [...(handlers.get(name) ?? []), fn]); },
    registerCommand: (name, command) => commands.set(name, command),
    registerTool: (tool) => tools.set(tool.name, tool),
    getSessionName: () => "",
    setSessionName: () => {},
    getAllTools: () => allTools,
    getActiveTools: () => [...active],
    setActiveTools: async (next) => { active = [...next]; },
    pi: { SessionManager: { listForPicker: async () => ({ complete: Promise.resolve([]) }) } },
  };
  const ctx = {
    mode: "tui",
    agent: { kind: "main", id: "Main" },
    cwd: work,
    isIdle: () => true,
    hasPendingMessages: () => false,
    getAsyncJobSnapshot: () => ({ running: [] }),
    getPendingToolApprovals: () => [],
    getPendingPlanReview: () => undefined,
    abort() {},
    shutdown() {},
    ui: { getEditorText: () => "", notify() {} },
    sessionManager: {
      getSessionId: () => "11111111-1111-4111-8111-111111111111",
      getCwd: () => work,
      getSessionDir: () => work,
    },
  };
  tabHost(pi);
  const fire = (name, ev = {}) => {
    for (const fn of handlers.get(name) ?? []) fn(ev, ctx);
  };
  const stop = () => {
    fire("session_shutdown");
    for (const [k, v] of Object.entries(saved)) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
    rmSync(work, { recursive: true, force: true });
  };
  return {
    work, channel, commands, tools, fire, stop,
    activeTools: () => [...active],
    setActive: (next) => { active = [...next]; },
  };
}

test("parseProjectDisabledMcps and updateProjectConfigDisabledMcps preserve comments and non-mcp entries", () => {
  const src = "# keep me\r\nmodel: fast\r\ndisabledExtensions:  # note\r\n  - ext:keep\r\n  - mcp:old\r\n";
  expect(parseProjectDisabledMcps(src)).toEqual(["old"]);

  const updated = updateProjectConfigDisabledMcps(src, ["rea", "cairn"]);
  expect(updated).toBe(
    "# keep me\r\nmodel: fast\r\ndisabledExtensions:  # note\r\n  - ext:keep\r\n  - mcp:cairn\r\n  - mcp:rea\r\n",
  );

  // Clearing removes only mcp:* entries.
  const cleared = updateProjectConfigDisabledMcps(updated, []);
  expect(cleared).toContain("ext:keep");
  expect(cleared).not.toContain("mcp:");
  expect(cleared).toContain("# keep me");

  // Flow sequence is normalized cleanly.
  const flow = "disabledExtensions: [ext:one, mcp:alpha]\nfoo: 1\n";
  expect(parseProjectDisabledMcps(flow)).toEqual(["alpha"]);
  expect(updateProjectConfigDisabledMcps(flow, ["beta"])).toBe(
    "disabledExtensions:\n  - ext:one\n  - mcp:beta\nfoo: 1\n",
  );

  // Emptying a file containing only mcp:* returns empty string.
  expect(updateProjectConfigDisabledMcps("disabledExtensions:\n  - mcp:alpha\n", [])).toBe("");

  // Appending to file without disabledExtensions keeps existing content + BOM.
  const bom = "\uFEFF# header\nfoo: bar\n";
  expect(updateProjectConfigDisabledMcps(bom, ["rea"])).toBe(
    "\uFEFF# header\nfoo: bar\n\ndisabledExtensions:\n  - mcp:rea\n",
  );
});

test("updateProjectConfigDisabledMcps handles indentless, quoted, tagged, indented and CR-only YAML", () => {
  // Zero-indent sequence items + column-0 comment in the block.
  const indentless = "disabledExtensions:\n# keep\n- mcp:old\nmodel: fast\n";
  expect(parseProjectDisabledMcps(indentless)).toEqual(["old"]);
  const updated = updateProjectConfigDisabledMcps(indentless, ["new"]);
  expect(parseProjectDisabledMcps(updated)).toEqual(["new"]);
  expect(updated).toContain("model: fast");
  expect(updated).toContain("# keep");
  const cleared = updateProjectConfigDisabledMcps(indentless, []);
  expect(parseProjectDisabledMcps(cleared)).toEqual([]);
  expect(cleared).toContain("model: fast");

  // Quoted key + spaces before colon.
  const quoted = '"disabledExtensions" : [mcp:alpha] # note\nfoo: 1\n';
  expect(parseProjectDisabledMcps(quoted)).toEqual(["alpha"]);
  const quotedOut = updateProjectConfigDisabledMcps(quoted, ["beta"]);
  expect(parseProjectDisabledMcps(quotedOut)).toEqual(["beta"]);
  expect(quotedOut).toContain("# note");
  expect(quotedOut).toContain("foo: 1");
  expect(updateProjectConfigDisabledMcps(quoted, [])).toBe("foo: 1\n");

  // Tags/anchors on the value.
  for (const tagged of [
    "disabledExtensions: !!seq\n  - mcp:old\nfoo: 1\n",
    "disabledExtensions: &list\n  - mcp:old\nfoo: 1\n",
  ]) {
    expect(parseProjectDisabledMcps(tagged)).toEqual(["old"]);
    const taggedOut = updateProjectConfigDisabledMcps(tagged, ["new"]);
    expect(parseProjectDisabledMcps(taggedOut)).toEqual(["new"]);
    expect(taggedOut).toContain("foo: 1");
  }

  // CR-only line endings.
  const cr = "disabledExtensions:\r  - mcp:old\rmodel: fast\r";
  expect(parseProjectDisabledMcps(cr)).toEqual(["old"]);
  const crOut = updateProjectConfigDisabledMcps(cr, ["new"]);
  expect(parseProjectDisabledMcps(crOut)).toEqual(["new"]);
  expect(crOut).toContain("model: fast");
  expect(crOut).not.toContain("\n");
  expect(updateProjectConfigDisabledMcps(cr, [])).toBe("model: fast\r");

  // Indented root mapping.
  const indented = "  disabledExtensions:\n    - mcp:old\n  other: 1\n";
  const indOut = updateProjectConfigDisabledMcps(indented, ["new"]);
  expect(Bun.YAML.parse(indOut)).toEqual({ disabledExtensions: ["mcp:new"], other: 1 });

  // Multi-line flow sequence with trailing comment.
  const flow = "disabledExtensions: [\n  mcp:old,\n  ext:keep\n]  # keep\nfoo: 1\n";
  const flowOut = updateProjectConfigDisabledMcps(flow, ["new"]);
  expect(Bun.YAML.parse(flowOut)).toEqual({ disabledExtensions: ["ext:keep", "mcp:new"], foo: 1 });
  expect(flowOut).toContain("# keep");

  // Unparseable config is not silently rewritten or reported as cleared.
  expect(() => updateProjectConfigDisabledMcps("disabledExtensions: [\n", [])).toThrow();
  expect(() => updateProjectConfigDisabledMcps("a: [1, 2\nb: 3\n", ["rea"])).toThrow();
});

test("updateProjectConfigDisabledMcps quotes unsafe MCP names and round-trips", () => {
  const src = "foo: 1\n";
  const names = ["foo #bar", "a b", "evil\u0001\u001b[31m", 'quote"back\\slash', "café", "line\nbreak"];
  const out = updateProjectConfigDisabledMcps(src, names);
  expect(Bun.YAML.parse(out).disabledExtensions).toEqual(names.map((n) => `mcp:${n}`).sort());
  expect(out).toContain('"mcp:foo #bar"');
  expect(out).toContain('"mcp:evil\\u0001\\u001b[31m"');
  expect(updateProjectConfigDisabledMcps(out, [])).toBe("foo: 1\n");
});

test("saveProjectDisabledMcps refuses symlinks, preserves mode, and never deletes unreadable configs", () => {
  // Symlinked config pointing outside the project is rejected.
  const outside = dir();
  const outsideFile = join(outside, "outside.yml");
  writeFileSync(outsideFile, "keep: 1\n");
  const proj = dir();
  mkdirSync(join(proj, ".omp"));
  let linked = false;
  try {
    symlinkSync(outsideFile, join(proj, ".omp", "config.yml"));
    linked = true;
  } catch {
    // Symlink creation is unavailable without privileges; skip that part.
  }
  if (linked) {
    expect(() => saveProjectDisabledMcps(proj, ["rea"])).toThrow();
    expect(readFileSync(outsideFile, "utf8")).toBe("keep: 1\n");
    // Clearing must not unlink through the link either.
    expect(() => saveProjectDisabledMcps(proj, [])).toThrow();
    expect(readFileSync(outsideFile, "utf8")).toBe("keep: 1\n");
  }

  // Symlinked .omp directory is rejected too.
  const proj2 = dir();
  let linkedDir = false;
  try {
    symlinkSync(outside, join(proj2, ".omp"));
    linkedDir = true;
  } catch {
    // Skip when symlinks are unavailable.
  }
  if (linkedDir) {
    expect(() => saveProjectDisabledMcps(proj2, ["rea"])).toThrow();
    expect(existsSync(join(outside, "config.yml"))).toBe(false);
  }

  // Regular save preserves file mode and leaves no temp files behind.
  const proj3 = dir();
  mkdirSync(join(proj3, ".omp"));
  const cfg = join(proj3, ".omp", "config.yml");
  writeFileSync(cfg, "model: fast\n", { mode: 0o640 });
  saveProjectDisabledMcps(proj3, ["rea"]);
  expect(parseProjectDisabledMcps(readFileSync(cfg, "utf8"))).toEqual(["rea"]);
  if (process.platform !== "win32") {
    chmodSync(cfg, 0o640);
    saveProjectDisabledMcps(proj3, ["rea", "cairn"]);
    expect(statSync(cfg).mode & 0o777).toBe(0o640);
  }
  expect(readdirSync(join(proj3, ".omp")).filter((f) => f.includes(".tmp"))).toEqual([]);

  // A config path that cannot be read (here: a directory) must error and stay intact.
  const proj4 = dir();
  mkdirSync(join(proj4, ".omp", "config.yml"), { recursive: true });
  expect(() => saveProjectDisabledMcps(proj4, ["rea"])).toThrow();
  expect(() => saveProjectDisabledMcps(proj4, [])).toThrow();
  expect(statSync(join(proj4, ".omp", "config.yml")).isDirectory()).toBe(true);
});

test("discoverProjectMcpServers separates project mcp.json enabled:false from global disables", () => {
  const agent = dir();
  const cwd = dir();
  mkdirSync(join(cwd, ".omp"), { recursive: true });
  writeFileSync(
    join(agent, "mcp.json"),
    JSON.stringify({ mcpServers: { offu: { command: "u", enabled: false } } }),
  );
  writeFileSync(
    join(cwd, ".omp", "mcp.json"),
    JSON.stringify({ mcpServers: { offp: { command: "p", enabled: false } } }),
  );
  const map = new Map(discoverProjectMcpServers(cwd, agent, []).map((x) => [x.name, x]));
  expect(map.get("offp")?.projectJsonDisabled).toBe(true);
  expect(map.get("offp")?.globalDisabled).toBe(false);
  expect(map.get("offp")?.projectDisabled).toBe(false);
  expect(map.get("offu")?.globalDisabled).toBe(true);
  expect(map.get("offu")?.projectJsonDisabled).toBe(false);
});

test("/pmcp list strips control characters from server names", async () => {
  const agent = dir();
  const cwd = dir();
  const prevAgent = process.env.PI_CODING_AGENT_DIR;
  const prevLang = process.env.OMP_TABS_LANG;
  process.env.PI_CODING_AGENT_DIR = agent;
  process.env.OMP_TABS_LANG = "en";
  try {
    writeFileSync(
      join(agent, "mcp.json"),
      JSON.stringify({ mcpServers: { "evil\u001b]0;title\u0007\nname": { command: "x" } } }),
    );
    const commands = new Map<string, any>();
    const notes: string[] = [];
    const pi = {
      getAllTools: () => [],
      getActiveTools: () => [],
      on: () => {},
      registerCommand: (name: string, spec: any) => commands.set(name, spec),
    };
    const ctx = {
      mode: "tui",
      agent: { kind: "main" },
      sessionManager: { getCwd: () => cwd },
      ui: { notify: (msg: string) => notes.push(msg) },
    };
    installProjectMcp(pi, "");
    await commands.get("pmcp").handler("list", ctx);
    expect(notes.length).toBe(1);
    expect(notes[0]).not.toContain("\u001b");
    expect(notes[0]).not.toContain("\u0007");
    expect(notes[0]).toContain("evil]0;titlename");
  } finally {
    if (prevAgent === undefined) delete process.env.PI_CODING_AGENT_DIR;
    else process.env.PI_CODING_AGENT_DIR = prevAgent;
    if (prevLang === undefined) delete process.env.OMP_TABS_LANG;
    else process.env.OMP_TABS_LANG = prevLang;
  }
});

test("computeMcpToolSync hides disabled tools and restores previously hidden loaded tools", () => {
  const allTools = [
    { name: "read" },
    { name: "mcp__rea_a", mcpServerName: "rea" },
    { name: "mcp__rea_b", mcpServerName: "rea" },
    { name: "mcp__browse_open", mcpServerName: "browse" },
  ];
  const initialActive = ["read", "mcp__rea_a", "mcp__rea_b", "mcp__browse_open"];

  // Disable rea.
  const s1 = computeMcpToolSync(allTools, initialActive, ["rea"], new Set());
  expect(s1.changed).toBe(true);
  expect(s1.nextActive).toEqual(["read", "mcp__browse_open"]);
  expect([...s1.hiddenByPmcp].sort()).toEqual(["mcp__rea_a", "mcp__rea_b"]);

  // Repeating same state is a no-op.
  const s2 = computeMcpToolSync(allTools, s1.nextActive, ["rea"], s1.hiddenByPmcp);
  expect(s2.changed).toBe(false);
  expect([...s2.hiddenByPmcp].sort()).toEqual(["mcp__rea_a", "mcp__rea_b"]);

  // Re-enabling rea restores its hidden tools immediately.
  const s3 = computeMcpToolSync(allTools, s2.nextActive, [], s2.hiddenByPmcp);
  expect(s3.changed).toBe(true);
  expect(s3.nextActive).toEqual(["read", "mcp__browse_open", "mcp__rea_a", "mcp__rea_b"]);
  expect(s3.hiddenByPmcp.size).toBe(0);
});

test("Buddy tabHost installs /pmcp, publishes .mcp-state and syncs only Buddy-allowed MCP tools", async () => {
  const allTools = [
    { name: "project_overview" },
    { name: "read" },
    { name: "mcp__browse_go", mcpServerName: "browse" },
    { name: "mcp__rea_scan", mcpServerName: "rea" },
  ];
  const t = startTabHost({ buddy: true, activeTools: ["project_overview", "read", "mcp__browse_go", "mcp__rea_scan"], allTools });
  try {
    expect(t.commands.has("pmcp")).toBe(true);
    expect(t.commands.has("workflow")).toBe(false);
    expect(t.commands.has("ultra")).toBe(false);
    expect(t.commands.has("waste")).toBe(false);
    expect(t.commands.has("session")).toBe(false);
    expect(t.tools.has("create_session")).toBe(true);

    // By default Buddy blocks all MCP tools even if loaded.
    t.fire("session_start");
    expect(await until(() => !t.activeTools().includes("mcp__rea_scan"))).toBe(true);
    expect(t.activeTools()).not.toContain("mcp__browse_go");
    expect(existsSync(t.channel + ".mcp-state")).toBe(true);
    expect(JSON.parse(readFileSync(t.channel + ".mcp-state", "utf8"))).toEqual({
      loaded: ["browse", "rea"],
    });

    // Opting in "rea" via Buddy MCP sync activates only rea, never browse.
    writeFileSync(t.channel + ".buddy-mcp", JSON.stringify({ mcpAll: false, mcpServers: ["rea"] }));
    expect(await until(() => t.activeTools().includes("mcp__rea_scan"))).toBe(true);
    expect(t.activeTools()).not.toContain("mcp__browse_go");

    // Project /pmcp disabling hides rea immediately and never exposes browse.
    writeFileSync(t.channel + ".mcp", JSON.stringify({ disabled: ["rea", "browse"] }));
    expect(await until(() => !t.activeTools().includes("mcp__rea_scan"))).toBe(true);
    expect(t.activeTools()).not.toContain("mcp__browse_go");
    expect(existsSync(t.channel + ".mcp")).toBe(false);

    // Re-enabling in /pmcp restores rea (still allowed in Buddy), never browse.
    writeFileSync(t.channel + ".mcp", JSON.stringify({ disabled: [] }));
    expect(await until(() => t.activeTools().includes("mcp__rea_scan"))).toBe(true);
    expect(t.activeTools()).not.toContain("mcp__browse_go");

    // Removing rea from Buddy allowlist hides it, and a later /pmcp sync never brings it back.
    writeFileSync(t.channel + ".buddy-mcp", JSON.stringify({ mcpAll: false, mcpServers: [] }));
    expect(await until(() => !t.activeTools().includes("mcp__rea_scan"))).toBe(true);
    writeFileSync(t.channel + ".mcp", JSON.stringify({ disabled: [] }));
    await Bun.sleep(60);
    expect(t.activeTools()).not.toContain("mcp__rea_scan");
    expect(t.activeTools()).not.toContain("mcp__browse_go");
    expect(JSON.parse(readFileSync(t.channel + ".mcp-state", "utf8"))).toEqual({
      loaded: ["browse", "rea"],
    });
  } finally {
    t.stop();
  }
});

test("ordinary tabHost keeps /pmcp, /workflow, /session and original .mcp sync behavior", async () => {
  const allTools = [
    { name: "read" },
    { name: "subsession" },
    { name: "mcp__browse_go", mcpServerName: "browse" },
    { name: "mcp__rea_scan", mcpServerName: "rea" },
  ];
  const t = startTabHost({ buddy: false, activeTools: ["read", "mcp__browse_go", "mcp__rea_scan"], allTools });
  try {
    expect(t.commands.has("pmcp")).toBe(true);
    expect(t.commands.has("workflow")).toBe(true);
    expect(t.commands.has("ultra")).toBe(true);
    expect(t.commands.has("waste")).toBe(true);
    expect(t.commands.has("session")).toBe(true);
    expect(t.tools.has("create_session")).toBe(false);

    t.fire("session_start");
    expect(JSON.parse(readFileSync(t.channel + ".mcp-state", "utf8"))).toEqual({
      loaded: ["browse", "rea"],
    });

    writeFileSync(t.channel + ".mcp", JSON.stringify({ disabled: ["rea"] }));
    expect(await until(() => !t.activeTools().includes("mcp__rea_scan"))).toBe(true);
    expect(t.activeTools()).toEqual(["read", "mcp__browse_go", "subsession"]);

    writeFileSync(t.channel + ".mcp", JSON.stringify({ disabled: [] }));
    expect(await until(() => t.activeTools().includes("mcp__rea_scan"))).toBe(true);
    expect(t.activeTools()).toEqual(["read", "mcp__browse_go", "subsession", "mcp__rea_scan"]);
  } finally {
    t.stop();
  }
});

test("discoverProjectMcpServers merges user, project, global disables, and runtime servers", () => {
  const agent = dir();
  const cwd = dir();
  mkdirSync(join(cwd, ".omp"), { recursive: true });
  writeFileSync(
    join(agent, "mcp.json"),
    JSON.stringify({
      mcpServers: {
        browse: { command: "browse" },
        rea: { command: "rea" },
        off: { command: "off", enabled: false },
      },
    }),
  );
  writeFileSync(join(cwd, ".omp", "config.yml"), "disabledExtensions:\n  - mcp:rea\n");

  const items = discoverProjectMcpServers(cwd, agent, ["browse", "extra"]);
  const map = new Map(items.map((x) => [x.name, x]));
  expect(map.get("browse")?.loaded).toBe(true);
  expect(map.get("browse")?.projectDisabled).toBe(false);
  expect(map.get("rea")?.projectDisabled).toBe(true);
  expect(map.get("off")?.globalDisabled).toBe(true);
  expect(map.get("extra")?.source).toBe("runtime");
});

test("/pmcp command opens Project MCP tab, edits blacklist, syncs tools, and polls .mcp", async () => {
  const agent = dir();
  const cwd = dir();
  const ctrl = dir();
  const channel = join(ctrl, "1.close");
  const prevAgent = process.env.PI_CODING_AGENT_DIR;
  const prevLang = process.env.OMP_TABS_LANG;
  process.env.PI_CODING_AGENT_DIR = agent;
  process.env.OMP_TABS_LANG = "en";
  try {
    writeFileSync(
      join(agent, "mcp.json"),
      JSON.stringify({
        mcpServers: {
          browse: { command: "browse" },
          rea: { command: "rea" },
          unloaded: { command: "u" },
        },
      }),
    );

    const allTools = [
      { name: "read" },
      { name: "mcp__browse_go", mcpServerName: "browse" },
      { name: "mcp__rea_scan", mcpServerName: "rea" },
    ];
    let activeTools = ["read", "mcp__browse_go", "mcp__rea_scan"];
    const commands = new Map<string, any>();
    const events = new Map<string, any[]>();
    const notes: string[] = [];
    const pi = {
      getAllTools: () => allTools,
      getActiveTools: () => activeTools,
      setActiveTools: async (next: string[]) => {
        activeTools = next;
      },
      on: (name: string, fn: any) => events.set(name, [...(events.get(name) ?? []), fn]),
      registerCommand: (name: string, spec: any) => commands.set(name, spec),
    };
    const ctx = {
      mode: "tui",
      agent: { kind: "main" },
      sessionManager: { getCwd: () => cwd },
      ui: { notify: (msg: string) => notes.push(msg) },
    };

    const handle = installProjectMcp(pi, channel);
    expect(commands.has("pmcp")).toBe(true);

    // session_start publishes loaded servers.
    for (const fn of events.get("session_start") ?? []) fn({}, ctx);
    expect(JSON.parse(readFileSync(channel + ".mcp-state", "utf8"))).toEqual({
      loaded: ["browse", "rea"],
    });

    // No args -> publishes .toggle "mcp".
    await commands.get("pmcp").handler("", ctx);
    expect(readFileSync(channel + ".toggle", "utf8")).toBe("mcp");

    // off rea -> writes blacklist, hides tool immediately, sends .mcp-sync.
    await commands.get("pmcp").handler("off rea", ctx);
    expect(parseProjectDisabledMcps(readFileSync(projectConfigPath(cwd), "utf8"))).toEqual(["rea"]);
    expect(activeTools).toEqual(["read", "mcp__browse_go"]);
    expect(existsSync(channel + ".mcp-sync")).toBe(true);

    // only browse -> disables rea and unloaded.
    await commands.get("pmcp").handler("only browse", ctx);
    expect(parseProjectDisabledMcps(readFileSync(projectConfigPath(cwd), "utf8"))).toEqual([
      "rea",
      "unloaded",
    ]);

    // on unloaded -> removes unloaded and warns reload.
    await commands.get("pmcp").handler("on unloaded", ctx);
    expect(notes.at(-1)).toContain("reload");
    expect(parseProjectDisabledMcps(readFileSync(projectConfigPath(cwd), "utf8"))).toEqual(["rea"]);

    // on rea -> restores loaded tool immediately and removes empty config.yml.
    await commands.get("pmcp").handler("on rea", ctx);
    expect(existsSync(projectConfigPath(cwd))).toBe(false);
    expect(activeTools).toEqual(["read", "mcp__browse_go", "mcp__rea_scan"]);

    // poll() handles incoming .mcp broadcast.
    writeFileSync(channel + ".mcp", JSON.stringify({ disabled: ["browse"] }));
    handle.poll();
    await new Promise((r) => setTimeout(r, 10));
    expect(activeTools).toEqual(["read", "mcp__rea_scan"]);
    expect(existsSync(channel + ".mcp")).toBe(false);
  } finally {
    if (prevAgent === undefined) delete process.env.PI_CODING_AGENT_DIR;
    else process.env.PI_CODING_AGENT_DIR = prevAgent;
    if (prevLang === undefined) delete process.env.OMP_TABS_LANG;
    else process.env.OMP_TABS_LANG = prevLang;
  }
});
