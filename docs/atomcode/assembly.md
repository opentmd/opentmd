# 装配机制：plexus + harness

> 产品不是一个写死的 agent，而是一棵**配置树上的行清单**。本文讲清楚：插件运行时怎么工作、缝有哪些、行清单是什么、装配分几步。

## 1. plexus：一切皆插件

`crates/atomcode-plexus/src/` 只有约 3.2k 行，主张很窄却很关键（`lib.rs:1-30`）：

> 没有特权核心可以打补丁。产品的每一部分——模型适配、工具目录、审批策略、agent 循环本身——都是挂在别人旁边的一个插件，它做的每一次注册都是一个可撤销的效应。

| 概念 | 定义 | 说明 |
|---|---|---|
| `Plugin` | `plugin.rs:31` | `name()` + `apply(ctx, config)`；`inject()` / `uses()` / `provides()` / `description()` 有默认实现 |
| `Context` | `context.rs:45` | 服务容器：`provide` / `service`，按标记类型索引 |
| `ServiceKey` | `service.rs:74` | 服务地址。`SeamMode`（`service.rs:47`）区分 `Core` / `Seam` / `Bundle` |
| `Event` + `Mode` | `event.rs:53` / `event.rs:39` | 5 种派发模式：`Emit` / `Parallel` / `Serial` / `Bail` / `Waterfall` |
| `Disposable` | `fiber.rs:119` | 可撤销的效应，登记在拥有它的 fiber 上 |
| `FiberTable` / `RealmTree` | `fiber.rs:143` / `realm.rs:34` | 运行实例表 / 可见域树 |
| `ConfigTree` | `loader.rs:333` | 分层配置树，`Entry`/`Op`/`Layer` |

### 1.1 依赖是声明的，不是排序的

`App::start()`（`app.rs:54-61`）→ `mount_all`（`app.rs:104-168`）：

```text
取 tree.active() 的行
  └─► 未知插件名 → 直接报错（不半启动）
        └─► 固定点循环：
              for 每一行还没挂的:
                如果 inject() 里的服务都能在 ctx 找到 → 建 fiber、apply()
                否则留到下一轮
              apply() 失败 → 卸载该行已做的注册 → 返回 PlexusError::Apply
        没有进展 → 剩余进 pending
        严格模式 fail_on_pending → PlexusError::Deadlock
```

所以行的**书写顺序不重要**，`inject` 声明了依赖，运行时就一定能排到正确的顺序。`start_lenient`（`app.rs:67-70`）是允许挂一半的变体，运行中 `patch`（`app.rs:176`）可以换行。

### 1.2 配置树的四个操作

`ConfigTree`（`loader.rs:333`）由 `Layer` 叠加而成，行名（id）就是公开地址：

| 操作 | `Op` | Layer builder | 生效方式 |
|---|---|---|---|
| insert | `Op::Insert`（`loader.rs:84`） | `Layer::insert`（`:156`） | 同 id 视为**整体替换** |
| patch | `Op::Patch { id, config, disabled, name }`（`:102`） | `patch`（`:167`）、`swap`（`:181`） | config 是**整体替换，不是深合并**（`:365-385`） |
| remove | `Op::Remove { id }`（`:114`） | `remove`（`:212`） | 删掉这一行 |
| disabled | `Patch.disabled`（`:107`） | `disable` / `enable`（`:192`/`:197`） | `active()` 过滤掉（`:394`） |

`ConfigTree::dump()`（`loader.rs:400`）就是 `--dump-config` 的来源——树越能 patch，「为什么我的 agent 是这样」越要能回答。

## 2. harness：原子行与缝

`crates/atomcode-harness/src/` 是机制层的第三块：它把「一个 agent 需要的东西」做成行，并提供行可以插入的缝。

### 2.1 缝清单（`src/seams.rs`）

38 个 `plexus_service!` 声明，分两类。

**可替换的 Seam（20 个）**：用户可以用 patch 文件换掉提供方。

