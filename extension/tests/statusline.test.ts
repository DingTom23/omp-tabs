import { afterEach, expect, test } from "bun:test";
import { appearance } from "../src/omp-tabs-look.ts";
import {
  effortLook,
  effortThemeToken,
  injectEffortSegments,
  installStatusEffort,
  parseEffortPlacement,
} from "../src/omp-tabs-statusline.ts";

const previousEffort = appearance.statusEffort;
afterEach(() => {
  appearance.statusEffort = previousEffort;
});

function fakeSignal(initial) {
  let value = initial;
  const read = () => value;
  read.set = (next) => {
    value = typeof next === "function" ? next(value) : next;
  };
  return read;
}

const seg = (id, side) => ({
  kind: "seg",
  props: () => ({ role: `omp.status.${id}`, side, term: { pieces: [{ t: id }] } }),
  children: () => [],
});

function fixture() {
  const painters = new Map();
  const handlers = new Map();
  const wrap = async (kind, role, apply) => {
    const key = `${kind}|${role}`;
    painters.set(key, apply);
    return () => painters.delete(key);
  };
  const pi = {
    on: (name, fn) => {
      handlers.set(name, [...(handlers.get(name) ?? []), fn]);
    },
  };
  const fire = (name, event, ctx) => {
    for (const fn of handlers.get(name) ?? []) fn({ type: name, ...event }, ctx);
  };
  const seen = { modelProps: null };
  const cx = {
    width: 100,
    paint: (node) => {
      const props = node.props();
      if (props.role === "omp.status.effort") {
        const piece = props.term.pieces[0];
        if (piece.icon) return { rows: [`effort:${piece.icon}/${piece.else}`] };
        return { rows: [props.term.pieces.map((p) => p.t ?? "").join("")] };
      }
      if (props.role === "omp.status.model") seen.modelProps = props;
      return { rows: [String(props.role ?? "").replace("omp.status.", "")] };
    },
  };
  const render = (key, group, native) => {
    const apply = painters.get(key);
    if (!apply) throw new Error(`missing painter ${key}`);
    const next = (node) => {
      const props = node.props();
      const segs = props.term?.segs ?? node.children();
      const visible = segs.filter((child) => {
        const side = child.props().side === "right" ? "right" : "left";
        return group === "both" || side === group;
      });
      const rows = visible.map((child) => cx.paint(child).rows[0]).filter(Boolean);
      return { rows: [rows.join("|")] };
    };
    const node = {
      kind: "status",
      props: () => ({ term: { segs: native } }),
      children: () => native,
      key: () => key,
      onDispose: () => {},
    };
    return apply(next, node, cx).rows[0];
  };
  const mainCtx = (thinkingLevel) => ({
    mode: "tui",
    agent: { kind: "main" },
    thinkingLevel,
    model: { provider: "local", id: "model" },
  });
  return { painters, pi, fire, render, mainCtx, seen };
}

test("parseEffortPlacement reads default, side, index and off", () => {
  expect(parseEffortPlacement(undefined)).toEqual({ side: "left", index: null });
  expect(parseEffortPlacement("")).toEqual({ side: "left", index: null });
  expect(parseEffortPlacement("right")).toEqual({ side: "right", index: null });
  expect(parseEffortPlacement("left 2")).toEqual({ side: "left", index: 2 });
  expect(parseEffortPlacement("off")).toEqual({ side: "off", index: null });
  expect(parseEffortPlacement("left nope")).toEqual({ side: "left", index: null });
});

test("effort look uses OMP thinking tokens and falls back to plain level text", () => {
  expect(effortThemeToken("high")).toBe("thinkingHigh");
  expect(effortThemeToken("max")).toBe("thinkingMax");
  expect(effortThemeToken("auto")).toBe("muted");
  expect(effortThemeToken("bogus")).toBe("thinkingOff");
  expect(effortLook("high")?.pieces[0]).toMatchObject({
    icon: "thinking.high",
    else: "high",
    s: "thinkingHigh",
  });
  expect(effortLook("off")?.pieces.map((piece) => piece.t ?? piece.icon)).toEqual([
    "status.disabled",
    "off",
  ]);
  expect(effortLook("")).toBeNull();
});

test("injectEffortSegments inserts at side index and appends at group end", () => {
  const native = [seg("path", "left"), seg("git", "left"), seg("model", "right")];
  const effort = seg("effort", "left");
  const state = (side, index, level = "high") => ({ side, index, level });
  expect(injectEffortSegments(native, effort, state("left", 1)).map((n) => n.props().role)).toEqual([
    "omp.status.path",
    "omp.status.effort",
    "omp.status.git",
    "omp.status.model",
  ]);
  expect(injectEffortSegments(native, effort, state("left", null)).map((n) => n.props().role)).toEqual([
    "omp.status.path",
    "omp.status.git",
    "omp.status.effort",
    "omp.status.model",
  ]);
  expect(injectEffortSegments(native, effort, state("right", null)).map((n) => n.props().role)).toEqual([
    "omp.status.path",
    "omp.status.git",
    "omp.status.model",
    "omp.status.effort",
  ]);
  expect(injectEffortSegments(native, effort, state("off", 0))).toBe(native);
  expect(injectEffortSegments(native, effort, state("left", 0, ""))).toBe(native);
});

