<div align="center">

<a href="https://github.com/DingTom23/omp-tabs/releases/latest">
  <img src="docs/assets/hero-banner.png" alt="OMP Tabs — Oh My Pi 多标签 AI 终端工作台" width="100%" />
</a>

<h1>OMP Tabs</h1>

<p>
  <strong>面向 <a href="https://github.com/can1357/oh-my-pi">Oh My Pi</a> 的多标签 AI 工作台与终端编排器</strong>
</p>

<p>
  在同一个终端里并行运行多达 15 个 OMP 会话——无底色块折叠命令卡片、Claude Code 风格沉底输入框、<br />
  Project Buddy 常驻搭档、子会话树、动态工作流，还有零闪烁像素看板娘 <strong>栞（Shiori）</strong>。
</p>

<p>
  <a href="https://github.com/DingTom23/omp-tabs/releases/latest"><img src="https://img.shields.io/github/v/release/DingTom23/omp-tabs?style=flat-square&color=F5D682&labelColor=181D29" alt="最新版本" /></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux%20%7C%20macOS-96B284?style=flat-square&labelColor=181D29" alt="支持平台" />
  <img src="https://img.shields.io/badge/Go-1.26%2B-68AEFF?style=flat-square&labelColor=181D29" alt="Go 1.26+" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-C24E5E?style=flat-square&labelColor=181D29" alt="MIT 协议" /></a>
</p>

<p>
  <a href="README.md">English</a> &nbsp;·&nbsp;
  <strong>简体中文</strong> &nbsp;·&nbsp;
  <a href="https://github.com/DingTom23/omp-tabs/releases/latest">下载发布包</a> &nbsp;·&nbsp;
  <a href="#快速上手">快速上手</a> &nbsp;·&nbsp;
  <a href="docs/configuration.zh-CN.md">配置文档</a>
</p>

</div>

---

## 核心亮点

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>多标签并行工作台</h3>
      <p>
        单终端支持多达 <strong>15 个独立 OMP 会话</strong>，进程、草稿与 4,096 行历史完全隔离。自适应顶栏、<strong>七态语义信标</strong>、后台智能预热、全局模糊快切（<code>Alt+P</code>）与紧急事件直达（<code>Ctrl+Q</code>）。
      </p>
    </td>
    <td width="50%" valign="top">
      <h3>无底色折叠卡片 &amp; 沉底输入框</h3>
      <p>
        连续工具调用自动折叠，悬停亮起左侧 <code>▎</code> 提示条，运行态圆点呼吸计时，<code>read</code> / <code>edit</code> / <code>write</code> / <code>MCP</code> 内联展示差异与参数。短对话下输入框同样<strong>固定锚定在视口最底部</strong>。
      </p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>栞（Shiori）零闪烁透明看板娘</h3>
      <p>
        内置 Go 原生透明精灵合成器：空标签展示推眼镜反光 + 8 帧微风拂发动态欢迎台；对话中切为 16×7 <strong>Mini Shiori</strong> 在输入框屋顶巡逻，支持<strong>鼠标悬停自动闪避</strong>与<strong>纯净底层文本复制</strong>。
      </p>
    </td>
    <td width="50%" valign="top">
      <h3>Project Buddy 与项目记忆</h3>
      <p>
        每个项目可固定一个只读 <code>◇ Buddy</code> 搭档标签，维护五本可编辑 Markdown 账本、跨会话检索、持久 <code>#1</code> 标签引用、后台派活新建标签与<strong>派活完成自动回调</strong>。
      </p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>子会话、动态工作流与 Ultra 模式</h3>
      <p>
        在当前标签内并行派发具名<strong>子会话</strong>（<code>Alt+J</code>），在递进式<strong>会话树</strong>中管理分叉与子会话，通过原生 <strong>AgentMesh IRC</strong> 互通，支持 Claude 风格 <code>/workflow</code> 脚本与 <code>/ultra</code> 编排。
      </p>
    </td>
    <td width="50%" valign="top">
      <h3>交互式终端与安全提权</h3>
      <p>
        内置交互伪终端（<code>shell_open/send/query/watch/resize</code>），支持具名按键、bracketed paste、正则异步监听与 <code>screen</code> 全屏快照；支持 Windows UAC / Linux <code>sudo</code> 按对话审批与审计日志。
      </p>
    </td>
  </tr>
