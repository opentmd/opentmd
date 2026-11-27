# AtomCode TUI 模块、面板与斜杠命令（atomcode-tui）

## 概述

本文是 `30-tui-architecture.md` 的姊妹篇，逐项说明 `crates/atomcode-tui`（AtomCode 5.2.8）里的**视图/生产者模块**（`src/modules/*.rs`）、各**工作面板**的数据与按键层（`src/{settings,providers,plugins,tools,mcp,rewind,resume,bg,sheet,ask,secret,attach,menu,wizard,overlay,search,shell,remote}.rs`），以及**完整的斜杠命令清单**（`src/commands.rs` 的各 `CommandSet`）。

两条贯穿全篇的分工规则（代码文档中反复出现）：

- **"住在 modules/ 里的是画"**：`modules/x.rs` 只负责把 `Moment` 上的数据画成 `Line`；数据是什么、按键做什么在同名的 `src/x.rs`（`View`、`Panel`、`key() -> Step`）；改动经由**端口 trait**（`Settings`、`Providers`、`Plugins`、`Tools`、`Mcp`、`Rewind`……）出去，由启动器实现（ADR 0022 §3：屏幕不知道配置文件名、不知道市场是 `git clone`）。
- **"面板从底下升起，占住输入框的位置"**：settings/providers/plugins/tools/mcp/rewind/resume/sheet/flow/bg/ask 都挂在对话流的尾部（`host::TAIL`），打开时 `displaces_composer` 让 tip+input 让出行数、`panel_is_up` 让状态行让位；旧前端（`atomcode-tuix`）中的居中模态几乎全部被改造成这种形态。

---

## 1. 职责定位

| 层 | 文件 | 角色 |
|---|---|---|
| 画 | `modules/<name>.rs` | `View` / `Producer` 实现；纯函数 |
| 面板骨架 | `modules/chrome.rs`、`widget.rs` | 规则线、边框搜索框、光标、图例；列表/表单组件 |
| 数据 + 按键 | `src/<name>.rs` | `XxxView`（数据）、`Panel`（光标、过滤、表单状态）、`key(press) -> Step` |
| 端口 | `src/<name>.rs` 中 `pub trait` | 由启动器经 `launch::Ports` 或 Svc 注入 |
| 编排 | `host.rs`（open/toggle/key/wheel/point_at）、`plugin.rs`（`run_xxx_key` → `apply_xxx_step`） | 打开、焦点、落地 Step |
| 命令 | `commands.rs` | `/config`、`/provider`、`/plugin`… 返回 `Outcome::Do(Action::ToggleXxx)` |

典型数据流（以工具面板为例）：

```text
/toolbox ──► ToolCommands::run ──► Outcome::Do(Action::ToggleTools)
          ──► Tui::act ──► refresh_tools(): ToolCatalogSvc.list().await ──► Host::show_tools(view)
                                   └─► Moment.tools / tools_panel ──► modules::tools::render
按键 ──► Tui::run guard `host.tools_open()` ──► run_tools_key ──► tools::key(press) -> Step
          Step::Switch{pattern,on} ──► apply_tools_step ──► port.switch(pattern,on) ──► show_tools(new view)
          Step::Close ──► 关面板（composer/status 回来）
```

---

## 2. 依赖关系（与面板相关部分）

```text
modules/* ──读──► Moment（只读快照） ──由──► Host 每帧克隆
src/<panel>.rs ──► 端口 trait ◄── 启动器（product runtime）实现
                       ├─ Ports{settings, providers, plugins, migration, setup, dirs}（launch.rs）
                       └─ Svc：ToolCatalogSvc, McpSvc, RewindSvc, ResumeSvc, PlacesSvc, ShellSvc,
                              RemoteSvc, SecretInputSvc, UpdateCheckSvc, ModelSetupSvc, TeamRosterSvc …
atomcode-capabilities::tools::todo::reduce_todos ──► modules/todo（与工具本身同一个折叠函数）
atomcode-capabilities::file_index ──► @ 菜单（与 daemon 的 /fs/search 同一索引）
```

无端口时的行为是统一的：命令保留，执行时 `Outcome::Refused`/说明"服务不可用"或"面板去哪了"，而不是隐藏命令——"a screen with no `tui-plugins` port says so and keeps the command, which is what tells a person where the panel went"。

---

## 3. 模块地图（`src/modules/`）

| 模块 | ID | 类型 | 位置 | 行（rows.rs） | 默认 | tick |
|---|---|---|---|---|---|---|
| `welcome.rs` | welcome | Producer（开场块） | 流首 | `tui-panel-welcome` | on | — |
| `transcript.rs` | transcript | Producer | 流 | `tui-panel-transcript` | on | — |
| `status.rs` | status | View | 最底一行 | `tui-panel-status` | on | 110/180 ms |
| `live.rs` | live | View | TAIL | `tui-panel-live` | on | 110 ms |
| `tip.rs` | tip | View | composer（Hug 1） | `tui-panel-tip` | on | — |
| `input.rs` | input | View | composer（grow） | `tui-panel-input` | on | — |
| `todo.rs` | todo | View | TAIL 首位 | `tui-panel-todo` | on | — |
| `steering.rs` | steering | View | TAIL 末位 | `tui-panel-steering` | on | — |
| `team.rs` | team | View | `LayoutOp::Show` | `tui-panel-team` | **off** | 110 ms |
| （mascot，content::Mascot） | — | — | `LayoutOp::Show` | `tui-panel-mascot` | **off**（`--mascot`） | 吉祥物动画由 terminal_image 驱动 |
| `raster.rs` | raster | View | 自定 | `tui-panel-raster` | **off** | — |
| `ask.rs` | ask | View | TAIL（live 与 steering 之间） | `tui-panel-ask` | on | — |
| `sheet.rs` | sheet | View | TAIL | `tui-panel-sheet` | on | — |
| `flow.rs` | flow | View | TAIL | `tui-panel-flow` | on | — |
| `settings.rs` | settings | View | TAIL（live 正下方） | 启动器的 `tui-settings` 层 | 视端口 | — |
| `providers.rs` | providers | View | TAIL | 启动器 | 视端口 | — |
| `plugins.rs` | plugins | View | TAIL | 启动器 `tui-plugins` | 视端口 | — |
| `tools.rs` | tools | View | TAIL | 启动器 `tui-tools` | 视端口 | — |
| `mcp.rs` | mcp | View | TAIL | （**待确认**行名） | 视端口 | MCP 读取中 1 s 轮询 |
| `rewind.rs` | rewind | View | TAIL | （**待确认**） | — | — |
| `resume.rs` | resume | View | TAIL | （**待确认**） | — | — |
| `bg.rs` | bg | View | TAIL | （**待确认**） | — | — |
| `chrome.rs` | — | 绘制工具 | — | — | — | — |

