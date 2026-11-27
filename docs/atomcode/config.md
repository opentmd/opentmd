# 配置系统

> 配置分两半：**行的配置树**（这个 agent 装了什么）与 **磁盘 `config.toml`**（这台机器上这个产品怎么跑）。前者由 plexus 的 `ConfigTree` 管，后者由 `atomcode-config` 管。两者的共同约束：凭据不进树，产品目录名只在宿主解析。

## 1. 两个配置面

| 面 | 载体 | 操作者 | 内容 |
|---|---|---|---|
| 配置树 | `ConfigTree`（内存，四层叠加） | Product / 用户 patch / Host | 开哪些行、行的参数、round 上限、压缩阈值、工具集 |
| 磁盘配置 | `config.toml` | 人 / 前端面板 | provider 账号与模型、执行模式、工具策略、技能目录、网络、遥测、LSP/DAP、调度 |

### 1.1 配置树的四层叠加

```text
内置 bundle（bundle.rs 的 INFRA + DEFAULTS + 一个 _APP 前端行）
  → $ATOMCODE_HOME/profiles/*.toml
    → harness.patch.toml
      → 命令行 overlay
```

操作词汇只有四个：`insert` / `patch` / `remove` / `disabled`（见 [assembly.md](assembly.md) §1.2）。行名是公开地址，改名等于破坏兼容。

三件必需品：`--dump-config`（这棵树现在长什么样）、`--audit`（这棵树有什么问题）、`describe_self`（模型自己怎么描述这棵树）。

## 2. `atomcode-config` 的模块

入口 `crates/atomcode-config/src/lib.rs`，依赖只有 `atomcode-i18n` + serde/toml/anyhow——所以**每一层都能读 config.toml**，不需要依赖运行时或驱动。

| 模块 | 职责 |
|---|---|
| `config/` | `Config` 与全部子配置、加载/保存、路径 |
| `distribution.rs` | **这个构建在本机占用的所有名字**：配置目录、端口、可执行名、自更新临时文件 |
| `endpoints.rs` | **这个构建会连的所有地址**，每个都可被环境变量覆盖，默认值是今天的值 |
| `proxy.rs` | `[network.proxy]` 类型 + 进程环境代理策略；由拥有 HTTP 的 crate 各自应用到 reqwest builder |
| `tls.rs` | TLS 版本策略（进程级 env 上限 + 端点级第一方回退闩锁） |
| `store.rs` | `config.toml` 的**事务性、跨进程安全**访问：`ConfigStore`、`ConfigSnapshot`、`ConfigRevision`、`ConfigCommit` |
| `document.rs` | 宿主替库保管的文档：读，且**一步内编辑**——用于持密、可能加密、可能在别处的配置 |
| `settings.rs` | 可安全编辑的非 provider 设置目录（`describe_catalog`） |
| `provider_edit.rs` | 把账号/模型写进配置**文档**而不扰动人的其余内容 |
| `provider_book.rs` | 增删改账号与模型的**决定**（终端与网页共问这一处） |
| `changelog.rs` | 每个版本改了什么（编译进 `CHANGELOG.md`）、本次启动是否是升级后第一次 |
| `system_proxy.rs` | OS 系统代理解析（Windows ProxyServer/ProxyOverride、macOS `scutil --proxy`）→ 规范的 `HTTP(S)_PROXY` / `NO_PROXY` |
| `schedule.rs` | 本地定时任务模型、文件存储、下次运行计算 |
| `lsp_registry.rs` | `LspServerConfig` 类型（运行在 `capabilities::codeintel::lsp`） |
| `mode_models.rs` | 执行模式 → 模型绑定 |
| `vision_preprocessor.rs` | 图片预处理器配置 |
| `provider_headers.rs` | 额外请求头的序列化形态 |
| `util.rs` | home 目录解析、vision 启发式等叶子助手 |

### 2.1 为什么 `distribution.rs` 与 `endpoints.rs` 各是一个模块

`distribution.rs:1-40` 讲得很直白：这些名字是**互相看不见的 crate 之间的共享契约**，以前靠复制字面量维护，于是——

