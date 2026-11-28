# loom contracts

These are the interfaces that the Go server (`loom`), the Yjs sidecar (`sync`), the canvas bundle and the deploy stack agree on. When you change one, change every side in the same PR and update this file.

## Processes and ports

| Service | Listener | Reachable from | Purpose |
|---|---|---|---|
| loom (Go) | `LOOM_LISTEN` (`:8080`) | Caddy | Pages, `/api/*`, `/m/*`, `/static/*`, `/healthz` |
| loom (Go) | `LOOM_INTERNAL_LISTEN` (`:8081`) | sync only (private `internal` compose network) | `/internal/*` doc storage |
| sync (Node) | `SYNC_LISTEN` (`:1234`) | Caddy | `/ws/{boardId}` WebSocket |
| sync (Node) | `SYNC_INTERNAL_LISTEN` (`:1235`) | loom only | `/internal/*` control |
| caddy | `:443` (`:80` redirects) | users | Sends `/ws/*` to `sync:1234` and everything else to `loom:8080` |

For dev runs without Caddy, if `LOOM_DEV_WS_PROXY=http://127.0.0.1:1234` is set, Go reverse-proxies `/ws/*` itself. Leave it unset in production.

## Shared secret

`LOOM_SYNC_SECRET` must be at least 32 bytes and is set on both services. When it comes from `LOOM_SYNC_SECRET_FILE`, surrounding whitespace (such as a trailing newline) is trimmed before use. Each purpose gets its own key, derived as:

- `ticketKey = HMAC-SHA256(LOOM_SYNC_SECRET, "loom ticket v1")`
- `internalKey = HMAC-SHA256(LOOM_SYNC_SECRET, "loom internal v1")`

Every internal HTTP call, in either direction, carries `Authorization: Bearer <lowercase hex of internalKey>`. The receiver compares it in constant time and answers `401` if it doesn't match. Internal endpoints never accept cookies.

## Socket ticket

**Endpoint.** `POST /api/boards/{boardId}/ticket` takes an empty body.
- It is authorised by either a session cookie or the `loom_view` cookie (see Share links), and is CSRF-protected like every POST.
- On success it returns:

  ```json
  {"ticket":"…","ws":"/ws/{boardId}","role":"editor","user":{"id":"…","name":"…","color":"#…","avatar":""}}
  ```

- It returns `403` with no access and `404` for an unknown or deleted board.
- It is rate-limited per principal: 60 a minute with a burst of 60, per signed-in user, or per view link and client address for a guest. Past it, it returns `429` with `Retry-After`, and the client retries with its usual backoff. Every ticket opens a socket whose first SyncStep1 can cost a full encode of the doc, so this bounds the socket churn one person can cause.

**Ticket format.** `base64url(payloadJSON) + "." + base64url(HMAC-SHA256(ticketKey, base64url(payloadJSON)))`, with no padding. The payload is:

```json
{"v":1,"b":"<boardId>","u":"<userId or ''>","l":"<linkId or ''>","r":"viewer|editor|owner",
 "n":"<display name>","c":"#rrggbb","a":"<avatar url or ''>","exp":<unix s, now+20>,"se":<unix s, now+12h, or sooner: a view link's expiry, or the expiry of the edit link a member's role rests on>,"j":"<16-byte random hex>"}
```

- Exactly one of `u` and `l` is non-empty. `l` means a view-link guest, whose `r` is always `viewer`: anonymous, or (M1) signed in with no role of their own on the board (see Share links).
- **The ticket window.** `exp` is 20 s (it was 60 s before the M1–M5 integration). A ticket minted just before a revoke, kick or role change can still open a socket until its `exp`, after the kick has gone out. Go narrows that window itself, best effort: every kick that removes access or changes a role is sent again `exp` + 2 s later (22 s), with the role as it is then (`{userId}` if none is left, else `{userId,newRole}`; `{linkId}` again for a revoked view link; `{all}` again only if the board is still gone). A socket opened on an old ticket is closed by the repeat; one opened on a fresh ticket at worst reconnects once more. A call that fails (the sidecar is down or too busy to answer in 3 s) is retried in the background after 1, 2, 4 and 8 s, each retry judged by the access at that moment like the repeat, and the repeat is retried the same way. Repeats and retries are in-memory timers, so a loom restart within that time loses them. The format and the vectors are unchanged, and the sidecar needs no change.

**Connecting.** The client opens `wss://<host>/ws/{boardId}?t=<ticket>`. Caddy strips `t` from its access logs.

The sidecar rejects the connection with an HTTP 401 during the upgrade, or with the close code below once the socket is open, when:
- the signature is bad, or `v != 1`;
- `exp` is in the past;
- `j` has already been seen (it keeps a seen set in memory until `exp` plus 60 s);
- `b` doesn't match the path;
- `Origin` doesn't match `LOOM_PUBLIC_URL`.

It closes the socket at `se`.

**Close codes.** The client reconnects with a fresh ticket on `4010` and on network errors. It doesn't reconnect on `4003` or `4004`; it shows a notice instead.

Every other code is treated like a network error. That covers `4001`, `4012`, `1007`, `1008`, `1011`, `1012`, `1013`, and `4008`, after which the client starts at a longer backoff and shows a toast. In each case the client reconnects with jittered backoff (0.5 s doubling to 15 s) and a fresh ticket. On `4010` and `4012` the first retry is immediate.

A ticket answer of `403` or `404` stops the client, the same as `4003` and `4004`.

| Code | Meaning |
|---|---|
| 4001 | Bad ticket |
| 4003 | Kicked or forbidden (access revoked or role removed) |
| 4004 | Board gone |
| 4008 | Message or document too large |
| 4010 | Session expired (`se` reached); fetch a new ticket |
| 4012 | Role changed; fetch a new ticket |
| 1008 | An abuse limit was broken (see Abuse limits) |
| 1013 | Try again later: too many sockets for this user or link on the board, the sidecar's memory budget is used up, or too many messages arrived while the doc loaded |

## WebSocket protocol

The protocol is y-websocket's framing, with lib0 varint message types:
- `0` sync (y-protocols/sync: step1, step2, update)
- `1` awareness (y-protocols/awareness)

**Viewer enforcement in the sidecar:**
- A viewer's SyncStep1 is answered once per connection, then at most once every 20 s (see Abuse limits). The sidecar sends its own SyncStep1 only to editors and owners, after the doc has loaded, so a well-behaved viewer never sends a SyncStep2.
- A viewer's SyncStep2 and Update messages are dropped without a reply. They are also counted, and the socket is closed with `4003` after 50.

**Awareness handling.** For every awareness update from a socket, the sidecar:
- accepts only client ids that socket owns (a socket owns the first client id it sends);
- overwrites `state.user` with the identity from the ticket. An anonymous viewer gets `{id:"anon:<l>:<clientID>", name:"Guest", role:"viewer"}`, plus `color` from the ticket and `avatar:""` so the value still fits `PresenceUser`.

**Guests see collaborators anonymised.** Every awareness frame sent to a socket whose ticket has `l` (the initial state on connect, the reply to a query, and every relayed change) is re-encoded with each `state.user` replaced by `{id, name, color, avatar:"", role}`. `color` and `role` are kept. A signed-in user becomes `name:"Collaborator"`, `id:"p:<h>"`; a guest becomes `name:"Guest"`, `id:"anon:<h>"`. `<h>` is the first 16 base64url characters of HMAC-SHA256(key, boardId ‖ 0x00 ‖ user.id), with key = HMAC-SHA256(ticketKey, "loom presence v1"), so it is stable per board and person (per client for guests) and reveals no user or link id. Members (tickets with `u`) get the states unchanged.

**Size limits.** A message is capped at 1 MiB and a document at 50 MiB of encoded state. Either overflow closes the socket with `4008`.

**Abuse limits.** One socket must not be able to make the sidecar buffer without bound or hog its CPU, since that would also delay kicks. The limits apply per socket unless stated otherwise:
- **Send buffer.** Before each send, the sidecar checks the socket's buffered bytes. Past 4 MiB, presence frames are dropped for that socket and any other send terminates it at once (the client sees `1006` and reconnects). A full-state answer to a SyncStep1 is allowed to drain on top of the 4 MiB, so a slow client can still load a large board.
- **SyncStep1.** Each answer can be a full encode of the doc. Editors and owners get a burst of 3, then one every 10 s. Viewers get one per connection, then one every 20 s.
- **Query-awareness** (type 3). A burst of 3, then one every 5 s.
- **Awareness updates.** A burst of 100, then 50 a second. Past that, updates are dropped without a reply or a penalty.
- **Awareness state size.** A state is capped at 4 KiB, measured as the client sent it, before `user` is injected. An oversized state first has `sel` and `drag.ids` trimmed to 48 ids, so a large selection still shows. If it is still over 4 KiB, it is rejected. A state over 64 KiB is dropped unparsed.
- **Strikes.** Each SyncStep1 or query past its limit, and each rejected awareness state, counts as a strike. At 20 strikes the socket closes with `1008`. An honest client never gets one.
- **Sockets per identity.** On one board, a signed-in user may have 8 open sockets and a view link 32, across all its guests. Past that, the new socket closes with `1013`. Both caps can be configured (`SYNC_MAX_SOCKETS_PER_USER`, `SYNC_MAX_SOCKETS_PER_LINK`).
- **Fairness.** The sidecar handles one message per socket per event-loop turn and doesn't read ahead on that socket meanwhile, so the internal listener (kick, flush) is served between messages.

**What guests can see in the document.** The awareness path anonymises collaborators for guests (above). The document itself can't be rewritten per socket, so a guest receives it whole. That includes:
- the author fields `nodes.*.by` and `edges.*.by`, which are real user ids;
- the `at` timestamps;
- the media and unfurl ids in `data`.

These author ids are opaque. Nothing a guest can reach maps them to people: the sync and awareness paths never pair an id with a name, and the member and user APIs don't expose ids to people who can't manage members.

## Internal API: Go (`:8081`)

Binary fields are standard base64.

| Method and path | Body | Response |
|---|---|---|
| `GET /internal/docs/{id}` | | `200 {"snapshot":b64\|null,"snapshotSeq":n,"updates":[{"seq":n,"data":b64}]}`. `404` if the board is unknown or deleted. |
| `POST /internal/docs/{id}/updates` | `{"updates":[b64,…]}` | `200 {"seqs":[n,…]}`, in order. Seqs are per board, start at 1 and increase. |
| `PUT /internal/docs/{id}/snapshot` | `{"coversSeq":n,"state":b64,"projection":{…Projection},"refs":{"media":[…],"unfurls":[…]}}` | `204`, or `409` if `coversSeq` is below the stored `snapshotSeq`. |
| `GET /internal/healthz` | | `200` |

The snapshot write is one transaction. It:
- stores `state`, `snapshotSeq = coversSeq` and `projection_json`;
- deletes the updates with `seq <= coversSeq`;
- replaces the board's `doc_refs` rows.

## Internal API: sync (`:1235`)

| Method and path | Body | Effect |
|---|---|---|
| `POST /internal/docs/{id}/flush` | | Persists all pending updates and a fresh snapshot, then answers `204`. If the doc isn't loaded, it answers `204` without doing anything. If Go rejects the snapshot with `409` it answers `409`; if posting or the snapshot write fails it answers `502`. |
| `POST /internal/docs/{id}/kick` | `{"userId"?:s,"linkId"?:s,"all"?:bool,"newRole"?:"viewer\|editor\|owner","gone"?:bool}` | Applies to matching sockets. With `gone` they close with `4004` (Go sends `{"all":true,"gone":true}` for the boards of a deleted project); with `newRole` they close with `4012`; otherwise with `4003`. Then `204`. |
| `POST /internal/encode` | `{"projection":{…}}` | `200 {"state":b64}`, built with `docschema.fromJSON`. Used by import. |
| `POST /internal/project` | `{"state":b64}` | `200 {"projection":{…},"refs":{…}}`. Used by export when `projection_json` is missing, and by import to turn the encoded state back into the stored projection and refs. |
| `GET /healthz` | | `200` |

## Sidecar persistence rules

**Loading a doc.** On the first socket for a board, the sidecar calls `GET /internal/docs/{id}`. It applies the snapshot and then the updates in seq order. Messages that arrive on any socket while the doc loads are queued and replayed afterwards.

**Saving updates.** Every update applied from an editor goes into a pending buffer. The buffer is posted every 1 s. On failure it is retried with backoff; after 30 s of failures the sockets close with `1011`.

**Board gone.** If Go answers `404` to a post or a snapshot, the board was deleted while it was loaded. The sidecar drops the doc, along with any pending updates, and closes its sockets with `4004`.

**Memory budget.** The sidecar keeps an estimate of the heap its loaded docs use: about 400 bytes per Yjs struct, plus twice the encoded size. Yjs uses about 20–25 times the encoded size for docs made of many small items. When a socket arrives for a doc that isn't loaded and the total is over `SYNC_MEMORY_BUDGET_MB` (512 MiB by default):
- it unloads idle docs, least recently used first, each after a snapshot as on the unload timer;
- if no idle doc is left to unload, it closes the new socket with `1013`.

Sockets for a doc that is already loaded are always accepted, up to the socket caps. A doc that is the only one loaded is never refused.

**Compaction.** The sidecar writes a snapshot by encoding the state and computing `docschema.toJSON` and `collectRefs`. It does this:
- once 500 updates have been posted since the last snapshot;
- 30 s after the last socket closes, and then unloads the doc;
- on `SIGTERM`, for every loaded doc, within a 10 s grace period;
- on a `flush` call.

