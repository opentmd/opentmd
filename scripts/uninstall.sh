#!/usr/bin/env bash
# opentmd-cli 卸载脚本
#
#   curl -fsSL https://raw.githubusercontent.com/opentmd/opentmd-cli/master/scripts/uninstall.sh | bash
#
# 选项:
#   --yes         跳过交互（G1=yes, G2=no, G3=yes）
#   --purge       删除全部数据（含 credentials）
#   --keep-data   仅删除二进制与 PATH 配置
#   --dry-run     仅显示计划
#   --dir DIR     指定二进制所在目录（等价 OPENTMD_INSTALL_DIR）
#
# 退出码: 0 成功；1 用户中止；2 参数或环境错误

set -euo pipefail

BINARY_NAME="opentmd"
LEGACY_SHORT_NAME="tmd"
INSTALLER_MARKER="# Added by opentmd-cli installer"
DATA_DIR="${OPENTMD_DATA_DIR:-${HOME}/.opentmd}"

GROUP2_FILES=(config.toml mcp.json hooks.json)
GROUP3_FILES=(memory.md OPENTMD.md)
GROUP3_DIRS=(sessions plugins skills)

DO_YES=0
DO_PURGE=0
DO_KEEP=0
DO_DRY=0
DO_G2=0
DO_G3=1

log()  { printf '==> %s\n' "$*"; }
warn() { printf '!! %s\n' "$*" >&2; }

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --yes) DO_YES=1 ;;
      --purge) DO_PURGE=1 ;;
      --keep-data) DO_KEEP=1 ;;
      --dry-run) DO_DRY=1 ;;
      --dir|--install-dir)
        [ $# -ge 2 ] || { warn "--dir 需要一个值"; exit 2; }
        OPENTMD_INSTALL_DIR="$2"
        shift
        ;;
      --dir=*|--install-dir=*) OPENTMD_INSTALL_DIR="${1#*=}" ;;
      -h|--help)
        cat <<EOF
opentmd-cli uninstall

Usage: ./scripts/uninstall.sh [options]

Flags:
  --yes         non-interactive (G1=yes, G2=no, G3=yes)
  --purge       remove everything including credentials
  --keep-data   remove binary + PATH only
  --dry-run     print plan only
  --dir DIR     binary directory (default: OPENTMD_INSTALL_DIR, else auto-detect)

Environment:
  OPENTMD_INSTALL_DIR  binary directory
  OPENTMD_DATA_DIR     data directory (default: ~/.opentmd)
EOF
        exit 0
        ;;
      *) warn "unknown flag: $1"; exit 2 ;;
    esac
    shift
  done
}

# 搜索目录：显式指定优先，否则覆盖常见安装位置（与 install.sh 一致）
init_search_dirs() {
  if [ -n "${OPENTMD_INSTALL_DIR:-}" ]; then
    SEARCH_DIRS=("${OPENTMD_INSTALL_DIR}")
  else
    SEARCH_DIRS=(/usr/local/bin "${HOME}/.local/bin" /usr/bin /opt/homebrew/bin)
  fi
}

