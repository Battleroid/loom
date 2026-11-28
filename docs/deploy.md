# Deploying loom on a homelab

This is the whole path from an empty server to a running loom. The stack is three containers from `deploy/compose.yml`: **loom** (the Go server), **sync** (the live-editing sidecar) and **caddy** (TLS and routing). Only Caddy publishes ports.

## Prerequisites

- A Linux host with Docker Engine 24 or newer and the Compose v2 plugin (`docker compose version`).
- A DNS name for loom, such as `loom.example.com`, pointing at the host. Create the record before the first start.
- Ports 80 and 443 (TCP) and 443 (UDP, for HTTP/3) reachable, if Caddy will get a Let's Encrypt certificate. Port 80 must be open for the HTTP challenge.
- `openssl`, to make secrets.

## Resource needs

loom is small. A few people on a few boards fit comfortably in:

| | Typical | Notes |
|---|---|---|
| RAM | 256 to 512 MB in total | sync keeps open boards in memory; loom and Caddy idle at tens of MB. |
| CPU | One core is plenty | Image and video thumbnails are the busiest moments. |
| Disk | Database in MBs, plus your media | `loom.db` is small. Uploads (`files/media`) and re-hosted link previews (`files/unfurl`) grow with use; see `LOOM_MAX_UPLOAD` and `LOOM_MAX_BOARD_BYTES` in [configuration](configuration.md). |

## 1. Get the files

You only need the `deploy/` folder. Clone the repo and work in it, or copy that folder to the host:

```sh
git clone https://github.com/Battleroid/loom.git
cd loom/deploy
```

## 2. Configure

```sh
cp .env.example .env
chmod 600 .env
```

Edit `.env`. The settings you must set:

| Variable | Value |
|---|---|
| `LOOM_DOMAIN` | the host name, `loom.example.com` |
| `LOOM_PUBLIC_URL` | `https://loom.example.com` (no trailing slash; it must match `LOOM_DOMAIN`) |
| `LOOM_SECRET_KEY` | a secret, below |
| `LOOM_SYNC_SECRET` | a second secret, below |

`LOOM_PUBLIC_URL` is the origin people type. loom builds its cookies, its Content-Security-Policy and its share links from it, and the sync service refuses sockets from any other origin. If you change it, change it everywhere and restart.

Every other variable is in [configuration](configuration.md).

### Secrets

Both secrets need at least 32 bytes:

```sh
openssl rand -base64 48     # run twice: one for each secret
```

`LOOM_SECRET_KEY` seals sign-in state and small values. `LOOM_SYNC_SECRET` is shared by loom and sync, and the socket tickets and internal bearer keys are derived from it. Changing it does not log anyone out, but sockets already open reconnect.

**Keeping secrets out of `.env`.** `deploy/compose.secrets.yml` reads the two secrets from files through the `*_FILE` variables instead:

```sh
mkdir -p secrets && chmod 700 secrets
openssl rand -base64 48 > secrets/secret_key
openssl rand -base64 48 > secrets/sync_secret
chmod 644 secrets/*           # uid 10001 reads them through the bind mount
docker compose -f compose.yml -f compose.secrets.yml up -d
```

Leave `LOOM_SECRET_KEY` and `LOOM_SYNC_SECRET` empty in `.env` when you do this. The OIDC client secret and `LOOM_META_TOKEN` also take `_FILE` variants; mount them with your own override. Docker Compose 2.24 or newer is needed for the override's `!reset`.

### Data location

By default state lives in `deploy/data/` (`DATA_PATH`), owned by uid 10001:

```sh
mkdir -p data && sudo chown 10001:10001 data
```

It holds `loom.db` (SQLite) and `files/`. Caddy's certificates go in `deploy/caddy-data/`. Back both up as described in [backups](backups.md).

## 3. TLS with Caddy

With a public DNS name, nothing more is needed. On first start Caddy asks Let's Encrypt for a certificate for `LOOM_DOMAIN`, renews it, and redirects HTTP to HTTPS. To get expiry notices, uncomment `email` in `deploy/caddy/Caddyfile`.

For a host that is not reachable from the internet (a LAN-only name), set this in `.env` and Caddy signs with its own CA:

```sh
CADDY_TLS=tls internal
```

Browsers will not trust that CA until you install its root certificate (`caddy-data/caddy/pki/authorities/local/root.crt`) on each device.

For a wildcard or DNS-challenge certificate, edit the Caddyfile; `{$CADDY_TLS}` is a plain line inside the site block, so `tls { dns … }` works if you build Caddy with your DNS provider's module.

## 4. Start

