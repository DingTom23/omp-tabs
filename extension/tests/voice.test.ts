import { afterEach, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  WIDGET_KEY,
  applyDictionary,
  buildVoiceWidgetLines,
  formatVoiceTime,
  installVoice,
  normalizeSpeechText,
} from "../src/omp-tabs-voice.ts";

const cleanups = [];
afterEach(() => {
  for (const fn of cleanups.splice(0)) fn();
});

const strip = (s) => String(s ?? "").replace(/\x1b\[[0-9;]*m/g, "");

function voiceFixture(extra = {}) {
  return {
    id: "v1",
    kind: "dictate",
    target: "parent",
    route: "",
    state: "recording",
    code: "",
    detail: "",
    model: "whisper-base",
    language: "zh",
    keyLabel: "Alt+X",
    mode: "tap",
    preview: true,
    confirmed: "先看 ",
    pending: "MCP",
    finalText: "",
    rawText: "",
    inserted: false,
    level: 0.2,
    levels: Array(12).fill(0.2),
    elapsedMs: 62000,
    startedAt: Date.now(),
    ...extra,
  };
}

class FakeVoiceClient {
  constructor(env) {
    this.env = env;
    this.terminated = 0;
    this.cancelCalls = 0;
    this.stopCalls = 0;
    this.stopError = null;
    this.stream = null;
    this.progressListeners = new Set();
    env.clients.push(this);
  }
  onProgress(fn) {
    this.progressListeners.add(fn);
    return () => this.progressListeners.delete(fn);
  }
  emitProgress(event, error) {
    for (const fn of this.progressListeners) fn(event, error);
  }
  startStream(model, options) {
    this.model = model;
    this.options = options;
    this.env.streamStarts++;
    if (this.env.startError) throw new Error(this.env.startError);
    this.stream = {
      pushAudio: (samples) => {
        this.env.audioChunks.push(samples);
      },
      stop: () => {
        this.stopCalls++;
        this.env.stopCalls++;
        if (this.env.stopError) return Promise.reject(new Error(this.env.stopError));
        if (this.env.stopImpl) return this.env.stopImpl(this.options, this);
        return Promise.resolve(this.env.final ?? "final text");
      },
      cancel: () => {
        this.cancelCalls++;
        this.env.cancelCalls++;
      },
    };
    return this.stream;
  }
  downloadModel(model, options) {
    this.env.downloadModels.push(model);
    if (this.env.downloadImpl) return this.env.downloadImpl(model, options, this);
    const steps = this.env.downloadSteps ?? [
      { status: "progress", file: "encoder.onnx", loaded: 50, total: 100 },
      { status: "progress", file: "encoder.onnx", loaded: 100, total: 100 },
    ];
    return (async () => {
      for (const step of steps) {
        if (options?.signal?.aborted) return { ok: false, error: "aborted" };
        options?.onProgress?.(step);
      }
      return { ok: this.env.downloadOk !== false, error: this.env.downloadError };
    })();
  }
  async terminate() {
    this.terminated++;
    this.env.terminateCalls++;
  }
}

function makeLoader(env) {
  return {
    isSttModelCached: async () => {
      env.cacheChecks++;
      if (env.cacheError) throw new Error(env.cacheError);
      return env.cached !== false;
    },
    sttModelCacheDir: () => env.cacheDir ?? "",
    resolveSttModelSpec: (key) => ({ key, label: key }),
    rmsLevel: () => env.audioLevel ?? 0.5,
    SttClient: class {
      constructor() {
        return new FakeVoiceClient(env);
      }
    },
    AudioCapture: {
      open(rate, onAudio) {
        env.captureRate = rate;
        env.onAudio = onAudio;
        env.openCalls++;
        return {
          cancel() {
            env.openCancelCalls++;
          },
          wait() {
            if (env.openPromise) return env.openPromise;
            if (env.openError) return Promise.reject(new Error(env.openError));
            return new Promise((resolve) => {
              setTimeout(() => resolve({ stop: () => env.recorderStops++ }), env.micMs ?? 2);
            });
          },
        };
      },
    },
  };
}

function makeEnv(extra = {}) {
  return {
    clients: [],
    streamStarts: 0,
    stopCalls: 0,
    cancelCalls: 0,
    terminateCalls: 0,
    openCalls: 0,
    openCancelCalls: 0,
    recorderStops: 0,
    cacheChecks: 0,
    audioChunks: [],
    downloadModels: [],
    ...extra,
  };
}

function setup( options = {}) {
  const dir = mkdtempSync(join(tmpdir(), "omp-voice-"));
  cleanups.push(() => rmSync(dir, { recursive: true, force: true }));
  const channel = join(dir, "1.close");
  const handlers = new Map();
  const pi = {
    on(event, fn) {
      if (!handlers.has(event)) handlers.set(event, []);
      handlers.get(event).push(fn);
    },
  };
  const env = options.env ?? makeEnv();
  const lang = options.lang ?? "en";
  const deps = { lang };
  if (options.fixturePath) deps.fixture = options.fixturePath;
  else if (options.loadError) deps.load = async () => { throw new Error(options.loadError); };
  else deps.load = async () => options.loader ?? makeLoader(env);
  const voice = installVoice(pi, channel, deps);
  let editor = options.editor ?? "";
  const inserted = [];
  const widgetCalls = [];
  let sessionId = options.sessionId ?? "session-one";
  let ctx;
  const makeCtx = (sid) => ({
    mode: "tui",
    agent: { kind: "main" },
    sessionManager: { getSessionId: () => sid },
    ui: {
      getEditorText: () => editor,
      setEditorText: (text) => {
        editor = text;
      },
      pasteToEditor: (text) => {
        inserted.push(text);
        editor += text;
      },
      setWidget: (key, lines, opts) => {
        widgetCalls.push({ key, lines, opts });
      },
    },
  });
  ctx = makeCtx(sessionId);
  const fire = (event, target = ctx) => {
    for (const fn of handlers.get(event) ?? []) fn({}, target);
  };
  fire("session_start", ctx);
  let serial = 0;
  const host = {
    dir,
    channel,
    env,
    voice,
    pi,
    handlers,
    inserted,
    widgetCalls,
    get editor() {
      return editor;
    },
    setEditor(value) {
      editor = value;
    },
    get sessionId() {
      return sessionId;
    },
    fire,
    switchSession(nextId = "session-two") {
      sessionId = nextId;
      ctx = makeCtx(nextId);
      fire("session_switch", ctx);
    },
    snapshot() {
      try {
        return JSON.parse(readFileSync(channel + ".voice", "utf8"));
      } catch {
        return null;
      }
    },
    command(cmd) {
      serial++;
      writeFileSync(join(dir, "1.close.vcmd." + String(serial).padStart(10, "0")), JSON.stringify(cmd));
      voice.poll();
    },
    poll() {
      voice.poll();
    },
    currentWidget() {
      for (let i = widgetCalls.length - 1; i >= 0; i--) {
        if (widgetCalls[i].key !== WIDGET_KEY) continue;
        return widgetCalls[i].lines ?? [];
      }
      return [];
    },
    async wait(check, ms = 1500) {
      for (const end = Date.now() + ms; Date.now() < end; await Bun.sleep(5)) {
        voice.poll();
        if (check()) return true;
      }
      voice.poll();
      return check();
    },
    async waitSnap(predicate, ms = 1500) {
      await host.wait(() => {
        const snap = host.snapshot();
        return !!snap && predicate(snap, host);
      }, ms);
      return host.snapshot();
    },
  };
  return host;
}

test("voice polling ignores a command until the launcher publishes it", async () => {
  const h = setup();
  const path = h.channel + ".vcmd.0000000002";
  h.command({ op: "start", id: "v1", model: "whisper-base" });
  expect(await h.wait(() => h.snapshot()?.capture?.state === "recording")).toBe(true);
  writeFileSync(path + ".tmp", JSON.stringify({ op: "stop", id: "v1" }));
  h.poll();
  expect(existsSync(path + ".tmp")).toBe(true);
  renameSync(path + ".tmp", path);
  expect(await h.wait(() => h.snapshot()?.capture?.state === "done")).toBe(true);
  expect(h.inserted).toHaveLength(1);
});

test("cache changes keep the worker path usable and protect existing files", async () => {
  const h = setup();
  const base = h.env.cacheDir = join(h.dir, "cache", "whisper-base");
  mkdirSync(join(base, "onnx"), { recursive: true });
  writeFileSync(join(base, "onnx", "weights.bin"), "model");
  const target = join(h.dir, "语音 缓存", "base");
  const change = async (id, expected, path) => {
    h.command({ op: "cache_path", id, expected, path, model: "whisper-base" });
    const snap = await h.waitSnap((s) => s.cache?.request === id);
    expect(snap.cache.request).toBe(id);
    return snap.cache;
  };
  expect((await change("unsafe", base, join(base, "other"))).code).toBe("cache_change_failed");
  expect((await change("existing", base, h.dir)).code).toBe("cache_change_failed");
  const moved = await change("copy", base, target);
  expect(moved.detail).toBeUndefined();
  expect(moved.path).toBe(realpathSync(target));
  expect(moved.bytes).toBe(5);
  expect(realpathSync(base)).toBe(realpathSync(target));
  expect(readFileSync(join(base, "onnx", "weights.bin"), "utf8")).toBe("model");
  expect((await change("stale", base, "")).code).toBe("cache_change_failed");
  const reset = await change("reset", moved.path, "");
  expect(reset.detail).toBeUndefined();
  expect(realpathSync(base)).not.toBe(realpathSync(target));
  expect(readFileSync(join(base, "onnx", "weights.bin"), "utf8")).toBe("model");
  expect(readFileSync(join(target, "onnx", "weights.bin"), "utf8")).toBe("model");
});

const dictionary = [
  { from: "OMP 塔布斯", to: "omp-tabs" },
  { from: "M C P", to: "MCP" },
  { from: "Git Hub", to: "GitHub" },
];

// --- pure helpers -----------------------------------------------------------

test("dictionary replacement is deterministic and single pass", () => {
  expect(applyDictionary("用 OMP 塔布斯 和 Git Hub 配合 m c p", dictionary)).toBe(
    "用 omp-tabs 和 GitHub 配合 MCP",
  );
  expect(applyDictionary("git   hub", [{ from: "Git Hub", to: "GitHub" }])).toBe("GitHub");
  expect(applyDictionary("a b", [{ from: "a b", to: "X" }, { from: "a", to: "Y" }])).toBe("X");
  expect(applyDictionary("GitHub", [{ from: "GitHub", to: "gh" }, { from: "gh", to: "x" }])).toBe("gh");
  expect(applyDictionary("hello", [])).toBe("hello");
  expect(applyDictionary("", dictionary)).toBe("");
  expect(applyDictionary("M C P 和 MCP", [{ from: "M C P", to: "X" }, { from: "MCP", to: "Y" }])).toBe("X 和 Y");
  expect(normalizeSpeechText("  a \n b\t c  ")).toBe("a b c");
  expect(formatVoiceTime(62000)).toBe("01:02");
  expect(formatVoiceTime(-5)).toBe("00:00");
});

test("widget lines show state, route, waveform, hint and styled preview", () => {
  const en = buildVoiceWidgetLines(voiceFixture(), true);
  const text = strip(en.join("\n"));
  expect(text).toContain("Listening");
  expect(text).toContain("01:02");
  expect(text).toContain("Alt+X again to finish");
  expect(text).toContain("先看");
  expect(text).toContain("MCP");
  const previewLine = en.find((line) => strip(line).includes("MCP"));
  expect(previewLine).toContain("\x1b[38;2;93;104;119m"); // volatile preview is dim

  const child = strip(
    buildVoiceWidgetLines(voiceFixture({ target: "child", route: "Alpha", mode: "hold" }), true).join("\n"),
  );
  expect(child).toContain("subsession Alpha");
  expect(child).toContain("Release Alt+X to finish");

  const zh = strip(buildVoiceWidgetLines(voiceFixture({ mode: "hold" }), false).join("\n"));
  expect(zh).toContain("正在听");
  expect(zh).toContain("松开 Alt+X 结束 · Esc 取消");

  const error = strip(
    buildVoiceWidgetLines(voiceFixture({ state: "error", code: "model_missing", detail: "missing.onnx" }), true).join(
      "\n",
    ),
  );
  expect(error).toContain("Whisper Base is not downloaded");
  expect(error).toContain("Esc dismiss");
  expect(error).not.toContain("Press Alt+X");
  expect(error).toContain("missing.onnx");

  expect(buildVoiceWidgetLines(voiceFixture({ state: "done" }), true)).toEqual([]);
  expect(buildVoiceWidgetLines(voiceFixture({ state: "cancelled" }), true)).toEqual([]);
  expect(buildVoiceWidgetLines(voiceFixture({ kind: "test" }), true)).toEqual([]);
  expect(strip(buildVoiceWidgetLines(voiceFixture({ preview: false }), true).join("\n"))).not.toContain("先看");
});

// --- capture lifecycle ------------------------------------------------------

test("parent dictation previews, applies dictionary, inserts and releases its client", async () => {
  const host = setup({ editor: "existing" });
  host.command({
    op: "start",
    id: "v1",
    kind: "dictate",
    target: "parent",
    model: "whisper-base",
    language: "zh",
    preview: true,
    keyLabel: "Alt+X",
    rules: dictionary,
  });
  let snap = await host.waitSnap((s) => s.capture?.id === "v1" && s.capture.state === "recording");
  expect(snap.capture.model).toBe("whisper-base");
  expect(host.env.clients.length).toBe(1);
  const client = host.env.clients[0];
  expect(host.env.captureRate).toBe(16000);
  expect(client.model).toBe("whisper-base");
  expect(client.options.language).toBe("zh");

  client.options.onPartial("M C P");
  snap = await host.waitSnap((s) => s.capture?.pending === "MCP");
  expect(snap.capture.confirmed).toBe("");
  let widgetText = host.currentWidget().join("\n");
  expect(strip(widgetText)).toContain("MCP");

  client.options.onSegment("Git Hub");
  client.options.onPartial("M C P");
  snap = await host.waitSnap((s) => s.capture?.confirmed === "GitHub" && s.capture.pending === " MCP");
  widgetText = host.currentWidget().join("\n");
  expect(strip(widgetText)).toContain("GitHub MCP");
  expect(widgetText).toContain("\x1b[38;2;93;104;119m");

  host.env.onAudio(null, new Float32Array([0.4]));
  host.env.audioLevel = 0.8;
  host.env.onAudio(null, new Float32Array([0.8]));
  expect(host.env.audioChunks.length).toBe(2);
  await host.waitSnap((s) => s.capture?.levels?.some((v) => v > 0));

  host.env.final = "Git Hub 帮我检查 M C P";
  host.command({ op: "stop", id: "v1" });
  snap = await host.waitSnap((s) => s.capture?.id === "v1" && s.capture.state === "done");
  expect(snap.capture.finalText).toBe("GitHub 帮我检查 MCP");
  expect(snap.capture.rawText).toBe("Git Hub 帮我检查 M C P");
  expect(snap.capture.inserted).toBe(true);
  expect(host.inserted).toEqual([" GitHub 帮我检查 MCP"]);
  expect(host.editor).toBe("existing GitHub 帮我检查 MCP");
  expect(client.stopCalls).toBe(1);
  expect(client.terminated).toBe(1);
  expect(host.env.terminateCalls).toBe(1);
  expect(host.currentWidget()).toEqual([]);
});

test("a second capture starts cleanly after a finished one and spaces Latin text", async () => {
  const host = setup({ editor: "hello", env: makeEnv({ final: "world" }) });
  host.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-small" });
  await host.waitSnap((s) => s.capture?.state === "recording");
  host.command({ op: "stop", id: "v1" });
  await host.waitSnap((s) => s.capture?.state === "done");
  expect(host.inserted).toEqual([" world"]);
  expect(host.editor).toBe("hello world");

  host.setEditor("你好");
  host.env.final = "GitHub";
  host.command({ op: "start", id: "v2", kind: "dictate", target: "parent", model: "whisper-small" });
  await host.waitSnap((s) => s.capture?.id === "v2" && s.capture.state === "recording");
  host.command({ op: "stop", id: "v2" });
  await host.waitSnap((s) => s.capture?.id === "v2" && s.capture.state === "done");
  expect(host.editor).toBe("你好GitHub");
  expect(host.env.clients.every((c) => c.terminated === 1)).toBe(true);
});

test("hold command updates mode and hints; stop after start waits for the microphone", async () => {
  const host = setup();
  host.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await host.waitSnap((s) => s.capture?.state === "recording");
  host.command({ op: "hold", id: "v1" });
  const snap = await host.waitSnap((s) => s.capture?.mode === "hold");
  expect(snap.capture.mode).toBe("hold");
  expect(strip(host.currentWidget().join("\n"))).toContain("Release Alt+X to finish");
  host.command({ op: "cancel", id: "v1" });
  await host.waitSnap((s) => s.capture?.id === "v1" && s.capture.state === "cancelled");

  // Hold released before the microphone finished opening: stop is remembered.
  let releaseMicrophone;
  host.env.openPromise = new Promise((resolve) => {
    releaseMicrophone = resolve;
  });
  host.env.final = "too short";
  host.command({ op: "start", id: "v2", kind: "dictate", target: "parent", model: "whisper-base" });
  host.command({ op: "hold", id: "v2" });
  await host.waitSnap((s) => s.capture?.id === "v2" && s.capture.state === "starting");
  host.command({ op: "stop", id: "v2" });
  releaseMicrophone({ stop: () => host.env.recorderStops++ });
  const done = await host.waitSnap((s) => s.capture?.id === "v2" && s.capture.state === "done");
  expect(done.capture.finalText).toBe("too short");
  expect(host.inserted.join("")).toContain("too short");
});

test("child and test targets never insert text in the parent composer", async () => {
  const host = setup({ env: makeEnv({ final: "M C P" }) });
  host.command({
    op: "start",
    id: "v1",
    kind: "dictate",
    target: "child",
    route: "Alpha",
    model: "whisper-base",
    rules: dictionary,
  });
  await host.waitSnap((s) => s.capture?.state === "recording");
  expect(strip(host.currentWidget().join("\n"))).toContain("subsession Alpha");
  host.command({ op: "stop", id: "v1" });
  let snap = await host.waitSnap((s) => s.capture?.id === "v1" && s.capture.state === "done");
  expect(snap.capture.finalText).toBe("MCP");
  expect(snap.capture.inserted).toBe(false);
  expect(host.inserted).toEqual([]);
  expect(host.editor).toBe("");

  host.command({
    op: "start",
    id: "t1",
    kind: "test",
    target: "test",
    model: "whisper-base",
    preview: true,
    testMs: 30,
    rules: dictionary,
  });
  const recording = await host.waitSnap((s) => s.capture?.id === "t1" && s.capture.state === "recording");
  expect(recording.capture.kind).toBe("test");
  expect(host.currentWidget()).toEqual([]);
  snap = await host.waitSnap((s) => s.capture?.id === "t1" && s.capture.state === "done", 2000);
  expect(snap.capture.finalText).toBe("MCP");
  expect(snap.capture.inserted).toBe(false);
  expect(host.inserted).toEqual([]);
});

test("preview off hides snapshots and widget text but still returns the final transcript", async () => {
  const host = setup({ env: makeEnv({ final: "final" }) });
  host.command({
    op: "start",
    id: "v1",
    kind: "dictate",
    target: "parent",
    model: "whisper-base",
    preview: false,
    rules: [],
  });
  await host.waitSnap((s) => s.capture?.state === "recording");
  const client = host.env.clients[0];
  client.options.onPartial("volatile words");
  client.options.onSegment("done words");
  await Bun.sleep(20);
  host.poll();
  let snap = host.snapshot();
  expect(snap.capture.confirmed).toBe("");
  expect(snap.capture.pending).toBe("");
  expect(strip(host.currentWidget().join("\n"))).not.toContain("volatile");
  host.command({ op: "stop", id: "v1" });
  snap = await host.waitSnap((s) => s.capture?.state === "done");
  expect(snap.capture.finalText).toBe("final");
});

test("cancel during microphone opening closes cleanly and terminal stops discard", async () => {
  const host = setup();
  let releaseMicrophone;
  host.env.openPromise = new Promise((resolve) => {
    releaseMicrophone = resolve;
  });
  host.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await host.wait(() => host.env.openCalls === 1);
  host.command({ op: "cancel", id: "v1" });
  const cancelled = await host.waitSnap((s) => s.capture?.id === "v1" && s.capture.state === "cancelled");
  expect(cancelled.capture.code).toBe("cancelled");
  expect(host.env.clients[0].terminated).toBe(1);
  expect(host.env.openCancelCalls).toBeGreaterThanOrEqual(1);
  releaseMicrophone({ stop: () => host.env.recorderStops++ });
  await Bun.sleep(20);
  host.poll();
  expect(host.snapshot().capture.state).toBe("cancelled");
  expect(host.inserted).toEqual([]);
  expect(host.currentWidget()).toEqual([]);
});

test("recording cancel stops recorder, stream and client and clears the widget", async () => {
  const host = setup();
  host.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await host.waitSnap((s) => s.capture?.state === "recording");
  host.command({ op: "cancel", id: "v1" });
  const snap = await host.waitSnap((s) => s.capture?.state === "cancelled");
  expect(snap.capture.code).toBe("cancelled");
  expect(host.env.cancelCalls).toBe(1);
  expect(host.env.recorderStops).toBe(1);
  expect(host.env.clients[0].terminated).toBe(1);
  expect(host.currentWidget()).toEqual([]);
  expect(host.inserted).toEqual([]);
});

// --- stable error codes -----------------------------------------------------

test("missing model, invalid model and unsupported host report stable codes", async () => {
  const missing = setup({ env: makeEnv({ cached: false }) });
  missing.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  let snap = await missing.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("model_missing");
  expect(missing.env.clients.length).toBe(0);
  expect(strip(missing.currentWidget().join("\n"))).toContain("not downloaded");

  const invalid = setup();
  invalid.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "fluid-speech-pro" });
  snap = await invalid.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("invalid_model");
  expect(invalid.env.cacheChecks).toBe(0);

  const unsupported = setup({ loadError: "missing speech export" });
  unsupported.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  snap = await unsupported.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("unsupported_host");
  expect(snap.capture.detail).toContain("missing speech export");
  expect(strip(unsupported.currentWidget().join("\n"))).toContain("does not expose local speech input");
});

