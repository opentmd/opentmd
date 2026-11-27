# AtomCode 源码与功能文档

> 基于 AtomCode `5.2.8`（`main` @ `a507ec766`）源码整理。文档以**当前代码**为准，不是规划稿；关键结论都给出 `文件:行号`，可回仓库核对。

AtomCode 是一个 Rust workspace 的终端 AI 编码 agent，核心主张是：**没有特权核心**——模型适配、工具目录、审批策略、agent 循环本身都是挂在同一棵树上的行，换一行就是换能力。

本目录分两轨：**分册**按 crate / 模块逐层展开，**专题**跨 crate 讲契约与不变量。两者重叠处是有意的——分册看清单，专题看取舍。

## 第一轨：分册（按 crate 编号）

| # | 文档 | 覆盖 |
|---|---|---|
| 01 | [总体架构概览](01-overview.md) | 仓库结构、19 个 crate 清单与分层、前端形态 |
| 02 | [内核](02-kernel.md) | `atomcode-kernel` 逐模块 |
| 03 | [插件运行时](03-plexus.md) | `atomcode-plexus` |
| 10 | [能力层总览与工具](10-capabilities-overview-and-tools.md) | `capabilities` 模块地图 + `tools/` |
| 11 | [代码智能与文件索引](11-capabilities-codeintel.md) | codeintel / LSP / DAP / file_index / datalog |
| 12 | [会话存储](12-capabilities-session.md) | `session/` |
| 13 | [压缩、记忆与迁移](13-capabilities-compaction-memory.md) | compaction / memory / migration |
| 14 | [Provider 适配层](14-capabilities-provider.md) | `provider/` |
| 15 | [subagent / team / setup / world](15-capabilities-subagent-team-setup.md) | 委派、团队、初始化、执行世界 |
| 16 | [MCP 客户端](16-capabilities-mcp.md) | `mcp/` |
| 17 | [插件、Skills、Hooks](17-capabilities-plugins-skills-hooks.md) | `plugin/`、`skills/`、`cc_hooks.rs` |
| 20 | [CodingRuntime 生命周期](20-coding-runtime.md) | `atomcode-coding` runtime |
| 21 | [装配与系统提示词](21-coding-assembly-and-prompts.md) | prepare / mount / 行清单 / persona |
| 30 | [TUI 架构](30-tui-architecture.md) | surface / block / el / host / frame |
| 31 | [TUI 模块、面板与斜杠命令](31-tui-modules-and-commands.md) | `modules/`、命令与键位 |
| 40 | [CLI 与 ACP](40-cli-and-acp.md) | `atomcode-cli` 入口、headless、`acp/` |
| 50 | [配置、鉴权与 CodingPlan](50-config-auth.md) | config / auth / codingplan |
| 51 | [辅助 crate](51-auxiliary-crates.md) | i18n / telemetry / updater / schedule / review / tree-host / host-api |
| 60 | [IDE 扩展](60-ide-extensions.md) | VS Code / JetBrains |
| 61 | [WebUI](61-webui.md) | 浏览器工作台 |

## 第二轨：专题（跨 crate 的契约与不变量）

| 文档 | 回答什么 |
|---|---|
| [overview.md](overview.md) | 分层、数据流、术语表：先读这篇建立地图 |
| [kernel.md](kernel.md) | `AgentCommand`/`AgentEvent`/`SessionEvent` 三份契约、工具与 provider trait、回合引擎 |
| [assembly.md](assembly.md) | plexus 装配算法、38 个缝、65 行 base、`agent-loop` 与命令泵（**harness 专题**） |
| [runtime.md](runtime.md) | `CodingRuntime` 单一所有权、两阶段装配、重建语义、fail-closed、goal/loop |
| [capabilities.md](capabilities.md) | 工具目录全景、6 个审批闸的判定顺序、压缩策略、技能与 MCP |
| [session.md](session.md) | 事件日志格式与磁盘布局、压缩/撤销/回退、resume 与租约 |
| [providers.md](providers.md) | 适配器、账号与模型档案、推理强度三层、凭据铁律 |
| [tui.md](tui.md) | 不可逆块、区域布局、面板/命令/键位的行模型、无头驱动整棵 UI |
| [cli.md](cli.md) | 26 个子命令、启动参数、宿主装配与进程副作用 |
| [daemon.md](daemon.md) | 路由表、会话投影、live hub、审批桥（**daemon 专题**） |
| [acp.md](acp.md) | 协议方法 → kernel 命令的映射表、审批与 elicitation |
| [config.md](config.md) | 配置树 vs `config.toml`、`ProductDirs`、谁向模型描述配置 |
| [development.md](development.md) | 构建 profile、门禁脚本、测试约定、`Cargo.lock`、退役四态（**工程/构建专题**） |

