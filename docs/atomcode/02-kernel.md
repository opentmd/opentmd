# AtomCode 内核：`atomcode-kernel`

## 概述

`atomcode-kernel` 是 AtomCode 的**中立 agent 内核**，`Cargo.toml` 中自述为 “Spike: neutral agent kernel (Phase A0)”。它提供三类东西：

1. **一个可独立运行的多轮工具调用循环**：`Agent` / `AgentBuilder` / `AgentHandle`，位于 `src/agent/engine.rs`，约 6.7k 行。
2. **全仓共享的值类型词汇表**：`Message`、`Conversation`、`SessionSnapshot`、`ToolCall`、`ToolResult`、`StreamEvent`、`AgentCommand`、`AgentEvent`、`StopReason`，以及会话日志的事实类型 `SessionEvent`、`LoggedEvent`、`Committed`、`SeqNo` 等。
3. **四个扩展缝（seam）及其一致性检查器**：`LlmProvider`、`Tool`、`ToolMiddleware`、`LifecycleHooks`（`src/conformance/*`）。另有一个可替换的压缩策略缝 `CompactionStrategy`。

内核的设计口号是**“机制中立、默认关闭”**：

- 超时、上下文压缩、精确工具循环守卫、并发度上限之外的各种策略都默认关闭，由宿主（host）显式开启。
- 默认开启的保险只有两项：`max_continuations = Some(50)` 和工具结果大小上限 64 KiB。

还有一个关键事实需要提前说明：**`atomcode-harness` 只使用本 crate 的值类型，不使用 `Agent` 循环**。harness 把循环本身实现为一个 plexus 行插件 `plugins/agent_loop.rs`，详见 [assembly.md](assembly.md)。因此本内核的 `Agent` 目前主要服务于以下场景：

- 嵌入式 SDK 场景，以及 `run_to_completion` 一类的一次性调用；
- `tests/` 下的契约测试；
- 部分仍直接驱动内核循环的上层 crate（例如 coding/review 等），具体哪些 crate 仍在直接驱动——待确认。

---

## 1. 职责与定位

| 职责 | 说明 | 代码位置 |
|---|---|---|
| Agent 循环 | 一个 turn 内反复执行“请求模型 → 流式消费 → 执行工具 → 回填结果”，直到没有工具调用或命中停止条件 | `src/agent/engine.rs` 中的 `run_turn`（约 2192–4588 行） |
| 命令/事件协议 | 宿主通过 `AgentCommand` 驱动 agent，通过 `AgentEvent` 观察 agent | `src/event.rs` |
| 会话值类型 | 无损、可序列化的消息与快照（`SNAPSHOT_VERSION = 1`） | `src/message.rs` |
| 会话日志词汇 | 事实日志 `SessionEvent`（`SESSION_FORMAT_VERSION = 15`），以及从日志投影出模型视图的函数 `derive_messages` | `src/session.rs` |
| 扩展缝 | provider、tool、middleware、hooks、compaction | `provider.rs`、`tool.rs`、`middleware.rs`、`hook.rs`、`message.rs` |
| 一致性检查 | 第三方用来自检其缝实现的 `conformance::*::check` | `src/conformance/` |
| 测试替身 | `MockProvider`、`ScriptedProvider`、`EchoTool` 等 | `src/testkit.rs`（自述 “Spike-only test doubles”） |

**内核不负责的事情**（这些都上移到 harness 或 capabilities）：

- 沙箱与权限：`tool.rs` 的信任模型明确说明内核不做沙箱，`RiskLevel` 只是参考信息。
- 会话日志的持有与提交：`session.rs` 头注释写明 “The log itself … is the harness's”。
- 配置文件。
- 具体 provider 的 HTTP 实现。
- 具体工具。
- VL（视觉）预处理：`ImageContent` 的注释写明 “NEVER the kernel's”。

---

## 2. 依赖图位置

```
                     ┌──────────────────────── atomcode-kernel ───────────────────────┐
                     │ deps: tokio, tokio-util, async-trait, futures, serde(_json), sha2│
                     └───────────────▲───────────────▲──────────────────▲─────────────┘
                                     │               │                  │
  atomcode-capabilities ─────────────┘   atomcode-host-api        atomcode-review
  (tools/provider/skills/...)            (ADR 0021：host 模块迁出)
           ▲
           │
  atomcode-harness ──(只用值类型)──► kernel     ◄── atomcode-plexus
           ▲
   ┌───────┼────────┬──────────┐
  cli   coding   tree-host    tui        daemon（直接依赖 kernel）
```

- **直接依赖**：`sha2`、`tokio`、`tokio-util`（用于 `CancellationToken`）、`async-trait`、`futures`、`serde`、`serde_json`。没有 HTTP 依赖，也没有文件系统抽象依赖。
- **feature**：`test-support` 暴露 `test_support::isolate_home()`，用于测试时隔离 HOME。
- **反向依赖**（在 workspace 的各个 Cargo.toml 中统计）：capabilities、cli、coding、daemon、harness、host-api、review、tree-host、tui。
- `lib.rs` 注释说明：原 `host` 模块已迁移到 `atomcode-host-api`（ADR 0021）。

---

## 3. 模块地图

