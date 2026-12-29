import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  computeMcpToolSync,
  discoverProjectMcpServers,
  installProjectMcp,
  parseProjectDisabledMcps,
  projectConfigPath,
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
