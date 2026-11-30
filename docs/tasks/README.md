# 开发任务清单（对标需求落地）

> 来源：[gap/README.md](../gap/README.md)。
> 本目录把需求拆成可独立验收的任务；M1 已写成详细任务卡，M2–M4 在下表占位，开工前再展开。
> 总体进度仍以 [roadmap.md](../roadmap.md) 为准，任务完成后需同步更新两处。

状态：✅ 已完成 · 🚧 进行中 · ⬜ 待办

## 工作约定

1. 一次只推进一个任务；状态在本表与任务卡头部同时更新。
2. 每个任务必须：代码 + 测试 + 文档同步（`README.md`、`../opentmd-docs`、`.github/copilot-instructions.md`）。
3. 测试实体放 `tests/<包相对路径>/`，包目录只放相对符号链接；改完运行 `./scripts/check-test-layout.sh`。
4. 验证：`go build ./... && go test ./...`，并运行 `./scripts/check-docs-links.sh`。
5. 用户可见变更写入 `CHANGELOG.md` 的 `[Unreleased]`；不得硬编码版本号。
6. 涉及权限、hooks、plan 模式的改动，同步 `opentmd-docs/architecture/permission.md` / `hooks.md` 与 plan 模式阻断清单。
7. 新增斜杠命令须同时改 `slashCommands`（`internal/tui/slash.go`）、`handleSlash` 与 `/help`（`internal/tui/tui.go`）及 `user-guide/commands.md`。
8. 不得削弱现有审批、SSRF 防护、hook 超时；不提交任何密钥。

## M1 — 安全与基本盘（详细任务卡）

| 任务 | 需求 | 优先级 | 状态 | 任务卡 |
|---|---|---|---|---|
| T-001 `/init` 生成项目指令 | CODE-04 | P0 | ✅ | [T-001-init.md](T-001-init.md) |
| T-002 OS 级沙箱（bash） | SEC-01 | P0 | ✅ | [T-002-sandbox.md](T-002-sandbox.md) |
| T-003 bash 凭据外泄闸 | SEC-02 | P1 | ✅ | [T-003-credential-gate.md](T-003-credential-gate.md) |
| T-004 自动压缩阈值与提示 | CTX-04 | P1 | ✅ | [T-004-auto-compact.md](T-004-auto-compact.md) |
| T-005 Hooks 事件补全 | EXT-03 | P1 | ✅ | [T-005-hook-events.md](T-005-hook-events.md) |

建议顺序：T-001（独立、低风险）→ T-005 → T-004 → T-003 → T-002（跨平台，最重）。

## M2 — 体验追平

建议顺序：T-108 → T-104 → T-101/T-102 → T-112 → T-107 → T-103（依赖 provider 能力协商）→ T-109/T-110/T-111。已完成的任务带卡片链接。

| 任务 | 需求 | 优先级 | 状态 |
|---|---|---|---|
| T-101 可写子 agent（worktree 隔离可选） | AGT-01 | P1 | ⬜ |
| T-102 并行子 agent 与统一取消 | AGT-02 | P1 | ⬜ |
| T-103 多模态图片输入 | AGT-04 | P1 | ⬜ |
| T-104 文件级检查点（`/rewind` 与 `filehistory` 已有按轮回退，补任意点预览/仅回滚文件） | CTX-01 | P1 | ⬜ |
| T-105 自定义斜杠命令 `.opentmd/commands` | CTX-02 | P1 | ✅ [卡片](T-105-custom-commands.md) |
| T-106 `@file` / `@dir` 引用（`@url` 待做） | CTX-03 | P1 | ✅ [卡片](T-106-at-mentions.md) |
| T-107 MCP OAuth 与远程 HTTP | EXT-02 | P1 | ⬜ |
| T-108 SDK 与结构化输出 `--output-format` | EXT-04 | P1 | ✅（[卡片](T-108-structured-output.md)；Go 嵌入 SDK 待续） |
| T-109 GitHub Actions 示例与 action | INT-01 | P1 | ⬜ |
| T-110 评测基线（mock provider 子集） | UX-03 | P1 | ⬜ |
| T-111 企业托管策略 | SEC-03 | P1 | ⬜ |
| T-112 项目 MCP 首次使用确认 | SEC-05 | P1 | ⬜ |

## M3 — 生态与集成（占位）

| 任务 | 需求 | 优先级 | 状态 |
|---|---|---|---|
| T-201 插件 marketplace | EXT-01 | P2 | ⬜ |
| T-202 ACP 服务端 | INT-02 | P2 | ⬜ |
| T-203 GitHub 平台只读/评论工具 | INT-04 | P2 | ⬜ |
| T-204 代码库语义索引 | CODE-01 | P2 | ⬜ |
| T-205 代码图多语言化 | CODE-02 | P2 | ⬜ |
| T-206 DAP 接线 | CODE-03 | P2 | ⬜ |
| T-207 VS Code 扩展补齐 | INT-06 | P2 | ⬜ |
| T-208 推理/思考块统一 | AGT-06 | P2 | ⬜ |
| T-209 `/quality waive` | UX-02 | P2 | ⬜ |
| T-210 成本预算上限 | UX-04 | P2 | ⬜ |

## M4 — 远期（占位）

Team 角色与通信（AGT-03）、Notebook（AGT-05）、JetBrains/Neovim 经 ACP（INT-03）、后台远程 agent（INT-05）、
TUI 细节（UX-01）、输出风格（CTX-05）、审计 OTel（SEC-04）。

## 任务卡模板

```markdown
# T-xxx 标题
状态 · 需求 · 优先级
## 目标
## 现状（代码落点）
## 设计要点
## 实施步骤
## 测试
## 文档与变更记录
## 验收标准
## 风险与不做
```
