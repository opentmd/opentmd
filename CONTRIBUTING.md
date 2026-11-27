# Contributing to OpenTMD

感谢参与！OpenTMD 是 MIT 许可的开源项目，欢迎 issue、文档修正、Provider 适配、工具与前端改进。

## 开发环境

- Go **1.22+**（`toolchain go1.24.3`）
- Node.js **18+**（仅文档站与 VS Code 扩展）
- git、bash；可选 `gopls`、`rg`、语言服务器用于集成测试

```bash
git clone https://github.com/opentmd/opentmd-cli.git
cd opentmd-cli
go build ./...
go test ./...
```

## 目录与边界

- `cmd/opentmd`：CLI / TUI 入口；`internal/*`：库；`extensions/`、`docs/site`：前端与文档
- **测试实体必须放在 `tests/`**，包目录只保留相对符号链接：

```bash
$EDITOR tests/internal/config/foo_test.go
ln -s ../../tests/internal/config/foo_test.go internal/config/foo_test.go
./scripts/check-test-layout.sh
```

- 前端只通过 Agent API / HTTP+SSE 驱动；`internal/daemon` 禁止导入 `provider` / `deepseek`
- 新功能必须同步文档：`README.md`、`docs/user-guide/`、`docs/architecture/`、`docs/development/`

## 提交前检查

```bash
gofmt -w $(git diff --name-only -- '*.go')
go vet ./...
./scripts/build.sh --vet --test
./scripts/check-docs-links.sh
```

涉及并发/取消的改动请额外运行：

```bash
go test -race ./internal/agent ./internal/tool ./internal/session
```

## 代码约定

- 包名小写、无下划线；错误必须处理并用 `%w` 包装
- JSON/TOML tag 使用 `snake_case`
- 工具 Handler：`func(ctx context.Context, args json.RawMessage) (string, error)`
- 工具失败以 `error: …` 结果回传模型，不 panic
- 新斜杠命令需同步 `slashCommands`、`handleSlash`/`handleExtraSlash`、`/help` 与命令文档
- 修改 SSE / session 线格式前先更新 golden 并 review diff

## Pull Request

1. 从 `master` 开分支，保持改动聚焦
2. 标题使用 `feat:` / `fix:` / `docs:` / `refactor:` / `test:` / `chore:`
3. 描述包含：问题、方案、影响面、验证命令；UI/TUI 改动附截图或终端录屏
4. 不要提交密钥、真实用户数据或 `~/.opentmd` 内容
5. 维护者会检查测试、文档、兼容性与安全边界

## License

提交即表示你同意以 [MIT License](LICENSE) 授权你的贡献。