- daemon 端口写了两遍（daemon 的 `DEFAULT_PORT` 与 cli 的 clap `default_value`）；
- 三个自更新临时文件名写了三处（updater 创建、uninstaller 扫描、`uninstall.sh`/`uninstall.ps1` 清理）；
- 发布资产名在一个函数里拼、在另一个地方用模式匹配，必须一致，否则过期下载永远清不掉；
- uninstaller 的"是不是我们的进程"过滤器硬编码了两个可执行名，和 `[[bin]] name` 没有连接。

所以这些值集中一处。现状：`PROJECT_DIR_NAME`（= `HOME_DIR_NAME`）、`DAEMON_PORT = 13456`、`WEBUI_PORT = 13457`（故意不与 daemon 共用）。

**换名/换地址的能力**：内部构建要与公开版在同一台机器上共存时，替换 `distribution.rs` 与 `endpoints.rs` 就能整体重定向，而不是逐文件改（一个 fork 改 ~240 个文件的教训写在 `product_dirs.rs:1-16`）。

## 3. 产品目录：宿主交进来的数据

`ProductDirs`（`crates/atomcode-capabilities/src/product_dirs.rs`）只装两样东西：用户级树（`~/.atomcode` 或人把它搬走后的位置）与每个项目下的目录名（`<project>/.atomcode`）。

规则（同一个文件头）：

- 库（kernel / capabilities / coding / harness 行 / review / auth / codingplan / tui）**不写 `.atomcode` 字面量、不读 `ATOMCODE_HOME`**，只接收 `ProductDirs`；
- 解析环境的只有宿主：`atomcode_coding::config::product_dirs_from_env()`（本产品还构造 `ProductDirs::new(Config::config_dir(), distribution::PROJECT_DIR_NAME)`）；
- harness 行经 `product-dirs` 缝取（`atomcode_harness::product_dirs(ctx)`）；
- **忘记传**是编译错误，而不是静默从别处读。

为什么做到这一步：以前下游 fork 改名要改 ~240 个文件，且每次合上游都要重改；外部程序想搬目录只能给每个入口设 `ATOMCODE_HOME`，而漏了一个入口就会从错误的树里读登录状态，把已登录的人告诉成未登录。

门禁：`gates/product-dir.sh`，基线 **0**。

## 4. `config.toml` 的顶层结构

`Config`（`crates/atomcode-config/src/config/mod.rs:623`）顶层字段（节选，均为可选并有默认）：

| 键 | 内容 |
|---|---|
| `default_model` | **规范选择**（新 schema）：指向一个 `[models.<id>]` |
| `default_provider` | 旧选择（`[providers.*]` 的键）；`default_model` 胜 |
| `models` | `[models.<id>]` 模型档案：`account`、`model`、可选 `context_window` / `max_tokens` / `supports_vision` / `reasoning_effort` / `capable_model` / `note` |
| `provider_accounts` | `[provider_accounts.<id>]` 账号：`provider`、`api_key`、`base_url`、可选 `headers` |
| `providers` | 旧式扁平 provider（`type`、`model`、`api_key`、`base_url` …） |
| `evaluator_provider` | 判断 `/goal` 是否达成的模型（缺省回退 `default_provider`） |
| `modes` | 执行模式 → 模型绑定 |
| `skills` | `extra_dirs` 等 |
| `compaction` | 压缩阈值/保留预算 |
| `goal` | `[goal.recovery]`（重试次数、总时长、退避）、`long_wait` |
| `tools` | `todo` / `atomgit` / `output` / `mcp` / `search` / bash 文件遍历 / 超时 / 条目上限 |
| `subagents` / `team` | 子 agent 并发与回合上限；团队成员上限 |
| `quality` | 交付质量检查（与审批模式无关，ADR-0030） |
| `notifications` | 任务完成通知策略与平台回退 |
| `network` | 所有出站 HTTP 客户端共享的网络行为（含代理、TLS） |
| `telemetry` | 遥测（缺失 = 待同意） |
| `auto_update` | 每小时轮询新版本并暂存，下次启动应用 |
| `lsp` / `dap` | 语言服务器 / 动态调试配置 |
| `datalog` | 每回合数据日志 |
| `default_workdir` | daemon 的默认工作目录（`/cd` 的 `set_default` 写入；TUI 不读不写） |

两条 schema 迁移规则：

