# AtomCode ADR 与设计文档索引

## 概述

AtomCode 的设计决策记录在 `docs/adr/`，共 34 个文件，编号 0001–0033，其中 **0032 有两份**（desktop 与 origin 各一）。此外，`docs/` 顶层还有 76 篇设计、迁移、交接和功能说明文档，另有若干子目录（debugging、experiments、lsp、mcp、measurements、pr-descriptions、security、testing、troubleshooting），以及两个大型计划库：

- `docs/plans/`：399 个文件，时间范围 2026-07 到 2026-11。
- `docs/superpowers/`：specs 34 篇，plans 36 篇，时间范围 2026-04 到 2026-08。

本文提供：

1. ADR 总表（编号、状态、决策一句话）；
2. 每条 ADR 的一段摘要；
3. ADR 之间的演进关系图；
4. `docs/` 顶层文档按主题分组的索引（含行数和一句话摘要）；
5. 子目录、`plans/`、`superpowers/` 的概括；
6. 对 OpenTMD（Go）在决策记录与文档治理方面的借鉴。

ADR 的状态字段原文中英混用（“提案”“已决定”“implemented”“accepted”等），本文照录。没有写状态的标为“—”。所有路径相对 `/home/jiahua/Desktop/ETC/atomcode`。

---

## 1. 职责与定位

| 文档类别 | 作用 | 权威性 |
|---|---|---|
| `docs/adr/` | 单个不可逆或影响跨层的决策：背景、决定、后果、被取代关系 | 最高。`AGENTS.md` 直接引用 ADR 编号（如 0024） |
| `AGENTS.md` | 当前的架构事实和长期约束 | 高。它明确说明“历史方案、旧基线……应留在 `docs/`，不得继续作为当前实现前提”（`AGENTS.md:5`） |
| `docs/*.md` 设计文档 | 功能说明、迁移方案、交接记录、复盘 | 中。部分已标注“已过时”或“已移除” |
| `docs/plans/`、`docs/superpowers/` | 实施计划、规格草案（多由 AI 辅助生成） | 低。属于过程产物 |
| `docs/handoff-*.md` | 阶段交接 | 历史快照 |

---

## 2. ADR 总表

