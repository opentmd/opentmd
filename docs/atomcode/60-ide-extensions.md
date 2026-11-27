# AtomCode IDE 扩展：VS Code 与 JetBrains

## 概述

AtomCode 的两个 IDE 扩展都不在进程内运行 agent。它们是 **AtomCode daemon 的瘦客户端**：

- `extensions/vscode` 是 VS Code 扩展 `atomcode-tools`，TypeScript 写成，React 19 webview。
- `extensions/jetbrains` 是 IntelliJ 平台插件 `com.atomcode.jetbrains`，主体用 Kotlin，Swing 输入区加 JCEF 消息视图。

扩展负责四件事：发现或拉起本机 daemon 进程（默认端口 `13456`）；从 `~/.atomcode/daemon-<port>.json` 读 Bearer token；通过 **HTTP REST + SSE**（`POST /chat`）和 daemon 通信；把编辑器上下文（选区、文件、诊断）、diff 和审批交互接进 IDE UI。

**两个扩展都不走 ACP**。ACP（Agent Client Protocol）由 CLI 另行提供，是 stdio 面（`atomcode acp`，`crates/atomcode-cli/src/acp/`），给 Zed 等支持 ACP 的编辑器用。

VS Code 扩展还单独提供一个 **IDE 语言服务桥**。它在 loopback 上开一个只读 HTTP 端点，让 agent 能借用编辑器的 hover、definition、references、diagnostics 等 LSP 能力。消费方是 Rust 侧的 `crates/atomcode-capabilities/src/codeintel/ide_bridge.rs`。

本文基于 atomcode `main`（workspace 版本 5.2.8），只读阅读以下源码：

- `extensions/vscode/src/**`、`extensions/vscode/webview-ui/**`、`extensions/vscode/package.json`、`extensions/vscode/scripts/bundle-daemon.js`
- `extensions/jetbrains/src/main/**`、`build.gradle.kts`、`gradle.properties`、`plugin.xml`
- 服务端：`crates/atomcode-daemon/src/lib.rs` 路由表、`auth_token.rs`、`daemon_token_file.rs`
- `integrations/browser-origin-scope`。它不是 IDE 扩展，但同属 `integrations`/外部集成范围，附在 §9。
- `docs/ide-language-bridge.md`、`extensions/jetbrains/docs/jetbrains.md`

---

## 1. 职责与定位

| 维度 | VS Code 扩展 | JetBrains 插件 |
|---|---|---|
| 包名 / ID | `atomcode-tools`（`package.json`），publisher 见清单 | `com.atomcode.jetbrains`（`plugin.xml`） |
| 版本 | 5.2.8，与 workspace 同步 | `pluginVersion=5.2.8`（`gradle.properties`） |
| 宿主最低版本 | `engines.vscode ^1.85.0` | `sinceBuild=243`（2024.3），`platformVersion=2024.3.6` |
| 语言 / 构建 | TypeScript + esbuild（webview），`tsc` 编译 host | Kotlin 2.2.21 + IntelliJ Platform Gradle Plugin 2.16.0，JDK 21 |
| 运行位置 | `extensionKind: ["workspace"]`，Remote/WSL/SSH 时运行在远端 | IDE JVM 内 |
| UI 技术 | WebviewView（侧边栏）+ WebviewPanel（编辑器 Tab），React 19 | Swing 输入区 + JCEF（`JBCefBrowser`）消息渲染；JCEF 是可选依赖 |
| 与 agent 通信 | daemon HTTP + SSE，Node `http` 模块 | daemon HTTP + SSE，`java.net.http` |
| daemon 进程管理 | 发现、加锁、拉起；**从不杀外部 daemon** | Supervisor 状态机；版本不匹配时 **`POST /shutdown` 后重启** |
| IDE 能力回馈给 agent | ✅ IDE Language Bridge（只读 LSP 查询） | ❌ 无 |
| 本地化 | `package.nls*.json` + `l10n/bundle.l10n.zh-cn.json` | `AtomCodeBundle(_zh).properties` |

两者共同的定位：**把 IDE 当作 daemon 的一个前端（client mode）**。会话、工具执行、审批策略、provider 配置都在 daemon 内的 `CodingRuntime` 里。IDE 只做展示、编辑器上下文采集和用户交互。这与 `AGENTS.md` 的架构事实一致：“CLI / TUI / daemon / background / ACP code → CodingRuntimeHandle → CodingRuntime → kernel Agent”，IDE 位于 daemon 之外。

---

## 2. 依赖图位置

```
┌──────────────────────┐   HTTP/SSE (Bearer, X-AtomCode-Client)  ┌───────────────────────────┐
│ VS Code extension    │ ──────────────────────────────────────▶ │ atomcode-daemon (axum)     │
│  - DaemonProcess     │      127.0.0.1:13456 (+fallback ports)  │  crates/atomcode-daemon    │
│  - AtomCodeClient    │                                          │  → CodingRuntime          │
│  - ChatViewProvider  │ ◀── token file ~/.atomcode/daemon-<p>.json (0600, daemon 唯一写者) │
│  - LanguageBridge ───┼──┐                                       └───────────┬───────────────┘
└──────────────────────┘  │ loopback HTTP (Bearer, 无 Origin)                 │ agent tools
                          │ <ATOMCODE_HOME>/ide-bridge/<windowId>.json        ▼
                          └──────────────────────────────────▶ atomcode-capabilities::codeintel::ide_bridge
┌──────────────────────┐   HTTP/SSE (同一 API)
│ JetBrains plugin     │ ──────────────────────────────────────▶ 同一 daemon（--client jetbrains）
│  - DaemonSupervisor  │
│  - DaemonClient/SSE  │
└──────────────────────┘

ACP（独立面）: Zed 等 ──stdio JSON-RPC──▶ atomcode acp（crates/atomcode-cli/src/acp/）
```

