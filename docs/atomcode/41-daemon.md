# AtomCode Daemon（atomcode-daemon）深度分析

## 概述

`crates/atomcode-daemon` 是 AtomCode 的本地 HTTP/SSE 服务层，基于 axum 0.7。它为 VS Code / JetBrains 扩展、浏览器 WebUI、移动端 `/app` 中继以及 TUI 内嵌的 `/webui` 提供统一的 REST + SSE API。它并不拥有 Agent 循环：真正的会话运行时是 `atomcode_coding` 的 `CodingRuntime`，daemon 只负责三件事：

- 启动和绑定运行时（`kernel_runtime.rs`、`native_live.rs`）；
- 通过 `live_hub.rs` 做事件扇出、回放和关联控制的路由；
- 把会话目录、配置、Provider、鉴权、调度、工作台等能力以 HTTP 端点的形式暴露出来。

源码规模约 3.9 万行（`wc -l src/*.rs` 合计 38 992 行）。最大的几个文件：

| 文件 | 行数 |
|---|---:|
| `lib.rs` | 12 768 |
| `legacy_convert.rs` | 4 555 |
| `live_hub.rs` | 4 418 |
| `live_api.rs` | 4 413 |

本文所有路径相对 `/home/jiahua/Desktop/ETC/atomcode/crates/atomcode-daemon/`，版本为 workspace 5.2.8。CLI 侧的调用方见 [40-cli-and-acp.md](./40-cli-and-acp.md)。

---

## 1. 职责与定位

| 职责 | 说明 | 主要位置 |
|---|---|---|
| HTTP 宿主 | axum Router：公开路由加受保护路由，带 CORS、活动跟踪、空闲退出 | `src/lib.rs:8097` `run_server` |
| 鉴权 | daemon token（Bearer / Cookie）、`/app` 用户 ID 校验、token 文件 0600 | `src/auth_token.rs`、`src/daemon_token_file.rs`、`lib.rs:82-110` |
| 无状态聊天 | `POST /chat`，每个请求临时驱动一个原生运行时，并把事件转成 `ChatEvent` SSE | `lib.rs:5614` `chat_stream` |
| 实时会话 | `GET /live` SSE 加一组 `POST /live/*` 控制端点，与 TUI 共享同一个 `CodingRuntime` | `src/live_api.rs`、`src/live_hub.rs`、`src/native_live.rs` |
| 会话目录 | 列表、搜索、详情、transcript、重命名、删除、修复；兼容旧 core JSON 会话 | `lib.rs` sessions/projects handler、`src/legacy_convert.rs` |
| 配置与 Provider | 配置读写、Provider / 账户 / 模型档案的增删改、模型发现 | `api_config.rs`、`api_provider.rs`、`api_provider_accounts.rs` |
| 账号与 CodingPlan | 浏览器登录轮询、用量统计 | `api_auth.rs`、`api_codingplan.rs` |
| 自动化调度 | 计划任务的 CRUD、历史、手动运行、变更 SSE | `src/api_schedule.rs` |
| 工作台 | 文件树、预览、文本编辑、git status/diff、PTY 终端 | `src/workbench.rs` |
| 斜杠命令 | `POST /command`，无状态执行 `/fork /undo /cost …` | `src/commands.rs` |
| WebUI | 嵌入 `webui/dist` 静态资源，提供 SPA 回退、dev 代理和启动器 | `src/webui.rs`、`lib.rs:6999-7100` |

### 三种启动形态

1. **独立二进制** `atomcode-daemon`（`src/main.rs`，207 行）。由 IDE 扩展 spawn，参数靠手写解析。
2. **CLI 子命令** `atomcode daemon`（位于 CLI crate，见 40 号文档）。它调用库函数 `run_server`。
3. **进程内 WebUI**：TUI 的 `/webui` 或 `atomcode webui` 调用 `launch_webui`（`lib.rs` 约 7000 行附近），在当前进程内起一个 server，并通过 `native_live::register_embedded_runtime` 共享 TUI 的运行时。由于运行在 TUI 进程内，`live_api.rs` 用 `#![deny(clippy::print_stdout, clippy::print_stderr, clippy::dbg_macro)]` 禁止直接打印，避免污染终端画面（测试 `no_console_prints_in_live_path` 会守护这一点）。

依赖方向：CLI 依赖 daemon，daemon 不依赖 CLI。

---

## 2. 依赖图

```text
                 ┌──────────────────────────┐
                 │ atomcode-cli (bin)       │
                 │  daemon / webui / TUI    │
                 └────────────┬─────────────┘
                              │ run_server / launch_webui / native_live
                 ┌────────────▼─────────────┐
 IDE 扩展 ──HTTP─▶ atomcode-daemon (lib+bin)│◀──HTTP/SSE── WebUI / relay(/app)
                 └─┬───┬───┬───┬───┬───┬───┘
                   │   │   │   │   │   │
       ┌───────────┘   │   │   │   │   └────────────┐
       ▼               ▼   ▼   ▼   ▼                ▼
 atomcode-coding  kernel config auth capabilities  schedule / codingplan / telemetry
 (CodingRuntime,  (会话存储、
  RuntimeMode)     SessionManager)
```

外部 crate（`Cargo.toml`）：

- `axum` 0.7、`tower-http`（cors）、`tokio-stream`：HTTP 与 SSE；
- `rust-embed`：嵌入 `../../webui/dist/`，开启 `allow_missing`，未构建前端时依然能编译；
- `portable-pty`：工作台终端；
- `qrcode`：生成 SVG 二维码，供 relay / `/app` 扫码使用；
- `sha2`：`/health` 中的 binary hash。

---

## 3. 模块地图

| 模块 | 行数 | 职责 |
|---|---:|---|
| `main.rs` | 207 | 独立二进制入口：参数解析、bootstrap、迁移、鉴权、`run_server` |
| `lib.rs` | 12 768 | `ServerOpts`/`AppState`、路由表、几乎所有非 live handler、`/chat` SSE、WebUI 启动器、空闲看门狗 |
| `auth_token.rs` | 305 | `WebuiTokenStore`、`require_webui_token`、`require_app_user_id`、cookie 命名 |
| `daemon_token_file.rs` | 89 | `~/.atomcode/daemon-<port>.json` 的写入与删除（0600） |
| `live_api.rs` | 4 413 | `/live` SSE 与全部 `/live/*` 控制端点、`LiveWireEvent`、`/approval_mode` |
| `live_hub.rs` | 4 418 | 运行时绑定、join/replay、代际、请求关联、广播 |
| `native_live.rs` | 999 | 全局 facade：headless 运行时的确保/租约，嵌入式 TUI 注册 |
| `kernel_runtime.rs` | 711 | 原生运行时的启动（`start_native_runtime*`、`spawn_native_runtime_for_session_deferred*`），以及 `DaemonVlImagePreprocessor` |
| `runtime_host.rs` | 353 | 运行时宿主适配：provider 工厂、插件 hook 源、插件 skill 目录、CodingPlan 限流源 |
| `permission_bridge.rs` | 259 | `/chat` 路径下审批与用户输入的 (session, call, approval) 关联，每个路由只能被认领一次 |
| `legacy_convert.rs` | 4 555 | 旧 core-session-json 的冻结 DTO、收敛式导入器（v4）、目录视图 |
| `display_history.rs` | 228 | 消息分页游标，并校验被省略的前缀 |
| `transcript_view.rs` | 475 | transcript 查询视图 |
| `commands.rs` | 1 641 | `POST /command` 的无状态斜杠命令执行器 |
| `api_schedule.rs` | 184 | `/schedules*` 路由 |
| `workbench.rs` | 574 | `/workbench/*` 文件、预览、文本、git、PTY |
| `api_config.rs` | 581 | `/config*` |
| `api_provider.rs` | 1 973 | `/providers*`、模型发现、账户模型 |
| `api_provider_accounts.rs` | 1 437 | `/provider-accounts*`、`/model-profiles*` |
| `api_auth.rs` | 708 | `/auth/*` 浏览器登录 |
| `login_state.rs` (+tests) | 253 / 219 | 登录会话记录（上限、过期） |
| `api_codingplan.rs` | 830 | `/codingplan/*` |
| `project_preferences.rs` | 239 | 项目偏好（隐藏、默认目录等） |
| `mention_search.rs` | 106 | `@` 引用候选，用于 `/sessions/references` 与 `/fs/search` |
| `tool_images.rs` | 156 | 工具结果中的图片提取 |
| `git_branch.rs` | 37 | `/project/git-branch` |
| `webui.rs` | 157 | 静态资源、SPA 回退、`ATOMCODE_WEBUI_DEV` 代理 |
| `approval_mode.rs` | 27 | `ApprovalMode = RuntimeMode` 及其线格式 |
| `trace.rs` / `telemetry_scope.rs` | 62 / 28 | `ctrace!` 诊断、遥测作用域 |

