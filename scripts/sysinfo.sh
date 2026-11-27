#!/usr/bin/env bash
# OpenTMD 本机配置信息获取脚本
#
# 用法:
#   ./scripts/sysinfo.sh             # 人类可读
#   ./scripts/sysinfo.sh --json      # JSON（适合上报/粘贴）
#   ./scripts/sysinfo.sh --verbose   # 附带更详细的硬件信息
#   ./scripts/sysinfo.sh --no-color  # 关闭 ANSI 颜色
#
# 环境变量:
#   SYSINFO_VERBOSE=1  等价于 --verbose
#   NO_COLOR=1         等价于 --no-color

set -euo pipefail

# ── 参数 ──────────────────────────────────────────────────────
JSON_MODE=0
NO_COLOR_FLAG=0
VERBOSE="${SYSINFO_VERBOSE:-0}"

usage() {
  cat <<'EOF'
opentmd-cli sysinfo

Usage: ./scripts/sysinfo.sh [options]

Options:
      --json      以 JSON 输出（字段结构稳定）
      --verbose   显示 CPU 频率/缓存、内存插槽等详细信息
      --no-color  关闭 ANSI 颜色
  -h, --help      显示帮助

Environment:
  SYSINFO_VERBOSE=1   等价于 --verbose
  NO_COLOR=1          等价于 --no-color
EOF
}

for arg in "$@"; do
  case "$arg" in
    --json) JSON_MODE=1 ;;
    --verbose) VERBOSE=1 ;;
    --no-color) NO_COLOR_FLAG=1 ;;
    -h|--help) usage; exit 0 ;;
    *) printf '!! 未知参数: %s (try --help)\n' "$arg" >&2; exit 2 ;;
  esac
done

# ── 颜色 ──────────────────────────────────────────────────────
if [ "$NO_COLOR_FLAG" = "1" ] || [ -n "${NO_COLOR:-}" ] ||
  [ ! -t 1 ] || [ "${TERM:-dumb}" = "dumb" ]; then
  C_BLUE=''; C_YELLOW=''; C_RESET=''; C_BOLD=''
else
  C_BLUE=$'\033[1;34m'; C_YELLOW=$'\033[33m'; C_RESET=$'\033[0m'; C_BOLD=$'\033[1m'
fi

# ── 格式化辅助 ────────────────────────────────────────────────
log()     { printf '  %-18s %s\n' "$1" "$2"; }
section() { printf '\n%s%s%s\n' "$C_BLUE" "$1" "$C_RESET"; }
warn()    { printf '  %-18s %s%s%s\n' "$1" "$C_YELLOW" "$2" "$C_RESET" >&2; }

# ── 工具函数 ──────────────────────────────────────────────────
command_exists() { command -v "$1" >/dev/null 2>&1; }
trim() { sed 's/^[[:space:]]*//;s/[[:space:]]*$//'; }

# JSON 字符串转义：压平换行/制表，转义反斜杠与双引号
json_escape() {
  printf '%s' "$1" | tr '\n\r\t' '   ' | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

# 纯数字原样输出，否则输出 null（保证 JSON 合法）
json_num() {
  case "$1" in
    ''|*[!0-9]*) printf 'null' ;;
    *) printf '%s' "$1" ;;
  esac
}

# ── 系统信息 ──────────────────────────────────────────────────
get_os() {
  if [ "$(uname -s)" = "Darwin" ] && command_exists sw_vers; then
    printf '%s %s\n' "$(sw_vers -productName)" "$(sw_vers -productVersion)"
  elif [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    (. /etc/os-release && printf '%s %s (%s)\n' "${NAME:-Linux}" \
      "${VERSION_ID:-}" "${VERSION_CODENAME:-unknown}")
  else
    uname -s
  fi
}

get_kernel() { uname -r; }
get_arch() { uname -m; }
get_hostname() { hostname 2>/dev/null || echo "unknown"; }

get_uptime() {
  local sec=0 boot
  if [ -r /proc/uptime ]; then
    sec="$(cut -d' ' -f1 /proc/uptime | cut -d'.' -f1)"
  elif command_exists sysctl; then
    boot="$(sysctl -n kern.boottime 2>/dev/null | awk -F'[ ,]' '{print $4}')"
    case "$boot" in
      ''|*[!0-9]*) sec=0 ;;
      *) sec=$(( $(date +%s) - boot )) ;;
    esac
  fi
  case "$sec" in ''|*[!0-9]*) sec=0 ;; esac
  [ "$sec" -ge 0 ] || sec=0

  local days=$(( sec / 86400 ))
  local hours=$(( (sec % 86400) / 3600 ))
  local mins=$(( (sec % 3600) / 60 ))
  if [ "$days" -gt 0 ]; then
    printf '%dd %dh %dm\n' "$days" "$hours" "$mins"
  else
    printf '%dh %dm\n' "$hours" "$mins"
  fi
}