| 模块 | 文件（行数约） | 内容 |
|---|---|---|
| `agent::engine` | `src/agent/engine.rs`（6756） | `Agent`、`AgentBuilder`、`AgentHandle`、`Outcome`、`AutoRespond`，以及 `session_loop`、`process_send_message`、`run_turn`、`finish_turn`、`finish_cancelled`、三阶段工具执行、各类常量 |
| `agent::catalog` | `src/agent/catalog.rs`（136） | `CommandDescription`、`ArgsRequirement`、`CommandTarget`：“人能对 agent 执行的命令”（ADR 0021 §10），由能力行在挂载时注册 |
| `agent::description` | `src/agent/description.rs`（90） | `AgentDescription`、`AgentStatus`、`MemberIdentity`：推送给前端的 agent 身份与状态（ADR 0022 §5）。这些信息是推送的，前端不需要主动查询 |
| `event` | `src/event.rs` | `StopReason`、`AgentCommand`、`CommandError`、`ContextSource`、`AgentEvent`、`PolicyIntervention`、checkpoint kind 常量 |
| `hook` | `src/hook.rs` | `TurnCtx`、`LifecycleHooks`、`HookChain`、`Continuation`、`RateLimitHint`、`RateLimitDecision` |
| `middleware` | `src/middleware.rs` | `ToolMiddleware`、`BeforeOutcome`、`AfterOutcome` |
| `request` | `src/request.rs` | `RequestCtx`（发事件，或向宿主发问并等待回答）、`Requester` |
| `tool` | `src/tool.rs` | `Tool` trait、`ToolCall`、`ToolResult`、`ToolDef`、`ToolContext`、`ToolRegistry`、`MountedTools`、`MountedToolsSnapshot`、`ToolCatalogRevision` |
| `provider` | `src/provider.rs`，以及 `provider/recovery_budget.rs` | `LlmProvider`、`ChatOptions`、`ReasoningEffort`、`ToolChoice`、`RequestRecoveryBudget` |
| `stream` | `src/stream.rs` | `StreamEvent`、`TokenUsage`、`ProviderError` |
| `message` | `src/message.rs`（2333） | `Role`、`Message`、`MessageMeta`、`ImageContent`、`ReasoningBlock`、`Conversation`、`CompactionStrategy`、`CompactionPlan`、`CompactionView`、`CompactReport`、`CompactTrigger`、`SessionSnapshot` |
| `session` | `src/session.rs`（1789） | `SessionEvent`、`SessionHeader`、`MemberHeader`、`LoggedEvent`、`Committed`、`SeqNo`、`derive_messages`、`derive_traced`、`renumber`、`visible_turns`、`undone_turns`、`Question`、`Answer`、`build_compact_stub` |
| `session::history` | `src/session_history.rs`（266） | 只读的整 turn 分页窗口：`DEFAULT_TURNS=8`、`MAX_TURNS=32`、`PAGE_BYTES=2MiB`、`Cursor`、`Page` |
| `session::retention` | `src/session_retention.rs`（268） | 显式保留原始用户上下文（ADR 0029），用 sha256 摘要做校验 |
| `checkpoint` | `src/checkpoint.rs`（43） | `CompactionCheckpoint::save(&SessionSnapshot)`：压缩前的持久化缝 |
| `clock` | `src/clock.rs` | `Clock`/`SystemClock`（单调时钟，只用于 `elapsed_ms`）、`WallClock`/`FixedWallClock` |
| `reasoning_loop` | `src/reasoning_loop.rs`（163） | 推理复读的精确环检测，`REASONING_LOOP_CODE="reasoning_loop_detected"` |
| `conformance` | `src/conformance/*`（约 970） | 对四个缝的契约检查，`DEFAULT_CHECK_TIMEOUT=2s` |
| `testkit` | `src/testkit.rs`（1578） | `MockProvider`、`ScriptedProvider`、`StallThenProvider`、`PartialStallThenProvider`、`RecordingProvider`、`SilentStreamProvider`、`AlwaysStopProvider`、`EchoTool` |

---

## 4. 核心类型（签名摘录）

### 4.1 Agent / AgentHandle / Outcome

```rust
// src/agent/engine.rs
pub struct AgentHandle {
    pub commands: UnboundedSender<AgentCommand>,
    pub events:   UnboundedReceiver<AgentEvent>,
    pub task:     JoinHandle<...>,
}

impl Agent {
    pub fn builder() -> AgentBuilder;
    pub fn spawn(self) -> AgentHandle;                         // 约 1108 行
    pub async fn run_to_completion(self, input, AutoRespond) -> Outcome; // 约 1193 行
}

pub enum AutoRespond { AllowAll, DenyAll }

pub struct Outcome {
    pub text: String,
    pub tool_results: Vec<ToolResult>,
    pub stop: StopReason,
    pub error: Option<String>,
    pub http_status: Option<u16>,
    pub error_code: Option<String>,
    pub provider_retryable: bool,
    pub policy_intervention: Option<PolicyIntervention>,
}
```

`spawn()` 依次做三件事：

1. 用 snapshot 中的 `turn_counter`/`request_counter` 播种 ID 计数器。旧快照没有这两个字段时，用 `SessionSnapshot::derive_counters` 从消息的 meta 中取最大值。
2. 调用 `provider.bind_session_id(..)`，用于发送前缀缓存亲和头 `x-atomcode-session-id`。
3. `tokio::spawn(session_loop)`。

`finish_one_shot` 中有一条约定：任务 panic、被取消、或通道关闭时**没有收到 `TurnComplete`**，一律记为 `StopReason::InternalError`。注释原话的意思是：“通道关闭 ≠ 完成契约”。

### 4.2 AgentBuilder 默认值（engine.rs 约 4588–4990 行）

| 字段 | 默认 | 说明 |
|---|---|---|
| `provider`、`tools` | 必填 | `build()` 时校验 |
| `persona` | 空 | 系统提示由宿主提供 |
| `max_rounds` | `None` | 不限制 round 数；可配合 `round_cap_checkpoint` 使用 |
| `max_provider_retries` | 3 | 可重试的 provider 错误 |
| `tool_loop_policy` | `None` | 精确循环守卫，需显式开启；阈值默认 warn 3 / stop 5；`ToolLoopPolicy::new` 校验 `warn ≥ 2 && warn < stop` |
| `max_continuations` | `Some(50)` | 注释称“无限续轮是一类 bug”；可用 `unbounded_continuations()` 显式关闭 |
| `max_tool_result_bytes` | 64 KiB（`DEFAULT_MAX_TOOL_RESULT_BYTES`） | 超限时保留头尾、删中间，插入 `…[truncated: N of M bytes elided by kernel cap]…`；在 UTF-8 边界处切分，结果确定 |
| `max_parallel_tools` | `None` | 为 None 时读环境变量 `ATOMCODE_MAX_PARALLEL_TOOLS`，默认 4，clamp 到 [1, 256] |
| `compaction` | `NoCompaction` | 默认永不压缩 |
| `compact_threshold` | `None` | |
| `compaction_checkpoint` | `None` | 压缩前持久化，见 `checkpoint.rs` |
| `stream_timeout`、`first_token_timeout`、`request_timeout` | `None` | 都由宿主设置 |
| `chat_options` | `ChatOptions::default()` | |
| `working_dir`、`shared_cwd: Arc<RwLock<PathBuf>>` | `None` | |
| `cancel_token` | `None` | 每个 turn 派生一个 child token |
| `session_id` | `None` | |
| `clock` | `SystemClock` | 可注入，用于确定性测试 |
| `keep_interrupted_context` | `false` | 即“取消 = 撤销”整个 turn |
| `round_cap_checkpoint` | `false` | 命中 round 上限时是否询问宿主 |
| `middleware`、`hooks` | 空 | 都按注册顺序执行；`hooks()` 是追加别名；`build` 时包装成 `HookChain` |

### 4.3 命令与事件（`src/event.rs`）

