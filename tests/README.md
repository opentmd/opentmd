# tests

**强制约定**：所有测试相关实体文件必须放在本目录，按源码相对路径镜像。包目录（`internal/`、`cmd/` 等）禁止存放真实测试文件，只允许相对符号链接。

```
tests/internal/agent/budget_test.go
tests/internal/daemon/testdata/chat_sse.golden
```

对应包目录：

```
internal/agent/budget_test.go -> ../../tests/internal/agent/budget_test.go
internal/daemon/testdata      -> ../../tests/internal/daemon/testdata
```

这样 `go test ./internal/agent` 仍按 Go 同包白盒规则编译，golden 相对路径 `testdata/...` 仍可用。

本目录含独立 `go.mod`，根目录执行 `go test ./...` 时不会把这里当成第二个模块树来跑。

## 新增测试

```bash
$EDITOR tests/internal/config/foo_test.go
ln -s ../../tests/internal/config/foo_test.go internal/config/foo_test.go
./scripts/check-test-layout.sh
go test ./internal/config/ -run TestFoo
```

## 校验与日常命令

```bash
./scripts/check-test-layout.sh          # CI / build.sh --test 也会跑
go test ./...
go test ./internal/agent/ -run TestStepBudget
UPDATE_GOLDEN=1 go test ./internal/daemon/ -run Golden
```

规则文件：`.cursor/rules/test-location.mdc`（alwaysApply）。