If an idle board's snapshot keeps failing but every update has been posted, the board unloads after 10 minutes of failures anyway. Nothing is lost, because the updates are stored, but the stored projection stays stale until the next snapshot.

## Doc schema

`packages/docschema/src/index.ts` is the source of truth: `Projection`, `NodeJSON`, `EdgeJSON`, `PresenceState`, `toJSON`, `fromJSON`, `collectRefs`, `newId`.

- The root types are `meta` (Y.Map), `nodes` (a Y.Map of id to Y.Map) and `edges` (a Y.Map of id to Y.Map).
- A note's `text` is a `Y.Text`, and an edge's `label` is a `Y.Text`.
- `style` and `data` are plain JSON values, replaced whole on each change.
- **The projection is always plain JSON.** An editor can store any Yjs value anywhere, such as a BigInt, binary data, a nested type or a subdoc. `toJSON` keeps only finite numbers, strings, booleans, null, and plain objects and arrays of those, nested at most 32 deep. It drops everything else, and it skips the keys `__proto__`, `constructor` and `prototype`. It also drops nodes and edges whose id isn't a `validId`, and nodes whose `type` isn't a string. `collectRefs` keeps non-empty string ids only, and Go skips any ref that isn't a string. So no value in a doc can make its snapshots fail.
- **Ids.** `validId` is `^[A-Za-z0-9_-]{6,32}$`, excluding `__proto__`, `constructor` and `prototype`.
- **Captions** (notes on media and link nodes). A node of any type but `note` may carry `caption`, the user's own note on it: a `Y.Text` under the node map's `caption` key, so concurrent edits merge as note text does. The projection (`NodeJSON.caption`) has it as a string, left out when empty, cut to 2,000 UTF-16 code units (`CAPTION_MAX`, never inside a surrogate pair), and dropped on notes. Its layout is in `data`, next to the media or link fields: `captionStyle` is `overlay` (a translucent scrim over the media, the default), `overlay-solid` (an opaque band) or `below` (a block under the media); `captionPos` is `bottom` (the default; `top` for video, clear of its controls) or `top`, for the overlays. Audio and file cards, and link cards in the `post` layout, always show `below`. With `below`, the node's `h` includes the block: `data.captionH` is the block's height in world px and the media gets `h - captionH`. The client that changed the caption, its style or the node's width measures the block and writes `h` and `captionH` together (others clip or leave space, as with note heights); resizing keeps the aspect of the media part only. The sanitiser drops a `captionStyle` or `captionPos` it does not know and a `captionH` that is not a positive number (capped at 20000). Copy, duplicate, export, import and the library carry `caption` and `data` whole.
- `style.sized` (notes, M2) is `true` once someone resized the note by hand. Until then, only the client whose user is typing grows or shrinks `h` to fit the text, never below 180.
- `meta.bg` (M2) is one of `dots` (the default), `grid`, `lines`, `paper` or `slate`. Unknown values render as `dots`.
- `meta.linkShow` is `post` or `media`: the layout of link cards pasted on this board, set by editors in the Board menu ("New link cards"). Absent: each editor's own preference. Other values count as absent.
- `meta.theme` (M7) is one of `paper` (the default), `darkroom`, `blueprint` or `riso`. Unknown values render as `paper`. A theme recolours the board, the notes and the edges; nodes keep their colour names. Outside `paper`, `meta.bg` picks only the pattern: `paper` draws none and `slate` draws dots, and `blueprint` draws its grid for `dots`.
- **Edges (M7).** `from`/`to` are `{node, anchor}`, where `anchor` is `auto` (the nearest facing sides, rotation-aware) or a pinned side `n`, `e`, `s` or `w`. The two ends are different nodes. `style` is `{color?, dash?, head?, curve?, sketch?}`: `color` is an ink name (`ink`, the default, or `red`, `blue`, `mint`, `yellow`, `slate`); `head` is `arrow` (the default) or `none`; `curve` defaults to `true`; `sketch: true` adds a second hand-drawn stroke, jittered deterministically from the edge id. An edge whose node is missing is not drawn. Deleting a node deletes its edges in the same transaction.
- **Clipboard (M2).** Copied nodes travel as `application/x-loom-nodes+json`, set in the copy and cut events, as `{kind:"loom-nodes",v:1,board,bounds,nodes:NodeJSON[],edges}` (edges index into `nodes`), with the notes' text as `text/plain`. Pasting validates every node with `validNode`. A paste onto another board first runs the canvas `registerPasteRewrite` hooks; M4 copies the media there.

The canvas and sync bundle this package with esbuild, and each must set `alias: { yjs: <its own node_modules/yjs> }` so that only one Yjs instance exists.

## Go HTTP surface

- **Pages** are Go templates plus the kit.
- **Errors** under `/api/` are JSON `{"error":"Sentence."}`.
- **CSRF:** every POST, PUT and DELETE passes `http.CrossOriginProtection`, except a cookie-less API key request (`Authorization: Bearer loom_…`, see API keys and docs/api.md).
- **API keys:** a bearer key reaches only routes declared with `web.Scope(auth.ScopeLibraryWrite)` or `web.Scope(auth.ScopeLibraryRead)` (a session, or a key holding that scope); every other route answers it `403 {"error":"API keys can't use this route."}`. A request with a `Cookie` header and a bearer together is `400`; a bad key is `401` with `WWW-Authenticate: Bearer realm="loom"`.

| Route | Access | Milestone |
|---|---|---|
| `GET /login`, `POST /login`, `POST /logout` | public / session | M0 |
| `GET /auth/oidc/start`, `GET /auth/oidc/callback` | public | M0 (code), M1 (UI polish) |
| `GET /` → projects and boards list | session | M0 (minimal), M1 |
| `POST /api/projects`, `POST /api/projects/{p}/boards` | session | M0 |
| `GET /b/{boardId}` → board page | session or view cookie | M0 |
| `POST /api/boards/{id}/ticket` | session or view cookie | M0 |
| `GET /s/{token}` → view link: add a `loom_view` grant, then `303` to `/b/{id}`; edit link: without a session, a page saying it needs a loom account (Sign in comes back here); signed in, a "Join … as an editor?" page (`303` straight to the board for someone who already edits it) | public (rate-limited) | M1 |
| `POST /s/{token}` → edit link: join as editor, then `303` to `/b/{id}` (the page's Join button, CSRF-protected like every POST) | public, needs a session (rate-limited) | M1 |
| `GET/POST /api/boards/{id}/members`, `PUT/DELETE /api/boards/{id}/members/{userId}` | board owner | M1 |
| `GET/POST /api/boards/{id}/links`, `DELETE /api/boards/{id}/links/{linkId}` | board owner | M1 |
| `PATCH /api/boards/{id}` `{"name"}`, `DELETE /api/boards/{id}` | board owner | M1 |
| `GET/POST /api/projects/{p}/members`, `PUT/DELETE /api/projects/{p}/members/{userId}` | project owner | M1 |
| `PATCH /api/projects/{p}` `{"name"}`, `POST /api/projects/{p}/archive` | project owner | M1 |
| `POST /api/projects/{p}/restore` (an archived project) | the project's `owner_id` or a site admin; anyone else `404` | M1 |
| `DELETE /api/projects/{p}` `{"name"}` | project owner for a live project; for an archived one its `owner_id` or a site admin, anyone else `404` | M7 |
| `POST /api/me/sso/link`, `POST /api/me/sso/unlink` | session (browser) | M7 |
| `GET /api/users?q=` → `{"users":[{"username","name"}]}` (active users, at most 50, never emails; site admins also get `"id"`) | session | M1 |
| `GET /admin/users`, `GET/POST /api/admin/users`, `PATCH /api/admin/users/{id}` | admin | M1 |
| `GET /settings`, `PATCH /api/me` `{"displayName"}`, `POST /api/me/password` `{"current","new"}` | session | M1 |
| `GET /password` (change a temporary password; anyone else is sent to `/settings`) | session | M1 |
| `GET /login/2fa`, `POST /login/2fa` (form `kind=totp\|recovery`, `code`), `POST /login/2fa/passkey/begin\|finish`, `POST /login/passkey/begin\|finish` (see Two-factor authentication) | public (rate-limited) | MFA |
| `GET /api/me/mfa`, `POST /api/me/mfa/totp`, `…/totp/confirm`, `…/totp/remove`, `…/recovery`, `…/passkeys/begin`, `…/passkeys/finish`, `…/passkeys/{id}/remove`, `PATCH /api/me/mfa/passkeys/{id}`, `POST /api/me/mfa/reauth/passkey` | session, password accounts while password sign-in is on | MFA |
| `POST /api/admin/users/{id}/mfa/reset` `{"current","code"?}` | admin | MFA |
| `GET /admin`, `GET /admin/invites`, `GET /admin/audit`, `GET /admin/sso` (the admin panel, `docs/admin.md`) | admin | M7 |
| `GET/POST /api/admin/invites`, `DELETE /api/admin/invites/{id}`, `GET /api/admin/audit`, `POST /api/admin/mail/test`, `POST /api/admin/sso/test` (see Admin) | admin | M7 |
| `GET /invite/{token}` → the invite page; `POST /invite/{token}` (form `username`, `displayName`, `email`, `password`) → account, session, `303` to the invite's `next` or `/`; `GET /invite/{token}/sso` (a link, not a form: a POST redirected off-site would break `form-action 'self'`) → `302` to the OIDC provider with the invite in the state | public (rate-limited, 20 a minute per address) | M7 |
| `POST /api/boards/{id}/media` → `{"id","kind","mime","size","w","h","name","url":"/m/{id}","thumb":"/m/{id}/thumb"\|""}` | editor | M4 |
| `GET /m/{id}`, `GET /m/{id}/thumb` | board viewer or above | M4 |
| `PUT /api/boards/{id}/preview` (the image as the body, `X-Loom-Items`) → `204`; `DELETE /api/boards/{id}/preview` → `204` (see Board previews) | editor | previews |
| `GET /b/{id}/preview?v={hash}` (see Board previews) | board viewer or above; anyone else a plain `404` | previews |
| `POST /api/media/{id}/copy?to={boardId}` | editor on both boards | M4 |
| `POST /api/unfurl` `{"url","board","refresh"?}` → `UnfurlJSON` | editor on `board` | M5 |
| `GET /api/unfurl/{id}[?board=]` → `UnfurlJSON` | viewer on a board that shows it (`board` narrows the check to that board) | M5 |
| `GET /u/{assetId}` | viewer (session or view link) on a board that shows its unfurl; every refusal is `404` | M5 |
| `GET /api/projects/{p}/export[?include=permissions][&check=1]`, `POST /api/import[?addMembers=1]` (see Export and import) | project owner or site admin / session | M6 |
| `GET /api/me/avatar` → `{"name","username","avatar":{"url","url256","hash"}|null}`, `POST /api/me/avatar` (the image as the body), `DELETE /api/me/avatar` (see Avatars) | session | avatars |
| `GET /avatars/{userId}/{size}?v={hash}`, size `64` or `256` (see Avatars) | session | avatars |
| `GET /api/me/prefs`, `PUT /api/me/prefs` (see Personal preferences) | session | post-0.1 |
| `GET /userscript/loom.user.js`, the userscript as `text/javascript` (see Userscript) | public | post-0.2 |
| `POST /api/library/items` `{"url"}` or `{"node","fromBoard"}`, `GET /api/library/items?cursor=&q=&kind=&unused=&limit=` (see Library) | session, or a key with `library:write` / `library:read` (`node` is session only) | library |
| `DELETE /api/library/items/{id}`, `POST /api/library/items/{id}/place` `{"board"}`, `GET /library`, `GET /library/m/{id}[/thumb]` (see Library) | session; the item's owner, everyone else `404` | library |
| `GET /api/me/keys`, `POST /api/me/keys`, `DELETE /api/me/keys/{id}` (see API keys) | session (never a key) | api-keys |
| `GET /healthz` | public | M0 |

Details the Go side settled in M0:

**Sign-in limits.** `POST /login` allows 10 attempts a minute per client address (a correct password gives its attempt back), and 5 failed attempts per account per client address (one more every 3 minutes): an account's username and email share that budget, and failures from one address never lock the account out at another. While an address is over its budget for an account, even the right password is refused there (`429`). A name no account has gets the same budget per (name, address), so the limits never tell a real account from a made-up one. `loom-server admin reset-password --username U --password-stdin [--keep-password]` is the recovery path: it sets a new password (temporary unless `--keep-password`), deletes every session of the account, and kicks its sockets, waiting out the ticket window.

**Two-factor authentication** (MFA, migrations 03xx; user docs in `docs/security.md`). It applies to accounts with a password while `LOOM_PASSWORD_LOGIN` is on; SSO sign-in leaves it to the provider.
- **Second step.** A correct password for an account with an authenticator app or a passkey sets a `__Host-loom_auth_mfa_login` challenge cookie (SameSite Strict, 5 minutes) and answers `303 /login/2fa`; no session exists until a factor works. `POST /login/2fa` takes a TOTP code (each time step once) or a recovery code (each code once). Each attempt spends the address's sign-in budget, a code budget per (account, client address) of its own (5, one more every 3 minutes; a correct password never refills it, a correct factor resets it) and one of the challenge's 5 attempts. Passkeys use `POST /login/2fa/passkey/begin` (options JSON) and `…/finish` (`PublicKeyCredential.toJSON()` as the body, answers `{"redirect"}`); a failed passkey spends only a challenge attempt. Sign-in methods in the audit log: `password`, `password+totp`, `password+recovery`, `password+passkey`, `passkey`, `sso`, `setup`, `invite` (a password account made from an invite: a `password` session).
- **Passkey sign-in** without a password: `POST /login/passkey/begin` (form `next`) and `…/finish`, a discoverable credential with user verification required. The RP ID is the host of `LOOM_PUBLIC_URL` and the only origin its origin; an IP address disables passkeys (`503`).
- **Single sign-on link** (`/settings`, Sign-in). `POST /api/me/sso/link` takes the same proof (an account without a password, or with one while password sign-in is off, sends `{}` and needs a sign-in in the last 10 minutes). It answers `200 {"url"}`, the provider's authorize URL, and sets the OIDC state cookie with a `link` intent bound to the user and this session; the browser goes there. On `/auth/oidc/callback` a link must come back on the same session (`403` otherwise). An identity that belongs to another account is refused (`409`, never moved); one the account already has from the provider is `409` up front. A new link is audited as `sso.link` (`{"by":"settings"}`) and answers `303` to `/settings?sso=linked`. `POST /api/me/sso/unlink {"provider"?, proof}` (default: the configured issuer) answers `204`, audited `sso.unlink`; `404` when nothing is linked and `409` when it is the account's only way in (no password that signs in and no other identity). Without OIDC, `link` answers `404`.
- **Settings API** (`/api/me/mfa/*`, JSON). Changes take a proof `{"current","code"?,"passkey"?}`: the password, plus a TOTP or recovery code or a passkey assertion (from `POST /api/me/mfa/reauth/passkey`) once the user has a factor. `POST …/totp` answers `{"secret","uri","account"}` and keeps the secret in a register challenge until `POST …/totp/confirm {"code"}`; the first factor (TOTP or passkey) deletes the user's other sessions, kicks their sockets (`UserNow`) and answers `{"recoveryCodes":[10]}` once. `GET /api/me/mfa` is the status (`MFAStatus`). Accounts without a password answer `409`, and everything `403` while password sign-in is off.
- **`LOOM_REQUIRE_MFA`.** A `password` session (`sessions.method`) of a covered user with no factor has `MustEnrollMFA`: after any temporary password is changed, pages answer `303 /settings#settings-2fa` and other requests `403 {"error":"Set up two-factor authentication first."}` except routes marked `web.MFASetup()` (the settings page, the status and the enrolment APIs) and the `PasswordChange` ones. The last factor of a covered user can't be removed (`409`).
- **Reset.** `POST /api/admin/users/{id}/mfa/reset` takes the admin's own proof (an admin without a password: a sign-in in the last 10 minutes), refuses the admin's own account (`409`), deletes the user's factors, recovery codes, challenges and sessions, and kicks their sockets; it answers `{"user":AdminUser}`. `loom-server admin reset-mfa --username U` does the same from a shell, waiting out the ticket window like `reset-password`.

- `data-user` is the ticket response's `user` object: `{"id","name","color","avatar"}`. `name` is the user's display name, or their username. For a view-link guest it is `{"id":"","name":"Guest","color":"<GuestColor>","avatar":""}`.
- Without the bundle (`static/canvas/` is gitignored) the page still renders, with a notice and no script.
- An anonymous caller with no view cookie gets a sign-in redirect (page) or `401` (ticket), for unknown boards too, so strangers can't probe which boards exist. `404` is for signed-in callers.
- An anonymous caller whose view cookie names this board but whose link is revoked or expired gets `403` (page and ticket), so the canvas stops with a notice instead of retrying.
- Creating a board needs editor on the project (M0: owner).
- `POST /api/projects` answers `201 {"id","slug","name"}` and `POST /api/projects/{p}/boards` answers `201 {"id","projectId","name","slug","url"}` to JSON requests (a JSON body or `Accept: application/json`). A plain form post gets a `303` to `/#p-{projectId}`. Both take `{"name"}` or a form field `name`.
- `PUT /internal/docs/{id}/snapshot` with a `coversSeq` above the last stored seq is accepted, and the seq counter moves up to it so later updates still get seqs above `snapshotSeq`. No extra status code.

`UnfurlJSON` (M5) has this shape:

```json
{"id","url","provider":"youtube|x|instagram|web","title","author","authorUrl","description","siteName",
 "text":"<the post's own text as plain text (tweet body, Instagram caption); '' if none>",
 "media":[{"kind":"image|video","url":"/u/{assetId}"|"","poster":"/u/{assetId}"|"","w":0,"h":0}],
 "thumb":"/u/{assetId}"|"",
 "icon":"/u/{assetId}"|"",
 "embed":{"kind":"iframe","src":"https://…","aspect":1.778,"height":0}|null}
```

`media` lists at most 10 items, in the post's order: every photo and video of an X post (from `cdn.syndication.twimg.com/tweet-result`, X's own embed-widget endpoint; oEmbed and `og:image` when that fails), every item of an Instagram carousel (from the `contextJSON` of the post's `/embed/captioned/` page), or a page's `og:image`s and `og:video`. An image always has a `/u/` `url`. A video has one when loom re-hosted it; a video it did not re-host (too large, not mp4 or webm, or not the one video a preview keeps) has `"url":""` and its `poster`, and the card plays it through `embed`. `icon` is the favicon, or the author's avatar where the provider gives one (X posts without media, Instagram). `refresh: true` refetches even a fresh cached preview. Previews are cached by canonical URL for 7 days (a card built from the URL alone, after a failed fetch, for 1 hour) and refetched lazily on the next `POST`; a failed refresh keeps the last good preview. A board "shows" an unfurl when its snapshot's `doc_refs` (kind `unfurl`) list it, or when an editor `POST`ed it for that board (refs only catch up at the next snapshot). `POST` is rate-limited per user for cache misses (`429`).

The server re-hosts unfurl images up to 5 MiB each (and one video per preview, up to `LOOM_MAX_UNFURL_VIDEO`, default 25 MiB; larger ones, and any further videos, keep only a poster and play through the live embed). One preview's images and icon take at most 25 MiB together. Re-hosted bytes count toward the requesting board's `LOOM_MAX_BOARD_BYTES` together with its media: a board counts the assets of every preview it shows, in full, and a fetch for a board with no room left stores the card without the assets that don't fit (uploads see the same total). Previews no board uses are collected hourly on the media GC's rules: a preview neither in any `doc_refs` nor pinned by an `unfurl_boards` request newer than that board's last snapshot (or on a soft-deleted board) is marked `orphaned_at` (migration 0510); after 7 days, and once at least 24 h old, the requesting boards are flushed and it is deleted with its files if still unused. They are stored as `unfurl_assets` rows (M5, migrations 05xx) under `files/unfurl/`, separate from uploaded media, and served from `GET /u/{assetId}` to anyone who can view a board that references the unfurl. Export (M6) includes them. A link card links to the preview's canonical `url` once the preview has loaded, never to the node's own `data.url`; when the two hosts differ it also shows the canonical URL as text. (The server does not check that a node's `data.url` matches the `unfurlId` it points at: `doc_refs` carry no URL, so the client rule is the whole fix.) A link node renders one of two ways, chosen per node by its editor in the node menu and stored as `data.show`:
- **`"post"`**: the media plus the source text, author and site. Several media make a grid: 2 side by side, 3 as one large and two stacked, 4 as 2 × 2, and beyond 4 the first four with "+N" on the last.
- **`"media"`**: only the media, with no text or chrome. Several media make a carousel (arrows, dots, a count; Left, Right, Home and End once it has focus; a horizontal trackpad swipe, or a touch swipe on a selected card). A link with no media falls back to showing its thumbnail, or the title card.

