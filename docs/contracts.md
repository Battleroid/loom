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

- It returns `403` with no access and `404` for an unknown or | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).d board.

**Ticket format.** `base64url(payloadJSON) + "." + base64url(HMAC-SHA256(ticketKey, base64url(payloadJSON)))`, with no padding. The payload is:

```json
{"v":1,"b":"<boardId>","u":"<userId or ''>","l":"<linkId or ''>","r":"viewer|editor|owner",
 "n":"<display name>","c":"#rrggbb","a":"<avatar url or ''>","exp":<unix s, now+60>,"se":<unix s, now+12h or link expiry if sooner>,"j":"<16-byte random hex>"}
```

- Exactly one of `u` and `l` is non-empty. `l` means a view-link guest, whose `r` is always `viewer`: anonymous, or (M1) signed in with no role of their own on the board (see Share links).

**Connecting.** The client opens `wss://<host>/ws/{boardId}?t=<ticket>`. Caddy strips `t` from its access logs.

The sidecar rejects the connection with an HTTP 401 during the upgrade, or with the close code below once the socket is open, when:
- the signature is bad, or `v != 1`;
- `exp` is in the past;
- `j` has already been seen (it keeps a seen set in memory until `exp` plus 60 s);
- `b` doesn't match the path;
- `Origin` doesn't match `LOOM_PUBLIC_URL`.

It closes the socket at `se`.

**Close codes.** The client reconnects with a fresh ticket on `4010` and on network errors. It doesn't reconnect on `4003` or `4004`; it shows a notice instead.

Every other code is treated like a network error. That covers `4001`, `4012`, `1007`, `1011`, `1012`, `1013`, and `4008`, after which the client starts at a longer | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).off and shows a toast. In each case the client reconnects with jittered backoff (0.5 s doubling to 15 s) and a fresh ticket. On `4010` and `4012` the first retry is immediate.

A ticket answer of `403` or `404` stops the client, the same as `4003` and `4004`.

| Code | Meaning |
|---|---|
| 4001 | Bad ticket |
| 4003 | Kicked or forbidden (access revoked or role removed) |
| 4004 | Board gone |
| 4008 | Message or document too large |
| 4010 | Session expired (`se` reached); fetch a new ticket |
| 4012 | Role changed; fetch a new ticket |

## WebSocket protocol

The protocol is y-websocket's framing, with lib0 varint message types:
- `0` sync (y-protocols/sync: step1, step2, update)
- `1` awareness (y-protocols/awareness)

**Viewer enforcement in the sidecar:**
- A viewer's SyncStep1 is answered. The sidecar sends its own SyncStep1 only to editors and owners, after the doc has loaded, so a well-behaved viewer never sends a SyncStep2.
- A viewer's SyncStep2 and Update messages are dropped without a reply. They are also counted, and the socket is closed with `4003` after 50.

**Awareness handling.** For every awareness update from a socket, the sidecar:
- accepts only client ids that socket owns (a socket owns the first client id it sends);
- overwrites `state.user` with the identity from the ticket. An anonymous viewer gets `{id:"anon:<l>:<clientID>", name:"Guest", role:"viewer"}`, plus `color` from the ticket and `avatar:""` so the value still fits `PresenceUser`.

**Size limits.** A message is capped at 1 MiB and a document at 50 MiB of encoded state. Either overflow closes the socket with `4008`.

## Internal API: Go (`:8081`)

Binary fields are standard base64.

| Method and path | Body | Response |
|---|---|---|
| `GET /internal/docs/{id}` | | `200 {"snapshot":b64\|null,"snapshotSeq":n,"updates":[{"seq":n,"data":b64}]}`. `404` if the board is unknown or | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).d. |
| `POST /internal/docs/{id}/updates` | `{"updates":[b64,…]}` | `200 {"seqs":[n,…]}`, in order. Seqs are per board, start at 1 and increase. |
| `PUT /internal/docs/{id}/snapshot` | `{"coversSeq":n,"state":b64,"projection":{…Projection},"refs":{"media":[…],"unfurls":[…]}}` | `204`, or `409` if `coversSeq` is below the stored `snapshotSeq`. |
| `GET /internal/healthz` | | `200` |