```rust
pub enum AgentCommand {                       // 约 167 行
    SendMessage { text, images },
    SendMessageWithContext { .. },            // 带 ContextSource 的注入
    SendSyntheticMessage { .. },
    PeerNote { from, text },
    Respond { id, value },                    // 回答 AgentEvent::Request
    Snapshot,
    Compact { focus: Option<String> },
    Cancel,
    Shutdown,
    Tagged { id, command: Box<AgentCommand> },
    Subscribe { session, from: SeqNo },       // ┐
    Unsubscribe { .. },                       // │ 这几个在内核引擎中是 no-op，
    Invoke { id, session, name, args, images },// │ 属于 harness 会话日志的协议
    To { session, command },                  // ┘
}

pub enum CommandError { StaleQuestion, NotRunning, Unavailable, Busy, NotFound, Unsupported }

pub enum ContextSource { Peer, Memory, Reminder, Continuation, CompactionSummary,
                         PersonToMember, TeamNote }
```

`AgentEvent`（约 359 行）的变体按用途分组如下：

| 组 | 变体 |
|---|---|
| 生命周期 | `TurnStarted{turn}`、`TurnComplete{turn, reason: StopReason, provider_failure}`、`Cancelled`、`Snapshot(..)` |
| harness 协议 | `Accepted`、`Rejected`、`Fact(Box<session::Committed>)`、`Described`、`AgentAdded`、`AgentRemoved`、`Invoked{id, output, failed, queued}`、`StatusChanged` |
| 流式输出 | `TextDelta`、`Reasoning`、`ReasoningDiscarded`、`ToolCallStreaming`、`ContextAdded` |
| 工具 | `ToolBatchStarted`、`ToolBatchCompleted`、`ToolStarted`、`ToolProgress`、`ToolResult`、`PolicyIntervention` |
| 交互 | `Request{id, kind, payload}`（等待 `AgentCommand::Respond`） |
| 观测 | `Usage(MessageMeta)`、`Warning`、`Steered{count, inputs}` |
| 恢复 | `StreamRecovery`、`ProviderRetry`、`OutputTruncationRecovery`、`RateLimited{reset_at_display, reset_label, secs_until_reset, auto_resuming, server_message}` |
| 错误 | `Error{message, http_status, code, retryable, retry_after_secs, ends_turn}` |
| 压缩 | `CompactionStarted`、`Compacted`、`CompactionFailed` |

`StopReason`（约 95 行）的取值：

```text
Stopped(默认) | MaxRounds | MaxContinuations | RepeatLoop | ToolLoopDetected |
ProviderError | InternalError | Timeout | Cancelled | PromptRejected(serde alias InputRejected) |
PolicyDenied | RateLimited | StoppedByPolicy | RunawayFuse | InvariantViolated
```

`folded_for_runtime_drivers()` 会把较新的变体折叠成旧驱动能识别的值：`StoppedByPolicy` 和 `RunawayFuse` 折叠为 `MaxRounds`，`InvariantViolated` 折叠为 `ProviderError`。这是一种向后兼容手段。

其它常量：

- `ROUND_CAP_CHECKPOINT_KIND`、`OUTPUT_TRUNCATION_CHECKPOINT_KIND`：作为 `AgentEvent::Request.kind`。
- `PolicyIntervention` 目前只有 `credential_shell_blocked` 一种。

### 4.4 LifecycleHooks（`src/hook.rs` 约 204 行）

```rust
pub struct TurnCtx {
    pub session_id, turn_id, request_id, round, max_rounds,
    pub cache_epoch, context_window, used_tokens,
}

#[async_trait]
pub trait LifecycleHooks: Send + Sync {
    async fn session_start(&self, convo: &Conversation, resumed: bool) {}
    async fn user_prompt_submit(&self, text: &mut String) -> Result<(), String> { Ok(()) }
    async fn turn_start(&self, ctx: &TurnCtx) {}
    async fn checkpoint_taken(..) {}
    async fn pre_request(&self, msgs: &mut Vec<Message>, ctx: &TurnCtx) {}  // 只改本次请求的 clone
    async fn pre_request_options(&self, opts: &mut ChatOptions, ctx: &TurnCtx) {}
    async fn on_request(&self, msgs: &[Message], ctx: &TurnCtx) {}           // 只读
    fn on_text_delta(..) {}  fn on_reasoning_delta(..) {}
    async fn on_model_response(&self, msg: &Message, ctx: &TurnCtx) {}
    async fn offer_continuation(..) -> Option<String> { None }
    async fn offer_typed_continuation(..) -> Option<Continuation> { None }
    async fn turn_complete(..) {}
    async fn on_error(..) {}
    async fn on_rate_limit(&self, hint: &RateLimitHint) -> Option<RateLimitDecision> { None }
    async fn session_end(..) {}
}
```

- `HookChain`（约 395 行）的组合语义：
  - 按注册顺序链式调用；
  - `user_prompt_submit` 遇到第一个 `Err` 即短路，turn 以 `PromptRejected` 结束；
  - `offer_continuation` 取第一个 `Some`。
- `Continuation { text, kind: Generic | VerifyCadence | TruncationResume, visibility: Normal | InternalControl }`。
- `RateLimitDecision::{WaitAndRetry{secs}, Pause{..}}`；常量 `RATE_LIMIT_AUTO_WAIT_SECS = 120`。
- **panic 契约**：hook、middleware、tool、compaction strategy 都不允许 panic。原因是 workspace 的 release profile 设置了 `panic = "abort"`，`catch_unwind` 在 abort 模式下无效。

### 4.5 Tool / ToolMiddleware / RequestCtx

```rust
// src/tool.rs
pub struct ToolCall   { pub id: String, pub name: String, pub arguments: String /* 原始 JSON 文本 */ }
pub struct ToolResult { pub call_id: String, pub content: String, pub is_error: bool, pub images: Vec<ImageContent> }
pub struct ToolDef    { pub name, pub description, pub parameters: serde_json::Value }
pub struct ToolContext { pub working_dir, pub cancel: CancellationToken,
                         pub progress: ProgressSink, pub requester: Requester }

#[async_trait]
pub trait Tool: Send + Sync {
    fn name(&self) -> &str;
    fn description(&self) -> &str;
    fn parameters_schema(&self) -> serde_json::Value;
    fn risk(&self) -> RiskLevel { .. }            // 仅作参考
    fn read_only_hint(&self) -> bool { false }
    fn self_bounds_output(&self) -> bool { false } // 工具自行限制输出时可豁免内核上限（待确认细节）
    fn parallel_safe(&self) -> bool { self.read_only_hint() }
    fn always_grant_scope(..) / allow_all_group(..) / take_policy_intervention(..)
    async fn execute(&self, args: &str, ctx: ToolContext) -> ToolResult;
}
```

- `ToolRegistry` 内部是 `BTreeMap`，因此工具顺序确定。
  - `mount()` 返回 `MountedTools`。
  - `mount_updatable()` 额外返回 `MountedToolsPublisher`，用于运行中更新工具目录（ADR 0002：动态 MCP 工具目录）。
  - 每个 `MountedToolsSnapshot` 带一个 `ToolCatalogRevision`。turn 开始时调用 `tools.snapshot()`，**整个 turn 内工具集固定**，以保护前缀缓存。

