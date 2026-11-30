#!/usr/bin/env bash
# 一键启动单元测试（UT）：布局检查 → go vet → go test
#
#   ./scripts/dev/ut.sh                      # 全量 go test ./...
#   ./scripts/dev/ut.sh ./internal/agent     # 指定包
#   ./scripts/dev/ut.sh -r TestName          # 按名称过滤（-run）
#   ./scripts/dev/ut.sh -c                   # 生成覆盖率 (coverage.out / coverage/index.html)
#   ./scripts/dev/ut.sh --race -v            # 竞态检测 + 详细输出
#   ./scripts/dev/ut.sh --ext                # 同时编译 VS Code 扩展
#   ./scripts/dev/ut.sh --no-check           # 跳过布局检查与 vet
#   ./scripts/dev/ut.sh --report [dir]       # 生成测试报告（默认 test-report/）：
#                                            #   summary.md（汇总/失败详情/分包覆盖率/慢用例）
#                                            #   junit.xml（CI 通用格式）、coverage.html、test.json
# 以 `sh ut.sh` 调用时自动切换到 bash（脚本依赖 bash 数组）
if [ -z "${BASH_VERSION:-}" ]; then exec bash "$0" "$@"; fi
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

PKGS=()
RUN=""
COVER=0
RACE=0
VERBOSE=0
EXT=0
CHECK=1
REPORT=""

while [ $# -gt 0 ]; do
  case "$1" in
    -r|--run) RUN="${2:?缺少测试名}"; shift ;;
    -c|--cover) COVER=1 ;;
    --race) RACE=1 ;;
    -v|--verbose) VERBOSE=1 ;;
    --ext) EXT=1 ;;
    --no-check) CHECK=0 ;;
    --report)
      REPORT="test-report"
      if [ $# -gt 1 ] && [ "${2#-}" = "$2" ] && [ "${2#./}" = "$2" ]; then REPORT="$2"; shift; fi
      ;;
    -h|--help) sed -n '2,15p' "${BASH_SOURCE[0]}"; exit 0 ;;
    -*) echo "未知参数: $1" >&2; exit 2 ;;
    *) PKGS+=("$1") ;;
  esac
  shift
done
[ ${#PKGS[@]} -eq 0 ] && PKGS=(./...)

command -v go >/dev/null || { echo "未找到 go" >&2; exit 1; }

if [ "$CHECK" = 1 ]; then
  echo "==> 测试布局检查"
  ./scripts/check-test-layout.sh
  echo "==> go vet"
  go vet "${PKGS[@]}"
fi

ARGS=(-count=1)
[ "$VERBOSE" = 1 ] && ARGS+=(-v)
[ "$RACE" = 1 ] && ARGS+=(-race)
[ -n "$RUN" ] && ARGS+=(-run "$RUN")
[ "$COVER" = 1 ] && ARGS+=(-coverprofile=coverage.out -covermode=atomic)

if [ -n "$REPORT" ]; then
  mkdir -p "$REPORT"
  REPORT="$(cd "$REPORT" && pwd)"
  ARGS+=(-json -coverprofile="$REPORT/coverage.out" -covermode=atomic)
  echo "==> go test ${ARGS[*]} ${PKGS[*]}"
  STATUS=0
  go test "${ARGS[@]}" "${PKGS[@]}" > "$REPORT/test.json" || STATUS=$?
  TOTAL=""
  if [ -s "$REPORT/coverage.out" ]; then
    TOTAL="$(go tool cover -func="$REPORT/coverage.out" | awk '/^total:/{print $NF}')"
    go tool cover -html="$REPORT/coverage.out" -o "$REPORT/coverage.html"
  fi
  go run ./scripts/dev/testreport/main.go -in "$REPORT/test.json" \
    -junit "$REPORT/junit.xml" -md "$REPORT/summary.md" -total-coverage "$TOTAL"
  sed -n '1,/^## 分包结果/p' "$REPORT/summary.md" | sed '$d'
  echo "测试报告: $REPORT/summary.md"
  echo "JUnit:    $REPORT/junit.xml"
  [ -s "$REPORT/coverage.html" ] && echo "覆盖率:   $REPORT/coverage.html"
  if [ "$STATUS" != 0 ]; then
    echo "UT 失败（go test 退出码 $STATUS）" >&2
    exit "$STATUS"
  fi
else
  echo "==> go test ${ARGS[*]} ${PKGS[*]}"
  go test "${ARGS[@]}" "${PKGS[@]}"
fi

if [ "$COVER" = 1 ] && [ -z "$REPORT" ]; then
  go tool cover -func=coverage.out | tail -n 1
  mkdir -p coverage
  go tool cover -html=coverage.out -o coverage/index.html
  echo "覆盖率报告: ${ROOT}/coverage/index.html"
fi

if [ "$EXT" = 1 ]; then
  echo "==> VS Code 扩展编译"
  (cd extensions/vscode-opentmd && { [ -d node_modules ] || npm ci --no-audit --no-fund --silent; } && npm run compile --silent)
fi

echo "UT 完成"
