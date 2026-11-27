# Daemon 与 WebUI 后端（atomcode-daemon）

> 常驻宿主：HTTP API + SSE + WebUI 静态资源。它自己装配并持有 coding runtime（与 CLI 同一条装配路径），为 WebUI / IDE 提供多会话、审批桥、live 事件流。

入口：`run_server(ServerOpts)`（`crates/atomcode-daemon/src/lib.rs`），独立二进制 `src/main.rs:184` 也走它。

## 1. 路由表

全部 `Router` 注册集中在 `lib.rs:8270-8502`，外加两个子 Router（`api_schedule.rs:23-31`、`workbench.rs:23-54`）。`api_auth.rs` / `api_config.rs` / `api_codingplan.rs` / `api_provider*.rs` / `live_api.rs` / `commands.rs` 只提供 handler，不建自己的 Router。

### 1.1 公开（无 token）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/health` | 健康检查 |
| GET | `/` | `?token=` 一次性换 HttpOnly Cookie |
| fallback | — | `webui::serve_webui`：SPA 静态资源 |

### 1.2 受保护（token 中间件 `lib.rs:8486-8489` + app user_id 校验 `8491-8494`）

**会话与项目**

| 方法 | 路径 |
|---|---|
| GET/POST | `/sessions` |
| GET | `/sessions/by-working-dir`、`/sessions/search`、`/sessions/references`、`/sessions/resolve/:id` |
| POST | `/sessions/:id/messages` |
| GET/POST | `/project`（+ `/project/git-branch`、`POST /cd`） |
| GET | `/projects`；PATCH/DELETE `/projects/:hash`；GET `/projects/:hash/sessions` |
| GET/DELETE | `/projects/:hash/sessions/:id` |
| GET | `.../activity`、`.../transcript`、`.../todo-sources` |
| PATCH / POST | `.../rename`、`.../repair` |

**模型与聊天**

| 方法 | 路径 |
|---|---|
| GET | `/models`、`/model-cards` |
| POST | `/chat`（有 body limit）、`/chat/stop`、`/chat/permission`、`/chat/user-input` |
| GET | `/chat/active` |
| GET/POST | `/approval_mode` |
| POST | `/command` |

**Live（SSE + 控制）**

| 方法 | 路径 |
|---|---|
| GET | `/live`（SSE） |
| POST | `/live/message`、`/live/stop`、`/live/release`、`/live/permission`、`/live/user-input`、`/live/policy-intervention`、`/live/provider`、`/live/mode`、`/live/cancel`、`/live/compact`、`/live/command`、`/live/mcp/trust` |
| POST | `/live/goal/start`、`/live/goal/arm`、`/live/goal/stop` |
| GET/POST | `/live/mcp/session` |
| POST | `/live/followup`、`/live/persona`、`/live/spec`、`/live/patch`、`/live/switch_session`、`/live/reasoning_effort` |

**配置 / provider / auth / codingplan**

| 方法 | 路径 |
|---|---|
| GET / POST | `/config`、`/config/reload`、`/config/vision-preprocessor`、`/config/modes` |
| GET/POST | `/providers`、`/providers/discover-models` |
| POST | `/provider-accounts`；PATCH/DELETE `/provider-accounts/:account`；POST `.../models`、`.../probe` |
| PATCH/DELETE | `/model-profiles/:id`；POST `/model-profiles/:id/default` |
| PATCH/DELETE | `/providers/:name`；POST `/providers/:name/default`、`/providers/:name/thinking` |
| GET | `/auth/status`；POST `/auth/login/start`、`/auth/login/:login_id/poll`、`/auth/logout` |
| POST/GET | `/codingplan/setup`、`/codingplan/usage/summary`、`/codingplan/usage/daily` |

**技能 / hooks / 文件 / MCP / 调度 / 生命周期**

| 方法 | 路径 |
|---|---|
| GET | `/skills`、`/hooks`；POST `/hooks/test` |
| GET/POST | `/fs/list`、`/fs/search`、`/fs/mkdir`、`/fs/open` |
| — | `workbench::routes()`：`/workbench/files`、`/preview`、`/text`、`/git`、`/diff`、`/terminals`、`/terminals/:id` |
| GET/POST | `/mcp/status`、`/mcp/reload` |
| — | `api_schedule::routes()`：`/schedules`、`/schedules/events`、`/schedules/:id`、`/history`、`/reconcile`、`/run` |
| GET | `/tunnel/status`；POST `/tunnel/start` |
| POST | `/shutdown` |

末尾 `public.merge(protected).with_state(state)` 加 activity/CORS 层（`lib.rs:8497-8502`）。

## 2. 会话数据：一份权威，多种投影

权威仍是 native 事件日志（`SessionManager`）。daemon 里的三个"读"都是**读时投影**，绝不落盘：

| 模块 | 职责 |
|---|---|
| `transcript_view.rs` | 只读显示投影：`load()` 从一次原生日志读取折出 transcript（`turn_records`），legacy 会话退回 `load_transcript_records`；服务 `GET .../transcript` |
| `display_history.rs` | 当前显示投影上的**一次性分页**：`Cursor`、`matches_snapshot`、`window`、`state_seed`；snapshot 变了返回 409 `history_changed`；无 runtime/storage 变更 |
| `legacy_convert.rs` | 私有 DTO 的单向 legacy → native 转换（`ConvertedLegacySession` 等）；目录/视图读取、`converge_session`、`prepare_catalog_session_resume*`、目录级增删改、`persist_pre_runtime_terminal` |