（ID 取自各文件 `pub const ID`；行名取自 `rows.rs::SCREEN`；mascot 的实现位置在 rows.rs + content.rs，**待确认**是否另有 View。）

---

## 4. 对话流模块

### 4.1 transcript（`modules/transcript.rs`）

- "The conversation, as an irreversible stream of blocks. One producer, six kinds of block."
- 最棘手的一点：**一次工具调用是两个事实合成一个块**——调用随 assistant 消息到达，结果稍后到达（可能与兄弟调用乱序），按 `call_id` 关联，以保证"一调用一行"。块的落地是 `ToolCallBlock`，其中 `Verb`/`Look` 决定一行摘要的写法（读文件、编辑、运行命令……），`Outcome` 区分成功/失败/拒绝。
- `tool_progress(call_id, msg)`：工具运行中的进度行更新同一个 Live 块。
- 其余块：`UserSaid`、`ModelSaid`（growing markdown，增量渲染）、`ModelThought`（推理，默认折叠，`Ctrl+O` / `/reasoning`）、`InjectedBlock`（`/showinject`）、`SkillBlock`、`ChoiceBlock`（提问与回答的记录）、`RewoundBlock`、`GoalEndedBlock`、`NoticeBlock`、`ToolImage`。
- 编辑类工具的结果由 `diff.rs` 画成带行号的彩色行：`edit_file` 返回 unified diff（跳过 `Edited …` 前言与 `---/+++`）；`write_file` 不返回 diff，新内容整段画为新增。`/tools wrap` 与行配置 `wrap_diff` 控制 diff 是否换行（`ShapeCaps.wrap_diff`）。

### 4.2 welcome（`modules/welcome.rs`）

- 新会话的开场块，是 **Producer 而非面板**：它随对话滚走，往上翻还在，而不是永久占一行。
- 文案来自行：命令名列表 + `WelcomeWords`（启动器按产品本地化填写）；未提供时用 `ShippedWords`（中文）。`[[patch]] id = "tui-panel-welcome"` 可整个替换；`[[remove]]` 则会话直接从第一句话开始。
- `tui-brand` 行提供名称、许可和吉祥物（`BrandSvc`），先于 welcome 挂载。
- 启动通知（`OpeningNotices`）在欢迎块画出之后显示（`OPENING_NOTICE_WAIT=2s`，测试 `a_startup_warning_is_drawn_after_the_welcome`）。欢迎页 tip 用 `rand`，种子取 cwd。

### 4.3 todo（`modules/todo.rs`）

- 从日志中的 `todowrite` 调用**每帧折叠**出任务列表，折叠函数就是工具自己用的 `atomcode_capabilities::tools::todo::reduce_todos`——"不是对模型意图的第二种解读"。
- 位于 TAIL 首位，随对话滚动（原先在 composer 内，后移出）；可展开/收起（`Moment.todo_expanded`，`/todo show|hide`，点击）。

### 4.4 live（`modules/live.rs`）

- 输入框上方一行："这个回合在干什么、干了多久、花了多少"。仅在回合进行中**且读者在底部**时显示（往上翻时让出位置）。
- 数据两源：做什么由日志折叠；时长取目标运行时间样本或回合开始时间，`now` 由宿主注入。
- 不编造数据："no reading yet means no number, not `0 tok`"。输入显示最近一次请求的上下文大小；输出与缓存复用覆盖整回合；吞吐来自 `generation.rs`（从第一段流式输出计时到最后一段，排除 prefill 等待）。

### 4.5 steering（`modules/steering.rs`）

- 回合进行中键入的消息不会开启第二个回合，而是进入 agent 收件箱，在**下一个轮次边界**（工具调用结束、再次请求模型时）折叠进去。在此之前它既不在对话里也不在输入框里——此面板填补这一空白。
- 显示为一个头部 + 每条一行 `↳ <text>` 预览；`Ctrl+X`（`InterruptAndSend`）立即打断并发送。`AgentEvent::Accepted` 到达时消失（转由 transcript 画出 `UserMessage`）。撤回的消息（`withdrawn`）可交还输入框（`Tui::hand_back`）。

### 4.6 team（`modules/team.rs`，默认关闭）

- 两个数据源：日志（`team` 调用、结果、以 `InjectionOrigin::Peer` 注入的成员汇报，可回放）+ `Moment.members`（成员此刻是否在工作；宿主每帧从 agent 注册表读，ADR 0016/0023）。
- 刻意**不显示成员自己的流**（曾经的 bug：成员事实按回合坐标交错进主对话）。
- 也是切换入口：第一行是 `主`（lead），其后是仍在运行的成员；指针悬停点亮行，`Tab` 才把键盘交给面板（`Moment.team_keyboard`），避免鼠标划过就抢走键盘。`/agents` 列出所有成员（含已停止者），`/look <session>`（隐藏命令）切换查看。

---

## 5. Composer 与状态行

### 5.1 input（`modules/input.rs`）

- 文本本身在 `Moment.input`，不在模块里（发送前它不是事实）。
- 支持多行（Shift/Alt+Enter、Ctrl+J、可自定义换行键）、历史（↑↓ 在边界时翻历史、Ctrl+P/N）、粘贴折叠（超过 `PASTE_FOLD_LINES=5` 行或 `PASTE_FOLD_CHARS=400` 字符折叠为占位；1 秒内再次粘贴展开）、图片附件标记、幽灵建议（`HostEvent::Suggested` → `accept_ghost`）。
- 前缀语义（`Tui::submit_text`）：
  - `/name args` → 斜杠命令；
  - `!cmd` → 本机执行（需 `ShellSvc`，结果画为 `ShellSaid`/`ShellOutput`）；
  - `$skill args` 或 `¥skill args` → 改写为 `/skills skill args`（`skill_command`，仅当技能已知）；
  - `@path` → 文件提及菜单（`mention_rows`，基于 `file_index`）；也可提及会话（capabilities `session` feature）；
  - 其它 → 发给 agent；回合中则排入 steering。

