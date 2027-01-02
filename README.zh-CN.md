# OMP Tabs

[English](README.md) · [下载 Windows · Linux · macOS](https://github.com/DingTom23/omp-tabs/releases/latest) · [MIT 协议](LICENSE)

在同一个终端里开多个 [Oh My Pi](https://github.com/can1357/oh-my-pi) 会话。每个标签都有独立的 OMP 进程和输入草稿。一个标签跑测试，另一个标签可以接着对话。后台有进展时，顶栏会亮起蓝点。

```text
  ● 构建检查      ×    2 New session       ×    +

  ● 工具链都在。编译一下，再启动看看。

    读取 2 个文件，运行 1 条命令  #1 ▸

  ● 正在运行 2 条命令  4.2s  #2 ▾
    ├ ● 编译内核  make -C /tmp/kbuild  #2.1 ▸
    └ ● 用 QEMU 启动  timeout 8 qemu-system-x86_64 …  1.7s  #2.2 ▸
        ⎿ Multiboot OK

  ✶ 1,693 tokens · 23s · 用 QEMU 启动   ⎋
```

每轮最终回复下方会显示本地完成时间，中途中断的回合显示中断时间。今天只显示 `13:48`，同年其他日期显示 `12月26日 13:48`，跨年显示 `2025年12月26日 13:48`。

最左边的一列圆点标出模型说的每段话，命令缩进在话下面。**最新的命令组** 自动展开（去掉了厚重的整行底色块），显示每一步和最后两行输出；鼠标悬停到任意可折叠命令组或卡片上时，左侧会亮起 `▎` 提示条并提亮文字与 `#ref ▸` 点击句柄，同样不铺底色块。运行时圆点会呼吸，并显示已用时间。将 [appearance.motion](docs/configuration.zh-CN.md#动效和命令组) 设为 `full` 可开启主题色流光。命令完成时圆点亮一下变绿，失败变红。模型接着说下一段话时，这组收成一行灰字，你自己点开的不会被收起。模型给出说明的命令先显示说明，原始命令以暗色跟在后面。失败的命令只把说明原因的几行标红，找不到这样的行就全部标红。

只有还在屏幕底部的命令组会动。窗口太矮、点开的详情太长，或者下面又有别的卡片时，它保持静止，完成后再更新。在 OMP 里调低 Motion 也会停掉这些动画。终端不支持真彩色时，没有流光和浅色底。

先点 **命令组** 看列表，再点 **某一行** 单独查看命令、输出、耗时和执行状态。再次点击该行即可收起。单条命令可直接点开。长命令按步骤显示，点 **展开命令** 查看全文。翻页时命令摘要留在输出上方。失败时红色竖线标出详情，打开后优先显示报错行。滚轮或底部带箭头的行数可以翻动输出，滚到头再滚就回到对话。**Ctrl+O** 切换选中卡片的详情，无选中时切换全局原生详情。**Ctrl+Shift+O** 可直接切换全局详情。**Alt+F7** / **Alt+F8** 选中上一张 / 下一张可折叠卡片并滚动到可见位置。

停在底部时，点开任何命令组或命令，它上面的对话都会像收到新输出一样整体上移，被点的那一行到达顶端就不再上移。在底部收起后，对话整体下移回去。上翻查看历史时，被点的那一行停在原位，内容向下展开。展开的内容超出屏幕底部时，视图只上移到刚好能看全为止。

停在底部时，输入框固定在最后一行，进度和后台任务紧挨在它上面。OMP 收起内容后留下的空行，会用更早的对话从上方补满。滚轮到最新内容就停住。命令详情和侧边栏仍可独立滚动。

**PgUp / PgDn** 会翻动最后点开的多页详情。也可以点击已展开的正文，选择要翻的那一张。收起详情或点击详情外的正文，按键就恢复为翻看对话。侧边栏获得键盘焦点时，这两个键会翻动会话列表。

**read** 先显示当时读到的文件片段，有行号时保留原始行号。**edit** 优先显示已记录的差异，删除行为红色，新增行为绿色。没有差异记录时尝试用修改前后的快照对照。参数排在后面。摘要、截断或非文本结果以当时保存的内容为准，不会重新打开文件。

**write** 在折叠时显示新建或覆盖的增删行数。展开后，红色的 **−** 标出原行号和删除内容，绿色的 **+** 标出新行号和新增内容。页脚按折行后的显示行分页。历史会话也能使用 OMP 保存的变更日志和快照。记录不全、校验失败或无法对应到本次写入时，卡片会注明没有差异记录，只显示写入内容。失败时会标明写入请求。

**MCP** 一行显示服务名、工具名和参数数量。点开后逐项列出 OMP 记录的参数，嵌套对象按层级缩进，数组带下标。返回结果或错误单独显示。如果原始名称不可用，卡片保留注册名。展开前请留意，参数里可能包含敏感值。

**管理员命令和交互终端** 与普通命令按顺序排在一起。`admin_run` 计入命令数，琥珀色的 **管理员** 标明请求身份。收起组后仍会提示含管理员请求。耗时和失败状态在标题行，展开后可切换 **原始回执**，查看退出码、执行身份和清理信息。超时、取消、拒绝、清理未确认会单独标注。审批流程不变。

`shell_open`、`shell_send`、`shell_read`、`shell_query`、`shell_watch` 和 `shell_close` 通过 **T1**、**T2** 等短编号关联。点开查看完整终端 ID。恢复历史时会按记录重建编号，不会重新连接终端。**显示输入** 会同时显示该次输入和返回的回显，**复制输入** 只复制输入文本。收起该行或命令组会再次隐藏。这个显示选项不修改 OMP 保存的记录，也不遮盖原生详情、独立的读取结果或其他工具输出。

**扩展** 工具按 OMP 注册的来源识别，显示工具名和参数数量，展开后沿用 MCP 的参数树和结果布局。没有来源信息的未知工具保留原生展示。

操作按发起顺序排列。**bash** 和 **eval** 返回的文件变更紧跟在产生它们的命令下面，点开对应的 **write** 或 **edit** 就能看详情。普通编辑、写入及已收进组内的文件变更会继续留在当前组，让“改代码 → 跑测试”的连续循环合为一行；仅当 OMP 省略文件变更卡片并在外部输出原生摘要时，后续命令才会另起一组。OMP 标出重试、首个 token 过慢或中途静默的那条回复也会另起一组，让 OMP 的提示横幅留在前后两组命令之间。同一条回复里的调用按发起顺序留在组内，先完成的命令不会排到前面，其中的文件操作先完成也不会把后面的调用分出去。**压缩**、分支摘要和交接卡也会结束当前组：压缩前的调用留在前一组，压缩后的调用另起新组；压缩完成时与摘要卡重复的状态提示收进卡片，不再单独悬挂。

正文、提问和审批仍然分开显示。展开不会重新执行工具。只展示 OMP 记录的文件变更，截断的写入会注明是预览。特别长的内容在约 100 万字符或 3 万行处截断，保留原生详情入口。

**通知和执行记录** 以 `#N1`、`#N2` 独立编号。规则命中、待办提醒、Todo 更新、后台结果、技能和延迟诊断默认只占一行。点击查看详情，长内容可以翻页和复制。普通扩展消息和 Hook 消息去掉外框，保留正文。等待回答、权限审批和运行中的子代理保留原生操作。这里只改变显示，规则仍会生效。

在 **Subagents** 列表中，点 **… N more — expand** 展开，点 **… show less** 收起。单击子代理所在行查看它的实时对话和工具调用，输入框为空时按 **Esc** 返回主会话。**Ctrl+O** 切换原生工具详情，在子代理里也能展开共享上下文。保持 OMP 默认的 `tui.mouse: false` 即可使用，拖选和滚轮仍由 OMP Tabs 处理。

## 安装

先安装并配置 [Oh My Pi 独立版](https://github.com/can1357/oh-my-pi/releases)，确认 `omp`（Windows 下为 `omp.exe`）可以单独启动。集成测试使用 OMP 19.8.14，其他版本的扩展接口可能不同。到 [Releases](https://github.com/DingTom23/omp-tabs/releases/latest) 选择对应压缩包，**完整解压**，保留启动器旁的 TypeScript、YAML 和音效目录。

| 系统 | x86-64 | ARM64 |
| --- | --- | --- |
| Windows | `windows-amd64.zip` | — |
| Linux | `linux-amd64.tar.gz` | `linux-arm64.tar.gz` |
| macOS | `darwin-amd64.tar.gz` | `darwin-arm64.tar.gz` |

**Linux 和 macOS** 在下载目录解压。以下以 Linux x86-64 为例，换平台时替换文件名。启动器所在的目录加入 PATH 后，进入项目目录执行 `omp-tabs`。

```sh
mkdir -p "$HOME/.local/opt"
tar -xzf omp-tabs-v1.16.0-linux-amd64.tar.gz -C "$HOME/.local/opt"
export PATH="$HOME/.local/opt/omp-tabs:$PATH"
omp-tabs --version
```

macOS 使用系统的 `pbcopy` 和 `afplay`。若终端把 Option 当作特殊字符输入，可将它设为 Meta。Linux 选区复制使用 Wayland 的 `wl-copy` 或 X11 的 `xclip`、`xsel`，音效使用 `pw-play`、`paplay` 或 `aplay`。缺少这些工具也能启动。通过 SSH 连接无桌面的主机时，可用本地终端的原生选区复制。断开连接后如需继续运行，请在 tmux 等持久会话中启动。

**Windows** 可将 ZIP 解压到 `$HOME\Tools\omp-tabs`，然后在项目目录运行。

```powershell
& "$HOME\Tools\omp-tabs\omp-tabs.exe"
```

启动器依次查找环境变量 `OMP_TABS_OMP` 指定的绝对路径、启动器旁的 OMP、PATH 里的 OMP。无需修改 shell 配置。卸载时退出所有标签，删除解压的启动器目录，保留 OMP 和自己的配置。

## 操作

| 操作 | 效果 |
| --- | --- |
| 点击 + 或 Alt+T | 在启动时的项目目录创建新标签。普通标签最多 15 个；已满时替换当前选中的标签，固定标签和 Buddy 不会被替换 |
| **Alt+Shift+S**、侧边栏底部的 **设置** 或 **/tabs settings** | 调整滚轮速度、详情行数、侧边栏宽度、动效、声音、快捷键和项目 MCP。自动保存 |
| **/pmcp** | 打开 **设置 → 项目 MCP**，勾选/取消勾选当前项目的 MCP 服务器（仅将禁用项写入 `.omp/config.yml` 的 `disabledExtensions: [mcp:<name>]`）。也支持 `list`、`off <name...>`、`on <name...>`、`only <name...>` 和 `reset`。普通标签与 Project Buddy 标签均可用；`/workflow`、`/session` 仅在普通标签可用 |
| **/workflow** | 列出或运行保存在 `.omp/workflows/`、`.claude/workflows/`、`~/.omp/workflows/` 或 `~/.claude/workflows/` 的 Claude 风格 workflow 脚本。支持 `list`、`<名称> [参数]` 和 `help` |
| **Ctrl+Q** | 优先跳到需要处理的后台标签——等待审批、执行失败、收到新消息、已完成，同级按最新事件优先——全部处理完后回到出发标签。没有待处理事件时按最近使用顺序轮换。只有一个标签时切换项目侧边栏 |
| **Alt+Shift+R** | 恢复当前窗口最近关闭的标签（最多记录 20 个），还原原位置、固定状态和自定义名称。会话若仍在本窗口打开则直接切过去；被其他窗口占用或启动失败时给出提示并保留记录 |
| **Alt+P** | 打开全局模糊快切面板。按待处理事件、已打开标签、活跃子会话、刚关闭标签、历史会话的顺序列出。输入即可按标题、自定义名、序号或状态关键词过滤；↑↓ / Home / End / PgUp / PgDn 移动，Enter 打开，Alt+Enter 只读预览，Esc 关闭。打开期间独占所有按键 |
| **Alt+Shift+P** | 固定或取消固定当前标签（也可用右键菜单）。固定标签靠左紧凑显示，取消固定前拒绝关闭 |
| 双击标签或 **Alt+Shift+N** | 在顶栏原位重命名标签。Enter 保存，清空后恢复自动标题，Esc 取消，Ctrl+U 清空输入。自定义名称重启后保留 |
| **Alt+Shift+← / →** | 在当前标签所属的固定区或普通区内左移、右移一格 |
| **Alt+B**、点击顶栏右侧的 **[Alt+B]** 或输入 **/tabs** | 开关项目侧边栏。打开后用 ↑ / ↓ 和回车选择，← / → 或点击箭头折叠子树，**M** 调整层级，**P** 提升受管子会话；点击子会话会在所属父标签里打开 |
| 点击标签或 Alt+1 到 Alt+9 | 切换会话，后台继续运行 |
| Alt+← / → 或在顶栏滚轮 | 上一个或下一个标签 |
| 拖动标签 | 在同一分区内调整可见标签顺序，固定标签与普通标签不会跨区 |
| 点击 × 或按 Alt+W | 关闭指定标签或当前标签。固定标签会拒绝关闭并提示，需先取消固定。有草稿或任务时，4.5 秒内再点一次才关闭 |
| 中键点击标签 | 关闭该非固定标签 |
| 右键点击标签 | 菜单：重命名、固定/取消固定、关闭其他标签（保留固定标签和当前标签）、关闭右侧标签（保留固定标签）、关闭当前标签。也支持 ↑↓ / Ctrl+K/J 和 Enter；Esc 或点击菜单外关闭 |
| 左键拖选，再按右键或 Ctrl+C | 复制选中的纯文本。没选中时 Ctrl+C 仍交给 OMP |
| 按住左键拖到正文上沿或下沿 | 停留片刻自动滚动。拖选时也可用滚轮跨屏 |
| 选中后按 PgUp / PgDn | 跨页移动选区末端，反向翻页可缩回选区 |
| 详情中的 **复制** | 一次复制所有页的文字，去掉卡片边框和自动折行。**复制预览** 表示只能复制已有片段 |
| **Alt+F**（或 **Ctrl+Shift+F**） | 搜索当前标签的滚动历史与屏幕。**Enter** / **Shift+Enter** 或 **F3** / **Shift+F3** 切换命中，**Alt+C** 切换大小写敏感，**Alt+R** 切换正则模式，**Esc** 关闭并保留当前滚动位置 |
| **Alt+J** | 打开第一个运行中或等待中的子会话；在子会话里再按切到下一个 |
| **Alt+F7** / **Alt+F8** | 选中上一张 / 下一张可折叠卡片并滚动到可见位置；搜索条打开时切换上一处 / 下一处命中。**Alt+↑** 留给 OMP 取回最后一条排队消息 |
| 选中时按 Esc | 取消选区，恢复实时画面 |
| 点 **有新动态 · ↓ 回到底部**，或按 Esc、Ctrl+End | 从滚动历史回到最新输出。空闲时连按两下 Esc 会回到最新输出并交给 OMP 打开回退；已在底部时 Esc 直接交给 OMP |
| PgUp / PgDn | 翻动当前多页详情、侧边栏或对话历史 |
| 鼠标滚轮 | 滚动指针所在的详情、侧边栏或正文 |
| Shift+Enter 或 Ctrl+J | 在输入框里换行 |
| /exit | 退出当前会话，最后一个标签关掉后返回终端 |

以上标签快捷键都可以改，也可以还给 OMP，见[设置文档](docs/configuration.zh-CN.md)。打开 `/model`、`/tree` 这类全屏页面时，Alt+← / → 和 Alt+B 归 OMP 使用。

顶栏会随窗口宽度自适应。`appearance.tabWidth`（默认 `normal`）让普通标签在空间宽裕时保持舒适宽度（`compact` 紧贴标题，`wide` 更宽松），空间紧张时平滑收回留白回到自然标题宽度，非当前标签的关闭按钮先变暗再隐藏。当前标签保留关闭目标，使用更明显的底色和粗体；1 行时带下划线，2、3 行时在下方显示粗指示条（`appearance.tabBarHeight` 可设 1–3 行）。固定标签紧凑显示且不占关闭按钮。左右溢出计数标出隐藏标签的数量，并使用它们中最紧急的状态颜色。

## Project Buddy 与项目记忆

在任意标签输入 **`/buddy`** 即可打开项目级常驻搭档标签（固定在顶栏最左侧 `◇ Buddy`）。Buddy 使用 `<sessionDir>/.omp-tabs-buddy/memory/` 下的五本可读账本（`identity.md`、`project.md`、`decisions.md`、`open.md`、`later.md`）维护跨会话思考连续性；提供跨历史检索（`search_sessions` / `read_session`）、实时项目快照（`project_overview`）、跨会话传话与后台唤醒休眠/历史会话（`message_session`，传 `scope: "all"` 可达其他项目的活跃会话），还可用 `create_session` 在后台直接新建一个全新上下文的普通编码标签（默认在项目目录、完整工具集且不抢当前焦点；必须传入精确的 `provider/model-id`，不会继承 Buddy 模型，普通无角色标签也会实际以该模型启动；普通任务应选低成本模型，可参考近期成功的普通 Worker，但不能把历史使用当作高价授权，也不绑定某个供应商。工具会先核验新会话报告的真实模型与回退状态，不匹配、发生回退、未知模型或无法确认时都不投递初始任务，中文错误会明确是否已创建标签；成功回执同时包含指定模型与实际模型。可选 `prompt` 只会在核验通过后投递一次自包含的初始任务；可选 `reasoning_effort` 接受与 OMP `--thinking` 相同的档位 auto/off/minimal/low/medium/high/xhigh/max/persistent，省略时沿用 OMP 默认强度，指定时会在投递前核验实际思考强度，未生效或无法确认则不投递），以及保留“接着想”、已确认决定、已否决方向与未决问题的专属 `session.compacting` 压缩提示词。由于新会话没有当前对话历史，`create_session` 的 `prompt` 必须自包含背景、目标、约束与验收标准；标签创建后若投递失败，请用返回的 `sessionId` 通过 `message_session` 重试，不要重复新建标签。稳定的记忆块与易变的实时快照分离以保护 Prompt Cache；涉及代码、配置或历史决定是否真实存在时，Buddy 会先做轻量只读核实再作答。Buddy 会话名为 `buddy`，只保留精简的只读工具集并使用紧凑上下文（记忆摘要加小型实时快照）；没有值得汇报的内容时，主动检查会保持完全静默。

**引用标签会话**：在输入框键入 `#1`（在句中使用时前面留空格），当前窗口的 `Tab #1` 会排在 PR 和 Issue 前面。按 Enter 确认，再继续输入，例如「请给 `#1` 发一句进度如何」。补全菜单显示标签名或标题，选中后显示会话标题或短 ID。输入 `pr #1` 或 `issue #1` 可直接限定 GitHub 类型。

选中 Tab 时会写入 `session://<完整会话 ID>`。即使标签重新编号或恢复历史会话，引用仍指向原会话。`message_session` 接受这个链接，也能按会话 ID 唤醒已关闭的历史会话。未通过补全选中的普通文本 `#N` 仍只表示当前窗口的位置。

常用命令：`/buddy [open|memory|settings|mcp [list|on <name...>|off <name...>|only <name...>|all|none]|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]`。Buddy 默认继续禁用 `bash`、`eval`、`edit`、`write`、`task` 且不加载任何 MCP；若某项目需要 Buddy 直接调用指定直出 MCP（例如 `cairn`），可用 `/buddy mcp on <名称...>`（或在 `/buddy settings` → **Buddy MCP** 中勾选）按项目白名单放行，同时仍受项目 `/pmcp` 黑名单约束。

**Buddy 触发器** 位于 **设置 → Buddy 触发**（`omp-tabs.yml` 的 `triggers:`）。默认只开启 **派活完成回调**：其他会话完成 Buddy 通过 `message_session` 派出的任务时，会通过现有入站卡片把紧凑回执送回 Buddy 并自动唤醒 Buddy。环境型的 **新 commit**、**定时扫描** 和 **后台标签完成** 默认关闭，可按需分别开启。详见[Buddy 触发器与派活完成回调](docs/configuration.zh-CN.md#buddy-触发器与派活完成回调)。

普通编程标签可以把长期偏好、纠正和项目决定保存到**项目记忆**（`<sessionDir>/memory/MEMORY.md`），供后续会话使用。你也可以直接告诉模型要记住、更正或忘记什么。模型首次保存时才创建索引。每个会话启动时加载索引前 200 行或 25 KB 的固定快照，按需读取主题文件。Buddy 可只读查阅索引，自己的五本账本仍独立保存。

## Workflows（动态工作流）

`/workflow` 在 OMP 的 `eval` 内核上运行 Claude Code 风格的动态 workflow 脚本。脚本可保存在项目的 `.omp/workflows/<名称>.js`、`.claude/workflows/<名称>.js`，或用户的 `~/.omp/workflows/`、`~/.claude/workflows/`；模型也可通过 `workflow` 工具按已保存的 `name`、`path` 或内联 `script` 运行，`args` 为 JSON 编码参数。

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

- `/workflow` 或 `/workflow list` 列出已保存脚本；`/workflow <名称> [参数]` 运行脚本（参数可以是 JSON 或普通文本）；`/workflow help` 显示帮助。
- 在 OMP eval 预置环境之上，脚本可用 `agent(prompt, { label, phase, schema, model, agent, agentType, isolated, apply, merge })`、`parallel(thunks)`（失败项变为 `null`）、`pipeline(items, ...stages)`（逐项流式执行，阶段失败返回 `null` 并跳过该项后续阶段）、`phase`、`log`、`budget`、`args` 与 `meta`；脚本末尾返回最终报告。上限：16 个并发 agent、1,000 次 agent 调用、4,096 个 pipeline 项。
- `model` 支持精确的 OMP `provider/model` 选择器或 Claude 的 `haiku` 档（映射到内置 `sonic` agent）；`sonnet`/`opus` 使用 OMP 默认子代理配置。OMP eval 此处不接受 `@smol` 这类角色别名。
- Workflow 脚本是拥有 Bun 与文件系统权限的本地可信 JavaScript。`workflow` 工具属于 `exec` 审批等级（受 OMP 审批控制），`/workflow` 则由用户显式输入触发。静态 import 会被提升到脚本顶部；当前尚无断点续跑缓存。

### Ultra 模式

Ultra 模式是仿照 Claude Code `ultracode` 的会话级编排策略，不改变思考强度：开启后扩展会在系统提示词末尾附加一段指令，要求模型对实质任务默认拆解成动态 workflow 和并行子代理，而不是全部在主上下文里串行完成。

- 用 `/ultra on`、`/ultra off` 或 `/ultra`（切换）开关；`/ultra status` 查看状态。设置记录在会话分支上，恢复/分叉会保留，`/new` 和 `/clear` 则从关闭开始。
- 在单条提示里写 `ultracode` 关键词可只对这一条请求启用（会话开关仍关闭时也有效）；反引号内或代码块里的 `ultracode` 不算触发。
- 开启时，附加块会列出已保存的 workflow、说明 `workflow` 与 `subsession`/`task` 各自何时使用、给出 workflow 脚本速查示例，并要求模型用独立代理交叉验证结果；状态栏显示 `⚡ Ultra mode`。
- `workflow` 工具描述也会说明何时该用它；不带 `name`/`script`/`path` 调用 `workflow` 会列出已保存脚本。
- Ultra 模式比串行工作消耗更多 token 和代理调用，日常小改动请关闭。

顶栏、溢出计数和侧边栏共用七态语义状态，多个状态同时存在时最紧急的优先：**!** 等待审批或输入（琥珀）· **◆** 后台执行失败（红）· **✉** 后台收到未读消息（紫）· **◉** 工作中（蓝）· **●** 后台已完成（绿）· **○** 已恢复但尚未启动或正在预热（暗）· **·** 空闲（暗）。拖选时会暂时冻结当前标签的终端内容和滚动历史，后台仍然运行。弹窗接管鼠标时，按住 Shift 拖选可使用 Windows Terminal 的原生选择。复制多页详情时，参数、命令和结果可能包含敏感信息。

## 子会话

`subsession` 工具让主模型创建有名字的子会话，在各自独立的 OMP 上下文里并行工作。没有指定时，子会话继承主会话的模型和推理强度（包括 `auto`）；也可以指定精确的 `provider/model-id[@upstream]` 或 `off`/`low`/…/`max` 档位。模型不可用或档位不受支持时会明确报错，不会换成其他模型或静默截断。子会话不加载其他扩展，也不会获得 OMP Tabs 的管理员或终端工具。

当前对话有子会话时，输入框上方会安静地列出它们：

```text
 子会话 2 · Alt+J
  ● 修复登录    运行测试 npm test -- auth · 18s       Opus 5.6 · high          #s1 ▸
  ● 补丁       等待批准 · npm test -- win              Sonnet 5.6 · auto → low  #s2 ▸
```

点击某一行或按 **Alt+J**，会在当前标签里进入子会话，顶栏不会多出标签。在子会话视图里，**■ 停止**只取消这个子会话当前这一轮并保留上下文；输入框直接给它发消息：运行中的子会话会在下一个步骤边界收到，不打断当前工具；已完成、已取消或失败的子会话会恢复同一个 OMP 会话和上下文。来自主会话或你的消息会标出投递状态。**Esc** 返回主会话。

子会话完成时，最终回答会通过 OMP 原生 AgentMesh（IRC）自动回报给主会话一次：主会话空闲时会被唤醒，忙碌时自动报告会先等待它空闲；子会话的工具历史不会进入主会话上下文。完成后可以用 `subsession send` 或子会话输入框继续追问。`subsession stop` 用于取消，`subsession list` 查看紧凑状态。对话里还没有创建过子会话时，OMP 原生的 `task` 工具和 Agent Hub 仍可使用；创建子会话后，主会话里的原生 `task` 会隐藏，统一由 `subsession` 负责委派。清空对话、回退到创建子会话之前或新开会话后，只要当前对话不再有子会话，原生 `task` 就会恢复。子会话里的工具审批会显示在它的视图中，可选择允许、本次对话允许或拒绝；暂不支持填写的表单请求会被明确拒绝。

`/new`、`/clear`、切换分支或回退、关闭标签时，仍在运行的子会话会被取消，迟到的结果不会进入新对话。已完成的子会话随父对话保存：恢复会话或重启 OMP Tabs 后会重新出现在列表里，但不会被自动重新运行，直到你给它发消息。主会话尚未开始的回合被 **Esc** 取消时，它的子会话也会一并取消，并保留已保存的上下文供之后继续。

### 原生 IRC 与会话树

所有会话（普通主标签、Project Buddy 与子会话）现已统一使用 OMP 原生 AgentMesh（IRC）和同一个 **`message_session`** 工具通信：支持按逻辑名（`parent`/`main`、自定义标签名、标题片段、`subId`、`sessionId` 或 pid）解析目标、歧义必拦、防重复/限流/WakeBudget 硬停；默认 `mode: "aside"`（`?progress`，忙时不打断），主标签和 Buddy 默认自动后台唤醒休眠或历史会话；需要立刻送达/唤醒时传 `mode: "steer"`（Buddy 仍保留 `<advisory>` 包装和显式用户意图护栏），跨 Project 传 `scope: "all"`。子会话启动或恢复时上下文仍会收到父会话 pid 与兄弟路由，原生 `write`（`agent://<pid>`）走同一条通道。关闭 OMP 的 `task.crossInstance` 后，`message_session` 只能通过私有收件箱给父会话发消息，完成回报走 OMP 后台任务。开启时若原生 IRC 投递失败，发往父会话的消息和报告会改走私有收件箱。子会话被提升（Promote）后立即停止向原父会话自动回报，但双方仍在同一个 AgentMesh 里，随时可以互发消息。

父↔子、子↔兄弟以及跨 Project 的 IRC 消息以 OMP 原生内联 IRC 卡片显示，后台标签会亮起紫色 ✉ 信标（可用 Ctrl+Q 跳转），并汇总到全屏 `/irc` 阅读器里。接收方会话会在 OMP 的实时卡片过期后保留一条紧凑的折叠入站卡片（发送者显示为 `◇ Buddy`、对端名称或短会话 ID，点击可展开完整消息），同一次投递重复出现时只保留一条；长任务运行期间，输入框上方会显示一行提醒直到卡片恢复，其余时间不常驻 IRC 组件。纯数字 pid 会自动映射成可读名称（`主会话`、`Reviewer` 这类子会话名，或 AgentMesh 提供的跨项目会话标题）。

侧边栏采用递进式会话树：子会话（支持多级嵌套）和 `/fork` 出来的会话（读取 OMP JSONL 首行 header 的 `parentSession`）会自动缩进挂在源会话下面；运行中、已完成、失败的子会话实时显示状态点，即使父标签不在前台也能看到。有子节点的行显示 `∨` / `▸`，可以用 **←** / **→** 或点击箭头折叠/展开，折叠状态持久化在 OMP 会话目录下的 `.omp-tabs-subsessions/tree.json`（不会写进启动器的窗口槽位目录）。建树时会自动断环并提至顶层，父节点不存在的孤儿也挂回顶层。点击受管子会话会切到所属父标签并打开子会话交互视图；已结束/历史的子会话或普通会话按打开/恢复处理，**V** 仍可只读预览；**已打开** 视图保留打开标签及其挂靠的活跃子会话子树。

- `/session move` 打开目标选择器。`/session move root` 把当前会话提到顶层，`/session move up` 上提一级，`/session move <ID 或标题>` 挂到任意非后代会话下；侧边栏 **M** 会弹出同样的目标选择。它只修改 `tree.json` 里的 `overrides`，不改写 OMP JSONL，带严格防环校验。
- `/session promote [subId] [root|up|<目标>]` 把一个受管子会话提升为独立顶级标签。若它正在执行推理回合，会提示等待本轮结束或先停止再提升，绝不强杀正在写入的 JSONL；闲置/完成后会写入 `promoted: true`（默认 `parent: null` 提到顶层），关闭并解除与原父会话的 RPC 托管、自动回报和父标签关闭联动，然后以同一个 `childSessionId` 在新顶级标签里打开完整交互式 OMP 会话，原上下文与历史完整保留。侧边栏 **P** 把选中的子会话提升到顶层。

## 重新打开项目

在**同一个目录**重新启动，顶栏会恢复上次打开的标签、排列顺序、选中的会话和侧边栏开关（最多保留 15 个普通标签：优先当前标签和固定标签，再按原顺序补齐）。先启动当前标签和项目 Buddy；其余恢复的普通标签在当前画面稳定后，由后台一次一个慢慢预热，不抢焦点、不标未读，也可以不等预热直接点选。若上次关闭前停在项目 Buddy 上，重新打开会直接启动并停在 Buddy，普通标签同样在后台慢慢预热。切走已经启动的标签，它们会继续运行。主动点 ×、按 Alt+W 或输入 /exit 关掉的标签会从布局中移除，已保存的对话仍然可以在历史里找到。普通标签达到 15 个上限后，新开标签会替换当前选中的标签，被替换的会话进入 Alt+Shift+R 恢复列表；当前是固定标签或 Buddy 时替换最久未用的未固定标签，所有标签都已固定时拒绝并提示。OMP 崩溃、被结束或没能启动的标签会留在布局里，点到时重新启动；后台预热失败时保持休眠且不弹提示。没有标签还在运行时，窗口带着错误退出，下次启动先打开另一个标签。

侧边栏顶部的 **全部** 统计当前目录的历史会话、树里的子会话和本窗口的标签，同一会话只算一次，并按层级缩进展示（每级 `2 * depth` 个空格）。**已打开** 显示本窗口顶栏上的会话及其挂靠的活跃子会话子树，右侧的 `#1`、`#2` 对应标签位置。点击各项或在侧边栏获得焦点时按 ← / → 切换视图；光标在带子节点的行上时，← 折叠、→ 展开并持久化到 `tree.json`。关掉一个已保存的会话标签后，仍能在“全部”中找到它。

点击 **+** 新建，点击 **↕** 切换按标题或时间排序，滚轮翻看列表，点击底部提示刷新。窄窗口会暂时全屏显示列表，选中后回到对话。OMP 自带的 **/tree** 仍用于浏览当前会话里的分支。

布局文件记录格式版本、按顺序排列的会话编号、当前会话编号、侧边栏开关，以及可选的固定会话编号、自定义标签名、Buddy 会话编号和项目会话目录。没有这些可选字段的旧布局仍可正常读取，保持无固定标签并使用自动标题；可选数据仅在存在时写出。同一目录的不同窗口各自占用一个位置。聊天正文由 OMP 原本的存储机制管理。启动器用 `--session-id` 打开会话，不使用会接着执行未完成任务的 `--restore`。被删除或尚未保存内容的会话可能重新打开为空白标签。首次使用时无法推断旧版关闭前开过哪些标签。

Windows 默认保存在 `%LOCALAPPDATA%\omp-tabs\workspaces`，Linux 默认在 `~/.local/state/omp-tabs/workspaces`，macOS 默认在 `~/Library/Application Support/omp-tabs/workspaces`。Linux 和 macOS 也可用绝对路径 `XDG_STATE_HOME` 指定状态根目录。

## 只读查看会话

侧边栏中选中会话后按 **V**，或直接点击带有“只读”标记的历史会话。同一项目和配置下，`/resume` 发现目标已被其他标签占用时也会打开只读视图。它在当前标签上方显示已保存的当前分支，约每 1.2 秒刷新一次。底部跟随新消息，上翻时保留阅读位置。未提交的草稿、流式片段、思考和工具参数不显示，工具只显示名称和结果状态。

- **O** 选中原标签。跨窗口时，请切到提示中的终端窗口。
- **F** 确认后用 OMP 分叉会话和附件，在独立的新标签中继续。
- **Enter** 在原窗口释放该会话后接管。**Esc** 关闭只读视图。

窗口状态文件只记录会话 ID、窗口号、标签序号和运行状态。独占锁仅协调使用同一工作区的新版 OMP Tabs，无法约束单独运行的 OMP。

## 提示词和角色

侧边栏第三栏 **提示词** 按文件所在的文件夹分类列出提示词模板和角色。把 Markdown 文件放到 `prompts/<分类>/<名字>.md` 或 `roles/<分类>/<名字>.md`，放在 `~/.omp/agent` 下对所有项目生效，放在项目的 `.omp` 文件夹下只对这个项目生效。直接放在 `prompts` 或 `roles` 里的文件归到 **未分类**。点击底部提示重新读取。

- **提示词**（`/`）：OMP 自带的提示词模板。选中后在输入框已有文字前面加上 `/名字`，已经输入的内容就成了它的参数，再选另一个会替换掉。发送时由 OMP 展开模板。Windows 上 OMP 会把子文件夹带进模板名，比如 `/审查\check`。
- **角色**（`◆`）：文件内容会加到角色标签所开对话每次请求的系统提示词里。选中后打开一个新标签。角色记录在这段对话里，重启、恢复布局或从历史重新打开都还在。改了文件，下一次请求就生效。在这个标签里 `/new` 开的新对话不带角色。可选的 frontmatter 能设置 `name`、`description` 和 `model`，新标签会用这个模型启动。子代理仍用各自的提示词。侧边栏会在标签标题前显示它的角色。角色文件的写法和下面的系统提示词覆盖相同，第一个标题之前的文字加在 `# Role: 名字` 下面。

角色名可以带空格，例如 `Code Reviewer`。如果角色文件丢失、无法读取或内容为空，OMP Tabs 会在下次加载会话或发起请求时提醒一次，并清除侧边栏里的角色名。会话仍会记住角色，恢复文件后，下一次请求就会重新使用它。

提示词库向启动器传递名字、文件夹、描述和模型。角色没有填写 `description` 时，描述取自正文的第一个非空行，最多 120 个字符。

### 查看提示词

`/prompt inspect` 打开本地检查器。用 **← / →** 切换来源、改动、最终内容和原始内容，**PgUp / PgDn** 翻页，**Esc** 关闭。`/prompt diff`、`/prompt final`、`/prompt base` 可直接打开对应视图。

检查器默认显示本标签当前会话上一轮经过 OMP Tabs 的提示词，列出用户覆盖、项目覆盖和角色各自的来源、命中情况和 token 变化。首次请求前或用 `/prompt preview` 时按当前文件预览。估算只覆盖系统提示词，后续扩展与服务端仍可能修改请求。检查器不向模型发送消息，快照只保留在内存中。查看原文时请留意屏幕共享。

## 修改 OMP 的系统提示词

覆盖文件在 OMP Tabs 每次发出请求前，修改 OMP 生成的系统提示词。OMP 仍然先渲染自己的模板，所以你没改的部分会跟着 OMP 更新。文件放在 `~/.omp/agent/system-overrides/*.md` 对所有项目生效，放在项目的 `.omp/system-overrides/*.md` 只对这个项目生效。按文件名顺序应用，先用户的、再项目的，对话的角色最后。

````markdown
```replace
OMP 提示词里的原文，一字不差。
```
```with
换成的内容。这一块留空就是删掉原文。
```

```delete
另一段要删掉的原文。
```

# Personality
和 OMP 提示词同名的标题：替换整节，连同下面的小节。

# Tool Commands

# 我的规则
OMP 提示词里没有的标题：加在最后。标题下面什么都不写，比如上面的 Tool Commands，就删掉 OMP 的这一节。
````

- 原文按 OMP 填好模板之后的文字匹配，所以这里不能用 `{% if %}` 之类的模板标签。`omp render-system` 会打印当前文件夹里新会话发出的提示词，从里面复制原文。
- 标题下面只有 replace 或 delete 块的，只起分组作用。标题下还有其他文字，就替换整节。
- 每个文件默认只作用于主对话。frontmatter 里写 `agents: all`，子代理也生效。
- 原文或标题找不到时，比如 OMP 改了措辞，每个标签提示一次。
- 项目里的文件随仓库一起来，和 OMP 自己的 `.omp/SYSTEM.md` 一样。

不用 OMP Tabs 时，OMP 自己提供 `SYSTEM_TEMPLATE.md` 整份替换模板，以及 `model-instructions/*.md` 在它的具名位置插入文字。

## 设置

- 快捷键、终端转发和管理员模式写在 `~/.omp/agent/omp-tabs.yml`。全部选项和默认值见[设置文档](docs/configuration.zh-CN.md)。
- **排队消息发送**（`queue.delivery`）：忙碌时排队的纠偏与后续消息可合并在下一个回合边界一次发送（`all`），也可逐条发送（`one-at-a-time`）；`default` 跟随 OMP 自身设置。设置页入口在 **设置 → 个性化 → 布局与状态栏**。详见[排队消息发送](docs/configuration.zh-CN.md#排队消息发送)。
- Buddy 触发规则（`triggers:`）在 **设置 → Buddy 触发** 中配置：派活完成回调默认开启（其他会话完成/失败/中止时通过现有入站卡片自动把紧凑回执送回 Buddy）；新 commit、定时扫描和后台标签完成默认关闭。定时扫描间隔接受 5–1440 分钟（默认 60）。详见[Buddy 触发器与派活完成回调](docs/configuration.zh-CN.md#buddy-触发器与派活完成回调)。
- 输入法或多行文本上屏附带的裸回车不再拆句误发：`keys.imeEnter` 默认 `smart`，文本换行先留在输入框里，等按一次物理回车再把整段作为一条消息提交；也可设为 `strict` 或 `off`（`strict` 档上屏后立刻按的第一下回车可能只是换行，需要再按一下）。详见[输入法回车保护](docs/configuration.zh-CN.md#输入法回车保护)。
- 主会话的实时计数显示本轮耗时和输出 token 数。思考、正文和工具调用参数跨请求累积，不计入提示词、历史、工具返回值和其他代理。请求进行中显示本地估算和模型回报中较大的一个，正常结束后以模型回报的用量为准，**≈** 表示本地估算，费用以服务商为准。开始新一轮、压缩上下文或重试时重新计数。
- 首次收到输出前只显示等待时间。收到输出后，连续 8 秒没有新数据会显示等待时长，工具执行期间除外。上翻历史时，若有模型输出或工具状态变化，底部会显示返回提示。动画和计时变化不会触发提示。

- 已发送的消息左侧有一条主题色细线。短消息只占一行，多行消息的底色跟随最长一行，保留段落间距。启动前设置 `$env:OMP_TABS_MESSAGES = 'classic'` 可使用 OMP 原来的全宽样式。
- OMP 隐藏详细思考时，`Thinking` 和实时进度显示在同一行。`Steering` 和 `After yield` 队列紧跟在下方，保留消息顺序和编辑提示。按 **Alt+↑** 取回最后一条待发消息。正文或命令输出仍会隔开两行状态。进度文字保留高亮，空间不足时自动缩短。纯 `Working…` 会省略。
- 运行前设置 `$env:OMP_TABS_SOUND = 'off'` 可静音。也支持 `PI_NOTIFICATIONS=off`。完成、等待输入和失败各有一段 [WAV 音效](sounds)。默认短于五秒的任务保持安静，手动中断不响完成音。
- `$env:OMP_TABS_LANG = 'zh'` 或 `'en'` 控制命令组和启动器提示的语言，默认跟随 系统语言。模型语言不受影响。
- [omp-tabs.yml](https://github.com/DingTom23/omp-tabs/blob/main/extension/omp-tabs.yml) 只在多标签会话内生效。默认使用行内布局，开启 OMP 的对话显示扩展。启动器不写入人格、模型或 PowerShell 配置。

## 交互式终端和管理员命令（Windows 和 Linux）

每个对话都有交互式终端，用来运行需要来回输入的程序，比如 python、ssh、调试器或 shell。一次性的命令用 bash 工具；需要长期运行的服务（如开发服务器、watcher）用 bash 工具的命名服务（`name`、`ready`、`notify`），配合 `o2ctl services`、`proc://` 和 `wait`。`shell_open` 打开一个终端，返回它的编号和第一屏输出。`shell_send` 往里输入，等程序停在提示符、出现指定内容、输出静下来或超时后，返回这期间的新输出。`shell_read` 不输入，只取后来的输出。`shell_close` 结束终端和它启动的所有进程。终端以你的普通权限运行，不需要设置，也不弹框，和 agent 自己的 shell 命令一样。对话结束时终端随之结束。在 OMP Tabs 之外，任何 MCP 客户端都可以通过 `omp-tabs shell-mcp` 使用同一套工具。

每个终端还会维护一份剥离 ANSI 与控制字符、带 1-based 行号的流日志（4,096 行内存环形缓冲加磁盘落盘，单会话上限 128 MiB）。在 `shell_open` 传入 `spool_file`（仅限普通非管理员终端）会在指定路径新建日志文件（已有文件会拒绝写入）并在 `shell_close` 后保留。`shell_query` 可在不阻塞终端、也不消费 `shell_read` 增量的前提下检索流，支持 `tail`、`slice`、`search`（Go 正则、可选 `exclude` 与 `context`）以及 `stats`。`shell_watch` 支持添加异步触发器（`add`、`list`、`remove`、`clear`），可匹配 Go 正则与/或 `on_exit`，支持 `once`（默认，触发即撤防）和 `continuous`（按 `cooldown_ms` 聚合突发命中），并附带 `context_before` 与 `context_after`。设为 `wake: "turn"`（默认）时会异步唤醒对话并渲染紧凑事件卡片；设为 `wake: "passive"` 时只更新监控栏并记录提示，不打断当前回合。输入 `/watches` 打开可滚动的监控阅读器，也支持 `/watches hide`、`/watches show` 和 `/watches clear`。

agent 没法给自己所在的终端提权，用 `Start-Process -Verb RunAs` 又会另开一个窗口，输出它看不到。在 Linux 上，它也没法回答 sudo 的密码提示。OMP Tabs 可以给每个对话配一套自己的管理员工具：`admin_run`，以及 `admin` 设为 true 打开的终端，在 Linux 上它们以 root 身份运行。在[设置](docs/configuration.zh-CN.md)里打开：

```yaml
admin:
  mode: ask      # 或 bypass；默认 off
```

输入 `/admin` 查看当前对话的授权状态、连接和终端数。有连接或可撤销的授权时，菜单还提供撤销选项，默认选中「返回」。

- `/admin status` 只查看状态，不启动辅助进程，也不请求提权。
- `/admin revoke` 结束本对话及其子代理的提权辅助进程，关闭它们的管理员终端，普通终端和聊天记录都保留。即使配置为 `bypass`，本次对话（包括子代理）下次的管理员请求也会询问。其他标签页和配置文件保持原样。已经完成的系统操作无法撤销。

以下说明以 Windows 为准。[Linux](#linux-上的管理员命令) 除了那一节列出的不同之处，用法一样。

`admin_run` 运行一条命令并返回退出码和输出。标准输入关闭，默认超时 120 秒，最多一小时。命令结束、超时或取消时清理同一 Windows Job 中的子进程。无法建立 Job 时拒绝启动，清理结果无法确认时报告错误。需要保留进程时，用 `shell_open` 并把 `admin` 设为 true，打开管理员终端。提权的命令只在 PATH 里找程序，不会从工作目录里找，运行那里的脚本要写 `.\`。提权时用的 pwsh 只取 Program Files 或 Microsoft Store 里的 PowerShell 7，找不到就用 Windows PowerShell，不会用 PATH 里其他位置的 pwsh.exe。管理员工具运行期间，`omp-tabs.exe` 不能被改名或替换。

对话首次发出管理员请求时启动自己的提权辅助进程，Windows 根据系统设置显示 UAC 提示。在 `ask` 模式下，OMP Tabs 还会为执行命令、打开管理员终端和往里输入（包括 Ctrl+C）显示确认框，可选「允许」「本次对话全部允许」或「拒绝」。默认焦点是「拒绝」。没有响应时 10 分钟后拒绝，无法完整展示审批内容时也会拒绝。应用确认框和 Windows 的 UAC 提示各自独立。

切换标签页保留连接。关闭标签、`/new`、`/resume`、`/fork`、回退和 `/clear` 都会丢弃旧连接、它的所有终端和临时授权。子代理结束时关闭自己的通道。新对话按启动时的配置运行，`bypass` 会省去应用确认框。

辅助进程将时间、请求编号、操作类型、授权决定和结果写到 `%ProgramData%\omp-tabs\admin-audit.log`。日志不记录命令、输入正文、对话标题、终端编号或工作目录。授权记录写入失败时拒绝操作，结果写入失败时返回警告。

其他客户端可以单独使用 `omp-tabs admin-mcp`，它在终端工具之外再加上 `admin_run` 和管理员终端。共享服务无法区分各个对话，因此没有会话级授权，`ask` 模式下读取和关闭终端也需要确认。OMP Tabs 已经内置这些工具，无需在 `mcp.json` 重复注册。

以普通权限运行的桌面自动化服务看得到管理员窗口，却操作不了：Windows 会对它隐藏窗口里的控件，并丢弃它发出的输入。`omp-tabs elevate -- 程序 [参数...]` 以管理员身份运行这样的 stdio 程序，并原样转发它的输入输出，所以可以直接写进 `mcp.json`：

```json
"cua-driver": {
  "command": "C:\\path\\to\\omp-tabs.exe",
  "args": ["elevate", "--", "C:\\path\\to\\cua-driver.exe", "mcp"]
}
```

它要求 `admin.mode` 为 `ask` 或 `bypass`，或者在 `--` 前写 `--mode=ask` 或 `--mode=bypass`。`ask` 模式下程序启动前会弹一次框，之后它做的事都不再询问。以管理员身份操作界面的程序还能点击 OMP Tabs 的审批框，所以对用到它的对话来说，`ask` 就不再起保护作用了。OMP 会让同一个目录的会话共用这个服务。程序继承调用方的环境变量和工作目录，在 Windows job 里运行，客户端关闭它或退出时随之结束。每次启动和对应的决定都会记进审计日志。

### Linux 上的管理员命令

对话第一次发出管理员请求时，OMP Tabs 通过 `sudo` 启动辅助进程。sudo 需要密码时，它的提示会显示在该对话标签页的下半部分，在那里输入的内容只交给 sudo。`ask` 模式下，之后的每个请求也在同一位置等你确认，默认选中**拒绝**：**↑ / ↓** 选择，**Enter** 确认，**Esc** 拒绝。确认框刚出现的片刻，按键仍然送往对话，所以打字打到一半不会误批准。命令太长时，要翻到末尾才能允许。控制字符和不可见字符会以转义形式显示出来。后台标签页的请求只会把那个标签标成 **!**，不会抢走键盘。

- 命令默认用 bash 运行，也可以指定 `sh` 或 `zsh`，都不读取启动文件。root 使用全新的环境：PATH 只含系统目录，并跳过 root 以外的人可写的目录；你的环境变量除了语言和时区都不传入。
- 每条命令或每个终端都有自己的 cgroup，结束时里面的所有进程一起结束，包括脱离终端的。通过 systemd 启动的服务不在其中，会继续运行。没有 cgroup 可用时（例如在很多容器里），OMP Tabs 按会话、父进程和环境变量里的标记查找进程，三者都摆脱掉的进程会漏掉。普通终端也是这样处理。
- 辅助进程运行的是当前 `omp-tabs` 的一份私有副本，替换磁盘上的文件对它没有影响。对话结束或窗口关闭时它随之退出。
- 审计日志在 `/var/log/omp-tabs/admin-audit.log`。
- 窗口太小或全屏侧边栏遮住密码框时，密码输入会暂停。请放大窗口或按 Esc 关掉侧边栏，等密码框重新出现后再继续。暂停期间输入的内容会被丢弃。
- 你的账户要有用 sudo 运行任意命令的权限。如果 OMP Tabs 本身就以 root 运行，则不需要密码，但 `ask` 仍会询问。
- 这些工具依赖 OMP Tabs 窗口。由其他客户端启动的 `omp-tabs admin-mcp` 只能打开普通终端。`omp-tabs elevate` 仅用于 Windows。

Linux 上的确认是为了不让 agent 做出你没打算让它做的事，防不住以你的账户运行的恶意程序，比如它可以通过 tmux 往你的终端里输入。Windows 会隔开这两者，Linux 不会。

macOS 目前既没有这些终端，也没有管理员工具。

## 使用边界

不同标签共享项目文件、模型账户和 OMP 用户设置。请避免同时改同一文件。每个标签保留 4096 行终端滚动历史。直接关闭整个终端会结束该组进程，不会逐个确认。已保存的会话可以通过 OMP 恢复，未发送的草稿和运行中的任务无法在进程退出后恢复。

折叠针对主会话的连续工具调用。窗口标题、通知、进度、OSC 52 剪贴板写入和光标形状默认不传给终端，可以在[设置](docs/configuration.zh-CN.md)里打开。图片协议无法透传。需要原生终端功能或其他 CLI 参数时，可直接用 `omp`（Windows 下用 `omp.exe`）。

## 构建和测试

Go 启动器和伪终端测试在 `cmd/omp-tabs/`，可复用模块在 `internal/`，扩展源码、覆盖配置和单元测试在 `extension/`（`src/`、`omp-tabs.yml`、`tests/`）。打包时扩展文件会平铺到可执行文件同级目录。以下命令使用 Go 1.26.2 或更新版本。Bun 仅用于扩展测试。集成测试要有独立版 OMP，它使用临时用户目录和本地模拟接口，不会发送真实模型请求。带竞态检测的测试还需 C 编译器。

```sh
go mod verify
go vet ./...
go test ./...
bun test ./extension/tests
```

Linux 和 macOS 使用以下命令打包并测试刚生成的压缩包。

```sh
./scripts/package.sh
./scripts/integration.sh "$(command -v omp)" "dist/omp-tabs-v1.16.0-$(go env GOOS)-$(go env GOARCH).tar.gz"
```

Windows 使用 PowerShell 7。可选加 `-Race` 开启竞态检测。

```powershell
./scripts/package.ps1
./scripts/integration.ps1 -Omp (Get-Command omp.exe).Source
```

如需在不启动模型的情况下对扩展的绘制器做基准测试，运行 `bun scripts/benchmark-look.ts`。它会用真实绘制器回放 10 秒合成命令输出，覆盖 1、5、10 个标签以及 `full`、`subtle`、`off` 三档动效，并输出 CPU 时间中位数、绘制次数、变化行数和 PTY 压缩前变化 ANSI 行的 KiB 数。

若要重新合成音效，安装 NumPy 和 SciPy 后运行 `python scripts/compose.py`。

## 致谢

[layout.go](https://github.com/DingTom23/omp-tabs/blob/main/cmd/omp-tabs/layout.go) 移植了 [OpenCode 的标签宽度算法](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/context/session-tabs-model.ts)。详见 [OpenCode MIT 声明](https://github.com/DingTom23/omp-tabs/blob/main/licenses/LICENSE-OpenCode.txt) 和 [第三方许可](https://github.com/DingTom23/omp-tabs/blob/main/licenses/THIRD_PARTY_NOTICES.txt)。Oh My Pi 需独立安装。
