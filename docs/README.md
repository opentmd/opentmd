# 内部资料

本目录只放**内部**资料；对外用户手册与文档站点在独立仓库
[`opentmd-docs`](https://github.com/opentmd/opentmd-docs)（本地同级目录
`../opentmd-docs`）维护。

| 路径 | 说明 |
|------|------|
| `roadmap.md` | 唯一的任务与进度清单（含 AtomCode 差距分析、完成状态与待办） |
| `prd/` | 初始产品需求文档（历史，保留立项背景与验收目标） |
| `atomcode/` | AtomCode 源码解读（只读参考；分册与专题互补，勿删） |

任务统一记在 `roadmap.md`；不再新增 `tasks/` 与提示词草稿目录。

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
