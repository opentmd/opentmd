# atomcode-harness 概述

> 本文基于 `/home/jiahua/Desktop/ETC/atomcode/crates/atomcode-harness` 源码的只读阅读写成。路径都相对于该 crate，行号以阅读时的版本为准。拿不准的地方标了“待确认”。
> 姊妹文档：[02-kernel.md](./02-kernel.md)（中立 agent 循环与会话词汇）、[03-plexus.md](./03-plexus.md)（行/插件装配框架）。

`atomcode-harness` 把 AtomCode 的 coding agent 拆成一棵插件树，按配置树重新组装（`src/lib.rs` 头注释）。它和 `atomcode-coding` 中的旧写法逐项对应：

| atomcode-coding 的写法 | harness 中的对应物 |
|---|---|
| `Agent::builder()` 链式调用 | 配置树中的一行（row） |
| kernel 的 `Agent` 循环 | `agent-loop` 行（`plugins/agent_loop.rs`） |
| 审批 middleware | `tools/execute` waterfall 上的监听器 |
| persona 字符串 | 贡献给 `system-prompt` 行的片段 |
| 换 provider | `[[patch]] id = "llm"` |

规模：`src/*.rs` 约 8.3k 行，`src/plugins/` 约 24.7k 行，共 38 个 `plexus_service!` 缝、约 22 个 `plexus_event!` 事件、`plugins::catalog()` 中 91 个插件类型、21 个集成测试文件（约 236 个 `#[test]`/`#[tokio::test]`）。

---

## 1. 职责与定位

harness 做三件事：

1. **定义缝**（`src/seams.rs`）。每个可替换的能力是一个服务键，包括 `llm`、`tools`、`approval`、`sessions`、`agent-loop`、`ui` 等，并标注 `Core`（宿主提供、不可替换）或 `Seam`（可替换的插槽）。
2. **定义 turn 的扩展事件**（`src/events.rs`）。循环只负责派发这些事件，不关心谁在监听。审批、参数修复、结果截断、追踪、持久化都是监听器。
3. **提供全部默认实现和装配数据**：
   - `src/plugins/*` 中的 91 个插件；
   - `src/bundle.rs` 中用 TOML 字符串写成的 bundle；
   - `src/profile.rs` 中的 profile 叠加规则；
   - `src/launch.rs` 中所有启动器共用的 CLI 解析和挂载流程。

harness **不使用** kernel 的 `Agent` 循环。它的循环是 `plugins/agent_loop.rs` 中的 `PluginAgentLoop`，只借用 kernel 的类型词汇，包括 `Message`、`SessionEvent`、`ToolCall`、`ModelRequest`、`AgentCommand`/`AgentEvent`、`AgentStatus` 和 `StopReason`。

ADR 0023 记载，产品装配（coding `runtime.rs:7768`，待确认行号）会禁用 harness 的 `subagent-in-process` 和 `team-in-process`，改挂 coding 自己的 task/team 实现。后者仍使用 kernel 的 `Agent::builder()`。因此产品里**两套循环并存**：
- 前台会话走 harness 循环；
- coding 的委派子任务走 kernel 循环。

两者共享同一份 `SessionEvent` 词汇，以及 ADR 0024 规定的同一种会话日志权威。

一句话定位：**kernel 定义词汇，plexus 负责装配，harness 提供产品形态的默认插件树。**

---

## 2. 依赖图位置

```
            atomcode-config (distribution 常量、stable_project_hash、config.toml)
                   │
atomcode-kernel ───┼──► atomcode-capabilities (具体工具、world::LocalFs、ProductDirs、approval 存储…)
 (词汇/类型)        │                 │
                   ▼                 ▼
             atomcode-plexus ──► atomcode-harness  ◄── atomcode-tui (ui-tui2 行由 atui 挂载)
              (装配框架)               │               atomcode-coding (产品 host：禁用部分行、换 task/team)
                                      ▼
                              CLI 入口 (`harness`/`atui`/`atomcode --tui`，见 ADR 0018 §5)
```

- 上游依赖：`atomcode-kernel`（`message`、`session`、`event`、`agent`、`clock`、`stream`、`tool`、`request`）、`atomcode-plexus`（`App`、`Context`、`Plugin`、`plexus_service!`、`plexus_event!`、`Disposable`、`ConfigTree`、`Layer`）、`atomcode-capabilities`（工具实现、`ProductDirs`、`ArtifactStore`、`PermissionStore`、`LocalFs`）、`atomcode-config`（`distribution::{HOME_DIR_NAME, PROJECT_DIR_NAME}`、`util::stable_project_hash`）。
- 下游依赖：`atomcode-tui`（TUI 前端行和 `atui`）、`atomcode-coding`（产品 host）、daemon/WebUI。后两者通过 `ui-handle` 行使用 `AgentCommand`/`AgentEvent` 协议。

---

## 3. 模块地图

### 3.1 `src/` 顶层

| 文件 | 行数 | 职责 |
|---|---:|---|
| `lib.rs` | 127 | 模块声明；`home()`（`$ATOMCODE_HOME`，否则 `~/.atomcode`）；`product_dirs(ctx)`；`create_agent`/`drive`/`run_turn` 便捷入口；`REASONING_EFFORT_ROW` |
| `seams.rs` | 1354 | 38 个服务键（缝）及其 trait：`AgentLoop`、`ApprovalPolicy`、`Compaction`、`SessionPersistence`、`UserQuestions`、`UserInterface`、`Control`、`Subagents`、`ToolDriver` 等；`Aspect`/`Descriptions`（`describe_self` 的数据源） |
| `events.rs` | 562 | turn 扩展事件：`turn/*`、`agent/*`、`tools/*`、`assistant/*`、`session/event` |
| `agent.rs` | 1404 | 一等公民的 Agent：`Inbox`、`MessageOrigin`、`InboxItem`、`Agent` 生命周期、`Agents` 注册表；task-local `CURRENT`，表示当前 turn 所属的 agent |
| `session.rs` | 695 | `SessionLog`（只追加的事实流）、`commit`、`apply_compaction`、`ProjectionUnit`/`SessionProjections`、`assert_model_visible_is_logged`；`pub use atomcode_kernel::session::*` |
| `bundle.rs` | 999 | 内置装配：`INFRA`/`DEFAULTS` 等 TOML 片段、`BUNDLES`、`PROFILES`、`ui_overlay`、`resume_overlay`、`tree()` |
| `profile.rs` | 275 | profile 叠加顺序；`$ATOMCODE_HOME/profiles/<name>.toml` 优先于内置定义 |
| `launch.rs` | 584 | 所有启动器共用的 flag 解析、preflight、mount、inspect、hand_over |
| `model_source.rs` | 569 | 模型来源的问与答（`Want`/`ModelEndpoint`）；`ConfigAndEnv` 读取 `config.toml` 和 `ATOMCODE_*` 环境变量 |
| `seam_map.rs` | 312 | 从代码生成能力图（`--dump-seams` / `--dump-seams-mermaid`） |
| `commands.rs` | 433 | `CommandCatalog`：前端可以执行、模型看不到的命令（ADR 0021 §10） |
| `control.rs` | 138 | `control` 缝的宿主实现：运行中执行 `patch`/`dump`/`audit`/`rows` |
| `feed.rs` | 370 | 面向订阅者的会话推送：描述、状态、成员变化、从某个 seq 起的事实；历史与实时事件之间不重不漏 |
| `tail.rs` | 107 | 给单次请求附加“尾巴”（提醒、催促），链路返回前再摘掉，防止重试时重复追加 |
| `exec.rs` | 261 | 执行单个工具调用的自由函数，供循环、并行调度器和远程执行器共用，都经过 `tools/execute` |
| `diagnostics.rs` | 50 | 只记录元数据的阶段计时，不接收提示词或命令输出 |

### 3.2 `src/plugins/` 文件

| 文件 | 行数 | 文件 | 行数 |
|---|---:|---|---:|
| handle.rs | 2625 | team.rs | 2393 |
| agent_loop.rs | 2011 | capabilities.rs | 1966 |
| loop_policy.rs | 1963 | recovery.rs (+recovery/progress.rs 214) | 1016 |
| image_budget.rs | 978 | llm.rs | 977 |
| subagent.rs | 931 | policy_rows.rs | 811 |
| policy.rs | 750 | session_title.rs | 734 |
| truncation.rs | 616 | session.rs | 590 |
| compaction.rs | 571 | ui.rs | 499 |
| self_knowledge.rs | 478 | ui_jsonrpc.rs | 440 |
| ui_web.rs | 439 | ask.rs | 388 |
| recall.rs | 387 | tools.rs | 365 |
| todo_reminder.rs | 351 | registries.rs | 293 |
| skill_permissions.rs | 244 | world_tools.rs | 227 |
| world.rs | 166 | tool_exec.rs | 162 |
| mod.rs（catalog） | 150 | spec.rs | 142 |
| reasoning_effort.rs | 139 | persona.rs | 137 |
| opener.rs | 117 | product_dirs.rs | 106 |
| trace.rs | 97 | skill_auto_load.rs | 92 |
| findings.rs | 79 | agents.rs | 39 |

`skill_auto_load` 不在 catalog 中注册为独立的行。它由 `SkillsPlugin::apply` 调用 `super::skill_auto_load::mount(ctx, registry, row.auto_load)` 挂载（`capabilities.rs:178`），属于 `skills` 行的子功能。