### 5.2 tip（`modules/tip.rs`）

- 输入框正上方**无条件保留**的一行（`Hug(1)`），右对齐，大多数时候为空。目的：提示有地方放，又不挤占状态行或输入框，且 tip 出现时不会把输入框移走。唯一例外：提问/面板出现时连同 input 一起让位。
- 内容例：剪贴板有新图片（`clip_hint.rs`：每张图片只提示一次、短窗口）、二次 Esc/Ctrl+C 退出提示、推理被隐藏的提示（每屏一次）等。

### 5.3 status（`modules/status.rs`）

- "The one-line header: what is running, on what, at what cost."——但实际位于**最底部**、暗色（沿袭 tuix）。内容：模型、强度、模式、cwd、git 分支（`git_branch.rs` 直接读 `HEAD`，不起进程）、上下文占用、缓存、更新提示（`update.rs`，由 `UpdateCheckSvc` 提供措辞）等。
- 面板打开或模型引导必需时让位（`asked_height` 返回 0）。

---

## 6. 交互面板（逐个）

### 6.1 ask —— 提问与审批（`ask.rs` + `modules/ask.rs`）

- 来源：连接上的请求（`Tui::ask(id, kind, payload)`），包括工具审批、模型的 `ask_user` 问题、策略干预（`ask_about_policy`）、后台会话的问题（`pour_bg_question`，标头写"后台 [N] <title> 在问"）。
- 分工："队列拥有问题，宿主拥有块和键盘，二者通过一个小邮箱相遇"。`Asks` 是队列，`Ledger` 记录哪些问题在屏幕外已不再等待（`settle_asks`）。
- 位置：TAIL 中 live 之下、steering 之上；出现时 composer 让位，它是尾部唯一接收按键的成员（`route_ask_key` / `AskKeyRoute`）。
- 交互：数字/方向键+Enter 或指针点选，确认点亮行（测试 `the_question_panel_picks_by_key_and_by_pointer_and_confirms_the_lit_row`）；`Reply { selected, text }` 支持多选与自由输入；`Step::Deliver(Vec<Option<Reply>>)` 一次提交多题。
- 审批位置由 `PresentedApproval` 返回，按键需与当前帧匹配才生效（防止对着旧画面按下"允许"）。
- 移除 `tui-panel-ask` 行后提问仍可回答——退化为对话流尾部的纯文本 `ChoiceBlock`（`host::fallback_question`）。
- 回答被记录为事实（`Asked`/`Answered`，ADR 0024），`AllowedByMode` 记录被当前模式自动放行的调用。

### 6.2 secret —— 密码（`secret.rs`）

- 用于 `sudo`/`ssh` 等阻塞进程要的密码（askpass，`serve_askpass`，`SecretInputSvc`）。与 ask 分开的唯一理由：**密码绝不能成为事实**。
- 输入存于 `zeroize::Zeroizing<String>`，不进日志、transcript、输入缓冲或历史；在输入框那一行输入，焦点最高（高于模态）；此时任何面板都不能取代 composer（`displaces_composer` 返回 false）。

### 6.3 settings —— 设置面板（`settings.rs` + `modules/settings.rs`）

- 打开：`/config`（`Action::ToggleSettings`）、`/theme`（`OpenSetting("ui.theme")`）、`/status`（`OpenStatus`）、`/usage`（`OpenUsage`）。面板有四个页签：`Config`、`Status`、`Usage`、`Stats`。
- 数据：`SettingsView`（标签、当前值、可接受值、生效时机）来自端口 `trait Settings { fn rows(&self) -> SettingsView; … }`；屏幕"不读也读不了"配置文件。
- 按键：搜索过滤、上下移动、编辑；`Step::Set{id,value}` / `Step::Reset{id}` → `Tui::apply_setting` / `reset_setting` → `reload_if_a_change_needs_it`（某些设置需要宿主 Reload）。
- 位置：TAIL 中 live 正下方；与 providers 互斥（打开一个会关闭另一个）。

### 6.4 providers —— 账号与模型（`providers.rs` + `modules/providers.rs` + `model_cards.rs`）

- 打开：`/provider`（账号页）、`/model`（无参数时打开模型页；`/model <id> [effort]` 直接切换，尾部若是一档强度则"换过去并按这一档想"，合并为一条命令以免强度选择面板反复弹出）、F2/Shift+F2 循环模型、F3 循环强度。
- 页签：`Accounts`、`Models`；`model_cards.rs` 在面板内展示只读模型卡。
- `Step`：`Stay, Close, Use{..}, SaveAccount{..}, DiscoverDraft{..}, SaveModel{..}, SaveModels{..}` 等；端口 `Providers { rows, add_account, edit_account, … }`。`DiscoverDraft` 会异步拉取模型列表（`Wake::ProviderModelsEnriched`），保存后探测连通性（`say_when_probed`，过期探测按 `probes` 计数丢弃，`PROBE_NOTICE_MS=10s`），必要时 `reload_after_provider_change`。
- **红线**：API key 不得显示；输入时存在 `Host.providers_secret: Mutex<String>`，`Moment` 只带长度画圆点；离开表单即清空。`provider_notice.rs` 只负责展示错误，"preserve original errors and retry policy unchanged"。
- `model_setup.rs`：首次运行没有可用模型时进入"引导必需"状态（`Moment.model_setup_required`），此时普通粘贴被丢弃，composer/status 让位；交互式 OAuth 尝试的生命周期也在这里。

### 6.5 plugins —— 插件与市场（`plugins.rs` + `modules/plugins.rs`）

