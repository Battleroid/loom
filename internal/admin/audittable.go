package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Battleroid/loom/internal/avatars"
)

// The audit page is a kit TableTools table (pb-dt): the kit draws the rows
// from a JSON block of {columns, rows}, and each row expands to its details
// as a label/value list. Filters and paging stay on the server (the form
// and the pager), so the table has no search, sort or CSV, which would act
// on one page only. js/admin.js decorates the cells the kit draws as text:
// the time becomes relative (exact on hover), the actor gets an avatar, the
// action its badge, and the expansion a "Raw" toggle with the JSON.

// dtTable is a TableTools JSON block.
type dtTable struct {
	Columns []dtColumn `json:"columns"`
	Rows    []dtRow    `json:"rows"`
}

// dtColumn is one TableTools column. Sort is always sent (false): the
// server orders the log.
type dtColumn struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Mono  bool   `json:"mono,omitempty"`
	Width int    `json:"width,omitempty"`
	Sort  bool   `json:"sort"`
}

// dtRow is one entry: the cells the kit draws (at, actor, action, target,
// ip), what admin.js decorates them with, and the expansion.
type dtRow struct {
	ID     int64   `json:"id"`
	At     string  `json:"at"`               // compact UTC, the text without script
	AtISO  string  `json:"atIso"`            // for the relative time
	AtFull string  `json:"atFull"`           // the tooltip
	Actor  string  `json:"actor"`            // "@ann" or "system"
	Name   string  `json:"name"`             // the avatar's name ("" for system)
	Avatar string  `json:"avatar,omitempty"` // the picture's URL; none: initials
	Action string  `json:"action"`
	Status string  `json:"status"` // the action badge's status
	Target string  `json:"target"` // a short label
	IP     string  `json:"ip"`
	Raw    string  `json:"raw,omitempty"` // the details as stored, indented
	Detail dtPairs `json:"detail"`
}

// dtPairs is an expansion, label → value, kept in order (a map would sort
// its keys).
type dtPairs [][2]string

func (p dtPairs) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range p {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(kv[0])
		v, _ := json.Marshal(kv[1])
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

var auditColumns = []dtColumn{
	{Key: "at", Label: "When", Width: 140},
	{Key: "actor", Label: "Who", Width: 170},
	{Key: "action", Label: "Action", Mono: true, Width: 190},
	{Key: "target", Label: "Target", Width: 250},
	{Key: "ip", Label: "IP", Mono: true, Width: 130},
}

// auditTable builds the page's table from one page of rows.
func (s *Service) auditTable(ctx context.Context, rows []AuditRow) dtTable {
	t := dtTable{Columns: auditColumns, Rows: make([]dtRow, 0, len(rows))}
	names := map[string]string{} // user id -> "@name", for details that name a user
	actorIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.ActorID != "" {
			actorIDs = append(actorIDs, r.ActorID)
		}
	}
	pics := avatars.URLs(ctx, s.d.DB.R, actorIDs)
	for _, r := range rows {
		actor, name := "system", ""
		if r.Actor != "" {
			actor, name = "@"+r.Actor, r.Actor
		}
		target := r.TargetLabel
		if target == "" {
			target = r.Target
		}
		if target == "" {
			target = "—"
		}
		ip := r.IP
		if ip == "" {
			ip = "—"
		}
		d := dtPairs{{"Time", r.At.UTC().Format("2006-01-02 15:04:05") + " UTC"}}
		switch {
		case r.TargetLabel != "" && r.Target != "":
			d = append(d, [2]string{"Target", r.TargetLabel + " (" + r.Target + ")"})
		case r.Target != "":
			d = append(d, [2]string{"Target", r.Target})
		}
		if r.IP != "" {
			d = append(d, [2]string{"IP address", r.IP})
		}
		d = append(d, s.humanDetails(ctx, r.Details, names)...)
		raw := ""
		if len(r.Details) > 0 {
			b, _ := json.MarshalIndent(r.Details, "", "  ")
			raw = string(b)
		}
		t.Rows = append(t.Rows, dtRow{
			ID: r.ID, At: r.At.UTC().Format("2006-01-02 15:04"), AtISO: r.At.UTC().Format(time.RFC3339),
			AtFull: r.At.UTC().Format("2 Jan 2006, 15:04:05 UTC"),
			Actor:  actor, Name: name, Avatar: pics[r.ActorID], Action: r.Action, Status: r.Status(), Target: target, IP: ip, Raw: raw, Detail: d,
		})
	}
	return t
}

