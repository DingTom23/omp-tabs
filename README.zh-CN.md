# OMP Tabs

[English](README.md) · [下载 Windows · Linux · macOS](https://github.com/DingTom23/omp-tabs/releases/latest) · [MIT 协议](LICENSE)

在同一个终端里开多个 [Oh My Pi](https://github.com/can1357/oh-my-pi) 会话。每个标签都有独立的 OMP 进程和输入草稿。一个标签跑测试，另一个标签可以接着对话。后台有进展时，顶栏会亮起蓝点。

```text
  ● 构建检查      ×    2 New session       ×    + New session

  ▸ 3 条命令  #1   读取 2 · 终端 1

  ▾ 2 条命令  #2   1 条失败  终端
    ▸ #2.1  ✓ bash  go version
    ▾ #2.2  × bash  go test ./...
      ╭─ Shell  ·  1.3 s
      │ $ go test ./...
      │ FAIL  example.test/parser
      ╰─ #2.2  ✗ 失败
```

先点 **命令组** 看列表，再点 **某一行** 单独查看命令、输出、耗时和执行状态。再次点击该行即可收起。单条命令可直接点开。长输出可以在详情框中滚动，也可以点击底部的 **上页 / 下页**。在详情框外滚动仍然翻看整个对话。按 **Ctrl+O** 切换 OMP 原生详情。

停在底部时，点开任何命令组或命令，它上面的对话都会像收到新输出一样整体上移，被点的那一行到达顶端就不再上移。在底部收起后，对话整体下移回去。上翻查看历史时，被点的那一行停在原位，内容向下展开。展开的内容超出屏幕底部时，视图只上移到刚好能看全为止。

停在底部时，输入框固定在最后一行，进度和后台任务紧挨在它上面。OMP 收起内容后留下的空行，会用更早的对话从上方补满。滚轮到最新内容就停住。命令详情和侧边栏仍可独立滚动。

**PgUp / PgDn** 会翻动最后点开的多页详情。也可以点击已展开的正文，选择要翻的那一张。收起详情或点击详情外的正文，按键就恢复为翻看对话。侧边栏获得键盘焦点时，这两个键会翻动会话列表。

**read** 先显示当时读到的文件片段，有行号时保留原始行号。**edit** 优先显示已记录的差异，删除行为红色，新增行为绿色。没有差异记录时尝试用修改前后的快照对照。参数排在后面。摘要、截断或非文本结果以当时保存的内容为准，不会重新打开文件。

**write** 在折叠时显示新建或覆盖的增删行数。展开后，红色的 **−** 标出原行号和删除内容，绿色的 **+** 标出新行号和新增内容。页脚按折行后的显示行分页。历史会话也能使用 OMP 保存的变更日志和快照。记录不全、校验失败或无法对应到本次写入时，卡片会注明没有差异记录，只显示写入内容。失败时会标明写入请求。

**MCP** 一行显示服务名、工具名和参数数量。点开后逐项列出 OMP 记录的参数，嵌套对象按层级缩进，数组带下标。返回结果或错误单独显示。如果原始名称不可用，卡片保留注册名。展开前请留意，参数里可能包含敏感值。

操作按发起顺序排列。**bash** 和 **eval** 返回的文件变更紧跟在产生它们的命令下面，点开对应的 **write** 或 **edit** 就能看详情。组尾文件操作完成后，再发起的命令另起一组。OMP 标出重试、首个 token 过慢或中途静默的那条回复也会另起一组，让 OMP 的提示横幅留在前后两组命令之间。同一条回复里的调用按发起顺序留在组内，先完成的命令不会排到前面，其中的文件操作先完成也不会把后面的调用分出去。

正文、提问和审批仍然分开显示。展开不会重新执行工具。只展示 OMP 记录的文件变更，截断的写入会注明是预览。特别长的内容在约 100 万字符或 3 万行处截断，保留原生详情入口。

**通知和执行记录** 以 `#N1`、`#N2` 独立编号。规则命中、待办提醒、Todo 更新、后台结果、技能和延迟诊断默认只占一行。点击查看详情，长内容可以翻页和复制。普通扩展消息和 Hook 消息去掉外框，保留正文。等待回答、权限审批和运行中的子代理保留原生操作。这里只改变显示，规则仍会生效。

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
tar -xzf omp-tabs-v1.9.1-linux-amd64.tar.gz -C "$HOME/.local/opt"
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
| 点击 + 或 Alt+T | 在启动时的项目目录创建新标签 |
| **Ctrl+Q** | 切到上一个使用的会话，连续按可按最近使用顺序轮换。只有一个标签时切换项目侧边栏 |
| **Alt+B**、点击顶栏右侧的 **[Alt+B]** 或输入 **/tabs** | 开关项目侧边栏。打开后用 ↑ / ↓ 和回车选择，也可以直接点击 |
| 点击标签或 Alt+1 到 Alt+9 | 切换会话，后台继续运行 |
| Alt+← / → 或在顶栏滚轮 | 上一个或下一个标签 |
| 拖动标签 | 调整可见标签顺序 |
| 点击 × 或按 Alt+W | 关闭指定标签或当前标签。有草稿或任务时，4.5 秒内再点一次才关闭 |
| 左键拖选，再按右键或 Ctrl+C | 复制选中的纯文本。没选中时 Ctrl+C 仍交给 OMP |
| 按住左键拖到正文上沿或下沿 | 停留片刻自动滚动。拖选时也可用滚轮跨屏 |
| 选中后按 PgUp / PgDn | 跨页移动选区末端，反向翻页可缩回选区 |
| 多页详情中的 **复制全部** | 一次复制所有页的文字，去掉卡片边框和自动折行。**复制预览** 表示只能复制已有片段 |
| 选中时按 Esc | 取消选区，恢复实时画面 |
| 点 **有新动态 · ↓ 回到底部**，或按 Esc、Ctrl+End | 从滚动历史回到最新输出。空闲时连按两下 Esc 会回到最新输出并交给 OMP 打开回退；已在底部时 Esc 直接交给 OMP |
| PgUp / PgDn | 翻动当前多页详情、侧边栏或对话历史 |
| 鼠标滚轮 | 滚动指针所在的详情、侧边栏或正文 |
| Shift+Enter 或 Ctrl+J | 在输入框里换行 |
| /exit | 退出当前会话，最后一个标签关掉后返回终端 |

以上标签快捷键都可以改，也可以还给 OMP，见[设置文档](docs/configuration.zh-CN.md)。打开 `/model`、`/tree` 这类全屏页面时，Alt+← / → 和 Alt+B 归 OMP 使用。

**◉** 工作中 · **!** 等你回答 · **●** 后台有新进展。拖选时会暂时固定当前标签的终端内容和滚动历史，后台仍然运行。弹窗接管鼠标时，按住 Shift 拖选可使用 Windows Terminal 的原生选择。复制多页详情时，参数、命令和结果可能包含敏感信息。

## 重新打开项目

在**同一个目录**重新启动，顶栏会恢复上次打开的标签、排列顺序、选中的会话和侧边栏开关。先启动当前标签，其他恢复的标签点到时才启动。切走已经启动的标签，它们会继续运行。主动点 ×、按 Alt+W 或输入 /exit 关掉的标签会从布局中移除，已保存的对话仍然可以在历史里找到。OMP 崩溃、被结束或没能启动的标签会留在布局里，点到时重新启动。没有标签还在运行时，窗口带着错误退出，下次启动先打开另一个标签。

侧边栏顶部的 **全部** 统计当前目录的历史会话和本窗口的标签，同一会话只算一次。**已打开** 只显示本窗口顶栏上的会话，右侧的 `#1`、`#2` 对应标签位置。点击各项或在侧边栏获得焦点时按 ← / → 切换。关掉一个已保存的会话标签后，仍能在“全部”中找到它。

点击 **+** 新建，点击 **↕** 切换按标题或时间排序，滚轮翻看列表，点击底部提示刷新。窄窗口会暂时全屏显示列表，选中后回到对话。OMP 自带的 **/tree** 仍用于浏览当前会话里的分支。

布局文件只记录格式版本、按顺序排列的会话编号、当前会话编号和侧边栏开关。同一目录的不同窗口各自占用一个位置。聊天正文由 OMP 原本的存储机制管理。启动器用 `--session-id` 打开会话，不使用会接着执行未完成任务的 `--restore`。被删除或尚未保存内容的会话可能重新打开为空白标签。首次使用时无法推断旧版关闭前开过哪些标签。

Windows 默认保存在 `%LOCALAPPDATA%\omp-tabs\workspaces`，Linux 默认在 `~/.local/state/omp-tabs/workspaces`，macOS 默认在 `~/Library/Application Support/omp-tabs/workspaces`。Linux 和 macOS 也可用绝对路径 `XDG_STATE_HOME` 指定状态根目录。

## 提示词和角色

侧边栏第三栏 **提示词** 按文件所在的文件夹分类列出提示词模板和角色。把 Markdown 文件放到 `prompts/<分类>/<名字>.md` 或 `roles/<分类>/<名字>.md`，放在 `~/.omp/agent` 下对所有项目生效，放在项目的 `.omp` 文件夹下只对这个项目生效。直接放在 `prompts` 或 `roles` 里的文件归到 **未分类**。点击底部提示重新读取。

- **提示词**（`/`）：OMP 自带的提示词模板。选中后在输入框已有文字前面加上 `/名字`，已经输入的内容就成了它的参数，再选另一个会替换掉。发送时由 OMP 展开模板。Windows 上 OMP 会把子文件夹带进模板名，比如 `/审查\check`。
- **角色**（`◆`）：文件内容会加到角色标签所开对话每次请求的系统提示词里。选中后打开一个新标签。角色记录在这段对话里，重启、恢复布局或从历史重新打开都还在。改了文件，下一次请求就生效。在这个标签里 `/new` 开的新对话不带角色。可选的 frontmatter 能设置 `name`、`description` 和 `model`，新标签会用这个模型启动。子代理仍用各自的提示词。侧边栏会在标签标题前显示它的角色。角色文件的写法和下面的系统提示词覆盖相同，第一个标题之前的文字加在 `# Role: 名字` 下面。

OMP 和启动器之间只传名字、文件夹、描述和模型，不传提示词或角色的正文。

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
- 主会话的实时计数显示本轮耗时和输出 token 数。思考、正文和工具调用参数跨请求累积，不计入提示词、历史、工具返回值和其他代理。请求进行中显示本地估算和模型回报中较大的一个，正常结束后以模型回报的用量为准，**≈** 表示本地估算，费用以服务商为准。开始新一轮、压缩上下文或重试时重新计数。
- 首次收到输出前只显示等待时间。收到输出后，连续 8 秒没有新数据会显示等待时长，工具执行期间除外。上翻历史时，若有模型输出或工具状态变化，底部会显示返回提示。动画和计时变化不会触发提示。

- 已发送的消息左侧有一条主题色细线。短消息只占一行，多行消息的底色跟随最长一行，保留段落间距。启动前设置 `$env:OMP_TABS_MESSAGES = 'classic'` 可使用 OMP 原来的全宽样式。
- OMP 隐藏详细思考时，`Thinking` 和实时进度显示在同一行。`Steering` 和 `After yield` 队列紧跟在下方，保留消息顺序和编辑提示。按 **Alt+↑** 取回最后一条待发消息。正文或命令输出仍会隔开两行状态。进度文字保留高亮，空间不足时自动缩短。纯 `Working…` 会省略。
- 运行前设置 `$env:OMP_TABS_SOUND = 'off'` 可静音。也支持 `PI_NOTIFICATIONS=off`。完成、等待输入和失败各有一段 [WAV 音效](sounds)。短于五秒的任务保持安静，手动中断不响完成音。
- `$env:OMP_TABS_LANG = 'zh'` 或 `'en'` 控制命令组和启动器提示的语言，默认跟随 系统语言。模型语言不受影响。
- [omp-tabs.yml](https://github.com/DingTom23/omp-tabs/blob/main/extension/omp-tabs.yml) 只在多标签会话内生效。默认使用行内布局，开启 OMP 的对话显示扩展。启动器不写入人格、模型或 PowerShell 配置。

## 交互式终端和管理员命令（Windows）

每个对话都有交互式终端，用来运行要等输入或一直运行的程序，比如 python、ssh、调试器或 shell。`shell_open` 打开一个终端，返回它的编号和第一屏输出。`shell_send` 往里输入，等程序停在提示符、出现指定内容、输出静下来或超时后，返回这期间的新输出。`shell_read` 不输入，只取后来的输出。`shell_close` 结束终端和它启动的所有进程。终端以你的普通权限运行，不需要设置，也不弹框，和 agent 自己的 shell 命令一样。对话结束时终端随之结束。在 OMP Tabs 之外，任何 MCP 客户端都可以通过 `omp-tabs shell-mcp` 使用同一套工具。

agent 没法给自己所在的终端提权，用 `Start-Process -Verb RunAs` 又会另开一个窗口，输出它看不到。OMP Tabs 可以给每个对话配一套自己的管理员工具：`admin_run`，以及 `admin` 设为 true 打开的终端。在[设置](docs/configuration.zh-CN.md)里打开：

```yaml
admin:
  mode: ask      # 或 bypass；默认 off
```

输入 `/admin` 查看当前对话的授权状态、连接和终端数。有连接或可撤销的授权时，菜单还提供撤销选项，默认选中「返回」。

- `/admin status` 只查看状态，不启动辅助进程，也不请求提权。
- `/admin revoke` 结束本对话及其子代理的提权辅助进程，关闭它们的管理员终端，普通终端和聊天记录都保留。即使配置为 `bypass`，本次对话（包括子代理）下次的管理员请求也会询问。其他标签页和配置文件保持原样。已经完成的系统操作无法撤销。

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

## 使用边界

不同标签共享项目文件、模型账户和 OMP 用户设置。请避免同时改同一文件。每个标签保留 4096 行终端滚动历史。直接关闭整个终端会结束该组进程，不会逐个确认。已保存的会话可以通过 OMP 恢复，未发送的草稿和运行中的任务无法在进程退出后恢复。

折叠针对主会话的连续工具调用。窗口标题、通知、进度、OSC 52 剪贴板写入和光标形状默认不传给终端，可以在[设置](docs/configuration.zh-CN.md)里打开。图片协议无法透传。需要原生终端功能或其他 CLI 参数时，可直接用 `omp`（Windows 下用 `omp.exe`）。

## 构建和测试

Go 启动器和伪终端测试在 `cmd/omp-tabs/`，扩展及其单元测试在 `extension/`。以下命令使用 Go 1.26.2 或更新版本。Bun 仅用于扩展测试。集成测试要有独立版 OMP，它使用临时用户目录和本地模拟接口，不会发送真实模型请求。带竞态检测的测试还需 C 编译器。

```sh
go mod verify
go vet ./...
go test ./...
bun test ./extension/tests
```

Linux 和 macOS 使用以下命令打包并测试刚生成的压缩包。

```sh
./scripts/package.sh
./scripts/integration.sh "$(command -v omp)" "dist/omp-tabs-v1.9.1-$(go env GOOS)-$(go env GOARCH).tar.gz"
```

Windows 使用 PowerShell 7。可选加 `-Race` 开启竞态检测。

```powershell
./scripts/package.ps1
./scripts/integration.ps1 -Omp (Get-Command omp.exe).Source
```

若要重新合成音效，安装 NumPy 和 SciPy 后运行 `python scripts/compose.py`。

## 致谢

[layout.go](https://github.com/DingTom23/omp-tabs/blob/main/cmd/omp-tabs/layout.go) 移植了 [OpenCode 的标签宽度算法](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/context/session-tabs-model.ts)。详见 [OpenCode MIT 声明](https://github.com/DingTom23/omp-tabs/blob/main/licenses/LICENSE-OpenCode.txt) 和 [第三方许可](https://github.com/DingTom23/omp-tabs/blob/main/licenses/THIRD_PARTY_NOTICES.txt)。Oh My Pi 需独立安装。
