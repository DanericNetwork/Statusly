package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// parsed is a received message taken apart.
type parsed struct {
	header      mail.Header
	subject     string
	text, html  string
	contentType string
}

func parse(t *testing.T, data []byte) parsed {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("read message: %v\n%s", err, data)
	}
	p := parsed{header: msg.Header}
	if p.subject, err = new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); err != nil {
		t.Fatal(err)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	p.contentType = mt
	mr := multipart.NewReader(msg.Body, params["boundary"])
	for {
		part, err := mr.NextPart() // decodes quoted-printable
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(part)
		switch ct, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type")); ct {
		case "text/plain":
			p.text = string(b)
		case "text/html":
			p.html = string(b)
		}
	}
	return p
}

func TestBuildMessage(t *testing.T) {
	from := mail.Address{Name: "Statüsly <ops>", Address: "status@example.com"}
	c := Content{
		Subject: "Down:\r\nBcc: evil@example.com",
		Text:    "Line one\nLine two with a long tail " + strings.Repeat("x", 100),
		HTML:    "<p>Hallo wereld</p>",
	}
	raw, err := buildMessage(from, []string{"admin@example.com", "ops@example.com"}, c, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	p := parse(t, raw)
	if to, err := p.header.AddressList("To"); err != nil || len(to) != 2 || to[0].Address != "admin@example.com" || to[1].Address != "ops@example.com" {
		t.Errorf("To %q: %v, %v", p.header.Get("To"), to, err)
	}
	if got, err := p.header.AddressList("From"); err != nil || got[0].Name != from.Name || got[0].Address != from.Address {
		t.Errorf("From %q: %v, %v", p.header.Get("From"), got, err)
	}
	if p.header.Get("Bcc") != "" || p.subject != "Down: Bcc: evil@example.com" {
		t.Errorf("subject %q, Bcc %q: a newline in the subject made a header", p.subject, p.header.Get("Bcc"))
	}
	if p.contentType != "multipart/alternative" || p.text != strings.ReplaceAll(c.Text, "\n", "\r\n") || p.html != c.HTML {
		t.Errorf("parts %q: text %q, html %q", p.contentType, p.text, p.html)
	}
	if id := p.header.Get("Message-ID"); !strings.HasSuffix(id, "@example.com>") {
		t.Errorf("Message-ID %q", id)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Errorf("line of %d bytes: SMTP allows 998", len(line))
		}
	}
}

func TestRender(t *testing.T) {
	s := site{Name: `Acme <b>status</b>`, URL: "https://status.example.com"}
	for _, tt := range []struct{ lang, subject string }{
		{"en", "Test mail from Acme <b>status</b>"},
		{"nl", "Testmail van Acme <b>status</b>"},
		{"de", "Testmail von Acme <b>status</b>"},
		{"fr", "Test mail from Acme <b>status</b>"}, // no French: English
	} {
		t.Run(tt.lang, func(t *testing.T) {
			c, err := render("test", tt.lang, s, nil)
			if err != nil {
				t.Fatal(err)
			}
			if c.Subject != tt.subject {
				t.Errorf("subject %q, want %q", c.Subject, tt.subject)
			}
			if !strings.Contains(c.Text, "\n-- \n") || !strings.HasSuffix(c.Text, s.URL+"\n") || strings.Contains(c.Text, "&lt;") {
				t.Errorf("text %q", c.Text)
			}
			if strings.Contains(c.HTML, "<b>status") || !strings.Contains(c.HTML, "Acme &lt;b&gt;status") || !strings.Contains(c.HTML, `href="https://status.example.com"`) {
				t.Errorf("the HTML doesn't escape the site name or lacks the link:\n%s", c.HTML)
			}
		})
	}
	if _, err := render("nope", "en", s, nil); err == nil {
		t.Error("an unknown template rendered")
	}
}

