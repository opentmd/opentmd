# 11 — atomcode-capabilities：代码智能（codeintel / LSP / DAP）、file_index、datalog、worktree_status

> 源码基准：`/home/jiahua/Desktop/ETC/atomcode`（v5.2.8），crate `crates/atomcode-capabilities`。路径相对 `src/`，行号为近似值。
> 参考文档：`docs/lsp/`、`docs/dap-debugging.md`、`docs/search-discovery.md`。姊妹篇：`10-capabilities-overview-and-tools.md`。

## 概述

本篇覆盖 capabilities crate 中与"理解代码与工作区"相关的子系统：

| 子系统 | 位置 | feature | 一句话 |
|---|---|---|---|
| 符号层 | `codeintel/{lang,symbols,list_symbols,read_symbol,find_references}.rs` + `queries/*.scm` | `codeintel` | tree-sitter 查询抽取定义，无状态、每次重新解析 |
| 调用图层 | `codeintel/{graph,index,trace_*,blast_radius,file_deps}.rs` | `codeintel` | 名称级调用图，按指纹缓存、硬上限中止 |
| 架构证据 | `codeintel/architecture.rs` | `codeintel` | `repo_architecture` 只读放置建议 |
| LSP | `codeintel/lsp/*`、`lsp_tool.rs`、`lsp_policy.rs`、`ide_bridge.rs`、`diagnostics.rs` | `lsp` | 懒启动语言服务器，默认关闭，可退化 |
| DAP | `tools/debug/*` | `tools` | `debug` 工具（debugpy / lldb-dap） |
| `@` 提及索引 | `file_index.rs`（1889 行） | `tools` | TUI 与 daemon `/fs/search` 共用 |
| 请求日志 | `datalog.rs`（1419 行） | `session` | 每回合请求落盘，CAS 去重 |
| 工作区状态 | `worktree_status.rs` + `worktree_status/{detail,task_probe}.rs` | 常驻 | `git status` 解析、`git_status` 工具、回合开始提醒 |

共同的设计取向：**能退化就退化、不确定就说明、不给"半份"答案**——索引超限直接放弃而非返回部分图；LSP 不可用是"成功的不可用"；搜索被截停不报告"不存在"。

---

## 1. 职责与依赖

```
codeintel feature ──► tree-sitter + 12 语法 crate（rust python javascript typescript go java c cpp c-sharp html php kotlin-sg）
                       + toml（读 Cargo.toml 等） + ignore（gitignore 感知遍历）
lsp feature       ──► tools + codeintel + which（找服务器二进制）+ url（file:// URI）
session feature   ──► datalog（以及 instructions、search）
```

- 只依赖 `atomcode-kernel` 的 `Tool`/`ToolRegistry`/`LifecycleHooks`/`ToolMiddleware`。
- `codeintel_tool_names()` **刻意不含 `lsp`**：注释说明"一个 Cargo feature 不应悄悄在每个 codeintel 使用方里暴露一个会起进程的工具"，LSP 必须由设置显式开启。

### 1.1 模块地图

| 文件 | 行数 | 内容 |
|---|---:|---|
| `codeintel/mod.rs` | 325 | 注册、`LspSettings`、`display_path`、`narrow_by_file`、`ambiguous_symbols` |
| `codeintel/lang.rs` | 207 | `Lang` 枚举、扩展名映射、查询选择 |
| `codeintel/symbols.rs` | 379 | `Symbol`、`extract_symbols`、`extract_symbol`、`skeleton` |
| `codeintel/graph.rs` | 356 | `CodeGraph` 数据结构与遍历 |
| `codeintel/index.rs` | 754 | 构建图、`CodeIndex` 缓存、`IndexLimits`、`resolve_callee` |
| `list_symbols.rs` / `read_symbol.rs` / `find_references.rs` | 180 / 204 / 227 | 符号层工具 |
| `trace_callers.rs` / `trace_callees.rs` / `trace_chain.rs` | 264 / 214 / 263 | 图遍历工具 |
| `blast_radius.rs` / `file_deps.rs` | 177 / 155 | 文件级影响分析 |
| `architecture.rs` | 1068 | `repo_architecture` |
| `lsp/{jsonrpc,client,manager,registry,options,trace,types}.rs` | 238/1572/1074/147/609/171/124 | LSP 客户端栈 |
| `lsp_tool.rs` / `lsp_policy.rs` / `diagnostics.rs` / `ide_bridge.rs` | 920 / 60 / 152 / 1078 | `lsp` 工具、策略类型、旧 `diagnostics` 别名、IDE 桥 |
| `queries/*.scm` | — | 每语言定义查询 + 部分语言调用查询 |

---

## 2. 符号层（无状态）

### 2.1 语言支持（`lang.rs`）

