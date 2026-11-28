---
name: release-build
description: 本地构建、交叉发布、企业级版本 bump/tag、通道与版本门禁相关改动时使用。
---

# 构建与发布（release-build）

用户参数: $ARGUMENTS

## 版本 SSOT

- 产品版本：仓库根 `VERSION`
- 运行时：`internal/version`（ldflags 注入）
- 变更：`CHANGELOG.md`
- 门禁：`./scripts/check-version.sh`

## 命令

```bash
./scripts/build.sh                 # → bin/opentmd（读 VERSION）
./scripts/build.sh --test          # 布局 + 版本门禁 + 测试 + 构建
./scripts/build.sh --vet --test
./scripts/release.sh bump patch    # 或 minor / major / X.Y.Z
./scripts/release.sh tag           # annotated tag v$(cat VERSION)
./scripts/build.sh --release
```

## 约定

- `CGO_ENABLED=0`、`-trimpath`、注入 `internal/version.*`（不要再用 `-X main.Version`）。
- 不要硬编码版本号进源码。
- Tag 必须等于 `VERSION`；CI release 会校验。
- 通道：stable / beta / nightly。
- 改脚本时同步 `../opentmd-docs/development/versioning.md`、`release.md`、`scripts.md`。
