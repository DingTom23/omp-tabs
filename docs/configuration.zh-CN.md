# OMP Tabs 设置

[English](configuration.md) · [返回 README](../README.zh-CN.md)

按 **Alt+Shift+S**、点击侧边栏底部的 **设置**，或输入 `/tabs settings`。**Alt+S** 留给 OMP 折叠旁注和 `/btw`。设置页里按 **Tab** 切换分组，**↑↓** 选择，**←→** 调整，**Backspace** 恢复当前项的默认值，**Esc** 返回。也可以直接点分组和数值两侧的箭头。

在快捷键分组中按 **Enter** 或点击一行，再按新快捷键，可以替换第一个绑定。其他绑定保留。**Del** 清空这一项，**Esc** 取消录入。与启动器已有按键冲突时会提示重选。

语音输入分组里，用 **←→** 调整选项，按 **Enter** 修改语音快捷键，或开始下载模型、打开术语词典编辑器和麦克风测试。词典编辑器里按 **n** 新增、**Enter** 编辑、**Del** 删除、**Esc** 返回；改动立即保存。

改动自动保存到下面的用户配置文件。没有这个文件时使用默认值，第一次改动时创建。

| 系统 | 位置 |
| --- | --- |
| Windows | `%USERPROFILE%\.omp\agent\omp-tabs.yml` |
| Linux、macOS | `~/.omp/agent/omp-tabs.yml` |

它和 OMP 自己的 `keybindings.yml` 在同一个目录，升级 OMP Tabs 不会覆盖它。设置了 `PI_CODING_AGENT_DIR` 时改从那个目录读取。也可以用 `OMP_TABS_CONFIG` 指定完整路径。启动器旁边的同名 `omp-tabs.yml` 是程序自带的 OMP 配置，不要改它。

滚动、外观、提示音和快捷键在当前窗口即时生效。其他窗口约一秒后读取新配置。手动编辑时，热更新遇到错误会在顶栏提示并保留上次有效设置。终端转发和管理员模式仍需手动改文件并重启启动器。

## 全部设置和默认值

只需要写想改的几行。

```yaml
keys:
  newTab: [Alt+T, Alt+Shift+T, Ctrl+Shift+T]
  closeTab: [Alt+W, Alt+Shift+W]
  recent: Ctrl+Q
  prevTab: [Alt+Left, "Alt+,"]
  nextTab: [Alt+Right, Alt+.]
  sidebar: [Alt+B, Alt+Shift+B]
  jump: Alt
  pageUp: PageUp
  pageDown: PageDown
  bottom: Ctrl+End
  find: Ctrl+Shift+F
  settings: Alt+Shift+S

scroll:
  wheel: 3
  detail: 3
  page: full

sound:
  chimes: on
  after: 5

voice:
  enabled: off
  key: Alt+X
  trigger: both
  model: whisper-large-v3-turbo
  language: zh
  preview: on
  autoSend: off
  dictionary: {}

appearance:
  motion: subtle
  liveGroup: auto
  outputPreview: 2
  highlightFailures: true
  detailRows: auto
  sidebarWidth: auto

forward:
  title: off
  notify: off
  progress: off
  clipboard: off
  cursor: off

admin:
  mode: off
```

## 滚动、布局和声音

- `scroll.wheel` 控制对话、侧边栏和拖选时每格滚轮移动的行数，范围 1 到 20。
- `scroll.detail` 单独控制展开详情的滚轮速度，范围 1 到 20。设为 `off` 时，滚轮始终滚动对话，详情仍能用翻页键和页脚按钮翻动。滚到详情边界后继续同向滚动，也会转到对话。
- `scroll.page` 设为 `full` 时对话翻页保留两行重叠，`half` 每次翻半屏。
- `appearance.detailRows` 默认 `auto`，随窗口高度调整。也可以设置 3 到 40 行，窗口放不下时会缩短。命令摘要单独显示。
- `appearance.sidebarWidth` 默认 `auto`，也可以设置 20 到 80 列。并排显示时至少给对话留 40 列，窗口窄于 82 列时侧边栏全屏显示。
- `sound.chimes` 可选 `on` 或 `off`。`sound.after` 设置最短回合时长，范围 0 到 600 秒，设为 0 时短回合也会响。环境变量 `OMP_TABS_SOUND=off` 或 `PI_NOTIFICATIONS=off` 优先。

## 语音输入

语音输入始终在本机处理：录音在来源标签的 OMP 扩展里完成，交给 OMP 的本地语音 worker，不会回退到云端。它不修改 OMP 自己的 `stt`、`modelRoles.dictation` 或 `keybindings.yml`；扩展为每次录音、下载使用独立客户端并在结束后释放，让共享 worker 可以正常空闲退出。需要导出 `@oh-my-pi/pi-coding-agent/stt` 和 `AudioCapture` 的 OMP 版本（已用 OMP 19.8.14 验证）。

