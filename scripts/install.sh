#!/usr/bin/env bash
# opentmd-cli 一键安装脚本
#
#   curl -fsSL https://raw.githubusercontent.com/opentmd/opentmd/main/scripts/install.sh | bash
#   curl -fsSL .../install.sh | bash -s -- --version v0.1.0
#
# 环境变量:
#   OPENTMD_VERSION      版本 tag (default: 自动检测 latest release)
#   OPENTMD_REPO         GitHub 仓库 (default: opentmd/opentmd)
#   OPENTMD_INSTALL_DIR  安装目录 (default: /usr/local/bin 或 ~/.local/bin)
#   OPENTMD_NO_PATH_EDIT 设为 1 跳过 shell rc PATH 写入
#   OPENTMD_SKIP_VERIFY  设为 1 跳过 sha256 校验（不推荐）
#
# 退出码: 0 成功；1 失败；2 参数错误

# 本脚本用 bash 语法编写；被 curl | sh 调用时给出明确指引而不是静默出错
if [ -z "${BASH_VERSION:-}" ]; then
  echo "opentmd installer requires bash. Re-run with: curl -fsSL <url> | bash" >&2
  exit 2
fi

set -eu
set -o pipefail 2>/dev/null || true

OPENTMD_REPO="${OPENTMD_REPO:-opentmd/opentmd}"
BINARY_NAME="opentmd"
INSTALLER_MARKER="# Added by opentmd-cli installer"
REPO_API="https://api.github.com/repos/${OPENTMD_REPO}/releases/latest"
RELEASE_WEB="${OPENTMD_RELEASE_WEB:-https://github.com/${OPENTMD_REPO}/releases}"
# 允许指向自建镜像/本地目录（例如内网分发、离线包测试）
RELEASE_BASE="${OPENTMD_RELEASE_BASE:-${RELEASE_WEB}/download}"

FROM_SOURCE=0
SKIP_VERIFY="${OPENTMD_SKIP_VERIFY:-0}"
TMP_DIR=""

log()  { printf '==> %s\n' "$*" >&2; }
warn() { printf '!! %s\n' "$*" >&2; }
die()  { printf '!! %s\n' "$*" >&2; exit 1; }

cleanup() {
  if [ -n "${TMP_DIR:-}" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
}
trap cleanup EXIT INT TERM

usage() {
  cat <<EOF
opentmd-cli installer

Usage:
  curl -fsSL https://raw.githubusercontent.com/${OPENTMD_REPO}/master/scripts/install.sh | bash
  ./scripts/install.sh [options]

Options:
  --version TAG   安装指定 release，例如 --version v0.2.0（可省略 v）
  --dir DIR       安装目录（等价 OPENTMD_INSTALL_DIR）
  --source        跳过 release，直接从当前源码目录编译
  --skip-verify   不校验下载文件的 sha256（默认校验，资产缺失时自动跳过）
  -h, --help      显示帮助

Environment:
  OPENTMD_VERSION       Release tag (default: latest from GitHub)
  OPENTMD_REPO          GitHub repo (default: ${OPENTMD_REPO})
  OPENTMD_INSTALL_DIR   Install directory
  OPENTMD_NO_PATH_EDIT  跳过 shell rc PATH 写入（设为 1）
  OPENTMD_SKIP_VERIFY   跳过 sha256 校验（设为 1）

Release assets:
  opentmd_<os>_<arch>.tar.gz (+ .sha256)，Windows 通过 npm 安装。
EOF
}

# ── 下载工具 ──────────────────────────────────────────────────
HAVE_CURL=0
setup_download_tools() {
  if command -v curl >/dev/null 2>&1; then
    HAVE_CURL=1
    return 0
  fi
  if command -v wget >/dev/null 2>&1; then
    HAVE_CURL=0
    return 0
  fi
  die "需要 curl 或 wget"
}

http_get() {
  if [ "$HAVE_CURL" = "1" ]; then
    curl -fsSL --connect-timeout 10 --max-time 30 --retry 2 "$1"
  else
    wget -qO- --timeout=30 --tries=2 "$1"
  fi
}

http_download() { # url dest
  if [ "$HAVE_CURL" = "1" ]; then
    curl -fL --connect-timeout 10 --max-time 300 --retry 2 -o "$2" "$1"
  else
    wget -q --timeout=60 --tries=2 -O "$2" "$1"
  fi
}

# 跟随 releases/latest 的 302 拿到 tag（API 被限流或被墙时的兜底）
resolve_latest_tag_from_redirect() {
  local location=""
  if [ "$HAVE_CURL" = "1" ]; then
    location="$(curl -fsSI -o /dev/null -w '%{redirect_url}' "${RELEASE_WEB}/latest" 2>/dev/null || true)"
  else
    location="$(wget -qS --spider "${RELEASE_WEB}/latest" 2>&1 | awk '/^[[:space:]]*Location:/{print $2}' | tr -d '\r' | tail -n1)"
  fi
  [ -n "$location" ] || return 1
  printf '%s\n' "${location##*/}"
}

# ── 平台 ──────────────────────────────────────────────────────
detect_os() {
  case "$(uname -s)" in
    Linux) echo "linux" ;;
    Darwin) echo "darwin" ;;
    MINGW*|MSYS*|CYGWIN*)
      warn "Windows 请改用 npm 安装: npm install -g @opentmd/cli"
      return 1
      ;;
    *) warn "不支持的操作系统: $(uname -s)"; return 1 ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *) warn "不支持的架构: $(uname -m)"; return 1 ;;
  esac
}

