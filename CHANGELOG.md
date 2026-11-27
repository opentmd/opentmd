# Changelog

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [Semantic Versioning 2.0.0](https://semver.org/lang/zh-CN/)。

产品版本以仓库根目录 `VERSION` 为唯一来源；Git tag 为 `v` + VERSION
（例如 `0.1.0` → `v0.1.0`）。

## [Unreleased]

### Added

- 企业级版本管理：`VERSION`、`internal/version`、发布通道（stable/beta/nightly）、
  `scripts/release.sh` / `scripts/check-version.sh`

## [0.1.0] - 2026-11-28

### Added

- OpenTMD-Cli 初始可发布基线（TUI / headless / daemon、工具系统、升级与分发）
