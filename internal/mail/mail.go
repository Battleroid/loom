// Package mail sends loom's outgoing email: site invites, board share links and
// member notifications. Sender is the interface feature packages use; the SMTP
// implementation (LOOM_SMTP_*) lives beside it. With SMTP unset, Disabled is
// used and every email option in the UI is hidden.
package mail

import (
	"context"
	"errors"
)

// Message is one email. Text is required; HTML is optional and, when set, is
// sent as the alternative part. To holds bare addresses.
type Message struct {
	To      []string
	Subject string
	Text    string
	HTML    string
	// ReplyTo, when set, is the address replies go to (e.g. the inviting user).
	ReplyTo string
}

// Sender sends mail. Enabled reports whether sending is configured; callers
// hide email options when it is false.
type Sender interface {
	Enabled() bool
	Send(ctx context.Context, m Message) error
}

// ErrDisabled is returned by Disabled.Send.
var ErrDisabled = errors.New("mail: sending is not configured")

// Disabled is the Sender used when SMTP is not configured.
type Disabled struct{}

func (Disabled) Enabled() bool                       { return false }
func (Disabled) Send(context.Context, Message) error { return ErrDisabled }
