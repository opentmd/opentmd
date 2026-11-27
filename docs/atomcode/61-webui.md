# AtomCode WebUI 工作台

## 概述

`webui/` 是 AtomCode 的浏览器前端，技术栈为 **Preact 10 + Vite 8 + Tailwind 3 + TypeScript**。构建产物 `webui/dist/` 在编译期由 `rust-embed` 嵌入 `atomcode-daemon`（`crates/atomcode-daemon/src/webui.rs`）。因此单个 `atomcode` 二进制就能提供完整的离线网页端，不依赖外部 CDN 或字体服务。

WebUI 有三种入口，都由 `crates/atomcode-cli/src/main.rs` 中的子命令启动：

1. `atomcode webui`：默认端口 `13457`，host 默认 `127.0.0.1`，会自动打开浏览器。`--no-open` 不打开浏览器；`--local` 禁用 relay；`--host 0.0.0.0` 表示仅 token 鉴权、无 TLS。
2. `atomcode daemon` 在 `13456` 上同样服务 `/`，与 IDE 共用。
3. **Relay 远程访问**：手机或远程浏览器经 `https://relay-atomcode.atomgit.com`（`atomcode-config/src/endpoints.rs` `HOSTED_RELAY_URL`）访问。页面路径为 `/webui/`，API 走 `/api` 前缀，加 `X-Atom-Token` 头。

WebUI 与 IDE 扩展最大的区别是：WebUI 使用 daemon 的 **`/live` 长连接事件流**（快照 + 增量 + 回放窗口，进程级广播）。IDE 使用的是一次性的 `POST /chat` 流。所以 WebUI 能与 TUI 或其他 Tab **实时同步同一个会话**，包括别的前端发起的切换、改名和审批。

本文基于以下源码的只读阅读：

- `webui/src/**`、`webui/README.md`、`webui/vite.config.ts`、`webui/package.json`、`webui/public/*`、`webui/scripts/*`
- `crates/atomcode-daemon/src/{lib.rs, live_api.rs, webui.rs, workbench.rs, auth_token.rs}`
- `docs/webui-workbench.md`、`docs/package-size.md`

---

## 1. 职责与定位

| 职责 | 说明 |
|---|---|
| 聊天主界面 | 流式正文和思考、工具调用卡片（按工具定制渲染）、审批卡、用户提问卡、策略干预卡、Todo、上下文压缩历史、回合导航 |
| 会话管理 | 跨项目侧边栏、会话搜索、浏览、重命名、删除、fork、引用（`/sessions/references`）、任务规格固定（`/live/spec`） |
| 模型与 Provider | 账户（provider-accounts）与模型档案（model-profiles）CRUD、模型发现、连通性探测、推理强度档位、Plan/Build 模式模型、视觉预处理模型、模型卡（`data/model-cards.json`） |
| 工作台（Workbench） | 文件树与预览、文本编辑保存（revision 冲突检测）、只读 Git 视图与 diff、PTY 终端 |
| 自动化 | 定时任务（`/schedules*`），与 TUI 共用 `atomcode-schedule` 服务（ADR 0028） |
| 设置 | 主题、语言（zh/en）、Hooks 查看与测试、MCP 状态和信任、登录（AtomGit OAuth）、CodingPlan 用量 |
| 远程访问 | relay 配对、`/tunnel/*`、PWA（`manifest.webmanifest` + `sw.js`）、移动端布局 |
| 通知 | 浏览器 Notification。用 localStorage 加 BroadcastChannel 去重，文案与 Rust 侧 `atomcode-capabilities/src/notify.rs` 一致 |

定位上，WebUI 是 daemon 的**纯前端**，不持有 agent 状态。按 ADR 0013（Agent / Product / Host / UI 四层），它位于 UI 层，在 Rust 侧对应 `ui-web` 这一类 UI 行。

---

## 2. 依赖图位置与构建链

```
webui/ (npm, Node ≥ 22.6)
  └─ vite build ─▶ webui/dist/ (index.html + assets, woff2 only)
                         │  rust-embed (compile time, compressed, allow_missing)
                         ▼
crates/atomcode-daemon/src/webui.rs ── axum fallback handler (SPA)
                         │
                         ├─ atomcode daemon  (127.0.0.1:13456)
                         └─ atomcode webui   (127.0.0.1:13457, + relay)
```

- **运行时依赖**：`@xterm/xterm` 6 + `@xterm/addon-fit`（终端）、`dompurify`、`katex`（数学公式）、`marked` 12、`preact`。
- **开发依赖**：`@preact/preset-vite`、`tailwindcss`、`autoprefixer`、`postcss`、`typescript` 5.6、`vite` 8、`playwright` 1.64、`@fontsource/source-serif-4`。
- `vite.config.ts` 的关键设置：
  - `base: './'`，相对路径，使 `/webui/` relay 前缀下也能加载。
  - `outDir: 'dist'`。
  - `build.target = ['chrome99','edge99','safari15','firefox100']`。注释说明是为了兼容基于 Chromium 99 的**华为浏览器**。
  - dev server 端口 5173。
  - 自定义插件 `woff2-only-fonts`：去掉 KaTeX 和 Source Serif 4 的 WOFF/TTF 回退源，只保留 WOFF2。
