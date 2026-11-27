#!/usr/bin/env bash
# opentmd-cli 本地部署：构建并替换本机 opentmd 二进制，便于快速验证
#
# 用法:
#   ./scripts/deploy-local.sh              # build → 替换 PATH 中的 opentmd
#   ./scripts/deploy-local.sh --test       # 先跑测试再 build + 部署
#   ./scripts/deploy-local.sh --vscode     # 同时编译 VS Code 扩展
#
# 环境变量:
#   OPENTMD_INSTALL_DIR  目标目录 (default: PATH 中已有 opentmd，或 /usr/local/bin，或 ~/.local/bin)
#   BUILD_OUTPUT         构建产物路径 (default: <repo>/bin/opentmd)
#   OPENTMD_NO_VERIFY=1  部署后不执行 --version 自检

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/common.sh
source "${SCRIPT_DIR}/lib/common.sh"
opentmd_trap_errors
opentmd_source_mirror

BINARY_NAME="opentmd"
BUILD_OUTPUT="${BUILD_OUTPUT:-${OPENTMD_ROOT}/bin/${BINARY_NAME}}"

BUILD_ARGS=()

usage() {
  cat <<'EOF'
opentmd-cli local deploy

Usage: ./scripts/deploy-local.sh [build options]

Build options (passed to ./scripts/build.sh):
  -t, --test       构建前运行 go test -count=1 ./...
      --race       go test 加 -race
      --vet        构建前运行 go vet ./...
      --tidy       构建前运行 go mod tidy
  -e, --vscode     编译 extensions/vscode-opentmd
  -a, --all        --vet + --test + CLI + --vscode
  -v, --verbose    回显构建命令
  -h, --help       显示帮助

Environment:
  OPENTMD_INSTALL_DIR   部署目标目录 (default: PATH 中已有 opentmd，或 /usr/local/bin，或 ~/.local/bin)
  BUILD_OUTPUT          构建产物路径 (default: bin/opentmd)
  OPENTMD_NO_VERIFY=1   部署后不执行 --version 自检

Examples:
  ./scripts/deploy-local.sh
  ./scripts/deploy-local.sh --vet --test
  OPENTMD_INSTALL_DIR=/usr/local/bin ./scripts/deploy-local.sh
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    -t|--test|-e|--vscode|-a|--all|--vet|--tidy|--race|-v|--verbose)
      BUILD_ARGS+=("$1")
      ;;
    *)
      die "unknown option: $1 (try --help)"
      ;;
  esac
  shift
done

# 目标路径：显式目录 > PATH 中已有二进制 > 可写 /usr/local/bin > ~/.local/bin
resolve_target() {
  local existing=""
  if [ -n "${OPENTMD_INSTALL_DIR:-}" ]; then
    printf '%s\n' "${OPENTMD_INSTALL_DIR%/}/${BINARY_NAME}"
    return 0
  fi
  if existing="$(command -v "${BINARY_NAME}" 2>/dev/null)"; then
    case "$existing" in
      /*) printf '%s\n' "$existing"; return 0 ;;
    esac
  fi
  if [ -w /usr/local/bin ] 2>/dev/null; then
    printf '/usr/local/bin/%s\n' "$BINARY_NAME"
    return 0
  fi
  mkdir -p "${HOME}/.local/bin"
  printf '%s\n' "${HOME}/.local/bin/${BINARY_NAME}"
}

deploy_binary() {
  local target="$1" dir
  [ -f "${BUILD_OUTPUT}" ] || die "构建产物不存在: ${BUILD_OUTPUT}"
  dir="$(dirname "$target")"
  [ -d "$dir" ] || mkdir -p "$dir" 2>/dev/null || die "无法创建目录: $dir"
  [ -w "$dir" ] || die "目录不可写: ${dir}（可用 OPENTMD_INSTALL_DIR 指定其他目录）"

  # 同目录临时文件 + rename：即使目标正在运行也不会 ETXTBSY
  opentmd_install_atomic "${BUILD_OUTPUT}" "$target" 755 ||
    die "部署失败: ${BUILD_OUTPUT} → ${target}"
}

main() {
  step "opentmd-cli 本地部署"
  note "构建: ${SCRIPT_DIR}/build.sh ${BUILD_ARGS[*]:-}"
  # bash 3.2（macOS 自带）在 set -u 下展开空数组会报 unbound variable
  "${SCRIPT_DIR}/build.sh" ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"}

  local target
  target="$(resolve_target)"
  step "部署"
  note "${BUILD_OUTPUT} → ${target}"
  deploy_binary "$target"
  ok "已部署: ${target}"

  if [ "${OPENTMD_NO_VERIFY:-0}" != "1" ]; then
    local out
    if out="$("$target" --version 2>/dev/null)"; then
      ok "自检: ${out}"
    else
      warn "自检失败: ${target} --version"
    fi
  fi

  if ! opentmd_in_path "$(dirname "$target")"; then
    warn "目标目录不在 PATH 中，请添加:"
    warn "  export PATH=\"$(dirname "$target"):\$PATH\""
  fi
}

main "$@"