---

## 4. 核心类型

### 4.1 `ServerOpts`（`lib.rs:8029`）

```rust
pub struct ServerOpts {
    pub host: String,
    pub port: u16,
    pub cli_override: Option<SessionMode>,      // 遥测/客户端模式
    pub idle_timeout_secs: u64,                 // 0 = 不自动退出
    pub startup_mode: ...,
    pub webui_tokens: Option<WebuiTokenStore>,  // None => 不鉴权
    pub working_dir_override: Option<PathBuf>,
    pub quiet: bool,                            // 进程内启动时不打印 banner
    pub prebound_listener: Option<TcpListener>, // 端口扫描后预先绑定的 listener
    pub owner_shutdown: Option<watch::Sender<bool>>,
    pub app_user_id: Option<String>,            // /app 模式下的 X-Atom-User-Id
    pub daemon_token_file: Option<String>,
}
```

字段类型是根据用法归纳的，个别泛型未逐行核对，标为待确认。

### 4.2 `AppState`（在 `run_server` 内构造）

| 字段 | 说明 |
|---|---|
| `project` | `ProjectStateStore`（`RwLock`），保存当前 `working_dir` 等 |
| `terminals` | `workbench::Terminals`，后台 `maintain` 清理过期 PTY |
| `active_chats` | `/chat` 活动请求表，供 `/chat/stop`、`/chat/active` 和空闲判断使用 |
| `login_sessions` / `login_start_lock` | 浏览器登录记录；`MAX_LOGIN_RECORDS = 64`（`api_auth.rs:23`） |
| `daemon_instance_id` | 启动时生成的 UUID，由 `/health` 与登录接口返回 |
| `telemetry`、`repo_origin` | 遥测句柄、`detect_repo_origin` 的结果 |
| `shutdown_tx`、`last_activity`、`active_connections` | 退出信号、最后活动时间、活跃 SSE 计数 |
| `enforce_token` | 等于 `webui_tokens.is_some()` |
| `webui_tokens`、`app_user_id` | 鉴权数据 |
| `pending_permissions`、`pending_user_inputs` | `permission_bridge` 的挂起表 |
| `bind_host`、`bind_port`、`webui_cookie_name` | 实际绑定地址；cookie 名按端口区分 |

### 4.3 `ChatRequest`（`lib.rs:4295`）

```rust
struct ChatRequest {
    message: String,
    reasoning_effort: Option<String>,
    working_dir: Option<String>,
    provider: Option<String>,
    session_id: Option<String>,     // 续写已有会话
    request_id: Option<String>,     // 供 /chat/stop 定位
    images: Vec<ChatImage>,         // { media_type, data: base64 }
    approval_mode: Option<ApprovalMode>,
}
```

### 4.4 `ChatEvent`（`lib.rs:4336`，`#[serde(tag = "type", rename_all = "snake_case")]`）

见第 7 节的事件表。

### 4.5 `ApprovalMode`（`approval_mode.rs`）

```rust
pub type ApprovalMode = atomcode_coding::RuntimeMode;
// 线格式：build | accept_edits | plan | bypass（bypass 即 Auto），默认 Build
```

单元测试 `approval_mode_wire_strings_are_lowercase` 固定了这些线格式。

### 4.6 Live hub 类型（`live_hub.rs`）

```rust
pub trait LiveRuntimeControl: Send + Sync {
    fn status(&self) -> ...;
    fn dispatch(&self, cmd: DriverCommand) -> ...;
    fn handle(&self) -> ...;
}

pub struct LiveBinding {
    pub id: ..., pub generation: u64,
    pub session_id: String, pub working_dir: PathBuf,
    pub provider: String, pub provider_fingerprint: ...,
}

pub struct LiveObservation { binding_id, generation, cursor, event }

pub struct LiveJoin {
    binding, snapshot, mode, model,
    goal_progress, loop_progress, pending_turn_model,
    replay: Vec<LiveObservation>,
    receiver: broadcast::Receiver<LiveObservation>,
}

pub enum HubError {
    Unbound, StaleBinding, StaleEvent, RuntimeUnavailable,
    RuntimeGenerationChanged, UnknownRequest, ActiveTurn,
    NoActiveTurn, SnapshotUnavailable, RuntimeRejected,
}
const BROADCAST_CAPACITY: usize = 1024;
```

具体字段类型为示意，待确认。

---

## 5. 关键流程：启动

### 5.1 独立二进制 `main.rs`

1. 手写参数解析，同时支持 `--flag value` 和 `--flag=value` 两种写法：

   | 参数 | 默认 | 说明 |
   |---|---|---|
   | `--host` | `127.0.0.1` | 绑定地址 |
   | `--port` | `DAEMON_PORT` = 13456 | 端口 |
   | `--no-telemetry` | 关 | 关闭遥测 |
   | `--no-auth` | 关 | 关闭 token 鉴权，会打印 WARNING |
   | `--idle-timeout` | 1800 s | 0 表示永不退出；非 0 时下限为 60 s |
   | `--client` | — | 取值 `vscode` / `jetbrains` / `webui` / `atomcode-air`，映射为遥测 `SessionMode`，其他值一律记为 `Ide` |
   | `--check-official-build` | — | 根据 `signer_available` 以 0 或 1 退出，供 IDE 扩展判断是否为官方构建 |

2. 环境变量 `ATOMCODE_DAEMON_IDLE_TIMEOUT` 可覆盖空闲超时。
3. 启动顺序：
   1. `git_ssh::worker_exit_code`：同一个二进制也用作 git SSH askpass worker；
   2. `bootstrap_home`；
   3. Windows 下 `AttachConsole`（二进制带 `windows_subsystem = "windows"`，避免弹出控制台窗口）；
   4. `SessionManager::migrate_from_legacy`：迁移 macOS 上 v4.16 之前的会话目录；
   5. `resolve_daemon_auth(no_auth, env ATOMCODE_DAEMON_TOKEN)`；
   6. `run_server(opts)`。

### 5.2 鉴权解析（`lib.rs:82-110`）

