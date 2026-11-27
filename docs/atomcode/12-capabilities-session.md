# AtomCode capabilities：会话存储（session）

## 概述

`crates/atomcode-capabilities/src/session/` 是 AtomCode 的会话持久化层，约 3.07 万行，测试占一半左右。它管理 `$ATOMCODE_HOME/sessions/<project_hash>/` 下的全部会话文件，主要做六件事：

1. 事件日志 `.events` 与索引 `.index` 的创建、追加、投影和分叉；
2. 用租约（lease）保证单写者，并在多进程并发时给出明确语义；
3. 旁挂文件（`.ui`、`.rewind`、`.todos`、`.replay`、`.controller` 等）的读写；
4. 恢复（resume）、重放未回答的提示、恢复崩溃中断的回合；
5. 对话回退（rewind）和代码回退（影子 Git 仓库）；
6. 把旧快照格式（`.snapshot` / `.meta` / `.jsonl`）在打开时转换为事件日志。

核心设计来自 ADR 0024《会话日志即权威》（`docs/adr/0024-the-session-log-is-the-authority.md`）：

- `<id>.events` 是**唯一权威**，模型可见的对话只是它的投影；
- `<id>.index` 是**提交点**，有索引才算一个事件会话；
- 其余文件都是可重建或尽力而为的旁挂数据。

本文所有路径都相对于 AtomCode 仓库根 `/home/jiahua/Desktop/ETC/atomcode`。

---

## 1. 职责与定位

### 1.1 在依赖图中的位置

| 层 | crate | 与 session 的关系 |
| --- | --- | --- |
| L0 | `atomcode-kernel` | 定义 `SessionEvent`、`LoggedEvent`、`SessionHeader`、`SESSION_FORMAT_VERSION`（`crates/atomcode-kernel/src/session.rs`），以及 `SessionSnapshot`、`Conversation`、`LifecycleHooks`、`CompactionCheckpoint`。kernel 不读时钟，也不做 I/O。 |
| L1 | `atomcode-capabilities` | 本模块。用 feature `session` 开启（`Cargo.toml`），依赖 `dirs`、`chrono`、`fs2`、`atomcode-config`、`sha2`，以及 `instructions`、`search` 两个 feature。 |
| L2+ | `atomcode-harness`、`atomcode-coding`、`atomcode-cli`、`atomcode-daemon`、`atomcode-tui` | 构造 `SessionManager`、持有租约、写事件、驱动 resume 和 rewind。按引用 session 模块的 `.rs` 文件数统计：cli 15、coding 14、daemon 10、harness 6、tui 2。 |

`session/mod.rs` 的模块文档写明：墙钟时间只在 L1 读取（`now_ms()`），kernel 保持无时钟；每回合的 `duration_ms` 也在 L1 计算。

### 1.2 不负责的事

- **决定写什么事件**：harness 的回合循环决定，本模块只负责可靠落盘与投影。
- **压缩策略**：由 `compaction.rs` 负责，见文档 13。本模块只提供 `CompactionCheckpoint` 的落盘实现（`SnapshotHook::save`）。
- **记忆注入**：由 harness 的 memory 行以 `Injected{origin: Memory}` 事件提交。

---

## 2. 模块地图

| 文件 | 行数 | 职责 |
| --- | --- | --- |
| `mod.rs` | 76 | 模块声明、再导出、`now_ms()` |
| `manager.rs` | 9874 | `SessionManager`：目录布局、`SessionMeta`、租约与锁、目录列表（catalog）、resume、fork/branch、删除、旧格式导入、原子写。测试从第 5799 行开始。 |
| `events.rs` | 9669 | 事件日志：创建、追加、读取、截断、投影（`project_snapshot`）、分叉、转换（`open_as_events` / `convert`）、`events_to_become`、`unanswered_prompt`、`turn_records`、`activity`。测试从第 2724 行开始。 |
| `snapshot.rs` | 3155 | `SnapshotHook`：挂在 kernel 生命周期上，负责每回合持久化、在途提示检查点、回退点、回退事务和压缩检查点。 |
| `rewind.rs` | 2766 | `WorkspaceCheckpoint`：每会话一个影子 Git 仓库，提供代码回退、`RewindLedger` 和 `RewindTransactionJournal`。 |
| `rewind_retention.rs` | 791 | 跨会话限制回退仓库的总量：每项目保留 20 个，全局 2 GiB，孤儿仓库宽限 24 小时。 |
| `recovery.rs` | 491 | `recover_interrupted_turn`：为崩溃中断的回合补写收尾事实。 |
| `presentation.rs` | 294 | 只给 UI 用的回放数据 `PresentationFile`（`.ui`），以及 `DisplayImages`。 |
| `context.rs` | 625 | `SessionContextHook`：在会话开始时注入冻结的上下文块（环境、项目指令、git 快照）。 |
| `recall.rs` | 978 | `recall` 工具：跨会话按主题或时间检索本项目的历史回合。 |
| `reference.rs` | 849 | 显式引用历史会话（只读，最多 4 个）。 |
| `worklog.rs` | 544 | `/worklog`：汇总某一天跨项目已完成的回合。 |
| `session_list.rs` | 214 | `list_sessions` 工具。 |
| `status_reminder.rs` | 180 | `StatusReminderHook`：每轮在尾部追加日期 `<system-reminder>`。 |
| `usage_provider.rs` | 183 | `UsageRecordingProvider`：记录主循环之外的模型用量。 |
| `transcript.rs` | 79 | `TurnRecord`（`RECORD_VERSION = 1`），即旧 `.jsonl` 的行格式。 |

---

## 3. 核心类型与 trait

### 3.1 事件（kernel 定义）

`crates/atomcode-kernel/src/session.rs`：

```rust
// :609
pub const SESSION_FORMAT_VERSION: u32 = 15;

// :657 附近
pub struct SessionHeader {
    pub version: u32,
    pub id: String,
    pub created_at: u64,
    pub cwd: Option<PathBuf>,
    pub parent: Option<String>,     // 分叉来源
    pub inherited: usize,           // 从父会话继承的事件条数
    pub context: Option<String>,    // 冻结的上下文块（转换时来自 stored_prompt）
    pub member: Option<MemberHeader>, // 团队成员：name/role/task/model?/effort?/worktree?/branch?/scope[]
}

// :727
pub struct LoggedEvent { pub seq: SeqNo, pub at: u64, pub event: SessionEvent }
```

`SessionEvent`（:144）有约 30 个变体。按用途分组如下：

