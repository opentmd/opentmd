# 16 · atomcode-capabilities：MCP 客户端

## 概述

AtomCode 的 MCP（Model Context Protocol）客户端位于 `crates/atomcode-capabilities/src/mcp/`，由 cargo feature `mcp` 控制编译，约 1.1 万行 Rust 代码（不含测试）。它负责：

- 读取用户级 `~/.atomcode/mcp.json` 和项目级 `.mcp.json`（JSONC），合并两级配置，展开环境变量；
- 按“项目信任”分区，后台并行连接 stdio 子进程或 Streamable HTTP 端点；
- 发现远端工具，把它们包装成内核 `Tool`（`McpToolAdapter`），对外名称为 `mcp__{server}__{tool}`；
- 管理调用、取消、对账、重连和关停（ADR 0031）；
- 实现 OAuth 2.1 登录与刷新（RFC 9728 / 8414 / 7591 / PKCE），并支持宿主自行托管凭据存储（`DocumentStore`）。

本模块不负责工具目录的挂载与撤下，这部分由上层 `atomcode-coding` 的 `CodingRuntime` 负责（ADR 0002）。本模块提供的是 registry、事件和适配器这些“零件”。

源码基线：AtomCode 5.2.8（`/home/jiahua/Desktop/ETC/atomcode`）。本文提到的行号以该版本为准。

---

## 1. 职责与定位

| 维度 | 说明 |
|---|---|
| crate 层级 | `atomcode-capabilities` 属于 L1，只依赖 L0 `atomcode-kernel`，另有可选依赖 `atomcode-config`（提供 `DocumentStore`、`endpoints`）。禁止依赖 `atomcode-core`。 |
| feature | `mcp`。启用后也会编译 `fs`（atomic_write）和 `proxy`（HTTP 代理策略），见 `src/lib.rs`。 |
| 消费方 | `atomcode-coding/src/parts.rs::prepare`（唯一装配路径）、`atomcode-cli`（`atomcode mcp add/add-github-oauth/login/logout`）、`atomcode-daemon`（`GET /mcp/status`、`POST /mcp/reload`、`POST /live/mcp/trust`）、`atomcode-tuix`（`/mcp` 斜杠命令）。 |
| 协议面 | 只实现 `initialize`、`notifications/initialized`、`tools/list`、`tools/call`。不实现 resources、prompts、sampling、elicitation、roots，也不实现 `list_changed`。 |
| 安全基线 | MCP 被视为外部不可信代码，默认 `risk() = Risky`。项目级配置在项目被信任之前不会启动。server instructions 会被包裹在不可信边界中。 |
| 健壮性基线 | `mod.rs` 对非测试代码开启 `#![deny(clippy::unwrap_used, clippy::expect_used, clippy::panic)]`。release profile 是 `panic=abort`，所以外部 server 的任何坏输出都必须变成 `Err`，不能让进程崩溃。 |

---

## 2. 依赖图

```mermaid
graph TD
  subgraph L2+ 消费方
    coding[atomcode-coding<br/>parts.rs prepare / CodingRuntime]
    cli[atomcode-cli<br/>mcp 子命令]
    daemon[atomcode-daemon<br/>/mcp/status /mcp/reload]
    tuix[atomcode-tuix<br/>/mcp 斜杠命令]
  end
  subgraph capabilities::mcp
    mod[mod.rs<br/>register_mcp_tools / CONNECT_TIMEOUT]
    registry[registry.rs<br/>McpRegistry]
    tool[tool.rs<br/>McpToolAdapter]
    result[result.rs<br/>结果/图片规范化]
    client[client.rs<br/>McpClient trait]
    stdio[transport_stdio.rs<br/>StdioClient]
    http[transport_http.rs<br/>HttpClient]
    oauth[oauth.rs<br/>McpTokenStore / login]
    config[config.rs<br/>McpStorage / parse / merge]
    trust[trust.rs<br/>mcp_trust.json]
    req[requirements.rs]
    types[types.rs]
  end
  kernel[atomcode-kernel<br/>Tool / ToolRegistry / Risk]
  cfg[atomcode-config<br/>DocumentStore / endpoints]
  fs[capabilities::fs<br/>atomic_write]
  proxy[capabilities::proxy]
  jsonc[capabilities::jsonc]

  coding --> mod & registry & config & trust & oauth
  cli --> config & oauth & trust
  daemon --> registry
  tuix --> registry
  mod --> tool --> registry
  tool --> result
  registry --> client
  stdio -.impl.-> client
  http -.impl.-> client
  registry --> stdio & http & config & trust & req
  http --> oauth --> fs
  http --> proxy
  config --> jsonc & cfg
  trust --> fs
  tool --> kernel
```

---

## 3. 模块地图

