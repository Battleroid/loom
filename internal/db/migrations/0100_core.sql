-- Core tables. Ids are 16 lowercase base32 characters (internal/ids);
-- timestamps are INTEGER unix milliseconds (UTC).

CREATE TABLE audit_log (
  id            INTEGER PRIMARY KEY,
  at            INTEGER NOT NULL,
  actor_user_id TEXT,                         -- NULL: CLI, SSO mapping, anonymous
  ip            TEXT,
  action        TEXT NOT NULL,                -- e.g. auth.login, project.create
  target        TEXT,                         -- e.g. user:<id>, board:<id>
  details       TEXT NOT NULL DEFAULT '{}'    -- JSON
) STRICT;
CREATE INDEX audit_log_at ON audit_log (at);
