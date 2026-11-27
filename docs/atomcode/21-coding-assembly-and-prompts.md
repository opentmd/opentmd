# atomcode-coding：装配（prepare / mount / 行清单）与系统提示词

## 概述

本文是 `20-coding-runtime.md` 的姊妹篇，讲 `crates/atomcode-coding` 如何把一份 `CodingAgentConfig` + `PrepareOptions` 变成一棵挂载好的 harness 行树（plexus `App`），以及这棵树如何拼出发给模型的系统提示词。核心文件：

- `src/parts.rs`（4 066 行）：第一阶段 `prepare` → `CodingParts`（工具、技能、MCP、会话绑定、授权存储等**会话级状态**）。
- `src/runtime.rs` 装配接线（12 223–12 800 一带）：`harness_host_state` / `mount` / `tree_inputs` / `harness_option_rows` / `assemble_runtime_resources`。
- `src/on_harness.rs`（3 471 行）：`CODING_DEFAULTS` / `CODING_ROWS` 行清单、`config_rows` / `model_rows` 配置折叠、`ProviderSlots`、`HostState`、`compose_hosted` / `mount_hosted` / `check_hosted`、`CodingPersonaPlugin` 等。
- `src/host_rows.rs`（5 006 行）：“运行时已经拥有其实质”的行（`session-native`、`kernel-hooks`、`modes-host`、`mcp-host`、`compaction-coding`……）。
- `src/persona.rs`（2 456 行）：`ProductIdentity`、人设文本。
- `src/config.rs`（2 197 行）：`CodingAgentConfig`、`CodingRuntimeConfig`、环境变量解析、`describe_config_file`。
- harness `src/seams.rs` 516–580：`PromptRegistry`（提示词片段注册表）。

设计主线：**装配只有一条路**（旧 `assemble.rs` / `parts::assemble` / `build_coding_agent` 已删）；**能力 = 行**（plexus 插件实例 + TOML config），产品差异用分层 `Layer`（insert / patch / swap / remove / disable）表达；**系统提示词 = 行贡献的带 rank 片段**，行卸载即片段消失；**日期等易变信息不进系统提示词**以保住前缀缓存。

---

## 1. 职责与定位

| 层次 | 负责 | 不负责 |
|---|---|---|
| `prepare`（parts.rs） | 解析会话（fresh/resume/外部快照/无）、取租约、构建工具注册表、技能、MCP 后台连接、项目指令钩子、授权/模式原子、子 agent provider 槽 | provider、agent、行树 |
| `mount`（runtime.rs → on_harness） | 把 `CodingParts` 的状态交给行（`HostState`），叠层、启动 `App`，拿 `AgentHandle` | 生命周期（归 runtime owner） |
| 行清单（on_harness / host_rows / policy_rows / review_rows） | 每个能力一个行，带 config、提示词片段、self_knowledge 描述 | 跨行协调（由 seams 承担） |
| persona（persona.rs + `CodingPersonaPlugin`） | 身份 + 通用规则文本，rank 0 | 工具指引（各工具行自带） |

两阶段的理由（parts.rs 模块文档）：会话 id 只有一个 owner；状态句柄（授权、模式、tool switches）外露在 `CodingParts` 上，使**重建 agent 时授权不丢**；配置不膨胀（运行时状态不塞进 config）。

---

## 2. 依赖图位置

```
CodingAgentConfig ──(config.rs: CodingRuntimeConfig::from_config / agent_config)
        │
PrepareOptions ──► parts::prepare ──► CodingParts
                                          │
CodingProviderFactory::build ──► Arc<dyn LlmProvider>
                                          │
runtime::harness_host_state(parts, cfg) ──► HostState
runtime::tree_inputs(cfg, opts, parts) ──► extra layers (Vec<Layer>)
                                          ▼
on_harness::mount_hosted(provider, HostState, extra) 
   = compose_hosted → plexus App::new(registry, layers) → App::start → AgentHandleSvc
```

harness 提供 `bundle::INFRA`、`catalog()`（全部通用行插件）、seams（`LlmSvc`、`PromptRegistry`、`Modes`、`SessionPersistence`…）。coding 只**增删改**行，不改 harness。

---

## 3. 目录 / 模块地图

