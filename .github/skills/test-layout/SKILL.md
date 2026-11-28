---
name: test-layout
description: 新增、迁移或修复 Go 测试时使用。强制所有测试实体放在 tests/<包相对路径>/，包目录只保留相对符号链接，并运行布局检查。
---

# 测试布局（opentmd 强制约定）

本仓库的测试实体与源码分离：`*_test.go`、`testdata/`、`*.golden` 全部放在仓库根
`tests/` 下，按被测包路径镜像；`internal/`、`cmd/` 等包目录只保留指向 `tests/` 的
相对符号链接。

## 何时使用

- 新增或修改 `*_test.go`
- 新增或修改 `testdata/`、`*.golden` 等测试固件
- 把测试从包目录迁移到 `tests/`
- 修复 `scripts/check-test-layout.sh` 报警

## 步骤

1. 确认被测包相对路径，例如 `internal/agent`。
2. 在 `tests/internal/agent/` 下创建或编辑实体测试文件。
3. 在包目录创建相对符号链接：

   ```bash
   ln -s ../../tests/internal/agent/foo_test.go internal/agent/foo_test.go
   ```

4. 测试固件同理：实体放 `tests/internal/agent/testdata/`，包目录
   `internal/agent/testdata` 为相对符号链接。
5. 运行 `./scripts/check-test-layout.sh` 与 `go test ./internal/agent`。
6. 更新 golden 后运行 `UPDATE_GOLDEN=1 go test ./internal/daemon`（或对应包），并 review
   `tests/.../testdata/*.golden` 的 diff。

## 红线

- 禁止在 `internal/`、`cmd/` 创建真实 `*_test.go` 或真实 `testdata/`。
- 不要给 `tests/go.mod` 增加依赖；它只用于隔离根模块扫描。
- 不要删除包目录里的符号链接；`go test ./...` 依赖它们。
- 完成后 `find . -name '*_test.go' -type f -not -path './tests/*'` 必须为空。

参见 `tests/README.md`、`../opentmd-docs/development/testing.md`。
