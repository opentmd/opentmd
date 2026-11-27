# 10 — atomcode-capabilities：总体模块地图与工具层（tools/）

> 源码基准：`/home/jiahua/Desktop/ETC/atomcode`（workspace 版本 5.2.8），crate `crates/atomcode-capabilities`。
> 本文所有路径若无特别说明，均相对 `crates/atomcode-capabilities/src/`。行号为撰写时的近似位置，可能随上游漂移。
> 姊妹篇：`11-capabilities-codeintel.md`（codeintel / LSP / DAP / file_index / datalog / worktree_status）。

## 概述

`atomcode-capabilities` 是 AtomCode 分层架构中的 **L1「能力层」**：它在 L0 内核 `atomcode-kernel`
定义的抽象（`Tool`、`ToolMiddleware`、`ToolRegistry`、`LifecycleHooks`、`RequestCtx`）之上，提供
**具体的工具实现、审批/安全中间件、执行世界（world）抽象、提供商适配、会话存储、MCP、技能、记忆**等可复用"能力"。
它**只依赖 kernel**（以及可选的 i18n / auth / config 叶子 crate），**绝不依赖 `atomcode-core`/`atomcode-coding`/harness**，
从而保证任何上层产品（coding 产品、daemon、eval 树、第三方嵌入方）都能按需装配。

本篇聚焦 `tools/`（约 4.3 万行，43 个 `.rs` 文件），覆盖：

- crate 的 Cargo feature 与模块地图；
- 工具注册（registered ≠ mounted）与目录策略（tool catalog policy）；
- 每个工具的参数 schema、行为、风险等级、输出格式、截断策略与错误处理；
- 审批中间件链：`ApprovalMiddleware`、`WriteApprovalGate`、`BashWorkspaceGate`、`CredentialBashGate`、`SensitivePathGate`、`PermissionRuleGate`、`RepairToolArgsMiddleware`、`ArtifactMiddleware`；
- shell / PowerShell 执行细节、破坏性命令分类器、只读判定；
- 编辑工具的多级匹配算法与 `apply_patch` 严格补丁；
- web 工具（SSRF 防护、HTML→文本、五后端搜索故障转移）；
- 对 OpenTMD（Go 同类项目）的借鉴。

核心设计信条（`tools/mod.rs` 头注释）：**工具层不做沙箱、不做路径逃逸强制**。相对路径相对 `ctx.working_dir`
解析、`~` 展开；OS 级隔离由嵌入方负责。真正的"边界"来自两处：(1) **world seam**（`world.rs`，把读写/命令交给可替换的执行世界）；
(2) **分层审批中间件**（把 `risk()` 的建议变成真正的闸门）。

---

## 1. 职责与定位

| 维度 | 说明 |
|---|---|
| 层级 | L1 capabilities；L0 = `atomcode-kernel`（只定义机制）；L2+ = `atomcode-coding` / harness / cli（装配与产品策略） |
| 职责 | 提供"机制 + 可注入策略"：工具实现、审批闸门、输出外存（artifact）、执行世界、提供商、MCP、会话、技能、记忆等 |
| 不负责 | 产品装配顺序（由 coding/harness 的"行 row"决定）、UI 呈现、OS 沙箱 |
| 依赖约束 | 唯一内部硬依赖 `atomcode-kernel`；`atomcode-i18n`、`atomcode-auth`、`atomcode-config` 为可选叶子依赖 |
| 工具契约 | `Tool` trait（kernel）：`name / description / parameters_schema / risk(args) / read_only_hint / parallel_safe / self_bounds_output / always_grant_scope / allow_all_group / execute(args, ctx)` |

`Tool::execute` 返回 `ToolResult { call_id, content, is_error, images }`。工具**几乎从不 panic、也几乎不返回 Rust `Err`**：
失败一律以 `is_error=true` 的文本回送模型（in-band），让模型自行恢复。辅助构造函数在 `tools/mod.rs`：`ok()` / `ok_with_images()` / `err()`。

---

## 2. 依赖图与 Cargo feature（`Cargo.toml`）

```
                    ┌──────────────────────┐
                    │   atomcode-kernel    │  (L0: Tool / Middleware / Registry / Lifecycle)
                    └──────────▲───────────┘
                               │ 唯一硬依赖
┌──────────────────────────────┴──────────────────────────────────┐
│                     atomcode-capabilities (L1)                   │
│  可选: atomcode-i18n / atomcode-auth / atomcode-config (叶子)      │
└──────────────────────────────▲──────────────────────────────────┘
                               │
          atomcode-coding / atomcode-harness / atomcode-cli / daemon (装配层)
```

### 2.1 Feature 一览

| feature | 打开的内容（主要依赖） |
|---|---|
| `default` | `provider` + `tools` |
| `tools` | 工具层：`ignore`, `regex`, `grep`(ripgrep 库), `globset`, `encoding_rs`, `chardetng`, `similar`, `tree-sitter`, `tree-sitter-bash`, `sha2`, `image`, `chrono` … |
| `web` | `tools` + `reqwest` + `url` → `web_fetch` / `web_search` |
| `atomgit` | AtomGit REST 工具（`atomgit_repo/pr/issue/api`） |
| `grape` | Grape 平台工具（`grape_project/task/knowledge`） |
| `codeintel` | 12 个 tree-sitter 语法（rust/python/js/ts/go/java/c/cpp/c-sharp/html/php/kotlin-sg）+ `toml` + `ignore` |
| `lsp` | `tools` + `codeintel` + `which` + `url` → `lsp` 工具、IDE bridge |
| `lsp-e2e` | 真实语言服务器端到端测试 |
| `session` | 会话存储；同时打开 `instructions`、`search`；`datalog` 模块挂在此 feature 下 |
| `memory` / `skills` / `mcp` / `plugin` / `migration` / `notify` / `setup` / `instructions` / `search` / `offline` / `cc-hooks` | 各自同名模块 |
| `e2e` / `bench` | 测试与基准（`benches/core.rs`） |

平台依赖：Unix 用 `libc` + `zeroize`；Windows 用 `windows-sys`（Job Object、控制台 API 等）+ `socket2`。
`build.rs` 把 setup 种子文件打成 `tar.zst` 嵌入二进制。dev-deps：`wiremock`、`serial_test`、`ctor`；另有一个 `mcp-test-server` bin。

> 设计要点：**重依赖全部 feature 化**。`codeintel` 的 12 个 C 语法编译很慢，所以默认不开；`lsp` 又单独于 `codeintel`，
> 注释明确写着"一个 Cargo feature 不应悄悄在每个 codeintel 使用方里暴露一个会起进程的工具"（`codeintel/mod.rs::codeintel_tool_names`）。

---

## 3. crate 模块地图（`lib.rs`，246 行）

| 模块 | 条件 | 职责 |
|---|---|---|
| `hooks` | 常驻 | 生命周期钩子（Claude Code 兼容 hooks 在 `cc-hooks`） |
| `reminder` | 常驻 | system-reminder 片段生成 |
| `jsonc` | 常驻 | 带注释 JSON 解析 |
| `team` | 常驻 | 多 agent 团队协作原语 |
| `compaction` | 常驻 | 上下文压缩 |
| `product_dirs` (`ProductDirs`) | 常驻 | 用户树 / 项目目录命名（**由宿主交入，不读全局**） |
| `process_utils` | 常驻 | 进程辅助 |
| `git_branch` | 常驻 | 分支名读取 |
| `pathnorm` / `pathutil`(crate 私有) | 常驻 | 路径规范化、`~` 展开、`is_skip_dir` 统一跳过列表 |
| `world` | 常驻 | **执行世界 seam**：`FileSystem` / `Shell` / `Process` trait，`LocalFs`、`LocalShell` |
| `worktree_status` | 常驻 | git 工作区状态（见 11 篇） |
| `model_cards` | 常驻 | 模型元数据 |
| `datalog`, `session` | `session` | 每回合请求落盘（见 11 篇）、会话存储 |
| `provider` | `provider` | LLM 提供商适配 |
| `askpass` | unix | sudo/ssh 的 askpass 回调通道 |
| `tools`, `image_normalize`, `file_index`, `subagent` | `tools` | 工具层；图片规范化；`@` 提及文件索引（见 11 篇）；子 agent |
| `fs` | `plugin` 或 `mcp` | 文件系统辅助 |
| `proxy` | provider/web/atomgit/grape/mcp 任一 | HTTP 代理 |
| `notify` `setup` `atomgit` `codeintel` `skills` `mcp` `instructions` `search` `memory` `migration` `plugin` | 同名 feature | 各能力 |

测试支持：`#[ctor]` 在测试进程启动时隔离 `ATOMCODE_HOME`，避免测试写到开发者真实目录。

### 3.1 world seam（`world.rs`，2401 行）

头注释的核心论点："一个直接调用 `std::fs::read` 的工具已经把自己的世界写死了；上层只能**请求**它守规矩。换掉世界，
保证就从'承诺'变成'事实'。"

