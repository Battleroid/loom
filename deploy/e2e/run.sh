#!/usr/bin/env bash
# make e2e-isolated drives this. Everything arrives as environment variables:
#   E2E_PROJECT E2E_IMAGE E2E_SYNC_IMAGE PW_IMAGE E2E_ARGS (CACHE for npm ci is done by make)
#
# Order matters: the "main" Playwright project (every spec but persist) runs first,
# then sync is restarted, then the "persist" project checks that the board written by
# skeleton.spec.mjs survived. The two share the board URL through test/e2e/out/state.json
# (the e2e directory is a bind mount).
set -u
cd "$(dirname "$0")/../.."

: "${E2E_PROJECT:?}" "${E2E_IMAGE:?}" "${E2E_SYNC_IMAGE:?}" "${PW_IMAGE:?}"
rand() { head -c 36 /dev/urandom | base64 | tr -d '/+=\n' | head -c 40; }

export E2E_IMAGE E2E_SYNC_IMAGE
export E2E_UID="$(id -u)" E2E_GID="$(id -g)"
export E2E_SECRET_KEY="$(rand)$(rand)" E2E_SYNC_SECRET="$(rand)$(rand)"
ADMIN_PW="$(rand)" BOB_PW="$(rand)" CAROL_PW="$(rand)"

dc() { docker compose -p "$E2E_PROJECT" -f deploy/e2e/compose.yml "$@"; }
# The runner joins the edge network (to reach Caddy) and the internal one (Mailpit's API,
# which has no other way out). docker run takes one --network, so create, connect, start.
pw() {
  local cid rc
  cid=$(docker create --ipc=host -u "$E2E_UID:$E2E_GID" -e HOME=/tmp \
    -v "$PWD/test/e2e:/e2e" -w /e2e --network "${E2E_PROJECT}_edge" \
    -e BASE_URL=https://loom-e2e.test:8443 -e MAILPIT_URL=http://mailpit:8025 \
    -e E2E_ADMIN_USER=e2e-admin -e E2E_ADMIN_PASSWORD="$ADMIN_PW" \
    -e E2E_BOB_USER=e2e-bob -e E2E_BOB_PASSWORD="$BOB_PW" \
    -e E2E_CAROL_USER=e2e-carol -e E2E_CAROL_PASSWORD="$CAROL_PW" -e E2E_CAROL_OLD_PASSWORD="old-$CAROL_PW" \
    "$PW_IMAGE" npx playwright test "$@") || return 1
  docker network connect "${E2E_PROJECT}_internal" "$cid" && docker start -a "$cid"
  rc=$?
  docker rm -f "$cid" >/dev/null 2>&1
  return $rc
}
# The loom log is kept in test/e2e/out/loom.log (gitignored) for checks after the run,
# such as that request lines carry the browser's address, not Caddy's or "invalid IP".
# Its first line names Caddy's address, which request lines must not show.
cleanup() {
  mkdir -p test/e2e/out
  {
    echo "# caddy: $(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' "$(dc ps -q caddy)" 2>/dev/null)"
    dc logs --no-color loom
  } > test/e2e/out/loom.log 2>&1
  dc down -v >/dev/null 2>&1
}
trap cleanup EXIT

rm -rf test/e2e/out/state.json
dc up -d --wait || { dc logs --no-color | tail -60; exit 1; }

printf '%s\n' "$ADMIN_PW" | dc exec -T loom loom-server admin create-user \
  --username e2e-admin --email e2e-admin@e2e.invalid --admin --keep-password --password-stdin || exit 1
printf '%s\n' "$BOB_PW" | dc exec -T loom loom-server admin create-user \
  --username e2e-bob --email e2e-bob@e2e.invalid --keep-password --password-stdin || exit 1
# sec-auth.spec.mjs checks the recovery path: carol's password is reset by the CLI (to a temporary one).
printf '%s\n' "old-$CAROL_PW" | dc exec -T loom loom-server admin create-user --username e2e-carol --keep-password --password-stdin || exit 1
printf '%s\n' "$CAROL_PW" | dc exec -T loom loom-server admin reset-password --username e2e-carol --password-stdin || exit 1

# shellcheck disable=SC2086
pw --project=main ${E2E_ARGS:-}
rc=$?
if [ $rc -eq 0 ] && [ -z "${E2E_ARGS:-}" ]; then
  echo "e2e: restarting sync, then checking that the board persisted"
  dc restart sync && dc up -d --wait && pw --project=persist
  rc=$?
fi
[ $rc -eq 0 ] || dc logs --no-color --tail 40 loom sync
exit $rc
