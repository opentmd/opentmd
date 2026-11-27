# AtomCode 架构总览

> 本文基于 AtomCode `5.2.8` 源码（workspace `Cargo.toml:54-59`）整理，描述**当前代码里实际存在的形态**，不是规划稿。文中 `文件:行号` 均可回到仓库核对。

## 1. 一句话概括

AtomCode 是一个 Rust workspace 的终端 AI 编码 agent：**中立内核（kernel）+ 插件运行时（plexus）+ 能力行（capabilities）+ 产品装配（coding）+ 前端（tui / cli / daemon / acp）**，层层单向依赖，所有持久化与界面都从同一份追加式会话日志推导。

与「一个大 crate 里写死 agent」的做法不同，AtomCode 的 agent 是**装配出来的**：产品 = 一棵配置树上的行清单，换一行就是换能力。

## 2. 五层结构

分层由 `gates/layers.sh` 用各 crate 的直接依赖断言，不是口头约定：

```text
┌─────────────────────────────── Host（宿主）──────────────────────────────┐
│ atomcode-cli（终端进程 · 26 个子命令）    atomcode-daemon（常驻 · HTTP/SSE）  │
│ 共享：config · auth · codingplan · updater · telemetry · schedule         │
│        host-api（宿主控制契约） · tree-host（配置树 agent 的宿主）           │
└───────────┬──────────────────────┬──────────────────────┬────────────────┘
            │ 装配                 │ 装配                 │ 装配
┌───────────▼─────────┐  ┌─────────▼─────────┐  ┌─────────▼──────────────┐
│      Product        │  │        UI         │  │   Agent 能力行          │
│ atomcode-coding     │  │ atomcode-tui      │  │ atomcode-capabilities  │
│ 行清单 · persona    │  │ 面板/命令/键位    │  │ atomcode-review        │
│ 纪律 · goal/loop    │  │ 全屏渲染          │  │ 工具 · 审批闸 · 技能    │
│ 会话存储行          │  │                   │  │ MCP · codeintel · team │
└───────────┬─────────┘  └─────────┬─────────┘  └─────────┬──────────────┘
            │ 只依赖 ↓             │ 只依赖缝 ↓            │ 只依赖 ↓
┌───────────▼──────────────────────▼──────────────────────▼──────────────┐
│                           Agent 机制                                    │
│ atomcode-plexus（插件运行时）  atomcode-kernel（中立类型与回合语义）     │
│ atomcode-harness（缝 · agent-loop 行 · 会话日志 · 命令泵 · catalog）     │
└─────────────────────────────────────────────────────────────────────────┘
```

| 层 | crate | 允许依赖 | 说明 |
|---|---|---|---|
| Agent 机制 | `atomcode-kernel`、`atomcode-plexus` | 零 atomcode 内部依赖 | kernel 只有中立类型与回合语义；plexus 只是插件运行时 |
| Agent 机制 | `atomcode-harness` | 机制自身 + 已知混层债 | 缝、行目录、agent-loop、命令泵；`gates/harness-layer.baseline` 把混层债钉成只能变小的数字 |
| 能力行 | `atomcode-capabilities`、`atomcode-review` | 机制 | 工具、审批闸、会话存储、技能、MCP、codeintel |
| 产品 | `atomcode-coding` | 机制 + 能力 | 行清单、persona、纪律、goal/loop、会话存储行 |
| 宿主 | `atomcode-cli`、`atomcode-daemon` 及其共享库 | 全部 | 进程、配置、鉴权、磁盘会话、调度、自更新、遥测 |
| UI | `atomcode-tui` | 机制的缝与协议 | 不认 Host、不认 Product；只经 `HostConnection` 说话 |

`gates/layers.sh` 的判断对象是每个 `Cargo.toml` 的**直接**依赖（`gates/layers.sh:33-40`），传递依赖不算违规——所以 cli 经 coding 拉进 kernel 是允许的。

## 3. crate 地图（19 个成员）

`Cargo.toml:7` 用 `members = ["crates/*"]` 通配，新增 crate 不需要改 manifest。

