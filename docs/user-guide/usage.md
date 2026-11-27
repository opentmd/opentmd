# 使用指南

## 交互模式 (TUI)

```bash
cd your-project && opentmd
```

首次运行会进入 **3 步启动向导**（选择 Provider → 输入 API Key → 确认模型），配置保存在 `~/.opentmd/config.toml`。

### TUI 斜杠命令

| 命令 | 说明 |
|------|------|
| `/help` | 显示全部命令 |
| `/keys` | 显示快捷键 |
| `/status` | provider / 目录 / session / LSP 摘要 |
| `/config` | 配置文件路径与摘要 |
| `/cost` | Token 用量与估算费用 |
| `/session` | 当前 session 信息 |
| `/session list` | 列出历史 session |
| `/session new` | 新建 session |
| `/session <id>` | 切换到指定 session |
| `/bg` `/bg list` `/bg <N>` `/bg drop <N>` | 后台会话：当前会话压后台并新建前台 / 列出 / 恢复第 N 个 / 丢弃（别名 `/background`） |
| `/resume` | 恢复历史 session |
| `/clear` | 清屏（保留对话上下文） |
| `/undo` | 撤销上一轮文件修改 |
| `/rewind [n]` | 回退最近 n 轮（对话 + 文件）；不带参数列出可回退轮次 |
| `/auto-run on/off/status` | 自动执行工具（跳过确认） |
| `/model` `/provider` | 切换 provider / model |
| `/login` | 配置 Provider 与 API Key |
| `/cd <dir\|书签>` | 切换工作目录；参数命中书签名时跳转到该书签 |
| `/cd pin [name]` | 把当前工作目录固定为书签（省略 name 用目录名） |
| `/cd unpin <name>` | 删除书签 |
| `/cd list` | 列出书签与最近访问目录 |
| `/reload` | 重载 config.toml |
| `/lsp` | LSP 语言服务器状态 |
| `/lsp reload` | 重启 LSP 客户端 |
| `/skills [name] [args]` | 列出 Skills；带名称则展开该 Skill 模板并作为提示发送 |
| `/agents` | 列出自定义 Agents |
| `/rules [name]` | 列出 Rules / 查看全文 |
| `/mcp` | MCP 服务器状态 |
| `/mcp reload` | 重连 MCP 服务器 |
| `/plan` `/build` | 切换只读探索 / 可执行构建模式 |
| `/copy` | 复制最近 AI 回复 |
| `/copy all` | 复制完整会话 |
| `/copy code [N\|all]` | 复制最近一条 AI 回复中的第 N 个代码块（默认 1），`all` 复制全部代码块 |
| `/export [file]` | 导出会话到文件 |
| `/remember <text>` | 记忆全局事实 |
| `/remember project <text>` | 记忆项目事实 |
| `/remember local <text>` | 记忆本机事实（`.opentmd/local/memory.md`，不提交） |
| `/forget <keyword>` | 删除匹配记忆 |
| `/forget local <keyword>` | 删除本机记忆中匹配项 |
| `/memory` | 查看所有记忆 |
| `/compact [focus]` | LLM 摘要压缩旧对话 |
| `/diff [staged\|ref]` | 查看 git 改动（默认相对 HEAD；`ref` 为 `ref...HEAD`） |
| `/review [staged\|ref]` | 将改动交给模型做只读代码审查 |
| `/goal <text>` | 设定目标，自主多轮执行，模型输出 `[GOAL_ACHIEVED]` 或达 30 轮后结束；`/goal` 查看，`/goal clear` 停止 |
| `/loop [10s-24h] <prompt\|/cmd>` | 固定间隔重复；省略间隔为自驱模式（模型输出 `[LOOP_DONE]` 或达 50 轮结束）；`/loop stop` 停止。与 `/goal` 互斥 |
| `/mode [plan\|ask\|edits\|auto]` | 查看 / 切换工作模式 |
| `/whoami` | provider / 模型 / 目录 / session / 信任摘要 |
| `/language [zh\|en\|auto]` | 回复语言（`[tui] language`） |
| `/theme [dark\|light]` | 切换主题 |
| `/showinject` | 显示本轮注入的系统提示 |
| `/raw` | 当前会话原始消息 JSON |
| `/read <path>` `/view [path]` | 显示文件内容 / 浏览项目文档 |
| `/paste [path]` | 剪贴板或文件内容填入输入框 |
| `/transcript [file]` | 导出完整会话记录（Markdown） |
| `/errors [show\|hide\|toggle]` | 切换工具详情显示 |
| `/followup set <text>` | 本轮结束后自动发送的下一句 |
| `/cancel-all` | 取消输出、`/goal`、`/loop` 与 followup |
| `/guide` `/welcome` `/onboarding` | 使用指南 / 欢迎信息 / 环境检查 |
| `/toolbox [list\|on\|off\|all]` | 按名字启用 / 禁用工具（支持通配符） |
| `/spec [list\|pin\|unpin\|show]` | 固定 Spec 文档注入系统提示 |
| `/plugin [list\|show\|install\|remove]` | 插件管理（skills / agents / rules） |
| `/import [scan\|all]` | 导入其它 Agent 的配置资产 |
| `/team [@agent,...] <prompt>` | 多个子 Agent 并行处理后汇总 |
| `/schedule [list\|add\|remove]` | 持久定时任务 |
| `/worktree [list\|add\|remove\|prune]` | git worktree 管理 |
| `/webui [port\|off]` `/browser [url\|path]` | 启动内置浏览器工作台（聊天 + 审批弹窗） / 打开浏览器 |
| `/proxy [url\|off\|status]` `/openrouter [api_key]` | HTTP 代理 / 一键切换 OpenRouter |
| `/patch [path]` `/upgrade [check]` `/logout` | 查看 diff / 升级 / 清除 API Key |
| `/copy code [N\|all]` | 复制最近回复里的第 N 个代码块（或全部） |
| `/context prompt` | 查看当前会话实际使用的系统提示全文（同 `/showinject`） |
| `/look <id\|序号>` | 切换到指定会话（隐藏命令，`/session list` 可查序号） |
| `/exit` `/quit` | 退出 |

