# 内核（atomcode-kernel）

> 领域中立、零 atomcode 内部依赖的一层。它只定义**类型与语义**：命令/事件、会话事实、工具与 provider 契约、回合引擎。审批、persona、代码智能都不在这里——内核有意不认识它们。

crate 入口：`crates/atomcode-kernel/src/lib.rs:1-40`。模块清单：

```text
agent/       回合引擎（engine.rs 6756 行）+ AgentHandle + description/catalog
checkpoint.rs 压缩检查点错误
clock.rs      WallClock 抽象
conformance.rs 一致性测试台
event.rs      AgentCommand / AgentEvent / StopReason（1101 行）
hook.rs       LifecycleHooks
message.rs    Message / Conversation / SessionSnapshot / CompactionPlan（含 apply_plan）
middleware.rs ToolMiddleware / BeforeOutcome / AfterOutcome
provider.rs   LlmProvider / ChatOptions / ToolChoice / ReasoningEffort
reasoning_loop.rs 重复思考熔断
request.rs    RequestId 等请求身份
session.rs    SessionEvent / SessionHeader / Committed / derive_messages（1789 行）
session_history.rs / session_retention.rs  历史与保留策略
stream.rs     StreamEvent
tool.rs       Tool / ToolDef / ToolCall / ToolResult / RiskLevel
testkit.rs / test_support.rs  测试台
```

## 1. 句柄协议：`AgentCommand`

`AgentCommand` 是前端对 agent 说话的唯一途径（`crates/atomcode-kernel/src/event.rs:167-289`）。

| 命令 | 语义 |
|---|---|
| `SendMessage { text, images }` | 人的下一段输入；`images` 是加法字段，老客户端只发 `{text}` 也能反序列化 |
| `SendMessageWithContext { text, images, context }` | 真用户输入 + 宿主合成的上下文，合成部分存成 `Message::synthetic_user`；一个命令仍然只有一个回合、一个终态 |
| `SendSyntheticMessage { text }` | 宿主注入的合成输入（如 goal 模式的自动续跑），与 `SendMessage` 走同一条执行路径，但消息按 synthetic 存，`sacred_floor` 会跳过它 |
| `PeerNote { from, text }` | 另一个会话的留言（本树不持有的 job 回报）。引擎按 synthetic prompt 跑，harness 记成 `from` 的留言而不是人说的话 |
| `Respond { id, value }` | 回答一个待处理的 `AgentEvent::Request`，按 id 关联 |
| `Snapshot` | 要一份每消息执行统计快照 |
| `Compact { focus }` | 手动压缩，无视 `compact_threshold` 一定执行；`focus` 只引导摘要主题 |
| `Cancel` | 停当前回合 |
| `Shutdown` | 关掉 agent |
| `Tagged { id, command }` | 信封：带回执（`Accepted`/`Rejected`）。不想要回执的驱动照旧发原命令 |
| `Subscribe { session, from }` | 订阅某会话的事实流：`from` 之后日志里已有的事实，加上此后每条新提交，**有序、不重不漏** |
| `Unsubscribe { session }` | 停止订阅 |
| `Invoke { id, session, name, args, images }` | 执行会话目录里的一条命令（ADR-0021 §10）；`id` 是回执，`Invoked` 携带结果 |
| `To { session, command }` | 信封：把命令发给 `session` 背后的 agent（团队成员）而非本连接驱动的这个（ADR-0021 §9、0023 §4/§8） |

被当场拒绝时返回 `CommandError`（`event.rs:296-312`）：`StaleQuestion`（问题已不再等待）、`NotRunning`（没有在跑的回合）、`Unavailable`、`Busy { reason }`、`NotFound`、`Unsupported`。

`Tagged`/`To` 是信封而不是给每条命令加字段，这样不需要回执或地址的调用方不受影响（`event.rs:222-233`）。

## 2. 事件流：`AgentEvent`

33 个变体（`event.rs:359` 起），按用途分组：

