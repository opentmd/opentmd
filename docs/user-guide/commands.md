# CLI 命令参考

## 根命令

```bash
opentmd [flags]
opentmd [command]
```

### 全局标志

| 标志 | 缩写 | 说明 |
|------|------|------|
| `--prompt` | `-p` | Headless 模式（非交互，输出到 stdout） |
| `--prompt-file` | | 从文件读取 prompt |
| `--dir` | `-C` | 工作目录 |
| `--continue` | `-c` | 继续最近 session |
| `--verbose` | `-v` | 工具调用详情输出到 stderr |
| `--model` | | 临时覆盖模型 |
| `--provider` | | 临时覆盖 Provider |
| `--trust` | | 信任当前工作目录（跳过确认） |
| `--dangerously-skip-permissions` | `-y` | 自动允许所有工具调用（bash、文件编辑、MCP 等）无需提示，TUI 显示红色 ⚠ BYPASS 徽章。适用于 CI/CD 、评测场景 |
| `--version` | | 显示版本号 |
| `--help` | `-h` | 显示帮助 |

## 子命令

### `opentmd login`

配置 Provider API Key。

```bash
opentmd login
opentmd login --provider deepseek
opentmd login --oauth          # OAuth 登录（即将上线）
```

### `opentmd config`

显示当前配置摘要（provider、model、LSP、API Key 掩码等）。

```bash
opentmd config
opentmd config test   # 探测当前 provider：端点 / Key / 模型 / 路径
```

