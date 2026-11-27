# 能力层（atomcode-capabilities）

> L1：把**具体能力**做出来，挂在机制的缝上。依赖规则很硬——只依赖 `atomcode-kernel`（L0）与第三方 crate，**绝不**依赖 core 或 L2/L3；`cargo tree -p atomcode-capabilities` 里不允许出现 `atomcode-core`（`crates/atomcode-capabilities/src/lib.rs:1-15`）。

能力按 cargo feature 门控，下游按需拉取（`provider` / `tools` / `web` / `codeintel` / `mcp` / `skills` / `session` / `memory` / `plugin` / `migration` 等 23 个 feature）。

## 1. 工具目录

模型看到的工具分两处注册：

- 能力库里的注册函数：`register_coding_tools` / `register_coding_tools_with_vision`（`src/tools/mod.rs:214-305`），允许名单 `coding_tool_names()`（`:158-206`）；
- 真正把行挂到模型目录的 harness 插件：`FsToolsPlugin`（`tool-fs`）、`PatchToolsPlugin`（`tool-patch`）、`BashToolPlugin`（`tool-bash`）、`AstGrepPlugin`、`SearchToolsPlugin`（`crates/atomcode-harness/src/plugins/tools.rs:126-340`）。

注意 harness 的 `tool-fs` **只挂 4 个**（read/write/edit/list），`open_file`、`todowrite`、`report_finding` 由各自的行挂。

### 1.1 模型可见的工具名

行号指向该工具 `impl Tool` 里 `fn name(&self)` 返回的名称（即模型实际看到的字符串），便于从文档直接跳到定义处。

| 工具名 | 定义位置 | 用途 |
|---|---|---|
| `read_file` | `src/tools/read.rs:306` | 读文件/切片（对程序鼓励用它而非 `cat`） |
| `write_file` | `src/tools/write.rs:45` | 新建或整体重写 |
| `edit_file` | `src/tools/edit.rs:74` | 精确片段替换 |
| `search_replace` | `src/tools/search_replace.rs:72` | 跨多文件批量替换（支持 regex） |
| `parallel_edit_files` | `src/tools/parallel_edit.rs:100` | 多文件并行编辑 |
| `apply_patch` | `src/tools/apply_patch.rs:247` | 应用统一 diff |
| `import_patch` | `src/tools/apply_patch.rs:113` | 导入补丁文件 |
| `list_directory` | `src/tools/list.rs:52` | 列目录（gitignore 感知） |
| `glob` | `src/tools/glob.rs:67` | 按名字找文件 |
| `grep` | `src/tools/grep.rs:79` | 按内容搜索 |
| `ast_grep` | `src/tools/ast_grep.rs:41` | 结构化（AST）搜索 |
| `bash` / `bash_start` / `bash_poll` / `bash_kill` | `src/tools/bash.rs:159`、`bash/background.rs:726/919/1009` | 跑命令 / 后台 job 三件套 |
| `pwsh` / `pwsh_start` | `src/tools/powershell.rs:196-206` | PowerShell 复用同一实现 |
| `git_status` | `src/tools/git_status.rs:10` | 工作区状态 |
| `change_dir` | `src/tools/cd.rs:47` | 切工作目录 |
| `open_file` | `src/tools/open_file.rs:441` | 在人的机器上打开文件/URL |
| `todowrite` | `src/tools/todo.rs:470` | 结构化任务清单 |
| `todo_sources` | `src/tools/todo_sources.rs:252` | 读任务来源 |
| `fetch_output` | `src/tools/output_artifact.rs:1136` | 读被截断的大输出 |
| `web_fetch` / `web_search` | `src/tools/web_fetch.rs` / `web_search.rs` | 公网访问 |
| `report_finding` | `src/tools/report_finding.rs:76` | 结构化结论（review 用） |
| `request_user_input` | `src/tools/request_user_input.rs:534` | 问人（结构化选项） |
| `memory` | `src/tools/memory.rs:103` | 持久记忆写入 |
| `debug` | `src/tools/debug/mod.rs:102` | DAP 调试 |
| `schedule_create` / `schedule_list` / `schedule_update` / `schedule_delete` | `src/tools/automation.rs:27-52` | 定时任务 |
| `atomgit_repo` / `atomgit_issue` / `atomgit_api` / `atomgit_pr` | `src/tools/atomgit.rs:184-925` | AtomGit REST |
| `grape_project` / `grape_task` / `grape_knowledge` | `src/tools/grape.rs:137` | GRayE |
| `task` | `crates/atomcode-harness/src/plugins/subagent.rs:565` | 委派子 agent（**不在** capabilities 的 `task.rs` 里，那个文件只剩 `delegated_write_violation`） |
| `team` / `tell_parent` | `plugins/team.rs:1666` / `737` | 团队协作 |
| `ask_user` | `plugins/ask.rs:54` | 问人（终端形态） |
| `describe_self` | `plugins/self_knowledge.rs:241` | agent 自述 |
| `recall` / `list_sessions` | `plugins/recall.rs:184`、`src/session/session_list.rs:99` | 检索历史 |
| `use_skill` / `list_skills` | `src/skills/use_skill.rs:31/117` | 技能 |
| `mcp__{server}__{tool}` | `src/mcp/tool.rs`（`mcp_tool_full_name`） | MCP 动态工具 |
| `list_symbols` / `read_symbol` / `find_references` / `trace_callers` / `trace_callees` / `trace_chain` / `blast_radius` / `file_dependencies` | `src/codeintel/mod.rs:71-99` | 代码智能 |
| `lsp` / `diagnostics` / `repo_architecture` | `src/codeintel/lsp_tool.rs:97`、`diagnostics.rs:39`、`architecture.rs:72` | LSP 与架构 |

