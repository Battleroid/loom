#!/usr/bin/env bash
# Vendor the Patchbay kit: its browser files into internal/web/static/vendor/patchbay and its
# docs for building UI (COMPONENT-GUIDE.md and every components/<Name>/README.md) into
# docs/dev/patchbay. Writes internal/web/static/vendor/VENDOR.md with the pin and one sha256 per
# file (checked by internal/web's TestVendoredPatchbayHashes and TestVendoredPatchbayDocs).
#
#   make vendor-patchbay KIT=../patchbay-ui-kit REF=<commit>
#   scripts/vendor-patchbay.sh                    # with KIT and REF in the environment
#
# Files come from the commit with git archive. The browser files are byte for byte; the docs have
# personal names replaced (step 3). Runs on the host (bash, git, tar, GNU sed, sha256sum, find);
# it reads nothing from the network. Each components/<Name>/example.html stays in the kit clone:
# each one inlines the whole kit.
set -euo pipefail

KIT="${KIT:?KIT=<path to a patchbay-ui-kit clone>}"
REF="${REF:?REF=<kit commit>}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEST="$ROOT/internal/web/static/vendor/patchbay"
DOCS="$ROOT/docs/dev/patchbay"
VENDOR="$ROOT/internal/web/static/vendor/VENDOR.md"
FILES=(patchbay.css patchbay.mjs pb-theme-boot.js tokens.json LICENSE fonts)

FULL="$(git -C "$KIT" rev-parse --verify "$REF^{commit}")"
SHORT="${FULL:0:7}"
mapfile -t DOCFILES < <(echo COMPONENT-GUIDE.md; git -C "$KIT" ls-tree -r --name-only "$FULL" -- components | grep -E '^components/[^/]+/README\.md$' | LC_ALL=C sort)
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# 1. The kit files and docs at the commit.
git -C "$KIT" archive "$FULL" "${FILES[@]}" "${DOCFILES[@]}" | tar -x -C "$TMP"

# 2. The browser files, byte for byte.
rm -rf "$DEST" && mkdir -p "$DEST"
for f in "${FILES[@]}"; do cp -r "$TMP/$f" "$DEST/"; done

# 3. The docs, with every match of the personal-name pattern replaced by a neutral name.
rm -rf "$DOCS" && mkdir -p "$DOCS"
for f in "${DOCFILES[@]}"; do mkdir -p "$DOCS/$(dirname "$f")"; cp "$TMP/$f" "$DOCS/$f"; done

# 4. No personal names or hosts in what ships (the LICENSE keeps its copyright line).
#    The pattern (an ERE, e.g. name|handle|domain) lives in .vendor-scrub, which is gitignored
#    so the names themselves never reach the repo. The docs are rewritten with it, so it is required.
scrub=""
[ -f "$ROOT/.vendor-scrub" ] && scrub=$(head -n 1 "$ROOT/.vendor-scrub")
if [ -z "$scrub" ]; then
  echo "vendor-patchbay: no .vendor-scrub pattern (an ERE of personal names and hosts, on its first line); copy it from the main checkout" >&2
  exit 1
fi
grep -rIlE -i "$scrub" "$DOCS" | while read -r f; do sed -E -i "s"$'\001'"($scrub)"$'\001'"riley"$'\001'"gI" "$f"; done
if grep -rIilE --exclude=LICENSE "$scrub" "$DEST" "$DOCS" >/dev/null; then
  echo "vendor-patchbay: a personal name or host is in:" >&2
  grep -rIilE --exclude=LICENSE "$scrub" "$DEST" "$DOCS" >&2
  exit 1
fi

# 5. VENDOR.md, written whole.
{
  echo "# Vendored browser files"
  echo
  echo "| Path | Package | Version | Source | Integrity |"
  echo "|---|---|---|---|---|"
  echo "| \`patchbay/\` | Patchbay design kit: \`patchbay.css\`, \`patchbay.mjs\` (ES module; \`pbInit\` and the kit behaviours, imported by \`js/app.js\`), \`pb-theme-boot.js\` (blocking theme boot in \`<head>\`), \`tokens.json\`, \`fonts/\` (SIL OFL 1.1, \`fonts/OFL.txt\`), \`LICENSE\` (MIT). Icons are data URIs inside the CSS. Its docs for UI work are in \`docs/dev/patchbay\`. | \`main\`, commit \`$FULL\` | https://github.com/Battleroid/patchbay-ui-kit | per file below, checked by \`TestVendoredPatchbayHashes\` and \`TestVendoredPatchbayDocs\` |"
  echo
  echo "## Patchbay files"
  echo
  echo "Copied byte for byte from the commit above (\`git archive $SHORT ${FILES[*]}\`). Update a file and its line here together, or rerun \`scripts/vendor-patchbay.sh\`."
  echo
  echo "| File | sha256 |"
  echo "|---|---|"
  ( cd "$DEST/.." && for f in "${FILES[@]}"; do find "patchbay/$f" -type f | LC_ALL=C sort; done | while read -r p; do
      printf '| `%s` | `%s` |\n' "$p" "$(sha256sum "$p" | cut -d' ' -f1)"; done )
  echo
  echo "## Patchbay docs"
  echo
  echo "\`COMPONENT-GUIDE.md\` and every \`components/<Name>/README.md\` from the same commit, in \`docs/dev/patchbay\` (paths below are from the repo root). Personal names are replaced, so the hashes are of the files as vendored, not the kit's bytes. Rerun \`scripts/vendor-patchbay.sh\` rather than editing them."
  echo
  echo "| File | sha256 |"
  echo "|---|---|"
  ( cd "$ROOT" && find docs/dev/patchbay -type f | LC_ALL=C sort | while read -r p; do
      printf '| `%s` | `%s` |\n' "$p" "$(sha256sum "$p" | cut -d' ' -f1)"; done )
} > "$TMP/VENDOR.md"
mv "$TMP/VENDOR.md" "$VENDOR"
echo "Vendored patchbay $SHORT ($(find "$DEST" -type f | wc -l) files, $(find "$DOCS" -type f | wc -l) docs)."
