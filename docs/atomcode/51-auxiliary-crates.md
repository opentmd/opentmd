# AtomCode 辅助 crate：i18n / telemetry / updater / schedule / review / tree-host / host-api

## 概述

本文覆盖 AtomCode（v5.2.8）中七个“非主循环”的支撑 crate。它们不参与 agent 单轮推理本身，但决定了产品的文案、可观测性、升级、定时自动化、代码评审能力以及前端与宿主之间的契约：

| crate | 一句话定位 | 源码规模（约） |
|---|---|---|
| `atomcode-i18n` | 零依赖的双语（en / zh_CN）消息表，穷尽 `match` 保证编译期无漏译 | 14.3k 行 |
| `atomcode-telemetry` | 匿名遥测：开关解析、事件模型、磁盘 NDJSON 队列、gzip 上传、脱敏，golden wire 契约测试 | ~5k 行 + 18 个 golden |
| `atomcode-updater` | 自升级：manifest → 下载 → sha256 → 三段式重命名替换；延迟升级、回滚、暂停自动更新 | 2732 行（单文件） |
| `atomcode-schedule` | 宿主拥有的定时自动化服务：定义 / OS 注册 / 运行事实 / 请求回执 | 3460 行 |
| `atomcode-review` | 只读代码评审 agent（L2 特化）+ `code_review` 子代理工具 + 47 条语言规则 | 7.9k 行 + 1037 行规则 |
| `atomcode-tree-host` | 用配置树装配 agent 的宿主，同时实现 host-api 与 handle 协议 | 344 行 + 398 行测试 |
| `atomcode-host-api` | 前端 ↔ 宿主控制契约（`HostCommand`/`HostReply`/`HostEvent`/`HostError`） | 2569 行 |

阅读方式：第 1~3 节给出全局视图；第 4~10 节逐 crate 展开（每节内含核心类型、流程、配置、持久化、错误、测试、陷阱）；第 11 节汇总对 OpenTMD（Go）的借鉴。凡未能从代码直接确认的内容标注“待确认”。

---

## 1. 职责与定位

- **i18n 是叶子**：只依赖 `serde` 与 `sys-locale`，不依赖任何 `atomcode-*` crate；`gates/layers.sh` 守护该分层。所有 UI 文案（CLI / daemon / setup / TUI）都从这里取。
- **telemetry 是可选旁路**：任何失败都不能影响主流程；事件先落盘再异步上传，进程退出时尽力 flush。
- **updater 是叶子工具库**：只依赖 `atomcode-config`（取目录、代理、分发常量），刻意**不**依赖 `atomcode-core`（因此 UA 常量在本 crate 内重复定义一份）。
- **schedule 是宿主服务**（ADR 0028）：CLI、TUI、daemon、模型工具共享同一个 `Service` 管理面；会话内容仍归原生 session log，schedule 只记录“运行事实”并链接 session id。
- **review 是 L2 特化**：由中立内核 `atomcode-kernel` + 能力层 `atomcode-capabilities` 组装，**零 `atomcode-core` 依赖**；结构对标 `atomcode-coding`，但只挂只读工具。
- **host-api / tree-host 是前端契约层**（ADR 0021/0022）：host-api 只放值类型和 trait；tree-host 是一个“用配置树挂载 App”的宿主实现，从 harness 中迁出以让机制层不依赖契约。

## 2. 依赖图

```mermaid
graph TD
  i18n[atomcode-i18n<br/>serde, sys-locale]
  config[atomcode-config]
  tel[atomcode-telemetry<br/>tokio, reqwest, flate2, fs2, regex]
  upd[atomcode-updater<br/>reqwest, sha2, tempfile]
  sch[atomcode-schedule<br/>fs2, sha2, wait-timeout, libc]
  caps[atomcode-capabilities]
  kernel[atomcode-kernel]
  rev[atomcode-review<br/>smallvec, tokio-util]
  hapi[atomcode-host-api<br/>serde, async-trait]
  plexus[atomcode-plexus]
  harness[atomcode-harness]
  th[atomcode-tree-host]

  upd --> config
  sch --> config
  sch -. feature model-tools .-> caps
  rev --> kernel
  rev --> caps
  hapi --> kernel
  th --> hapi
  th --> kernel
  th --> plexus
  th --> harness
```

要点：
- `atomcode-telemetry` 的 `Cargo.toml` 不依赖任何 `atomcode-*` crate（与 i18n 一样是叶子）：开关解析自己完成，通过 `EnvLookup` trait 读环境变量，`ResolvedConfig` 由宿主构造传入。
- host-api → kernel 是单向的：只借用 `ReasoningEffort`、`SeqNo`、`RewindScope` 等值类型。Cargo.toml 注释明确“契约随产品面增长，内核不能跟着动”。

## 3. 模块地图

| crate | 模块 | 职责 |
|---|---|---|
| i18n | `lib.rs` | re-export `t`/`t_with`/`set_locale` 等 |
| | `locale.rs` | `Locale { En, ZhCn }`、`FromStr`、serde 名称 |
| | `runtime.rs` | 全局 `LOCALE`/`BRAND`/`OAUTH`/目录、占位符替换、`fmt_tokens`、`test_lock` |
| | `product/{mod,messages,en,zh_cn}.rs` | 产品面消息表（CLI、daemon、setup、/login、tuix），约 1029 个 variant |
| | `screen/{mod,messages,en,zh_cn}.rs` | TUI 消息表，约 1237 个 variant；可 re-export product 的文案 |
| telemetry | `config.rs` | `resolve()` 五级开关、端点解析、`EnvLookup` |
| | `event.rs` | `Event` 枚举（`event_id` tag）、`Envelope`、各错误种类枚举 |
| | `identity.rs` | `device_id` 生成 / 读取，sudo home 推断 |
| | `notice.rs` | 首次运行提示与 `.telemetry_notice_shown` |
| | `pending_invite.rs` | 安装脚本写入的邀请码文件 |
| | `queue/{mod,roll}.rs` | 磁盘 NDJSON 分段队列、滚动、claim、恢复、淘汰 |
| | `repo_origin.rs` | 根据 `git remote origin` 判定托管方 |
| | `runtime.rs` | `Telemetry` 运行时、`CurrentContext`、`Counters`、后台循环 |
| | `scrub.rs` | 路径替换、密钥脱敏、截断 |
| | `sender/{mod,http}.rs` | 重试退避、gzip POST、状态码映射 |
| updater | `lib.rs`（单文件） | manifest、平台探测、下载校验、交换、延迟升级、回滚、自动更新暂停 |
| schedule | `lib.rs` | `Store`：定义 / 修订 / 锁 / 运行 journal / 租约 / 请求回执 |
| | `model.rs` | 仅供 lead agent 的模型工具适配（feature `model-tools`），写入全部经 `Service` |
| | `os.rs` | `OsScheduler` trait + Launchd / SystemdTimer / TaskSched 适配 |
| | `service.rs` | `Service`：统一管理面（catalog/inspect/save/remove/reconcile/apply/launch） |
| | `timing.rs` | `validate`、`normalized_schedule`、`next` 预估 |
| review | `assemble.rs` | `build_review_agent*`、共享截止时间 |
| | `config.rs` | `ReviewAgentConfig` |
| | `confine.rs` | 路径约束中间件 + 评审范围白名单 |
| | `diff.rs` | 给 diff 每行加真实行号 |
| | `fanout.rs` | deep 模式四维度扇出、合并去重、验证 |
| | `impact_plan.rs` | 由 diff 确定性生成首批探索目标 |
| | `persona.rs` | reviewer system prompt（唯一事实源） |
| | `review_batches.rs` | 大 diff 分批、证据预算 |
| | `review_tool.rs` | `code_review` 子代理工具（3267 行，最大模块） |
| | `round_budget.rs` | 回合预算压力 hook |
| | `rules.rs` | 语言规则匹配与渲染、低信号文件判定 |
| | `timing.rs` | 评审阶段 tracing 包装（provider / tool 计时） |
| tree-host | `lib.rs` | `open()`、`TreeHost` 实现 `HostControl` |
| host-api | `lib.rs` | 全部契约类型 + 序列化回环测试 |

---

## 4. atomcode-i18n

### 4.1 核心类型与 API

