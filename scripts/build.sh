#!/usr/bin/env bash
# opentmd-cli 构建脚本
#
# 用法:
#   ./scripts/build.sh              # 构建 CLI → bin/opentmd
#   ./scripts/build.sh --tidy       # 先 go mod tidy 再构建
#   ./scripts/build.sh --test       # 构建前跑测试
#   ./scripts/build.sh --vet        # 构建前跑 go vet
#   ./scripts/build.sh --vscode     # 同时编译 VS Code 扩展
#   ./scripts/build.sh --release    # 交叉编译发布包 → dist/（与 CI 资产同名）
#   ./scripts/build.sh --all        # vet + test + CLI + vscode
#   ./scripts/build.sh --clean      # 删除 bin/ 与 dist/
#   ./scripts/deploy-local.sh       # 构建并替换本机 PATH 中的 opentmd
#   ./opentmd                       # 仓库内快捷启动（缺失或源码更新时自动 build）
#
# 环境变量:
#   OUTPUT           CLI 输出路径 (default: bin/opentmd)
#   DIST             发布目录 (default: dist)
#   VERSION          版本号，注入 main.Version (default: dev；--release 时自动取 git describe)
#   USE_CN_MIRROR=0  关闭国内 Go/npm 镜像
#   NO_STRIP=1       保留符号表（不传 -s -w，便于调试）
#   OPENTMD_VERBOSE=1 回显执行的命令
#   GOFLAGS          透传给 go 的额外参数

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/common.sh
source "${SCRIPT_DIR}/lib/common.sh"
opentmd_trap_errors
opentmd_source_mirror

cd "$OPENTMD_ROOT"

OUTPUT="${OUTPUT:-bin/opentmd}"
DIST="${DIST:-dist}"
# Public docs live in the sibling opentmd-docs repo.
OPENTMD_DOCS_ROOT="${OPENTMD_DOCS_ROOT:-${OPENTMD_ROOT}/../opentmd-docs}"
# Prefer repo VERSION file as enterprise SSOT; allow env override; fall back to dev.
if [ -z "${VERSION:-}" ]; then
  if [ -f "${OPENTMD_ROOT}/VERSION" ]; then
    VERSION="$(tr -d '[:space:]' < "${OPENTMD_ROOT}/VERSION")"
  else
    VERSION="dev"
  fi
fi
VERSION="${VERSION:-dev}"

DO_TEST=0
DO_VET=0
DO_TIDY=0
DO_VSCODE=0
DO_DOCS=0
DO_RELEASE=0
DO_CLEAN=0
DO_CLI=1
DO_RACE=0
COVER_FILE=""
NO_STRIP="${NO_STRIP:-0}"

# 通用构建参数：纯静态、去除源码路径
BUILD_FLAGS=(-trimpath)

_TMP_PATHS=()
_cleanup_tmp() {
  local p
  if [ "${#_TMP_PATHS[@]}" -gt 0 ]; then
    for p in "${_TMP_PATHS[@]}"; do
      [ -n "$p" ] && rm -rf "$p"
    done
  fi
  return 0
}
trap _cleanup_tmp EXIT

