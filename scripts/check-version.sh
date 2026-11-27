#!/usr/bin/env bash
# Enterprise version gate: VERSION ↔ CHANGELOG ↔ (optional) git tag consistency.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

# shellcheck source=lib/common.sh
source "${ROOT}/scripts/lib/common.sh"

ver_file="$(tr -d '[:space:]' < VERSION)"
[[ -n "$ver_file" ]] || die "VERSION is empty"
[[ "$ver_file" != v* ]] || die "VERSION must not include leading v (got $ver_file)"

# SemVer core: MAJOR.MINOR.PATCH with optional -prerelease
if ! [[ "$ver_file" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
  die "VERSION is not SemVer: $ver_file"
fi

# CHANGELOG must mention this version or keep an Unreleased section
if ! grep -qE "^## \[${ver_file}\]" CHANGELOG.md && ! grep -qE '^## \[Unreleased\]' CHANGELOG.md; then
  die "CHANGELOG.md missing ## [${ver_file}] and ## [Unreleased]"
fi

# Hardcoded product versions banned in former hotspots (must use internal/version).
for f in internal/tui/theme.go internal/daemon/server.go; do
  if grep -nE 'const[[:space:]]+appVersion|const[[:space:]]+Version[[:space:]]*=[[:space:]]*"[0-9]' "$f" >/dev/null 2>&1; then
    die "hardcoded product version still present in $f (use internal/version)"
  fi
done

# When releasing (CI tag push), VERSION must match tag
if [[ -n "${GITHUB_REF_NAME:-}" && "${GITHUB_REF_TYPE:-}" == "tag" ]]; then
  tag="${GITHUB_REF_NAME#v}"
  [[ "$tag" == "$ver_file" ]] || die "tag ${GITHUB_REF_NAME} != VERSION ${ver_file}"
fi

ok "version gate passed (VERSION=${ver_file})"
