## 变更内容

<!-- 这个 PR 解决了什么问题？为什么这样实现？ -->

## 影响面

- [ ] 行为 / 命令 / 配置变更（已更新文档）
- [ ] 会话 / SSE / golden 线格式变更（已更新 golden）
- [ ] 权限 / 信任 / plan 模式边界变更
- [ ] 仅文档 / 测试

## 验证

```text
go build ./...
go vet ./...
go test ./...
./scripts/check-test-layout.sh
./scripts/check-docs-links.sh
```

如涉及并发/取消，请补 `go test -race ...`。

## 截图 / 录屏

<!-- TUI / WebUI / VS Code 改动请附；无则删除本节 -->

## Checklist

- [ ] 测试实体位于 `tests/`，包目录只留符号链接
- [ ] 没有提交密钥、token、真实用户数据
- [ ] 新增/修改行为已同步 README 与 docs
- [ ] 提交信息遵循 `feat:` / `fix:` / `docs:` 等前缀
