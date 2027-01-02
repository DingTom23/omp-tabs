# OMP Tabs 设置

[English](configuration.md) · [返回 README](../README.zh-CN.md)

按 **Alt+Shift+S**、点击侧边栏底部的 **设置**，或输入 `/tabs settings`。**Alt+S** 留给 OMP 折叠旁注和 `/btw`。设置页里按 **Tab** 切换分组，**↑↓** 选择，**←→** 调整，**Backspace** 恢复当前项的默认值，**Esc** 返回。也可以直接点分组和数值两侧的箭头。

在快捷键分组中按 **Enter** 或点击一行，再按新快捷键，可以替换第一个绑定。其他绑定保留。**Del** 清空这一项，**Esc** 取消录入。与启动器已有按键冲突时会提示重选。

项目 MCP 分组（或输入 `/pmcp`，普通标签与 Project Buddy 标签均可用；`/workflow`、`/session` 仅在普通标签可用）用方框勾选/取消勾选当前项目可用的 MCP 服务器（按 **Space**、**Enter**、**←→** 或鼠标点击）。仅将禁用的项作为 `mcp:<name>` 写入项目 `.omp/config.yml` 的 `disabledExtensions` 黑名单，保留已有注释和其他非 `mcp:` 条目。禁用会立即隐藏当前会话中的工具；重新启用未在启动时加载的 MCP 需新开标签页或运行 `/reload`。按 **Backspace** 清空本项目 MCP 黑名单。`/pmcp` 也支持 `list`、`off <name...>`、`on <name...>`、`only <name...>` 和 `reset`。Project Buddy 默认不启用任何 MCP 工具；若需在当前项目里允许 Buddy 调用指定直出 MCP，可用 `/buddy mcp on <名称...>`（或在 `/buddy settings` → **Buddy MCP** 中勾选，保存于 `buddy.json`），同时继续禁用 `bash`/`eval` 并受项目 `/pmcp` 黑名单约束。

**Buddy 触发** 分组（或 `omp-tabs.yml` 的 `triggers:`）用于选择哪些事件可以唤醒 Project Buddy。设置通过启动器 `.look` 实时热更新到运行中的标签，默认保守：派活完成回调默认开启（只响应明确派给其他会话的 Buddy 任务），新 commit、定时和后台标签完成默认关闭。

改动自动保存到下面的用户配置文件。没有这个文件时使用默认值，第一次改动时创建。

| 系统 | 位置 |
| --- | --- |
| Windows | `%USERPROFILE%\.omp\agent\omp-tabs.yml` |
| Linux、macOS | `~/.omp/agent/omp-tabs.yml` |

它和 OMP 自己的 `keybindings.yml` 在同一个目录，升级 OMP Tabs 不会覆盖它。设置了 `PI_CODING_AGENT_DIR` 时改从那个目录读取。也可以用 `OMP_TABS_CONFIG` 指定完整路径。启动器旁边的同名 `omp-tabs.yml` 是程序自带的 OMP 配置，不要改它。

滚动、外观、提示音、快捷键和输入法回车保护在当前窗口即时生效。其他窗口约一秒后读取新配置。手动编辑时，热更新遇到错误会在顶栏提示并保留上次有效设置。终端转发和管理员模式仍需手动改文件并重启启动器。

## 全部设置和默认值

只需要写想改的几行。

```yaml
keys:
  newTab: [Alt+T, Alt+Shift+T, Ctrl+Shift+T]
  closeTab: [Alt+W, Alt+Shift+W]
  recent: Ctrl+Q
  reopenTab: Alt+Shift+R
  switcher: Alt+P
  pinTab: Alt+Shift+P
  renameTab: Alt+Shift+N
  moveTabLeft: Alt+Shift+Left
  moveTabRight: Alt+Shift+Right
  prevTab: [Alt+Left, "Alt+,"]
  nextTab: [Alt+Right, Alt+.]
  prevCard: Alt+F7
  nextCard: Alt+F8
  globalDetails: Ctrl+Shift+O
  sidebar: [Alt+B, Alt+Shift+B]
  jump: Alt
  pageUp: PageUp
  pageDown: PageDown
  bottom: Ctrl+End
  find: [Alt+F, Ctrl+Shift+F]
  settings: Alt+Shift+S
  imeEnter: smart

scroll:
  wheel: 3
  detail: 3
  page: full
  bar: auto

sound:
  chimes: on
  after: 5

appearance:
  motion: subtle
  liveGroup: auto
  outputPreview: 2
  highlightFailures: true
  detailRows: auto
  detailStyle: gutter
  detailLineNumbers: true
  sidebarWidth: auto
  tabBarHeight: 1
  tabWidth: normal
  tabWrap: auto
  themeSync: follow
  accentOverride: ""
  statusEffort: ""

forward:
  title: off
  notify: off
  progress: off
  clipboard: off
  cursor: off

queue:
  delivery: default

triggers:
  hookBack: true
  newCommit: false
  schedule: false
  scheduleMinutes: 60
  tabCompleted: false

admin:
  mode: off
```

## 滚动、布局和声音