```rust
// src/middleware.rs
#[async_trait]
pub trait ToolMiddleware: Send + Sync {
    async fn before(&self, call: &mut ToolCall, tool: &Arc<dyn Tool>, ctx: &RequestCtx) -> BeforeOutcome;
    async fn after(&self, result: &mut ToolResult, tool: Option<&Arc<dyn Tool>>) -> AfterOutcome;
}
pub enum BeforeOutcome { Proceed, Ask(..), Allow, Deny(..), DenyTurn(..), DenyTurnWithIntervention(..) }
pub enum AfterOutcome  { Proceed, Block { reason: String } }
```

middleware 的顺序会影响结果，注释明确写了这一点：**会改写参数的 middleware 必须排在审批之前**，否则用户批准的不是最终执行的参数。

`RequestCtx`（`src/request.rs`）提供两个能力：`emit(event)`，以及 `request(kind, payload) -> Value`。

- 后者内部用一个 `oneshot` 映射表等待宿主的 `AgentCommand::Respond`。
- 超时或取消时返回 `Value::Null`，也就是 **fail-closed**：调用方必须把 Null 当作拒绝。
- `Requester` 有两个来源：`Kernel`（走事件通道）和 `Host(fn)`（宿主直接回调）。

### 4.6 Provider / Stream

```rust
// src/provider.rs
pub struct ChatOptions {
    pub reasoning_effort: Option<ReasoningEffort>,   // Low/Medium/High/XHigh/Max
    pub max_tokens: Option<u32>,
    pub temperature: Option<f32>,
    pub reasoning_loop_guard: ..,
    pub tool_choice: Option<ToolChoice>,             // Auto/Required/Specific/None
    #[serde(skip)] pub rate_limit_retry_owner: ..,   // Kernel | Provider
    #[serde(skip)] pub request_recovery: ..,         // RequestRecoveryBudget
}

#[async_trait]
pub trait LlmProvider: Send + Sync {
    fn model_name(&self) -> &str;
    fn context_window(&self) -> u32;
    fn supports_vision(&self) -> bool;
    fn effort_levels(&self) -> ..;
    fn replays_reasoning(&self) -> bool;
    fn bind_session_id(&self, id: &str) {}
    async fn chat_stream(&self, messages: &[Message], defs: &[ToolDef], opts: &ChatOptions)
        -> BoxStream<'static, StreamEvent>;
}

// src/stream.rs
pub enum StreamEvent {
    TextDelta(String), Reasoning(String),
    ReasoningSignature { opaque, provider },
    ToolCall(ToolCall), ToolCallDelta { .. },
    Usage(TokenUsage),            // 多次 Usage 按 merge_max 合并
    ResponseId(String), ResponseModel(String),
    Error(ProviderError), Malformed(String),
    Done { truncated: bool },
}
```

- `ProviderError::is_context_overflow()` 通过 9 个关键字匹配判断上下文溢出。
- 内核内部使用的错误 code 常量有 `open_timeout`、`stream_transport_interrupted`、`stream_idle_timeout`。

### 4.7 Message / Conversation / SessionSnapshot（`src/message.rs`）

```rust
pub enum Role { System, User, Assistant, Tool }

pub struct Message {
    pub role: Role,
    pub text: String,
    pub tool_calls: Vec<ToolCall>,
    pub tool_call_id: Option<String>,
    pub is_error: bool,
    pub meta: Option<MessageMeta>,               // sidecar，永不渲染进 text
    #[serde(default)] pub synthetic: bool,       // 内核注入（摘要/续轮提示/恢复提示）
    #[serde(default, skip_serializing_if="Option::is_none")] pub internal_origin: Option<String>,
    #[serde(default)] pub reasoning: Option<String>,        // 扁平思考文本（OpenAI 兼容路径）
    #[serde(default)] pub images: Vec<ImageContent>,
    #[serde(default)] pub reasoning_blocks: Vec<ReasoningBlock>, // 带签名的思考块（Anthropic 等）
}

pub struct ReasoningBlock { pub text: String, pub opaque: Option<String>, pub provider: Option<String> }
// 不变量：opaque.is_some() ⇒ provider.is_some()（签名绑定 provider，换模型后回放会被拒）

pub struct MessageMeta {
    pub tokens: TokenUsage, pub elapsed_ms: u64, pub reasoning_elapsed_ms: u64,
    pub ctx_window: u32, pub used_tokens: u32, pub utilization: f32, pub round: u32,
    pub turn_id: u64, pub request_id: u64,
    pub provider_response_id: Option<String>, pub provider_model: Option<String>,
    pub session_id: Option<String>,
    pub finish_reason: String,   // "stop" | "tool_calls" | "length"
}

pub struct Conversation { pub messages: Vec<Message>, #[serde(default)] pub cache_epoch: u64 }

pub const SNAPSHOT_VERSION: u32 = 1;
pub struct SessionSnapshot {
    pub version: u32, pub messages: Vec<Message>,
    #[serde(default)] pub cache_epoch: u64,
    #[serde(default)] pub turn_counter: u64,
    #[serde(default)] pub request_counter: u64,
}
```

`Conversation` 的关键方法：

| 方法 | 语义 |
|---|---|
| `backfill_cancelled_tool_results()` | 为没有配对结果的 tool_call **追加**一条 `(cancelled)` 结果。只追加，不修改已有消息，因此不破坏前缀缓存 |
| `repair_pairing(&mut Vec<Message>)` | 在发送前修复 tool_use 与 tool_result 的配对，只作用于请求的 clone |
| `fold_oldest_images_to_budget(msgs, budget)` | 把最旧的图片折叠掉，直到不超过 `IMAGE_SEND_BUDGET_BYTES = 14MB` |
| `sacred_floor()` | 受保护前缀的末端：开头的 System 消息加上**第一条真实（非 synthetic）用户消息** |
| `last_pressure()` | 返回最近一条 assistant 消息 meta 中的 `(ctx_window, used_tokens, utilization)` |
| `prepare_plan` / `commit_prepared` / `apply_plan` | 压缩分两阶段：先准备，再写 checkpoint，最后提交。提交成功时 `cache_epoch += 1` |

压缩缝的设计：

```rust
#[async_trait]
pub trait CompactionStrategy: Send + Sync {
    async fn plan(&self, view: &CompactionView<'_>) -> CompactionPlan;   // 只提议
    fn will_summarize(&self, view: &CompactionView<'_>) -> bool { false } // 廉价预判：要不要发 CompactionStarted
}
pub struct CompactionPlan {
    pub diagnostic: Option<CompactionDiagnostic>,
    pub drain_from: usize, pub drain_to: usize,     // 删除 [from, to)
    pub summary: Option<String>,                    // 在 drain_from 处插入一条 synthetic User
    pub rewrites: Vec<(usize, String)>,             // 原索引空间中的原地改写（microcompact stub）
    pub resume_note: Option<String>,                // 末尾追加 synthetic User
}
pub enum CompactTrigger { Auto { utilization }, Manual { focus }, Overflow { attempt: u8 } }
```