Only real videos (a `kind:"video"` item, or a YouTube card's thumbnail) carry a play button; pictures are never covered. Every card with an `embed` has a small "live" tag in its top-right corner (in the byline when it has no media) that swaps the card for the live player, whose bar has a close button.

**Link card defaults.** A new link node (pasted or dropped) takes `show` from the board's `meta.linkShow`, then the pasting user's `linkShow` preference (`GET /api/me/prefs`), then `"post"`. A node without `show` renders with `meta.linkShow`, else `"post"`; one viewer's preference never changes how a card looks to others. Ingest has always written `show` explicitly, so changing the board default restyles only cards pasted afterwards.

**Personal preferences** (migration 0760, `user_prefs`: one JSON object per user). `GET /api/me/prefs` answers `{"linkShow":"post"|"media"|""}` (`""`: not set). `PUT /api/me/prefs` takes the same object with every key optional, changes only the keys it carries (`""` clears one) and answers the result. Unknown keys and values are `400`. The settings section is the partial `_partials/prefs-links.html` (`{{template "settings.prefs-links"}}`, with its own `js/prefs-links.js`).

The board page renders `<div id="canvas-root" data-board="{id}" data-role="{role}" data-name="{board name}" data-user="{json}"></div>` and loads `/static/canvas/canvas.js` (an ES module) and `/static/canvas/canvas.css`.

The page also gives `#canvas-root` a definite size, for example `flex: 1; min-height: 0` in a `100dvh` column under `#board-chrome`. `canvas.css` only sets it to `position: relative; overflow: hidden`. `data-user` is the JSON `{"id","name","color","avatar"}`; the ticket response's `user` and `role` replace it once connected.

## API keys

Personal API keys (`internal/keys`, migration 0800; the user-facing page is [api.md](api.md)).

- **Token:** `loom_` plus 32 random bytes in base64url (48 characters). Only its SHA-256 (`api_keys.token_hash`, unique) and last four characters are stored; it is shown once, in the create answer. A malformed token is refused before the database; an unknown one is compared against a dummy hash in constant time.
- **Scopes:** `library:write`, `library:read` (`auth.ScopeLibraryWrite`, `auth.ScopeLibraryRead`). Routes opt in with `web.Scope(s)`, which implies `web.SignedIn()` and may be combined with it; it panics with `Public`, `Admin` or `Board`. A session holds every scope.
- **Principal:** `auth.Principal.KeyID` (non-empty for a key) and `Scopes`; `p.ViaKey()`, `p.Can(scope)`. A key principal is the owner's `UserID` and `Username`, always `RoleUser` (`IsAdmin()` is false), with no `SessionID`.
- **Verification** (`auth.BearerVerifier`, passed to `web.Authenticate`): only the `Bearer` scheme; any `Cookie` header with it is `400`; more than one `Authorization` header with a bearer is `401`; a bad, revoked or expired key, or a disabled owner, is `401`; 120 requests a minute per key and 20 invalid keys a minute per address (`clientip.LimitKey`) are `429` with `Retry-After`. Bearer requests skip `http.CrossOriginProtection` and get JSON errors on every path.
- **Management:** `GET /api/me/keys` → `{"keys":[Key]}` (revoked keys left out), `POST /api/me/keys {"name","scopes","expiresIn"?}` → `201 {"key":Key,"token"}`, `DELETE /api/me/keys/{id}` → `204`; at most 50 live keys per user (`409`). `Key` is `{"id","name","scopes","hint":"loom_…abcd","createdAt","expiresAt"|null,"lastUsedAt"|null,"status":"active|expired|revoked"}`. The settings section is the partial `_partials/settings-keys.html` (`{{template "settings.keys"}}`, with `js/settings-keys.js` and `css/settings-keys.css`); it links the userscript at `/userscript/loom.user.js`.
- **Revocation:** immediate. A SQLite trigger on `users` revokes every live key when `status` becomes `disabled`, audited `key.revoke_all` with `reason` `disabled`. A password change does **not** end keys (migration 0801 dropped that trigger, so a userscript keeps working); a user revokes their own keys in Settings › API keys. A migration that rebuilds `users` must recreate the disable trigger.
- **Use:** `last_used_at`/`last_used_ip` are batched in memory and flushed every 30 seconds and at shutdown; `key.use` is audited at most once per key per hour (`use_audited_at`). Audit actions: `key.create`, `key.revoke`, `key.revoke_all`, `key.use`.

## Permissions (M1)

A caller's role on a board is the highest of:

1. `owner` for a site admin;
2. `owner` for the project's owner (`projects.owner_id`);
3. their `project_members` role;
4. their `board_members` role;
5. `viewer` from a view-link grant, only when 1–4 give nothing.

Roles are `viewer < editor < owner`. A deleted board, or any board of an archived project, resolves to no access for everyone (`404` for signed-in callers). Go code asks `internal/access`:

- `Resolver.ResolveRequest(r, boardID) (Role, *Board, error)` reads the session principal and the `loom_view` cookie. M4 (`/m/*`) and M5 (`/u/*`) call this, or `ViewLinkFor(r, boardID)` plus `ResolveBoard`, for each board that references the asset. `Board.Guest()` is true when the role came only from a view link.
- `Resolver.UserRole(ctx, userID, boardID)` is the role a user's session would get.
- Callers compare with `Role.AtLeast`.

What each role can do:

| Action | viewer | editor | owner |
|---|---|---|---|
| Open the board, get a ticket (`r` = their role) | yes | yes | yes |
| Edit the doc | | yes | yes |
| Members, links, rename, delete the board | | | yes |
| Add boards to the project (project role) | | yes | yes |
| Rename, archive, manage members of the project (project role) | | | yes |

## Share links

`share_links` rows have a `kind` (`view` or `edit`), an optional `label` (at most 80 characters), an optional expiry (at most a year), and `revoked_at`. The token is 32 random bytes, base64url (43 characters). Only its SHA-256 is stored; the URL `<LOOM_PUBLIC_URL>/s/<token>` is returned once, by the create call. `GET /s/{token}` answers the same `404` page for a malformed, unknown, revoked or expired token, or one whose board is gone. It is rate-limited per client address (30 a minute), never logged with its path, and sent with `Referrer-Policy: no-referrer` and `Cache-Control: no-store`.

**View links** work for anyone, signed in or not. `/s/{token}` adds a grant to the `loom_view` cookie and redirects to `/b/{id}`.

- **One cookie, several boards.** `loom_view` holds a list of grants `{l: linkId, b: boardId, e: link expiry (unix s, 0 none), t: added}`. The newest 20 are kept, and a new grant for the same board replaces the old one. The JSON is sealed with AES-256-GCM (`auth.Sealer`, label `loom view cookie v1`, key from `LOOM_SECRET_KEY`), so it is signed and opaque.
- **Path-scoped.** The same value is set once for each path that serves board content: `/b/`, `/api/boards/`, `/api/unfurl/`, `/m/`, `/u/` and `/s/`. It is `HttpOnly`, `SameSite=Lax`, `Secure` on https, `Max-Age` 30 days, refreshed by every link opened. It never reaches `/`, `/api/projects`, `/admin` or `/settings`. (`__Host-` would force `Path=/`.)
- **A grant is only a claim.** Every request still checks the row: same board, `kind = 'view'`, not revoked, not expired. A grant outlives its link's expiry in the cookie on purpose, so the server can answer `403` rather than `401`.
- **Guests.** A caller whose only role comes from a grant is a guest: anonymous, or signed in with no role of their own. A guest's ticket carries `l` (not `u`), `r: "viewer"`, `n: "Guest"` and `c: tickets.GuestColor`. Its `se` is bounded by the link's expiry, so the socket closes at expiry, and the next ticket gets `403`.
- **What guests see.** The board page shows guests a "View only" badge and no project name or link back to the project. An anonymous guest's chrome has `a[data-guest-signin]`, to `/login?next=/b/{id}`.
- **Members drop the grant.** Someone with a role of their own on the board (after joining through an edit link, or opening either kind of link as a member) has that board's grant removed from `loom_view` (`ViewCookie.Remove`, on every path; the cookie is cleared when no grant is left). Opening a view link as a member adds no grant.

**Edit links** need a session, and loom has no sign-up, so the person may have no account at all.

- **Without a session.** `GET /s/{token}` answers `200` with `[data-edit-signin]`: "Edit “board” in project", that the link is for people with a loom account, `a[data-join-signin]` to `/login?next=/s/{token}` (which comes back to the Join page), and `[data-join-noaccount]`, "Don't have an account? Ask <project owner's display name> for an invite." When the request holds a working `loom_view` grant for the board, it also has `a[data-join-view]` ("Continue viewing", `/b/{id}`). Nothing about the view access changes. A `POST` without a session is still `401`.

- **Asking first.** `GET /s/{token}` never joins: it shows `form[data-form=join]`, "Join “board” in project, as an editor?", with `button[data-join]` (a `POST` to the same URL) and `a[data-join-cancel]` (home). So a crafted link or a prefetch can't add someone to a board. View links stay one click, because they grant nothing that outlives the link.
- **Redeeming.** If the user already has editor or owner on the board, nothing changes (the `GET` goes straight to the board). Otherwise the `POST` upserts their `board_members` row as `editor` with `via_link_id`. An explicit viewer keeps `prior_role = 'viewer'`.
- **Revoking.** Revoking the link deletes the rows it made. A row with a `prior_role` goes back to it.
- **Explicit roles win.** An owner's explicit change (`PUT …/members/{userId}`) clears `via_link_id` and `prior_role`, so the role no longer depends on the link.
- **Expiry acts like a revoke.** It stops new redemptions, and the members who joined through the link lose the role it gave them: a row with a `prior_role` goes back to it, any other row is deleted, and an explicit role (set after joining) is kept.
  - `internal/access` already ignores such a row once `expires_at` has passed, so no new ticket carries the role, even before the sweep. The home page's board list reads the row the same way (`access.BoardMemberRoleSQL`).
  - While the link is live, a member whose role rests on it gets tickets whose `se` is the link's expiry, so their socket closes at that moment (`4010`) and the next ticket carries what is left.
  - A sweep every minute rewrites the rows (audited as `link.expire`) and kicks each member it changed, by the rule below.
  - Redeeming another link over an expired, unswept row first applies the expiry.

**Kicks.** After every change commits, Go calls `POST /internal/docs/{id}/kick` for each board whose sockets are affected. It compares each affected user's role before and after: none left sends `{"userId"}` (4003), a different role sends `{"userId","newRole"}` (4012), and no change sends nothing.

| Change | Kick |
|---|---|
| View link revoked | `{"linkId"}` |
| Edit link revoked or expired | each member who joined with it, by the rule above |
| Someone with no role on a board gets one | also `{"linkId","newRole":"viewer"}` for each live view link of the board, because their open guest socket's ticket names the link, not them; guests reconnect once, and theirs comes back with the member role |
| Password changed | `{"userId"}` on every live board (every session is deleted; the browser that changed it gets a new one) |
| Password reset (`loom-server admin reset-password`; sessions are deleted) | `{"userId"}` on every live board |
| Sign-out, the user's last session | `{"userId"}` on every live board |
| Sign-out, other sessions still live | `{"userId","newRole"}` on every live board where they have a role, `{"userId"}` elsewhere: every socket fetches a new ticket, which the signed-out browser can't |
| SSO sign-in refused for leaving `LOOM_OIDC_ALLOWED_GROUPS` (sessions are deleted) | `{"userId"}` on every live board |
| SSO sign-in that changes the site role (`LOOM_OIDC_ADMIN_GROUPS`) | that user's role as it is now on every live board |
| Board member added, changed or removed | that user on that board |
| Project member added, changed or removed | that user on every board of the project |
| Board deleted | `{"all":true}` |
| Project archived | `{"all":true}` on each of its boards |
| User disabled (sessions are also deleted) | `{"userId"}` on every live board |
| Site admin promoted or demoted | that user on every live board, by the rule above |

Each call has a 3 s timeout, is retried with backoff when it fails, and is repeated once after the ticket window (see "Socket ticket"). A failure is logged and never fails the request.

## Members and links API (M1)

Every route answers JSON, with errors as `{"error":"Sentence."}`. Member routes answer with the whole updated list.

**Members** (board and project routes have the same shape):

- **Listing.** `GET /api/boards/{id}/members` returns `200 {"members":[Member]}`. The project owner comes first, then members by username.

  ```json
  {"id","username","name","role":"<effective>","boardRole":"viewer|editor|owner|''","viaLink":false,"projectRole":"<from the project or ''>","owner":false}
  ```

  `owner` is true for the project owner. Their role can't be changed or removed here (`409`). Project lists have `boardRole: ""`.
- **Adding.** `POST …/members {"user":"<username or email>","role"}` returns `201` with the list. It answers `404` when there is no active user by that name or email, and `422` for a bad role. A board add (not a project add) may carry `"notify": true`: while mail is on, the new member gets a message with the board's link, if they have an address, and the answer is the same either way (it never says whether they have one). Only a failure that is not about the address adds `"notifyError":"…"` to the `201` (the add itself stands). A notice counts as one share email against the hourly limit and is audited as `member.notify` (`{user, role}`). An email must be a whole address; it matches case-insensitively and nothing else (no prefixes). A miss stays a `404`: the `201`'s list shows a hit, so a uniform answer would hide nothing. Instead lookups are limited to 30 an hour per user (`429` with `Retry-After`); an add counts, hit or miss, and so does a `PUT` for someone not yet in the list. Site admins are exempt.
- **Changing.** `PUT …/members/{userId} {"role"}` returns `200` with the list. For someone not yet in the list it costs one lookup (see Adding).
- **Removing.** `DELETE …/members/{userId}` returns `200` with the list, or `404` when the user has no row.

**Links:**

- **Listing.** `GET /api/boards/{id}/links` returns `200 {"links":[Link]}`: links that are not revoked, newest first. Expired ones are included and marked. There is no token here.

  ```json
  {"id","boardId","kind":"view|edit","label","createdBy","createdAt","expiresAt"|null,"lastUsedAt"|null,"uses":0,"expired":false,"members":0}
  ```

- **Creating.** `POST /api/boards/{id}/links {"kind","label"?,"expiresIn"?: seconds, 0 or absent for never}` returns `201 {"link":Link,"url":"https://…/s/<token>"}`.
- **Emailing** (owners; `docs/email.md`). `POST /api/boards/{id}/links/{linkId}/email {"token","to":[address],"note"?}` sends the link to each address in a message of its own and returns `200 {"sent":n}`. `token` is the part of the URL after `/s/`, in the body so request logs never see it: the server stores only a fingerprint, so only the page that just made the link has it. The server finds the link by that token, requires it to be live and to be `{linkId}` on this board (`404` otherwise), and builds the URL itself, never from caller text. `422` for no address, a bad address (a bare `local@domain` only), more than 10 addresses or a note over 500 characters; `409` while mail is off; `503` when the send queue is full; `429` (with `Retry-After`) past 20 share emails an hour per user, counted per recipient and shared with member notices (recipients that could not be queued are not counted). It is audited as `link.email` (`{link, kind, to}`).
- `GET /api/boards/{id}/links` and the board members routes (`GET|POST|PUT|DELETE /api/boards/{id}/members…`; not the project ones) also carry `"mail": true|false`: whether the share dialog shows its email options.
- **Revoking.** `DELETE /api/boards/{id}/links/{linkId}` returns `204`.

**Boards and projects:**

- `PATCH /api/boards/{id} {"name"}` returns `200 {"id","projectId","name"}`.
- `DELETE /api/boards/{id}` returns `204` (a soft delete).
- `PATCH /api/projects/{p} {"name"}` returns `200 {"id","name"}`.
- `POST /api/projects/{p}/archive` returns `204`.
- `DELETE /api/projects/{p} {"name"}` returns `204`. The body must carry the project's current name (`422` otherwise), as the type-to-confirm dialog asks. It is a soft delete: `projects.deleted_at` (migration 0780) and `deleted_at` on every live board in it, and `archived_at` too when it was unset, so every live-project check leaves it out. Its boards answer `404` on `/b/`, the APIs and the internal API, its share links stop working, it leaves every list (archived ones included) and can't be restored. Every board's sockets get `{"all":true,"gone":true}` (`4004`). Audited as `project.delete`. The purge removes it for good (see "Deleted boards" under Media).
- `POST /api/projects/{p}/restore` returns `204`: the project and the boards it had (deleted ones stay deleted) resolve again, and its share links work again unless revoked or expired. `GET /?archived=1` lists the archived projects the caller may restore (`[data-archived-project-id]`, `[data-project-restore]`): their own, or all of them for a site admin.
- Site admins' home page also has "All projects" (`[data-admin-projects]`): every live project they are not already listed in, with its owner and boards (`[data-admin-project-id]`).

**Admin** (site admins only):

- **Listing.** `GET /api/admin/users` returns `{"users":[AdminUser]}`:

  ```json
  {"id","username","name","email","role":"user|admin","status":"active|disabled","hasPassword","createdAt","lastLoginAt"|null,"identities":[{"provider","username","email"}],
   "mfa":{"enabled","totp","passkeys":0,"recoveryLeft":0}}
  ```

- **Creating.** `POST /api/admin/users {"username","email"?,"password","admin"?}` returns `201 {"user":AdminUser}`. The password follows the login policy (at least 10 characters), and it is required while password sign-in is on. The password is temporary: the account gets `must_change_password` (migration 0250), and so does one made by `loom-server admin create-user` unless it is given `--keep-password`. The first-run `/setup` admin, SSO accounts and accounts without a password are never flagged, and the flag is ignored while password sign-in is off. Until the user changes it, every page answers `303` to `/password?next=<where they were going>`, and every other request (APIs included) answers `403` with `{"error":"Change your temporary password first."}`. Only `/password`, `POST /api/me/password`, `POST /logout`, `/static/` and `/healthz` work. `AdminUser` carries `"mustChangePassword"`.
- **Changing.** `PATCH /api/admin/users/{id} {"role"?,"status"?}` returns `200 {"user":AdminUser}`. An admin can't change themselves (`409`), and the last active admin can't be demoted or disabled (`409`). Disabling deletes the user's sessions and kicks their sockets.

**Invites** (M7, migration 0700, `internal/invites`; user docs in `docs/admin.md`):

- **Listing.** `GET /api/admin/invites` returns `{"invites":[Invite],"mail":bool}`, newest first. No token is returned.

  ```json
  {"id","kind":"link|email","email":"","role":"user|admin","next":"","createdBy","createdByName","createdAt","expiresAt"|null,"sentAt"|null,
   "usedAt"|null,"usedBy","usedByName","revokedAt"|null,"state":"pending|used|revoked|expired"}
  ```

- **Creating.** `POST /api/admin/invites {"kind"?:"link|email","email"?,"role"?:"user|admin","expiresIn"?:seconds,"next"?}`:
  - A link answers `201 {"invite":Invite,"url":"<LOOM_PUBLIC_URL>/invite/<token>"}`. The URL is shown only this once.
  - An email (`mail.InviteEmail`) is sent at once with `mail.SendNow`, bypassing the queue so a refusal is reported here, and answers `201 {"invite":Invite}`. Its invite expires in 7 days unless `expiresIn` says otherwise, and a refused send answers `502` and keeps no invite.
  - Refusals: `422` for a bad kind, role, address or expiry (more than 90 days), and for an email invite without an address. `409` for email while no sender is configured (`mail.Sender.Enabled()` is false), and for an address an account already has.
  - `next` is a relative path, passed through `web.SafeNext`, where the new user lands after redeeming. Nothing sets it yet; it is for invites to a board.
- **Revoking.** `DELETE /api/admin/invites/{id}` returns `204`, `409` when the invite is already used or revoked, and `404` when there is no such invite.
- **Tokens.** Tokens are 32 random bytes in URL-safe base64 (43 characters). Only their SHA-256 is stored.
- **Redeeming.** `/invite/{token}` is the public page:
  - It answers `410` for a token that is unknown, used, revoked, expired or malformed. All of them give the same answer.
  - A password redemption claims the invite with one conditional `UPDATE` in the transaction that creates the account and writes its audit entries. A refused form (`422`, or `409` for a taken username or address) leaves the invite unused.
  - An email invite's account gets the invite's address, verified. A link invite's address is only a pre-fill, never verified.
  - The session is a `password` one, recorded as method `invite`.
  - With `LOOM_PASSWORD_LOGIN=false`, the password form is refused (`403`) and only SSO is offered.
- **SSO.** `GET /invite/{token}/sso` carries the token in the signed OIDC state cookie (`oidcState.Invite`). At the callback, after the allowed-groups gate:
  - A known identity signs in and leaves the invite unused.
  - Otherwise the invite is claimed and an account is provisioned and linked, whatever `LOOM_OIDC_AUTO_PROVISION` says. Its role is the invite's unless `LOOM_OIDC_ADMIN_GROUPS` is set.
  - A claim that fails at the callback (revoked or used meanwhile) answers `410`.
  - `accounts.Invites` (`ClaimTx`, `UsedByTx`) is the hook, wired with `Accounts.SetInvites`.
- **Audit.** The actions are `invite.create`, `invite.send`, `invite.redeem` and `invite.revoke`. The new account adds `user.register` (`via: "invite"`).

**Audit log** (M7, indexes in migration 0710):

- **Reading.** `GET /api/admin/audit?actor=&action=&from=&to=&before=&after=&limit=` returns `{"entries":[AuditRow],"older":id|0,"newer":id|0}`, newest first, 50 by default and at most 200.
- **Filters:**
  - `actor` is a username, or `-` for entries with no actor. An unknown username gives no entries.
  - `action` is an exact action (`auth.login`) or a kind (`auth` or `auth.*`, a prefix up to the dot).
  - `from` and `to` are inclusive UTC dates (`YYYY-MM-DD`). Any other date format answers `422`.
- **Paging.** `before` and `after` are id cursors. `older` and `newer` are non-zero only when a matching entry lies beyond the page.

  ```json
  {"id","at","actorId","actor":"<username>|''","ip","action","target":"user:<id>|board:<id>|…","targetLabel":"@ann|<board name>|…","details":{}}
  ```

- **Writing.** Every entry is written with `accounts.AuditTx`, `Store.Audit`, or `accounts.Record(r, db, action, target, details)` for handlers without a transaction of their own.

**Admin panel** (M7):

- **Test email.** `POST /api/admin/mail/test` sends `mail.TestEmail` to the admin's own address with `mail.SendNow` (not queued) and answers `200 {"to"}`.
  - Refusals: `409` without a sender or without an address on the account, `502` when the send fails, `429` past 3 a minute.
  - Audited as `mail.test`.
- **Test discovery.** `POST /api/admin/sso/test` takes no input. It fetches the configured issuer's `/.well-known/openid-configuration` and answers `200 {"ok","url","via":"netguard|direct","issuer","endpoints":{},"error"?,"ms"}`.
  - A host that resolves only to public addresses, on port 80 or 443, goes through netguard. Any other issuer, as configured (Gitea on the LAN), goes through the OIDC client without redirects, with a 10 s timeout and a 1 MiB cap.
  - It answers `409` without SSO and `429` past 10 a minute, and is audited as `sso.discovery_test`.

**Settings:**

- `PATCH /api/me {"displayName"}` sets the display name (at most 64 characters; `""` means the username) and returns `200 {"name"}`.
- `POST /api/me/password {"current","new"}` returns `204`, deletes every session of the user (this one too) and sets a fresh session cookie on the browser that made the change, closes the user's sockets on every live board (`{"userId"}`; the current browser's own board tabs reopen on reload) and clears `must_change_password`. A copy of the old cookie is worth nothing afterwards. The new password must differ from the current one (`422`).
  - It answers `409` for an account without a password, `422` for a wrong current password or a weak new one, and `403` when password sign-in is off.
  - It is rate-limited to 5 per 15 minutes per user.

