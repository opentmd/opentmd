# 构建指南

## 系统要求

- Go 1.22+（`go.mod` 声明 `toolchain go1.24.3`，版本更低时 Go 会自动下载工具链，需要网络）
- Linux 或 macOS（交叉编译支持 darwin / windows）
- 可选：Node.js 18+ + npm（`--vscode` / `--docs` 需要）

## 快速构建

```bash
./scripts/build.sh
# 输出: bin/opentmd

# 仓库内快捷启动（二进制缺失或源码更新时自动构建）
./opentmd --help
```

`./opentmd` 会对比 `cmd/`、`internal/`、`go.mod`、`go.sum` 与产物的时间戳，源码更新后自动重建；
不需要自动重建时设置 `OPENTMD_NO_REBUILD=1`。

## 构建选项

| 选项 | 说明 |
|------|------|
| `-t, --test` | 构建前运行 `go test -count=1 ./...` |
| `--race` | 测试加 `-race`（隐含 `--test`） |
| `--cover[=FILE]` | 收集覆盖率，默认 `coverage.out`（隐含 `--test`） |
| `--vet` | 构建前运行 `go vet ./...` |
| `--tidy` | 构建前运行 `go mod tidy`（会修改 `go.mod`/`go.sum`，默认**不**执行） |
| `-e, --vscode` | 编译 `extensions/vscode-opentmd` |
| `--docs` | 构建 `docs/site` 静态站点 → `docs/site/dist/` |
| `-r, --release` | 交叉编译发布包 → `dist/`（见下） |
| `-a, --all` | `--vet` + `--test` + CLI + `--vscode` + `--docs` |
| `--clean` | 删除 `bin/`、`dist/`、扩展 `out/` 与文档站 `dist/` |
| `--no-strip` | 保留符号表（便于 pprof / 调试，等价 `NO_STRIP=1`） |
| `-v, --verbose` | 回显执行的命令 |

```bash
./scripts/build.sh --test       # 构建前跑测试
./scripts/build.sh --vet --test # 先 vet 再测试
./scripts/build.sh --vscode     # 同时编译 VS Code 扩展
./scripts/build.sh --docs       # 构建文档站
./scripts/build.sh --release    # 交叉编译 → dist/
./scripts/build.sh --all        # vet + test + CLI + vscode + docs
```

> 构建日志输出到 stderr，stdout 保持干净，便于脚本管道消费。

## 自定义构建

```bash
# 指定输出路径与版本
OUTPUT=./my-opentmd VERSION=0.1.0 ./scripts/build.sh

# 直接使用 go build
CGO_ENABLED=0 go build \
  -trimpath \
  -ldflags "-s -w -X main.Version=0.1.0" \
  -o bin/opentmd ./cmd/opentmd/
```

构建参数说明：

- `CGO_ENABLED=0` — 静态编译，无 C 依赖
- `-trimpath` — 去除源码路径
- `-ldflags "-s -w -X main.Version=..."` — 精简体积并注入版本号

## 本地部署

将构建产物原子替换到 PATH 中的 `opentmd`（同目录临时文件 + rename，不会因目标正在运行而 `ETXTBSY`）：

```bash
./scripts/deploy-local.sh
./scripts/deploy-local.sh --vet --test
OPENTMD_INSTALL_DIR=/usr/local/bin ./scripts/deploy-local.sh
```

部署后会执行 `--version` 自检；设置 `OPENTMD_NO_VERIFY=1` 可跳过。

## 国内镜像

默认启用国内 Go/npm 镜像（`USE_CN_MIRROR=1`）。关闭：

```bash
USE_CN_MIRROR=0 ./scripts/build.sh
```

单次构建只设置环境变量、不落盘；需要持久配置用 `./scripts/setup-mirror.sh`
（支持 `--show` / `--unset` / `--dry-run`）。详见 `scripts/mirror-env.sh`。

## 发布流程

完整发布步骤见 [发布指南](release.md)。

本地 `--release` 的产物命名与 `.github/workflows/release.yml` 完全一致，
可直接用于手动上传，也便于在本地验证 `install.sh` 的下载/校验契约：

```bash
VERSION=v0.1.0 ./scripts/build.sh --release
ls -lh dist/
```

产物：

| 文件 | 说明 |
|------|------|
| `opentmd_linux_amd64.tar.gz` | Linux amd64（归档内含 `opentmd`） |
| `opentmd_linux_arm64.tar.gz` | Linux arm64 |
| `opentmd_darwin_amd64.tar.gz` | macOS amd64 |
| `opentmd_darwin_arm64.tar.gz` | macOS arm64 |
| `opentmd_windows_amd64.exe` | Windows amd64（仅通过 npm 分发） |
| `*.sha256` | 每个资产的校验和 |
| `SHA256SUMS` | 汇总校验和 |

## 文档站点

```bash
cd docs/site && npm install && npm run build && npm run serve
```

线上地址：[www.opentmd.com](https://www.opentmd.com) · 配置见 [docs/site/DNS.md](https://github.com/opentmd/opentmd-cli/blob/master/docs/site/DNS.md)

## 测试

```bash
go test ./...
./scripts/build.sh --test
./scripts/build.sh --test --race --cover
```

详见 [测试指南](testing.md)。