- `scroll.wheel` 控制对话、侧边栏和拖选时每格滚轮移动的行数，范围 1 到 20。
- `scroll.detail` 单独控制展开详情的滚轮速度，范围 1 到 20。设为 `off` 时，滚轮始终滚动对话，详情仍能用翻页键和页脚按钮翻动。滚到详情边界后继续同向滚动，也会转到对话。
- `scroll.page` 设为 `full` 时对话翻页保留两行重叠，`half` 每次翻半屏。
- `scroll.bar` 控制对话右侧的 Codex 风格滚动条：`auto`（默认）在滚离底部时显示，`on` 在有历史时始终显示，`off` 关闭并把两列宽度还给对话。点击轨道可跳转，按住滑块可拖动浏览历史。搜索条打开期间滚动条隐藏。
- `appearance.detailRows` 默认 `auto`，随窗口高度调整。也可以设置 3 到 40 行，窗口放不下时会缩短。命令摘要单独显示。
- `appearance.sidebarWidth` 默认 `auto`，也可以设置 20 到 80 列。并排显示时至少给对话留 40 列，窗口窄于 82 列时侧边栏全屏显示。
- `appearance.tabBarHeight` 可选 `1`、`2` 或 `3` 行（默认 `1`）。2 行会在标签下方加一条细分隔线，并在当前标签列范围显示粗蓝条；3 行再在标签上方增加一行当前标签底色填充。窗口过矮时自动回退到 1 行，确保内容区至少保留三行。所有顶栏行的点击目标一致。
- `appearance.tabWidth` 可选 `compact`、`normal`（默认）或 `wide`。紧凑贴合标题；标准给普通标签 24 列舒适最小宽度（软上限 38）；宽松为 30 列（软上限 44）。空间变紧时先平滑收回留白回到自然标题宽度，再隐藏关闭按钮。
- `appearance.tabWrap` 可选 `auto`（默认）或 `off`。设为 `auto` 时，顶层会话标签栏与设置页分组标签栏在低于可读宽度或溢出时自动折成最多 2 层；设为 `off` 时始终保持单行。窗口过矮时自动回退以保证内容区可用。
- `sound.chimes` 可选 `on` 或 `off`。`sound.after` 设置最短回合时长，范围 0 到 600 秒，设为 0 时短回合也会响。环境变量 `OMP_TABS_SOUND=off` 或 `PI_NOTIFICATIONS=off` 优先。

## 输入法回车保护

`keys.imeEnter` 用于防止微信输入法等输入法/多行输入在分段上屏时附带的裸回车（`\r` 或 `\r\n`）把 OMP 主输入框拆成多条消息提交。可选值为 `off`、`smart`（默认）和 `strict`；非法值会和其他设置错误一样报错。可在 **设置 → 快捷键 → 输入法回车保护** 或 `omp-tabs.yml` 的 `keys:` 下修改；保存后当前窗口即时生效，其他窗口约一秒后热更新。

- `off`：完全保持旧行为，文本流里的裸回车立即提交。
- `smart`（默认）：零延迟，且绝不拦截物理回车。Windows 按键记录模式下，输入法/组合文本流中到达的所有 `\r` / `\r\n` 都视为文本换行，绝不提交；物理回车按键记录原样直达。非按键记录（纯 VT）模式下，同一个输入读块内同时含有非 ASCII 文本或跨行文本以及 `\r` 时，该块内的 `\r` / `\r\n` 转为文本换行；普通的单行 ASCII 文本以 `\r` 结尾，或单独成块且不含可打印字符的纯 `\r`，仍直接提交。连对的 `\r\n` 规范为一个换行，即使两半分属相邻两次读取也不会变成两个换行。
- 判定为文本换行的内容段发往标签之前，若目标启用了括号粘贴模式（`mode 2004`），会整段用 `\x1b[200~` … `\x1b[201~` 包裹后直接发往 PTY；粘贴块内的换行用单个 `\r` 表示（OMP 会丢弃粘贴块内的 LF），并移除内容中的 ESC 字节，防止提前闭合粘贴块或注入转义序列。若目标未开启 mode 2004，则把换行降级为普通空格，让内容留在同一行草稿里不提交——实测当前 OMP 19.8.16 在输入框收到裸 LF（`0x0A`）仍会提交，因此不使用 `\n`，也绝不使用会折叠成 `\r` 的 Shift+Enter。
- `strict` 在 `smart` 基础上额外拦截两类回车：同一次输入读块内紧随 relayed 文本之后（中间没有其他非文本功能键）出现的物理样式回车记录；以及非 ASCII（如中文）文本输入爆发后 80 毫秒时间窗内到达的单独裸 `\r`。被判定为输入法/文本回车的回车最终只会插入换行或并入粘贴块，不会在延时后补发成提交回车，并会在处理完后清除窗口状态。普通 ASCII 英文打字后的单独物理回车不会被拦截。注意：strict 档下，说完一段非 ASCII 内容后立刻手动按回车，第一下可能只会变成换行，需要再按一次才会提交。
- 保护只作用于主输入框的普通输入场景。重命名、快切面板、搜索条、标签右键菜单、设置页、审批提示/密码或对话框、侧边栏键盘焦点及子会话草稿输入均与 `off` 完全一致；全屏 AltScreen 页面第一版保守不启用本转换；启动器内部程序化输入（如粘贴标记）也不受影响。

```yaml
keys:
  imeEnter: strict   # off | smart（默认） | strict
```

## 动效和命令组

