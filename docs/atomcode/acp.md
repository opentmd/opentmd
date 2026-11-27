# ACP 集成（Agent Client Protocol）

> ACP 是**句柄协议与宿主控制契约的 wire 投影**：IDE / SDK 通过 JSON-RPC 驱动同一个 coding runtime，而不是走另一套内部 API。

实现全部在 `crates/atomcode-cli/src/acp/`，**14 个文件，合计约 9239 行**。daemon 与 harness 里没有 ACP 实现（`crates/atomcode-daemon` 内零命中 `agent_client_protocol`）。

## 1. 协议版本

- 依赖锁定 `agent-client-protocol = "=2.0.0"`（根 `Cargo.toml:65`）；
- `crates/atomcode-cli/Cargo.toml:57` 开启 `features = ["unstable_protocol_v2", "unstable_elicitation"]`；
- **v1 仍是默认链**，v2 draft 是 opt-in（同文件注释 55-56）；
- 全 workspace 只有 CLI 依赖它。

## 2. 文件分工

| 文件 | 行数 | 职责 |
|---|---|---|
| `mod.rs` | 609 | agent server：`serve_stdio` / `serve_over`、`SharedState`、v1 handler 链、v1↔v2 路由 |
| `v2.rs` | 1678 | v2 draft handler 链（feature 门控） |
| `sessions.rs` | 1093 | live 会话表、拆除 handler、wire id（`acp-<native id>`）、`AcpHost` |
| `dispatch.rs` | 1089 | `session/new`、`session/resume`、v1 prompt turn、`session/load` 重放投影 |
| `options.rs` | 976 | 会话 mode 与 config option（`session/set_mode`、`session/set_config_option`） |
| `commands.rs` | 941 | slash command 广播（`available_commands_update`）与本地/agent 命令 |
| `turn.rs` | 552 | 协议中立的 prompt turn 驱动（v1/v2 共用）：提交 kernel 命令、事件→wire 翻译 |
| `replay.rs` | 411 | 会话重放投影（`build_replay_entries`） |
| `translate.rs` | 360 | stop reason 等 wire 翻译 |
| `discovery.rs` | 357 | `session/list` |
| `elicitation.rs` | 345 | `request_user_input` ↔ `elicitation/create` 回环 |
| `permission.rs` | 313 | 审批回环（`session/request_permission` ↔ `AgentCommand::Respond`） |
| `engine.rs` | 280 | `spawn_session`：为 ACP 会话起 `CodingRuntime` |
| `mcp.rs` | 235 | 客户端注入 `mcpServers` → coding MCP 配置 |

端到端测试：`crates/atomcode-cli/tests/acp_end_to_end.rs`，用同一个 `serve_over` 跑进程内 `Channel`。

## 3. 启动与路由

```text
serve_stdio                          // mod.rs:149（acp 子命令入口，stdout 专用于 JSON-RPC）
  └─► serve_over                     // mod.rs:165
        ├─ v1 链 build_v1_agent      // mod.rs:192 / 220
        ├─ v2 链 v2::build_v2_agent  // mod.rs:197
        └─ .protocol_router().with_v1().with_v2().connect_to(transport)   // mod.rs:201-206
```

`--acp` 子命令是隐藏的（`main.rs:939-946`），因为它由 IDE 拉起而不是人敲。

## 4. 方法 → kernel/运行时映射

