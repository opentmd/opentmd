# Provider 与模型

> 模型适配器是**一行**（`llm` 缝），不是核心的一部分。换 provider 是 patch 一行配置，不是改 Rust。本文讲清适配器有哪些、配置长什么样、模型怎么选、推理强度怎么落。

## 1. 缝与适配器

`llm` 缝的 face 是 `dyn LlmProvider`（见 [kernel.md](kernel.md) §5）。适配器实现放在 `crates/atomcode-capabilities/src/provider/`：

| 文件 | 内容 |
|---|---|
| `openai_compat.rs` | `OpenAiCompatProvider`（`:323`）：OpenAI 兼容协议，覆盖 GLM / DeepSeek / 大部分自建网关 |
| `anthropic.rs` | `AnthropicProvider`（`:134`）：Anthropic Messages |
| `ollama.rs` | `OllamaProvider`（`:120`）：Ollama 原生 `/api/chat` |
| `responses.rs` | `ResponsesProvider`（`:48`）：OpenAI Responses 形态 |
| `retry.rs` | `RetryPolicy`（`:102`）：重试策略 |
| `reasoning.rs` | 推理内容的历史回放策略（`reasoning_history` 的 auto/exclude/include） |
| `sign.rs` / `atomgit_sign.rs` | 请求签名（AtomGit 网关） |
| `watchdog.rs` / `latency.rs` | 流式活跃度与延迟诊断 |
| `probe.rs` / `discovery.rs` / `discovery_catalog.rs` | 端点探测与模型发现 |
| `request_size.rs` / `input_profile.rs` | 请求体积估算与输入画像（估算影响压缩时机） |
| `content_marker.rs` | 流式内容标记处理 |
| `auto_proxy.rs` | 代理自动应用 |
| `bench.rs` | 基准 |

构造入口在 coding 层：`provider_factory.rs:218` 起按 `cfg.provider_type` 分派到具体适配器。`ProviderBuildError` 分三类：`Adapter`、`Authentication`、`SourceBuildGatewayUnsupported`（开源构建没有网关签名能力时明确报错，而不是静默降级）。

`ProviderAuthenticator` trait（`provider_factory.rs:45-56`）是宿主缝：给定 `base_url` 与 runtime 自己的 `dirs`，返回可选的 `RequestSigner`。`None` 表示用配置里的静态 API key。这样鉴权与凭据访问留在宿主，不进 coding 层。

## 2. 配置形状

`ProviderConfig`（`crates/atomcode-config/src/config/provider.rs:4`）关键字段：

| 字段 | 作用 |
|---|---|
| `type` | 协议族（`deepseek` / `openai-compatible` / `anthropic` / `ollama` …） |
| `api_key` | 凭据；`api_key_is_resolved` 标记这一份投影已经把凭据与账号对上了 |
| `model` | 线上模型名 |
| `base_url` | 端点 |
| `system_prompt` | 该 provider 的 persona 覆盖 |
| `supports_vision` | 显式图片能力覆盖；`None` 用模型名自动判断 |
| `user_agent` | 覆盖 UA（上游封禁通用 UA 时用） |
| `headers` | 额外请求头 |
| `context_window` | 上下文窗口（默认见 `default_context_window`） |
| `max_tokens` | 单次最大输出；不设则 `context_window / 4` |
| `thinking_type` / `thinking_keep` | Kimi K2.x 的 `thinking.type` / `thinking.keep` |
| `reasoning_history` | 历史 `reasoning_content` 是否回放：`include` / `exclude` / 不设走内置启发式 |
| `reasoning_effort` | 默认推理强度值；`auto` 表示用 API 默认 |
| `reasoning_effort_levels` | 该端点可切换的档位（`low`/`medium`/`high`/`xhigh`/`max` 的子集） |
| `alias` / `alias_en` | CodingPlan 网关 `models-v3` 广告的显示别名（中/英） |

三条容易踩的语义：

1. **`reasoning_effort = "auto"` 不声明支持**。只有配置了具体值、或声明了可切换档位，前端才会显示推理强度菜单（`provider.rs:59-73`）。
2. **`reasoning_history` 的 `include`/`exclude` 是给不同模型保命的**：Kimi K2 thinking 与 DeepSeek V4 thinking 要求回放，DeepSeek V3 R1 要求不回放。不设时按模型名/base_url 启发式判断——这是"新 provider 怪癖不用改代码"的逃生口。
3. **`context_window` / `max_tokens` 影响压缩时机**：估算偏大就溢出重试，偏小就过早压缩。

## 3. 账号与模型档案

配置层把"加/改/删 provider 账号与模型档案"的决定集中在一处：`provider_book.rs`（`crates/atomcode-config/src/provider_book.rs:1-18`）。它的注释把职责说得很清楚：