| 编号 | 标题（文件名） | 状态 | 决策一句话 |
|---|---|---|---|
| 0001 | runtime-owned-session-transitions | — | 会话切换（新建、恢复、cd）是可等待的 runtime 事务，成功后才提交视图 |
| 0002 | runtime-owned-dynamic-mcp-tool-catalog | — | MCP 就绪与 prepare 解耦；每个回合使用不可变的工具快照 |
| 0003 | runtime-owned-turn-execution-policy | — | 回合执行策略由 runtime 从最新的真实用户消息推导，作为审批前的中间件 |
| 0004 | tui-stream-is-an-irreversible-block-sequence | 提案 | TUI 流是不可逆的块序列（Live→Settled），内容冻结，呈现可变 |
| 0005 | turn-and-step-are-coordinates | 提案 | 回合和步骤是块上的坐标，不是包裹块的容器 |
| 0006 | tui-is-full-screen-not-inline | 提案 | TUI 采用全屏，而非内联 |
| 0007 | tui-layout-is-logged-state-with-one-op-vocabulary | **作废**（2026-09-17） | 布局作为日志化状态，用统一操作词汇 |
| 0008 | animation-time-is-injected-not-read | 提案 | 时间经 `Moment` 注入，渲染从不读时钟 |
| 0009 | self-knowledge-is-a-door-not-a-sentence | 已实现 | 自我认知通过 `describe_self` 工具查询，而不是写在 prompt 里 |
| 0010 | every-panel-is-a-row | 已实现 | 每个面板都是一行（`rows.rs`） |
| 0011 | atomcode-tui-is-the-headless-front-end | **被 0012 取代** | tui 作为 headless 前端 |
| 0012 | atomcode-tui-replaces-tuix | 已决定（09-12） | atomcode-tui 取代 tuix |
| 0013 | agent-product-host-ui | 已决定 | Agent / Product / Host / UI 四层，依赖单向 |
| 0014 | an-agent-owns-its-session-and-world | 已实现 | Agent 拥有自己的会话；不设独立的会话实体 |
| 0015 | utility-model-seam-and-session-titles | 已实现 | `llm-utility` 辅助模型接缝；会话标题由它生成，不回退到主模型 |
| 0016 | agent-team-inbox-wake-and-peer-messages | 已实现 | 团队协作：收件箱唤醒空闲 agent；agent 之间可以互发消息 |
| 0017 | config-is-assembled-at-fold-time | 提议，未实现 | 配置变量在折叠（fold）时展开；敏感值使用专门类型 |
| 0018 | host-contract | 提议 | 宿主契约：单一入口 `atomcode`；host 是只负责装配的薄层 |
| 0019 | contributions-are-declared-on-the-row | 提议 | 贡献点在 row 上声明 |
| 0020 | view-module-rows-can-join-the-scroll-tail | 提案 | `El::Stream{tail}` 让视图行加入滚动尾部 |
| 0021 | front-end-contracts-split-by-layer | 已决定（09-17） | 前端契约按层拆分：句柄协议 vs 宿主控制契约 |
| 0022 | tui-and-agent-in-separate-apps | 已决定 | tui 与 agent 是不同的 App；渲染契约是会话事实流 |
| 0023 | a-session-is-a-realm | 已决定 | 一个会话就是一个 realm |
| 0024 | the-session-log-is-the-authority | 已决定 | 会话日志是权威；恢复等于重放 |
| 0025 | blocks-may-shape-by-terminal-capability | 提议 | `RenderCtx` 携带 `ShapeCaps`，块按终端能力塑形 |
| 0026 | pictures-in-blocks-not-yet | 已决定：不做 | 块内图片暂不做 |
| 0027 | raster-is-a-cell-grid | 提议 | 光栅是字符单元网格，位于视图模块 |
| 0028 | shared-host-schedule-service | accepted（10-25） | 宿主共享的定时服务 crate `atomcode-schedule` |
| 0029 | explicit-task-specification-retention | implemented | 显式保留任务规格，压缩后仍然存在 |
| 0030 | quality-is-independent-of-permissions | implemented MVP（11-09） | 质量检查独立于权限系统 |
| 0031 | cancelled-mcp-calls-require-reconciliation | implemented（11-11） | 已发出但被取消的 MCP 调用使客户端进入不确定态，必须显式重连 |
| 0032 | desktop-turn-leases-belong-to-the-executor | experimental（已移除） | 桌面操作的回合租约归执行者所有 |
| 0032 | origin-downloads-remain-backend-owned | accepted | 浏览器下载仍由后端负责 |
| 0033 | host-owned-ssh-passphrase-loading | implemented for review | SSH 口令留在系统密钥库，由宿主 worker 加载 |

状态统计（按原文归类，近似）：

| 状态 | ADR |
|---|---|
| 已实现或已决定 | 0009、0010、0012–0016、0021–0024、0028–0031、0032-origin、0033 |
| 提案或提议 | 0004–0006、0008、0017–0020、0025、0027 |
| 作废、取代、不做或移除 | 0007、0011、0026、0032-desktop |
| 未标注（早期运行时 ADR，实际已落地） | 0001–0003 |

---

## 3. 逐条摘要

### 3.1 运行时所有权（0001–0003）

**0001 会话切换由 runtime 负责。**
新建会话、恢复会话和 `cd` 都是**可等待的 runtime 事务**：

- 先在后台构建候选 runtime，构建成功后才中断旧 runtime。
- 写入会话目录（catalog）是提交点。
- 驱动方（TUI、daemon）只在事务成功后才更新视图，失败时旧会话保持不变。

这条决策消除了“界面已经切换、后端还在旧会话”的状态分裂。`AGENTS.md` 的生命周期不变量正是基于它。

**0002 动态 MCP 工具目录由 runtime 负责。**