```rust
#[async_trait]
pub trait FileSystem: Send + Sync {
    fn describe(&self) -> String;
    fn root(&self) -> PathBuf;
    async fn read_bytes(&self, path: &Path) -> Result<Vec<u8>, FsError>;
    async fn write_bytes(&self, path: &Path, bytes: &[u8]) -> Result<(), FsError>;
    async fn create_dir_all(&self, path: &Path) -> Result<(), FsError>;
    async fn list(&self, path: &Path) -> Result<Vec<DirEntry>, FsError>;
    async fn info(&self, path: &Path) -> Result<FileInfo, FsError>;
    async fn canonicalize(&self, path: &Path) -> Result<PathBuf, FsError>;
    async fn walk(..); async fn walk_with_options(..);
    async fn search(&self, root: &Path, q: &SearchQuery) -> Result<SearchResult, FsError> { /* 默认实现 */ }
    async fn read_text(..) / write_text(..) / edit_text(..)   // 默认实现：字节是原语，文本派生
}
pub trait Process { async fn next_chunk(&self) -> Option<Chunk>; async fn wait(&self) -> Result<Exit,String>;
                    async fn kill(&self); async fn terminate(&self); async fn collect_within(..); }
pub trait Shell   { fn describe(&self)->String; fn dialect(&self)->ShellDialect; async fn spawn(..);
                    async fn spawn_program(..); async fn powershell(&self)->Option<Arc<dyn Shell>>; fn decode(&self,&[u8])->String; }
```

- **"字节是原语、文本是派生"**：新世界只需实现 5 个字节方法，`read_text`/`edit_text` 自动继承，不会出现"同一文件读文本和读字节不一致"。
- `LocalFs::unfenced()`（工具默认）vs 有围栏的变体（`resolve` / `resolve_write` / `deny_write`，约 958–1067 行）：只读世界在 world 层面就拒绝写，而不是靠工具自觉。
- `open_file` 是**唯一不走 world 的工具**（它作用于"人所在的机器"，见 §7.7）。

---

## 4. 工具子系统总览（`tools/`）

### 4.1 文件地图

| 文件 | 行数 | 内容 |
|---|---:|---|
| `mod.rs` | 1112 | 注册入口、公共辅助（`resolve_path`、`not_found_hint`、`looks_binary`、`run_bounded`…） |
| `bash.rs` + `bash/` | 6079 + 2814 | `bash` 工具、破坏性分类器、只读判定、LocalShell、`run_shell`；`background.rs`（`bash_start/poll/kill`）、`exit_diagnostic.rs`、Windows 编码/诊断 |
| `powershell.rs` | 524 | `pwsh` / `pwsh_start`（Windows） |
| `cd.rs` | 221 | `change_dir` |
| `read.rs` | 1429 | `read_file` |
| `write.rs` | 299 | `write_file` |
| `edit.rs` | 1625 | `edit_file`（多级模糊匹配） |
| `search_replace.rs` | 1367 | 批量查找替换（预览令牌） |
| `apply_patch.rs` + `unified_patch.rs` | 799 + 258 | `import_patch` / `apply_patch` 严格统一 diff |
| `parallel_edit.rs` | 633 | `parallel_edit_files`（每文件一个子 agent） |
| `encoding.rs` | 153 | UTF-8 / GB18030 检测与无损回写 |
| `list.rs` | 256 | `list_directory` |
| `grep.rs` / `glob.rs` / `ast_grep.rs` | 711 / 483 / 381 | 搜索三件套 |
| `git_status.rs` / `git_index.rs` | 60 / 1144 | `git_status`；Git index 变更识别（供分类器） |
| `web_fetch.rs` / `web_search.rs` + `web_search/` | 1484 / 750 + 849 | web 工具 |
| `output_artifact.rs` | 1486 | `ArtifactMiddleware` + `fetch_output` |
| `approval.rs` | 761 | 通用审批中间件 + 授权存储 |
| `write_approval.rs` | 959 | `WriteApprovalGate` |
| `bash_workspace_gate.rs` | 2167 | `BashWorkspaceGate` |
| `credential_bash_gate.rs` | 894 | `CredentialBashGate` |
| `sensitive_path.rs` | 1342 | `SensitivePaths` + `SensitivePathGate` |
| `permission_rules.rs` | 1327 | `PermissionRuleGate`（CC 兼容 allow/deny 规则） |
| `repair.rs` | 2197 | `RepairToolArgsMiddleware`（坏 JSON 修复） |
| `todo.rs` / `todo_sources.rs` | 1621 / 609 | `todowrite` / `todo_sources` |
| `request_user_input.rs` | 1202 | `request_user_input` |
| `memory.rs` | 738 | `memory` |
| `report_finding.rs` | 278 | `report_finding` |
| `open_file.rs` | 1243 | `open_file` + `OpenFileWorkspaceGate` |
| `debug/` | 1393 | `debug`（DAP，见 11 篇） |
| `atomgit.rs` / `grape.rs` / `automation.rs` | 1881 / 383 / 217 | 平台工具、`schedule_*` |
| `task.rs` | 523 | 仅剩 `WorkerScopeGate` / `delegated_write_violation`（`task` 工具本体已迁至 harness） |

### 4.2 注册 vs 挂载

`tools/mod.rs` 的关键 API：

```rust
pub fn coding_tool_names() -> Vec<&'static str>;           // 默认挂载的名字集合
pub fn register_coding_tools_with_vision(reg: &mut ToolRegistry, vision: bool, dirs: &ProductDirs);
pub fn is_command_shell_tool(name: &str) -> bool;          // bash | bash_start | pwsh | pwsh_start
pub const DEFAULT_CHILD_MAX_ROUNDS: usize = 200;
```

- `register_coding_tools_with_vision` **注册**：Read、Write、Edit、ListDir、OpenFile、GitStatus、Bash、BashStart、BashPoll、BashKill、Grep、Glob、SearchReplace、AstGrep；
  以及环境门控的：`TodoTool`（`ATOMCODE_TODO` 为 `0/false/off` 时跳过）、`RequestUserInput`（默认开；`ATOMCODE_REQUEST_USER_INPUT` 为 `0/false/off/空` 关闭——此逻辑在 `atomcode-config` 中**重复**了一份）、`MemoryTool`（`memory` feature 且 `ATOMCODE_MEMORY_TOOL` 未关）。
- `coding_tool_names()`：`read_file, write_file, edit_file, list_directory, open_file, bash, git_status, grep, glob, search_replace, ast_grep, todowrite, fetch_output, memory(仅 memory feature), request_user_input`。
- **注册 ≠ 挂载**：`reg.mount(names)` 选出暴露给模型的子集。注册表是"有这个能力"，挂载是"这回合给模型看"。
- 重复注册同名工具会覆盖（测试 `re_registering_read_file_overwrites_its_vision_flag`），vision 标志随之更新。
- `codeintel` 工具由 `codeintel::register_codeintel_tools` 单独注册；`lsp` 由 `register_lsp_tool` 单独注册并受设置门控。

### 4.3 公共辅助（`tools/mod.rs`）

| 辅助 | 行为 |
|---|---|
| `resolve_path(raw, working_dir)` | `~` 展开 → 绝对路径直通 → 否则 `working_dir.join`。`is_absolute_path` 在 Unix 构建上**也识别 Windows 盘符与 UNC**（测试 `resolve_path_treats_windows_drive_and_unc_as_absolute`），防止远程 Windows 世界的路径被错误拼接 |
| `not_found_hint(path, workspace)` | 文件不存在时给出"最近存在的祖先目录"并列出最多 40 项；canonicalize 后必须仍在工作区内（不跟随 symlink/`..` 逃逸）；由 `run_bounded` 限时 |
| `run_bounded(timeout, default, f)` | `spawn_blocking` + `tokio::time::timeout`，超时返回默认值。`GATE_FS_TIMEOUT = 3s`，所有闸门里的文件系统操作都走它，防止 NFS/卡死盘把审批挂住 |
| `looks_binary(bytes)` | 前 8 KiB 有 NUL，或控制字节 > 30% |
| `coerce_eol` | 按原文件行尾风格转换 |
| `TARGET_ARG_KEYS` | `file_path, path, pattern, url, query`（+`file_paths` 数组）——授权键与规则匹配都从这些键里抽目标 |
| `SearchOverrides` | grep/glob 共享的 `respect_gitignore / include_hidden / follow_symlinks` 三开关（`#[serde(flatten)]`） |
| `lenient_usize` | 反序列化时接受字符串/浮点数形式的整数（弱模型常发 `"50"`） |

### 4.4 工具一览（名称 → 风险 → 位置）

