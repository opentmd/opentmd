---
name: docs-sync
description: 新增用户可见能力或改行为后，同步 README 与 opentmd-docs 的 user-guide、architecture、development。
---

# 文档同步（docs-sync）

用户参数: $ARGUMENTS

## 必须更新（按变更类型）

| 变更 | 文档 |
|------|------|
| 用户可见命令/能力 | `README.md`、`../opentmd-docs/user-guide/` |
| 架构/包职责 | `../opentmd-docs/architecture/`、`../opentmd-docs/development/project-structure.md` |
| 构建/测试/脚本 | `../opentmd-docs/development/` |
| 配置项/环境变量 | `../opentmd-docs/user-guide/configuration.md` |
| 文档站点 | `../opentmd-docs/site/` |
| AI 协作约定 | `OPENTMD.md`、`CLAUDE.md`、`.github/copilot-instructions.md` |

## 注意

- `docs/atomcode/` 只读参考，不写 OpenTMD 实现说明。
- 中文文档为主；示例命令可复制即用。
