# atomcode-coding：CodingRuntime 运行时生命周期

## 概述

`crates/atomcode-coding` 是 AtomCode 的“L2 编码特化层”（`Cargo.toml` 描述为 *L2 coding specialization*），源码约 7.1 万行，其中 `src/runtime.rs` 单文件 26 089 行（生产代码约 1–14 579 行，`mod tests` 从 14 579 行起，含 190 个单元测试）。本文只讲**运行时**这一半：`CodingRuntime` / `CodingRuntimeHandle` / `DriverCommand` 这条链上，一个编码会话如何启动、接收命令、产生事件、结束回合、切换模型/会话/目录、撤销/回退、关闭；哪些是不变量；失败时如何“fail-close”。装配那一半（`prepare` / `mount` / 行清单 / 系统提示词）见姊妹篇 `21-coding-assembly-and-prompts.md`。

一句话概括其设计：**一个 owner actor（单个 tokio 任务）串行拥有全部生命周期状态；handle 只是带 generation 戳的投递口；kernel Agent 的事件只有 runtime 一个消费者；所有“换东西”的操作都是一笔事务，有唯一、不可撤销的提交点；任何持久化不确定都让运行时 fail-close，而不是伪装成功。**

调用链（AGENTS.md 硬约束）：

```
driver (tui / cli -p / daemon / acp / webui)
   │  CodingRuntimeHandle 方法 或 DriverCommand
   ▼
CodingRuntime owner 任务（runtime.rs: spawn_runtime_owner_with_optional_agent）
   │  AgentCommand（8 种） / AgentEvent（25 种）
   ▼
kernel AgentHandle（由 harness 的 `ui-handle` 行交出）
```

不存在 bridge / v1 / `ATOMCODE_ENGINE` 开关；旧的手写链 `parts::assemble` / `build_coding_agent` / `assemble.rs` 已删除（`docs/collapse-dual-engine.md`）。

---

## 1. 职责与定位

| 职责 | 落点 |
|---|---|
| 生命周期唯一 owner（启动、回合、重配置、关闭） | `CodingRuntime` + owner 循环（runtime.rs 4893–11205） |
| 驱动协议（命令进、事件出） | `CodingRuntimeHandle`（2131）、`DriverCommand`（915）、`CodingRuntimeEvent`（111） |
| 回合终态（每个被接受的提交恰好一个终态） | `TurnCompletion`（739），`AgentEvent::TurnComplete → Snapshot → TurnFinished` |
| 审批/提问往返、fail-closed | `pending_requests`、`fail_close_pending_requests`（11493） |
| `/model` 换模型（plexus patch，不重建） | `ReassembleProvider` 分支（7905）、`on_harness::swap_provider_for` |
| 重配置事务（fresh/resume/fork/cd/reload/config） | `Reprepare{target}` 分支（8775）、`ReprepareTarget`（4492） |
| undo / rewind / restore snapshot | `ApplyUndo`（9275 起）、`BeginRewind/FinishRewind`、`RewindTransactionGuard`（506） |
| `/goal` 与 `/loop` 自治控制器 | `controllers.rs`（`GoalState`、`LoopState`）、`StartGoal`/`StartLoop` 分支（9870 起） |
| 压缩接入（手动 `/compact`、压力、溢出） | `CompactionTracker`、`CompactionCompletion`、`compact_snapshot`（1957） |
| 登出/凭据撤销 | `DeactivateProvider` 分支（8449），`on_harness::deactivate_provider` |
| 每回合执行策略（ADR 0003） | `parts.turn_execution_policy.update_from_user_text` |

**不负责**：决定挂哪些能力（那是 `on_harness` 行清单与 `host_rows`），构建 provider（注入的 `CodingProviderFactory`），图片识别（注入的 `ImagePreprocessor`），UI 渲染（driver）。

---

## 2. 依赖图位置

`crates/atomcode-coding/Cargo.toml`（版本跟随 workspace 5.2.8）：

```
atomcode-kernel        ← AgentHandle / AgentCommand / AgentEvent / SessionSnapshot / LlmProvider
atomcode-harness       ← 行插件、seams、session 日志、bundle::INFRA（coding→harness 单向）
atomcode-plexus        ← App / ConfigTree / Layer / Plugin（行清单运行时）
atomcode-config        ← config.toml 模型、ProductDirs 名称、i18n
atomcode-capabilities  ← features: provider,tools,web,codeintel,lsp,skills,mcp,session,memory,cc-hooks,offline
atomcode-review        ← code_review 子 agent 工具
atomcode-telemetry
tokio / tokio-util(CancellationToken) / uuid / chrono / fs2 / sha2 / tempfile / serde_json
```

- features `atomgit`、`grape` 透传给 capabilities。
- dev-deps：`atomcode-schedule`、`serial_test`、`ctor`。`lib.rs` 用 `#[ctor]` 调 `atomcode_kernel::test_support::isolate_home()`，保证测试不碰真实 `ATOMCODE_HOME`。
- **方向约束**：harness 对 coding 一无所知；coding 通过 harness 的 seams 与行插件扩展。

---

## 3. 目录/模块地图（运行时相关部分）

| 文件 | 行数 | 作用 |
|---|---:|---|
| `src/runtime.rs` | 26 089 | 公开类型、handle、owner 循环、事务、装配接线（`harness_host_state`/`mount`/`tree_inputs`）、testkit、单测 |
| `src/runtime/live_view.rs` | 681 | `RuntimeLiveView`：只读展示投影，“绝不用于 resume 或改动 agent” |
| `src/runtime/goal_checkpoint.rs` | 722 | goal 控制器元数据检查点（不含对话、授权、在途调用、provider 状态） |
| `src/runtime/goal_questions.rs` | 1093 | runtime 拥有的普通提问等待；原生工具回执才是持久事实 |
| `src/runtime/goal_recovery_tests.rs` / `loop_quota_tests.rs` | 1104 / 501 | goal 恢复、loop 配额测试 |
| `src/controllers.rs` | 2355 | `/goal` `/loop` 控制器：`GoalState`、`LoopState`、评估器提示词、`ScheduleWakeupTool` |
| `src/controllers/recovery.rs` | 397 | 有界的 provider 故障重试调度（`GoalRecoveryKind`、`RetryBudget`） |
| `src/parts.rs` | 4066 | `prepare` → `CodingParts`；`SessionBinding`；`publish_staged_session` |
| `src/session_store.rs` | 474 | `session-store` 行：同步追加事件日志、首错即停 |
| `src/provider_factory.rs` | 1112 | `CodingProviderFactory`、`ProviderBuildError`、子 agent tier |
| `src/execution_policy.rs` | 644 | `TurnExecutionPolicy`（ADR 0003） |
| `src/told.rs` | 645 | “告诉模型人做了什么”的固定文案（如 `conversation_rewound_code_kept`） |
| `src/background_jobs.rs` | 666 | `bash_start` 完成唤醒 |
| `src/follow_up.rs` | 220 | 用户预设 follow-up |
| `src/next_prompt_suggestion.rs` | 1030 | 回合后预测下一句提示（可选） |
| `src/team/manager.rs` | 1439 | `TeamRunManager`：team/task 子 agent 运行管理，按 generation 投影事件 |
| `src/vision.rs` | 233 | 图片预处理（VL 模型） |