| 工具 | 风险 | 文件 | 备注 |
|---|---|---|---|
| `read_file` | Safe | read.rs | self_bounds_output |
| `write_file` | Risky | write.rs | |
| `edit_file` | Risky | edit.rs | 4 级匹配 |
| `search_replace` | Risky | search_replace.rs | 预览令牌 |
| `import_patch` | Safe（只读） | apply_patch.rs | |
| `apply_patch` | Risky | apply_patch.rs | |
| `parallel_edit_files` | Risky | parallel_edit.rs | 子 agent |
| `list_directory` | Safe | list.rs | |
| `open_file` | Risky | open_file.rs | 用户机器 |
| `change_dir` | Safe | cd.rs | |
| `grep` / `glob` / `ast_grep` | Safe | | |
| `git_status` | Safe | git_status.rs | self_bounds_output |
| `bash` / `bash_start` | 参数相关 | bash.rs / background.rs | 破坏性 → Risky |
| `bash_poll` / `bash_kill` | Safe / — | background.rs | |
| `pwsh` / `pwsh_start` | 恒 Risky | powershell.rs | Windows |
| `fetch_output` | Safe | output_artifact.rs | self_bounds_output |
| `web_fetch` / `web_search` | Safe | web_*.rs | `web` feature |
| `todowrite`（旧名 `todo`） | Safe | todo.rs | |
| `todo_sources` | Safe | todo_sources.rs | |
| `request_user_input` | Safe | request_user_input.rs | 暂停回合 |
| `memory` | 参数相关 | memory.rs | |
| `report_finding` | Safe | report_finding.rs | 评审 agent 专用 |
| `debug` | 恒 Risky | debug/ | DAP |
| `atomgit_repo/pr/issue/api` | 读 Safe / 写 Risky | atomgit.rs | |
| `grape_project/task/knowledge` | — | grape.rs | |
| `schedule_list/create/update/delete` | list Safe / 其余审批 | automation.rs | lead-only |
| codeintel 九件 + `lsp` | Safe | codeintel/ | 见 11 篇 |

---

## 5. 审批与安全中间件链

### 5.1 kernel 中间件契约

`ToolMiddleware::before(call: &mut ToolCall, tool, rt) -> BeforeOutcome`，结果为 `Proceed`（继续下一个）、`Allow`（短路放行，
跳过后续 before）、`Deny(reason)`（阻断，reason 作为工具结果回送模型）；`after(result, tool) -> AfterOutcome`。
**顺序契约**：改写参数的中间件必须在审批之前——用户批准的必须是**实际执行的字节**（approve-what-runs）。

### 5.2 推荐顺序（由各文件头注释推导，装配代码在 coding/harness 层，**具体顺序待确认**）

```
RepairToolArgsMiddleware      # 修坏 JSON（必须在审批前，审批看到的是修好后的参数）
  ↓
[turn policy / plan mode]     # harness 层硬边界
CredentialBashGate            # 凭据外泄（硬边界）
SensitivePathGate             # Safe 读工具碰敏感路径 → 走审批
CC PreToolUse hooks
  ↓
PermissionRuleGate            # 用户声明的 allow/deny（只能跳过"提示"，不能跳过硬边界）
  ↓
OpenFileWorkspaceGate
WriteApprovalGate             # 写工具：工作区内自动放行、外部按目录授权、敏感每次问
BashWorkspaceGate             # 破坏性 bash 目标在工作区外 → 问（须在 WriteApprovalGate 之后、ApprovalMiddleware 之前）
  ↓
ApprovalMiddleware            # 通用：Risky → 查授权缓存 → 请求驱动方
  ↓  (execute)
ArtifactMiddleware.after      # 超大输出外存为 artifact
```

依据：`permission_rules.rs` 头注释 "Register AFTER the hard boundaries (turn policy, plan mode, `CredentialBashGate`, `SensitivePathGate`, CC `PreToolUse` hooks) and BEFORE the convenience gates (`OpenFileWorkspaceGate`, `WriteApprovalGate`, `BashWorkspaceGate`) and `ApprovalMiddleware` — a user rule may skip a PROMPT, never a security boundary."；
`write_approval.rs`："Register it BEFORE ApprovalMiddleware"；`approval.rs`："Register this BEFORE any arg-rewriting middleware"（指的是审批之后不得再改参数）；`repair.rs`：在审批前注册。

### 5.3 `ApprovalMiddleware`（approval.rs）

```rust
pub const APPROVAL_KIND: &str = "approval";          // AgentEvent::Request.kind
pub const BASH_ALLOW_ALL_KEY: &str = "bash::*";
pub enum PermissionDecision { AllowOnce, AllowAlways, AllowAlwaysAll, Deny }
pub trait PermissionStore: Send + Sync { fn is_granted(&self, key:&str)->bool; fn grant(&self, key:&str); /*…*/ }
pub struct ApprovalRequest { call_id, tool, args /* 实际执行的字节 */, reason: Option<String>, allow_all_bash: bool }
```

流程（`impl ToolMiddleware for ApprovalMiddleware`，约 324 行起）：

1. `tool.risk(&args) == Safe` → `Proceed`（**按参数判断风险**，同一个 bash 工具可 Safe 可 Risky）。
2. 调用名为 `bash|bash_start` 且会话已授 `bash::*` → `Proceed`。
3. 授权键 `grant_key(call, tool)`（由 `tool.always_grant_scope(args)` 决定作用域）已授 → `Proceed`。
4. `rt.request(kind, ApprovalRequest)` 往返驱动方：
   - 通道失败（返回 Null）→ `approval_channel_failure_deny`，**fail closed**；
   - `AllowOnce` → 放行；`AllowAlways` → 记住 key；`AllowAlwaysAll` → 记住 `bash::*`；
   - `Deny` → `"denied by approval policy: {tool}"`（**不回显参数**，省 token 且避免把模型可控文本回显到终端）。
- 线协议字符串：`allow` / `always_allow` / `allow_all_bash` / `deny`；未知值 → `Deny`；`allow_project`（保存项目规则）只有提供了该选项的闸门才认，否则 `Deny`（测试 `project_save_is_refused_by_gates_that_did_not_offer_it`）。

### 5.4 `WriteApprovalGate`（write_approval.rs）

覆盖 `WRITE_TOOLS`：`apply_patch, edit_file, write_file, search_replace, parallel_edit_files`。完全"拥有"这些工具的审批，返回 `Allow`/`Deny`，使通用中间件不再重复提问。

| 目标 | 行为 |
|---|---|
| 敏感路径（任何位置） | 每次都问，**永不记住** |
| 工作区内、非敏感 | 自动放行，不提示 |
| 工作区外、非敏感 | 提示；"总是"按**规范化目录**记忆（`edit_file`/`write_file` 共享，codex `grant_root` 风格）；`search_replace`/`parallel_edit_files` 无单一目标，按工具记忆 |

- 敏感性**先判**（工作区内的 `.env`、`id_rsa` 仍要问）。
- 新文件按其**最深的已存在祖先**分类；两侧都 canonicalize 后再做前缀比较，`..` 逃逸被拒。
- 历史教训（头注释）：旧的通用中间件把 edit 的"总是"做成工具级 key `edit_file::`，一次批准静默覆盖本会话后续**任何路径**的写入（包括 `~/.ssh/authorized_keys`）。

### 5.5 `SensitivePathGate` 与 `SensitivePaths`（sensitive_path.rs）

动机：内核审批是按风险的，`read_file/grep/glob/list_dir` 都是 Safe，**永不提示**——agent 能静默读 `~/.ssh/id_rsa` 并把内容随工具结果发给 LLM 提供商（外泄）。此闸门只作用于**本会跳过审批的 Safe 工具**且参数命中敏感路径时，发起与 `ApprovalMiddleware` 相同的审批往返；Risky 工具已经会审批，不会双重提示。

两套判定：

1. `SensitivePaths::references(args)`：对原始 JSON 参数做**大小写不敏感子串**匹配 `SENSITIVE_MARKERS`：
   `/.ssh, id_rsa, id_ed25519, id_ecdsa, id_dsa, /.aws, /.gnupg, /.kube, /.config/gcloud, .netrc, .git-credentials, /.docker/config, .npmrc, .pypirc, .pem, .p12, .pfx, .keystore, /secrets/, /.terraform.d`；
   刻意是"路径形"的（不含裸词 `secret`），这样 `grep "secret"` 不会提示。`.env` 特殊处理：`ENV_TEMPLATE_SUFFIXES = example/sample/template/dist/defaults` 的 `.env.example` 等不算敏感。
   另加用户树内的凭据存储 `HOME_CREDENTIAL_STORES`（`auth.toml`, `auth/`, `config.toml`, `mcp_auth.toml`）——**用户树由宿主交入**（`SensitivePaths::of(&ProductDirs)`），不再读 `$ATOMCODE_HOME` 全局静态。
2. `SensitivePaths::path_is_sensitive(path)`（约 506 行，写审批用）：路径感知版本，能识别相对路径 `.ssh/authorized_keys` 和 Windows `…\.ssh\…`：
   - `SYSTEM_PROTECTED_PREFIXES`（Unix：`/System,/bin,/sbin,/usr,/var,/private/etc,/private/var,/etc,/root,…`；Windows：`C:\Windows`, `C:\Program Files*`, `C:\ProgramData`, `C:\PerfLogs`），例外 `/usr/local, /Applications, /Library, /var/folders, /var/tmp …`；
   - 用户树凭据路径；`~/.ssh`, `~/.aws`, `~/.gnupg`；
   - `SECRET_FILE_NAMES`：`.bashrc .bash_profile .zshrc .zprofile .zshenv .npmrc .pypirc .env .env.local credentials id_*`；
   - `SECRET_EXTS`：`pem key p12 pfx der crt cer`。

