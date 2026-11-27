# atomcode-cli：命令行入口、Headless 模式与 ACP 实现

## 概述

`crates/atomcode-cli`（包名 `atomcode`，二进制与库同名 `atomcode`）是 AtomCode 5.2.8 的**唯一产品入口**（ADR 0018 §0 原则 1）。它负责：

- 用 clap 4 解析命令行，覆盖 30 余个子命令；
- 进程级引导：主线程 16 MB 栈、tokio worker 8 MB 栈、日志、待应用升级与 re-exec、panic 崩溃日志；
- 组装 Coding Runtime，然后选择以下四种前端之一交出控制权：
  - 全屏 TUI；
  - headless `-p`（text / JSONL 输出）；
  - ACP stdio 服务（`atomcode acp`，供 Zed 等 IDE 使用）；
  - 进程内 daemon / WebUI（`atomcode daemon`、`atomcode webui`）。

本文覆盖 `src/`（约 6 万行，其中 `main.rs` 6692 行、`acp/` 共约 9.2k 行）与 `tests/`（约 1.4 万行）。daemon 的 HTTP API 见 [daemon.md](./daemon.md)。

本文所有事实均来自 `/home/jiahua/Desktop/ETC/atomcode` 源码，行号以 5.2.8 工作树为准。

---

## 1. 职责与定位

ADR 0018（Host 契约）给出的定位是：host 是**很薄的组装层**，独占以下五件事：

- 入口：`main`、信号、退出码；
- 所有配置与环境变量的读取；
- 组装：profile、UI 行、协议行；
- 接线；
- 资源：会话存储、OS 租约、调度、自更新、遥测、鉴权。

`atomcode-cli` 就是这一层。它对各前端的分工如下：

| 前端 | 入口 | 运行时接法 |
|---|---|---|
| 全屏 TUI | 无子命令 / `--tui` | `host::connect_screen` 把 `CodingRuntime` 包成 `HostConnection` 交给 `atomcode-tui` |
| Headless | `-p` / `--prompt-file` | `run_native_headless_detailed` 直接消费 `CodingRuntimeEvent` |
| ACP | `atomcode acp`（隐藏子命令） | `acp::serve_stdio` → 每个 ACP session 一个 `CodingRuntime`，经 `host::connect` 接线 |
| daemon | `atomcode daemon` | 进程内调用 `atomcode_daemon::run_server` |
| WebUI | `atomcode webui` / TUI `/webui` | `webui_relay::launch` → `atomcode_daemon::launch_webui` |
| 调度 | `atomcode schedule run <id>`（由 OS 定时器触发） | 复用 headless runtime，`strict_unattended` |

关于 `host.rs`（3972 行），它的模块注释说明：这里是 ADR 0021 §5 所说的"把两份契约翻译到 `CodingRuntimeHandle` 上的宿主侧适配器"。它于 2026-09-18 从 `atomcode-coding` 迁入 CLI，目的是消除"Product crate 依赖前端契约"这一反向依赖。

---

## 2. 依赖图位置

来源：`crates/atomcode-cli/Cargo.toml`。

```text
                         atomcode (cli, bin+lib)
   ┌──────────┬──────────┬───────┴───────┬───────────┬───────────┐
   ▼          ▼          ▼               ▼           ▼           ▼
 atomcode-  atomcode-  atomcode-      atomcode-   atomcode-   agent-client-protocol
 tui        daemon     coding/kernel  host-api    harness     (features: unstable_protocol_v2,
 (屏幕)     (HTTP/hub) (runtime)      (HostControl) (plexus)   unstable_elicitation)
   │          │
   │          └─► schedule / codingplan / config / auth / capabilities / telemetry
   └─► config / i18n / plexus
其他直接依赖：updater, review, i18n, telemetry, capabilities(notify/setup/plugin/mcp/atomgit/cc-hooks/migration),
            clap 4 + clap_complete, tokio, reqwest(blocking)
```

- **CLI 依赖 daemon，daemon 不依赖 CLI。** ADR 0028 正是为此把 schedule 下沉到 `atomcode-schedule`，避免 daemon 反向依赖 CLI。
- Cargo features：
  - `distro-pm`：发行版包管理器构建，影响升级 / 卸载行为（细节待确认）；
  - `codingplan-crypto`：CodingPlan 私有签名能力。
- Windows 构建使用 mimalloc 作为全局分配器。

---

## 3. 目录 / 模块地图