| 组 | 变体 |
| --- | --- |
| 回合骨架 | `TurnStart`、`StepStart`、`StepEnd`、`RequestHeader`、`TurnEnd{stop,error?}` |
| 对话内容 | `UserMessage`、`AssistantMessage{reasoning,tool_calls,reasoning_blocks,meta}`、`ToolStarted`、`ToolResultLogged`、`Injected{origin}`、`Asked`/`Answered` |
| 流式 | `AssistantChunk`（瞬态）、`ReasoningDiscarded`（瞬态）、`ReplyCheckpoint`、`PartialReply` |
| 改写 | `Compacted{through,summary,from}`、`ToolResultsStubbed`（已不再写入，仍参与投影）、`MessagesRewritten{texts:[{seq,text}]}`、`ContextRetention{turn,source,active,bytes,sha256}` |
| 控制 | `Rewound{to,scope}`、`Interrupted{undone}`、`Stopped`、`RateLimitPaused`、`PolicyIntervention`、`Checkpointed{id}` |
| 元信息 | `Titled{title,user_set}`、`Usage`、`Notice{notice,detail,retry?}` |

`Injected.origin` 的取值：`Peer`、`Memory`、`Reminder`、`Skill`、`Continuation`、`InternalNudge`、`CompactionSummary`、`PersonToMember`、`TeamNote`。

`RewindScope`（:632）的取值：`Conversation`、`Code`、`Both`。

两个关键判定：

- `is_transient()`：`AssistantChunk` 和 `ReasoningDiscarded` **永不落盘**，所以磁盘上的 seq 会有空洞。
- `is_model_visible()`：只有 `ContextRetention`、`UserMessage`、`AssistantMessage`、`ToolResultLogged`、`Injected`、`Compacted`、`ToolResultsStubbed`、`MessagesRewritten`、`Interrupted`、`PartialReply` 进入模型投影。

### 3.2 `SessionManager`（manager.rs）

```rust
pub struct SessionManager { root: PathBuf, /* 会话根 = <user>/sessions/<bucket> */ ... }

impl SessionManager {
    pub fn project_hash(dir: &Path, dirs: &ProductDirs) -> String;               // ~1315
    pub fn acquire_lease(&self, id: &str) -> SessionResult<SessionLease>;        // ~2345
    pub fn load_native_session_for_resume_noting(...)                            // ~1991
    pub fn prepare_resume_replay(&self, lease: &SessionLease, ...)               // ~2166
    pub fn commit_native_import(&self, lease, ...)                               // 3212
    pub fn commit_native_runtime_mutation(&self, lease, snapshot, mutate)        // ~3774
    pub fn delete(&self, lease: SessionLease) -> SessionResult<()>;              // ~4157
    pub fn recover_interrupted_turn(&self, lease) -> SessionResult<Option<String>>; // recovery.rs:171
    ...
}
```

### 3.3 `SessionStoreError`（manager.rs:132）

| 变体 | 含义 | `kind()` 大致映射 |
| --- | --- | --- |
| `InvalidId` | id 非法（见 §7.1） | InvalidInput |
| `NotFound` | 不存在 | NotFound |
| `SessionInUse{id,path}` | 租约或 meta 锁被占用 | WouldBlock 一类 |
| `AmbiguousId` | 前缀匹配到多个会话 | InvalidInput |
| `LeaseMismatch` | 租约路径不属于这个目录桶或 id | PermissionDenied 一类 |
| `OwnershipConflict` | 试图改写 owner，或写 Legacy 所有的 meta | |
| `TooLarge` | 超过上限常量 | |
| `FutureSchema{kind,found,supported}` | 由更新版本写入 | |
| `Corrupt` | 解析失败或结构不合法 | InvalidData |
| `UnsafeFile` | 符号链接、特殊文件或不安全目录名 | |
| `Io{path,source}` | I/O 错误；权限错误附带 `denied_because` 解释 | 原样 |
| `UncertainCommit{commit_error, rollback_errors}` | 提交失败且回滚也失败，磁盘状态不可信 | |

`is_uncertain_commit()` 是 fail-close 判定：上层看到它必须停止运行时，不能当作普通警告。

### 3.4 `SessionMeta`（manager.rs:472，`META_VERSION = 1`）

`SessionMeta` 落盘为 `.index`（事件会话）或 `.meta`（旧会话），字段如下：

```rust
pub struct SessionMeta {
    pub v: u32,
    pub id: String,
    pub name: String, pub user_renamed: bool, pub ai_named: bool,
    pub owner: StorageOwner,                 // Unconfirmed | Legacy | Native
    pub import_info: Option<ImportInfo>,     // legacy_schema, source_sha256, importer_version, kind: Full|MetadataOnly
    pub fork_info: Option<ForkInfo>,         // root_id, parent_id, forked_at_ms, base_message_count, base_turn_count
    pub working_dir: PathBuf,
    pub created_at: i64, pub updated_at: i64,   // 毫秒
    pub turn_count: u32, pub message_count: u32,
    pub turn_stats: Vec<TurnStat>,
    pub detached_model_usage: ..., pub detached_unattributed_tokens: ...,
    pub origin: SessionOrigin,               // Manual | Scheduled | Delegated
    pub format_version: u32,                 // 事件日志格式版本，目录无需打开日志即可判定
    pub parent: Option<String>,              // 子会话（团队成员）指向主会话
}

pub struct TurnStat {                        // manager.rs:889
    pub after_message: usize, pub position_valid: bool, pub turn_id: u64,
    pub round_count: u32, pub tool_call_count: u32, pub duration_ms: u64,
    pub total_tokens: u32, pub errored: bool, pub used_tokens: u32, pub ctx_window: u32,
    pub model_usage: Vec<ModelUsageStat>,
}
```

### 3.5 `SessionLease`（manager.rs:1157）

`SessionLease` 是可克隆的 `Arc`，持有 `<id>.lease` 文件的 fs2 排他锁，drop 时解锁（RAII）。几乎所有写接口都要求传入租约，并通过 `validate_lease` 核对租约路径与目标目录桶是否一致。

### 3.6 `SnapshotHook`（snapshot.rs:101）

`SnapshotHook` 实现 kernel 的 `LifecycleHooks` 和 `CompactionCheckpoint`：

```rust
impl LifecycleHooks for SnapshotHook {
    fn checkpoint_taken(&self) -> Option<String>;                     // :1082
    async fn user_prompt_submit(&self, _text: &mut String) -> Result<(), String>; // 记录回合开始时间
    async fn turn_start(&self, convo: &mut Conversation);             // 在途提示检查点 + 后台捕获工作区
    async fn on_model_response(&self, response: &mut Message);        // 计轮次与 token，标记不可重放
    async fn turn_complete(&self, convo: &Conversation, reason: &StopReason, ctx: &TurnCtx); // 提交
}
impl CompactionCheckpoint for SnapshotHook {
    fn save(&self, snapshot: &SessionSnapshot) -> Result<(), CompactionCheckpointError>; // :1068
}
```