| `Lang` | 扩展名 | 定义查询 | 调用查询 | 进入调用图（`is_indexed`） |
|---|---|---|---|---|
| Rust | `rs` | rust.scm (25 行) | rust_calls | ✓ |
| Python | `py pyi` | python.scm (15) | python_calls | ✓ |
| JavaScript | `js mjs cjs` | javascript.scm (28) | javascript_calls | ✓ |
| TypeScript | `ts mts` | typescript.scm (32) | javascript_calls（共享） | ✓ |
| Tsx | `tsx jsx` | typescript（tsx 语法） | javascript_calls | ✓ |
| Go | `go` | go.scm (11) | go_calls | ✓ |
| Java | `java` | java.scm (16) | java_calls | ✓ |
| Kotlin | `kt kts` | kotlin.scm (28) | kotlin_calls (14) | ✓ |
| C | `c h` | c.scm (14) | — | ✓（仅符号节点，无调用边） |
| Cpp | `cc cpp cxx hh hpp hxx` | cpp.scm (21) | — | ✓（同上） |
| CSharp | `cs` | csharp.scm (20) | — | ✗ |
| Html | `html htm` | html.scm (8) | — | ✗ |
| Php | `php` | php.scm (25) | — | ✗ |

注：`.h` 归 C、`.jsx` 归 Tsx 语法（tsx 语法是 JSX 超集）。`index.rs` 第 141 行 `INDEXED_EXTS = rs py js jsx mjs cjs ts mts tsx go java c h cc cpp cxx hpp hh kt kts`——C/C++ 在列（但无调用查询，只贡献符号节点）；`pyi`/`hxx` 不在列。

### 2.2 查询约定（`queries/*.scm`）

- 定义查询：每个匹配捕获 `@definition`（整个节点，给出行/字节范围）+ `@name`（标识符）。
  - rust.scm：`function_item`、`impl_item` 的 `type`、`struct_item`、`enum_item`、`trait_item`、`const_item`、`static_item`、`type_item`。
  - python.scm：`function_definition`、`class_definition`、`decorated_definition`。
  - typescript.scm：function、class、interface、type alias、enum、`method_definition`、`lexical_declaration` 中的箭头函数、`export_statement` 包装。
- 调用查询：捕获 `@callee`。
  - rust_calls：`call_expression` 的 `function` 为 `identifier`、`scoped_identifier` 的 `name`、`field_expression` 的 `field`（方法调用）。
  - go_calls：`identifier` 或 `selector_expression` 的 `field`。
  - 只取**最后一段名字**——这正是后面"名称级解析"的来源。

### 2.3 `symbols.rs`

```rust
pub struct Symbol { pub name: String, pub kind: String /* tree-sitter 节点类型 */,
                    pub start_line: usize, pub end_line: usize, pub start_byte: usize, pub end_byte: usize }
pub fn extract_symbols(lang: Lang, src: &str) -> Vec<Symbol>;      // 按字节范围去重（export 包装与内部声明重复命中）
pub fn extract_symbol(lang: Lang, src: &str, name: &str) -> Option<…>;
pub fn skeleton(path: &Path, src: &str, display: &str) -> Option<String>; // 签名骨架，单签名 SIG_MAX = 2000 字符
```

- 每次调用**重新解析**，不缓存——符号层故意保持无状态，文件刚被编辑也总是正确。
- `skeleton` 被 `read_file` 用于大文件概览（见 10 篇 §7.1）。

### 2.4 符号层工具

| 工具 | Schema | 行为 |
|---|---|---|
| `list_symbols` | `{file_path}` | 列出文件内定义：`kind name  Lstart-end` |
| `read_symbol` | `{file_path, symbol}` | 只返回该符号的源码（带行号）；同名多处时列出候选（`ambiguous_symbols`） |
| `find_references` | `{symbol, path?}` | **纯文本扫描**（词边界匹配），`MAX_REFS = 200`，单行截 `MAX_LINE = 300`；不依赖图，因此对任何语言都可用 |

---

## 3. 调用图层

### 3.1 数据结构（`graph.rs`）

```rust
pub type SymbolId = u64;                       // make_id(file, name, start_line) 的哈希
pub enum SymbolKind { Function, Method, Struct, Class, Trait, Interface, Enum, Constant,
                      Variable, Module, Import, TypeAlias, Other }
pub enum Visibility { Public, Private, Protected, Internal, Unknown }   // 当前构建路径多为 Unknown（待确认）
pub struct SymbolNode { id, name, kind, visibility, file: PathBuf, start_line, end_line, signature: String }
pub enum EdgeKind { Calls, Imports, Inherits, Implements, References }
pub struct Edge { pub to: SymbolId, pub kind: EdgeKind, pub line: usize }

pub struct CodeGraph {
    nodes: HashMap<SymbolId, SymbolNode>,
    edges_out: HashMap<SymbolId, Vec<Edge>>,   // caller → callee
    edges_in:  HashMap<SymbolId, Vec<Edge>>,   // callee → (Edge.to = caller！)
    file_symbols: HashMap<PathBuf, Vec<SymbolId>>,
    file_mtimes:  HashMap<PathBuf, …>,
    #[serde(skip)] name_index: HashMap<String, Vec<SymbolId>>,
}
```

