# OpenTMD vs Claude Code 差距矩阵

> 返回 [总览](README.md) · 需求清单见 [requirements.md](requirements.md)
> 证据说明见总览；Claude Code 的能力来自公开资料，立项前须复核。

图例：✅ 已具备 · ⚠️ 部分/弱 · ❌ 缺失 · ➖ 不适用。OpenTMD 列基于代码核实。

## 3.1 Agent 核心

| 能力 | OpenTMD | Claude Code |
|---|---|---|
| 多步工具循环、步数预算 | ✅ | ✅ |
| 只读工具并行 | ✅ | ✅ |
| 运行中插话（steer） | ✅ | ✅ |
| Plan 模式 | ✅ | ✅ |
| 子 agent（可写、可并行、可嵌套） | ⚠️ 只读单层 | ✅ |
| Team / 多 agent 协作 | ⚠️ `/team` 并行，无角色/通信 | ⚠️ |
| 扩展思考 / 推理强度 | ⚠️ `/effort` 依赖 provider | ✅ |
| 多模态（图片/截图输入） | ❌ 未发现 | ✅ |
| 结构化提问用户 | ✅ `ask_user` | ✅ |

## 3.2 工具与代码理解

| 能力 | OpenTMD | Claude Code |
|---|---|---|
| 读/写/编辑/补丁/批量替换 | ✅ | ✅ |
| grep / glob / AST 搜索 | ✅ | ✅ grep+glob |
| LSP / 诊断 | ✅ | ✅（IDE/插件） |
| 调用图 / 影响面 | ✅ 仅 Go，名称级 | ❌ |
| 代码库语义索引（向量检索） | ❌ | ❌ |
| 调试（DAP） | ⚠️ 客户端未接线 | ❌ |
| Notebook 编辑 | ❌ | ✅ |
| 联网搜索/抓取 | ✅ | ✅ |
| 浏览器自动化 / 计算机使用 | ❌（仅 `/browser` 打开） | ⚠️ 经 MCP |

## 3.3 权限、安全与治理

| 能力 | OpenTMD | Claude Code |
|---|---|---|
| 分级审批、敏感路径、危险命令 | ✅ | ✅ |
| allow/deny 规则（deny 优先） | ✅ | ✅ |
| OS 级沙箱（文件系统/网络隔离） | ⚠️ Linux bwrap，需 `[sandbox] enabled`；无 macOS/Windows | ✅ |
| 凭据外泄防护（bash 内） | ✅ 来源×汇点启发式，强制审批（尽力而为） | ✅ |
| 企业托管策略（强制配置、锁定模式） | ❌ | ✅ managed settings |
| 审计日志 / 合规导出 | ⚠️ 会话事件日志 | ✅ OTel |
| 遥测（可选、脱敏） | ✅ | ✅ |

## 3.4 上下文、记忆与扩展

| 能力 | OpenTMD | Claude Code |
|---|---|---|
| 项目指令文件 | ✅ `OPENTMD.md` 等 | ✅ `CLAUDE.md` |
| `/init` 自动生成项目指令 | ✅ 模板扫描（无模型增强） | ✅ |
| 记忆分层（全局/项目/本机） | ✅ | ✅ |
| 压缩（含自动）、回退、分叉、恢复 | ✅ 阈值 85% 自动压缩 | ✅ checkpoint |
| 文件级检查点（任意点回滚） | ⚠️ `/rewind` 按轮回退对话+文件（`filehistory`），无任意点预览 | ✅ |
| Hooks | ✅ CC 协议，含 Stop/SubagentStop/PreCompact/Notification | ✅ |
| Skills | ✅ | ✅ |
| 自定义 agent / 命令 | ✅ agents；✅ 自定义斜杠命令（`.opentmd/commands`，兼容 `.claude/commands`） | ✅ |
| 插件包与 marketplace | ⚠️ 本地 `plugin.json`，无 marketplace | ✅ |
| MCP（stdio/HTTP/SSE、OAuth） | ✅ 基础；OAuth 未发现 | ✅ |
| 输出风格 / 状态栏自定义 | ❌ 未发现 | ✅ |

## 3.5 前端、集成与分发

