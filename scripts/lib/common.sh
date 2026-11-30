#!/usr/bin/env bash
# opentmd-cli 脚本公共库
#
# 被 scripts/*.sh source，不单独执行。
#
# 提供：
#   - 统一日志（颜色按 TTY / NO_COLOR / TERM 自动开关，诊断输出走 stderr，保持 stdout 干净）
#   - 错误定位（ERR trap 打印失败文件与行号）
#   - Go 工具链校验（最低版本读自 go.mod，toolchain 不匹配时给出可执行建议）
#   - 语义化版本比较、git 版本推导
#   - 平台检测、sha256、原子替换（避免覆盖正在运行的二进制时报 ETXTBSY）
#
# 兼容性：仅使用 bash 3.2 起可用的语法（macOS 自带 /bin/bash）。

# 已加载则直接返回，支持多个脚本重复 source
if [ -n "${OPENTMD_COMMON_SH:-}" ]; then
  return 0
fi
OPENTMD_COMMON_SH=1

# ── 路径 ──────────────────────────────────────────────────────
_opentmd_lib_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OPENTMD_SCRIPTS_DIR="$(cd "${_opentmd_lib_dir}/.." && pwd)"
OPENTMD_ROOT="$(cd "${OPENTMD_SCRIPTS_DIR}/.." && pwd)"
unset _opentmd_lib_dir

# ── 颜色 ──────────────────────────────────────────────────────
if [ -t 2 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-dumb}" != "dumb" ]; then
  OPENTMD_C_RESET=$'\033[0m'
  OPENTMD_C_BOLD=$'\033[1m'
  OPENTMD_C_BLUE=$'\033[34m'
  OPENTMD_C_GREEN=$'\033[32m'
  OPENTMD_C_YELLOW=$'\033[33m'
  OPENTMD_C_RED=$'\033[31m'
  OPENTMD_C_DIM=$'\033[2m'
else
  OPENTMD_C_RESET=''
  OPENTMD_C_BOLD=''
  OPENTMD_C_BLUE=''
  OPENTMD_C_GREEN=''
  OPENTMD_C_YELLOW=''
  OPENTMD_C_RED=''
  OPENTMD_C_DIM=''
fi

# ── 日志（stderr，避免污染 stdout 管道） ──────────────────────
log()  { printf '%s==>%s %s\n' "$OPENTMD_C_BLUE" "$OPENTMD_C_RESET" "$*" >&2; }
step() { printf '%s==>%s %s%s%s\n' "$OPENTMD_C_BLUE" "$OPENTMD_C_RESET" "$OPENTMD_C_BOLD" "$*" "$OPENTMD_C_RESET" >&2; }
ok()   { printf '%s  ✓%s %s\n' "$OPENTMD_C_GREEN" "$OPENTMD_C_RESET" "$*" >&2; }
note() { printf '%s  ·%s %s\n' "$OPENTMD_C_DIM" "$OPENTMD_C_RESET" "$*" >&2; }
warn() { printf '%s  !%s %s\n' "$OPENTMD_C_YELLOW" "$OPENTMD_C_RESET" "$*" >&2; }
die()  { printf '%s  ✗ %s%s\n' "$OPENTMD_C_RED" "$*" "$OPENTMD_C_RESET" >&2; exit 1; }

# ── 通用小工具 ────────────────────────────────────────────────
have() { command -v "$1" >/dev/null 2>&1; }

# 仅当启用 OPENTMD_VERBOSE=1 时回显并执行命令
opentmd_run() {
  if [ "${OPENTMD_VERBOSE:-0}" = "1" ]; then
    printf '+ %s\n' "$*" >&2
  fi
  "$@"
}

# 失败时打印文件:行号，便于定位（不改变 set -e 行为）
_opentmd_on_err() {
  local code=$?
  printf '%s  ✗ 命令失败%s (%s:%s, exit %s)\n' \
    "$OPENTMD_C_RED" "$OPENTMD_C_RESET" \
    "${BASH_SOURCE[1]:-?}" "${BASH_LINENO[0]:-?}" "$code" >&2
}
opentmd_trap_errors() {
  trap '_opentmd_on_err' ERR
}

# ── 平台 ──────────────────────────────────────────────────────
opentmd_os() {
  case "$(uname -s)" in
    Linux) echo linux ;;
    Darwin) echo darwin ;;
    MINGW*|MSYS*|CYGWIN*) echo windows ;;
    *) uname -s | tr '[:upper:]' '[:lower:]' ;;
  esac
}

opentmd_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo amd64 ;;
    aarch64|arm64) echo arm64 ;;
    armv7l|armv6l) echo arm ;;
    i386|i686) echo 386 ;;
    *) uname -m ;;
  esac
}

# ── 版本 ──────────────────────────────────────────────────────
# 去掉可能存在的 v / go 前缀
opentmd_strip_v() {
  local v="$1"
  v="${v#go}"
  v="${v#v}"
  printf '%s\n' "$v"
}

