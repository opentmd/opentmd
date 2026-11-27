---
name: daemon-contract
description: 修改 daemon HTTP/SSE、审批认领或会话线格式时使用。维护 golden 契约与 host 层导入边界。
---

# Daemon / 会话契约（daemon-contract）

用户参数: $ARGUMENTS

## 红线

- `internal/daemon` 禁止直接导入 `internal/provider` / `internal/deepseek`（见
  `tests/internal/daemon/contract_test.go`）。
- SSE / session events 线格式由 golden 固定：
  - `tests/internal/daemon/testdata/*.golden`
  - `tests/internal/session/testdata/*.golden`

## 步骤

1. 改协议前先读现有 golden 与契约测试。
2. 有意变更线格式时：`UPDATE_GOLDEN=1 go test ./internal/daemon ./internal/session`，
   并人工 review golden diff。
3. 审批：`approval_id` / `call_id` 一次性认领；重复/过期要 404。
4. `done` 事件携带 `stop_reason`。
5. 布局检查：`./scripts/check-test-layout.sh`。