授权键：`sensitive::{tool}::{grant_scope(args)}`，**按目标**（`TARGET_ARG_KEYS` 抽取）而非原始参数——同一文件换个 `offset` 读第二窗不再重复提问（测试 `same_target_different_window_shares_a_grant`），不同秘密仍各问一次（`a_different_target_does_not_share_a_grant`）。拒绝文案：`reading a sensitive path needs approval and was denied: {tool}`。

### 5.6 `CredentialBashGate`（credential_bash_gate.rs）

防止通过通用 shell **提取或传递凭据**。策略来自 `[coding] shell_guard_policy`：

```rust
pub enum CredentialShellPolicy { Off, #[default] Prompt, Strict }
pub enum CredentialShellVerdict { NotOurs, DenyTurn, Deny, Ask }
pub fn credential_shell_verdict(sensitive, policy, tool_name, arguments, has_human) -> CredentialShellVerdict;
pub const CREDENTIAL_BASH_DENIAL_REASON: &str = "credentials must not be extracted or passed through shell arguments. Do not retry with scripts, temporary files, environment expansion, or by reading auth files; …";
```

检测（`credential_bash_decision`，约 376 行）返回内部严重度 `DenyCall`（可恢复，如字面量）或 `DenyTurn`（提取，换个写法重试也不安全）：

| 条件 | 严重度 |
|---|---|
| 纯代码搜索（`rg/grep/findstr/select-string`）且不碰敏感源、不抽配置凭据 | 不管 |
| 引用敏感源（`references` 或 shell 参数里的敏感路径）**且**（含凭据标识符 或 调用网络命令） | DenyTurn |
| 调用网络/脚本命令**且**含凭据展开（`os.environ` / `process.env` / `getenv(` / `std::env` / `$env:` + 凭据名） | DenyTurn |
| 读普通配置文件（`CONFIG_FILE_EXTENSIONS`）中的凭据名字段 | 有网络 → DenyTurn；否则 DenyCall |
| 显式凭据（正则：`Authorization: Bearer`、`x-api-key:`、`-u user:token`、`access_token= / private_token= / api_key= / password= / secret= / token=`…）值为 `$VAR`/`${}`/`$()`/`%VAR%` 展开 | DenyTurn |
| 同上但值为真实字面量 | DenyCall |
| 值为测试占位（`TEST_CREDENTIAL_LITERALS`：`fake, test, dummy, placeholder, example, sk-test, your-token, changeme, xxx …`） | 不管 |

凭据标识符：`tok, token, auth, authorization, secret, password, passwd, api_key, apikey, access_token, pat`，以及后缀 `_token/_secret/_password/_api_key/_access_key/_key_id/_pat/_webhook(_url)`；故意**不含**裸 `_key`（避免 `primary_key` 误报），但 `$SECRET_KEY` 作为展开仍被 `value_is_expansion` 捕获。

策略映射：`Off`→NotOurs；`Strict`→DenyTurn（阻断并**结束回合**）；`Prompt`+有人→Ask；`Prompt`+无人（子 agent/团队成员自动应答）→Deny（"没人回答的提示就是戴着问号的自动批准"）。
PowerShell：分析器只懂 Bash，`Strict` 下一律 Deny；`Prompt` 无人时也 Deny。授权作用域 `grant_scope` = 规范化命令（去注释、折叠空白），避免模型加 `# attempt 2` 就被当新命令再问一遍（注释里提到"总是询问"问题已在别处修过两次）。
`bash_command_may_expose_credentials()` 供驱动方在审批提示里标注"可能把秘密发给模型提供商"。

### 5.7 `BashWorkspaceGate`（bash_workspace_gate.rs）

| 情况 | 行为 |
|---|---|
| 命令非破坏性 | Proceed（交给后续） |
| 所有目标都在工作区内 | Proceed |
| 目标敏感 | 每次问，不可记住 |
| 目标在工作区外 | 问；"总是"按规范化目录记 `bashdir::<dir>`（多目录以 `+` 连接） |
| 目标无法解析（变量、通配） | 问；记 `bash-unresolvable::<fallback>` |

- `DESTRUCTIVE_CMDS`：`rm, rmdir, unlink, mv, cp(最后一个操作数), shred, truncate, dd(of=)`；`WRAPPERS`：`sudo, doas, env, timeout, nice, ionice, stdbuf, time, command, builtin` 会被剥掉。
- 重定向写入目标也算；`/tmp` 与 `$TMPDIR` 视为工作区内；但 `mv` 从工作区搬到外面等同删除，temp 也救不了。
- PowerShell 一律提示且不可授权。
- 会话级 `bash::*` 全放行**在敏感检查之后**才生效。
- 文件系统操作在 `run_bounded` 下，超时 → 不可授权地提问。
- 类型：`BashScan{NotDestructive, Targets, Unresolvable}`、`BashWorkspaceVerdict{Defer, Ask{grantable, scope}}`、`bash_workspace_verdict()`。

### 5.8 `PermissionRuleGate`（permission_rules.rs）

用户预授权，填补"每次都批"与 `--dangerously-skip-permissions` 之间的空白。**Claude Code 兼容规则语法**：

| 规则 | 匹配 |
|---|---|
| `Bash` | 所有 bash 调用 |
| `Bash(git status)` | 恰好该命令（空白规范化） |
| `BashExact("git status")` | 字面完整命令，无通配 |
| `Bash(git *)` | 以 `git ` 开头 |
| `Bash(npm run test:*)` | CC 尾部 `:*` 前缀形式 |
| `Read(~/.zshrc)` / `Edit(src/**)` | 路径规则（`~` 展开、相对路径拼 cwd） |
| `mcp__server__tool` | MCP 工具 |
| `*` | 所有工具（只在 deny 中有意义） |

- 工具名大小写、`_` 不敏感；别名 `Read→read_file, Edit→edit_file, Write→write_file, LS→list_directory, MultiEdit→parallel_edit_files`。
- `*` 匹配包括 `/` 在内的任意字符（shell 命令不是路径，`Bash(python3 *)` 必须匹配 `python3 /abs/x.py`）。
- **deny 先判且胜出**；**allow 永不作用于引用敏感路径的调用**（宽泛的 `Bash(rm *)` 不能静默删 `~/.ssh/id_rsa`）。
- Bash 规则**按字面命令段组合**：每段要么被显式允许，要么严格只读，且至少一段显式授权；未知语法、展开、写文件重定向 → 交给普通闸门；deny 还会检查嵌套调用（`bash_invocations`）。前缀 allow 永不覆盖无关的链式命令（`git status && rm -rf x` 不会因 `Bash(git *)` 放行）。
- `PermissionRules::explanation()` 用与执行同一套决策解释命中的规则及来源（`with_source`）。拒绝文案：`blocked by a [permissions] deny rule: …`。

### 5.9 `RepairToolArgsMiddleware`（repair.rs）

- 输入 > `MAX_REPAIR_BYTES`（512 KiB）不修。
- 先对 `PATH_KEYS`（file_path/path）里的 Windows 盘符路径做反斜杠预转义。
- 合法 JSON 直通；否则：通用修复（尾逗号、未加引号的键、代码围栏、非法转义）→ `edit_file`/task 专用提取器 → 通用 key/value 提取。
- 还会按 schema 把顶层"被字符串化的数组/对象字段"解码回结构（如 `"file_paths": "[\"a\",\"b\"]"`）。
- 必须在审批之前注册。

---

## 6. 输出截断与外存：`ArtifactMiddleware` + `fetch_output`（output_artifact.rs）

### 6.1 存储

```rust
pub fn artifact_id(bytes: &[u8]) -> String;   // sha256 前 8 字节 → 16 位小写 hex（内容寻址、去重）
pub struct ArtifactStore { dir: PathBuf }     // 每会话一个目录
pub type ArtifactStoreProvider = Arc<dyn Fn() -> Option<Arc<ArtifactStore>> + Send + Sync>;
```

- `put`：写 `{id}.tmp` 再 rename（读者永远看不到半截文件）；已存在则跳过（去重）。
- 目录内自动放 `.gitignore`（内容 `*`），用 `persist_noclobber` 原子发布，且要求它是普通文件（防 symlink 劫持）。注释强调这**不是访问控制边界**。
- 主存储写失败时回落到 `std::env::temp_dir()/atomcode-artifacts`，`get` 未命中也会查回落目录——"打印给模型的 id 必须可读"（测试 `a_fallback_artifact_is_readable_through_the_primary_store`）。

### 6.2 截断策略

| 常量 | 值 |
|---|---|
| `THRESHOLD_BYTES` | 50 KiB（`ATOMCODE_TOOL_OUTPUT_THRESHOLD_BYTES` 环境变量 > `[tools.output] threshold_bytes` > 默认） |
| 阈值下限 | `PREVIEW_HEAD + PREVIEW_TAIL + 1024`（保证"截断后"一定更小） |
| 阈值上限 | `MAX_ARTIFACT_BYTES` |
| `PREVIEW_HEAD` / `PREVIEW_TAIL` | 32 KiB / 12 KiB（**头重尾轻**：diff 头、错误首帧通常更有用） |
| `MAX_ARTIFACT_BYTES` | 4 MiB（超过则只内联截断，不存） |
| `FETCH_MAX_LIMIT` | 64 KiB / 页 |
| 标记前缀 | `[atomcode: output truncated` |