| 文件 | 行数 | 职责 |
|---|---:|---|
| `mod.rs` | 85 | 模块导出、clippy deny、`CONNECT_TIMEOUT = 30s`、`register_mcp_tools(reg, adapters) -> Vec<String>`，并重新导出 `DocumentStore` / `DocumentResult` |
| `client.rs` | 87 | `McpClient` trait、`McpToolInfo`、`ToolRequestGuard`（已派发请求的放弃标记）、`CANCELLED_TOOL_REQUEST` 文案 |
| `types.rs` | 302 | JSON-RPC 类型、`MCP_PROTOCOL_VERSION`、`initialize_params()`、`McpToolDefinition` / 注解、`ContentBlock`、`CallToolResult`、`ServerStatus` |
| `requirements.rs` | 88 | `requiredExperimentalCapabilities` 校验与握手检查 |
| `config.rs` | 2214 | 配置解析（JSONC）、两级合并、`${VAR}` / `~` 展开、各类“读-改-写”编辑函数（文件版 + `*_into_text` 版）、`McpStorage` |
| `trust.rs` | 238 | 项目信任库 `mcp_trust.json`、`partition_by_trust` |
| `registry.rs` | 2682 | `McpRegistry`：后台并行连接、连接屏障、状态合并、`tools/list`、`call_tool`、`finish_turn`、`shutdown`、server instructions 渲染、`project_trust_key` |
| `tool.rs` | 385 | `McpToolAdapter`（远端工具 → kernel `Tool`）、名称清洗与稳定别名、风险判定、取消语义 |
| `result.rs` | 380 | `CallToolResult` → 文本 / 图片输出；图片限额、格式与 MIME 校验、去重 data URL |
| `transport_stdio.rs` | 1423 | `StdioClient`：子进程、NDJSON / Content-Length 帧、单截止时间、generation 重连、放弃后中毒 |
| `transport_http.rs` | 1125 | `HttpClient`：Streamable HTTP（POST，响应为 JSON 或 SSE）、`Mcp-Session-Id`、`MCP-Protocol-Version`、OAuth bearer 注入、DELETE 会话 |
| `oauth.rs` | 1666 | `McpOAuthToken`、`McpTokenStore`（文件 / 宿主托管）、刷新、发现与登录、GitHub OAuth App 特例 |
| `util.rs` | 17 | 本地 home / config 目录与控制台辅助 |
| `src/bin/mcp-test-server.rs` | 371 | 测试用 stdio server，行为由环境变量开关 |
| `tests/mcp.rs` | 1804 | 集成测试 |

---

## 4. 核心类型

### 4.1 `McpClient` trait（`client.rs:22`）

```rust
#[async_trait]
pub trait McpClient: Send + Sync {
    async fn initialize(&mut self) -> Result<InitializeResult>;
    async fn list_tools(&self) -> Result<ListToolsResult>;
    async fn call_tool(&self, tool_name: &str, arguments: serde_json::Value)
        -> Result<CallToolResult>;
    /// Retire abandoned dispatched work before the current turn terminal.
    async fn finish_turn(&self) -> Result<()> { Ok(()) }
    async fn shutdown(&self) { /* 默认 no-op */ }
    fn server_name(&self) -> &str;
    fn status(&self) -> ServerStatus;
}
```

- 只有 `initialize` 需要 `&mut self`。连接建立后，客户端以 `Arc<dyn McpClient>` 的形式共享，并发调用由各传输内部的锁串行化。
- `finish_turn` 是 ADR 0031 引入的“回合终点”钩子：stdio 在这里清理被放弃的传输。

`McpToolInfo`（`client.rs:10`）字段为 `{ server_name, tool_name, description, input_schema, read_only }`，是 registry 与 adapter 之间传递的“去协议化”工具描述。

`ToolRequestGuard`：持有一个 `Arc<AtomicU64>` 形式的 abandoned 标记。调用 `dispatched(tag)` 时登记请求的 tag；如果 guard 在 `disarm()` 之前被 drop（例如外层 future 被取消），就把 tag 写入 abandoned。传输层据此知道“有一个已发出但无人接收的请求”，从而拒绝后续调用，直到显式重连。

### 4.2 协议类型（`types.rs`）

```rust
pub const MCP_PROTOCOL_VERSION: &str = "2025-11-25";      // types.rs:15
pub fn initialize_params() -> serde_json::Value;           // types.rs:24
// => {"protocolVersion":"2025-11-25","capabilities":{},
//     "clientInfo":{"name":"atomcode","version":env!("CARGO_PKG_VERSION")}}

pub struct InitializeResult { protocol_version, capabilities: ServerCapabilities,
                              server_info, instructions: Option<String> }
pub struct ServerCapabilities { tools: Option<ToolsCapability>,
                                experimental: Option<Map<..>> }
pub struct McpToolDefinition { name, description, input_schema,
                               annotations: Option<McpToolAnnotations> }
impl McpToolAnnotations {
    pub fn is_read_only(&self) -> bool  // readOnlyHint==true && destructiveHint!=true
}
pub enum ContentBlock { Text{text}, Image{data, mime_type /* alias mimeType */},
                        Resource{resource} }
pub struct CallToolResult { content: Vec<ContentBlock>,
                            is_error: bool /* isError | is_error */ }
pub enum ServerStatus { Connecting, Connected, BlockedUntrusted,
                        Failed(String), Disconnected }
```

要点：

- 协议版本固定为 `2025-11-25`，不升级到 `2026-07-28`。原因是新修订用 `server/discover` 取代了 `initialize` 握手，当前客户端不支持。
- `capabilities: {}` 为空。历史上曾错误地声明 `{"tools":{}}`，但 `tools` 是服务器端能力，客户端不应声明。
- 注解冲突时（`readOnlyHint` 与 `destructiveHint` 都为 true），按“非只读”处理，在 plan 模式下需要审批，与 codex 的行为一致。

### 4.3 配置类型（`config.rs:23-130`）

```rust
pub enum McpTransportConfig {
    Stdio { command: String, args: Vec<String>, env: BTreeMap<String,String>, timeout_ms: Option<u64> },
    Http  { url: String, headers: BTreeMap<String,String>, auth: Option<McpHttpAuthConfig>, timeout_ms: Option<u64> },
}
pub enum McpTransportKind { Stdio, Http }          // 不携带凭据的判别枚举，可安全用于遥测
pub enum McpHttpAuthConfig { OAuth(McpOAuthConfig) }
pub struct McpOAuthConfig { provider, issuer, resource, client_id, client_secret_env, scopes: Vec<String> }
pub struct McpServerConfig {
    pub name: String, pub disabled: bool, pub config: McpTransportConfig,
    pub source: McpConfigSource, pub trust: bool, pub auto_approve: Vec<String>,
    pub allowed_tools: Option<Vec<String>>,
    pub required_experimental_capabilities: BTreeMap<String, u64>,
}
pub enum McpConfigSource { Project, User /* as_str()=="global" */, Driver }
```

