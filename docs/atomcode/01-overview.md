# AtomCode 总体架构概览

## 概述

AtomCode（源码仓库 `/home/jiahua/Desktop/ETC/atomcode`，本文基于 `main` 分支 `a507ec766`，workspace 版本 **5.2.8**，MIT）是一个用 Rust 编写的开源终端 AI 编码 agent，定位为 Claude Code / Cursor Agent 的开源替代。它可接入任何 OpenAI function-calling 兼容模型（Anthropic、OpenAI、DeepSeek、GLM、Qwen、SiliconFlow、Ollama 等），提供全屏 TUI、headless `-p`、HTTP daemon + WebUI、ACP（Agent Client Protocol）、VS Code / JetBrains 扩展以及手机 App 远程访问（反向 WSS 隧道）等多种前端。

全仓 Rust 代码约 **68 万行**（含测试），19 个 crate，外加 TypeScript WebUI、VS Code 扩展（含 webview-ui）、Kotlin JetBrains 扩展与 VitePress 文档站。README 声称“本项目 100% 由 AI 生成”。

本目录（`docs/atomcode/`）是对该仓库的系统化阅读笔记，供 OpenTMD 借鉴。各篇文档索引见 [README.md](README.md)。

---

## 1. 仓库顶层结构

| 路径 | 内容 |
|---|---|
| `Cargo.toml` | workspace：`members = ["crates/*"]`，`default-members` 仅 cli / daemon / telemetry；release profile `opt-level="z"`、LTO、`codegen-units=1`、`panic="abort"`、strip；dev profile `debug="line-tables-only"`，依赖 `debug=0` |
| `crates/` | 19 个 crate（见 §2） |
| `vendor/crossterm` | 打补丁的 crossterm（`[patch.crates-io]`） |
| `webui/` | 浏览器工作台（TS），被 daemon / `atomcode webui` 内嵌 |
| `extensions/vscode`、`extensions/jetbrains` | IDE 扩展 |
| `site/` | 文档站（中英双语） |
| `docs/` | 设计文档、34 篇 ADR、plans（约 400 篇）、superpowers specs/plans |
| `evals/` | 模型评测（deepseek-v4-flash、design-convergence 等） |
| `gates/` | 合入门禁脚本（`compile.sh`、`product-dir.sh` 等） |
| `scripts/` | 构建、发布、安装脚本 |
| `packages/` | npm、Homebrew 分发包 |
| `integrations/browser-origin-scope` | 浏览器来源作用域集成 |
| `AGENTS.md` | 面向 AI 开发者的全局约束（架构事实、生命周期不变量、验证门） |
| `CONTEXT.md` | 运行时 / 多视图同步的领域术语表 |
| `latest.json` | 自更新清单 |

---

## 2. Crate 清单与规模

