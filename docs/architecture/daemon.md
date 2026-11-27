# Daemon 服务

OpenTMD 支持以 HTTP SSE Daemon 模式运行，用于远程调用和 IDE 集成。

## 启动

```bash
opentmd daemon --port 13456 -C ./my-project
```

## API 端点

| 端点 | 方法 | 说明 |
|------|------|------|
| `/`、`/webui` | GET | 内嵌浏览器工作台（SSE 聊天 + 审批弹窗） |
| `/health` | GET | `{"status":"ok","version":"<build>"}` |
| `/chat` | POST | SSE 聊天：`{"message","session_id?","work_dir?"}` |
| `/sessions` | GET | 列出历史会话 |
| `/sessions/new` | POST | 创建新会话 |
| `/config` | GET | 当前配置摘要 |
| `/config/reload` | POST | 重载 config.toml |
| `/lsp/status` | GET | LSP 状态（JSON） |
| `/lsp/reload` | POST | 重启 LSP 客户端 |
| `/mcp/status` | GET | MCP 服务器状态 |
| `/mcp/reload` | POST | 重连 MCP 服务器 |
| `/permission/respond` | POST | 响应审批请求（`approval_id`，兼容 `request_id`） |
| `/chat/permission` | POST | 同上（别名） |

## SSE 事件

| 事件 | 说明 |
|------|------|
| `session` | 会话 ID |
| `text` | 文本块 |
| `tool_start` | 工具开始执行 |
| `lsp_connect` | LSP 连接状态 |
| `permission_request` | 审批请求（`approval_id` / `request_id` / `call_id` / tool / args / reason）；同一 ID 只接受一次响应 |
| `done` | `{status:"ok", session_id, stop_reason}`；`stop_reason` 为 complete / max_iterations / canceled / provider_error / blocked / session_error |
| `error` | `{message}`；Provider 错误为可读的结构化文本 |

审批响应：

```json
POST /permission/respond
{"approval_id":"<id>","decision":"allow_once|allow_session|deny"}
```

- `approval_id` 必填（兼容 `request_id`），服务端**只认领一次**；重复、过期、未知 ID 返回 404
- `done` 在 `error` 之后仍会发送，客户端应同时看 `stop_reason`
- SSE 线格式由 `tests/internal/daemon/testdata/chat_sse*.golden` 固定
- 同一 session 的 `/chat` 不应并发：Agent 的回合状态（steer、文件历史、审批通道）按单回合设计，前端应自行排队

## Docker 部署

```bash
# 构建
go build -o docker/opentmd ./cmd/opentmd/
docker build -t opentmd-daemon -f docker/Dockerfile-daemon docker/

# 运行
docker run -d --name opentmd-daemon \
  -p 13456:13456 \
  -v ~/.opentmd:/root/.opentmd \
  -v $(pwd):/workspace \
  opentmd-daemon

# 验证
curl http://localhost:13456/health
```

详情见 [Docker 部署文档](https://github.com/opentmd/opentmd-cli/blob/master/docker/README.md)（源码仓库）。



## 线格式契约

`POST /chat` 的事件顺序与字段由 `tests/internal/daemon/testdata/*.golden` 固定：
正常流为 `session → text → done`，Provider 失败为 `session → error → done(provider_error)`。
修改事件字段时运行 `UPDATE_GOLDEN=1 go test ./internal/daemon` 并 review diff。

## 相关链接

- [IDE 扩展契约](ide-extensions.md) — VS Code 扩展如何使用 `/chat` SSE 与审批端点
- [WebUI](webui.md) — daemon 内嵌的浏览器工作台
