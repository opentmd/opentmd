# Copilot Instructions — OpenTMD-Cli

OpenTMD-Cli is an open-source terminal AI coding assistant, shipped as a single Go binary (`opentmd`). Module: `github.com/opentmd/opentmd-cli` (Go 1.22+). Docs are written in Chinese; `OPENTMD.md` is the project-level instruction file (same role as `CLAUDE.md`).

## Build, test, lint

```bash
./scripts/build.sh                 # → bin/opentmd (CGO_ENABLED=0, -trimpath, -X main.Version)
./scripts/build.sh --test          # go test ./... then build
VERSION=0.1.0 ./scripts/build.sh --release   # cross-compile → dist/
USE_CN_MIRROR=0 ./scripts/build.sh # mirrors are on by default (scripts/mirror-env.sh)

go build ./...
go test ./...
go test ./internal/session/...                 # one package
go test ./internal/config -run TestName -v     # one test
```

- **MANDATORY test layout**: every `*_test.go` and `testdata/` payload lives under `tests/<package-relative-path>/`; package directories contain only relative symlinks (e.g. `internal/agent/budget_test.go -> ../../tests/internal/agent/budget_test.go`). Never create a regular test file or real `testdata/` inside `internal/` or `cmd/`. New test: write the body in `tests/`, then `ln -s`. Enforce with `./scripts/check-test-layout.sh` (also run by `build.sh --test` and CI). Rule: `.cursor/rules/test-location.mdc`. See `tests/README.md`.
- **Enterprise versioning**: product version SSOT is repo-root `VERSION`; runtime via `internal/version` (ldflags Version/Commit/Date/Channel). Keep `CHANGELOG.md` updated. Use `./scripts/release.sh bump|tag` and `./scripts/check-version.sh`. Do not hardcode product versions in Go sources. Channels: stable/beta/nightly (`opentmd upgrade --channel`). See `../opentmd-docs/development/versioning.md`.
- CI (`.github/workflows/ci.yml`): `go mod tidy`, `go build`, layout + version gates, `go test -count=1` on Go 1.22 and 1.23, plus `golangci-lint` (default config).
- Unit tests must not hit the network; session tests use temp dirs.
- VS Code extension: `cd extensions/vscode-opentmd && npm run compile` (or `./scripts/build.sh --vscode`).
- Docs site: `cd ../opentmd-docs/site && npm install && npm run build`.

## Architecture

Modular monolith: `cmd/opentmd` (thin main) → `internal/cli` (Cobra: root/TUI, `login`, `config`, `daemon`, `mcp`, headless `-p`) → `internal/agent` (multi-step orchestrator) which composes:

- `provider` (factory: OpenAI-compatible / Ollama) → `deepseek` (HTTP/SSE client) with types/interfaces in `llm`
- `tool` (registry + runtime) backed by `fileio`, `shell` (interpreter chosen by `shell.Shell()`: `pwsh`/`powershell` on Windows, `$OPENTMD_SHELL`/`$SHELL`/`bash`/`sh` on Unix), `grep`, `glob`, `lsp`, `mcp`, `skill`, `web`, `semantic` (tree-sitter), `diagnostics`
- `session` (JSON persistence), `memory` (memory.md global + project), `compaction` (`/compact`), `hook`, `permission`, `trust`, `config` (TOML)
- extension packages: `plugin` (a `plugin.json` dir of skills/agents/rules, appended to all three loaders), `spec` (pinned docs injected as `## Specs`), `migrate` (`/import` from CLAUDE.md, `.claude`/`.cursor`/`.codex`/`.atomcode`, `.mcp.json`), `schedule` (`~/.opentmd/schedule.json`, polled from the TUI tick), `worktree` (git worktree list/add/remove/prune)

Three front-ends share the same agent loop: `tui` (Bubble Tea), headless `-p`/`--prompt-file` (`Agent.ChatToWriter`), and `daemon` (HTTP SSE `POST /chat`).

Agent turn flow: `UserPromptSubmit` hook → load session → build system prompt (memory + `OPENTMD.md` project instructions + skills) → stream from provider → on tool call: `PreToolUse` hook → permission check → execute → `PostToolUse` hook (fire-and-forget) → loop.

