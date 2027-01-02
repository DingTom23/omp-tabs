# 交互式终端与管理员命令

[English](terminals-and-admin.md) · [返回首页](../README.zh-CN.md) · [配置文档](configuration.zh-CN.md)

支持 **Windows 与 Linux**（macOS 暂未支持）。

---

## 交互式终端（`shell_*`）

每个对话内置交互式伪终端，用于运行需要来回输入的程序（Python REPL、SSH、调试器、TUI 菜单或交互 shell）。一次性命令请用 `bash` 工具；长期服务（dev server、watcher）请用 `bash` 命名服务配合 `o2ctl services`、`proc://` 与 `wait`。

### 工具一览

- **`shell_open`**：打开终端并返回短编号（`T1`、`T2`…）与首屏输出。普通非管理员终端支持传入 `spool_file` 新建剥离 ANSI、带 1-based 行号的持久化日志文件（已有文件拒绝写入），在 `shell_close` 后保留。
- **`shell_send`**：输入并等待提示符、匹配模式、输出静默或超时后返回增量输出；同时支持：
  - `keys`：发送具名按键（`Down`、`Tab`、`Esc`、`Shift+Tab`、`Ctrl+O` 等）操作交互菜单与弹窗。
  - `paste`：通过 bracketed paste 原样粘贴多行文本，避免逐行误提交。
- **`shell_read`**：只拉取后续增量输出，不发送输入。
- **`shell_resize`**：调整终端列数和行数，让 TUI 程序按可读尺寸排版。
- **`shell_query`**：不阻塞终端、不消费 `shell_read` 增量的流检索（4,096 行内存环 + 128 MiB 磁盘落盘），支持 `tail`、`slice`、`search`（Go 正则、可选 `exclude` 与 `context`）、`stats`，以及按需全量视图 **`screen`**（返回当前渲染整屏、尺寸、光标位置与 alt-screen 状态）。
- **`shell_watch`**：挂载异步触发器（`add`、`list`、`remove`、`clear`），匹配 Go 正则与/或 `on_exit`，支持 `once`（默认）与 `continuous`（`cooldown_ms` 突发聚合）及 `context_before`/`context_after`。`wake: "turn"`（默认）异步唤醒对话并生成紧凑事件卡；`wake: "passive"` 仅记录并显示于监控栏。配合 `/watches`、`/watches hide`、`/watches show`、`/watches clear` 管理。
- **`shell_close`**：结束终端及其启动的全部进程。

普通终端以当前用户权限运行，无需配置、不弹审批，随对话结束而清理。在 OMP Tabs 之外，可通过 **`omp-tabs shell-mcp`** 将同一套工具暴露给任意 MCP 客户端。

---

## 管理员命令

agent 无法给自己所在终端提权（Windows `Start-Process -Verb RunAs` 看不到输出；Linux `sudo` 无法交互输密码）。OMP Tabs 为每个对话提供专属提权工具：**`admin_run`** 与 `admin: true` 打开的终端（Linux 上以 `root` 运行）。

在[配置](configuration.zh-CN.md#管理员命令)（`~/.omp/agent/omp-tabs.yml`）中开启：

```yaml
admin:
  mode: ask      # 或 bypass；默认 off
```

### 斜杠命令

- `/admin`：查看当前授权模式、连接和管理员终端数量；活跃时提供撤销选项（默认焦点「返回」）。
- `/admin status`：只查状态，不启动辅助进程、不请求提权。
- `/admin revoke`：结束本对话及子代理的提权辅助进程并关闭其管理员终端（保留普通终端与聊天记录），即使配置为 `bypass`，本对话下次管理员请求仍会再次询问。已完成的系统操作不可撤销。

---

## Windows 行为

- **`admin_run`**：关闭 stdin 执行单条命令（默认超时 120 秒，最长 1 小时），结束、取消或超时时清理同一 Windows Job 中全部子进程；Job 建立失败拒绝启动，清理无法确认时报错。持久进程请用 `shell_open`（`admin: true`）。
- **安全路径与 Shell 解析**：只在 `PATH` 查找程序（不查工作目录，本地脚本需写 `.\`）；pwsh 仅取 Program Files 或 Microsoft Store 中的 PowerShell 7，否则回退 Windows PowerShell。管理员工具运行期间 `omp-tabs.exe` 不可改名或替换。
- **按对话审批**：首次管理员请求拉起专属提权辅助进程（触发系统 UAC）。`ask` 模式下分别对命令、新建管理员终端和向其输入（含 `Ctrl+C`）弹窗，提供「允许」「本次对话全部允许」「拒绝」（默认焦点），10 分钟无响应或内容无法完整展示时拒绝。
- **生命周期**：切标签保留连接；关标签、`/new`、`/resume`、`/fork`、回退与 `/clear` 丢弃连接、终端与临时授权；子代理结束即关通道。
- **审计日志**：将时间、请求 ID、操作类型、决定与结果写入 `%ProgramData%\omp-tabs\admin-audit.log`（绝不记录命令、输入正文、标题、终端 ID 或工作目录）。决定写入失败阻止执行，结果写入失败附带警告。
- **独立 MCP（`omp-tabs admin-mcp`）**：供外部 MCP 客户端复用（无会话级授权，`ask` 下读取和关闭终端亦需确认）；OMP Tabs 内已内置，勿重复注册。
- **提权 stdio 桌面自动化（`omp-tabs elevate`）**：以管理员身份运行并转发 stdio 自动化服务，可直接写进 `mcp.json`：

```json
"cua-driver": {
  "command": "C:\\path\\to\\omp-tabs.exe",
  "args": ["elevate", "--", "C:\\path\\to\\cua-driver.exe", "mcp"]
}
```

需开启 `admin.mode` 为 `ask` / `bypass`，或在 `--` 前指定 `--mode=ask` / `--mode=bypass`。`ask` 模式下仅启动前弹一次确认（注意：提权 UI 自动化服务也能点击审批框，启用后 `ask` 不再能隔离对应对话）。运行于 Windows Job 中并随客户端退出。

---

## Linux 行为

- **标签内 `sudo` 与审批**：首次管理员请求通过 `sudo` 启动辅助进程，密码输入与 `ask` 审批渲染在标签下半区（**↑ / ↓** 选择，**Enter** 确认，**Esc** 拒绝，默认**拒绝**）。弹窗初现片刻按键仍送往对话防误批；长命令需滚到末尾才可允许，控制字符转义明示；后台请求仅标 **!** 不抢焦点。
- **纯净 root 环境**：默认 `bash`（可指定 `sh`/`zsh`），不加载启动文件，PATH 仅含系统目录并跳过非 root 可写目录，环境变量仅保留语言和时区。
- **进程清理**：每条命令或终端独占 cgroup，结束时连同脱离终端的子进程一并清理（systemd 服务除外）；无 cgroup 环境下按会话、父进程和环境标记匹配。
- **私有副本与审计**：辅助进程从当前 `omp-tabs` 私有副本运行并随对话/窗口退出；审计日志位于 `/var/log/omp-tabs/admin-audit.log`。
- **使用前提**：账户需有 sudo 权限（以 root 启动跳过密码但仍遵循 `ask`）；窗口过小或被全屏侧边栏遮挡时暂停密码输入。外部 `omp-tabs admin-mcp` 仅开普通终端；`omp-tabs elevate` 仅支持 Windows。Linux 审批用于防 agent 越界，不防同账户恶意进程。
