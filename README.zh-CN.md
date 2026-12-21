# OMP Tabs

[English](README.md) · [Windows x64 下载](https://github.com/DingTom23/omp-tabs/releases/latest) · [MIT 协议](LICENSE)

在同一个 Windows 终端里开多个 [Oh My Pi](https://github.com/can1357/oh-my-pi) 会话。每个标签都有独立的 `omp.exe` 进程和输入草稿。一个标签跑测试，另一个标签可以接着对话。后台有进展时，顶栏会亮起蓝点。

```text
  ● 构建检查      ×    2 New session       ×    + New session

  ▸ 3 条命令  #1   读取 2 · 终端 1

  ▾ 2 条命令  #2   1 条失败  终端
    ▸ #2.1  ✓ bash  go version
    ▾ #2.2  × bash  go test ./...
      ╭─ Shell  ·  1.3 s
      │ $ go test ./...
      │ ── 输出
      │ FAIL  example.test/parser
      ╰─ #2.2  ✗ 失败
```

先点 **命令组** 看列表，再点 **某一行** 单独查看命令、输出、耗时和执行状态。再次点击该行即可收起。单条命令可直接点开。长输出可以在详情框中滚动，也可以点击底部的 **上页 / 下页**。在详情框外滚动仍然翻看整个对话。按 **Ctrl+O** 切换 OMP 原生详情。

**PgUp / PgDn** 会翻动最后点开的多页详情。也可以点击已展开的正文，选择要翻的那一张。收起详情或点击详情外的正文，按键就恢复为翻看对话。侧边栏获得键盘焦点时，这两个键会翻动会话列表。

**read** 先显示当时读到的文件片段，有行号时保留原始行号。**edit** 优先显示已记录的差异，删除行为红色，新增行为绿色。没有差异记录时尝试用修改前后的快照对照。参数排在后面。摘要、截断或非文本结果以当时保存的内容为准，不会重新打开文件。

文件写入、编辑和命令可以在同一组里，正文、提问和审批仍然分开显示。读取的是 OMP 已经记录的结果，展开不会重新执行。特别长的内容在约 100 万字符或 3 万行处截断，保留原生详情入口。

## 安装

在 Windows x64、Windows Terminal、PowerShell 7 和独立版 **Oh My Pi 19.8.6** 上测试。其他 OMP 版本的扩展接口可能不同。

1. 安装并配置 [Oh My Pi 独立版](https://github.com/can1357/oh-my-pi/releases)，确认 `omp.exe` 可以运行。
2. 从 [Releases](https://github.com/DingTom23/omp-tabs/releases/latest) 下载 Windows x64 压缩包，完整解压，保留两个 TypeScript 文件、YAML 和音效文件夹。
3. 进入项目目录，运行解压后的启动器。如果解压到用户目录下的 Tools，可以这样启动。

```powershell
& "$HOME\Tools\omp-tabs\omp-tabs.exe"
```

程序按顺序查找 `OMP_TABS_OMP` 指定的绝对路径、启动器旁的 `omp.exe` 和 PATH 里的 `omp.exe`。需要指定路径时，在当前 PowerShell 里设置环境变量。

```powershell
$env:OMP_TABS_OMP = 'C:\Tools\omp\omp.exe'
```

无需管理员权限、额外运行时或修改 PowerShell 配置。卸载时先退出会话，移除解压出来的启动器文件即可。请保留自己的 OMP 程序和配置。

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
| 选中时按 Esc | 取消选区，恢复实时画面 |
| PgUp / PgDn | 翻动当前多页详情、侧边栏或对话历史 |
| 鼠标滚轮 | 滚动指针所在的详情、侧边栏或正文 |
| /exit | 退出当前会话，最后一个标签关掉后返回终端 |

**◉** 工作中 · **!** 等你回答 · **●** 后台有新进展。拖选时暂时定住当前画面，后台仍然运行。弹窗接管鼠标时，按住 Shift 拖选可使用 Windows Terminal 的原生选择。

## 重新打开项目

在**同一个目录**重新启动，顶栏会恢复上次打开的标签、排列顺序、选中的会话和侧边栏开关。先启动当前标签，其他恢复的标签点到时才启动。切走已经启动的标签，它们会继续运行。主动点 ×、按 Alt+W 或输入 /exit 关掉的标签会从布局中移除，已保存的对话仍然可以在历史里找到。

侧边栏顶部的 **全部** 统计当前目录的历史会话和本窗口的标签，同一会话只算一次。**已打开** 只显示本窗口顶栏上的会话，右侧的 `#1`、`#2` 对应标签位置。点击两项或在侧边栏获得焦点时按 ← / → 切换。关掉一个已保存的会话标签后，仍能在“全部”中找到它。

点击 **+** 新建，点击 **↕** 切换按标题或时间排序，滚轮翻看列表，点击底部提示刷新。窄窗口会暂时全屏显示列表，选中后回到对话。OMP 自带的 **/tree** 仍用于浏览当前会话里的分支。

布局保存在 `%LOCALAPPDATA%\omp-tabs\workspaces`，只记录格式版本、按顺序排列的会话编号、当前会话编号和侧边栏开关。同一目录的不同窗口各自占用一个位置。聊天正文由 OMP 原本的存储机制管理。启动器用 `--session-id` 打开会话，不使用会接着执行未完成任务的 `--restore`。被删除或尚未保存内容的会话可能重新打开为空白标签。首次使用时无法推断旧版关闭前开过哪些标签。

## 设置

- OMP 隐藏详细思考时，实时的 `Thinking` 和紧跟其后的工作说明会合成一行。进度文字保留高亮，空间不足时自动缩短。纯 `Working…` 会省略。此项仅作用于多标签终端的显示。
- 运行前设置 `$env:OMP_TABS_SOUND = 'off'` 可静音。也支持 `PI_NOTIFICATIONS=off`。完成、等待输入和失败各有一段 [WAV 音效](sounds)。短于五秒的任务保持安静，手动中断不响完成音。
- `$env:OMP_TABS_LANG = 'zh'` 或 `'en'` 控制命令组和启动器提示的语言，默认跟随 Windows 界面语言。模型语言不受影响。
- [omp-tabs.yml](omp-tabs.yml) 只在多标签会话内生效。默认使用行内布局，开启 OMP 的对话显示扩展。启动器不写入人格、模型或 PowerShell 配置。

## 使用边界

不同标签共享项目文件、模型账户和 OMP 用户设置。请避免同时改同一文件。每个标签保留 4096 行终端滚动历史。直接关闭整个终端会结束该组进程，不会逐个确认。已保存的会话可以通过 OMP 恢复，未发送的草稿和运行中的任务无法在进程退出后恢复。

折叠针对主会话的连续工具调用。启动器不完整透传图片协议、OSC 52 剪贴板写入及部分增强键盘协议。需要原生终端功能或其他 CLI 参数时，可直接用 `omp.exe`。

## 构建和测试

Windows x64、Go 1.26.2 或更高版本、PowerShell 7。扩展单元测试需要 Bun。

```powershell
go mod verify
go vet ./...
go test ./...
bun test
./scripts/package.ps1
./scripts/integration.ps1 -Omp (Get-Command omp.exe).Source
```

集成测试使用真实 ConPTY、临时用户目录和回环地址上的模拟模型，复制和声音事件写到临时测试文件。安装兼容的 C 编译器后可以追加 `-Race` 开启竞态检测。若要重新合成音效，安装 NumPy 和 SciPy 后运行 `python compose.py`。

[layout.go](layout.go) 移植了 [OpenCode 的标签宽度算法](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/context/session-tabs-model.ts)。详见 [OpenCode MIT 声明](LICENSE-OpenCode.txt) 和 [第三方许可](THIRD_PARTY_NOTICES.txt)。Oh My Pi 需独立安装。
