# 配置系统

## 概述

配置系统位于 `internal/config/`，负责全局配置文件的读写、Provider 预设管理、目录初始化。项目级配置由 `internal/project/` 管理。

## 全局配置路径

```bash
~/.opentmd/config.toml
```

## 默认配置结构

```toml
[default]
provider = "deepseek"
model = "deepseek-chat"

[providers.deepseek]
base_url = "https://api.deepseek.com"
api_key = ""

[providers.openai]
base_url = "https://api.openai.com/v1"
api_key = ""

[session]
persist = true

[tui]
theme = "dark"
stream = true
language = ""      # "" 跟随用户 | "zh" | "en"

[agent]
max_iterations = 0
repeat_stop_rounds = 6

[permissions]
allow = []
deny  = []

[quality]
commands = []

[network]
proxy = ""

default_workdir = ""

[setup]
completed = false
```

> 完整字段、默认值与 `[lsp.*]` 见 [配置指南 — 配置项说明](../user-guide/configuration.md#配置项说明)。

## 核心类型

### `Config` 结构体 (config.go)

```go
type Config struct {
    Default struct {
        Provider string `toml:"provider"`
        Model    string `toml:"model"`
    } `toml:"default"`
    Providers map[string]ProviderConfig `toml:"providers"`
    Session   struct { Persist bool } `toml:"session"`
    TUI struct {
        Theme    string
        Stream   bool
        Language string
    } `toml:"tui"`
    Agent struct {
        MaxIterations    int `toml:"max_iterations"`      // 0 = 不限制
        RepeatStopRounds int `toml:"repeat_stop_rounds"`
    } `toml:"agent"`
    Permissions struct { Allow, Deny []string } `toml:"permissions"`
    Quality     struct { Commands []string } `toml:"quality"`
    Network     struct { Proxy string } `toml:"network"`
    LSP         LSPConfig `toml:"lsp"`
    DefaultWorkdir string `toml:"default_workdir"`
    Setup struct { Completed bool } `toml:"setup"`

    // envKeys 记录来自环境变量的 API Key，Save 时跳过，不落盘（unexported）。
    envKeys map[string]string
}

type ProviderConfig struct {
    BaseURL string `toml:"base_url"`
    APIKey  string `toml:"api_key"`
}
```

## Provider 预设

| Provider | 标签 | 默认模型 | 需 API Key |
|----------|------|----------|-----------|
| deepseek | DeepSeek | deepseek-chat | ✅ |
| openai | OpenAI | gpt-4o | ✅ |
| claude | Claude (via OpenRouter) | anthropic/claude-sonnet-4 | ✅ |
| glm | GLM (智谱) | glm-4-plus | ✅ |
| qwen | Qwen (通义千问) | qwen-max | ✅ |
| ollama | Ollama (本地) | llama3.2 | ❌ |

所有 Provider 使用 OpenAI 兼容接口，通过 `deepseek` 包统一调用。

### API Key 来源

`config.Load()` 在解析 TOML 后按以下顺序补全空 key：

| Provider | 环境变量 |
|---|---|
| deepseek | `DEEPSEEK_API_KEY` |
| openai | `OPENAI_API_KEY` |
| claude | `OPENROUTER_API_KEY`、`ANTHROPIC_API_KEY` |
| glm | `GLM_API_KEY`、`ZHIPU_API_KEY` |
| qwen | `DASHSCOPE_API_KEY`、`QWEN_API_KEY` |
| openrouter | `OPENROUTER_API_KEY` |

- 环境变量只合并到**内存配置**，`Save()` 不会回写；config.toml 权限固定为 `0600`
- CLI `/config`、daemon `/config` 只显示掩码或 configured 状态，不输出明文 key
- 完整的外部凭据库（OS keychain / 独立 auth.toml）尚未实现，当前仍是 0600 的 config.toml

### Provider 探测（`opentmd config test`）

`internal/provider/probe.go` 对 `base_url + /chat/completions` 发一个 `max_tokens=1` 的最小请求：

| 结果 | 含义 |
|---|---|
| `reachable` | 端点与 key 可用 |
| `key_rejected` | 401/403 |
| `payment_required` | 402 |
| `model_missing` | 400/422 且错误体提到 model |
| `wrong_path` | 404（自动尝试补 `/v1` 后仍 404） |
| `rate_limited` | 429（保留 Retry-After） |
| `unreachable` | 网络错误 |
| `error` | 其他状态码 |

`opentmd config test` 打印 provider/model/base_url/status/HTTP/Retry-After，非 `reachable`/`rate_limited` 时以非零退出。

## 全局目录布局

首次运行 `opentmd` 时由 `config.Ensure()` 自动创建：

```bash
~/.opentmd/
├── config.toml     # 主配置
├── OPENTMD.md      # 全局指令（可选，注入 system prompt）
├── mcp.json        # MCP 服务器配置
├── hooks.json      # Hooks 配置
├── sessions/       # 会话存储
├── plugins/        # 插件目录
├── skills/         # 全局 Skills（*/SKILL.md）
│   └── example/
│       └── SKILL.md
├── agents/         # 全局自定义 Agents（*.md，可选）
└── rules/          # 全局 Rules（**/*.md，可选）
```

## 项目目录布局

进入项目运行 `opentmd` 时由 `project.Ensure()` 自动创建：

```bash
<project>/
├── OPENTMD.md               # 项目指令（可选，大小写不敏感）
├── .opentmd.user.md         # 个人指令（gitignore，不提交）
├── .mcp.json                # 项目 MCP（可选，gitignore）
├── .hooks.json              # 项目 Hooks（可选，gitignore）
└── .opentmd/
    ├── skills/              # 项目 Skills
    ├── agents/              # 项目自定义 Agents（默认生成 reviewer.md）
    ├── rules/               # 项目 Rules（默认生成禁用的 example.md）
    ├── local/               # 本地缓存（gitignore）
    ├── mcp.json             # 项目 MCP 备选路径
    ├── hooks.json           # 项目 Hooks 备选路径
    └── graph.gob            # Go 代码图谱缓存（自动生成）
```

### 配置加载优先级

| 类型 | 全局 | 项目 |
|------|------|------|
| 指令 | `~/.opentmd/OPENTMD.md`（可选） | `OPENTMD.md` / `CLAUDE.md`（大小写不敏感，可选） |
| Skills | `~/.opentmd/skills/` | `.claude/skills/`、`.opentmd/skills/`、`.atomcode/skills/`（含上级目录） |
| Agents | `~/.opentmd/agents/` | `.claude/agents/`、`.opentmd/agents/`（含上级目录） |
| Rules | `~/.opentmd/rules/` | `.claude/rules/`、`.opentmd/rules/`（含上级目录） |
| MCP | `~/.opentmd/mcp.json` | `.mcp.json` 或 `.opentmd/mcp.json` |
| Hooks | `~/.opentmd/hooks.json` | `.hooks.json` 或 `.opentmd/hooks.json` |

同名 Skill / Agent / Rule 以**更靠近工作目录**的定义为准；同一目录层级 `.opentmd` 优先于 `.claude`。Rule 以相对路径为名，设 `disabled: true` 可屏蔽上级同名 Rule。

## 关键函数

| 函数 | 模块 | 功能 |
|------|------|------|
| `Ensure()` | config | 创建 `~/.opentmd` 及默认文件 |
| `Load()` | config | 加载配置文件 |
| `Save()` | config | 保存配置文件 |
| `SetAPIKey()` | config | 设置 Provider API Key |
| `MarkSetupCompleted()` | config | 标记向导完成 |
| `NeedsWizard()` | config | 判断是否需启动向导 |
| `ActiveProvider()` | config | 获取当前活跃 Provider |
| `Ensure(workDir)` | project | 创建项目 `.opentmd/` 布局 |
| `LoadContext(workDir)` | project | 加载全局/项目/用户指令 |
