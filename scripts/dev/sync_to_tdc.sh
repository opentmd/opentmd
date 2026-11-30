#!/usr/bin/env bash
# 将本仓库除 .git 外的所有文件镜像同步到 TDC 工作副本。
#
# 用法:
#   ./scripts/dev/sync_to_tdc.sh                # 同步到默认目标
#   ./scripts/dev/sync_to_tdc.sh /path/to/dest  # 同步到指定目录
#   OPENTMD_SYNC_TARGET=/path ./scripts/dev/sync_to_tdc.sh
#   ./scripts/dev/sync_to_tdc.sh --dry-run      # 只预览，不改动目标
#
# 目标中多余的文件会被删除（镜像语义），但目标的 .git 不会被触碰。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DEFAULT_TARGET="/home/jiahua/Desktop/TDC/opentmd"

DRY_RUN=0
TARGET="${OPENTMD_SYNC_TARGET:-$DEFAULT_TARGET}"
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=1 ;;
    -h|--help) sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    -*) echo "未知参数: $arg" >&2; exit 2 ;;
    *) TARGET="$arg" ;;
  esac
done

command -v rsync >/dev/null || { echo "未找到 rsync" >&2; exit 1; }

src="$(realpath -m "$ROOT")"
dst="$(realpath -m "$TARGET")"
if [[ "$src" == "$dst" ]]; then
  echo "目标不能是源目录本身: $dst" >&2
  exit 1
fi
case "$dst/" in
  "$src/"*) echo "目标不能位于源目录内: $dst" >&2; exit 1 ;;
esac

mkdir -p "$dst"

args=(-a --delete --exclude='/.git/' --info=stats2)
[[ "$DRY_RUN" == 1 ]] && args+=(--dry-run)

echo "==> 同步 $src/ -> $dst/（排除 .git）"
rsync "${args[@]}" -- "$src/" "$dst/"
echo "==> 完成: $dst"