| crate | 规模（行） | 职责 |
|---|---|---|
| `atomcode-capabilities` | ≈172k | 能力实现：工具、审批闸、会话存储、技能、MCP、codeintel、压缩、memory、subagent |
| `atomcode-tui` | ≈144k | 全屏终端 UI（唯一的 TermUI 实现），自成一棵 plexus 树 |
| `atomcode-coding` | ≈111k | 产品装配与 `CodingRuntime`（`runtime.rs` 单文件 26k 行） |
| `atomcode-cli` | ≈63k | `atomcode` 二进制：参数、子命令、宿主适配、ACP server |
| `atomcode-harness` | ≈46k | 缝清单、行目录（95 个 Plugin）、agent-loop、命令泵、bundle/profile |
| `atomcode-daemon` | ≈40k | HTTP API + SSE + WebUI 后端，多会话常驻 |
| `atomcode-kernel` | ≈33k | 中立内核：Command/Event、会话事实、工具与 provider 类型、回合引擎 |
| `atomcode-config` | ≈18k | 磁盘/TOML 配置、产品目录名、端点、代理、调度配置 |
| `atomcode-i18n` | ≈14k | 两张语言表：产品（CLI/daemon）与屏幕（TUI） |
| `atomcode-review` | ≈7.9k | 只读代码评审 agent（结构化 findings） |
| `atomcode-auth` | ≈6k | OAuth、Git SSH、网关签名、GRayE |
| `atomcode-codingplan` | ≈6k | CodingPlan 套餐领取/用量/模型注入 |
| `atomcode-telemetry` | ≈5.2k | 匿名遥测（6 类事件） |
| `atomcode-schedule` | ≈3.5k | 宿主级定时任务定义与运行记录 |
| `atomcode-plexus` | ≈3.2k | 插件运行时：App/Context/Plugin/事件/配置树/realm |
| `atomcode-updater` | ≈2.7k | 原地二进制升级与回滚 |
| `atomcode-host-api` | ≈2.6k | 宿主控制契约（会话切换、撤销、模型、MCP…） |
| `atomcode-tree-host` | ≈0.7k | 用配置树挂出来的 agent 的宿主实现 |
| `atomcode-codingplan-crypto` | 26 | 开源占位 stub；正式构建用私有 overlay 替换 |

`default-members` 只有 `cli`、`daemon`、`telemetry` 三个（`Cargo.toml:14-18`），`cargo build` 从根目录只编这三个。

## 4. 两份契约，一条数据流

### 4.1 句柄协议（会话内）

前端与 agent 之间唯一的会话内协议是 `atomcode-kernel` 的 `AgentCommand` / `AgentEvent`：

- 命令进：`SendMessage`、`SendMessageWithContext`、`SendSyntheticMessage`、`PeerNote`、`Respond`、`Snapshot`、`Compact`、`Cancel`、`Shutdown`，以及三个信封——`Tagged`（带回执）、`Subscribe` / `Unsubscribe`（订阅任一会话的事实）、`Invoke`（跑目录命令）、`To`（把命令发给另一个会话）（`crates/atomcode-kernel/src/event.rs:167-289`）。
- 事件出：`TurnStarted` / `TurnComplete`、`Accepted` / `Rejected`、`Fact`（订阅的事实）、`TextDelta`、`ContextAdded`、`ToolCallStreaming` / `ToolStarted` / `ToolProgress` / `ToolResult`、`ToolBatchStarted` / `ToolBatchCompleted`、`Request`、`Usage`、`Snapshot`、`Error` 等（`event.rs:359` 起）。

约定：**内容只经 `Fact` 到达前端，事件只携带状态**（`event.rs:388-395`）。这条把「重放一个会话」和「订阅一个会话」收敛成同一件事。

### 4.2 宿主控制契约（会话之间）

`atomcode-host-api` 负责一个 agent 之上的事：当前是哪个会话、resume、切目录、撤销、rewind、恢复快照、模型、MCP、重载。载荷是**意图**而不是实现（"resume 那个会话"，而不是要重建它的配置），并且命令是**带地址的**——作用于当前会话的命令必须写明调用方正在看的会话，宿主已经切走就拒绝执行（`crates/atomcode-host-api/src/lib.rs:1-30`）。

### 4.3 一条用户消息的一生

```text
人敲键盘
  └─► UI 行翻成 AgentCommand::SendMessage
        └─► handle 泵：回合在跑则 steering，否则起回合；Compact/Snapshot 排在回合后
              └─► agent-loop：从会话日志 derive_messages() 组请求
                    └─► agent/request waterfall：压缩阈值 → 溢出重试 → 超时 → 限速 → llm 缝
                          └─► 流式回来：AssistantChunk 逐条 commit 进日志
                                └─► 工具调用：tools/execute waterfall
                                      ├─ 参数修复
                                      ├─ 审批（user-questions 缝）
                                      ├─ 执行（fs / shell 缝）
                                      └─ 结果封顶
                                └─► ToolResultLogged commit
                    └─► 回合结束：TurnEnd commit + 投影更新
日志每 commit 一条 ─► SessionEventCommitted ─► UI 渲染 / 落盘 / 遥测 / 投影
```

