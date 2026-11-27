-- Accounts. A user has a password, an SSO identity, or both.

CREATE TABLE users (
  id                TEXT PRIMARY KEY,
  username          TEXT NOT NULL COLLATE NOCASE UNIQUE,
  email             TEXT COLLATE NOCASE UNIQUE,
  email_verified_at INTEGER,
  password_hash     TEXT,                     -- NULL: SSO only
  role              TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
  status            TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  created_at        INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  last_login_at     INTEGER
) STRICT;
