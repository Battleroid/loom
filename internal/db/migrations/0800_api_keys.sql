-- Personal API keys (internal/keys, docs/api.md). A key is "loom_" plus 32
-- random bytes in base64url, shown once when it is made; only its SHA-256
-- is stored. A key carries a subset of the scopes (library:write,
-- library:read) and works only on routes declared with web.Scope.
-- last_used_at and last_used_ip are written in batches, not per request;
-- use_audited_at throttles the key.use audit row to one an hour.

CREATE TABLE api_keys (
  id             TEXT PRIMARY KEY,
  user_id        TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name           TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
  token_hash     BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  hint           TEXT NOT NULL,                -- the token's last 4 characters, shown as loom_…abcd
  scopes         TEXT NOT NULL CHECK (json_valid(scopes) AND json_type(scopes) = 'array' AND json_array_length(scopes) > 0),
  created_at     INTEGER NOT NULL,
  expires_at     INTEGER,                      -- NULL: never
  last_used_at   INTEGER,
  last_used_ip   TEXT,
  use_audited_at INTEGER,
  revoked_at     INTEGER
) STRICT;
CREATE INDEX api_keys_user ON api_keys (user_id, created_at);

-- A new password (changed by the user, reset by an admin or the CLI) or a
-- disabled account revokes every key the user has, as it ends their
-- sessions: whoever had the account may have made a key. Triggers, so
-- every path that changes users is covered. Audited as key.revoke_all.
-- A rehash at sign-in (the same password under new argon2 parameters,
-- accounts.Store.Rehash) leaves updated_at alone and revokes nothing.
CREATE TRIGGER api_keys_revoke_on_password AFTER UPDATE OF password_hash ON users
WHEN NEW.password_hash IS NOT OLD.password_hash AND NEW.updated_at IS NOT OLD.updated_at
BEGIN
  INSERT INTO audit_log (at, action, target, details)
    SELECT CAST(unixepoch('subsec') * 1000 AS INTEGER), 'key.revoke_all', 'user:' || NEW.id,
      json_object('reason', 'password', 'keys', count(*))
    FROM api_keys WHERE user_id = NEW.id AND revoked_at IS NULL
    HAVING count(*) > 0;
  UPDATE api_keys SET revoked_at = CAST(unixepoch('subsec') * 1000 AS INTEGER)
    WHERE user_id = NEW.id AND revoked_at IS NULL;
END;

CREATE TRIGGER api_keys_revoke_on_disable AFTER UPDATE OF status ON users
WHEN NEW.status = 'disabled' AND OLD.status IS NOT 'disabled'
BEGIN
  INSERT INTO audit_log (at, action, target, details)
    SELECT CAST(unixepoch('subsec') * 1000 AS INTEGER), 'key.revoke_all', 'user:' || NEW.id,
      json_object('reason', 'disabled', 'keys', count(*))
    FROM api_keys WHERE user_id = NEW.id AND revoked_at IS NULL
    HAVING count(*) > 0;
  UPDATE api_keys SET revoked_at = CAST(unixepoch('subsec') * 1000 AS INTEGER)
    WHERE user_id = NEW.id AND revoked_at IS NULL;
END;
