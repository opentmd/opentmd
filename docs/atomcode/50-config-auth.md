# 50 · 配置、鉴权与 CodingPlan（atomcode-config / auth / codingplan / codingplan-crypto）

## 概述

本篇覆盖 AtomCode（v5.2.8）里四个负责“机器上的事实”的 crate：

| crate | 一句话职责 |
|---|---|
| `atomcode-config` | `~/.atomcode/config.toml` 的类型模型、宽容加载、迁移、保留注释的补丁写回、并发安全的 `ConfigStore`；外加“发行版常量”（`distribution.rs`）、“服务端点”（`endpoints.rs`）、代理、TLS、离线、项目指令文件、设置目录（`settings.rs`）、changelog、调度定义等横切小模块 |
| `atomcode-auth` | AtomGit 平台 OAuth（state 轮询式）、令牌刷新与 401 恢复、`auth.toml` 安全落盘；OpenRouter PKCE 取 key 与免费模型发现；Grape 设备码授权；SSH 私钥口令托管（OS keyring + ssh-agent）；AtomGit LLM 网关签名边界 |
| `atomcode-codingplan` | “CodingPlan”套餐的四步开通流程（登录 → 领取 → 拉模型并写入 provider → 查状态）、用量统计、同步标记 |
| `atomcode-codingplan-crypto` | 网关请求签名算法的**开源占位 stub**；官方构建用私有 crate 整体覆盖（overlay） |

依赖方向（自底向上）：`atomcode-i18n` → `atomcode-config` → `atomcode-telemetry` → `atomcode-auth`（可选依赖 `codingplan-crypto`）→ `atomcode-codingplan`。config 只依赖 i18n，是整个工作区读配置的“叶子”。

> 写作依据：源码（`crates/*/src`）、`docs/config.example.toml`、`docs/security/permission-model.md`、ADR 0017/0018/0028。不确定处标“待确认”。

---

## 1. 职责与定位

### 1.1 atomcode-config

- **唯一的配置真源**：`Config` 结构体是 `config.toml` 的全部类型化视图；`Config::resolve_model` 是“当前选中的模型 → 端点/密钥/能力”的唯一解析边界，所有前端（TUI、daemon/WebUI、headless、子代理）都经它。
- **新旧两套 provider schema 并存**：旧 `[providers.<name>]`（一个条目同时含账户与模型），新 `[provider_accounts.<id>]` + `[models.<id>]`（账户与模型分离）。读取时把旧 schema **投影**成合成账户/模型（`logical_accounts` / `logical_models`），同名 id 新 schema 胜出。
- **写入时保留用户手写内容**：所有 UI 改动走 `toml_edit::DocumentMut` 补丁（`settings.rs`、`provider_edit.rs`、`provider_book.rs`），不把 `Config` 重新序列化覆盖文件。
- **发行版可替换**：`distribution.rs`（品牌/目录/端口/进程名）与 `endpoints.rs`（服务 URL）两个文件被设计成“换发行版时整体替换”。
- 横切小模块：代理（`proxy.rs`/`system_proxy.rs`）、TLS 1.2 回退（`tls.rs`）、离线裁决（`config/offline.rs`）、项目指令（`config/instructions.rs`）、统一系统提示（`config/prompt_sections.rs` 的 `UNIFIED_PROMPT`）、changelog（编译期嵌入 `CHANGELOG.md`）、调度任务定义（`schedule.rs`）、LSP 配置类型（`lsp_registry.rs`）、模式模型（`mode_models.rs`）、视觉预处理模型选择（`vision_preprocessor.rs`）、凭据型 header 容器（`provider_headers.rs`）。

### 1.2 atomcode-auth

- 平台 OAuth：`/auth/login` → 浏览器 → 轮询 `/auth/check` → `/auth/token`；`/oauth/refresh` 刷新；令牌落 `~/.atomcode/auth.toml`（0600，原子替换，跨进程锁）。
- 其它登录：OpenRouter（PKCE + 本地回调）、Grape（RFC 8628 风格设备码）。
- SSH：显式注册私钥，口令进 OS keyring，由隔离 worker 子进程调用系统 `ssh-add` 装入**经验证的** ssh-agent。
- 网关签名：`gateway_crypto::RequestSigner` trait；开源构建恒为 `UnavailableSigner`。

### 1.3 atomcode-codingplan

- `setup::run` 是 CLI 子命令与 TUI `/login`/`/codingplan` 共享的编排器，只改内存 `Config`，持久化由调用方负责（便于无 I/O 测试）。
- `client.rs` 封装 `api.gitcode.com/api/v5/coding-plan/*`。

---

## 2. 依赖图位置（Cargo.toml）

```
atomcode-i18n (leaf: locale + 产品文案)
      │
atomcode-config ── serde/toml/toml_edit/anyhow/url/dirs/fs2/sha2/tempfile/serde_json
      │            unix: libc(getpwnam_r)   windows: winreg(HKCU 代理)   feature: test-util
      │
atomcode-telemetry (见 51 篇)
      │
atomcode-auth ── reqwest(blocking, rustls; Windows 另开 native-tls/SChannel)
      │          fs2, uuid, thiserror, sha2, base64, portable-pty, zeroize, tempfile, rand
      │          unix: libc(termios cbreak)   windows: windows-sys(ShellExecuteW 等)
      │          [features] codingplan-crypto = ["dep:atomcode-codingplan-crypto"]
      │
atomcode-codingplan ── config + auth + telemetry + reqwest(blocking)
```

要点：

- auth 注释明确说自己是“叶子”，不依赖 `atomcode-core`；UA 常量 `ATOMCODE_USER_AGENT = "atomcode/<CARGO_PKG_VERSION>"` 在本地复制一份，**刻意小写**（网关 UA 过滤会劫持大写 `AtomCode`）。
- Windows 上 reqwest 额外打开 native-tls：某些网络会在连接层 RST rustls 的 TLS 指纹（os error 10054），SChannel 可通过。
- `codingplan-crypto` stub 没有任何依赖；官方构建脚本 `scripts/build-official.sh` 用私有目录整体替换它。

---

## 3. 模块地图

### 3.1 atomcode-config

| 模块 | 职责 |
|---|---|
| `config/mod.rs`（~5900 行） | `Config` 全部 section 结构与默认值；加载（宽容 + 诊断）、迁移、`serialize_for_disk`、seed、env 覆盖；CodingPlan 前缀识别；推理强度（effort）词表与钳制 |
| `config/provider.rs` | 旧 `ProviderConfig`、新 `ProviderAccountConfig`/`ModelProfileConfig`、`ResolvedModelConfig`；api_key 解析与 `$VAR` 展开 |
| `config/provider_preset.rs` | 预置厂商表（id/协议/base_url/key 环境变量/鉴权方式/模型来源） |
| `config/offline.rs` | 离线模式裁决（原子变量） |
| `config/instructions.rs` | 全局/项目/用户指令文件发现与合并 |
| `config/prompt_sections.rs` | `UNIFIED_PROMPT`：系统提示词唯一来源 |
| `store.rs` | `ConfigStore`：锁文件 + sha256 revision + CAS + 原子替换；`DocumentStore` trait |
| `document.rs` | `toml_edit` 文档读写辅助 |
| `settings.rs` | 用户可改设置的“目录”（SettingSpec 表）+ 补丁写回 + `describe_catalog()` |
| `provider_edit.rs` | 把账户/模型 *按键* 打补丁进文档（不碰其它键） |
| `provider_book.rs` | 增删改账户/模型的业务决策（id 生成、级联删除、清理悬空默认）；TUI `/provider` 与 WebUI 共用 |
| `provider_headers.rs` | `ProviderHeaders`：header 值视作凭据，`Debug` 只输出名字；`redact()` |
| `mode_models.rs` | `[modes.plan]`/`[modes.build]` 模式专属模型与 effort |
| `vision_preprocessor.rs` | 非视觉模型遇到图片时的 VL 兜底模型选择 |
| `lsp_registry.rs` | `[lsp.servers.<ext>]` 配置类型（运行时在 capabilities） |
| `distribution.rs` | 发行版常量：`ATOMCODE_HOME`、`.atomcode`、端口、进程名、发布资产前缀 |
| `endpoints.rs` | 所有服务 URL + env 覆盖 + 受信主机判定 |
| `proxy.rs` / `system_proxy.rs` | `[network.proxy]` 策略；读 OS 静态代理（macOS/Windows 注册表/GNOME 等） |
| `tls.rs` | `ATOMCODE_TLS_MAX`、受管端点 TLS1.2 回退锁存 |
| `changelog.rs` | 编译期嵌入 `CHANGELOG.md`/`CHANGELOG.en.md`；“升级后只提示一次” |
| `schedule.rs` | 调度任务 JSON 定义（`~/.atomcode/schedules/<id>.json`） |
| `util.rs` | 稳定项目哈希、sudo 感知的 home、视觉模型名启发式、有界 UTF-8 读文件 |

