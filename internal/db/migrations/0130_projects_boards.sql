-- Projects hold boards. Access in M0: the project owner and site admins are
-- owners of every board in it (internal/access). M1 adds members (0200).

CREATE TABLE projects (
  id          TEXT PRIMARY KEY,
  slug        TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL,
  owner_id    TEXT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
  created_at  INTEGER NOT NULL,
  archived_at INTEGER
) STRICT;
CREATE INDEX projects_owner ON projects (owner_id);

CREATE TABLE boards (
  id            TEXT PRIMARY KEY,
  project_id    TEXT NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name          TEXT NOT NULL,
  slug          TEXT NOT NULL,
  settings_json TEXT NOT NULL DEFAULT '{}',
  created_by    TEXT REFERENCES users (id) ON DELETE SET NULL,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  deleted_at    INTEGER                       -- soft delete; the internal API answers 404
) STRICT;
CREATE INDEX boards_project ON boards (project_id);
CREATE UNIQUE INDEX boards_slug ON boards (project_id, slug) WHERE deleted_at IS NULL;
