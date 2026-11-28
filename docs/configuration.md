# Configuration

loom reads its configuration from the environment once, at startup. A bad value stops the server with a message that names the variable. Every secret can also be read from a file: set `LOOM_<NAME>_FILE` to its path instead of `LOOM_<NAME>` (set one, not both). Whitespace around the file's contents is ignored, as the sync service does, so both derive the same keys.

`docs/contracts.md` has the same table for the whole stack; this page is the loom service's half, in more detail. A test (`internal/config`) fails when a variable the server reads is missing here.

## Required

| Variable | Notes |
|---|---|
| `LOOM_PUBLIC_URL` | The origin people use, e.g. `https://loom.example.com`. No path, query or fragment. It sets the cookie names and flags (`__Host-` and `Secure` on https), the CSP, the OIDC redirect URL and the WebSocket origin. |
| `LOOM_SECRET_KEY` | At least 32 bytes, e.g. `openssl rand -base64 48`. Signs the SSO state cookie and seals small values at rest. Changing it signs nobody out (sessions are random ids in the database), but it ends any sign-in in progress. `_FILE` variant. |
| `LOOM_SYNC_SECRET` | At least 32 bytes, and the same value on the sync service. loom signs socket tickets with a key derived from it, and both sides authenticate their internal calls with another. `_FILE` variant. |

## Listeners and storage

| Variable | Default | Notes |
|---|---|---|
| `LOOM_LISTEN` | `:8080` | Pages, `/api/*`, `/static/*`, `/healthz`. Caddy sends everything but `/ws/*` here. |
| `LOOM_INTERNAL_LISTEN` | `:8081` | `/internal/*`, for the sync sidecar only. Keep it on a private network: it trusts the internal bearer and nothing else. |
| `LOOM_DATA_DIR` | `/data` | Holds `loom.db` (SQLite, WAL) and `files/`. |
| `LOOM_SYNC_INTERNAL_URL` | `http://sync:1235` | The sidecar's internal API, for flush, kick, import and export. |
| `LOOM_TRUSTED_PROXIES` | empty | Comma-separated addresses or CIDRs whose `X-Forwarded-For` is believed, e.g. the compose network's range. Without it the client address is the direct peer. |

## Sign-in

| Variable | Default | Notes |
|---|---|---|
| `LOOM_PASSWORD_LOGIN` | `true` | `false` hides the password form and refuses password sign-in; only SSO works. Needs `LOOM_OIDC_ISSUER`. |
| `LOOM_REQUIRE_MFA` | `off` | Who must set up a second factor for password sign-in: `off`, `admins` or `all`. A covered user without one is sent to Settings, Two-factor, right after signing in, and nothing else works until they add an authenticator app or a passkey (like a temporary password; see `docs/security.md`). SSO sign-ins are not covered: turn on 2FA at the provider. Ignored while `LOOM_PASSWORD_LOGIN=false`. |
| `LOOM_OIDC_ISSUER` | empty | The OIDC issuer URL (https). Empty turns SSO off. For Gitea it is the instance's root URL. See `docs/gitea-sso.md`. |
| `LOOM_OIDC_CLIENT_ID` | empty | Required with the issuer. |
| `LOOM_OIDC_CLIENT_SECRET` | empty | Required with the issuer. `_FILE` variant. |
| `LOOM_OIDC_NAME` | `Gitea` | The provider's name on the sign-in button ("Sign in with Gitea") and in messages. |
| `LOOM_OIDC_ALLOWED_GROUPS` | empty | Comma-separated. When set, only people in one of these groups may sign in with SSO; someone who leaves them is signed out at their next SSO sign-in. Gitea groups are `org` or `org:team`. |
| `LOOM_OIDC_ADMIN_GROUPS` | empty | Comma-separated. When set, SSO decides the site role at every SSO sign-in: members are admins, everyone else is a user. The last active admin is never demoted. Empty leaves roles to loom. |
| `LOOM_OIDC_AUTO_PROVISION` | `true` | Create an account for an SSO user loom doesn't know yet. `false` lets only existing accounts (linked by email, below) sign in with SSO. |
| `LOOM_OIDC_LINK_BY_EMAIL` | `false` | Sign an SSO user into an existing account whose verified email matches the provider's verified email. Accounts with a password are never linked this way. |

