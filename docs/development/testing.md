# 测试指南

## 快速开始

```bash
# 全部测试
go test ./...

# 推荐：一次跑完 vet + 测试 + 构建
./scripts/build.sh --vet --test

# 带竞态检测与覆盖率
./scripts/build.sh --test --race --cover
go tool cover -html=coverage.out
```

| 命令 | 说明 |
|------|------|
| `go test ./...` | 全部包 |
| `go test ./internal/agent/` | 单个包 |
| `go test -run TestBudget ./internal/agent/` | 单个用例（正则匹配） |
| `go test -v ./internal/session/` | 详细输出 |
| `go test -count=1 ./...` | 禁用缓存（脚本默认加） |
| `go test -race ./...` | 竞态检测（并发相关改动必跑） |
| `go test -cover ./...` | 覆盖率摘要 |
| `go test -coverprofile=coverage.out ./...` | 生成覆盖率文件 |

## 测试文件布局

所有测试实体（`*_test.go` 与 `testdata/`）集中在 `tests/`，按源码相对路径镜像，例如：

```
tests/internal/agent/budget_test.go
tests/internal/tui/screen_test.go
tests/internal/daemon/testdata/chat_sse.golden
```

包目录内保留相对符号链接（如 `internal/agent/budget_test.go` → `../../tests/internal/agent/budget_test.go`），
这样 `go test ./internal/agent` 仍按 Go 同包白盒规则编译，golden 相对路径 `testdata/...` 仍可用。
`tests/go.mod` 是独立嵌套模块，根目录 `go test ./...` 不会把 `tests/` 当成第二套包树执行。

新增测试时：把文件写在 `tests/<包路径>/`（含 `testdata/`），再在对应包目录创建指向它的相对符号链接。
**禁止**在包目录直接创建实体测试文件。提交前 / CI 会跑：

```bash
./scripts/check-test-layout.sh   # 测试实体布局
./scripts/check-docs-links.sh    # 文档相对链接 + 站点导航完整性
```

`./scripts/build.sh --test` 会依次跑上面两个门禁再执行 `go test`；CI 的 `Test` job 同样包含两步。

Cursor 规则：`.cursor/rules/test-location.mdc`（alwaysApply）。

## 测试现状

仓库目前有 **84 个 `_test.go`**（分布在 `tests/internal/` 的 39 个包目录），覆盖所有核心包。按层次分组：

| 层次 | 包 | 测试重点 |
|------|----|----------|
| 回合内核 | `agent` | 步数预算、循环守卫、steer、子 Agent 隔离、工具执行、提示词片段、`describe_self` |
| Provider | `deepseek` / `llm` / `provider` | SSE 解析、结构化错误与重试、流式看门狗、端点探测分类 |
| 工具系统 | `tool` | 补丁应用、大输出外存、JSON 修复与类型强制、并发执行、中间件链、plan 模式限制、MCP 注册 |
| 会话 | `session` | 创建/消息、事件日志追加与撕裂尾行修复、回退（rewind） |
| 上下文治理 | `compaction` / `memory` | 摘要合并与 sacred floor、三层记忆读写 |
| 扩展体系 | `skill` / `agentdef` / `rules` / `plugin` / `spec` / `migrate` / `schedule` / `worktree` / `hook` | frontmatter 解析、目录预算、资产导入、定时触发、Hooks CC 协议 |
| 代码理解 | `graph` / `semantic` / `lsp` | 索引与失效、符号提取、JSON-RPC 帧、粘性失败、gopls 集成 |
| 环境与安全 | `permission` / `trust` / `quality` / `config` / `project` / `bookmark` / `filehistory` / `frontmatter` | 路径感知规则、allow/deny、信任标记、配置矩阵、项目指令发现 |
| TUI | `tui` | 斜杠命令分发、剪贴板、历史、markdown 渲染、屏幕/鼠标模式、符号降级 |
| 服务与分发 | `daemon` / `mcp` / `upgrade` / `updater` / `web` / `webui` / `i18n` / `telemetry` | HTTP 路由、SSE、MCP 生命周期、升级清单与校验、SSRF 防护、内嵌工作台、zh/en 文案穷尽检查、遥测脱敏与上传语义 |

`go test ./...` 末尾的 `[no test files]` 属于纯胶水包（`cmd/opentmd`、`internal/cliname`、
`internal/pathutil`、`internal/pricing`、`internal/setup`、`internal/grep`、`internal/glob`、
`internal/diagnostics`、`internal/fileio` 等），不代表缺失覆盖。

`internal/grep` / `internal/glob` 也不是独立测试对象：它们的逻辑经 `internal/tool`
的 `grep` / `glob` / `ast_grep` 工具测试（`tests/internal/tool/`）间接覆盖。

> **缺口**：`internal/dap`（DAP 客户端，连接/帧编解码/请求关联）目前**没有任何测试**，
> 且尚未被任何包导入。补齐时在 `tests/internal/dap/` 用 `net.Pipe` + `dap.Frame` 构造
> 字节流即可，无需外部调试器。详见 [DAP 架构](../architecture/dap.md)。

## 会自我跳过的测试

下列测试依赖外部程序，环境不具备时 `t.Skip` 跳过（**不是失败**）：