| Crate | 层 | Rust 行数 | 职责 | 详细文档 |
|---|---|---:|---|---|
| `atomcode-kernel` | L0 | 32.9K | 中立 agent 循环：`Agent`、`AgentCommand`/`AgentEvent`、message、provider/tool trait、middleware、hook、request | [02](02-kernel.md) |
| `atomcode-plexus` | L0 | 3.2K | “一切皆插件”运行时（cordis 的 Rust 版）：服务容器、类型化事件、可逆副作用、配置树挂载 | [03](03-plexus.md) |
| `atomcode-harness` | L1.5 | 45.5K | 在 plexus 上把 coding agent 重组为插件树——每个部件都是一行配置 | [assembly](assembly.md) |
| `atomcode-capabilities` | L1 | 172.5K | provider、工具、codeintel、MCP、skills、plugin、memory、session、compaction、subagent 等 | [10](10-capabilities-overview-and-tools.md)–[17](17-capabilities-plugins-skills-hooks.md) |
| `atomcode-coding` | L2 | 111.4K | coding 特化：`CodingRuntime` 生命周期所有者 + 能力装配 + 提示词 | [20](20-coding-runtime.md)、[21](21-coding-assembly-and-prompts.md) |
| `atomcode-review` | L2 | 7.9K | 只读代码审查 agent，输出结构化 findings（47 条规则） | [51](51-auxiliary-crates.md) |
| `atomcode-tui` | L3 | 143.9K | 由 harness 插件行组装的全屏终端 UI | [30](30-tui-architecture.md)、[31](31-tui-modules-and-commands.md) |
| `atomcode-cli` | L3 | 62.7K | 二进制入口、参数解析、headless、ACP | [40](40-cli-and-acp.md) |
| `atomcode-daemon` | L3 | 40.2K | HTTP/SSE/WebSocket、live hub、WebUI 后端、历史 core JSON 单向 importer | [daemon](daemon.md) |
| `atomcode-host-api` | 契约 | 2.6K | 前端对 agent 宿主的控制契约（ADR 0021 §2） | [51](51-auxiliary-crates.md) |
| `atomcode-tree-host` | 宿主 | 0.7K | 在 plexus App 上实现 host-api 契约 | [51](51-auxiliary-crates.md) |
| `atomcode-config` | leaf | 18.0K | 磁盘/TOML 配置系统、产品目录名（`distribution.rs`） | [50](50-config-auth.md) |
| `atomcode-auth` | leaf | 6.0K | OAuth、OS 凭据、网关请求签名 | [50](50-config-auth.md) |
| `atomcode-codingplan` | leaf | 6.0K | AtomGit CodingPlan 网关（claim/status/usage/setup） | [50](50-config-auth.md) |
| `atomcode-codingplan-crypto` | stub | 26 | 闭源签名实现的开源占位，官方构建时 overlay | [50](50-config-auth.md) |
| `atomcode-i18n` | leaf | 14.4K | 所有面向人的句子（中英），单一语言开关 | [51](51-auxiliary-crates.md) |
| `atomcode-telemetry` | service | 5.2K | 匿名遥测事件、wire golden | [51](51-auxiliary-crates.md) |
| `atomcode-updater` | service | 2.7K | 自更新：check/download/verify/self-replace/re-exec | [51](51-auxiliary-crates.md) |
| `atomcode-schedule` | service | 3.5K | 共享宿主调度服务（ADR 0028） | [51](51-auxiliary-crates.md) |

---

## 3. 依赖图（来自各 crate `Cargo.toml`）

```mermaid
graph TD
  cli[atomcode-cli] --> tui[atomcode-tui]
  cli --> daemon[atomcode-daemon]
  cli --> coding[atomcode-coding]
  cli --> review[atomcode-review]
  cli --> updater[atomcode-updater]
  tui --> treehost[atomcode-tree-host]
  tui --> harness[atomcode-harness]
  tui --> hostapi[atomcode-host-api]
  tui --> caps[atomcode-capabilities]
  treehost --> harness
  treehost --> hostapi
  daemon --> coding
  daemon --> codingplan[atomcode-codingplan]
  coding --> harness
  coding --> caps
  coding --> review
  coding --> schedule[atomcode-schedule]
  review --> caps
  harness --> caps
  harness --> plexus[atomcode-plexus]
  caps --> kernel[atomcode-kernel]
  caps --> auth[atomcode-auth]
  caps --> config[atomcode-config]
  harness --> kernel
  hostapi --> kernel
  auth --> config
  auth --> crypto[atomcode-codingplan-crypto]
  codingplan --> auth
  config --> i18n[atomcode-i18n]
  schedule --> config
  updater --> config
```

硬性方向约束（`AGENTS.md`、`docs/architecture.md`）：

- `kernel` 零 atomcode 依赖，不含 coding 产品语义、具体 provider/工具/UI；
- `capabilities` 只依赖 kernel + 叶子 crate，**禁止**反向依赖 coding / 前端；
- `coding` 组装 kernel + capabilities + harness，拥有 coding 生命周期；
- 前端（cli/tui/daemon/ACP）只通过 `CodingRuntimeHandle` / `DriverCommand` 驱动；
- 已退役的 `atomcode-core` / `atomcode-bridge` / v1 engine 不得以任何 facade 回流。

---

## 4. 主调用链

```text
CLI / TUI / daemon / background / ACP
                │   DriverCommand（submit/steer/cancel/approval/compact/
                │   provider reload/session/cd/goal/loop/shutdown）
                ▼
      CodingRuntimeHandle ──► CodingRuntime（唯一 runtime owner）
                │   parts::prepare 构建能力图
                │   runtime::mount 挂成 plexus 行清单（on_harness + host_rows）
                ▼
        atomcode-harness 插件树（plexus App）
                │
                ▼
        atomcode-kernel Agent（模型循环 / 工具调用 / 中间件 / hooks）
                │
                ▼
     capabilities：provider · tools · MCP · skills · session-store · compaction
```