usage() {
  cat <<'EOF'
opentmd-cli build

Usage: ./scripts/build.sh [options]

Options:
  -t, --test       构建前运行 go test -count=1 ./...
      --race       go test 加 -race（可与 --test 同用）
      --cover[=F]  收集测试覆盖率，默认 coverage.out（隐含 --test）
      --vet        构建前运行 go vet ./...
      --tidy       构建前运行 go mod tidy（会修改 go.mod/go.sum，默认不做）
  -e, --vscode     编译 extensions/vscode-opentmd
      --docs       构建 ../opentmd-docs 静态站点（需同级检出文档仓库）
  -r, --release    交叉编译发布包 → dist/（tar.gz + sha256，与 CI 资产同名）
  -a, --all        --vet + --test + CLI + --vscode + --docs
      --clean      删除 bin/ 与 dist/ 后退出
      --no-strip   保留符号表（便于 pprof / 调试）
  -v, --verbose    回显执行的命令
  -h, --help       显示帮助

Environment:
  OUTPUT=bin/opentmd   CLI 输出路径
  DIST=dist            发布目录
  VERSION=dev          版本号（--release 且未设置时取 git describe）
  USE_CN_MIRROR=1      使用国内 Go/npm 镜像 (default: 1)
  NO_STRIP=1           等价于 --no-strip
  OPENTMD_DOCS_ROOT    文档仓库路径 (default: ../opentmd-docs)
  GOPROXY=...          自定义 Go 代理
  OPENTMD_VERBOSE=1    等价于 --verbose

Release assets (与 .github/workflows/release.yml 一致):
  dist/opentmd_linux_amd64.tar.gz      dist/opentmd_darwin_arm64.tar.gz
  dist/opentmd_linux_arm64.tar.gz      dist/opentmd_windows_amd64.exe
  dist/opentmd_darwin_amd64.tar.gz     dist/SHA256SUMS + 每个资产的 .sha256

Examples:
  ./scripts/build.sh
  ./scripts/build.sh --vet --test --vscode
  VERSION=v0.2.0 ./scripts/build.sh --release
  OUTPUT=/usr/local/bin/opentmd ./scripts/build.sh
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    -t|--test)    DO_TEST=1 ;;
    --race)       DO_RACE=1; DO_TEST=1 ;;
    --cover)      COVER_FILE="coverage.out"; DO_TEST=1 ;;
    --cover=*)    COVER_FILE="${1#*=}"; DO_TEST=1 ;;
    -e|--vscode)  DO_VSCODE=1 ;;
    --docs)       DO_DOCS=1 ;;
    -r|--release) DO_RELEASE=1; DO_CLI=0 ;;
    -a|--all)     DO_VET=1; DO_TEST=1; DO_VSCODE=1; DO_DOCS=1 ;;
    --vet)        DO_VET=1 ;;
    --tidy)       DO_TIDY=1 ;;
    --clean)      DO_CLEAN=1 ;;
    --no-strip)   NO_STRIP=1 ;;
    -v|--verbose) OPENTMD_VERBOSE=1 ;;
    -h|--help)    usage; exit 0 ;;
    -*)           die "unknown option: $1 (try --help)" ;;
    *)            die "unexpected argument: $1 (try --help)" ;;
  esac
  shift
done

# 注入 -ldflags：默认裁剪符号表与调试信息，NO_STRIP=1 时保留。
# 版本写入 internal/version（企业级唯一运行时来源）。
ldflags() {
  local v="$1"
  local pkg="github.com/opentmd/opentmd-cli/internal/version"
  local commit="" date="" channel=""
  commit="$(git rev-parse --short HEAD 2>/dev/null || true)"
  date="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  case "$v" in
    *nightly*) channel=nightly ;;
    *beta*|*rc*|*alpha*|*pre*) channel=beta ;;
    dev) channel=dev ;;
    *) channel=stable ;;
  esac
  local flags="-X ${pkg}.Version=${v} -X ${pkg}.Commit=${commit} -X ${pkg}.Date=${date} -X ${pkg}.Channel=${channel}"
  if [ "$NO_STRIP" = "0" ]; then
    flags="-s -w ${flags}"
  fi
  printf '%s' "$flags"
}

run_vet() {
  step "go vet ./..."
  go vet ./...
  ok "vet 通过"
}

run_tests() {
  step "check test layout (tests/ only)"
  "$OPENTMD_ROOT/scripts/check-test-layout.sh"
  step "check version gate"
  "$OPENTMD_ROOT/scripts/check-version.sh"
  step "check docs links"
  "$OPENTMD_ROOT/scripts/check-docs-links.sh"
  local -a args=(-count=1)
  [ "$DO_RACE" = "1" ] && args+=(-race)
  if [ -n "$COVER_FILE" ]; then
    mkdir -p "$(dirname "$COVER_FILE")"
    args+=(-covermode=atomic -coverprofile="$COVER_FILE")
  fi
  step "go test ${args[*]} ./..."
  go test "${args[@]}" ./...
  ok "测试通过"
  if [ -n "$COVER_FILE" ]; then
    note "覆盖率: ${COVER_FILE}"
    go tool cover -func="$COVER_FILE" 2>/dev/null | tail -n1 || true
  fi
}

