import { expect, test } from "bun:test";
import { installShellGuidance, shellGuidance } from "../src/omp-tabs-host.ts";

test("shell guidance points one-off commands, services and interactive terminals to one tool each", () => {
  const text = shellGuidance(false);
  expect(text).toContain("# Terminals and services");
  expect(text).toContain("One-off commands: use bash");
  expect(text).toContain("o2ctl services");
  expect(text).toContain("proc://");
  expect(text).toContain("shell_open");
  expect(text).toContain("shell_resize");
  expect(text).toContain("keys");
  expect(text).not.toContain("admin_run");
  expect(shellGuidance(true)).toContain("admin_run");
});

test("shell guidance is appended to the main system prompt once", () => {
  const handlers = new Map();
  const pi = { on: (name, fn) => handlers.set(name, fn) };
  installShellGuidance(pi, false);
  const handler = handlers.get("before_agent_start");
  const main = { systemPrompt: ["base"] };
  const result = handler(main, { agent: { kind: "main" } });
  expect(result.systemPrompt).toEqual(["base", shellGuidance(false)]);
  expect(handler(result, { agent: { kind: "main" } })).toBeUndefined();
  expect(handler(main, { agent: { kind: "sub" } })).toBeUndefined();
});
