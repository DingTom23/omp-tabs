// Loaded only inside a subsession's OMP process. The private exchange folder
// belongs to one parent tab; no terminal input or OMP internals are touched.
import { existsSync, mkdirSync, readFileSync, renameSync, unlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";

export default function childBridge(pi) {
  const dir = process.env.OMP_TABS_CHILD_DIR;
  if (!dir) return;
  const outbox = join(dir, "outbox");
  const acks = join(dir, "ack");
  try {
    mkdirSync(outbox, { recursive: true });
    mkdirSync(acks, { recursive: true });
  } catch {
    return;
  }
  pi.registerTool({
    name: "send_message",
    label: "Message parent",
    loadMode: "essential",
    description:
      "Send a concise message to the parent session that started this subsession. Use it to flag findings that affect the parent's plan, ask a blocking question, or report a risk. Your final answer at the end of the turn is delivered automatically as the report: do not send it here, and do not send acknowledgements.",
    parameters: pi.typebox.Type.Object({
      message: pi.typebox.Type.String({ description: "The message for the parent session. Keep it short and self-contained." }),
    }),
    async execute(_id, params, signal) {
      const text = String(params?.message ?? "").trim();
      if (!text) throw new Error("message is required");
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
    },
  });
}
