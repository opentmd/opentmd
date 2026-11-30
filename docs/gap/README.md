# 竞品对标：Claude Code / Cursor / GitHub Copilot / AtomCode

> 状态：草案 v1 · 内部文档
> 范围：以 OpenTMD-Cli 当前代码（见 [roadmap.md](../roadmap.md)、`internal/tool`、`internal/tui/slash.go`）为基线，
> 对标四个产品的差异与缺失，并转化为可排期、可验收的需求。
>
> **证据说明**：OpenTMD 与 AtomCode 的结论来自本仓库代码与 [atomcode/](../atomcode/README.md)；
> Claude Code / Cursor / Copilot 的能力来自公开产品文档与作者认知，**迭代很快，立项前须逐条复核**。
> 标记「未发现」表示在 `internal/` 中检索不到对应实现，不代表无任何替代手段。

## 文件索引

| 文件 | 内容 |
|---|---|
| [claude-code.md](claude-code.md) | OpenTMD 对标 Claude Code（含差距概览与优先级） |
| [cursor.md](cursor.md) | OpenTMD 对标 Cursor |
| [copilot.md](copilot.md) | OpenTMD 对标 GitHub Copilot |
| [atomcode.md](atomcode.md) | OpenTMD 对标 AtomCode |
| [requirements.md](requirements.md) | 可排期、可验收的需求清单（SEC/AGT/CODE/CTX/EXT/INT/UX） |

## 1. 背景与目标

OpenTMD-Cli 是单二进制终端 AI 编码助手（Go），已具备 agent 循环、权限分级、Hooks、MCP、Skills、会话与压缩、
代码图/LSP、TUI/headless/daemon/WebUI/VS Code 扩展。本文目标：

1. 明确与四个对标产品的**功能差异**；
2. 把缺口转化为带优先级与验收标准的**需求清单**；
3. 明确**不做**的范围，避免盲目追平。

非目标：复刻 Cursor 的自研 IDE、Tab 补全模型，或 Copilot 的云端托管 agent 基础设施。

## 2. 产品定位

| 产品 | 形态 | 核心优势 | 对 OpenTMD 的参照价值 |
|---|---|---|---|
| Claude Code | 终端 CLI（+IDE 扩展、SDK、GitHub Action） | 模型原生配合、subagent、hooks/skills/plugins 生态、沙箱 | 主要对标对象，CLI 体验与扩展协议 |
| Cursor | 定制 IDE（+ CLI、Background Agent） | 编辑器内联体验、Tab 补全、代码库索引、规则体系 | 代码库语义索引、规则、云端并行 agent |
| GitHub Copilot | IDE 插件 + CLI + 云端 Coding Agent | 与 GitHub（Issue/PR/Actions）深度集成、企业管控 | 平台集成、企业策略、PR 流程 |
| AtomCode | Rust 终端 agent（本项目路线图的参照） | 分层架构、审批闸、ACP、team | 已作为路线图基线，见 roadmap |

## 3. OpenTMD 的相对优势（需保持）

- 多 provider：OpenAI 兼容、Ollama、OpenRouter，可接国产与本地模型；Claude Code 不具备。
- 单二进制、零运行时依赖、跨平台（Go，`CGO_ENABLED=0`）。
- 资产兼容：`/import` 迁移 `CLAUDE.md`、`.claude`、`.cursor`、`.codex`、`.atomcode`、`.mcp.json`。
- 代码图工具（`find_references` / `trace_chain` / `blast_radius`）开箱可用。
- 中文优先的文档与 UI。
- 契约测试（daemon SSE、会话线格式 golden）与测试布局门禁。

## 4. 不做 / 暂缓

| 项 | 理由 |
|---|---|
| 自研 IDE 或 Tab 补全模型 | 超出 CLI 定位，成本远高于收益 |
| Cursor 式云端 Background Agent 基础设施 | 依赖托管服务；先以 daemon 与 GitHub Actions 覆盖（INT-01、INT-05） |
| AtomGit / GRayE 平台工具 | AtomCode 专有平台，与 OpenTMD 用户无关 |
| `change_dir` 工具 | 已有 `/cd`，roadmap 已决定不做 |

## 5. 里程碑建议

| 阶段 | 内容 |
|---|---|
| M1 安全与基本盘（✅ 已完成） | SEC-01（仅 Linux）、CODE-04、SEC-02、CTX-04、EXT-03 |
| M2 体验追平 | AGT-01/02/04、CTX-01/02/03、EXT-02/04、INT-01、UX-03 |
| M3 生态与集成 | EXT-01、INT-02、INT-04、CODE-01/02/03、SEC-03/05、INT-06 |
| M4 远期 | AGT-03/05/06、INT-03/05、UX-01/02/04、CTX-05、SEC-04 |

## 6. 风险与依赖

- **沙箱**：跨平台差异大，需先定 Linux 范围；降级策略必须可见。
- **多模态/思考块**：取决于 provider 能力，需能力协商而非硬编码。
- **语义索引**：体积与隐私（代码不得发送到未授权的第三方 embedding 服务）。
- **竞品信息时效**：每个里程碑开始前重新核对对标产品的最新能力。
- **文档同步**：每条需求落地须更新 README、`../opentmd-docs` 与 [roadmap.md](../roadmap.md)。

## 7. 维护约定

- 需求落地后在 [requirements.md](requirements.md) 标记完成并在 roadmap 记录落点；新增竞品能力追加到对应产品文件的矩阵。
- 完成某项后同时更新 [claude-code.md](claude-code.md) 的状态列与 [roadmap.md](../roadmap.md)；新增结论需附代码落点，无法验证的只能标注为估计。
