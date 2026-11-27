# 运行时（atomcode-coding）

> `CodingRuntime` 是 coding agent 的运行时所有者：活的 `AgentHandle`、配置、parts、provider、会话绑定、generation、pending request、snapshot broker、controller 全由它一份持有。driver 只负责输入、展示、传输和明确的本地操作。

crate 入口：`crates/atomcode-coding/src/lib.rs:1-45`。定位是 L2（产品层）：装配内核 + 能力 + harness，且**不依赖任何前端**。

## 1. 两阶段装配

```text
CodingRuntimeStart { agent, prepare, provider_factory, plugin_hooks, image_preprocessor }
        │                                   // runtime.rs:1410-1419
        ▼
prepare(PrepareOptions) → CodingParts       // 异步、做 I/O：MCP 后台连接、技能加载、会话绑定
        │                                   // parts.rs:1-16
        ▼
mount(&parts, config, prepare, provider)     // 纯组合，不读盘
        │  → Mounted { handle, app, providers }   // runtime.rs:12497
        ▼
CodingRuntime                                // runtime.rs:1824
        │
        ▼
CodingRuntimeHandle                          // runtime.rs:2131
```

为什么分两阶段（`parts.rs:1-16`）：

- **同步/异步分离**：MCP 连接是"补充就绪"，不能阻塞会话切换；`prepare` 启动它，可更新的 `MountedTools` 把发现的工具原子地发布给下一回合。
- **session_id 单一 owner**：绑定在这里分配一次，再分发给 builder 与所有 session hook；driver 不手工穿线，不会分叉。
- **状态句柄外露**：`CodingParts` 持有审批中间件（grant store）与 hook 的 `Arc`，所以重用同一份 parts 的 respawn（换模型 → 重新 mount）能保留所有 allow-always 授权与 hook 状态。
- **config 不膨胀**：能力输入放 `PrepareOptions`，不放 `CodingAgentConfig`。

两种重建的语义差别：

| 动作 | 是否重建 parts | 含义 |
|---|---|---|
| `/model` 换模型、`ReloadProvider` | 否，**重用同一份 parts** | 换 provider，授权与 hook 状态保留 |
| `/mcp reload` | 是，`prepare` 再来一次 | 重连本身就是要做的事 |

## 2. 启动与对外句柄

| API | 位置 | 用途 |
|---|---|---|
| `CodingRuntime::start(input)` | `runtime.rs:3742` | 正常启动 |
| `start_with_bootstrap(...)` | `runtime.rs:3746` | 带 bootstrap 会话（新会话/恢复）启动 |
| `start_with_session_lease(...)` | `runtime.rs:3755` | 由宿主先取到会话租约再交给 runtime |
| `CodingRuntimeHandle` | `runtime.rs:2131` | 发给前端的稳定句柄 |

`CodingRuntimeHandle` 的字段就是它的职责边界：

| 字段 | 作用 |
|---|---|
| `live_view` | 呈现视图（会话内容的只读投影，含敏感数据，所以 `Debug` 不打印它） |
| `tx` | 控制命令通道（`CodingRuntimeControl`） |
| `state` | 生命周期的原子状态 |
| `terminal` | `watch<Option<RuntimeExit>>`：所有关闭等待者共享同一个终态 |
| `stop` | 取消令牌，在命令进通道**之前**触发 |
| `mcp_reconnecting` | MCP 重连标志 |
| `provider_unavailable_reason` | provider 不可用的原因码 |

`stop` 的存在理由值得记下来（`runtime.rs:2137-2147`）：owner 一次只读一条命令，任何在命令分支里 `await` 的东西都会阻塞后面的命令——图片识别就是这样一个没有总上限的模型调用，`esc` 曾经在它后面等到整个调用结束。所以 cancel 先把令牌换掉，owner 处理时才拿到；一次停止只作用于它本该停的那段工作。

`RuntimeExit { reason: ShutdownRequested | OwnerStopped, forced }`（`runtime.rs:4092`）：`forced` 表示内核任务超出关闭窗口被 abort。

## 3. 驱动命令：`DriverCommand`

驱动层命令 21 个（`runtime.rs:915-954`）：