// detailOrder puts the most telling keys first; the rest follow by name.
var detailOrder = []string{"method", "via", "role", "from", "to", "kind", "email", "username", "displayName", "user", "invite",
	"expiresIn", "mustChange", "permissions", "ok", "error", "provider", "subject", "by", "user_agent", "userAgent", "ua", "request_id", "requestId"}

// detailLabels are the readable names of known keys.
var detailLabels = map[string]string{
	"method": "Method", "via": "Via", "role": "Role", "from": "From", "to": "To", "kind": "Kind", "email": "Email",
	"username": "Username", "displayName": "Display name", "user": "User", "invite": "Invite", "expiresIn": "Expires in",
	"mustChange": "Must change password", "permissions": "With members and links", "ok": "Succeeded", "error": "Error",
	"provider": "Provider", "subject": "Subject", "by": "Linked by", "passkey": "Passkey", "boards": "Boards", "via_link": "Via link",
	"user_agent": "User agent", "userAgent": "User agent", "ua": "User agent", "request_id": "Request id", "requestId": "Request id",
	"sso": "Single sign-on", "to_role": "New role",
}

// detailValues reword a few machine values.
var detailValues = map[string]map[string]string{
	"via":    {"cli": "command line", "sso": "single sign-on", "invite": "invite", "setup": "first-run setup", "retention": "retention purge"},
	"method": {"password+totp": "password + authenticator app", "password+recovery": "password + recovery code", "password+passkey": "password + passkey", "sso": "single sign-on", "setup": "first-run setup"},
	"by":     {"email": "matching email"},
}

func (s *Service) humanDetails(ctx context.Context, details map[string]any, names map[string]string) dtPairs {
	if len(details) == 0 {
		return nil
	}
	rank := map[string]int{}
	for i, k := range detailOrder {
		rank[k] = i + 1
	}
	keys := make([]string, 0, len(details))
	for k := range details {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, rj := rank[keys[i]], rank[keys[j]]
		switch {
		case ri != 0 && rj != 0:
			return ri < rj
		case ri != 0 || rj != 0:
			return ri != 0
		}
		return keys[i] < keys[j]
	})
	out := make(dtPairs, 0, len(keys))
	for _, k := range keys {
		label := detailLabels[k]
		if label == "" {
			label = humanKey(k)
		}
		out = append(out, [2]string{label, s.humanValue(ctx, k, details[k], names)})
	}
	return out
}

func (s *Service) humanValue(ctx context.Context, k string, v any, names map[string]string) string {
	switch x := v.(type) {
	case nil:
		return "—"
	case bool:
		if x {
			return "yes"
		}
		return "no"
	case float64:
		if k == "expiresIn" {
			return humanSeconds(int64(x))
		}
		if x == float64(int64(x)) {
			return fmt.Sprint(int64(x))
		}
		return fmt.Sprint(x)
	case string:
		if m := detailValues[k]; m != nil {
			if w, ok := m[x]; ok {
				return w
			}
		}
		if k == "user" && x != "" {
			if n, ok := names[x]; ok {
				return n
			}
			var u string
			if err := s.d.DB.R.QueryRowContext(ctx, `SELECT '@' || username FROM users WHERE id = ?`, x).Scan(&u); err == nil {
				names[x] = u
				return u
			}
			names[x] = x
		}
		if x == "" {
			return "—"
		}
		return x
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// humanSeconds is a duration in the largest whole unit: "7 days", "1 hour".
func humanSeconds(n int64) string {
	if n <= 0 {
		return "never"
	}
	for _, u := range []struct {
		secs int64
		one  string
	}{{86400, "day"}, {3600, "hour"}, {60, "minute"}} {
		if n >= u.secs && n%u.secs == 0 {
			c := n / u.secs
			if c == 1 {
				return "1 " + u.one
			}
			return fmt.Sprintf("%d %ss", c, u.one)
		}
	}
	return fmt.Sprintf("%d seconds", n)
}

// humanKey turns "expiresIn" or "request_id" into "Expires in", "Request id".
func humanKey(k string) string {
	var b strings.Builder
	for i, r := range k {
		switch {
		case r == '_' || r == '-' || r == '.':
			b.WriteByte(' ')
		case unicode.IsUpper(r) && i > 0:
			b.WriteByte(' ')
			b.WriteRune(unicode.ToLower(r))
		case i == 0:
			b.WriteRune(unicode.ToUpper(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