一次回合的典型过程：前端发 `DriverCommand::Submit` → runtime 校验 generation，取 Turn Tool Snapshot → kernel 构建请求（系统提示由各行登记的片段拼装：persona、项目指令、skills、memory、self-knowledge…）→ provider 流式返回 → 工具调用经中间件（审批、权限、loop guard、JSON 修复）执行 → 结果回填并循环 → 回合终态 `LifecycleHooks::turn_complete` → `session-store` 行把事实逐条同步追加到 `<id>.events` → `CodingRuntimeEvent` 投影给各前端（TUI 块序列、daemon SSE/WS、ACP 通知）。

---

## 5. 核心设计原则（跨文档摘要）

1. **单一状态所有权**：`CodingRuntime` 独占 live `AgentHandle`、config、parts、provider、session binding、generation、pending request、snapshot broker、controller。前端只是 Live View。
2. **一切皆行（row）**：coding agent 由 plexus 配置树中的“行”组成（`session-store`、`model`、`skills-host`、`mcp-host`、`tool-web-keyed`、`architecture-topology`…），可 `swap`/`disable`；装配只有一套（`prepare` + `mount`），禁止第二套装配或引擎开关。
3. **会话日志即权威**（ADR 0024）：`<id>.events`（头行 + `{seq, at, event}`，流式片段不落盘）+ `<id>.index`（提交点），旁挂 `.ui/.rewind/.rewind.txn/.todos`；resume = 重放日志；undo/rewind/压缩都是**追加事实**，不重写日志；首次写失败即 fail-close。
4. **显式终态与 fail-closed**：每个被接受的操作都有 success/error/cancel/replace/shutdown 终态；cancel/reload/切会话/关机时挂起审批一律拒绝；旧 generation 的迟到事件不得污染新 runtime。
5. **自我认知是一扇门**（ADR 0009）：`describe_self` 的每句话由实现该能力的行登记；工具自己的 `description()` 不重复写入。
6. **凭据不入配置树**：配置树可打印（`dump_runtime`），凭据由宿主注册持凭据的插件实例后 `swap`。
7. **产品目录由宿主注入**：库代码不写 `.atomcode` 字面量、不读 `ATOMCODE_HOME`，只收 `ProductDirs`；名字只在 `atomcode-config/src/distribution.rs` 写一次，`gates/product-dir.sh` 基线为 0。
8. **工具失败即观察**：工具错误作为 observation 回给模型，绝不 panic。
9. **技术栈无关**：通过 `package.json`/`Cargo.toml`/`pyproject.toml`/`pom.xml` 等探测项目类型。

---

## 6. 领域术语（`CONTEXT.md`）

| 术语 | 含义 | 避免使用 |
|---|---|---|
| Coding Runtime | 活动 coding 会话的唯一执行所有者 | live runtime / secondary runtime |
| Live View | 观察同一 runtime 并可提交控制请求的参与者（终端、浏览器、手机） | live session |
| Live View Hub | runtime 与多个 Live View 间的进程内多路复用边界，只负责分发、短期回放、控制路由 | conversation owner |
| Runtime Binding | Hub 与确定的 generation/session/cwd 的唯一关联 | implicit reuse |
| Session Transition | runtime 原子提交 session id、cwd、generation、catalog 可见性的可等待替换操作 | fire-and-forget |
| MCP Scope | 某 generation 按 cwd、MCP 配置、项目信任持有的外部能力集合，代际隔离 | global registry |
| Tool Catalog / Revision | 当前可发布工具全集（整表原子替换）及其单调版本 | incrementally mutated map |
| Turn Tool Snapshot | 回合开始时捕获的不可变工具集合，整回合使用同一份 | mid-turn refresh |
| MCP Readiness | MCP 连接/发现/发布状态，level-triggered；headless 可设首回合等待上限 | runtime phase |
| View Projection | 终态后派生的展示状态，非第二 owner | optimistic projection |
| Committed Snapshot | 明确生命周期边界产生的可恢复完整状态 | transcript |
| Replay Window | 未被快照覆盖的当前回合事件，供晚加入的 View 衔接 | event-sourced session |
| Pending Interaction | 带相关 ID、必须被回答或显式终止的审批/结构化输入请求 | global approval slot |

---

## 7. 产品功能面（README 摘要）