- 打开：`/plugin`（无参数）；有参数时等价于面板操作的命令形式（见 §8）。
- 页签：`All`、`Installed`、`Markets`。`Step`：`Install`、`Update`、`Uninstall`、`Trust`、`Untrust`、`AddMarket` 等，含 `Scope`（`--scope`）。
- 端口 `Plugins { rows() -> PluginsView; async install(..); async update(plugin, marketplace, scope); … }`。屏幕不知道市场是 git clone，也不知道 `installed_plugins.json`。
- 名称解析：`name` 或 `name@market`；多个市场同名时拒绝并列出 `/plugin <verb> name@market` 候选。

### 6.6 tools —— 工具开关（`tools.rs` + `modules/tools.rs`）

- 打开：`/toolbox`（注意 `/tools` 已用于"工具输出显示方式"）。
- `Step::Switch { pattern, on }`，pattern 支持通配（如 `/toolbox off mcp__github__*`）；端口 `Tools { async list(); async switch(pattern, on) }`（`ToolCatalogSvc`）。面板列出模型此刻能调的工具、被人关掉的、以及这棵树压根没有的。

### 6.7 mcp —— MCP 服务器（`mcp.rs` + `modules/mcp.rs`）

- 打开：`/mcp`（无参数）或 `/mcp <server>`（`OpenMcpServer`，直接进详情）。
- **两级**：`List`（按来源分组）→ Enter → `Detail`（单台配置与诊断）；Esc 在两级意义不同（详情→列表，列表→关闭）。
- 动作 `mcp::Action`：`PauseAll, ResumeAll, Reconnect, Trust, Untrust, Login, Logout, Enable, Disable`；端口 `Mcp { async list(); async detail(server); async act(server, action); fn cancel() }`。
- 读取是异步作业（`McpReadJob`/`McpReadFlight`，Drop 时取消），进行中事件循环每 1 s 轮询（`mcp_needs_poll`）；阶段文字经 `McpPhaseSvc` 推送（`mcp_phase`）。支持在详情中粘贴（如令牌，`mcp_paste`）。
- 命令形式 `/mcp …` 在 `commands.rs::mcp()` 中实现（列服务器 `servers_now`、看工具 `tools_of`、状态措辞 `mcp_state_words`）。

### 6.8 rewind —— 回退（`rewind.rs` + `modules/rewind.rs`）

- 打开：**双击 Esc**（`Moment.escape_again`，`ESC_AGAIN_MS=1000`）、`/rewind`、`/undo`。
- 每个条目两行：**人说过的那句话** + **那一回合改动了什么**（"回到哪儿靠自己说过的话认，要不要回靠改了多少判"）。
- `Step::Go { turn, scope }`，`Scope`：`Conversation`（只回退对话）/ `Both`（连代码一起）——**待确认**是否还有仅代码一档（源码枚举只见这两个变体）。端口 `Rewind { async points(); async rewind(turn, scope) -> Done }`。回退在日志中是追加一条事实（ADR 0024），屏幕通过 `discard_after` 截断块、`Presentation::is_rewound` 标记。
- 只能对 lead 会话操作（`UndoLeadOnly`），回合运行中拒绝而非排队（否则"上一回合"会变成正在跑的这个）。

### 6.9 resume —— 恢复会话（`resume.rs` + `modules/resume.rs`）

- 打开：`/resume`（无参数；带 id 直接恢复）。骨架同 `/provider`：规则线、表头、边框搜索框（输入即筛）、会话列表（亮色标题 + 一行灰色元数据）、底部提示。
- `Step`：`Resume{id}`、`Delete{id}`；支持预览（`fetch_resume_preview`）。会话目录由 `ResumeSvc` 异步读盘提供。

### 6.10 bg —— 后台会话（`bg.rs` + `modules/bg.rs`）

- 打开：`/background`（别名 `/bg`），或宿主推送 `HostEvent::BackgroundChanged`。设计文档 `docs/plans/2026-09-25-bg-design.md` §四。
- 分组：`Needs input`（黄 `✱`）、`Working`、`Completed`（绿 `·`）；每行两列（名称按组内最宽对齐 + 摘要）；底部一个输入框（写任务新开，或就地回复选中项）。
- `Step`：`Stay, Close, Open{id}`（请求宿主 `Foreground`，无需停止当前回合；`Wake::Foreground/ForegroundFailed`，`pending_background_switch`）、`Start{task}`、`Tell{id,text}`、`Drop{id}`。
- 有自己的输入框并接管按键，因此 `displaces_composer` 为真。

### 6.11 sheet —— 底部单子（`sheet.rs` + `modules/sheet.rs`）

- `/agents`、`/cd`、`/diff`、`/view` 共用：两种页面——`Page::List`（挑一行：边框搜索框 + 列表）和 `Page::Doc`（从头读到尾：行号栏 + 正文）；`back` 支持从文档返回列表。
- `Step`：`Stay, Close, Chose(String)`；选中后派发对应命令，`pending: Option<u64>` 令牌保证慢命令（如 `/diff git`）的回话只落在"还是这张、还在等这一次"的单子上，等待期间再按回车不重复派发（`Host::sheet_key`、`settle_sheet_pick`）。

### 6.12 flow / wizard —— 多步流程（`wizard.rs` + `modules/flow.rs`）

- 用于引导（onboarding）与配对（pairing）。"步骤以数据形式到来"（`docs/plans/2026-09-19-remaining-gaps.md` 决策 5），本文件不认识"onboarding"这个词。
- 步骤类型：`Note`、`Choose(Vec<Choice>)`、`Type{placeholder}`、`Wait{skippable}`。
- 流程状态是 overlay 的；宿主每帧经 `show_flow` 画进 `Moment.flow`，`modules/flow` 只加规则线与表头。移除 `tui-panel-flow` 行时退化为盖在对话上的框（旧模态形态）。

### 6.13 overlay —— 模态（`overlay.rs`）

- "焦点是仲裁，不是组合"：`Overlays` 至多一个模态持有键盘。`trait Overlay { id; title; render(&Viewport); key(press) -> Step; scroll; set_scroll_limit; scroll_offset }`。
- 命令可返回 `Outcome::Open(Arc<dyn Overlay>)`；模态关闭结果经 `Wake::Chose(Option<String>)` 作为命令再次派发——"模态与键入命令到达同一实现"。