### 3.2 atomcode-auth

| 模块 | 行数 | 职责 |
|---|---|---|
| `lib.rs` | 214 | `write_auth_file_secure`（0600 + 原子替换）、UA 常量、re-export `oauth::*` |
| `oauth.rs` | 1650 | 平台 OAuth、刷新、401 恢复、错误分类、`auth.toml` 读写与锁、ESC 取消 |
| `openrouter.rs` | 1545 | PKCE、回调监听、key 校验、免费模型排名与 `provision` |
| `grape.rs` | 528 | Grape 设备码授权，`grape-auth.json` |
| `gateway_crypto.rs` | 208 | `RequestSigner` trait、签名可用性、网关识别 |
| `dns.rs` | 342 | Termux（musl Linux 产物在 Android 上）条件解析器；“绝不选公共 DNS” |
| `git_ssh/{mod,agent,loader,vault}.rs` | 1548 | SSH 私钥注册表、ssh-agent 校验、`ssh-add` 调用、keyring 封装 |

### 3.3 atomcode-codingplan

| 模块 | 行数 | 职责 |
|---|---|---|
| `setup.rs` | 4292 | 四步编排 `run`、`merge_successful_config`、provider 构建（上下文窗口下限 128k） |
| `client.rs` | 604 | HTTP 客户端（bearer + TLS 回退）、`AuthExpired` 错误 |
| `types.rs` | 738 | `PlanType`、`ClaimResponse`、`ModelEntry`、`StatusResponse` 等 |
| `usage.rs` | 213 | 60 天用量解析与统计（连续活跃天数等） |
| `sync_marker.rs` | 123 | `codingplan_sync.json` 上次同步时间 |

---

## 4. config.toml 完整配置项参考

约定：“默认”列是**字段缺省时**的有效值；`Option` 缺省为“未设置”（通常表示使用内置/上游默认）。`deny_unknown` 表示该 section 遇到未知键会**整体报错**（加载走宽容路径时只影响该段，见 §6）。

### 4.1 顶层标量

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `default_model` | `Option<String>` | — | 新 schema 下默认选中的 `[models.<id>]`（selection id） |
| `default_provider` | `String` | `""` | 旧 schema 默认 provider 名；被隔离时回落到字典序最小的合法 provider |
| `evaluator_provider` | `Option<String>` | — | `/goal` 评估器使用的模型/provider；空则用当前模型 |
| `vision_preprocessor_provider` | `Option<String>` | — | 当前模型不支持图片时用于“看图转文字”的 VL 模型 |
| `default_workdir` | `Option<String>` | — | 仅 daemon 使用的默认工作目录 |
| `auto_update` | `bool` | `true` | 启动时检查并自动更新（见 51 篇 updater） |
| `keep_interrupted_context` | `bool` | `true` | 中断（Esc）后是否把已产生的部分上下文留在会话里 |
| `offline_mode` | `off \| on \| auto` | `off` | 离线模式；`ATOMCODE_OFFLINE` 覆盖 |
| `offline_note` | `Option<String>` | — | 离线时注入给模型的附加说明 |
| `language` | `Option<Locale>` | 跟随系统 | `"en"` / `"zh_CN"`；未设时由 `LC_ALL`/`LANG` 推断 |
| `init_prompt_file` | `Option<PathBuf>` | — | `/init` 使用的自定义提示模板文件 |
| `quarantined_providers` | — | — | `serde(skip)`：加载时被隔离的非法 `[providers.x]` 原文，保存时原样写回 |

### 4.2 Provider：旧 schema `[providers.<name>]`（`ProviderConfig`）

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `type` | `String` | — | 协议：`openai`/`claude`(=`anthropic`)/`deepseek-messages`/`ollama`/`responses` |
| `api_key` | `String` | `""` | 字面量、环境变量名或 `$VAR`/`${VAR}`/`${VAR:-默认}`（见 §4.5） |
| `model` | `String` | — | 上游模型名 |
| `base_url` | `Option<String>` | 按类型 | 端点 |
| `system_prompt` | `Option<String>` | — | 追加的系统提示 |
| `supports_vision` | `Option<bool>` | 名称启发式 | 是否接受图片；缺省由 `model_name_suggests_vision` 判断 |
| `user_agent` | `Option<String>` | — | 自定义 UA |
| `headers` | `ProviderHeaders` | `{}` | 额外 HTTP header（值视为凭据，`Debug` 不打印值） |
| `context_window` | `usize` | `128000`（ollama `8000`） | 上下文窗口，压缩阈值依据 |
| `max_tokens` | `Option<usize>` | — | 单次输出上限 |
| `thinking_type` / `thinking_keep` | `Option<String>` | — | 思考模式的协议字段（厂商私有） |
| `thinking_enabled` / `thinking_budget` | `Option<bool>` / `Option<u32>` | — | Anthropic 风格思考开关与预算 |
| `reasoning_history` | `include \| exclude` | — | 历史中是否回传 reasoning 内容 |
| `reasoning_effort` | `Option<String>` | — | `low/medium/high/xhigh/max/auto`；`auto`/缺省 = API 默认 |
| `reasoning_effort_levels` | `Option<Vec<String>>` | — | 端点支持的档位声明；非空即权威 |
| `alias` / `alias_en` / `desc` / `desc_en` | `Option<String>` | — | UI 展示名/描述（中英） |
| `skip_tls_verify` | `bool` | `false` | 跳过证书校验 |
| `capable_model` | `i64` | `0` | 能力评级（用于选择子代理/评估模型，含义待确认） |
| `retry_max_attempts` | `Option<u32>` | `3` | **总尝试次数**（含首次） |
| `response_header_timeout_secs` | `Option<u64>` | `300` | 等待响应头超时；env `ATOMCODE_RESPONSE_HEADER_TIMEOUT_SECS` 覆盖 |
| `ephemeral` | — | — | `serde(skip)`：运行期临时条目，写盘时剔除 |

### 4.3 Provider：新 schema

`[provider_accounts.<id>]`（`ProviderAccountConfig`）：

| 键 | 类型 | 含义 |
|---|---|---|
| `provider` | `String` | preset id（§4.4）；未知 id 回落 `openai-compatible` |
| `display_name` | `Option<String>` | 展示名 |
| `api_key` | `Option<String>` | 同 §4.5 规则 |
| `disable_api_key_fallback` | `bool` | 为真时不回落到环境变量 |
| `base_url` | `Option<String>` | 覆盖 preset 的 base_url |
| `user_agent` / `headers` / `skip_tls_verify` | — | 同旧 schema |
| `enterprise_url` | `Option<String>` | 企业端点（待确认用途） |

`[models.<id>]`（`ModelProfileConfig`）：`account`（引用账户 id）、`model`、`display_name`、`system_prompt`、`supports_vision`、`context_window`、`max_tokens`、`capable_model`、`note`、`thinking_*`、`reasoning_*`、`alias*`/`desc*`、`retry_max_attempts`、`response_header_timeout_secs`、`origin`（谁拥有这条，例如 `"openrouter-free"`；用户在面板中保存会清除该标记）、`rank`。

`[modes.plan]` / `[modes.build]`（`ModeModelBinding`，`deny_unknown`）：

| 键 | 类型 | 含义 |
|---|---|---|
| `model` | `Option<String>` | 该模式使用的 selection id（不得为空串） |
| `reasoning_effort` | `Option<String>` | 缺省继承模型；`"default"` 请求 API 默认；其余须在模型声明的档位里 |

### 4.4 预置厂商（`provider_preset.rs`）

协议枚举 `ProviderType`：`openai`、`anthropic`、`deepseek-messages`、`ollama`、`responses`。`AuthKind`：`ApiKey | OAuth | None`；`ModelSource`：`Embedded | DiscoveryApi | Manual`。