</table>

---

## 实时工作台预览

<div align="center">
  <img src="docs/assets/workspace-live.gif" alt="OMP Tabs 实时工作台：无底色折叠命令组、呼吸状态点、沉底输入框与屋顶巡逻的 Mini Shiori" width="100%" />
  <br />
  <sub>
    自适应多标签顶栏 · 无底色块折叠命令组（<code>#1 ▸</code> / <code>#2 ▾</code>）· 合并进度栏 · 沉底输入框 · 任务完成自动撒星庆祝的 Mini Shiori
  </sub>
</div>

> **七态语义信标**在顶栏、溢出计数与侧边栏完全同步（按紧急程度优先）：<br />
> **!** 等待审批或输入（琥珀）· **◆** 后台失败（红）· **✉** 未读 IRC 消息（紫）· **◉** 工作中（蓝）· **●** 后台已完成（绿）· **○ / ◌** 休眠 / 预热中（暗）· **·** 空闲（暗）

---

## 认识 栞（Shiori）

<div align="center">
  <img src="docs/assets/shiori-welcome.gif" alt="Shiori 欢迎台入场动画：推眼镜、三帧镜片反光与八帧微风拂发呼吸循环" width="100%" />
  <br />
  <sub>
    <code>/shiori auto</code> —— 推眼镜 + 3 帧镜片反光入场，衔接 8 帧微风拂发呼吸循环，稳稳立在沉底 Prompt 输入框上方
  </sub>
</div>

随时通过 **`/shiori`**（兼容 `/girl`）静默切换形态，或在启动前设置 `OMP_TABS_GIRL`：

| 命令 | 效果 |
| --- | --- |
| `/shiori auto` | **默认** —— 空标签展示动态欢迎台，开始对话后无缝切换为 Mini Shiori |
| `/shiori mini` | 16×7 像素 Mini Shiori：输入框屋顶散步、翻页看书、打字凑近偷看、完成撒星庆祝 |
| `/shiori welcome` | 保持欢迎大立绘模式 |
| `/shiori replay` | 重播 Shiori 入场演出 |
| `/shiori icon` | 打开静态中号立绘覆盖层 |
| `/shiori off` | 隐藏 Shiori（也可启动前设 `OMP_TABS_GIRL=off`） |

> **零打扰设计**：鼠标悬停到 Mini Shiori 身上时会自动让开不挡视线；拖选复制永远只复制底层纯终端文字，无精灵字符污染；自动遵循 `appearance.motion: off`。

---

## 多代理编排与会话树

<div align="center">
  <img src="docs/assets/subsessions-tree.png" alt="项目侧边栏递进会话树、Project Buddy AgentMesh IRC 回执与内联子会话列表" width="100%" />
  <br />
  <sub>
    递进式会话树侧边栏（<code>Alt+B</code>）· <code>◇ Buddy</code> 与 AgentMesh IRC 回调卡片 · 内联子会话条（<code>Alt+J</code>）· <code>#1</code> 持久标签引用
  </sub>
</div>

```mermaid
flowchart LR
  Launcher["OMP Tabs Go 启动器<br/>多 PTY · 沉底输入框 · Shiori · 折叠渲染"]
  Buddy["◇ Project Buddy<br/>五本 Markdown 账本 · 只读常驻"]
  Tab1["Tab #1 · 普通编程会话<br/>项目记忆 · /workflow · /ultra"]
  Sub1["子会话 #s1<br/>独立 OMP 上下文"]
  Sub2["子会话 #s2<br/>并行任务 Worker"]
  Mesh(("AgentMesh IRC<br/>message_session"))
  Admin["交互式终端与提权<br/>shell_* · admin_run · 审计日志"]

  Launcher --> Buddy
  Launcher --> Tab1
  Tab1 --> Sub1
  Tab1 --> Sub2
  Buddy <--> Mesh
  Tab1 <--> Mesh
  Sub1 <--> Mesh
  Sub2 <--> Mesh
  Tab1 --> Admin
```

