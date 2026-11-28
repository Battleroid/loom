package app_test

import (
	"testing"

	"github.com/Battleroid/loom/internal/mail"
	"github.com/Battleroid/loom/internal/testutil"
)

// App.Mail is mail.Disabled without LOOM_SMTP_HOST, a queued SMTP sender
// with it, and whatever Options.Mail says when a test injects one.
func TestAppMail(t *testing.T) {
	if s := testutil.NewServer(t); s.App.Mail.Enabled() {
		t.Errorf("mail is on without LOOM_SMTP_HOST: %T", s.App.Mail)
	} else if _, ok := s.App.Mail.(mail.Disabled); !ok {
		t.Errorf("want mail.Disabled, got %T", s.App.Mail)
	}

	s := testutil.NewServer(t, testutil.Env("SMTP_HOST", "mail.invalid"), testutil.Env("SMTP_FROM", "loom <loom@example.com>"))
	if _, ok := s.App.Mail.(*mail.Queue); !ok || !s.App.Mail.Enabled() {
		t.Errorf("want a queued sender, got %T", s.App.Mail)
	}

	fake := &mail.Fake{}
	if s := testutil.NewServer(t, testutil.Env("SMTP_HOST", "mail.invalid"), testutil.Env("SMTP_FROM", "a@example.com"), testutil.Mail(fake)); s.App.Mail != mail.Sender(fake) {
		t.Errorf("Options.Mail was not used: %T", s.App.Mail)
	}
}