- `motion` 默认 `subtle`，保留状态圆点和工作星号的动效。`full` 在真彩色终端里加上逐字流光，`off` 关闭 OMP Tabs 的动效。OMP 自身的减少动态效果设置优先。
- `liveGroup` 选 `auto` 自动展开最新命令组，选 `collapsed` 保持折叠，仍可手动展开。
- `outputPreview` 设置每条命令最多预览的输出行数，范围 0 到 8。设为 0 后，点开详情仍能看到输出。
- `highlightFailures` 设为 `false` 时，命令输出中的报错行不再标红。失败状态和计数仍然显示。
- `appearance.detailStyle` 控制命令详情样式：`gutter`（默认，发丝细轨 + 行号槽 + 限宽命令微色面 + 芯片操作栏）、`surface`（无行号清爽微面）或 `minimal`（极简呼吸排版）。
- `appearance.detailLineNumbers` 默认 `true`，在 `gutter` 模式下显示暗色行号，并在报错行高亮 `!` 标记。
- `appearance.themeSync` 可选 `follow`（默认，自动跟随 OMP 当前主题换色）或 `classic`（保留经典蓝灰外壳）。
- `appearance.accentOverride` 可选填六位 `#RRGGBB` 十六进制色值（不区分大小写，保存为小写），覆盖当前主题的主强调色与边框微光。留空或设为 `none`、`default` 可恢复跟随主题；设置页的强调色行提供预设和 **跟随主题** 选项用于清除。
- `appearance.statusEffort` 保存扩展绘制的 `effort` 思考强度分段位置：`off` 隐藏，`left` 或 `right` 放在该侧末尾，`left N` / `right N` 插入在该侧前 N 个分段之前（`N` 须为 0–99 的整数，超过该侧当前分段数量时夹到末尾）。留空（默认）放在左侧末尾。在设置页 **布局与状态栏设计器** 中切换或重排 `effort` 会写入这个键，并立即生效。
- 设置页（**Alt+Shift+S**）新增 **主题设计** 分组：可实时切换 OMP `theme.dark` / `theme.light`（按 Enter 打开可搜索的全部主题列表，包含 OMP 全部内置主题、6 套原创及自定义主题，并显示每套主题的真实配色）、`composer.shape`、`symbolPreset`，实时预览色板与迷你命令详情，或将当前配色另存为自定义 JSON 主题写入 `~/.omp/agent/themes/`。内置 6 套原创主题：`neon-titanium`（霓虹钛玫）、`obsidian-amber`（黑曜琥珀）、`frost-linear`（极光霜蓝）、`matcha-ink`（墨玉抹茶）、`vapor-dusk`（落日赛博）、`paper-daylight`（纸墨浅色）。
- 设置页 **OMP 个性化** 分组内置 **布局与状态栏设计器**：支持一键切换 `claude-code`（Claude Code 极简风）、`claude-model-left`（模型放左边）、`omp-powerline`、`minimal-focus`、`full-telemetry` 预设，可视化切换 `model`、`path`、`git`、`context_pct`、`cost`、`mode`（运行角色 Plan / Prewalk / Goal / Vibe / Precise / Loop）、独立的 `effort`（思考强度 high / max / auto 等）、`token_total`、`subagents`、`session_name` 的显示位置（隐藏 / 左侧 / 右侧），按 `[` / `]` 或 **Shift+←/→** 调整同侧顺序，开关供应商名 `showProvider`，并提供底部输入框与状态栏的实时预览。`effort` 由扩展绘制，默认放在左侧（Claude 形态即输入框下方），同时隐藏模型分段里的原生思考图标；位置与顺序保存到 `~/.omp/agent/omp-tabs.yml` 的 `appearance.statusEffort` 并立即生效。其他 OMP 状态栏字段无损写入 `~/.omp/agent/config.yml`，新会话或 `/reload` 生效。

## 排队消息发送

`queue.delivery` 控制回合忙碌时提交消息的发送方式：

- `default`（默认）：不改动 OMP 自己的 `steeringMode` 和 `followUpMode`。
- `all`：排队中的纠偏（steering）与后续消息（follow-up）在下一个回合边界一次性全部发送。
- `one-at-a-time`：每个回合边界只发送一条排队消息。

运行中的标签会通过 `.look` 载荷热更新该设置；之后新开的标签会使用生成的覆盖配置写入 `steeringMode` 与 `followUpMode`。切回 `default` 会移除这层覆盖，并恢复 OMP 在 OMP Tabs 修改前报告的发送模式。设置页入口在 **个性化 → 布局与状态栏 → 排队消息发送**。

## 快捷键

每一项可以写一个按键，也可以用 `[ ]` 写多个。**留空就把这个键还给 OMP。**

```yaml
keys:
  recent: Ctrl+T     # 改用 Ctrl+T 切回上一个标签
  prevTab: ""        # Alt+← 归 OMP，按词移动光标
  nextTab: ""
```

| 名称 | 作用 | 占用了 OMP 的什么 |
| --- | --- | --- |
| `newTab` | 新建标签 | |
| `closeTab` | 关闭当前标签 | |
| `recent` | 切到上一个使用的标签；有待处理事件的后台标签会优先访问 | 排队下一条消息、批准工具。OMP 里也可以用 Ctrl+Enter |
| `reopenTab` | 恢复当前窗口最近关闭的标签 | |
| `switcher` | 开关全局模糊快切面板 | |
| `pinTab` | 固定或取消固定当前标签 | |
| `renameTab` | 原位重命名当前标签 | |
| `moveTabLeft`、`moveTabRight` | 在当前标签所属分区内左移或右移 | |
| `prevTab`、`nextTab` | 切到左边或右边的标签 | 按词移动光标。OMP 里也可以用 Ctrl+← / → |
| `prevCard`、`nextCard` | 选中上一张或下一张可折叠卡片并自动滚动到可见位置（默认 **Alt+F7** / **Alt+F8**）；没有选中时从视口边缘开始。搜索条打开时切换上一处 / 下一处命中 | |
| `globalDetails` | 直接切换 OMP 全局工具详情，即使已选中卡片也生效 | |
| `sidebar` | 开关侧边栏 | 向左移动一个词 |
| `settings` | 开关 OMP Tabs 设置页 | |
| `jump` | 配合数字键 1 到 9 直接切换。只写修饰键 | |
| `pageUp`、`pageDown` | 翻动对话历史或多页详情 | 在输入框里翻页 |
| `bottom` | 从历史回到最新输出 | 只在翻看历史时占用 |
| `find` | 搜索当前标签的滚动历史与屏幕 | 默认绑定 `Alt+F` 会占用输入框的前进一词（可通过 `keys.find` 改绑；`Ctrl+Shift+F` 在终端透传时仍作为备用键）。搜索条打开时独占所有按键 |

