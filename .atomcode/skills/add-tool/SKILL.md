---
name: add-tool
description: 为 OpenTMD 新增或扩展 agent 工具（internal/tool 注册、schema、权限、并行安全、中间件、测试与文档）。
---

# 新增工具（add-tool）

用户参数: $ARGUMENTS

## 目标

在 `internal/tool` 注册一个可被模型调用的工具，并保证权限、plan mode、并行安全与测试布局正确。

## 步骤

1. 在合适的 `internal/tool/*.go` 中 `Register(llm.ToolDefinition{...}, handler)`。
2. Handler 签名必须是：
   `func(ctx context.Context, args json.RawMessage) (string, error)`。
3. Parameters 用现有 `objParam` / `strParam` 助手；JSON tag 用 `snake_case`。
4. 若只读：在 `Registry.ParallelSafe` / annotations 中标记，使 plan mode 可用且可并行。
5. 若写文件/执行命令：确认走 permission + hooks 中间件；危险命令要能被 deny 规则拦住。
6. 测试实体写在 `tests/internal/tool/`，包目录只放符号链接；跑
   `./scripts/check-test-layout.sh && go test ./internal/tool`。
7. 同步文档：`../opentmd-docs/user-guide/commands.md`（若用户可见）、`../opentmd-docs/architecture/`、
   必要时 `README.md`。

## 验收

- `go build ./...` 通过
- 相关单测通过
- `/tools` 能看到新工具（或 mode 过滤符合预期）
