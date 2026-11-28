package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/db"
)

// The audit reader: /admin/audit and GET /api/admin/audit page through
// audit_log newest first, by id (keyset), filtered by actor, action and
// date. Rows are written by accounts.AuditTx and its callers.

const (
	auditPageSize = 50
	auditMaxPage  = 200
)

// auditCategories are the action prefixes the filter offers ("user" is
// every user.* action).
var auditCategories = []string{"auth", "user", "mfa", "invite", "sso", "link", "member", "project", "board", "mail"}

// AuditFilter narrows the log.
type AuditFilter struct {
	Actor  string // a username; "-" is entries with no actor (CLI, SSO mapping, anonymous)
	Action string // an exact action ("auth.login"), or a category ("auth" or "auth.*")
	From   string // YYYY-MM-DD, UTC, inclusive
	To     string // YYYY-MM-DD, UTC, inclusive
	Before int64  // ids below this (older)
	After  int64  // ids above this (newer)
	Limit  int
}

// Query is the filter as URL query parameters, without the paging.
func (f AuditFilter) Query() string {
	q := make([]string, 0, 4)
	add := func(k, v string) {
		if v != "" {
			q = append(q, k+"="+url.QueryEscape(v))
		}
	}
	add("actor", f.Actor)
	add("action", f.Action)
	add("from", f.From)
	add("to", f.To)
	return strings.Join(q, "&")
}

// Active reports whether any filter is set.
func (f AuditFilter) Active() bool {
	return f.Actor != "" || f.Action != "" || f.From != "" || f.To != ""
}

// AuditRow is one entry as the reader shows it.
type AuditRow struct {
	ID          int64          `json:"id"`
	At          time.Time      `json:"at"`
	ActorID     string         `json:"actorId"`
	Actor       string         `json:"actor"` // username, or "" for none
	IP          string         `json:"ip"`
	Action      string         `json:"action"`
	Target      string         `json:"target"`      // as stored, e.g. "user:<id>"
	TargetLabel string         `json:"targetLabel"` // a name for it where one is known
	Details     map[string]any `json:"details"`
}

// Category is the action's prefix ("auth" for "auth.login").
func (a AuditRow) Category() string {
	c, _, _ := strings.Cut(a.Action, ".")
	return c
}

// Status is the badge status for the action.
func (a AuditRow) Status() string {
	switch {
	case strings.Contains(a.Action, "fail") || strings.HasSuffix(a.Action, "clone"):
		return "down"
	case strings.Contains(a.Action, "delete") || strings.Contains(a.Action, "disable") || strings.Contains(a.Action, "revoke") ||
		strings.Contains(a.Action, "remove") || strings.Contains(a.Action, "reset") || strings.Contains(a.Action, "purge"):
		return "warn"
	case strings.HasPrefix(a.Action, "auth.login"):
		return "ok"
	}
	return "info"
}

// DetailText is the details as short "key value" pairs.
func (a AuditRow) DetailText() string {
	if len(a.Details) == 0 {
		return ""
	}
	b, _ := json.Marshal(a.Details)
	s := string(b)
	if len(s) > 160 {
		s = s[:157] + "…"
	}
	return s
}

// AuditPage is one page of the log.
type AuditPage struct {
	Rows  []AuditRow
	Older int64 // the before= cursor for the next older page; 0: none
	Newer int64 // the after= cursor for the next newer page; 0: none
	// From, To and Total place the page among the matching entries
	// ("51–100 of 312"); 0 when the page is empty.
	From, To, Total int
}

var errNoSuchActor = errors.New("admin: no such actor")

func parseAuditFilter(r *http.Request) (AuditFilter, string) {
	q := r.URL.Query()
	f := AuditFilter{
		Actor:  strings.TrimPrefix(strings.TrimSpace(q.Get("actor")), "@"),
		Action: strings.TrimSpace(q.Get("action")),
		From:   strings.TrimSpace(q.Get("from")),
		To:     strings.TrimSpace(q.Get("to")),
		Limit:  auditPageSize,
	}
	f.Before, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	f.After, _ = strconv.ParseInt(q.Get("after"), 10, 64)
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		f.Limit = min(n, auditMaxPage)
	}
	msg := ""
	for _, d := range []*string{&f.From, &f.To} {
		if *d == "" {
			continue
		}
		if _, err := time.Parse(time.DateOnly, *d); err != nil {
			msg, *d = "Dates are yyyy-mm-dd.", ""
		}
	}
	if len(f.Action) > 64 || len(f.Actor) > 64 {
		f.Action, f.Actor, msg = "", "", "That filter is too long."
	}
	return f, msg
}

