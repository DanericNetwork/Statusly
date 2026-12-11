package email

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/mail"
	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

// The master sends through its outbox Mailer.
var _ Mailer = (*mail.Mailer)(nil)

func TestValidate(t *testing.T) {
	many := make([]string, maxRecipients+1)
	for i := range many {
		many[i] = "ops" + strings.Repeat("x", i) + "@example.com"
	}
	tests := []struct {
		name   string
		config string
		field  string // the field error's start, or "" for none
		other  bool   // an error about the config as a whole
	}{
		{name: "one address", config: `{"to":["ops@example.com"]}`},
		{name: "several", config: `{"to":["ann@example.com","bob@example.org"]}`},
		{name: "as many as allowed", config: mustJSON(t, Config{To: many[:maxRecipients]})},
		{name: "none", config: `{"to":[]}`, field: "Enter at least one"},
		{name: "left out", config: `{}`, field: "Enter at least one"},
		{name: "too many", config: mustJSON(t, Config{To: many}), field: "Use at most 20"},
		{name: "not an address", config: `{"to":["ops"]}`, field: `"ops" is not an email address`},
		{name: "with a name", config: `{"to":["Ops <ops@example.com>"]}`, field: `"Ops <ops@example.com>" is not`},
		{name: "with spaces", config: `{"to":[" ops@example.com"]}`, field: `" ops@example.com" is not`},
		{name: "twice, other case", config: `{"to":["ops@example.com","OPS@example.com"]}`, field: "OPS@example.com is in the list twice"},
		{name: "a string, not a list", config: `{"to":"ops@example.com"}`, field: "Use a list"},
		{name: "unknown setting", config: `{"to":["ops@example.com"],"cc":["a@example.com"]}`, other: true},
	}
	n := New(nil, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := n.Validate(json.RawMessage(tt.config))
			fe, isField := errors.AsType[check.FieldErrors](err)
			switch {
			case tt.field != "":
				if !isField || !strings.HasPrefix(fe["to"], tt.field) {
					t.Errorf("Validate = %v, want a field error on to starting with %q", err, tt.field)
				}
			case tt.other:
				if err == nil || isField {
					t.Errorf("Validate = %v, want an error about the config", err)
				}
			case err != nil:
				t.Errorf("Validate = %v", err)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// sent is one mail the capturing mailer took.
type sent struct {
	to []string
	c  smtpmail.Content
}

// capture is the real mailer, so the real templates render, but it keeps
// the mails instead of sending them.
type capture struct {
	*mail.Mailer
	sent []sent
}

func (c *capture) Send(_ context.Context, to []string, content smtpmail.Content) error {
	c.sent = append(c.sent, sent{to: to, c: content})
	return nil
}

// newMailer returns a capturing mailer on a fresh database's settings, for
// the site "Acme status" at https://status.example.com, without email set
// up. set changes a setting.
func newMailer(t *testing.T) (m *capture, set func(key string, v any)) {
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
	set = func(key string, v any) {
		t.Helper()
		raw, _ := json.Marshal(v)
		if err := cfg.Set(t.Context(), key, raw); err != nil {
			t.Fatal(err)
		}
	}
	set("site_name", "Acme status")
	set("public_url", "https://status.example.com")
	set("default_language", "en")
	set("time_zone", "Europe/Amsterdam")
	return &capture{Mailer: mail.New(pool, cfg, discard)}, set
}

// A monitor that goes down and comes back up sends two mails, each with
// its status in the subject and a link to the monitor.
func TestDownUpCycle(t *testing.T) {
	m, set := newMailer(t)
	n := New(m, func() string { return "Europe/Amsterdam" })
	if err := n.Available(); !errors.Is(err, smtpmail.ErrNotConfigured) {
		t.Fatalf("Available without SMTP settings = %v", err)
	}
	set("smtp_host", "smtp.example.com")
	set("smtp_from", "status@example.com")
	if err := n.Available(); err != nil {
		t.Fatalf("Available with SMTP settings = %v", err)
	}

	site := notify.Site{Name: "Acme status", Language: "en", PublicURL: "https://status.example.com"}
	api := &notify.Monitor{ID: 7, Name: "API"}
	down := time.Date(2026, 12, 11, 17, 3, 0, 0, time.UTC)
	config := json.RawMessage(`{"to":["ann@example.com","bob@example.com"]}`)
	for _, ev := range []notify.Event{
		{Kind: notify.MonitorDown, At: down, Monitor: api, Reason: "status 500"},
		{Kind: notify.MonitorUp, At: down.Add(5 * time.Minute), Monitor: api, DowntimeSeconds: 300},
	} {
		if err := n.Send(t.Context(), config, notify.Render(ev, site)); err != nil {
			t.Fatal(err)
		}
	}

	if len(m.sent) != 2 {
		t.Fatalf("sent %d mails, want 2", len(m.sent))
	}
	const link = "https://status.example.com/monitors/7"
	for i, want := range []struct{ subject, text, time string }{
		{"[Down] API", "API is down: status 500", "2026-12-11 18:03 CET"},
		{"[Up] API", "API is up again. It was down for 5 minutes.", "2026-12-11 18:08 CET"},
	} {
		got := m.sent[i]
		if got.c.Subject != want.subject {
			t.Errorf("mail %d: subject %q, want %q", i, got.c.Subject, want.subject)
		}
		if !slices.Equal(got.to, []string{"ann@example.com", "bob@example.com"}) {
			t.Errorf("mail %d: to %v", i, got.to)
		}
		if !strings.Contains(got.c.Text, want.text) || !strings.Contains(got.c.Text, want.time) || !strings.Contains(got.c.Text, "Open the monitor: "+link) {
			t.Errorf("mail %d: text\n%s", i, got.c.Text)
		}
		if !strings.Contains(got.c.HTML, want.text) || !strings.Contains(got.c.HTML, `href="`+link+`"`) {
			t.Errorf("mail %d: HTML\n%s", i, got.c.HTML)
		}
	}
}

// The subject and the body follow the site's language; a test names the
// site and links to no monitor.
func TestLanguageAndTest(t *testing.T) {
	m, set := newMailer(t)
	set("default_language", "nl")
	n := New(m, func() string { return "Europe/Amsterdam" })
	site := notify.Site{Name: "Acme status", Language: "nl", PublicURL: "https://status.example.com"}
	config := json.RawMessage(`{"to":["ops@example.com"]}`)
	at := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	for _, ev := range []notify.Event{
		{Kind: notify.MonitorDown, At: at, Monitor: &notify.Monitor{ID: 1, Name: "Web"}},
		{Kind: notify.MonitorUp, At: at, Monitor: &notify.Monitor{ID: 1, Name: "Web"}, DowntimeSeconds: 60},
		{Kind: notify.Test, At: at},
	} {
		if err := n.Send(t.Context(), config, notify.Render(ev, site)); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{"[Storing] Web", "[Hersteld] Web", "[Test] Acme status"} {
		if got := m.sent[i].c.Subject; got != want {
			t.Errorf("mail %d: subject %q, want %q", i, got, want)
		}
	}
	if text := m.sent[0].c.Text; !strings.Contains(text, "Web heeft een storing.") || !strings.Contains(text, "Tijd: 2026-07-01 12:00 CEST") {
		t.Errorf("text in Dutch:\n%s", text)
	}
	if test := m.sent[2].c; strings.Contains(test.Text, "/monitors/") || strings.Contains(test.HTML, "/monitors/") {
		t.Errorf("a test links to a monitor:\n%s", test.Text)
	}
}