- **约定陷阱**：`edges_in` 中 `Edge.to` 存的是**调用者**，即"反向边的目标"。读代码时极易误解。
- 遍历：`trace(id, dir, depth)` BFS（带 visited）；`shortest_path(from, to, max_hops)`；`file_dependents(file)`（直接 + 传递依赖文件）。
- `EdgeKind` 预留了 Imports/Inherits/Implements/References，但当前构建只产出 `Calls`。

### 3.2 构建（`index.rs`）

```
build_graph(root, dirs)
  └─ walk(root)  ← ignore::WalkBuilder（gitignore 感知）+ pathutil::is_skip_dir + skip_dir_for(dirs)
       │           只收 INDEXED_EXTS；累计文件数/字节数
       │           超 IndexLimits{max_files: 20_000, max_total_bytes: 256 MiB} → IndexError（整次中止，issue #1538）
       ▼
  对每个文件：
    extract_symbols → SymbolNode（classify_symbol_kind：ts 节点类型 → SymbolKind）
    extract_calls   → (callee_name, line)，归属到**最内层**包围它的函数/方法；跳过自调用
       ▼
  resolve_callee(caller_file, name) → 候选 name_index[name] 打分：
       同文件 4 ＞ 同目录 2 ＞ 同顶层目录 1 ＞ 0
       平分 → 取 (file, line) 最小者（确定性，测试 tie_break_resolution_is_deterministic）
       ▼
  插入 edges_out / edges_in
```

- **不解析 import、不做类型推断**：`foo.bar()` 只按 `bar` 解析。不同包的同名函数会靠"距离评分"挑一个，并非精确。
- `build_graph` 在超限时返回**空图**（而非部分图）；工具层看到 `IndexError` 会如实报告"仓库过大，改用 grep/LSP"。

### 3.3 缓存（`CodeIndex`）

```rust
pub struct CodeIndex { cache: Mutex<Option<(Fingerprint, Arc<CodeGraph>)>>, skip: SkipDirs }
impl CodeIndex { pub fn get(&self, root:&Path) -> Result<Arc<CodeGraph>, IndexError>;
                 pub fn get_limited(&self, root:&Path, limits: IndexLimits) -> …; }
```

- 指纹 = 所有索引文件 `(path, mtime_ns, len)` 的哈希。每次查询都要**重新走一遍目录**计算指纹（stat，不读内容），变化才重建——用纳秒 mtime + 长度，解决"同一秒内两次编辑不触发重建"（测试 `same_second_edit_triggers_rebuild`）。
- 只在内存，**不落盘**。
- 工具在 `tokio::task::spawn_blocking` 中调用（解析是 CPU 密集）。

### 3.4 图工具

| 工具 | Schema | 输出要点 |
|---|---|---|
| `trace_callers` | `{symbol, depth = 3 (≤ 5), file?}` | 缩进树：`caller (file:line)`；`file` 为路径**后缀**，用于消歧（`narrow_by_file`） |
| `trace_callees` | 同上 | 被调用者树 |
| `trace_chain` | `{from, to, file?}` | 最短调用路径，≤ 10 跳；不可达时明确说明 |
| `blast_radius` | `{file}` | `Blast radius for X:` / `DIRECT DEPENDENTS (n files)` / `INDIRECT DEPENDENTS (n files)` / `TOTAL IMPACT: n files` |
| `file_dependencies` | `{file}` | 该文件调用到的其他文件 |

- 符号同名多处且未给 `file` → 返回候选列表让模型重试（`ambiguous_symbols`），不随便挑。
- 路径显示用 `display_path`（`…/最后三段`）节省 token。
- 注册：`register_codeintel_tools(reg, dirs)`，图工具共享同一个 `Arc<CodeIndex>`。

### 3.5 `repo_architecture`（architecture.rs）

- Schema（`deny_unknown_fields`）：`{action: "overview" | "placement", task?: string (≤ 2048), keywords?: string[] (≤ 8), include_call_graph: bool = false}`。
- 只读证据收集：Cargo workspace / npm package 边界、`AGENTS.md` / ADR 摘录、按关键字给出"新代码应放在哪个 crate/目录"的候选及理由。
- 单文件读取上限 64 KiB，输出上限 32 KiB。
- 不在默认 codeintel 集合中，**只能由显式 row 挂载**（10 篇 §12 目录策略）。

---

## 4. LSP

### 4.1 分层

