#!/usr/bin/env bash
# 将本仓库（排除 .git）同步到 TDC 工作副本
#
# 用法:
#   ./scripts/sync-to-tdc.sh                 # 同步到默认目标
#   ./scripts/sync-to-tdc.sh --dry-run       # 只预览，不写入
#   ./scripts/sync-to-tdc.sh /path/to/dest   # 自定义目标目录
#
# 环境变量:
#   OPENTMD_SYNC_DEST   目标目录（默认 /home/jiahua/Desktop/TDC/opentmd）
#   OPENTMD_SYNC_DELETE=0  不同步删除目标多余文件（默认会 --delete）
#   OPENTMD_VERBOSE=1      回显 rsync 命令

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=lib/common.sh
source "${SCRIPT_DIR}/lib/common.sh"
opentmd_trap_errors

DEFAULT_DEST="/home/jiahua/Desktop/TDC/opentmd"
DEST="${OPENTMD_SYNC_DEST:-$DEFAULT_DEST}"
DRY_RUN=0
DO_DELETE=1

usage() {
  cat <<EOF
opentmd → TDC 同步

Usage: ./scripts/sync-to-tdc.sh [options] [dest]

Options:
  -n, --dry-run     预览变更，不实际写入
      --no-delete   保留目标中源里没有的文件（默认会删除多余文件）
  -v, --verbose     回显命令
  -h, --help        显示帮助

Environment:
  OPENTMD_SYNC_DEST     目标目录（default: ${DEFAULT_DEST}）
  OPENTMD_SYNC_DELETE=0 等同 --no-delete

Notes:
  - 源: ${OPENTMD_ROOT}
  - 排除源与目标的 .git（不覆盖目标仓库历史）
  - 需要 rsync

Examples:
  ./scripts/sync-to-tdc.sh
  ./scripts/sync-to-tdc.sh --dry-run
  OPENTMD_SYNC_DEST=/tmp/opentmd-copy ./scripts/sync-to-tdc.sh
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
      DEST="$1"
      ;;
  esac
  shift
done

if [ "${OPENTMD_SYNC_DELETE:-1}" = "0" ]; then
  DO_DELETE=0
fi

have rsync || die "未找到 rsync，请先安装（apt install rsync / brew install rsync）"

SRC="${OPENTMD_ROOT%/}/"
DEST="${DEST%/}"

# 防止误同步到自身
src_real="$(cd "$OPENTMD_ROOT" && pwd -P)"
mkdir -p "$DEST"
dest_real="$(cd "$DEST" && pwd -P)"
if [ "$src_real" = "$dest_real" ]; then
  die "目标与源相同，拒绝同步: $dest_real"
fi

step "同步 ${src_real} → ${dest_real}"
note "排除: .git/"
[ "$DO_DELETE" = "1" ] && note "模式: 镜像（删除目标多余文件，保留目标 .git）" || note "模式: 仅复制/更新（不删除）"
[ "$DRY_RUN" = "1" ] && note "dry-run：不会写入"

args=(-a --human-readable --info=stats1,progress2)
args+=(--exclude='.git/')
[ "$DO_DELETE" = "1" ] && args+=(--delete --delete-delay)
[ "$DRY_RUN" = "1" ] && args+=(--dry-run)
[ "${OPENTMD_VERBOSE:-0}" = "1" ] && args+=(--verbose)

opentmd_run rsync "${args[@]}" "$SRC" "${DEST}/"

if [ "$DRY_RUN" = "1" ]; then
  ok "dry-run 完成（未写入）"
else
  ok "已同步到 ${DEST}"
fi