choose_install_dir() {
  if [ -n "${OPENTMD_INSTALL_DIR:-}" ]; then
    # 展开开头的 ~
    case "$OPENTMD_INSTALL_DIR" in
      "~/"*) printf '%s\n' "${HOME}/${OPENTMD_INSTALL_DIR#\~/}" ;;
      "~") printf '%s\n' "$HOME" ;;
      *) printf '%s\n' "$OPENTMD_INSTALL_DIR" ;;
    esac
    return 0
  fi
  if [ -w /usr/local/bin ] 2>/dev/null; then
    echo "/usr/local/bin"
    return 0
  fi
  mkdir -p "${HOME}/.local/bin"
  echo "${HOME}/.local/bin"
}

# ── 版本 ──────────────────────────────────────────────────────
normalize_version() {
  case "$1" in
    v*) printf '%s\n' "$1" ;;
    [0-9]*) printf 'v%s\n' "$1" ;;
    *) printf '%s\n' "$1" ;;
  esac
}

resolve_version() {
  if [ -n "${OPENTMD_VERSION:-}" ]; then
    normalize_version "$OPENTMD_VERSION"
    return 0
  fi

  log "检测最新版本"
  local tag=""
  tag="$(http_get "$REPO_API" 2>/dev/null |
    sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1 || true)"
  if [ -n "$tag" ]; then
    printf '%s\n' "$tag"
    return 0
  fi

  tag="$(resolve_latest_tag_from_redirect || true)"
  if [ -n "$tag" ]; then
    warn "GitHub API 不可用，已从 releases/latest 重定向解析到 ${tag}"
    printf '%s\n' "$tag"
    return 0
  fi

  warn "无法自动检测版本（网络受限？）"
  warn "请指定版本重试: --version v0.2.0"
  return 1
}

# ── 校验和 ────────────────────────────────────────────────────
sha256_hex() {
  local out=""
  if command -v sha256sum >/dev/null 2>&1; then
    out="$(sha256sum "$1")"
  elif command -v shasum >/dev/null 2>&1; then
    out="$(shasum -a 256 "$1")"
  elif command -v openssl >/dev/null 2>&1; then
    out="$(openssl dgst -sha256 "$1")"
    out="${out##* }"
  else
    return 1
  fi
  printf '%s\n' "${out%% *}"
}

# 校验 ${url}.sha256；资产不存在时跳过（兼容旧 release），摘要不匹配则返回 1。
# 注意：本函数可能运行在命令替换的子 shell 中，不能在此 exit，由调用方决定是否中止。
verify_checksum() { # url file
  local url="$1" file="$2" expected="" actual=""
  if [ "$SKIP_VERIFY" = "1" ]; then
    warn "已跳过 sha256 校验（OPENTMD_SKIP_VERIFY=1）"
    return 0
  fi
  expected="$(http_get "${url}.sha256" 2>/dev/null | awk 'NR==1{print $1}' || true)"
  if [ -z "$expected" ]; then
    warn "未找到 ${url}.sha256，跳过校验"
    return 0
  fi
  case "$expected" in
    *[!0-9a-fA-F]*) warn "校验和格式异常，跳过校验"; return 0 ;;
  esac
  if ! actual="$(sha256_hex "$file")"; then
    warn "本机缺少 sha256 工具，跳过校验"
    return 0
  fi
  if [ "$actual" != "$expected" ]; then
    rm -f "$file"
    warn "sha256 校验失败: 期望 ${expected}，实际 ${actual}"
    return 1
  fi
  log "sha256 校验通过"
  return 0
}