`Driver` 来源指“驱动方”注入的 server，例如 ACP 客户端在 `session/new` 中携带的 server。这类 server 不受项目信任门控。

`McpStorage`（`config.rs:264`）：

```rust
impl McpStorage {
    pub fn new(project_dir, user_dir) -> Self;
    pub fn with_user_config(self, store: Arc<dyn DocumentStore>) -> Self;  // 宿主托管 mcp.json
    pub fn with_tokens(self, store: Arc<dyn DocumentStore>) -> Self;       // 宿主托管 mcp_auth.toml
    pub fn load(&self) -> Result<Vec<McpServerConfig>>;
    pub fn load_including_disabled(&self) -> Result<Vec<McpServerConfig>>;
    pub fn set_server_disabled(..); pub fn merge_stdio_server(..);
    pub fn merge_http_oauth_server(..); pub fn add_auto_approved_tool(&self, server, tool);
    pub fn tokens(&self) -> McpTokenStore;
}
```

### 4.4 `McpRegistry`（`registry.rs:138`）

主要字段（按用途归类，均为 `Arc` 包装，`share()` 克隆所有 Arc 得到同一份共享状态）：

| 类别 | 字段 | 锁类型 / 说明 |
|---|---|---|
| 连接 | `servers` | `tokio::RwLock<HashMap<String, Arc<dyn McpClient>>>` |
| 生命周期 | `closing` | `CancellationToken`，shutdown 后拒绝新连接 |
| 生命周期 | `connection_barrier` | `RwLock<()>`：连接中的任务持有读租约，`shutdown` 获取写锁，确保没有“晚到”的发布 |
| 状态 | `failed_servers`、`status_overrides`、`configured_servers`、`connecting_servers`（计数）、`connected_configs` | 用于 `server_statuses` 合并 |
| 就绪 | `initial_ready` | `watch::Sender<bool>`，电平触发，所有等待者都能被唤醒 |
| 取消 | `cancelled` | `watch`，`cancel_pending_work` 设置 |
| 授权 | `trusted_servers`、`auto_approved_tools`、`tool_aliases`、`allowed_tools`、`config_auto_approvals` | `std::sync::RwLock`，因为 `Tool::risk()` 是同步函数 |
| 指引 | `server_instructions` | 已规范化的 instructions |
| 缓存 | `listed_tools` | 上一次 `tools/list` 的结果，供无网络重新挂载 |

主要方法签名摘录：

```rust
pub fn from_storage_background(storage: McpStorage,
        event_tx: Option<UnboundedSender<McpConnectEvent>>,
        extra_servers: Vec<McpServerConfig>) -> Self;                 // :663
pub async fn add_server(&self, config: McpServerConfig) -> Result<()>;      // :972
pub async fn reconnect_server(&self, config: McpServerConfig) -> Result<()>;// :1074
pub async fn list_all_tools(&self) -> Vec<McpToolInfo>;                     // :1152
pub fn listed_tools(&self) -> Vec<McpToolInfo>;                             // :1222
pub async fn call_tool(&self, server, tool, args, ..) -> Result<CallToolResult>; // :1314
pub async fn server_statuses(&self) -> Vec<(String, ServerStatus)>;         // :1359
pub async fn wait_for_initial_connections(&self, timeout: Duration) -> bool;// :1402
pub async fn finish_turn(&self);                                            // :1437
pub async fn shutdown(&self) -> usize;   // 返回超时未关闭的客户端数         // :1487
pub fn connection_matches(&self, config: &McpServerConfig) -> bool;         // :286
pub fn instructions_for_mounted_tools(&self, mounted: &[String]) -> Option<String>; // :408
```

连接事件（`registry.rs:49`）：

```rust
pub struct ConnectAttempt { transport: McpTransportKind, source: McpConfigSource, duration_ms: u64 }
pub enum McpConnectEvent {
    Connected { server, attempt: ConnectAttempt, .. },
    Failed { server, error, attempt: Option<ConnectAttempt> },
    Warning { server, message },
    BlockedUntrusted { server },
}
```

### 4.5 `McpToolAdapter`（`tool.rs:71`）

```rust
pub const MAX_MCP_TOOL_NAME_LEN: usize = 64;                // tool.rs:37
pub fn sanitize_name_segment(s: &str) -> String;            // tool.rs:24  非 [A-Za-z0-9_-] → '-'
pub fn mcp_tool_full_name(server: &str, tool: &str) -> String; // tool.rs:43
impl McpToolAdapter {
    pub fn new(registry: Arc<McpRegistry>, info: McpToolInfo) -> Result<Self, String>; // :88
    pub fn full_name(&self) -> &str;
}
```

它实现 kernel 的 `Tool`：`name()` 返回最终别名，`description()` 加上 `[MCP:server]` 前缀，`risk()`、`read_only_hint()`、`always_grant_scope()` 和 `execute()` 的语义见 §5.4。

---

## 5. 关键流程

### 5.1 后台连接（`from_storage_background`，`registry.rs:663` 起）

```mermaid
sequenceDiagram
  participant RT as CodingRuntime.prepare
  participant R as McpRegistry
  participant T as trust.rs
  participant BG as tokio::spawn (每 server)
  participant C as Stdio/HttpClient
  RT->>R: from_storage_background(storage, event_tx, extra)
  R->>R: storage.load()（失败 → status["config"]=Failed，立即 initial_ready=true）
  R->>T: partition_by_trust(servers, project)
  T-->>R: allowed / blocked(Project 来源)
  R-->>RT: McpConnectEvent::BlockedUntrusted(每个 blocked)
  R->>R: apply_trust_from_config（trust/autoApprove/allowedTools）
  R->>R: 为每个 server 预留 ConnectingAttempt（connecting_servers += 1）
  R-->>RT: 立即返回 registry（不阻塞）
  par 每个 server 并行
    BG->>R: connection_barrier.read()（读租约）
    BG->>C: new(...)
    BG->>C: select!{ closing, cancelled, initialize() } (CONNECT_TIMEOUT 30s)
    alt 成功
      BG->>R: 规范化 instructions；servers 写锁内 publish
      BG->>R: 旧客户端 → RetiringClient.shutdown()
      BG-->>RT: Connected{attempt{transport, source, duration_ms}}
    else 失败/超时
      BG-->>RT: Failed{error, attempt}
    end
  end
  BG->>R: 全部结束 → initial_ready = true（唤醒所有等待者）
```

