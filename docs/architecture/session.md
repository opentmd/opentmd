# 会话管理系统

## 概述

会话系统位于 `internal/session/`，提供多轮对话的记忆持久化和恢复功能。

## 核心类型

### Message

```go
type Message struct {
    Role      llm.Role
    Content   string
    Timestamp time.Time
    Summary   bool   // /compact 生成的消息；计入 provider 历史但不计入真实轮次
}
```

### Session

```go
type Session struct {
    ID        string
    Title     string
    CreatedAt time.Time
    UpdatedAt time.Time
    Messages  []Message
}
```

### Store

```go
type Store struct {
    dir     string   // 存储目录 (~/.opentmd/sessions/)
    persist bool     // 是否启用持久化
    current *Session // 当前活跃会话（事件日志的投影）
    nextSeq int64    // 下一个事件序号
}
```

## 存储格式（v2：追加式事件日志）

每个会话由两个文件组成：

```bash
~/.opentmd/sessions/
├── <uuid>.events   # 首行 header，之后每行一个事件
└── <uuid>.index    # 原子提交点：标题、时间、消息数、next_seq
```

`<uuid>.events` 示例：

```jsonl
{"header":{"version":2,"id":"550e...","title":"New Session","created_at":"..."}}
{"seq":1,"at":"...","event":{"type":"message","role":"user","content":"你好","title":"你好"}}
{"seq":2,"at":"...","event":{"type":"message","role":"assistant","content":"你好！"}}
{"seq":3,"at":"...","event":{"type":"replace","messages":[...]}}
{"seq":4,"at":"...","event":{"type":"rename","title":"认证重构"}}
```

事件类型：

| type | 作用 |
|---|---|
| `message` | 追加一条消息；首条用户消息可携带自动标题 |
| `replace` | 用完整消息列表替换投影（`/compact`、`/rewind`、fork 初始快照） |
| `rename` | 修改标题 |

约定：

- 日志是真相，`Session.Messages` 只是重放生成的投影；压缩、回退都不会改写历史行。
- 流式片段不落盘，只在回合结束/消息提交时写完整消息。
- 写入用 `O_APPEND`，每行一次写入并 `Sync`；追加前若发现半截尾行会先截断到最后换行处。
- 读取时尾部无法解析的最后一行视为撕裂写入并忽略（`Load` 会截断修复）；中间行损坏则报错。
- header `version` 大于 `FormatVersion(=2)` 时拒绝加载；未知事件类型忽略，便于前向演进。
- `<uuid>.index` 通过临时文件 + `fsync` + `rename` + 目录 `fsync` 原子替换。

### 旧 JSON 迁移

旧版 `<uuid>.json` 在首次 `Load` 时惰性迁移：写入 header + 一个 `replace` 事件与 index，然后把原文件重命名为 `<uuid>.json.migrated`。`List` 按 ID 去重并优先读取 `.events`；迁移失败时旧 JSON 保留。

## 事件写入矩阵

| 操作 | 追加事件 |
|---|---|
| `AddMessage` | `message`（首条用户消息同时写标题） |
| `Rename` | `rename` |
| `ReplaceMessages`（`/compact`） | `replace` |
| `RewindToTurn`（`/rewind`） | `replace`（剩余消息） |
| `Fork` | 新文件 header + `replace`（复制的消息） |

## 关键功能

### 启动恢复

`NewStore()` 启动时自动恢复最新 Session：
1. 列出所有会话（按更新时间降序）
2. 有历史 → 加载最新会话
3. 无历史 → 新建会话

### 消息管理

| 方法 | 功能 |
|------|------|
| `AddMessage()` | 追加 `message` 事件并更新 index |
| `ProviderMessages()` | 获取 Provider 格式的全部消息 |
| `ReplaceMessages()` | 追加 `replace` 事件（压缩等整表替换） |
| `Clear()` | 新建会话（旧会话保留） |
| `New()` | 新建会话并写 header/index |
| `Load(id)` | 重放事件日志；必要时迁移旧 JSON |
| `List()` | 列出所有会话（`.events` 优先，旧 JSON 兜底） |
| `EventsPath()` | 当前会话 `<id>.events` 的绝对路径（`describe_self` 使用） |
| `TurnCount()` | 真实用户轮次数（排除 `/compact` 摘要） |
| `RewindTurns(n)` | 删除最近 n 轮并追加 `replace`，返回被删除的消息 |
| `RewindToTurn(turn)` | 保留前 `turn` 轮（0 = 清空真实轮次），保留开头的压缩摘要 |

### 按轮回退（/rewind）

`/rewind [n]` 同时回退对话与文件：

1. `Agent.RewindTurns(n)` 先让 `internal/filehistory` 用 `UndoTurnsFrom(cut)` 恢复第 `cut` 轮及之后的文件快照（本轮新建的文件会被删除；同一文件多次编辑恢复为轮次开始前的内容）；
2. 文件恢复成功后再调用 `session.RewindToTurn(cut)` 截断对话并落盘；文件恢复失败时对话保持不变；
3. TUI 重新用 session 消息渲染界面。`/compact` 生成的摘要消息（`Summary=true`）不计入轮次，也不会被 `RewindToTurn(0)` 删除。

文件历史只在当前进程 / 当前 session 内有效：重启、切换 session 或分叉后，旧轮次只能回退对话，无法恢复当时的文件快照。`/compact` 成功后会重置文件历史，因为压缩后的轮次编号不再对应旧备份。

### 上下文窗口

`ProviderMessages()` 返回会话投影的全部消息；上下文过长时由 `/compact` 触发 `replace` 事件压缩历史，而不是在读取时截断。

## 配置关联

在 `config.toml` 中控制：

```toml
[session]
persist = true   # 是否持久化会话到磁盘
```

- `persist: true` → 每次变更追加 `.events` 事件并原子更新 `.index`
- `persist: false` → 仅内存中保存，重启丢失（仍可读取已有磁盘会话）

## 线格式契约

`<id>.events` 与 `<id>.index` 的字段由 `tests/internal/session/testdata/*.golden` 固定；
修改事件结构时运行 `UPDATE_GOLDEN=1 go test ./internal/session` 并 review diff。
