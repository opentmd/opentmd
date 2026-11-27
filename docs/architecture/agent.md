# Agent 编排系统

## 概述

Agent 是 OpenTMD 的核心编排器，位于 `internal/agent/`，负责接收用户输入、拼装上下文、调用模型、决策和执行工具、汇总回复的多步循环。

## 核心结构

```go
type Agent struct {
    cfg     *config.Config   // 配置引用
    prov    llm.Provider     // LLM Provider
    session *session.Store   // 事件日志会话存储
    tools   *tool.Runtime    // 工具 + 审批/Hook/LSP/MCP/代码图/文件历史
    hooks   *hook.Executor
    usage   *UsageStats

    memoryGlobal, memoryProject, memoryLocal *memory.Store
    mode            atomic.Value // plan | ask | edits | auto
    promptMu        sync.Mutex
    promptFragments []PromptFragment
    steerMu         sync.Mutex
    steerCh         chan string
    steerActive     bool
    telemetry       *telemetry.Recorder
}
```

## 执行流程

```
用户输入（TUI busy 时可 Steer）
    ↓
UserPromptSubmit hook（可阻止/改写）
    ↓
Session 事件日志 → ProviderMessages（投影）
    ↓
拼装消息列表 [历史 + 用户输入]
    ↓
runLoop:
  ├─ 轮次开始：取出 steer 队列并入 user 消息
  ├─ provider.Chat() 发送请求
  ├─ 检测响应中的 tool_calls
  │   ├─ 有 → 整批只读安全则并发，否则串行
  │   │      → Runtime.Execute（plan/repair/hooks/审批/handler/post）
  │   │      → 结果按调用顺序回填 + loop guard + step budget
  │   └─ 无 → TurnResult{Content, StopReason: complete}
  └─ 流式输出 chunk 到 onChunk 回调
    ↓
成功：保存 user + steered + assistant 到 <id>.events，更新 <id>.index
    ↓
返回 TurnResult
```

## 回合终态（`turn.go`）

`ChatTurn` 返回 `TurnResult{Content, StopReason, Err, Steered}`，`ChatWithStatus` 只是保留旧签名的薄包装。

| StopReason | 含义 |
|---|---|
| `complete` | 模型给出最终回复 |
| `max_iterations` | 步数预算耗尽 |
| `canceled` | 调用方通过 context 取消 |
| `provider_error` | 请求或流式响应失败 |
| `blocked` | `UserPromptSubmit` hook 拒绝输入 |
| `session_error` | 回复无法写入会话 |

daemon 的 `done` SSE 事件携带 `stop_reason`；TUI 用同一结果更新界面。

## 只读工具并行执行（`tool_exec.go`）

同一条 assistant 消息里的多个工具调用，只有在**全部**满足以下条件时才并发执行：工具未在 plan 模式被禁用、`Registry.ParallelSafe` 为真（默认白名单为 `read_file` / `grep` / `glob` / `list_directory` / 代码图 / `web_*` / `fetch_output` / `use_skill` / `diagnostics` 等只读工具）、且权限检查为 `AutoApprove`（并发弹审批会与 UI 争用）。

- 任一调用是写工具、MCP 工具或需要审批 → 整批退化为原来的串行执行。
- 并发结果按**原始调用顺序**回填，loop guard / 步数预算在结果回收后按序记账。
- 单条消息只有一个调用时不做并发。

## Steer（运行中追加消息）

`Agent.Steer(text)` 把新消息放入当前回合的队列；`runLoop` 在每轮请求模型之前取出队列，作为 user 消息追加到对话末尾。TUI 在 `busy` 时提交普通文本即走此路径（斜杠命令仍要求先取消）。回合成功结束后，steer 消息按原顺序作为 user 消息写入 session。

## 步数预算（对齐 atomcode 每回合轮次上限）