打开 `/model`、`/tree` 这类全屏页面时，**Alt+← / → 和 Alt+B** 自动交给 OMP。**Alt+↑ / Alt+↓** 默认不再占用，无论在普通对话还是全屏页面都直接交给 OMP（普通对话里 **Alt+↑** 用于取回最后一条排队消息，即 `Alt+↑ to edit`）。

按键写法和 `keybindings.yml` 相同，不分大小写。修饰键有 `Ctrl`、`Alt`、`Shift`、`Super`，其他键名有 `Left`、`Right`、`Up`、`Down`、`Home`、`End`、`PageUp`、`PageDown`、`Insert`、`Delete`、`F1` 到 `F12`。会打出文字的键必须带 Ctrl、Alt 或 Super。Ctrl+C 不能改。

### 卡片焦点与局部 Ctrl+O

对话里每张可折叠卡片——命令组、命令详情、子会话工具卡或 IRC 通知——都可以单独选中。**Alt+F7** / **Alt+F8**（`keys.prevCard` / `keys.nextCard`）在滚动历史和当前屏幕的卡片之间切换，并只滚动到刚好让选中卡片可见；没有选中时，`nextCard` 从视口顶部往下选第一张，`prevCard` 从视口底部往上选最近一张。选中的卡片会叠加一层柔和的底色高亮：标题行，以及展开后的详情竖线（rail）和底栏（footer）。**Alt+↑ / Alt+↓** 默认保留给 OMP（Alt+↑ 取回排队消息）。

- 选中卡片后按 **Ctrl+O** 只展开或收起这一张卡片（由折叠扩展处理），不再让 OMP 把整段对话全部展开；没有选中卡片时，Ctrl+O 保持 OMP 原有行为。
- **Ctrl+Shift+O**（`keys.globalDetails`）直接切换全局原生详情，搜索条内也能使用。如果终端无法区分这两个组合键，在对话中先按 **Esc** 取消卡片选择，再按 **Ctrl+O**。
- 命令组自动收起后，选中的子项会回到父组。手动滚出视口的卡片仍保留选择，再按 **Ctrl+O** 会回到它的位置。
- 按 **Esc** 取消选中，且不会传给 OMP 触发中断；开始往 OMP 输入文字或其他按键时也会自动清除焦点。翻看历史时，第一次 Esc 只取消选中，再按一次才像原来一样回到底部。
- 用鼠标点击卡片标题、详情竖线、底栏或其中的按钮也会选中这张卡片；点击其他普通对话行则清除选中。
- OMP 的全屏页面，以及设置页、弹窗提示、子会话视图、快切面板或重命名打开期间，卡片焦点不生效。

### 标签栏与状态

顶栏会随可用宽度自适应。默认的 `normal` 宽度模式下普通标签至少保持 24 列舒适宽度（软上限 38），标题与靠右对齐的 × 之间留出呼吸空间；`wide` 提升到 30 列（软上限 44），`compact` 紧贴标题。空间变紧时先平滑收回留白回到自然标题宽度，再让非当前标签的关闭按钮变暗并隐藏；当前标签和关闭确认的关闭目标始终保留。固定标签紧凑显示且从不显示关闭按钮。空间允许时相邻标签之间留出一格空白。左右溢出计数（`‹N` / `N›`）标出隐藏标签，并使用其中优先级最高的状态颜色。新建按钮精简为 ` + `。

`appearance.tabBarHeight` 可切换 1、2、3 行顶栏。1 行保留当前标签的底色、粗体和下划线。2 行在标签下方加一条贯穿整行的细分隔线，并在当前标签列范围显示粗蓝色指示条（关闭确认时用琥珀色）。3 行再在标签上方增加一行当前标签底色填充，不额外占用水平列宽。窗口过矮时自动回退为 1 行。

顶栏、溢出计数和侧边栏共用七态语义状态，多个状态同时存在时最紧急的优先：**!** 等待审批或输入（琥珀）、**◆** 后台执行失败（红）、**✉** 后台收到新消息（紫）、**◉** 工作中（蓝）、**●** 后台已完成且未读（绿）、**○** 已恢复但尚未启动（暗）、**◌** 后台正在预热（暗）、**·** 空闲（暗，当前标签上略微提亮以保持对比度）。关闭确认会临时以琥珀色替换标签标题。

### 标签操作：恢复、固定、重命名与移位

- **Alt+Shift+R**（`keys.reopenTab`）恢复当前窗口最近关闭的标签。关闭栈保存在窗口内存中，最多 20 条。恢复时会还原标签在对应分区中的原位置、固定状态和自定义名称。若该会话已在本窗口打开，则直接切过去并移除栈项；被其他窗口占用或启动失败时会提示并保留栈项。
- **Alt+Shift+P**（`keys.pinTab`）或标签右键菜单可固定/取消固定。固定标签始终位于最左侧分区，紧凑显示并隐藏关闭按钮，取消固定前对 × / Alt+W / 中键点击 / 关闭当前标签给出提示并拒绝关闭。固定或取消固定会把标签放到新分区的边界处。键盘移位（**Alt+Shift+← / →**，`keys.moveTabLeft` / `moveTabRight`）和拖拽排序都不会跨越固定区与普通区。恢复布局时始终把固定标签归到左侧，没有固定数据的旧布局也会兼容。
- 双击标签、按 **Alt+Shift+N**（`keys.renameTab`）或选择右键菜单的 **重命名**，可在顶栏原位编辑标题。**Enter** 保存，**Backspace** 删除，**Ctrl+U** 清空，**Esc** 取消。保存空值会清除自定义名称并恢复自动标题。自定义名称最多 80 个字符，会同时显示在顶栏和侧边栏，自动标题更新不会覆盖它。
- 中键点击标签可关闭该标签；固定标签同上会被拒绝并提示。
- 右键点击标签打开紧凑菜单：**重命名**、**固定/取消固定**、**关闭其他标签**（保留固定标签和当前标签）、**关闭右侧标签**（保留固定标签）、**关闭当前标签**。用 ↑↓ 或 Ctrl+K/J 选择，Enter 执行，Esc 关闭；点击菜单外也会关闭。