命名不一致的几处（文档里必须按**工具名**记，不能按文件名）：`read.rs`→`read_file`、`todo.rs`→`todowrite`、`parallel_edit.rs`→`parallel_edit_files`、`cd.rs`→`change_dir`、`apply_patch.rs` 一个文件两个工具。

### 1.2 没有对应工具的模块

`approval.rs`、`write_approval.rs`、`sensitive_path.rs`、`credential_bash_gate.rs`、`bash_workspace_gate.rs`、`permission_rules.rs` 是闸；`repair.rs` 是参数修复中间件；`encoding.rs`、`git_index.rs`、`unified_patch.rs` 是辅助。

## 2. 审批与安全闸

闸的总量约 **6123 行**，全在 `src/tools/` 下。这是"功能型内容"，**有意不进 kernel**（`approval.rs` 文件头就写着 kernel 把审批排除在 L0 之外）。

### 2.1 六个闸的分工

| 文件 | 判定什么 | 返回 |
|---|---|---|
| `approval.rs`（761 行） | 通用审批中间件：`Risky` 调用走审批，`Safe` 放行，已有授予放行 | `BeforeOutcome`（`Proceed` / `Deny`），`before` 在 `:324-366` |
| `sensitive_path.rs`（1342 行） | 敏感路径识别 + 敏感**读**的审批闸 | `SensitivePathGate::before`（`:630-676`） |
| `credential_bash_gate.rs`（894 行） | bash 里的凭据外泄（标识符、`$VAR` 展开、配置文件、显式凭据字面量） | `CredentialBashGate::before`（`:604-643`） |
| `bash_workspace_gate.rs`（2167 行） | **破坏性** bash 的目标是否出工作区/是否敏感/是否不可解析 | `bash_workspace_verdict`（`:979-1075`） |
| `write_approval.rs`（959 行） | 写工具的工作区边界与敏感路径 | `write_verdict`（`:379-453`） |
| `permission_rules.rs` | 用户声明式 allow/deny（Claude Code 兼容语法） | `RuleDecision{Deny,Allow,NoMatch}`（`:79-86`），`decide`（`:395-495`） |

### 2.2 写工具的策略表

`write_approval.rs:19-29` 写得很清楚：

| 目标 | 行为 |
|---|---|
| 敏感路径 | **每次都提示，永不记住** |
| 工作区内非敏感 | 自动通过 |
| 工作区外非敏感 | 按**规范化目录**记住（同目录第二次不再问） |

`WRITE_TOOLS = [apply_patch, edit_file, write_file, search_replace, parallel_edit_files]`（`:50-56`）；目录级 grant key 用 `canonical_dir_key`（`:187-208`），且容忍目录还没创建（`canonicalize_existing_prefix`，`:217-237`）。