```sh
docker compose up -d
docker compose ps          # all three should become "healthy"
```

The images are pulled from `ghcr.io/battleroid/loom`, `ghcr.io/battleroid/loom-sync` and `caddy`. If you cannot pull them (or are running a fork), build from the checkout instead:

```sh
docker compose -f compose.yml -f compose.build.yml up -d --build
```

### First admin

While there are no accounts, loom logs a one-time setup link at startup:

```sh
docker compose logs loom | grep -i "first-run setup"
```

Open the `https://…/setup?token=…` URL to create the first admin. The link works until any account exists and changes at every restart. Or use the CLI, which works at any time:

```sh
printf '%s\n' 'a long password' | docker compose exec -T loom \
  loom-server admin create-user --username riley --email riley@example.com --admin --keep-password --password-stdin
```

Passwords are at least 10 characters. Without `--keep-password` the account must choose a new password at its first sign-in. With `LOOM_PASSWORD_LOGIN=false` there is no setup page; see [Gitea SSO](gitea-sso.md).

## Behind another reverse proxy

If a proxy you already run (nginx, Traefik, an edge router, a Cloudflare tunnel) owns ports 80 and 443, you have two choices.

**A. Keep Caddy behind it (least change).** Let Caddy serve plain HTTP on a private port, and have your proxy terminate TLS and forward everything, websockets included, to it.

1. In `.env` set the site address to plain HTTP, while `LOOM_PUBLIC_URL` stays the public https name:

   ```sh
   LOOM_DOMAIN=:80
   LOOM_PUBLIC_URL=https://loom.example.com
   ```

2. Replace Caddy's published ports with one that only your proxy can reach. In `compose.override.yml` next to `compose.yml`:

   ```yaml
   services:
     caddy:
       ports: !override
         - "127.0.0.1:8088:80"
   ```

   (`!override` needs Compose 2.24 or newer. Without it, edit `ports:` in `compose.yml`.)