User data lives in `~/.opentmd/` (config.toml, mcp.json, hooks.json, memory.md, sessions/), created by `config.Ensure()`. Project-level `.opentmd/` (hooks.json, mcp.json, skills/*/SKILL.md, local/) is also read. Detailed per-module docs: `../opentmd-docs/architecture/*.md`.

## Agent (`internal/agent`)

- `Agent.ChatWithStatus` is the single entry for TUI, headless and daemon: `UserPromptSubmit` hook → session history → `runLoop`; user and assistant messages are saved to the session only after the loop succeeds.
- `runLoop` iterates until the model returns no tool calls, bounded by `stepBudget` (`budget.go`): `agent.max_iterations` base (config default 0 = unbounded) + when capped, +3 per distinct edited file (`edit_file`/`write_file`/`search_replace`/`apply_patch`), hard cap 100; `OPENTMD_TURN_MAX_ROUNDS` overrides (0 = unbounded); tool calls run sequentially via `tool.Runtime.Execute` (hooks + permission live there, not in the agent).
- `loop_guard.go` blocks repeated identical tool calls within a turn (3× with identical output, hard stop at 6×) and returns a `[Loop guard]` message as the tool result. A successful new `edit_file`/`write_file`/`search_replace` resets the window — add new state-changing tools to `stateChangingTools`.
- `buildSystemPrompt` (`prompt.go`) assembles, in order: base prompt → working dir → plan-mode notice → detected stack → project instructions → skills list → memory. Update the tool list in `baseSystemPrompt` when adding a tool.
- Plan mode (`/plan`, `Runtime.SetPlanMode`) is read-only: `planModeBlockedTool` hides/blocks `write_file`, `edit_file`, `search_replace`, `apply_patch`, `parallel_edit_files`, `import_patch`, `schedule_*`, `bash`/`run_shell` and all `mcp__*` tools. `/build` switches back.
- `internal/tool/extra.go` holds the secondary tool group registered by `registerExtraTools()`: `recall`, `list_sessions`, `memory`, `repo_architecture`, `todo_sources`, `parallel_edit_files`, `import_patch`, `report_finding`, `ask_user`, `schedule_create/list/update/delete` and the `todowrite` alias. `ask_user` needs a host handler (`tool.Options.OnAsk` / `Agent.SetAskHandler`); the TUI supplies one via `internal/tui/ask.go` (`modalAsk`), headless/daemon fall back to `default` or "proceed on your own". `report_finding` output is printed by `/findings`.
- Tool-call arguments are normalized by `tool.RepairToolArgs` (`internal/tool/jsonrepair.go`, ported from atomcode `repair.rs`) before hooks/permission checks; extend it with a test case in `jsonrepair_test.go` when a new malformed pattern shows up.
- TUI autonomy (`internal/tui/autonomy.go`, modeled on atomcode `/goal` `/loop` `/review` `/diff`): `autoState` is advanced from the `doneMsg` handler (`afterChat`); goals end on `[GOAL_ACHIEVED]` (30-round cap), self-paced loops on `[LOOP_DONE]` (50), fixed-interval loops re-fire via `loopTickMsg` guarded by `gen`. Cancelling a turn or any error stops the run. New slash commands must be added in three places: `slashCommands` (slash.go), `handleSlash` and the `/help` text (tui.go), plus `../opentmd-docs/user-guide/commands.md`. Commands in the secondary surface (`/mode`, `/toolbox`, `/spec`, `/plugin`, `/import`, `/team`, `/schedule`, `/worktree`, `/webui`, `/browser`, `/proxy`, `/openrouter`, `/upgrade`, `/logout`, `/whoami`, `/theme`, `/language`, `/showinject`, `/raw`, `/read`, `/view`, `/paste`, `/transcript`, `/errors`, `/followup`, `/cancel-all`, `/guide`, `/welcome`, `/onboarding`, `/patch`) live in `internal/tui/commands_extra.go` and are dispatched by `handleExtraSlash` before the main `switch`; async ones return a `tea.Cmd` that emits `noticeMsg`.
- `/compact [focus]` summarizes older session messages (`agent/compact.go`, `internal/compaction`).

## Code graph (`internal/graph`)

- `Index.Build` parses Go files with `go/parser`, recording symbols (func/method/type), call edges (plain, `pkg.Func`, method calls, with file:line) and imports; cached as gob at `.opentmd/graph.gob`. `Runtime.Execute` calls `Index.MarkDirty()` after write/edit/bash tools; the next query lazily rebuilds. Bump `cacheVersion` whenever the `Graph` layout changes so stale caches rebuild.
- Edges are name-based (no type resolution): callee matching goes through `base()`/`matches()`, so same-named functions in different packages are conflated.
- Tools (`find_references`, `trace_chain`, `blast_radius`, `trace_callers`, `trace_callees`, `file_dependencies`) are registered in `tool/runtime.go` only when the graph is available; mention new ones in `baseSystemPrompt`.

## Skills (`internal/skill`)

- A skill is `<dir>/SKILL.md` with optional frontmatter (`name:`, `description:` — parsed line-by-line, not full YAML; name defaults to the directory name). The body is the template; `$ARGUMENTS` is the only substitution.
- Load order (later overrides earlier on the same name): `~/.opentmd/skills`, then for every directory from filesystem root down to the workdir: `<dir>/.claude/skills`, `<dir>/.opentmd/skills` and `<dir>/.atomcode/skills` (the latter is a legacy-compat location).
- Skills are exposed to the model through the `use_skill` tool and a "Available Skills" prompt section, and to users via `/skills [name] [args]` (expands and sends the template).
- Custom agents (`internal/agentdef`): `<dir>/agents/<name>.md` with `name`/`description`/`tools`/`model` frontmatter, loaded from `~/.opentmd/agents` then `.claude/agents`, `.opentmd/agents` root→workdir; invoked via `task` with `agent=<name>`. Empty `tools` = read-only `subAgentTools`, `*` = all; `task` is never available to sub-agents.
- Rules (`internal/rules`): `<dir>/rules/**/*.md` (same dir order), optional `description`/`paths`/`disabled`; injected every turn as a "## Rules" section after project instructions. `internal/frontmatter` is the shared parser for agents and rules.
- `project.Ensure` seeds `.opentmd/skills/example/SKILL.md`, `agents/reviewer.md`, `rules/example.md` (disabled), `mcp.json`, `hooks.json` and `local/.gitkeep`; keep the seeded content in `internal/project/layout.go` in sync with the checked-in `.opentmd/` files.

## Rules and instructions

- **Project instructions** (`internal/project/instructions.go`): in `~/.opentmd/` and the workdir, the first match of `OPENTMD.md` > `CLAUDE.md` > `.atomcode.md` > `ATOMCODE.md` (case-insensitive) is injected; capped at 1 MiB per file. `<workdir>/.opentmd.user.md` is injected as personal "User Instructions" (keep it uncommitted).
- **Permissions** (`internal/permission`): `Classify` → `AutoApprove` (read/search tools), `RequireApproval` (`write_file`/`edit_file`/`search_replace`, `apply_patch`/`parallel_edit_files`/`import_patch`, `schedule_create|update|delete`, `memory` writes, `bash`/`run_shell`, `mcp__*`), `RequireApprovalAlways` (writes outside workspace, sensitive paths such as `/etc`, `~/.ssh`, `.env`, dangerous shell like `rm -rf`, `sudo`, `git push --force`, 凭据来源+网络汇点组合见 `internal/permission/exfil.go`). Reads outside the workspace need approval; paths are resolved (`~`, `..`, symlinks) first. Behavior is aligned with `/home/jiahua/Desktop/ETC/atomcode/docs/security/permission-model.md`. Session grants (`A`) never bypass `RequireApprovalAlways`. `-y/--dangerously-skip-permissions` auto-approves everything and implies `--trust`.
- **Workspace trust** (`internal/trust`): trusted paths persist in `~/.opentmd/trusted-workspaces.json`; skip with `--trust` or `OPENTMD_SKIP_TRUST=1`.
- **Hooks** (`internal/hook`): `hooks.json` at `~/.opentmd/`, `<project>/.hooks.json` or `<project>/.opentmd/hooks.json`; events `PreToolUse`, `PostToolUse`, `UserPromptSubmit`, `SessionStart`, `Stop`/`SubagentStop` (exit 2 或 `{"decision":"block","reason":…}` 让 agent 继续一轮，同回合仅一次，payload 含 `stop_hook_active`), `PreCompact` (`additionalContext` 追加为摘要重点), `Notification` (仅通知，审批请求时触发); commands receive `OPENTMD_HOOK_EVENT`/`OPENTMD_TOOL_NAME`/`OPENTMD_HOOK_CONTEXT` and print JSON `{"action":"allow|block|modify"}` (`modify` only for pre-tool).
- **Memory** (`internal/memory`): `/remember [project] <text>`, `/forget`, `/memory`; stored as `- ` bullets in `~/.opentmd/memory.md` and `<project>/.opentmd/memory.md`, injected each turn (truncated at 4000 chars).
- When changing permission rules, hook events or plan-mode blocking, update `../opentmd-docs/architecture/permission.md` / `hooks.md` and the plan-mode list together.

## Conventions

- Tool handlers have the signature `func(ctx context.Context, args json.RawMessage) (string, error)` and are registered via `Registry.Register(llm.ToolDefinition{...}, handler)` in `internal/tool` (MCP tools are registered dynamically in `runtime.go`).
- Package names lowercase, no underscores; never ignore `err`; JSON tags are `snake_case`.
- The CLI command name is always `opentmd` (no `tmd` short name).
- New user-visible features must update the matching docs: `README.md`, `../opentmd-docs/user-guide/`, `../opentmd-docs/architecture/`, `../opentmd-docs/development/`.
- Version is injected via `-X main.Version=...`; don't hardcode it.

## Agent 配置资产

- 测试布局（path-specific）：`.github/instructions/test-location.instructions.md`
- 只读审查 agent：`.github/agents/reviewer.md`
- 测试布局 skill：`.github/skills/test-layout/SKILL.md`
- 提示词：`.github/prompts/review.prompt.md`、`.github/prompts/new-test.prompt.md`
- 其它工具的同源配置：`CLAUDE.md` / `.claude/`、`.atomcode.md` / `.atomcode/`、`.cursor/rules/`
