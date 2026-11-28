# API keys and the HTTP API

loom's pages use the same JSON API as everything else, signed in with the browser session. A **personal API key** lets a script use a small part of that API without your password. The loom userscript uses one to send posts from X and Instagram to your library. This page covers keys: how to make one, how to send it, what it may do and the errors it gets. [contracts.md](contracts.md) lists every route.

## Making a key

**Settings › API keys** lists your keys and makes new ones:

- **Name:** so you can tell keys apart later (at most 64 characters).
- **Access:** what the key may do (see [Scopes](#scopes)). The userscript needs only `library:write`.
- **Expires:** in 30 days, 90 days (the default), a year, or never.

The key is shown **once**, right after you make it, with a Copy button. loom stores only its SHA-256 and its last four characters, so afterwards the list shows `loom_…abcd`, when it was last used and when it expires. **Revoke** ends a key at once.

The same section has **Install userscript**: install a userscript manager such as [Violentmonkey](https://violentmonkey.github.io/) (Tampermonkey works too), open the link (`/userscript/loom.user.js`, served with this server's address filled in), then make a key with `library:write` and paste it into the script's menu under "Set loom API key". [userscript.md](userscript.md) has the details.

A key looks like `loom_` followed by 43 characters (32 random bytes in base64url), 48 characters in all. Treat it like a password: anyone who has it can add to your library until it expires or you revoke it.

Keys end by themselves when:

- they expire;
- your **account is disabled**. They stay revoked if it is enabled again.

A password change does **not** end keys, so a userscript keeps working. If a key may have leaked, revoke it in Settings › API keys. If an account is compromised, an admin disables it, which ends every key.

Each user can hold 50 live keys.

## Sending a key

Send it in the `Authorization` header, and nothing else:

```sh
curl -X POST https://loom.example.com/api/library/items \
  -H "Authorization: Bearer loom_…" \
  -H "Content-Type: application/json" \
  -d '{"url":"https://x.com/someone/status/1234567890"}'
```

- **No cookies.** A request that carries both a `Cookie` header and a bearer key is refused (`400`). In a userscript, pass `anonymous: true` to `GM_xmlhttpRequest`, or the manager sends the site's cookies along.
- **No CSRF check.** A key isn't sent by the browser on its own, so a bearer request skips the cross-origin check that cookie requests get.
- **Only `Bearer`.** Other `Authorization` schemes (a proxy's `Basic`, say) are ignored, as they were before keys existed.
- **Proxies:** a reverse proxy in front of loom must not add an `Authorization: Bearer` header of its own to browser requests (some single sign-on proxies can): with the browser's cookies alongside, every request is refused with `400`.
- **No fallback.** A bad key is `401`, even when the request could have gone through without one.

## Scopes

A key carries one or both of these:

| Scope | Lets the key |
|---|---|
| `library:write` | add a post or link to your library (`POST /api/library/items` with `{"url"}`) |
| `library:read` | list your library (`GET /api/library/items`) |

There are no board, account or admin scopes. A key **never acts as a session**: it can't open boards or pages, see or change settings, manage keys (keys are made and revoked from a browser only), or use admin pages, whoever owns it. Only routes that accept a scope take a key, and only with that scope. Everywhere else it is `403`.

The library endpoints, their bodies and answers are in [contracts.md, Library](contracts.md#library). Some of them (saving a board node, deleting, placing on a board) are session only.

## Errors

Every error is JSON: `{"error":"Sentence."}`.

| Status | When |
|---|---|
| `400` | the request sends cookies as well as a key (`"Send an API key or cookies, not both."`), or the body is not valid JSON |
| `401` | the key is malformed, unknown, revoked or expired, or its owner is disabled (`"Invalid API key."`, with `WWW-Authenticate: Bearer realm="loom"`). Every reason gets the same answer. |
| `403` | the key is fine, but this route doesn't take keys (`"API keys can't use this route."`) or needs a scope the key lacks (`"This key needs the library:read scope."`) |
| `422` | the body is valid JSON but not a valid request (each route says why) |
| `429` | too many requests: more than **120 a minute** with one key, or more than **20 invalid keys a minute** from one address (an IPv6 /64). It carries `Retry-After` in seconds. While an address is over the invalid-key limit, every bearer request from it waits, valid keys included. |

## Keys API (browser session only)

The Settings section uses these. A key can't call them (`403`).

- `GET /api/me/keys` → `{"keys":[Key]}`: live and expired keys, newest first. Revoked keys leave the list; the audit log keeps them.
- `POST /api/me/keys {"name","scopes":["library:write",…],"expiresIn"?:seconds}` → `201 {"key":Key,"token":"loom_…"}`. `expiresIn` is `0` or absent for never, at most 5 years. The token is in this answer only. `422` for a missing or long name, an unknown scope or none, or a bad `expiresIn`; `409` with 50 live keys.
- `DELETE /api/me/keys/{id}` → `204`, also for a key that is already revoked; `404` for someone else's key or none.

```json
{"id","name","scopes":["library:write"],"hint":"loom_…abcd","createdAt","expiresAt"|null,"lastUsedAt"|null,"status":"active|expired|revoked"}
```

Times are RFC 3339. `lastUsedAt` is written in batches every 30 seconds, so it can lag a little.

## Audit

Admins see these in **Admin › Audit**:

- `key.create`: name, scopes, expiry.
- `key.revoke`: the key's name.
- `key.revoke_all`: a disabled account (`reason: disabled`) ended the user's keys; `keys` is how many. (Before migration 0801, a password change did too, with `reason: password`.)
- `key.use`: the key was used, at most once an hour per key, with the client address.

The token is never logged, and request logs carry only route patterns.