## CSP

- `default-src 'none'`
- `script-src <origin>/static/`
- `style-src <origin>/static/`
- `img-src 'self' data: blob:`
- `media-src 'self' blob:`
- `font-src 'self'`
- `connect-src 'self' <ws(s) origin>`
- `frame-src https://www.youtube-nocookie.com https://platform.twitter.com https://www.instagram.com`
- `form-action 'self'`
- `base-uri 'none'`
- `frame-ancestors 'none'`

Markup carries no inline styles, scripts or `on*` handlers. Canvas code positions elements through CSSOM only (`el.style.setProperty` and Preact's object `style`), never through `style="…"` strings.

`docs/testdata/ticket-vectors.json` holds fixed vectors: a secret, the expected internal bearer, and valid and invalid tickets. Go and sync must both pass them. Each verifier ignores `exp` when checking vectors, or pins its clock to 1899999000.

## Test hooks (stable selectors used by e2e)

| Selector | Owner | Meaning |
|---|---|---|
| `form[data-form=login]` with `input[name=username]`, `input[name=password]`, `button[type=submit]` | Go | Password sign-in |
| `a[data-oidc-start]` | Go | "Sign in with <name>" button, present only when OIDC is configured |
| `button[data-project-new]` opening `dialog#new-project-dialog` with `form[data-form=new-project] input[name=name]` | Go | Create project: the dialog's one submit button is Create, so Enter in the field creates |
| `[data-project-id] button[data-board-new]` opening the project's `dialog#new-board-{id}` with `form[data-form=new-board] input[name=name]` (inside `[data-project-id]`) | Go | Create board in that project: the last tile of the project's board grid (`li.pb-coll--new`), for project editors |
| `[data-project-id] li.pb-coll[data-board-item][data-board-id][data-board-name]` | Go | One board's card (kit CollectionCard): `.pb-coll__cover` holds `img[data-board-preview]` (`/b/{id}/preview?v={hash}`) once the board has a preview, else the kit's board stand-in (`--board`) for a board with nodes or the empty cover (`--empty`) for one without. `.pb-coll__badges` has the role badge when the user isn't an owner; `.pb-coll__meta` is the count (`N items`, or `empty`) and the last edit as `time[datetime]` |
| `button[data-user-menu]` (with `.loom-bar__user`, the username) opening `#user-menu[role=menu]`: `a[data-nav-settings]`, `a[data-nav-admin]` (admins), the theme switch, `form[action='/logout'] button[data-sign-out]` and `[data-version]` ("loom {version} · {commit}") | Go | Header user menu on every app page (signed in) |
| `#settings-signin [data-signin-row=password\|mfa\|sso]`, `[data-sso-state=linked\|unlinked\|off]`, `button[data-sso-link]`, `button[data-sso-unlink]`, `dialog#sso-proof` (`input[name=current]`, `input[name=code]`, `[data-sso-proof-go]`), `[data-sso-linked-notice]` | Go | Settings, Sign-in: one row per way in, and SSO link and unlink |
| `a[data-board-link][data-board-id]` | Go | Link to `/b/{id}` |
| `#canvas-root[data-board][data-role]` | Go | Canvas mount point. The page sets `data-role`; the canvas rewrites it whenever a ticket brings a different role (int-canvas), and the board chrome follows it |
| `#canvas-root[data-preview-stale]` | Go | Set for an editor when the board's preview is missing or older than its doc: the canvas draws one once the doc has loaded (see Board previews) |
| `#board-chrome a[data-board-back]` | Go | The way back to the project (or home). The canvas holds a plain click on it for up to 1.5 s while a preview is pending |
| `#board-chrome` | Go | Template-owned top bar (back link, board name, later the share button) |
| `.lc-viewport` | canvas | Pan/zoom surface; double-clicking empty space adds a note (editors) |
| `[data-node-id][data-node-type]` | canvas | One rendered node. Its world position is exposed as `data-x` and `data-y`, and its size as `data-w` and `data-h` (rounded ints, the live preview while a gesture runs). |
| `[data-note-editor]` | canvas | Editable text of a note (contenteditable or textarea) |
| `[data-caption=overlay|overlay-solid|below]` | canvas | A media or link node's note (caption), shown when it has text, with `data-caption-pos=bottom|top` on the overlays. Double-click it to edit (editors). `[data-caption-editor]` is its textarea while editing; focusing it is edit mode (presence shows "typing…"), and Escape leaves. `[data-caption-badge]` marks a node with a note at card level of detail. The node menu's caption actions are `[data-node-action=caption-add|caption-edit|caption-remove]`, the `Note style` group `[data-node-action=caption-style-overlay|caption-style-solid|caption-style-below]`, and the toggle `[data-node-action=caption-top]` (overlays) |
| `[data-conn-status]` | canvas | Text `connecting`, `connected`, `offline` or `forbidden` |
| `[data-tool=note]` | canvas | Toolbar "add note" |
| `[data-presence-cursor][data-user-id]` | canvas | A remote cursor in `.lc-overlay` (one per remote client sharing a cursor). `data-user-id` is the person's `user.id` as this socket sees it (guests keep their own `anon:<l>:<clientID>`; a guest viewer sees the hashed `p:…`/`anon:…` ids); the name label is inside. Its top-left is the pointer tip. Hidden (`[hidden]`) while the pointer is off screen. |
| `[data-presence-offscreen][data-user-id]` | canvas | The edge marker for a remote cursor that is off screen: a `button` in `.lc-overlay` (in its own layer; the cursor layer is the `aria-hidden` one), made the first time that cursor leaves the viewport and kept, `hidden`, while it is on screen. `data-user-id` matches the cursor's; `data-edge` is `top\|right\|bottom\|left`; the CSS var `--lc-pr-angle` is the arrow's direction (degrees clockwise from pointing right) from the marker centre toward the cursor. `title` and `aria-label` read "Sam is off to the right — click to go there"; a click glides the view to centre the cursor at its owner's zoom. None for hidden users, with "Show others' activity" off, or for clients not sharing; it fades and stops taking clicks with the cursor's idle fade. |
| `[data-presence-sel]` | canvas | A remote selection outline, with `data-user-id` and `data-presence-node` (the node id; not `data-node-id`, which marks rendered nodes only). A `[data-presence-badge=typing\|drag]` inside marks a node being edited or moved. |
| `[data-presence-avatar]` | canvas | One person in the avatar strip (all of a user's tabs collapse into one), with `data-user-id`; `data-muted` when every client of theirs has sharing off. Click to jump to and follow their view: the follower centres on the world point in `PresenceState.view.center` (the middle of their viewport) at their zoom, so screens of different sizes line up. |
| `[data-presence-toggle=show-others\|share-mine]` | canvas | The two activity switches (`input.pb-switch`), in the popover opened by `[data-presence-settings]` |
| `[data-tool=media]` | canvas | Toolbar "add media": opens a file picker (`input[type=file][data-media-input]`) |
| `[data-media-id]` | canvas | Inside a media node, once uploaded: the id `/m/{id}` serves. `data-media-state` is `uploading`, `ready`, `missing`, or `large` (an image with no thumbnail; its `[data-media-load]` button loads the original). |
| `[data-tool=library]` opening `[data-library-panel]` (`[data-library-search]`, one `button[data-library-tile][data-item-id][data-item-kind]` per item with `[data-item-used]`, `[data-library-close]`) | canvas | The Library panel: drag a tile onto the board, or click it to place it at the view centre |
| `[data-node-menu] [data-node-action=save-library]`, then a toast with `a[data-library-toast-link]` | canvas | Save to library, in the node menu of every node type |
| `a[data-nav-library]` (header), `a[data-nav-library-menu]` (user menu) | Go | Links to `/library` |
| `[data-library-item][data-item-id][data-item-kind]` with `[data-item-used]` ("Unused", "Used on N boards"), `[data-item-place]`, `[data-item-delete]`; `form[data-library-filters]` (`[data-library-search]`, `[data-library-kind]`, `[data-library-unused]`); `[data-library-empty=none\|filtered]`; `dialog#library-place-dialog` (`[data-library-place-board]`, `[data-library-place-go]`) | Go | The library page |
| `[data-view-only]` | Go | "View only" badge in `#board-chrome` (viewers and guests). It follows the live role: `js/board.js` watches `#canvas-root[data-role]`, which the canvas rewrites from every ticket, and adds or removes the badge (and the `.loom-chrome__role` label) without a reload. The canvas shows no badge of its own. |
| `button[data-share-open]` | Go | Share button in `#board-chrome`, opening `dialog#share-dialog`. Signed-in callers always get both; the button is `hidden` unless the live role is `owner` (`js/board.js`, as above) |
| `form[data-form=join]` with `button[data-join]`, `a[data-join-cancel]` | Go | An edit link's "Join … as an editor?" page (`GET /s/{token}`) |
| `[data-edit-signin]` with `a[data-join-signin]`, `a[data-join-view]` (with a view grant), `[data-join-noaccount]` | Go | An edit link opened without a session (`GET /s/{token}`) |
| `a[data-guest-signin]` | Go | An anonymous guest's Sign in on the board chrome, to `/login?next=/b/{id}` |
| `form[data-form=password-change]` with `input[name=current]`, `input[name=new]`, `button[data-password-logout]` | Go | `/password`: a temporary password is replaced before anything else works |
| `[data-mfa-step]` with `form[data-form=mfa-totp]`, `form[data-form=mfa-recovery]` (inside `details[data-mfa-recovery]`), `button[data-webauthn=mfa]` | Go | `/login/2fa`, the second sign-in step |
| `button[data-webauthn=login]` | Go | Sign-in page: "Sign in with a passkey" (shown once the browser has WebAuthn) |
| `#settings-2fa[data-mfa]` with `[data-mfa-state=totp-on\|totp-off\|passkeys-on\|passkeys-off]`, `[data-mfa-recovery-left]`, `[data-mfa-totp-setup]`, `[data-mfa-totp-remove]`, `[data-mfa-passkey-add]`, `[data-mfa-recovery-new]`, `[data-mfa-passkey-row][data-passkey-id][data-passkey-name]` with `[data-mfa-passkey-more]` opening `[data-mfa-passkey-rename]`, `[data-mfa-passkey-remove]`; `[data-mfa-required]` while `LOOM_REQUIRE_MFA` holds the session | Go | Settings, Two-factor authentication |
| `dialog#mfa-proof` (`input[name=current]`, `input[name=code]`, `[data-mfa-proof-passkey]`, `[data-mfa-proof-go]`), `dialog#mfa-totp` (`[data-mfa-qr]`, `[data-mfa-secret]`, `input[name=code]`, `[data-mfa-totp-confirm]`), `dialog#mfa-codes` (`[data-mfa-codes] li`, `[data-mfa-codes-done]`) | Go | Confirm it's you, TOTP setup, recovery codes shown once |
| `[data-user-row] [data-mfa-state=on\|off\|sso]`, `[data-user-mfa-reset]`, `dialog#mfa-reset-dialog` (`input[name=current]`, `input[name=code]`, `[data-mfa-reset-go]`) | Go | `/admin/users`: 2FA column and reset (the reset item is in the row menu) |
| `[data-admin-nav] [data-admin-section=overview\|users\|invites\|audit\|sso]` (`aria-current="page"` on the open one) | Go | The admin panel's section nav |
| `[data-user-row] [data-user-actions]` (opens the row's popover menu holding `[data-user-role]`, `[data-user-mfa-reset]`, `[data-user-status]`); `#new-user-dialog` with `[data-user-admin-choice]` (`label.pb-choice`), `[data-user-admin]`, `[data-user-admin-label]` | Go | `/admin/users`: row actions and the New user dialog |
| `[data-invite-new]`, `dialog#invite-dialog` (`[data-invite-kind]` only with SMTP, `input[name=email]`, `select[name=role]`, `select[name=expiresIn]`, `[data-invite-create]`, `[data-invite-url]`, `[data-invite-done]`); `[data-invite-row][data-invite-id][data-invite-state][data-invite-kind]` with `[data-invite-menu]`, `[data-invite-revoke]` | Go | `/admin/invites` |
| `form[data-form=invite]` (`input[name=username]`, `input[name=displayName]`, `input[name=email]`, `input[name=password]`, `button[data-invite-create]`), `a[data-invite-sso]` | Go | `/invite/{token}`: make the account |
| `form[data-audit-filter]` (`input[name=actor]`, `select[name=action]`, `input[name=from]`, `input[name=to]`, `[data-audit-apply]`, `[data-audit-clear]`); `[data-audit].pb-dt` (a kit TableTools table drawn from `script[data-audit-json]`) whose rows `tr[data-audit-row][data-action][data-actor]` have `td[data-k=at|actor|action|target|ip]` and the chevron `.pb-dt__exp`; an open row's `tr[data-audit-detail]` with `.pb-dl` label/value pairs and `details[data-audit-raw]`; `[data-audit-range]`, `[data-audit-newer]`, `[data-audit-older]` | Go | `/admin/audit` |
| `[data-admin-counts] [data-count]`, `[data-admin-mail=on\|off]`, `[data-mail-test]`, `[data-sso-status=on\|off]`, `[data-sso-callback]`, `[data-sso-test]`, `[data-sso-result]` | Go | `/admin` overview and `/admin/sso` |
| `input[data-archived-toggle]` (a kit Switch, "Show archived"), `[data-archived-project-id]` with `[data-archived-more]` opening `[data-project-restore]` and `[data-project-delete]`, `[data-admin-projects] [data-admin-project-id]` (a `tbody` per project) | Go | Home page: show archived projects (reloads with `?archived=1`), restore or delete one (owner or admin), and the admins' "All projects" table |
| `#share-dialog [data-member-add]`, `[data-member-add-role]`, `[data-member-add-btn]`, `[data-member-err]` | Go | Add a member by username or email |
| `#share-dialog [data-member-row][data-user-id][data-username][data-role]` with `select[data-member-role]`, `[data-member-remove]` | Go | One member |
| `#share-dialog select[data-link-kind]`, `[data-link-exp] input`, `[data-link-label]`, `[data-link-create]` | Go | New link |
| `#share-dialog [data-link-url]` | Go | The new link's URL, shown once |
| `#share-dialog [data-link-row][data-link-id][data-link-kind]` with `[data-link-revoke]` | Go | One link |
| `[data-project-id] [data-project-more]` opening the project menu: `[data-project-members]`, `[data-project-rename]`, `[data-project-export]`, `[data-project-archive]`, `[data-project-delete]`; `li[data-board-item]` with `button.pb-coll__menu[data-board-more]` (outside the card's title link) opening `[data-board-rename]`, `[data-board-delete]` | Go | Home page owner tools. Menu items are hidden until their menu is open: click the "more" button first |
| `[data-tool=<id>]` | canvas | A toolbar button added with `registerTool` |
| `.lc-node.is-selected`, `[data-locked]`, `[data-rot]` | canvas | Selection state, a lock, and rotation in degrees (absent when 0) on a node |
| `[data-selection-frame] [data-handle=nw\|n\|ne\|e\|se\|s\|sw\|w\|rot]` | canvas | Resize and rotate handles (editors; none while any selected node is locked). The `rot` knob is a filled disc above the frame; drag it to rotate (Shift snaps to 15°) |
| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text\|front\|back\|duplicate\|lock\|delete\|more]` and `[data-color=<paper>]` swatches. Unless a selected node is locked it also holds the rotate group `[data-action-group=rotate]`: `[data-action=rotate-ccw\|rotate-cw]` turn the selection 15° (as Mod+[ and Mod+] do), and `[data-action=rotate-reset]` shows the shared angle ("Mixed" when they differ) and straightens the selection to 0°. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans\|serif\|mono\|hand]` and `[data-size=14\|17\|23\|32]` (`aria-checked` on the current ones). Per-type actions are `[data-node-action=<id>]`, and a grouped one sits inside `[data-action-group=<group>]` |
| `[data-context-menu]` | canvas | The right-click menu (editors). Items carry the same `data-action` or `data-node-action` ids |
| `[data-board-menu-button]`, `[data-theme-option=paper\|darkroom\|blueprint\|riso]`, `[data-bg-option=<bg>]` | canvas | Board menu (editors): theme, then background. `role=menuitemradio`, `aria-checked` on the current ones |
| `[data-board-setting=link-show][data-board-setting-option=post\|media\|personal]` | canvas | Board menu: the default layout of new link cards (`meta.linkShow`; `personal` clears it, so each editor's own default applies) |
| `[data-link-tile=<i>]`, `[data-link-more]`, `[data-link-play]`, `[data-link-live]` | canvas | Link card grid tiles, the "+N" overlay, a video's play button, the live-post tag |
| `[data-link-carousel][data-index][data-count]` with `[data-link-slide=<i>]`, `[data-carousel-prev]`, `[data-carousel-next]`, `[data-carousel-dot=<i>]`, `[data-carousel-count]` | canvas | Link card carousel (media layout) |
| `[data-prefs-links-form] input[name=linkShow]` | Go | Settings, Link cards (`_partials/prefs-links.html`) |
| `#settings-keys` with `[data-keys-new]` (and `[data-keys-preset=userscript]`), `dialog#keys-dialog` (`input[name=name]`, `input[name=library][value=write|read|both]`, `select[name=expiresIn]`, `[data-keys-create]`), `[data-keys-once] [data-keys-token]`, `[data-key-row][data-key-id][data-key-status]` with `[data-key-name]`, `[data-key-used]` or `[data-key-unused]`, `[data-keys-revoke]`; `a[data-keys-userscript][href="/userscript/loom.user.js"]` | Go | Settings, API keys (`_partials/settings-keys.html`) |
| `.lc-viewport[data-bg]` | canvas | The board background preset in use |
| `.lc-board[data-theme]`, `.lc-viewport[data-pattern=dots\|grid\|lines\|plain]` | canvas | The board theme in use (`meta.theme`), and the pattern it draws for `meta.bg` |
| `[data-edge-id][data-from][data-to]` | canvas | One drawn edge: a hidden element in `.lc-edges` (the line itself is painted on the edge canvas, `.lc-edgecanvas`). Also `data-from-anchor`/`data-to-anchor` (as stored), `data-from-side`/`data-to-side` (as routed), `data-color`, `data-dash` (present when dashed), `data-head=arrow\|none`, `data-curve=curve\|straight\|sketch`, the end points in world px as `data-x1 data-y1 data-x2 data-y2` and the curve midpoint as `data-mx data-my` (rounded, the live preview during a drag). `.is-selected` when selected |
| `[data-edge-label=<edge id>]`, `[data-edge-label-editor]` | canvas | An edge's label (shown when not empty) and its inline editor |
| `[data-connector=n\|e\|s\|w][data-connector-node=<id>]` | canvas | Connector dots on the hovered (or the one selected) node, editors only. Drag one to another node to connect, or to empty board for a new note. While the rotate knob shows, `n` is hidden |
| `[data-edge-menu=<edge id>]` | canvas | The node menu for a selected edge (it is also `[data-node-menu]`): `[data-edge-color=ink\|red\|blue\|mint\|yellow\|slate]`, `[data-edge-curve=curve\|straight\|sketch]`, `[data-edge-action=head\|dash\|reverse\|label\|delete]` |
| `[data-edge-end=from\|to][data-edge-id]` | canvas | The ends of the selected edge; drag one onto another node to reattach |
| `[data-wire]`, `[data-wire-target]` | canvas | The edge being drawn or reattached, and the outline of the node it would attach to |
| `[data-guide=x\|y]` | canvas | A snap guide line, shown while a move or resize snaps |
| `[data-tool=arrow]` | canvas | The Arrow tool (key A): press a node, then click or drag to another. `aria-pressed` while active |
| `dialog[data-shortcuts]`, `[data-help]` | canvas | The keyboard shortcut sheet (opened with `?`) and its button |
| `[data-zoom=fit\|minimap]`, `[data-minimap]` | canvas | Zoom to fit, the minimap toggle, and the minimap itself |

Canvas notes for e2e:
- **`[data-conn-status]`.** It reads `forbidden` for both 4003 and 4004, and for a ticket `403`/`404`; only those four words are allowed. A kit `.pb-notice` says which case it was.
- **Selecting and editing.** A click on a note selects it. A second click on a selected note, a double-click, or Enter puts it in edit mode.
- **Typing.** Focusing `[data-note-editor]` by any means enters edit mode, so Playwright `fill()` and `focus()` + `type()` work directly.
- **Leaving the editor.** Escape leaves the editor and keeps the selection, so Delete then removes the note.
- **`[data-tool=note]`.** It adds a note in the middle of the view and focuses its editor.
- **Viewers.** The toolbar shows only tools registered with `editorsOnly: false` (none in M1), and the editor is `readonly`.

## Media (M4)

**Upload.** `POST /api/boards/{id}/media` takes the file itself as the request body (not a form; `multipart/form-data` gets `415`). Its original name goes in the `X-Filename` header, percent-encoded (`encodeURIComponent`), never in the query, because proxies log query strings. The client's `Content-Type` is ignored.
- `201` with `{"id","kind","mime","size","w","h","name","url":"/m/{id}","thumb":"/m/{id}/thumb"|""}`.
- `400` for an empty or interrupted body, `401`/`403`/`404` as for any board route, `413` when the file passes `LOOM_MAX_UPLOAD` or the board's media would pass `LOOM_MAX_BOARD_BYTES`, and `429` (with `Retry-After`) past 120 uploads a minute per user.

**Kinds.** The server classifies the first 512 bytes by magic number, and never by the name or the declared type:
- `image`: PNG, JPEG, GIF and WebP whose header also decodes. `w`/`h` are the displayed size, after JPEG EXIF orientation.
- `video`: MP4 (ISO brands such as `isom`, `mp41`, `mp42`, `avc1`) and WebM.
- `audio`: MP3, AAC (ADTS), M4A, Ogg (Vorbis or Opus), WAV and FLAC.
- `file`: everything else, including SVG, HTML, Matroska, QuickTime and HEIC. Its `mime` (from `http.DetectContentType`, or `image/svg+xml`) is a label for the card only.

`w` and `h` are `0` for everything but images. The canvas sizes video from `loadedmetadata`.

**Thumbnails.** Every image has a `thumb` URL. An image larger than 512 px on its long side gets a thumbnail that fits a 512 px box. It is a JPEG, or a PNG when the image has transparency; a GIF's is its first frame. A smaller image has none, and `/thumb` serves the original. So does a WebP the server can't decode (an animated one) within 40 MP and 16 MiB. An image with no thumbnail beyond that, too large to decode (over 40 MP, or over about 160 MB of decoded pixels, as a 16-bit PNG over 20 MP), too costly (a JPEG with more than 100 scans, or whose scans decode more than 16 times its blocks), or whose decode failed or ran past 20 s, gets `404` with `X-Loom-No-Thumb: large` on `/thumb`, never the original; the canvas then shows a "large image" card that loads `/m/{id}` on a press. Such an image keeps no thumbnail for good, also when the same bytes are uploaded again. Other kinds have `thumb: ""`, and `/thumb` is a plain `404`. At most two thumbnails decode at once, server-wide; waiting for a slot ends with the request.

**Serving.** `GET /m/{id}` and `GET /m/{id}/thumb` need viewer or above on the media's board. Anyone else, signed in or not, gets a plain `404`, never a sign-in redirect.
- Responses carry `Content-Security-Policy: sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'`, plus `X-Content-Type-Options: nosniff`, `Cross-Origin-Resource-Policy: same-origin`, `X-Robots-Tag: noindex` and `Referrer-Policy: no-referrer`.
- Only the image, video and audio types above are `inline`, with their own type. Everything else, and anything requested with `?download=1`, is `attachment` as `application/octet-stream`, with a cleaned `filename` (and `filename*` for non-ASCII names).
- `Range` requests are supported. The `ETag` is the sha256 (`"<sha>"`, or `"<sha>.t"` for a thumbnail), and `Cache-Control` is `private, max-age=86400`.

**Copy.** `POST /api/media/{id}/copy?to={boardId}` needs editor on both boards. It answers `201` with the same JSON for a new row on the target board that shares the blob. A source the caller can't see is `404`, and a target they can't edit is `403`. The canvas calls it when nodes are pasted across boards.

**Storage and GC.** Blobs live once per sha256 at `files/media/<sha[0:2]>/<sha>`, with `<sha>.thumb` beside them. Rows (`media`, migration 0400) are per board and count toward its quota in full. Sweeps run hourly:
- A row is marked `orphaned_at` when a snapshot written after the row was created (`board_docs.snapshot_at`) leaves it out of `doc_refs`. The mark is cleared if it comes back (undo).
- A row orphaned for 7 days and at least 24 h old is deleted, after `POST /internal/docs/{id}/flush` and a fresh look at `doc_refs`. If the flush fails, the board's rows wait for the next sweep.
- The blob goes when no row has its sha. Media on soft-deleted boards is left alone by these sweeps.
- **Deleted boards.** Once a board has been deleted (`deleted_at`) for `LOOM_DELETED_BOARD_RETENTION` (default 30 days; `0` never), an hourly purge (`internal/purge`) deletes the `boards` row, and by cascade its `board_docs`, updates, `doc_refs`, share links, members, `unfurl_boards` and `media` rows. It runs under the media blob lock, and then unlinks every blob no other row uses. The unfurls that board showed are deleted, with their `unfurl_assets` files, when no other board shows them. Boards of an archived project are not deleted, so they are kept. A deleted project's boards are purged the same way, and then the `projects` row itself (with its `project_members`, by cascade) once it has been deleted that long and no board is left in it.

**Canvas.** A media node's `data` is `MediaData`:
- While an upload runs, the uploader inserts a placeholder whose `mediaId` is `""` and which carries `name` and `mime`. Other clients show it as "uploading".
- On success the node gets the real `mediaId` and `type` (the server's `kind`), and is resized to the media's aspect ratio. On failure it is removed.
- `MediaData.size` (bytes, added in M4) is copied from the upload answer so file and audio cards can show it without a request.

## Board previews

Each board's card on the projects page (a kit CollectionCard) shows the board's last state as its cover.

- **Drawn by the canvas.** An editor's canvas redraws the whole board from the store onto a 640 × 400 canvas (`web/canvas/src/preview/`): fitted with a 24 px margin, never scaled past 0.6; the board's ground and pattern; edges; notes as their paper with their first lines of text, in their font; images as their `/m/{id}/thumb`; link cards as their preview's same-origin image, else their title; video as a dark card with a play mark. Colours and fonts are read from the live board, so the theme and the light/dark setting the editor sees are what the card shows. Only same-origin images are drawn, so the canvas is never tainted.
- **When.** Every local transaction (not remote updates) marks the preview dirty. 1.5 s after the first unsent change the canvas draws it and sends it (later changes ride along), at most once every 6 s. Uploads under 60 KiB go with `keepalive`, so leaving the page never cuts one off. On `pagehide` or when the page is hidden, anything unsent, or still being drawn, is drawn at once with the images loaded so far and sent with `keepalive` (a JPEG under 60 KiB). A plain click on `a[data-board-back]` waits for a pending preview (up to 1.5 s) before it navigates. Every upload also sets `sessionStorage["loom:preview-sent:{boardId}"]` (a timestamp); on `pageshow` the projects page (`js/home.js`) takes those under a minute old, asks `HEAD /b/{id}/preview` for the current `ETag` (up to five tries, 0.7 s apart) and swaps the card's cover when it changed, because the page the browser's Back shows can predate the upload. A board with nothing on it sends `DELETE` instead, so its card shows the kit's empty cover. Viewers and guests never send.
- **Stale previews.** The board page sets `#canvas-root[data-preview-stale]` for an editor when there is no preview or `board_docs.last_seq` has moved past the preview's `doc_seq` (an edit from another client, a library placement, an import). That canvas sends one 1.5 s after the doc has loaded.
- **Upload.** `PUT /api/boards/{id}/preview` takes the image itself as the body (PNG, JPEG or WebP by its bytes, up to 512 KiB, 16 × 10 to 1280 × 1280 px), with `X-Loom-Items: <node count>`. Signed-in board editors only: `401` signed out, `404` for a board the caller cannot see, `403` for viewers, `415` for another type, `413` past the size, `422` for one that won't decode or is out of range, `429` (`Retry-After`) past 20 a minute (burst 10) per user and board. The server decodes it under media's caps, crops it to 16:10, scales it to 640 × 400 on white and stores its own JPEG (quality 84) with a hash (16 hex characters of its sha256), the doc's `last_seq` and the item count (`board_previews`, migration 0830). The upload is never kept. `DELETE` removes it (`204`, also when there was none).
- **Serving.** `GET /b/{id}/preview?v={hash}` needs viewer or above on the board; anyone else, and a board with none, gets a plain `404`. It is `image/jpeg` with the raw-content headers; with the current `v` it is `private, max-age=31536000, immutable`, otherwise `private, no-cache`.
- **The card.** The projects page lists each board with `board_previews.hash`, and its count: the preview's `items` while the preview is newer than the stored projection (`board_docs.snapshot_at`), else the projection's node count. The date is the later of the board row's and its doc's `updated_at`, and boards are listed newest first by it.
- **Lifetime.** The row cascades with its board, so a purged board loses it. Export and import leave previews out; the first editor to open an imported board draws one.

## Export and import (M6)

The archive format is specified in `docs/export-format.md`; this is the HTTP side.

- **Export.** `GET /api/projects/{p}/export` needs owner on the project (the project's owner, an `owner` member or a site admin). Others get `404` (no role) or `403` (editor or viewer), anonymous callers `401`. It flushes every board through the sidecar first, and answers `503 {"error":"Sync service unavailable; export would miss recent edits."}` when a board has updates newer than its snapshot and the flush fails. All checks run before the first byte; then `200 application/zip`, `Content-Disposition: attachment; filename="loom-export-v1-<slug>.zip"`, streamed. A failure after that aborts the connection rather than end a truncated zip. `?include=permissions` adds members and share-link metadata. Emails in the manifest: the exporter's own, plus, when a site admin (or the CLI) exports, those of the project's owner and project and direct board members; nobody else's. `?check=1` runs the same checks and answers `204` with no body (the page calls it first so errors become a toast, then downloads through a plain link).
- **Import.** `POST /api/import` (any session) takes the zip as the body (`application/zip` or anything but multipart), or `multipart/form-data` with the zip in the `file` part. It answers `201`:

  ```json
  {"project":{"id","name","slug","url":"/#p-{id}"},"boards":[{"id","name","url":"/b/{id}","source":"<id in the export>"}],
   "media":n,"unfurls":n,"authors":{"matched":n,"unmatched":n},
   "members":[{"board":"<new board id or ''>","username","displayName","role","local":{"id","username"}|null,"added":false}],
   "links":[LinkMeta]}
  ```

  `413` past `LOOM_MAX_IMPORT`; `422` for anything that is not a valid export (`"This file is not a loom export."`, `"Export format N is newer than this server supports."`, or `"This export can't be imported: <why>."`); `503` when the sidecar can't encode the boards. Authors and members match by email only, and only an active account that is the importer or already shares a project with them; every other member has `local: null` ("invite manually"), whether or not the address has an account here. Members are only offered unless `?addMembers=1`, which adds the matched ones with their exported role. Previews the import creates are private to its boards (`unfurls.imported = 1`, never found by URL, never refreshed in place). Share links are never re-created.

Test hooks: `[data-project-id] [data-project-export]` opens `dialog#export-dialog` (`[data-export-perms]` checkbox, `[data-export-download]`); `[data-import-open]` opens `dialog#import-dialog` (`input[data-import-input]`, `[data-import-members]`, `[data-import-progress-value]`, `[data-import-result]`, whose success notice is `[data-import-done][data-project-id]` with one `a[data-import-board][data-board-id]` per board).

## Avatars

A user may upload one picture (migration 0750, table `user_avatars`; `internal/avatars`).

- **Upload.** `POST /api/me/avatar` takes the image itself as the body: PNG, JPEG, WebP or GIF up to 5 MB (`413` above, `415` for anything else, `422` for an image that will not decode or passes the caps, `429` with `Retry-After` past 5 quick uploads, then 10 a minute; only real images spend that budget). The type comes from the bytes, never from `Content-Type` or a name. The decode uses the media thumbnailer's caps (`media.DecodeCapped`: 40 megapixels and about 160 MB of decoded pixels, and the JPEG scan guard), applies the EXIF orientation, takes the first frame of a GIF, crops the central square and stores it at 256 px and 64 px, as PNG when it has transparency and JPEG when it does not. The original is never kept. The answer is `{"avatar":{"url":"/avatars/{id}/64?v={hash}","url256":"/avatars/{id}/256?v={hash}","hash"}}`; `hash` is 16 hex characters of the sha256 of the 256 px image. `DELETE` answers `204` (also when there was none). Both write one audit row each time something changed: `user.avatar_set` and `user.avatar_remove`, target `user:{id}`.
- **Serve.** `GET /avatars/{userId}/{size}` needs a session (a guest never gets avatar URLs). `404` for an unknown user, no avatar or another size. The raw-content headers apply (`nosniff`, sandbox CSP, same-origin resource policy). A request with `v` equal to the current hash is `Cache-Control: private, max-age=31536000, immutable`; any other `v`, or none, is `private, no-cache` and answers `304` to a matching `If-None-Match`.
- **Where the URL goes.** The ticket's `a`, `user.avatar` in the ticket answer and `data-user` carry the 64 px URL ("" for none), so awareness does too; the sidecar keeps it for members and clears it for guests (see Guests see collaborators anonymised). Member lists (`GET /api/{boards,projects}/{id}/members`) carry `avatar` the same way, omitted when empty. The URL changes with the picture, but a socket keeps the identity of its ticket: other people see a new picture when its owner next reconnects or reloads. The canvas only puts a URL into an `img` when it matches `/avatars/{16 base32}/{64|256}?v={16 hex}`, and falls back to initials when it fails to load.
- **Templates.** `{{template "user.avatar" (dict "Name" .Name "Avatar" .Avatar "Size" 28)}}` renders the kit avatar, with the picture when `Avatar` is a URL. `{{template "settings.avatar" .}}` is the Photo panel of the settings Profile section: the kit AvatarEditor (`div.pb-avfield[data-avatar-edit]`, PNG, JPEG or WebP up to 5 MB, `data-size="512"`), showing `.Site.UserAvatarLarge`. The header's user menu passes the signed-in user's own picture as `.Site.UserAvatar`; both are filled per request in `internal/app` from `avatars.Own`.
- **Settings.** `js/avatar-settings.js` answers the field's `pb:avatar` events. `save` POSTs the kit's re-encoded `blob` (the cropped square, 512 px, camera metadata gone) and settles with `pb:saved {url: url256}`; `remove` sends `DELETE`. Every failure settles with `pb:error {message}`, the server's sentence. `restore` (Undo after Remove): the server keeps no original, so before the `DELETE` the page fetches the 256 px picture it was showing and keeps the bytes in memory; Undo POSTs them as a new upload (the same pixels, re-encoded, so usually a new hash). After a reload, or if that fetch failed, Undo answers `pb:error`. `data-avatar-sync` updates the header avatar live.

## Userscript

`internal/userscript` serves `GET /userscript/loom.user.js` (public, also to a session that must change its password): the embedded `loom.user.js.tmpl`, rendered once at start with this instance filled in. User docs: `docs/userscript.md`.

- **Headers.** `Content-Type: text/javascript; charset=utf-8`, `Content-Disposition: inline; filename="loom.user.js"`, `Cache-Control: no-cache` and an `ETag` (a matching `If-None-Match` is `304`). The URL ends in `.user.js`, which Violentmonkey and Tampermonkey offer to install.
- **Metadata.** `@name loom: send to library`. `@namespace`, and the origin of `@downloadURL` and `@updateURL` (both this URL), are the origin of `LOOM_PUBLIC_URL`; `@connect` is its host name. `@match` `https://x.com/*`, `https://twitter.com/*` and `https://www.instagram.com/*`. `@grant GM_xmlhttpRequest, GM_getValue, GM_setValue, GM_registerMenuCommand, GM_notification, GM_openInTab`: `GM_openInTab` is an addition to the first library contract, because "Open my loom library" runs from the manager's menu, where `window.open` is popup-blocked (it remains the fallback). `@version` is `internal/version.Version` for a release, and `0.0.0.<UTC start time as yyyymmddhhmmss>` for any other build, which sorts below every release.
- **Templating.** Plain string replacement, never `text/template`. Metadata values keep only printable ASCII without spaces, so nothing can add a metadata line or end the comment. The script's one copy of the origin is a JSON string literal (`const LOOM = "…";`, with quotes, `<`, `>`, `&`, controls, U+2028 and U+2029 escaped).
- **Behaviour.** The key is `GM_setValue("loomKey")`, set from the "Set loom API key" menu command or a prompt on the first click. A click sends `POST {origin}/api/library/items` with `{"url": permalink}`, `Authorization: Bearer <key>`, `Accept` and `Content-Type: application/json`, and `anonymous: true` (no cookies: a cookie next to a bearer is refused). "Test connection" sends `GET /api/library/items?limit=1`. Nothing else is ever sent. The permalink is `https://x.com/{user}/status/{id}` from the post's own time link (`a[href*="/status/"] time`, skipping a quoted post's card), or `https://www.instagram.com/{p|reel}/{code}/` from the post's time link, the address bar in the post modal, or a grid tile's link (a username prefix and `/reels/` are normalised). It is read again at click time, since both sites recycle post nodes. Labels: `201` saved ✓, `200` in library ✓, `401` bad key, `403` no access, `413` library full, `422` can’t save, `429` slow down, and no answer offline or timed out.
- **Placement.** On X the pill is positioned, never in flow: over the top-right corner of the post's own media box (`.loom-pill--xm`; the positioned box around its `tweetPhoto`s or `videoPlayer`, never inside a photo link; the first photo's frame when the photos scroll sideways), or, without media, in the header row left of Grok and ⋯ (`--xt`). A quoted post's media doesn't count. Hidden, it has `pointer-events: none`, so clicks reach the photo under it. On Instagram it sits in the action row (`--ig`) or a grid tile's top-left corner (`--tile`); X media and tiles also carry `--over`, the translucent dark style.
- **Test hooks.** Each pill is `button.loom-pill` (with `.loom-pill--xm`, `--xt`, `--ig` or `--tile`), with `data-state="saving|saved|error"` once clicked and `data-loom-dark` on a dark site.

## Library

Each signed-in user has a personal library (`internal/library`, migrations 0810–0829, user docs in `docs/library.md`): links, files and notes saved to place on any board they edit. Items are strictly the owner's. Another user, a guest or a key of someone else's gets `404` for an item, its file and its preview. Only `POST` and `GET /api/library/items` take a key; every other library route answers a key `403` ("API keys can't use this route.", see API keys).

- **Create.** `POST /api/library/items` takes `{"url": "https://…"}` or `{"node": NodeJSON, "fromBoard": "<id>"}`. It accepts a session, or a key with `library:write` (`web.Scope(auth.ScopeLibraryWrite)`). The `node` form is session only: a key gets `403`. It needs viewer or above on `fromBoard`, and is `404` otherwise.
  - **A URL** goes through `unfurl.Classify` (`422` "That isn't a web link loom can preview.") and is fetched at once, through the unfurl fetcher and netguard, into a *private* preview the item owns. That is an `unfurls` row with `imported = 1` and `url_key` `lib:<id>`, which no lookup by URL finds and no refresh changes. A failed fetch still makes a plain card. The same canonical URL again (`library_items.url_key`, per user) answers `200` with the existing item.
  - **A node** is kept whole (`library_items.node`) without `x`, `y`, `z`, `by` and `at`. Unknown `data` keys and `caption` (at most 2000 characters) are kept, so a caption and its layout travel both ways.
    - A media node's `data.mediaId` must be a media row of `fromBoard` (`404` otherwise). The item takes its own reference to the blob (`library_media`).
    - A link node's preview is copied (files included) when `fromBoard` shows it, else the URL is fetched afresh. Its `data.show` is dropped.
  - **Answer:** `201` (`200` for an existing link) `{"id","kind":"link|image|video|audio|file|note","title","thumb","source":"x|instagram|youtube|web|board","url","createdAt","boards","text","size","mime"}`.
    - `thumb` is `/u/{asset}` for a link or `/library/m/{id}/thumb` for an image, and `""` otherwise.
    - `boards` is the number of live boards it was placed on.
    - `text` is the caption, or a note's text up to 280 characters.
  - **Errors:** `400` for a body with neither form, a node of no known type, or bad JSON. `413` "Your library is full: it would pass …" (see Quota). `429` with `Retry-After` past the unfurl rate (30 fetches a minute per user).
- **List.** `GET /api/library/items?cursor=&q=&kind=&unused=1&limit=` accepts a session or a key with `library:read`. It lists the newest first: `{"items":[…],"next":"<cursor>"|""}`.
  - `q` matches every word, case-insensitively, against the title, URL, caption, note text and file name.
  - `kind` is one of the kinds. `unused=1` lists items placed on no live board. `limit` is 1–100 (default 50).
  - A bad `kind`, `limit` or `cursor` is `400`.
- **Delete.** `DELETE /api/library/items/{id}` (session) answers `204`. The item's file reference goes under the media blob lock, and the blob is unlinked when no media row and no other item has its sha. Its private preview is collected at once unless a board shows it (the usual unfurl reference rules); placed copies stay.
- **Place.** `POST /api/library/items/{id}/place {"board"}` is session only. It needs editor on the board: `403` for a viewer, `404` for no access or an unknown board.
  - **Media:** a new media row on the board shares the blob, like `POST /api/media/{id}/copy`, within `LOOM_MAX_BOARD_BYTES` (`413`).
  - **Link:** the board gets an `unfurl_boards` row for the item's preview. It needs room for the preview's assets when the board doesn't already show it (`413`). The node's `data.unfurlId` is the preview and it carries no `show`.
  - **Note:** the node as saved.
  - It answers `200` with the NodeJSON without `x`, `y` and `z`, with `by` (the caller) and `at` (now). It records the board (`library_placements`).
  - **Canvas:** the canvas centres the node on the drop point or the view centre and puts it on top. It sets a link's `show` from `meta.linkShow`, then the person's preference, then `"post"`, and a link without a size takes its provider's default. The item stays in the library and can be placed again.
- **Files.** `GET /library/m/{id}` and `/library/m/{id}/thumb` (session) serve an item's file to its owner with the `/m/` rules and headers. Everyone else gets a plain `404`. `GET /u/{asset}` also serves a library preview's assets to the item's owner, without any board.
- **GC.** Items live until they are deleted. `library_items.unfurl_id` counts as a reference in the unfurl GC and in the board purge's `Collect`. `library_media` rows count as users of a blob in every media sweep, purge and rollback (`shaInUse`).
- **Quota.** `LOOM_MAX_LIBRARY_BYTES` (default 2 GiB) per user covers the sizes of the items' files and of their private previews' assets. A file shared with boards counts in full on each side.
  - It is checked before a fetch: a full library is `413`, and the space left caps what the fetch re-hosts, so a link saved into a nearly full library keeps its text without the assets that don't fit.
  - It is checked again in the insert's transaction, for items that take space.
- **Page.** `GET /library` is the kit MediaList of the user's items, with a StorageBar, a search, a kind filter, the Unused filter, Older and Newest pages, Delete (confirmed) and "Place on a board…". That last one is a dialog of the boards the user edits, which goes to `/b/{board}#library-place={id}`. Once the canvas there has synced, it places the item at the view centre and clears the fragment.
- **Canvas.** The Library panel is `registerTool` plus `registerOverlay`, for editors. A tile drag carries only `application/x-loom-library-item`, which the panel claims in the capture phase, so no other ingest handler sees it. "Save to library" is a shared node action (`registerNodeAction` in `nodes/registry.ts`, rendered by `NodeMenu` after the type's own actions) on every node type once its media has uploaded.

## Ids and migrations

- **Ids:** user, project, board, link and media ids are 16 lowercase base32 characters from crypto/rand. Doc node and edge ids come from `docschema.newId()`.
- **Migrations:** each milestone owns a range of numbers in `internal/db/migrations/`:

  | Range | Milestone |
  |---|---|
  | 0100–0199 | M0: core, users, sessions, identities, audit, projects, boards, board_docs |
  | 0200–0299 | M1: members, share_links, users.display_name |
  | 0300–0399 | MFA: webauthn_credentials, user_totp, recovery_codes, auth_challenges, users.webauthn_id, sessions.method |
  | 0400–0499 | M4: media, doc_refs usage |
  | 0500–0599 | M5: unfurls |
  | 0600–0699 | M6 |
  | 0700–0749 | M7 admin: invites (0700), audit filter indexes (0710) |
  | 0750–0799 | M7 (0750–0759: avatars, user_avatars; 0760: user_prefs) |
  | 0800–0809 | API keys: api_keys and its revoke triggers (0800) |
  | 0810–0829 | Library |
  | 0830–0839 | Board previews: board_previews (0830) |

## Environment

| Variable | Service | Default | Notes |
|---|---|---|---|
| `LOOM_PUBLIC_URL` | both | required | e.g. `https://loom.example.com` |
| `LOOM_SECRET_KEY` | loom | required | At least 32 bytes. Session and cookie sealing. `_FILE` variant. |
| `LOOM_SYNC_SECRET` | both | required | At least 32 bytes. `_FILE` variant. |
| `LOOM_DATA_DIR` | loom | `/data` | `loom.db`, `files/` |
| `LOOM_LISTEN` / `LOOM_INTERNAL_LISTEN` | loom | `:8080` / `:8081` | |
| `LOOM_SYNC_INTERNAL_URL` | loom | `http://sync:1235` | |
| `LOOM_INTERNAL_URL` | sync | `http://loom:8081` | |
| `SYNC_LISTEN` / `SYNC_INTERNAL_LISTEN` | sync | `:1234` / `:1235` | |
| `SYNC_MEMORY_BUDGET_MB` | sync | `512` | Estimated heap for loaded docs (see Memory budget) |
| `SYNC_MAX_SOCKETS_PER_USER` / `SYNC_MAX_SOCKETS_PER_LINK` | sync | `8` / `32` | Per board (see Abuse limits) |
| `LOOM_TRUSTED_PROXIES` | loom | `` | CIDRs |
| `LOOM_OIDC_ISSUER`, `_CLIENT_ID`, `_CLIENT_SECRET(_FILE)`, `_NAME`, `_ALLOWED_GROUPS`, `_ADMIN_GROUPS`, `_AUTO_PROVISION`, `_LINK_BY_EMAIL` | loom | | Gitea first-party (`docs/gitea-sso.md`) |
| `LOOM_PASSWORD_LOGIN` | loom | `true` | Set to `false` to allow SSO only |
| `LOOM_REQUIRE_MFA` | loom | `off` | `off`, `admins` or `all`: password sessions of covered users without a second factor must set one up first (see Two-factor authentication) |
| `LOOM_SMTP_HOST`, `_PORT`, `_TLS`, `_USERNAME`, `_PASSWORD(_FILE)`, `_FROM` | loom | host empty = mail off | Outgoing mail (`docs/email.md`); `_TLS` is `starttls` (587), `tls` (465) or `none` (25) |
| `LOOM_MAX_UPLOAD`, `LOOM_MAX_BOARD_BYTES` | loom | `200MiB`, `2GiB` | M4 |
| `LOOM_MAX_LIBRARY_BYTES` | loom | `2GiB` | Library: each user's library quota |
| `LOOM_MAX_IMPORT` | loom | `2GiB` | M6, largest `POST /api/import` (and `loom-server import`) archive |
| `LOOM_DELETED_BOARD_RETENTION` | loom | `30d` | Deleted boards are purged after this (`30d`, `720h`; `0` never) |
| `LOOM_META_TOKEN` | loom | `` | M5, Instagram Graph oEmbed |
| `LOOM_MAX_UNFURL_VIDEO` | loom | `25MiB` | M5, largest re-hosted `og:video` |
| `LOOM_UNFURL_FIXTURES` | loom | `` | M5, **tests only**: canned provider responses instead of the network |
| `LOOM_DEV_WS_PROXY` | loom | `` | Dev only |