| 模块 | 行数 | 作用 |
|---|---:|---|
| `lib.rs` | 159 | 模块声明与 re-export；`#[ctor] isolate_home()`（测试） |
| `runtime.rs` | 26 089 | 生命周期 + 装配接线（见 20 篇） |
| `parts.rs` | 4 066 | `PrepareOptions`、`SessionMode`、`SubagentPolicy`、`HostPlugins`、`SessionBinding`、`CodingParts`、`prepare`、`publish_staged_session`、`inherit_runtime_continuity` |
| `on_harness.rs` | 3 471 | 行清单、配置折叠、provider 槽、`HostState`、compose/mount/check、产品插件（VerifyCadence、ExecutionPolicy、SkillCatalog、SkillFirst、Datalog、CcHooks、CodingPersona、ChatOptions） |
| `host_rows.rs` | 5 006 | 运行时状态行：`session-native`、`kernel-hooks`、`modes-host`、`grants-host`、`tools-host`、`plan-mode-live`、`skills-host`、`config-file`、`host-tools`、`kernel-middleware`、`cc-hooks-host`、`session-context`、`mcp-telemetry`、`mcp-host`、`rate-limit-coding`、`native-compaction-checkpoint`、`compaction-coding`、`capability-commands`、`init`、`worklog` |
| `host.rs` | 169 | 外部宿主写自己行所用的类型；`PromptOverrides{replace, append}`；`PersonaConfig` |
| `persona.rs` | 2 456 | `ProductIdentity`、`coding_persona_rows`、`coding_persona_gated`、各段常量 |
| `config.rs` | 2 197 | 配置结构、默认值、环境变量、`describe_config_file`、`apply_provider_config` |
| `provider_factory.rs` | 1 112 | `CodingProviderFactory`、`default_max_tokens`、子 agent tier 解析/安装 |
| `subagent_tiers.rs` / `mode_models.rs` | 小 | 统一模型目录中 fast/capable 层与模式偏好解析 |
| `policy_rows.rs` | 小 | 产品自己的安全闸行（凭据 shell、写审批、工作区 bash、git index 等） |
| `review_rows.rs` | 116 测试对应 | review 特化作为两行 |
| `session_store.rs` | 474 | `session-store` 行（事件日志写入者） |
| `quality.rs` | — | opt-in quality 行（ADR 0030） |
| `todo.rs` | 2 296 | `TodoHook`（eager/提醒） |
| `telemetry.rs` | 1 603 | 遥测重入 |
| `discipline/verify.rs` | 1 149 | 编辑后验证纪律（verify-cadence 行） |
| `mcp_tool_search.rs` / `mcp_instructions.rs` | 1 189 / 小 | MCP 工具按需检索、MCP 服务器指令进提示词 |
| `tool_intent.rs` | 小 | 每次工具调用一句“目的”说明（rank 45 片段） |
| `context_maintenance.rs` | 小 | 下一请求前有界清理工具结果 |
| `skill_first.rs` | 小 | 开场回合强制先查技能的提醒 |
| `execution_policy.rs` | 644 | 每回合执行约束（ADR 0003） |
| `session_title.rs` / `next_prompt_suggestion.rs` / `recap.rs` | — | 命名、下一句预测、回顾 |
| `front_end.rs` / `display_images.rs` | — | 前端事件 feed 行、UI 图片附件关联 |
| `team/`、`team_progress.rs` | — | team 运行管理、`team-progress` 行 |
| `init_prompt.rs` | — | `/init` 提示词 |
| `plan_mode.rs` | — | plan 模式只读 |
| `git_index_policy.rs` | — | 宽泛 staging 审批 |
| `examples/dump_persona.rs` | — | 打印人设文本（调试） |
| `examples/run_task.rs` | — | 单任务示例驱动 |

---

## 4. 第一阶段：prepare

### 4.1 PrepareOptions（parts.rs 95）

```rust
pub struct PrepareOptions {
    pub prompt_overrides: PromptOverrides,       // replace / append 人设
    pub session: SessionMode,                    // Fresh | Resume(id) | ExternalSnapshot | Disabled
    pub tools: bool,                             // 默认 true
    pub skill_dirs: Option<Vec<PathBuf>>,        // 显式覆盖
    pub plugin_skill_dirs: Vec<TemplateDirectory>,
    pub mcp: bool, pub mcp_paused: bool,
    pub extra_mcp_servers: Vec<McpServerConfig>,
    pub mcp_user_config / mcp_tokens: Option<Arc<dyn DocumentStore>>,
    pub external_subagents: Vec<ExternalSubagentProfile>,
    pub memory: bool, pub web: bool, pub review: bool,
    pub subagents: SubagentPolicy,               // 默认 Disabled
    pub request_user_input: bool,
    pub rate_limit_source: Option<Arc<dyn RateLimitWindowSource>>,
    pub front_end: Option<Arc<FrontEnd>>,
    pub review_delegate: Option<Arc<dyn ReviewDelegate>>,
    pub host_plugins: HostPlugins,               // 宿主自带行与层
    pub identity: ProductIdentity,               // 默认 ("AtomCode", "AtomGit")
    ...
}
```

`HostPlugins`：`with_plugin(Arc<dyn Plugin>)` 注册插件实例、`with_layer(Layer)` 追加层；宿主层**最后叠**，可覆盖产品默认；每次重建（`/model` 之外的 reprepare）都重新带上。`prepare_from_config`（439）是从配置文件一步得到 options+parts 的便捷入口。

### 4.2 prepare 步骤（parts.rs 813–1487）

