#!/usr/bin/env bash
# Fail if real test assets exist outside tests/ (symlinks are OK).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

violations=()

while IFS= read -r -d '' path; do
  rel="${path#./}"
  case "$rel" in
    tests/*|.git/*|*/node_modules/*|vendor/*|docs/atomcode/*) continue ;;
  esac
  if [[ -L $path ]]; then
    continue
  fi
  if [[ -f $path ]]; then
    base="$(basename "$path")"
    case "$base" in
      *_test.go|*.golden|*.snap|export_test.go|*.test.ts|*.test.js|*.spec.ts|*.spec.js)
        violations+=("$rel")
        ;;
      test_*.go)
        violations+=("$rel")
        ;;
    esac
  elif [[ -d $path ]]; then
    base="$(basename "$path")"
    case "$base" in
      testdata|__tests__|fixtures)
        # only flag if it contains something (empty dir is still a layout smell)
        violations+=("$rel/")
        ;;
    esac
  fi
done < <(find . \( -type f -o -type d \) ! -type l -print0 2>/dev/null)

if ((${#violations[@]} > 0)); then
  echo "error: test assets must live under tests/ (package dirs may only keep relative symlinks):" >&2
  printf '  %s\n' "${violations[@]}" >&2
  echo "see tests/README.md and .cursor/rules/test-location.mdc" >&2
  exit 1
fi

echo "OK: no real test assets outside tests/"