The snapshot write is one transaction. It:
- stores `state`, `snapshotSeq = coversSeq` and `projection_json`;
- | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).s the updates with `seq <= coversSeq`;
- replaces the board's `doc_refs` rows.

## Internal API: sync (`:1235`)

| Method and path | Body | Effect |
|---|---|---|
| `POST /internal/docs/{id}/flush` | | Persists all pending updates and a fresh snapshot, then answers `204`. If the doc isn't loaded, it answers `204` without doing anything. If Go rejects the snapshot with `409` it answers `409`; if posting or the snapshot write fails it answers `502`. |
| `POST /internal/docs/{id}/kick` | `{"userId"?:s,"linkId"?:s,"all"?:bool,"newRole"?:"viewer\|editor\|owner"}` | Applies to matching sockets. With `newRole` they close with `4012`; without it they close with `4003`. Then `204`. |
| `POST /internal/encode` | `{"projection":{…}}` | `200 {"state":b64}`, built with `docschema.fromJSON`. Used by import. |
| `POST /internal/project` | `{"state":b64}` | `200 {"projection":{…},"refs":{…}}`. Used by export when `projection_json` is missing. |
| `GET /healthz` | | `200` |

## Sidecar persistence rules

**Loading a doc.** On the first socket for a board, the sidecar calls `GET /internal/docs/{id}`. It applies the snapshot and then the updates in seq order. Messages that arrive on any socket while the doc loads are queued and replayed afterwards.

**Saving updates.** Every update applied from an editor goes into a pending buffer. The buffer is posted every 1 s. On failure it is retried with | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).off; after 30 s of failures the sockets close with `1011`.

**Compaction.** The sidecar writes a snapshot by encoding the state and computing `docschema.toJSON` and `collectRefs`. It does this:
- once 500 updates have been posted since the last snapshot;
- 30 s after the last socket closes, and then unloads the doc;
- on `SIGTERM`, for every loaded doc, within a 10 s grace period;
- on a `flush` call.

## Doc schema

`packages/docschema/src/index.ts` is the source of truth: `Projection`, `NodeJSON`, `EdgeJSON`, `PresenceState`, `toJSON`, `fromJSON`, `collectRefs`, `newId`.

- The root types are `meta` (Y.Map), `nodes` (a Y.Map of id to Y.Map) and `edges` (a Y.Map of id to Y.Map).
- A note's `text` is a `Y.Text`, and an edge's `label` is a `Y.Text`.
- `style` and `data` are plain JSON values, replaced whole on each change.
- `style.sized` (notes, M2) is `true` once someone resized the note by hand. Until then, only the client whose user is typing grows or shrinks `h` to fit the text, never below 180.
- `meta.bg` (M2) is one of `dots` (the default), `grid`, `lines`, `paper` or `slate`. Unknown values render as `dots`.
- **Clipboard (M2).** Copied nodes travel as `application/x-loom-nodes+json`, set in the copy and cut events, as `{kind:"loom-nodes",v:1,board,bounds,nodes:NodeJSON[],edges}` (edges index into `nodes`), with the notes' text as `text/plain`. Pasting validates every node with `validNode`. A paste onto another board first runs the canvas `registerPasteRewrite` hooks; M4 copies the media there.

The canvas and sync bundle this package with esbuild, and each must set `alias: { yjs: <its own node_modules/yjs> }` so that only one Yjs instance exists.

## Go HTTP surface

- **Pages** are Go templates plus the kit.
- **Errors** under `/api/` are JSON `{"error":"Sentence."}`.
- **CSRF:** every POST, PUT and DELETE passes `http.CrossOriginProtection`.