### 2.3 敏感路径的判据

`sensitive_path.rs` 三层：

1. `SENSITIVE_MARKERS`（`:32-53`）：`/.ssh`、`id_rsa`、`/.aws`、`.netrc`、`.pem`、`/secrets/` 等；
2. `ENV_TEMPLATE_SUFFIXES`（`:58`）：`.env.example` 之类免提示；
3. `path_is_sensitive`（`:506-598`）：系统保护前缀（`SYSTEM_PROTECTED_PREFIXES`）、例外、`SECRET_HOME_DIRS`、`SECRET_FILE_NAMES/EXTS`。

`references_in`（`:151-291`）甚至解析 shell 操作数，所以 `bash` 里的 `cat ~/.ssh/id_rsa` 一样会被识别。

### 2.4 凭据策略三档

`CredentialShellPolicy { Off, Prompt（默认）, Strict }`（`credential_bash_gate.rs:28-39`）。拒绝原因是一个常量 `CREDENTIAL_BASH_DENIAL_REASON`（`:23`），因为下游要按这句话识别"这是凭据拒绝"。`is_pure_code_search`（`:161-173`）是唯一的白名单形态：纯代码搜索不触发。

### 2.5 破坏性 bash 的工作区边界

`bash_workspace_gate.rs` 只关心破坏性命令（`DESTRUCTIVE_CMDS = rm/mv/cp/dd/重定向…`，`:63-65`），流程是：切段（`split_segments`）→ 分词（`tokenize`）→ 取重定向目标 → 提取目标 → 判定。三态结果 `BashWorkspaceVerdict { Proceed, Deny, Prompt }`（`:948-960`）。

`prompt_unresolvable`（`:894-943`）覆盖"`cd` 之后的相对路径"和"`$()` 之类算不出来"的情况——这类命令问人，而不是猜。

### 2.6 用户规则的优先级

`permission_rules.rs:17-61` 的契约：

- **deny 先行**：命中 deny 直接拒；
- **allow 对敏感路径永不生效**（"hard floor"，`:40-45`）——这是与 Claude Code 兼容语法里最容易被误解的一条；
- 注册顺序在硬边界**之后**、便利闸与 `ApprovalMiddleware` **之前**（`:53-61`）。

`canonical_tool`（`:90-107`）折叠 Claude Code 的工具别名，所以旧配置里的 `Edit`/`Write` 仍然指向 AtomCode 的同名能力。

### 2.7 通道故障 = 拒绝

`approval_channel_failure_deny`（`approval.rs:287-292`）与 `request_approval_decision`（`:302-321`）明确：**通道坏了不等于人同意了**。`from_value`（`:129-145`）解析失败也 fail-closed 到 `Deny`。

## 3. 会话存储（详见 [session.md](session.md)）

`src/session/` 的模块：`manager.rs`（`SessionManager`、目录扫描、租约）、`events.rs`（事件日志读写、迁移、`open_for_resume`）、`snapshot.rs`（`SnapshotHook`）、`transcript.rs`（`TurnRecord`）、`presentation.rs`（`.ui` 旁挂）、`recall.rs`（`RecallTool` + 关键词索引）、`rewind.rs` + `rewind_retention.rs`、`recovery.rs`、`context.rs`、`status_reminder.rs`、`worklog.rs`、`usage_provider.rs`、`reference.rs`。

`SessionManager`（`src/session/manager.rs:1116-1124`）落在 `$ATOMCODE_HOME/sessions/<project_hash>/`（`mod.rs:3`）。

## 4. 压缩

单文件 `src/compaction.rs`（不是目录）。核心立场（`compaction.rs:1-22`）：**策略只提案，不变量归内核**。

| 策略 | 行为 |
|---|---|
| `StubCompaction`（`:53-69`） | 温和：把老的工具结果换成存根；`MIN_COLLAPSE_SIZE = 500` |
| `OverflowCompaction`（`:246-251`） | 包裹 Stub，带溢出阶梯：tier0 激进 stub（`AGGRESSIVE_STUB_MIN = 160`）→ tier1 硬截断（`TRUNCATE_MARKER`）→ tier2 drain + LLM 摘要 |

关键阈值：