```rust
// lib.rs:82
fn resolve_daemon_token(store: &WebuiTokenStore, env: Option<String>) -> String {
    // env 非空时用 env，否则 store.mint() 生成 UUID
}
// lib.rs:100
pub fn resolve_daemon_auth(no_auth: bool, env_token: Option<String>)
    -> (Option<WebuiTokenStore>, Option<String>) {
    // no_auth => (None, None)；否则 (Some(store), Some(token))
}
```

对应的单元测试是 `daemon_auth_tests::no_auth_disables_enforcement_and_token_file` 和 `auth_uses_the_configured_token`。

### 5.3 `run_server`（`lib.rs:8097`）

```text
run_server(opts)
 ├─ git_ssh::unlock_registered()                    // ≈8103
 ├─ Config::load()（容错，失败也继续）
 ├─ if native_live::binding().is_err():             // 没有内嵌 TUI 运行时
 │     live_set_mode(config.permissions.default_mode)
 ├─ seed_offline_from_config → telemetry resolve/init（非 quiet 时打印 "Telemetry: enabled"）
 ├─ set_default_mode / panic hook / maybe_emit_install_completed
 ├─ init_project_state(working_dir_override); detect_repo_origin; 从已存 auth 设置 account_id
 ├─ 构造 AppState（见 4.2）
 ├─ public    = /health, /, fallback(webui::serve_webui)
 ├─ protected = 全部业务路由
 │     .route_layer(require_webui_token)
 │     .route_layer(require_app_user_id)
 ├─ app = public.merge(protected)
 │     .layer(activity_tracker_middleware)
 │     .layer(Extension(last_activity))
 │     .layer(cors_layer())
 ├─ spawn_idle_timeout_task(...)                    // lib.rs:6775
 ├─ 非 loopback host → 即便 quiet 也向 stderr 打印警告；非 quiet → 打印端点 banner
 ├─ 绑定（或使用 prebound_listener）；失败时上报 OpenAtomcode 失败遥测并 exit(1)
 ├─ daemon_token_file::write(实际端口, pid, token)  // 0600
 ├─ track OpenAtomcode
 ├─ serve_http(listener, app, shutdown_rx, owner_shutdown)
 └─ 退出：删除 token 文件；telemetry shutdown（500 ms 上限）
```

注意 token 文件使用**实际绑定的端口**命名，这样 `--port 0` 或端口扫描的场景下文件名依然正确。

---

## 6. 鉴权与网络边界

### 6.1 Token 文件（`daemon_token_file.rs`）

- 路径为 `Config::config_dir().join("daemon-<port>.json")`，遵循 `ATOMCODE_HOME`。
- 内容为 `{"pid":<pid>,"port":<port>,"token":"<token>"}`。
- Unix 下用 `OpenOptions::mode(0o600)` 直接以 0600 创建，再对句柄执行 `set_permissions(0o600)`，以修正残留的旧文件。配合 `truncate`，旧 token 在设置权限之前就已清空。源码注释写明，这样做不存在 0644 的暴露窗口。
- daemon 是该文件的唯一写入方；VS Code / JetBrains 读取后以 `Authorization: Bearer` 携带 token。

### 6.2 `require_webui_token`（`auth_token.rs`）

- `enforce_token == false`（即 `--no-auth`）时直接放行。
- 否则依次检查：
  1. `Authorization: Bearer <t>`，前缀大小写不敏感，优先级最高；
  2. Cookie `atomcode_webui_<port>`。
- 缺失或无效时返回 **401**。
- cookie 名按端口区分（测试 `cookie_name_is_port_scoped`）。原因是浏览器对 localhost 的 cookie 不区分端口，两个 daemon 实例原本会互相覆盖 cookie。

### 6.3 Token 交接：`GET /?token=`（`serve_webui_index`，`lib.rs:2005`）

- 当 `token` 有效时，设置 `Set-Cookie: <name>=<token>; Path=/; HttpOnly; SameSite=Strict`（没有 `Secure`，因为服务跑在本地 http 上），然后返回 **302**，跳转到去掉 `token` 参数后的 URL。
- 目的是不让 token 留在地址栏、历史记录和 Referer 中（CWE-598）。
- 无效 token 时不设置 cookie，直接返回 index。index 页面本身属于公开路由。

### 6.4 `require_app_user_id`

- 只在 `app_user_id` 非空时生效，即移动端经 relay 访问的 `/app` 模式。
- 检查请求头 `X-Atom-User-Id` 是否与该值相等，不等则返回 401。
- relay 侧只过滤 `x-atom-token`，`x-atom-user-id` 会透传，两层校验串联。

### 6.5 CORS（`cors_layer`，`lib.rs:1342`）

- Origin：只接受 loopback，`is_loopback_origin` 判断 http/https 加 `localhost`/`127.0.0.1`/`[::1]`，具体判定细节待确认。
- 方法：GET、POST、PATCH、DELETE。
- 请求头：只允许 `Content-Type`。

这意味着跨源浏览器请求无法携带 `Authorization` 头，必须依赖同源 cookie。这是有意为之：它阻止了任意网页向 localhost daemon 发起带凭据的请求。

### 6.6 活动中间件（`activity_tracker_middleware`，`lib.rs:1351`）

- 除 `GET /health` 和 `POST /shutdown` 外，每个请求都会刷新 `last_activity`。这样 IDE 的健康轮询不会让 daemon 永远存活。
- 把请求头 `X-AtomCode-Client`（`channel`/`vscode`/`jetbrains`/`webui`/`atomcode-air`，其他值记为 `Ide`）映射为 `SessionMode`，放进 request extension，用于遥测归因。

### 6.7 空闲看门狗（`spawn_idle_timeout_task`，`lib.rs:6775`）

- 每 60 s 检查一次。
- 只要还有活跃 SSE 连接（`active_connections > 0`）或活跃聊天，就不退出。SSE 客户端断开后仍在运行的 chat 也算作活跃。
- 超过阈值后发送 shutdown。
- `idle_timeout_secs == 0` 时不启动看门狗。

### 6.8 非 loopback 绑定

`--host 0.0.0.0` 是允许的，但会向 stderr 打印强警告（quiet 模式也不例外）。此时 CORS 仍然只放行 loopback Origin，远程访问只能靠 Bearer 或 relay。

---

## 7. 完整 API 端点表

路由定义在 `lib.rs:8265-8502`，另由 `api_schedule::routes`、`workbench::routes` 合并进来。除标注为“公开”的端点外，全部挂在 `require_webui_token` 与 `require_app_user_id` 之后。“限额”一列只列出单独设置了 `DefaultBodyLimit` 的端点，其余使用 axum 默认值（2 MiB）。

### 7.1 公开

| 方法 | 路径 | Handler | 说明 |
|---|---|---|---|
| GET | `/health` | `health`（`lib.rs:1976`） | 返回 `{status:"ok", version, service:"atomcode-daemon", binary_hash(exe 的 sha256), instance_id, capabilities:["goal","session_scoped_live"]}` |
| GET | `/` | `serve_webui_index`（`lib.rs:2005`） | WebUI 首页；`?token=` 时完成 cookie 交接并 302 |
| * | fallback | `webui::serve_webui` | 静态资源与 SPA 回退；未构建时返回 `NOT_BUILT_HELP` |

### 7.2 生命周期与项目