| 命令 | 语义 |
|---|---|
| `Submit(UserInput)` | 提交一段输入（文本 + 图片） |
| `Respond { id, value }` | 回答一个 pending request（审批 / 问人） |
| `ResolvePolicyIntervention { intervention_id, action }` | 决定硬边界之后怎么继续 |
| `Cancel` | 停当前回合 |
| `PauseGoal` | 暂停 goal（可再拾起） |
| `Compact(Option<String>)` | 手动压缩，可带 focus |
| `SetMode(RuntimeMode)` | 切执行模式（plan / build / auto 等） |
| `QueueLocalContext(LocalContextInput)` | 把文本放到下一回合之前作为人的上下文 |
| `ReloadProvider(CodingAgentConfig)` | 重建 provider（重用 parts） |
| `ReprepareConfig(CodingAgentConfig)` | 重新装配能力图 |
| `DeactivateProvider(ProviderUnavailableReason)` | 明确停用当前 provider |
| `UndoToPrompt(Option<usize>)` | 撤销到某个 prompt |
| `Rewind { turn_id, scope }` | 回退（对话 / 工作区 / 两者） |
| `RefreshContextStats` | 刷新上下文占用统计 |
| `RestoreSnapshot(SessionSnapshot)` | 恢复快照 |
| `RestoreSnapshotCorrelated { snapshot, correlation_id }` | 带关联 id 的恢复，回执可对账 |
| `StartGoal(UserInput)` | 自主追条件直到成立；文本既是条件也是首轮 prompt |
| `StopGoal` | 停 goal |
| `StartLoop(String)` / `StopLoop` | 重复执行一个 prompt 直到停止 |
| `Shutdown` | 关闭 runtime |

另有 `RuntimeCommands` trait（`runtime.rs:979`）给**能力行**用：行的按钮/命令（quality、goal、loop、本地上下文、pending policy、`change_directory`）不能依赖整个驱动协议，所以单独收窄成这一份。

## 4. 运行时事件：`CodingRuntimeEvent`

`runtime.rs:111` 起，按用途分组：

| 事件 | 含义 |
|---|---|
| `Agent(AgentEvent)` | 内核观察，runtime 不拥有其终态 |
| `Team { generation, event }` | 团队成员生命周期的结构化投影，驱动不必解析工具输出 |
| `VisionPreprocessSuccess` / `VisionPreprocessFailed` | 图片（VL）预处理结果 |
| `SteerAcknowledged { inputs }` | 回合内的 steering 回执，携带**提交时原始输入**（本地上下文与 VL 改写之前） |
| `CompactionStarted { trigger }` / `CompactionFinished { completion }` | 压缩开始/恰好一个终态 |
| `RuntimeStopped(RuntimeExit)` | 原生事件流上**恰好一次**的运行时终态 |
| `Request(RuntimeRequest)` / `RequestResolved { id, kind }` | 审批或其他中间件请求；每个驱动都必须把它退休，包括没提交答案的驱动 |
| `TurnFinished(TurnCompletion)` | 前台回合**恰好一个**终态 |
| `PolicyInterventionResolved` / `PolicyInterventionCleared` | 干预已解决 / 因会话被替换而失效（只删对应 UI） |
| `ModeChanged` | 执行模式变化 |

`RuntimeRequest { id, kind, payload, snapshot }`（`runtime.rs:703-708`）；`generation` 出现在带 `RuntimeGeneration(u64)` 的事件里（`runtime.rs:247`），前端用它丢弃已过期的旧回合/旧会话的结果。

## 5. 生命周期不变量

这一节是改 runtime 时真正要守的东西（AGENTS.md 的「Runtime 生命周期不变量」在代码里的对应）。

### 5.1 单一 owner

- live `AgentHandle`、config、parts、provider、session binding、generation、pending request、snapshot broker、controller 都由 `CodingRuntime` 持有（`runtime.rs:1-6`）。
- 重建（undo / restore / reprepare / provider 回来）都走同一个 `mount`，所以第一个 agent 和之后的 agent 在 session、hooks、行上不可能不一致（`runtime.rs:12486-12499` 的注释）。
- `Mounted` 必须比 handle 活得久：丢掉 `App` 会卸载每一行，下一条命令就打到一个服务已消失的会话（`runtime.rs:12480-12484`）。

### 5.2 迟到的旧事件被 generation 拦掉

启动/重建自增 `RuntimeGeneration`；事件携带 generation，前端或 runtime 发现不是当前代就直接丢。`respond_at_generation`（`runtime.rs:2578`）与"只在引发审批的那一代里持久化授权"（`runtime.rs:2878`）是这个模式的应用。

### 5.3 pending 请求 fail-closed

- 审批/问人的通道故障**不等于用户同意**：`approval_channel_failure_deny`（`capabilities/src/tools/approval.rs:287-292`），`Null` 响应按 `Deny` 处理（`:302-321`）。
- cancel / reload / 会话切换 / shutdown 时，挂起的请求全部被拒绝，而不是悬空。
- 在 `Auto` 模式下，runtime 会跳过审批请求（`runtime.rs:10392-10403`）——那是执行模式本身的语义，不是"默认同意"；不应显式审批的请求（例如 `request_user_input`）也走同一条判断。