`SnapshotPersistenceStatus`（:49）是 hook 向运行时报告状态的单次信号，分三档：

- `uncertain_commit`：必须 fail-close；
- `cost_warning`：费用统计问题；
- `auxiliary_warning`：在回合末尾提示用户，不打到 stderr，因为全屏前端占着终端。

### 3.7 回退相关（rewind.rs）

```rust
pub struct RewindPoint {            // :189
    pub turn_id: u64, pub prompt_number: usize, pub prompt_preview: String,
    pub before_tree: Option<String>, pub after_tree: Option<String>,  // 仅对话回退时都为 None
    pub files: Vec<FileChangeSummary>,
}
pub(crate) struct RewindLedger { pub version: u32, pub points: Vec<RewindPoint> }  // LEDGER_VERSION = 2
pub(crate) struct RewindTransactionJournal {                                        // TRANSACTION_VERSION = 1
    pub version: u32, pub previous_points, pub retained_points,
    pub recovery_tree: Option<String>, pub restored_files: Vec<String>,
    pub target_snapshot: Option<SessionSnapshot>, pub committed: bool,
}
pub enum WorkspaceCheckpointError { Unsupported, InsufficientDisk, Io, Git, InvalidPath, Conflicts, Persistence, Compensation }
```

---

## 4. 磁盘布局与格式

### 4.1 目录结构

```text
$ATOMCODE_HOME/                         # 产品用户目录（ProductDirs::user()）
├── sessions/
│   └── <project_hash>/                 # 一个项目一个桶
│       ├── harness/                    # JOURNAL_DIR，目录扫描时跳过
│       ├── 20261021-ab12cd.events      # 权威事件日志（JSONL）
│       ├── 20261021-ab12cd.index       # SessionMeta，提交点
│       ├── 20261021-ab12cd.ui          # PresentationFile（只供 UI）
│       ├── 20261021-ab12cd.rewind      # RewindLedger
│       ├── 20261021-ab12cd.rewind.txn  # RewindTransactionJournal（事务进行中才存在）
│       ├── 20261021-ab12cd.todos       # TodoSidecar
│       ├── 20261021-ab12cd.replay      # ResumeReplay 标记
│       ├── 20261021-ab12cd.controller  # 控制器检查点（≤128 KiB）
│       ├── 20261021-ab12cd.lease       # 租约锁文件（永不删除）
│       ├── 20261021-ab12cd.meta.lock   # meta 锁文件
│       ├── 20261021-ab12cd.display-images/
│       ├── 20261021-ab12cd.artifacts/
│       ├── 20261021-ab12cd~reviewer.events   # 团队成员子会话（storage_id）
│       ├── 20261021-ab12cd~reviewer.index
│       └── old-session.snapshot.migrated     # 旧格式，被移走后保留
└── rewind/
    └── <worktree_hash>/<session_id>/   # 影子 Git 仓库（git dir）
```

**桶 id `project_hash`**（manager.rs:~1315）：

- 优先读项目目录下的标记文件 `<项目设置目录>/local/id`，同目录放一个内容为 `*` 的 `.gitignore`；
- 没有标记时回退到 `atomcode_config::util::stable_project_hash(dir)`；
- 会话开始时 `ensure_project_marker` 把当前 hash 固化进标记，所以目录改名后仍能找回同一个桶；
- resume 时 `pin_project_bucket` 修复改名导致的不一致。

注意回退仓库的桶是 **Git worktree 根**的 hash，会话桶是**工作目录**的 hash，两者可能不同。`rewind_retention.rs` 的模块注释特别提醒：在子目录启动的会话，其回退仓库在另一个桶下，所以按会话 id 跨桶查找。

### 4.2 `.events`（JSONL，追加写）

第一行是 header，之后每个已提交事实占一行：

```jsonl
{"header":{"version":15,"id":"20261021-ab12cd","created_at":1761000000000,"cwd":"/work/proj","inherited":0,"context":"# Session context\n..."}}
{"seq":1,"at":1761000000100,"event":{"kind":"turn_start","turn":1}}
{"seq":2,"at":1761000000101,"event":{"kind":"injected","turn":1,"text":"=== MEMORY ===\n...","origin":"memory"}}
{"seq":3,"at":1761000000102,"event":{"kind":"user_message","turn":1,"text":"修复登录 bug"}}
{"seq":4,"at":1761000000150,"event":{"kind":"step_start","turn":1,"round":1}}
{"seq":7,"at":1761000003000,"event":{"kind":"assistant_message","turn":1,"round":1,"text":"","tool_calls":[{"id":"c1","name":"read_file","arguments":"{...}"}],"meta":{...}}}
{"seq":8,"at":1761000003001,"event":{"kind":"tool_started","turn":1,"round":1,"call":{"id":"c1","name":"read_file"}}}
{"seq":9,"at":1761000003020,"event":{"kind":"tool_result_logged","turn":1,"round":1,"call_id":"c1","content":"...","is_error":false,"images":[]}}
{"seq":12,"at":1761000009000,"event":{"kind":"turn_end","turn":1,"stop":"stopped"}}
```

字段名用 `snake_case`，事件用内部标签 `kind`。示例中的字段是按源码类型示意的，精确的字段集合**待确认**，以 kernel `SessionEvent` 的 serde 派生为准。seq 5、6、10、11 的空洞来自瞬态事件，属于正常现象。

团队成员会话的 header 额外带 `member`：

```json
{"header":{"version":15,"id":"20261021-ab12cd~reviewer","parent":"20261021-ab12cd","inherited":0,
  "member":{"name":"reviewer","role":"review","task":"审查 PR","model":"glm-5","scope":["src/"]}}}
```

### 4.3 `.index` / `.meta`（`SessionMeta` JSON，原子整体替换）

```json
{
  "v": 1,
  "id": "20261021-ab12cd",
  "name": "修复登录 bug",
  "user_renamed": false,
  "ai_named": true,
  "owner": "native",
  "working_dir": "/work/proj",
  "created_at": 1761000000000,
  "updated_at": 1761000009000,
  "turn_count": 1,
  "message_count": 6,
  "turn_stats": [{"after_message":6,"position_valid":true,"turn_id":1,"round_count":3,
                  "tool_call_count":4,"duration_ms":8900,"total_tokens":15230,"errored":false,
                  "used_tokens":14800,"ctx_window":200000,
                  "model_usage":[{"provider_id":"zhipu","model_id":"glm-5",
                                  "tokens":{"input":9000,"output":430,"cached_input":5800}}]}],
  "origin": "manual",
  "format_version": 15
}
```