| 路径 | 行数 | 职责 |
|---|---|---|
| `src/main.rs` | 6692 | clap `Cli` / `Commands`（600–1190）、`async_main`（1406）、`run`（1644）、TUI / headless 启动、`spawn_native_cli_runtime`（3373）、`headless_auto_approve`（3527）、`run_native_headless_detailed`（3579）、`handle_command`（4216） |
| `src/lib.rs` | 1254 | 库面：只导出需要被 `tests/` 访问的模块（`askpass`、`browser_cmd`、`relay`、`tui_*` 等） |
| `src/host.rs` | 3972 | `HostControl` 适配器 `RuntimeControl`；`connect` / `connect_screen`；`notify_stop_reason`；`readiness_for`；`refused` |
| `src/background.rs` | 2511 | 后台会话：1 个前台 runtime + 至多 `MOST = 16` 个后台 runtime，屏幕只跟前台 |
| `src/headless_json.rs` | 127 | `-p --output-format jsonl` 的 schema v1 |
| `src/acp/` | 9366 | ACP 服务（详见 §7） |
| `src/review.rs` + `review/` | 1816+ | `atomcode review`：PR / diff 代码审查（非交互） |
| `src/schedule_cmd.rs` | 1455 | `atomcode schedule`；执行使用共享 run ledger 与 headless runtime |
| `src/import_cmd.rs` | 1052 | `atomcode import`：扫描 Claude Code / Codex / OpenCode 的资产（provider、skills、sessions），只读报告，`--apply` 才写 |
| `src/webui_relay.rs` | 359 | 宿主拥有的 WebUI 隧道（中继子进程），daemon 保持自己的鉴权 |
| `src/relay.rs` | 610 | `/app` 中继客户端二进制的查找、下载与校验（gitcode release 清单，回退版本 `v0.1.0`） |
| `src/tui_share.rs` | 1084 | `/webui`、`/app`、`/sync`：把当前 TUI runtime 挂进 daemon live hub，实现同一会话多视图 |
| `src/git_auth_cmd.rs` | 235 | `atomcode git-auth`（ADR 0033） |
| `src/askpass.rs` | 29 | `atomcode __askpass`：阻塞地连接 askpass UDS，用 nonce token 换回口令 |
| `src/browser_cmd*.rs` | — | `atomcode browser`：@playwright/mcp 0.0.85 的启用、诊断与禁用 |
| `src/cloud_cmd.rs` | — | `atomcode cloud`：华为云沙箱 MCP |
| `src/grape_*.rs` | — | `atomcode grape connect/status/disconnect` |
| `src/lsp_cmd.rs` | — | `atomcode lsp probe` |
| `src/mcp_setup.rs` | — | `atomcode mcp add/login/logout/add-github-oauth` |
| `src/vision.rs` | — | `VlImagePreprocessor`：文本模型使用视觉模型做 caption |
| `src/desktop.rs` | 212 | `/desktop`：探测并启动桌面 App |
| `src/tui_*.rs` | 多个 | 屏幕侧的宿主命令面板，例如 `tui_resume`、`tui_rewind`、`tui_providers`、`tui_schedule`、`tui_git_auth` |
| `src/uninstall/`、`tui_upgrade/`、`upgrade_progress.rs` | — | 卸载、自升级 |

---

## 4. 启动流程

### 4.1 `main` → `async_main`

```text
main()
 ├─ clipboard helper 快路径 / shell completion 快路径（无副作用退出，tests/shell_completion.rs）
 ├─ ensure_console_utf8()；bootstrap_home()
 └─ 在 "atomcode-main" 线程（16 MB 栈）里建 tokio runtime（worker 8 MB 栈）
     └─ async_main(process_start)                         main.rs:1406
         1. atomcode_auth::git_ssh::worker_exit_code()   —— git-ssh 口令加载 worker 进程直接退出
         2. Browser / GitAuth 子命令先于日志执行（本地诊断不得创建产品目录树）
         3. init_file_logging → <config_dir>/logs/atomcode.log
         4. ATOMCODE_INTERNAL_PREPARE_UPGRADE → run_prepare_upgrade_worker()（main.rs:513）
         5. apply_pending_upgrade + re_exec_self（.bak 二进制或 --dev 跳过），
            设置 ATOMCODE_UPGRADED_FROM（UPGRADED_FROM_ENV）
         6. panic hook → 崩溃日志
         7. run(process_start)                           main.rs:1644
```

### 4.2 `run()` 主分派

```text
run()
 ├─ 预扫 --lang 与 config → build_i18n_command（help 文本本地化）
 ├─ --no-review → ATOMCODE_AUTO_REVIEW=0
 ├─ `schedule run --store <dir>` → 设置 ATOMCODE_HOME（OS 调度器不继承终端环境）
 ├─ askpass 早退（ATOMCODE_ASKPASS_SOCK / ATOMCODE_ASKPASS_TOKEN）
 ├─ --tui --audit / --demo（80x24 headless 渲染自检）
 ├─ telemetry init + offline verdict
 ├─ match cli.command:
 │    Some(Commands::Acp)  → main.rs:2211 组装 AcpServeOptions → acp::serve_stdio
 │    Some(其他)          → handle_command（main.rs:4216）
 │    None / Resume       → TUI 或 headless
 └─ headless_input（-p / --prompt-file）存在 → run_native_headless_detailed
```

---

## 5. 命令行参数与子命令完整清单

### 5.1 顶层参数（`struct Cli`，main.rs:600–770）

| 参数 | 说明 |
|---|---|
| `-p, --prompt <TEXT>` | headless 单次提问（与 `--prompt-file` 属于同一 ArgGroup `headless_input`） |
| `--prompt-file <PATH>` | 从文件读 prompt；不可读时退出码 2 |
| `--output-format text\|jsonl` | 仅 headless 有效，默认 `text` |
| `--ephemeral` | headless 不落盘（`SessionMode::Disabled`），并关闭首条 prompt 自动命名 |
| `--no-tools` | 关闭 tools / skills / mcp / memory / web / review / request_user_input |
| `--require-approval-hook` | headless 必须存在**用户级** approval hook，否则拒绝运行（见 `tests/config_path.rs`） |
| `--follow-up <PROMPT>` | 本回合结束后追加的跟进提示 |
| `--follow-up-new-file <PATH>` | 跟进规格 JSON，上限 128 KiB |
| `--system-prompt` / `--system-prompt-file` | **替换** persona |
| `--append-system-prompt` / `--append-system-prompt-file` | **追加** persona |
| `-c, --continue` | 继续当前项目最近的会话（跳过 delegated 会话和目录不可用的会话） |
| `--resume <ID_OR_NAME>` | 按 id 或名称恢复 |
| `--provider`、`--model` | 覆盖路由；`provider/model` 形式表示完整路由 |
| `--lang` | 界面语言 |
| `--config <PATH>` | 指定 config.toml；显式路径不存在时报错 |
| `--seed-config <PATH>`（env `ATOMCODE_SEED_CONFIG`） | 首次运行时种子配置 |
| `-C, --dir <DIR>` | 工作目录 |
| `--no-review` | 关闭自动审查 |
| `-v, --verbose` | headless text 模式下把诊断写到 stderr |
| `--dev` | 开发模式（跳过 pending upgrade） |
| `--no-telemetry`（global） | 关闭遥测 |
| `-y, --dangerously-skip-permissions` | 自动批准所有审批 |
| `--tui`、`--mascot`、`--theme`、`--probe-terminal`、`--no-mouse`、`--audit`、`--demo` | 屏幕相关 |