| Route | Access | Milestone |
|---|---|---|
| `GET /login`, `POST /login`, `POST /logout` | public / session | M0 |
| `GET /auth/oidc/start`, `GET /auth/oidc/call| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).` | public | M0 (code), M1 (UI polish) |
| `GET /` → projects and boards list | session | M0 (minimal), M1 |
| `POST /api/projects`, `POST /api/projects/{p}/boards` | session | M0 |
| `GET /b/{boardId}` → board page | session or view cookie | M0 |
| `POST /api/boards/{id}/ticket` | session or view cookie | M0 |
| `GET /s/{token}` → view link: add a `loom_view` grant; edit link: sign in, join as editor; then `303` to `/b/{id}` | public (rate-limited) | M1 |
| `GET/POST /api/boards/{id}/members`, `PUT/DELETE /api/boards/{id}/members/{userId}` | board owner | M1 |
| `GET/POST /api/boards/{id}/links`, `DELETE /api/boards/{id}/links/{linkId}` | board owner | M1 |
| `PATCH /api/boards/{id}` `{"name"}`, `DELETE /api/boards/{id}` | board owner | M1 |
| `GET/POST /api/projects/{p}/members`, `PUT/DELETE /api/projects/{p}/members/{userId}` | project owner | M1 |
| `PATCH /api/projects/{p}` `{"name"}`, `POST /api/projects/{p}/archive` | project owner | M1 |
| `GET /api/users?q=` → `{"users":[{"id","username","name"}]}` (active users, at most 50, never emails) | session | M1 |
| `GET /admin/users`, `GET/POST /api/admin/users`, `PATCH /api/admin/users/{id}` | admin | M1 |
| `GET /settings`, `PATCH /api/me` `{"displayName"}`, `POST /api/me/password` `{"current","new"}` | session | M1 |
| `POST /api/boards/{id}/media` → `{"id","kind","mime","size","w","h","name","url":"/m/{id}","thumb":"/m/{id}/thumb"\|""}` | editor | M4 |
| `GET /m/{id}`, `GET /m/{id}/thumb` | board viewer or above | M4 |
| `POST /api/media/{id}/copy?to={boardId}` | editor on both boards | M4 |
| `POST /api/unfurl` `{"url","board","refresh"?}` → `UnfurlJSON` | editor on `board` | M5 |
| `GET /api/unfurl/{id}[?board=]` → `UnfurlJSON` | viewer on a board that shows it (`board` narrows the check to that board) | M5 |
| `GET /u/{assetId}` | viewer on a board that shows its unfurl; every refusal is `404` | M5 |
| `GET /api/projects/{p}/export`, `POST /api/import` | owner / session | M6 |
| `GET /healthz` | public | M0 |

Details the Go side settled in M0:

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
 "media":[{"kind":"image|video","url":"/u/{assetId}","poster":"/u/{assetId}"|"","w":0,"h":0}],
 "thumb":"/u/{assetId}"|"",
 "icon":"/u/{assetId}"|"",
 "embed":{"kind":"iframe","src":"https://…","aspect":1.778,"height":0}|null}
```

`icon` is the favicon, or the author's avatar where the provider gives one (X posts without media, Instagram). `refresh: true` refetches even a fresh cached preview. Previews are cached by canonical URL for 7 days (a card built from the URL alone, after a failed fetch, for 1 hour) and refetched lazily on the next `POST`; a failed refresh keeps the last good preview. A board "shows" an unfurl when its snapshot's `doc_refs` (kind `unfurl`) list it, or when an editor `POST`ed it for that board (refs only catch up at the next snapshot). `POST` is rate-limited per user for cache misses (`429`).

The server re-hosts all unfurl images (and small videos up to `LOOM_MAX_UNFURL_VIDEO`, default 25 MiB; larger ones keep only a poster and play through the live embed). They are stored as `unfurl_assets` rows (M5, migrations 05xx) under `files/unfurl/`, separate from uploaded media, and served from `GET /u/{assetId}` to anyone who can view a board that references the unfurl. Export (M6) includes them. A link node renders one of two ways, chosen per node by its editor in the node menu and stored as `data.show`:
- **`"post"`** (the default): the media plus the source text, author and site.
- **`"media"`**: only the media, with no text or chrome. A link with no media falls | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones). to showing its thumbnail, or the title card.

The board page renders `<div id="canvas-root" data-board="{id}" data-role="{role}" data-name="{board name}" data-user="{json}"></div>` and loads `/static/canvas/canvas.js` (an ES module) and `/static/canvas/canvas.css`.

The page also gives `#canvas-root` a definite size, for example `flex: 1; min-height: 0` in a `100dvh` column under `#board-chrome`. `canvas.css` only sets it to `position: relative; overflow: hidden`. `data-user` is the JSON `{"id","name","color","avatar"}`; the ticket response's `user` and `role` replace it once connected.

