package mail

import (
	"context"
	"errors"
	"fmt"
	"net/textproto"
	"time"

	gomail "github.com/wneessen/go-mail"

	"github.com/Battleroid/loom/internal/config"
)

// SMTP delivers mail through an SMTP server, one connection per message:
// loom sends little mail, and nothing idles. It is synchronous; wrap it in a
// Queue so a slow server never holds up a request.
type SMTP struct {
	cfg     config.SMTP
	timeout time.Duration
}

// NewSMTP returns a sender for cfg. TLS modes: "starttls" (the connection is
// upgraded, and sending is refused if the server will not), "tls" (TLS from
// the first byte) and "none" (plain text, for a local relay such as Mailpit).
func NewSMTP(cfg config.SMTP) *SMTP {
	return &SMTP{cfg: cfg, timeout: 15 * time.Second}
}

// Enabled implements Sender.
func (*SMTP) Enabled() bool { return true }

func (s *SMTP) client() (*gomail.Client, error) {
	opts := []gomail.Option{gomail.WithTimeout(s.timeout), gomail.WithPort(s.cfg.Port)}
	switch s.cfg.TLS {
	case "tls":
		opts = append(opts, gomail.WithSSL())
	case "starttls":
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	case "none":
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	default:
		return nil, fmt.Errorf("smtp: unknown TLS mode %q", s.cfg.TLS)
	}
	if s.cfg.Username != "" {
		opts = append(opts,
			gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover),
			gomail.WithUsername(s.cfg.Username),
			gomail.WithPassword(s.cfg.Password))
	}
	return gomail.NewClient(s.cfg.Host, opts...)
}

// Send implements Sender. Errors name the server and what it said, never the
// message (its link carries a token) and never the password.
func (s *SMTP) Send(ctx context.Context, m Message) error {
	if len(m.To) == 0 {
		return errors.New("smtp: no recipients")
	}
	msg := gomail.NewMsg()
	if err := msg.From(s.cfg.From); err != nil {
		return fmt.Errorf("smtp: from address: %w", err)
	}
	if err := msg.To(m.To...); err != nil {
		return fmt.Errorf("smtp: recipient: %w", err)
	}
	if m.ReplyTo != "" {
		if err := msg.ReplyTo(m.ReplyTo); err != nil {
			return fmt.Errorf("smtp: reply-to: %w", err)
		}
	}
	msg.Subject(m.Subject)
	msg.SetDate()
	msg.SetMessageID()
	msg.SetGenHeader("Auto-Submitted", "auto-generated")
	msg.SetBodyString(gomail.TypeTextPlain, m.Text)
	if m.HTML != "" {
		msg.AddAlternativeString(gomail.TypeTextHTML, m.HTML)
	}
	c, err := s.client()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*s.timeout)
	defer cancel()
	if err := c.DialAndSendWithContext(ctx, msg); err != nil {
		return &SendError{Host: s.cfg.Host, Port: s.cfg.Port, Temporary: temporary(err), err: err}
	}
	return nil
}

// SendError is a failed delivery. Its text names the server and the
// server's own answer, nothing from the message.
type SendError struct {
	Host      string
	Port      int
	Temporary bool // worth retrying
	err       error
}

func (e *SendError) Error() string {
	return fmt.Sprintf("smtp: send via %s:%d: %v", e.Host, e.Port, e.err)
}

func (e *SendError) Unwrap() error { return e.err }

// temporary reports whether err may go away: a network failure, a timeout or
// a 4xx answer. A 5xx answer (bad address, refused login) will not.
func temporary(err error) bool {
	var se *gomail.SendError
	if errors.As(err, &se) {
		return se.IsTemp()
	}
	var te *textproto.Error // a refused login, for one
	if errors.As(err, &te) {
		return te.Code/100 == 4
	}
	return true
}
