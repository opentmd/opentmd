---
mode: agent
description: 按项目约定新增 agent 工具
---

按照 skill `add-tool` 为 OpenTMD 新增工具：${input:toolName}。

要求：Register + schema + 权限/并行安全 + `tests/internal/tool/` 测试 + 文档同步。
完成后运行 `./scripts/check-test-layout.sh && go test ./internal/tool`。