| 组 | 变体 | 说明 |
|---|---|---|
| 回合边界 | `TurnStarted { turn }`、`TurnComplete { turn, reason, provider_failure }` | 一个 `TurnComplete` 恰好对应一个 `TurnStarted`，取消、失败、关闭也算 |
| 回执 | `Accepted { command, turn, steered }`、`Rejected { command, error }` | 带的命令被接受/拒绝 |
| 订阅 | `Fact(Box<Committed>)`、`Described`、`AgentAdded`、`AgentRemoved`、`StatusChanged` | 内容只经 `Fact` 到达前端 |
| 目录命令 | `Invoked { id, output, failed, queued }` | `queued` 告诉前端这条命令是否还排了一个回合 |
| 文本/上下文 | `TextDelta`、`ContextAdded { text, source }` | `ContextAdded` 是模型可见但**不是人打的**上下文（成员报告、压缩摘要、记忆块），驱动**不得**画成人说的话 |
| 工具 | `ToolCallStreaming`、`ToolBatchStarted` / `ToolBatchCompleted`、`ToolStarted`、`ToolProgress`、`ToolResult` | `ToolStarted` 在通过全部闸之后才发（否则被拒的调用会被画成"开始后立即失败"） |
| 策略 | `PolicyIntervention { intervention }` | 硬边界停回合，附带驱动可安全恢复的契约 |
| 请求 | `Request { id, kind, payload }` | 中间件 ↔ 驱动的通用往返，内核不关心 kind |
| 统计 | `Usage(MessageMeta)`、`Snapshot { snapshot }` | 每次 LLM 调用的元数据；整段会话快照 |
| 错误 | `Error { message, http_status, code, retryable, retry_after_secs }` | 结构化错误码；`retryable` 由 provider 分类 |

`StopReason` 是回合终态的原因，取消/失败/熔断（`MaxRounds`/`MaxContinuations`/`RepeatLoop`/`ToolLoopDetected`/`Cancelled`/`PromptRejected`/`PolicyDenied` 等）与正常收尾用同一个类型表达，驱动不必靠字符串匹配（`event.rs:522-536`）。

## 3. 会话词汇：`SessionEvent`

会话日志的事实枚举定义在 `crates/atomcode-kernel/src/session.rs:144`，`#[serde(tag = "kind")]`，`#[non_exhaustive]`。

| 事实 | 用途 |
|---|---|
| `TurnStart` / `TurnEnd { stop, error }` | 回合边界与终态原因 |
| `UserMessage` / `AssistantMessage` / `AssistantChunk` / `PartialReply` | 人说的话、模型的成品消息、流式片段（瞬态）、取消时已读到的半截回复 |
| `StepStart` / `StepEnd` | 回合内的步边界（一次模型请求 + 它调的工具） |
| `RequestHeader { round, model, reason }` | 每次模型请求开始；失败也有，失败轮在日志里可见而不是靠空白推断 |
| `ReplyCheckpoint` | 增量恢复数据，不直接给模型 |
| `ToolStarted` / `ToolResultLogged` | 过了所有闸即将运行 / 工具结果（含图片） |
| `Injected { text, origin }` | harness 主动加入的模型可见文本（记忆、压缩摘要、技能展开、内部 nudge…） |
| `Asked` / `Answered` | 问人：问题本身与答案。先记问题后画，所以半途接入的前端能折叠出"正在等"的状态 |
| `Compacted { through, summary, from }`、`ToolResultsStubbed`、`MessagesRewritten` | 压缩：边界以上被摘要替换；工具结果改成存根；单条消息整体替换为既定文本（逐字提交，不在重放时重新计算） |
| `Usage` | token 用量 |
| `Notice` | 屏幕可见、模型不可见的事（重试、压缩中、输出被截断…） |
| `Titled { title, user_set }` | 会话命名；`user_set` 区分人起的名字与自动猜的 |
| `RateLimitPaused`、`Interrupted { undone }` | 限速暂停；人停了这一回合（`undone` 表示该回合的产物不再进模型投影） |
| `PolicyIntervention` | 硬边界及其恢复选项 |
| `Stopped` | 团队成员被永久停掉，lead 的 resume 不会把它带回来 |
| `Rewound { to, scope }` | 撤销/回退/恢复：`to` 起的事实不再进投影，但**留在日志里**；`scope` = conversation / code / both |
| `Checkpointed { id }` | 该回合开始时的 workspace checkpoint，供回退工作区 |
| `ContextRetention` | 人对"保留原始上下文"的显式决定 |