test("status effort painter renders below the prompt, follows thinking changes and side updates", async () => {
  appearance.statusEffort = "left 1";
  const f = fixture();
  const controller = installStatusEffort(f.pi, {
    signalFactory: fakeSignal,
    wrap: async (kind, role, apply) => {
      f.painters.set(`${kind}|${role}`, apply);
      return () => f.painters.delete(`${kind}|${role}`);
    },
  });
  await controller.ready;
  const native = [seg("path", "left"), seg("git", "left"), seg("model", "right")];

  // Before any session event the effort value is unknown and must stay hidden.
  expect(f.render("status|omp.status", "left", native)).toBe("path|git");

	f.fire("session_start", {}, f.mainCtx("high"));
	await controller.attach();
	expect(controller.state()).toMatchObject({ level: "high", side: "left", index: 1 });
  expect(f.render("status|omp.status", "left", native)).toBe("path|effort:thinking.high/high|git");

  f.fire("thinking_level_changed", {}, f.mainCtx("max"));
  expect(controller.state().level).toBe("max");
  expect(f.render("status|omp.status", "left", native)).toBe("path|effort:thinking.max/max|git");

  // Same level changes ("auto" -> "high") still repaint after a model change.
  f.fire("model_changed", {}, f.mainCtx("auto"));
  expect(f.render("status|omp.status", "left", native)).toBe("path|effort:thinking.auto/auto|git");

  // Right-side placement moves the segment to the top-rule chip painter.
  appearance.statusEffort = "right";
  controller.refresh();
  expect(controller.state()).toMatchObject({ side: "right", index: null });
  expect(f.render("status|omp.status", "left", native)).toBe("path|git");
  expect(f.render("status|omp.status.top", "right", native)).toBe("model|effort:thinking.auto/auto");

  appearance.statusEffort = "off";
  controller.refresh();
  expect(controller.state().side).toBe("off");
  expect(f.render("status|omp.status.top", "right", native)).toBe("model");

  controller.dispose();
  expect(f.painters.has("status|omp.status")).toBe(false);
  expect(f.painters.has("status|omp.status.top")).toBe(false);
});

test("status effort tracks the sibling model segment without relying on events", async () => {
  appearance.statusEffort = "left 2";
  const f = fixture();
  const controller = installStatusEffort(f.pi, {
    signalFactory: fakeSignal,
    wrap: async (kind, role, apply) => {
      f.painters.set(`${kind}|${role}`, apply);
      return () => f.painters.delete(`${kind}|${role}`);
    },
  });
  await controller.ready;
  let level = "high";
  const model = {
    kind: "seg",
    props: () => ({
      role: "omp.status.model",
      side: "right",
      term: { pieces: [{ icon: `thinking.${level}`, else: level, lead: true }] },
      spans: [
        { t: "Model", s: "statusLineModel" },
        { t: " · ", s: "dim" },
        ...(level === "auto"
          ? [{ t: "auto", s: "muted" }]
          : [{ t: level, s: level === "max" ? "thinkingMax" : "thinkingHigh" }]),
      ],
    }),
    children: () => [],
  };
  const native = [seg("path", "left"), seg("git", "left"), model];
  expect(controller.state().level).toBe("");
  expect(f.render("status|omp.status", "left", native)).toBe("path|git|effort:thinking.high/high");
  // Model keeps its name while the native compact thinking prefix moves to effort.
  expect(f.render("status|omp.status.top", "right", native)).toBe("model");
  expect(f.seen.modelProps.term.pieces.some((piece) => piece.icon === "thinking.high")).toBe(false);
  expect(f.seen.modelProps.spans.some((span) => span.s === "thinkingHigh")).toBe(false);
  expect(f.seen.modelProps.spans.map((span) => span.t)).toEqual(["Model"]);

  level = "max";
  expect(f.render("status|omp.status", "left", native)).toBe("path|git|effort:thinking.max/max");

  level = "auto";
  expect(f.render("status|omp.status", "left", native)).toBe("path|git|effort:thinking.auto/auto");

  appearance.statusEffort = "off";
  controller.refresh();
  expect(f.render("status|omp.status", "left", native)).toBe("path|git");
  // Hiding our effort restores OMP's native model thinking prefix.
  expect(f.render("status|omp.status.top", "right", native)).toBe("model");
  expect(f.seen.modelProps.term.pieces.some((piece) => piece.icon === "thinking.auto")).toBe(true);
  controller.dispose();
});