---

## 4. 核心类型

### 4.1 CodingRuntime 与启动输入

```rust
// runtime.rs ~1421
pub struct CodingRuntimeStart {
    pub agent: CodingAgentConfig,
    pub prepare: PrepareOptions,
    pub provider_factory: Arc<dyn CodingProviderFactory>,
    pub plugin_hooks: Arc<dyn PluginHookSource>,
    pub image_preprocessor: Option<Arc<dyn ImagePreprocessor>>,
}

// runtime.rs 1824
pub struct CodingRuntime {
    pub handle: CodingRuntimeHandle,
    pub events: mpsc::UnboundedReceiver<SequencedRuntimeEvent>, // 丢弃它 ⇒ fail-closed 关停
    task: JoinHandle<()>,
    session: Option<RuntimeSessionInfo>,
}
```

入口（`impl CodingRuntime`，3739 起）：`start(input)`、`start_with_bootstrap(input, ProviderBootstrap)`、`start_with_session_lease(...)`，最终都走 `start_with_bootstrap_and_session_lease`（3768）。

`RuntimeStartError`：`Prepare(io)` / `SessionInUse` / `Provider(..)` / `Assemble(String)`。

`ProviderBootstrap`：`Required`（必须有 provider，否则启动失败）/ `RecoverAuthentication`（认证缺失时以 `AwaitingProvider` 启动，等 `/login`）/ `Unavailable(reason)`（明确无 provider 启动）。

### 4.2 handle 与状态打包

```rust
// runtime.rs 2131
pub struct CodingRuntimeHandle {
    live_view: Arc<RuntimeLiveView>,
    tx: UnboundedSender<CodingRuntimeControl>,
    state: Arc<AtomicU64>,                 // (generation << 3) | phase_code
    provider_unavailable_reason: Arc<AtomicU8>,
    terminal: watch::Receiver<Option<RuntimeExit>>,
    stop: Arc<Mutex<CancellationToken>>,
    mcp_reconnecting: Arc<AtomicBool>,
}
pub struct RuntimeStatus { pub generation: u64, pub phase: RuntimePhase }
```

**状态编码**：一个 `AtomicU64` 同时存 generation 与 phase（低 3 位）。`RuntimePhase`（4065）：

| code | phase | 含义 |
|---:|---|---|
| 0 | `Ready` | 空闲，可开新回合 |
| 1 | `InTurn` | 回合进行中 |
| 2 | `WaitingApproval` | 等驱动答复审批/提问 |
| 3 | `Reconfiguring` | 正在换 provider/会话/目录/undo |
| 4 | `ShuttingDown` | 关停中 |
| 5 | `Stopped` | 已停 |
| 6 | `Failed` | 不可恢复（持久化不确定、投递失败等） |
| 7 | `AwaitingProvider` | 无可用 provider（未配置/需认证/已登出/构建不支持） |

handle 上的原子只用于**快速拒绝**，不是第二个状态 owner（设计文档 `coding-runtime-native-migration-design.md` §6 原话：“handle 上的原子/watch 状态只用于快速拒绝，不能成为第二状态所有者”）。

### 4.3 DriverCommand（fire-and-forget 面）

```rust
// runtime.rs 915
pub enum DriverCommand {
    Submit(UserInput), Respond { id, value }, ResolvePolicyIntervention(..),
    Cancel, PauseGoal, Compact(Option<String>), SetMode(RuntimeMode),
    QueueLocalContext(..), ReloadProvider(CodingAgentConfig),
    ReprepareConfig(CodingAgentConfig), DeactivateProvider(ProviderUnavailableReason),
    UndoToPrompt(..), Rewind { turn_id, scope }, RefreshContextStats,
    RestoreSnapshot(..), RestoreSnapshotCorrelated(..),
    StartGoal(UserInput), StopGoal, StartLoop(String), StopLoop, Shutdown,
}
```

`CodingRuntimeHandle::dispatch`（2231）把它们翻译成内部 `CodingRuntimeControl`；结果以事件形式回到驱动（如 `UndoFinished`、`RewindFinished`、`ProviderReloadFinished`）。Undo/Rewind/RefreshContextStats 因为要多步往返，被 `tokio::spawn` 成对 async 方法的调用。

handle 同时提供**等待结果**的 async 方法（2409–3700）：`submit / submit_at_generation / submit_tagged / submit_with_context / note / respond / snapshot / cancel / set_mode / context_stats / mcp_* / reassemble_provider / deactivate_provider / fresh_session / reload_capabilities / reload_capabilities_with_plugin_skills / reprepare_config / fork_session / resume_session / resume_session_with_lease[_cancelable] / change_directory / undo_to_prompt / undo_to_turn / rewind_points / rewind_from_catalog / restore_snapshot / goal_* / start_loop / stop_loop / shutdown`。

### 4.4 内部控制信封 CodingRuntimeControl

`CodingRuntimeControl`（4137）约 50 个变体，**每个都带 `generation` 与一个 `oneshot` 的 `done`**。典型：`Submit{invocation, generation, input, receipt, extra_context, from, expected_session, done}`、`ReassembleProvider{generation,next,done}`、`DeactivateProvider`、`Reprepare{target}`、`ApplyUndo{generation, expected_revision, original, truncated, …}`、`UndoTarget`、`BeginRewind/FinishRewind`、`StartGoal{…, recovery_tx}`、`AdjustGoalRounds`、`Quality`、`TaskSpecs`、`ImportPatch`、`FollowUp`、`WorkspaceChanges`、`Usage`……

`ReprepareTarget`（4492）：`McpSessionPaused`、`Reload{plugin_skill_dirs}`、`ReloadConfig(cfg)`、`Fresh`、`Fork{source,id}`、`Resume(id)`、`ResumeWithLease{id, working_dir, lease, cancel}`、`ChangeDirectory(path)`。

### 4.5 事件