- TUI 不等待，每个 server 连上后由上层 `mount()` 原子发布其工具，下一轮生效。headless 和 clix 调用 `wait_mcp_ready(CONNECT_TIMEOUT)`，有界等待所有初次连接落定（`docs/mcp.md` §3）。
- `extra_servers` 用来传入 Driver 来源的 server，它们不参与信任分区。
- 加载配置失败时，只登记一个名为 `"config"` 的 Failed 条目，不连接任何 server，面板会显示失败原因（“读不出来是错误，不是空配置”）。

### 5.2 工具发现（`list_all_tools`，`registry.rs:1152`）

```
servers.read() → 拷贝 Vec<(name, Arc<dyn McpClient>)> 快照 → 释放锁
  └─ FuturesUnordered: 每个 client.list_tools() + timeout(list_tools_timeout)
        list_tools_timeout = server.timeout_ms(默认 30000) + 5s
     ├─ Ok  → 按 allowed_tools 过滤（None=全允许；Some([])=全拒绝；精确匹配原始名）
     │        → McpToolInfo{read_only = annotations.is_read_only()}
     └─ Err → status_overrides[name] = Failed(e)；发 Warning 事件
  → 汇总后排序（稳定顺序，保证提示前缀可缓存）→ 写入 listed_tools 缓存
```

注意：网络 I/O 期间不持有 `servers` 锁，这是 ADR 0002 的要求（“tools/list 的网络 I/O 不持有发布锁”）。

### 5.3 工具命名与别名（`tool.rs`）

```
raw = (server, tool)
name = "mcp__" + sanitize(server) + "__" + sanitize(tool)
if 原名含非法字符 或 len(name) > 64:
    suffix = hex(sha256(len(server)||server||len(tool)||tool))[..32]
    name   = truncate(name, 64 - 2 - 32) + "__" + suffix
registry.register_tool_alias(name, (server, tool))
    已存在同名别名但身份不同 → Err（fail-closed，绝不替换）
```

- 调用时始终按原始的 `(server, tool)` 路由，清洗只影响对模型可见的名称。
- `autoApprove` 匹配（`apply_trust_from_config`）接受三种写法：裸工具名、`mcp__{该server}__{原始tool}` 原始限定名，以及最终别名。代码不会按 `__` 随意切分名称，因为 server 名本身可能包含 `__`。

### 5.4 工具执行与取消（`McpToolAdapter::execute` + ADR 0031）

```mermaid
flowchart TD
  A[execute(args, cancel)] --> B{cancel 已触发?}
  B -- 是 --> B1[返回: cancelled, no request was sent]
  B -- 否 --> C{args 是合法 JSON object?}
  C -- 否 --> C1[返回 is_error 结果]
  C -- 是 --> D[registry.call_tool<br/>检查 allowedTools → 取 client 快照（不持锁等待）]
  D --> E{select! cancel vs call}
  E -- 调用完成 --> F[result.rs 规范化<br/>含图片 → spawn_blocking]
  E -- 取消先到 --> G[drop 调用 future<br/>ToolRequestGuard 写 abandoned tag]
  G --> H[返回: 结果未验证, 不要重放<br/>CANCELLED_TOOL_REQUEST]
  H --> I[客户端进入 '不确定' 状态<br/>后续调用 Failed，直到显式 reconnect]
  I --> J[回合结束 finish_turn<br/>stdio: 清理传输]
```

风险判定：

```rust
fn risk(&self) -> Risk {
    if info.read_only || registry.is_server_trusted(server)
       || registry.is_tool_auto_approved(full_name) { Risk::Safe } else { Risk::Risky }
}
fn always_grant_scope(&self, _args) -> String { String::new() } // Always 授权按工具名，与参数无关
```

运行时用户选择 “Always” 后，`mark_tool_auto_approved` 会立即生效，并通过 `McpStorage::add_auto_approved_tool` 写回配置：定义该 server 的若是项目文件就写项目 `.mcp.json`，否则写用户 `mcp.json`。如果配置文件带注释，写回会被拒绝，但本会话内的放行仍然有效。

### 5.5 stdio 传输（`transport_stdio.rs`）

```
spawn(command, args, env)
  stdin=piped, stdout=piped, stderr=null, kill_on_drop(true)
  Windows: CREATE_NO_WINDOW；npx/npm/yarn/pnpm/*.cmd/*.bat → cmd.exe /C
启动排空：500ms 内读掉非协议行，首个协议行暂存 preread_line
请求：
  request_lock 串行 → 写一行 NDJSON（params 为 None 时省略该字段）→ flush → 读
  write/flush/read 共用一个 deadline（timeout_ms，默认 30000）
读取：
  兼容 NDJSON 与 "Content-Length: N\r\n\r\n<body>"
  单消息 ≤ 10 MiB，头部 ≤ 16 KiB，重复或非法 Content-Length → 协议错误
  非协议行最多跳过 100 行
  server→client 请求：回 -32601；通知：跳过；id 不匹配的过期回复：跳过
重连（generation 计数，防止并发重复重启）：
  可重连错误 = 协议错误 | 连接关闭 | Elapsed | BrokenPipe | ConnectionReset | UnexpectedEof | InvalidData | TimedOut
  tools/list：重连后重试一次
  tools/call：若请求可能已经写出 → 不重放；后台重连（recovery_in_progress + Notify），返回“结果未知”
放弃（abandoned_generation ≠ 0）：
  后续调用直接失败，status=Failed，直到 reconnect_server
finish_turn：存在被放弃的请求 → 清理传输
shutdown：等后台恢复最多 4s → stop_owned_process
stop_owned_process：关闭 stdin → 排空 stdout → 宽限 2s → kill → 再等 1s
status()：try_wait 检测子进程是否已退出
```