### Ctrl+Q 待处理巡检

按 **Ctrl+Q**（`keys.recent`）时，会先检查后台标签是否有待处理状态，没有时才按最近使用顺序轮换。访问优先级为 **! 等待审批 → ◆ 执行失败 → ✉ 收到新消息 → ● 已完成**，同级按最新事件优先。每次跳转时顶栏右侧会短暂显示原因提示，例如 `→ ! 等待审批`，第一次跳转会记住出发标签。所有待处理标签访问完后再次按 Ctrl+Q 会回到出发标签（`↩ 回到原标签`）。手动选择或打开标签会结束这次巡检。选中标签会清除它已锁存的完成/失败/消息标记，实时等待状态则保留到标签自身清除为止。无法启动或被其他窗口占用的标签会在本次巡检中跳过；访问过后又收到新事件的标签可以再次访问。只有一个标签时，Ctrl+Q 改为开关侧边栏。

### 快速切换面板

按 **Alt+P**（`keys.switcher`）打开居中的模糊快切面板；窗口过窄或过矮时自动降级为全宽列表。项目按以下顺序分区：

1. **待处理事件** — 有待处理状态的后台标签，按 `! > ◆ > ✉ > ●` 排序，同级新事件优先。
2. **已打开标签** — 其余打开标签，按顶栏顺序排列。
3. **活跃子会话** — 运行中、等待中或等待输入的子会话，并显示所属父标签序号。
4. **刚关闭标签** — 当前窗口的关闭栈，最近关闭的在前。
5. **历史会话** — 不在打开列表、关闭栈中，也不是活跃子会话的已保存会话。

直接输入即可过滤。匹配为不区分大小写的模糊子序列，搜索标题、自定义名、标签序号（`#2` 或 `2`）、角色以及状态关键词，例如 `waiting`、`approval`、`failed`、`error`、`pinned`、`running`、`done`、`dormant`、`idle`、`closed`、`history`、`fork`、`subsession`，中文同义词也可匹配。用空格分隔的多个词必须同时匹配。**↑ / ↓** 循环选择，**Home / End** 跳到首尾，**PgUp / PgDn** 翻页，**Backspace** 删除最后一个字符，**Ctrl+U** 清空查询。**Enter** 打开所选项：待处理/已打开标签直接切换，子会话在父标签中打开，刚关闭标签按原位置、固定状态和名称恢复，历史会话在新标签中打开或恢复。**Alt+Enter** 不切换，而是以只读方式预览该会话。**Esc** 或再次按快切快捷键关闭面板。

面板打开期间独占所有按键和粘贴事件，输入不会传给 OMP，鼠标也不能穿透点击或滚动其他区域（滚轮用于移动选择）。状态、标题、历史或关闭栈变化时会实时重绘。有过滤条件时，标题栏显示过滤后数量/总数。

### 搜索历史

按 **Alt+F**（备用 **Ctrl+Shift+F**，或自定义的 `keys.find`）会在标签栏下方为当前标签打开紧凑搜索条。输入关键词时实时扫描完整的 4096 行滚动历史和当前屏幕，按纯文本匹配并忽略 ANSI 样式。视口内所有命中都会高亮：当前焦点命中用醒目颜色，其余命中用次级颜色。计数显示当前位置，例如 `3/17`，没有命中时显示 `0/0`。中文等宽字符按显示列对齐。

- **Enter** / **F3** 跳到下一处命中，**Shift+Enter** / **Shift+F3** 跳到上一处，到两端后循环，并自动滚屏使命中行位于清晰可见的位置。
- **Alt+C** 切换大小写敏感，**Alt+R** 切换正则表达式。无效正则会给出简短提示并显示 `0/0`，不会崩溃。
- **Backspace** 删除最后一个字符，**Ctrl+U** 清空关键词，**Esc** 关闭搜索条并保留当前滚动位置与已选中的卡片。
- 当前命中的行位于某张卡片内时——卡片标题行、展开详情的竖线或底栏，或标题下方缩进的输出预览——会自动选中该卡片。此时在搜索条里按 **Ctrl+O** 可直接展开或收起这张卡片并刷新命中索引，阅读位置保持不动；`prevCard` / `nextCard` 键（默认 **Alt+F7** / **Alt+F8**）也与 Shift+Enter / Enter 一样切换到上一处 / 下一处命中。关闭搜索条后仍保留这张卡片的选中状态，可直接按 Ctrl+O 或继续看高亮；再按一次 **Esc** 或开始打字才会清除焦点。有选中卡片且宽度足够时，搜索条会显示简短的 `Ctrl+O 展开` 提示。
- 搜索条打开期间独占所有按键，输入不会传给 OMP。鼠标滚轮仍可滚动内容且不改变当前聚焦的命中，其他鼠标操作仍由搜索条拦截。切换或关闭被搜索的标签会关闭搜索条；调整窗口大小或输出新内容时会重新扫描，不会越界或残留高亮。4096 行历史环满后丢弃旧行时，仍聚焦同一处命中（若该行本身被丢弃则改为其后最近的一处），且不会自动滚屏。

