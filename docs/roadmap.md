# OpenTMD-Cli 内部路线图与任务清单

> `docs/` 下唯一的任务与进度清单。原 `tasks/ai-dev-backlog.md` 已并入本文件；
> `tasks/Task01.md`、`tasks/Task02.md` 已移除（前者是立项提示，后者由对外安装指南覆盖）。
>
> 对标 Claude Code 的差距评估见 [gap/](gap/README.md)。
>
> 依据 [AtomCode 源码解读](atomcode/README.md) 与 AtomCode 源码做的差距分析。每个任务要求：
> 代码 + 测试 + 文档同步（README / `../opentmd-docs` / `.github/copilot-instructions.md`），
> `go build ./... && go test ./...` 通过后才算完成。

状态：✅ 已完成 · 🚧 进行中 · ⬜ 待办

## 已完成

| 任务 | 说明 | 落点 |
|---|---|---|
| ✅ 权限路径感知 | 工作区外读写分级、敏感路径、危险命令扩展 | `internal/permission` |
| ✅ JSON 修复 | 单遍扫描修复模型输出的坏 JSON | `internal/tool/jsonrepair.go` |
| ✅ 动态步数预算 | 基础轮数 + 每个被编辑文件加轮，硬上限 | `internal/agent/budget.go` |
| ✅ `/diff` `/review` `/goal` `/loop` | 改动查看、审查、目标/循环自治 | `internal/tui/autonomy.go` |
| ✅ 代码图 | `find_references` `trace_chain` `blast_radius`，编辑后惰性刷新 | `internal/graph` |
| ✅ 快捷命令 | `/tools` `/todo` `/stop` `/output`，别名 `/new` `/usage` `/q` | `internal/tui` |
| ✅ Ctrl+C 修复 | 最高优先级处理，双击必退出 | `internal/tui/keys.go` |
| ✅ 回合终态 `StopReason` / `TurnResult` | headless/daemon/TUI 共用显式终态，daemon `done` 事件携带 `stop_reason` | `internal/agent/turn.go` |
| ✅ 只读工具并行执行 | 同一 assistant 消息内全部为并行安全且无需审批时并发执行，结果按调用顺序回填 | `internal/agent/tool_exec.go`、`internal/tool/registry.go` |
| ✅ 运行中 steer | TUI 忙碌时输入会并入当前回合的下一轮 | `internal/agent/steer.go`、`internal/tui/keys.go` |
| ✅ MCP 可逆注册 | 重载时卸载已消失 server 的工具；槽冲突报错且保留旧工具集；工具定义稳定排序 | `internal/tool/runtime.go`、`internal/mcp/mcp.go` |
| ✅ 工具中间件链 | plan → repair/coerce → hooks → 审批 → handler → post；`Runtime.Use` 可追加 | `internal/tool/middleware.go` |
| ✅ 压缩 sacred floor | 第一条真实用户消息固定保留；保留窗口对齐到完整 user turn；净收益校验 | `internal/compaction/compaction.go` |
| ✅ 本机记忆层 | `.opentmd/local/memory.md`，首次写入生成 `.gitignore`，注入顺序 Local → Project → Global | `internal/memory/store.go` |
| ✅ Provider 结构化错误 | `llm.ProviderError` 错误码/RetryAfter/中文提示；429 可重试、401/404 不重试 | `internal/llm/errors.go`、`internal/deepseek` |
| ✅ 流式防御与看门狗 | 首包 60s / 空闲 120s；SSE 16MiB；工具槽 256、增量 2 万；无终止事件/非 SSE 报错 | `internal/deepseek/deepseek.go`、`internal/llm/stream.go` |
| ✅ Provider 前缀稳定与诊断 | 会话亲和头 `x-opentmd-session-id`；schema 严格化；`OPENTMD_WIRE_DUMP=1` | `internal/deepseek`、`internal/provider/factory.go` |
| ✅ 审批关联与一次性认领 | `approval_id`/`call_id`；TUI 忽略过期答案；daemon 首次响应即认领，重复/过期 404；`/chat/permission` 别名 | `internal/permission`、`internal/tui`、`internal/daemon` |
| ✅ MCP 名称清洗与 annotations | 超长/非法名清洗 + sha256 后缀；readOnlyHint 工具 plan 模式可用、免审批、可并行 | `internal/mcp`、`internal/tool/runtime.go` |
| ✅ MCP 超时与取消 | 连接 15s、单次调用 60s；ctx 取消杀进程，不自动重试 | `internal/mcp/mcp.go` |
| ✅ Skills 目录预算 | 8000 字节、名称优先、来源优先级、描述按余量分配；超预算 `/skills` 提示；frontmatter 名称校验与 user-invocable | `internal/skill/skill.go` |
| ✅ Hooks CC 协议 | stdin JSON、permissionDecision/updatedInput/additionalContext、exit 2、ask、matcher `|` 与 glob、事件名归一化 | `internal/hook/hook.go` |
| ✅ 代码图解析与失效 | 同文件/同包/同顶层距离评分 + 确定性平分；文件数/字节上限；mtime+size 指纹自动重建 | `internal/graph/graph.go` |
| ✅ LSP 防御与粘性失败 | 16 MiB 帧上限、拒绝 applyEdit（-32601）、进程退出快速失败、按扩展名粘性不可用 | `internal/lsp` |
| ✅ 提示词片段登记 | `PromptFragment` 按 `(Priority, Name)` 稳定排序；`RegisterPromptFragment` 可插拔；预览与请求同源 | `internal/agent/prompt.go`、`prompt_registry.go` |
| ✅ `describe_self` | 只读工具返回模型/模式、工具、Skills、MCP、Rules/Agents、记忆与 session 路径 | `internal/agent/self.go` |
| ✅ Provider 环境变量与探测 | 环境变量 key 仅入内存不回写；`config test` 分类 Reachable/KeyRejected/ModelMissing/WrongPath/RateLimited | `internal/config/config.go`、`internal/provider/probe.go` |
| ✅ 可选遥测 | 默认关闭、DO_NOT_TRACK 优先、序列化前脱敏、NDJSON 队列、2xx/400/401/429/5xx 上传语义、CLI status/dump/clear/upload | `internal/telemetry`、`internal/cli/telemetry.go` |
| ✅ Golden 契约测试 | daemon SSE（正常/Provider 错误）与 session events/index 线格式 golden；daemon 禁止导入 provider 内部 | `tests/internal/daemon/testdata`、`tests/internal/session/testdata`、`tests/internal/daemon/contract_test.go` |
| ✅ 零依赖 i18n | `MsgID` + zh/en 穷尽译表；`OPENTMD_LANG`/`LC_ALL`/`LANG` 决议；接入 `config test` 与 telemetry CLI | `internal/i18n` |
| ✅ IDE 扩展对齐 | VS Code 使用 `approval_id`/`call_id` 审批、`done.stop_reason`、LSP `unavailable`；契约文档与 golden 对齐 | `extensions/vscode-opentmd`、`opentmd-docs/architecture/ide-extensions.md` |
| ✅ 测试实体集中到 `tests/` | 81 个 `_test.go` 与 testdata 全部迁移为 `tests/` 实体 + 包内相对符号链接；CI/build 增加 layout 门禁 | `tests/`、`scripts/check-test-layout.sh` |
| ✅ 文档与代码一致性回归门禁 | 新增 `check-docs-links.sh`：相对链接可达 + `opentmd-docs/site/nav.json` 无漏登记；修正 README 工具表（补 `ast_grep` `pwsh` `list_skills` `open_file`）、tools.md 工具表与权限分级速查、usage/commands 斜杠命令补全（`/select` `/tools` `/todo` `/stop` `/quality` `/hooks` `/output` `/findings` `/recall` `/architecture` 等）、`/team` 并行实现写入 agent.md（原文档误记「未实现」）、i18n/telemetry 进入站点导航、daemon `/chat/permission` 端点与安装脚本 `OPENTMD_RELEASE_BASE/WEB` | `scripts/check-docs-links.sh`、`opentmd-docs/user-guide/`、`opentmd-docs/architecture/`、`opentmd-docs/site/nav.json` |
| ✅ 企业级文档站点 | 产品落地页、文档首页 hero、侧边栏/TOC/面包屑/上下页、编辑本页、搜索（权重+高亮+键盘）、主题切换、移动端抽屉、代码复制、社媒卡/OG/JSON-LD、sitemap/robots/404/security.txt、golden 式产物校验、CI docs/vscode job；`CNAME` 单域名修正 | `opentmd-docs/site/`、`.github/workflows/`、`CONTRIBUTING.md`、`SECURITY.md`、`CODE_OF_CONDUCT.md`、`SUPPORT.md` |