- `prepare` 不等待 MCP 服务器就绪；每个候选 runtime 有自己的工具目录，并原子发布。
- 每个回合开始时取一个**不可变的工具快照**，回合中途不会出现工具增减。
- 就绪状态是电平触发（level-triggered）的；headless 模式显式等待 MCP 就绪后再开始。
- 代价：工具列表变化会让 prompt cache 前缀失效。

**0003 回合执行策略由 runtime 负责。**

- 从最近一条**真实用户消息**中推导出本回合的执行约束，例如用户说“不要编译”。
- 策略作为中间件安装在审批之前。
- worker 子代理继承该策略，explore 子代理不继承。

这把“用户临时口头约束”从 prompt 提示升级为可执行的拦截。WebUI 中的 `policy_intervention` 事件即来源于此。

### 3.2 TUI 渲染模型（0004–0008、0010、0020、0025–0027）

**0004 TUI 流是不可逆的块序列。**
输出由块组成，每块从 Live 状态进入 Settled 状态，且不可逆，由 Rust 借用检查器在类型层面保证。已冻结的内容不能改，但呈现方式（折叠、主题）可以改。这样滚动缓冲区可以安全复用渲染结果。

**0005 回合和步骤是坐标。**
回合和步骤不是包裹子块的容器，而是每个块上的坐标属性。导航、折叠和统计都按坐标查询，避免树形结构带来的重排问题。

**0006 TUI 全屏，而非内联。**
新 TUI 采用 alternate screen 全屏模式，自己管理滚动和布局；旧版内联模式保留为 `--classic`。

**0007 布局是日志化状态（已作废）。**
曾提议把布局变化记录为统一的操作日志。2026-09-17 作废，原因是复杂度高于收益，被 0010 和 0020 的 row 模型替代。

**0008 动画时间注入，不读取。**
渲染函数从不直接读系统时钟，时间通过 `Moment` 参数注入。这样动画和渲染是纯函数，可以做确定性快照测试。`gates/tui-layers.sh` 中的 `os_probes=0` 也体现了同一原则。

**0010 每个面板都是一行。**
设置、MCP、模型等面板统一为 row（`rows.rs`），由同一套列表、导航和编辑框架驱动。

**0020 视图模块的行可以加入滚动尾部。**
用 `El::Stream{tail}` 让面板类视图作为流的尾部出现，与对话流统一滚动。

**0025 块按终端能力塑形（提议）。**
`RenderCtx` 携带 `ShapeCaps`（字形、颜色、宽字符能力），块据此选择呈现方式。

**0026 块内图片暂不做。**
终端图片协议（如 sixel、kitty）的契约还不成熟，决定暂不支持。

**0027 光栅是字符单元网格（提议）。**
如果将来要在终端显示光栅内容，应建模为单元格网格，并放在视图模块中，而不进入块模型。

### 3.3 自我认知（0009）

**0009 自我认知是一扇门，不是一句话。**
不在系统 prompt 中写死“你是 AtomCode，有这些能力……”，而是提供 `describe_self` 工具，按需查询当前版本、可用工具、配置和模式。这样 prompt 更短、可缓存，信息也不会过期。`AGENTS.md` 将其列为当前架构事实。

### 3.4 TUI 替换与分层（0011–0013、0018、0019、0021–0023）

**0011 atomcode-tui 作为 headless 前端（被取代）。**
当时 tui 只有 12,472 行，tuix 有 117,499 行。曾计划让 tui 作为 headless 前端与 tuix 并存，后被 0012 取代。

**0012 atomcode-tui 取代 tuix。**
2026-09-12 决定由新 tui 全面替代 tuix。`docs/tui-replaces-tuix-plan.md` 是执行计划；v5.2.2 将新 TUI 设为默认。

**0013 Agent / Product / Host / UI 四层。**

- **Agent**：kernel、coding 等机制。
- **Product**：AtomCode 产品策略。
- **Host**：装配和宿主环境，包括配置、环境变量、产品目录。
- **UI**：tui、webui、ide 等前端。

依赖只能单向流动。`gates/layers.sh` 是它的执行器。

