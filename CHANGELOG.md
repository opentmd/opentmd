# Changelog

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [Semantic Versioning 2.0.0](https://semver.org/lang/zh-CN/)。

产品版本以仓库根目录 `VERSION` 为唯一来源；Git tag 为 `v` + VERSION
（例如 `0.1.0` → `v0.1.0`）。

## [Unreleased]

## [0.1.7] - 2026-11-28

### Added

- 开源仓库基线：CI（gofmt / race / golangci-lint v2 / govulncheck）、Dependabot、
  issue/PR 模板；Release 流水线在交叉编译前增加 test / race / lint / vscode 门禁
- `.golangci.yml` 与发布产物 provenance / `SHA256SUMS` 对齐

### Changed

- GitHub 仓库链接与默认升级源统一为 `opentmd/opentmd`（修复 README CI 徽章与安装脚本）
- 许可证统一为 **MIT**（版权：OpenTMD Contributors）
- 清理 golangci-lint 历史告警（errcheck / gosimple / ineffassign）并 gofmt 全量包

## [0.1.0] - 2026-11-28

### Added

- OpenTMD-Cli 初始可发布基线（TUI / headless / daemon、工具系统、升级与分发）
