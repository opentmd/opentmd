# AtomCode TUI 架构（atomcode-tui）

## 概述

`crates/atomcode-tui` 是 AtomCode（源码版本 5.2.8）的全屏终端前端，约 14.6 万行 Rust（含约 2000 个测试，基线文件 `gates/tui-test-count.baseline` 记为 1976）。它自身是一个**独立的 App**（ADR 0022 §3）：持有 surface（终端/无头记录器）、面板模块、斜杠命令注册表、键位表和布局；agent 所在的 App 属于宿主，屏幕只通过 `atomcode_host_api::HostConnection`（协议句柄 + `HostControl`）与之对话。

核心渲染模型可以概括成四句话：

1. **对话是一条不可逆的块序列**（`block::Stream`，ADR 0004）：生产者（Producer）把日志事实折叠成 `Block`，块从 `Live` 变为 `Settled` 后不可再改，"不可再改"由类型与借用规则强制，而不是靠约定。
2. **屏幕其余部分是纯函数视图**（`module::View`）：`render(&State, &Viewport)` 是关联函数，拿不到 `Context`、服务句柄或时钟；时间、能力、面板状态全部经由 `Moment`（每帧克隆一份的环境快照）注入（ADR 0008）。
3. **布局是一棵 `El` 树**（`el.rs`，ADR 0022 §8 之后唯一的布局引擎），模块提出高度请求（`Height::Fixed/Hug/Fill`），由宿主 `Host::compose` 仲裁；"可调布局"已被整体删除，只剩 `LayoutOp::Show/Hide`。
4. **一切都是字符格**：`Frame` 由带 `Role` 颜色的 `Span` 组成，到 `ansi::encode_with` 时才按测得的调色板解析颜色、做字形降级和行级 diff；位图（ADR 0027）也是字符格，不走 Sixel/Kitty（仅吉祥物 PNG 是唯一的"绘制期"图形例外，见 §9）。

本文按"块序列 → 视图模块 → 布局 → 帧合成 → 编码 → 事件循环 → 输入 → 主题/能力 → markdown → 宿主/插件契约"的顺序展开。面板与斜杠命令的逐项说明见姊妹篇 `31-tui-modules-and-commands.md`。

---

## 1. 职责定位

| 关注点 | 归属 | 说明 |
|---|---|---|
| 会话事实（消息、工具调用、提问） | 宿主 App（agent） | 屏幕只读 `LoggedEvent`，按 seq 去重 |
| 把事实变成可读块 | `Producer`（transcript、welcome） | 写入 `block::Stream` |
| 当下状态（输入、焦点、滚动、面板） | `Moment` | 每帧克隆、模块只读 |
| 屏幕面板 | `View` 模块（status、input、live、tip、todo、ask……） | 纯函数 |
| 排版仲裁、点击命中、滚动钉住 | `host::Host` | "host 不认识具体模块"是原则，但见 §12 陷阱 |
| 事件循环、按键/命令分派、宿主通信 | `plugin::Tui`（实现 `UserInterface`） | 一个 tokio 循环 |
| 终端 I/O、raw mode、鼠标、剪贴板 | `surface::Surface`（`Terminal` / `Headless`） | 唯一的 OS 接触面 |
| 文件系统、网络、配置文件 | **不在本 crate** | 通过 Ports（settings/providers/plugins/migration/setup）和 Svc 注入；`gates/tui-layers.sh` 守护 |

关键不变量（来自 `docs/tui-composability.md` 的"可组合性义务"1-11，经代码核实）：

- 禁止静态 `Mutex`（状态都挂在 `Host`/`Tui` 上）；
- `render` 必须纯：不读 `Instant::now()`、不读环境变量、不读 `TERM`（`caps.rs` 文档："Capabilities are injected, never detected in render"）；
- 每帧实时读取模块表（`Modules` 是 `RwLock<Vec<…>>`，卸载立即生效）；
- 屏幕上出现的东西必须先成为块或 Moment 字段，禁止 `eprintln!`（启动时 `take_stderr()` 把 stderr 接管）；
- 滚动与选择自己实现（全屏 alt screen，ADR 0006）；
- Drop / panic / 致命信号时恢复终端（`TerminalSetup::drop`、`arm_panic_restore`、`arm_signal_restore`、`emergency_restore`）。

---

## 2. 依赖图（Cargo.toml）

```text
atomcode-tui
├── atomcode-plexus        App / Plugin / Context / ConfigTree（行 = 插件）
├── atomcode-harness       UserInterface 等前端契约
├── atomcode-kernel        值类型：LoggedEvent、SessionEvent、ImageContent、SeqNo…
├── atomcode-host-api      HostConnection / HostControl / HostEvent / AgentCommand
├── atomcode-i18n          Msg + t()，屏幕不得依赖 config crate（ADR 0022 §3）
├── atomcode-capabilities  default-features=false; features = tools(reduce_todos)、session(@ 会话)、notify(焦点)
├── crossterm 0.29 (event-stream) —— 根 [patch.crates-io] 替换为 vendor/crossterm
├── zeroize                secret.rs 的密码
├── chrono                 只用于回合结束的 HH:MM
├── arboard / tempfile     剪贴板、图片预览临时文件
├── png / base64 / qrcode  位图、QR、吉祥物
├── unicode-width / unicode-segmentation   宽度权威
├── rand 0.8               欢迎页 tip（种子取 cwd，保证可复现）
├── tokio / futures / async-trait / serde
├── [unix] libc            信号、tty
└── [windows] clipboard-win (CF_DIB)
dev: atomcode-tree-host（最小宿主）、kernel test-support、ctor（测试固定 ZhCn locale）
```

### vendor/crossterm 补丁原因（`vendor/crossterm/ATOMCODE-PATCH.md`）

- 新增 Unix 专用 `crossterm::event::query_terminal_colors(Duration)`：在 raw mode 下、`EventStream` 启动**之前**一次性发 OSC 10/11/4(0..15) 查询，最多等 200 ms（调用点 `surface.rs` 的 `measure_palette`，`Duration::from_millis(200)`）。
- 关键是**共享增量解析器**：TUI 不再自己读 stdin，颜色应答与按键在同一个读取器里解析，避免"查询应答被当成按键"或"按键被查询吞掉"。
- 单独 `ESC` 与 `Alt+]` 有 30 ms 前缀等待；OSC 缓冲上限 256 字节，1 s 后恢复正常解析；mio 后端重新注册 readiness。
- 不改公共 `Event` 枚举；Windows 路径不变；基线提交 `36d95b26`。

---

## 3. 目录 / 模块地图