**0018 宿主契约（提议）。**
单一入口 `atomcode`；host 是只负责装配的薄层，负责读取全部配置和环境变量，库代码不得直接读环境变量。`gates/product-dir.sh` 是相关门禁。

**0019 贡献点声明在 row 上（提议）。**
插件或模块的 UI 贡献（菜单、面板项）以声明的方式挂到 row 上，而不是命令式注册。

**0021 前端契约按层拆分。**
2026-09-17 决定拆成两类契约：

- **句柄协议**：命令回执、回合 id、每个回合恰好一个终结事件。
- **宿主控制契约**：模式切换、Provider 切换、会话切换等。

WebUI 的 `postLiveMessage` 回执就是句柄协议的实现。

**0022 tui 与 agent 是不同的 App。**
渲染契约是**会话事实流**，TUI 只消费事实流。ACP 的 `session/load` 也是同一事实流的投影。因此 TUI、WebUI、IDE、ACP 都是平等的前端。

**0023 一个会话就是一个 realm。**
团队和任务等子结构使用 realm 版本号，保证一致性边界清晰。

### 3.5 会话与 Agent（0014–0016、0024）

**0014 Agent 拥有自己的会话和世界。**
不设独立的“会话实体”。`Agents::create(CreateAgent{…})` 同时创建 agent 和它的会话；会话的生命周期跟随 agent。

**0015 辅助模型接缝与会话标题。**
引入 `llm-utility` 接缝，用于标题生成、摘要等辅助任务的小模型。会话标题由它生成；没有配置辅助模型时**不回退到主模型**，以免增加主模型成本、打乱缓存。

**0016 团队收件箱唤醒与互发消息。**
多 agent 团队中，向空闲 agent 的收件箱插入消息（`InboxInserted`）会唤醒它；agent 之间可以直接发消息。

**0024 会话日志是权威。**
会话内容是 kernel `session` 词汇的**事件日志**，`SessionSnapshot` 只是它的投影；恢复会话等于重放日志。`SessionManager` 存储事件日志。`AGENTS.md:39` 明确：native `SessionManager` 是唯一的会话存储，历史 core JSON 只能通过单向 importer 导入。

### 3.6 配置（0017）

**0017 配置在折叠时组装（提议，未实现）。**
`ConfigTree::from_layers` 在合并各层配置时展开变量（如 `${env:X}`）；敏感值使用专门的类型，避免被打印或序列化。

### 3.7 宿主服务与新能力（0028–0033）

**0028 共享的宿主定时服务。**
2026-10-25 接受。新建 `atomcode-schedule` crate，TUI、daemon 和 WebUI 的自动化任务共用一套调度器，避免各自实现导致重复触发。

**0029 显式保留任务规格。**
用户通过 `/spec` 或 WebUI 固定（pin）的任务规格会在上下文压缩后保留，不会被摘要吞掉。v5.2.6 实现。

**0030 质量检查独立于权限。**
2026-11-09 实现 MVP。`[quality]` 配置段和 `/quality` 命令定义检查项（如 lint、test），以 shell 调用执行；证据保存在 `ProductDirs.user()/quality-evidence`。它与审批或权限系统无关：即使用户开启了自动批准，质量检查照常执行。

**0031 被取消的 MCP 调用需要对账。**
2026-11-11 实现。已经发给 MCP 服务器但在客户端被取消的调用，服务器端可能已经执行。因此客户端被标记为“不确定”，必须显式重连，**不会自动重放**，防止重复执行有副作用的操作。

**0032（desktop）桌面回合租约归执行者所有。**
实验性的 `/computer` 能力（macOS 上的电脑操作）中，桌面控制的租约归执行回合的一方所有。该实验后来被移除。

**0032（origin）浏览器下载仍由后端负责。**
已接受。浏览器 origin 作用域（`integrations/browser-origin-scope`）中的下载继续由后端处理；“事件取消”草案被否决；设置 `acceptDownloads=false`。

