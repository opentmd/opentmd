# Changelog

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [Semantic Versioning 2.0.0](https://semver.org/lang/zh-CN/)。

产品版本以仓库根目录 `VERSION` 为唯一来源；Git tag 为 `v` + VERSION
（例如 `0.1.0` → `v0.1.0`）。

## [Unreleased]

### Added

- headless `-p` 新增 `--output-format text|json|stream-json`：`json` 输出单个 result 对象（result/stop_reason/session_id/错误），`stream-json` 输出 NDJSON 事件流（text/status/result）；出错时仍输出 result 并以非零码退出。

- 自定义斜杠命令：`.opentmd/commands/**/*.md`（兼容 `.claude/commands`、`~/.opentmd/commands`），支持 `$ARGUMENTS`/`$1..$9`、`description`/`argument-hint`；出现在斜杠菜单，`/commands` 列表，`/import` 迁移 `.claude/commands`
- `@file` / `@dir` 引用：提示中的 `@路径` 在发给模型前内联展开（仅工作区内；拒绝敏感路径、符号链接逃逸、二进制；有大小上限），会话仅保存原提示；`@url` 暂未支持
- 沙箱：可选 `[sandbox]` 配置（`enabled`/`mode=workspace-write|read-only`/`network`/`extra_writable`），启用后 agent 发起的 `bash`/`run_shell`/`bash_start` 经 bubblewrap 运行（只读根、可写工作区、`/tmp` tmpfs、默认断网、屏蔽 `~/.ssh` `~/.aws` `~/.gnupg` `~/.kube`）；后端不可用时失败关闭并给出提示；用户 TUI `!` 命令不受影响；仅 Linux，macOS/Windows 暂未实现
- 权限：bash 凭据外泄闸——同一命令同时出现凭据来源（`~/.ssh`、`~/.aws`、`.env`、`id_rsa`、`$*TOKEN/SECRET/PASSWORD*`、`env`/`printenv`）与网络汇点（`curl`/`wget`/`nc`/`scp`/`ssh`/`git push`/`/dev/tcp`/python requests）时升级为 `RequireApprovalAlways`，会话授权不可绕过；词法启发式，尽力而为
- 自动压缩：`[agent] auto_compact`（默认开）与 `auto_compact_threshold`（默认 0.85）；回合开始前若会话估算 token 达到已知模型窗口的阈值则自动 `/compact`，并通过状态行提示；失败/无收益不影响回合且在历史增长 6 条前不重试；未知模型不触发；`PreCompact` hook 以 `trigger=auto` 触发
- Hooks 新增 CC 协议事件 `Stop`、`SubagentStop`（可阻断并让 agent 继续一轮，同回合最多一次）、`PreCompact`（`additionalContext` 并入摘要重点）、`Notification`（审批请求时通知，不可阻断）
- `opentmd init` / `/init`：扫描仓库（栈、构建/测试命令、目录、`scripts/*.sh`）生成 `OPENTMD.md` 草稿；已存在任一项目指令文件时拒绝，`--force` 仅覆盖 `OPENTMD.md`
- `scripts/dev/ut.sh --report [dir]`：基于 `go test -json` 生成测试报告（`summary.md` 汇总/失败详情/分包覆盖率/最慢用例、JUnit `junit.xml`、`coverage.html`），失败时仍出报告并保留退出码
- daemon `POST /chat` SSE 新增 `tool_call`（id/name/arguments）与 `tool_result`（id/name/output≤8000 字节/is_error）事件（`Agent.SetToolEventHandler`），原有事件不变
- VS Code 扩展：工具调用卡片（图标、可点击路径、耗时、参数/输出、edit_file diff）、聊天内联权限审批、编辑器上下文 chip、欢迎页快捷提示
- VS Code 扩展：聊天支持 Markdown 代码块（复制/插入/新文件）、Stop 中断、历史会话切换与回放、输入历史；
  编辑器右键 Explain/Fix/Refactor/Tests、Ask About File、Fix Problems、Open Web UI、状态栏、快捷键、`opentmd.autoStartDaemon`；
  Webview 改用 nonce CSP 并转义用户输入
- `read_file` 支持 `offset` / `limit` 按行分页读取，输出带行号（cat -n 风格），并提示续读位置
- `edit_file` 新增 `replace_all` 参数
- `bash` 新增 `timeout_sec` 参数（默认 60 秒，上限 600 秒）
- 工具 JSON Schema 增加 `minimum` / `maximum` / `enum` 约束（grep、web_search、read_symbol、diagnostics 等）

### Changed

- CLI 命令树从 `cmd/opentmd` 迁至 `internal/cli`，`cmd/opentmd/main.go` 仅保留薄入口；测试迁至 `tests/internal/cli/`，`cmd/` 下不再有测试文件
- `edit_file` 与 `parallel_edit_files` 行为对齐：`old_string` 多处匹配时报错而非静默替换第一处；
  拒绝空 `old_string` 与无变化替换
- `write_file` / `edit_file` 改为原子写入（临时文件 + rename），保留原文件权限并透写符号链接
- `read_file` 拒绝二进制文件（NUL 字节检测）；截断提示给出总字节数与续读方式
- Shell 输出超限时保留首尾（失败信息通常在末尾）；命令超时返回已有输出并标注，而非仅报错

### Fixed

- DAP：适配器回复后立即断开时，`Call` 偶发丢弃已到达的响应并报 `connection closed: EOF`（`TestDialLoopback` 偶发失败）
- `pwsh` 的 `timeout_sec` 参数此前被忽略
- `search_replace`：空 `search` 会在所有文件每个字符间插入替换文本，现直接拒绝；
  改写前未调用文件历史备份导致 `/undo` 无法恢复，现已接入；写入不再丢失文件权限
- `pathutil.Resolve` 误把工作区内以 `..` 开头的文件名（如 `..config`）判为越界
- `grep` 以单个文件为搜索根时结果文件名显示为 `.`
- 工具运行时持有内置工具注册表的副本，导致 `/cd` 后内置工具仍使用旧目录、写文件前的历史备份钩子失效
  （`/undo`、`/rewind` 无法恢复 agent 写入的文件）
- `RunTeam` 并行子 agent 累加 token 用量时存在数据竞争
- 延迟升级（`opentmd upgrade` 在可执行文件被占用或 `--defer` 时）对 tar.gz 资产记录了归档的 sha256，
  下次启动校验解压后的二进制必然失败；现记录暂存二进制自身的摘要
- 升级版本比较遵循 SemVer：预发布版低于正式版（`1.0.0-beta.1` → `1.0.0` 可升级），`1.0` 等同 `1.0.0`
- `web_fetch`：在建连时再次校验目标 IP，堵住 DNS rebinding 绕过 SSRF 防护；截断按字符而非字节计数；
  `<BR>` 大小写不敏感，`&amp;lt;` 不再被二次解码
- `web_search`：结果 URL 不再二次 URL 解码；摘要按结果块配对（缺摘要不再错位）；HTTP 非 2xx 时报错
- 首次运行向导从管道读取 API Key 时丢失输入
- DAP 失败响应缺少 `success:false` 字段
- 正则符号回退把 `if (...) {` / `for` / `while` 等控制语句误识别为方法/函数
- 工作区信任提示框按字节截断，非 ASCII 路径会被截断成乱码并错位
- 首次运行时 `~/.opentmd` 尚不存在，信任工作区会因无法写入信任列表而失败
- TUI：`Ctrl+U` 被视口滚动拦截，无法按 `/keys` 所述清空输入行（现输入非空时清空，空时仍半页滚动）
- TUI：Provider/登录/提问弹窗中退格按字节删除，中文输入会变成乱码；API Key 掩码按字符计数
- TUI：裸 `@` 文件补全列出的是二级文件而非当前目录的直接子项

## [0.2.0] - 2026-11-28

### Added

- 企业级版本管理：`VERSION`、`internal/version`、发布通道（stable/beta/nightly）、
  `scripts/release.sh` / `scripts/check-version.sh`
- Dependabot：Go modules、GitHub Actions、VS Code 扩展依赖的定期更新
- 开源仓库基线：CodeQL、Dependency Review、OpenSSF Scorecard、govulncheck、
  `-race` 与 gofmt CI；发布产物增加 build provenance 与 `SHA256SUMS`，
  npm 发布启用 provenance；补齐 issue/PR 模板与 Dependabot 分组。
- Release 流水线门禁：推送 `v*` tag 后先跑与 CI 对齐的 test / race / lint /
  VS Code 编译，全部通过后才交叉编译与发布

### Changed

- GitHub 仓库链接与默认发布源统一为 `opentmd/opentmd`（修复 README CI 徽章、
  安装/卸载脚本、升级默认仓库指向不存在的 `opentmd-cli`）
- 许可证统一为 **MIT**（替换误放的 Apache-2.0 模板 `LICENSE`），与 README / npm / VS Code /
  TUI 文案及 `CONTRIBUTING.md` 口径一致；版权声明为 `OpenTMD Contributors`
- 维护者本机脚本（`claude.sh` / `codex.sh` / `git_sync.sh`）迁至 `scripts/dev/` 并 gitignore，
  仅保留目录说明 `scripts/dev/README.md`
- 对外文档（用户手册、架构、开发指南与文档站点）迁至独立仓库
  [`opentmd-docs`](https://github.com/opentmd/opentmd-docs)（www.opentmd.com）；
  本仓库 `docs/` 仅保留内部资料，站点的 Pages 构建与导航检查随文档仓库维护。
- 整理内部文档：任务清单合并为 `docs/roadmap.md`，移除已被 PRD / 对外安装指南覆盖的
  `Task01`/`Task02`、无关提示词草稿，以及 `docs/dev-notes/` 联调笔记。
- Go toolchain 升级到 `go1.27.4`（修复标准库漏洞），`govulncheck` 转为强制门禁；
  CI 仍保留 Go 1.22 最小版本兼容检查。
- golangci-lint 升级到 v2.15.0，新增 `.golangci.yml` 基线配置并清零历史告警。
- 修复 npm 发布 provenance 校验：核心包与各平台包统一写入 `homepage` /
  `repository`，仓库 URL 规范为 `https://github.com/opentmd/opentmd`。

## [0.1.0] - 2026-11-28

### Added

- OpenTMD-Cli 初始可发布基线（TUI / headless / daemon、工具系统、升级与分发）