`spill(result, self_bounds_output)`：

1. 工具声明 `self_bounds_output()`（`read_file`、`git_status`、`fetch_output`、`pwsh` 等自带分页/上限）→ 原样返回，避免头尾截断破坏行号。
2. `len <= threshold` → 不动。
3. 计算字符边界的 head/tail；`> 4 MiB` → `head + "[… Full output unavailable (exceeds …); re-run the tool call with narrower output …]" + tail`。
4. 否则保存并插入：`… Full output saved as artifact {id}; the missing range is N part(s) of up to 65536 bytes. Read part 1: fetch_output(artifact_id="{id}", offset={head_end}, limit=65536).]`；回落时写 `TEMPORARY artifact … (primary store failed: …)`。
- 坏的环境变量值回落默认，不报错（"一个 env 拼写错误不能让所有输出要么截到 0 要么永不截"）。

shell 另有 `output_tail_lines`（1–2000 行，且受 12 KiB UTF-8 预览约束）：只有配置了 artifact store 时才加入 schema（`add_shell_preview_schema`），`shell_tail` 保留最后 N 行，其余存 artifact——**取代模型自己写 `| tail -n` 这种会掩盖退出码的过滤**。

### 6.3 `fetch_output`

- schema：`{artifact_id: string (required), offset: integer (默认 0), limit: integer (默认/上限 65536)}`；`read_only_hint`、`self_bounds_output`。
- `limit=0` 视为"无偏好"（否则会得到空页并无限循环请求同一 offset）。
- `on_char_boundaries`：页边界落在 UTF-8 多字节字符中间时，跳过开头的续字节、把末尾半个字符留给下一页（解决中文输出每页首尾出现 `�`）。
- 输出：`{body}\n\n[showing bytes S–E of T; call fetch_output(artifact_id="…", offset=E) for more]` 或 `(end)`。
- 失效：`Artifact X is no longer available (truncated captures don't survive across machines or after cleanup). Re-run the original command…`。

---

## 7. 文件类工具

### 7.1 `read_file`（read.rs，1429 行）

| 参数 | 类型 | 说明 |
|---|---|---|
| `file_path` | string（必填） | 相对 `working_dir` 解析，支持 `~` |
| `offset` | integer | 1 起始行号 |
| `limit` | integer | 默认 1500 行 |
| `ranges` | array | 多段行区间（一次读多个窗口） |

行为与输出：

- 输出格式 `N\t<line>`（行号 + Tab，与 Claude Code 风格一致），单行超 2000 字符截断；整体输出约 50 KiB 上限并附"继续读取"提示（`self_bounds_output = true`，不被 `ArtifactMiddleware` 再截一次）。
- 大文件（> 300 行）且未给 `offset/limit` 时，可附 tree-sitter **骨架**（`codeintel::symbols::skeleton`，需 `codeintel` feature）帮助模型定位后再按区间读。
- 二进制（`looks_binary`）拒绝；开启 vision 时图片（≤ 4 MiB）经 `image_normalize` 规范化后以 `images` 附件返回（`ok_with_images`）。
- 编码：`encoding.rs` 检测 UTF-8 / GB18030（中文 Windows 常见），解码后呈现；写回时按原编码无损回写。
- 文件不存在：`not_found_hint` 给出最近存在的祖先与兄弟项。
- 风险 Safe，但会被 `SensitivePathGate` 拦截敏感目标。

### 7.2 `write_file`（write.rs）

- 参数 `{file_path, content}`；Risky；由 `WriteApprovalGate` 接管审批。
- 自动创建父目录；成功文案区分 `Created …` / `Overwrote …`；当覆盖使文件**缩小超过 50%** 时追加警告（防止模型用片段覆盖整文件）。
- 保持原文件行尾风格（`coerce_eol`）与原编码。

### 7.3 `edit_file`（edit.rs，1625 行）——匹配算法

参数：`{file_path, old_string, new_string, replace_all?: bool}`，前三者必填；`old_string` 必须唯一，除非 `replace_all=true`（`edit.rs` 约 91–97 行）。Risky。

并发与一致性：

- **每路径锁**：同一文件的并发编辑串行化（`parallel_safe` 层面的补充）。
- **陈旧字节守卫（stale-bytes guard）**：读入 → 计算 → 写回之间若文件被外部修改（字节变化），放弃写回并报错，避免覆盖用户刚保存的内容。

匹配级联（约 533–780 行），按顺序尝试，首个**唯一**命中即用：

```
1. 字面精确匹配            old_string 原样出现
2. 行尾规范化             CRLF ↔ LF 差异容忍
3. 行级空白规范化模糊匹配   每行 trim/折叠空白后比较；old_string ≥ 10 字符且结果唯一
4. 空白不敏感匹配          去掉所有空白后比较，映射回原文字节区间
5. 块锚点匹配              old_string ≥ 3 行：首尾行作锚，中间按相似度（similar crate）评分，取唯一最佳
```

- 多处命中且未设 `replace_all` → 报错并要求提供更多上下文（不猜）。
- 全部失败 → `closest_match_hint`：给出文件中最相似的片段及行号，模型可据此修正 `old_string`。
- 替换文本按目标位置的缩进/行尾风格调整。
- 成功输出紧凑 diff（≤ 60 行），而不是整个文件。

> 对比：`apply_patch` 刻意**不做**任何 fuzz（见 7.5）。模糊性只放在"单点编辑"这个低风险面上。

### 7.4 `search_replace`（search_replace.rs，1367 行）

- Schema（约 96–107 行）：`{search, replace}` 必填；可选 `glob`（如 `*.rs`）、`path`、`regex`（默认字面）、`dry_run`、`preview_token`、`expected_files`、`expected_replacements`。正则替换用 `$1`/`${1}`（描述特别提醒 `${1}_DONE` 而非 `$1_DONE`）。
- Risky；工具级"总是"授权（无单一目标）。
- **预览令牌守卫**：影响面大（约 > 20 个文件或 > 1000 处匹配）时必须先 `dry_run` 拿到 `preview_token`，再以**完全相同**的 search/replace/path/glob/regex + `dry_run:false` + 精确的 `expected_files`/`expected_replacements` 应用；计数不符则**拒绝全部写入**。
- 写入中途失败时对已写文件做补偿回滚（尽力而为）。

### 7.5 `import_patch` / `apply_patch`（apply_patch.rs + unified_patch.rs）

- `import_patch`：`{file_path}`（`additionalProperties:false`，只读）。读入用户**显式给出的** UTF-8 统一 diff 文件，存为会话内不可变 artifact，返回 JSON：`{artifact_id, patch_sha256, file_paths, files, hunks, status:"imported_and_preflighted", next}`。只支持对已存在普通文本文件的精确修改；新增/删除/重命名/二进制/mode 变更一律拒绝。
- `apply_patch`：`{artifact_id, file_paths[1..256], dry_run?}`（Risky）。模型**不再输出补丁正文**，只引用 id 与精确清单；所有目标内容必须仍与导入时字节一致，否则零写入；重试时识别"已应用"目标，混合状态拒绝；失败尝试回滚并报告"不确定"的文件，不宣称 OS 级原子性。
- 严格解析（`unified_patch.rs`，258 行）：上下文行字节级匹配，**无 fuzz、无偏移搜索**。
- 设计意图：用户给的大补丁若让模型用 `write_file`/heredoc 重抄，既费 token 又易出错——描述里直接写 "Never reconstruct a user's large patch with write_file or shell heredocs"。

### 7.6 `parallel_edit_files`（parallel_edit.rs）

- 参数 `files: [{path, instruction}]`（2–12 项）+ `contract`（所有子 agent 必须遵守的跨文件不变量：共享 trait、签名、命名；独立时为空）；为每个文件派生一个子 agent（子 agent 只看到自己的 instruction + 文件内容 + contract）（`subagent` 模块，轮数上限 `DEFAULT_CHILD_MAX_ROUNDS = 200`）并行编辑。
- **非原子**：部分成功部分失败时逐文件汇报。
- 子 agent 的写入受 `task.rs::WorkerScopeGate` / `delegated_write_violation` 约束（只能写分配给它的文件）。

### 7.7 `list_directory` / `open_file` / `change_dir`

| 工具 | 要点 |
|---|---|
| `list_directory` | `{path, depth?}`，默认深度 2、最大 5，最多 200 项；跳过 `pathutil::is_skip_dir` 目录；超限附提示 |
| `open_file` | 在**用户的编辑器/OS**中打开文件，走前端注入的 `Opener` seam 而非 world（远程世界下"文件在哪台机器"与"人在哪台机器"不同）。Risky；`OpenFileWorkspaceGate` 管工作区外目标 |
| `change_dir` | 改变会话工作目录（后续相对路径基准），校验目标存在且为目录 |

---

## 8. Shell 工具

### 8.1 `bash`（bash.rs，6079 行）