**0033 宿主负责加载 SSH 口令。**
实现中，待评审。SSH 私钥口令保存在操作系统密钥库，由宿主拥有的 worker 在私有 PTY 中调用 `ssh-add` 加载，口令永远不经过模型或日志。对应 `docs/git-auth.md`。

---

## 4. ADR 演进关系

```mermaid
flowchart TD
  A1[0001 会话切换事务] --> A24[0024 会话日志权威]
  A2[0002 MCP 工具快照] --> A31[0031 取消调用需对账]
  A3[0003 回合执行策略] --> A30[0030 质量独立于权限]
  A11[0011 tui 作 headless 前端] -. 被取代 .-> A12[0012 tui 取代 tuix]
  A12 --> A13[0013 四层]
  A13 --> A18[0018 宿主契约]
  A13 --> A21[0021 前端契约分层]
  A21 --> A22[0022 tui 与 agent 分 App]
  A22 --> A23[0023 会话即 realm]
  A23 --> A24
  A14[0014 Agent 拥有会话] --> A24
  A4[0004 不可逆块序列] --> A5[0005 坐标]
  A4 --> A20[0020 滚动尾部]
  A7[0007 布局日志 作废] -. 替代 .-> A10[0010 面板即行]
  A10 --> A19[0019 row 上声明贡献]
  A10 --> A20
  A8[0008 时间注入] --> A25[0025 ShapeCaps]
  A25 --> A26[0026 图片不做]
  A26 --> A27[0027 光栅网格]
  A13 --> A28[0028 共享定时服务]
```

时间线：

1. **2026-09 上旬**：运行时所有权（0001–0003）和 TUI 渲染模型（0004–0010）。
2. **09-12 到 09-17**：决定以 tui 取代 tuix（0012），建立四层（0013）和前端契约（0021–0024）。这是 v5.2.0/v5.2.2 架构重写的理论基础。
3. **10 月至 11 月**：宿主服务和新能力（0028–0033），进入稳定化阶段。

---

## 5. `docs/` 顶层文档索引

格式：文件、行数、一句话摘要（根据标题和开头内容归纳）。

### 5.1 架构与目标

| 文件 | 行数 | 摘要 |
|---|---:|---|
| `architecture.md` | 205 | 当前架构总览：crate 划分与主链 |
| `architecture-target.md` | 400 | 目标架构：分层与收口方向的详细版 |
| `target-architecture.md` | 122 | 目标架构与当前收口方向的简版（与上一篇有重叠） |
| `architectural-topology.md` | 46 | ATI：只读的架构证据，以及新文件应放在哪里的建议 |
| `assembly-and-host-plan.md` | 175 | 整体方案：统一装配、宿主收口、贡献可声明（对应 ADR 0018、0019） |
| `plexus-plugin-architecture.md` | 398 | “一切皆插件”：把 deepseek-harness 的 cordis 模式搬到 AtomCode（plexus crate 的来源） |
| `tool-catalog-policy.md` | 269 | 下游产品如何卸载、新增、替换工具 |

### 5.2 迁移、收口与退役

| 文件 | 行数 | 摘要 |
|---|---:|---|
| `coding-runtime-incremental-migration.md` | 1580 | CodingRuntime 渐进迁移设计与第一个切片的实施计划 |
| `coding-runtime-native-migration-design.md` | 1115 | CodingRuntime 原生驱动全量迁移的设计与实施记录 |
| `collapse-dual-engine.md` | 346 | 收掉双引擎，删除手写的调用链 |
| `session-convergence-plan.md` | 800 | Session 与 Conversation 两套概念的收口方案（通向 ADR 0024） |
| `live-transport-convergence-plan.md` | 193 | Live 传输收口：daemon `/live` 成为统一流 |
| `v5.0.0-retire-bridge-core-progress.md` | 126 | v5.0.0 退役 bridge 和 core 的进度与路线图 |
| `kernel-parity-backlog.md` | 83 | Kernel/Capabilities/Coding 相对 cli/tuix 的功能差距清单 |
| `tui-replaces-tuix-plan.md` | 382 | tui 接入 atomcode、替换 tuix 的执行计划（ADR 0012） |
| `compact-native-migration-retrospective.md` | 520 | `/compact` 迁移到 native 的复盘，以及后续命令迁移手册 |
| `compact-durable-checkpoint-design.md` | 156 | `/compact` 持久检查点的修复方案 |

