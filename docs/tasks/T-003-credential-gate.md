# T-003 bash 凭据外泄闸

状态：✅ · 需求：SEC-02 · 优先级：P1

> 实现说明：`internal/permission/exfil.go`（`credentialExfil`），在 `Classify` 的 bash 分支接入；`.env.example` 等模板文件不算来源。

## 目标

识别「读取凭据 + 外发」组合的 bash 命令（如 `cat ~/.ssh/id_rsa | curl …`、`curl -d "$TOKEN" …`、`env | nc …`），
强制审批，且会话授权（`A`）不可绕过。对标 AtomCode `credential_bash_gate`。

## 现状（代码落点）

- 分级：`internal/permission/permission.go` 的 `Classify`，已有敏感路径与危险命令（`rm -rf`、`sudo`、`git push --force`）。
- 规则：`internal/permission/rules.go`（deny 优先）。

## 设计要点

- 新增纯函数 `credentialExfil(cmd string) (bool, reason string)`：
  - 凭据来源：敏感路径（`~/.ssh`、`.env`、`~/.aws`、`~/.npmrc`、`~/.netrc`、`id_rsa`）、环境变量展开（`$*TOKEN|KEY|SECRET|PASSWORD*`）、`env`/`printenv`；
  - 外发汇点：`curl`/`wget`/`nc`/`scp`/`rsync`/`ssh`/`git push`/`python -c requests`；
  - 命中「来源 + 汇点」（同一命令串、管道、`&&`、`;`）→ `RequireApprovalAlways`，并在审批文案中说明原因。
- 仅来源命中（如 `cat .env`）沿用现有敏感读规则，不额外升级，减少误报。
- 解析不确定时（引号嵌套、`eval`、`bash -c`）：递归检查字符串参数；仍无法解析则保持现状，不新增拒绝。
- 不做 shell 完整解析，采用保守词法分析，文档注明局限。

## 实施步骤

1. `internal/permission/exfil.go` 与表驱动单测。
2. `Classify` 接入；审批提示带原因。
3. 更新 `architecture/permission.md`。

## 测试

`tests/internal/permission/exfil_test.go`：正例（管道、变量、heredoc）、反例（`curl https://example.com`、`cat README`、`echo $HOME`）、
会话授权后仍需审批。

## 文档与变更记录

`../opentmd-docs/architecture/permission.md`、`CHANGELOG.md`。

## 验收标准

- 正例全部 `RequireApprovalAlways`，反例保持原级别；
- 不引入对常见开发命令（`curl` 拉依赖、`git push` 普通）的误拦；
- 测试与布局检查通过。

## 风险与不做

- 无法覆盖所有混淆写法：文档明确它是「尽力而为」，与沙箱（T-002）互补。
