# T-002 OS 级沙箱（bash）

状态：✅ · 需求：SEC-01 · 优先级：P0

> **实现说明**：`internal/shell/sandbox.go`（bwrap 后端，`BwrapArgs` 纯函数 + `NewSandbox` 失败关闭）、`RunSandboxed`/`StartSandboxed`；`[sandbox]` 配置见 `internal/config`；`Runtime` 仅对 agent 的 `bash`/`bash_start` 生效。`describe_self` 与 `/status` 显示状态。仅 Linux；macOS（seatbelt）与 Windows 留待后续。测试：`tests/internal/shell/sandbox_test.go`（无 bwrap 时集成用例自动跳过）。

## 目标

`bash`/`run_shell`（及后台任务）可选在受限环境运行：写入限制在工作区与临时目录，可选断网。
沙箱不可用时给出明确降级提示，不静默放行。

## 现状（代码落点）

- 命令执行：`internal/shell/exec.go`、`shellcmd.go`、`jobs.go`、`proc_unix.go`、`proc_windows.go`。
- 权限分级：`internal/permission/permission.go`、`rules.go`；沙箱**不替代**审批，是第二道防线。
- 配置：`internal/config/config.go`（TOML，新增 `[sandbox]`）。

## 设计要点

- 配置：
  ```toml
  [sandbox]
  enabled = false          # 默认关，分阶段开启
  mode = "workspace-write" # read-only | workspace-write
  network = true           # false 则断网
  extra_writable = []      # 额外可写目录
  ```
- 后端（先 Linux）：优先 `bwrap`（bubblewrap），其次 landlock；macOS 用 `sandbox-exec`（后续）；Windows 暂不支持并提示。
- 抽象：`internal/shell` 新增 `Sandbox` 接口，`Wrap(cmd, policy) (*exec.Cmd, error)`；`Available()` 探测。
- `enabled=true` 但后端缺失：命令**不执行**，返回明确错误与安装指引（fail-closed）；可由用户显式 `fallback = "ask"` 改为审批后无沙箱运行。
- 沙箱内路径：工作区读写、`$TMPDIR` 读写、系统目录只读、`~/.ssh` 等敏感目录不挂载。
- 与 `RequireApprovalAlways` 并存：沙箱不会降低审批级别。
- `/status` 与 `describe_self` 展示沙箱状态。

## 实施步骤

1. `Sandbox` 接口与 `policy` 结构、探测函数。
2. Linux bwrap 后端；命令行构造单测（不真正运行 bwrap 的纯函数测试）。
3. 接入 `shell` 执行与 `bash_start`；后台 job 同样包裹。
4. 配置与 `/status` 展示；降级与错误文案（中文）。
5. 文档：`architecture/permission.md` 增加「沙箱」章节，`user-guide/configuration.md`。

## 测试

`tests/internal/shell/sandbox_test.go`：
- 策略 → bwrap 参数的构造（路径、断网、只读）；
- 后端缺失时 fail-closed；
- 带 `bwrap` 的环境通过 `testing.Short()` 之外的条件跳过集成用例（写工作区外失败、写工作区成功）。
不得访问网络。

## 文档与变更记录

`README.md`、`../opentmd-docs/architecture/permission.md`、`user-guide/configuration.md`、`CHANGELOG.md`。

## 验收标准

- 开启后沙箱内写工作区外失败；工作区内读写正常；
- 后端缺失时有明确提示且命令不执行；
- 默认关闭时行为与现状完全一致；
- 全量测试与布局检查通过。

## 风险与不做

- 跨平台差异大：本任务仅承诺 Linux；macOS/Windows 另开任务。
- 沙箱内工具链可能缺依赖（如 Go 缓存目录）：提供 `extra_writable`，文档给出常见配置。
