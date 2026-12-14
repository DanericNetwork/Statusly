// Package dbcheck checks that a database is one this binary can run on:
// its schema has every migration and no newer one, and APP_SECRET_KEY opens
// every stored secret. "statusly check-db" runs it, and the restore drill
// runs that against a restored dump.
//
// It changes nothing: every query runs in one read-only transaction, so it
// is safe on the live database too.
package dbcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/monitor"
	"github.com/DanericNetwork/statusly/backend/internal/notification"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/setup"
	"github.com/DanericNetwork/statusly/backend/internal/statuspage"
)

// Options holds what the checks need besides the database.
type Options struct {
	// Box holds APP_SECRET_KEY.
	Box *crypt.Box
	// Checks holds every monitor type, so their secret settings are known.
	Checks *check.Registry
	// Notifiers holds every notification channel type, likewise.
	Notifiers *notify.Registry
}

// Result is the outcome of one check.
type Result struct {
	// Name says what was checked, such as "settings".
	Name string
	// Summary says what passed, such as "2 encrypted settings open".
	Summary string
	// Problems lists what failed. None means the check passed.
	Problems []string
}

// OK reports whether the check passed.
func (r Result) OK() bool { return len(r.Problems) == 0 }

// Report holds every check's result, in the order they ran.
type Report []Result

// Failed counts the checks that failed.
func (r Report) Failed() int {
	n := 0
	for _, res := range r {
		if !res.OK() {
			n++
		}
	}
	return n
}

