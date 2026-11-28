-- User avatars (internal/avatars). The upload is decoded, cropped to a square
-- and re-encoded at two sizes; only those are stored and served, never the
-- original. hash is the first 16 hex characters of the sha256 of the 256 px
-- image: it versions the URL (/avatars/{id}/{size}?v={hash}), so a changed
-- avatar is a new URL and the old one can be cached for a year.

CREATE TABLE user_avatars (
  user_id    TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  hash       TEXT NOT NULL CHECK (length(hash) = 16),
  mime       TEXT NOT NULL CHECK (mime IN ('image/png', 'image/jpeg')),
  img256     BLOB NOT NULL,
  img64      BLOB NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;