`write_index_unlocked` 写入时会把 `format_version` 提升到不低于当前版本。

### 4.4 其他旁挂文件

`.replay`（`ResumeReplay`，manager.rs:694–860 区间）记录“哪个未回答提示正在被重放”：

```json
{"to": 41, "turn": 7, "rewound": 45}
```

`rewound` 为空表示撤回事实还没写入；不为空时是已写入的 `Rewound` 事件的 seq。

`.todos`（`TodoSidecar`，跨压缩保留，issue #1503）：

```json
{"source_seqs":[88,102],"todos":[{"content":"补测试","status":"in_progress"}],
 "message_count":40,"through":{"turn":5,"round":3,"index":0},"baseline":null}
```

`source_seqs` 最多 4 个且非 0。写入回退对话的 `Rewound`，或写入 `Interrupted` 之后，`append_events` 会调用 `rebuild_todo_sidecar_after_undo` 重建它；这一步尽力而为，失败只记警告。

`.rewind`（`RewindLedger`）：

```json
{"version":2,"points":[{"turn_id":3,"prompt_number":2,"prompt_preview":"把 X 改成 Y",
  "before_tree":"4b825dc6...","after_tree":"9a1f...","files":[{"path":"src/a.rs","additions":10,"deletions":2,"binary":false}]}]}
```

`RewindLedger::validate` 的约束：

- 版本在 `1..=2` 之间；
- 最多 100 个点；
- `turn_id` 严格递增且不为 0；
- 两棵树要么都有，要么都没有。

`.ui`（`PresentationFile`）：

```json
{"v":1,"entries":[{"anchor":{"kind":"after_turn","turn_id":3},"role":"assistant","text":"..."}]}
```

故意不用 kernel 的 `Message`，确保展示内容不会误入模型上下文。上限为 `MAX_PRESENTATION_BYTES` 16 MiB、`MAX_PRESENTATION_ENTRIES` 100k。

### 4.5 尺寸上限（manager.rs 31–127）

| 常量 | 值 |
| --- | --- |
| `MAX_JSONL_BYTES` | 512 MiB（单个 `.events` 文件） |
| `MAX_JSONL_LINE_BYTES` | 16 MiB |
| `MAX_JSONL_LINES` | 1,000,000 |
| `TAIL_WINDOW` | 64 KiB（尾部扫描） |
| `MAX_SNAPSHOT_BYTES` | 64 MiB |
| `MAX_SNAPSHOT_MESSAGES` | 100,000 |
| `MAX_META_BYTES` | 4 MiB |
| `MAX_SESSION_ID_BYTES` | 128 |
| `MAX_TODO_SIDECAR_BYTES` | 256 KiB |
| `MAX_STORED_STRING_BYTES` | 8 MiB |
| `MAX_IMAGE_BASE64_BYTES` | 32 MiB |
| `MAX_RESUME_REPLAY_BYTES` | 4096 |
| `.controller` | 128 KiB |

### 4.6 `format_version` 演进

| 版本 | 新增 |
| --- | --- |
| 2 | `ToolStarted` |
| 3 | `Asked` / `Answered` |
| 4 | `PolicyIntervention`、`Interrupted`、`RateLimitPaused`、`ToolResultsStubbed`、`InternalNudge` |
| 5 | `Rewound` / `RewindScope` |
| 6 | `PartialReply` |
| 7 | `Stopped` |
| 8 | `PersonToMember`、`TeamNote` |
| 9 | `MessagesRewritten`、`Compacted.from`、Compacting / CompactionDegraded 通知 |
| 10 | `Checkpointed` |
| 11 | `ConfigSkipped` |
| 12 | `MemberNotRestored` |
| 13 | Skill 注入 |
| 14 | `ContextRetention`（ADR 0029） |
| 15 | `ReplyCheckpoint` + `SessionInterrupted` |

ADR 0024 正文仍写着 version 4，ADR 0029 写着 14，但代码以 kernel `session.rs:609` 的 **15** 为准，文档已落后于代码。

**向前兼容规则：**

- header `version` 大于当前版本时返回 `FutureSchema`；
- 遇到未知 `kind` 时，`event_of`（events.rs:2394）**不报 `Corrupt`**，而是报 `FutureSchema`，其中 `found = max(header.version, current) + 1`。这样旧二进制打开新会话时，会提示“需要更新版本”，而不是“文件损坏”；
- 目录列表通过 `SessionMeta.format_version` 计算 `needs_newer_version`，不打开日志就能标记。

---

## 5. 关键流程

### 5.1 创建事件会话（events.rs:189 `create_event_session`）

```mermaid
sequenceDiagram
    participant H as harness
    participant M as SessionManager
    participant FS as 磁盘
    H->>M: acquire_lease(id)
    M->>FS: open <id>.lease + try_lock_exclusive
    H->>M: create_event_session(lease, header, meta)
    M->>M: 校验 header.id == meta.id == storage_id，owner == Native
    M->>FS: 若 .index/.events/.meta/.snapshot 任一存在 → 拒绝
    M->>FS: atomic_write(<id>.events, header 行)
    M->>FS: atomic_write(<id>.index, meta)  ← 提交点
```

如果 `.events` 已写但 `.index` 未写，这个会话**不存在**：`is_event_session` 以 `.index` 为准，目录也不会列出它。

### 5.2 追加事件（events.rs:240 `append_events`）

```text
append_events(lease, events)
 ├─ validate_lease + is_event_session（必须已有 .index）
 ├─ 序列化为一个 buffer（跳过 is_transient 的事件）
 ├─ retry_transient_file_access(open_append_file)   # 10/30/60ms 重试 PermissionDenied/WouldBlock/Interrupted
 ├─ fs2 排他锁
 ├─ drop_unterminated_tail()    # 末行没有 '\n' 视为撕裂，set_len 截掉；连一行完整内容都没有时报 Corrupt
 ├─ 检查 MAX_JSONL_BYTES
 ├─ seek(End) + write_all
 ├─ index_the_chosen_name()     # 维护 .index 中的名字等
 └─ 若含 conversation 范围的 Rewound 或 Interrupted → rebuild_todo_sidecar_after_undo（尽力而为）
```

**seq 由调用方分配**。它之所以安全，是因为只有持有租约的单写者能写。如果需要在锁内分配 seq，使用 `append_event_allocating(lease, floor, build, commit)`：

1. 加锁后计算 `seq = max(last_recorded_seq, floor) + 1`；
2. 调用 `build(seq)` 构造事件；
3. 调用 `commit(seq)`，例如写 `.replay` 标记；
4. 最后写入日志。

resume 撤回就使用这条路径，见 §5.5。

**读侧**（`read_event_log_bounded`）：

