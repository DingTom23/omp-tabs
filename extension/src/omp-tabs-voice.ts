// Launcher-driven voice input. The launcher owns the key state machine and
// target binding; this bridge captures the microphone in the source tab's OMP
// process and sends audio to OMP's daemon-shared speech worker. When OMP
// exports its shared `sttClient` singleton, it is reused so normal completions
// never trigger `ModelWorkerHost.terminate()` -> `failAllOpen("stt worker terminated")`;
// otherwise a private `SttClient` is created per capture/download and terminated.
import {
  constants,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  renameSync,
  rmdirSync,
  symlinkSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { copyFile } from "node:fs/promises";
import { basename, dirname, isAbsolute, join, relative, resolve, sep } from "node:path";

export const WIDGET_KEY = "omp-tabs-voice";
export const VOICE_MODELS = {
  "whisper-large-v3-turbo": { label: "Whisper Large V3 Turbo", sizeHint: "~727 MiB" },
  "whisper-small": { label: "Whisper Small", sizeHint: "~190 MB" },
  "whisper-base": { label: "Whisper Base", sizeHint: "~60 MB" },
};
const WAVE = "▁▂▃▄▅▆▇█";
const LEVEL_BARS = 12;
const PREVIEW_WIDTH = 76;
const PREVIEW_LINES = 3;
const ERROR_WIDGET_MS = 8000;

const C = {
  reset: "\x1b[0m",
  dim: "\x1b[38;2;93;104;119m",
  muted: "\x1b[38;2;137;153;171m",
  accent: "\x1b[38;2;132;186;241m",
  green: "\x1b[38;2;131;205;162m",
  amber: "\x1b[38;2;240;187;107m",
  red: "\x1b[38;2;242;133;128m",
  bright: "\x1b[38;2;215;225;237m",
};

const plain = (value, max = 200) => {
  const s = String(value ?? "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/gu, " ")
    .trim();
  return [...s].slice(0, max).join("");
};
const clip = (s, max) => {
  const list = [...String(s ?? "")];
  return list.length > max ? list.slice(0, Math.max(1, max - 1)).join("") + "…" : list.join("");
};

export function normalizeSpeechText(text) {
  return String(text ?? "")
    .replace(/[\p{Cc}\p{Cf}]+/gu, " ")
    .replace(/\s+/g, " ")
    .trim();
}

/** Deterministic single-pass replacement. Longer source phrases win; ASCII case is ignored. */
export function applyDictionary(text, rules) {
  const source = String(text ?? "");
  if (!source || !Array.isArray(rules) || !rules.length) return source;
  const entries = [];
  const seen = new Set();
  let order = 0;
  for (const rule of rules) {
    const from = normalizeSpeechText(rule?.from);
    if (!from) continue;
    const key = from.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    entries.push({ from, to: String(rule?.to ?? ""), key, order: order++, length: [...from].length });
  }
  entries.sort((a, b) => b.length - a.length || a.order - b.order);
  const pattern = entries.map((e) => e.from.split(/\s+/).map((part) => part.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("\\s+")).join("|");
  if (!pattern) return source;
  const map = new Map(entries.map((e) => [e.key, e.to]));
  const re = new RegExp(pattern, "giu");
  return source.replace(re, (match) => map.get(normalizeSpeechText(match).toLowerCase()) ?? match);
}

function previewParts(segments, volatile, rules) {
  const committedRaw = normalizeSpeechText(segments.join(" "));
  const fullRaw = normalizeSpeechText([committedRaw, normalizeSpeechText(volatile)].filter(Boolean).join(" "));
  const full = applyDictionary(fullRaw, rules);
  const committed = applyDictionary(committedRaw, rules);
  if (committed && full.startsWith(committed)) {
    return { confirmed: committed, pending: full.slice(committed.length) };
  }
  return { confirmed: "", pending: full };
}

export function formatVoiceTime(ms) {
  const s = Math.max(0, Math.floor(Number(ms || 0) / 1000));
  return String(Math.floor(s / 60)).padStart(2, "0") + ":" + String(s % 60).padStart(2, "0");
}

function voiceEnergy(level) {
  return Math.min(1, Math.sqrt(Math.max(0, Number(level) || 0) * 5));
}

function waveText(levels) {
  return Array.from({ length: LEVEL_BARS }, (_, i) => {
    const v = Math.max(0, Math.min(1, Number(levels?.[i]) || 0));
    return WAVE[Math.round(v * (WAVE.length - 1))];
  }).join("");
}

function voiceError(code, model, en) {
  const label = VOICE_MODELS[model]?.label ?? model ?? "";
  const map = en
    ? {
        model_missing: `${label || "The speech model"} is not downloaded. Download it in Settings.`,
        mic_unavailable: "Microphone unavailable",
        mic_denied: "Microphone permission was denied",
        worker_unavailable: "The local speech worker is unavailable",
        no_speech: "No speech detected",
        decode_failed: "Could not transcribe the recording",
        session_changed: "The conversation changed; this recording was discarded",
        busy: "Voice input is busy",
        unsupported_host: "This OMP version does not expose local speech input",
        invalid_model: "Unsupported speech model",
        insert_failed: "Could not insert into the composer",
      }
    : {
        model_missing: `尚未下载 ${label || "语音模型"} · 在设置中下载`,
        mic_unavailable: "无法打开麦克风",
        mic_denied: "麦克风权限被拒绝",
        worker_unavailable: "本地语音识别进程不可用",
        no_speech: "没有检测到语音",
        decode_failed: "识别失败",
        session_changed: "会话已切换，本次录音已取消",
        busy: "语音输入正忙",
        unsupported_host: "当前 OMP 不支持本地语音输入",
        invalid_model: "不支持的语音模型",
        insert_failed: "无法写入输入框",
      };
  return map[code] || code;
}

function hintText(capture, en) {
  const key = capture.keyLabel || "Alt+X";
  if (capture.state === "starting") return en ? "Esc cancel" : "Esc 取消";
  if (capture.state === "transcribing") return en ? "Esc cancel" : "Esc 取消";
  if (capture.state === "error") return en ? "Esc dismiss" : "Esc 关闭";
  if (capture.mode === "hold") return en ? `Release ${key} to finish · Esc cancels` : `松开 ${key} 结束 · Esc 取消`;
  return en ? `${key} again to finish · Esc cancels` : `再按 ${key} 结束 · Esc 取消`;
}

function wrapRuns(runs, width, maxLines) {
  const lines = [];
  let row = [];
  let used = 0;
  const push = () => {
    lines.push(row);
    row = [];
    used = 0;
  };
  for (const run of runs) {
    const text = String(run.text ?? "").replace(/[\p{Cc}\p{Cf}]+/gu, " ").replace(/\s+/g, " ");
    for (const { segment } of new Intl.Segmenter(undefined, { granularity: "grapheme" }).segment(text)) {
      let w = 0;
      try {
        w = Bun.stringWidth(segment);
      } catch {
        w = [...segment].length;
      }
      if (used + w > width && used > 0) {
        if (segment === " ") continue;
        push();
      }
      row.push({ text: segment, style: run.style });
      used += w;
    }
  }
  if (row.length) push();
  while (lines.length < maxLines) lines.unshift([]);
  return lines.slice(-maxLines).map((line) => {
    let out = "";
    let active = null;
    for (const part of line) {
      if (part.style !== active) {
        out += C.reset + (part.style || C.bright);
        active = part.style;
      }
      out += part.text;
    }
    return out.trimEnd() + C.reset;
  });
}

export function buildVoiceWidgetLines(capture, en = false) {
  if (!capture || capture.kind === "test") return [];
  if (capture.state === "done" || capture.state === "cancelled") return [];
  const color =
    capture.state === "error" ? C.red : capture.state === "recording" ? C.green : C.accent;
  const glyph = capture.state === "error" ? "!" : capture.state === "recording" ? "●" : "◌";
  const label =
    capture.state === "error"
      ? en
        ? "Voice input unavailable"
        : "语音输入不可用"
      : capture.state === "starting"
        ? en
          ? "Starting…"
          : "正在启动…"
        : capture.state === "recording"
          ? en
            ? "Listening"
            : "正在听"
          : en
            ? "Transcribing…"
            : "正在识别…";
  const parts = [` ${color}${glyph}${C.reset} ${C.bright}${label}${C.reset}`];
  if (capture.route && (capture.target === "child" || capture.target === "parent")) {
    const route = capture.target === "child" ? (en ? `subsession ${capture.route}` : `子会话 ${capture.route}`) : "";
    if (route) parts.push(`${C.dim} → ${C.reset}${C.muted}${plain(route, 30)}${C.reset}`);
  }
  if (capture.state === "recording" || capture.state === "transcribing") {
    parts.push(`  ${C.dim}${formatVoiceTime(capture.elapsedMs)}${C.reset}`);
  }
  if (capture.state === "recording") parts.push(`  ${C.accent}${waveText(capture.levels)}${C.reset}`);
  const hint = hintText(capture, en);
  if (capture.state === "error") {
    parts.push(`  ${C.red}${plain(voiceError(capture.code, capture.model, en), 100)}${C.reset}`);
  }
  parts.push(`  ${C.dim}${hint}${C.reset}`);
  const lines = [parts.join("")];
  if (capture.state === "error" && capture.detail) {
    lines.push(`   ${C.dim}${plain(capture.detail, 140)}${C.reset}`);
  }
  if (capture.preview !== false && capture.state !== "error") {
    const confirmed = String(capture.confirmed || "");
    const pending = String(capture.pending || "");
    if (confirmed || pending) {
      const runs = [];
      if (confirmed) runs.push({ text: confirmed, style: C.bright });
      if (pending) runs.push({ text: pending, style: `${C.dim}` });
      for (const line of wrapRuns(runs, PREVIEW_WIDTH, PREVIEW_LINES)) lines.push("  " + line);
    }
  }
  return lines;
}

function cacheDirBytes(path) {
  let total = 0;
  try {
    for (const name of readdirSync(path)) {
      const child = join(path, name);
      let st;
      try {
        st = lstatSync(child);
      } catch {
        continue;
      }
      if (!st.isSymbolicLink()) total += st.isDirectory() ? cacheDirBytes(child) : st.size;
    }
  } catch {
    /* missing or unreadable cache */
  }
  return total;
}

// OMP's worker always opens its own per-model directory. Redirect only that
// leaf, so native OMP and other tabs continue to resolve the same weights.
async function setCachePath(base, expected, input, en) {
  const fail = (zh, english) => { throw new Error(en ? english : zh); };
  const stat = (path) => lstatSync(path, { throwIfNoEntry: false });
  const original = base + ".omp-tabs-original";
  const lock = base + ".omp-tabs-changing";
  mkdirSync(dirname(base), { recursive: true });
  mkdirSync(lock);
  try {
    const entry = stat(base);
    const linked = entry?.isSymbolicLink();
    const current = linked ? realpathSync(base) : base;
    if (current !== expected) fail("缓存位置已变化，请重新打开。", "Cache changed. Reopen this page.");
    if (input && !isAbsolute(input)) fail("请输入绝对路径。", "Enter an absolute path.");
    const target = input ? resolve(input) : base;
    if (!relative(current, target)) return;
    const reset = !relative(base, target);
    if (reset && !linked) return;
    if (entry && !stat(current)?.isDirectory()) fail("缓存不是目录。", "Cache is not a directory.");
    if (!linked && stat(original)) fail("原缓存备份已存在，无法覆盖。", "Cache backup already exists.");
    const parent = dirname(base);
    const staging = mkdtempSync(join(parent, ".omp-tabs-cache-"));
    const next = join(staging, "next");
    const old = linked ? join(staging, "previous") : original;
    try {
      const restore = reset && stat(original);
      if (!restore) {
        const destination = reset ? next : target;
        // Require a fresh directory. Never merge two different sets of weights.
        if (stat(destination)) fail("目标已存在，请指定新目录。", "Choose a new directory that does not exist.");
        const inside = (root, child) => {
          const rel = relative(root, child);
          return !isAbsolute(rel) && rel !== ".." && !rel.startsWith(".." + sep);
        };
        if (inside(base, destination) || inside(current, destination) || inside(original, destination))
          fail("目标不能放在原缓存内。", "Choose a path outside the current cache.");
        mkdirSync(dirname(destination), { recursive: true });
        if (entry && inside(realpathSync(current), realpathSync(dirname(destination)))) fail("目标指向原缓存内部。", "Destination resolves inside the current cache.");
        mkdirSync(destination);
        if (entry) {
          const copyTree = async (from, to) => {
            for (const name of readdirSync(from)) {
              const src = join(from, name);
              const dst = join(to, name);
              const file = lstatSync(src);
              if ((!file.isFile() && !file.isDirectory()) || /\.tmp(?:\.|$)/.test(basename(src)))
                fail("缓存含链接或未完成的下载。", "Cache contains links or an unfinished download.");
              if (file.isDirectory()) {
                mkdirSync(dst);
                await copyTree(src, dst);
              } else {
                await copyFile(src, dst, constants.COPYFILE_EXCL);
              }
            }
          };
          await copyTree(current, destination);
          if (cacheDirBytes(current) !== cacheDirBytes(destination)) fail("复制校验失败。", "Cache copy size mismatch.");
        }
        if (!reset) symlinkSync(target, next, process.platform === "win32" ? "junction" : "dir");
      }
      // No await between detaching the old path and publishing the new one.
      if (entry) renameSync(base, old);
      try {
        renameSync(restore ? original : next, base);
      } catch (error) {
        if (entry) renameSync(old, base);
        throw error;
      }
      if (linked) unlinkSync(old);
    } finally {
      if (stat(next)?.isSymbolicLink()) unlinkSync(next);
      try { rmdirSync(staging); } catch {}
    }
  } finally {
    rmdirSync(lock);
  }
}

function speechNeedsSpace(current, next) {
  const a = [...String(current || "")].at(-1) ?? "";
  const b = [...String(next || "")][0] ?? "";
  const latin = (ch) => /[A-Za-z0-9]/.test(ch);
  return latin(a) && latin(b);
}

// --- fixture provider (OMP_TABS_VOICE_FIXTURE) ------------------------------

function createFixtureLoader(spec) {
  let downloaded = false;
  const cachePath = spec.cacheDir || join(tmpdir(), "omp-tabs-voice-fixture");
  class FixtureClient {
    constructor() {
      this.listeners = new Set();
      this.terminated = false;
      this.timers = new Set();
    }
    onProgress(listener) {
      this.listeners.add(listener);
      return () => this.listeners.delete(listener);
    }
    startStream(modelKey, options = {}) {
      if (this.terminated) throw new Error("fixture client terminated");
      if (spec.failWorker) {
        const err = new Error(spec.failWorker);
        setTimeout(() => {
          for (const listener of this.listeners) listener({ modelKey, status: "error" }, spec.failWorker);
        }, 20);
        return {
          pushAudio() {},
          stop: () => Promise.reject(err),
          cancel() {},
        };
      }
      const partials = Array.isArray(spec.partials) ? spec.partials : [];
      const segments = Array.isArray(spec.segments) ? spec.segments : [];
      let step = 0;
      const timer = setInterval(() => {
        if (this.terminated) return;
        if (step < partials.length) options.onPartial?.(partials[step++]);
        else if (step - partials.length < segments.length) {
          const at = step++ - partials.length;
          options.onSegment?.(segments[at], at);
        }
      }, Math.max(10, spec.partialMs ?? 55));
      timer.unref?.();
      if (spec.deviceFallback) {
        setTimeout(() => options.onDeviceFallback?.(spec.deviceFallback), 15).unref?.();
      }
      return {
        pushAudio() {},
        stop: () => {
          clearInterval(timer);
          return new Promise((resolve, reject) => {
            setTimeout(() => {
              if (spec.failStop) reject(new Error(spec.failStop));
              else resolve(spec.final ?? "");
            }, Math.max(0, spec.stopMs ?? 80));
          });
        },
        cancel: () => clearInterval(timer),
      };
    }
    async downloadModel(modelKey, { signal, onProgress } = {}) {
      const steps = spec.downloadSteps || [
        { percent: 25, loaded: 150, total: 600, file: "encoder.onnx" },
        { percent: 70, loaded: 420, total: 600, file: "decoder.onnx" },
        { percent: 100, loaded: 600, total: 600, file: "decoder.onnx" },
      ];
      for (const step of steps) {
        if (signal?.aborted) return { ok: false, error: "aborted" };
        if (spec.failDownload) return { ok: false, error: spec.failDownload };
        await new Promise((resolve) => setTimeout(resolve, Math.max(0, spec.downloadTickMs ?? 30)));
        if (signal?.aborted) return { ok: false, error: "aborted" };
        onProgress?.({
          modelKey,
          status: step.percent >= 100 ? "ready" : "progress",
          file: step.file,
          loaded: step.loaded,
          total: step.total,
        });
      }
      downloaded = true;
      return { ok: true };
    }
    async terminate() {
      this.terminated = true;
      this.listeners.clear();
    }
  }
  const AudioCapture = {
    open(_rate, _onAudio) {
      let cancelled = false;
      return {
        cancel() {
          cancelled = true;
        },
        wait() {
          return new Promise((resolve, reject) => {
            setTimeout(() => {
              if (cancelled) reject(new Error("cancelled"));
              else if (spec.failMic) reject(new Error(spec.failMic));
              else resolve({ stop() {} });
            }, Math.max(0, spec.micMs ?? 15));
          });
        },
      };
    },
  };
  return {
    isSttModelCached: async () => spec.cached === true || downloaded,
    sttModelCacheDir: () => cachePath,
    resolveSttModelSpec: (key) => ({ key, label: VOICE_MODELS[key]?.label ?? key, sizeHint: VOICE_MODELS[key]?.sizeHint ?? "" }),
    rmsLevel: (samples) => Math.max(0, Math.min(1, Number(samples?.[0]) || 0)),
    SttClient: FixtureClient,
    AudioCapture,
  };
}

// --- runtime ----------------------------------------------------------------

export function installVoice(pi, channel, deps = {}) {
  const silent = { poll() {} };
  if (!channel || !pi?.on) return silent;
  const en = (deps.lang ?? (process.env.OMP_TABS_LANG === "zh" ? "zh" : "en")) !== "zh";
  const now = deps.now ?? (() => Date.now());
  let modulePromise;
  let fixturePromise;
  function getFixture() {
    const path = deps.fixture ?? process.env.OMP_TABS_VOICE_FIXTURE;
    if (!path) return undefined;
    if (!fixturePromise) {
      fixturePromise = Promise.resolve().then(() => createFixtureLoader(JSON.parse(readFileSync(path, "utf8"))));
    }
    return fixturePromise;
  }
  function loadModule() {
    if (deps.load) return Promise.resolve().then(() => deps.load());
    if (!modulePromise) {
      const fixture = getFixture();
      modulePromise = fixture
        ? fixture
        : Promise.all([import("@oh-my-pi/pi-coding-agent/stt"), import("@oh-my-pi/pi-natives")]).then(
            ([stt, natives]) => ({
              isSttModelCached: stt.isSttModelCached,
              sttModelCacheDir: stt.sttModelCacheDir,
              resolveSttModelSpec: stt.resolveSttModelSpec,
              rmsLevel: stt.rmsLevel,
              sttClient: stt.sttClient,
              SttClient: stt.SttClient,
              AudioCapture: natives.AudioCapture,
            }),
          );
    }
    return modulePromise;
  }

  const S = {
    ctx: null,
    ui: null,
    sessionId: "",
    sessionGen: 0,
    capture: null,
    download: null,
    downloadAbort: null,
    downloadToken: null,
    cache: null,
    dirty: false,
    lastPublished: "",
    lastPublishAt: 0,
    widgetText: "",
    widgetShown: false,
    widgetUi: null,
    chain: Promise.resolve(),
  };

  function publicCapture(c) {
    if (!c) return null;
    return {
      id: c.id,
      kind: c.kind,
      target: c.target,
      route: c.route,
      state: c.state,
      code: c.code || "",
      detail: c.detail || "",
      model: c.model,
      language: c.language,
      keyLabel: c.keyLabel,
      mode: c.mode,
      preview: c.preview,
      confirmed: c.confirmed || "",
      pending: c.pending || "",
      finalText: c.finalText || "",
      rawText: c.rawText || "",
      inserted: c.inserted === true,
      level: c.level || 0,
      levels: Array.from({ length: LEVEL_BARS }, (_, i) => Number(c.levels?.[i]) || 0),
      elapsedMs: c.elapsedMs || 0,
      startedAt: c.startedAt,
      deviceFallback: c.deviceFallback || "",
    };
  }
  function publicDownload(d) {
    if (!d) return null;
    return {
      model: d.model,
      state: d.state,
      code: d.code || "",
      detail: d.detail || "",
      percent: Math.max(0, Math.min(100, Math.round(d.percent || 0))),
      loaded: d.loaded || 0,
      total: d.total || 0,
      file: d.file || "",
      startedAt: d.startedAt,
    };
  }
  function publish(force = false) {
    if (!channel) return;
    const body = JSON.stringify({
      v: 1,
      updated: now(),
      lang: en ? "en" : "zh",
      capture: publicCapture(S.capture),
      download: publicDownload(S.download),
      cache: S.cache,
    });
    if (!force && body === S.lastPublished) return;
    try {
      writeFileSync(channel + ".voice.tmp", body);
      renameSync(channel + ".voice.tmp", channel + ".voice");
      S.lastPublished = body;
      S.lastPublishAt = now();
      S.dirty = false;
    } catch {
      S.dirty = true;
    }
  }
  function publishSoon() {
    if (now() - S.lastPublishAt >= 80) publish(true);
    else S.dirty = true;
  }

  function setWidget(lines) {
    const ui = S.ui;
    if (!ui?.setWidget) return;
    const key = JSON.stringify(lines);
    if (key === S.widgetText) return;
    S.widgetText = key;
    try {
      if (!lines.length) {
        ui.setWidget(WIDGET_KEY, undefined);
        S.widgetShown = false;
      } else {
        ui.setWidget(WIDGET_KEY, lines, { placement: "aboveEditor" });
        S.widgetShown = true;
        S.widgetUi = ui;
      }
    } catch {
      /* host without widgets */
    }
  }
  function updateWidget(c = S.capture) {
    if (!c) {
      setWidget([]);
      return;
    }
    setWidget(buildVoiceWidgetLines(publicCapture(c), en));
  }

  function acquireClient(mod) {
    if (mod?.sttClient) return { client: mod.sttClient, owned: false };
    return { client: new mod.SttClient(), owned: true };
  }

  function clearCapture(c) {
    c.closed = true;
    if (c.tickTimer) clearInterval(c.tickTimer);
    if (c.testTimer) clearTimeout(c.testTimer);
    c.tickTimer = c.testTimer = null;
    try {
      c.offProgress?.();
    } catch {}
    c.offProgress = null;
    try {
      c.recorder?.stop();
    } catch {}
    c.recorder = null;
    if (c.state !== "done") {
      try {
        c.stream?.cancel?.();
      } catch {}
    }
    c.stream = null;
    if (c.client) {
      const client = c.client;
      const owned = c.ownsClient === true;
      c.client = null;
      c.ownsClient = false;
      if (owned) {
        try {
          Promise.resolve(client.terminate?.()).catch(() => {});
        } catch {}
      }
    }
    try {
      c.abort?.abort?.();
    } catch {}
    c.abort = null;
  }
  function cell(c, state, code = "", detail = "") {
    c.state = state;
    c.code = code;
    c.detail = detail;
    if (state !== "recording" && state !== "starting" && c.recordingAt && state === "transcribing") {
      c.elapsedMs = Math.max(c.elapsedMs || 0, now() - c.recordingAt);
    }
  }
  function finishError(c, code, detail = "") {
    if (!c || c.closed) return;
    c.endedAt = now();
    cell(c, "error", code, detail);
    clearCapture(c);
    if (S.capture === c) {
      updateWidget(c);
      // Auto-hide the conversation widget even if the launcher disappeared.
      const timer = setTimeout(() => {
        if (S.capture === c && c.state === "error" && c.kind !== "test") {
          S.ui?.setWidget?.(WIDGET_KEY, undefined);
          S.widgetShown = false;
          S.widgetText = "";
        }
      }, ERROR_WIDGET_MS);
      timer.unref?.();
    }
    publish(true);
  }
  function cancelCapture(id, code = "cancelled") {
    const c = S.capture;
    if (!c || c.closed || (id && c.id !== id)) return false;
    if (c.state === "done" || c.state === "cancelled" || c.state === "error") return false;
    c.endedAt = now();
    if (c.recordingAt && (c.state === "recording" || c.state === "transcribing" || c.state === "starting")) {
      c.elapsedMs = Math.max(c.elapsedMs || 0, now() - (c.recordingAt || c.startedAt));
    }
    cell(c, "cancelled", code);
    clearCapture(c);
    updateWidget(null);
    publish(true);
    return true;
  }
  function stopAfterStart(c) {
    c.stopAfterStart = true;
    if (c.state === "recording") void beginStop(c);
  }
  function stopCapture(id) {
    const c = S.capture;
    if (!c || c.closed || (id && c.id !== id)) return false;
    if (c.state === "starting") {
      stopAfterStart(c);
      return true;
    }
    if (c.state === "recording") {
      void beginStop(c);
      return true;
    }
    return false;
  }
  async function beginStop(c) {
    if (!c || c.closed || c.state !== "recording") return;
    if (c.recorder) {
      try {
        c.recorder.stop();
      } catch {}
      c.recorder = null;
    }
    if (c.recordingAt) c.elapsedMs = Math.max(c.elapsedMs || 0, now() - c.recordingAt);
    if (c.tickTimer) {
      clearInterval(c.tickTimer);
      c.tickTimer = null;
    }
    if (c.testTimer) {
      clearTimeout(c.testTimer);
      c.testTimer = null;
    }
    cell(c, "transcribing");
    updateWidget(c);
    publish(true);
    try {
      const finalRaw = normalizeSpeechText(await c.stream.stop());
      if (c.closed || S.capture !== c) return;
      if (!finalRaw) {
        finishError(c, "no_speech");
        return;
      }
      const finalText = applyDictionary(finalRaw, c.rules);
      c.rawText = finalRaw;
      c.finalText = finalText;
      c.confirmed = finalText;
      c.pending = "";
      c.rawSegments = [];
      c.volatile = "";
      if (c.kind === "dictate" && c.target === "parent") {
        const ctx = S.ctx;
        if (!ctx || S.sessionId !== c.sessionId || S.sessionGen !== c.sessionGen) {
          finishError(c, "session_changed");
          return;
        }
        try {
          const current = String(ctx.ui?.getEditorText?.() ?? "");
          const text = speechNeedsSpace(current, finalText) ? " " + finalText : finalText;
          if (typeof ctx.ui?.pasteToEditor === "function") ctx.ui.pasteToEditor(text);
          else if (typeof ctx.ui?.setEditorText === "function") ctx.ui.setEditorText(current + text);
          else throw new Error("editor insertion unavailable");
          c.inserted = true;
        } catch (error) {
          finishError(c, "insert_failed", error instanceof Error ? error.message : String(error));
          return;
        }
      }
      c.endedAt = now();
      cell(c, "done");
      clearCapture(c);
      updateWidget(null);
      publish(true);
    } catch (error) {
      if (c.closed || S.capture !== c) return;
      const message = error instanceof Error ? error.message : String(error);
      const code = /worker|model|load|download|onnx|speech/i.test(message) ? "worker_unavailable" : "decode_failed";
      finishError(c, code, message);
    }
  }

  function updatePreview(c) {
    if (c.preview === false) {
      c.confirmed = "";
      c.pending = "";
      return;
    }
    const parts = previewParts(c.segments, c.volatile, c.rules);
    c.confirmed = parts.confirmed;
    c.pending = parts.pending;
  }

  function startCapture(cmd) {
    if (S.capture && !["done", "cancelled", "error"].includes(S.capture.state) && !S.capture.closed) {
      // A launcher should never overlap captures; ignore rather than truncate an active one.
      return;
    }
    if (!S.ctx || !S.sessionId) return;
    const id = plain(cmd.id, 128);
    if (!id) return;
    const kind = cmd.kind === "test" ? "test" : "dictate";
    const target = kind === "test" ? "test" : cmd.target === "child" ? "child" : "parent";
    const model = String(cmd.model ?? "");
    const language = cmd.language === undefined || cmd.language === null ? "zh" : String(cmd.language);
    const c = {
      id,
      kind,
      target,
      route: plain(cmd.route ?? "", 60),
      model,
      language,
      keyLabel: plain(cmd.keyLabel || "Alt+X", 24),
      mode: "tap",
      hintMode: "tap",
      preview: cmd.preview !== false,
      rules: Array.isArray(cmd.rules) ? cmd.rules.map((r) => ({ from: String(r?.from ?? ""), to: String(r?.to ?? "") })) : [],
      state: "starting",
      code: "",
      detail: "",
      confirmed: "",
      pending: "",
      finalText: "",
      rawText: "",
      inserted: false,
      level: 0,
      levels: Array(LEVEL_BARS).fill(0),
      elapsedMs: 0,
      startedAt: now(),
      recordingAt: 0,
      sessionId: S.sessionId,
      sessionGen: S.sessionGen,
      segments: [],
      volatile: "",
      closed: false,
      recorder: null,
      stream: null,
      client: null,
      ownsClient: false,
      offProgress: null,
      abort: null,
      tickTimer: null,
      testTimer: null,
      stopAfterStart: false,
      pendingLevel: 0,
      testMs: Number(cmd.testMs) > 0 ? Number(cmd.testMs) : 5000,
    };
    S.capture = c;
    publish(true);
    updateWidget(c);

    if (!Object.hasOwn(VOICE_MODELS, model)) {
      finishError(c, "invalid_model", model);
      return;
    }
    // Startup runs detached so stop/cancel/hold commands queued behind start
    // are processed immediately, even while microphone opening is pending.
    void (async () => {
    let mod;
    try {
      mod = await loadModule();
    } catch (error) {
      if (S.capture === c && !c.closed) {
        finishError(c, "unsupported_host", error instanceof Error ? error.message : String(error));
      }
      return;
    }
    if (c.closed || S.capture !== c) return;
    try {
      if (!(await mod.isSttModelCached(model))) {
        if (S.capture === c && !c.closed) finishError(c, "model_missing", model);
        return;
      }
    } catch (error) {
      if (S.capture === c && !c.closed) {
        finishError(c, "worker_unavailable", error instanceof Error ? error.message : String(error));
      }
      return;
    }
    if (c.closed || S.capture !== c) return;
    c.abort = new AbortController();
    let client;
    try {
      const acquired = acquireClient(mod);
      client = acquired.client;
      c.client = client;
      c.ownsClient = acquired.owned;
      c.offProgress = client.onProgress?.((event, error) => {
        if (c.closed || S.capture !== c) return;
        if (event?.status === "error" && (c.state === "starting" || c.state === "recording" || c.state === "transcribing")) {
          finishError(c, "worker_unavailable", String(error || event.error || "speech worker error"));
        }
      }) ?? null;
      c.stream = client.startStream(model, {
        language: language === "auto" || language === "" ? undefined : language,
        signal: c.abort.signal,
        onPartial: (text) => {
          if (c.closed || S.capture !== c) return;
          c.volatile = String(text ?? "");
          updatePreview(c);
          publishSoon();
          updateWidget(c);
        },
        onSegment: (text) => {
          if (c.closed || S.capture !== c) return;
          const t = normalizeSpeechText(text);
          if (t) c.segments.push(t);
          c.volatile = "";
          updatePreview(c);
          publishSoon();
          updateWidget(c);
        },
        onDeviceFallback: (fb) => {
          if (c.closed || S.capture !== c) return;
          c.deviceFallback = `${fb?.device ?? ""} → ${fb?.fallbackDevice ?? "cpu"}`;
          publishSoon();
          updateWidget(c);
        },
      });
    } catch (error) {
      finishError(c, "worker_unavailable", error instanceof Error ? error.message : String(error));
      return;
    }
    // Open the microphone. Audio is accepted once the recorder resolves.
    let recorder;
    try {
      const opening = mod.AudioCapture.open(16000, (error, samples) => {
        if (c.closed || S.capture !== c || c.state !== "recording") return;
        if (error) {
          finishError(c, "mic_unavailable", error.message || String(error));
          return;
        }
        try {
          c.stream?.pushAudio?.(samples);
        } catch {}
        try {
          c.pendingLevel = Math.max(c.pendingLevel, voiceEnergy(mod.rmsLevel?.(samples) ?? 0));
        } catch {}
      });
      const cancelOpening = () => opening.cancel?.();
      c.abort.signal.addEventListener("abort", cancelOpening, { once: true });
      try {
        recorder = await opening.wait();
      } finally {
        c.abort?.signal.removeEventListener("abort", cancelOpening);
      }
    } catch (error) {
      if (c.closed || S.capture !== c) return;
      if (c.abort?.signal.aborted) return;
      const message = error instanceof Error ? error.message : String(error);
      finishError(c, /denied|permission|notallowed/i.test(message) ? "mic_denied" : "mic_unavailable", message);
      return;
    }
    if (c.closed || S.capture !== c) {
      try {
        recorder?.stop();
      } catch {}
      return;
    }
    c.recorder = recorder;
    c.recordingAt = now();
    c.state = "recording";
    c.tickTimer = setInterval(() => {
      if (c.closed || S.capture !== c || c.state !== "recording") return;
      c.elapsedMs = now() - c.recordingAt;
      const next = Math.max(0, Math.min(1, c.pendingLevel));
      c.pendingLevel = 0;
      c.level = next;
      c.levels.push(next);
      while (c.levels.length > LEVEL_BARS) c.levels.shift();
      publish(true);
      updateWidget(c);
    }, 100);
    c.tickTimer.unref?.();
    if (kind === "test") {
      c.testTimer = setTimeout(() => {
        if (S.capture === c && c.state === "recording") void beginStop(c);
      }, c.testMs);
      c.testTimer.unref?.();
    }
    publish(true);
    updateWidget(c);
    if (c.stopAfterStart) void beginStop(c);
    })();
  }

  function dismiss(captureID) {
    const c = S.capture;
    if (!c) return;
    if (captureID && c.id !== captureID) return;
    if (["starting", "recording", "transcribing"].includes(c.state) && !c.closed) return;
    c.closed = true;
    S.capture = null;
    updateWidget(null);
    publish(true);
  }

  // --- cache + downloads ----------------------------------------------------
  async function refreshCache(model, change) {
    const key = String(model || "");
    if (!Object.hasOwn(VOICE_MODELS, key)) {
      S.cache = { model: key, cached: false, bytes: 0, path: "", code: "invalid_model" };
      publish(true);
      return;
    }
    try {
      const mod = await loadModule();
      const base = String(mod.sttModelCacheDir(mod.resolveSttModelSpec(key)) ?? "");
      let error;
      if (change) {
        try {
          if (!isAbsolute(base) || typeof change.path !== "string") throw new Error("Invalid cache path");
          if (S.download?.state === "downloading" || (S.capture && !S.capture.closed))
            throw new Error(en ? "Finish recording or downloading first." : "请先结束录音或下载。");
          await setCachePath(base, change.expected, change.path, en);
        } catch (e) {
          error = e.message ?? String(e);
        }
      }
      const cached = (await mod.isSttModelCached(key)) === true;
      const path = base && lstatSync(base, { throwIfNoEntry: false })?.isSymbolicLink()
        ? (existsSync(base) ? realpathSync(base) : base) : base;
      const bytes = path ? cacheDirBytes(path) : 0;
      S.cache = { model: key, cached, bytes, path, checkedAt: now(), request: change?.id,
        code: error ? "cache_change_failed" : undefined, detail: error };
    } catch (error) {
      S.cache = {
        model: key,
        cached: false,
        bytes: 0,
        path: "",
        checkedAt: now(),
        request: change?.id,
        code: "unsupported_host",
        detail: error instanceof Error ? error.message : String(error),
      };
    }
    publish(true);
  }

  async function startDownload(cmd) {
    const model = String(cmd.model ?? "");
    if (!Object.hasOwn(VOICE_MODELS, model)) {
      S.download = { model, state: "error", code: "invalid_model", detail: "", percent: 0, loaded: 0, total: 0, file: "", startedAt: now() };
      publish(true);
      return;
    }
    if (S.download?.state === "downloading") return;
    const token = {
      model,
      state: "downloading",
      code: "",
      detail: "",
      percent: 0,
      loaded: 0,
      total: 0,
      file: "",
      startedAt: now(),
      abort: new AbortController(),
      client: null,
      ownsClient: false,
    };
    S.download = token;
    S.downloadToken = token;
    publish(true);
    let mod;
    try {
      mod = await loadModule();
    } catch (error) {
      if (S.downloadToken === token) {
        S.download = { ...token, state: "error", code: "unsupported_host", detail: error instanceof Error ? error.message : String(error), abort: null, client: null };
        delete S.download.abort;
        publish(true);
      }
      return;
    }
    if (S.downloadToken !== token || token.abort.signal.aborted) return;
    try {
      const acquired = acquireClient(mod);
      const client = acquired.client;
      token.client = client;
      token.ownsClient = acquired.owned;
      const files = new Map();
      const result = await client.downloadModel(model, {
        signal: token.abort.signal,
        onProgress: (event) => {
          if (S.downloadToken !== token || token.abort.signal.aborted) return;
          if ((event?.status === "progress" || event?.status === "progress_total") && event.file && Number.isFinite(event.loaded) && Number.isFinite(event.total) && event.total > 0) {
            files.set(event.file, { loaded: event.loaded, total: event.total });
          }
          if (event?.files && typeof event.files === "object") {
            for (const [name, state] of Object.entries(event.files)) {
              if (Number.isFinite(state?.loaded) && Number.isFinite(state?.total) && state.total > 0) {
                files.set(name, { loaded: state.loaded, total: state.total });
              }
            }
          }
          let loaded = 0;
          let total = 0;
          for (const f of files.values()) {
            loaded += f.loaded;
            total += f.total;
          }
          const settled = event?.status === "ready" || event?.status === "done";
          token.loaded = loaded;
          token.total = total;
          const derived = total > 0 ? Math.min(100, Math.round((loaded / total) * 100)) : settled ? 100 : 0;
          token.percent = Number.isFinite(event?.progress) ? Math.max(derived, Math.min(100, Math.round(event.progress * 100))) : settled ? Math.max(derived, 100) : derived;
          if (event?.file) token.file = event.file;
          publishSoon();
          S.dirty = true;
        },
      });
      if (S.downloadToken !== token) return;
      if (token.abort.signal.aborted) {
        S.download = { model, state: "cancelled", code: "", detail: "", percent: token.percent, loaded: token.loaded, total: token.total, file: token.file, startedAt: token.startedAt };
        publish(true);
        return;
      }
      const cached = result?.ok === true && (await mod.isSttModelCached(model)) === true;
      if (cached) {
        S.download = { model, state: "done", code: "", detail: "", percent: 100, loaded: token.loaded, total: token.total, file: token.file, startedAt: token.startedAt };
        await refreshCache(model);
      } else {
        const detail = result?.error || "download failed";
        S.download = { model, state: "error", code: "download_failed", detail: String(detail), percent: token.percent, loaded: token.loaded, total: token.total, file: token.file, startedAt: token.startedAt };
        publish(true);
      }
    } catch (error) {
      if (S.downloadToken !== token) return;
      if (token.abort.signal.aborted) {
        S.download = { model, state: "cancelled", code: "", detail: "", percent: token.percent, loaded: token.loaded, total: token.total, file: token.file, startedAt: token.startedAt };
      } else {
        S.download = { model, state: "error", code: "download_failed", detail: error instanceof Error ? error.message : String(error), percent: token.percent, loaded: token.loaded, total: token.total, file: token.file, startedAt: token.startedAt };
      }
      publish(true);
    } finally {
      const client = token.client;
      const owned = token.ownsClient === true;
      token.client = null;
      token.ownsClient = false;
      if (client && owned) {
        try {
          Promise.resolve(client.terminate?.()).catch(() => {});
        } catch {}
      }
    }
  }
  function cancelDownload() {
    const token = S.downloadToken;
    if (!token || token.state !== "downloading") return;
    S.downloadToken = null;
    const client = token.client;
    const owned = token.ownsClient === true;
    token.client = null;
    token.ownsClient = false;
    try {
      token.abort?.abort();
    } catch {}
    if (client && owned) {
      try {
        Promise.resolve(client.terminate?.()).catch(() => {});
      } catch {}
    }
    S.download = { model: token.model, state: "cancelled", code: "", detail: "", percent: token.percent, loaded: token.loaded, total: token.total, file: token.file, startedAt: token.startedAt };
    publish(true);
  }

  function hold(id) {
    const c = S.capture;
    if (!c || c.closed || c.id !== id || !["starting", "recording"].includes(c.state)) return;
    c.mode = "hold";
    c.hintMode = "hold";
    publish(true);
    updateWidget(c);
  }

  async function handleCommand(cmd) {
    const op = String(cmd?.op ?? "");
    if (op === "start") return void startCapture(cmd);
    if (op === "stop") return void stopCapture(cmd.id);
    if (op === "cancel") return void cancelCapture(cmd.id, "cancelled");
    if (op === "hold") return hold(cmd.id);
    if (op === "dismiss") return dismiss(cmd.id);
    if (op === "status") return void refreshCache(cmd.model);
    if (op === "cache_path") return refreshCache(cmd.model, cmd);
    if (op === "download") return void startDownload(cmd);
    if (op === "cancel_download") return cancelDownload();
  }

  function processCommands() {
    const dir = dirname(channel);
    const prefix = basename(channel) + ".vcmd.";
    let names = [];
    try {
      // writeControl publishes by renaming a .tmp file. Reading or unlinking
      // that file before the rename can lose a stop or cancel command.
      names = readdirSync(dir)
        .filter((name) => name.startsWith(prefix) && /^\d+$/.test(name.slice(prefix.length)))
        .sort();
    } catch {
      return;
    }
    for (const name of names) {
      const path = join(dir, name);
      let raw;
      try {
        raw = readFileSync(path, "utf8");
        unlinkSync(path);
      } catch {
        continue;
      }
      let cmd;
      try {
        cmd = JSON.parse(raw);
      } catch {
        continue;
      }
      S.chain = S.chain.then(() => handleCommand(cmd)).catch(() => {});
    }
  }

  function cancelForSession() {
    if (S.capture && !S.capture.closed && ["starting", "recording", "transcribing"].includes(S.capture.state)) {
      cancelCapture(S.capture.id, "session_changed");
    }
  }
  function bind(ctx) {
    if (!ctx || ctx.agent?.kind !== "main") return;
    const id = ctx.sessionManager?.getSessionId?.() || "";
    const changed = S.sessionId && id !== S.sessionId;
    if (changed) cancelForSession();
    S.sessionGen++;
    S.ctx = ctx;
    S.ui = ctx.ui;
    S.sessionId = id;
    if (!S.capture) {
      // A previous session's widget must not linger on the new screen.
      S.widgetText = "";
      S.widgetShown = false;
      try {
        ctx.ui?.setWidget?.(WIDGET_KEY, undefined);
      } catch {}
    }
    publish(true);
  }
  pi.on("session_start", (_ev, ctx) => bind(ctx));
  pi.on("session_switch", (_ev, ctx) => bind(ctx));
  pi.on("session_branch", (_ev, ctx) => bind(ctx));
  pi.on("session_tree", (_ev, ctx) => bind(ctx));
  pi.on("session_before_switch", () => cancelForSession());
  pi.on("session_before_branch", () => cancelForSession());
  pi.on("session_before_tree", () => cancelForSession());
  pi.on("session_clear", (_ev, ctx) => {
    cancelForSession();
    if (ctx) bind(ctx);
  });
  pi.on("session_shutdown", () => {
    cancelForSession();
    cancelDownload();
    if (S.capture && S.capture.closed) S.capture = null;
    setWidget([]);
    S.capture = null;
    S.ctx = null;
    S.ui = null;
    S.sessionId = "";
    publish(true);
  });

  function poll() {
    processCommands();
    if (S.dirty) publish(false);
    if (S.capture?.state === "recording" && S.capture.recordingAt) {
      S.capture.elapsedMs = now() - S.capture.recordingAt;
    }
  }
  return { poll };
}
