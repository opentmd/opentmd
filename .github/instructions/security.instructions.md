---
description: 安全基线：不提交密钥、权限 deny 优先、不削弱审批与 SSRF 防护
applyTo: "**/*"
---

# 安全基线

- 禁止把 API Key、token、私钥提交进仓库或写入示例配置的真实值。
- 权限规则 `deny` 优先于 `allow`；不要默认打开 auto-approve。
- 不要削弱 plan mode、审批认领、web_fetch SSRF 防护或 hook 超时。
- 遥测默认关闭；序列化前脱敏。
- 日志与 `OPENTMD_WIRE_DUMP` 可能含敏感内容，文档中需提醒。