```rust
pub struct SequencedRuntimeEvent { pub generation: u64, pub sequence: u64, pub event: CodingRuntimeEvent }
```

`CodingRuntimeEvent`（111）分组：

| 组 | 变体 |
|---|---|
| kernel 透传 | `Agent(AgentEvent)`、`Team(..)` |
| 回合 | `SteerAcknowledged`、`TurnFinished(TurnCompletion)`、`VisionPreprocessSuccess/Failed` |
| 交互 | `Request(RuntimeRequest)`、`RequestResolved`、`PolicyInterventionResolved/Cleared` |
| 压缩 | `CompactionStarted`、`CompactionFinished` |
| 重配置 | `Reconfiguring{operation}`、`Reconfigured{operation}`、`ProviderSelectionPending`、`ProviderChanged`、`ReasoningEffortChanged`、`ProviderUnavailable{reason,forced}`、`ModeChanged` |
| 会话 | `SessionChanged`、`WorkingDirectoryChanged`、`SessionNameSuggested`、`NextPromptSuggested`、`SessionResumeFinished`、`SnapshotRestoreFinished` |
| 撤销/回退 | `UndoFinished`、`RewindCatalogRefreshed`、`RewindFinished` |
| 控制器 | `GoalChanged(GoalProgress)`、`LoopChanged(LoopProgress)`、`ControllerWarning` |
| 其他 | `ContextStatsRefreshed`、`ProviderReloadFinished`、`ProviderDeactivationFinished`、`PersistenceWarning` |
| 终结 | `RuntimeStopped(RuntimeExit)` —— 永远是最后一条 |

`ReconfigureKind`（236）：`Provider / Reprepare / FreshSession / ResumeSession / ChangeDirectory / RestoreSession / Undo`。

### 4.6 错误

`RuntimeError`（1057）：`GoalUnavailable`、`Busy`、`Cancelled`、`SessionInUse`、`StaleRequest`、`NoPendingPolicyIntervention`、`InvalidPolicyRecoveryAction`、`DeliveryFailed`、`CommandRefused(String)`、`Unavailable`、`ProviderUnavailable(reason)`、`SnapshotUnavailable`、`SessionReferenceUnavailable`、`ReconfigureFailed(String)`、`InvalidWorkingDirectory`、`UndoOutOfRange`、`RewindPointUnavailable{turn_id}`、`CodeRewindUnavailable(String)`。

`ProviderUnavailableReason`：`NotConfigured / AuthenticationRequired / SignedOut / UnsupportedBuild`。

`SubmitReceipt`：`Started`（开了新回合）/ `Steered`（并入正在进行的回合）/ `NotSent`。

### 4.7 其他值类型

- `RuntimeMode`（569）：`Build / AcceptEdits / Auto`（线上名 `"bypass"`）/ `Plan`；`next()/prev()` 循环；`to_flags()` → `(plan, bypass, accept_edits)` 三个原子；`From<DefaultExecutionMode>`。
- `TurnCompletion`（739）：`Completed{turn_id, reason, snapshot: Arc<SessionSnapshot>, stats}` | `SnapshotUnavailable{..}`。
- `RewindScope`：`Conversation / Code / ConversationAndCode`；`WorkspaceScope`：`Session / Git`。
- `Allowance`（832）：用量页/花费查询的时间预算（`USAGE_PAGE_BUDGET` 3s、`SPEND_BUDGET` 15s）。
- `ImagePreprocessor` trait（1376）由驱动注入；`VisionNotice` 报告结果。
- `RuntimeEventEmitter`（1171）：给事件打 generation/sequence，并记录“驱动投递但 agent 尚未认领”的回执，`withdraw_unclaimed()` 把它们以 `Rejected{NotRunning}` 退回。

---

## 5. 关键流程

### 5.1 启动（start_with_bootstrap_and_session_lease，3768）

```
install_subagent_tiers(cfg)                       # 子 agent fast/capable 层 provider 单元
prepare(cfg, opts)          [StartupPhase "prepare"]
parts.set_mode_flags(cfg.initial_mode)
parts.register_extra_tool(ScheduleWakeupTool)     # /loop 的唤醒通道
创建 control 通道；parts.set_runtime_commands(handle 的 RuntimeCommands 视图)
warnings = parts.take_startup_warnings()
provider_factory.build(cfg, session_id)
  ├─ Ok(p)  → mount(...)  → AgentHandle + App + ProviderSlots
  └─ Err / Bootstrap::Unavailable|RecoverAuthentication
            → 不建 agent，check_mount() 只做组合校验，phase = AwaitingProvider
parts.publish_staged_session()   ← 新会话的持久化提交点（此前目录里看不到它）
parts.take_up_resumed_session()
live_view 播种
spawn owner 任务（spawn_runtime_owner_with_optional_agent, 4847）
forwarding 任务：先发启动警告（ControllerWarning），再按序转发；RuntimeStopped 最后
```

要点：
- **“先组好，再公开”**：fresh 会话在 `prepare` 时只是 *staged*（`SessionBinding.staged_fresh`），等整棵树挂载成功后 `publish_staged_session` 才 `create_event_session`，失败的启动不会在会话目录里留下半截会话（parts.rs 1668）。
- 没有 provider 也能启动：宿主带来的行仍被 `on_harness::check_hosted` 校验（未知插件/名字冲突/patch 指向不存在的行），错误在启动时而不是第一次登录时暴露。

### 5.2 owner 循环

owner 是一个 `tokio::select! { biased; ... }` 循环，局部变量即全部生命周期状态：`generation`、`active_turn`、`held_turn`、`pending_requests`、`cancel_pending`、`snapshot_in_flight`、`goal`、`loop_state`、`pending_wakeup`、`persistence_failure`、`compactions`、`snapshot_waiters`、`background_jobs`、`follow_up`、`conversation_revision`、`agent: Option<AgentHandle>`、`agent_available`、`resources: Option<RuntimeResources>`……

select 分支按优先级（biased）：后台任务 deadline → goal 提问 deadline → team 事件 → `OwnerControl`（SuspendCompaction/ResumeCompaction/Stop/Replace/Shutdown）→ `wakeup_rx`（schedule_wakeup）→ `next_prompt_rx` → `goal_eval_rx`（Met/NotMet/Inconclusive/RetryableError/Error）→ `controller_retry_rx` → `loop_fire_rx` → MCP 重连 → `controls`（驱动命令）→ `kernel_command_rx` → **agent 事件** → background_jobs。

`RuntimeResources`（1421）是“可整体替换的一代资源”：`{config, prepare, provider_factory, plugin_hooks, parts, harness_app, harness_providers: ProviderSlots, wakeup_tx, loop_active, image_preprocessor}`。重配置就是造一份新的、在提交点 swap。