## Permissions (M1)

A caller's role on a board is the highest of:

1. `owner` for a site admin;
2. `owner` for the project's owner (`projects.owner_id`);
3. their `project_members` role;
4. their `board_members` role;
5. `viewer` from a view-link grant, only when 1–4 give nothing.

Roles are `viewer < editor < owner`. A | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).d board, or any board of an archived project, resolves to no access for everyone (`404` for signed-in callers). Go code asks `internal/access`:

- `Resolver.ResolveRequest(r, boardID) (Role, *Board, error)` reads the session principal and the `loom_view` cookie. M4 (`/m/*`) and M5 (`/u/*`) call this, or `ViewLinkFor(r, boardID)` plus `ResolveBoard`, for each board that references the asset. `Board.Guest()` is true when the role came only from a view link.
- `Resolver.UserRole(ctx, userID, boardID)` is the role a user's session would get.
- Callers compare with `Role.AtLeast`.

What each role can do:

| Action | viewer | editor | owner |
|---|---|---|---|
| Open the board, get a ticket (`r` = their role) | yes | yes | yes |
| Edit the doc | | yes | yes |
| Members, links, rename, | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones). the board | | | yes |
| Add boards to the project (project role) | | yes | yes |
| Rename, archive, manage members of the project (project role) | | | yes |

## Share links

`share_links` rows have a `kind` (`view` or `edit`), an optional `label` (at most 80 characters), an optional expiry (at most a year), and `revoked_at`. The token is 32 random bytes, base64url (43 characters). Only its SHA-256 is stored; the URL `<LOOM_PUBLIC_URL>/s/<token>` is returned once, by the create call. `GET /s/{token}` answers the same `404` page for a malformed, unknown, revoked or expired token, or one whose board is gone. It is rate-limited per client address (30 a minute), never logged with its path, and sent with `Referrer-Policy: no-referrer` and `Cache-Control: no-store`.

**View links** work for anyone, signed in or not. `/s/{token}` adds a grant to the `loom_view` cookie and redirects to `/b/{id}`.

- **One cookie, several boards.** `loom_view` holds a list of grants `{l: linkId, b: boardId, e: link expiry (unix s, 0 none), t: added}`. The newest 20 are kept, and a new grant for the same board replaces the old one. The JSON is sealed with AES-256-GCM (`auth.Sealer`, label `loom view cookie v1`, key from `LOOM_SECRET_KEY`), so it is signed and opaque.
- **Path-scoped.** The same value is set once for each path that serves board content: `/b/`, `/api/boards/`, `/m/`, `/u/` and `/s/`. It is `HttpOnly`, `SameSite=Lax`, `Secure` on https, `Max-Age` 30 days, refreshed by every link opened. It never reaches `/`, `/api/projects`, `/admin` or `/settings`. (`__Host-` would force `Path=/`.)
- **A grant is only a claim.** Every request still checks the row: same board, `kind = 'view'`, not revoked, not expired. A grant outlives its link's expiry in the cookie on purpose, so the server can answer `403` rather than `401`.
- **Guests.** A caller whose only role comes from a grant is a guest: anonymous, or signed in with no role of their own. A guest's ticket carries `l` (not `u`), `r: "viewer"`, `n: "Guest"` and `c: tickets.GuestColor`. Its `se` is bounded by the link's expiry, so the socket closes at expiry, and the next ticket gets `403`.
- **What guests see.** The board page shows guests a "View only" badge and no project name or link | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones). to the project.

