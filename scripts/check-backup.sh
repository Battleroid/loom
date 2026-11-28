#!/usr/bin/env bash
# Regression checks for scripts/backup.sh (O4): the output must be private (0700 dir, 0600 files, owned by
# the invoking user), and root inside the helper container must not follow a symlink or reuse a directory
# that an unprivileged local user planted in the output path or in /data.
#   scripts/check-backup.sh
set -uo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bk="${BACKUP_SCRIPT:-$root/scripts/backup.sh}"
IMAGE=loom-backup:v2
docker image inspect "$IMAGE" >/dev/null 2>&1 || docker build -q -t "$IMAGE" "$root/deploy/backup" >/dev/null
d="$(mktemp -d)"
fail=0
bad() { echo "FAIL $*"; fail=1; }
ok() { echo "ok   $*"; }
# Files in data/ belong to uid 10001, like a real deployment; clean up through a container.
cleanup() { docker run --rm --network none -v "$d:/d" "$IMAGE" rm -rf /d/data /d/out /d/out2 /d/out3 /d/data2 /d/data3 >/dev/null 2>&1; rm -rf "$d"; }
trap cleanup EXIT
mkdata() { # $1 = dir
  mkdir -p "$1/files/media"; echo x > "$1/files/media/blob"
  docker run --rm --network none -v "$1:/data" "$IMAGE" sh -c 'chown -R 10001:10001 /data && su-exec 10001:10001 sqlite3 /data/loom.db "create table t(x); insert into t values(1);" && chown -R 10001:10001 /data'
}
mode() { stat -c %a "$1"; }
me="$(id -u)"

# 1. A normal run: private result, owned by the caller, database valid.
mkdata "$d/data"
bash "$bk" -d "$d/data" -o "$d/out" >/dev/null || bad "normal backup failed"
b="$(ls -d "$d"/out/loom-????????T??????Z 2>/dev/null | head -1)"
[ -n "$b" ] || bad "no backup produced"
[ "$(mode "$b")" = 700 ] && ok "backup dir is 0700" || bad "backup dir mode $(mode "$b")"
[ "$(mode "$b/loom.db")" = 600 ] && [ "$(mode "$b/files.tar")" = 600 ] && ok "files are 0600" || bad "file modes $(mode "$b/loom.db") $(mode "$b/files.tar")"
[ "$(stat -c %u "$b" "$b/loom.db" "$b/files.tar" | sort -u)" = "$me" ] && ok "owned by invoking user" || bad "wrong owner"
[ "$(mode "$d/out")" = 700 ] && ok "fresh output dir is 0700" || bad "output dir mode $(mode "$d/out")"
[ "$(docker run --rm --network none -v "$b:/b:ro" "$IMAGE" sqlite3 /b/loom.db 'select x from t')" = 1 ] && ok "database restores" || bad "database does not open"

# 2. A symlink planted in the output path while the backup runs must not redirect root's writes.
before="$(sha256sum "$d/data/loom.db" | cut -d' ' -f1)"
mkdir -p "$d/out2"; chmod 777 "$d/out2"
# ...and an attacker polling the output path, planting a symlink in any partial directory it can write to.
( for _ in $(seq 1 1500); do
    for p in "$d"/out2/*partial* "$d"/out2/.loom-partial.*; do
      [ -d "$p" ] && { ln -s /data/loom.db "$p/files.tar"; ln -s /data/loom.db "$p/loom.db"; } 2>/dev/null
    done
    sleep 0.005
  done ) &
planter=$!
bash "$bk" -d "$d/data" -o "$d/out2" >/dev/null 2>&1
kill "$planter" 2>/dev/null; wait "$planter" 2>/dev/null
after="$(sha256sum "$d/data/loom.db" | cut -d' ' -f1)"
[ "$before" = "$after" ] && ok "planted symlinks did not touch /data/loom.db" || bad "loom.db changed through a planted symlink"
[ "$(stat -c %u "$d/data/loom.db")" = 10001 ] && ok "loom.db ownership untouched" || bad "loom.db ownership changed"

# 3. A symlink inside the data is refused, not followed or archived.
mkdata "$d/data2"; docker run --rm --network none -v "$d/data2:/data" "$IMAGE" ln -s /etc/passwd /data/files/media/evil
if bash "$bk" -d "$d/data2" -o "$d/out3" >/dev/null 2>&1; then bad "symlink in files/ was accepted"; else ok "symlink in files/ refused"; fi
[ -z "$(ls -A "$d/out3" 2>/dev/null)" ] && ok "refusal leaves nothing behind" || bad "leftovers: $(ls -A "$d/out3")"
mkdata "$d/data3"; docker run --rm --network none -v "$d/data3:/data" "$IMAGE" sh -c "rm /data/loom.db; ln -s /etc/passwd /data/loom.db"
if bash "$bk" -d "$d/data3" -o "$d/out3" >/dev/null 2>&1; then bad "symlinked loom.db was accepted"; else ok "symlinked loom.db refused"; fi
exit $fail
