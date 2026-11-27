# 发布指南

## GitHub Release（自动）

推送 `v*` tag 后，`.github/workflows/release.yml` 自动执行：

1. 交叉编译 linux / darwin / windows（amd64/arm64，Windows 仅 amd64）
2. 创建 GitHub Release 并上传资产
3. 使用 Environment `Configure NPM` 中的 `NPM_TOKEN` 发布 npm 包

```bash
git tag v0.1.1
git push origin v0.1.1
```

### GitHub 环境配置

在 **Settings → Environments → Configure NPM** 中：

| 项 | 配置 |
|----|------|
| **Environment secrets** | 名称 `NPM_TOKEN`，值为 npm automation token（bypass 2FA） |
| **Deployment branches and tags** | 选 **No restriction**，或添加 tag 规则 `v*` |

> 常见失败原因：secret 已添加，但 **Deployment branches and tags** 仅允许 `main` 等分支，**tag 发布（`v0.1.4`）无法读取 environment secrets**，表现为 `NPM_TOKEN is empty`。

备选：在 **Settings → Secrets and variables → Actions → Repository secrets** 添加同名 `NPM_TOKEN`（不依赖 environment 分支规则，推荐与 environment secret 二选一或同时配置）。

> 日志里 token 显示为空是正常的（GitHub 脱敏）。

## GitHub Release（手动）

### 1. 交叉编译并打包

```bash
VERSION=v0.1.0 ./scripts/build.sh --release
ls -lh dist/
```

`--release` 的产物与 `.github/workflows/release.yml` 完全一致，已包含 `.tar.gz`、Windows `.exe`、
逐资产 `.sha256` 与汇总 `SHA256SUMS`，**不需要再手动打包**。

未设置 `VERSION` 时会自动执行 `git describe --tags --always --dirty` 生成版本号；
未在 git 仓库内则回退为 `dev`（会有警告）。

### 2. 创建 GitHub Release

上传以下资产（tag 如 `v0.1.0`）：

| 资产 | 用途 |
|------|------|
| `opentmd_linux_amd64.tar.gz` | curl 安装 / npm |
| `opentmd_linux_arm64.tar.gz` | curl 安装 / npm |
| `opentmd_darwin_amd64.tar.gz` | curl 安装 / npm |
| `opentmd_darwin_arm64.tar.gz` | curl 安装 / npm |
| `opentmd_windows_amd64.exe` | npm（Windows x64） |
| `*.sha256`、`SHA256SUMS` | 安装脚本校验下载完整性 |

安装脚本会优先下载 `.sha256` 校验（缺失时自动跳过），并依次尝试多种 URL 模式以兼容旧命名
（裸二进制、带版本号的归档名）。Windows 仅通过 npm 分发（curl 安装脚本不支持 Windows）。

### 4. 验证 curl 安装

```bash
curl -fsSL .../install.sh | bash -s -- --version v0.1.0
opentmd --version
```

## npm 发布

### 包结构

| 包名 | 说明 |
|------|------|
| `@opentmd/cli` | 核心包（Node.js shim + optionalDependencies） |
| `@opentmd/cli-darwin-arm64` | macOS Apple Silicon 二进制 |
| `@opentmd/cli-darwin-x64` | macOS Intel 二进制 |
| `@opentmd/cli-linux-arm64` | Linux ARM64 二进制 |
| `@opentmd/cli-linux-x64` | Linux AMD64 二进制 |
| `@opentmd/cli-win32-x64` | Windows x64 二进制 |

源码位于 `packages/npm/`。

### 发布命令

推送 tag 后由 GitHub Actions 自动发布。本地手动发布（需 `NPM_TOKEN`）：

```bash
export NODE_AUTH_TOKEN="$NPM_TOKEN"
./packages/npm/scripts/build.sh 0.1.0

# 预演
./packages/npm/scripts/build.sh 0.1.0 --dry-run
```

CI 工作流在 GitHub Release 创建完成后，从 Release 资产下载二进制并发布全部 6 个 npm 包。

### 用户安装

```bash
npm install -g @opentmd/cli
opentmd --version
```

## 安装脚本分发

用户可通过以下方式安装：

```bash
# curl（无需 Node.js）
curl -fsSL https://raw.githubusercontent.com/opentmd/opentmd-cli/master/scripts/install.sh | bash

# npm（需 Node.js ≥ 18）
npm install -g @opentmd/cli

# 源码
git clone ... && ./scripts/install.sh
```

## 版本号约定

完整企业级策略见 [版本管理](versioning.md)。

- 产品版本 SSOT：仓库根 `VERSION`（无前缀 `v`）
- Git tag：`v` + VERSION；CI 强制 tag 与 `VERSION` 一致
- CLI `--version` 由 `-ldflags` 注入 `internal/version.{Version,Commit,Date,Channel}`
- npm 包版本与 GitHub Release tag 对齐（发布脚本自动去掉 `v`）
- 本地可用 `./scripts/release.sh bump|tag|check` 管理版本
- 升级通道：`opentmd upgrade --channel stable|beta|nightly`