```mermaid
flowchart TB
  T[lsp 工具 lsp_tool.rs] --> M[LspManager manager.rs]
  T --> B[IDE bridge ide_bridge.rs]
  M --> R[LspServerRegistry registry.rs]
  M --> O[options.rs init_options/settings 展开]
  M --> C[LspClient client.rs]
  C --> J[jsonrpc.rs Content-Length 帧]
  C --> TR[trace.rs JSONL 追踪]
  P[lsp_policy.rs LspMode/LspTrace/LspOptions] --> M
```

### 4.2 JSON-RPC 帧（`lsp/jsonrpc.rs`）

- `Content-Length:` 头 + `\r\n\r\n` + 正文。
- 防御上限：单消息 16 MiB、单头行 8 KiB、头块 64 KiB——恶意或失控服务器不能让进程 OOM。

### 4.3 客户端（`lsp/client.rs`，1572 行）

- `initialize`：声明 `workspace.applyEdit = false`；`general.positionEncodings` 提供 UTF-8/UTF-16/UTF-32，按服务器选择换算列号。
- 处理服务器→客户端请求：`workspace/configuration`（返回展开后的 settings）、`client/registerCapability`、`window/workDoneProgress/create` 等；**拒绝** `workspace/applyEdit` 与 `window/showDocument`——LSP 只用于查询，绝不让服务器改文件或开窗口。
- 文档同步：首次 `didOpen`（version 1），之后**全文** `didChange`（不做增量 diff，简单可靠）。
- 超时：请求 30 s，`shutdown` 5 s。
- 诊断：push（`publishDiagnostics`）与 pull（`textDocument/diagnostic`，`refresh_pull_diagnostics`）均支持。

### 4.4 注册表（`lsp/registry.rs`）

| 扩展名 | 默认服务器 |
|---|---|
| `rs` | `rust-analyzer` |
| `ts tsx js jsx` | `typescript-language-server --stdio` |
| `py` | `pylsp` |
| `go` | `gopls serve` |
| `java` | `jdtls` |

`[lsp] auto_detect = true` 时使用 `with_defaults`；`[lsp.servers.<ext>]` 覆盖/新增 `command/args`。

### 4.5 管理器（`lsp/manager.rs`）

```rust
impl LspManager {
  pub fn with_registry_and_delay(registry, settle_delay_ms) -> Self;
  pub fn with_policy(self, policy: LspSettings) -> Self;
  pub fn feature_mode(&self, path, operation) -> LspMode;   // On / Auto / Off（按 features.* 逐项）
  pub fn check_feature(&self, path, operation) -> Result<(), String>;
  pub async fn ensure_server(&self, root, path) -> bool;
  pub async fn sync_document(..); pub async fn notify_file_changed(..) -> bool;
  pub async fn definition / references / hover / document_symbols(..);
  pub async fn diagnostics(&self, path) -> Vec<Diagnostic>; pub async fn all_diagnostics(&self);
  pub async fn status(&self) -> Value; pub async fn probe(..); pub async fn reload(&self, cancel) -> Result<Value,String>;
}
```

- **懒启动**：按 `ClientKey`（服务器 + 工作区根）首次需要时才启动；启动前 `which` 检查二进制，启动预算 30 s。
- **粘性不可用缓存**：启动失败的服务器记为 unavailable，后续调用直接退化，不反复尝试；`reload` 清除缓存并重启。
- **空结果重试**：仅当 hover/definition/references/document_symbols **成功但为空**（服务器仍在索引）时重试；`retry_attempts` 1–5（含首次，默认 1 = 不重试），`retry_interval_ms` 0–10000（默认 5000），总预算 30 s。错误不重试。
- 诊断 `settle_delay_ms`（默认 150）：文件变更后等待服务器发布诊断再读取。

### 4.6 策略与选项（`lsp_policy.rs`、`lsp/options.rs`、docs/lsp/configuration.md）

```rust
pub enum LspMode { On, #[default] Auto, Off }
pub enum LspTrace { #[default] Off, Messages, Verbose }
pub struct LspFeatures { definition, references, hover, diagnostics, document_symbols: Option<LspMode> }
pub struct LspOptions {   // [lsp.servers.<id>] 下，deny_unknown_fields
  disabled: bool, retry_attempts: Option<u32>, retry_interval_ms: Option<u64>,
  init_options_mode: LspMode, init_options_file: Option<PathBuf>, init_options: Option<Value>,
  settings_file: Option<PathBuf>, settings: Option<Value>, features: LspFeatures }
```