test("microphone, worker, decode and empty recognition errors are distinct", async () => {
  const denied = setup({ env: makeEnv({ openError: "Permission denied by OS" }) });
  denied.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  let snap = await denied.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("mic_denied");
  expect(denied.env.clients[0].terminated).toBe(1);

  const unavailable = setup({ env: makeEnv({ openError: "no default input device" }) });
  unavailable.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  snap = await unavailable.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("mic_unavailable");

  const worker = setup({ env: makeEnv({ startError: "stream start failed" }) });
  worker.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  snap = await worker.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("worker_unavailable");

  const decode = setup({ env: makeEnv({ stopError: "decoder crashed" }) });
  decode.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await decode.waitSnap((s) => s.capture?.state === "recording");
  decode.command({ op: "stop", id: "v1" });
  snap = await decode.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("decode_failed");
  expect(snap.capture.detail).toBe("decoder crashed");
  expect(decode.env.clients[0].terminated).toBe(1);

  const empty = setup({ env: makeEnv({ final: "   " }) });
  empty.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await empty.waitSnap((s) => s.capture?.state === "recording");
  empty.command({ op: "stop", id: "v1" });
  snap = await empty.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("no_speech");
  expect(empty.inserted).toEqual([]);
  expect(empty.env.clients[0].terminated).toBe(1);
});

