# 本地开发脚本（不入库）

此目录存放维护者本机用的辅助脚本（例如个人 AI 客户端启动器、同步工具）。
内容默认被 `.gitignore` 忽略，**请勿把含 bypass / 密钥 / 私有路径的脚本提交进仓库**。

可在本机自行放置，例如：

- `claude.sh` / `codex.sh` — 个人 CLI 启动包装
- `git_sync.sh` — 本地一键同步（公开仓库请改用正常 PR 流程）

## 单元测试与测试报告（`ut.sh`）

```bash
./scripts/dev/ut.sh                  # 布局检查 + go vet + go test -count=1 ./...
./scripts/dev/ut.sh -c               # 附带覆盖率（coverage/index.html）
./scripts/dev/ut.sh --race           # 竞态检测
./scripts/dev/ut.sh -r TestName ./internal/agent
./scripts/dev/ut.sh --report         # 生成测试报告到 test-report/
./scripts/dev/ut.sh --report out/ut  # 自定义报告目录
```

`--report` 产物（目录已被 `.gitignore` 忽略）：

| 文件 | 说明 |
|---|---|
| `summary.md` | 结论、包/用例统计、总覆盖率、失败详情（含编译错误）、分包结果、最慢 10 个用例 |
| `junit.xml` | JUnit XML，可直接被 GitLab/Jenkins/GitHub 测试面板解析 |
| `coverage.html` / `coverage.out` | 语句覆盖率（atomic 模式） |
| `test.json` | 原始 `go test -json` 事件流 |

测试失败时仍会生成完整报告，脚本以 `go test` 的退出码结束。报告生成器为
`scripts/dev/testreport/main.go`（`//go:build ignore`，不参与 `./...`）。