- 忽略撕裂的最后一行；
- 跳过空行；
- 缺少 `seq` 或 `event` 的记录报 `Corrupt`；
- 检查各项上限。

### 5.3 投影（events.rs:989 `project_snapshot` / `snapshot_of`）

```text
.events ──read──▶ Vec<LoggedEvent>
          └─ retained_events()         # 应用 Rewound / Interrupted 撤销
          └─ filter(is_model_visible)
          └─ derive_messages_with_meta # Compacted 把 through 之前的内容替换为摘要；MessagesRewritten 按 seq 改写文本
          └─ SessionSnapshot{messages, turn_counter = max turn, request_counter}
```

`save_snapshot` 对事件会话是**空操作**，`load_snapshot` 对事件会话改为从日志投影。所以快照只是派生视图，不再落盘。

### 5.4 打开与旧格式转换（events.rs:1544 `open_as_events`）

```mermaid
flowchart TD
    A[open_as_events / open_for_resume_noting] --> B{refuse_newer}
    B -- header.version 过新 --> X1[FutureSchema]
    B -- meta.parent 非空 --> X2["InvalidId（子会话须经主会话打开）"]
    B --> C[move_snapshot_files_aside + record_chosen_name]
    C --> D{is_event_session?}
    D -- 是 --> E[直接返回]
    D -- 否 --> F[convert]
    F --> F1["events_from_snapshot(snapshot)"]
    F1 --> F2["stamp_turn_times：用 .jsonl 时间戳给事件打时间"]
    F2 --> F3["name_from_meta → Titled 事件"]
    F3 --> F4["已接受的在途提示（is_resumable_prompt）→ TurnStart + UserMessage"]
    F4 --> F5["header.context = stored_prompt"]
    F5 --> G["with_meta_lock { 写 .events；复制 SIDECARS；写 .index（提交点） }"]
    G --> H["旧文件 rename 为 *.migrated（不删除）"]
```

- `SIDECARS`（events.rs:1839）把旧旁挂文件映射到新名：`ui.json→ui`、`rewind.json→rewind`、`rewind.txn.json→rewind.txn`、`todos.json→todos`。
- `SNAPSHOT_FILES`（:1848，8 项）在转换后改名为 `*.migrated`，**永不删除**，作为回退旧版本时的保险。
- **新文件名是刻意选的**（ADR 0024 §16）：旧版二进制只认 `.meta` / `.snapshot` / `.ui.json`，看不见 `.index` / `.events` / `.ui`。升级后如果再回滚，旧版不会误读或覆盖新格式。

`events_from_snapshot`（:2240）的转换**有损**：

- 非合成的 `System` 消息被丢弃（persona 每次重新渲染）；
- 合成的 `System` 消息变成 `Injected{Memory}`（以 `=== MEMORY ===` 开头时）或 `Injected{CompactionSummary}`；
- 合成的 `User` 消息变成 `Continuation`，或者变成挂到前一条工具结果上的图片；
- 如果 `turn_counter > turn`，补一条 `TurnEnd{Stopped}`。

### 5.5 恢复（resume）与重放未回答的提示

```mermaid
sequenceDiagram
    participant UI
    participant M as SessionManager
    UI->>M: acquire_lease(id)
    UI->>M: recover_interrupted_turn(lease)   %% 先收尾崩溃回合
    UI->>M: load_native_session_for_resume_noting(...)
    M->>M: 读 .replay 标记
    alt 有标记
        M->>M: pending_replay_prompt → StillWaiting / Started / Stale
    else 无标记
        M->>M: unanswered_prompt(events)
        Note right of M: 最后一个 TurnStart 之后只有 Injected/Titled/Checkpointed/<br/>Compacted/Stubbed/Rewritten 或良性 Notice
        M->>M: 写 .replay{rewound: None}；返回“虚拟 Rewound + 待重放提示”的视图
    end
    UI->>M: prepare_resume_replay(lease)
    M->>M: append_event_allocating(Rewound{to}) ；commit 回调写 .replay{rewound: Some(seq)}
    M-->>UI: Prepared / Obsolete
    UI->>UI: 把提示重新提交给 agent
```

- `unanswered_prompt`（events.rs:2013）找“已接受但模型还没开始处理”的提示。可以容忍的尾随事件包括良性 Notice：`CompactionDegraded`、`ConfigSkipped`、`MemberNotRestored`。
- `unterminated_turn` 识别“上次在回合中途停止”，并在 UI 上提示。
- 如果 append 失败，只有 `resume_retraction_is_absent` 确认撤回确实没写入时才清除 `.replay`。否则保留标记，下次恢复时幂等处理。
- 旧快照路径使用 `.snapshot.inflight`（`InflightSnapshot{version, replay_safe, snapshot}`）。只有当它等于规范前缀再加一条可恢复的用户消息时才被认可。`SnapshotHook::on_model_response` 调用 `mark_inflight_not_replayable`，模型一旦开始响应，就不能再把这条提示当作“未回答”重放。

### 5.6 崩溃回合的恢复（recovery.rs:171）

```text
recover_interrupted_turn(lease)
 ├─ events = load_events；own = events[header.inherited..]   # 继承自父会话的未完成回合不算自己的
 ├─ unanswered_prompt(own) 有值 → 返回 None（交给 resume 重放）
 ├─ recovery_facts(own)：最后一个 TurnStart 没有 TurnEnd 且仍可见时：
 │    · 对每个没有结果的 tool call 补 ToolResultLogged{is_error:true,
 │        "Runtime exited before a tool result was recorded. Execution outcome is unknown..."}
 │    · ReplyCheckpoint 聚合出的未完成回复 → PartialReply
 │    · Injected{Reminder, "上一轮未正常结束，已恢复…避免重复执行。"}
 │    · Notice{SessionInterrupted, detail=恢复摘要（回复段数/工具结果数/未知结果列表）}
 │    · TurnEnd{stop: InternalError}
 └─ append_events（seq 从 last+1 连续分配）
```

模块文档强调：**恢复是在新获得的租约下显式追加，绝不是读取历史时的副作用**，正在运行的运行时重建时也不得调用它。工具结果标记为“未知”而不是“失败”，也**不会自动重新执行**，避免重复的副作用。

### 5.7 每回合持久化（snapshot.rs:1106–1474）