Schema：

```json
{ "command": "string (required)",
  "timeout": "integer seconds, default 60, max 300",
  "output_tail_lines": "integer 1..2000 (仅当配置了 artifact store)" }
```

执行流程：

```
args → parse → risk(args)  ──(审批链)──▶ execute
                                         │
         ┌───────────────────────────────┘
         ▼
  Windows? ── 找 bash：PATH 上 `where bash`（排除 WSL 启动器 System32\bash.exe）→ Git for Windows → 注册表
         │       └─ 都没有 → cmd.exe 回退（拒绝不支持的 bash 语法）
         ▼
  环境：TERM=dumb PAGER=cat GIT_PAGER=cat GIT_TERMINAL_PROMPT=0 …（非交互化）
  sudo → sudo -A + askpass（unix，经 askpass 通道请求人输入）
  Unix：setsid + TIOCNOTTY 脱离控制终端；进程组 PgroupChild（Drop 时 killpg）
  Windows：Job Object（KILL_ON_JOB_CLOSE）
         ▼
  流式收集 stdout/stderr（world::Process::next_chunk），超时 → kill 整个进程组
         ▼
  decode_output：UTF-16 BOM/特征 → UTF-8 → OEM 代码页 / chardetng 猜测
  sanitize_terminal_output：去 ANSI/OSC 等终端转义
  format_output：stdout + "[stderr]\n…" + "[exit code N]"；空 → "(no output)"
  exit_diagnostic：包装命令（timeout/xargs 等）状态注释 "[execution note: …]"
  git 认证失败 → 附提示
```

- **非零退出码也是 `ok`**（in-band）：退出码是信息，不是工具故障；只有起不来进程、超时等才 `is_error`。
- `risk(args)`：`check_destructive_command(cmd).is_some()` 或解析失败 → Risky；否则 Safe（但 `ApprovalMiddleware` 对 Safe 直接放行，所以"只读命令免审批"成立的前提是分类器正确）。
- `always_grant_scope`：默认工具级 `""`（批一次全会话 bash 都放行）；**若命令引用敏感路径**，作用域收窄为 `normalize_command_for_grant(cmd)`。
- `allow_all_group`：bash 与 bash_start 共享 `bash::*`。

#### 破坏性命令分类器 `check_destructive_command`（约 2035 行起）

返回 `Some(reason)` 即视为危险，覆盖：

| 类别 | 示例 |
|---|---|
| 提权 | `sudo`, `su`, `doas`, `pkexec` |
| 递归删除/批量删除 | `rm -r*`（构建产物目录如 `target/ node_modules/ dist/` 例外）、`find … -delete`、`find -exec rm`、`xargs rm` |
| 解释器递归 | `bash -c "…"`、`sh -c`、`eval`（递归分析内部命令）；`curl … \| sh` 管道进 shell |
| 反弹 shell | `/dev/tcp/`、`nc -e` 等 |
| 设备/系统 | `dd of=/dev/…`、`mkfs`、fork bomb `:(){ :\|:& };:`、重定向写关键文件 |
| PowerShell | `iex` / `Invoke-Expression` |
| Git 丢弃 | `git reset --hard`、`git clean -f`、`git checkout -- .`、`git restore`、`git branch -D`、`git stash drop/clear` |
| 子串表 | `chmod 777`、`chmod -R`、`kill -9`、`pkill`、`git push --force`、`--no-verify` … |

Git index 变更（`git add/rm --cached/update-index` 等）由 `git_index.rs`（1144 行）单独识别，供上层"保护 index"策略使用。

#### 只读判定 `is_read_only_bash`

- 用 `tree-sitter-bash` 解析，**fail-closed**：解析错误、出现命令替换/重定向写/未知命令 → 非只读。
- 白名单：`grep rg cat head tail ls find(无 -exec/-delete 等动作) wc echo pwd which file stat du df git(只读子命令) …`。
- 用于 `PermissionRuleGate` 的"段组合"与 UI 提示。

#### `run_shell`（用户 `!cmd`）

TUI 中用户直接执行的命令：不经模型、不经审批；**空闲 90 秒**无输出则 kill（防止交互式命令挂死）。

### 8.2 后台任务：`bash_start` / `bash_poll` / `bash_kill`（bash/background.rs，2333 行）

| 工具 | 参数 | 输出 |
|---|---|---|
| `bash_start` | `{command, notify_on_exit: bool = true}` | `job_id: bg-N` + 初始输出 |
| `bash_poll` | `{job_id, wait_until: "exit"\|"output", wait_ms ≤ 60000}` | `status: running` / `status: exited (code N)` / `status: killed` + 自上次以来的新输出 |
| `bash_kill` | `{job_id}` | 终止确认 |

- 每任务输出环形缓冲 **256 KiB**（丢最旧）；最多 **64** 个任务；id 形如 `bg-1`。
- `notify_on_exit`：任务结束时通过 `observe_completion` 向回合注入完成通知，模型不必忙轮询。
- `bash_start` 与 `bash` 共用分类器与审批。

### 8.3 PowerShell：`pwsh` / `pwsh_start`（powershell.rs，524 行；docs/powershell.md）

- 解析顺序：`%ProgramFiles%\PowerShell\7\pwsh.exe` → PATH 上（只接受**绝对路径**项，防当前目录劫持）的 `pwsh.exe` → `System32\WindowsPowerShell\v1.0\powershell.exe`。
- `probe`：3 秒超时运行 `$PSVersionTable.PSVersion`；接受 7.x 与 5.1，拒绝 6.x 与 < 5.1；`CREATE_NO_WINDOW`；结果 `OnceLock` 缓存。
- 实现：`PowerShellTool::tools` 把 `BashTool`/`BashStartTool` 以 `pwsh`/`pwsh_start` 标签包装，命令经 `-EncodedCommand`（UTF-16LE base64）传入，避免引号转义问题；输出处理 BOM。
- 描述里提醒模型：5.1 无 `&& || ??`。
- **恒 Risky**；Bash 的 `bash::*` 授权**不**授权 PowerShell（测试 `all_bash_grants_do_not_authorize_powershell_and_strict_policy_refuses_it`）；凭据闸门 Strict 下拒绝；`BashWorkspaceGate` 一律提示。
- world 必须提供 `Shell::powershell()`，否则不注册。

### 8.4 `git_status`（git_status.rs → `worktree_status::detail`）

- 无参数；输出 JSON：`{branch, head, upstream, ahead, behind, staged[], unstaged[], untracked[], conflicted[], truncated}`。
- 先用 `-c filter.<name>.clean= …` 禁用仓库配置的 clean/process 过滤器（≤ 64 个），**保证不执行项目自带程序**；5 秒超时、最多 100 个文件、结果 16 KiB。详见 11 篇 §8。

---

## 9. 搜索工具

### 9.1 `grep`（grep.rs）

| 参数 | 默认 | 说明 |
|---|---|---|
| `pattern` | 必填 | 正则；**smart-case**（全小写则不区分大小写） |
| `path` | 工作目录 | 文件或目录 |
| `max_results` | 50（上限 10000） | |
| `context` | 3（上限 10） | 上下文行 |
| `respect_gitignore` / `include_hidden` / `follow_symlinks` | 来自 `[tools.search]` | 单次覆盖 |

- 无效正则 → **回退为字面搜索**并注明（测试 `invalid_regex_falls_back_to_literal`）。
- 跳过构建/VCS/缓存目录、`.log`、二进制文件；遍历中遇到凭据存储（`.env` 等）跳过，但模板 `.env.example` 仍搜索（`a_walk_skips_dotenv_secrets_but_searches_templates`）。
- 输出：匹配行 `path:line:text`，上下文行 `path-line-text`；单行 1000 字符截断；`[Results capped at N matches]` 与扫描摘要。
- 零匹配是**成功**；但扫描被停止/封顶时**拒绝**给出"未找到"的结论（`a_stopped_search_is_refused_rather_than_answered_from_half_a_tree`）。

### 9.2 `glob`（glob.rs）

- `{pattern, path?, + 三开关}`；`globset` 且 `literal_separator(true)`（`*` 不跨 `/`）。
- 不含通配符的字面模式 → 直接 `info` 查询存在性（快速路径）。
- 结果排序、最多 100 条；可取消（`glob: cancelled before completion.`）；无效模式 `glob: invalid pattern '…': …`。

### 9.3 搜索发现配置（docs/search-discovery.md）

```toml
[tools.search]
respect_gitignore = true
include_hidden    = false
follow_symlinks   = false
timeout_secs      = 30      # 1..300
max_entries       = 100000  # 1..1_000_000
```

- 项目覆盖：`.atomcode/search.toml`（无表头，直接键值）。优先级：**调用参数 > 项目 > 用户 > 默认**。
- 超过 1 秒的扫描发送进度更新；被停止或封顶的扫描不得报告"不存在"。

### 9.4 `ast_grep`（ast_grep.rs）

- `{pattern, paths?: string[], lang?}`；调用外部 `ast-grep`/`sg` 二进制，最多 100 个匹配。
- 二进制缺失时优雅降级（返回安装提示而非崩溃）；`pattern` 为空报错；无匹配 `No matches for pattern: …`。

