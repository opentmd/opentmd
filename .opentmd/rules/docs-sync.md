---
description: "用户可见改动必须同步文档"
---

- 新增或修改用户可见功能（命令、快捷键、配置项、环境变量、工具）时，同步更新 `README.md`、`docs/user-guide/`、`docs/architecture/` 中对应文档（文档使用中文）。
- 修改权限规则、Hook 事件或 plan 模式拦截列表时，同时更新 `docs/architecture/permission.md` / `hooks.md`。
- 新增工具时更新 `internal/agent/prompt.go` 中 `baseSystemPrompt` 的工具列表。