- **未构建时的行为**：`webui.rs` 用 `rust-embed` 的 `allow_missing`。`is_built()` 为假时，返回 `NOT_BUILT_HELP` 提示怎么修复。因此即使不先 `npm run build`，Rust 也能编译通过。CI 的 `build.yml` 在每个平台编译前先执行 `npm ci && npm run build --prefix webui`。
- **开发模式**：设置 `ATOMCODE_WEBUI_DEV=http://localhost:5173` 后，daemon 把页面请求重定向到 Vite dev server，API 仍由 daemon 提供。
- **体积**：`docs/package-size.md` 记录了 2026-11-10 的一次优化。只保留 WOFF2 并让 rust-embed 压缩后，WebUI 产物从 2,942,167 B 降到 1,945,075 B（-33.89%），嵌入文件从 94 个降到 42 个，CLI 可执行文件减少 1,882,752 B（-4.40%，macOS ARM64）。

> 一处文档与仓库不一致：`webui/README.md` 称 `dist/` 已提交，但根 `.gitignore:92` 忽略了 `dist/`，`git ls-files webui/dist` 为空。实际做法是 CI 和发布前现场构建。

---

## 3. 目录/模块地图

`webui/src` 约 3.1 万行（含测试）。

### 3.1 顶层

| 文件 | 行数 | 职责 |
|---|---:|---|
| `main.tsx` | 95 | 入口 `Root`。用 `probeWebuiAccess` 检测鉴权，失败时由 `createAccessRecovery` 显示恢复界面。在 401 事件、`online`、`pageshow`、`visibilitychange` 时重新检查。安全上下文中注册 Service Worker `./sw.js` |
| `app.tsx` | 874 | 顶层布局：Sidebar（宽度 180–500px 可拖拽，存于 localStorage `atomcode-sidebar-width`）+ 主区（Chat / Workbench / Automation）。不使用路由库，会话 id 放在 URL |
| `api.ts` | 1647 | 所有 REST、SSE 封装（约 90 个导出函数），见 §5 |
| `i18n.ts` | 1708 | zh/en 两套词表 |
| `settings.tsx` | 155 | 前端设置（主题、字号等） |

### 3.2 组件（`src/components`）

| 组件 | 行数 | 职责 |
|---|---:|---|
| `Chat.tsx` | 5665 | 聊天主控：live 流订阅、事件归约、回合渲染、输入框、斜杠命令、图片附件（最多 6 张，每张 2MB）、搜索、steer、follow-up、会话切换跟随 |
| `Sidebar.tsx` | 1956 | 跨项目会话侧栏，每 5 秒轮询会话 activity；项目改名、删除；新建会话 |
| `ModelProviders.tsx` | 1573 | Provider 账户和模型档案管理、模型发现、推理强度（low…max）、视觉预处理模型（VisionPreprocessor） |
| `Workbench.tsx` / `WorkbenchViewer.tsx` / `WorkbenchEditor.tsx` / `WorkbenchGit.tsx` / `WorkbenchTerminal.tsx` | 776 / 310 / 219 / 132 / 157 | 工作台：文件、预览、编辑、Git、终端（xterm 懒加载） |
| `UserInputCard.tsx` | 363 | `request_user_input` 批量问题表单（单选、多选、自定义） |
| `SettingsDialogs.tsx` | 340 | 主题、语言对话框 |
| `Automation.tsx` | 296 | 定时任务列表、历史、立即运行、reconcile |
| `ModelSelector.tsx` | 291 | 模型选择器，移动端折叠，带模型卡入口 |
| `CwdPicker.tsx` / `FilePicker.tsx` | 291 / 128 | 工作目录选择（`/fs/list`、`/fs/mkdir`），文件 @ 提及（`/fs/search`） |
| `LoginButton.tsx` | 278 | 登录流程（start → poll → cancel） |
| `CompactionHistory.tsx` | 204 | 上下文压缩摘要历史 |
| `AttachMenu.tsx` | 176 | 附件菜单（图片、文件、任务规格管理入口） |
| `TurnNavRail.tsx` | 152 | 右侧回合导航条 |
| `Markdown.tsx` | 146 | marked + DOMPurify + KaTeX 渲染 |
| `SessionDialogs.tsx` / `SessionBrowse.tsx` | 139 / 132 | 会话对话框、浏览器 |
| `PermissionCard.tsx` | 132 | 审批卡（允许一次、本会话允许、拒绝） |
| `PolicyInterventionCard.tsx` | 110 | 策略干预卡，对应 `policy_intervention` 事件 |
| `ModelCardDialog.tsx` | 108 | 模型卡对话框，支持两模型对比 |
| `ConfirmDialog.tsx` / `TurnArtifactsCard.tsx` | 100 / 97 | 通用确认框、回合产物卡 |
| 其他 | — | `InteractionDock`、`HooksDialog`、`GitBranch`、`ModeModelsDialog`、`TaskSpecifications`、`TodoGuidanceSources` 等 |

