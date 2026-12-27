import { test, expect, afterEach } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { applyOverride, installLibrary, parseOverride, promptItems, rolePath, scanRoles, splitFrontmatter } from "../src/omp-tabs-library.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const dir of temp) rmSync(dir, { recursive: true, force: true });
  temp.clear();
});
function dir() {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-library-"));
  temp.add(d);
  return d;
}
function put(path, text) {
  mkdirSync(join(path, ".."), { recursive: true });
  writeFileSync(path, text);
}

test("frontmatter, keys that stay inside the roles folder and template folders", () => {
  expect(splitFrontmatter("\uFEFF---\r\nmodel: 'a/b:high'\r\nDescription: Reviews\r\n---\r\nBody")).toEqual({
    meta: { model: "a/b:high", description: "Reviews" },
    body: "Body",
  });
  expect(splitFrontmatter("No header")).toEqual({ meta: {}, body: "No header" });
  const root = dir();
  expect(rolePath(root, "审查/reviewer")).toBe(join(root, "审查", "reviewer.md"));
  for (const bad of ["../x", "a/../../x", "./x", "", "a\u0000b", "/etc/passwd", "C:/x"])
    expect(rolePath(root, bad)).toBeUndefined();
  expect(
    promptItems([
      { name: "review", description: "Check a diff (user:审查)", source: "(user:审查)" },
      { name: "deep", description: "(project:a:b)", source: "(project:a:b)" },
      { name: "plain", description: "Just text (user)", source: "(user)" },
      { name: "审查\\sub\\win", description: "On Windows (user)", source: "(user)" },
      { name: "bad name", description: "", source: "(user)" },
      { name: "mcp", description: "", source: "mcp" },
    ])
  ).toEqual([
    { kind: "prompt", name: "review", title: "review", key: "", category: "审查", location: "user", description: "Check a diff", model: "" },
    { kind: "prompt", name: "deep", title: "deep", key: "", category: "a/b", location: "project", description: "", model: "" },
    { kind: "prompt", name: "plain", title: "plain", key: "", category: "", location: "user", description: "Just text", model: "" },
    { kind: "prompt", name: "审查\\sub\\win", title: "win", key: "", category: "审查/sub", location: "user", description: "On Windows", model: "" },
  ]);
});

test("roles list by folder with their description and model, never their text", async () => {
  const root = dir();
  put(join(root, "审查", "reviewer.md"), "---\nname: 代码审查员\nmodel: magpie/claude:high\n---\n# 只找真实缺陷\n\nSecret body");
  put(join(root, "writer.md"), "Write plainly.\n");
  put(join(root, "empty", "blank.md"), "---\nname: x\n---\n\n");
  put(join(root, "bad", "flag.md"), "---\nmodel: --system-prompt\n---\nText");
  const roles = await scanRoles(root, "user");
  roles.sort((a, b) => (a.key < b.key ? -1 : 1));
  expect(roles).toEqual([
    { kind: "role", name: "flag", title: "flag", key: "bad/flag", category: "bad", location: "user", description: "Text", model: "" },
    { kind: "role", name: "writer", title: "writer", key: "writer", category: "", location: "user", description: "Write plainly.", model: "" },
    { kind: "role", name: "代码审查员", title: "代码审查员", key: "审查/reviewer", category: "审查", location: "user", description: "只找真实缺陷", model: "magpie/claude:high" },
  ]);
  expect(JSON.stringify(roles)).not.toContain("Secret body");
  expect(await scanRoles(join(root, "missing"), "user")).toEqual([]);
});

function host(agentDir, cwd, sessionId, env = {}) {
  const handlers = new Map();
  const branch = [];
  let editor = "";
  const pi = {
    on: (name, fn) => handlers.set(name, fn),
    appendEntry: (customType, data) => branch.push({ type: "custom", customType, data }),
    pi: {
      getAgentDir: () => agentDir,
      loadPromptTemplates: async () => [{ name: "review", description: "Check (user:审查)", source: "(user:审查)" }],
    },
  };
  const channel = join(dir(), "1.close");
  const poll = installLibrary(pi, channel, env);
  const ctx = {
    mode: "tui",
    agent: { kind: "main" },
    cwd,
    sessionManager: { getSessionId: () => sessionId, getCwd: () => cwd, getBranch: () => branch },
    ui: { getEditorText: () => editor, setEditorText: (t) => (editor = t) },
  };
  const fire = (name, ev = {}, c = ctx) => handlers.get(name)(ev, c);
  return { fire, poll, channel, branch, ctx, editor: () => editor, type: (t) => (editor = t) };
}

