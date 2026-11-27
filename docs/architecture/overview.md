# 架构概览

## 整体架构

OpenTMD-Cli 采用**模块化单体架构**，所有功能编译成单个 Go 二进制文件。

```
┌───────────────────────────────────────────────────────────┐
│                    cmd/opentmd                             │
│                   (Cobra CLI 入口)                          │
├───────────────────────────────────────────────────────────┤
│                    agent (编排器)                           │
│  ┌──────────┐ ┌──────────┐ ┌──────────────┐              │
│  │ provider  │ │ session  │ │   tool(s)    │              │
│  │ (LLM调用)  │ │ (会话管理) │ │ (read/write/  │              │
│  │           │ │          │ │  grep/bash…)  │              │
│  └──────────┘ └──────────┘ └──────────────┘              │
│  ┌──────────┐ ┌──────────┐ ┌──────────────┐              │
│  │ memory   │ │  hook    │ │  skill       │              │
│  │ (持久记忆) │ │ (钩子系统) │ │ (技能模板)    │              │
│  └──────────┘ └──────────┘ └──────────────┘              │
│  ┌──────────┐                                             │
│  │compaction│  /compact 对话压缩                           │
│  └──────────┘                                             │
├───────────────────────────────────────────────────────────┤
│     tui (Bubble Tea)   │   daemon (HTTP SSE)             │
│     setup (设置向导)    │   mcp (外部工具)                 │
│     config (TOML配置)   │   lsp (语言服务器)               │
├───────────────────────────────────────────────────────────┤
│               Go 标准库 + 第三方依赖                        │
└───────────────────────────────────────────────────────────┘
```

## 数据流

### 交互模式 (TUI)

```
用户输入 → TUI（运行中可 steer）
         → Agent.ChatTurn(ctx, input)
           → Hook: UserPromptSubmit（可阻止/改写）
           → Session 事件日志投影为历史消息
           → buildSystemPrompt(PromptFragment 列表：
               base → workdir → mode → language → stack →
               instructions → rules → specs → skills → agents → memory → extras)
           → Provider.Chat() 流式（CollectStream）
           → 检测 tool_calls
             → Runtime.Execute 中间件链：
                 plan → repair/coerce → PreToolUse hooks → 权限/审批 →
                 handler → 输出外存/LSP/代码图/PostToolUse
             → 整批调用均为并行安全且免审批时并发，结果按调用顺序回填
             → loop guard + step budget；下一轮开始前合并 steer
           → TurnResult{Content, StopReason, Err, Steered}
         → 成功：AddMessage(user/steer/assistant) → <id>.events + <id>.index
         → 流式渲染 + doneMsg(stop)
```

### Prompt 模式 (非交互)

```
opentmd -p "prompt"
         → Agent.ChatToWriter() → ChatTurn（同上）
         → 输出到 stdout；错误经 llm.ProviderError 结构化返回
```

### Daemon 模式 (HTTP SSE)

```
POST /chat
  → 按 session_id 查找/创建 Agent（调用方应避免对同一 session 并发 /chat）
     → Agent.ChatTurn（同上）
       → SSE: session → text/tool_start/lsp_connect/permission_request*
               → error? → done(stop_reason)
  → 审批：POST /permission/respond {approval_id|request_id}，一次性认领
GET /、/webui → internal/webui 单页工作台（同一 SSE 契约）
```

## 核心设计约束

1. **会话日志是真相**：`<id>.events` 追加事实，`<id>.index` 是提交点；`Session.Messages`
   只是重放投影，`/compact`、`/rewind` 都写 `replace` 事件而不改写历史。
2. **回合终态显式**：所有前端消费同一个 `TurnResult{Content, StopReason, Err, Steered}`；
   Provider、取消、预算耗尽不靠字符串匹配。
3. **工具失败即观察**：handler 错误以 `error: …` 工具结果回传模型；审批拒绝、
   plan 拦截同样在结果中解释，不 panic。
4. **提示词可登记、可复现**：`PromptFragment` 按 `(Priority, Name)` 稳定排序；
   `SystemPromptPreview()` 与实际请求同源，利于前缀缓存与排障。
5. **凭据不入可打印配置**：环境变量 key 只进内存，`Save()` 跳过；config.toml 0600，
   CLI/daemon 只显示掩码。
6. **前端只认协议**：TUI / headless / daemon / WebUI / IDE 只通过 Agent API 或
   HTTP+SSE 驱动；`internal/daemon` 禁止导入 provider/deepseek（源码契约测试）。