```rust
pub enum Locale { En, ZhCn }            // serde: "en" / "zh_CN"
pub fn t(msg: Msg) -> Cow<'static, str>;
pub fn t_with(locale: Locale, msg: Msg) -> Cow<'static, str>;
pub fn set_locale(l: Locale);
pub fn current_locale() -> Locale;
pub fn set_brand(brand: &str /*, oauth */);   // 默认 "AtomCode" / "AtomGit OAuth"
pub fn set_dirs(user_dir, project_dir);
pub fn fmt_tokens(n: u64) -> String;          // 942 / 3.67K / 3.67M
pub fn test_lock() -> LocaleTestGuard;        // 测试串行化全局 locale
```

- `product::Msg` 与 `screen::Msg` 是两个独立枚举，但共享同一个 `LOCALE: RwLock<Locale>`（默认 `En`）。
- 所有 variant 使用**具名字段**（如 `ErrConfigParse { path, detail }`），命名为 `<Surface><Detail>`，常见前缀 `Welcome*`、`Status*`、`Settings*`、`Err*`、`Confirm*`、`Tooltip*`。
- `substitute_placeholders` 处理 `{brand}`、`{oauth}`、`{user_dir}`、`{project_dir}`；字符串中无 `{` 时返回借用（零分配）。目录未设置时显示 `<config dir>`。

### 4.2 Locale 决议流程

```mermaid
flowchart LR
  A[--lang CLI] -->|未给| B[config.language]
  B -->|未给| C[LC_ALL / LC_MESSAGES / LANG]
  C -->|未给| D[sys_locale]
  D --> E{是中文?}
  A --> E
  B --> E
  C --> E
  E -->|是| Z[ZhCn]
  E -->|否| En[En]
```

`FromStr` 接受 `en`/`english`/`zh`/`zh_cn`/`zh-cn`/`chinese`/`简体中文`；`zh_TW`、`zh_HK`、`繁體中文` 也映射到 `ZhCn`（暂无繁体表）。

### 4.3 扩展点：新增一条文案

1. `messages.rs` 增加 variant；
2. `en.rs` 增加分支；
3. `zh_cn.rs` 增加分支。

`match` 穷尽，漏写任意一边即编译失败。screen 表若需要 product 中已有的句子，必须 re-export 而不是复制。

### 4.4 测试与门禁

| 判据 | 位置 | 含义 |
|---|---|---|
| `no_english_arm_is_left_in_chinese` | `tests/tables.rs` | zh_CN 分支不允许是原样英文 |
| `the_two_tables_say_nothing_twice` | 同上 | 两张表不得出现相同译文 |
| `one_switch_moves_both_tables` | 同上 | 一次 `set_locale` 同时切换两张表 |
| `hardcoded_cjk`（棘轮） | `gates/tui-i18n.sh` | 代码中硬编码中文数量只能下降 |
| `said_twice` 基线 0 | 同上 | 重复文案为零 |
| 阴性对照 | `gates/tui-i18n.spec.sh` | 证明门禁确实能抓到违规 |

tui 与 cli 的测试二进制用 `ctor` 在启动时把 locale 设为 zh_CN，使快照测试覆盖中文。

### 4.5 风格（docs/i18n-style.md）

中文使用全角标点和直角引号「」；英文术语保留原文并两侧加空格；数字用半角。

### 4.6 陷阱

- 全局 `RwLock` locale：并行测试互相干扰，因此提供 `test_lock()`。
- i18n 源码中出现 `ATOMCODE_CODE_REWIND`、`ATOMCODE_ENABLE_RELAY`、`GOAL_MAX_*` 等字符串，只是出现在提示文案里，**不是** i18n 自己读取的环境变量。

---

## 5. atomcode-telemetry

### 5.1 职责

匿名使用数据：启动、LLM 回合、工具调用、斜杠命令、MCP 连接、登录、CodingPlan、panic 等。`#![forbid(unsafe_code)]`，`SCHEMA_VERSION = 1`。

### 5.2 开关解析（`config::resolve`）

按顺序短路，命中即返回：

| 序 | 条件 | 结果 |
|---|---|---|
| 1 | 启动时判定为 offline | `Disabled("offline")`（auto 模式运行期不会因此关闭） |
| 2 | `ATOMCODE_TELEMETRY=0` | Disabled |
| 3 | `DO_NOT_TRACK=1` | Disabled |
| 4 | CLI `--no-telemetry` | Disabled |
| 5 | `config.toml` `[telemetry] enabled=false` | Disabled |
| — | 其他 | **Enabled（默认开启）** |

端点：`ATOMCODE_TELEMETRY_ENDPOINT` → config 中 endpoint → `DEFAULT_ENDPOINT = "https://acs.atomgit.com/api/v1/events"`。环境变量通过 `EnvLookup` trait 读取，测试可注入。

`atomcode telemetry status` 显示当前生效规则；`atomcode telemetry disable` 写入 config（且仅在之前为启用时发 `telemetry_disabled` 事件）。

### 5.3 事件模型

`Event` 以 `event_id` 为 serde tag，envelope 与事件字段**扁平化**到同一 JSON 对象。

| event_id | 关键字段 |
|---|---|
| `open_atomcode` | 可选 `dangerously_skip_permissions` |
| `llm_chat` | `duration_ms, tool_calls_count, input_tokens, output_tokens, cached_tokens, had_error, context_window, system_tokens, tool_def_tokens, tool_result_tokens, message_tokens, messages_count`，可选 `error_kind/error_data` |
| `tool_call` | `name, success, duration_ms`，可选错误 |
| `use_command` | `type, success`，可选错误 |
| `mcp_connect` | `server_name, transport, success, duration_ms`，可选错误 |
| `login_success` | `invite_code, install_uuid` |
| `install_completed` | — |
| `take_codingplan` | `type: success/fail`，可选错误 |
| `panic` | `location, message_head, thread`（脱敏） |
| `telemetry_disabled` | — |
| `codingplan_official_build_required` | — |

Envelope 字段：`device_id, launch_id, account_id?, session_id, turn?(u64), round?(u32), request?(u64), ts, schema_version, app_version, os, arch, locale, provider?, provider_host?, model?, repo_origin?{host, has_git}, mode?, surface?`（例如 `"code_review"`）。

枚举取值：

| 枚举 | 取值 |
|---|---|
| `SessionMode` | headless / tui / ide / vscode / jetbrains / webui / atomcode_desktop / channel |
| `RepoHost` | gitcode / atomgit / github / gitlab / other / none |
| `LlmErrorKind` | network_error / auth_error / rate_limited / server_error / stream_interrupted / stream_timeout / context_overflow / other |
| `ToolErrorKind` | not_found / invalid_args / execution_failed / denied_by_user / blocked_by_hook / loop_detected / skill_not_found / skill_disabled / skill_empty_template / warning / other |
| `McpErrorKind` | network_error / auth_error / server_error / execution_failed / timeout / other |
| `CodingplanErrorKind` | auth_error / auth_expired / execution_failed / network_error / server_error / other |

docs/telemetry.md 声明**绝不收集**：prompt/回复文本、文件路径与内容、git remote URL、工具参数值、环境变量值、panic 回溯中的本地路径（替换为 `<HOME>`/`<CWD>`）。注意 `repo_origin` 只发托管方枚举而非 URL。

> 文档表格与代码有出入：文档的 `panic` payload 含 `backtrace_top_5`，代码 `Event::Panic` 只见 `location, message_head, thread`；文档未列 `tool_call`/`mcp_connect`/`install_completed` 等事件——以代码和 golden 为准。

### 5.4 运行时 API（`runtime.rs`）

```rust
impl Telemetry {
    pub fn init(cfg: ResolvedConfig, app_version: String) -> Arc<Self>;
    pub fn track(&self, event: Event);                                   // 非阻塞入队
    pub async fn track_durable(&self, event: Event) -> Result<(), TelemetryError>;
    pub fn track_durable_sync(&self, event: Event) -> Result<(), TelemetryError>; // panic hook 用
    pub async fn maybe_emit_install_completed(&self, atomcode_dir: &Path);
    pub async fn shutdown(&self, timeout: Duration);
    pub fn set_account_id(&self, id: Option<String>);
    pub fn set_default_mode(&self, mode: Option<SessionMode>);
    pub fn set_session_id(&self, id: Uuid);
    pub fn is_enabled(&self) -> bool;
    pub fn device_id(&self) -> Uuid; pub fn launch_id(&self) -> Uuid;
    pub fn uptime(&self) -> Duration; pub fn counters_snapshot(&self) -> CountersSnapshot;
    pub fn in_memory(app_version: String) -> (Arc<Self>, Arc<Mutex<Vec<Record>>>); // 测试
}
// 任务局部上下文（turn/round/request 等）：
CurrentContext::scope(ctx, fut).await; CurrentContext::scope_blocking(ctx, f); CurrentContext::current();
pub fn resolve_provider_host(vendor: &str, base_url: Option<&str>) -> Option<String>;
```