`internal/agent/budget.go`：每回合轮次上限从 `agent.max_iterations` 起步（**默认 0 = 不限制**，对齐 AtomCode `coding.max_rounds`）。当 `max_iterations > 0` 时，每成功修改一个不同文件（`edit_file` / `write_file` / `search_replace` / `apply_patch`）加 3 轮，上限 `max(base, 100)`。环境变量 `OPENTMD_TURN_MAX_ROUNDS` 覆盖为固定上限，`0` 表示不限制。超限返回 `agent exceeded max iterations`。

## System Prompt

`buildSystemPrompt`（`prompt.go`）现在由 `PromptFragment` 登记组装，而不是硬编码拼接：

| Priority | Fragment |
|---:|---|
| 0 | base persona |
| 10 | 工作目录 |
| 20 | mode（plan/ask/auto） |
| 30 | 回复语言 |
| 40 | 技术栈 |
| 50 | 项目指令（OPENTMD.md/CLAUDE.md） |
| 60 | Rules |
| 70 | Specs |
| 80 | Skills |
| 90 | Agents |
| 100 | Memory |

- 排序键为 `(Priority, Name)`，与登记顺序无关，提示词字节稳定，利于前缀缓存。
- `Agent.RegisterPromptFragment(f)` 可插入自定义片段（同优先级按名称排序）。
- `SystemPromptPreview()` 与真实请求使用同一份组装结果。
- `describe_self` 工具向模型返回当前装配：模型/模式、可见工具、Skills、MCP、Rules、Agents、三层记忆数量与 session 事件日志路径，避免把易过时信息写死进提示词。

Agent 预设系统提示词，定义 AI 助手的角色和行为准则：

```text
You are OpenTMD, an AI coding assistant running in the user's terminal.
You can autonomously read files, list directories, and run shell commands
using the provided tools.
```

规则包括：
- 先分析再行动；优先使用只读工具，安全的只读调用可以批量并行
- 所有路径相对于用户工作目录
- 工具失败时解释错误并尝试替代方案
- 不编造文件内容或命令输出

## 流式处理

`ChatTurn()` / `ChatWithStatus()` 接受 `StreamHandler` 回调，每个流式 chunk 都会触发回调；
`llm.CollectStream` 合并 tool delta，执行 256 槽位 / 2 万增量上限，并在 `finish_reason`
或 `[DONE]` 时结束。

## 非交互模式

`ChatToWriter()` 封装 `Chat()`，直接将流式输出写入 `io.Writer`（如 stdout），用于 Prompt 模式。

## Session 操作

Agent 暴露 Session 操作接口供 TUI 调用：

| 方法 | 功能 |
|------|------|
| `Session()` | 获取当前 Session 存储 |
| `ClearSession()` | 新建空会话 |
| `LoadSession(id)` | 重放事件日志并切换 |
| `ListSessions()` | 列出所有会话 |
| `NewSession()` | 新建会话 |
| `RenameSession(title)` / `ForkSession()` | 重命名 / 分叉 |
| `TurnCount()` / `RewindTurns(n)` | 真实轮次数 / 对话 + 文件按轮回退 |
| `UndoLastTurn()` | 撤销最近一次文件修改 |
| `Usage()` / `ResetUsage()` | token 统计 |
| `SystemPromptPreview()` | 下一轮将要发送的系统提示 |
| `Findings()` / `FindingsSummary()` | `report_finding` 收集的审查结果 |

## 子 Agent（`task` 工具）

`internal/agent/subagent.go`：主 agent 可用 `task {description, prompt, agent?}` 把一次独立任务委派给子 agent。

- 子 agent 拥有**全新上下文**（只看到 `prompt`），只能使用只读工具白名单（`read_file` / `grep` / `glob` / `list_directory` / 代码图 / `web_*` / `git_status` / `fetch_output` / `diagnostics`），不能改文件、跑 shell，也不能再派生子 agent。
- 工具调用仍走 `Runtime.Execute`（权限、Hook、参数修复照常生效），最多 15 轮；轮数用尽时强制要求基于已有发现给出报告。
- 只有最终报告回到主上下文；token 用量计入会话 `/cost`。
- 目前是单层委派（子 agent 不能再派生子 agent）；`task` 一次只跑一个子 agent，需要并行多个 Agent 时用 `/team`。