### 5.6 Streamable HTTP 传输（`transport_http.rs`）

```
POST <url>   Content-Type: application/json
  Accept: application/json, text/event-stream     （用户未自定义时）
  Authorization: Bearer <oauth>                   （用户未自定义 Authorization 时，从 McpTokenStore 取；
                                                   已过期则同步刷新）
  Mcp-Session-Id: <从响应捕获>                    （用户固定的不覆盖）
  MCP-Protocol-Version: <协商结果>                （握手之后才发送；用户固定的不覆盖）
响应：
  application/json   → 单个 JSON-RPC
  text/event-stream  → parse_sse_jsonrpc：收集 data: 行，返回 id 匹配的帧
  响应体流式读取，上限 10 MiB
  401/403 且配置了 auth → 提示 "run `atomcode mcp login <server>`"
initialize 之后：
  发送 notifications/initialized（不等待结果）
  设置了 requiredExperimentalCapabilities 时，会话 id 变化 → Failed
shutdown / Drop：
  尽力 DELETE <url>（带 Mcp-Session-Id），预算 2s；用户固定的会话 id 不删除
代理：遵循 capabilities::proxy 策略
```

> 未实现：旧式 HTTP+SSE 传输（`GET /sse` 加 `POST /messages` 的双端点模式）。配置中的 `type: "sse"` 会被忽略，传输方式只由 `url` 推断为 Streamable HTTP。HTTP 也没有 stdio 那样的自动重连（`docs/mcp.md` §7）。

### 5.7 OAuth 登录（`oauth.rs:428 login_mcp_oauth_until`）

```mermaid
sequenceDiagram
  participant U as 用户 / CLI / TUI
  participant O as oauth.rs
  participant M as MCP server
  participant AS as 授权服务器
  participant B as 浏览器
  U->>O: login_mcp_oauth_until(opts, announce, stop)
  alt 配置了 issuer
    O->>AS: GET RFC8414 / OIDC 元数据
  else 未配置
    O->>M: POST initialize（探测）
    M-->>O: 401 WWW-Authenticate: resource_metadata=...
    O->>M: GET RFC9728 受保护资源元数据（候选：insert → append → origin root）
    O->>AS: GET 授权服务器元数据（host 不可达 → 立即停止）
  end
  opt 无 client_id
    O->>AS: RFC7591 动态注册（client_name=AtomCode，token_endpoint_auth_method=none）
  end
  O->>O: PKCE S256 + state；监听 127.0.0.1:0/callback
  O-->>U: announce(WaitingForBrowser{url})
  O->>B: 打开授权 URL
  B->>O: GET /callback?code&state（stop 每 100ms 轮询 cancel/timeout）
  O->>AS: POST token（code + code_verifier + resource）
  O->>O: McpTokenStore.save_token(server, McpOAuthToken)
```

- 网络使用阻塞式 reqwest，连接超时 10s（`OAUTH_CONNECT_TIMEOUT`），请求超时 30s（`OAUTH_REQUEST_TIMEOUT`）。
- 本模块不向 stdout 写任何东西，UI 提示全部通过 `McpOAuthStep::{Asking{host}, WaitingForBrowser{url}}` 回调交给调用方（`oauth.rs:379`）。
- 刷新逻辑：`token_is_expired` 在 `now + 60s ≥ expires_at` 时返回 true。`refresh_mcp_oauth_token` 需要已保存的 `token_endpoint` 和 `client_id`。
- GitHub 特例（`login_github_oauth`，`oauth.rs:598`）：使用 GitHub OAuth App，`client_id` 来自环境变量 `ATOMCODE_GITHUB_MCP_CLIENT_ID`，必须配置 `client_secret_env`，默认 scope 为 `repo read:org notifications`，resource 为 `https://api.githubcopilot.com/mcp/`。
- `client_id_advice` 会根据配置来源（User / Project / Driver）给出不同的修复建议。

### 5.8 关停（`shutdown`，`registry.rs:1487`）

```
closing.cancel()                      // 正在连接的任务在 select! 中退出
connection_barrier.write().await      // 等所有持有读租约的“候选”结束，之后不可能再有发布
take servers → 并行 client.shutdown()，每个 8s 超时
return 超时数量
```

`finish_turn`（`registry.rs:1437`）：对每个客户端调用 `finish_turn`，各 8s 超时。如果迟到的错误对应的客户端已经被替换（用 `Arc::ptr_eq` 比较），就忽略这个错误，避免旧回合的清理把新发布的替代者标成失败（测试 `old_turn_cleanup_cannot_poison_a_published_replacement`）。

---

## 6. 配置与环境变量

### 6.1 文件位置与合并

| 文件 | 路径 | 来源 |
|---|---|---|
| 用户级配置 | `<user_dir>/mcp.json`（默认 `~/.atomcode/mcp.json`），可由宿主 `DocumentStore` 替代 | `User` |
| 项目级配置 | `<project>/.mcp.json`（始终是明文文件） | `Project` |
| Driver 注入 | 通过 `extra_servers` 参数传入 | `Driver` |

同名 server 时，项目级覆盖用户级（`project_over_user`）。

### 6.2 Schema