### 5.3 交接记录（handoff）

| 文件 | 行数 | 摘要 |
|---|---:|---|
| `handoff-plexus-line-2026-09-12.md` | 335 | plexus 线的交接（09-12，13 日夜间续写） |
| `handoff-coding-on-harness-2026-09-14.md` | 753 | 把 coding 垫到 harness 上 |
| `handoff-collapse-dual-engine-2026-09-16.md` | 167 | 双引擎收掉、手写链删除后的交接 |
| `handoff-tui-panels-2026-09-18.md` | 132 | tui 面板部分的交接 |
| `handoff-tui-default-2026-09-23.md` | 109 | 新 TUI 成为默认之后一轮修复（09-22 至 23） |

### 5.4 Hooks 与 Webhook

| 文件 | 行数 | 摘要 |
|---|---:|---|
| `hooks.md` | 301 | **当前**的 Hooks 说明：事件、配置、返回协议 |
| `HOOK_DOC_UPDATE_SPEC.md` | 366 | Hook 文档全面梳理的需求 |
| `hook-implementation-summary.md` | 154 | Hook 系统实现总结 |
| `hook-expansion-summary.md` | 306 | Hook 扩展实现总结（历史快照） |
| `pr-hook-test-command.md` | 104 | PR：实现 `hook test <name>` 命令 |
| `hook-architecture.md` / `hook-cli-guide.md` / `hook-timing-complete.md` | 9 / 16 / 8 | 已过时，只剩指向新文档的占位 |
| `webhook-implementation-summary.md` / `async-webhook-summary.md` | 311 / 395 | Webhook 与异步批量发送实现总结（功能后来移除） |
| `webhook-guide.md` / `async-webhook-guide.md` | 41 / 12 | 已移除功能的占位说明 |

### 5.5 MCP

| 文件 | 行数 | 摘要 |
|---|---:|---|
| `mcp.md` | 368 | MCP 集成说明：配置、传输、信任、懒加载 |
| `mcp-panel-design.md` | 191 | `/mcp` 面板设计 |
| `mcp-panel-plan-1-data.md` | 542 | `/mcp` 面板数据层实施计划（1/3） |
| `mcp-panel-plan-2-commands.md` | 903 | 命令层读路径实施计划（2/3） |
| `mcp-panel-plan-2b-act.md` | 535 | 命令层写路径实施计划（2b/3） |
| `mcp-panel-plan-3-panel.md` | 1271 | 面板层实施计划（3/3） |
| `mcp-rmcp-feasibility.md` | 198 | 用官方 rmcp crate 替换自研 MCP 客户端的可行性评估 |

### 5.6 功能说明

| 文件 | 行数 | 摘要 |
|---|---:|---|
| `automation.md` | 77 | 自动化（定时）任务 |
| `automatic-skills.md` | 96 | 静态调试技能自动加载 |
| `skills-discovery.md` | 90 | Skill 目录与加载状态 |
| `memory.md` | 153 | 记忆摘要与按需知识库 |
| `follow-up.md` | 50 | 一次性后续任务（`/live/followup`） |
| `display-history.md` | 55 | 会话历史按需展示（懒加载） |
| `local-session-messaging.md` | 43 | 会话引用 |
| `dirty-worktree.md` | 27 | 任务开始前提醒工作区有未提交改动 |
| `project-setup.md` | 39 | 项目能力检查与可选工具配置 |
| `search-discovery.md` | 72 | 搜索被 ignore 的文件和目录链接 |
| `team-incomplete-work.md` | 9 | 团队协作中的未完成工作 |
| `mixed-models.md` | 141 | 大模型与小模型混合使用（对应 ADR 0015） |
| `mode-models.md` | 53 | Plan 和 Build 模式分别指定模型 |
| `context-window-budget.md` | 67 | 上下文窗口与配置预算 |
| `reasoning-budget.md` | 22 | 连续思考不设时间上限 |
| `reasoning-loop-guard.md` | 45 | 推理复读保护（v5.2.6） |
| `custom-endpoint-guide.md` | 73 | 接入自定义 OpenAI 兼容端点实战 |
| `custom-system-prompts.md` | 38 | 自定义 coding persona |
| `deepseek-messages.md` | 21 | DeepSeek Messages 协议（可选） |
| `grape.md` | 70 | Grape：一次授权，使用原生工具 |
| `git-auth.md` | 75 | 无人值守的 Git 认证（关联 ADR 0033） |
| `powershell.md` | 48 | Windows PowerShell 工具 |
| `dap-debugging.md` | 68 | DAP 调试（最小闭环） |
| `huaweicloud.md` | 66 | 华为云沙箱预览（V1） |
| `ide-language-bridge.md` | 68 | IDE 语言服务桥接（只读试点），见 60-ide-extensions.md |
| `webui-workbench.md` | 111 | WebUI 工作台面板，见 61-webui.md |