test("a progress worker error ends the capture with worker_unavailable", async () => {
  const host = setup();
  host.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await host.waitSnap((s) => s.capture?.state === "recording");
  host.env.clients[0].emitProgress({ status: "error" }, "boom");
  const snap = await host.waitSnap((s) => s.capture?.state === "error");
  expect(snap.capture.code).toBe("worker_unavailable");
  expect(host.env.clients[0].terminated).toBe(1);
});

test("session switch cancels an active capture and discards late text", async () => {
  const host = setup({ env: makeEnv({ final: "late words" }) });
  host.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await host.waitSnap((s) => s.capture?.state === "recording");
  host.switchSession("session-two");
  const snap = await host.waitSnap((s) => s.capture?.id === "v1" && s.capture.state === "cancelled");
  expect(snap.capture.code).toBe("session_changed");
  expect(host.inserted).toEqual([]);
  expect(host.currentWidget()).toEqual([]);
  expect(host.env.clients[0].terminated).toBe(1);
  expect(host.env.cancelCalls).toBe(1);
});

test("dismiss clears terminal errors; stop during transcribing still completes", async () => {
  const host = setup({ env: makeEnv({ cached: false }) });
  host.command({ op: "start", id: "v1", kind: "dictate", target: "parent", model: "whisper-base" });
  await host.waitSnap((s) => s.capture?.state === "error");
  host.command({ op: "dismiss", id: "v1" });
  const dismissed = await host.waitSnap((s) => s.capture === null);
  expect(dismissed.capture).toBeNull();

  let releaseStop;
  const second = setup({
    env: makeEnv({
      stopImpl: () =>
        new Promise((resolve) => {
          releaseStop = () => resolve("finished");
        }),
    }),
  });
  second.command({ op: "start", id: "v2", kind: "dictate", target: "parent", model: "whisper-base" });
  await second.waitSnap((s) => s.capture?.state === "recording");
  second.command({ op: "stop", id: "v2" });
  await second.waitSnap((s) => s.capture?.state === "transcribing");
  second.command({ op: "stop", id: "v2" });
  releaseStop();
  const done = await second.waitSnap((s) => s.capture?.state === "done");
  expect(done.capture.finalText).toBe("finished");
  expect(second.inserted).toEqual(["finished"]);
});