```
cc_hooks：加载 Claude-Code 兼容 hooks；require_approval_hook
tools 注册表：
   vision 描述、request_user_input、todo、subagents(task/team)、external subagents、
   atomgit（feature）、grape（feature）、web（web_search/web_fetch）、review(code_review)
team_manager（TeamRunManager）
session_context_hook：项目指令（OPENTMD.md 同角色的项目文件）           [startup "instructions"]
skills：解析技能目录（resolve_skill_dirs_from：显式覆盖优先、extra_dirs 支持 ~、去重），
        render_catalog_prioritizing 渲染技能目录                       [startup "skills"]
MCP：后台连接，不 await；连接结果 fan-out 给 mcp-host 与 telemetry
会话绑定 SessionBinding{id, manager, lease, resume, pending_resume_prompt, staged_fresh} [startup "session"]
   Fresh：ensure_project_marker；header 带 context 块；staged，挂载成功后才 publish
   Resume(id)：冷取租约时 recover_interrupted_turn；open_for_resume_noting；版本不符直接失败
   ExternalSnapshot：由宿主提供快照（无存储）
   Disabled：无会话（sessionless，树自己生成 id）
```

每阶段写入 `StartupTimings`（`tools / instructions / skills / session`），mount 再补 `compose / app_start`。

### 4.3 CodingParts（parts.rs 649）

会话级、跨重建存活的状态集合：`quality`、`startup_warnings`、`session_context_hook`、`registry`（工具注册表）、`mcp_*`（registry、发布、遥测）、`approval`、`tool_switches`、`runtime_commands`、`snapshot_hook`、`skill_registry`、`session: Option<SessionBinding>`、`shared_cwd`、`plan_mode / bypass_mode / accept_edits`（原子）、`turn_execution_policy`、各类 grants（always-allow、git index、写审批、凭据 shell…）、review/subagent provider 槽、`side_provider`、`team_manager`、`subagent_knobs`、`cc_external_hooks`、`rate_limit_source`。

- `publish_staged_session`（1668）：调用 `create_event_session`，**新会话的持久化提交点**。
- `inherit_runtime_continuity`（1698）：reprepare 时从旧 parts 继承 quality、模式原子、approval、全部 grants；fresh/resume 只复制模式标志。
- `adopt_tool_switches`：MCP 开关等用户在 UI 上切换的工具开关跨重建保留。

---

## 5. 第二阶段：mount

### 5.1 runtime 侧接线

```rust
// runtime.rs 12497 (概略)
fn mount(cfg, opts, parts, provider, ...) -> Result<Mounted, String> {
    wire_side_providers(parts, cfg, provider);       // review/subagent/side provider 槽
    let host = harness_host_state(parts, cfg, opts); // 12223
    let extra = tree_inputs(cfg, opts, parts);       // 12560
    on_harness::mount_hosted(provider, host, extra)
}
```

**`harness_host_state`（12223）** 把 `CodingParts` 映射成 `HostState`：

- `HostHooks`（kernel 生命周期钩子）：`status-reminder`（**日期的唯一来源**，以 `<system-reminder>` 形式随用户消息走，保护前缀缓存）、`native-snapshot`（快照写入）、`telemetry`、`todo-eager`、`todo`。
- `HostMiddleware`：`tool-telemetry`、`permission-rules`（`PermissionRuleGate`，JSON 权限规则）、`git-push-label`。
- 其余字段直接搬运（见 5.3）。

**`tree_inputs`（12560）** 产生的 extra layers，按顺序：

1. `config_rows(cfg)`（配置折叠，见 §6）
2. `review-handoff` 行
3. `patch persona-atomcode {model, product, provider, system_prompt, prompt_overrides}`
4. `host_plugins.layers`（宿主层）
5. `!opts.tools` 时 `patch "tools" {exclude: ["*"]}`

**`harness_option_rows`（12722）** 把 `PrepareOptions` 开关落成行：

| 条件 | 行操作 |
|---|---|
| `!tools` | 禁用 `memory`、`skills`、`skill-catalog-inline`、`skill-first` |
| `!tools ‖ !web` | 禁用 `tool-web` |
| 总是 | 禁用 `tool-code-review`、`recall`、`tool-ask`（由 runtime 自带 `code_review` / recall / `request_user_input` 工具经 `host-tools` 替代） |
| 无 subagent knobs | 禁用 `subagent-in-process`、`team-in-process` |
| `!todo` | 禁用 `tool-todo` |
| 总是 | patch `memory{project_root, inject}`、`tool-output-artifact{dir, threshold_bytes}`、`subagent-in-process{max_concurrent, max_rounds}`、`team-in-process{project_root, max_members, max_rounds, headless_wait}`、`agent-loop{working_dir, undo_cancelled = !keep_interrupted_context, stream_idle_ms, stream_first_content_ms, max_rounds = RUNAWAY_FUSE_ROUNDS}` |

> 陷阱：`Op::Patch` 是**整块替换** config。`agent-loop` patch 必须显式带 `max_rounds`，否则回落 serde 默认 100（见 20 篇 §12.5，`gate_order.rs::the_runaway_fuse_is_the_products_number`）。

### 5.2 compose_hosted：层顺序

```
① bundle::INFRA                       harness 基础设施（agent-loop、llm、session…）
② CODING_DEFAULTS                     产品默认行（TOML，见 §5.4）
③ scoped                              product-dirs patch；models 启用；fs 边界；agent-loop；
                                      swap llm → llm-injected（provider 由宿主注入）
④ coding_overlay_for(CODING_ROWS)     产品覆盖行（模板替换 {artifacts} 等，见 §5.5）
⑤ hosted                              运行时状态行（见 §5.3）
⑥ host.rows                           HostState 自带行（hooks.rows、middleware.rows…）
⑦ extra_layers                        tree_inputs 的输出（config_rows、persona patch、宿主层…）
```