| 方法 | 路径 | Handler | 说明 |
|---|---|---|---|
| POST | `/shutdown` | `shutdown_handler`（`lib.rs:2061`） | 优雅退出，不刷新活动时间 |
| GET | `/project` | `get_project_state` | 当前项目状态（working_dir 等） |
| GET | `/project/git-branch` | `git_branch::get` | 当前分支 |
| POST | `/cd` | `change_dir`（`lib.rs:2202`） | `{path \| "-", set_default, session_id}` 切换目录；`"-"` 表示回到上一个目录 |
| GET | `/projects` | `get_projects` | 项目桶列表 |
| PATCH | `/projects/:hash` | `patch_project` | 修改项目偏好 |
| DELETE | `/projects/:hash` | `hide_project` | 隐藏项目（不删除数据） |
| GET | `/projects/:hash/sessions` | `get_project_sessions` | 项目内会话目录 |

### 7.3 会话

| 方法 | 路径 | Handler | 说明 |
|---|---|---|---|
| GET | `/sessions` | `get_all_sessions` | 全部会话 |
| POST | `/sessions` | `create_session` | 新建会话 |
| GET | `/sessions/by-working-dir` | `get_sessions_by_working_dir` | `?working_dir=` |
| GET | `/sessions/search` | `search_sessions` | `?q=&include_unavailable=` |
| GET | `/sessions/references` | `session_reference_candidates` | `@` 引用候选 |
| GET | `/sessions/resolve/:id` | `resolve_session` | 由 id 解析出所在项目桶 |
| POST | `/sessions/:id/messages` | `append_session_messages` | 追加展示消息 |
| GET | `/projects/:hash/sessions/:id` | `get_session_detail` | 详情（分页游标见 `display_history.rs`） |
| DELETE | `/projects/:hash/sessions/:id` | `delete_session` | 删除 |
| GET | `/projects/:hash/sessions/:id/activity` | `get_session_activity` | 活动状态 |
| GET | `/projects/:hash/sessions/:id/transcript` | `get_session_transcript` | transcript 视图（`transcript_view.rs`） |
| GET | `/projects/:hash/sessions/:id/todo-sources` | `get_todo_sources` | todo 来源 |
| PATCH | `/projects/:hash/sessions/:id/rename` | `rename_session` | 重命名 |
| POST | `/projects/:hash/sessions/:id/repair` | `repair_session` | 修复（触发 legacy 收敛等） |

### 7.4 模型与无状态聊天

| 方法 | 路径 | Handler | 限额 | 说明 |
|---|---|---|---|---|
| GET | `/models` | `get_models` | | 可用模型 |
| GET | `/model-cards` | 闭包：`model_cards::catalog()` | | 模型卡目录 |
| POST | `/chat` | `chat_stream`（`lib.rs:5614`） | 32 MiB（`CHAT_REQUEST_BODY_LIMIT_BYTES`，`lib.rs:160`） | `ChatRequest`，返回 SSE `ChatEvent` |
| POST | `/chat/stop` | `stop_chat`（`lib.rs:6221`） | | `{session_id}`，此字段实际也接受 request_id |
| GET | `/chat/active` | `active_chat_sessions` | | 活动聊天列表 |
| POST | `/chat/permission` | `chat_permission`（`lib.rs:6291`） | | 审批决策，见第 9 节 |
| POST | `/chat/user-input` | `chat_user_input`（`lib.rs:6344`） | | 回答 `user_input_request` |
| GET | `/approval_mode` | `live_api::approval_mode_get` | | 当前模式 |
| POST | `/approval_mode` | `live_api::approval_mode_set` | | 设置模式 |

### 7.5 Live（共享运行时）

| 方法 | 路径 | Handler（`live_api::`） | 限额 | 说明 |
|---|---|---|---|---|
| GET | `/live` | `live_stream`（`live_api.rs:1609`） | | SSE：`?recent=&session_id=`；先快照，再回放，再实时流 |
| POST | `/live/message` | `live_message` | | `LiveMessageReq{message, client_input_id, images, provider, session_id}` |
| POST | `/live/stop` | `live_stop` | | 停止当前轮次 |
| POST | `/live/release` | `live_release` | | 释放 headless 运行时租约 |
| POST | `/live/permission` | `live_permission` | | `LivePermissionReq{approval_id, decision, tool_name, call_id}` |
| POST | `/live/user-input` | `live_user_input` | | `UserInputAnswerReq{request_id, declined, selected, text, responses?}` → `{accepted}` |
| POST | `/live/policy-intervention` | `live_policy_intervention_resolution` | | `{intervention_id, action}` |
| POST | `/live/provider` | `live_provider` | | `LiveProviderReq{provider, session_id}`，从下一轮开始生效 |
| POST | `/live/mode` | `live_mode` | | `LiveModeReq{mode, independent, current_model, return_model, previous_mode, running}` → `ApprovalModeResp{ok, mode, error, selection}` |
| POST | `/live/cancel` | `live_cancel` | | 取消 |
| POST | `/live/goal/start` | `live_goal_start` | | `LiveGoalReq{condition, session_id}` |
| POST | `/live/goal/arm` | `live_goal_arm` | | 预设 goal |
| POST | `/live/goal/stop` | `live_goal_stop` | | 停止 goal |
| POST | `/live/compact` | `live_compact` | | 压缩上下文 |
| POST | `/live/command` | `live_command` | | `LiveCommandReq{command}`：白名单只读斜杠命令，由 TUI 执行；headless 下返回 `accepted:false` |
| POST | `/live/mcp/trust` | `live_mcp_trust` | | 信任 MCP 工具 |
| GET/POST | `/live/mcp/session` | `live_mcp_session_get` / `_post` | | 会话级 MCP 状态 |
| POST | `/live/followup` | `live_follow_up` | 128 KiB | 追加跟进消息（steer） |
| POST | `/live/persona` | `live_persona` | 4 KiB | 设置 persona |
| POST | `/live/spec` | `live_task_specs` | 4 KiB | 任务 spec |
| POST | `/live/patch` | `live_import_patch` | 8 MiB | 导入补丁 |
| POST | `/live/switch_session` | `live_switch_session_endpoint` | | `LiveSwitchSessionReq{session_id}` |
| POST | `/live/reasoning_effort` | `live_reasoning_effort` | | `{provider, reasoning_effort: low\|medium\|high\|max\|null}`，持久化到配置 |

### 7.6 命令、技能、Hook、文件系统

| 方法 | 路径 | Handler | 限额 | 说明 |
|---|---|---|---|---|
| POST | `/command` | `commands::run_command` | | 无状态斜杠命令，见第 13 节 |
| GET | `/skills` | `get_skills` | | 技能列表（保留调用名，可选 title） |
| GET | `/hooks` | `get_hooks` | | hook 配置 |
| POST | `/hooks/test` | `test_hook` | 4 KiB | 试运行 hook |
| GET | `/fs/list` | `fs_list` | | 列目录 |
| GET | `/fs/search` | `fs_search` | | 文件搜索 |
| POST | `/fs/mkdir` | `fs_mkdir` | | 建目录 |
| POST | `/fs/open` | `fs_open` | | 用系统程序打开 |

### 7.7 工作台（`workbench.rs`，所有响应带 `Cache-Control: no-store`）

