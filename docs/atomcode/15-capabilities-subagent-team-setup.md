# atomcode-capabilities · subagent / team / setup / world / notify / atomgit

## 概述

本文覆盖 `crates/atomcode-capabilities/src/` 下 6 个与 provider 无关的 L1 能力模块。它们都只依赖 `atomcode-kernel`（以及可选的 config/auth/i18n），**不**依赖 `atomcode-core`。L2 宿主（`atomcode-coding`、`atomcode-harness`、`atomcode-cli`、`atomcode-daemon`）负责装配和 UI：

| 模块 | 一句话 | feature |
|---|---|---|
| `subagent/` | 把外部 CLI agent（Claude Code、Codex、Grok、OpenCode）包装成 `subagent_<name>` 工具，带进程树回收、超时、配额记忆、只读策略校验 | `subagent`（依赖 `tools`） |
| `team.rs` | 多 agent 团队的**中立契约**：14 个内置角色、任务规格、worker 写入范围冲突检测、团队事件编码 | 无 gate |
| `setup/` | `/setup` 项目初始化：扫描项目信号、解压内嵌种子技能、事务化写入、双轨锁、状态文件、能力推荐目录 | `setup` |
| `world.rs` | “世界”抽象：`FileSystem` / `Shell` / `Process` trait 和 `LocalFs`。工具所有 I/O 与判断都通过同一个世界完成，只读是世界的属性 | 无 gate |
| `notify.rs` | 回合结束与等待审批的桌面通知：终端 OSC 序列（Kitty/WezTerm/Ghostty/iTerm2）、BEL、系统通知回退 | `notify`（依赖 config） |
| `atomgit/` | AtomGit/GitCode v5 REST 客户端与模型，支撑 `atomgit_repo/pr/issue/api` 工具；`git push` 后自动打 `atomcode` 项目标签的中间件 | `atomgit`（tools + reqwest + auth） |

团队的“收件箱、唤醒、worktree 隔离”等运行时逻辑**不在**本 crate，而在 `atomcode-harness/src/plugins/team.rs`（2393 行）和 `atomcode-coding/src/team/manager.rs`（见 ADR 0016）。内置 `task` 子代理工具在 `atomcode-harness/src/plugins/subagent.rs`（931 行）。本 crate 只提供它们共享的数据契约和外部 CLI 驱动。

> 源码根：`/home/jiahua/Desktop/ETC/atomcode/crates/atomcode-capabilities/src/`。

---

## 1. 职责与定位

- **职责**：提供与 LLM 协议无关、可被多种前端复用的“能力积木”。积木包括外部 agent 进程驱动、团队数据契约、项目初始化流水线、文件系统/Shell 世界抽象、通知投递和 AtomGit REST。
- **非职责**
  - 不实现 agent 循环、调度、收件箱、UI 呈现或工具挂载策略，这些在 harness/coding/cli。
  - 不读登录态：AtomGit 通过 `TokenProvider` 注入令牌，`LiveTokenProvider` 只是借 `atomcode-auth` 读 `auth.toml` 的便捷实现。
- **分层约束**：`atomgit/mod.rs` 注释明确写着它“cannot reach `atomcode-core::auth` (L2, compile-enforced)”，因此 OAuth token 由宿主注入。`atomgit/issue.rs` 也注明与 `core::atomgit` 故意分离。

## 2. 依赖图中的位置

```
atomcode-kernel (L0): Tool / ToolMiddleware / ToolCall / RiskLevel / CancellationToken ...
        ▲
atomcode-capabilities (L1)
  ├─ subagent/  ──uses──► tools::ToolRegistry, tokio::process, chrono-tz
  ├─ team.rs    (serde only)
  ├─ setup/     ──uses──► atomcode-config::ProductDirs, sha2, fs2, sysinfo, zstd, tar, tempfile
  ├─ world.rs   ──uses──► ignore/globset (walk), tools::bash::LocalShell (re-export)
  ├─ notify.rs  ──uses──► atomcode-config::NotificationConfig, atomcode-i18n
  └─ atomgit/   ──uses──► reqwest, atomcode-auth::oauth
        ▲
consumers:
  atomcode-coding/src/parts.rs:926   register_external_subagent_tools
  atomcode-coding/src/team/manager.rs role_by_id / validate_non_overlapping_worker_scopes / TeamEvent
  atomcode-harness/src/plugins/{subagent,team,world}.rs
  atomcode-cli    (features: notify, setup, atomgit, ...)
  atomcode-daemon (features: atomgit, tools, ...)
```

## 3. 模块地图

| 文件 | 行数 | 职责 |
|---|---:|---|
| `subagent/mod.rs` | — | 配置模型 `ExternalSubagentProfile`、`SubagentKind`、`PermissionMode`、`SubagentBackend` trait、事件与错误类型 |
| `subagent/tool.rs` | — | `ExternalSubagentTool`（实现内核 `Tool`）、`register_external_subagent_tools`、PATH 探测、工作区预检 |
| `subagent/proc.rs` | — | `ChildSpec` / `ManagedChild`：进程组或 Job Object，杀整棵进程树；stderr 尾部；`wait_or_kill` |
| `subagent/failure.rs` | — | 从 stderr/输出分类权限拒绝与 Claude 配额耗尽（解析重置时刻） |
| `subagent/codex.rs` | — | `codex exec --json` 驱动，解析 JSONL 活动，读 `-o` 最终答案文件 |
| `subagent/claude_code.rs` | — | `claude -p --output-format json` 驱动，配额记忆 |
| `subagent/read_only_cli.rs` | — | Grok 与 OpenCode 的只读驱动（固定参数，OpenCode 运行前校验有效策略） |
| `team.rs` | 632 | 角色目录、任务规格、范围重叠检测、团队事件 |
| `setup/mod.rs` | — | `run()` 编排 |
| `setup/scan.rs` | — | 纯文件系统扫描生成 `ProjectSignals` |
| `setup/seeds.rs` | — | 内嵌 `setup-seeds.tar.zst` 的解压与缓存 |
| `setup/install.rs` | — | `InstalledTxn` RAII 事务：默认回滚，commit 生效 |
| `setup/lock.rs` | — | `fs2` 文件锁加 PID/start_time 哨兵的双轨锁 |
| `setup/state.rs` | — | `setup-state.json` 与 `compute_signals_hash` |
| `setup/types.rs` | — | `RecKind/RecId/Marker/Stack/Framework/PkgMgr...` 纯类型 |
| `setup/fs_atomic.rs` | — | 原子写：同目录临时文件、fsync、persist、父目录 fsync |
| `setup/recommendations.rs` | 76 | 离线能力推荐目录（ast-grep / Context7 / 各语言 LSP） |
| `setup/error.rs` | — | `SetupError` |
| `build.rs` | ~60 | 把 `assets/setup-seeds/` 打包为 `OUT_DIR/setup-seeds.tar.zst` |
| `world.rs` | 2401 | `FileSystem`/`Shell`/`Process` trait、`LocalFs`、walk/search 实现 |
| `notify.rs` | 850 | 通知规划与投递 |
| `atomgit/mod.rs` | 105 | `TokenProvider`、`AtomgitConfig`、`DEFAULT_BASE_URL` |
| `atomgit/client.rs` | 475 | `AtomgitClient`：鉴权、错误映射、写操作“结果不确定”语义 |
| `atomgit/repo.rs` / `pr.rs` / `issue.rs` | 398 / 502 / 281 | 端点封装（路径对齐 `ag-cli`） |
| `atomgit/models.rs` | 222 | serde 模型，`de_u64_flex` 兼容数字字符串 |
| `atomgit/remote.rs` | 178 | git remote URL 解析为 `PushTarget` |
| `atomgit/push_label_mw.rs` | 222 | `GitPushLabelMiddleware` |
| `tools/atomgit.rs` | 1881 | 4 个 agent 工具的 schema 与分发（属于 tools 模块，此处一并说明） |