### 5.7 TUI、i18n、遥测与工程

| 文件 | 行数 | 摘要 |
|---|---:|---|
| `tui-composability.md` | 866 | TUI 在时间与空间上的可组合性（ADR 0004–0008、0010 的长篇论证） |
| `i18n-style.md` | 242 | i18n 风格指南（文案语气、术语、中英对照） |
| `vscode-i18n-implementation-plan-2026-06-30.md` | 94 | VS Code 扩展 i18n 实施计划 |
| `telemetry.md` | 145 | 遥测：事件、开关、隐私 |
| `package-size.md` | 40 | 可执行文件体积与内嵌 WebUI，见 70-engineering-build-release.md |
| `package-size-parser-research.md` | 16 | tree-sitter 解析器体积归因 |
| `development-verification-notes.md` | 132 | 开发验证的历史依据与实验记录（nextest、HOME 隔离等） |
| `release-v5.0.1-current-branch-change-report.md` | 272 | release/v5.0.1 分支改动与测试报告 |
| `acp-sdk-handler-notes.md` | 34 | ACP SDK handler 和 transport 笔记（06-29） |

---

## 6. 子目录索引

| 子目录 | 内容 |
|---|---|
| `debugging/` | 4 篇：benchmarks、file-index、windows-clipboard-crash、windows-system-proxy |
| `experiments/` | 3 个实验目录（11-15/16）：background-output、qwen-cache（Qwen 前缀缓存命中）、reasoning-effort |
| `lsp/configuration.md` | 209 行：LSP 服务器配置 |
| `mcp/github.md` | 226 行：GitHub MCP 服务器接入示例 |
| `measurements/` | 2 份 2026-11-10 的 JSON 测量数据（包体） |
| `pr-descriptions/` | 2026-04-27 VS Code 扩展的 PR 描述 |
| `security/permission-model.md` | 496 行：权限模型。OpenTMD 的 `internal/permission` 即对齐此文 |
| `testing/` | v5.0.0 验收、v5.0.3 core 退役验收、windows-path-normalization |
| `troubleshooting/` | termux-dns、windows-path-encoding、windows-unicode-paste |
| `adr/` | 见 §2–§4 |
| `plans/` | 见 §7 |
| `superpowers/` | 见 §8 |

---

## 7. `docs/plans/`

- 共 399 个文件，按月分布：

  | 月份 | 2026-07 | 08 | 09 | 10 | 11 |
  |---|---:|---:|---:|---:|---:|
  | 文件数 | 14 | 21 | 15 | 178 | 171 |

- 文件名高频关键词：webui 24、session 23、recovery 18、provider 16、browser 15、tool / model / mcp / goal / computer / background 各 13、review 12、live 12、skill 11、reasoning 9、history 9、tui 8。
- 解读：
  - 10 月和 11 月计划数激增，与 v5.2.x 稳定化阶段一致（恢复、WebUI、Provider、浏览器能力）。
  - 大多是 AI 辅助开发时“先写计划再执行”的产物，粒度细（一个功能或一次修复一份），生命周期短。
  - 按 `AGENTS.md:5` 的说法，它们不构成当前实现的前提。

