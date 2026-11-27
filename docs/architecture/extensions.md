# 扩展体系（Plugins / Specs / Import / Schedule / Worktree）

本页说明在核心 Agent 循环之外、用于「把能力接进来」的五个包。它们都不改变
`Agent.runLoop` 的执行语义，只负责提供资产、注入提示或调度输入。

## 目录一览

| 包 | 落点 | 作用 |
|---|---|---|
| `internal/plugin` | `~/.opentmd/plugins/<name>/`、`<project>/.opentmd/plugins/<name>/` | 插件包：一个目录 + `plugin.json`，内含 skills / agents / rules |
| `internal/spec` | `~/.opentmd/specs/`、`<project>/.opentmd/specs/` | 固定的 Spec 文档，内容注入系统提示 |
| `internal/migrate` | 读取其它 Agent 的配置，写入 `.opentmd/` | 从 CLAUDE.md / `.claude` / `.cursor` / `.codex` / `.atomcode` / `.mcp.json` 导入资产 |
| `internal/schedule` | `~/.opentmd/schedule.json` | 持久定时任务；TUI tick 轮询到期任务并发送 prompt |
| `internal/worktree` | git | worktree 列表 / 新增 / 删除 / 清理，用于并行分支开发 |

## Plugin

`plugin.json` 是唯一必需文件：

```json
{
  "name": "my-plugin",
  "description": "团队规范与专用 Agent",
  "version": "1.0.0",
  "skills": "skills",
  "agents": "agents",
  "rules": "rules"
}
```

- `plugin.Load(workDir)` 按「用户级 → 项目级」顺序发现插件；同名后者覆盖前者（由加载器决定）。
- `plugin.AssetDirs(workDir, kind)` 返回参与加载的目录列表，`internal/skill`、
  `internal/agentdef`、`internal/rules` 都会把它追加到自己的搜索路径末尾，因此
  **插件里的资产与内置目录里的同名资产遵循同一套覆盖规则**。
- `plugin.Install(workDir, src, scope)` 把 `src` 复制到目标 scope 目录并校验
  `plugin.json`；`plugin.Remove` 只允许删除插件根目录下的路径（`underRoot` 校验），
  避免 `..` 逃逸。

## Spec

Spec 与 Rules 的区别：Rules 是「约束」，按目录层级累积；Spec 是「本次任务的固定输入」，
由用户显式 pin，通常是一份设计文档或接口契约。

- `spec.Pin(workDir, path, name)` 把文件复制进 `.opentmd/specs/<name>.md`（默认用文件名），
  `spec.Unpin` 删除；单个 spec 上限 1 MiB。
- `spec.PromptSection(workDir)` 渲染系统提示中的 `## Specs` 段，总量上限 128 KiB，
  超出按顺序截断并标注。

## Import（迁移）

`migrate.Scan(workDir)` 只读扫描，返回 `Asset{Kind, Name, Source, Origin, Dest}`：

| Kind | 来源 |
|---|---|
| `instructions` | `CLAUDE.md`、`AGENTS.md`、`GEMINI.md`、`.cursorrules`、`.github/copilot-instructions.md` |
| `skill` | `.claude/skills`、`.cursor/skills`、`.codex/skills`、`.atomcode/skills`、`.opentmd/skills` |
| `agent` | `.claude/agents`、`.atomcode/agents` |
| `rule` | `.claude/rules`、`.cursor/rules` |
| `mcp` | `.mcp.json`、`.claude/mcp.json`、`.cursor/mcp.json` |

`migrate.Import` 写入时**不覆盖已有文件**（同名跳过并记录），MCP 配置按 server 名合并。
导入的 instructions 落到 `OPENTMD.md`（若已存在则跳过），便于后续手工合并。

## Schedule

`schedule.Store` 是一个小 JSON 文件，`Task{ID, Prompt, Every, Next, Enabled, LastRun}`：

- `ParseInterval` 接受 `30s` / `10m` / `2h` / 纯数字（分钟）。
- TUI 在 `tickMsg`（120ms）里调用 `pollSchedule()`，每 50 tick（约 6s）检查一次 `Due(now)`，
  一次只触发一个任务，并在任务运行（`busy`）时跳过，避免叠加回合。
- 任务只是「发送一条 prompt」，因此同样走 `UserPromptSubmit` hook、权限与回合预算。

## Worktree

`worktree` 是 `git worktree` 的薄封装，用于「同一个仓库、多个分支并行」：

- `Available(ctx, dir)` 判断是否在 git 仓库内。
- `List` 解析 `git worktree list --porcelain`。
- `Add(ctx, dir, path, branch, createBranch)`、`Remove(ctx, dir, path, force)`、`Prune`。
- 典型用法：`/worktree add ../repo-feature feature-x`，然后在另一个终端 `cd` 进去运行
  `opentmd`，两个会话互不干扰工作区。

## 与 TUI 的关系

这些能力全部通过 `/` 命令暴露（见 [命令参考](../user-guide/commands.md)），实现集中在
`internal/tui/commands_extra.go`：

- `handleExtraSlash` 是二级命令分发器，在 `handleSlash` 里先于主 `switch` 调用。
- 需要异步的命令（`/team`、`/upgrade`）返回 `tea.Cmd`，结果通过 `noticeMsg` 回到会话记录。
- 命令名同时登记在 `internal/tui/slash.go` 的 `slashCommands` 与 `/help` 文本中，
  新增命令时三处必须同步（另加 `docs/user-guide/commands.md`）。