---

## 10. Web 工具（`web` feature）

### 10.1 `web_fetch`（web_fetch.rs，1484 行）

Schema：`{url (required), max_chars?, format: "text"|"markdown"}`；Safe。

**SSRF 防护**（约 414–530 行）：

1. `validate_scheme`：仅 `http`/`https`。
2. `validate_host`：DNS 解析得到的**每个** IP 都必须通过 `is_safe_ip`，然后把这些 IP **钉进 reqwest**（`resolve_to_addrs`），防 DNS rebinding（校验与连接用同一组地址）。
3. `is_safe_ip` 拒绝：loopback、私有网段、link-local、broadcast、multicast、`0.0.0.0/8`、`240.0.0.0/4`、CGNAT `100.64.0.0/10`；IPv6 loopback、ULA `fc00::/7`、link-local `fe80::/10`，以及经 `to_ipv4` 映射的嵌入 v4。（NAT64 `64:ff9b::/96` 未见覆盖——**待确认**）
4. **手动跟随重定向**，最多 5 跳，每跳重新做 2–3。
5. reqwest 失败（如 TLS 栈差异）→ `curl_fallback`：用 `--resolve host:port:ip` 钉住已验证地址，单跳不跟随重定向。`error_chain` 展开错误因果链。

正文处理：

- 流式读取，上限 **2 MiB**，超出注明 `[Response exceeded … truncated before text extraction]`。
- 字符集：响应头 → HTML `<meta charset>` → UTF-8。
- HTML → `html_to_text` 或 `html_to_markdown`；`strip_to_dominant_code_block`：若某个代码块 ≥ 15 行且占页面 ≥ 55%，只返回该块（如 raw 文件页面）。
- `apply_char_cap` → `[Truncated at N chars, M total]`；输出前缀 `Content from URL: …`。
- 错误：非 2xx、空响应、无可读文本（提示改用 web-access 技能，如需 JS 渲染）。

### 10.2 `web_search`（web_search.rs + web_search/{routing,backends}.rs）

- Schema：`{query (required), max_results (默认 8)}`。
- `SearchProvider`：`Auto`、`Exa`、`Parallel`、`Tavily`、`Firecrawl`、`TinyFish`、`DuckDuckGo`（仅显式指定）。

| 提供商 | 端点 | 密钥 |
|---|---|---|
| Exa | `https://mcp.exa.ai/mcp`（MCP JSON-RPC） | `EXA_API_KEY`（环境变量优先于配置），可无密钥 |
| Parallel | `https://search.parallel.ai/mcp` | `PARALLEL_API_KEY` |
| Tavily | `https://api.tavily.com/search`（REST） | `TAVILY_API_KEY` |
| Firecrawl | `https://mcp.firecrawl.dev/v2/mcp` | `FIRECRAWL_API_KEY` |
| TinyFish | `https://agent.tinyfish.ai/mcp` | `TINYFISH_API_KEY` |

路由（routing.rs）：

```mermaid
flowchart LR
  Q[query] --> A{provider?}
  A -- fixed --> F[单个后端, 25s]
  A -- auto --> P[POOL 顺序, 上次成功者前置]
  P --> C{冷却中?}
  C -- 是 --> P
  C -- 否 --> T[尝试 8s]
  T -- 成功 --> OK["Search results for \"q\" (via X):"]
  T -- 429/5xx --> CD[按 Retry-After 冷却] --> P
  P -- 45s 总预算耗尽/全部失败 --> E[错误 + SKILL_FALLBACK_HINT]
```

- 取消是 biased（先响应取消）。
- 错误体先**脱敏密钥**（原文与 URL 编码两种形式）再截断到 500 字符——顺序很重要，否则截断可能切开密钥使脱敏失效。
- 全部是传输层失败 → `note_network_unreachable`（`offline` feature，供上层切离线模式）。
- 后端响应上限 256 KiB。

---

## 11. 协作与状态类工具

### 11.1 `todowrite`（todo.rs，旧名 `todo`）

扁平联合 schema（兼容弱模型）：

- 全量计划：`{todos: [{content, status: pending|in_progress|completed}]}` 替换整个列表；同一时刻最多 1 个 `in_progress`。
- 单项操作：`{action: "add", content}` → `Added task: …`；`{action: "update", id, status}` → `#id → status`。
- `source_seqs`（≤ 4）：把任务关联到原始用户消息序号（配合 `todo_sources`）。
- 状态宽容解析（`in-progress`/`doing`/`started` → in_progress）。
- **无状态**：工具本身不存列表，状态从对话转录中重建（会话恢复/分叉天然正确）。
- 错误文案自带期望格式示例：`todowrite: invalid arguments: … Expected {"todos":[{"content":"…","status":"pending|in_progress|completed"}]}.`

### 11.2 `todo_sources`（todo_sources.rs）

`{action: list|read, source_seq, offset, limit ≤ 16384, before_seq}`：按序号回读产生任务的原始用户输入（长需求被压缩后仍能找回原文）。

### 11.3 `request_user_input`（request_user_input.rs）

- 单问：`{header, question, mode: single|multiple|text, options[]}`；或 `questions[]`（≤ 4）。
- 通过 `ctx.request` 暂停回合等待前端回答；无人值守时返回可识别的"无人回答"结果。
- 默认开启；`ATOMCODE_REQUEST_USER_INPUT=0/false/off/空` 关闭。

### 11.4 `memory`（memory.rs，`memory` feature）

- `action`: `remember | forget | list | update | pin | deprecate`。
- 字段：`content, keyword, id, topic, source, status(active|outdated|deprecated), ttl_days, clear_expiry, expired, expiring_within_days, pinned, scope(project|local|global)`。
- 存储：项目级 `<project>/memory.md` 与用户级 `<user>/memory.md`；`ATOMCODE_MEMORY_TOOL=off` 时不注册。
- 风险随动作而变（读 Safe，写需审批——具体判定见 `risk()`，待确认）。

### 11.5 `report_finding`（report_finding.rs）

评审 agent 专用：`{title, body, priority: P0..P3, confidence: 0..1, file_path, line_start, line_end, suggestion, suggested_code}`；结果累积在 `Arc<Mutex<Vec<Finding>>>` 由宿主读取；**不在**编码工具集中。

### 11.6 平台与自动化

| 工具 | 动作 | 风险 |
|---|---|---|
| `atomgit_repo` | list/view/create/delete/fork/clone/create_tag/labels/ensure_label | list/view/labels Safe |
| `atomgit_issue` | list/view/create/update/close/comment_* | list/view/comment_view Safe |
| `atomgit_pr` | PR 读写 | 读 Safe |
| `atomgit_api` | `{method, path, query, body}` 通用 REST | GET Safe |
| `grape_project` / `grape_task` / `grape_knowledge` | list/scenes；view/logs/handoff/handoff_status；search/read | `additionalProperties:false`，凭据由宿主提供 |
| `schedule_create/list/update/delete` | 规则 `daily/weekly/hourly/interval`；`permission_mode: plan\|accept_edits(\|auto)`；`expected` 修订号乐观并发 | list Safe |

### 11.7 `debug`（DAP）

动作 `launch/status/wait/set_breakpoints/threads/stack_trace/scopes/variables/evaluate/continue/step_*/pause/terminate`；恒 Risky。详见 11 篇 §5。

---

## 12. 工具目录策略（docs/tool-catalog-policy.md）

- 产品由"行（row）"装配；tools 行的 `ToolBox` 接受 `exclude` / `include` 模式：`*` 通配、限定形式 `row:tool`、MCP 名 `mcp__server__tool`。
- `include` 非空 = 白名单；`exclude` 优先于 `include`。
- **被排除的工具永不进入目录**：`defs()`（发给模型的定义）与 `get()`（执行查找）是同一张表——不存在"模型看不见但仍能调用"的漏洞。
- 关行用 `disabled = true`，不用 `[[remove]]`。
- `PUBLISHED_ROWS`（稳定可依赖）：`persona-atomcode`、`tools`、`codeintel`、`code-graph`、`tool-ast-grep`。
- `PrepareOptions.tools = false` → 完全无工具。
- 会话开关 `/toolbox off|on <pattern>`：隐藏而非卸载，下次请求生效；模式同样拦截之后才连上的 MCP 工具；配置层的排除运行时无法撤销；状态由 `CodingParts::tool_switches` 持有、**不持久化**。
- `describe_self` 会列出被屏蔽的工具，模型可解释"为什么没有 X"。

---

## 13. 配置与环境变量汇总