### 5.2 子命令（`enum Commands`，main.rs:780）

| 子命令 | 选项 / 子动作 | 要点 |
|---|---|---|
| `import` | `--json --apply --yes` | 扫描其它 agent（Claude Code、Codex、OpenCode，见 `capabilities/src/migration/{claude,codex,opencode}.rs`）的 ProviderConfig / Skills / Sessions；默认只读；有 skipped 时退出码 1 |
| `browser` | `enable\|status\|doctor\|disable` | 写 `mcp.json` 与 `skills/browser-use/SKILL.md`，固定 @playwright/mcp 0.0.85 |
| `cloud` | `enable\|prepare(hidden)\|disable\|status\|doctor` | 华为云沙箱 MCP |
| `grape` | `connect [--server --no-browser]\|status\|disconnect` | — |
| `git-auth` | `remember --key [--lifetime 60..86400]\|unlock\|forget --key\|status [--json]` | ADR 0033：口令只进 OS 凭据库，见 §10 |
| `login` / `logout` / `status` | — | 账号；隐藏别名 `codingplan` 等价于 login |
| `resume [session]` | — | 打开 TUI 并恢复 |
| `upgrade [--force]` / `rollback` | — | 自升级 |
| `review` | `--base / --staged / --pr N / --diff-file \| -`、`--repo --model --api-key --base-url --provider --config`、`--system-prompt[-file] --append-system-prompt[-file]`、`--rules-dir --no-rules --task[-file]`、`--stream-timeout 180 --max-rounds --max-duration --context-window`、`--json --no-web --graph-max-files` | 非交互代码审查，可接入 CI |
| `mcp` | `add <name> <cmd...> [--global -C]`、`add-github-oauth`、`login <name> [--provider --client-id --client-secret-env --scopes]`、`logout` | add-github-oauth 指向 `https://api.githubcopilot.com/mcp/`；client id 可用 env `ATOMCODE_GITHUB_MCP_CLIENT_ID` |
| `lsp probe` | `--file [--line --col --method hover\|definition\|references --no-lsp-init-options --trace]` | LSP 诊断 |
| `daemon` | `--port`（默认 `DAEMON_PORT` = 13456）、`--client vscode\|jetbrains\|webui\|atomcode-air`、`--idle-timeout`（默认 1800s，env `ATOMCODE_DAEMON_IDLE_TIMEOUT`）、`--no-auth` | 进程内调用 `atomcode_daemon::run_server`；token 取自 env `ATOMCODE_DAEMON_TOKEN`，未设置则随机生成 |
| `webui` | `--port`（默认 13457）、`--host 127.0.0.1`、`--no-open`、`--local` | 先检查 `atomcode_daemon::webui::is_built()`；启用 relay 的条件是 `!local && host == 127.0.0.1`；轮询 `atomcode_daemon::webui_port()`，server 停止后进程也退出 |
| `telemetry` | `status\|enable\|disable\|dump [--last 50 --pretty]\|clear\|recover` | — |
| `plugin` | `marketplace add\|remove\|update\|list`、`install\|uninstall\|trust\|untrust <spec>`、`list` | — |
| `uninstall` | `--yes --purge --keep-data --dry-run` | 无 TTY 且无 `--yes` 时退出码 2；`--purge` 与 `--keep-data` 冲突时退出码 2 |
| `setup` | `--force --check --install ast-grep\|context7 --yes --skip` | — |
| `hooks` | `list\|test <name>\|paths` | CC 兼容 hooks（`$ATOMCODE_HOME/hooks.json`、`<project>/.hooks.json`），见 §9 |
| `schedule` | `add / edit / history / list / remove / enable / disable / run / sync` | 见 §8 |
| `completion [shell]` | — | 在任何启动副作用之前退出 |
| `__askpass <prompt>`（hidden） | — | SSH / sudo askpass helper |
| `acp`（hidden） | — | ACP stdio 服务 |

---

## 6. Headless 模式

### 6.1 流程

```text
run_native_headless_detailed (main.rs:3579)
  spawn_native_cli_runtime (3373)
    ├─ 获取 session lease；SessionInUse 且 fork_on_session_in_use → fork_native_session
    ├─ legacy_convert::converge_session（旧 core JSON → native，见 41 §8）
    ├─ --ephemeral → SessionMode::Disabled；--no-tools → 关闭一切能力
    └─ coding_provider_factory() + installed_plugin_hook_source() + VlImagePreprocessor
  wait_mcp_ready → 失败时报错 code=mcp_not_ready
  submit_with_context → 失败时报错 code=submit_failed
  loop CodingRuntimeEvent:
     text 模式：正文 → stdout；-v 时诊断 → stderr
     jsonl 模式：每个事件序列化成一行 JSON → stdout
  stderr 输出恢复提示：`atomcode -p … --resume <id>`
```

`-v` 时写到 stderr 的诊断前缀：

- `[thinking]`
- `[tool→ name] args`、`[tool← ok|error] N chars`
- `[tokens]`、`[context]`、`[compact]`
- `[done]`、`[error]`、`[warning]`、`[rate-limited]`
- `[headless] auto-approved`、`[denied]`

### 6.2 JSONL schema v1（`src/headless_json.rs`）