后叠者胜。`base_layer()`（on_harness 481）= INFRA + CODING_DEFAULTS + `persona-coding`，供外部宿主（`external_assembly.rs`）复用；`headless_patch()`（504）给无人值守场景。

registry = harness `catalog()` + `InjectProvider` + `QualityPlugin` + `SessionStorePlugin` + `SessionNativePlugin` + `WorklogPlugin` + `InitPlugin` + `ToolsHostPlugin` + `KernelHooksPlugin` + 其余 host_rows 插件 + 产品插件 + 宿主 `HostPlugins`。外部宿主不能占用 coding 的行名（`a_row_that_takes_one_of_codings_names_is_refused_with_a_reason`）。

**fs 边界（scoped 层）**：
- `Presence`（on_harness 41）：`Attended`（有人在场，不围文件系统，越界由审批询问）/ `Headless`（围到 `working_dir`）。
- linked git worktree：只围**写**（`writes_only`），允许写系统 temp，读不限（`mount_wiring.rs::a_checkout_bounds_the_write_and_leaves_the_read_alone`）。
- 技能目录总是可读。

**`mount_hosted`（1789）**：compose → `App::new` → `start`（记录 `compose`/`app_start` 计时）→ 取 `AgentHandleSvc`（`ui-handle` 行交出 `AgentHandle`）。**`check_hosted`（1836）**：用 `signed_out_provider` 只做组合校验，不启动 —— 无 provider 启动时也能尽早暴露宿主行错误。

### 5.3 hosted 层：HostState → 行

`HostState`（on_harness 1623）字段与对应行：

| HostState 字段 | 行 | 说明 |
|---|---|---|
| `session` (`SessionSeed`) | swap `session`→`session-native`；有存储时 swap `persistence`→`session-store` | id 来自 runtime 绑定；从事件日志重放（ADR 0024） |
| `hooks: HostHooks` | `kernel-hooks` | kernel `LifecycleHooks` 在 harness 时刻运行（见下表） |
| `middleware` | `kernel-middleware` | 工具中间件链 |
| `modes` | `plan-mode-live` + `modes-host` + `grants-host` | 三个原子 + 授权存储 |
| `cc_hooks` | `cc-hooks-host` | Claude-Code 兼容 hooks |
| `session_context` | `session-context`（替换 `project-instructions`） | 项目指令片段 rank 1 |
| `tools` | `host-tools` | `schedule_wakeup`、`request_user_input`、`task`、`team`、`code_review` 等，附带对应提示词片段 |
| `skills: LoadedSkills` | `skills-host` | |
| `tool_switches` / `tool_catalog_slot` | `tools-host` | |
| `runtime_commands` | `capability-commands` | `/goal` 等由行注册（ADR 0021） |
| — | `worklog`、`init` | |
| `mcp` / `mcp_telemetry` | `mcp-host` / `mcp-telemetry` | 后台连接结果发布 |
| `delegated_llm` | `llm-delegated-host` | 子 agent provider |
| `team_events` | `team-progress` | |
| `compaction_checkpoint` / `summary_provider` | `native-compaction-checkpoint` / `compaction-coding` | 压缩事实写日志 |
| `config_file` + `identity` | `config-file` | 自我描述 config.toml（self_knowledge） |
| `web_search_api_key` | `tool-web-keyed` | 凭据走插件实例，不进 config |
| `front_end` | `front-end-feed` | |
| `datalog` | `datalog` | |
| `rate_limit_source` | `rate-limit-coding` | CodingPlan 窗口限流 |
| `quality` | `quality-host` | ADR 0030 |

`kernel-hooks` 桥接时刻（host_rows.rs 模块文档）：

| kernel hook | harness 时刻 |
|---|---|
| `session_start` | 首个 `agent/pre-step`；追加的消息作为 reminder |
| `user_prompt_submit` | 回合首步 `agent/pre-step`；`Err` 拒绝输入 |
| `turn_start` | 回合首个 `agent/request`，提示已记日志后 |
| `pre_request` | `agent/request` 前；只保留**追加**部分，作为临时尾巴 |
| `pre_request_options`、`on_request` | `agent/request` 前 |
| `on_model_response` | 成功响应后 |
| `offer_continuation` | 结束本轮的响应后；作为 harness 消息排队 |
| `on_error` | 请求失败后 |
| `turn_complete` | `turn/finishing`，被 await，先于 driver 得知回合结束 |

不桥接：改写既有消息的 `pre_request`（日志无法解释）、`on_text_delta`/`on_reasoning_delta`、`on_rate_limit`（属重试策略）、`session_end`。

### 5.4 CODING_DEFAULTS（on_harness 83，TOML 层）

