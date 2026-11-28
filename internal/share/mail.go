package share

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/access"
	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/web"
)

// Mail limits.
const (
	// MailPerHour is how many share emails (one per recipient) a user may
	// send an hour, link emails and member notifications together.
	MailPerHour = 20
	// MaxMailRecipients is how many addresses one request may name.
	MaxMailRecipients = 10
)

const siteName = "loom"

// mailer is the configured sender, or mail.Disabled.
func (s *Service) mailer() mail.Sender {
	if s.d.Mail == nil {
		return mail.Disabled{}
	}
	return s.d.Mail
}

// MailEnabled reports whether the share dialog offers email.
func (s *Service) MailEnabled() bool { return s.mailer().Enabled() }

// takeMail takes n of the user's hourly email allowance, all or none.
func (s *Service) takeMail(userID string, n int) (bool, time.Duration) {
	key := "mail:" + userID
	for i := 0; i < n; i++ {
		if ok, wait := s.mails.Allow(key); !ok {
			s.refundMail(userID, i)
			return false, wait
		}
	}
	return true, 0
}

func (s *Service) refundMail(userID string, n int) {
	for ; n > 0; n-- {
		s.mails.Refund("mail:" + userID)
	}
}

// senderName is how the sender appears in a message: display name, else username.
func (s *Service) senderName(ctx context.Context, userID string) string {
	var name string
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT coalesce(nullif(display_name, ''), username) FROM users WHERE id = ?`, userID).Scan(&name)
	if err != nil {
		return "Someone"
	}
	return name
}

// boardNames returns the board's and its project's names.
func (s *Service) boardNames(ctx context.Context, boardID string) (board, project string, err error) {
	err = s.d.DB.R.QueryRowContext(ctx, `SELECT b.name, p.name FROM boards b JOIN projects p ON p.id = b.project_id WHERE b.id = ?`, boardID).Scan(&board, &project)
	return
}

// userEmail returns an active user's address, "" when they have none.
func (s *Service) userEmail(ctx context.Context, userID string) (string, error) {
	var e sql.NullString
	if err := s.d.DB.R.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ? AND status = 'active'`, userID).Scan(&e); err != nil {
		return "", err
	}
	return e.String, nil
}

// AuditMail records that email was sent for a board, in the audit log. The
// addresses are kept (an admin can see who was told); the message and its
// link are not.
func (s *Store) AuditMail(ctx context.Context, actor accounts.AuditEntry, action, boardID string, details map[string]any) error {
	actor.Action, actor.Target, actor.Details = action, "board:"+boardID, details
	return s.db.Tx(ctx, func(tx *sql.Tx) error { return accounts.AuditTx(ctx, tx, actor) })
}

// linkEmailIn is the body of POST /api/boards/{id}/links/{link}/email.
type linkEmailIn struct {
	// Token is the link's own token: the part of the URL after /s/. The
	// server does not keep tokens, so only the page that just made the link
	// can send it. It is in the body, not the path, so request logs never
	// see it.
	Token string   `json:"token"`
	To    []string `json:"to"`
	Note  string   `json:"note"`
}

// emailLink handles POST /api/boards/{id}/links/{link}/email. It mails the
// link, built from a token the server checks, never from a URL the caller
// wrote, so loom cannot be made to send someone else's link.
func (s *Service) emailLink(w http.ResponseWriter, r *http.Request) {
	b, ok := s.ownerOf(w, r)
	if !ok {
		return
	}
	if !s.MailEnabled() {
		s.d.Errors.Error(w, r, http.StatusConflict, "Email is not set up on this server.")
		return
	}
	var in linkEmailIn
	if err := web.DecodeJSON(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	to, note, err := cleanRecipients(in.To, in.Note)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ctx := r.Context()
	l, err := s.store.LinkByToken(ctx, in.Token)
	if err != nil || l.BoardID != b.ID || l.ID != r.PathValue("link") {
		s.d.Errors.Error(w, r, http.StatusNotFound, "That link no longer works, so it can't be emailed. Make a new one.")
		return
	}
	p := auth.FromContext(ctx)
	if ok, wait := s.takeMail(p.UserID, len(to)); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		s.d.Errors.Error(w, r, http.StatusTooManyRequests, "You've sent as many share emails as allowed for now. Try again in "+waitWords(wait)+".")
		return
	}
	board, project, err := s.boardNames(ctx, b.ID)
	if err != nil {
		s.refundMail(p.UserID, len(to))
		s.serverError(w, r, err)
		return
	}
	by := s.senderName(ctx, p.UserID)
	what := "Anyone with this link can look at the board. You don't need an account."
	if l.Kind == KindEdit {
		what = "This link lets you edit the board. You'll be asked to sign in first."
	}
	if l.ExpiresAt != nil {
		what += " It stops working on " + l.ExpiresAt.UTC().Format("2 January 2006") + "."
	}
	url := s.linkURL(in.Token)
	sent := make([]string, 0, len(to))
	for _, addr := range to {
		m := mail.BoardSharedEmail(mail.ShareData{Site: siteName, To: addr, By: by, Board: board, Project: project, URL: url, Access: what, Note: note})
		if err := s.mailer().Send(ctx, m); err != nil {
			s.refundMail(p.UserID, len(to)-len(sent))
			s.d.Log.WarnContext(ctx, "share email not queued", "board", b.ID, "queued", len(sent), "err", err)
			if len(sent) > 0 {
				s.auditMail(r, "link.email", b.ID, map[string]any{"link": l.ID, "kind": l.Kind, "to": sent})
			}
			s.d.Errors.Error(w, r, http.StatusServiceUnavailable, "Email is backed up right now. Try again in a minute.")
			return
		}
		sent = append(sent, addr)
	}
	s.auditMail(r, "link.email", b.ID, map[string]any{"link": l.ID, "kind": l.Kind, "to": sent})
	web.JSON(w, http.StatusOK, map[string]any{"sent": len(sent)})
}

