// A two-row picker for the ConPTY fixture. Only loaded by the test instance.
import { jsx, signal } from "@oh-my-pi/pi-tui";
export default function historyFixture(pi) {
  pi.on("agent_start", (_, ctx) => {
    ctx.ui.setWorkingMessage("Reviewing fixture files");
  });
  pi.registerCommand("chats", {
    description: "Test history switching and overlay mouse routing",
    async handler(_, ctx) {
      const sm = ctx.sessionManager;
      const list = await pi.pi.SessionManager.listForPicker(
        sm.getCwd(),
        sm.getSessionDir(),
        undefined,
        "directory"
      );
      const sessions = (await list.complete).filter((s) => s.path && s.id);
      const labels = ["＋ 新对话", ...sessions.map((s) => s.firstMessage || s.title || "Previous")];
      const selected = await ctx.ui.custom(
        (ui, _theme, _keys, done) => {
          const index = signal(0);
          return jsx("canvas", {
            paint: () => [
              sessions.length + " 条对话",
              ...labels.map((s, i) => (i === index() ? " > " : "   ") + s),
            ],
            onKey(key) {
              if (key.kind === "release") return false;
              if (key.id === "n") done(0);
              else if (key.id === "down") index.set(Math.min(index() + 1, labels.length - 1));
              else if (key.id === "enter") done(index());
              else return false;
              return true;
            },
            onMouse(e) {
              if (e.button !== "left" || e.action !== "press" || e.row < 1 || e.row > labels.length)
                return false;
              done(e.row - 1);
              return true;
            },
          });
        },
        { overlay: true, fullscreen: true, mouse: "click" }
      );
      if (selected === 0) await ctx.newSession();
      else if (sessions[selected - 1]) await ctx.switchSession(sessions[selected - 1].path);
    },
  });
}
