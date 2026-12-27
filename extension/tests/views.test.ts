import { expect, test } from "bun:test";
import { transcript, inspectPrompt, reader } from "../omp-tabs-views.ts";
import { applyOverride, parseOverride } from "../omp-tabs-library.ts";

test("reader shows only the persisted active branch and hides tool data and thinking", () => {
  const entries = [
    { type: "session", id: "s" },
    { type: "message", id: "a", parentId: null, message: { role: "user", content: "question" } },
    { type: "message", id: "b", parentId: "a", message: { role: "assistant", content: [{ type: "text", text: "old branch" }] } },
    { type: "message", id: "c", parentId: "a", message: { role: "assistant", content: [
      { type: "thinking", thinking: "private" }, { type: "text", text: "new answer" },
      { type: "toolCall", name: "read", arguments: { path: "secret" } },
    ] } },
    { type: "message", id: "d", parentId: "c", message: { role: "toolResult", toolName: "read", content: "hidden" } },
    { type: "model_usage", id: "e", parentId: "b", activeLeafId: "d" },
  ];
  const shown = JSON.stringify(transcript(entries, "s", true));
  expect(shown).toContain("question");
  expect(shown).toContain("new answer");
  expect(shown).toContain("✓ read");
  expect(shown).not.toMatch(/hidden|private|secret|old branch/);
  expect(() => transcript(entries, "other", false)).toThrow();
});

function harness(rows = 30) {
  let view, finished = false;
  const ctx = { ui: { custom: (factory) => {
    view = factory({ requestRender() {}, size: () => ({ rows }) }, { fg: (_, s) => s }, {}, () => { finished = true; });
  } } };
  return { ctx, show: (width = 100) => view.render(width).join("\n"), key: (k) => view.handleInput(k), closed: () => finished };
}

test("inspector identifies missed and applied edits and displays the same result as the request hook", async () => {
  const h = harness();
  const base = ["# Style\nold\n# Keep\ncontent"];
  const steps = [
    { source: "User · a.md", override: parseOverride("# Style\nmine\n# Gone\n") },
    { source: "Project · b.md", override: parseOverride("# Style\nproject\n") },
    { source: "Role · r.md", label: "# Role: Reviewer", override: parseOverride("Review.") },
  ];
  await inspectPrompt(h.ctx, { base, steps }, applyOverride, true, 0);
  const summary = h.show();
  expect(summary).toContain("No match  # Gone");
  expect(summary).toContain("User · a.md");
  expect(summary).toContain("Role · r.md");
  h.key("\x1b[C");
  expect(h.show()).toContain("− mine");
  expect(h.show()).toContain("+ project");
  h.key("\x1b[C");
  const final = h.show();
  expect(final).toContain("project");
  expect(final).toContain("Review.");
  expect(final).not.toContain("mine");
  h.key("\x1b[C");
  expect(h.show()).toContain("old");
  expect(h.show()).not.toContain("Review.");
  h.key("\x1b");
  expect(h.closed()).toBe(true);
});

test("the reader follows new lines only at the bottom and renders terminal controls as text", () => {
  const h = harness(8);
  const page = { name: "demo", lines: [["\x1b[2J\none\ntwo\nthree\nfour\nfive"]] };
  reader(h.ctx, { pages: [page], title: () => "Read", hint: () => "Esc", follow: true });
  expect(h.show()).toContain("five");
  h.key("g");
  expect(h.show()).not.toContain("\x1b[2J");
  expect(h.show()).toContain("one");
  page.lines = [...page.lines, ["six"]];
  expect(h.show()).not.toContain("six");
  h.key("G");
  expect(h.show()).toContain("six");
});

test("read-only transcript includes persisted IRC and subsession messages", () => {
  const entries = [
    { type: "session", id: "s2" },
    { type: "message", id: "m1", parentId: null, message: { role: "user", content: "start" } },
    {
      type: "custom_message",
      id: "m2",
      parentId: "m1",
      customType: "irc:incoming",
      display: true,
      content: "raw",
      details: { fromLabel: "Worker A", message: "found offset" },
    },
    {
      type: "message",
      id: "m3",
      parentId: "m2",
      message: {
        role: "custom",
        customType: "omp-tabs-subsession-message",
        display: true,
        details: { name: "Audit", text: "patch ready" },
      },
    },
    {
      type: "custom_message",
      id: "m4",
      parentId: "m3",
      customType: "irc:incoming",
      display: false,
      content: "hidden irc",
      details: { fromLabel: "Secret", message: "hidden" },
    },
  ];
  const shown = JSON.stringify(transcript(entries, "s2", true));
  expect(shown).toContain("Worker A → main");
  expect(shown).toContain("found offset");
  expect(shown).toContain("Audit → main");
  expect(shown).toContain("patch ready");
  expect(shown).not.toContain("hidden");
});