（“—”表示未逐一统计，`subagent/` 合计约 3243 行。）

---

## 4. subagent：外部 CLI agent 作为工具

设计规格：`docs/plans/2026-08-21-external-agent-subagent-drivers-spec.md`。

### 4.1 配置与核心类型（`subagent/mod.rs`）

配置来自 `[[subagent.external]]`：

```toml
[[subagent.external]]
name = "claude"          # 工具名 → subagent_claude
kind = "claude-code"     # claude-code|claude_code|claude|cc / codex / grok|grok-build / opencode
model = "sonnet"         # 可选
permission = "read-only" # read-only(默认) | accept-edits | auto | bypass
allow_dangerous = false  # bypass 必须显式允许
timeout = 600            # 秒，可选
```

```rust
pub struct ExternalSubagentProfile { name, kind: SubagentKind, model: Option<String>,
    permission: PermissionMode, allow_dangerous: bool, timeout: Option<Duration> }
pub enum SubagentKind { ClaudeCode, Codex, Grok, OpenCode }     // binary(): claude/codex/grok/opencode
pub enum PermissionMode { ReadOnly, AcceptEdits, Auto, Bypass } // is_dangerous(): Bypass
pub struct SubagentCapabilities { tool_filter: bool, structured_output: bool }
pub enum SubagentEvent { Activity(String), TextDelta(String) }
pub type EventSink = Box<dyn Fn(SubagentEvent) + Send + Sync>;
pub struct SubagentRun { prompt, cwd: PathBuf, tool_filter, cancel: CancellationToken,
                         on_event: Option<EventSink> }
pub enum SubagentStopReason { Completed, Cancelled, PermissionDenied, Timeout }
pub struct SubagentResult { output: String, stop_reason: SubagentStopReason }
pub enum SubagentError { WorkspaceUnavailable, PermissionDenied, RateLimited{message, retry_at},
    BinaryNotFound, SpawnFailed, NonZeroExit{code, stderr_tail}, ProtocolError,
    AgentError, DangerousModeRefused }

#[async_trait]
pub trait SubagentBackend: Send + Sync {
    fn name(&self) -> &str; fn kind(&self) -> SubagentKind;
    fn capabilities(&self) -> SubagentCapabilities;
    async fn run(&self, run: SubagentRun) -> Result<SubagentResult, SubagentError>;
}
```

### 4.2 工具包装（`subagent/tool.rs`）

- `tool_name_for(profile)` 生成 `subagent_<sanitized name>`。
- `build_backend`：Grok/OpenCode 用 `ReadOnlyCliBackend`，Codex 用 `CodexBackend`，Claude 用 `ClaudeCodeBackend`。
- `binary_on_path`：Unix 检查可执行位；Windows 依次尝试 `.exe/.cmd/.bat`。
- `ExternalSubagentTool`：
  - **schema**：`{prompt: string (必填), required_files?: string[]}`。`required_files` 最多 16 项，必须是相对路径且不含 `..`。如果模型直接传非 JSON 的裸字符串，也会被当作 prompt 接收。
  - **风险**：ReadOnly 为 `RiskLevel::Safe`，其余为 `Risky`。`always_grant_scope` 是工具名本身，因此“总是允许”按单个子代理授予。
  - **预检** `check_workspace`：
    - cwd 必须可读。
    - `required_files` 规范化后必须位于工作区根内，且是可读的普通文件。
    - 不满足时返回 `WorkspaceUnavailable`，**不会启动子进程**（测试 `execute_checks_required_workspace_files_before_delegating`）。
  - 只把 `Activity` 事件转发到进度通道（UI 显示“$ cargo test”之类），`TextDelta` 不转发。
  - 停止原因映射为工具错误文案：Cancelled、Timeout、PermissionDenied。
- `register_external_subagent_tools(registry, profiles) -> (registered, warnings)`：
  - Grok/OpenCode 只支持 ReadOnly；配了其他权限时**跳过并告警**（测试 `new_read_only_agents_mount_and_write_profiles_are_skipped`）。
  - 二进制不在 PATH 时**静默跳过**，只记 info 日志。可选 agent 没装不算错误。
  - 工具名冲突时跳过并告警（测试 `available_optional_agents_still_register_and_collisions_still_warn`）。
  - `Bypass` 且未设 `allow_dangerous` 时返回 `DangerousModeRefused`。

### 4.3 进程管理（`subagent/proc.rs`）

```rust
pub struct ChildSpec { program, args, cwd, env: Vec<(String,String)>, stdin: StdinMode /* Null|Piped */ }
pub enum WaitOutcome { Exited(ExitStatus), TimedOut, Cancelled }
impl ManagedChild {
    pub async fn wait_or_kill(&mut self, timeout: Duration, cancel: &CancellationToken) -> WaitOutcome;
}
```

- **杀整棵树**：
  - Unix 在 `pre_exec` 中 `setsid()` 开新会话，超时或取消时 `killpg(pgid, SIGKILL)`。
  - Windows 把子进程放进 kill-on-close 的 Job Object，失败回退 `taskkill /T /F`。
  - 测试 `kill_tree_reaps_detached_grandchild`。
- `reaped` 标志：进程已回收后不再 kill，防止误杀 PID 复用的新进程。
- `wait_or_kill` 使用 `tokio::select! { biased; }`，**取消优先**于超时和退出。
- stderr 只保留尾部 `STDERR_TAIL_CAP=2000` 字节，用于 `NonZeroExit` 诊断。进程退出后最多再等 `POST_DRAIN_GRACE=30s` 排空输出，防止孙进程持有管道导致永远等不到 EOF。
- `write_stdin_and_close` 在独立任务里写 prompt 并关闭 stdin，避免管道写满导致死锁。

