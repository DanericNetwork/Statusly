// Package mail is the master's mail: sign-in links, password resets and
// notifications, sent with the SMTP settings in the settings store.
//
// Rendering and sending live in smtpmail, which has no database code so
// the agent can send email alerts too. This package adds the outbox: mail
// is rendered in the site's default language and queued in the outbox table
// with Queue, inside the caller's transaction. The outbox worker (Worker)
// sends it in the background and retries with a growing backoff while the
// SMTP server fails, so a slow or broken server never holds up a request
// and a mail queued while it is down goes out once it is back. Test sends
// at once instead, so the setup wizard can show the SMTP error.
//
// The SMTP settings (smtp_*) are read for every mail, so a change applies
// at once.
package mail

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/mail/smtpmail"
	"github.com/DanericNetwork/statusly/backend/internal/queue"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const (
	// Channel is the NOTIFY channel that wakes the outbox worker.
	Channel = "outbox"
	// lease is how long a claimed mail stays with its worker. It outlasts
	// sendTimeout and the worker's shutdown grace, so a mail is never sent
	// twice at once; after a crash it is retried once the lease runs out.
	lease = 2 * time.Minute
	// retryBase and retryLimit bound the backoff between tries: 15 s,
	// doubling, at most 10 minutes, so a mail goes out soon after the
	// server is back.
	retryBase  = 15 * time.Second
	retryLimit = 10 * time.Minute
	// giveUpAfter is how long a mail is retried. The links in it have
	// long expired by then.
	giveUpAfter = 72 * time.Hour
)

// Mailer renders, queues and sends mail.
type Mailer struct {
	pool *pgxpool.Pool
	q    *store.Queries
	cfg  *settings.Store
	log  *slog.Logger
	now  func() time.Time
	// roots are the CAs the SMTP server's certificate must chain to. Nil
	// means the system's; tests trust their own.
	roots *x509.CertPool
}

// New returns a Mailer that reads the SMTP settings from cfg. A nil logger
// means slog.Default().
func New(pool *pgxpool.Pool, cfg *settings.Store, logger *slog.Logger) *Mailer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Mailer{pool: pool, q: store.New(pool), cfg: cfg, log: logger.With("area", "mail"), now: time.Now}
}

// Configured reports whether email is set up: an SMTP server and a From
// address. Without them nothing can be sent.
func Configured(cfg *settings.Store) bool {
	return settings.Get(cfg, settings.SMTPHost) != "" && settings.Get(cfg, settings.SMTPFrom) != ""
}

// Configured reports whether email is set up.
func (m *Mailer) Configured() bool { return Configured(m.cfg) }

// settings reads the current SMTP settings, so a change applies to the
// next mail at once.
func (m *Mailer) settings() smtpmail.Settings {
	return smtpmail.Settings{
		Host:      settings.Get(m.cfg, settings.SMTPHost),
		Port:      settings.Get(m.cfg, settings.SMTPPort),
		Username:  settings.Get(m.cfg, settings.SMTPUsername),
		Password:  settings.Get(m.cfg, settings.SMTPPassword),
		From:      settings.Get(m.cfg, settings.SMTPFrom),
		Security:  settings.Get(m.cfg, settings.SMTPTLS),
		SiteName:  settings.Get(m.cfg, settings.SiteName),
		PublicURL: settings.Get(m.cfg, settings.PublicURL),
		Language:  settings.Get(m.cfg, settings.DefaultLanguage),
		Roots:     m.roots,
	}
}

// Render renders the template name in the site's default language.
func (m *Mailer) Render(name string, data any) (smtpmail.Content, error) {
	return m.settings().Render(name, data)
}