- **只有内核能写会话**：strategy 只能看到只读的 `CompactionView`。内核在 apply 时会：
  - 再次 clamp `sacred_floor`；
  - 执行**净亏损守卫**：压缩后不比压缩前小就拒绝；
  - 把 rewrite 的原索引翻译到新 Vec，落在被删范围内或 sacred 前缀内的 rewrite 静默跳过。
- `ParentPromptContext` / `ParentPromptReplay` 支持“缓存安全的压缩 fork”：摘要请求复用父会话的消息前缀和工具集，从而命中 provider 的热缓存。
- `CompactionDiagnostic` 只用于展示，不会写进会话。取值有 `summary_failed`、`summary_timed_out`、`summary_context_exceeded`、`summary_incomplete`、`summary_request_failed`、`summary_authentication_failed`、`summary_request_rejected`、`summary_rate_limited`、`not_smaller`。

### 4.8 会话事实词汇（`src/session.rs`）

这个文件只定义**词汇**，日志本身由 harness 持有（ADR 0024 §6）。头注释解释了为什么用事件而不是消息：`Vec<Message>` 无法表达 UI 重放需要的原始 chunk、压缩的切点、注入内容的出处。模型视图由 `derive_messages` 从日志**投影**出来。

```rust
pub type SeqNo = u64;                          // 单调；看到 n 的消费者从 n+1 续读
pub const SESSION_FORMAT_VERSION: u32 = 15;

#[serde(tag = "kind", rename_all = "snake_case")]
#[non_exhaustive]
pub enum SessionEvent { .. }                   // 见下表

pub struct LoggedEvent { pub seq: SeqNo, pub at: u64 /*unix ms*/, pub event: SessionEvent }
pub struct Committed   { pub session: String, pub seq: SeqNo, pub at: u64, pub event: SessionEvent }
pub struct SessionHeader { version, id, created_at, cwd, parent, inherited: usize,
                           context: Option<String>, member: Option<MemberHeader> }
pub struct MemberHeader  { name, role, task, model, effort, worktree, branch, scope: Vec<String> }
```

| `kind` | 关键字段 | 对模型可见 | 说明 |
|---|---|---|---|
| `context_retention` | turn, source, active, bytes, sha256 | ✔ | 用户显式保留原始上下文（v14） |
| `turn_start` | turn | | |
| `user_message` | turn, text, images | ✔ | |
| `step_start` / `step_end` | turn, step, (tool_calls) | | step 是一次模型请求加上它调用的工具（ADR 0005） |
| `request_header` | turn, round, model, reason: append/series | | 请求失败时也会写，失败的 round 不会表现为日志空洞 |
| `assistant_chunk` | turn, round, delta, reasoning | | **transient**，不落盘 |
| `reply_checkpoint` | turn, round, text, reasoning, reset | | 增量恢复数据（v15） |
| `reasoning_discarded` | turn, round | | transient |
| `assistant_message` | turn, round, text, reasoning, tool_calls, reasoning_blocks, meta | ✔ | |
| `tool_started` | turn, round, call | | 只有通过所有门禁的调用才会写；携带的是**改写后**的参数 |
| `tool_result_logged` | turn, round, call_id, content, is_error, images | ✔ | |
| `injected` | turn, text, origin: `InjectionOrigin` | ✔ | origin 取值：peer{from}、memory、reminder、skill{name}、continuation、internal_nudge、compaction_summary、person_to_member、team_note |
| `asked` / `answered` | question / answer, by | | 审批问答也写进日志（“一个屏幕，一份日志”）。`asked` 在提问**之前**提交；`answered.answer=None` 表示拒绝或无人应答 |
| `compacted` | turn, through, summary, from | ✔ | 压缩改变的是投影，不改历史，旧事件仍保留 |
| `usage` | turn, round, usage | | |
| `tool_results_stubbed` | turn, through | ✔ | 旧格式，已不再写入，但仍会投影 |
| `messages_rewritten` | turn, texts: [{seq, text}] | ✔ | 逐字记录替换文本，保证旧日志的投影稳定不变 |
| `notice` | turn, notice: `NoticeKind`, detail, retry | | 人可见、模型不可见；NoticeKind 取值有 rate_limited、overflow_compacted、stream_recovered、provider_retry、output_truncated、output_left_cut_off、compacting、compaction_degraded、config_skipped、member_not_restored、session_interrupted |
| `titled` | turn, title, user_set | | |
| `rate_limit_paused` | turn, pause | | |
| `interrupted` | turn, undone | ✔ | 只有**人**取消时才写；harness 为了重配置或关机而停止 turn 时不写 |
| `partial_reply` | turn, round, text, reasoning | ✔（仅 text） | 取消时已经流出的部分回复 |
| `stopped` | turn | | 成员被永久停止（ADR 0024 §13） |
| `rewound` | turn, to, scope: Conversation/Code/Both | ✔ | undo 或 rewind 不删除事实，只是投影时排除 |
| `checkpointed` | turn, id | | 工作区快照的 id |
| `policy_intervention` | turn, intervention | | |
| `turn_end` | turn, stop: StopReason, error | | 直接存 enum，避免用字符串匹配 |

辅助函数：

- `renumber(events, first)`：重新编号，同时平移 `through`、`from`、`source`、`rewrites.seq` 等内部引用。
- `visible_turns`、`undone_turns`、`rewound_turns`、`retained_events`。
- `derive_traced`：每条消息带 `Provenance::{Event, Summary, Derived}(SeqNo)`。
- `build_compact_stub(tool_name, output, success)`：生成首行加省略号的 stub；预览取头 1400 字符、尾 400 字符，至少省略 896 字符才使用预览形式。
- 审批答案常量：`ANSWER_ALLOW="allow"`、`ANSWER_ALWAYS="allow_always"`、`ANSWER_ALWAYS_ALL="allow_always_all"`、`ANSWER_DENY="deny"`。

---

## 5. 关键流程

### 5.1 会话主循环 `session_loop`（engine.rs 约 1529 行）

```
spawn ─► hooks.session_start(convo, resumed)
          │（snapshot.version 不支持 → Error 事件 + 以空会话启动）
          ▼
   ┌──── idle：await commands.recv() ─────────────────────────────┐
   │ Shutdown                 → break                              │
   │ Cancel                   → rt.cancel_pending()                │
   │ Respond{id,value}        → rt.resolve(id,value)               │
   │ Snapshot                 → emit Snapshot                      │
   │ Compact{focus}           → 手动压缩（Manual trigger）          │
   │ SendMessage / WithContext / Synthetic / PeerNote              │
   │                          → process_send_message → drain_pending│
   │ Subscribe/Unsubscribe/Invoke/To → no-op（harness 协议）        │
   │ Tagged{id,cmd}           → untagged() 后按上面规则处理          │
   └───────────────────────────────────────────────────────────────┘
```

