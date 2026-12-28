// Loaded only inside a subsession's OMP process. Native AgentMesh (IRC) is the
// primary channel: the model writes agent://<pid>, send_message is a thin alias
// resolving logical names to pids, and completed turns report back to the
// parent deterministically. Only when task.crossInstance is explicitly off does
// the private outbox/ack exchange take over, so messaging never goes silent.
import {
  closeSync,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  renameSync,
  statSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { dirname, join } from "node:path";
import {
  consumePendingReport,
  readRoutes,
  resolveRouteTarget,
  routeName,
} from "./omp-tabs-mesh.ts";

const MARKER = "<!-- omp-tabs-mesh-routes -->";

export function contentText(content) {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .map((part) => (typeof part === "string" ? part : part?.type === "text" && typeof part.text === "string" ? part.text : ""))
    .filter(Boolean)
    .join("\n");
}

function firstLine(text) {
  return String(text ?? "")
    .split(/\r?\n/)
    .map((line) => line.trim())
    .find(Boolean) || "";
}

/** Append the current parent/sibling roster once, keeping the base prompt. */
export function meshSystemPrompt(existing, routes, en = true) {
  const main = en ? "main" : "主会话";
  const parent = routes?.parent;
  const siblings = Array.isArray(routes?.siblings) ? routes.siblings.filter((s) => s && s.pid) : [];
  const self = routes?.self ?? {};
  const lines = [
    MARKER,
    "## Agent mesh (OMP native IRC)",
    "Other sessions on this machine are reachable through the native `write` tool with an `agent://<pid>` path. Delivery is direct and confirmed; use `?progress` on the path for progress notes that do not wake a reply.",
  ];
  if (routes?.crossInstance === false) {
    lines.push(
      "Cross-instance AgentMesh messaging is disabled in OMP settings (task.crossInstance: false). Use the `send_message` tool for the parent session; it falls back to the private inbox.",
    );
  } else {
    if (parent?.pid) {
      lines.push(
        `- Parent (${en ? "main session" : "主会话"}, ${parent.name || main}): \`write\` path \`agent://${parent.pid}\``,
      );
    }
    for (const sibling of siblings) {
      lines.push(
        `- Sibling ${sibling.name || sibling.subId || sibling.sessionId}${sibling.subId ? ` (${sibling.subId})` : ""}: \`write\` path \`agent://${sibling.pid}\``,
      );
    }
    if (self.name) {
      lines.push(
        `- You are subsession "${self.name}"${self.subId ? ` (${self.subId})` : ""}; others can reply to your process pid ${process.pid}.`,
      );
    }
    lines.push(
      "Use `write` (`path: \"agent://<pid>\"`, `content: \"...\"`) to message the parent or a sibling. `send_message` is a convenience alias for the same IRC channel and accepts a logical name, subId, sessionId or pid as `to` (default: parent).",
      "For sessions in other projects on this machine, read `agent://peers?all` (or `agent://peers?json`) to discover their pid/title, then write `agent://<pid>` as usual.",
    );
  }
  const base = Array.isArray(existing) ? existing : typeof existing === "string" ? [existing] : [];
  if (base.some((part) => String(part).includes(MARKER))) return undefined;
  return [...base, lines.join("\n")];
}

/** Invoke OMP's native write tool inside this process for agent:// delivery. */
export async function sendNativeIrc(pi, ctx, targetPid, body, signal) {
  const pid = Number(targetPid) || 0;
  if (!pid) throw new Error("IRC target pid is missing");
  const registry = pi?.pi?.AgentRegistry?.global?.();
  const entries = registry?.list?.() ?? [];
  const me = entries.find((entry) => entry?.id === "Main" && entry?.session) ?? entries.find((entry) => entry?.session);
  const session = me?.session;
  const tool = session?.getToolByName?.("write");
  if (!tool?.execute) throw new Error("OMP native write tool is unavailable in this process");
  const callId = `omp-tabs-irc-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
  const result = await tool.execute(
    callId,
    { path: `agent://${pid}`, content: String(body ?? "") },
    signal,
    undefined,
    ctx,
  );
  const text = contentText(result?.content).trim();
  if (result?.isError || text.startsWith("Failed")) throw new Error(text || "IRC delivery failed");
  return text || "Delivered.";
}

