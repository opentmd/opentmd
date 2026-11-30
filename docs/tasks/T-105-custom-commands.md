# T-105 自定义斜杠命令

状态：✅ · 需求：CTX-02 · 优先级：P1

> **实现说明**：`internal/command`（加载与展开）、TUI `default` 分支回退到自定义命令、斜杠菜单合并展示、`/commands` 列表、
> `/import` 迁移 `.claude/commands`。测试：`tests/internal/command/command_test.go`、`tests/internal/migrate/migrate_test.go`。
> 未做：命令体内 `!` 行内 bash 与 `@` 展开（`@` 引用见 T-106，已对整条提示生效）；插件包 `commands/` 目录。

## 目标

`.opentmd/commands/<name>.md` 定义可复用提示，`/<name> [参数]` 展开后作为一轮对话发送，兼容 Claude Code 的 `.claude/commands`。

## 设计要点

- 加载顺序（后者覆盖前者）：`~/.opentmd/commands`，再从根目录到工作目录逐级 `.claude/commands`、`.opentmd/commands`。
- 子目录用 `:` 连接（`git/pr.md` → `/git:pr`）；frontmatter：`description`、`argument-hint`、`disabled`。
- 占位符：`$ARGUMENTS`（全部参数）、`$1`..`$9`（按空白切分）；正文没有占位符时参数追加在末尾，不丢弃。
- 内置命令优先：自定义命令只在内置分发全部未命中后生效，不能覆盖 `/help` 等。
- 单文件上限 64 KiB。命令体只是提示文本，不会直接执行任何 shell。

## 验收

- `/<name> args` 展开并发送；出现在斜杠菜单与 `/commands`；`/import` 可迁移 `.claude/commands`（不覆盖已有）。