### 3.3 纯逻辑库（`src/lib`，大多有同名 `.test.ts`）

| 文件 | 职责 |
|---|---|
| `transport.ts` (147) | 本地或 relay 传输选择，凭据解析，`ApiTransportError` |
| `notifications.ts` (453) | 浏览器通知、跨 Tab 去重 |
| `providerForm.ts` (302) | Provider 表单校验和组装 |
| `chatTerminal.ts` (264) | `!cmd` 及终端类输出在聊天中的呈现 |
| `composerFocus.ts` (225) | 输入框焦点管理（移动端键盘、IME） |
| `slashCommands.ts` (205) | 斜杠命令解析与分派（`/model`、`/cd`、`/skills` 等），区分本地处理和发往 `/command` |
| `markdownMath.ts` (184) | `$…$` / `$$…$$` 数学公式预处理 |
| `todoState.ts` (168) | Todo 状态归约 |
| `turnNavigation.ts` / `turnProcess.ts` / `turnArtifacts.ts` | 回合导航、过程折叠、产物提取 |
| `useTimelineMessages.ts` / `timelineMemory.ts` / `timelineArchive.ts` | 时间线消息、内存上限、归档（长会话分页） |
| `historyMessages.ts` | 把历史转录（transcript）转换成消息 |
| `liveSteer.ts` (131) | 运行中 steer：把消息插入正在进行的回合 |
| `backgroundTools.ts` | 后台工具（后台任务）状态 |
| `scrollRestoration.ts` | 滚动位置恢复 |
| `atMention.ts` / `compat.ts` / `sessionList.ts` / `toolRows.ts` | 提及解析、浏览器兼容、会话列表、工具行 |

### 3.4 `public/`

| 文件 | 说明 |
|---|---|
| `manifest.webmanifest` | PWA 清单，支持添加到主屏幕 |
| `sw.js` | Service Worker，**只提供离线提示页**（中英文），不缓存任何资源，避免旧版本 UI 与新 daemon 不匹配 |
| `relay-webui.json` | `{"protocol":1}`，relay 侧据此判断 WebUI 协议版本 |

---

## 4. 鉴权与传输

### 4.1 本地模式（`api.ts`）

- token 来源：首次打开 URL `/?token=<t>`。daemon 的 `/` handler 把 token 换成**端口作用域的 HttpOnly cookie `atomcode_webui`**，之后的 API 走 cookie。`api.ts` 的 `getToken`（:17）也会从 URL 读 `?token` 作为 Bearer，**从不持久化**到 localStorage。
- 每个请求带 `X-AtomCode-Client: webui`。daemon 的 `activity_tracker_middleware` 据此记录客户端模式和 idle。
- `readJson` / `failure`（:50）统一产生 `ApiCallError`。如果返回的是 HTML（例如 relay 或代理返回的登录页、错误页），识别为 `unexpected_html`，不会去解析 JSON。
- 401 会派发全局事件，`main.tsx` 重新探测访问权限，并显示恢复界面。

服务端安全层：

- `auth_token::require_webui_token`：Bearer 或 cookie，二者有一即可。
- `cors_layer`：只允许 loopback origin。
- `webui.rs` 的 SPA 回退：非 API 路径返回 `index.html`，但 `/api*` 和 `/workbench*` 的未知路径返回 JSON 404 `unknown_api_endpoint`，避免前端把 HTML 当成 API 响应。
- `/app` 模式下额外有 `require_app_user_id`，检查 App 用户 id 头。

### 4.2 Relay 模式（`lib/transport.ts`）

```
手机浏览器 ──https──▶ relay-atomcode.atomgit.com/webui/#r=<route>&t=<token>
                              │ (反向 WSS 隧道，由 /tunnel/start 建立)
                              ▼
                       本机 atomcode webui / daemon
```