---

## 4. 缝清单（`src/seams.rs:25-65`、`:1354`）

`plexus_service!(Key => Type, "id", Core|Seam, "说明")`。`Core` 表示框架或宿主持有的注册表，通常只有一个提供者，不打算替换；`Seam` 表示可以替换的实现插槽。

| 缝 id | 类型 | 模式 | 含义 | 默认提供者（行） |
|---|---|---|---|---|
| `product-dirs` | `ProductDirs` | Core | 用户目录树和项目目录名 | `product-dirs` |
| `llm` | `dyn LlmProvider` | Seam | 对话模型适配器 | `llm-atomcode-config`（行 id `llm`） |
| `llm-utility` | `dyn LlmProvider` | Seam | 副调用模型，用于生成标题、摘要、建议 | `llm-utility-openai-compat` / `-selected` / `-replay` |
| `llm-delegated` | `dyn LlmProvider` | Seam | 委派 agent 继承对话模型时使用的模型（便于宿主单独计费） | 宿主提供（待确认） |
| `models` | `dyn Models` | Seam | 宿主能构造的全部模型，供子 agent 换模型 | 宿主提供 |
| `tools` | `ToolBox` | Core | 实时工具目录 | `tools` |
| `output-artifacts` | `ArtifactStore` | Core | 超长输出的落盘存储和 `fetch_output` | `tool-output-artifact` |
| `system-prompt` | `PromptRegistry` | Core | 有序的提示词片段 | `system-prompt` |
| `commands` | `CommandCatalog` | Core | 人在前端可执行的命令 | `commands` |
| `operations` | `Descriptions` | Core | 每行的自述，`describe_self` 被调用时才读取 | `operations` |
| `sessions` | `SessionLog` | Core | **本 realm 所属 agent** 的只追加日志 | `Agents::create` 写入 realm |
| `session-defaults` | `SessionDefaults` | Core | 前端自己的 agent 使用哪个会话 id、是否 resume | `session` |
| `session-projections` | `SessionProjections` | Core | 对日志做增量折叠 | `session-projection` |
| `session-persistence` | `dyn SessionPersistence` | Seam | 持久化存储 | `session-persistence-jsonl` |
| `skills` | `SkillRegistry` | Core | Markdown skill 目录 | `skills` |
| `code-index` | `CodeIndex` | Core | 懒构建的代码图 | `code-graph` |
| `fs` | `dyn FileSystem` | Seam | 某个执行世界的文件视图 | `fs-local` / `fs-readonly` |
| `shell` | `dyn Shell` | Seam | 某个执行世界的 shell | `bash-local` |
| `opener` | `dyn Opener` | Seam | 向人展示文件或 URL | `opener-local` |
| `compaction` | `dyn Compaction` | Seam | 历史压缩策略 | `compaction-tail` / `compaction-summary` |
| `session-title` | `dyn SessionTitle` | Seam | 会话命名 | `session-title-first-prompt` / `-model` |
| `user-questions` | `dyn UserQuestions` | Seam | 向人提问 | `user-questions-terminal` / `-unattended` / UI 行 |
| `mcp` | `McpRegistry` | Core | 已连接的 MCP 服务器 | `mcp` |
| `agents` | `Agents` | Core | 存活 agent 注册表 | `agents` |
| `ui` | `dyn UserInterface` | Seam | 交互前端 | `ui-*` 行 |
| `wall-clock` | `dyn WallClock` | Seam | 提交时间戳的时钟 | 缺省时用 `SystemWallClock`（`agent.rs` create） |
| `control` | `dyn Control` | Core | 运行中重新配置树 | 宿主（launcher） |
| `findings` | `dyn Findings` | Seam | 结构化发现的收集处 | `tool-report-finding` |
| `subagents` | `dyn Subagents` | Seam | 委派给子 agent | `subagent-in-process` |
| `agent-loop` | `dyn AgentLoop` | Seam | turn 驱动器 | `agent-loop` |
| `approval` | `dyn ApprovalPolicy` | Seam | 某次工具调用能否执行 | `approval` / `approval-interactive` |
| `agent-handle` | `dyn AgentHandleSource` | Seam | 驱动协议 handle | `ui-handle` / `ui-handle-questions` |
| `modes` | `Modes` | Core | 人在会话中切换的开关（plan、accept edits） | 宿主 / handle（待确认） |
| `tool-driver` | `dyn ToolDriver` | Seam | 运行中的工具能触达的前端能力：进度行、结构化提问 | `ui-handle*` |
| `delegation-lane` | `DelegationLane` | Core | 委派 agent 能写入的范围，挂在它自己的 realm 上 | team/task 创建时写入 |
| `grants` | `dyn PermissionStore` | Core | 会话中“总是允许”的记忆，由宿主保管 | 宿主 |
| `project-rule-store` | `dyn ProjectRuleStore` | Core | 宿主持有的项目精确审批规则 | 宿主 |
| `shell-execution-observer` | `dyn ShellExecutionObserver` | Seam | 前台进程完成回执（只读） | 宿主（`seams.rs:1354`） |

`model_source.rs` 头注释提到的 `ModelSourceSvc`，在 `seams.rs` 顶层 `plexus_service!` 列表里没有直接搜到，可能用其他宏形式声明，或已改名（待确认）。

### 4.1 主要 trait 签名（`seams.rs`）

```rust
// :1156
pub trait AgentLoop: Send + Sync { async fn drive(&self, agent: &Agent) -> TurnOutcome; }
// :1174
pub trait ApprovalPolicy: Send + Sync { async fn decide(&self, call: &ToolCall, tool: &Arc<dyn Tool>) -> Decision; }
// :908
pub trait Compaction: Send + Sync {
    fn describe(&self) -> String;
    async fn compact(...);  async fn compact_attempt(...);
    fn calls_model(&self, log: &SessionLog, ask: &CompactionAsk) -> bool { .. }
}
// :725
pub trait SessionPersistence: Send + Sync {
    fn location(&self, session_id: &str) -> Option<String>;
    async fn begin(&self, header: &SessionHeader) -> Result<(), String>;   // 默认空实现
    async fn header(&self, id: &str) -> Result<Option<SessionHeader>, String>;
    async fn append(&self, id: &str, events: &[LoggedEvent]) -> Result<(), String>;
    async fn load(&self, id: &str) -> Result<Vec<LoggedEvent>, String>;
    async fn list(&self) -> Result<Vec<String>, String>;
    async fn children(&self, parent: &str) -> Result<Vec<SessionHeader>, String>;
    async fn describe(&self, id: &str) -> Result<Option<SessionSummary>, String>;
}
// :947
pub trait Control: Send + Sync {
    async fn patch(&self, toml: &str) -> Result<String, String>;
    async fn dump(&self) -> String;  async fn audit(&self) -> Vec<String>;
    async fn rows(&self) -> Vec<(String, String, bool)>;
    async fn row_config(&self, id: &str) -> Option<serde_json::Value>;
}
// :985
pub trait UserInterface: Send + Sync {
    fn describe(&self) -> String;
    async fn run(&self, ctx: &Context, initial: Option<String>) -> Result<(), String>;
    fn run_slash(&self, _line: &str) {}  fn say(&self, _text: &str) {}
}
// :1041
pub trait UserQuestions: Send + Sync {
    fn describe(&self) -> String;
    async fn ask(&self, q: &Question) -> Option<String>;
    async fn ask_reply(&self, q: &Question, call_id: Option<&str>) -> QuestionReply { .. }
}
// :1143
pub trait Subagents: Send + Sync { fn describe(&self) -> String; async fn spawn(&self, work: Delegation<'_>) -> SubagentOutcome; }
// :1026
pub trait SessionTitle: Send + Sync { fn describe(&self) -> String; async fn title(&self, log: &SessionLog) -> Option<String>; }
// :1222
pub trait ToolDriver: Send + Sync {
    fn progress(&self, session: &str, call_id: &str) -> ProgressSink;
    fn requester(&self, session: &str) -> Option<Requester>;
}
```

`SessionPersistence` 中部分方法的签名跨多行，这里按 `JsonlStore` 的实现（`plugins/session.rs:337-404`）还原。

---

## 5. 事件清单（`src/events.rs`）

模式说明：`Emit` 是同步广播；`Waterfall` 是洋葱式包装，可以改写或替换结果；`Serial` 依次询问，第一个给出意见的监听器胜出；`Parallel` 并发等待所有监听器。

