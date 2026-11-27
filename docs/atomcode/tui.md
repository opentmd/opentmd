# 全屏终端 UI（atomcode-tui）

> 产品唯一的终端 UI，也是它自己的一棵 plexus 树。它**不建**自己驱动的 agent：宿主交给它一个 `HostConnection`（句柄协议 + 宿主控制）。时间与空间是两条被类型系统守着的不变量。

crate 入口：`crates/atomcode-tui/src/lib.rs:1-40`。

## 1. 两条不变量

| 不变量 | 含义 | 强制手段 |
|---|---|---|
| **时间** | 人看到的不可逆。块打开为 `Live`，live 期间可变，`settle` 一次之后**内容**冻结，只有**呈现**（折叠、隐藏、重排）能变。顺序只能追加 | 类型系统：拿不到 settled 块的 `&mut` |
| **空间** | 一帧是**为一个 realm 合成**的：区域树说每一块画在哪 | `El` 布局原语 + 越界检查 |

`docs/adr/0004`（流是不可逆的块序列）、`0006`（全屏而非行内）、`0007`（布局是带一套 op 的日志状态）、`0025`（块可按终端能力改变形状）。

## 2. 模块地图

| 文件 | 职责 | 关键类型 |
|---|---|---|
| `surface.rs`（3968 行） | "帧画在哪、输入从哪来"的唯一缝 | `trait Surface`、`Input`、`Key`/`Mods`/`KeyPress`、`Terminal`、`Headless` |
| `frame.rs` | 一帧的数据结构与测量 | `Frame`、`Placed`、`Rect`、`Style`、`Color`、`Span`、`Line` |
| `el.rs`（1464 行） | 布局原语（从 React 借的小核心，无 hooks、无虚拟 DOM） | `El`、`Dir`、`Constraint`、`Item` |
| `region.rs` | 只有 14 行：`pub use El as Region` 的别名 | — |
| `layout.rs` | 区域树的**状态**（可被 op 补丁/撤销） | `Layout`、`Side`、`LayoutOp::{Show,Hide}` |
| `block.rs` | 不可逆流：块、单向生命周期、唯一能写它的句柄 | `BlockId`、`Coord{turn,step}`、`ContentHash`、`trait Content`、`Slot`、`Settled`、`Stream`、`StreamWriter`、`ShapeCaps` |
| `module.rs` | 两种模块与两个注册表 | `trait View`、`ViewObject`、`Mounted`、`trait Producer`、`Modules`、`Height{Fixed,Hug,Fill}` |
| `host.rs`（18190 行） | 唯一持有"没人能拥有的四件事"：surface、事件循环、布局仲裁、焦点 | `Host`、`Showing{Open,Folded,Hidden}`、`Presentation`、`TAIL`、`HELD` |
| `plugin.rs`（18981 行） | 面板/命令/键位的**服务槽** | `SurfaceSvc`、`ModulesSvc`、`LayoutSvc`、`CommandsSvc`、`KeysSvc`、`BrandSvc`、`ConnectionSvc` |
| `rows.rs` | "能力 = 一行"的落地：`SCREEN` 常量 + `catalog()` + `panel!` 宏 | `SCREEN`、`catalog()`、`panel!` |
| `commands.rs` | 命令集，一行一个集合 | `CommandSet`、8 个 catalogue |
| `keymap.rs` | 键位表，挂载即绑定，冲突直接报错 | `trait Keymap`、`Keys`、`Default_` |
| `caps.rs` | "这台终端能干什么"的纯值 | `Caps`、`Colors`、`Graphics` |
| `width.rs` | 唯一算"多少 cell"的地方（`unicode-width` 权威） | — |
| `raster.rs` | cell 网格位图（每格码点+前景+背景），不是图形协议 | `Raster`、`Rasters`、`RastersView` |
| `terminal_image.rs` | 只画不参与文本的真图形（mascot） | kitty/sixel/iTerm2 协议 |
| `ansi.rs` | `Frame` → 字节 | `encode_with`、`encode_rows` |
| `markdown/` | 结构化渲染成 `Line`/`Span`（不是 ANSI 串） | fenced code / inline / 强调 / 标题 / 列表 / 引用 / 链接 / 表格 |
| `diff.rs` | unified diff → 带行号着色的行 | `Kind{Add,Del,Context,Separator}` |

容易认错的三处：

- `region.rs` **不是实现**，真正的布局引擎在 `el.rs`；
- `attach.rs` 与"接入 agent"无关，是 composer 的**图片附件**与 `[Image #N]` 标记；
- `history.rs` 不是输入历史，是 transcript 的**状态种子**（只保留 todo 调用、注入、回合骨架，丢掉正文）；输入历史在 `moment.rs`。

