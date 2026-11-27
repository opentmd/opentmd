# 会话与持久化

> 会话的唯一权威是**追加式事件日志**（ADR-0024）。快照、transcript、UI 呈现、用量统计、遥测全部是它的投影。撤销、回退、压缩、恢复都是往日志里追加事实，不重写历史。

## 1. 为什么是日志而不是快照

快照式持久化只能回答"现在是什么"，回答不了"发生过什么"：一次撤销、一次压缩、一次人被中断的半截回复，都没有地方落。AtomCode 的取舍在 ADR-0024 里写死：

- **模型看到的消息**：`derive_messages` 从日志折叠；
- **界面画的内容**：`AgentEvent::Fact` 或 `SessionLog` 折叠；
- **落盘的东西**：日志逐条同步追加；
- **遥测的数据**：同一份日志派生。

所以"日志里没有的，界面上不该有"是一条可执行的不变量——`is_model_visible` / `is_transient` 就是它的类型表达（见 [kernel.md](kernel.md) §3）。

## 2. 磁盘布局

`SessionManager` 落在 `$ATOMCODE_HOME/sessions/<project_hash>/`（`crates/atomcode-capabilities/src/session/mod.rs:3`），构造入口 `for_project` / `with_root`（`manager.rs:1273-1297`）。

### 2.1 事件会话（当前格式）

| 文件 | 内容 |
|---|---|
| `<id>.events` | 头一行 `SessionHeader`，之后每条事实一行 `{seq, at, event}`；**流式片段不落盘** |
| `<id>.index` | `SessionMeta`：版本、名字、owner、fork/import 信息、回合统计、`format_version`、`parent`（`manager.rs:472-540`） |
| `<id>.ui` | 纯 UI 回放旁挂（`presentation.rs`） |
| `<id>.rewind` | 工作区 checkpoint 与 rewind 台账 |
| `<id>.rewind.txn` | 回退事务（中断可续做） |
| `<id>.todos` | 任务清单旁挂 |
| `<id>.lease` | 独占租约（`fs2`），竞争即 `SessionStoreError::SessionInUse` |
| `<id>.meta.lock` | 元数据写锁 |

路径分流：`format_path`（`manager.rs:1536-1542`）、`is_event_session`（`events.rs:170-172`）、`presentation_path`（`:1742`）、`todo_sidecar_path`（`:1529`）。

**文件名一律避开已发布版本扫描的后缀**，所以回滚一个旧版本不会读到半个会话。

### 2.2 旧格式（快照会话）

`.snapshot` / `.jsonl` / `.meta` / `.ui.json` / `.rewind.json` / `.rewind.txn.json` / `.todos.json`。

已发布版本存成快照的会话在**打开时转换一次**：`open_as_events`（`events.rs:1544`）把旧文件就地转成 `.events` + `.index`，旧文件加 `.migrated` 后缀挪开、**不删**；半途中断下次续做。

### 2.3 快照与投影

`SnapshotHook`（`session/snapshot.rs`）每回合取一次工作区 checkpoint，并维护 `.index` 里的统计与 rewind 台账。`TranscriptHook` 已删；harness 自己的 JSONL 行在本产品里关闭（`sessions/harness/` 下的旧 journal 不读）。

读者各自的投影：

| 读者 | 投影 |
|---|---|
| recall / `/worklog` | `events::turn_records` 折出每回合记录（撤回的回合标 `undone`） |
| 网页历史 | 日志里的回合时间 |
| Claude Code hooks | `transcript_path` 指向 `<id>.events` |
| daemon transcript API | `transcript_view::load`（只读，不落盘） |
| daemon 分页 | `display_history::{window, matches_snapshot}`（snapshot 变了返回 409 `history_changed`） |

## 3. 写入路径

产品里由 `session-store` 行顶替 harness 的 `session-persistence-jsonl`（`crates/atomcode-coding/src/session_store.rs:1-25`）：

```text
SessionEvent 产生
  └─► kernel/harness commit(ctx, log, event)
        ├─ log.record 得 seq
        ├─ ctx.emit::<SessionEventCommitted>(Committed{session, seq, at, event})
        └─ session-store 行订阅后【同步】追加一行 .events
```

三条硬约束：

1. **同步追加**：commit 返回之前就写完，不排队——稍后重建的 agent 要能重放出这条事实。
2. **第一次写失败即终局**：日志有洞就会重放出一段从未发生过的对话。之后一条都不再写、当前回合取消、runtime 上报 uncertain commit 并在回合结束时 fail-close。
3. **流式片段不落盘**：`AssistantChunk` / `ReasoningDiscarded` 是 `is_transient`。

## 4. 压缩：改投影不改历史

`SessionEvent::Compacted { through, summary, from }`：

- `through` 及之前的模型可见事实，在投影里被 `summary` 替换；
- 被折叠的事实**仍留在日志里**；
- `from` 之前的头部不被本次压缩折叠（会话的第一个请求是后续所有摘要的基准）；`0` 表示从头折。

两个"折叠做不到"的补充：

