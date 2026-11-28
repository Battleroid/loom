#!/usr/bin/env bash
# Online backup of a loom data directory: a consistent copy of loom.db (SQLite's .backup, safe while
# the server runs) plus files/ (media and link-preview assets). docs/backups.md has the details.
#
#   scripts/backup.sh [-d DATA] [-o OUT] [-k KEEP]
#     -d  data directory or docker volume name (default ./deploy/data, compose.yml's DATA_PATH)
#     -o  where backups go (default ./backups); one loom-<UTC timestamp>/ folder per run
#     -k  keep only the newest KEEP backups (default: keep all)
#
# The sqlite3 CLI comes from a small helper image, built once from deploy/backup/Dockerfile. The container
# runs sqlite as uid 10001 (loom's uid) and hands the finished backup to the invoking user. Backups are
# 0700/0600 and written through a mktemp directory (deploy/backup/loom-backup.sh has the details).
set -euo pipefail
umask 077

DATA=./deploy/data OUT=./backups KEEP=0
while getopts "d:o:k:h" o; do
  case $o in
    d) DATA=$OPTARG ;; o) OUT=$OPTARG ;; k) KEEP=$OPTARG ;;
    *) sed -n '2,11p' "$0"; exit 2 ;;
  esac
done

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
IMAGE=loom-backup:v2
docker image inspect "$IMAGE" >/dev/null 2>&1 || docker build -q -t "$IMAGE" "$here/../deploy/backup" >/dev/null

# A path (./x, /x) is bind-mounted; anything else is a volume name.
case $DATA in
  /*|./*|../*|.)
    [ -d "$DATA" ] || { echo "backup: $DATA is not a directory" >&2; exit 1; }
    DATA="$(cd "$DATA" && pwd)" ;;
esac
[ -d "$OUT" ] || mkdir -p -m 700 "$OUT"
OUT="$(cd "$OUT" && pwd)"
name="loom-$(date -u +%Y%m%dT%H%M%SZ)"

docker run --rm --network none -v "$DATA:/data" -v "$OUT:/backup" -e NAME="$name" -e OWNER="$(id -u):$(id -g)" "$IMAGE" loom-backup
echo "backup: $OUT/$name"

if [ "$KEEP" -gt 0 ]; then
  ls -1d "$OUT"/loom-????????T??????Z 2>/dev/null | sort -r | tail -n +"$((KEEP + 1))" | while read -r old; do
    docker run --rm --network none -v "$OUT:/backup" "$IMAGE" rm -rf "/backup/$(basename "$old")"
    echo "backup: removed $old"
  done
fi