另外 `plugin.rs`（行与服务槽）、`plugins.rs`（插件市场数据与端口）、`modules/plugins.rs`（插件面板绘制）是三样东西。

## 3. Block 生命周期

状态机只在 `block.rs`：

```rust
enum Slot { Live(Block, LiveCache), Settled(Settled) }   // block.rs:298-303
```

转移只由 `StreamWriter` 触发：`open`（`:696`，从计数器取 id、push `Live`）、`emit`（`:714` = open + settle）、`settle`（`:732`）、`settle_all`（`:755`）。

| 阶段 | 能做什么 |
|---|---|
| `Live` | `amend(id, content)` 整体替换，条件：还 Live 且是自己的 producer（`:723-729`）；`tool_progress` 也只能 amend 自己的 live 块 |
| `Settled` | 内容不可变；只缓存 `(width, ShapeCaps, rows)` 的行数，`rows_at` 命中返回 `None` 表示不用重渲（`:458-469`） |

`settle` 是**幂等**的，且只对本 producer 的块生效：别人的块返回 `false`，不 panic、不静默写（`:732-752`）。`settle_all` 在回合结束时一次遍历完成，避免 O(n²)。

**可变的是呈现，不是内容**：折叠/隐藏/换宽度重排都记在 host 的 `Presentation` 里，不在块上——所以"折叠不改内容"是结构性事实。

内容指纹 `ContentHash`（FNV-1a，跨进程稳定）只依赖"说了什么"，不依赖宽度、主题、折叠、时钟（`block.rs:57-80`、`Content::content_hash`）。

顺序只增：id 在 `open` 时分配、永不复用；历史只能用 `prepend_history` 插到 opener 之下，且断言全部是 settled。

## 4. 一帧怎么合成

```text
区域树（Layout/El）
  └─► Host::compose(size)                  // host.rs:6892
        ├─ 按区域树取 rect
        ├─ 按名查注册表（views / producers）
        ├─ 让模块画（View::render 取 &State，签名上禁止副作用）
        ├─ 越界检查（Frame::containment_violations，debug 构建每帧跑）
        └─► Frame
              └─► ansi::encode_with(frame, caps)   // ansi.rs:589
                    └─► Surface::present           // Terminal / Headless
```

`Settled` 块之所以能便宜地重排，就是因为只有行数被缓存、内容已经恒定；`Live` 块有 `CachedRender`，复用条件是"同宽度同 caps 且新文本以旧文本为前缀"，否则整块重渲（`block.rs:416-452`）。

## 5. 面板 = 一行

`rows.rs:51-211` 是一段 TOML 片段 `SCREEN`，逐行 `[[insert]] name = "tui-panel-*"`；`catalog()`（`rows.rs:216-244`）把它们登记进 registry；宏 `panel!`（`rows.rs:251-277`）把"一个面板一行"压成一行代码：

```rust
panel! {
    // inject = ["tui-modules"]
    // apply: mods.add_view(Mounted::<View>::new()); ctx.effect(remove_view)
}
```

`SCREEN` 里的面板行：`tui-panel-status`、`-input`、`-live`、`-tip`、`-sheet`、`-flow`、`-raster`。手写行：`WelcomePanel`、`TranscriptPanel`、`MascotPanel`、`TeamPanel`、`TodoPanel`、`SteeringPanel`、`AskPanel`、`BrandRow`（`tui-brand`）、`DefaultKeysRow`、`AgentCatalogCommandsRow`、`HelpCommandsRow`。

命令集也是行：`tui-commands-screen/session/plugin/setup/import/tools/take-away/agent/help`（`rows.rs:154-210`）。

`modules/` 下 23 个文件（含 `mod.rs`）：

| 模块 | 面板 |
|---|---|
| `transcript.rs` | 会话本身，是 **producer**（"one producer, six kinds of block"） |
| `welcome.rs` | 开场块，producer |
| `status.rs` | 顶部状态行；**另含 `Mascot` 视图** |
| `input.rs` | 输入行 + 换行 + 斜杠菜单 |
| `live.rs` | composer 上方的 live 行（耗时/花费） |
| `tip.rs` | composer 上方的保留提示行 |
| `steering.rs` | 回合中已打未发送的话 |
| `todo.rs` | 任务清单 |
| `team.rs` | 团队条 |
| `ask.rs` | 提问面板 |
| `bg.rs` | 后台会话 |
| `mcp.rs` | MCP（列表 + 单台诊断两级） |
| `plugins.rs` | 插件（市场/已装/作用域） |
| `providers.rs` | provider 账号与模型 |
| `resume.rs` | 恢复会话 |
| `rewind.rs` | 回退 |
| `settings.rs` | 设置 |
| `tools.rs` | 工具面板 |
| `sheet.rs` | 底部单子/长文（`/agents`、`/cd`、`/diff`、`/view`） |
| `flow.rs` | 多步流程（引导/配对） |
| `raster.rs` | cell-grid 位图窗格 |
| `chrome.rs` | **不是面板**，是面板共用的绘制原语 |