| 事实 | 作用 |
|---|---|
| `ToolResultsStubbed { through }` | 工具结果改成首行存根 / 头尾预览。长回合已经没有"settled"的东西可折，而撑爆窗口的几乎总是没人再需要的工具输出 |
| `MessagesRewritten { texts }` | 从某条事实起，模型看到的是**逐字提交**的替换文本。不写成规则在重放时重算，是为了让"存根怎么生成"以后变了也不影响旧日志的投影；重写是单调的，前缀缓存只失效一次 |

`Compacted` 与 `MessagesRewritten` 都是**事实**而不是渲染时推导，理由相同："模型当时看到的"必须等于"日志说的"。

`apply_plan`（`crates/atomcode-kernel/src/message.rs:904`）是唯一改变 epoch 的地方：只有净变小才提交并 `+1`，净亏/noop 被拒且 epoch 不变。策略侧见 [capabilities.md](capabilities.md) §4。

## 5. 撤销、回退、恢复

三者都是**追加事实**（ADR-0024 §17），日志不重写。

```rust
SessionEvent::Rewound { turn, to, scope }        // kernel/src/session.rs:446
enum RewindScope { Conversation, Code, Both }    // kernel/src/session.rs:632
SessionEvent::Checkpointed { turn, id }          // 该回合开始时的 checkpoint（:455）
```

- `to` 是第一个被撤回合的 `TurnStart` 序号；从 `to` 到当前的事实**不再进模型投影**，但留着，之后的读者仍能看到撤了什么。
- 会话层面的注入（记忆、压缩摘要）**留在投影里**；落在区间内的压缩随区间一起撤，投影回退到前一个压缩。
- `scope = Code` 只恢复工作区，对话不动；`Conversation` 反之。
- `SessionManager::append_conversation_change` 是撤销/rewind 的提交通道：目标不是已有前缀时，整段撤回再提交目标对话。唯一的日志截断例外是 `truncate_events`——重建失败时回滚自己刚追加、尚无 agent 读过的那段。

daemon 的无状态撤销与压缩走 `plan_conversation_change`：只**计划**变更，由宿主提交。

## 6. 恢复（resume）

```text
SessionManager::open_for_resume  (events.rs:1561)
  → (LoadedSession, Option<Message>)   // 第二个值是崩溃时未应答的用户消息
```

要点：

- 恢复**等于重放日志**（`session-native` 行就是这么做的），不回退到快照或任何别的来源。
- 读到比本构建更新的格式、或不认识的事件种类，按"更新的版本"拒读，索引里标 `needs_newer_version`。
- 崩溃恢复另有 `ReplyCheckpoint` → `PartialReply` 路径：异常结束时把已收到的文本与推理作为事实提交，所以人已经读到的半截回复不会在恢复后消失。
- 团队与 `task` 子 agent 的会话：各是一个事件会话，存成 `storage_id`（`<lead>/<name>` 的 `/` 换成 `~`），索引记 `parent`——所以目录/picker/`--continue`/recall 都不列、单独打开被拒、删 lead 时连带删。resume lead 时按 `children(lead)` 把没有 `Stopped` 的成员带回（角色按当前定义重算）。

## 7. 租约

- `SessionLease`（RAII，Clone，Drop 解锁，`manager.rs:1157`）。
- `acquire_lease` 用 `fs2` 拿独占锁，竞争返回 `SessionInUse`（`:2345-2379`）；`lease_is_held` 用共享锁探测（`:2388-2403`）。
- 一个会话同时只有一个 runtime 持有它。被委派的成员**各有一份自己的租约**，在 agent 创建时取、移除时放；取不到就不让它运行（`session_store.rs:19-25`）。

## 8. 目录与命名

`SessionMeta`（`manager.rs:472-540`）记录：版本、名字（`name` / `user_renamed` / `ai_named`）、`owner`（`StorageOwner`）、`import_info`、`fork_info`、`turn_stats`、`format_version`、`parent`。

目录扫描的入口是 `scan_catalog` / `scan_catalog_cached`（`manager.rs:4034` / `4426`），结果是 `CatalogScan`，异常以 `CatalogDiagnostic { kind, … }` 报告——坏文件不会让整次扫描失败。

命名有三条来源，都在日志里：首 prompt 猜的、模型摘要的、人 `/rename` 的；`Titled { user_set }` 让前端把用户起的名字显示得更显眼，最新的一条胜。

## 9. 会话列表与检索

- `list_sessions` 工具：`capabilities/src/session/session_list.rs:99`。
- `recall` 工具：`session/recall.rs`，带关键词索引，能检索早已结束的会话。
- `/worklog`：`session/worklog.rs`，把回合记录折成日记式摘要。

## 10. 兼容面

`atomcode-core` 已退役，历史 core JSON 只允许由 **daemon 私有 DTO 单向导入**：

- `crates/atomcode-daemon/src/legacy_convert.rs:16-33` 里的 `ConvertedLegacySession` / `CatalogSessionView` / `CatalogSessionPreview`；
- 禁止恢复 legacy writer、双向转换、runtime fallback 或新的 core facade；
- 兼容收口的度量是"减少一个 importer / 数据模型 / 转换链或 fallback"，不是移动文件或删行数。