get_load() {
  if [ -r /proc/loadavg ]; then
    awk '{printf "%s, %s, %s\n", $1, $2, $3}' /proc/loadavg
  elif command_exists sysctl; then
    sysctl -n vm.loadavg 2>/dev/null | sed 's/[{ }]/ /g' | trim
  else
    uptime 2>/dev/null | sed 's/.*load averages*://' | trim
  fi
}

# ── CPU ───────────────────────────────────────────────────────
get_cpu_model() {
  if command_exists lscpu; then
    lscpu | awk -F: '/Model name/{print $2; exit}' | trim
  elif [ -r /proc/cpuinfo ]; then
    awk -F: '/model name/{print $2; exit}' /proc/cpuinfo | trim
  elif command_exists sysctl; then
    sysctl -n machdep.cpu.brand_string 2>/dev/null || echo "N/A"
  else
    echo "N/A"
  fi
}

get_cpu_cores() {
  if command_exists lscpu; then
    lscpu | awk -F: '/^CPU\(s\)/{gsub(/ /,"",$2); print $2; exit}'
  elif [ -r /proc/cpuinfo ]; then
    grep -c '^processor' /proc/cpuinfo
  elif command_exists sysctl; then
    sysctl -n hw.ncpu 2>/dev/null || echo "N/A"
  else
    echo "N/A"
  fi
}

get_cpu_threads_per_core() {
  if command_exists lscpu; then
    lscpu | awk -F: '/Thread\(s\) per core/{gsub(/ /,"",$2); print $2; exit}'
  else
    echo "N/A"
  fi
}

get_cpu_min_freq() {
  command_exists lscpu || return 0
  lscpu | awk -F: '/CPU min MHz/{gsub(/ /,"",$2); print $2; exit}'
}

get_cpu_max_freq() {
  command_exists lscpu || return 0
  lscpu | awk -F: '/CPU max MHz/{gsub(/ /,"",$2); print $2; exit}'
}

get_cpu_cache() {
  command_exists lscpu || return 0
  lscpu | awk -F: '/L3 cache/{print $2; exit}' | trim
}

# 读取 lscpu 的 Flags 行（ARM/x86 通用）
_cpu_flags() {
  command_exists lscpu || return 0
  lscpu | awk '/^Flags:/{sub(/^Flags:[[:space:]]*/,""); print; exit}'
}

get_cpu_flags_x86() {
  local flags result=""
  flags="$(_cpu_flags)"
  [ -n "$flags" ] || { echo "N/A"; return 0; }
  case "$flags" in *sse4_1*) result="${result}SSE4.1 " ;; esac
  case "$flags" in *sse4_2*) result="${result}SSE4.2 " ;; esac
  case "$flags" in *avx2*)   result="${result}AVX2 " ;; esac
  case "$flags" in *avx512*) result="${result}AVX-512 " ;; esac
  case "$flags" in *aes*)    result="${result}AES-NI " ;; esac
  case "$flags" in *vmx*)    result="${result}VT-x " ;; esac
  case "$flags" in *svm*)    result="${result}AMD-V " ;; esac
  printf '%s\n' "${result:-N/A}"
}

get_cpu_flags_arm() {
  local flags result=""
  flags="$(_cpu_flags)"
  [ -n "$flags" ] || { echo "N/A"; return 0; }
  case "$flags" in *aes*)   result="${result}AES " ;; esac
  case "$flags" in *neon*)  result="${result}NEON " ;; esac
  case "$flags" in *asimd*) result="${result}ASIMD " ;; esac
  case "$flags" in *fp*)    result="${result}FP " ;; esac
  printf '%s\n' "${result:-N/A}"
}

# 按架构选择指令集展示，避免在 ARM 上误报 SSE/AVX
get_cpu_flags() {
  case "$(uname -m)" in
    x86_64|amd64|i386|i686) get_cpu_flags_x86 ;;
    aarch64|arm64|armv7l|armv6l) get_cpu_flags_arm ;;
    *) echo "N/A" ;;
  esac
}