| 常量 | 值 | 含义 |
|---|---|---|
| `AUTO_DRAIN_UTILIZATION` | 0.78 | 自动压缩从"温和 stub"升级到"drain + 摘要"的第二道门 |
| `RECENT_KEEP_FRACTION` | 0.25 | 最近对话保留比例 |
| `MIN/MAX_RECENT_KEEP_TOKENS` | 8000 / 256000 | 保留预算上下限 |
| `MAX_SUMMARY_BYTES` / `MAX_SUMMARY_TOKENS` | 64 KiB / 16000 | 摘要上限 |

三种触发（`CompactTrigger`）：

- `Manual`：**总是** drain + 摘要，`focus` 只引导摘要；没有 provider 时退回 plain-drain 或温和 stub（`:495-535`）。
- `Auto`：只有 `auto_due`（利用率 ≥ 0.78 且 drain 确实有帮助）才走 drain + 摘要，否则温和 stub（`:1723-1736`）。`will_summarize` 只对真会 drain 的路径为真，避免误报"compacting…"。
- `Overflow { attempt }`：按 attempt 逐级升级，只由内核溢出重试构造。

**epoch 不在这个 crate**：`apply_plan` 与 `cache_epoch` 在 `crates/atomcode-kernel/src/message.rs:904`；只有净变小才提交并 `+1`，净亏/noop 被拒且 epoch 不变。

## 5. 技能（skills）

`src/skills/`：`registry.rs`（加载）、`skill.rs`（`Skill` / `AutoLoad`）、`use_skill.rs`（两个工具）、`render.rs`（目录渲染）、`catalog_hook.rs`、`auto_load.rs`、`spelling.rs`。

格式与 Claude Code 兼容：平铺 `*.md` 斜杠命令，或 `*/SKILL.md` 目录（带 frontmatter）（`mod.rs:1-8`）。技能内容被视为**受信**，`` !`cmd` `` 会过 shell 执行——这是必须知道的安全边界。

加载目录 10 个，优先级从低到高（`registry.rs:957-979`）：

```text
~/.claude/commands → <user>/commands → ~/.claude/skills → ~/.agents/skills → <user>/skills
→ <proj>/.claude/commands → <projdir>/commands → <proj>/.claude/skills → <proj>/.agents/skills
→ <projdir>/skills
```

扫描递归（`MAX_DEPTH = 8`），检测符号链接环，忽略依赖与缓存树（`scan_skill_dir`，`registry.rs:606-728`）。

## 6. MCP

`src/mcp/`：`client.rs`、`config.rs`、`oauth.rs`、`registry.rs`、`requirements.rs`、`result.rs`、`tool.rs`、`transport_stdio.rs`、`transport_http.rs`、`trust.rs`、`types.rs`、`util.rs`。

- 传输两种：`McpTransportConfig::Stdio { command, args, env, timeout_ms }` 与 `Http { url, headers, auth, timeout_ms }`（`config.rs:23-36`）。**没有独立的 SSE 变体**——SSE 在 HTTP 传输内部处理；HTTP 鉴权只有 OAuth（`config.rs:68-72`）。判别式 `McpTransportKind { Stdio, Http }` 在 `config.rs:44`。
- 工具名 `mcp__{server}__{tool}`（`tool.rs::mcp_tool_full_name`），动态发现，没有静态名单（`register_mcp_tools`，`mod.rs:78-85`）。
- **没有连接池抽象**：`McpRegistry` 持有每 server 一个长连客户端的映射，外加 `connection_barrier`、`closing` 取消令牌、`failed_servers`、`status_overrides`、`connecting_servers`、`connected_configs`、信任/自动批准集合、`listed_tools` 缓存（`registry.rs:146-187`）。默认连接超时 30s（`mod.rs:72`）。
- `connection_matches` 只比传输身份，不含开关与凭据（`registry.rs:286`）——这是重连判断的依据。

## 7. 代码智能

`src/codeintel/`：tree-sitter 符号层 + 跨文件图层的只读工具（`mod.rs:1-17`）。