- `voice.enabled` 默认 `off`。关闭时不占用按键，也不会打开麦克风。
- `voice.key` 默认 `Alt+X`，必须带 Alt、Ctrl 或 Super。与快捷键冲突时会被拒绝；语音关闭时快捷键可以使用该键，但之后启用语音会校验失败，需要先改掉其中一个。
- `voice.trigger` 可选 `both`（默认）、`tap` 或 `hold`。`both` 下约 350 毫秒内松开保持切换式录音，按得更久则松开结束。按住说话需要按键释放事件（Windows 控制台会提供）；没有释放事件的终端自动回退为短按切换。
- `voice.model` 可选 `whisper-large-v3-turbo`（默认，约 727 MiB，99 种语言）、`whisper-small`（约 190 MB）或 `whisper-base`（约 60 MB）。不会自动下载模型；语音页显示缓存状态、路径、实际磁盘占用、下载进度和取消。推理设备跟随 OMP 的本地模型设置，需要时会回退到 CPU。
- `voice.language` 可选 `zh`（默认）、`auto` 或 `en`。短句里指定语言通常比自动检测更稳定。
- `voice.preview` 默认 `on`，录音时在输入框上方显示波形、已确认文本和变暗的未确认预览。
- `voice.autoSend` 默认 `off`。识别结果只插入主会话输入框或绑定的子会话草稿；打开后也只在目标视图仍在前台时提交，否则保留草稿。目标在开始录音时固定，切换标签或视图不会改变投递位置。
- `voice.dictionary` 把识别文本按固定规则替换。它是识别后的确定性文本替换，不经过模型改写，也不影响声学热词。匹配不区分 ASCII 大小写，连续空白按一个空格处理，长词优先，只替换一次，不会对替换结果再次套用规则。替换为 `""` 可删除该短语。编辑器保留 YAML 映射里的顺序。

```yaml
voice:
  enabled: on
  dictionary:
    OMP 塔布斯: omp-tabs
    M C P: MCP
    Git Hub: GitHub
```

**Esc** 取消正在进行的采集或关闭错误提示，不改动草稿。语音页里的**麦克风测试**录制约五秒，同时显示原始识别和词典处理后的结果，不会写入任何输入框。错误使用稳定状态码，例如 `model_missing`、`mic_unavailable`、`mic_denied`、`worker_unavailable`、`no_speech`、`session_changed`、`unsupported_host` 和 `decode_failed`。

## 动效和命令组

- `motion` 默认 `subtle`，保留状态圆点和工作星号的动效。`full` 在真彩色终端里加上逐字流光，`off` 关闭 OMP Tabs 的动效。OMP 自身的减少动态效果设置优先。
- `liveGroup` 选 `auto` 自动展开最新命令组，选 `collapsed` 保持折叠，仍可手动展开。
- `outputPreview` 设置每条命令最多预览的输出行数，范围 0 到 8。设为 0 后，点开详情仍能看到输出。
- `highlightFailures` 设为 `false` 时，命令输出中的报错行不再标红。失败状态和计数仍然显示。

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
| `recent` | 切到上一个使用的标签 | 排队下一条消息、批准工具。OMP 里也可以用 Ctrl+Enter |
| `prevTab`、`nextTab` | 切到左边或右边的标签 | 按词移动光标。OMP 里也可以用 Ctrl+← / → |
| `sidebar` | 开关侧边栏 | 向左移动一个词 |
| `settings` | 开关 OMP Tabs 设置页 | |
| `jump` | 配合数字键 1 到 9 直接切换。只写修饰键 | |
| `pageUp`、`pageDown` | 翻动对话历史或多页详情 | 在输入框里翻页 |
| `bottom` | 从历史回到最新输出 | 只在翻看历史时占用 |
| `find` | 搜索当前标签的滚动历史与屏幕 | 默认不占用（OMP 默认没有绑定 Ctrl+Shift+F）。搜索条打开时独占所有按键 |

打开 `/model`、`/tree` 这类全屏页面时，**Alt+← / → 和 Alt+B** 自动交给 OMP。

按键写法和 `keybindings.yml` 相同，不分大小写。修饰键有 `Ctrl`、`Alt`、`Shift`、`Super`，其他键名有 `Left`、`Right`、`Up`、`Down`、`Home`、`End`、`PageUp`、`PageDown`、`Insert`、`Delete`、`F1` 到 `F12`。会打出文字的键必须带 Ctrl、Alt 或 Super。Ctrl+C 不能改。

### 搜索历史

按 **Ctrl+Shift+F**（或自定义的 `keys.find`）会在标签栏下方为当前标签打开紧凑搜索条。输入关键词时实时扫描完整的 4096 行滚动历史和当前屏幕，按纯文本匹配并忽略 ANSI 样式。视口内所有命中都会高亮：当前焦点命中用醒目颜色，其余命中用次级颜色。计数显示当前位置，例如 `3/17`，没有命中时显示 `0/0`。中文等宽字符按显示列对齐。

- **Enter** / **F3** 跳到下一处命中，**Shift+Enter** / **Shift+F3** 跳到上一处，到两端后循环，并自动滚屏使命中行位于清晰可见的位置。
- **Alt+C** 切换大小写敏感，**Alt+R** 切换正则表达式。无效正则会给出简短提示并显示 `0/0`，不会崩溃。
- **Backspace** 删除最后一个字符，**Ctrl+U** 清空关键词，**Esc** 关闭搜索条并保留当前滚动位置。
- 搜索条打开期间独占所有按键，输入不会传给 OMP。鼠标滚轮仍可滚动内容且不改变当前聚焦的命中，其他鼠标操作仍由搜索条拦截。切换或关闭被搜索的标签会关闭搜索条；调整窗口大小或输出新内容时会重新扫描，不会越界或残留高亮。4096 行历史环满后丢弃旧行时，仍聚焦同一处命中（若该行本身被丢弃则改为其后最近的一处），且不会自动滚屏。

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

## 键盘支持

Windows 上所有按键完整传给 OMP，Shift+Enter 和 Ctrl+J 都是换行。

Linux 和 macOS 上，Shift+Enter 需要终端支持 kitty 键盘协议或 xterm 的 modifyOtherKeys。不支持的终端无法区分它和回车，请用 Ctrl+J 换行。