```jsonc
{
  "mcpServers": {               // 别名 "servers"；合并写回时统一改为 mcpServers 并删除 servers 键
    "<name>": {
      "type": "stdio|http|sse", // 忽略；传输方式由 command / url 推断（两者都写时按 stdio 处理）
      "disabled": false,
      "command": "npx", "args": ["-y", "pkg"], "env": {"K": "${V:-def}"},
      "url": "https://host/mcp", "headers": {"Authorization": "Bearer ${TOKEN}"},
      "auth": { "type": "oauth", "provider": "github", "issuer": "...", "resource": "...",
                "client_id": "...", "client_secret_env": "ENV", "scopes": ["..."],
                "bearer": "...", "header": "..." },
      "timeout_ms": 30000,
      "trust": false,
      "autoApprove": ["tool_a"],          // 别名 auto_approve
      "allowedTools": ["tool_a"],         // 别名 allowed_tools；省略=全部允许；[]=全部拒绝；精确匹配
      "requiredExperimentalCapabilities": {"x-feature": 1}
    }
  }
}
```

- `${VAR}` 与 `${VAR:-default}` 展开作用于 command、args、env 的值、url、headers 和 oauth 字段；未闭合的 `${` 原样保留。`~/` 展开作用于 command、args 和 url。
- `auth.type` 只要不是 `oauth` 就报错“不支持”。同时提供 `header` 和 `bearer` 时，会注入一个对应的请求头。
- `requiredExperimentalCapabilities`（`requirements.rs`）的校验规则：最多 64 项；名字非空、≤256 字节、不含控制字符；版本为正整数。握手时要求 `capabilities.experimental[name].version` 与要求的版本严格相等（u64）。这是一项连接契约，不授予任何工具权限。

### 6.3 环境变量

| 变量 | 作用 |
|---|---|
| `ATOMCODE_HOME` | 用户树根目录（决定 `mcp.json`、`mcp_trust.json`、`mcp_auth.toml` 的位置） |
| `ATOMCODE_GITHUB_MCP_CLIENT_ID` | GitHub OAuth App 的 client_id |
| 配置中 `client_secret_env` 指定的变量 | OAuth client secret（不落盘） |
| 任意 `${VAR}` | 配置模板展开 |
| `HTTP(S)_PROXY` 等 | 由 `proxy.rs` 统一处理（详见第 17 篇杂项部分） |

### 6.4 上层配置（不在本 crate）

`config.toml` 中的 `[tools.mcp] tool_search = "on" | "auto" | "off"`（默认 `on`）控制大工具目录是否改为“`mcp_search` 加按需投影 schema”。`auto` 模式在 MCP 定义合计超过模型上下文窗口 10% 时启用（`docs/mcp.md`“MCP 工具 schema 按需加载”）。实现位于 coding / harness 层。

---

## 7. 持久化格式与协议

| 文件 | 格式 | 写入方式 |
|---|---|---|
| `<user_dir>/mcp_trust.json` | `{"version":1,"projects":{"<016x key>":{"path":"/abs/project"}}}` | `fs::atomic_write(.., 0o600)`；文件损坏时按空库处理（fail-closed，全部不信任） |
| `<user_dir>/mcp_auth.toml` | `[servers.<name>]` 下为 `McpOAuthToken` 的字段：`provider, issuer, token_type, access_token, refresh_token, expires_at, scopes, resource, client_id, client_secret_env, token_endpoint` | `atomic_write 0600`；托管模式下用 `DocumentStore::update` 原子读改写 |
| `mcp.json` / `.mcp.json` | JSONC（允许注释，不允许尾逗号） | 机器改写前先调用 `json_for_rewrite`：检测到注释就拒绝改写 |

项目信任键（`registry.rs:86 project_trust_key`）的计算方法：

```
p = strip_verbatim(project_dir)            // 去掉 \\?\ 前缀
s = p.replace('\\','/').trim_end('/')
if windows { s = s.to_lowercase() }
key = format!("{:016x}", DefaultHasher::hash(PathBuf::from(s)))
```

golden test `trust_key_golden_matches_core_algorithm` 保证该算法与 core 的实现一致。注意 `DefaultHasher` 不保证跨 Rust 版本稳定，这是一项隐性风险（待确认是否已固定种子或版本）。

`DocumentStore` 协议（`atomcode-config`）：

```rust
trait DocumentStore {
    fn read(&self) -> DocumentResult<Option<String>>;
    fn update(&self, edit: &mut dyn FnMut(Option<&str>) -> DocumentResult<Option<String>>)
        -> DocumentResult<()>;     // edit 返回 None 表示删除
}
```

设计成 `update` 而不是 `write` 的原因是：多个编辑者（同进程多个 runtime、CLI 与 daemon）都做“读整份 → 改 → 写整份”时，只有宿主知道该用什么锁，因此由宿主在自己的锁内完成整个读改写。