### 6.14 menu —— 斜杠菜单、提及菜单、右键菜单（`menu.rs`）

- `Slash`：键入 `/` 时显示的命令列表，带光标（需跨重绘保持），最多 `MENU_ROWS=10` 行；排序规则：名称与别名匹配优先于本地化描述匹配，常用命令在前、技能在后（测试 `the_menu_offers_what_people_use_first_and_skills_last`、`the_menu_ranks_names_and_aliases_before_localized_descriptions`、`chinese_code_review_keyword_finds_review`）。`Command::selecting(options)` 的命令（`/effort`、`/language`、`/browser`）在菜单内展开选项行，标出当前值。`Tab` 补全，需要参数的命令补全后留一个空格（测试 `tab_completes_a_command_that_takes_an_argument_and_leaves_a_space`）；`requiring()` 的命令选中后停在行上等参数。
- 提及菜单（`set_mention_menu`）：`@` 后的文件/目录（目录带分隔符便于继续输入，有数量上限）与会话；有页签（`menu_adjacent_tab`）。
- 右键菜单（`Menu`，`open_context_menu`/`open_selection_menu`）：锚定在指针所在格，对输入内容或选区的操作（复制、粘贴等）。
- 三者都画在布局**之上**，不改变任何模块的高度；悬停才开启指针运动报告（`MOUSE_MOTION_ON`）。

### 6.15 attach —— 图片附件（`attach.rs`）

- 字节存在 `attach.rs`，标签存在文本中，两者通过标记 `[Image #N]` 连接；发送时**校验**这种连接（退格删掉标记就不该还能发出图片）。历史中重新调出带标记的句子可恢复图片。
- 来源：`Ctrl+V`/`Ctrl+Alt+V`（`AttachImage`，读剪贴板图片；Windows 走 CF_DIB）、`/paste [path]`（`PasteFrom`）。模型不支持图片时 `images_reach_the_model` 拒绝，或经 VL 识别（`VlCaptionBlock`，期间用 `pending_echo` 先把用户的话画出来）。

### 6.16 search —— 历史搜索（`search.rs`）

- `Ctrl+R`：按词查找以前说过的话；历史跨本项目所有会话（`HISTORY_MOST=200`），在 slash 菜单打开时按下会先收起菜单。

### 6.17 shell / remote / qr / places / migration / setup

- `shell.rs`：`!cmd`——"手势归屏幕，跑归启动器"。
- `remote.rs`：手机/浏览器（共享出去的同一段对话）请屏幕跑一条命令（如状态、花费、改动文件），经 `RemoteSvc` → `Wake::Remote(line)` → `run_remotely`，结果回传。
- `qr.rs`：字符串 → 位图（登录 URL、配对码），属于表现层（决策 6）。
- `places.rs`：`/cd` 书签端口（`pin`/`unpin`），"最近去过"来自会话自身事实不另存。
- `migration.rs`：`/import` 的端口——其它 AI 编码 agent 留下的资产及其状态。
- `setup.rs`：本地 setup 端口，宿主负责扫描、二进制检查、配置编辑与确认安装，屏幕负责列表与确认单。

---

## 7. 斜杠命令完整清单

命令由行贡献（`CommandSet`），`Commands` 注册表按挂载顺序合并，后挂载的同名命令报错，除非在 `overrides()` 中声明。描述文字都是 i18n（`t(Msg::CmdAbout…)`），随 `/language` 即时切换（所以目录"每次调用时构建，而非 const"）。

### 7.1 `cmd-screen`（`ScreenCommands`，行 `tui-commands-screen`）

| 命令 | 参数 | 行为 |
|---|---|---|
| `/quit`（别名 `/exit`） | — | `Action::Quit`（运行中可能先确认，`ask_before_quitting`） |
| `/reasoning` | — | 切换推理块折叠（同 Ctrl+O） |
| `/tools` | `[full\|head\|each\|group]` | 工具输出显示方式（`SetToolOutput`；head 为前 20 行） |
| `/errors` | `[show\|hide\|toggle]` | 折叠/展开 `provider_diagnostic` 块 |
| `/showinject` | （参数见 `showinject()`） | 显示/隐藏系统注入块 |
| `/mouse` | — | 接管/归还鼠标（同 Ctrl+G） |
| `/raw` | — | 离开 alt screen，把对话打印到终端主屏（任意键返回） |
| `/read` | — | 阅读整段记录（`ReadTranscript`） |
| `/keys` | — | 显示当前键位（`Keys::describe`） |
| `/todo` | `[add <task>\|clear\|show\|hide]`（requiring） | 无参列出计划；add/clear 经 agent；show/hide 折叠面板 |
| `/team` | — | 折叠/展开团队面板 |
| `/paste` | `[path]` | 无参从剪贴板附图；有路径附文件图片 |
| `/config` | — | 打开设置面板 |
| `/theme` | — | 打开设置面板并定位到 `ui.theme` |
| `/provider` | — | 打开账号/模型面板 |

### 7.2 `cmd-session`（`SessionCommands`，行 `tui-commands-session`）