- 判定条件：页面路径以 `/webui/` 开头。
- 凭据：从 URL **hash** 读 `relay` / `token`，或短名 `r` / `t`（base64url 或 hex）。hash 不会发给服务器，也不会出现在 relay 的访问日志里。读到后存入 `sessionStorage` 键 `atomcode.webuiRelay.v1`，标签页关闭即失效。
- 请求：`fetch('/api' + path)`，带头 `X-Atom-Token: <route>` 和 `Authorization: Bearer <token>`，并设置 `credentials: 'omit'`、`redirect: 'error'`。不带 cookie，不跟随重定向，防止凭据被重定向带走。
- 错误类型：
  - `ApiTransportError`（`webui_transport_unreachable`）：relay 或网络不可达。
  - `ApiStreamInterruptedError`：流中断。
  - `relay_unpaired`（401）：配对失效，需要重新扫码。
- 本机侧 `GET /tunnel/status`、`POST /tunnel/start` 用于建立隧道，生成二维码和链接。`atomcode webui --local` 禁用这一功能。

---

## 5. API 调用一览（`api.ts`）

下表按领域列出 WebUI 调用的 daemon 端点。daemon 路由定义在 `crates/atomcode-daemon/src/lib.rs` 约 :8272–8500。

| 领域 | 端点 | 前端函数（示例） |
|---|---|---|
| 实时流 | `GET /live?recent=true[&session_id=]`（SSE） | `streamLive` (:1192) |
| 实时命令 | `POST /live/message` | `postLiveMessage` (:1205)，返回回执 |
| | `POST /live/stop`、`/live/cancel`、`/live/release` | `postLiveStop` |
| | `POST /live/permission` | `postLivePermission` (:1434) |
| | `POST /live/user-input` | `postLiveUserInput` (:1494) |
| | `POST /live/policy-intervention` | `postLivePolicyInterventionResolution` |
| | `POST /live/provider`、`/live/mode`、`/live/reasoning_effort` | `postLiveProvider`、`postLiveMode`、`postLiveReasoningEffort` |
| | `POST /live/compact` | `postLiveCompact` |
| | `POST /live/switch_session` | `postLiveSwitchSession` (:1284) |
| | `POST /live/followup`（128K）、`/live/persona`（4K）、`/live/spec`（4K）、`/live/patch`（8M） | `followUp`、`getLivePersona`、`taskSpecs`、`importPatchFile` |
| | `POST /live/goal/{start,arm,stop}`、`/live/command`、`/live/mcp/{trust,session}` | `postLiveMcpTrust`、`setMcpSession` |
| 旧聊天 | `POST /chat`（SSE）、`/chat/stop`、`/chat/active`、`/chat/permission`、`/chat/user-input` | `streamChat`、`stopChat`、`getActiveChatSessions`、`respondPermission`、`postChatUserInput` |
| 命令 | `POST /command` | `postCommand`（斜杠命令后端执行） |
| 会话 | `GET /sessions`、`/sessions/search`、`/sessions/resolve/:id`、`/sessions/references`、`POST /sessions`、`DELETE` | `listSessions`、`searchSessions`、`resolveSession`、`sessionReferenceCandidates`、`createSession`、`deleteSession` |
| 项目会话 | `/projects`、`/projects/:hash`（PATCH/DELETE）、`/projects/:h/sessions[/:id]`、`…/activity`、`…/transcript`、`…/rename`、`…/todo-sources` | `getProjects`、`updateProject`、`deleteProject`、`listProjectSessions`、`getSession`、`getSessionPage`、`getSessionTranscript`、`getSessionActivity`、`renameSession`、`getTodoSources` |
| 项目 | `GET /project`、`/project/git-branch`、`POST /cd` | `getProject`、`getGitBranch`、`changeDir` |
| 文件系统 | `/fs/list`、`/fs/search`、`/fs/mkdir`、`/fs/open` | `listDir`、`searchFiles`、`mkdir`、`openWorkspaceFile` |
| 工作台 | `/workbench/{files,preview,text,git,diff,terminals[/:id]}` | `workbenchRequest`、`workbenchPreview` |
| 模型 | `/models`、`/model-cards`、`/config/modes` | `getModels`、`getModelCards`、`getModeModels`、`saveModeModels` |
| Provider | `/providers/discover-models`、`/provider-accounts[/:id[/models,/probe]]`、`/model-profiles/:id[/default]` | `discoverProviderModels`、`createAccount`、`editAccount`、`deleteAccount`、`addAccountModels`、`probeAccount`、`editModelProfile`、`deleteModelProfile`、`setDefaultModel` |
| 配置 | `/config`、`/config/reload`、`/config/vision-preprocessor`、`/approval_mode` | `getConfig`、`postConfigReload`、`saveVisionPreprocessor`、`getApprovalMode` |
| MCP | `/mcp/status`、`/mcp/reload` | `getMcpStatus` |
| Skills / Hooks | `/skills`、`/hooks`、`/hooks/test` | `getSkills`、`getHooks`、`testHook` |
| 自动化 | `/schedules`、`/schedules/events`、`/schedules/:id`、`/:id/history`、`/:id/reconcile`、`/:id/run` | 在 `Automation.tsx` 中 |
| 远程 | `/tunnel/status`、`/tunnel/start` | `getTunnelStatus`、`startTunnelRelay` |
| 登录 | `/auth/status`、`/auth/login/start`、`/auth/login/:id/poll`、`DELETE /auth/login/:id`、`/auth/logout` | `LoginButton.tsx` |
| CodingPlan | `/codingplan/setup`、`/codingplan/usage/{summary,daily}` | 用量面板 |

