#!/usr/bin/env bash
# Vendor the Patchbay kit into internal/web/static/vendor/patchbay and write
# internal/web/static/vendor/VENDOR.md with the pin and one sha256 per file
# (checked by internal/web's TestVendoredPatchbayHashes).
#
#   make vendor-patchbay KIT=../patchbay-ui-kit REF=<commit>
#   scripts/vendor-patchbay.sh                    # with KIT and REF in the environment
#
# Files come from the commit with git archive, byte for byte. Runs on the
# host (bash, git, tar, sha256sum, find, sed); it reads nothing from the
# network. Component docs are not copied: read them in the kit clone
# (components/<Name>/README.md) at the pinned commit.
set -euo pipefail

KIT="${KIT:?KIT=<path to a patchbay-ui-kit clone>}"
REF="${REF:?REF=<kit commit>}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEST="$ROOT/internal/web/static/vendor/patchbay"
VENDOR="$ROOT/internal/web/static/vendor/VENDOR.md"
FILES=(patchbay.css patchbay.mjs pb-theme-boot.js tokens.json LICENSE fonts)

FULL="$(git -C "$KIT" rev-parse --verify "$REF^{commit}")"
SHORT="${FULL:0:7}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# 1. The kit files at the commit, byte for byte.
git -C "$KIT" archive "$FULL" "${FILES[@]}" | tar -x -C "$TMP"
rm -rf "$DEST" && mkdir -p "$DEST"
for f in "${FILES[@]}"; do cp -r "$TMP/$f" "$DEST/"; done

# 2. No personal names or hosts in what ships (the LICENSE keeps its copyright line).
#    The pattern (an ERE, e.g. name|handle|domain) lives in .vendor-scrub, which is
#    gitignored so the names themselves never reach the repo. Without it, step 2 is skipped.
scrub=""
[ -f .vendor-scrub ] && scrub=$(tr -d "
" < .vendor-scrub)
if [ -z "$scrub" ]; then
  echo "vendor-patchbay: no .vendor-scrub pattern; skipping the personal-name check" >&2
elif grep -rIilE --exclude=LICENSE "$scrub" "$DEST" >/dev/null; then
  echo "vendor-patchbay: a personal name or host is in:" >&2
  grep -rIilE --exclude=LICENSE "$scrub" "$DEST" >&2
  exit 1
fi

# 3. VENDOR.md, written whole.
{
  echo "# Vendored browser files"
  echo
  echo "| Path | Package | Version | Source | Integrity |"
  echo "|---|---|---|---|---|"
  echo "| \`patchbay/\` | Patchbay design kit: \`patchbay.css\`, \`patchbay.mjs\` (ES module; \`pbInit\` and the kit behaviours, imported by \`js/app.js\`), \`pb-theme-boot.js\` (blocking theme boot in \`<head>\`), \`tokens.json\`, \`fonts/\` (SIL OFL 1.1, \`fonts/OFL.txt\`), \`LICENSE\` (MIT). Icons are data URIs inside the CSS. | \`main\`, commit \`$FULL\` | https://github.com/Battleroid/patchbay-ui-kit | per file below, checked by \`TestVendoredPatchbayHashes\` |"
  echo
  echo "## Patchbay files"
  echo
  echo "Copied byte for byte from the commit above (\`git archive $SHORT ${FILES[*]}\`). Update a file and its line here together, or rerun \`scripts/vendor-patchbay.sh\`."
  echo
  echo "| File | sha256 |"
  echo "|---|---|"
  ( cd "$DEST/.." && for f in "${FILES[@]}"; do find "patchbay/$f" -type f | LC_ALL=C sort; done | while read -r p; do
      printf '| `%s` | `%s` |\n' "$p" "$(sha256sum "$p" | cut -d' ' -f1)"; done )
} > "$TMP/VENDOR.md"
mv "$TMP/VENDOR.md" "$VENDOR"
echo "Vendored patchbay $SHORT ($(find "$DEST" -type f | wc -l) files)."