- **构建期依赖**：VS Code 扩展打包时，可通过 `scripts/bundle-daemon.js` 把 `atomcode-daemon` 二进制塞进 `resources/bin/<plat>/`。二进制来自 `scripts/release-daemon.sh` 产物或 `ATOMCODE_DAEMON_<PLAT>` 环境变量。JetBrains 插件同样支持捆绑或探测二进制。
- **运行期依赖**：只依赖 daemon HTTP API 的形状。两个扩展的 `types.ts` 和 `AtomCodeDaemonTypes.kt` 各自手写一份 DTO，**没有代码生成**，也没有共享 schema 包。daemon 侧的 SSE 事件类型就是隐式契约。
- **被谁依赖**：没有其他模块依赖它们。Rust 侧只有 `ide_bridge.rs` 读 VS Code 写出的连接文件。

---

## 3. VS Code 扩展：目录/模块地图

`extensions/vscode/src`，共 5724 行：

| 文件 | 行数 | 职责 |
|---|---:|---|
| `extension.ts` | 220 | `activate`：注册 WebviewViewProvider（`atomcode.chatView`）、`atomcode-original` 内容提供者（diff 左侧原文）、CodeActionsProvider（`*`）、全部 `atomcode.*` 命令和 WebviewPanelSerializer（`atomcode.chatTab`），并启动 Language Bridge。`deactivate`（:214）**不关闭共享 daemon** |
| `chat/provider.ts` | 3217 | `ChatViewProvider`：host↔webview 消息分发的核心，`switch` 有约 55 个 `case`。负责会话生命周期、SSE 回调到 webview 消息的转换、审批回传、apply code / diff、文件搜索、provider/auth/codingplan 设置 |
| `chat/modeState.ts` | 45 | 审批模式（build/plan/auto 等）在 webview 与 daemon 之间的同步状态 |
| `chat/quickActions.ts` | 42 | Explain/Fix/Optimize 的 prompt 模板 |
| `chat/filePosition.ts` | 41 | 解析 `path:line:col` 链接并在编辑器中打开 |
| `chat/session.ts` | 10 | 会话 id 小工具 |
| `daemon/client.ts` | 706 | `AtomCodeClient`：REST 封装、token 读取与 401 重试、SSE 流解析、终态保护 |
| `daemon/process.ts` | 296 | `DaemonProcess`：查找二进制、`ensureRunning`、spawn（detached）、身份验证 |
| `daemon/connection.ts` | 99 | 端口序列 `daemonPorts()`、启动锁 `acquireLaunchLock`、`findCompatibleDaemon` |
| `daemon/identity.ts` | 22 | `daemonIdentityMatches`：对比 `binary_hash` 和 `version` |
| `daemon/env.ts` | 57 | `normalizeDaemonEnvForUtf8Locale`：补全 UTF-8 locale 环境，避免 daemon 子进程乱码 |
| `daemon/types.ts` | 340 | 所有 REST/SSE DTO，含 `ChatRequest`、`ChatEvent` 联合、`ChatStopReason` |
| `editor/context.ts` | 54 | 采集当前文件、选区、语言、相对路径 |
| `editor/diff.ts` | 36 | `atomcode-original:` scheme 提供原文，用 `vscode.diff` 展示改动 |
| `editor/actions.ts` | 32 | `AtomCodeActionProvider`：灯泡菜单里的 Explain/Fix/Optimize |
| `config.ts` | 32 | 读取 `atomcode.*` 设置 |
| `status.ts` | 31 | 状态栏项 |
| `auth/status.ts` | 10 | 登录状态 DTO |
| `paths.ts` | 8 | `ATOMCODE_HOME` 或 `~/.atomcode` 解析 |
| `languageBridge/server.ts` | 148 | loopback HTTP 服务器：鉴权、限流、超时 |
| `languageBridge/query.ts` | 100 | 查询请求校验和结果整形（每项最多 200 条） |
| `languageBridge/vscode.ts` | 164 | 把查询映射到 `vscode.executeHoverProvider` 等命令；注册 enable/disable/status/copy binding 命令；写连接文件 |
| `languageBridge/environment.ts` | 14 | 窗口 id、IDE 名等环境信息 |

`extensions/vscode/webview-ui/src` 是 webview 端的 React 应用，主要文件：

| 文件 | 行数 | 职责 |
|---|---:|---|
| `state/reducer.ts` | 1283 | 聊天状态 reducer。消息由 block 组成：`text` / `tool` / `artifact` / `permission` / `status` |
| `state/ChatProvider.tsx` | 519 | React context，承接 host 消息（`window.addEventListener('message')`）并 dispatch |
| `state/types.ts` | 334 | 前端状态类型 |
| `state/todo.ts` | 140 | Todo 面板状态 |
| `components/InputArea.tsx` | 684 | 输入框，支持 `@` 提及、`/` 命令、图片粘贴、Ctrl+Enter 配置 |
| `components/SessionList.tsx` | 288 | 历史会话列表、搜索、重命名、删除 |
| `components/streamingMarkdown.ts` | 264 | 增量 Markdown 渲染（marked + DOMPurify + highlight.js） |
| `components/artifactRendering.ts` / `codeBlockRendering.ts` | 268 / 239 | artifact 和代码块渲染（Apply/Copy 按钮） |
| `components/PermissionRequest.tsx` | 135 | 审批卡片 |
| `components/DiffView.tsx` / `ToolCall.tsx` / `TodoPanel.tsx` | ~100 | 工具调用、diff、Todo 展示 |
| `components/ModelSelector.tsx` / `ModeSelector.tsx` / `ProviderSettings.tsx` | ~100 | 模型、模式、provider 设置 |
| `components/vscodeFileLinks.ts` | 115 | 把消息中的路径转换成可点击链接（回传 `openFile`） |
| `i18n.tsx` | 421 | webview 文案中英文 |
| `utils/search.ts` / `atMention.ts` / `chatFontSize.ts` | — | 搜索、提及、字号 |

测试在 `webview-ui/test/` 下，共 26 个文件，用 `npm run test:webview` 运行（`webview-ui/test/run-tests.js`）。代表性用例：