| 名称 | 作用 | 默认 |
|---|---|---|
| `ATOMCODE_HOME` | 用户树根 | `~/.atomcode` |
| `ATOMCODE_TODO` | `0/false/off` 关闭 todowrite | 开 |
| `ATOMCODE_REQUEST_USER_INPUT` | `0/false/off/空` 关闭 | 开 |
| `ATOMCODE_MEMORY_TOOL` | off 关闭 memory 工具 | 开 |
| `ATOMCODE_TOOL_OUTPUT_THRESHOLD_BYTES` | 外存阈值 | 51200 |
| `[tools.output] threshold_bytes` | 同上（配置） | 51200 |
| `[tools.search]` | gitignore/hidden/symlinks/timeout/max_entries | 见 §9.3 |
| `.atomcode/search.toml` | 项目级搜索覆盖 | — |
| `[coding] shell_guard_policy` | `off/prompt/strict` 凭据闸门 | prompt |
| `[permissions] allow/deny` | CC 兼容规则 | 空 |
| `EXA_API_KEY` `PARALLEL_API_KEY` `TAVILY_API_KEY` `FIRECRAWL_API_KEY` `TINYFISH_API_KEY` | 搜索后端 | — |
| `[lsp]` / `[dap]` | 见 11 篇 | lsp 关 / dap 开 |
| shell 子进程环境 | `TERM=dumb PAGER=cat GIT_PAGER=cat GIT_TERMINAL_PROMPT=0` | 强制 |

持久化格式：

- 授权：会话内 `InMemoryPermissionStore`；项目规则 `ProjectRuleStore`（"保存到项目"选项）。
- artifact：`<session>/artifacts/{16hex}`（+ `.gitignore`），回落 `$TMP/atomcode-artifacts`。
- 后台任务、`/toolbox` 开关、DAP 会话：仅内存。

---

## 14. 扩展点

1. **新工具**：实现 kernel `Tool`；正确实现 `risk(args)`（按参数！）、`read_only_hint`、`self_bounds_output`（若自带分页）、`always_grant_scope`（授权粒度）；在 `register_*` 中注册并决定是否进 `coding_tool_names()`；需要目标路径时用 `TARGET_ARG_KEYS` 中的键名以便闸门/规则自动识别。
2. **新执行世界**：实现 `FileSystem`（5 个字节方法）+ `Shell`/`Process`，所有工具自动跑在新世界里（远程机、容器、只读快照）。
3. **新闸门**：实现 `ToolMiddleware::before`，按 §5.2 顺序插入；需要人类决策时复用 `APPROVAL_KIND` 往返，使前端无需改动。
4. **新搜索后端**：`web_search/backends.rs` 增加 `SearchProvider` 变体并加入 `POOL`。
5. **规则**：用户侧 `[permissions]` 无需改代码。

---

## 15. 错误语义

| 场景 | 表现 |
|---|---|
| 参数反序列化失败 | `is_error`，文案含期望格式（先经 `RepairToolArgsMiddleware`） |
| 文件不存在 | `is_error` + `not_found_hint` 邻近目录列表 |
| shell 非零退出 | **ok**，附 `[exit code N]` |
| shell 超时 | `is_error`，进程组被 kill |
| 审批拒绝 | 工具结果为拒绝原因（不回显参数）；凭据 `DenyTurn` 额外结束回合 |
| 审批通道失败 | fail-closed 拒绝 |
| 搜索被截停 | 拒绝下"不存在"结论 |
| web 不安全地址 | `is_error`（blocked address） |
| artifact 过期 | `is_error` + "重新运行" |

---

## 16. 测试（代表性用例）

| 文件 | 测试 |
|---|---|
| mod.rs | `resolve_path_treats_windows_drive_and_unc_as_absolute`, `re_registering_read_file_overwrites_its_vision_flag` |
| approval.rs | `project_save_is_refused_by_gates_that_did_not_offer_it` 等线协议/fail-closed 用例 |
| sensitive_path.rs | `same_target_different_window_shares_a_grant`, `a_different_target_does_not_share_a_grant` |
| powershell.rs | `all_bash_grants_do_not_authorize_powershell_and_strict_policy_refuses_it`, `resolution_prefers_seven_and_falls_back_to_system_five` |
| grep.rs | `a_stopped_search_is_refused_rather_than_answered_from_half_a_tree`, `invalid_regex_falls_back_to_literal`, `skips_gitignored_and_build_dirs`, `a_walk_skips_dotenv_secrets_but_searches_templates` |
| output_artifact.rs | `a_fallback_artifact_is_readable_through_the_primary_store` 及 UTF-8 分页边界用例 |
| bash/ | `windows_encoding_tests.rs`（OEM 代码页解码）、破坏性分类器大量表驱动用例 |
| web_search / web_fetch | `wiremock` 模拟后端，单元测试不触网 |

---

## 17. 设计陷阱与经验

1. **风险按参数而非按工具**：`bash` 既可 Safe 又可 Risky，所以分类器的 false negative = 免审批执行。分类器因此采取 tree-sitter + fail-closed，解析不了就当危险。
2. **工具级"总是"授权是陷阱**：历史上 `edit_file::` 一次批准即可写 `~/.ssh/authorized_keys`；改为按规范化目录授权，敏感路径永不记住。
3. **Safe 读工具也会外泄**：读到的内容会发给模型提供商；`SensitivePathGate` 专门补这块。
4. **无人值守的提示 = 自动批准**：子 agent/团队成员下 `Prompt` 策略降级为 `Deny`。
5. **授权键要规范化**：去注释、折叠空白，否则模型改个注释就绕开"总是"（产生反复提问）或反之。
6. **拒绝文案不回显命令**：避免把模型可控文本回显到终端（注入）以及浪费 token。
7. **截断要头重尾轻且可恢复**：50 KiB 阈值 + 32/12 KiB 预览 + 内容寻址 artifact 分页；自带分页的工具声明 `self_bounds_output` 以免双重截断破坏行号。
8. **UTF-8 分页边界**：按字节分页必须对齐字符边界，否则中文输出页首尾出现乱码。
9. **"未找到"必须有完整扫描支撑**：被截停的搜索不能回答不存在。
10. **SSRF 要钉 IP**：只校验不钉住会被 DNS rebinding 绕过；重定向每跳重验。
11. **补丁严格、单点编辑宽松**：把模糊性限制在可回显 diff 的小范围操作。
12. **Windows 现实**：WSL 的 `bash.exe` 不是你要的 bash；OEM 代码页输出；PowerShell 5.1 缺少 `&&`。

---

## 18. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

对照 OpenTMD 现状（`internal/tool`、`internal/permission`、`internal/agent/loop_guard.go`、`internal/tool/jsonrepair.go`）：

| AtomCode 做法 | OpenTMD 现状 | 建议 |
|---|---|---|
| `risk(args)` 按参数；bash 只读命令 tree-sitter 判定 | `permission.Classify` 把 `bash`/`run_shell` 一律 `RequireApproval`，危险模式升级为 `RequireApprovalAlways` | 引入只读命令白名单判定（Go 可用 `mvdan.cc/sh/v3/syntax` 解析，fail-closed），让 `ls/grep/git status` 免审批 |
| 写审批按**规范化目录**授权；敏感路径永不记住 | 会话授权 `A` 不绕过 `RequireApprovalAlways`，已有基础 | 将会话授权从工具级细化到目录级（`edit_file` 批一次不应覆盖所有路径） |
| `SensitivePathGate`：Safe 读工具碰敏感路径也要审批 | 工作区外读需审批；工作区内 `.env` 读取待确认 | 对 `read_file/grep/glob` 增加敏感标记表（`.env`、`id_rsa`、`.pem`…，模板 `.env.example` 豁免） |
| `CredentialBashGate`：命令中凭据展开 + 网络命令 → 拒绝并结束回合 | 无 | 至少实现"网络命令 + `$*_TOKEN`/`Authorization:` 展开"检测 |
| 授权键规范化（去注释、折叠空白） | 待确认 | 在 permission 的 session grant 中做同样规范化 |
| `ArtifactMiddleware`：> 50 KiB 输出外存 + `fetch_output` 分页 | 工具输出截断策略分散 | 统一在 `tool.Runtime.Execute` 后做头 32K/尾 12K + sha256 内容寻址文件 + `fetch_output` 工具，注意 UTF-8 边界（Go 用 `utf8.RuneStart`） |
| `RepairToolArgsMiddleware`（512 KiB 上限、字符串化数组解码） | 已有 `RepairToolArgs`（移植自 `repair.rs`） | 补上"按 schema 把字符串化数组/对象字段解码"与 Windows 路径反斜杠预转义 |
| `edit_file` 5 级匹配 + 陈旧字节守卫 + `closest_match_hint` | `edit_file`/`search_replace` | 增加 stale-bytes 检查（读时记哈希，写前比对）与最相似片段提示 |
| grep 截停时拒绝回答"不存在" | `grep` 工具 | 在结果中显式标注扫描是否完整 |
| web_fetch 钉 IP + 每跳重验 | `internal/web` | 用 `net.Dialer.Control` 或自定义 `DialContext` 校验实际连接 IP（同时解决 rebinding） |
| `bash_start/poll/kill` + `notify_on_exit` | 无后台任务 | 长跑命令（dev server、测试）可借鉴环形缓冲 + 完成通知 |
| loop guard | OpenTMD 有 `loop_guard.go` | AtomCode 未在本 crate 见到同类机制（在上层，待确认）；保持现有设计 |
| 目录策略：`defs()` 与 `get()` 同表 | 计划模式通过 `planModeBlockedTool` 隐藏+拦截 | 保持"隐藏即不可调用"的单表不变量 |