| 文件 | 行数 | 职责 |
|---|---:|---|
| `lib.rs` | — | 模块声明与 re-export |
| `module.rs` | 385 | `View` / `Producer` / `Height` / `Modules` 注册表 |
| `block.rs` | 1258 | `Block`、`Slot`、`Stream`、`StreamWriter`、`Content`、`ShapeCaps`、缓存 |
| `moment.rs` | 2073 | `Moment`（~100 字段的环境快照）、`Viewport`、各类时限常量 |
| `el.rs` | 1464 | `El` 布局树（块级 + 行内） |
| `region.rs` | 14 | `Region` = `El` 的别名视图（两套引擎已合并） |
| `layout.rs` | 303 | `LayoutOp::{Show,Hide}`、`Layout::apply` |
| `frame.rs` | 1233 | `Rect`、`Style`、`Color`、`Span`、`Line`、`Frame`（含 `containment_violations`） |
| `ansi.rs` | 1547 | 帧 → 字节：SGR 解析、字形降级、行级 diff、模式开关常量 |
| `caps.rs` | 1681 | `Caps` 终端能力探测（一次）与 `Overrides` |
| `theme.rs` | 1894 | `Role`、`Palette`、WCAG 对比度解析 |
| `width.rs` / `text.rs` | 383 / 1142 | 单元格宽度权威；外来文本净化 |
| `surface.rs` | 3968 | `Surface` trait、`Terminal`、`Headless`、剪贴板、颜色测量 |
| `terminal_modes.rs` / `tmux_mouse.rs` / `link_pointer.rs` / `browser_terminal.rs` | — | 终端模式细节（Windows 控制台输入、tmux 鼠标策略、OSC 22 指针形状、浏览器终端剪贴板） |
| `host.rs` | 18190 | `Host`：帧合成、尾部仲裁、点击命中、滚动钉住、全部面板的开关/按键入口 |
| `plugin.rs` | 18981 | `Tui`（事件循环、`act`）、`AgentClient`、行（Plugin）与 Svc 定义 |
| `rows.rs` | 934 | `SCREEN` 默认配置树、所有面板行 / 命令集行 / 键位行 |
| `launch.rs` | 347 | `Screen`、`Ports`、`mount_with`、`run_with`、`audit`、`demo` |
| `keymap.rs` | 1197 | `Action`、`Keymap`、`Keys`、默认键位 `Default_` |
| `command.rs` / `commands.rs` | 1319 / 9291 | 命令注册表；内置命令集实现 |
| `content.rs` | 7002 | 全部 `Content` 实现（用户话、模型话、工具调用块……） |
| `markdown/mod.rs` `table.rs` | 1895 / 1337 | Markdown → `Line`，增量 settled 渲染，GFM 表格 |
| `raster.rs` / `modules/raster.rs` | 925 / 217 | 字符格位图（ADR 0027） |
| `terminal_image.rs` | 348 | 吉祥物 PNG 的绘制期图形（Kitty/iTerm2/Sixel） |
| `conformance.rs` | 622 | `tui_conformance!` 性质测试宏 + 反例探针 |
| `widget.rs` / `modules/chrome.rs` | 522 / 364 | 第二层通用组件（列表、表单、图例）；面板骨架 |
| 面板数据+按键：`ask` `attach` `bg` `mcp` `menu` `wizard` `overlay` `settings` `providers` `plugins` `tools` `rewind` `resume` `sheet` `secret` `search` `shell` `remote` | — | 见第 31 篇 |
| `modules/*.rs` | — | 22 个视图/生产者模块，见第 31 篇 |

---

## 4. 块序列：不可逆的对话流（ADR 0004、0005、0025）

### 4.1 核心类型（`block.rs`）

```rust
pub struct BlockId(u64);
pub struct Coord { pub turn: u64, pub step: u32 }         // 块在会话中的逻辑位置
pub struct ContentHash(u64);                               // FNV-1a，hash_of()

pub struct ShapeCaps {                                     // 影响"形状"的能力，不含调色板
    wrap_diff, unicode, basic_glyphs, colors, cell_background, graphics
}
pub struct RenderCtx { pub width: u16, pub caps: ShapeCaps }

pub trait Content: Send + Sync {
    fn kind(&self) -> &'static str;
    fn content_hash(&self) -> ContentHash;
    fn lines(&self, ctx: &RenderCtx) -> Vec<Line>;
    fn reading_text(&self) -> …;      // 复制/朗读用纯文本
    fn prompt_header(&self) -> …;     // 粘在顶部的用户提问头
    fn growing_text(&self) -> Option<&str>;  // 流式增长的 markdown
    fn always_open(&self) -> bool;
    fn image_markers / result_image / summary / summary_lines / as_tool_call …
}

pub struct Block { id: BlockId, at: Coord, producer: &'static str, content: Arc<dyn Content> }
enum Slot { Live(Block, LiveCache), Settled(Settled) }

pub struct Stream { slots, next_id, positions, opening, … }
impl Stream { pub fn writer(&mut self, producer: &'static str) -> StreamWriter<'_> }
impl StreamWriter<'_> {
    open / emit / amend / settle / settle_all / live / in_dir / with_members_working
}
```

### 4.2 语义

- **只能改自己的 Live 块**：`amend` 检查 `producer` 一致且块仍为 `Live`；已 settle 的块或别人的块一律拒绝（测试 `a_settled_block_cannot_be_amended`、`another_producer_cannot_touch_my_block`）。
- **位置跟随发射而非结算**：`positions_follow_emission_not_settlement`；同时可有多个 Live 块（`several_blocks_are_live_at_once`），例如并行工具调用。
- **settled 前缀只增不减**（`the_settled_prefix_only_grows`）。
- **哈希跨进程稳定**（FNV-1a 而非 `DefaultHasher`，`the_hash_is_stable_across_runs…`）——缓存键与一致性测试依赖它。
- `ShapeCaps` **刻意不含 palette**：颜色在编码期才解析，所以换主题不会使布局缓存失效；但换能力（unicode/glyph 等）会（`a_change_of_terminal_capability_is_not_a_cache_hit`）。ADR 0025 状态仍写"提议"，但代码已实现。

### 4.3 缓存

```text
Settled 块：lines 缓存键 = (width, ShapeCaps)       → resize 即重算（a_resize_starts_the_render_over）
Live 块（growing_text 有值）：LiveCache
   └─ markdown::render_settled(text) 返回 settled 字节偏移与 settled_lines
      新文本 starts_with 旧文本 → 复用 lines[..settled_lines]，只渲染尾部
      （a_growing_block_renders_only_the_new_tail）
```

宿主还有一层 `RowIndex`（`host.rs`）：每个 slot 的行数与前缀和，键为 `(stream revision, presentation revision, width)`。注释记录了动机：1330 个 slot 的会话里一次滚轮曾耗时 17.7 ms（`scroll_limit` 4.1 ms + `compose` 13.7 ms），都是 O(slots) 重复计算。

### 4.4 逃生口（`pub(crate)`）