- `daemon-connection`：端口序列与启动锁
- `daemon-identity`：hash 和版本比对
- `daemon-client-token-retry`：401 后重读 token 只重试一次
- `language-bridge-lifecycle`：桥的启停与连接文件
- `provider-queue-regression`：消息队列回归

---

## 4. VS Code 扩展：清单（`package.json`）

### 4.1 命令、视图、快捷键

| 命令 ID | 说明 | 默认快捷键 |
|---|---|---|
| `atomcode.openSidebar` | 打开侧边栏聊天 | — |
| `atomcode.openTab` | 在编辑器区打开聊天 Tab | Ctrl/Cmd+Shift+Escape |
| `atomcode.openPreferredLocation` | 按 `atomcode.preferredLocation` 打开 | — |
| `atomcode.focusInput` | 聚焦输入框 | Ctrl/Cmd+Escape |
| `atomcode.newConversation` | 新对话 | Ctrl/Cmd+Shift+Alt+N |
| `atomcode.explain` / `fix` / `optimize` | 对选区发起快捷动作（也在灯泡菜单） | explain：Ctrl/Cmd+Shift+Alt+E |
| `atomcode.addToChat` | 把选区加入聊天上下文 | — |
| `atomcode.stop` | 停止生成 | — |
| `atomcode.enableLanguageBridge` / `disableLanguageBridge` | 启停 IDE 语言桥 | — |
| `atomcode.languageBridgeStatus` | 查看桥状态 | — |
| `atomcode.copyLanguageBridgeBinding` | 复制连接绑定（给 CLI `[lsp] ide_connection_file` 用） | — |
| `atomcode.openSessionInTab`（内部） | 把某会话在新 Tab 打开（`sessionId, projectHash`） | — |

视图：activity bar 中的 `atomcode` 容器，内含 webview view `atomcode.chatView`。Tab 页由 `registerWebviewPanelSerializer('atomcode.chatTab')` 在 VS Code 重启后恢复。

激活事件是 `onStartupFinished`，即 IDE 启动完成后就激活，不等用户打开视图。

### 4.2 设置项

| 键 | 默认 | 说明 |
|---|---|---|
| `atomcode.daemon.port` | `13456` | 首选端口，与 `atomcode_config::distribution::DAEMON_PORT` 一致 |
| `atomcode.daemon.autoStart` | `true` | 找不到兼容 daemon 时自动拉起 |
| `atomcode.daemon.binaryPath` | `""` | 自定义二进制。basename 含 “daemon” 时当独立 daemon 运行，否则追加 `daemon` 子命令；设置后**跳过身份校验** |
| `atomcode.preferredLocation` | `sidebar` | 或 `panel` |
| `atomcode.chat.fontFamily` | `""` | 聊天字体 |
| `atomcode.autoSave` | `true` | 发送前自动保存脏文件，让 agent 读到磁盘上的最新内容 |
| `atomcode.sendWithCtrlEnter` | `false` | 改为 Ctrl+Enter 发送 |
| `atomcode.fontSize` | `13` | 范围 9–40 |
| `atomcode.showInlineHints` | `true` | 内联提示 |

### 4.3 构建脚本

| 脚本 | 作用 |
|---|---|
| `compile` | `tsc` 编译 host，再用 `node webview-ui/esbuild.js` 打包 webview |
| `bundle:daemon` / `bundle:daemon:required` | 运行 `scripts/bundle-daemon.js`。`:required` 在缺某平台二进制时失败 |
| `package` / `package:local` | `vsce package` |
| `lint` | eslint |
| `test:webview` | webview 与 host 单元测试 |

`scripts/bundle-daemon.js` 的平台映射如下：

- `darwin-arm64` → `aarch64-apple-darwin`
- `darwin-x64` → `x86_64-apple-darwin`
- `linux-x64` → `x86_64-unknown-linux-gnu`
- `linux-arm64` → `aarch64-unknown-linux-gnu`
- `win32-x64` → `x86_64-pc-windows-msvc`

输出 `resources/bin/<plat>/atomcode-daemon[.exe]` 和 `daemon-version.txt`。每个平台都可用 `ATOMCODE_DAEMON_<PLAT>` 环境变量覆盖来源路径。

> 待确认：bundle 脚本使用 linux **gnu** 三元组，而 `scripts/release-daemon.sh` 与 CI 主产物用 **musl**。实际打 VSIX 时用哪种产物，取决于发布者的环境变量。

---

## 5. VS Code：daemon 发现、拉起与身份

### 5.1 二进制查找顺序（`daemon/process.ts` `findBinary`）

1. 用户配置的 `atomcode.daemon.binaryPath`。
2. 扩展捆绑的 `resources/bin/<plat>/atomcode-daemon`。
3. `which atomcode`（Windows 用 `where`），找到后以 `atomcode daemon` 运行。
4. 常见安装位置：`~/.atomcode/bin/atomcode`、`~/.cargo/bin/atomcode`、`/usr/local/bin/atomcode`。
5. 同样三个位置下的独立 `atomcode-daemon`。
6. 开发兜底：工作区 `target/{release,debug}/atomcode-daemon`，会弹警告。

spawn 参数为 `--port <p> --client vscode`。子进程以 `detached: true, stdio: 'ignore'` 启动，cwd 为第一个 workspace folder，环境经 `normalizeDaemonEnvForUtf8Locale` 处理。

daemon 侧 `Daemon` 子命令（`crates/atomcode-cli/src/main.rs` 约 :848）的参数：

- `port`：默认 13456
- `client`：客户端类型，用于 activity 统计和 client mode
- `idle_timeout`：默认 1800 秒，环境变量 `ATOMCODE_DAEMON_IDLE_TIMEOUT`，0 表示禁用
- `no_auth`

### 5.2 端口序列与启动锁（`daemon/connection.ts`）

```
daemonPorts(preferred, identity) =
    [ currentPort, preferred,
      8 × hashPort(sha256(`${preferred}:${identity}`) 派生序列, 范围 20000–35000) ]

acquireLaunchLock(port):
    lockPort = 40000 + port % 20000
    net.createServer().listen({host:'127.0.0.1', port: lockPort, exclusive:true})
    // 绑定成功 = 拿到跨进程互斥锁；进程退出自动释放
```