（`docs/architecture-target.md` §5 给出的同一张图，代码落点见 [kernel.md](kernel.md) 与 [assembly.md](assembly.md)。）

## 5. 三条贯穿全仓的不变量

### 5.1 日志是真相

会话的唯一权威是追加式事件日志（`docs/adr/0024`）。模型看到的消息、界面画的内容、落盘的东西、遥测的数据，全部从同一份日志推导：

- 日志 → 消息：`atomcode_kernel::session::derive_messages`（`crates/atomcode-kernel/src/session.rs:812`）。
- 日志 → 界面：`AgentEvent::Fact`（订阅）或 `SessionLog` 折叠。
- 日志 → 磁盘：`session-store` 行逐条同步追加（`crates/atomcode-coding/src/session_store.rs:1-25`）。
- 撤销/回退/恢复都是**追加事实**（`SessionEvent::Rewound`），不重写日志。

### 5.2 运行时单一所有者

`CodingRuntime` 是 coding agent 的运行时所有者：live `AgentHandle`、配置、parts、provider、session binding、generation、pending request、snapshot broker、controller 都由它一份持有（`crates/atomcode-coding/src/runtime.rs:1-6`、`1824`、`2131`）。driver 只做输入、展示、传输和明确的本地操作，不得另建第二套 live agent 生命周期。

失败语义是**显式失败/回滚**，不是静默 fresh：build/prepare/mount 任一步失败要报错；pending approval 在 cancel / reload / 会话切换 / shutdown 时 fail-closed；旧 generation 的迟到事件被 generation 拦掉。

### 5.3 凭据与产品目录不进配置树

- API key、token 绝不进入行配置，也绝不进入 `describe_self` 的回答。需要凭据的行由宿主注册持有凭据的插件实例再 `swap` 过去。
- 库（kernel/capabilities/coding/harness 行/review/auth/codingplan/tui）不写 `.atomcode` 字面量、不读 `ATOMCODE_HOME`，只接收 `atomcode_capabilities::ProductDirs`；解析环境变量只发生在宿主（`atomcode_coding::config::product_dirs_from_env()`）。`gates/product-dir.sh` 的基线是 0。

## 6. 术语表

| 术语 | 含义 |
|---|---|
| 行（row / plugin） | 配置树上的一个条目，对应一个 `Plugin`；能力靠加行，不靠改核心 |
| 缝（seam） | 可被用户 patch 替换提供方的服务槽（`Seam`）；机制自己的单实现注册表是 `Core` |
| realm | 每个 agent 一个可见域。子 agent 的 realm 从根 isolate，兄弟而非嵌套；服务表与事件总线用同一个 `visible_from` |
| fiber | 一行挂载后的运行实例，登记其注册的可撤销效应（`Disposable`） |
| 回合 / 步（turn / step） | 一次用户输入到收尾是一个回合；回合内每次模型请求加它调用的工具是一步（ADR-0005） |
| 事实（fact） | `SessionEvent` 的一个变体，提交后带 seq 与时间戳 |
| 投影（projection） | 从日志折叠出来的读法：消息、transcript、UI 呈现、用量统计 |
| parts | `CodingParts`：`prepare` 阶段建好的能力图（工具、技能、MCP、会话绑定、审批 store、hook） |
| profile / bundle | `bundle.rs` 里的 TOML 片段：`INFRA`/`DEFAULTS` 组成 base，`_APP` 片段各自加一个前端行 |
| generation | `RuntimeGeneration(u64)`，运行时每次重建自增，用来丢弃迟到的旧事件 |

## 7. 推荐阅读顺序

1. [kernel.md](kernel.md) — 中立内核：命令/事件、会话事实、回合引擎
2. [assembly.md](assembly.md) — plexus 与 harness：行怎么装配出来
3. [runtime.md](runtime.md) — `CodingRuntime`：生命周期、重建、fail-closed
4. [session.md](session.md) — 会话日志与磁盘格式
5. [capabilities.md](capabilities.md) — 工具与审批闸
6. [providers.md](providers.md) — provider 适配与模型选择
7. [tui.md](tui.md) / [cli.md](cli.md) / [daemon.md](daemon.md) / [acp.md](acp.md) — 四个前端入口
8. [config.md](config.md) — 配置与产品目录
9. [development.md](development.md) — 构建、测试、门禁
