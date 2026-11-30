# T-106 `@` 引用

状态：✅（`@file` / `@dir`）· `@url` 未做 · 需求：CTX-03 · 优先级：P1

> **实现说明**：`internal/mention`；`Agent.ChatTurn` 在发给模型前展开，状态栏提示「已引用 / 未引用」。
> 测试：`tests/internal/mention/mention_test.go`、`tests/internal/agent/loop_test.go`（`TestMentionExpandsForModelButSessionKeepsOriginal`）。

## 目标

提示中的 `@path` 内联展开为文件内容或目录清单，减少一次 `read_file` 往返。

## 设计要点

- 仅展开工作区内、真实存在的路径；`token` 必须位于行首或空白之后（`a@b.com`、`@Override` 不受影响）。
- 拒绝并提示：工作区之外、符号链接逃逸、敏感路径（复用 `permission.IsSensitivePath`）、二进制、超出总量上限。
  展开发生在审批链之外，因此**不弹审批、一律拒绝**，需要时让模型走 `read_file`。
- 上限：单文件 64 KiB（截断并标注）、总量 256 KiB、目录 200 项、每条提示 20 个引用；目录跳过 `.git`/`node_modules` 等。
- 原提示文本不改动，内容追加为 `<referenced_files>` 块；**会话只保存原提示**（避免膨胀），后续轮次模型可重新 `read_file`。

## 未做 / 后续

- `@url`：需复用 `web_fetch` 的 SSRF 防护与审批，另行排期。
- TUI 路径补全（输入 `@` 弹出候选）。
