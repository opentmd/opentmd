# 内部资料

本目录只放**内部**资料；对外用户手册与文档站点在独立仓库
[`opentmd-docs`](https://github.com/opentmd/opentmd-docs)（本地同级目录
`../opentmd-docs`）维护。

| 路径 | 说明 |
|------|------|
| `roadmap.md` | 总体任务与进度清单（含 AtomCode 差距分析、完成状态与待办） |
| `tasks/` | 对标需求拆出的开发任务清单与任务卡（M1 详细，M2–M4 占位） |
| `gap/` | 对标 Claude Code / Cursor / Copilot / AtomCode 的差异矩阵与需求清单（含优先级、验收、里程碑） |
| `atomcode/` | AtomCode 源码解读（只读参考；分册与专题互补，勿删） |

总体进度记在 `roadmap.md`；对标需求的可执行任务拆分在 `tasks/`，不再新增提示词草稿目录。

对外文档（安装/使用/命令/配置、架构设计、构建发布、文档站点）请改
`../opentmd-docs/`：

- `user-guide/` — 用户手册
- `architecture/` — 架构设计
- `development/` — 构建与发布
- `site/` — 文档站点（`nav.json`、构建脚本、部署工作流）

在线文档：<https://www.opentmd.com>

内部文档改动后运行：

```bash
./scripts/check-docs-links.sh
```
