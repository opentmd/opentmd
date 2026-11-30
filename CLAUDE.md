# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

> 与根目录 `OPENTMD.md`、`.github/copilot-instructions.md` 同源；后两者含更多逐模块细节。
> 文档以中文为主。`OPENTMD.md` 是给 OpenTMD 自己用的项目指令，本文件给 Claude Code 用。

## 项目

- OpenTMD-Cli 是单二进制的终端 AI 编码助手，Go 1.22+（`go.mod` toolchain 1.27.4），
  模块 `github.com/opentmd/opentmd-cli`。
- 模块化单体：`cmd/opentmd`（薄 main）→ `internal/cli`（Cobra：root/login/config/daemon/mcp/
  telemetry/upgrade、headless `-p`）→ `internal/agent`（多步编排）→ composable 子包。
- 三个前端共享同一 agent loop：TUI（`internal/tui`）、headless（`Agent.ChatToWriter`）、
  daemon（`internal/daemon`，HTTP/SSE）。统一入口是 `Agent.ChatWithStatus` / `ChatTurn`。
- 用户数据在 `~/.opentmd/`（config.toml、sessions/、memory.md、hooks.json…，由 `config.Ensure()` 创建）；
  项目级配置在 `.opentmd/` 与 `.claude/`。
- 对外文档在独立仓库 `../opentmd-docs`（`user-guide/`、`architecture/`、`development/`、`site/`）；
  本仓库 `docs/` 只放内部资料（`docs/atomcode/` 为只读参考，不写 OpenTMD 实现说明）。

## 常用命令

```bash
./scripts/build.sh                 # 构建 → bin/opentmd（版本读 VERSION）
./scripts/build.sh --vet --test    # vet + 布局/版本门禁 + 测试 + 构建
./scripts/build.sh --race --cover  # 竞态 / 覆盖率
./opentmd                          # 本地启动（run-local.sh：源码更新则自动重建）
go build ./...
go test ./...
go test ./internal/agent -run TestName -v     # 单个测试（测试文件是 tests/ 的符号链接）
UPDATE_GOLDEN=1 go test ./internal/<pkg>      # 更新 golden，review tests/.../*.golden diff
golangci-lint run                  # 配置 .golangci.yml（v2，standard + staticcheck）
./scripts/check-test-layout.sh     # 禁止包目录内实体测试
./scripts/check-version.sh         # VERSION ↔ CHANGELOG 门禁
./scripts/check-docs-links.sh      # docs/ 内部链接可达
./scripts/release.sh bump patch    # 抬版本并归档 CHANGELOG
```

- 单元测试不得联网；session 测试使用临时目录。
- 构建镜像默认开启（`scripts/mirror-env.sh`），需要时 `USE_CN_MIRROR=0`。
- VS Code 扩展：`./scripts/build.sh --vscode`（`extensions/vscode-opentmd/`）。

## 架构（跨文件才能看清的部分）

**回合流程**：`UserPromptSubmit` hook → 加载 session → `buildSystemPrompt`（`prompt.go` 的片段顺序：
base → 工作目录 → mode → language → 技术栈 → 项目指令 → rules → specs → skills → agents → memory）→ provider 流式输出 →
拿到 tool call 时：`PreToolUse` hook → 权限检查 → 执行 → `PostToolUse`（fire-and-forget）→ 循环。
**hooks 与 permission 在 `tool.Runtime.Execute`（`internal/tool/runtime.go`）里，不在 agent loop 里。**

- `internal/agent/runLoop`（`agent.go`）反复调用直到模型不再要工具；步数受 `budget.go` 的 `stepBudget`
  约束（`agent.max_iterations`、被截断后按编辑文件数 +3、硬上限 100、`OPENTMD_TURN_MAX_ROUNDS` 覆盖）。
- `loop_guard.go` 拦截重复相同工具调用；新增「改写状态」的工具要加进 `stateChangingTools`，否则守卫窗口不重置。
- Provider：`internal/provider`（factory：OpenAI 兼容 / Ollama）→ `internal/deepseek`（HTTP/SSE 客户端，
  含重试与流式看门狗）；接口与类型在 `internal/llm`。错误码/重试改动见 skill `provider-change`。
- Session：追加式 `<id>.events` 事件日志 + 原子 `<id>.index` 提交点（`internal/session/eventlog.go`）；
  旧 JSON 自动迁移。daemon 的 SSE/session 线格式有 golden 契约，改动见 skill `daemon-contract`。
- 工具：`internal/tool/registry.go` 注册；主工具在 `runtime.go`，次级工具在 `extra.go`（`registerExtraTools`）；
  代码图谱工具仅在 graph 可用时注册。Handler 签名 `func(ctx context.Context, args json.RawMessage) (string, error)`。
- 代码图谱：`internal/graph` 用 `go/parser` 建符号/调用/import 索引，缓存 `.opentmd/graph.gob`；
  `Graph` 结构变更必须 bump `cacheVersion`。边按名字匹配、无类型解析。