### 5.4 每个被接受的操作都有终态

`TurnFinished`（前台回合恰好一个）、`CompactionFinished`（压缩恰好一个）、`RuntimeStopped`（运行时恰好一次）、`RequestResolved`（每个请求）。这条是对 `AgentEvent` 的 `TurnComplete` 的补充：runtime 层的终态比内核层多携带驱动相关性（generation、correlation id）。

### 5.5 压缩不重写历史

压缩只改投影：`CompactTrigger`（`kernel::message`）区分 `Manual` / `Auto` / `Overflow { attempt }`；真正提交由 kernel `message.rs` 的 `apply_plan` 负责，只有净变小才提交并 `+1` epoch，净亏/noop 被拒（见 [session.md](session.md) §4）。runtime 只负责触发与排队（`runtime.rs:1977-1983`）。

## 6. 会话存储行：`session-store`

`crates/atomcode-coding/src/session_store.rs:1-25` 是这一行的完整说明，要点：

- 它是 `session-persistence` 缝在 `SessionManager` 上的实现，由 host 在 `session-persistence-jsonl` 的位置 **swap** 进来，排在建 agent 的行之前。
- 每条事实在 commit 返回之前**就**同步追加，不排队：稍后重建的 agent 要能重放出这条事实。
- **第一次写失败即终局**：日志有洞就会重放出一段从未发生过的对话，所以之后一条都不再写、当前回合取消、runtime 收到通知并在回合结束时 fail-close（上报 uncertain commit）。
- 被委派的成员与 `task` 子 agent 的日志**同样是会话**：存在同一个 bucket 下，用 `storage_id`（`<lead>/<name>` 的 `/` 换成 `~`）命名，索引里记 `parent`，所以目录/picker/`--continue` 都不列它、单独打开被拒、删 lead 时连带删；`session-store` 在 agent 创建时给它取一份**自己的租约**，移除时放掉，取不到就不让它运行。
- 成员写失败只停该 agent，不停它被委派来的那个会话。

## 7. 宿主行：runtime 已经拥有的东西

`crates/atomcode-coding/src/host_rows.rs:1-30` 讲了这一层的分工：有些状态树自己造不出来，runtime 把值交给树，行只负责"什么时候用"。

| 行 | 作用 |
|---|---|
| `session-native` | 顶替 harness 的 `session` 行。同一个缝（`session-defaults`），但 id 是 runtime 绑定已有的那个，并从会话存储的日志 resume |
| `kernel-hooks` | 在 harness 的时机上跑宿主构造的 `LifecycleHooks` |

hook 与 harness 时机的对应表（`host_rows.rs:19-30`）：

| kernel hook | harness 时机 |
|---|---|
| `session_start` | 第一个 `agent/pre-step`；它追加的消息作为提醒随行 |
| `user_prompt_submit` | `agent/pre-step`，回合第一步；`Err` 即拒绝该输入 |
| `turn_start` | `agent/request`，回合第一次请求，在 prompt 落日志之后 |
| `pre_request` | `agent/request`，委派之前；只保留它**追加**的内容，作为临时尾部 |
| `pre_request_options` / `on_request` | `agent/request`，委派之前 |
| `turn_complete` | 回合末尾（所有终态都有，包括熔断） |

行只决定"什么时候调"，判断在 hook 自己的代码里——所以链式时代的 hook 与树上的 hook 不可能在"做什么"上分叉，只可能在"何时"上分叉，而那个写在表里。

## 8. presence：有人在场还是无人

`on_harness.rs:41` 的 `Presence` 是产品级的一个判断：

| 值 | 行为 |
|---|---|
| `Attended` | 有人在（UI、终端、会回答的驱动）：工作区之外的写操作**询问**，不围栏 |
| `Headless` | 没人在（子 agent、团队子会话、headless 跑）：工作区之外的写操作**拒绝**，把 fs 世界围栏到工作目录 |

规则只有一条：**能问就问、没人问就拒**。搞反的两头都糟——headless 会静默自我批准，有人在场的那次会突然失去碰隔壁文件的能力。

这不是新机制：`world.rs` 早就说"没有 root 就没有围栏"，`approval` 行本来就有"永不问"版本；`Presence` 只是**在一个地方决定选哪个**，而不是留给下一个写 overlay 的人。

## 9. 产品行清单：`on_harness.rs`

`on_harness.rs:1-16` 的注释把这次迁移的动机说清楚了：