| 能力 | OpenTMD | Claude Code |
|---|---|---|
| TUI | ✅ | ✅ |
| Headless / 脚本化 | ✅ `-p` | ✅ + 结构化输出 |
| SDK（Go/TS/Python）可嵌入 | ❌ | ✅ |
| IDE 协议（ACP/LSP 宿主） | ❌ 未发现 ACP | ✅ |
| VS Code 扩展 | ✅ | ✅ |
| JetBrains / Neovim / Zed | ❌ | ✅ JetBrains |
| GitHub Actions / PR 自动化 | ❌ | ✅ |
| 云端/后台并行 agent | ❌ | ⚠️ |
| 移动端 / 远程控制 | ❌ | ⚠️ |
| 多 provider（含本地模型） | ✅ OpenAI 兼容/Ollama | ❌ 仅 Claude |
| 安装与升级（单二进制、自升级、通道） | ✅ | ✅ |

## 差距概览与优先级

> 内部评估，依据本仓库代码与 [roadmap.md](../roadmap.md) 整理，**未与 Claude Code 实测对照**；百分比为主观估计，仅用于排优先级。
> 总体判断：核心 agent 能力约追到 Claude Code 的 70–80%；差距主要在模型层、生态与成熟度，而非 agent 循环本身。

### 能力对照（按模块）

| 维度 | 状态 | OpenTMD 落点 | 说明 |
|---|---|---|---|
| Agent 循环 | ✅ 对齐 | `internal/agent` | 多步工具调用、只读并行、运行中 steer、`StopReason`、循环防护 |
| 权限与模式 | ✅ 对齐 | `internal/permission` | plan/ask/edits/auto、allow/deny（deny 优先）、敏感路径、审批认领 |
| Hooks | ✅ 对齐 | `internal/hook` | 采用 CC 协议：stdin JSON、`permissionDecision`、exit 2、matcher |
| Skills / Agents / Rules | ✅ 对齐 | `internal/skill`、`agentdef`、`rules` | 目录兼容 `.claude/`，`/import` 可迁移 |
| MCP | ✅ 对齐 | `internal/mcp` | 名称清洗、annotations、超时与取消 |
| 上下文管理 | ✅ 基本对齐 | `internal/compaction` | `/compact`、`/context`、`/rewind`、`/fork`、记忆分层 |
| 后台任务 / 定时 | ✅ 基本对齐 | `internal/shell/jobs.go`、`schedule` | `bash_start/poll/kill`、`/schedule`、`/worktree` |
| 前端 | ✅ 基本对齐 | `tui`、`daemon`、`webui`、`extensions/vscode-opentmd` | TUI、headless、SSE daemon、WebUI、VS Code |
| 代码理解 | ✅ 超出 | `internal/graph`、`lsp`、`semantic` | 引用/调用链/影响面工具 |
| 子 agent | ⚠️ 部分 | `internal/agent/subagent.go` | 单层、只读；`/team` 可并行实现，但无角色分工 |
| 模型层 | ❌ 差距大 | `internal/provider`、`deepseek` | 默认 DeepSeek/OpenAI 兼容，无 Claude 原生 prompt caching 调优、extended thinking |
| OS 级沙箱 | ⚠️ 部分 | `internal/shell/sandbox.go` | Linux bubblewrap，默认关；macOS/Windows 未实现，不可用时失败关闭 |
| 调试（DAP） | ❌ 未接线 | `internal/dap` | 仅有客户端，未注册 `debug` 工具 |
| 生态与集成 | ❌ 差距大 | — | 无官方 marketplace、JetBrains、GitHub Actions/PR 集成、企业托管策略 |
| 成熟度 | ⚠️ 早期 | `VERSION` | 版本 0.x，缺少大规模真实使用验证；TUI 细节（图片粘贴、vim 模式等）待打磨 |

### 差距与建议优先级

| 优先级 | 项 | 建议 |
|---|---|---|
| P1 | 子 agent 可写与角色分工 | 先在 worktree 隔离下放开写权限，再做 team 定义 |
| P1 | 沙箱跨平台 | Linux 已落地；补 macOS seatbelt，评估默认开启与 plan 模式文档 |
| P2 | DAP 接线 | 注册 `debug` 工具，需审批、plan 下禁用 |
| P2 | `/quality waive` | 规则豁免与证据留痕 |
| P3 | CI/PR 集成 | 提供 headless `-p` 的 GitHub Actions 模板 |
| P3 | IDE 扩展 | 在 VS Code 之外评估 JetBrains |
