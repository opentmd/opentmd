# CLI 与宿主（atomcode-cli）

> `atomcode` 二进制是**宿主**：读配置、选 profile、挂 UI 行、起 `App`、管信号与退出码、持有磁盘会话与租约、调度、自更新、遥测、鉴权。它同时实现宿主控制契约（`HostControl`），并把 ACP 作为 stdio 前端挂出来。

入口：`crates/atomcode-cli/src/main.rs`（6692 行），`lib.rs` 只暴露测试需要的模块。

## 1. 顶层子命令（26 个）

定义在 `main.rs:780-947`（`#[derive(Subcommand)] enum Commands`），分发在 `main.rs:1940-2396`，末臂落到 `// Default: start TUI`（`main.rs:2398`）。

| 子命令 | 用途 |
|---|---|
| `import` | 查看/导入其它 AI agent 留下的资产（只读，除非 `--apply`） |
| `browser` | 配置外部隔离 browser MCP |
| `cloud` | 启用/禁用/诊断华为云沙箱集成 |
| `grape` | 连接 GRayE 后经原生工具查询/转交任务 |
| `git-auth` | 诊断本地 Git 认证（不取凭据、不联网） |
| `login` / `logout` / `status` | AtomGit OAuth + 领取 CodingPlan 模型 |
| `resume [session]` | 按 id/名字恢复（默认开 TUI；带 `-p` 转 headless） |
| `upgrade` / `rollback` | 原地升级 / 回滚到 `.bak` |
| `codingplan` | （隐藏）`login` 的别名 |
| `review` | 审 diff，输出结构化结论后退出 |
| `mcp` / `lsp` | 管理 `.mcp.json` / 诊断语言服务器 |
| `daemon` | 启动 HTTP daemon |
| `webui` | 进程内起本地浏览器 webui |
| `telemetry` | 遥测控制 |
| `plugin` | 管理 skill/command 插件（与 TUI `/plugin` 同一目录） |
| `uninstall` | 卸载（二进制/PATH/数据） |
| `setup` | 检查项目能力并按确认安装可选工具 |
| `hooks` | hooks list/test/enable/disable |
| `schedule` | 本地定时任务 |
| `completion` | shell 补全脚本 |
| `__askpass` | （隐藏）sudo/ssh 的 askpass 助手 |
| `acp` | （隐藏）以 ACP agent 身份跑 stdio，stdout 专用于 JSON-RPC |

嵌套子命令枚举也都在 `main.rs`：`HookCommands`（1052）、`PluginCli`（1068）、`MarketplaceCli`（1098）、`McpCli`（1116）、`TelemetryAction`（1168）、`CompletionCommand`（949）；其余来自各自模块（`browser_cmd::BrowserCli`、`cloud_cmd::CloudCli`、`grape_cmd::GrapeCli`、`git_auth_cmd::GitAuthCli`、`lsp_cmd::LspCli`、`schedule_cmd::ScheduleCli`、`review::ReviewArgs`）。

## 2. 顶层启动参数

`struct Cli`（`main.rs:600-770`）：

| 类别 | 参数 |
|---|---|
| 输入 | `-p` / `--prompt`、`--prompt-file`（由 `ArgGroup "headless_input"` 互斥约束，`main.rs:595-599`） |
| 会话 | `-c` / `--continue`、`--resume <ID_OR_NAME>`（与 `--continue`、`--ephemeral` 互斥）、`--ephemeral` |
| 模型 | `--provider`、`--model`、`--lang` |
| 配置 | `--config <PATH>`、`--seed-config <PATH>`、`-C` / `--dir` |
| 系统提示 | `--system-prompt`、`--system-prompt-file`、`--append-system-prompt`、`--append-system-prompt-file` |
| 追加指令 | `--follow-up <PROMPT>`、`--follow-up-new-file <PATH>` |
| 行为 | `--no-tools`、`--no-review`、`--require-approval-hook` |
| 输出 | `--output-format {text|jsonl}`（`HeadlessOutputFormat`，`main.rs:772-777`） |
| 终端 | `--tui`、`--mascot`、`--theme`、`--probe-terminal`、`--no-mouse`、`--audit`（`requires = "tui"`）、`--demo`（`requires = "tui"`） |
| 安全 | `-y` / `--dangerously-skip-permissions`、`--no-telemetry`（global） |
| 其他 | `-v` / `--verbose`、`--dev` |

**不存在**的三个常见猜测：`--ui`（UI 由 `--tui` 加 `[ui]` 配置表达）、`--print`（长选项是 `--prompt`）、`--headless`（headless 由 `-p` / `--prompt-file` 隐含）。

### 2.1 headless 分支

`static HEADLESS_MODE: AtomicBool`（`main.rs:65`）让启动错误、panic hook、顶层错误路径跳过 TUI 清理。主判定：

```rust
let is_headless = cli.prompt.is_some() || cli.prompt_file.is_some();   // main.rs:2499
```

只有交互模式才校验终端（`main.rs:2500-2502`）；随后按 `is_headless` 分岔：审批驻留、后续建议、后台唤醒、provider 引导（`ProviderBootstrap::Required` vs `interactive_provider_bootstrap`）、是否建 TUI 前端、`spawn_native_cli_runtime(..., !is_headless, !is_headless, ...)`（`main.rs:2609-2656`）。

运行期二分在 `main.rs:2748-2752`：