---

## 6. 关键流程

### 6.1 `/live` 事件流

服务端实现是 `crates/atomcode-daemon/src/live_api.rs`，入口 `live_stream`（约 :1608）：

1. 调用 `native_live::ensure_headless_runtime(working_dir, telemetry, provider, mode, session_id)` 附着到现有 runtime，或者新建一个。
2. 如果会话绑定被另一个 runtime 占用，返回 **404 + `occupant`**，说明占用者是谁、处于哪个阶段。
3. 加载会话目录视图（名称、回合时间戳）。
4. 第一帧是 **authoritative snapshot**（`snapshot` 事件，包含消息、goal、loop、mode 等）。之后推送增量 `LiveWireEvent`。`recent=true` 时附带最近的回放窗口。
5. 每个事件序列化时都带上当时的 `session_id`（注释说明：投影器在 `SessionChanged` 之后会更新会话，必须在投影那一刻捕获 id）。

`LiveWireEvent`（`live_api.rs:728`，`#[serde(tag = "type")]`）的变体：

| 类别 | 变体 |
|---|---|
| 会话 / 上下文 | `snapshot`、`working_dir`、`session_switched`、`session_renamed`、`context_compacting`、`context_summary` |
| Provider / 模型 | `provider_selection_pending`、`provider`、`model`、`reasoning_effort`、`mode` |
| 自动化 | `goal_changed`、`loop_changed`、`command_output` |
| 回合内容 | `user`、`text`、`reasoning`、`tool_start`、`tool_progress`、`tool_result`、`tokens`、`state` |
| 交互 | `permission_request`、`user_input_request`、`user_input_resolved`、`policy_intervention`、`policy_intervention_resolved`、`policy_intervention_cleared`、`steered` |
| 告警 | `error`、`warning`、`provider_retry`、`persistence_warning`、`rate_limited` |

客户端（`api.ts` `streamLive` :1192 与 `Chat.tsx` 约 :1575 的重连逻辑）：

```
connect GET /live?recent=true&session_id=S
  ├─ 收到任意 chunk（含 15s keepalive ping）→ 刷新 staleness 计时
  ├─ 超过阈值没有数据 → 认为连接静默断开 → 主动重连
  ├─ 断开 → 指数退避重连
  │     ├─ 上次连接保持 ≥30s → 尝试计数清零
  │     └─ 尝试 >6 次 → 降级为非 sync 模式（不再跟随其他端，只看本地）
  └─ 收到 snapshot → 以快照为准重置画布，再应用增量
```

事件归约分两层：

- `Chat.tsx` :1789 一带把 wire 事件转换成内部事件（`text`、`reasoning`、`tool_start`、`tool_result`、`context_summary`、`provider_retry`、`rate_limited` 等）。
- :2026 起处理 `user`、`state`、`steered`、`error`、`permission_request`、`user_input_request`、`policy_intervention`。
- :2766 起是回合内部的消息归约（`session_assigned`、`done`、各工具卡片）。

**跨端会话切换**（`Chat.tsx` 约 :1960）：

- `session_switched` 是进程级广播。另一端（TUI 的 `/session`、另一个 Tab）切换会话时，本端跟随：更新 `liveSessionIdRef`，必要时清空画布，重启 SSE 以拿到新会话的快照。
- 去重保护：如果本端正是发起方，或者已经在查看该会话（`alreadyViewing`），就**不清空画布**。否则刚加载好的历史会被自己的广播回流抹掉。
- `session_renamed` 只在被改名的是当前会话时才更新标题。广播会到达所有 Tab，如果不加判断，别的会话的名字会覆盖当前标题。

### 6.2 发送消息与回执

```ts
// api.ts postLiveMessage (:1205)
POST /live/message { content, images?, session_id?, ... }
→ { accepted: boolean,
    disposition: 'started' | 'steered',  // 新开回合，还是 steer 进正在运行的回合
    generation: number,                   // runtime 代数
    turn_id: string,
    provider_change_applied?: boolean }
```

这对应 ADR 0021 的“命令回执”：

- 一条消息要么开启新回合，要么被 steer 进某个回合。
- 回合事件都带 `turn_id`。
- 每个被接受的回合恰好产生一个终结事件。

WebUI 用 `generation` 和 `turn_id` 过滤迟到的旧事件。这也对应 `AGENTS.md` 中“旧 generation 的迟到事件不得污染 replacement runtime”的约束。

