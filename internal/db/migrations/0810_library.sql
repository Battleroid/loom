-- Personal media library (docs/library.md, docs/contracts.md "Library").
-- Each user has their own items; nobody else ever sees them.
--
-- library_items: one saved thing. node is the NodeJSON the item places as
-- (without x, y, z, by, at), so every field a node carries (caption, style,
-- unknown data keys) travels both ways. A link item owns a private unfurl
-- (imported = 1, url_key "lib:<id>"): a re-hosted copy no refresh or other
-- board can change. url_key is unfurl.URLKey of the link's canonical form,
-- so a URL already in the library is found again (de-duplication).
CREATE TABLE library_items (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('link', 'image', 'video', 'audio', 'file', 'note')),
  source     TEXT NOT NULL CHECK (source IN ('x', 'instagram', 'youtube', 'web', 'board')),
  title      TEXT NOT NULL DEFAULT '',
  thumb      TEXT NOT NULL DEFAULT '',           -- /u/{asset} or /library/m/{id}/thumb, '' for none
  url        TEXT NOT NULL DEFAULT '',           -- canonical URL (links), '' otherwise
  url_key    TEXT,                               -- links only; NULL otherwise
  summary    TEXT NOT NULL DEFAULT '',           -- a link's post text or description, shortened
  search     TEXT NOT NULL DEFAULT '',           -- lowercased title, url, text and caption, for q=
  node       TEXT NOT NULL,                      -- NodeJSON without position
  unfurl_id  TEXT REFERENCES unfurls (id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX library_items_user ON library_items (user_id, created_at DESC, id DESC);
CREATE UNIQUE INDEX library_items_url ON library_items (user_id, url_key) WHERE url_key IS NOT NULL;
CREATE INDEX library_items_unfurl ON library_items (unfurl_id) WHERE unfurl_id IS NOT NULL;

-- The media file an image, video, audio or file item owns. The bytes are
-- the media store's blob for sha256 (files/media/<sha[0:2]>/<sha>), shared
-- with every media row of the same sha: internal/media counts these rows
-- as users of the blob, so neither GC nor a board purge unlinks it while an
-- item holds it.
CREATE TABLE library_media (
  id         TEXT PRIMARY KEY,                   -- served at /library/m/{id}
  item_id    TEXT NOT NULL REFERENCES library_items (id) ON DELETE CASCADE,
  sha256     TEXT NOT NULL CHECK (length(sha256) = 64),
  kind       TEXT NOT NULL CHECK (kind IN ('image', 'video', 'audio', 'file')),
  mime       TEXT NOT NULL,
  size       INTEGER NOT NULL CHECK (size > 0),
  w          INTEGER NOT NULL DEFAULT 0,
  h          INTEGER NOT NULL DEFAULT 0,
  name       TEXT NOT NULL,
  thumb_mime TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX library_media_item ON library_media (item_id);
CREATE INDEX library_media_sha ON library_media (sha256);

-- The boards an item was placed on ("Used on N boards", the Unused filter).
CREATE TABLE library_placements (
  item_id   TEXT NOT NULL REFERENCES library_items (id) ON DELETE CASCADE,
  board_id  TEXT NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  placed_at INTEGER NOT NULL,
  PRIMARY KEY (item_id, board_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX library_placements_board ON library_placements (board_id);
