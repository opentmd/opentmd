# Security Policy

OpenTMD 是一个会在本机读写文件、执行命令并连接模型 Provider 的 Agent。
我们重视安全问题，并优先处理可能导致未授权访问、凭据泄露或远程代码执行的问题。

## Supported versions

| 版本 | 支持 |
|---|---|
| 最新 release（`v0.x` 最新补丁） | ✅ |
| 更早的 `v0.x` | ❌ 请升级到最新版 |

## Reporting a vulnerability

**请不要在公开 issue 中披露漏洞细节。**

请通过 GitHub 私密安全公告报告：

- <https://github.com/opentmd/opentmd/security/advisories/new>

报告中请尽量包含：

- 受影响版本（`opentmd --version`）与平台
- 复现步骤或最小 PoC
- 影响范围（凭据泄露 / 任意命令执行 / 越权读写 / 拒绝服务等）
- 是否已在公开渠道出现

我们会在 **72 小时内确认收到**，并在 **7 天内给出初步评估**。
修复发布前请避免公开细节；修复后会在 CHANGELOG 与安全公告中致谢（除非你要求匿名）。

## Scope

以下问题属于安全范围：

- 绕过 `internal/permission` 审批、敏感路径保护、工作区信任或 plan 模式
- 通过工具输出、MCP、Hooks、Skills、Rules、Session 文件等路径导致凭据泄露或任意代码执行
- Provider/HTTP 客户端中的 SSRF、认证绕过、证书校验缺失
- 会话事件日志、配置文件、凭据存储的越权读取或写入
- 发布/升级链路的校验绕过（sha256、下载路径、原子替换）

以下通常不属于安全漏洞（但仍欢迎报告）：

- 模型产生的错误建议或幻觉内容
- 需要用户先执行 `-y` / `/auto-run` / 信任不可信目录才能触发的问题
- 第三方 Provider / MCP server 自身的行为
- 纯文本提示词注入（若不能进一步突破上述边界）

## Security model

OpenTMD 的边界与已知限制见：

- [权限模型](https://www.opentmd.com/zh/permission.html)
- [工作区信任](https://www.opentmd.com/zh/trust.html)
- [Daemon 与审批](https://www.opentmd.com/zh/daemon.html)
- [MCP](https://www.opentmd.com/zh/mcp.html)

请注意：OpenTMD 不是 OS 级沙箱。请勿在不可信仓库中放宽审批或使用
`--dangerously-skip-permissions`。

## Safe harbor

在遵守本政策、不访问他人数据、不破坏服务的前提下进行的安全研究，我们不会采取法律行动。
