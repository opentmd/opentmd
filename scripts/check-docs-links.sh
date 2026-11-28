#!/usr/bin/env bash
# Fail if a relative markdown link in this repo's own docs points at a missing
# file. The public docs (user-guide / architecture / development / site) live
# in the separate opentmd-docs repo and are checked there.
#
# Anchors (#section) are not validated: GitHub and the docs site slugify
# headings differently, so checking them here would produce false positives.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

TOP_LEVEL=(README.md OPENTMD.md CONTRIBUTING.md SUPPORT.md SECURITY.md CHANGELOG.md)

missing=()

# 1) relative link targets must exist
while IFS= read -r file; do
  [[ -f $file ]] || continue
  dir="$(dirname "$file")"
  # Extract ](target) pairs; ignore absolute URLs and pure anchors.
  while IFS= read -r target; do
    [[ -z $target ]] && continue
    case "$target" in
      http://*|https://*|mailto:*|'#'*) continue ;;
    esac
    path="${target%%#*}"
    path="${path%%\?*}"
    [[ -z $path ]] && continue
    decoded="${path//%20/ }"
    if [[ ! -e "$dir/$path" && ! -e "$dir/$decoded" ]]; then
      missing+=("$file → $target")
    fi
  done < <(
    grep -oE '\]\([^)[:space:]]+\)' "$file" 2>/dev/null \
      | sed -e 's/^](//' -e 's/)$//' || true
  )
done < <(
  printf '%s\n' "${TOP_LEVEL[@]}"
  find docs -name '*.md' | sort
)

if ((${#missing[@]} > 0)); then
  echo "error: broken relative links in documentation:" >&2
  printf '  %s\n' "${missing[@]}" >&2
  exit 1
fi

# 1b) reference-style links ][id] must have a matching [id]: definition
undef=()
while IFS= read -r file; do
  [[ -f $file ]] || continue
  while IFS= read -r id; do
    [[ -z $id ]] && continue
    if ! grep -qiE "^\[${id//\//\\/}\]:[[:space:]]*[^[:space:]]+" "$file"; then
      undef+=("$file → [$id]")
    fi
  done < <(grep -oE '\]\[[^]]+\]' "$file" 2>/dev/null | sed -e 's/^]\[//' -e 's/]$//' || true)
done < <(
  printf '%s\n' "${TOP_LEVEL[@]}"
  find docs -name '*.md' -not -path 'docs/atomcode/*' | sort
)

if ((${#undef[@]} > 0)); then
  echo "error: undefined reference-style links in documentation:" >&2
  printf '  %s\n' "${undef[@]}" >&2
  exit 1
fi

echo "OK: internal documentation links resolve (public docs: opentmd-docs repo)"