### 6.3 审批、提问与策略干预

| 交互 | 服务端事件 | 前端组件 | 回复端点 |
|---|---|---|---|
| 工具审批 | `permission_request` | `PermissionCard` | `POST /live/permission` |
| 结构化提问（`request_user_input`，可批量） | `user_input_request` / `user_input_resolved` | `UserInputCard` | `POST /live/user-input` |
| 策略干预（如质量门、执行策略拦截） | `policy_intervention*` | `PolicyInterventionCard` | `POST /live/policy-intervention` |

由于事件是广播的，TUI 中已经回答的审批会通过 `*_resolved` / `*_cleared` 事件在 WebUI 中同步消失。

### 6.4 Workbench（`docs/webui-workbench.md` + `crates/atomcode-daemon/src/workbench.rs`）

| 能力 | 约束 |
|---|---|
| 文件列表 | 每个目录最多 1000 项；可见时每 10 秒刷新 |
| 预览 | ≤2 MiB（`FILE_LIMIT`），二进制或超限时提示 |
| 文本保存 | `POST /workbench/text` 带 revision，冲突返回 **409**；写临时文件后原子 rename；保留 BOM 与 CRLF |
| Git | **只读**：status、diff；最多 1000 项、输出 1 MiB、10 秒超时；禁用 filters、textconv、fsmonitor，防止仓库配置执行任意命令 |
| 终端 | PTY（Unix）或 ConPTY（Windows）；每会话 4 个、每 daemon 16 个；缓冲 256 KiB，单次读 64 KiB，单次输入 16 KiB；15 分钟过期；**基于 HTTP 轮询，不使用 WebSocket**（`/workbench/terminals/:id` GET 读、POST 写、DELETE 关） |
| 缓存 | 所有 `/workbench*` 响应 `Cache-Control: no-store` |
| 输出上限 | `OUTPUT_LIMIT` 256K |

验证命令：`npm --prefix webui run test:workbench`，环境变量 `WORKBENCH_BROWSER`、`WORKBENCH_DAEMON` 指定浏览器和 daemon。

### 6.5 斜杠命令

`lib/slashCommands.ts` 区分两类命令：

- 本地处理：`/model`（无参数时打开选择器，带参数时直接设置 provider）、`/cd`（无参数时只提示）、`/skills [query]`（技能补全）等。
- 发往服务端：`POST /command`，由 daemon 的命令处理器执行，结果以 `command_output` 事件回流。

v4.26.0 的 CHANGELOG 记录了 WebUI 全面接入斜杠命令（`/undo`、`/compact`、`/context`、`/status`、`/config`、`/diff`、`/cost`、`/memory`、`/skills` 等）。

### 6.6 侧栏、会话浏览与历史分页

- `Sidebar.tsx` 按项目分组列出会话，数据来自 `GET /projects` 和 `/projects/:h/sessions`。它定期调用 `getSessionActivity`，标记正在运行或等待审批的会话。
- 项目可以改名（`PATCH /projects/:hash`），也可以删除（`DELETE`）。删除后 `notifyProjectsChanged` 通知其他组件刷新。
- `SessionBrowse.tsx` 和 `/sessions/search` 提供全局会话搜索。`/sessions/resolve/:id` 用于把 URL 中的短 id 解析成完整会话。
- 长会话的历史采用分页：
  - `getSessionPage` 按游标向前翻页。
  - `getSessionTranscript` 获取完整转录，供导出和搜索使用。
  - `timelineMemory` 和 `timelineArchive` 限制内存中的消息数，把较早的回合归档后折叠显示。对应 e2e 为 `test:history-pagination`、`test:grouped-history`。
- Fork 会话（`test:session-fork`）基于转录复制出一个新会话。引用候选（`/sessions/references`）用于在输入框中 `@` 引用其他会话。

### 6.7 Provider 与模型卡

- `ModelProviders.tsx` 把配置拆成两层：
  - **账户**（provider account）：保存 base_url、协议（OpenAI Chat、Responses、Anthropic 等，对应 `test:provider-protocol`）和凭据引用。按 AGENTS.md 的约束，凭据不写进行配置。
  - **模型档案**（model profile）：账户下具体的模型条目，包括上下文窗口、推理强度、是否支持视觉等。
- 添加账户后，可以用 `/providers/discover-models` 自动拉取模型列表，并用 `/provider-accounts/:id/probe` 测试连通性。
- 视觉预处理器（v5.2.8）：主模型不支持图片时，先用一个视觉模型把图片转成文字描述。配置入口为 `/config/vision-preprocessor`。
- 模型卡来自 `data/model-cards.json`，由 `scripts/export-model-cards.mjs` 从上游 whatmodel 导出，包含 12 个模型的基准数据和来源。服务端经 `/model-cards` 提供，`ModelCardDialog` 支持两模型对比。TUI 中对应入口是 `/model` 后按 F2。