export function defaultReportBody({ name, stopReason, error, text }, en = true) {
  const label = name || "subsession";
  if (stopReason === "error") {
    const reason = firstLine(error || text) || (en ? "Subsession failed." : "子会话执行失败。");
    return en ? `Subsession "${label}" failed: ${reason}` : `子会话「${label}」失败：${reason}`;
  }
  if (stopReason === "aborted") {
    return en
      ? `Subsession "${label}" was stopped. Its context is kept; send another message to continue.`
      : `子会话「${label}」已停止。上下文已保留，可以继续发消息恢复。`;
  }
  return String(text || "").trim() || (en ? "Completed this turn." : "本轮已完成。");
}

export function installChildBridge(pi, options = {}) {
  const dir = options.dir || process.env.OMP_TABS_CHILD_DIR;
  if (!dir) return { active: false };
  const en = options.en ?? process.env.OMP_TABS_LANG !== "zh";
  const outbox = join(dir, "outbox");
  const acks = join(dir, "ack");
  try {
    mkdirSync(outbox, { recursive: true });
    mkdirSync(acks, { recursive: true });
  } catch {
    return { active: false };
  }
  const routesOf = () => options.routes ?? readRoutes(dir);
  const sendIrc = options.sendNativeIrc ?? ((pid, body, ctx, signal) => sendNativeIrc(pi, ctx, pid, body, signal));
  const subName = options.name || process.env.OMP_TABS_SUB_NAME || routesOf()?.self?.name || "subsession";
  let retrying = false;
  let started = false;
  let currentReport;
  let lastIrcSend = 0;
  const ircGapMs = options.ircGapMs ?? 1200;

  // OMP batches IRC wakes that arrive inside a short debounce window. Space
  // automatic reports (and parent-bound aliases) so each completion wakes the
  // parent as its own turn, matching the separate-report behavior of the
  // launcher without duplicating delivery.
  function syncFile() {
    const routes = routesOf();
    return routes?.reportSync || join(dir, "irc-send-sync");
  }
  async function withSyncLock(fn) {
    const file = syncFile();
    const lock = file + ".lock";
    try {
      mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
    } catch {}
    for (let i = 0; i < 800; i++) {
      try {
        const fd = openSync(lock, "wx", 0o600);
        closeSync(fd);
        try {
          return await fn(file);
        } finally {
          try {
            unlinkSync(lock);
          } catch {}
        }
      } catch {
        try {
          const st = statSync(lock);
          if (Date.now() - st.mtimeMs > 5000) {
            try {
              unlinkSync(lock);
            } catch {}
          }
        } catch {}
        await Bun.sleep(10);
      }
    }
    return await fn(file);
  }
  function noteIrcSend(at = Date.now()) {
    lastIrcSend = Math.max(lastIrcSend, at);
    try {
      const file = syncFile();
      mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
      let last = 0;
      try {
        last = Number(readFileSync(file, "utf8")) || 0;
      } catch {}
      if (at > last) writeFileSync(file, String(at));
    } catch {}
  }
  async function parentIdle() {
    const file = routesOf()?.parentStatus;
    if (!file) return true;
    try {
      return readFileSync(file, "utf8").trim() === "1";
    } catch {
      return false;
    }
  }
  async function waitParentIdle() {
    const file = routesOf()?.parentStatus;
    if (!file) return;
    const started = Date.now();
    let since = 0;
    let missing = 0;
    while (Date.now() - started < 120000) {
      let idle = false;
      try {
        idle = readFileSync(file, "utf8").trim() === "1";
        missing = 0;
      } catch {
        missing++;
        if (missing > 50) return; // status file unavailable: do not deadlock
      }
      if (idle) {
        if (!since) since = Date.now();
        if (Date.now() - since >= 160) return;
      } else {
        since = 0;
      }
      await Bun.sleep(40);
    }
  }
  async function waitReportSlot() {
    const started = Date.now();
    for (;;) {
      const acquired = await withSyncLock((file) => {
        let last = 0;
        try {
          last = Number(readFileSync(file, "utf8")) || 0;
        } catch {}
        const wait = last + ircGapMs - Date.now();
        if (wait > 0) return { wait, file };
        const at = Date.now();
        try {
          writeFileSync(file, String(at));
        } catch {}
        lastIrcSend = Math.max(lastIrcSend, at);
        return { wait: 0, file };
      });
      if (acquired.wait <= 0) return;
      if (Date.now() - started > 12000) {
        noteIrcSend();
        return;
      }
      await Bun.sleep(acquired.wait);
    }
  }

  function setSessionTitle() {
    try {
      if (pi.getSessionName?.() === subName) return;
      pi.setSessionName?.(subName);
    } catch {
      /* title support is optional */
    }
  }

  pi.on?.("session_start", (_ev, ctx) => {
    started = true;
    retrying = false;
    setSessionTitle();
    if (ctx?.ui && pi.ui?.setWidget) {
      /* no extra widget in RPC mode */
    }
  });

  pi.on?.("before_agent_start", (ev) => {
    const routes = routesOf();
    if (!routes) return undefined;
    const systemPrompt = meshSystemPrompt(ev?.systemPrompt, routes, en);
    if (!systemPrompt) return undefined;
    return { systemPrompt };
  });

  pi.on?.("auto_retry_start", () => {
    retrying = true;
  });
  pi.on?.("auto_retry_end", () => {
    retrying = false;
  });
  pi.on?.("agent_start", () => {
    started = true;
  });

  pi.on?.("agent_end", async (ev, ctx) => {
    if (ev?.willContinue || retrying || !started) return;
    const routes = routesOf();
    if (!routes || routes.crossInstance === false || routes.autoReport === false) return;
    const marker = consumePendingReport(dir);
    if (!marker) return;
    const messages = Array.isArray(ev?.messages) ? ev.messages : [];
    const last = [...messages].reverse().find((m) => m?.role === "assistant");
    const text = contentText(last?.content).trim();
    const stopReason = last?.stopReason === "error" ? "error" : last?.stopReason === "aborted" ? "aborted" : "completed";
    const body = defaultReportBody(
      {
        name: routes.self?.name || subName,
        stopReason,
        error: last?.errorMessage ?? last?.error,
        text,
      },
      en,
    );
    currentReport = { body, stopReason, turn: marker?.turnId };
    const parentPid = Number(routes.parent?.pid) || 0;
    if (!parentPid) return;
    try {
      await waitParentIdle();
      await waitReportSlot();
      if (!(await parentIdle())) {
        await waitParentIdle();
      }
      // A clear, switch or promotion may have retired this bridge during
      // the wait. The same parent pid can already own a different chat.
      const live = routesOf();
      if (!live || live.autoReport === false || live.parent?.sessionId !== routes.parent?.sessionId ||
          live.parent?.pid !== routes.parent?.pid) return;
      await sendIrc(parentPid, body, ctx);
    } catch {
      // Native IRC failed although it was enabled: fall back to the private
      // outbox only for parent delivery so the report is never lost.
      try {
        const id = crypto.randomUUID();
        const target = join(outbox, id + ".json");
        const tmp = target + ".tmp";
        writeFileSync(tmp, JSON.stringify({ id, text: body, at: Date.now(), report: true }));
        renameSync(tmp, target);
      } catch {}
    }
  });

  async function sendFallback(text, signal) {
    const id = crypto.randomUUID();
    const target = join(outbox, id + ".json");
    const tmp = target + ".tmp";
    writeFileSync(tmp, JSON.stringify({ id, text, at: Date.now() }));
    renameSync(tmp, target);
    const deadline = Date.now() + 15000;
    while (Date.now() < deadline) {
      if (signal?.aborted) throw signal.reason ?? new Error("aborted");
      const ack = join(acks, id + ".json");
      if (existsSync(ack)) {
        let reply;
        try {
          reply = JSON.parse(readFileSync(ack, "utf8"));
        } catch {
          reply = { ok: false, error: "invalid delivery receipt" };
        }
        try {
          unlinkSync(ack);
        } catch {}
        if (reply.ok) return { content: [{ type: "text", text: "Delivered to the parent session." }] };
        throw new Error(reply.error || "The parent session did not accept the message.");
      }
      await Bun.sleep(35);
    }
    throw new Error("The parent session did not respond.");
  }

  const T = pi.typebox?.Type;
  if (pi.registerTool && T) {
    const fields = {
      message: T.String({ description: "The message for the target session. Keep it short and self-contained." }),
    };
    if (typeof T.Optional === "function") {
      fields.to = T.Optional(
        T.String({
          description:
            "Optional recipient: parent/main (default), a sibling name or subId (s1, s2), sessionId, or a process pid. Native AgentMesh delivers it.",
        }),
      );
    }
    pi.registerTool({
      name: "send_message",
      label: "Message session",
      loadMode: "essential",
      description:
        "Send a concise IRC message to the parent session that started this subsession (default) or to a sibling subsession by name/subId/pid. When native AgentMesh (task.crossInstance) is enabled this is a thin alias for write({path:\"agent://<pid>\", content}) on the same IRC channel; when it is disabled it falls back to the private parent inbox. Your final answer at the end of the turn is delivered automatically as the report: do not send it here, and do not send acknowledgements.",
      parameters: T.Object(fields),
      async execute(_id, params, signal, _onUpdate, ctx) {
        const text = String(params?.message ?? "").trim();
        if (!text) throw new Error("message is required");
        const routes = routesOf();
        const native = routes && routes.crossInstance !== false;
        if (native) {
          const requested = params?.to ?? "parent";
          const target = resolveRouteTarget(routes, requested, en ? "main" : "主会话");
          if (target?.pid) {
            try {
              await sendIrc(target.pid, text, ctx, signal);
              if (target.pid === Number(routes?.parent?.pid)) noteIrcSend();
              return { content: [{ type: "text", text: `Delivered to ${target.name} via IRC.` }] };
            } catch (error) {
              const isParent = target.pid === Number(routes?.parent?.pid);
              const message = error instanceof Error ? error.message : String(error);
              if (!isParent) throw new Error(`IRC delivery to ${target.name} failed: ${message}`);
              return await sendFallback(text, signal);
            }
          }
          if (params?.to && String(params.to).trim().toLowerCase() !== "parent" && String(params.to).trim() !== "主会话") {
            const known = [];
            if (routes?.parent?.name) known.push(routes.parent.name);
            for (const sibling of routes?.siblings ?? []) if (sibling?.name) known.push(sibling.name);
            throw new Error(
              `Unknown IRC peer "${params.to}". Known targets: ${known.join(", ") || "(none)"}. Use agent://<pid> for other sessions.`,
            );
          }
        } else if (params?.to && !["parent", "main", "主会话"].includes(String(params.to).trim().toLowerCase())) {
          throw new Error("Native IRC is disabled (task.crossInstance: false); send_message can only reach the parent session.");
        }
        return await sendFallback(text, signal);
      },
    });
  }

  return {
    active: true,
    getLastReport: () => currentReport,
    routes: routesOf,
    resolveName: (id) => routeName(routesOf(), id, en ? "main" : "主会话"),
  };
}

export default function childBridge(pi) {
  return installChildBridge(pi);
}