| preset id | base_url（摘要） | key 环境变量 |
|---|---|---|
| `openai-compatible` / `anthropic-compatible` / `openai-responses` | 用户填 | — |
| `deepseek` | `api.deepseek.com/v1` | `DEEPSEEK_API_KEY` |
| `deepseek-messages` | `api.deepseek.com/anthropic` | `DEEPSEEK_API_KEY` |
| `zhipu` / `zhipu-coding` | `open.bigmodel.cn/api/paas/v4`、`…/api/coding/paas/v4` | `ZHIPUAI_API_KEY` |
| `openrouter` | `openrouter.ai/api/v1` | `OPENROUTER_API_KEY` |
| `taotoken` | `taotoken.net/api/v1` | 待确认 |
| `minimax` / `minimax-token-plan` | `api.minimaxi.com/v1`、`api.minimax.cn/v1` | `MINIMAX_API_KEY`、`MINIMAX_TOKEN_PLAN_API_KEY` |
| `moonshot` / `kimi-code` | `api.moonshot.cn/v1`、`api.kimi.com/coding/v1` | `MOONSHOT_API_KEY`、`KIMI_API_KEY` |
| `aliyun` / `aliyun-token-plan` / `aliyun-coding` | DashScope compatible-mode、`token-plan.cn-beijing.maas.aliyuncs.com`、`coding.dashscope.aliyuncs.com/v1` | `DASHSCOPE_API_KEY`、`ALIBABA_TOKEN_PLAN_API_KEY`、`ALIBABA_CODING_PLAN_API_KEY` |
| `xiaomi-mimo` / `xiaomi-token-plan` | — | `MIMO_API_KEY`、`MIMO_TOKEN_PLAN_API_KEY` |
| `longcat` | — | `LONGCAT_API_KEY` |
| `volcengine` / `volcengine-coding` | ark `…/api/v3` | `ARK_API_KEY`、`ARK_CODING_API_KEY` |
| `tencent-tokenhub` / `tencent-token-plan` / `tencent-coding` | — | `TENCENT_TOKENHUB_API_KEY`、`TENCENT_TOKEN_PLAN_API_KEY`、`TENCENT_CODING_PLAN_API_KEY` |
| `siliconflow` | — | `SILICONFLOW_API_KEY` |
| `atomgit` | `llm-api.atomgit.com/v1` | 无（OAuth） |
| `opencode` | `opencode.ai/zen/v1` | `OPENCODE_API_KEY` |
| `openai` / `anthropic` / `ollama` | 官方 / `api.anthropic.com` / `localhost:11434` | `OPENAI_API_KEY` / `ANTHROPIC_API_KEY` / `OLLAMA_API_KEY` |

`connections(id)` 为部分厂商同时给出 OpenAI 与 Anthropic 两种协议的 base_url 对（面板切协议时使用）。

### 4.5 api_key 解析顺序

```
api_key 字段
  ├─ 含 '$' → 展开 $VAR / ${VAR} / ${VAR:-default}
  ├─ 恰好是一个已定义环境变量的名字 → 取其值
  ├─ 否则视为字面量
  └─ 为空 且 未 disable_api_key_fallback →
        按协议找：openai/responses→OPENAI_API_KEY；claude/anthropic→ANTHROPIC_API_KEY；
                  deepseek-messages→DEEPSEEK_API_KEY；ollama→OLLAMA_API_KEY；opencode→OPENCODE_API_KEY
        最后 ATOMCODE_API_KEY
```

`ResolvedModelConfig` 的 `Debug` 会屏蔽 `api_key`；`resolve_model` 的错误文本经测试 `resolve_model_errors_are_secret_safe` 保证不含密钥。

### 4.6 `[compaction]`（`deny_unknown`）

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `token_limit` | `Option<NonZeroU32>` | 按上下文窗口推导 | 触发自动压缩的 token 阈值 |
| `stub_recent_budget` | `Option<NonZeroU32>` | 内置 | 压缩时保留“最近工具结果原文”的预算 |

### 4.7 `[skills]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `extra_dirs` | `Vec<String>` | `[]` | 额外技能目录 |

### 4.8 `[goal.recovery]`（`/goal` 长任务的失败恢复）

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `max_attempts` | `u32` | `12` | 上游失败后的最大恢复次数 |
| `max_elapsed_secs` | `u64` | `1800` | 恢复总时长上限 |
| `base_delay_secs` | `u64` | `30` | 指数退避基数 |
| `max_delay_secs` | `u64` | `300` | 单次退避上限 |
| `evaluator_max_attempts` | `u32` | `3` | 评估器调用重试 |
| `evaluator_timeout_secs` | `u64` | `600` | 评估器超时 |
| `long_wait` | `Option<{max_attempts=32, max_elapsed_secs=28800, interval_secs=900}>` | — | 长等待模式（例如额度耗尽后每 15 分钟重试，最多 8 小时） |

### 4.9 `[datalog]`（手工渲染）

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `enabled` | `bool` | `false` | 记录每次 LLM 调用的请求/响应 |
| `dir` | `Option<String>` | `~/.atomcode/datalog` | 日志目录 |

### 4.10 `[quality]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `enabled` | `bool` | `false` | 回合结束后运行质量门 |
| `gates[]` | `Vec<{name, command, timeout_secs}>` | `[]` | 最多 16 个；`timeout_secs` 默认 60，范围 1..=300 |

### 4.11 `[notifications]`（手工渲染）

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `enabled` | `bool` | `true` | 长回合完成通知 |
| `min_duration_secs` | `u64` | `8` | 回合超过该时长才通知 |
| `terminal` / `system` / `bell` | `bool` | `true` | 终端 OSC 通知 / 系统通知 / 响铃 |
| `background_only` | `bool` | `true` | 仅当终端不在前台时通知 |

### 4.12 `[network]` 与 `[network.proxy]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `upstream_retry_max_attempts` | `Option<u32>` | 5 次重试 | 全局上游重试（设置目录范围 0..=20） |
| `proxy.mode` | `follow_system \| default_proxy \| no_proxy` | `follow_system` | 代理策略 |
| `proxy.http` / `proxy.https` / `proxy.all` / `proxy.no_proxy` | `Option<String>` | — | `default_proxy` 模式下的显式代理 |

语义：启动时快照 `HTTP(S)_PROXY`/`ALL_PROXY`/`NO_PROXY`；`follow_system` 下显式环境变量优先，OS 系统代理只补空缺（已有 `ALL_PROXY` 时不再补 http/https）；任何代理生效时都把 `localhost,127.0.0.1,::1` 加入绕过；安装后的模式写入 `ATOMCODE_PROXY_MODE` 供子进程/其它 crate 读取。

### 4.13 `[telemetry]`（手工渲染）

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `enabled` | `Option<bool>` | — | `None` = 尚未征得同意（首次运行展示告知）；详见 51 篇 |
| `endpoint` | `Option<String>` | 内置 | 上报地址；env `ATOMCODE_TELEMETRY_ENDPOINT` |

### 4.14 `[lsp]` 与 `[lsp.servers.<ext>]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `enabled` | `bool` | `false` | LSP 代码智能总开关 |
| `auto_detect` | `bool` | `false` | 自动探测已安装的语言服务器 |
| `ide_discovery_dir` / `ide_connection_file` | `Option<PathBuf>` | — | 与 IDE 插件共享 LSP 连接的发现目录/文件 |
| `features.{definition,references,hover,diagnostics,document_symbols}` | `Option<on\|auto\|off>` | `auto` | 全局特性开关 |
| `trace` | `off \| messages \| verbose` | `off` | 协议追踪 |
| `diagnostics_settle_delay_ms` | `u64` | `150` | 编辑后等诊断稳定的延时 |
| `servers.<ext>.command` / `args` / `root_markers` | — | — | 启动命令与项目根标记 |
| `servers.<ext>.disabled` | `bool` | `false` | — |
| `servers.<ext>.retry_attempts` | `Option<u32>` | `1` | 语义查询总次数（1..=5） |
| `servers.<ext>.retry_interval_ms` | `Option<u64>` | `5000` | 空结果重试间隔（0..=10000） |
| `servers.<ext>.init_options_mode` | `on\|auto\|off` | `auto` | initializationOptions 的使用方式 |
| `servers.<ext>.init_options_file` / `init_options` | 路径 / JSON | — | initializationOptions 来源 |
| `servers.<ext>.settings_file` / `settings` | 路径 / JSON | — | workspace/configuration |
| `servers.<ext>.features.*` | 同上 | — | 单服务器特性覆盖 |

迁移：曾被旧版自动写入形态的 `[lsp]` 会被重置为关闭。

### 4.15 `[dap]`（`deny_unknown`）

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `enabled` | `bool` | `true` | 调试适配器工具 |
| `adapters.<name>.command` / `args` | — | — | 自定义 DAP 适配器 |