# 语义化版本比较：$1 >= $2 时返回 0
opentmd_semver_ge() {
  local a b i x y
  a="$(opentmd_strip_v "$1")"
  b="$(opentmd_strip_v "$2")"
  a="${a%%-*}"
  b="${b%%-*}"
  local -a _va=() _vb=()
  IFS=. read -r -a _va <<<"$a"
  IFS=. read -r -a _vb <<<"$b"
  for i in 0 1 2; do
    x="${_va[$i]:-0}"
    y="${_vb[$i]:-0}"
    x="${x//[^0-9]/}"
    y="${y//[^0-9]/}"
    [ -n "$x" ] || x=0
    [ -n "$y" ] || y=0
    x=$((10#$x))
    y=$((10#$y))
    if [ "$x" -gt "$y" ]; then return 0; fi
    if [ "$x" -lt "$y" ]; then return 1; fi
  done
  return 0
}

# go.mod 声明的语言版本（最低要求）
opentmd_go_min_version() {
  local f="${OPENTMD_ROOT}/go.mod"
  if [ -f "$f" ]; then
    awk '$1=="go"{print $2; exit}' "$f"
  else
    echo "1.22"
  fi
}

# go.mod 声明的 toolchain（可能为空）
opentmd_go_toolchain() {
  local f="${OPENTMD_ROOT}/go.mod"
  [ -f "$f" ] || return 0
  awk '$1=="toolchain"{print $2; exit}' "$f"
}

# 安装并校验 Go 工具链；失败即 die
opentmd_require_go() {
  have go || die "未找到 go，请安装 Go $(opentmd_go_min_version)+"

  local cur want tc
  cur="${GOVERSION:-}"
  [ -n "$cur" ] || cur="$(go env GOVERSION 2>/dev/null || true)"
  [ -n "$cur" ] || cur="$(go version 2>/dev/null | awk '{print $3}' || true)"
  if [ -z "$cur" ]; then
    # 常见原因：go.mod 的 toolchain 需要下载但失败，把真实错误打印出来
    go version >&2 || true
  fi
  cur="$(opentmd_strip_v "$cur")"
  want="$(opentmd_go_min_version)"

  [ -n "$cur" ] || die "无法识别本机 Go 版本（go version 输出异常）"
  opentmd_semver_ge "$cur" "$want" ||
    die "Go 版本过低: ${cur}，go.mod 要求 >= ${want}"

  tc="$(opentmd_go_toolchain)"
  if [ -n "$tc" ]; then
    tc="$(opentmd_strip_v "$tc")"
    if ! opentmd_semver_ge "$cur" "$tc"; then
      warn "go.mod 声明 toolchain ${tc}，当前 Go 为 ${cur}"
      warn "Go 会尝试自动下载该工具链（需要网络）；离线环境请升级 Go 或设置 GOTOOLCHAIN=local"
    fi
  fi
}

# 从 git 推导版本号（已去掉 v 前缀）
opentmd_git_version() {
  local v=""
  if have git; then
    v="$(git -C "$OPENTMD_ROOT" describe --tags --always --dirty 2>/dev/null || true)"
  fi
  [ -n "$v" ] || v="dev"
  opentmd_strip_v "$v"
}

# ── 镜像 ──────────────────────────────────────────────────────
opentmd_source_mirror() {
  local f="${OPENTMD_SCRIPTS_DIR}/mirror-env.sh"
  [ -f "$f" ] || return 0
  # shellcheck source=mirror-env.sh
  . "$f"
}

# ── 校验和 ────────────────────────────────────────────────────
# 输出文件的 sha256 十六进制摘要
opentmd_sha256_hex() {
  local f="$1" out=""
  if have sha256sum; then
    out="$(sha256sum "$f")"
  elif have shasum; then
    out="$(shasum -a 256 "$f")"
  elif have openssl; then
    out="$(openssl dgst -sha256 "$f")"
    out="${out##* }"
  else
    die "缺少 sha256 工具（sha256sum / shasum / openssl）"
  fi
  printf '%s\n' "${out%% *}"
}

# ── 文件安装 ──────────────────────────────────────────────────
# 先写入同目录临时文件再 rename：覆盖正在运行的二进制也不会 ETXTBSY
opentmd_install_atomic() {
  local src="$1" dst="$2" mode="${3:-755}"
  local dir tmp
  [ -f "$src" ] || die "待安装文件不存在: $src"
  dir="$(dirname "$dst")"
  [ -d "$dir" ] || mkdir -p "$dir"
  tmp="${dir}/.$(basename "$dst").new.$$"
  rm -f "$tmp"
  if ! install -m "$mode" "$src" "$tmp" 2>/dev/null; then
    rm -f "$tmp"
    return 1
  fi
  mv -f "$tmp" "$dst"
}

# 判断目录是否在 PATH 中
opentmd_in_path() {
  case ":${PATH}:" in
    *":$1:"*) return 0 ;;
    *) return 1 ;;
  esac
}