## P1 — 近期（小而确定）

| 任务 | AtomCode 参考 | 验收 |
|---|---|---|
| ✅ 权限 allow/deny 规则 | `docs/atomcode/capabilities.md` 审批闸 | `[permissions]` `allow`/`deny`，deny 优先；`internal/permission/rules.go` |
| ✅ `repeat_stop_rounds` 可配置 | `20-coding-runtime.md` | `agent.repeat_stop_rounds`；`internal/agent/loop_guard.go` |
| ✅ `/context` | `context-window-budget` | `internal/agent/context.go`；chars/4 估算，按模型名推测窗口 |
| ✅ `/effort` `/think` | `providers.md` 推理强度 | 会话内切换推理强度并传给 provider |
| ✅ `/hooks` | `31-tui-modules-and-commands.md` | `internal/hook` `Summary()`；`/agents` 不做（本项目无独立 agent 定义机制） |
| ✅ `/rename` `/fork` | `session.md` | 会话改名、从当前点分叉 |

## P2 — 中期（需设计）

| 任务 | 说明 |
|---|---|
| ✅ `/quality` | `internal/quality`：检查命令 + 结果证据，`/quality status` 查看上次；`waive` 未做 |
| ✅ `/rewind` | 回退最近 n 轮（文件 + 对话）；`session.RewindTurns` + `filehistory.UndoTurnsFrom` + TUI `/rewind [n]` |
| ✅ 后台任务 `bash_start/poll/kill` | `internal/shell/jobs.go`、`internal/tool/jobtools.go` |
| ✅ subagent（`task` 工具） | `internal/agent/subagent.go`：只读、隔离上下文、单层；并行多 Agent 使用下方 `/team` |
| ✅ schema 约束的字符串化字段修复 | `internal/tool/coerce.go`：字符串化的数组/对象/数字/布尔按 schema 还原 |
| ✅ `apply_patch` / `git_status` / `fetch_output` | `internal/tool/patch.go`、`artifact.go`；大输出外存；`change_dir` 不做（已有 `/cd`） |
| ✅ `/team` 多 Agent 并行 | `internal/agent/commands.go` `RunTeam` 复用 `runIsolated`；`/team [@agent,...] <prompt>` |
| ✅ `/mode` 四模式 | `internal/agent/commands.go`：plan / ask / edits / auto，`promptInputs.Mode` 注入系统提示 |
| ✅ `/toolbox` 工具开关 | `internal/tool/registry.go`：`SetToolEnabled` 支持通配符，`Definitions()` / `Execute()` 均生效 |
| ✅ `/spec` 固定文档 | `internal/spec`：`.opentmd/specs`、`~/.opentmd/specs`，注入系统提示（≤128 KiB） |
| ✅ `/plugin` 插件包 | `internal/plugin`：`plugin.json` 声明 skills / agents / rules，参与三个加载器 |
| ✅ `/import` 资产迁移 | `internal/migrate`：CLAUDE.md、`.claude`/`.cursor`/`.codex`/`.atomcode`、`.mcp.json` |
| ✅ `/schedule` 定时任务 | `internal/schedule`：`~/.opentmd/schedule.json`，TUI tick 轮询到期发送 |
| ✅ `/worktree` 并行分支 | `internal/worktree`：list / add / remove / prune |
| ✅ `/webui` `/browser` | TUI 内启动 daemon，`/browser` 调系统浏览器 |
| ✅ `/proxy` `/openrouter` `/upgrade` `/logout` | `[network] proxy`（启动时导出环境变量）、OpenRouter 预设、自升级、清除 Key |
| ✅ `/showinject` `/raw` `/read` `/view` `/paste` `/transcript` | 诊断与导出类命令，`agent.SystemPromptPreview` |
| ✅ `/followup` `/cancel-all` `/guide` `/welcome` `/onboarding` | 后续指令队列、一键取消、上手引导与环境检查 |
| ✅ `/language` `/theme` `/whoami` `/patch` `/errors` | `[tui] language`、主题持久化、身份摘要、按文件 diff、工具详情开关 |

