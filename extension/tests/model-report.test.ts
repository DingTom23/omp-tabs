import { afterEach, expect, test } from "bun:test";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { installModelReport, modelReportDoc } from "../src/omp-tabs-host.ts";

const temp = new Set<string>();
afterEach(() => {
  for (const d of temp) rmSync(d, { recursive: true, force: true });
  temp.clear();
});
const dir = () => {
  const d = mkdtempSync(join(tmpdir(), "omp-tabs-model-"));
  temp.add(d);
  return d;
};
const SID = "11111111-1111-4111-8111-111111111111";

function fixture(initialBranch = []) {
  const handlers = new Map();
  const pi = { on: (name, fn) => { handlers.set(name, [...(handlers.get(name) ?? []), fn]); } };
  let branch = initialBranch;
  const ctx = (model = { provider: "local-fixture", id: "worker" }) => ({
    mode: "tui",
    agent: { kind: "main" },
    model,
    sessionManager: { getSessionId: () => SID, getBranch: () => branch },
  });
  const fire = (name, ev, c = ctx()) => {
    for (const fn of handlers.get(name) ?? []) fn({ type: name, ...ev }, c);
  };
  return { pi, ctx, fire, setBranch: (next) => { branch = next; } };
}

test("model report publishes the exact active model and no fallback at session start", () => {
  const channel = join(dir(), "2.close");
  const f = fixture([
    { type: "model_change", model: "local-fixture/worker", resolvedModelIsFallback: false },
    { type: "thinking_level_change", thinkingLevel: "high" },
  ]);
  installModelReport(f.pi, channel);
  f.fire("session_start", {}, f.ctx());
  expect(JSON.parse(readFileSync(channel + ".model", "utf8"))).toEqual({
    v: 1, sessionId: SID, model: "local-fixture/worker", fallback: false, thinkingLevel: "high",
  });
  // The aggregator upstream pin is part of the exact identity.
  f.fire("session_start", {}, f.ctx({
    provider: "openrouter", id: "z-ai/glm", compat: { openRouterRouting: { only: ["cerebras"] } },
  }));
  expect(JSON.parse(readFileSync(channel + ".model", "utf8")).model).toBe("openrouter/z-ai/glm@cerebras");
});

test("model report preserves fallback state from startup branch and retry events", () => {
  const channel = join(dir(), "3.close");
  const f = fixture([
    { type: "model_change", model: "local-fixture/worker", resolvedModelIsFallback: false },
    { type: "model_change", model: "local-fixture/backup", resolvedModelIsFallback: true, fallback: { from: "local-fixture/worker", reason: "rate limit" } },
    { type: "thinking_level_change", thinkingLevel: "max" },
  ]);
  installModelReport(f.pi, channel);
  f.fire("session_start", {}, f.ctx({ provider: "local-fixture", id: "backup" }));
  expect(JSON.parse(readFileSync(channel + ".model", "utf8"))).toEqual({
    v: 1, sessionId: SID, model: "local-fixture/backup", fallback: true, thinkingLevel: "max",
    from: "local-fixture/worker", to: "local-fixture/backup", reason: "rate limit",
  });

  // A manual model change appends a non-fallback model_change; the report
  // clears the earlier fallback state.
  f.setBranch([
    { type: "model_change", model: "local-fixture/backup", resolvedModelIsFallback: true },
    { type: "model_change", model: "local-fixture/worker", resolvedModelIsFallback: false },
    { type: "thinking_level_change", thinkingLevel: "high" },
  ]);
  f.fire("model_changed", {}, f.ctx());
  const cleared = JSON.parse(readFileSync(channel + ".model", "utf8"));
  expect(cleared).toEqual({ v: 1, sessionId: SID, model: "local-fixture/worker", fallback: false, thinkingLevel: "high" });

  // A live retry fallback event is reflected immediately, even before the
  // branch reader catches up.
  f.fire("retry_fallback_applied", { from: "local-fixture/worker", to: "local-fixture/backup", reason: "429" }, f.ctx({ provider: "local-fixture", id: "backup" }));
  expect(JSON.parse(readFileSync(channel + ".model", "utf8"))).toEqual({
    v: 1, sessionId: SID, model: "local-fixture/backup", fallback: true, thinkingLevel: "high",
    from: "local-fixture/worker", to: "local-fixture/backup", reason: "429",
  });
});

test("model report updates the effective thinking level on thinking_level_changed", () => {
  const channel = join(dir(), "6.close");
  const f = fixture([
    { type: "model_change", model: "local-fixture/worker", resolvedModelIsFallback: false },
    { type: "thinking_level_change", thinkingLevel: "high" },
  ]);
  installModelReport(f.pi, channel);
  f.fire("session_start", {});
  expect(JSON.parse(readFileSync(channel + ".model", "utf8")).thinkingLevel).toBe("high");
  f.setBranch([
    { type: "model_change", model: "local-fixture/worker", resolvedModelIsFallback: false },
    { type: "thinking_level_change", thinkingLevel: "high" },
    { type: "thinking_level_change", thinkingLevel: "max" },
  ]);
  f.fire("thinking_level_changed", {});
  expect(JSON.parse(readFileSync(channel + ".model", "utf8")).thinkingLevel).toBe("max");
});

test("thinking report distinguishes OMP auto (no entry) from an unsupported null level", () => {
  const channel = join(dir(), "7.close");
  const f = fixture([{ type: "model_change", model: "local-fixture/worker", resolvedModelIsFallback: false }]);
  installModelReport(f.pi, channel);
  f.fire("session_start", {});
  expect(JSON.parse(readFileSync(channel + ".model", "utf8")).thinkingLevel).toBe("auto");
  f.setBranch([
    { type: "model_change", model: "local-fixture/worker", resolvedModelIsFallback: false },
    { type: "thinking_level_change", thinkingLevel: null, configured: null },
  ]);
  f.fire("thinking_level_changed", {});
  expect(JSON.parse(readFileSync(channel + ".model", "utf8")).thinkingLevel).toBe("");
});

test("unknown model publishes an empty model so callers fail closed; non-main contexts do not publish", () => {
  const channel = join(dir(), "4.close");
  const f = fixture([]);
  installModelReport(f.pi, channel);
  f.fire("session_start", {}, f.ctx(null));
  expect(JSON.parse(readFileSync(channel + ".model", "utf8"))).toEqual({
    v: 1, sessionId: SID, model: "", fallback: false, thinkingLevel: "",
  });
  expect(modelReportDoc(f.ctx(null))).toMatchObject({ model: "", fallback: false, thinkingLevel: "" });

  const other = join(dir(), "5.close");
  const g = fixture([]);
  installModelReport(g.pi, other);
  g.fire("session_start", {}, { ...g.ctx(), mode: "rpc" });
  expect(() => readFileSync(other + ".model", "utf8")).toThrow();
  g.fire("session_start", {}, { ...g.ctx(), agent: { kind: "subagent" } });
  expect(() => readFileSync(other + ".model", "utf8")).toThrow();
});