| 服务名 | Face | 装什么 |
|---|---|---|
| `llm` | `dyn LlmProvider` | 模型适配器 |
| `llm-utility` | `dyn LlmProvider` | 旁路模型：标题、摘要、建议；不回退到 `llm`（ADR-0015） |
| `llm-delegated` | `dyn LlmProvider` | 委派给子 agent 的模型 |
| `models` | `dyn Models` | 模型目录/元数据来源 |
| `session-persistence` | `dyn SessionPersistence` | 会话落盘后端 |
| `fs` / `shell` / `opener` | `dyn FileSystem` / `dyn Shell` / `dyn Opener` | 执行世界：文件、进程、呈现给人 |
| `compaction` | `dyn Compaction` | 压缩策略 |
| `session-title` | `dyn SessionTitle` | 会话命名策略 |
| `user-questions` | `dyn UserQuestions` | 问人 |
| `ui` | `dyn UserInterface` | 前端 |
| `wall-clock` | `dyn WallClock` | 时钟（动画/耗时用注入值） |
| `findings` / `subagents` | `dyn Findings` / `dyn Subagents` | 结构化结论、委派 |
| `agent-loop` | `dyn AgentLoop` | 回合驱动 |
| `approval` | `dyn ApprovalPolicy` | 审批策略 |
| `agent-handle` | `dyn AgentHandleSource` | 句柄来源（命令泵） |
| `tool-driver` | `dyn ToolDriver` | 工具执行驱动 |
| `shell-execution-observer` | `dyn ShellExecutionObserver` | shell 执行观察（遥测/日志） |

**机制自己的 Core（18 个）**：单实现，不是可替换能力。

`product-dirs`、`tools`（`ToolBox`）、`output-artifacts`（`ArtifactStore`）、`system-prompt`（`PromptRegistry`）、`commands`（`CommandCatalog`）、`operations`（`Descriptions`）、`sessions`（`SessionLog`）、`session-defaults`、`session-projections`、`skills`（`SkillRegistry`）、`code-index`（`CodeIndex`）、`mcp`（`McpRegistry`）、`agents`（`Agents`）、`control`（`dyn Control`）、`modes`（`Modes`）、`delegation-lane`、`grants`（`dyn PermissionStore`）、`project-rule-store`。

注：`control` / `grants` / `project-rule-store` 虽然是 trait 形状，但被标为 `Core`；`SeamMode::Bundle` 在 harness 里没有实例。审计规则是「只有一个 provider 的 Seam 是名义 seam」（`seam_map.rs:41-43`），分类长在 `ServiceKey` 实现上，所以地图不会漂移。

### 2.2 两个 waterfall

`tools/execute` 与 `agent/request` 是 waterfall 事件，策略行就是挂在上面的监听器，**顺序由行序表达**：

```text
tools/execute:   参数修复(tool-args-repair) → 审批(policy/approval) → 结果封顶(tool-result-cap) → 执行
agent/request:   压缩阈值 → 溢出重试 → 超时 → 限速 → llm 缝
```

### 2.3 内置 bundle 与 profile

`bundle.rs` 里是 TOML 片段，叠加顺序：内置 bundle → `$ATOMCODE_HOME/profiles/` → `harness.patch.toml` → 命令行 overlay。

- `INFRA`（`bundle.rs:21`）：机器部分——注册表、日志、循环、恢复策略，共 **33 行**。
- `DEFAULTS`（`bundle.rs:217`）：产品决策——装哪些工具、人格、审批、渲染，共 **32 行**。
- `BASE_PARTS = [INFRA, DEFAULTS]`（`bundle.rs:397`）→ `base()`，**合计 65 行**。前几行是：`product-dirs`、`agents`、`operations`、`commands`、`session`、`session-projection`、`session-persistence-jsonl`、`tools`、`system-prompt`、`self-knowledge`、`project-instructions`、`llm`、`fs`、`shell`、`reasoning-effort`、`round-cap`、`llm-retry`、`llm-request-timeout`、`llm-rate-limit`、`compaction-overflow`…

patch 型 overlay：`OFFLINE`、`READ_ONLY`、`FULL`、`REPL`、`PLAN`、`INTERACTIVE`、`YOLO`、`ENV_MODEL`、`NATIVE_TOOLS`、`HEADLESS_PATCH`、`resume_overlay()`、`ui_overlay()`。

