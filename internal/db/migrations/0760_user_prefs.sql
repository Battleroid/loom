-- Personal preferences (post-0.1 round, M7 range). One JSON object per user,
-- read and written whole by GET/PUT /api/me/prefs (internal/prefs). Keys are
-- validated by the server; today only linkShow ("post" or "media"), the
-- layout a newly pasted link card takes when its board has no default.

CREATE TABLE user_prefs (
  user_id    TEXT PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  prefs_json TEXT NOT NULL CHECK (json_valid(prefs_json) AND json_type(prefs_json) = 'object'),
  updated_at INTEGER NOT NULL
) STRICT;