```text
user_prompt_submit  → TurnAccum{started_ms = now}
turn_start          → 等前一个捕获任务结束；创建 PendingRewindPoint；
                      spawn_blocking 捕获工作区（共享 future，可多方等待）；
                      save_inflight_snapshot(_with_lease)(replay_safe = true)
on_model_response   → 等工作区基线捕获完成（工具执行前必须有基线）；累计 round/tool/token；
                      mark_inflight_not_replayable
turn_complete       → 捕获 after_tree + diff → RewindPoint；
                      commit_native_runtime_mutation(lease, snap, |meta| {
                          auto_name; updated_at; turn_count += 1; message_count;
                          push TurnStat{errored = reason != Stopped, ...} });
                      失败时：uncertain → fail-close；可恢复 → auxiliary_warning，保留在途检查点
                      成功后：rewind.points 追加（上限 100）→ retain_points_report → 保存 .rewind
                      clear_inflight_snapshot
```

token 统计的细节在 `on_model_response` 里：`input = prompt - cached`、`output = completion`、`cached_input = cached`。三个桶互斥，避免缓存输入被计算两次。`total_tokens`、`used_tokens`、`ctx_window` 是三个不同语义，注释特意说明不能混用。

### 5.8 带回滚的多文件提交（manager.rs:2597 `commit_replacements_with_rollback`）

`commit_native_runtime_mutation` 和 `commit_native_import` 会改写多个文件（presentation、旧会话的 snapshot、meta）。规则如下：

1. 按顺序对每个文件执行 `atomic_write_tracked`，**meta 最后写**，作为目录可见的提交点；
2. 某个写入失败时，只回滚 rename **已经完成**的文件（`AtomicWriteFailure.mutated`）；
3. 如果什么都没替换（例如磁盘满导致第一个 tmp 写失败），返回普通错误，**不升级为 UncertainCommit**；注释说明这修复了“磁盘满被误判为持久化不确定而致命停止”的问题；
4. 回滚按逆序进行：有 `before` 就写回，没有就删除；
5. 回滚本身失败时返回 `UncertainCommit{commit_error, rollback_errors}`。

### 5.9 原子写（manager.rs:5743 `atomic_write`）

```text
create_dir_all(parent) → reject_existing_non_regular(path)
tmp = ".<name>.<pid>.<seq>.tmp"（create_new，私有权限）
write_all → sync_all → rename(tmp, path)  [renamed = true]
#[unix] File::open(parent).sync_all()     # 让目录项在断电后也能保留
失败时删除 tmp
```

临时文件名以 `.` 开头、以 `.tmp` 结尾，目录扫描不会把它当作会话。

### 5.10 分叉与分支

- `fork_event_session`（events.rs:1250）：
  - 复制源会话的全部事件，`header.parent = source`，`inherited = events.len()`；
  - 复制 presentation 和已校验的展示图片，带上 todo 旁挂；
  - 复制失败时删除目标，不留半成品。
- `copy_native_session`（manager.rs:3018+）：
  - **自动分叉**（租约被占用时，ADR 0024 的 `SessionBusyForked`）：先调用 `reap_abandoned_forks` 回收没人用的自动分叉，再写 `ForkInfo{root_id, parent_id, forked_at_ms, base_message_count, base_turn_count}`；
  - **显式分支**：清空 `fork_info`，`origin = Manual`，名字为 `"<name> (fork)"`。
- 目录列表里，`collapse_fork_lineages` 让同一个 fork root 只显示一行。

### 5.11 子会话（团队成员）与 `storage_id`

```rust
// events.rs:95
pub fn storage_id(session_id: &str) -> String { session_id.replace('/', "~") }
```

- 逻辑 id 是 `<lead>/<name>`，落盘 id 是 `<lead>~<name>`，因为 `validate_session_id` 禁止路径分隔符。
- 子会话的 `SessionMeta.parent` 指向主会话：
  - `list` 不显示它；
  - `children(parent)` 枚举它；
  - `refuse_newer` 会拒绝直接打开子会话（返回 `InvalidId`），必须经主会话打开。
- `delete(lease)` 先递归删除能拿到租约的子会话。

### 5.12 删除（manager.rs:~4157）

删除顺序：

1. 子会话；
2. 旧格式文件；
3. 事件会话文件，**`.index` 最后删**；
4. `.display-images/`；
5. `.artifacts/`（尽力而为）；
6. `rewind_retention::remove_session_stores` 删除该会话在所有桶下的回退仓库。

先删索引以外的文件，最后删索引。中途失败时，会话要么仍然完整可见，要么已不可见，不会出现“看得见但打不开”。

### 5.13 目录列表（catalog）

- `scan_catalog_cached`（manager.rs:~4415）：
  - 签名 `catalog_signature` 对每个文件的（桶名、文件名、mtime、长度）做哈希，再**可交换地相加**，因为 `read_dir` 的顺序不稳定；
  - 签名命中时跳过所有 meta 的读取和解析，但仍要做 O(N) 次 stat。
- `scan_bucket_into` 按桶分给最多 16 个线程（`catalog_scan_threads`），合并后做一次确定性排序，所以结果与串行扫描一致。
- `CatalogEntry` 带 `presence`（`LegacyOnly` / `NativeOnly` / `Both`）和 `needs_newer_version`。
- `find`：先精确匹配，再匹配唯一前缀，有歧义时报 `AmbiguousId`。
- 可见性：
  - `list_visible` 排除 `Delegated`（后台委派出的会话）；
  - `take_up` 把 `Delegated` 改为 `Manual`（用户接手）。

### 5.14 会话活动状态（events.rs:2592 `SessionActivity`）

`activity()` 先检查租约：没人持有时为 `Open`。有人持有时，从日志尾部逐行**倒序**扫描：

- `turn_end` 或 `rewound` → `Open`；
- `asked` 之后没有 `answered` → `Waiting`；
- `turn_start` → `Running`。

只需读尾部窗口，代价与日志长度无关。

### 5.15 代码回退（rewind.rs / snapshot.rs）

```mermaid
flowchart LR
    T0[turn_start] -->|spawn_blocking capture| BT[before_tree]
    BT --> TOOLS[工具执行]
    TOOLS --> T1[turn_complete] -->|capture + diff| AT[after_tree + files]
    AT --> RP[RewindPoint 入 .rewind]
    RP -->|/rewind| BR[begin_rewind：写 .rewind.txn]
    BR --> AP[apply_workspace_plan：先捕获 recovery_tree 再恢复]
    AP --> CC{对话侧提交成功?}
    CC -- 是 --> CM[commit_rewind：清除 txn]
    CC -- 否 --> CP[compensate_rewind：恢复到 recovery_tree]
```

- 影子仓库位于 `<user>/rewind/<bucket>/<session_id>`。每条命令都显式传 `--git-dir` 和 `--work-tree`，**绝不动用户的 HEAD、index、stash 和分支**。工作区必须属于某个 Git 仓库，否则功能关闭（fail closed）。
- 资源边界：
  - `DISK_FLOOR_BYTES` 2 GiB：剩余空间低于它就不捕获也不恢复；
  - `MAX_SNAPSHOT_FILE_BYTES` 5 MiB：单文件上限；
  - `STORE_BUDGET_BYTES` 500 MiB：超过后急切 gc；
  - 排除 `node_modules`、`target`、`dist`、`build`、`.venv`、`__pycache__`、`.next`、`.cache`；
  - 敏感文件（`.env*`、`*.pem`、`*.key`、`id_rsa` 等）不入仓库。