`findCompatibleDaemon` 的流程：

```mermaid
sequenceDiagram
  participant Ext as VS Code 窗口
  participant P as 候选端口(10 个)
  participant D as daemon
  Ext->>P: 并发 GET /health (1s 超时)
  alt 某端口 identity 匹配 (binary_hash + version)
    P-->>Ext: 复用该端口
  else 没有匹配
    Ext->>Ext: acquireLaunchLock(port)
    Ext->>P: 加锁后再次探测 (防竞态)
    Ext->>P: 选第一个未被占用的端口
    Ext->>D: spawn --port p --client vscode (detached)
    Ext->>D: 轮询 /health 直至 identity 匹配
  end
```

关键不变量：

- **从不 kill 外部进程**。端口被别的进程（包括旧版本 daemon）占用时，换到序列里的下一个端口。只有自己 spawn 的子进程，在启动失败时才会被 SIGTERM。
- **多窗口共享**：同一身份的 daemon 被所有 VS Code 窗口复用。扩展 `deactivate` 时不关 daemon，由 daemon 的 idle watchdog（默认 30 分钟）回收。
- **身份**由 `identity.ts` 定义。`binary_hash` 是捆绑二进制的 sha256，`version` 读自 `daemon-version.txt`，与 `/health` 返回值比对。用户配置了 `binaryPath` 时跳过比对。

### 5.3 鉴权

- daemon 启动时写 `<ATOMCODE_HOME|~/.atomcode>/daemon-<port>.json`，内容 `{ "token": "…" }`，权限 0600，daemon 是唯一写者（`crates/atomcode-daemon/src/daemon_token_file.rs`）。
- 扩展读这个文件（`client.ts` :36-48）。每个请求带 `Authorization: Bearer <token>` 和 `X-AtomCode-Client: vscode`。
- 收到 401 时清掉缓存 token，重读文件后**只重试一次**（`client.ts` :150-178）。这覆盖了 daemon 重启后 token 变化的情况。
- 请求报 “Daemon not running” 时重启 daemon 再重试，**仅限 GET**（幂等）。POST 不自动重放，避免重复副作用。
- REST 超时 30 秒，`/health` 1 秒。

服务端 `auth_token::require_webui_token` 中间件接受 Bearer 头，或端口作用域的 HttpOnly cookie `atomcode_webui`（WebUI 用）。只有 `--no-auth` 或 relay 路径会跳过校验。

---

## 6. 通信协议：daemon REST + SSE

### 6.1 IDE 使用的 REST 端点

| 类别 | 端点 |
|---|---|
| 生命周期 | `GET /health`（公开）、`POST /shutdown` |
| 项目 / 目录 | `GET /project`、`POST /cd` |
| 模型 / 模式 | `GET /models`、`POST /live/reasoning_effort`、`GET/POST /approval_mode` |
| 审批 | `POST /chat/permission` |
| 技能 | `GET /skills` |
| 配置 | `GET /config`、`POST /config/reload` |
| Provider | `GET/POST /providers`、`DELETE /providers/:name`、`POST /providers/:name/default`、`POST /providers/:name/thinking` |
| 登录 | `GET /auth/status`、`POST /auth/login/start`、`GET /auth/login/:id/poll`、`DELETE /auth/login/:id`、`POST /auth/logout` |
| CodingPlan | `POST /codingplan/setup` |
| 会话 | `GET /sessions`、`/projects/:hash/sessions`、`/sessions/by-working-dir`、`/sessions/resolve/:id`、`/projects/:h/sessions/:id`、`POST /sessions`、`/sessions/:id/messages`、`PATCH` 重命名、`DELETE`、`/sessions/search` |
| 聊天 | `POST /chat`（SSE）、`POST /chat/stop`、`GET /chat/active` |

daemon 的完整路由表还包括 `/live*`、`/workbench*`、`/schedules*`、`/tunnel*` 等，主要供 WebUI 使用，详见 [61-webui.md](61-webui.md)。IDE 扩展基本只用旧版的 `/chat` 一次性流，没有用 `/live` 长连接。这是 IDE 与 WebUI 的重要差别。

### 6.2 `POST /chat` 请求

```ts
// extensions/vscode/src/daemon/types.ts
interface ChatRequest {
  message: string;
  working_dir?: string;
  provider?: string;
  session_id?: string;
  images?: { media_type: string; data: string /* base64 */ }[];
  approval_mode?: string;
}
```

daemon 侧对 `/chat` 设了单独的 body 上限 `CHAT_REQUEST_BODY_LIMIT_BYTES`，因为图片走 base64。

### 6.3 SSE 事件

SSE 帧格式：以 `data: ` 开头的行是 JSON 事件，以 `:` 开头的行是心跳注释。事件类型（`ChatEvent.type`）：

| 类型 | 关键字段 | 说明 |
|---|---|---|
| `runtime_info` | 模型、provider 等 | 回合开始时的运行时信息 |
| `mode` | 当前审批模式 | |
| `text` | `content` | 增量正文 |
| `reasoning`（JetBrains 解析） | | 思考内容 |
| `tool_batch` | 批次 | 一批并行工具调用 |
| `tool_start` / `tool_progress` / `tool_result` | `call_id`、`name`、`arguments`、`output`、`is_error` | 工具生命周期 |
| `permission_request` | `session_id`、`tool_name`、`reason`、`call_id`、`approval_id`、`arguments` | 需要用户审批，回复走 `POST /chat/permission` |
| `tokens` | 用量 | |
| `artifact_start` / `artifact_content` / `artifact_end` | | 代码片段和文件产物 |
| `warning` / `persistence_warning` | | 一般警告 / 会话持久化失败警告 |
| `rate_limited` | 重试时间 | |
| `done` | `tokens`、`tool_calls`、`session_id`、`stop_reason`、`message` | **终态** |
| `stopped` | | **终态**（用户停止） |
| `error` | `message` | **终态** |