find_binary() {
  local dir existing
  for dir in "${SEARCH_DIRS[@]}"; do
    if [ -x "${dir}/${BINARY_NAME}" ]; then
      printf '%s\n' "${dir}/${BINARY_NAME}"
      return 0
    fi
  done
  if existing="$(command -v "$BINARY_NAME" 2>/dev/null)"; then
    case "$existing" in
      /*) printf '%s\n' "$existing"; return 0 ;;
    esac
  fi
  return 1
}

# 仅当 tmd 软链指向 opentmd（或已失效）时才删除，避免误删用户自己的 tmd
remove_legacy_symlink() {
  local target="$1/${LEGACY_SHORT_NAME}" link
  [ -L "$target" ] || return 0
  link="$(readlink "$target" 2>/dev/null || true)"
  case "$link" in
    *"$BINARY_NAME"*)
      rm -f "$target"
      log "removed legacy symlink: $target -> $link"
      ;;
    '')
      rm -f "$target"
      log "removed broken symlink: $target"
      ;;
    *)
      warn "跳过与 opentmd 无关的软链: $target -> $link"
      ;;
  esac
}

backup_credentials() {
  local backup f
  backup="${DATA_DIR}.backup.$(date +%Y%m%d%H%M%S)"
  mkdir -p "$backup"
  for f in "${GROUP2_FILES[@]}"; do
    if [ -e "${DATA_DIR}/${f}" ]; then
      cp "${DATA_DIR}/${f}" "${backup}/${f}"
    fi
  done
  if [ -n "$(ls -A "$backup" 2>/dev/null || true)" ]; then
    log "credentials backup: ${backup}"
  else
    rmdir "$backup" 2>/dev/null || true
  fi
}

print_plan() {
  local bin="${BIN_PATH:-}" dir f d rc
  echo "Will remove (Group 1 — binary + PATH):"
  if [ -n "$bin" ]; then
    echo "  $bin"
  else
    echo "  (未找到已安装的 ${BINARY_NAME} 二进制)"
  fi
  for dir in "${SEARCH_DIRS[@]}"; do
    [ -L "${dir}/${LEGACY_SHORT_NAME}" ] && echo "  ${dir}/${LEGACY_SHORT_NAME}"
  done
  for rc in "${HOME}/.zshrc" "${HOME}/.bashrc"; do
    if [ -f "$rc" ] && grep -qF "$INSTALLER_MARKER" "$rc" 2>/dev/null; then
      echo "  $rc (PATH line)"
    fi
  done

  if [ "$DO_KEEP" = 0 ]; then
    echo ""
    echo "Will consider (Group 2 — credentials):"
    for f in "${GROUP2_FILES[@]}"; do
      [ -e "${DATA_DIR}/${f}" ] && echo "  ${DATA_DIR}/${f}"
    done
    echo ""
    echo "Will remove (Group 3 — state):"
    for f in "${GROUP3_FILES[@]}"; do
      [ -e "${DATA_DIR}/${f}" ] && echo "  ${DATA_DIR}/${f}"
    done
    for d in "${GROUP3_DIRS[@]}"; do
      [ -e "${DATA_DIR}/${d}" ] && echo "  ${DATA_DIR}/${d}"
    done
  fi
}

# 精确删除安装脚本写入的 3 行（前置空行 + marker + PATH 行），
# 不再吞掉 marker 之后的所有空行
cleanup_shell_rc() {
  local rc src tmp
  for rc in "${HOME}/.zshrc" "${HOME}/.bashrc"; do
    [ -f "$rc" ] || continue
    grep -qF "$INSTALLER_MARKER" "$rc" 2>/dev/null || continue

    src="${rc}.opentmd-uninstall.tmp"
    tmp="${rc}.opentmd-uninstall.bak"
    cp "$rc" "$tmp"
    awk -v marker="$INSTALLER_MARKER" '
      { line[NR] = $0 }
      END {
        for (i = 1; i <= NR; i++) {
          if (line[i] == marker) {
            drop[i] = 1
            if (i + 1 <= NR && line[i+1] ~ /^export PATH=/) drop[i+1] = 1
            if (i - 1 >= 1 && line[i-1] ~ /^[[:space:]]*$/) drop[i-1] = 1
          }
        }
        for (i = 1; i <= NR; i++) if (!drop[i]) print line[i]
      }
    ' "$tmp" >"$src"
    mv -f "$src" "$rc"
    log "edited ${rc} (backup: ${tmp})"
  done
}

prompt_groups() {
  local ans
  DO_G2=0
  DO_G3=1

  if [ "$DO_PURGE" = 1 ]; then
    DO_G2=1
    DO_G3=1
    return 0
  fi
  if [ "$DO_KEEP" = 1 ]; then
    DO_G2=0
    DO_G3=0
    return 0
  fi
  if [ "$DO_YES" = 1 ]; then
    return 0
  fi
  if [ ! -t 0 ]; then
    warn "非交互环境请使用 --yes / --purge / --keep-data / --dry-run"
    exit 2
  fi

  printf "[Group 1] 删除二进制与 PATH 配置? [Y/n]: "
  read -r ans
  case "${ans:-Y}" in [Nn]*) echo "aborted"; exit 1 ;; esac

  printf "[Group 2] 删除 credentials (config.toml, mcp.json, hooks.json)? [y/N]: "
  read -r ans
  case "${ans:-N}" in [Yy]*) DO_G2=1 ;; esac

  printf "[Group 3] 删除 sessions/skills/memory 等状态? [Y/n]: "
  read -r ans
  case "${ans:-Y}" in [Nn]*) DO_G3=0 ;; esac

  printf "继续卸载? [y/N]: "
  read -r ans
  case "${ans:-N}" in [Yy]*) ;; *) echo "aborted"; exit 1 ;; esac
}

remove_group3() {
  local f d
  for f in "${GROUP3_FILES[@]}"; do rm -f "${DATA_DIR}/${f}"; done
  for d in "${GROUP3_DIRS[@]}"; do rm -rf "${DATA_DIR}/${d}"; done
}

remove_group2() {
  backup_credentials
  local f
  for f in "${GROUP2_FILES[@]}"; do rm -f "${DATA_DIR}/${f}"; done
}

main() {
  parse_args "$@"
  init_search_dirs
  log "opentmd-cli uninstall"

  BIN_PATH="$(find_binary || true)"
  print_plan

  if [ "$DO_DRY" = 1 ]; then
    log "dry-run：未做任何修改"
    exit 0
  fi
  prompt_groups

  if [ "$DO_G3" = 1 ]; then
    remove_group3
    log "removed group 3 state"
  fi
  if [ "$DO_G2" = 1 ]; then
    remove_group2
    log "removed group 2 credentials"
  fi
  rmdir "$DATA_DIR" 2>/dev/null || true

  cleanup_shell_rc

  if [ -n "${BIN_PATH:-}" ] && [ -e "$BIN_PATH" ]; then
    rm -f "$BIN_PATH"
    log "removed: $BIN_PATH"
  fi
  local dir
  for dir in "${SEARCH_DIRS[@]}"; do
    remove_legacy_symlink "$dir"
  done

  log "卸载完成"
}

main "$@"
