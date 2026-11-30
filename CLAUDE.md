# OpenTMD-Cli · Claude Code 项目记忆

> 与根目录 `OPENTMD.md` 同源；更完整的工程说明见 `OPENTMD.md` 与
> `.github/copilot-instructions.md`。

## 项目

- OpenTMD-Cli 是单二进制的终端 AI 编码助手，Go 1.22+，模块
  `github.com/opentmd/opentmd-cli`。
- CLI 入口 `cmd/opentmd`（薄 main），命令树在 `internal/cli`；编排在 `internal/agent`；工具在 `internal/tool`。
- TUI、headless `-p`、daemon 三个前端共享同一个 agent loop。
- 文档以中文为主。对外文档在独立仓库 `opentmd-docs`（同级 `../opentmd-docs`）：
  `user-guide/`、`architecture/`、`development/`、`site/`；新增用户可见能力必须同步
  `README.md` 与该仓库对应文档。

## 测试布局（硬性）

- 所有测试实体（`*_test.go`、`testdata/`、`*.golden`）放在 `tests/<包相对路径>/`。
- 包目录只放指向 `tests/` 的相对符号链接，例如
  `internal/agent/budget_test.go -> ../../tests/internal/agent/budget_test.go`。
- 禁止在 `internal/`、`cmd/` 下创建实体测试文件或实体 `testdata/`。
- 改完运行 `./scripts/check-test-layout.sh`。
- 完整规则见 `.claude/rules/test-location.md`、`tests/README.md`。

## 常用命令

```bash
./scripts/build.sh                 # 构建 → bin/opentmd
./scripts/build.sh --test          # 布局检查 + 测试 + 构建
go build ./...
go test ./...
go test ./internal/agent -run TestName -v
```

## 约定

- 包名小写、无下划线；不忽略 `err`；JSON tag 用 `snake_case`。
- 工具 Handler 签名：`func(ctx context.Context, args json.RawMessage) (string, error)`。
- CLI 命令名统一 `opentmd`（不使用 `tmd`）。
- 版本由 `-X main.Version=...` 注入，不要硬编码。
- `docs/atomcode/` 是只读参考，不在其中放 OpenTMD 实现说明。

## Skills / Agents / Rules

见 `.claude/README.md`（与 `.opentmd/`、`.cursor/`、`.atomcode/`、`.github/` 同构）。
常用：`/skills test-layout`、`task` 工具 `agent=reviewer|tester|debugger|security|docs`。