// Write prints the report, one line per check and one indented line per
// problem.
func (r Report) Write(w io.Writer) error {
	var b strings.Builder
	for _, res := range r {
		if res.OK() {
			fmt.Fprintf(&b, "ok    %s: %s\n", res.Name, res.Summary)
			continue
		}
		fmt.Fprintf(&b, "FAIL  %s\n", res.Name)
		for _, p := range res.Problems {
			fmt.Fprintf(&b, "        %s\n", p)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// Run runs every check. It returns an error only when the checks can't
// run, such as when the database can't be reached; a failed check is in
// the report.
func Run(ctx context.Context, pool *pgxpool.Pool, opts Options) (Report, error) {
	// Repeatable read gives every check the same snapshot.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	schema, err := checkSchema(ctx, tx)
	if err != nil {
		return nil, err
	}
	report := Report{schema}
	if !schema.OK() {
		// The tables the next checks read may not be there, or differ.
		return append(report, Result{
			Name:     "secrets",
			Problems: []string{"not checked: the schema must be up to date first"},
		}), nil
	}

	c := checker{tx: tx, opts: opts}
	for _, f := range []func(context.Context) (Result, error){
		c.keyCheck, c.settings, c.channels, c.monitors, c.statusPagePasswords, c.setupToken,
	} {
		res, err := f(ctx)
		if err != nil {
			return nil, err
		}
		report = append(report, res)
	}
	return report, nil
}

func checkSchema(ctx context.Context, tx pgx.Tx) (Result, error) {
	s, err := database.ReadSchema(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	res := Result{Name: "schema"}
	switch {
	case s.UpToDate():
		res.Summary = fmt.Sprintf("version %d, the newest migration", s.Current)
	case s.Current > s.Newest:
		res.Problems = append(res.Problems, fmt.Sprintf(
			"version %d is newer than this binary's newest migration (%d): use the release that made it",
			s.Current, s.Newest))
	default:
		res.Problems = append(res.Problems, fmt.Sprintf(
			"version %d, but the newest migration is %d; missing: %s",
			s.Current, s.Newest, joinVersions(s.Missing)))
	}
	return res, nil
}

func joinVersions(vs []int64) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = fmt.Sprint(v)
	}
	return strings.Join(parts, ", ")
}

type checker struct {
	tx   pgx.Tx
	opts Options
}

// keyCheck opens the known text serve stored on its first start. It tells a
// wrong key apart from damaged secrets: with a wrong key this fails too.
func (c checker) keyCheck(ctx context.Context) (Result, error) {
	res := Result{Name: "key check"}
	var ct string
	err := c.tx.QueryRow(ctx, `SELECT ciphertext FROM secret_key_check WHERE id`).Scan(&ct)
	if errors.Is(err, pgx.ErrNoRows) {
		res.Problems = append(res.Problems, "none stored: serve stores it on its first start")
		return res, nil
	}
	if err != nil {
		return Result{}, fmt.Errorf("read the key check: %w", err)
	}
	plain, err := c.opts.Box.Decrypt(ct, settings.KeyCheckContext)
	if err != nil || string(plain) != settings.KeyCheckText {
		res.Problems = append(res.Problems,
			crypt.ErrDecrypt.Error()+": it is not the key this database was set up with")
		return res, nil
	}
	res.Summary = "APP_SECRET_KEY is the key this database was set up with"
	return res, nil
}

func (c checker) settings(ctx context.Context) (Result, error) {
	res := Result{Name: "settings"}
	rows, err := c.tx.Query(ctx, `SELECT key, value FROM settings WHERE encrypted ORDER BY key`)
	if err != nil {
		return Result{}, fmt.Errorf("read settings: %w", err)
	}
	n := 0
	var key string
	var value []byte
	_, err = pgx.ForEachRow(rows, []any{&key, &value}, func() error {
		n++
		var ct string
		if err := json.Unmarshal(value, &ct); err != nil {
			res.Problems = append(res.Problems, key+": not an encrypted value")
			return nil
		}
		if _, err := c.opts.Box.Decrypt(ct, settings.SecretContext(key)); err != nil {
			res.Problems = append(res.Problems, key+": "+err.Error())
		}
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("read settings: %w", err)
	}
	res.Summary = count(n, "encrypted setting opens", "encrypted settings open")
	return res, nil
}

func (c checker) channels(ctx context.Context) (Result, error) {
	res := Result{Name: "notification channels"}
	rows, err := c.tx.Query(ctx, `SELECT id, name, type, config FROM notification_channels ORDER BY id`)
	if err != nil {
		return Result{}, fmt.Errorf("read notification channels: %w", err)
	}
	n := 0
	var id int64
	var name, typ string
	var config json.RawMessage
	_, err = pgx.ForEachRow(rows, []any{&id, &name, &typ, &config}, func() error {
		n++
		where := fmt.Sprintf("channel %d (%s)", id, name)
		nt, ok := c.opts.Notifiers.Lookup(typ)
		if !ok {
			res.Problems = append(res.Problems, fmt.Sprintf("%s: unknown type %q, so its secrets can't be checked", where, typ))
			return nil
		}
		var paths []string
		if h, ok := nt.(notify.SecretHolder); ok {
			paths = h.Secrets()
		}
		s := crypt.ConfigSecrets{Box: c.opts.Box, Context: notification.SecretContext, Paths: paths}
		if _, err := s.Open(config); err != nil {
			res.Problems = append(res.Problems, where+": "+err.Error())
		}
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("read notification channels: %w", err)
	}
	res.Summary = count(n, "channel checked", "channels checked")
	return res, nil
}

func (c checker) monitors(ctx context.Context) (Result, error) {
	res := Result{Name: "monitors"}
	rows, err := c.tx.Query(ctx, `SELECT id, name, type, config, push_token FROM monitors ORDER BY id`)
	if err != nil {
		return Result{}, fmt.Errorf("read monitors: %w", err)
	}
	n := 0
	var id int64
	var name, typ string
	var config json.RawMessage
	var pushToken *string
	_, err = pgx.ForEachRow(rows, []any{&id, &name, &typ, &config, &pushToken}, func() error {
		n++
		where := fmt.Sprintf("monitor %d (%s)", id, name)
		if pushToken != nil {
			if _, err := c.opts.Box.Decrypt(*pushToken, monitor.PushTokenContext); err != nil {
				res.Problems = append(res.Problems, where+": push token: "+err.Error())
			}
		}
		ck, ok := c.opts.Checks.Lookup(typ)
		if !ok {
			res.Problems = append(res.Problems, fmt.Sprintf("%s: unknown type %q, so its secrets can't be checked", where, typ))
			return nil
		}
		var paths []string
		if h, ok := ck.(check.SecretHolder); ok {
			paths = h.Secrets()
		}
		s := crypt.ConfigSecrets{Box: c.opts.Box, Context: monitor.ConfigSecretContext, Paths: paths}
		if _, err := s.Open(config); err != nil {
			res.Problems = append(res.Problems, where+": "+err.Error())
		}
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("read monitors: %w", err)
	}
	res.Summary = count(n, "monitor checked", "monitors checked")
	return res, nil
}

func (c checker) statusPagePasswords(ctx context.Context) (Result, error) {
	res := Result{Name: "status page passwords"}
	rows, err := c.tx.Query(ctx, `SELECT pw.id, pw.label, p.slug, pw.password
		FROM status_page_passwords pw JOIN status_pages p ON p.id = pw.status_page_id ORDER BY pw.id`)
	if err != nil {
		return Result{}, fmt.Errorf("read status page passwords: %w", err)
	}
	n := 0
	var id int64
	var label, slug, sealed string
	_, err = pgx.ForEachRow(rows, []any{&id, &label, &slug, &sealed}, func() error {
		n++
		if _, err := c.opts.Box.Decrypt(sealed, statuspage.PasswordContext); err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("status page %s, password %d (%s): %v", slug, id, label, err))
		}
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("read status page passwords: %w", err)
	}
	res.Summary = count(n, "password checked", "passwords checked")
	return res, nil
}

// setupToken opens the setup wizard's token. It is only stored until the
// wizard is done.
func (c checker) setupToken(ctx context.Context) (Result, error) {
	res := Result{Name: "setup token"}
	var ct *string
	err := c.tx.QueryRow(ctx, `SELECT token_ciphertext FROM setup_state WHERE id`).Scan(&ct)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && ct == nil) {
		res.Summary = "none stored"
		return res, nil
	}
	if err != nil {
		return Result{}, fmt.Errorf("read the setup token: %w", err)
	}
	if _, err := c.opts.Box.Decrypt(*ct, setup.TokenContext); err != nil {
		res.Problems = append(res.Problems, err.Error())
		return res, nil
	}
	res.Summary = "opens"
	return res, nil
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