| 事件 id | 类型名 | 模式 | 载荷 → 返回 | 用途 |
|---|---|---|---|---|
| `session/event` | `SessionEventCommitted` | Emit | `Committed` | 每条提交进日志的事实。持久化、遥测、UI 都监听它 |
| `turn/start` | `TurnStart` | Emit | `TurnStarted{prompt,turn}` | turn 开始 |
| `turn/finishing` | `TurnFinishing` | Parallel | `TurnOutcome` | `TurnEnd` 提交**之前**的最后一次 await，例如等持久化落盘，避免与 undo 竞态 |
| `turn/end` | `TurnEnd` | Emit | `TurnOutcome` | `TurnEnd` 已提交 |
| `assistant/tool-chunk` | `ToolCallChunk` | Emit | `ToolChunk` | 工具调用参数的流式片段。只是短暂信号，不落盘，也不能执行 |
| `assistant/chunk` | `AssistantChunk` | Emit | `Chunk{text,reasoning}` | 文本或推理的流式片段 |
| `assistant/message` | `AssistantMessage` | Emit | `Message` | 完整的助手消息 |
| `tool/result` | `ToolResultEvent` | Emit | `ToolResult` | 工具结果 |
| `delegation/write-refused` | `DelegatedWriteRefused` | Emit | `{session,turn}` | 委派写入被拒的信号，刻意不带路径和参数 |
| `agent/request` | `AgentRequest` | Waterfall | `ModelRequest → Result<ModelResponse, RequestError>` | 包住模型调用。重试、限流、超时、恢复、缓存、回放都在这里实现 |
| `agent/pre-step` | `PreStep` | Waterfall | `StepDecision → StepDecision` | 决定这一步模型看到什么。可以改写或拒绝刚从 inbox 认领的输入 |
| `agent/created` | `AgentCreated` | Emit | `AgentInfo{id}` | agent 已创建 |
| `agent/status` | `AgentStatusChanged` | Emit | `AgentChange` | 状态迁移，只在真正变化时发出 |
| `agent/removed` | `AgentRemoved` | Emit | `AgentChange` | 从注册表移除 |
| `agent/describe` | `DescribeAgent` | Emit | `Describing{Mutex<AgentDescription>}` | 各行写入自己负责的描述字段（ADR 0022 §5） |
| `agent/inbox/claimed` | `InputClaimed` | Emit | `ClaimedInput{agent,receipt,turn,steered}` | 带回执的消息已被某个 turn 收下（ADR 0021 §7） |
| `agent/inbox/withdrawn` | `InputWithdrawn` | Emit | `ClaimedInput` | 消息已被认领，但 turn 在它进日志前被停止 |
| `agent/inbox/inserted` | `InboxInserted` | Emit | `AgentInfo` | inbox 收到新内容，用来唤醒空闲 agent |
| `agent/turn-stopping` | `TurnStopping` | Serial | `TurnProgress → StopReason` | 每轮结束时询问是否停止。轮数预算、时间上限、token 上限都由行实现 |
| `tools/execute-batch` | `ToolsExecuteBatch` | Waterfall | `ToolBatch → Vec<ToolResult>` | 一轮中所有工具调用的调度方式；没有监听器时串行执行 |
| `tools/execute` | `ToolsExecute` | Waterfall | `ToolExec → ToolResult` | 单次工具执行。**拒绝通过返回结果表达，而不是抛错** |

---

## 6. 核心类型签名

### 6.1 Agent 与 Inbox（`src/agent.rs`）

```rust
tokio::task_local! { static CURRENT: Context; }    // :47  当前 turn 所属 agent 的 realm
pub fn current() -> Option<Context>;              // :64
pub async fn as_agent<F: Future>(ctx: Context, f: F) -> F::Output;  // :247

pub struct CreateAgent { /* id, cwd, parent, seed, seed_len, resume, persist, member, setup */ }
impl CreateAgent { new() / root(ctx) / id() / cwd() / parent() / seed() / resume() / persist() / member() / setup() }
pub type Setup = Box<dyn FnOnce(&Context) -> Result<Vec<Disposable>, String> + Send>;

pub type AgentId = u64;
pub enum MessageOrigin { User /*默认*/, Harness, Internal, Peer(AgentId), PeerSession(String) }  // :410
pub enum InboxItem {
    Message { text, origin: MessageOrigin, images: Vec<ImageContent>,
              receipt: Option<CommandId>, context: Option<(String, InjectionOrigin)> },
    Injection { text, origin: InjectionOrigin },
}
pub struct Claimed { message: Option<String>, origin, images, injections: Vec<(String, InjectionOrigin)>, receipt }
pub struct Inbox { .. }  // send / send_from / send_full / send_receipted / send_contextual / inject / claim
                         // claim_injections / withdraw_messages / waiting_from / has_waking_input
pub struct Agent { id, ctx: Context /*realm*/, inbox, session: Arc<SessionLog>, cwd, parent, seed_len,
                   persist, world: Mutex<Vec<Disposable>>, status: RwLock<AgentStatus>,
                   cancel: RwLock<CancellationToken>, interrupted, cancel_ahead, commands, .. }
impl Agent { status / describe / command(AgentCommand) -> bool / is_driven / cancel / interrupt
             settle_cancel / stand_down -> StoodDown / begin_turn -> CancellationToken / end_turn
             commit_between_turns -> Result<_, BetweenTurns> / session / session_id / persist .. }
pub struct Agents { .. }  // create / by_session / get / list / remove / len
```

关键语义：
- **step 与 turn 的区别**（头注释）：
  - step 是一次模型请求加上它引发的工具调用；
  - turn 包含零个或多个 step，在“没有欠账”时结束，即没有待处理的工具结果，inbox 里也没有能唤醒它的输入；
  - 因此 turn 进行中到达的消息会被并入当前 turn，这就是 steer。
- **消息驱动 turn，注入不驱动**：
  - `Message` 会唤醒 agent；
  - `Injection`（记忆、提醒、hook 备注）不会单独开启 turn，只能等真正的消息把它带进来；
  - 这样可以防止后台提醒让空闲 agent 一直产生费用。
- `MessageOrigin::Internal`：harness 催促模型完成它已开始的事。如果模型只用文字回复、没有调用工具，驱动器不会显示这段回复。
- `PeerSession(String)`：来自注册表之外的会话，例如别处启动的任务回来报告。落盘时与 `Peer` 一样写成 `InjectionOrigin::Peer { from: <session id> }`。

### 6.2 `Agents::create`（`agent.rs:1187-1300`）

```
realm = ctx.isolate()                          // 每个 agent 一个 realm（ADR 0014）
session_id = req.id 或 mint_session_id()
header = SessionHeader::new(id); 填 cwd / parent / member；fork 时 header.inherited = seed_len
若 seed 非空、persist 且不是 fork：读取 store 中已有的最大 seq，renumber(seed, max+1)
若 resume 且 seed 为空：从 SessionPersistenceSvc 读 header 和事件（没有持久化服务时报错）
clock = WallClockSvc 或 SystemWallClock
log = SessionLog::with_clock(header, clock); log.restore(seed)
realm.provide::<SessionSvc>(log)               // sessions 缝属于 agent 自己
若有 cwd：realm.provide::<FsSvc>(LocalFs::new(cwd))
setup(&realm)?                                 // 调用方额外挂载的世界（任一步出错都会 dispose 已挂载的部分）
id = next_id + 1；插入注册表；emit AgentCreated
若监听器调用了 reject_creation(reason)：从注册表移除，返回 Err(reason)
```

### 6.3 SessionLog（`src/session.rs`）

```rust
pub use atomcode_kernel::session::*;   // SessionEvent / LoggedEvent / SessionHeader / Committed / SESSION_FORMAT_VERSION(=15)…
pub struct SessionLog { .. }           // :38
impl SessionLog {
    new / with_header / with_clock / id / header / title / next_turn / current_turn / current_turn_start
    append(event) -> SeqNo / record(event) -> (SeqNo, u64)
    events / since(cursor) / last_seq / restore(events) / derive_messages() -> Vec<Message>
    prompt_anchor / set_prompt_anchor / latest_user_text / last_prompt_tokens
}
pub fn commit(ctx: &Context, log: &SessionLog, event: SessionEvent) -> SeqNo;   // :432 追加并 emit session/event
pub fn apply_compaction(..);                                                   // :459
pub fn assert_model_visible_is_logged(..);                                     // :388
pub trait ProjectionUnit: Send + Sync { .. }                                    // :524
pub struct SessionProjections { register / unregister / advance(&log) / state_of(key) / snapshot / keys }
```

不变量：**模型可见的内容都必须写进日志**（头注释）。
- 新增一种模型可见的输入，就必须新增一个 `SessionEvent` 变体，不能走旁路；
- `agent-loop` 行的 `verify_log_invariant` 默认开启，每轮都会校验；
- 请求由 `derive_messages()` 从日志投影得到，不存在第二份消息列表。

---

## 7. 关键流程

### 7.1 启动与装配（`launch.rs`、`profile.rs`、`bundle.rs`）

```
argv ──► Launch::new(name, extra).parse(args, HELP, own_flag)
           │   --profile/--ui/--repl/--web/--sdk/--tui/--headless/--offline/--env-model
           │   --model/--effort/--read-only/--native-tools/--full/--plan/--interactive/--yolo
           │   --resume <id>/--continue/--list-sessions/--patch <file|toml>/--port
           ▼
preflight(&profiles, &catalog)  ── --list-profiles / --help 等直接返回退出码
           ▼
解析 profile ─► 层叠：
     bundles（按 profile 列出的顺序，如 infra → defaults → repl-app）
       → profile 自己的 patch（如 HEADLESS_PATCH / PLAN / FULL）
         → $ATOMCODE_HOME/harness.patch.toml
           → flag 对应的叠加层（--read-only→READ_ONLY、--yolo→YOLO、--ui→ui_overlay(..)、--resume→resume_overlay(id)…）
             → 每个 --patch，按给出的顺序
           ▼
ConfigTree ─► App::new(plugins::catalog(), tree).start()   (plexus 按 inject/provides 拓扑排序后挂载)
           ▼
inspect(): --dump-config / --dump-seams / --dump-seams-mermaid / --audit 时打印后退出
           ▼
hand_over(): 解析 UiSvc → ui.run(ctx, initial_prompt)
```

