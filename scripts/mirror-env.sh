#!/usr/bin/env bash
# 国内镜像环境变量（被 scripts/build.sh / install.sh / deploy-local.sh source）
#
#   USE_CN_MIRROR=0 ./scripts/build.sh               # 关闭国内源
#   GOPROXY=https://your-proxy,direct ./scripts/build.sh   # 自定义 Go 代理
#   OPENTMD_KEEP_GOSUMDB=1 ./scripts/build.sh        # 保留用户设置的 GOSUMDB
#
# 本文件只设置环境变量，不打印输出；需要持久化请运行 scripts/setup-mirror.sh。

# 供 setup-mirror.sh 复用的唯一默认值来源
OPENTMD_GOPROXY_DEFAULT="https://goproxy.cn,https://goproxy.io,direct"
OPENTMD_NPM_REGISTRY_DEFAULT="https://registry.npmmirror.com"

: "${USE_CN_MIRROR:=1}"

if [ "$USE_CN_MIRROR" != "1" ]; then
  # 被 source 时 return，被直接执行时 exit
  return 0 2>/dev/null || exit 0
fi

# Go module proxy：goproxy.cn 优先，失败回退 goproxy.io，最后直连
export GOPROXY="${GOPROXY:-${OPENTMD_GOPROXY_DEFAULT}}"

# 校验库：sum.golang.org 在国内常超时，改用 Google 官方的国内镜像 sum.golang.google.cn。
# 不要设为 off：go.mod 声明的 toolchain 需要下载时，GOSUMDB=off 会使下载失败并让构建静默退出。
# 显式设置 OPENTMD_KEEP_GOSUMDB=1 可保留调用方已有的 GOSUMDB。
if [ "${OPENTMD_KEEP_GOSUMDB:-0}" = "1" ]; then
  :
else
  export GOSUMDB="${OPENTMD_GOSUMDB:-sum.golang.google.cn}"
fi

# npm（VS Code 扩展构建）
export NPM_CONFIG_REGISTRY="${NPM_CONFIG_REGISTRY:-${OPENTMD_NPM_REGISTRY_DEFAULT}}"