### 诊断与规划辅助

| 命令 | 说明 |
|------|------|
| `/tools` | 列出当前会话实际可见的工具（含 `/toolbox` 关闭与 plan 模式过滤后的结果） |
| `/todo` | 查看 `todo` 工具维护的多步任务清单 |
| `/output` | 显示最近一次 shell / 工具的完整输出（超过 200 KiB 或 2000 行时截断） |
| `/copy output` | 复制最近一次 shell / 工具的完整输出到剪贴板 |
| `/hooks` | 列出已加载的 Hooks 及其事件、matcher 与启用状态 |
| `/quality [status]` | 运行项目质量检查（失败显示输出尾部）；`status` 只看上次结果 |
| `/rename <title>` | 重命名当前会话 |
| `/fork` | 从当前点分叉会话（保留历史，后续对话写入新会话） |
| `/stop` | 停止 `/goal` 或 `/loop` 的自主循环 |
| `/mouse [on\|off]` / `/select` | 切换滚轮模式 / 选择模式（`/select` 为 `/mouse` 别名） |
| `/findings` | 列出 `report_finding` 收集的审查发现（按严重级别） |
| `/recall <关键词>` | 在已保存会话中检索命中消息（最多 15 条） |
| `/architecture [depth]` | 仓库结构概览：语言构成、清单文件、入口点与目录树（默认深度 2） |