| 测试 | 依赖 | 跳过条件 |
|------|------|----------|
| `tests/internal/worktree/worktree_test.go` | `git` | `git` 不在 PATH |
| `tests/internal/tool/patch_test.go` | `git` | `git` 不在 PATH |
| `tests/internal/lsp/manager_integration_test.go` | `gopls` | `gopls` 不在 PATH |
| `tests/internal/mcp/mcp_test.go` | POSIX `sh` | `runtime.GOOS == "windows"` |
| `tests/internal/tui/clipboard_test.go` | 剪贴板后端 | `CI` 非空且本地无可用后端 |

要在本地覆盖这些分支，先安装对应工具再跑：

```bash
go install golang.org/x/tools/gopls@latest
go test ./internal/lsp/ ./internal/worktree/
```

## 测试约定

1. **不发起真实网络请求**。Provider 相关测试全部回放 `httptest` 服务器或固定 SSE 文本。
2. **不污染真实数据目录**。涉及 `~/.opentmd` 的测试用 `t.TempDir()` + 环境变量/参数注入临时路径。
3. **不依赖执行顺序**。测试之间无共享状态，`go test -shuffle=on` 应始终通过。
4. **只读外部系统**。`git`、文件系统相关测试在临时目录内操作，不触碰工作区真实仓库。
5. **表驱动优先**。解析类逻辑（frontmatter、SSE、TOML、符号提取）使用表驱动用例。
6. 标准库 `testing` 足够；使用 `t.Setenv` 而非 `os.Setenv`，保证自动清理。

## 新增测试

实体文件放在 `tests/`，包目录只放符号链接：

```bash
# 例如给 config 包加测试
$EDITOR tests/internal/config/load_defaults_test.go
ln -s ../../tests/internal/config/load_defaults_test.go internal/config/load_defaults_test.go
```

```go
// tests/internal/config/load_defaults_test.go
package config_test          // 断言导出行为时，测试包与被测包分离

import (
    "testing"

    "github.com/opentmd/opentmd-cli/internal/config"
)

func TestLoadDefaults(t *testing.T) {
    t.Setenv("HOME", t.TempDir())   // 隔离真实的 ~/.opentmd
    t.Setenv("DEEPSEEK_API_KEY", "")

    cfg, err := config.Load()
    if err != nil {
        t.Fatalf("Load: %v", err)
    }
    if cfg.Default.Provider != config.DefaultProvider {
        t.Fatalf("provider = %q, want %q", cfg.Default.Provider, config.DefaultProvider)
    }
}
```

> 数据目录由 `os.UserHomeDir()` 决定（`~/.opentmd`），因此**用 `t.Setenv("HOME", t.TempDir())` 隔离**，
> 而不是 `OPENTMD_DATA_DIR`（该变量仅 `uninstall.sh` 使用）。

提交前请确认：

```bash
go build ./... && go vet ./... && go test ./...
```

## Golden 契约测试

跨端解码依赖的线格式用 golden 文件固定：

| 文件 | 固定内容 |
|---|---|
| `tests/internal/daemon/testdata/chat_sse.golden` | `POST /chat` 的 `session → text → done` 事件顺序与字段 |
| `tests/internal/daemon/testdata/chat_sse_error.golden` | provider 失败时的 `session → error → done(provider_error)` |
| `tests/internal/session/testdata/session_events.golden` | `<id>.events` 的 header / message / rename / replace 行格式 |
| `tests/internal/session/testdata/session_index.golden` | `<id>.index` 的版本、计数、next_seq 字段 |

时间戳、session id 在比较前归一化，其余字段逐字节比较。修改线格式时：

```bash
UPDATE_GOLDEN=1 go test ./internal/daemon ./internal/session
git diff -- '*testdata/*.golden'   # 确认变更是有意的
```

另有源码契约测试：`tests/internal/daemon/contract_test.go` 用 `go/parser` 只解析 import，
禁止 `internal/daemon` 直接导入 `internal/provider` / `internal/deepseek`，前端只能依赖
稳定的 HTTP/SSE 表面。

`internal/i18n` 的测试会遍历全部 `MsgID`，要求 zh/en 都存在且文本不同；
新增 CLI 文案时同步补两条翻译，否则 `go test ./internal/i18n` 失败。

## CI

`.github/workflows/ci.yml` 在 push / PR 到 `main` 时执行：

| Job | 内容 |
|-----|------|
| `test` | Go 版本矩阵（1.22 / 1.23）：`go mod tidy` → `go build -v ./...` → `./scripts/check-test-layout.sh` → `go test -v -count=1 ./...` |
| `lint` | `golangci-lint` |

`release.yml` 负责打标签后的交叉编译与发布（见 [发布指南](release.md)），`pages.yml` 构建本文档站点。

> 合并前请保证本地 `go build ./... && go vet ./... && go test ./...` 全部通过，
> 避免 CI 因 `go mod tidy` 产生 diff 或 lint 规则失败。

## 相关文档

- [构建指南](build.md) — `build.sh` 的测试相关参数
- [脚本参考](scripts.md) — 脚本一览与通用环境变量
- [项目结构](project-structure.md) — 包职责划分
