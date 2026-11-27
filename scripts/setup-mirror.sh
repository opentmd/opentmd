#!/usr/bin/env bash
# 一键配置 Go / npm 国内镜像（写入用户级配置，持久生效）
#
# 用法:
#   ./scripts/setup-mirror.sh            # 写入 Go GOPROXY/GOSUMDB 与 npm registry
#   ./scripts/setup-mirror.sh --show     # 只显示当前配置
#   ./scripts/setup-mirror.sh --unset    # 清除本脚本写入的配置
#   ./scripts/setup-mirror.sh --dry-run  # 只打印将要执行的命令
#
# 说明: 这里写入的是用户级持久配置（go env -w / npm config set），
#       单次构建用 scripts/mirror-env.sh（环境变量，不落盘）。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/common.sh
source "${SCRIPT_DIR}/lib/common.sh"
opentmd_trap_errors

# 默认值统一来自 mirror-env.sh；同时载入当前 shell 的镜像环境
# shellcheck source=mirror-env.sh
source "${SCRIPT_DIR}/mirror-env.sh"

GOPROXY_VALUE="${GOPROXY:-${OPENTMD_GOPROXY_DEFAULT}}"
GOSUMDB_VALUE="${GOSUMDB_VALUE:-off}"
NPM_REGISTRY_VALUE="${NPM_REGISTRY_VALUE:-${OPENTMD_NPM_REGISTRY_DEFAULT}}"

DO_SHOW=0
DO_UNSET=0
DO_DRY=0

usage() {
  cat <<'EOF'
opentmd-cli mirror setup

Usage: ./scripts/setup-mirror.sh [options]

Options:
      --show     显示当前 Go / npm 镜像配置
      --unset    清除本脚本写入的 go env / npm registry
      --dry-run  只打印将要执行的命令
  -h, --help     显示帮助

Environment:
  GOPROXY           自定义 Go 代理（default: goproxy.cn → goproxy.io → direct）
  GOSUMDB_VALUE     GOSUMDB 取值（default: off）
  NPM_REGISTRY      自定义 npm registry（default: registry.npmmirror.com）
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --show) DO_SHOW=1 ;;
    --unset) DO_UNSET=1 ;;
    --dry-run) DO_DRY=1 ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
  shift
done

show_config() {
  step "当前镜像配置"
  if have go; then
    note "go GOPROXY = $(go env GOPROXY)"
    note "go GOSUMDB = $(go env GOSUMDB)"
  else
    warn "未安装 go"
  fi
  if have npm; then
    note "npm registry = $(npm config get registry 2>/dev/null)"
  else
    warn "未安装 npm"
  fi
}

run_cmd() {
  if [ "$DO_DRY" = "1" ]; then
    note "将执行: $*"
    return 0
  fi
  opentmd_run "$@"
}

if [ "$DO_SHOW" = "1" ]; then
  show_config
  exit 0
fi

if [ "$DO_UNSET" = "1" ]; then
  step "清除镜像配置"
  if have go; then
    run_cmd go env -u GOPROXY
    run_cmd go env -u GOSUMDB
    ok "已清除 go env 中的 GOPROXY / GOSUMDB"
  else
    warn "未安装 go，跳过"
  fi
  if have npm; then
    run_cmd npm config delete registry
    ok "已清除 npm registry"
  else
    warn "未安装 npm，跳过"
  fi
  [ "$DO_DRY" = "1" ] && exit 0
  show_config
  exit 0
fi

step "配置 Go / npm 国内镜像"
if have go; then
  run_cmd go env -w "GOPROXY=${GOPROXY_VALUE}"
  run_cmd go env -w "GOSUMDB=${GOSUMDB_VALUE}"
  ok "Go: GOPROXY=${GOPROXY_VALUE} GOSUMDB=${GOSUMDB_VALUE}"
else
  warn "未安装 go，跳过 Go 镜像配置"
fi

if have npm; then
  run_cmd npm config set registry "$NPM_REGISTRY_VALUE"
  ok "npm: registry=${NPM_REGISTRY_VALUE}"
else
  warn "未安装 npm，跳过 npm 镜像配置"
fi

if [ "$DO_DRY" = "1" ]; then
  note "dry-run：未写入任何配置"
  exit 0
fi

show_config
printf '\n提示: 若 sumdb 可访问，可执行 go env -w GOSUMDB=sum.golang.google.cn\n' >&2
printf '单次构建（不写全局）: ./scripts/build.sh --all\n' >&2