`history_buffer`、`prepend_opening`、`replace_opening`、`prepend_history`、`discard_after`、`discard_seed_blocks`——用于历史向前加载（`Host::prepend_history`）、开场块替换、`/undo`·`/rewind` 截断。它们打破"只追加"的表面语义，但保持 Live id 可继续 amend（`history_prepend_keeps_live_ids_amendable…`）。

### 4.5 呈现层（Presentation）

"块不可逆，呈现可变"：`host::Presentation` 按 kind 或 `BlockId` 记录折叠状态（`Showing`），工具输出模式 `ToolOutput`（`full|head|each|group`，`HEAD_ROWS=20`），以及 `is_undone` / `is_rewound` 标记。工具调用的连续段有可折叠"盖子"（lids）。每次修改 bump `revision`，参与 `RowIndex` 键。

### 4.6 Content 类型一览（`content.rs`）

| 类型 | kind（示意） | 用途 |
|---|---|---|
| `WelcomeBlock` / `Brand` / `Mascot` / `OpeningNotices` | welcome | 会话开场块 |
| `UserSaid` / `ShellSaid` | user / shell | 用户消息；`!cmd` 回显 |
| `ModelSaid` / `ModelThought` | model / reasoning | 回答（growing markdown）；推理（Ctrl+O 折叠） |
| `ToolCallBlock`（含 `Verb`、`Look`、`Outcome`） / `ToolImage` | tool_call | 一次调用 = 一个块，由 call 与 result 两个事实按 `call_id` 关联 |
| `VlCaptionBlock` | — | 文本模型识别图片时的说明 |
| `ChoiceBlock` / `AllowedByMode` | — | 提问与答案、模式自动放行记录 |
| `CommandSaid` / `ShellOutput` / `NoticeBlock` | — | 命令输出、提示 |
| `SkillBlock` / `InjectedBlock` | — | 技能注入、系统注入（`/showinject`） |
| `RewoundBlock` / `GoalEndedBlock` / `RecapBlock` | — | 回退标记、目标结束、`※ recap:` |

---

## 5. 视图模块与 Moment（ADR 0005、0008、0010）

### 5.1 契约（`module.rs`）

```rust
pub enum Height { Fixed(u16), Hug(u16), Fill }

pub trait View: Send + Sync + 'static {
    type State: Default + Send + Sync;
    fn id(&self) -> &'static str;
    fn absorb(state: &mut Self::State, event: &SessionEvent);   // 折叠事实
    fn render(state: &Self::State, vp: &Viewport) -> Vec<Line>;  // 纯函数（关联函数）
    fn height(state: &Self::State, m: &Moment, width: u16) -> Height { Height::Fill }
    fn tick(&self) -> Option<Duration> { None }                 // 动画周期
}

pub trait Producer: Send + Sync {
    fn id(&self) -> &'static str;
    fn absorb(&self, ev: &LoggedEvent, out: &mut StreamWriter);
    fn tool_progress(&self, call_id: &str, msg: &str, out: &mut StreamWriter) -> bool;
    fn reset(&self);
    fn opening(&self, at: Coord, o: &Opening) -> Option<Arc<dyn Content>>;
}
```

- `ViewObject` 是对象安全的擦除版本（带 `reset`），`Mounted<V>` 用 `RwLock` 持有 `State`。
- `Modules { views, producers }` 两个 `RwLock<Vec>`；重复 id 报错（"disable the row that owns it first"，测试 `two_rows_claiming_one_id_is_an_error…`）；`tick()` 取所有模块周期最小值，全部 `None` 时**没有定时器**（`nothing_animating_means_no_timer_at_all`）。

`render` 是关联函数这一点是"纯"的**类型级**保证：模块根本拿不到 `&self` 上的服务、通道或时钟（`modules/raster.rs` 文档："the signature makes that unrepresentable rather than merely discouraged"）。

### 5.2 Moment：环境注入

`moment::Moment` 是封闭结构体（约 100 个字段），每帧 `Host::compose` 克隆一份传给所有模块。主要字段族：

| 字段族 | 例 |
|---|---|
| 活动与时间 | `activity`、`tick`、`now`/`unix_ms`（`Timestamp`）、`turn_started`、`generation` |
| 输入 | `input`、caret、`history`、`search`、`attachments`、`pastes`、`focus` |
| 滚动与选择 | `scroll: ScrollPos`、`scrollbar_mode`、`scrollbar_until`、`selection`、`stream_selection`、`edge_scroll` |
| 会话环境 | `cwd`、`model`、`ctx_window`、`effort`、`mode`、`autonomy`、`allowance`、`caps` |
| 团队 | `members`、`lead`/`viewing`、`team_*`、`todo_*` |
| 面板 | `asking`、`secret`、`settings(_panel)`、`providers(_panel)`、`plugins`、`tools`、`rewind`、`mcp`、`resume`、`bg`、`sheet`、`flow`、`rasters`、`model_setup_required` |
| 提示 | `notice`、quit/esc 二次确认、`queued`/`withdrawn` steering、`update`/`restart_hint`、usage/status 页 |

时限常量：`NOTICE_MS=3000`、`QUIT_HINT_MS=2000`、`ESC_AGAIN_MS=1000`、`PASTE_FOLD_LINES=5`、`PASTE_FOLD_CHARS=400`、`DOUBLE_PASTE_EXPAND_MS=1000`。

`Viewport { rect, moment }` 是模块看到的全部世界。

### 5.3 动画时间注入（ADR 0008）

```text
plugin.rs  Clock::start() → Clock::stamp(&mut Moment)   // 每次 paint 前写入 now/unix_ms
           Wake::Tick → m.tick = m.tick.wrapping_add(1)
modules    render 只读 vp.moment.now / tick，从不读 Instant::now()
```

例：`live`、`status`、`team` 模块 `tick()` 返回 110 ms（spinner），`status` 另有 180 ms 周期；吉祥物动画由 `terminal_image::next_change(started, now)` 计算下一个边界（`FRAME_MS=800`，两帧后停止，不需要重复定时器），并在合成后由 `terminal_image::animate` 改绘制元数据——"so settled content/cache keys never depend on animation time"。

唯一的例外：`Host::compose` 中滚动条可见性用了 `tokio::time::Instant::now()`（`scrollbar::visible`），这在宿主层而非模块层，符合"模块纯"但不是"合成纯"（**待确认**是否被 gates 豁免）。

---

## 6. 布局：El 树与尾部仲裁（ADR 0007 作废、0020、0022 §8）

### 6.1 El

```rust
pub enum El {
    // 块级
    Empty, Module(id), Stream { tail: Vec<String> }, Flex { dir, items: Vec<Item>, gap }, Stack(..),
    // 行内
    Text, Row, Col, Spacer, Fixed, Framed { title, footer, child }, Indent, Styled,
}
// Item::fixed / grow / hug ；方法 layout / layout_with(wants) / lay(w) / prune(mounted) / named_twice / tail
```