- `features.<op>` 逐操作开关，未设回落到全局默认，再回落 `Auto`。
- `init_options` 与 `init_options_file` 互斥；文件 ≤ 1 MiB；相对路径相对**用户配置目录**。
- 变量展开：`${workspaceFolder}`、`${workspaceUri}`、`${fileDir}`、`${fileDirUri}`、`${HOME}`、`${env:VAR}`；展开值只留在活动客户端内（`lsp_policy.rs` 头注释 "expanded values remain private to live clients"），不进日志/状态输出。
- `ATOMCODE_LSP_INIT_OPTIONS=off` 全局禁用 init options 注入（排障用）。
- `mod.rs::LspSettings` 默认：`enabled = false`、`auto_detect = false`、`settle_delay_ms = 150`；`register_lsp_tool` 仅在 enabled 或配置了 IDE 发现/连接时注册并返回 true。

### 4.7 追踪（`lsp/trace.rs`）

- `LspTrace::Messages|Verbose` 时写 JSONL；文件权限 0600；总大小 8 MiB、单记录 256 KiB 上限；内容**脱敏**（token/密钥类字段）。

### 4.8 `lsp` 工具（`lsp_tool.rs`，920 行）

| 参数 | 说明 |
|---|---|
| `operation` | `definition | references | hover | diagnostics | document_symbols | status | probe | reload | inspect` |
| `file_path` | 除 status/reload 外必填；工作区相对或工作区内绝对路径 |
| `line` / `character` | **1 起始**（IDE 模式下 character 为 UTF-16 列；工具内部换算为 LSP 0 起始 + 协商编码） |
| `symbol` / `occurrence` | 仅 IDE：用行内字面符号代替列号；歧义时 `occurrence` 指定第几个（1 起始） |
| `window_id` | IDE 窗口 id（来自 status），多个活动窗口匹配时必填 |
| `severity` | 诊断过滤 `error | warning | all`（默认 error） |
| `backend` | `auto | ide | local`：auto 使用已配置的 IDE 桥；local 需要 `lsp.enabled`。描述原文强调 **No silent fallback** |
| `timeout_secs` | 1–120，默认 20 |

- `document_symbols` 输出大纲最多 500 项。
- 服务器不可用 → 返回**成功**的 "unavailable" 说明（可退化），让模型改用 `find_references`/`grep`，而不是当错误反复重试。
- CLI 对应：`atomcode lsp probe --file <path> --method document-symbols`。
- `diagnostics` 独立工具（`diagnostics.rs`）为**已弃用别名**，转发到 `lsp operation=diagnostics`。

### 4.9 IDE 桥（`ide_bridge.rs`，1078 行）

- 让 agent 复用编辑器（VS Code/JetBrains 插件）里已运行的语言服务。
- 发现：读取 `~/.atomcode/ide-bridge/` 下的发现文件（端口 + token）；只连 **loopback HTTP**，`Authorization: Bearer <token>`；每次探测 800 ms 超时。
- `backend=ide` 强制走桥；`auto` 使用已配置的桥；`local` 走本地服务器。**不做静默回退**（`lsp_tool.rs` schema 描述 "No silent fallback"）——避免模型以为拿到的是编辑器缓冲区语义，实际却来自磁盘上的旧文件。

---

## 5. DAP：`debug` 工具（`tools/debug/`；docs/dap-debugging.md）

| 文件 | 行数 | 内容 |
|---|---:|---|
| `client.rs` | 293 | DAP 协议客户端（同样 Content-Length 帧） |
| `discovery.rs` | 140 | 适配器发现 |
| `mod.rs` | 412 | 工具、会话管理 |
| `tests.rs` + `fixture.py` | 469 | 端到端（需 debugpy） |

- 动作：`launch, status, wait, set_breakpoints, threads, stack_trace, scopes, variables, evaluate, continue, step_in/step_over/step_out, pause, terminate`。
- 令牌：`launch` 返回 `session_id`；每次停止产生 `stop_id`，`scopes/variables/evaluate` 必须带当前 `stop_id`，防止模型用过期帧引用。
- 上限：列表类 `count ≤ 50`；`timeout` 1–30 s（默认 15）。
- **恒 Risky**（`launch` 会执行程序，`evaluate` 能执行任意表达式）。
- 适配器发现：
  - Python：`.venv` → `venv` → `$VIRTUAL_ENV` → PATH 上的 python，运行 `python -I -m debugpy.adapter`（`-I` 隔离模式）；**永不自动安装** debugpy。
  - 原生：`lldb-dap` / `lldb-vscode`。
- 配置：`[dap] enabled`（默认开）；`[dap.adapters.<id>] command / args` 覆盖。
- 每个工具实例一个会话，不持久化。

---

## 6. `@` 提及文件索引（`file_index.rs`，1889 行）

TUI 输入框 `@` 补全与 daemon `/fs/search` 共用，因此逻辑在 capabilities 而非前端。

### 6.1 提及检测

```rust
pub fn detect_at_mention(input: &str, cursor: usize) -> Option<&str>;
pub fn detect_at_mention_range(..) -> Option<Range<usize>>;
pub fn format_at_mention_replacement(entry: &Entry) -> String;
pub fn split_token(tok: &str) -> (scope_dir, filter);
```

