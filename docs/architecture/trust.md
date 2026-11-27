# 工作区信任（Trust）

`internal/trust` 在 Agent 获得工作区读写/执行权限之前要求用户确认一次。它解决的是
「自动加载的代码是否可信」而不是「单次工具调用是否批准」——两者互相独立：
信任工作区**不会**跳过 `internal/permission` 的审批与 plan 模式。

## 状态存储

```
~/.opentmd/trusted-workspaces.json
```

```json
{ "workspaces": ["/home/me/project"] }
```

- 路径先 `filepath.Abs` + `Clean`，按绝对路径比较
- 文件用互斥锁保护读改写（`fileMu`）
- 损坏时解析失败并在启动时明确报错，不会静默当作已信任

## 触发方式

| 场景 | 行为 |
|---|---|
| TUI 首次进入目录 | 弹出信任框：`a` 信任 / `q` 退出 |
| Headless `-p` | 非 TTY 且未信任 → 报错并提示 `--trust` |
| `--trust` | 直接写入信任并继续 |
| `-y / --dangerously-skip-permissions` | 隐含 `--trust` |
| `OPENTMD_SKIP_TRUST=1` | 跳过检查（不再写入信任库） |

`trust.EnsureTerminal` 只负责交互式确认；`trust.Resolve` 返回
`(trusted, needPrompt, error)`，宿主据此决定是否继续。

## 与权限的关系

```
检测到工作区
  → trust：是否允许 Agent 在这个目录运行
  → permission：每个工具调用是否 AutoApprove / RequireApproval
  → plan mode：是否允许写工具与 MCP
```

三者为叠加关系，任何一层拒绝都不会被其它层绕过。拒绝信任的错误为
`workspace trust declined`，退出码 1。

## 实现

- `internal/trust/trust.go` — Resolve / Trust / Options / 信任库
- `internal/tui/trust.go` — TUI 信任模态框
- `cmd/opentmd/main.go` — `trustOptions()`：`--trust` / `-y` / `OPENTMD_SKIP_TRUST`
