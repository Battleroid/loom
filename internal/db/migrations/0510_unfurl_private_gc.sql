-- Link unfurls, security fixes (M5).
--
-- imported: a preview that came from an import archive. It is private to the
-- boards that reference it: its url_key is "imp:<id>" (never a sha256 hex,
-- so no cache lookup can find it), it is never refreshed in place, and it
-- never answers another board's POST /api/unfurl.
--
-- orphaned_at: set by the unfurl GC when no snapshot references the preview
-- and no recent unfurl request pins it, cleared when it comes back; the row
-- and its files go after the same grace periods as media.

ALTER TABLE unfurls ADD COLUMN imported INTEGER NOT NULL DEFAULT 0 CHECK (imported IN (0, 1));
ALTER TABLE unfurls ADD COLUMN orphaned_at INTEGER;
CREATE INDEX unfurls_orphaned ON unfurls (orphaned_at) WHERE orphaned_at IS NOT NULL;