### 4.16 `[subagent]` / `[[subagent.external]]` / `[team]` / `[loop_config]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `subagent.max_concurrent` | `u32` | `3` | 同时运行的子代理数（1..=64） |
| `subagent.max_rounds` | `u32` | `0` | 子代理回合上限，0 = 不限；env `ATOMCODE_SUBAGENT_MAX_ROUNDS` |
| `subagent.codex` / `subagent.claude` | `off\|read-only\|accept-edits\|auto` | `off` | 把本机 Codex / Claude Code CLI 作为外部子代理 |
| `subagent.external[].name` | `String` | — | 名称 |
| `subagent.external[].kind` | `codex\|claude-code\|grok\|opencode` | — | 外部 CLI 类型 |
| `subagent.external[].model` | `Option<String>` | — | — |
| `subagent.external[].permission` | `read-only\|accept-edits\|auto\|bypass` | `read-only` | 外部 CLI 权限 |
| `subagent.external[].allow_dangerous` | `bool` | `false` | 是否允许 `bypass` |
| `subagent.external[].timeout_secs` | `Option<u64>` | — | — |
| `subagent.external[].enabled` | `bool` | `true` | — |
| `team.max_members` | `u32` | `6` | 团队模式成员上限（1..=64） |
| `loop_config.max_rounds` | `u32` | `100` | `/loop` 回合上限（用 `loop_config` 是因为 `loop` 是 Rust 关键字）；env `ATOMCODE_LOOP_MAX_ROUNDS` |

### 4.17 `[coding]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `architecture_topology` | `bool` | `false` | ATI 只读架构分析工具 |
| `auto_review` | `bool` | `true` | 编辑后自动代码审查（51 篇 review）；env `ATOMCODE_AUTO_REVIEW` |
| `max_rounds` | `u32` | `0` | 单回合工具轮数上限，0 = 不限（旧值 200 迁移为 0）；env `ATOMCODE_TURN_MAX_ROUNDS` |
| `shell_guard_policy` | `off\|prompt\|strict` | `prompt` | 危险 shell 守卫；别名 `recover` → `prompt` |
| `repeat_stop_rounds` | `Option<u32>` | 内置 `6` | 重复调用停止阈值，0 = 永不停止 |

### 4.18 `[tools.*]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `tools.todo.enabled` | `bool` | `true` | Todo 工具；env `ATOMCODE_TODO` |
| `tools.todo.eager` | `auto\|preferred\|always` | `auto` | 提示模型主动使用 todo 的力度 |
| `tools.atomgit.enabled` | `bool` | `true` | AtomGit REST 工具集；env `ATOMCODE_ATOMGIT` |
| `tools.atomgit.tool_search` | `bool` | `true` | AtomGit 工具 schema 按需加载 |
| `tools.output.threshold_bytes` | `Option<u64>` | `51200` | 工具输出超过即落盘截断；钳制 46080..=4194304；env `ATOMCODE_TOOL_OUTPUT_THRESHOLD_BYTES` |
| `tools.mcp.tool_search` | `auto\|on\|off` | `on` | MCP 工具 schema 延迟加载 |
| `tools.search.respect_gitignore` | `bool` | `true` | grep/glob 遵守忽略规则 |
| `tools.search.include_hidden` | `bool` | `false` | 搜索隐藏文件 |
| `tools.search.follow_symlinks` | `bool` | `false` | 跟随目录链接 |
| `tools.search.timeout_secs` | `u64` | `30` | 1..=300 |
| `tools.search.max_entries` | `u64` | `100000` | 1..=1_000_000 |

项目级覆盖：`<project>/.atomcode/search.toml`（≤64 KiB，未知键报错）可覆盖 `tools.search.*`。

### 4.19 `[permissions]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `default_mode` | `build\|plan\|accept-edits\|auto` | `build` | 启动时的执行模式 |
| `automation_approval` | `always\|inherit` | `always` | 自动化（调度/goal）写操作是否必须逐次审批 |
| `allow` / `deny` | `Vec<String>` | `[]` | 静态允许/拒绝规则（格式见 security 文档，例如精确保存的 Bash 命令） |

另外的权限 JSON（Claude Code 兼容）：`~/.atomcode/settings(.local).json`、`<cwd>/.claude/settings(.local).json`、`<cwd>/.atomcode/settings(.local).json`。权限模型细节（受保护前缀、Bash 两层检查、解释器代码边界）见 `docs/security/permission-model.md`。

### 4.20 `[ui]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `wrap_diff` | `bool` | `true` | diff 折行 |
| `keybindings.newline` | `Option<Vec<String>>` | 内置 | 输入框换行键 |
| `keybindings.question_edit` | `Option<String>` | 内置 | 问答编辑键 |
| `theme` | `auto\|dark\|light` | `auto` | 主题 |
| `screen` | `default\|rows\|classic` | `default` | 布局（`classic` 已退役） |
| `mouse` | `bool` | 非 OHOS 为 `true` | 鼠标捕获；env `ATOMCODE_MOUSE` |
| `scrollbar` | `auto\|always\|hidden` | `hidden` | — |
| `auto_copy_code_blocks` | `bool` | `false` | env `ATOMCODE_AUTO_COPY` |
| `ai_session_naming` | `bool` | `true` | AI 生成会话标题；env `ATOMCODE_AI_SESSION_NAMING` |
| `terminal_status_glyph` | `bool` | `true` | 终端标签/标题状态图标 |
| `whats_new` | `bool` | `true` | 升级后提示更新内容 |
| `recap` | `bool` | `true` | 长回合/离开后的回顾 |
| `history_replay_max_rows` | `Option<u32>` | 内置 | 恢复会话时重放的行数，0 = 全部 |
| `truncate_resumed_history` | `bool` | `true` | — |
| `brand_name` | `String` | `"AtomCode"` | env `ATOMCODE_BRAND_NAME` 覆盖 |
| `oauth_provider_name` | `String` | `"AtomGit OAuth"` | env `ATOMCODE_OAUTH_PROVIDER_NAME` 覆盖 |
| `mode_switch_key` | `String` | OHOS `tab`，其它 `shift_tab` | 模式切换键 |
| `cd_bookmarks` | `Vec<String>` | `[]` | `/cd` 书签 |

### 4.21 `[plugin]` / `[web_search]`

| 键 | 类型 | 默认 | 含义 |
|---|---|---|---|
| `plugin.auto_install_default_skills` | `bool` | `true` | 首次启动安装默认技能（marker `~/.atomcode/.plugin_bootstrap_v2`） |
| `plugin.auto_update_marketplaces` | `bool` | `true` | 启动时更新插件市场 |
| `web_search.provider` | `auto\|exa\|parallel\|tavily\|firecrawl\|tinyfish\|duckduckgo` | `auto` | 联网搜索后端（`auto` 按可用 key 选择） |
| `web_search.api_key` | `Option<String>` | — | Exa key（其它用各自 env：`EXA/PARALLEL/TAVILY/FIRECRAWL/TINYFISH_API_KEY`） |
| `web_search.auto_default_migrated` | `bool` | — | 一次性把旧默认 `exa` 迁移为 `auto` 的标记 |

### 4.22 已退役但仍可解析的键

测试 `legacy_dead_keys_still_parse` 保证旧版写入的废弃键（如旧 pricing 表，加载时由 store 移除）不会导致加载失败。

---

## 5. 环境变量总表

### 5.1 产品目录与发行版（`distribution.rs`）

| 常量/变量 | 值 | 说明 |
|---|---|---|
| `ATOMCODE_HOME` | 缺省 `~/.atomcode` | 用户树根；空值视为未设置；`bootstrap_home()` 在 `main` 早期写回进程环境，子进程共享 |
| `HOME_DIR_NAME` / `PROJECT_DIR_NAME` | `.atomcode` | 用户树与项目树目录名 |
| 端口 | daemon `13456`、WebUI `13457`、App `13458` | — |
| `PROCESS_NAMES` | `atomcode`、`atomcode-daemon` | 更新时检测运行中进程 |
| `WINDOWS_INSTALL_DIR` | `AtomCode` | — |
| `RELEASE_ASSET_PREFIX` | `atomcode` | 发布资产名前缀 |
| `UPDATE_TEMP_PREFIX` | `.atomcode` | 更新临时文件 `.download`/`.rolling(-N)`/`.writable-probe` |

home 解析（`util::real_home_dir`）：**仅当 euid==0 且 `SUDO_USER` 非空非 root** 时用 `getpwnam_r` 查调用者 home，避免 `sudo atomcode` 把配置写进 `/root`；非 root 进程忽略容器里残留的 `SUDO_USER`。

### 5.2 服务端点（`endpoints.rs`，均为完整 URL，进程内 `OnceLock` 缓存）

