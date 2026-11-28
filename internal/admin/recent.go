package admin

import (
	"context"
	"net/url"
	"strings"

	"github.com/Battleroid/loom/internal/avatars"
)

// The overview's "Recent activity": the newest audit entries as a compact
// feed. A row shows what the audit page shows in its table (avatar and name,
// the action as a kit scope token, a short target, the time), without the
// expansion and the IP, and links into the full log. The audit page draws its
// rows in the browser (js/admin.js, scopeToken); this one is server-rendered,
// so the markup and the token's classes must stay in step with it.

// recentRows is how many entries the overview lists.
const recentRows = 10

// RecentRow is one audit entry on the overview.
type RecentRow struct {
	AuditRow
	Avatar string // the actor's picture URL; "" for none (the kit draws initials)
}

// Resource is the scope token's bold left part: "invite" of "invite.create".
func (a AuditRow) Resource() string {
	r, _, _ := strings.Cut(a.Action, ".")
	return r
}

// Verb is the scope token's right part: "create" of "invite.create", "login
// failed" of "auth.login_failed". Empty when the action has no dot.
func (a AuditRow) Verb() string {
	_, v, ok := strings.Cut(a.Action, ".")
	if !ok {
		return ""
	}
	return strings.NewReplacer(".", " ", "_", " ").Replace(v)
}

// Danger reports a removal or a failure: its token is red.
func (a AuditRow) Danger() bool {
	s := a.Status()
	return s == "down" || s == "warn"
}

// Access is the token's data-access: sign-ins (status ok) read plain, the rest accent.
func (a AuditRow) Access() string {
	if a.Status() == "ok" {
		return "read"
	}
	return "write"
}

// Shown is the target as a short label: the name where one is known, else the
// stored "kind:id", else "" (the cell shows a dash).
func (a AuditRow) Shown() string {
	if a.TargetLabel != "" {
		return a.TargetLabel
	}
	return a.Target
}

// ActorHref is the audit log filtered to the actor ("-" for none).
func (a AuditRow) ActorHref() string {
	who := a.Actor
	if who == "" {
		who = "-"
	}
	return "/admin/audit?" + url.Values{"actor": {who}}.Encode()
}

// RowHref is the audit log narrowed to this entry: its actor, its action and
// its day.
func (a AuditRow) RowHref() string {
	who := a.Actor
	if who == "" {
		who = "-"
	}
	day := a.At.UTC().Format("2006-01-02")
	return "/admin/audit?" + url.Values{"actor": {who}, "action": {a.Action}, "from": {day}, "to": {day}}.Encode()
}

// recent loads the newest entries with their actors' pictures.
func (s *Service) recent(ctx context.Context) ([]RecentRow, error) {
	p, err := s.audit(ctx, AuditFilter{Limit: recentRows})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(p.Rows))
	for _, r := range p.Rows {
		if r.ActorID != "" {
			ids = append(ids, r.ActorID)
		}
	}
	pics := avatars.URLs(ctx, s.d.DB.R, ids)
	out := make([]RecentRow, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = RecentRow{AuditRow: r, Avatar: pics[r.ActorID]}
	}
	return out, nil
}