## P3 — 远期

| 任务 | 说明 |
|---|---|
| ✅ 事件日志式会话存储 | `<id>.events` 追加日志 + `<id>.index` 原子提交；压缩/回退写 `replace` 事件；旧 JSON 惰性迁移；撕裂尾行修复 |
| ✅ WebUI / `/app` 浏览器工作台 | `/webui` 在 TUI 内启动 daemon 并内嵌单页工作台（SSE 聊天、`approval_id` 审批弹窗、`stop_reason`、LSP 行）；`/browser` 打开 | `internal/webui`、`internal/daemon` |
| ✅ 遥测（可选、默认关） | `internal/telemetry`：默认关、`DO_NOT_TRACK` 优先、序列化前脱敏、NDJSON 队列与上传语义；`opentmd telemetry status/enable/disable/dump/clear/upload` |
| ⬜ DAP 调试接线 | `internal/dap` 已实现帧编解码与请求/事件关联，但**未注册 `debug` 工具、无导入方**（仅有 `client_test.go` 的回环单测）；接线需同时归类权限（需审批、plan 下禁用）并补 `opentmd-docs/architecture/dap.md` 之外的 user-guide 说明 |
| ⬜ `/quality waive` | 目前只有 `internal/quality` 的检查与证据展示，规则豁免（`waive`）未做 |
| ⬜ `/team` 之外的子 Agent 组合 | 子 Agent 单层、只读；「team 定义 + 角色分工」未做 |

## 协作约定

- 一次只推进一个任务；完成后把状态改为 ✅ 并写明落点。
- 任务边界以「可独立验收」为准，不跨任务顺手重构。
- `docs/atomcode/` 是只读参考，不在其中放 OpenTMD 的实现说明。