| 命令 | 参数 | 行为 |
|---|---|---|
| `/hooks` | `[list\|paths\|show <id>\|test <id>]` | 查看/测试钩子 |
| `/followup` | `[set <prompt>\|show\|clear]` | 回合后的自动跟进提示 |
| `/spec` | `[list\|pin\|unpin]` | 规格文档固定 |
| `/patch` | `<path>` | 应用补丁文件 |
| `/compact` | `[focus]` | 经 agent 句柄压缩上下文；回合运行中排队并提示；agent 不支持时拒绝 |
| `/cancel-all` | — | 取消所有进行中的工作（`client.cancel_all()`） |
| `/context` | `[prompt\|persona]` | 查看当前会话实际使用的系统提示词 / 人设全文 |
| `/agents` | — | 底部单子列出团队成员（含已停止），选中 → 隐藏命令 `/look <session>` |
| `/transcript` | — | 记录相关（**待确认**具体输出形式） |
| `/clear` | — | 新会话（宿主命令） |
| `/session`（别名 `/new`） | — | 同 `/clear` |
| `/fork` | — | 从当前会话分叉（仅 lead，参数非法时 `Usage: /fork`） |
| `/resume` | `[session-id]` | 无参打开恢复面板；有参直接恢复 |
| `/background`（别名 `/bg`） | `[task\|list\|<N>\|drop <N>]` | 无参把当前会话移到后台；带文字作为新后台任务；list/N/drop 查看、切换、丢弃 |
| `/review` | `[scope]`（requiring） | 在独立会话中运行代码评审（同 `/background` 路径，任务已填好）；无参评审工作区 |
| `/effort` | 选项菜单 | 推理强度档位（菜单内联展开，标出当前档） |
| `/undo` | `[turn]` | 回退（与 `/rewind` 同实现；仅 lead；回合中拒绝） |
| `/rewind` | `[turn] [scope]` | 打开回退面板或直接回退 |
| `/model` | `[model-id [effort]]` | 无参打开模型页；有参切换模型（可带强度） |
| `/autonomy` | — | 自治状态（空闲时说明 `AutonomyIdle`） |
| `/rename` | `<name>`（requiring） | 重命名会话 |
| `/diff` | `[file\|git]` | 无参：本 agent 改了什么（底部单子列表，首字母同 `git status`）；`git`：工作区状态；`<file>`：单文件 diff 文档 |
| `/mode` | `[plan\|ask\|edits\|auto]` | 切换权限模式（`mode_named`/`mode_word`） |
| `/cd` | `[dir\|pin [dir]\|unpin [dir]]` | 切换会话工作目录（展开 `~`；无参列出书签与最近目录；pin/unpin 整词匹配） |
| `/plan` `/build` `/auto` | — | `/mode` 的快捷名 |
| `/status` | — | 设置面板 Status 页 |
| `/cost` | — | 按模型列出花费（`cost_report`） |
| `/usage` | — | 设置面板 Usage 页 |
| `/mcp` | `[server\|…]` | 无参打开 MCP 面板；子命令见 `commands.rs::mcp()` |
| `/browser` | `status\|doctor\|enable\|disable\|reload\|help` | 浏览器能力管理（菜单内联选项） |
| `/language` | 选项菜单 | 切换界面语言 |
| `/reload` `/login` `/logout` | — | 经 `HostControl::call` 执行，完成后说明 |
| `/whoami` | — | 当前身份、详情与凭据存储位置 |
| `/think` | `[on\|off]` | 思考开关（模型无此开关时拒绝） |
| `/look`（隐藏） | `<session-id>` | `Action::LookAt`，`/agents` 选中时派发 |

### 7.3 `cmd-take-away`（`TakeAwayCommands`）

| 命令 | 参数 | 行为 |
|---|---|---|
| `/copy` | `[code [N\|all]]` | 复制最后一条回复，或其中第 N 个/全部代码块（`code_blocks` 解析围栏） |
| `/save` | `<filename>` | 把会话导出为 Markdown（`as_markdown`） |
| `/view` | `[path]` | 无参列出文件挑一个；有参以只读文档打开（上限 8 MiB、1000 行、单行 2000 字符） |

### 7.4 其它命令集

| 集合（id / 行） | 命令 | 行为 |
|---|---|---|
| `cmd-plugin` / `tui-commands-plugin` | `/plugin [install\|update\|uninstall\|trust\|untrust\|marketplace …] [name[@market]] [--scope]` | 无参打开插件面板；有参执行同样操作 |
| `cmd-tools` / `tui-commands-tools` | `/toolbox [on\|off <pattern>]` | 无参打开工具面板；有参开关工具（支持通配） |
| `SetupCommands` / `tui-commands-setup` | `/setup [args]` | 在从未运行过的机器上展开种子技能、Reload，再把名字交给 agent；`overrides` 接管 agent 的同名命令 |
| `ImportCommands` / `tui-commands-import` | `/import` | 底部单子列出其它 agent 遗留资产与状态（`MigrationSvc`） |
| `HelpCommands` / `tui-commands-help` | `/help`（别名 `/guide`） | 列出所有 `in_help()` 的命令；最后挂载，因为它要列出其它命令 |
| `AgentCatalogCommands` / `tui-commands-agent` | 动态 | 来自 agent 的 `AgentDescription.commands`；技能类命令放在 `hidden()`（可派发但不占菜单前列）；`starts_turn` 决定是否开回合；拼写提示 `skill_spelling_notice` |

### 7.5 来自 agent 目录的命令（动态，**待确认**完整清单）

`tui-commands-agent` 挂在屏幕与会话命令之后，"a name one of those already has stays theirs"。根据 `docs/handoff-tui-*.md`，宿主侧提供（或曾提供）的命令包括：`/goal`、`/loop`、`/skills`、`/schedule`、`/openrouter`、`/upgrade`（仅提示）、`/proxy`（三档 + Reload）、`/onboarding`（原 `/welcome`）、`/webui`、`/sync`、`/app`、`/desktop`、`/worktree`、`/view` 等；`/mascot` 已删除，开发命令仅保留 `/effort`（ADR 0022）。具体以宿主 `describe()` 返回为准。

### 7.6 非斜杠的输入前缀

| 前缀 | 行为 |
|---|---|
| `!cmd` | 本机执行（`ShellSvc`），无端口时作为普通消息发给模型 |
| `$name` / `¥name` | 改写为 `/skills name …`（仅当技能已知；保留后续 `$`/`¥` 引用交由网关校验） |
| `@path` | 文件/会话提及菜单 |
| 回合中普通文本 | 进入 steering 队列；`Ctrl+X` 立即打断并发送 |

---

## 8. 核心类型与签名速查

