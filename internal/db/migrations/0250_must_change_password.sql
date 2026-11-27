-- Integration (after M1-M5): accounts an admin creates (the CLI or
-- /admin/users) start with a temporary password. Until its owner changes
-- it, every page redirects to /password and every API call answers 403
-- (docs/contracts.md, "Admin"). The first-run /setup admin, SSO accounts
-- and accounts without a password are never flagged.
ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0, 1));
