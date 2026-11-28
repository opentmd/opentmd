---
name: provider-change
description: 修改 LLM Provider / DeepSeek 客户端 / 探测与错误码时使用。覆盖流式看门狗、重试、前缀缓存与 config test。
---

# Provider 变更（provider-change）

用户参数: $ARGUMENTS

## 范围

- `internal/provider` — 工厂与 `config test` 探测分类
- `internal/deepseek` — OpenAI 兼容 HTTP/SSE
- `internal/llm` — 类型、流收集、ProviderError

## 步骤

1. 不发起真实网络；测试用 `httptest` 或固定 SSE 文本。
2. 保持结构化错误：`llm.ProviderError`（码、RetryAfter、中文提示）。
3. 流式防御：首包/空闲超时、SSE 行上限、工具槽上限；不要削弱。
4. 会话亲和头 `x-opentmd-session-id` 与 schema 严格化保持稳定，利于前缀缓存。
5. 测试实体在 `tests/internal/{provider,deepseek,llm}/`。
6. 文档：`../opentmd-docs/architecture/`、`../opentmd-docs/user-guide/configuration.md`。
