# Changelog

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [Semantic Versioning 2.0.0](https://semver.org/lang/zh-CN/)。

产品版本以仓库根目录 `VERSION` 为唯一来源；Git tag 为 `v` + VERSION
（例如 `0.1.0` → `v0.1.0`）。

## [Unreleased]

## [0.2.0] - 2026-11-29

### Added

- 企业级版本管理：`VERSION`、`internal/version`、发布通道（stable/beta/nightly）、
  `scripts/release.sh` / `scripts/check-version.sh`
- Dependabot：Go modules、GitHub Actions、VS Code 扩展依赖的定期更新
- 开源仓库基线：CodeQL、Dependency Review、OpenSSF Scorecard、govulncheck、
  `-race` 与 gofmt CI；发布产物增加 build provenance 与 `SHA256SUMS`，
  npm 发布启用 provenance；补齐 issue/PR 模板与 Dependabot 分组。
- Release 流水线门禁：推送 `v*` tag 后先跑与 CI 对齐的 test / race / lint /
  VS Code 编译，全部通过后才交叉编译与发布

### Changed

- GitHub 仓库链接与默认发布源统一为 `opentmd/opentmd`（修复 README CI 徽章、
  安装/卸载脚本、升级默认仓库指向不存在的 `opentmd-cli`）
- 许可证统一为 **MIT**（替换误放的 Apache-2.0 模板 `LICENSE`），与 README / npm / VS Code /
  TUI 文案及 `CONTRIBUTING.md` 口径一致；版权声明为 `OpenTMD Contributors`
- 维护者本机脚本（`claude.sh` / `codex.sh` / `git_sync.sh`）迁至 `scripts/dev/` 并 gitignore，
  仅保留目录说明 `scripts/dev/README.md`
- 对外文档（用户手册、架构、开发指南与文档站点）迁至独立仓库
  [`opentmd-docs`](https://github.com/opentmd/opentmd-docs)（www.opentmd.com）；
  本仓库 `docs/` 仅保留内部资料，站点的 Pages 构建与导航检查随文档仓库维护。
- 整理内部文档：任务清单合并为 `docs/roadmap.md`，移除已被 PRD / 对外安装指南覆盖的
  `Task01`/`Task02`、无关提示词草稿，以及 `docs/dev-notes/` 联调笔记。
- Go toolchain 升级到 `go1.27.4`（修复标准库漏洞），`govulncheck` 转为强制门禁；
  CI 仍保留 Go 1.22 最小版本兼容检查。
- golangci-lint 升级到 v2.15.0，新增 `.golangci.yml` 基线配置并清零历史告警。
- 修复 npm 发布 provenance 校验：核心包与各平台包统一写入 `homepage` /
  `repository`，仓库 URL 规范为 `https://github.com/opentmd/opentmd`。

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
