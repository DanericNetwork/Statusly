package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail/smtptest"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// mailEnv is a Mailer on a fresh database, with a clock the test moves.
type mailEnv struct {
	t   *testing.T
	cfg *settings.Store
	m   *Mailer
	q   *store.Queries
	now time.Time
}

func newMailEnv(t *testing.T) *mailEnv {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg, err := settings.Open(t.Context(), pool, box, func(string) string { return "" }, discard)
	if err != nil {
		t.Fatal(err)
	}
	e := &mailEnv{t: t, cfg: cfg, q: store.New(pool), now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	e.m = New(pool, cfg, discard)
	e.m.roots = smtptest.Roots
	e.m.now = func() time.Time { return e.now }
	e.set("site_name", "Acme status")
	e.set("public_url", "https://status.example.com")
	return e
}

func (e *mailEnv) set(key string, v any) {
	e.t.Helper()
	raw, _ := json.Marshal(v)
	if err := e.cfg.Set(e.t.Context(), key, raw); err != nil {
		e.t.Fatal(err)
	}
}

// configure points the SMTP settings at port on 127.0.0.1, without TLS.
func (e *mailEnv) configure(port int) {
	e.t.Helper()
	e.set("smtp_host", "127.0.0.1")
	e.set("smtp_port", port)
	e.set("smtp_tls", "none")
	e.set("smtp_from", "status@example.com")
}

func (e *mailEnv) worker() interface{ Drain(context.Context) error } {
	w := e.m.Worker()
	w.SetClock(func() time.Time { return e.now })
	return w
}

func TestTestMail(t *testing.T) {
	e := newMailEnv(t)
	if err := e.m.Test(t.Context(), "admin@example.com"); !errors.Is(err, smtpmail.ErrNotConfigured) {
		t.Fatalf("Test without settings = %v", err)
	}
	f := (&smtptest.Server{StartTLS: true, Mechs: "PLAIN", User: "mailer", Pass: "s3cret"}).Start(t, 0)
	e.configure(f.Port)
	e.set("smtp_tls", "starttls")
	e.set("smtp_username", "mailer")
	e.set("smtp_password", "wrong")
	e.set("default_language", "nl")

	if err := e.m.Test(t.Context(), "admin@example.com"); err == nil || !strings.Contains(err.Error(), "535") {
		t.Fatalf("Test with a wrong password = %v, want the server's 535", err)
	}
	e.set("smtp_password", "s3cret")
	if err := e.m.Test(t.Context(), "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	got, ok := f.Next(time.Second)
	if !ok {
		t.Fatal("no mail")
	}
	p := smtptest.Parse(t, got.Data)
	if from, _ := p.Header.AddressList("From"); !slices.Equal(got.To, []string{"admin@example.com"}) || from[0].Name != "Acme status" || from[0].Address != "status@example.com" {
		t.Errorf("to %v, From %q", got.To, p.Header.Get("From"))
	}
	if p.Subject != "Testmail van Acme status" || !strings.Contains(p.Text, "testmail") || !strings.Contains(p.HTML, "<p") {
		t.Errorf("subject %q, text %q, html %q", p.Subject, p.Text, p.HTML)
	}
}

func TestQueueNeedsEmail(t *testing.T) {
	e := newMailEnv(t)
	if err := e.m.Queue(t.Context(), nil, "admin@example.com", smtpmail.Content{Subject: "x"}); !errors.Is(err, smtpmail.ErrNotConfigured) {
		t.Fatalf("Queue = %v", err)
	}
	e.configure(smtptest.FreePort(t))
	if err := e.m.Queue(t.Context(), nil, "Admin <admin@example.com>", smtpmail.Content{Subject: "x"}); err == nil {
		t.Error("Queue took an address with a name")
	}
}

// A mail queued while the SMTP server is down goes out once it is back.
func TestOutboxRetriesUntilTheServerIsBack(t *testing.T) {
	e := newMailEnv(t)
	port := smtptest.FreePort(t)
	e.configure(port)
	w := e.worker()
	if err := e.m.Queue(t.Context(), nil, "admin@example.com", smtpmail.Content{Subject: "Reset", Text: "t", HTML: "<p>h</p>"}); err != nil {
		t.Fatal(err)
	}

	// Down: the mail stays, with the error and a backoff.
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Look at the row by claiming it with a lease that ends when its
	// backoff does, so the claim leaves run_at as it was.
	row, err := e.q.ClaimMail(t.Context(), store.ClaimMailParams{Now: e.now.Add(time.Hour), LeaseUntil: e.now.Add(retryBase)})
	if err != nil {
		t.Fatalf("the mail is gone after a failed send: %v", err)
	}
	if row.Attempts != 1 || row.LastError == nil || !strings.Contains(*row.LastError, "connection refused") || !row.RunAt.Equal(e.now.Add(retryBase)) {
		t.Errorf("after a failed send: attempts %d, error %v, run_at %v", row.Attempts, row.LastError, row.RunAt)
	}

	// Back, but the backoff isn't over: nothing yet.
	f := (&smtptest.Server{}).Start(t, port)
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Next(100 * time.Millisecond); ok {
		t.Fatal("sent before the backoff was over")
	}

	e.now = e.now.Add(retryBase)
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, ok := f.Next(time.Second)
	if !ok || !slices.Equal(got.To, []string{"admin@example.com"}) || smtptest.Parse(t, got.Data).Subject != "Reset" {
		t.Fatalf("received %+v, %v", got, ok)
	}
	if _, err := e.q.NextMailRun(t.Context()); err == nil {
		t.Error("a sent mail stayed in the outbox")
	}
}

func TestOutboxGivesUp(t *testing.T) {
	e := newMailEnv(t)
	e.configure(smtptest.FreePort(t))
	if err := e.m.Queue(t.Context(), nil, "admin@example.com", smtpmail.Content{Subject: "Old"}); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(giveUpAfter)
	if err := e.worker().Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.NextMailRun(t.Context()); err == nil {
		t.Error("a mail past giveUpAfter is still queued")
	}
}

// The worker wakes on the NOTIFY of a queued mail, not on its next poll.
func TestWorkerWakesOnQueue(t *testing.T) {
	e := newMailEnv(t)
	f := (&smtptest.Server{}).Start(t, 0)
	e.configure(f.Port)
	e.m.now = time.Now
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.m.Worker().Run(ctx)
	}()
	defer func() { cancel(); <-done }()

	for i := range 2 {
		subject := "Mail " + strconv.Itoa(i)
		if err := e.m.Queue(t.Context(), nil, "admin@example.com", smtpmail.Content{Subject: subject}); err != nil {
			t.Fatal(err)
		}
		got, ok := f.Next(5 * time.Second)
		if !ok || smtptest.Parse(t, got.Data).Subject != subject {
			t.Fatalf("mail %d: %+v, %v", i, got, ok)
		}
	}
}