### 5.2 `process_send_message`（约 1756 行）

```
1. hooks.user_prompt_submit(&mut text)
      Err → Error(ends_turn=false) + TurnComplete(PromptRejected)，返回
2. 如果是真实用户输入 → 重置 tool-loop 守卫状态
3. 任务边界：should_compact？（按 live window 重算 used_tokens）→ Auto 压缩
4. rollback_len = convo.len()；push 上下文与用户消息；铸造 turn CancellationToken
5. select! {
     run_turn(..)  => 完成
     cmd = commands.recv() => match cmd {
        Shutdown → internal_cancel=true; token.cancel(); cancel_pending; 清空 steer；结束后发 Snapshot
        Cancel   → token.cancel(); cancel_pending; 清空 steer
        Snapshot | Synthetic | PeerNote | WithContext | Compact → pending 队列（FIFO）
        SendMessage（普通） → steer 缓冲：在下一个 round 边界折叠进当前 turn，发出 Steered{count, inputs}
     }
   }
```

**steer** 是这里的关键设计：用户在 turn 进行中追加的消息不会新开 turn，也不会被丢弃，而是在下一次请求前作为用户消息并入上下文。

### 5.3 `run_turn` 单 turn 循环（约 2192–4588 行）

```mermaid
flowchart TD
  A[turn_start hook / TurnStarted / tools.snapshot / 铸造 turn_id] --> R{round 循环}
  R --> C1[request_id + TurnCtx]
  C1 --> C2{max_rounds 到达?}
  C2 -- 是且 round_cap_checkpoint --> Q1[Request round_cap_checkpoint<br/>回复 continue → 再加一份上限]
  C2 -- 是且未开启 --> END1[MaxRounds]
  C2 -- 否 --> C3[吸收 steer 缓冲]
  C3 --> C4[clone 消息 → pre_request → repair_pairing]
  C4 --> C5[发送前紧急压缩 Overflow 阶梯 ≤3]
  C5 --> C6[pre_request_options / on_request]
  C6 --> O{打开流 vs cancel}
  O -- 上下文溢出 --> CMP[Overflow 压缩 → 重试本 round]
  O -- 429 --> RL[on_rate_limit：WaitAndRetry / Pause<br/>首次静默 1s；保险 5 次]
  O -- 可重试 --> RT[指数退避 3s→30s；ProviderRetry]
  O -- 其他 --> END2[ProviderError]
  O -- ok --> S[消费流：首 token 超时 / idle 超时]
  S -- 无内容 idle --> RE[重连 ≤5，退避 200ms→8s]
  S -- 有部分内容超时 --> PR[持久化部分 assistant + StreamRecovery + 续接提示 ≤1]
  S -- 空完成 --> EM[重试 ≤5，退避 1,1,2,2,3s]
  S -- 完成 --> M[MessageMeta / on_model_response / Usage / push]
  M --> T{有 tool_calls?}
  T -- 否 --> N{steer? 截断? typed continuation?}
  N -- 截断 --> TR[自动续写 ≤4 / 询问 output_truncation_checkpoint]
  N -- continuation --> R
  N -- 无 --> END3[Stopped]
  T -- 是 --> X[三阶段工具执行]
  X --> G[取消? 策略拒绝? 图片? 循环守卫? 重复保险?]
  G --> R
```

### 5.4 三阶段工具执行（约 3788 / 4031 / 4252 行）

```
批次：去重后 ≥ 2 个调用 → ToolBatchStarted … ToolBatchCompleted

① CLASSIFY（顺序）
   - 同 id 重复 → Skip
   - 流被截断 → 整批报错，提示“拆分调用”
   - 硬策略拒绝 → 压制同批其它调用
   - 同 name + 规范化参数重复 → 返回 stub 结果
   - 未知工具 → 报错结果
   - middleware.before 链：Proceed / Ask(→ RequestCtx.request) / Allow / Deny / DenyTurn / DenyTurnWithIntervention

② EXECUTE（并发）
   FuturesOrdered + Semaphore(max_parallel_tools)
   parallel_safe() 的工具拿 RwLock 读锁；其它拿写锁（写类工具相互串行、且排斥读）

③ APPLY（按原顺序）
   middleware.after → 64KiB cap → hooks.on_error（如为错误）→ 收集 images
   → emit ToolResult → push Message::tool_result
   → AfterOutcome::Block{reason} 时插入一条合成 user 消息

批次后：
   - cancel → finish_cancelled
   - 策略拒绝 → PolicyIntervention 事件 + TurnComplete(PolicyDenied)
   - 有图片 → 一条合成 user 消息携带图片（tool_result 本身不总能带图）
   - 精确循环守卫：Warn → 静默向模型发纠偏消息；Stop → ToolLoopDetected
   - 粗粒度重复保险：REPEAT_NUDGE_AT=3 时提示，MAX_REPEAT_ROUNDS=6 时 RepeatLoop
```

### 5.5 取消：`finish_cancelled`（约 2128 行）

```
默认（keep_interrupted_context=false）：
    convo.messages.truncate(rollback_len)     // 撤销整个 turn（包括用户输入）
keep_interrupted_context=true 且本 turn 已产生工作：
    convo.backfill_cancelled_tool_results()   // 只追加，补齐 tool_result 配对
非内部取消（不是 Shutdown）：
    push Message::user_interruption()         // internal_origin = "atomcode.user_interruption"
emit Cancelled；emit TurnComplete(Cancelled)
```

### 5.6 一次性调用 `run_to_completion`

```
spawn → send SendMessage → 循环读事件：
   Request{..} → 按 AutoRespond 自动 Respond(allow/deny)
   TextDelta 累积、ToolResult 收集、Error 记录
   TurnComplete → Outcome
通道提前关闭 / panic / 无 TurnComplete → StopReason::InternalError
```

---

## 6. 配置项与环境变量

内核不读配置文件，所有参数都通过 `AgentBuilder` 传入。内核**会读**的环境变量只有下表第一项：

| 变量 | 默认 | 读取处 | 说明 |
|---|---|---|---|
| `ATOMCODE_MAX_PARALLEL_TOOLS` | 4（clamp 1..=256） | engine.rs | builder 的 `max_parallel_tools=None` 时生效 |
| `ATOMCODE_FIRST_TOKEN_TIMEOUT_SECS` | 600s | 宿主设置，内核只在提示文本中引用 | 首 token 超时 |
| `ATOMCODE_STREAM_TIMEOUT_SECS` | 300s | 同上 | 流空闲超时 |