- headless：`run_native_headless`（`main.rs:3547-3577`）/ `run_native_headless_detailed`（`3579-4095`）；
- TUI：`atomcode::tui_front::run(...)`（`main.rs:2992`），stderr 先重定向到日志文件（`main.rs:2896`）——全屏 UI 持有屏幕，写 stderr 会破坏显示。

`--tui --audit` 与 `--tui --demo` 在 `main.rs:1779-1820`，`--probe-terminal` 在 `1822-1852`。

## 3. 作为 Host 的装配

唯一装配入口是 `spawn_native_cli_runtime`（`main.rs:3373-3500`），调用点两处：主路径 `main.rs:2643`、`/bg` 后台会话重装配 `main.rs:2967`。

```text
cli 读配置 ─► atomcode_coding::prepare_from_config(cfg)      // main.rs:3448 → parts.rs:439
               │  再按驱动差异覆盖：no_tools / subagents / session /
               │  rate_limit_source / review_delegate / front_end
               ▼
        CodingRuntimeStart { agent, prepare,
                             provider_factory: daemon::coding_provider_factory(),
                             plugin_hooks: daemon::installed_plugin_hook_source(),
                             image_preprocessor }              // main.rs:3477-3491
               ▼
        CodingRuntime::start_with_session_lease / start_with_bootstrap
                                                             // main.rs:3492-3497
```

注意 CLI **不直接**调 `atomcode_coding::prepare` 或 `runtime::mount`——它只经 `prepare_from_config` + `CodingRuntime::start_*`；真正的两阶段在 coding 内部（`runtime.rs:3786-3837`）。

`provider_factory` 与 `plugin_hooks` 从 daemon crate 借来，因为两者共用同一条装配路径。

## 4. 宿主控制适配器

`crates/atomcode-cli/src/host.rs` 是 `HostControl` 后面的适配器（文件头 `host.rs:1-13` 明确写了这一点）：

| 函数 | 位置 | 用途 |
|---|---|---|
| `connect(...)` | `host.rs:173-184` | 建立 `HostConnection` |
| `connect_screen(...)` | `host.rs:194-203` | 全屏 UI 版，多问一次 `Readiness` |
| `attach(...)` | `host.rs:208-215` | 返回 `(HostConnection, Arc<RuntimeControl>)` |
| `impl HostControl for RuntimeControl` | `host.rs:2132` | 控制面实现 |

多 runtime（`/bg`）的宿主在 `background.rs`：`connect` 在 `:377`、`HostConnection` 构造在 `:445`，`impl HostControl for Background` 在 `:1984`。

ACP 的宿主实现也在这一层：`acp/sessions.rs:190` `impl crate::host::HostConfig for AcpHost`，`:351` 调 `crate::host::connect`。

## 5. 前端入口与 `tui_*` 模块

终端的各个面板行由 CLI 挂（因为它们需要宿主端口），这是 `tui_*` 一批模块存在的原因：

| 模块 | 挂什么 |
|---|---|
| `tui_bg.rs` | 后台会话面板 |
| `tui_mcp.rs` | MCP 面板 |
| `tui_plugins.rs` | 插件面板 |
| `tui_providers.rs` | provider 账号/模型面板 |
| `tui_resume.rs` | 恢复会话面板 |
| `tui_rewind.rs` | 回退面板 |
| `tui_settings.rs` | 设置面板 |
| `tui_tools.rs` | 工具面板 |
| 其余 `tui_*` | `tui_login`、`tui_schedule`、`tui_schedule_ui`、`tui_share`、`tui_shell`、`tui_upgrade`、`tui_welcome_words`、`tui_changelog`、`tui_command_meter`、`tui_git_auth`、`tui_grape`、`tui_migration`、`tui_opening`、`tui_openrouter`、`tui_places`、`tui_proxy`、`tui_setup` |

`tui_front`（`main.rs:2992` 调用）把 `coding_cfg`、`HostConfig`（`Arc<dyn atomcode::host::HostConfig>` 的 `tui_front::ConfigFile`，`main.rs:2924-2931`）与 runtime 交给 `atomcode-tui` 的 `launch::run`。

## 6. 进程级副作用

CLI 作为宿主独占这些：

| 事项 | 落点 |
|---|---|
| 信号与退出码 | `main.rs` 顶层 + `HEADLESS_MODE` 分支 |
| stderr 重定向到日志 | `main.rs:2896`（进 TUI 前） |
| 终端校验 | `validate_interactive_io`（`main.rs:2500`） |
| 自更新 | `atomcode-updater`；`upgrade` / `rollback` / `/upgrade` |
| 遥测 | `atomcode-telemetry`（6 类事件），`telemetry` 子命令控制 |
| 定时任务 | `atomcode-schedule` + `schedule` 子命令 |
| 卸载 | `uninstall`（二进制/PATH/数据，分组备份与回滚） |
| shell 补全 | `completion` |

这些留在 CLI 的理由是同一句：**不需要运行中 conversation/provider/session 的本地查询或副作用，留在 driver / local service**。

## 7. 与 daemon 共享的部分

`atomcode-daemon` 也是宿主，两者共享：

- `prepare_from_config` 这条装配入口；
- `provider_factory` 与 `plugin_hooks`（CLI 从 daemon crate 借，`main.rs:3477-3491`）；
- 磁盘上的会话存储与配置格式（由 `capabilities::session` 与 `atomcode-config` 定义）；
- ACP 实现（在 CLI，daemon 不依赖 `agent-client-protocol`）。

**不共享**进程状态：两个宿主各有自己的 runtime 生命周期。