# ── 内存 ──────────────────────────────────────────────────────
get_memory() {
  if command_exists free; then
    free -h | awk '/^Mem:/{printf "%s total, %s used, %s available\n", $2, $3, $7}'
  elif command_exists sysctl; then
    local total_bytes pages_free page_size
    total_bytes="$(sysctl -n hw.memsize 2>/dev/null || echo 0)"
    pages_free="$(vm_stat 2>/dev/null | awk '/Pages free/{gsub(/\./,"",$3); print $3}' || true)"
    page_size="$(vm_stat 2>/dev/null | sed -n 's/.*page size of \([0-9][0-9]*\) bytes.*/\1/p' || true)"
    [ -n "$page_size" ] || page_size=4096
    [ -n "$pages_free" ] || pages_free=0
    awk -v t="${total_bytes:-0}" -v f="$pages_free" -v p="$page_size" \
      'BEGIN{printf "%.1fG total, %.1fG free\n", t/1073741824, f*p/1073741824}'
  else
    echo "N/A"
  fi
}

get_swap() {
  if command_exists free; then
    free -h | awk '/^Swap:/{printf "%s total, %s used\n", $2, $3}'
  elif command_exists sysctl && sysctl -n vm.swapusage >/dev/null 2>&1; then
    sysctl -n vm.swapusage 2>/dev/null | sed 's/^vm.swapusage:[[:space:]]*//'
  else
    echo "N/A"
  fi
}

get_memory_detail() {
  if [ "$VERBOSE" != "1" ]; then
    return 0
  fi
  if command_exists dmidecode; then
    dmidecode -t memory 2>/dev/null |
      grep -E '^[[:space:]]+(Size|Type|Speed|Manufacturer):' | head -20 || true
  fi
}

# ── 磁盘 ──────────────────────────────────────────────────────
# macOS 的 df 不支持 --total，需分别处理
_df_has_total() {
  command_exists df && df -h --total >/dev/null 2>&1
}

get_disk_info() {
  if ! command_exists df; then
    echo "N/A"
    return 0
  fi
  if _df_has_total; then
    df -h --total | awk 'NR==1{next}
      /^\/dev/ || /^total/ {printf "%-28s %6s %6s %6s %5s %s\n", $1, $2, $3, $4, $5, $6}'
  else
    df -h | awk 'NR==1{next}
      /^\/dev/ {printf "%-28s %6s %6s %6s %5s %s\n", $1, $2, $3, $4, $5, $9}'
  fi
}

get_disk_summary() {
  if ! command_exists df; then
    echo "N/A"
    return 0
  fi
  if _df_has_total; then
    # df --total 的 total 行：Filesystem Size Used Avail Use% Mounted
    df -h --total | awk '/^total/{printf "%s total, %s used, %s avail (%s)\n", $2, $3, $4, $5; found=1}
      END{exit(found?0:1)}' || df -h / | awk 'NR>1{printf "%s total, %s used, %s avail\n", $2, $3, $4}'
  else
    df -h / | awk 'NR>1{printf "%s total, %s used, %s avail\n", $2, $3, $4}'
  fi
}

# ── GPU ───────────────────────────────────────────────────────
get_gpu_info() {
  if command_exists lspci; then
    lspci 2>/dev/null | grep -iE 'vga|3d|display' | sed 's/^[^ ]* //' || true
  elif command_exists system_profiler; then
    system_profiler SPDisplaysDataType 2>/dev/null |
      grep -E 'Chipset|VRAM|Vendor' | trim || true
  else
    echo "N/A"
  fi
}

# ── 网络 ──────────────────────────────────────────────────────
get_network_info() {
  local ip4="" ip6=""
  if command_exists ip; then
    ip4="$(ip -4 addr show 2>/dev/null | awk '/inet /{print $2}' |
      grep -v '^127\.' | head -3 | tr '\n' ' ' || true)"
    ip6="$(ip -6 addr show 2>/dev/null | awk '/inet6 /{print $2}' |
      grep -v '^::1' | head -3 | tr '\n' ' ' || true)"
  elif command_exists ifconfig; then
    ip4="$(ifconfig 2>/dev/null | awk '/inet /{print $2}' |
      grep -v '^127\.' | head -3 | tr '\n' ' ' || true)"
    ip6="$(ifconfig 2>/dev/null | awk '/inet6 /{print $2}' |
      grep -v '^::1' | head -3 | tr '\n' ' ' || true)"
  fi
  printf 'IPv4: %s\n' "${ip4:-N/A}"
  printf 'IPv6: %s\n' "${ip6:-N/A}"
}

# ── Shell / 开发工具 ──────────────────────────────────────────
get_shell() { printf '%s\n' "${SHELL:-N/A}"; }
get_term()  { printf '%s\n' "${TERM:-N/A}"; }