**Edit links** need a session. An anonymous visitor goes to `/login?next=/s/{token}` and comes | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones)..

- **Redeeming.** If the user already has editor or owner on the board, nothing changes. Otherwise redeeming upserts their `board_members` row as `editor` with `via_link_id`. An explicit viewer keeps `prior_role = 'viewer'`.
- **Revoking.** Revoking the link | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).s the rows it made. A row with a `prior_role` goes back to it.
- **Explicit roles win.** An owner's explicit change (`PUT …/members/{userId}`) clears `via_link_id` and `prior_role`, so the role no longer depends on the link.
- **Expiry.** It stops new redemptions. Members who already joined keep their role until the link is revoked.

**Kicks.** After every change commits, Go calls `POST /internal/docs/{id}/kick` for each board whose sockets are affected. It compares each affected user's role before and after: none left sends `{"userId"}` (4003), a different role sends `{"userId","newRole"}` (4012), and no change sends nothing.

| Change | Kick |
|---|---|
| View link revoked | `{"linkId"}` |
| Edit link revoked | each member who joined with it, by the rule above |
| Board member added, changed or removed | that user on that board |
| Project member added, changed or removed | that user on every board of the project |
| Board | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).d | `{"all":true}` |
| Project archived | `{"all":true}` on each of its boards |
| User disabled (sessions are also | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).d) | `{"userId"}` on every live board |
| Site admin promoted or demoted | that user on every live board, by the rule above |

Each call has a 3 s timeout. A failure is logged and never fails the request.

## Members and links API (M1)

Every route answers JSON, with errors as `{"error":"Sentence."}`. Member routes answer with the whole updated list.

**Members** (board and project routes have the same shape):

- **Listing.** `GET /api/boards/{id}/members` returns `200 {"members":[Member]}`. The project owner comes first, then members by username.

  ```json
  {"id","username","name","role":"<effective>","boardRole":"viewer|editor|owner|''","viaLink":false,"projectRole":"<from the project or ''>","owner":false}
  ```

  `owner` is true for the project owner. Their role can't be changed or removed here (`409`). Project lists have `boardRole: ""`.
- **Adding.** `POST …/members {"user":"<username or email>","role"}` returns `201` with the list. It answers `404` when there is no active user by that name or email, and `422` for a bad role.
- **Changing.** `PUT …/members/{userId} {"role"}` returns `200` with the list.
- **Removing.** `DELETE …/members/{userId}` returns `200` with the list, or `404` when the user has no row.

**Links:**

- **Listing.** `GET /api/boards/{id}/links` returns `200 {"links":[Link]}`: links that are not revoked, newest first. Expired ones are included and marked. There is no token here.

  ```json
  {"id","boardId","kind":"view|edit","label","createdBy","createdAt","expiresAt"|null,"lastUsedAt"|null,"uses":0,"expired":false,"members":0}
  ```

- **Creating.** `POST /api/boards/{id}/links {"kind","label"?,"expiresIn"?: seconds, 0 or absent for never}` returns `201 {"link":Link,"url":"https://…/s/<token>"}`.
- **Revoking.** `DELETE /api/boards/{id}/links/{linkId}` returns `204`.

**Boards and projects:**

- `PATCH /api/boards/{id} {"name"}` returns `200 {"id","projectId","name"}`.
- `DELETE /api/boards/{id}` returns `204` (a soft | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).).
- `PATCH /api/projects/{p} {"name"}` returns `200 {"id","name"}`.
- `POST /api/projects/{p}/archive` returns `204`.

**Admin** (site admins only):