| 方法 | 路径 | Handler | 说明 |
|---|---|---|---|
| GET | `/workbench/files` | `files` | 文件树 |
| GET | `/workbench/preview` | `preview` | 预览，路径绑定在会话根目录内；`FILE_LIMIT` 为 2 MiB |
| GET/POST | `/workbench/text` | 读/写文本 | 写入限额约 12×2 MiB + 64 KiB（`workbench.rs:28-35`） |
| GET | `/workbench/git` | `editing::git_status` | git status |
| GET | `/workbench/diff` | `editing::git_diff` | git diff |
| POST | `/workbench/terminals` | `create_terminal` | 创建 PTY（portable-pty），尺寸有上下限 |
| GET/POST/DELETE | `/workbench/terminals/:id` | 读输出 / 写输入 / 关闭 | 输出缓冲 `OUTPUT_LIMIT` 为 256 KiB，用游标读取，不会重复返回字节 |

### 7.8 MCP、配置、Provider

| 方法 | 路径 | Handler | 限额 | 说明 |
|---|---|---|---|---|
| GET | `/mcp/status` | `mcp_status` | | MCP 服务器状态 |
| POST | `/mcp/reload` | `mcp_reload` | | 重载 MCP |
| GET | `/config` | `api_config::get_config` | | 脱敏后的配置 |
| POST | `/config/reload` | `api_config::reload_config` | | 重载配置 |
| POST | `/config/vision-preprocessor` | `api_config::set_vision_preprocessor` | | VL 预处理模型 |
| GET/POST | `/config/modes` | `get_mode_models` / `set_mode_models` | | 各模式绑定的模型 |
| GET/POST | `/providers` | `api_provider::get_providers` / `create_provider` | | |
| POST | `/providers/discover-models` | `api_provider::discover_models` | 64 KiB | 探测模型列表 |
| PATCH/DELETE | `/providers/:name` | `patch_provider` / `delete_provider` | | |
| POST | `/providers/:name/default` | `set_default_provider` | | |
| PATCH | `/providers/:name/thinking` | `patch_thinking` | | 思考配置 |
| POST | `/provider-accounts` | `api_provider_accounts::create_account` | 256 KiB | |
| PATCH/DELETE | `/provider-accounts/:account` | `edit_account` / `delete_account` | | |
| POST | `/provider-accounts/:account/models` | `api_provider::create_account_models` | 256 KiB | |
| POST | `/provider-accounts/:account/probe` | `probe_account` | | 连通性探测 |
| PATCH/DELETE | `/model-profiles/:id` | `edit_model` / `delete_model` | | |
| POST | `/model-profiles/:id/default` | `set_default` | | |

### 7.9 账号、CodingPlan、隧道

| 方法 | 路径 | Handler | 说明 |
|---|---|---|---|
| GET | `/auth/status` | `api_auth::auth_status` | 登录状态 |
| POST | `/auth/login/start` | `auth_login_start` | `{open_browser=true}` → `{login_id, url, expires_in_seconds, daemon_instance_id}`；超过 `MAX_LOGIN_RECORDS`（64）返回 429 `login_session_limit` |
| POST | `/auth/login/:login_id/poll` | `auth_login_poll` | → `{status, user, code, message, retry_after_ms}` |
| DELETE | `/auth/login/:login_id` | `auth_login_cancel` | 取消登录 |
| POST | `/auth/logout` | `auth_logout` | 登出 |
| POST | `/codingplan/setup` | `api_codingplan::codingplan_setup` | 配置 CodingPlan |
| GET | `/codingplan/usage/summary` | `codingplan_usage_summary` | 用量汇总 |
| GET | `/codingplan/usage/daily` | `codingplan_usage_daily` | 每日用量 |
| GET | `/tunnel/status` | `get_tunnel_status` | relay 隧道状态 |
| POST | `/tunnel/start` | `start_webui_relay` | 启动 relay，供 `/app` 扫码使用 |

### 7.10 调度（`api_schedule.rs`）

| 方法 | 路径 | Handler | 说明 |
|---|---|---|---|
| GET | `/schedules` | `catalog` | 任务目录 |
| POST | `/schedules` | `change`（`api_schedule.rs:97`） | `Change{request_id, mutation: Create{task} \| Update{task,..} \| Delete{id,..}}` |
| GET | `/schedules/events` | `events`（`:154`） | SSE：每 3 s 轮询 `change_stamp`，有变化时推送 `{revision}` |
| GET | `/schedules/:id` | `detail` | 详情 |
| GET | `/schedules/:id/history` | `history` | `?cursor=&limit=20` |
| POST | `/schedules/:id/reconcile` | `reconcile`（`:122`） | 与 OS 调度器对账 |
| POST | `/schedules/:id/run` | `run`（`:140`） | `{request_id, expected}`，立即运行 |

一共约 100 个端点（按方法与路径的组合计算）。

---

## 8. `/chat` 无状态聊天协议

### 8.1 流程

```text
POST /chat (ChatRequest)
 ├─ 解析 working_dir / provider / session_id / approval_mode
 ├─ 记入 active_chats（request_id）；用 SseConnectionGuard 增加 active_connections
 ├─ kernel_runtime::start_native_runtime*(...)  → CodingRuntime
 ├─ 运行时事件 → ChatEvent 映射 → SSE（每 15 s 发送 KeepAlive "ping"，lib.rs:5749）
 ├─ 审批：permission_bridge 注册 (session, call_id, approval_id) → 发出 permission_request
 │        客户端 POST /chat/permission → 认领一次 → 回送给运行时
 └─ done / error / stopped 后清理 active_chats；guard drop 时减少连接计数
```

### 8.2 `ChatEvent` 事件表（`lib.rs:4336`）

| type | 字段 | 含义 |
|---|---|---|
| `context_compacting` | `active` | 压缩开始/结束 |
| `context_summary` | `count, record` | 压缩摘要 |
| `runtime_info` | `provider, model` | 运行时信息 |
| `session_assigned` | `session_id` | 新会话分配了 id |
| `tool_batch` | `calls` | 一批工具调用 |
| `text` / `reasoning` | `content` | 文本 / 推理增量 |
| `tool_start` | `id, name, arguments` | 工具开始 |
| `tool_output` | `chunk` | 流式输出 |
| `tool_progress` | `id, progress` | 进度 |
| `tool_result` | `id, name, output, success, duration_ms, images` | 工具结果 |
| `tokens` | `prompt, completion, total` | 用量 |
| `artifact_start` | `id, artifact_type(code\|html\|markdown), language, title` | 产物开始 |
| `artifact_content` / `artifact_end` | — | 产物内容 / 结束 |
| `done` | `tokens, tool_calls, session_id, stats?, stop_reason?, message?` | 轮次结束 |
| `permission_request` | `session_id, approval_id, tool_name, reason, call_id, arguments, allow_all_bash, project_rule` | 请求审批 |
| `user_input_request` | `session_id, request_id(u64), ...payload` | 请求用户输入 |
| `user_input_resolved` | `request_id` | 已回答 |
| `policy_intervention` | `intervention_id, code, actions` | 策略干预 |
| `stopped` | — | 被停止 |
| `error` / `warning` / `provider_retry` / `persistence_warning` | `message` | 错误、警告类 |
| `rate_limited` | `reset_at_display, reset_label, secs_until_reset, auto_resuming, server_message` | 限流 |

`chat_event_type_tests` 固定了 `type` 的字符串。

### 8.3 `/chat/stop`

请求体是 `{session_id}`，但实现也会把它当作 `request_id` 匹配（`lib.rs:6221`）。字段名与语义不一致，属于历史包袱。`embedded_http_stop_tests` 覆盖了进程内嵌模式下的停止行为。

---

## 9. 审批与用户输入的关联（fail-closed）

### 9.1 `/chat/permission`

