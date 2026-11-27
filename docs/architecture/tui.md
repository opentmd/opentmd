# TUI 终端界面

## 概述

TUI 位于 `internal/tui/`，基于 [Bubble Tea](https://github.com/charmbracelet/bubbletea) 框架实现，提供终端交互界面。支持 Linux、macOS 以及 Windows（CMD.exe、PowerShell、Windows Terminal）。

## 技术栈

| 组件 | 用途 |
|------|------|
| `bubbletea` | TUI 框架 (Elm 架构) |
| `bubbles` | 组件库 (viewport, textarea, spinner) |
| `lipgloss` | 样式渲染 |
| `lipgloss/x/ansi` | ANSI 处理 |
| `go-runewidth` | 中日韩字符宽度 |

## 界面结构

```
┌─────────────────────────────────────────────────────┐
│   ___  ____  _____  _   _    _____ __  __ ____      │  ← ASCII 艺术 Logo
│  / _ \|  _ \| ____|| \ | |  |_   _||  \/  ||  _ \  │     (终端宽度≥50列时显示)
│ ...                                                  │
│  ◆ OpenTMD  0.1.0  ·  MIT                           │
│  ∙ deepseek/deepseek-chat  · ~/my-project            │
│  描述任务… (/help /provider /login)                  │
│                                                     │
│  ┌─────────────────────────────────────────────────┐ │
│  │  user >  你好                                   │ │  ← Viewport (滚动消息区)
│  │  assistant >  你好！我能帮你做什么？             │ │
│  └─────────────────────────────────────────────────┘ │
│  ────────────────────────────────────────────────── │
│  ❯ 输入框...                                        │  ← 输入区
│  ────────────────────────────────────────────────── │
│  deepseek/deepseek-chat · ~/my-project   Ctrl+Y 复制│  ← 状态栏
└─────────────────────────────────────────────────────┘
```

启用 `--dangerously-skip-permissions` 时，状态栏左侧显示红色徽章：

```
 ⚠ BYPASS  deepseek/...  · ~/my-project          ⠋ 流式输出
```

## 核心文件

| 文件 | 职责 |
|------|------|
| `tui.go` | Model 定义、Update 循环、Run() 入口 |
| `render.go` | 状态栏、输入区、欢迎屏渲染 |
| `wrap.go` | 消息渲染、文本换行、权限审批弹窗 |
| `theme.go` | 主题色 (dark/light)、样式集合 |
| `symbols.go` | 平台自适应符号（Unicode / ASCII 回退） |
| `terminal.go` | 终端能力检测 (`Capabilities`) |
| `terminal_windows.go` | Windows 控制台初始化（仅 Windows 编译） |
| `console_windows.go` | UTF-8 代码页 + VT 处理开关（init() 自动执行） |
| `screen.go` | 备用屏幕策略 (`useAltScreen`) |
| `keys.go` | 快捷键处理与文档 |
| `clipboard.go` | 多后端剪贴板（wl-copy/xclip/OSC52/atotto） |
| `slash.go` | 斜杠命令表、补全菜单、别名 |
| `commands_extra.go` | 二级命令（mode/toolbox/spec/plugin/import/team/schedule/worktree/webui/…） |
| `modal.go` | Provider / Session / 文本输入等模态框 |
| `autonomy.go` | `/goal` `/loop` `/diff` `/review` 状态机 |
| `autorun.go` | 审批策略与 `/auto-run` |
| `ask.go` | `ask_user` 工具弹窗 |
| `bg.go` | 后台 session 切换 |
| `history.go` / `mention.go` | 输入历史 / `@` 文件补全 |
| `markdown.go` | 流式 Markdown 渲染 |
| `trust.go` | 工作区信任提示 |

## 核心组件

### Model (tui.go)

Bubble Tea Model，管理：

| 字段 | 说明 |
|------|------|
| `agent` | Agent 实例引用 |
| `viewport` | 消息视口 (滚动) |
| `input` | 输入框 (textarea) |
| `messages` | 显示消息列表 |
| `spinnerFrame` | 动画帧计数 |
| `busy` / `chatCancel` | 当前回合状态与取消 |
| `autoRun` / `auto` | 自动审批 / `/goal` `/loop` 状态 |
| `approvalCh` / `approvalPending` | 审批关联 ID 通道与当前请求 |
| `modalKind` / `modalItems` | 模态框状态 |
| `inputHistory` / `fileIndex` | 输入历史 / `@` 文件索引 |
| `webSrv` / `webURL` | `/webui` 启动的 daemon |
| `sched` / `followup` | 定时任务与回合后自动发送 |

### 消息类型

TUI 内部通过 `tea.Msg` 传递异步事件：

| 消息 | 说明 |
|------|------|
| `chunkMsg` | 流式输出 chunk |
| `statusMsg` | 工具状态更新 |
| `doneMsg` | 流式输出完成 |
| `approvalMsg` | 权限审批请求（携带 `approval_id`） |
| `lspConnectMsg` | LSP 连接事件 |
| `qualityMsg` / `compactDoneMsg` | 质量检查 / 压缩结果 |
| `loopTickMsg` | `/loop` 定时触发（按 `gen` 失效旧 tick） |
| `noticeMsg` | 二级命令的异步提示 |

### 命令与异步任务

- 主命令在 `handleSlash` 的 switch 中；二级命令由 `handleExtraSlash` 先分发（`commands_extra.go`）
- 任何 `tea.Cmd` 都不得阻塞 Bubble Tea 循环：Agent 回合在独立 goroutine 中运行，经 `program.Send` 回传 `chunkMsg/statusMsg/doneMsg`
- 忙碌时普通输入走 `Agent.Steer`；斜杠命令要求先取消
- 新增命令需同步：`slashCommands`、`handleSlash` / `handleExtraSlash`、`/help` 文本、`docs/user-guide/commands.md`

## ASCII 艺术 Logo

进入 TUI 且无消息时，欢迎屏居中显示 "OPEN TMD" ASCII 艺术 Logo（使用 figlet standard 字体风格，纯 ASCII 字符），在所有平台均可渲染：

```
  ___  ____  _____  _   _    _____ __  __ ____
 / _ \|  _ \| ____|| \ | |  |_   _||  \/  ||  _ \
| | | || |_) |  _|  |  \| |    | | | |\/| || | | |
| |_| ||  __/| |___ | |\  |    | | | |  | || |_| |
 \___/ |_|   |_____|_| \_|    |_| |_|  |_||____/
```

终端宽度不足 50 列时退化为紧凑模式（仅显示 `◆ OpenTMD`）。

## 平台自适应符号 (symbols.go)

```go
type termSymbols struct {
    Spinner  []string   // 动画帧
    Prompt   string     // 输入提示符
    Bullet   string     // 列表项
    Diamond  string     // 品牌图标
    // ... 更多
}
```

| 场景 | 符号示例 |
|------|---------|
| Unicode 终端（Linux/macOS/Windows Terminal） | `❯ ` `∙ ` `◆ ` `⠋⠙⠹…` |
| ASCII 终端（Windows CMD.exe 经典模式等） | `> ` `* ` `* ` `\|/-\` |

`asciiMode()` 判断逻辑：

1. `OPENTMD_ASCII=1` → 强制 ASCII
2. `TERM=dumb` → ASCII
3. 非 Windows → Unicode
4. Windows Terminal (`WT_SESSION`)、ConEmu (`ConEmuANSI=ON`)、VS Code (`TERM_PROGRAM`)、Git Bash (`MSYSTEM`) → Unicode
5. 经典 CMD.exe / 旧 PowerShell → ASCII

## Windows 控制台支持 (console_windows.go)

程序启动时（`init()`）自动执行：

1. `SetConsoleCP(65001)` + `SetConsoleOutputCP(65001)` — 切换到 UTF-8 代码页
2. `SetConsoleMode` 添加 `ENABLE_VIRTUAL_TERMINAL_PROCESSING` — 启用 ANSI 颜色与样式
3. `SetConsoleMode` 添加 `DISABLE_NEWLINE_AUTO_RETURN` — 防止布局错乱

仅在 Windows 构建（`//go:build windows`）中编译。

## 文字复制

TUI **默认选择模式**（不捕获鼠标），可直接右键 / 拖拽选中复制粘贴。需要滚轮滚动时按 `F2` 或 `/mouse on` 启用 `WithMouseCellMotion()`（xterm 1002）；滚轮模式下部分终端仍可用 `Shift+拖拽` 原生选中。运行时通过 `tea.DisableMouse` / `tea.EnableMouseCellMotion` 切换（`Model.mouseCapture`，见 `screen.go`）。`OPENTMD_MOUSE=1` 启动即滚轮模式。选择模式下状态栏显示 `选择模式`，用 PgUp/PgDn 滚动。

复制方式汇总：

| 方式 | 说明 |
|------|------|
| 右键 / 拖拽 | 默认选择模式：终端原生选中复制、右键粘贴 |
| `Ctrl+Y` | 复制最近 AI 回复到系统剪贴板 |
| `/copy` | 同 `Ctrl+Y` |
| `/copy all` | 复制整个会话 |
| `F2` / `/mouse on|off` | 滚轮模式 ↔ 选择模式（默认 off） |
| `/copy output` | 复制最近一次 shell/工具输出 |
| `Shift+拖拽` | 滚轮模式下部分终端可原生选中 |
| `OPENTMD_NO_ALT_SCREEN=1` | 禁用备用屏幕，可使用终端滚动缓冲区选中 |

复制失败时自动写入 `~/.opentmd/last-copy.txt`。

状态栏在有 AI 回复且视口在底部时显示 `Ctrl+Y 复制` 提示。

## Slash 命令

命令名集中登记在 `slash.go`（`slashCommands` 提供补全与 `/help`、`slashAliases` 做别名改写），
分发入口在 `tui.go` 的 `handleSlash`，二级命令由 `commands_extra.go` 的
`handleExtraSlash` 先处理。**新增命令需同步三处**（`slashCommands` / `/help` 文本 /
`docs/user-guide/commands.md`）。

| 命令 | 说明 |
|------|------|
| `/help` | 显示全部命令与快捷键 |
| `/clear` | 清空当前会话显示 |
| `/session list/new/<id>` | 会话管理 |
| `/bg [list\|<N>\|drop <N>]` | 后台会话管理（`/background` 为完整拼写别名） |
| `/copy [all]` | 复制 AI 回复 / 完整会话 |
| `/export [file]` | 导出会话到文件 |
| `/exit` `/quit` | 退出 |

完整列表见 `/help` 或 [使用指南](../user-guide/usage.md)，别名对照见
[命令参考 — 命令别名](../user-guide/commands.md#命令别名)。

## 状态栏

```
[⚠ BYPASS]  provider/model · ~/workdir · 1.2k tok   [⠋ 流式输出 | End 回到底部 | Ctrl+Y 复制]
```

- 左侧：provider/model、工作目录、token 用量、auto-run 提示
- `⚠ BYPASS`（红色）：`--dangerously-skip-permissions` 激活时显示
- 右侧（hint 区）：按优先级互斥显示 — 流式输出 > 未到底部 > 可复制提示

## 启动

```go
func Run(ag *agent.Agent, trustOpts trust.Options) error {
    InitTerminal()          // 检测终端能力、设置符号集与颜色方案
    m := New(ag, trustOpts)
    var opts []tea.ProgramOption
    if m.mouseCapture {
        opts = append(opts, tea.WithMouseCellMotion())
    }
    if useAltScreen() {
        opts = append(opts, tea.WithAltScreen())
    }
    p := tea.NewProgram(&m, opts...)
    if !ag.AutoApprove() {
        ag.SetApprovalHandler(m.resolveApproval)
    }
    _, err := p.Run()
    return err
}
```

- `WithMouseCellMotion()` — 仅在滚轮模式启用（默认关闭；`OPENTMD_MOUSE=1` 或 `F2` / `/mouse on`）
- `useAltScreen()` — SSH 无图形 / Windows 经典 CMD 时自动禁用备用屏幕
- `ag.AutoApprove()` — `--dangerously-skip-permissions` 时跳过安装交互审批器

## 模态对话框

模态框由 `modalKind` 枚举驱动（`modal.go`），同一时刻只有一个生效：

| `modalKind` | 触发 | 交互 |
|---|---|---|
| `modalLoginProvider` / `modalLoginAPIKey` / `modalLoginModel` | `/login` | 三步式配置向导（选择 / 文本输入） |
| `modalSessionPicker` | `/session` | ↑/↓ 选择历史会话 |
| `modalAsk` | `ask_user` 工具 | 有 `options` 时 ↑/↓ 或数字键选择，否则自由输入；`Esc` 跳过 |

### `ask_user` 链路

```
tool.Options.OnAsk → Model.resolveAsk (ask.go)
  → m.program.Send(askMsg{…}) → Update 打开 modalAsk
  → 用户回答 → answerAsk → m.askCh（缓冲 1）
  → resolveAsk 取回答案返回给工具
```

- `resolveAsk` 在无 UI（`m.program == nil` / `m.askCh == nil`）时返回空串，工具走默认答案分支
- 上下文取消时返回 `ctx.Err()`
- `answerAsk` 用**非阻塞 send**（`select` + `default`），保证不会卡住 update 循环
- `Run()` 在 `tea.Program` 创建**之后**才调用 `ag.SetAskHandler(m.resolveAsk)`，
  因为模态框渲染依赖 `m.program`

## 环境变量

| 变量 | 说明 |
|------|------|
| `OPENTMD_NO_ALT_SCREEN=1` | 禁用备用屏幕（可鼠标选中历史输出） |
| `OPENTMD_ALT_SCREEN=1` | 强制启用备用屏幕 |
| `OPENTMD_MOUSE=1` | 启动即滚轮模式（捕获鼠标） |
| `OPENTMD_NO_MOUSE=1` | 强制选择模式（默认已是）；`OPENTMD_MOUSE` 优先于它 |
| `OPENTMD_ASCII=1` | 强制使用 ASCII 符号集（适用于任何平台） |
| `NO_COLOR` | 禁用颜色输出 |
