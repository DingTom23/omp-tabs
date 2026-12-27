import { expect, test } from "bun:test";
import { appearance } from "../src/omp-tabs-look.ts";
import { installChimes } from "../src/omp-tabs-host.ts";

function run() {
  const events = new Map(),
    cues = [],
    keys = new Set();
  let ms = 0;
  installChimes(
    { on: (event, fn) => events.set(event, fn) },
    (cue) => cues.push(cue),
    () => ms
  );
  const ui = {
    onTerminalInput: (fn) => {
      keys.add(fn);
      return () => keys.delete(fn);
    },
  };
  const fire = (event, data = {}, kind = "main") => events.get(event)(data, { mode: "tui", agent: { kind }, ui });
  const end = (stopReason = "stop") => fire("agent_end", { messages: [{ role: "assistant", stopReason }] });
  fire("session_start");
  return {
    fire,
    end,
    cues,
    keys,
    press: (data) => {
      for (const fn of keys) expect(fn(data)).toBeUndefined();
    },
    wait: (delta) => {
      ms += delta;
    },
  };
}

test("Only one chime per settled 5+ second turn, cancellations stay quiet", () => {
  const { fire, end, cues, wait } = run();
  fire("agent_start");
  wait(4999);
  end();
  fire("agent_start");
  wait(9000);
  end("aborted");
  fire("agent_start");
  wait(7800);
  fire("session_switch");
  end();
  fire("agent_start", {}, "subagent");
  wait(6000);
  end();
  expect(cues).toEqual([]);
  fire("agent_start");
  wait(5000);
  end();
  end();
  fire("agent_start");
  wait(6400);
  end("error");
  expect(cues).toEqual(["complete", "error"]);
});
test("Retry only announces the settled result", () => {
  const { fire, end, cues, wait } = run();
  fire("agent_start");
  wait(6500);
  fire("auto_retry_start");
  end("error");
  fire("agent_start");
  fire("auto_retry_end");
  wait(1000);
  end();
  expect(cues).toEqual(["complete"]);
});
test("A run that pauses and goes on rings once, when it settles", () => {
  const { fire, end, cues, wait } = run();
  // Waiting on background work, then a reminder or a compaction continuation.
  fire("agent_start");
  wait(6000);
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }], willContinue: true, awaitingAsyncWork: true });
  wait(60000);
  fire("agent_start");
  wait(1000);
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "error" }], willContinue: true });
  fire("agent_start");
  wait(500);
  expect(cues).toEqual([]);
  end();
  expect(cues).toEqual(["complete"]);
  // The five-second rule covers the whole run, not its last loop.
  fire("agent_start");
  wait(3000);
  fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }], willContinue: true });
  fire("agent_start");
  wait(2500);
  end();
  expect(cues).toEqual(["complete", "complete"]);
});
test("Prompts, approvals and review that were already answered stay quiet", async () => {
  const { fire, cues, wait } = run();
  fire("agent_start");
  wait(5500);
  const ask = { toolName: "ask", toolCallId: "a" };
  fire("tool_execution_start", ask);
  fire("tool_execution_end", ask);
  fire("tool_approval_requested", { approvalId: 1 });
  fire("tool_approval_resolved", { approvalId: 1 });
  fire("plan_review_requested", { reviewId: 2 });
  fire("plan_review_resolved", { reviewId: 2 });
  await Bun.sleep(320);
  expect(cues).toEqual([]);
  fire("tool_execution_start", ask);
  fire("tool_execution_start", ask);
  await Bun.sleep(320);
  expect(cues).toEqual(["ask"]);
  fire("tool_execution_end", ask);
  fire("session_shutdown");
});
test("Esc during a pause cancels it quietly, other keys and a resumed run do not", () => {
  const { fire, end, cues, keys, press, wait } = run();
  const pause = () =>
    fire("agent_end", { messages: [{ role: "assistant", stopReason: "stop" }], willContinue: true, awaitingAsyncWork: true });
  // Esc while streaming is the aborted reply's job; only a pause listens.
  fire("agent_start");
  press("\x1b");
  wait(6000);
  pause();
  press("a");
  press("\x1b[27;1:3u");
  end();
  expect(cues).toEqual(["complete"]);
  for (const key of ["\x1b", "\x1b[27u", "\x1b[27;1:1u", "\x1b\x1b"]) {
    fire("agent_start");
    wait(6000);
    pause();
    press(key);
    end();
  }
  expect(cues).toEqual(["complete"]);
  // Esc closed something else, and the background work later went on.
  fire("agent_start");
  wait(6000);
  pause();
  press("\x1b");
  fire("agent_start");
  end();
  expect(cues).toEqual(["complete", "complete"]);
  // A switch forgets a pending Esc.
  fire("agent_start");
  wait(6000);
  pause();
  press("\x1b");
  fire("session_switch");
  fire("agent_start");
  wait(6000);
  pause();
  end();
  expect(cues).toEqual(["complete", "complete", "complete"]);
  fire("session_shutdown");
  expect(keys.size).toBe(0);
});

test("chime delay follows settings in an existing session", () => {
  const saved = appearance.chimeAfter;
  const { fire, end, cues, wait } = run();
  try {
    appearance.chimeAfter = 10;
    fire("agent_start");
    wait(6000);
    end();
    expect(cues).toEqual([]);
    appearance.chimeAfter = 0;
    fire("agent_start");
    end();
    expect(cues).toEqual(["complete"]);
  } finally {
    appearance.chimeAfter = saved;
  }
});