### 7.2 一个 turn（`plugins/agent_loop.rs::drive_as`，约 `:724-1270`）

```
drive(agent) ─ as_agent(agent.ctx, ..)           // 设置 task-local CURRENT
  cancel = agent.begin_turn()
  loop (step = 1..):
    claimed = agent.inbox().claim()
    decision = agent.ctx.waterfall::<PreStep>(StepDecision{claimed..})
        └─ 第一次认领就被拒绝 → 记下这次尝试，turn 结束，不执行任何 step
    若 stop 已经抢先 → emit InputWithdrawn；否则 emit InputClaimed（带回执时）
    commit(UserMessage / Injection 等)  ── 每次 commit 都 emit session/event
    首个 step：commit TurnStart，emit turn/start
    (messages, tools) = assemble(session)       // derive_messages + system-prompt 片段 + 工具 schema
    resp = waterfall::<AgentRequest>(ModelRequest)
             └─ 内层终端：stream_once/stream_attempt
                   emit assistant/chunk、assistant/tool-chunk（短暂）
                   ReplyCheckpointBuffer：流式期间定期把部分回复写成检查点
                   stream_idle_ms / stream_first_content_ms 看门狗
    commit AssistantMessage；emit assistant/message
    results = waterfall::<ToolsExecuteBatch>(ToolBatch)
             └─ 终端串行调用 exec::run_one → waterfall::<ToolsExecute>
    对每个结果：commit ToolResult；emit tool/result
    owes = tool_count > 0 || resp.truncated
    stop = agent.ctx.serial::<TurnStopping>(TurnProgress{turn, rounds, tool_calls, used_tokens, elapsed, continuing})
        └─ 若是 MaxRounds 但仍有欠账：再执行一个收尾回合（closing）
    !owes && inbox 没有能唤醒的输入 → Stopped
    max_rounds>0 && step>=max_rounds → RunawayFuse   (默认 100，见 :88)
  若取消且被打断：commit partial_reply（若有），再 commit Interrupted{turn, undone: undo_cancelled}
  ctx.parallel::<TurnFinishing>(&outcome).await
  commit TurnEnd{turn, stop, error}；emit turn/end
```

要点：
- `TurnStopping` 在 **agent 自己的 ctx** 上询问，这样子 agent realm 里的轮数上限才会生效；树根上的监听器也能看到，因为可见性向上传递。
- `tools/execute` 上的监听器按包装顺序排列：`tool-args-repair` → `permissions`/`delegation-bounds`/`skill-permissions`/`sensitive-paths`/`plan-mode` → `approval` → `tool-result-cap` / `tool-output-artifact`。bundle 中的注释写的是 “policy, in wrap order: repair -> rules -> approve -> cap”。
- `agent/request` 的恢复链由外到内为：`llm-request-timeout` → `llm-rate-limit` → `compaction-overflow` → `truncation-recovery` → `llm-stream-recovery` → `image-budget` → `reasoning-filter`。`llm-retry` 排在更前面。顺序取决于 bundle 中 `[[insert]]` 的先后，见 `bundle.rs` INFRA 的注释 “Recovery, outermost first”。

### 7.3 子 agent（`plugins/subagent.rs`）与 team（`plugins/team.rs`）

```
父 agent 调用 task 工具 ─► Subagents::spawn(Delegation)
   Agents::create(ctx, CreateAgent::new().parent(parent_session).persist(..).setup(|realm| {
        在 realm 中挂一份缩减后的 ToolBox（只含 allowed_tools）、system-prompt、delegation-lane…
   }))
   drive(child) 跑到结束 → 汇总报告 → ToolResult{content: outcome.report(), is_error}
   agents.remove(child)   // realm 中的所有注册随 Disposable 一起撤销
```

- realm 的**单向可见性**就是逃逸防护：
  - 根上的审批和凭据闸门依然在子 agent 的调用链中；
  - 子 agent 挂载的任何东西都不会反向影响父 agent（`subagent.rs` 头注释）。
- `SubagentRow`：
  - `allowed_tools` 默认取 `team::EXPLORE_TOOLS`，即 `read_file, list_directory, grep, glob, list_symbols, read_symbol, web_search, web_fetch`；
  - `max_rounds=0`；
  - `max_concurrent=3`。
  - 允许列表必须显式写出，这样以后新增的工具不会自动扩大委派权限。
- team：
  - 工具 `team` 支持的 `action` 为 `delegate | tell | status | stop`，`headless_wait=true` 时多一个 `wait`（`team.rs:1708`）；
  - 成员 realm 中挂载 `tell_parent` 工具，它只持有 lead 的 id，没有点名兄弟成员的工具；兄弟之间的通信必须经过 lead；
  - 成员 id 为 `<lead>/<name>`，`persist(false)`、`keep_driven`（ADR 0023）。ADR 0024 把“保留范围”定为落盘，并带上 `parent`。两者之间可能有演进，持久化行为以当前代码为准，待确认；
  - 每次交流都同时写入发送方和接收方的日志，形式为 `InjectionOrigin::Peer`。
- 内置角色（`team.rs:120-175`）：

| 角色 | 权限 | 难度/模型档 | effort |
|---|---|---|---|
| explorer | Explore | Simple（用 utility 模型） | Low |
| reviewer | Explore | Hard（继承对话模型） | Max |
| implementer | Worker（多出 `edit_file, write_file, search_replace`） | Hard | Max |
| tester | Worker | Hard | Max |
| planner | Explore | Hard | Max |

- 角色文件：`<project>/.atomcode/agents/*.md`、`<home>/agents/*.md`，以及 `roles_dirs`。
  - 来自项目目录的角色（`from_project`）只能选择模型自己也能选的模型；
  - 来自个人 home 的角色可以指定任意模型。
- **任何角色都不能使用 bash。**
- `TeamRow` 字段：`max_members=6`、`max_rounds=0`、`project_root`、`home`、`roles_dirs`、`worktrees=false`（每个写入成员一个 git worktree）、`worktrees_dir`、`headless_wait`。

### 7.4 会话持久化写入路径（`plugins/session.rs`）

```
on_emit AgentCreated ─► 若 agent.persist：JsonlStore::begin_sync(header)   // 同步写首行，保证在第一个事件之前
on_emit session/event ─► queue.send(Committed)      // 非阻塞
                           └─ 唯一的写入任务按收到的顺序 append（跳过 is_transient()）
TurnFinishing 监听 ─► 等待队列刷盘（保证 undo/驱动器看到 TurnEnd 时数据已落盘，详情待确认）
```

源码注释（约 `:540-560`）记录了一次事故。旧实现每个事件 `tokio::spawn` 一个任务写盘，结果 **10–18% 的行乱序**，每个会话有 2–10 条模型可见的事件顺序错乱；而读回时不会排序，resume 后模型可能看到两条工具结果互换位置。修复方式是改成单消费者队列。测试 `the_log_reaches_the_disk_in_the_order_it_was_committed`（`tests/harness.rs:418`）守护这一点。

---

## 8. 插件全表（`plugins::catalog()`，`plugins/mod.rs`）

列说明：
- “行名”是 `Plugin::name()`，即配置树中 `name = "…"` 的值；
- inject 是挂载前必须已有提供者的硬依赖；
- uses 是运行时按需解析的软依赖；
- provides 是该插件填充的缝；
- “默认”表示是否出现在 `INFRA+DEFAULTS` 中以及是否 `disabled`：✓=启用，✗=插入但禁用，—=不在 base 中。

### 8.1 基础设施与注册表

| 行名 | 类型 | 文件 | inject | uses | provides | 默认 | 职责 |
|---|---|---|---|---|---|---|---|
| product-dirs | ProductDirsPlugin | product_dirs.rs | — | — | product-dirs | ✓（第一行） | 用户目录树、项目目录名、home 目录名 |
| agents | AgentsPlugin | agents.rs | — | commands | agents | ✓ | 存活 agent 注册表 |
| operations | OperationsPlugin | registries.rs | — | — | operations | ✓ | 各行的自述，供 `describe_self` 读取 |
| commands | CommandsPlugin | registries.rs | — | — | commands | ✓ | 前端命令目录 |
| tools | ToolsPlugin | registries.rs | — | operations | tools | ✓ | 实时工具目录 |
| system-prompt | SystemPromptPlugin | registries.rs | — | — | system-prompt | ✓ | 有序提示词片段 |
| task-specifications | SpecPlugin | spec.rs | — | — | — | —（待确认） | 任务规格（无描述，见 `tests/task_specifications.rs`） |

### 8.2 会话域

| 行名 | 类型 | inject | uses | provides | 默认 | 职责 |
|---|---|---|---|---|---|---|
| session | SessionPlugin | — | — | session-defaults | ✓ | 前端自己的 agent 用哪个会话 id、是否 resume（`resume_overlay` 修改的就是这一行） |
| session-projection | SessionProjectionsPlugin | — | — | session-projections | ✓ | 对日志做增量折叠 |
| session-persistence-jsonl | SessionPersistenceJsonlPlugin | product-dirs | session-persistence, operations, agents | session-persistence | ✓（headless 中禁用） | 写入 `<root>/<bucket>/<id>.jsonl` |
| session-title-first-prompt | SessionTitlePlugin | — | — | session-title | ✓，被 patch 为 `session-title-model` | 用第一条提示词给会话命名，不调用模型 |
| session-title-model | ModelTitlePlugin | — | llm-utility, models | session-title | 通过 patch 启用 | 让模型生成标题（utility 模型优先，否则用对话模型） |
| session-title-on-first-prompt | TitleOnFirstPromptPlugin | — | session-title, agents | — | ✓ | 第一条提示词到达时在后台生成标题并写入日志 |
| recall | RecallPlugin | tools | session-persistence, operations | — | ✓ | 搜索本项目的历史会话 |
| telemetry | TelemetryPlugin | — | session-projections | — | ✗ | 每个 turn 输出一行指标 |

