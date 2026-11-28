-- Board previews (internal/boards/preview.go): the cover each board's card
-- shows on the projects page. An editor's canvas draws the board and uploads
-- it; the server decodes it and stores its own JPEG, never the upload.
-- hash (16 hex characters of the sha256 of img) versions the URL
-- (/b/{id}/preview?v={hash}). doc_seq is board_docs.last_seq when it was
-- stored: a board whose last_seq has moved past it has a stale preview, and
-- the next editor to open it draws a new one. items is the node count the
-- canvas drew (X-Loom-Items): the card shows it while it is newer than the
-- stored projection, which only catches up at the next snapshot.

CREATE TABLE board_previews (
  board_id   TEXT PRIMARY KEY REFERENCES boards (id) ON DELETE CASCADE,
  hash       TEXT NOT NULL CHECK (length(hash) = 16),
  img        BLOB NOT NULL,
  doc_seq    INTEGER NOT NULL DEFAULT 0 CHECK (doc_seq >= 0),
  items      INTEGER NOT NULL DEFAULT 0 CHECK (items >= 0),
  updated_at INTEGER NOT NULL
) STRICT;