`ChatStopReason` 的取值：`stopped`、`max_rounds`、`max_continuations`、`repeat_loop`、`tool_loop_detected`、`provider_error`、`timeout`、`cancelled`、`prompt_rejected`、`rate_limited`。

客户端在终态上有三条保护（`client.ts` :470-700）：

- `terminalSeen` 标志保证 `onDone` / `onError` / `onStopped` **只回调一次**。
- 流结束但没收到终态事件时，合成错误 “Stream ended before a terminal event”。没有终态的流不会被当作成功。
- 连接被拒（`ECONNREFUSED`）时自动重启 daemon 并重发流。这发生在请求未被接受之前，所以不会重复执行。

这正好对应 ADR 0021 的“每个被接受的回合恰好一个终结事件”。

### 6.4 webview ↔ extension host 消息

webview → host（`WebviewMessage.type`）：

- 聊天控制：`send`、`stop`、`permissionResponse`、`ready`
- 编辑器交互：`applyCode`、`copyCode`、`openFile`、`attachFile`、`pickContextFile`、`pickPathForInsert`、`searchWorkspaceFiles`、`searchWorkspacePaths`
- 会话：`loadSession`、`deleteSession(s)`、`renameSession`、`searchSessions`、`newConversation`、`openSessionInTab`
- 模型 / 模式：`selectModel`、`selectApprovalMode`、`selectReasoningEffort`
- Provider：`providerCreate` / `providerDelete` / `providerPatchThinking` / `providerSetDefault`
- 登录：`authLoginStart` / `authLoginCancel`、`codingPlanSetup`、`refreshSetupState`
- 其他：`getSkills`、`slashCommand`、`quickAction`、`popout`、`openSidebar`、`openSettings`

host → webview（`ExtensionMessage`）主要有：

- 初始化：`init`
- SSE 事件的一一映射：`text`、`toolStart`、`toolProgress`、`toolResult`、`permissionRequest`、`artifact*`、`tokens`、`done`、`error`、`stopped`
- 列表数据：会话列表、模型列表、skills
- 设置状态：provider、auth
- 字号同步：`chromeFontSize`

`provider.ts` 是集中翻译层：daemon 的 snake_case 事件在这里翻译成 webview 的 camelCase 消息。

---

## 7. VS Code：IDE Language Bridge（只读 LSP 通道）

设计文档是 `docs/ide-language-bridge.md`，实现位于 `src/languageBridge/*`。目的是让在终端里运行的 agent（TUI/CLI/daemon 都可以）借用 VS Code 已加载的语言服务，而不必再起一套 LSP。

### 7.1 服务端（`server.ts`）

| 项 | 值 |
|---|---|
| 监听 | `127.0.0.1:<随机端口>` |
| 鉴权 | 32 字节 hex Bearer token，用 `crypto.timingSafeEqual` 比较 |
| 防浏览器攻击 | **带 `Origin` 头的请求一律拒绝**，防 DNS rebinding 或网页跨站调用 |
| 端点 | `POST /status`、`POST /query` |
| 并发 | 最多 4 个查询同时进行 |
| 请求体 | ≤16 KiB；响应 ≤1 MiB |
| 超时 | `timeout_secs` 默认 20，范围 1–120；`headersTimeout` 5s，`requestTimeout` 10s |

### 7.2 查询操作（`query.ts` / `vscode.ts`）

| op | VS Code API |
|---|---|
| `hover` | `vscode.executeHoverProvider` |
| `definition` | `vscode.executeDefinitionProvider` |
| `references` | `vscode.executeReferenceProvider` |
| `diagnostics` | `vscode.languages.getDiagnostics`，结果标记 `editor_snapshot_unverified` |
| `document_symbols` | `vscode.executeDocumentSymbolProvider` |
| `inspect` | 组合 hover、definition 和 references |

每种操作最多返回 200 项。查询失败时返回结构化状态，不返回空成功。状态枚举有：

- `not_enabled`、`disconnected`、`wrong_workspace`、`window_unavailable`
- `invalid_binding`、`ambiguous_window`、`stale_document`
- `timeout`、`provider_error`、`empty`

### 7.3 连接文件（发现协议 v1）

路径是 `<ATOMCODE_HOME>/ide-bridge/<windowId>.json`。文件以 `wx` 模式创建（不覆盖已有文件），权限 0600。目录要求 0700，且不能是符号链接。

```json
{
  "protocol_version": 1,
  "window_id": "…",
  "ide": "vscode",
  "endpoint": "http://127.0.0.1:<port>",
  "token": "<64 hex>",
  "workspace_roots": ["/abs/path", "..."]
}
```

Rust 消费方 `crates/atomcode-capabilities/src/codeintel/ide_bridge.rs` 的行为：

- 配置项：`[lsp] ide_discovery_dir` / `ide_connection_file`，定义在 `atomcode-config/src/config/mod.rs` 和 `atomcode-coding/src/config.rs`。
- 自动发现：扫描目录，最多 32 个 JSON 绑定、128 个目录项，最多 8 个并发探测，每个探测 ≤800ms。
- 用 `workspace_roots` 匹配当前工作目录。多个窗口都匹配时报 `ambiguous_window`，不会猜一个。
- 诊断结果打上 `editor_snapshot_unverified` 标签。这表示编辑器缓冲区可能和磁盘不一致，模型不能把它当作编译结果。

### 7.4 安全取舍

- 只读，不执行编辑器命令，没有写操作。
- token 只出现在 0600 文件和 Bearer 头里。`copyLanguageBridgeBinding` 给用户显式复制绑定，用于手工配置 `ide_connection_file`。
- 默认关闭，需要命令 `enableLanguageBridge` 开启（以 `vscode.ts` 实现为准）。

---

## 8. JetBrains 插件

### 8.1 模块地图

`extensions/jetbrains/src/main`，约 1.1 万行：