run_tidy() {
  step "go mod tidy"
  go mod tidy
  ok "go.mod / go.sum 已整理"
}

build_cli() {
  local ver tmp
  ver="$(opentmd_strip_v "$VERSION")"
  step "构建 CLI（version=${ver}）"
  mkdir -p "$(dirname "$OUTPUT")"
  tmp="${OUTPUT}.tmp.$$"
  _TMP_PATHS+=("$tmp")

  CGO_ENABLED=0 opentmd_run go build \
    "${BUILD_FLAGS[@]}" \
    -ldflags "$(ldflags "$ver")" \
    -o "$tmp" \
    ./cmd/opentmd/

  mv -f "$tmp" "$OUTPUT"
  ok "产物: ${OUTPUT} ($(du -h "$OUTPUT" | cut -f1))"
}

build_vscode() {
  local ext="${OPENTMD_ROOT}/extensions/vscode-opentmd"
  [ -f "${ext}/package.json" ] || die "VS Code 扩展不存在: ${ext}"
  have npm || die "未找到 npm，--vscode 需要 Node.js/npm"

  step "编译 VS Code 扩展"
  note "目录: ${ext}"
  (
    cd "$ext"
    if [ -f package-lock.json ]; then
      opentmd_run npm ci --no-audit --no-fund --silent
    else
      opentmd_run npm install --no-audit --no-fund --silent
    fi
    opentmd_run npm run compile --silent
  )
  [ -f "${ext}/out/extension.js" ] || die "扩展编译未产出 out/extension.js"
  ok "产物: ${ext}/out/extension.js"
}

build_docs() {
  local docs_root="$OPENTMD_DOCS_ROOT"
  local site="${docs_root}/site"
  [ -f "${site}/package.json" ] || die "文档站不存在: ${site}（需同级检出 opentmd-docs，或设置 OPENTMD_DOCS_ROOT）"
  have npm || die "未找到 npm，--docs 需要 Node.js/npm"

  step "构建文档站"
  note "目录: ${site}"
  if [ -x "${docs_root}/scripts/fetch-install.sh" ]; then
    OPENTMD_CLI_ROOT="$OPENTMD_ROOT" "${docs_root}/scripts/fetch-install.sh"
  fi
  (
    cd "$site"
    if [ -f package-lock.json ]; then
      opentmd_run npm ci --no-audit --no-fund --silent || opentmd_run npm install --no-audit --no-fund --silent
    else
      opentmd_run npm install --no-audit --no-fund --silent
    fi
    opentmd_run npm run build
  )
  [ -f "${site}/dist/zh/index.html" ] || die "文档站未产出 dist/zh/index.html"
  [ -f "${site}/dist/sitemap.xml" ] || die "文档站未产出 sitemap.xml"
  ok "产物: ${site}/dist/"
}

