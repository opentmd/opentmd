# Provider 系统

## 概述

Provider 系统位于 `internal/provider/` + `internal/deepseek/` + `internal/llm/`，定义了统一的 LLM 调用接口和 OpenAI 兼容的 HTTP 客户端实现。

## LLM 接口 (`internal/llm/`)

### 类型定义

```go
type Role string

const (
    RoleUser      Role = "user"
    RoleAssistant Role = "assistant"
    RoleSystem    Role = "system"
    RoleTool      Role = "tool"
)

type ToolCall struct {
    ID        string
    Name      string
    Arguments string
}

type ToolDefinition struct {
    Name        string
    Description string
    Parameters  map[string]any
}

type Message struct {
    Role         Role
    Content      string
    ToolCalls    []ToolCall
    ToolCallID   string
}

type ChatRequest struct {
    Model           string
    Messages        []Message
    Tools           []ToolDefinition
    Stream          bool
    ReasoningEffort string // low|medium|high
    SessionID       string // x-opentmd-session-id（前缀缓存亲和）
}

type ChatResponse struct {
    Content   string
    ToolCalls []ToolCall
}

type StreamChunk struct {
    Content string
    Done    bool
    Error   error
}
```

### Provider 接口

```go
type Provider interface {
    Chat(ctx context.Context, req ChatRequest) (<-chan StreamChunk, error)
    Complete(ctx context.Context, req ChatRequest) (*ChatResponse, error)
}
```

- `Chat()` — 流式调用，返回 channel
- `Complete()` — 非流式调用，返回完整响应

### 结构化错误（`llm.ProviderError`）

```go
type ProviderError struct {
    Retryable  bool
    Message    string
    HTTPStatus int
    Code       string
    RetryAfter time.Duration
}
```

固定错误码：`open_timeout`、`stream_first_token_timeout`、`stream_idle_timeout`、`stream_transport_interrupted`、`not_an_event_stream`、`upstream_error_body`、`too_many_tool_slots`、`too_many_stream_deltas`、`auth_failed`、`payment_required`、`wrong_path`、`rate_limited`、`canceled`。

`Error()` 对 401/402/404/429、首包超时、流空闲等给出可操作中文提示；TUI / headless / daemon 共用同一份错误文本。可用 `llm.AsProviderError` / `llm.IsCode` 判断。

### 流式防御上限

`llm.CollectStream` 统一限制：
- 工具调用槽位 ≤ 256（`MaxToolCallSlots`）
- 内容/工具增量总数 ≤ 20000（`MaxStreamDeltas`）
- 超限返回 `ProviderError`，不是 panic

## Provider 工厂 (`internal/provider/`)

根据配置选择对应 Provider，目前所有 Provider 统一使用 `deepseek.Client`（OpenAI 兼容 API）。

```go
func New(cfg *config.Config) (llm.Provider, error) {
    name, pc, err := cfg.ActiveProvider()
    // 统一使用 deepseek.New(baseURL, apiKey)
}
```

## DeepSeek 客户端 (`internal/deepseek/`)

### 特点
- OpenAI 兼容 HTTP 客户端
- 支持流式 (SSE) 和非流式调用
- 支持 Tool Calling (function calling)
- Transport：`ResponseHeaderTimeout=60s`，`IdleConnTimeout=15s`，默认空闲连接复用
- 流式双阶段看门狗：首包 60s、空闲 120s（`SetTimeouts` 可覆盖，测试用短值）

### 关键结构

```go
type Client struct {
    baseURL           string
    apiKey            string
    client            *http.Client
    firstTokenTimeout time.Duration
    idleTimeout       time.Duration
    wireDumpDir       string
}
```

自动拼接 `/v1/chat/completions` 端点。每个请求可携带 `x-opentmd-session-id`（来自 `ChatRequest.SessionID`）提高网关前缀缓存命中率；`SessionID` 不进入 JSON body，保持请求前缀稳定。

### 开流前重试

`Chat` 在**尚未向消费者发出任何数据**时，对可重试错误（429/5xx/传输超时）最多重试 3 次，优先使用 `Retry-After`；一旦开始交付流数据就不再重放，交给 agent 的回合终态处理。

### 流式看门狗与终止判定

- 首包看门狗：超时前没有收到任何 `data:` 行 → `stream_first_token_timeout`，关闭响应体并返回可重试错误
- 空闲看门狗：收到过数据后长时间无新行 → `stream_idle_timeout`
- `finish_reason` 非空或 `[DONE]` 才算正常终止；EOF 但没有终止事件 → `stream_transport_interrupted`
- 整个响应没有 `data:` 行（典型是 HTML/JSON 错误页）→ `not_an_event_stream`，附带前 4 KiB 预览
- SSE 单行上限 16 MiB，避免默认 64 KiB 触发 `token too long`

### 工具 schema 规范化

发送前 `normalizeSchema` 复制并补全：
- 缺 `type` 但有 `properties` → `object`
- 对象补 `properties:{}` 与 `required:[]`
- `enum` 缺 `type` 时按首个值推断

只改线上 payload，不改注册表中的 `ToolDefinition`。

### Wire dump

`OPENTMD_WIRE_DUMP=1` 时，`internal/provider` 给客户端设置 `~/.opentmd/wire-dump/`；每次请求体写入带时间戳的 JSON 文件，用于排查网关兼容问题。

### 请求体

```json
{
  "model": "deepseek-chat",
  "messages": [...],
  "stream": true,
  "tools": [...]  // 可选
}
```

### 流式响应解析

SSE 格式：
```
data: {"choices":[{"delta":{"content":"Hello"},"finish_reason":null}]}
data: [DONE]
```

工具调用通过 `delta.tool_calls` 字段传递。

### 测试辅助

`ParseSSEData()` 函数导出用于单元测试，解析单条 SSE `data:` 行内容。
