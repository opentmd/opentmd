# MCP 协议集成

MCP (Model Context Protocol) 允许 OpenTMD 通过 stdio 连接外部工具服务器。

## 配置

```json
{
  "mcpServers": {
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/path/to/project"],
      "disabled": false
    }
  }
}
```

加载路径：
- `~/.opentmd/mcp.json` — 全局
- `<project>/.opentmd/mcp.json` / `.mcp.json` — 项目级

## 工具命名

MCP 工具以 `mcp__<server>__<tool>` 格式注册：

```
mcp__filesystem__read_file
mcp__filesystem__write_file
mcp__github__create_issue
```

OpenAI 兼容接口只接受 `^[a-zA-Z0-9_-]{1,64}$`。超长或含非法字符的名称会清洗为：

```
mcp__<sanitized-base>__<sha256(len:server:len:tool)[:32]>
```

`ToolInfo` 保留原始 server/tool 名用于实际调用，清洗只影响模型可见的工具名；同一输入的键稳定，不同工具不会碰撞。

## annotations 与 plan 模式

`tools/list` 的 `annotations.readOnlyHint` / `destructiveHint` 会保存在 `ToolInfo`：

- `readOnlyHint=true && destructiveHint!=true`：plan 模式可用、无需审批、可与其他只读工具并行
- 其余 MCP 工具：plan 模式阻止，执行前需审批
- 缺失 annotations 视为不可读，保守处理

## CLI

```bash
opentmd mcp add myserver --command npx --args @modelcontextprotocol/server-filesystem,/path
opentmd mcp list
opentmd mcp show myserver
```

## 工具注册与热重载

`Runtime.registerMCPTools(reg)` 以**可逆方式**挂载 MCP 工具集：

1. 先校验新工具名是否与已存在的非 MCP 工具冲突（服务槽冲突即报错，且不改变当前已挂载的工具）；
2. 校验通过后先卸载上一次挂载的全部 `mcp__*` 工具，再挂载新集合；
3. 工具闭包捕获本次的 `mcp.Registry`，重载后不会把旧 handler 指向新连接；
4. `/mcp reload` 或 daemon `POST /mcp/reload` 走同一条路径；配置中删除的 server 会随之消失。

`mcp.Registry.Definitions()` 按工具名排序，保证系统提示词中的工具顺序稳定。

## 超时与取消

- `Connect` 对每个 server 的 `initialize + tools/list` 设 15s 上限，避免启动被挂起的 MCP 进程卡死
- `Registry.Execute` 的单次调用默认 60s 上限；调用方已有 deadline 时沿用
- stdio 读取 `Scan` 放进协程，`ctx.Done()` 先到则关闭客户端并杀掉进程，返回 `context.DeadlineExceeded` / `Canceled`；同一客户端取消后不复用

## 实现

- `internal/mcp/mcp.go` — MCP 连接管理
- `internal/mcp/client_stdio.go` — stdio 传输客户端
- `internal/mcp/status.go` — 状态报告
- `internal/tool/runtime.go` — MCP 工具挂载 / 可逆重载