### 6.8 通知与 i18n

- `lib/notifications.ts`：回合结束、需要审批或需要回答问题时，在页面不可见的情况下发送系统通知。
  - 多个 Tab 同时打开时，用 BroadcastChannel 广播“已通知”标记，并在 localStorage 中记录事件 key，保证同一事件只通知一次。
  - 文案与 Rust 侧 `notify.rs` 保持一致，以便和 TUI 的终端通知风格统一。
- `i18n.ts`：zh 和 en 两套平铺 key（如 `browse.switchBusy`、`sync.switching`），`t()` 函数取值。语言设置保存在前端设置中。仓库另有 `docs/i18n-style.md` 规定文案风格；Rust 侧对应的门禁是 `gates/tui-i18n.sh`。

---

## 7. 配置项与环境变量

| 名称 | 作用 |
|---|---|
| `atomcode webui --port`（默认 13457）、`--host`（默认 127.0.0.1）、`--no-open`、`--local` | WebUI 服务参数（`main.rs` `Webui` 子命令） |
| `ATOMCODE_WEBUI_DEV` | 页面请求重定向到 Vite dev server |
| `atomcode daemon --no-auth` | 关闭 token 校验，仅限开发 |
| `ATOMCODE_DAEMON_IDLE_TIMEOUT` | daemon 空闲退出秒数 |
| localStorage `atomcode-sidebar-width` | 侧栏宽度 |
| sessionStorage `atomcode.webuiRelay.v1` | relay 凭据 |
| `WORKBENCH_BROWSER` / `WORKBENCH_DAEMON` | 工作台 e2e |
| `MOBILE_COLLAPSE_BROWSER` | 移动端折叠 e2e 使用本机 Chrome（CI 中用 Playwright chromium） |

端口常量定义在 `atomcode-config/src/distribution.rs`：

- `DAEMON_PORT=13456`
- `WEBUI_PORT=13457`。注释说明：故意不与 daemon 共用，否则 webui 会抢走扩展期待的端口，导致扩展收到 401 或无响应。
- `APP_PORT=13458`，用于 `/app` 配对。

---

## 8. 测试与判据

| 层 | 命令 | 内容 |
|---|---|---|
| 单元（纯 Node） | `npm test --prefix webui`，即 `node --experimental-strip-types --test "src/**/*.test.ts"` | `api.test.ts`（1031 行）、`notifications.test.ts`、`slashCommands.test.ts`、`composerFocus.test.ts`、`providerForm.test.ts`、`chatTerminal.test.ts`、`markdownMath.test.ts`、`scrollRestoration.test.ts`、`transport.test.ts`、`liveSteer.test.ts`、`timelineMemory.test.ts` 等。不需要浏览器和 daemon。CI 中**阻塞** |
| 类型检查 | `npm run typecheck`（`tsc --noEmit`） | CI 中阻塞 |
| e2e（Playwright） | `scripts/*-e2e.mjs`，约 37 个，例如 `test:timeline`、`test:permission`、`test:user-input`、`test:workbench`、`test:session-fork`、`test:history-pagination`、`test:scroll-ime`、`test:mobile-model-collapse`、`test:provider-protocol`、`test:vision-preprocessor`、`test:model-cards`、`test:mcp-session`、`test:assets` | 大多数依赖 `scripts/mock-live-server.mjs`，即模拟的 `/live` 服务端。CI 只跑 `mobile-model-collapse`，且为 **report-only**（`continue-on-error`） |
| 资源 | `test:assets`（`asset-size-e2e.mjs`） | 校验构建后 CSS 中的字体 URL 和本地公式渲染 |
| 通知 | `scripts/notify-probe.html` | 手工探针 |

`.github/workflows/check.yml` 的 `webui` job 顺序：`npm ci` → `npm test`（阻塞）→ `typecheck`（阻塞）→ `build` → 安装 Playwright chromium → `test:mobile-model-collapse`（report-only）。

---

## 9. 错误语义

