#!/usr/bin/env bash
# 一键更新并提交脚本
# 用法:
#   ./git_sync.sh                     # 使用默认提交信息
#   ./git_sync.sh "fix: 修复订单金额计算"   # 自定义提交信息
#
# 流程: git add -> git commit -> git pull --rebase -> git push
# crmeb/runtime/ 不入库（.gitignore + 取消跟踪）；本脚本再兜底撤出暂存
set -euo pipefail

cd "$(dirname "$0")"

if [[ -d .git/rebase-merge || -d .git/rebase-apply ]]; then
  echo "错误: 检测到未完成的 rebase，请先处理后再同步："
  echo "  git status"
  echo "  # 冲突已解决: git rebase --continue"
  echo "  # 空提交可跳过: git rebase --skip"
  echo "  # 放弃本次 rebase: git rebase --abort"
  exit 1
fi

BRANCH=$(git branch --show-current)
if [[ -z "$BRANCH" ]]; then
  echo "错误: 当前不在任何分支上（detached HEAD），无法同步。"
  echo "请先切回分支，例如: git checkout master"
  exit 1
fi

MSG="${1:-chore: routine sync $(date +%F)}"

# 1. 暂存改动
echo "==> git add -A"
git add -A

# 兜底：runtime 新增/修改不进提交；保留「删除跟踪」以便清理历史误入库
# 用管道而非 < <(...)，以便 sh git_sync.sh（macOS /bin/sh 禁进程替换）也能跑
if git diff --cached --name-status -- crmeb/runtime 2>/dev/null | grep -q .; then
  git diff --cached --name-status -- crmeb/runtime 2>/dev/null | while IFS=$'\t' read -r status path; do
    [[ -z "${path:-}" ]] && continue
    case "$status" in
      D) ;; # 保留删除（取消跟踪）
      *)
        echo "==> 取消暂存 runtime 变更: $status $path"
        git restore --staged -- "$path" 2>/dev/null || true
        ;;
    esac
  done
fi

# 2. 有改动才提交
if git diff --cached --quiet; then
  echo "==> 没有需要提交的改动，跳过 commit"
else
  echo "==> git commit -m \"$MSG\""
  git commit -m "$MSG"
fi

# 3. 拉取前丢弃仍被跟踪的 runtime 工作区脏文件，避免 rebase 被 .timer 打断
if git ls-files -- crmeb/runtime 2>/dev/null | grep -q .; then
  if ! git diff --quiet -- crmeb/runtime 2>/dev/null; then
    echo "==> 还原已跟踪的 crmeb/runtime/ 本地改动（避免 pull --rebase 失败）"
    git restore --worktree -- crmeb/runtime 2>/dev/null || true
  fi
fi

# 避免 git pull --rebase 读到重复 FETCH_HEAD 条目时报
# 「Cannot rebase onto multiple branches」（gitcode 偶发双写同一分支）
echo "==> git fetch origin $BRANCH && git rebase origin/$BRANCH"
git fetch origin "$BRANCH"
git rebase "origin/$BRANCH"

# 4. 推送
echo "==> git push origin $BRANCH"
git push origin "$BRANCH"

echo "==> 完成: 更新并提交成功"
