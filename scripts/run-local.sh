#!/usr/bin/env bash
# 仓库内快捷启动：二进制缺失或源码比产物新时自动构建，然后 exec
#
# 用法:
#   ./opentmd [args...]
#   ./opentmd --version
#
# 环境变量:
#   OUTPUT=bin/opentmd     构建产物路径（与 build.sh 一致）
#   OPENTMD_NO_REBUILD=1   即使源码更新也不重建，直接运行现有产物
#   OPENTMD_VERBOSE=1      回显构建命令

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/common.sh
source "${SCRIPT_DIR}/lib/common.sh"

cd "$OPENTMD_ROOT"
BIN="${OUTPUT:-bin/opentmd}"
case "$BIN" in
  /*) ;;
  *) BIN="${OPENTMD_ROOT}/${BIN}" ;;
esac

needs_rebuild() {
  [ -x "$BIN" ] || return 0
  [ "${OPENTMD_NO_REBUILD:-0}" = "1" ] && return 1

  local newer=""
  newer="$(find "${OPENTMD_ROOT}/cmd" "${OPENTMD_ROOT}/internal" \
    -type f -name '*.go' -newer "$BIN" -print -quit 2>/dev/null || true)"
  if [ -n "$newer" ]; then
    return 0
  fi
  if [ -f "${OPENTMD_ROOT}/go.mod" ] && [ "${OPENTMD_ROOT}/go.mod" -nt "$BIN" ]; then
    return 0
  fi
  if [ -f "${OPENTMD_ROOT}/go.sum" ] && [ "${OPENTMD_ROOT}/go.sum" -nt "$BIN" ]; then
    return 0
  fi
  return 1
}

if needs_rebuild; then
  if [ -x "$BIN" ]; then
    note "源码比 ${BIN} 新，自动重新构建（OPENTMD_NO_REBUILD=1 可跳过）"
  fi
  "${OPENTMD_SCRIPTS_DIR}/build.sh"
fi

exec "$BIN" "$@"
