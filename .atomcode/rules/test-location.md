---
description: "测试实体必须放在 tests/，包目录只允许相对符号链接"
paths: ["**/*_test.go", "**/testdata/**", "tests/**"]
---

# 测试文件存放位置（强制）

所有测试实体必须放在仓库根目录的 `tests/` 下，按被测包路径镜像。禁止在
`internal/`、`cmd/` 等包目录创建真实的测试文件或真实 `testdata/`。

## 正确做法

```bash
$EDITOR tests/internal/config/foo_test.go
ln -s ../../tests/internal/config/foo_test.go internal/config/foo_test.go
./scripts/check-test-layout.sh
```

详见 `tests/README.md`、`.cursor/rules/test-location.mdc`。
