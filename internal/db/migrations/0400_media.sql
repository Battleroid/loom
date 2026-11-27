-- Uploaded media (M4, docs/contracts.md "Go HTTP surface"). A row is one
-- upload (or copy) on one board; the bytes live once per sha256 under
-- files/media/<sha[0:2]>/<sha>, shared by every row with that sha. GC marks a
-- row orphaned_at when a board snapshot taken after the upload no longer
-- references it (doc_refs), clears the mark when it reappears, and deletes
-- the row after the grace periods; the blob goes when no row has its sha.

CREATE TABLE media (
  id          TEXT PRIMARY KEY,
  board_id    TEXT NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  sha256      TEXT NOT NULL CHECK (length(sha256) = 64),
  kind        TEXT NOT NULL CHECK (kind IN ('image', 'video', 'audio', 'file')),
  mime        TEXT NOT NULL,              -- sniffed, never the client's claim
  size        INTEGER NOT NULL CHECK (size > 0),
  w           INTEGER NOT NULL DEFAULT 0, -- images only, after EXIF orientation
  h           INTEGER NOT NULL DEFAULT 0,
  name        TEXT NOT NULL,              -- cleaned original filename
  thumb_mime  TEXT NOT NULL DEFAULT '',   -- '' when there is no thumbnail
  created_by  TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at  INTEGER NOT NULL,
  orphaned_at INTEGER
) STRICT;
CREATE INDEX media_board ON media (board_id);
CREATE INDEX media_sha ON media (sha256);
CREATE INDEX media_orphaned ON media (orphaned_at) WHERE orphaned_at IS NOT NULL;
