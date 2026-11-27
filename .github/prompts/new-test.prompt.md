---
mode: agent
description: 按 tests/ 布局新增 Go 测试（实体在 tests/，包目录只放符号链接）
---

为 ${input:package} 新增测试 ${input:testName}。

必须遵守仓库的测试布局：

1. 先在 `tests/<包相对路径>/` 下创建或补充实体测试文件。
2. 再在包目录创建相对符号链接（注意 `../` 层数）。
3. 不要在包目录创建实体 `*_test.go` 或真实 `testdata/`。
4. 完成后运行 `./scripts/check-test-layout.sh` 与 `go test ./${input:package}`。
5. 说明新增/修改了哪些文件并贴出测试结果。