`config test` 会打印 `reachable` / `key_rejected` / `payment_required` / `model_missing` /
`wrong_path` / `rate_limited` / `unreachable`，非可用状态返回非零退出码。
状态行本身走 `internal/i18n`，跟随 `OPENTMD_LANG` / `LANG` 输出中文或英文（见[配置指南 — CLI 文案语言](configuration.md#cli-文案语言)）。

### `opentmd telemetry`

匿名遥测，默认关闭，尊重 `DO_NOT_TRACK=1`。

```bash
opentmd telemetry status
opentmd telemetry enable | disable
opentmd telemetry dump | clear
opentmd telemetry upload --endpoint https://example.com/ingest
```

事件在序列化前脱敏（丢弃 prompt/content/path/token 等字段），队列在 `~/.opentmd/telemetry/queue/*.ndjson`；未配置 endpoint 时永不上传。

### `opentmd upgrade`

自动升级到最新 GitHub Release（别名 `update`）：下载当前 OS/架构的资产，校验 sha256 后原地替换二进制。

```bash
opentmd upgrade            # 升级到最新版
opentmd upgrade --check    # 仅检查是否有新版本
opentmd upgrade --version v0.2.0   # 安装指定版本
opentmd upgrade --force    # 强制重装
```

使用 fork 时设置 `OPENTMD_REPO=owner/name`。安装目录不可写时请用 `sudo` 或重新运行安装脚本。

### `opentmd mcp`

管理 MCP 服务器配置（`~/.opentmd/mcp.json`）。

```bash
opentmd mcp list
opentmd mcp show
opentmd mcp add myserver --command npx --args @modelcontextprotocol/server-filesystem,/path
opentmd mcp add myserver --command npx --global=false   # 写入项目级 .mcp.json
```

| 子命令 | 选项 | 说明 |
|--------|------|------|
| `list` | — | 列出已配置服务器 |
| `show` | `--global`（默认 `true`） | 打印原始 `mcp.json` |
| `add <name>` | `--command`、`--args`、`--global`（默认 `true`） | 新增或更新（同名覆盖） |

`--global=false` 时写入项目级配置：若已存在 `.opentmd/mcp.json` 则写该文件，否则写 `.mcp.json`（后者常被提交到仓库，便于团队共享）。

### `opentmd completion`

生成 shell 补全脚本（Cobra 内置）。

```bash
opentmd completion bash > /etc/bash_completion.d/opentmd
opentmd completion zsh  > ~/.zsh/completions/_opentmd
opentmd completion fish > ~/.config/fish/completions/opentmd.fish
opentmd completion powershell | Out-String | Invoke-Expression
```

### `opentmd daemon`

启动 HTTP 服务，供 VS Code 扩展等 IDE 集成使用（仅监听 loopback）。

```bash
opentmd daemon --port 13456 -C ./my-project
```

| 端点 | 方法 | 说明 |
|------|------|------|
| `/`、`/webui` | GET | 浏览器工作台（聊天 + 审批） |
| `/health` | GET | `{status, version}` |
| `/chat` | POST | SSE 聊天（`session_id`、`work_dir`） |
| `/sessions` | GET | 列出历史 session |
| `/sessions/new` | POST | 创建新 session |
| `/config` | GET | 当前配置摘要 |
| `/config/reload` | POST | 重载 config.toml |
| `/lsp/status` | GET | LSP 状态（JSON） |
| `/lsp/reload` | POST | 重启 LSP 客户端 |
| `/mcp/status` | GET | MCP 服务器状态 |
| `/mcp/reload` | POST | 重连 MCP 服务器 |
| `/permission/respond` | POST | 响应权限审批（`approval_id`，兼容 `request_id`） |
| `/chat/permission` | POST | 同上（别名） |

SSE 事件：`session` · `text` · `tool_start` · `lsp_connect` · `permission_request`（`approval_id`/`call_id`） · `error` · `done`（含 `stop_reason`）。审批回复 `POST /permission/respond {"approval_id":"…","decision":"allow_once|allow_session|deny"}`，同一 ID 只认领一次。

## TUI 斜杠命令

完整列表见 [使用指南 — TUI 命令](usage.md#tui-斜杠命令)。

常用：

| 命令 | 说明 |
|------|------|
| `/help` `/keys` | 显示全部命令 / 快捷键 |
| `/status` `/config` `/whoami` | provider / 目录 / session 摘要 · 配置文件路径与摘要 · 身份与配置摘要 |
| `/session list/new/<id>` `/resume` | 会话管理 / 恢复历史 session |
| `/model` `/provider` `/login` | 切换 provider / model · Provider 管理向导 · 配置 API Key |
| `/clear` `/exit` `/quit` | 清屏（保留上下文）/ 退出（`/q` 为别名） |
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
| `/compact [focus]` | LLM 摘要压缩旧对话 |
| `/diff [staged\|ref]` | 查看 git 改动（默认相对 HEAD；`ref` 为 `ref...HEAD`） |
| `/review [staged\|ref]` | 将改动交给模型做只读代码审查 |
| `/goal <text>` | 设定目标，自主多轮执行，模型输出 `[GOAL_ACHIEVED]` 或达 30 轮后结束；`/goal` 查看，`/goal clear` 停止 |
| `/loop [10s-24h] <prompt\|/cmd>` | 固定间隔重复；省略间隔为自驱模式（模型输出 `[LOOP_DONE]` 或达 50 轮结束）；`/loop stop` 停止。与 `/goal` 互斥 |
| `/mcp reload` | 重连 MCP |
| `/lsp` `/lsp reload` | LSP 状态与重启 |
| `/copy` `/copy all` `/copy code [N\|all]` `/export` | 复制最近回复 / 完整会话 / 回复中的第 N 个代码块 / 导出会话 |
| `/skills [name] [args]` | 列出 Skills；带名称则展开 Skill 模板（`$ARGUMENTS` 替换为参数）并发送 |
| `/agents` | 列出自定义 Agents（`.opentmd/agents/*.md`，模型通过 `task` 工具 `agent=<name>` 调用） |
| `/rules [name]` | 列出已加载的 Rules（`.opentmd/rules/**/*.md`），带名称显示全文 |
| `/mouse [on\|off]` | 切换鼠标模式：默认 `off` 选择模式（可拖拽/右键复制粘贴），`on` 滚轮滚动；无参数切换，快捷键 `F2`。`/select` 是等价别名 |

### 模式与身份

| 命令 | 说明 |
|------|------|
| `/mode [plan\|ask\|edits\|auto]` | 查看 / 切换工作模式：`plan` 只读方案、`ask` 只问答、`edits` 正常编辑（写操作需确认）、`auto` 免确认 |
| `/plan` `/build` | 快捷切换 `plan` / `edits` 模式 |
| `/whoami` | 当前 provider、模型、工作目录、session、信任状态摘要 |
| `/language [zh\|en\|auto]` | 设置回复语言（写入 `[tui] language`） |
| `/theme [dark\|light]` | 切换主题（写入 `[tui] theme`） |
| `/reasoning` `/autonomy` | `/effort` 与 `/auto-run` 的别名 |
| `/logout` | 清除已保存的 API Key（`config.toml` 中置空） |

### 上下文与展示

| 命令 | 说明 |
|------|------|
| `/showinject` | 显示本轮实际注入的系统提示（含 memory / skills / rules / specs / 模式段） |
| `/raw` | 查看当前会话原始消息 JSON（截断 64 KiB） |
| `/read <path>` | 在对话中显示文件内容（上限 `fileio.DefaultMaxBytes`） |
| `/view [path]` | 无参数列出项目文档（`.md/.mdx/.txt/.rst`，最多 200 个）；带参数查看文件（200 KiB / 2000 行截断） |
| `/paste [path]` | 把剪贴板（或文件）内容填入输入框，便于长文本编辑 |
| `/transcript [file]` | 导出完整会话记录（Markdown）；`/save` 为别名 |
| `/errors [show\|hide\|toggle]` | 切换工具详情显示（等同 `Ctrl+O`） |
| `/followup set <text>` | 本轮结束后自动发送的下一句（`show` / `clear`） |
| `/cancel-all` | 一次性取消输出、`/goal`、`/loop` 与待发送 followup |
| `/guide` `/welcome` `/onboarding` | 使用指南 / 欢迎信息 / 环境检查清单（provider、信任、`.opentmd/`、skills、agents、MCP、quality） |
| `/cd <dir\|书签>` | 切换工作目录；参数命中书签名时跳转到该书签 |
| `/cd pin [name]` `/cd unpin <name>` `/cd list` | 书签管理：固定当前目录（存 `~/.opentmd/bookmarks.json`）、删除、列出书签与最近目录 |

### 扩展与自动化

| 命令 | 说明 |
|------|------|
| `/toolbox [list\|on <pat>\|off <pat>\|all]` | 按名字启用 / 禁用工具，支持通配符（如 `mcp__*`、`web_*`），影响 `Definitions()` 与执行 |
| `/spec [list\|pin <path> [name]\|unpin <name>\|show <name>]` | 固定 Spec 文档（`.opentmd/specs`、`~/.opentmd/specs`），内容注入系统提示 |
| `/plugin [list\|show <name>\|install <path> [user\|project]\|remove <name>]` | 插件管理：插件目录内 `plugin.json` 声明 skills/agents/rules，加载顺序按插件目录参与 |
| `/import [scan\|all]` | 从 CLAUDE.md / AGENTS.md / GEMINI.md / `.cursorrules` / `.github/copilot-instructions.md`、`.claude|.cursor|.codex|.atomcode` 的 skills/agents/rules、`.mcp.json` 导入资产 |
| `/team [@agent,...] <prompt>` | 多个自定义 Agent 并行处理同一任务并汇总（未指定则使用全部已加载 Agent） |
| `/schedule [list\|add <every> <prompt>\|remove <id>]` | 持久定时任务（`~/.opentmd/schedule.json`，`every` 支持 `30s/10m/2h/15`），到期由 TUI tick 自动发送 |
| `/worktree [list\|add <path> [branch]\|remove <path> [--force]\|prune]` | git worktree 管理，便于并行分支开发 |
| `/webui [port\|off]` | 在 TUI 内启动内置 HTTP/SSE 服务 + 浏览器工作台（默认 13456）：`/` 或 `/webui` 打开单页聊天/审批 UI |
| `/browser [url\|path]` | 用系统浏览器打开 URL 或文件（`xdg-open` / `open` / `rundll32`） |
| `/proxy [url\|off\|status]` | 设置 HTTP 代理（写入 `[network] proxy` 并设置环境变量） |
| `/openrouter [api_key]` | 一键切换 OpenRouter（`https://openrouter.ai/api/v1`，默认模型 `anthropic/claude-sonnet-4`） |
| `/patch [path]` | 查看工作区 diff；带路径时只显示该文件 |
| `/upgrade [check]` | 检查 / 安装新版本（`check` 只检查） |
| `/cd pin [name]` `/cd unpin <name>` `/cd list` | 目录书签（`~/.opentmd/bookmarks.json`），`/cd <name>` 直接跳转 |
| `/copy code [N\|all]` | 复制最近回复中的第 N 个代码块（默认第 1 个，`all` 全部） |
| `/context prompt` | 查看当前系统提示全文 |
| `/look <id\|序号>` | 切换到指定会话（隐藏命令） |
| `/findings` | 列出 `report_finding` 收集的审查发现（按严重级别） |
| `/recall <关键词>` | 在已保存会话中检索命中消息（最多 15 条） |
| `/architecture [depth]` | 仓库结构概览：语言构成、清单文件、入口点与目录树（默认深度 2） |

### 后台会话

在同一终端里并行维护多个会话，互不打断（后台会话不参与渲染，切回时恢复上下文）。

| 命令 | 说明 |
|------|------|
| `/bg` | 当前会话压入后台，并新建前台会话 |
| `/bg list` | 列出后台会话（编号从 1 开始） |
| `/bg <N>` | 恢复第 N 号后台会话为前台 |
| `/bg drop <N>` | 丢弃第 N 号后台会话 |

`/background` 是 `/bg` 的完整拼写别名。Agent 运行中不允许切换会话。

### 命令别名

以下别名与主命令等价（便于从 AtomCode 迁移习惯）：

| 别名 | 等价命令 |
|------|----------|
| `/new` | `/session` |
| `/usage` | `/cost` |
| `/q` | `/quit` |
| `/reasoning` | `/effort` |
| `/autonomy`、`/auto` | `/auto-run` |
| `/transcript` | `/save`（导出为 Markdown；`/transcript [file]` 与 `/save [file]` 完全等价） |
| `/name` | `/rename` |
| `/background` | `/bg` |
| `/app`、`/desktop` | `/webui` |
| `/sync` | `/reload` |
| `/setup` | `/onboarding` |
| `/select` | `/mouse` |

### 输入前缀

| 前缀 | 行为 |
|------|------|
| `!cmd` | 本机执行 shell 命令，输出只显示在 TUI，不进入模型上下文 |
| `$name args` / `¥name args` | 已知 Skill 时改写为 `/skills name args` |
| `@path` | 文件路径补全 |

## 使用示例

```bash
# 交互模式
cd my-project && opentmd

# Headless
opentmd -C ./my-project -p "运行 go test 并总结"
opentmd --prompt-file task.txt -v

# 继续上次对话
opentmd -c

# CI/CD 或评测：自动批准所有工具调用
opentmd -y -p "运行全量测试并生成覆盖率报告"
opentmd -y --prompt-file ci-task.txt

# Daemon + API 探测
opentmd daemon --port 13456 &
curl -s http://127.0.0.1:13456/config | jq .
```

## 退出码

| 退出码 | 说明 |
|--------|------|
| 0 | 正常退出 |
| 1 | 一般错误 |
