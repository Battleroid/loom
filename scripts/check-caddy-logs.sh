#!/usr/bin/env bash
# Runs the real Caddy image with each shipped Caddyfile (prod, e2e, demo), sends requests that carry
# canary secrets (share token, socket ticket, setup token, OIDC code/state, login next, Referer), with
# the upstreams absent so the proxy also writes 502 error-log lines, then fails if any canary survives
# in the container's logs. Part of the A4/O3 fix: Caddy must not log secrets.
#   scripts/check-caddy-logs.sh
set -uo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
image="$(sed -n 's/^ *image: *\(caddy:[^ ]*\).*/\1/p' "$root/deploy/compose.yml" | head -1)"
[ -n "$image" ] || { echo "check-caddy-logs: no caddy image pin in deploy/compose.yml" >&2; exit 2; }
name="loom-caddy-logcheck-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1' EXIT

paths=(
  "/s/CANARYSHARETOKEN"
  "/s/CANARYSHARETOKEN/media/x?t=CANARYMEDIA"
  "/ws/abcdefgh?t=CANARYTICKET"
  "/login?next=/s/CANARYNEXT"
  "/login?next=%2Fs%2FCANARYENCODED"
  "/setup?token=CANARYSETUP"
  "/auth/oidc/callback?code=CANARYCODE&state=CANARYSTATE"
  "/api/x?a=1&t=CANARYTICKET2&b=2"
)
fail=0
# name | Caddyfile dir | scheme+host:port | extra env
cases=(
  "prod|deploy/caddy|http://127.0.0.1:80|LOOM_DOMAIN=http://:80"
  "e2e|deploy/e2e/caddy|https://loom-e2e.test:8443|X=1"
  "demo|deploy/demo/caddy|https://demo.test:8443|DEMO_NAME=demo.test"
)
for c in "${cases[@]}"; do
  IFS='|' read -r label dir base envkv <<<"$c"
  docker rm -f "$name" >/dev/null 2>&1
  docker run -d --name "$name" --network none --add-host loom-e2e.test:127.0.0.1 --add-host demo.test:127.0.0.1 \
    -e "$envkv" -e CADDY_TLS= -v "$root/$dir:/etc/caddy:ro" "$image" >/dev/null || { echo "FAIL $label: container did not start"; fail=1; continue; }
  sleep 4
  for p in "${paths[@]}"; do
    docker exec "$name" wget -q -T 5 --no-check-certificate --header 'Referer: https://x.test/s/CANARYREFERER?t=CANARYREFQ' \
      -O /dev/null "$base$p" >/dev/null 2>&1
  done
  sleep 1
  logs="$(docker logs "$name" 2>&1)"
  leaked="$(grep -o 'CANARY[A-Z0-9]*' <<<"$logs" | sort -u | tr '\n' ' ')"
  nlines="$(grep -c 'REDACTED' <<<"$logs")"
  nerr="$(grep -c '"level":"error"' <<<"$logs")"
  if [ -n "$leaked" ]; then echo "FAIL $label: leaked: $leaked"; fail=1
  elif [ "$nlines" -lt 1 ] || [ "$nerr" -lt 1 ]; then echo "FAIL $label: vacuous run ($nlines redacted lines, $nerr error lines); is the proxy answering?"; echo "$logs" | tail -5 | cut -c1-300; fail=1
  else echo "ok   $label: no canary in logs ($nlines redacted lines, $nerr error-level lines)"; fi
done
exit $fail