| 在旧的 builder 链里 | 在树上 |
|---|---|
| `Agent::builder().provider(..).tools(..).middleware(..)` | 配置树里的行 |
| 回合循环是 `atomcode_kernel::agent` | 回合循环是 `agent-loop` 行 |
| 审批是编译进装配的 `ToolMiddleware` | `tools/execute` 上的监听器，由某一行挂上 |
| persona 是装配传进去的 `String` | 贡献给 `system-prompt` 注册表的片段 |
| 换 provider 要改 `assemble.rs` | `[[patch]] id = "llm"` |

而且**上层什么都没变**：`CodingRuntimeHandle` 仍然只经一对通道说话（内核 `AgentCommand` 进、`AgentEvent` 出），harness 的 `agent-handle` 行发出的还是同一个 `AgentHandle`（`on_harness.rs:11-14`）。

旧链在每个场景里的行为被保留下来：`tests/golden/differential/*.json` 记录当年的事件流，`tests/differential.rs` 用棘轮对着它回归；那些 golden **不可重录**（录制它的引擎已经没有了），要改就改文件本身并在 commit 里说明理由。

## 10. 产品自己说的话

`on_harness.rs:65` 起的原则：能力是产品自己说的，不是从 harness 继承再打补丁。harness 是通用的，它给 `DEFAULTS`；coding 作为产品**重新声明**自己装什么，因为 harness 无法替某个产品判断"要不要这个工具"。

coding crate 里还有几块属于"只有这个产品才有"的东西：

| 模块 | 内容 |
|---|---|
| `persona.rs` | coding 的 system prompt |
| `discipline.rs` | `unverified_edit`：改了没验证的判断，`verify-cadence` 行据此行动 |
| `plan_mode.rs` / `execution_policy.rs` | plan / build / auto 等执行模式与回合执行策略 |
| `quality.rs` | 交付质量检查（与审批分开，ADR-0030） |
| `skill_first.rs` / `init_prompt.rs` | 模型特化与 `/init` 文案 |
| `rate_limit.rs` | 配额/限速策略（CodingPlan 相关） |
| `provider_factory.rs` | provider 适配器构造与网关签名 |
| `session_title.rs` / `recap.rs` / `follow_up.rs` | 会话命名、回顾、后续建议 |
| `team/` + `team_progress.rs` | 团队编排与进度投影 |
| `controllers.rs` | goal / loop 状态机 |
| `todo.rs` / `background_jobs.rs` | 待办与后台 job |
| `mcp_tool_search.rs` / `mcp_instructions.rs` | MCP 工具检索与说明注入 |
| `context_maintenance.rs` / `recap_live_eval.rs` | 上下文维护与回顾评估 |
| `native_log.rs` | 把事件日志投影成 `Conversation` 给 kernel 生命周期钩子读（不落盘） |
| `front_end.rs` | 前端能力探测（谁在驱动我） |
| `telemetry.rs` | 遥测接线 |

### 10.1 goal / loop

`controllers.rs` 里有两套状态机：

```rust
enum GoalPhase  { Pursuing, Paused, PausedAtCap, Satisfied, Ended }   // controllers.rs:116
enum GoalTerminal { Met, Stopped, Failed, Cancelled }                 // controllers.rs:108
struct LoopProgress { … }                                             // controllers.rs:130
```

不变量是 `active == (phase == Pursuing)`，在所有 `finish()` 出口都成立；`Ended` 不持久化（到达时 UI 行就消失）。loop 的节奏有两种：模型用 `schedule_wakeup` 自己要求下一轮，或者人给一个固定 cadence（`RuntimeCommands::start_loop`，`runtime.rs:1004-1013`）。

## 11. 改这里的检查清单

动 runtime 之前先回答这些问题（AGENTS.md 的要求，这里给出代码落点）：

1. 这次改动碰的是哪一份状态？live handle / config / parts / provider / session binding / generation / pending request / snapshot broker / controller——是否仍由单一 owner 持有（`runtime.rs:1824`、`2131`）？
2. 重建前后，session id、cwd、snapshot、provider 选择、审批 grant、gateway affinity、持久化目标是否保持？
3. build/prepare/mount 任一步失败时是显式失败还是静默 fresh / 空快照 / 假成功？
4. pending approval/request 在 cancel、reload、会话切换、shutdown 时是否 fail-closed？
5. 旧 generation 的迟到事件是否会被拦掉，不会污染 replacement runtime？
6. 每个 accepted operation 是否都有 success / error / cancel / replace / shutdown 对应终态？
7. goal/loop 的互斥、评估、held turn、delay/wakeup、cancel、turn terminal 是否还属于同一生命周期？

第 7 条尤其容易破：goal 与 loop 不能同时跑，`PausedAtCap` 与 `Paused` 的区别是"预算耗尽"与"人主动暂停"，混掉就会让人工暂停被自动续跑吃掉。