# ── 下载 release ──────────────────────────────────────────────
# 结果通过 DOWNLOADED_URL 返回（本函数需在当前 shell 执行，避免子 shell 丢状态）。
# 返回码: 0 成功；1 网络/资产不存在（可降级源码安装）；2 sha256 校验失败（必须中止）
DOWNLOADED_URL=""
try_download_release() { # version os arch dest
  local version="$1" os="$2" arch="$3" dest="$4"
  local asset="${BINARY_NAME}_${os}_${arch}"
  local bare="${version#v}"
  local urls=(
    "${RELEASE_BASE}/${version}/${asset}.tar.gz"
    "${RELEASE_BASE}/${version}/${BINARY_NAME}_${bare}_${os}_${arch}.tar.gz"
    "${RELEASE_BASE}/${version}/${BINARY_NAME}_${version}_${os}_${arch}.tar.gz"
    "${RELEASE_BASE}/${version}/${asset}"
  )
  local url
  DOWNLOADED_URL=""
  for url in "${urls[@]}"; do
    log "尝试 ${url}"
    if http_download "$url" "$dest" 2>/dev/null && [ -s "$dest" ]; then
      # GitHub 404 页面 / 代理错误页也会落盘，用魔数粗筛掉
      if head -c 4 "$dest" 2>/dev/null | grep -q '<' 2>/dev/null; then
        rm -f "$dest"
        continue
      fi
      if ! verify_checksum "$url" "$dest"; then
        # 校验失败立即中止：绝不带着可疑产物继续，也不静默降级
        return 2
      fi
      DOWNLOADED_URL="$url"
      return 0
    fi
    rm -f "$dest"
  done
  return 1
}

# 从下载物中取出可执行文件到 $2
extract_binary() { # file dir
  local file="$1" dir="$2" magic bin=""
  magic="$(od -An -tx1 -N2 "$file" 2>/dev/null | tr -d ' \n' || true)"

  case "$magic" in
    1f8b) # gzip
      command -v tar >/dev/null 2>&1 || return 1
      tar -xzf "$file" -C "$dir" 2>/dev/null || return 1
      ;;
    504b0304) # zip（未来可能使用）
      command -v unzip >/dev/null 2>&1 || return 1
      unzip -q "$file" -d "$dir" 2>/dev/null || return 1
      ;;
    *)
      # 裸二进制
      mv -f "$file" "${dir}/${BINARY_NAME}" || return 1
      chmod 755 "${dir}/${BINARY_NAME}"
      ;;
  esac

  if [ -f "${dir}/${BINARY_NAME}" ]; then
    bin="${dir}/${BINARY_NAME}"
  else
    bin="$(find "$dir" -maxdepth 2 -type f -name "$BINARY_NAME" | head -n1)"
  fi
  [ -n "$bin" ] && [ -f "$bin" ] || return 1
  printf '%s\n' "$bin"
}

# 同目录临时文件 + rename：覆盖正在运行的二进制也不会 ETXTBSY
install_binary() { # src dst
  local src="$1" dst="$2" dir tmp
  dir="$(dirname "$dst")"
  mkdir -p "$dir"
  tmp="${dir}/.${BINARY_NAME}.new.$$"
  rm -f "$tmp"
  if ! install -m 755 "$src" "$tmp"; then
    rm -f "$tmp"
    return 1
  fi
  mv -f "$tmp" "$dst"
}

install_from_release() {
  local os arch version dest url bin rc=0
  os="$(detect_os)" || return 1
  arch="$(detect_arch)" || return 1
  version="$(resolve_version)" || return 1

  TMP_DIR="$(mktemp -d)"
  dest="${TMP_DIR}/artifact"

  try_download_release "$version" "$os" "$arch" "$dest" || rc=$?
  if [ "$rc" = "2" ]; then
    return 2
  fi
  if [ "$rc" != "0" ]; then
    return 1
  fi
  url="$DOWNLOADED_URL"
  log "已下载 ${url}"

  bin="$(extract_binary "$dest" "$TMP_DIR")" || {
    warn "无法从下载物中提取 ${BINARY_NAME}"
    return 1
  }

  install_binary "$bin" "${INSTALL_DIR}/${BINARY_NAME}" || return 1
  return 0
}

