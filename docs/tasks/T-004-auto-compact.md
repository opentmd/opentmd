# T-004 自动压缩阈值与提示

状态：✅ · 需求：CTX-04 · 优先级：P1

> 实现说明：`internal/agent/compact.go` 的 `maybeAutoCompact`，在 `ChatTurn` 回合开始前触发（非回合内每轮）；
> 通过 `onStatus` 提示，未新增 daemon SSE 事件。摘要失败沿用既有机械摘要回退。

## 目标

上下文接近窗口时自动触发 `/compact` 并提示用户；阈值可配置；失败不丢消息。

## 现状（代码落点）

- 压缩：`internal/agent/compact.go`、`internal/compaction/compaction.go`（sacred floor、净收益校验）。
- 估算：`internal/agent/context.go`（chars/4 估算，按模型名推测窗口）。
- 循环入口：`internal/agent/agent.go` `runLoop`；用量：`usage.go`。

## 设计要点

- 配置：
  ```toml
  [agent]
  auto_compact = true
  auto_compact_threshold = 0.85   # 占窗口比例
  ```
- 触发点：每轮请求前（`runLoop` 起始与工具结果回填后），估算占比 ≥ 阈值则压缩一次；同一回合最多自动压缩 2 次，避免死循环。
- 压缩无净收益或失败：保留原会话，提示一次后本回合不再重试。
- 提示：TUI 通过事件展示「已自动压缩：A → B tokens」；headless/daemon 写入 stderr/SSE 一个 `notice` 事件（不破坏现有 golden，新增事件需更新契约文档）。
- 窗口未知（自定义模型）时不自动触发，仅在 `/context` 提示。

## 实施步骤

1. 配置项与默认值（默认开启需评估；建议默认开启、阈值 0.85）。
2. `runLoop` 接入检查与单回合计数。
3. 事件与 TUI 展示；daemon 契约若新增事件，按 `daemon-contract` skill 更新 golden。
4. 文档。

## 测试

`tests/internal/agent/auto_compact_test.go`：阈值触发、二次上限、压缩失败不改会话、窗口未知不触发（使用 mock provider，不联网）。

## 文档与变更记录

`user-guide/configuration.md`、`architecture/compaction.md`、`CHANGELOG.md`。

## 验收标准

- 长会话在阈值处自动压缩且回合继续；
- 压缩失败时消息零丢失；
- 关闭配置后行为与现状一致；
- 全量测试通过，golden 无非预期变化。

## 风险与不做

- chars/4 估算有误差：留余量，必要时改用 provider 返回的 usage 校准。