`CurrentContext` 让深层调用点（工具、provider）无需层层传参即可在 envelope 中带上 `turn/round/request`。

### 5.5 管线流程

```mermaid
sequenceDiagram
  participant App as 调用点
  participant RT as Telemetry runtime
  participant Q as 磁盘队列 telemetry/queue
  participant S as Sender
  participant API as acs.atomgit.com
  App->>RT: track(Event)
  RT->>RT: 补 Envelope + scrub
  RT->>Q: append NDJSON 到 .partial
  Q-->>Q: 达 500 事件/512KB → 滚动为 .ndjson
  loop 每 60s（首次延迟 60s）
    RT->>S: flush_one()（最旧段）
    S->>Q: claim → .sending-*
    S->>API: POST gzip NDJSON
    API-->>S: 200/202 删除段；4xx/5xx 见错误语义
  end
  App->>RT: shutdown(timeout)
  RT->>Q: force_roll + 尽力 flush；取消时归还 claim
```

HTTP 细节（`sender/http.rs`）：`content-type: application/x-ndjson`、`content-encoding: gzip`、`x-atomcode-dropped: <累计丢弃数>`、`x-atomcode-schema: 1`；代理策略复用进程代理设置。

### 5.6 持久化格式

| 路径（`$ATOMCODE_HOME` 默认 `~/.atomcode`） | 内容 |
|---|---|
| `device_id` | uuid v4，CLI 与 daemon 共享，先启动者创建 |
| `.telemetry_notice_shown` | 首次提示标记 |
| `pending_invite` | install.sh/ps1 写入的 key=value：邀请码（8 位字母数字）、install_uuid、attempted_at；30 天过期；读取时不删除（登录时还需要） |
| `telemetry/queue/*.partial` | 活动段；新版本附加 `.owner` 标记并加锁 |
| `telemetry/queue/*.ndjson` | 已滚动待发送段 |
| `telemetry/queue/*.invalid` | 隔离的坏段，只受容量限制，不上传 |
| `telemetry/queue/*.sending-*` | 发送中 claim，超过 1 分钟视为过期 |
| `telemetry/health.json` | 健康/计数快照（具体字段待确认） |

队列上限：单段 500 事件或 512KB 滚动；最多 50 段、总计 5MB，超出 FIFO 淘汰并累加 dropped；原始数据保留 90 天；无 `.owner` 标记的旧版 partial 需静默 1 天以上才按保守策略处理，或用 `atomcode telemetry recover` 显式恢复；`atomcode telemetry clear` 清除非活动数据（跳过被锁文件）；`atomcode telemetry dump --last N --pretty` 查看待发送内容。

### 5.7 错误语义与重试

| 状态 | `SendError` | 行为 |
|---|---|---|
| 200 / 202 | Ok | 删除段，立即处理下一段 |
| 400 | `BadRequest` | **丢弃**段（同样 body 必然失败，否则会永久堵住最旧优先队列） |
| 413 | `PayloadTooLarge` | 同上丢弃 |
| 401 / 403 | `Unauthorized` | 退避 1 小时（3600s） |
| 429 | `RateLimited(retry-after)` | 按 `Retry-After` 秒数 |
| 5xx | `Server(code)` | 指数退避 |
| 其他 | `Other` | 退避 |

Sender 退避表：第 0 次 2s → 8s → 30s → 120s → 之后 300s。docs 中 daemon 优雅退出的 flush 预算为 500ms，未发出的留待下次启动。

### 5.8 脱敏（`scrub.rs`）

- `scrub_path(s, home, cwd)`：把 HOME/CWD 替换为 `<HOME>`/`<CWD>`；`usable_path` 拒绝 `/`、`.`、`..`、空串等不含字母数字的路径，避免把整条消息替换成乱码。
- `redact_secrets`：两遍正则（`OnceLock` 缓存）——① 键值对凭据（`authorization:`、`api_key=`、`password:` …）保留键与 `bearer/token` 方案词、值改为 `<REDACTED>`；② 独立 token 形状（GitHub/GitLab/AWS/Google/Slack/OpenAI 风格 key 与 JWT），每个分支从词边界开始，避免误伤 `task-mgmt` 中的 `sk-`。
- 截断：`HEAD_MAX = 200` 字符。

### 5.9 测试与判据

| 测试 | 判据 |
|---|---|
| `tests/wire_golden.rs::every_event_shape_renders_to_its_golden` | 每个用例的序列化 JSON 与 `tests/golden/wire/<stem>.json` 完全一致 |
| `every_event_variant_has_at_least_one_golden` | 新增 `Event` variant 必须同时新增 golden |
| `the_serialized_tag_matches_the_golden_stem` | `event_id` 与文件名一致 |
| `tests/sender.rs`（wiremock） | 状态码 → 删除/保留/丢弃/退避 |
| `runtime.rs` 内测 | 队列、shutdown、claim 归还 |

18 个 golden：`open_atomcode`、`open_atomcode_full_envelope`、`llm_chat`、`llm_chat_error`、`tool_call`、`tool_call_denied`、`use_command`、`use_command_not_found`、`mcp_connect`、`mcp_connect_error`、`login_success`、`login_success_organic`、`take_codingplan`、`take_codingplan_error`、`install_completed`、`panic`、`telemetry_disabled`、`codingplan_official_build_required`。

### 5.10 陷阱

- `identity.rs` 在 sudo 下推断原用户 home 时不用 unsafe（不调 `getpwnam`），而是直接拼 `/Users/<u>` 或 `/home/<u>`——非标准 home 布局会推断错误。
- 关闭 HTTP 请求时取消 `flush_one` 会遗留 `.sending-*`，runtime 会显式归还本进程 claim，而不是等 1 分钟过期。
- daemon 与 CLI 并发写同一队列，靠 claim + 文件锁（`fs2`）避免损坏。

---

## 6. atomcode-updater

### 6.1 核心类型

```rust
pub struct Manifest { pub version: String, pub released_at: Option<String>,
                      pub binaries: BTreeMap<String, BinaryEntry> }
pub struct BinaryEntry { pub sha256: String, pub size: u64 }
pub enum UpgradeEvent { ManifestFetched{version}, Downloading{bytes,total}, Verifying,
    Replacing, Done{version,backup,exe}, Failed(String), RolledBack{exe,backup,updates} }
pub struct UpgradeSummary { version, backup, exe, updates: UpdatesAfterUpgrade }
pub struct RollbackSummary { exe, backup, updates: UpdatesAfterRollback }
pub enum UpdatesAfterRollback { Paused, AlreadyOff, Untouched, NotPaused(String) }
pub enum UpdatesAfterUpgrade { Resumed, Unchanged, NotResumed(String) }
pub struct PendingUpgrade { version, staged_path, size, created_at, attempts: u32 }
pub struct AppliedUpgrade { version, backup, exe }
pub const ALREADY_LATEST: &str = "ALREADY_LATEST";
pub const PACKAGE_MANAGED: &str = "PACKAGE_MANAGED";
```

主要函数：`manifest_url()` / `download_base()`（随部署 profile，来自 `atomcode_config::endpoints`）、`detect_target()`、`binary_filename()`、`binary_url()`、`ensure_writable()`、`fetch_manifest()`（30s 超时）、`run_upgrade(..)`、`run_rollback()`、`rollback_and_pause()`、`prepare_deferred_upgrade(..)`、`apply_pending_upgrade()`、`re_exec_self()`、`restart_fresh()`、`settle_leftover_slots()`、`free_rolling_slot()`、`is_package_managed()`、`pause_updates_after_rollback()`、`resume_updates_after_upgrade()`。`UpgradeEvent` 发送方异步，接收方（TUI / CLI stdout）丢弃不能阻塞升级。

### 6.2 平台映射

| (OS, ARCH) | target |
|---|---|
| macos/aarch64 | darwin-arm64 |
| macos/x86_64 | darwin-x64 |
| linux/x86_64 | linux-x64 |
| linux/aarch64 | linux-arm64 |
| windows/x86_64 | windows-x64 |
| windows/aarch64 | windows-arm64 |
| 编译期 `target_os/target_env = "ohos"` + aarch64 | ohos-arm64 |