| 环境变量 | 默认 | 用途 |
|---|---|---|
| `ATOMCODE_PLATFORM_SERVER` | `https://acs.atomgit.com` | OAuth broker：`/auth/login`、`/auth/check`、`/auth/token`、`/oauth/exchange`、`/oauth/refresh` |
| `ATOMCODE_CODINGPLAN_API_BASE` | `https://api.gitcode.com/api/v5` | CodingPlan REST |
| `ATOMCODE_CODINGPLAN_LLM_BASE_URL` | `https://llm-api.atomgit.com/v1` | CodingPlan LLM 网关 |
| `ATOMCODE_UPDATE_MANIFEST_URL` | `raw.atomgit.com/…/latest.json` | 更新清单 |
| `ATOMCODE_UPDATE_DOWNLOAD_BASE` | `atomgit.com/…/releases/download` | 更新下载 |
| `ATOMCODE_DESKTOP_DOWNLOAD_URL` | — | 桌面版下载页 |
| `ATOMCODE_APP_RELAY` | `https://relay-atomcode.atomgit.com` | 移动 App 中继 |
| `ATOMCODE_ENABLE_RELAY` | 开 | 中继开关 |
| `ATOMCODE_PLUGIN_MARKETPLACES` | 官方插件仓、技能仓 | 插件市场列表 |
| `ATOMCODE_PLUGIN_AUTO_INSTALL` | `skills` | 首启自动安装集合 |
| `ATOMCODE_CODINGPLAN_PROVIDER_PREFIX` | `AtomGit` | CodingPlan provider 名前缀，须是合法 TOML 裸键 |
| `ATOMCODE_TRUSTED_HOSTS` | `atomgit.com,gitcode.com` | 受信主机；**设置即替换**，不是追加 |

网关识别 `is_codingplan_llm_gateway`：只接受 HTTPS，主机限于 `llm-api.atomgit.com`、`pre-llm-api-cce…`、`api-ai.gitcode.com`、`llm-auto-api…`、`pre-llm-auto-api…` 或已配置的 origin；`host_matches_domain` 按 label 比较，防 `evilatomgit.com` 类仿冒。

### 5.3 运行行为

| 变量 | 作用 |
|---|---|
| `ATOMCODE_OFFLINE` | `1`/`0`/`auto` 覆盖 `offline_mode` |
| `ATOMCODE_PROXY_MODE` | 由 config 写入，记录已安装的代理模式 |
| `ATOMCODE_TLS_MAX=1.2` | 全局 TLS 上限 1.2 |
| `ATOMCODE_RESPONSE_HEADER_TIMEOUT_SECS` | 响应头超时（默认 300） |
| `ATOMCODE_SEED_CONFIG` | 首次运行用指定文件 seed `config.toml`（同 `--seed-config`） |
| `ATOMCODE_API_KEY` | 所有协议的最终 key 兜底 |
| `ATOMCODE_USER_AGENT` | auth/codingplan/updater 读取（自定义 UA，待确认是否覆盖） |
| `ATOMCODE_BRAND_NAME` / `ATOMCODE_OAUTH_PROVIDER_NAME` | 品牌名覆盖 |
| `ATOMCODE_REQUEST_USER_INPUT` | 允许模型向用户提问的工具；默认开，**空值也视为关** |
| `ATOMCODE_AI_SESSION_NAMING` / `ATOMCODE_AUTO_COPY` / `ATOMCODE_MOUSE` / `ATOMCODE_ATOMGIT` / `ATOMCODE_TODO` / `ATOMCODE_AUTO_REVIEW` / `ATOMCODE_SUBAGENT` | 对应 `[ui]`/`[tools]`/`[coding]`/`[subagent]` 布尔开关覆盖 |
| `ATOMCODE_TURN_MAX_ROUNDS` / `ATOMCODE_SUBAGENT_MAX_ROUNDS` / `ATOMCODE_LOOP_MAX_ROUNDS` | 回合上限覆盖 |
| `ATOMCODE_GOAL_MAX_ROUNDS`（300） / `ATOMCODE_GOAL_MAX_DURATION_SECS`（0=不限） | `/goal` 上限 |
| `ATOMCODE_REVIEW_MAX_ROUNDS`（200） / `ATOMCODE_REVIEW_MAX_DURATION_SECS`（900） | 审查代理上限 |
| `ATOMCODE_TOOL_LOOP_WARNING_THRESHOLD`（3） / `ATOMCODE_TOOL_LOOP_STOP_THRESHOLD`（4） | 重复工具调用警告/停止阈值 |
| `ATOMCODE_TOOL_OUTPUT_THRESHOLD_BYTES` | 工具输出落盘阈值 |
| `ATOMCODE_TELEMETRY` / `ATOMCODE_TELEMETRY_ENDPOINT` / `DO_NOT_TRACK` | 遥测（51 篇） |
| `LC_ALL` / `LANG` | 语言推断 |
| `SUDO_USER` | home 解析 |
| `ATOMGIT_TOKEN` | AtomGit 令牌；bash 中引用它会被 `CredentialBashGate` 拦截审批（想完全不与 AtomGit 交互需 logout 且不设此变量） |
| 各厂商 `*_API_KEY` | 见 §4.4 |

---

## 6. 加载、迁移与保存流程

```mermaid
flowchart TD
  A[Config::load_with_diagnostics] --> B[ConfigStore 加锁读取 config.toml]
  B --> C[文档级迁移: 删除旧 pricing 表 / web_search exa→auto]
  C --> D{整体 toml::from_str 成功?}
  D -- 是 --> F
  D -- 否 --> E[宽容解析: 逐个 providers.x 反序列化\n失败者放入 quarantined_providers]
  E --> E2{default_provider 被隔离?}
  E2 -- 是 --> E3[回落到字典序最小的合法 provider]
  E2 -- 否 --> F
  E3 --> F[值级迁移: LSP 自动写入形态→关闭\ncoding.max_rounds 200→0]
  F --> G[apply_env_overrides: BRAND_NAME / OAUTH_PROVIDER_NAME 等]
  G --> H[validate_provider_accounts_and_models]
  H --> I[Config + Diagnostics]
```

保存（`serialize_for_disk`）：

1. 剔除 `ephemeral` 的 provider/account/model；
2. `toml` 序列化主体；
3. 追加手工渲染段：`[datalog]`、`[notifications]`、`[network]`、`[telemetry]`（带解释注释）；
4. 追加 instructions / hooks 的帮助注释；
5. 把 `quarantined_providers` 原文写回——**用户写错的段不会因为保存而丢失**。

但 UI 改设置时并不走这条“整体序列化”，而是 `ConfigStore::update_document` + `SettingSpec::patch` / `provider_edit::put_*`，只改动涉及的键，注释与顺序逐字节保留。

### 6.1 Seed

`seed_user_config(source)`：仅当用户 `config.toml` 不存在（首次运行）时复制 seed 源，并校验其 `default_provider` 可解析。结果 `SeedOutcome::{Seeded, AlreadyConfigured, NoSource, Invalid, IoError}`，便于安装器/企业分发预置配置。

### 6.2 模型解析

```
resolve_model(selection: Option<&str>)
  selection 或 default_model 或 default_provider
    → logical_models()  (新 [models] ∪ 旧 providers 投影)
    → logical_accounts() (新 [provider_accounts] ∪ 合成账户)
         CodingPlan 前缀(AtomGit / AtomGit-*) 的旧 provider
         按协议折叠为 <prefix> / <prefix>-anthropic / <prefix>-ollama 三个分组账户
    → preset(account.provider) 提供默认 base_url / 协议 / key env
    → api_key 解析 (§4.5)
    → effort: effective_reasoning_effort_levels + clamp_effort_to_levels
  = ResolvedModelConfig { selection_id, model, base_url, api_key(redacted Debug), ... }
```

推理强度规则（`config/mod.rs`）：

- `REASONING_EFFORT_LEVELS = [low, medium, high, xhigh, max]` 是全工作区唯一档位集合；`auto`/`None` 不是档位，表示 API 默认。
- 非空 `reasoning_effort_levels` 声明是权威；空列表等于“无意见”。CodingPlan 模型在服务器未声明时用内置表（如 `deepseek-v4-flash` → `[high, max]`）。
- `allowed_effort_levels`：列表只含未知词时视为不受限（防拼写错误把所有档位隐藏）。
- `clamp_effort_to_levels`：持久化值不在允许集合里就变成 `None`（API 默认），保证线上永远不发端点不支持的档位。
- `endpoint_supports_reasoning_effort`：只有“具体值”或“显式档位列表”才算支持；`auto` 本身不构成能力证明。

CodingPlan 前缀：`is_codingplan_provider_name` 认 `<prefix>` 或 `<prefix>-*`（`AtomGitx`、`AtomGit_GLM` 不算）；无论配置的前缀是什么，**永远额外认 `AtomGit`**（`LEGACY_CODINGPLAN_PREFIX` 故意不放在可被替换的 `endpoints.rs`），以便更换前缀后旧条目仍被下一次 `/login` 接管。

---

## 7. ConfigStore：并发安全写入

```
update(edit)
  ├─ fs2 排他锁 config.toml.lock（兄弟文件）
  ├─ 宽容重读当前磁盘内容（不是用调用方手里可能过期的 Config）
  ├─ edit(&mut Config 或 &mut DocumentMut)
  ├─ tempfile 同目录写入 → fsync → rename 原子替换
  └─ 返回新 revision = sha256(内容)
```

