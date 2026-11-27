# 质量检查（`/quality`）

`internal/quality` 在交付前运行项目的构建 / 检查命令，并把失败证据（输出尾部）交回
用户与模型。它是**策略**而非审批：即使 `/auto-run` 或 `-y` 开启，质量命令仍按配置执行；
plan 模式下 `/quality` 也不会写文件（检查命令本身只读）。

## 命令来源

1. `config.toml` 的 `[quality] commands`
2. 为空时自动探测：

| 项目文件 | 命令 |
|---|---|
| `go.mod` | `go build ./...` → `go vet ./...` |
| `Cargo.toml` | `cargo check` |
| `package.json`（含 `"test"` 脚本） | `npm test --silent` |

## 行为

- 按顺序执行，**首个失败即停止**
- 每条命令 5 分钟超时，输出只保留尾部 4 KiB（避免刷屏）
- `/quality` 立即运行并显示结果；`/quality status` 查看上次结果
- 失败时把 `✗ command (Ns)` + 输出尾部作为证据展示，模型可据此修复

## 与其他机制的边界

- 与 `permission` 审批无关：`/quality` 是用户显式触发，不是 Agent 自作主张
- 与 `/compact` 无关：质量结果不写入会话事件日志
- 与 `/review` 无关：`/review` 让模型做只读审查，`/quality` 只执行配置命令

## 实现

- `internal/quality/quality.go` — Detect / Run / Format
- `internal/tui/autonomy.go` / `tui.go` — `/quality` 命令接线与 `qualityMsg`
