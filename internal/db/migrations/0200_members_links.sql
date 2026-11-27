-- M1: project and board members, share links, display names
-- (docs/contracts.md, "Permissions"). A user's role on a board is the
-- highest of their board_members row, their project_members row, owner if
-- they own the project, and owner if they are a site admin (internal/access).

-- Share links. The token is shown once, when the link is made; only its
-- SHA-256 is stored. A view link lets anyone with it read the board
-- anonymously (the loom_view cookie); an edit link makes a signed-in user
-- an editor (a board_members row with via_link_id).
CREATE TABLE share_links (
  id           TEXT PRIMARY KEY,
  board_id     TEXT NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  kind         TEXT NOT NULL CHECK (kind IN ('view', 'edit')),
  token_hash   BLOB NOT NULL UNIQUE,
  label        TEXT NOT NULL DEFAULT '',
  created_by   TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at   INTEGER NOT NULL,
  expires_at   INTEGER,                       -- NULL: never
  revoked_at   INTEGER,
  last_used_at INTEGER,
  uses         INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX share_links_board ON share_links (board_id);

CREATE TABLE project_members (
  project_id TEXT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('viewer', 'editor', 'owner')),
  added_by   TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (project_id, user_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX project_members_user ON project_members (user_id);

-- One row per (board, user). A row made by redeeming an edit link carries
-- via_link_id; revoking the link deletes it, or, when the user had an
-- explicit role before, puts prior_role back. An explicit change by an
-- owner clears both, so the row no longer depends on the link.
CREATE TABLE board_members (
  board_id    TEXT NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  user_id     TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  role        TEXT NOT NULL CHECK (role IN ('viewer', 'editor', 'owner')),
  via_link_id TEXT REFERENCES share_links (id) ON DELETE SET NULL,
  prior_role  TEXT CHECK (prior_role IN ('viewer', 'editor', 'owner')),
  added_by    TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL,
  PRIMARY KEY (board_id, user_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX board_members_user ON board_members (user_id);
CREATE INDEX board_members_link ON board_members (via_link_id) WHERE via_link_id IS NOT NULL;

-- The name people see (presence, member lists). NULL: the username.
ALTER TABLE users ADD COLUMN display_name TEXT;
