# loom export format, version 1

A loom export moves one project, with its boards, media and link previews, from one loom server to another. Export makes it (`GET /api/projects/{p}/export`, the projects page's Export button, or `loom-server export`) and import reads it (`POST /api/import`, Import project, or `loom-server import`). The HTTP side is in `docs/contracts.md`, "Export and import (M6)"; this file is the archive itself, so that later versions can stay compatible.

The code is `internal/exportimport`. `format.go` holds the types below, and `archive.go` the import checks.

## Container

- The archive is a standard zip (`archive/zip`), with Zip64 where sizes need it. The download is named `loom-export-v1-<project slug>.zip`.
- Entries are stored (`Store`) or deflated (`Deflate`); no other method is valid. Exporters deflate the JSON and `doc.bin` and store media and assets, which are already compressed.
- Entry names are UTF-8 with `/` separators, relative, with no `.` or `..` segments, no backslashes and no directory entries.
- **Order.** Exporters write in this fixed order, so the same project gives the same listing:
  1. each board's `doc.json` then `doc.bin`, in manifest board order;
  2. `media.json`, then `media/*` sorted by id;
  3. `unfurls.json`, then `unfurl-assets/*` sorted by id;
  4. `manifest.json`, last of all.

  `manifest.json` comes last because it holds every other entry's sha256, computed while that entry streamed. Readers must find entries through the zip's central directory, never by scanning from the front.
- All timestamps are integer unix milliseconds (UTC). Ids are opaque strings matching `^[A-Za-z0-9_-]{1,64}$`; loom's are 16 lowercase base32 characters today.

## Layout

| Entry | Required | Content |
|---|---|---|
| `manifest.json` | yes | What the archive is; see below |
| `boards/{boardId}/doc.json` | one per board | The board's document as a docschema `Projection` (`packages/docschema`) |
| `boards/{boardId}/doc.bin` | no | The board's Yjs state (`Y.encodeStateAsUpdate`), for disaster recovery only. Import never reads it, except to check its sha256 |
| `media.json` | yes (may be `[]`) | Media rows; see below |
| `media/{mediaId}` | one per `media.json` row | The uploaded file's bytes, unchanged |
| `unfurls.json` | yes (may be `[]`) | Link previews; see below |
| `unfurl-assets/{assetId}` | one per asset | A re-hosted preview image or video's bytes |

Nothing else may appear. An importer refuses an archive with any other entry. Exporters always write `media.json` and `unfurls.json`; readers treat a missing one as empty.

## manifest.json

```json
{
  "format": 1,
  "exportedAt": 1764201600000,
  "source": {"version": "1.4.0", "host": "loom.example.com"},
  "project": {"name": "Moodboard", "slug": "moodboard", "created": 1764000000000},
  "boards": [{"id": "…", "name": "Sea", "slug": "sea", "settings": {}, "created": 1764000000000}],
  "users": [{"id": "…", "username": "ann", "displayName": "Ann", "email": "ann@example.org"}],
  "members": {"project": [MemberMeta], "boards": [MemberMeta]},
  "links": [LinkMeta],
  "files": [{"path": "boards/…/doc.json", "size": 1234, "sha256": "<64 lowercase hex>"}]
}
```

- **`format`** is the version of this specification. Readers refuse a higher number ("Export format N is newer than this server supports.") and anything without one.
- **`source`** is informational: `version` is the exporting server's release (`dev` for local builds), and `host` is the host part of its `LOOM_PUBLIC_URL`, never a scheme or path.
- **`project`, `boards`.** A board's `settings` is its `settings_json` object. Boards are listed by creation time; deleted boards are not exported, nor are archived projects.
- **`users`** holds only the authors that nodes and edges name in `by`, and only those that still have an account. `email` is written only for the exporter themself, and, when a site admin (or the CLI) exports, for the project's owner and its project and direct board members. Everyone else has `username` and `displayName` only: a doc can name any account as an author, and an owner can add any account as a member, so neither means that person agreed to have their address shared. Treat an export as personal data all the same.
- **`members`, `links`** appear only in an export made with `include=permissions`.
  - `MemberMeta` is `{"board"?: boardId, "username", "displayName", "email", "role": "viewer|editor|owner"}`. `email` follows the same rule as in `users`: it is `""` unless a site admin (or the CLI) exports, or the member is the exporter. Project members have no `board`. A board member's `role` is what they hold without any edit link: someone an edit link upgraded (live, expired, revoked or deleted) is exported with their earlier role, and someone who joined through an edit link alone is left out (the link is what gives them their role, and links are never re-created).
  - `LinkMeta` is `{"board", "kind": "view|edit", "label", "created", "expires": ms|null, "lastUsed": ms|null, "uses"}`, for live (unrevoked) links. Tokens can't be exported, because only their hashes are stored, so links are listed for information and are never re-created.
- **`files`** lists every other entry exactly once, with its uncompressed size and the sha256 of its bytes. `manifest.json` itself is not listed.

## doc.json

This is the docschema `Projection` of the board's latest snapshot (`board_docs.projection_json`), after the exporter asked the sidecar to flush it: `{"schema": 1, "meta": {…}, "nodes": {id: NodeJSON}, "edges": {id: EdgeJSON}}`. It is kept byte for byte as stored, so fields a future version adds survive the trip. A board nobody has edited yet exports `{"schema":1,"meta":{"schema":1},"nodes":{},"edges":{}}` and no `doc.bin`.

Ids that point outside the doc use the source's ids: `by` (user ids, resolved through `users`), `data.mediaId` (`media.json`) and `data.unfurlId` (`unfurls.json`).

## media.json

This is an array of media rows, by id:

```json
[{"id": "…", "board": "<boardId>", "kind": "image|video|audio|file", "mime": "image/png", "size": 1234, "w": 700, "h": 300, "name": "wave.png", "sha256": "<hex>"}]
```

It lists the rows on the project's boards that some exported doc references. `kind`, `mime`, `w` and `h` are what the source sniffed; an importer sniffs the bytes again and keeps its own answer. `size` is the size of `media/{id}`.

## unfurls.json

This is an array of the link previews the docs reference:

```json
[{"id": "…", "url": "https://…", "provider": "youtube|x|instagram|web", "status": "ok|failed",
  "json": UnfurlJSON, "fetchedAt": ms, "expiresAt": ms,
  "assets": [{"id": "…", "kind": "image|video|icon", "mime": "image/jpeg", "size": 1234, "w": 0, "h": 0, "sha256": "<hex>", "source": "<remote URL it was fetched from>"}]}]
```

`json` is the stored `UnfurlJSON` (`docs/contracts.md`), whose `media[].url`, `media[].poster`, `thumb` and `icon` are `/u/{assetId}` paths naming the entry's own assets.

## Import

An import creates a **new project** owned by the importing user. It changes nothing that already exists, apart from sharing deduplicated media blobs.

### Checks

Every check runs before anything is written. Any failure refuses the whole archive with a `422` sentence.

- **The container.** It must be a zip. The importer refuses:
  - more than 50,000 entries;
  - an absolute path (`/x`, `\x`, `C:`), a `..` segment, a backslash or NUL, or a name that `path.Clean` would change;
  - symlink, directory or other non-regular entries;
  - duplicate names, compared case-insensitively;
  - a method other than Store or Deflate.
- **Sizes.** The sum of declared uncompressed sizes may be at most twice `LOOM_MAX_IMPORT`. An entry over 1 MiB may expand at most 100 times its compressed size. The same limits are enforced on the bytes actually decompressed, whatever the headers say.
- **Per-entry caps.**
  - `manifest.json`, `media.json` and `unfurls.json`: 16 MiB each.
  - `doc.json`: 50 MiB, the sidecar's document cap; `doc.bin`: 64 MiB.
  - Before a `doc.json` is decoded it is walked as a token stream, and refused past: 4,000,000 keys, values and brackets in all; 64 keys in any object but the `nodes` and `edges` maps; 1,024 items in a list; 32 levels of nesting; 1 KiB per key; 1 MiB per string, except a node's `text` (32 MiB); 1 MiB for one node's or edge's encoded `data` or `style`. These bound the heap an import needs, whatever the bytes are, and are well above what the canvas writes.
  - One unfurl asset: 5 MiB for an image or icon, `LOOM_MAX_UNFURL_VIDEO` for a video, as for a fetch. One preview: at most 9 assets and 25 MiB plus `LOOM_MAX_UNFURL_VIDEO` in all.
  - At most 1,000 boards, and 50,000 nodes and 50,000 edges per doc.
  - The rebuilt Yjs state of a board: at most 50 MiB, the sidecar's document cap.
- **The manifest.**
  - A missing manifest, or one without `format`, means "This file is not a loom export."
  - `files` must list every other entry once, with the right size, and every listed entry must exist.
  - Each entry's sha256 is checked as it is read.
  - Every name must be one from the layout above, with an id that the manifest, `media.json` or `unfurls.json` declares.
- **Docs.** Each `doc.json` must follow the docschema rules, strictly:
  - node and edge ids match `^[A-Za-z0-9_-]{6,32}$`;
  - `type` is one of `note`, `image`, `video`, `audio`, `file` or `link`;
  - the numeric fields are finite numbers;
  - `locked` is a boolean, and `by`, `text` and `caption` are strings (a caption longer than 2,000 characters is cut on import, as docschema caps it);
  - `style` and `data` are objects;
  - a link has an http(s) `data.url`, and a media node has a string `data.mediaId`;
  - an edge's `from.node` and `to.node` exist.

  docschema's `fromJSON` would silently skip an invalid node, so the importer refuses the archive rather than lose content without a word. A `schema` above 1 is refused.
- **Media and previews.**
  - Media rows must name a listed board, and the media on any one board, plus the assets of every preview the import creates (any board may show them all), must fit `LOOM_MAX_BOARD_BYTES`.
  - Previews must have a URL that `unfurl.Classify` accepts and a known status.
  - An asset must sniff as a type the re-hoster accepts: JPEG, PNG, GIF, WebP or AVIF for images, plus ICO for icons; MP4 or WebM for video.
  - Every `/u/…` path in a preview must name one of its own assets.

### Remapping

Every id is new: project, boards, media, previews and assets. Node and edge ids stay, because they are local to the doc.

- **Authors.** Each `users` entry is matched to a local account by email only, never by username (anyone can claim one), and only to an active account that is the importer or already shares a project with them, as owner or member. `by` is rewritten to that account's id. With no match it becomes `""`, an imported user. An address with an account the importer shares nothing with is unmatched exactly like one with no account, so the answer is no email oracle.
- **Media.**
  - The bytes go through the same steps as an upload: hashed, sniffed from their first bytes, probed and thumbnailed (`media.Service.Stage`).
  - The blob is stored once per sha256, shared with any existing upload of the same bytes.
  - Each row is created on the new board and owned by the importer.
  - `data.mediaId` is rewritten. A `mediaId` that the archive does not carry gets a fresh id that exists nowhere, so the node shows as unavailable and can never point at someone else's media.
- **Previews.** A preview is matched by its URL's cache key.
  - If this server already has one it fetched for the URL, the import reuses it and the archive's copy is only checked.
  - Otherwise the import inserts a new **private** row (`imported = 1`, `url_key` `imp:<id>`) with new asset ids and rewrites every `/u/…` path. A private row is only ever shown on the boards whose docs reference it: it never answers `POST /api/unfurl` for anyone, is never refreshed in place (a refresh fetches a separate, shared row and the link moves to it), and a failed refresh never falls back to it. Each import makes its own.
  - Each asset's `sha256` is computed from its bytes, and its type and size are sniffed from them; the archive's claims are ignored.
  - It recomputes `embed` from the URL (only the CSP's frame origins can appear) and caps the text fields.
  - `data.unfurlId` is rewritten. An unknown `unfurlId` is dropped, and the link falls back to its URL.
- **Docs.**
  - The rewritten projection is sent to the sidecar (`POST /internal/encode`).
  - The returned state is projected back (`POST /internal/project`), so the stored projection and refs are exactly what the sidecar's next snapshot would write.
  - The result is stored as the board's snapshot with `snapshotSeq` 0, together with that projection and the board's `doc_refs`.
  - If the sidecar is down, the import fails with `503`.
- **Names.**
  - The project keeps its name, or becomes "<name> (imported)" (then "(imported 2)", …) when the importer already owns a project of that name.
  - Slugs are made again from the names and kept free of clashes.
  - Creation times are the import time.
- **Members.**
  - Members are matched like authors: by email, to an active account that already shares a project with the importer. Without `addMembers`, they are listed in the answer with that account as `local`, and never added. Everyone else has `local: null`, to be invited by hand.
  - With it, every matched member (other than the importer) is added with the exported role, to the project or to that board.
  - Share links are never re-created.

### Atomicity

1. The upload is spooled to `files/import/`.
2. Media and assets are staged in temp files on the same filesystem as their stores.
3. One database transaction writes every row, together with an audit entry `project.import`.
4. The staged files are moved into place.

If any step fails, nothing remains: before the commit only temp files exist, and they are removed. After it, the importer deletes the new project and rows again and removes the blobs it created. Media placement holds the media store's lock across the transaction, so GC can't remove a blob that an imported row is about to share.

The CLI runs in its own process, so it does not share the server's media lock. Prefer the API on a live server, or run `loom-server import` while the server is stopped or idle.

## CLI

```sh
loom-server export --project <id|slug> --out file.zip [--include-permissions] [--stale-ok]
loom-server import --owner <username> [--add-members] file.zip
```

Both read the same environment as `serve` and work on the database directly.

- **Export** asks the sidecar to flush each board when it is reachable. If it isn't and a board has edits newer than its snapshot, the export fails, unless `--stale-ok` exports the last snapshot anyway.
- **Import** needs the sidecar to rebuild the docs. It prints the new project and the members it offered or added.

## Compatibility

- **Readers.** A reader of format 1 must accept and ignore unknown JSON fields anywhere in `manifest.json`, `media.json`, `unfurls.json` and the docs. Docs keep their unknown fields, because the projection is re-encoded as is.
- **Additive changes stay at format 1.** A new optional JSON field does not change the number. A format 1 reader refuses entry names it doesn't know, so a new entry, even an optional one, needs a version bump.
- **Anything else is format 2:** a new required entry, a changed meaning, a new node type that older servers can't validate, or a different id or path scheme. Servers that read format 2 should keep reading format 1.
