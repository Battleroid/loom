package mail

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/config"
)

// fakeSMTP is an in-process SMTP server. It accepts any number of plain-text
// sessions, records each DATA section and can fail on demand.
type fakeSMTP struct {
	ln   net.Listener
	mu   sync.Mutex
	got  []string // DATA sections
	temp int      // answer the next N DATA commands with 451
	auth bool     // advertise AUTH and reject every attempt with 535
	cmds []string // every command line seen
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSMTP{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.session(c)
		}
	}()
	return f
}

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) messages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

func (f *fakeSMTP) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cmds...)
}

func (f *fakeSMTP) session(c net.Conn) {
	defer func() { _ = c.Close() }()
	r := bufio.NewReader(c)
	say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	say("220 fake ESMTP")
	var data strings.Builder
	inData := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		if inData {
			if line == ".\r\n" {
				inData = false
				f.mu.Lock()
				f.got = append(f.got, data.String())
				data.Reset()
				f.mu.Unlock()
				say("250 queued")
				continue
			}
			data.WriteString(line)
			continue
		}
		f.mu.Lock()
		f.cmds = append(f.cmds, strings.TrimSpace(line))
		f.mu.Unlock()
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250-fake")
			if f.auth {
				say("250-AUTH CRAM-MD5")
			}
			say("250 8BITMIME")
		case strings.HasPrefix(cmd, "AUTH"):
			say("535 5.7.8 credentials rejected")
		case strings.HasPrefix(cmd, "DATA"):
			f.mu.Lock()
			if f.temp > 0 {
				f.temp--
				f.mu.Unlock()
				say("451 4.3.0 try again later")
				continue
			}
			f.mu.Unlock()
			inData = true
			say("354 go ahead")
		case strings.HasPrefix(cmd, "QUIT"):
			say("221 bye")
			return
		default: // MAIL, RCPT, NOOP, RSET
			say("250 ok")
		}
	}
}

func cfgFor(f *fakeSMTP) config.SMTP {
	return config.SMTP{Host: "127.0.0.1", Port: f.port(), TLS: "none", From: "loom <loom@example.com>"}
}

// syncBuf is a log sink the worker goroutine and the test can share.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

// runQueue starts q and returns a stop function that waits for it to finish.
func runQueue(q *Queue) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	return ctx, func() { cancel(); <-done }
}

func TestSMTPNoTLS(t *testing.T) {
	f := newFakeSMTP(t)
	s := NewSMTP(cfgFor(f))
	err := s.Send(context.Background(), Message{To: []string{"ann@example.com"}, Subject: "Hello", Text: "plain body", HTML: "<p>html body</p>"})
	if err != nil {
		t.Fatal(err)
	}
	data := strings.Join(f.messages(), "")
	for _, want := range []string{"Subject: Hello", "To: <ann@example.com>", "<loom@example.com>", "plain body", "html body", "multipart/alternative", "Auto-Submitted: auto-generated"} {
		if !strings.Contains(data, want) {
			t.Errorf("message lacks %q:\n%s", want, data)
		}
	}
}

func TestSMTPStartTLSRequired(t *testing.T) {
	// The fake offers no STARTTLS, so starttls mode must refuse to send in the clear.
	f := newFakeSMTP(t)
	c := cfgFor(f)
	c.TLS = "starttls"
	err := NewSMTP(c).Send(context.Background(), Message{To: []string{"a@example.com"}, Subject: "x", Text: "secret body"})
	if err == nil {
		t.Fatal("sent without TLS")
	}
	if strings.Contains(err.Error(), "secret body") {
		t.Fatal("error leaks the body")
	}
	if len(f.messages()) != 0 {
		t.Fatal("message reached the server")
	}
}

func TestSMTPNoRecipients(t *testing.T) {
	s := NewSMTP(config.SMTP{Host: "127.0.0.1", Port: 1, TLS: "none", From: "a@example.com"})
	if err := s.Send(context.Background(), Message{Text: "x"}); err == nil {
		t.Fatal("sent to nobody")
	}
}