### 自定义 Agent（`internal/agentdef`）

- 定义文件 `<dir>/<name>.md`，frontmatter `name` / `description` / `tools` / `model`，正文作为子 agent 系统提示词（追加统一的“子 agent 报告”约束）。
- 加载顺序：`~/.opentmd/agents` → 从根目录到工作目录每级的 `.claude/agents`、`.opentmd/agents`；同名后者覆盖前者。每次 `task` 调用与每轮构建提示词时重新读取。
- `tools` 省略 = 上述只读白名单；列出则替换白名单，`*` 表示全部工具；`task` 始终不可用（禁止嵌套）。写文件 / shell 仍经 `Runtime.Execute` 的权限审批与 plan 模式拦截。
- `model` 省略或 `inherit` 使用当前模型，否则以同一 provider 请求该模型。
- Agents 列表以 “Available Agents” 段注入主系统提示词；TUI `/agents` 查看。

### Team 并行（`/team`）

`Agent.RunTeam(ctx, prompt, names, onStatus)`（`internal/agent/commands.go`）把同一
`prompt` 分发给多个自定义 Agent **并行**执行，再把各自的报告汇总回主上下文：

```
/team                 # 不指定则使用全部已加载 Agent
/team @reviewer,@tester 审查这次改动
```

- 并行模型：每个 Agent 一个 goroutine，共享 `WaitGroup`，报告按**选择顺序**写回
  `[]TeamReport`，而不是完成顺序，保证输出稳定。
- 每个 Agent 走 `runIsolated`，与 `task` 相同的全新上下文、只读工具白名单与 15 轮上限；
  `model` 字段可让不同 Agent 使用不同模型（同一 provider）。
- 任一 Agent 失败不会中止其它 Agent：失败项在汇总里以 `failed: …` 呈现，函数同时返回
  聚合错误（TUI 会显示失败名单）。
- 未定义任何自定义 Agent 时报错并提示创建 `.opentmd/agents/<name>.md`。
- 输出格式：每个 Agent 一节 `## <name>` + 报告正文，最终由主 agent 决定如何转述。

## Rules（`internal/rules`）

- `<dir>/**/*.md`，以相对路径（去 `.md`）为名；frontmatter `description`、`paths`/`globs`（仅说明适用文件范围）、`disabled`。
- 加载顺序同 Agents（`rules` 目录）；同名覆盖，`disabled: true` 或空正文会移除已加载的同名 Rule。
- 每轮以 “## Rules” 段注入系统提示词（项目指令之后），单文件 64 KiB、总计 256 KiB 上限。TUI `/rules [name]` 查看。

## Skills（`internal/skill`）

- 定义：`SKILL.md` + 一行式 frontmatter（`name` / `description` / `user-invocable`），正文是模板，`$ARGUMENTS` 做单次替换。
- 加载来源（低 → 高优先级）：插件 `skills/` → 各级 `.claude/skills`、`.agents/skills` → `.atomcode/skills` → 用户 `~/.opentmd/skills` → 项目 `.opentmd/skills`；同名高优先级覆盖。
- 名称校验：1–64 字节，仅 `[A-Za-z0-9._-]`；不合法时回退目录名，仍不合法则跳过。
- `user-invocable: false` 会从 TUI `/skills` 菜单隐藏，但模型仍可在提示词中看到。
- “Available Skills” 段预算 **8000 字节**：先保证所有名称可见，剩余预算按优先级分配给描述；超出时提示 `run /skills`。
- `use_skill` / `Expand` 会在正文前插入 `<system-reminder>`，告知技能安装目录，便于解析 `scripts/`、`references/` 相对路径。