```rust
// command.rs
pub struct Command { name, about, takes: Option<..>, aliases: &'static [&'static str],
                     options: Vec<CommandOption>, require_arg: bool, secret_args: bool, args_requirement }
impl Command { said(name, about); said_taking(name, takes, about); requiring(); taking_a_secret();
               selecting(options); with_aliases(&[..]); matches_prefix; answers_to; display_name; menu_row }
pub trait CommandObserver { fn ran(&self, run: &CommandRun<'_>); }   // 命令执行观察者（如历史记录）
impl Commands { new; observe; add; remove; all; help_listed; matching(prefix); find(name); starts_turn(line) }

// 面板 Step 汇总
bg::Step        { Stay, Close, Open{id}, Start{task}, Tell{id,text}, Drop{id} }
mcp::Step       { Refresh, Stay, Close, OpenDetail{..}, Act{..}, Cancel, … }
tools::Step     { Stay, Close, Switch{pattern,on} }
rewind::Step    { Stay, Close, Go{turn, scope: Scope{Conversation, Both}} }
resume::Step    { Stay, Close, Resume{id}, Delete{id} }
plugins::Step   { Stay, Close, Install{..}, Update{..}, Uninstall{..}, Trust{..}, Untrust{..}, AddMarket{..}, … }
providers::Step { Stay, Close, Use{..}, SaveAccount{..}, DiscoverDraft{..}, SaveModel{..}, SaveModels{..}, … }
settings::Step  { Stay, Close, Set{id,value}, Reset{id} }
sheet::Step     { Stay, Close, Chose(String) }
ask::Step       { Stay, Deliver(Vec<Option<Reply>>) }
wizard 步骤     { Note, Choose(Vec<Choice>), Type{placeholder}, Wait{skippable} }
```

统一模式：`Stay`（按键被消化、无副作用）/ `Close`（关闭）/ 业务变体（交给 `Tui::apply_xxx_step` 调端口，结果再 `Host::show_xxx` 回填）。

---

## 9. 关键流程

### 9.1 输入一条斜杠命令

```mermaid
sequenceDiagram
  participant K as 按键
  participant T as Tui::act
  participant H as Host
  participant C as Commands
  participant S as CommandSet
  K->>T: Insert('/')...
  T->>H: refresh_menu() → set_menu(Slash)
  K->>T: Enter
  T->>T: slash_menu_key / take_command
  T->>C: find(name) / starts_turn(line)
  T->>S: spawn_command → run(name,args,ctx)
  S-->>T: Outcome
  alt Said/Refused
    T->>H: say()/say_refused() → CommandSaid 块
  else Do(Action)
    T->>T: Wake::Act(action) → act()
  else Open(overlay)
    T->>H: overlays.open → 关闭时 Wake::Chose → run_command
  end
```

`Host::echo_command` / `remember_command` 把命令行回显并写入历史。远端命令走 `run_remotely`，回合中有的命令会排队（`run_command_quietly` / `turn_running`）。

### 9.2 面板打开与让位

```text
Action::ToggleX ─► Tui 刷新数据（端口 async）─► Host::show_x → Moment.x_panel = Some
下一帧：panel_is_up → status 0 行；displaces_composer（部分面板）→ tip/input 0 行
         TAIL 中 x 模块 render，Hits.x = rect
按键：Tui::run guard host.x_open() → run_x_key → x::key → Step → apply_x_step
Step::Close → Moment.x_panel = None → composer/status 恢复
```

### 9.3 双击 Esc → 回退

```text
Esc#1: Action::Escape → 有面板则关面板 / 有选区则清除 / 否则 arm escape_again（ESC_AGAIN_MS=1000）
Esc#2（1 s 内）: toggle_rewind_panel → refresh_rewind（RewindSvc.points）→ 面板
Enter: Step::Go{turn, scope} → apply_rewind_step → port.rewind → Stream::discard_after + RewoundBlock
```

---

## 10. 配置与环境变量（面板相关）

- `Screen.mascot`（`--mascot`）→ 启用 `tui-panel-mascot`；`Screen.mouse`；`Screen.theme`；`Screen.scrollbar`（默认 `hidden`）；`Screen.wrap_diff`（默认 true）。
- 行配置 `[ui-tui2]`：`scrollbar`、`wrap_diff`（`deny_unknown_fields`）。
- `[[remove]] id = "tui-panel-…"` / `[[insert]] name = "…"` / `[[patch]] id = "tui-brand"` 控制面板与品牌。
- 自定义换行键：`parse_newline_bindings("Alt+J, ctrl+j")`（来自设置，**待确认**配置键名）；提问编辑键 `parse_question_edit_key`。
- `ATOMCODE_THEME`（`/theme` 面板项的环境覆盖）。

---

## 11. 持久化 / 协议

- 面板状态全部在 `Moment`（内存，不持久化）。
- 持久化动作都经端口落到宿主：设置文件、provider 配置、插件安装、工具开关、MCP 信任、书签、会话删除。
- 会被记录为事实的只有：用户消息、提问与回答（`Asked`/`Answered`）、回退（追加一条事实）、模式变更等；**密码与 API key 永不**。
- 后台会话、foreground 切换、会话替换都是 `HostControl` 调用 + `HostEvent` 通知。

---

## 12. 扩展点

1. **新面板**：实现 `View`（`render` 纯函数、`height` 返回 `Hug`），写一个 Plugin 行注册到 `ModulesSvc`，用 `LayoutOp::Show` 放上屏幕——"No edit here"。但若要成为 TAIL 中"干活"的面板，需要改 `host::TAIL`、`HELD`、`panel_is_up`/`displaces_composer`、`Hits` 与 `plugin.rs` 的按键 guard（见陷阱）。
2. **新命令**：实现 `CommandSet` 并挂一行；用 `overrides()` 接管已有名字；用 `hidden()` 提供可派发但不展示的命令；用 `selecting()` 提供菜单内联选项。
3. **新键位**：实现 `Keymap`，挂在 `tui-keys-default` 之后并在 `overrides()` 中列出接管的键；或 `[[remove]] id = "tui-keys-default"` 完全替换。
4. **端口**：通过 `launch::Ports` 或 `ctx.provide::<XxxSvc>()` 提供 settings/providers/plugins/tools/mcp/rewind/resume/shell/remote 等实现。
5. **品牌/开场**：`[[patch]] id = "tui-brand"`、`tui-panel-welcome`。
6. **位图面板**：经 `RastersSvc` 写 `Raster`，启用 `tui-panel-raster`。

---

## 13. 错误语义

