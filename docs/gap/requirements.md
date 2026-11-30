# 需求清单

> 返回 [总览](README.md)

优先级：**P0** 影响可用性/安全，必须先做；**P1** 明显差距，下一阶段；**P2** 增强；**P3** 远期/视需求。
带 ✅ 的 ID 已落地（M1 全部完成；M2 已完成 CTX-02、CTX-03（`@url` 未做），见 [tasks](../tasks/README.md)；SEC-01 仅 Linux，CODE-04 仅模板模式）。
每条需求需遵守仓库约定：代码 + 测试（放 `tests/`）+ 文档同步；涉及权限变更须同步 permission/hooks 文档与 plan 模式清单。

## 安全与治理

| ID | 需求 | 优先级 | 验收标准 |
|---|---|---|---|
| SEC-01 ✅ | **OS 级沙箱**：`bash`/`run_shell` 可选在受限环境运行（Linux 优先 bubblewrap/landlock，macOS seatbelt），限制写入到工作区与临时目录，可选断网 | P0 | 配置 `[sandbox] enabled`；沙箱内写工作区外失败；沙箱不可用时给出明确降级提示而非静默放行；有单测（不依赖网络） |
| SEC-02 ✅ | **bash 凭据外泄闸**：识别命令中读取 `~/.ssh`、`.env`、`$TOKEN` 等并外发（`curl`、`nc`）的组合，强制审批 | P1 | 命中用例强制 `RequireApprovalAlways`；会话授权不可绕过 |
| SEC-03 | **企业托管策略**：系统级 `managed-settings`（如 `/etc/opentmd/`）可强制 deny 规则、禁用 `-y`、锁定 provider/MCP 白名单，优先级高于用户配置 | P1 | 托管配置不可被用户/项目配置覆盖；`/status` 显示策略来源 |
| SEC-04 | **审计与 OTel**：可选导出工具调用/审批的结构化日志（OTLP 或 NDJSON），默认关，脱敏 | P2 | 沿用现有 telemetry 的脱敏与默认关闭约束 |
| SEC-05 | MCP 服务白名单与项目级 `.mcp.json` 首次使用确认 | P1 | 未确认的项目 MCP 不启动，需用户批准 |

## Agent 与多 agent

| ID | 需求 | 优先级 | 验收标准 |
|---|---|---|---|
| AGT-01 | **可写子 agent**：`task` 支持 `tools` 声明写工具，写操作仍走父级审批；可选 `isolation: worktree` | P1 | 子 agent 写入需审批；worktree 隔离下不影响主工作区；结果回传摘要 |
| AGT-02 | **并行子 agent**：同一回合内多个 `task` 并发，有并发上限与统一取消 | P1 | 并发上限可配；`/cancel-all` 终止全部 |
| AGT-03 | **Team 角色与通信**：team 定义（角色、工具、模型）、子 agent 向父级汇报（对标 AtomCode `team`/`tell_parent`） | P2 | 定义文件可加载；通信走事件日志，可回放 |
| AGT-04 | **多模态输入**：图片/截图作为用户消息附件（TUI 粘贴、`@file.png`、headless 参数），provider 不支持时明确报错 | P1 | `/paste` 支持图片；能力协商按 provider；有大小上限 |
| AGT-05 | **Notebook 编辑**（`.ipynb` 读/改单元格） | P3 | 保持 JSON 结构与输出，不破坏元数据 |
| AGT-06 | **推理/思考块**：统一各 provider 的 reasoning 流展示与 token 计量，支持预算 | P2 | `/think` 预算生效；展示可折叠 |

## 代码理解

| ID | 需求 | 优先级 | 验收标准 |
|---|---|---|---|
| CODE-01 | **代码库语义索引**：可选本地 embedding 索引与 `semantic_search` 工具，增量更新，默认关闭 | P2 | 索引落 `.opentmd/`，可忽略；离线可用；规模上限与耗时有指标 |
| CODE-02 | **代码图多语言化**：基于 tree-sitter（已有 `semantic`）扩展 TS/Python/Java 的符号与调用边；缓解名称级冲突 | P2 | 至少 TS 与 Python 通过 golden 测试；`cacheVersion` 升级 |
| CODE-03 | **DAP 接线**：注册 `debug` 工具，需审批、plan 下禁用 | P2 | 见 roadmap；补 user-guide |
| CODE-04 ✅ | **`/init`**：扫描仓库生成 `OPENTMD.md` 草稿，不覆盖已有文件 | P0 | 已存在时仅提示；生成内容含构建/测试命令与目录结构 |