### 5.3 命令准入：runtime_phase_accepts_command（4628）

| phase | 接受 |
|---|---|
| `Ready` | 全部；`ResolvePolicyIntervention` **只**在 Ready |
| `InTurn` / `WaitingApproval` | 除 `ResolvePolicyIntervention` 外大多数（Submit 变 steer） |
| `AwaitingProvider` / `Failed` | 仅 `ReloadProvider`、`ReprepareConfig`、`DeactivateProvider`、`Shutdown` |
| `Reconfiguring` / `ShuttingDown` | 仅 `Shutdown` |
| `Stopped` | 无 |
| MCP 重连中（`mcp_reconnecting`） | 仅 `Cancel`、`Shutdown`、`Respond`、`RefreshContextStats` |

此外每个控制都比较 `request_generation != generation` → `Busy`/`Unavailable`/`StaleRequest`，旧代的请求永远进不了新代。

### 5.4 提交与 steer（Submit 分支，6041）

```
检查 generation、expected_session（驱动声明“我以为当前是哪个会话”）
!agent_available → ProviderUnavailable(reason)
cancel_pending 或 pending_policy_intervention → Busy
命令目录调用（`/xxx` 由 capability-commands 行处理）
会话引用解析（5s 超时，可取消）
已暂停的 goal → 重新接合
真实用户输入 → parts.turn_execution_policy.update_from_user_text(text)   # ADR 0003
held goal turn 收尾
active_turn 存在 → Steered（进入 PendingSteerAcknowledgement FIFO）
否则 → Started，phase=InTurn
挂起的本地上下文（QueueLocalContext）作为前缀
有图片 → ImagePreprocessor（可被 stop token 打断）
AgentCommand::Message(...)
```

`submit_at_generation` 专为“驱动先做了耗时预处理再提交”的场景：不重新采样 generation，若期间会话已被切换，则拒绝而不是把输入送进新会话。

### 5.5 回合终态（TurnComplete → Snapshot → TurnFinished）

```
AgentEvent::TurnComplete{reason}           (10436)
  ├─ parts.take_snapshot_persistence_uncertain() 有值？
  │     → TurnFinished(SnapshotUnavailable)，AgentCommand::Shutdown，phase=Failed  ← fail-close
  └─ 发送 AgentCommand::Snapshot，snapshot_in_flight = true
AgentEvent::Snapshot{snapshot}             (10593)
  ├─ goal 活跃 → held_turn = (turn_id, reason, snapshot, stats)；launch_goal_evaluation
  │      评估 Met → TurnFinished；NotMet → 下一轮 Submit；达到上限 → pause_at_cap
  ├─ 可恢复 provider 错误 → 安排恢复 / 配额等待
  └─ 否则 → TurnFinished(Completed{..})，phase=Ready
```

设计文档 §7.1 的规则在代码里成立：**terminal 不能携带伪造的空对话**；持久化不确定时发 `SnapshotUnavailable` 并让运行时进入 `Failed`，驱动必须释放 busy 并显示失败。测试：`native_turn_steers_and_finishes_only_after_real_snapshot`、`native_turn_gets_terminal_when_kernel_event_stream_closes_early`、`uncertain_snapshot_hook_commit_fail_closes_the_completed_turn`。

### 5.6 取消（Cancel 分支，7176）

- 重置后台任务、关闭 goal 提问、停止 team、取消 goal/loop（`GoalTerminal::Cancelled`）。
- 若存在 `held_turn`（goal 持有、kernel 回合已结束）：立即发 `TurnFinished{reason: Cancelled}`。
- 否则：对所有 pending 请求回 `Null`（拒绝），`request_cancel_snapshot`（发 `Cancel` + `Snapshot`），`cancel_pending = true` 直到 snapshot 回来；期间新的 Submit 得到 `Busy`（测试 `cancel_waits_for_snapshot_and_rejects_a_racing_submit`）。
- 投递失败 → `Failed` + `DeliveryFailed`。
- handle 侧：`cancel()`/`shutdown()` **先触发 `stop` token，再发命令**，以便 owner 中正在等待的图片预处理之类的 await 可被打断（`shutdown_signals_stop_before_waiting_for_the_owner_terminal`、`shutdown_interrupts_an_in_owner_image_read_without_cancel`）。
- Ctrl-C 默认语义：取消即撤销（`keep_interrupted_context=false` ⇒ `agent-loop` 行 `undo_cancelled=true`）。

### 5.7 `/model`：ReassembleProvider（7905）——patch 而非重建

```
agent 存在：
  on_harness::swap_provider_for(app, slots, provider, model, Some(cfg))
     slots.insert(new)                       # 表里只留当前一个 provider
     Layer.patch("llm", {provider_id: "gen-N"})
          .patch("persona-atomcode", 原 config + model + system_prompt)
          .patch("tool-code-review", {model})
          .then(model_rows(cfg))             # fs vision、rate-limit、chat-options、llm-retry
     app.patch(layer)                        # 只重挂 config 变了的行
     失败 → 把旧 provider 放回 slot
  保留子 agent 路由（refresh_subagent_tiers）、wire_side_providers
  正在跑的回合保留原模型归属
  tell_reconfigured，generation+1，replay_pending_resume_prompt
agent == None（DeactivateProvider/登出之后）→ 走完整重建
```

`ProviderSlots`（on_harness 1135）的 id 永不复用（`gen-0, gen-1…`），因为 plexus 只重挂“自身 config 变了”的行，复用 id 会让 swap 变成 no-op；同时 `insert` 会 `clear()` 旧 provider——否则登出后带凭据的 provider 仍活在 map 里（注释称之为“一个洞”）。

### 5.8 登出：DeactivateProvider（8449）

- `SignedOut` 但当前 `base_url` 不是 CodingPlan 网关 → 直接成功（独立认证的端点不受 AtomGit 登出影响）。
- 已经是同一原因的不可用状态 → 幂等成功，并清掉挂起的策略干预。
- 否则：phase=Reconfiguring，`cancel_controllers_and_finish_held`（goal/loop 结束、held 回合收尾）、`fail_close_pending_requests`；
- **agent 存在时只把 `llm` seam 换成 `NoProvider`**（`on_harness::deactivate_provider`），会话、对话、handle 全保留，之后 `/login` 又是一次 swap，不必重建；`NoProvider::chat_stream` 总是返回不可重试错误 `"signed out: no provider is configured"`，“比悄悄成功的占位安全得多”。
- team 成员（用被撤销凭据启动的后台工作）一并停止。
- 判据：`a_logout_leaves_no_signed_in_provider_alive`、`a_logout_with_no_live_agent_still_leaves_no_provider_alive`。