规则：取光标前**最右**的 `@`；`@` 前必须是空白或输入开头（所以 `user@example.com` 不触发——测试 `detect_email_at_does_not_trigger`）；`@` 到光标之间无空白；token 延伸到下一个空白。
替换：目录保留 token 激活（以 `/` 结尾继续补全下一级），文件后加空格结束。

### 6.2 过滤与排序（`filter_entries`）

- `split_token("src/ag")` → scope `src/`、filter `ag`。
- filter 为空 → 只列 scope 的**直接子项**；否则 scope 下大小写不敏感子串匹配。
- 排序：直接子项优先 → 目录优先 → 字母序；最多 30 条。

### 6.3 索引

| 常量 | 值 | 说明 |
|---|---|---|
| `ALWAYS_INDEX_DIRS` | `.claude`, `.agents` + 本产品项目目录（`.atomcode`） | 即使被 gitignore 也索引，各 ≤ 2000 项（测试 `large_allowlisted_dir_does_not_starve_source_files`） |
| `STALE_TTL` | 3 s | 过期后后台重走（`stale_cache_refresh_picks_up_new_files`） |
| `MAX_INDEX_ENTRIES` | 50 000 | |

```rust
pub struct Entry { pub rel_path: String /* '/' 分隔，目录以 '/' 结尾 */, pub is_dir: bool, pub depth: usize }
pub struct FileIndex { /* RefCell，非 Sync：属于 UI 线程 */ }
impl FileIndex {
  pub fn build_async(..); pub fn filter(..)          // 未建好时做浅层预热扫描，保证首个 @ 立刻有结果
  pub fn filter_blocking(..); pub fn files_blocking(..); pub fn search_blocking(..) // 完整遍历
  pub fn reset(..)                                     // Drop 时经 AtomicBool 取消进行中的遍历
}
```

- 跳过 `.git`；gitignore 不继承仓库根以上的祖先目录；仅 jj 管理（无 `.git`）的检出仍遵守自身 `.gitignore`（`a_jj_only_checkout_still_respects_its_own_gitignore`）。

---

## 7. 请求数据日志（`datalog.rs`，1419 行，`session` feature）

用途：**可选**记录每回合发给模型的请求（上下文构成、token 估算、增量），用于成本与缓存命中分析。

### 7.1 配置与路径

```rust
pub struct DatalogConfig { pub enabled: bool, pub dir: Option<PathBuf> }
pub struct DatalogHook;  // impl LifecycleHooks + ToolMiddleware
```

- `resolve_log_dir`：`<root>/<项目目录名>-<路径哈希 8 位>`；root 默认 `<user_dir>/datalog`；支持 `~`；相对 root 视为项目内。
- 每回合三文件：`<stem>.md`（人读：`### Turn N`、`, dur=Nms`）、`<stem>.jsonl`（记录）、`<stem>.cas.jsonl`（内容寻址仓）；重名加 `-N`。
- Unix 权限：目录 0700、文件 0600（测试 `creates_private_directory_and_files`）。

### 7.2 记录格式（`RECORD_FORMAT_VERSION = 2`）

```json
{"v":2,"step":3,"session_id":"…","turn_id":"…","request_id":"…","model":"…",
 "context_window":200000,"message_count":42,"estimated_tokens":51234,
 "context_breakdown":{…},
 "request_delta":{"previous_estimated_tokens":…,"estimated_token_change":…,
                  "common_prefix_messages":…,"suffix_estimated_tokens":…},
 "tool_count":17,"message_refs":[1,2,5],"tool_refs":[3,4],"options":{…},"cache_epoch":…}
```

CAS 行：`{"i": <id>, "k": "m"|"t", "c": <消息或工具定义正文>}`，按 sha256 驻留（intern），同一消息在多步之间只存一次。

- `build_cas_index` + `rehydrate_record` 还原完整快照；缺失 blob → `null`，**保持数组长度**（测试 `intern_dedupes_repeats_and_rehydrate_round_trips`）。
- v1 = 旧格式完整快照（仍可读）。
- `request_delta.common_prefix_messages` 直接反映提示缓存前缀是否稳定。

### 7.3 写入模型

- 单写线程，`WriteOp { Initialize, Append, Barrier, BarrierSync }`；IO 等待 500 ms、同步屏障 2 s。
- **尽力而为、不重试**：日志失败绝不影响回合。
- 并发多会话各自生成独立文件对（`concurrent_hooks_create_distinct_session_scoped_file_pairs`）。

---

## 8. 工作区状态（`worktree_status`）

三个用途、三个层次，且与会话 `/diff`、回退用的影子仓库（rewind shadow repo）**相互独立**。

### 8.1 `worktree_status.rs`：轻量列表