// --- model cache and download ----------------------------------------------

test("status reports the resolved cache path and actual disk usage", async () => {
  const host = setup({ env: makeEnv() });
  const cacheDir = join(host.dir, "cache", "whisper-base");
  mkdirSync(join(cacheDir, "nested"), { recursive: true });
  writeFileSync(join(cacheDir, "a.bin"), Buffer.alloc(120));
  writeFileSync(join(cacheDir, "nested", "b.bin"), Buffer.alloc(300));
  host.env.cacheDir = cacheDir;
  host.env.cached = true;
  host.command({ op: "status", model: "whisper-base" });
  const snap = await host.waitSnap((s) => s.cache?.model === "whisper-base" && s.cache.checkedAt > 0);
  expect(snap.cache.cached).toBe(true);
  expect(snap.cache.bytes).toBe(420);
  expect(snap.cache.path).toBe(cacheDir);
  expect(snap.cache.code).toBeUndefined();

  const unsupported = setup({ loadError: "no stt" });
  unsupported.command({ op: "status", model: "whisper-base" });
  const bad = await unsupported.waitSnap((s) => s.cache?.checkedAt > 0);
  expect(bad.cache.cached).toBe(false);
  expect(bad.cache.code).toBe("unsupported_host");
});

test("download aggregates progress across files, verifies cache and terminates its client", async () => {
  const host = setup({ env: makeEnv({ cached: false }) });
  let release, onProgress;
  host.env.downloadImpl = (model, options) =>
    new Promise((resolve) => {
      onProgress = options.onProgress;
      release = (result) => resolve(result);
    });
  host.command({ op: "download", model: "whisper-base" });
  await host.wait(() => !!onProgress);
  onProgress({ status: "progress", file: "encoder.onnx", loaded: 300, total: 600 });
  onProgress({ status: "progress", file: "decoder.onnx", loaded: 100, total: 600 });
  const progress = await host.waitSnap(
    (s) => s.download?.state === "downloading" && s.download.loaded === 400 && s.download.total === 1200,
  );
  expect(progress.download.percent).toBe(33);
  expect(progress.download.file).toBe("decoder.onnx");
  onProgress({ status: "ready", files: { encoder: { loaded: 600, total: 600 }, decoder: { loaded: 600, total: 600 } } });
  await host.wait(() => host.snapshot().download.percent === 100);
  const cacheDir = join(host.dir, "cache");
  mkdirSync(cacheDir, { recursive: true });
  writeFileSync(join(cacheDir, "model.bin"), Buffer.alloc(1200));
  host.env.cacheDir = cacheDir;
  host.env.cached = true;
  release({ ok: true });
  const done = await host.waitSnap(
    (s) => s.download?.state === "done" && s.cache?.cached === true && s.cache.bytes === 1200,
  );
  expect(done.download.percent).toBe(100);
  expect(done.cache.model).toBe("whisper-base");
  expect(host.env.clients[0].terminated).toBe(1);
});