install_from_source() {
  local root ver
  root="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." 2>/dev/null && pwd || true)"
  [ -n "$root" ] && [ -f "${root}/go.mod" ] || return 1

  command -v go >/dev/null 2>&1 || { warn "从源码安装需要 go，但未找到"; return 1; }

  # 复用仓库脚本的镜像配置（存在时）
  if [ -f "${root}/scripts/mirror-env.sh" ]; then
    # shellcheck source=scripts/mirror-env.sh
    . "${root}/scripts/mirror-env.sh"
  fi

  ver="dev"
  if command -v git >/dev/null 2>&1; then
    ver="$(git -C "$root" describe --tags --always --dirty 2>/dev/null || true)"
    ver="${ver#v}"
    [ -n "$ver" ] || ver="dev"
  fi

  log "从源码编译（${root}，version=${ver}）"
  TMP_DIR="$(mktemp -d)"
  (
    cd "$root"
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/opentmd/opentmd-cli/internal/version.Version=${ver}" \
      -o "${TMP_DIR}/${BINARY_NAME}" \
      ./cmd/opentmd/
  ) || return 1

  install_binary "${TMP_DIR}/${BINARY_NAME}" "${INSTALL_DIR}/${BINARY_NAME}" || return 1
  return 0
}

# ── PATH ──────────────────────────────────────────────────────
ensure_path_in_shell_rc() {
  local rc line
  if [ "${OPENTMD_NO_PATH_EDIT:-}" = "1" ]; then
    return 0
  fi
  if case ":${PATH}:" in *":${INSTALL_DIR}:"*) true ;; *) false ;; esac; then
    return 0
  fi

  line="export PATH=\"${INSTALL_DIR}:\$PATH\""
  if [ -n "${ZSH_VERSION:-}" ] || [ "$(basename "${SHELL:-}")" = "zsh" ]; then
    rc="${HOME}/.zshrc"
  elif [ -n "${BASH_VERSION:-}" ] || [ "$(basename "${SHELL:-}")" = "bash" ]; then
    rc="${HOME}/.bashrc"
  else
    warn "请手动将 ${INSTALL_DIR} 加入 PATH:"
    warn "  ${line}"
    return 0
  fi

  if [ -f "$rc" ] && grep -qxF "$line" "$rc" 2>/dev/null; then
    return 0
  fi

  {
    printf '\n%s\n%s\n' "$INSTALLER_MARKER" "$line"
  } >>"$rc"
  log "已把 PATH 写入 ${rc}"
  printf '\n立即生效请运行: source %s\n' "$rc" >&2
}

verify_install() {
  local bin="${INSTALL_DIR}/${BINARY_NAME}"
  if [ ! -x "$bin" ]; then
    warn "安装后找不到可执行文件: $bin"
    return 1
  fi
  if out="$("$bin" --version 2>/dev/null)"; then
    log "验证通过: ${out}"
    return 0
  fi
  warn "安装完成但 --version 执行失败: $bin"
  return 1
}

# ── 参数 ──────────────────────────────────────────────────────
parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --version)
        [ $# -ge 2 ] || die "--version 需要一个值"
        OPENTMD_VERSION="$2"
        shift
        ;;
      --version=*) OPENTMD_VERSION="${1#*=}" ;;
      --dir|--install-dir)
        [ $# -ge 2 ] || die "--dir 需要一个值"
        OPENTMD_INSTALL_DIR="$2"
        shift
        ;;
      --dir=*|--install-dir=*) OPENTMD_INSTALL_DIR="${1#*=}" ;;
      --source) FROM_SOURCE=1 ;;
      --skip-verify) SKIP_VERIFY=1 ;;
      -h|--help) usage; exit 0 ;;
      *)
        usage >&2
        die "未知参数: $1"
        ;;
    esac
    shift
  done
}

main() {
  parse_args "$@"
  setup_download_tools

  INSTALL_DIR="$(choose_install_dir)"
  mkdir -p "$INSTALL_DIR"

  log "opentmd-cli 安装"
  log "安装目录: ${INSTALL_DIR}"

  if [ "$FROM_SOURCE" = "1" ]; then
    install_from_source || die "从源码编译失败"
    log "已从源码安装"
  else
    local rc=0
    install_from_release || rc=$?
    if [ "$rc" = "2" ]; then
      die "下载文件 sha256 校验失败，已中止安装（不降级到源码编译）。请检查网络/镜像是否被篡改后重试"
    elif [ "$rc" = "0" ]; then
      log "已从 release 安装"
    elif install_from_source; then
      log "release 不可用，已从源码安装"
    else
      warn "既无法下载 release，也没有可编译的源码目录"
      warn "请检查网络，或用 --version 指定版本；也可手动安装:"
      warn "  go build -o ~/.local/bin/opentmd ./cmd/opentmd/"
      exit 1
    fi
  fi

  log "完成: ${INSTALL_DIR}/${BINARY_NAME}"
  verify_install || true
  ensure_path_in_shell_rc

  printf '\n下一步:\n  1. opentmd login\n  2. cd your-project && opentmd\n' >&2
  printf '\n或通过 npm 安装: npm install -g @opentmd/cli\n' >&2
  return 0
}

main "$@"