> 完整清单（含每个命令的参数与别名）见 [命令参考 — TUI 斜杠命令](commands.md#tui-斜杠命令)。

常用别名：`/new`→`/session`、`/usage`→`/cost`、`/q`→`/quit`、`/reasoning`→`/effort`、
`/autonomy`·`/auto`→`/auto-run`、`/transcript`→`/save`、`/name`→`/rename`、
`/app`·`/desktop`→`/webui`、`/sync`→`/reload`、`/setup`→`/onboarding`。完整对照见
[命令参考](commands.md#命令别名)。

输入 `@` 可补全项目文件路径；输入 `/` 触发斜杠命令补全菜单。

输入前缀（与 AtomCode 一致）：

| 前缀 | 行为 |
|------|------|
| `!cmd` | 在本机执行 shell 命令，输出直接显示在对话里，**不进入模型上下文**，也不消耗 token |
| `$name args` / `¥name args` | 若 `name` 是已加载的 Skill，则改写为 `/skills name args` 并发送 |
| `@path` | 文件路径补全菜单 |
| `cd <dir>` | 等价于 `/cd <dir>`，直接切换工作目录 |
| 回合中普通文本 | 插入当前回合的下一轮（steer）；`Ctrl+X` 立即打断并发送 |

`/cd` 支持书签：`/cd pin [name]` 固定当前目录（不带 name 用目录名）、`/cd unpin <name>` 删除、
`/cd list` 查看书签与最近目录；`/cd <name>` 可直接跳到书签目录。书签保存在
`~/.opentmd/bookmarks.json`。

任务运行中仍可直接输入普通文本：消息会插入当前回合的下一轮（steer），无需等待或重新提问；斜杠命令需先按 `Esc` 取消当前任务。

### 快捷键

| 按键 | 功能 |
|------|------|
| `Enter` | 发送 |
| `Ctrl+J` / `Alt+Enter` | 换行 |
| `Tab` | 斜杠命令补全 |
| `Esc` | 取消输出 / 清空输入 |
| `Ctrl+O` | 切换工具详情显示 |
| `Ctrl+L` | 清屏（保留对话） |
| `Ctrl+Y` | 复制最近 AI 回复到剪贴板 |
| `F2` | 切换选择模式（鼠标拖拽复制，默认）/ 滚轮模式 |
| `Ctrl+G` / `End` | 滚到最新 |
| `Ctrl+C` | 取消；连按两次退出 |

TUI 默认使用备用屏。**复制输出**有以下方式：

- `Ctrl+Y` — 复制最近一条 AI 回复；`/copy all` 复制完整会话
- **选择模式（默认）** — 启动即不捕获鼠标，可直接拖拽选中 / 右键复制粘贴；此时用 PgUp/PgDn 滚动。按 `F2` 或 `/mouse on` 切到滚轮模式，再按 `F2` 切回
- `OPENTMD_MOUSE=1` — 启动即进入滚轮模式；`OPENTMD_NO_MOUSE=1` — 强制启动为选择模式
- `/copy output` — 复制最近一次 shell / 工具的完整输出
- `/copy code [N|all]` — 复制最近一条 AI 回复里的代码块（去掉围栏），便于直接粘贴执行
- `Shift+拖拽` — 滚轮模式下，部分终端（xterm、GNOME Terminal、iTerm2、Windows Terminal）可绕过鼠标捕获原生选中
- 内容同时写入 `~/.opentmd/last-copy.txt`，无剪贴板环境也可得到

### 权限审批

对 bash / 写文件 / MCP 等敏感操作：

| 按键 | 含义 |
|------|------|
| `y` | 允许一次 |
| `a` | 本会话允许 |
| `n` | 拒绝 |

#### `ask_user` 提问弹窗

模型需要你的决策时（无关仓库事实，或存在两种合理方案）会调用 `ask_user`，
TUI 弹出「Agent 提问」模态框：

| 按键 | 含义 |
|------|------|
| `↑` / `↓` / `Ctrl+P` / `Ctrl+N` | 在选项间循环（问题带选项时） |
| `1`–`9` | 直接选中第 N 个选项 |
| `Enter` | 确认当前选项 / 提交输入 |
| `Esc` | 跳过（工具回落到 `default` 或让模型自行判断） |

问题不带选项时直接输入文字。headless / daemon 模式下没有弹窗，工具会使用 `default`
或提示模型自行判断，不会阻塞。

**自动批准模式（跳过所有权限提示）**

```bash
opentmd -y                        # TUI 交互模式，所有工具自动批准
opentmd -y -p "运行全量测试"          # Headless，无任何提示
```

启用 `-y` 后：
- 所有工具调用（包括高危操作）自动允许，无需手动确认
- TUI 状态栏显示红色 `⚠ BYPASS` 徽章
- 隐含 `--trust`，自动信任当前工作目录

> ⚠️ **警告**：该模式不拦截任何操作，仅在您信任流水线和代理内置安全约束的环境中使用。

## Headless 模式（CI / 脚本）

```bash
opentmd -C ./my-project -p "运行 go test 并总结"
opentmd --prompt-file task.txt -v
opentmd -c -p "继续上次的任务"
```

直接输出到 stdout，`-v` 将工具调用详情写入 stderr。

## Agent 工具

Agent 自动循环调用工具直至任务完成。完整列表见 [README — Agent 工具](../../README.md#agent-工具对齐-atomcode)。

典型工作流：`read/grep/glob` → `edit/write` → `bash`（测试）→ 验证 → 回复。

## 持久记忆

```bash
/remember 偏好中文回复
/remember project 使用 go test ./...
/remember local 本机使用端口 5433
/memory
/forget 中文
/forget local 端口
```

- 全局：`~/.opentmd/memory.md`
- 项目：`<root>/.opentmd/memory.md`
- 本机：`<root>/.opentmd/local/memory.md`（首次写入自动生成 `.gitignore`，不提交）

注入顺序为 Local → Project → Global；4000 字符预算截断时本机事实优先保留。

详见 [架构 — 持久记忆](../architecture/memory.md)。

## 对话压缩

长会话中上下文过大时：

```bash
/compact              # 摘要合并旧消息
/compact auth 模块    # 聚焦某主题的摘要
```

保留最近 6 条消息，旧消息合并为 `[Previous conversation summary]` 注入会话。详见 [架构 — 对话压缩](../architecture/compaction.md)。

## 配置查看

```bash
opentmd config
```

## Skills / Agents / Rules

三类 markdown 扩展均按「`~/.opentmd/` 全局 → 从根目录到工作目录的每一级 `.claude/`、`.opentmd/`」顺序加载，同名时更靠近工作目录的定义生效（`.opentmd` 优先于 `.claude`）。修改后下一轮对话即生效，无需重启。

### Skills — 可复用的提示词模板

`.opentmd/skills/<name>/SKILL.md`：

```markdown
---
name: add-tool
description: "为 Agent 新增内置工具"
---
工具: $ARGUMENTS
...步骤...
```

模型通过 `use_skill` 工具加载，用户可用 `/skills <name> [参数]` 调用；`$ARGUMENTS` 会替换为参数。

### Agents — 自定义子 Agent

`.opentmd/agents/<name>.md`（文件名即默认名称）：

```markdown
---
name: reviewer
description: "只读代码审查"
tools: read_file, grep, glob, git_status   # 可选；省略=只读默认集，"*"=全部工具
model: deepseek-chat                        # 可选；省略或 inherit=当前模型
---
你是一名严格的代码审查员……（作为子 Agent 的系统提示词）
```

模型在系统提示中看到 Agents 列表，可调用 `task`（`agent=reviewer`）委派任务；子 Agent 拥有独立上下文，只返回最终报告，不能再派生子 Agent。写文件 / shell 等工具仍走正常的权限审批与 `/plan` 只读限制。`/agents` 查看已加载的 Agents。

### Rules — 每轮生效的规则

`.opentmd/rules/**/*.md`（可分子目录）：

```markdown
---
description: "Go 约定"
paths: ["**/*.go"]   # 可选：仅处理匹配文件时适用
disabled: true       # 可选：禁用（也可用于覆盖上级/全局的同名 Rule）
---
- 不得忽略 err
```

所有启用的 Rules 每轮注入系统提示（位于项目指令之后，单文件上限 64 KiB，总计 256 KiB）。`/rules` 列出，`/rules <name>` 查看全文。