## 模块职责

| 模块 | 职责 |
|------|------|
| `cmd/opentmd` | Cobra CLI 入口，命令注册（login/config/daemon/mcp） |
| `internal/config` | TOML 配置读写，Provider 预设，LSP 配置 |
| `internal/llm` | LLM 类型定义与 Provider 接口 |
| `internal/provider` | Provider 工厂（OpenAI 兼容 / Ollama） |
| `internal/deepseek` | OpenAI 兼容 HTTP 客户端（流式/非流式） |
| `internal/agent` | Agent 多步循环编排，PromptFragment 构建，记忆注入，子 Agent / `/team`，`describe_self` |
| `internal/compaction` | `/compact` 计划（sacred floor）与 LLM 摘要 |
| `internal/tool` | 工具注册表、执行运行时、权限钩子 |
| `internal/fileio` | 文件读取（大文件截断 skeleton） |
| `internal/shell` | Shell 命令执行（超时、nohup、安全拦截） |
| `internal/session` | 会话持久化（追加式 `.events` 日志 + `.index` 提交点） |
| `internal/setup` | 首次启动配置向导 |
| `internal/tui` | Bubble Tea TUI（聊天、斜杠命令、模态框、`ask_user` 弹窗） |
| `internal/dap` | Debug Adapter Protocol 客户端（帧编解码 + 请求/事件关联；**未接线**，见 [DAP](dap.md)） |
| `internal/bookmark` | 目录书签（`/cd pin`，`~/.opentmd/bookmarks.json`） |
| `internal/memory` | 持久记忆（本机 / 项目 / 全局三层 memory.md） |
| `internal/telemetry` | 可选匿名遥测（默认关闭、脱敏、NDJSON 队列） |
| `internal/i18n` | CLI 面向人的 zh/en 文案（MsgID + 穷尽检查） |
| `internal/webui` | daemon 内嵌浏览器工作台（SSE 聊天 + 审批弹窗） |
| `internal/hook` | Hooks 系统（PreToolUse/PostToolUse/UserPromptSubmit） |
| `internal/skill` | Skills 系统（SKILL.md 模板加载） |
| `internal/agentdef` | 自定义子 Agent 定义（agents/*.md） |
| `internal/rules` | Rules 加载（rules/**/*.md，注入系统提示） |
| `internal/frontmatter` | skill/agent/rule 共用的轻量 frontmatter 解析 |
| `internal/daemon` | HTTP SSE Daemon 服务 |
| `internal/mcp` | MCP 客户端（stdio 传输） |
| `internal/lsp` | LSP 客户端（gopls/rust-analyzer/tsserver/pylsp） |
| `internal/diagnostics` | LSP 实时诊断收集 |
| `internal/semantic` | tree-sitter 多语言符号分析 |
| `internal/graph` | Go 代码图谱索引（trace_callers/trace_callees/find_references/trace_chain/blast_radius/file_dependencies） |
| `internal/grep` | 正则搜索代码 |
| `internal/glob` | 文件模式匹配 |
| `internal/permission` | 权限审批（AutoApprove/RequireApproval） |
| `internal/trust` | 工作目录信任管理 |
| `internal/pricing` | Token 费用估算 |
| `internal/web` | 网络工具（web_search / web_fetch） |
| `internal/filehistory` | 按轮次记录文件备份（/undo、/rewind 恢复） |
| `internal/pathutil` | 路径解析工具 |
| `internal/plugin` | 插件包（`plugin.json` 声明 skills / agents / rules） |
| `internal/spec` | 固定 Spec 文档注入系统提示（`/spec pin`） |
| `internal/migrate` | 从其它 AI 工具导入资产（`/import`） |
| `internal/schedule` | 定时任务存储与调度（`~/.opentmd/schedule.json`） |
| `internal/worktree` | git worktree 管理（`/worktree`） |
| `internal/quality` | 项目质量检查命令执行（`/quality`） |
| `internal/updater` / `internal/upgrade` | 升级清单检查 / Release 资产下载与原子替换 |
| `internal/project` | 项目指令加载，技术栈检测 |
| `internal/cliname` | CLI 名称工具 |
| `internal/version` | 构建期注入的版本号（daemon `/health` 等） |
| `extensions/vscode-opentmd` | VS Code 扩展（daemon HTTP/SSE 前端，见 [IDE 扩展](ide-extensions.md)） |