## First admin

When the database has no users, loom logs a one-time setup link at startup:

```
first-run setup: open https://loom.example.com/setup?token=…
```

The page creates the first admin and signs them in. The link works until any account exists and changes with every restart. With password sign-in off there is no setup page; give your SSO admins a group in `LOOM_OIDC_ADMIN_GROUPS`. The CLI works at any time:

```sh
printf '%s' 'a long password' 
A password set this way, or by an admin on `/admin/users`, is temporary: at the first sign-in the account has to choose its own (`/password`) before anything else works. Add `--keep-password` when you create an account for yourself, or for automation. The setup page's admin and SSO accounts are never asked.
| loom-server admin create-user --username riley --email riley@example.com --admin --password-stdin
```

## Email

loom sends email for board shares (the **Email this link** button, and **Notify them by email** when you add someone) and site invitations from the [admin panel](admin.md). It needs an SMTP server; without `LOOM_SMTP_HOST` mail is off and every email option is hidden. [email.md](email.md) has setup examples, what is sent and the limits.

| Variable | Default | Notes |
|---|---|---|
| `LOOM_SMTP_HOST` | empty | The SMTP server. Setting it turns mail on. |
| `LOOM_SMTP_TLS` | `starttls` | `starttls` (upgrade the connection; sending is refused if the server will not), `tls` (TLS from the first byte) or `none` (plain text, only for a local relay such as Mailpit). |
| `LOOM_SMTP_PORT` | by `LOOM_SMTP_TLS` | `587` for `starttls`, `465` for `tls`, `25` for `none`. |
| `LOOM_SMTP_USERNAME` | empty | Login name; no authentication when empty. |
| `LOOM_SMTP_PASSWORD` | empty | Password or app password. Needs a username. `_FILE` variant. |
| `LOOM_SMTP_FROM` | none | Required with the host: `loom <loom@example.com>` or a bare address. |

## Media

Uploads are stored once per content hash under `LOOM_DATA_DIR/files/media/`. Media a board no longer uses is deleted after it has been unused for 7 days (and is at least a day old); see `docs/contracts.md`, "Media".

| Variable | Default | Notes |
|---|---|---|
| `LOOM_MAX_UPLOAD` | `200MiB` | Largest single upload. Sizes take `B`, `KB`, `MB`, `GB`, `KiB`, `MiB`, `GiB`, `TiB`. Caddy passes bodies through unlimited, so this is the limit. |
| `LOOM_MAX_BOARD_BYTES` | `2GiB` | Storage quota per board: the sum of every upload and copy on it, duplicates included, plus the re-hosted images and videos of the link previews it shows. A preview fetched for a full board keeps its text but not the assets that do not fit. |
| `LOOM_MAX_LIBRARY_BYTES` | `2GiB` | Storage quota per user for their library (`docs/library.md`): the files of their saved items and the re-hosted images and videos of their saved links. A file shared with a board is stored once on disk but counts in full on each side. A link saved into a nearly full library keeps its text but not the assets that do not fit; one that does not fit at all is refused (`413`). |
| `LOOM_MAX_IMPORT` | `2GiB` | Largest project export `POST /api/import` and `loom-server import` take (see `docs/export-format.md`). An import also unpacks to at most twice this, and each board still fits `LOOM_MAX_BOARD_BYTES`. Spooled under `LOOM_DATA_DIR/files/import/` while it runs. |
| `LOOM_DELETED_BOARD_RETENTION` | `30d` | How long a deleted board is kept before it is purged for good: its document and history, share links, members, media (and any file no other board uses) and the link previews only it showed. Takes whole days (`30d`) or a Go duration (`720h`). `0` keeps deleted boards forever. Boards of an archived project are not deleted, so they are kept. A deleted project goes the same way, with all its boards. |