app bundle（每个只加一个前端行）：`ONESHOT_APP`、`REPL_APP`、`WEB_APP`、`SDK_APP`、`HANDLE_APP`、`EMBED_APP`（`bundle.rs:630-800`）。

内置 profile 9 个（`bundle.rs:827-882`）：`oneshot`、`repl`、`web`、`sdk`、`embed`、`handle`、`headless`、`plan`、`full`；另有 `launch.rs:11` 文档与测试使用的默认值 `oneshot`。`--ui` 的合法名是 `oneshot, repl, web, sdk, handle, quiet`（`bundle.rs:940`）。

### 2.4 行目录

`plugins::catalog()` 定义在 `crates/atomcode-harness/src/plugins/mod.rs:49`，注册 **91 个 Plugin**。它的约定是（`mod.rs:44-48`）：

> registry 是 build 的贡献，config tree 是用户的。

没被任何行命名的插件，成本只是一个 `HashMap` 条目。

`plugins/` 目录 35 个模块，按职责分组：

| 组 | 模块 |
|---|---|
| 回合机器 | `agent_loop`（回合驱动）、`handle`（命令泵）、`loop_policy`（round-cap/retry/去重熔断）、`recovery`（限速→溢出→重试）、`truncation`（输出被截断后的处理） |
| 会话 | `session`（`session` 行、`session-projection`、`session-persistence-jsonl`）、`session_title` |
| 注册表 | `registries`（tools / system-prompt / operations / commands 四个单槽注册表） |
| 工具与策略 | `tools`（`tool-fs`/`tool-search`/`tool-bash`/`ast_grep`）、`tool_exec`（并行调度）、`policy`（repair→approval→cap）、`policy_rows`（todo/permissions/plan-mode/telemetry/token-budget）、`world`/`world_tools`（只经世界缝触达外界的工具） |
| 模型 | `llm`（`openai-compat`、`atomcode-config`、`replay`）、`models` 源、`reasoning_effort` |
| 上下文 | `persona`、`self_knowledge`、`spec`（原始任务规格）、`skill_auto_load`、`todo_reminder`、`image_budget` |
| 能力接线 | `capabilities`（skills/codeintel/web/memory/mcp/topology 各一行）、`findings`、`subagent`、`team`、`recall`、`ask`、`opener`、`compaction` |
| 前端 | `ui`（oneshot/repl/quiet/终端提问者）、`ui_web`（HTTP + SSE）、`ui_jsonrpc`（stdio 行 JSON-RPC）、`handle`（句柄协议） |
| 运维 | `trace`、`agents`、`product_dirs`、`skill_permissions` |

删掉 `trace` 行，可观测性就完全静默——这是"能力=一行"的直接后果。

### 2.5 agent-loop 行：回合循环的落点

`plugins/agent_loop.rs` 的 `drive_as`（`agent_loop.rs:724-1269`）是回合主体：

```text
loop {
  没有 llm provider → 直接返回
  agent.begin_turn()（铸当回合取消令牌）
  turn = session.next_turn()          // agent_loop.rs:759
  commit(TurnStart { turn })
  step = 0
  loop {
    取 inbox：中途中来的消息 = steering（steered: step > 0）
    waterfall::<PreStep>
    assemble：从日志 derive_messages 组请求   // agent_loop.rs:982
    日志不变量校验
    request(…)                                // agent_loop.rs:161-261
    execute_batch：批量执行工具               // agent_loop.rs:269-332
    step += 1；commit(StepStart { turn, step })
    继续/收尾判定（closing / owes_a_request / max_rounds 熔断）
  }
  commit(TurnEnd { turn, stop, … }) + emit::<TurnEnd>
}
```

harness 的 agent 与 kernel 的 `agent::Agent` 是两个东西：harness 复用 kernel 导出的**契约类型**（`AgentDescription` / `AgentStatus` / `AgentHandle`），但回合循环是这一行，不是 `engine.rs`。

## 3. 命令泵：`handle` 行

`plugins/handle.rs` 把句柄协议接到树上：

