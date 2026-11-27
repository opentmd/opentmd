# AI 协作资产索引

本目录与 `.opentmd` / `.claude` / `.cursor` / `.atomcode` / `.github` 保持同构能力集。

## Skills（工作流）

| Skill | 用途 |
|-------|------|
| `test-layout` | 测试实体放 `tests/` + 符号链接 |
| `add-tool` | 新增 agent 工具 |
| `add-slash-command` | 新增 TUI 斜杠命令 |
| `provider-change` | Provider / SSE / 错误码 |
| `daemon-contract` | daemon SSE / session golden |
| `docs-sync` | 文档同步 |
| `permission-hooks` | 权限与 Hooks |
| `release-build` | 构建与发布 |

## Agents（角色）

| Agent | 用途 |
|-------|------|
| `reviewer` | 只读代码审查 |
| `tester` | 按布局写测试 |
| `debugger` | 失败定位与最小修复 |
| `security` | 安全审计 |
| `docs` | 文档撰写/同步 |

## Rules（约束）

| Rule | 用途 |
|------|------|
| `test-location` | 测试布局硬性约束 |
| `go-conventions` | Go 代码约定 |
| `security` | 安全基线 |
| `docs-required` | 文档必须同步 |
| `chinese-ui` | 用户可见中文文案 |

权威说明：`OPENTMD.md`、`tests/README.md`、`.github/copilot-instructions.md`。