每行都是以 `type` 为 tag 的对象：

| `type` | 字段 |
|---|---|
| `run.started` | `schema_version`(=1), `session_id \| null`, `provider`, `model` |
| `message.delta` | `text` |
| `reasoning.delta` | `text` |
| `tool.started` | `id`, `name`, `arguments` |
| `tool.completed` | `id`, `content`, `is_error` |
| `usage` | `round`, `turn_id`, `request_id`, `prompt_tokens`, `completion_tokens`, `cached_tokens`, `elapsed_ms`, `reasoning_elapsed_ms` |
| `error` | `message`, `http_status`, `code`, `retryable` |
| `retry` | `kind`（`stream_recovery` / `output_truncation` / `provider_open`）, `attempt`, `max_attempts`, `recovered`, `backoff_secs`, `reason` |
| `warning` | `message` |
| `rate_limit` | `reset_at`, `reset_label`, `seconds_until_reset`, `auto_resuming`, `server_message` |
| `turn.completed` | `stop_reason`, `exit_code`, `duration_ms`, `rounds`, `tool_calls`, `total_tokens`, `prompt_tokens`, `completion_tokens`, `cached_tokens`, `cache_hit_rate`, `ttft_ms`, `snapshot_error` |
| `run.failed` | `exit_code`, `message` |

> `ContextAdded` 刻意不写入 JSONL。源码注释说明：新增事件类型属于 schema 版本决策，不能随手加。

### 6.3 退出码

| 情况 | 退出码 |
|---|---|
| 成功 | 0 |
| Cancelled | 130 |
| Stopped / RateLimited | 保持当前码 |
| 其它 stop reason、SnapshotUnavailable | ≥ 1 |
| 本应为 0、但发生过审批拒绝 | 2 |
| `--prompt-file` 不可读 | 2 |
| runtime 在 turn 终态之前停止 | ≥ 1 |

### 6.4 审批策略（`headless_auto_approve`，main.rs:3527）

```rust
pub(crate) fn headless_auto_approve(strict_unattended: bool, skip: bool, tool: &str) -> bool
```

- `strict_unattended`（schedule 触发的运行）：**全部拒绝**；
- `-y`：全部批准；
- 普通 `-p`：只自动批准 `bash` / `bash_start`。

其余审批在 headless 下走 fail-closed 超时，而 TUI 和 ACP 会一直挂起等待用户回答（ACP 分支调用 `runtime_config_from(..., interactive=true)`）。

### 6.5 resume 解析

搜索顺序：

1. 当前项目 bucket（`legacy_convert::catalog_for_bucket`）；
2. `catalog_for_project`；
3. 全局 `scan_catalog`。

匹配规则是精确 id 优先，否则取最新的同名会话。若会话属于另一个项目，则自动切换工作目录（"Plan A"）并提示；`DirMissing` 或 `NotFound` 时报错。

`apply_cli_runtime_overrides` 的规则：`provider/model` 被视为完整路由；如果模型带账号前缀而该前缀与当前激活账号不匹配，直接报错。

---

## 7. ACP（Agent Client Protocol）实现

### 7.1 模块地图（`src/acp/`）

| 文件 | 行数 | 职责 |
|---|---|---|
| `mod.rs` | 609 | `AcpServeOptions`（124）、`serve_stdio`（149）、`serve_over`（165）、`SharedState`（67）、v1 handler 链与能力声明 |
| `v2.rs` | 1678 | 协议 v2（草案）handler 链 |
| `turn.rs` | 552 | `trait TurnWire`：与协议版本无关的回合驱动 `run_turn` |
| `dispatch.rs` | 1089 | 请求分派、catch-all |
| `sessions.rs` | 1093 | `SessionState`、new / load / resume / close / delete |
| `options.rs` | 976 | config option 目录（mode / reasoning_effort / model） |
| `commands.rs` | 941 | ACP 侧的 slash 命令 |
| `replay.rs` | 411 | `build_replay_entries`：`session/load` 时回放历史 |
| `translate.rs` | 360 | `CodingRuntimeEvent` → ACP `session/update` |
| `discovery.rs` | 357 | `session/list` 分页 |
| `elicitation.rs` | 345 | `request_user_input` → `elicitation/create` |
| `permission.rs` | 313 | 审批 → `session/request_permission` |
| `engine.rs` | 280 | `EngineConfig::from_coding_config`、`to_coding_config`、`spawn_session` |
| `mcp.rs` | 235 | 客户端下发的 MCP 服务器 |

### 7.2 入口与共享状态

```rust
pub struct AcpServeOptions {
    pub engine: Option<crate::acp::engine::EngineConfig>,
    pub provider_factory: Option<Arc<dyn CodingProviderFactory>>,
    pub auto_approve: bool,                         // -y：审批不回问客户端
    pub session_config_options: Vec<SessionConfigOption>,
    pub session_model_resolver: Option<Arc<SessionModelResolver>>,
}
pub async fn serve_stdio(opts: AcpServeOptions) -> anyhow::Result<()>   // stdout 专用于 JSON-RPC
pub async fn serve_over<T>(opts: AcpServeOptions, transport: T) -> anyhow::Result<()>
```

`main.rs:2211` 的 `Commands::Acp` 分支执行以下步骤：

1. 设置 `HEADLESS_MODE=true`，此后禁止任何 banner 输出；
2. 用与 TUI 相同的方式加载 config，并调用 `apply_cli_runtime_overrides`；
3. 调用 `runtime_config_from(..., interactive=true)`；
4. `provider_factory = atomcode_daemon::coding_provider_factory()`。注释说明：每个 ACP session 都绑定独立的鉴权 provider，以免网关会话亲和性被第一个会话"钉死"；
5. 组装 `session_config_options`。

`SharedState` 持有以下内容：

