-- Deleting a project (DELETE /api/projects/{p}) is a soft delete: deleted_at
-- here and on every live board in it. Deleting also sets archived_at when it
-- is unset, so every live-project check (archived_at IS NULL) keeps it out.
-- internal/purge removes the project for good once it has been deleted for
-- LOOM_DELETED_BOARD_RETENTION and its boards are gone.
ALTER TABLE projects ADD COLUMN deleted_at INTEGER;
CREATE INDEX projects_deleted ON projects (deleted_at) WHERE deleted_at IS NOT NULL;