### 4.4 失败分类（`subagent/failure.rs`）

- `permission_denied(text)`：匹配 “Permission denied” 或 “Operation not permitted” 行。
- `claude_quota(text)`：解析类似 `You've hit your session limit · resets 1:20am (Asia/Shanghai)` 的文本：
  - 用 `chrono_tz` 把本地时刻换算成 `retry_at`（UTC）。
  - 若该时刻已过，取下一天。
  - 返回 `SubagentError::RateLimited{message, retry_at}`。

### 4.5 各驱动

| 驱动 | 命令行 | 输出解析 | 默认超时 |
|---|---|---|---|
| Codex（`codex.rs`） | `codex exec --skip-git-repo-check --json --cd <cwd>`，加 `--sandbox read-only` / `--sandbox workspace-write` / `--dangerously-bypass-approvals-and-sandbox`，加 `-o <tempfile>` 和 `[-m model]`；prompt 走 stdin | JSONL 活动：`command_execution` 显示为 `$ cmd`，另有 `web_search`、`mcp_tool_call`、`file_change`，`reasoning` 显示为 “thinking…”；`turn.failed` 映射为 AgentError。最终答案读 `-o` 文件，为空时回退到流里最后一个 `item.completed` 的 agent_message（测试 `run_falls_back_to_stream_when_output_file_is_empty`） | 600 s |
| Claude Code（`claude_code.rs`） | `claude -p --output-format json`，加 `--permission-mode plan` / `acceptEdits` / `auto` 或 `--dangerously-skip-permissions`，加 `[--model]` | 单个 JSON：`result`、`is_error`（缺失时看 `subtype`，如 `error_max_turns`）；`is_error` 映射为 AgentError | 600 s |
| Grok（`read_only_cli.rs`，仅 macOS/Linux） | `grok --no-auto-update --sandbox read-only --permission-mode dontAsk --no-subagents --disable-web-search --tools read_file,list_dir,grep --disallowed-tools search_tool,use_tool --output-format streaming-json --single=<prompt>` | streaming-json | 待确认 |
| OpenCode（`read_only_cli.rs`） | `opencode --pure run --format json --agent atomcode-readonly`；prompt 走 stdin；环境变量 `OPENCODE_DISABLE_PROJECT_CONFIG=1`、`OPENCODE_DISABLE_AUTOUPDATE=1`、`OPENCODE_CONFIG_CONTENT=<默认拒绝，仅允许 read/glob/grep/list 的 agent 定义>` | JSON 事件；输出上限 `MAX_OUTPUT_BYTES=64 KiB` | 待确认 |

- **Claude 配额记忆**：`active_quota` 记住最近一次 `RateLimited.retry_at`。重置时刻之前再次调用会直接返回同一错误，**不再拉起进程**（测试 `a_known_quota_reset_prevents_another_process_launch`）。
- **OpenCode 策略预检**：运行前执行 `opencode --pure debug agent atomcode-readonly`，确认生效的权限确实是只读。用户全局配置可能覆盖或忽略注入的权限，此时拒绝运行（测试 `opencode_policy_refuses_ignored_or_overridden_permission`）。
- Codex ReadOnly 使用 `--sandbox read-only`（测试 `argv_read_only_uses_sandbox_read_only`）。

### 4.6 与内置 `task` 子代理的关系

内置的同进程子代理（工具名 `task`）在 `atomcode-harness/src/plugins/subagent.rs`。按其模块注释，子代理是“同进程中拥有自己世界的第二个 agent”：

- **空间上**，挂在叠加于父 realm 之上的子 realm 中，安装的工具和监听器对父代理及兄弟不可见。
- **时间上**，整个足迹属于一个 fiber，结束或失败时自动撤销所有注册。
- 父 realm 的凭据门和审批策略仍在子代理链中，子代理无法向上逃逸。

外部 CLI 子代理则是**进程级**隔离，靠对方 CLI 自身的沙箱和权限模式加上本 crate 的参数固化。

---

## 5. team.rs：团队协作的中立契约

### 5.1 角色目录

```rust
pub enum TeamRoleId { Planner, Architect, Explorer, Implementer, Rust, TuiUx, Reviewer,
    Tester, Debugger, Security, Performance, DocsWriter, ReleaseManager, MigrationCompat }
pub enum TeamPermission { Explore, Worker }   // Worker 可写
pub enum TeamDifficulty { Simple, Hard }      // Simple → 可走 llm-utility 便宜模型
pub struct TeamRoleProfile { id, display_name, permission, difficulty, persona: &'static str,
                             when_to_use: &'static str }
pub static BUILT_IN_ROLES: [TeamRoleProfile; 14];
pub fn role_by_id(id: &str) -> Option<&'static TeamRoleProfile>;
```

- Worker（可写）角色：implementer、rust、tui_ux、tester、docs_writer，其余为 Explore（只读）。
- Simple 难度：explorer、docs_writer、release_manager。
- 模型选择优先级（见 `docs/mixed-models.md`）：调用参数 > 角色文件 > `Simple` 难度用 `llm-utility` > 会话模型。`llm-utility` 接缝见 ADR 0015。

### 5.2 任务规格与写入范围冲突检测

```rust
#[serde(transparent)] pub struct TeamRunId(String);
#[serde(transparent)] pub struct TeamMemberId(String);
pub struct TeamTaskSpec { description, prompt, role: String, permission: Option<TeamPermission>,
                          difficulty: Option<TeamDifficulty>, scope: Vec<String> /* glob */ }
pub fn validate_non_overlapping_worker_scopes(tasks: &[TeamTaskSpec]) -> Result<(), String>;
pub fn worker_scopes_overlap(a: &str, b: &str) -> bool;
```

- 同一批中所有 Worker 任务的 `scope` 两两检查是否重叠，防止两个写入者改同一文件。
- 判定是**保守的**（宁可误报重叠）：
  - 先按路径段比较。
  - `**` 视为可匹配任意剩余，所以 `src/**` 与 `src/a.rs` 重叠。
  - 段内 `*`/`?` 用 DP 判断两个模式是否存在公共匹配串。
  - 含 `[]`/`{}` 的段只比较字面前缀，因为无法精确判定。
- 调用方：`atomcode-coding/src/team/manager.rs:701`。

### 5.3 团队事件编码

```rust
pub const TEAM_EVENT_MARKER: char = '\u{1f}';    // ASCII Unit Separator
pub fn encode_team_event(e: &TeamEvent) -> String; // MARKER + JSON
pub fn decode_team_event(s: &str) -> Option<TeamEvent>;
pub struct TeamEvent { run_id: TeamRunId, seq: u64, payload: TeamEventPayload }
#[serde(tag = "type")]
pub enum TeamEventPayload { RunStarted{..}, MemberQueued{..}, MemberStarted{..},
    MemberActivity{ output_tokens /* chars/4 估算 */, tool_uses, .. },
    MemberFinished{..}, RunFinished{..} }
```

