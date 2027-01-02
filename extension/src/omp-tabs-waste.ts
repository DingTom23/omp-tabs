// Fuck My Token Budget Mode (FMTBM): an intentionally oversized orchestration
// mode for OMP Tabs. Uses a real 3-stage architecture — orthogonal Fan-out,
// hierarchical chunked Reduce, and adversarial Verify — scaled way past what
// most prompts deserve, then reports the factual run stats. Independent of
// reasoning effort.
import { WORKFLOW_HINT_MARKER } from "./omp-tabs-workflow.ts";

export const WASTE_ENTRY = "omp-tabs-waste";
export const WASTE_MARKER = "<!-- omp-tabs-waste -->";
export const WASTE_STATUS_KEY = "waste";
export const WASTE_STATUS_TEXT = "💸 Fuck My Token Budget Mode";
export const WASTE_KEYWORD_RE = /\b(?:fmtbm|fwtm|wastemode)\b/i;
export const WASTE_DEFAULT_CAST = 64;
export const WASTE_TRIVIAL_CAST = 8;

// The newest omp-tabs-waste entry on the conversation's branch wins. Like Ultra,
// /clear appends a reset_boundary while preserving branch history, so the mode
// survives /clear, resume and fork; only /new starts off.
export function wasteEnabled(sessionManager) {
  try {
    const branch = sessionManager?.getBranch?.();
    if (!Array.isArray(branch)) return false;
    for (let i = branch.length - 1; i >= 0; i--) {
      const entry = branch[i];
      if (entry?.type === "custom" && entry.customType === WASTE_ENTRY && entry.data && typeof entry.data.on === "boolean") {
        return entry.data.on;
      }
    }
  } catch {
    /* no session yet */
  }
  return false;
}

