---
name: add-slash-command
description: 新增或修改 TUI 斜杠命令（internal/tui 分发、帮助文案、别名、中文提示、测试）。
---

# 新增斜杠命令（add-slash-command）

用户参数: $ARGUMENTS

## 步骤

1. 在 `internal/tui` 的命令表 / switch 中注册命令名与别名。
2. 用户可见文案用中文；`/help` 与 `../opentmd-docs/user-guide/commands.md` 同步。
3. 忙碌态（busy）下：普通文本可 steer；斜杠命令通常要求先取消——保持现有行为一致。
4. 测试写在 `tests/internal/tui/`，符号链接回 `internal/tui/`。
5. 跑 `go test ./internal/tui` 与 `./scripts/check-test-layout.sh`。

## 注意

- 命令名统一小写；别名写在同一分发路径。
- 不要在 headless 路径假设 TUI 状态存在。
