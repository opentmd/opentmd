---
mode: agent
description: 只读审查当前改动（bug / 安全 / 约定）
---

请以 reviewer agent 的标准审查当前工作区改动：

1. `git status` / `git diff` / `git diff --staged` 了解范围。
2. 只报告有真实影响的问题，按 Critical → Low。
3. 检查测试布局（实体是否误放在 `internal/`）、权限/hook 边界、文档是否同步。
4. 无高置信度问题时明确说明。
