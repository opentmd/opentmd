# T-005 Hooks 事件补全

状态：✅ · 需求：EXT-03 · 优先级：P1

> 实现说明：`internal/hook`（`RunStop`/`RunPreCompact`/`RunNotification`）；触发点 `agent.runLoop`、`runIsolated`、`Compact`、`tool/middleware.go` 审批前。
> `PreCompact` 目前仅 `/compact`（trigger=manual）触发，自动压缩见 T-004。`../opentmd-docs` 本机不存在，待同步。

## 目标

在现有 `PreToolUse` / `PostToolUse` / `UserPromptSubmit` / `SessionStart` 之外，补齐 Claude Code 协议的
`Stop`、`SubagentStop`、`PreCompact`、`Notification`，使迁移自 `.claude` 的 hooks 开箱可用。

## 现状（代码落点）

- `internal/hook/hook.go`：`Event` 常量（约第 20–26 行）、`normalizeEvent`、matcher、stdin JSON、exit 2、超时。
- 触发点：`internal/tool/middleware.go`（Pre/Post）、`internal/agent/agent.go`（UserPromptSubmit/SessionStart）。

## 设计要点

| 事件 | 触发时机 | 能力 |
|---|---|---|
| `Stop` | 主 agent 回合正常结束（`TurnResult` 产生后） | 可 `block` 并注入原因，让 agent 继续一轮（需防循环：同回合最多 1 次） |
| `SubagentStop` | `task` 子 agent 结束 | 同上，对子 agent 生效 |
| `PreCompact` | `/compact` 或自动压缩前 | 仅通知，可附加 `additionalContext` 作为保留重点 |
| `Notification` | 需要用户注意（审批请求、长时间空闲） | 仅通知，不可阻断 |

- 事件名归一化沿用 `normalizeEvent`（CC 名与 snake_case）。
- stdin JSON 字段对齐 CC：`session_id`、`hook_event_name`、`stop_hook_active` 等；未知字段忽略。
- 保持现有超时与 fire-and-forget 语义；`Stop` 的阻断必须有防无限循环保护。
- 不削弱现有 hook 超时与信任边界（项目级 hooks 受工作区信任约束）。

## 实施步骤

1. 扩展 `Event` 与 `normalizeEvent`、`Summary()`、`/hooks` 展示。
2. 在 `agent` 回合收尾、`subagent`、`compact`、审批请求处触发。
3. `Stop` 阻断的继续逻辑与计数保护。
4. 更新 `architecture/hooks.md` 与 `permission-hooks` skill 说明。

## 测试

`tests/internal/hook/hook_test.go` 增补：事件名归一化、各事件的 stdin 载荷、`Stop` 阻断一次后不再循环；
`tests/internal/agent/` 增补回合收尾触发用例（mock provider）。

## 文档与变更记录

`../opentmd-docs/architecture/hooks.md`、`user-guide/hooks.md`、`CHANGELOG.md`。

## 验收标准

- 导入的 `.claude` hooks 中上述四类事件均能触发；
- `Stop` 阻断后 agent 继续且不会无限循环；
- 既有四类事件行为与 golden 不变；
- 测试与布局检查通过。

## 风险与不做

- 不实现 `PermissionRequest` 等更多事件，另开任务。