JSON-RPC 线格式示例：

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"message":"hi"}}}
{"jsonrpc":"2.0","id":4,"method":"tools/list"}
```

第二行没有 `params` 字段：值为 None 时省略，而不是写 `"params": null`，因为部分 JS SDK 收到 null 会卡住。

---

## 8. 扩展点

| 扩展点 | 方式 |
|---|---|
| 新传输 | 实现 `McpClient` trait，并在 `registry.rs` 的连接分支中构造它（目前只有 Stdio 和 Http 两个分支） |
| 宿主凭据存储 | `McpStorage::with_user_config / with_tokens` 传入自定义 `DocumentStore`；OAuth 登录时用 `login_mcp_oauth_saving_to` |
| 宿主自管配置 UI | 纯文本函数：`parse_mcp_servers`、`set_mcp_server_disabled_in_text`、`merge_stdio_mcp_server_into_text`、`merge_http_oauth_mcp_server_into_text`、`add_disabled_http_server_into_text`、`add_auto_approved_tool_to_text` |
| Driver 注入 server | `from_storage_background(.., extra_servers)`，来源为 `McpConfigSource::Driver` |
| 连接事件消费 | 传入 `event_tx` 订阅 `McpConnectEvent`（UI 状态、遥测使用 `ConnectAttempt`） |
| 工具挂载 | `register_mcp_tools(reg, adapters)` 或上层 `CodingRuntime` 的 mount/unmount |
| 能力契约 | `requiredExperimentalCapabilities` 用于强制要求 server 的实验能力版本 |

---

## 9. 错误语义

| 场景 | 行为 |
|---|---|
| 配置解析或读取失败 | 不连接任何 server，状态中出现 `config: Failed(..)`，`initial_ready` 立即为 true |
| 单个 server 连接失败或超时 | `Failed(err)`，发出 `McpConnectEvent::Failed`，不影响其他 server |
| 项目不受信任 | Project 来源的 server 状态为 `BlockedUntrusted`，常量 `PROJECT_NOT_TRUSTED = "this project is not trusted"` 供前端识别 |
| `tools/list` 失败 | 通过 override 标为 Failed，并发 Warning；已连接的客户端保留 |
| 工具不在 allowedTools 中 | `call_tool` 直接拒绝，同时在发现阶段就被过滤掉 |
| 调用前已取消 | 不发送请求，返回 “no request was sent” |
| 已派发的调用被取消 | 返回“结果未验证，不要重放”；客户端被标记为 abandoned，之后的调用失败，直到显式 `reconnect_server` |
| stdio 管道断开（调用中） | 不重放，在后台重连，返回“结果未知” |
| 工具返回 `isError` | 内容前加 `MCP tool error:` 前缀，仍作为工具结果交给模型 |
| 图片不合规 | 丢弃全部图片，保留文本，并附加 “image output rejected” |
| HTTP 401/403 | 提示运行 `atomcode mcp login <server>` |
| 别名冲突 | `McpToolAdapter::new` 返回 Err，该工具不挂载 |
| 改写带注释的配置 | 返回 Err，拒绝改写 |
| `shutdown` 超时 | 返回超时的客户端数量，由调用方决定是否告警 |

---

## 10. 测试

`tests/mcp.rs`（集成测试，基于 `mcp-test-server`）：

- `registry_connect_discover_and_call_echo`
- `allowed_tools_filter_discovery_and_execution_without_granting_approval`
- `stdio_reconnects_once_after_server_exit_for_concurrent_calls`
- `stdio_timeout_uses_one_deadline_without_replaying_tool`
- `concurrent_failures_reconnect_the_generation_that_actually_failed`
- `stdio_correlates_replies_past_notifications_and_stale_ids`
- `malformed_stdio_result_is_not_replayed_or_received_by_the_next_call`
- `dispatched_cancellation_and_forced_drop_require_explicit_reconnect_without_replay`
- `dropping_a_queued_stdio_call_does_not_poison_another_call_or_dispatch_it`
- `cancelled_http_request_cannot_be_unpoisoned_by_a_late_response`
- `shutdown_awaits_unpublished_candidates_and_fences_late_connections`
- `adapter_passes_kernel_tool_conformance`
- `background_registry_reads_project_mcp_json`
- `manual_reconnect_*`（一组手动重连用例）

模块内单元测试（部分）：

- `trust_key_golden_matches_core_algorithm`
- `untrusted_project_stdio_server_never_connects`
- `driver_supplied_extra_servers_connect_despite_untrusted_project`
- `initial_readiness_wakes_every_concurrent_waiter`
- `old_turn_cleanup_cannot_poison_a_published_replacement`
- `shipped_mcp_json_example_parses_as_is`（保证 `.mcp.json.example` 可以原样解析）
- `rewriting_a_commented_file_is_refused_instead_of_dropping_comments`
- `destructive_hint_overrides_read_only_hint`
- `colliding_readable_names_receive_distinct_stable_aliases`
- `config.rs` 中的 `hosted_tests`、`text_tests`；另有跨 crate 测试 `atomcode-coding/tests/mcp_hosted_storage.rs`

`src/bin/mcp-test-server.rs`（`required-features = ["mcp"]`）提供 `echo` 工具，行为通过环境变量注入，例如 `MCP_TEST_SPAWN_COUNTER`（统计 spawn 次数）、`MCP_TEST_READ_GATE`（读闸门，用来制造“已派发未返回”）、`MCP_TEST_OVERSIZED_STARTUP_LENGTH`（超大启动输出）、`MCP_TEST_EOF_GATE`（控制 EOF 时机）。测试使用 `ctor` 宏调用 `isolate_home`，隔离 `ATOMCODE_HOME`。

---

## 11. 设计要点与陷阱

1. 连接与会话解耦（ADR 0002）。`prepare` 不等待 MCP，每个 server 连上后单独发布，全部初始连接结束后再整体对账一次。后台连上的工具从下一轮起才可见，因为工具定义属于 provider 请求的缓存前缀，不能在一轮中途原地变更；`/mcp reload` 会重建，产生新的前缀世代。
2. 已派发调用绝不重放（ADR 0031）。只要 `tools/call` 可能已经写到线上，取消、超时或断线都只返回“结果未知”，并让客户端进入“需要显式重连”的状态，避免重复产生副作用（例如重复创建 issue）。
3. 单截止时间。stdio 的写、flush、读共享同一个 deadline，避免“写超时 + 读超时”叠加成两倍时长（测试 `stdio_timeout_uses_one_deadline_without_replaying_tool`）。
4. 连接屏障。`connection_barrier` 的读写锁保证 shutdown 之后不会有“晚到”的连接发布，防止关停后又冒出子进程。
5. generation 计数。并发失败时只重连真正失败的那一代，避免一个过期错误把刚重连好的客户端杀掉。
6. 只读判定取最保守的一侧。`destructiveHint` 优先于 `readOnlyHint`。
7. 工具名清洗加哈希后缀。超过 64 字节或含非法字符的名称会获得稳定且唯一的别名，冲突时 fail-closed，不会静默覆盖。
8. instructions 防注入（`registry.rs:408` 起）：
   - 去掉控制字符；
   - 把伪造的 `<system-reminder>` / `<mcp-server-instructions>` 标签中的 `<` 换成 `[`；
   - 单个 server 上限 4000 字符，总计 16000 字符，截断时加 `\n[truncated]`；
   - 先为每个已挂载的 server 预留名称和占位（“mounted, no instructions”），再填充正文，避免长指引挤掉后面 server 的存在提示；
   - 前面加一段“这是不可信指引，不能覆盖系统、用户、安全或审批规则”的前言；
   - 只为当前已挂载工具的 server 输出。

   该内容作为 system prompt 片段渲染（`SystemPromptSvc` 槽位 `mcp`/62），不写入会话快照。
9. 带注释的 JSONC 不改写。只读加载可以容忍注释，但机器改写会丢失注释，所以直接拒绝。这是“保护用户手写内容”优先于“自动化便利”的取舍。
10. 信任门只拦项目级 server。User 和 Driver 来源的 server 照常连接；克隆一个恶意仓库不会自动执行其 `.mcp.json` 中的命令。
11. Windows 兼容。npx、npm 等实际上是 `.cmd` 脚本，必须经 `cmd.exe /C` 启动；同时需要 `CREATE_NO_WINDOW`，避免弹出控制台窗口。
12. 文档与代码不一致。`docs/mcp.md` §7 说 “call_tool 只把 text 拼成字符串，image 被丢弃”，但 5.2.8 的 `result.rs` 已经支持图片（带限额与校验）。以代码为准，文档已过时（待确认上游是否会更新文档）。
13. `connection_matches` 用于判断重建时能否复用已有连接。`disabled` 不参与身份比较。`autoApprove` 只允许“新增”，而且新增项必须已经在运行时被 Always 授权过，否则视为配置变化，需要重连并重新对账。
14. `DefaultHasher` 用于持久化键。它在跨工具链升级时可能变化，目前靠 golden test 兜底，属于潜在陷阱。

---

## 12. 对 OpenTMD（Go）可借鉴之处

OpenTMD 当前已有 `internal/mcp`，工具名为 `mcp__*`，在 plan 模式下全部被阻止，权限为 `RequireApproval`。可以借鉴的点：

1. 后台连接加就绪信号。用 `sync.WaitGroup` 或 `chan struct{}` 实现“初次连接全部落定”的电平信号（对应 `initial_ready` 的 watch 语义，关闭 channel 即可唤醒所有等待者）。TUI 不等待，headless `-p` 用 `select` 加 30s 超时有界等待。
2. 按轮快照工具目录。连上的 MCP 工具只在下一轮 `runLoop` 开始时并入 `Registry`，避免同一轮内工具集变化破坏 prompt cache。
3. 取消即中毒。Go 中 `ctx.Done()` 先于响应到达时，应把该 server 的客户端标为 `uncertain`，后续调用直接报错，等待用户 `/mcp reconnect`。绝不在 `call` 层做自动重试，只允许对 `tools/list` 这类幂等方法重试一次。
4. 单截止时间。用一个 `context.WithDeadline` 覆盖写、flush 和读，而不是分别设置超时。
5. 项目级 `.mcp.json` 的信任门。复用现有的 `internal/trust`：项目未被信任时，只阻止项目来源的 stdio server，用户级配置照常连接，状态显示 `blocked: untrusted project`。
6. `readOnlyHint` 放宽 plan 模式。目前 OpenTMD 在 plan 模式下阻止全部 `mcp__*` 工具，可以改为：`readOnlyHint==true && destructiveHint!=true` 的工具在 plan 模式下可用，权限分类为 `AutoApprove`。同时需要更新 `docs/architecture/permission.md` 和 plan 模式列表。
7. 工具名清洗加 sha256 后缀。OpenAI 兼容接口要求 `^[a-zA-Z0-9_-]{1,64}$`，DeepSeek 同样严格。超长或非法名称用 `sanitize + "__" + hex(sha256(len||server||len||tool))[:32]`，并维护“别名 → (server, tool)”映射，冲突时报错。
8. stdio 帧兼容。同时接受 NDJSON 和 `Content-Length` 帧；跳过启动期的日志行（设上限）；对 server 发来的请求回复 `-32601`；按 id 匹配并丢弃过期回复；省略 `"params": null`。
9. HTTP 会话头。捕获并回传 `Mcp-Session-Id`；握手后发送 `MCP-Protocol-Version`；`Accept` 同时声明 `application/json, text/event-stream`；退出时用 2s 预算发送 DELETE。
10. instructions 注入。把 `initialize.instructions` 加入 `buildSystemPrompt`，包裹在 `<mcp-server-instructions>` 中，中和伪造标签，单个 server 4000、总计 16000 字符上限，并加上“不可信”前言。
11. 宿主凭据存储接口。在 Go 中定义 `type DocumentStore interface { Read() (*string, error); Update(func(*string) (*string, error)) error }`，daemon 和 TUI 共享同一份 token 时可以避免互相覆盖。
12. 拒绝改写带注释的 JSON。如果 OpenTMD 将来支持 `/mcp add` 或 Always 写回，应先检测注释，有注释就报错，而不是静默丢弃。
13. 测试服务器用环境变量开关行为。可以在 Go 侧做一个 `cmd/mcp-test-server`，通过 `MCP_TEST_*` 环境变量制造读闸门、EOF、超大输出等场景，在单元测试中覆盖取消和重连的竞态（不需要网络，符合 OpenTMD 测试规范）。
