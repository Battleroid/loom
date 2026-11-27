-- Yjs storage for the sync sidecar (docs/contracts.md, "Internal API: Go").
-- last_seq is the per-board update counter: seqs start at 1 and keep
-- increasing even after a snapshot prunes the rows they were stored in.

CREATE TABLE board_docs (
  board_id        TEXT PRIMARY KEY REFERENCES boards (id) ON DELETE CASCADE,
  snapshot        BLOB,                       -- encoded Y.Doc state; NULL before the first snapshot
  snapshot_seq    INTEGER NOT NULL DEFAULT 0 CHECK (snapshot_seq >= 0),
  last_seq        INTEGER NOT NULL DEFAULT 0 CHECK (last_seq >= snapshot_seq),
  projection_json TEXT,                       -- docschema Projection of the snapshot
  snapshot_at     INTEGER,
  updated_at      INTEGER NOT NULL
) STRICT;

CREATE TABLE board_doc_updates (
  board_id   TEXT NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  seq        INTEGER NOT NULL,
  data       BLOB NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (board_id, seq)
) STRICT, WITHOUT ROWID;

-- Media and unfurl ids a board's latest snapshot references, replaced with
-- every snapshot (M4 and M5 use them for GC and export).
CREATE TABLE doc_refs (
  board_id TEXT NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  kind     TEXT NOT NULL CHECK (kind IN ('media', 'unfurl')),
  ref_id   TEXT NOT NULL,
  PRIMARY KEY (board_id, kind, ref_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX doc_refs_ref ON doc_refs (kind, ref_id);