## Project Buddy 与项目记忆

Project Buddy 的配置、主动监控状态和五本记忆账本都保存在 `<sessionDir>/.omp-tabs-buddy/` 下（绝不写入项目 Git 根目录）：

- `buddy.json` — 名称、主动程度（`quiet` / `balanced` / `active`）、暂停状态、`onboarded` 标记与固定 `sessionId`。
- `state.json` — 主动监控游标、决策日志（保留最近 60 条）与恢复检查哈希。
- `memory/{identity,project,decisions,open,later}.md` — 面向用户的连续性账本（`decisions.md` 只追加、不覆盖人类决定）。

Buddy 采用紧凑上下文：系统提示、约 2,400 字符的记忆摘要（最近的项目条目、决定/未决线索以及截断的只读 `MEMORY.md` 视图）和一个小型实时快照，总计不超过 6,000 字符。Buddy 会话名为 `buddy`，只启用精简的只读工具集；主动检查会静默唤醒，没有值得汇报的内容时调用 `buddy_stay_silent`，不产生可见消息、通知或注意力标记。在 `/compact`、自动压缩与后台预压缩时，Buddy 通过 `session.compacting` 使用专属压缩提示词，保留“接着想”、已确认决定/已否决方向、未决问题与已落盘条目索引。

子命令：`/buddy [open|memory|settings|pause|resume|reset|rename <name>|jump <sessionId[#turn]>|delete [--purge]|status]`。

### Buddy 触发器与派活完成回调

在 **设置 → Buddy 触发** 或 `~/.omp/agent/omp-tabs.yml` 的 `triggers:` 下修改。缺少分组时沿用下列默认值；非法值与其他设置错误一样提示，不会破坏运行中的标签。

| 键 | 默认值 | 行为 |
| --- | --- | --- |
| `triggers.hookBack` | `true` | 追踪 Buddy 通过 `message_session` 成功发给主会话目标的任务（`?progress` aside 与 steer），完成时自动送回执。 |
| `triggers.newCommit` | `false` | 在 Buddy 内轮询当前项目仓库的新 commit。 |
| `triggers.schedule` | `false` | 按固定间隔触发 Buddy 扫描。 |
| `triggers.scheduleMinutes` | `60` | 定时扫描间隔，5–1440 分钟。 |
| `triggers.tabCompleted` | `false` | 同一窗口的后台标签完成回合时让 Buddy 做一次轻量检查。 |

**派活完成回调（hook-back）**：Buddy 在追踪的 `message_session` 投递前，在 `~/.omp/agent/cache/omp-tabs-triggers/tasks/`（设置 `$OMP_TABS_TRIGGER_DIR` 时改用它，并遵循 `PI_CODING_AGENT_DIR`）记录任务；关联只用投递正文哈希，不改派活正文和原生 IRC 卡片。接收标签识别原生 `irc:incoming` 消息后，会等待真正开始执行（`agent_start`）并结束回合并（`agent_end` 且 `willContinue=false`），不会在自身空闲或消息刚到尚未开始时误触发。完成、失败、中止或会话关闭时，通过原生 AgentMesh `write` 把一条紧凑回执送回 Buddy，复用现有入站卡片与唤醒通道，不另造通知体系。回执以 `[omp-tabs hook-back]` 开头，包含任务 id、状态、目标稳定标识/名称、模式、结束时间和单行摘要（最多 500 字符）；回执带固定前缀会被识别并忽略，不能再触发下一层回调；只有新的 `message_session` 调用才会创建新任务。任务 30 分钟超时；目标进程消失或目标 `session_shutdown` 会中止任务；回执发送失败或目标消失时，Buddy 会收到一条隐藏的内部唤醒（缺少回执约 5 秒后降级）。关闭 `triggers.hookBack` 后不再追踪新任务，并抑制在途任务的回执。

**新 commit**：Buddy 运行期间，开启 `triggers.newCommit` 后约每 10 秒轮询当前仓库。首次观察只建立静默基线；后续新 commit 合并为一次触发（最多列出 8 条并附剩余数量），支持 detached HEAD 并附带分支名。切回旧分支上的历史提交不会触发；非 git 目录静默降级、不报错。触发按 30 秒节流，节流窗口内待发 commit 会保留到下一次发送。Buddy 关闭时不轮询，重启后重新建立基线，不补发旧提交。

**定时扫描**：`triggers.schedule` 把最近扫描时间保存在 `<sessionDir>/.omp-tabs-buddy/trigger-state.json`。首次开启只建立基线、不会立即触发；重启时若已超过间隔最多补触发一次；关闭后停止扫描，再次开启会重新建立基线。`triggers.scheduleMinutes` 接受 5 到 1440 之间的整数分钟（默认 60），设置页提供 5 到 1440 分钟的预设档位。

**后台标签完成**：启动器知道哪个标签在前台，因此 `triggers.tabCompleted` 使用 `.state` beacon：同一窗口里非当前焦点、非 Buddy 的后台标签出现 `done` 事件时，事件写入 `<sessionDir>/.omp-tabs-buddy/triggers-inbox.jsonl`，并在后台唤醒休眠/已关闭的 Buddy。当前正在看的标签和 Buddy 自身标签不会触发；超过 10 分钟的陈旧事件、重复事件、关闭的触发类型和重复状态序号会被忽略。第一版仅覆盖同一启动器窗口内的标签。

所有触发器决策（触发、因关闭/重复/节流跳过、超时、回执成功/失败、降级唤醒）都会尽力追加到 `<sessionDir>/.omp-tabs-buddy/trigger-log.jsonl`，约 256 KB 时轮转。任务文件一小时后清理；任何失败都会静默降级，不改变现有消息与会话行为。