| 文件 | 行数 | 职责 |
|---|---:|---|
| `ui/AtomCodeChatPanel.kt` | 2270 | 主聊天面板，组合 Header、消息视图、InputPanel、PromptQueue。处理流事件、审批、会话切换 |
| `services/AtomCodeProjectService.kt` | 915 | 项目级服务：持有 client、当前会话、编辑器上下文；发送消息并驱动 SSE |
| `ui/message/JBCefMessageView.kt` | 885 | JCEF 消息渲染，注入 `marked` / `purify` / `highlight` 的 min.js（`resources/markdown`） |
| `ui/input/InputPanel.kt` | 885 | 原生 Swing 输入框：`@` 上下文、`/` 命令、Ctrl+Enter |
| `daemon/AtomCodeDaemonClient.kt` | 568 | `java.net.http` 客户端，端点与 VS Code 相同 |
| `ui/input/SlashCommandPopup.kt` / `SlashCommands.kt` | 484 / 83 | 斜杠命令弹窗 |
| `services/AtomCodeDaemonSupervisor.kt` | 476 | 应用级 Supervisor，负责 `ensureReady` 和 `acceptOrRestart`（:186） |
| `ui/input/ModelPickerPopup.kt` / `EffortChoices.kt` | 430 / 40 | 模型和推理强度选择 |
| `ui/StreamEventHandler.kt` | 373 | 把 `ChatEvent` 映射为 UI 更新 |
| `daemon/AtomCodeDaemonProcess.kt` | 325 | 拉起进程（:109-135 构造命令行） |
| `daemon/AtomCodeDaemonTypes.kt` | 295 | DTO |
| `ui/AtomCodeToolWindow.kt` / `…Factory.kt` | 241 / 88 | 右侧 Tool Window |
| `ui/input/ContextChipsPanel.kt` / `PromptQueuePanel.kt` | 205 / 114 | 上下文 chip、待发送队列 |
| `services/AtomCodeLoginCoordinator.kt` | 184 | 登录流程（start → poll → cancel） |
| `daemon/SseParser.kt` | 167 | SSE 解析，输出 `ChatEvent` 密封类 |
| `settings/AtomCodeConfigurable.kt` / `AtomCodeSettingsState.kt` | 140 / 59 | 设置页和持久化（`atomcode.xml`） |
| `daemon/DaemonSupervisorReducer.kt` / `State.kt` / `Store.kt` | 130 / 32 / 29 | 纯函数状态机 |
| `actions/*.kt` | ~20 each | 各个 Action 与 Intention |
| `security/AtomCodeSecurity.kt` | 77 | `AtomCodeTokenFactory`、`SensitivePathClassifier`（`PathSensitivity`）、`SecretRedactor` |
| `ide/DiffService.kt` / `EditorContext.kt` / `ClipboardService.kt` | 30 / 46 / 11 | 用 IntelliJ `SimpleDiffRequest` 显示 diff；采集上下文 |
| `files/FileChangeService.kt` | 86 | 文件变更后刷新 VFS |
| `session/SessionWorkspace.kt` / `persistence/AtomCodeProjectWorkspaceModels.kt` | 80 / 103 | 项目工作区状态（打开的会话 Tab 等） |
| `java/.../JBCefMessageBridge.java` / `JBCefQueryHandlers.java` | 79 / 58 | JS↔Kotlin 桥：注入 `window.atomcodeHost`，`js:ready` 握手 |
| `daemon/DaemonTokenFile.kt` | 33 | 读 `daemon-<port>.json` |

### 8.2 `plugin.xml` 注册

- Tool Window `AtomCode`（右侧，`AtomCodeToolWindowFactory`）
- Configurable `atomcode.settings`
- 状态栏 widget `AtomCodeStatus`
- 4 个 Intention：Explain / Fix / Optimize / AddContext（`AtomCodeSelectionIntentions.kt`）
- 项目服务：`AtomCodeProjectService`、`SessionWorkspace`、`AtomCodeProjectWorkspaceState`
- 应用服务：`AtomCodeSettingsState`、`AtomCodeDaemonSupervisor`、`AtomCodeLoginCoordinator`
- `postStartupActivity`：`AtomCodeStartupActivity`
- 可选依赖 JCEF：`META-INF/atomcode-jcef.xml`。没有 JCEF 时插件仍可加载，回退方式待确认。

Actions（前缀 `atomcode.`）：`openChat`、`openWelcome`、`openChatInNewTab`、`focusInput`、`newConversation`、`stopGeneration`、`openChanges`、`openSettings`、`explainSelection`、`fixSelection`、`optimizeSelection`、`addContext`。

快捷键：Ctrl+Alt+Shift+I（聚焦输入）、Ctrl+Alt+Shift+N（新对话）、Ctrl+Alt+Shift+E（解释）。

### 8.3 设置（`AtomCodeSettingsState`）

| 字段 | 默认 |
|---|---|
| `daemonBinaryPath` | `""` |
| `host` / `port` | `127.0.0.1` / `13456` |
| `autoStart` | `true` |
| `requestTimeoutMs` | `30000` |
| `autoSaveBeforeRead` | `true` |
| `contextLevel` | `Minimal`（可选 `CurrentFile`、`ProjectContext`） |
| `allowSelectedTextContext` | `true` |
| `sendRelativePathWithSelection` | `true` |
| `sendWithCtrlEnter` | `false` |
| `chatFontSize` | `13` |
| `welcomePageShown` | `false` |

`contextLevel` 是 JetBrains 独有的隐私分级。默认 `Minimal` 只发用户显式给出的内容；`PRIVACY.md` 对此有说明。

### 8.4 Daemon Supervisor 状态机

```kotlin
// daemon/DaemonSupervisorState.kt
enum class DaemonSupervisorState { Idle, Probing, Starting, Ready, Degraded, Restarting, PortConflict, Failed }
enum class DaemonOwnership { Unknown, External, PluginOwned }
// RetryPolicy: 1s, 2s, 5s, 10s, 30s
fun reduceDaemonSupervisor(state, event): Transition   // 纯函数，可单测
```