- `sessions`、`engine`、`provider_factory`、`auto_approve`、`config_options`；
- `msg_ids`：`AtomicU64`，生成 `"m1"`、`"m2"` 等消息 id；
- `client_elicitation_form`：客户端是否支持 form 形式的 elicitation。

SDK 用 `protocol_router().with_v1(..).with_v2(..)` 为每条连接选择一条处理链；连接 EOF 时调用 `shutdown_sessions`。

### 7.3 v1 能力与方法

**声明的能力**：

- 支持：`loadSession`、prompt 中的 image、MCP over http（不支持 sse）、session 的 `list` / `delete` / `close` / `resume` / `additionalDirectories`；
- **不声明**：auth、fs、terminal（文件和终端都由 agent 自己在本地执行）。

| 方法 | 行为 |
|---|---|
| `initialize` | 记录客户端是否支持 form elicitation |
| `session/new` | `handle_new_session` → 发出 `available_commands_update` 通知 |
| `session/resume` | 静默恢复，**不回放** |
| `session/load` | 先恢复，再把历史经 `build_replay_entries` 转成 v1 updates 回放，最后才响应 |
| `session/set_mode` | build / accept_edits / bypass（= Auto）/ plan |
| `session/set_config_option` | mode、reasoning_effort（off / high / max）、model（仅在配置了逻辑模型时出现） |
| `session/close`、`session/delete`、`session/list` | — |
| `session/prompt` | 用 `cx.spawn` 异步执行，保证执行期间 cancel 和权限应答仍能流入 |
| 通知 `session/cancel`、`$/cancel_request` | 取消当前回合 |

catch-all dispatch **只对未知的 Request 报错**，Response 和 Notification 一律放行。这一点修复过一个 bug：权限请求的应答（Response）曾被 catch-all 吞掉，导致审批永远挂起。

### 7.4 v2 链（`v2.rs`，草案）

与 v1 的差异：

- `session/prompt` 立即回 `{}` 作为 ack，随后通过 `state_update` 推送状态：先 `running`，结束时推 `idle(stopReason)`；
- 每个 chunk 都带 `messageId`；
- **不拦截**本地 slash 命令；
- 支持的方法：initialize、new、prompt、cancel、cancel_request、close、delete、list、resume（`replayFrom: start`）、set_config_option；
- config option 目录内部以 v1 形状存储，只在协议边界转换为 v2 形状。

### 7.5 `TurnWire`：协议无关的回合驱动

```rust
pub(crate) trait TurnWire {
    type Update: Send;                                   // 该链的 session/update 类型
    fn notify(&self, update: Self::Update) -> Result<(), agent_client_protocol::Error>;
    fn running_update(&self) -> Option<Self::Update>;    // v2: state_update(running); v1: None
    // ... 拦截本地 slash 命令、翻译事件、终态 → stop reason
}
```

`run_turn` 只写一份，v1 和 v2 各自实现 `TurnWire`。传输层出错时直接拆除连接，按约定这只用于传输真正失效的情况。

### 7.6 会话标识与状态

线上的 session id 形如 `acp-<native id>`，与 native 会话直接一一对应，**没有额外映射表**。

`SessionState` 的字段：

- 控制与事件：`commands`（`AgentCommand` 发送端）、`control`（`HostControl`）、`events`、`_front_end`；
- 运行状态：`persistence_failure`、`goal_ended`、`native_id`、`cwd`、`current_mode`、`config_options`、`usage`、`todo_calls`、`title`、`additional_directories`、`catalog`。

`derive_title` 的规则：取首行，最多 40 个字符，跳过形似 slash 命令的 prompt。

### 7.7 事件翻译（`translate.rs`）

| CodingRuntimeEvent | ACP update |
|---|---|
| TextDelta / Invoked | `agent_message_chunk` |
| Reasoning | `agent_thought_chunk` |
| ToolStarted | `tool_call`（status `in_progress`，含 `rawInput`；`kind` 由工具名启发式 `tool_kind` 推断） |
| ToolResult | `tool_call_update`（`completed` / `failed`，可带图片） |
| PolicyIntervention | 一条提示消息 |
| Usage | `usage_update(used, size)` |
| todo 工具调用 | plan update（见测试 `v2_plan_update_from_todo`） |

stop reason 映射：

| runtime | ACP StopReason |
|---|---|
| Stopped | `EndTurn` |
| MaxRounds / MaxContinuations / RepeatLoop / ToolLoopDetected | `MaxTurnRequests` |
| Cancelled | `Cancelled` |
| PromptRejected / PolicyDenied | `Refusal` |
| ProviderError / InternalError / Timeout | JSON-RPC error |

### 7.8 审批、Elicitation 与 MCP

- **审批**（`permission.rs`）：
  - 提供给客户端的选项只有 `allow_once`、`allow_always`、`reject_once`，**没有 `reject_always`**；
  - 选项映射到 runtime 的取值：allow_once → `{"decision":"allow"}`，allow_always → `{"decision":"allow","remember":true}`，其余（包括连接 EOF）→ deny；
  - 测试 `v1/v2_pending_permission_eof_fails_closed_and_releases_native_session` 覆盖了 EOF 时 fail-closed 并释放 lease 的行为。
- **Elicitation**（`elicitation.rs`）：
  - 客户端支持 form 时，`request_user_input`（最多 4 个问题）转成 `elicitation/create`（form mode）；
  - 否则直接 declined（fail closed），见测试 `request_user_input_fails_closed_without_form_capability`。
- **客户端 MCP**（`mcp.rs`）：
  - 接受 stdio（command 必须是绝对路径）和 http；
  - 两者的 source 都是 `Driver`，`trust=false`；
  - SSE 被忽略并记日志。

### 7.9 Slash 命令与会话发现