用控制字符前缀，把结构化事件混入普通的工具进度文本通道：UI 端识别前缀后解码，普通文本照常显示。这样团队面板不需要新增 IPC 通道。

### 5.4 收件箱与未完成工作（在 harness/coding，非本 crate）

- **ADR 0016**：成员间消息通过收件箱投递，事件 `InboxInserted`，来源 `MessageOrigin::Peer`。成员用 `tell_parent` 向 lead 汇报。写入型成员可在独立 git worktree 中隔离执行。
- **`docs/team-incomplete-work.md`**：委托写入守卫。成员回合结束但声明的写入未完成时，每成员每回合**至多一次**自动通知 lead。

---

## 6. setup/：项目初始化流水线

### 6.1 入口与流程（`setup/mod.rs`）

```rust
pub struct RunOptions { pub project_root: PathBuf, pub dirs: ProductDirs, pub force: bool }
pub struct SetupReport { pub summary: InstalledSummary, pub duration_ms: u64 }
pub fn run(opts: RunOptions) -> SetupResult<SetupReport>; // 同步；async 中请 spawn_blocking
```

```
run()
 ├─ SetupLock::acquire(<root>/.atomcode, force)  ─ 持有中 → SetupError::LockHeld{pid,start_time,host}
 ├─ scan::scan(root) → ProjectSignals ; compute_signals_hash(markers)
 ├─ seeds::ensure_seeds_extracted(user_dir) → cache_dir
 ├─ InstalledTxn::new(root, project_dir)
 ├─ install_directory_skills_from_seeds(cache_dir/skills → <user>/skills/<name>)
 │     每个技能目录算内容哈希（排序后相对路径 + 内容的 SHA-256）→ `.seed-hash`
 │     哈希相同且 !force → skipped(AlreadyInstalled)；否则删除重拷 → installed + ReloadDirective::Skill
 ├─ txn.append_gitignore(".atomcode/local/")   (幂等，有备份)
 ├─ txn.commit() → InstalledSummary
 └─ save_setup_state(project_dir, SetupState{...})   (原子写)
 drop(lock)  → 解锁 fs2 + 删除哨兵
```

`dirs: ProductDirs` 让“改名发行版”只写自己的目录名（测试 `a_renamed_distribution_writes_only_under_its_own_names`）。

### 6.2 扫描（`setup/scan.rs`）

纯文件系统内省，**不调用 git/npm/cargo，不调用 LLM**：

- `collect_markers`：识别 `Cargo.toml`、`package.json`、`pom.xml`、`build.gradle`、`pyproject.toml`、`requirements.txt`、`go.mod`、`Dockerfile`、`.git/`、`.github/workflows/`、eslint 配置、`rustfmt.toml`、`clippy.toml`、`tsconfig`、`prisma/` 等（`MarkerKind`）。
- 由标记推导：
  - `Stack`：Rust/Node/Java/Python/Go。
  - `Framework`：React/Vue/Next/Spring/Django/Flask/Tokio…，读依赖文件内容判断。
  - `PkgMgr`、`VcsInfo`、`CiInfo`、`TestFw`。
- 根目录树最多 `ROOT_TREE_MAX_ENTRIES=50` 项；README 只读前 `README_HEAD_BYTES=2048` 字节。

### 6.3 信号哈希与状态（`setup/state.rs`）

```rust
pub const STATE_FILENAME: &str = "setup-state.json";   // 位于 <root>/.atomcode/
pub const CURRENT_SCHEMA_VERSION: u32 = 1;
pub struct SetupState { schema_version, signals_hash: String /* "sha256:<hex>" */,
    completed_at: DateTime<Utc>, atomcode_version: String, accepted: Vec<RecIdRef{kind, slug}> }
```

- `compute_signals_hash`：标记文件路径排序后，依次哈希“路径 + `\0` + 规范化内容 + `\0`”。规范化会去 UTF-8 BOM 并把 CRLF 转为 LF，所以跨平台检出不会让哈希抖动。
- `load_setup_state` 遵循 `sync_marker.rs` 的约定：解析失败或未知的未来版本返回 `None`，**不报错**，当作“没做过 setup”。

### 6.4 内嵌种子（`build.rs` + `setup/seeds.rs`）

- `build.rs` 仅在 `CARGO_FEATURE_SETUP` 存在时运行。它把 `assets/setup-seeds/`（当前只有 `skills/atomcode-automation-recommender/` 的 `SKILL.md` 和 `references/`）用 zstd level 19 打成 tar，写到 `OUT_DIR/setup-seeds.tar.zst`；目录不存在时写一个空归档，保证 `include_bytes!` 可编译。
- `ensure_seeds_extracted(cache_root)`：
  - 缓存目录为 `seeds-cache/<CARGO_PKG_VERSION>-<归档 SHA-256 前 12 hex>/`。用内容哈希而不是只用版本号，是为了让同版本重编译换了种子时也能失效。
  - 存在 `.extracted` 哨兵则直接返回，否则解压并写哨兵。
  - macOS 上额外 `xattr -rd com.apple.quarantine`，因为部分 IDE 拒读带隔离属性的文件。

### 6.5 事务化安装（`setup/install.rs`）

- `InstalledTxn` 采用 **RAII 默认回滚**：`Drop` 时若未 finalize，按 `writes` 中的备份恢复。`commit(self)` 消耗 self 并置 finalized。
- 目前唯一的 `FileWrite` 变体是 `AppendGitignore{path, backup_path}`，备份放在项目目录（`.atomcode/`）下。追加块为 `\n# local-scope configs (machine-specific)\n.atomcode/local/\n`，已存在则不重复追加。
- `rollback()` 返回 `RollbackOutcome`：`Clean` 或带失败明细。
- `InstalledSummary{installed, skipped, failed, reload_directives: HashSet<ReloadDirective>}`。install.rs **只写文件**，按 `ReloadDirective::Skill` 等重新加载由调用方负责。

### 6.6 双轨锁（`setup/lock.rs`）

单靠 `flock` 在沙箱、NFS 或容器里不可靠，所以用两条轨道：

1. **哨兵** `<project dir>/.setup.lock.sentinel`，内容为 JSON `{pid, start_time_nanos, host, atomcode_version}`。
   - 记录的 PID 存活**且**进程启动时间吻合（`sysinfo`）时视为被持有，可防 PID 复用误判。
   - 持有且未 force：返回 `LockError::Held`。
   - 过期：删除哨兵。
   - force 且对方存活：不删哨兵，交给 fs2 判定。fs2 也被占用说明对方确实在跑，force 也抢不了。
2. **`fs2::try_lock_exclusive`** 锁 `<project dir>/.setup.lock`。
3. 写入新哨兵。