test("download failure and cancellation use distinct states and abort the signal", async () => {
  const failed = setup({ env: makeEnv({ cached: false }) });
  failed.env.downloadImpl = async () => ({ ok: false, error: "network down" });
  failed.command({ op: "download", model: "whisper-small" });
  let snap = await failed.waitSnap((s) => s.download?.state === "error");
  expect(snap.download.code).toBe("download_failed");
  expect(snap.download.detail).toBe("network down");
  expect(failed.env.clients[0].terminated).toBe(1);

  const cancelled = setup({ env: makeEnv({ cached: false }) });
  let signal, release;
  cancelled.env.downloadImpl = (model, options) =>
    new Promise((resolve) => {
      signal = options.signal;
      release = resolve;
    });
  cancelled.command({ op: "download", model: "whisper-base" });
  await cancelled.wait(() => !!signal);
  cancelled.command({ op: "cancel_download" });
  snap = await cancelled.waitSnap((s) => s.download?.state === "cancelled");
  expect(snap.download.state).toBe("cancelled");
  expect(signal.aborted).toBe(true);
  expect(cancelled.env.clients[0].terminated).toBe(1);
  release({ ok: false, error: "aborted" });
  await Bun.sleep(20);
  cancelled.poll();
  expect(cancelled.snapshot().download.state).toBe("cancelled");
  expect(cancelled.env.clients.length).toBe(1);
});