- ACP 本地 slash 命令（`commands.rs`）：`model`、`status`、`config`、`diff`、`usage`、`cost`、`context`、`compact`、`undo`、`plan`、`build`、`auto`、`effort`、`help`、`todo`。它们与 agent 自己注册的命令目录合并，重名时本地命令优先。
- `session/list`（`discovery.rs`）：
  - 每页 50 条，cursor 前缀为 `atomcode-v1:`；
  - cwd 过滤参数必须是绝对路径；
  - 排除 LegacyOnly 和 delegated 会话，fork 链折叠为一条。
- `engine.rs`：
  - `to_coding_config` 设置 `request_timeout=None`、`interactive=true`；
  - `spawn_session` 在 runtime build **之前**把前端交入，因此第一批事件就有接收者。

### 7.10 时序：一次 v1 prompt

```text
Client                         atomcode acp                       CodingRuntime
  │ session/prompt ───────────▶ cx.spawn(run_turn)
  │                              │ commands.send(Submit) ─────────▶
  │ ◀── session/update(agent_message_chunk …) ◀── translate ◀── TextDelta/ToolStarted…
  │ ◀── session/request_permission ◀── permission.rs ◀── RuntimeRequest(approval)
  │ ──── response {optionId} ──▶ catch-all 放行 Response → control.respond
  │ ◀── session/update(tool_call_update completed)
  │ ◀── response {stopReason: end_turn} ◀── TurnCompletion(Stopped)
```

---

## 8. 调度（`schedule_cmd.rs`，ADR 0028）

```text
atomcode schedule add --title T --prompt P [--cwd D]
        (--daily HH:MM | --weekly N@HH:MM | --every Nm | --hourly)
        [--mode plan|accept_edits|auto]   (默认 plan；auto 实际封顶为 AcceptEdits)
        [--notify off|important|all]
atomcode schedule edit <id> ... --expected <revision>
atomcode schedule history <id> [--limit 20 --cursor N]
atomcode schedule list | remove | enable | disable | sync
atomcode schedule run <id> [--request-id R --expected-revision V] [--store DIR(hidden)]
```

- `--cron` 会被**明确拒绝**；不支持一次性任务和任意时区，规则是"拒绝而不是猜"。
- 触发由 OS 调度器负责（launchd / systemd / Task Scheduler）。OS 任务通过 `--store` 显式传入 schedules 目录，因此不依赖终端环境变量（测试 `os_style_launch_uses_its_saved_store_without_inheriting_terminal_environment`）。
- 每个任务绑定固定的 native session；同一任务的运行用进程租约互斥；run 记录 append-only；手动 launch 在 spawn 之前先持久化"不确定"状态，确认丢失时**绝不静默重跑**（`a_correlated_manual_run_is_not_executed_twice_after_failure`）。
- `run` 的退出码为 0 / 1 / 130；工作目录缺失时返回非 0（`schedule_run_propagates_nonzero_exit_when_working_dir_missing`）。
- 模型通过工具写调度时需要显式同意（`requires_explicit_approval`，即使在 Auto 模式下也会保留这次请求）；无人值守运行默认没有调度管理能力。

---

## 9. Hooks 与 Webhook

- **当前唯一生效的 hook 系统**：CC（Claude Code）兼容的 JSON hooks。
  - 位置：`$ATOMCODE_HOME/hooks.json` 和 `<project>/.hooks.json`；
  - 事件：`PreToolUse`、`PostToolUse`、`PostToolUseFailure`、`SessionStart`、`SessionEnd`、`UserPromptSubmit`、`Stop`、`StopFailure`；
  - 管理命令：`atomcode hooks list|test <name>|paths`。
- 旧的 TOML webhook 引擎和 `async_webhook` **已移除，不再触发**（docs/webhook-guide.md、async-webhook-*.md）。官方推荐的 webhook 做法是写一个 shell hook，在里面 `curl` 目标端点。
- headless 的 `--require-approval-hook` 要求存在用户级 hook；只有项目级 hook 时拒绝运行，用于防止仓库自带 hook 自我授权（`headless_required_approval_rejects_a_project_hook_without_a_user_hook`）。

---

## 10. Git 鉴权与 askpass（ADR 0033、docs/git-auth.md）

- `git-auth status [--json]` 只做本地探测：`ssh-add -l` 和查询 credential-helper 的设置名，每项探测有 5 秒期限，并且丢弃身份信息和输出。
- `remember --key <path>` 的行为：
  - 必须在真实终端里隐藏输入口令，拒绝管道输入（测试 `remember_refuses_piped_secrets...`）；
  - 先把 key 加载进当前 agent 来验证口令，验证通过后才存入 OS 凭据库（macOS / Windows 原生，Linux 用 `secret-tool`）。
- 注册信息存放在 `auth/ssh-keys.json`，只包含：规范化路径、文件 hash、产品 home 命名空间、可选的生命周期、启用 / 清理状态。
- 自动加载的时机：新建 CLI 会话（TUI、headless、后台、调度、ACP）以及 daemon 启动时（daemon `lib.rs:8103` 调用 `git_ssh::unlock_registered`）。加载在隔离 worker 中进行，每个 key 最多 35 秒，最多 8 个注册。
- 子进程环境统一设置 `GIT_TERMINAL_PROMPT=0`。没有 TUI askpass 服务时，额外设置 `SSH_ASKPASS_REQUIRE=never` 和 `GCM_INTERACTIVE=never`。
- `__askpass`（`askpass.rs`）：连接 `ATOMCODE_ASKPASS_SOCK`，发送 `ATOMCODE_ASKPASS_TOKEN` nonce 和 prompt 文本，读回口令。它只服务于交互式 TUI 场景。

---

