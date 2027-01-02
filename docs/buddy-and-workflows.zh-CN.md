# Project Buddy、动态工作流、子会话与会话树

[English](buddy-and-workflows.md) · [返回首页](../README.zh-CN.md) · [配置文档](configuration.zh-CN.md)

---

## Project Buddy 与项目记忆

在任意标签输入 **`/buddy`** 即可打开项目级常驻搭档标签（固定在顶栏最左侧 `◇ Buddy`）。

### 核心能力与护栏

- **五本 Markdown 账本**：在 `<sessionDir>/.omp-tabs-buddy/memory/` 下维护 `identity.md`、`project.md`、`decisions.md`、`open.md`、`later.md` 五本可读账本，保证跨会话思考连续性；稳定的记忆块与易变的实时快照分离以保护 Prompt Cache。
- **默认只读安全集**：禁用 `bash`、`eval`、`edit`、`write`、`task`，默认不加载任何 MCP；如需让 Buddy 直接调用指定直出 MCP（例如 `cairn`），可用 `/buddy mcp on <名称...>`（或在 `/buddy settings` → **Buddy MCP** 中勾选）按项目白名单放行，同时仍受项目 `/pmcp` 黑名单约束。
- **跨会话观测、传话与派活**：
  - `search_sessions` / `read_session`：跨历史检索与查阅过往会话。
  - `project_overview`：汇总当前标签、子会话树、对端与 git 状态的紧凑快照。
  - `message_session`：跨标签传话，自动后台唤醒休眠或已关闭的历史会话（传 `scope: "all"` 可达跨项目活跃会话）。
  - `create_session`：在后台新建一个全新上下文的普通编码标签（完整工具集且不抢焦点）；必须传入精确 `provider/model-id`（不继承 Buddy 模型，普通任务优先低成本模型），在投递可选的自包含 `prompt` 前严格核验实际模型、是否回退以及可选 `reasoning_effort`，不匹配或无法确认时拒绝投递并明确反馈是否已建标签。
  - 专属 `session.compacting` 压缩提示词保留已确认决定、已否决方向、未决问题与续接钩子；主动检查无事可报时完全静默。

### 标签引用（`#1`）

在输入框键入 `#1`（句中使用时前面留空格），当前窗口的 `Tab #1` 会排在 PR 和 Issue 前面（输入 `pr #1` 或 `issue #1` 可限定 GitHub 类型）。按 Enter 确认会写入持久引用 `session://<完整会话 ID>`，即使标签重新编号或关闭后重启，引用仍准确指向原会话，`message_session` 可据此唤醒历史会话；未通过补全选中的普通 `#N` 仍表示当前窗口位置。

### 命令与触发器

