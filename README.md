# OpenTMD-Cli

[![CI](https://github.com/opentmd/opentmd/actions/workflows/ci.yml/badge.svg)](https://github.com/opentmd/opentmd/actions/workflows/ci.yml)
[![Docs](https://img.shields.io/badge/docs-www.opentmd.com-4fd1c5)](https://www.opentmd.com)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![npm](https://img.shields.io/npm/v/@opentmd/cli.svg)](https://www.npmjs.com/package/@opentmd/cli)
[![Go 1.22+](https://img.shields.io/badge/go-1.22%2B-00ADD8.svg)](https://go.dev)

开源终端 AI 编码助手，Go 单二进制部署。可接入任意 OpenAI 兼容模型，提供 TUI、
Headless、Daemon、WebUI 与 VS Code 前端，以及 MCP、LSP、Skills、Hooks 等扩展能力。

## 快速开始

### 安装

```bash
# curl 一键安装（Linux / macOS）
curl -fsSL https://raw.githubusercontent.com/opentmd/opentmd/main/scripts/install.sh | bash

# npm 全局安装（Linux / macOS / Windows）
npm install -g @opentmd/cli

# 本地源码
./scripts/install.sh
```

### 配置与运行

```bash
opentmd login
cd your-project && opentmd
opentmd init             # 生成 OPENTMD.md 项目指令草稿（已存在则拒绝，--force 仅覆盖 OPENTMD.md）
opentmd upgrade          # 自动升级到最新版（--check 仅检查）
```

### Headless（CI / 脚本）

```bash
opentmd -C ./my-project -p "运行 go test 并总结"
opentmd --prompt-file task.txt -v
opentmd -c   # 继续最近 session
```

### 卸载

```bash
curl -fsSL https://raw.githubusercontent.com/opentmd/opentmd/main/scripts/uninstall.sh | bash
npm uninstall -g @opentmd/cli   # npm 用户
```

## Agent 工具

| 工具 | 说明 |
|------|------|
| `read_file` | 读取文本文件；`offset`/`limit` 按行分页（带行号），大文件截断，拒绝二进制 |
| `write_file` | 创建/覆盖文件（原子写入，保留原文件权限） |
| `edit_file` | 单文件精确替换；`old_string` 须唯一，多处匹配需 `replace_all` |
| `search_replace` | 多文件批量替换 |
| `grep` | 正则搜索代码 |
| `glob` | 按模式查找文件 |
| `ast_grep` | 结构化（AST）搜索，支持 `$NAME` / `$$$ARGS` 元变量与 `rewrite` 预览 |
| `list_directory` | 列出目录 |
| `open_file` | 用系统默认程序打开文件 / 目录 / URL |
| `bash` | 执行 Shell（测试/构建）；`timeout_sec` 默认 60、上限 600，超长输出保留首尾，超时返回已有输出 |
| `pwsh` | 显式执行 PowerShell（Unix `pwsh` / Windows `powershell`），`timeout_sec` 默认 120 |
| `use_skill` | 加载 SKILL.md 模板 |
| `list_skills` | 列出可用 Skills（不展开） |
| `todo` | 多步任务进度跟踪 |
| `web_search` | DuckDuckGo 网页搜索 |
| `web_fetch` | 抓取公开 URL（含 SSRF 防护） |
| `describe_self` | 查询当前装配：模型/模式、可见工具、Skills、MCP、Rules、记忆与会话路径 |
| `list_symbols` | 多语言符号列表 |
| `read_symbol` | 按符号名读取源码片段 |
| `diagnostics` | LSP 实时诊断 |
| `task` | 委派任务给子 agent（隔离上下文，仅返回报告）；默认只读，`agent=<name>` 使用自定义 Agent |
| `apply_patch` / `git_status` / `fetch_output` | 原子补丁、仓库状态、大输出分页读取 |
| `parallel_edit_files` | 多处替换一次全成或全不成（先全部校验再落盘） |
| `import_patch` | 应用补丁文件中的 unified diff，`check_only` 可只校验 |
| `recall` / `list_sessions` | 检索历史会话消息 / 列出已保存会话 |
| `memory` | 读写持久记忆（`add` / `list` / `forget`，global 或 project） |
| `repo_architecture` | 语言构成、清单文件、入口点与目录树 |
| `todo_sources` | 扫描 TODO/FIXME/HACK/XXX 标记（可自定义 pattern） |
| `ask_user` / `report_finding` | 向用户提问 / 记录分级代码审查发现 |
| `schedule_create` / `schedule_list` / `schedule_update` / `schedule_delete` | 持久定时任务 CRUD |
| `bash_start` / `bash_poll` / `bash_kill` | 后台长命令任务 |
| `trace_callers` / `trace_callees` / `find_references` / `trace_chain` / `blast_radius` / `file_dependencies` | Go 代码图谱（调用方、引用、调用链、影响面、imports） |
| `mcp__<server>__<tool>` | MCP 外部工具（需审批） |

## 核心能力

| 模块 | 说明 |
|------|------|
| **MCP** | `~/.opentmd/mcp.json`；`opentmd mcp list/add/show` |
| **自定义命令** | `.opentmd/commands/*.md`（兼容 `.claude/commands`），`/<name> [参数]`；`/commands` 列表 |
| **`@` 引用** | 提示中 `@path` 内联展开工作区内文件/目录（拒绝敏感与越界路径） |
| **Skills** | `~/.opentmd/skills/*/SKILL.md`、`.opentmd/skills/`（兼容 `.claude/skills/`）；`/skills` |
| **Agents** | `.opentmd/agents/<name>.md`、`~/.opentmd/agents/`（兼容 `.claude/agents/`）自定义子 Agent；`/agents` |
| **Rules** | `.opentmd/rules/**/*.md`、`~/.opentmd/rules/`（兼容 `.claude/rules/`）每轮注入的规则，支持 `paths:`；`/rules` |
| **Hooks** | `~/.opentmd/hooks.json`；事件 `PreToolUse` `PostToolUse` `UserPromptSubmit` `SessionStart` `Stop` `SubagentStop` `PreCompact` `Notification` |
| **Memory** | 全局 / 项目 / 本机（`.opentmd/local`，gitignored）三层 `memory.md`；`/remember` `/forget` `/memory` |
| **会话存储** | 追加式 `<id>.events` 事件日志 + 原子 `<id>.index` 提交点；旧 JSON 自动迁移 |
| **Compaction** | `/compact` LLM 摘要压缩旧对话；达到上下文窗口 85% 时回合开始前自动压缩（`agent.auto_compact*`） |
| **回合内核** | 显式 `StopReason` 终态；只读工具并行执行；运行中输入会 steer 进当前回合 |
| **权限审批** | TUI 中 `y` / `a` / `n`；bash 凭据外泄命令始终需审批 |
| **沙箱** | `[sandbox] enabled = true` 让 agent 的 bash 经 bubblewrap 运行（仅 Linux；不可用时失败关闭） |
| **Daemon / WebUI** | `opentmd daemon`；HTTP/SSE API；`/webui` 启动内置浏览器工作台（聊天 + 审批弹窗） |
| **Plugins** | `plugin.json` 插件包（skills / agents / rules），`/plugin install <path>` |
| **Specs** | 固定文档注入系统提示（`.opentmd/specs`），`/spec pin <path>` |
| **导入迁移** | `/import` 从 CLAUDE.md、`.claude`/`.cursor`/`.codex`/`.atomcode`、`.mcp.json` 导入资产 |
| **定时任务** | `~/.opentmd/schedule.json`，`/schedule add 30m <prompt>` 到期自动发送 |
| **并行分支** | git worktree 管理，`/worktree add ../wt feature-x` |
| **Team** | `/team [@agent,...] <prompt>` 多个子 Agent 并行处理后汇总 |
| **模式** | `/mode plan|ask|edits|auto`；`/plan` `/build` 快捷切换 |
| **Telemetry** | 匿名遥测默认关闭，尊重 `DO_NOT_TRACK=1`；本地 NDJSON 队列 + 显式 endpoint 上传 |
| **VS Code** | `extensions/vscode-opentmd/` |

## TUI 命令

| 命令 | 说明 |
|------|------|
| `/session list/new/<id>` | 会话管理 |
| `/bg` `/bg list` `/bg <N>` `/bg drop <N>` | 后台会话：压后台 / 列出 / 恢复 / 丢弃 |
| `/remember` `/forget` `/memory` | 持久记忆 |
| `/tools` `/todo` `/stop` | 工具列表 / 任务清单 / 停止 `/goal` `/loop` |
| `/effort` `/think` | 设置推理强度（`reasoning_effort`），`off` 恢复默认 |
| `/rename` `/fork` | 重命名 / 分叉当前会话 |
| `/undo` `/rewind [n]` | 撤销上一轮文件修改 / 回退最近 n 轮（对话 + 文件） |
| `/quality` `/quality status` | 运行项目质量检查（默认 Go: build+vet；可在 `[quality] commands` 配置），失败显示输出尾部 |
| `/hooks` | 列出已加载的 Hooks |
| `/context` | 上下文窗口占用估算（占比 ≥70% 提示 `/compact`） |
| `/output` `/copy output` | 显示 / 复制最近一次 shell 或工具的完整输出 |
| `/new` `/usage` `/q` | atomcode 风格别名：`/session` `/cost` `/quit` |
| `/compact [focus]` | 压缩对话历史 |
| `/diff [staged\|ref]` | 查看 git 改动（默认相对 HEAD；`ref` 为 `ref...HEAD`） |
| `/review [staged\|ref]` | 将改动交给模型做只读代码审查 |
| `/goal <text>` | 设定目标并自主多轮执行 |
| `/loop [10s-24h] <prompt\|/cmd>` | 定时/自驱循环，`/loop stop` 停止 |
| `/mcp reload` | 重连 MCP |
| `/lsp` `/lsp reload` | LSP 状态 |
| `/help` | 完整命令列表 |
| `/mode [plan\|ask\|edits\|auto]` `/whoami` `/language` `/theme` | 模式、身份、语言、主题 |
| `/showinject` `/raw` `/read` `/view` `/paste` `/transcript` | 系统提示 / 原始消息 / 文件查看 / 导出 |
| `/toolbox` `/spec` `/plugin` `/import` `/team` | 工具开关 / Spec / 插件 / 迁移 / 多 Agent 并行 |
| `/init` | 生成 `OPENTMD.md` 草稿（不覆盖已有指令文件） |
| `/schedule` `/worktree` `/webui` `/browser` `/proxy` `/openrouter` | 定时任务 / 并行分支 / HTTP 服务 / 代理 |
| `/followup` `/cancel-all` `/guide` `/welcome` `/onboarding` | 后续指令 / 全部取消 / 指南 / 环境检查 |
| `/patch` `/upgrade` `/logout` `/errors` | 查看 diff / 升级 / 清除 Key / 工具详情 |
| `/cd pin [name]` `/cd list` | 目录书签：固定 / 跳转工作目录（`~/.opentmd/bookmarks.json`） |
| `/findings` `/recall <kw>` `/architecture [n]` | 审查发现列表 / 历史会话检索 / 仓库结构概览 |
| `/new` `/usage` `/q` `/auto` `/sync` `/app` | 常用别名：`/session` `/cost` `/quit` `/auto-run` `/reload` `/webui` |
| `!<cmd>` `$<skill>` | 输入前缀：本机执行 shell（不进模型上下文） / Skills 快捷调用 |

完整列表见 [使用指南](https://www.opentmd.com/zh/usage.html)。

## CLI 参数

| 参数 | 说明 |
|------|------|
| `-C, --dir` | 工作目录 |
| `-c, --continue` | 继续最近 session |
| `-p, --prompt` | Headless 模式 |
| `--prompt-file` | 从文件读取 prompt |
| `-v, --verbose` | 工具调用输出到 stderr |
| `--model` `--provider` | 临时覆盖配置 |
| `--trust` | 信任当前工作目录（跳过确认） |
| `-y, --dangerously-skip-permissions` | 自动允许所有工具调用，TUI 显示红色 ⚠ BYPASS 徽章。适用于 CI/CD 或评测场景 |
| `--version` | 显示版本 |

## 文档

| 文档 | 说明 |
|------|------|
| [在线文档](https://www.opentmd.com) | 文档站点（www.opentmd.com） |
| [文档源码](https://github.com/opentmd/opentmd-docs) | 独立文档仓库 `opentmd-docs` |
| [安装指南](https://www.opentmd.com/zh/installation.html) | curl / npm / 源码 |
| [卸载指南](https://www.opentmd.com/zh/uninstall.html) | 分组卸载、备份与回滚 |
| [使用指南](https://www.opentmd.com/zh/usage.html) | TUI、Headless、记忆、压缩 |
| [命令参考](https://www.opentmd.com/zh/commands.html) | CLI 参数与 TUI 斜杠命令 |
| [配置指南](https://www.opentmd.com/zh/configuration.html) | config.toml、环境变量、LSP |
| [架构设计](https://www.opentmd.com/zh/overview.html) | 模块与数据流 |
| [构建指南](https://www.opentmd.com/zh/build.html) · [脚本参考](https://www.opentmd.com/zh/scripts.html) | 编译、测试、脚本参数 |
| [测试指南](https://www.opentmd.com/zh/testing.html) | 测试层次与约定 |
| [DNS 配置](https://github.com/opentmd/opentmd-docs/blob/main/site/DNS.md) | 自定义域名设置 |

## 社区与治理

| 文档 | 说明 |
|------|------|
| [CONTRIBUTING.md](CONTRIBUTING.md) | 开发、测试、PR 约定 |
| [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) | 社区行为准则 |
| [SECURITY.md](SECURITY.md) | 漏洞私密报告与安全边界 |
| [SUPPORT.md](SUPPORT.md) | 提问、反馈与支持渠道 |
| [CHANGELOG.md](CHANGELOG.md) | 版本变更记录 |
| [Discussions](https://github.com/opentmd/opentmd/discussions) | 问答与经验分享 |

## 开发

```bash
./scripts/build.sh                  # → bin/opentmd
./scripts/build.sh --vet --test     # vet + 测试 + 构建
./scripts/build.sh --all            # 再加 VS Code 扩展
go test ./...
```

脚本一览与全部参数见 [脚本参考](https://www.opentmd.com/zh/scripts.html)。

## License

[MIT](LICENSE) · SPDX: `MIT` · Copyright (c) 2026 OpenTMD Contributors