资产名：`<RELEASE_ASSET_PREFIX>-<version>-<target>[.exe]`，URL 为 `<download_base>/<version>/<asset>`。HarmonyOS 运行时 `OS == "linux"`，若按运行时判定会下载静态 musl 的 linux-arm64 覆盖掉动态 musl 安装导致 `permission denied`，因此用**编译期** target 固定。

### 6.3 即时升级流程（`run_upgrade`）

```mermaid
flowchart TD
  A[fetch latest.json 30s] --> B{版本更新?}
  B -->|否| X[Err ALREADY_LATEST]
  B -->|是| C[detect_target 选条目]
  C --> D[ensure_writable: 在 exe 目录建探针文件]
  D -->|失败| Y[提示用 sudo 重跑]
  D --> E[流式下载到同目录 .download 临时文件 600s]
  E --> F{sha256 与 size 匹配?}
  F -->|否| Z[删除临时文件 中止]
  F -->|是| G[a. atomcode → .atomcode.rolling]
  G --> H[b. 新文件 → atomcode]
  H --> I[c. 尽力: 删旧 .bak, rolling → .bak]
  I --> J[resume_updates_after_upgrade]
```

- a、b 两步是关键路径；c 失败（杀软锁、旧进程仍在跑）也算成功，残留 `.rolling` 下次清理。
- Windows 允许重命名正在运行的 exe 但不允许删除或覆盖：若上次的 rolling 槽仍被进程占用，`free_rolling_slot` 改用下一个 `-<n>` 槽，避免每次 `/upgrade` 都报 `os error 5`。
- 回滚就地交换 live 与 `.bak`，因此 `/upgrade` 与 `/upgrade rollback` 可来回切换。
- `is_package_managed()`（feature `distro-pm`，HarmonyBrew formula 构建）时绝不自改二进制，返回 `PACKAGE_MANAGED`。

### 6.4 延迟升级（下载在会话中，应用在下次启动）

```mermaid
sequenceDiagram
  participant N as 会话 N
  participant D as ~/.atomcode/staged/
  participant N1 as 会话 N+1（tokio 启动前）
  N->>N: fetch_manifest_if_newer
  N->>D: prepare_deferred_upgrade: 下载 <filename> + pending.json
  Note over N: UI 显示 "⟲ vX.Y.Z pending"；任何退出方式都安全
  N1->>D: apply_pending_upgrade: 读 pending.json
  N1->>N1: 原子交换 live ↔ staged，attempts+1
  N1->>N1: re_exec_self(原 argv)
  Note over N1: 欢迎页 "✓ Upgraded to vX.Y.Z"
```

熔断：同一 staged 升级应用后新二进制连续 `MAX_APPLY_ATTEMPTS = 3` 次起不来，就丢弃 staged 文件，避免坏版本变成启动死循环。`reconcile_after_external_upgrade` 按 `ASSET_PREFIX` 回收过期 staged 下载（外部方式已升级时）。

### 6.5 回滚与自动更新暂停

- `rollback_and_pause()`：回滚后若 `config.toml` 中自动更新为开，则写为关并创建 rollback 标记文件 → `Paused`；若本来就关且无标记 → `AlreadyOff`（这是用户自己的设置，不动它）。
- `resume_updates_after_upgrade()`：手动升级时**仅当**标记存在（即之前是回滚关掉的）才重新打开 → `Resumed`。
- 读写 config 走 `atomcode_config::config::Config::default_path()`；具体键名为 `auto_update`（函数 `read_auto_update`/`write_auto_update`），所在 section 见 50 篇。

### 6.6 配置与环境变量

- 无专属环境变量；UA 固定为小写 `atomcode/<version>`（网关 UA 过滤会劫持大写 `AtomCode`）。
- 代理：使用 `atomcode-config` 中的代理环境项，`no_proxy` 模式下禁用代理，否则保留 reqwest 的环境代理探测。
- 探针文件名来自 `atomcode_config::distribution::update_probe_name()`。

### 6.7 测试

`lib.rs` 内 58 个测试；wiremock 模拟 manifest 与下载；`tempfile` 构造 exe 目录验证交换/回滚/槽位清理；`tokio test-util` 控制时间。

### 6.8 陷阱

- 永远在 sha256 通过之后才碰 live 二进制。
- 临时文件与 exe 同目录（保证 rename 原子、同文件系统）。
- `apply_pending_upgrade` 必须在 tokio 运行时启动前调用，因为它会 `exec` 自身。

---

## 7. atomcode-schedule

### 7.1 定位（ADR 0028）

共享的宿主调度服务：任务定义、OS 注册、运行元数据、请求回执。**不保证 exactly-once**；不支持的配置（一次性 once、cron 表达式、任意时区）直接拒绝；模型写入必须逐次获得用户同意（审批 payload 带 `requires_explicit_approval`）。

### 7.2 数据模型

任务定义 `ScheduleTask` 来自 `atomcode-config::schedule`：

| 字段 | 说明 |
|---|---|
| `id` | `[A-Za-z0-9._-]`，≤128，不含 `..`，且不能是 Windows 保留名 CON/PRN/AUX/NUL/COM1-9/LPT1-9 |
| `title` | 1~120 字符 |
| `prompt` | 1~65536 字节 |
| `cwd` | 必须绝对路径 |
| `schedule` | `Manual` / `Daily{time}` / `Weekly{weekday 1-7, time}` / `Hourly` / `Interval{every_minutes ≥1}` / `Cron{expr}`（Cron 在 validate 中被拒绝） |
| `follow_up?` | 一次性后续执行选项，仅 Manual 允许（待确认细节） |
| `permission_mode` | 默认 `"plan"` |
| `notify` | 默认 `"important"` |
| `enabled, created_at, last_run_at, last_status` | — |

`time` 必须 00:00~23:59。

```rust
pub struct Definition { pub task: ScheduleTask, pub revision: String } // revision = sha256(原始字节)
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum RunEvent {
    Started { run_id, task_id, revision, prompt, cwd, at },
    Session { run_id, session_id, at },
    Finished { run_id, status, error: Option<String>, at },
}
pub struct HistoryPage { pub events: Vec<RunEvent>, pub next_cursor: Option<usize> }
```

### 7.3 Store / Service API

```rust
impl Store {
    fn new(root); fn get(id) -> Definition; fn list(); fn change_stamp() -> String;
    fn put(&ScheduleTask, expected: Option<&str>) -> Definition;   // CAS on revision
    fn remove(id, expected: &str);
    fn history(id); fn latest_event(id); fn history_page(id, cursor, ..);
    fn recover_interrupted(id); fn running(id) -> bool;
    fn begin(id) -> RunLease; fn begin_requested(id, request_id);
    fn request_claimed(id, request_id) -> bool; fn record_rejected(id, request_id, err);
    fn begin_revision(..);
}
impl RunLease { fn bound_session(); fn session(session_id); fn finish(self, status, error); }

impl Service {
    fn new(Store, Option<Arc<dyn OsScheduler>>); fn system(root);
    fn catalog() -> Vec<Entry>; fn inspect(id) -> Entry;
    fn save(&task, expected) -> Entry; fn remove(id, revision) -> Option<String>;
    fn reconcile(id) -> Entry;
    fn apply(request_id, &Mutation) -> MutationResult;   // 幂等
    fn apply_if(request_id, &Mutation, cancelled: impl Fn()->bool);
    fn launch(id, request_id, expected) -> LaunchReceipt;
    fn launch_receipt(request_id) -> Option<LaunchReceipt>;
}
pub enum Mutation { Create{task}, Update{task, expected}, Delete{id, expected} }
pub struct MutationResult { entry: Option<Entry>, deleted_id: Option<String>, warning: Option<String> }
```

`apply` 记录 `Receipt { fingerprint, result }`：HTTP 回复丢失后用同一 `request_id` 重试，不会重复执行 OS 变更，也不会复活已删除任务。

### 7.4 OS 适配

```rust
pub trait OsScheduler {
    fn install(&self, task: &ScheduleTask) -> anyhow::Result<()>;
    fn install_at(&self, task, task_root: &Path) -> anyhow::Result<()>; // 默认调 install
    fn uninstall(&self, id: &str) -> anyhow::Result<()>;
    fn status(&self, id: &str) -> InstallState;
}
```

| 平台 | 实现 | 注册物 |
|---|---|---|
| macOS | `Launchd` | `com.atomcode.schedule.<id>.plist`（`StartCalendarInterval` 等，见 `launchd_calendar` → `LaunchdTrigger`） |
| Linux | `SystemdTimer` | `atomcode-schedule-<id>.service` + `.timer`（`systemd_calendar` → `OnCalendar`） |
| Windows | `TaskSched` | `schtasks` 命令（`schtasks_args`），不落本地文件，状态通过命令查询 |