| 函数 | 位置 | 作用 |
|---|---|---|
| `wire()` | `handle.rs:2086-2095` | 建命令/事件两个通道，返回 `Wire` |
| `spawn()` | `handle.rs:2119-2131` | 先 `AgentsSvc.create` 建 agent，再 `attach(owns_answers = true)` |
| `drive()` | `handle.rs:2140-2147` | 驱动已存在的 agent（团队/子 agent） |
| `attach()` | `handle.rs:2149-2261` | 共享接线 |
| `pump()` | `handle.rs:1406-1876` | 泵本体：`tokio::select!` 四路（命令 / 回合结束 / 压缩结束 / inbox 唤醒） |

关键行为：

- **steering**：回合在跑时新消息不另起回合，落到循环末尾统一处理（`handle.rs:1838-1840`）；接收回执在 claim 时发（`handle.rs:1450-1459`）。
- **压缩排队**：`Compact` 在回合或压缩进行中进 `compactions_waiting`（`handle.rs:1735-1756`），空出来后**先压缩再快照**（`handle.rs:1511-1553`）。
- **fail-closed**：`Asker::refuse_all()`（`handle.rs:679-689`）把挂起的问题一次性回答 `Null`（即拒绝）；`Cancel` 分支撤销排队输入并逐个回 `Rejected{NotRunning}`、停掉在飞的压缩、只拒本 agent 的问题（`refuse_asked_by`，`handle.rs:1665-1722`）。
- **退出顺序**：先 cancel 回合，再释放被阻塞的提问，否则死锁；回合收尾宽限 2s 后 abort（`TURN_STOP_GRACE`，`handle.rs:1878-1882`）。

## 4. 落盘：`session-persistence-jsonl` 行

`plugins/session.rs:407` 提供 `session-persistence` 缝的 JSONL 实现：

- 提交走 `crate::session::commit(ctx, log, event)`（`src/session.rs:432-437`）：`log.record` 得 seq，然后 `ctx.emit::<SessionEventCommitted>(&Committed{…})`；
- 行侧订阅 `ctx.on_emit::<SessionEventCommitted>`，用 `JsonlStore::append` 写盘（`plugins/session.rs:353-375`），读回用 `load`（`:377-387`）；
- `SessionLog`（`src/session.rs:38`）有 `append`/`events()`/`next_turn()`/`current_turn()`；词汇整体 `pub use atomcode_kernel::session::*`（`src/session.rs:31`），所以 `Committed`/`LoggedEvent` 在 harness 里是同一份 kernel 类型。

产品里这一行会被 coding 的 `session-store` 行 **swap 掉**（见 [session.md](session.md)），换成写 `SessionManager` 事件日志的实现。

## 5. launch：宿主怎么挂一棵树

`crates/atomcode-harness/src/launch.rs` 是"宿主"这一侧的唯一入口：

```text
Launch::new(profile, flags)   // launch.rs:70
Launch::parse(...)            // launch.rs:84
Launch::preflight(...)        // launch.rs:223
Launch::mount()               // launch.rs:286-306 → App::new(catalog, tree) + app.start()
Mounted::inspect()            // launch.rs:365 → --audit / --dump-config
Launch::hand_over(...)        // launch.rs:401
```

`preflight` 用同一份 catalog 对配置树做静态审计，所以 `--dump-config` 与 `--audit` 在没有模型、没有终端时也能回答"这个 agent 到底装了什么"。

## 6. 机制层的已知债务

`gates/layers.sh` 记录 harness 的混层债（`gates/harness-layer.baseline`）：目标是机制层零 atomcode 内部依赖，现实是 5 条——`plexus`、`kernel`（这两条是机制自身，真实下限是 2）、`capabilities`、`config`、`review`。

这三条额外依赖是**同一笔大债的三个出口**：

- `review` 的两处背后是 `catalog()`，摘掉要搬 `ReviewToolPlugin`/`ReviewPersonaPlugin`、改二十多处 catalog 调用方、并决定内置 profile 是否还装 `tool-code-review`（那是产品决定，不是重构）；
- `capabilities` 是同一形状大 18 倍，因为 `plugins/` 下挂能力的行本该在能力行层的目录里；
- `config` 里有一半是真该走的（`model_source.rs` 读用户配置、`plugins/llm.rs` 找配置路径）——那是宿主的事。

`gates/layers.sh` 用基线数字把债钉成只能变小，而不是假装为零。