**engine.rs 中的常量**（文件开头约 1–300 行）：

| 常量 | 值 | 用途 |
|---|---|---|
| `MAX_OVERFLOW_ATTEMPTS` | 3 | 上下文溢出的压缩阶梯次数 |
| `IMAGE_SEND_BUDGET_BYTES` | 14 MB | 单次请求的图片预算 |
| `MAX_STREAM_RETRIES` | 5 | 无内容 idle 时重连；退避 200ms 起翻倍，上限 8s |
| `MAX_PARTIAL_STREAM_RECOVERIES` | 1 | 有部分内容时的续接次数 |
| `MAX_RECOVERY_TOOL_RECEIPTS` / `MAX_RECOVERY_RECEIPT_BYTES` | 128 / 8 MB | 恢复时附带的工具回执上限 |
| `MAX_RATE_LIMIT_WAITS` | 5 | 429 等待保险 |
| `SILENT_FIRST_RATE_LIMIT_RETRY` | 1s | 第一次 429 静默重试 |
| `EMPTY_RESPONSE_MAX_RETRIES` | 5 | 退避 1,1,2,2,3s |
| `MAX_TRUNCATION_CONTINUATIONS` | 4 | `finish_reason=length` 后的自动续写次数 |
| `DEFAULT_MAX_OUTPUT_TOKENS` | 16384 | 计算有效输入窗口时使用 |
| `MAX_REPEAT_ROUNDS` / `REPEAT_NUDGE_AT` | 6 / 3 | 粗粒度重复保险 |
| provider 重试退避 | 基数 3s 指数增长，上限 30s；Retry-After 上限 60s | |
| `UNKNOWN_WINDOW_SAFE_FLOOR` | 128k | 窗口未知时的保守值 |

有效输入上限的计算公式：

```text
effective_input_limit = window − (max_tokens or 16384) − margin
margin = clamp(window / 8, 16k, 128k)
```

---

## 7. 持久化格式与协议

1. **`SessionSnapshot`（JSON，`SNAPSHOT_VERSION = 1`）**：完整保存 `Vec<Message>`、`cache_epoch`、`turn_counter`、`request_counter`。
   - 所有新增字段都带 `#[serde(default)]`，属于“加法式演进”，因此 v1 版本号至今没有变化。
   - 读取方先比较 `version`；不认识时，内核发出 `Error` 并以空会话启动。
2. **会话日志（`SESSION_FORMAT_VERSION = 15`）**：
   - 文件开头一行是 `SessionHeader`，后面是 `LoggedEvent`/`Committed`。
   - 事件 JSON 用 `{"kind": "...", ...}` 作为内部 tag，字段名为 snake_case。
   - 枚举标注了 `#[non_exhaustive]`；读取方遇到不认识的 kind，就把整个文件视为“比自己新”，拒绝读取。
   - 文件落盘由 harness 和 capabilities 负责，见 04-harness。
   - 版本注释记录了演进：v13 加 `InjectionOrigin::Skill`，v14 加 context retention，v15 加 reply checkpoints 和 SessionInterrupted。
3. **AgentCommand/AgentEvent**：通过进程内的 `tokio::mpsc` 无界通道传递，带 serde 派生，因此可以被 daemon 等桥接到网络上（待确认具体线协议）。
4. **请求/应答协议**：
   - 内核发出 `AgentEvent::Request{id, kind, payload}`，宿主用 `AgentCommand::Respond{id, value}` 回答。
   - 重复回答或迟到的回答会得到 `CommandError::StaleQuestion`。
   - 超时或取消时内核拿到 `Null`，按 fail-closed 处理。
5. **前缀缓存头**：`bind_session_id` 让 provider 携带 `x-atomcode-session-id`，引导网关把同一会话路由到同一缓存。

---

## 8. 扩展点

| 缝 | trait | 注入方式 | 一致性检查 |
|---|---|---|---|
| 模型 | `LlmProvider` | `AgentBuilder::provider` | `conformance::provider::{check, check_stream_wellformed, check_stream_reconstruction}` |
| 工具 | `Tool` | `ToolRegistry::mount` / `mount_updatable` | `conformance::tool::{check, check_respects_cancel}` |
| 工具中间件 | `ToolMiddleware` | `AgentBuilder::middleware`（有序） | `conformance::middleware::check` |
| 生命周期钩子 | `LifecycleHooks` | `AgentBuilder::hooks`（有序，组成 `HookChain`） | `conformance::hooks::check` |
| 压缩策略 | `CompactionStrategy` | `AgentBuilder::compaction` | `tests/compaction*.rs` |
| 压缩前持久化 | `CompactionCheckpoint` | `AgentBuilder::compaction_checkpoint` | |
| 时钟 | `Clock` / `WallClock` | `AgentBuilder::clock` | `tests/determinism.rs` |
| 宿主请求 | `Requester::Host(fn)` | `ToolContext.requester` | |

`conformance` 模块的定位是“可嵌入 SDK 的契约检查器”：第三方可以用它测试**自己的**实现。每项检查有超时（`DEFAULT_CHECK_TIMEOUT = 2s`），结果汇总成 `ConformanceReport { Vec<CheckOutcome> }`。

---

## 9. 错误语义

- **turn 级结果统一用 `StopReason` 表达**。`Error{ends_turn}` 区分“只是告警”和“turn 已终止”，便于 UI 决定是否收起 spinner。
- provider 错误带 `http_status`、`code`、`retryable`、`retry_after_secs`。`TurnComplete.provider_failure` 让驱动方不必解析错误文本。
- **工具错误不会终止 turn**：工具错误以 `ToolResult{is_error:true}` 的形式回填给模型，同时触发 `hooks.on_error`。
- **策略拒绝分三级**：
  - `Deny`：本次调用得到错误结果；
  - `DenyTurn`：结束 turn，`StopReason::PolicyDenied`；
  - `DenyTurnWithIntervention`：额外发出 `PolicyIntervention`，例如 `credential_shell_blocked`，UI 据此给出恢复选项。
- **fail-closed**：`RequestCtx::request` 超时或取消返回 `Null`；snapshot 版本未知时以空会话启动，不会误读数据。
- **panic 等于进程终止**：所有注入代码都必须做到不 panic（`panic=abort`）。拒绝压缩应返回 `noop()`，工具出错应返回 `is_error`。
- 空响应（包括只有思考填充的情况）重试耗尽后以 `ProviderError` 结束，附带中文提示，措辞随窗口大小不同。
- 推理复读检测（`reasoning_loop.rs`）是保守的**精确环**检测，不使用语言或模型相关的启发式。
  - 第一次发现时提示 `RETRY_NOTICE`：“检测到推理复读，正在重新生成（1/1）...”；
  - 第二次发现时以 `STOP_NOTICE` 停止。