| 错误 | 来源 | 前端处理 |
|---|---|---|
| `ApiCallError`（status + code） | `api.ts` `failure` | 在对话框或卡片中显示服务端返回的 `error` 文本 |
| `unexpected_html` | 响应 `content-type` 是 text/html | 提示“代理或 relay 返回了网页”，不尝试解析 JSON |
| 401 | token 失效或 cookie 过期 | 派发全局事件，`main.tsx` 显示访问恢复界面，引导重新用 `?token=` 打开 |
| `relay_unpaired` | relay 模式下 401 | 提示重新扫码配对 |
| `webui_transport_unreachable` | fetch 抛出网络错误 | 离线提示；SSE 进入重连 |
| `ApiStreamInterruptedError` | SSE 读取中断 | 重连，并以新快照为准重置画布 |
| `/live` 404 + `occupant` | 会话被其他 runtime 占用 | 显示 `browse.switchBusy`，提供重试切换（`switchRetryTarget`） |
| 409 | Workbench 保存的 revision 冲突 | 提示文件已被修改，用户选择重新加载或覆盖 |
| `persistence_warning` 事件 | 会话日志写入失败 | 顶部横幅警告（`setPersistenceWarning`） |
| `rate_limited` 事件 | Provider 限流 | 显示重置时间；`auto_resuming` 为真时显示自动恢复倒计时 |
| `provider_retry` 事件 | Provider 临时错误 | 显示重试中，不中断回合 |
| `unknown_api_endpoint` | 服务端 JSON 404 | 通常说明前后端版本不匹配，提示升级 |

---

## 10. 设计要点与陷阱

1. **快照优先，增量其次**：`/live` 第一帧是 authoritative snapshot，重连后同样以快照为准重置画布，避免增量丢失后状态漂移。这是多端同步的基础。
2. **进程级广播加本端过滤**：所有 Tab 和前端共享同一条广播，每个事件带 `session_id`，由前端过滤。`session_switched` 和 `session_renamed` 的回流去重是易错点，代码中有详细注释和 bot review 修复记录。
3. **静默断连检测**：15 秒 keepalive 加 staleness watchdog，解决移动网络和代理“连接还在但没有数据”的问题。重试超过 6 次后降级为非 sync，避免无限重连耗电。
4. **relay 凭据放在 hash 和 sessionStorage**：不进入服务器日志，不持久化；`credentials: 'omit'` 和 `redirect: 'error'` 防止凭据泄露。
5. **HTML 响应检测**：代理或 relay 返回 HTML 时识别为 `unexpected_html`。服务端 `/api*`、`/workbench*` 的未知路径返回 JSON 404，从两端同时防止 SPA 回退吞掉 API 错误。
6. **Service Worker 不缓存**：避免旧 UI 配新 daemon。只提供离线提示页。
7. **浏览器目标 Chromium 99**：为照顾华为浏览器，限制了可用的 JS/CSS 特性。字体只保留 WOFF2。
8. **终端走 HTTP 而不是 WebSocket**：简化了鉴权、relay 和代理的穿透（relay 只需转发 HTTP），代价是轮询延迟。
9. **Git 视图禁用 filters、textconv、fsmonitor**：防止恶意仓库通过 `.gitattributes` 等配置在只读浏览时执行命令。
10. **`Chat.tsx` 5665 行**：事件归约、渲染、输入集中在一个组件里，可维护性较差。纯逻辑已逐步抽到 `lib/` 并配了单测，这个趋势值得效仿。
11. **e2e 尚未成为门禁**：CI 只跑 1 个 e2e，且为 report-only。其余靠开发者本地运行，并在 PR 中说明。

---

## 11. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

OpenTMD 的 daemon 目前提供 `POST /chat` SSE，与 AtomCode IDE 用的旧接口相当。如果要做 Web 端，可以借鉴：

1. **`go:embed` 内嵌前端**：对应 rust-embed。构建时 `embed.FS` 打包 `webui/dist`，缺失时给出 “NOT BUILT” 提示页；`OPENTMD_WEBUI_DEV` 重定向到 Vite。SPA 回退要排除 API 前缀，未知 API 返回 JSON 404。
2. **区分一次性 `/chat` 与长连接 `/live`**：`/live` 的第一帧是快照，之后推送增量，每个事件带 `session_id`、`turn_id`、`generation`。`POST /live/message` 返回回执（started 或 steered）。这样能支持多端同步、断线重连和运行中插话（steer）。
3. **cookie 换 token**：首次 `/?token=` 打开，服务端换成 HttpOnly、端口作用域的 cookie，之后 URL 中不再携带 token。CORS 只允许 loopback。
4. **工作台安全参数**：预览 2 MiB、目录 1000 项、Git 只读并禁用 filters/textconv/fsmonitor、保存用 revision 加 409 加原子 rename、终端数量和缓冲上限、`no-store`。这些数字可以直接拿来作为初始值。
5. **前端逻辑抽成纯函数并用 `node --test`**：不依赖浏览器的单测适合作为 PR 阻塞门；浏览器 e2e 先 report-only，等稳定后再提升为门禁。
6. **浏览器通知跨 Tab 去重**：BroadcastChannel 加 localStorage。
7. **PWA 与移动端**：manifest 加不缓存的 SW，保证可以安装且不会出现版本错配。
8. **远程访问**：先不做 relay，提供 `--host 0.0.0.0` 时要强制 token 并给出“无 TLS”警告；docker compose 默认只绑定 127.0.0.1（AtomCode `docker/docker-compose.yml` 的做法）。