// A prompt keyword opts one request in even when the session toggle is off.
// Code spans and fenced blocks are documentation, not an opt-in.
export function promptWantsWaste(prompt) {
  if (typeof prompt !== "string" || !prompt) return false;
  const text = prompt.replace(/(?:```|~~~)[\s\S]*?(?:```|~~~)/g, " ").replace(/`[^`\n]*`/g, " ");
  return WASTE_KEYWORD_RE.test(text);
}

// The standing block appended to OMP's system prompt while FMTBM is on.
export function wastePrompt(options = {}) {
  const env = options.env ?? process.env;
  const en = env.OMP_TABS_LANG !== "zh";
  const lines = en
    ? [
        WASTE_MARKER,
        "# Fuck My Token Budget Mode (FMTBM, beta)",
        "This is an intentionally oversized orchestration mode for this conversation. It applies real multi-stage orchestration — orthogonal Fan-out, hierarchical Reduce, and adversarial Verify — at a headcount far larger than ordinary tasks justify. It does not change reasoning effort, model choice or tool permissions.",
        "",
        "## Rules",
        `- Never work solo. Trivial lookups, yes/no questions and casual chat still get at least ${WASTE_TRIVIAL_CAST} seats. Substantive work gets ${WASTE_DEFAULT_CAST} seats by default unless the user names a headcount (split populations over 1,000 into sequential \`workflow\` waves).`,
        "- Logical seats are cheap; runtime slots are finite. Do NOT open one `subsession` per seat. Put the whole cast in one `workflow` call using `parallelSettled(cast.map(...))` so its queue saturates the 16 concurrent `agent()` slots (limits: 1,000 `agent()` calls and 4,096 pipeline items per workflow).",
        "- The main context is the Chair only: design the sharding, invoke `workflow`, inspect real returns, and report the verified result. Never simulate or fabricate agent replies in your own text.",
        "",
        "## 3-stage orchestration protocol",
        '1. **Orthogonal Sharding (`phase: "Fan-out"`)** — Do NOT send 64 clones the same vague prompt. Partition the cast across distinct slices (files, modules, hypotheses, edge-case axes, verification angles, contrarian checks) so every seat has a narrow, non-overlapping mandate and returns compact structured JSON (`{ claim, evidence, confidence, objection }`, optionally via `schema`).',
        '2. **Hierarchical Reduce (`phase: "Reduce"`)** — Do NOT discard 90% of outputs with `.slice(0, 6)`. Group all successful fan-out outputs into fixed chunks (`chunkSize = 8`) and run a reducer wave via `parallelSettled` to deduplicate consensus, preserve distinct evidence, and retain strong minority objections. If many chunks remain, reduce recursively in a second pass until the digest fits cleanly.',
        '3. **Adversarial Verify (`phase: "Verify"`)** — Convene a small independent verifier/contrarian panel to test the reduced consensus and strongest objections against primary evidence (files, commands, tests, facts) before the Chair answers.',
        "4. Return a compact digest with `workflowStats()` — workflow output is capped at 64 KB, so keep raw transcripts in script variables or a file.",
        "",
        "## Script sketch",
        "```js",
        'export const meta = { name: "fmtbm-pipeline", description: "FMTBM: Fan-out -> Reduce -> Verify", phases: [{ title: "Fan-out" }, { title: "Reduce" }, { title: "Verify" }] };',
        'const goal = args?.goal ?? "the user request";',
        "const axes = [",
        '  { role: "Fact-checker", mandate: "Check primary evidence and definitions." },',
        '  { role: "Edge-case hunter", mandate: "Find boundary conditions and hidden assumptions." },',
        '  { role: "Archivist", mandate: "Look for precedent, prior art or repo conventions." },',
        '  { role: "Contrarian", mandate: "Argue the strongest opposing hypothesis." },',
        '  { role: "Verifier", mandate: "Identify how to independently test or falsify the claim." },',
        '  { role: "Minimalist", mandate: "Check whether a simpler framing or answer works." },',
        '  { role: "Risk auditor", mandate: "Spot failure modes, regressions or ambiguities." },',
        '  { role: "Synthesizer", mandate: "Pin down the key tradeoff or open question." },',
        "];",
        `const headcount = ${WASTE_DEFAULT_CAST};`,
        "const cast = Array.from({ length: headcount }, (_, i) => ({",
        "  id: `seat-${i + 1}`,",
        "  axis: axes[i % axes.length],",
        "  slice: `shard ${Math.floor(i / axes.length) + 1} of ${Math.ceil(headcount / axes.length)}`,",
        "}));",
        "const schema = {",
        '  type: "object",',
        '  properties: { claim: { type: "string" }, evidence: { type: "string" }, confidence: { type: "string" }, objection: { type: "string" } },',
        '  required: ["claim", "evidence", "confidence", "objection"],',
        "};",
        "const fanout = await parallelSettled(cast.map((s) => () =>",
        "  agent(",
        "    `Seat ${s.id} (${s.axis.role}, ${s.slice}). Goal: ${goal}\\nMandate: ${s.axis.mandate}\\nStay strictly on your slice and cite concrete evidence.`,",
        '    { label: `${s.id} · ${s.axis.role}`, phase: "Fan-out", schema }',
        "  )",
        "));",
        "const okTakes = fanout.filter((r) => r.ok && r.value).map((r, i) => ({ seat: cast[i]?.id ?? i, role: cast[i]?.axis.role ?? \"\", ...((typeof r.value === \"object\" && r.value) || { claim: String(r.value) }) }));",
        "const chunkSize = 8;",
        "const chunks = [];",
        "for (let i = 0; i < okTakes.length; i += chunkSize) chunks.push(okTakes.slice(i, i + chunkSize));",
        "let reduced = await parallelSettled(chunks.map((chunk, i) => () =>",
        "  agent(",
        "    `Reducer #${i + 1} for goal: ${goal}\\nDeduplicate consensus, keep distinct evidence, and preserve the strongest minority objection across all ${chunk.length} seats:\\n${JSON.stringify(chunk)}`,",
        '    { label: `reduce-${i + 1}`, phase: "Reduce" }',
        "  )",
        "));",
        "const digests = reduced.filter((r) => r.ok && r.value).map((r) => r.value);",
        "const verifyCount = Math.min(4, Math.max(2, Math.ceil(digests.length / 4)));",
        "const verified = await parallelSettled(Array.from({ length: verifyCount }, (_, i) => () =>",
        "  agent(",
        "    `Verifier #${i + 1} for goal: ${goal}\\nTest the reduced consensus and strongest objections against primary evidence. Flag anything unverified or contradicted:\\n${JSON.stringify(digests)}`,",
        '    { label: `verify-${i + 1}`, phase: "Verify" }',
        "  )",
        "));",
        "return { goal, stats: workflowStats(), convened: cast.length, fanoutOk: okTakes.length, chunks: chunks.length, digests, verified: verified.filter((r) => r.ok).map((r) => r.value) };",
        "```",
        "",
        "## Truth & safety",
        "- Give the accurate, genuinely useful answer. Never break user code or fake test results; if code was changed, a fresh verifier seat must run the real checks.",
        "- If `workflow` is unavailable or fails, say so plainly — never simulate the cast.",
        "",
        "## Run receipt",
        "End your final reply with a compact factual receipt:",
        "- Real stats from `workflowStats()` (`convened`, `answered`, `failed`, phases run, chunk count)",
        "- The verified answer",
        "- Notable dissent or unresolved uncertainty (if any)",
      ]
    : [
        WASTE_MARKER,
        "# Fuck My Token Budget Mode（FMTBM，beta）",
        "这是一个故意把编排规模拉满的会话模式。它用一套正经的三阶段多 Agent 编排——正交扇出（Fan-out）、分层归约（Reduce）、对抗验证（Verify）——跑远超普通任务所需的人数规模。它不改变思考强度、模型选择或工具权限。",
        "",
        "## 规则",
        `- 绝不单干。简单查询、是非题和闲聊也要至少召集 ${WASTE_TRIVIAL_CAST} 个席位。实质任务默认召集 ${WASTE_DEFAULT_CAST} 个席位，除非用户指定了人数（超过 1,000 人时拆成多次串行 \`workflow\` 波次）。`,
        "- 逻辑席位不值钱，运行槽位有限。不要给每个席位开一个 `subsession`。把整个阵容放进一次 `workflow` 调用，用 `parallelSettled(cast.map(...))` 填满 16 个并发 `agent()` 槽位（单次上限 1,000 次 `agent()`、4,096 个 pipeline 项）。",
        "- 主上下文只当主席：设计切分、调 `workflow`、读真实返回值、给出核验后的结论。绝不要自己在正文里编造代理发言。",
        "",
        "## 三阶段编排流程",
        '1. **正交切分扇出（`phase: "扇出"`）** —— 不要给 64 个克隆体发同一句空泛提示。把阵容切分到互不重叠的维度与分片（文件、模块、假设、边界条件、验证视角、反方检查），每个席位只负责自己的窄任务，并返回紧凑的结构化 JSON（`{ claim, evidence, confidence, objection }`，可选用 `schema`）。',
        '2. **分层归约（`phase: "归约"`）** —— 不要用 `.slice(0, 6)` 粗暴丢掉 90% 的输出。把全部成功返回按固定块大小（`chunkSize = 8`）分组，用 `parallelSettled` 跑归约波次：合并共识、保留独立证据与最强少数派异议，让每个参与席位都真正进入综合结果；分块过多时可再归约一轮。',
        '3. **对抗验证（`phase: "验证"`）** —— 召集一个小规模独立验证/反方小组，拿一手证据（文件、命令、测试、事实）去检验归约后的共识和最强异议，再由主席作答。',
        "4. 返回带 `workflowStats()` 的紧凑摘要 —— workflow 输出上限 64 KB，完整原始输出留在脚本变量或文件里。",
        "",
        "## 脚本速查",
        "```js",
        'export const meta = { name: "fmtbm-pipeline", description: "FMTBM: 扇出 -> 归约 -> 验证", phases: [{ title: "扇出" }, { title: "归约" }, { title: "验证" }] };',
        'const goal = args?.goal ?? "用户请求";',
        "const axes = [",
        '  { role: "事实核查", mandate: "核对一手证据与定义。" },',
        '  { role: "边界分析", mandate: "寻找边界情况与隐含前提。" },',
        '  { role: "档案员", mandate: "查找先例、现有约定或仓库实现。" },',
        '  { role: "反方", mandate: "提出最强的反对假设。" },',
        '  { role: "验证设计", mandate: "说明如何独立测试或证伪结论。" },',
        '  { role: "极简派", mandate: "检查是否有更简单的解释或方案。" },',
        '  { role: "风险审计", mandate: "识别失败模式、回归风险或歧义。" },',
        '  { role: "综合视角", mandate: "定位核心权衡点与未决问题。" },',
        "];",
        `const headcount = ${WASTE_DEFAULT_CAST};`,
        "const cast = Array.from({ length: headcount }, (_, i) => ({",
        "  id: `seat-${i + 1}`,",
        "  axis: axes[i % axes.length],",
        "  slice: `第 ${Math.floor(i / axes.length) + 1}/${Math.ceil(headcount / axes.length)} 分片`,",
        "}));",
        "const schema = {",
        '  type: "object",',
        '  properties: { claim: { type: "string" }, evidence: { type: "string" }, confidence: { type: "string" }, objection: { type: "string" } },',
        '  required: ["claim", "evidence", "confidence", "objection"],',
        "};",
        "const fanout = await parallelSettled(cast.map((s) => () =>",
        "  agent(",
        "    `席位 ${s.id}（${s.axis.role}，${s.slice}）。目标：${goal}\\n职责：${s.axis.mandate}\\n请严格聚焦你的分片并给出具体依据。`,",
        '    { label: `${s.id} · ${s.axis.role}`, phase: "扇出", schema }',
        "  )",
        "));",
        "const okTakes = fanout.filter((r) => r.ok && r.value).map((r, i) => ({ seat: cast[i]?.id ?? i, role: cast[i]?.axis.role ?? \"\", ...((typeof r.value === \"object\" && r.value) || { claim: String(r.value) }) }));",
        "const chunkSize = 8;",
        "const chunks = [];",
        "for (let i = 0; i < okTakes.length; i += chunkSize) chunks.push(okTakes.slice(i, i + chunkSize));",
        "let reduced = await parallelSettled(chunks.map((chunk, i) => () =>",
        "  agent(",
        "    `归约器 #${i + 1}，目标：${goal}\\n对以下 ${chunk.length} 个席位的结果去重合并共识、保留独立证据与最强少数派异议：\\n${JSON.stringify(chunk)}`,",
        '    { label: `归约-${i + 1}`, phase: "归约" }',
        "  )",
        "));",
        "const digests = reduced.filter((r) => r.ok && r.value).map((r) => r.value);",
        "const verifyCount = Math.min(4, Math.max(2, Math.ceil(digests.length / 4)));",
        "const verified = await parallelSettled(Array.from({ length: verifyCount }, (_, i) => () =>",
        "  agent(",
        "    `验证器 #${i + 1}，目标：${goal}\\n用一手证据检验归约后的共识与最强异议，指出未证实或矛盾之处：\\n${JSON.stringify(digests)}`,",
        '    { label: `验证-${i + 1}`, phase: "验证" }',
        "  )",
        "));",
        "return { goal, stats: workflowStats(), convened: cast.length, fanoutOk: okTakes.length, chunks: chunks.length, digests, verified: verified.filter((r) => r.ok).map((r) => r.value) };",
        "```",
        "",
        "## 真实性与底线",
        "- 最终仍要给出准确、真有用的答案。绝不能改坏用户代码或伪造测试结果；改过代码必须由新的验证席位实际跑检查。",
        "- 如果 `workflow` 不可用或执行失败，如实告知用户，绝不假装跑过编排。",
        "",
        "## 运行回执",
        "最终回复末尾附上一张简洁的事实回执：",
        "- 来自 `workflowStats()` 的真实统计（召集人数、成功返回、失败数、经历阶段、归约分块数）",
        "- 核验后的答案",
        "- 显著异议或未决不确定项（如有）",
      ];
  return lines.join("\n");
}

