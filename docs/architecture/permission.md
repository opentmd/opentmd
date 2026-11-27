# 权限模型 (Permission)

## 权限级别

| 级别 | 常量 | 说明 |
|------|------|------|
| 自动允许 | `AutoApprove` | 读操作自动执行（read_file, grep, glob, web_search 等） |
| 需审批 | `RequireApproval` | 写操作需用户确认（write_file, edit_file, bash, MCP 工具） |
| 总需审批 | `RequireApprovalAlways` | 高危操作每次均需确认（写文件到工作区外、危险 shell 命令） |

## 权限分类规则

```
read_file, grep, glob, list_directory, ast_grep, todo_sources → AutoApprove（工作区外读仍分级）
write_file, edit_file, search_replace               → RequireApproval（工作区外 Always）
bash, run_shell, bash_start, pwsh                   → RequireApproval（危险命令 Always）
apply_patch, parallel_edit_files, import_patch      → RequireApproval
open_file                                           → RequireApproval
schedule_create / update / delete                   → RequireApproval
memory（action=add/remember/forget/remove）         → RequireApproval；list 为 AutoApprove
ask_user, recall, list_sessions, report_finding     → AutoApprove
describe_self, list_skills, fetch_output, repo_architecture → AutoApprove
mcp__* 默认                                         → RequireApproval
mcp__* 且 annotations.readOnlyHint=true
        且 destructiveHint!=true                    → AutoApprove + plan 可调用 + 可并行
```

## 工作区外路径（对齐 atomcode permission-model）

路径先展开 `~`、解析相对 `..` 与符号链接后再判断是否位于工作区内。

| 场景 | 结果 |
|------|------|
| 工作区内 | `AutoApprove`（写操作仍为 `RequireApproval`） |
| 工作区外，非敏感 `list_directory` / `glob` | `AutoApprove` |
| 工作区外，非敏感 `read_file` / `grep` | `RequireApproval` |
| 工作区外，敏感路径读取/枚举 | `RequireApprovalAlways` |
| 工作区外，任何写入 | `RequireApprovalAlways` |

敏感路径：`/etc` `/usr` `/var` `/root` 等系统前缀（`/usr/local`、`/var/tmp` 例外）、`~/.ssh` `~/.aws` `~/.gnupg` `~/.config`、shell 配置、`.env`、`id_rsa`、`.pem/.key` 等。

## 危险 shell 检测

以下模式会被识别为 `RequireApprovalAlways`：

`rm -rf`, `rm -fr`, `sudo `, `mkfs`, `dd if=`, `:(){`, `chmod -r`,
`> /dev/sd`, `shutdown`, `reboot`, `curl | sh`, `wget | sh`,
`git push --force/-f`, `git reset --hard`, `drop table`, `drop database`

## 审批会话流

```
工具执行请求
    ↓
权限检查 (Check)
    ├─ AutoApprove → 直接执行
    ├─ RequireApproval
    │     ├─ 已 session grant → 直接执行
    │     └─ 未 grant → 请求用户审批
    │           ├─ Y/y → AllowOnce（仅本次）
    │           ├─ A/a → AllowSession（本会话内）
    │           └─ N/n → Deny
    └─ RequireApprovalAlways → 请求用户审批（不受 session grant 绕过）
```

### 审批关联 ID

每个审批请求带：

```go
type Request struct {
    ID     string // approval_id，唯一
    CallID string // 对应模型 tool_call id
    Tool, Args, Reason string
    Level  Level
}
```

- TUI 响应通道传递 `{id, decision}`，`resolveApproval` 只接受与当前请求 ID 匹配的答案；过期答案被忽略，通道关闭时 fail-closed。
- daemon 的 `permission_request` SSE 同时发送 `approval_id` / `request_id` / `call_id`；`POST /permission/respond`（或 `/chat/permission`）按 `approval_id`（兼容 `request_id`）认领。
- `deliverPermission` **只认领一次**：首次响应即从待处理表删除，重复/过期响应返回 404。
- 超时、上下文取消、通道失败一律 `Deny`。
- read-only MCP 工具在审批中间件直接放行，与 plan 模式放行、并行执行使用同一 `readOnlyHint` 判定。

### 执行中间件顺序

`internal/tool/middleware.go`：plan mode → 参数修复/类型纠正 → PreToolUse hooks → 权限/审批 → handler → Post hooks。审批看到的是修复后的实际参数。

## 跳过所有权限 (--dangerously-skip-permissions)

```bash
opentmd -y                   # 交互 TUI，所有工具自动批准
opentmd -y -p "运行测试"     # Headless，无任何提示
```

传入 `-y` / `--dangerously-skip-permissions` 时：

- 工具运行时的 `OnApproval` 替换为 `permission.AutoHandler()`，对所有请求（包括 `RequireApprovalAlways`）返回 `AllowOnce`
- TUI 不安装交互式审批处理器，保留自动处理器
- TUI 状态栏显示红色 `⚠ BYPASS` 徽章
- 同时隐含 `--trust`，自动信任工作区

> 适用场景：CI/CD 流水线、自动化评测框架、完全可信的本地沙箱环境。

## 实现

- `internal/permission/permission.go` — Store、Classify、Check、决策枚举
- `internal/tool/middleware.go` — 权限/审批中间件与 approval id
- `internal/tool/runtime.go` — plan / MCP read-only 判定

## allow / deny 规则

`internal/permission/rules.go`，配置于 `config.toml` 的 `[permissions]`：

```toml
[permissions]
allow = ["bash(git status*)", "bash(go test)", "write_file(docs/*)"]
deny  = ["bash(rm -rf *)", "write_file(*.env)"]
```

- 规则形如 `工具名` 或 `工具名(模式)`；模式匹配 bash 的命令、文件工具的 `path`，其他工具匹配原始参数。`*` 任意串、`?` 单字符；无通配符时按前缀匹配（`bash(go test)` 覆盖 `go test ./...`）。
- 判定顺序：**deny 规则 → 内置分类 → allow 规则**。命中 deny 返回 `Denied`，`Runtime.Execute` 直接拒绝、不弹审批。
- allow 只能把「需要审批」降为自动通过；`RequireApprovalAlways`（危险命令、敏感路径、工作区外写入）不受 allow 影响。