`CommandRunner` trait 抽象外部命令执行，测试用假 runner；`Launchd` 用 `cfg(any(test, target_os="macos"))` 使所有平台都能单测其生成逻辑。`execution_binary()` 若当前是 `atomcode-daemon` 会换成主 `atomcode` 可执行（待确认具体替换规则）。

### 7.5 手动启动流程

```mermaid
sequenceDiagram
  participant C as 调用方(CLI/TUI/daemon/模型工具)
  participant S as Service
  participant St as Store
  C->>S: launch(id, request_id, expected_revision)
  S->>St: request_claimed? 已有回执则直接返回
  S->>St: 持久化“请求已接收”（不确定状态先落盘）
  S->>St: begin_requested → RunLease（进程租约，防重叠）
  St->>St: events.jsonl 追加 Started
  S-->>C: LaunchReceipt
  Note over St: 运行中 RunLease.session() 追加 Session；结束 finish() 追加 Finished
  Note over St: 崩溃后 recover_interrupted() 补记中断的运行
```

### 7.6 持久化布局（root 由宿主传入）

```
<root>/
  <id>.json                     # 任务定义（发布的 JSON schema），revision = sha256(字节)
  .catalog.lock                 # 跨进程 catalog 锁（fs2）
  .operations.lock
  runs/<id>/events.jsonl        # append-only 运行事实
  runs/<id>/lease               # 进程租约
  runs/<id>/registration.json   # OS 注册记录（tempfile + persist 原子替换）
  runs/<id>/requests/<request_id>  # 请求回执
```

`history_page` 从 journal 尾部倒读（`line_before`，4KB 块），单条记录超过 1MiB 或末尾不是换行即报错“incomplete journal”。

### 7.7 时间预估（`timing.rs`）

`next(task, now) -> Option<NextRun>` 使用执行主机本地时区，与 OS 适配器一致；明确只是**估计**，不保证 OS 一定触发。

### 7.8 错误与陷阱

- 所有错误 `anyhow`；校验失败的文案直接面向用户（如 "weekday must be 1–7"）。
- `model.rs` 中跨项目访问拒绝：“automation belongs to another project”。
- revision 冲突（expected 不匹配）拒绝写入——前端必须带上它读到的 revision。
- 配置 crate 的旧 `schedules/<id>.json` 模型（见 50 篇）与本 crate 的 Store 并存，`next_run` 对 Cron 返回 None。

---

## 8. atomcode-review

### 8.1 定位

只读代码评审 agent。终端入口 `atomcode review …`（`atomcode-cli/src/review.rs`）；嵌入入口 `build_review_agent(cfg) -> (Agent, ReportFindingTool)`；同时作为 `code_review` **子代理工具**挂载到 coding agent 上（`RiskLevel::Safe`）。

只读工具集：`read_file`、`grep`、`glob`、`list_directory`、`ast_grep`、`web_search`、`report_finding`，以及代码智能 `list_symbols`/`read_symbol`/`find_references`/`trace_callers`/`trace_callees`/`trace_chain`/`blast_radius`/`file_dependencies`。**不挂** write/edit/bash。

### 8.2 核心类型

```rust
pub struct ReviewAgentConfig {
    pub api_key: String, pub base_url: String, pub model: String,
    pub working_dir: PathBuf, pub dirs: ProductDirs,
    pub context_window: u32,            // 默认 128_000
    pub stream_timeout: Duration,       // 120s
    pub first_token_timeout: Duration,  // 120s
    pub request_timeout: Duration,      // 300s
    pub persona: Option<String>,        // 全量覆盖
    pub persona_append: Option<String>,
    pub max_rounds: Option<u32>,
    pub tool_loop_policy: Option<ToolLoopPolicy>,
    pub max_turn_duration: Option<Duration>,
    pub progress: Option<ProgressSink>,
    // …review_paths、progress_label 等
}
pub struct Finding { title, body, priority /*"P0".."P3"*/, confidence: f32,
                     file_path, line_start: u32, line_end: u32 }
pub struct ReviewToolConfig { model, context_window, stream_timeout, first_token_timeout,
    request_timeout, max_commits_without_confirmation, max_files_without_confirmation,
    max_changed_lines_without_confirmation, max_diff_bytes_without_confirmation,
    rules_dir: Option<PathBuf>, .. }
pub struct MergedFinding { /* Finding + dimensions: SmallVec<[&'static str; 4]> */ }
```

`persona = Some(text)` 会**替换**内置 persona（含工具介绍与 `report_finding` 协议），README 警告这会导致 findings 为空，追加应使用 `persona_append` 或自行拼接 `review_persona(model)`。persona 是唯一事实源：Go 侧 gitcode-assist-service 通过 `--append-system-prompt-file` 追加领域段落而不是复制。

### 8.3 `code_review` 工具流程

```mermaid
flowchart TD
  A[code_review 调用] --> B[在工具的 live working dir 计算 git diff]
  B --> C{超过 commits/files/lines/bytes 阈值?}
  C -->|是| C1[需要确认]
  C -->|否| D[过滤低信号文件 is_low_signal_file]
  D --> E[annotate_diff_line_numbers 加真实行号]
  E --> F[render_review_impact_plan 确定性探索目标]
  F --> G[render_rules_section 按文件注入语言规则]
  G --> H{deep 模式?}
  H -->|否| I[分批 review_batches → 单 reviewer]
  H -->|是| J[四维度扇出 correctness/security/performance/tests_contracts]
  J --> K[merge_findings 去重合并]
  I --> L[verify：逐条候选验证 并发 6]
  K --> L
  L --> M[render 结果 最多 50 条 findings]
```

关键机制：
- **路径约束**（`confine.rs`）：对含 `path/file_path/file/dir/paths` 参数的只读工具，把路径钉在仓库根内（防止 `grep /` 扫全容器导致 OOM、防止越界读）；可选评审范围白名单，只允许触碰变更文件及其祖先目录（list/grep）。
- **行号标注**（`diff.rs`）：按 `@@ -a,b +c,d @@` 解析，给每个 hunk 行加真实行号，模型无需自己数行。
- **回合预算压力**（`round_budget.rs`）：`round >= 0.7 * max_rounds` 后追加逐步加强的“现在就报告、停止探索”提醒；也可按剩余墙钟时间施压。修复的是“探索耗尽回合、零 finding”的硬失败。
- **共享截止时间**：`shared_review_deadline` 经内核 `cancel_token` 定时取消（不改内核），测试用暂停时钟。
- **证据预算**（`review_batches.rs`）：单条证据 8KB、保留 32KB，超出用 `[Earlier evidence omitted …]` 替换；分批时 `max_rounds` 不超过 `review_batches::MAX_ROUNDS`；补丁通过 `read_review_patch` 工具读取。
- **验证**：`VERIFY_CONCURRENCY = 6`；`verify_reconfirms` 判断候选是否被复现；先用只含候选文件的 scoped 验证，证据不足则延后交给全 diff 验证者。
- 进度事件以 `REVIEW_ACTIVITY_MARKER = '\u{1e}'` 标记；超时信息有固定前缀（`code_review: model response headers timed out.` / `review wall-clock budget exhausted.`）供上层识别。

### 8.4 配置与环境变量

| 变量 | 默认 | 含义 |
|---|---|---|
| `ATOMCODE_REVIEW_MAX_ROUNDS` | 200 | 嵌入式 reviewer 回合上限；`0` 关闭上限 |
| `ATOMCODE_REVIEW_MAX_DURATION_SECS` | 900 | 墙钟上限（秒）；`0` 关闭 |
| `ATOMCODE_TOOL_LOOP_WARNING_THRESHOLD` | 见 kernel | 工具循环告警阈值 |
| `ATOMCODE_TOOL_LOOP_STOP_THRESHOLD` | 见 kernel | 工具循环停止阈值 |
| CLI `--rules-dir <dir>` | — | 按名覆盖规则 `<dir>/<rule>.md`，无需重建 |

嵌入式 reviewer 需要独立上限的原因：父 coding 回合在 `code_review` 运行期间被阻塞，父回合的熔断管不到子 agent。

### 8.5 规则匹配

1. 从 diff 的 `+++ b/<path>` 行提取变更文件；
2. 基名转小写，先匹配特定文件名再匹配扩展名，**首个命中**生效（`MATCHERS` 表）；
3. 按规则分组，每份规则文档渲染一次并列出作用文件，作为“targeted review focus”段追加到 system prompt；
4. 内置文档由 `rules/*.md` 编译进二进制（`RULE_DOCS`），测试保证两张表一致。