### 8.3 模型

| 行名 | 类型 | inject | provides | 默认 | 职责 |
|---|---|---|---|---|---|
| llm-atomcode-config | AtomcodeConfigPlugin | product-dirs | llm | ✓（行 id `llm`） | 读取用户目录中 `config.toml` 已配置的模型 |
| llm-openai-compat | OpenAiCompatPlugin | product-dirs | llm | `--env-model` | OpenAI 兼容的流式适配器（DeepSeek、GLM、vLLM、网关） |
| llm-replay | ReplayPlugin | — | llm | `--offline` | 脚本化回复，不联网 |
| llm-utility-openai-compat | LlmUtilityOpenAiCompatPlugin | product-dirs | llm-utility | ✓（行 id `llm-utility`） | 便宜的副调用模型 |
| llm-utility-selected | LlmUtilitySelectedPlugin | models | llm-utility | — | 从宿主模型目录中按 id 选择 |
| llm-utility-replay | LlmUtilityReplayPlugin | — | llm-utility | — | 脚本化副调用 |
| model-catalog | ModelCatalogPlugin | system-prompt | — | —（宿主挂载） | 告诉模型委派时可以选择模型 |
| reasoning-effort | ReasoningEffortPlugin | — | — | ✓ | 思考强度，与具体模型无关（`REASONING_EFFORT_ROW`） |

`model-catalog` 和 `llm-utility-selected` 刻意不放进 base，因为它们依赖 `models` 缝，而该缝只能由宿主提供（bundle 注释 “NOTE: … deliberately NOT here”）。

### 8.4 执行世界与工具

| 行名 | 类型 | inject | uses | provides | 默认 | 职责 |
|---|---|---|---|---|---|---|
| fs-local | FsLocalPlugin | — | — | fs | ✓（行 id `fs`） | 本地磁盘。只有给了 root 时才加围栏，也可以只围写入侧 |
| fs-readonly | FsReadOnlyPlugin | — | — | fs | `--read-only` | 拒绝一切修改 |
| bash-local | BashLocalPlugin | — | — | shell | ✓（行 id `shell`） | 本机 shell，kill 时回收整个进程树 |
| tool-fs-world | FsWorldToolsPlugin | product-dirs, tools, fs | — | — | ✓ | read/write/edit/list，经过 `fs` 缝 |
| tool-search-world | SearchWorldToolsPlugin | product-dirs, tools, fs | — | — | ✓ | grep/glob，经过 `fs` 缝 |
| tool-bash-world | BashWorldToolPlugin | product-dirs, tools, shell | output-artifacts | — | ✓ | shell 工具，经过 `shell` 缝 |
| tool-fs | FsToolsPlugin | product-dirs, tools | — | — | ✗（`--native-tools` 时启用） | 直接访问磁盘的生产实现 |
| tool-search | SearchToolsPlugin | product-dirs, tools | — | — | ✗ | 同上 |
| tool-bash | BashToolPlugin | product-dirs, tools | output-artifacts | — | ✗ | 同上 |
| tool-patch | PatchToolsPlugin | product-dirs, tools, fs, output-artifacts | — | — | —（待确认） | 导入不可变的用户 diff，按校验过的引用应用 |
| tool-ast-grep | AstGrepPlugin | tools | — | — | ✗ | 结构化 AST 搜索 |
| opener-local | OpenerLocalPlugin | — | — | opener | — | 在本机桌面打开文件或 URL |
| tool-open-file | OpenFileToolPlugin | tools, opener | — | — | — | `open_file` 工具 |
| tool-exec-parallel | ParallelToolsPlugin | tools | stream-recovery-progress | — | ✓ | 并行执行声明为可并发的调用（监听 `tools/execute-batch`） |

`NATIVE_TOOLS` 叠加层（`bundle.rs:570`）会同时禁用 `fs` 和 `shell`。否则会留下两个没人读取的提供者，`--audit` 会把它们报出来。

### 8.5 能力

| 行名 | 类型 | inject | uses | provides | 默认 | 职责 |
|---|---|---|---|---|---|---|
| skills | SkillsPlugin | product-dirs, tools | skills, operations, commands | skills | ✓ | Markdown skill 目录，提供 `use_skill`/`list_skills` 和 `/skills`；内部挂载 skill_auto_load |
| skills-advert | SkillsAdvertPlugin | — | skills, system-prompt | — | ✓ | 一句提示：告诉模型装了几个 skill、怎么加载 |
| skill-permissions | SkillPermissionsPlugin | product-dirs | skills, operations | — | ✓ | turn 级别的 skill 工具预授权 |
| codeintel | CodeIntelPlugin | tools | — | — | ✓ | 无状态的 tree-sitter 符号工具 |
| code-graph | CodeGraphPlugin | product-dirs, tools | code-index | code-index | ✗（`--full` 时启用） | 跨文件调用图：引用、调用链、影响面 |
| architecture-topology | ArchitectureTopologyPlugin | product-dirs, tools | code-index | — | ✗ | 实验性的架构证据检索 |
| tool-web / tool-web-keyed | WebPlugin | tools | — | — | ✗（`--full` 时启用） | web 搜索与抓取；有 api_key 时行名为 `tool-web-keyed`；`ATOMCODE_WEB_SEARCH_PROVIDER` |
| memory | MemoryPlugin | product-dirs | tools, operations, commands | — | ✓ | 首个 turn 注入 memory.md，并允许 agent 写回 |
| mcp | McpPlugin | product-dirs, tools | mcp, operations | mcp | ✗ | 连接 MCP 服务器并挂载其工具 |
| tool-todo | TodoPlugin | tools | — | — | ✓ | 面向模型的任务清单 |
| todo-reminder | TodoReminderPlugin | — | agents, tools | — | ✓ | 任务清单与实际工作不符时提醒 |
| tool-ask | AskPlugin | tools | user-questions | — | ✓ | `ask_user`，和审批走同一个缝 |
| tool-report-finding | FindingsPlugin | tools | — | findings | — | `report_finding` 工具和收集它的 sink |
| subagent-in-process | SubagentPlugin | tools, llm, agents | subagents, agent-loop, system-prompt | subagents | ✗（`--full` 时启用） | `task` 工具 |
| team-in-process | TeamPlugin | product-dirs, tools, agents, agent-loop, commands | llm-utility, system-prompt, shell, fs | — | —（宿主挂载） | `team` 工具 |
| self-knowledge | SelfKnowledgePlugin | system-prompt | （多项，运行时读取） | — | ✓ | `describe_self`，答案来自实时运行的树 |
| project-instructions | ProjectInstructionsPlugin | system-prompt | — | — | ✓ | 把 AGENTS.md / CLAUDE.md / .atomcode.md 注入提示词 |
| persona-coding | CodingPersonaPlugin | system-prompt | — | — | ✓ | coding 人设片段 |
| persona-security | SecurityPersonaPlugin | system-prompt | — | — | — | 只读的安全审阅者，必须先确认可达性 |

### 8.6 工具策略（`tools/execute` 监听器）

| 行名 | 类型 | inject | uses | provides | 默认 | 职责 |
|---|---|---|---|---|---|---|
| tool-args-repair | RepairArgsPlugin | — | — | — | ✓ | 在任何检查之前规范化模型生成的参数 |
| delegation-bounds | DelegationBoundsPlugin | product-dirs, tools | agents, fs | — | ✓ | 委派 agent 永远不能做的事：shell、再委派、敏感路径、写到 lane 之外 |
| permissions | PermissionsPlugin | product-dirs, tools | — | — | ✓（没有规则时不起作用） | 声明式 allow/deny 规则 |
| sensitive-paths | SensitivePathsPlugin | product-dirs, tools | approval, fs | — | ✓ | 只读工具碰到凭据、密钥、`.env` 时，也经审批缝询问 |
| plan-mode | PlanModePlugin | tools | — | — | ✗（`--plan` 时启用） | 拒绝一切可能产生修改的工具 |
| approval | ApprovalPlugin | tools | approval | approval | ✓ | 按工具声明的风险把关；`mode = yolo / deny-risky（默认）/ read-only`，并支持 `allow`/`deny` 名单 |
| approval-interactive | InteractiveApprovalPlugin | tools, user-questions | approval | approval | ✗（REPL 中启用） | 每次有风险的调用前询问人 |
| tool-open-file-workspace | OpenFileWorkspacePlugin | — | — | — | — | 工作区内的 `open_file` 不需要审批 |
| tool-result-cap | ResultCapPlugin | — | — | — | ✓ | 限制单个工具结果的大小 |
| tool-output-artifact | OutputArtifactPlugin | — | tools | output-artifacts | —（待确认） | 超长结果整体落盘，只显示头尾 |
| user-questions-unattended | UnattendedQuestionsPlugin | — | — | user-questions | ✗ | 无人值守时拒绝一切提问 |
| user-questions-terminal | TerminalQuestionsPlugin | — | — | user-questions | oneshot/repl | 在终端提问 |