---

## 10. 测试与判据

`crates/atomcode-kernel/tests/` 下有 34 个集成测试文件，约 459 个 `fn`。按主题分组：

| 主题 | 文件 |
|---|---|
| 前缀缓存 | `cache_prefix.rs`（只追加不变量）、`determinism.rs` |
| 取消与存活 | `cancellation.rs`、`liveness.rs`、`turn_complete.rs` |
| 压缩 | `compaction.rs`、`compaction_provenance.rs`、`overflow_compaction.rs`、`context_summaries.rs` |
| 契约 | `conformance.rs`、`contract_guards.rs`、`hook_a2_surface.rs`、`hook_composition.rs`、`pre_request_guard.rs`、`spike_claims.rs` |
| 工具 | `tool_batch.rs`、`tool_call_streaming.rs`、`tool_loop_guard.rs`、`tool_progress.rs`、`tool_result_cap.rs`、`dedup.rs` |
| provider/流 | `fallible_stream.rs`、`failure_perception.rs`、`rate_limit.rs`、`usage_merge.rs`、`truncation_finish_reason.rs`、`chat_options.rs` |
| 推理 | `reasoning_loop.rs`、`reasoning_persist.rs` |
| 持久化 | `resume.rs`、`session_format.rs`、`projection_order.rs` |
| 其他 | `multimodal.rs`、`subagent.rs` |

判据风格：用 `testkit` 中的 `ScriptedProvider`、`RecordingProvider` 回放预设流，然后断言事件序列、`StopReason`，以及**发往 provider 的字节**，例如 cache_prefix 测试断言前缀逐字节不变。测试不访问网络。

---

## 11. 设计要点与陷阱

1. **前缀缓存纪律贯穿全局**：
   - `pre_request` 只改 clone，不改存储的消息；
   - `meta` 是 sidecar，不渲染进请求；
   - 压缩只发生在任务边界或溢出时，提交后 `cache_epoch` 自增；
   - 工具集在 turn 内冻结；
   - 截断确定性（同样输入得到同样字节）；
   - `backfill` 只追加不修改。
2. **取消即撤销**：默认回滚到 `rollback_len`，模型只看到一条“用户打断”标记，不会看到半截工作。Shutdown 不写这条标记。
3. **steer 而不是排队**：turn 进行中收到的普通消息会在 round 边界并入当前 turn；其它命令进入 FIFO，等 turn 结束后再处理。
4. **读写锁并发模型**：`parallel_safe` 默认等于 `read_only_hint`。读类工具并发执行，写类工具串行并且与读互斥，再用信号量限制总并发。结果按**原顺序**回填，保证确定性。
5. **默认关闭，只有两个保险默认开启**：`max_continuations=50` 和 64KiB 结果上限。宿主忘记配置超时，就可能出现“永远等待”的情况——这是有意为之，超时策略属于宿主。
6. **sacred floor**：真实的第一条用户消息（任务锚点）永远不会被压缩；synthetic 的摘要或恢复提示不算锚点。
7. **压缩“提议与提交”分离**：strategy 有 bug 也破坏不了不变量；净亏损守卫防止“越压越大”。
8. **思考块的签名绑定 provider**：`ReasoningBlock.opaque` 只能回放给生成它的 provider。换模型后回放会被拒，属于硬错误。
9. **陷阱：`AgentCommand` 中有一半变体在内核里是 no-op**（Subscribe/Invoke/To 等）。这说明命令与事件的词汇是**内核与 harness 共享**的，单独使用内核时不要依赖它们。
10. **陷阱：harness 并不运行这里的 `run_turn`**。修复循环行为时要确认改的是哪一份循环：`engine.rs` 还是 `harness/src/plugins/agent_loop.rs`。

---

## 12. 对 OpenTMD（Go）可借鉴之处

| AtomCode 做法 | OpenTMD 现状（`internal/agent`） | 建议 |
|---|---|---|
| `StopReason` 枚举，并在 `TurnComplete` 中携带 | `runLoop` 用 error 和字符串表达 | 引入 `type StopReason int` 和 `TurnComplete{Reason, ProviderFailure}`，headless、daemon、TUI 共用，避免靠字符串匹配 |
| 三阶段工具执行（classify → 并发 execute → 按序 apply），用读写锁区分读/写工具 | 工具顺序执行（`tool.Runtime.Execute`） | 在 `tool.Registry` 上给工具加 `ParallelSafe()`（默认等于只读），用 `errgroup` 加 `semaphore` 加 `sync.RWMutex`，结果按原顺序写回 |
| 64KiB 头尾截断、UTF-8 安全、确定性 | 需要确认 | 在 Runtime 层统一实现头尾截断，标记写成 `…[truncated: N of M bytes]…` |
| 同名同参的重复调用直接返回 stub，并结合精确循环守卫 | `loop_guard.go` 已有 3×/6× | 对齐语义：Warn 时注入纠偏消息，Stop 时用明确的 StopReason；按规范化参数做去重 |
| steer：运行中收到的消息在 round 边界折叠进当前 turn | TUI 运行中输入的处理方式待确认 | 在 `runLoop` 每轮开始前读取一个 `steerCh` 并入用户消息 |
| 取消即回滚到 `rollback_len`，加一条中断标记 | session 只在 loop 成功后保存（语义接近） | 显式写入中断标记消息，让模型知道上一轮被打断 |
| `pre_request` 只改 clone；meta 作为 sidecar | `buildSystemPrompt` 每轮重建 | 保持系统提示字节稳定（例如 memory 变化时才重建），以利用 DeepSeek 前缀缓存 |
| `CompactionStrategy` 只提议，内核校验 sacred floor 和净亏损后提交 | `internal/compaction` | 让 `/compact` 产出 plan，由 agent 校验“第一条真实用户消息不被删”和“压缩后更小” |
| `SessionSnapshot.version` 加上 `serde(default)` 式的加法演进 | session JSON | 增加 `version` 字段；Go 的 `json` 对缺失字段天然给零值，适合加法演进 |
| 会话以事件为权威，消息是投影（`derive_messages`） | 以消息为权威 | 长期方向：追加写 JSONL 事件（`turn_start`/`assistant_message`/`tool_result`/`compacted`/`rewound`），恢复时投影；压缩和 undo 不改历史 |
| 429 交给宿主的 `on_rate_limit` 决策（等待或暂停） | 待确认 | provider 层返回带 `RetryAfter` 的类型化错误，由 agent 决定等待还是暂停 |
| `conformance` 契约检查器 | 无 | 为 `Tool` 和 provider 接口提供 `conformancetest` 包，供 MCP 和自定义工具自检 |
| `RequestCtx.request` 超时返回 Null（fail-closed） | permission 审批 | 审批超时一律当作拒绝 |