test("invalid download models and nested downloads are rejected without starting a second client", async () => {
  const host = setup({ env: makeEnv({ cached: false }) });
  host.command({ op: "download", model: "nope" });
  const bad = await host.waitSnap((s) => s.download?.state === "error");
  expect(bad.download.code).toBe("invalid_model");
  expect(host.env.clients.length).toBe(0);

  let release, onProgress;
  host.env.downloadImpl = (model, options) =>
    new Promise((resolve) => {
      onProgress = options.onProgress;
      release = resolve;
    });
  host.command({ op: "download", model: "whisper-base" });
  await host.wait(() => !!onProgress);
  host.command({ op: "download", model: "whisper-small" });
  await Bun.sleep(20);
  host.poll();
  expect(host.env.downloadModels).toEqual(["whisper-base"]);
  expect(host.snapshot().download.model).toBe("whisper-base");
  release({ ok: false, error: "stop" });
});

// --- fixture seam -----------------------------------------------------------

test("fixture provider drives real capture flow without a microphone or model", async () => {
  const dir = mkdtempSync(join(tmpdir(), "omp-voice-fixture-"));
  cleanups.push(() => rmSync(dir, { recursive: true, force: true }));
  const fixturePath = join(dir, "fixture.json");
  const cacheDir = join(dir, "cache");
  mkdirSync(cacheDir, { recursive: true });
  writeFileSync(join(cacheDir, "weights.bin"), Buffer.alloc(64));
  writeFileSync(
    fixturePath,
    JSON.stringify({
      cached: true,
      cacheDir,
      partials: ["Git Hub", "Git Hub 草稿"],
      final: "Git Hub 最终",
      partialMs: 15,
      stopMs: 25,
      micMs: 5,
      downloadTickMs: 5,
    }),
  );
  const host = setup({ fixturePath });
  host.command({
    op: "start",
    id: "v1",
    kind: "dictate",
    target: "parent",
    model: "whisper-base",
    rules: [{ from: "Git Hub", to: "GitHub" }],
  });
  const preview = await host.waitSnap((s) => s.capture?.state === "recording" && s.capture.confirmed === "GitHub");
  expect(preview.capture.preview).toBe(true);
  host.command({ op: "stop", id: "v1" });
  const done = await host.waitSnap((s) => s.capture?.state === "done");
  expect(done.capture.finalText).toBe("GitHub 最终");
  expect(host.inserted).toEqual(["GitHub 最终"]);

  host.command({ op: "status", model: "whisper-base" });
  const status = await host.waitSnap((s) => s.cache?.checkedAt > 0);
  expect(status.cache.cached).toBe(true);
  expect(status.cache.bytes).toBe(64);

  host.command({ op: "download", model: "whisper-small" });
  const downloaded = await host.waitSnap((s) => s.download?.model === "whisper-small" && s.download.state === "done");
  expect(downloaded.download.percent).toBe(100);
});

