# OpenTMD vs AtomCode 差距矩阵

> 返回 [总览](README.md) · 需求清单见 [requirements.md](requirements.md)
> 证据说明见总览；AtomCode 的能力来自公开资料，立项前须复核。

图例：✅ 已具备 · ⚠️ 部分/弱 · ❌ 缺失 · ➖ 不适用。OpenTMD 列基于代码核实。

## 3.1 Agent 核心

| 能力 | OpenTMD | AtomCode |
|---|---|---|
| 多步工具循环、步数预算 | ✅ | ✅ |
| 只读工具并行 | ✅ | ✅ |
| 运行中插话（steer） | ✅ | ✅ |
| Plan 模式 | ✅ | ✅ |
| 子 agent（可写、可并行、可嵌套） | ⚠️ 只读单层 | ✅ |
| Team / 多 agent 协作 | ⚠️ `/team` 并行，无角色/通信 | ✅ `team`/`tell_parent` |
| 扩展思考 / 推理强度 | ⚠️ `/effort` 依赖 provider | ✅ |
| 多模态（图片/截图输入） | ❌ 未发现 | ✅ vision |
| 结构化提问用户 | ✅ `ask_user` | ✅ |

## 3.2 工具与代码理解

| 能力 | OpenTMD | AtomCode |
|---|---|---|
| 读/写/编辑/补丁/批量替换 | ✅ | ✅ |
| grep / glob / AST 搜索 | ✅ | ✅ |
| LSP / 诊断 | ✅ | ✅ |
| 调用图 / 影响面 | ✅ 仅 Go，名称级 | ✅ 多语言 |
| 代码库语义索引（向量检索） | ❌ | ⚠️ |
| 调试（DAP） | ⚠️ 客户端未接线 | ✅ `debug` |
| Notebook 编辑 | ❌ | ❌ |
| 联网搜索/抓取 | ✅ | ✅ |
| 浏览器自动化 / 计算机使用 | ❌（仅 `/browser` 打开） | ❌ |

## 3.3 权限、安全与治理

| 能力 | OpenTMD | AtomCode |
|---|---|---|
| 分级审批、敏感路径、危险命令 | ✅ | ✅ |
| allow/deny 规则（deny 优先） | ✅ | ✅ |
| OS 级沙箱（文件系统/网络隔离） | ⚠️ Linux bwrap，需 `[sandbox] enabled`；无 macOS/Windows | ❌ |
| 凭据外泄防护（bash 内） | ✅ 来源×汇点启发式，强制审批（尽力而为） | ✅ `credential_bash_gate` |
| 企业托管策略（强制配置、锁定模式） | ❌ | ❌ |
| 审计日志 / 合规导出 | ⚠️ 会话事件日志 | ⚠️ |
| 遥测（可选、脱敏） | ✅ | ✅ |

## 3.4 上下文、记忆与扩展

| 能力 | OpenTMD | AtomCode |
|---|---|---|
| 项目指令文件 | ✅ `OPENTMD.md` 等 | ✅ |
| `/init` 自动生成项目指令 | ✅ 模板扫描（无模型增强） | ✅ |
| 记忆分层（全局/项目/本机） | ✅ | ✅ |
| 压缩（含自动）、回退、分叉、恢复 | ✅ 阈值 85% 自动压缩 | ✅ |
| 文件级检查点（任意点回滚） | ⚠️ `/rewind` 按轮回退对话+文件（`filehistory`），无任意点预览 | ✅ |
| Hooks | ✅ CC 协议，含 Stop/SubagentStop/PreCompact/Notification | ✅ |
| Skills | ✅ | ✅ |
| 自定义 agent / 命令 | ✅ agents；✅ 自定义斜杠命令（`.opentmd/commands`，兼容 `.claude/commands`） | ✅ |
| 插件包与 marketplace | ⚠️ 本地 `plugin.json`，无 marketplace | ✅ |
| MCP（stdio/HTTP/SSE、OAuth） | ✅ 基础；OAuth 未发现 | ✅ |
| 输出风格 / 状态栏自定义 | ❌ 未发现 | ⚠️ |

## 3.5 前端、集成与分发

| 能力 | OpenTMD | AtomCode |
|---|---|---|
| TUI | ✅ | ✅ |
| Headless / 脚本化 | ✅ `-p` | ✅ |
| SDK（Go/TS/Python）可嵌入 | ❌ | ⚠️ |
| IDE 协议（ACP/LSP 宿主） | ❌ 未发现 ACP | ✅ ACP |
| VS Code 扩展 | ✅ | ✅ |
| JetBrains / Neovim / Zed | ❌ | ⚠️ ACP |
| GitHub Actions / PR 自动化 | ❌ | ❌ |
| 云端/后台并行 agent | ❌ | ❌ |
| 移动端 / 远程控制 | ❌ | ❌ |
| 多 provider（含本地模型） | ✅ OpenAI 兼容/Ollama | ✅ |
| 安装与升级（单二进制、自升级、通道） | ✅ | ✅ |

