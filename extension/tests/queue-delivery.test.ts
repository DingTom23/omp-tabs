import { expect, test } from "bun:test";
import { createQueueDeliverySync, normalizeQueueDelivery } from "../src/omp-tabs-host.ts";

test("normalizeQueueDelivery maps valid modes and defaults anything else", () => {
  expect(normalizeQueueDelivery("all")).toBe("all");
  expect(normalizeQueueDelivery("ALL")).toBe("all");
  expect(normalizeQueueDelivery("one-at-a-time")).toBe("one-at-a-time");
  expect(normalizeQueueDelivery(" One-At-A-Time ")).toBe("one-at-a-time");
  expect(normalizeQueueDelivery("default")).toBe("default");
  expect(normalizeQueueDelivery("")).toBe("default");
  expect(normalizeQueueDelivery(undefined)).toBe("default");
  expect(normalizeQueueDelivery("bogus")).toBe("default");
});

test("createQueueDeliverySync applies modes to agent, restores original defaults, and falls back to session", () => {
  let steering = "one-at-a-time";
  let followUp = "one-at-a-time";
  const agent = {
    getSteeringMode: () => steering,
    getFollowUpMode: () => followUp,
    setSteeringMode: (m) => { steering = m; },
    setFollowUpMode: (m) => { followUp = m; },
  };
  const fakePi = {
    pi: {
      AgentRegistry: {
        global: () => ({
          get: (id) => (id === "a1" ? { session: { agent } } : undefined),
        }),
      },
    },
  };
  const ctx = { agent: { id: "a1" } };
  const sync = createQueueDeliverySync(fakePi, "default");
  expect(sync.getMode()).toBe("default");
  // Never touched while staying at default.
  expect(sync.apply(ctx)).toBe(false);
  expect(steering).toBe("one-at-a-time");
  expect(followUp).toBe("one-at-a-time");

  // Switch to "all".
  expect(sync.update("all", ctx)).toBe(true);
  expect(sync.getMode()).toBe("all");
  expect(steering).toBe("all");
  expect(followUp).toBe("all");

  // Switch back to "default": restores originally recorded modes.
  expect(sync.update("default", ctx)).toBe(true);
  expect(steering).toBe("one-at-a-time");
  expect(followUp).toBe("one-at-a-time");

  // Fallback to session methods when agent lacks setters.
  let sSteering = "all";
  let sFollowUp = "all";
  const sessionOnly = {
    steeringMode: sSteering,
    followUpMode: sFollowUp,
    setSteeringMode: (m) => { sSteering = m; },
    setFollowUpMode: (m) => { sFollowUp = m; },
  };
  const sessionPi = {
    pi: {
      AgentRegistry: {
        global: () => ({
          get: (id) => (id === "s1" ? { session: sessionOnly } : undefined),
        }),
      },
    },
  };
  const sSync = createQueueDeliverySync(sessionPi, "one-at-a-time");
  expect(sSync.apply({ agent: { id: "s1" } })).toBe(true);
  expect(sSteering).toBe("one-at-a-time");
  expect(sFollowUp).toBe("one-at-a-time");
  expect(sSync.update("default", { agent: { id: "s1" } })).toBe(true);
  expect(sSteering).toBe("all");
  expect(sFollowUp).toBe("all");

  // Missing AgentRegistry is a safe no-op.
  const emptySync = createQueueDeliverySync({}, "all");
  expect(emptySync.apply(ctx)).toBe(false);
  expect(emptySync.update("one-at-a-time", ctx)).toBe(false);
});