> 分册原有 04（harness）、41（daemon）、70（工程/构建）三个编号未单独成册，对应内容即 [assembly.md](assembly.md)、[daemon.md](daemon.md)、[development.md](development.md)；分册中的相关链接已指向这三篇。

## 架构一览

```text
Host      atomcode-cli · atomcode-daemon          (+ config/auth/codingplan/updater/telemetry/schedule/host-api/tree-host)
Product   atomcode-coding                         行清单 · persona · 纪律 · goal/loop · 会话存储行
UI        atomcode-tui                            面板/命令/键位，只经 HostConnection 说话
能力行    atomcode-capabilities · atomcode-review 工具 · 审批闸 · 技能 · MCP · codeintel
机制      atomcode-kernel · atomcode-plexus · atomcode-harness
```

依赖方向单向：机制不认识任何 atomcode crate，能力行只依赖机制，产品不认识前端，UI 只认缝与协议，只有 Host 认识全部四层。这条由 `gates/layers.sh` 用直接依赖断言。

## 三条贯穿全仓的不变量

1. **日志是真相**——模型看到的消息、界面画的内容、落盘的东西、遥测的数据，都从同一份追加式会话事件日志推导；撤销、回退、压缩都是**追加事实**，不重写历史（ADR-0024）。
2. **运行时单一所有者**——`CodingRuntime` 一份持有活 handle、配置、parts、provider、会话绑定、generation、pending request、snapshot broker、controller；重建只走一个 `mount`，失败显式失败，pending 请求 fail-closed。
3. **凭据与产品目录不进配置树**——配置树是可打印的数据；库不写产品目录字面量、不读 `ATOMCODE_HOME`，只收宿主交进来的 `ProductDirs`。

## 最小事实表

| 项 | 值 |
|---|---|
| 版本 / edition | `5.2.8` / 2021 |
| crate 数 | 19（`members = ["crates/*"]`） |
| 默认构建成员 | `atomcode-cli`、`atomcode-daemon`、`atomcode-telemetry` |
| 句柄协议 | `AgentCommand` 14 个变体 / `AgentEvent` 33 个 |
| 会话格式版本 | `SESSION_FORMAT_VERSION = 15` |
| 内置配置行 | base 65 行（INFRA 33 + DEFAULTS 32） |
| 内置 profile | 9 个（oneshot/repl/web/sdk/embed/handle/headless/plan/full） |
| 行目录 | `plugins::catalog()` 注册 91 个 Plugin |
| 缝 | 20 个 Seam + 18 个 Core |
| TUI 斜杠命令 | 61 条可见 + 1 条 hidden（另有动态 agent 命令） |
| CLI 子命令 | 26 个（含 3 个隐藏） |
| daemon 路由 | 公开 3 条 + 受保护 ~97 条（含 schedule / workbench 子 Router） |
| ACP | `agent-client-protocol = "=2.0.0"`，v1 默认、v2 draft opt-in |
| ADR | 34 篇（`docs/adr/`） |

## 阅读路径建议

- **想改 agent 行为**：overview → assembly → runtime → capabilities。
- **想接新模型**：kernel §5 → providers → 分册 14。
- **想加一个工具**：capabilities §1/§2 → assembly §2.4（行怎么挂）。
- **想动前端**：tui / cli / daemon / acp，或分册 30/31/40/60/61。
- **想排查持久化**：session → runtime §6（`session-store` 的 fail-close）。
- **准备提 PR**：development（尤其 §2 编译门为什么是 `check` 而不是 `run`）。

## 文档维护约定

- 所有 `文件:行号` 以本仓库当前状态为准；改代码后请更新受影响的行号，或删掉过期行号而不是留下错误的。
- 与 `AGENTS.md` 冲突时**以代码为准**，先说明差异再修正文档。
- 已知未验证/待确认项集中记录在 [development.md §11](development.md#11-已知未验证待确认项)。