test("a role tab records its role once and adds its text to every main request", async () => {
  const agent = dir(),
    cwd = dir();
  put(join(agent, "roles", "审查", "reviewer.md"), "---\nname: 审查员\n---\nOnly report real defects.");
  const h = host(agent, cwd, "s1", { OMP_TABS_ROLE: "s1\tuser\t审查/reviewer" });
  h.fire("session_start");
  h.fire("session_start");
  expect(h.branch).toEqual([{ type: "custom", customType: "omp-tabs-role", data: { location: "user", key: "审查/reviewer" } }]);
  expect(readFileSync(h.channel + ".role", "utf8")).toBe("审查员");
  const out = h.fire("before_agent_start", { systemPrompt: ["base"] });
  expect(out.systemPrompt).toEqual(["base", "# Role: 审查员\n\nOnly report real defects."]);
  // Subagents keep their own prompt, and a changed role file applies next time.
  expect(h.fire("before_agent_start", { systemPrompt: ["sub"] }, { ...h.ctx, agent: { kind: "sub" } })).toBeUndefined();
  await Bun.sleep(5);
  put(join(agent, "roles", "审查", "reviewer.md"), "---\nname: 审查员\n---\nAlso check tests.");
  expect(h.fire("before_agent_start", { systemPrompt: ["base"] }).systemPrompt[1]).toContain("Also check tests.");
  // Another conversation in the same tab, such as /new, has no role.
  const other = host(agent, cwd, "s2", { OMP_TABS_ROLE: "s1\tuser\t审查/reviewer" });
  other.fire("session_start");
  expect(other.branch).toEqual([]);
  expect(other.fire("before_agent_start", { systemPrompt: ["base"] })).toBeUndefined();
  expect(readFileSync(other.channel + ".role", "utf8")).toBe("");
  // A key that leaves the roles folder is never recorded.
  const escape = host(agent, cwd, "s3", { OMP_TABS_ROLE: "s3\tuser\t../secret" });
  escape.fire("session_start");
  expect(escape.branch).toEqual([]);
});

test("the sidebar follows a role's removal, recovery and rename on the next request", () => {
  const agent = dir(), file = join(agent, "roles", "review.md");
  put(file, "---\nname: Code Reviewer\n---\nCheck changes.");
  const h = host(agent, dir(), "s1", { OMP_TABS_ROLE: "s1\tuser\treview" });
  const notes = [];
  h.ctx.hasUI = true;
  h.ctx.ui.notify = (text) => notes.push(text);
  const label = () => readFileSync(h.channel + ".role", "utf8");
  const request = () => h.fire("before_agent_start", { systemPrompt: ["base"] });
  h.fire("session_start");
  expect(label()).toBe("Code Reviewer");
  rmSync(file);
  expect(request()).toBeUndefined();
  expect(label()).toBe("");
  expect(request()).toBeUndefined();
  expect(notes).toHaveLength(1);
  expect(notes[0]).toContain("review");
  put(file, "---\nname: New Reviewer\n---\nCheck tests.");
  expect(request().systemPrompt[1]).toContain("Check tests.");
  expect(label()).toBe("New Reviewer");
  put(file, "  ");
  expect(request()).toBeUndefined();
  expect(notes).toHaveLength(2);
  expect(label()).toBe("");
});

test("inserts from another tab's catalog replace the previous selection but preserve other commands", () => {
  const h = host(dir(), dir(), "s1");
  h.fire("session_start");
  const select = (name) => {
    writeFileSync(h.channel + ".insert", name);
    h.poll();
  };
  h.type("task");
  select("check");
  select("review");
  expect(h.editor()).toBe("/review task");
  h.type("/unrelated task");
  select("check");
  expect(h.editor()).toBe("/check /unrelated task");
});

test("the library lists prompts and roles on request and inserts a prompt ahead of the draft", async () => {
  const agent = dir(),
    cwd = dir();
  put(join(agent, "roles", "writer.md"), "Write plainly.");
  put(join(cwd, ".omp", "roles", "审查", "local.md"), "---\nmodel: x/y\n---\nProject role.");
  const h = host(agent, cwd, "s1");
  h.fire("session_start");
  writeFileSync(h.channel + ".catalog", "list");
  h.poll();
  for (let i = 0; i < 50 && !existsSync(h.channel + ".library"); i++) await Bun.sleep(10);
  const items = JSON.parse(readFileSync(h.channel + ".library", "utf8"));
  expect(items.map((x) => [x.kind, x.name, x.category, x.location, x.model])).toEqual([
    ["role", "local", "审查", "project", "x/y"],
    ["role", "writer", "", "user", ""],
    ["prompt", "review", "审查", "user", ""],
  ]);
  expect(existsSync(h.channel + ".catalog")).toBe(false);
  h.type("  this diff");
  writeFileSync(h.channel + ".insert", "review");
  h.poll();
  expect(h.editor()).toBe("/review this diff");
  // Choosing again replaces the template, not the text.
  writeFileSync(h.channel + ".insert", "review");
  h.poll();
  expect(h.editor()).toBe("/review this diff");
  writeFileSync(h.channel + ".insert", "bad name");
  h.poll();
  expect(h.editor()).toBe("/review this diff");
});