### 5.9 重配置事务：Reprepare（8775）

适用于 fresh / resume / fork / cd / reload 能力 / reload config / MCP 暂停。

```
准入：fork、MCP 暂停要求空闲；否则 Busy
快速路径：
  ReloadConfig 且只改了偏好 → 不重建
  仅技能变化且无 MCP → reload_skills_live（不重建）
resolve_reprepare_input（11661）：
  ReloadConfig 在有会话时不能改目录；require_approval_hook 不能被放宽
先撤下 MCP 工具（send_withdraw_mcp_tools）
phase = Reconfiguring；emit Reconfiguring{kind}
── 预检（旧 agent 仍活着）──────────────────────────────
  prepare(新 cfg, 新 opts)       # resume 30s 超时，可被驱动 cancel
  adopt_tool_switches / set_runtime_commands
  Reprepare 继承连续性（inherit_runtime_continuity：模式标志、所有授权存储、quality）
  否则仅复制模式标志
  assemble_runtime_resources → 新 agent
  失败 → 恢复原 phase，discard_uncommitted_session，ReconfigureFailed
── 提交点 ──────────────────────────────────────────────
  publish_staged_session()       # 不可撤销
── 拆旧 ────────────────────────────────────────────────
  cancel_controllers_and_finish_held
  fail_close_pending_requests
  stop_current_agent(旧)  →  finish_stopped_native_turn
  fail_close_after_stopped_persistence（旧回合提交不确定 → Failed）
  swap resources，generation+1，team_manager.begin_generation
  tell、replay resume prompt
  emit SessionChanged / PolicyInterventionCleared / WorkingDirectoryChanged / Reconfigured
```

核心思想：**“先预检、后扰动”**——新一代完整组好之前，旧一代一根头发都不动；提交点之后则不再回头（设计文档 §6：“重配置进入 commit 段后不能被 shutdown 从中间 abort”；`resume_session_with_lease_cancelable` 文档：“Cancellation is honored only while the replacement is still in preflight; after the persistence commit point the runtime transition remains authoritative.”）。

### 5.10 停止 agent 的两种方式

| 函数 | 位置 | 用途 | 行为 |
|---|---|---|---|
| `stop_current_agent` | runtime.rs ~13877 | 真拆除：shutdown、undo 走重建、restore、reprepare | `take()` handle，发 `Shutdown`，5s 内等 task 结束，超时 `abort` 并标记 `forced`；收尾时 `withdraw_unclaimed`、`interrupt_all` 压缩、取持久化不确定 |
| `quiesce_current_agent` | ~13806 | harness 上“保留 agent、换 seam”的场景 | 不 take handle；发 `Cancel`+`Snapshot`，以 Snapshot 作为“安静了”的信号；超时不致命也不算 forced |

`StopReport{forced, reason, snapshot, snapshot_after_turn_terminal, conversation_changed, persistence_failure}`；`has_verified_turn_terminal()` = 看到了 TurnComplete 且其后有 Snapshot。`team_manager` 参数：真拆除传 `Some` 以终止后台 team 成员；仅换 provider 且保留会话时传 `None`，让独立于 provider 的异步工作存活。

### 5.11 Undo（ApplyUndo，约 9275）

```
handle.undo_to_prompt(nth) / undo_to_turn(turn):
  snapshot_with_revision()  →  (undo_snapshot, revision)
  计算截断方案（undo_snapshot_to_prompt / UndoTarget：在日志上按 turn 规划）
  ApplyUndo{generation, expected_revision, original, truncated, ...}
owner:
  generation/revision 不符、压缩挂起或进行中、active_turn 存在 → Busy
  live = live_root_agent 且 live_can_say(truncated)   # 日志能表达这次变化
  persist_runtime_undo(...)                            # 追加 Rewound 事实
     冲突 → Busy；需要 fail-close 或健康检查失败 → Failed + Agent Error 事件
  live 路径（不重建，ADR 0022 §2）：
     code_rewound_to → record_code_rewind；否则注入 told::conversation_rewound_code_kept() 提醒
     generation+1，revision+1，清 steer ack，Reconfigured{Undo}
  非 live 路径：stop_current_agent → 重建
```

撤销的权威是**往事件日志追加 `Rewound`**（`SessionManager::append_conversation_change`），而不是截断文件；唯一例外是重建失败时的 `truncate_events`（AGENTS.md）。

### 5.12 Rewind（代码 + 对话）

`rewind_from_catalog(catalog, turn_id, scope)`（3453）：

1. 在 catalog 中找点；需要恢复代码但 `catalog.code_unavailable` → `CodeRewindUnavailable`。
2. `snapshot_with_revision().revision != catalog.revision` → `Busy`（catalog 过期）。
3. 若恢复对话：先 `UndoTarget` 拿到截断方案。
4. `BeginRewind` → 得到 `RewindTransactionGuard`（506，`Drop` 时补偿）。
5. `scope == Code`：`transaction.commit()` → `FinishRewind(Commit)`。
6. 否则 `apply_undo`：成功 → commit；失败 → `take_for_compensation()` → `FinishRewind(Compensate)`；补偿也失败 → `ReconfigureFailed("…; rewind compensation failed: …")`。

`RewindFinalization`：`Commit / Compensate / Recover`。`.rewind.txn` 侧车文件用于崩溃恢复（AGENTS.md 侧车清单 `.ui/.rewind/.rewind.txn/.todos`）。

### 5.13 关闭（Shutdown 分支 10150 + 退出尾 11107）

```
phase = ShuttingDown
fail_close_pending_requests
stop_current_agent（记录 forced）
中断已接收但未投递的控制（shutdown_interrupts_control_accepted_but_not_yet_delivered）
loop/goal 清理：活跃 goal 被暂停并刷写检查点
等待 MCP registry shutdown
drop resources（释放会话租约）
terminal_tx 发布 RuntimeExit{reason: ShutdownRequested|OwnerStopped, forced}
forwarding 任务发 RuntimeStopped（最后一条事件）
```

**先释放租约，再宣布终止**：驱动看到 `RuntimeStopped` 时，下一个进程/运行时已可安全获取同一会话租约。多个并发 `shutdown()` 等待同一个终态（`concurrent_handle_shutdown_waiters_share_one_terminal_result`），停止后再调用返回记录下的终态（`shutdown_after_owner_stopped_returns_the_recorded_terminal`）。

### 5.14 /goal 与 /loop