3. Point your proxy at `http://127.0.0.1:8088` (or the host's LAN address), pass the `Host` header through, and forward websockets (the Upgrade headers). The board socket is `/ws/<board id>`.

4. Trust the proxy chain, so loom sees real client addresses in logs and rate limits. `LOOM_TRUSTED_PROXIES` lists the addresses whose `X-Forwarded-For` is believed. Caddy's network is already there (`172.31.251.0/24`); add your proxy's address, comma separated:

   ```sh
   LOOM_TRUSTED_PROXIES=172.31.251.0/24,192.168.1.5
   ```

   Caddy only passes your proxy's `X-Forwarded-For` on if it trusts it too. Add to the Caddyfile's global block:

   ```
   {
       servers {
           trusted_proxies static 192.168.1.5
       }
   }
   ```

   Use the proxy's real address as the host sees it. If you skip this, everything still works; every visitor just looks like your proxy.

**B. Drop Caddy.** Run loom and sync without the `caddy` service, publish `loom:8080` and `sync:1234` to your proxy yourself, and route `/ws/*` to sync and everything else to loom. Never route `8081` or `1235`; they are internal APIs. Then set `LOOM_TRUSTED_PROXIES` to your proxy's address. You are responsible for the long socket timeouts (below).

Whichever you pick, the proxy must:

- forward websockets on `/ws/*` with `Upgrade` and `Connection`;
- keep them open for hours (Caddy's config uses a 24 hour stream timeout and no read or write timeout);
- allow uploads as large as `LOOM_MAX_UPLOAD` (default 200 MiB; nginx `client_max_body_size`, Caddy's `CADDY_MAX_BODY`);
- not rewrite `Origin`, `Host` or the path.

## Upgrading

To see which build is running, run `docker compose exec loom loom-server version`, which prints for example `loom-server 0.1.2 (abc1234)`. The version and short commit are also in the startup log line (`loom listening … version=… commit=…`), on the admin overview, and at the foot of the user menu.

```sh
cd loom/deploy
docker compose pull
docker compose up -d
```

Database migrations run automatically when loom starts, before it listens, so the first request after an upgrade sees the new schema. They only add; there is no downgrade, so take a [backup](backups.md) first, and read the release notes on GitHub for anything that changes the configuration.

### Pinning versions

`LOOM_VERSION` in `.env` sets the tag of both loom images:

| Value | Meaning |
|---|---|
| `latest` (default) | the newest release |
| `1.4.2` | exactly that release; never changes |
| `1.4` | the newest 1.4.x patch release |

While the major version is 0, the bare major tag is not published; pin `0.X.Y` or `0.X`. To upgrade a pinned install, change the value and run the same `pull` and `up -d`. Pin to a release if you want upgrades to happen when you decide. loom and sync are always released together and must be the same version, which one `LOOM_VERSION` guarantees. Caddy is pinned in `compose.yml`.

Roll back by setting the previous version and running `up -d`, but only if no migration ran in between, or by restoring a backup taken before the upgrade.

## Health checks

- loom: `GET /healthz` answers `200 ok` when the database responds. The container's healthcheck runs `loom-server healthcheck`, the same thing from inside.
- sync: `http://127.0.0.1:1235/healthz` inside the container.
- caddy: its admin endpoint answers.
- `docker compose ps` shows all three; sync waits for loom, and Caddy waits for both.

From outside, `curl -fsS https://loom.example.com/healthz` is the right probe for a monitor.

## Logs

```sh
docker compose logs -f loom sync caddy
```

loom logs JSON lines to stdout: startup, migrations, sign-ins and refusals, and errors. Caddy's logs, the access log and the error log alike, carry no secrets from the URL: share-link tokens (`/s/<token>` is logged as `/s/REDACTED`) and the values of `t` (socket ticket), `token` (setup), `code` and `state` (SSO) and `next` are replaced with `REDACTED`, in the request URI and in the `Referer` header, and Caddy already drops the Authorization and Cookie headers. The rules are the `redact` snippet at the top of `deploy/caddy/Caddyfile`; keep it if you edit the file, and add your own secret-carrying parameters to it. `scripts/check-caddy-logs.sh` proves it against the real Caddy image. Docker keeps logs forever by default; set a limit in `/etc/docker/daemon.json` (`"log-opts": {"max-size": "10m", "max-file": "5"}`).

## Troubleshooting

**The board loads but says "connecting" or "offline".** The websocket is not getting through. Check, in order: `LOOM_PUBLIC_URL` is exactly the address in the browser bar (scheme, host and port); a proxy in front forwards `Upgrade` headers and has no short idle timeout for `/ws/*`; `docker compose ps` shows sync healthy. In the browser's network tab, the `/ws/…` request should answer `101`. A `403` means the `Origin` does not match `LOOM_PUBLIC_URL`; a `4003` close means the person lost access to the board.

**Everyone shows the same client address, or sign-in rate limits hit everyone at once.** `LOOM_TRUSTED_PROXIES` does not cover the proxy that talks to loom. See above.

**A blank page, or the console says "Refused to load" or "violates Content Security Policy".** loom sends a strict CSP: scripts and styles only from `/static/`, `default-src 'none'`, and a short allowlist of frame and image origins for embeds. Something in front is rewriting responses (a proxy that injects a script, a "rocket loader" feature, an HTML minifier) or adding its own CSP header, which wins when stricter. Turn the injection off for this host.

**Link cards.** loom fetches pasted links on the server, from public addresses on ports 80 and 443 only, so:
- A host that blocks datacentre or unknown clients, or answers a bot with a challenge page (some news sites, NPR among them), gives a plain link card with the page title or nothing. That is the site's decision; nothing to configure.
- Instagram cards use public page data, including every picture of a carousel from the post's embed page. Setting `LOOM_META_TOKEN` (an Instagram Graph oEmbed token) improves the text of some posts, but never adds pictures: Graph oEmbed gives one thumbnail only. Without either, some posts fall back to a plain link.
- X cards read the post, with all of its photos and videos, through X's public embed endpoints (`cdn.syndication.twimg.com`, then oEmbed and the status page's OpenGraph as fallbacks) and may stop working when X changes them.
- Previews are cached for 7 days: a card made before an upgrade shows its old single picture until someone picks Refresh preview in its menu.
- `loom-server unfurl-check <url>…` fetches a link the way the server would and prints every step, without storing anything.
- The loom container must be able to resolve and reach the public internet. Private and LAN addresses are always refused, on purpose.

**The embedded YouTube player says the video is unavailable.** YouTube refuses to play some videos (many music-label uploads in particular) when the embedding page's origin looks like an IP address or `localhost`, or when the uploader disabled embedding. Use the real https host name for loom, not an IP. If the video still refuses, open it on YouTube from the card's link.

**Uploads fail above a certain size.** Raise `LOOM_MAX_UPLOAD` and `CADDY_MAX_BODY` together (Caddy's must be larger), and the limit in any proxy in front.

**Permission denied on `/data`.** The directory must be writable by uid 10001. `sudo chown -R 10001:10001 data`.

**`LOOM_TRUSTED_PROXIES` or the network is wrong after changing the subnet.** The edge network's range is pinned in `compose.yml` (`172.31.251.0/24`) so it can be named in `.env`. If it clashes with something on your host, change both together.