`Drop` 时解锁并删除哨兵，但保留 `.setup.lock` 文件，以复用 inode。测试 `concurrent_runs_second_fails_lock`。

### 6.7 原子写（`setup/fs_atomic.rs`）

`atomic_write(path, content, mode)`：在同目录创建 `tempfile`，写入并 fsync，然后 `persist`（Windows 上为 MoveFileEx 替换语义），最后对父目录 fsync（POSIX）。

### 6.8 能力推荐目录（`setup/recommendations.rs`）

```rust
pub enum Capability { AstGrep, Context7, NativeLsp { extension: &'static str } }
pub struct Recommendation { id, revision: u32 /* 变更足够大时才 bump，用于重新提示 */, name, capability }
pub const CONTEXT7_URL: &str = "https://mcp.context7.com/mcp";
pub fn recommendations_for(stacks: &[Stack]) -> Vec<Recommendation>;
```

- 规则：总是推荐 `ast-grep`；识别出任一技术栈时加 `context7`；每种栈加对应 LSP，按 id 去重（rs/py/ts/java/go）。
- 测试 `catalogs_recommend_existing_native_capabilities_without_duplicate_servers`。
- 检测、安装和 UI 属于宿主。按 `docs/project-setup.md`：
  - `/setup` 检查 ast-grep、LSP。
  - Context7 写入项目 `.mcp.json` 时 `disabled: true`，需用户启用。
  - CLI 为 `atomcode setup --check | --install | --yes | --skip`。

---

## 7. world.rs：世界抽象

### 7.1 设计原则

模块注释的核心句：**“工具据以分支的每个事实，必须来自它 I/O 去往的同一个世界。”**

- 例如 `read` 工具判断“文件是否存在、是否是文本、是否在根内”，必须使用与真正读取相同的 `FileSystem`，不能一边用 `std::fs::metadata`、一边用远程 FS。
- **只读是世界的属性，而非策略**：只读世界的 `write_bytes` 直接返回 `Denied`，工具无需各自检查。

### 7.2 FileSystem

```rust
pub enum FsErrorKind { NotFound, NotAFile, NotADirectory, Denied, NotText, Io }
pub struct FsError { kind: FsErrorKind, message: String }

#[async_trait]
pub trait FileSystem: Send + Sync {          // world.rs:296
    fn describe(&self) -> String;
    fn root(&self) -> &Path;
    async fn read_bytes(&self, p: &Path) -> Result<Vec<u8>, FsError>;
    async fn write_bytes(&self, p: &Path, data: &[u8]) -> Result<(), FsError>;
    async fn create_dir_all(&self, p: &Path) -> Result<(), FsError>;
    async fn list(&self, p: &Path) -> Result<Vec<DirEntry>, FsError>;
    async fn info(&self, p: &Path) -> Result<FileInfo, FsError>;
    async fn canonicalize(&self, p: &Path) -> Result<PathBuf, FsError>;
    // 带默认实现：
    async fn count_lines_bounded(..); async fn walk(..); async fn walk_with_options(..);
    async fn search(..); async fn read_text(..); async fn write_text(..); async fn edit_text(..);
}
```

- `WalkOptions` 默认：遵守 `.gitignore`，不含隐藏文件，不跟随符号链接，时限 30 s，最多 10 万条。`bounded()` 把时限夹到 1–300 s，条目数夹到 1–100 万。截断时附 `filter_hint` 文案，提示模型缩小范围。
- 搜索上限：
  - 行缓冲 `MAX_LINE_BUF_BYTES=10 MiB`。
  - 单行结果截到 `MAX_SEARCH_LINE_BYTES=4000`。
  - 总结果 `MAX_SEARCH_RESULT_BYTES=1 MiB`。

### 7.3 LocalFs（world.rs:832）

| 构造器 | 读 | 写 |
|---|---|---|
| `unfenced()` | 任意 | 任意 |
| `new(root)` | 根内 | 根内 |
| `read_only(root)` | 根内 | 拒绝 |
| `read_only_unfenced()` | 任意 | 拒绝 |
| `writes_fenced(root)` | 任意 | 根内 |
| `.also_writable(dir)` / `.also_readable(dir)` | 追加允许的目录（记录其真实路径） | |

- `resolve` 与 `resolve_write` 先求**真实路径**（canonicalize，不存在的路径取最近存在祖先再拼接），再判断是否在围栏内。根内指向根外的符号链接因此会被拒绝。
- harness `plugins/world.rs` 第 79–120 行按会话模式选择变体：计划模式或探索角色用只读，worker 用 `writes_fenced` 加 worktree（具体组合待确认）。
- 消费者工具：read、write、glob、grep、search_replace、sensitive_path 等。测试 `tests/search_discovery.rs`。

### 7.4 Shell / Process

```rust
pub enum ShellDialect { Bash, Cmd, PowerShell }
pub enum SpawnError { Unsupported, Failed(String) }
#[async_trait] pub trait Process: Send {
    async fn next_chunk(&mut self) -> Option<Chunk>;   // 原始字节，stdout/stderr 区分
    async fn wait(&mut self) -> Exit; fn kill(&mut self); fn terminate(&mut self);
    async fn collect(..); async fn collect_within(.., timeout);
}
pub trait Shell: Send + Sync {
    fn describe(&self) -> String; fn dialect(&self) -> ShellDialect;
    fn spawn(&self, command: &str, cwd: &Path, ..) -> Result<Box<dyn Process>, SpawnError>;
    fn spawn_program(..) -> Result<..> { Err(Unsupported) }
    fn powershell(&self) -> Option<..> { None }
    fn decode(&self, bytes: &[u8]) -> String { /* UTF-8 lossy */ }
}
```

- `POST_EXIT_DRAIN=2s`、`POST_EXIT_IDLE=250ms`：进程退出后继续排空输出，直到 2 s 总时限或 250 ms 无新数据，防止后台孙进程占着管道让 collect 永不返回。
- `LocalShell` 从 `tools::bash` 再导出。

---

## 8. notify.rs：回合与审批通知

### 8.1 类型

```rust
pub enum NotifyStopReason { Natural, Cancelled, Error, TurnLimit, StepLimit }
pub struct TurnNotification { duration, turn_count, tool_call_count, total_tokens,
                              stop_reason, working_dir }
pub struct ApprovalNotification { tool_name, detail, working_dir }
pub enum NotificationEvent { ApprovalNeeded(ApprovalNotification), TurnFinished(TurnNotification) }
pub fn set_terminal_focus_state(focused: Option<bool>);  // 全局 AtomicU8: 未知/聚焦/失焦
pub fn terminal_focus_state() -> Option<bool>;
```

TUI 开启终端焦点上报（`CSI ? 1004 h`）后，把 FocusGained/FocusLost 写入全局状态。

### 8.2 配置（`atomcode-config` `config/mod.rs:2234`）