- **Listing.** `GET /api/admin/users` returns `{"users":[AdminUser]}`:

  ```json
  {"id","username","name","email","role":"user|admin","status":"active|disabled","hasPassword","createdAt","lastLoginAt"|null,"identities":[{"provider","username","email"}]}
  ```

- **Creating.** `POST /api/admin/users {"username","email"?,"password","admin"?}` returns `201 {"user":AdminUser}`. The password follows the login policy (at least 10 characters), and it is required while password sign-in is on. Nothing forces a change at the first sign-in.
- **Changing.** `PATCH /api/admin/users/{id} {"role"?,"status"?}` returns `200 {"user":AdminUser}`. An admin can't change themselves (`409`), and the last active admin can't be demoted or disabled (`409`). Disabling | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).s the user's sessions and kicks their sockets.

**Settings:**

- `PATCH /api/me {"displayName"}` sets the display name (at most 64 characters; `""` means the username) and returns `200 {"name"}`.
- `POST /api/me/password {"current","new"}` returns `204` and signs out every other session.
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

`docs/testdata/ticket-vectors.json` holds fixed vectors: a secret, the expected internal bearer, and valid and invalid tickets. Go and sync must both pass them. Each verifier ignores `exp` when checking vectors, or pins its c| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones). to 1899999000.

## Test hooks (stable selectors used by e2e)

