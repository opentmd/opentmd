# 项目结构

## 目录布局

```
opentmd-cli/
├── cmd/opentmd/              # CLI 入口（Cobra）
│   ├── main.go               # 根命令、login、config
│   ├── daemon.go             # daemon 子命令
│   ├── mcp.go                # mcp 子命令
│   ├── telemetry.go          # telemetry status/enable/disable/dump/clear/upload
│   ├── upgrade.go            # upgrade 自升级子命令
│   └── output.go             # Headless 输出
├── internal/                 # 内部包
│   ├── agent/                # Agent 编排、compact、子 Agent、提示词片段
│   ├── agentdef/             # 自定义子 Agent 定义（.opentmd/agents）
│   ├── bookmark/             # 会话书签
│   ├── cliname/              # CLI 名称与数据目录解析
│   ├── compaction/           # 对话压缩
│   ├── config/               # TOML 配置、Provider 预设、代理
│   ├── daemon/               # HTTP SSE 服务
│   ├── dap/                  # Debug Adapter Protocol 客户端（未接线，见 architecture/dap.md）
│   ├── deepseek/             # OpenAI 兼容客户端
│   ├── diagnostics/          # LSP 诊断工具封装
│   ├── filehistory/          # 文件修改历史（/undo、/rewind）
│   ├── fileio/               # 文件读写与编辑
│   ├── frontmatter/          # markdown frontmatter 解析
│   ├── glob/                 # 文件模式匹配
│   ├── graph/                # Go 代码图谱（trace_*、find_references）
│   ├── grep/                 # 内容搜索
│   ├── hook/                 # Hooks 系统
│   ├── i18n/                 # CLI zh/en 文案（MsgID + 穷尽检查）
│   ├── llm/                  # LLM 类型与接口
│   ├── lsp/                  # LSP 客户端
│   ├── mcp/                  # MCP 客户端
│   ├── memory/               # 持久记忆（本地 / 项目 / 全局）
│   ├── migrate/              # /import 从其它 Agent 迁移资产
│   ├── pathutil/             # 路径归一化与越界校验
│   ├── permission/           # 权限审批与规则匹配
│   ├── plugin/               # 插件包（plugin.json）
│   ├── pricing/              # 模型价格与费用估算
│   ├── project/              # 项目根定位、技术栈探测
│   ├── provider/             # Provider 工厂与 config test 探测
│   ├── quality/              # /quality 项目检查
│   ├── rules/                # Rules 加载
│   ├── schedule/             # 定时任务（schedule.json）
│   ├── semantic/             # tree-sitter 符号分析
│   ├── session/              # 会话持久化（events + index）
│   ├── setup/                # 首次启动向导
│   ├── shell/                # 命令执行引擎与后台任务
│   ├── skill/                # Skills 系统
│   ├── spec/                 # 固定 Spec 文档注入
│   ├── telemetry/            # 可选匿名遥测（默认关闭、脱敏、NDJSON 队列）
│   ├── tool/                 # 工具注册、执行、外存与补丁
│   ├── trust/                # 目录信任状态
│   ├── tui/                  # Bubble Tea TUI
│   ├── updater/              # 升级检查（/upgrade）
│   ├── upgrade/              # 二进制下载与替换
│   ├── web/                  # web_search / web_fetch
│   ├── webui/                # daemon 内嵌浏览器工作台（SSE 聊天 + 审批弹窗）
│   └── worktree/             # git worktree 管理
├── tests/                    # 全部测试实体（*_test.go、testdata；镜像 internal/ 路径）
│   ├── go.mod                # 嵌套模块，避免 go test ./... 重复扫描
│   ├── README.md
│   └── internal/…            # 如 agent/budget_test.go、daemon/testdata；包目录内为相对符号链接
├── .opentmd/                 # OpenTMD 项目级 skills/agents/rules（运行时加载）
├── .claude/                  # Claude Code skills/agents/rules
├── .cursor/                  # Cursor skills + rules(*.mdc) + agents
├── .atomcode/                # AtomCode skills/agents/rules/memory
├── .github/                  # Copilot instructions/prompts/skills/agents + workflows
├── packages/npm/             # npm 分发（@opentmd/cli）
├── extensions/vscode-opentmd/ # VS Code 扩展
├── docker/                   # Docker 镜像
├── scripts/                  # install / build / deploy / uninstall
├── docs/                     # 文档中心
│   ├── user-guide/           # 用户指南
│   ├── architecture/         # 架构设计
│   ├── development/          # 开发指南
│   └── atomcode/             # AtomCode 参考实现
├── opentmd                   # 仓库内快捷启动脚本
├── go.mod
└── LICENSE
```