两个关键的自我声明：

- `is_transient()`：`AssistantChunk` 与 `ReasoningDiscarded` 只用于实时呈现，不落盘（`session.rs:497-506`）。
- `is_model_visible()`：参与模型投影的十个变体（`session.rs:527-543`），不变量检查器与 `derive_messages` 必须对这份集合达成一致。

### 3.1 版本与拒绝策略

`SESSION_FORMAT_VERSION = 15`（`session.rs:609`）。注释逐版记录了每一次破坏性变更（1→15）：新增 `ToolStarted`、`Asked`/`Answered`、`PolicyIntervention`、`Rewound`、`PartialReply`、`Stopped`、`MessagesRewritten`、`Checkpointed`、`ContextRetention`、`ReplyCheckpoint` 等。

策略是**拒绝而不是猜**：读到一个比自己新的版本、或者不认识的 `kind`，整个文件按「更新的版本」拒绝，而不是跳过那一行（`session.rs:545-600`）。

### 3.2 日志头与已提交事实

- `SessionHeader { version, id, created_at, cwd, member, … }` **不是事件**：事件是会话的"工作"，fork 继承父会话的事件前缀但不继承身份；头单独一行让 `session/list` 一文件读一行就能回答"哪些会话、从哪来、从何时起"（`session.rs:650-700`）。
- 可变的事实（如标题）才是事件，因为日志记录变化。
- `LoggedEvent { seq, at, event }`：时间在事件**旁边**而不在里面（ADR-0024 §14）——事件是发生了什么，`at` 是什么时候。
- `Committed { session, seq, at, event }`：广播时带上会话 id。一个进程跑不止一份日志（被委派的子 agent 有自己的），订阅者会看到全部；没有 id 就无法把子 agent 的 transcript 和父会话分开（`session.rs:745-770`）。

### 3.3 日志 → 消息

```rust
pub fn derive_messages(events: &[LoggedEvent]) -> Vec<Message>   // session.rs:812
pub fn derive_messages_with_meta(events: &[LoggedEvent]) -> Vec<Message>  // session.rs:861
```

内部是 `project(events, with_meta)`，对每条投影出的消息标注来源 `Provenance`（`session.rs:819-838`）：

- `Event(seq)` — 取这个序号事件的文本，也是 `MessagesRewritten` 的替换对象；
- `Summary(seq)` — 压缩摘要；
- `Derived(seq)` — 写在该事件旁边而非取自它：被取消调用的结果、中断通知、图片载体。

`folded_ranges` 计算所有仍生效的压缩区间（被 `Rewound` 撤回的压缩不再折叠）。**这是"日志变 prompt"的唯一位置**——任何别处组请求都是 bug。

## 4. 工具契约

`crates/atomcode-kernel/src/tool.rs`：

| 类型 | 行 | 内容 |
|---|---|---|
| `ToolCall { id, name, arguments }` | 32 | 模型请求的一次调用 |
| `RiskLevel` | 52 | 风险级，审批策略用 |
| `ToolResult { call_id, content, is_error }` | 58 | 结果 |
| `ToolDef { name, description, schema }` | 76 | 发给模型的工具描述 |
| `trait Tool` | 207 | 执行面：`name/description/schema/run`，`Send + Sync` |

中间件（`middleware.rs`）：

```rust
pub trait ToolMiddleware {                 // middleware.rs:35
    async fn before(...) -> BeforeOutcome;  // Proceed | Deny（:78）
    async fn after(...)  -> AfterOutcome;   // 可改写结果（:149）
}
```