**GoalState**（controllers.rs 148）字段：`id, condition, active, phase, terminal, round, max_rounds: Option<u32>, deadline, no_progress, cancel, work_cancel(child token), recovery_policy, provider_budget, evaluator_budget, recovery, quota_account, async_epoch, report: GoalRunReport, evaluation_ready, evaluation_only, progress_recap…`；`Drop` 时取消两个 token。

- `GoalPhase`：`Pursuing / Paused / PausedAtCap / Satisfied / Ended`（不变量 `active == (phase == Pursuing)`）。
- `GoalTerminal`：`Met / Stopped / Failed / Cancelled`。
- `MAX_STALLED_ROUNDS = 3`：连续 3 轮“未达成且无新工具证据”即停，防止空泛目标（如“需要”）烧满轮数。
- 评估器 `EVALUATOR_SYSTEM_PROMPT`：只输出一行 `Verdict: yes|no|unknown <理由>`；`<<<GOAL>>>`/`<<<USER_DIRECTIONS>>>`/`<<<ASSISTANT_LOG>>>` 哨兵内的内容视为数据，不可信。
- 轮数上限：`ATOMCODE_GOAL_MAX_ROUNDS` > CodingPlan 套餐 `call_limit` 的 30%（Pro 1000→300，Lite 800→240）> 300 兜底（config.rs `derive_goal_max_rounds`）。启动时先用默认值，后台查配额，通过自发的 `AdjustGoalRounds` 调整（不阻塞 owner）。时长上限默认关闭（`ATOMCODE_GOAL_MAX_DURATION_SECS`，0=不限）。

**StartGoal 分支（9870）的规则**：
1. `quality` 启用 → `CommandRefused`（ADR 0030：quality 只支持普通任务）。
2. 有待处理 follow-up → `CommandRefused`。
3. goal 检查点存储不可用 → 错误。
4. 非原生协议/代际不符/压缩挂起 → `Busy`；无 agent → `ProviderUnavailable`。
5. 有非 held 的 active 回合 → `Busy`。
6. `cancel_controllers_and_finish_held(..., "superseded by /goal")`——**goal 与 loop 互斥**，新的替换旧的。
7. 先 `goal_checkpoints.flush`，失败则 goal 以 Failed 结束。
8. **第一轮通过自发 `Submit` 打开**：“`Submit` 是回合开始的地方……第二个入口就是对‘什么是回合’的第二个答案”。

**LoopState**：`LoopState::new(id, prompt, loop_max_rounds).every(every)`；`loop_active` 原子供 `ScheduleWakeupTool` 判断；同样以自发 Submit 开第一轮；下一轮由本轮结束触发（模型调 `schedule_wakeup` 或固定间隔 `loop_fire_rx`）。默认上限 100（`ATOMCODE_LOOP_MAX_ROUNDS`，0=不限）。

**StopGoal**：held 回合且 kernel 回合未开 → 立即 `TurnFinished{Cancelled}`；held 但用户自己开了回合 → 只解除 hold（“人要停的是控制器，不是他自己的消息”）；纯 active 回合 → cancel+snapshot。

### 5.15 压缩接入

- `Compact(Option<String>)` 命令 → kernel 压缩；`CompactionTracker` 跟踪每次压缩，调模型的压缩开始即发 `CompactionStarted`，且**必有终态**（`CompactionCompletion::{Completed, Failed, Interrupted}`；`CompactionInterruption::{RuntimeReconfigured, RuntimeShutdown, RuntimeUnavailable}`），因为 `compactions.is_active()` 会让 undo/rewind 返回 Busy。
- 提交不确定的压缩检查点同样 fail-close（`uncertain_compaction_checkpoint_fail_closes_the_runtime`）。
- `compact_snapshot`（1957）：给无状态 daemon 用的纯函数式压缩（`OverflowCompaction` over `StubCompaction`）。
- 压力/溢出策略本身在 harness `compaction-coding` 行（见 21 篇与 `docs/collapse-dual-engine.md` “已知差异”）。

---

## 6. 不变量（代码 + 文档交叉核对）

`docs/coding-runtime-native-migration-design.md` §4.4 的 10 条硬不变量，加上 AGENTS.md 与代码中可观察到的补充：

1. 同一个 `CodingParts` 最多一个 live `AgentHandle`。
2. kernel event receiver 只有 `CodingRuntime` 一个消费者。
3. 所有生命周期变更在一个 actor 中串行执行（owner 循环）。
4. 每个被接受的操作属于唯一 generation；`SequencedRuntimeEvent` 带 `(generation, sequence)`，事件在**发出时**打 generation 戳（`provider_reassemble_commits_one_generation_and_tags_events_at_emit_time`）。
5. 新一代不接收旧一代请求；旧代晚到的事件被过滤（`stale_generation_is_interrupted_instead_of_reaching_replacement`、`team_event_projection_filters_generation_and_deduplicates_sequences`）。
6. 驱动只消费一个有序事件流；`RuntimeStopped` 是最后一条。
7. 会话/provider/cd/undo 切换成功前不发布成功事件。
8. 失败不能伪装成空 snapshot、no-op 或 fresh session（`noop_agent_handle` 只用于测试/内部占位，不能作为静默降级）。
9. 审批在 cancel/reconfigure/shutdown/驱动消失时 fail-closed（`native_approval_is_correlated_and_shutdown_fails_it_closed`）。
10. 原生会话事件日志是唯一权威（ADR 0024）。
11. 每个被接受的提交恰好一个 `TurnFinished`。
12. goal 与 loop 互斥；quality 开启时拒绝两者。
13. 授权（always-allow）、模式标志、tool switches 在 `/model`、undo、reprepare 间存活（`inherit_runtime_continuity`、`adopt_tool_switches`）；新会话从干净状态开始。
14. 凭据永远不进 config tree（行 config 可被打印）。

---

## 7. 持久化与协议