| Selector | Owner | Meaning |
|---|---|---|
| `form[data-form=login]` with `input[name=username]`, `input[name=password]`, `button[type=submit]` | Go | Password sign-in |
| `a[data-oidc-start]` | Go | "Sign in with <name>" button, present only when OIDC is configured |
| `form[data-form=new-project] input[name=name]` | Go | Create project |
| `form[data-form=new-board] input[name=name]`, inside `[data-project-id]` | Go | Create board in that project |
| `a[data-board-link][data-board-id]` | Go | Link to `/b/{id}` |
| `#canvas-root[data-board][data-role]` | Go | Canvas mount point |
| `#board-chrome` | Go | Template-owned top bar (| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones). link, board name, later the share button) |
| `.lc-viewport` | canvas | Pan/zoom surface; double-clicking empty space adds a note (editors) |
| `[data-node-id][data-node-type]` | canvas | One rendered node. Its world position is exposed as `data-x` and `data-y`, and its size as `data-w` and `data-h` (rounded ints, the live preview while a gesture runs). |
| `[data-note-editor]` | canvas | Editable text of a note (contenteditable or textarea) |
| `[data-conn-status]` | canvas | Text `connecting`, `connected`, `offline` or `forbidden` |
| `[data-tool=note]` | canvas | Toolbar "add note" |
| `[data-presence-cursor][data-user-id]` | canvas | A remote cursor in `.lc-overlay` (one per remote client sharing a cursor). `data-user-id` is the person's `user.id` (guests keep their own `anon:<l>:<clientID>`); the name label is inside. Its top-left is the pointer tip. |
| `[data-presence-sel]` | canvas | A remote selection outline, with `data-user-id` and `data-presence-node` (the node id; not `data-node-id`, which marks rendered nodes only). A `[data-presence-badge=typing\|drag]` inside marks a node being edited or moved. |
| `[data-presence-avatar]` | canvas | One person in the avatar strip (all of a user's tabs collapse into one), with `data-user-id`; `data-muted` when every client of theirs has sharing off. Click to jump to and follow their view. |
| `[data-presence-toggle=show-others\|share-mine]` | canvas | The two activity switches (`input.pb-switch`), in the popover opened by `[data-presence-settings]` |
| `[data-tool=media]` | canvas | Toolbar "add media": opens a file picker (`input[type=file][data-media-input]`) |
| `[data-media-id]` | canvas | Inside a media node, once uploaded: the id `/m/{id}` serves. `data-media-state` is `uploading`, `ready` or `missing`. |
| `[data-view-only]` | Go | "View only" badge in `#board-chrome` (viewers and guests) |
| `button[data-share-open]` | Go | Share button in `#board-chrome` (owners); opens `dialog#share-dialog` |
| `#share-dialog [data-member-add]`, `[data-member-add-role]`, `[data-member-add-btn]`, `[data-member-err]` | Go | Add a member by username or email |
| `#share-dialog [data-member-row][data-user-id][data-username][data-role]` with `select[data-member-role]`, `[data-member-remove]` | Go | One member |
| `#share-dialog select[data-link-kind]`, `[data-link-exp] input`, `[data-link-label]`, `[data-link-create]` | Go | New link |
| `#share-dialog [data-link-url]` | Go | The new link's URL, shown once |
| `#share-dialog [data-link-row][data-link-id][data-link-kind]` with `[data-link-revoke]` | Go | One link |
| `[data-project-id] [data-project-members]`, `[data-project-rename]`, `[data-project-archive]`; `[data-board-item] [data-board-rename]`, `[data-board-| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).]` | Go | Home page owner tools |
| `[data-tool=<id>]` | canvas | A toolbar button added with `registerTool` |
| `.lc-node.is-selected`, `[data-| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).ed]`, `[data-rot]` | canvas | Selection state, a lock, and rotation in degrees (absent when 0) on a node |
| `[data-selection-frame] [data-handle=nw\|n\|ne\|e\|se\|s\|sw\|w\|rot]` | canvas | Resize and rotate handles (editors; none while any selected node is | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).ed) |
| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text\|front\|back\|duplicate\|lock\|delete\|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans\|serif\|mono\|hand]` and `[data-size=14\|17\|23\|32]` (`aria-checked` on the current ones). Per-type actions are `[data-node-action=<id>]`, and a grouped one sits inside `[data-action-group=<group>]` |
| `[data-context-menu]` | canvas | The right-click menu (editors). Items carry the same `data-action` or `data-node-action` ids |
| `[data-board-menu-button]`, `[data-bg-option=<bg>]` | canvas | Board | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).ground menu (editors) |
| `.lc-viewport[data-bg]` | canvas | The board | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).ground preset in use |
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
- `400` for an empty or interrupted body, `401`/`403`/`404` as for any board route, and `413` when the file passes `LOOM_MAX_UPLOAD` or the board's media would pass `LOOM_MAX_BOARD_BYTES`.

**Kinds.** The server classifies the first 512 bytes by magic number, and never by the name or the declared type:
- `image`: PNG, JPEG, GIF and WebP whose header also decodes. `w`/`h` are the displayed size, after JPEG EXIF orientation.
- `video`: MP4 (ISO brands such as `isom`, `mp41`, `mp42`, `avc1`) and WebM.
- `audio`: MP3, AAC (ADTS), M4A, Ogg (Vorbis or Opus), WAV and FLAC.
- `file`: everything else, including SVG, HTML, Matroska, QuickTime and HEIC. Its `mime` (from `http.DetectContentType`, or `image/svg+xml`) is a label for the card only.

`w` and `h` are `0` for everything but images. The canvas sizes video from `loadedmetadata`.

**Thumbnails.** Every image has a `thumb` URL. An image larger than 512 px on its long side gets a thumbnail that fits a 512 px box. It is a JPEG, or a PNG when the image has transparency; a GIF's is its first frame. A smaller image (or one over 40 MP) has none, and `/thumb` serves the original. Other kinds have `thumb: ""`, and `/thumb` is `404`.

**Serving.** `GET /m/{id}` and `GET /m/{id}/thumb` need viewer or above on the media's board. Anyone else, signed in or not, gets a plain `404`, never a sign-in redirect.
- Responses carry `Content-Security-Policy: sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'`, plus `X-Content-Type-Options: nosniff`, `Cross-Origin-Resource-Policy: same-origin`, `X-Robots-Tag: noindex` and `Referrer-Policy: no-referrer`.
- Only the image, video and audio types above are `inline`, with their own type. Everything else, and anything requested with `?download=1`, is `attachment` as `application/octet-stream`, with a cleaned `filename` (and `filename*` for non-ASCII names).
- `Range` requests are supported. The `ETag` is the sha256 (`"<sha>"`, or `"<sha>.t"` for a thumbnail), and `Cache-Control` is `private, max-age=86400`.

