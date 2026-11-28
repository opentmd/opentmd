# AtomCode 项目记忆（opentmd）

- 测试实体一律放 `tests/<包相对路径>/`，`internal/`、`cmd/` 下只允许相对符号链接。
- 自检命令：`./scripts/build.sh --test`（先跑布局检查，再测试与构建）。
- 布局检查：`./scripts/check-test-layout.sh`；`find . -name '*_test.go' -type f -not -path './tests/*'` 必须为空。
- golden 更新：`UPDATE_GOLDEN=1 go test ./internal/<pkg>`，随后 review `tests/.../testdata/*.golden`。
- 版本由 `-X main.Version=...` 注入，不要写死。
- `docs/atomcode/` 是只读参考，不要在里面写 OpenTMD 实现说明。
- 新增用户可见能力要同步 `README.md`、`../opentmd-docs/user-guide/`、`../opentmd-docs/architecture/`、`../opentmd-docs/development/`。