func (s *Service) auditMail(r *http.Request, action, boardID string, details map[string]any) {
	if err := s.store.AuditMail(r.Context(), accounts.Actor(r), action, boardID, details); err != nil {
		s.d.Log.ErrorContext(r.Context(), "audit mail", "action", action, "err", err)
	}
}

// cleanRecipients validates a request's addresses and note. Addresses are
// bare local@domain, de-duplicated without regard to case, and at most
// MaxMailRecipients; the note is at most mail.MaxNote characters.
func cleanRecipients(raw []string, note string) ([]string, string, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > mail.MaxNote {
		return nil, "", web.Errorf(http.StatusUnprocessableEntity, "A note is at most %d characters.", mail.MaxNote)
	}
	var out []string
	seen := map[string]bool{}
	for _, a := range raw {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		addr, err := accounts.NormalizeEmail(a)
		if err != nil {
			return nil, "", web.Errorf(http.StatusUnprocessableEntity, "“%s” is not an email address.", truncate(a, 40))
		}
		if k := strings.ToLower(addr); !seen[k] {
			seen[k] = true
			out = append(out, addr)
		}
	}
	switch {
	case len(out) == 0:
		return nil, "", web.Errorf(http.StatusUnprocessableEntity, "Add at least one email address.")
	case len(out) > MaxMailRecipients:
		return nil, "", web.Errorf(http.StatusUnprocessableEntity, "Email at most %d people at a time.", MaxMailRecipients)
	}
	return out, note, nil
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// notifyMember mails a person just added to a board, when they have an
// address. It says nothing about whether they have one (the member list
// never shows addresses, so neither may this): it returns a sentence for the
// sender only when something went wrong that is not about the address.
func (s *Service) notifyMember(r *http.Request, b *access.Board, userID string, role access.Role) string {
	if !s.MailEnabled() {
		return ""
	}
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if p.UserID == userID {
		return ""
	}
	const failed = "They were added, but the email could not be sent."
	// The allowance comes first and is spent or refunded the same way for
	// everyone, so the answer (the limit sentence included) is the same
	// whether or not the person has an address.
	if ok, wait := s.takeMail(p.UserID, 1); !ok {
		return "They were added, but you've sent as many emails as allowed for now. Try again in " + waitWords(wait) + "."
	}
	addr, err := s.userEmail(ctx, userID)
	if err != nil {
		s.refundMail(p.UserID, 1)
		s.d.Log.WarnContext(ctx, "member email lookup", "err", err)
		return failed
	}
	if addr == "" {
		s.refundMail(p.UserID, 1)
		return ""
	}
	board, project, err := s.boardNames(ctx, b.ID)
	if err != nil {
		s.refundMail(p.UserID, 1)
		return failed
	}
	what := map[access.Role]string{
		access.Viewer: "You can look at the board.",
		access.Editor: "You can edit the board.",
		access.Owner:  "You can edit the board and manage who has access to it.",
	}[role]
	m := mail.BoardSharedEmail(mail.ShareData{Site: siteName, To: addr, By: s.senderName(ctx, p.UserID), Board: board, Project: project,
		URL: s.d.Origin + "/b/" + b.ID, Access: what + " Sign in with your " + siteName + " account to open it."})
	if err := s.mailer().Send(ctx, m); err != nil {
		s.refundMail(p.UserID, 1)
		s.d.Log.WarnContext(ctx, "member email not queued", "board", b.ID, "err", err)
		return failed
	}
	s.auditMail(r, "member.notify", b.ID, map[string]any{"user": userID, "role": string(role)})
	return ""
}