刻意不实现：hooks、虚拟 DOM、flex-wrap、order、align-items。`region.rs`（14 行）只是把 `Region` 映射到 `El`，旧的第二套布局引擎已合并。

### 6.2 LayoutOp

可调布局（拖拽分栏、保存布局）已删除，`layout.rs` 只剩：

```rust
pub enum LayoutOp { Show { module, side: Side /*Top|Bottom|Left|Right*/, size }, Hide { module } }
pub enum LayoutError { NoSuchModule{name,available}, NotOnScreen, AlreadyOnScreen, NamedTwice }
```

用途是"一行把自己放上屏"：例如 `tui-panel-mascot`、`tui-panel-team` 行依赖 `tui-layout`，通过 `Show` 把自己挂到会话上方或状态行下方。

### 6.3 默认布局（`host.rs`）

```text
default_layout() =
  split(Vertical,
    scroll_region()                      ← El::Stream { tail: TAIL }
    split(Vertical,
      composer()                         ← flex[ hug(tip), grow(input) ]   (COMPOSER 常量)
      view(status)))                     ← 状态行在最底，暗色
```

```text
TAIL（自上而下，随对话滚动）:
  todo, live, settings, providers, plugins, tools, mcp, rewind, resume, sheet, flow, bg, ask, steering
HELD（尾部中"人在里面干活"的面板，滚动对话时不动）:
  settings … bg, ask        HOLD_LEAVES = 5（至少给对话留 5 行，否则一起滚走）
```

### 6.4 尾部几何（ADR 0020）

```text
T = 尾部总高（封顶 H-1，从最上面的成员开始让位）
H = 流区高度, scroll = 距底部的偏移
visible_tail = (T - scroll).clamp(0, H)
block_scroll = (scroll - T).max(0)
```

由 `Host::tail_heights_of`、`setup_pane_room`、`pane_geometry` 计算；`Host::stream_room`、`held_while/held_open_while`（"钉住"阅读位置：测量→修改→再测量，由 `pin_gate` 互斥，避免事实线程和事件循环线程同时补偿导致跳屏）。

### 6.5 高度仲裁：`asked_height`

```rust
fn asked_height(modules, id, moment, width) -> u16 {
    let asked = view.height(..) → Fixed(n)|Hug(n) => n, Fill => 1;
    if displaces_composer(moment) && COMPOSER.contains(&id) { return 0; }
    if id == status::ID && (panel_is_up(moment) || moment.model_setup_required) { return 0; }
    asked
}
```

- `displaces_composer`：`secret` 有值时永远 `false`（密码就在输入框里输入）；否则 `model_setup_required || asking || settings_panel || providers_panel || bg_panel || sheet || flow`。
- `panel_is_up`：十个面板字段之一有值（settings/providers/plugins/tools/rewind/mcp/resume/bg/sheet/flow）。
- 设计理由（注释原意）："高度是模块的问题，屏幕怎么用这几行是仲裁"——模块的高度不得依赖兄弟模块，否则破坏 `Hug` 契约。两个谓词各只有**一个**定义，防止新增面板时漏改。

---

## 7. 帧合成：`Host::compose`

```text
compose(size)
 ├─ moment = self.moment.read().clone()
 ├─ moment.rasters = self.rasters.view()        // 位图快照（一次 Arc bump）
 ├─ self.show_flow(&mut moment)                 // 向导画进 moment.flow
 ├─ caps = ShapeCaps::of(&moment.caps).with_diff_wrap(!moment.clip_diff)
 ├─ tree = layout.tree().prune(has_view)        // 去掉未挂载模块
 ├─ for (region, rect) in tree.layout_with(screen, asked_height):
 │    Stream{tail} →
 │       rect = scrollbar::content_rect(rect)
 │       heights = tail_heights_of(tail) ; pane = pane_geometry(...)
 │       reserve_prompt_header → frame.place("stream.prompt")   // 吸顶的用户提问
 │       stream_selection → 屏幕坐标
 │       (lines, owners) = stream_lines(block_rect, block_scroll, caps)
 │       Hits{…} 重置；last_room = rect
 │       frame.place("stream", …) ; 滚动条 "conversation-scrollbar"
 │       for (id, r) in pane.tail: view.render(Viewport(r)) 截断到 r.h；记录 Hits.ask/todo/settings/...
 │    Module(id) → view.render → frame.place(id, rect, lines)
 ├─ 菜单（slash / @ / context）画在布局**之上**，不挤压任何东西
 └─ overlays（至多一个模态）
```

- 每个模块以**自己的 id** 作为 part 名放入 `Frame`（`named_twice` 保证唯一），测试可以 `frame.part("live")`。
- `Hits` 记录本帧各面板的矩形，点击按"屏幕上那一帧"回答，而不是重算公式。
- `Frame::containment_violations` 用于一致性测试：任何 span 画出自己的 rect 都会被发现。
- 回合中审批面板的位置以 `PresentedApproval` 返回，用于"按键是否落在当前帧的审批上"的判定（`ApprovalInput::for_input`，带 frame 序号防止对着旧帧按键）。

---

## 8. 编码：帧 → 终端字节（`ansi.rs`）

```text
Frame ──encode_with(frame, caps)──► String
          │  Lines::of(frame, caps, prev)   每行编码并与上一帧比较（行级 diff）
          │  patch_from(prev)               只重写变化行：先擦（ERASE_LINE）后画
          │  sgr(style, caps)               Color::Role → theme::resolve(role, caps)
          │  downgrade(glyph, caps)         ✓ ┌ ─ 等在不支持时降级为 ASCII
          └─ SYNC_BEGIN/SYNC_END            ?2026 同步更新，防撕裂
```

`Color { Ansi(u8), Rgb, Role(theme::Role), Picture(u8), Ground }`——模块只写 `Role`，"解析恰好发生一次"。

模式常量（节选）：

| 常量 | 序列 | 含义 |
|---|---|---|
| `ENTER` | `?1049h ?7l ?2004h ?1004h ?25l 5 q` | alt screen、关自动换行、bracketed paste、焦点事件、隐藏光标、竖线光标 |
| `KEYS_ON` | `>1u` | kitty 键盘协议（`caps::wants_keyboard_protocol`） |
| `LEAVE` | 逆序恢复 | 退出 |
| `MOUSE_ON` | `?1007l ?1002h ?1006h` | 按钮+拖拽、SGR 编码；关 alt-scroll |
| `MOUSE_MOTION_ON` | `?1003h` | 悬停（slash 菜单跟随指针时才开） |
| `ALT_SCROLL_ON/OFF` | `?1007` | 把指针还给终端时滚轮变方向键（→ `Input::ArrowBurst`） |
| `SAVE_TITLE/RESTORE_TITLE` | `22;0t / 23;0t` | 窗口标题 |
| `set_clipboard` | OSC 52 | 远程剪贴板 |
| `TRANSCRIPT_OUT/BACK` | | `/raw`：暂离 alt screen 把对话打到终端主屏，再回来 |