`approval` 和 `approval-interactive` 都填充 `approval` 缝，**只能启用其中一个**。`approval` 会把自己挂到 `tools/execute` 上，并在每次调用时实时解析 `ApprovalSvc`。因此 patch 替换策略后，无需重新挂载就能生效（见 uses 注释）。

### 8.7 循环策略与恢复（`agent/request`、`agent/turn-stopping` 监听器）

| 行名 | 类型 | uses | provides | 默认 | 职责 |
|---|---|---|---|---|---|
| agent-loop | AgentLoopPlugin | （运行时解析 system-prompt、session-projections、tool-driver…） | agent-loop | ✓ | turn 驱动器；配置项见 §9 |
| round-cap | RoundCapPlugin | tool-driver, agents | — | ✓ | 按轮数预算或墙钟期限结束 turn |
| token-budget | TokenBudgetPlugin | — | — | ✓ | prompt token 用量足够后结束 turn |
| llm-retry | RetryPlugin | — | — | ✓ | 对暂时性失败做倍增退避重试，遵守真实的 Retry-After |
| llm-request-timeout | RequestTimeoutPlugin | — | — | ✓ | 可选：限制单次请求的总时长 |
| llm-rate-limit | RateLimitPlugin | — | — | ✓ | 等过 429 |
| compaction-overflow | OverflowPlugin | compaction | — | ✓ | provider 报上下文超长时，先压缩再重试 |
| truncation-recovery | TruncationPlugin | tool-driver, llm | — | ✓ | 输出被截断后继续生成（模型只是重复同一段文字时除外）；参数被截断的调用直接拒绝 |
| llm-stream-recovery | StreamRecoveryPlugin | tool-driver, llm | stream-recovery-progress | ✓ | 保留断流前已生成的内容，从断点继续 |
| image-budget | ImageBudgetPlugin | — | — | ✓ | 单次请求携带的图片字节上限，超出时从最旧的图片开始丢弃 |
| reasoning-filter | ReasoningFilterPlugin | — | — | ✓ | 丢弃占位用的推理内容，不存储也不回传 |
| compaction-tail | CompactionPlugin | compaction, llm | compaction | ✓ | 不调用模型的压缩：保留最近几个 turn，其余做摘要 |
| compaction-summary | CompactionSummaryPlugin | compaction, llm, llm-utility | compaction | — | 用 utility 模型生成摘要，失败时退回不调用模型的列表摘要 |
| tool-loop-guard | ToolLoopGuardPlugin（inject tools） | — | — | ✓ | 同一调用反复返回相同结果时，先警告后停止 |
| repeat-fuse | RepeatFusePlugin（inject tools） | — | — | ✓ | 同一组调用每轮重复出现时，不论结果如何，先提醒后停止 |
| trace | TracePlugin | — | — | ✓（headless 中只保留骨架） | 监听循环事件，实时打印 turn |

`stream-recovery-progress` 是 `llm-stream-recovery` 声明在 provides 中的名字，但没有出现在 `seams.rs` 的 38 个服务中。它可能定义在 `plugins/recovery/progress.rs` 里（待确认）。

### 8.8 前端（`ui` 缝）

| 行名 | 类型 | inject | uses | provides | 用途 |
|---|---|---|---|---|---|
| ui-oneshot | OneShotUiPlugin | agents, agent-loop | session-defaults | ui | 执行命令行给出的一条提示后退出 |
| ui-repl | ReplUiPlugin | agents, agent-loop | ui, session-title, control, session-defaults | ui | 交互式终端；提问由 `user-questions-terminal` 负责 |
| ui-quiet | QuietUiPlugin | — | — | ui | 无交互，用于嵌入 |
| ui-jsonrpc | JsonRpcUiPlugin | agents, agent-loop | ui, control, session-defaults | ui, user-questions | stdio 上按行分隔的 JSON-RPC（profile `sdk`） |
| ui-web | WebUiPlugin | agents, agent-loop | ui, control, session-defaults | ui, user-questions | HTTP 页面、事件流、一个发送端点 |
| ui-handle | AgentHandlePlugin | agents, agent-loop | tools, llm, compaction, approval, session-defaults… | ui, agent-handle, user-questions, …（还有审批相关，待确认） | 把 harness 暴露为 `AgentCommand`/`AgentEvent` 协议，供 tuix、daemon、WebUI 使用 |
| ui-handle-questions | QuestionsHandlePlugin | agents, agent-loop | tools, llm, compaction, session-defaults, commands | ui, agent-handle, user-questions, tool-driver | 同上，但提问交给驱动器，审批仍由树中自己的行负责 |
| ui-tui2 | （在 atomcode-tui 中） | — | — | ui | 由 atui 挂载，不在本 crate 的 catalog 中 |

`ui-handle` 是**投影而不是包装**（`handle.rs` 头注释）：

```
session log ──(fold)──> AgentEvent  ──> 驱动器
驱动器      ──────────> AgentCommand ──> inbox / cancel / compaction
```

输出方向是对已提交事件的折叠。因此重放的会话和实时会话会产生同样的画面。折叠只处理本 handle 所代表的那份日志，不会把子 agent 的事实混进来。

---

## 9. 配置项与环境变量

### 9.1 环境变量

| 变量 | 读取位置 | 作用 |
|---|---|---|
| `ATOMCODE_HOME` | `lib.rs::home()` → `model_source::atomcode_home`；`launch.rs:503`；`bundle.rs:819` | 用户目录树，默认 `~/.atomcode`；也决定 `harness.patch.toml` 和 `profiles/` 的位置 |
| `ATOMCODE_BASE_URL` / `ATOMCODE_MODEL` / `ATOMCODE_API_KEY` | `model_source.rs:323-381`、`launch.rs:472-497` | `ConfigAndEnv` 模型来源；`--env-model` 使用它们 |
| `ATOMCODE_WEB_SEARCH_PROVIDER` | `bundle.rs:275` 附近 | web 搜索服务商 |

ADR 0017 提出在折树时统一展开 `${VAR}` / `${VAR:-default}`，但**尚未实现**（状态为提议）。

### 9.2 CLI flag（`launch.rs:100-207`、`:531-565`）

| flag | 效果 |
|---|---|
| `--profile <name>` | 选择 profile（默认取决于启动器） |
| `--ui <name>` / `--repl` / `--web` / `--sdk` / `--tui` | 通过 `ui_overlay` 换前端，并一起换掉提问者 |
| `--headless` | 不渲染、不持久化，`approval` 为 deny-risky |
| `--offline` | `llm` → `llm-replay` |
| `--env` / `--env-model` | `llm` → `llm-openai-compat`，从环境变量读取 |
| `--model <id>` / `--effort <level>` | 换模型或思考强度 |
| `--read-only` / `--plan` / `--interactive` / `--yolo` / `--full` / `--native-tools` | 对应 `READ_ONLY` / `PLAN` / `INTERACTIVE` / `YOLO` / `FULL` / `NATIVE_TOOLS` 叠加层 |
| `--resume <id>` / `--continue` / `--list-sessions` | 会话恢复，`resume_overlay` patch 到 `session` 行 |
| `--patch <toml>` | 任意叠加层，可以重复 |
| `--port` | web 端口 |
| `--dump-config` / `--dump-seams` / `--dump-seams-mermaid` / `--audit` / `--list-profiles` | 检查用开关 |
| `--mascot` / `--demo` / `--theme` | TUI 启动器专用（`:531-565`） |

### 9.3 内置 profile（`bundle.rs:827`）

| profile | bundles | 自带 patch | 描述 |
|---|---|---|---|
| oneshot | infra, defaults, oneshot-app | — | 一条提示、一个 turn，然后退出 |
| repl | infra, defaults, repl-app | — | 能提问的交互终端 |
| web | infra, defaults, web-app | — | HTTP 与实时事件流 |
| sdk | infra, defaults, sdk-app | — | stdio JSON-RPC |
| embed | infra, defaults, embed-app | — | 无前端，由库调用者驱动 |
| handle | infra, defaults, handle-app | — | 供 TUI、daemon、WebUI 驱动的 AgentHandle |
| headless | infra, defaults, oneshot-app | HEADLESS_PATCH | 评测和 CI 用：trace 静默、不持久化、deny-risky |
| plan | infra, defaults, repl-app | PLAN | 只读探索 |
| full | infra, defaults, repl-app | FULL | 启用 code-graph、tool-web、subagent |

`BUNDLES` 包括 `infra`、`defaults`、`oneshot-app`、`repl-app`、`web-app`、`sdk-app`、`handle-app`、`embed-app`。`base()` 就是 `INFRA + DEFAULTS`，`infra()` 只含机器层，供需要自己做产品决策的宿主使用。

profile 只描述**引擎装配**。persona、规则集、品牌等产品定制刻意不放在这里，而是由产品自己的装配贡献行（`bundle.rs:817` 附近的注释），避免这个 crate 被四个产品各自悄悄 fork。

### 9.4 重要的行配置