- **Agent 循环**：自主多步执行、验证提醒、动态步数预算（随编辑文件数放宽并封顶）、循环检测、三层 JSON 修复、turn 级 datalog。
- **模式**：`/plan` 只读 ↔ `/build`；`/quality on` 质量策略（交付前跑配置的检查，独立于审批）；`/goal` 目标循环；`/loop 5m <任务>` 定时循环；`task`/`team` 子 agent 与团队；`/review [staged|<base>]`；`/bg` 后台会话。
- **内置工具**：`read_file`、`write_file`、`edit_file`、`search_replace`、`bash`、`grep`、`glob`、`list_directory`、`change_dir`、`web_search`、`web_fetch`；代码图谱 `list_symbols`、`read_symbol`、`find_references`、`trace_callers`、`trace_callees`、`trace_chain`、`file_deps`、`blast_radius`；`auto_fix`、`use_skill`；可选 `repo_architecture`（ATI，`[coding] architecture_topology = true`）。
- **会话**：持久化、`--continue/-c`、`/resume`；AtomGit OAuth `/login`、SSO；headless `-p`（需确认的 bash 自动批准，其余拒绝）；daemon HTTP API。
- **TUI**：流式 Markdown + 语法高亮、多行输入、原生终端通知、鼠标选择复制、bracketed paste 折叠、文件附加、skills 即斜杠命令。
- **WebUI**：`/webui` 或 `atomcode webui`，默认 127.0.0.1，`/webui lan` 局域网，端口顺延最多 100 次。
- **App 远程**：`/app` 打印二维码，GitCode App 经公网中继反向 WSS 隧道双向同步。
- **安全**：破坏性命令检测、按路径分层确认、敏感文件保护、shell 文件命令继承路径审批、会话级授权、源码删除必确认、`/undo` 文件快照回滚。
- **项目指令**：`.atomcode.md` 优先，兼容 `AGENTS.md`；`/init` 生成/完善，可配 `init_prompt_file`。
- **隐私**：匿名遥测默认开启，可关闭。

---

## 8. 开发与验证约束（`AGENTS.md` 摘要）

- 合入前必须 `bash gates/compile.sh`（`cargo check --workspace --all-targets` + feature 门控测试编译）。
- 测试使用 `cargo nextest run -p <crate>`，不随手 `--workspace`；doctest 用 `cargo test --doc -p`。
- 有超时/重试的新 async 测试用 `#[tokio::test(flavor = "current_thread", start_paused = true)]`。
- 交付前 `cargo fmt --all -- --check` 必须为 0，纯格式改动单独提交。
- `Cargo.lock` 中 `hkdf`/`hmac`/`zeroize_derive` 必须为 0（防止私有 crypto overlay 污染）。
- 涉及 runtime 生命周期/协议/持久化/安全边界的修改，事先记录 branch/SHA、搜索生产与消费方、看近期 git 历史、写明 owner 与失败语义。
- 兼容面退役采用四态判定：逻辑已实现 → 消费者已切换 → legacy fallback 仍保留 → 接口面已退役；只有第 4 态可称“已退役”。

详见 [development.md](development.md)。

---

## 9. 对 OpenTMD 的总体启示

| AtomCode 做法 | OpenTMD 现状（Go） | 建议 |
|---|---|---|
| 单一 `CodingRuntime` owner + `DriverCommand`，三前端共享 | `Agent.ChatWithStatus` 为单入口 | 保持；为 cancel/reload/切会话补齐显式终态与 generation 隔离 |
| 会话 = append-only 事件日志，undo/compact 都是追加事实 | session JSON 整体持久化 | 中期可迁移到 JSONL 事件日志 + 索引提交点，降低写坏风险 |
| 一切皆行（plexus 配置树，swap/disable） | 模块直接组合 | 先为工具注册与提示词片段引入“登记”机制，避免集中式 prompt 拼装 |
| Turn Tool Snapshot / Tool Catalog Revision | MCP 工具动态注册 | 回合内固定工具快照，避免 MCP 中途变化 |
| `describe_self` 由行登记 | 系统提示集中在 `prompt.go` | 让各模块自报能力描述 |
| 凭据不入配置树、产品目录由宿主注入 | `~/.opentmd` 由 `config.Ensure()` 创建 | 库内避免硬编码目录，便于测试与 white-label |
| 门禁脚本 `gates/*` | CI 有 build/test/lint | 可加“禁止硬编码目录”等 grep 门 |

各子系统更具体的借鉴点见各篇文档末尾的“对 OpenTMD 可借鉴之处”小节。
