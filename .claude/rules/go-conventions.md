---
description: "Go 代码约定：包名、错误处理、JSON tag、工具 Handler 签名"
paths: ["**/*.go"]
---

# Go 约定

- 包名小写、无下划线；导出标识符有意为之。
- 不忽略 `err`；错误用 `fmt.Errorf("...: %w", err)` 包装。
- JSON / TOML 字段 tag 用 `snake_case`。
- 工具 Handler：`func(ctx context.Context, args json.RawMessage) (string, error)`。
- 测试实体必须在 `tests/`；包目录只放相对符号链接。
- 版本由 `-X main.Version=...` 注入，不要硬编码。