| API | 用途 |
|---|---|
| `read()` | 读取 + revision |
| `update(f)` | 类型化修改（旧调用方） |
| `update_document(f)` | `toml_edit` 修改，保留注释 |
| `update_document_with_snapshot(f)` | 修改并返回修改前快照 |
| `update_if_revision(rev, f)` / `replace_document_if_revision(rev, doc)` | CAS：revision 不符则拒绝（WebUI 编辑器、补偿写） |
| `replace(doc)` | 兼容旧调用的整体替换 |

`DocumentStore` trait（`read` / `update(edit closure)`）同样形状，供宿主保管的机密文档（MCP token、OAuth 凭据）复用。

---

## 8. 设置目录（`settings.rs`）

`SettingSpec { id, path, label_en, label_zh, aliases, kind, apply }`，`kind ∈ Boolean | OptionalBoolean | Integer{min,max} | Choice | Text`。`apply`（生效时机）：

| ApplyPolicy | 含义 |
|---|---|
| `ImmediateUi` | 立即在 UI 生效 |
| `NextTurn` | 下一回合生效 |
| `AgentReassemble` | 需重新装配 agent（提示词/预算等） |
| `CapabilityReprepare` | 需重新准备工具能力集 |
| `NextStartup` | 下次启动生效 |

完整条目：

| id | 类型 | 生效 |
|---|---|---|
| `auto_update` | bool | NextStartup |
| `keep_interrupted_context` | bool | AgentReassemble |
| `permissions.default_mode` | choice | NextStartup |
| `permissions.automation_approval` | choice | CapabilityReprepare |
| `compaction.token_limit` / `compaction.stub_recent_budget` | int | AgentReassemble |
| `tools.search.respect_gitignore` / `include_hidden` / `follow_symlinks` | bool | CapabilityReprepare |
| `tools.search.timeout_secs`（1–300） / `tools.search.max_entries` | int | CapabilityReprepare |
| `tools.mcp.tool_search` | choice | CapabilityReprepare |
| `tools.todo.enabled` | bool | CapabilityReprepare |
| `tools.todo.eager` | choice | AgentReassemble |
| `tools.atomgit.tool_search` / `tools.atomgit.enabled` | bool | CapabilityReprepare |
| `coding.architecture_topology` | bool | CapabilityReprepare |
| `coding.auto_review` | bool | AgentReassemble |
| `coding.max_rounds`（0–10000） | int | AgentReassemble |
| `coding.shell_guard_policy` | choice | CapabilityReprepare |
| `subagent.codex` / `subagent.claude` | choice | NextStartup |
| `subagent.max_concurrent`（1–64） / `subagent.max_rounds` / `team.max_members`（1–64） | int | CapabilityReprepare |
| `loop_config.max_rounds` | int | NextTurn |
| `network.upstream_retry_max_attempts`（0–20） | int | AgentReassemble |
| `ui.scrollbar` / `ui.mouse` / `ui.theme` | choice/bool | NextStartup |
| `ui.wrap_diff` / `ui.terminal_status_glyph` / `ui.recap` / `ui.truncate_resumed_history` | bool | ImmediateUi |
| `ui.auto_copy_code_blocks` / `ui.whats_new` | bool | NextStartup |
| `ui.ai_session_naming` | bool | AgentReassemble |
| `ui.keybindings.newline` / `ui.keybindings.question_edit` / `ui.mode_switch_key` | text/choice | ImmediateUi |
| `notifications.enabled` / `notifications.bell` | bool | NextTurn |
| `datalog.enabled` | bool | CapabilityReprepare |
| `telemetry.enabled` | optional bool | NextStartup |
| `lsp.enabled` / `lsp.auto_detect` | bool | CapabilityReprepare |
| `plugin.auto_update_marketplaces` | bool | NextStartup |
| `language` | choice | ImmediateUi |
| `init_prompt_file` | text | NextTurn |

设计约束：**目录里刻意不含任何模型、provider 或凭据字段**（这些只能走 `/provider` 面板 / `provider_book`）。按 selection 的重试数走专用 `patch_selection_retry_max_attempts`（必须 ≥1）。`describe_catalog()` 生成给 agent 阅读的目录说明，使模型能通过“设置工具”安全改配置。

---

## 9. 项目指令与其它用户树文件

| 文件 | 位置 | 说明 |
|---|---|---|
| `config.toml` / `config.toml.lock` | `$ATOMCODE_HOME` | 主配置与写锁 |
| `ATOMCODE.md` | `$ATOMCODE_HOME` | 全局指令 |
| `.atomcode.md` > `ATOMCODE.md` > `AGENTS.md` > `CLAUDE.md` > `claude.md` | 项目根 | 项目指令，取第一个命中 |
| `.atomcode.user.md` | 项目根 | 个人指令（优先级最高） |
| `auth.toml` / `auth-refresh.lock` | `$ATOMCODE_HOME` | 平台 OAuth 凭据与刷新锁 |
| `grape-auth.json` | `$ATOMCODE_HOME` | Grape 连接（0600） |
| `auth/ssh-keys.json` | `$ATOMCODE_HOME` | SSH 注册表（不含口令） |
| `codingplan_sync.json` | `$ATOMCODE_HOME` | 上次 CodingPlan 同步时间（ISO-8601） |
| `schedules/<id>.json` | `$ATOMCODE_HOME` | 调度任务定义 |
| changelog seen 文件 | `$ATOMCODE_HOME`（`seen_path`） | 最近两次“已告知”的版本 |
| `hooks.json` | `$ATOMCODE_HOME`、`<project>/.hooks.json` | hooks |
| `settings(.local).json` | `~/.atomcode/`、`<cwd>/.claude/`、`<cwd>/.atomcode/` | 权限规则（Claude Code 兼容） |
| `.atomcode/search.toml` | 项目 | 搜索设置覆盖 |

指令合并：global → project → user，单文件上限 1 MB，后者优先级最高。

---

## 10. 鉴权：AtomGit 平台 OAuth

### 10.1 登录流程

```mermaid
sequenceDiagram
  participant C as atomcode
  participant B as Broker (ATOMCODE_PLATFORM_SERVER)
  participant U as 浏览器
  C->>B: GET /auth/login?provider=atomgit
  B-->>C: {login_url, state}
  C->>U: 打印 URL + 尝试打开浏览器（去掉 force_login=true）
  loop 每 2s（后台线程 spawn_poller）
    C->>B: GET /auth/check?state=…
    B-->>C: {valid: false|true}
  end
  Note over C: 主线程每 100ms poll stdin，裸 ESC(0x1B) 取消
  C->>B: GET /auth/token?state=…
  B-->>C: {access_token, refresh_token, token_type, expires_in, user{id,username,name,email,avatar_url}}
  C->>C: 写 auth.toml (0600, 原子替换, auth-refresh.lock)
  C->>C: telemetry.set_account_id + LoginSuccess{invite_code, install_uuid}（持久入队）
```

细节：

- **API 形状**：`start_login() -> LoginSession`；`LoginSession::{url, open_browser_best_effort, poll_once, spawn_poller, finish}`；CLI 便捷封装 `login(user_dir, tel)`。TUI 用 `poll_once` 自行控制节奏，以便穿插 UI 事件。
- **TLS 回退**：`start_login` 首次连接错误且端点受管时，强制 TLS1.2 重试；成功后 `latch_managed_tls12()`，进程内后续受管请求都走 1.2。
- **ESC 取消**：Unix 下用 `CbreakGuard`（RAII 切 termios 为非规范、无回显，Drop 必恢复）+ `poll(2)`；终端把转义序列（如方向键 `\x1B[A`）一次性写入，所以 32 字节读取能区分裸 ESC。stdin 非 tty 或 Windows 时退化为 sleep。
- 所有阻塞 HTTP 都在 `std::thread::spawn` 里执行再 `join`，避免在 tokio 运行时里调用 blocking reqwest 引发 panic；`LoginSession::drop` 也把 client 的析构放到线程里。
- 邀请码：登录成功事件携带 `telemetry::pending_invite`（安装时记录的邀请码 + install_uuid）。

### 10.2 凭据存储

`auth.toml`（TOML，`AuthInfo`）：

```toml
access_token = "…"
refresh_token = "…"        # 可选
token_type = "Bearer"
expires_in = 7200           # 可选，秒
created_at = 1760000000     # 获取时刻（unix 秒）；旧文件缺省 0
[user]
id = "…"
username = "…"
name = "…"                  # 可选
email = "…"                 # 可选
avatar_url = "…"            # 可选
```

`write_auth_file_secure`：确保父目录私有 → Unix 以 `O_CREAT|O_EXCL` + mode 0600 创建临时文件 → 写入 → `fsync` → `rename` → 再 `chmod 600`；Windows 用同目录 `NamedTempFile::persist`。所有写者都经 `with_auth_lock`（`auth-refresh.lock` 上的 fs2 排他锁）。