func TestSend(t *testing.T) {
	msg := []byte("Subject: hi\r\n\r\nhello\r\n")
	tests := []struct {
		name     string
		fake     fakeSMTP
		security string
		user     string
		pass     string
		wantErr  string
	}{
		{name: "plain, no sign-in", security: "none"},
		{name: "plain, PLAIN to localhost", fake: fakeSMTP{mechs: "PLAIN", user: "u", pass: "p"}, security: "none", user: "u", pass: "p"},
		{name: "starttls", fake: fakeSMTP{startTLS: true, mechs: "PLAIN LOGIN", user: "u", pass: "p"}, security: "starttls", user: "u", pass: "p"},
		{name: "starttls, LOGIN only", fake: fakeSMTP{startTLS: true, mechs: "LOGIN", user: "u", pass: "p"}, security: "starttls", user: "u", pass: "p"},
		{name: "implicit tls", fake: fakeSMTP{implicit: true, mechs: "PLAIN", user: "u", pass: "p"}, security: "tls", user: "u", pass: "p"},
		{name: "wrong password", fake: fakeSMTP{startTLS: true, mechs: "PLAIN", user: "u", pass: "p"}, security: "starttls", user: "u", pass: "nope", wantErr: `sign in as u: 535 "5.7.8 Authentication credentials invalid"`},
		{name: "no STARTTLS offered", security: "starttls", wantErr: "the server doesn't offer STARTTLS"},
		{name: "tls to a plain server", security: "tls", wantErr: "connect to 127.0.0.1:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := tt.fake
			f.start(t, 0)
			s := server{host: "127.0.0.1", port: f.port, username: tt.user, password: tt.pass, security: tt.security, helo: "status.example.com", roots: testRoots}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := s.send(ctx, "status@example.com", []string{"admin@example.com"}, msg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("send = %v, want an error with %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, ok := f.next(time.Second)
			if !ok || got.from != "status@example.com" || !slices.Equal(got.to, []string{"admin@example.com"}) || !bytes.Contains(got.data, []byte("hello")) {
				t.Errorf("received %+v, %v", got, ok)
			}
		})
	}
}

// A mail to several addresses is one transaction, so one refused address
// stops it for all of them: a retry then sends nobody a second copy.
func TestSendToSeveral(t *testing.T) {
	f := (&fakeSMTP{refuse: "gone@example.com"}).start(t, 0)
	s := server{host: "127.0.0.1", port: f.port, security: "none", helo: "localhost"}
	msg := []byte("Subject: hi\r\n\r\nhello\r\n")
	to := []string{"ann@example.com", "bob@example.com"}
	if err := s.send(t.Context(), "status@example.com", to, msg); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.next(time.Second); !ok || !slices.Equal(got.to, to) {
		t.Fatalf("received %+v, %v", got, ok)
	}

	err := s.send(t.Context(), "status@example.com", []string{"ann@example.com", "gone@example.com"}, msg)
	if err == nil || !strings.Contains(err.Error(), "RCPT TO gone@example.com: 550") {
		t.Fatalf("send with a refused address = %v", err)
	}
	if got, ok := f.next(100 * time.Millisecond); ok {
		t.Errorf("a refused address still let a mail through: %+v", got)
	}
}

func TestSendToNothing(t *testing.T) {
	s := server{host: "127.0.0.1", port: freePort(t), security: "none", helo: "localhost"}
	err := s.send(t.Context(), "a@example.com", []string{"b@example.com"}, nil)
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("send = %v", err)
	}
}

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
	e.m.roots = testRoots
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
	if err := e.m.Test(t.Context(), "admin@example.com"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Test without settings = %v", err)
	}
	f := (&fakeSMTP{startTLS: true, mechs: "PLAIN", user: "mailer", pass: "s3cret"}).start(t, 0)
	e.configure(f.port)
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
	got, ok := f.next(time.Second)
	if !ok {
		t.Fatal("no mail")
	}
	p := parse(t, got.data)
	if from, _ := p.header.AddressList("From"); !slices.Equal(got.to, []string{"admin@example.com"}) || from[0].Name != "Acme status" || from[0].Address != "status@example.com" {
		t.Errorf("to %v, From %q", got.to, p.header.Get("From"))
	}
	if p.subject != "Testmail van Acme status" || !strings.Contains(p.text, "testmail") || !strings.Contains(p.html, "<p") {
		t.Errorf("subject %q, text %q, html %q", p.subject, p.text, p.html)
	}
}

func TestQueueNeedsEmail(t *testing.T) {
	e := newMailEnv(t)
	if err := e.m.Queue(t.Context(), nil, "admin@example.com", Content{Subject: "x"}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Queue = %v", err)
	}
	e.configure(freePort(t))
	if err := e.m.Queue(t.Context(), nil, "Admin <admin@example.com>", Content{Subject: "x"}); err == nil {
		t.Error("Queue took an address with a name")
	}
}

// A mail queued while the SMTP server is down goes out once it is back.
func TestOutboxRetriesUntilTheServerIsBack(t *testing.T) {
	e := newMailEnv(t)
	port := freePort(t)
	e.configure(port)
	w := e.worker()
	if err := e.m.Queue(t.Context(), nil, "admin@example.com", Content{Subject: "Reset", Text: "t", HTML: "<p>h</p>"}); err != nil {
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
	f := (&fakeSMTP{}).start(t, port)
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.next(100 * time.Millisecond); ok {
		t.Fatal("sent before the backoff was over")
	}

	e.now = e.now.Add(retryBase)
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, ok := f.next(time.Second)
	if !ok || !slices.Equal(got.to, []string{"admin@example.com"}) || parse(t, got.data).subject != "Reset" {
		t.Fatalf("received %+v, %v", got, ok)
	}
	if _, err := e.q.NextMailRun(t.Context()); err == nil {
		t.Error("a sent mail stayed in the outbox")
	}
}

func TestOutboxGivesUp(t *testing.T) {
	e := newMailEnv(t)
	e.configure(freePort(t))
	if err := e.m.Queue(t.Context(), nil, "admin@example.com", Content{Subject: "Old"}); err != nil {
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
	f := (&fakeSMTP{}).start(t, 0)
	e.configure(f.port)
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
		if err := e.m.Queue(t.Context(), nil, "admin@example.com", Content{Subject: subject}); err != nil {
			t.Fatal(err)
		}
		got, ok := f.next(5 * time.Second)
		if !ok || parse(t, got.data).subject != subject {
			t.Fatalf("mail %d: %+v, %v", i, got, ok)
		}
	}
}