**Copy.** `POST /api/media/{id}/copy?to={boardId}` needs editor on both boards. It answers `201` with the same JSON for a new row on the target board that shares the blob. A source the caller can't see is `404`, and a target they can't edit is `403`. The canvas calls it when nodes are pasted across boards.

**Storage and GC.** Blobs live once per sha256 at `files/media/<sha[0:2]>/<sha>`, with `<sha>.thumb` beside them. Rows (`media`, migration 0400) are per board and count toward its quota in full. Sweeps run hourly:
- A row is marked `orphaned_at` when a snapshot written after the row was created (`board_docs.snapshot_at`) leaves it out of `doc_refs`. The mark is cleared if it comes | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones). (undo).
- A row orphaned for 7 days and at least 24 h old is | `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).d, after `POST /internal/docs/{id}/flush` and a fresh look at `doc_refs`. If the flush fails, the board's rows wait for the next sweep.
- The blob goes when no row has its sha. Media on soft-| `[data-node-menu]` | canvas | The floating node menu (editors). It holds `[data-action=text|front|back|duplicate|lock|delete|more]` and `[data-color=<paper>]` swatches. `[data-action=text]` opens the text row: one `[data-text-style]` button (font and size; its label reads "Mixed" for a part the selected notes do not share) opens `[data-text-style-menu]`, whose `[role=menuitemradio]` items are `[data-font=sans|serif|mono|hand]` and `[data-size=14|17|23|32]` (`aria-checked` on the current ones).d boards is left alone.

**Canvas.** A media node's `data` is `MediaData`:
- While an upload runs, the uploader inserts a placeholder whose `mediaId` is `""` and which carries `name` and `mime`. Other clients show it as "uploading".
- On success the node gets the real `mediaId` and `type` (the server's `kind`), and is resized to the media's aspect ratio. On failure it is removed.
- `MediaData.size` (bytes, added in M4) is copied from the upload answer so file and audio cards can show it without a request.

## Ids and migrations

- **Ids:** user, project, board, link and media ids are 16 lowercase base32 characters from crypto/rand. Doc node and edge ids come from `docschema.newId()`.
- **Migrations:** each milestone owns a range of numbers in `internal/db/migrations/`:

  | Range | Milestone |
  |---|---|
  | 0100–0199 | M0: core, users, sessions, identities, audit, projects, boards, board_docs |
  | 0200–0299 | M1: members, share_links, users.display_name |
  | 0400–0499 | M4: media, doc_refs usage |
  | 0500–0599 | M5: unfurls |
  | 0600–0699 | M6 |
  | 0700–0799 | M7 |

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
| `LOOM_TRUSTED_PROXIES` | loom | `` | CIDRs |
| `LOOM_OIDC_ISSUER`, `_CLIENT_ID`, `_CLIENT_SECRET(_FILE)`, `_NAME`, `_ALLOWED_GROUPS`, `_ADMIN_GROUPS`, `_AUTO_PROVISION`, `_LINK_BY_EMAIL` | loom | | Gitea first-party (`docs/gitea-sso.md`) |
| `LOOM_PASSWORD_LOGIN` | loom | `true` | Set to `false` to allow SSO only |
| `LOOM_MAX_UPLOAD`, `LOOM_MAX_BOARD_BYTES` | loom | `200MiB`, `2GiB` | M4 |
| `LOOM_META_TOKEN` | loom | `` | M5, Instagram Graph oEmbed |
| `LOOM_MAX_UNFURL_VIDEO` | loom | `25MiB` | M5, largest re-hosted `og:video` |
| `LOOM_UNFURL_FIXTURES` | loom | `` | M5, **tests only**: canned provider responses instead of the network |
| `LOOM_DEV_WS_PROXY` | loom | `` | Dev only |