### 10.3 取有效令牌与刷新

```
get_valid_auth_session(user_dir) / get_valid_token(user_dir)
  auth = get_stored_auth()  — 不存在 → "Not logged in — please use /login first"
  if expires_in: now >= created_at + expires_in - 300 → refresh_auth_if_current
  elif created_at == 0 && refresh_token: 尝试刷新（旧文件无法判断过期）
  返回 ValidAuthSession{access_token, user_id}（同一快照，避免新 token 配旧 user）

refresh_auth_if_current(rejected_token, expected_user)
  with_auth_lock:
    重新读 auth.toml
    if expected_user 且 不一致 → "Login account changed — please retry"
    if 磁盘上 token != rejected_token → 别的进程已刷新，直接用
    POST /oauth/refresh {refresh_token}
    新 refresh_token 缺省沿用旧值；user 缺省沿用旧值
    save_auth_unlocked
```

`recover_auth_after_unauthorized(user_dir, rejected_token, expected_user_id)`：服务端 401 但本地时钟认为未过期时调用；锁 + 重读保证**刷新令牌在多个 AtomCode 窗口间只被消费一次**（刷新令牌可能轮换）。

错误分类 `classify_auth_recovery_error → AuthRecoveryFailureKind`：

| 情况 | 分类 |
|---|---|
| 无 refresh_token、2xx 但 body 不可解析 | `ReauthenticationRequired`（不可重试，避免对确定性坏响应死循环） |
| HTTP 408/425/429/5xx | `Transient` |
| 其它 4xx | `ReauthenticationRequired` |
| reqwest 超时/连接/请求/body/解码错误 | `Transient` |
| 其它（文件系统、账户不一致） | `Local` |

`logout`：文件不存在直接成功（不创建锁、不在只读 HOME 上失败）；否则加锁删除。核心层函数不打印任何东西，提示由前端负责。

### 10.4 其它凭据

| 登录 | 协议 | 存储 |
|---|---|---|
| OpenRouter（`/openrouter`） | OAuth PKCE（S256）：`openrouter.ai/auth?callback_url=…&code_challenge=…` → 本地 `127.0.0.1:<随机端口>` 回调取 `code` → `POST /api/v1/auth/keys` 换 key | key 写入 `[provider_accounts.openrouter]`；免费模型写入 `[models.*]` 并标 `origin = "openrouter-free"` |
| Grape | 设备码：`POST api/auth/device/start` → 用户在 `verification_uri_complete` 确认 → 轮询 `POST api/auth/device/token`（`grant_type=urn:ietf:params:oauth:grant-type:device_code`，429 退避），scope `atomcode.integration.v1` | `grape-auth.json`（0600）；`Connection.secret` 私有，只经 `bearer()` 给 HTTP 适配器，“永不打印或注册进 config” |
| SSH 私钥 | 显式 CLI 注册，隐藏输入口令，先试加载再持久化 | 注册表 `auth/ssh-keys.json`；口令存 OS keyring（service `ssh-agent-passphrase`）；解锁在隔离 worker 子进程（`__ssh-key-worker`）中调用系统 `ssh-add [-t lifetime]` |

OpenRouter `provision` 规则：账户 id 固定 `openrouter`，已存在只替换 key；带 `origin` 标记的免费模型集合由本命令“拥有”，重跑时整体替换（免费模型可能转为收费，保留旧的等于替用户保留账单）；无标记的条目属于用户，绝不改动——除非 OpenRouter 已完全下架该模型（`retired`）；默认模型仅在无默认或默认指向被删除的免费模型时调整；拉取到 0 个模型时只更新 key。免费模型排序会抓取 `openrouter.ai/discover` 页面的排名，失败则按上下文长度排序。

Grape 防御：服务器 URL 必须 HTTPS（loopback 可 HTTP）、≤2048 字节、不含 userinfo/query/fragment；授权回执严格校验（`device_code` 32–128 字节、`user_code` 9 字节且第 5 位为 `-`、`expires_in` 1..=600、`interval` 1..=60、验证 URL 必须是本服务器的 `api/auth/device/verify?user_code=…`）；响应体上限 1 MiB；读取凭据文件时先 `symlink_metadata` 防符号链接。

SSH agent 防御：`git_ssh/agent.rs` 首行注释“不要把解密后的身份发给环境变量随意指定的 agent”——Linux 上通过 `SO_PEERCRED` 校验 agent socket 对端进程（其它平台类似），`ssh-add` 只用系统固定路径（`/usr/bin/ssh-add`、`/bin/ssh-add`、Windows `System32\OpenSSH\ssh-add.exe`）。macOS 上读取 keyring 前 `disable_user_interaction`，且只在 worker 进程中做。

`dns.rs`：仅在 Linux 且检测到 Termux（`TERMUX_VERSION` 或 `$PREFIX` 指向 Termux）时为 reqwest 注入自定义解析器（musl 产物在 Android 上无法用 glibc 解析路径），“绝不选公共 DNS”。

---

## 11. CodingPlan 与 crypto overlay

### 11.1 四步流程（`setup::run`）

```mermaid
flowchart LR
  L[1 Login<br/>未登录则 OAuth] -->|失败| X1[整体失败<br/>其余步骤标 cascade]
  L --> C[2 Claim<br/>POST claim-v2<br/>Max→Pro→Lite 首个成功]
  C -->|duplicate=true| C2[视为 Skipped 继续]
  C -->|全部失败| X2[失败, 附各档尝试]
  C --> M[3 Models<br/>GET models-v3?plan_type=…<br/>写入 provider]
  C2 --> M
  M -->|空或失败| X3[失败]
  M --> S[4 Status<br/>GET status-v2<br/>仅警告]
```

| 端点（`ATOMCODE_CODINGPLAN_API_BASE` 下） | 用途 |
|---|---|
| `POST /coding-plan/claim-v2` body `{"plan_type":"Max\|Pro\|Lite"}` | 领取套餐 |
| `GET /coding-plan/models-v3?plan_type=` | 模型列表（`plan_available` 相对请求档位计算） |
| `GET /coding-plan/status-v2` | 套餐、额度窗口（`RateLimitWindow`） |
| `GET /coding-plan/usage` | 60 天用量（`/usage` 面板） |

所有请求 `bearer_auth(access_token)`，失败时同样走 TLS1.2 回退；401 映射为 `AuthExpired`（`is_auth_expired` 判断）供前端提示重新登录。每个出口发且只发一个 `TakeCodingplan{Success|Fail, error_kind, error_data}` 遥测事件。

### 11.2 写入 provider 的规则

- 写入前**删除所有已有 CodingPlan 前缀条目**（服务器是模型列表的权威）。
- 单模型 → `[providers.AtomGit]`；多模型 → `[providers.AtomGit-<display_model_name>]`（`/` → `-`）；若 `ModelEntry.provider_account` 非空则用该 key。
- `plan_available = false` 的高档位模型不注册（UI 以删除线展示）。
- `context_window` 下限 128 000（网关对部分模型保守报 64k）；更大的保留。
- `max_output_tokens` 优先于 `max_tokens`；0/缺省保持客户端默认。
- `supports_vision`：服务器显式 `Some(false)` 是权威退出，即使模型名看起来支持视觉。
- `reasoning_effort_levels`：非空服务器声明权威，空列表回落内置表。
- `base_url` 缺省用 `ATOMCODE_CODINGPLAN_LLM_BASE_URL`；协议缺省 `openai`。
- 默认模型策略 `DefaultModelPolicy`：交互式 `/login` 用 `AdoptServerDefault`（重置为服务器首个模型）；daemon/WebUI 后台跨客户端同步用 `PreservePrevious`（别的客户端触发的刷新不能改掉本客户端正在用的模型）。合法的非 CodingPlan 默认始终保留。
- 读取侧折叠：这些条目共享一个网关 + OAuth 签名，`logical_accounts` 把它们按协议折叠为 `AtomGit` / `AtomGit-anthropic` / `AtomGit-ollama` 三个合成账户，与新 schema 下 `/login` 写入的 id 一致，因此重登是无操作迁移。
- `merge_successful_config` 把成功结果合并进最新磁盘配置（与 `ConfigStore` 配合，避免覆盖并发修改）。
- `sync_marker`：成功后写 `codingplan_sync.json`；tuix 的漂移监视器在 >24h 后对比服务器列表，提示“列表有变化，请重新 /codingplan”。任何读失败都视为“从未同步”。

### 11.3 签名与 crypto overlay

