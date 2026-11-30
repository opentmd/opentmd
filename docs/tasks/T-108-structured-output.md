# T-108 结构化输出（EXT-04）

状态：✅（CLI 部分）；Go 嵌入 SDK 作为后续。

## 用法

```bash
opentmd -p "总结本仓库" --output-format json
opentmd -p "修复测试" --output-format stream-json
```

- `text`（默认）：与原行为一致。
- `json`：stdout 仅一行 result 对象：`type/subtype/is_error/result/stop_reason/session_id/error`。
- `stream-json`：NDJSON，事件 `text`（增量）、`status`（状态）、最后一条 `result`。
- 失败时仍输出 `is_error:true` 的 result，并以非零退出码结束；非法格式在运行前报错。

## 实现说明

- `internal/cli/headless.go`：`runHeadless` 基于 `Agent.ChatTurn`；root.go 新增 `--output-format`。
- 测试：`tests/internal/cli/headless_test.go`（json、stream-json、错误、text）。
- 待续：工具调用事件、token 用量字段、公开 Go 嵌入包。