- `default_model` 优先于 `default_provider`；只有旧式的配置**照旧能用**，不需要迁移；
- `[providers]` 是 legacy 扁平格式，`[provider_accounts]` + `[models]` 是新格式；两者可共存，新格式为空时按旧格式解析。

### 4.1 凭据的写法

- `api_key` 可以写成 `${VAR}`，由解析阶段展开；
- `headers` 可以仅靠请求头认证（空 API key 合法），但**头值就是秘密**；
- 配置里出现的凭据只在宿主层解析，不进入配置树、不进入 `describe_self`。

## 5. 谁向模型描述配置

规则（`AGENTS.md` + `capabilities` 的注释）：`describe_self` 的每一句都由**实现那件事的行**（或读 patch/flag 的启动器）经 `self_knowledge::describes` / `describes_live` 登记。

| 描述内容 | 由谁登记 |
|---|---|
| 会话在哪、怎么继续 | `session-native` 行 |
| SKILLS / MCP | `skills-host` / `mcp-host` 行 |
| `/model` 的能力 | `model` 行 |
| `config.toml` 的说明 | `coding/src/config.rs::describe_config_file`，由 `config-file` 行登记 |
| 可安全编辑的设置目录 | `atomcode_config::settings::describe_catalog` |

`describe_config_file`（`crates/atomcode-coding/src/config.rs:524`）实际告诉模型的东西包括：文件路径、这份 runtime 是在构建时读的（**不 watch**，编辑要等新 runtime）、`default_model` → `[models.<id>]` → `account` → `[provider_accounts.<id>]` 的解析链、legacy 形态、`${VAR}` 展开、`capable_model` 的分层（最低档给 `task`/`team` 的快模型，最高档给强模型）、`response_header_timeout_secs` 与 `ATOMCODE_RESPONSE_HEADER_TIMEOUT_SECS`、`[skills] extra_dirs` 的优先级与安全边界、`evaluator_provider`、`[goal.recovery]` 的默认值等。

`settings::describe_catalog`（`config/src/settings.rs:64`）刻意**不含** model / provider / account / endpoint / 凭据，并在输出里明说这一点。

## 6. 安全与编辑模型

| 场景 | 机制 |
|---|---|
| 并发写 `config.toml` | `ConfigStore`：事务性、跨进程安全，用快照/修订/提交三元组做乐观并发 |
| 保留人的注释与顺序 | 所有写入都是**打补丁文档**（`document.rs` + `provider_edit.rs`），不是重写整个文件 |
| 持有秘密的配置 | `DocumentStore`：由宿主保管，可能加密或放在别处 |
| 两个前端同一手势 | `provider_book` 集中决定，前端只负责措辞 |
| 拒绝 | `BookError`，措辞由各自文案表决定 |

## 7. 环境变量

| 变量 | 作用 |
|---|---|
| `$ATOMCODE_HOME` | 用户级数据树（只在宿主解析） |
| `ATOMCODE_RESPONSE_HEADER_TIMEOUT_SECS` | HTTP 响应头等待的兜底值（配置项未设时） |
| `NO_TELEMETRY` / `--no-telemetry` | 关闭遥测 |
| 端点覆盖变量 | 见 `endpoints.rs`，每个地址一个 |
| `ATOMCODE_TURN_MAX_ROUNDS` 等 | 见各行的 `describe_config_file` / 行配置 |

## 8. 加一个配置项的正确姿势

1. 想清楚是**行配置**（这棵树装了什么，patch 面）还是**磁盘配置**（这台机器怎么跑，`config.toml`）——大部分"开关"属于前者。
2. 磁盘配置：在 `config/` 下加类型并给默认值，`#[serde(default)]` 保证旧文件可读；需要 `skip_serializing` 手工写段落的照现有例子（`datalog`、`notifications`、`network` 都是这么做的）。
3. 若要能被安全编辑，加进 `settings.rs` 的 `SETTINGS` 目录，测试断言目录与实际可编辑面一致。
4. 若模型需要知道它，在实现那件事的地方登记 `self_knowledge`，而不是在 `self_knowledge` 里加一个 if。
5. 若涉及名字或地址，加进 `distribution.rs` / `endpoints.rs`，不要在别处复制字面量——`gates/product-dir.sh` 与分层门禁会盯着。