test("shared sttClient singleton is reused without terminate() and unsubscribes on completion", async () => {
  const env = makeEnv({ final: "你好" });
  const shared = new FakeVoiceClient(env);
  let ctorCalls = 0;
  const loader = {
    ...makeLoader(env),
    sttClient: shared,
    SttClient: class {
      constructor() {
        ctorCalls++;
        return new FakeVoiceClient(env);
      }
    },
  };
  const host = setup({ loader });
  host.command({ op: "start", id: "s1", kind: "dictate", target: "parent", model: "whisper-large-v3-turbo" });
  await host.waitSnap((s) => s.capture?.state === "recording");
  expect(shared.progressListeners.size).toBe(1);

  host.command({ op: "stop", id: "s1" });
  const done = await host.waitSnap((s) => s.capture?.state === "done");
  expect(done.capture.finalText).toBe("你好");
  expect(host.inserted).toEqual(["你好"]);
  expect(ctorCalls).toBe(0);
  expect(shared.terminated).toBe(0);
  expect(env.terminateCalls).toBe(0);
  expect(env.cancelCalls).toBe(0);
  expect(shared.progressListeners.size).toBe(0);

  // A later error emitted on the shared client must not affect the finished capture.
  shared.emitProgress({ status: "error", error: "unrelated failure" });
  expect(host.snapshot().capture.state).toBe("done");

  host.command({ op: "download", model: "whisper-small" });
  const downloaded = await host.waitSnap((s) => s.download?.model === "whisper-small" && s.download.state === "done");
  expect(downloaded.download.percent).toBe(100);
  expect(ctorCalls).toBe(0);
  expect(shared.terminated).toBe(0);
  expect(env.terminateCalls).toBe(0);
});

test("installVoice without a channel or host bridge is a no-op", () => {
  const voice = installVoice({ on() {} }, "");
  expect(typeof voice.poll).toBe("function");
  voice.poll();
  expect(typeof installVoice({}, "/tmp/x")?.poll).toBe("function");
});
