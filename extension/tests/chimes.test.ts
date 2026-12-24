import { expect, test } from "bun:test";
import { installChimes } from "../omp-tabs-host.ts";

function run() {
  const events = new Map(),
    cues = [];
  let ms = 0;
  installChimes(
    { on: (event, fn) => events.set(event, fn) },
    (cue) => cues.push(cue),
    () => ms
  );
  const fire = (event, data = {}, kind = "main") => events.get(event)(data, { mode: "tui", agent: { kind } });
  const end = (stopReason = "stop") => fire("agent_end", { messages: [{ role: "assistant", stopReason }] });
  return {
    fire,
    end,
    cues,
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
