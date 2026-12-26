# OMP Tabs 设置

[English](configuration.md) · [返回 README](../README.zh-CN.md)

按 **Alt+Shift+S**、点击侧边栏底部的 **设置**，或输入 `/tabs settings`。**Alt+S** 留给 OMP 折叠旁注和 `/btw`。设置页里按 **Tab** 切换分组，**↑↓** 选择，**←→** 调整，**Backspace** 恢复当前项的默认值，**Esc** 返回。也可以直接点分组和数值两侧的箭头。

在快捷键分组中按 **Enter** 或点击一行，再按新快捷键，可以替换第一个绑定。其他绑定保留。**Del** 清空这一项，**Esc** 取消录入。与启动器已有按键冲突时会提示重选。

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
  settings: Alt+Shift+S

scroll:
  wheel: 3
  detail: 3
  page: full

sound:
  chimes: on
  after: 5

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

打开 `/model`、`/tree` 这类全屏页面时，**Alt+← / → 和 Alt+B** 自动交给 OMP。

按键写法和 `keybindings.yml` 相同，不分大小写。修饰键有 `Ctrl`、`Alt`、`Shift`、`Super`，其他键名有 `Left`、`Right`、`Up`、`Down`、`Home`、`End`、`PageUp`、`PageDown`、`Insert`、`Delete`、`F1` 到 `F12`。会打出文字的键必须带 Ctrl、Alt 或 Super。Ctrl+C 不能改。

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