```rust
struct PermissionDecisionRequest {
    session_id: String,
    decision: Decision,      // allow | deny | always_allow | allow_persist
    tool_name: Option<String>, // 被忽略
    call_id: String,
    approval_id: String,
}
```

- `permission_bridge.rs` 以 (session, call, approval) 三元组作为路由键，每个路由只能被认领一次。缺失、过期或重复的 id 一律失败（fail closed），不会落到某个默认决策上。
- `allow_persist` 持久化的是挂起请求中记录的工具名，**不是**客户端传来的 `tool_name`。这避免了“批准 A 却把 B 写进允许列表”的提权。
- 运行时自身无法拿到 HTTP 回答时（例如客户端断开），会使用 `fallback_approval_decision`：AcceptEdits 和 Plan 模式下为 **Deny**；Build 和 Auto 模式下为 **AllowOnce**。具体条件分支待确认。

### 9.2 `/chat/user-input` 与 `/live/user-input`

- `request_id` 是 u64，由运行时分配。
- 回答体为 `{request_id, declined, selected, text, responses?}`，返回 `{accepted}`。未知或已解决的 id 返回 `accepted:false`，或由 hub 返回 `UnknownRequest`。

### 9.3 `/live/permission`

走 hub 的 `respond_confirmed`。binding 或 generation 不匹配时返回 `StaleBinding`/`RuntimeGenerationChanged`，不会把回答投递给新运行时。

---

## 10. `/live` 实时协议与 Live Hub

### 10.1 设计不变量

来源：`docs/live-transport-convergence-plan.md` 与 ADR 0032/0033。

1. **`CodingRuntime` 是唯一的所有者**。hub 只做扇出、回放和关联控制的路由，自身不持有会话真相。
2. **未绑定时 fail closed**：没有 binding，或请求 id 不对，都返回 `HubError`。
3. **代际隔离**：运行时被替换后 `generation` 递增，旧代际的事件（`StaleEvent`）会被丢弃。
4. **迟到的加入者**按顺序拿到：已提交快照 → 回放窗口 → 实时广播（`LiveJoin`）。广播容量为 1024，溢出时的 lag 处理待确认。
5. 旧 core 中的 `LiveSession`、`TurnEvent`、`KernelTurnExecutor` 已删除（计划文档中的 LT0–LT5 已完成，属于“状态④”）。

### 10.2 `GET /live` 流程（`live_api.rs:1609`）

```text
live_stream(?recent, ?session_id)
 ├─ native_live::ensure_headless_runtime(...)   // 内嵌 TUI 已注册则复用，否则起 headless 运行时并取租约
 │     └─ 失败 → 404 {error, occupant}           // occupant 指出占用者（例如别的进程/会话）
 ├─ legacy_convert::load_catalog_session_view   // 目录视图（兼容旧会话）
 ├─ hub.join() → snapshot（消息分页）+ replay
 ├─ 依次发送：snapshot → replay → receiver 实时事件
 ├─ serialize_scoped_live_event：给每个事件注入 session_id
 └─ KeepAlive（live_api.rs:1836）
```

### 10.3 `LiveWireEvent`（`live_api.rs:729`）

| 类别 | 事件 |
|---|---|
| 状态快照 | `snapshot`, `state`, `provider_selection_pending`, `provider`, `model`, `reasoning_effort`, `mode`, `working_dir` |
| 目标与循环 | `goal_changed`, `loop_changed` |
| 会话 | `session_switched`, `session_renamed`, `user`, `steered` |
| 输出 | `text`, `reasoning`, `command_output`, `tool_start`, `tool_progress`, `tool_result`, `tokens` |
| 压缩 | `context_compacting`, `context_summary` |
| 交互 | `permission_request`, `user_input_request`, `user_input_resolved`, `policy_intervention`, `policy_intervention_resolved`, `policy_intervention_cleared` |
| 异常 | `error`, `warning`, `provider_retry`, `persistence_warning`, `rate_limited` |

测试 `scoped_live_event_tests::every_wire_event_gets_session_id` 保证每种事件都带有 `session_id`。这是 ADR 0033 “session-scoped live” 的线上契约，`/health` 的 `capabilities` 中对应 `session_scoped_live`。

### 10.4 Hub 方法

| 方法 | 用途 |
|---|---|
| `bind` / `replace` | 绑定或替换运行时（replace 会提升 generation） |
| `join` | 订阅：快照 + 回放 + receiver |
| `submit_confirmed_with_echo` | 提交用户消息，并回显 `user` 事件（带 `client_input_id` 以便去重） |
| `respond_confirmed` | 回答审批或用户输入 |
| `cancel` | 取消轮次（无活动轮次时返回 `NoActiveTurn`） |
| `resume_session_with_lease` / `fork_session` / `fresh_session` | 会话切换（需要租约） |
| `change_directory` | 切换工作目录 |
| `reload_capabilities` / `approve_mcp_tool` | 能力重载、MCP 信任 |
| `publish` | 运行时向 hub 发布 `LiveObservation` |

`native_live.rs` 是进程级 facade：TUI 通过 `register_embedded_runtime` 注册自身运行时，WebUI 就与 TUI 看到同一个会话。独立 daemon 则按需起 headless 运行时（`ensure_headless_runtime`），`/live/release` 释放租约。

---

## 11. 调度 API（ADR 0028）

- daemon **不是调度器**。调度由操作系统负责（launchd/systemd/Task Scheduler，经 `atomcode-schedule` 的 `system_service()`），浏览器侧的 SSE 和轮询只用于刷新读视图。
- `scoped(&task.cwd, &project)`：创建、更新、删除前都会校验任务的 cwd 必须在当前项目内（Update/Delete 还会校验旧任务的 cwd）。否则报错，提示“切换到任务所在项目”。
- 错误映射（`api_schedule.rs:34-55` `blocking`）依赖**错误消息中的字符串**：

  ```rust
  let status = if message.contains("not found") { NOT_FOUND }
      else if message.contains("changed") || message.contains("already") { CONFLICT }
      else { BAD_REQUEST };
  // spawn_blocking 本身 panic/取消 → 500 "Automation service failed"
  ```

- `request_id` 用于幂等，`expected` 用于乐观并发（`/run`）。两者共同防止重复触发。
- `/schedules/events` 每 3 s 读取一次 `change_stamp`，变化时推送 `{revision}`，客户端收到后重新 GET 目录。

---

## 12. 历史 core JSON 导入器（`legacy_convert.rs`）

### 12.1 常量与 DTO

```rust
const IMPORTER_VERSION: u32 = 4;
const LEGACY_SCHEMA: &str = "core-session-json";
const MAX_IMPORT_CAS_RETRIES: usize = 8;

struct LegacySession {             // 冻结 DTO：不随新代码演进
    id, name, working_dir, created_at, updated_at,
    messages, display_messages, cold_summaries,
    user_renamed, ai_named, turn_stats,
}
enum LegacyContent {
    Text(String),
    AssistantWithToolCalls { text, tool_calls, reasoning_content, thinking_blocks },
    ToolResult { .. },
    ToolResultRef { call_id, hash, summary, byte_size, success },
    MultiPart { text, images },
}
enum ImportStatus { AlreadyNative, AdoptedNative, ImportedFull, ImportedMetadataOnly }
enum ImportDiagnostic {
    LegacyChangedAfterCutover, RepairedLegacyTurnBoundaries,
    DefaultedLegacyTurnCounts, RepairedLegacyTurnStats,
    RepairedMetadataOnlySidecars, MetadataOnlySidecarsUnresolved,
}
```

