#!/usr/bin/env bash
# Fail if a relative markdown link in README / OPENTMD.md / docs/ points at a
# missing file, or if a doc exists on disk but is not registered in
# docs/site/nav.json (so the published site silently hides it).
#
# Anchors (#section) are not validated: GitHub and the docs site slugify
# headings differently, so checking them here would produce false positives.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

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
  printf '%s\n' README.md OPENTMD.md
  find docs -name '*.md' -not -path 'docs/site/dist/*' -not -path '*/node_modules/*' | sort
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
  printf '%s\n' README.md OPENTMD.md
  find docs -name '*.md' -not -path 'docs/site/dist/*' -not -path 'docs/atomcode/*' -not -path '*/node_modules/*' | sort
)

if ((${#undef[@]} > 0)); then
  echo "error: undefined reference-style links in documentation:" >&2
  printf '  %s\n' "${undef[@]}" >&2
  exit 1
fi

# 2) every user-facing architecture/development/user-guide doc should be in the site nav
if [[ -f docs/site/nav.json ]]; then
  unregistered=()
  while IFS= read -r doc; do
    rel="${doc#docs/}"
    if ! grep -qF "\"src\": \"$rel\"" docs/site/nav.json; then
      unregistered+=("$rel")
    fi
  done < <(find docs/user-guide docs/architecture docs/development -name '*.md' | sort)

  if ((${#unregistered[@]} > 0)); then
    echo "error: docs missing from docs/site/nav.json (site would hide them):" >&2
    printf '  %s\n' "${unregistered[@]}" >&2
    exit 1
  fi
fi

echo "OK: documentation links resolve and site nav is complete"