// Queue puts a mail to one address in the outbox. Pass the Queries of the
// caller's transaction, so the mail goes out only if it commits; nil uses
// the pool. It fails with smtpmail.ErrNotConfigured when email is not set up.
func (m *Mailer) Queue(ctx context.Context, q *store.Queries, to string, c smtpmail.Content) error {
	if !m.Configured() {
		return smtpmail.ErrNotConfigured
	}
	if err := smtpmail.CheckAddress(to); err != nil {
		return err
	}
	queueIt := func(q *store.Queries) error {
		if err := q.QueueMail(ctx, store.QueueMailParams{
			ToAddress: to, Subject: c.Subject, TextBody: c.Text, HtmlBody: c.HTML, Now: m.now(),
		}); err != nil {
			return fmt.Errorf("queue mail: %w", err)
		}
		return q.NotifyOutbox(ctx)
	}
	if q != nil {
		return queueIt(q)
	}
	return pgx.BeginFunc(ctx, m.pool, func(tx pgx.Tx) error { return queueIt(m.q.WithTx(tx)) })
}

// Test sends the test mail to one address at once, not through the
// outbox, and returns the SMTP server's error if it fails.
func (m *Mailer) Test(ctx context.Context, to string) error {
	if !m.Configured() {
		return smtpmail.ErrNotConfigured
	}
	c, err := m.Render("test", nil)
	if err != nil {
		return err
	}
	return m.Send(ctx, []string{to}, c)
}

// Send sends one mail at once over SMTP with the current settings, to
// every address in to. See smtpmail.Settings.Send.
func (m *Mailer) Send(ctx context.Context, to []string, c smtpmail.Content) error {
	return m.settings().Send(ctx, to, c)
}

// Worker returns the outbox worker. serve runs it until shutdown.
func (m *Mailer) Worker() *queue.Worker[store.Outbox] {
	return queue.NewWorker(m.pool, queue.Queue[store.Outbox]{
		Name:    "outbox",
		Channel: Channel,
		Claim: func(ctx context.Context, now time.Time) (store.Outbox, bool, error) {
			row, err := m.q.ClaimMail(ctx, store.ClaimMailParams{Now: now, LeaseUntil: now.Add(lease)})
			if errors.Is(err, pgx.ErrNoRows) {
				return row, false, nil
			}
			return row, err == nil, err
		},
		Run: func(ctx context.Context, row store.Outbox) error {
			return m.Send(ctx, []string{row.ToAddress}, smtpmail.Content{Subject: row.Subject, Text: row.TextBody, HTML: row.HtmlBody})
		},
		Done: func(ctx context.Context, row store.Outbox) error {
			if err := m.q.DeleteMail(ctx, row.ID); err != nil {
				return err
			}
			m.log.InfoContext(ctx, "mail sent", "mail_id", row.ID, "attempts", row.Attempts+1)
			return nil
		},
		Fail: m.failed,
		NextRun: func(ctx context.Context) (time.Time, bool, error) {
			at, err := m.q.NextMailRun(ctx)
			if errors.Is(err, pgx.ErrNoRows) {
				return at, false, nil
			}
			return at, err == nil, err
		},
	}, m.log)
}

// failed backs a mail off after a failed send, or gives up on it once it
// is older than giveUpAfter.
func (m *Mailer) failed(ctx context.Context, row store.Outbox, sendErr error, now time.Time) error {
	attempts := int(row.Attempts) + 1
	if now.Sub(row.CreatedAt) >= giveUpAfter {
		m.log.ErrorContext(ctx, "giving up on a mail", "mail_id", row.ID, "attempts", attempts, "error", sendErr)
		return m.q.DeleteMail(ctx, row.ID)
	}
	next := now.Add(queue.Backoff(attempts, retryBase, retryLimit))
	m.log.WarnContext(ctx, "sending a mail failed; will retry", "mail_id", row.ID, "attempts", attempts, "retry_at", next, "error", sendErr)
	msg := sendErr.Error()
	return m.q.RetryMail(ctx, store.RetryMailParams{ID: row.ID, LastError: &msg, RunAt: next})
}