低信号文件（不作为评审目标）：`*.lock`、`go.sum`、`package-lock.json`、`pnpm-lock.yaml`、`yarn.lock`、`*.md`、`*.markdown`、`*.txt`、`*.rst`、`*.adoc`、`commands.json`、`manifest.yml/yaml`、`.audit-result.json`、`.feedback-state.json`、`.submit-state.json` 等（与服务端 DefaultIgnorePatterns 对齐）。注意 `markdown` 规则存在，但 `.md` 同时被判为低信号——只有在显式评审时才会生效（待确认具体交互）。

### 8.6 全部 47 条规则

规则正文均为英文，首行形如 `[Go] This batch contains Go code; pay extra attention to …`，小节标题为 `####`。总计 1037 行。

**编程语言（28）**

| 规则 | 文件模式 | 行数 | 小节 |
|---|---|---|---|
| `arkts` | `*.ets` | 51 | 拼写/死代码；状态装饰器（@State 等）；组件生命周期；ArkUI 声明式语法；性能；资源访问规范；组件通信；通用 TS 规范；安全 |
| `c` | `*.c`, `*.h` | 33 | 拼写/死代码；malloc/free 配对；内存泄漏；缓冲区溢出防护；安全字符串函数；其他；命名；尺寸类型收窄 |
| `cpp` | `*.cc`, `*.cpp`, `*.cxx`, `*.hpp` | 40 | 拼写/死代码；智能指针；RAII；STL 容器与算法；auto；异常处理完整性；C 接口/返回值；const 正确性；其他；尺寸类型收窄 |
| `csharp` | `*.cs` | 33 | 拼写/死代码；异常处理；易错语义；安全；并发与资源（仅限特定情形）；性能 |
| `cangjie` | `*.cj` | 51 | 类型安全；内存与资源管理；并发；语言惯用法；错误处理；泛型与宏；性能；安全 |
| `clojure` | `*.clj`, `*.cljs`, `*.cljc` | 28 | 拼写/死代码；错误处理；易错语义；安全；并发与资源；性能 |
| `dart` | `*.dart` | 28 | 同上六类 |
| `elixir` | `*.ex`, `*.exs` | 30 | 同上六类 |
| `erlang` | `*.erl`, `*.hrl` | 28 | 同上六类 |
| `go` | `*.go` | 49 | 拼写/死代码；错误处理；nil/panic；并发（仅限特定情形）；资源与性能；协议/时间语义；context；其他陷阱 |
| `groovy` | `*.groovy` | 13 | 动态类型陷阱；安全；健壮性 |
| `haskell` | `*.hs` | 29 | 拼写/死代码；错误处理；易错语义；安全；并发与资源；性能 |
| `java` | `*.java` | 41 | 明显拼写错误；死代码；逻辑错误；严重性能问题；线程安全（仅限特定情形） |
| `kotlin` | `*.kt`, `*.kts` | 42 | 空安全；死代码；函数与表达式简洁性；集合操作优化；协程；类与对象设计；资源管理与作用域函数；性能陷阱；与 Java 互操作；其他 |
| `lua` | `*.lua` | 29 | 拼写/死代码；错误处理；易错语义；安全；并发与资源；性能 |
| `objc` | `*.m`, `*.mm` | 29 | 同上六类 |
| `perl` | `*.pl`, `*.pm` | 12 | 安全；健壮性；语义 |
| `php` | `*.php` | 18 | 安全；易错语义；健壮性 |
| `python` | `*.py` | 41 | 拼写/死代码；异常处理；易错语义；安全；并发与资源；性能；无效防御 |
| `r` | `*.r` | 29 | 拼写/死代码；错误处理；易错语义；安全；并发与资源；性能 |
| `ruby` | `*.rb` | 19 | 安全；异常与 nil；Rails/性能；易错语义 |
| `rust` | `*.rs` | 21 | panic 风险；unsafe/内存；错误处理；并发；其他 |
| `scala` | `*.scala` | 28 | 拼写/死代码；错误处理；易错语义；安全；并发与资源；性能 |
| `shell` | `*.sh`, `*.bash` | 16 | 安全；健壮性；其他 |
| `solidity` | `*.sol` | 15 | 安全（关键）；经济/逻辑；健壮性 |
| `sql` | `*.sql` | 25 | 安全；逻辑正确性；性能（仅关键问题）；数据正确性 |
| `swift` | `*.swift` | 30 | 拼写/死代码；错误处理；易错语义；安全；并发与资源；性能 |
| `ts` | `*.js`, `*.jsx`, `*.ts`, `*.tsx`, `*.mjs`, `*.vue` | 44 | 拼写/死代码；代码质量；React 最佳实践；前端状态/生命周期；异步处理；安全 |

**Web 与标记（4）**

| 规则 | 文件模式 | 行数 | 小节 |
|---|---|---|---|
| `html` | `*.html`, `*.htm` | 9 | 安全；正确性/a11y |
| `css` | `*.css`, `*.scss`, `*.sass`, `*.less` | 9 | 正确性；可维护性/性能 |
| `graphql` | `*.graphql`, `*.gql` | 8 | schema 演进；安全/性能 |
| `markdown` | `readme*.md`, `*.md`, `*.markdown` | 15 | 危险操作指令；配置与供应链误导；测试与使用说明；报告边界 |

**构建工具与依赖清单（7）**

| 规则 | 文件模式 | 行数 | 要点 |
|---|---|---|---|
| `build_gradle` | `build.gradle` | 3 | 生产中避免 snapshot 依赖；版本不在新增行时忽略 |
| `pom_xml` | `pom.xml` | 3 | 新增代码不得含 SNAPSHOT 限定符；未声明版本通常由父 POM 管理 |
| `package_json` | `package.json` | 5 | 禁止 `latest`/`*` 版本；dependencies 与 devDependencies 重复声明 |
| `cmake` | `cmakelists.txt`, `*.cmake` | 9 | 正确性；健壮性 |
| `makefile` | `makefile`, `gnumakefile`, `*.mk` | 9 | 正确性；健壮性 |
| `dockerfile` | `dockerfile`, `dockerfile.*`, `*.dockerfile` | 13 | 安全；正确性/体积；运行时 |
| `python_deps` | `requirements*.txt`, `pyproject.toml`, `setup.py`, `setup.cfg`, `pipfile` | 13 | 供应链安全；打包脚本风险；报告边界 |

**数据、配置与基础设施（8）**

| 规则 | 文件模式 | 行数 | 要点 |
|---|---|---|---|
| `json` | `*.json`, `*.json5` | 2 | 只查 key 拼写，忽略 value |
| `yaml` | `*.yaml`, `*.yml` | 2 | 只查 key 拼写，忽略 value |
| `toml` | `*.toml` | 8 | 正确性；其他 |
| `xml` | `*.xml` | 9 | 正确性；安全 |
| `properties` | `*.properties` | 12 | 拼写错误；配置错误；严重安全问题 |
| `protobuf` | `*.proto` | 9 | wire 兼容性（关键）；正确性 |
| `terraform` | `*.tf`, `*.tfvars` | 12 | 安全；state/正确性；健壮性 |
| `mapper_dao_xml` | `*mapper*.xml`, `*dao*.xml` | 35 | 明显拼写错误；SQL 逻辑错误；严重性能问题；SQL 注入风险 |

规则写法的共同特征（以 `go.md` 为例）：
- 强调“lint 难以发现、容易漏掉的**真实缺陷**”；
- 并发类小节标注“report only in the following cases”，并列出**不要报告**的情形（局部变量、无多 goroutine 证据、只读访问、已正确同步）；
- 拼写错误只在**声明处**报告，不在调用处重复；
- 对数据竞争要求检查同一变量的**所有**访问点，未同步的读是独立缺陷，分开报告；
- 依赖清单类规则普遍有“版本不在新增行时忽略”的报告边界。

新增语言：建 `rules/<name>.md` → 在 `rules.rs` 的 `MATCHERS` 注册模式 → 在 `RULE_DOCS` 注册文档 → `cargo test -p atomcode-review` 验证一致性。

### 8.7 测试与判据

- 规则表一致性测试（每个 MATCHERS 名称在 RULE_DOCS 中存在，反之亦然）。
- 暂停时钟测试共享截止时间（无真实 sleep）。
- `tempfile` 临时 git 仓库对 `code_review` 端到端测试。
- `merge_findings` 去重、`dimension_coverage`、`verify_reconfirms` 单测。