`ATOMCODE_TERM_SKIP` 可以剔除某些模式序列（`without_modes`）。退出时**不再**把记录回吐到正常缓冲区（ADR 0006 的修订）。

---

## 9. 终端能力与主题

### 9.1 Caps（`caps.rs`）

```rust
pub struct Caps {
    pub unicode: bool, pub basic_glyphs: bool, pub colors: Colors,
    pub palette: theme::Palette, pub cell_background: bool, pub graphics: Graphics, …
}
pub enum Graphics { None, Sixel, ITerm2, Kitty }
```

- 在 surface 行里**探测一次**（`Caps::detect_with(overrides)`），之后作为值下传；`render` 中读 `TERM` 是被禁止的。
- 降级在**绘制期**而非合成期：模块无条件写 `✓`、`┌`，`ansi` 遇到不支持的终端改写为 ASCII。这也修复了东亚 Ambiguous 宽度问题（ASCII 替身确定是 1 列）。
- Windows 上还会探测 ambiguous 字符是否画成 2 列（`width::set_ambiguous_wide`）。

### 9.2 Role 与对比度解析（`theme.rs`）

`Role`：`Brand, Accent, Border, Muted, Faint, Secondary, Warning, Error, Success, DiffAdd, DiffRemove, ToolName, Mode, PanelFg, PanelBg, PanelSelBg`。

- **不是颜色表**：每个 role 给出"候选 ANSI 槽位（按偏好）"，解析器取第一个与**测得背景**对比度（WCAG `contrast()`，1.0–21.0）达标的；都不达标则把候选往远离背景方向推，合成一个 RGB。没有 light/dark 分支，只有对比度。
- `Secondary`、`ToolName` 解析为 `None`——不发 SGR，用终端自身前景色，"legible by construction"。
- `Muted` 的对比度上限受终端自身前景对比度约束（`MUTED_CEILING`）。
- 调色板来源：`theme::forced(named)`：`ATOMCODE_THEME` 环境变量 > `--theme` / `[ui] theme` > `auto`（测量）。测量靠 crossterm 补丁的 `query_terminal_colors`（OSC 10/11/4）。

### 9.3 宽度与外来文本

- `width.rs`："`unicode-width` 是权威，不是我们自己的表"，作为测试的外部判据；`wrap` 用消费迭代器避免零宽字符导致死循环。
- `text.rs`：来自文件/工具/模型/剪贴板的字节必须净化（`\r`、`\n`、`\t`、`\x1b` 都能破坏屏幕），并提供 `expand_home_with` 等。

### 9.4 位图（ADR 0027）与图形（ADR 0026）

- `raster::Raster` 是不可变的 `(code point, fg, bg)` 网格；`Rasters` 表由宿主持有，行经 `RastersSvc` 写入，按 `(模块 id, key)` 寻址；每帧 `RastersView` 快照进 `Moment.rasters`。上限 `MAX_COLUMNS=128`、`MAX_ROWS=64`，超限 `RasterError` 拒绝。显示由 `tui-panel-raster` 行（默认 disabled）负责。QR 码（`qr.rs`）也是位图。
- ADR 0026 拒绝了 Sixel/Kitty 图片块；但 `terminal_image.rs` 仍在**绘制期**为吉祥物（`MASCOT_WIDTH=18`×`MASCOT_HEIGHT=8`，三张 PNG）使用图形协议，"Image bytes never travel through text spans"——即图形数据挂在 `Line.image` 元数据上，不进入 span 文本与缓存键。

---

## 10. Markdown 渲染（`markdown/`）

- 入口：`render(text, w, base) -> Vec<Line>`；`render_settled(text, w, base) -> Rendered { lines, settled, settled_lines }`。
- 输出是**结构化 span**而非 ANSI 字符串（这样宿主才能检查越界、重新换行）。
- 覆盖：围栏代码（```/~~~，长度≥3，闭合围栏长度须≥开启长度）、行内代码、强调、标题、列表、引用、链接（`Span` 带 url，OSC 8 + OSC 22 指针反馈）、GFM 表格（`table.rs`）。不特别处理脚注、HTML、setext 标题——原样作为文本。
- **增量规则**：`settled` 是最后一个"既不在未闭合围栏内、也不在缓冲中的表格块内"的行边界。未闭合围栏的主体要等闭合才输出（上方规则线会回溯补上语言标签）；表格行要等到分隔行出现、且每新增一行都可能改变列宽，所以整块重排。

---

## 11. 事件循环（`plugin.rs`：`Tui::run`）

### 11.1 Wake：唯一的事件枚举

```rust
enum Wake {
    History{..}, Copied{..}, Fact, ProviderModelsEnriched{..}, SessionReferences,
    Foreground{..}, ForegroundFailed{..},
    Event(AgentEvent),          // 连接上回来的：事实、回合边界、提问、agent 描述
    Host(HostEvent),            // 宿主替换了会话 / 模式 / 自治 / 后台列表 / 持久化失败
    Input(Input), InputOverApproval(Input, ApprovalInput),
    Act(Action),                // 非按键来源的动作（如命令）
    Remote(String),             // 手机/浏览器请屏幕跑一条命令
    Chose(Option<String>),      // 模态关闭的结果
    PullBgQuestion, Tick, EdgeScroll, Closed, TerminalInputFailed(String),
}
```

### 11.2 主循环结构

```text
run(ctx, initial):
  spawn asks_pump   → Wake::Remote / 提问
  spawn events_pump → Wake::Event(AgentEvent)
  spawn host_pump   → Wake::Host(HostEvent)
  spawn 终端输入泵   → pump_terminal_input → Wake::Input / InputOverApproval
  spawn 更新检查 / 剪贴板复制 worker / askpass 服务 …
  loop {
     if stale && (队列空 || coalesced >= COALESCE_LIMIT(256)):
         clock.stamp(moment); (approval, composer) = paint(size); frame += 1
     timer = min( modules.tick(), edge_scroll, scrollbar_until, mascot next_change, mcp poll 1s )
     woke = replay.pop_front()
            ?? timeout(timer, wake.recv()) → Tick | EdgeScroll
            ?? wake.recv()
     /raw 模式下：任意键返回；粘贴和鼠标属于终端主屏
     match woke { … 按优先级分派 … ; stale |= 是否需要重绘 }
  }