```
Idle ─ensureReady→ Probing ─/health ok & identity 匹配→ Ready (External)
                      │
                      ├─无监听→ Starting ─spawn→ Ready (PluginOwned)
                      │
                      ├─identity 不匹配（版本/hash）→ Restarting
                      │       └─ POST /shutdown → 等端口释放 → Starting
                      │
                      └─端口被非 atomcode 服务占用→ PortConflict (PortUsedByNonAtomCode)
Ready ─请求失败→ Degraded ─RetryPolicy 退避→ Probing …
多次失败 → Failed（UI 提示）
```

与 VS Code 的关键差异：

- **JetBrains 会主动关闭版本不匹配的 daemon**（`acceptOrRestart`，`AtomCodeDaemonSupervisor.kt:186`）。VS Code 从不这样做，而是换端口。同一台机器上同时开两个 IDE、且各自捆绑了不同版本时，两者可能互相影响：JetBrains 会关掉 VS Code 正在用的 13456 daemon。VS Code 的 identity 回退端口策略可以缓解这一点。
- 命令行（`AtomCodeDaemonProcess.kt` :109-135）是 `<bin> [daemon] --port <p> --client jetbrains`。**Windows 上额外加 `--idle-timeout 0`**，因为 idle 退出后重启会闪一个控制台窗口。其他平台保留 30 分钟 idle watchdog，作为孤儿进程清理手段。
- stdout 丢弃，stderr 用 pipe 收集，用于诊断。

### 8.5 SSE 解析（`SseParser.kt`）

输出 `sealed class ChatEvent`，子类有：

- 运行信息与正文：`RuntimeInfo`、`Text`、`Reasoning`
- 工具：`ToolBatch`、`ToolStart`、`ToolOutput`、`ToolProgress`、`ToolResult`
- 产物与交互：`Artifact*`、`PermissionRequest`、`Tokens`
- 警告：`Warning`、`PersistenceWarning`
- 终态：`Done`、`Stopped`、`Error`
- 兜底：`Unknown`

未知类型进入 `Unknown`，不会抛错，保证向前兼容。`PermissionCorrelationTest` 检查审批回复与 `approval_id` 和 `call_id` 的对应关系。

### 8.6 安全组件（`AtomCodeSecurity.kt`）

- `SensitivePathClassifier`：判断 `.env`、`~/.ssh` 等敏感路径。命中时，“加入上下文”需要额外确认或被拒，具体策略以实现为准。
- `SecretRedactor`：在日志和诊断输出中把疑似密钥打码。
- `AtomCodeTokenFactory`：生成 JCEF 桥的一次性 token，用于验证 `window.atomcodeHost` 回调来源（待确认）。

### 8.7 测试

`src/test/kotlin` 下约 35 个文件，代表性测试：

- `AtomCodeDaemonSupervisorTest`：reducer 转移表
- `SseParserTest`：各种事件和异常帧
- `PermissionCorrelationTest`
- `SensitivePathClassifierTest`、`SecretRedactorTest`
- `PluginDescriptorCompatibilityTest`：plugin.xml 与 sinceBuild 兼容
- `DaemonTokenFileTest`

---

## 9. 附：`integrations/browser-origin-scope`

它**不是浏览器扩展**，而是一个 Node 实现的 **MCP stdio 包装器**：

- 包装固定版本的 `@playwright/mcp` 0.0.85 和 `playwright-core` 1.66.0-alpha，要求 Node 20+ 和本机 Chrome。
- 能力名 `atomcode/browser-origin-scope`，通过 `atomcode browser enable` 启用。
- 策略来自环境变量 `ATOMCODE_BROWSER_ORIGIN_POLICY`：只允许**精确的 http(s) origin**，不支持通配。

| 文件 | 职责 |
|---|---|
| `backend.cjs` | 启动受控的 Playwright MCP 后端 |
| `policy.cjs` | loopback 代理：按 origin 放行或拒绝 HTTP、CONNECT 和 WebSocket，同时拦截工具调用参数 |
| `transfers.cjs` / `upload-store.cjs` | 上传和传输控制 |
| `cookies.cjs` / `partition-cookies.cjs` | 按 origin 分区 cookie |
| `characterize-*.cjs` / `verify-*.cjs` | 特性刻画与真 Chrome 验证脚本 |
| `*.test.cjs` | 单元测试（ADR 0032-origin-downloads 记录为 13 个 Node 测试） |

行为要点：

- 每次使用全新的自有浏览器 context。
- 禁用 Service Worker，`acceptDownloads=false`。
- HTTP 附件响应被拒绝。
- README 明确说明它**不是 OS 级网络沙箱**，完整的逐 origin 传输矩阵也尚未完成。

ADR `0032-origin-downloads-remain-backend-owned.md` 记录了一个被否决的方案：只靠下载事件取消来实现下载权限。实测发现已完成的下载可能已经落盘，这条路因此被否决，生产版本保持 v1 不变。

---

## 10. ACP 与 IDE 的关系

| | daemon HTTP/SSE（IDE 用） | ACP（`atomcode acp`） |
|---|---|---|
| 传输 | TCP loopback，Bearer | stdio JSON-RPC |
| 进程模型 | 一个共享常驻 daemon，多窗口复用 | 编辑器为每个连接拉起一个子进程 |
| 实现 | `crates/atomcode-daemon` | `crates/atomcode-cli/src/acp/`：`mod.rs`（`serve_stdio` / `serve_over` / `build_v1_agent`）、`dispatch.rs`、`sessions.rs`、`turn.rs`、`permission.rs`（fail-closed）、`elicitation.rs`、`options.rs`、`commands.rs`、`v2.rs`、`engine.rs` |
| 依赖 | axum 等 | `agent-client-protocol = "=2.0.0"`（workspace 精确版本锁定） |
| 测试 | 扩展单测、daemon 测试 | `tests/acp_end_to_end.rs`、`tests/acp_initialize.rs`、`scripts/acp_smoke.py` |
| 版本演进 | — | v5.0.9 实现 ACP v2：会话与恢复、elicitation 表单、MCP、v2 HTTP MCP（CHANGELOG） |