```rust
pub enum Status { Added, Modified, Deleted, Renamed, Copied, Untracked, Conflicted, Other }
pub struct WorktreeFile { pub path: String, pub staged: Option<Status>, pub unstaged: Option<Status>, /* +/- 行数 */ }
pub fn read(at: &Path) -> Result<Vec<WorktreeFile>, …>;   // git status --porcelain -z + git diff --numstat -z HEAD
pub fn file_diff(at: &Path, path: &str) -> …;              // git diff HEAD -- <path>
fn parse_porcelain_z(..); fn parse_numstat_z(..);
```

- 用 `-z`（NUL 分隔）避免文件名中空格/换行/引号转义问题。
- 未跟踪文件行数计为 0。
- git 子进程环境：`GIT_PAGER=cat`、`GIT_TERMINAL_PROMPT=0`。

### 8.2 `detail.rs`：`git_status` 工具后端

```
git -c filter.<f>.clean= -c filter.<f>.process= -c filter.<f>.required=false …(≤64 个已配置过滤器)
    status --porcelain=v2 --branch --ahead-behind -z --untracked-files=all
           --ignore-submodules=dirty --renames
```

- **安全关键**：`git status` 会为脏检测运行 clean/process 过滤器（如 git-lfs、自定义过滤器）——即执行仓库配置的程序。先列出已配置过滤器并用 `-c` 置空，保证只读工具不执行项目代码。
- 限制：`TIMEOUT 5s`、`MAX_FILES 100`（超出 `truncated: true`）、`MAX_RESULT 16 KiB`。
- 类型：`Detail{branch, head, upstream, ahead, behind, staged, unstaged, untracked, conflicted, truncated}`、`Change{path, status, original_path}`、`Failure{NotWorktree, Timeout, OutputLimit, GitFailed, InvalidOutput}`。

### 8.3 `task_probe.rs`：回合开始提醒

- `WorktreeStatus { Clean, Dirty, NotWorktree, Unknown }`；探测超时 2 s，输出上限 64 KiB。
- `reminder(turn)` 生成 `=== WORKTREE AT START OF USER INPUT (turn N) ===` 段落：Dirty/Unknown 时警告模型**不要清理或丢弃已有改动**（与 bash 分类器拦截 `git reset --hard`/`git clean -f` 相呼应）；**不包含文件名**（省 token、避免泄漏）。

---

## 9. 关键流程：一次 `trace_callers` 调用

```
model → trace_callers{symbol:"run_loop", depth:3}
  → spawn_blocking
     → CodeIndex::get(root)
         → 遍历计算指纹 (path, mtime_ns, len)  ──超限──► IndexError → "repository too large…" (is_error)
         → 指纹未变 → 复用 Arc<CodeGraph>；变了 → build_graph
     → name_index["run_loop"] → 0 个: "symbol not found"；>1 且无 file: 候选列表
     → graph.trace(id, In, 3)   // edges_in, Edge.to = caller
  → 格式化缩进树 + display_path
```

---

## 10. 配置与环境变量

| 键 | 默认 | 说明 |
|---|---|---|
| `[lsp] enabled` | false | 是否注册 `lsp` 工具 |
| `[lsp] auto_detect` | false | 使用内置默认服务器表 |
| `[lsp] settle_delay_ms` | 150 | 诊断等待 |
| `[lsp.servers.<id>]` | — | `command/args/disabled/retry_*/init_options*/settings*/features.*` |
| `ATOMCODE_LSP_INIT_OPTIONS=off` | — | 禁用 init options 注入 |
| IDE bridge 发现目录 | `~/.atomcode/ide-bridge/` | |
| `[dap] enabled` | true | |
| `[dap.adapters.<id>]` | — | `command/args` |
| `DatalogConfig{enabled, dir}` | 关 | 请求日志 |
| `IndexLimits` | 20 000 文件 / 256 MiB | 代码图上限（代码常量） |

---

## 11. 扩展点

1. **新语言**：在 `lang.rs` 加 `Lang` 变体与扩展名，添加 `queries/<lang>.scm`（`@definition` + `@name`）及可选 `<lang>_calls.scm`（`@callee`），在 `index.rs::classify_symbol_kind` 映射节点类型，并决定是否加入 `INDEXED_EXTS`。
2. **新图边类型**：`EdgeKind` 已预留 Imports/Inherits/Implements/References，需要在 `index.rs` 产出。
3. **新 LSP 服务器**：配置即可（`[lsp.servers.<ext>]`），无需改代码。
4. **新 DAP 适配器**：`[dap.adapters.<id>]` 或扩展 `discovery.rs`。
5. **datalog 消费者**：读 `.jsonl` + `.cas.jsonl`，用 `rehydrate_record` 语义还原。

---

## 12. 测试（代表性）