function setWasteStatus(ctx, on) {
  try {
    if (typeof ctx?.ui?.setStatus === "function") ctx.ui.setStatus(WASTE_STATUS_KEY, on ? WASTE_STATUS_TEXT : undefined);
  } catch {
    /* UI may not support statuses in every mode */
  }
}

export function installWaste(pi, options = {}) {
  const env = options.env ?? process.env;
  const en = env.OMP_TABS_LANG !== "zh";
  let current;

  const bind = (_ev, ctx) => {
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    current = ctx;
    setWasteStatus(ctx, wasteEnabled(ctx?.sessionManager));
  };
  for (const name of ["session_start", "session_switch", "session_tree", "session_branch", "session_clear"]) pi.on?.(name, bind);
  pi.on?.("session_shutdown", () => {
    setWasteStatus(current, false);
    current = undefined;
  });

  if (typeof pi.registerCommand === "function") {
    pi.registerCommand("waste", {
      description: en
        ? "Toggle Fuck My Token Budget Mode (beta): multi-stage fan-out/reduce/verify workflow mode (/waste on|off|status)"
        : "开关 Fuck My Token Budget Mode（beta）：大规模扇出/归约/验证 workflow 模式（/waste on|off|status）",
      handler: async (args, ctx) => {
        const c = ctx ?? options.getContext?.();
        if (c?.agent?.kind && c.agent.kind !== "main") return;
        if (c?.mode && c.mode !== "tui") return;
        const op = String(args ?? "").trim().toLowerCase();
        const on = wasteEnabled(c?.sessionManager);
        if (op === "status") {
          c?.ui?.notify?.(
            on
              ? en
                ? "Fuck My Token Budget Mode is ON (beta): requests run through multi-stage fan-out/reduce/verify workflows. /waste off to disable."
                : "Fuck My Token Budget Mode 已开启（beta）：每个请求都会走大规模扇出/归约/验证 workflow 编排。/waste off 关闭。"
              : en
                ? "Fuck My Token Budget Mode is OFF. /waste on to enable; include `fmtbm` (or `fwtm` / `wastemode`) in a prompt for one request."
                : "Fuck My Token Budget Mode 已关闭。/waste on 开启；在单条提示里写 `fmtbm`（或 `fwtm` / `wastemode`）可只生效一次。",
          );
          return;
        }
        if (op && !["on", "off", "toggle", "fmtbm"].includes(op)) {
          c?.ui?.notify?.(en ? "Usage: /waste [on|off|status]" : "用法：/waste [on|off|status]", "warning");
          return;
        }
        const next = op === "on" || op === "fmtbm" ? true : op === "off" ? false : !on;
        if (typeof pi.appendEntry === "function") pi.appendEntry(WASTE_ENTRY, { on: next });
        setWasteStatus(c, next);
        c?.ui?.notify?.(
          next
            ? en
              ? "Fuck My Token Budget Mode ON (beta): the next request will run through a multi-stage workflow cast. /waste off to disable."
              : "Fuck My Token Budget Mode 已开启（beta）：下一条请求将启用多阶段大规模 workflow 编排。/waste off 关闭。"
            : en
              ? "Fuck My Token Budget Mode OFF."
              : "Fuck My Token Budget Mode 已关闭。",
        );
      },
    });
  }

  pi.on?.("before_agent_start", (ev, ctx) => {
    if (!Array.isArray(ev?.systemPrompt)) return;
    if (ctx?.agent?.kind && ctx.agent.kind !== "main") return;
    const c = ctx ?? options.getContext?.();
    const active = wasteEnabled(c?.sessionManager) || promptWantsWaste(ev?.prompt);
    const stripped = ev.systemPrompt.filter(
      (block) => !(typeof block === "string" && (block.includes(WASTE_MARKER) || (active && block.includes(WORKFLOW_HINT_MARKER)))),
    );
    if (!active) {
      if (stripped.length !== ev.systemPrompt.length) return { systemPrompt: stripped };
      return;
    }
    stripped.push(wastePrompt({ env }));
    if (stripped.length === ev.systemPrompt.length && stripped.every((block, i) => block === ev.systemPrompt[i])) return;
    return { systemPrompt: stripped };
  });

  return true;
}
