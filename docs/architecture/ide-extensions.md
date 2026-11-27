# IDE 扩展（VS Code）

`extensions/vscode-opentmd/` 是 daemon 的轻量前端，只通过 HTTP/SSE 与宿主通信，不导入 Go provider 内部。

## 依赖的 daemon 接口

| 接口 | 用途 |
|---|---|
| `GET /health` | 启动探测 |
| `POST /chat` | 聊天 SSE |
| `POST /sessions/new` | 新会话 |
| `GET /config` | provider/model 摘要 |
| `GET/POST /lsp/status`、`/lsp/reload` | LSP 面板 |
| `GET/POST /mcp/status`、`/mcp/reload` | MCP 面板 |
| `POST /permission/respond` | 审批答复 |

## SSE 事件

| 事件 | 扩展处理 |
|---|---|
| `session` | 记录 session id |
| `text` | 追加到聊天视图 |
| `tool_start` | 状态行 |
| `lsp_connect` | LSP 日志 |
| `permission_request` | 弹 modal；读取 `approval_id`（兼容 `request_id`），回传 `approval_id` + `request_id` |
| `error` | 错误状态 |
| `done` | 读取 `stop_reason`：`complete` 清空状态，其余显示结束原因 |

审批关联语义与 `docs/architecture/daemon.md` / `permission.md` 一致：服务端只认领一次，过期/重复响应返回 404。

## LSP 面板

`GET /lsp/status` 的 `servers[].unavailable` 会显示为 `unavailable`（红色错误图标），提示执行 `OpenTMD: Reload LSP`。

## 构建

```bash
cd extensions/vscode-opentmd
npm run compile     # tsc -p . → out/
```

`out/` 随源码提交；修改 `src/*.ts` 后必须重新编译，避免发布产物与源码不一致。

## 契约测试

daemon 侧的 SSE 线格式由 `tests/internal/daemon/testdata/chat_sse*.golden` 固定；
扩展的解码改动应先对照这些 golden，再更新 `daemonClient.ts`。
