import { afterEach, expect, test } from "bun:test";
import { applyAppearanceLook, appearance, normalizeAppearance } from "../src/omp-tabs-look.ts";
import { applyLookPayload } from "../src/omp-tabs-host.ts";

const original = JSON.parse(JSON.stringify(appearance));
afterEach(() => {
  applyAppearanceLook(original);
});

const defaults = {
  motion: "subtle",
  liveGroup: "auto",
  outputPreview: 2,
  highlightFailures: true,
  detailRows: 0,
  detailStyle: "gutter",
  detailLineNumbers: true,
  accentOverride: "",
  statusEffort: "",
  chimeAfter: 5,
  nativeHint: "Ctrl+Shift+O",
  triggers: {
    hookBack: true,
    newCommit: false,
    schedule: false,
    scheduleMinutes: 60,
    tabCompleted: false,
  },
};

function liveFakes() {
  const events = { refreshed: 0, queue: [] as string[], themes: [] as string[], restyled: 0 };
  return {
    events,
    live: {
      statusEffort: { refresh: () => { events.refreshed++; } },
      queueSync: { update: (mode: string) => { events.queue.push(mode); } },
      themeBridge: { applyTheme: (name: string) => { events.themes.push(name); } },
      toggle: { restyle: () => { events.restyled++; } },
      active: {},
    },
  };
}

test("look payload applies every appearance field and clears omitted values", () => {
  const { events, live } = liveFakes();
  const changed = {
    motion: "full",
    liveGroup: "collapsed",
    outputPreview: 5,
    highlightFailures: false,
    detailRows: 7,
    detailStyle: "minimal",
    detailLineNumbers: false,
    accentOverride: "#5CE1E6",
    statusEffort: "RIGHT 2",
    chimeAfter: 12,
    nativeHint: "Alt+G",
    triggers: { hookBack: false, newCommit: true, schedule: true, scheduleMinutes: 120, tabCompleted: true },
    queueDelivery: "all",
    ompTheme: "",
  };
  applyLookPayload(changed, live);
  const { queueDelivery: _queue, ompTheme: _theme, ...changedAppearance } = changed;
  expect(appearance).toEqual({
    ...changedAppearance,
    accentOverride: "#5ce1e6",
    statusEffort: "right 2",
  });
  expect("ompTheme" in appearance).toBe(false);
  expect(events).toEqual({ refreshed: 1, queue: ["all"], themes: [], restyled: 1 });

  // An empty snapshot resets state instead of keeping the previous values.
  applyLookPayload({}, live);
  expect(appearance).toEqual(defaults);
  expect(events).toEqual({ refreshed: 2, queue: ["all", "default"], themes: [], restyled: 2 });
});

test("legacy and malformed look values fall back to defaults", () => {
  applyAppearanceLook({
    motion: "nope",
    liveGroup: null,
    outputPreview: "5",
    highlightFailures: null,
    detailRows: 2,
    detailStyle: "unknown",
    detailLineNumbers: 0,
    accentOverride: "red",
    statusEffort: "left nope",
    chimeAfter: -1,
    nativeHint: "  ",
    triggers: { hookBack: "off", newCommit: "on", schedule: 1, scheduleMinutes: 2, tabCompleted: null },
  });
  expect(appearance).toEqual({
    ...defaults,
    triggers: {
      hookBack: false,
      newCommit: true,
      schedule: false,
      scheduleMinutes: 5,
      tabCompleted: false,
    },
  });
  expect(normalizeAppearance(null)).toEqual(defaults);
  expect(normalizeAppearance({ triggers: { scheduleMinutes: 9999 } }).triggers.scheduleMinutes).toBe(1440);
  expect(normalizeAppearance({ triggers: { scheduleMinutes: null } }).triggers.scheduleMinutes).toBe(60);
});

test("queue deletion resets delivery and ompTheme is a one-shot command", () => {
  const { events, live } = liveFakes();
  applyLookPayload({ queueDelivery: "one-at-a-time", ompTheme: "  dracula  " }, live);
  expect(events.queue).toEqual(["one-at-a-time"]);
  expect(events.themes).toEqual(["dracula"]);
  applyLookPayload({ queueDelivery: "bogus", ompTheme: "" }, live);
  expect(events.queue).toEqual(["one-at-a-time", "default"]);
  expect(events.themes).toEqual(["dracula"]);
  applyLookPayload({ ompTheme: "   " }, live);
  expect(events.themes).toEqual(["dracula"]);
  applyLookPayload({}, undefined);
  expect(appearance).toEqual(defaults);
});