### 12.2 收敛流程 `converge_session(manager, lease)`（约 `legacy_convert.rs:807`）

```text
调用方必须持有会话租约
loop (最多 8 次 CAS 重试)
 ├─ 读 meta
 ├─ meta.owner == Native → 直接加载原生会话（AlreadyNative / AdoptedNative）
 ├─ 读旧 JSON → 冻结 DTO → 修复 turn 边界、缺失计数、stats → 写原生格式
 ├─ CAS 提交 meta（owner 切换为 Native，记录 importer_version）
 └─ CAS 失败 → 重试；旧文件在 cutover 之后又被修改 → LegacyChangedAfterCutover
```

- **v3 → v4**：v3 可能会破坏性地删除展示条目；v4 只修改记账元数据，展示内容保持逐字节不变。
- 目录相关 API：
  - `catalog_for_project`/`catalog_for_bucket`
  - `load_catalog_session_view(_in_project)`
  - `preview_catalog_session_in_project`：取 6 条消息的摘录；错误经过脱敏，只区分 `InvalidLocation`/`Corrupt`/`TooLarge`/`Unavailable`
  - `prepare_catalog_session_resume(_or_fork)_in_project/_any_project`：返回 `PreparedCatalogSessionResume{project_bucket, view, lease, forked_from}`
  - `rename_*`、`apply_ai_catalog_name_*`、`delete_catalog_session`、`delete_catalog_project`、`append_catalog_presentation`、`persist_pre_runtime_terminal`
- 注意：CLI 的 `atomcode import` 是**另一回事**，它从 Claude、Codex、OpenCode 迁移资产（见 40 号文档）。

---

## 13. `POST /command` 无状态斜杠命令（`commands.rs`）

```rust
struct CommandReq {
    command: String, arg: Option<String>,
    session_id: Option<String>, working_dir: Option<String>,
    project_hash: Option<String>, provider: Option<String>,
}
#[serde(tag = "kind")]
enum CommandResult { Fork{..}, Quality{..}, Undo{..}, Remember{..}, Forget{..},
    Memory{..}, Context{..}, Compact{..}, Whoami{..}, Config{..}, Diff{..},
    Status{..}, Cost{..}, Todo{..}, Error{ message } }
```

变体字段待确认。

它与 `/live/command` 的区别：

| | `/command` | `/live/command` |
|---|---|---|
| 执行方 | daemon 自己，直接读写磁盘上的会话 | TUI 进程内执行 |
| 前提 | 不需要运行时 | 需要运行时，且只接受白名单内的只读命令 |
| headless 下 | 正常执行 | 返回 `accepted:false` |

---

## 14. WebUI 与 relay

- `WEBUI_DEFAULT_PORT` 取自 `distribution::WEBUI_PORT`，为 13457。
- `launch_webui(host, port, sync, open)`：
  - 如果全局 `WEBUI` 句柄已存在，直接复用；
  - 否则用 `bind_scanning_with` 最多扫描 100 个端口，并把预绑定的 listener 交给 `run_server(prebound_listener)`。
  - 返回 `WebuiLaunch{message, qr_url, relay_target{port, endpoint, token}}`。
- 相关函数：`ensure_server_and_open`、`webui_port()`、`set_webui_relay_starter` / `access` / `clear`。CLI 通过 starter 注入 relay 实现，因此 daemon 不依赖 CLI 中的 relay 代码。
- `webui.rs`：
  - `is_built()` 判断前端是否已构建；未构建时返回 `NOT_BUILT_HELP`（提示执行 `cd webui && npm install && npm run build`）；
  - 非文件路径回退到 `index.html`；
  - 设置 `ATOMCODE_WEBUI_DEV` 时代理到前端 dev server。
- `/app` 移动端链路：手机 → relay（剥掉 `x-atom-token`，透传 `x-atom-user-id`）→ daemon（`require_app_user_id`）。

### 与 IDE 扩展的交互

1. 扩展 spawn `atomcode-daemon --client vscode --port <p>`，也可先用 `--check-official-build` 探测是否为官方构建；
2. 读取 `~/.atomcode/daemon-<p>.json` 中的 token；
3. 轮询 `GET /health`（公开、不刷新活动），用 `instance_id`/`binary_hash` 判断是否换了进程或版本；
4. 所有业务请求带上 `Authorization: Bearer <token>` 和 `X-AtomCode-Client: vscode`；
5. 退出时调用 `POST /shutdown`，或者等待空闲看门狗。

---

## 15. 配置与环境变量

| 变量 | 作用 | 位置 |
|---|---|---|
| `ATOMCODE_DAEMON_TOKEN` | 固定 daemon token（非空时生效），否则随机生成 UUID | `main.rs`、`lib.rs:82` |
| `ATOMCODE_DAEMON_IDLE_TIMEOUT` | 空闲超时秒数（0 为禁用，非 0 时下限 60） | `main.rs` |
| `ATOMCODE_HOME` | 配置根目录，决定 token 文件位置 | `daemon_token_file.rs` 经 `Config::config_dir` |
| `ATOMCODE_WEBUI_DEV` | WebUI dev 代理地址 | `webui.rs` |
| `ATOMCODE_TUIX_LOG` | `ctrace!` 诊断日志（live 路径禁止 print） | `trace.rs` |

配置项方面：

- `config.permissions.default_mode` 决定没有内嵌运行时时的默认审批模式；
- `/live/reasoning_effort` 和 `/config/*` 会回写配置文件。

---

## 16. 错误语义

| 场景 | 状态码 / 返回 |
|---|---|
| 缺失或无效 token、`X-Atom-User-Id` 不匹配 | 401 |
| `/live` 无法获得运行时（被占用等） | 404 `{error, occupant}` |
| 调度 API：消息含 "not found" | 404 |
| 调度 API：消息含 "changed"/"already" | 409 |
| 调度 API：其他业务错误（含 cwd 越界） | 400 |
| 调度 API：blocking 任务失败 | 500 "Automation service failed" |
| 登录记录超过 64 | 429 `login_session_limit` |
| 请求体超出 `DefaultBodyLimit` | 413（axum 默认行为） |
| 审批或输入 id 缺失、过期、重复 | fail closed：拒绝且不投递，`accepted:false` 或错误 |
| Hub 代际变化 | `RuntimeGenerationChanged` / `StaleBinding`，对应的 HTTP 码待确认 |
| 绑定端口失败 | 进程 `exit(1)`，并上报遥测 |
| `/health` | 永远 200（只要进程存活） |

---

## 17. 测试

### 17.1 集成测试（`tests/`）

| 文件 | 测试 | 覆盖 |
|---|---|---|
| `daemon_token_auth.rs` | `chat_requires_token_health_is_public` | 起真实 server（端口 18099）：`/health` 返回 200，不带 token 访问 `/models` 返回 401 |
| `skill_display.rs` | `skill_api_keeps_the_invocation_name_and_adds_an_optional_title` | `/skills` 的名称与 title |
| `legacy_turn_boundary_repair.rs` | `damaged_legacy_turn_boundaries_are_repaired_during_cutover` | 损坏的 turn 边界会被修复 |
| | `presentation_anchors_at_start_when_all_legacy_boundaries_are_invalid` | 边界全部无效时锚定到开头 |
| | `out_of_range_…_repaired` | 越界边界会被修复 |
| | `missing_legacy_turn_count_is_defaulted` | 缺失的计数会被填默认值 |
| | `boundary_and_missing_turn_count_repairs_are_both_reported` | 两种修复都会出现在诊断里 |
| | `invalid_presentation_position_without/with_boundary_repair_remains_an_error` | 非法展示位置仍然报错 |