---

## 快速上手

先安装并配置 [Oh My Pi 独立版](https://github.com/can1357/oh-my-pi/releases)，确认 `omp`（Windows 下为 `omp.exe`）可以单独启动（集成测试基线为 OMP 19.8.14）。到 [Releases](https://github.com/DingTom23/omp-tabs/releases/latest) 下载对应压缩包并**完整解压**，保留启动器同级目录下的 `.ts`、`.yml` 与 `sounds/`。

| 系统 | x86-64 | ARM64 |
| --- | --- | --- |
| **Windows** | `omp-tabs-v1.17.0-windows-amd64.zip` | — |
| **Linux** | `omp-tabs-v1.17.0-linux-amd64.tar.gz` | `omp-tabs-v1.17.0-linux-arm64.tar.gz` |
| **macOS** | `omp-tabs-v1.17.0-darwin-amd64.tar.gz` | `omp-tabs-v1.17.0-darwin-arm64.tar.gz` |

**Windows（PowerShell）** —— 解压到 `$HOME\Tools\omp-tabs` 后，在任意项目目录运行：

```powershell
& "$HOME\Tools\omp-tabs\omp-tabs.exe"
```

**Linux 与 macOS** —— 解压并加入 `PATH` 后，进入项目目录执行 `omp-tabs`：

```sh
mkdir -p "$HOME/.local/opt"
tar -xzf omp-tabs-v1.17.0-linux-amd64.tar.gz -C "$HOME/.local/opt"
export PATH="$HOME/.local/opt/omp-tabs:$PATH"
omp-tabs --version
```

<details>
<summary>平台说明、OMP 查找顺序与卸载方式</summary>

- **OMP 查找顺序**：环境变量 `OMP_TABS_OMP` 绝对路径 → 启动器同目录 `omp` → `PATH`。无需修改 shell 配置文件。
- **macOS**：剪贴板使用 `pbcopy`，提示音使用 `afplay`；若终端把 Option 当作特殊字符，建议设为 Meta 以使用 Alt 快捷键。
- **Linux**：Wayland 使用 `wl-copy`、X11 使用 `xclip`/`xsel`，提示音使用 `pw-play`/`paplay`/`aplay`（均可选）。SSH 无桌面环境可用本地终端选区复制并配合 `tmux` 持久运行。
- **卸载**：退出所有标签后直接删除解压目录即可，不会影响 OMP 本体与你的个人配置。

</details>

---

## 常用快捷键

| 快捷键 / 命令 | 效果 |
| --- | --- |
| **`Alt+T`** 或 **`+`** | 在当前项目目录新建标签（普通标签上限 15 个） |
| **`Alt+P`** | 打开全局模糊快切面板（待处理事件 / 已打开 / 子会话 / 刚关闭 / 历史） |
| **`Ctrl+Q`** | 优先跳往需要处理的后台标签（`!` → `◆` → `✉` → `●`），无待办时轮换最近标签 |
| **`Alt+B`** 或 **`/tabs`** | 开关递进式会话树与提示词侧边栏 |
| **`Alt+J`** | 切入运行中或等待审批的子会话（`Esc` 返回主会话） |
| **`Alt+F`** / **`Ctrl+Shift+F`** | 搜索当前标签历史与屏幕（`Enter` / `F3` 跳转，`Alt+C` 大小写，`Alt+R` 正则） |
| **`Ctrl+O`** / **`Alt+F7, F8`** | 切换选中卡片详情 / 在可折叠命令卡间跳转 |
| **`Alt+Shift+S`** | 打开设置（滚轮速度、动效、音效、快捷键、Buddy 触发器、项目 MCP） |
| **`/buddy`** / **`/workflow`** / **`/ultra`** | 打开 Project Buddy · 运行动态工作流 · 开关 Ultra 编排模式 |
| **`/shiori [auto\|mini\|off]`** | 静默切换 Shiori 看板娘形态 |

<details>
<summary><strong>完整键盘、鼠标与斜杠命令速查表（30+ 项）</strong></summary>

| 操作 | 效果 |
| --- | --- |
| **+** 或 **Alt+T** | 新建标签（普通标签满 15 个时替换当前/最久未用非固定标签，有任务或草稿会先确认） |
| **Alt+Shift+S** / **/tabs settings** | 调整滚轮速度、详情行数、侧边栏宽度、动效、声音、快捷键、触发器与项目 MCP（自动保存） |
| **/pmcp** | 打开 **设置 → 项目 MCP**（写入 `.omp/config.yml` 的 `disabledExtensions: [mcp:<name>]`），亦支持 `list` / `off` / `on` / `only` / `reset` |
| **/workflow** | 列出或运行 `.omp/workflows/`、`.claude/workflows/`、`~/.omp/workflows/`、`~/.claude/workflows/` 中的动态 JS 工作流 |
| **/ultra [on\|off\|status]** | 开关会话级 Ultra 编排策略（`/clear`、恢复与分叉均保留） |
| **/waste [on\|off\|status]** | 开关 Fuck My Token Budget Mode（beta）：大规模三阶段扇出/归约/验证 `workflow` 模式（`/waste fmtbm` 开启；`/clear`、恢复与分叉均保留） |
| **/buddy [...]** | 打开或管理常驻 `◇ Buddy`（`open`、`memory`、`settings`、`mcp`、`pause`、`resume`、`reset`、`rename`、`jump`、`delete`、`status`） |
| **/session move \| promote** | 调整会话树父子层级（侧边栏 **M**）或把受管子会话提升为顶级标签（侧边栏 **P**） |
| **/irc** / **/watches** / **/admin** | 打开全屏 AgentMesh IRC 阅读器 · 终端监控阅读器 · 管理员授权与撤销菜单 |
| **/prompt inspect** | 本地检查系统提示词覆盖、角色注入、差异与 token 估算（`diff` / `final` / `base` / `preview`） |
| **Ctrl+Q** | 优先跳往待处理后台标签，处理完回原标签；无待办时轮换最近标签 |
| **Alt+P** | 全局模糊快切（`Enter` 打开、`Alt+Enter` 只读预览、`Esc` 关闭） |
| **Alt+Shift+R** | 恢复最近关闭的标签（最多 20 个），还原位置、固定状态与自定义名 |
| **Alt+Shift+P** | 固定或取消固定当前标签（固定标签靠左紧凑显示且防误关） |
| 双击标签 / **Alt+Shift+N** | 顶栏原位重命名（`Enter` 保存、清空恢复自动标题、`Esc` 取消、`Ctrl+U` 清空） |
| **Alt+Shift+← / →** 或拖动标签 | 在固定区或普通区内调整标签顺序 |
| 点击标签 / **Alt+1…9** / **Alt+←, →** | 切换标签且后台任务不中断（顶栏滚轮同样支持切换） |
| **×** / **Alt+W** / 中键点击 | 关闭非固定标签（有草稿或任务时 4.5 秒内再点确认） |
| 右键点击标签 | 菜单：重命名、固定/取消固定、关闭其他、关闭右侧、关闭当前 |
| 左键拖选，再右键 / **Ctrl+C** | 复制纯文本（无选区时 `Ctrl+C` 交给 OMP；拖到上下沿自动滚动；`PgUp`/`PgDn` 跨页扩展选区） |
| 详情中的 **复制** | 一次复制所有页，自动去除边框与软折行 |
| **Alt+F**（`Ctrl+Shift+F`） | 搜索滚动历史与屏幕（`Enter`/`Shift+Enter`/`F3` 跳转，`Alt+C` 大小写，`Alt+R` 正则，`Esc` 保留滚动位置） |
| **Alt+J** | 切入运行中/等待中子会话；再次按下切往下一个 |
| **Alt+F7** / **Alt+F8** | 选中上一张 / 下一张可折叠卡片（`Alt+↑` 保留给 OMP 取回排队消息） |
| **Esc** / **Ctrl+End** | 取消选区或回到底部最新输出（空闲连按两次 Esc 交给 OMP 回退） |
| **PgUp / PgDn** / 鼠标滚轮 | 翻动当前聚焦的多页详情、侧边栏或正文 |
| **Shift+Enter** 或 **Ctrl+J** | 在输入框内换行 |
| **/exit** | 退出当前 OMP 会话，关掉最后一个标签后返回终端 |

以上标签快捷键均可在[配置文档](docs/configuration.zh-CN.md)中自定义或交还 OMP；打开 `/model`、`/tree` 等全屏页面时，`Alt+←/→` 与 `Alt+B` 自动归 OMP 使用。

</details>

---

## 专题文档

完整技术手册与进阶说明（中英双语同步维护）：

| 文档 | 内容概览 |
| --- | --- |
| [**核心功能、提示词与偏好设置**](docs/features.zh-CN.md) | 折叠命令卡与动效、Shiori 透明合成器、会话恢复与自适应预热、只读查看器、角色与系统提示词覆盖、环境变量与边界 |
| [**Project Buddy、工作流与子会话**](docs/buddy-and-workflows.zh-CN.md) | `◇ Buddy` 五本账本与触发器、`#1` 标签引用、项目记忆、`/workflow` 脚本 API、`/ultra` 与 `/waste` 模式、子会话、AgentMesh IRC 与会话树 |
| [**交互式终端与管理员命令**](docs/terminals-and-admin.zh-CN.md) | `shell_open/send/query/watch/resize`、`screen` 快照、`shell-mcp`、Windows UAC 与 Linux `sudo` 按对话提权、`elevate` 与审计日志 |
| [**配置参考手册**](docs/configuration.zh-CN.md) | `~/.omp/agent/omp-tabs.yml` 完整选项——动效、音效、顶栏布局、快捷键、终端转发、输入法回车保护、排队策略与触发器 |

---

## 构建与测试

<details>
<summary>源码结构、全量测试、打包脚本与性能基准（Go 1.26.2+ &amp; Bun）</summary>

Go 启动器与伪终端测试位于 `cmd/omp-tabs/`，复用模块位于 `internal/`，TypeScript 扩展与单元测试位于 `extension/`。

```sh
go mod verify
go vet ./...
go test ./...
bun test ./extension/tests
```

**Linux / macOS 打包与集成测试：**

```sh
./scripts/package.sh
./scripts/integration.sh "$(command -v omp)" "dist/omp-tabs-v1.17.0-$(go env GOOS)-$(go env GOARCH).tar.gz"
```

**Windows 打包与集成测试（PowerShell 7，可选加 `-Race` 开启竞态检测）：**

```powershell
./scripts/package.ps1
./scripts/integration.ps1 -Omp (Get-Command omp.exe).Source
```

- **绘制器性能基准**：`bun scripts/benchmark-look.ts`（覆盖 1 / 5 / 10 标签与 `full` / `subtle` / `off` 动效）。
- **重新合成提示音**：`python scripts/compose.py`（依赖 NumPy 与 SciPy）。
- **重新渲染 README 视觉素材**：`python scripts/render-readme-assets.py`（依赖 Pillow，直接读取内置 Shiori 像素资产渲染）。

</details>

## 致谢与协议

自适应标签布局参考并移植了 [OpenCode 的标签模型](https://github.com/anomalyco/opencode/blob/v2.6.6/packages/tui/src/context/session-tabs-model.ts)（见 [layout.go](cmd/omp-tabs/layout.go)、[MIT 协议](licenses/LICENSE-OpenCode.txt) 与 [第三方声明](licenses/THIRD_PARTY_NOTICES.txt)）。Oh My Pi 需单独安装。本项目以 [MIT 协议](LICENSE)开源。