- **权威**：`<id>.events`（header + `{seq, at, event}` 行）+ `<id>.index`（提交点）+ 侧车 `.ui/.rewind/.rewind.txn/.todos`（AGENTS.md）。
- **写入者**：`session-store` 行（`session_store.rs`）替换 harness 的 `session-persistence-jsonl` 行位置（在 agent 之前挂载），在租约下**同步追加**每个已提交事实，“在 commit 返回之前”；流式 chunk 跳过。
- **首错即停**：`Store.broken: AtomicBool`，第一次写失败后不再追加，取消在途回合，经 `SnapshotPersistenceStatus.report_uncertain_commit` 告知运行时，回合结束时 fail-close。
- **委派会话**：team 成员 / task 子 agent 各自一份日志，`storage_id` = `<lead>~<name>`，index 记 `parent`，不进目录；独立租约在 agent 创建时获取、移除时释放；拿不到日志的成员**拒绝创建**；成员写失败只停该成员。
- **租约**：`SessionLease`（fs2 文件锁），`SessionBinding.lease` 的克隆共享同一 OS 锁，最后一代 drop 时释放；`resume_session_with_lease` 允许驱动先拿租约做旧格式导入再无缝转交（无解锁窗口）。
- **冷恢复**：只有冷获取租约才能证明上一个运行时已退出，才调用 `recover_interrupted_turn`；reload/换模型复用租约，不得“恢复”一个仍活着的回合（parts.rs 1216 注释）。中断回合中已接受的用户输入以 `pending_resume_prompt` 经正常 Submit 路径重放。
- **旧快照迁移**：`open_for_resume` / `open_as_events`，迁移后留 `.migrated`（ADR 0024 §10）。

---

## 8. 配置项与环境变量（运行时相关）

| 配置/环境 | 默认 | 作用 |
|---|---|---|
| `ATOMCODE_TURN_MAX_ROUNDS` / `[coding] max_rounds` | 0（不限） | 单回合轮数；非 0 时 patch `round-cap` 行 |
| `ATOMCODE_GOAL_MAX_ROUNDS` | 套餐派生 / 300 | goal 轮数上限 |
| `ATOMCODE_GOAL_MAX_DURATION_SECS` | 0（关） | goal 墙钟上限 |
| `ATOMCODE_LOOP_MAX_ROUNDS` / `[loop_config] max_rounds` | 100 | loop 上限 |
| `ATOMCODE_STREAM_TIMEOUT_SECS` | 300s | 首字节后的流静默上限 → `agent-loop.stream_idle_ms` |
| `ATOMCODE_FIRST_TOKEN_TIMEOUT_SECS` | max(600s, stream) | 首字节等待 → `stream_first_content_ms` |
| `ATOMCODE_RESPONSE_HEADER_TIMEOUT_SECS` | 300s | HTTP 响应头等待 |
| `request_timeout` | `Some(300s)`；交互驱动设 `None` | 审批/提问等待；`None` = 一直等（不对在场的人自动拒绝） |
| `keep_interrupted_context` | false | false=取消即撤销；true=保留半截回合并标注中断 |
| `ATOMCODE_TOOL_LOOP_WARNING/STOP_THRESHOLD` | 3 / 5 | 精确重复守卫；stop=0 关闭 |
| `interactive` | false | `is_attended()`：决定 Presence、verify 是否强制、team headless_wait |
| `next_prompt_suggestions` / `background_wakeups` | false | 仅 TUI 打开 |
| `initial_mode` | Build | 只作初始值，重建保留实时标志 |
| `ATOMCODE_SUBAGENT` | — | 可关闭驱动已启用的 task/team |

---

## 9. 扩展点

- `CodingProviderFactory::build(&cfg, session_id) -> Result<Arc<dyn LlmProvider>, ProviderBuildError>`（`Adapter / Authentication / SourceBuildGatewayUnsupported`）；`ProviderAuthenticator` 提供请求签名（AtomGit 网关）。
- `ImagePreprocessor`：驱动注入的图片 → 文本/视觉预处理。
- `PluginHookSource`：插件贡献的 CC hooks。
- `RuntimeCommands` trait（979）：runtime 把自身能力（start/stop/pause goal、start loop、queue local context、pending/resolve policy、change directory、quality…）以“命令”形式交给 `capability-commands` 行（ADR 0021 §3），从而 `/goal` 等 slash 命令也是行注册的。
- `PrepareOptions.host_plugins`（`HostPlugins`）：宿主行在每次重建都被重新带上（见 21 篇）。
- `testkit`（runtime.rs 14392，`pub mod testkit`）：给外部 crate 的测试脚手架。

---

## 10. 错误与失败语义汇总

| 情形 | 结果 |
|---|---|
| 代际不符 / 旧请求 | `Busy` 或 `StaleRequest`，无副作用 |
| 无 provider | `ProviderUnavailable(reason)`，phase `AwaitingProvider`；只接受 reload/reprepare/deactivate/shutdown |
| 回合中提交 | `Steered`（并入）；cancel 进行中 → `Busy` |
| 回合快照提交不确定 | `TurnFinished(SnapshotUnavailable)` + agent Shutdown + `Failed` |
| undo 持久化无法证明安全 | `Failed` + `AgentEvent::Error("undo persistence could not be proven safe; runtime stopped")` |
| 命令投递给 agent 失败 | `Failed` + `DeliveryFailed` |
| 重配置预检失败 | 恢复原 phase、丢弃未提交会话、`ReconfigureFailed`，旧 agent 原样继续 |
| 重配置提交后旧 agent 停不干净且有不确定提交 | `fail_close_after_stopped_persistence` → `Failed`（`provider_reassemble_fails_closed_when_the_active_agent_cannot_stop`） |
| rewind 中途失败 | 补偿（恢复文件）；补偿也失败 → `ReconfigureFailed` 带两段原因 |
| 驱动丢弃 `events` 接收端 | fail-closed 关停 |
| agent 停止超时 5s | `abort`，`forced = true`，在 `RuntimeExit.forced` 与 `ProviderUnavailable.forced` 中上报 |
| 评估器 panic | 仍产出 `TurnFinished` 并允许关停（`goal_evaluator_panic_produces_turn_finished_and_allows_shutdown`） |
| 驱动消息在 agent 停止时未被认领 | `withdraw_unclaimed` → `Rejected{NotRunning}` |

---

## 11. 测试与判据