| 协议方法 | handler | 落点 |
|---|---|---|
| `initialize` | `mod.rs:233-258` | 记录 `clientCapabilities.elicitation.form`（`:239-246`），返回 `v1_agent_capabilities()`（`:103-116`） |
| `session/new` | `mod.rs:259-296` → `dispatch::handle_new_session`（`dispatch.rs:59`）→ `spawn_and_register_session`（`:100`）→ `engine::spawn_session`（`engine.rs:109`）→ `CodingRuntime::start`（`engine.rs:124`，`PrepareOptions{ session: Fresh }` `:126-137`） | 建 runtime，不发 `AgentCommand` |
| `session/resume` | `mod.rs:297-347` → `dispatch.rs:192` | `CodingSessionMode::Resume(id)`，同一条启动路径 |
| `session/load` | `mod.rs:348-400` | 先恢复，再 `replay::build_replay_entries`（`:384`）+ `replay_entries_to_v1_updates`（`dispatch.rs:275`） |
| `session/set_mode` | `mod.rs:401-410` → `options::handle_set_session_mode` | 运行期 mode 切换 |
| `session/set_config_option` | `mod.rs:411-422` → `options::handle_set_config_option` | mode / reasoning_effort / model（选项目录在 `main.rs:2260-2332` 组装） |
| `session/close` | `mod.rs:423-432` → `sessions::handle_close_session` | `AgentCommand::Cancel` + `Shutdown`（`sessions.rs:492-493`，经 `stop_and_wait`） |
| `session/delete` | `mod.rs:433-443` | 同上拆除 + 目录删除 |
| `session/list` | `mod.rs:444-454` → `discovery::handle_list_sessions` | 只扫 `SessionManager::scan_all`（`mod.rs:448`），无 kernel 命令 |
| **`session/prompt`** | `mod.rs:455-494`（`cx.spawn` 让出 dispatch 循环 `:471-489`）→ `dispatch::run_prompt_turn`（`dispatch.rs:420`）→ `turn::run_turn`（`dispatch.rs:440`） | **`AgentCommand::SendMessage { text, images }`**（`turn.rs:255`）；命中 agent 注册命令则 **`Invoke`**（`turn.rs:246`）；提交前先 `Subscribe`（`sessions.rs:429`） |
| `session/cancel` | `mod.rs:495-504` → `sessions::handle_cancel` | **`AgentCommand::Cancel`**（`sessions.rs:477`） |
| `$/cancel_request` | `mod.rs:505-521` + watcher（`turn.rs:278-286`） | **`AgentCommand::Cancel`**（`turn.rs:281`） |
| `session/request_permission`（出站） | `permission::handle_approval`（`permission.rs:111`） | 客户端选项回填 **`AgentCommand::Respond`**（`permission.rs:166`）；auto_approve 直通（`dispatch.rs:577`） |
| `elicitation/create`（出站） | `elicitation.rs` | **`AgentCommand::Respond`**（`elicitation.rs:221`）；不支持/失败则 `Null` / `declined`（`:177`、`:187`、`:201`） |
| 本地 `/compact` | `commands.rs` | **`AgentCommand::Compact { focus: None }`**（`commands.rs:487`） |
| 未识别请求 | `mod.rs:522-552` | 只对 Request 回错；Response/Notification 放行 |
| v2 链 | `v2.rs:657` NewSession、`:702` Prompt、`:741` CancelSession、`:769` close、`:782` delete、`:797` list、`:827` resume、`:922` config option | 共用 `turn.rs`；审批 `AgentCommand::Respond`（`v2.rs:516/524`） |

观察：**只有三类东西跨越边界**——`SendMessage`/`Invoke`（人要模型做事）、`Cancel`/`Compact`（控制）、`Respond`（审批与问人的答复）。其余协议方法都在宿主侧解决（建/停/列会话、切 mode、重放）。

## 5. 会话身份

- wire id 是 `acp-<native session id>`（`sessions.rs`），映射回原生 id 后就是 kernel 的会话身份；
- `session/new` / `resume` 各自起一个独立的 `CodingRuntime`（`engine.rs:124`），所以 ACP 的多会话与 daemon 的多会话是同一形态：一进程多 runtime、一会话一租约；
- `session/load` 的重放不是"再跑一遍"，而是把日志投影成 wire updates（`replay.rs`）。

## 6. 审批与问人的语言差异

ACP 的 `session/request_permission` 与 `elicitation/create` 是两套不同的客户端交互：

| 内部 | ACP |
|---|---|
| 审批请求（`APPROVAL_KIND`） | `session/request_permission`：客户端回选项，映射成 `PermissionDecision`，再以 `AgentCommand::Respond` 交回 |
| `request_user_input` | `elicitation/create`：失败或不支持时回 `Null` / `declined`，保持 fail-closed |

`initialize` 时先看客户端是否声明 `elicitation.form` 能力（`mod.rs:239-246`），所以不支持 elicitation 的客户端不会收到它渲染不了的表单——而是拿到一个明确的"问不了"，由 runtime 按拒绝处理。

## 7. MCP 注入

`mcp.rs`（235 行）把客户端在 `session/new` 里传的 `mcpServers` 转成 coding 的 MCP 配置。这意味着 IDE 可以把**自己的** MCP server 带给 agent，而不需要用户在本机 `.mcp.json` 里再配一遍。

## 8. 边界：ACP 不做什么

| 不做 | 原因 |
|---|---|
| 不实现自己的 agent 循环 | 用的是同一个 `CodingRuntime` |
| 不落盘 | 会话由 runtime + `session-store` 写 |
| 不定义新的审批语义 | 审批在 capabilities 的闸里；ACP 只是把问题翻译成 wire |
| 不在 daemon 里 | daemon 目前不依赖 `agent-client-protocol`；IDE 场景由 CLI 的 `acp` 子命令承担 |
