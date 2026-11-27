#!/usr/bin/env bash
# Regenerates docs/assets/banner-{light,dark}.png from a throwaway e2e stack.
# Needs docker; builds the two images with `make image`. Run from anywhere:
#   bash scripts/banner/run.sh
set -eu
cd "$(dirname "$0")/../.."

PW_IMAGE="${PW_IMAGE:-mcr.microsoft.com/playwright:v1.65.1-noble}"
NODE_IMAGE="${NODE_IMAGE:-node:24.22.3-alpine3.24}"
export E2E_PROJECT=loom-banner
export E2E_IMAGE=loom:banner E2E_SYNC_IMAGE=loom-sync:banner
E2E_UID="$(id -u)"; E2E_GID="$(id -g)"; export E2E_UID E2E_GID
rand() { head -c 36 /dev/urandom | base64 | tr -d '/+=\n' | head -c 40; }
E2E_SECRET_KEY="$(rand)$(rand)"; E2E_SYNC_SECRET="$(rand)$(rand)"; export E2E_SECRET_KEY E2E_SYNC_SECRET
PW="$(rand)"

make image IMAGE="$E2E_IMAGE" SYNC_IMAGE="$E2E_SYNC_IMAGE"
[ -d test/e2e/node_modules ] || docker run --rm -u "$E2E_UID:$E2E_GID" -e HOME=/tmp -e npm_config_cache=/tmp/npm \
  -v "$PWD:/src" -w /src/test/e2e "$NODE_IMAGE" npm ci --no-audit --no-fund --ignore-scripts

dc() { docker compose -p "$E2E_PROJECT" -f deploy/e2e/compose.yml "$@"; }
trap 'dc down -v >/dev/null 2>&1' EXIT
dc up -d --wait

for u in banner Sam Ines; do
  printf '%s\n' "$PW" | dc exec -T loom loom-server admin create-user \
    --username "$u" --email "$u@banner.invalid" --admin --keep-password --password-stdin
done

mkdir -p docs/assets
docker run --rm --ipc=host -u "$E2E_UID:$E2E_GID" -e HOME=/tmp \
  -v "$PWD/test/e2e:/e2e" -v "$PWD/scripts/banner:/e2e/banner:ro" -v "$PWD/docs/assets:/out" \
  -w /e2e --network "${E2E_PROJECT}_edge" \
  -e BASE_URL=https://loom-e2e.test:8443 -e BANNER_PASSWORD="$PW" -e BANNER_OUT=/out \
  "$PW_IMAGE" npx playwright test -c banner/playwright.config.mjs
ls -l docs/assets/banner-*.png
