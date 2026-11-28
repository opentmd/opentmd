---
description: 企业级版本管理：VERSION SSOT、禁止硬编码、SemVer/CHANGELOG/通道
applyTo: "**/*"
---

# 版本管理

- 产品版本唯一来源：仓库根 `VERSION`（无前缀 `v`）。
- 运行时使用 `internal/version`；禁止硬编码产品版本字符串。
- 变更写入 `CHANGELOG.md`；发版用 `./scripts/release.sh bump|tag`。
- 升级通道：`stable` / `beta` / `nightly`。
- 详见 `../opentmd-docs/development/versioning.md`。