### 8.8 陷阱

- `persona` 全量覆盖会丢失 `report_finding` 协议。
- 只读评审若不限制路径，`grep /` 在容器里会 OOM——必须路径约束。
- `REVIEW_DIMENSIONS.len() == 4` 被 `SmallVec<[_; 4]>` 依赖；增维度要同步容量。

---

## 9. atomcode-host-api

### 9.1 三条原则（lib.rs 头注释）

1. **载荷是意图，不是实现**：“恢复那个会话”，而不是一份用于重建会话的配置或对话。
2. **不泄露会话模型**：前端只看到会话身份变化。
3. **命令要寻址**（ADR 0021 §9）：作用于 live 会话的命令携带调用方所见的 `session`；宿主已切换会话时拒绝执行（`NotFound` / `Stale`），而不是作用到调用方没见过的会话。

### 9.2 核心契约

```rust
#[async_trait]
pub trait HostControl: Send + Sync {
    async fn call(&self, command: HostCommand) -> Result<HostReply, HostError>;
    fn subscribe(&self) -> mpsc::UnboundedReceiver<HostEvent>;
}
pub struct HostConnection {
    pub session: String,
    pub commands: mpsc::UnboundedSender<AgentCommand>,   // handle 协议（单 agent）
    pub events: mpsc::UnboundedReceiver<AgentEvent>,
    pub control: Arc<dyn HostControl>,                   // 宿主控制（跨 agent）
}
```

两层协议：handle 协议（`atomcode_kernel::event`）只谈某个 agent 自己的对话；host-api 谈“哪个会话是 live 的”和“应比 agent 活得久的设置”。前端通过 `HostControl` 访问，永远不知道宿主是谁（coding runtime、daemon、测试）。

所有枚举 `#[non_exhaustive]` 并 `Serialize/Deserialize`。

**`HostCommand`（约 60 个）**按类别：

| 类别 | 命令 |
|---|---|
| 会话 | `NewSession`、`ForkSession`、`Resume{target}`、`ListSessions{working_dir}`、`PreviewSession`、`DeleteSession`、`Rename{title}`、`DisplayHistory`、`History{limit}` |
| 回退 | `Undo`、`RewindPoints`、`Rewind` |
| 模型/推理 | `SwitchModel{model}`、`Models`、`SetReasoningEffort`、`Thinking`、`SetThinking{on}`、`Providers`、`Cost`、`Usage` |
| 模式/目录 | `SetMode{mode}`、`Mode`、`ChangeDirectory{directory}` |
| 设置 | `Settings`、`SetSetting`、`ResetSetting{id}`、`Reload` |
| MCP/工具 | `McpStatus`、`McpTools{server}`、`McpManage`、`McpDetail{server}`、`McpAct`、`ToolCatalog`、`SwitchTool`、`WithdrawMcpTools` |
| 账号 | `SignIn`、`SignOut`、`WhoAmI` |
| 信息 | `Sources`、`Autonomy`、`Changes{scope}`、`Context`、`Recap`、`Readiness`、`Hooks{args}`、`FollowUp{args}`、`TaskSpecs{args}` |
| 后台会话 | `Background`、`BackgroundSessions`、`Foreground{target}`、`StartBackground`、`TellBackground{target,text}`、`DropBackground{target}`、`BackgroundQuestion{target}`、`AnswerBackground` |
| 其他 | `Browser{action: BrowserAction}`、`ImportPatch{bytes}` |

**`HostReply`（34 个）**：`DisplayHistory`、`Hooks`、`FollowUp`、`TaskSpecs`、`PatchImported`、`Done`、`DoneWithNote`、`SessionChanged`、`Sessions`、`SessionPreview`、`Undone`、`RewindPoints`、`McpServers`、`McpTools`、`McpRows`、`McpDetail`、`ToolCatalog`、`Recap`、`Settings`、`Cost`、`Models`、`Autonomy`、`Mode`、`Context`、`History`、`Usage`、`Sources`、`Providers`、`Changes`、`Identity`、`Backgrounded`、`BackgroundSessions`、`BackgroundQuestion`、`Readiness`。`DisplayHistory.seed` 是一次性显示状态，**永不**发给模型或写入 session log。

**`HostEvent`**：`SessionChanged`、`PersistenceFailed`、`Autonomy`、`ModeChanged`、`ModelSelectionPending`、`Suggested`、`GoalEnded`、`BackgroundChanged`。

**`HostError`**：

| variant | 语义 |
|---|---|
| `Busy{reason}` | 宿主忙（如正在回合中） |
| `Cancelled` | 已取消 |
| `SessionInUse{id}` | 会话被其他前端占用 |
| `Unavailable` | 该宿主不支持此命令 |
| `ProviderUnavailable{reason}` | `NotConfigured` / `AuthenticationRequired` / `UnsupportedBuild` |
| `Failed{message}` | 通用失败 |
| `InvalidWorkingDirectory{message}` | 目录非法 |
| `UndoOutOfRange{requested, available}` | 撤销越界 |
| `RewindPointNotFound{turn}` | 回退点不存在 |
| `CodeRewindUnavailable{message}` | 代码回退不可用 |
| `Stale{current: SeqNo}` | 调用方状态过期 |
| `NotFound` | 寻址的会话已不是 live |

辅助值类型：`Mode`、`Setting`、`ModelChoice`、`ModelCost`、`UsageStats`/`UsageWindow`/`TokenTotals`/`DayUse`/`ModelUse`/`ModelSeries`、`Entitlement`、`ProviderChoice`、`ChangeScope`/`FileChange`/`ChangedFile`、`RewindPoint`、`CatalogTool`/`ToolState`、`McpServer`/`McpServerState`/`McpTransport`/`McpAuth`/`McpRow`/`McpServerDetail`/`McpAction`、`StoredSession`、`BackgroundSession`/`BackgroundState`/`BackgroundStats`/`LoggedFact`、`GoalStage`、`Running`、`SourceGroup`/`SourceFile`、`PersonaInfo`。

### 9.3 测试与判据

| 测试 | 判据 |
|---|---|
| `every_host_variant_crosses_the_wire_unchanged` | 所有 command/reply/event/error 样本 JSON 回环相等 |
| `a_command_on_the_live_session_names_it` | 作用于会话的命令都带 `session` |
| `a_transport_crossing_the_wire_carries_no_credentials` | `McpTransport` 序列化后不含凭据 |
| `older_source_files_without_details_still_decode` / `old_autonomy_payloads_keep_unknown_usage_and_final_summary_optional` / `source_summaries_are_optional_on_existing_wire_replies` | 向后兼容：新增字段必须 `serde(default)` |
| `tests/contract.rs::host_control_names_no_implementation` | 源码（去注释后）不得出现 generation、整段对话、agent 配置等实现词汇 |
| `tests/contract.rs` 第二条 | 契约不得使用产品（仓库驱动）专属词汇——命令必须对“不驱动仓库的宿主”也有意义 |

契约测试与契约文件放在同一 crate：“关于某个文件的规则应与该文件放在一起，否则它会一直通过，却在读一个已经不存在的东西。”

### 9.4 陷阱

- 新增字段若不加 `serde(default, skip_serializing_if)` 会打破旧客户端解码。
- 契约体量大（约 60 个命令），`tests/contract.rs` 第二条规则（不得使用产品词汇）与 `Changes`/`ImportPatch` 等命令之间的边界判定**待确认**。

---

## 10. atomcode-tree-host

### 10.1 定位

“为由配置树构建的 agent 提供宿主，同时说两种前端契约”（ADR 0021 handle 协议 / ADR 0022 宿主控制）。它曾在 harness 中，是 harness 依赖 host-api 的唯一理由；迁出后机制层少了一条边，`gates/layers.sh` 统计剩余边。

### 10.2 核心 API

```rust
pub enum Opening { Fresh, Resume(String) }
pub type Registry = Arc<dyn Fn() -> PluginRegistry + Send + Sync>;
pub type Trees    = Arc<dyn Fn(&Opening) -> Result<ConfigTree, String> + Send + Sync>;
pub async fn open(registry: Registry, trees: Trees, first: Opening /*…*/) -> Result<HostConnection, HostError>;

struct TreeHost {
    registry, trees,
    live: tokio::sync::Mutex<Option<Live>>,   // 切换会话期间持有，命令不会打到正在退役的 agent
    events: mpsc::UnboundedSender<AgentEvent>,
    watchers: Mutex<Vec<mpsc::UnboundedSender<HostEvent>>>,
    turning: Arc<AtomicBool>,                 // 依据 agent 自身事件判断是否在回合中
}
struct Live { app: App, commands, session: String, relay: JoinHandle<()> }
```