- 资产加载与优先级（skills / agents / rules）：先 `~/.opentmd/<type>`，再从文件系统根到工作目录依次读
  `<dir>/.claude/`、`<dir>/.opentmd/`、`<dir>/.atomcode/`（legacy），同名后者覆盖前者。
  项目指令取首个匹配：`OPENTMD.md` > `CLAUDE.md` > `.atomcode.md`（大小写不敏感，单文件上限 1 MiB）。
- 权限（`internal/permission`）：`AutoApprove`（读/搜）→ `RequireApproval`（写、bash、mcp…）→
  `RequireApprovalAlways`（越界写、敏感路径、`rm -rf`/`sudo`/`git push --force`、凭据+网络组合，见 `exfil.go`）；
  会话授权 `A` 不能越过 Always；`-y` 自动全部允许并隐含 `--trust`。`deny` 优先于 `allow`。
- Hooks（`internal/hook`）事件：`PreToolUse` `PostToolUse` `UserPromptSubmit` `SessionStart` `Stop`
  `SubagentStop` `PreCompact` `Notification`；位置 `~/.opentmd/hooks.json`、`<proj>/.hooks.json`、`<proj>/.opentmd/hooks.json`。

## 改动的跨文件落点

- **新增 agent 工具**：`internal/tool` 注册 → 权限分类（`internal/permission`）→ `agent/prompt.go`
  的 `baseSystemPrompt` 工具列表 → 视需要加进 `loop_guard.go` 的 `stateChangingTools` → 文档。见 skill `add-tool`。
- **新增 TUI 斜杠命令**：主命令改三处——`slash.go` 的 `slashCommands`、`tui.go` 的 `handleSlash`
  与 `/help` 文案；次级命令放 `commands_extra.go` 并由 `handleExtraSlash` 分发（返回 `tea.Cmd` 发 `noticeMsg`）；
  再同步 `../opentmd-docs/user-guide/commands.md`。见 skill `add-slash-command`。
- **权限 / hooks / plan 模式**：改 `internal/permission`、`internal/hook`、`internal/tool/runtime.go` 的
  `planModeBlockedTool`（plan 模式屏蔽写工具、`schedule_*`、`bash`/`run_shell`；MCP 工具仅在标记为只读且非破坏性时放行，见 `planBlocked`）需同时改，
  并同步 `../opentmd-docs/architecture/permission.md`、`hooks.md`。见 skill `permission-hooks`。
- **图谱布局**：改 `internal/graph` 的 `Graph` 就 bump `cacheVersion`。
- **项目种子文件**：`internal/project/layout.go` 生成的 `.opentmd/` 内容必须与仓库内已提交的 `.opentmd/` 一致。
- **用户可见能力**：同步 `README.md`（工具表 / TUI 命令表 / CLI 参数须与代码一致）与 `../opentmd-docs` 对应文档。

## 测试布局（硬性）

- 所有测试实体（`*_test.go`、`testdata/`、`*.golden`）放在 `tests/<包相对路径>/`；包目录只放指向
  `tests/` 的相对符号链接，例如 `internal/agent/budget_test.go -> ../../tests/internal/agent/budget_test.go`。
- 禁止在 `internal/`、`cmd/` 下创建实体测试文件或实体 `testdata/`。
- 新增测试：先把实体写进 `tests/...`，再 `ln -s`；完成后运行 `./scripts/check-test-layout.sh`。
- `tests/go.mod` 是嵌套空模块，只为阻止根 `go test ./...` 把 `tests/` 当第二棵包树。
- 详见 `.claude/rules/test-location.md`、`tests/README.md`。

## 约定

- 包名小写、无下划线；不忽略 `err`，用 `fmt.Errorf("...: %w", err)` 包装；JSON/TOML tag 用 `snake_case`。
- CLI 命令名统一 `opentmd`（不使用 `tmd`）。
- 产品版本 SSOT 是根 `VERSION`；运行时用 `internal/version`，由 `-X main.Version=...` 注入，禁止硬编码。
  通道 `stable`/`beta`/`nightly`；变更写 `CHANGELOG.md`。
- 安全基线：API Key/token/私钥不入库；`deny` 优先；不默认 auto-approve；不削弱 plan mode、
  审批认领、`web_fetch` SSRF 防护或 hook 超时；遥测默认关闭、序列化前脱敏；日志与 `OPENTMD_WIRE_DUMP`
  可能含敏感内容，文档需提醒。
- 用户可见文案用中文（见 `.claude/rules/chinese-ui.md`）。

## Skills / Agents / Rules

见 `.claude/README.md`（与 `.opentmd/`、`.cursor/`、`.atomcode/`、`.github/` 同构维护）。
常用 skill：`test-layout`、`add-tool`、`add-slash-command`、`provider-change`、`daemon-contract`、
`docs-sync`、`permission-hooks`、`release-build`。
只读/专项 agent：`reviewer`、`tester`、`debugger`、`security`、`docs`。