## 上下文与会话

| ID | 需求 | 优先级 | 验收标准 |
|---|---|---|---|
| CTX-01 | **文件级检查点**：每轮自动快照被改文件，支持按检查点预览 diff 与回滚（含仅回滚文件/仅回滚对话） | P1 | 在 `/rewind` 基础上增加选项；非 git 仓库同样可用 |
| CTX-02 ✅ | **自定义斜杠命令**：`.opentmd/commands/*.md`（含参数与前置 frontmatter），与 Claude Code 命令目录兼容 | P1 | `/import` 可迁移 `.claude/commands`；出现在 `/help` |
| CTX-03 ✅ | **`@` 引用**：`@file`、`@dir`、`@url` 内联展开并受权限与大小限制 | P1 | 路径补全；越权路径需审批 |
| CTX-04 ✅ | **自动压缩阈值与提示**：接近窗口时自动 `/compact` 并提示，可配置 | P1 | 阈值可配；失败不丢消息 |
| CTX-05 | **输出风格与状态栏**：可配置输出风格（简洁/解释型）与状态栏脚本 | P3 | 配置项文档化 |

## 扩展生态

| ID | 需求 | 优先级 | 验收标准 |
|---|---|---|---|
| EXT-01 | **插件 marketplace**：`/plugin install <name>@<source>`，支持 git/URL 源、版本锁定、签名或哈希校验 | P2 | 安装前展示权限与来源；可卸载；校验失败拒绝 |
| EXT-02 | **MCP OAuth 与远程 HTTP 传输**：授权码+PKCE、令牌安全存储与刷新 | P1 | 令牌不落明文日志；过期自动刷新 |
| EXT-03 ✅ | **Hooks 事件补全**：`Stop`、`SubagentStop`、`PreCompact`、`Notification` 等，对齐 CC 协议 | P1 | 新增事件同步 hooks 文档；超时保护不变 |
| EXT-04 | **SDK**：Go 包公开 agent 嵌入 API，并提供结构化输出（`--output-format json\|stream-json`） | P1 | headless 可输出 JSON 事件流；有契约 golden | ✅（CLI）

## 集成与分发

| ID | 需求 | 优先级 | 验收标准 |
|---|---|---|---|
| INT-01 | **GitHub Actions**：官方 action 与示例工作流（PR 评审、Issue 修复），基于 headless | P1 | 最小权限 token；示例可运行 |
| INT-02 | **ACP 支持**：`opentmd acp` 作为 Agent Client Protocol 服务端，可被 Zed/JetBrains 等调用（对标 AtomCode） | P2 | 初始化、会话、权限请求、取消流程通过协议测试 |
| INT-03 | **JetBrains / Neovim**：优先经 ACP 覆盖，不单独维护原生插件 | P3 | 依赖 INT-02 |
| INT-04 | **GitHub 平台工具**：只读的 issue/PR 查询与评论（经 `gh` 或 REST），写操作需审批 | P2 | 权限分级；plan 模式仅只读 |
| INT-05 | **后台/远程 agent**：daemon 上排队运行长任务，状态可查询，完成后通知 | P3 | 任务持久化；断线可恢复 |
| INT-06 | **VS Code 扩展补齐**：内联 diff 接受/拒绝、选中代码引用、检查点入口 | P2 | 与 daemon 契约一致 |

## 体验与质量

| ID | 需求 | 优先级 | 验收标准 |
|---|---|---|---|
| UX-01 | TUI 细节：vim 键位、多行输入、图片粘贴、可配置快捷键 | P2 | 键位表写入 `/keys` |
| UX-02 | `/quality waive`（roadmap 待办） | P2 | 豁免需理由并留痕 |
| UX-03 | **评测基线**：提供可复现的 agent 评测集（任务集 + 通过率 + 成本），回归对比 | P1 | CI 可离线运行 mock provider 的子集；真实模型评测为手动 |
| UX-04 | 成本与用量：按 provider 单价展示会话/项目累计成本，预算上限 | P2 | 复用 `internal/pricing`；超限暂停并询问 |