## Link previews

loom fetches pasted links on the server and turns them into cards (YouTube, X, Instagram, any other page). Those fetches only ever reach public addresses on ports 80 and 443, through `internal/netguard`. Images and small videos are re-hosted under `files/unfurl/` and served from `/u/{id}`.

A post with several pictures keeps up to 10 of them: every photo and video of an X post (read from X's own embed endpoint, `cdn.syndication.twimg.com`, the one its embed widget uses) and every item of an Instagram carousel (read from the post's public embed page, with or without `LOOM_META_TOKEN`: Graph oEmbed only ever returns one thumbnail). The per-preview caps below still apply, so a large carousel may keep fewer.

| Variable | Default | Notes |
|---|---|---|
| `LOOM_META_TOKEN` | empty | Instagram Graph oEmbed token. Without it, Instagram cards are read from the post's public OpenGraph tags and embed page. `_FILE` variant. |
| `LOOM_MAX_UNFURL_VIDEO` | `25MiB` | Largest video (mp4 or webm only: `og:video`, an X video's mp4, an Instagram video) loom re-hosts, one per preview. For X, loom picks the best mp4 whose bitrate times duration fits. A larger video, and any further video of the post, keeps only its poster and plays through the live embed, or not at all. Preview images are capped at 5 MiB each and 25 MiB together. |
| `LOOM_UNFURL_FIXTURES` | empty | **Tests only.** A directory of canned responses (`index.json` plus files; see `internal/unfurl/fixtures.go`) used instead of the network. Any URL without a fixture fails. Never set it in production. |

## Development

| Variable | Default | Notes |
|---|---|---|
| `LOOM_DEV_WS_PROXY` | empty | When set (e.g. `http://127.0.0.1:1234`), loom reverse-proxies `/ws/*` to the sync sidecar itself, so a dev run needs no Caddy. Leave it unset in production. |

## Sync service

The sidecar reads its own variables; they are listed here so one page has the whole picture.

| Variable | Default | Notes |
|---|---|---|
| `LOOM_PUBLIC_URL`, `LOOM_SYNC_SECRET` | | The same values as loom's. |
| `LOOM_INTERNAL_URL` | `http://loom:8081` | loom's internal listener. |
| `SYNC_LISTEN` / `SYNC_INTERNAL_LISTEN` | `:1234` / `:1235` | WebSocket and internal listeners. |
| `SYNC_MEMORY_BUDGET_MB` | `512` | Estimated heap, in MiB, for all the boards held in memory. Past it, idle boards are unloaded (least recently used first), and when none is left a socket for a board that isn't loaded is closed with `1013` and the browser retries. The estimate counts both document items and bytes, since Yjs can use about 20 times a board's stored size. |
| `SYNC_MAX_SOCKETS_PER_USER` | `8` | Open sockets one signed-in user may have on one board: tabs, windows and devices together. Past it the newest socket closes with `1013`. |
| `SYNC_MAX_SOCKETS_PER_LINK` | `32` | Open sockets for one view link on one board, across all the guests using it. Raise it if you share a view link with a larger audience. |

The example `deploy/compose.yml` also caps the service's memory. Change these together when you raise the budget:
- `SYNC_MEM_LIMIT` (default `1536m`) is the container's `mem_limit`.
- `SYNC_HEAP_MB` (default `1024`) is passed as `--max-old-space-size`. Keep it about 512 above the budget, which leaves room for snapshots, and keep `SYNC_MEM_LIMIT` about 512 MiB above it for socket buffers.

## CLI

`loom-server` runs the server by default (`loom-server serve`). Other subcommands:

- `loom-server admin create-user --username U [--email E] [--admin] [--keep-password] --password-stdin` creates an account, which must change the password at its first sign-in unless `--keep-password` is given. It reads the same environment as the server and uses the same database.
- `loom-server healthcheck` GETs `/healthz` on the local `LOOM_LISTEN` port and exits 0 when it answers 200. The Docker `HEALTHCHECK` uses it; it reads only `LOOM_LISTEN`.