使用同一会话目录的普通编程标签共享**项目记忆** `<sessionDir>/memory/MEMORY.md`。模型自行判断哪些偏好、纠正、项目决定和外部参考值得留给后续会话。你也可以直接要求模型记住、更正或忘记某件事。记忆规则要求模型遵守只读限制、跳过密钥和临时任务细节，且不能把历史记录当作操作授权。

模型首次保存时才创建索引，更新前先读取最新文件。每个会话启动时，系统去除索引开头的 YAML frontmatter 和文件中的 HTML 注释，再加载前 **200 行或 25 KB**（UTF-8，先到为准）。即使其他标签修改了文件，当前会话的快照也保持不变。同目录下的主题文件按需读取。写入或编辑后若索引超限，模型会收到拆分详情到主题文件的提醒。

## Workflows（动态工作流）

`/workflow [list | help | <名称> [参数]]` 列出并运行 Claude 风格的 workflow JS 脚本，保存位置为项目 `.omp/workflows/`、`.claude/workflows/`，或用户 `~/.omp/workflows/`、`~/.claude/workflows/`（设置 `$CLAUDE_CONFIG_DIR` 时还会查找 `$CLAUDE_CONFIG_DIR/workflows`）。同名脚本项目优先于用户目录。脚本名匹配 `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`。

`workflow` 工具属于 `exec` 审批等级的扩展工具（受 OMP 审批控制），参数支持 `name`、`path`、`script`、JSON 编码的 `args` 和 `timeout`（秒，默认 1800，最大 3600）。它把执行委托给 OMP 的 `eval` 工具，因此需要启用 eval 工具。脚本是拥有 Bun 与文件系统权限的本地可信 JavaScript；静态 import 会被提升到顶部，声明前的 `export` 会被移除，`export const meta` 提供用于列表与标签的 `name`、`description` 与 `phases`。返回结果格式化为文本/JSON，超过 64 KB 会截断。

兼容全局量：`agent(prompt, opts)` 返回子代理文本或经 schema 校验的数据（兼容 `handle.wait()` 与 `globalThis.wait([handle])`）；`parallel(thunks)` 与 `pipeline(items, ...stages)` 将失败项/阶段映射为 `null`（pipeline 会跳过失败项的后续阶段）；`parallelSettled(thunks)` 逐项返回 `{ ok, value }` 或 `{ ok, error }`；`workflowStats()` 返回 `{ total, running, completed, failed, phases, errors }`；另可使用 OMP eval 的 `phase`、`log`、`budget`、`wait` 等辅助函数。`export default` 导出的函数会自动传入 `args` 调用。限制为 16 个并发 agent、1,000 次 `agent()` 调用和 4,096 个 pipeline 项。`opts.model` 接受精确的 `provider/model` 选择器或 `haiku`（映射到内置 `sonic` agent）；`sonnet`/`opus` 使用默认子代理模型，OMP eval 桥不接受角色别名。提供时会转发 `opts.phase`、`opts.schema`/`opts.schemaMode`、`opts.label`、`opts.agent`/`opts.agentType`、`opts.reasoning_effort`（或 `reasoningEffort`/`thinkingLevel`）、`opts.timeout`、`opts.isolated`、`opts.apply`、`opts.merge` 与 `opts.tools`。运行进度通过 `onUpdate`、`renderCall`/`renderResult` 以及 `/workflow` 状态栏实时更新；若 `eval` 自动转后台，会保留结果文件并返回后台任务状态而不误判失败；存在失败项时会在报告末尾附加 `[workflow stats: ...]` 摘要。普通标签默认附加简短的 `<!-- omp-tabs-workflow -->` 编排提示（Ultra/FMTBM 开启时会自动替换）。当前尚无断点续跑缓存。

## Ultra 模式

Ultra 模式是仿照 Claude Code `ultracode` 的会话级编排策略，和思考强度相互独立。扩展通过 `before_agent_start` 在系统提示词末尾附加一段 `# Ultra mode` 指令（不修改 OMP 自带的提示词模板），要求模型对实质任务默认拆解成动态 workflow 与并行子代理，并保留主上下文用于规划、判断和与用户沟通。

- `/ultra [on | off | status]`：无参数切换开关，`on`/`off` 显式设置，`status` 报告当前状态。设置以自定义会话 entry（`omp-tabs-ultra`）记录在当前会话分支上：`/clear`、恢复、分叉都会保留（清空聊天不改变工作模式）；`/new` 后从关闭开始。
- 提示词关键词：在单条用户消息中包含独立的 `ultracode` 词（不区分大小写，反引号内联代码和 fenced 代码块除外）时，只对该条请求注入 Ultra 指令，不改变会话开关。
- 注入内容：先判断任务是否值得编排（琐碎请求直接做）；实质任务优先用 `workflow` 做大规模扇出、多阶段或交叉验证，用 `subsession`（不可用时 `task`）做少量需要对话或长时运行的并行分片；附带 workflow 脚本速查与示例、当前已保存 workflow 列表（最多 20 个）以及用独立代理验证结果的质量要求。
- 状态提示：开启时通过 `ctx.ui.setStatus("ultra", "⚡ Ultra mode")` 在状态栏显示 `⚡ Ultra mode`；子代理不继承该模式。
- 与 `workflow` 工具的关系：Ultra 模式只是提高模型主动使用编排的概率；`workflow` 工具描述本身也写明了适用场景，并且不带 `name`/`script`/`path` 调用时会列出已保存的 workflow。
- 消耗：Ultra 模式会增加 token 与代理调用，日常小改动建议关闭。

## Fuck My Token Budget Mode（beta）

