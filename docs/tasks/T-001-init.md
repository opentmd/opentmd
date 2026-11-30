# T-001 `/init` 生成项目指令

状态：✅ · 需求：CODE-04 · 优先级：P0

> 实现说明：本期仅实现确定性模板（`internal/project/initdoc.go`、`internal/cli/init.go`、TUI `/init`）；
> 「模型增强」留作后续。`../opentmd-docs/user-guide/commands.md` 所在仓库本机不存在，待同步。

## 目标

新增 `/init` 与 `opentmd init`，扫描仓库并生成 `OPENTMD.md` 草稿（构建/测试命令、目录结构、约定），
对标 Claude Code `/init`。已存在指令文件时不覆盖。

## 现状（代码落点）

- 指令读取：`internal/project/instructions.go`（`OPENTMD.md` > `CLAUDE.md` > `.atomcode.md` > `ATOMCODE.md`，上限 1 MiB）。
- 初始化骨架：`internal/project/layout.go` 的 `project.Ensure`（种子 skills/agents/rules）。
- 栈检测：系统提示中的 detected stack（`internal/agent/prompt.go`）。
- 斜杠命令分发：`internal/tui/slash.go`、`tui.go`；CLI 命令树：`internal/cli`。

## 设计要点

- 两种模式：
  1. **确定性模板**（无需模型）：依据栈检测、`Makefile`/`package.json`/`go.mod`/`scripts/` 生成骨架；
  2. **模型增强**（TUI 内 `/init`）：把扫描摘要作为提示发给 agent，让其读取关键文件后写 `OPENTMD.md`，写入仍走审批。
- 目标文件已存在（任一优先级名称命中）：不写入，提示路径，`--force` 才允许覆盖（仍需审批）。
- 内容含：项目概述、构建/测试/lint 命令（仅写能在仓库内验证到的）、目录结构、编码约定占位。不得写入密钥或绝对路径。
- 输出中文，遵循 `.github/instructions/chinese-ui.instructions.md`。

## 实施步骤

1. `internal/project/initdoc.go`：`Scan(workdir) ScanResult` 与 `Render(ScanResult) string`。
2. `internal/cli`：`opentmd init [--force]`。
3. `internal/tui`：`/init` 命令，注册三处（`slashCommands`、`handleSlash`、`/help`）。
4. 模型增强提示模板，复用 `promptInputs`，不新增权限类别。
5. 更新 `docs` 与 `user-guide/commands.md`。

## 测试

`tests/internal/project/initdoc_test.go`（符号链接到 `internal/project/`）：
- Go/Node/空目录三种夹具的 `Scan` 与 `Render` golden；
- 已存在 `CLAUDE.md` 时拒绝覆盖；`--force` 行为；
- 渲染结果不含家目录绝对路径。

## 文档与变更记录

`README.md` 命令表、`../opentmd-docs/user-guide/commands.md`、`CHANGELOG.md`。

## 验收标准

- 空仓库与已有 `OPENTMD.md` 的仓库行为均符合预期；
- 生成内容中的命令均能在夹具中定位到来源；
- `go test ./...`、布局检查、文档链接检查通过。

## 风险与不做

- 不自动提交；不抓取网络；模型增强失败时回退到确定性模板。