- `WorkspaceCapturePin` 用临时 ref 固定可达性，drop 时 `update-ref -d`。崩溃留下的 pin 被保守地保留，仍受预算约束。
- 启动时 `recover_pending_rewind` 处理遗留的 `.rewind.txn`：
  - 规范对话与 `target_snapshot` 一致 → 提交；
  - 否则回滚；
  - 代码回退中断 → 恢复工作区（测试 `pending_code_rewind_restores_workspace_after_interrupted_transaction`）。
- 跨会话保留（`rewind_retention.rs`）：
  - `sweep_in_background` 对每项目保留最新 20 个仓库，全局不超过 2 GiB；
  - 没有会话文件的仓库宽限 24 小时；
  - 只删除带 `atomcode-rewind-version` 标记文件的目录；
  - 跳过被运行时持有的会话。

---

## 6. 配置项与环境变量

| 名称 | 作用 | 位置 |
| --- | --- | --- |
| `ATOMCODE_HOME` | 产品用户目录，会话根为 `<home>/sessions` | 由宿主经 `ProductDirs` 传入 |
| `ATOMCODE_CODE_REWIND` | 取 `0` / `false` / `off` / `no` 时关闭代码回退，默认开启 | rewind.rs:84 `code_rewind_enabled` |
| Cargo feature `session` | 编译本模块 | capabilities `Cargo.toml` |
| `META_LOCK_WAIT_TIMEOUT` | meta 锁最多等 10 s，每 25 ms 重试 | manager.rs ~5402 |
| `TRANSIENT_FILE_ACCESS_RETRY_DELAYS_MS` | `[10, 30, 60]` | 同上 |
| 租约重试 | 3 次 × 5 ms，只为躲过 `lease_is_held` 的共享锁探测 | `acquire_lease` |

模块不直接读其他环境变量，路径解析都由宿主完成。

---

## 7. 错误与失败语义

### 7.1 会话 id 校验（manager.rs:5094 `validate_session_id`）

拒绝以下 id：

- 空串、超过 128 字节、`.` 或 `..`；
- 含 `/` 或 `\`；
- 含控制字符或 `< > : " | ? *`；
- 以点或空格结尾；
- Windows 保留名，如 `CON`、`PRN`、`AUX`、`NUL`、`COM1`–`COM9`、`LPT1`–`LPT9`（按第一个点之前的部分判断）。

`invalid_id` 在错误信息里截断显示过长的 id。

### 7.2 文件安全

- 新建文件使用私有权限（`set_private_create_mode`）；
- 打开时 `no_follow`，拒绝符号链接；
- 打开后 `ensure_opened_regular`，拒绝特殊文件；
- 写入前 `reject_existing_non_regular`，避免目标被换成目录或 FIFO。

Windows 有两处特殊处理（manager.rs `open_append_file`）：

- `append(true)` 只授予 `FILE_APPEND_DATA`，无法 `LockFileEx` 也无法 `set_len`，所以显式请求 `GENERIC_READ | GENERIC_WRITE`；
- 锁冲突以 raw OS error 32/33 报告，`is_file_lock_contention` 一并识别。

### 7.3 锁与租约

| 锁 | 文件 | 获取方式 | 冲突时 |
| --- | --- | --- | --- |
| 租约 | `<id>.lease` | `try_lock_exclusive`，3×5 ms | `SessionInUse`。上层可自动分叉（`SessionBusyForked`） |
| meta 锁 | `<id>.meta.lock` | 10 s 超时轮询 | `SessionInUse` |
| 追加锁 | `.events` 本身 | fs2 排他锁 | 阻塞等待 |
| 回退仓库 | `process_lock` + 进程内 `Mutex` | | |

**锁文件永不删除**。如果删除后重新创建，就可能出现两个 inode 被不同进程各自锁住的情况。`lease_is_held` 用共享 try-lock 探测，不改变状态。

### 7.4 失败分级

| 情况 | 结果 |
| --- | --- |
| 追加时发现撕裂的尾行 | 截掉后继续（自愈） |
| 读取时最后一行撕裂 | 忽略 |
| 中间行损坏 | `Corrupt` |
| 未知事件 kind 或版本过新 | `FutureSchema`，不当作损坏 |
| 普通 I/O 失败且回滚成功 | 可恢复：回合末 `auxiliary_warning`，保留在途检查点，下次成功提交时覆盖 |
| 回滚失败 | `UncertainCommit`，运行时必须 fail-close |
| 工作区捕获失败 | 退化为只回退对话；该点的 tree 字段清空 |
| 回退账本保存失败 | 恢复旧点列表；提示 `/rewind` 不会提供该点 |
| todo 旁挂重建失败 | warn，不影响日志 |
| 自己事务失败需要回滚日志 | `truncate_events(lease, mark)`，`mark = events_mark` 记录的文件长度；**只用于本写者自己的失败事务** |

---

## 8. 扩展点

1. **新增事件**：
   - 在 kernel `SessionEvent` 加变体，并递增 `SESSION_FORMAT_VERSION`；
   - 判断 `is_transient` 和 `is_model_visible`；
   - 在 `derive_messages_with_meta` 中处理投影；
   - 必要时在 `unanswered_prompt` 的可容忍集合或 `recovery_facts` 中处理。
   旧二进制遇到新 kind 会报 `FutureSchema`，这是预期行为。
2. **新增旁挂文件**：
   - 选一个旧版看不见的扩展名；
   - 如果需要从旧名迁移，加入 `SIDECARS`；
   - 在 `delete` 中删除；
   - 需要和 meta 同步提交时，走 `commit_replacements_with_rollback`。
3. **`LifecycleHooks`**：`SnapshotHook`、`SessionContextHook`、`StatusReminderHook` 都是 hook，新的每回合持久化逻辑应挂在这里，不要改 kernel。
4. **`RecallIndex` trait**（recall.rs:33）：默认实现是关键词版 `KeywordIndex`，可以替换为向量检索。
5. **`CompactionCheckpoint`**：由 `SnapshotHook` 实现，也可以换成其他持久化后端。

---

## 9. 测试