审批刻意**不在 L0**：`capabilities/src/tools/approval.rs` 的文件头就写着这一点，内核只提供 `RiskLevel`、`PolicyIntervention`、`ToolMiddleware` 这些形状。

## 5. Provider 契约

`crates/atomcode-kernel/src/provider.rs:138` 的 `LlmProvider`：

```rust
fn model_name(&self) -> &str;
fn context_window(&self) -> u32;                 // 0 = 未知
fn supports_vision(&self) -> bool;               // 默认 false，故意
fn effort_levels(&self) -> Vec<String>;          // 空 = 该后端没有推理强度控制
fn replays_reasoning(&self) -> bool;             // 默认 true（保守）
fn bind_session_id(&self, _session_id: &str) {}  // 一次性绑定，转发 x-atomcode-session-id
async fn chat_stream(...) -> ...;                // 每回合开一次流
```

三条注释值得抄下来（`provider.rs:148-190`）：

1. **包装器必须转发** `context_window`/`supports_vision`/`effort_levels`/`replays_reasoning`，漏一个就等于给后面所有模型关掉了对应能力。
2. `supports_vision` 默认 `false`：能降级成文本的适配器对恢复的会话是对的，但对刚刚粘贴的图片是静默丢失——所以**前端**在附图片前先问这个问题。
3. `replays_reasoning` 默认 `true`：高估只会提前压缩，低估会溢出。

`ToolChoice`（`provider.rs:123-135`）是中性枚举：`Auto`（默认）/`Required`/`Specific(name)`/`None`；适配器可以忽略。

## 6. 回合引擎

`crates/atomcode-kernel/src/agent/engine.rs`（6756 行）是独立可用的内核 agent：

- `Agent::builder()`（`engine.rs:1103`）→ `AgentBuilder`，`max_rounds`（`engine.rs:4725`）、`max_continuations`、超时、`session_id` 等；
- `Agent::run_to_completion(input, AutoRespond)`（`engine.rs:1193`）是给无前端场景（评测、review、嵌入）的一次性入口；
- `AgentHandle`（`engine.rs:913`）是活体句柄：命令通道 + 事件通道 + 取消；
- 安全熔断默认开启且与策略默认值不同：`max_continuations` 默认 `Some(50)`，因为重复续写是必然的失控形态；而 `max_rounds`/超时属性能策略，默认关（`engine.rs:4755-4770`）。

kernel 对 approval、persona、代码智能一无所知（`lib.rs:1-6`）；这些能力在 L1/L2 装配进来。

## 7. 其他模块

| 模块 | 作用 |
|---|---|
| `message.rs` | `Message` / `Conversation` / `SessionSnapshot` / `CompactionPlan`；`apply_plan`（约 `message.rs:904`）是**唯一**改变压缩 epoch 的地方：只有净变小才提交并 `+1`，净亏或 noop 被拒且 epoch 不变 |
| `reasoning_loop.rs` | 重复思考检测：同一段推理反复出现即熔断 |
| `checkpoint.rs` | `CompactionCheckpointError`，压缩中途失败的显式错误 |
| `hook.rs` | `LifecycleHooks`：`session_start` / `user_prompt_submit` / `turn_start` / `pre_request` / `pre_request_options` / `on_request` / `turn_complete` 等时机 |
| `stream.rs` | `StreamEvent`：`Text` / `Reasoning` / `ToolCallDelta` / `Usage` / `Error` / `Done` |
| `clock.rs` | `WallClock` trait，动画/耗时用注入的时钟而不是直接读系统时间 |
| `conformance.rs` | 一致性测试台 |
| `testkit.rs` | 测试用 provider/工具替身 |

## 8. 边界速查

**属于 kernel 的**：命令/事件枚举、会话事实与投影、工具/provider/中间件契约、回合引擎、消息与压缩计划的提交语义。

**不属于 kernel 的**：审批策略（4618 行闸代码在 capabilities）、persona 文案、代码智能、MCP、技能、磁盘路径、任何前端。

判断方法：如果它是"某个产品想要的东西"，它就不该下沉到 L0；内核只放一个中立 agent 循环需要的东西。