- 无端口：命令保留并 `Refused`（"服务不可用 / 面板在哪"），面板不打开。
- 宿主错误：`commands::refusal(HostError)` 统一措辞。
- 过期结果：探测按 `probes` 计数、sheet 选中按 `pending` 令牌、后台切换按 `background_switch_requests`、recap 按 `recaps` 计数——**迟到的回答被丢弃而非显示**。
- 运行中不允许的操作（`/undo`、`/fork` 等）明确拒绝而非排队；`/compact` 例外（排队并提示）。
- 命令参数错误给出用法（如 `Usage: /fork`、`LookWhichSession`）。

---

## 14. 测试与判据

- 模块级：`tui_conformance!(view X)` / `tui_conformance!(producer X)` 为每个模块提供同一组性质测试。
- 命令：`command.rs` 中 `a_path_that_begins_with_slash_is_not_a_command`、`a_real_command_shape_is_a_command`、`an_alias_is_one_annotated_row_that_resolves_to_its_command`、`two_rows_claiming_one_name_is_caught_at_mount`、`the_menu_is_sorted_and_prefix_filtered`、`unmounting_a_row_takes_its_commands_with_it`、`a_set_that_is_not_this_builds_own_rides_in_the_menu_and_not_in_help`。
- 键位：`function_keys_can_be_bound_except_when_an_existing_action_owns_them`、`custom_newline_is_transactional_and_can_be_reset`。
- 端到端（`tests/e2e.rs`，Headless 终端 + 树宿主）：`a_startup_warning_is_drawn_after_the_welcome`、`ctrl_r_over_a_slash_menu_takes_the_menu_down`、`tab_completes_a_command_that_takes_an_argument_and_leaves_a_space`、`the_question_panel_picks_by_key_and_by_pointer_and_confirms_the_lit_row`，以及大量插件/提供方/模式相关的假端口（如 `start_with_mode_host`）。
- 语言：默认中文跑一遍，`tests/language.rs` 英文再跑并断言不同。

---

## 15. 设计要点与陷阱

1. **"面板是一行"与"宿主硬编码面板"的张力**：rows.rs 宣称第三方加面板"无需修改这里"，这对普通 View 成立；但 TAIL 内的交互面板在 `host.rs`（`TAIL`、`HELD`、`panel_is_up`、`displaces_composer`、`Hits` 的十几个字段、`compose` 中的 `if id == …`）和 `plugin.rs`（按键/粘贴 guard 链、`run_x_key`、`apply_x_step`）中都被逐个点名。新增一个交互面板约需改 6~8 处。
2. **单一谓词纪律**：面板列表、composer 成员列表都只写一次；注释反复警告"两个列表会在第三个面板加入的那天分道扬镳，症状是 composer 画在了面板下面"。
3. **`/tools` vs `/toolbox`**：`/tools` 属于屏幕（工具输出折叠模式），`/toolbox` 才是工具开关面板——历史包袱导致的命名。
4. **`tui-commands-setup` 在 SCREEN 中插入两次**（连注释一起重复），疑似复制错误，**待确认**是否被去重。
5. **密码与 API key 的通道**：任何会被克隆到 `Moment` 的东西都对所有模块可读，因此凭据必须走 `Host` 上的私有字段或 `secret.rs`，只把长度放进 `Moment`。
6. **过期回答的防护**无处不在（令牌、计数器、generation）——异步端口 + 可关闭面板的组合必然出现"回答到达时面板已不是那个面板"。
7. **鼠标交还终端**会让滚轮变方向键（`ArrowBurst`），需要按速度区分；历史导航因此改用 Ctrl+P/N 为主。
8. **团队面板键盘归属**：指针悬停只点亮行，`Tab` 才交出键盘——防止"鼠标划过就丢字"。

---

## 16. 对 OpenTMD（Go 同类项目）可借鉴之处

OpenTMD 的 TUI 在 `internal/tui`（Bubble Tea），已有 `/plan`、`/build`、`/goal`、`/loop`、`/compact`、`/remember`、`/skills` 等命令，且"新斜杠命令需改 slashCommands、handleSlash、/help 文本和文档四处"。可借鉴：

1. **命令注册表 + Outcome**：定义
   ```go
   type Command struct{ Name, About, Takes string; Aliases []string; Options []Option; RequireArg bool }
   type CommandSet interface{ ID() string; Commands() []Command; Run(ctx, name, args string) Outcome }
   type Outcome struct{ Said, Refused string; Do Action; Open Overlay }
   ```
   `/help` 与 slash 菜单由注册表生成，挂载时检测重名——把"改四处"降为"加一个 Set"。
2. **"命令与按键共享实现"**：命令返回 `Do(Action)`，再交给与按键相同的 `act()`；如 `/plan` 与 Shift+Tab 同为 `CycleMode`/`SetMode`。
3. **面板从底部升起替代 composer**：OpenTMD 的审批（permission `RequireApproval`）、`/memory`、`/skills` 列表可做成底部面板，打开时输入框让位；用单一谓词 `displacesComposer(m)` 判断。
4. **统一 Step 模式**：每个面板 `Key(press) Step`，`Step` 只有 `Stay/Close/业务变体`，由主循环调用端口执行，结果回填 Model。便于测试（纯函数按键 → Step 断言）。
5. **审批按键绑定到具体帧**：给审批面板加帧序号，按键时校验仍是同一帧，防止用户对着刚刷新的旧提示按下"允许"——OpenTMD 的 `-y` 之外的交互审批值得加这层保护。
6. **Steering 队列面板**：回合中输入不立即开新回合，而是排队并在下一个工具调用边界注入；用一个小面板显示"已发送未生效"的消息，`Ctrl+X` 立即打断发送。OpenTMD 的 `runLoop` 顺序执行工具，天然有轮次边界可注入。
7. **双击 Esc 打开回退面板**：每条显示"用户原话 + 本回合改动文件数"，支持"只回退对话 / 连代码一起"两档；与 OpenTMD 的会话 JSON 持久化结合，回退可实现为追加一条"rewound to N"事件而非删除。
8. **密钥不进 Model**：OpenTMD `login` 输入 API key 时只在私有字段保存，Model 中仅存长度。
9. **todo 面板复用工具的折叠函数**：TUI 显示的任务列表与工具内部状态用同一个 reduce 函数，回放与实时一致。
10. **过期结果丢弃**：所有异步面板请求带递增 token，回调时比对，避免旧结果覆盖新面板。