## 依赖关系

```
cmd/opentmd
  └── internal/agent
        ├── internal/tool ── internal/{fileio,shell,grep,glob,lsp,mcp,skill,...}
        ├── internal/session
        ├── internal/memory
        ├── internal/compaction
        ├── internal/hook
        └── internal/provider ── internal/deepseek
```

`internal/dap` 目前**没有任何导入方**（未接线），不在上面的依赖链上；接线时再补。
`internal/daemon` 与 `internal/webui` 只通过稳定的 HTTP/SSE 表面暴露能力，禁止直接导入
`internal/provider` / `internal/deepseek`（由 `tests/internal/daemon/contract_test.go` 强制）。

## 脚本说明

| 脚本 | 用途 |
|------|------|
| `scripts/install.sh` | curl / 本地安装（release 下载 + sha256 校验 + 原子安装） |
| `scripts/uninstall.sh` | 分组卸载（二进制 / credentials / 状态） |
| `scripts/build.sh` | 编译、vet、测试、交叉发布 |
| `scripts/check-test-layout.sh` | 强制测试实体只在 `tests/`（包目录仅允许相对符号链接） |
| `scripts/check-docs-links.sh` | 校验文档相对链接与站点导航完整性 |
| `scripts/deploy-local.sh` | 构建并原子替换 PATH 中的 `opentmd` |
| `scripts/run-local.sh` | 仓库内 `opentmd` 启动（源码更新自动重建） |
| `scripts/setup-mirror.sh` / `mirror-env.sh` | 国内 Go/npm 镜像配置 |
| `scripts/sysinfo.sh` | 收集本机环境信息（支持 `--json`），用于报 issue |
| `scripts/lib/common.sh` | 公共 Bash 函数库（日志、错误栈、镜像源） |
| `packages/npm/scripts/build.sh` | npm 平台包发布 |

各脚本的完整参数与行为见 [脚本参考](scripts.md)。

## 配置与数据目录

`~/.opentmd/` 中 `sessions/` `plugins/` `skills/` 由 `config.Ensure()` 启动时创建
（`config.LayoutDirs`），其余文件按需惰性生成：

```
~/.opentmd/
├── config.toml       # 主配置（首次启动生成）
├── mcp.json          # MCP 服务器
├── hooks.json        # Hooks
├── memory.md         # 全局记忆
├── sessions/         # 会话事件日志（<id>.events + <id>.index）
├── skills/           # Skills 模板（含 example 示例）
├── plugins/          # 插件目录（<name>/plugin.json）
├── agents/           # 自定义 Agents（可选）
├── rules/            # Rules（可选）
├── specs/            # 全局 Spec（/spec pin，可选）
├── schedule.json     # 定时任务（/schedule，可选）
├── bookmarks.json    # 目录书签（/cd pin，可选）
└── wire-dump/        # OPENTMD_WIRE_DUMP=1 时的请求体转储（可选）
```

项目级资产放在 `<project>/.opentmd/` 下，与用户级同构（`skills/` `agents/` `rules/`
`specs/` `plugins/` `local/` `graph.gob`）。大工具输出临时落在
`$TMPDIR/opentmd-artifacts/`。