`Trees` 由调用方决定“恢复”在其树中的含义，通常是 `atomcode_harness::bundle::resume_overlay` 叠加在其 layers 上。树必须带 `ui-handle` 插件，否则没有可连接的 pump。

### 10.3 会话切换流程

```mermaid
sequenceDiagram
  participant FE as 前端（持有固定 channels）
  participant TH as TreeHost
  participant Old as 旧 App
  participant New as 新 App
  FE->>TH: call(NewSession{session: 当前id})
  TH->>TH: session 与 live 不符 → NotFound
  TH->>TH: turning=true → Busy（不在运行回合下替换）
  TH->>TH: lock live
  TH->>New: mount(Opening::Fresh)：registry() + trees(&opening) → App
  TH->>New: relay 任务：把新 agent 事件转发到同一 events channel
  TH->>Old: 退役旧 App，停止旧 relay
  TH-->>FE: HostReply::SessionChanged + HostEvent::SessionChanged
```

已实现：`replace`（New/Resume）、`set_effort`、`list`、`call` 分发、`subscribe`。不支持的命令返回 `Unavailable`；例如执行模式——测试 `this_host_says_it_has_no_execution_mode_rather_than_guessing_one` 要求它明确说“没有”，而不是猜测一个。

### 10.4 测试（tests/host.rs）

| 测试 | 判据 |
|---|---|
| `a_new_session_replaces_the_live_one_behind_the_same_channels` | 前端 channel 不变，会话 id 改变 |
| `a_command_for_a_session_that_is_no_longer_live_is_not_found` | 寻址失效即 `NotFound` |
| `a_session_is_not_replaced_under_a_running_turn` | 回合中拒绝替换 |
| `a_stored_session_is_listed_and_resumed_with_its_history` | 列表与恢复带历史 |
| `the_thinking_level_is_set_on_the_live_session_and_described` | 推理强度设置生效并可描述 |
| `this_host_says_it_has_no_execution_mode_rather_than_guessing_one` | 不支持就明说 |

---

## 11. 跨 crate 设计要点与陷阱汇总

1. **编译期穷尽 + 门禁棘轮**：i18n 的穷尽 match、telemetry 的“每个 variant 至少一个 golden”、review 的 MATCHERS/RULE_DOCS 一致性、host-api 的回环测试——都把“漏改一处”变成编译或测试失败。
2. **先落盘再行动**：telemetry 事件先进磁盘队列；updater 的延迟升级写 `pending.json`；schedule 手动启动前先持久化不确定状态并写回执。任何退出路径（SIGKILL、断电）后都能恢复。
3. **原子替换 + 同目录临时文件**：updater 的 `.download`/`.rolling`/`.bak`，schedule 的 `tempfile.persist`，均依赖同文件系统 rename 原子性。
4. **幂等请求 id**：schedule `apply` 的回执、telemetry 的 claim，均是为“回复丢失后重试”设计。
5. **明确拒绝胜于猜测**：schedule 拒绝 cron/时区；tree-host 不支持的命令返回 `Unavailable`；host-api 寻址失效返回 `NotFound`。
6. **熔断**：updater `MAX_APPLY_ATTEMPTS=3`；telemetry 400/413 丢段防止堵塞；review 回合预算压力与墙钟上限。
7. **Windows 细节**：可重命名运行中 exe 但不能删除/覆盖 → 多槽位；schedule id 拒绝 CON/COM1 等保留名；schtasks 无本地文件。

---

## 12. 对 OpenTMD（Go）可借鉴之处

| AtomCode 做法 | OpenTMD 现状 | 建议 |
|---|---|---|
| i18n 穷尽 match + 门禁 | 文档中文、界面多为硬编码 | 若做双语：用 `type MsgID int` + `map[Locale]map[MsgID]string`，并写测试遍历所有 `MsgID` 检查两种语言都有译文、zh 分支不等于 en；加 `hardcoded_cjk` 计数脚本作棘轮。零依赖放在 `internal/i18n` |
| telemetry 五级开关 | 无遥测 | 若引入，务必默认可关并尊重 `DO_NOT_TRACK=1`；用 `EnvLookup` 接口便于测试；事件先写 `~/.opentmd/telemetry/queue/*.ndjson` 再后台上传；400/413 丢段、401/403 长退避；`scrub` 先于序列化 |
| golden wire 测试 | — | 对 daemon `POST /chat` 的 SSE 事件、session JSON 格式建立 `testdata/golden/*.json`，加“每个事件类型至少一个 golden”的反射测试，防止前端（VS Code 扩展）解码破坏 |
| updater 三段式交换 + sha256 + 延迟升级 + 3 次熔断 | 无自升级（`scripts/build.sh --release` 只产出 dist） | 实现 `opentmd upgrade`：`latest.json{version,binaries{target:{sha256,size}}}` → 同目录 `.opentmd.download` → 校验 → `os.Rename` 三段式；Windows 用多 rolling 槽；包管理器构建用 build tag 禁用自升级；UA 固定 |
| schedule：revision=sha256(字节) CAS、JSONL 运行事实、请求回执、OS 适配 trait | TUI 有 `/loop`、`/goal` 但仅限会话内 | 若做定时任务：`internal/schedule` 定义 `OsScheduler interface{Install;Uninstall;Status}`，launchd/systemd/schtasks 三实现 + 假 `CommandRunner` 测试；明确拒绝 cron 与时区；模型写入经权限 `RequireApprovalAlways` |
| review：只读工具集 + 路径约束 + 行号标注 + 规则按扩展名注入 | 有 `internal/graph`（find_references/trace_chain/blast_radius 等同名工具）、plan 模式只读 | 可直接复用 plan 模式的只读工具清单做 `/review`；借鉴 `annotate_diff_line_numbers`（极大提升定位准确度）、`is_low_signal_file`、`--rules-dir` 覆盖内置规则（`embed.FS` 编译进二进制）；规则文本风格（“只报真实缺陷 + 不要报告的情形”）可作为 skill 模板 |
| 回合预算压力（0.7×max 后提醒尽快产出） | `stepBudget` + `loop_guard` | 在 `runLoop` 接近预算时向模型追加“请收尾/立即报告”的系统提示，避免预算耗尽却零产出 |
| host-api：意图载荷、命令寻址、`non_exhaustive` + 回环测试 | TUI/headless/daemon 共享 `Agent.ChatWithStatus` | daemon HTTP API 的请求体带 `session_id`，宿主已切换时返回 409/404 而不是作用到错误会话；新增字段一律 `omitempty` 并有旧格式解码测试 |
| 契约测试与契约同包、禁止实现词汇的源码扫描 | — | 为 `internal/tool` 公共类型或 daemon API 写“源码扫描”测试，防止 provider 细节泄露进契约层 |

---

## 附：环境变量与 CLI 速查（本文涉及）

| 名称 | crate | 作用 |
|---|---|---|
| `ATOMCODE_TELEMETRY=0` | telemetry | 关闭遥测 |
| `DO_NOT_TRACK=1` | telemetry | 关闭遥测 |
| `ATOMCODE_TELEMETRY_ENDPOINT` | telemetry | 覆盖上报端点 |
| `--no-telemetry` | telemetry（CLI） | 单次关闭 |
| `atomcode telemetry status/disable/dump/recover/clear` | telemetry（CLI） | 查看/关闭/导出/恢复/清理 |
| `ATOMCODE_REVIEW_MAX_ROUNDS` | review | 默认 200，0=不限 |
| `ATOMCODE_REVIEW_MAX_DURATION_SECS` | review | 默认 900，0=不限 |
| `ATOMCODE_TOOL_LOOP_WARNING_THRESHOLD` / `_STOP_THRESHOLD` | review（转 kernel） | 工具循环阈值 |
| `--rules-dir <dir>` | review（CLI） | 运行时覆盖规则 |
| `--lang` / `LC_ALL` / `LC_MESSAGES` / `LANG` | i18n | locale 决议 |
| `/upgrade`、`/upgrade rollback` | updater（TUI） | 升级 / 回滚 |

schedule、tree-host、host-api 源码中不读取任何 `ATOMCODE_*` 环境变量（符合 ADR 0018“配置与环境变量读取集中在 Host”的原则）；updater 也不读环境变量（UA 为编译期常量）。
