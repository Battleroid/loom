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
# runs sqlite as uid 10001 (loom's uid) and hands the finished backup to the invoking user.
set -euo pipefail

DATA=./deploy/data OUT=./backups KEEP=0
while getopts "d:o:k:h" o; do
  case $o in
    d) DATA=$OPTARG ;; o) OUT=$OPTARG ;; k) KEEP=$OPTARG ;;
    *) sed -n '2,11p' "$0"; exit 2 ;;
  esac
done

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
IMAGE=loom-backup:local
docker image inspect "$IMAGE" >/dev/null 2>&1 || docker build -q -t "$IMAGE" "$here/../deploy/backup" >/dev/null

# A path (./x, /x) is bind-mounted; anything else is a volume name.
case $DATA in
  /*|./*|../*|.)
    [ -d "$DATA" ] || { echo "backup: $DATA is not a directory" >&2; exit 1; }
    DATA="$(cd "$DATA" && pwd)" ;;
esac
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
name="loom-$(date -u +%Y%m%dT%H%M%SZ)"

# Order matters: the database first, then files/. Media is content-addressed and only ever added to, so
# files/ taken after the database holds everything the database mentions.
docker run --rm --network none -v "$DATA:/data" -v "$OUT:/backup" -e NAME="$name" -e OWNER="$(id -u):$(id -g)" "$IMAGE" sh -euc '
  [ -f /data/loom.db ] || { echo "backup: /data/loom.db not found (is this the data directory?)" >&2; exit 1; }
  p="/backup/$NAME.partial"
  mkdir "$p"; chmod 777 "$p"
  # sqlite runs as the loom uid, so it never leaves a root-owned -shm or -wal file in the data directory.
  su-exec 10001:10001 sqlite3 /data/loom.db ".timeout 10000" ".backup $p/loom.db"
  [ "$(su-exec 10001:10001 sqlite3 "$p/loom.db" "PRAGMA integrity_check")" = ok ] || { echo "backup: integrity check failed" >&2; exit 1; }
  if [ -d /data/files ]; then tar -C /data -cf "$p/files.tar" files; fi
  chown -R "$OWNER" "$p"; chmod 755 "$p"
  mv "$p" "/backup/$NAME"
'
echo "backup: $OUT/$name"

if [ "$KEEP" -gt 0 ]; then
  ls -1d "$OUT"/loom-????????T??????Z 2>/dev/null | sort -r | tail -n +"$((KEEP + 1))" | while read -r old; do
    docker run --rm --network none -v "$OUT:/backup" "$IMAGE" rm -rf "/backup/$(basename "$old")"
    echo "backup: removed $old"
  done
fi