| 类别 | 行 |
|---|---|
| 回合 | `round-cap max_rounds=0`；禁用 `session-persistence-jsonl` |
| 工具（world 版） | 插入 `tool-fs-world`、`tool-search-world`、`tool-ast-grep`、`tool-bash-world`；`tool-fs`/`tool-search`/`tool-bash` 为禁用的同名孪生 |
| 知识 | `skills`、`skills-advert`、`architecture-topology`（禁用）、`codeintel`、`code-graph`、`tool-web` |
| 模型 | `models-host`、`llm-utility-selected`（禁用，有模型目录时启用）、`model-catalog` |
| 工具/记忆 | `tool-code-review`、`memory`、`recall`、`tool-session-reference`、`task-specifications`（ADR 0029）、`tool-todo`、`todo-reminder`（禁用）、`tool-ask` |
| 委派 | `subagent-in-process`、`team-in-process`；`mcp`（禁用，由 mcp-host 代替） |
| 安全 | `delegation-bounds`、`skill-permissions`、`permissions`、`sensitive-paths`；`approval`（deny-risky，禁用）、`approval-interactive`（禁用）、`plan-mode`（禁用）、`cc-hooks`（禁用）、`trace`（禁用） |
| 其他 | `session-title-on-first-prompt`、`user-questions-unattended`（禁用）、`telemetry`（禁用） |

`RUNAWAY_FUSE_ROUNDS = 0`（378）：产品默认不封顶回合轮数，只靠重复守卫。

### 5.5 CODING_ROWS（on_harness 532，覆盖层模板）

`tool-git-index-review`、`tool-open-file-workspace`、`tool-credential-shell`、`tool-write-approval`、`tool-bash-workspace`、`tool-output-artifact{dir="{artifacts}"}`（`artifacts_dir` = `<project>/artifacts`）、`tool-patch`；移除 `skills-advert`，换上 `skill-catalog-inline` + `skill-first`；`execution-policy`（**最外层**闸）；`opener-local`、`tool-open-file`；移除 `persona-coding`，插入 `persona-atomcode{model, product, provider}`；`verify-cadence{working_dir, force={force_verify}}`；`chat-options`；`tool-intent`；`context-maintenance`；`ui-handle`。

---

## 6. 配置折叠：config → 行

### 6.1 model_rows（随模型变化的行，`/model` 时重算）

| 行 | 操作 |
|---|---|
| `tool-fs-world` | patch `{vision}`（模型是否支持图片） |
| `llm-rate-limit` | swap → `rate-limit-coding` |
| `rate-limit` | patch `{base_url, max_waits: 5, max_wait_secs: 120, fallback: 5, max_attempts}` |
| `chat-options` | thinking / effort / max_tokens 等 |
| `llm-retry` | `{attempts, backoff_ms: 3000, cap_ms: 30000, recovery_wait_secs: 300}`；attempts 优先级 upstream+1 > provider 配置 > 6 |

判据：`runtime_criteria.rs::the_retry_budget_follows_a_model_switch`。

### 6.2 config_rows（on_harness 880）

= `model_rows` + 下列：

| 配置 | 行 |
|---|---|
| `auto_review` | `tool-code-review` / `host-tools` |
| tool search | `builtin-tool-search`、`tool-search-world`（项目 `search.toml` 覆盖有作用域）、MCP `tool_search` |
| — | 启用 `architecture-topology` |
| AI 命名 | `names_sessions_with_a_model` 时 swap `session-title-first-prompt` → `session-title-model` |
| 流恢复 | `llm-stream-recovery{max: 3}`；`truncation-recovery`（checkpoint） |
| `max_rounds ≠ 0` | patch `round-cap` |
| 重复熔断 | `repeat-fuse`：None → 默认，0 → 禁用，N → 阈值 |
| 工具循环守卫 | `tool-loop-guard`：None 时禁用 |
| 压缩 | `compaction-tail{threshold(0.7), token_limit, stub_recent_budget, keep_turns: 2}` |
| 审批等待 | `ui-handle{ask_timeout_secs}` |
| 凭据 shell | `tool-credential-shell{policy}` |
| web | `tool-web{provider}`（api key 走 `tool-web-keyed` 插件实例） |

`persona_patch` 保留已有 row config，只改 `model` 与 `system_prompt`。

### 6.3 CodingAgentConfig 与环境变量（config.rs）

关键默认：`stream_timeout` 300s；`first_token_timeout` max(600s, stream)；`request_timeout` `Some(300s)`；`max_rounds` 0；工具循环 3/5；`goal_max_rounds` 派生；`loop_max_rounds` 100；`compact_threshold` 0.7；`keep_interrupted_context` false；`initial_mode` Build；`interactive` false。