// A refused login names the server's answer but never the password or the
// message, in the error or in what the queue logs, and is not retried.
func TestSMTPAuthFailureLeaksNothing(t *testing.T) {
	f := newFakeSMTP(t)
	f.auth = true
	c := cfgFor(f)
	c.Username, c.Password = "mailer", "hunter2-very-secret"
	var logs syncBuf
	q := NewQueue(NewSMTP(c), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), 4)
	q.attempts = 3
	q.backoff = time.Millisecond
	ctx, stop := runQueue(q)
	m := Message{To: []string{"a@example.com"}, Subject: "s", Text: "body with token-abc"}
	err := q.SendNow(ctx, m)
	if err == nil {
		t.Fatal("login was rejected but SendNow succeeded")
	}
	if err := q.Send(ctx, m); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(logs.String(), "mail not sent") })
	stop()
	for name, s := range map[string]string{"error": err.Error(), "log": logs.String()} {
		if strings.Contains(s, "hunter2") || strings.Contains(s, "token-abc") {
			t.Errorf("%s leaks a secret: %s", name, s)
		}
	}
	if len(f.messages()) != 0 {
		t.Error("a message went through a rejected login")
	}
	n := 0
	for _, c := range f.commands() {
		if strings.HasPrefix(strings.ToUpper(c), "AUTH") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("AUTH commands = %d", n)
	}
}

func TestQueueRetriesTemporaryFailures(t *testing.T) {
	f := newFakeSMTP(t)
	f.temp = 2 // two 451s, then success
	q := NewQueue(NewSMTP(cfgFor(f)), discard(), 4)
	q.backoff = time.Millisecond
	ctx, stop := runQueue(q)
	if err := q.Send(ctx, Message{To: []string{"a@example.com"}, Subject: "retry me", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(f.messages()) == 1 })
	stop()
}

func TestQueueGivesUpAfterAttempts(t *testing.T) {
	f := newFakeSMTP(t)
	f.temp = 100
	var logs syncBuf
	q := NewQueue(NewSMTP(cfgFor(f)), slog.New(slog.NewTextHandler(&logs, nil)), 4)
	q.backoff = time.Millisecond
	ctx, stop := runQueue(q)
	_ = q.Send(ctx, Message{To: []string{"a@example.com"}, Subject: "s", Text: "token-xyz"})
	waitFor(t, func() bool { return strings.Contains(logs.String(), "mail not sent") })
	stop()
	if !strings.Contains(logs.String(), "attempts=3") || strings.Contains(logs.String(), "token-xyz") {
		t.Errorf("log: %s", logs.String())
	}
}

// Send never waits for the server: it returns while delivery is stuck, and
// reports a full queue instead of blocking.
func TestQueueNeverBlocksSend(t *testing.T) {
	block := make(chan struct{})
	slow := senderFunc(func(ctx context.Context, _ Message) error {
		select {
		case <-block:
		case <-ctx.Done():
		}
		return nil
	})
	q := NewQueue(slow, discard(), 2)
	_, stop := runQueue(q)
	defer func() { close(block); stop() }()
	m := Message{To: []string{"a@example.com"}, Subject: "s", Text: "x"}
	var full error
	start := time.Now()
	for i := 0; i < 10 && full == nil; i++ { // two workers stuck, two queued, then it says so
		full = q.Send(context.Background(), m)
	}
	if !errors.Is(full, ErrQueueFull) {
		t.Fatalf("a full queue should say so, got %v", full)
	}
	if time.Since(start) > time.Second {
		t.Fatal("Send blocked")
	}
	if err := q.Send(context.Background(), Message{}); err == nil {
		t.Fatal("queued a message with no recipient")
	}
}

func TestQueueDrainsOnShutdown(t *testing.T) {
	f := newFakeSMTP(t)
	q := NewQueue(NewSMTP(cfgFor(f)), discard(), 4)
	_ = q.Send(context.Background(), Message{To: []string{"a@example.com"}, Subject: "last", Text: "x"}) // before Run
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q.Run(ctx)
	if len(f.messages()) != 1 {
		t.Fatalf("shutdown dropped the queued message: %d delivered", len(f.messages()))
	}
}

func TestSendNowAndEnabled(t *testing.T) {
	var f Fake
	if err := SendNow(context.Background(), &f, Message{To: []string{"a@example.com"}}); err != nil || len(f.Sent()) != 1 {
		t.Fatalf("%v %v", err, f.Sent())
	}
	if err := SendNow(context.Background(), Disabled{}, Message{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("got %v", err)
	}
	if (Disabled{}).Enabled() || !(&Queue{}).Enabled() || !(&f).Enabled() || !(&SMTP{}).Enabled() {
		t.Fatal("Enabled is wrong")
	}
}

type senderFunc func(context.Context, Message) error

func (senderFunc) Enabled() bool                             { return true }
func (f senderFunc) Send(c context.Context, m Message) error { return f(c, m) }