一处重要分工：`bg/mcp/plugins/providers/resume/rewind/settings/tools` 这 8 个面板的行**不在 `rows::SCREEN`**，由启动器（`atomcode-cli` 的 `tui_bg.rs`、`tui_mcp.rs`、`tui_plugins.rs`、`tui_providers.rs`、`tui_resume.rs`、`tui_rewind.rs`、`tui_settings.rs`、`tui_tools.rs`）挂——因为它们需要宿主侧的端口。

落位：骑流尾的模块列在 `host::TAIL`（`host.rs:8361`，14 项），其中"人在里面干活"的 11 项在 `HELD`（`host.rs:8382`）；composer 三个（live/tip/input）由 `host::composer()` 写位置而不是 `Show` op。

## 6. 命令与键位

命令是**注册表**，不是 match 大块：

- `CommandSet` trait（`command.rs:299-340`）：`id` / `commands` / `hidden` / `starts_turn` / `in_help` / `overrides` / `run`；
- `Commands` 注册表（`command.rs:424`），`add` 冲突即错（`:447`），有 `MOST_USED` 排序表；
- `Command`（`command.rs:25-72`）带 `aliases` / `takes` / `options` / `require_arg` / `secret_args`。

静态命令合计 **61 条可见 + 1 条 hidden**（`look`）：

| 命令集 | 条数 | 例子 |
|---|---|---|
| `ScreenCommands` | 15 | quit/exit、reasoning、tools、errors、showinject、mouse、raw、read、keys、todo、team、paste、config、theme、provider |
| `SessionCommands` | 38 | hooks、followup、spec、patch、compact、context、agents、transcript、clear、fork、session、resume、background、review、effort、undo、rewind、model、autonomy、rename、diff、mode、cd、plan、build、auto、status、cost、usage、mcp、browser、language、reload、logout、login、whoami、think |
| `TakeAwayCommands` | 3 | copy、save、view |
| `Help` / `Setup` / `Import` / `Tool` / `Plugin` | 各 1 | help、setup、import、toolbox、plugin |

另有 `AgentCatalogCommands` 是**动态**的：命令来自 agent description 的 `d.commands`；非 skill 的列出，skill 的进 hidden 供 `/skills` 二级菜单。

`/help` 的行数 = 注册表里所有 `help_listed()` 的条数 + 表头一行，并有测试断言 `text.lines().count() == c.all().len() + 1`——没有写死总数。

键位（`keymap.rs`）：`trait Keymap`（`:432-445`）+ `Keys`（`:453`）；挂载即绑定，**冲突直接报错而不是 last-write-wins**（`:466-493`）。默认表 `Default_` 由 `DefaultKeysRow` 挂上。

## 7. 与 agent 的连接

只用 `atomcode_host_api::HostConnection`（`launch.rs:14`、`plugin.rs:28`）：

```rust
HostConnection { session, commands, events, control }   // plugin.rs:1860-1868
```

- **上行**（屏幕 → agent）：`atomcode_kernel::event::AgentCommand` 经 `mpsc::UnboundedSender`（`plugin.rs:211-214`、`:296-299`）；
- **控制面**：`HostControl::call(HostCommand) -> Result<HostReply, HostError>`；
- 屏幕侧客户端 `AgentClient`（`plugin.rs:203`）用 `addressed()`（`:275-284`）决定发 root 还是包成 `AgentCommand::To{session}`；
- `ConnectionSvc`（服务名 `agent-connection`）由启动器提供；没有这个服务的树，前端无从连接。

前端用到的类型清单：`HostConnection`/`HostControl`/`HostCommand`/`HostReply`/`HostError`/`HostEvent`、`AgentCommand`/`AgentEvent`/`CommandId`/`RequestId`、`AgentDescription`/`AgentStatus`、`Committed`/`LoggedEvent`/`SeqNo`、`seams::{UiSvc, UserInterface}`。

`launch.rs` 的入口（宿主侧）：

```rust
pub fn catalog() -> PluginRegistry
pub fn catalog_with(extra: &[Arc<dyn Plugin>]) -> PluginRegistry
pub fn tree(screen: &Screen, extra: &[&str]) -> Result<ConfigTree, String>
pub async fn mount(screen, extra, connection) -> Result<Mounted, String>
pub async fn mount_with(screen, extra, plugins, ports, connection) -> Result<Mounted, String>
pub async fn run(screen, connection, initial) -> Result<(), String>
pub async fn run_with(...) -> Result<(), String>

pub struct Screen { headless, mascot, theme, mouse, scrollbar, wrap_diff }
pub struct Ports  { migration, settings, providers, plugins, setup, dirs }
pub struct Mounted{ app, ui }
```

