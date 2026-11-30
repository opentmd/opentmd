#!/usr/bin/env bash
# 将 TDC 工作副本（排除 .git）反向同步到本仓库（sync-to-tdc.sh 的逆操作）
#
# 用法:
#   ./scripts/sync-from-tdc.sh                 # 从默认源同步
#   ./scripts/sync-from-tdc.sh --dry-run       # 只预览，不写入
#   ./scripts/sync-from-tdc.sh /path/to/src    # 自定义源目录
#
# 环境变量:
#   OPENTMD_SYNC_SRC    源目录（默认 /home/jiahua/Desktop/TDC/opentmd）
#   OPENTMD_SYNC_DELETE=0  不同步删除本仓库多余文件（默认会 --delete）
#   OPENTMD_VERBOSE=1      回显 rsync 命令

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/common.sh
source "${SCRIPT_DIR}/lib/common.sh"
opentmd_trap_errors

DEFAULT_SRC="/home/jiahua/Desktop/TDC/opentmd"
SRC="${OPENTMD_SYNC_SRC:-$DEFAULT_SRC}"
DRY_RUN=0
DO_DELETE=1

usage() {
  cat <<EOF
TDC → opentmd 反向同步

Usage: ./scripts/sync-from-tdc.sh [options] [src]

Options:
  -n, --dry-run     预览变更，不实际写入
      --no-delete   保留本仓库中源里没有的文件（默认会删除多余文件）
  -v, --verbose     回显命令
  -h, --help        显示帮助

Environment:
  OPENTMD_SYNC_SRC      源目录（default: ${DEFAULT_SRC}）
  OPENTMD_SYNC_DELETE=0 等同 --no-delete

Notes:
  - 目标: ${OPENTMD_ROOT}
  - 排除源与目标的 .git（不覆盖本仓库历史）
  - 默认镜像模式会删除本仓库多余的未跟踪文件，建议先 --dry-run
  - 需要 rsync

Examples:
  ./scripts/sync-from-tdc.sh
  ./scripts/sync-from-tdc.sh --dry-run
  OPENTMD_SYNC_SRC=/tmp/opentmd-copy ./scripts/sync-from-tdc.sh
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    -n|--dry-run) DRY_RUN=1 ;;
    --no-delete) DO_DELETE=0 ;;
    -v|--verbose) OPENTMD_VERBOSE=1 ;;
    -*)
      die "unknown option: $1 (try --help)"
      ;;
    *)
      SRC="$1"
      ;;
  esac
  shift
done

if [ "${OPENTMD_SYNC_DELETE:-1}" = "0" ]; then
  DO_DELETE=0
fi

have rsync || die "未找到 rsync，请先安装（apt install rsync / brew install rsync）"

SRC="${SRC%/}"
[ -d "$SRC" ] || die "源目录不存在: $SRC"
[ -f "${SRC}/go.mod" ] || die "源目录不像 opentmd 仓库（缺少 go.mod），拒绝同步: $SRC"
DEST="${OPENTMD_ROOT%/}"

# 防止误同步到自身
src_real="$(cd "$SRC" && pwd -P)"
dest_real="$(cd "$DEST" && pwd -P)"
if [ "$src_real" = "$dest_real" ]; then
  die "源与目标相同，拒绝同步: $dest_real"
fi

step "同步 ${src_real} → ${dest_real}"
note "排除: .git/"
[ "$DO_DELETE" = "1" ] && note "模式: 镜像（删除本仓库多余文件，保留 .git）" || note "模式: 仅复制/更新（不删除）"
[ "$DRY_RUN" = "1" ] && note "dry-run：不会写入"

args=(-a --human-readable --info=stats1,progress2)
args+=(--exclude='.git/')
[ "$DO_DELETE" = "1" ] && args+=(--delete --delete-delay)
[ "$DRY_RUN" = "1" ] && args+=(--dry-run)
[ "${OPENTMD_VERBOSE:-0}" = "1" ] && args+=(--verbose)

opentmd_run rsync "${args[@]}" "${src_real}/" "${dest_real}/"

if [ "$DRY_RUN" = "1" ]; then
  ok "dry-run 完成（未写入）"
else
  ok "已从 ${src_real} 同步到 ${dest_real}"
fi
