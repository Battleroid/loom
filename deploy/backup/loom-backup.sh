#!/bin/sh
# Runs inside the helper container as root, with /data (loom's data, read) and /backup (the output
# directory) mounted. Env: NAME (loom-<UTC timestamp>), OWNER (uid:gid that should own the result).
#
# Root must never follow a path that someone else could have planted, so:
#  - everything is written into a directory made by mktemp -d (O_EXCL, random name, mode 0700), never
#    into a predictable name an unprivileged user could pre-create or symlink;
#  - sqlite runs as loom's uid and writes only into a private directory in the container's /tmp;
#  - /data/loom.db and /data/files must be real files: a symlink there is refused, not followed;
#  - tar is run without -h, so it stores symlinks as links and never follows them, and the tree is checked to hold only plain files;
#  - the result is 0700/0600 and moves into place under its final name last, so a crash leaves nothing
#    that looks like a backup.
set -eu
umask 077

die() { echo "backup: $*" >&2; exit 1; }

NAME=${NAME:-loom-$(date -u +%Y%m%dT%H%M%SZ)}
OWNER=${OWNER:-0:0}
case $NAME in loom-????????T??????Z) ;; *) die "bad backup name $NAME" ;; esac

[ -d /backup ] && [ ! -L /backup ] || die "/backup is not a directory"
[ -f /data/loom.db ] && [ ! -L /data/loom.db ] || die "/data/loom.db is not a regular file (is this the data directory?)"
if [ -L /data/files ]; then die "/data/files is a symlink"; fi
if [ -d /data/files ]; then
  odd=$(find /data/files ! -type f ! -type d | head -n 1)
  [ -z "$odd" ] || die "refusing to back up: $odd is not a regular file"
fi

work=$(mktemp -d /backup/.loom-partial.XXXXXX)
priv=$(mktemp -d /tmp/loom-backup.XXXXXX)
trap 'rm -rf "$work" "$priv"' EXIT
chown 10001:10001 "$priv"

# sqlite runs as the loom uid, so it never leaves a root-owned -shm or -wal file in the data directory.
su-exec 10001:10001 sqlite3 /data/loom.db ".timeout 10000" ".backup $priv/loom.db"
[ "$(su-exec 10001:10001 sqlite3 "$priv/loom.db" "PRAGMA integrity_check")" = ok ] || die "integrity check failed"
cat "$priv/loom.db" > "$work/loom.db"

# Order matters: the database first, then files/. Media is content-addressed and only ever added to, so
# files/ taken after the database holds everything the database mentions.
if [ -d /data/files ]; then tar -C /data -cf "$work/files.tar" files; fi

chown -R "$OWNER" "$work"
chmod 700 "$work"
chmod 600 "$work"/*
mv -T "$work" "/backup/$NAME"
trap 'rm -rf "$priv"' EXIT
echo "backup: /backup/$NAME"