func (s *Service) audit(ctx context.Context, f AuditFilter) (*AuditPage, error) {
	if f.Limit <= 0 {
		f.Limit = auditPageSize
	}
	where, args := []string{"1 = 1"}, []any{}
	switch f.Actor {
	case "":
	case "-":
		where = append(where, "a.actor_user_id IS NULL")
	default:
		u, err := s.d.Accounts.Store().UserByUsername(ctx, f.Actor)
		if err != nil {
			return nil, errNoSuchActor
		}
		where, args = append(where, "a.actor_user_id = ?"), append(args, u.ID)
	}
	if act := strings.TrimSuffix(f.Action, ".*"); act != "" {
		if strings.Contains(act, ".") {
			where, args = append(where, "a.action = ?"), append(args, act)
		} else {
			// A category: "auth" matches auth.login, auth.login_failed, ...
			where, args = append(where, "a.action >= ? AND a.action < ?"), append(args, act+".", act+"/")
		}
	}
	if t, err := time.Parse(time.DateOnly, f.From); err == nil {
		where, args = append(where, "a.at >= ?"), append(args, db.Millis(t))
	}
	if t, err := time.Parse(time.DateOnly, f.To); err == nil {
		where, args = append(where, "a.at < ?"), append(args, db.Millis(t.Add(24*time.Hour)))
	}
	base, baseArgs := strings.Join(where, " AND "), args
	order := "DESC"
	switch {
	case f.After > 0:
		where, args, order = append(where, "a.id > ?"), append(args, f.After), "ASC"
	case f.Before > 0:
		where, args = append(where, "a.id < ?"), append(args, f.Before)
	}
	q := `SELECT a.id, a.at, coalesce(a.actor_user_id, ''), coalesce(u.username, ''), coalesce(a.ip, ''), a.action, coalesce(a.target, ''), a.details
		FROM audit_log a LEFT JOIN users u ON u.id = a.actor_user_id
		WHERE ` + strings.Join(where, " AND ") + ` ORDER BY a.id ` + order + ` LIMIT ?` // #nosec G202 -- the clauses are constants from this file
	rows, err := s.d.DB.R.QueryContext(ctx, q, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	out := []AuditRow{}
	for rows.Next() {
		var (
			a       AuditRow
			at      int64
			details string
		)
		if err := rows.Scan(&a.ID, &at, &a.ActorID, &a.Actor, &a.IP, &a.Action, &a.Target, &details); err != nil {
			_ = rows.Close()
			return nil, err
		}
		a.At = db.Time(at)
		if details != "" && details != "{}" {
			_ = json.Unmarshal([]byte(details), &a.Details)
		}
		out = append(out, a)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if order == "ASC" { // newest first on screen
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	p := &AuditPage{Rows: out}
	if len(out) > 0 {
		// The cursors exist only when a matching entry lies beyond them.
		beyond := func(cmp string, id int64) (bool, error) {
			var ok bool
			err := s.d.DB.R.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM audit_log a WHERE `+base+` AND a.id `+cmp+` ?)`, append(append([]any{}, baseArgs...), id)...).Scan(&ok) // #nosec G202 -- constants from this file
			return ok, err
		}
		first, last := out[0].ID, out[len(out)-1].ID
		older, err := beyond("<", last)
		if err != nil {
			return nil, err
		}
		newer, err := beyond(">", first)
		if err != nil {
			return nil, err
		}
		if older {
			p.Older = last
		}
		if newer {
			p.Newer = first
		}
		count := func(extra string, args ...any) (int, error) {
			var n int
			err := s.d.DB.R.QueryRowContext(ctx, `SELECT count(*) FROM audit_log a WHERE `+base+extra, append(append([]any{}, baseArgs...), args...)...).Scan(&n) // #nosec G202 -- constants from this file
			return n, err
		}
		if p.Total, err = count(""); err != nil {
			return nil, err
		}
		above, err := count(" AND a.id > ?", first)
		if err != nil {
			return nil, err
		}
		p.From, p.To = above+1, above+len(out)
	}
	return p, s.labelTargets(ctx, p.Rows)
}

// labelTargets names the users, boards, projects and invites rows point at.
func (s *Service) labelTargets(ctx context.Context, rows []AuditRow) error {
	tables := map[string]string{
		"user":    `SELECT '@' || username FROM users WHERE id = ?`,
		"board":   `SELECT name FROM boards WHERE id = ?`,
		"project": `SELECT name FROM projects WHERE id = ?`,
		"invite":  `SELECT CASE WHEN email != '' THEN 'invite for ' || email ELSE kind || ' invite' END FROM invites WHERE id = ?`,
	}
	seen := map[string]string{}
	for i := range rows {
		t := rows[i].Target
		if t == "" {
			continue
		}
		if l, ok := seen[t]; ok {
			rows[i].TargetLabel = l
			continue
		}
		kind, id, _ := strings.Cut(t, ":")
		q, ok := tables[kind]
		label := ""
		if ok {
			var name string
			if err := s.d.DB.R.QueryRowContext(ctx, q, id).Scan(&name); err == nil {
				label = name
			}
		}
		seen[t], rows[i].TargetLabel = label, label
	}
	return nil
}

// auditActions lists every action in the log, for the filter's suggestions.
func (s *Service) auditActions(ctx context.Context) ([]string, error) {
	rows, err := s.d.DB.R.QueryContext(ctx, `SELECT DISTINCT action FROM audit_log ORDER BY action`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Href is the audit page's link to the page before or after the entry id,
// keeping the filters.
func (f AuditFilter) Href(dir string, id int64) string {
	q := f.Query()
	if q != "" {
		q += "&"
	}
	return "/admin/audit?" + q + dir + "=" + strconv.FormatInt(id, 10)
}