- `provider_edit.rs` 知道怎么把 key 写进文件；
- `provider_book.rs` 知道**手势意味着哪些 key**：新账号拿到什么 id、列表里选一个 offer 在加模型那一刻变成账号、不改协议就不能把 `deepseek` 改写成 `openai-compatible`、删账号要连带删它的模型、默认项指向已删除对象时要清理掉。

终端 `/provider` 面板与网页模型设置**都问这里**，所以两边不会对"加一个模型"该怎么改文件产生分歧；两者都通过**打补丁文档**来写，人的注释、顺序、手写键都保留。

拒绝用 `BookError` 表达，措辞由各前端自己的文案表决定——终端一行、HTTP 一个状态码加消息。

相关模块：

| 模块 | 作用 |
|---|---|
| `provider_preset.rs` | 预设（含 `AuthKind`） |
| `provider_headers.rs` | 额外请求头的序列化形态 |
| `mode_models.rs`（config + coding 各一份） | 每个执行模式绑定的模型 |
| `capabilities/src/model_cards.rs` | 离线模型评价目录（`data/model-cards.json`），只读、不拥有路由 |
| `capabilities/src/provider/discovery*.rs` | 端点模型发现 |

`model_cards.rs` 的三态值得注意：`available`（有公开评价）、`no_public_data`（明确没有公开数据）、`unverified`（未知）。**没有评价不等于不可用**，两种状态都不阻止使用，也不声称模型不存在。

## 4. 模型切换发生在哪

| 动作 | 实现 | 是否重建能力图 |
|---|---|---|
| `/model` 换模型 | `DriverCommand::ReloadProvider` → `CodingRuntimeControl::ReassembleProvider`（`runtime.rs:2327`） | **否**，重用同一份 `CodingParts`，保留 allow-always 授权与 hook 状态 |
| 改配置并重装配 | `DriverCommand::ReprepareConfig`（`runtime.rs:2335`） | 是 |
| 停用 provider | `DriverCommand::DeactivateProvider` | provider 槽标记不可用，原因码上报 |
| 启动时选 provider | `provider_factory` 按配置构造 | — |

能力图（parts）持有 provider 槽 `ProviderSlots`（`runtime.rs:1433-1436` 注释），所以换模型是"改槽里的值"而不是"重建整棵树"。这也是为什么授权在换模型后仍然有效——授权属于 parts，不属于某一次 provider 构造。

`model` 行自己会向 `describe_self` 描述 `/model` 的能力（谁实现这件事谁负责说，见 [development.md](development.md)）。

## 5. 推理强度

`ReasoningEffort`（`crates/atomcode-kernel/src/provider.rs:79-89`）：

```rust
enum ReasoningEffort { Low, Medium, High, XHigh, Max }
```

- `XHigh` 是给 AtomGit Qwen 这类端点的（标准档与上限之间）；
- `Max` 是给 DeepSeek V4 这类端点的（超出 OpenAI 的 low/medium/high 阶梯）。

设计上分三层：

1. **端点能力**（`supports_reasoning_effort` + `effort_levels`）：这个端点接受不接受、接受哪些档；
2. **端点默认值**（`reasoning_effort` 配置）：不切换时发什么；
3. **人会话里的强度**（`reasoning-effort` 行）：属于**会话**而不是模型路由，所以换模型不丢强度（ADR/行注释见 `plugins/reasoning_effort.rs:1-8`）。

前端只展示 `effort_levels` 里的档位；空列表时菜单只给"交给端点默认"。这样菜单不会承诺一个模型不支持的值。

## 6. 凭据的三条铁律

1. **凭据不进行配置**。配置树是可打印的数据（`dump_runtime` 会原样渲染每行 config）。需要凭据的行由宿主注册一个持有凭据的插件实例，再 `swap` 过去；`tool-web-keyed` 是范例。
2. **凭据不进 `describe_self`**。任何回答里都不能出现 key/token。
3. **鉴权在宿主**。`ProviderAuthenticator` 是宿主缝，coding 层拿不到也不该拿到存储的凭据。

判据：`coding/tests/mount_wiring.rs::a_configured_credential_never_enters_the_config_tree`。

## 7. 调试 provider 问题时的落点

| 症状 | 看哪里 |
|---|---|
| 连不上 / 认证失败 | `provider_factory.rs:218` 的分派与 `ProviderBuildError`；`auth` 模块的 OAuth 状态 |
| 流式卡住 | `provider/watchdog.rs`、`latency.rs`；内核 `StreamEvent` |
| 超时/重试策略 | `provider/retry.rs` + `llm-retry` / `llm-request-timeout` 行 |
| 上下文被过早压缩 | `provider/request_size.rs` 的估算与 `context_window` 配置 |
| 推理内容回放错误 | `provider/reasoning.rs` + `reasoning_history` |
| 图片不生效 | `supports_vision`（provider 与 model profile 两级覆盖）与前端是否先问过 |
| 换模型后授权丢了 | 不该发生——检查是否走了 `ReprepareConfig` 而不是 `ReloadProvider` |