## 11. WebUI / `/app` / `/sync` 共享（`tui_share.rs`、`webui_relay.rs`、`relay.rs`）

- TUI 的 `/webui`、`/sync`、`/app` 会把**当前前台 runtime** 绑定到 daemon 的 `LiveViewHub`（`native_live::register_embedded_runtime`），浏览器或手机看到并操作的是**同一个会话**，不会创建第二个 runtime（docs/live-transport-convergence-plan.md LT4）。
- `webui_relay::launch(host, port, sync, open, remote)` 的步骤：
  1. 调用 `atomcode_daemon::launch_webui` 启动或复用进程内 server，并 mint 一次性 token；
  2. relay 启用时，通过 `set_webui_relay_starter` 注册一个"按需启动隧道"的回调（供 `POST /tunnel/start` 调用）；
  3. 在 `remote` 模式下立即启动隧道，生成手机 URL `"{base}/webui/[?sync=1]#relay=<route>&token=<token>"`。token 放在 fragment 里，因此不会发给服务器。
- `relay_base` 的约束：中继地址必须是 HTTPS（仅回环地址允许 HTTP），且不得包含 userinfo、query 或 fragment。
- `relay.rs` 从 gitcode 发布清单 `relay-latest.json` 解析中继客户端版本并下载、校验；清单不可用时回退到 `v0.1.0` 和内置的 hash 表。
- 退出登录时先停止共享，再删除凭据（`tests/sign_out_stops_sharing.rs`）。

---

## 12. 宿主控制契约（`host.rs` ↔ `atomcode-host-api`）

```rust
#[async_trait]
pub trait HostControl: Send + Sync {
    async fn call(&self, command: HostCommand) -> Result<HostReply, HostError>;
    fn subscribe(&self) -> mpsc::UnboundedReceiver<HostEvent>;
}
pub struct HostConnection {
    pub session: String,
    pub commands: mpsc::UnboundedSender<AgentCommand>,
    pub events: mpsc::UnboundedReceiver<AgentEvent>,
    pub control: Arc<dyn HostControl>,
}
pub fn connect(runtime: CodingRuntime, front_end: Arc<FrontEnd>, config: CodingAgentConfig,
               host_config: Option<Arc<dyn HostConfig>>) -> Result<HostConnection, String>
pub fn connect_screen(...)  // 同上；启动时的 ProviderUnavailable 改由 Readiness 状态行展示
```

- `HostConnection` 的生命周期长于任何单个 agent。宿主替换会话时，前端保留原来的 channel，只会收到 `HostEvent::SessionChanged`（ADR 0022 §2/§3）。`/resume`、`/new`、后台切换都走这条路。
- `connect` 内部调用 `tui_share::remember(control)`：共享需要 runtime 句柄，但该句柄不在宿主契约里，所以交给产品层。
- `background.rs`：屏幕拿到的 `HostConnection` 是"转手"的，换前台就是换屏幕跟随的流。每个后台 runtime 都是独立的 `CodingRuntime`，**不是**第二个生命周期 owner。

---

## 13. 配置与环境变量（CLI 侧）

| 变量 | 作用 |
|---|---|
| `ATOMCODE_HOME` | 产品目录（`schedule run --store` 会改写它） |
| `ATOMCODE_SEED_CONFIG` | 首次运行的种子配置（对应 `--seed-config`） |
| `ATOMCODE_AUTO_REVIEW` | `--no-review` 时设为 0 |
| `ATOMCODE_INTERNAL_PREPARE_UPGRADE` | 升级准备 worker 模式 |
| `ATOMCODE_UPGRADED_FROM` | re-exec 后告知新进程"从哪个版本升级而来" |
| `ATOMCODE_ASKPASS_SOCK` / `ATOMCODE_ASKPASS_TOKEN` | askpass helper |
| `ATOMCODE_DAEMON_TOKEN` / `ATOMCODE_DAEMON_IDLE_TIMEOUT` | `atomcode daemon` |
| `ATOMCODE_GITHUB_MCP_CLIENT_ID` | `mcp login` 的 GitHub OAuth client |
| `ATOMCODE_WEBUI_DEV` | WebUI 开发反代（daemon 侧） |
| `GIT_TERMINAL_PROMPT` / `SSH_ASKPASS_REQUIRE` / `GCM_INTERACTIVE` | 由启动器为子进程设置 |

---

## 14. 错误语义

- 显式指定的 `--config` 不存在时，headless 和 ACP 都会报错（`missing_explicit_config_is_reported_by_headless_and_acp`）。
- ACP：
  - 引擎未配置时（`engine: None`），handler 返回错误并提示用 `atomcode acp` 启动；
  - 一个回合出错不会影响同一 session 的下一个回合（`error_turn_does_not_poison_next_prompt_on_same_session`）；
  - 断线时正在执行的 native 回合会正常收尾，并释放 lease（`v2_disconnect_finishes_inflight_native_turn_and_releases_lease`）。
- Headless：见 §6.3 的退出码表，审批被拒时降级为退出码 2。
- `uninstall`：参数冲突或无 TTY 时退出码 2。

---

## 15. 测试（`crates/atomcode-cli/tests/`）

