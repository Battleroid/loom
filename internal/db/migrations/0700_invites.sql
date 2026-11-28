-- M7: site invites (internal/invites, docs/admin.md). An admin makes a
-- one-time link, or sends one by email; whoever opens it picks a username
-- and password (or continues with SSO) and gets an account. The token is
-- shown once, when the invite is made; only its SHA-256 is stored.
CREATE TABLE invites (
  id         TEXT PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,
  kind       TEXT NOT NULL CHECK (kind IN ('link', 'email')),
  email      TEXT NOT NULL DEFAULT '',          -- pre-fill (link) or recipient (email); '' none
  role       TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
  next       TEXT NOT NULL DEFAULT '',          -- where the new user lands ('' home); a relative path
  created_by TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER,                           -- NULL: never
  sent_at    INTEGER,                           -- email invites: when the mail was handed to the sender
  used_at    INTEGER,
  used_by    TEXT REFERENCES users (id) ON DELETE SET NULL,
  revoked_at INTEGER,
  revoked_by TEXT REFERENCES users (id) ON DELETE SET NULL
) STRICT;
CREATE INDEX invites_created ON invites (created_at);