get_dev_tools() {
  local tools=(go node npm python3 rustc cargo docker git make cmake gcc clang)
  local tool ver
  for tool in "${tools[@]}"; do
    command_exists "$tool" || continue
    if [ "$tool" = "go" ]; then
      # go 没有 --version，需用 go version
      ver="$(go version 2>/dev/null | awk '{print $3}' | sed 's/^go//' || true)"
    else
      ver="$("$tool" --version 2>/dev/null | head -1 | sed 's/^[^0-9]*//' | trim | cut -d' ' -f1 || true)"
    fi
    printf '  %-10s %s\n' "$tool" "${ver:-unknown}"
  done
}

# ── JSON 输出 ─────────────────────────────────────────────────
output_json() {
  local os kernel arch hostname uptime load cpu_model cpu_cores mem swap disk gpu
  os="$(get_os)"
  kernel="$(get_kernel)"
  arch="$(get_arch)"
  hostname="$(get_hostname)"
  uptime="$(get_uptime)"
  load="$(get_load)"
  cpu_model="$(get_cpu_model)"
  cpu_cores="$(get_cpu_cores)"
  mem="$(get_memory)"
  swap="$(get_swap)"
  disk="$(get_disk_summary)"
  gpu="$(get_gpu_info | tr '\n' ' ')"

  cat <<EOF
{
  "hostname": "$(json_escape "$hostname")",
  "os": "$(json_escape "$os")",
  "kernel": "$(json_escape "$kernel")",
  "arch": "$(json_escape "$arch")",
  "uptime": "$(json_escape "$uptime")",
  "load": "$(json_escape "$load")",
  "cpu": {
    "model": "$(json_escape "$cpu_model")",
    "cores": $(json_num "$cpu_cores")
  },
  "memory": "$(json_escape "$mem")",
  "swap": "$(json_escape "$swap")",
  "disk": "$(json_escape "$disk")",
  "gpu": "$(json_escape "$gpu")"
}
EOF
}

# ── 主程序 ────────────────────────────────────────────────────
main() {
  if [ "$JSON_MODE" = "1" ]; then
    output_json
    return 0
  fi

  printf '\n'
  printf '╔══════════════════════════════════════════╗\n'
  printf '║      OpenTMD — 本机配置信息              ║\n'
  printf '╚══════════════════════════════════════════╝\n'

  section "■ 系统概览"
  log "主机名"   "$(get_hostname)"
  log "操作系统" "$(get_os)"
  log "内核版本" "$(get_kernel)"
  log "架构"     "$(get_arch)"
  log "运行时间" "$(get_uptime)"
  log "负载"     "$(get_load)"

  section "■ CPU"
  log "型号"     "$(get_cpu_model)"
  log "核心数"   "$(get_cpu_cores) 核"
  if [ "$VERBOSE" = "1" ]; then
    local tpc min_freq max_freq cache
    tpc="$(get_cpu_threads_per_core)"
    [ -n "$tpc" ] && [ "$tpc" != "N/A" ] && log "每核线程" "$tpc"
    min_freq="$(get_cpu_min_freq)"
    max_freq="$(get_cpu_max_freq)"
    if [ -n "$min_freq" ] && [ -n "$max_freq" ]; then
      log "主频范围" "${min_freq} ~ ${max_freq} MHz"
    fi
    cache="$(get_cpu_cache)"
    [ -n "$cache" ] && log "L3 缓存" "$cache"
  fi
  local flags
  flags="$(get_cpu_flags)"
  [ "$flags" != "N/A" ] && log "指令集" "$flags"

  section "■ 内存"
  log "内存"     "$(get_memory)"
  log "交换分区" "$(get_swap)"
  if [ "$VERBOSE" = "1" ]; then
    local detail
    detail="$(get_memory_detail)"
    if [ -n "$detail" ]; then
      printf '%s\n' "$detail" | while IFS= read -r line; do
        log " " "$line"
      done
    fi
  fi

  section "■ 磁盘"
  log "概要" "$(get_disk_summary)"
  printf '\n'
  get_disk_info | while IFS= read -r line; do
    printf '  %s\n' "$line"
  done

  section "■ GPU"
  log "显卡" "$(get_gpu_info | tr '\n' ' ')"

  section "■ 网络"
  get_network_info | while IFS= read -r line; do
    log "" "$line"
  done

  section "■ Shell"
  log "Shell" "$(get_shell)"
  log "Term"  "$(get_term)"

  section "■ 开发工具"
  get_dev_tools

  printf '\n'
}

main
