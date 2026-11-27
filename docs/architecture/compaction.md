# 对话压缩 (Compaction)

参考 AtomCode 的 `/compact` 命令，将会话中较早的消息合并为 LLM 摘要，减少上下文占用。

## 触发方式

TUI 斜杠命令：

```bash
/compact              # 自动摘要旧消息
/compact LSP 集成     # 聚焦某主题的摘要
```

## 行为

1. 会话至少 **8 条消息**才触发压缩
2. 保留最近约 **6 条**消息，且保留窗口必须从**真实用户消息**开始（不会留下没有 user 的 assistant 尾巴）
3. **Sacred floor**：第一条真实用户消息永远保留原文，位于摘要之后、最近窗口之前，且不再重复写入摘要
4. 对更早的消息生成 LLM 摘要
5. 合并为一条 `[Previous conversation summary]` 用户消息写入 session
6. 若摘要未减小上下文体积，自动回滚

LLM 摘要失败时回退为机械拼接摘要。

`Plan` 结构：`KeepFrom`（保留窗口起点）、`Pinned`（sacred floor 消息）、`Content`（送摘要的文本）。`ApplyPlan` 先构造 `[summary] + Pinned + messages[KeepFrom:]`，体积严格变小才通过 `ReplaceMessages` 追加 `replace` 事件。

## 实现

| 文件 | 说明 |
|------|------|
| `internal/compaction/compaction.go` | PlanSession / Summarize / ApplyPlan |
| `internal/agent/compact.go` | `Agent.Compact()` |
| `internal/session/session.go` | `ReplaceMessages()` 追加 `replace` 事件（不改写历史） |

## 与 AtomCode 的差异

AtomCode 在完整对话（含 tool result）上做 cache-friendly stub + drain+summarize 多层策略。OpenTMD 当前 session 仅持久化 user/assistant 消息，压缩针对 session 级别的 user/assistant 轮次，实现更轻量。