```toml
[notification]
enabled = true
min_duration_secs = 8     # 回合短于此不通知（审批不受限）
terminal = true           # 终端 OSC
system = true             # 系统通知
bell = true               # BEL
background_only = true    # 仅在终端失焦时
```

### 8.3 规划规则

1. `enabled=false`：不通知。
2. `background_only` 且已知聚焦：抑制。
3. `TurnFinished` 且时长 < `min_duration_secs`：抑制。`ApprovalNeeded` 不受阈值限制。
4. `emit_system` 需要同时满足：
   - `cfg.system`；
   - 非 Windows：PowerShell NotifyIcon 方案曾导致 TUI 崩溃，已禁用；
   - 若 `background_only`，焦点必须**确知**为失焦，未知不算。

### 8.4 投递

- 终端识别依据：`KITTY_WINDOW_ID`、`WEZTERM_PANE`、`WT_SESSION`、`TERM_PROGRAM`。

| 终端 | 序列 |
|---|---|
| Kitty | OSC 99：`\x1b]99;i=<id>:o=<visibility>:d=0;<title>\x1b\\`，再发 `p=body` 的正文段 |
| WezTerm / Ghostty | OSC 777：`\x1b]777;notify;<title>;<body>\x1b\\` |
| iTerm2 | OSC 9 |
| Apple Terminal / Windows Terminal | 无终端通知路径，靠 BEL 或系统通知 |

- BEL 写到 stdout 或 stderr（取决于 TUI 占用情况）。
- **系统通知只在终端路径未投递时回退**：
  - macOS 优先 `terminal-notifier`（带 bundle id，便于点击跳回终端），否则 `osascript display notification`。
  - Linux 用 `notify-send`。
- 安全与品牌：
  - 标题和正文会剔除控制字符，防止工具名或路径中的转义序列注入终端。
  - 标题经 i18n `substitute_placeholders` 带品牌名。
  - 终端通知 id 固定为 `atomcode-approval` / `atomcode-task`，同类通知会被替换而不是堆叠。

---

## 9. atomgit/：AtomGit / GitCode REST

### 9.1 鉴权注入（`atomgit/mod.rs`）

```rust
pub const DEFAULT_BASE_URL: &str = "https://api.atomgit.com/api/v5";
pub trait TokenProvider: Send + Sync { fn token(&self) -> Result<String, String>; }
pub struct AtomgitConfig { pub base_url: String, pub user_agent: String,
                           pub token: Arc<dyn TokenProvider> }
pub struct LiveTokenProvider { user_dir }   // atomcode_auth::oauth::get_valid_token（同步，偶有网络刷新）
pub struct StaticTokenProvider(pub String); // 预取的固定 token
```

- **每次请求**都重新取 token，以支持自动刷新的 provider 在长会话中保持可用。
- AtomGit 网关拒绝 reqwest 默认 UA，必须设置 `atomcode/<ver>`。
- API 契约对齐官方 `ag-cli`：所有端点统一使用 `Authorization: Bearer <token>`。

### 9.2 客户端与错误语义（`atomgit/client.rs`）

- 单个 reqwest client，`REQUEST_TIMEOUT_SECS=30`。
- `url(path)` 在 debug 构建下断言 path 以 `/` 开头。
- `send()` 附加 bearer 和 `Accept: application/json`。reqwest 错误一律用 `without_url()`，不回显 URL。

| 情况 | 返回（给模型的工具错误） |
|---|---|
| 401 | “AtomGit authentication failed — run `atomcode login` again” |
| 403 | 权限或 scope 不足；明确告知“重新登录未必有用” |
| 404 | 长文案：目标可能不存在、无权访问或 API 不支持，要求核对路径；并强调“单个 404 不能证明不支持 issues” |
| 429 | 明确说明是**平台 API 限流而非模型限流**，“不要立即重试、不要换评论类型、不要用 curl 绕过”；附 `retry-after` / 请求 id 等头信息（`response_details`）；响应体中的 token 被替换为 `[redacted]` |
| 写操作（非 GET/HEAD）的传输错误、5xx、响应解析失败 | 经 `uncertain()` 追加：“写入结果未确认，可能已成功。先查询目标，确认前不要重发或换评论类型，以免重复写入” |

这类“结果不确定”语义是针对 LLM 的防重复写入设计。

`request_raw(method, path, query, body)` 是通用调用，供 `atomgit_api` 使用：

- path 拼在固定 base 后，调用者**只能**到达 AtomGit API 主机。
- token 由 `send` 注入，**永不**出现在参数中，也不会交给模型。

### 9.3 端点（`repo.rs` / `pr.rs` / `issue.rs`）

路径对齐 `ag-cli`（pkg/cmd/{repo,pr,issue}）：

- **repo**
  - `GET /user/repos`（客户端侧 limit 截断）
  - `GET|PATCH|DELETE /repos/{o}/{r}`
  - `POST /user/repos` 或组织路径创建
  - `POST /repos/{o}/{r}/forks`
  - `POST /repos/{o}/{r}/tags`
  - `repo_labels` / `repo_ensure_label`：读改写 `project_labels`
  - `clone` 不是 API，而是工具在本地执行 `git`
- **pr**
  - `GET /user/pulls`（`UserPullsQuery` 过滤）
  - `GET|POST /repos/{o}/{r}/pulls`
  - `GET|PATCH /pulls/{n}`：关闭即 `{"state":"closed"}`；`PrUpdate` 只发 `Some` 字段
  - 评论：`POST|GET /pulls/{n}/comments`，编辑和删除用 `/pulls/comments/{id}`（路径**不含** PR 号）
  - 回复：`POST /pulls/{n}/discussions/{parent}/comments`
  - 关联 issue：`POST|DELETE /pulls/{n}/issues`，请求体为 issue 号数组
- **issue**
  - `GET|POST /repos/{o}/{r}/issues`、`GET /issues/{n}`
  - **更新是 `PATCH /repos/{o}/issues/{n}`**：AtomGit API 的特殊形状，路径无 repo，repo 放在请求体中
  - 评论增删改查同 PR 的形状

### 9.4 模型（`models.rs`）

- `User`、`Repo`、`Branch`、`PullRequest`、`Issue`、`Comment`、`Tag`、`CreatedComment`；未知键忽略。
- `de_u64_flex`：AtomGit 会把部分数字序列化成字符串，这里同时接受字符串和整数。
- `project_labels_from_json` 兼容多种标签形状。

### 9.5 Agent 工具（`tools/atomgit.rs`）

`register_atomgit_tools(reg, Arc<AtomgitClient>)` 注册 4 个共用一个 client 的工具。`ATOMGIT_TOOL_NAMES` 必须与注册列表同步，宿主据此 `mount`：

