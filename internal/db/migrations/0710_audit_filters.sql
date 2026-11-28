-- M7: the admin audit log filters by actor and by action, newest first
-- (internal/admin, /admin/audit).
CREATE INDEX audit_log_actor ON audit_log (actor_user_id, id);
CREATE INDEX audit_log_action ON audit_log (action, id);