## 8. 没有 tty 也能驱动

这是这个 crate 最值钱的性质：**端到端测试在无 tty、无模型、无人之下驱动整个 UI**。

1. `Surface::take_input() -> Option<Receiver<Input>>`：真终端返回 `None`（自己读 tty），`Headless` 返回由测试喂的 channel——这就是"无人可跑"的机制来源。
2. `Headless`（`surface.rs:433`）：`present` 只记录帧、保留**全部**帧而非最后一帧（`:611-626`）；脚本化输入 `type_line`/`type_text`/`press`/`paste`/`arrows`/`resize`；静默判定 `settle(quiet_for, limit) -> bool`，**超时返回 `false`，调用方必须失败**（`:585-605`）。
3. `--audit`：`launch::audit(&Screen) -> Result<Vec<Finding>, String>`（`launch.rs:276-294`），内部 `app.audit_with(&["ui","tui-modules","tui-commands","tui-agent-client"], &["agent-connection"])`；CLI 侧 `--tui --audit` 以 80×24 headless 起 App 并打印/给退出码（`crates/atomcode-cli/src/main.rs:1779-1806`）。
4. `--demo`：`launch::demo(size)`（`launch.rs:300-347`）用 headless surface 起真 App，把 `conformance::facts()` 逐条 `host.absorb_logged`，填一行中文输入，`host.compose(size)` 后检查 `containment_violations()`，再 `ansi::encode_with` 打印——一台没有终端的机器也能看一帧。
5. `conformance.rs` 给每个模块一份免费的一致性子测试：`facts()`（一份包含所有尴尬情境的代表性对话）、`probes`（已知会违规的负样本）、`check_view`/`check_producer`、`tui_conformance!` 宏。它在非 test 构建里也存在，因为 `--demo` 用它的 `facts()`。
6. 测试二进制：`tests/e2e.rs`（11707 行，四条非确定性来源逐一消除：replay fixture 模型 / 录制终端 / 脚本键盘 / `settle` 超时即失败）、`tests/guards.rs`（读源码禁止某些东西回来）、`tests/language.rs`（中英各画一遍并断言确实不同）。

## 9. 终端能力与自适应

- `caps.rs` 是**注入**而不是在 `render` 里探测（`:16-22`）：`Caps { colors: Colors, graphics: Graphics, … }`；字形降级发生在 paint 时。探测本身在 surface 层（`surface.rs:2532`）。
- `width.rs` 以 `unicode-width` 为权威；East-Asian ambiguous 双宽由一个全局开关控制，由 surface 设置。
- `raster.rs` 是 **cell 网格位图**（ADR-0027），不是终端图形协议；`MAX_COLUMNS = 128`。
- `terminal_image.rs` 才是真图形：图片字节从不进 span，按 `Graphics` 选协议，mascot 帧间隔 800ms。

## 10. 交互面

| 模块 | 作用 |
|---|---|
| `ask.rs` | 提问的队列/按键/记录词（不画；绘制在 `modules::ask`） |
| `menu.rs` | composer 的上下文菜单：在指针所在格弹出，**覆盖而不挤压布局** |
| `overlay.rs` | 模态：唯一能抢键盘的东西，焦点是仲裁而非合成；剩流程型模态（引导/配对），列表型归 `sheet` |
| `sheet.rs` | 底部单子/长文：数据与按键在这里，绘制在 `modules::sheet`，选中结果走 `Step` 由宿主派发成命令 |
| `wizard.rs` | 多步表单的形状（步骤是数据，不认具体业务） |
| `search.rs` | `Ctrl+R` 反向搜索，规则六条（空查询不显示、Enter 只接受、Esc 还给草稿…） |
| `moment.rs` | 输入历史与草稿（跨会话合并 `history_grew_older`） |

## 11. 扩展一个面板的步骤

1. 在 `modules/` 加一个实现 `View`（或 `Producer`）的模块，`render` 只取 `&State`；
2. 在 `modules/mod.rs` 注册；
3. 需要落位的写进 `host::TAIL` / `HELD`（骑流尾的那些）；
4. 在 `rows.rs` 用 `panel!`（或在 CLI 的 `tui_*.rs` 里，如果它需要宿主端口）挂一行，起一个 `tui-panel-*` 的 id；
5. 加 `tui_conformance!`——免费拿到整份"尴尬情境"测试；
6. 命令/键位也各是一行（`commands!` / `keymap!`），冲突会在挂载时报错而不是悄悄覆盖。

`gates/tui-layers.sh`、`tui-i18n.sh`、`tui-string-slice.sh`、`tui-test-count.sh`、`tui.sh` 是这一层的额外门禁：分层、字符串本地化、字符串切片安全、测试数量基线。