`crates/atomcode-coding/src/native_log.rs` **不在 daemon 里**：它把事件日志投影成 kernel 生命周期钩子读的 `Conversation`（不落盘），由 `host_rows` 使用。

## 3. runtime 与 live 视图

| 模块 | 职责 |
|---|---|
| `kernel_runtime.rs` | 真正的装配/启动层：`start_native_runtime`（`:88`）、`start_native_runtime_with_session`（`:95`）、`..._bootstrap`（`:109`）；内部 `atomcode_coding::prepare_from_config(&cfg)`（`:192`）→ `CodingRuntimeStart`（`:201-211`）→ `CodingRuntime::start_with_session_lease / start_with_bootstrap`（`:212-218`） |
| `native_live.rs` | 进程级单例：`HUB` / `EMBEDDED_BINDING` / `HEADLESS`；`register_embedded_runtime`（`:60`）把外部已跑的 runtime 句柄登记进 hub；`ensure_headless_runtime`（`:693`）→ `start_native_runtime_with_session`（`:778`） |
| `live_hub.rs` | live 视图/绑定中枢，**不启动 runtime**：`trait LiveRuntimeControl`（`:15`，对 `CodingRuntimeHandle` 的实现 `:21-33`）、`LiveBinding`、`LiveViewHub`（`:277`）、`bind_with_provider`（`:331`）、`join`/`join_for_provider`（`:582`/`:586`） |
| `live_api.rs` | `/live*` 的 handler；审批与用户输入路由；外部快照分支 `:484` 也走 `start_native_runtime_with_session` |

**回答"daemon 是否也持有 coding runtime"：是。** 证据：`kernel_runtime.rs:192` + `212-218` 与 CLI 完全同一条装配路径；`native_live.rs:778-781` 解构 `let CodingRuntime { .. }`；`lib.rs:55-58` 对外重导出这些启动函数。

## 4. 审批与问人的桥

`permission_bridge.rs:1-14` 的定位很窄：**把 daemon 的 HTTP 答复桥回持有该请求的那个 runtime**，它不作为工具执行器。

| 注册表 | 键 |
|---|---|
| `PermissionResponders`（`:38`） | `session_id -> UnboundedSender<ChatPermission>` |
| `UserInputResponders`（`:50`） | `(session_id, 原生 request_id) -> oneshot::Sender<Value>` |

`ChatPermission`（`:16-22`）携带 decision 与 `persist_mcp_tool` / `persist_project_rule` / `call_id` / `approval_id` 等持久化意图。

接线：`AppState.pending_permissions` / `pending_user_inputs`（`lib.rs:740-742`，构造 `8257-8258`）；`/chat` 流内注册（`lib.rs:6086-6088`）、`POST /chat/permission` 投递（`lib.rs:6322`）、live 侧在 `live_api.rs:448`。

**fail-closed 的位置在下游**：桥只负责转发，决定拒绝的是 `capabilities::tools::approval` 的「通道故障 = Deny」与 handle 行的 `refuse_all`。

## 5. WebUI

`webui.rs` 提供 SPA 静态资源（fallback 路由），并且是 `?token=` 换 Cookie 的落点。前端源码在仓库 `webui/` 目录，构建产物随二进制分发。

WebUI 与 TUI 的差异是**协议形态**而不是能力面：两者都消费 `CodingRuntimeEvent` / 日志投影；WebUI 走 HTTP + SSE，TUI 走进程内 `HostConnection`。

## 6. 遥测作用域

`telemetry_scope.rs` 给每个请求标出遥测上下文（会话、provider host、repo origin），所以 daemon 的多会话不会被记成一条。

## 7. 与 CLI 的分工

| 维度 | cli | daemon |
|---|---|---|
| 形态 | 终端进程，单会话 | 常驻，多会话 |
| UI 行 | tui（`--tui`）或 headless | web + ACP（由客户端连） |
| 终端/信号 | 独占 | 无终端 |
| 端口/鉴权/token 文件 | 无 | 有（`auth_token.rs`、`daemon_token_file.rs`） |
| 调度 | `schedule` 子命令（单次） | `/schedules` 常驻调度 |
| ACP | `acp` 子命令（stdio） | 不依赖 `agent-client-protocol` |

共享的是磁盘上的会话存储与配置格式，以及同一条 `prepare_from_config` 装配路径。

## 8. 改这里的注意点

1. **路由只在一处注册**：新增端点加到 `lib.rs` 的 protected Router（或新建子 Router 并 merge），不要散在 handler 文件里。
2. **读会话不要写**：`transcript_view` / `display_history` 的设计前提是"只读、不落盘"，加缓存也要保持这个性质。
3. **审批答复必须能路由回正确的 runtime**：`session_id` 是唯一的键，会话切走时旧答复不能落到新会话上（对应 ADR-0021 §9 的"命令带地址"）。
4. **多会话 = 多租约**：daemon 为每个会话各持一份 `SessionLease`，冲突返回 `SessionInUse`。