| 环境变量 | 作用 |
|---|---|
| `ATOMCODE_TURN_MAX_ROUNDS` | 回合轮数（`resolve_turn_max_rounds`，1297） |
| `ATOMCODE_STREAM_TIMEOUT_SECS` / `FIRST_TOKEN_TIMEOUT_SECS` / `RESPONSE_HEADER_TIMEOUT_SECS` | 流超时 |
| `ATOMCODE_GOAL_MAX_ROUNDS` / `GOAL_MAX_DURATION_SECS` / `LOOP_MAX_ROUNDS` | 控制器上限（1195 / 1277） |
| `ATOMCODE_TOOL_LOOP_WARNING_THRESHOLD` / `STOP_THRESHOLD` | 重复守卫 |
| `ATOMCODE_AUTO_REVIEW` | 自动审查（`resolve_auto_review`，1283） |
| `ATOMCODE_TOOL_OUTPUT_THRESHOLD_BYTES` | 大输出落盘阈值 |
| `ATOMCODE_WEB_SEARCH_PROVIDER` | web 搜索后端 |
| `ATOMCODE_LSP_INIT_OPTIONS` | LSP 初始化 |
| `ATOMCODE_ATOMGIT` | AtomGit 工具 |
| `ATOMCODE_TODO` / `REQUEST_USER_INPUT` / `SUBAGENT` / `MEMORY_TOOL` | persona 与工具开关 |
| `ATOMCODE_AI_SESSION_NAMING` | 模型命名会话 |
| `HOME` / product home | 仅 `config::product_dirs_from_env()`（275）读取 |

**ProductDirs 原则**（AGENTS.md）：目录由宿主传入；只有 `product_dirs_from_env` 读环境；`settle_dir_names` 让同一进程中“另一个名字的运行时”使用自己的目录（`a_runtime_under_another_name_keeps_to_its_own_dirs`）。

**凭据原则**：api key / web search key / 签名器只以插件实例或 provider 进入树，绝不写进行 config（`mount_wiring.rs::a_configured_credential_never_enters_the_config_tree`）。ADR 0017（Secret 在折叠时展开）状态为“提议，尚未实现”——**待确认**是否会改变这一做法。

`CodingRuntimeConfig::from_config`（662）：`resolve_model`，缺失绑定 key（`MissingBoundApiKey`）降为警告；`agent_config`（807）产出 `CodingAgentConfig`；`apply_provider_config`（898）。

---

## 7. provider 选择与 ProviderSlots

- `CodingProviderFactory::build(&cfg, session_id)` 由驱动注入；`DefaultCodingProviderFactory` 按 `provider_type` 分派（`dispatches_all_supported_provider_types`），会把 `session_id` 绑定到 provider（会话亲和）。错误 `ProviderBuildError::{Adapter, Authentication, SourceBuildGatewayUnsupported}` 映射到 `ProviderUnavailableReason`。
- `default_max_tokens(context_window)`（352）。
- 子 agent：`install_subagent_tiers` / `refresh_subagent_tiers`（fast / capable 层，统一模型目录）；`/model` 时刷新但保留路由。
- `ProviderSlots`（on_harness 1135）：只保存当前 provider，id `gen-N` 永不复用；`InjectProvider` 插件以 `llm-injected` 行把它交给 `llm` seam。
- `HostModels` / `CodingModels` / `InjectModels`：模型目录 seam（`model-catalog` 片段 rank 56）。
- `swap_provider_for`（1318）/ `deactivate_provider`（1416）/ `NoProvider`：见 20 篇 §5.7–5.8。

---

## 8. 系统提示词组成

### 8.1 机制：PromptRegistry（harness seams.rs 516）

```rust
pub struct PromptFragment { id: String, rank: i32, text: String }
// contribute_prompt(ctx, id, rank, text)：同 id 替换
// render(): 按 (rank, id) 排序，以 "\n\n" 拼接
// 行卸载时经 ctx.effect 自动移除其片段
```

因此“某能力在提示词里说了什么”与“该能力是否挂载”**永远一致**：`prompt_fragments.rs::the_personas_row_takes_its_identity_away_when_it_goes`、`the_skill_catalog_row_takes_its_catalog_away_when_it_goes`、`a_row_that_uses_the_door_takes_its_fragment_away`、`shell_preview_is_advertised_only_by_the_configured_shell_row`。

### 8.2 片段 rank 表

| rank | 片段 id | 贡献者 |
|---:|---|---|
| -100 | `plan-mode` | plan 模式激活时 |
| 0 | `persona-atomcode` | `CodingPersonaPlugin`（persona-coding/security/review 同 rank，互斥挂载） |
| 1 | `project-instructions` | `session-context` 行（项目指令） |
| 3 | `self-knowledge` | self_knowledge 行 |
| 45 | `tool-intent` | 工具调用目的说明 |
| 50 | `tool-fs(-world)` | |
| 51 | `tool-bash(-world)` | |
| 52 | `tool-search(-world)`、`background-completion-policy` | |
| 53 | `tool-todo` | |
| 54 | `tool-ask`、`tool-ast-grep` | |
| 55 | `codeintel` | |
| 56 | `code-graph`、`model-catalog`、`host-tool-ask` | |
| 57 | `subagent`、`team`、`architecture-topology`、`host-tool-*` | |
| 58 | `tool-code-review`、`findings` | |
| 60 | `skills-catalog`、`skills-advert` | |
| 61 | `tool-web`、`mcp-startup` | |
| 62 | `mcp` | MCP 服务器指令（`mcp_instructions.rs`） |

**不在系统提示词里的**：日期/时间（`status-reminder` hook 以 `<system-reminder>` 用户消息携带）、todo 列表（`TodoHook` 临时提醒）、技能优先提醒（`skill-first` 开场 reminder）、记忆注入（ride as reminder）。`session.rs::a_reminder_rides_as_a_user_message_so_it_never_reaches_the_system_prompt` 钉住这一点；`the_assembled_system_prompt_is_exempt_because_it_is_reconstructible` 说明系统提示词不进日志（可重建）。