## 8. `docs/superpowers/`

- `specs/`：34 篇设计规格；`plans/`：36 篇实施计划。时间范围 2026-04-19 到 08-28，另有一份 v5.0.3 测试清单。
- 名称来自 “superpowers” 技能工作流（先 brainstorm 出 spec，再写 plan，再执行）。
- 主题：
  - tuix 保留模式（retained mode）、harness 原则
  - 视觉预处理器、WebUI
  - 缓存友好的压缩、限流暂停
  - acp-agent、todo 面板、审批、request-user-input
  - retire-core A–D 四个阶段
  - 本地定时任务、代码回退（rewind）、OpenRouter
- 它是 2026 年 4–8 月（v4.x 到 v5.0.x）的设计档案。之后的计划转移到 `docs/plans/`。

---

## 9. 文档治理的观察与陷阱

1. **ADR 编号冲突**：两份 0032 并存，说明缺少编号分配机制，例如没有在 PR 中预占编号。
2. **状态字段不统一**：中英文混用（提案、提议、已决定、accepted、implemented、implemented MVP、experimental）。早期 0001–0003 没有状态，难以机器统计。
3. **目标架构有两篇**：`architecture-target.md`（400 行）与 `target-architecture.md`（122 行）内容重叠，应合并或互相引用。
4. **过时文档以占位方式保留**：如 `hook-architecture.md`（9 行）等。好处是链接不断，坏处是搜索噪音大。
5. **过程文档体量巨大**：plans 加 superpowers 约 470 份，远多于 ADR。真正的决策需要从 ADR 和 AGENTS.md 中查找。
6. **ADR 与门禁绑定**：0013 由 `gates/layers.sh` 执行，0008 由 `gates/tui-layers.sh`（`os_probes=0`）执行，0018 由 `gates/product-dir.sh` 执行。这是让决策“活着”的关键做法。
7. **AGENTS.md 作为当前事实的唯一入口**：明确说明历史方案不能作为实现前提，避免 AI 代理读到旧计划后按过时方案实现。

---

## 10. 对 OpenTMD（Go）可借鉴之处

1. **建立 `docs/adr/`**：模板为 `编号-动词短语.md`，包含状态（统一英文枚举 `proposed|accepted|implemented|superseded|rejected`）、背景、决策、后果、取代关系。编号在 PR 中预占，CI 检查编号唯一。
2. **优先记录的候选 ADR**（与 AtomCode 对照）：
   - 会话持久化格式：OpenTMD 目前用 JSON 快照，是否迁移到事件日志（参考 0024）。
   - 回合内工具快照：MCP 工具在回合中途是否允许变化（参考 0002）。
   - 取消的 MCP 调用是否重放（参考 0031，建议不重放）。
   - 质量检查与权限解耦（参考 0030）。
   - 前端契约：`/chat` 回执、`turn_id`、每回合恰好一个终结事件（参考 0021）。
   - 辅助小模型接缝，不回退到主模型（参考 0015），用于 `/compact` 和会话标题。
3. **ADR 绑定门禁**：例如 `internal` 包依赖方向由 `go list` 脚本执行，避免 ADR 变成一纸空文。
4. **`OPENTMD.md` 承担 AGENTS.md 的角色**：只写当前事实和长期约束，明确声明 `docs/` 中的计划和交接不作为实现前提，防止 AI 代理被旧文档误导。
5. **交接文档（handoff）**：大规模重构期间按日期写交接，记录已完成、未完成和下一步，方便多人或多会话协作。
6. **过时文档处理**：保留一个短占位并指向新文档，同时在索引中标注“已过时”，避免搜索命中后被误用。
7. **控制过程文档**：AI 生成的 plan 放到被 gitignore 的目录或会话工作区，只把定稿的设计沉淀为 ADR 和 docs，避免像 AtomCode 那样积累数百份计划。
