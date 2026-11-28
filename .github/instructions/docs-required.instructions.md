---
description: 用户可见能力变更必须同步文档
applyTo: "**/*"
---

# 文档同步

对外文档位于同级仓库 `opentmd-docs`（本仓库检出时的 `../opentmd-docs`）。
新增或变更用户可见能力时，同步更新：

- `README.md`（本仓库的项目概览）
- `../opentmd-docs/user-guide/`（用户手册）
- `../opentmd-docs/architecture/`（若涉及设计）
- `../opentmd-docs/development/`（若涉及构建/测试/脚本）
- `../opentmd-docs/site/`（若涉及文档站点）

`docs/atomcode/` 为只读参考，不在其中写 OpenTMD 实现说明。