### 8.3 persona 片段（rank 0）

`CodingPersonaPlugin.apply`（on_harness 3191）：

```
cfg = PersonaConfig{model, product, provider, system_prompt, prompt_overrides}
model 为空 → 问 LlmSvc 当前模型
text = coding_persona_rows(model, identity, has_tool(..), product_dirs)
if prompt_overrides.replace 或 system_prompt → text = 替换
if prompt_overrides.append → text += "\n\n" + append
contribute_prompt("persona-atomcode", 0, text)
```

`coding_persona_gated`（persona.rs 309）的段落顺序：

1. 身份：`You are {name}, an AI coding agent by {provider} running the {model} model…`（`ProductIdentity` 默认 `("AtomCode","AtomGit")`）
2. PRECEDENCE：用户/项目指令优先（安全与身份除外）
3. CONTENT_SAFETY
4. RULES
5. GIT COMMITS：COMMIT_LANGUAGE + `Co-Authored-By` trailer
6. Windows 时 WINDOWS_PLATFORM
7. 按模型：FIRM_TOOL_DISCIPLINE（GLM / DeepSeek）、FIRM_EXECUTION_DISCIPLINE（DeepSeek）
8. TODO_USAGE、USER_COMMUNICATION_AND_POLLING、REQUEST_USER_INPUT_USAGE、MEMORY_USAGE
9. SUBAGENT / TEAM、EXTERNAL、CODE_REVIEW、SKILLS_USAGE
10. offline 构建时 OFFLINE_ENVIRONMENT

`coding_persona_rows`（234，行清单版本）：去掉 TASK TRACKING 与 CODE REVIEW（由 `tool-todo`/`tool-code-review` 行自己贡献）；MEMORY 段按 memory 行是否挂载开关；`name_dirs` 把 `{home_dir}/{project_dir}/{product}` 替换为具体路径，使同机同项目的提示词**字节稳定**。`examples/dump_persona.rs` 可打印。

判据：`product_identity.rs`（`the_agent_says_it_is_the_product_that_started_it`、`the_identity_holds_through_every_rebuild`、`two_runtimes_in_one_process_are_who_they_were_told_they_are`、`configured_personas_follow_models_and_explicit_overrides_survive_rebuilds`）；`self_knowledge.rs::only_the_persona_row_says_who_the_agent_is`、`the_prompt_stays_identical_across_sessions`。

### 8.4 缓存前缀稳定性

`tests/cache_prefix.rs`：`full_assembly_wire_prefix_is_cacheable_across_turns`、`tool_block_and_system_are_deterministic_across_independent_assemblies`。要求：系统提示词与工具块在跨回合、跨独立装配时逐字节相同。手段：片段按 (rank,id) 确定排序；日期走 reminder；路径用 `name_dirs` 固定；工具注册表有序。

---

## 9. self_knowledge 登记

规则（AGENTS.md）：`describes` / `describes_live` 由**实现该能力的行**登记，未挂载的行什么都不描述（`self_knowledge.rs::a_row_that_is_not_mounted_describes_nothing`、`every_mounted_row_can_describe_its_own_knobs`）。

coding 中的登记点：
- `config-file` 行（host_rows.rs 1126）：`describes(ctx, "config-file", 20, describe_config_file_for(path, identity))` + `describes_live(Aspect::Settings, "config-file/settings", 0, catalog)`（可安全编辑的设置）。
- `tools-host`（host_rows 778）、`skills-host`（981，live）、`mcp-host`（1870）、`compaction-coding` 一带（2612）、`quality.rs`（937，live）、on_harness 1481。
- `describe_self` 工具读取的是**活树**（`the_answer_is_read_from_the_live_tree_not_frozen_at_mount`）；会话位置只由挂载的持久化行报告（`where_a_session_is_kept_is_only_what_a_mounted_row_says`、`the_agent_is_told_where_its_session_really_is`）；上下文窗口取 provider 报告值，未声明时标为默认而非事实。
- 判据 `a_capability_the_runtime_mounts_itself_still_describes_itself`、`a_runtime_configured_from_a_file_describes_the_file`。

---

## 10. 扩展点

| 扩展 | 方式 |
|---|---|
| 宿主新增/覆盖行 | `PrepareOptions.host_plugins.with_plugin(..).with_layer(..)`；层最后叠 |
| 外部宿主一键挂载 | `base_layer()` + 自有行（`external_assembly.rs::the_one_call_mount_takes_rows_written_elsewhere`） |
| 替换/追加人设 | `PromptOverrides{replace, append}` 或 `system_prompt`；宿主自己的 persona 行可 swap 到 `persona-atomcode` 位置并读取 `PersonaConfig` |
| 产品身份 | `ProductIdentity{name, provider}` |
| provider | `CodingProviderFactory`、`ProviderAuthenticator` |
| 新能力 | 写一个 plexus `Plugin`：`name/uses/description/apply`，在 `apply` 中注册工具、`contribute_prompt`、`describes`；在 `CODING_DEFAULTS` 或 `CODING_ROWS` 中加行 |
| 运行时命令 | `RuntimeCommands` → `capability-commands` 行 |

