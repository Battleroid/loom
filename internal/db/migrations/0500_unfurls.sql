-- Link unfurls (M5, docs/contracts.md "UnfurlJSON"). One row per distinct
-- preview (url_key is the provider's canonical key, hashed), shared by every
-- board that links to it. json is the UnfurlJSON the API serves; its media
-- point at unfurl_assets, re-hosted under files/unfurl/.

CREATE TABLE unfurls (
  id         TEXT PRIMARY KEY,
  url_key    TEXT NOT NULL UNIQUE,                 -- sha256 hex of the cache key
  url        TEXT NOT NULL,                        -- canonical URL
  provider   TEXT NOT NULL CHECK (provider IN ('youtube', 'x', 'instagram', 'web')),
  json       TEXT NOT NULL,
  status     TEXT NOT NULL CHECK (status IN ('ok', 'failed')),
  fetched_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,                     -- refetched lazily after this
  created_at INTEGER NOT NULL,
  created_by TEXT NOT NULL DEFAULT ''              -- user id of the first requester
) STRICT;

CREATE TABLE unfurl_assets (
  id         TEXT PRIMARY KEY,                     -- served at /u/{id}
  unfurl_id  TEXT NOT NULL REFERENCES unfurls (id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('image', 'video', 'icon')),
  mime       TEXT NOT NULL,                        -- sniffed, never the remote header
  size       INTEGER NOT NULL CHECK (size >= 0),
  w          INTEGER NOT NULL DEFAULT 0,
  h          INTEGER NOT NULL DEFAULT 0,
  sha256     TEXT NOT NULL,
  source_url TEXT NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX unfurl_assets_unfurl ON unfurl_assets (unfurl_id);

-- Boards an editor unfurled the link for. doc_refs only catch up at the next
-- snapshot, so until then this row is what lets the board's viewers load
-- the preview and its assets.
CREATE TABLE unfurl_boards (
  unfurl_id TEXT NOT NULL REFERENCES unfurls (id) ON DELETE CASCADE,
  board_id  TEXT NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  added_by  TEXT NOT NULL,
  added_at  INTEGER NOT NULL,
  PRIMARY KEY (unfurl_id, board_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX unfurl_boards_board ON unfurl_boards (board_id);