```

要点：

- **合并重绘**：`stale` 标记 + 队列非空时继续消费，最多合并 `COALESCE_LIMIT=256` 个唤醒再画一帧。
- **没有动画就没有定时器**：`timer=None` 时 `wake.recv().await` 纯阻塞。
- `Wake::Tick` 只做两件事：过期滚动条、`m.tick += 1`。
- 开场提示等待：`OPENING_NOTICE_WAIT=2s`（欢迎块画出后再显示启动通知）。
- 多击：`MULTI_CLICK=400ms`（双击选词、三击选行）；滚轮：`WHEEL_LINES=1`，`CONVERSATION_WHEEL_LINES` 在 Windows/OHOS 上不同。
- `ALLOWANCE_EVERY=30s`（额度查询节流）、`RECAP_AFTER=120s`（离开窗口后回来生成 `※ recap:`）、`HISTORY_MOST=200`、`PROBE_NOTICE_MS=10_000`。

### 11.3 按键优先级（焦点仲裁）

`Wake::Input(Input::Key(press))` 的 match guard 顺序即焦点顺序：

```text
secret_waiting（sudo/ssh 密码） > overlays.is_open（模态） > context_menu_open
> settings > providers > plugins > tools > mcp > rewind > resume > (sheet, bg, ask, search, slash menu…)
> keymap.resolve(press) → Action → Tui::act(action)
```

粘贴同理：secret > settings > providers > plugins > tools > mcp > 模型引导必需时丢弃 > 普通粘贴（`sanitize_paste`，大段折叠为 `PASTE_FOLD_*`）。`route_ask_key` / `AskKeyRoute` 决定提问面板与输入框之间的按键归属。

### 11.4 `Tui::act`

`act(action, client) -> bool`（约 1600 行的大 match）把 `keymap::Action` 落地：编辑输入、提交（`submit_text`：`!cmd` → shell 缝；`$skill`/`¥skill` → `/skills …`；`/` → 命令；否则发给 agent，回合进行中则成为 steering 排队）、滚动、选择、折叠、面板开关、模型/强度循环、`LookAt`（切换查看的团队成员）、`CycleMode`。

### 11.5 事实处理

- `AgentClient`：包装 `HostConnection`，`send/send_with/cancel/cancel_all/invoke/compact/follow/subscribe_history/request_older/watch_member/look_at/keep`。
- `keep(&Committed)` 按 seq 去重（同一会话序号单调，ADR 0022）；`follow(session)` 切换屏幕所跟随的会话流，并做历史回放（`replaying`/`finish_replay`）。
- `on_event_drawn(event)`：把事实交给所有 Producer（写块）和 View（`absorb` 折叠状态），处理回合开始/结束（`set_activity`）、提问（`ask`）、模式变化（`took_mode`）、目标结束（`took_goal_end`）等。
- `Wake::Host(HostEvent::SessionChanged)`：屏幕保留连接，清空并开始画新会话（ADR 0022 §6）。

---

## 12. 输入与按键映射

### 12.1 Surface 输入

```rust
pub enum Input {
    Key(KeyPress), Paste(String), Mouse(Click, u16, u16), Resize(u16, u16), Focus(bool),
    ArrowBurst { up: bool, n: usize },   // 终端把滚轮翻译成方向键时的批量
}
pub enum Click { Press, RightPress, ShiftPress, MiddlePress, Drag, Release, Hover, WheelUp, WheelDown }
pub struct KeyPress { key: Key, mods: Mods{ctrl,alt,shift,cmd} }
```

`Surface` trait：`size / present / restore / take_input / caps / set_mouse / set_motion / pointer_mode / heal_mouse / show_transcript / suspend / set_title / copy / clipboard_text / clipboard_image …`。两个实现：

- `Terminal::enter(theme, mouse, overrides)`：校验交互 IO → UTF-8 控制台 → ANSI 能力 → `terminal_modes::take_input` → raw mode → panic/信号恢复 → `ansi::enter()` → kitty 键盘协议 → 保存标题 → 指针模式（含 tmux 策略 `tmux_mouse`、OSC 22 链接指针）→ `Caps::detect_with` → 调色板（强制主题或 `measure_palette`）→ 接管 stderr。
- `Headless::new(w,h)`：记录每一帧，提供 `press/type_line/paste/pointer/resize/focus/arrows/screen/text/bytes/escapes` 给测试。**所有上层测试都跑在 Headless 上**，无需 tty。

### 12.2 Keymap

"键只产生动作，从不产生副作用"；"绑定是数据，不是 `resolve()` 函数"——这样两个行抢同一个键在**挂载时**就报错（`"`a` and `b` both bind …; disable one"`），除非后者在 `overrides()` 中声明接管。

```rust
pub trait Keymap { fn id(&self); fn bindings(&self) -> Vec<(KeyPress, Action)>; fn overrides(&self) -> Vec<KeyPress> }
pub struct Keys { map: RwLock<HashMap<KeyPress,(&'static str, Action)>>, newline: RwLock<Option<Vec<KeyPress>>> }
```

默认键位（`keymap::Default_`，行 `tui-keys-default`）：

| 键 | 动作 | 键 | 动作 |
|---|---|---|---|
| Enter | Submit | Shift/Alt+Enter, Ctrl+J | Newline |
| Esc | Escape（双击 → 回退面板） | Ctrl+C | Cancel（有选区时复制） |
| Ctrl+X | InterruptAndSend | Ctrl+D | EndOfInput |
| Ctrl+U / Ctrl+K | 删到行首 / 行尾 | Ctrl+W | DeleteWord |
| Ctrl+A/E/B/F | Home/End/左/右 | Ctrl+H, Backspace | Backspace |
| Delete, Ctrl+? | DeleteForward | ←→ Home End | 光标 |
| ↑ ↓ | CaretUp/Down（到边界时翻历史） | PageUp/PageDown | PageScroll(∓1) |
| Ctrl+P / Ctrl+N | 历史前/后 | Ctrl+R | SearchHistory |
| Ctrl+O, Alt+R | ToggleFold("reasoning") | Ctrl+T | ToggleFold("tool_call") |
| Ctrl+V, Ctrl+Alt+V | AttachImage | Ctrl+G | ToggleMouse |
| Ctrl+Z | Suspend | Ctrl+L | Redraw |
| F2 / Shift+F2 | 切换模型 | F3 / Shift+F3 | 切换推理强度 |
| Cmd+C, Ctrl+Shift+C | CopySelection | Tab / Shift+Tab | 在 keymap 之前处理：补全 / 模式循环 |

自定义换行键（`parse_newline_bindings`）：事务式设置；Tab、BackTab、Esc、Ctrl+I/M/[ 保留；已被其它动作占用（如 F2/F3）则拒绝（测试 `function_keys_can_be_bound_except_when_an_existing_action_owns_them`、`custom_newline_is_transactional_and_can_be_reset`）。

### 12.3 鼠标与选择

应用接管鼠标后要自行复刻终端的能力：拖选（`SelectFrom/To`）、Shift 扩选、双击选词/三击选行、中键粘贴、右键上下文菜单、拖到边缘自动滚动（`EdgeScroll`，独立节拍以免加快动画）、点击链接（等待双击窗口，若第二次按下则视为选中而非打开）、点击图片预览（`preview_image` 写入临时文件交给 `LocalOpener`）。`Ctrl+G` / `/mouse` 把指针还给终端。

---

## 13. 宿主 / 插件契约（ADR 0010、0022）

### 13.1 "面板是一行"

`rows.rs::SCREEN` 是默认的配置树（TOML，`[[insert]] name = …`），是**唯一**说明完整 UI 由什么组成的地方（启动器和 e2e 测试都从这里取）：

```text
tui-brand, tui-panel-welcome, tui-panel-transcript, tui-panel-status, tui-panel-live,
tui-panel-tip, tui-panel-input, tui-panel-todo, tui-panel-steering,
tui-panel-mascot(disabled), tui-panel-team(disabled), tui-panel-raster(disabled),
tui-panel-ask, tui-panel-sheet, tui-panel-flow, tui-keys-default,
tui-commands-screen, tui-commands-session, tui-commands-plugin, tui-commands-setup(×2，见陷阱),
tui-commands-import, tui-commands-tools, tui-commands-take-away, tui-commands-agent, tui-commands-help
```

收益（`rows.rs` 文档）：`[[remove]] id = "tui-panel-status"` 就没有状态栏；`--mascot` 变成 `[[insert]] name = "tui-panel-mascot"`；`--audit`（`launch::audit`）能发现"挂载了但从未绘制"和"布局引用了但未挂载"；第三方 crate 实现 `View` + 一行即可加面板。`[[patch]] id = "tui-brand"` 可改名称、许可和吉祥物。

### 13.2 Svc（服务缝）

`plugin.rs` 定义的服务：`AgentClientSvc BrandSvc CommandsSvc ConnectionSvc KeysSvc LayoutSvc McpPhaseSvc McpSvc MigrationSvc ModelSetupSvc ModulesSvc OpenerSvc OpeningNoticesSvc PlacesSvc PluginsSvc ProductDirsSvc ProgressDisplaySvc ProvidersSvc RastersSvc RemoteSvc RepaintSvc ResumeSvc RewindSvc SecretInputSvc SettingsSvc SetupSvc ShellSvc SurfaceSvc TeamRosterSvc ToolCatalogSvc UiSvc UpdateCheckSvc WelcomeNoteSeenSvc WelcomeWordsSvc`。

屏幕不碰 OS：`!cmd` 依赖 `ShellSvc`（未提供时 `!git status` 只是一句发给模型的话，daemon/ACP 即如此）；更新检查依赖 `UpdateCheckSvc`；书签依赖 `PlacesSvc`。

### 13.3 挂载（`launch.rs`）

```rust
pub struct Screen { headless: Option<(u16,u16)>, mascot: bool, theme: Option<String>, mouse: bool, scrollbar: String, wrap_diff: bool }
pub struct Ports { migration, settings, providers, plugins, setup, dirs }   // 均 Option
pub async fn mount_with(screen, extra: &[&str], plugins: &[Arc<dyn Plugin>], ports: Ports, connection: HostConnection) -> Result<Mounted, String>
// App::new(catalog_with(plugins), tree(screen, extra)) → start → provide ConnectionSvc + 各 Port → 取 UiSvc
pub async fn run_with(...)   // mount 后 ui.run(ctx, initial)
pub async fn audit(screen) -> Result<Vec<Finding>, String>
pub async fn demo(size) -> Result<String, String>
```

`Tui` 实现 `atomcode_harness::UserInterface`：`describe`、`run_slash`（远端/宿主请屏幕执行命令）、`say`（把一行写进对话并发 `Wake::Fact` 唤醒）、`show_qr`、`run`。

### 13.4 命令契约（`command.rs`）

```rust
pub trait CommandSet: Send + Sync {
    fn id(&self) -> &'static str;
    fn commands(&self) -> Vec<Command>;
    fn hidden(&self) -> Vec<Command> { vec![] }         // 可派发但不在菜单
    fn starts_turn(&self, name, args) -> bool { false }
    fn in_help(&self) -> bool { true }
    fn overrides(&self) -> Vec<&'static str> { vec![] } // 声明接管同名命令
    async fn run(&self, name, args, ctx: &Context) -> Outcome;
}
pub enum Outcome { Said(String), Do(Action), Quiet, Refused(String), Open(Arc<dyn Overlay>) }
```

`Outcome::Do(Action)` 让"命令与按键共享一个实现"；`Refused` 保证"从不 panic、从不静默无操作"；`Open` 的模态选择结果作为命令再次派发。`Commands::add` 在挂载时检测重名（`two_rows_claiming_one_name_is_caught_at_mount`）。

---

## 14. 配置与环境变量

| 名称 | 位置 | 作用 |
|---|---|---|
| `ATOMCODE_THEME` | theme.rs | `auto`/`dark`/`light`，优先于 `--theme`/`[ui] theme` |
| `ATOMCODE_ASCII` / `ATOMCODE_UNICODE` | caps.rs | 强制字形集 |
| `ATOMCODE_MOUSE` | caps.rs | 启动时是否接管鼠标 |
| `ATOMCODE_KITTY` / `ATOMCODE_JEDITERM` | caps.rs | 终端类型覆盖 |
| `ATOMCODE_TERM_SKIP` | ansi.rs | 从模式序列中剔除指定项 |
| `ATOMCODE_CLIPBOARD_DIAGNOSTICS` | surface.rs | 剪贴板诊断 |
| `ATOMCODE_INTERNAL_CLIPBOARD_HELPER` | surface.rs | 内部：剪贴板子进程 |
| `NO_COLOR`、`COLORTERM`、`TERM`、`TERM_PROGRAM`、`TERMINAL_EMULATOR` | caps.rs 等 | 标准探测 |
| 行配置 `[ui-tui2] scrollbar` / `wrap_diff` | plugin.rs `Row` | `deny_unknown_fields`；滚动条 `hidden` 等，diff 换行默认 true |
| `Screen.mouse/theme/mascot/headless` | launch.rs | 命令行映射 |

---

## 15. 持久化 / 协议

- 屏幕本身**不持久化**会话：事实来自宿主日志（`LoggedEvent`），回放即重建（todo、team 都是 fold，"live、replay、resume 不会不一致"）。
- 历史输入：`Host` 从本项目所有会话日志折叠出输入历史（`Ctrl+R` 搜索跨会话），`history.rs` 只是一次性引导状态，"Never persisted or sent to a model"。
- 宿主协议：`AgentCommand`（经 `AgentClient::addressed` 补上会话地址）、`HostControl::call(...) -> HostReply`、`HostEvent::{SessionChanged, Autonomy, ModelSelectionPending, ModeChanged, Suggested, GoalEnded, BackgroundChanged, PersistenceFailed, …}`。
- 密码（`secret.rs`）与 provider API key（`Host.providers_secret: Mutex<String>`）**永不**进入 `Moment`、日志、历史；`Moment` 只带长度用于画圆点。

---

## 16. 错误语义

- 挂载期：重复模块 id、重复命令名、重复键位、布局 `NamedTwice` → `Err(String)`，App 启动失败而非运行时冲突。
- 命令：`Outcome::Refused(i18n 文本)`；宿主错误统一经 `commands::refusal(HostError)` / `refusal_words` 渲染（"一个错误不该有两种措辞"）。
- 终端：`Terminal::enter` 在不支持 ANSI 的控制台直接报错并建议 `atomcode webui`；`Wake::TerminalInputFailed` 结束循环；panic/SIGTERM/SIGINT/SIGHUP 均恢复终端。
- 位图：`RasterError`（尺寸为 0 或超过 128×64）。
- 毒化锁：一律 `expect("… poisoned")`——视为不可恢复 bug。

---

## 17. 测试与判据

- 规模：`#[test]`/`#[tokio::test]` 约 2000 个；`gates/tui-test-count.baseline` = 1976 作为棘轮下限；`tests/e2e.rs` 1.17 万行（Headless + `atomcode-tree-host`）。
- **一致性套件**：`tui_conformance!(view Status); tui_conformance!(producer Transcript);`——每个模块免费获得同一组性质（不越界、纯、宽度正确等），且每条性质配一个**已知违反它的探针**（`conformance::probes`）作为负对照，确保判据有区分力。
- **外部权威**：`unicode-width`（宽度）、vte（解析编码输出，见 `docs/tui-composability.md`）。
- 闸门：`gates/tui.sh`、`gates/tui-negative.sh`、`gates/layers.sh`、`gates/tui-layers.sh`（OS 探针棘轮，保证屏幕不触网/不读盘）。
- 语言：测试默认 ZhCn（`ctor`），`tests/language.rs` 用英文再画并断言不同。
- 代表性测试名：`a_view_folds_facts…`、`unmounting_removes_it_from_the_next_frame`、`a_growing_block_renders_only_the_new_tail`、`a_change_of_terminal_capability_is_not_a_cache_hit`、`two_rows_claiming_one_name_is_caught_at_mount`、`a_startup_warning_is_drawn_after_the_welcome`、`ctrl_r_over_a_slash_menu_takes_the_menu_down`、`tab_completes_a_command_that_takes_an_argument_and_leaves_a_space`、`the_question_panel_picks_by_key_and_by_pointer_and_confirms_the_lit_row`。

---

## 18. 设计要点与陷阱

1. **类型即约束**：`View::render` 是关联函数 → 模块无法拿时钟/服务；`StreamWriter` 按 producer 绑定 → 无法改别人的块；`ShapeCaps` 不含 palette → 主题变化不污染缓存。这些都把"约定"变成"编译错误"。
2. **单一谓词**：`displaces_composer`、`panel_is_up`、`TAIL`、`HELD`、`COMPOSER` 都是"列一次"的常量/函数，注释反复强调"两份列表会在第三个面板加入时分道扬镳"。
3. **张力：host.rs 与 plugin.rs 各约 1.8 万行**。文档声称 host "不认识任何具体模块"，但 `compose` 里有一串 `if id == crate::modules::ask::ID {...}`、`Hits` 里每个面板一个字段、`Host` 上有每个面板的 open/key/wheel 方法。面板仲裁事实上集中在宿主，新增面板需要改 `TAIL`、`HELD`、`panel_is_up`、`Hits`、`plugin.rs` 的按键 guard 等多处。
4. `rows.rs::SCREEN` 中 `tui-commands-setup` 被 `[[insert]]` **两次**（注释也重复），疑似复制粘贴；是否因 plexus 对同名行去重而无害，**待确认**。
5. 滚动偏移是"距底部的距离"（scrollbar.rs："Offsets remain distances from the bottom"），所以新内容到来时阅读位置要靠 `held_while` 补偿，且必须用 `pin_gate` 串行化两个线程的补偿。
6. 菜单（slash、@、右键）画在布局**之上**，不改变任何模块高度——"一个在打开时把它所针对的东西推出屏幕的发现界面比没有更糟"。
7. ADR 0025、0027 的状态字段与代码实现不同步（ADR 写"提议"，代码已落地）。
8. 粘贴来自终端的 `ArrowBurst`：指针交还终端时，滚轮被翻译成成串方向键，需要按到达速度区分"滚动"和"按键"。

---

## 19. 对 OpenTMD（Go 同类项目）可借鉴之处

OpenTMD 的 TUI（`internal/tui`，Bubble Tea）目前是单一 `Model` + `View()` 字符串拼接。可借鉴：

1. **对话 = 不可逆块序列 + 可变呈现层**。在 Go 中定义 `type Block struct{ ID; Producer string; Content Content; settled bool }`，只允许创建者在 settled 前修改；折叠/展开放在独立的 `Presentation` map 中。这样 `/compact`、会话回放、工具调用折叠都只是呈现变化，不重写历史。
2. **工具调用 = 一个块，两个事实**：按 `call_id` 关联 call 与 result，避免一调用两行；OpenTMD 的 `runLoop` 顺序执行工具，同样可以在 TUI 侧做关联。
3. **增量 Markdown**：仿照 `render_settled` 计算"安全前缀"（不在未闭合围栏/表格中的最后一个行边界），流式输出时只重渲染尾部，解决长回答每帧 O(n) 的问题。可用 glamour/goldmark 渲染尾部并缓存前缀行。
4. **时间与能力注入**：给渲染函数传一个 `Moment{Now, Tick, Caps, ...}` 快照，禁止在 `View()` 中调用 `time.Now()`、`os.Getenv("TERM")`；测试即可确定性地快照比对。
5. **颜色按角色 + 对比度解析**：用 `lipgloss.AdaptiveColor` 仍是 light/dark 二分；可借鉴 WCAG 对比度选择，并在启动时（raw mode 后、输入循环前）查询 OSC 11 背景色——注意必须与输入读取器共享解析器，否则应答会被当成按键（AtomCode 为此 vendor 了 crossterm）。
6. **键位是数据**：`map[KeyPress]Action` + 挂载时冲突检测；新增 `/` 命令时用 `Outcome{Said|Do(Action)|Refused|Quiet}` 让命令和按键共享实现。OpenTMD 当前要求"新斜杠命令改三处"，可以收敛为注册表 + 一致的 `/help` 生成。
7. **面板仲裁谓词只写一次**：如 `displacesComposer(m)`、`panelIsUp(m)`；plan 模式、审批、向导等占位逻辑集中判断，避免漏改。
8. **Headless surface**：实现一个记录帧的无头终端（Bubble Tea 可用 `teatest`），e2e 测试不依赖 tty；再加一条"无越界绘制"的通用性质测试。
9. **重绘合并**：事件突发时最多合并 N 个事件再画一帧；没有动画时不设定时器（Bubble Tea 中避免无条件 `tea.Tick`）。
10. **密钥不进状态树**：密码/API key 不放进会被克隆、序列化或记录的模型字段，只存长度用于显示。
