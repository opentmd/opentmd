# WebUI（内置浏览器工作台）

`internal/webui/` 提供单页工作台，由 daemon 在 `/` 与 `/webui` 提供；`/webui` 启动 daemon 后用 `/browser` 或直接访问该地址即可。

## 路由

| 路径 | 内容 |
|---|---|
| `GET /`、`GET /webui` | 内嵌 `index.html`（单文件，无构建步骤） |
| 其它路径 | 404 |

响应头：`Content-Type: text/html`、`Cache-Control: no-store`、`X-Frame-Options: DENY`、CSP 仅允许 self 与内联样式/脚本。

## 页面能力

- 聊天：`POST /chat` SSE，逐块渲染 `text`
- 会话：`GET /sessions`、`POST /sessions/new`，显示 session 短 id
- 工具状态：`tool_start` 显示在状态行
- LSP：`lsp_connect` 写入日志行
- 审批：`permission_request` 弹窗，读取 `approval_id`（兼容 `request_id`），回传两者到 `/permission/respond`
- 结束：`done.stop_reason` 非 `complete` 时在状态行显示原因
- 错误：`error.message` 以错误块展示

模型输出一律通过 `textContent` 写入，避免 HTML 注入；审批参数用 `<pre>` 原样展示。

## 安全边界

- daemon 仅监听 `127.0.0.1`
- 页面没有跨域数据通道；CSP 禁止外部脚本/连接
- 审批响应使用一次性 `approval_id`，与 TUI / VS Code 扩展共用同一套关联语义

## 测试

`tests/internal/webui` 校验页面可服务、包含关键契约（`approval_id`、`stop_reason`、`/permission/respond`）；
`tests/internal/daemon/webui_route_test.go` 校验 daemon 的 `/`、`/webui`、`/health` 路由。