---

## 11. 测试与判据（装配相关）

| 文件 | 内容 |
|---|---|
| `gate_order.rs` | `the_product_mounts_and_audits_clean`、`the_permission_gate_is_mounted_once`、`no_row_silently_loses_a_configured_field`（INTENDED 清单记录有意丢弃的字段）、`the_runaway_fuse_is_the_products_number`、`a_sessions_log_is_kept_in_the_session_store` |
| `mount_wiring.rs`（20） | 每个配置字段确实到达目标行：超时、压缩预算、team 容量、telemetry 模型、datalog、按模型计费、AI 命名、凭据不进树、worktree 写边界、输出阈值、search 默认与项目覆盖 |
| `prompt_fragments.rs` | 片段随行进出 |
| `cache_prefix.rs` | 前缀字节稳定 |
| `self_knowledge.rs`（22） | 自我描述与活树一致 |
| `product_identity.rs`（10） | 身份贯穿重建 |
| `full_assembly.rs` / `assemble_smoke.rs` / `assembly_entry.rs` | 装配全生命周期；装配常量只在 coding crate 内使用 |
| `external_assembly.rs` | 外部宿主行、命名冲突拒绝、宿主自带 provider swap |
| `host_plugins.rs`、`coding_overlay.rs`、`mechanism_rows.rs`、`policy_rows.rs`、`review_rows.rs` | 覆盖层与行机制 |
| `skill_permissions.rs`、`skill_auto_load.rs`、`permission_rules_e2e.rs`、`sensitive_path.rs`、`always_allow_bash.rs`、`permission_grants.rs` | 权限与技能 |
| `differential.rs` + golden | 端到端事件流对链式 golden 回归（不可重录） |

---

## 12. 设计要点与陷阱

1. **Patch 整块替换**：每个 patch 必须携带该行所有关心的字段；`no_row_silently_loses_a_configured_field` 是防线。
2. **“某行顶替了它”要看挂在哪个事件上，不能看名字**（collapse 文档：`todo-reminder` 被误当成 `TodoHook` 替身，导致后者整个丢失）。
3. **禁用的同名孪生**：`tool-fs` 与 `tool-fs-world` 同时声明、一个禁用，使宿主可以 swap 而不必知道产品选了哪个。
4. **凭据只能走插件实例**：行 config 可能被打印/描述。
5. **工具指引归属于工具行**：persona 不再描述具体工具，避免“工具没挂但提示词还在说”。
6. **execution-policy 是最外层闸**，`permission-rules` 只挂一次（`the_permission_gate_is_mounted_once`）。
7. **check_hosted 无 provider 也校验**：错误前移到启动。
8. **fresh 会话 staged**：装配失败不留半截会话。

---

## 13. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

OpenTMD 现状：`buildSystemPrompt`（`internal/agent/prompt.go`）按固定顺序拼接 base prompt → 工作目录 → plan 模式 → 技术栈 → 项目指令 → 技能 → 记忆；工具在 `tool/runtime.go` 注册，新增工具需手动更新 `baseSystemPrompt` 的工具列表；配置为 TOML（`internal/config`）。

| AtomCode 做法 | OpenTMD 建议 |
|---|---|
| 带 rank 的提示词片段注册表，能力注册时同时贡献片段 | 引入 `PromptRegistry{Contribute(id string, rank int, text string); Remove(id)}`，`Registry.Register` 时附带工具指引片段；淘汰“改 `baseSystemPrompt` 工具列表”的手工步骤，工具未注册（如 graph 不可用）时其说明自动消失 |
| 日期等易变信息走 reminder 而非系统提示词 | 检查 `buildSystemPrompt` 是否含时间/会话可变内容；记忆（每回合注入）可改为用户消息前缀 reminder，以利 DeepSeek/OpenAI 前缀缓存 |
| 路径占位符 `name_dirs` 保证字节稳定 | 系统提示词中的路径、排序（技能、工具）保持确定 |
| 两阶段装配：会话级状态（授权、模式）与 agent 分离 | 把 permission session grants、plan 模式等放在独立 `SessionState`，换模型/重建 agent 时复用 |
| 配置折叠函数 `config_rows(cfg)` 集中把配置落到组件 | 写一个 `wire(cfg) []Option` 集中映射，并配“每个配置字段都到达目标”的表驱动测试（对应 `mount_wiring.rs`） |
| 凭据不进可打印配置 | `config` 结构中的 key 字段在 `/config` 显示与日志中掩码；provider 持有凭据 |
| `PromptOverrides{replace, append}` + `ProductIdentity` | 为 daemon/嵌入方提供替换/追加人设的选项 |
| 无 provider 仍做组合校验 | `opentmd` 启动时即使未登录也校验 mcp.json/hooks.json/技能 |
| self_knowledge 由实现方登记 | 若加 `describe_self` 工具，由各模块注册描述，未启用模块不描述 |
| 缓存前缀测试（两次独立装配系统提示词逐字节相等） | 加一个 `TestSystemPromptDeterministic`：同输入构建两次比较字节 |
