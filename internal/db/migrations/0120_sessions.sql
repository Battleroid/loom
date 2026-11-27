-- Browser sessions and SSO identities. Session ids are stored only as the
-- SHA-256 of the cookie value.

CREATE TABLE sessions (
  id           BLOB PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  created_at   INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,              -- throttled; idle expiry counts from here
  expires_at   INTEGER NOT NULL,              -- absolute expiry
  ip           TEXT,
  user_agent   TEXT
) STRICT;
CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expires ON sessions (expires_at);

CREATE TABLE user_identities (
  id             INTEGER PRIMARY KEY,
  user_id        TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  provider       TEXT NOT NULL,               -- OIDC issuer URL
  subject        TEXT NOT NULL,               -- the provider's stable user id (sub)
  username       TEXT,                        -- last preferred_username
  email          TEXT,                        -- last email
  email_verified INTEGER NOT NULL DEFAULT 0 CHECK (email_verified IN (0, 1)),
  groups         TEXT NOT NULL DEFAULT '[]',  -- last groups claim, JSON array
  created_at     INTEGER NOT NULL,
  last_login_at  INTEGER,
  UNIQUE (provider, subject),
  UNIQUE (user_id, provider)
) STRICT;