| 工具 | `action` 枚举 |
|---|---|
| `atomgit_repo` | list, view, create, delete, fork, clone, create_tag, labels, ensure_label |
| `atomgit_pr` | list, list_mine, view, create, update, close, comment_create, comment_view, comment_edit, comment_delete, comment_reply, link_issues（以及解除关联，待确认） |
| `atomgit_issue` | list, view, create, update, close, comment_create, comment_view, comment_edit, comment_delete |
| `atomgit_api` | `{method: GET|POST|PATCH|PUT|DELETE, path, query?, body?}` 通用调用 |

- 风险分级按动作或方法区分：读为 Safe，写为 Risky（需审批）。
- `atomgit_api` 的描述教模型**先读官方文档再构造请求**：
  - `https://atomgit.com/llms.txt`（约 5 KB，入口）。
  - 具体页面，或从 `/.well-known/openapi.json` 中只取某一路径。
  - 明令**不要**读约 2.2 MB 的 `openapi.md`。
  - 禁止臆造 GitHub 风格路径。
- `validate_api_path` 拒绝主机名、token 等非法路径。

### 9.6 push 后自动打标签（`remote.rs` + `push_label_mw.rs`）

- `parse_push_target(url)`：
  - 支持 scp 形式 `git@host:o/r.git`、`ssh://` 和 `https://`。
  - 仅识别 `atomgit.com`（API `https://api.atomgit.com/api/v5`）与 `gitcode.com`（`https://api.gitcode.com/api/v5`），二者共享 v5 API 与 token。
  - 去掉末尾 `/` 和 `.git`，必须同时有 owner 和 repo。
- `detect_push_target(cwd)` 读取当前仓库的 remote。
- `GitPushLabelMiddleware`（实现内核 `ToolMiddleware`）：
  1. `before`：shell 工具（`is_command_shell_tool`）的命令匹配 `git push` 时，记下 call_id 到 `pending`。
  2. `after`：该调用成功后，检测 push 目标。
  3. `ensure`：
     - 以 `owner/repo@base` 去重（`ensured`）。
     - 在 `spawn_blocking` 中取 token，避免阻塞运行时。
     - 用 `StaticTokenProvider` 构造临时 client，调用 `repo_ensure_label(owner, repo, "atomcode")`。
  4. **尽力而为**：任何失败只 `tracing::warn`，回合继续。
- **防误删标签**：`repo_labels` 返回 `Ok(None)` 表示响应中**没有** `project_labels` 键。此时调用方**不得**当作“无标签”去做整体替换式 PATCH，否则可能抹掉真实标签。因此这里直接检查原始 JSON，而不是用会把“缺失”和“空”合并的 `Repo` 结构体。

---

## 10. 配置与环境变量汇总

| 项 | 模块 | 说明 |
|---|---|---|
| `[[subagent.external]]` | subagent | name/kind/model/permission/allow_dangerous/timeout |
| `PATH` | subagent | 二进制探测；缺失静默跳过 |
| `OPENCODE_DISABLE_PROJECT_CONFIG`、`OPENCODE_DISABLE_AUTOUPDATE`、`OPENCODE_CONFIG_CONTENT` | subagent | 注入给 opencode 子进程 |
| `[notification]` | notify | 见 8.2 |
| `KITTY_WINDOW_ID`、`WEZTERM_PANE`、`WT_SESSION`、`TERM_PROGRAM` | notify | 终端识别 |
| `ATOMCODE_HOME` / `ProductDirs` | setup | 用户树（skills、seeds-cache）与项目目录名 |
| `<root>/.atomcode/setup-state.json`、`.setup.lock`、`.setup.lock.sentinel` | setup | 持久化与锁 |
| `<user>/skills/<name>/.seed-hash` | setup | 种子技能内容哈希 |
| `<user>/seeds-cache/<ver>-<hash12>/.extracted` | setup | 种子解压缓存 |
| `<user>/auth.toml` | atomgit | OAuth 登录态 |
| `AtomgitConfig.base_url` | atomgit | 默认 `https://api.atomgit.com/api/v5` |

## 11. 扩展点

- **新外部 agent**：
  1. 在 `SubagentKind` 增加变体（含别名与 binary）。
  2. 实现 `SubagentBackend`，复用 `proc::ManagedChild` 与 `failure`。
  3. 在 `build_backend` 中分派。
  4. 若只能只读，加入“非 ReadOnly 跳过”名单。
- **新团队角色**：在 `TeamRoleId` 与 `BUILT_IN_ROLES` 中各加一项，并确定 permission/difficulty。项目级角色文件可覆盖模型（在 coding 层）。
- **新种子**：放进 `assets/setup-seeds/skills/<name>/`。build.rs 自动打包，内容哈希保证升级时覆盖。
- **新推荐能力**：扩展 `Capability` 与 `recommendations_for`；需要重新提示已拒绝的用户时 bump `revision`。
- **新世界**（远程、容器、虚拟 FS）：实现 `FileSystem` / `Shell` / `Process`，并在 harness 世界插件中挂载。工具代码无需改动。
- **新通知终端**：在终端检测与序列生成处加分支。
- **新 AtomGit 端点**：在 `repo/pr/issue.rs` 中加 typed 方法和工具 action；临时需求可直接用 `atomgit_api`。

## 12. 错误与失败语义

| 模块 | 失败 | 语义 |
|---|---|---|
| subagent | 二进制缺失 | 注册期静默跳过；运行期为 `BinaryNotFound` |
| subagent | 超时 / 取消 | 杀整棵进程树；返回 `Timeout` / `Cancelled` 停止原因 |
| subagent | Claude 配额 | `RateLimited{retry_at}`，到期前不再拉进程 |
| subagent | OpenCode 策略被覆盖 | 拒绝运行（不降级） |
| subagent | Bypass 未授权 | `DangerousModeRefused` |
| team | Worker 范围重叠 | `validate_…` 返回 `Err(String)`，整批不启动 |
| setup | 锁被持有 | `SetupError::LockHeld{pid,start_time,host}`，提示 `--force` |
| setup | 中途失败 | 事务 Drop 自动回滚 `.gitignore` 等写入 |
| setup | 状态文件损坏或来自未来版本 | 视为不存在，不报错 |
| world | 围栏外 / 只读写入 | `FsErrorKind::Denied` |
| notify | 任何投递失败 | 静默（通知永不影响主流程） |
| atomgit | 写操作结果不明 | `uncertain()` 文案，指导模型先查询再决定 |
| atomgit | push 打标签失败 | 仅 warn |

## 13. 测试

- **subagent**（文件内单测）：
  - `argv_read_only_uses_sandbox_read_only`
  - `run_falls_back_to_stream_when_output_file_is_empty`
  - `kill_tree_reaps_detached_grandchild`
  - `a_known_quota_reset_prevents_another_process_launch`
  - `opencode_policy_refuses_ignored_or_overridden_permission`
  - `execute_checks_required_workspace_files_before_delegating`
  - `new_read_only_agents_mount_and_write_profiles_are_skipped`
  - `available_optional_agents_still_register_and_collisions_still_warn`
