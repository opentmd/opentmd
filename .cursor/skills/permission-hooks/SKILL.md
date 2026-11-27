---
name: permission-hooks
description: 修改权限规则、审批闸、plan/ask/edits/auto 模式或 Hooks（CC 协议）时使用。
---

# 权限与 Hooks（permission-hooks）

用户参数: $ARGUMENTS

## 要点

1. `[permissions]`：`deny` 优先于 `allow`；路径感知（工作区外、敏感路径）。
2. 工具中间件顺序：plan → repair/coerce → PreToolUse hooks → 审批 → handler → Post。
3. Hooks 遵循 Claude Code 协议：stdin JSON、permissionDecision、exit 2、matcher。
4. plan 模式禁用写工具；只读 MCP（readOnlyHint）可例外。
5. 测试在 `tests/internal/permission/`、`tests/internal/hook/`、`tests/internal/tool/`。
6. 不要在测试里依赖真实 `~/.opentmd`；用 `t.Setenv("HOME", t.TempDir())`。
