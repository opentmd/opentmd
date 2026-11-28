#!/usr/bin/env bash
# Enterprise release helper: bump VERSION, refresh CHANGELOG, create annotated tag.
#
# Usage:
#   ./scripts/release.sh                  # show current version
#   ./scripts/release.sh bump patch|minor|major
#   ./scripts/release.sh bump 0.2.0       # set exact version
#   ./scripts/release.sh tag              # git tag v$(cat VERSION) (annotated)
#   ./scripts/release.sh check            # run version gate
#
# Does not push. After tag: git push origin vX.Y.Z
# Pushing the tag triggers .github/workflows/release.yml, which runs CI-equivalent
# tests (test/race/lint/vscode) before cross-build and publish.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
# shellcheck source=lib/common.sh
source "${ROOT}/scripts/lib/common.sh"
opentmd_trap_errors

usage() {
  sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'
}

read_version() { tr -d '[:space:]' < VERSION; }

bump_semver() {
  local cur="$1" kind="$2"
  local major minor patch pre
  cur="$(opentmd_strip_v "$cur")"
  pre=""
  if [[ "$cur" == *-* ]]; then
    pre="-${cur#*-}"
    cur="${cur%%-*}"
  fi
  IFS=. read -r major minor patch <<<"$cur"
  major=${major:-0}; minor=${minor:-0}; patch=${patch:-0}
  case "$kind" in
    major) major=$((major+1)); minor=0; patch=0; pre="" ;;
    minor) minor=$((minor+1)); patch=0; pre="" ;;
    patch) patch=$((patch+1)); pre="" ;;
    *) die "unknown bump kind: $kind (use patch|minor|major|X.Y.Z)" ;;
  esac
  printf '%s.%s.%s%s\n' "$major" "$minor" "$patch" "$pre"
}

write_version() {
  local v="$1"
  printf '%s\n' "$v" > VERSION
  ok "VERSION -> $v"
}

stamp_changelog() {
  local v="$1" today
  today="$(date -u +%Y-%m-%d)"
  if grep -qE "^## \[${v}\]" CHANGELOG.md; then
    note "CHANGELOG already has ## [${v}]"
    return 0
  fi
  if ! grep -qE '^## \[Unreleased\]' CHANGELOG.md; then
    die "CHANGELOG.md missing ## [Unreleased] section to promote"
  fi
  # Promote Unreleased header to versioned section and insert fresh Unreleased
  local tmp
  tmp="$(mktemp)"
  awk -v ver="$v" -v day="$today" '
    BEGIN { done=0 }
    /^## \[Unreleased\]/ && !done {
      print "## [Unreleased]"
      print ""
      print "## [" ver "] - " day
      done=1
      next
    }
    { print }
  ' CHANGELOG.md > "$tmp"
  mv "$tmp" CHANGELOG.md
  ok "CHANGELOG promoted Unreleased -> [${v}] - ${today}"
}

cmd="${1:-}"
case "$cmd" in
  ""|status)
    echo "VERSION=$(read_version)"
    echo "tag=v$(read_version)"
    echo "channel hint: stable (release) / beta (-beta*) / nightly (-nightly*)"
    ;;
  check)
    exec "$ROOT/scripts/check-version.sh"
    ;;
  bump)
    kind="${2:-}"
    [[ -n "$kind" ]] || die "usage: $0 bump patch|minor|major|X.Y.Z"
    cur="$(read_version)"
    if [[ "$kind" =~ ^[0-9]+\.[0-9]+\.[0-9]+ ]]; then
      next="$kind"
    else
      next="$(bump_semver "$cur" "$kind")"
    fi
    write_version "$next"
    stamp_changelog "$next"
    "$ROOT/scripts/check-version.sh"
    note "Next: review CHANGELOG, commit, then ./scripts/release.sh tag && git push origin v${next}"
    ;;
  tag)
    "$ROOT/scripts/check-version.sh"
    v="$(read_version)"
    tag="v${v}"
    have git || die "git required"
    if git rev-parse "$tag" >/dev/null 2>&1; then
      die "tag already exists: $tag"
    fi
    git tag -a "$tag" -m "OpenTMD ${tag}"
    ok "created annotated tag ${tag}"
    note "push with: git push origin ${tag}"
    note "GitHub Release CI will run test/race/lint/vscode before publishing"
    ;;
  -h|--help|help)
    usage
    ;;
  *)
    die "unknown command: $cmd (try --help)"
    ;;
esac