# 发布：产物命名与 .github/workflows/release.yml 保持一致，
# 便于本地验证 release.yml 与 install.sh 的下载契约。
build_release() {
  local ver stage target goos goarch out final
  ver="${VERSION}"
  if [ "$ver" = "dev" ] && [ -f "${OPENTMD_ROOT}/VERSION" ]; then
    ver="$(tr -d '[:space:]' < "${OPENTMD_ROOT}/VERSION")"
  fi
  if [ "$ver" = "dev" ]; then
    ver="$(opentmd_git_version)"
  fi
  ver="$(opentmd_strip_v "$ver")"
  if [ "$ver" = "dev" ]; then
    warn "当前目录不是 git 仓库且未设置 VERSION，产物将标记为 dev"
  fi
  # Release builds must match VERSION file when present.
  if [ -f "${OPENTMD_ROOT}/VERSION" ]; then
    file_ver="$(tr -d '[:space:]' < "${OPENTMD_ROOT}/VERSION")"
    if [ "$ver" != "$file_ver" ] && [ "$file_ver" != "dev" ]; then
      die "VERSION file (${file_ver}) != release version (${ver}); bump VERSION or set VERSION= explicitly"
    fi
  fi
  "${OPENTMD_ROOT}/scripts/check-version.sh"

  mkdir -p "$DIST"
  stage="${DIST}/.stage.$$"
  rm -rf "$stage"
  mkdir -p "$stage"
  _TMP_PATHS+=("$stage")

  step "交叉编译发布包（version=${ver} → ${DIST}/）"
  local -a targets=(linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64)
  local -a artifacts=()

  for target in "${targets[@]}"; do
    goos="${target%%/*}"
    goarch="${target##*/}"
    note "编译 ${goos}/${goarch}"

    if [ "$goos" = "windows" ]; then
      out="${stage}/opentmd.exe"
      final="${DIST}/opentmd_${goos}_${goarch}.exe"
    else
      out="${stage}/opentmd"
      final="${DIST}/opentmd_${goos}_${goarch}.tar.gz"
    fi

    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" opentmd_run go build \
      "${BUILD_FLAGS[@]}" \
      -ldflags "$(ldflags "$ver")" \
      -o "$out" \
      ./cmd/opentmd/

    if [ "$goos" = "windows" ]; then
      mv -f "$out" "$final"
    else
      # 归档内固定为 opentmd，install.sh 解包后直接取该文件名
      rm -f "$final"
      tar -czf "$final" -C "$stage" opentmd
      rm -f "$out"
    fi
    artifacts+=("$final")
  done

  # 逐资产 .sha256 + 汇总 SHA256SUMS（install.sh 会校验前者）
  step "生成校验和"
  : >"${DIST}/SHA256SUMS"
  for final in "${artifacts[@]}"; do
    local hex base
    hex="$(opentmd_sha256_hex "$final")"
    base="$(basename "$final")"
    printf '%s  %s\n' "$hex" "$base" >"${final}.sha256"
    cat "${final}.sha256" >>"${DIST}/SHA256SUMS"
  done
  ok "校验和: ${DIST}/SHA256SUMS"

  step "发布产物"
  for final in "${artifacts[@]}"; do
    note "$(basename "$final")  $(du -h "$final" | cut -f1)"
  done
}

do_clean() {
  step "清理构建产物"
  rm -rf "$OUTPUT" "$DIST"
  local ext_out="${OPENTMD_ROOT}/extensions/vscode-opentmd/out"
  if [ -d "$ext_out" ]; then
    rm -rf "$ext_out"
    note "已删除 ${ext_out}"
  fi
  local site_dist="${OPENTMD_DOCS_ROOT}/site/dist"
  if [ -d "$site_dist" ]; then
    rm -rf "$site_dist"
    note "已删除 ${site_dist}"
  fi
  ok "已删除 ${OUTPUT}、${DIST}/ 与文档站 dist/"
}

main() {
  if [ "$DO_CLEAN" = "1" ]; then
    do_clean
    return 0
  fi

  opentmd_require_go

  [ "$DO_TIDY" = "1" ] && run_tidy
  [ "$DO_VET" = "1" ] && run_vet
  [ "$DO_TEST" = "1" ] && run_tests

  if [ "$DO_RELEASE" = "1" ]; then
    build_release
  fi

  [ "$DO_CLI" = "1" ] && build_cli

  if [ "$DO_VSCODE" = "1" ]; then
    build_vscode
  fi

  if [ "$DO_DOCS" = "1" ]; then
    build_docs
  fi

  if [ "$DO_CLI" = "1" ] && [ -f "$OUTPUT" ]; then
    note "运行: ${OUTPUT} --version"
  fi
}

main