```rust
pub trait RequestSigner: Send + Sync {
    fn sign(&self, req: SignInput<'_>) -> Result<SignOutput, SignError>;
    fn algorithm_version(&self) -> u8;
}
pub struct SignInput<'a> {
    pub method: &'a str, pub path: &'a str, pub body: &'a [u8],
    pub oauth_token: &'a str, pub user_id: &'a str,
    pub timestamp_unix: u64, pub nonce: [u8; 16],
}
pub struct SignOutput { pub headers: Vec<(&'static str, String)> }
pub enum SignError { Unavailable, Derive(String) }
```

| 构建 | `signer()` | `signer_available()` |
|---|---|---|
| 开源（feature 关） | `UnavailableSigner`（`sign` 恒 `Err(Unavailable)`，版本 0） | `false` |
| feature 开 + 公共 stub | `RealSigner`，但 `ALGORITHM_VERSION == 0` → 进入前拒绝，不会触发 stub 里的 `unreachable!` | `false` |
| 官方构建（`build-official.sh` 用私有 crate 整体覆盖目录） | `RealSigner` → `atomcode_codingplan_crypto::sign_v1(method, path, body, token, user_id, ts, nonce, CARGO_PKG_VERSION)` | `true` |

stub 本身：无依赖、`#![deny(unsafe_code)]`、`ALGORITHM_VERSION = 0`、`sign_v1` 签名与私有版本一致只为通过类型检查。stub 的 `Cargo.toml` 刻意不写 `[profile.release]`（覆盖进工作区后非根成员的 profile 会被忽略并告警）。

网关判定：`is_atomgit_gateway(base_url)` 委托 `endpoints::is_codingplan_llm_gateway`；`canonical_chat_completions_path` 生成签名用的规范路径。签名“仅对厂商网关主机、仅在官方构建”生效——开源构建访问 CodingPlan 网关时 `SignError::Unavailable` 由上层转成用户可读错误（待确认具体文案位置）。

---

## 12. 错误语义汇总

| 场景 | 行为 |
|---|---|
| `config.toml` 某个 `[providers.x]` 非法 | 隔离该段，其余照常；诊断上报；保存时原样写回 |
| `deny_unknown` 段出现未知键 | 该段解析失败（宽容路径下作为诊断） |
| `resolve_model` 找不到/不合法 | `anyhow` 错误，文本不含密钥 |
| `ConfigStore::update_if_revision` 冲突 | 返回冲突，调用方重读/提示 |
| 调度任务 id 含 `/`、`\`、`..` 或非 `[A-Za-z0-9._-]` | `InvalidInput`（防路径穿越）；损坏的 JSON 在 `list` 中被跳过 |
| 令牌过期且刷新失败 | `Token expired and refresh failed: …` |
| 账户在刷新期间被切换 | `Login account changed — please retry the request` |
| `auth.toml` token/user 为空 | `Invalid auth.toml — please use /login first` |
| CodingPlan 401 | `AuthExpired`，report 中 `auth_expired = true` |
| `ProviderBook` 业务拒绝 | `BookError`（不含人类文案，由各前端翻译） |

---

## 13. 测试与判据

- config：`tests/config_store.rs`（锁、CAS、原子写）、`reasoning_budget.rs`、`search_settings.rs`（项目覆盖、边界钳制）、`unified_prompt.rs`；`mod.rs` 内联测试 `tolerant_load_skips_only_the_invalid_provider`、`legacy_dead_keys_still_parse`、`seed_*`、`migrate_*`、`codingplan_flat_providers_fold_into_grouped_accounts`、`resolve_model_errors_are_secret_safe`；`lsp_registry` 测试保证新增选项不改变既有形状、拼写错误的枚举值报错。
- endpoints 测试使用 `ATOMCODE_TEST_EP_*` 私有变量验证“整体 URL 覆盖/列表/布尔”解析。
- auth：`interpret_check`、`classify_input`、`classify_auth_recovery_error` 都是纯函数单测；OpenRouter 的 `parse_code_from_request_line`、`select_top_free_models_ranked`、`provision` 有大量用例。
- codingplan：`setup.rs` 中 ~2800 行测试覆盖 models-v3 真实 payload 反序列化、128k 下限、effort 列表权威性、默认模型两种策略、前缀折叠。
- 测试都不访问网络；需要 home 的用 `tempfile` 隔离。

---

## 14. 设计要点与陷阱

1. **单一解析边界**：所有“模型 → 端点”都经 `resolve_model`，新旧 schema 只在投影处并存，调用方永远只见 `ResolvedModelConfig`。
2. **保留用户文件**：类型化 `Config` 只用于“决定写什么”，真正写入是文档补丁；整体序列化仅在少数路径（首次生成、迁移）使用，并会附带隔离段与帮助注释。
3. **宽容加载但不丢数据**：坏段隔离 + 原样写回，比“报错拒绝启动”或“静默丢弃”都好。
4. **发行版切换只改两文件**：`distribution.rs` + `endpoints.rs`；但“识别历史数据”的常量（`AtomGit` 前缀）刻意不放在可替换文件里。
5. **生效策略显式化**：每个设置声明何时生效，UI 可以准确告诉用户“下次启动生效”。
6. **凭据类型化**：`ProviderHeaders`/`ResolvedModelConfig`/Grape `Connection` 都在类型层面阻止打印密钥；ADR 0017 进一步提议 `Secret` 类型 + `Serialize` 打码（**尚未实现**）。
7. **跨进程刷新令牌**：锁 + 重读 + “磁盘 token ≠ 被拒 token 则直接采用”，避免多窗口重复消费轮换的 refresh token。
8. **陷阱**：`${VAR}` 展开目前有两份实现（config 与 MCP），ADR 0017 计划收敛；环境变量 `ATOMCODE_TRUSTED_HOSTS` 是替换不是追加；`ATOMCODE_REQUEST_USER_INPUT` 空值即关闭；`retry_max_attempts` 是总次数而 `upstream_retry_max_attempts` 是“重试次数”，语义不同。
9. **ADR 0018**：所有配置/环境变量读取应在 Host 层；现状 capabilities 仍多处读 `ATOMCODE_HOME`，是已知差距。ADR 0028：调度服务独立成 `atomcode-schedule`（见 51 篇），config 里的 `schedule.rs` 是其 JSON 定义的底层存储。

---

## 15. 对 OpenTMD（Go）可借鉴之处

| AtomCode 做法 | OpenTMD 现状 | 建议 |
|---|---|---|
| `ConfigStore`：锁文件 + sha256 revision + CAS + 原子替换 | `internal/config` 直接读写 TOML | 增加 `config.toml.lock`（`flock`）与 `os.Rename` 原子替换；为 daemon/TUI 并发写提供 `UpdateIfRevision` |
| 文档补丁保留注释（`toml_edit`） | 序列化整体覆盖 | Go 侧可用 `github.com/pelletier/go-toml/v2` 的 unstable AST 或自写行级补丁，至少对 `/config set` 保持注释 |
| 宽容加载 + 坏段隔离写回 | 解析失败即报错 | 对 `[providers.*]` 逐段解码，失败段保留原文 |
| `settings.rs` 目录 + `ApplyPolicy` | 设置分散 | 建一张 `[]SettingSpec{ID, Path, Kind, Min, Max, Apply}`，同时驱动 `/config`、`/help`、agent 可读的设置说明；排除凭据字段 |
| preset 表 + api_key 解析链（`$VAR`、裸变量名、按协议回落） | provider factory 支持 OpenAI 兼容 / Ollama | 引入 preset id → base_url/协议/key env 表，统一 `ResolveModel()` 边界，`String()` 方法打码密钥 |
| `distribution`/`endpoints` 集中 + env 整 URL 覆盖 | 常量分散 | 建 `internal/distribution` 包集中 `OPENTMD_HOME`、端口、URL，便于私有化部署 |
| sudo 感知 home | `os.UserHomeDir()` | root 且 `SUDO_USER` 存在时用 `user.Lookup` 取调用者 home |
| OAuth 凭据 0600 + 原子写 + 刷新锁 + “磁盘 token 已变则采用” | `opentmd login` 存凭据 | 刷新路径加 `flock`，401 时重读再刷新，避免多实例竞态 |
| 错误分类 Transient / Reauth / Local | — | 刷新失败按 HTTP 状态分类，决定重试还是提示 `opentmd login` |
| 签名能力 trait + 开源 stub + 构建期 overlay | — | 若需私有签名，可用 Go build tag（`//go:build official`）提供 `Signer` 实现，开源版返回 `ErrUnavailable` |
| PKCE + 本地 loopback 回调 | — | 接入 OpenRouter 等时复用：`net.Listen("tcp","127.0.0.1:0")` |
| `origin` 标记“本命令拥有的条目” | — | 自动生成的 provider/模型加 `origin` 字段，重跑只替换自己拥有的部分 |