Fuck My Token Budget Mode（FMTBM）是一个故意把编排规模拉满的会话级模式（独立于思考强度），用正经的三阶段多 Agent 编排——正交扇出（Fan-out）、分层归约（Reduce）、对抗验证（Verify）——跑远超普通任务所需的人数规模。

- `/waste [on | off | status]`：无参数切换开关，`on`/`off` 显式设置，`fmtbm` 直接开启，`status` 查看当前状态。以 `omp-tabs-waste` 自定义会话 entry 记录在会话分支上：`/clear`、恢复和分叉都会保留，`/new` 从关闭开始。
- 提示词关键词：单条消息里的独立词 `fmtbm`、`fwtm` 或 `wastemode`（不区分大小写，反引号内联代码和 fenced 代码块除外）仅对该条请求生效，不改变会话开关。
- 行为：附加 `# Fuck My Token Budget Mode（FMTBM，beta）` 指令，要求每个请求（包括简单问答）都在单次 `workflow` 调用里用 `parallelSettled` 走完三阶段：正交切分**扇出**（简单请求至少 8 席，实质任务默认 64 席，或用户指定人数；超过 1,000 人拆成串行波次）、按 `chunkSize = 8` 分层**归约**（让每个席位都进入综合结果），以及独立**验证**小组复核，复用 16 个并发 `agent()` 槽位而不是给每个席位开一个 `subsession`。回复末尾附简洁的**运行回执**（真实 `workflowStats()` 统计、核验后的答案、显著异议或未决项）。
- 状态提示：`ctx.ui.setStatus("waste", "💸 Fuck My Token Budget Mode")`；子代理不继承。日常工作请保持关闭。

## 终端转发

OMP Tabs 自己绘制画面，OMP 发给终端的控制信息默认不会传出去。需要时逐项打开。

| 名称 | 可选值 | 打开后 |
| --- | --- | --- |
| `title` | `on` `off` | 终端窗口标题跟随当前标签，退出时恢复 |
| `notify` | `active` `all` `off` | 转发响铃和桌面通知。`active` 只转发当前标签，`all` 包括后台标签 |
| `progress` | `on` `off` | 在任务栏或终端标签上显示进度。还需在 OMP 的 `/settings` 里打开 Native Terminal Progress |
| `clipboard` | `on` `off` | 允许当前标签通过终端写入剪贴板（OSC 52），主要用于 SSH。程序始终不能读取剪贴板 |
| `cursor` | `on` `off` | 使用 OMP 设置的光标形状，例如 Vim 模式 |

实际效果取决于终端是否支持。`notify` 会和 OMP Tabs 自带的提示音同时响，不需要提示音时可设置 `OMP_TABS_SOUND=off`。图片协议不能转发，因为图片固定在屏幕某个位置，滚动或切换标签后会错位。

## 管理员命令

给每个对话配上 [README](../README.zh-CN.md) 里介绍的管理员工具，支持 Windows 和 Linux，默认关闭。以普通权限运行的交互式终端不受这个设置影响。

| `mode` | 效果 |
| --- | --- |
| `off` | 不提供管理员工具，终端只能以普通权限打开 |
| `ask` | 每个需要管理员权限的请求都弹出对话框（Linux 上显示在标签页里），等你选择允许、本次对话全部允许或拒绝 |
| `bypass` | 不询问直接运行。只剩对话第一次提权时系统自己的提示：Windows 是 UAC，Linux 是 sudo 密码 |

改动在重启启动器后生效。重复的管理员设置或配置错误会让 OMP Tabs 关闭管理员工具，其他有效快捷键仍会保留。

`/admin` 打开状态菜单，`/admin status` 只查看状态，`/admin revoke` 撤销本对话授权、关闭其管理员终端（普通终端保留），并恢复询问。撤销不修改文件，不影响其他标签页。新对话按启动时的配置运行。

在 Windows 上，在 OMP Tabs 之外用 `omp-tabs admin-mcp` 启动的服务也会从这个文件读取 `bypass`，其他值一律询问。`admin-mcp` 后面的 `--mode=ask` 或 `--mode=bypass` 优先于文件。

`omp-tabs elevate` 用来以管理员身份运行桌面自动化驱动这类 MCP 服务，它也遵循这个设置：`off` 时拒绝启动，`ask` 时启动前询问一次。

## 启动器诊断

启动器卡顿追踪默认关闭，关闭时不读时钟也不写文件。启动前设置 `OMP_TABS_TRACE=1` 会把超过阈值的分段以 JSON 行写入系统临时目录（Windows 为 `%TEMP%`）的 `omp-tabs-trace-<pid>.log`，也可把 `OMP_TABS_TRACE` 直接设为自定义文件路径；设为 `0`、`off`、`false` 或 `no` 保持关闭。

只有超过阈值才记录：`OMP_TABS_TRACE_MS` 可修改默认的 100 毫秒阈值。字段包括 `event` 的入队等待与 `handleEventBatch` 耗时、`paint` 耗时、终端帧间隔与反应时间（`frame`）、`relay`、每 120 毫秒的 `poll` 块及其中的 `pollPanel` 耗时、迟到的 25 毫秒 `tick`，以及两秒无数据时的 `stall` 快照。`stall` 的 `scope:"main-loop"` 表示启动器自身主循环停止推进；`scope:"input"` 给出最近 PTY 数据、事件和帧的年龄；若 `frame` 写入很快但画面仍不更新，则更可能是终端未刷新。日志约 1 MiB 轮转到 `.old`。

## 键盘支持

Windows 上所有按键完整传给 OMP，Shift+Enter 和 Ctrl+J 都是换行。

Linux 和 macOS 上，Shift+Enter 需要终端支持 kitty 键盘协议或 xterm 的 modifyOtherKeys。不支持的终端无法区分它和回车，请用 Ctrl+J 换行。