- 符号层工具 8 个（`list_symbols`、`read_symbol`、`find_references`、`trace_callers`、`trace_callees`、`trace_chain`、`blast_radius`、`file_dependencies`），5 个图工具共享一个惰性 `CodeIndex`（`mod.rs:71-99`）。
- LSP 单独：`lsp`、`diagnostics`、`repo_architecture`。
- 关键类型：`CodeIndex` / `build_graph`（`index.rs`）、`CodeGraph` / `Edge` / `SymbolId`（`graph.rs`）。
- feature `lsp` 在 `codeintel` 之上加 which/url/reqwest 与 `tokio` 的 process/io/fs。

## 8. 其他能力

| 模块 | 职责 |
|---|---|
| `world.rs` | 执行世界抽象：`FileSystem`（5 个必需方法）、`Shell`、`LocalFs`（可围栏，`None` = 不围栏）、`WalkOptions`。工具 I/O 落点可替换——`fs`/`shell` 缝一换，全部工具跟随 |
| `file_index.rs` | `@`-mention 基础设施：token 检测 + 项目文件索引（TUI 与 daemon `/fs/search` 共用）；`STALE_TTL = 3s`；强制索引 `.claude` / `.agents` |
| `git_branch.rs` | 直接读 `.git/HEAD`（含 `gitdir:` 文件）拿分支名，**不启动 git 进程** |
| `worktree_status.rs` | 从用户真实仓库读 `git status --porcelain`，回答"工作区有多脏"；与 session 自己的 diff / rewind 影子仓严格区分 |
| `instructions.rs` | 三层项目指令（global / project / user），`PROJECT_NAMES = [".atomcode.md","ATOMCODE.md","AGENTS.md","CLAUDE.md","claude.md"]`（首个存在的胜）；单文件上限 1 MiB |
| `memory/` | 文件式持久记忆：`<user>/memory.md`、`<project>/memory.md`、`<project>/local/memory.md`（后者首次写入投 `.gitignore` 哨兵） |
| `team.rs` | 团队类型契约：14 个 `TeamRoleId`、`TeamRoleProfile`、`TeamTaskSpec`、`TeamEvent`；真正的 `team`/`tell_parent` 工具在 harness 行里 |
| `subagent/` | 驱动外部编码代理（Claude Code / Codex）作为子代理：`ExternalSubagentProfile`、`SubagentBackend` trait、`claude_code.rs` / `codex.rs` 适配器 |
| `plugin/` | 插件子系统：loader / installer / marketplace / manifest / trust |
| `cc_hooks.rs` | Claude Code 兼容的外部 hooks |
| `migration/` | 扫描 Claude Code / Codex 遗留资产并出迁移报告；只读，除非 `--apply` |
| `product_dirs.rs` | `ProductDirs`：产品数据目录（user 树 + per-project 名），库代码只认这个 |
| `notify.rs` | 桌面/终端通知 |
| `proxy.rs` | 代理策略（HTTP-owning crate 各自应用到自己的 reqwest builder） |

## 9. feature 门控

`Cargo.toml` 的 `[features]` 共 23 项：

| feature | 依赖要点 |
|---|---|
| `default` = `["provider","tools"]` | |
| `provider` | 真实 LLM 适配（OpenAI 兼容），拉 reqwest/rustls/hyper 等 |
| `tools` | 中性编码工具 + 审批中间件 |
| `web` | `web_fetch` / `web_search` |
| `atomgit` / `grape` | 渠道 REST 工具（+ atomcode-auth） |
| `codeintel` | 12 个 tree-sitter 语法 |
| `lsp` / `lsp-e2e` | codeintel + LSP 客户端；`lsp-e2e` 需真实 rust-analyzer |
| `notify` / `setup` / `skills` / `cc-hooks` | 通知 / 一次性安装 / 技能 / 兼容 hooks |
| `e2e` / `bench` | 真实 provider 端到端 / 基准 |
| `mcp` | MCP 客户端 |
| `instructions` / `search` / `session` / `memory` | 指令加载 / 关键词排序 / 会话持久化 / 持久记忆 |
| `offline` / `plugin` / `migration` | 离线检测 / 插件子系统 / 迁移报告 |

注意 `provider` 引用 `dep:socket2`，而 `socket2` 只在 Windows 目标的 optional 依赖里声明——非 Windows 目标下这个引用的成立性值得单独确认（见 [development.md](development.md) 的验证建议）。