- `/buddy [open|memory|settings|mcp [list|on <name...>|off <name...>|only <name...>|all|none]|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]`
- **Buddy 触发器**（**设置 → Buddy 触发** / `omp-tabs.yml` 的 `triggers:`）：默认只开启 **派活完成回调**（其他会话完成 Buddy 派发的任务后通过入站卡片自动送回紧凑回执并唤醒 Buddy）；**新 commit**、**定时扫描**（5–1440 分钟，默认 60）与 **后台标签完成** 默认关闭，可按需独立开启。详见[Buddy 触发器](configuration.zh-CN.md#buddy-触发器与派活完成回调)。

### 项目记忆（普通标签）

普通编程标签可将长期偏好、纠正和项目决定保存到 `<sessionDir>/memory/MEMORY.md`（首次保存时创建）。直接用自然语言告诉模型记住、更正或忘记即可；每次会话加载前 200 行或 25 KB 的固定快照，按需读取主题文件。Buddy 可只读查阅该索引，五本账本仍独立保存。

---

## 动态工作流（Workflows）与 Ultra 模式

`/workflow` 在 OMP 的 `eval` 内核上运行 Claude Code 风格的动态 JavaScript 工作流脚本。脚本可放在项目的 `.omp/workflows/<名称>.js`、`.claude/workflows/<名称>.js`，或用户级 `~/.omp/workflows/`、`~/.claude/workflows/`；模型也可通过 `workflow` 工具按 `name`、`path` 或内联 `script` 加 JSON `args` 调用。

```js
export const meta = {
  name: "triage",
  description: "扫描文件并核实发现",
  phases: [{ title: "Scan" }, { title: "Verify" }],
};

const files = args?.files ?? ["src/app.ts"];
const findings = await parallel(files.map((file) => () =>
  agent(`Review ${file}. Report concrete risks.`, {
    label: `scan ${file}`,
    phase: "Scan",
    schema: { type: "object", properties: { summary: { type: "string" } } },
  })
));
return await pipeline(
  findings,
  (finding) => agent(`Verify against the repo: ${JSON.stringify(finding)}`, { phase: "Verify" }),
  (result, i) => ({ file: files[i], result })
);
```

- **命令**：`/workflow` 或 `/workflow list`、`/workflow <名称> [参数]`、`/workflow help`。
- **预置 API**：`agent(prompt, { label, phase, schema, model, agent, agentType, reasoning_effort, timeout, isolated, apply, merge })`、`parallel(thunks)`（失败项变为 `null`）、`parallelSettled(thunks)`（逐项返回 `{ ok, value }` 或 `{ ok, error }`）、`pipeline(items, ...stages)`（流式执行，失败返回 `null` 并跳过该项后续阶段）、`workflowStats()`（`{ total, running, completed, failed, phases, errors }`）、`phase`、`log`、`budget`、`args`、`meta`；`export default` 函数会自动传入 `args` 调用。
- **可观测性与后台保护**：运行进度通过 `onUpdate`、自定义 `renderCall`/`renderResult` 与 `/workflow` 状态栏实时更新。OMP 自动将长 `eval` 转后台时保留结果文件并返回后台任务状态而不误判失败；存在失败项时会在报告末尾附加 `[workflow stats: ...]` 摘要。
- **默认编排提示**：普通编程标签附加简短的多代理编排提示（`<!-- omp-tabs-workflow -->`），区分 `task`、`subsession` 与 `workflow`；开启 Ultra 或 FMTBM 时自动替换而不重复。
- **上限**：16 个并发 agent、1,000 次 agent 调用、4,096 个 pipeline 项。
- **模型选择**：支持精确 OMP `provider/model` 或 Claude `haiku` 档（映射至 `sonic`）；`sonnet`/`opus` 沿用 OMP 默认子代理配置（不接受 `@smol` 等角色别名）。
- **权限说明**：脚本拥有 Bun 与本地文件系统权限（`workflow` 工具属 `exec` 审批等级；`/workflow` 为用户显式触发）；静态 import 会被提升，暂不支持断点续跑缓存。

### Ultra 模式

仿照 Claude Code `ultracode` 的会话级编排策略（不改变思考强度）：开启后扩展在系统提示词末尾附加编排块，引导模型对实质任务拆解为动态工作流与并行子代理，并交叉核验结果。

- 使用 `/ultra on`、`/ultra off`、`/ultra`（切换）、`/ultra status` 控制；记录在会话分支上，`/clear`、恢复与分叉均保留，`/new` 从关闭开始。
- 单条提示前写 `ultracode` 关键词可仅对本轮生效（反引号与代码块内不触发）。
- 状态栏显示 `⚡ Ultra mode`；日常小改动建议关闭以节省 token。

### Fuck My Token Budget Mode（beta）

故意把编排规模拉满的会话级模式（不改变思考强度）：在单次 `workflow` 调用里用 `parallelSettled` 走完正交**扇出**（Fan-out）、按 `chunkSize = 8` 分层**归约**（Reduce）与对抗**验证**（Verify），填满 16 个并发 `agent()` 槽位（简单请求至少 8 席，实质任务默认 64 席，或用户指定人数；超过 1,000 人拆成串行波次）。

- 使用 `/waste on`、`/waste off`、`/waste`（切换）、`/waste status` 控制（`/waste fmtbm` 直接开启）；记录在会话分支 `omp-tabs-waste` 上，`/clear`、恢复与分叉均保留，`/new` 从关闭开始；子代理不继承。
- 单条提示含独立词 `fmtbm`、`fwtm` 或 `wastemode`（不区分大小写，忽略反引号与代码块）可仅对本轮生效。
- 最终回复末尾附简洁的**运行回执**（真实 `workflowStats()` 统计、核验后的答案、显著异议或未决项）；状态栏显示 `💸 Fuck My Token Budget Mode`。日常工作请保持关闭。

---

## 子会话（Subsessions）

`subsession` 工具让主模型在当前标签内创建具名并行子会话，各自拥有独立 OMP 上下文且不增加顶栏标签。

- **模型与隔离**：默认继承主会话模型与推理强度（含 `auto`），也可指定精确 `provider/model-id[@upstream]` 或 `off`/`low`/…/`max`，不可用时明确报错不静默替换。子会话不加载其他扩展，不获得管理员或终端工具。
- **标签内视图**：存在子会话时，输入框上方安静列出 `▎ 子会话 N · Alt+J`；点击某行或按 **Alt+J** 原位进入子会话视图，**■ 停止** 仅取消该子会话当前回合并保留上下文，输入框可直接纠偏（运行中在下一步骤边界送达）或续接已完成子会话；**Esc** 返回主会话。
- **生命周期**：
  - 完成后通过 AgentMesh（IRC）自动向主会话汇报最终结果一次（主会话忙碌时自动等待空闲），不把子会话工具历史塞进主上下文。
  - 创建子会话后主会话原生 `task` 自动隐藏，统一走 `subsession`；无剩余子会话时恢复。
  - 子会话工具审批直接在其视图中处理（允许 / 本次对话允许 / 拒绝）；表单请求明确拒绝。
  - `/new`、`/clear`、回退、关闭标签或 **Esc** 取消未开始的主回合时，会同步取消运行中子会话并保留已存历史；恢复后子会话默认休眠直到发消息。

---

## 原生 AgentMesh（IRC）与递进式会话树

普通主标签、Project Buddy 与子会话统一通过 OMP 原生 AgentMesh（IRC）与 **`message_session`** 通信：

- 支持按逻辑名（`parent`/`main`、自定义标签名、标题片段、`subId`、`sessionId` 或 pid）解析目标，歧义必拦，带防重复、限流与 WakeBudget 护栏。
- 默认 `mode: "aside"`（`?progress`，忙时不打断）且主标签/Buddy 自动后台唤醒休眠或历史会话；`mode: "steer"` 立即送达/唤醒（Buddy 保留 `<advisory>` 包装与显式意图护栏）；`scope: "all"` 覆盖跨项目活跃会话。
- 原生 `write`（`agent://<pid>`）走同一通道；关闭 `task.crossInstance` 时父投递回退私有收件箱；被提升的子会话不再向原父会话自动回报，仍可在 AgentMesh 中自由互通。
- 通信渲染为内联 IRC 卡片，后台标签亮起紫色 **✉** 信标（**Ctrl+Q** 直达），实时卡片过期后保留紧凑折叠入站卡片，并汇总于全屏 **`/irc`** 阅读器。

### 递进式会话树

侧边栏（`Alt+B`）将子会话（支持多级嵌套）与 `/fork` 分叉会话（读取 JSONL `parentSession`）按层级缩进挂在源会话下方，后台也实时显示状态点；折叠状态持久化于 `.omp-tabs-subsessions/tree.json`（自动断环、孤儿回根）。

- **`/session move [root|up|<ID 或标题>]`**（侧边栏 **M**）：仅更新 `tree.json` 覆盖关系，不改写 OMP JSONL，严格防环。
- **`/session promote [subId] [root|up|<目标>]`**（侧边栏 **P**）：将闲置/已完成的受管子会话提升为独立顶级标签（写入 `promoted: true`），解除原父 RPC 托管与关闭/回报联动并完整保留上下文与历史；正在运行中的回合拒绝强杀。