- **单元测试**（`runtime.rs` `mod tests`，190 个）：代表性名字——`native_start_owns_agent_and_emits_sequenced_shutdown_terminal`、`recoverable_auth_gap_starts_awaiting_provider_and_can_reassemble`、`cancel_waits_for_snapshot_and_rejects_a_racing_submit`、`provider_reassemble_commits_one_generation_and_tags_events_at_emit_time`、`provider_reconfigure_fails_when_stop_drains_an_uncertain_turn_commit`、`undo_rejects_an_accepted_compaction_before_mutating_state`、`replace_interrupts_started_compaction_without_kernel_terminal`、`fresh_session_rejects_a_held_loop_without_cancelling_it`、`failed_request_delivery_does_not_publish_successful_resolution`、`steered_acknowledgement_drops_stale_generation_state`、`a_rewind_to_a_turn_is_planned_on_the_log`、`met_goal_overrides_held_max_rounds_terminal`、`pause_goal_cancels_only_the_turn_and_next_submit_resumes_goal`。
- **`tests/runtime_criteria.rs`**（8 826 行）：只经 `CodingRuntime` 公开面的跨回合承诺；用 `criteria!` 宏（7437 行）批量生成 `#[tokio::test] #[serial(engine)]` 包装，另有 34 个手写 test 标注。collapse 文档称“48 个场景 + 3 条 = 51 条”，每条都“摘掉被测代码证伪过一次”。例：`a_logout_leaves_no_signed_in_provider_alive`、`the_session_transcript_has_one_writer`、`the_retry_budget_follows_a_model_switch`、`a_cold_resume_recovers_abandoned_progress_before_the_next_request`、`a_member_with_an_occupied_log_is_rejected_before_it_can_run`、`a_capability_switched_off_is_not_offered`、`a_runtime_under_another_name_keeps_to_its_own_dirs`。
- **`tests/differential.rs`**（4 329 行，71 个测试）+ `tests/golden/differential/*.json`：删链前录下的链式事件流，现以棘轮方式对行清单回归；**golden 不可重录**（AGENTS.md）。场景如 `a_cancel_lands`、`an_approval_is_asked_once_and_a_yes_lets_the_call_through`、`a_cancel_while_a_tool_waits_for_approval`。
- **`tests/recovery.rs`**（67）、`tests/session.rs`（32）、`tests/concurrency.rs`（10）、`tests/loop_policy.rs`、`tests/team.rs` 等覆盖限流等待、溢出压缩、日志投影、并发调度、重复熔断、team。

---

## 12. 设计要点与陷阱

1. **一个 AtomicU64 打包 generation+phase**：handle 可无锁读取一致的二元组，但它只是“快速拒绝”缓存，真相在 owner。
2. **回合终态分两步**：TurnComplete 之后必须要 Snapshot，否则 driver 拿不到真实对话；Snapshot 没有 request id，runtime 必须保证同一时间只有一个在途并标注用途（设计文档 §7.2 snapshot broker）。
3. **自发 Submit**：goal/loop 的第一轮以及恢复后的提示重放都走 Submit，保证“回合”只有一个定义（执行策略、回执、统计都在那里）。
4. **登出是 swap 不是 teardown**：harness 让 provider 处在 seam 后面，于是“撤销凭据”=“seam 后换成 NoProvider”，会话不丢；但必须同时 patch 那些**捕获了** provider 的行（`tool-code-review`），否则凭据经由子 reviewer 泄漏——差分台的 logout 判据专门防这一点。
5. **Patch 是整块替换**：`AgentLoopOptionsPatch` 必须携带 `max_rounds = RUNAWAY_FUSE_ROUNDS`（当前为 0=不限）；历史上漏带导致回合被悄悄顶在 100（collapse 文档“已知差异”记录了这一教训，现由 `no_row_silently_loses_a_configured_field` 与 `the_runaway_fuse_is_the_products_number` 钉住）。
6. **租约先放再宣布**：避免“驱动看到已停 → 立即 resume → SessionInUse”的竞态。
7. **取消先触发 token 再发命令**：owner 自己可能卡在 await（图片预处理），只发命令会被排在队尾。
8. **重配置不可半途 abort**：shutdown 在 Reconfiguring 中只“线性化为下一个最高优先级操作”。
9. **team 成员的生死与 provider 解耦**：仅换模型时不停 team；真拆除/登出时停。
10. **runtime.rs 体量过大**（2.6 万行，单函数 owner 循环约 6 300 行）是可维护性风险；内部靠 `CodingRuntimeControl` 变体 + 注释维持秩序。

---

## 13. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

OpenTMD 现状（见本仓库 `.github/copilot-instructions.md`）：`Agent.ChatWithStatus` 是 TUI/headless/daemon 的单一入口；`runLoop` 顺序执行工具；会话以 JSON 持久化，**用户与助手消息仅在 loop 成功后才保存**；TUI 自治（`/goal` `/loop`）在 `internal/tui/autonomy.go` 中由 `doneMsg` 推进；`/compact` 在 `agent/compact.go`。

| AtomCode 做法 | 对 OpenTMD 的建议 |
|---|---|
| 单 owner actor + 命令信封（每条带 generation 与 reply chan） | 在 `internal/agent` 引入一个 `Runtime` goroutine，所有 `Submit/Cancel/SetModel/Resume/Compact/Shutdown` 通过 `chan command{gen uint64; reply chan result}` 串行化；TUI/daemon/headless 共享它，取代各前端各自管状态 |
| `generation<<3 | phase` 原子状态 | `atomic.Uint64` 打包即可；`Status()` 无锁；daemon `/chat` 可据此快速返回 409 Busy |
| 每个被接受提交恰好一个 `TurnFinished`，并携带真实快照 | 给 `ChatWithStatus` 定义明确终态事件（Completed/Failed/Cancelled + 会话快照），TUI `doneMsg` 只由它产生；禁止“空历史 + 成功” |
| 持久化不确定即 fail-close | 现在“loop 成功后才保存”在中途崩溃时会丢整回合；可改为追加式 JSONL 事件日志（`<id>.events` + index 提交点），写失败后标记会话 broken 并停止后续回合 |
| 重配置“预检后扰动 + 单一提交点” | `/model`、`/resume`、`/cd` 先在旁边构建新 provider/会话，成功后原子替换；失败保持旧状态并报错 |
| `/model` 用 seam swap 而非重建 | Go 中让 agent 持有 `atomic.Pointer[provider.Provider]`，换模型只 `Store`；同时更新捕获 provider 的子组件（如子 agent、reviewer） |
| 登出时换成拒绝一切的 `NoProvider` | 实现 `signedOutProvider` 返回固定错误，替代 nil 检查，避免 nil panic 与凭据残留 |
| goal/loop 首轮自发 Submit，互斥 | OpenTMD 的 `autoState` 可改为 runtime 内部控制器，首轮复用普通提交路径；`[GOAL_ACHIEVED]` 标记可升级为独立评估器（单行 `Verdict:` 协议 + 数据哨兵防注入） |
| `MAX_STALLED_ROUNDS` 无进展检测 | OpenTMD 的 `loop_guard.go` 只看相同调用；可补“连续 N 轮未达成且无工具证据即停” |
| cancel 先触发 context 再投递命令 | Go 天然适合：`cancel()` 先于 `cmdCh <- Cancel` |
| 委派会话独立日志 + 租约 | 子 agent（若引入）写 `<lead>~<name>` 子会话，不进会话列表 |
| differential golden + criteria“先证伪再保留” | 为 `runLoop` 录制事件流 golden（mock provider），重构时对比；每条判据先删实现看它变红 |