### 17.2 单元测试（`src/` 内 `#[cfg(test)]`）

| 模块 | 测试 |
|---|---|
| `lib.rs` | `daemon_auth_tests::{no_auth_disables_enforcement_and_token_file, auth_uses_the_configured_token}`、`chat_event_type_tests`、`fs_list_tests`、`embedded_http_stop_tests`、`navigation_rejection_tests`、`transcript_query_tests` |
| `auth_token.rs` | `token_store_tests`、`cookie_name_is_port_scoped` |
| `approval_mode.rs` | `approval_mode_wire_strings_are_lowercase` |
| `live_api.rs` | `scoped_live_event_tests::every_wire_event_gets_session_id`、`no_console_prints_in_live_path` |
| `workbench.rs` | `preview_paths_are_bound_to_the_session_root`、`terminal_output_is_bounded_and_cursors_do_not_repeat_bytes`、`pty_sizes_are_bounded` |
| `login_state_tests.rs` | 登录记录上限与过期（具体名称待确认） |

---

## 18. 设计要点与陷阱

1. **默认开启鉴权**：只有 `--no-auth` 才关闭，并且会打印 WARNING。token 只出现在 0600 文件、Bearer 头和 HttpOnly cookie 三处。URL 中的 token 一次性交接成 cookie 后立即 302 去掉。
2. **cookie 按端口命名**：localhost 的 cookie 不区分端口，这是一个典型陷阱，已被修复并有测试守护。
3. **CORS 只允许 `Content-Type` 头**：浏览器跨源请求无法携带 Bearer，WebUI 只能同源加 cookie。新增需要自定义头的前端功能时，容易在这里踩坑。
4. **`/health` 和 `/shutdown` 不刷新活动时间**，否则 IDE 的心跳会让 daemon 永不退出。空闲判断还会考虑 SSE 连接数和断开后仍在运行的 chat。
5. **唯一所有者**：live hub 不持有状态，只扇出和回放，并通过 generation 隔离旧事件。这是 ADR 0032/0033 收敛的结果，旧 core 的 `LiveSession` 已删除。
6. **审批 fail closed，且持久化以服务端记录为准**：`allow_persist` 不信任客户端传来的 `tool_name`。
7. **调度错误映射基于字符串匹配**（`contains("not found")`），这是脆弱的设计：修改错误文案会悄悄改变 HTTP 状态码。
8. **`/chat/stop` 字段名不一致**（`session_id` 实际也承担 request_id 的角色）。
9. **`lib.rs` 有 1.27 万行**，路由、handler 和 SSE 映射混在一起，维护成本高。新代码（schedule、workbench、api_*）已拆分成子模块并通过 `merge` 挂载，这是正在进行的演进方向。
10. **旧数据兼容**：导入器使用冻结 DTO + CAS + 租约，展示层逐字节保留（v4）。这避免了 v3 破坏性删除的教训，也让任何读取路径都能安全地触发惰性收敛。
11. **live 路径禁止打印**：daemon 代码可能运行在 TUI 进程内，任何 `println!` 都会破坏画面，因此用 clippy deny 加测试双重保护。
12. **非 loopback 绑定只警告、不禁止**：远程暴露时完全依赖 token 的强度（UUID）。没有 TLS，也没有速率限制，只有登录接口设置了 429 上限。

---

## 19. 对 OpenTMD 可借鉴之处

OpenTMD 的 daemon（`internal/daemon/server.go:62-73`）是 `Agent.ChatWithStatus` 的第三个前端。它用 `http.NewServeMux` 注册了以下端点，且没有任何 token 鉴权：

- `/health`、`/chat`（SSE）
- `/sessions`、`/sessions/new`
- `/config`、`/config/reload`
- `/mcp/*`、`/lsp/*`
- `/permission/respond`（按 `request_id` 投递，未知或过期时返回 404）

对照 AtomCode，建议按优先级引入以下改进。

1. **默认 token 鉴权 + 0600 token 文件**
   - 启动时用 `crypto/rand` 生成 token，用 `os.OpenFile(path, O_CREATE|O_TRUNC|O_WRONLY, 0o600)` 写入 `~/.opentmd/daemon-<port>.json`，然后再 `f.Chmod(0o600)` 一次以修正旧文件；
   - 退出时删除该文件；
   - 支持 `OPENTMD_DAEMON_TOKEN` 覆盖、`--no-auth` 显式关闭。
2. **公开与受保护路由分层**：`/health` 公开，其余挂 Bearer 中间件，并接受按端口命名的 cookie `opentmd_webui_<port>`。`/health` 返回 `version`、`instance_id`、`capabilities`，供 VS Code 扩展判断进程是否更换。
3. **只放行 loopback 的 CORS**，只允许 `Content-Type` 头；默认绑定 `127.0.0.1`，非 loopback 时向 stderr 打印警告。
4. **空闲看门狗**：基于 `last_activity` + 活跃 SSE 计数 + 活跃 chat，排除 `/health`；配合 `--idle-timeout` 和环境变量，值为 0 时禁用。
5. **审批关联 id**：OpenTMD 已有 `/permission/respond`（只按单一 `request_id` 关联）。可以进一步借鉴 `permission_request{approval_id, call_id}` 加 `POST /chat/permission` 的设计，实现只认领一次、fail closed，并以服务端记录的工具名为准持久化授权（对应 OpenTMD 的 session grant `A`，但永远不能绕过 `RequireApprovalAlways`）。
6. **SSE 事件 schema 稳定化**：仿照 `ChatEvent` 用 `type` 区分事件（`text`/`tool_start`/`tool_result`/`tokens`/`done`/`error`/`permission_request`），加 15 s keepalive，并用表驱动测试固定 `type` 字符串。headless `-p --output-format json` 可以复用同一套事件定义。
7. **共享运行时的 Live hub（中长期）**：如果要让 TUI 与 WebUI/IDE 同时观察同一个会话，可以采用“单一所有者 + hub 只扇出”的方式。具体做法是 ring buffer 回放、generation 隔离，加入者先拿快照、再拿回放、最后接实时流，每个事件都带 `session_id`。Go 里用 `chan` 加有界 ring 即可实现；广播容量要设上限，并定义 lag 策略。
8. **`/chat/stop` + `request_id`**：在 `Agent.ChatWithStatus` 的 `context.CancelFunc` 外包一层 `activeChats map[string]cancel`，并且字段命名一开始就要统一，避免 AtomCode 那样的语义混用。
9. **错误映射用类型而非字符串**：用 `errors.Is(err, ErrNotFound)` / `ErrConflict` 映射到 404/409，避免 AtomCode 调度 API 中 `contains("not found")` 的脆弱性。
10. **会话格式迁移**：OpenTMD 的 `session` 使用 JSON 持久化。将来升级格式时，可以借鉴“冻结旧 DTO + 惰性收敛 + 版本号 + 不改展示内容 + 诊断枚举”的模式，不要一次性批量重写。
11. **大文件拆分**：从一开始就把 daemon handler 按领域拆分（`sessions.go`、`chat.go`、`config.go` …），用 `http.ServeMux` 子路由挂载，避免出现 AtomCode 这种上万行的 `lib.rs`。
12. **请求体上限**：对 `/chat` 设置 `http.MaxBytesReader`（例如 32 MiB，用于图片），对小型控制端点设 4 KiB 级别的上限。