const official = [
  [
    "# Engineering",
    "- Read before you edit. Facts first.",
    "- Keep it small.",
    "",
    "# Personality",
    "Be terse.",
    "",
    "# Delegation",
    "Use subagents.",
    "## Delegation gates",
    "Gate one.",
    "```sh",
    "# not a heading",
    "```",
    "",
    "# Verify",
    "Run the tests.",
  ].join("\n"),
  "# Project\nAGENTS.md text",
];

test("an override swaps and removes text, replaces, removes and adds sections", () => {
  const o = parseOverride(
    [
      "Leading note.",
      "# Engineering",
      "```replace",
      "Read before you edit. Facts first.",
      "```",
      "```with",
      "Read before you edit.",
      "```",
      "```delete",
      "- Keep it small.",
      "```",
      "# Personality",
      "Be warm.",
      "# Delegation",
      "Do it yourself.",
      "## Own gates",
      "None.",
      "# Verify",
      "",
      "# 进度沟通",
      "用用户的语言。",
      "```text",
      "# kept in a code block",
      "```",
    ].join("\n")
  );
  expect(o.edits).toEqual([
    { from: "Read before you edit. Facts first.", to: "Read before you edit." },
    { from: "- Keep it small.", to: "" },
  ]);
  expect(o.sections.map((s) => [s.title, s.remove])).toEqual([
    ["Personality", false],
    ["Delegation", false],
    ["Verify", true],
    ["进度沟通", false],
  ]);
  const missing = [];
  const out = applyOverride(official, o, (t) => missing.push(t));
  expect(missing).toEqual([]);
  expect(out[0]).toBe(
    [
      "# Engineering",
      "- Read before you edit.",
      "",
      "# Personality",
      "Be warm.",
      "",
      "# Delegation",
      "Do it yourself.",
      "## Own gates",
      "None.",
    ].join("\n")
  );
  expect(out[1]).toBe(official[1]);
  expect(out[2]).toBe("Leading note.\n\n# 进度沟通\n用用户的语言。\n```text\n# kept in a code block\n```");
});

test("text or sections an override no longer finds are reported, and pairs must match", () => {
  const o = parseOverride("```replace\ngone text\n```\n```with\nnew\n```\n```replace\nlonely\n```\nplain\n# Missing\n");
  expect(o.problems).toEqual([{ kind: "unpaired", text: "lonely" }]);
  const missing = [];
  const out = applyOverride(official, o, (t) => missing.push(t));
  expect(missing).toEqual(["gone text", "# Missing"]);
  // Text after an unpaired replace is a leading note, never an edit.
  expect(out).toEqual([...official, "plain"]);
  // A heading over nothing but edit blocks only groups them.
  const grouped = parseOverride("# Verify\n```delete\nRun the tests.\n```\n");
  expect(grouped.sections).toEqual([]);
  expect(applyOverride(official, grouped)[0]).toEndWith("# Verify\n");
});

test("overrides apply user before project, subagents only take agents: all, and a lost text warns once", async () => {
  const agent = dir(),
    cwd = dir();
  put(join(agent, "system-overrides", "b-main.md"), "# Personality\nBe warm.\n");
  put(join(agent, "system-overrides", "a-all.md"), "---\nagents: all\n---\n```delete\nUse subagents.\n```\n");
  put(join(cwd, ".omp", "system-overrides", "project.md"), "# Personality\nBe brief and warm.\n```delete\nNo such line\n```\n");
  put(join(agent, "roles", "r.md"), "# Verify\nRun only what changed.\n");
  const h = host(agent, cwd, "s1", { OMP_TABS_ROLE: "s1\tuser\tr", OMP_TABS_LANG: "en" });
  const notes = [];
  h.ctx.hasUI = true;
  h.ctx.ui.notify = (m) => notes.push(m);
  h.fire("session_start");
  const main = h.fire("before_agent_start", { systemPrompt: official }).systemPrompt[0];
  expect(main).toContain("# Personality\nBe brief and warm.");
  expect(main).not.toContain("Use subagents.");
  expect(main).toContain("# Verify\nRun only what changed.");
  h.fire("before_agent_start", { systemPrompt: official });
  expect(notes).toEqual(["Project prompt overrides · project.md   /prompt inspect", 'system-overrides/project.md: not found in the system prompt: "No such line"']);
  const sub = h.fire("before_agent_start", { systemPrompt: official }, { ...h.ctx, agent: { kind: "sub" } }).systemPrompt[0];
  expect(sub).not.toContain("Use subagents.");
  expect(sub).toContain("Be terse.");
  expect(sub).toContain("Run the tests.");
});
