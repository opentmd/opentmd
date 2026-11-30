#!/usr/bin/env bash
# 一键构建 VS Code 扩展：依赖 → 编译 → 打包 .vsix → 安装到 VS Code
#
#   ./scripts/build-vscode.sh               # 构建 + 打包 + 安装
#   ./scripts/build-vscode.sh --no-install  # 只打包
#   ./scripts/build-vscode.sh --cli         # 同时构建 CLI (scripts/build.sh)
#   CODE_BIN=code-insiders ./scripts/build-vscode.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
EXT="${ROOT}/extensions/vscode-opentmd"
VSIX="${EXT}/dist/opentmd-vscode.vsix"
CODE_BIN="${CODE_BIN:-code}"
INSTALL=1
BUILD_CLI=0

for arg in "$@"; do
  case "$arg" in
    --no-install) INSTALL=0 ;;
    --cli) BUILD_CLI=1 ;;
    -h|--help) sed -n '2,8p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "未知参数: $arg" >&2; exit 2 ;;
  esac
done

command -v node >/dev/null || { echo "未找到 node" >&2; exit 1; }
command -v npm >/dev/null || { echo "未找到 npm" >&2; exit 1; }
[ -f "${EXT}/package.json" ] || { echo "扩展不存在: ${EXT}" >&2; exit 1; }

if [ "$BUILD_CLI" = 1 ]; then
  echo "==> 构建 CLI"
  "${ROOT}/scripts/build.sh"
fi

cd "$EXT"
echo "==> 安装依赖"
if [ -f package-lock.json ]; then npm ci --no-audit --no-fund --silent; else npm install --no-audit --no-fund --silent; fi

echo "==> 编译"
rm -rf out
npm run compile --silent

echo "==> 打包"
mkdir -p dist
npm run package --silent
[ -f "$VSIX" ] || { echo "未生成 ${VSIX}" >&2; exit 1; }
echo "产物: ${VSIX} ($(du -h "$VSIX" | cut -f1))"

if [ "$INSTALL" = 1 ]; then
  if command -v "$CODE_BIN" >/dev/null; then
    echo "==> 安装到 VS Code"
    "$CODE_BIN" --install-extension "$VSIX" --force
    echo "完成，请在 VS Code 执行 Developer: Reload Window"
  else
    echo "未找到 ${CODE_BIN}，已跳过安装；手动: code --install-extension ${VSIX}"
  fi
fi