| 位置 | 代表性测试 |
| --- | --- |
| `session/events.rs`（2724+） | 撕裂尾行、FutureSchema、转换、fork、`unanswered_prompt` 等 |
| `session/manager.rs`（5799+） | id 校验、租约、目录列表、删除、提交回滚、旧格式导入 |
| `session/snapshot.rs`（1474+） | `saves_loadable_snapshot_and_meta_on_turn_complete`、`records_round_count_and_distinct_token_semantics`、`concurrent_rename_and_turn_complete_preserve_both_updates`、`turn_start_checkpoints_the_accepted_user_prompt`、`failed_unleased_snapshot_save_preserves_the_inflight_prompt`、`pending_rewind_is_rolled_back_when_conversation_was_not_committed`、`pending_code_rewind_restores_workspace_after_interrupted_transaction`、`uncertain_compaction_commit_is_reported_once`、`leased_compaction_reindexes_from_the_snapshot_read_under_the_manager_lock`、`model_response_waits_for_the_baseline_before_tools_can_run`、`failed_full_ledger_save_keeps_evicted_points_and_does_not_publish_a_new_point` |
| `session/recovery.rs` | `a_cold_resume_keeps_progress_and_is_idempotent_without_replaying_tools`、`an_inherited_unfinished_turn_is_not_recovered_as_the_childs_work`、`unresolved_tool_calls_are_unknown_not_successful_or_automatically_reissued`、`a_tool_id_reused_in_a_later_round_still_needs_its_own_result` |
| `tests/session.rs` | `recall_tool_passes_kernel_tool_conformance`、`snapshot_hook_passes_lifecycle_conformance`、`status_reminder_hook_passes_lifecycle_conformance` |
| `tests/session_fixture_invariants.rs` + `tests/fixtures/*.jsonl` | 真实会话夹具不变量：`p0_sprint_clean_session_tool_call_result_parity`、`path_404_recovery_session_has_no_shell_workarounds` 等 |

测试都用 `tempfile::TempDir` 作为根目录，不触碰真实的 `$ATOMCODE_HOME`。故障注入的边界是 `commit_atomic_write_tracked` 的 `BeforeReplace` / `AfterReplace`（`#[cfg(test)]`）。

---

## 10. 设计要点与坑

1. **权威只有一个**：`.events` 是事实，snapshot、presentation 和 meta 的计数都是派生数据。投影的错误可以靠重新投影修复，事实的错误修复不了，所以事实只追加，撤销也用 `Rewound`、`Interrupted` 这类事实表达。
2. **提交点单一**：`.index` 存在才算会话存在，所以创建时它最后写、删除时它最后删。
3. **seq 允许空洞**：瞬态事件不落盘，读取时不要假设 seq 连续。
4. **单写者假设**：调用方分配 seq 的前提是持有租约。需要锁内分配时（例如撤回与标记要原子关联），使用 `append_event_allocating`。
5. **撕裂尾行由写方修复**：读方只忽略，写方截断，所以崩溃后的第一次追加会自愈。
6. **新格式对旧版本不可见**：选新扩展名，而不是原地改格式。升级后回滚旧版仍能看到 `.migrated` 之前的旧会话，并且不会覆盖新数据。
7. **未知 kind 报 FutureSchema 而不是 Corrupt**：直接影响用户看到的提示是“请升级”还是“文件坏了”。
8. **恢复不自动重跑工具**：结果未知的工具调用写成 `is_error: true` 和明确说明，由模型或人确认后再决定。
9. **磁盘满不等于不确定**：只有 rename 已经发生的文件才需要回滚，避免误报致命错误。
10. **子会话 id 的 `/` 转为 `~`**：凡是接受会话 id 的 API，都要分清逻辑 id 和 `storage_id`。
11. **两个桶的 hash 来源不同**：回退仓库按 worktree 根，会话按工作目录。
12. **文档与代码的版本号不一致**：ADR 中的 version 数字已过时，以 kernel 常量为准。
13. **基线必须先于工具**：`on_model_response` 会等工作区基线捕获完成（`wait_for_checkpoint`），否则工具可能在基线之前改动文件，导致回退不准确。

---

## 11. 对 OpenTMD（Go 实现的同类项目）可借鉴之处

OpenTMD 当前的 `internal/session` 是“每会话一个 JSON 文件，整体重写”，用户消息和助手消息在回合成功后才保存。对照 AtomCode，可以按收益从高到低考虑：

1. **改为追加式事件日志 + 索引提交点**：
   - 用 `<id>.events`（JSONL）配合 `<id>.index`（元数据 JSON，最后原子写入）；
   - 回合中途崩溃也不会丢失已完成的工具结果；
   - 读取时忽略撕裂的尾行，写入时截断后追加。
   Go 中可用 `os.OpenFile(O_APPEND|O_RDWR)`，加 `syscall.Flock` 或 `github.com/gofrs/flock`。
2. **原子写模板**：tmp 文件（`O_EXCL`，权限 0600）→ `Write` → `Sync` → `os.Rename` → 父目录 `Sync`。需要区分“rename 前失败”和“rename 后失败”，前者不必回滚。
3. **租约文件**：用 `<id>.lease` 加非阻塞排他锁，防止 TUI 和 daemon 同时写同一会话。冲突时可以像 AtomCode 一样自动分叉出新会话，而不是报错。锁文件不要删除。
4. **格式版本与 FutureSchema**：
   - 在会话 header 和元数据中都写 `format_version`；
   - 旧二进制遇到新版本或未知事件类型时，提示“请升级”，而不是“文件损坏”。
5. **新文件名迁移**：OpenTMD 将来升级会话格式时，用新扩展名，把旧文件改名为 `.migrated` 保留，不要原地覆盖。
6. **崩溃恢复事实**：重新打开会话时，如果最后一个回合没有结束，为没有结果的工具调用补一条“结果未知、请核实、不要自动重试”的工具结果，再补回合结束事件。这样可以满足 OpenAI 协议要求的 tool_call/tool_result 配对，也能避免重复执行。
7. **未回答提示重放**：用户提示已保存但模型尚未响应就崩溃时，resume 应当提供重新提交，并用标记文件保证幂等。
8. **会话 id 校验**：参照 `validate_session_id`，禁止分隔符、保留名和控制字符。daemon `POST /chat` 接受外部 id 时尤其重要。
9. **项目桶标记文件**：用 `.opentmd/local/id` 固化项目 hash，目录改名后历史会话仍然可用。
10. **代码回退用影子 Git 仓库**：如果 OpenTMD 将来要实现 `/rewind`，可以使用独立 git dir（`--git-dir` / `--work-tree`），设置磁盘下限、单文件上限和总预算，排除大目录和敏感文件，并用事务日志支持崩溃补偿。
11. **目录列表缓存**：用（文件名、mtime、大小）的可交换哈希做签名，避免 `/resume` 列表每次都解析所有 JSON。