| 文件 | 行数 | 代表用例 |
|---|---|---|
| `acp_end_to_end.rs` | 2745 | `initialize_new_prompt_streams_and_stops`、`resume_reconnects_to_persisted_session`、`error_turn_does_not_poison_next_prompt_on_same_session`、`v2_client_negotiates_and_runs_prompt_lifecycle`、`session_config_options_mode_and_effort`、`slash_commands_and_plan_updates`、`the_commands_the_agent_registered_are_advertised_here_too`、`message_ids_advance_per_model_round_within_a_turn`、`request_user_input_maps_to_elicitation_create`、`request_user_input_fails_closed_without_form_capability`、`additional_directories_round_trip_and_validation`、`v2_approval_uses_v2_request_shape`、`v2_plan_update_from_todo`、`v2_disconnect_finishes_inflight_native_turn_and_releases_lease`、`v1/v2_pending_permission_eof_fails_closed_and_releases_native_session` |
| `acp_initialize.rs` | 12 | `serve_stdio_symbol_exists` |
| `host.rs` | 4619 | `a_busy_session_is_resumed_as_an_announced_fork`、`a_session_a_newer_build_wrote_is_listed_and_refused`、`a_question_reaches_the_front_end_and_its_answer_goes_back`、`an_undo_through_host_control_hands_the_prompt_back...`、`a_rewind_through_host_control_goes_back_to_a_listed_turn`、`runtime_errors_are_host_errors_by_the_table` |
| `tui_bg.rs` | 3554 | `a_turn_keeps_running_after_bg_and_its_result_is_there_on_return`、`bg_drop_cancels_a_running_one`、`a_foreign_busy_resume_is_rejected_without_a_fork_or_project_rebinding`、`a_review_runs_in_a_background_session_by_default` |
| `tui_front.rs` | 1601 | `every_retired_command_has_a_live_replacement`、`commands_typed_mid_turn_say_what_they_wait_for` |
| `schedule_run_exit_code.rs` | 182 | 见 §8 |
| `git_auth.rs` | 103 | `status_uses_only_local_probes...`、`remember_refuses_piped_secrets...` |
| `config_path.rs` | 57 | 见 §14 |
| `browser_live.rs` / `browser_origin.rs` / `browser_setup.rs` | 727 / 192 / 149 | 真浏览器验收（opt-in）、origin 策略、可逆 setup |
| `script_parity.rs` | 108 | `shell_script_matches_rust`、`powershell_script_matches_rust`（安装脚本与 Rust 逻辑一致） |
| `shell_completion.rs` | 21 | `completion_exits_before_startup_side_effects` |
| `askpass_helper.rs`、`setup_cli.rs`、`telemetry_cmd.rs`、`uninstall_integration.rs`、`sign_out_stops_sharing.rs` | — | 见各节 |

ACP 测试使用 SDK 的 `Channel::duplex()` 搭建内存双工通道，并用 dummy engine 驱动（docs/acp-sdk-handler-notes.md）。SDK 的 dispatch 循环是**单任务**的，因此任何长时间运行的 handler 都必须 `spawn`，否则审批应答进不来。

---

## 16. 设计要点与陷阱

1. **stdout 归属**：ACP 和 jsonl 模式下 stdout 只能输出协议内容。ACP 分支设置 `HEADLESS_MODE` 后禁止 banner；daemon `live_api.rs` 在 clippy 下 `deny(print_stdout)`，因为它运行在 TUI 进程内。
2. **SDK 单任务 dispatch**：`session/prompt` 必须 `cx.spawn`；catch-all 必须放行 Response，否则权限应答被吞，审批永远挂起。
3. **审批 fail-closed 的三种形态**：headless 超时拒绝、ACP 在 EOF 时拒绝、无 form 能力时 elicitation 直接 declined。调度运行（strict_unattended）一律拒绝。
4. **一个会话一个 owner**：通过 session lease 保证。遇到 `SessionInUse` 时 fork 并明确告知（"announced fork"），而不是并发写同一个会话。
5. **每个 ACP session 一个 provider 实例**：避免网关会话亲和性被第一个会话钉死。
6. **JSONL 事件集合是版本化契约**：新增事件类型必须提升 `schema_version`。
7. **宿主读取全部配置和环境变量**：OS 调度触发时通过 `--store` 显式传入目录，而不是依赖继承来的环境变量。
8. **旧 TOML webhook 已删除**：文档仍在，但引擎不再触发；不要被旧文档误导。

---

## 17. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

1. **Headless JSONL schema**：OpenTMD 的 `-p` 目前只有 text 输出（`Agent.ChatToWriter`）。可以照搬 `run.started / message.delta / tool.started / tool.completed / usage / turn.completed / run.failed`，加上 `schema_version`，并把退出码规范为 0 / 1 / 2 / 130，便于 CI 集成。
2. **headless 审批策略分级**：普通 `-p` 只自动批准 shell，`-y` 全部批准，调度运行全部拒绝，被拒时退出码 2。这可以与 OpenTMD 的 `permission.Classify` 三级结合：`RequireApprovalAlways` 在 headless 下永远拒绝。
3. **ACP 适配**：在 Go 中实现 ACP stdio 服务即可接入 Zed 等编辑器，最小集合为 `initialize / session/new / session/prompt / session/cancel / session/request_permission / session/update`。需要注意三点：
   - prompt 处理必须异步，不能阻塞读循环；
   - 权限应答属于 Response，不能被通用分派吞掉；
   - 断线时 fail-closed 并释放会话锁。
4. **`TurnWire` 抽象**：把"回合驱动"与"协议编码"分离。OpenTMD 的 TUI、headless 和 daemon 已共享 `ChatWithStatus`，可以再引入一个 `TurnSink` 接口统一事件投影。
5. **`--require-approval-hook`**：要求审批 hook 来自用户级配置，防止仓库自带的 `.opentmd/hooks.json` 自我授权。这与 OpenTMD 的 trust 机制互补。
6. **调度的"拒绝而不是猜"**：不支持 cron 就明确报错；手动触发先持久化"不确定"状态再执行，避免重复执行。
7. **askpass 与 `GIT_TERMINAL_PROMPT=0`**：OpenTMD 的 `run_shell` 应默认设置该变量，避免 git 在无 TTY 时卡死；凭据只进 OS 凭据库，绝不进入模型上下文。