| 行 | 字段（默认值） |
|---|---|
| agent-loop | `max_rounds=100`（失控熔断，0 为关闭）、`working_dir`、`verify_log_invariant=true`、`undo_cancelled=false`、`stream_idle_ms=0`、`stream_first_content_ms=None` |
| approval | `mode=deny-risky`、`allow=[]`、`deny=[]` |
| subagent-in-process | `allowed_tools=EXPLORE_TOOLS`、`max_rounds=0`、`max_concurrent=3` |
| team-in-process | `max_members=6`、`max_rounds=0`、`project_root`、`home`、`roles_dirs`、`worktrees=false`、`worktrees_dir`、`headless_wait=false` |
| product-dirs | `user`（默认 `home()`）、`project_dir_name`（默认 `distribution::PROJECT_DIR_NAME`）、`home_dir_name` |
| session-persistence-jsonl | `root`（默认 `<user>/sessions`）、`project_root`（默认进程 cwd） |
| session | `id`、`resume` |
| ui-repl | `banner`、`prompt`（REPL 叠加层设为 `"› "`） |
| trace | `stream`、`tools`、`summary` |

---

## 10. 持久化格式与协议

### 10.1 会话 JSONL（`plugins/session.rs`）

- 路径：`<root>/<bucket>/<safe(id)>.jsonl`
  - `root` 默认为 `ProductDirs::user()/sessions`，通常是 `~/.atomcode/sessions`；
  - `bucket = atomcode_config::util::stable_project_hash(project_root)`，每个项目一个目录；
  - `safe()` 把 `[A-Za-z0-9_-]` 以外的字符替换成 `_`，防止外部传入的 resume id 逃出目录。
- 兼容旧路径：`<root>/<id>.jsonl`（`legacy_path`）。**只读、不迁移**。
- 首行是 header：

```json
{"header":{"id":"…","version":15,"created_at":1730000000000,"cwd":"/repo","parent":null,"inherited":0,"member":null, …}}
```

- 后续每行一个事件：

```json
{"seq":12,"at":1730000001234,"event":{ /* SessionEvent，serde 序列化 */ }}
```

- 读取（`parse`）：
  - 跳过空行和 header 行；
  - 缺 `seq` 视为 0，缺 `at` 视为 0（早期记录没有提交时间）；
  - 出错信息格式为 `path:line: err`；
  - header 的 `version > SESSION_FORMAT_VERSION` 时**拒绝读取**，提示“newer than this build reads”。
- **短暂事件不落盘**：`append` 跳过 `event.is_transient()`，包括 `AssistantChunk`、`ReasoningDiscarded` 等，详见 02-kernel。
- `list()` 只列出没有 `parent` 的根会话，按文件名倒序，id 本身有时间序（待确认）。`children(parent)` 按 header.parent 过滤。
- fork：`header.parent` 加 `header.inherited = seed_len`，表示前 N 个事件继承自父会话。

### 10.2 ADR 0024：日志是唯一权威

- resume 只读 harness 日志；删除原生快照后 resume 结果不变。
- resume 无损：除流式片段外，事件逐条一致。
- 流式中途取消时，在 `Interrupted` 之前写入半截输出的事实，下一个 turn 能看到它（对应 `partial_reply`，`agent_loop.rs:1274`）。

### 10.3 驱动协议

- `ui-handle` 使用 kernel 的 `AgentCommand` / `AgentEvent`，见 02-kernel。
- `feed.rs` 负责订阅（`Subscribe`），从某个 seq 开始推送历史事实，再无缝接上实时事实。宿主替换 App（换会话）时，feed 可以跨 App 保留（ADR 0022 §3）。
- `ui-web`：页面、实时事件流（`/api/events?after=<seq>`，来自 spike 文档，待确认是否仍是这个路径）、一个发送端点。
- `ui-jsonrpc`：stdio 上按行分隔的 JSON-RPC。

---

## 11. 扩展点

1. **加一行**：实现 `atomcode_plexus::Plugin`（`name`/`inject`/`uses`/`provides`/`description`/`apply`），把它加入 `plugins::catalog()` 或宿主自己的 catalog，再在 bundle 或 profile 中写 `[[insert]] name = "…"`。
2. **替换实现**：`[[patch]] id = "<行 id>" name = "<另一插件>"`，例如 `id="llm"` 换模型适配器，`id="fs"` 换执行世界，`id="agent-loop"` 换整个循环。
3. **监听事件**：
   - `ctx.on_emit::<E>` 用于观察；
   - waterfall 用于包装 `agent/request`、`tools/execute`、`tools/execute-batch`、`agent/pre-step`；
   - serial 用于对 `agent/turn-stopping` 发表意见；
   - parallel 用于在 `turn/finishing` 时等待收尾。
4. **贡献提示词片段**：在 `apply` 中向 `SystemPromptSvc` 注册有序片段。ADR 0019 指出这类贡献对 `--dump-seams` 不可见，因此提议把它们声明化。
5. **自述**：
   - `self_knowledge::describes(ctx, topic, rank, text)` 用于固定文本；
   - `describes_live(ctx, Aspect, topic, rank, Fn(&Context) -> Option<String>)` 用于按提问的 agent 实时计算；
   - 两者由 `describe_self` 工具按 `aspect`（`overview` / `session` / `operations` / `settings` / `models`）汇总。
6. **前端命令**：向 `CommandsSvc` 注册命令，行卸载时命令自动消失。
7. **投影**：实现 `ProjectionUnit` 并注册到 `SessionProjections`，通过 `state_of(key)` 读取。
8. **profile 文件**：`$ATOMCODE_HOME/profiles/<name>.toml`（字段 `bundles`、`description`、`patch`），同名时覆盖内置 profile。
9. **个人叠加层**：`$ATOMCODE_HOME/harness.patch.toml`，优先级高于任何 profile。
10. **运行中重新配置**：经 `ControlSvc::patch(toml)`，REPL 命令、HTTP、JSON-RPC 都走这一条路径。
11. **角色、skill 文件**：`.atomcode/agents/*.md`、`skills/*/SKILL.md`，以数据形式扩展。

---

## 12. 错误语义

- **挂载期**：
  - `inject` 中的依赖缺失时，plexus 报挂载错误。例如没有 `product-dirs` 行时，`crate::product_dirs(ctx)` 返回 Err，依赖它的行全部挂载失败，**不会悄悄回退去读 `~/.atomcode`**（product_dirs.rs 头注释）；
  - 行配置反序列化失败时返回 `bad config: …`。
- **resume**：没有挂 `session-persistence` 却要求 resume，`Agents::create` 返回 `"resume: no `session-persistence` is mounted"`；JSONL 的版本比当前构建新时报错，不做降级解析。
- **创建 agent**：任一 setup 步骤失败都会依次 dispose 已挂载的部分，然后返回 Err。监听 `agent/created` 的行可以调用 `reject_creation(reason)` 否决创建。
- **工具拒绝**：不抛错，而是返回 `ToolResult`（`is_error=true`），并告诉模型原因，以保持工具调用和结果能够配对（`ToolsExecute` 注释）。例如 approval 拒绝时，文本会说明是哪种 mode 拒绝的，以及如何改变（`policy.rs:105-125`）。
- **模型请求**：`RequestError` 在 `agent/request` 链中由各恢复行消化，包括重试、等待 429、压缩后重试、截断后续写、断流续接。`stream_idle_ms` 触发的停滞错误码为 `STREAM_IDLE_TIMEOUT_CODE`，可以重试；重试耗尽时 turn 以超时结束。
- **turn 结束原因**（`StopReason`）：`Stopped`（无欠账）、`MaxRounds`（会先执行一个收尾回合）、`RunawayFuse`（达到 `max_rounds`）、`Cancelled`（取消，可附带 `Interrupted{undone}`）、各策略行给出的原因，以及失败（`failed(message)`，`:1360`）。
- **持久化写入失败**：`begin_sync` 失败时只 `eprintln!("session-persistence: …")`，turn 不受影响。异步写入同理，详情待确认。这是有意的“turn 不等磁盘”取舍，代价是可能静默丢数据。

---

## 13. 测试与判据

`tests/`（21 个文件），各文件的测试数如下：

| 文件 | 数量 | 守护的性质（代表性测试名） |
|---|---:|---|
| harness.rs | 11 | `the_base_bundle_mounts_and_fills_every_seam`、`a_turn_runs_the_real_tools_through_the_plugin_loop`、`the_approval_row_decides_whether_a_write_lands`、`a_tool_row_owns_both_its_tools_and_its_prompt_guidance`、`a_running_tree_can_swap_its_model_adapter`、`the_persona_is_a_fragment_not_a_privileged_message`、`the_log_reaches_the_disk_in_the_order_it_was_committed` |
| composition.rs | 9 | `every_shipped_profile_mounts_and_audits_clean`、`a_read_only_world_refuses_writes_even_with_approval_wide_open`、`the_fence_holds_for_the_tools_that_go_through_the_world`、`a_reported_finding_reaches_the_sink` |
| seam_convention.rs | 14 | `every_service_a_plugin_touches_is_on_the_capability_map`、`every_seam_definition_has_at_least_one_provider/consumer`、`a_host_provided_seam_is_declared_as_such`、`the_classification_lives_on_the_definition`、`every_overlay_composes_with_every_profile` |
| front_ends.rs | 9 | `every_front_end_fills_the_same_slot`、`the_agent_underneath_is_identical_across_front_ends`、`a_front_end_can_be_swapped_on_a_running_tree`、`the_offline_overlay_composes_with_every_front_end` |
| handle.rs | 39 | AgentHandle 协议：订阅、回执、steer、取消等 |
| capabilities.rs | 33 | skills、memory、mcp、code-graph 等能力行 |
| subagent.rs | 16 | realm 隔离、工具缩减、子 agent 的轮数上限 |
| models.rs | 19 | 模型目录与选择 |
| provider_stream.rs | 15 | 流式、看门狗、部分回复 |
| compaction_strategy.rs | 13 | 压缩策略替换 |
| tool_policy.rs | 13 | 策略链顺序与拒绝语义 |
| profile.rs | 12 | 叠加顺序、文件 profile 覆盖内置 profile |
| truncation_isolation.rs | 8 | 截断恢复不串到别的 agent |
| todo_command.rs | 5 | todo 命令 |
| external_assembly.rs | 4 | 外部宿主用自己的 catalog 装配 |
| opener.rs | 4 | opener 缝 |
| row_contributions.rs | 3 | 行的贡献可见性 |
| task_specifications.rs | 3 | spec 行 |
| model_source_discipline.rs | 2 | 只有 `model_source` 读取环境变量和配置 |
| reasoning_deadline.rs | 2 | 推理期限 |
| self_knowledge_overview.rs | 2 | `describe_self` 的 overview |