ADR 0022 提到 ACP 的 `session/load` 历史重放就是“会话事实流的投影”（`cli/src/acp/sessions.rs:100`）。IDE 扩展没有改用 ACP，**原因待确认**。可能的原因有：

- 共享 daemon 可以让多窗口、WebUI、手机 App 看到同一个会话列表。
- 扩展早于 ACP 出现，切换成本较高。

---

## 11. 错误与失败语义

| 场景 | VS Code | JetBrains |
|---|---|---|
| daemon 未运行 | GET 请求自动 `ensureRunning` 后重试一次；POST 直接报错 | Supervisor 进入 `Degraded`，按退避重试 |
| token 失效（401） | 清缓存、重读文件、重试一次 | 重读 `DaemonTokenFile`（以实现为准） |
| 版本不匹配 | 换回退端口，起自己的 daemon | `POST /shutdown` 旧 daemon 后重启 |
| 端口被其他服务占用 | 换回退端口 | `PortConflict`，提示用户 |
| 流中断、无终态 | 合成错误 “Stream ended before a terminal event” | `Error` 事件 |
| 审批未回复时取消 | daemon 端 fail-closed（`AGENTS.md`：pending approval 在 cancel/reload/switch/shutdown 时 fail-closed） | 同左 |
| 会话持久化失败 | `persistence_warning` 提示 | `PersistenceWarning` |

---

## 12. 设计要点与陷阱

1. **IDE 不持有 agent 状态**：所有状态都在 daemon。扩展崩溃或重载不丢会话，用 `GET /chat/active` 重新附着。代价是 daemon 必须足够稳，而且 IDE 与 daemon 的版本兼容成为主要问题，因此有 identity 校验。
2. **共享 daemon 与版本漂移**：VS Code 用“hash 派生的回退端口”加“绝不杀他人”的方式应对多版本共存；JetBrains 则直接替换。两种策略同时存在时可能冲突，见 §8.4。OpenTMD 设计时应**只选一种**并写进协议。
3. **启动锁用端口 bind 而不是文件锁**：`40000 + port%20000` 的 exclusive bind 跨平台可用（含 Windows），进程死亡后自动释放，没有残留锁文件。
4. **token 文件由 daemon 独占写入**：客户端只读。这避免了多客户端争写，也让 token 轮换对客户端透明，401 后重读即可。
5. **POST 不自动重放**：只有 GET 和连接被拒时重试，避免重复提交消息或审批。
6. **终态唯一**：`terminalSeen` 和合成错误保证 UI 一定会离开 loading 状态，且只离开一次。
7. **Windows 特例**：`--idle-timeout 0` 避免控制台闪窗；`normalizeDaemonEnvForUtf8Locale` 避免中文路径乱码。CI 有专门的 `windows-path-encoding` job，见 [development](development.md)。
8. **语言桥的安全模型**：随机端口、随机 token、拒绝 `Origin` 头、0600/0700、拒绝 symlink、`wx` 创建，加上并发、体积和时间上限，是一个可复用的“本机能力暴露”模板。
9. **DTO 双份手写**：TS 和 Kotlin 各写一份，daemon 增加事件类型时两边都要跟进。`Unknown` 兜底保证不崩，但新功能需要手工同步。
10. **`provider.ts` 3217 行、`AtomCodeChatPanel.kt` 2270 行**：两个扩展都有单文件过大的问题，消息分发集中在一个大 switch 里。

---

## 13. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

OpenTMD 目前有 `extensions/vscode-opentmd` 和 `daemon`（`POST /chat` SSE），结构上与 AtomCode 很接近，可以直接借鉴以下做法：

1. **Bearer token 文件**：daemon 启动时生成随机 token，写入 `~/.opentmd/daemon-<port>.json`（0600，daemon 唯一写者）。扩展读取后带 `Authorization: Bearer`；401 时重读文件并重试一次。现有 daemon 若无鉴权，这是最低成本的安全补强。
2. **`/health` 返回身份**：返回 `version` 和 `binary_hash`，扩展据此判断是否复用。配合 `X-OpenTMD-Client` 头，可以统计客户端类型和 idle。
3. **启动锁**：拉起 daemon 前对 `40000 + port%20000` 做 exclusive bind，拿到锁后再探测一次，避免多窗口同时 spawn。Go 侧 daemon 本身也可以 `net.Listen` 失败即退出。
4. **绝不杀外部进程**：版本不匹配时换端口（hash 派生序列），而不是 shutdown。这样做对多 IDE、多版本更友好。
5. **SSE 终态契约**：明确列出终态事件（`done` / `stopped` / `error`）和 `stop_reason` 枚举。客户端用“唯一终态加无终态时合成错误”双保险。Go daemon 端应保证每个被接受的请求恰好发出一个终态。
6. **只重放幂等请求**：自动重启并重试只用于 GET 和连接拒绝，POST `/chat` 不自动重放。
7. **审批事件带 `approval_id` 和 `call_id`**：回复以 id 关联，不依赖顺序。断线、取消时 fail-closed。
8. **IDE 语言桥**：OpenTMD 已有 `internal/lsp`。可以反向提供“由 IDE 回答 LSP 查询”的只读通道，复用编辑器已加载的语言服务，省掉 gopls/tsserver 冷启动。安全模型照搬 §7。诊断结果要标注“编辑器快照、未验证”。
9. **Windows 守护进程**：idle 自动退出时注意控制台闪窗，必要时提供 `--idle-timeout 0`；子进程环境强制 UTF-8。
10. **DTO 单一来源**：避免 AtomCode 的 TS/Kotlin 双份手写。建议由 Go 结构体导出 JSON Schema，再生成 TS 类型，或者至少在 `docs/architecture` 里维护一份事件表，加一条一致性测试。
11. **ACP 作为附加面**：Zed/JetBrains AI Assistant 等支持 ACP 的编辑器，可通过 `opentmd acp`（stdio）接入，复用同一个 agent 循环，不必为每个编辑器写插件。