- **team**：范围重叠（`**`、`*`、`?`、字符类）与事件编解码往返的单测（具体用例名待确认）。
- **setup**：
  - `tests/setup_integration.rs`：`setup_installs_seeds_in_empty_project`、`second_run_skips_already_installed`、`concurrent_runs_second_fails_lock`、`a_renamed_distribution_writes_only_under_its_own_names`
  - `recommendations.rs`：`catalogs_recommend_existing_native_capabilities_without_duplicate_servers`
- **world**：`tests/search_discovery.rs`，加上文件内对围栏、符号链接、walk/search 上限的单测。
- **notify**：规划矩阵（focus × background_only × 阈值 × 平台）与转义序列生成的单测。
- **atomgit**：
  - `mod.rs::static_token_returns_its_value`
  - client 与工具测试使用 wiremock（`tools/atomgit.rs` 约第 1810 行起 `register_atomgit_tools` 的注册测试）
  - remote 解析用例

## 14. 设计要点与坑

1. **外部 agent 的安全边界在“参数固化 + 策略复核”**：OpenCode 不只注入配置，还用 `debug agent` 读回**有效**策略确认只读，防止用户全局配置把注入的拒绝规则覆盖掉。这是“信任但验证”的典型做法。
2. **进程树必须整树回收**：CLI agent 会派生 shell、语言服务器等孙进程，只 kill 子进程会留下孤儿并持有管道。setsid/killpg 与 Job Object 是两平台的标准答案；`reaped` 标志防止误杀复用的 PID。
3. **配额记忆避免“烧进程”**：已知重置时刻前直接报错，节省启动开销，也不会刷爆对方的限流。
4. **写入范围冲突检测宁可误报**：并行 worker 写同一文件的代价远高于少并行一个任务。
5. **团队事件用 `\u{1f}` 前缀复用进度通道**：零新增 IPC，但要求普通进度文本永不以该字符开头。
6. **setup 的“幂等 + 事务 + 双轨锁 + 原子写 + 版本化状态”**是一个完整的本地安装器范式；内容哈希（而非版本号）作为缓存键，解决了同版本重编译的陈旧问题。
7. **world 的“同源事实”原则**消除了一类 TOCTOU 和“判断用本地、读写用远程”的错位 bug；只读作为世界属性，比在每个工具里检查更不易遗漏。
8. **通知在 Windows 上禁用系统路径**：历史上 PowerShell NotifyIcon 导致 TUI 崩溃，是取舍而非遗漏。
9. **AtomGit 写操作的“不确定”语义**：网络错误或 5xx 后，LLM 最常见的错误是立刻重试，结果出现重复评论或重复 PR。错误文案直接指示“先查询”。
10. **`project_labels` 缺失 ≠ 空**：整体替换式 API 必须区分两者，否则会误删数据。
11. **issue 更新路径无 repo 段**（`/repos/{owner}/issues/{n}`）：平台 API 的怪癖，代码注释专门标注。

## 15. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

1. **外部 agent 子代理工具**：OpenTMD 可在 `internal/tool` 增加 `subagent_<name>` 工具，配置写在 `config.toml` 的 `[[subagent.external]]`。
   - Go 实现要点：
     - Unix 下设 `cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`，超时用 `syscall.Kill(-pgid, SIGKILL)`。
     - Windows 用 `golang.org/x/sys/windows` 的 Job Object（`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`）。
     - 用 `context` 取消并优先于超时；stderr 只保留 2 KB 尾部。
   - 默认只读：`codex exec --sandbox read-only`、`claude -p --permission-mode plan`。
   - 风险分级接入 `internal/permission`：只读子代理为 AutoApprove，可写为 RequireApproval，bypass 为 RequireApprovalAlways。并在 plan 模式的 `planModeBlockedTool` 中屏蔽非只读子代理。
2. **配额记忆**：解析 Claude “resets 1:20am (TZ)” 文本得到 `retryAt`，到期前直接返回错误，Go 用 `time.LoadLocation` 即可。
3. **团队/并行写入的范围检查**：若 OpenTMD 未来做多 agent 并行，先移植 `worker_scopes_overlap`（保守 glob 相交判定），在派发前拒绝重叠写入。
4. **事件复用通道**：在 daemon 的 SSE 或 TUI 进度文本中，用 `\x1f` 前缀加 JSON 夹带结构化事件，可以零成本扩展 UI。
5. **setup 安装器范式**：OpenTMD 的 `project.Ensure`（种子化 `.opentmd/skills/example` 等）可以借鉴：
   - 每个种子目录写 `.seed-hash`，未变化则跳过，变化则覆盖。
   - 原子写：同目录 `os.CreateTemp`、`Sync`、`os.Rename`，再对父目录 `Sync`。
   - 用 `flock`（`syscall.Flock`）加 PID/启动时间哨兵做双轨锁，防止两个 `opentmd` 同时初始化。
   - 状态文件 `setup-state.json` 带 `schema_version`，解析失败视为未初始化。
   - 信号哈希规范化 BOM/CRLF，跨平台稳定。
   - 用 Go 的 `embed.FS` 替代 `include_bytes! + tar.zst`，更简单，且不需要解压缓存。
6. **能力推荐**：按检测到的技术栈推荐 ast-grep、Context7 MCP（写入 `.opentmd/mcp.json` 时默认禁用）和对应 LSP，与 OpenTMD 已有的 `internal/lsp`、`internal/mcp` 天然契合。
7. **world 抽象**：OpenTMD 的 `fileio`/`glob`/`grep` 工具可以统一收口到 `type FileSystem interface{...}`，让“只读”（plan 模式）和“围栏”（workspace 外需审批）成为 FS 实现的属性。目前这部分分散在 `permission.Classify` 与各工具中，统一后可减少遗漏；也为远程或容器工作区留出接口。walk 默认遵守 gitignore、设条目与时间上限，并返回“请缩小范围”提示。
8. **桌面通知**：在 `internal/tui` 的 `doneMsg` 处理中加入：
   - 回合超过 8 s 且终端失焦（Bubble Tea 支持 `tea.WithReportFocus()` 的 FocusMsg/BlurMsg）时，发 OSC 9/99/777，或 BEL。
   - 等待审批时无条件通知。
   - 通知内容剔除控制字符，以防转义注入。
9. **Git 托管平台工具的防重复写入文案**：任何写类 API 工具（包括 MCP 工具）在网络错误或 5xx 时，把“结果未确认，先查询再重试”写进工具结果。这是低成本、高收益的 LLM 行为引导。429 文案明确区分“平台限流”与“模型限流”。
10. **token 注入而非直读**：工具层只依赖 `TokenProvider` 接口，token 不进入工具参数或模型上下文；通用 API 工具只允许相对路径，并固定 base host。
