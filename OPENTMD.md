# OpenTMD-Cli 项目指令

> 本文件为项目级 AI 协作约定，进入工作区后自动注入 system prompt（与 Claude 的 `CLAUDE.md` 相同机制）。
> 文件名支持大小写变体（如 `opentmd.md`）；可选，不存在时跳过。

## 技术栈

- **语言**: Go 1.22+
- **CLI 框架**: [Cobra](https://github.com/spf13/cobra)
- **TUI 框架**: [Bubble Tea](https://github.com/charmbracelet/bubbletea) + [Lip Gloss](https://github.com/charmbracelet/lipgloss)
- **配置格式**: TOML (via [go-toml/v2](https://github.com/pelletier/go-toml))
- **语义分析**: [go-tree-sitter](https://github.com/smacker/go-tree-sitter)
- **分发**: GitHub Release（curl）+ npm（`@opentmd/cli`）
- **构建**: `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.Version=..."`

## 目录结构

```
cmd/opentmd/           — 薄入口（仅调用 internal/cli）
internal/cli/          — Cobra 命令树（root/login/config/daemon/mcp/telemetry/upgrade）
internal/              — 内部包（包目录内 *_test.go / testdata 仅为指向 tests/ 的符号链接）
tests/                 — 全部测试实体（*_test.go、testdata、*.golden；镜像 internal/ 路径）
packages/npm/          — npm 分发（@opentmd/cli）
extensions/            — VS Code 扩展
docker/                — Docker 部署
scripts/               — install / build / deploy / uninstall
docs/                  — 内部资料（PRD/roadmap/atomcode）；对外文档在 ../opentmd-docs
```

## 测试文件强制约定

- **所有**测试实体必须放在 `tests/`（按被测包路径镜像），禁止在 `internal/`、`cmd/` 等包目录新建真实 `*_test.go` / `testdata`。
- 包目录只保留相对符号链接，例如 `internal/agent/budget_test.go` → `../../tests/internal/agent/budget_test.go`。
- 新增测试后运行 `./scripts/check-test-layout.sh`；CI 与 `./scripts/build.sh --test` 会强制检查。
- 改动本仓库 `docs/` 后运行 `./scripts/check-docs-links.sh`：校验内部文档相对链接可达。
- 对外文档（`user-guide`/`architecture`/`development`/`site`）在独立仓库 `opentmd-docs`，
  在那边运行它自己的 `scripts/check-docs-links.sh`（含 `site/nav.json` 完整性检查）。
- 详见 `tests/README.md`、`.cursor/rules/test-location.mdc`。

## AI 协作资产（skills / agents / rules）

同构维护于：`.opentmd/`、`.claude/`、`.cursor/`、`.atomcode/`、`.github/`。

| 类型 | 内容 |
|------|------|
| Skills | `test-layout`、`add-tool`、`add-slash-command`、`provider-change`、`daemon-contract`、`docs-sync`、`permission-hooks`、`release-build` |
| Agents | `reviewer`、`tester`、`debugger`、`security`、`docs` |
| Rules | `test-location`、`go-conventions`、`security`、`docs-required`、`chinese-ui` |

索引见各目录 `README.md`；Copilot 另有 `.github/instructions/` 与 `.github/prompts/`。

## 安装与分发

```bash
# curl 一键安装（Linux / macOS）
curl -fsSL .../scripts/install.sh | bash

# npm 全局安装（全平台）
npm install -g @opentmd/cli

# 本地开发
./scripts/build.sh
./opentmd --help
```

发布与版本策略见 [版本管理](https://github.com/opentmd/opentmd-docs/blob/main/development/versioning.md)、
[发布指南](https://github.com/opentmd/opentmd-docs/blob/main/development/release.md)。

## 构建与测试

```bash
./scripts/build.sh              # 构建 → bin/opentmd（版本读 VERSION）
./scripts/build.sh --test       # 布局/版本门禁 + 测试 + 构建
./scripts/build.sh --release    # 交叉编译（须与 VERSION 一致）
./scripts/release.sh bump patch # 抬版本并归档 CHANGELOG
./scripts/check-version.sh      # VERSION ↔ CHANGELOG 门禁
./scripts/check-test-layout.sh  # 确认无包目录实体测试文件
./scripts/check-docs-links.sh   # 确认本仓库内部文档链接可达
go test ./...
```

## 版本管理（企业级）

- SSOT：`VERSION`；运行时：`internal/version`（禁止硬编码产品版本）
- 变更记录：`CHANGELOG.md`（Keep a Changelog）
- 通道：`stable` / `beta` / `nightly`（`opentmd upgrade --channel`）
- Tag：`v$(cat VERSION)`，CI 校验 tag == VERSION

## 测试文件布局（强制）

所有测试实体必须集中放在 `tests/`，按源码相对路径镜像：

```
tests/internal/agent/budget_test.go
tests/internal/daemon/testdata/chat_sse.golden
```

- **新增测试**：先把实体文件写入 `tests/<包相对路径>/`，再在对应包目录创建相对符号链接：
  ```bash
  ln -s ../../tests/internal/agent/budget_test.go internal/agent/budget_test.go
  ```
- 包目录内**禁止**新增实体 `*_test.go` 或实体 `testdata/`；只允许指向 `tests/` 的相对符号链接。
- `tests/go.mod` 是独立嵌套模块，只用于避免根目录 `go test ./...` 把 `tests/` 当作第二棵包树；不要在这里维护第二套依赖。
- golden 更新：`UPDATE_GOLDEN=1 go test ./internal/<pkg>`，然后 review `tests/.../testdata/*.golden` 的 diff。
- 迁移/新增后自检：
  ```bash
  find . -name '*_test.go' -type f -not -path './tests/*'   # 必须为空
  go test ./...
  ```

## 文档维护

新增功能需同步更新：

- `README.md` — 用户可见能力概览（工具表、TUI 命令表、CLI 参数须与代码一致）
- `../opentmd-docs/user-guide/` — 安装、使用、命令、配置
- `../opentmd-docs/architecture/` — 架构设计
- `../opentmd-docs/development/` — 构建与发布
- `../opentmd-docs/site/` — 文档站点导航与构建（`nav.json`）

`opentmd-docs` 是独立的对外文档仓库（在线站点 www.opentmd.com）；本仓库 `docs/`
只保留内部资料。

## 代码规范

- 包名小写、无下划线
- 错误处理优先（不忽略 err）
- 工具 Handler 签名: `func(ctx context.Context, args json.RawMessage) (string, error)`
- 使用 `json:"snake_case"` 标签
- CLI 命令统一为 `opentmd`（不使用 `tmd` 短名）