另外，`agent_loop.rs` 内部还有单元测试，覆盖流式检查点、首个内容超时、部分回复保留签名、推理循环重采样等（`:1554-1990`）。

判据风格：用“性质”给测试命名，并把架构主张写成测试。例如：
- 所有 profile 都能挂载，且 `--audit` 干净；
- 每个缝至少有一个提供者和一个消费者；
- 换前端后，agent 的工具目录和提示词逐字相同。

---

## 14. 设计要点与陷阱

1. **循环里没有策略分支**。审批、修复、截断、持久化、追踪、遥测都是监听器；删除对应的行，行为就消失，不留死分支。代价是行为分散在近百个插件中，阅读时必须借助 `--dump-seams` 和 `--audit`。
2. **日志是请求的唯一来源**：先 commit，再从日志 `derive_messages` 组装请求。任何旁路注入都会被 `verify_log_invariant` 抓到。只对当前这一轮生效的提醒要用 `tail.rs`：先加上，链路返回时再摘掉，否则每次重试都会再追加一份。
3. **task-local `CURRENT`**：监听器注册在树根，却要代表“当前 turn 所属的 agent”行事。早期实现通过自己的 ctx 解析日志，总是解析到树根的日志，结果**子 agent 的压缩把父 agent 的历史切掉了**（`agent.rs:52-62`）。
4. **`TurnStopping` 必须在 agent 自己的 ctx 上询问**，否则 realm 中子 agent 的轮数上限永远不会被询问到。
5. **持久化写入顺序**：每个事件 spawn 一个任务会导致乱序（实测 10–18%）。必须用单消费者队列，header 则要同步写在第一个事件之前。
6. **一个缝只能有一个提供者**：`approval` 和 `approval-interactive`、各 `user-questions-*`、各 `ui-*` 之间是互斥的。叠加层必须成对开关，参见 `YOLO`、`INTERACTIVE`、`ui_overlay` 中“提问者跟着屏幕走”。
7. **休眠的行**：`tool-fs`/`tool-search`/`tool-bash` 以 disabled 状态插入，和 world 版本同名，`NATIVE_TOOLS` 负责切换。如果切换后不同时关掉 `fs`/`shell`，`--audit` 会报出没人读取的提供者。
8. **inject 和 uses 的区别**：
   - inject 是硬依赖，决定挂载顺序；
   - uses 是软依赖，每次调用时解析，缺失时功能降级；
   - `self-knowledge` 只 inject `system-prompt`，其余全部运行时读取，所以它能挂在没有工具目录的评测树中。
9. **注入不唤醒**：后台提醒只能用 `Inbox::inject`，不能用 `send`，否则空闲 agent 会一直被唤醒并产生费用。
10. **两套循环并存**：harness 的 task/team 在产品中被禁用，coding 用 kernel Agent 实现自己的版本（ADR 0023）。两套循环共享词汇，但行为可能分叉。
11. **realm 单向可见**带来的安全性：子 agent 无法卸载父 agent 的审批或闸门，这一点由结构保证，而不是靠检查。反过来，父级监听器能看到子 agent 的事实，所以前端折叠时必须按 session 过滤（handle.rs “One conversation”）。
12. **提示词可缓存性**：`self-knowledge` 片段不放会话 id 和路径，这些信息由工具按需返回，以保证不同会话之间提示词前缀可以复用缓存。
13. **陷阱**：ADR 0019 指出 `contribute_prompt` 有 24 处调用，`--dump-seams` 都看不到。ADR 0017 提出的变量展开还未实现。plexus 的 patch 会整体替换 config，不做合并（见 03-plexus）。

---

## 15. 对 OpenTMD（Go）可借鉴之处

OpenTMD 当前结构（参见 `.github/copilot-instructions.md`）：
- `internal/agent` 的 `runLoop` 直接串起 hook、权限、工具执行；
- `loop_guard.go`、`budget.go`、plan mode 是循环内的分支；
- 会话以 JSON 持久化，只在“循环成功后”保存 user 和 assistant 消息。

可借鉴的点：

1. **把策略从循环里拆成“中间件链”**。不一定要上完整的插件框架，可以先在 `tool.Runtime.Execute` 外包一层 `[]ToolMiddleware`：
   ```go
   type ToolMiddleware func(ctx context.Context, call ToolCall, next ToolExecFunc) ToolResult
   ```
   顺序固定为 repair → rules（permission/plan-mode/sensitive）→ approve → cap。`loop_guard`、`stepBudget` 改成 `TurnStopping` 风格的“每轮询问”接口：
   ```go
   type StopPolicy interface{ ShouldStop(p TurnProgress) (StopReason, bool) }
   ```
   这样可以去掉 `runLoop` 中的分支，测试也能逐个替换。
2. **拒绝以结果形式返回，而不是 error**。OpenTMD 中被权限拒绝或被 loop guard 拦截的调用，应统一以 `is_error` 的工具结果返回给模型，保证工具调用和结果严格配对。目前 `[Loop guard]` 消息已经是这个方向。
3. **会话改为只追加的事件日志（JSONL）**：
   - 首行写 `{"header":{version,…}}`，之后每行 `{"seq","at","event"}`；
   - 流式片段不落盘；
   - 每个 turn 都写，包括失败和取消的 turn；取消时写半截输出加 `Interrupted`；
   - 读取时对 `version` 做前向保护；
   - `/compact` 写一个压缩边界事件，不改写历史；
   - 写入用单 goroutine 加 channel，避免乱序；header 同步写入；
   - 按项目哈希分桶，并对 id 做 `safe()`，防止路径穿越。
4. **“模型可见即入日志”不变量**：请求只从日志派生。memory 注入、项目说明、hook 改写的提示词，都应作为事件记录（例如 `Injection{origin}`），这样 resume 和压缩才能完整复现模型看到的内容。可以加一个测试版的 `assertModelVisibleIsLogged`。
5. **Inbox 区分 Message 和 Injection**：给 TUI autonomy（`/goal`、`/loop`）和 daemon 提供统一的 inbox：
   - `Message{Origin: User|Harness|Internal|Peer}` 负责唤醒；
   - `Injection` 只能搭车，不能单独唤醒；
   - turn 进行中到达的消息并入当前 turn，即 steer。
   这样可以替代 `afterChat` 中零散的状态推进。
6. **ProductDirs 只解析一次**。`config.Ensure()`、memory、skills、trust、session 应该共用同一个 `ProductDirs` 结构，通过依赖注入传入，不要在各处直接读 `~/.opentmd`。缺失时报错，不要悄悄回退。这样 OpenTMD 被嵌入（VS Code 扩展、测试）时可以整体重定位目录。
7. **profile、overlay 用数据而不是代码**。`-y`、`/plan`、headless、daemon 本质上都是“同一个 agent 加不同的策略组合”，可以表达为 TOML 叠加层：内置 → 项目 → `~/.opentmd/patch.toml` → `--patch`。用户层放在最后，个人设置总能覆盖产品默认值。另外加一个 `opentmd --audit`，检查互斥的提供者和无人使用的提供者。
8. **自述工具 `describe_self`**：让模型通过工具查询当前装配，包括已注册工具、会话文件位置、怎样换模型、怎样加 MCP 或 skill，而不是把这些写进提示词。这样提示词更稳定、更易缓存，也不会过时。
9. **子 agent 隔离用“作用域注册表”实现**。Go 中可以给子 agent 一个派生的 `ToolRegistry`（父注册表的只读视图加一个白名单过滤），审批和 hook 链只继承、不能覆盖。工具白名单必须显式写出（EXPLORE_TOOLS），新增工具不自动开放给子 agent，子 agent 也不给 bash。
10. **用“性质测试”守护架构**：例如“所有 profile 都能启动”“换前端后工具目录和系统提示逐字相同”“日志写盘顺序与提交顺序一致”。这些测试成本低、价值高，适合写进 `go test ./...`。
11. **请求尾巴要可撤销**：OpenTMD 将来如果加 retry（`deepseek` 客户端的重试），一次性提醒（todo 提醒、预算警告）必须在重试前摘掉，否则会重复追加。
12. **不建议照搬的部分**：91 个插件加 38 个缝对 OpenTMD 的规模来说过重，ADR 0019 也承认存在“隐式贡献看不见”的问题。建议只吸收“事件日志 + 中间件链 + StopPolicy + Inbox”这四个骨架，保持单体模块化。
