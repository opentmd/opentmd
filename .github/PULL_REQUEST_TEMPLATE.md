<!-- 感谢贡献！请先阅读 CONTRIBUTING.md；安全漏洞请走私密报告，不要发公开 PR/issue。 -->

## 关联 issue

Closes #

## 变更类型

- [ ] `feat` 新能力
- [ ] `fix` 缺陷修复
- [ ] `docs` 文档
- [ ] `refactor` 重构（无行为变化）
- [ ] `test` 测试
- [ ] `chore` / `ci` / `build` 维护

## 变更内容

<!-- 解决了什么问题？为什么这样实现？ -->

## 影响面

- [ ] 行为 / 命令 / 配置变更（已同步 README 与 `../opentmd-docs`）
- [ ] 会话 / SSE / golden 线格式变更（已更新 golden 并 review diff）
- [ ] 权限 / 信任 / plan 模式边界变更
- [ ] 破坏性变更（已在下方写明迁移方式）
- [ ] 仅文档 / 测试

### 破坏性变更与迁移

<!-- 无则写“无” -->

## 验证

```text
./scripts/build.sh --vet --test
./scripts/check-test-layout.sh
./scripts/check-docs-links.sh
```

涉及并发 / 取消 / 会话恢复时补跑：

```text
go test -race ./...
```

## 文档

- [ ] `README.md` 已更新（用户可见行为 / 命令 / 参数）
- [ ] `../opentmd-docs` 对应页面已更新（user-guide / architecture / development）
- [ ] 新页面已登记 `../opentmd-docs/site/nav.json`

## 安全

- [ ] 本 PR 不涉及安全边界
- [ ] 涉及权限、凭据、路径解析、网络或执行边界（已说明风险与缓解）

## 截图 / 录屏

<!-- TUI / WebUI / VS Code 改动请附；无则删除本节 -->

## Checklist

- [ ] 测试实体位于 `tests/`，包目录只留符号链接
- [ ] 没有提交密钥、token、真实用户数据或 `~/.opentmd` 内容
- [ ] 提交信息遵循 `feat:` / `fix:` / `docs:` 等前缀
- [ ] 我同意以 [MIT License](LICENSE) 授权本次贡献

<!-- 如使用 AI 辅助生成，请简要说明工具与人工复核范围（可选）。 -->