| 区域 | 测试 |
|---|---|
| index.rs | `builds_cross_file_call_edges`, `same_second_edit_triggers_rebuild`, `tie_break_resolution_is_deterministic`, `caller_attribution_is_per_file`, `oversize_file_limit_aborts_walk`, `default_excludes_skip_temp_and_build_dirs` |
| file_index.rs | `detect_email_at_does_not_trigger`, `large_allowlisted_dir_does_not_starve_source_files`, `stale_cache_refresh_picks_up_new_files`, `a_jj_only_checkout_still_respects_its_own_gitignore` |
| datalog.rs | `intern_dedupes_repeats_and_rehydrate_round_trips`, `concurrent_hooks_create_distinct_session_scoped_file_pairs`, `creates_private_directory_and_files` |
| LSP | 单元测试用假服务器；`lsp-e2e` feature 下对真实服务器端到端 |
| DAP | `tools/debug/tests.rs` + `fixture.py`（需本机 debugpy） |

---

## 13. 设计陷阱

1. **名称级调用图会误连**：同名函数靠"距离"评分挑一个；方法调用只看方法名。结果应被当作"线索"，工具描述也应提示模型用 `read_symbol` 验证。
2. **`edges_in` 的 `to` 是调用者**：命名反直觉，新增遍历代码前务必确认方向。
3. **部分图比没有图更危险**：`blast_radius` 基于半个仓库会给出错误的"影响很小"。所以超限直接失败。
4. **秒级 mtime 不够**：同一秒内的两次编辑会漏掉重建；用纳秒 + 长度。
5. **LSP 服务器是不受信的外部进程**：限制帧大小、拒绝 applyEdit/showDocument、展开后的配置值不外泄、trace 脱敏 0600。
6. **"空结果"≠"无结果"**：服务器索引期间返回空，需要有限次重试，但错误不应重试。
7. **`git status` 会执行代码**：clean/process 过滤器；只读工具要显式禁用。
8. **`@` 检测要避开邮箱**：要求 `@` 前为空白或开头。
9. **gitignore 的 allowlist 目录可能很大**：给每个 allowlist 目录单独配额，防止饿死源码条目。
10. **日志不能影响主流程**：单写线程 + 有界等待 + 不重试。

---

## 14. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

OpenTMD 现有 `internal/graph`（`go/parser` 解析 Go、名称级边、gob 缓存 `.opentmd/graph.gob`、`MarkDirty` 后懒重建）、`internal/semantic`（tree-sitter）、`internal/lsp`。对照建议：

| AtomCode | OpenTMD 现状 | 建议 |
|---|---|---|
| `resolve_callee` 距离评分（同文件 4 / 同目录 2 / 同顶层 1）+ 确定性平分 | `base()/matches()` 名称匹配，同名跨包被合并 | 引入同样的评分与 `(file,line)` 最小平分，或利用 Go 的 import 信息精确到包（Go 天然可做，比 AtomCode 更准） |
| `IndexLimits` 超限**整体失败**，不给部分图 | 待确认是否有上限 | 增加文件数/字节数上限，超限返回明确错误让模型改用 grep |
| 指纹 `(path, mtime_ns, len)` 自动失效 | `Runtime.Execute` 在写工具后 `MarkDirty` | 外部编辑（用户在 IDE 中改）不会触发 MarkDirty；可加 mtime+size 指纹兜底 |
| 多语言 tree-sitter 定义/调用查询 | 图仅 Go；`semantic` 用 tree-sitter | 复用 `semantic` 的语法为图增加 TS/Python 的 `@callee` 查询 |
| `trace_*` 的 `file` 后缀消歧 + 歧义时返回候选 | 待确认 | 同名符号时返回候选而非任选 |
| LSP：默认关、懒启动、粘性不可用、空结果有限重试、拒绝 applyEdit、帧上限 | `internal/lsp` | 加入帧大小上限与 applyEdit 拒绝；"不可用"作为成功结果返回以免模型重试 |
| `git_status` 禁用 clean/process 过滤器 | `bash` 执行 git | 若新增 git 状态工具或回合提醒，务必加 `-c filter.*.process=` 防执行仓库程序 |
| 回合开始的脏工作区提醒（不含文件名） | 无 | 在 `buildSystemPrompt` 或首轮注入"工作区有未提交改动，不要 reset/clean" |
| `@` 提及索引（TUI/daemon 共用、邮箱不触发、allowlist 配额） | TUI 补全待确认 | 把索引逻辑放到共享包，daemon 与 TUI 复用 |
| datalog CAS 去重 + `common_prefix_messages` | 无 | 调试 DeepSeek 前缀缓存命中率时可借鉴：记录每步请求的公共前缀消息数 |
| DAP `stop_id` 防陈旧帧 | 无 DAP | 若做调试工具，使用会话/停止令牌模式 |
